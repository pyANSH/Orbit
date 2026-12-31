// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

// These run on a real Windows, on the user's own desktop. They only read, open one window of their own and bring that
// to the front; nothing is switched, sent or removed, and what notifications say is never printed.

var (
	procShowWindow            = user32.NewProc("ShowWindow")
	procGetGuiResources       = user32.NewProc("GetGuiResources")
	procGetProcessHandleCount = kernel32.NewProc("GetProcessHandleCount")
)

func live(t *testing.T) *Sys {
	t.Helper()
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: not within 10 s", what)
		}
	}
}

// openWindow opens an ordinary small window on a thread of its own.
func openWindow(t *testing.T, title string) uintptr {
	t.Helper()
	up, done := make(chan uintptr, 1), make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		inst, _, _ := procGetModuleHandleW.Call(0)
		c := wndClassEx{proc: procDefWindowProcW.Addr(), instance: inst, class: wide("OrbitGlassSysTest")}
		c.size = uint32(unsafe.Sizeof(c))
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&c)))
		const overlapped = 0x00CF0000
		h, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(c.class)), uintptr(unsafe.Pointer(wide(title))), overlapped, 40, 40, 320, 160, 0, 0, inst, 0)
		if h != 0 {
			procShowWindow.Call(h, 4) // SW_SHOWNOACTIVATE
		}
		up <- h
		m := new(message)
		for h != 0 && windows.IsWindow(windows.HWND(h)) {
			if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(m)), 0, 0, 0); int32(r) <= 0 {
				return
			}
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(m)))
		}
	}()
	h := <-up
	if h == 0 {
		t.Fatal("no window")
	}
	t.Cleanup(func() {
		procPostMessageW.Call(h, wmClose, 0, 0)
		procPostMessageW.Call(h, 0, 0, 0)
		<-done
	})
	return h
}

func TestLiveWindow(t *testing.T) {
	before := uintptr(windows.GetForegroundWindow())
	s := live(t)
	s.Start(func() {})
	defer s.Stop()
	eventually(t, "the apps", func() bool { return len(state(s).Apps) > 0 })
	title := fmt.Sprintf("Glass test %d", os.Getpid())
	at := time.Now()
	h := openWindow(t, title)
	defer func() {
		if before != 0 {
			_ = activate(before)
		}
	}()
	find := func() (w core.Window, a core.App) {
		st := state(s)
		for _, x := range st.Windows {
			if x.HWND == h {
				w = x
			}
		}
		for _, x := range st.Apps {
			if x.ID == w.App {
				a = x
			}
		}
		return w, a
	}
	eventually(t, "the new window", func() bool { w, _ := find(); return w.HWND != 0 })
	t.Logf("listed %v after it opened", time.Since(at).Round(time.Millisecond))
	if w, a := find(); w.Title != title || a.Name == "" || a.Icon == nil || !a.Running {
		t.Errorf("window %q of app %q, icon %v", w.Title, a.Name, a.Icon != nil)
	}
	if platform.ScreenLocked() {
		// No window gets to the front now. What is left: away and back, and an error in good time instead.
		if err := minimize(h); err != nil || !iconic(h) {
			t.Errorf("minimize: %v", err)
		}
		at := time.Now()
		if err := activate(h); err == nil || iconic(h) || time.Since(at) > 3*time.Second {
			t.Errorf("behind the lock screen: %v after %v, minimized %v", err, time.Since(at), iconic(h))
		}
		t.Log("NOT CHECKED: the screen is locked, no window can be brought to the front")
		return
	}
	id := fmt.Sprint(h)
	if err := act(t, s, "window", id, "", 0); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if fg := uintptr(windows.GetForegroundWindow()); fg != h {
		t.Fatalf("%x is in front, not %x", fg, h)
	}
	eventually(t, "active", func() bool { _, a := find(); return a.Active && state(s).Active == h })
	_, a := find()
	if err := act(t, s, "app", a.ID, "", 0); err != nil {
		t.Fatalf("a click on the active app: %v", err)
	}
	eventually(t, "minimized", func() bool { w, a := find(); return w.Minimized && !a.Active })
	if err := act(t, s, "app", a.ID, "", 0); err != nil {
		t.Fatalf("a click on the minimized app: %v", err)
	}
	if iconic(h) || uintptr(windows.GetForegroundWindow()) != h {
		t.Error("it didn't come back to the front")
	}
	if err := act(t, s, "closeWindow", id, "", 0); err != nil {
		t.Fatalf("close: %v", err)
	}
	eventually(t, "closed", func() bool { w, _ := find(); return w.HWND == 0 })
	if err := act(t, s, "window", id, "", 0); err == nil {
		t.Error("a closed window can't be activated")
	}
}

