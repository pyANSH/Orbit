// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
)

// The click defects of December 2026, each in the real shell by messages to its own windows. The pointer is one of the test's own, so all of
// this runs while the PC is locked too; only what is drawn can't be judged then.

// pointer puts the test's pointer somewhere; the user's stays where it is.
type pointer struct{ at atomic.Pointer[[2]int32] }

func ownPointer(t *testing.T, x, y int32) *pointer {
	was := cursorPos
	t.Cleanup(func() { cursorPos = was }) // the shell of the test is closed before that
	p := &pointer{}
	p.put(x, y)
	cursorPos = func() (int32, int32) { a := p.at.Load(); return a[0], a[1] }
	return p
}

func (p *pointer) put(x, y int32) { p.at.Store(&[2]int32{x, y}) }

// send is a mouse message at a pixel of the screen. For the UI thread.
func send(h uintptr, x, y int32, msgs ...uint32) {
	w := windowRect(h)
	for _, m := range msgs {
		procSendMessageW.Call(h, uintptr(m), 0, uintptr(uint32(uint16(x-w.l))|uint32(uint16(y-w.t))<<16))
	}
}

// middle is the middle of a node, and its window. For the UI thread.
func (s *Shell) middle(t *testing.T, key string) (h uintptr, x, y int32) {
	t.Helper()
	for _, f := range s.surfaces { // no Fatal below: that would end this thread
		if i := at(f.places, key); i >= 0 && f.gone == 0 {
			r := s.phys(f.places[i].r)
			return f.input, (r.l + r.r) / 2, (r.t + r.b) / 2
		}
	}
	t.Errorf("no %s", key)
	return
}

func (h *fakeHost) all() []core.Action { h.mu.Lock(); defer h.mu.Unlock(); return slices.Clone(h.acts) }

func (h *fakeHost) did(a core.Action) func() bool {
	return func() bool { return slices.Contains(h.all(), a) }
}

// shown says whether a surface is there. For the UI thread.
func (s *Shell) shown(id string) bool { f := s.surfaces[id]; return f != nil && f.gone == 0 }

func nothingShows(s *Shell) (what string) {
	for _, h := range ourWindows() {
		if on, _, _ := user32.NewProc("IsWindowVisible").Call(h); on != 0 && h != s.ctl {
			what += fmt.Sprintf(" %x %v", h, windowRect(h))
		}
	}
	return what
}

// The main screen becomes another one. Nothing made for the old one shows or opens any more, what is asked for comes when the shell is
// made for the new one, as wide as that, and a screen that comes back as it was brings all back.
func TestStaleGeometry(t *testing.T) {
	p := ownPointer(t, 0, 0)
	s, _ := openReal(t, core.Settings{Style: core.Bar}, quietDemo())
	var real screenEnv
	s.wait(func() {
		real = s.env
		p.put((real.mon.l+real.mon.r)/2+200, (real.mon.t+real.mon.b)/2)
		if !s.allStand() {
			t.Error("it doesn't stand where its frame wants it")
		}
	})
	half := real // the second screen is the main one for a moment
	half.mon.r = real.mon.l + (real.mon.r-real.mon.l)/2
	half.area, half.name = half.mon, "another"
	is, hold := &atomic.Pointer[screenEnv]{}, make(chan struct{})
	is.Store(&half)
	s.wait(func() {
		s.readGeo = func() geometry { return is.Load().geometry() }
		s.readEnv = func(bool) screenEnv { <-hold; return *is.Load() } // Windows takes its time
		procSendMessageW.Call(s.ctl, wmDisplayChange, 0, 0)
		if at := s.alarms.at[timerRebuild]; !s.astray || at == 0 || at > clock()+strayFor {
			t.Errorf("a known change isn't looked at soon: stray %v", s.astray)
		}
		first := s.alarms.at[timerRebuild]
		procSendMessageW.Call(s.ctl, wmSettingChange, 0, 0)
		if s.alarms.at[timerRebuild] > first {
			t.Error("the next message puts it off")
		}
		if left := nothingShows(s); left != "" {
			t.Errorf("windows of the old screen still show:%s", left)
		}
		s.toggle(core.PanelActions) // the user asks for something in that moment
		s.callIn(false)
		if left := nothingShows(s); left != "" || s.shown(core.PanelActions) {
			t.Errorf("it opens for the old screen:%s", left)
		}
		s.checkFull()
		s.left()
		s.rest()
		if !s.desk.IsOpen(core.PanelActions) || !s.desk.Called {
			t.Error("what was asked for is forgotten")
		}
	})
	close(hold)
	wide := func(e screenEnv) func() bool {
		return func() (ok bool) {
			s.wait(func() {
				f := s.surfaces["bar"]
				if ok = !s.astray && s.env == e && f != nil && f.gone == 0 && s.shown(core.PanelActions); !ok {
					return
				}
				if l, r := tabEnds(s); l != s.px(14) || r < s.px(14)-2 || r > s.px(14)+2 {
					t.Errorf("the tabs are %v and %v px from the sides of %v", l, r, e.mon)
				}
				if !s.allStand() || windowRect(f.hwnd) != glassBox(e.mon) {
					t.Errorf("made for another screen: %v on %v", windowRect(f.hwnd), e.mon)
				}
			})
			return ok
		}
	}
	eventually(t, "it is made for the other screen, with the panel", wide(half))
	is.Store(&real)
	s.wait(func() { procSendMessageW.Call(s.ctl, wmDisplayChange, 0, 0) })
	eventually(t, "and for the first one again", wide(real))

	// It comes back as it was before anyone has looked: nothing is made again, and all shows.
	s.wait(func() {
		bar := s.surfaces["bar"]
		is.Store(&half)
		s.checkFull() // a game with another resolution ends: the foreground hook is first
		if !s.astray || nothingShows(s) != "" {
			t.Error("the hook doesn't notice another screen")
		}
		is.Store(&real)
		s.timer(timerRebuild, 0)
		t.Cleanup(func() {
			if s.surfaces != nil && s.surfaces["bar"] != bar {
				t.Error("it was made again for nothing")
			}
		})
	})
	eventually(t, "all is back", wide(real))

	// Windows moved a window with the screen that went, and not back.
	s.wait(func() {
		procSetWindowPos.Call(s.surfaces["bar"].hwnd, 0, uintptr(real.mon.l+300), 0, 0, 0, swpNoActivate|0x1|0x4)
		if s.allStand() {
			t.Error("a window that was moved counts as in its place")
		}
	})
}

// tabEnds is how far (px) style B's outer tabs are from the sides of the screen, by where the compositor has them. For the UI thread.
func tabEnds(s *Shell) (left, right float64) {
	l, r := s.surfaces["bar"], s.surfaces["tray"]
	if l == nil || r == nil || l.gone != 0 || r.gone != 0 {
		return -1, -1
	}
	left, _ = l.st.top.pos.goal()
	x, _ := r.st.top.pos.goal()
	w, _ := r.st.top.size.goal()
	return left, float64(s.env.mon.r-s.env.mon.l) - x - w
}

