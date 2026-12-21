// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"log"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"orbit/internal/webview2/edge"
	"orbit/internal/webview2/loader"
)

// The control screen (PROTOCOL 55): the dashboard's control page (#control=1) in a borderless WebView2 window that
// covers one whole display, usually a small second monitor. One at a time, on its own thread with its own class and
// controller, the same profile (cookies) and navigation guards as the Orbit window — modelled on the pop-out
// (popout_windows.go).
//
//   - Topmost, no taskbar button, not in Alt+Tab (WS_EX_TOOLWINDOW), and never activated (WS_EX_NOACTIVATE,
//     WM_MOUSEACTIVATE → MA_NOACTIVATE): a tap on it leaves the keyboard with the app in front, so Listen
//     (dictation) types there and a shortcut doesn't pull the focus away.
//   - It sits on the display named when it was opened (the device name, "\\.\DISPLAY2"). When that display goes
//     (unplugged, asleep on DisplayPort) the window hides — it never falls back onto the main screen, where a
//     full-screen topmost window would be in the way — and it comes back when the display does (WM_DISPLAYCHANGE,
//     and a check every ctlCheckMs in case that message was missed).
//   - Or (SetControlOnTop(false)) behind every window and see-through, right above the desktop, as the desktop clock
//     is (deskclock_windows.go): at HWND_BOTTOM whatever raises it, DWM's glass under a transparent page, and in front
//     only while the desktop itself is (Win+D).

const (
	ctlClass   = "OrbitControlScreen"
	ctlTitle   = "Orbithread control screen"
	wmCtl      = 0x8000 + 60 // WM_APP+60: wParam ctlPlaceOp (place again) or ctlReload (fresh launch URL)
	ctlPlaceOp = 1
	ctlReload  = 2
	ctlCheckMs = 10000
	idCtlCheck = 1
)

// ctl is the cross-goroutine state of the control screen window.
var ctl struct {
	sync.Mutex
	running bool    // window thread alive
	hwnd    uintptr // 0 while being created or after it was destroyed
	closing bool    // destroyed, thread still cleaning up
	again   bool    // OpenControl arrived while it was closing: open again once it's gone
	cancel  bool    // CloseControl arrived before the window existed
	shown   bool    // on its display now (false while that display isn't connected)
	monitor string
	launch  func() string
	behind  bool // behind every window and see-through, not topmost
}

// Control-screen-window-thread-only state.
var (
	ctlView      *edge.Chromium
	ctlKeep      *edge.Chromium // native code held pointers into it; keep it reachable until the next window
	ctlEmbedding bool
	ctlCloseReq  bool
	ctlIcons     webWindow // only hwnd and icons are used (setIcons)
	ctlBehind    bool      // the window is behind the others now (ctlLook)
	ctlDeskFront bool      // the desktop is the foreground window (Win+D): a window behind the others comes up with it
)

// ControlSupported: WebView2 is installed (the control screen can open).
func ControlSupported() bool {
	v, err := loader.GetInstalledVersion()
	return err == nil && v != ""
}

// ControlDisplays lists the displays: primary first, then left to right.
func ControlDisplays() []ControlDisplay {
	var out []ControlDisplay
	for _, m := range islandMonitors() {
		out = append(out, ControlDisplay{ID: m.Name, X: int(m.Bounds.L), Y: int(m.Bounds.T), W: int(m.Bounds.w()), H: int(m.Bounds.h()), Primary: m.Primary})
	}
	slices.SortStableFunc(out, func(a, b ControlDisplay) int {
		switch {
		case a.Primary != b.Primary:
			if a.Primary {
				return -1
			}
			return 1
		case a.X != b.X:
			return a.X - b.X
		}
		return a.Y - b.Y
	})
	return out
}

