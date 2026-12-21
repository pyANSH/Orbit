// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"fmt"
	"log"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/webview2/edge"
)

// The desktop clock's windows (deskclock.go, PROTOCOL 58.6): the control screen's page in borderless WebView2
// windows on the desktop. One thread owns a hidden host window (it hears Explorer restart: "TaskbarCreated", and
// display changes) and one window per display. Each is top-level, a tool window (no taskbar button, not in
// Alt+Tab), at the bottom of the windows: above the wallpaper and the icons, like Rainmeter's "On desktop" skins,
// and in front only while the desktop itself is (Win+D). A tap works on the page but never activates the window
// (WS_EX_NOACTIVATE, WM_MOUSEACTIVATE → MA_NOACTIVATE), so the keyboard stays with the app in front and the window
// stays at the bottom (WM_WINDOWPOSCHANGING).
//
// The page is the control screen's (the same launch URL kind, PROTOCOL 55: a control session, one per display, see
// server/deskclock.go), in the same WebView2 profile and so the same browser process as the Orbit window and the
// control screen. While a window is covered, or a full-screen app is in front on its display, its page is hidden
// (ICoreWebView2Controller.IsVisible false): it stops drawing, as in a minimised window, until the desktop shows
// again.

const (
	dkClass     = "OrbitDeskClock"
	dkHostClass = "OrbitDeskClockHost"
	dkTitle     = "Orbithread desktop clock"

	dkWmUpdate = 0x8000 + 71 // WM_APP+71: wParam dkOpSync (the options changed) or dkOpReload (fresh launch URLs)
	dkOpSync   = 1
	dkOpReload = 2

	dkWmPosing     = 0x0046 // WM_WINDOWPOSCHANGING
	dkHwndBottom   = 1
	dkEvForeground = 0x0003 // EVENT_SYSTEM_FOREGROUND

	dkTimerCheck  = 3
	dkTimerResync = 4
	dkCheckEvery  = 2 * time.Second // coverage, and the windows still being there
)

var (
	dkGetForeground      = user32.NewProc("GetForegroundWindow")
	dkSetWindowRgn       = user32.NewProc("SetWindowRgn")
	dkCreateRoundRectRgn = gdi32.NewProc("CreateRoundRectRgn")
	dkIsWindow           = user32.NewProc("IsWindow")
	dkSetWinEventHook    = user32.NewProc("SetWinEventHook")
	dkUnhookWinEvent     = user32.NewProc("UnhookWinEvent")
	dkIsIconic           = user32.NewProc("IsIconic")
)

// dkWin is one display's window (window thread only).
type dkWin struct {
	hwnd      uintptr
	mon       ControlDisplay
	x, y      int // screen position
	w, h      int
	corner    bool
	view      *edge.Chromium // nil until embedded (or when WebView2 failed)
	embedding bool
	hidden    string // why its page is hidden now ("" it shows): covered or fullscreen
}

var dk struct {
	sync.Mutex
	running bool
	host    uintptr
	closing bool // the host window is going: a ShowDeskClock now starts it again once it's gone
	again   bool
	opts    DeskClockOptions
	launch  func(key string) string
	reload  map[string]bool // displays whose page loads again at a fresh launch URL
	stat    DeskClockStat
	// window thread only
	wins         []*dkWin
	keep         []*edge.Chromium // native code held pointers into the last ones; reachable until the next ones
	tbCreated    uintptr
	desktopFront bool // the desktop is the foreground window (Win+D): the clock is in front, not at the bottom
	syncing      bool // dkSync is embedding a WebView2 (it pumps messages): a sync or close that comes waits
	syncAgain    bool
	closeReq     bool
}

// DeskClockSupported: this PC can show the desktop clock (WebView2 is installed).
func DeskClockSupported() bool { return ControlSupported() }

// ShowDeskClock shows the desktop clock with o, or moves the one showing. launch gives a fresh launch URL for the
// page on the display named key (a display's device name), once per page load.
func ShowDeskClock(o DeskClockOptions, launch func(key string) string) {
	dk.Lock()
	defer dk.Unlock()
	dk.opts, dk.launch = o, launch
	switch {
	case !dk.running:
		dk.running, dk.closing, dk.again = true, false, false
		dk.stat = DeskClockStat{}
		go dkThread()
	case dk.closing:
		dk.again = true
	case dk.host != 0:
		procPostMessageW.Call(dk.host, dkWmUpdate, dkOpSync, 0)
	}
}

