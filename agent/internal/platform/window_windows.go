// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"orbit/internal/webview2/edge"
	"orbit/internal/webview2/loader"
)

// The dashboard window is our own Win32 window hosting a WebView2 controller from go-webview2's edge package
// (vendored in internal/webview2 with a pure-Go loader: nothing is loaded from memory), on a dedicated OS thread (the tray owns the main thread). go-webview2's high-level webview
// is not used: it never closes the controller (WebView2 memory would stay allocated after the window
// closes), shows a white light-titled window while WebView2 starts, and has no DPI handling.
//
// The same window doubles as the tray flyout (left click on the tray icon): borderless, without a taskbar button,
// docked above the taskbar at the corner of the notification area, on top, hidden again when it loses the focus,
// and closed (WebView2 freed) after a while hidden. Open from the menu or a double click turns it back into the
// normal window.

const (
	winTitle         = "Orbithread"
	winClass         = "OrbitWindow"
	winW, winH       = 420, 720 // client area, logical px (DESIGN.md)
	winMinW, winMinH = 360, 520
	bgColorRef       = 0x000B0909 // #09090b as COLORREF (0x00BBGGRR)
	lineColorRef     = 0x002A2727 // #27272a

	wsOverlappedWindow = 0x00CF0000
	wmDestroy          = 0x0002
	wmMove             = 0x0003
	wmSize             = 0x0005
	wmActivate         = 0x0006
	wmClose            = 0x0010
	wmGetMinMaxInfo    = 0x0024
	wmSetIcon          = 0x0080
	wmMoving           = 0x0216
	wmDpiChanged       = 0x02E0
	wmShowOrbit        = 0x8000 + 1  // WM_APP+1: restore and focus (posted from any goroutine); wParam: show*
	wmWindowMode       = 0x8000 + 3  // WM_APP+3: wParam 1 = screen viewer size, 0 = the size before
	wmWindowView       = 0x8000 + 10 // WM_APP+10: apply win.view
	wmWindowIcons      = 0x8000 + 14 // WM_APP+14: the tray's battery ring changed (windowRingChanged): set the icons again
	screenPct          = 85          // screen viewer: % of the monitor's work area

	showNormal, showFlyout, hideFlyout = 0, 1, 2  // wmShowOrbit wParam
	flyW, flyH                         = 400, 620 // flyout, logical px
	flyMargin                          = 12
	flyToggle                          = 500 * time.Millisecond // a tray click this soon after the flyout hid closed it
	flyIdle                            = 10 * 60 * 1000         // ms hidden before the flyout closes (frees WebView2)
	idFlyIdle                          = 7
	gwlStyle, gwlExStyle               = ^uintptr(15), ^uintptr(19) // GWL_STYLE (-16), GWL_EXSTYLE (-20)
	swpFrameChanged                    = 0x20
	gaRootOwner                        = 3
	swShowMaximized                    = 3
	wsVisible, wsMaximize, wsMinimize  = 0x10000000, 0x01000000, 0x20000000
	dwmwaBorderColor, dwmColorNone     = 34, 0xFFFFFFFE

	swHide, swShowNormal, swShow, swRestore = 0, 1, 5, 9
	swpNoSize, swpNoMove, swpNoZOrder       = 0x1, 0x2, 0x4
	swpNoActivate                           = 0x10
	hwndTopmost, hwndNoTopmost              = ^uintptr(0), ^uintptr(1)
	imageIcon                               = 1
	smCxIcon, smCyIcon                      = 11, 12
	smCxSmIcon, smCySmIcon                  = 49, 50
)

var (
	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procShowWindow               = user32.NewProc("ShowWindow")
	procUpdateWindow             = user32.NewProc("UpdateWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procIsZoomed                 = user32.NewProc("IsZoomed")
	procMonitorFromWindow        = user32.NewProc("MonitorFromWindow")
	procSetWindowPos             = user32.NewProc("SetWindowPos")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procSendMessageW             = user32.NewProc("SendMessageW")
	procLoadImageW               = user32.NewProc("LoadImageW")
	procLoadCursorW              = user32.NewProc("LoadCursorW")
	procDestroyIcon              = user32.NewProc("DestroyIcon")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procMonitorFromRect          = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW          = user32.NewProc("GetMonitorInfoW")
	procGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procGetSystemMetricsForDpi   = user32.NewProc("GetSystemMetricsForDpi")
	procAdjustWindowRectEx       = user32.NewProc("AdjustWindowRectEx")
	procAdjustWindowRectExForDpi = user32.NewProc("AdjustWindowRectExForDpi")
	procGetDpiForMonitor         = windows.NewLazySystemDLL("shcore.dll").NewProc("GetDpiForMonitor")
	procCreateSolidBrush         = windows.NewLazySystemDLL("gdi32.dll").NewProc("CreateSolidBrush")
	procDwmSetWindowAttribute    = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	procGetWindowLongPtrW        = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW        = user32.NewProc("SetWindowLongPtrW")
	procGetWindowPlacement       = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement       = user32.NewProc("SetWindowPlacement")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetAncestor              = user32.NewProc("GetAncestor")
	procSetWindowTextW           = user32.NewProc("SetWindowTextW")
)

type point struct{ X, Y int32 }

type rect struct{ Left, Top, Right, Bottom int32 }

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	Private uint32
}

