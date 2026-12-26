// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"errors"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"orbit/internal/cocoa"

	"github.com/ebitengine/purego/objc"
)

// A site replaces the Shelf only after a deliberate start. All AppKit and
// WebKit state lives on the main thread. Folding preserves the page. A
// different installation gets a new view, delegate and WebKit profile.
type islandSitePanel struct {
	instance                     string
	spec                         IslandSiteSpec
	entry                        *url.URL
	panel, web, delegate         ID
	heading, message, back, size ID
	buttons                      []ID
	screen                       cocoa.Rect
	shown, expanded, auxiliary   bool
}

var currentSite *islandSitePanel

// IslandSiteBusy protects automatic invitations. Manual starts have their own
// checks. A notification displaying its own invitation is not a busy state.
func IslandSiteBusy() bool {
	busy := true
	cocoa.Main(func() {
		d := mxMediaTarget()
		busy = d == nil || d.quiet || mxc.up || mxw.plain || !mxw.prefs.On ||
			launcher.shown || mxw.recordPrompt != nil || mxw.nav.picker != nil ||
			mxw.phase == phaseSettings || currentSite != nil && currentSite.shown
	})
	return busy
}

// The site must never obscure priority notifications. A screenshot warning
// uses the ordinary info style but has the same priority as an alert.
func siteInterrupted(cards []IslandCard) bool {
	return slices.ContainsFunc(cards, func(c IslandCard) bool {
		return cardUrgent(c) || strings.HasPrefix(c.ID, "grab:")
	})
}

// OpenIslandSite receives the approved installation, never a URL from a click.
func OpenIslandSite(instance string, spec IslandSiteSpec) error {
	entry, err := url.Parse(spec.URL)
	if instance == "" || err != nil || entry.Scheme != "https" || entry.Host == "" || entry.User != nil {
		return errors.New("invalid extension destination")
	}
	err = ErrUnsupported
	cocoa.Main(func() {
		if mxc.up || mxw.recordPrompt != nil || islandPlain() || !currentIslandPrefs().On {
			return
		}
		setupApp()
		if currentSite != nil && currentSite.instance != instance {
			currentSite.free()
		}
		fresh := currentSite == nil
		if fresh {
			s := &islandSitePanel{instance: instance, spec: spec, entry: entry}
			if !s.create() {
				return
			}
			currentSite = s
		}
		s := currentSite
		closePopover()
		s.screen, s.shown = launcherScreen(), true
		s.layout()
		mxMediaRefresh()
		if !s.shown {
			if fresh {
				s.free()
			}
			return
		}
		cocoa.Send(s.panel, "makeKeyAndOrderFront:", ID(0))
		cocoa.Send(s.panel, "orderFrontRegardless")
		cocoa.Send(s.panel, "makeFirstResponder:", s.web)
		if fresh {
			s.start()
		}
		err = nil
	})
	return err
}

func (s *islandSitePanel) start() {
	s.notice("")
	load(s.web, s.spec.URL)
}

func (s *islandSitePanel) fold() {
	if s == nil || !s.shown {
		return
	}
	s.shown = false
	cocoa.Send(s.panel, "orderOut:", ID(0))
	cocoa.Send(s.web, "pauseAllMediaPlaybackWithCompletionHandler:", ID(0))
	cocoa.Async(mxMediaRefresh)
}

// HideIslandSite withdraws a revoked or privacy-blocked site, including its
// web process. The persistent profile survives unless the user removes it.
func HideIslandSite(id string) {
	cocoa.Async(func() {
		if currentSite != nil && currentSite.instance == id {
			currentSite.free()
		}
	})
}

func (s *islandSitePanel) free() {
	s.fold()
	currentSite = nil
	cocoa.Send(s.web, "removeObserver:forKeyPath:", s.delegate, cocoa.String("URL"))
	cocoa.Send(s.web, "setNavigationDelegate:", ID(0))
	cocoa.Send(s.web, "setUIDelegate:", ID(0))
	cocoa.Send(s.web, "stopLoading")
	cocoa.Send(s.panel, "setContentView:", ID(0))
	cocoa.Send(s.panel, "close")
	cocoa.Release(s.panel)
	cocoa.Release(s.delegate)
}

