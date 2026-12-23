// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"log"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"orbit/internal/webview2/edge"
	"orbit/internal/webview2/loader"
)

// The quick launcher window on Windows (PROTOCOL 23.4, launcher.go): the dashboard's command palette in a WS_POPUP
// tool window (no taskbar button, not in Alt+Tab), topmost, with DWM's rounded corners, painted in the theme's
// background before WebView2's first frame. It is always activatable: it is a search box, the keyboard goes there.
// It runs on its own thread like the pop-out, with the same navigation
// guards, a WebView2 profile of its own (DataDir\WebView2-launcher: its own cookie jar, so the launcher's session
// never replaces the Orbit window's) and no browser keys (find, print, reload, zoom, devtools in release builds).
//
// The hotkey (hotkey_windows.go) calls OpenLauncher, which toggles: it shows the window centred near the top of the
// screen under the mouse, brings it to the front and moves the keyboard into the page; called again it hides. It
// hides itself when the focus goes elsewhere (like the tray flyout), on HideLauncher (Esc, after running something)
// and on Alt+F4. Hidden, the page stays loaded (the next open is instant, no navigation) with the controller
// invisible (the page sees visibilityState "hidden"); after LauncherIdle hidden, on FreeLauncher (the page's session
// is gone), or when its browser or renderer process fails, the window and its WebView2 are freed and the next open
// loads launch() afresh.
//
// HoldLauncher keeps it up while a Windows Hello prompt has the focus: losing the focus doesn't hide it, it drops out
// of the topmost band (so the prompt, which VerifyUser parents to it, is never behind it) and, released, it is
// topmost again and takes the focus back. A hold lapses after LauncherHoldMax.
//
// lnch.show is what the callers want; the window thread brings the window in line with it whenever it is told to
// (wmLauncher, launcherSync), so the latest OpenLauncher / HideLauncher wins however the messages interleave. The
// window only writes lnch.show itself when it hides on its own (focus lost, Alt+F4, a failed process).

const (
	launcherClass   = "OrbitLauncher"
	launcherTitle   = "Orbithread"
	wmLauncher      = 0x8000 + 24 // WM_APP+24: wParam launcherSync / launcherSize / launcherFailed / launcherHold / launcherReset
	launcherSync    = 0           // show or hide as lnch.show says
	launcherSize    = 1           // lnch.h changed
	launcherFailed  = 2           // the WebView2 browser or renderer process went: free it all
	launcherHold    = 3           // lnch.hold changed
	launcherReset   = 4           // FreeLauncher detached this window: hide and free it
	idLauncherIdle  = 1
	idLauncherFront = 2   // shortly after a re-show: did it really come to the front?
	idLauncherHold  = 3   // a hold lapses (LauncherHoldMax)
	launcherStartH  = 360 // logical px before the page reports its height: the field and a few rows
	launcherMargin  = 16  // logical px kept free below the window (and beside it on a narrow screen)

	launcherFrontCheck = 100 * time.Millisecond // a re-show not in front by then hides again (nothing would hide it)
	// After the window or its WebView2 couldn't be created, OpenLauncher reports false this long (the caller falls
	// back to the Orbit window's palette) before it tries again.
	launcherRetry = time.Minute

	launcherCornerRound = 2 // DWMWCP_ROUND
)

var procGetClientRect = user32.NewProc("GetClientRect")

// lnch is the cross-goroutine state of the launcher window.
var lnch struct {
	sync.Mutex
	running bool      // window thread alive
	hwnd    uintptr   // 0 while being created or after it was destroyed (freed)
	closing bool      // freed, thread still cleaning up
	again   bool      // OpenLauncher arrived while closing: open a fresh window afterwards
	url     string    // what the next window loads
	show    bool      // it should show
	lost    time.Time // when it last hid because the focus went elsewhere
	h       int       // the page's height, logical px (0 = not reported yet)
	failed  time.Time // when creating the window or its WebView2 last failed (zero after a success)
	hold    time.Time // HoldLauncher: held until then (zero = not held)
}

