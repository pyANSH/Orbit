// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"log"
	"path/filepath"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"orbit/internal/webview2/edge"
	"orbit/internal/webview2/loader"
)

// Phone app windows on Windows (appwin.go, PROTOCOL 20.6): each one a WebView2 window like the pop-out
// (popout_windows.go) on a thread of its own, with the same profile (so the same cookies), the same navigation guards
// and the same teardown (the controller is closed before the window goes). It has a taskbar button of its own with
// the app's title and icon, keeps its shape while an edge or corner is dragged once the page locked it (WM_SIZING),
// and its size and place are remembered per phone and app (DataDir\app-windows.json) when a move or resize ends and
// when it closes.
//
// Maximised or snapped, Windows sets the size itself (no WM_SIZING): the page letterboxes the picture then. Restored
// from maximised it gets its shape back (a lock set meanwhile applies then); snapped, it keeps the snapped size until
// an edge is dragged.

const (
	appClass       = "OrbitAppWindow"
	appTitle       = "Orbithread"
	wmAppWinOps    = 0x8000 + 40 // WM_APP+40: apply the window's queued AppWindowOps
	wmSizing       = 0x0214
	wmExitSizeMove = 0x0232
	appCascade     = 32 // logical px between windows opened one after another
	appGrab        = 32 // logical px of a remembered window's title bar that must show on a screen
	appOpsMax      = 64 // ops queued for a window that hasn't taken them yet; more are dropped
	appKeepViews   = 16 // closed windows' controllers kept reachable (see appKeep)
	sizeRestored   = 0  // WM_SIZE wParam SIZE_RESTORED
	sizeMaximized  = 2  // SIZE_MAXIMIZED
	monitorNearest = 2  // MONITOR_DEFAULTTONEAREST
)

// appWin is one app window. The fields above the line are shared (under appWins), the rest is its thread's.
type appWin struct {
	id, device, pkg string
	hwnd            uintptr // 0 while being created and after it was destroyed
	ops             []AppWindowOp
	closeWanted     bool // a close arrived before the window existed
	// ----
	self      uintptr // the window (also while appWins doesn't know it yet)
	view      *edge.Chromium
	embedding bool // WebView2 still starting
	closeReq  bool // the window was closed while WebView2 started
	icons     [2]uintptr
	png       []byte    // the app's icon, nil = Orbit's
	shape     *AppShape // the shape lock, nil = none
	top       bool
	zoomed    bool    // maximised
	normal    appRect // its rect the last time it was neither minimised nor maximised
	normalDPI uint32
}

var appWins struct {
	sync.Mutex
	byID   map[string]*appWin
	byHwnd map[uintptr]*appWin
}

// appKeep keeps the last controllers reachable after their windows closed: native code held pointers into them (the
// popKeep hazard, popout_windows.go). A ring, so it never grows.
var appKeep struct {
	sync.Mutex
	views [appKeepViews]*edge.Chromium
	next  int
}

// AppWindowsNative: app windows open natively here (WebView2 is installed).
func AppWindowsNative() bool {
	v, err := loader.GetInstalledVersion()
	return err == nil && v != ""
}

// OpenAppWindow opens a phone app window at a.URL on a thread of its own. Non-blocking; false without WebView2 (the
// page then shows the app in the Orbit window).
func OpenAppWindow(a AppWindow) bool {
	if !AppWindowsNative() {
		return false
	}
	w := &appWin{id: a.Win, device: a.Device, pkg: a.Pkg, png: a.Icon}
	appWins.Lock()
	if appWins.byID == nil {
		appWins.byID, appWins.byHwnd = map[string]*appWin{}, map[uintptr]*appWin{}
	}
	if appWins.byID[a.Win] != nil {
		appWins.Unlock()
		return true
	}
	appWins.byID[a.Win] = w
	n := len(appWins.byID) - 1
	appWins.Unlock()
	go appThread(w, a, n)
	return true
}