type minMaxInfo struct{ Reserved, MaxSize, MaxPosition, MinTrackSize, MaxTrackSize point }

type windowPlacement struct {
	Length, Flags, ShowCmd   uint32
	MinPosition, MaxPosition point
	NormalPosition           rect
}

type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

// win is the cross-goroutine state of the (single) dashboard window.
var win struct {
	sync.Mutex
	running bool    // window thread alive
	hwnd    uintptr // current window; 0 while being created or after it was destroyed
	closing bool    // destroyed, thread still cleaning up
	again   bool    // OpenWindow arrived while closing: open a fresh window afterwards
	cancel  bool    // CloseWindow arrived before the window existed
	url     string
	flyout  bool       // the next window opens as the tray flyout
	flyMode bool       // the window is the flyout (shown or not)
	flyShow bool       // the flyout shows
	flyRect rect       // where (the call popup moves beside it)
	flyHid  time.Time  // when it last hid
	view    WindowView // the latest SetWindowView
}

// webWindow is the window-thread-only state (wndProc runs on that thread).
type webWindow struct {
	hwnd           uintptr
	c              *edge.Chromium
	embedding      bool
	closeRequested bool
	icons          [2]uintptr       // ICON_SMALL, ICON_BIG we loaded (destroyed with the window)
	normal         *rect            // window rect before the screen viewer enlarged it
	flyout         bool             // borderless tray flyout
	place          *windowPlacement // the normal window's placement while it is the flyout
	taskbar        taskbarButton    // overlay badge + thumbnail toolbar (taskbar_windows.go)
	full           *fullState       // borderless over the whole monitor (screen viewer)
	app            bool             // sized and titled for one shared window (screen viewer)
	saverHid       bool             // the page is paused while minimised (Orbit power saver, websaver_windows.go)
}

// fullState is what full mode replaced.
type fullState struct {
	style, ex uintptr
	place     windowPlacement
}

var (
	cur      *webWindow
	lastView *edge.Chromium // native code held pointers into it; keep it reachable until the next window
)

// OpenWindow shows the dashboard, or restores and focuses it if it is already open. Non-blocking.
// url is the full launch URL (http://127.0.0.1:<port>/#launch=<token>); the window never leaves its origin.
func OpenWindow(url string) {
	win.Lock()
	defer win.Unlock()
	win.url, win.cancel = url, false
	switch {
	case !win.running:
		win.running, win.closing, win.again, win.flyout = true, false, false, false
		go windowThread()
	case win.closing:
		win.again, win.flyout = true, false
	case win.hwnd != 0:
		procPostMessageW.Call(win.hwnd, wmShowOrbit, showNormal, 0)
	}
}

// OpenFlyout shows the dashboard as the tray flyout. A click while it shows (or the click whose focus change just hid
// it) hides it; a normal window in use is only raised. launch runs (under the window lock) only when the flyout is
// going to show: it returns the launch URL and may leave an intent for the page. Non-blocking.
func OpenFlyout(launch func() string) {
	win.Lock()
	defer win.Unlock()
	switch {
	case win.flyShow:
		if win.hwnd != 0 {
			procPostMessageW.Call(win.hwnd, wmShowOrbit, hideFlyout, 0)
		}
		return
	case time.Since(win.flyHid) < flyToggle:
		return
	}
	if win.hwnd != 0 && !win.flyMode {
		vis, _, _ := procIsWindowVisible.Call(win.hwnd)
		if icon, _, _ := procIsIconic.Call(win.hwnd); vis != 0 && icon == 0 {
			procPostMessageW.Call(win.hwnd, wmShowOrbit, showNormal, 0)
			return
		}
	}
	win.url, win.cancel = launch(), false
	switch {
	case !win.running:
		win.running, win.closing, win.again, win.flyout = true, false, false, true
		go windowThread()
	case win.closing:
		win.again, win.flyout = true, true
	case win.hwnd != 0:
		procPostMessageW.Call(win.hwnd, wmShowOrbit, showFlyout, 0)
	}
}

// flyoutShown returns the flyout's window rect while it shows.
func flyoutShown() (rect, bool) {
	win.Lock()
	defer win.Unlock()
	return win.flyRect, win.flyShow
}

