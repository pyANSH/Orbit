// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
	"orbit/internal/platform"
)

// openReal opens a real style with the mockups' content, away from the user's keyboard and in no full-screen app.
func openReal(t *testing.T, set core.Settings, st core.State) (*Shell, *fakeHost) {
	t.Helper()
	h := &fakeHost{st: st}
	s, err := Open(Options{Settings: set, Scene: scene.Build, Host: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.wait(func() { s.measuring++; s.full = false; s.update() })
	return s, h
}

func quietDemo() core.State { // nothing comes or moves by itself
	st := demo.State(time.Now())
	st.Media.Playing, st.Quiet = false, true
	return st
}

func (s *Shell) names() (out []string) {
	s.wait(func() {
		for id, f := range s.surfaces {
			if f.gone == 0 {
				out = append(out, id)
			}
		}
	})
	slices.Sort(out)
	return out
}

func screenOn(t *testing.T) {
	t.Helper()
	if platform.ScreenLocked() {
		t.Skip("the PC is locked")
	}
	if !displayOn(t) {
		t.Skip("the display is off")
	}
}

func pointerAway(t *testing.T, s *Shell) {
	t.Helper()
	over := false
	s.wait(func() {
		s.callIn(true)
		over = s.over(s.cursor())
		s.desk.Called = false
		s.update()
	})
	time.Sleep(500 * time.Millisecond)
	if over {
		t.Skip("the user's pointer is where the shell stands")
	}
}

// Styles A to C are only a notch until the pointer comes, and again a moment after it has left.
func TestNotchLive(t *testing.T) {
	was := monitorAt
	defer func() { monitorAt = was }()
	monitorAt = func(int32, int32) bool { return false } // no screen behind the edge (TestPassingNotch has one)
	for style, all := range map[core.Style][]string{core.Float: {"dock", "notch", "search", "tray"}, core.Bar: {"bar", "island", "notch", "tray"}, core.Rail: {"notch", "rail"}} {
		t.Run(string(style), func(t *testing.T) {
			p := ownPointer(t, -9000, -9000)
			s, _ := openReal(t, core.Settings{Style: style}, quietDemo())
			if got := s.names(); !slices.Equal(got, []string{"notch"}) {
				t.Fatalf("at rest: %v", got)
			}
			pointerAway(t, s)
			touch := func(buttons uintptr) {
				h, x, y := whereIs(t, s, "notch")
				s.wait(func() { r := s.surfaces["notch"].blocked[0]; p.put((r.l+r.r)/2, (r.t+r.b)/2) })
				procSendMessageW.Call(h, wmMouseMove, buttons, uintptr(uint32(uint16(x))|uint32(uint16(y))<<16))
			}
			touch(1)
			if got := s.names(); len(got) != 1 {
				t.Errorf("something dragged past it brings %v", got)
			}
			touch(0)
			eventually(t, "the pointer on the notch brings it", func() bool { return slices.Equal(s.names(), all) })
			// The pointer leaves: it goes, once, and stays away.
			p.put(-9000, -9000)
			from := time.Now()
			eventually(t, "back to the notch", func() bool { return len(s.names()) == 1 })
			if d := time.Since(from); d < leaveAfter/2 || d > 2*leaveAfter {
				t.Errorf("back after %v", d)
			}
			for range 10 {
				time.Sleep(50 * time.Millisecond)
				if got := s.names(); len(got) != 1 {
					t.Fatalf("it comes back by itself: %v", got)
				}
			}

			// An open panel keeps it. When that closes it goes too.
			s.do(func() { s.toggle(core.PanelLauncher) })
			time.Sleep(3 * leaveAfter)
			if got := s.names(); len(got) != len(all)+1 {
				t.Errorf("under an open launcher: %v", got)
			}
			s.do(func() { s.toggle(core.PanelLauncher) })
			eventually(t, "gone after its launcher", func() bool { return len(s.names()) == 1 })

			// The hotkey brings it, long enough to get there; pressed again it goes for good.
			s.do(s.flip)
			time.Sleep(2 * leaveAfter)
			if got := s.names(); !slices.Equal(got, all) {
				t.Errorf("a moment after the hotkey: %v", got)
			}
			s.do(s.flip)
			if got := s.names(); len(got) != 0 || !s.Stats().Hidden && !s.full {
				t.Errorf("put away: %v", got)
			}
			s.do(s.flip)
			if got := s.names(); !slices.Equal(got, all) {
				t.Errorf("and back: %v", got)
			}
			// A held slider or button keeps it whatever the pointer does.
			s.do(func() { s.byKey = false; s.dragging = true; s.restSoon() })
			time.Sleep(2 * leaveAfter)
			if got := s.names(); !slices.Equal(got, all) {
				t.Errorf("while something is dragged: %v", got)
			}
			s.do(func() { s.dragging = false; s.restSoon() })
			eventually(t, "back to the notch at last", func() bool { return len(s.names()) == 1 })
		})
	}
}

// ownsPoint says whether a window of this program is there: another one may lie over all of ours, a card or a toast.
func ownsPoint(x, y int32) bool {
	h, _, _ := procWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
	return pid == windows.GetCurrentProcessId()
}

// whose says which window of the shell has a point, on the shell's thread.
func whose(s *Shell, x, y int32) string {
	h, _, _ := procWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	for id, f := range s.surfaces {
		if f.input == h {
			return fmt.Sprintf("%s (sunk %v)", id, f.gone != 0)
		}
	}
	for _, e := range s.edges {
		if e.hwnd == h {
			return "the edge " + e.Edge.Edge
		}
	}
	if h == s.eat {
		return "the window that takes a second click"
	}
	return "no surface"
}

// ownerOf says the same from any thread, and only whether it is the shell's.
func ownerOf(x, y int32) (who string) {
	h, _, _ := procWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
	if who = fmt.Sprintf("window %#x", h); pid == windows.GetCurrentProcessId() {
		who += ", ours"
	}
	return who
}

// The small form stands there. The pointer on it makes it grow at once with nothing left to draw, under the pointer is the same as
// before, and a click there acts once. A moment after the pointer has left it is small again.
func TestSmallLive(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	var was struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&was)))
	defer procSetCursorPos.Call(uintptr(was.x), uintptr(was.y))
	u := putUnder(readEnv(false).mon)
	raw := hearPresses(t)
	defer raw.end()
	defer u.end()
	for style, c := range map[core.Style]struct{ small, whole []string }{
		core.Float: {[]string{"dock/small", "search/small", "tray/small"}, []string{"dock", "search", "tray"}},
		core.Bar:   {[]string{"bar/small", "island/small", "tray/small"}, []string{"bar", "island", "tray"}},
		core.Rail:  {[]string{"rail/small"}, []string{"rail"}},
	} {
		t.Run(string(style), func(t *testing.T) {
			s, h := openReal(t, core.Settings{Style: style, Rest: core.RestSmall}, quietDemo())
			mon := s.env.mon
			away := func() { procSetCursorPos.Call(uintptr((mon.l+mon.r)/2+300), uintptr((mon.t+mon.b)/2)) }
			is := func(want []string) func() bool { return func() bool { return slices.Equal(s.names(), want) } }
			away()
			eventually(t, "small", is(c.small))
			eventually(t, "all is made ahead", func() (ok bool) { s.wait(func() { ok = !s.warmed.IsZero() }); return ok })
			at := func(key string) (x, y int32) {
				s.wait(func() {
					for _, f := range s.surfaces {
						for _, p := range f.places {
							if p.Key == key && f.gone == 0 {
								r := s.phys(p.r)
								x, y = r.l+(r.r-r.l)/4, r.t+(r.b-r.t)/3
							}
						}
					}
				})
				if x == 0 {
					t.Fatalf("no %s in %v", key, s.names())
				}
				return x, y
			}
			point := func(x, y int32) { procSetCursorPos.Call(uintptr(x), uintptr(y)) }
			acts := func() int { h.mu.Lock(); defer h.mu.Unlock(); return len(h.acts) }
			keys := map[core.Style][]string{core.Float: {"app:files", "app:notes", "bell", "capsule", "orb"}, core.Bar: {"bar/start", "bar/status", "bell", "island"},
				core.Rail: {"app:files", "app:notes", "bell", "orb", "rail/status"}}[style]
			// The pointer has left: it is small again at once, without the wait that the first round has seen.
			shrink := func() {
				away()
				s.wait(func() { s.desk.closeAll(); s.desk.Called, s.inside = false, false; s.update() })
				time.Sleep(core.FadeClose + 60*time.Millisecond)
			}
			// Windows may bring no mouse input at all to windows this new for most of a second, and drops a press in that time: seen on a virtual
			// machine, with every window of ours listening. Only from then on is a lost click the shell's.
			var flows atomic.Bool
			s.wait(func() {
				s.heard = func(_ uintptr, msg uint32) {
					if msg == wmMouseMove {
						flows.Store(true)
					}
				}
			})
			x0, y0 := at(keys[0])
			moveMouse(x0, y0, mon)
			eventually(t, "the mouse reaches the shell", flows.Load)
			shrink()
			eventually(t, "small before the clicks", is(c.small))
			for i, key := range keys {
				hows, dropped := []string{"at once", "all waiting", "a moment later", "0 ms later", "30 ms later", "60 ms later", "120 ms later", "200 ms later"}, 0
				for next := 0; next < len(hows); next++ {
					how := hows[next]
					var after time.Duration
					n, _ := fmt.Sscanf(how, "%d ms", &after)
					timed := n == 1 // whatever the growth has come to by then
					// Not across the end of a minute: the clock is drawn anew then, a little after it.
					now := time.Now()
					if end := now.Truncate(time.Minute).Add(time.Minute); end.Sub(now) < time.Second {
						time.Sleep(end.Sub(now) + 300*time.Millisecond)
					}
					x, y := at(key)
					had := map[string]bool{}
					s.wait(func() {
						for k := range s.i.cache {
							had[k] = true
						}
					})
					minute, before := time.Now().Minute(), acts()
					busy, free := make(chan struct{}), make(chan struct{})
					together := how == "at once" || how == "all waiting"
					var trail []string // what the mouse brought to whom, for a click that does nothing
					s.wait(func() {
						s.heard = func(hwnd uintptr, msg uint32) {
							if msg < wmMouseMove || msg > wmMouseHWheel || len(trail) > 40 {
								return
							}
							name := fmt.Sprintf("%#x", hwnd)
							if hwnd == s.eat {
								name = "eat"
							}
							for id, f := range s.surfaces {
								if f.input == hwnd {
									name = fmt.Sprintf("%s (sunk %v, aside %v)", id, f.gone != 0, f.aside)
								}
							}
							trail = append(trail, fmt.Sprintf("%v %#x to %s", clock().Round(time.Millisecond), msg, name))
						}
					})
					if together { // the shell's thread finds the pointer and the click together
						s.do(func() { close(busy); <-free })
						<-busy
					}
					// As from a hand, in one stream with the press: SetCursorPos isn't input, and a press right behind it may come before the pointer does.
					if together { // with the click, below
					} else if timed {
						moveMouse(x, y, mon)
						time.Sleep(after * time.Millisecond)
					} else {
						point(x, y)
					}
					if how == "a moment later" {
						eventually(t, "it grows", is(c.whole))
						s.wait(func() {
							for k := range s.i.cache {
								if !had[k] && time.Now().Minute() == minute { // else that is the clock
									t.Errorf("%s: %q is drawn as it grows", key, k)
								}
							}
							for _, f := range s.surfaces {
								if f.gone == 0 && len(f.st.late) > 0 {
									t.Errorf("%s: it grows with %d texts missing", key, len(f.st.late))
								}
							}
							if n := s.node(s.hover); n != nil && n.ID != key {
								t.Errorf("the pointer was on %s, now it is on %s", key, n.ID)
							}
						})
					}
					ours, clicked, pressed := ownerOf(x, y), clock(), raw.n.Load()
					if together {
						clickAt(t, x, y, mon)
					} else {
						sendMouse(0x2, 0)
						sendMouse(0x4, 0)
					}
					if how == "all waiting" { // for sure: injected input takes a moment to get into the queue
						time.Sleep(40 * time.Millisecond)
					}
					close(free)
					// It does what it does, however long a busy PC takes, and then nothing more.
					var open []string
					app, want := strings.HasPrefix(key, "app:"), [2]int{0, 1}
					if app {
						want = [2]int{1, 0}
					}
					done := func() bool {
						s.wait(func() {
							// The preview of what the pointer rests on is not the click's.
							open = slices.DeleteFunc(slices.Clone(s.desk.Open), func(p string) bool { return p == core.PanelFly })
						})
						return app && acts() != before || !app && len(open) != 0
					}
					for !done() && clock()-clicked < 2*time.Second {
						time.Sleep(5 * time.Millisecond)
					}
					if d := clock() - clicked; d > 120*time.Millisecond {
						t.Logf("a click on %s %s does something after %v", key, how, d)
					}
					time.Sleep(60 * time.Millisecond)
					done()
					n = acts() - before
					if [2]int{n, len(open)} == want {
						if raw.n.Load() == pressed {
							t.Errorf("a click on %s %s works, and the listener beside it heard no press", key, how)
						}
					} else if n == 0 && len(open) == 0 && u.downs.Load() == 0 && raw.n.Load() == pressed && dropped < 2 {
						// No press ever was in Windows: nothing that a window could have lost.
						dropped++
						t.Logf("Windows made no press of the click on %s %s: once more", key, how)
						next--
						shrink()
						continue
					} else {
						var p struct{ x, y int32 }
						procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
						s.wait(func() {
							t.Errorf("a click on %s %s: %d actions, open %v; the pointer is %d, %d px off; the place was of %s before the click, after it of %s, and the window below got %d presses; "+
								"Windows made %d presses of it; clicks handed on so far %d; grown %v, the press came %v, on %q, over %v, press %v",
								key, how, n, open, p.x-x, p.y-y, ours, whose(s, x, y), u.downs.Load(), raw.n.Load()-pressed, s.handed, s.desk.Called, s.pressAt >= clicked, s.on, s.hover, s.press)
							t.Logf("clicked at %v, heard: %s", clicked.Round(time.Millisecond), strings.Join(trail, "; "))
						})
					}
					if u.downs.Load() != 0 {
						t.Errorf("a click on %s goes to the window below", key)
						u.downs.Store(0)
					}
					if i > 0 || how != "a moment later" {
						shrink()
						continue
					}
					s.wait(func() { s.desk.closeAll(); s.update() })
					time.Sleep(2 * leaveAfter)
					if got := s.names(); !slices.Contains(got, c.whole[0]) || slices.Contains(got, c.small[0]) {
						t.Errorf("under the pointer on %s it shrinks: %v", key, got)
					}
					away()
					from := time.Now()
					eventually(t, "small again", is(c.small))
					if d := time.Since(from); d < leaveAfter*3/4 || d > 2*leaveAfter {
						t.Errorf("small after %v", d)
					}
					time.Sleep(200 * time.Millisecond)
				}
			}

			// An open panel keeps it, and the hotkey makes it grow and then hides it.
			s.do(func() { s.toggle(core.PanelLauncher) })
			time.Sleep(leaveAfter * 3 / 2)
			if got := s.names(); !slices.Contains(got, c.whole[0]) || !slices.Contains(got, core.PanelLauncher) {
				t.Errorf("under an open launcher: %v", got)
			}
			s.do(func() { s.toggle(core.PanelLauncher) })
			eventually(t, "small after the launcher", is(c.small))
			s.do(s.flip)
			if !is(c.whole)() {
				t.Errorf("the hotkey brings %v", s.names())
			}
			s.wait(func() {
				if s.desk.At != (core.Point{}) {
					t.Errorf("it grew by a key, around %v", s.desk.At)
				}
			})
			s.do(s.flip)
			if got := s.names(); len(got) != 0 {
				t.Errorf("put away: %v", got)
			}
		})
	}
}

