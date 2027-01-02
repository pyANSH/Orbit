// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"fmt"
	"image"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene/demo"
)

// What happens around a wake: the shell is made again in many turns, and nothing of it shows meanwhile. All of this runs while the PC is
// locked: the keys are messages to the shell's own window, the pointer is the test's.

// wake makes all again as after a wake, and runs f in the middle of it.
func wake(t *testing.T, s *Shell, f func()) {
	t.Helper()
	s.wait(func() {
		s.remakeSoon(s.env)
		if s.making == 0 {
			t.Error("it isn't made in turns")
		}
	})
	s.wait(func() {
		if s.making == 0 || len(s.surfaces) != 0 {
			t.Errorf("not in the middle of it: until %v, %d surfaces", s.making, len(s.surfaces))
		}
		f()
	})
}

// back waits until something shows again and nothing waits any more.
func back(t *testing.T, s *Shell, what string) {
	t.Helper()
	eventually(t, what+": all is back", func() (ok bool) {
		s.wait(func() { ok = !s.blind() && len(s.held) == 0 && s.alarms.at[timerMake] == 0 })
		return ok
	})
}

// post is a message through the queue, as a key comes.
func (s *Shell) post(msg uint32, wp uintptr) { procPostMessageW.Call(s.ctl, uintptr(msg), wp, 0) }

// What is typed while the shell is made again after a wake is there when it is back: all of it, once, in its order, however the making ends.
func TestKeysWhileMaking(t *testing.T) {
	ownPointer(t, -9000, -9000)
	var real, other atomic.Pointer[screenEnv]
	ends := map[string]func(s *Shell){
		"by itself":              func(s *Shell) {},
		"by another rebuild":     func(s *Shell) { s.remakeSoon(s.env) },
		"by one in one turn":     func(s *Shell) { s.rebuild(s.env) },
		"by a lost device":       func(s *Shell) { panic(hresult{"BeginDraw", 0x887A0005}) },
		"by another screen":      func(s *Shell) { real.Store(other.Load()); s.strayed() },
		"by the end of the time": func(s *Shell) { s.making = clock() },
	}
	for how, end := range ends {
		s, h := openReal(t, core.Settings{Style: core.Float}, quietDemo())
		s.wait(func() {
			env := s.env
			real.Store(&env)
			env.mon.r -= 200
			env.area, env.name = env.mon, "another"
			other.Store(&env)
			s.readGeo = func() geometry { return real.Load().geometry() }
			s.readEnv = func(bool) screenEnv { return *real.Load() }
			s.toggle(core.PanelLauncher)
		})
		wake(t, s, func() {
			for _, c := range "zq" {
				s.post(wmChar, uintptr(c))
			}
		})
		s.wait(func() {
			if s.desk.Query != "" || len(s.held) == 0 {
				t.Errorf("%s: %q is typed into nothing, %d wait", how, s.desk.Query, len(s.held))
			}
		})
		s.do(func() { end(s) })
		for _, c := range "xw" {
			s.post(wmChar, uintptr(c))
		}
		s.post(wmKeyDown, 0x08) // nothing's: it mustn't stop the rest
		s.post(wmChar, '\b')
		s.post(wmKeyDown, 0x0D)
		eventually(t, how+": the question is asked", h.did(core.Action{Kind: "ask", Arg: "zqx"}))
		back(t, s, how)
		if a := h.all(); len(a) != 1 {
			t.Errorf("%s: %+v", how, a)
		}
		if e := s.Stats().Error; e != "" {
			t.Errorf("%s: %s", how, e)
		}
		s.Close()
	}

	// A full-screen app comes meanwhile: Win was pressed before, and is answered once.
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	wake(t, s, func() {
		s.post(wmKey, uintptr(core.KeyWinDown))
		s.post(wmKey, uintptr(core.KeyToggle))
		s.do(func() { s.full = true })
	})
	back(t, s, "a full-screen app")
	s.wait(func() {
		if !s.shown(core.PanelLauncher) || s.desk.Numbers || s.numbers != (numbers{}) {
			t.Errorf("open %v, numbers %v %+v", s.desk.Open, s.desk.Numbers, s.numbers)
		}
		s.desk.closeAll()
		s.update()
	})
	// The numbers were up when the PC went to sleep, and Win was let go before the shell was back: they go, and nothing opens.
	was := WinHeld
	defer func() { WinHeld = was }()
	WinHeld = func() bool { return true }
	s.wait(func() {
		s.numbers.down()
		s.numbers.look(true, true)
		s.showNumbers()
		if !s.desk.Numbers {
			t.Error("no numbers")
		}
	})
	wake(t, s, func() { s.post(wmKey, uintptr(core.KeyToggle)) })
	back(t, s, "the numbers")
	s.wait(func() {
		if s.desk.Numbers || len(s.desk.Open) != 0 {
			t.Errorf("after them: numbers %v, open %v", s.desk.Numbers, s.desk.Open)
		}
	})
	// Two presses of Win and the hotkey, in their order.
	wake(t, s, func() {
		s.post(wmKey, uintptr(core.KeyToggle))
		s.post(wmKey, uintptr(core.KeyToggle))
		s.post(wmKey, uintptr(core.KeyActions))
	})
	back(t, s, "three keys")
	s.wait(func() {
		if !slices.Equal(s.desk.Open, []string{core.PanelActions}) {
			t.Errorf("open %v", s.desk.Open)
		}
	})
	// The one that is closed with keys waiting ends as any other.
	wake(t, s, func() { s.post(wmKey, uintptr(core.KeyActions)) })
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("it doesn't close")
	}

	// Alt+Tab in style D: the windows are in the hub, which has to be there first.
	st := quietDemo()
	st.Active = st.Windows[0].HWND
	d, h := openReal(t, core.Settings{Style: core.Hub}, st)
	wake(t, d, func() {
		d.post(wmKey, uintptr(core.KeyNext))
		d.post(wmKey, uintptr(core.KeySwitch))
	})
	eventually(t, "the window before", h.did(core.Action{Kind: "window", ID: fmt.Sprint(st.Windows[1].HWND)}))
	back(t, d, "Alt+Tab")
	d.wait(func() {
		if d.desk.switching || len(d.desk.Open) != 0 || len(h.all()) != 1 {
			t.Errorf("open %v, still switching %v, %+v", d.desk.Open, d.desk.switching, h.all())
		}
	})
}

