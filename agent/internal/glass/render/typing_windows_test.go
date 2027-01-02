// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
)

const (
	wsMinimizeBox = 0x00020000
	showMinimize  = 6 // the next window comes to the front
	showMinimized = 7 // nothing else changes, as when a program in the background minimizes itself
)

func inFront() uintptr { return uintptr(windows.GetForegroundWindow()) }

func iconic(h uintptr) bool { r, _, _ := procIsIconic.Call(h); return r != 0 }

// anApp opens a small window in front, on a thread of its own as another program's.
func anApp(t *testing.T, x uintptr) uintptr {
	t.Helper()
	return anAppThat(t, x, func(uint32) {})
}

// anAppThat is one that tells of every message it gets, on its own thread.
func anAppThat(t *testing.T, x uintptr, gets func(msg uint32)) uintptr {
	t.Helper()
	made, quit, gone := make(chan uintptr), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		runtime.LockOSThread()
		before := inFront()
		h, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(wide("Static"))), 0, wsPopup|wsMinimizeBox, x, 40, 90, 60, 0, 0, 0, 0)
		takeForeground(h)
		made <- h
		for {
			for m := (winMsg{}); ; {
				if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
					break
				}
				gets(m.message)
				procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
			}
			select {
			case <-quit:
				procSetForegroundWindow.Call(before)
				procDestroyWindow.Call(h)
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	h := <-made
	t.Cleanup(func() { close(quit); <-gone })
	for end := time.Now().Add(time.Second); inFront() != h; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Skip("Windows didn't let the test's window come to the front")
		}
	}
	return h
}

// twoApps opens two of them, the second in front of the first.
func twoApps(t *testing.T) (below, front uintptr) {
	t.Helper()
	below = anApp(t, 40)
	return below, anApp(t, 60)
}

// actingHost does something for an action, on the goroutine that Host.Act is called on.
type actingHost struct {
	*fakeHost
	do func()
}

func (h *actingHost) Act(a core.Action) error { h.do(); return h.fakeHost.Act(a) }

// typed opens a shell whose launcher has the keyboard.
func typed(t *testing.T, h core.Host) *Shell {
	t.Helper()
	s, err := Open(Options{Settings: core.Settings{Style: core.Float}, Scene: scene.Build, Host: h})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.wait(func() { s.toggle(core.PanelLauncher) })
	eventually(t, "the keyboard is the launcher's", func() (ok bool) {
		s.wait(func() { ok = s.keyboard && inFront() == s.ctl })
		return ok
	})
	return s
}

func givenBack(t *testing.T, s *Shell) {
	t.Helper()
	eventually(t, "the keyboard is given back", func() (ok bool) {
		s.wait(func() { ok = !s.keyboard })
		return ok
	})
}