// Nothing shows at rest. The screen's edge brings the style in after a moment, the hotkey at once; in style D it opens the hub.
func TestRestNoneLive(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	var was struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&was)))
	defer procSetCursorPos.Call(uintptr(was.x), uintptr(was.y))
	u := putUnder(readEnv(false).mon)
	defer u.end()
	for _, style := range []core.Style{core.Float, core.Bar, core.Rail, core.Hub} {
		t.Run(string(style), func(t *testing.T) {
			s, _ := openReal(t, core.Settings{Style: style, Rest: core.RestNone}, quietDemo())
			mon := s.env.mon
			away := func() { procSetCursorPos.Call(uintptr((mon.l+mon.r)/2+300), uintptr((mon.t+mon.b)/2)) }
			away()
			nothing := func() bool { return len(s.names()) == 0 }
			eventually(t, "nothing shows", nothing)
			var e box4
			s.wait(func() {
				for _, x := range s.edges {
					if x.Panel == "" || style == core.Hub {
						e = x.r
					}
				}
			})
			x, y := (e.l+e.r)/2, (e.t+e.b)/2
			procSetCursorPos.Call(uintptr(x), uintptr(y))
			time.Sleep(dwellAtHub / 3)
			away()
			time.Sleep(3 * dwellAtEdge)
			if !nothing() {
				t.Errorf("passing the edge brings %v", s.names())
			}
			procSetCursorPos.Call(uintptr(x), uintptr(y))
			eventually(t, "the edge brings it", func() bool { return !nothing() })
			time.Sleep(leaveAfter * 3 / 2)
			if nothing() {
				t.Error("it goes though the pointer is still at the edge")
			}
			away()
			s.do(func() { s.desk.closeAll(); s.update() })
			eventually(t, "nothing again", nothing)
			s.do(s.flip)
			if nothing() || style == core.Hub && !slices.Contains(s.names(), core.PanelHub) {
				t.Errorf("the hotkey brings %v", s.names())
			}
			s.do(s.flip)
			if !nothing() || !s.Stats().Hidden {
				t.Errorf("pressed again: %v", s.names())
			}
			s.do(s.flip)
			if nothing() {
				t.Error("and a third time it doesn't come")
			}
		})
	}
}

