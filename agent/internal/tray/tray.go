// SPDX-License-Identifier: GPL-3.0-or-later

// Package tray is the Windows notification-area icon (fyne.io/systray), the macOS menu bar item
// (tray_darwin.go: it also runs the Cocoa app) and the Linux StatusNotifierItem (tray_linux.go, fyne.io/systray).
// tray_stub.go blocks elsewhere.
//
//	Run(h Handler)  — blocks the calling (main) goroutine until Quit; calls h.OnReady once the icon exists.
//	SetTooltip(text string)
//	SetScenes(scenes []Scene) // rebuilds the "Scenes" submenu when the list changed
//	SetNotifications(unread int) // "Notifications (3)"
//	SetSendTargets(targets []Target) // the "Send clipboard to" submenu's devices (PROTOCOL 27.3)
//	SetSearchKey(name string) // the quick launcher's active hotkey next to "Quick search…" ("" = none; Windows)
//	SetRing(ico []byte, line string) // the battery ring as the icon and its tooltip line (nil = Orbit's icon; Windows)
//	SetOff(off bool) // "Turn Orbit off" becomes "Turn Orbit on" while Orbit is off (PROTOCOL 48.2)
//	SetCoding(shown, on bool) // the "Coding mode" items show (the feature is on) and its check (PROTOCOL 53; Windows, macOS)
//	SetSaver(on bool) // "Orbit power saver"'s check (PROTOCOL 18)
//	Quit()
package tray

// Handler wires the tray menu to the app (DESIGN.md "Tray").
type Handler struct {
	Icon            []byte // .ico bytes (agent/assets/icon.ico, embedded by the core)
	Tooltip         string
	OnReady         func()
	OnOpen          func() // double click and "Open Orbit" (also a single click when OnFlyout is nil)
	OnFlyout        func() // left click: the compact flyout above the tray (it toggles itself)
	OnNotifications func() // "Notifications": the window with the notification centre open
	OnSearch        func() // "Quick search…": the quick launcher (PROTOCOL 23.4); nil = no item
	OnLock          func()
	OnSleep         func()
	OnFindPhone     func()          // "Find my phone": ring every phone
	OnClipboard     func()          // "Send clipboard to" → "All phones"
	OnSendTo        func(id string) // "Send clipboard to" → a device (PROTOCOL 27.3)
	OnScene         func(id string) // a "Scenes" submenu entry
	OnPower         func()          // "Turn Orbit off" / "Turn Orbit on" (PROTOCOL 48.2); nil = no item
	OnCoding        func()          // "Coding mode" (a check item): on with no end, or off (PROTOCOL 53); nil = no items
	OnCodingFor     func()          // "Coding mode for 2 hours"
	OnSaver         func()          // "Orbit power saver" (a check item): on or off (PROTOCOL 18); nil = no item
	Autostart       func() bool
	SetAutostart    func(bool) error
	OnQuit          func() // "Quit Orbit": core shuts the server down; Run returns afterwards
	IconPNG         []byte // Linux: the tray icon as PNG (StatusNotifierItem pixmap)
	// macOS only:
	MenuIcon    []byte           // menu bar glyph (PNG, black + alpha: drawn as a template image)
	OnOpenURL   func(url string) // a URL opened with Orbit (tel: links), at launch or while running
	OnOpenShots func()           // "Open Phone Screenshots": the received-screenshots folder (PROTOCOL 31.3)
}

// powerLabel is the "Turn Orbit off" item's title.
func powerLabel(off bool) string {
	if off {
		return "Turn Orbithread on"
	}
	return "Turn Orbithread off"
}

// Scene is one entry of the "Scenes" submenu.
type Scene struct {
	ID, Name string
}

// Target is a device in the "Send clipboard to" submenu.
type Target struct {
	ID, Name string
}