func TestLiveState(t *testing.T) {
	s := live(t)
	at := time.Now()
	s.Start(func() {})
	defer s.Stop()
	eventually(t, "the Start menu", func() bool { return len(s.Search("set")) > 0 })
	t.Logf("everything read in %v", time.Since(at).Round(time.Millisecond))
	time.Sleep(2 * time.Second)
	st := state(s)
	pinned, iconless := 0, 0
	for _, a := range st.Apps {
		if a.Pinned {
			pinned++
		}
		if a.Icon == nil {
			iconless++
		} else if len(a.Icon.Pix) != a.Icon.W*a.Icon.H*4 || a.Icon.W != iconSize && a.Icon.W != iconSize/2 {
			t.Errorf("%s: icon %dx%d with %d bytes", a.Name, a.Icon.W, a.Icon.H, len(a.Icon.Pix))
		}
		t.Logf("app %s: name %q pinned %v windows %d", a.ID, a.Name, a.Pinned, a.Windows)
	}
	if iconless > 0 {
		t.Errorf("%d apps without an icon", iconless)
	}
	if len(st.Switches) != 13 || !st.Volume.OK && !st.Bright.OK && st.Net.Kind == "" {
		t.Errorf("%+v", st.Switches)
	}
	for _, w := range st.Switches {
		t.Logf("switch %s: on %v missing %v opens %v", w.ID, w.On, w.Missing, w.Opens)
	}
	t.Logf("%d windows, %d pins, %d recent files, volume %+v, brightness %+v, net %q %d bars, battery %v, quiet %v",
		len(st.Windows), pinned, len(st.Recent), st.Volume, st.Bright, st.Net.Kind, st.Net.Bars, st.Battery != nil, st.Quiet)
	s.mu.Lock()
	n := len(s.entry)
	s.mu.Unlock()
	at = time.Now()
	for range 100 {
		s.Search("setng")
	}
	if each := time.Since(at) / 100; each > 10*time.Millisecond {
		t.Errorf("a search takes %v", each)
	} else {
		t.Logf("%d apps in the Start menu, a search takes %v", n, each)
	}
}

func TestLiveNotices(t *testing.T) {
	s := live(t)
	if st := s.NoticeStatus(); st != "allowed" && st != "denied" && st != "unknown" {
		t.Errorf("status %q", st)
	}
	free, _ := holdMTA()
	defer free()
	at := time.Now()
	list, status, err := listNotices(nil)
	if err != nil {
		t.Error(err)
	}
	apps := map[string]bool{}
	bare := 0
	for _, n := range list {
		apps[n.app] = true
		if n.app == "" && n.appName == "" {
			bare++
		}
		if n.at.Year() < 2020 || n.at.After(time.Now().Add(time.Hour)) {
			t.Errorf("a notification of %v", n.at)
		}
	}
	t.Logf("%s, %d notifications of %d apps (%d without an app), read in %v", status, len(list), len(apps), bare, time.Since(at).Round(time.Millisecond))
}

type usage struct{ goroutines, handles, user, gdi int }

func used() usage {
	runtime.GC()
	time.Sleep(200 * time.Millisecond)
	me := uintptr(windows.CurrentProcess())
	var n uint32
	procGetProcessHandleCount.Call(me, uintptr(unsafe.Pointer(&n)))
	gdi, _, _ := procGetGuiResources.Call(me, 0)
	user, _, _ := procGetGuiResources.Call(me, 1)
	return usage{runtime.NumGoroutine(), int(n), int(user), int(gdi)}
}

// TestLiveStartStop starts and stops in blocks of 20. Windows' and Go's own threads and caches grow for a while and
// then stop growing; what the shell left behind each time would add 20 or more in every block.
func TestLiveStartStop(t *testing.T) {
	s := live(t)
	var slowest time.Duration
	const rounds, blocks = 20, 6
	before := used()
	for block := 1; ; block++ {
		for i := range rounds {
			s.Start(func() {})
			time.Sleep(time.Duration(i%4) * 200 * time.Millisecond) // some end while it is still reading
			at := time.Now()
			s.Stop()
			slowest = max(slowest, time.Since(at))
		}
		after := used()
		t.Logf("block %d: before %+v, after %+v", block, before, after)
		if after.goroutines > before.goroutines {
			t.Fatalf("%d goroutines, was %d", after.goroutines, before.goroutines)
		}
		if after.handles-before.handles < rounds/2 && after.user-before.user < 3 && after.gdi-before.gdi < 3 {
			break
		}
		if block == blocks {
			t.Fatal("it grows with every block")
		}
		before = after
	}
	if slowest > 3*time.Second {
		t.Errorf("Stop took %v", slowest)
	}
	watchers.RLock()
	defer watchers.RUnlock()
	if len(watchers.m) != 0 {
		t.Error("a watcher is left")
	}
}