// Style B's island gets smaller without a bounce, its pill with it, and larger with one.
func TestIslandCloses(t *testing.T) {
	st := quietDemo()
	st.Notices = nil
	s, _ := openReal(t, core.Settings{Style: core.Bar, Rest: core.RestAlways}, st)
	if s.env.still {
		t.Skip("Windows' animation effects are off")
	}
	time.Sleep(600 * time.Millisecond)
	for _, f := range []core.Feel{core.FeelOpen, core.FeelClose} {
		s.wait(func() {
			s.toggle(core.PanelIsland)
			parts := core.FeelMove
			if f == core.FeelClose {
				parts = f
			}
			su := s.surfaces["island"]
			for what, m := range map[string]mover{"size": su.st.top.size, "place": su.st.top.pos} {
				if m.rest || m.x.Period != f.Period || m.x.Damping != f.Damping {
					t.Errorf("open %v: its %s moves by %+v", s.desk.IsOpen(core.PanelIsland), what, m.x)
				}
			}
			if m := su.st.views["isl"].base.size; m.rest || m.y.Damping != parts.Damping || m.y.Period != parts.Period {
				t.Errorf("open %v: its pill moves by %+v", s.desk.IsOpen(core.PanelIsland), m.y)
			}
		})
		time.Sleep(600 * time.Millisecond)
	}
}

// The other ways to rest go by the same function.
func TestRestLive(t *testing.T) {
	was := coveredBy
	defer func() { coveredBy = was }()
	over := false // UI thread only
	coveredBy = func(box4) bool { return over }
	s, _ := openReal(t, core.Settings{Style: core.Float, Rest: core.RestClear}, quietDemo())
	look := func(on bool) {
		s.wait(func() { over = on; s.checkCover() })
	}
	look(false)
	if n := len(s.names()); n != 4 {
		t.Errorf("clear, no window there: %d surfaces", n)
	}
	look(true)
	if n := len(s.names()); n != 1 {
		t.Errorf("clear, a window there: %d surfaces", n)
	}
	from := clock()
	look(false)
	if n := len(s.names()); n != 1 {
		t.Errorf("clear, the window has only just gone: %d surfaces", n)
	}
	eventually(t, "clear, the window is gone", func() bool { return len(s.names()) == 4 })
	if d := clock() - from; d < clearFor {
		t.Errorf("it comes back after %v", d)
	}
	s.Set(core.Settings{Style: core.Float, Rest: core.RestAlways})
	if got := s.names(); !slices.Equal(got, []string{"dock", "search", "tray"}) {
		t.Errorf("always: %v", got)
	}
	s.wait(func() {
		if s.covering != [2]uintptr{} {
			t.Error("it still listens to the windows")
		}
	})
	s.Set(core.Settings{Style: core.Float})
	if n := len(s.names()); n != 1 {
		t.Errorf("notch again: %d surfaces", n)
	}
}

// Whenever the style comes back after a window, each of its buttons takes the pointer: as soon as it is there, and when it has settled. So it
// does when something hid or moved its windows meanwhile.
func TestButtonsAfterCover(t *testing.T) {
	screenOn(t)
	ownPointer(t, -9000, -9000)
	was := coveredBy
	defer func() { coveredBy = was }()
	over := false // UI thread only
	coveredBy = func(box4) bool { return over }
	known := map[core.Style][]string{core.Float: {"app:files", "app:notes", "bell", "capsule", "orb"}, core.Bar: {"bar/start", "bar/status", "bell", "island"},
		core.Rail: {"app:files", "app:notes", "bell", "orb", "rail/status"}}
	for _, style := range []core.Style{core.Float, core.Bar, core.Rail} {
		t.Run(string(style), func(t *testing.T) {
			over = false // the last shell has closed
			s, _ := openReal(t, core.Settings{Style: style, Rest: core.RestClear}, quietDemo())
			buttons := func(when string) { // on the UI thread
				missing := map[string]bool{}
				for _, key := range known[style] {
					missing[key] = true
				}
				for id, f := range s.surfaces {
					if f.gone != 0 {
						continue
					}
					for _, p := range f.places {
						if p.Node.Click == nil && p.Node.Toggle == "" || overlap(p.r, p.seen) != p.r { // not one that a list has scrolled away
							continue
						}
						delete(missing, p.Key)
						r := s.phys(p.r)
						x, y := (r.l+r.r)/2, (r.t+r.b)/2
						if h, _, _ := procWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32); h != f.input {
							t.Errorf("%s: %s in %s (%d,%d) is of %s; aside %v, takes %v", when, p.Key, id, x, y, whose(s, x, y), f.aside, f.blocked)
						}
					}
				}
				if len(missing) > 0 {
					t.Errorf("%s: not looked at, for they aren't there: %v", when, missing)
				}
			}
			whole := func() bool { return !s.covered && len(s.surfaces) > 1 }
			eventually(t, "it stands", func() (ok bool) { s.wait(func() { ok = whole() && !s.moves() }); return ok })
			s.wait(func() { buttons("at the start") })
			for round := range 5 {
				s.wait(func() { over = true; s.checkCover() })
				if round%2 == 0 { // else it is called back while it sinks
					eventually(t, "only its handle is there", func() (ok bool) { s.wait(func() { ok = len(s.surfaces) == 1 }); return ok })
				}
				s.wait(func() {
					over = false
					s.checkCover()
					s.cover.free = clock() - clearFor
					s.checkCover()
					if !whole() {
						t.Errorf("round %d: it isn't back", round)
						return
					}
					buttons(fmt.Sprintf("round %d, at once", round))
				})
				eventually(t, "it stands again", func() (ok bool) { s.wait(func() { ok = !s.moves() }); return ok })
				s.wait(func() { buttons(fmt.Sprintf("round %d, settled", round)) })
			}
			s.wait(func() {
				for _, f := range s.surfaces {
					procShowWindow.Call(f.input, 0)
				}
				s.update()
				buttons("after they were hidden")
				for _, f := range s.surfaces {
					procSetWindowPos.Call(f.input, 0, uintptr(s.env.mon.l-700), 0, 0, 0, swpNoActivate|0x1|0x4)
				}
				s.update()
				buttons("after they were moved")
			})
		})
	}
}

