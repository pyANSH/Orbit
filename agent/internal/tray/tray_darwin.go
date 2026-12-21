// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package tray

import (
	"log"
	"slices"
	"strconv"
	"sync"

	"orbit/internal/cocoa"
)

// The macOS menu bar item. Run also runs the Cocoa app (NSApp) on the main thread: a click on the item opens the
// flyout (OnFlyout), a right click or Control-click the menu. Relaunching Orbit from Finder or Spotlight while it
// runs opens the window (OnOpen); tel: links come in through OnOpenURL.

type ID = cocoa.ID

var (
	mu       sync.Mutex
	h        Handler
	running  bool // NSApp run entered
	ready    bool // the item and its menu exist
	quitting bool
	tip      string

	item      ID // NSStatusItem
	menu      ID // its NSMenu
	notifItem ID
	powerItem ID // "Turn Orbit off" / "Turn Orbit on" (PROTOCOL 48.2)
	offNow    bool

	codingItem  ID // "Coding Mode" (checked while on) and "Coding Mode for 2 Hours" (PROTOCOL 53)
	codingFor   ID
	codingShown bool // last SetCoding
	codingOn    bool
	saverItem   ID   // "Orbit Power Saver" (checked while on, PROTOCOL 18)
	saverOn     bool // last SetSaver
	autoItem    ID
	scenes      ID // the "Scenes" submenu
	sendMenu    ID // the "Send Clipboard To" submenu (PROTOCOL 27.3)
	target      ID // OrbitTrayTarget: menu actions and clicks

	notifN     int
	scenesWant []Scene
	scenesHave []Scene
	scenesOK   bool
	sendWant   []Target
	sendHave   []Target
	sendOK     bool

	actions = map[int]func(){} // menu item tag → handler (main thread only)
	nextTag = 1
)

// Run shows the menu bar item and runs the app until Quit. Call it on the main goroutine.
func Run(handler Handler) {
	mu.Lock()
	h = handler
	if tip == "" {
		tip = handler.Tooltip
	}
	if quitting {
		mu.Unlock()
		return
	}
	running = true
	mu.Unlock()

	app := cocoa.App()
	cocoa.SetPolicy(cocoa.PolicyAccessory) // Info.plist says LSUIElement too; this covers an unbundled binary
	delegate := cocoa.Send(appDelegateClass(), "new")
	cocoa.Send(app, "setDelegate:", delegate)
	cocoa.Run()

	mu.Lock()
	running, ready = false, false
	mu.Unlock()
	if item != 0 {
		cocoa.Send(cocoa.Send(cocoa.Class("NSStatusBar"), "systemStatusBar"), "removeStatusItem:", item)
	}
}

// ---- the app delegate ----------------------------------------------------------------------------------------

func appDelegateClass() ID {
	return cocoa.Define("OrbitAppDelegate", "NSObject", []string{"NSApplicationDelegate"},
		cocoa.Method{Sel: "applicationDidFinishLaunching:", Fn: func(self ID, _ cocoa.SEL, note ID) {
			defer cocoa.Recover("launch")
			build()
		}},
		// Opened again (Finder, Spotlight, Dock) while running: show the window.
		cocoa.Method{Sel: "applicationShouldHandleReopen:hasVisibleWindows:", Fn: func(self ID, _ cocoa.SEL, app ID, visible bool) bool {
			call(h.OnOpen)
			return false
		}},
		cocoa.Method{Sel: "application:openURLs:", Fn: func(self ID, _ cocoa.SEL, app, urls ID) {
			defer cocoa.Recover("open URLs")
			for _, u := range cocoa.Items(urls) {
				s := cocoa.GoString(cocoa.Send(u, "absoluteString"))
				if f := h.OnOpenURL; f != nil && s != "" {
					go f(s)
				}
			}
		}},
		// A terminate request from outside (log out, shut down, Quit in the Dock or Activity Monitor): shut the server
		// down first, then let AppKit end the process. Orbit's own Quit stops the loop instead (Run returns).
		cocoa.Method{Sel: "applicationShouldTerminate:", Fn: func(self ID, _ cocoa.SEL, app ID) uint64 {
			go func() {
				if h.OnQuit != nil {
					h.OnQuit()
				}
				cocoa.Async(func() { cocoa.Send(cocoa.App(), "replyToApplicationShouldTerminate:", true) })
			}()
			return 2 // NSTerminateLater
		}},
		// Right-click on the Dock icon (while the window is open): the Jump List's tasks and devices.
		cocoa.Method{Sel: "applicationDockMenu:", Fn: func(self ID, _ cocoa.SEL, app ID) ID {
			return cocoa.DockMenu()
		}},
		cocoa.Method{Sel: "applicationShouldTerminateAfterLastWindowClosed:", Fn: func(self ID, _ cocoa.SEL, app ID) bool {
			return false
		}},
	)
}