// HideDeskClock takes it off the desktop.
func HideDeskClock() {
	dk.Lock()
	defer dk.Unlock()
	dk.again = false
	if dk.host != 0 {
		procPostMessageW.Call(dk.host, wmClose, 0, 0)
	}
}

// ResetDeskClock loads the page on display key again at a fresh launch URL (its session is gone).
func ResetDeskClock(key string) {
	dk.Lock()
	defer dk.Unlock()
	if dk.host == 0 {
		return
	}
	if dk.reload == nil {
		dk.reload = map[string]bool{}
	}
	dk.reload[key] = true
	procPostMessageW.Call(dk.host, dkWmUpdate, dkOpReload, 0)
}

// DeskClockShown: it is on the desktop (or getting there).
func DeskClockShown() bool {
	dk.Lock()
	defer dk.Unlock()
	return dk.running
}

// DeskClockStatus is how it's doing.
func DeskClockStatus() DeskClockStat {
	dk.Lock()
	defer dk.Unlock()
	s := dk.stat
	s.Shown = dk.running
	s.Monitors = append([]string{}, s.Monitors...)
	return s
}

var registerDkClasses = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	brush, _, _ := procCreateSolidBrush.Call(0)    // black: DWM's glass (dkGlass) shows the wallpaper where it's black
	for _, c := range []struct {
		name string
		proc func(hwnd, msg, wp, lp uintptr) uintptr
	}{{dkClass, dkProc}, {dkHostClass, dkHostProc}} {
		wc := wndClassEx{WndProc: windows.NewCallback(c.proc), Instance: moduleHandle(), ClassName: wstr(c.name)}
		if c.name == dkClass {
			wc.Cursor, wc.Background = windows.Handle(cursor), windows.Handle(brush)
		}
		wc.Size = uint32(unsafe.Sizeof(wc))
		if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
			return fmt.Errorf("RegisterClassEx %s: %w", c.name, e)
		}
	}
	return nil
})

func dkThread() {
	runtime.LockOSThread() // never unlocked: the thread (with its COM apartment) ends with this goroutine
	comErr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	for {
		dkRun()
		dk.Lock()
		dk.host, dk.closing = 0, false
		dk.stat.Windows, dk.stat.Monitors, dk.stat.Hidden, dk.stat.Paused = 0, nil, 0, ""
		if !dk.again {
			dk.running = false
			dk.Unlock()
			break
		}
		dk.again = false
		dk.Unlock()
	}
	if comErr == nil {
		windows.CoUninitialize()
	}
}

// dkRun shows the desktop clock and returns when it is closed.
func dkRun() {
	if err := registerDkClasses(); err != nil {
		dkFail(err.Error())
		return
	}
	host, _, e := procCreateWindowExW.Call(wsExToolWindow, uintptr(unsafe.Pointer(wstr(dkHostClass))), 0, wsPopup,
		0, 0, 0, 0, 0, 0, uintptr(moduleHandle()), 0)
	if host == 0 {
		dkFail(fmt.Sprintf("CreateWindowEx: %v", e))
		return
	}
	dk.tbCreated, _, _ = procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(wstr("TaskbarCreated"))))
	dk.Lock()
	dk.host = host
	dk.Unlock()
	dk.syncing, dk.syncAgain, dk.closeReq, dk.desktopFront = false, false, false, false
	hook, _, _ := dkSetWinEventHook.Call(dkEvForeground, dkEvForeground, 0, dkForegroundCB(), 0, 0, 0) // out of context
	procSetTimer.Call(host, dkTimerCheck, uintptr(dkCheckEvery.Milliseconds()), 0)
	dkSync(host)
	messageLoop()
	if hook != 0 {
		dkUnhookWinEvent.Call(hook)
	}
	dkDestroyWins()
}

func dkFail(why string) {
	dk.Lock()
	dk.stat.Error = why
	dk.Unlock()
}