// The same for a panel that is kept for the next time: made for another place, it isn't shown there.
func TestMovedPanelIsMadeAgain(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Bar}, quietDemo())
	eventually(t, "all is made ahead", func() (ok bool) { s.wait(func() { ok = !s.warmed.IsZero() }); return ok })
	s.wait(func() {
		f, a := s.parked["bar"], s.parked[core.PanelActions]
		if f == nil || a == nil {
			t.Error("they aren't made ahead")
			return
		}
		procSetWindowPos.Call(f.hwnd, 0, uintptr(s.env.mon.l-700), 0, 0, 0, swpNoActivate|0x1|0x4)
		procSetWindowPos.Call(a.input, 0, uintptr(s.env.mon.l-700), 0, 0, 0, swpNoActivate|0x1|0x4)
		s.toggle(core.PanelActions)
		for _, id := range []string{"bar", core.PanelActions} {
			if !s.stands(s.surfaces[id]) {
				t.Errorf("%s opens at %v, and takes the pointer at %v", id, windowRect(s.surfaces[id].hwnd), windowRect(s.surfaces[id].input))
			}
		}
	})
}

// While everything is made again the compositor is in pieces, and Windows runs the waiting messages for its end. None of them may draw,
// and none may be lost.
func TestRebuildKeepsMessages(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	ran := make(chan bool, 2)
	s.wait(func() {
		inside := true
		s.do(func() { ran <- inside; s.update() }) // the state changes in that moment
		procPostMessageW.Call(s.ctl, wmKey, uintptr(core.KeyActions), 0)
		s.rebuild(s.env)
		if s.rebuilding {
			t.Error("it never ends")
		}
		if s.desk.IsOpen(core.PanelActions) {
			t.Error("a key was taken in the middle of it")
		}
		inside = false
	})
	select {
	case inside := <-ran:
		if inside {
			t.Error("an update runs while the compositor is taken apart")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("what came meanwhile is lost, and with it all that would come after it")
	}
	eventually(t, "the key counts after it", func() (ok bool) { s.wait(func() { ok = s.shown(core.PanelActions) }); return ok })
	if e := s.Stats().Error; e != "" {
		t.Error(e)
	}
}

// The second half of a double click that closed a panel doesn't reach the window below. It isn't the shell's either.
func TestDoubleClickStays(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	s, h := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	visible := func(h uintptr) bool { on, _, _ := user32.NewProc("IsWindowVisible").Call(h); return on != 0 }
	s.wait(func() {
		s.toggle(core.PanelLauncher)
		in, x, y := s.middle(t, "pin:"+quietDemo().Apps[0].ID)
		p.put(x, y)
		send(in, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
		if s.desk.IsOpen(core.PanelLauncher) {
			t.Error("the click didn't close the launcher")
			return
		}
		if s.eat == 0 || !visible(s.eat) || !windowRect(s.eat).has(x, y) {
			t.Error("the next click there goes to the window below")
			return
		}
		if r := windowRect(s.eat); r.r-r.l > int32(s.px(20)) {
			t.Errorf("%v is taken from the window below", r)
		}
		if s.over(s.cursor()) {
			t.Error("the style stays open for it")
		}
		send(s.eat, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
	})
	eventually(t, "the app is opened", h.did(core.Action{Kind: "app", ID: quietDemo().Apps[0].ID, Arg: "show"}))
	eventually(t, "it goes when no second click can come", func() (ok bool) { s.wait(func() { ok = !visible(s.eat) }); return ok })
	if n := len(h.all()); n != 1 {
		t.Errorf("%d actions", n)
	}
	s.wait(func() { // a click that closes nothing leaves nothing
		s.callIn(false)
		in, x, y := s.middle(t, "app:"+quietDemo().Apps[0].ID)
		p.put(x, y)
		send(in, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
		if visible(s.eat) {
			t.Error("a click in the dock swallows the next")
		}
	})
}

// The pointer is pushed into the corner beside style B's first tab. The tabs stay, and a click there is one on the tab. Between two tabs it is
// on the window below: a click goes there, and the tabs go soon.
func TestStripLive(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Bar}, quietDemo())
	var mon box4
	s.wait(func() {
		mon = s.env.mon
		p.put(mon.l+5, mon.t)
		s.callIn(false)
		if s.over(s.cursor()) {
			t.Error("the corner is taken before anyone saw the tabs: a click there was meant for the window below")
		}
	})
	time.Sleep(stoodFor + 100*time.Millisecond)
	s.wait(func() {
		if !s.over(s.cursor()) || s.windowUnder(s.cursor()) != s.surfaces["bar"].input {
			t.Error("the corner is nobody's")
			return
		}
		if n := s.surfaces["notch"]; n == nil || s.windowUnder(middleOf((mon.l+mon.r)/2, mon.t, s.env.scale(), s.env.area)) == n.input {
			t.Error("the notch counts over the island")
		}
	})
	time.Sleep(3 * leaveAfter)
	s.wait(func() {
		if !s.desk.Called {
			t.Error("the tabs go though the pointer is right beside them")
		}
		send(s.surfaces["bar"].input, mon.l+5, mon.t, wmMouseMove, wmLButtonDown, wmLButtonUp)
		if !s.desk.IsOpen(core.PanelLauncher) {
			t.Error("a click beside the round button isn't one on it")
		}
		s.desk.closeAll()
		s.update()
	})
	var from time.Duration
	s.wait(func() { // between the apps and the island, on every row
		l, m := s.phys(s.surfaces["bar"].R), s.phys(s.surfaces["island"].R)
		for y := mon.t; y < l.b; y++ {
			if h := s.windowUnder(middleOf((l.r+m.l)/2, y, s.env.scale(), s.env.area)); h != 0 {
				t.Errorf("row %d between two tabs is taken from the window below", y-mon.t)
			}
		}
		p.put((l.r+m.l)/2, l.t+5)
		from = clock()
		s.isOff()
		s.timer(timerLeave, leaveAfter)
	})
	called := func() (on bool) { s.wait(func() { on = s.desk.Called }); return on }
	time.Sleep(2 * leaveAfter)
	if !called() {
		t.Error("they go while the pointer is on its way from one to the next")
	}
	eventually(t, "they go with the pointer", func() bool { return !called() })
	if d := clock() - from; d > leaveSlow+3*stillFor+200*time.Millisecond {
		t.Errorf("a pointer that stays between them holds them for %v", d)
	}
	for _, rest := range []core.Rest{core.RestAlways, core.RestSmall} { // over the windows all the time: the corner is theirs
		s.Set(core.Settings{Style: core.Bar, Rest: rest})
		s.wait(func() { s.callIn(false) })
		time.Sleep(stoodFor + 100*time.Millisecond)
		s.wait(func() {
			l, m := s.phys(s.surfaces["bar"].R), s.phys(s.surfaces["island"].R)
			for _, x := range []int32{mon.l + 3, (l.r + m.l) / 2, mon.r - 3} {
				if s.over(middleOf(x, mon.t, s.env.scale(), s.env.area)) {
					t.Errorf("%s: it takes the edge at %d from a maximised window", rest, x)
				}
			}
			s.desk.Called = false
			s.update()
		})
	}
}

// Style A: a slow way from the dock to the search capsule doesn't lose the style; staying between them does.
func TestCrossingGap(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	called := func() (on bool) { s.wait(func() { on = s.desk.Called }); return on }
	s.wait(func() {
		s.callIn(false)
		in, x, y := s.middle(t, "app:"+quietDemo().Apps[0].ID)
		p.put(x, y)
		send(in, x, y, wmMouseMove)
		d, c := s.phys(s.surfaces["dock"].R), s.phys(s.surfaces["search"].R)
		p.put((c.r+d.l)/2, y)
		if s.over(s.cursor()) {
			t.Error("there is no gap")
		}
		send(in, x, y, wmMouseLeave)
	})
	time.Sleep(2 * leaveAfter)
	if !called() {
		t.Fatal("it goes while the pointer is on its way")
	}
	eventually(t, "it goes from a pointer that stays there", func() bool { return !called() })
}

// The x of a preview comes up under the pointer. A click in that moment is one on the preview; a moment later it is one on the x.
func TestCloseButtonWaits(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	s, h := openReal(t, core.Settings{Style: core.Hub}, quietDemo())
	win := quietDemo().Windows[0].HWND
	key := fmt.Sprintf("w:%d", win)
	click := func(quick bool) {
		s.wait(func() {
			if !s.desk.IsOpen(core.PanelHub) {
				s.toggle(core.PanelHub)
			}
			s.setHover(spot{})
			f := s.surfaces[core.PanelHub]
			r := s.phys(f.places[at(f.places, key)].r)
			x, y := r.r-int32(s.px(12)), r.b-int32(s.px(10)) // the right end of its caption
			p.put(x, y)
			send(f.input, x, y, wmMouseMove)
			if at(f.places, key+"/x") < 0 {
				t.Error("it has no x under the pointer")
				return
			}
			if !quick { // it has been there for long
				s.young[key+"/x"] -= youngFor
			}
			send(f.input, x, y, wmLButtonDown, wmLButtonUp)
		})
	}
	click(true)
	eventually(t, "the window comes", h.did(core.Action{Kind: "window", ID: fmt.Sprint(win)}))
	if n := len(h.all()); n != 1 {
		t.Errorf("%d actions", n)
	}
	click(false)
	eventually(t, "the x closes it", h.did(core.Action{Kind: "closeWindow", ID: fmt.Sprint(win)}))
}

// A window is closed by its x and the next one takes its place under a pointer that stands still. It is noticed, and the next click counts.
func TestHoverFollows(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	st := quietDemo()
	s, h := openReal(t, core.Settings{Style: core.Hub}, st)
	first, second := fmt.Sprintf("w:%d", st.Windows[0].HWND), fmt.Sprintf("w:%d", st.Windows[1].HWND)
	less := st
	less.Windows = st.Windows[1:]
	s.wait(func() {
		s.toggle(core.PanelHub)
		in, x, y := s.middle(t, first)
		p.put(x, y)
		send(in, x, y, wmMouseMove)
		if s.hover.key != first {
			t.Errorf("on %v", s.hover)
			return
		}
		s.state.Store(&less)
		s.update()
		if s.hover.key != second {
			t.Errorf("the next window is under the pointer, and the shell thinks it is on %q", s.hover.key)
			return
		}
		r := s.surfaces[core.PanelHub].places
		s.state.Store(&less)
		// Where its x has just come up: pressed at once, let go when it is old.
		f := s.surfaces[core.PanelHub]
		b := s.phys(r[at(r, second)].r)
		cx, cy := b.r-int32(s.px(12)), b.b-int32(s.px(10))
		send(f.input, cx, cy, wmMouseMove, wmLButtonDown)
		s.young[second+"/x"] -= youngFor
		send(f.input, cx, cy, wmLButtonUp)
	})
	eventually(t, "the click counts", h.did(core.Action{Kind: "window", ID: strings.TrimPrefix(second, "w:")}))
}

// The screenshot begins when no panel is on the screen any more.
func TestShotAfterPanels(t *testing.T) {
	ownPointer(t, -9000, -9000)
	for style, panel := range map[core.Style]string{core.Hub: core.PanelHub, core.Bar: core.PanelActions} {
		seen := make(chan string, 1)
		var s *Shell
		h := &actingHost{fakeHost: &fakeHost{st: quietDemo()}}
		h.do = func() {
			s.wait(func() {
				what := ""
				for id, f := range s.surfaces {
					if id != "bead" && id != "notch" {
						what += fmt.Sprintf(" %s (gone %v)", id, f.gone != 0 && f.gone <= clock())
					}
				}
				seen <- what
			})
		}
		s, err := openHost(t, core.Settings{Style: style}, h)
		if err != nil {
			t.Fatal(err)
		}
		s.wait(func() {
			s.toggle(panel)
			s.act(core.Action{Kind: "switch", ID: "shot", Value: 1})
			if s.desk.Called || len(s.desk.Open) != 0 {
				t.Errorf("%s: %v stays", style, s.desk.Open)
			}
		})
		select {
		case what := <-seen:
			if strings.Contains(what, "gone false") {
				t.Errorf("%s: the picture is taken with%s on the screen", style, what)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: no screenshot", style)
		}
		s.Close()
	}
}

func openHost(t *testing.T, set core.Settings, h core.Host) (*Shell, error) {
	t.Helper()
	s, err := Open(Options{Settings: set, Scene: scene.Build, Host: h})
	if err == nil {
		t.Cleanup(s.Close)
		s.wait(func() { s.measuring++; s.full = false; s.update() })
	}
	return s, err
}

// Choosing a window in the rail's previews closes them, and one that was about to open doesn't.
func TestFlyGoesWithChoice(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	st := quietDemo()
	s, h := openReal(t, core.Settings{Style: core.Rail}, st)
	app := st.Windows[0].App
	s.wait(func() {
		s.callIn(false)
		in, x, y := s.middle(t, "app:"+app)
		p.put(x, y)
		send(in, x, y, wmMouseMove)
		s.onTimer(timerFly)
		if !s.shown(core.PanelFly) || s.desk.held() {
			t.Error("no previews")
			return
		}
		s.act(core.Action{Kind: "window", ID: "7"})
		if s.shown(core.PanelFly) {
			t.Error("they stay over the window that was chosen")
		}
		s.setHover(spot{})
		s.setHover(spot{"rail", "app:" + app})
		s.act(core.Action{Kind: "app", ID: app})
		if s.alarms.at[timerFly] != 0 {
			t.Error("they open right after a click on the icon")
		}
		// Beside an open launcher they don't come, and don't take its text.
		s.toggle(core.PanelLauncher)
		s.desk.typed('n')
		s.onTimer(timerFly)
		if s.desk.IsOpen(core.PanelFly) || s.desk.Query != "n" {
			t.Errorf("open %v, typed %q", s.desk.Open, s.desk.Query)
		}
	})
	eventually(t, "the window is chosen", h.did(core.Action{Kind: "window", ID: "7"}))
}

// failingHost refuses everything.
type failingHost struct {
	*fakeHost
	err error
}

func (h *failingHost) Act(a core.Action) error { h.fakeHost.Act(a); return h.err }

// A click that failed says why, for a moment. A slider too.
func TestFailedClickSays(t *testing.T) {
	ownPointer(t, -9000, -9000)
	h := &failingHost{&fakeHost{st: quietDemo()}, errors.New("that app is gone")}
	s, err := openHost(t, core.Settings{Style: core.Float}, h)
	if err != nil {
		t.Fatal(err)
	}
	says := func(want string) func() bool {
		return func() (ok bool) {
			s.wait(func() {
				f := s.surfaces["say"]
				if ok = s.desk.Say == want && (want == "") == (f == nil || f.gone != 0); ok && f != nil && want != "" {
					ok = f.places[at(f.places, "say/t")].Node.Text == want
				}
			})
			return ok
		}
	}
	for what, do := range map[string]func(){
		"a click":  func() { s.act(core.Action{Kind: "app", ID: "x"}) },
		"a slider": func() { s.setLevel("volume", 0.3) },
	} {
		s.wait(do)
		eventually(t, what+" says why it failed", says("That app is gone"))
		s.wait(func() {
			if left := s.alarms.at[timerSay] - clock(); left <= 0 || left > sayFor {
				t.Errorf("%s: it goes in %v", what, left)
			}
			s.stopTimer(timerSay)
			s.onTimer(timerSay)
		})
		eventually(t, "and no more", says(""))
	}
}

// The menu's words come from what the shell knows. Taskbar.Shown can wait for Explorer, and the shell's thread with it.
func TestMenuNeedsNoExplorer(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	s.wait(func() {
		s.mu.Lock()
		s.tray = &core.Taskbar{} // it says that it isn't shown
		s.mu.Unlock()
		defer func() { s.mu.Lock(); s.tray = nil; s.mu.Unlock() }()
		for _, gone := range []bool{true, false} {
			s.trayGone = gone
			if items, _ := s.menuItems(nil); !strings.HasPrefix(items[0].text, "Show Windows taskbar") || items[0].checked == gone {
				t.Errorf("hidden %v: %+v", gone, items[0])
			}
		}
	})
}

// A panel closes under a pointer that rests at the edge that opens it: it stays closed until the pointer has been away.
func TestEdgeStaysShut(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Hub}, quietDemo())
	for how, shut := range map[string]func(x, y int32){
		"a click on the veil": func(x, y int32) { send(s.surfaces["veil"].input, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp) },
		"the Win key":         func(x, y int32) { s.key(core.KeyToggle, 0) },
		"Esc":                 func(x, y int32) { s.keyDown(0x1B) },
		"a click elsewhere":   func(x, y int32) { s.keyboard = true; s.control(wmActivate, 0, 0) },
	} {
		var x, y int32
		s.wait(func() {
			e := s.edges[0]
			x, y = e.r.l+300, e.r.b-1
			s.toggle(core.PanelHub)
			p.put(x, y)
			if shut(x, y); s.desk.IsOpen(core.PanelHub) {
				t.Errorf("%s doesn't close it", how)
				return
			}
			send(e.hwnd, x, y, wmMouseMove) // Windows: the edge is under the pointer now
			if s.edge != nil {
				t.Errorf("%s: the edge opens it again", how)
			}
		})
		time.Sleep(4 * dwellAtEdge)
		s.wait(func() {
			if s.desk.IsOpen(core.PanelHub) {
				t.Errorf("%s: it comes back by itself", how)
			}
		})
		p.put(x, y-500)
		time.Sleep(4 * asideFor)
		s.wait(func() {
			e := s.edges[0]
			p.put(x, y)
			if send(e.hwnd, x, y, wmMouseMove); s.edge != e {
				t.Errorf("%s: the edge doesn't notice the pointer when it comes again", how)
			}
			s.edgeHeld()
			if !s.desk.IsOpen(core.PanelHub) || s.came.r.r-s.came.r.l > int32(s.px(30)) {
				t.Errorf("%s: open %v, and clicks count for the edge in %v", how, s.desk.Open, s.came.r)
			}
			s.desk.closeAll()
			p.put(x, y-500)
			s.update()
		})
		time.Sleep(3 * asideFor)
	}
}

// The sidecar from the screen's edge comes for the pointer alone: not in passing, without the keyboard, and it goes with the pointer.
// Someone who clicks in it keeps it.
func TestSideByPointer(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Rail}, quietDemo())
	var x, y int32
	open := func() (on bool) { s.wait(func() { on = s.desk.IsOpen(core.PanelSide) }); return on }
	bring := func() {
		s.wait(func() {
			e := s.edges[slices.IndexFunc(s.edges, func(e *edge) bool { return e.Panel == core.PanelSide })]
			e.rested = false
			x, y = e.r.r-1, (e.r.t+e.r.b)/2
			p.put(x, y)
			send(e.hwnd, x, y, wmMouseMove)
			if at := s.alarms.at[timerDwell] - clock(); at < dwellAtSide-20*time.Millisecond {
				t.Errorf("it waits %v: that is where a scroll bar is", at)
			}
			s.edge = e
			s.edgeHeld()
			s.stopTimer(timerDwell)
		})
	}
	bring()
	s.wait(func() {
		if !s.desk.IsOpen(core.PanelSide) || s.desk.held() {
			t.Error("it doesn't open, or takes the keyboard from what is typed into")
		}
	})
	time.Sleep(2 * leaveAfter)
	if !open() {
		t.Error("it goes though the pointer is at its edge")
	}
	p.put(x-900, y)
	eventually(t, "it goes with the pointer", func() bool { s.wait(func() { s.timerBy(timerLeave, leaveAfter) }); return !open() })
	p.put(x-900, y)
	time.Sleep(3 * asideFor)
	bring()
	s.wait(func() { // on to another part of the shell
		s.callIn(false)
		_, rx, ry := s.middle(t, "orb")
		p.put(rx, ry)
		if s.left(); s.desk.IsOpen(core.PanelSide) || !s.desk.Called {
			t.Errorf("the pointer is on the rail: open %v, in %v", s.desk.Open, s.desk.Called)
		}
		p.put(x-900, y)
	})
	p.put(x, y-500)
	time.Sleep(3 * asideFor)
	bring()
	s.wait(func() {
		in, x, y := s.middle(t, "side/when")
		p.put(x, y)
		send(in, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
		if !s.desk.held() || !s.desk.Calendar {
			t.Error("a click in it doesn't keep it")
		}
	})
}