// CloseWindow closes the dashboard window if open; the app keeps running in the tray.
func CloseWindow() {
	win.Lock()
	defer win.Unlock()
	win.again = false
	switch {
	case win.hwnd != 0:
		procPostMessageW.Call(win.hwnd, wmClose, 0, 0)
	case win.running && !win.closing:
		win.cancel = true
	}
}

// SetWindowMode enlarges the dashboard window for the screen viewer (about 85 % of its monitor, centred), or
// puts it back where and how big it was before. Non-blocking; nothing happens without a window.
func SetWindowMode(screen bool) {
	win.Lock()
	defer win.Unlock()
	if win.hwnd != 0 {
		wp := uintptr(0)
		if screen {
			wp = 1
		}
		procPostMessageW.Call(win.hwnd, wmWindowMode, wp, 0)
	}
}

// SetWindowView sets the dashboard window's mode for the screen viewer (PROTOCOL 20.6): normal and screen as
// SetWindowMode, full = borderless over its whole monitor (taskbar covered), app = titled v.Title with a
// v.W×v.H CSS px page. Non-blocking; false without a dashboard window (the page then uses the DOM).
func SetWindowView(v WindowView) bool {
	win.Lock()
	defer win.Unlock()
	if win.hwnd == 0 {
		return false
	}
	win.view = v
	procPostMessageW.Call(win.hwnd, wmWindowView, 0, 0)
	return true
}

func windowThread() {
	runtime.LockOSThread() // never unlocked: the thread (with its COM apartment) ends with this goroutine
	comErr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	for {
		win.Lock()
		url, fly := win.url, win.flyout
		win.Unlock()
		if !runWebView(url, fly) {
			openAppWindow(url)
		}
		win.Lock()
		win.hwnd, win.closing = 0, false
		if !win.again {
			win.running = false
			win.Unlock()
			break
		}
		win.again = false
		win.Unlock()
	}
	if comErr == nil {
		windows.CoUninitialize()
	}
}

// runWebView shows the WebView2 window and returns when it is closed; false if WebView2 is unusable.
func runWebView(url string, fly bool) (ok bool) {
	if v, err := loader.GetInstalledVersion(); err != nil || v == "" {
		log.Printf("window: WebView2 runtime not available (%v), falling back", err)
		return false
	}
	webView2Env()
	navOrigin.Store(originOf(url))
	w := &webWindow{embedding: true}
	cur = w
	defer func() {
		if r := recover(); r != nil { // go-webview2 dereferences nil if creation is interrupted
			log.Printf("window: webview2: %v", r)
			ok = false
			if w.hwnd != 0 {
				w.c = nil
				procDestroyWindow.Call(w.hwnd)
				messageLoop()
			}
		}
		w.teardown()
		cur = nil
	}()
	hwnd, err := createWindow(w, fly)
	if err != nil {
		log.Printf("window: %v", err)
		return false
	}
	win.Lock()
	win.hwnd = hwnd
	cancelled := win.cancel
	win.cancel = false
	win.Unlock()
	if cancelled {
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return true
	}

	c := edge.NewChromium()
	c.DataPath = filepath.Join(DataDir(), "WebView2")
	w.c, lastView = c, c
	if !c.Embed(hwnd) { // loader/runtime failure reported synchronously
		w.c = nil
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return false
	}
	w.embedding = false
	if w.closeRequested {
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	} else {
		guardWebView(c)
		c.Resize()
		c.Navigate(url)
		c.Focus()
		if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 { // the flyout hid while WebView2 started
			c.Hide()
		}
	}
	messageLoop()
	return true
}

func (w *webWindow) teardown() {
	w.taskbar.free()
	if w.c != nil {
		closeController(w.c)
		w.c = nil
	}
	for i, h := range w.icons {
		if h != 0 {
			procDestroyIcon.Call(h)
			w.icons[i] = 0
		}
	}
}

// closeController closes the WebView2 controller, which shuts its browser processes down.
// go-webview2 does not wrap Close, so it is called through the COM vtable.
func closeController(c *edge.Chromium) {
	ctrl := c.GetController()
	if ctrl == nil {
		return
	}
	p := unsafe.Pointer(ctrl)
	comCall(p, 24) // ICoreWebView2Controller::Close
	comCall(p, 2)  // IUnknown::Release (the reference go-webview2 took)
}

// comCall calls vtable slot method of a COM interface pointer with obj as "this". uintptrescapes keeps
// pointers passed as uintptr arguments (out parameters) alive and on the heap during the call.
//
//go:uintptrescapes
func comCall(obj unsafe.Pointer, method int, args ...uintptr) uintptr {
	fn := *(*uintptr)(unsafe.Add(*(*unsafe.Pointer)(obj), method*int(unsafe.Sizeof(uintptr(0)))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(obj)}, args...)...)
	return r
}

