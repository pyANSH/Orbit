// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"orbit/internal/model"
	"orbit/internal/platform"
)

// Windows shell integration, server side (the platform part is platform/shell.go): what the Jump List, the global
// hotkey, the quick launcher's hotkey (PROTOCOL 23.4, launcher.go) and the taskbar button need from the core, and the
// local-only endpoints the dashboard uses for them.
//
//	GET  /api/app/shell → {"supported", "hotkey", "hotkeyOn", "hotkeyError",
//	                       "launcher": {"supported", "on", "key", "name", "error"?, "keys": [{"id","name"}]},
//	                       "meeting": {"supported", "key", "name", "error"?, "keys"}, "record": {…the same},
//	                       "claude": {"claude", "claudeChat", "claudeNew", "claudeTerminal", "claudeLang": {…the same}}}
//	PUT  /api/app/shell {"hotkeyOn"?, "launcherOn"?, "launcherKey"?, "meetingKey"?, "recordKey"?, "claudeKey"?,
//	                       "claudeChatKey"?, "claudeNewKey"?, "claudeTerminalKey"?, "claudeLangKey"?} → the same (at
//	                       least one; launcherKey "" = automatic, the others "" = off, else a preset id of this OS)
//	POST /api/app/shell/open {"page":"taskbar"|"start"} → opens that Windows Settings page

// Shell is the desktop shell glue (cmd/orbit); nil = not available (Linux, headless, demo).
type Shell interface {
	State() ShellState
	SetHotkey(on bool) ShellState
	// SetLauncher turns the quick launcher's hotkey on / off and / or picks its preset (nil = unchanged; key ""
	// = automatic, else a platform.LauncherKeys id the server checked) and registers it again.
	SetLauncher(on *bool, key *string) ShellState
	// SetActionKey picks a meeting shortcut's preset (action: platform.HotkeyMeeting or HotkeyRecord; key "" = off,
	// else an id of platform.ActionKeys[action] the server checked) and registers it again (PROTOCOL 49.10). Ask
	// Claude's (platform.ClaudeHotkeys, 49.16) the same way.
	SetActionKey(action, key string) ShellState
	OpenSettings(page string) error
}

// ShellState is the global hotkeys' state.
type ShellState struct {
	Hotkey    string        `json:"hotkey"`                // "Win+Alt+O"
	HotkeyOn  bool          `json:"hotkeyOn"`              // the user wants it
	HotkeyErr string        `json:"hotkeyError,omitempty"` // why it isn't active although wanted
	Launcher  LauncherState `json:"launcher"`

	// the meeting shortcuts (PROTOCOL 49.10)
	Meeting ActionKeyState `json:"meeting"`
	Record  ActionKeyState `json:"record"`

	// the Ask Claude shortcuts (PROTOCOL 49.16), by action (platform.ClaudeHotkeys)
	Claude map[string]ActionKeyState `json:"claude"`
}

// ActionKeyState is a meeting shortcut (PROTOCOL 49.10). The Shell fills Key, Name and Err; the server adds
// Supported and Keys.
type ActionKeyState struct {
	Supported bool                   `json:"supported"`       // this OS has these shortcuts (and the shell glue runs)
	Key       string                 `json:"key"`             // the chosen preset id; "" = off (the default)
	Name      string                 `json:"name"`            // the active shortcut; "" = none registered
	Err       string                 `json:"error,omitempty"` // why none is active although one is chosen
	Keys      []platform.LauncherKey `json:"keys"`            // this OS's presets
}

// LauncherState is the quick launcher's hotkey (PROTOCOL 23.4). The Shell fills On, Key, Name and Err; the server
// adds Supported and Keys.
type LauncherState struct {
	Supported bool                   `json:"supported"`       // this OS has a launcher (and the shell glue runs)
	On        bool                   `json:"on"`              // the user wants it (the default)
	Key       string                 `json:"key"`             // the chosen preset id; "" = automatic (first that registers)
	Name      string                 `json:"name"`            // the active hotkey ("Alt+Space"); "" = none registered
	Err       string                 `json:"error,omitempty"` // why none is active although on
	Keys      []platform.LauncherKey `json:"keys"`            // this OS's presets, in fallback order
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/app/shell", s.localOnly(s.getShell))
		s.mux.Handle("PUT /api/app/shell", s.localOnly(s.putShell))
		s.mux.Handle("POST /api/app/shell/open", s.localOnly(s.openShell))
	})
}