// waited says how long the last coming-in waited on purpose. It is noted as that begins: the record lets go of it as soon as the screen seems to
// show no frames, which a busy PC's does for a moment.
func waited(s *Shell) func() time.Duration {
	last := time.Duration(0) // UI thread only
	s.wait(func() {
		build := s.opt.Scene
		s.opt.Scene = func(a core.Settings, b core.Screen, c core.State, ui core.UI) core.Frame {
			if s.pace.act != nil && s.pace.act.it.Kind == "in" {
				last = s.pace.act.it.Wait
			}
			return build(a, b, c, ui)
		}
	})
	return func() (d time.Duration) {
		s.wait(func() { d, last = last, 0 })
		return d
	}
}

// A pointer that passes the notch or its edge brings nothing, the one that stays does, after the wait that waitAt says. A click does
// always: at once, but for style B, whose island would come over what was clicked (tapWait).
func TestPassingNotch(t *testing.T) {
	was := monitorAt
	defer func() { monitorAt = was }()
	other := atomic.Bool{}
	monitorAt = func(int32, int32) bool { return other.Load() }
	p := ownPointer(t, -9000, -9000)
	for _, style := range []core.Style{core.Float, core.Bar, core.Rail} {
		s, _ := openReal(t, core.Settings{Style: style}, quietDemo())
		called, wait := func() (on bool) { s.wait(func() { on = s.desk.Called }); return on }, waited(s)
		touch := func(edge bool, msg uint32) {
			var h uintptr
			var x, y int32
			s.wait(func() {
				n := s.surfaces["notch"]
				n.aside, n.rested = false, false
				r := n.blocked[0]
				x, y = (r.l+r.r)/2, (r.t+r.b)/2
				h = n.input
				for _, e := range s.edges {
					if e.rested, e.aside = false, false; edge && e.Panel == "" {
						h, x, y = e.hwnd, min(max(x, e.r.l), e.r.r-1), min(max(y, e.r.t), e.r.b-1)
					}
				}
				p.put(x, y)
				s.pressedNow()
			})
			send(h, x, y, msg) // a turn of its own, as Windows' messages are: the wait is booked from it on
		}
		rest := func() {
			p.put(-9000, -9000)
			time.Sleep(3 * asideFor)
			s.wait(func() { s.desk.Called, s.inside, s.edge = false, false, nil; s.update() })
		}
		for _, behind := range []bool{true, false} { // another screen behind the edge
			other.Store(behind)
			want := waitAt(style, "", true, behind)
			for _, edge := range []bool{false, true} { // two ways in: the notch, and the screen's edge on the same rows
				touch(edge, wmMouseMove)
				if called() {
					t.Errorf("%s: a pointer that passes brings it (edge %v)", style, edge)
				}
				p.put(-9000, -9000)
				time.Sleep(want + 60*time.Millisecond)
				if called() {
					t.Errorf("%s: it comes for a pointer that has passed (edge %v)", style, edge)
				}
				var w time.Duration
				for try := 0; try < 3 && (try == 0 || w > want+20*time.Millisecond); try++ { // a busy PC is late now and then, not each time
					rest()
					touch(edge, wmMouseMove)
					eventually(t, fmt.Sprintf("%s comes for one that stays (edge %v)", style, edge), called)
					if w = wait(); w < want {
						break
					}
				}
				if w < want || w > want+20*time.Millisecond {
					t.Errorf("%s: it waits for %v, not %v (edge %v, a screen behind it %v)", style, w, want, edge, behind)
				}
				rest()
			}
		}
		// A click during the wait was for the window there: nothing comes until the pointer has been away.
		touch(false, wmMouseMove)
		s.wait(func() { s.sawClick = true })
		eventually(t, string(style)+": the wait is over", func() (over bool) { s.wait(func() { over = s.alarms.at[timerDwell] == 0 }); return over })
		if called() {
			t.Errorf("%s: it comes over what was clicked", style)
		}
		rest()
		touch(false, wmMouseMove)
		eventually(t, string(style)+" comes again once the pointer has been away", called)
		rest()
		s.wait(func() { // a tap, without the click that it passes on
			n := s.surfaces["notch"]
			if s.called(n, true); s.desk.Called != (tapWait(style) == 0) {
				t.Errorf("%s: called at once by a tap: %v", style, s.desk.Called)
			}
		})
		eventually(t, string(style)+" comes for a tap, though the pointer is away", called)
		s.Close()
	}
}

