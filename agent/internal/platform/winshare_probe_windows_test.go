// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TestWinShareProbe prints what window sharing sees on this machine. Read-only unless ORBIT_PROBE_FOCUS=1, which
// creates its own test window and moves, fits, minimises and focuses only that one. Run on real hardware with
//
//	ORBIT_PROBE=1 [ORBIT_PROBE_DIR=C:\some\dir] [ORBIT_PROBE_FOCUS=1] win.test.exe -test.run WinShareProbe -test.v
func TestWinShareProbe(t *testing.T) {
	if os.Getenv("ORBIT_PROBE") != "1" {
		t.Skip("set ORBIT_PROBE=1 to probe this machine")
	}
	user32.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4): no manifest here
	dir := os.Getenv("ORBIT_PROBE_DIR")

	start := time.Now()
	list, err := ListWindows()
	t.Logf("ListWindows: %d windows, err %v (%v)", len(list), err, time.Since(start).Round(time.Millisecond))
	for i, w := range list {
		t.Logf("  %2d %x %q app=%q rect=%v min=%v icon=%dB front=%v", i, w.ID, w.Title, w.App, w.Rect, w.Minimized,
			len(w.Icon), IsFrontWindow(w.ID))
		if !w.Minimized { // how good the minimised-window estimate of the invisible borders is
			var wr rect
			procGetWindowRect.Call(uintptr(w.ID), uintptr(unsafe.Pointer(&wr)))
			l, tp, r, b := invisibleBorders(uintptr(w.ID))
			if fr, _ := extendedFrame(uintptr(w.ID)); fr.Left-wr.Left != l || fr.Top-wr.Top != tp || wr.Right-fr.Right != r || wr.Bottom-fr.Bottom != b {
				t.Logf("     borders: real %d,%d,%d,%d estimate %d,%d,%d,%d", fr.Left-wr.Left, fr.Top-wr.Top,
					wr.Right-fr.Right, wr.Bottom-fr.Bottom, l, tp, r, b)
			}
			if nf, ok := normalFrame(uintptr(w.ID)); ok && nf != w.Rect {
				t.Logf("     normal-position estimate %v", nf)
			}
		}
		if dir != "" && w.Icon != nil {
			os.WriteFile(filepath.Join(dir, fmt.Sprintf("icon-%02d.png", i)), w.Icon, 0o644)
		}
	}
	start = time.Now()
	ListWindows()
	t.Logf("ListWindows again (cached names, icons): %v", time.Since(start).Round(time.Millisecond))

	mons, _ := Monitors()
	for _, m := range mons {
		t.Logf("monitor %d %dx%d at %d,%d: work area %v", m.Index, m.Width, m.Height, m.X, m.Y, WorkArea(m))
	}
	if len(list) > 0 {
		id := list[0].ID
		r, mini, ok := WindowState(id)
		t.Logf("first window: state %v min=%v ok=%v title %q front=%v", r, mini, ok, WindowTitle(id), IsFrontWindow(id))
	}
	_, _, ok := WindowState(0xDEAD0)
	t.Logf("bogus window: ok=%v", ok)

	t.Logf("cursor for 2 s (move the mouse over text, links, resize edges):")
	var prev uintptr
	seen := map[uintptr]bool{}
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(16 * time.Millisecond) {
		c := CursorNow(prev)
		if c.ID != prev {
			t.Logf("  %d,%d visible=%v id=%x shape=%s image=%dB hot=%d,%d", c.X, c.Y, c.Visible, c.ID, c.Shape, len(c.Image), c.HotX, c.HotY)
			if dir != "" && c.Image != nil && !seen[c.ID] {
				os.WriteFile(filepath.Join(dir, fmt.Sprintf("cursor-%x.png", c.ID)), c.Image, 0o644)
			}
			seen[c.ID] = true
			prev = c.ID
		}
	}
	c := CursorNow(0)
	allocs := testing.AllocsPerRun(100, func() { CursorNow(c.ID) })
	start = time.Now()
	for range 10000 {
		CursorNow(c.ID)
	}
	t.Logf("CursorNow(same): %.1f allocs, 10000 calls in %v", allocs, time.Since(start))
	// Render a few system cursors as custom ones would be, to check the PNG path.
	for _, id := range []uintptr{32512, 32513, 32649} {
		h, _, _ := procLoadCursorW.Call(0, id)
		ii := iconInfo{}
		procGetIconInfo.Call(h, uintptr(unsafe.Pointer(&ii)))
		bm := bitmapObj{}
		if ii.ColorBitmap != 0 {
			procGetObjectW.Call(ii.ColorBitmap, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
			procDeleteObject.Call(ii.ColorBitmap)
		}
		if ii.MaskBmp != 0 {
			procDeleteObject.Call(ii.MaskBmp)
		}
		img := renderIcon(h, int(max(bm.Width, 32)), int(max(bm.Height, 32)))
		t.Logf("  system cursor %d: colour %dx%d, png %dB", id, bm.Width, bm.Height, len(img))
		if dir != "" && img != nil {
			os.WriteFile(filepath.Join(dir, fmt.Sprintf("syscursor-%d.png", id)), img, 0o644)
		}
	}

	if os.Getenv("ORBIT_PROBE_FOCUS") == "1" {
		probeOwnWindow(t)
	}
}

