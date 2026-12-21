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
	volume  bool // the volume bar (ShowVolume): a speaker instead of the sun
	muted   bool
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
	brightBar.mon, brightBar.level, brightBar.volume, brightBar.muted = res.at, min(max(res.Level, 0), 1), false, false
	brightBar.Unlock()
	showBar()
}

// ShowVolume shows the bar with a speaker at level (0..1; muted: crossed out) on the screen the pointer is on: the
// sound of this PC as another PC plays it, changed with that PC's volume keys.
func ShowVolume(level float64, muted bool) {
	var pt struct{ X, Y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	mon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(pt.X))|uintptr(uint32(pt.Y))<<32, 2) // MONITOR_DEFAULTTONEAREST
	if mon == 0 {
		return
	}
	brightBar.Lock()
	brightBar.mon, brightBar.level, brightBar.volume, brightBar.muted = mon, min(max(level, 0), 1), true, muted
	brightBar.Unlock()
	showBar()
}

func showBar() {
	brightBar.Lock()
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
			uintptr(unsafe.Pointer(wstr(brightBarClass))), uintptr(unsafe.Pointer(wstr("Orbithread brightness"))), wsPopup,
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
	mon, level, vol, muted := brightBar.mon, brightBar.level, brightBar.volume, brightBar.muted
	brightBar.Unlock()
	work, dpi := monitorWorkDPI(mon)
	if !brightBarPaint(dpi, level, vol, muted) {
		return
	}
	c := &brightBar.canvas
	x, y := work.Left+(work.Right-work.Left-c.bw)/2, work.Bottom-c.bh-scaleDPI(brightBarUp, dpi)
	c.push(hwnd, x, y, 0.97)
	procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(c.bw), uintptr(c.bh), swpNoActivate|swpShowWindow)
	procSetTimer.Call(hwnd, idBrightBarHide, uintptr(brightBarShown.Milliseconds()), 0)
}

// brightBarPaint draws the bar for a screen at dpi into brightBar.canvas (the window's thread).
func brightBarPaint(dpi uint32, level float64, vol, muted bool) bool {
	s := func(v int32) int32 { return scaleDPI(v, dpi) }
	f := func(v float64) float64 { return v * float64(dpi) / 96 }
	w, h := s(brightBarW), s(brightBarH)
	c := &brightBar.canvas
	if !c.ensure(w, h) {
		return false
	}
	px := c.begin()
	c.fillRound(px, rect{0, 0, w, h}, float64(h)/2, brightBarBG, true)

	cx, cy := f(brightBarSunX), float64(h)/2
	if vol {
		// A speaker: the box, the cone widening to the right (columns of vertical strokes), and up to two waves for
		// the level (a cross: muted).
		col := func(x, half float64) {
			c.strokePoly(px, [][2]float64{{x, cy - half}, {x, cy + half}}, f(1.1), 1, brightBarFG, 1)
		}
		for x := cx - f(9); x <= cx-f(6); x += 0.5 {
			col(x, f(2.6))
		}
		for x := cx - f(6); x <= cx-f(1); x += 0.5 {
			col(x, f(2.6)+(x-(cx-f(6)))/f(5)*f(4.4))
		}
		if muted {
			c.strokePoly(px, [][2]float64{{cx + f(1.5), cy - f(4)}, {cx + f(9.5), cy + f(4)}}, f(1.6), 1, brightBarFG, 1)
			c.strokePoly(px, [][2]float64{{cx + f(1.5), cy + f(4)}, {cx + f(9.5), cy - f(4)}}, f(1.6), 1, brightBarFG, 1)
		} else {
			if level > 0 {
				c.strokeArc(px, cx-f(1), cy, f(4.5), f(1.6), math.Pi/6, 2*math.Pi/3, brightBarFG, 1)
			}
			if level > 0.5 {
				c.strokeArc(px, cx-f(1), cy, f(8), f(1.6), math.Pi/6, 2*math.Pi/3, brightBarFG, 1)
			}
		}
	} else {
		// The sun: a disc with eight rays around it.
		dot := func(x, y, r float64) { c.fillBar(px, x-r, x+r, y, 2*r, brightBarFG) }
		dot(cx, cy, f(4.6))
		for i := range 8 {
			a := float64(i) * math.Pi / 4
			dot(cx+f(8.4)*math.Cos(a), cy+f(8.4)*math.Sin(a), f(1.25))
		}
	}
	if muted {
		level = 0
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