func messageLoop() {
	var m winMsg
	for {
		if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return // WM_QUIT (or error)
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func moduleHandle() windows.Handle {
	var h windows.Handle
	windows.GetModuleHandleEx(0, nil, &h)
	return h
}

var registerClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	brush, _, _ := procCreateSolidBrush.Call(bgColorRef)
	wc := wndClassEx{
		WndProc:    windows.NewCallback(wndProc),
		Instance:   moduleHandle(),
		Cursor:     windows.Handle(cursor),
		Background: windows.Handle(brush), // dark from the first frame, before WebView2 paints
		ClassName:  wstr(winClass),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return fmt.Errorf("RegisterClassEx: %w", e)
	}
	return nil
})

// createWindow creates the window centred on the monitor under the mouse, dark title bar, app icon, shown (as the
// flyout if fly).
func createWindow(w *webWindow, fly bool) (uintptr, error) {
	if err := registerClass(); err != nil {
		return 0, err
	}
	work, dpi := cursorMonitor()
	ww, wh := outerSize(winW, winH, dpi)
	ww, wh = min(ww, work.Right-work.Left), min(wh, work.Bottom-work.Top)
	x, y := work.Left+(work.Right-work.Left-ww)/2, work.Top+(work.Bottom-work.Top-wh)/2
	hwnd, _, e := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(wstr(winClass))), uintptr(unsafe.Pointer(wstr(winTitle))),
		wsOverlappedWindow, uintptr(x), uintptr(y), uintptr(ww), uintptr(wh), 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowEx: %w", e)
	}
	w.hwnd = hwnd
	if d := dpiForWindow(hwnd); d != dpi { // the window landed on a monitor with another scale
		nw, nh := outerSize(winW, winH, d)
		nw, nh = min(nw, work.Right-work.Left), min(nh, work.Bottom-work.Top)
		procSetWindowPos.Call(hwnd, 0, uintptr(x+(ww-nw)/2), uintptr(y+(wh-nh)/2), uintptr(nw), uintptr(nh), swpNoZOrder|swpNoActivate)
	}
	darkTitleBar(hwnd)
	w.setIcons(dpiForWindow(hwnd))
	if fly {
		w.showFlyout()
		return hwnd, nil
	}
	procShowWindow.Call(hwnd, swShowNormal)
	procUpdateWindow.Call(hwnd)
	raise(hwnd)
	return hwnd, nil
}

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	w := cur
	if w != nil && w.hwnd != 0 && w.hwnd != hwnd {
		w = nil
	}
	if msg == uintptr(wmTaskbarCreated) && msg != 0 { // Explorer made (or remade) our taskbar button
		if w != nil {
			w.taskbar.created(hwnd)
		}
		return 0
	}
	switch msg {
	case wmTaskbarSync:
		if w != nil {
			w.taskbar.sync(hwnd)
		}
		return 0
	case wmCommand:
		if w != nil && w.taskbar.command(wp) {
			return 0
		}
	case wmSize:
		if w != nil && w.c != nil {
			w.c.Resize()
			w.saverViewsStep(hwnd)
		}
		return 0
	case wmSaverViews:
		w.saverViewsStep(hwnd)
		return 0
	case wmMove, wmMoving:
		if w != nil && w.c != nil {
			w.c.NotifyParentWindowPositionChanged()
		}
	case wmActivate:
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		if wp&0xFFFF != 0 && w != nil && w.c != nil && !w.embedding {
			w.c.Focus() // keyboard goes to the page after Alt+Tab
		}
		if wp&0xFFFF == 0 {
			keyGrabInactive()
		}
		if wp&0xFFFF == 0 && w != nil && w.flyout { // the flyout hides when the focus goes elsewhere (not to its own popups)
			if root, _, _ := procGetAncestor.Call(lp, gaRootOwner); lp == 0 || root != hwnd {
				w.hideFlyout()
			}
		}
		return r
	case wmTimer:
		if wp == idFlyIdle {
			procKillTimer.Call(hwnd, idFlyIdle)
			if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 && w != nil && w.flyout {
				procPostMessageW.Call(hwnd, wmClose, 0, 0)
			}
			return 0
		}
	case wmGetMinMaxInfo:
		if w != nil && w.flyout {
			break
		}
		mmi := *(**minMaxInfo)(unsafe.Pointer(&lp))
		mmi.MinTrackSize.X, mmi.MinTrackSize.Y = outerSize(winMinW, winMinH, dpiForWindow(hwnd))
		return 0
	case wmDpiChanged:
		if w != nil && w.flyout {
			w.setIcons(uint32(wp & 0xFFFF))
			w.placeFlyout(false)
			return 0
		}
		if w != nil && w.full != nil {
			w.setIcons(uint32(wp & 0xFFFF))
			w.fillMonitor()
			return 0
		}
		r := *(**rect)(unsafe.Pointer(&lp)) // suggested rect for the new monitor
		procSetWindowPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		if w != nil {
			w.setIcons(uint32(wp & 0xFFFF))
		}
		return 0
	case wmClose:
		if w != nil && w.embedding { // WebView2 still starting: hide now, close once it is up
			procShowWindow.Call(hwnd, swHide)
			w.closeRequested = true
			return 0
		}
		if w != nil && w.c != nil {
			closeController(w.c) // free WebView2 before the window goes
			w.c = nil
		}
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDisplayChange:
		if w != nil && w.full != nil {
			w.fillMonitor()
		}
	case wmDestroy:
		keyGrabStop()
		win.Lock()
		if win.hwnd == hwnd {
			win.hwnd, win.closing = 0, true
		}
		fly := win.flyShow
		win.flyMode, win.flyShow = false, false
		win.Unlock()
		if fly {
			popupNudge()
		}
		procPostQuitMessage.Call(0)
		return 0
	case wmWindowMode:
		if w != nil {
			v := WindowView{Mode: "normal"}
			if wp == 1 {
				v.Mode = "screen"
			}
			w.setView(v)
		}
		return 0
	case wmWindowIcons:
		if w != nil {
			w.setIcons(dpiForWindow(hwnd))
		}
		return 0
	case wmWindowView:
		win.Lock()
		v := win.view
		win.Unlock()
		if w != nil {
			w.setView(v)
		}
		return 0
	case wmKeyGrab:
		keyGrabApply(hwnd)
		return 0
	case wmWindowPDF:
		windowPDF(w)
		return 0
	case wmScreenKey:
		if js := screenKeyScript(uint16(wp)); js != "" && w != nil && w.c != nil && !w.embedding {
			w.c.Eval(js)
		}
		return 0
	case wmShowOrbit:
		if w == nil {
			raise(hwnd)
			return 0
		}
		w.closeRequested = false
		switch wp {
		case showFlyout:
			vis, _, _ := procIsWindowVisible.Call(hwnd)
			if icon, _, _ := procIsIconic.Call(hwnd); !w.flyout && vis != 0 && icon == 0 {
				raise(hwnd) // the normal window is in use
			} else {
				w.showFlyout()
			}
		case hideFlyout:
			if w.flyout {
				w.hideFlyout()
			}
		default:
			w.leaveFlyout()
			raise(hwnd)
		}
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// setView applies SetWindowView (and SetWindowMode) on the window thread.
func (w *webWindow) setView(v WindowView) {
	if v.Mode != "normal" && w.flyout { // the screen viewer needs the real window
		w.leaveFlyout()
		raise(w.hwnd)
	}
	switch v.Mode {
	case "full":
		w.enterFull()
	case "app":
		w.leaveFull()
		w.setTitle(v.Title)
		w.setApp(v.W, v.H)
	default: // normal, screen
		w.leaveFull()
		if w.app {
			w.app = false
			w.setTitle("")
			w.setMode(false) // back to the size before the viewer (screen re-enlarges it below)
		}
		w.setMode(v.Mode == "screen")
	}
}

func (w *webWindow) setTitle(t string) {
	if t == "" {
		t = winTitle
	}
	procSetWindowTextW.Call(w.hwnd, uintptr(unsafe.Pointer(wstr(t))))
}

// setApp sizes the page to cw×ch CSS px (scaled by the window's DPI), clamped to the work area and centred where
// the window is. The size before is kept for setMode(false). A maximised window is left alone.
func (w *webWindow) setApp(cw, ch int) {
	w.app = true
	if zoomed, _, _ := procIsZoomed.Call(w.hwnd); zoomed != 0 || cw <= 0 || ch <= 0 {
		return
	}
	var cur rect
	if ok, _, _ := procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&cur))); ok == 0 {
		return
	}
	mon, _, _ := procMonitorFromWindow.Call(w.hwnd, 2) // MONITOR_DEFAULTTONEAREST
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); mon == 0 || ok == 0 {
		return
	}
	wk := mi.Work
	ww, wh := outerSize(int32(min(cw, 1<<15)), int32(min(ch, 1<<15)), dpiForWindow(w.hwnd))
	ww, wh = min(ww, wk.Right-wk.Left), min(wh, wk.Bottom-wk.Top)
	x, y := clampInto((cur.Left+cur.Right-ww)/2, (cur.Top+cur.Bottom-wh)/2, ww, wh, wk)
	if w.normal == nil {
		w.normal = &cur
	}
	procSetWindowPos.Call(w.hwnd, 0, uintptr(x), uintptr(y), uintptr(ww), uintptr(wh), swpNoZOrder|swpNoActivate)
}

