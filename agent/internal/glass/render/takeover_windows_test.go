// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"image"
	"runtime"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

// The tests' shells take Ctrl+Alt+Shift+F24, not the product's letter: an Orbithread running on this PC has that one.
func init() { hotkeyVK = 0x87 }

// Another program has the hotkey: the shell says so, and all else of it works.
func TestHotkeyTaken(t *testing.T) {
	taken, letGo, gone := make(chan bool), make(chan struct{}), make(chan struct{})
	go func() { // a hotkey belongs to a thread
		defer close(gone)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		r, _, _ := procRegisterHotKey.Call(0, 77, 0x2|0x1|0x4|0x4000, hotkeyVK)
		taken <- r != 0
		<-letGo
		procUnregisterHotKey.Call(0, 77)
	}()
	if !<-taken {
		close(letGo)
		t.Fatal("this PC has another program with the hotkey (a running shell?)")
	}
	s := openSmall(t, &fakeHost{})
	eventually(t, "it says who has the hotkey", func() bool { return s.Stats().Hotkey == HotkeyName+" belongs to another app" })
	if r := s.Stats(); r.Error != "" {
		t.Errorf("a taken hotkey is an error: %s", r.Error)
	}
	s.Hide(true)
	eventually(t, "it still hides", func() bool { return s.Stats().Hidden })
	close(letGo)
	<-gone
	s.wait(func() { s.onTimer(timerTick) }) // the next minute
	if h := s.Stats().Hotkey; h != "" {
		t.Errorf("the other program let go of it: %q", h)
	}
	s.Close()

	s = openSmall(t, &fakeHost{})
	defer s.Close()
	time.Sleep(200 * time.Millisecond)
	if h := s.Stats().Hotkey; h != "" {
		t.Errorf("the hotkey is free again: %q", h)
	}
}

// The keyboard hook is there while its switch is on and the shell runs, and at no other time. A second hook is refused
// while one is there, so StartKeys tells.
func TestHookOnlyWhileOn(t *testing.T) {
	hooked := func() bool {
		k, err := core.StartKeys(0, wmKey, false)
		if err != nil {
			return true
		}
		k.Stop()
		return false
	}
	s := openSmall(t, &fakeHost{})
	defer s.Close()
	set := core.Settings{Style: core.Float, Dir: t.TempDir()}
	if _, k := s.takeovers(); k != nil || hooked() {
		t.Error("a hook with the switch off")
	}
	set.TakeKeys = true
	s.Set(set)
	eventually(t, "the hook", func() bool { _, k := s.takeovers(); return k != nil && hooked() })
	set.Style = core.Hub
	s.Set(set)
	eventually(t, "the hook in another style", func() bool { _, k := s.takeovers(); return k != nil && hooked() })
	set.TakeKeys = false
	s.Set(set)
	eventually(t, "no hook", func() bool { _, k := s.takeovers(); return k == nil && !hooked() })
	set.TakeKeys = true
	s.Set(set)
	eventually(t, "the hook again", hooked)
	s.Close()
	if hooked() {
		t.Error("a hook is left after the shell closed")
	}
}

// The keyboard is given back before the taskbar, which may take a while: until then Start would stay shut, for a shell that reads no key any
// more. Both when the shell ends and when its settings let go of both. The Taskbar here does nothing.
func TestKeysGoFirst(t *testing.T) {
	for _, how := range []string{"closed", "switched off"} {
		s := openSmall(t, &fakeHost{})
		defer s.Close()
		set := core.Settings{Style: core.Float, Dir: t.TempDir(), TakeKeys: true}
		s.Set(set)
		if _, k := s.takeovers(); k == nil {
			t.Fatal("no hook")
		}
		hooked := make(chan bool, 1)
		s.wait(func() {
			s.restore = func(tray *core.Taskbar) error {
				if tray == nil {
					return nil
				}
				k, err := core.StartKeys(0, wmKey, false) // refused while there is one
				k.Stop()
				hooked <- err != nil
				return nil
			}
			s.mu.Lock()
			s.tray = &core.Taskbar{}
			s.mu.Unlock()
		})
		if how == "closed" {
			s.Close()
		} else {
			set.TakeKeys = false
			s.Set(set)
		}
		select {
		case on := <-hooked:
			if on {
				t.Errorf("%s: the taskbar comes back while the hook still takes keys", how)
			}
		default:
			t.Errorf("%s: the taskbar stays hidden", how)
		}
	}
}