type shellJSON struct {
	Supported bool `json:"supported"`
	ShellState
}

// shellOut is the GET / PUT answer for a Shell's state (supported false and the zero state without one).
func shellOut(sh Shell, st ShellState) shellJSON {
	st.Launcher.Supported = sh != nil && len(platform.LauncherKeys) > 0
	st.Launcher.Keys = platform.LauncherKeys
	if st.Launcher.Keys == nil {
		st.Launcher.Keys = []platform.LauncherKey{} // [] rather than null
	}
	for a, k := range map[string]*ActionKeyState{platform.HotkeyMeeting: &st.Meeting, platform.HotkeyRecord: &st.Record} {
		k.Keys = platform.ActionKeys[a]
		k.Supported = sh != nil && len(k.Keys) > 0
		if k.Keys == nil {
			k.Keys = []platform.LauncherKey{}
		}
	}
	claude := map[string]ActionKeyState{}
	for _, a := range platform.ClaudeHotkeys {
		k := st.Claude[a]
		k.Keys = platform.ActionKeys[a]
		k.Supported = sh != nil && len(k.Keys) > 0
		if k.Keys == nil {
			k.Keys = []platform.LauncherKey{}
		}
		claude[a] = k
	}
	st.Claude = claude
	return shellJSON{sh != nil, st}
}

func (s *Server) getShell(w http.ResponseWriter, r *http.Request) {
	var st ShellState
	if s.opt.Shell != nil {
		st = s.opt.Shell.State()
	}
	writeJSON(w, http.StatusOK, shellOut(s.opt.Shell, st))
}

func (s *Server) putShell(w http.ResponseWriter, r *http.Request) {
	var in struct {
		HotkeyOn    *bool   `json:"hotkeyOn"`
		LauncherOn  *bool   `json:"launcherOn"`
		LauncherKey *string `json:"launcherKey"`
		MeetingKey  *string `json:"meetingKey"`
		RecordKey   *string `json:"recordKey"`
		// Ask Claude's (PROTOCOL 49.16)
		ClaudeKey         *string `json:"claudeKey"`
		ClaudeChatKey     *string `json:"claudeChatKey"`
		ClaudeNewKey      *string `json:"claudeNewKey"`
		ClaudeTerminalKey *string `json:"claudeTerminalKey"`
		ClaudeLangKey     *string `json:"claudeLangKey"`
	}
	if !decode(w, r, &in) {
		return
	}
	if s.opt.Shell == nil {
		writeErr(w, http.StatusNotImplemented, "not supported on this machine")
		return
	}
	actions := map[string]*string{platform.HotkeyMeeting: in.MeetingKey, platform.HotkeyRecord: in.RecordKey,
		platform.HotkeyClaude: in.ClaudeKey, platform.HotkeyClaudeChat: in.ClaudeChatKey, platform.HotkeyClaudeNew: in.ClaudeNewKey,
		platform.HotkeyClaudeTerminal: in.ClaudeTerminalKey, platform.HotkeyClaudeLang: in.ClaudeLangKey}
	if in.HotkeyOn == nil && in.LauncherOn == nil && in.LauncherKey == nil && !slices.ContainsFunc(platform.HotkeyActions, func(a string) bool { return actions[a] != nil }) {
		writeErr(w, http.StatusBadRequest, "hotkeyOn, launcherOn, launcherKey, meetingKey or recordKey is required")
		return
	}
	for a, k := range actions {
		if k != nil && *k != "" {
			if _, known := platform.ActionKeyByID(a, *k); !known {
				writeErr(w, http.StatusBadRequest, "unknown "+a+"Key")
				return
			}
		}
	}
	if in.LauncherKey != nil && *in.LauncherKey != "" {
		if _, known := platform.LauncherKeyByID(*in.LauncherKey); !known {
			writeErr(w, http.StatusBadRequest, "unknown launcherKey")
			return
		}
	}
	if trial(r) {
		ok(w)
		return
	}
	if in.HotkeyOn != nil {
		s.opt.Shell.SetHotkey(*in.HotkeyOn)
	}
	if in.LauncherOn != nil || in.LauncherKey != nil {
		s.opt.Shell.SetLauncher(in.LauncherOn, in.LauncherKey)
	}
	for _, a := range platform.HotkeyActions {
		if k := actions[a]; k != nil {
			s.opt.Shell.SetActionKey(a, *k)
		}
	}
	writeJSON(w, http.StatusOK, shellOut(s.opt.Shell, s.opt.Shell.State()))
}