// probeOwnWindow exercises FitWindow, FocusWindow and IsFrontWindow on a window of its own.
func probeOwnWindow(t *testing.T) {
	type made struct {
		hwnd uintptr
		tid  uint32
	}
	ch := make(chan made)
	go func() {
		runtime.LockOSThread()
		cls := wstr("OrbitProbeWindow")
		wc := wndClassEx{WndProc: procDefWindowProcW.Addr(), Instance: moduleHandle(), ClassName: cls}
		wc.Size = uint32(unsafe.Sizeof(wc))
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		h, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(wstr("Orbithread probe window"))),
			wsOverlappedWindow|wsVisible, 200, 150, 900, 700, 0, 0, uintptr(moduleHandle()), 0)
		ch <- made{h, windows.GetCurrentThreadId()}
		messageLoop()
	}()
	m := <-ch
	if m.hwnd == 0 {
		t.Fatal("CreateWindowEx failed")
	}
	id := uint64(m.hwnd)
	defer func() {
		procPostMessageW.Call(m.hwnd, wmClose, 0, 0)
		time.Sleep(100 * time.Millisecond)
		procPostThreadMessageW.Call(uintptr(m.tid), 0x0012, 0, 0) // WM_QUIT
	}()
	time.Sleep(300 * time.Millisecond)
	state := func(what string) image.Rectangle {
		r, mini, ok := WindowState(id)
		t.Logf("  %-28s frame %v (%dx%d) min=%v ok=%v front=%v", what, r, r.Dx(), r.Dy(), mini, ok, IsFrontWindow(id))
		return r
	}
	list, _ := ListWindows()
	for _, w := range list {
		if w.ID == id {
			t.Errorf("our own window is listed")
		}
	}
	state("created")
	t.Logf("  FocusWindow: %v", FocusWindow(id))
	state("focused")

	restore, err := FitWindow(id, 640, 400)
	if r := state("fit 640x400"); err != nil || r.Dx() != 640 || r.Dy() != 400 {
		t.Errorf("FitWindow: %v", err)
	}
	restore()
	state("restored")

	restore, err = FitWindow(id, 20000, 20000)
	t.Logf("  FitWindow huge: %v", err)
	state("fit huge (work area)")
	restore()
	state("restored")

	procShowWindow.Call(m.hwnd, swShowMaximized)
	time.Sleep(200 * time.Millisecond)
	state("maximised")
	restore, err = FitWindow(id, 800, 500)
	if r := state("fit 800x500 from maximised"); err != nil || r.Dx() != 800 || r.Dy() != 500 {
		t.Errorf("FitWindow from maximised: %v", err)
	}
	restore()
	time.Sleep(200 * time.Millisecond)
	if z, _, _ := procIsZoomed.Call(m.hwnd); z == 0 {
		t.Errorf("restore didn't maximise again")
	}
	state("restored (maximised)")
	procShowWindow.Call(m.hwnd, swRestore)

	procShowWindow.Call(m.hwnd, 6) // SW_MINIMIZE
	time.Sleep(200 * time.Millisecond)
	state("minimised")
	restore, err = FitWindow(id, 700, 450)
	state("fit 700x450 while minimised")
	t.Logf("  FocusWindow: %v", FocusWindow(id))
	if r := state("focused (restored)"); err != nil || r.Dx() != 700 || r.Dy() != 450 {
		t.Errorf("FitWindow while minimised: %v (%dx%d)", err, r.Dx(), r.Dy())
	}
	restore()
	state("restored")
}