// enterFull makes the window borderless over its whole monitor, taskbar included.
func (w *webWindow) enterFull() {
	if w.full == nil {
		f := &fullState{}
		f.place.Length = uint32(unsafe.Sizeof(f.place))
		if ok, _, _ := procGetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&f.place))); ok == 0 {
			return
		}
		f.style, _, _ = procGetWindowLongPtrW.Call(w.hwnd, gwlStyle)
		f.ex, _, _ = procGetWindowLongPtrW.Call(w.hwnd, gwlExStyle)
		w.full = f
		procSetWindowLongPtrW.Call(w.hwnd, gwlStyle, f.style&^(wsOverlappedWindow|wsMaximize|wsMinimize)|wsPopup|wsVisible)
		w.corners(1) // DWMWCP_DONOTROUND
		if procDwmSetWindowAttribute.Find() == nil {
			none := uint32(dwmColorNone)
			procDwmSetWindowAttribute.Call(w.hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&none)), 4)
		}
	}
	w.fillMonitor()
}

// fillMonitor covers the monitor the full window is on (again after a DPI or display change).
func (w *webWindow) fillMonitor() {
	if ic, _, _ := procIsIconic.Call(w.hwnd); ic != 0 {
		return
	}
	mon, _, _ := procMonitorFromWindow.Call(w.hwnd, 2) // MONITOR_DEFAULTTONEAREST
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); mon == 0 || ok == 0 {
		return
	}
	m := mi.Monitor
	procSetWindowPos.Call(w.hwnd, 0, uintptr(m.Left), uintptr(m.Top), uintptr(m.Right-m.Left), uintptr(m.Bottom-m.Top),
		swpFrameChanged|swpShowWindow) // 0 = HWND_TOP
}