// dkSync puts a window on each display the options name: the ones already there move to their place, new displays
// get a window (and a page), displays no longer named lose theirs. Nothing of Explorer's is touched, so a wallpaper
// change, Explorer restarting or another wallpaper app can't hide it.
func dkSync(host uintptr) {
	if dk.syncing { // a WebView2 is being made (Embed pumps messages): once it's done
		dk.syncAgain = true
		return
	}
	dk.syncing = true
	defer func() {
		dk.syncing = false
		switch {
		case dk.closeReq:
			procPostMessageW.Call(host, wmClose, 0, 0)
		case dk.syncAgain:
			dk.syncAgain = false
			procPostMessageW.Call(host, dkWmUpdate, dkOpSync, 0)
		}
	}()
	dk.Lock()
	o := dk.opts
	dk.stat.Error, dk.stat.Layer = "", "bottom"
	dk.Unlock()
	mons := deskMonitors(ControlDisplays(), o.Monitor)
	want := map[string]ControlDisplay{}
	for _, m := range mons {
		want[m.ID] = m
	}
	// displays no longer named: their windows go
	kept := dk.wins[:0]
	for _, w := range dk.wins {
		if _, ok := want[w.mon.ID]; ok {
			kept = append(kept, w)
		} else {
			dkDestroy(w)
		}
	}
	dk.wins = kept
	have := map[string]*dkWin{}
	for _, w := range dk.wins {
		have[w.mon.ID] = w
	}
	var made []*edge.Chromium
	for _, m := range mons {
		if w := have[m.ID]; w != nil {
			dkPlace(w, m, o)
			continue
		}
		w := dkCreate(m, o)
		if w == nil {
			continue
		}
		dk.wins = append(dk.wins, w)
		dkEmbed(w)
		if w.view == nil { // no WebView2: no empty window on the desktop either
			dk.wins = slices.DeleteFunc(dk.wins, func(x *dkWin) bool { return x == w })
			dkDestroy(w)
		} else {
			made = append(made, w.view)
		}
		if dk.closeReq {
			break
		}
	}
	if len(made) > 0 {
		dk.keep = made
	}
	dk.Lock()
	dk.stat.Rebuilds++
	dk.stat.Windows, dk.stat.Monitors = len(dk.wins), nil
	for _, w := range dk.wins {
		dk.stat.Monitors = append(dk.stat.Monitors, w.mon.ID)
	}
	if len(mons) == 0 {
		dk.stat.Error = "Its display isn't connected"
	}
	dk.Unlock()
	dkCheck()
}

// dkCreate makes the window for display m (hidden; dkPlace shows it).
func dkCreate(m ControlDisplay, o DeskClockOptions) *dkWin {
	hwnd, _, e := procCreateWindowExW.Call(wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(wstr(dkClass))), uintptr(unsafe.Pointer(wstr(dkTitle))), wsPopup,
		0, 0, 640, 480, 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		dkFail(fmt.Sprintf("CreateWindowEx: %v", e))
		return nil
	}
	dkGlass(hwnd)
	w := &dkWin{hwnd: hwnd}
	dkPlace(w, m, o)
	return w
}

// dkPlace puts w where the options say on display m, at the bottom of the windows (in front while the desktop is),
// a corner panel with rounded corners.
func dkPlace(w *dkWin, m ControlDisplay, o DeskClockOptions) {
	x, y, ww, h := deskRect(m, o.Place, o.Size)
	corner := o.Place != "full" && o.Place != ""
	moved := ww != w.w || h != w.h || corner != w.corner
	w.mon, w.x, w.y, w.w, w.h, w.corner = m, x, y, ww, h, corner
	after := uintptr(dkHwndBottom)
	if dk.desktopFront {
		after = 0 // HWND_TOP
	}
	procSetWindowPos.Call(w.hwnd, after, uintptr(x), uintptr(y), uintptr(ww), uintptr(h), swpNoActivate|swpShowWindow)
	if moved {
		var rgn uintptr
		if corner {
			r := max(h/16, 10)
			rgn, _, _ = dkCreateRoundRectRgn.Call(0, 0, uintptr(ww+1), uintptr(h+1), uintptr(r*2), uintptr(r*2))
		}
		dkSetWindowRgn.Call(w.hwnd, rgn, 1) // the window owns rgn now (0: none)
	}
	if w.view != nil && !w.embedding {
		w.view.Resize()
		w.view.NotifyParentWindowPositionChanged()
	}
}

