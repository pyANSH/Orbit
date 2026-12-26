// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"orbit/internal/cocoa"
)

// The quick launcher on macOS (launcher.go, PROTOCOL 23.4): a Spotlight / Raycast style panel. It is a borderless,
// non-activating NSPanel (OrbitLauncherPanel: may become key, so typing goes straight to the page, without
// activating Orbit — the app in front stays the active one and gets the keyboard back when the panel hides) at
// status level, on every Space and over full-screen apps, out of Command-` cycling and Mission Control. Its content
// is an NSBox filled with the theme's background and rounded, holding a WKWebView with the dashboard's delegate
// (navigation guard, new windows blocked) and a non-persistent WKWebsiteDataStore of its own, so the launcher's
// session never replaces the Orbit window's. It hides on Escape, on resigning key (another app or window taking the
// keyboard), on a click in another app (a global mouse monitor while shown: clicking the window of the app that is
// already active moves no key status of ours) and when the page asks (HideLauncher); the web view stays loaded
// while hidden and is freed after LauncherIdle, or at once on FreeLauncher (the page's session is gone). While held
// (HoldLauncher: Touch ID's prompt is up) neither resigning key nor a click elsewhere hides it, and it sits at the
// floating level, below the prompt; released, it is back at status level and key. The hot key itself is Carbon's
// (app_darwin.go, SetLauncherHotkey). All state lives on the main thread; the exported functions only queue work
// there.

const launcherRadius = 12 // corner radius, points

var launcher struct { // main thread only
	panel   ID         // OrbitLauncherPanel (retained)
	box     ID         // its content view: the rounded background (NSBox, held by the panel)
	web     ID         // the WKWebView (held by the box), 0 when freed
	del     ID         // OrbitLauncherDelegate (retained)
	clicks  ID         // the global mouse-down monitor while shown (retained), 0 otherwise
	onClick objc.Block // the monitor's handler
	h       int
	shown   bool
	gen     int       // bumps on every show / hide: an idle timer only frees the web view it was started for
	resign  time.Time // when it last hid on resigning key (the toggle's debounce)
	hold    time.Time // HoldLauncher: held until then (zero = not held)
	holdGen int       // bumps on every hold change: a lapse timer only ends the hold it was started for
	// activated: Orbit was not the active app when a hold began (Touch ID's prompt activates it, touchid_darwin.go):
	// the next hide, or the hold's end when it hid while held, deactivates it again (launcherReturnFocus), so the
	// app the user was in gets the keyboard back. Cleared without that when Orbit's window comes forward
	// (launcherHandOff: a row handed off to it).
	activated bool
}

// lnchHotkey counts launcher hotkey presses being handled (SetLauncherHotkey wraps onPress, which calls OpenLauncher
// on the same goroutine): a hotkey press never resigns the panel's key status, so the menu bar click's grace in
// OpenLauncher is not for it.
var lnchHotkey atomic.Int32

var launcherClassesOnce sync.Once

func defineLauncherClasses() {
	launcherClassesOnce.Do(func() {
		cocoa.Load("AppKit")
		// A borderless panel never becomes key on its own: this one does (typing), but never main.
		cocoa.Define("OrbitLauncherPanel", "NSPanel", nil,
			cocoa.Method{Sel: "canBecomeKeyWindow", Fn: func(self ID, _ cocoa.SEL) bool { return true }},
			cocoa.Method{Sel: "canBecomeMainWindow", Fn: func(self ID, _ cocoa.SEL) bool { return false }},
			// Escape the page let through (it normally handles Escape itself and asks to hide).
			cocoa.Method{Sel: "cancelOperation:", Fn: func(self ID, _ cocoa.SEL, sender ID) {
				defer cocoa.Recover("launcher escape")
				hideLauncher(false)
			}},
			cocoa.Method{Sel: "performKeyEquivalent:", Fn: func(self ID, _ cocoa.SEL, ev ID) bool {
				defer cocoa.Recover("launcher key equivalent")
				return panelKeyEquivalent(self, ev, func() { hideLauncher(false) })
			}},
		)
		cocoa.Define("OrbitLauncherDelegate", "NSObject", []string{"NSWindowDelegate"},
			cocoa.Method{Sel: "windowDidResignKey:", Fn: func(self ID, _ cocoa.SEL, note ID) {
				defer cocoa.Recover("launcher resign")
				hideLauncher(true)
			}},
		)
	})
}