// Only an opaque profile identifier is kept outside WebKit. Don't create a
// profile during import, reminder delivery, or removal of a never-opened site.
func siteProfile(id string, create bool) ID {
	defaults := cocoa.Send(cocoa.Class("NSUserDefaults"), "standardUserDefaults")
	key := cocoa.String("Orbit.Island.Site." + id)
	if text := cocoa.Send(defaults, "stringForKey:", key); text != 0 {
		uuid := cocoa.Send(cocoa.Send(cocoa.Class("NSUUID"), "alloc"), "initWithUUIDString:", text)
		return cocoa.Send(uuid, "autorelease")
	}
	if !create {
		return 0
	}
	uuid := cocoa.Send(cocoa.Class("NSUUID"), "UUID")
	cocoa.Send(defaults, "setObject:forKey:", cocoa.Send(uuid, "UUIDString"), key)
	return uuid
}

// RemoveIslandSite runs on a handler goroutine. WebKit can report that
// the network process still owns a store for a short time after the final
// view is released. Retry only deletion, keeping the profile key on failure.
func RemoveIslandSite(id string) error {
	HideIslandSite(id)
	done := make(chan bool, 1)
	deadline := time.After(8 * time.Second)
	for _, delay := range []int64{0, 50, 200, 800} {
		cocoa.After(delay, func() {
			uuid := siteProfile(id, false)
			if uuid == 0 {
				done <- true
				return
			}
			cocoa.Load("WebKit")
			// On a cold start, WebKit needs its main run loop initialized
			// before its data-store I/O queue can report completion.
			cocoa.Send(cocoa.Class("WKWebsiteDataStore"), "nonPersistentDataStore")
			finished := cocoa.Block(func(_ objc.Block, problem ID) {
				if problem == 0 {
					defaults := cocoa.Send(cocoa.Class("NSUserDefaults"), "standardUserDefaults")
					cocoa.Send(defaults, "removeObjectForKey:", cocoa.String("Orbit.Island.Site."+id))
				}
				done <- problem == 0
			})
			cocoa.Send(cocoa.Class("WKWebsiteDataStore"), "removeDataStoreForIdentifier:completionHandler:", uuid, finished)
			finished.Release()
		})
		select {
		case cleared := <-done:
			if cleared {
				return nil
			}
		case <-deadline:
			return errors.New("site removal timed out")
		}
	}
	return errors.New("could not clear site data")
}

// The configuration has no dashboard handlers, cookies, or local file access.
func (s *islandSitePanel) create() bool {
	uuid := siteProfile(s.instance, true)
	if uuid == 0 {
		return false
	}
	store := cocoa.Send(cocoa.Class("WKWebsiteDataStore"), "dataStoreForIdentifier:", uuid)
	if store == 0 {
		return false
	}
	cfg := cocoa.New("WKWebViewConfiguration")
	defer cocoa.Release(cfg)
	cocoa.Send(cfg, "setWebsiteDataStore:", store)
	cocoa.Send(cocoa.Send(cfg, "preferences"), "setJavaScriptCanOpenWindowsAutomatically:", false)
	s.web = cocoa.Send(cocoa.Send(cocoa.Class("WKWebView"), "alloc"), "initWithFrame:configuration:", cocoa.Rect{W: 320, H: 280}, cfg)
	if s.web == 0 {
		return false
	}
	s.delegate = cocoa.Send(siteDelegateClass(), "new")
	cocoa.Send(s.web, "setNavigationDelegate:", s.delegate)
	cocoa.Send(s.web, "setUIDelegate:", s.delegate)
	cocoa.Send(s.web, "setAllowsLinkPreview:", false)
	cocoa.Send(s.web, "setAllowsBackForwardNavigationGestures:", true)
	// Single-page apps can enter or leave sign-in without a document load.
	cocoa.Send(s.web, "addObserver:forKeyPath:options:context:", s.delegate, cocoa.String("URL"), uint64(0), uintptr(0))
	s.makePanel()
	return true
}

func (s *islandSitePanel) allows(u ID) bool {
	if u == 0 || cocoa.GoString(cocoa.Send(u, "scheme")) != "https" ||
		cocoa.Send(u, "user") != 0 || cocoa.Send(u, "password") != 0 {
		return false
	}
	if p := cocoa.Send(u, "port"); p != 0 && cocoa.Get[int64](p, "integerValue") != 443 {
		return false
	}
	host := strings.ToLower(cocoa.GoString(cocoa.Send(u, "host")))
	return strings.EqualFold(host, s.entry.Hostname()) || slices.ContainsFunc(s.spec.LoginHosts, func(candidate string) bool { return strings.EqualFold(host, candidate) })
}

