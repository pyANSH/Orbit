// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var sent, posted int

// TestHook runs the hook's whole path but what it sends: the two calls that reach the PC are replaced.
func TestHook(t *testing.T) {
	k, err := StartKeys(0, 0x8001, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StartKeys(0, 0x8001, true); err == nil {
		t.Error("two takeovers at once")
	}
	hook.send = windows.NewCallback(func(n, keys, size uintptr) uintptr {
		sent++
		if n != 2 || size != 40 || (*(**keyInput)(unsafe.Pointer(&keys))).vk != vkNothing {
			t.Error("injects something else")
		}
		return n
	})
	last, arg := KeyNone, uintptr(0)
	hook.post = windows.NewCallback(func(_, msg, key, a uintptr) uintptr {
		posted++
		last, arg = KeyMsg(key), a
		return 1
	})
	var down uintptr // the key that is really held
	hook.async = windows.NewCallback(func(vk uintptr) uintptr {
		if vk == down {
			return 0x8000
		}
		return 0
	})
	now := uint32(1000)
	key := func(vk, flags uint32) bool {
		now += 10
		return takeKey(&kbdHook{vk: vk, flags: flags, time: now})
	}
	press := key(vkLWin, 0)
	down = vkLWin
	if press || key(vkLWin, llkhfUp) || sent != 1 || posted != 2 || last != KeyToggle {
		t.Errorf("a lone Win: %d sent, %d posted", sent, posted)
	}
	down = 0
	key(vkLWin, 0)
	down = vkLWin
	n := posted // the key it sends comes back to it
	if takeKey(&kbdHook{vk: vkNothing, flags: llkhfInjected, extra: hook.press[0].extra, time: now}); posted != n {
		t.Error("its own key ends the lone Win")
	}
	if !key('0', 0) || sent != 2 || last != KeyApp || arg != 10 {
		t.Errorf("Win+0: %d sent, message %d with %d", sent, last, arg)
	}
	down = 0
	key(vkLWin, llkhfUp)
	n = posted
	k.Pause(true)
	if !key('0', llkhfUp) {
		t.Error("half a key is left to the app that came")
	}
	if key(vkLWin, 0) || key(vkLWin, llkhfUp) || posted != n {
		t.Error("took a key while paused")
	}
	k.Pause(false)

	var ts Timings
	for i := range 20000 {
		from := time.Now()
		key(uint32('A'+i%26), uint32(i%2)*llkhfUp)
		ts.Add(time.Since(from))
	}
	if _, p := ts.Percentile(99); p >= MaxKeyDecision {
		t.Errorf("p99 %v", p)
	}
	down = 0
	k.Stop()
	k.Stop()
	if k, err = StartKeys(0, 0x8001, false); err != nil {
		t.Fatalf("after a stop: %v", err)
	}
	k.Stop()
	var none *Keys
	none.Stop()
	none.Pause(true)
}

// fakeKeys starts the takeover with nothing of it reaching the PC, and gives a way to call the hook as Windows does. The real hook is there
// too, but the PC's own keys only pass it.
func fakeKeys(t *testing.T) (k *Keys, held map[uintptr]bool, key func(vk, flags uint32) (swallowed bool), msgs chan [2]uintptr) {
	k, err := StartKeys(0, 0x8001, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(k.Stop)
	held, msgs = map[uintptr]bool{}, make(chan [2]uintptr, 100)
	hook.send = windows.NewCallback(func(n, _, _ uintptr) uintptr { return n })
	hook.post = windows.NewCallback(func(_, _, m, arg uintptr) uintptr { msgs <- [2]uintptr{m, arg}; return 1 })
	hook.next = windows.NewCallback(func(_, _, _, _ uintptr) uintptr { return 0 })
	hook.async = windows.NewCallback(func(vk uintptr) uintptr {
		if held[vk] {
			return 0x8000
		}
		return 0
	})
	now := uint32(1000)
	return k, held, func(vk, flags uint32) bool {
		now += 10
		e := &kbdHook{vk: vk, flags: flags, time: now}
		r := keyHook(0, 0, uintptr(unsafe.Pointer(e)))
		runtime.KeepAlive(e)
		held[uintptr(vk)] = flags&llkhfUp == 0
		return r != 0
	}, msgs
}

func soon(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("not within 2 s: %s", what)
}

// Windows drops a hook without a word. It is installed again when keys are pressed that it hears nothing of, and when it is asked for.
func TestHookComesBack(t *testing.T) {
	k, _, key, msgs := fakeKeys(t)
	var input atomic.Uint32
	hook.input = windows.NewCallback(func(p *struct{ size, time uint32 }) uintptr { p.time = input.Add(100); return 1 })
	look := func() { procPostThreadMessageW.Call(uintptr(k.tid), wmTimer, 0, 0) }
	first := hook.handle.Load()
	drop := func() (old uintptr) {
		old = hook.handle.Load()
		if r, _, e := procUnhookWindowsHookEx.Call(old); r == 0 {
			t.Fatal(e)
		}
		return old
	}
	for range 3 {
		look()
	}
	soon(t, "three looks", func() bool { return input.Load() == 300 })
	if hook.handle.Load() != first {
		t.Error("a hook that was never called is installed again")
	}
	key('E', 0)
	key('E', llkhfUp)
	old := drop()
	look()
	look()
	soon(t, "keys are pressed and it hears none", func() bool { h := hook.handle.Load(); return h != 0 && h != old })

	key(vkLWin, 0)
	if !key(vkA, 0) {
		t.Fatal("Win+A isn't taken")
	}
	old = drop()
	k.Again()
	soon(t, "asked for", func() bool { h := hook.handle.Load(); return h != 0 && h != old })
	soon(t, "the key is Windows' now", func() bool { return !hook.decide.Half() })
	if key(vkA, llkhfUp) {
		t.Error("Windows may have seen A go down, and never sees it go up")
	}
	key(vkLWin, llkhfUp)

	// Windows refused once: the shell hears of the hook when it is there again.
	for len(msgs) > 0 {
		<-msgs
	}
	drop()
	hook.handle.Store(0)
	look()
	select {
	case m := <-msgs:
		if m != [2]uintptr{uintptr(KeyHook), 1} {
			t.Errorf("told %v", m)
		}
	case <-time.After(2 * time.Second):
		t.Error("nobody tries again")
	}
	k.Stop()
	k.Again() // too late: nothing
	if hook.handle.Load() != 0 {
		t.Error("a hook is left")
	}
}

// An answer that comes too late is none: Windows has seen the key go down, so it sees it go up.
func TestLateAnswer(t *testing.T) {
	_, _, key, _ := fakeKeys(t)
	if hook.limit <= 0 || hook.limit > time.Second {
		t.Errorf("Windows waits %v", hook.limit)
	}
	key(vkLWin, 0)
	key(vkA, 0)
	if !key(vkA, llkhfUp) {
		t.Error("in time, and the release isn't taken")
	}
	limit := hook.limit
	hook.limit = 0
	key(vkA, 0)
	hook.limit = limit
	if key(vkA, llkhfUp) {
		t.Error("the release is swallowed, and A stays down in Windows")
	}
}

// The takeover ends while a swallowed key is down: its repeats would be Win+A in Windows. It waits for the release, but not for ever.
func TestStopWaits(t *testing.T) {
	for _, let := range []bool{true, false} {
		k, _, key, _ := fakeKeys(t)
		key(vkLWin, 0)
		key(vkA, 0)
		from, gone := time.Now(), make(chan time.Duration, 1)
		go func() { k.Stop(); gone <- time.Since(from) }()
		soon(t, "it ends", hook.ending.Load)
		time.Sleep(100 * time.Millisecond)
		if len(gone) > 0 || hook.handle.Load() == 0 {
			t.Fatal("the hook goes while A is down")
		}
		if !key(vkA, 0) {
			t.Error("a repeat reaches Windows")
		}
		if key('1', 0) || key('1', llkhfUp) {
			t.Error("a new key is taken")
		}
		if let && !key(vkA, llkhfUp) {
			t.Error("the release reaches Windows")
		}
		select {
		case d := <-gone:
			if let == (d >= endWithin) {
				t.Errorf("let go %v: it took %v", let, d)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("it never ends")
		}
		if hook.handle.Load() != 0 {
			t.Error("a hook is left")
		}
	}
}

// Which programs count as the taskbar's: read from the Explorer that runs here. It touches nothing.
func TestShellProcess(t *testing.T) {
	if shellProcess(windows.GetCurrentProcessId()) || shellProcess(0) {
		t.Error("this test is part of the taskbar")
	}
	realExplorer{}.at(5, 5)
	b := realExplorer{}.bars()
	if len(b) == 0 {
		t.Log("no taskbar here")
		return
	}
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(b[0]), &pid)
	if !shellProcess(pid) || !taskbarClass(classOf(b[0])) {
		t.Error("the taskbar isn't its own")
	}
	t.Logf("%d taskbars", len(b))
}

// TestRealTaskbar hides this PC's taskbar for a moment and puts it back: only with ORBIT_GLASS_LIVE=1.
func TestRealTaskbar(t *testing.T) {
	if os.Getenv("ORBIT_GLASS_LIVE") != "1" {
		t.Skip("ORBIT_GLASS_LIVE isn't 1")
	}
	dir := t.TempDir()
	ex := realExplorer{}
	pid := func() (p uint32) {
		if b := ex.bars(); len(b) > 0 {
			windows.GetWindowThreadProcessId(windows.HWND(b[0]), &p)
		}
		return p
	}
	seen := func() (n int) {
		for _, h := range ex.bars() {
			if ex.visible(h) {
				n++
			}
		}
		return n
	}
	was, ok := ex.state()
	before, explorer := seen(), pid()
	if !ok || before == 0 {
		t.Skip("no taskbar here")
	}
	defer func() { // whatever happened
		if err := RecoverTaskbar(dir); err != nil {
			t.Error(err)
		}
	}()
	back := func(what string) {
		t.Helper()
		if st, _ := ex.state(); st != was || seen() != before || pid() != explorer || hasMarker(dir) {
			t.Errorf("%s: state %d (was %d), %d visible (were %d), Explorer %d (was %d), marker %v", what, st, was, seen(), before, pid(), explorer, hasMarker(dir))
		}
	}
	for _, how := range []string{"restored", "after a crash"} {
		tb, err := StartTaskbar(Settings{Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(400 * time.Millisecond)
		if st, _ := ex.state(); seen() != 0 || st&absAutoHide == 0 {
			t.Errorf("not hidden: %d visible, state %d", seen(), st)
		}
		for _, h := range ex.bars() { // as Explorer does it now and then
			ex.show(h, true)
		}
		time.Sleep(400 * time.Millisecond)
		if n := seen(); n != 0 {
			t.Errorf("%d stay when Explorer shows them", n)
		}
		if how == "restored" {
			tb.Restore()
		} else { // nobody restores: the next start has only the marker
			tb.mu.Lock()
			tb.done = true
			tb.mu.Unlock()
			tb.stop()
			if err := RecoverTaskbar(dir); err != nil {
				t.Error(err)
			}
		}
		back(how)
	}
	t.Logf("state %d, %d taskbars, Explorer %d", was, before, explorer)
}