// targetClass receives menu item actions (act:), clicks on the menu bar item (click:) and refreshes the menu
// right before it opens (menuNeedsUpdate:, NSMenuDelegate).
func targetClass() ID {
	return cocoa.Define("OrbitTrayTarget", "NSObject", []string{"NSMenuDelegate"},
		cocoa.Method{Sel: "act:", Fn: func(self ID, _ cocoa.SEL, sender ID) {
			defer cocoa.Recover("menu")
			if f := actions[cocoa.Get[int](sender, "tag")]; f != nil {
				f()
			}
		}},
		cocoa.Method{Sel: "click:", Fn: func(self ID, _ cocoa.SEL, sender ID) {
			defer cocoa.Recover("click")
			clicked()
		}},
		cocoa.Method{Sel: "menuNeedsUpdate:", Fn: func(self ID, _ cocoa.SEL, m ID) {
			defer cocoa.Recover("menu update")
			cocoa.Send(autoItem, "setState:", onOff(autostart()))
		}},
	)
}

// ---- building the item and menu (main thread) ----------------------------------------------------------------

func build() {
	target = cocoa.Send(targetClass(), "new")
	bar := cocoa.Send(cocoa.Class("NSStatusBar"), "systemStatusBar")
	item = cocoa.Retain(cocoa.Send(bar, "statusItemWithLength:", float64(-1))) // NSVariableStatusItemLength
	cocoa.Send(item, "setAutosaveName:", cocoa.String("dev.orbit.menubar"))    // keeps a Command-dragged position
	btn := cocoa.Send(item, "button")
	if img := cocoa.Image(h.MenuIcon, cocoa.Size{W: 18, H: 18}); img != 0 {
		cocoa.Send(img, "setTemplate:", true) // follows light/dark menu bars and the highlight
		cocoa.Send(btn, "setImage:", img)
	} else {
		cocoa.Send(btn, "setTitle:", cocoa.String("Orbithread"))
	}
	cocoa.Send(btn, "setTarget:", target)
	cocoa.Send(btn, "setAction:", cocoa.Sel("click:"))
	cocoa.Send(btn, "sendActionOn:", uint64(1<<2|1<<4)) // left and right mouse up
	cocoa.SetStatusButton(btn)

	menu = cocoa.Retain(newMenu())
	cocoa.Send(menu, "setDelegate:", target)
	add(menu, "Open Orbithread", "o", h.OnOpen)
	if h.OnSearch != nil {
		add(menu, "Quick Search…", "", h.OnSearch) // the quick launcher (PROTOCOL 23.4)
	}
	notifItem = add(menu, notifLabel(0), "", h.OnNotifications)
	sep(menu)
	add(menu, "Lock Screen", "", h.OnLock)
	add(menu, "Sleep", "", h.OnSleep)
	sc := add(menu, "Shortcuts", "", nil)
	scenes = cocoa.Retain(newMenu())
	cocoa.Send(sc, "setSubmenu:", scenes)
	sep(menu)
	add(menu, "Find My Phone", "", h.OnFindPhone)
	if h.OnOpenShots != nil {
		add(menu, "Open Phone Screenshots", "", h.OnOpenShots) // no Finder sidebar pin on macOS (PROTOCOL 31.3)
	}
	st := add(menu, "Send Clipboard To", "", nil)
	sendMenu = cocoa.Retain(newMenu())
	cocoa.Send(st, "setSubmenu:", sendMenu)
	if h.OnCoding != nil {
		ci := add(menu, "Coding Mode", "", h.OnCoding)
		cf := add(menu, "Coding Mode for 2 Hours", "", h.OnCodingFor)
		mu.Lock()
		codingItem, codingFor = ci, cf
		mu.Unlock()
	}
	if h.OnSaver != nil {
		si := add(menu, "Orbithread Power Saver", "", h.OnSaver)
		mu.Lock()
		saverItem = si
		mu.Unlock()
	}
	sep(menu)
	if h.OnPower != nil {
		mu.Lock()
		off := offNow
		mu.Unlock()
		it := add(menu, powerLabel(off), "", h.OnPower)
		mu.Lock()
		powerItem = it
		mu.Unlock()
		sep(menu)
	}
	autoItem = add(menu, "Open at Login", "", nil)
	setAction(autoItem, func() {
		on := !autostart()
		go func() {
			if h.SetAutostart != nil {
				if err := h.SetAutostart(on); err != nil {
					log.Printf("tray: open at login: %v", err)
				}
			}
		}()
	})
	add(menu, "Quit Orbithread", "q", func() {
		go func() {
			if h.OnQuit != nil {
				h.OnQuit()
			}
			Quit()
		}()
	})

	mu.Lock()
	ready = true
	applyScenesLocked()
	applySendLocked()
	cocoa.Send(notifItem, "setTitle:", cocoa.String(notifLabel(notifN)))
	if powerItem != 0 {
		cocoa.Send(powerItem, "setTitle:", cocoa.String(powerLabel(offNow)))
	}
	applyCoding(codingItem, codingFor, codingShown, codingOn)
	if saverItem != 0 {
		cocoa.Send(saverItem, "setState:", onOff(saverOn))
	}
	cocoa.Send(btn, "setToolTip:", cocoa.String(orDefault(tip)))
	q := quitting
	mu.Unlock()
	if q {
		cocoa.Stop()
		return
	}
	if h.OnReady != nil {
		h.OnReady()
	}
}