// Who presses Win right after a wake types on at once, with no panel there yet: the shell has the keyboard from that key on, so that no letter goes
// to the program in front, and doesn't keep it when nothing opens. The keyboard of these is the test's: a window of the shell gets it only if it has
// the focus of its thread, else the program in front.
func TestTypingAfterWin(t *testing.T) {
	ownPointer(t, -9000, -9000)
	was, takes := toFront, atomic.Int32{}
	t.Cleanup(func() { toFront = was })
	toFront = func(h uintptr) bool {
		takes.Add(1)
		procShowWindow.Call(h, 5)
		procSetFocus.Call(h)
		return true
	}
	focus := user32.NewProc("GetFocus")
	has := func(s *Shell) bool { h, _, _ := focus.Call(); return s.keyboard && h == s.ctl } // on the UI thread
	begin := func(t *testing.T, style core.Style, rest core.Rest) (*Shell, *fakeHost) {
		s, h := openReal(t, core.Settings{Style: style, Rest: rest}, quietDemo())
		var open []string
		had := false
		s.wait(func() {
			env := s.env
			s.readGeo = func() geometry { return env.geometry() }
			s.readEnv = func(bool) screenEnv { return env }
			s.measuring--
			had, open = has(s), s.desk.Open
		})
		if had || len(open) != 0 {
			t.Fatalf("it begins with %v open, the keyboard %v", open, had)
		}
		takes.Store(0)
		return s, h
	}
	press := func(s *Shell, keys ...core.KeyMsg) {
		for _, k := range keys {
			procSendMessageW.Call(s.ctl, wmKey, uintptr(k), 0)
		}
	}
	const hotkey = core.KeyMsg(255)
	for _, c := range []struct {
		style core.Style
		rest  core.Rest
		key   core.KeyMsg
		opens string
	}{
		{core.Float, core.RestNotch, core.KeyToggle, core.PanelLauncher},
		{core.Bar, core.RestNotch, core.KeyToggle, core.PanelLauncher},
		{core.Rail, core.RestNotch, core.KeyToggle, core.PanelLauncher},
		{core.Hub, core.RestNotch, core.KeyToggle, core.PanelHub},
		{core.Hub, core.RestNone, hotkey, core.PanelHub},
		{core.Float, core.RestNotch, core.KeyActions, core.KeyPanel(core.Float, core.KeyActions)},
		{core.Float, core.RestNotch, core.KeyNotices, core.KeyPanel(core.Float, core.KeyNotices)},
		{core.Float, core.RestNotch, core.KeyOverview, core.KeyPanel(core.Float, core.KeyOverview)},
	} {
		t.Run(fmt.Sprintf("%s, %s, key %d", c.style, c.rest, c.key), func(t *testing.T) {
			s, h := begin(t, c.style, c.rest)
			missed := ""
			wake(t, s, func() {
				if c.key == hotkey {
					procSendMessageW.Call(s.ctl, wmHotkey, 1, 0)
				} else {
					press(s, core.KeyWinDown)
					if has(s) {
						t.Error("Win going down takes the keyboard")
					}
					press(s, c.key)
				}
				if !has(s) || s.making == 0 {
					t.Errorf("the keyboard is the shell's: %v, still making: %v", has(s), s.making != 0)
				}
				for _, r := range "zqx" {
					if !has(s) {
						missed += string(r)
						continue
					}
					s.post(wmChar, uintptr(r))
				}
			})
			back(t, s, "typed")
			s.wait(func() {
				if missed != "" || !s.desk.IsOpen(c.opens) || !s.shown(c.opens) || takesText(c.opens) && s.desk.Query != "zqx" {
					t.Errorf("open %v with %q, the program in front got %q", s.desk.Open, s.desk.Query, missed)
				}
			})
			time.Sleep(5 * keysAfter)
			s.wait(func() {
				if !has(s) || takes.Load() != 1 {
					t.Errorf("the open panel has the keyboard: %v, taken %d times", has(s), takes.Load())
				}
				if takesText(c.opens) {
					s.post(wmKeyDown, 0x0D)
				}
			})
			if takesText(c.opens) {
				eventually(t, "Enter does what was typed", h.did(core.Action{Kind: "ask", Arg: "zqx"}))
			} else {
				s.wait(func() { s.desk.closeAll(); s.update() })
			}
			givenBack(t, s)
			if e := s.Stats().Error; e != "" {
				t.Error(e)
			}
		})
	}

	// What opens nothing in the end leaves the keyboard where it is, or gives it back while the shell is still being made.
	for what, c := range map[string]struct {
		do    func(s *Shell)
		opens []string
		takes int32
	}{
		"twice":             {func(s *Shell) { press(s, core.KeyToggle, core.KeyToggle) }, nil, 1},
		"three times":       {func(s *Shell) { press(s, core.KeyToggle, core.KeyToggle, core.KeyToggle) }, []string{core.PanelLauncher}, 2},
		"Esc":               {func(s *Shell) { press(s, core.KeyToggle); procSendMessageW.Call(s.ctl, wmKeyDown, 0x1B, 0) }, nil, 1},
		"a click elsewhere": {func(s *Shell) { press(s, core.KeyToggle); procSendMessageW.Call(s.ctl, wmActivate, 0, 0) }, nil, 1},
		"a click, and again": {func(s *Shell) {
			press(s, core.KeyToggle)
			procSendMessageW.Call(s.ctl, wmActivate, 0, 0)
			press(s, core.KeyToggle)
		}, []string{core.PanelLauncher}, 2},
		"a combination":     {func(s *Shell) { press(s, core.KeyWinDown, core.KeyWinOver) }, nil, 0},
		"after the numbers": {func(s *Shell) { s.numbers.shown = true; press(s, core.KeyToggle) }, nil, 0},
		"Alt+Tab":           {func(s *Shell) { press(s, core.KeyNext, core.KeyCancel) }, nil, 0},
	} {
		t.Run(what, func(t *testing.T) {
			s, _ := begin(t, core.Float, core.RestNotch)
			wake(t, s, func() {
				c.do(s)
				if has(s) != (c.opens != nil) || s.making == 0 {
					t.Errorf("the keyboard is the shell's: %v, still making: %v", has(s), s.making != 0)
				}
			})
			back(t, s, what)
			time.Sleep(5 * keysAfter)
			s.wait(func() {
				if !slices.Equal(s.desk.Open, c.opens) || s.keyboard != (c.opens != nil) || takes.Load() != c.takes {
					t.Errorf("open %v, keyboard %v, taken %d times", s.desk.Open, s.keyboard, takes.Load())
				}
			})
		})
	}

	// The key itself finds out that the screen is another one, and nothing shows until that is settled.
	t.Run("another screen", func(t *testing.T) {
		s, _ := begin(t, core.Float, core.RestNotch)
		settled := make(chan struct{})
		var once sync.Once
		settle := func() { once.Do(func() { close(settled) }) }
		defer settle()
		s.wait(func() {
			env := s.env
			env.mon.r -= 200
			env.area, env.name = env.mon, "another"
			s.readGeo = func() geometry { return env.geometry() }
			s.readEnv = func(bool) screenEnv { <-settled; return env }
			press(s, core.KeyToggle)
			if !s.astray {
				t.Error("it isn't noticed")
			}
		})
		eventually(t, "the keyboard comes before the panel", func() (ok bool) {
			s.wait(func() { ok = has(s) && s.astray && !s.shown(core.PanelLauncher) })
			return ok
		})
		s.post(wmChar, 'z')
		settle()
		back(t, s, "another screen")
		s.wait(func() {
			if !s.shown(core.PanelLauncher) || s.desk.Query != "z" || !has(s) {
				t.Errorf("open %v with %q, keyboard %v", s.desk.Open, s.desk.Query, has(s))
			}
		})
	})
}