// lnchHotkey counts launcher hotkey presses being handled (SetLauncherHotkey wraps onPress, which calls OpenLauncher
// on the same goroutine): a hotkey press never moves the focus, so the tray-click grace in OpenLauncher is not for it.
var lnchHotkey atomic.Int32

// Launcher window-thread-only state.
var (
	lnchView      *edge.Chromium
	lnchKeep      *edge.Chromium // native code held pointers into it; keep it reachable until the next window
	lnchWnd       uintptr        // the window (for the ProcessFailed handler)
	lnchEmbedding bool           // WebView2 still starting
	lnchShown     bool           // the window is visible
	lnchShowing   bool           // launcherShow is placing and activating it: focus changes now are its own
	lnchHeld      bool           // the window is out of the topmost band for a hold (launcherHoldSync)
)

// OpenLauncher shows the launcher, or hides it when it shows. launch runs (under the launcher lock) only when the
// web view has to load: the first open and after it was freed. False without WebView2, and for launcherRetry after
// the window or its WebView2 couldn't be created (the caller falls back to the dashboard's palette). Non-blocking.
func OpenLauncher(launch func() string) bool {
	if v, err := loader.GetInstalledVersion(); err != nil || v == "" {
		return false
	}
	lnch.Lock()
	defer lnch.Unlock()
	switch {
	case lnch.show:
		lnch.show = false
		if lnch.hwnd != 0 {
			procPostMessageW.Call(lnch.hwnd, wmLauncher, launcherSync, 0)
		}
		return true
	case time.Since(lnch.lost) < flyToggle && lnchHotkey.Load() == 0: // the tray click whose focus change just hid it
		return true
	case !lnch.running && !lnch.failed.IsZero() && time.Since(lnch.failed) < launcherRetry:
		return false // it failed just now: the palette in the Orbit window instead of another empty box
	}
	lnch.show = true
	switch {
	case !lnch.running:
		lnch.url, lnch.hold = launch(), time.Time{} // a hold belongs to the page that asked for it
		lnch.running, lnch.closing, lnch.again = true, false, false
		go launcherThread()
	case lnch.closing:
		lnch.url, lnch.again, lnch.hold = launch(), true, time.Time{}
	case lnch.hwnd != 0:
		procPostMessageW.Call(lnch.hwnd, wmLauncher, launcherSync, 0)
	} // else being created: it reads lnch.show as soon as the window exists
	return true
}

// HideLauncher hides the launcher (Esc, after running something); a no-op when it is hidden. Non-blocking.
func HideLauncher() {
	lnch.Lock()
	defer lnch.Unlock()
	if !lnch.show {
		return
	}
	lnch.show = false
	if lnch.hwnd != 0 {
		procPostMessageW.Call(lnch.hwnd, wmLauncher, launcherSync, 0)
	}
}

// SizeLauncher sets the window's height to the page's content height h (CSS px, clamped to the launcher's limits);
// the top edge stays where it is. Non-blocking.
func SizeLauncher(h int) {
	lnch.Lock()
	defer lnch.Unlock()
	lnch.h = ClampLauncherH(h)
	if lnch.hwnd != 0 {
		procPostMessageW.Call(lnch.hwnd, wmLauncher, launcherSize, 0)
	}
}

// HoldLauncher keeps the launcher up while a Windows Hello prompt has the focus (on), or ends that (off: topmost
// again and in front if it still shows). A hold lapses after LauncherHoldMax. Non-blocking.
func HoldLauncher(on bool) {
	lnch.Lock()
	defer lnch.Unlock()
	if on {
		lnch.hold = time.Now().Add(LauncherHoldMax)
	} else {
		lnch.hold = time.Time{}
	}
	if lnch.hwnd != 0 {
		procPostMessageW.Call(lnch.hwnd, wmLauncher, launcherHold, 0)
	}
}

// launcherHeldLocked: a hold is on and hasn't lapsed. Caller holds lnch.
func launcherHeldLocked() bool { return !lnch.hold.IsZero() && time.Now().Before(lnch.hold) }

// launcherPromptOwner is the window a Windows Hello prompt should be parented to: the launcher while a hold is on and
// it shows (VerifyUser), else 0.
func launcherPromptOwner() uintptr {
	lnch.Lock()
	defer lnch.Unlock()
	if lnch.show && launcherHeldLocked() {
		return lnch.hwnd
	}
	return 0
}

