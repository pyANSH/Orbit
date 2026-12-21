// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"log"
	"math"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The pointer's capsule (pointer.go): a layered, click-through, topmost tool window on its own thread, drawn with the
// pill engine (pill_windows.go). A timer moves and redraws it every display frame while it shows, and stops when it
// has faded out: nothing runs while no sign is on.

const (
	pointerClassName = "OrbitPointerSign"
	wmPointerSign    = 0x8000 + 40 // WM_APP+40: the sign changed (pt.want)
	idPointerFrame   = 1
	wsExTransparent  = 0x00000020 // clicks go through to what is below
	pointerFadeSecs  = 0.18
)

var pt struct {
	sync.Mutex
	hwnd uintptr
	want string // the sign asked for ("" = none); read on the window thread
	// window thread only
	cur    string    // the sign being drawn (kept while it fades out)
	shown  bool      // the window is up
	inAt   time.Time // cur came in (its motion's time)
	outAt  time.Time // the sign went: fading out since then
	alpha  float64
	level  float64
	lvlAt  time.Time
	canvas pillCanvas
}

var pointerStart = sync.OnceFunc(func() { go pointerThread() })

func init() {
	PointerSupported = true
	pointerShow = func(sign string) {
		pt.Lock()
		same := pt.want == sign
		pt.want = sign
		hwnd := pt.hwnd
		pt.Unlock()
		if same {
			return
		}
		if hwnd == 0 {
			if sign != "" {
				pointerStart() // the thread reads want once its window is up
			}
			return
		}
		procPostMessageW.Call(hwnd, wmPointerSign, 0, 0)
	}
}

var pointerClass = sync.OnceValue(func() error {
	wc := wndClassEx{WndProc: windows.NewCallback(pointerProc), Instance: moduleHandle(), ClassName: wstr(pointerClassName)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return e
	}
	return nil
})

func pointerThread() {
	runtime.LockOSThread() // never unlocked: the window lives on this thread
	if err := pointerClass(); err != nil {
		log.Printf("pointer sign: RegisterClassEx: %v", err)
		return
	}
	hwnd, _, e := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered|wsExTransparent,
		uintptr(unsafe.Pointer(wstr(pointerClassName))), uintptr(unsafe.Pointer(wstr("Orbithread: activity at the pointer"))),
		wsPopup, 0, 0, 1, 1, 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		log.Printf("pointer sign: CreateWindowEx: %v", e)
		return
	}
	pt.Lock()
	pt.hwnd = hwnd
	pt.Unlock()
	pointerChanged()
	messageLoop()
}

func pointerProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmPointerSign:
		pointerChanged()
		return 0
	case wmTimer:
		if wp == idPointerFrame {
			pointerFrame()
		}
		return 0
	case wmMouseActivate:
		return maNoActivate
	case wmEraseBkgnd:
		return 1
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// pointerChanged starts the new sign (or the fade out) and the frame timer.
func pointerChanged() {
	pt.Lock()
	want := pt.want
	pt.Unlock()
	now := time.Now()
	switch {
	case want == "" && pt.cur != "":
		if pt.outAt.IsZero() {
			pt.outAt = now
		}
	case want != "":
		if want != pt.cur || !pt.outAt.IsZero() {
			if pt.cur == "" || !pt.outAt.IsZero() {
				pt.alpha = 0
			}
			pt.cur, pt.inAt, pt.outAt = want, now, time.Time{}
		}
	}
	if pt.cur != "" {
		procSetTimer.Call(pt.hwnd, idPointerFrame, 16, 0)
		pointerFrame()
	}
}

// pointerFrame moves the capsule beside the pointer and draws its dots; once faded out it hides and stops.
func pointerFrame() {
	now := time.Now()
	anim := animationsOn()
	step := 1.0
	if anim {
		step = 16.0 / 1000 / pointerFadeSecs
	}
	if pt.outAt.IsZero() {
		pt.alpha = min(pt.alpha+step, 1)
	} else {
		pt.alpha -= step
	}
	if pt.alpha <= 0 && !pt.outAt.IsZero() {
		procKillTimer.Call(pt.hwnd, idPointerFrame)
		procShowWindow.Call(pt.hwnd, swHide)
		pt.cur, pt.shown, pt.outAt, pt.alpha = "", false, time.Time{}, 0
		return
	}
	var cur point
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&cur))); ok == 0 {
		return
	}
	dpi := pointerDPI(cur)
	W, H := pxAt(34, dpi), pxAt(14, dpi)
	if !pt.canvas.ensure(W, H) {
		return
	}
	if dt := now.Sub(pt.lvlAt).Seconds(); dt > 0 && dt < 1 { // as the island: rises fast, falls slowly
		target := islandLevelAt(now)
		k := 1 - math.Exp(-dt/0.25)
		if target > pt.level {
			k = 1 - math.Exp(-dt/0.05)
		}
		pt.level += (target - pt.level) * k
	}
	pt.lvlAt = now
	c := &pt.canvas
	px := c.begin()
	c.fillRound(px, rect{0, 0, W, H}, float64(H)/2, 0x1C1C1E, true)
	col := uint32(0xF4F4F5) // writing: the text's colour
	if pt.cur == SignHear {
		col = cardAccent(IslandCard{Accent: "live"}, true, 0)
	}
	D := float64(pxAt(4, dpi))
	gap := float64(pxAt(3, dpi))
	x0 := (float64(W) - 4*D - 3*gap) / 2
	cy := float64(H)/2 + D*0.15
	poses := signDots(pt.cur, now.Sub(pt.inAt).Seconds(), pt.level, anim)
	for i, p := range poses {
		c.fillDot(px, x0+D/2+float64(i)*(D+gap), cy-p.Y*D*0.6, D/2*p.Scale, col, p.Alpha)
	}
	c.finish(px)
	x, y := cur.X+pxAt(14, dpi), cur.Y+pxAt(20, dpi) // below and right of the arrow's tip
	c.push(pt.hwnd, x, y, pt.alpha)
	if !pt.shown {
		procShowWindow.Call(pt.hwnd, swShowNoActivate)
		pt.shown = true
	}
	procSetWindowPos.Call(pt.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

// pointerDPI is the DPI of the monitor the pointer is on (96 if unknown).
func pointerDPI(p point) uint32 {
	mon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(p.X))|uintptr(uint32(p.Y))<<32, 2) // MONITOR_DEFAULTTONEAREST
	if mon == 0 || procGetDpiForMonitor.Find() != nil {
		return 96
	}
	var dx, dy uint32
	if hr, _, _ := procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr != 0 || dx == 0 {
		return 96
	}
	return dx
}
