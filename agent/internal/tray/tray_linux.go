// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package tray

// The Linux tray icon: a StatusNotifierItem with a D-Bus menu (fyne.io/systray, pure Go over godbus). KDE Plasma,
// Cinnamon, XFCE and Ubuntu's GNOME (the AppIndicator extension, on by default) show it; plain GNOME needs the
// "AppIndicator and KStatusNotifierItem Support" extension. Without a tray host Orbit keeps running: the dashboard
// opens from the app menu (a second launch shows it).

import (
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"fyne.io/systray"
)

var (
	mu       sync.Mutex
	ready    bool // icon and menu exist
	started  bool // systray.Run entered
	quitting bool
	tip      string
	syncAuto func()

	scenesItem *systray.MenuItem
	sceneKids  []*systray.MenuItem
	scenesWant []Scene
	scenesHave []Scene
	scenesOK   bool
	onScene    func(id string)

	sendItem *systray.MenuItem
	sendKids []*systray.MenuItem
	sendWant []Target
	sendHave []Target
	sendOK   bool
	onSendTo func(id string)

	notifItem *systray.MenuItem
	powerItem *systray.MenuItem // "Turn Orbit off" / "Turn Orbit on" (PROTOCOL 48.2)
	offNow    bool
	notifN    int
)

// Run shows the tray icon and blocks until Quit.
func Run(h Handler) {
	mu.Lock()
	if tip == "" {
		tip = h.Tooltip
	}
	if quitting {
		mu.Unlock()
		return
	}
	started = true
	mu.Unlock()

	systray.Run(func() { onReady(h) }, nil)

	mu.Lock()
	started, ready, syncAuto = false, false, nil
	scenesItem, sceneKids, scenesHave, scenesOK = nil, nil, nil, false
	sendItem, sendKids, sendHave, sendOK = nil, nil, nil, false
	notifItem = nil
	mu.Unlock()
}

func onReady(h Handler) {
	icon := h.IconPNG
	if len(icon) == 0 {
		icon = h.Icon
	}
	if len(icon) > 0 {
		systray.SetIcon(icon)
	}
	systray.SetTitle("Orbithread")
	if h.OnOpen != nil {
		systray.SetOnTapped(func() { call(h.OnOpen) }) // left click (hosts that send Activate)
	}
	open := systray.AddMenuItem("Open Orbithread", "")
	search := systray.AddMenuItem("Quick search…", "Search and run anything, like the dashboard's Ctrl+K")
	if h.OnSearch == nil {
		search.Hide()
	}
	notifs := systray.AddMenuItem(notifLabel(0), "Phone notifications")
	systray.AddSeparator()
	lock := systray.AddMenuItem("Lock", "")
	sleep := systray.AddMenuItem("Sleep", "")
	scenes := systray.AddMenuItem("Shortcuts", "")
	systray.AddSeparator()
	find := systray.AddMenuItem("Find my phone", "Ring every phone")
	sendTo := systray.AddMenuItem("Send clipboard to", "")
	sendClip := sendTo.AddSubMenuItem("All phones", "Send this computer's clipboard text to your phones")
	saver := addSaver(h)
	systray.AddSeparator()
	power := systray.AddMenuItem(powerLabel(offNow), "Orbithread stops syncing and showing anything until you turn it on")
	if h.OnPower == nil {
		power.Hide()
	}
	auto := systray.AddMenuItemCheckbox("Start at login", "", autostart(h))
	quit := systray.AddMenuItem("Quit Orbithread", "")

	refresh := func() {
		if want := autostart(h); want != auto.Checked() {
			if want {
				auto.Check()
			} else {
				auto.Uncheck()
			}
		}
	}

	mu.Lock()
	ready, syncAuto = true, refresh
	scenesItem, onScene = scenes, h.OnScene
	applyScenesLocked()
	sendItem, onSendTo = sendTo, h.OnSendTo
	applySendLocked()
	notifItem = notifs
	if h.OnPower != nil { // a hidden item is never retitled (SetTitle re-inserts it)
		powerItem = power
	}
	notifs.SetTitle(menuText(notifLabel(notifN)))
	systray.SetTooltip(clip(tip))
	q := quitting
	mu.Unlock()
	if q {
		systray.Quit()
		return
	}

	go func() {
		for {
			select {
			case <-open.ClickedCh:
				call(h.OnOpen)
			case <-search.ClickedCh:
				call(h.OnSearch)
			case <-notifs.ClickedCh:
				call(h.OnNotifications)
			case <-lock.ClickedCh:
				call(h.OnLock)
			case <-sleep.ClickedCh:
				call(h.OnSleep)
			case <-power.ClickedCh:
				call(h.OnPower)
			case <-saver:
				call(h.OnSaver)
			case <-find.ClickedCh:
				call(h.OnFindPhone)
			case <-sendClip.ClickedCh:
				call(h.OnClipboard)
			case <-auto.ClickedCh:
				if h.SetAutostart != nil {
					if err := h.SetAutostart(!auto.Checked()); err != nil {
						log.Printf("tray: start at login: %v", err)
					}
				}
				refresh()
			case <-quit.ClickedCh:
				if h.OnQuit != nil {
					h.OnQuit()
				}
				Quit()
				return
			}
		}
	}()
	if h.OnReady != nil {
		h.OnReady()
	}
}