// OpenControl shows the control screen on display monitor (ControlDisplay.ID), at a launch URL from launch (called
// once per page load: the first open and ResetControl). Open already: it moves to monitor. Non-blocking; false
// without WebView2.
func OpenControl(monitor string, launch func() string) bool {
	if !ControlSupported() {
		return false
	}
	ctl.Lock()
	defer ctl.Unlock()
	ctl.monitor, ctl.launch, ctl.cancel = monitor, launch, false
	switch {
	case !ctl.running:
		ctl.running, ctl.closing, ctl.again, ctl.shown = true, false, false, false
		go ctlThread()
	case ctl.closing:
		ctl.again = true
	case ctl.hwnd != 0:
		procPostMessageW.Call(ctl.hwnd, wmCtl, ctlPlaceOp, 0)
	} // else being created: it reads ctl.monitor once the window exists
	return true
}

// CloseControl closes the control screen if open.
func CloseControl() {
	ctl.Lock()
	defer ctl.Unlock()
	ctl.again = false
	switch {
	case ctl.hwnd != 0:
		procPostMessageW.Call(ctl.hwnd, wmClose, 0, 0)
	case ctl.running && !ctl.closing:
		ctl.cancel = true
	}
}

// ResetControl loads the page again at a fresh launch URL (its session is gone).
func ResetControl() {
	ctl.Lock()
	defer ctl.Unlock()
	if ctl.hwnd != 0 {
		procPostMessageW.Call(ctl.hwnd, wmCtl, ctlReload, 0)
	}
}

// SetControlOnTop puts the control screen in front of every window (the default), or behind them all and see-through;
// an open one changes at once.
func SetControlOnTop(top bool) {
	ctl.Lock()
	defer ctl.Unlock()
	if ctl.behind == !top {
		return
	}
	ctl.behind = !top
	if ctl.hwnd != 0 {
		procPostMessageW.Call(ctl.hwnd, wmCtl, ctlPlaceOp, 0)
	}
}

// ControlShown: the control screen is open (it may be hidden while its display is away).
func ControlShown() bool {
	ctl.Lock()
	defer ctl.Unlock()
	return ctl.running && !ctl.closing
}

func ctlThread() {
	runtime.LockOSThread() // never unlocked: the thread (with its COM apartment) ends with this goroutine
	comErr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	for {
		runControl()
		ctl.Lock()
		ctl.hwnd, ctl.closing, ctl.shown = 0, false, false
		if !ctl.again {
			ctl.running = false
			ctl.Unlock()
			break
		}
		ctl.again, ctl.cancel = false, false
		ctl.Unlock()
	}
	if comErr == nil {
		windows.CoUninitialize()
	}
}

var registerCtlClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	wc := wndClassEx{
		WndProc:    windows.NewCallback(ctlProc),
		Instance:   moduleHandle(),
		Cursor:     windows.Handle(cursor),
		Background: windows.Handle(ctlBrushes()[0]),
		ClassName:  wstr(ctlClass),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return e
	}
	return nil
})

// ctlURL is a fresh launch URL for the page ("" when there's no launch function).
func ctlURL() string {
	ctl.Lock()
	f := ctl.launch
	ctl.Unlock()
	if f == nil {
		return ""
	}
	return f()
}