// The real look at the windows: one of our own over the place counts, unless it is the shell's.
func TestCoveredBy(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	if platform.ScreenLocked() {
		t.Skip("the PC is locked")
	}
	if coveredBy(box4{-30000, -30000, -29000, -29000}) {
		t.Error("something covers a place that is on no screen")
	}
	// A window that can be dragged larger has a border that nobody sees, and it doesn't count.
	h, _, _ := procCreateWindowExW.Call(wsExNoActivate, uintptr(unsafe.Pointer(wide("Static"))), 0, wsCaption|wsThickFrame, 300, 300, 400, 300, 0, 0, 0, 0)
	defer procDestroyWindow.Call(h)
	procShowWindow.Call(h, 4)
	eventually(t, "its border doesn't count", func() bool {
		pump()
		all, seen := windowRect(h), seenRect(h)
		return !seen.empty() && seen.l >= all.l && seen.r <= all.r && seen.b < all.b
	})
}

// ways are the movements of the style's parts and of all in them, the last one of each: once it has arrived it stays what it was until the next
// begins. For the UI thread.
func (s *Shell) ways() map[string][3]mover {
	out := map[string][3]mover{}
	for id, f := range s.surfaces {
		if id == core.PanelFly {
			continue
		}
		out[id] = [3]mover{f.st.top.pos, f.st.top.size, f.st.top.zoom}
		for key, v := range f.st.views {
			out[id+" "+key] = [3]mover{v.base.pos, v.base.size, v.base.zoom}
		}
	}
	return out
}