// clicked: a click opens the flyout (it toggles itself); a right click or Control-click shows the menu.
func clicked() {
	ev := cocoa.Send(cocoa.App(), "currentEvent")
	typ := cocoa.Get[uint64](ev, "type")
	ctrl := cocoa.Get[uint64](ev, "modifierFlags")&(1<<18) != 0   // NSEventModifierFlagControl
	if typ == 4 || ctrl || h.OnFlyout == nil && h.OnOpen == nil { // NSEventTypeRightMouseUp
		showMenu()
		return
	}
	if h.OnFlyout != nil {
		call(h.OnFlyout)
	} else {
		call(h.OnOpen)
	}
}

// showMenu pops the menu under the item the way AppKit does for a menu-only item (highlight included).
func showMenu() {
	cocoa.Send(item, "setMenu:", menu)
	cocoa.Send(cocoa.Send(item, "button"), "performClick:", ID(0))
	cocoa.Send(item, "setMenu:", ID(0))
}

func newMenu() ID {
	m := cocoa.Send(cocoa.Send(cocoa.Class("NSMenu"), "alloc"), "initWithTitle:", cocoa.String(""))
	cocoa.Send(m, "setAutoenablesItems:", false)
	return cocoa.Send(m, "autorelease")
}

// add appends an item; key is its Command-key equivalent shown in the menu ("" = none). f runs off the main
// thread (handlers may block: Sleep returns only after the Mac wakes up).
func add(m ID, title, key string, f func()) ID {
	it := cocoa.Send(cocoa.Send(cocoa.Class("NSMenuItem"), "alloc"), "initWithTitle:action:keyEquivalent:",
		cocoa.String(title), cocoa.Sel("act:"), cocoa.String(key))
	cocoa.Send(it, "setTarget:", target)
	if f != nil {
		setAction(it, func() { call(f) })
	}
	cocoa.Send(m, "addItem:", it)
	cocoa.Release(it)
	return it
}

func setAction(it ID, f func()) {
	tag := nextTag
	nextTag++
	actions[tag] = f
	cocoa.Send(it, "setTag:", int64(tag))
}

func sep(m ID) { cocoa.Send(m, "addItem:", cocoa.Send(cocoa.Class("NSMenuItem"), "separatorItem")) }

func onOff(b bool) int64 {
	if b {
		return 1 // NSControlStateValueOn
	}
	return 0
}

func call(f func()) {
	if f != nil {
		go f()
	}
}

func autostart() bool { return h.Autostart != nil && h.Autostart() }

func orDefault(s string) string {
	if s == "" {
		return "Orbithread"
	}
	return s
}

// ---- updates from the app (any goroutine) --------------------------------------------------------------------

// SetScenes sets the "Scenes" submenu; may be called before or after the item exists. Cheap when unchanged.
func SetScenes(list []Scene) {
	mu.Lock()
	scenesWant = slices.Clone(list)
	r := ready
	mu.Unlock()
	if r {
		cocoa.Async(func() {
			mu.Lock()
			defer mu.Unlock()
			applyScenesLocked()
		})
	}
}

