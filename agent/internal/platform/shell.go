// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// Windows shell integration (shell_windows.go, taskbar_windows.go, hotkey_windows.go; shell_other.go stubs):
// one AppUserModelID for the process, the Start menu shortcut, the toasts and the Jump List, so the dashboard
// window, a pinned taskbar icon, the Start entry and the toasts are one app; the Jump List; the taskbar button's
// overlay badge and thumbnail toolbar; the global hotkey.
//
//	SetProcessAppID()                            // SetCurrentProcessExplicitAppUserModelID(AppID); before any window
//	FixShortcuts(exe string) int                 // Start menu + pinned shortcuts to exe without AppID get it (idempotent)
//	SetJumpList(tasks, devices []JumpItem) (removed []string, err error) // replaces the Jump List; removed = Args
//	                                             // of Devices entries the user removed (must not be added again)
//	ClearJumpList() error                        // uninstall
//	SetTaskbarBadge(unread int)                  // overlay icon on the dashboard's taskbar button (0 = none)
//	SetTaskbarMedia(m TaskbarMedia)              // thumbnail toolbar state; buttons call OnTaskbarMedia
//	TaskbarShown() bool                          // the dashboard has a taskbar button now (normal window open)
//	SetHotkey(on bool, onPress func()) (string, error) // RegisterHotKey Win+Alt+O; "" + ErrHotkeyTaken if taken
//	OpenShellSettings(page string) error         // ms-settings pages from ShellPages only (ShellExecute)

import "errors"

// DisplayName is what people see: windows, the Start menu and Apps entries, toasts. The app was called Orbit up to
// 5.1; the names of folders, registry keys, tasks and firewall rules are still "Orbit" (appName, AppID), so an update
// keeps its place, its settings and its firewall rule.
const DisplayName = "Orbithread"

// AppID is Orbit's AppUserModelID: the toasts, the process, the Start menu shortcut and the Jump List.
const AppID = "Orbit"

// HotkeyName is the global hotkey that toggles the tray flyout (Win+Alt+O; Control-Option-O on macOS).
const HotkeyName = hotkeyName

// ErrHotkeyTaken: another app registered the hotkey first.
var ErrHotkeyTaken = errors.New("another app uses " + HotkeyName)

// ShortcutDescription is the Start menu shortcut's comment (the subtitle in Start search and its tooltip).
const ShortcutDescription = "Your phones and PCs together: notifications, calls, battery, files and screen"

// JumpItem is one Jump List entry: a link to Orbit.exe with Args ("--task …").
type JumpItem struct {
	Title string
	Desc  string // tooltip
	Args  string
}

// TaskbarMedia is what the thumbnail toolbar shows: previous / play-pause / next for this PC's media session.
type TaskbarMedia struct {
	Has     bool // a media session exists (buttons hidden otherwise)
	Playing bool
	CanPrev bool
	CanNext bool
}

// OnTaskbarMedia receives the thumbnail toolbar's model.Media* action (set once at start-up).
var OnTaskbarMedia func(action string)

// ShellPages are the settings pages OpenShellSettings may open.
var ShellPages = map[string]string{
	"taskbar": "ms-settings:taskbar", // Settings → Personalization → Taskbar (Other system tray icons)
	"start":   "ms-settings:personalization-start",
}