// A window comes under the style while somebody uses it: it stays where it is, without a movement, so that the next click on an app's icon is
// one on the icon. With the pointer it goes.
func TestCoveredWhileUsed(t *testing.T) {
	was := coveredBy
	defer func() { coveredBy = was }()
	over := false // UI thread only
	coveredBy = func(box4) bool { return over }
	for _, style := range []core.Style{core.Float, core.Bar, core.Rail} {
		t.Run(string(style), func(t *testing.T) {
			p := ownPointer(t, -9000, -9000)
			over = false // the last shell has closed
			s, h := openReal(t, core.Settings{Style: style, Rest: core.RestClear}, quietDemo())
			parts := func() []string { // the style's: the icon under the pointer may show its name meanwhile
				return slices.DeleteFunc(s.names(), func(id string) bool { return id == core.PanelFly })
			}
			eventually(t, "it stands", func() (ok bool) {
				s.wait(func() { ok = !s.covered && !s.moves() && !s.warmed.IsZero() })
				return ok
			})
			whole := parts()
			click := func() {
				in, x, y := s.middle(t, "app:"+quietDemo().Apps[0].ID)
				p.put(x, y)
				send(in, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
			}
			s.wait(click)
			eventually(t, "the first click is done, and all stands", func() (ok bool) {
				s.wait(func() { ok = len(h.all()) == 1 && !s.moves() })
				return ok
			})
			s.wait(func() {
				before := s.ways()
				over = true // the app's window
				s.pace.act = nil
				s.checkCover()
				if !s.covered || !s.desk.Called || s.pace.act != nil {
					t.Errorf("covered %v, called in %v, seen as a movement %v", s.covered, s.desk.Called, s.pace.act != nil)
				}
				for what, is := range s.ways() {
					if was, ok := before[what]; !ok || is != was {
						t.Errorf("%s moves: %+v, it was %+v", what, is, was)
					}
				}
				for id, f := range s.surfaces {
					if id != core.PanelFly && (f.gone != 0 || f.rests() > clock() || f.st.moves(clock())) {
						t.Errorf("%s moves, or goes", id)
					}
				}
				click()
			})
			if got := parts(); !slices.Equal(got, whole) {
				t.Errorf("under the pointer there is %v, not %v", got, whole)
			}
			eventually(t, "the second click reaches the icon", func() bool { return len(h.all()) == 2 })
			p.put(-9000, -9000)
			eventually(t, "it goes with the pointer", func() bool { return slices.Equal(s.names(), []string{"notch"}) })

			// Nobody is there: it gives way at once.
			s.wait(func() { over = false; s.checkCover() })
			eventually(t, "it is back", func() bool { return slices.Equal(parts(), whole) })
			s.wait(func() {
				over = true
				if s.checkCover(); s.desk.Called {
					t.Error("it stays over the window for nobody")
				}
			})
			if got := s.names(); !slices.Equal(got, []string{"notch"}) {
				t.Errorf("under a window it shows %v", got)
			}
		})
	}
}

// What a panel needs is made before it is asked for, and kept.
func TestMadeAhead(t *testing.T) {
	for style, panels := range aheadOf {
		s, _ := openReal(t, core.Settings{Style: style}, quietDemo())
		ready := false
		eventually(t, string(style)+" is ready", func() bool {
			s.wait(func() { ready = !s.warmed.IsZero() })
			return ready
		})
		for _, p := range panels {
			if p == "" {
				continue
			}
			s.wait(func() {
				before := len(s.i.cache)
				shapes := map[string]string{}
				for id, f := range s.parked {
					if f.input != 0 {
						shapes[id] = regionOf(f.input)
					}
				}
				s.toggle(p)
				for id, f := range s.surfaces { // cutting it out costs as much as all the rest (the bar has the island as its pill)
					if was, ok := shapes[id]; ok && id != core.PanelIsland && f.gone == 0 && len(f.blocked) > 0 && (was == "" || was != regionOf(f.input)) {
						t.Errorf("%s: %s opens, and the input window of %s gets its shape only then", style, p, id)
					}
				}
				if n := len(s.i.cache) - before; n > 0 {
					t.Errorf("%s: %s draws %d pictures as it opens", style, p, n)
				}
				for _, f := range s.surfaces {
					if len(f.st.late) > 0 {
						t.Errorf("%s: %s opens with %d texts missing", style, p, len(f.st.late))
					}
				}
				s.desk.closeAll()
				s.update()
			})
		}
		if style != core.Float {
			s.Close()
			continue
		}
		var hwnd uintptr
		s.wait(func() { hwnd = s.surfaces[core.PanelLauncher].hwnd })
		time.Sleep(time.Second)
		s.wait(func() {
			if s.surfaces[core.PanelLauncher] != nil || s.parked[core.PanelLauncher] == nil {
				t.Error("the closed launcher isn't kept")
				return
			}
			s.toggle(core.PanelLauncher)
			if s.surfaces[core.PanelLauncher].hwnd != hwnd {
				t.Error("it was made again")
			}
			s.desk.closeAll()
			s.update()
		})
		s.Set(core.Settings{Style: core.Rail})
		s.wait(func() {
			if s.parked[core.PanelStatus] != nil {
				t.Error("another style keeps the panels of the last")
			}
		})
		s.Close()
	}
}

// With as much in them as a PC in use has, the panels still open in less than a frame of the shell's thread, with nothing left to draw.
func TestHeavyPanelsOpenAtOnce(t *testing.T) {
	now := time.Now() // it stands still: with the next minute the clock is drawn anew, and what is made ahead gets that a little later
	st := demo.Heavy(now)
	st.Media.Playing, st.Quiet = false, true
	for style, panels := range aheadOf {
		s, _ := openReal(t, core.Settings{Style: style}, st)
		s.wait(func() {
			s.opt.Scene = func(a core.Settings, b core.Screen, st core.State, ui core.UI) core.Frame {
				st.Now = now
				return scene.Build(a, b, st, ui)
			}
			s.update()
			s.warmAll(0)
		})
		eventually(t, string(style)+" is ready", func() (ok bool) {
			s.wait(func() { ok = !s.warmed.IsZero() && s.alarms.at[timerWarm] == 0 })
			return ok
		})
		for _, p := range panels {
			if p == "" {
				continue
			}
			var took []time.Duration
			for range 5 {
				s.wait(func() {
					drawn := s.i.drawn
					from := clock()
					s.toggle(p)
					took = append(took, clock()-from)
					if n := s.i.drawn - drawn; n > 0 {
						t.Errorf("%s: %s draws %d pictures as it opens", style, p, n)
					}
					s.toggle(p)
				})
				time.Sleep(400 * time.Millisecond)
			}
			if d := core.Percentile(took, 50); d > core.StallOver {
				t.Errorf("%s: %s keeps the thread for %v as it opens (%v)", style, p, d, took)
			}
			t.Logf("%s: %s %v", style, p, took)
		}
		s.Close()
	}
}

// A part of the style takes the strip beside it once it has stood for a moment, and not when it comes in. Both shapes are cut out ahead: a style
// that comes, stands, goes and is called back on its way only trades its windows, also for one that shows and is in its place.
func TestStripCutAhead(t *testing.T) {
	ownPointer(t, -9000, -9000)
	now := time.Now() // no part gets another size with the clock's next minute
	for _, style := range []core.Style{core.Float, core.Bar, core.Rail} {
		s, _ := openReal(t, core.Settings{Style: style}, quietDemo())
		s.wait(func() {
			s.opt.Scene = func(a core.Settings, b core.Screen, st core.State, ui core.UI) core.Frame {
				st.Now = now
				return scene.Build(a, b, st, ui)
			}
			s.update()
			s.warmAll(0)
		})
		eventually(t, string(style)+" is ready", func() (ok bool) {
			s.wait(func() { ok = !s.warmed.IsZero() && s.alarms.at[timerWarm] == 0 })
			return ok
		})
		type pair struct{ without, with uintptr }
		cut := map[string]pair{}
		s.wait(func() {
			for id, f := range s.parked {
				if f.spare.input != 0 {
					cut[id] = pair{f.input, f.spare.input}
				}
			}
		})
		if len(cut) == 0 {
			t.Fatalf("%s: no part has its strip ahead", style)
		}
		look := func(when string, strip bool) {
			t.Helper()
			for id, p := range cut {
				f, want, other := s.surfaces[id], p.without, p.with
				if strip {
					want, other = other, want
				}
				if f == nil || f.gone != 0 {
					t.Errorf("%s, %s: %s isn't there", style, when, id)
					continue
				}
				if f.input != want {
					t.Errorf("%s, %s: %s has the wrong input window", style, when, id)
				}
				if !windows.IsWindowVisible(windows.HWND(f.input)) {
					t.Errorf("%s, %s: %s takes no pointer", style, when, id)
				}
				if windows.IsWindowVisible(windows.HWND(other)) {
					t.Errorf("%s, %s: both input windows of %s show", style, when, id)
				}
				if n := len(s.solid(f)); strip != (len(f.shape) == n+1) || !slices.Equal(f.shape, f.blocked) || !(&shaped{f.input, f.shape}).has(f.blocked) {
					t.Errorf("%s, %s: %s takes the pointer at %v, its window is at %v", style, when, id, f.blocked, windowRect(f.input))
				}
			}
		}
		s.wait(func() { s.callIn(true); look("coming in", false) })
		time.Sleep(stoodFor + 100*time.Millisecond)
		s.wait(func() { look("standing", true) })
		s.wait(func() {
			s.desk.Called = false
			s.update()
			s.callIn(true)
			look("called back on its way out", false)
		})
		time.Sleep(stoodFor + 100*time.Millisecond)
		s.wait(func() { look("standing again", true); s.desk.Called = false; s.update() })
		time.Sleep(time.Second)
		s.wait(func() { s.callIn(true); look("coming in from where it is kept", false) })
		// Windows has moved the other one: then it is cut out in its place.
		s.wait(func() {
			for id := range cut {
				procSetWindowPos.Call(s.surfaces[id].spare.input, 0, 7, 7, 0, 0, swpNoActivate|0x1|0x4)
			}
		})
		time.Sleep(stoodFor + 100*time.Millisecond)
		s.wait(func() {
			for id := range cut {
				if f := s.surfaces[id]; len(f.shape) != len(s.solid(f))+1 || windowRect(f.input) != bounds(f.shape) {
					t.Errorf("%s: %s stands at %v, its window at %v", style, id, f.shape, windowRect(f.input))
				}
			}
		})
		eventually(t, string(style)+": the other shape is there again", func() (ok bool) {
			s.wait(func() {
				ok = true
				for id := range cut {
					f := s.surfaces[id]
					ok = ok && f != nil && f.spare.has(s.solid(f))
				}
			})
			return ok
		})
		s.Close()
	}
}

// News that comes while the panels are made ahead isn't lost, and another song is news.
func TestNewsWhileMakingAhead(t *testing.T) {
	s, h := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	ready := func() (ok bool) {
		s.wait(func() { ok = !s.warmed.IsZero() && s.alarms.at[timerWarm] == 0 })
		return ok
	}
	eventually(t, "all is made ahead", ready)
	has := func(words string) (ok bool) {
		s.wait(func() {
			f := s.parked[core.PanelStatus]
			if f == nil {
				return
			}
			for _, v := range f.st.views {
				ok = ok || v.node.Text == words && len(v.cont) > 0
			}
		})
		return ok
	}
	s.wait(func() { s.warmAll(400 * time.Millisecond) }) // its making is under way
	h.change(func(st *core.State) {
		st.Notices = append([]core.Notice{{ID: "late", Source: "windows", App: "chat", Title: "While they are made", At: time.Now()}}, st.Notices...)
	})
	eventually(t, "it is noticed", func() (ok bool) { s.wait(func() { ok = s.outdated }); return ok })
	s.wait(func() { s.toWarm = nil }) // as if the panel was finished just before
	eventually(t, "the notification is in the panel", func() bool { return has("While they are made") })
	eventually(t, "all is made ahead again", ready)
	h.change(func(st *core.State) {
		m := *st.Media
		m.Title = "Another song"
		st.Media = &m
	})
	eventually(t, "the song is in the panel", func() bool { return has("Another song") })
}

func TestFills(t *testing.T) {
	a := quietDemo()
	with := func(f func(*core.Media)) *core.State {
		b := a
		m := *a.Media
		f(&m)
		b.Media = &m
		return &b
	}
	for what, f := range map[string]func(*core.Media){"title": func(m *core.Media) { m.Title = "x" }, "artist": func(m *core.Media) { m.Artist = "x" },
		"cover": func(m *core.Media) { m.Art = &core.Image{Key: "x"} }} {
		if !fills(&a, with(f)) {
			t.Errorf("another %s is no news", what)
		}
	}
	if fills(&a, with(func(m *core.Media) { m.PosMs += 5000; m.At = time.Now() })) {
		t.Error("the song's position is news")
	}
}

var (
	procGetRegionData = gdi32.NewProc("GetRegionData")
	procGetWindowRgn  = user32.NewProc("GetWindowRgn")
)

// regionOf is a window's place and shape, "" without one.
func regionOf(h uintptr) string {
	rgn, _, _ := procCreateRectRgn.Call(0, 0, 0, 0)
	defer procDeleteObject.Call(rgn)
	if kind, _, _ := procGetWindowRgn.Call(h, rgn); kind == 0 {
		return ""
	}
	n, _, _ := procGetRegionData.Call(rgn, 0, 0)
	if n == 0 {
		return ""
	}
	data := make([]byte, n)
	procGetRegionData.Call(rgn, n, uintptr(unsafe.Pointer(&data[0])))
	var r box4
	procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return fmt.Sprint(r, data)
}

// What comes over the screen's edge shows in its first frame, not in the second.
func TestPeep(t *testing.T) {
	s, _ := openReal(t, core.Settings{Style: core.Rail}, quietDemo())
	still := false
	s.wait(func() { still = s.env.still || s.k.jump })
	if still {
		t.Skip("nothing moves")
	}
	s.wait(func() {
		s.toggle(core.PanelSide)
		side := s.surfaces[core.PanelSide]
		if x, end := side.st.top.pos.x.From, s.px(s.env.screen().W); x > end-s.px(side.R.W)/2 {
			t.Errorf("it starts at %v of %v, less than half of it shows", x, end)
		}
	})
}

// Letters that aren't drawn in time come after the movement has begun, all of them.
func TestLateInk(t *testing.T) {
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	s.wait(func() {
		s.freeScene() // nothing is ready
		s.toWarm = nil
		s.i.close()
		var err error
		if s.i, err = newInk(s.k, true); err != nil {
			panic(err)
		}
		from := clock()
		s.toggle(core.PanelLauncher)
		f := s.surfaces[core.PanelLauncher]
		if !s.k.still && f.st.top.zoom.rest {
			t.Error("it doesn't move yet")
		}
		t.Logf("a panel from nothing: %v, %d texts late", clock()-from, len(f.st.late))
	})
	eventually(t, "all is drawn", func() (ok bool) {
		s.wait(func() {
			ok = true
			for _, f := range s.surfaces {
				ok = ok && len(f.st.late) == 0
				for _, v := range f.st.views {
					if v.node.Kind == core.Text && v.node.Text != "" && len(v.cont) == 0 {
						ok = false
					}
				}
			}
		})
		return ok
	})
}

// A preview is there only while its panel is in its place, but for nearPx, inside its node, and goes before the panel does. Without movement the
// panel still fades in, and the preview waits for that.
func TestPreviewsFollow(t *testing.T) {
	for _, still := range []bool{false, true} {
		t.Run(map[bool]string{false: "moving", true: "animation effects off"}[still], func(t *testing.T) { previewsFollow(t, still) })
	}
}

func previewsFollow(t *testing.T, noMotion bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	win := newWindow(wsExToolWindow|wsExNoActivate, box4{200, 200, 700, 500}) // something to look at
	procShowWindow.Call(win, 4)
	defer destroyWindow(win)
	st := quietDemo()
	st.ReduceMotion = noMotion
	st.Windows = []core.Window{{HWND: win, App: "code", Title: "one"}, {HWND: win, App: "web", Title: "two"}}
	s, _ := openReal(t, core.Settings{Style: core.Hub}, st)
	time.Sleep(700 * time.Millisecond)
	rounds := 2
	if noMotion {
		rounds = 1
	}
	for round := range rounds {
		s.do(func() { s.toggle(core.PanelHub) })
		moving, shown, full, gone, early := 0, 0, false, false, ""
		for from := clock(); clock()-from < 700*time.Millisecond; time.Sleep(3 * time.Millisecond) {
			pump() // our window lives on this thread
			s.wait(func() {
				f := s.surfaces[core.PanelHub]
				if gone = f == nil; gone {
					return
				}
				now := clock()
				still, top := f.nearly() <= now, f.st.top
				if !still {
					moving++
				} else if !top.zoom.rest { // by the spring itself
					z, _ := top.zoom.x.At(now - top.zoom.at)
					w, h := top.size.goal()
					if off := math.Abs(z-1) * reach(top.cx, top.cy, w, h); off > nearPx*1.01 {
						early = fmt.Sprintf("the panel is %.1f px off its place and said to be nearly there", off)
					}
				}
				panel := s.inWindow(f.R)
				for k, th := range f.thumbs {
					shown++
					if at := th.at; at.l < panel.l || at.t < panel.t || at.r > panel.r || at.b > panel.b {
						early = fmt.Sprintf("a preview at %v, outside of its panel at %v", at, panel)
					}
					if p := s.place(spot{core.PanelHub, k}); !still || p == nil || th.at != s.inWindow(p.r) {
						early = fmt.Sprintf("a preview at %v while its panel moves (still %v)", th.at, still)
					}
				}
				full = len(f.thumbs) == 2
			})
			if gone || early != "" {
				t.Fatalf("no hub: %v. %s", gone, early)
			}
		}
		if moving < 3 || shown == 0 || !full {
			t.Errorf("round %d: %d looks while it moved, %d previews seen, both at the end: %v", round, moving, shown, full)
		}
		s.wait(func() {
			f := s.surfaces[core.PanelHub]
			s.toggle(core.PanelHub)
			if f.gone == 0 || len(f.thumbs) != 0 {
				t.Errorf("it closes with %d previews", len(f.thumbs))
			}
		})
		eventually(t, "Windows has let go of the previews", func() bool {
			v := s.pictures
			v.mu.Lock()
			defer v.mu.Unlock()
			return len(v.list.all) == 0
		})
		time.Sleep(600 * time.Millisecond)
	}
	// A node that moves in a standing panel takes its preview away until it stands again.
	s.do(func() { s.toggle(core.PanelHub) })
	time.Sleep(700 * time.Millisecond)
	s.wait(func() {
		f := s.surfaces[core.PanelHub]
		for i := range f.places {
			f.places[i].r.X += 40
		}
		if s.loosen(f); len(f.thumbs) != 0 || f.rests() <= clock() {
			t.Errorf("%d previews stay where nothing is", len(f.thumbs))
		}
	})
}

// paper is a window of the test's own (w by h px, at the screen's left top) painted by color, on a thread of its own.
func paper(w, h int32, color func(x, y int32) uint32) (hwnd uintptr, end func()) {
	made, quit, gone := make(chan uintptr), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		runtime.LockOSThread()
		procSetThreadDpiContext.Call(^uintptr(3))
		registerClass()
		on := newWindow(wsExToolWindow|wsExNoActivate, box4{0, 0, w, h})
		procShowWindow.Call(on, 4)
		px := make([]uint32, w*h)
		for i := range px {
			px[i] = color(int32(i)%w, int32(i)/w)
		}
		dc, _, _ := procGetDC.Call(on)
		hd := dibHeader{size: 40, w: w, h: -h, planes: 1, bits: 32}
		procSetDIBitsToDev.Call(dc, 0, 0, uintptr(w), uintptr(h), 0, 0, 0, uintptr(h), uintptr(unsafe.Pointer(&px[0])), uintptr(unsafe.Pointer(&hd)), 0)
		procReleaseDC.Call(on, dc)
		made <- on
		for {
			pump()
			select {
			case <-quit:
				destroyWindow(on)
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	return <-made, func() { close(quit); <-gone }
}

// On the screen: a preview fills its tile, whatever the window's shape, with the window's top, and doesn't stick out of its round
// corners.
func TestPreviewFills(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	_, open := curtain(readEnv(false).mon)
	defer open()
	const magenta = 0xFF00FF
	st := quietDemo()
	st.Windows = nil
	for _, size := range [][2]int32{{1600, 900}, {600, 900}, {1500, 300}} {
		// Its last tenth is green: a tile can only show that of a window as flat as itself, or flatter.
		h, end := paper(size[0], size[1], func(_, y int32) uint32 {
			if y >= size[1]*9/10 {
				return 0x00FF00
			}
			return magenta
		})
		defer end()
		st.Windows = append(st.Windows, core.Window{HWND: h, App: "code", Title: fmt.Sprint(size)})
	}
	s, _ := openReal(t, core.Settings{Style: core.Hub}, st)
	s.do(func() { s.toggle(core.PanelHub) })
	time.Sleep(time.Second)
	var tiles []box4
	round := int32(0)
	s.wait(func() {
		for _, p := range s.surfaces[core.PanelHub].places {
			if p.Node.Kind == core.Thumb {
				tiles, round = append(tiles, s.phys(p.r)), s.cornerless(p.Node)
			}
		}
	})
	if len(tiles) != len(st.Windows) {
		t.Fatalf("%d tiles", len(tiles))
	}
	for i, r := range tiles {
		img := grab(r)
		w, h := r.r-r.l, r.b-r.t
		is := func(x, y int32) bool {
			c := img.RGBAAt(int(x), int(y))
			return c.R > 200 && c.G < 60 && c.B > 200 || i == 2 && y > h*4/5 && c.G > 200 && c.R < 60
		}
		in := round + 2 // the picture is scaled: its outermost px are mixed
		for _, at := range [][2]int32{{in, in}, {w / 2, in}, {w - in - 1, in}, {in, h / 2}, {w / 2, h / 2}, {w - in - 1, h / 2}, {in, h - in - 1}, {w / 2, h - in - 1}, {w - in - 1, h - in - 1}} {
			if !is(at[0], at[1]) {
				t.Errorf("%v: at %v of a tile of %d by %d is %v, not the window", st.Windows[i].Title, at, w, h, img.RGBAAt(int(at[0]), int(at[1])))
			}
		}
		for _, at := range [][2]int32{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
			if is(at[0], at[1]) {
				t.Errorf("%v: it sticks out of the corner at %v", st.Windows[i].Title, at)
			}
		}
		if frame := round; 10*frame > h { // it is a frame, no strip
			t.Errorf("%d px of %d are left free", frame, h)
		}
	}
}

// On the screen: the pointer comes to the bead, and the hub stands with the pictures of the windows in it within core.MaxHub.
func TestHubWholeInTime(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	var was struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&was)))
	defer procSetCursorPos.Call(uintptr(was.x), uintptr(was.y))
	_, open := curtain(readEnv(false).mon)
	defer open()
	st := quietDemo()
	st.Windows = nil
	for range 4 {
		h, end := paper(1600, 900, func(x, y int32) uint32 {
			if (x/200+y/200)%2 == 0 {
				return 0xFF00FF
			}
			return 0xFFFFFF
		})
		defer end()
		st.Windows = append(st.Windows, core.Window{HWND: h, App: "code", Title: "one"})
	}
	s, _ := openReal(t, core.Settings{Style: core.Hub}, st)
	if s.env.still {
		t.Skip("Windows' animation effects are off")
	}
	eventually(t, "all is made ahead", func() (ok bool) { s.wait(func() { ok = !s.warmed.IsZero() }); return ok })
	var bead, mon box4
	s.wait(func() { bead, mon = s.surfaces["bead"].blocked[0], s.env.mon })
	x, y := (bead.l+bead.r)/2, (bead.t+bead.b)/2
	var took []time.Duration
	for range 5 {
		procSetCursorPos.Call(uintptr((mon.l+mon.r)/2+300), uintptr((mon.t+mon.b)/2))
		time.Sleep(700 * time.Millisecond)
		var row box4 // through the first two pictures and the panel's edge
		s.wait(func() {
			f := s.parked[core.PanelHub]
			if f == nil {
				return
			}
			for _, p := range layout(f.Surface, f.st.items, nil) {
				if p.Node.Kind == core.Thumb && row == (box4{}) {
					r := s.phys(p.r)
					row = box4{s.phys(f.R).l - 20, r.t + (r.b-r.t)/3, s.phys(f.R).r + 20, r.t + (r.b-r.t)/3 + 1}
				}
			}
		})
		if row == (box4{}) {
			t.Fatal("the hub with its pictures isn't there yet")
		}
		type look struct {
			at  time.Duration
			img *image.RGBA
		}
		var looks []look
		from := clock()
		procSetCursorPos.Call(uintptr(x), uintptr(y))
		for clock()-from < 900*time.Millisecond {
			img := grab(row)
			looks = append(looks, look{clock() - from, img})
		}
		last := looks[len(looks)-1].img
		still := time.Duration(0)
		seen := 0
		for x := range last.Rect.Dx() {
			if c := last.RGBAAt(x, 0); c.R > 240 && c.G < 20 && c.B > 240 {
				seen++
			}
		}
		if seen < 50 {
			t.Fatalf("%d px of the pictures are in the hub", seen)
		}
		for _, l := range looks {
			off := 0
			for x := 1; x < last.Rect.Dx()-1; x++ {
				near := false
				for d := -1; d <= 1; d++ { // a pixel is no movement
					a, b := l.img.RGBAAt(x, 0), last.RGBAAt(x+d, 0)
					near = near || math.Abs(float64(a.R)-float64(b.R)) < 16 && math.Abs(float64(a.G)-float64(b.G)) < 16 && math.Abs(float64(a.B)-float64(b.B)) < 16
				}
				if !near {
					off++
				}
			}
			if off > 3 {
				still = l.at
			}
		}
		took = append(took, still)
		s.wait(func() { s.desk.closeAll(); s.desk.Called = false; s.update() })
	}
	slices.Sort(took)
	t.Logf("whole after %v", took)
	// Until Windows was told of the last picture is the shell's part; from then until it is on the screen is Windows'.
	var told, stalls []time.Duration
	r := s.Perf()
	for _, it := range r.Interactions {
		if it.Kind == "open" && it.What == core.PanelHub {
			t.Logf("by the record: %+v", it)
			whole := it.Whole
			if whole <= 0 { // it never was
				whole = math.Inf(1)
			}
			told = append(told, time.Duration(min(whole, 1e6)*float64(time.Millisecond)))
			stalls = append(stalls, time.Duration(it.Stall*float64(time.Millisecond)))
		}
	}
	if most := core.Percentile(stalls, 50); most > core.StallOver {
		t.Errorf("the shell's thread was busy for %v at once, at most %v: Windows' work on the previews is another thread's", stalls, core.StallOver)
	}
	if drawnInSoftware(t, "when the pictures are on the screen. When the shell has handed over the last of them is") {
		slices.Sort(told)
		if len(told) != len(took) || told[len(told)/2] > core.MaxHub {
			t.Errorf("the shell has the hub with its pictures whole after %v, at most %v", told, core.MaxHub)
		}
		return
	}
	if took[len(took)/2] > core.MaxHub {
		t.Errorf("the hub with its pictures stands after %v, at most %v", took, core.MaxHub)
	}
}