// The panel's Command shortcuts. Orbit is rarely the active app while the panel is key, and its main menu
// (setMainMenu) is the only other place Command keys map to actions, so the panel handles them itself: the web view
// (and the page) first — WKWebView takes a Command key, asks the page, and resends it when the page let it through,
// where NSPanel's implementation then says NO — then the editing keys go to the first responder as the Edit menu
// would send them, and every other Command key is swallowed so the main menu never acts on the launcher (⌘Q would
// quit Orbit, ⌘H hide its windows, ⌘R reload the page). ⌘W hides it. Keys without Command keep their usual path.
var launcherEditActions = map[string]string{"x": "cut:", "c": "copy:", "v": "paste:", "a": "selectAll:", "z": "undo:"}

// kVK_ANSI_* of the editing keys, for layouts whose characters aren't Latin (⌘C on a Cyrillic layout).
var launcherEditKeyCodes = map[uint16]string{0x07: "x", 0x08: "c", 0x09: "v", 0x00: "a", 0x06: "z", 0x0D: "w"}

var (
	panelKeyEquivOnce sync.Once
	panelKeyEquivIMP  uintptr // -[NSPanel performKeyEquivalent:]
)

// The launcher and the hosted Island page are both non-activating WebKit panels.
func panelKeyEquivalent(self, ev ID, closePanel func()) bool {
	// NSPanel's implementation, called through its IMP rather than objc_msgSendSuper2 on the object's class: an
	// isa-swizzled (KVO) panel would make that call this method again.
	panelKeyEquivOnce.Do(func() {
		panelKeyEquivIMP = uintptr(cocoa.Send(cocoa.Class("NSPanel"), "instanceMethodForSelector:", cocoa.Sel("performKeyEquivalent:")))
	})
	if panelKeyEquivIMP != 0 {
		if r, _, _ := purego.SyscallN(panelKeyEquivIMP, uintptr(self), uintptr(cocoa.Sel("performKeyEquivalent:")), uintptr(ev)); r&0xff != 0 {
			return true
		}
	}
	const (
		shift = 1 << 17 // NSEventModifierFlagShift
		ctrl  = 1 << 18 // Control
		opt   = 1 << 19 // Option
		cmd   = 1 << 20 // Command
	)
	flags := cocoa.Get[uint64](ev, "modifierFlags") & (shift | ctrl | opt | cmd)
	if flags&cmd == 0 {
		return false
	}
	key := strings.ToLower(cocoa.GoString(cocoa.Send(ev, "charactersIgnoringModifiers")))
	if len(key) != 1 || key[0] < 'a' || key[0] > 'z' {
		key = launcherEditKeyCodes[cocoa.Get[uint16](ev, "keyCode")]
	}
	action := ""
	switch {
	case flags == cmd && key == "w":
		closePanel()
	case flags == cmd:
		action = launcherEditActions[key]
	case flags == cmd|shift && key == "z":
		action = "redo:"
	}
	if action != "" {
		cocoa.Send(cocoa.App(), "sendAction:to:from:", cocoa.Sel(action), ID(0), self)
	}
	return true
}

// OpenLauncher toggles the launcher. Non-blocking; WKWebView always exists, so there is always a launcher here.
func OpenLauncher(launch func() string) bool {
	hot := lnchHotkey.Load() > 0 // read here: the hotkey's goroutine is still in onPress, the main thread may not be
	cocoa.Async(func() {
		if launcher.shown {
			hideLauncher(false)
			return
		}
		// A click on the menu bar item resigns the panel's key status (hiding it) just before it asks to toggle:
		// that click was the closing one. Not for the hotkey: a press right after a click elsewhere hid it opens it.
		if !hot && time.Since(launcher.resign) < flyToggle {
			return
		}
		showLauncher(launch)
	})
	return true
}

// HideLauncher hides the launcher (Escape, after running something). Non-blocking; no-op when hidden.
func HideLauncher() { cocoa.Async(func() { hideLauncher(false) }) }