// On the bare edge beside the notch the pointer has to stand. One that goes along it brings nothing, however long that takes.
func TestAlongTheEdge(t *testing.T) {
	was := monitorAt
	defer func() { monitorAt = was }()
	monitorAt = func(int32, int32) bool { return false }
	for _, style := range []core.Style{core.Float, core.Rail} { // style B's edge is no longer than its notch
		p := ownPointer(t, -9000, -9000)
		s, _ := openReal(t, core.Settings{Style: style}, quietDemo())
		called, wait := func() (on bool) { s.wait(func() { on = s.desk.Called }); return on }, waited(s)
		var e box4
		step := int32(0)
		touch := func() (x, y int32) {
			s.wait(func() {
				i := slices.IndexFunc(s.edges, func(e *edge) bool { return e.Panel == "" })
				e, step = s.edges[i].r, int32(s.px(dwellNear))+2
				x, y = e.l, e.t
				if style == core.Rail {
					y += 20
				} else {
					x += 20
				}
				p.put(x, y)
				send(s.edges[i].hwnd, x, y, wmMouseMove)
			})
			return x, y
		}
		x, y := touch()
		late := false
		for from := clock(); clock()-from < 3*dwellAtEdge; {
			if style == core.Rail {
				y += step
			} else {
				x += step
			}
			p.put(x, y)
			at := clock()
			time.Sleep(20 * time.Millisecond)
			late = late || clock()-at > dwellAtEdge/2 // a busy PC: the pointer stood
		}
		if called() && !late {
			t.Errorf("%s: a pointer that goes along the edge brings it", style)
		}
		if !late {
			eventually(t, string(style)+" comes when it stands", called)
			if w := wait(); w < dwellAtEdge || w > dwellAtEdge+40*time.Millisecond {
				t.Errorf("%s: it waits for %v from where the pointer stood", style, w)
			}
		}
		s.Close()
	}
}