// SetAppWindow queues op for the window win; false when it isn't open (any more). Non-blocking.
func SetAppWindow(win string, op AppWindowOp) bool {
	appWins.Lock()
	defer appWins.Unlock()
	w := appWins.byID[win]
	if w == nil {
		return false
	}
	if op.Close {
		w.closeWanted = true
	}
	if len(w.ops) < appOpsMax || op.Close {
		w.ops = append(w.ops, op)
	}
	if w.hwnd != 0 {
		procPostMessageW.Call(w.hwnd, wmAppWinOps, 0, 0)
	}
	return true
}

func appWinOf(hwnd uintptr) *appWin {
	appWins.Lock()
	defer appWins.Unlock()
	return appWins.byHwnd[hwnd]
}

func appThread(w *appWin, a AppWindow, n int) {
	runtime.LockOSThread() // never unlocked: the thread (with its COM apartment) ends with this goroutine
	comErr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	runAppWindow(w, a, n)
	appWins.Lock()
	if appWins.byID[w.id] == w {
		delete(appWins.byID, w.id)
	}
	if w.hwnd != 0 {
		delete(appWins.byHwnd, w.hwnd)
		w.hwnd = 0
	}
	appWins.Unlock()
	if comErr == nil {
		windows.CoUninitialize()
	}
	appWindowGone(w.id)
}

var registerAppClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	brush, _, _ := procCreateSolidBrush.Call(bgColorRef)
	wc := wndClassEx{
		WndProc:    windows.NewCallback(appProc),
		Instance:   moduleHandle(),
		Cursor:     windows.Handle(cursor),
		Background: windows.Handle(brush),
		ClassName:  wstr(appClass),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return e
	}
	return nil
})

// runAppWindow shows the window and returns when it is closed. n: app windows already open (for the cascade).
func runAppWindow(w *appWin, a AppWindow, n int) {
	w.embedding = true
	defer func() {
		if r := recover(); r != nil { // go-webview2 dereferences nil if creation is interrupted
			log.Printf("app window: webview2: %v", r)
			if w.self != 0 {
				w.view = nil
				procDestroyWindow.Call(w.self)
				messageLoop()
			}
		}
		if w.view != nil {
			closeController(w.view)
			w.view = nil
		}
		w.freeIcons()
		w.self = 0
	}()
	if err := registerAppClass(); err != nil {
		log.Printf("app window: RegisterClassEx: %v", err)
		return
	}
	title := a.Title
	if title == "" {
		title = appTitle
	}
	x, y, ww, wh, cssW, cssH := appPlacement(a, n)
	hwnd, _, e := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(wstr(appClass))), uintptr(unsafe.Pointer(wstr(title))),
		wsOverlappedWindow, uintptr(x), uintptr(y), uintptr(ww), uintptr(wh), 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		log.Printf("app window: CreateWindowEx: %v", e)
		return
	}
	w.self = hwnd
	appWins.Lock()
	w.hwnd = hwnd
	appWins.byHwnd[hwnd] = w
	closing := w.closeWanted
	appWins.Unlock()
	dpi := dpiForWindow(hwnd)
	work, _ := monitorWorkDPI(monitorOf(hwnd))
	if nw, nh := appOuter(cssW, cssH, dpi, work); nw != ww || nh != wh { // it landed on a monitor with another scale
		nx, ny := clampInto(x, y, nw, nh, work)
		procSetWindowPos.Call(hwnd, 0, uintptr(nx), uintptr(ny), uintptr(nw), uintptr(nh), swpNoZOrder|swpNoActivate)
	}
	darkTitleBar(hwnd)
	w.setIcons(dpi)
	if closing {
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return
	}
	procShowWindow.Call(hwnd, swShowNormal)
	procUpdateWindow.Call(hwnd)
	raise(hwnd)
	w.recordNormal(hwnd)

	webView2Env()                    // once: another window's thread may be creating its WebView2 right now
	navOrigin.Store(originOf(a.URL)) // the dashboard's origin (the same as the Orbit window's)
	c := edge.NewChromium()
	c.DataPath = filepath.Join(DataDir(), "WebView2")
	w.view = c
	appKeep.Lock()
	appKeep.views[appKeep.next] = c
	appKeep.next = (appKeep.next + 1) % appKeepViews
	appKeep.Unlock()
	if !c.Embed(hwnd) {
		w.view = nil
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return
	}
	w.embedding = false
	if w.closeReq {
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	} else {
		guardWebView(c)
		c.Resize()
		c.Navigate(a.URL)
		c.Focus()
	}
	procPostMessageW.Call(hwnd, wmAppWinOps, 0, 0) // what arrived while it was created
	messageLoop()
}