// call runs a menu handler off the menu goroutine.
func call(f func()) {
	if f != nil {
		go f()
	}
}

func autostart(h Handler) bool { return h.Autostart != nil && h.Autostart() }

// SetScenes sets the "Scenes" submenu; may be called before or after the icon exists.
func SetScenes(list []Scene) {
	mu.Lock()
	defer mu.Unlock()
	scenesWant = slices.Clone(list)
	if ready {
		applyScenesLocked()
	}
}

func applyScenesLocked() {
	if scenesItem == nil || (scenesOK && slices.Equal(scenesWant, scenesHave)) {
		return
	}
	for _, k := range sceneKids {
		k.Remove()
	}
	sceneKids = nil
	if len(scenesWant) == 0 {
		k := scenesItem.AddSubMenuItem("No shortcuts yet", "Create shortcuts in Orbithread")
		k.Disable()
		sceneKids = append(sceneKids, k)
	}
	for _, sc := range scenesWant {
		k := scenesItem.AddSubMenuItem(menuText(sc.Name), "")
		id, run := sc.ID, onScene
		go func() {
			for range k.ClickedCh {
				if run != nil {
					call(func() { run(id) })
				}
			}
		}()
		sceneKids = append(sceneKids, k)
	}
	scenesHave, scenesOK = slices.Clone(scenesWant), true
}

// SetSendTargets sets the devices of the "Send clipboard to" submenu (after "All phones").
func SetSendTargets(list []Target) {
	mu.Lock()
	defer mu.Unlock()
	sendWant = slices.Clone(list)
	if ready {
		applySendLocked()
	}
}

func applySendLocked() {
	if sendItem == nil || (sendOK && slices.Equal(sendWant, sendHave)) {
		return
	}
	for _, k := range sendKids {
		k.Remove()
	}
	sendKids = nil
	for _, t := range sendWant {
		k := sendItem.AddSubMenuItem(menuText(t.Name), "")
		id, run := t.ID, onSendTo
		go func() {
			for range k.ClickedCh {
				if run != nil {
					call(func() { run(id) })
				}
			}
		}()
		sendKids = append(sendKids, k)
	}
	sendHave, sendOK = slices.Clone(sendWant), true
}

// SetSearchKey: no global hotkey on Linux (the desktop's own shortcut settings can run `orbit` instead).
func SetSearchKey(name string) {}

// SetRing: the battery ring in the taskbar is Windows only (docs/SYNC.md 2e).
func SetRing([]byte, string) {}

// SetNotifications shows the unread phone notifications in the menu.
func SetNotifications(unread int) {
	mu.Lock()
	defer mu.Unlock()
	if unread == notifN {
		return
	}
	notifN = unread
	if ready && notifItem != nil {
		notifItem.SetTitle(menuText(notifLabel(unread)))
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

// menuText escapes '_' (the access-key marker of D-Bus menus).
func menuText(s string) string { return strings.ReplaceAll(s, "_", "__") }

// SetTooltip may be called before or after the icon exists; it also re-syncs the "Start at login" check mark.
func SetTooltip(text string) {
	mu.Lock()
	tip = text
	if ready {
		systray.SetTooltip(clip(text))
	}
	refresh := syncAuto
	mu.Unlock()
	if refresh != nil {
		refresh()
	}
}

// Quit removes the icon and makes Run return. Safe to call any time, any number of times.
func Quit() {
	mu.Lock()
	first := !quitting
	quitting = true
	r := ready || started
	mu.Unlock()
	if first && r {
		systray.Quit()
	}
}

// clip keeps the tooltip short.
func clip(s string) string {
	if s == "" {
		return "Orbithread"
	}
	if utf8.RuneCountInString(s) <= 127 {
		return s
	}
	return string([]rune(s)[:126]) + "…"
}

// SetOff relabels "Turn Orbit off" while Orbit is off; may be called before or after the icon exists.
func SetOff(off bool) {
	mu.Lock()
	defer mu.Unlock()
	offNow = off
	if ready && powerItem != nil {
		powerItem.SetTitle(powerLabel(off))
	}
}

// SetCoding: the Linux tray has no Coding mode items (the feature is Windows and macOS).
func SetCoding(shown, on bool) {}