// The hook is installed again when the PC wakes up and when it is unlocked, and a refusal is in the report.
func TestHookAfterWake(t *testing.T) {
	s := openSmall(t, &fakeHost{})
	defer s.Close()
	s.Set(core.Settings{Style: core.Float, Dir: t.TempDir(), TakeKeys: true})
	var mine *core.Keys
	n := 0
	s.wait(func() {
		_, mine = s.takeovers()
		s.again = func(k *core.Keys) {
			if n++; k == nil || k != mine {
				t.Error("another hook than the shell's")
			}
		}
		for _, m := range []struct {
			what    string
			msg, wp uintptr
			again   int
		}{
			{"on battery", wmPowerBroadcast, 0xA, 0},
			{"awake by itself", wmPowerBroadcast, 0x12, 1},
			{"awake for the user", wmPowerBroadcast, 0x7, 1},
			{"locked", wmSessionChange, 7, 0},
			{"unlocked", wmSessionChange, 8, 1},
		} {
			n = 0
			if procSendMessageW.Call(s.ctl, m.msg, m.wp, 0); n != m.again {
				t.Errorf("%s: installed again %d times, want %d", m.what, n, m.again)
			}
		}
		s.again = (*core.Keys).Again
		procSendMessageW.Call(s.ctl, wmKey, uintptr(core.KeyHook), 0)
	})
	if s.Stats().Keys == "" {
		t.Error("the hook is gone, and the report says that it works")
	}
	s.wait(func() { procSendMessageW.Call(s.ctl, wmKey, uintptr(core.KeyHook), 1) })
	if why := s.Stats().Keys; why != "" {
		t.Errorf("it is there again: %q", why)
	}
}

// The shell is hidden by its shortcut and Win is held for a while: no numbers are seen, so letting go opens what a tap opens.
func TestNumbersWhileHidden(t *testing.T) {
	was := WinHeld
	defer func() { WinHeld = was }()
	WinHeld = func() bool { return true }
	if fullScreenApp(mainScreenNow().mon) {
		t.Skip("a full-screen app is in front: that alone keeps the numbers away")
	}
	s := openSmall(t, &fakeHost{})
	defer s.Close()
	s.wait(func() {
		s.full = false
		s.measuring++
		s.key(core.KeyWinDown, 0)
		if s.onTimer(timerNumbers); !s.desk.Numbers {
			t.Error("no numbers while it shows")
		}
		if s.key(core.KeyToggle, 0); len(s.desk.Open) != 0 {
			t.Errorf("after them letting go opens %v", s.desk.Open)
		}
		s.hide(true)
		s.key(core.KeyWinDown, 0)
		if s.onTimer(timerNumbers); s.desk.Numbers || s.numbers.shown {
			t.Error("numbers that nobody sees count as shown")
		}
		if s.key(core.KeyToggle, 0); !s.desk.IsOpen(core.PanelLauncher) || s.desk.Hidden {
			t.Errorf("letting go does nothing: open %v, hidden %v", s.desk.Open, s.desk.Hidden)
		}
	})
}

// With Windows' animation effects off nothing springs, grows or slides: a panel is in its place at once and fades.
func TestStillOnlyFades(t *testing.T) {
	for _, still := range []bool{false, true} {
		s := openSmall(t, &fakeHost{st: core.State{ReduceMotion: still}})
		s.wait(func() {
			if s.env.still && !still {
				t.Log("Windows' animation effects are off here")
			}
			s.full = false
			s.measuring++ // leave the user's keyboard alone
			s.toggle(core.PanelLauncher)
			top := s.surfaces["launcher"].st.top
			if moves := !top.zoom.rest; moves == s.k.still || still && !s.k.still {
				t.Errorf("still %v: the panel grows: %v", s.k.still, moves)
			}
			if d := top.fadeTo(1, time.Second); s.k.still && d > 120*time.Millisecond {
				t.Errorf("a fade of %v", d)
			}
			s.toggle(core.PanelLauncher)
			if f := s.surfaces["launcher"]; f == nil || f.gone == 0 {
				t.Error("it doesn't close")
			} else if moves := !top.zoom.rest || !top.pos.rest; still && moves {
				t.Error("still, but it sinks")
			}
		})
		s.Close()
	}
}

// A panel that is told to close while it still grows turns round: it sets off from where it is, with its speed.
func TestPanelTurnsRound(t *testing.T) {
	s := openSmall(t, &fakeHost{})
	defer s.Close()
	still := false
	s.wait(func() {
		still = s.env.still
		s.full = false
		s.measuring++
		s.toggle(core.PanelLauncher)
	})
	if still {
		t.Skip("Windows' animation effects are off")
	}
	time.Sleep(60 * time.Millisecond)
	s.wait(func() {
		top := s.surfaces["launcher"].st.top
		if !top.zoom.moving(s.k.now(), 0.001) {
			t.Error("it doesn't move after 60 ms")
		}
		s.toggle(core.PanelLauncher)
		if z := top.zoom.x; z.From <= 0.3 || z.V0 == 0 || z.To >= 1 {
			t.Errorf("it starts over instead of turning round: %+v", z)
		}
		s.toggle(core.PanelLauncher)
		if f := s.surfaces["launcher"]; f.gone != 0 || top.zoom.x.To != 1 {
			t.Errorf("and it doesn't come back: gone %v, %+v", f.gone, top.zoom.x)
		}
	})
}

