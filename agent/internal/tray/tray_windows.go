// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package tray

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
)

var (
	mu       sync.Mutex
	started  bool // systray.Run entered
	ready    bool // icon and menu exist
	quitting bool
	tip      string
	loopTID  uint32 // thread running the systray message loop
	syncAuto func() // re-reads the autostart state into the menu check mark

	scenesItem *systray.MenuItem   // "Scenes" submenu
	sceneKids  []*systray.MenuItem // its entries
	scenesWant []Scene             // last SetScenes
	scenesHave []Scene             // what the submenu shows
	scenesOK   bool                // scenesHave is valid
	onScene    func(id string)

	sendItem *systray.MenuItem   // "Send clipboard to" submenu (PROTOCOL 27.3)
	sendKids []*systray.MenuItem // its device entries (after "All phones")
	sendWant []Target
	sendHave []Target
	sendOK   bool
	onSendTo func(id string)

	notifItem *systray.MenuItem // "Notifications (n)"
	powerItem *systray.MenuItem // "Turn Orbit off" / "Turn Orbit on" (PROTOCOL 48.2)
	offNow    bool

	codingItem  *systray.MenuItem // "Coding mode" (check) and "Coding mode for 2 hours" (PROTOCOL 53)
	codingFor   *systray.MenuItem
	codingShown bool // last SetCoding
	codingOn    bool
	notifN      int // last SetNotifications

	searchItem *systray.MenuItem // "Quick search…" (the quick launcher, PROTOCOL 23.4)
	searchKey  string            // last SetSearchKey

	lastTap time.Time // previous left click (double-click detection)

	baseIcon []byte // Orbit's own icon (Handler.Icon)
	ringIco  []byte // the battery ring instead (SetRing); nil = baseIcon
	ringTip  string // its tooltip line ("Phone 64% · Buds 40%")
)

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	procFindWindowW        = user32.NewProc("FindWindowW")
	procPostThreadMessageW = user32.NewProc("PostThreadMessageW")
	procGetDoubleClickTime = user32.NewProc("GetDoubleClickTime")
)

// Run shows the tray icon and blocks the calling (main, OS-locked) goroutine until Quit.
func Run(h Handler) {
	mu.Lock()
	if tip == "" {
		tip = h.Tooltip
	}
	baseIcon = h.Icon
	loopTID = windows.GetCurrentThreadId()
	mu.Unlock()

	waitForTaskbar(20 * time.Second)
	mu.Lock()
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
	notifItem, searchItem = nil, nil
	mu.Unlock()
}

// waitForTaskbar: at sign-in (autostart) the notification area may not exist yet and systray gives up
// for good if adding the icon fails, so wait (bounded, abandoned on Quit) for Explorer's taskbar first.
func waitForTaskbar(limit time.Duration) {
	class := windows.StringToUTF16Ptr("Shell_TrayWnd")
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		mu.Lock()
		q := quitting
		mu.Unlock()
		if h, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(class)), 0); h != 0 || q {
			return
		}
	}
}