// FreeLauncher hides the launcher and frees its window and WebView2 (the page's session is gone): the next
// OpenLauncher, even one right after this, loads launch() afresh. Non-blocking.
func FreeLauncher() {
	lnch.Lock()
	defer lnch.Unlock()
	lnch.show, lnch.hold = false, time.Time{}
	if lnch.hwnd != 0 { // detached now: OpenLauncher from here on waits for it to go, then opens a fresh window
		procPostMessageW.Call(lnch.hwnd, wmLauncher, launcherReset, 0)
		lnch.hwnd, lnch.closing = 0, true
	} // being created: it loads a fresh launch already (and stays hidden)
}

func launcherThread() {
	runtime.LockOSThread() // never unlocked: the thread (with its COM apartment) ends with this goroutine
	comErr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	for {
		lnch.Lock()
		url := lnch.url
		lnch.Unlock()
		runLauncher(url)
		lnch.Lock()
		lnch.hwnd, lnch.closing = 0, false
		if !lnch.again || !lnch.show { // toggled off again while the old window closed: no hidden new one
			lnch.running, lnch.show = false, false // nothing shows any more (also when creating it failed)
			lnch.Unlock()
			break
		}
		lnch.again = false
		lnch.Unlock()
	}
	if comErr == nil {
		windows.CoUninitialize()
	}
}

var registerLauncherClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	wc := wndClassEx{
		WndProc:   windows.NewCallback(launcherProc),
		Instance:  moduleHandle(),
		Cursor:    windows.Handle(cursor),
		ClassName: wstr(launcherClass), // no class brush: wmEraseBkgnd paints the theme's background
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return e
	}
	return nil
})

// runLauncher creates the launcher (shown at once if wanted: the theme's background until the page paints) and
// returns when it is freed.
func runLauncher(url string) {
	lnchEmbedding, lnchShown, lnchShowing, lnchHeld = true, false, false, false
	var hwnd uintptr
	defer func() {
		if r := recover(); r != nil { // go-webview2 dereferences nil if creation is interrupted
			log.Printf("launcher: webview2: %v", r)
			if lnchEmbedding {
				launcherBroke()
			}
			if hwnd != 0 {
				lnchView = nil
				procDestroyWindow.Call(hwnd)
				messageLoop()
			}
		}
		if lnchView != nil {
			closeController(lnchView)
			lnchView = nil
		}
		lnchWnd = 0
	}()
	if err := registerLauncherClass(); err != nil {
		log.Printf("launcher: RegisterClassEx: %v", err)
		launcherBroke()
		return
	}
	r := launcherRect(cursorMonitorHandle())
	hwnd, _, e := procCreateWindowExW.Call(wsExToolWindow|wsExTopmost,
		uintptr(unsafe.Pointer(wstr(launcherClass))), uintptr(unsafe.Pointer(wstr(launcherTitle))),
		wsPopup, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		log.Printf("launcher: CreateWindowEx: %v", e)
		launcherBroke()
		return
	}
	lnchWnd = hwnd
	if procDwmSetWindowAttribute.Find() == nil {
		pref := uint32(launcherCornerRound)
		procDwmSetWindowAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&pref)), 4) // DWMWA_WINDOW_CORNER_PREFERENCE
	}
	lnch.Lock()
	lnch.hwnd = hwnd
	lnch.Unlock()
	launcherHoldSync(hwnd, false) // a hold that came before the window
	launcherSyncNow(hwnd)         // the box shows while WebView2 starts (Embed pumps messages: toggles keep working)

	webView2Env()                  // once: the Orbit window's thread may be creating its WebView2 right now
	navOrigin.Store(originOf(url)) // the dashboard's origin (the same as the Orbit window's)
	c := edge.NewChromium()
	// Its own profile and WebView2 environment: its own cookie jar, so the launcher's session never replaces the
	// Orbit window's (PROTOCOL 23.4).
	c.DataPath = filepath.Join(DataDir(), "WebView2-launcher")
	lnchView, lnchKeep = c, c
	if !c.Embed(hwnd) {
		launcherBroke()
		lnchView = nil
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return
	}
	lnchEmbedding = false
	lnch.Lock()
	lnch.failed = time.Time{}
	detached := lnch.hwnd != hwnd // FreeLauncher while WebView2 started (launcherReset waited for it)
	lnch.Unlock()
	if detached {
		launcherDrop(hwnd)
		messageLoop()
		return
	}
	launcherBackground(c)
	guardWebView(c)
	launcherHarden(c)
	c.Resize()
	c.Navigate(url)
	switch {
	case !lnchShown: // toggled off while it was created: hidden and warm, freed after LauncherIdle like any hide
		c.Hide()
		procSetTimer.Call(hwnd, idLauncherIdle, uintptr(LauncherIdle/time.Millisecond), 0)
	case !launcherFront(hwnd): // the focus went elsewhere while WebView2 started
		launcherHide(hwnd)
		launcherLost()
	default:
		c.Show()
		c.Focus()
	}
	messageLoop()
}