// appPlacement is where a new window goes and its client size (CSS px): where it was last time if that still shows
// on a screen, else centred (cascaded after the first) on the monitor the Orbit window is on; made smaller, same
// shape, to fit that monitor's work area.
func appPlacement(a AppWindow, n int) (x, y, ww, wh int32, cssW, cssH int) {
	cssW, cssH = a.W, a.H
	if cssW <= 0 || cssH <= 0 {
		cssW, cssH = appDefW, appDefH
	}
	work, dpi := monitorWorkDPI(orbitMonitor())
	if p, ok := loadAppPlace(a.Device, a.Pkg); ok {
		pt := rect{p.X, p.Y, p.X + 1, p.Y + 1}
		mon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&pt)), monitorNearest)
		pwork, pdpi := monitorWorkDPI(mon)
		pw, ph := appOuter(p.W, p.H, pdpi, pwork)
		if placeVisible(appRect{p.X, p.Y, p.X + pw, p.Y + ph}, toAppRect(pwork), appPx(appGrab, pdpi)) {
			x, y := clampInto(p.X, p.Y, pw, ph, pwork)
			return x, y, pw, ph, p.W, p.H
		}
	}
	ww, wh = appOuter(cssW, cssH, dpi, work)
	off := appPx(appCascade, dpi) * int32(n%8)
	x, y = clampInto(work.Left+(work.Right-work.Left-ww)/2+off, work.Top+(work.Bottom-work.Top-wh)/2+off, ww, wh, work)
	return x, y, ww, wh, cssW, cssH
}

// appOuter is the window size for a cssW×cssH client at dpi, made smaller (same proportions) to fit work.
func appOuter(cssW, cssH int, dpi uint32, work rect) (int32, int32) {
	fw, fh := outerSize(0, 0, dpi)
	cw, ch := fitClient(appPx(cssW, dpi), appPx(cssH, dpi), appPx(appMinW, dpi), appPx(appMinH, dpi),
		work.Right-work.Left-fw, work.Bottom-work.Top-fh)
	return cw + fw, ch + fh
}

// orbitMonitor is the monitor the Orbit window is on, else the one under the mouse.
func orbitMonitor() uintptr {
	win.Lock()
	h, fly := win.hwnd, win.flyMode
	win.Unlock()
	if h != 0 && !fly {
		if mon := monitorOf(h); mon != 0 {
			return mon
		}
	}
	return cursorMonitorHandle()
}

func monitorOf(hwnd uintptr) uintptr {
	mon, _, _ := procMonitorFromWindow.Call(hwnd, monitorNearest)
	return mon
}

// frameOf is the window's frame: its size minus its client area's (px).
func frameOf(hwnd uintptr) (int32, int32) {
	var wr, cr rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	return (wr.Right - wr.Left) - (cr.Right - cr.Left), (wr.Bottom - wr.Top) - (cr.Bottom - cr.Top)
}