func (s *islandSitePanel) notice(text string) {
	cocoa.Send(s.message, "setStringValue:", cocoa.String(text))
	cocoa.Send(s.message, "setHidden:", text == "")
	if s.shown {
		s.layout()
	}
}

// siteFrame fits a compact page or the expanded browser to the current screen.
// Auxiliary pages get the larger viewport so account controls have room.
func siteFrame(visible cocoa.Rect, preferred *IslandSiteWindow, large bool) cocoa.Rect {
	width, height := 640., 520.
	if preferred != nil {
		width, height = float64(preferred.Width), float64(preferred.Height)
	}
	if large {
		width, height = max(960, width), max(760, height)
	}
	w, h := min(width+12, visible.W-20), min(height+48, visible.H-24)
	return cocoa.Rect{X: math.Round(visible.X + (visible.W-w)/2), Y: visible.Y + visible.H - h - 5, W: w, H: h}
}

func (s *islandSitePanel) makePanel() {
	cls := cocoa.Define("OrbitSitePanel", "NSPanel", nil,
		cocoa.Method{Sel: "canBecomeKeyWindow", Fn: func(ID, cocoa.SEL) bool { return true }},
		cocoa.Method{Sel: "canBecomeMainWindow", Fn: func(ID, cocoa.SEL) bool { return false }},
		cocoa.Method{Sel: "cancelOperation:", Fn: func(self ID, _ cocoa.SEL, sender ID) { currentSite.fold() }},
		cocoa.Method{Sel: "performKeyEquivalent:", Fn: func(self ID, _ cocoa.SEL, ev ID) bool {
			defer cocoa.Recover("site key equivalent")
			return panelKeyEquivalent(self, ev, currentSite.fold)
		}},
	)
	// NSNonactivatingPanel keeps the prior app active. No ordinary window,
	// menu or dashboard session has to exist to use the Island.
	w := cocoa.Send(cocoa.Send(cls, "alloc"), "initWithContentRect:styleMask:backing:defer:", cocoa.Rect{W: 400, H: 400}, uint64(1<<7), uint64(2), false)
	s.panel = w
	cocoa.Send(w, "setReleasedWhenClosed:", false)
	cocoa.Send(w, "setTitle:", cocoa.String(s.spec.Name+" · "+s.entry.Hostname()))
	cocoa.Send(w, "setHidesOnDeactivate:", false)
	cocoa.Send(w, "setMovable:", false)
	cocoa.Send(w, "setLevel:", int64(25))
	cocoa.Send(w, "setSharingType:", uint64(0))
	cocoa.Send(w, "setCollectionBehavior:", uint64(1<<1|1<<3|1<<6|1<<8)) // move to active Space, transient, skip cycling, fullscreen auxiliary
	cocoa.Send(w, "setOpaque:", false)
	cocoa.Send(w, "setBackgroundColor:", cocoa.Send(cocoa.Class("NSColor"), "clearColor"))
	cocoa.Send(w, "setHasShadow:", true)
	root := cocoa.Send(w, "contentView")
	cocoa.Send(root, "setWantsLayer:", true)
	layer := cocoa.Send(root, "layer")
	cocoa.Send(layer, "setBackgroundColor:", cocoa.Get[uintptr](mxColor(0x050505, 1), "CGColor"))
	cocoa.Send(layer, "setCornerRadius:", float64(20))
	cocoa.Send(layer, "setMasksToBounds:", true)
	// Keep both top corners of the *page* square. Only the outer panel is
	// rounded, so controls at the very start of a site's content aren't cut.
	cocoa.Send(root, "addSubview:", s.web)
	cocoa.Release(s.web)
	s.heading = mxLabel(root, cocoa.Rect{}, s.entry.Hostname(), 13, mxSemibold, mxColor(0xffffff, 1), false, 0)
	// Keep the end of a long domain visible and offer the whole host on hover.
	cocoa.Send(s.heading, "setLineBreakMode:", uint64(3)) // NSLineBreakByTruncatingHead
	cocoa.Send(s.heading, "setToolTip:", cocoa.String(s.entry.Hostname()))
	s.message = mxLabel(root, cocoa.Rect{}, "", 12, mxMedium, mxColor(0xffcd80, 1), false, 0)
	cocoa.Send(s.message, "setHidden:", true)
	button := func(label, image string) ID {
		b := cocoa.Send(cocoa.Class("NSButton"), "buttonWithTitle:target:action:", cocoa.String(""), s.delegate, cocoa.Sel("siteAction:"))
		cocoa.Send(b, "setBordered:", false)
		cocoa.Send(b, "setImagePosition:", uint64(1))
		cocoa.Send(b, "setContentTintColor:", mxColor(0xeeeeee, 1))
		setSiteSymbol(b, label, image)
		cocoa.Send(root, "addSubview:", b)
		s.buttons = append(s.buttons, b)
		return b
	}
	s.back = button("Back", "chevron.left")
	button("Open start page", "house")
	button("Open start page in browser", "arrow.up.right.square")
	s.size = button("Expand", "arrow.up.left.and.arrow.down.right")
	button("Collapse", "chevron.up")
}