// The middle button: another window of an app, a preview's window closed, and nothing when it is let go elsewhere.
func TestMiddleClickLive(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	st := quietDemo()
	s, h := openReal(t, core.Settings{Style: core.Rail}, st)
	app, other := "app:"+st.Windows[0].App, "orb"
	s.wait(func() {
		s.callIn(false)
		in, x, y := s.middle(t, app)
		_, ox, oy := s.middle(t, other)
		p.put(x, y)
		send(in, x, y, wmMouseMove, wmMButtonDown)
		send(in, ox, oy, wmMButtonUp) // on something else
		send(in, x, y, wmMButtonUp)   // without its press
		send(in, ox, oy, wmMButtonDown, wmMButtonUp)
		if len(s.desk.Open) != 0 {
			t.Errorf("it opens %v", s.desk.Open)
		}
		send(in, x, y, wmMButtonDown, wmMouseLeave, wmMButtonUp) // it was away meanwhile
	})
	time.Sleep(100 * time.Millisecond)
	if got := h.all(); len(got) != 0 {
		t.Errorf("it does %+v", got)
	}
	s.wait(func() {
		in, x, y := s.middle(t, app)
		send(in, x, y, wmMouseMove, wmMButtonDown, wmMButtonUp)
	})
	eventually(t, "a new window", h.did(core.Action{Kind: "app", ID: st.Windows[0].App, Arg: "new"}))
	win := fmt.Sprint(st.Windows[0].HWND)
	s.wait(func() {
		s.toggle(core.PanelFly)
		s.desk.FlyApp = st.Windows[0].App
		s.update()
		in, x, y := s.middle(t, "w:"+win)
		p.put(x, y)
		send(in, x, y, wmMouseMove, wmMButtonDown, wmMButtonUp)
	})
	eventually(t, "the window is closed", h.did(core.Action{Kind: "closeWindow", ID: win}))
	if n := len(h.all()); n != 2 {
		t.Errorf("%d actions: %+v", n, h.all())
	}
}