// leaveFull puts back the style, frame and placement full mode replaced.
func (w *webWindow) leaveFull() {
	f := w.full
	if f == nil {
		return
	}
	w.full = nil
	if w.flyout { // the flyout replaced the style already
		return
	}
	procSetWindowLongPtrW.Call(w.hwnd, gwlStyle, f.style&^(wsMaximize|wsMinimize)) // SetWindowPlacement re-maximises
	procSetWindowLongPtrW.Call(w.hwnd, gwlExStyle, f.ex)
	w.corners(0) // DWMWCP_DEFAULT
	darkTitleBar(w.hwnd)
	procSetWindowPos.Call(w.hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
	p := f.place
	if p.ShowCmd != swShowMaximized {
		p.ShowCmd = swShowNormal
	}
	procSetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&p)))
}

// setMode applies SetWindowMode on the window thread. A maximised window is left alone.
func (w *webWindow) setMode(screen bool) {
	zoomed, _, _ := procIsZoomed.Call(w.hwnd)
	if !screen {
		if r := w.normal; r != nil && zoomed == 0 {
			procSetWindowPos.Call(w.hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		}
		w.normal = nil
		return
	}
	if w.normal != nil || zoomed != 0 {
		return
	}
	var cur rect
	if ok, _, _ := procGetWindowRect.Call(w.hwnd, uintptr(unsafe.Pointer(&cur))); ok == 0 {
		return
	}
	mon, _, _ := procMonitorFromWindow.Call(w.hwnd, 2) // MONITOR_DEFAULTTONEAREST
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); mon == 0 || ok == 0 {
		return
	}
	wk := mi.Work
	cw, ch := cur.Right-cur.Left, cur.Bottom-cur.Top
	ww, wh := max(cw, (wk.Right-wk.Left)*screenPct/100), max(ch, (wk.Bottom-wk.Top)*screenPct/100)
	ww, wh = min(ww, wk.Right-wk.Left), min(wh, wk.Bottom-wk.Top)
	if ww == cw && wh == ch {
		return
	}
	w.normal = &cur
	x, y := wk.Left+(wk.Right-wk.Left-ww)/2, wk.Top+(wk.Bottom-wk.Top-wh)/2
	procSetWindowPos.Call(w.hwnd, 0, uintptr(x), uintptr(y), uintptr(ww), uintptr(wh), swpNoZOrder|swpNoActivate)
}