func onReady(h Handler) {
	mu.Lock()
	icon := h.Icon
	if len(ringIco) > 0 {
		icon = ringIco
	}
	mu.Unlock()
	if len(icon) > 0 {
		systray.SetIcon(icon)
	}
	systray.SetOnTapped(func() { tapped(h) }) // left click
	open := systray.AddMenuItem("Open Orbithread", "")
	search := systray.AddMenuItem(searchLabel(""), "Search and run anything, like the dashboard's Ctrl+K")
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
	sendClip := sendTo.AddSubMenuItem("All phones", "Send this PC's clipboard text to your phones")
	coding := systray.AddMenuItemCheckbox("Coding mode", "Low power while AI agents work", false)
	coding2h := systray.AddMenuItem("Coding mode for 2 hours", "")
	coding.Hide()
	coding2h.Hide()
	saver := addSaver(h)
	systray.AddSeparator()
	power := systray.AddMenuItem(powerLabel(offNow), "Orbithread stops syncing and showing anything until you turn it on")
	if h.OnPower == nil {
		power.Hide()
	}
	auto := systray.AddMenuItemCheckbox("Start with Windows", "", autostart(h))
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
	if h.OnCoding != nil {
		codingItem, codingFor = coding, coding2h
		applyCodingLocked()
	}
	if h.OnPower != nil { // a hidden item is never retitled (SetTitle re-inserts it)
		powerItem = power
	}
	notifs.SetTitle(menuText(notifLabel(notifN)))
	if h.OnSearch != nil { // SetTitle re-inserts a hidden item (fyne systray), so a hidden one is never touched again
		searchItem = search
		search.SetTitle(menuText(searchLabel(searchKey)))
	}
	systray.SetTooltip(tipText())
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
			case <-coding.ClickedCh:
				call(h.OnCoding)
			case <-coding2h.ClickedCh:
				call(h.OnCodingFor)
			case <-saver:
				call(h.OnSaver)
			case <-find.ClickedCh:
				call(h.OnFindPhone)
			case <-sendClip.ClickedCh:
				call(h.OnClipboard)
			case <-auto.ClickedCh:
				if h.SetAutostart != nil {
					if err := h.SetAutostart(!auto.Checked()); err != nil {
						log.Printf("tray: start with Windows: %v", err)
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

// tapped: a left click opens the flyout, the second click of a double click the normal window (systray reports
// clicks only, so a double click is two clicks within the system's double-click time).
func tapped(h Handler) {
	ms, _, _ := procGetDoubleClickTime.Call()
	now := time.Now()
	mu.Lock()
	double := now.Sub(lastTap) <= time.Duration(max(ms, 200))*time.Millisecond
	lastTap = now
	if double {
		lastTap = time.Time{}
	}
	mu.Unlock()
	if double || h.OnFlyout == nil {
		call(h.OnOpen)
	} else {
		call(h.OnFlyout)
	}
}

// call runs a menu handler off the menu goroutine: systray drops clicks while the receiver is busy
// (and Sleep only returns after the machine wakes up).
func call(f func()) {
	if f != nil {
		go f()
	}
}

func autostart(h Handler) bool { return h.Autostart != nil && h.Autostart() }

// SetScenes sets the "Scenes" submenu; may be called before or after the icon exists. Cheap when unchanged.
func SetScenes(list []Scene) {
	mu.Lock()
	defer mu.Unlock()
	scenesWant = slices.Clone(list)
	if ready {
		applyScenesLocked()
	}
}

// applyScenesLocked rebuilds the submenu entries (removing an entry closes its ClickedCh, which ends its
// goroutine). Caller holds mu.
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

// SetSendTargets sets the devices of the "Send clipboard to" submenu (after "All phones"). Cheap when unchanged.
func SetSendTargets(list []Target) {
	mu.Lock()
	defer mu.Unlock()
	sendWant = slices.Clone(list)
	if ready {
		applySendLocked()
	}
}

// applySendLocked rebuilds the submenu's device entries. Caller holds mu.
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

// SetSearchKey shows the quick launcher's active hotkey next to "Quick search…" ("" = none); may be called before or
// after the icon exists.
func SetSearchKey(name string) {
	mu.Lock()
	defer mu.Unlock()
	searchKey = name
	if ready && searchItem != nil {
		searchItem.SetTitle(menuText(searchLabel(name)))
	}
}

// searchLabel: Win32 menus right-align the text after a tab, like an accelerator ("Quick search…    Alt+Space").
func searchLabel(key string) string {
	if key == "" {
		return "Quick search…"
	}
	return "Quick search…\t" + key
}

// SetNotifications shows the unread phone notifications in the menu; may be called before or after the icon exists.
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

// menuText escapes '&' (a mnemonic prefix in Win32 menus).
func menuText(s string) string { return strings.ReplaceAll(s, "&", "&&") }

// SetTooltip may be called before or after the icon exists. It also re-syncs the "Start with Windows"
// check mark, since the setting can change from the dashboard or Task Manager.
func SetTooltip(text string) {
	mu.Lock()
	tip = text
	if ready {
		systray.SetTooltip(tipText())
	}
	refresh := syncAuto
	mu.Unlock()
	if refresh != nil {
		refresh()
	}
}

// SetRing shows the battery ring as the icon (.ico bytes; nil = Orbit's own icon) with its line on top of the
// tooltip (docs/SYNC.md 2e, island.batteryRingAt "taskbar"; platform.OnTrayRing). May be called before or after the
// icon exists; the icon is replaced only when its bytes changed.
func SetRing(ico []byte, line string) {
	mu.Lock()
	defer mu.Unlock()
	same := bytes.Equal(ico, ringIco)
	old := ringIco
	ringIco, ringTip = ico, line
	if !ready {
		return
	}
	if !same {
		if len(ico) > 0 {
			systray.SetIcon(ico)
		} else if len(baseIcon) > 0 {
			systray.SetIcon(baseIcon)
		}
		dropIconFile(old)
	}
	systray.SetTooltip(tipText())
}

// dropIconFile deletes the copy of an earlier ring icon that the tray library left in %TEMP% (it writes every icon
// there, named by its MD5, and loads it from there): the ring changes now and then, and its files would pile up.
// The library keeps the loaded icon, and writes the file again if the same ring comes back.
func dropIconFile(ico []byte) {
	if len(ico) == 0 {
		return
	}
	sum := md5.Sum(ico)
	os.Remove(filepath.Join(os.TempDir(), "systray_temp_icon_"+hex.EncodeToString(sum[:])))
}

// tipText is the tooltip: the battery ring's line first, then the status when both fit. Caller holds mu.
func tipText() string {
	if ringTip == "" {
		return clip(tip)
	}
	if both := ringTip + "\n" + tip; tip != "" && len(utf16.Encode([]rune(both))) <= 127 {
		return both
	}
	return clip(ringTip)
}

// Quit removes the icon and makes Run return. Safe to call any time, any number of times.
func Quit() {
	mu.Lock()
	quitting = true
	r, s, tid := ready, started, loopTID
	mu.Unlock()
	switch {
	case r:
		systray.Quit()
	case s:
		// Still starting: onReady sees quitting and removes the icon itself. If it never gets ready
		// (systray could not add the icon), end the message loop directly so Run returns.
		go func() {
			for range 30 {
				time.Sleep(100 * time.Millisecond)
				mu.Lock()
				done := ready || !started
				mu.Unlock()
				if done {
					return
				}
			}
			const wmQuit = 0x0012
			procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
		}()
	}
}

// clip fits the tooltip into NOTIFYICONDATA.szTip (128 UTF-16 units including the terminator).
func clip(s string) string {
	if s == "" {
		return "Orbithread"
	}
	u := utf16.Encode([]rune(s))
	if len(u) <= 127 {
		return s
	}
	u = u[:127]
	if utf16.IsSurrogate(rune(u[126])) && u[126] < 0xDC00 { // don't end on half a surrogate pair
		u = u[:126]
	}
	return string(utf16.Decode(u))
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

// SetCoding shows or hides the "Coding mode" items and checks the first while the mode is on; may be called before
// or after the icon exists.
func SetCoding(shown, on bool) {
	mu.Lock()
	defer mu.Unlock()
	codingShown, codingOn = shown, on
	if ready {
		applyCodingLocked()
	}
}

// applyCodingLocked: a hidden item is never checked (that re-inserts it, like SetTitle), so it is shown first.
func applyCodingLocked() {
	if codingItem == nil {
		return
	}
	if !codingShown {
		codingItem.Hide()
		codingFor.Hide()
		return
	}
	codingItem.Show()
	codingFor.Show()
	if codingOn != codingItem.Checked() {
		if codingOn {
			codingItem.Check()
		} else {
			codingItem.Uncheck()
		}
	}
}