// The wheel over the status changes the volume and says so; not where there is none, and not down from a muted one.
func TestWheelOnStatus(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	for style, key := range map[core.Style]string{core.Float: "tray", core.Bar: "tray", core.Rail: "rail/status"} {
		for _, c := range []struct {
			l       core.Level
			notches int16
			set     bool
			say     string
		}{
			{core.Level{Value: 0.41, OK: true}, 1, true, "Volume 45 %"},
			{core.Level{Value: 0.41, OK: true}, -1, true, "Volume 37 %"},
			{core.Level{Value: 0.41, OK: true, Muted: true}, -1, false, ""},
			{core.Level{}, 1, false, ""},
		} {
			st := quietDemo()
			st.Volume = c.l
			s, h := openReal(t, core.Settings{Style: style, Rest: core.RestAlways}, st)
			s.wait(func() {
				in, x, y := s.middle(t, key)
				p.put(x, y)
				procSendMessageW.Call(in, wmMouseWheel, uintptr(uint32(uint16(c.notches*120))<<16), uintptr(uint32(uint16(x))|uint32(uint16(y))<<16))
				if s.desk.Say != c.say || s.shown("say") != (c.say != "") {
					t.Errorf("%s, %+v: it says %q, not %q", style, c.l, s.desk.Say, c.say)
				}
				if got := s.now().Volume; (got != c.l) != c.set {
					t.Errorf("%s, %+v: now it is %+v", style, c.l, got)
				}
			})
			if c.set {
				eventually(t, string(style)+": the PC is told", func() bool {
					all := h.all()
					return len(all) == 1 && all[0].Kind == "volume"
				})
			}
			s.Close()
		}
	}
}

// Win is held: the dock with the numbers in every style, and gone with the key. A number acts without taking the keyboard.
func TestNumbersLive(t *testing.T) {
	was := WinHeld
	defer func() { WinHeld = was }()
	held := atomic.Bool{}
	WinHeld = held.Load
	ownPointer(t, -9000, -9000)
	st := quietDemo()
	apps := core.DockApps(st)
	for _, style := range core.Styles()[1:] {
		s, h := openReal(t, core.Settings{Style: style, TakeKeys: true}, st)
		key := func(m core.KeyMsg, arg uintptr) { procSendMessageW.Call(s.ctl, wmKey, uintptr(m), arg) }
		num := func() (on bool) {
			s.wait(func() {
				for _, f := range s.surfaces {
					on = on || f.gone == 0 && at(f.places, "app:"+apps[0].ID+"/num") >= 0
				}
			})
			return on
		}
		if fullScreenApp(mainScreenNow().mon) {
			t.Log("a full-screen app or the lock screen is in front: the numbers rightly stay away, only the rest is tested")
		} else {
			held.Store(true)
			key(core.KeyWinDown, 0)
			if num() {
				t.Errorf("%s: a tap would show them", style)
			}
			eventually(t, string(style)+": the numbers", num)
			key(core.KeyApp, 1)
			if !num() {
				t.Errorf("%s: they go after the first", style)
			}
			held.Store(false) // the release got lost
			eventually(t, string(style)+": they go with the key", func() bool { return !num() })
			key(core.KeyToggle, 0)
			s.wait(func() {
				if len(s.desk.Open) != 0 {
					t.Errorf("%s: letting go opens %v", style, s.desk.Open)
				}
			})
			eventually(t, "the first app", h.did(core.Action{Kind: "app", ID: apps[0].ID}))
		}
		key(core.KeyAppNew, 2)
		eventually(t, "another one of the second", h.did(core.Action{Kind: "app", ID: apps[1].ID, Arg: "new"}))
		had := len(h.all())
		key(core.KeyApp, 200)
		time.Sleep(30 * time.Millisecond)
		if len(h.all()) != had || s.keyboard {
			t.Errorf("%s: there is no such app, or the keyboard is taken", style)
		}
		for _, m := range []core.KeyMsg{core.KeyActions, core.KeyNotices, core.KeyOverview} {
			panel := core.KeyPanel(style, m)
			key(m, 0)
			s.wait(func() {
				if !s.shown(panel) || !slices.Equal(s.desk.Open, []string{panel}) && style != core.Bar {
					t.Errorf("%s: key %d shows %v", style, m, s.desk.Open)
				}
			})
			key(m, 0)
			s.wait(func() {
				if s.desk.IsOpen(panel) {
					t.Errorf("%s: %s stays", style, panel)
				}
			})
		}
		s.Close()
	}
}

