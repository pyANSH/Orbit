// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CaptureWindow draws one window on its own (PROTOCOL 49.9's screenshots): a test window of the test's own, filled
// with one colour, never activated, is captured at its size with that colour, is refused while minimised and after
// it's gone, and WindowProcess names this test's process. Nothing else on the screen is captured.
func TestCaptureWindowOwn(t *testing.T) {
	if os.Getenv("ORBIT_WINDOW_TESTS") == "" {
		t.Skip("opens a window: set ORBIT_WINDOW_TESTS=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var (
		u32        = windows.NewLazySystemDLL("user32.dll")
		g32        = windows.NewLazySystemDLL("gdi32.dll")
		regClass   = u32.NewProc("RegisterClassExW")
		unregClass = u32.NewProc("UnregisterClassW")
		create     = u32.NewProc("CreateWindowExW")
		destroy    = u32.NewProc("DestroyWindow")
		show       = u32.NewProc("ShowWindow")
		defProc    = u32.NewProc("DefWindowProcW")
		peek       = u32.NewProc("PeekMessageW")
		dispatch   = u32.NewProc("DispatchMessageW")
		fg         = u32.NewProc("GetForegroundWindow")
		brush      = g32.NewProc("CreateSolidBrush")
		delObj     = g32.NewProc("DeleteObject")
	)
	type wndClassEx struct {
		size, style            uint32
		proc                   uintptr
		clsExtra, wndExtra     int32
		inst, icon, cursor, bg uintptr
		menu, name             *uint16
		iconSm                 uintptr
	}
	const (
		wsOverlappedWindow = 0x00CF0000
		wsExNoActivate     = 0x08000000
		wsExToolWindow     = 0x00000080
		swShowNoActivate   = 4
		swShowMinNoActive  = 7
	)
	pump := func() {
		var msg [48]byte
		for i := 0; i < 50; i++ {
			for {
				if r, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0, 1); r == 0 {
					break
				}
				dispatch.Call(uintptr(unsafe.Pointer(&msg[0])))
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	before, _, _ := fg.Call()
	bg, _, _ := brush.Call(0x00FF8000) // COLORREF 0x00BBGGRR: R 0, G 128, B 255
	defer delObj.Call(bg)
	name, _ := syscall.UTF16PtrFromString("OrbitMeetShotTest")
	title, _ := syscall.UTF16PtrFromString("Orbithread capture test")
	wc := wndClassEx{proc: syscall.NewCallback(func(h, m, w, l uintptr) uintptr { r, _, _ := defProc.Call(h, m, w, l); return r }),
		bg: bg, name: name}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := regClass.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		t.Fatalf("RegisterClassExW: %v", err)
	}
	defer unregClass.Call(uintptr(unsafe.Pointer(name)), 0)
	h, _, err := create.Call(wsExNoActivate|wsExToolWindow, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow, 40, 40, 420, 320, 0, 0, 0, 0)
	if h == 0 {
		t.Fatalf("CreateWindowExW: %v", err)
	}
	gone := false
	defer func() {
		if !gone {
			destroy.Call(h)
		}
	}()
	show.Call(h, swShowNoActivate)
	// A second window of its own over the first one's middle (red): the capture still has the first one's colour.
	red, _, _ := brush.Call(0x000000FF)
	defer delObj.Call(red)
	coverName, _ := syscall.UTF16PtrFromString("OrbitMeetShotCover")
	cc := wc
	cc.bg, cc.name = red, coverName
	if r, _, err := regClass.Call(uintptr(unsafe.Pointer(&cc))); r == 0 {
		t.Fatalf("RegisterClassExW: %v", err)
	}
	defer unregClass.Call(uintptr(unsafe.Pointer(coverName)), 0)
	cover, _, err := create.Call(wsExNoActivate|wsExToolWindow, uintptr(unsafe.Pointer(coverName)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow, 140, 140, 220, 160, 0, 0, 0, 0)
	if cover == 0 {
		t.Fatalf("CreateWindowExW: %v", err)
	}
	defer destroy.Call(cover)
	show.Call(cover, swShowNoActivate)
	pump()
	if now, _, _ := fg.Call(); now == h || now != before {
		t.Errorf("the foreground window changed (%x to %x)", before, now)
	}

	img, err := CaptureWindow(uint64(h))
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	b := img.Bounds()
	if b.Dx() < 380 || b.Dx() > 440 || b.Dy() < 280 || b.Dy() > 340 {
		t.Fatalf("size %v, want about 420×320", b)
	}
	c := img.RGBAAt(b.Dx()/2, b.Dy()/2)
	if c.R > 10 || c.G < 118 || c.G > 138 || c.B < 245 {
		t.Fatalf("centre %v, want the window's own colour (0, 128, 255)", c)
	}
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("ORBIT_SHOT_OUT"); out != "" { // to look at it: a folder of the tester's own
		os.WriteFile(filepath.Join(out, "capture-test.jpg"), jb.Bytes(), 0o600)
	}
	t.Logf("captured %v, centre %v, JPEG %d bytes", b, c, jb.Len())

	pid, exe := WindowProcess(uint64(h))
	if pid != uint32(os.Getpid()) || !strings.EqualFold(filepath.Base(exe), filepath.Base(os.Args[0])) {
		t.Fatalf("WindowProcess: %d %q, want %d %q", pid, exe, os.Getpid(), os.Args[0])
	}

	show.Call(h, swShowMinNoActive)
	pump()
	if _, err := CaptureWindow(uint64(h)); err != ErrWindowMinimized {
		t.Fatalf("minimised: %v", err)
	}
	destroy.Call(h)
	gone = true
	pump()
	if _, err := CaptureWindow(uint64(h)); err == nil {
		t.Fatal("captured a window that's gone")
	}
}
