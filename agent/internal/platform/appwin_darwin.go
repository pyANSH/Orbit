// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"sync"

	"orbit/internal/cocoa"
)

// Phone app windows on macOS (appwin.go, PROTOCOL 20.6): each one a titled NSWindow with a WKWebView like the
// dashboard window's (window_darwin.go: the same delegate, so the same navigation guard, and the default website data
// store, so the same cookies). Its frame is remembered per phone and app (an autosave name made from both). The
// shape lock is AppKit's contentAspectRatio, set to the whole content area's proportions at the size the shape
// fits: with a toolbar (pads) that is close but not exact while dragging, so the window snaps to the exact shape when
// the drag ends (windowDidEndLiveResize:). Orbit stays a regular app (Dock icon, menu bar) while any of them is open.
// All AppKit state lives on the main thread; the exported functions only queue work there.

// appMacOpen: the ids of the open app windows (any goroutine).
var appMacOpen struct {
	sync.Mutex
	ids map[string]bool
}

type appMacWin struct {
	id      string
	device  string
	pkg     string
	window  ID // NSWindow (retained)
	web     ID // its WKWebView
	waiting bool
	shape   *AppShape
}

var (
	appMacByID  = map[string]*appMacWin{} // main thread
	appMacClass sync.Once
	appMacDel   ID // OrbitAppWindowDelegate
)

const appMacStyle = 1 | 2 | 4 | 8 // titled, closable, miniaturizable, resizable

// AppWindowsNative: WKWebView is always there.
func AppWindowsNative() bool { return true }

// OpenAppWindow opens a phone app window at a.URL. Non-blocking.
func OpenAppWindow(a AppWindow) bool {
	appMacOpen.Lock()
	if appMacOpen.ids == nil {
		appMacOpen.ids = map[string]bool{}
	}
	appMacOpen.ids[a.Win] = true
	appMacOpen.Unlock()
	cocoa.Async(func() {
		defer appMacOpened(a.Win)
		defer cocoa.Recover("app window")
		openAppMac(a)
	})
	return true
}

// appMacOpened: a window that couldn't be made is forgotten, and the server told, so it doesn't count as open.
func appMacOpened(win string) {
	if appMacByID[win] != nil {
		return
	}
	appMacOpen.Lock()
	delete(appMacOpen.ids, win)
	appMacOpen.Unlock()
	appWindowGone(win)
}

// SetAppWindow queues op for the window win; false when it isn't open (any more). Non-blocking.
func SetAppWindow(win string, op AppWindowOp) bool {
	appMacOpen.Lock()
	ok := appMacOpen.ids[win]
	appMacOpen.Unlock()
	if !ok {
		return false
	}
	cocoa.Async(func() {
		defer cocoa.Recover("app window")
		if a := appMacByID[win]; a != nil {
			a.apply(op)
		}
	})
	return true
}

func defineAppMacClass() {
	appMacClass.Do(func() {
		cls := cocoa.Define("OrbitAppWindowDelegate", "NSObject", []string{"NSWindowDelegate"},
			cocoa.Method{Sel: "windowWillClose:", Fn: func(self ID, _ cocoa.SEL, note ID) {
				defer cocoa.Recover("app window close")
				appMacClosed(cocoa.Send(note, "object"))
			}},
			cocoa.Method{Sel: "windowDidEndLiveResize:", Fn: func(self ID, _ cocoa.SEL, note ID) {
				defer cocoa.Recover("app window resize")
				if a := appMacOf(cocoa.Send(note, "object")); a != nil {
					a.fitShape()
				}
			}},
		)
		appMacDel = cocoa.Send(cls, "new")
	})
}

func appMacOf(w ID) *appMacWin {
	for _, a := range appMacByID {
		if a.window == w {
			return a
		}
	}
	return nil
}

// appMacName is the autosave name the window's frame is remembered under.
func appMacName(device, pkg string) string { return "OrbitApp-" + appPlaceKey(device, pkg) }