// The button for the Windows taskbar: it comes, what lies over it goes, and it is hidden again when the pointer is gone. The Taskbar here
// is one that does nothing.
func TestPeekLive(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	h := &failingHost{&fakeHost{st: quietDemo()}, core.ErrTaskbar}
	s, err := openHost(t, core.Settings{Style: core.Float}, h)
	if err != nil {
		t.Fatal(err)
	}
	var shows, on atomic.Bool
	s.wait(func() {
		s.turn = func(_ *core.Taskbar, peek bool) { shows.Store(peek) }
		s.trayHas = func(_ *core.Taskbar, x, y int32) bool { return on.Load() }
		s.startPeek(s.pointedBox(), true)
		if s.peek.on || !strings.Contains(s.desk.Say, "already") {
			t.Errorf("nothing is hidden, and the button says %q", s.desk.Say)
		}
		s.mu.Lock()
		s.tray, s.trayGone = &core.Taskbar{}, true
		s.mu.Unlock()
		// The taskbar's place is the shell's now: where this PC's taskbar shows, the dock would stand above it, and have no reason to go.
		env := s.env
		env.area = env.mon
		s.rebuild(env)
	})
	defer s.wait(func() { s.mu.Lock(); s.tray = nil; s.mu.Unlock() })
	click := func(key string) {
		s.wait(func() {
			if !s.desk.IsOpen(core.PanelTray) {
				s.toggle(core.PanelTray)
			}
			in, x, y := s.middle(t, key)
			p.put(x, y)
			send(in, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
		})
	}
	for _, key := range []string{"others/bar", "tray:" + quietDemo().Tray[0].ID} { // its own button, and an icon only the taskbar can click
		click(key)
		eventually(t, key+": the taskbar comes", shows.Load)
		time.Sleep(peekGrace + 300*time.Millisecond)
		s.wait(func() {
			if !shows.Load() || !s.peek.on {
				t.Errorf("%s: it goes though the pointer is still there", key)
			}
			s.measuring-- // it says no to the keyboard too
			wants := s.wantsKeyboard()
			s.measuring++
			if s.shown("dock") || !s.shown(core.PanelTray) || wants {
				t.Errorf("%s: the dock lies over it: %v, the panel is there: %v, the keyboard is taken from it: %v (the taskbar is in %v)",
					key, s.shown("dock"), s.shown(core.PanelTray), wants, s.peekBar)
			}
			p.put((s.env.mon.l+s.env.mon.r)/2, s.env.mon.b-5)
			on.Store(true)
		})
		time.Sleep(peekGrace + 300*time.Millisecond)
		if !shows.Load() {
			t.Errorf("%s: it goes from under the pointer", key)
		}
		on.Store(false)
		p.put(-9000, -9000)
		eventually(t, key+": it is hidden again", func() bool { return !shows.Load() })
		s.wait(func() {
			if s.peek.on || len(s.desk.Open) != 0 {
				t.Errorf("%s: left open: %v", key, s.desk.Open)
			}
		})
	}
	// Resting on the button is enough, and whatever ends the shell's being there ends it.
	for what, end := range map[string]func(){
		"the shell is hidden": func() { s.hide(true); s.desk.Hidden = false },
		"all is made again":   func() { s.rebuild(s.env) },
	} {
		s.wait(func() {
			s.toggle(core.PanelTray)
			in, x, y := s.middle(t, "others/bar")
			p.put(x, y)
			send(in, x, y, wmMouseMove)
			if s.alarms.at[timerPoint] == 0 {
				t.Error("resting on the button isn't noticed")
			}
			s.onTimer(timerPoint)
			if !s.peek.on {
				t.Error("resting on the button does nothing")
			}
			if end(); s.peek.on {
				t.Errorf("%s, and the taskbar stays", what)
			}
			s.desk.closeAll()
			s.update()
		})
		eventually(t, what+": hidden again", func() bool { return !shows.Load() })
	}
}

// A click on the button comes from a panel that has the keyboard: it is given back before the taskbar is shown, and not taken again
// before the taskbar has given it to the user's window.
func TestPeekGivesKeyboardBack(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	hold := make(chan struct{})
	var free sync.Once
	letGo := func() { free.Do(func() { close(hold) }) }
	defer letGo()
	s.wait(func() {
		s.turn = func(_ *core.Taskbar, peek bool) {
			if !peek {
				<-hold
			}
		}
		s.trayHas = func(*core.Taskbar, int32, int32) bool { return false }
		s.mu.Lock()
		s.tray, s.trayGone = &core.Taskbar{}, true
		s.mu.Unlock()
	})
	defer s.wait(func() { s.mu.Lock(); s.tray = nil; s.mu.Unlock() })
	wants := func() bool { // measuring says no to the keyboard too
		s.measuring--
		defer func() { s.measuring++ }()
		return s.wantsKeyboard()
	}
	s.wait(func() {
		s.toggle(core.PanelTray)
		s.keyboard = true
		s.startPeek(s.pointedBox(), true)
		if s.keyboard {
			t.Error("the taskbar comes while the shell has the keyboard")
		}
		s.endPeek()
		if s.desk.closeAll(); s.desk.held() {
			t.Error("still open")
			return
		}
		s.toggle(core.PanelTray)
		if !s.desk.held() || wants() {
			t.Error("the shell takes the keyboard while the taskbar has it")
		}
	})
	letGo()
	eventually(t, "the keyboard may come again", func() (ok bool) { s.wait(func() { ok = wants() }); return ok })
}

// The same with real windows: what is in front when the taskbar is to come is the user's window.
func TestPeekReturnsToApp(t *testing.T) {
	screenOn(t)
	app := anApp(t, 40)
	s := typed(t, &fakeHost{st: quietDemo()})
	seen := make(chan uintptr, 1)
	s.wait(func() {
		s.turn = func(_ *core.Taskbar, peek bool) {
			if peek {
				seen <- inFront()
			}
		}
		s.trayHas = func(*core.Taskbar, int32, int32) bool { return true }
		s.mu.Lock()
		s.tray, s.trayGone = &core.Taskbar{}, true
		s.mu.Unlock()
		s.startPeek(s.pointedBox(), true)
	})
	defer s.wait(func() { s.endPeek(); s.mu.Lock(); s.tray = nil; s.mu.Unlock() })
	if h := <-seen; h != app && h != 0 { // 0: Windows is changing over, Peek waits for that
		t.Errorf("in front is %x, not the app %x", h, app)
	}
}

// The host hears of a page from the running shell, also when that hides, is made again, and ends.
func TestPageToldLive(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, h := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	page := func(id string, on float64) core.Action { return core.Action{Kind: "page", ID: id, Value: on} }
	want := []core.Action{}
	hears := func(what string, more ...core.Action) {
		t.Helper()
		want = append(want, more...)
		time.Sleep(60 * time.Millisecond)
		if got := h.all(); !slices.Equal(got, want) {
			t.Errorf("%s: %+v, want %+v", what, got, want)
		}
	}
	s.wait(func() { s.toggle(core.PanelActions); s.act(core.Action{Kind: "page", ID: core.PageWifi}) })
	hears("opened", page(core.PageWifi, 1))
	s.wait(func() { s.rebuild(s.env) })
	hears("made again")
	s.wait(func() { s.desk.Hidden = true; s.update() })
	hears("hidden", page(core.PageWifi, 0))
	s.wait(func() { s.desk.Hidden = false; s.update() })
	hears("back", page(core.PageWifi, 1))
	s.wait(func() {
		s.act(core.Action{Kind: "month", Value: 1})
		s.act(core.Action{Kind: "month", Value: 1})
		if s.desk.Month != 2 {
			t.Errorf("month %d", s.desk.Month)
		}
		if s.act(core.Action{Kind: "month"}); s.desk.Month != 0 {
			t.Errorf("today is month %d", s.desk.Month)
		}
	})
	hears("the calendar is the renderer's own")
	s.Close()
	hears("ended", page(core.PageWifi, 0))
}

// Other programs ask Windows all the time whether a button was pressed, a wallpaper for one, and only the first to ask is told. The wait at an
// edge has to know of a click all the same.
func TestClickNoticed(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var was struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&was)))
	defer procSetCursorPos.Call(uintptr(was.x), uintptr(was.y))
	mon := readEnv(false).mon
	u := putUnder(mon) // nothing of the user's can be hit
	defer u.end()
	s, _ := openReal(t, core.Settings{Style: core.Hub}, quietDemo()) // where the pointer may be anywhere during the wait
	procSetCursorPos.Call(uintptr((mon.l+mon.r)/2+300), uintptr((mon.t+mon.b)/2))
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
				buttons(0x8001)
			}
		}
	}()
	for range 5 {
		s.wait(func() { s.timer(timerDwell, time.Minute); s.watchClicks() })
		time.Sleep(20 * time.Millisecond)
		press(0x2, 0x4)
		time.Sleep(40 * time.Millisecond)
		first, second := false, true
		s.wait(func() { first, second = s.pressedNow(), s.pressedNow() })
		if !first || second {
			t.Fatalf("a click: %v, and once more %v", first, second)
		}
	}
	s.wait(func() { s.stopTimer(timerDwell) }) // the wait is over
	time.Sleep(3 * clickEvery)
	s.wait(func() {
		if s.alarms.at[timerClicks] != 0 {
			t.Error("the buttons are still looked at")
		}
	})
}