// dkEmbed starts WebView2 in w and loads the page.
func dkEmbed(w *dkWin) {
	dk.Lock()
	launch := dk.launch
	dk.Unlock()
	if launch == nil {
		return
	}
	url := launch(w.mon.ID)
	webView2Env()                  // once: another window's thread may be creating its WebView2 right now
	navOrigin.Store(originOf(url)) // the dashboard's origin (the same as the Orbit window's)
	c := edge.NewChromium()
	c.DataPath = filepath.Join(DataDir(), "WebView2") // the Orbit window's profile: one browser process for them all
	w.embedding = true
	ok := func() (ok bool) {
		defer func() {
			if r := recover(); r != nil { // go-webview2 dereferences nil if creation is interrupted
				log.Printf("desktop clock: webview2: %v", r)
				ok = false
			}
		}()
		return c.Embed(w.hwnd)
	}()
	w.embedding = false
	if !ok {
		dkFail("WebView2 didn't start")
		return
	}
	w.view = c
	guardWebView(c)
	if c2 := c.GetController().GetICoreWebView2Controller2(); c2 != nil {
		c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{}) // see-through: the page's transparent parts show the wallpaper
	}
	c.Resize()
	c.Navigate(url) // no Focus(): the window never takes the keyboard
}

// dkReload loads the pages asked for again at fresh launch URLs.
func dkReload() {
	dk.Lock()
	keys, launch := dk.reload, dk.launch
	dk.reload = nil
	dk.Unlock()
	if launch == nil {
		return
	}
	for _, w := range dk.wins {
		if (keys[w.mon.ID] || keys[""]) && w.view != nil && !w.embedding {
			if u := launch(w.mon.ID); u != "" {
				w.view.Navigate(u)
			}
		}
	}
}

func dkDestroy(w *dkWin) {
	if w.view != nil && !w.embedding {
		closeController(w.view) // free WebView2 before the window goes
	}
	w.view = nil
	procDestroyWindow.Call(w.hwnd)
}

func dkDestroyWins() {
	for _, w := range dk.wins {
		dkDestroy(w)
	}
	dk.wins = nil
}

// dkHealthy: the windows are all still there.
func dkHealthy() bool {
	for _, w := range dk.wins {
		if r, _, _ := dkIsWindow.Call(w.hwnd); r == 0 {
			return false
		}
	}
	return true
}

// dkRestack keeps the clock's windows at the bottom of the windows, or in front while the desktop itself is in front
// (Win+D, Show desktop), so they show there too.
func dkRestack() {
	after := uintptr(dkHwndBottom)
	if dk.desktopFront {
		after = 0 // HWND_TOP
	}
	for _, w := range dk.wins {
		procSetWindowPos.Call(w.hwnd, after, 0, 0, 0, 0, swpNoActivate|swpNoMove|swpNoSize)
	}
}

// dkForeground follows the foreground window: the desktop in front (Win+D) brings the clock up with it.
func dkForeground(hook, event, hwnd uintptr, obj, child int32, thread, at uint32) uintptr {
	c := windowClass(hwnd)
	front := c == "WorkerW" || c == "Progman"
	if front != dk.desktopFront {
		dk.desktopFront = front
		dkRestack()
		dkCheck()
	}
	return 0
}

var dkForegroundCB = sync.OnceValue(func() uintptr { return windows.NewCallback(dkForeground) })

// dkNoPause keeps every page showing whatever covers it (the probe's measurements).
var dkNoPause bool

// dkCheck hides the page of each window that can't be seen (covered, or a full-screen app in front on its display)
// and shows it again when it can.
func dkCheck() {
	var tops []uintptr
	var fg uintptr
	if !dkNoPause && !dk.desktopFront {
		tops, _ = topWindows()
		fg, _, _ = dkGetForeground.Call()
	}
	hidden, why := 0, ""
	for _, w := range dk.wins {
		now := ""
		if tops != nil {
			now = dkCoveredBy(tops, fg, w)
		}
		if now != w.hidden && w.view != nil && !w.embedding {
			if now != "" {
				w.view.Hide() // the page rests like a minimised window's
			} else {
				w.view.Show()
			}
		}
		w.hidden = now
		if now != "" {
			hidden++
			why = now
		}
	}
	dk.Lock()
	dk.stat.Hidden, dk.stat.Paused = hidden, ""
	if hidden > 0 && hidden == len(dk.wins) {
		dk.stat.Paused = why
	}
	dk.Unlock()
}

