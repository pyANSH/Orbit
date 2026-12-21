// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Screen-sharing banner (PROTOCOL 19.6): a small topmost pill at the top of the primary monitor,
// "Screen shared with Pixel 8 · Open Orbit · Stop", shown while any screen session is active. It never takes focus,
// can be dragged out of the way, is hidden from screen capture (the viewer can't see or click it), Open Orbit
// brings the dashboard up and the Stop button ends every session.

const (
	bannerClass = "OrbitShareBanner"

	wsPopup             = 0x80000000
	wsExTopmost         = 0x00000008
	wsExToolWindow      = 0x00000080
	wsExNoActivate      = 0x08000000
	wsExLayered         = 0x00080000
	lwaAlpha            = 0x2
	wdaExcludeCapture   = 0x11
	swShowNoActivate    = 4
	wmPaint             = 0x000F
	wmTimer             = 0x0113
	wmNcHitTest         = 0x0084
	wmLButtonUp         = 0x0202
	wmMouseActivate     = 0x0021
	wmSetCursor         = 0x0020
	wmBannerUpdate      = 0x8000 + 2 // WM_APP+2: text changed
	htClient, htCaption = 1, 2
	maNoActivate        = 3
	dtFlags             = 0x20 | 0x4 | 0x8000 // DT_SINGLELINE | DT_VCENTER | DT_END_ELLIPSIS
	dtCenter            = 0x1
	bannerBG            = 0x001B1818 // #18181b
	bannerFG            = 0x00FAFAFA
	stopBG              = 0x002626DC // #dc2626
	openBG              = 0x00463F3F // #3f3f46
	openLabel           = "Open Orbithread"
)

var (
	procCreateFontW                = gdi32.NewProc("CreateFontW")
	procSetBkMode                  = gdi32.NewProc("SetBkMode")
	procSetTextColor               = gdi32.NewProc("SetTextColor")
	procGetTextExtentPoint32W      = gdi32.NewProc("GetTextExtentPoint32W")
	procBeginPaint                 = user32.NewProc("BeginPaint")
	procEndPaint                   = user32.NewProc("EndPaint")
	procFillRect                   = user32.NewProc("FillRect")
	procDrawTextW                  = user32.NewProc("DrawTextW")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procSetWindowDisplayAffinity   = user32.NewProc("SetWindowDisplayAffinity")
	procMonitorFromPoint           = user32.NewProc("MonitorFromPoint")
	procSetTimer                   = user32.NewProc("SetTimer")
	procInvalidateRect             = user32.NewProc("InvalidateRect")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	procSetCursor                  = user32.NewProc("SetCursor")
)

type paintStruct struct {
	Hdc       uintptr
	Erase     int32
	Paint     rect
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

var banner struct {
	sync.Mutex
	running bool
	hwnd    uintptr
	hide    bool // HideShareBanner arrived before the window existed
	closing bool // window destroyed, thread still finishing
	again   bool // ShowShareBanner arrived while closing: show a fresh window afterwards
	text    string
	onStop  func()
	onOpen  func()
	// window-thread only
	font     uintptr
	stopRect rect
	openRect rect // empty without onOpen
	textRect rect
}

// ShowShareBanner shows (or updates) the banner. onStop runs on its own goroutine when Stop is clicked, onOpen
// (nil: no button) when Open Orbit is.
func ShowShareBanner(text string, onStop, onOpen func()) {
	banner.Lock()
	defer banner.Unlock()
	banner.text, banner.onStop, banner.onOpen, banner.hide = CleanDisplay(text, 80), onStop, onOpen, false
	switch {
	case !banner.running:
		banner.running, banner.closing, banner.again = true, false, false
		go bannerThread()
	case banner.closing:
		banner.again = true
	case banner.hwnd != 0:
		procPostMessageW.Call(banner.hwnd, wmBannerUpdate, 0, 0)
	}
}

// HideShareBanner removes the banner if shown.
func HideShareBanner() {
	banner.Lock()
	defer banner.Unlock()
	banner.again = false
	if banner.hwnd != 0 {
		procPostMessageW.Call(banner.hwnd, wmClose, 0, 0)
	} else if banner.running && !banner.closing {
		banner.hide = true
	}
}

var registerBannerClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	wc := wndClassEx{WndProc: windows.NewCallback(bannerProc), Instance: moduleHandle(), Cursor: windows.Handle(cursor),
		ClassName: wstr(bannerClass)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return fmt.Errorf("RegisterClassEx: %w", e)
	}
	return nil
})

func bannerThread() {
	runtime.LockOSThread() // never unlocked: the window lives on this thread
	for {
		runBanner()
		banner.Lock()
		if !banner.again {
			banner.running, banner.hwnd, banner.hide, banner.closing = false, 0, false, false
			banner.Unlock()
			return
		}
		banner.again, banner.hide, banner.closing = false, false, false
		banner.Unlock()
	}
}

func runBanner() {
	if registerBannerClass() != nil {
		return
	}
	hwnd, _, _ := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered,
		uintptr(unsafe.Pointer(wstr(bannerClass))), uintptr(unsafe.Pointer(wstr("Orbithread screen sharing"))), wsPopup,
		0, 0, 1, 1, 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		return
	}
	procSetLayeredWindowAttributes.Call(hwnd, 0, 240, lwaAlpha)
	procSetWindowDisplayAffinity.Call(hwnd, wdaExcludeCapture) // Windows 10 2004+; best effort
	banner.Lock()
	banner.hwnd = hwnd
	hide := banner.hide
	banner.Unlock()
	if hide {
		procDestroyWindow.Call(hwnd)
	} else {
		bannerLayout(hwnd)
		procShowWindow.Call(hwnd, swShowNoActivate)
		procSetTimer.Call(hwnd, 1, 2000, 0) // re-assert topmost now and then
	}
	messageLoop()
	if banner.font != 0 {
		procDeleteObject.Call(banner.font)
		banner.font = 0
	}
}