// SizeLauncher fits the panel to the page's content height (CSS px = points), keeping its top edge where it is.
func SizeLauncher(h int) {
	h = ClampLauncherH(h)
	cocoa.Async(func() {
		launcher.h = h
		if launcher.panel == 0 {
			return
		}
		f := cocoa.Get[cocoa.Rect](launcher.panel, "frame")
		if int(f.H) == h {
			return
		}
		top := f.Y + f.H // Cocoa y is bottom-up: the top stays, the bottom moves
		f.Y, f.H = top-float64(h), float64(h)
		cocoa.Send(launcher.panel, "setFrame:display:", f, true)
		cocoa.Send(launcher.panel, "invalidateShadow")
	})
}

// HoldLauncher keeps the launcher up while Touch ID's prompt has the keyboard (on), or ends that (off: back at status
// level and key if it still shows). A hold lapses after LauncherHoldMax. Non-blocking.
func HoldLauncher(on bool) {
	cocoa.Async(func() {
		launcher.holdGen++
		if !on {
			launcher.hold = time.Time{}
			launcherHoldSync(false)
			return
		}
		if launcher.hold.IsZero() {
			launcher.activated = launcher.activated || !cocoa.Get[bool](cocoa.App(), "isActive")
		}
		launcher.hold = time.Now().Add(LauncherHoldMax)
		launcherHoldSync(false)
		gen := launcher.holdGen
		cocoa.After(LauncherHoldMax.Milliseconds(), func() {
			if launcher.holdGen != gen {
				return
			}
			launcher.hold = time.Time{}
			launcherHoldSync(true)
		})
	})
}

// FreeLauncher hides the launcher and frees its web view now (the page's session is gone): the next OpenLauncher,
// even one right after this, loads launch() afresh. Non-blocking.
func FreeLauncher() {
	cocoa.Async(func() {
		launcher.hold = time.Time{}
		launcher.holdGen++
		hideLauncher(false)
		launcherHoldSync(false)
		freeLauncherWeb()
	})
}

// launcherHeld: a hold is on and hasn't lapsed. Main thread.
func launcherHeld() bool { return !launcher.hold.IsZero() && time.Now().Before(launcher.hold) }

// launcherLevel is the panel's window level: status (above other apps and the Dock), floating while held so the
// Touch ID prompt is never behind it.
func launcherLevel() int64 {
	if launcherHeld() {
		return 3 // NSFloatingWindowLevel
	}
	return 25 // NSStatusWindowLevel
}

// launcherHoldSync applies the hold to the panel: its level and, when the hold ended, the keyboard back in the page
// — or, when it lapsed with the panel no longer key (the user went elsewhere), hidden as resigning key would have.
func launcherHoldSync(lapsed bool) {
	if !launcherHeld() && !launcher.shown {
		launcherReturnFocus() // hidden while held (the hide skipped this): the prompt is gone now
	}
	if launcher.panel == 0 {
		return
	}
	cocoa.Send(launcher.panel, "setLevel:", launcherLevel())
	if launcherHeld() || !launcher.shown {
		return
	}
	if lapsed && !cocoa.Get[bool](launcher.panel, "isKeyWindow") {
		hideLauncher(true)
		return
	}
	cocoa.Send(launcher.panel, "makeKeyAndOrderFront:", ID(0))
	cocoa.Send(launcher.panel, "orderFrontRegardless")
	if launcher.web != 0 {
		cocoa.Send(launcher.panel, "makeFirstResponder:", launcher.web)
	}
}