// A click on the icon of the app in front minimizes it. That app must not get the keyboard back afterwards: what is typed
// would go into a window that nobody sees.
func TestActionAfterKeyboard(t *testing.T) {
	screenOn(t)
	below, front := twoApps(t)
	seen := make(chan uintptr, 1)
	h := &actingHost{&fakeHost{st: quietDemo()}, func() { seen <- inFront(); procShowWindow.Call(front, showMinimize) }}
	s := typed(t, h)
	s.wait(func() { s.act(core.Action{Kind: "app", ID: "x"}) })
	select {
	case at := <-seen:
		if at == s.ctl { // 0 is right too: Windows is changing over
			t.Error("the action ran while the shell had the keyboard")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the action never ran")
	}
	givenBack(t, s)
	time.Sleep(200 * time.Millisecond)
	if at := inFront(); !iconic(front) || at != below {
		t.Errorf("minimized: %v; in front is %x, not the next window %x (the minimized one is %x)", iconic(front), at, below, front)
	}
}

// The app that had the keyboard is minimized by someone else while a panel is open.
func TestKeyboardNotToMinimized(t *testing.T) {
	screenOn(t)
	below, front := twoApps(t)
	s := typed(t, &fakeHost{st: quietDemo()})
	procShowWindow.Call(front, showMinimized)
	if at := inFront(); at != s.ctl {
		t.Fatalf("in front is %x, not the shell", at)
	}
	s.wait(func() { s.toggle(core.PanelLauncher) })
	givenBack(t, s)
	time.Sleep(200 * time.Millisecond)
	if at := inFront(); at == front || at != below {
		t.Errorf("in front is %x, not the next window %x (the minimized one is %x)", at, below, front)
	}
}

// typeKey presses a letter's key and lets it go, as the keyboard does. Of any program: it goes to the one in front.
func typeKey(letter rune) {
	for _, up := range []uint32{0, 2} { // KEYEVENTF_KEYUP
		in := struct {
			kind, _  uint32
			vk, scan uint16
			flags    uint32
			time, _  uint32
			extra    uintptr
			_        [8]byte
		}{kind: 1, vk: uint16(unicode.ToUpper(letter)), flags: up}
		procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	}
}

// Who taps Win types on at once: from 30 ms after that every letter is the launcher's, and none goes to the program in front.
func TestTypedRightAfterWin(t *testing.T) {
	screenOn(t)
	ownPointer(t, -9000, -9000)
	keys := atomic.Int32{}
	app := anAppThat(t, 40, func(msg uint32) {
		if msg == wmKeyDown || msg == wmChar || msg == wmSysKeyDown {
			keys.Add(1)
		}
	})
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	eventually(t, "all is made ahead", func() (ok bool) { s.wait(func() { ok = !s.warmed.IsZero() }); return ok })
	s.wait(func() { s.measuring-- })
	for round := range 5 {
		eventually(t, "the test's window is in front", func() bool { return inFront() == app })
		if t.Failed() {
			return // the letters would go to somebody else
		}
		const word, pace = "notepad", 30 * time.Millisecond // both are what this is about
		s.post(wmKey, uintptr(core.KeyToggle))
		time.Sleep(pace)
		for _, r := range word {
			typeKey(r)
			time.Sleep(pace)
		}
		query := ""
		for range 50 {
			if s.wait(func() { query = s.desk.Query }); len(query) >= len(word) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !strings.EqualFold(query, word) || keys.Load() != 0 {
			t.Errorf("round %d: the launcher has %q, the program in front got %d messages", round, query, keys.Load())
		}
		keys.Store(0)
		s.wait(func() { s.toggle(core.PanelLauncher) })
		givenBack(t, s)
	}
}

// Windows keeps another window in front: the shell tries once more, and then doesn't believe that it has the keyboard. An action doesn't wait for
// it then. It tries again when a key or a click asks.
func TestKeyboardRefused(t *testing.T) {
	ownPointer(t, -9000, -9000)
	was := toFront
	t.Cleanup(func() { toFront = was })
	takes, yes := atomic.Int32{}, atomic.Int32{} // yes: which try is granted, 0 none
	toFront = func(uintptr) bool { return takes.Add(1) == yes.Load() }
	s, h := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	s.wait(func() { s.measuring-- })
	press := func() { procSendMessageW.Call(s.ctl, wmKey, uintptr(core.KeyToggle), 0) }
	has := func() (on bool) { s.wait(func() { on = s.keyboard }); return on }
	press()
	eventually(t, "it gives up", func() bool { return takes.Load() == 2 && !has() })
	s.wait(s.update)
	time.Sleep(5 * keysAfter)
	if n := takes.Load(); n != 2 || has() {
		t.Errorf("refused twice, it has tried %d times, and has the keyboard: %v", n, has())
	}
	s.wait(func() {
		s.act(core.Action{Kind: "app", ID: "x", Arg: "close"})
		if len(s.after) != 0 {
			t.Error("an action waits for a keyboard that the shell doesn't have")
		}
	})
	eventually(t, "the action is done", func() bool { return len(h.all()) == 1 })
	press() // it closes
	takes.Store(0)
	yes.Store(2)
	press()
	eventually(t, "the second try is granted", func() bool { return takes.Load() == 2 })
	time.Sleep(2 * frontAgain)
	if n := takes.Load(); n != 2 || !has() {
		t.Errorf("granted at the second try: it has tried %d times, and has the keyboard: %v", n, has())
	}
}

// An action that waits for the keyboard is never lost: not when a panel is opened again before that, nor when the shell
// ends. A second one waits too.
func TestWaitingActionRuns(t *testing.T) {
	screenOn(t)
	for name, then := range map[string]func(*Shell){
		"closed":       func(*Shell) {},
		"opened again": func(s *Shell) { s.toggle(core.PanelStatus) },
		"another":      func(s *Shell) { s.act(core.Action{Kind: "app", ID: "y"}) },
		"ended":        func(s *Shell) { go s.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			twoApps(t)
			h := &fakeHost{st: quietDemo()}
			s := typed(t, h)
			want := []string{"x"}
			if name == "another" {
				want = append(want, "y")
			}
			s.wait(func() {
				s.act(core.Action{Kind: "app", ID: "x"})
				if then(s); name == "another" && len(s.after) != 2 {
					t.Errorf("%d wait", len(s.after))
				}
			})
			eventually(t, "each ran once", func() bool {
				h.mu.Lock()
				defer h.mu.Unlock()
				var got []string
				for _, a := range h.acts {
					got = append(got, a.ID)
				}
				slices.Sort(got)
				return slices.Equal(got, want)
			})
		})
	}
}

// Where the whole style stands already, the pointer at its edge brings nothing: there is no first frame to wait for, and
// the record must not say that one never came. Where something comes, it is kept.
func TestNothingToSeeIsNoInteraction(t *testing.T) {
	was := coveredBy
	defer func() { coveredBy = was }()
	for _, c := range []struct {
		name          string
		style         core.Style
		rest          core.Rest
		over, hidden  bool
		in, out, look bool // an interaction when it is called in, when it goes, and when the style changes
	}{
		{name: "clear, nothing over it", style: core.Float, rest: core.RestClear, look: true},
		{name: "clear, a window over it", style: core.Float, rest: core.RestClear, over: true, in: true, out: true, look: true},
		{name: "always", style: core.Bar, rest: core.RestAlways, look: true},
		{name: "notch", style: core.Float, rest: core.RestNotch, in: true, out: true, look: true},
		{name: "small", style: core.Rail, rest: core.RestSmall, in: true, out: true, look: true},
		{name: "none", style: core.Float, rest: core.RestNone, in: true, out: true},
		{name: "hidden", style: core.Float, rest: core.RestNotch, hidden: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			coveredBy = func(box4) bool { return c.over }
			s, _ := openReal(t, core.Settings{Style: c.style, Rest: c.rest}, quietDemo())
			eventually(t, "it knows what is over it", func() (ok bool) {
				s.wait(func() { ok = s.covered == c.over })
				return ok
			})
			step := func(what string, want bool, do func()) {
				s.wait(func() {
					s.pace.act = nil
					do()
					if got := s.pace.act != nil; got != want {
						t.Errorf("%s: watched %v", what, got)
					}
				})
			}
			if c.hidden {
				s.wait(func() { s.hide(true) })
			}
			step("in", c.in, func() { s.desk.Called = true; s.update() })
			step("out", c.out, func() { s.desk.Called = false; s.update() })
			step("another style", c.look, func() {
				s.set.Style = map[core.Style]core.Style{core.Float: core.Rail, core.Bar: core.Float, core.Rail: core.Bar}[c.style]
				s.update()
			})
		})
	}
}