// runControl shows the control screen and returns when it is closed.
func runControl() {
	ctlEmbedding, ctlCloseReq, ctlBehind, ctlDeskFront = true, false, false, false
	ctlIcons = webWindow{}
	defer func() {
		if r := recover(); r != nil { // go-webview2 dereferences nil if creation is interrupted
			log.Printf("control screen: webview2: %v", r)
			if ctlIcons.hwnd != 0 {
				ctlView = nil
				procDestroyWindow.Call(ctlIcons.hwnd)
				messageLoop()
			}
		}
		if ctlView != nil {
			closeController(ctlView)
			ctlView = nil
		}
		for i, h := range ctlIcons.icons {
			if h != 0 {
				procDestroyIcon.Call(h)
			}
			ctlIcons.icons[i] = 0
		}
		ctlIcons.hwnd = 0
	}()
	if err := registerCtlClass(); err != nil {
		log.Printf("control screen: RegisterClassEx: %v", err)
		return
	}
	// created hidden, at a small size: ctlPlace puts it on its display (or keeps it hidden while that is away)
	hwnd, _, e := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(wstr(ctlClass))), uintptr(unsafe.Pointer(wstr(ctlTitle))),
		wsPopup, 0, 0, 640, 480, 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		log.Printf("control screen: CreateWindowEx: %v", e)
		return
	}
	ctlIcons.hwnd = hwnd
	ctlIcons.setIcons(dpiForWindow(hwnd))

	ctl.Lock()
	ctl.hwnd = hwnd
	cancelled := ctl.cancel
	ctl.cancel = false
	ctl.Unlock()
	if cancelled {
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return
	}
	if hook, _, _ := dkSetWinEventHook.Call(dkEvForeground, dkEvForeground, 0, ctlForegroundCB(), 0, 0, 0); hook != 0 { // out of context
		defer dkUnhookWinEvent.Call(hook)
	}
	ctlPlace(hwnd)
	procSetTimer.Call(hwnd, idCtlCheck, ctlCheckMs, 0)

	url := ctlURL()
	webView2Env()                  // once: another window's thread may be creating its WebView2 right now
	navOrigin.Store(originOf(url)) // the dashboard's origin (the same as the Orbit window's)
	c := edge.NewChromium()
	c.DataPath = filepath.Join(DataDir(), "WebView2")
	ctlView, ctlKeep = c, c
	if !c.Embed(hwnd) {
		ctlView = nil
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return
	}
	ctlEmbedding = false
	if ctlCloseReq {
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	} else {
		guardWebView(c)
		ctlBackground(c)
		c.Resize()
		c.Navigate(url) // no Focus(): the window never takes the keyboard
	}
	messageLoop()
}

// ctlPlace covers the chosen display with the window, or hides it while that display isn't connected (window
// thread).
func ctlPlace(hwnd uintptr) {
	ctl.Lock()
	mon, behind := ctl.monitor, ctl.behind
	ctl.Unlock()
	ctlLook(hwnd, behind)
	for _, m := range islandMonitors() {
		if m.Name != mon || mon == "" {
			continue
		}
		b := m.Bounds
		procSetWindowPos.Call(hwnd, ctlAfter(), uintptr(b.L), uintptr(b.T), uintptr(b.R-b.L), uintptr(b.B-b.T), swpNoActivate|swpShowWindow)
		if ctlView != nil && !ctlEmbedding {
			ctlView.Resize()
			ctlView.NotifyParentWindowPositionChanged()
		}
		ctl.Lock()
		ctl.shown = true
		ctl.Unlock()
		return
	}
	procShowWindow.Call(hwnd, swHide)
	ctl.Lock()
	ctl.shown = false
	ctl.Unlock()
}

// ctlAfter is where the window goes among the others.
func ctlAfter() uintptr {
	switch {
	case !ctlBehind:
		return hwndTopmost
	case ctlDeskFront:
		return 0 // HWND_TOP
	}
	return dkHwndBottom
}

// ctlLook makes the window see-through (behind the others) or opaque again (window thread).
func ctlLook(hwnd uintptr, behind bool) {
	if behind == ctlBehind {
		return
	}
	ctlBehind = behind
	brush := ctlBrushes()[0]
	m := [4]int32{}
	if behind { // black under DWM's glass shows what is behind (dkGlass)
		brush = ctlBrushes()[1]
		m = [4]int32{-1, -1, -1, -1}
	}
	procCtlSetClassLongPtr.Call(hwnd, gclpBackground, brush)
	dkDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&m)))
	procInvalidateRect.Call(hwnd, 0, 1)
	if ctlView != nil && !ctlEmbedding {
		ctlBackground(ctlView)
	}
}