// dkCoveredBy: the foreground window fills w's display ("fullscreen"), or a window in front covers all of w
// ("covered").
func dkCoveredBy(tops []uintptr, fg uintptr, w *dkWin) string {
	mine := rect{int32(w.x), int32(w.y), int32(w.x + w.w), int32(w.y + w.h)}
	mon := rect{int32(w.mon.X), int32(w.mon.Y), int32(w.mon.X + w.mon.W), int32(w.mon.Y + w.mon.H)}
	for _, h := range tops {
		if h == w.hwnd {
			break // the clock itself: nothing behind it covers it
		}
		c := windowClass(h)
		if c == "Progman" || c == "WorkerW" {
			break // the desktop
		}
		if c == dkClass {
			continue // the clock on another display
		}
		if v, _, _ := procIsWindowVisible.Call(h); v == 0 {
			continue
		}
		if ic, _, _ := dkIsIconic.Call(h); ic != 0 || cloaked(h) {
			continue
		}
		var r rect
		if ok, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r))); ok == 0 {
			continue
		}
		if h == fg && r.Left <= mon.Left && r.Top <= mon.Top && r.Right >= mon.Right && r.Bottom >= mon.Bottom {
			return "fullscreen"
		}
		if r.Left <= mine.Left && r.Top <= mine.Top && r.Right >= mine.Right && r.Bottom >= mine.Bottom {
			return "covered"
		}
	}
	return ""
}

func dkHostProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch {
	case msg == dkWmUpdate:
		switch wp {
		case dkOpSync:
			dkSync(hwnd)
		case dkOpReload:
			dkReload()
		}
		return 0
	case msg == wmTimer:
		switch wp {
		case dkTimerCheck:
			if dk.syncing {
				return 0
			}
			if !dkHealthy() { // a window went (it shouldn't): make them again
				dkDestroyWins()
				dkSync(hwnd)
				return 0
			}
			dkRestack()
			dkCheck()
		case dkTimerResync:
			procKillTimer.Call(hwnd, dkTimerResync)
			dkSync(hwnd)
		}
		return 0
	case msg == wmDisplayChange || msg == wmDpiChanged || (dk.tbCreated != 0 && msg == dk.tbCreated):
		// Explorer came back or the displays changed: place the windows again once it settled
		procSetTimer.Call(hwnd, dkTimerResync, 1500, 0)
		return 0
	case msg == wmClose:
		if dk.syncing { // a WebView2 is starting: close once it's up
			dk.closeReq = true
			return 0
		}
		procKillTimer.Call(hwnd, dkTimerCheck)
		procKillTimer.Call(hwnd, dkTimerResync)
		dk.Lock()
		dk.closing = true
		dk.Unlock()
		dkDestroyWins()
		procDestroyWindow.Call(hwnd)
		return 0
	case msg == wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func dkWinOf(hwnd uintptr) *dkWin {
	for _, w := range dk.wins {
		if w.hwnd == hwnd {
			return w
		}
	}
	return nil
}

func dkProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmMouseActivate:
		return maNoActivate // a tap leaves the keyboard (and the z-order) where it was
	case dkWmPosing: // stays at the bottom whatever raises it (a click, Explorer)
		if p := *(**windowPos)(unsafe.Pointer(&lp)); p != nil && !dk.desktopFront {
			p.insertAfter = dkHwndBottom
			p.flags &^= swpNoZOrder
		}
		return 0
	case wmSize:
		if w := dkWinOf(hwnd); w != nil && w.view != nil && !w.embedding {
			w.view.Resize()
		}
		return 0
	case wmMove:
		if w := dkWinOf(hwnd); w != nil && w.view != nil && !w.embedding {
			w.view.NotifyParentWindowPositionChanged()
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// windowPos is WINDOWPOS.
type windowPos struct {
	hwnd, insertAfter uintptr
	x, y, cx, cy      int32
	flags             uint32
}

var dkDwmExtendFrame = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmExtendFrameIntoClientArea")

// dkGlass makes the whole window DWM's "sheet of glass": what is drawn black (the class's brush, and WebView2's
// transparent background over it) shows what's behind, the wallpaper, as Rainmeter's skins do.
func dkGlass(hwnd uintptr) {
	m := [4]int32{-1, -1, -1, -1}
	dkDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&m)))
}
