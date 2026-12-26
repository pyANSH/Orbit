// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"log"
	"net/url"
	"strings"
	"time"

	"orbit/internal/cocoa"
)

// The dashboard on macOS: a normal window with a WKWebView (Orbit becomes a regular app with a Dock icon and menu
// bar while it is open, and a menu-bar-only app again when it closes), and the flyout: the same dashboard in a
// popover under the menu bar item. Both only ever show the dashboard origin (PROTOCOL 19.4): other navigations
// are cancelled, new windows never open, camera/microphone requests are denied. All state lives on the main
// thread; the exported functions only queue work there.

type ID = cocoa.ID

const (
	winW, winH       = 420, 720 // content, points (DESIGN.md)
	winMinW, winMinH = 360, 520
	flyW, flyH       = 400, 620
	flyIdle          = 10 * time.Minute       // hidden this long, the flyout's web view is freed
	flyToggle        = 400 * time.Millisecond // a menu bar click this soon after the flyout closed was the closing click
	firstPaintWait   = 700                    // ms: a new window shows when its page has loaded, or after this
	autosaveName     = "OrbitWindow"
)

var (
	bgLight = [3]uint8{0xfa, 0xfa, 0xfa} // tokens: color.light.bg
	bgDark  = [3]uint8{0x09, 0x09, 0x0b} // tokens: color.dark.bg
)

var mac struct { // main thread only
	origin   string // scheme://host:port the web views may show
	window   ID     // NSWindow (retained), 0 when closed
	web      ID     // its WKWebView
	waiting  bool   // the window is created but not shown yet (first paint)
	pop      ID     // NSPopover (retained)
	popWeb   ID     // its WKWebView, 0 when freed
	popHidAt time.Time
	popGen   int // bumps on every show: an idle timer only frees the web view it was started for
	delegate ID  // OrbitWebDelegate
	menuSet  bool
	bg       ID
	normal   *cocoa.Rect // the window's frame before the screen viewer enlarged it
}

// OpenWindow shows the dashboard window, or brings it to the front if it is already open. Non-blocking.
func OpenWindow(u string) {
	cocoa.Async(func() {
		closePopover()
		setOrigin(u)
		if mac.window == 0 {
			createWindow(u)
			return
		}
		showWindow()
	})
}

// OpenFlyout toggles the dashboard flyout under the menu bar item; a visible window is brought to the front instead.
func OpenFlyout(launch func() string) {
	cocoa.Async(func() {
		if mac.pop != 0 && cocoa.Get[bool](mac.pop, "isShown") {
			closePopover()
			return
		}
		if time.Since(mac.popHidAt) < flyToggle {
			return
		}
		if mac.window != 0 && cocoa.Get[bool](mac.window, "isVisible") && !cocoa.Get[bool](mac.window, "isMiniaturized") {
			showWindow()
			return
		}
		btn := cocoa.StatusButton()
		if btn == 0 {
			return
		}
		u := launch()
		setOrigin(u)
		showPopover(btn, u)
	})
}

// CloseWindow closes the window and the flyout; Orbit stays in the menu bar.
func CloseWindow() {
	cocoa.Async(func() {
		closePopover()
		if mac.window != 0 {
			cocoa.Send(mac.window, "close") // windowWillClose: tears down
		}
	})
}

// SetWindowMode enlarges the window for the screen viewer (about 85 % of its display's visible area, centred), or
// puts it back to the frame it had before. Nothing happens without a window.
func SetWindowMode(screen bool) {
	cocoa.Async(func() {
		w := mac.window
		if w == 0 {
			return
		}
		if !screen {
			if mac.normal != nil {
				cocoa.Send(w, "setFrame:display:animate:", *mac.normal, true, true)
				mac.normal = nil
			}
			return
		}
		if mac.normal == nil {
			f := cocoa.Get[cocoa.Rect](w, "frame")
			mac.normal = &f
		}
		vis := cocoa.Get[cocoa.Rect](cocoa.Send(w, "screen"), "visibleFrame")
		const pct = 0.85
		r := cocoa.Rect{W: vis.W * pct, H: vis.H * pct}
		r.X, r.Y = vis.X+(vis.W-r.W)/2, vis.Y+(vis.H-r.H)/2
		cocoa.Send(w, "setFrame:display:animate:", r, true, true)
	})
}

func setOrigin(u string) {
	if p, err := url.Parse(u); err == nil {
		mac.origin = p.Scheme + "://" + p.Host
	}
}

// dashboardURL: only the dashboard's own origin (no user info), like the Windows guard.
func dashboardURL(u string) bool {
	p, err := url.Parse(u)
	return err == nil && mac.origin != "" && p.User == nil && strings.EqualFold(p.Scheme+"://"+p.Host, mac.origin)
}