// showFlyout turns the window into the tray flyout (if it isn't yet) and shows it docked above the taskbar, on top
// and focused.
func (w *webWindow) showFlyout() {
	if !w.flyout {
		w.leaveFull()
		wp := windowPlacement{}
		wp.Length = uint32(unsafe.Sizeof(wp))
		if ok, _, _ := procGetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&wp))); ok != 0 {
			w.place = &wp
		}
		w.flyout = true
		procShowWindow.Call(w.hwnd, swHide)
		ex, _, _ := procGetWindowLongPtrW.Call(w.hwnd, gwlExStyle)
		procSetWindowLongPtrW.Call(w.hwnd, gwlExStyle, ex|wsExToolWindow) // no taskbar button, not in Alt+Tab
		procSetWindowLongPtrW.Call(w.hwnd, gwlStyle, wsPopup)
		w.corners(2) // DWMWCP_ROUND
	}
	procKillTimer.Call(w.hwnd, idFlyIdle)
	r := w.placeFlyout(true)
	procSetForegroundWindow.Call(w.hwnd)
	if w.c != nil && !w.embedding {
		w.c.Show()
		w.c.Focus()
	}
	win.Lock()
	win.flyMode, win.flyShow, win.flyRect = true, true, r
	win.Unlock()
	popupNudge()
}

// placeFlyout docks the flyout at the corner of the monitor under the mouse (where the tray was clicked) next to
// the taskbar, whichever edge it is on, and returns its rect.
func (w *webWindow) placeFlyout(show bool) rect {
	work, mon, dpi := monitorAtCursor()
	m := scaleDPI(flyMargin, dpi)
	ww, wh := min(scaleDPI(flyW, dpi), work.Right-work.Left-2*m), min(scaleDPI(flyH, dpi), work.Bottom-work.Top-2*m)
	x, y := work.Right-ww-m, work.Bottom-wh-m
	if work.Left > mon.Left { // taskbar on the left
		x = work.Left + m
	}
	if work.Top > mon.Top { // taskbar at the top
		y = work.Top + m
	}
	flags := uintptr(swpFrameChanged)
	if show {
		flags |= swpShowWindow
	}
	procSetWindowPos.Call(w.hwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(ww), uintptr(wh), flags)
	return rect{x, y, x + ww, y + wh}
}

// hideFlyout hides the flyout and closes it after a while unless it shows again.
func (w *webWindow) hideFlyout() {
	if vis, _, _ := procIsWindowVisible.Call(w.hwnd); vis == 0 {
		return
	}
	procShowWindow.Call(w.hwnd, swHide)
	if w.c != nil && !w.embedding {
		w.c.Hide() // the page pauses like a minimised window
	}
	procSetTimer.Call(w.hwnd, idFlyIdle, flyIdle, 0)
	win.Lock()
	win.flyShow, win.flyHid = false, time.Now()
	win.Unlock()
	popupNudge()
}

// leaveFlyout turns the flyout back into the normal window where it was before (not shown yet).
func (w *webWindow) leaveFlyout() {
	if !w.flyout {
		return
	}
	w.flyout = false
	procKillTimer.Call(w.hwnd, idFlyIdle)
	procShowWindow.Call(w.hwnd, swHide)
	ex, _, _ := procGetWindowLongPtrW.Call(w.hwnd, gwlExStyle)
	procSetWindowLongPtrW.Call(w.hwnd, gwlExStyle, ex&^wsExToolWindow)
	procSetWindowLongPtrW.Call(w.hwnd, gwlStyle, wsOverlappedWindow)
	w.corners(0) // DWMWCP_DEFAULT
	procSetWindowPos.Call(w.hwnd, hwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpFrameChanged)
	if p := w.place; p != nil {
		if p.ShowCmd != swShowMaximized {
			p.ShowCmd = swShowNormal
		}
		procSetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(p)))
	}
	if w.c != nil && !w.embedding {
		w.c.Show()
	}
	win.Lock()
	fly := win.flyShow
	win.flyMode, win.flyShow = false, false
	win.Unlock()
	if fly {
		popupNudge()
	}
}

func (w *webWindow) corners(pref uint32) {
	if procDwmSetWindowAttribute.Find() == nil {
		procDwmSetWindowAttribute.Call(w.hwnd, 33, uintptr(unsafe.Pointer(&pref)), 4) // DWMWA_WINDOW_CORNER_PREFERENCE
	}
}

// raise restores and activates the window. The topmost toggle lifts it above other windows even when
// Windows refuses the foreground change.
func raise(hwnd uintptr) {
	if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}
	procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize)
	if !keptOnTop(hwnd) { // a window kept on top (ontop_windows.go) stays there
		procSetWindowPos.Call(hwnd, hwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize)
	}
	procSetForegroundWindow.Call(hwnd)
}

func darkTitleBar(hwnd uintptr) {
	if procDwmSetWindowAttribute.Find() != nil {
		return
	}
	set := func(attr uintptr, v uint32) uintptr {
		r, _, _ := procDwmSetWindowAttribute.Call(hwnd, attr, uintptr(unsafe.Pointer(&v)), 4)
		return r
	}
	if set(20, 1) != 0 { // DWMWA_USE_IMMERSIVE_DARK_MODE
		set(19, 1) // same attribute before Windows 10 20H1
	}
	set(35, bgColorRef)   // DWMWA_CAPTION_COLOR (Windows 11): title bar = canvas
	set(34, lineColorRef) // DWMWA_BORDER_COLOR (Windows 11): hairline border
}