// launcherHarden turns off what a search box has no use for, on top of guardWebView: the browser's own keys
// (find, print, reload, caret browsing; devtools stay off in release builds), zoom and swipe navigation.
func launcherHarden(c *edge.Chromium) {
	s, err := c.GetSettings()
	if err != nil {
		return
	}
	s.PutIsZoomControlEnabled(false)
	if runtimeMajor() >= 100 { // ICoreWebView2Settings3/5/6 through the merged vtable (see disableAutofill)
		s.PutAreBrowserAcceleratorKeysEnabled(debugWebView)
		s.PutIsPinchZoomEnabled(false)
		s.PutIsSwipeNavigationEnabled(false)
	}
	ctrl := c.GetController()
	if ctrl == nil {
		return
	}
	var wv unsafe.Pointer
	if hr := comCall(unsafe.Pointer(ctrl), slotControllerGetCoreWebView2, uintptr(unsafe.Pointer(&wv))); int32(hr) < 0 || wv == nil {
		return
	}
	defer release(wv)
	var token int64
	if hr := comCall(wv, slotAddProcessFailed, uintptr(unsafe.Pointer(launcherFailedHandler())), uintptr(unsafe.Pointer(&token))); int32(hr) < 0 {
		log.Printf("launcher: add_ProcessFailed failed: %#x", uint32(hr))
	}
}

const (
	slotAddProcessFailed         = 25 // ICoreWebView2::add_ProcessFailed
	slotProcessFailedArgsGetKind = 3  // ICoreWebView2ProcessFailedEventArgs::get_ProcessFailedKind
)

// launcherFailedHandler is the static ProcessFailed handler (reachable for as long as native code may call it).
var launcherFailedHandler = sync.OnceValue(func() *comHandler {
	qi := windows.NewCallback(func(this *comHandler, riid unsafe.Pointer, out *unsafe.Pointer) uintptr {
		*out = unsafe.Pointer(this)
		return 0
	})
	ref := windows.NewCallback(func(this *comHandler) uintptr { return 1 })
	return &comHandler{&comHandlerVtbl{qi, ref, ref, windows.NewCallback(onLauncherProcessFailed)}}
})

// onLauncherProcessFailed (window thread): the browser process exited, or the page's renderer exited or hangs. The
// window is freed (not from inside the handler: posted); the next open starts afresh.
func onLauncherProcessFailed(this *comHandler, sender, args unsafe.Pointer) uintptr {
	var kind int32
	comCall(args, slotProcessFailedArgsGetKind, uintptr(unsafe.Pointer(&kind)))
	switch kind {
	case 0, 1, 2: // BROWSER_PROCESS_EXITED, RENDER_PROCESS_EXITED, RENDER_PROCESS_UNRESPONSIVE
		log.Printf("launcher: webview2 process failed (kind %d)", kind)
		if lnchWnd != 0 {
			procPostMessageW.Call(lnchWnd, wmLauncher, launcherFailed, 0)
		}
	}
	return 0
}

// launcherBG is the theme's background (COLORREF): the dashboard's canvas.
func launcherBG() uint32 {
	if lightTheme() {
		return 0x00FAFAFA // #fafafa
	}
	return bgColorRef
}