func setSiteSymbol(button ID, label, symbol string) {
	cocoa.Send(button, "setImage:", mxSymbol(symbol, label, 14, mxMedium))
	cocoa.Send(button, "setToolTip:", cocoa.String(label))
	cocoa.Send(button, "setAccessibilityLabel:", cocoa.String(label))
}

func (s *islandSitePanel) layout() {
	f := siteFrame(s.screen, s.spec.Window, s.expanded)
	cocoa.Send(s.panel, "setFrame:display:", f, true)
	x := f.W - 12 - float64(len(s.buttons))*32
	cocoa.Send(s.heading, "setFrame:", cocoa.Rect{X: 18, Y: f.H - 31, W: x - 20, H: 20})
	for i, b := range s.buttons {
		cocoa.Send(b, "setFrame:", cocoa.Rect{X: x + 32*float64(i), Y: f.H - 36, W: 32, H: 30})
	}
	cocoa.Send(s.back, "setEnabled:", cocoa.Get[bool](s.web, "canGoBack"))
	if s.expanded {
		setSiteSymbol(s.size, "Compact view", "arrow.down.right.and.arrow.up.left")
	} else {
		setSiteSymbol(s.size, "Expand", "arrow.up.left.and.arrow.down.right")
	}
	h := f.H - 48
	if !cocoa.Get[bool](s.message, "isHidden") {
		h -= 26
		cocoa.Send(s.message, "setFrame:", cocoa.Rect{X: 18, Y: f.H - 62, W: f.W - 36, H: 19})
	}
	cocoa.Send(s.web, "setFrame:", cocoa.Rect{X: 6, Y: 6, W: f.W - 12, H: h})
	zoom := 1.
	if s.expanded {
		zoom = min(1, (f.W-12)/960)
	}
	cocoa.Send(s.web, "setPageZoom:", zoom)
	cocoa.Send(s.panel, "invalidateShadow")
}

// Read the displayed host and compare only the path. Never forward or log
// a redirect, a page title, a form value or a website credential.
func (s *islandSitePanel) locationChanged() {
	u := cocoa.Send(s.web, "URL")
	if !s.allows(u) {
		return
	}
	host := cocoa.GoString(cocoa.Send(u, "host"))
	cocoa.Send(s.heading, "setStringValue:", cocoa.String(host))
	cocoa.Send(s.heading, "setToolTip:", cocoa.String(host))
	path := cocoa.GoString(cocoa.Send(u, "path"))
	other := !strings.EqualFold(host, s.entry.Hostname()) || strings.TrimSuffix(path, "/") != strings.TrimSuffix(s.entry.Path, "/")
	if other != s.auxiliary {
		s.auxiliary, s.expanded = other, other
	}
	s.notice("")
}

func (s *islandSitePanel) action(button ID) {
	switch slices.Index(s.buttons, button) {
	case 0:
		if cocoa.Get[bool](s.web, "canGoBack") {
			cocoa.Send(s.web, "goBack")
		}
	case 1:
		s.start()
	case 2:
		ws := cocoa.Send(cocoa.Class("NSWorkspace"), "sharedWorkspace")
		if cocoa.Get[bool](ws, "openURL:", cocoa.URL(s.spec.URL)) {
			s.fold()
		} else {
			s.notice("Couldn’t open the browser.")
		}
	case 3:
		s.expanded = !s.expanded
		s.layout()
	case 4:
		s.fold()
	}
}