// orbitScreenFrame is the visible frame of the screen the Orbit window is on, else the main screen's.
func orbitScreenFrame() cocoa.Rect {
	var scr ID
	if mac.window != 0 {
		scr = cocoa.Send(mac.window, "screen")
	}
	if scr == 0 {
		scr = cocoa.Send(cocoa.Class("NSScreen"), "mainScreen")
	}
	return cocoa.Get[cocoa.Rect](scr, "visibleFrame")
}

// titleBarH is the height a titled window adds above its content (points).
func titleBarH() float64 {
	f := cocoa.Get[cocoa.Rect](cocoa.Class("NSWindow"), "frameRectForContentRect:styleMask:", cocoa.Rect{W: 100, H: 100}, uint64(appMacStyle))
	return f.H - 100
}

func openAppMac(a AppWindow) {
	if appMacByID[a.Win] != nil {
		return
	}
	setupApp()
	setOrigin(a.URL)
	defineAppMacClass()
	cssW, cssH := a.W, a.H
	if cssW <= 0 || cssH <= 0 {
		cssW, cssH = appDefW, appDefH
	}
	vis := orbitScreenFrame()
	cw, ch := fitClient(int32(cssW), int32(cssH), appMinW, appMinH, int32(vis.W), int32(vis.H-titleBarH()))
	content := cocoa.Rect{W: float64(cw), H: float64(ch)}
	w := cocoa.Send(cocoa.Send(cocoa.Class("NSWindow"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
		content, uint64(appMacStyle), uint64(2), false) // NSBackingStoreBuffered
	cocoa.Send(w, "setReleasedWhenClosed:", false)
	title := a.Title
	if title == "" {
		title = "Orbithread"
	}
	cocoa.Send(w, "setTitle:", cocoa.String(title))
	cocoa.Send(w, "setBackgroundColor:", mac.bg)
	cocoa.Send(w, "setContentMinSize:", cocoa.Size{W: appMinW, H: appMinH})
	cocoa.Send(w, "setTabbingMode:", int64(2)) // NSWindowTabbingModeDisallowed
	name := appMacName(a.Device, a.Pkg)
	if !cocoa.Get[bool](w, "setFrameUsingName:", cocoa.String(name)) || cocoa.Send(w, "screen") == 0 {
		// not remembered, or off every screen now: centred on the Orbit window's screen
		f := cocoa.Get[cocoa.Rect](w, "frame")
		cocoa.Send(w, "setFrameOrigin:", cocoa.Point{X: vis.X + (vis.W-f.W)/2, Y: vis.Y + (vis.H-f.H)/2})
	}
	cocoa.Send(w, "setFrameAutosaveName:", cocoa.String(name)) // size and position survive restarts
	cocoa.Send(w, "setDelegate:", appMacDel)
	web := newWebView(content)
	cocoa.Send(w, "setContentView:", web)
	cocoa.Release(web) // the window holds it
	am := &appMacWin{id: a.Win, device: a.Device, pkg: a.Pkg, window: w, web: web, waiting: true}
	appMacByID[a.Win] = am
	load(web, a.URL)
	cocoa.After(firstPaintWait, func() {
		if appMacByID[a.Win] == am && am.waiting {
			am.show()
		}
	})
}

// appMacLoaded: a web view finished loading (window_darwin.go): an app window waiting for its first paint shows.
func appMacLoaded(web ID) {
	for _, a := range appMacByID {
		if a.web == web && a.waiting {
			a.show()
		}
	}
}

func (a *appMacWin) show() {
	a.waiting = false
	cocoa.SetPolicy(cocoa.PolicyRegular)
	if cocoa.Get[bool](a.window, "isMiniaturized") {
		cocoa.Send(a.window, "deminiaturize:", ID(0))
	}
	cocoa.Send(a.window, "makeKeyAndOrderFront:", ID(0))
	cocoa.Activate()
}

// apply carries out one AppWindowOp (main thread).
func (a *appMacWin) apply(op AppWindowOp) {
	w := a.window
	if op.Title != nil {
		t := *op.Title
		if t == "" {
			t = "Orbithread"
		}
		cocoa.Send(w, "setTitle:", cocoa.String(t))
	}
	if op.Top != nil {
		level := int64(normalWindowLevel)
		if *op.Top {
			level = floatingWindowLevel
		}
		cocoa.Send(w, "setLevel:", level)
	}
	if op.Lock {
		a.shape = nil
		if op.Shape != nil && op.Shape.W > 0 && op.Shape.H > 0 {
			s := *op.Shape
			a.shape = &s
			a.fitShape()
		} else {
			cocoa.Send(w, "setContentResizeIncrements:", cocoa.Size{W: 1, H: 1}) // clears the aspect ratio
		}
	}
	if op.Size[0] > 0 && op.Size[1] > 0 {
		vis := cocoa.Get[cocoa.Rect](a.screen(), "visibleFrame")
		cw, ch := fitClient(int32(min(op.Size[0], 1<<15)), int32(min(op.Size[1], 1<<15)), appMinW, appMinH, int32(vis.W), int32(vis.H-titleBarH()))
		a.setContent(cw, ch, vis)
	}
	if op.Raise {
		a.show()
	}
	if op.Close {
		cocoa.Send(w, "close") // windowWillClose: tears down
	}
}

func (a *appMacWin) screen() ID {
	if s := cocoa.Send(a.window, "screen"); s != 0 {
		return s
	}
	return cocoa.Send(cocoa.Class("NSScreen"), "mainScreen")
}

// fitShape gives the window its shape now, keeping the content's height where it can, and sets AppKit's aspect
// ratio for the next drag. A window in full screen or minimised is left alone (the page letterboxes).
func (a *appMacWin) fitShape() {
	w := a.window
	if a.shape == nil || cocoa.Get[bool](w, "isMiniaturized") || cocoa.Get[uint64](w, "styleMask")&(1<<14) != 0 { // NSWindowStyleMaskFullScreen
		return
	}
	vis := cocoa.Get[cocoa.Rect](a.screen(), "visibleFrame")
	c := cocoa.Get[cocoa.Rect](w, "contentRectForFrameRect:", cocoa.Get[cocoa.Rect](w, "frame"))
	cw, ch := shapeClient(int32(c.H), *a.shape, 96, appMinW, appMinH, int32(vis.W), int32(vis.H-titleBarH()))
	if cw != int32(c.W) || ch != int32(c.H) {
		a.setContent(cw, ch, vis)
	}
	cocoa.Send(w, "setContentAspectRatio:", cocoa.Size{W: float64(cw), H: float64(ch)})
}

// setContent sets the content area to cw×ch points, keeping the window's top-left corner, inside vis.
func (a *appMacWin) setContent(cw, ch int32, vis cocoa.Rect) {
	w := a.window
	f := cocoa.Get[cocoa.Rect](w, "frame")
	n := cocoa.Get[cocoa.Rect](w, "frameRectForContentRect:", cocoa.Rect{W: float64(cw), H: float64(ch)})
	n.X, n.Y = f.X, f.Y+f.H-n.H // Cocoa y is bottom-up: the top stays
	n.X = max(vis.X, min(n.X, vis.X+vis.W-n.W))
	n.Y = max(vis.Y, min(n.Y, vis.Y+vis.H-n.H))
	cocoa.Send(w, "setFrame:display:animate:", n, true, false)
}

// appMacClosed frees a closed app window's web view (its page and stream end); Orbit goes back to the menu bar when
// no window of its is left.
func appMacClosed(w ID) {
	a := appMacOf(w)
	if a == nil {
		return
	}
	delete(appMacByID, a.id)
	appMacOpen.Lock()
	delete(appMacOpen.ids, a.id)
	appMacOpen.Unlock()
	cocoa.Send(a.web, "stopLoading")
	cocoa.Send(w, "setDelegate:", ID(0))
	cocoa.Send(w, "saveFrameUsingName:", cocoa.String(appMacName(a.device, a.pkg)))
	cocoa.Send(w, "setFrameAutosaveName:", cocoa.String("")) // the name is free for the app's next window
	if mac.window == 0 && popMac.window == 0 && len(appMacByID) == 0 {
		cocoa.SetPolicy(cocoa.PolicyAccessory)
	}
	cocoa.Async(func() { cocoa.Release(w) }) // not inside its own delegate callback
	appWindowGone(a.id)
}