func scaled(v int32, dpi uint32) int32 { return scaleDPI(v, dpi) }

// bannerLayout sizes the pill for the current text and DPI and centres it at the top of the primary monitor.
func bannerLayout(hwnd uintptr) {
	banner.Lock()
	text, open := banner.text, banner.onOpen != nil
	banner.Unlock()
	dpi := dpiForWindow(hwnd)
	if banner.font != 0 {
		procDeleteObject.Call(banner.font)
	}
	banner.font, _, _ = procCreateFontW.Call(uintptr(-scaled(13, dpi)), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(wstr("Segoe UI"))))
	measure := func(s string) (int32, int32) {
		dc, _, _ := procGetDC.Call(hwnd)
		defer procReleaseDC.Call(hwnd, dc)
		old, _, _ := procSelectObject.Call(dc, banner.font)
		defer procSelectObject.Call(dc, old)
		var sz point
		u := windows.StringToUTF16(s)
		procGetTextExtentPoint32W.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
		return sz.X, sz.Y
	}
	tw, th := measure(text)
	sw, _ := measure("Stop")
	pad, gap, in := scaled(14, dpi), scaled(10, dpi), scaled(6, dpi)
	h := th + 2*scaled(9, dpi)
	tw = min(tw, scaled(520, dpi))
	bw, ow := sw+2*pad, int32(0)
	if open {
		ow, _ = measure(openLabel)
		ow += 2 * pad
	}
	w := pad + tw + gap + bw + in
	if open {
		w += ow + in
	}
	banner.textRect = rect{pad, 0, pad + tw, h}
	banner.stopRect = rect{w - bw - in, in, w - in, h - in}
	banner.openRect = rect{}
	if open {
		banner.openRect = rect{banner.stopRect.Left - in - ow, in, banner.stopRect.Left - in, h - in}
	}
	mon, _, _ := procMonitorFromPoint.Call(0, 1) // (0,0), MONITOR_DEFAULTTOPRIMARY
	work := rect{0, 0, 1280, 800}
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
		work = mi.Work
	}
	x, y := work.Left+(work.Right-work.Left-w)/2, work.Top+scaled(8, dpi)
	procSetWindowPos.Call(hwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(w), uintptr(h), swpNoActivate)
	procInvalidateRect.Call(hwnd, 0, 1)
}

func inRect(r rect, x, y int32) bool { return x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom }

func bannerProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmPaint:
		var ps paintStruct
		dc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		var wr rect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
		all := rect{0, 0, wr.Right - wr.Left, wr.Bottom - wr.Top}
		bg, _, _ := procCreateSolidBrush.Call(bannerBG)
		procFillRect.Call(dc, uintptr(unsafe.Pointer(&all)), bg)
		procDeleteObject.Call(bg)
		red, _, _ := procCreateSolidBrush.Call(stopBG)
		procFillRect.Call(dc, uintptr(unsafe.Pointer(&banner.stopRect)), red)
		procDeleteObject.Call(red)
		open := banner.openRect.Right > banner.openRect.Left
		if open {
			grey, _, _ := procCreateSolidBrush.Call(openBG)
			procFillRect.Call(dc, uintptr(unsafe.Pointer(&banner.openRect)), grey)
			procDeleteObject.Call(grey)
		}
		old, _, _ := procSelectObject.Call(dc, banner.font)
		procSetBkMode.Call(dc, 1) // TRANSPARENT
		procSetTextColor.Call(dc, bannerFG)
		banner.Lock()
		text := banner.text
		banner.Unlock()
		t := windows.StringToUTF16(text)
		procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&t[0])), uintptr(len(t)-1), uintptr(unsafe.Pointer(&banner.textRect)), dtFlags)
		s := windows.StringToUTF16("Stop")
		procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&s[0])), uintptr(len(s)-1), uintptr(unsafe.Pointer(&banner.stopRect)), dtFlags|dtCenter)
		if open {
			o := windows.StringToUTF16(openLabel)
			procDrawTextW.Call(dc, uintptr(unsafe.Pointer(&o[0])), uintptr(len(o)-1), uintptr(unsafe.Pointer(&banner.openRect)), dtFlags|dtCenter)
		}
		procSelectObject.Call(dc, old)
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmNcHitTest:
		var wr rect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
		x, y := int32(int16(lp&0xFFFF))-wr.Left, int32(int16(lp>>16&0xFFFF))-wr.Top
		if inRect(banner.stopRect, x, y) || inRect(banner.openRect, x, y) {
			return htClient
		}
		return htCaption // drag it out of the way
	case wmSetCursor:
		if lp&0xFFFF == htClient {
			hand, _, _ := procLoadCursorW.Call(0, 32649) // IDC_HAND
			procSetCursor.Call(hand)
			return 1
		}
	case wmMouseActivate:
		return maNoActivate
	case wmLButtonUp:
		x, y := int32(int16(lp&0xFFFF)), int32(int16(lp>>16&0xFFFF))
		var f func()
		banner.Lock()
		switch {
		case inRect(banner.stopRect, x, y):
			f = banner.onStop
		case inRect(banner.openRect, x, y):
			f = banner.onOpen
		}
		banner.Unlock()
		if f != nil {
			go f()
		}
		return 0
	case wmTimer:
		procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		return 0
	case wmBannerUpdate:
		bannerLayout(hwnd)
		return 0
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		banner.Lock()
		if banner.hwnd == hwnd {
			banner.hwnd, banner.closing = 0, true
		}
		banner.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}
