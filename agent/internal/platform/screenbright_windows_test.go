// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"image"
	"image/png"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

// The monitor under the pointer goes two steps down and back up (ORBIT_BRIGHT_BY_HAND=1, in the signed-in session:
// a service's session has no monitors).
func TestScreenBrightByHand(t *testing.T) {
	if os.Getenv("ORBIT_BRIGHT_BY_HAND") == "" {
		t.Skip("changes this PC's monitor: ORBIT_BRIGHT_BY_HAND=1 runs it")
	}
	down, err := ScreenBrightStep(-2)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	up, err := ScreenBrightStep(2)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%q by %q: down to %.2f, back to %.2f", down.Screen, down.How, down.Level, up.Level)
	if down.Level >= up.Level {
		t.Error("the monitor didn't get darker and brighter again")
	}
}

// The brightness bar shows on the monitor under the pointer for a few seconds, then goes away by itself
// (ORBIT_BRIGHT_BY_HAND=1, in the signed-in session).
func TestBrightBarByHand(t *testing.T) {
	if os.Getenv("ORBIT_BRIGHT_BY_HAND") == "" {
		t.Skip("draws on this PC's monitor: ORBIT_BRIGHT_BY_HAND=1 runs it")
	}
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	mon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(pt.X))|uintptr(uint32(pt.Y))<<32, 2) // MONITOR_DEFAULTTONEAREST
	if mon == 0 {
		t.Fatal("no monitor")
	}
	visible := func() bool {
		brightBar.Lock()
		hwnd := brightBar.hwnd
		brightBar.Unlock()
		v, _, _ := user32.NewProc("IsWindowVisible").Call(hwnd)
		return hwnd != 0 && v != 0
	}
	for _, lv := range []float64{0.15, 1, 0.69, 0.69, 0.69, 0.69, 0.69, 0.69} {
		ShowBright(BrightResult{Level: lv, at: mon})
		time.Sleep(500 * time.Millisecond)
	}
	if !visible() {
		t.Fatal("the bar isn't showing")
	}
	var r rect
	procGetWindowRect.Call(brightBar.hwnd, uintptr(unsafe.Pointer(&r)))
	work, dpi := monitorWorkDPI(mon)
	t.Logf("the bar is at %+v, on a monitor with work area %+v at %d DPI", r, work, dpi)
	time.Sleep(brightBarShown + 500*time.Millisecond)
	if visible() {
		t.Fatal("the bar stayed")
	}
}

// The bar as it is drawn, written to ORBIT_BAR_PNG at three levels and two scales over a grey ground: a picture to
// look at. It needs no screen.
func TestBrightBarPicture(t *testing.T) {
	out := os.Getenv("ORBIT_BAR_PNG")
	if out == "" {
		t.Skip("ORBIT_BAR_PNG names the file to write")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	img := image.NewRGBA(image.Rect(0, 0, 640, 760))
	for i := range img.Pix {
		img.Pix[i] = 0x80
		if i%4 == 3 {
			img.Pix[i] = 0xFF
		}
	}
	y := 20
	for _, shot := range []struct {
		dpi        uint32
		level      float64
		vol, muted bool
	}{{96, 0.15, false, false}, {96, 0.69, false, false}, {96, 1, false, false}, {144, 0.3, false, false}, {192, 0.05, false, false},
		{96, 0.3, true, false}, {96, 0.8, true, false}, {144, 0.5, true, true}} {
		if !brightBarPaint(shot.dpi, shot.level, shot.vol, shot.muted) {
			t.Fatal("the bar couldn't be drawn")
		}
		c := &brightBar.canvas
		px := unsafe.Slice((*uint32)(c.bits), int(c.bw)*int(c.bh))
		for r := range int(c.bh) {
			for q := range int(c.bw) {
				p := px[r*int(c.bw)+q] // premultiplied 0xAARRGGBB
				a := p >> 24
				o := img.PixOffset(20+q, y+r)
				for k, sh := range []uint{16, 8, 0} {
					img.Pix[o+k] = uint8(p>>sh&0xFF + uint32(img.Pix[o+k])*(255-a)/255)
				}
			}
		}
		y += int(c.bh) + 16
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