func appProc(hwnd, msg, wp, lp uintptr) uintptr {
	w := appWinOf(hwnd)
	if w == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	switch msg {
	case wmSize:
		if w.view != nil {
			w.view.Resize()
		}
		switch wp {
		case sizeMaximized:
			w.zoomed = true
		case sizeRestored:
			if w.zoomed { // back from maximised: the shape locked meanwhile applies now
				w.zoomed = false
				w.fitShape(hwnd)
			}
			w.recordNormal(hwnd)
		}
		return 0
	case wmMove:
		if w.view != nil {
			w.view.NotifyParentWindowPositionChanged()
		}
		w.recordNormal(hwnd)
	case wmMoving:
		if w.view != nil {
			w.view.NotifyParentWindowPositionChanged()
		}
	case wmExitSizeMove: // a move or resize ended: remembered now too, in case Orbit quits with the window open
		w.recordNormal(hwnd)
		w.remember()
	case wmActivate:
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		if wp&0xFFFF != 0 && w.view != nil && !w.embedding {
			w.view.Focus() // keyboard goes to the page after Alt+Tab
		}
		return r
	case wmGetMinMaxInfo:
		mmi := *(**minMaxInfo)(unsafe.Pointer(&lp))
		mmi.MinTrackSize.X, mmi.MinTrackSize.Y = outerSize(appMinW, appMinH, dpiForWindow(hwnd))
		return 0
	case wmSizing:
		if w.shape == nil {
			break
		}
		r := *(**rect)(unsafe.Pointer(&lp)) // the rect the drag proposes, changed in place
		dpi := dpiForWindow(hwnd)
		fw, fh := frameOf(hwnd)
		*r = fromAppRect(lockSizing(toAppRect(*r), int(wp), fw, fh, *w.shape, dpi, appPx(appMinW, dpi), appPx(appMinH, dpi)))
		return 1
	case wmDpiChanged:
		dpi := uint32(wp & 0xFFFF)
		r := *(**rect)(unsafe.Pointer(&lp)) // suggested rect for the new monitor (scaled with it: the cursor stays on the frame)
		nr := toAppRect(*r)
		if w.shape != nil { // the frame doesn't scale like the client: the width leads, the height follows the shape
			fw, fh := outerSize(0, 0, dpi)
			nr = lockSizing(nr, sizeRight, fw, fh, *w.shape, dpi, appPx(appMinW, dpi), appPx(appMinH, dpi))
		}
		procSetWindowPos.Call(hwnd, 0, uintptr(nr.L), uintptr(nr.T), uintptr(nr.R-nr.L), uintptr(nr.B-nr.T), swpNoZOrder|swpNoActivate)
		w.setIcons(dpi)
		return 0
	case wmClose:
		if w.embedding { // WebView2 still starting: hide now, close once it is up
			procShowWindow.Call(hwnd, swHide)
			w.closeReq = true
			return 0
		}
		w.remember()
		if w.view != nil {
			closeController(w.view) // free WebView2 (the page and its stream end) before the window goes
			w.view = nil
		}
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		appWins.Lock()
		if w.hwnd == hwnd {
			delete(appWins.byHwnd, hwnd)
			w.hwnd = 0
		}
		if appWins.byID[w.id] == w { // gone for SetAppWindow at once: a reopen makes a new window
			delete(appWins.byID, w.id)
		}
		appWins.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	case wmAppWinOps:
		appWins.Lock()
		ops := w.ops
		w.ops = nil
		appWins.Unlock()
		for _, op := range ops {
			w.apply(hwnd, op)
		}
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// apply carries out one AppWindowOp (window thread).
func (w *appWin) apply(hwnd uintptr, op AppWindowOp) {
	if op.Title != nil {
		t := *op.Title
		if t == "" {
			t = appTitle
		}
		procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(wstr(t))))
	}
	if op.Top != nil {
		w.top = *op.Top
		w.applyTop(hwnd)
	}
	if op.Lock {
		w.shape = nil
		if op.Shape != nil && op.Shape.W > 0 && op.Shape.H > 0 {
			s := *op.Shape
			w.shape = &s
			w.fitShape(hwnd)
		}
	}
	if op.Size[0] > 0 && op.Size[1] > 0 {
		w.setClient(hwnd, op.Size[0], op.Size[1])
	}
	if op.Raise {
		raise(hwnd) // restores a minimised window
		w.applyTop(hwnd)
	}
	if op.Close {
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}

func (w *appWin) applyTop(hwnd uintptr) {
	after := hwndNoTopmost
	if w.top {
		after = hwndTopmost
	}
	procSetWindowPos.Call(hwnd, after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

// fitShape resizes the window to its shape now, keeping the client's height where it can and its top-left corner,
// within its monitor's work area. A minimised or maximised window is left alone (the page letterboxes).
func (w *appWin) fitShape(hwnd uintptr) {
	if w.shape == nil || iconicOrZoomed(hwnd) {
		return
	}
	var wr, cr rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	work, _ := monitorWorkDPI(monitorOf(hwnd))
	dpi := dpiForWindow(hwnd)
	fw, fh := frameOf(hwnd)
	cw, ch := shapeClient(cr.Bottom-cr.Top, *w.shape, dpi, appPx(appMinW, dpi), appPx(appMinH, dpi),
		work.Right-work.Left-fw, work.Bottom-work.Top-fh)
	if cw == cr.Right-cr.Left && ch == cr.Bottom-cr.Top {
		return
	}
	x, y := clampInto(wr.Left, wr.Top, cw+fw, ch+fh, work)
	procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(cw+fw), uintptr(ch+fh), swpNoZOrder|swpNoActivate)
}

// setClient sets the client area to cssW×cssH CSS px (smaller, same proportions, to fit the work area), keeping
// the top-left corner on the monitor. A maximised window is restored first.
func (w *appWin) setClient(hwnd uintptr, cssW, cssH int) {
	if iconicOrZoomed(hwnd) {
		procShowWindow.Call(hwnd, swRestore)
	}
	var wr rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	work, _ := monitorWorkDPI(monitorOf(hwnd))
	dpi := dpiForWindow(hwnd)
	fw, fh := frameOf(hwnd)
	cw, ch := fitClient(appPx(min(cssW, 1<<15), dpi), appPx(min(cssH, 1<<15), dpi), appPx(appMinW, dpi), appPx(appMinH, dpi),
		work.Right-work.Left-fw, work.Bottom-work.Top-fh)
	x, y := clampInto(wr.Left, wr.Top, cw+fw, ch+fh, work)
	procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(cw+fw), uintptr(ch+fh), swpNoZOrder|swpNoActivate)
}

func toAppRect(r rect) appRect   { return appRect{r.Left, r.Top, r.Right, r.Bottom} }
func fromAppRect(r appRect) rect { return rect{r.L, r.T, r.R, r.B} }

func iconicOrZoomed(hwnd uintptr) bool {
	ic, _, _ := procIsIconic.Call(hwnd)
	zo, _, _ := procIsZoomed.Call(hwnd)
	return ic != 0 || zo != 0
}

// recordNormal notes the window's rect while it is neither minimised nor maximised (what is remembered).
func (w *appWin) recordNormal(hwnd uintptr) {
	if iconicOrZoomed(hwnd) {
		return
	}
	var r rect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok != 0 && r.Right > r.Left {
		w.normal, w.normalDPI = toAppRect(r), dpiForWindow(hwnd)
	}
}

// remember saves the window's last normal size and place for its phone and app.
func (w *appWin) remember() {
	r, dpi := w.normal, w.normalDPI
	if r.R <= r.L || dpi == 0 {
		return
	}
	fw, fh := outerSize(0, 0, dpi)
	saveAppPlace(w.device, w.pkg, appPlace{X: r.L, Y: r.T, W: appCSS(r.R-r.L-fw, dpi), H: appCSS(r.B-r.T-fh, dpi)})
}

// setIcons sets the title bar and taskbar icons at dpi: the app's (from its PNG) or Orbit's.
func (w *appWin) setIcons(dpi uint32) {
	sizes := [2]int32{metric(smCxSmIcon, dpi), metric(smCxIcon, dpi)}
	for i, sz := range sizes {
		var h uintptr
		if px := iconPixels(w.png, int(sz)); px != nil {
			h = iconFromPixels(int(sz), px)
		}
		if h == 0 {
			h = loadAppIcon(sz, sz)
		}
		if h == 0 {
			continue
		}
		procSendMessageW.Call(w.self, wmSetIcon, uintptr(i), h) // i: ICON_SMALL=0, ICON_BIG=1
		if w.icons[i] != 0 {
			procDestroyIcon.Call(w.icons[i])
		}
		w.icons[i] = h
	}
}

func (w *appWin) freeIcons() {
	for i, h := range w.icons {
		if h != 0 {
			procDestroyIcon.Call(h)
		}
		w.icons[i] = 0
	}
}