// ctlBackground sets what the page's transparent parts show: what is behind the window, or Orbit's dark.
func ctlBackground(c *edge.Chromium) {
	ctrl := c.GetController()
	if ctrl == nil {
		return
	}
	c2 := ctrl.GetICoreWebView2Controller2()
	if c2 == nil {
		return
	}
	bg := edge.COREWEBVIEW2_COLOR{}
	if !ctlBehind {
		v := uint32(bgColorRef)
		bg = edge.COREWEBVIEW2_COLOR{A: 255, R: uint8(v), G: uint8(v >> 8), B: uint8(v >> 16)}
	}
	c2.PutDefaultBackgroundColor(bg)
}

const gclpBackground = ^uintptr(9) // GCLP_HBRBACKGROUND, -10

var procCtlSetClassLongPtr = user32.NewProc("SetClassLongPtrW")

// ctlBrushes are the window's two backgrounds: Orbit's dark, and black for the glass.
var ctlBrushes = sync.OnceValue(func() (b [2]uintptr) {
	b[0], _, _ = procCreateSolidBrush.Call(bgColorRef)
	b[1], _, _ = procCreateSolidBrush.Call(0)
	return b
})

// ctlForeground follows the foreground window: the desktop in front (Win+D) brings a window behind the others up
// with it.
func ctlForeground(hook, event, hwnd uintptr, obj, child int32, thread, at uint32) uintptr {
	c := windowClass(hwnd)
	front := c == "WorkerW" || c == "Progman"
	if front != ctlDeskFront {
		ctlDeskFront = front
		if ctlBehind && ctlIcons.hwnd != 0 {
			procSetWindowPos.Call(ctlIcons.hwnd, ctlAfter(), 0, 0, 0, 0, swpNoActivate|swpNoMove|swpNoSize)
		}
	}
	return 0
}

var ctlForegroundCB = sync.OnceValue(func() uintptr { return windows.NewCallback(ctlForeground) })

func ctlProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case dkWmPosing: // behind the others it stays there whatever raises it
		if p := *(**windowPos)(unsafe.Pointer(&lp)); p != nil && ctlBehind && !ctlDeskFront {
			p.insertAfter = dkHwndBottom
			p.flags &^= swpNoZOrder
			return 0
		}
	case wmSize:
		if ctlView != nil && !ctlEmbedding { // mid-embed the controller is half built
			ctlView.Resize()
		}
		return 0
	case wmMove, wmMoving:
		if ctlView != nil && !ctlEmbedding {
			ctlView.NotifyParentWindowPositionChanged()
		}
	case wmMouseActivate:
		return maNoActivate // a tap leaves the keyboard where it was
	case wmDisplayChange, wmDpiChanged:
		ctlPlace(hwnd) // the display came, went, or changed resolution or scale: cover it again (or hide)
		return 0
	case wmTimer:
		if wp == idCtlCheck {
			ctl.Lock()
			shown := ctl.shown
			ctl.Unlock()
			if !shown { // still away: is it back?
				ctlPlace(hwnd)
			}
			return 0
		}
	case wmCtl:
		switch wp {
		case ctlPlaceOp:
			ctlPlace(hwnd)
		case ctlReload:
			if ctlView != nil && !ctlEmbedding {
				if u := ctlURL(); u != "" {
					ctlView.Navigate(u)
				}
			}
		}
		return 0
	case wmClose:
		if ctlEmbedding { // WebView2 still starting: hide now, close once it is up
			procShowWindow.Call(hwnd, swHide)
			ctlCloseReq = true
			return 0
		}
		procKillTimer.Call(hwnd, idCtlCheck)
		if ctlView != nil {
			closeController(ctlView) // free WebView2 before the window goes
			ctlView = nil
		}
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		ctl.Lock()
		if ctl.hwnd == hwnd {
			ctl.hwnd, ctl.closing = 0, true
		}
		ctl.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}
