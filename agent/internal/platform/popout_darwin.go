// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"orbit/internal/cocoa"
)

// The pop-out window on macOS (PROTOCOL 20.6): another PC's (or a phone's) screen in a window of its own, so the
// Orbit window stays usable during a session. One at a time; a WKWebView like the dashboard window's (window_darwin.go:
// the same website data, so the same cookies, and the same navigation guards). It has no window modes and no keyboard
// grab: the page goes full screen through the DOM, or the window through its green button. Closing it ends the
// session (the page goes with it). Main thread only, like the dashboard window.

const (
	popTitle = "Orbithread screen"
	popW     = 1280 // points, at most 85 % of the screen's visible area
	popH     = 800
	popMinW  = 480
	popMinH  = 320
)

var popMac struct { // main thread only
	window   ID // NSWindow (retained), 0 when closed
	web      ID
	delegate ID // OrbitPopoutDelegate
}

// OpenPopout shows url (a launch URL of the dashboard) in the pop-out window, replacing the one showing. Non-blocking.
func OpenPopout(url string) bool {
	cocoa.Async(func() {
		if popMac.window != 0 {
			cocoa.Send(popMac.window, "close") // windowWillClose: tears it down (ending its session)
		}
		setOrigin(url)
		createPopout(url)
	})
	return true
}

// ClosePopout closes the pop-out window if open.
func ClosePopout() {
	cocoa.Async(func() {
		if popMac.window != 0 {
			cocoa.Send(popMac.window, "close")
		}
	})
}

func createPopout(u string) {
	setupApp()
	if popMac.delegate == 0 {
		cls := cocoa.Define("OrbitPopoutDelegate", "NSObject", []string{"NSWindowDelegate"},
			cocoa.Method{Sel: "windowWillClose:", Fn: func(self ID, _ cocoa.SEL, note ID) {
				defer cocoa.Recover("pop-out close")
				if cocoa.Send(note, "object") == popMac.window {
					popoutClosed()
				}
			}})
		popMac.delegate = cocoa.Send(cls, "new")
	}
	r := cocoa.Rect{W: popW, H: popH}
	if s := cocoa.Send(cocoa.Class("NSScreen"), "mainScreen"); s != 0 {
		vis := cocoa.Get[cocoa.Rect](s, "visibleFrame")
		const pct = 0.85
		r.W, r.H = min(r.W, vis.W*pct), min(r.H, vis.H*pct)
	}
	const style = 1 | 2 | 4 | 8 // titled, closable, miniaturizable, resizable
	w := cocoa.Send(cocoa.Send(cocoa.Class("NSWindow"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
		r, uint64(style), uint64(2), false) // NSBackingStoreBuffered
	cocoa.Send(w, "setReleasedWhenClosed:", false)
	cocoa.Send(w, "setTitle:", cocoa.String(popTitle))
	cocoa.Send(w, "setBackgroundColor:", mac.bg)
	cocoa.Send(w, "setContentMinSize:", cocoa.Size{W: popMinW, H: popMinH})
	cocoa.Send(w, "setTabbingMode:", int64(2))            // NSWindowTabbingModeDisallowed
	cocoa.Send(w, "setCollectionBehavior:", uint64(1<<7)) // NSWindowCollectionBehaviorFullScreenPrimary
	cocoa.Send(w, "center")
	cocoa.Send(w, "setDelegate:", popMac.delegate)
	web := newWebView(cocoa.Rect{W: r.W, H: r.H})
	cocoa.Send(w, "setContentView:", web)
	cocoa.Release(web) // the window holds it
	popMac.window, popMac.web = w, web
	load(web, u)
	cocoa.SetPolicy(cocoa.PolicyRegular)
	cocoa.Send(w, "makeKeyAndOrderFront:", ID(0))
	cocoa.Activate()
}

// popoutClosed frees the web view (the screen session's page goes with it); without other windows Orbit is a
// menu-bar-only app again.
func popoutClosed() {
	w := popMac.window
	if w == 0 {
		return
	}
	cocoa.Send(popMac.web, "stopLoading")
	cocoa.Send(w, "setDelegate:", ID(0))
	popMac.window, popMac.web = 0, 0
	if mac.window == 0 && len(appMacByID) == 0 {
		cocoa.SetPolicy(cocoa.PolicyAccessory)
	}
	cocoa.Async(func() { cocoa.Release(w) }) // not inside its own delegate callback
}