// showLauncher creates the panel (once) and the web view (when there is none: first open, or freed), puts it on
// the screen the mouse is on and gives it the keyboard.
func showLauncher(launch func() string) {
	setupApp()
	if launcher.panel == 0 {
		newLauncherPanel()
	}
	if launcher.web == 0 {
		u := launch()
		if u == "" {
			return
		}
		setOrigin(u)
		// A non-persistent data store (one per web view): its own cookie jar, so the launcher's session never
		// replaces the Orbit window's.
		web := newWebViewStore(cocoa.Rect{W: LauncherW, H: float64(launcher.h)},
			cocoa.Send(cocoa.Class("WKWebsiteDataStore"), "nonPersistentDataStore"))
		cocoa.Send(web, "setValue:forKey:", cocoa.Send(cocoa.Class("NSNumber"), "numberWithBool:", false),
			cocoa.String("drawsBackground")) // the box's background shows until the page paints: no white flash
		cocoa.Send(web, "setWantsLayer:", true)
		if layer := cocoa.Send(web, "layer"); layer != 0 { // the page's corners follow the box's
			cocoa.Send(layer, "setCornerRadius:", float64(launcherRadius))
			cocoa.Send(layer, "setMasksToBounds:", true)
		}
		cocoa.Send(launcher.box, "setContentView:", web)
		cocoa.Release(web) // the box holds it
		launcher.web = web
		load(web, u)
	}
	cocoa.Send(launcher.panel, "setFrame:display:", launcherFrame(), true)
	cocoa.Send(launcher.panel, "setLevel:", launcherLevel())
	launcher.shown = true
	launcher.gen++
	cocoa.Send(launcher.panel, "makeKeyAndOrderFront:", ID(0)) // key without activating Orbit (non-activating)
	cocoa.Send(launcher.panel, "orderFrontRegardless")         // in front even while another app is active
	cocoa.Send(launcher.panel, "makeFirstResponder:", launcher.web)
	cocoa.Send(launcher.panel, "invalidateShadow")
	if launcher.clicks == 0 {
		// Mouse downs in other apps (a global monitor sees only those, and needs no Accessibility permission).
		const mask = 1<<1 | 1<<3 | 1<<25 // NSEventMask LeftMouseDown | RightMouseDown | OtherMouseDown
		launcher.clicks = cocoa.Retain(cocoa.Send(cocoa.Class("NSEvent"), "addGlobalMonitorForEventsMatchingMask:handler:",
			uint64(mask), launcher.onClick))
	}
}

// hideLauncher orders the panel out and frees the web view after LauncherIdle hidden. resigned: it lost the key
// status or the user clicked another app (remembered for OpenLauncher's toggle; ignored while held).
func hideLauncher(resigned bool) {
	if !launcher.shown || resigned && launcherHeld() {
		return
	}
	launcher.shown = false
	launcher.gen++
	if resigned {
		launcher.resign = time.Now()
	}
	if launcher.clicks != 0 {
		cocoa.Send(cocoa.Class("NSEvent"), "removeMonitor:", launcher.clicks)
		cocoa.Release(launcher.clicks)
		launcher.clicks = 0
	}
	cocoa.Send(launcher.panel, "orderOut:", ID(0)) // resigns key: windowDidResignKey: finds it hidden already
	launcherReturnFocus()
	gen := launcher.gen
	cocoa.After(LauncherIdle.Milliseconds(), func() {
		if launcher.gen != gen || launcher.shown {
			return
		}
		freeLauncherWeb()
	})
}

// launcherReturnFocus: Touch ID activated Orbit for the launcher (launcher.activated) and the launcher is gone with
// no hold left, so the app the user was in gets the keyboard back. Main thread.
func launcherReturnFocus() {
	if !launcher.activated || launcherHeld() {
		return
	}
	launcher.activated = false
	if cocoa.Get[bool](cocoa.App(), "isActive") {
		cocoa.Send(cocoa.App(), "deactivate")
	}
}

// launcherHandOff: Orbit's own window is coming forward (showWindow), so Orbit is meant to be the active app now; the
// launcher's hide (it resigns key to that window) must not deactivate it. Main thread.
func launcherHandOff() { launcher.activated = false }

// freeLauncherWeb releases the web view (the next show loads a fresh page). Main thread, panel hidden.
func freeLauncherWeb() {
	if launcher.web == 0 {
		return
	}
	cocoa.Send(launcher.web, "stopLoading")
	cocoa.Send(launcher.box, "setContentView:", ID(0)) // releases it (and its web content process)
	launcher.web = 0
}