// tinted counts the points of a line that are the flat tint of opaque glass, and gives the first of them (-1: none).
func tinted(img *image.RGBA) (n, first int) {
	first = -1
	tint := opaqueTint[core.Glass]
	near := func(a uint8, b uint32) bool { d := int(a) - int(b&0xFF); return d > -6 && d < 6 }
	for i, p := 0, img.Pix; i < len(p); i += 4 {
		if near(p[i], tint>>16) && near(p[i+1], tint>>8) && near(p[i+2], tint) {
			if n++; first < 0 {
				first = i / 4
			}
		}
	}
	return n, first
}

// onWallpaper opens the small scene over a wallpaper, made of opaque glass or not, and calls f with it once its dock has
// just set off from below the edge.
func onWallpaper(t *testing.T, opaque bool, f func(s *Shell)) {
	t.Helper()
	if platform.ScreenLocked() || !displayOn(t) {
		t.Skip("the PC is locked or the display is off")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	_, end := curtain(readEnv(false).mon)
	defer end()
	s := openSmall(t, &fakeHost{})
	defer s.Close()
	time.Sleep(time.Second) // the first pictures are drawn
	still := false
	s.wait(func() {
		still = s.env.still
		s.full = false
		s.measuring++
		s.freeScene()
		s.env.opaque = opaque
		s.update()
	})
	if still {
		t.Skip("Windows' animation effects are off")
	}
	f(s)
}

// On the screen: with transparency effects off the glass is its flat tint whatever is behind it; with them on it shows
// the desktop.
func TestGlassOverDesktop(t *testing.T) {
	for _, opaque := range []bool{false, true} {
		onWallpaper(t, opaque, func(s *Shell) {
			var at box4
			s.wait(func() {
				r := s.surfaces["dock"].R // the gaps between the icons, from left to right
				at = s.phys(core.Rect{X: r.X + 60, Y: r.Y + 20, W: 340, H: 1})
			})
			time.Sleep(3500 * time.Millisecond)
			if want := map[bool]string{false: "glass", true: "opaque"}[opaque]; s.Stats().Glass != want {
				t.Errorf("made of %q, not %q", s.Stats().Glass, want)
			}
			img := grab(at)
			w := img.Bounds().Dx()
			flat, _ := tinted(img)
			t.Logf("opaque %v: %d of %d points are the flat tint", opaque, flat, w)
			if opaque && flat < w/10 || !opaque && flat > w/20 {
				t.Errorf("opaque %v: %d of %d points are the flat tint", opaque, flat, w)
			}
		})
	}
}

// The spring on the screen has to be the one the renderer reckons with (core.Spring): the renderer turns it round, and
// throws a sunk surface away, by its own reckoning.
func TestSpringOnScreen(t *testing.T) {
	onWallpaper(t, true, func(s *Shell) {
		var at box4
		var up time.Duration
		s.wait(func() {
			f := s.surfaces["dock"] // a gap in it, from top to bottom
			at = s.phys(core.Rect{X: f.R.X + 62, Y: f.R.Y - 10, W: 1, H: s.env.screen().H - f.R.Y + 10})
			up = f.st.top.pos.y.Settle(1)
		})
		top := func() int { _, y := tinted(grab(at)); return y }
		time.Sleep(up + 60*time.Millisecond) // a few frames until it sets off
		early := top()
		time.Sleep(4 * time.Second)
		rest := top()
		if rest < 0 {
			t.Fatal("no dock on the screen")
		}
		if d := early - rest; early < 0 || d > 3 || d < -3 {
			t.Errorf("it should rest after %v; at %v the dock is at %d, its place is %d", up.Round(time.Millisecond), (up + 60*time.Millisecond).Round(time.Millisecond), early, rest)
		}

		// It goes: the last that is seen of it is at the edge, not half way. On a slow PC a look takes as long as half of the way: then it has to be
		// where its spring can have brought it since the look before.
		var goes core.Spring
		s.wait(func() { s.hide(true); goes = s.surfaces["dock"].st.top.pos.y })
		last, lastAt, goneAt := rest, clock(), clock()
		for from := time.Now(); time.Since(from) < 3*time.Second; time.Sleep(4 * time.Millisecond) {
			began := clock()
			y := top()
			goneAt = clock()
			if y < 0 {
				break
			}
			last, lastAt = y, began
		}
		h := int(at.b - at.t)
		blind := goneAt - lastAt + refreshPeriod()
		if left := leftAfter(goes, float64(last-rest), blind, float64(h-rest)); h-last > h/3 && left > float64(h)/3 {
			t.Errorf("the dock vanishes with its top %d px above the screen's edge, of %d; %v later %.0f px of it should still be seen", h-last, h-rest, blind, left)
		} else if h-last > h/3 {
			t.Logf("nobody looked for %v, in which the dock went from %d px above the edge to %.0f", blind, h-last, left)
		}
	})
}