// setIcons loads the exe's icon (go-winres group "APP", else id 1) at the sizes for dpi — or, while the tray icon
// is the battery ring (docs/SYNC.md 2e), draws that ring, so the taskbar button shows it too.
func (w *webWindow) setIcons(dpi uint32) {
	sizes := [2][2]int32{{metric(smCxSmIcon, dpi), metric(smCySmIcon, dpi)}, {metric(smCxIcon, dpi), metric(smCyIcon, dpi)}}
	for i, sz := range sizes {
		h := ringWindowIcon(sz[0])
		if h == 0 {
			h = loadAppIcon(sz[0], sz[1])
		}
		if h == 0 {
			continue
		}
		procSendMessageW.Call(w.hwnd, wmSetIcon, uintptr(i), h) // i: ICON_SMALL=0, ICON_BIG=1
		if w.icons[i] != 0 {
			procDestroyIcon.Call(w.icons[i])
		}
		w.icons[i] = h
	}
}

func loadAppIcon(cx, cy int32) uintptr {
	inst := uintptr(moduleHandle())
	name := wstr("APP")
	if h, _, _ := procLoadImageW.Call(inst, uintptr(unsafe.Pointer(name)), imageIcon, uintptr(cx), uintptr(cy), 0); h != 0 {
		return h
	}
	h, _, _ := procLoadImageW.Call(inst, 1, imageIcon, uintptr(cx), uintptr(cy), 0) // MAKEINTRESOURCE(1)
	return h
}

func metric(index uintptr, dpi uint32) int32 {
	if procGetSystemMetricsForDpi.Find() == nil {
		r, _, _ := procGetSystemMetricsForDpi.Call(index, uintptr(dpi))
		return int32(r)
	}
	r, _, _ := procGetSystemMetrics.Call(index)
	return int32(r)
}

func dpiForWindow(hwnd uintptr) uint32 {
	if procGetDpiForWindow.Find() == nil {
		if r, _, _ := procGetDpiForWindow.Call(hwnd); r != 0 {
			return uint32(r)
		}
	}
	return 96
}

// cursorMonitor returns the work area and DPI of the monitor under the mouse (where the tray was clicked).
func cursorMonitor() (rect, uint32) {
	work, _, dpi := monitorAtCursor()
	return work, dpi
}

// monitorAtCursor returns the work area, bounds and DPI of the monitor under the mouse.
func monitorAtCursor() (work, bounds rect, dpi uint32) {
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	r := rect{pt.X, pt.Y, pt.X + 1, pt.Y + 1}
	mon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), 1) // MONITOR_DEFAULTTOPRIMARY
	work, dpi = rect{0, 0, 1280, 800}, 96
	bounds = work
	if mon == 0 {
		return work, bounds, dpi
	}
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
		work, bounds = mi.Work, mi.Monitor
	}
	if procGetDpiForMonitor.Find() == nil {
		var dx, dy uint32
		if hr, _, _ := procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx != 0 {
			dpi = dx // MDT_EFFECTIVE_DPI
		}
	}
	return work, bounds, dpi
}

// outerSize converts a client size in logical px to the window size at dpi (frame included).
func outerSize(cw, ch int32, dpi uint32) (int32, int32) {
	r := rect{0, 0, scaleDPI(cw, dpi), scaleDPI(ch, dpi)}
	if procAdjustWindowRectExForDpi.Find() == nil {
		procAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0, 0, uintptr(dpi))
	} else {
		procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), wsOverlappedWindow, 0, 0)
	}
	return r.Right - r.Left, r.Bottom - r.Top
}

func scaleDPI(v int32, dpi uint32) int32 { return int32((int64(v)*int64(dpi) + 48) / 96) }

// openAppWindow is the fallback without WebView2: an Edge app window, else the default browser.
func openAppWindow(url string) {
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		base := os.Getenv(env)
		if base == "" {
			continue
		}
		msedge := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
		if !isFile(msedge) {
			continue
		}
		cmd := exec.Command(msedge, "--app="+url, "--window-size=440,760", "--no-first-run",
			"--no-default-browser-check", "--user-data-dir="+filepath.Join(DataDir(), "edge"))
		if err := cmd.Start(); err == nil {
			cmd.Process.Release()
			return
		}
	}
	if err := OpenBrowser(url); err != nil {
		log.Printf("window: couldn't open the browser either") // the error would carry the launch URL
	}
}