func siteDelegateClass() ID {
	// A cancelled navigation may finish after the user switches sites. Never
	// act on the new page in response to an old delegate callback.
	owns := func(web ID) bool { return currentSite != nil && currentSite.web == web }
	failed := func(self ID, _ cocoa.SEL, web, nav, e ID) {
		defer cocoa.Recover("site failed")
		if owns(web) && cocoa.Get[int64](e, "code") != -999 { // NSURLErrorCancelled
			currentSite.notice("Couldn’t load this page. Try the start page or your browser.")
		}
	}
	return cocoa.Define("OrbitSiteDelegate", "NSObject", []string{"WKNavigationDelegate", "WKUIDelegate"},
		cocoa.Method{Sel: "siteAction:", Fn: func(self ID, _ cocoa.SEL, button ID) {
			defer cocoa.Recover("site button")
			if currentSite != nil && self == currentSite.delegate && currentSite.shown {
				currentSite.action(button)
			}
		}},
		cocoa.Method{Sel: "observeValueForKeyPath:ofObject:change:context:", Fn: func(self ID, _ cocoa.SEL, key, web, change ID, ctx uintptr) {
			defer cocoa.Recover("site location")
			if owns(web) {
				currentSite.locationChanged()
			}
		}},
		cocoa.Method{Sel: "webView:decidePolicyForNavigationAction:decisionHandler:", Fn: func(self ID, _ cocoa.SEL, web, action, handler ID) {
			defer cocoa.Recover("site navigation")
			allow := false
			defer func() { cocoa.CallBlock(handler, boolPtr(allow)) }()
			if !owns(web) {
				return
			}
			target := cocoa.Send(action, "targetFrame")
			subframe := target != 0 && !cocoa.Get[bool](target, "isMainFrame")
			u := cocoa.Send(cocoa.Send(action, "request"), "URL")
			if !cocoa.Get[bool](action, "shouldPerformDownload") && target != 0 {
				if subframe {
					allow = cocoa.GoString(cocoa.Send(u, "scheme")) == "https" || cocoa.GoString(cocoa.Send(u, "absoluteString")) == "about:blank"
				} else {
					allow = currentSite.allows(u)
				}
			}
			if !allow && !subframe {
				currentSite.notice("This link needs a browser. Use Open start page in browser.")
			}
		}},
		cocoa.Method{Sel: "webView:decidePolicyForNavigationResponse:decisionHandler:", Fn: func(self ID, _ cocoa.SEL, web, response, handler ID) {
			defer cocoa.Recover("site response")
			allow := false
			defer func() { cocoa.CallBlock(handler, boolPtr(allow)) }()
			if !owns(web) {
				return
			}
			main := cocoa.Get[bool](response, "isForMainFrame")
			u := cocoa.Send(cocoa.Send(response, "response"), "URL")
			allow = cocoa.Get[bool](response, "canShowMIMEType") && (!main || currentSite.allows(u))
			if !allow && main {
				currentSite.notice("This page can’t open here. Try your browser.")
			}
		}},
		cocoa.Method{Sel: "webView:didFinishNavigation:", Fn: func(self ID, _ cocoa.SEL, web, nav ID) {
			defer cocoa.Recover("site loaded")
			if owns(web) {
				currentSite.locationChanged()
			}
		}},
		cocoa.Method{Sel: "webView:didFailNavigation:withError:", Fn: failed},
		cocoa.Method{Sel: "webView:didFailProvisionalNavigation:withError:", Fn: failed},
		cocoa.Method{Sel: "webViewWebContentProcessDidTerminate:", Fn: func(self ID, _ cocoa.SEL, web ID) {
			defer cocoa.Recover("site stopped")
			if owns(web) {
				currentSite.notice("Page closed. Use the home button to reopen it.")
			}
		}},
		// No file picker or capture permission from the dashboard. The default
		// UI delegate also declines requests to create new browser windows.
		cocoa.Method{Sel: "webView:runOpenPanelWithParameters:initiatedByFrame:completionHandler:", Fn: func(self ID, _ cocoa.SEL, web, params, frame, handler ID) {
			cocoa.CallBlock(handler, 0)
		}},
		cocoa.Method{Sel: "webView:requestMediaCapturePermissionForOrigin:initiatedByFrame:type:decisionHandler:", Fn: func(self ID, _ cocoa.SEL, web, origin, frame ID, typ int64, handler ID) {
			cocoa.CallBlock(handler, 2) // WKPermissionDecisionDeny
		}},
	)
}