// newLauncherPanel makes the panel and its rounded background (hidden, empty).
func newLauncherPanel() {
	defineLauncherClasses()
	if launcher.h == 0 {
		launcher.h = LauncherMinH // until the page reports its height
	}
	frame := cocoa.Rect{W: LauncherW, H: float64(launcher.h)}
	const style = 1 << 7 // NSWindowStyleMaskBorderless (0) | NSWindowStyleMaskNonactivatingPanel
	w := cocoa.Send(cocoa.Send(cocoa.Class("OrbitLauncherPanel"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
		frame, uint64(style), uint64(2), false) // NSBackingStoreBuffered
	cocoa.Send(w, "setReleasedWhenClosed:", false)
	cocoa.Send(w, "setTitle:", cocoa.String("Orbithread")) // VoiceOver names the window by it
	cocoa.Send(w, "setFloatingPanel:", true)               // sets the level itself (floating, 3): before setLevel:
	cocoa.Send(w, "setLevel:", launcherLevel())            // NSStatusWindowLevel: above other apps' windows and the Dock
	// canJoinAllSpaces | transient | ignoresCycle | fullScreenAuxiliary: on the Space the user is on, over
	// full-screen apps, hidden by Mission Control, not in Command-` cycling.
	cocoa.Send(w, "setCollectionBehavior:", uint64(1|1<<3|1<<6|1<<8))
	cocoa.Send(w, "setHidesOnDeactivate:", false) // it hides on resigning key itself (Orbit is rarely the active app)
	cocoa.Send(w, "setBecomesKeyOnlyIfNeeded:", false)
	cocoa.Send(w, "setMovableByWindowBackground:", false)
	cocoa.Send(w, "setMovable:", false)
	cocoa.Send(w, "setOpaque:", false)
	cocoa.Send(w, "setBackgroundColor:", cocoa.Send(cocoa.Class("NSColor"), "clearColor"))
	cocoa.Send(w, "setHasShadow:", true) // follows the rounded box (borderless windows shadow their opaque pixels)

	// The background: a custom NSBox draws a rounded fill in the theme's colour (mac.bg is dynamic: light / dark).
	box := cocoa.Send(cocoa.Send(cocoa.Class("NSBox"), "alloc"), "initWithFrame:", frame)
	cocoa.Send(box, "setBoxType:", uint64(4))       // NSBoxCustom
	cocoa.Send(box, "setTitlePosition:", uint64(0)) // NSNoTitle
	cocoa.Send(box, "setBorderWidth:", float64(0))
	cocoa.Send(box, "setCornerRadius:", float64(launcherRadius))
	cocoa.Send(box, "setFillColor:", mac.bg)
	cocoa.Send(box, "setContentViewMargins:", cocoa.Size{})
	cocoa.Send(box, "setAutoresizingMask:", uint64(2|16)) // follows the window
	cocoa.Send(w, "setContentView:", box)
	cocoa.Release(box) // the window holds it

	del := cocoa.Send(cocoa.Class("OrbitLauncherDelegate"), "new")
	cocoa.Send(w, "setDelegate:", del)
	launcher.panel, launcher.box, launcher.del = w, box, del
	// The global monitor's handler (AppKit copies it on every add; this one lives for the process).
	launcher.onClick = cocoa.Block(func(_ objc.Block, ev ID) {
		cocoa.Async(func() { hideLauncher(true) })
	})
}

// launcherFrame: LauncherW wide (at most the screen's width less a margin), the page's height, centred on the
// screen the mouse is on with the top LauncherTop down its visible area (below the menu bar, beside the Dock).
func launcherFrame() cocoa.Rect {
	vis := launcherScreen()
	w := min(float64(LauncherW), vis.W-32)
	h := float64(launcher.h)
	top := vis.Y + vis.H - math.Round(vis.H*LauncherTop) // Cocoa y is bottom-up
	return cocoa.Rect{X: math.Round(vis.X + (vis.W-w)/2), Y: top - h, W: w, H: h}
}

// launcherScreen is the visible frame (Cocoa coordinates) of the screen the mouse is on; the main screen's when
// none contains it.
func launcherScreen() cocoa.Rect {
	pt := cocoa.Get[cocoa.Point](cocoa.Class("NSEvent"), "mouseLocation")
	for _, s := range cocoa.Items(cocoa.Send(cocoa.Class("NSScreen"), "screens")) {
		// edges included: mouseLocation's y reaches f.Y + f.H at a screen's top
		if f := cocoa.Get[cocoa.Rect](s, "frame"); pt.X >= f.X && pt.X <= f.X+f.W && pt.Y >= f.Y && pt.Y <= f.Y+f.H {
			return cocoa.Get[cocoa.Rect](s, "visibleFrame")
		}
	}
	return cocoa.Get[cocoa.Rect](cocoa.Send(cocoa.Class("NSScreen"), "mainScreen"), "visibleFrame")
}