func cpuTime() time.Duration {
	var a, b, k, u windows.Filetime
	windows.GetProcessTimes(windows.CurrentProcess(), &a, &b, &k, &u)
	ticks := func(f windows.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return time.Duration((ticks(k) + ticks(u)) * 100)
}

// Listing the notifications makes Windows write them down again. Taken as news that kept the shell listing without end, seconds of
// work each time, on a PC with many of them.
func TestLiveListingEnds(t *testing.T) {
	s := live(t)
	if s.NoticeStatus() != "allowed" {
		t.Skip("Windows doesn't let us read them")
	}
	s.Start(func() {})
	defer s.Stop()
	time.Sleep(12 * time.Second)
	most := 2 // one may come from another program meanwhile
	s.pc.(*windowsPC).lists.Store(0)
	time.Sleep(15 * time.Second)
	if n := int(s.pc.(*windowsPC).lists.Load()); n > most {
		t.Errorf("listed %d times in 15 s with nothing to do", n)
	}
}

func TestLiveIdle(t *testing.T) {
	s := live(t)
	told := 0
	s.Start(func() { told++ })
	defer s.Stop()
	time.Sleep(6 * time.Second)
	const span = 15 * time.Second
	least := 100.0
	for range 3 { // the desktop goes on meanwhile: titles change, windows open. At rest is the quietest of three
		at := cpuTime()
		time.Sleep(span)
		used := cpuTime() - at
		share := float64(used) / float64(span) * 100
		t.Logf("%v of CPU in %v: %.2f %% of one core", used, span, share)
		if least = min(least, share); least <= core.MaxIdleCPU {
			return
		}
	}
	t.Errorf("%.2f %% of a core while nothing is asked of it, the budget is %.2f %%", least, core.MaxIdleCPU)
}

// TestLiveBackground: windows of Windows' shell and of this one never show up in the list. Another program's window may have
// a class that starts with Shell_ too: a question of Windows (PickerHost's Shell_SystemDialogProxy) asks for a taskbar button.
func TestLiveBackground(t *testing.T) {
	free, _ := holdMTA()
	defer free()
	ids := newResolver()
	defer ids.free()
	if ids.obj == nil {
		t.Log("no application resolver here: exes name the apps")
	}
	var l winList
	at := time.Now()
	first, _ := l.list(ids)
	one := time.Since(at)
	at = time.Now()
	const n = 50
	for range n {
		l.list(ids)
	}
	t.Logf("%d windows: %v the first time, then %v", len(first), one.Round(time.Microsecond), (time.Since(at) / n).Round(time.Microsecond))
	for _, w := range first {
		f := faceOf(w.h)
		if f.class == watchClass || shellClasses[f.class] || strings.HasPrefix(f.class, "Shell_") && !f.app {
			t.Errorf("%s is listed", f.class)
		}
		if w.id == "" {
			t.Errorf("a window without an app")
		}
	}
}

// TestLiveBright only reads. A desktop's monitor may not answer.
func TestLiveBright(t *testing.T) {
	at := time.Now()
	v, ok := platform.ScreenBright(true)
	d := time.Since(at)
	w, seen := platform.ScreenBright(false)
	if ok && (!seen || w != v || v < 0 || v > 1) {
		t.Errorf("asked %v, remembered %v %v", v, w, seen)
	}
	t.Logf("brightness %v %.2f in %v", ok, v, d.Round(time.Millisecond))
}

// TestAskLeavesReading: while Windows' question is open the notifications are read, and halt ends the wait. The question
// is a made-up one that nobody answers: none comes up on the screen.
func TestAskLeavesReading(t *testing.T) {
	free, _ := holdMTA()
	defer free()
	var answered atomic.Bool
	no := windows.NewCallback(func(this uintptr) uintptr { return 0 })
	status := windows.NewCallback(func(this uintptr, out *int32) uintptr {
		if *out = 0; answered.Load() { // Started, Completed
			*out = asyncDone
		}
		return 0
	})
	op := newListener(iidIAsyncInfo, no, no, no, no, status)
	defer func(f func() (unsafe.Pointer, error)) { requestAccess = f }(requestAccess)
	requestAccess = func() (unsafe.Pointer, error) { return unsafe.Pointer(op), nil }
	defer answered.Store(true) // the wait that stays behind ends too

	halt, got := make(chan struct{}), make(chan error, 1)
	go func() { _, err := askListener(halt); got <- err }()
	read := make(chan struct{})
	go func() {
		time.Sleep(50 * time.Millisecond)
		listenerStatus()
		close(read)
	}()
	select {
	case <-read:
	case <-time.After(10 * time.Second):
		t.Error("a reading waits for the user's answer")
	}
	select {
	case err := <-got:
		t.Errorf("it didn't wait for the answer: %v", err)
	default:
	}
	close(halt)
	select {
	case err := <-got:
		if err != ErrStopped {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("it waits on after the stop")
	}
}