func (s *Server) openShell(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Page string `json:"page"`
	}
	if !decode(w, r, &in) {
		return
	}
	if _, known := platform.ShellPages[in.Page]; !known {
		writeErr(w, http.StatusBadRequest, "unknown page")
		return
	}
	if s.opt.Shell == nil {
		writeErr(w, http.StatusNotImplemented, "not supported on this machine")
		return
	}
	if err := s.opt.Shell.OpenSettings(in.Page); err != nil {
		writeErr(w, http.StatusInternalServerError, "Couldn't open Windows Settings")
		return
	}
	ok(w)
}

// ---- Jump List tasks -----------------------------------------------------------------------------------

// Window intents (POST /api/app/intent): what the dashboard opens next.
const (
	IntentNotifs = "notifs"
	IntentScreen = "screen" // the screen picker (like the S key)
	intentDevice = "device:"
)

// Show shows the window and makes it open intent ("" = just the window; IntentNotifs, IntentScreen, IntentPalette,
// a DeviceIntent or a SheetIntent). Unknown intents only show the window.
func (s *Server) Show(intent string) {
	if validIntent(intent) {
		s.want(intent)
	}
	if s.opt.OnShow != nil {
		s.opt.OnShow()
	}
}

// DeviceIntent is the intent that scrolls to and expands a device card.
func DeviceIntent(id string) string { return intentDevice + id }

func validIntent(v string) bool {
	if id, ok := strings.CutPrefix(v, intentDevice); ok {
		return ValidDeviceArg(id)
	}
	if id, ok := strings.CutPrefix(v, intentShortcut); ok { // a screen / app shortcut from the island
		return validShortcutID(id)
	}
	if sheet, ok := strings.CutPrefix(v, intentSheet); ok { // the quick launcher hands a sheet over (launcher.go)
		return validSheet(sheet)
	}
	return v == IntentNotifs || v == IntentScreen || v == IntentPalette
}

// ValidDeviceArg: a device id that may travel on a command line and in an intent (Jump List "Devices").
func ValidDeviceArg(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_.:", c)) {
			return false
		}
	}
	return true
}

// HasDevice reports whether id is a visible device (Jump List "Devices" entries can be stale).
func (s *Server) HasDevice(id string) bool {
	return slices.ContainsFunc(s.reg.Snapshot(false), func(d model.Device) bool { return d.ID == id })
}

// JumpDevices are the paired PCs and phones for the Jump List's "Devices" (this PC and accessories left out),
// online ones first.
func (s *Server) JumpDevices() []model.Device {
	var on, off []model.Device
	for _, d := range s.reg.Snapshot(false) {
		if d.Source == "self" || d.Source == "accessory" || d.ParentID != "" || d.Note == keyMismatch ||
			!(d.Agent || d.Source == "report") || !ValidDeviceArg(d.ID) {
			continue
		}
		if d.Online {
			on = append(on, d)
		} else {
			off = append(off, d)
		}
	}
	return append(on, off...)
}

// LockAllPCs locks every online PC that can be locked, this one last (like the dashboard's Quick button).
func (s *Server) LockAllPCs(ctx context.Context) (model.SceneRun, func()) {
	var steps, self []model.SceneStep
	for _, d := range s.reg.Snapshot(false) {
		if d.Source == "accessory" || d.ParentID != "" || d.Note == keyMismatch || !d.Online ||
			!slices.Contains(d.Actions, model.ActLock) {
			continue
		}
		switch {
		case d.Source == "self":
			self = append(self, model.SceneStep{DeviceID: d.ID, Action: model.ActLock})
		case d.Agent:
			steps = append(steps, model.SceneStep{DeviceID: d.ID, Action: model.ActLock})
		}
	}
	return s.RunScene(ctx, model.Scene{Name: "Lock all PCs", Steps: append(steps, self...)})
}

// ---- taskbar thumbnail toolbar -------------------------------------------------------------------------

// LocalMedia is this PC's media session for the taskbar buttons (nil = none); cached like Status (2 s).
func (s *Server) LocalMedia() *model.Media { return s.nowPlaying() }

// LocalMediaControl runs a thumbnail toolbar button on this PC's media session.
func (s *Server) LocalMediaControl(action string) error {
	if aerr := s.runMedia(model.MediaRequest{Action: action}); aerr != nil {
		return errors.New(aerr.msg)
	}
	return nil
}