// ---- the window ----------------------------------------------------------------------------------------------

func createWindow(u string) {
	setupApp()
	const style = 1 | 2 | 4 | 8 // titled, closable, miniaturizable, resizable
	w := cocoa.Send(cocoa.Send(cocoa.Class("NSWindow"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
		cocoa.Rect{W: winW, H: winH}, uint64(style), uint64(2), false) // NSBackingStoreBuffered
	cocoa.Send(w, "setReleasedWhenClosed:", false)
	cocoa.Send(w, "setTitle:", cocoa.String("Orbithread"))
	cocoa.Send(w, "setTitlebarAppearsTransparent:", true) // the title bar takes the page's background colour
	cocoa.Send(w, "setTitleVisibility:", int64(1))        // NSWindowTitleHidden
	cocoa.Send(w, "setBackgroundColor:", mac.bg)
	cocoa.Send(w, "setContentMinSize:", cocoa.Size{W: winMinW, H: winMinH})
	cocoa.Send(w, "setTabbingMode:", int64(2)) // NSWindowTabbingModeDisallowed: no "Show Tab Bar" in the menus
	if !cocoa.Get[bool](w, "setFrameUsingName:", cocoa.String(autosaveName)) {
		cocoa.Send(w, "center")
	}
	cocoa.Send(w, "setFrameAutosaveName:", cocoa.String(autosaveName)) // size and position survive restarts
	cocoa.Send(w, "setDelegate:", mac.delegate)
	web := newWebView(cocoa.Rect{W: winW, H: winH})
	cocoa.Send(w, "setContentView:", web)
	cocoa.Release(web) // the window holds it
	mac.window, mac.web, mac.waiting = w, web, true
	dashboardNumber.Store(uint64(max(cocoa.Get[int64](w, "windowNumber"), 0))) // a test session may capture it
	load(web, u)
	cocoa.After(firstPaintWait, func() {
		if mac.window == w && mac.waiting {
			showWindow()
		}
	})
}

// showWindow makes Orbit a regular app (Dock, menu bar, Command-Tab) and brings the window forward.
func showWindow() {
	mac.waiting = false
	cocoa.SetPolicy(cocoa.PolicyRegular)
	if cocoa.Get[bool](mac.window, "isMiniaturized") {
		cocoa.Send(mac.window, "deminiaturize:", ID(0))
	}
	launcherHandOff() // before the launcher resigns key to this window and hides
	cocoa.Send(mac.window, "makeKeyAndOrderFront:", ID(0))
	cocoa.Activate()
}

// windowClosed frees the web view (its web content process goes too) and returns to the menu bar.
func windowClosed() {
	w := mac.window
	if w == 0 {
		return
	}
	cocoa.Send(mac.web, "stopLoading")
	cocoa.Send(w, "setDelegate:", ID(0))
	mac.window, mac.web, mac.waiting, mac.normal = 0, 0, false, nil
	dashboardNumber.Store(0)
	if len(appMacByID) == 0 && popMac.window == 0 { // phone app windows (appwin_darwin.go) and the pop-out keep Orbit a regular app
		cocoa.SetPolicy(cocoa.PolicyAccessory)
	}
	cocoa.Async(func() { cocoa.Release(w) }) // not inside its own delegate callback
}

// ---- the flyout ----------------------------------------------------------------------------------------------

func showPopover(btn ID, u string) {
	setupApp()
	if mac.pop == 0 {
		p := cocoa.New("NSPopover")
		cocoa.Send(p, "setBehavior:", int64(1)) // NSPopoverBehaviorTransient: closes on a click elsewhere or Escape
		cocoa.Send(p, "setAnimates:", true)
		cocoa.Send(p, "setContentSize:", cocoa.Size{W: flyW, H: flyH})
		cocoa.Send(p, "setDelegate:", mac.delegate)
		mac.pop = p
	}
	if mac.popWeb == 0 {
		vc := cocoa.New("NSViewController")
		web := newWebView(cocoa.Rect{W: flyW, H: flyH})
		cocoa.Send(vc, "setView:", web)
		cocoa.Release(web)
		cocoa.Send(mac.pop, "setContentViewController:", vc)
		cocoa.Release(vc)
		mac.popWeb = web
		load(web, u)
	}
	mac.popGen++
	cocoa.Activate() // the popover takes the keyboard (Escape, typing) only in the active app
	bounds := cocoa.Get[cocoa.Rect](btn, "bounds")
	cocoa.Send(mac.pop, "showRelativeToRect:ofView:preferredEdge:", bounds, btn, uint64(1)) // NSRectEdgeMinY: below
}

func closePopover() {
	if mac.pop != 0 && cocoa.Get[bool](mac.pop, "isShown") {
		cocoa.Send(mac.pop, "performClose:", ID(0))
	}
}

// popoverClosed remembers when (for the toggle click) and frees the web view after a while hidden.
func popoverClosed() {
	mac.popHidAt = time.Now()
	gen := mac.popGen
	cocoa.After(flyIdle.Milliseconds(), func() {
		if mac.popGen != gen || mac.pop == 0 || cocoa.Get[bool](mac.pop, "isShown") || mac.popWeb == 0 {
			return
		}
		cocoa.Send(mac.popWeb, "stopLoading")
		cocoa.Send(mac.pop, "setContentViewController:", ID(0))
		mac.popWeb = 0
	})
}

// ---- web views -----------------------------------------------------------------------------------------------

func newWebView(frame cocoa.Rect) ID { return newWebViewStore(frame, 0) }

// newWebViewStore is newWebView with a website data store (0 = the default, persistent one): the quick launcher's
// non-persistent one gives it its own cookie jar (PROTOCOL 23.4).
func newWebViewStore(frame cocoa.Rect, store ID) ID {
	cfg := cocoa.New("WKWebViewConfiguration")
	defer cocoa.Release(cfg)
	if store != 0 {
		cocoa.Send(cfg, "setWebsiteDataStore:", store)
	}
	web := cocoa.Send(cocoa.Send(cocoa.Class("WKWebView"), "alloc"), "initWithFrame:configuration:", frame, cfg)
	cocoa.Send(web, "setNavigationDelegate:", mac.delegate)
	cocoa.Send(web, "setUIDelegate:", mac.delegate)
	cocoa.Send(web, "setAutoresizingMask:", uint64(2|16)) // width and height follow the window
	if cocoa.Get[bool](web, "respondsToSelector:", cocoa.Sel("setUnderPageBackgroundColor:")) {
		cocoa.Send(web, "setUnderPageBackgroundColor:", mac.bg) // no white edge when scrolling past the end
	}
	return web
}

func load(web ID, u string) {
	cocoa.Send(web, "loadRequest:", cocoa.Send(cocoa.Class("NSURLRequest"), "requestWithURL:", cocoa.URL(u)))
}

// setupApp loads WebKit, makes the shared delegate, colours and the main menu (once).
func setupApp() {
	if mac.delegate != 0 {
		return
	}
	cocoa.Load("WebKit")
	mac.bg = cocoa.Retain(cocoa.Dynamic(bgLight, bgDark))
	mac.delegate = cocoa.Send(webDelegateClass(), "new")
	setMainMenu()
}

func webDelegateClass() ID {
	return cocoa.Define("OrbitWebDelegate", "NSObject",
		[]string{"WKNavigationDelegate", "WKUIDelegate", "NSWindowDelegate", "NSPopoverDelegate"},
		cocoa.Method{Sel: "webView:decidePolicyForNavigationAction:decisionHandler:", Fn: func(self ID, _ cocoa.SEL, web, action, handler ID) {
			defer cocoa.Recover("navigation")
			u := cocoa.GoString(cocoa.Send(cocoa.Send(cocoa.Send(action, "request"), "URL"), "absoluteString"))
			allow := dashboardURL(u) || u == "about:blank"
			if !allow {
				log.Printf("window: blocked a navigation away from the dashboard")
			}
			cocoa.CallBlock(handler, boolPtr(allow)) // WKNavigationActionPolicyAllow = 1, Cancel = 0
		}},
		cocoa.Method{Sel: "webView:createWebViewWithConfiguration:forNavigationAction:windowFeatures:", Fn: func(self ID, _ cocoa.SEL, web, cfg, action, features ID) ID {
			log.Printf("window: blocked a new window")
			return 0
		}},
		// Multi-file sends and single-file imports use the same system picker.
		cocoa.Method{Sel: "webView:runOpenPanelWithParameters:initiatedByFrame:completionHandler:", Fn: func(self ID, _ cocoa.SEL, web, params, frame, handler ID) {
			defer cocoa.Recover("open panel")
			panel := cocoa.Send(cocoa.Class("NSOpenPanel"), "openPanel")
			cocoa.Send(panel, "setCanChooseFiles:", true)
			cocoa.Send(panel, "setCanChooseDirectories:", false)
			multiple := cocoa.Get[bool](params, "allowsMultipleSelection")
			cocoa.Send(panel, "setAllowsMultipleSelection:", multiple)
			if multiple {
				cocoa.Send(panel, "setPrompt:", cocoa.String("Send"))
			}
			var urls ID
			if cocoa.Get[int64](panel, "runModal") == 1 { // NSModalResponseOK
				urls = cocoa.Send(panel, "URLs")
			}
			cocoa.CallBlock(handler, uintptr(urls))
		}},
		cocoa.Method{Sel: "webView:requestMediaCapturePermissionForOrigin:initiatedByFrame:type:decisionHandler:", Fn: func(self ID, _ cocoa.SEL, web, origin, frame ID, typ int64, handler ID) {
			cocoa.CallBlock(handler, 2) // WKPermissionDecisionDeny
		}},
		cocoa.Method{Sel: "webView:didFinishNavigation:", Fn: func(self ID, _ cocoa.SEL, web, nav ID) {
			defer cocoa.Recover("loaded")
			if web == mac.web && mac.waiting {
				showWindow()
			}
			appMacLoaded(web)
		}},
		// WebKit's content process died (memory pressure, a crash): load the dashboard again instead of a blank view.
		cocoa.Method{Sel: "webViewWebContentProcessDidTerminate:", Fn: func(self ID, _ cocoa.SEL, web ID) {
			defer cocoa.Recover("reload")
			cocoa.Send(web, "reload")
		}},
		cocoa.Method{Sel: "windowWillClose:", Fn: func(self ID, _ cocoa.SEL, note ID) {
			defer cocoa.Recover("close")
			if cocoa.Send(note, "object") == mac.window {
				windowClosed()
			}
		}},
		cocoa.Method{Sel: "popoverDidClose:", Fn: func(self ID, _ cocoa.SEL, note ID) {
			defer cocoa.Recover("flyout")
			popoverClosed()
		}},
	)
}

func boolPtr(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// ---- the menu bar while the window is open -------------------------------------------------------------------

// Modifier masks (NSEventModifierFlag*).
const (
	modShift   = 1 << 17
	modControl = 1 << 18
	modOption  = 1 << 19
	modCommand = 1 << 20
)

// setMainMenu: the standard app, Edit, View and Window menus. Their items go to the first responder, so Copy,
// Paste, Undo and Select All work in the dashboard's text fields, Command-W closes the window and Command-Q quits
// (applicationShouldTerminate: shuts Orbit down cleanly).
func setMainMenu() {
	if mac.menuSet {
		return
	}
	mac.menuSet = true
	bar := cocoa.New("NSMenu")
	app := submenu(bar, "Orbithread")
	item(app, "About Orbithread", "orderFrontStandardAboutPanel:", "", 0)
	sepItem(app)
	item(app, "Hide Orbithread", "hide:", "h", modCommand)
	item(app, "Hide Others", "hideOtherApplications:", "h", modCommand|modOption)
	item(app, "Show All", "unhideAllApplications:", "", 0)
	sepItem(app)
	item(app, "Quit Orbithread", "terminate:", "q", modCommand)

	edit := submenu(bar, "Edit")
	item(edit, "Undo", "undo:", "z", modCommand)
	item(edit, "Redo", "redo:", "z", modCommand|modShift)
	sepItem(edit)
	item(edit, "Cut", "cut:", "x", modCommand)
	item(edit, "Copy", "copy:", "c", modCommand)
	item(edit, "Paste", "paste:", "v", modCommand)
	item(edit, "Select All", "selectAll:", "a", modCommand)

	view := submenu(bar, "View")
	item(view, "Reload", "reload:", "r", modCommand)
	sepItem(view)
	item(view, "Enter Full Screen", "toggleFullScreen:", "f", modCommand|modControl)

	win := submenu(bar, "Window")
	item(win, "Minimize", "performMiniaturize:", "m", modCommand)
	item(win, "Zoom", "performZoom:", "", 0)
	sepItem(win)
	item(win, "Close", "performClose:", "w", modCommand)

	nsApp := cocoa.App()
	cocoa.Send(nsApp, "setMainMenu:", bar)
	cocoa.Send(nsApp, "setWindowsMenu:", win)
	cocoa.Release(bar)
}

func submenu(bar ID, title string) ID {
	it := cocoa.Send(bar, "addItemWithTitle:action:keyEquivalent:", cocoa.String(title), cocoa.SEL(0), cocoa.String(""))
	m := cocoa.Send(cocoa.Send(cocoa.Class("NSMenu"), "alloc"), "initWithTitle:", cocoa.String(title))
	cocoa.Send(it, "setSubmenu:", m)
	cocoa.Release(m)
	return m
}

func item(m ID, title, action, key string, mods uint64) {
	it := cocoa.Send(m, "addItemWithTitle:action:keyEquivalent:", cocoa.String(title), cocoa.Sel(action), cocoa.String(key))
	if key != "" {
		cocoa.Send(it, "setKeyEquivalentModifierMask:", mods)
	}
}

func sepItem(m ID) { cocoa.Send(m, "addItem:", cocoa.Send(cocoa.Class("NSMenuItem"), "separatorItem")) }