// launcherBackground gives the web view the theme's background until the page paints (ICoreWebView2Controller2).
func launcherBackground(c *edge.Chromium) {
	ctrl := c.GetController()
	if ctrl == nil {
		return
	}
	if c2 := ctrl.GetICoreWebView2Controller2(); c2 != nil {
		bg := launcherBG()
		c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: uint8(bg), G: uint8(bg >> 8), B: uint8(bg >> 16)})
	}
}

// launcherSyncNow shows or hides the window as lnch.show says.
func launcherSyncNow(hwnd uintptr) {
	lnch.Lock()
	want := lnch.show
	lnch.Unlock()
	switch {
	case want && !lnchShown:
		launcherShow(hwnd)
	case !want && lnchShown:
		launcherHide(hwnd)
	}
}

// launcherShow places the window on the screen under the mouse, shows it over everything, brings it to the front
// (the hotkey's process may take the foreground; else the input-attach fallback) and moves the keyboard into the
// page, which sees visibilityState "visible" and gets the focus.
func launcherShow(hwnd uintptr) {
	lnchShowing = true
	defer func() { lnchShowing = false }()
	procKillTimer.Call(hwnd, idLauncherIdle)
	r := launcherRect(cursorMonitorHandle())
	live := lnchView != nil && !lnchEmbedding
	if live {
		launcherBackground(lnchView) // the theme may have changed while it was hidden
		lnchView.Show()
	}
	z := hwndTopmost
	if lnchHeld {
		z = hwndNoTopmost
	}
	procSetWindowPos.Call(hwnd, z, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpShowWindow)
	lnchShown = true
	launcherActivate(hwnd, live)
}

// launcherActivate brings the shown window to the front (the hotkey's process may take the foreground; else the
// input-attach fallback) and moves the keyboard into the page (live: its WebView2 is up).
func launcherActivate(hwnd uintptr, live bool) {
	if ok, _, _ := procSetForegroundWindow.Call(hwnd); ok == 0 || uintptr(windows.GetForegroundWindow()) != hwnd {
		forceForeground(hwnd)
	}
	if live {
		lnchView.Focus()
		// Windows may still refuse the foreground (a menu open in the front app, LockSetForegroundWindow, an elevated
		// front window): then the box would stay on top, unfocused, and never get WA_INACTIVE to hide it. Checked a
		// moment later (activation may land after this returns); runLauncher checks the first show after Embed.
		procSetTimer.Call(hwnd, idLauncherFront, uintptr(launcherFrontCheck/time.Millisecond), 0)
	}
}

// launcherHeld: a hold is on (HoldLauncher) and hasn't lapsed.
func launcherHeld() bool {
	lnch.Lock()
	defer lnch.Unlock()
	return launcherHeldLocked()
}