// On the screen: a panel stands still 450 ms after it was asked for.
func TestPanelRestsInTime(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	env := readEnv(false)
	_, end := curtain(env.mon)
	defer end()
	for style, panel := range map[core.Style]string{core.Float: core.PanelStatus, core.Bar: core.PanelActions, core.Rail: core.PanelSide, core.Hub: core.PanelHub} {
		s, _ := openReal(t, core.Settings{Style: style}, quietDemo())
		if s.env.still {
			t.Skip("Windows' animation effects are off")
		}
		eventually(t, "all is made ahead", func() (ok bool) { s.wait(func() { ok = !s.warmed.IsZero() }); return ok })
		from := clock()
		s.do(func() { s.toggle(panel) })
		time.Sleep(core.MaxRest - (clock() - from))
		var at box4
		s.wait(func() {
			r := s.surfaces[panel].R
			at = s.phys(core.Rect{X: r.X - 20, Y: r.Y + r.H/2, W: r.W + 40, H: 1})
		})
		early := grab(at)
		took := clock() - from
		time.Sleep(900 * time.Millisecond)
		late := grab(at)
		off := 0
		for x := 1; x < early.Rect.Dx()-1; x++ {
			near := false
			for d := -1; d <= 1; d++ { // a pixel is no movement
				a, b := early.RGBAAt(x, 0), late.RGBAAt(x+d, 0)
				near = near || math.Abs(float64(a.R)-float64(b.R)) < 16 && math.Abs(float64(a.G)-float64(b.G)) < 16 && math.Abs(float64(a.B)-float64(b.B)) < 16
			}
			if !near {
				off++
			}
		}
		if off > 3 {
			t.Errorf("%s: %d of %d points still move %v after the toggle", style, off, early.Rect.Dx(), took)
		}
		s.Close()
	}
}