// The same with Windows' own word on who has the keyboard.
func TestTypingAfterWinLive(t *testing.T) {
	screenOn(t)
	ownPointer(t, -9000, -9000)
	app := anApp(t, 40)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	s.wait(func() { s.measuring-- })
	wake(t, s, func() {
		procSendMessageW.Call(s.ctl, wmKey, uintptr(core.KeyToggle), 0)
		if at := inFront(); at != s.ctl || s.making == 0 || s.before != app {
			t.Errorf("in front is %x, not the shell; still making: %v; it goes back to %x, not %x", at, s.making != 0, s.before, app)
		}
	})
	back(t, s, "Win")
	s.wait(func() { s.toggle(core.PanelLauncher) })
	givenBack(t, s)
	eventually(t, "the program has it again", func() bool { return inFront() == app })
}

// The pointer goes away while nothing shows, and no window is there to tell. What only it held open closes when the shell is back.
func TestLeaveAfterWake(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	for _, c := range []struct {
		what  string
		style core.Style
		open  func(s *Shell)
		on    string // where the pointer is
	}{
		{"the sidecar", core.Rail, func(s *Shell) { s.desk.open(core.PanelSide, true); s.desk.Called = false; s.update() }, "side/when"},
		{"a preview", core.Rail, func(s *Shell) {
			s.callIn(false)
			s.desk.open(core.PanelFly, true)
			s.desk.FlyApp = quietDemo().Windows[0].App
			s.update()
		}, "orb"},
		{"the style", core.Float, func(s *Shell) { s.callIn(false) }, "app:" + quietDemo().Apps[0].ID},
		{"the tabs", core.Bar, func(s *Shell) { s.callIn(false) }, "bar/start"},
	} {
		for _, how := range []string{"made", "comeBack"} {
			name := c.what + ", " + how
			s, _ := openReal(t, core.Settings{Style: c.style}, quietDemo())
			is := &atomic.Pointer[screenEnv]{}
			var env screenEnv
			s.wait(func() {
				env = s.env
				is.Store(&env)
				s.readGeo = func() geometry { return is.Load().geometry() }
				s.readEnv = func(bool) screenEnv { return env }
				c.open(s)
				_, x, y := s.middle(t, c.on)
				p.put(x, y)
				s.isOn(s.windowUnder(s.cursor()))
			})
			held := func() (on bool) {
				s.wait(func() { on = s.desk.Called || len(s.desk.Open) > 0 })
				return on
			}
			away := func() {
				for _, id := range []int{timerLeave, timerRest} { // they went off when nothing showed
					s.stopTimer(id)
					s.onTimer(id)
				}
				p.put(-9000, -9000)
			}
			if how == "made" {
				wake(t, s, away)
			} else {
				s.wait(func() {
					another := env
					another.mon.r -= 200
					is.Store(&another)
					if !s.strayed() {
						t.Errorf("%s: another screen isn't noticed", name)
					}
					away()
					is.Store(&env)
				})
			}
			back(t, s, name)
			if !held() {
				t.Errorf("%s: it went before anyone could come back to it", name)
			}
			eventually(t, name+": it closes", func() bool { return !held() })
			s.Close()
		}
	}
	// One that a key brought in has the time of any such: the pointer may still come.
	p.put(-9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	s.wait(func() { s.callIn(true) })
	wake(t, s, func() {})
	back(t, s, "called by a key")
	time.Sleep(3 * leaveAfter)
	s.wait(func() {
		if !s.desk.Called {
			t.Error("called by a key, and gone at once after a wake")
		}
	})
}

// The time a style stays after its last use counts from when it shows again. With what was left of it from before, a style that is made again
// went a moment after it had come, or before anyone saw it whole.
func TestStaysAfterMaking(t *testing.T) {
	ownPointer(t, -9000, -9000)
	for how, again := range map[string]func(s *Shell){
		"made": func(s *Shell) { s.rebuild(s.env) },
		"comeBack": func(s *Shell) {
			s.astray = true
			s.comeBack()
		},
	} {
		s, _ := openReal(t, core.Settings{Style: core.Bar}, quietDemo())
		var from time.Duration
		s.wait(func() {
			s.callIn(false)
			if !s.resting || s.alarms.at[timerRest] == 0 {
				t.Errorf("%s: it wouldn't go at all", how)
			}
			s.alarms.at[timerRest] = clock() + time.Millisecond // it was called that long ago
			again(s)
			from = clock()
		})
		time.Sleep(leaveAfter / 2)
		s.wait(func() {
			if !s.desk.Called && clock()-from < leaveAfter {
				t.Errorf("%s: it shows again, and has gone within %v", how, clock()-from)
			}
		})
		eventually(t, how+": it goes, for nobody uses it", func() (gone bool) { s.wait(func() { gone = !s.desk.Called }); return gone })
		s.Close()
	}
}

// The island closes with the pointer on its lower part, which is on nothing of the shell then: the tabs go. The island has another input window
// from then on, and Windows told only the last one that the pointer had left.
func TestIslandLetsGo(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	for _, rest := range []core.Rest{core.RestNotch, core.RestSmall} {
		s, _ := openReal(t, core.Settings{Style: core.Bar, Rest: rest}, quietDemo())
		eventually(t, "the island is made ahead", func() (ok bool) {
			s.wait(func() { ok = !s.warmed.IsZero() && s.alarms.at[timerWarm] == 0 })
			return ok
		})
		s.wait(func() { s.callIn(false); s.toggle(core.PanelIsland) })
		time.Sleep(400 * time.Millisecond)
		s.wait(func() {
			f := s.surfaces["island"]
			r := s.phys(f.R)
			p.put((r.l+r.r)/2, r.b-20)
			if s.windowUnder(s.cursor()) != f.input {
				t.Errorf("%s: the pointer isn't on the open island", rest)
				return
			}
			s.inside, s.on = true, "island"
			was := f.input
			s.toggle(core.PanelIsland)
			if f.input == was {
				t.Errorf("%s: it keeps its input window: this tests nothing", rest)
			}
		})
		eventually(t, string(rest)+": the tabs go", func() (gone bool) { s.wait(func() { gone = !s.desk.Called }); return gone })
		s.Close()
	}
}

// The user has the Windows taskbar shown while the shell hides it. No change of a setting has the shell think that it is hidden, and one click
// on the menu's entry hides it. The Taskbar here does nothing.
func TestShownTaskbarStays(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	shows := make(chan bool, 9)
	set := core.Settings{Style: core.Float, HideTaskbar: true, Dir: t.TempDir()}
	s.wait(func() {
		env := s.env
		s.readEnv = func(bool) screenEnv { return env }
		s.show = func(_ *core.Taskbar, on bool) error { shows <- on; return nil }
		s.restore = func(*core.Taskbar) error { return nil }
		s.mu.Lock()
		s.tray, s.trayGone, s.set = &core.Taskbar{}, true, set
		s.mu.Unlock()
	})
	next := func() (on, any bool) {
		select {
		case on = <-shows:
			return on, true
		case <-time.After(time.Second):
			return false, false
		}
	}
	gone := func() (gone, checked bool) {
		s.wait(func() {
			items, _ := s.menuItems(nil)
			gone, checked = s.trayGone, items[0].checked
		})
		return
	}
	click := func() {
		s.wait(func() {
			items, _ := s.menuItems(nil)
			s.act(items[0].act)
		})
	}
	s.Set(set)
	if g, _ := gone(); !g {
		t.Error("the shell hides it, and doesn't know")
	}
	click()
	if on, any := next(); !on || !any {
		t.Fatal("the menu doesn't show it")
	}
	for i, change := range []func(){func() { set.Rest = core.RestAlways }, func() { set.Style = core.Bar }, func() { set.Rest = core.RestSmall }} {
		change()
		s.Set(set)
		if g, checked := gone(); g || !checked {
			t.Errorf("after change %d: it counts as hidden %v, the menu has it checked %v", i, g, checked)
		}
	}
	click()
	if on, any := next(); on || !any {
		t.Error("one click doesn't hide it")
	}
	if g, checked := gone(); !g || checked {
		t.Errorf("hidden again: %v, checked %v", g, checked)
	}
	// Another one that is hidden from the start isn't shown because the last was.
	click()
	next()
	set.HideTaskbar = false
	s.Set(set)
	if g, _ := gone(); g || s.trayOn.Load() {
		t.Error("nobody hides it any more, and the shell remembers another one")
	}
	select {
	case on := <-shows:
		t.Errorf("nobody asked for it: shown %v", on)
	default:
	}
}

// Explorer doesn't take the taskbar back: the report says so, also after the shell, the user is told once, and it is forgotten when it is back.
func TestRestoreFailureSaid(t *testing.T) {
	ownPointer(t, -9000, -9000)
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	set := core.Settings{Style: core.Float, Dir: t.TempDir()}
	fails := atomic.Bool{}
	fails.Store(true)
	result := func() error {
		if fails.Load() {
			return core.ErrNotBack
		}
		return nil
	}
	has := func() { // one is hidden
		s.wait(func() {
			s.mu.Lock()
			s.tray, s.trayGone = &core.Taskbar{}, true
			s.mu.Unlock()
		})
	}
	s.wait(func() {
		env := s.env
		s.readEnv = func(bool) screenEnv { return env }
		s.show = func(_ *core.Taskbar, on bool) error { return result() }
		s.restore = func(tray *core.Taskbar) error {
			if tray == nil {
				return nil
			}
			return result()
		}
		s.recover = func(string) error { return result() }
	})
	said := func() (what string) {
		s.wait(func() { what = s.desk.Say; s.desk.Say = ""; s.update() })
		return what
	}
	reported := func() bool { return strings.Contains(s.Stats().Tray, core.ErrNotBack.Error()) }
	has()
	s.Set(set)
	if !reported() {
		t.Errorf("given back in vain, and the report says %q", s.Stats().Tray)
	}
	if what := said(); what != saidNotBack {
		t.Errorf("the user reads %q", what)
	}
	s.Set(set) // still not
	if !reported() || said() != "" {
		t.Error("it isn't back, and that is forgotten or said once more")
	}
	fails.Store(false)
	s.Set(set)
	if r := s.Stats().Tray; r != "" {
		t.Errorf("it is back, and the report says %q", r)
	}
	// Shown for good by the menu.
	has()
	fails.Store(true)
	s.wait(func() { s.trayOn.Store(false); s.act(core.Action{Kind: "showTaskbar"}) })
	eventually(t, "it is said", func() bool { return reported() && said() == saidNotBack })
	// What works then says so, whichever way it turned.
	for _, way := range []string{"hidden", "shown"} {
		fails.Store(false)
		s.wait(func() { s.act(core.Action{Kind: "showTaskbar"}) })
		eventually(t, "a success clears it: "+way, func() bool { return s.Stats().Tray == "" })
		if way == "hidden" { // and now a hiding fails, so that the next success is a showing
			s.wait(func() { s.act(core.Action{Kind: "showTaskbar"}) })
			fails.Store(true)
			s.wait(func() { s.act(core.Action{Kind: "showTaskbar"}) })
			eventually(t, "it fails again", reported)
			said()
		}
	}
	s.wait(func() { s.trayOn.Store(false) })
	// At the end of the shell.
	fails.Store(false)
	s.Set(set)
	has()
	if reported() {
		t.Error("an old failure stays")
	}
	fails.Store(true)
	s.Close()
	if !reported() {
		t.Errorf("after the end the report says %q", s.Stats().Tray)
	}
	// It ends well after a show that failed, with a success between them and without.
	for _, between := range []bool{true, false} {
		s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
		var fails atomic.Bool
		fails.Store(true)
		s.wait(func() {
			env := s.env
			s.readEnv = func(bool) screenEnv { return env }
			s.show = func(*core.Taskbar, bool) error {
				if fails.Load() {
					return core.ErrNotBack
				}
				return nil
			}
			s.restore = func(*core.Taskbar) error { return nil }
			s.mu.Lock()
			s.tray, s.trayGone = &core.Taskbar{}, true
			s.mu.Unlock()
			s.act(core.Action{Kind: "showTaskbar"})
		})
		eventually(t, "the show fails", func() bool { return strings.Contains(s.Stats().Tray, core.ErrNotBack.Error()) })
		if between {
			fails.Store(false)
			s.wait(func() { s.act(core.Action{Kind: "showTaskbar"}) })
			eventually(t, "the success clears it", func() bool { return s.Stats().Tray == "" })
		}
		s.Close()
		if r := s.Stats().Tray; r != "" {
			t.Errorf("success between: %v; the taskbar is back, and after the end the report says %q", between, r)
		}
	}
}

// ---- style B at the screen's edge ----------------------------------------------------------------------

var iidInsetClip = guid("1E73E647-84C7-477A-B474-5880E0442E15")

// point3 reads one of a visual's vectors from the compositor.
func (v *visual) point3(slot int) (p [3]float32) {
	must("a vector", call(v.v, slot, uintptr(unsafe.Pointer(&p))))
	return p
}

// firstRow is the row of the monitor (px) where a hanging node begins, whatever the zoom of all it is in: every one of them grows from its
// upper side, and stands there. ok false: one of them doesn't.
func firstRow(s *Shell, f *surface, key string) (y float64, ok bool) {
	const center, offset = 12, 20
	y = float64(windowRect(f.hwnd).t - s.env.mon.t)
	path := []*visual{f.st.top}
	for k := key; k != ""; {
		v := f.st.views[k]
		if v == nil {
			return 0, false
		}
		path = append(path, v.base)
		i := slices.IndexFunc(f.st.items, func(it core.Item) bool { return it.Key == k })
		k = f.st.items[i].Parent
	}
	for _, v := range path {
		at := float64(v.point3(offset)[1])
		if !v.pos.rest { // an animation has it
			at = v.pos.y.To
		}
		if v.pos.y.From != v.pos.y.To || v.point3(center)[1] != 0 {
			return 0, false
		}
		y += at
	}
	return y, true
}

// Style B's tabs, their small form, the notch and the open island begin with the monitor's first row, at every scale: at rest, when they set off,
// on the way and when they arrive. Judged by the compositor's own tree, and at rest by what it draws.
func TestTabsHang(t *testing.T) {
	ownPointer(t, -9000, -9000)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer procSetThreadDpiContext.Call(must1(procSetThreadDpiContext.Call(^uintptr(3))))
	st := demo.State(time.Now())
	st.Media.Playing, st.Quiet = false, true
	for rest, scales := range map[core.Rest][]uint32{core.RestNotch: {96, 120, 144, 168, 192}, core.RestSmall: {120, 168}, core.RestAlways: {120}, core.RestNone: {144}} {
		s, _ := openReal(t, core.Settings{Style: core.Bar, Rest: rest}, st)
		for _, dpi := range scales {
			seen := map[string]int{}
			judge := func(when string) {
				t.Helper()
				s.wait(func() {
					for id, f := range s.surfaces {
						for _, it := range f.st.items {
							if !it.Node.Hang {
								continue
							}
							seen[id]++
							v := f.st.views[it.Key]
							if y, ok := firstRow(s, f, it.Key); !ok || y != 0 {
								t.Errorf("%s, %d dpi, %s: %s begins at row %v of the monitor, or leaves it as it grows (%v)", rest, dpi, when, id, y, !ok)
							}
							// What is drawn above that row is cut off, and it is there: else the light and the corners would be under the edge.
							var c unsafe.Pointer
							must("Clip", call(v.hung.v, 14, uintptr(unsafe.Pointer(&c))))
							inset := mustQuery(c, &iidInsetClip)
							var top, bottom float32
							must("TopInset", call(inset, 12, uintptr(unsafe.Pointer(&top))))
							must("BottomInset", call(inset, 6, uintptr(unsafe.Pointer(&bottom))))
							release(inset, c)
							if top != 0 || bottom >= 0 || v.up != int(f.st.radius(it.Node)) || v.up == 0 {
								t.Errorf("%s, %d dpi: %s is cut %v below its upper side and %v above its lower one, and drawn %d higher", rest, dpi, id, top, bottom, v.up)
							}
							if r := windowRect(f.input); f.gone == 0 && len(f.blocked) > 0 && r.t != s.env.mon.t {
								t.Errorf("%s, %d dpi: %s takes the pointer from row %d on", rest, dpi, id, r.t-s.env.mon.t)
							}
						}
					}
				})
			}
			s.wait(func() {
				env := s.env
				env.dpi = dpi
				s.readGeo = func() geometry { return env.geometry() }
				s.readEnv = func(bool) screenEnv { return env }
				s.rebuild(env)
			})
			judge("at rest")
			moves := func(what string, do func()) {
				s.wait(do)
				s.wait(func() {
					if !s.k.still && !s.moves() {
						t.Errorf("%s, %d dpi: %s moves nothing", rest, dpi, what)
					}
				})
				judge(what + ", at its start")
				for range 3 {
					time.Sleep(60 * time.Millisecond)
					judge(what + ", on the way")
				}
				eventually(t, what+": it stands", func() (ok bool) {
					s.wait(func() { s.stopTimer(timerRest); s.stopTimer(timerLeave); ok = !s.moves() || s.k.still })
					return ok
				})
				judge(what + ", at its end")
			}
			if rest != core.RestAlways {
				moves("coming in", func() { s.callIn(true) })
			}
			moves("the island opens", func() { s.toggle(core.PanelIsland) })
			moves("the island closes", func() { s.toggle(core.PanelIsland) })
			moves("the island is pressed", func() { s.surfaces["island"].st.touch("island", true, true) })
			s.wait(func() { s.surfaces["island"].st.touch("island", false, false) })
			if rest != core.RestAlways {
				moves("going", func() { s.desk.Called = false; s.update() })
			}
			for _, id := range []string{"bar", "island", "tray"} {
				if seen[id] == 0 {
					t.Errorf("%s, %d dpi: %s wasn't seen", rest, dpi, id)
				}
			}
		}
		s.Close()
	}
	drawnTabs(t, st)
}

// drawnTabs looks at what the compositor draws of each tab, without the desktop behind it: the first row is as the middle one from its first
// column to its last, square corners above, round ones below, and nothing below the tab. Animations stand still while the display is off, so
// there are none here.
func drawnTabs(t *testing.T, st core.State) {
	standStill = true
	defer func() { standStill = false }()
	st.Apps, st.Cards = nil, nil // nothing colours the notch or lies on the first row
	st.Notices = nil
	for _, rest := range []core.Rest{core.RestAlways, core.RestSmall, core.RestNotch} {
		s, _ := openReal(t, core.Settings{Style: core.Bar, Rest: rest}, st)
		for _, dpi := range []uint32{96, 120, 144, 168, 192} {
			type tab struct {
				id   string
				h    uintptr
				l, w int
				high int
			}
			var tabs []tab
			s.wait(func() {
				env := s.env
				env.dpi = dpi
				s.readGeo = func() geometry { return env.geometry() }
				s.readEnv = func(bool) screenEnv { return env }
				s.rebuild(env)
				for id, f := range s.surfaces {
					for _, p := range f.places {
						if p.Node.Hang {
							tabs = append(tabs, tab{id, f.hwnd, int(s.px(p.r.X)), int(s.px(p.r.W)), int(s.px(p.r.H))})
						}
					}
				}
			})
			if want := map[bool]int{true: 1, false: 3}[rest == core.RestNotch]; len(tabs) != want {
				t.Errorf("%s, %d dpi: %d tabs, not %d", rest, dpi, len(tabs), want)
			}
			for _, b := range tabs {
				const beside, shade = 3, 6 // the shadow is nearly black
				var img *image.RGBA
				light := func(x, y int) int { c := img.RGBAAt(beside+x, y); return int(c.R) + int(c.G) + int(c.B) }
				for try := 0; try < 40 && (img == nil || light(b.w/2, 0) <= shade); try++ { // the compositor draws when it is its turn
					time.Sleep(25 * time.Millisecond)
					img = grabWindow(b.h, box4{int32(b.l - beside), 0, int32(b.l + b.w + beside), int32(b.high + 3)})
				}
				say := func(what string, x, y int) {
					t.Errorf("%s, %d dpi, %s of %d by %d px: %s at column %d, row %d (%d)", rest, dpi, b.id, b.w, b.high, what, x, y, light(x, y))
				}
				if light(b.w/2, 0) <= shade {
					say("nothing is drawn", b.w/2, 0)
					continue
				}
				for x := range b.w {
					if light(x, 0) <= shade {
						say("a gap", x, 0)
						break
					}
					if d := light(x, 0) - light(x, 1); b.high > 20 && (d > 12 || d < -12) {
						say("a line", x, 0)
						break
					}
				}
				for _, x := range []int{0, b.w - 1} {
					if light(x, b.high-1) > light(x, 0)/2 {
						say("a square corner below", x, b.high-1)
					}
				}
				for _, x := range []int{-1, b.w} {
					if light(x, 0) > shade {
						say("something beside it", x, 0)
					}
				}
				if light(b.w/2, b.high) > shade {
					say("something below it", b.w/2, b.high)
				}
			}
		}
		s.Close()
	}
}

// The tabs do what the bar with its dock did, from the screen's first row on: clicks, an app and its menu, and the dock that is asked
// for by name.
func TestTabsTakeThePointer(t *testing.T) {
	p := ownPointer(t, -9000, -9000)
	st := quietDemo()
	for _, rest := range []core.Rest{core.RestNotch, core.RestNone, core.RestAlways, core.RestSmall} {
		s, h := openReal(t, core.Settings{Style: core.Bar, Rest: rest}, st)
		app := st.Windows[0].App
		s.Toggle(core.PanelDock)
		s.wait(func() {
			for _, id := range []string{"bar", "island", "tray"} {
				if !s.shown(id) {
					t.Errorf("%s: the dock is asked for, and %s isn't there", rest, id)
				}
			}
			s.toggle(core.PanelDock)
			s.callIn(false)
		})
		first := func(key string) (h uintptr, x, y int32) { // the node on the screen's first row
			h, x, _ = s.middle(t, key)
			y = s.env.mon.t
			p.put(x, y)
			if s.windowUnder(s.cursor()) != h {
				t.Errorf("%s: the first row over %s isn't its own", rest, key)
			}
			return h, x, y
		}
		for key, panel := range map[string]string{"bar/start": core.PanelLauncher, "island": core.PanelIsland, "bar/status": core.PanelActions, "bar/more": core.PanelTray} {
			s.wait(func() {
				in, x, y := first(key)
				send(in, x, y, wmMouseMove, wmLButtonDown, wmLButtonUp)
				if !s.shown(panel) || !slices.Contains(s.desk.Open, panel) {
					t.Errorf("%s: a click on %s opens %v, not %s", rest, key, s.desk.Open, panel)
				}
				s.desk.closeAll()
				s.update()
			})
		}
		s.wait(func() {
			in, x, y := first("app:" + app)
			send(in, x, y, wmMouseMove)
			i := hit(s.surfaces["bar"].places, s.pointer)
			items, do := s.menuItems(s.surfaces["bar"].places[i].Node)
			if do != nil || len(items) == 0 || items[0].act.ID != app {
				t.Errorf("%s: its menu is %+v", rest, items)
			}
			send(in, x, y, wmLButtonDown, wmLButtonUp)
		})
		eventually(t, "the app is chosen", h.did(core.Action{Kind: "app", ID: app}))
		s.Close()
		p.put(-9000, -9000)
	}
}

// ---- making and moving ---------------------------------------------------------------------------------

// A panel that is asked for while the shell is made again opens when it is back, whoever has it open already, and one asked for twice doesn't.
func TestToggleWhileMaking(t *testing.T) {
	ownPointer(t, -9000, -9000)
	for _, rest := range []core.Rest{core.RestSmall, core.RestNotch} {
		s, _ := openReal(t, core.Settings{Style: core.Rail, Rest: rest}, quietDemo())
		var env screenEnv
		is := &atomic.Pointer[screenEnv]{}
		s.wait(func() {
			env = s.env
			is.Store(&env)
			s.readGeo = func() geometry { return is.Load().geometry() }
			s.readEnv = func(bool) screenEnv { return env }
		})
		shown := func(want bool) func() bool {
			return func() (ok bool) {
				s.wait(func() {
					f := s.surfaces[core.PanelSide]
					ok = s.desk.IsOpen(core.PanelSide) == want && s.shown(core.PanelSide) == want && (!want || f.rests() <= clock() && s.stands(f) && s.desk.held())
				})
				return ok
			}
		}
		for what, ask := range map[string]func(){
			"in the middle": func() { wake(t, s, func() { s.Toggle(core.PanelSide) }) },
			"just before":   func() { s.Toggle(core.PanelSide); s.wait(func() { s.stale = true; s.remakeSoon(env) }) },
			"for one that the pointer had opened": func() {
				s.wait(func() { s.desk.open(core.PanelSide, true); s.update() })
				wake(t, s, func() { s.Toggle(core.PanelSide) })
			},
			"while the glass changes": func() {
				s.wait(func() { s.look.Light = !s.look.Light; s.lookAround() })
				s.Toggle(core.PanelSide)
			},
			"on another screen for a moment": func() {
				s.wait(func() {
					another := env
					another.mon.r -= 200
					is.Store(&another)
					s.strayed()
				})
				s.Toggle(core.PanelSide)
				is.Store(&env)
			},
		} {
			begun := time.Now()
			ask()
			eventually(t, fmt.Sprintf("%s: asked for %s it stands", rest, what), shown(true))
			if d := time.Since(begun); d > readyIn+2*time.Second {
				t.Errorf("%s: asked for %s it stands after %v", rest, what, d)
			}
			s.Toggle(core.PanelSide)
			eventually(t, fmt.Sprintf("%s: %s, and closed again", rest, what), shown(false))
			back(t, s, what)
			time.Sleep(300 * time.Millisecond)
		}
		wake(t, s, func() { s.Toggle(core.PanelSide); s.Toggle(core.PanelSide) })
		back(t, s, "twice")
		if !shown(false)() {
			t.Errorf("%s: asked for twice it is open", rest)
		}
		s.Close()
	}
}

// Work that nobody waits for gives way while something moves: from the click until the panel stands and has the keyboard nothing is made
// ahead, and a wake that Windows tells of late doesn't take the panel down under the user's hands.
func TestMakingGivesWay(t *testing.T) {
	ownPointer(t, -9000, -9000)
	for style, panel := range map[core.Style]string{core.Float: core.PanelStatus, core.Bar: core.PanelIsland, core.Rail: core.PanelSide} {
		s, h := openReal(t, core.Settings{Style: style, Rest: core.RestAlways}, quietDemo())
		if s.env.still {
			t.Log("Windows' animation effects are off: a panel only fades")
		}
		eventually(t, "all is made ahead", func() (ok bool) {
			s.wait(func() { ok = !s.warmed.IsZero() && s.alarms.at[timerWarm] == 0 && !s.moves() })
			return ok
		})
		builds := atomic.Int64{} // frames made ahead
		torn := false            // the UI thread's. It is asked right then: between two looks it may have come to rest and been taken down
		s.wait(func() {
			s.tearing = func() {
				if torn = true; s.surfaces[panel] == nil || s.moves() {
					t.Errorf("%s: it is taken down while it opens", style)
				}
				s.tearing = nil
			}
			env, build := s.env, s.opt.Scene
			s.readGeo = func() geometry { return env.geometry() }
			s.readEnv = func(bool) screenEnv { return env }
			s.opt.Scene = func(a core.Settings, b core.Screen, c core.State, ui core.UI) core.Frame {
				if ui.Ahead {
					builds.Add(1)
				}
				return build(a, b, c, ui)
			}
			s.warmAll(0)
			s.toggle(panel)
			s.timer(timerKeys, 60*time.Millisecond) // measuring keeps the shell from the keyboard; its turn comes all the same
			s.stale = true
			s.lookAround()
		})
		h.change(func(st *core.State) { // and news of another program
			st.Notices = append([]core.Notice{{ID: "late", Source: "windows", App: "x", Title: "x", At: time.Now()}}, st.Notices...)
		})
		steps, end := 0, false
		for !end {
			s.wait(func() {
				if end = torn; end {
					return
				}
				if s.surfaces[panel] == nil {
					t.Errorf("%s: it is gone while it opens", style)
				} else if s.moves() {
					steps++
					if n := builds.Load(); n == 0 {
						return
					}
					t.Errorf("%s: %d frames are made ahead while it opens", style, builds.Load())
				}
				end = true
			})
			time.Sleep(2 * time.Millisecond)
		}
		if steps < 3 {
			t.Errorf("%s: it was seen moving %d times", style, steps)
		}
		eventually(t, string(style)+": then all is made again, with the panel", func() (ok bool) {
			s.wait(func() { ok = !s.stale && s.making == 0 && s.shown(panel) && builds.Load() > 0 })
			return ok
		})
		s.Close()
	}
}

// The parts of the open island go over from where they are made ahead to the island that shows, and back. Nothing of them is made as it
// opens, nothing is lost or there twice, however soon it is turned round, and news gets into them.
func TestIslandFromAhead(t *testing.T) {
	ownPointer(t, -9000, -9000)
	st := demo.Heavy(time.Now())
	st.Media.Playing, st.Quiet = false, true
	for _, rest := range []core.Rest{core.RestAlways, core.RestNotch} {
		s, h := openReal(t, core.Settings{Style: core.Bar, Rest: rest}, st)
		whole := func(what string) {
			t.Helper()
			s.wait(func() {
				for id, f := range map[string]*surface{"island": s.surfaces["island"], "ahead": s.parked["island"+drawnOnly]} {
					if f == nil {
						if id == "ahead" || rest == core.RestAlways || what == "open" {
							t.Errorf("%s: no %s", what, id)
						}
						continue
					}
					for _, it := range f.st.items {
						v := f.st.views[it.Key]
						if v == nil {
							if !slices.Contains(f.st.lent, it.Key) && len(f.st.lent) == 0 {
								t.Errorf("%s: %s has no %s", what, id, it.Key)
							}
							continue
						}
						want := len(v.mat) + len(v.cont)
						in := v.base
						if v.clip != nil {
							want, in = 0, v.inner
						}
						for _, k := range f.st.items {
							if k.Parent == v.key && f.st.views[k.Key] != nil {
								want++
							}
						}
						for _, d := range f.st.dying {
							if d.from == v.inner {
								want++
							}
						}
						if n := int(in.count()); n != want {
							t.Errorf("%s: %s/%s has %d visuals, not %d", what, id, it.Key, n, want)
						}
					}
				}
			})
		}
		ready := func() (ok bool) {
			s.wait(func() {
				a := s.parked["island"+drawnOnly]
				ok = !s.warmed.IsZero() && s.alarms.at[timerWarm] == 0 && a != nil && len(a.st.lent) == 0 && !s.moves()
			})
			return ok
		}
		toggle := func() { s.wait(func() { s.toggle(core.PanelIsland) }) }
		for round, pause := range []time.Duration{400, 30, 130} {
			eventually(t, "the parts are there", ready)
			whole("closed")
			s.wait(func() {
				a := s.parked["island"+drawnOnly]
				list, input := a.st.views["isl/all"], a.input
				if list == nil {
					t.Error("no list is made ahead")
				}
				s.toggle(core.PanelIsland)
				if f := s.surfaces["island"]; f.st.views["isl/all"] != list || a.st.views["isl/all"] != nil {
					t.Errorf("%s, round %d: it is made anew", rest, round)
				} else if f.input != input {
					t.Errorf("%s, round %d: its input window is cut out anew", rest, round)
				}
			})
			whole("open")
			for range 3 {
				time.Sleep(pause * time.Millisecond)
				toggle()
			}
			whole("turned round")
		}
		eventually(t, "the parts are back", ready)
		h.change(func(st *core.State) {
			st.Notices = append([]core.Notice{{ID: "new", Source: "windows", App: "x", Title: "Something new", At: time.Now()}}, st.Notices[1:]...)
		})
		eventually(t, "news", func() (ok bool) {
			s.wait(func() {
				for _, v := range s.parked["island"+drawnOnly].st.views {
					ok = ok || v.node.Text == "Something new"
				}
			})
			return ok
		})
		eventually(t, "the parts are up to date", ready)
		toggle()
		time.Sleep(400 * time.Millisecond)
		h.change(func(st *core.State) { st.Notices = st.Notices[2:] }) // under the user's eyes
		time.Sleep(400 * time.Millisecond)
		whole("less in it")
		toggle()
		eventually(t, "the parts are back at last", ready)
		whole("at the end")
		if e := s.Stats().Error; e != "" {
			t.Error(e)
		}
		s.Close()
	}
}
