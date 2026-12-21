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

// The pop-out window (PROTOCOL 20.6): another PC's (or a phone's) screen in a WebView2 window of its own, so the
// Orbit window stays usable during a session. One at a time, on its own thread with its own class and controller;
// the same profile (so the same cookies) and the same navigation guards as the dashboard window. It has no window
// modes and no keyboard grab: the page goes full screen through the DOM.

const (
	popClass = "OrbitScreenWindow"
	popTitle = "Orbithread screen"
	popMinW  = 480
	popMinH  = 320
)

// pop is the cross-goroutine state of the pop-out window.
var pop struct {
	sync.Mutex
	running bool    // window thread alive
	hwnd    uintptr // 0 while being created or after it was destroyed
	closing bool    // destroyed, thread still cleaning up
	again   bool    // a new OpenPopout arrived while one showed: open the new one once this one is gone
	cancel  bool    // ClosePopout arrived before the window existed
	url     string
}

// Pop-out window-thread-only state.
var (
	popView      *edge.Chromium
	popKeep      *edge.Chromium // native code held pointers into it; keep it reachable until the next window
	popEmbedding bool
	popCloseReq  bool
	popIcons     webWindow // only hwnd and icons are used (setIcons)
)

// OpenPopout shows url (a launch URL of the dashboard) in the pop-out window, replacing the one showing. Non-blocking;
// false when WebView2 is missing (the page then keeps the viewer in the Orbit window).
func OpenPopout(url string) bool {
	if v, err := loader.GetInstalledVersion(); err != nil || v == "" {
		return false
	}
	pop.Lock()
	defer pop.Unlock()
	pop.url, pop.cancel = url, false
	switch {
	case !pop.running:
		pop.running, pop.closing, pop.again = true, false, false
		go popThread()
	case pop.closing:
		pop.again = true
	case pop.hwnd != 0: // another screen: this one closes (ending its session), the new one opens
		pop.again = true
		procPostMessageW.Call(pop.hwnd, wmClose, 0, 0)
	default: // still being created (it read the old URL): it goes as soon as it exists, then the new one opens
		pop.again, pop.cancel = true, true
	}
	return true
}

// ClosePopout closes the pop-out window if open.
func ClosePopout() {
	pop.Lock()
	defer pop.Unlock()
	pop.again = false
	switch {
	case pop.hwnd != 0:
		procPostMessageW.Call(pop.hwnd, wmClose, 0, 0)
	case pop.running && !pop.closing:
		pop.cancel = true
	}
}

func popThread() {
	runtime.LockOSThread() // never unlocked: the thread (with its COM apartment) ends with this goroutine
	comErr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	for {
		pop.Lock()
		url := pop.url
		pop.Unlock()
		runPopout(url)
		pop.Lock()
		pop.hwnd, pop.closing = 0, false
		if !pop.again {
			pop.running = false
			pop.Unlock()
			break
		}
		pop.again, pop.cancel = false, false // a cancel was for the window that just went
		pop.Unlock()
	}
	if comErr == nil {
		windows.CoUninitialize()
	}
}

var registerPopClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	brush, _, _ := procCreateSolidBrush.Call(bgColorRef)
	wc := wndClassEx{
		WndProc:    windows.NewCallback(popProc),
		Instance:   moduleHandle(),
		Cursor:     windows.Handle(cursor),
		Background: windows.Handle(brush),
		ClassName:  wstr(popClass),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return e
	}
	return nil
})

// runPopout shows the pop-out window and returns when it is closed.
func runPopout(url string) {
	popEmbedding, popCloseReq = true, false
	popIcons = webWindow{}
	defer func() {
		if r := recover(); r != nil { // go-webview2 dereferences nil if creation is interrupted
			log.Printf("popout: webview2: %v", r)
			if popIcons.hwnd != 0 {
				popView = nil
				procDestroyWindow.Call(popIcons.hwnd)
				messageLoop()
			}
		}
		if popView != nil {
			closeController(popView)
			popView = nil
		}
		for i, h := range popIcons.icons {
			if h != 0 {
				procDestroyIcon.Call(h)
			}
			popIcons.icons[i] = 0
		}
		popIcons.hwnd = 0
	}()
	if err := registerPopClass(); err != nil {
		log.Printf("popout: RegisterClassEx: %v", err)
		return
	}
	// About as big as the screen viewer makes the Orbit window, centred on the monitor under the mouse.
	work, _ := cursorMonitor()
	ww, wh := (work.Right-work.Left)*screenPct/100, (work.Bottom-work.Top)*screenPct/100
	x, y := work.Left+(work.Right-work.Left-ww)/2, work.Top+(work.Bottom-work.Top-wh)/2
	hwnd, _, e := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(wstr(popClass))), uintptr(unsafe.Pointer(wstr(popTitle))),
		wsOverlappedWindow, uintptr(x), uintptr(y), uintptr(ww), uintptr(wh), 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		log.Printf("popout: CreateWindowEx: %v", e)
		return
	}
	popIcons.hwnd = hwnd
	darkTitleBar(hwnd)
	popIcons.setIcons(dpiForWindow(hwnd))
	procShowWindow.Call(hwnd, swShowNormal)
	procUpdateWindow.Call(hwnd)
	raise(hwnd)

	pop.Lock()
	pop.hwnd = hwnd
	cancelled := pop.cancel
	pop.cancel = false
	pop.Unlock()
	if cancelled {
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return
	}

	webView2Env()                  // once: the Orbit window's thread may be creating its WebView2 right now
	navOrigin.Store(originOf(url)) // the dashboard's origin (the same as the Orbit window's)
	c := edge.NewChromium()
	c.DataPath = filepath.Join(DataDir(), "WebView2")
	popView, popKeep = c, c
	if !c.Embed(hwnd) {
		popView = nil
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return
	}
	popEmbedding = false
	if popCloseReq {
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	} else {
		guardWebView(c)
		c.Resize()
		c.Navigate(url)
		c.Focus()
	}
	messageLoop()
}

func popProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmSize:
		if popView != nil {
			popView.Resize()
		}
		return 0
	case wmMove, wmMoving:
		if popView != nil {
			popView.NotifyParentWindowPositionChanged()
		}
	case wmActivate:
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		if wp&0xFFFF != 0 && popView != nil && !popEmbedding {
			popView.Focus() // keyboard goes to the page after Alt+Tab
		}
		return r
	case wmGetMinMaxInfo:
		mmi := *(**minMaxInfo)(unsafe.Pointer(&lp))
		mmi.MinTrackSize.X, mmi.MinTrackSize.Y = outerSize(popMinW, popMinH, dpiForWindow(hwnd))
		return 0
	case wmDpiChanged:
		r := *(**rect)(unsafe.Pointer(&lp)) // suggested rect for the new monitor
		procSetWindowPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		if popIcons.hwnd == hwnd {
			popIcons.setIcons(uint32(wp & 0xFFFF))
		}
		return 0
	case wmClose:
		if popEmbedding { // WebView2 still starting: hide now, close once it is up
			procShowWindow.Call(hwnd, swHide)
			popCloseReq = true
			return 0
		}
		if popView != nil {
			closeController(popView) // free WebView2 before the window goes
			popView = nil
		}
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		pop.Lock()
		if pop.hwnd == hwnd {
			pop.hwnd, pop.closing = 0, true
		}
		pop.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}