// The compositor's spring has to run as core.Spring says: it once ran 2 pi times slower, because it takes the period for
// something else. Then nothing that is reckoned here (the previews, when a surface can go) fits what is seen.
func TestSpringCurve(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	_, end := curtain(readEnv(false).mon)
	defer end()
	one := func(core.Settings, core.Screen, core.State, core.UI) core.Frame {
		n := &core.Node{ID: "r", Mat: core.Solid, Color: 0xFFFF00FF, R: core.Rect{W: 100, H: 100}}
		return core.Frame{Surfaces: []core.Surface{{ID: "a", R: core.Rect{X: 100, Y: 300, W: 100, H: 100}, Root: n}}}
	}
	s, err := Open(Options{Settings: core.Settings{Style: core.Hub}, Scene: one, Host: &fakeHost{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	still := false
	s.wait(func() { s.full = false; s.update(); still = s.env.still })
	if still {
		t.Skip("Windows' animation effects are off")
	}
	time.Sleep(time.Second)
	at := box4{0, s.env.mon.t + int32(s.px(350)), 1200, s.env.mon.t + int32(s.px(350)) + 1}
	for i, f := range []core.Feel{core.FeelOpen, core.FeelClose, core.FeelMove, core.FeelScroll, core.FeelPress} {
		to := []float64{900, 100}[i%2]
		var from time.Duration
		var sp core.Spring
		s.wait(func() {
			top := s.surfaces["a"].st.top
			top.moveTo(to, s.px(300), f)
			from, sp = clock(), top.pos.x
		})
		looks := 0
		for clock()-from < 500*time.Millisecond {
			t0 := clock() - from
			img := grab(at)
			t1 := clock() - from
			x := -1
			for i := range img.Rect.Dx() {
				if c := img.RGBAAt(i, 0); c.R > 250 && c.G < 5 && c.B > 250 {
					x = i
					break
				}
			}
			// It is seen some frames after it was told: where was it between then and now?
			lo, hi := math.Inf(1), math.Inf(-1)
			for d := t0 - 50*time.Millisecond; d <= t1; d += time.Millisecond {
				v, _ := sp.At(d)
				lo, hi = math.Min(lo, v), math.Max(hi, v)
			}
			if x < 0 || float64(x) < lo-4 || float64(x) > hi+4 {
				t.Errorf("%+v after %v: at %d, not between %.0f and %.0f", f, t1.Round(time.Millisecond), x, lo, hi)
				break
			}
			looks++
		}
		if looks < 10 {
			t.Errorf("%+v: only %d looks", f, looks)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (s *Shell) surfacesBlur() bool {
	for _, f := range s.surfaces {
		if !f.st.look.flat() {
			return true
		}
	}
	return false
}

// A PC that has no time for the blur gets glass without it, never under an open panel, also at the next start, and after a while the
// blur again.
func TestLightGlass(t *testing.T) {
	dir := t.TempDir()
	set := core.Settings{Style: core.Float, Dir: dir}
	s, _ := openReal(t, set, quietDemo())
	if s.env.opaque {
		t.Skip("Windows' transparency effects are off")
	}
	if g := s.Stats().Glass; g != "glass" {
		t.Fatalf("made of %q", g)
	}
	becomes := func(glass string) {
		t.Helper()
		eventually(t, "it is "+glass, func() (ok bool) {
			s.wait(func() { ok = s.surfacesBlur() == (glass == "glass") && len(s.surfaces) > 0 })
			return ok && s.Stats().Glass == glass
		})
	}
	era := s.pace.rec.Era()
	s.wait(func() {
		s.toggle(core.PanelLauncher)
		for range 50 { // it was fast for long: that decides nothing for later
			s.judge(false)
		}
		for range 3 {
			s.judge(true)
		}
	})
	time.Sleep(200 * time.Millisecond)
	s.wait(func() {
		if !s.surfacesBlur() || s.seen.Load().glass != "glass" {
			t.Error("it changes under an open panel")
		}
		s.toggle(core.PanelLauncher)
	})
	becomes("light")
	if s.pace.rec.Era() == era {
		t.Error("the record judges the new glass by the old one")
	}
	s.Close()
	s, _ = openReal(t, set, quietDemo())
	s.wait(func() {
		if s.surfacesBlur() || !s.look.Light {
			t.Error("it was forgotten")
		}
		s.retry()
		if !s.look.Light {
			t.Error("the blur is tried again at once")
		}
		s.look.Until = time.Now().Unix()
		s.retry()
	})
	becomes("glass")
	s.Close()
	if l := core.ReadLook(dir, s.env.key()); l.Light || l.Again <= 2 {
		t.Errorf("remembered: %+v", l)
	}
}

// What an opening looked like decides about the glass, by the display's own pace.
func TestOpeningsJudgeTheGlass(t *testing.T) {
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	if s.env.opaque || s.env.still {
		t.Skip("no blur, or nothing moves")
	}
	const hz240 = 4167 * time.Microsecond
	open := func(kind string, frames, missed int, gap time.Duration) {
		w := &watched{it: core.Interaction{Kind: kind, What: core.PanelStatus, Era: s.pace.rec.Era()}}
		s.finish(w, core.FrameWatch{Every: hz240, First: 20 * time.Millisecond, Stood: 260 * time.Millisecond, Frames: frames, Missed: missed, Gap: gap}, true, 260*time.Millisecond)
	}
	s.wait(func() {
		open("open", 10, 50, 24*time.Millisecond)
		if s.look.Seen != 0 {
			t.Error("a measurement counts")
		}
		s.measuring = 0
		for range 9 {
			open("open", 60, 0, 5*time.Millisecond)
		}
		for range 9 {
			open("close", 10, 50, 24*time.Millisecond)
		}
		if s.light() || s.look.Slow() != 0 {
			t.Errorf("smooth: %+v", s.look)
		}
		for range 3 { // 42 frames a second
			open("open", 10, 50, 24*time.Millisecond)
		}
		if !s.light() {
			t.Errorf("a frame in six at 240 Hz: %+v", s.look)
		}
		s.measuring++
	})
}

// The shell's thread is never slowed down to save power.
func TestFullSpeed(t *testing.T) {
	s, _ := openReal(t, core.Settings{Style: core.Hub}, quietDemo())
	s.wait(func() {
		if !fullSpeed() {
			t.Error("Windows refused")
		}
		if p, _, _ := kernel32.NewProc("GetThreadPriority").Call(uintptr(windows.CurrentThread())); int32(p) != 1 {
			t.Errorf("priority %d", int32(p))
		}
	})
}