// A finger comes without a move, while the shell still has the pointer on another part: the tap counts.
func TestClickWithoutMove(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	s.wait(func() {
		s.callIn(false)
		d := s.surfaces["dock"]
		x, y := s.phys(d.R).l+3, s.phys(d.R).b-3
		p.put(x, y)
		send(d.input, x, y, wmMouseMove)
		if s.on != "dock" {
			t.Errorf("the pointer is on %q", s.on)
			return
		}
		r := s.phys(s.surfaces["tray"].R)
		send(s.surfaces["tray"].input, r.l+60, (r.t+r.b)/2, wmLButtonDown, wmLButtonUp)
		if !s.desk.IsOpen(core.PanelStatus) {
			t.Error("a tap on the status capsule opens nothing")
		}
	})
}

// The look at the Windows taskbar belongs to the button that was clicked, also when Windows said between press and release that the pointer
// has left it: the taskbar would stay for as long as the pointer rests anywhere.
func TestPeekIsTheButtons(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	defer s.wait(func() { s.mu.Lock(); s.tray = nil; s.mu.Unlock() })
	s.wait(func() {
		s.turn = func(*core.Taskbar, bool) {}
		s.trayHas = func(*core.Taskbar, int32, int32) bool { return false }
		s.mu.Lock()
		s.tray, s.trayGone = &core.Taskbar{}, true
		s.mu.Unlock()
		s.toggle(core.PanelTray)
		in, x, y := s.middle(t, "others/bar")
		send(in, x, y, wmMouseMove, wmLButtonDown, wmMouseLeave, wmLButtonUp)
		if !s.peek.on || !s.peek.from.has(x, y) {
			t.Errorf("on %v, for a pointer in %v and not at the button (%d, %d)", s.peek.on, s.peek.from, x, y)
		}
	})
	time.Sleep(peekGrace + 300*time.Millisecond)
	s.wait(func() {
		if s.peek.on {
			t.Error("it stays without a pointer")
		}
	})
}

// The style comes in under a pointer that rests at the screen's edge: the name of the app that happens to be there doesn't pop up beside
// it, and the style stands still. With the first move it does.
func TestNothingFliesUnasked(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	var was struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&was)))
	defer procSetCursorPos.Call(uintptr(was.x), uintptr(was.y))
	defer putUnder(readEnv(false).mon).end()
	s, _ := openReal(t, core.Settings{Style: core.Rail}, quietDemo())
	fly := func() (on bool) { s.wait(func() { on = s.desk.IsOpen(core.PanelFly) }); return on }
	key := "app:" + quietDemo().Apps[0].ID
	x, y := int32(0), int32(0)
	s.wait(func() {
		if f := s.parked["rail"]; f != nil {
			r := s.phys(f.places[at(f.places, key)].r)
			x, y = s.env.mon.l+4, (r.t+r.b)/2
		}
	})
	if y == 0 {
		t.Fatal("no rail made ahead")
	}
	procSetCursorPos.Call(uintptr(x), uintptr(y))
	s.wait(func() { s.callIn(false) })
	eventually(t, "the pointer is on the app beside it", func() (on bool) {
		s.wait(func() { on = s.hover == spot{"rail", key} })
		return on
	})
	time.Sleep(2 * flyAfter)
	if fly() {
		t.Error("it opens though the pointer has only called the rail")
	}
	procSetCursorPos.Call(uintptr(x+4), uintptr(y))
	eventually(t, "it opens for a pointer that moves", fly)
}

// A message that another thread sends has the time of the last one that came through the queue: that isn't how long it waited.
func TestSentHasNoQueue(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	waited := time.Duration(-1)
	s.wait(func() { // the record has only what the screen showed, and behind the lock screen that is nothing: look at the opening itself too
		build := s.opt.Scene
		s.opt.Scene = func(a core.Settings, b core.Screen, c core.State, ui core.UI) core.Frame {
			if s.pace.act != nil && s.pace.act.it.Kind == "open" && waited < 0 {
				waited = s.pace.act.it.Queue
			}
			return build(a, b, c, ui)
		}
	})
	procPostMessageW.Call(s.ctl, wmKey, uintptr(core.KeyWinOver), 0)
	time.Sleep(700 * time.Millisecond)
	procSendMessageW.Call(s.ctl, wmKey, uintptr(core.KeyToggle), 0)
	time.Sleep(700 * time.Millisecond)
	s.wait(func() { s.desk.closeAll(); s.update() })
	seen := false
	for _, i := range s.Perf().Interactions {
		if i.Kind == "open" {
			seen = true
			if i.Queue > 100 {
				t.Errorf("%s waited %.0f ms", i.What, i.Queue)
			}
		}
	}
	s.wait(func() {
		if waited < 0 || waited > 100*time.Millisecond {
			t.Errorf("the opening waited %v", waited)
		}
	})
	if !seen && displayOn(t) && !locked() {
		t.Error("no opening in the record")
	}
}