// launcherHoldSync applies lnch.hold: held, the window leaves the topmost band (a Hello prompt parented to it or not
// must not end up behind it) and a timer ends the hold when it lapses; released, it is topmost again and, if it
// still shows, takes the focus back — or hides, when the hold lapsed with another window in front.
func launcherHoldSync(hwnd uintptr, lapsed bool) {
	held := launcherHeld()
	if held == lnchHeld && !lapsed {
		return
	}
	lnchHeld = held
	procKillTimer.Call(hwnd, idLauncherHold)
	if held {
		procSetWindowPos.Call(hwnd, hwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		procSetTimer.Call(hwnd, idLauncherHold, uintptr(LauncherHoldMax/time.Millisecond)+50, 0)
		return
	}
	procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	switch {
	case !lnchShown || lnchEmbedding:
	case lapsed && !launcherFront(hwnd): // left alone with something else in front: hidden, as on losing the focus
		launcherHide(hwnd)
		launcherLost()
	default: // the prompt closed: back in front, the keyboard in the page
		lnchShowing = true
		launcherActivate(hwnd, lnchView != nil)
		lnchShowing = false
	}
}

// launcherHide hides the window (Windows activates the window that was in front before) and frees it after
// LauncherIdle unless it shows again. The page sees visibilityState "hidden".
func launcherHide(hwnd uintptr) {
	if !lnchShown {
		return
	}
	lnchShown = false
	procKillTimer.Call(hwnd, idLauncherFront)
	procShowWindow.Call(hwnd, swHide)
	if lnchView != nil && !lnchEmbedding {
		lnchView.Hide()
	}
	procSetTimer.Call(hwnd, idLauncherIdle, uintptr(LauncherIdle/time.Millisecond), 0)
}

// launcherLost records that the window hid by itself because the focus went elsewhere.
func launcherLost() {
	lnch.Lock()
	lnch.show, lnch.lost = false, time.Now()
	lnch.Unlock()
}

// launcherBroke records that the window or its WebView2 couldn't be created (see launcherRetry).
func launcherBroke() {
	lnch.Lock()
	lnch.failed = time.Now()
	lnch.Unlock()
}

// launcherFront reports whether the window (or a popup of its own, such as a select's list) is in front.
func launcherFront(hwnd uintptr) bool {
	fg := uintptr(windows.GetForegroundWindow())
	if fg == hwnd {
		return true
	}
	root, _, _ := procGetAncestor.Call(fg, gaRootOwner)
	return fg != 0 && root == hwnd
}

// launcherFree destroys the window and its WebView2 (the thread then ends, or opens a fresh one if OpenLauncher
// asked meanwhile). Unless force, it stays when a show is on its way.
func launcherFree(hwnd uintptr, force bool) {
	lnch.Lock()
	if lnch.show && !force {
		lnch.Unlock()
		return
	}
	lnch.show, lnch.hold = false, time.Time{}
	lnch.hwnd, lnch.closing = 0, true // OpenLauncher from now on opens a new window once this one is gone
	lnch.Unlock()
	launcherDrop(hwnd)
}

// launcherDrop destroys a window already detached from lnch (launcherFree, FreeLauncher) and its WebView2.
func launcherDrop(hwnd uintptr) {
	procKillTimer.Call(hwnd, idLauncherIdle)
	procKillTimer.Call(hwnd, idLauncherFront)
	procKillTimer.Call(hwnd, idLauncherHold)
	if lnchView != nil {
		closeController(lnchView) // free WebView2 before the window goes
		lnchView = nil
	}
	lnchShown, lnchHeld = false, false
	procDestroyWindow.Call(hwnd)
}

// launcherRect is where the launcher goes on monitor mon: LauncherW wide (narrower on a narrow screen), centred,
// its top LauncherTop down the work area, as high as the page last asked for (launcherStartH before), never past the
// bottom of the work area.
func launcherRect(mon uintptr) rect {
	work, dpi := monitorWorkDPI(mon)
	lnch.Lock()
	h := lnch.h
	lnch.Unlock()
	if h == 0 {
		h = launcherStartH
	}
	ww, wh := work.Right-work.Left, work.Bottom-work.Top
	m := scaleDPI(launcherMargin, dpi)
	w := max(min(scaleDPI(LauncherW, dpi), ww-2*m), 1)
	top := work.Top + int32(LauncherTop*float64(wh))
	ht := max(min(scaleDPI(int32(h), dpi), work.Bottom-top-m), 1)
	x := work.Left + (ww-w)/2
	return rect{x, top, x + w, top + ht}
}

// launcherResize applies lnch.h: the top edge and the width stay, the bottom moves (kept inside the work area).
func launcherResize(hwnd uintptr) {
	lnch.Lock()
	h := lnch.h
	lnch.Unlock()
	var cur rect
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&cur))); ok == 0 || h == 0 {
		return
	}
	mon, _, _ := procMonitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
	work, _ := monitorWorkDPI(mon)
	dpi := dpiForWindow(hwnd)
	nh := max(min(scaleDPI(int32(h), dpi), work.Bottom-cur.Top-scaleDPI(launcherMargin, dpi)), 1)
	if nh == cur.Bottom-cur.Top {
		return
	}
	procSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(cur.Right-cur.Left), uintptr(nh), swpNoMove|swpNoZOrder|swpNoActivate)
}