// applyScenesLocked rebuilds the submenu entries. Main thread, caller holds mu.
func applyScenesLocked() {
	if scenes == 0 || (scenesOK && slices.Equal(scenesWant, scenesHave)) {
		return
	}
	for _, it := range cocoa.Items(cocoa.Send(scenes, "itemArray")) {
		delete(actions, cocoa.Get[int](it, "tag"))
	}
	cocoa.Send(scenes, "removeAllItems")
	if len(scenesWant) == 0 {
		it := add(scenes, "No Shortcuts Yet", "", nil)
		cocoa.Send(it, "setEnabled:", false)
	}
	for _, sc := range scenesWant {
		id, run := sc.ID, h.OnScene
		add(scenes, sc.Name, "", func() {
			if run != nil {
				run(id)
			}
		})
	}
	scenesHave, scenesOK = slices.Clone(scenesWant), true
}

// SetSendTargets sets the devices of the "Send Clipboard To" submenu (after "All Phones"). Cheap when unchanged.
func SetSendTargets(list []Target) {
	mu.Lock()
	sendWant = slices.Clone(list)
	r := ready
	mu.Unlock()
	if r {
		cocoa.Async(func() {
			mu.Lock()
			defer mu.Unlock()
			applySendLocked()
		})
	}
}

// applySendLocked rebuilds the submenu: "All Phones", then the devices. Main thread, caller holds mu.
func applySendLocked() {
	if sendMenu == 0 || (sendOK && slices.Equal(sendWant, sendHave)) {
		return
	}
	for _, it := range cocoa.Items(cocoa.Send(sendMenu, "itemArray")) {
		delete(actions, cocoa.Get[int](it, "tag"))
	}
	cocoa.Send(sendMenu, "removeAllItems")
	add(sendMenu, "All Phones", "", h.OnClipboard)
	for _, t := range sendWant {
		id, run := t.ID, h.OnSendTo
		add(sendMenu, t.Name, "", func() {
			if run != nil {
				run(id)
			}
		})
	}
	sendHave, sendOK = slices.Clone(sendWant), true
}

// SetSearchKey: the menu doesn't show the quick launcher's hotkey on macOS (a key equivalent there would also act
// while the menu is open); Settings shows it.
func SetSearchKey(string) {}

// SetRing: the battery ring in the taskbar is Windows only (docs/SYNC.md 2e).
func SetRing([]byte, string) {}

// SetNotifications shows the unread phone notifications in the menu.
func SetNotifications(unread int) {
	mu.Lock()
	if unread == notifN {
		mu.Unlock()
		return
	}
	notifN = unread
	r := ready
	mu.Unlock()
	if r {
		cocoa.Async(func() { cocoa.Send(notifItem, "setTitle:", cocoa.String(notifLabel(unread))) })
	}
}

func notifLabel(n int) string {
	switch {
	case n <= 0:
		return "Notifications"
	case n > 99:
		return "Notifications (99+)"
	}
	return "Notifications (" + strconv.Itoa(n) + ")"
}

// SetTooltip sets the item's help tag (shown on hover).
func SetTooltip(text string) {
	mu.Lock()
	tip = text
	r := ready
	mu.Unlock()
	if r {
		cocoa.Async(func() { cocoa.Send(cocoa.Send(item, "button"), "setToolTip:", cocoa.String(orDefault(text))) })
	}
}

// Quit removes the item and makes Run return. Safe to call any time, any number of times.
func Quit() {
	mu.Lock()
	quitting = true
	r := running
	mu.Unlock()
	if r {
		cocoa.Stop()
	}
}

// SetOff relabels "Turn Orbit off" while Orbit is off; may be called before or after the item exists.
func SetOff(off bool) {
	mu.Lock()
	offNow = off
	r, it := ready, powerItem
	mu.Unlock()
	if r && it != 0 {
		cocoa.Async(func() { cocoa.Send(it, "setTitle:", cocoa.String(powerLabel(off))) })
	}
}

// SetCoding shows or hides the "Coding Mode" items and checks the first while the mode is on; may be called before
// or after the items exist.
func SetCoding(shown, on bool) {
	mu.Lock()
	codingShown, codingOn = shown, on
	r, ci, cf := ready, codingItem, codingFor
	mu.Unlock()
	if r {
		cocoa.Async(func() { applyCoding(ci, cf, shown, on) })
	}
}

// applyCoding (main thread).
func applyCoding(ci, cf ID, shown, on bool) {
	if ci == 0 {
		return
	}
	cocoa.Send(ci, "setHidden:", !shown)
	cocoa.Send(cf, "setHidden:", !shown)
	cocoa.Send(ci, "setState:", onOff(on))
}

// SetSaver checks "Orbit Power Saver" while it is on; may be called before or after the item exists.
func SetSaver(on bool) {
	mu.Lock()
	saverOn = on
	r, si := ready, saverItem
	mu.Unlock()
	if r && si != 0 {
		cocoa.Async(func() { cocoa.Send(si, "setState:", onOff(on)) })
	}
}
