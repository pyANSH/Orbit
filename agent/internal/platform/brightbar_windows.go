// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The brightness bar (see brightbar.go) on Windows: a topmost layered window drawn with the pill engine
// (pill_windows.go), which never takes the focus and lets every click through. It is made at the first change and
// kept, hidden, for the next.

const (
	brightBarClass  = "OrbitBrightBar"
	wmBrightBar     = 0x8000 + 50 // WM_APP+50: the level or the screen changed
	idBrightBarHide = 1
)

var brightBar struct {
	sync.Mutex
	started bool
	hwnd    uintptr
	mon     uintptr
	level   float64
	// the window's thread only
	canvas  pillCanvas
	font    uintptr
	fontDPI uint32
}

// ShowBright shows the bar on the screen res came from, at its level.
func ShowBright(res BrightResult) {
	if res.at == 0 {
		return
	}
	brightBar.Lock()
	brightBar.mon, brightBar.level = res.at, min(max(res.Level, 0), 1)
	start, hwnd := !brightBar.started, brightBar.hwnd
	brightBar.started = true
	brightBar.Unlock()
	switch {
	case start:
		go brightBarThread()
	case hwnd != 0:
		procPostMessageW.Call(hwnd, wmBrightBar, 0, 0)
	} // else: the thread is making the window, and draws what is current then
}

var registerBrightBarClass = sync.OnceValue(func() error {
	wc := wndClassEx{WndProc: windows.NewCallback(brightBarProc), Instance: moduleHandle(), ClassName: wstr(brightBarClass)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return fmt.Errorf("RegisterClassEx: %w", e)
	}
	return nil
})

func brightBarThread() {
	runtime.LockOSThread() // never unlocked: the window lives on this thread
	var hwnd uintptr
	if registerBrightBarClass() == nil {
		hwnd, _, _ = procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered|wsExTransparent,
			uintptr(unsafe.Pointer(wstr(brightBarClass))), uintptr(unsafe.Pointer(wstr("Orbit brightness"))), wsPopup,
			0, 0, 1, 1, 0, 0, uintptr(moduleHandle()), 0)
	}
	brightBar.Lock()
	brightBar.hwnd = hwnd
	if hwnd == 0 {
		brightBar.started = false // the next change tries again
	}
	brightBar.Unlock()
	if hwnd == 0 {
		return
	}
	brightBarDraw(hwnd)
	messageLoop()
	brightBar.canvas.free()
	if brightBar.font != 0 {
		procDeleteObject.Call(brightBar.font)
		brightBar.font = 0
	}
}

// brightBarDraw draws the bar at the current level and puts it at the bottom centre of the current screen.
func brightBarDraw(hwnd uintptr) {
	brightBar.Lock()
	mon, level := brightBar.mon, brightBar.level
	brightBar.Unlock()
	work, dpi := monitorWorkDPI(mon)
	if !brightBarPaint(dpi, level) {
		return
	}
	c := &brightBar.canvas
	x, y := work.Left+(work.Right-work.Left-c.bw)/2, work.Bottom-c.bh-scaleDPI(brightBarUp, dpi)
	c.push(hwnd, x, y, 0.97)
	procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(c.bw), uintptr(c.bh), swpNoActivate|swpShowWindow)
	procSetTimer.Call(hwnd, idBrightBarHide, uintptr(brightBarShown.Milliseconds()), 0)
}

// brightBarPaint draws the bar for a screen at dpi into brightBar.canvas (the window's thread).
func brightBarPaint(dpi uint32, level float64) bool {
	s := func(v int32) int32 { return scaleDPI(v, dpi) }
	f := func(v float64) float64 { return v * float64(dpi) / 96 }
	w, h := s(brightBarW), s(brightBarH)
	c := &brightBar.canvas
	if !c.ensure(w, h) {
		return false
	}
	px := c.begin()
	c.fillRound(px, rect{0, 0, w, h}, float64(h)/2, brightBarBG, true)

	// The sun: a disc with eight rays around it.
	cx, cy := f(brightBarSunX), float64(h)/2
	dot := func(x, y, r float64) { c.fillBar(px, x-r, x+r, y, 2*r, brightBarFG) }
	dot(cx, cy, f(4.6))
	for i := range 8 {
		a := float64(i) * math.Pi / 4
		dot(cx+f(8.4)*math.Cos(a), cy+f(8.4)*math.Sin(a), f(1.25))
	}

	x0, x1, th := f(brightBarTrack0), float64(w)-f(brightBarTrack1), f(brightBarThick)
	c.fillBar(px, x0, x1, cy, th, brightBarTrack)
	if level > 0 {
		c.fillBar(px, x0, x0+(x1-x0)*level, cy, th, brightBarFG)
	}

	if brightBar.font == 0 || brightBar.fontDPI != dpi {
		if brightBar.font != 0 {
			procDeleteObject.Call(brightBar.font)
		}
		brightBar.font, _, _ = procCreateFontW.Call(uintptr(-s(13)), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0,
			uintptr(unsafe.Pointer(wstr("Segoe UI"))))
		brightBar.fontDPI = dpi
	}
	procSetBkMode.Call(c.mem, 1) // TRANSPARENT
	drawText(c.mem, brightBar.font, brightBarFG, fmt.Sprintf("%d%%", brightBarPercent(level)),
		rect{int32(x1), 0, w - s(brightBarPad), h}, 0x20|0x4|dtRight) // DT_SINGLELINE | DT_VCENTER | DT_RIGHT
	c.finish(px)
	return true
}

func brightBarProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmBrightBar:
		brightBarDraw(hwnd)
		return 0
	case wmTimer:
		if wp == idBrightBarHide {
			procKillTimer.Call(hwnd, idBrightBarHide)
			procShowWindow.Call(hwnd, swHide)
		}
		return 0
	case wmMouseActivate:
		return maNoActivate
	case wmDestroy:
		brightBar.Lock()
		if brightBar.hwnd == hwnd {
			brightBar.hwnd, brightBar.started = 0, false
		}
		brightBar.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}