// cursorMonitorHandle is the monitor under the mouse (the nearest one if the pointer is between screens).
func cursorMonitorHandle() uintptr {
	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	r := rect{pt.X, pt.Y, pt.X + 1, pt.Y + 1}
	mon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), 2) // MONITOR_DEFAULTTONEAREST
	return mon
}

// monitorWorkDPI is the work area and effective DPI of mon (a 1280×800 area at 96 DPI if it can't be read).
func monitorWorkDPI(mon uintptr) (rect, uint32) {
	work, dpi := rect{0, 0, 1280, 800}, uint32(96)
	if mon == 0 {
		return work, dpi
	}
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
		work = mi.Work
	}
	if procGetDpiForMonitor.Find() == nil {
		var dx, dy uint32
		if hr, _, _ := procGetDpiForMonitor.Call(mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx != 0 {
			dpi = dx // MDT_EFFECTIVE_DPI
		}
	}
	return work, dpi
}

func launcherProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmLauncher:
		switch wp {
		case launcherSync:
			launcherSyncNow(hwnd)
		case launcherSize:
			launcherResize(hwnd)
		case launcherFailed:
			if !lnchEmbedding {
				launcherHide(hwnd)
				launcherFree(hwnd, true)
			}
		case launcherHold:
			launcherHoldSync(hwnd, false)
		case launcherReset: // FreeLauncher: lnch has let go of it already (while WebView2 starts, runLauncher drops it)
			if !lnchEmbedding {
				launcherHide(hwnd)
				launcherDrop(hwnd)
			}
		}
		return 0
	case wmTimer:
		if wp == idLauncherIdle {
			procKillTimer.Call(hwnd, idLauncherIdle)
			if !lnchShown && !lnchEmbedding {
				launcherFree(hwnd, false)
			}
			return 0
		}
		if wp == idLauncherHold {
			procKillTimer.Call(hwnd, idLauncherHold)
			launcherHoldSync(hwnd, true)
			return 0
		}
		if wp == idLauncherFront {
			procKillTimer.Call(hwnd, idLauncherFront)
			if lnchShown && !lnchEmbedding && !launcherFront(hwnd) && !launcherHeld() { // never got the focus: hidden, as on first open
				launcherHide(hwnd)
				launcherLost()
			}
			return 0
		}
	case wmEraseBkgnd:
		var rc rect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		br, _, _ := procCreateSolidBrush.Call(uintptr(launcherBG()))
		procFillRect.Call(wp, uintptr(unsafe.Pointer(&rc)), br)
		procDeleteObject.Call(br)
		return 1
	case wmSize:
		if lnchView != nil {
			lnchView.Resize()
		}
		return 0
	case wmMove:
		if lnchView != nil {
			lnchView.NotifyParentWindowPositionChanged()
		}
	case wmActivate:
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		if wp&0xFFFF != 0 && lnchView != nil && !lnchEmbedding {
			lnchView.Focus() // the keyboard goes to the page (a click back into it, say)
		}
		// The focus went elsewhere (not to a popup of its own): hidden, like the tray flyout. Not while it is being
		// shown (its own activation dance), while WebView2 starts (runLauncher checks the front window after) nor
		// while held (a Windows Hello prompt has the focus).
		if wp&0xFFFF == 0 && lnchShown && !lnchShowing && !lnchEmbedding && !launcherHeld() {
			if root, _, _ := procGetAncestor.Call(lp, gaRootOwner); lp == 0 || root != hwnd {
				launcherHide(hwnd)
				launcherLost()
			}
		}
		return r
	case wmDpiChanged:
		if !lnchShowing { // launcherShow sized it for its new screen already; else the scale changed under it
			mon, _, _ := procMonitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
			r := launcherRect(mon)
			procSetWindowPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		}
		return 0
	case wmClose: // Alt+F4 (or anyone posting it): hidden; it is freed after LauncherIdle
		if lnchShown {
			launcherHide(hwnd)
			lnch.Lock()
			lnch.show = false
			lnch.Unlock()
		}
		return 0
	case wmDestroy:
		lnch.Lock()
		if lnch.hwnd == hwnd {
			lnch.hwnd, lnch.closing = 0, true
		}
		lnch.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}
