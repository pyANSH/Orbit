// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/server"
)

// Windows shell glue (docs/PROTOCOL.md 23): Jump List tasks (`Orbit.exe --task <name>`, forwarded to the running
// copy over the named pipe as "task <name>"), the global hotkey, the quick launcher's hotkey (23.4; Windows and
// macOS), the taskbar button's badge and media buttons.

// jumpTasks are the Jump List's Tasks, in order; their names are the --task allowlist (plus device:<id>).
var jumpTasks = []struct{ name, title, desc string }{
	{"open", "Open Orbithread", "Open the Orbithread dashboard"},
	{"find-phone", "Find my phone", "Ring your phones"},
	{"lock-all", "Lock all PCs", "Lock every PC that is online"},
	{"send-clipboard", "Send clipboard to phone", "Send this PC's clipboard text to your phones"},
	{"screen", "Screen share…", "See or control another device's screen"},
	{"notifications", "Notifications", "Your phones' notifications"},
}

const deviceTask = "device:"

// validTask: a known task name, or device:<id> with an id that is safe on a command line.
func validTask(t string) bool {
	if id, ok := strings.CutPrefix(t, deviceTask); ok {
		return server.ValidDeviceArg(id)
	}
	return slices.ContainsFunc(jumpTasks, func(j struct{ name, title, desc string }) bool { return j.name == t })
}

// taskArgs is the command line of a Jump List entry.
func taskArgs(name string) string { return "--task " + name }

// windowTask: the task only shows the window (no need to wait for discovery on a cold start).
func windowTask(t string) bool {
	return t == "open" || t == "notifications" || t == "screen" || strings.HasPrefix(t, deviceTask)
}

// runTask runs a validated Jump List task in this (running) instance.
func runTask(srv *server.Server, task string) {
	log.Printf("task: %s", strings.SplitN(task, ":", 2)[0]) // no device ids in the log
	switch task {
	case "open":
		srv.Show("")
	case "notifications":
		srv.Show(server.IntentNotifs)
	case "screen":
		srv.Show(server.IntentScreen)
	case "find-phone":
		findPhones(srv)
	case "lock-all":
		lockAll(srv)
	case "send-clipboard":
		sendClipboard(srv)
	default:
		if id, ok := strings.CutPrefix(task, deviceTask); ok && srv.HasDevice(id) {
			srv.Show(server.DeviceIntent(id))
		} else {
			srv.Show("")
		}
	}
}

// findPhones rings every phone (tray, Jump List).
func findPhones(srv *server.Server) {
	if n := srv.RingPhones(); n == 0 {
		platform.Notify(platform.Note{Title: "No phones yet", Text: "Open Orbithread on your phone and pair it with this PC.", Silent: true})
	}
}

// sendClipboard sends this PC's clipboard to every phone (tray, Jump List).
func sendClipboard(srv *server.Server) {
	n, err := srv.SendClipboardToPhones()
	switch {
	case err != nil:
		platform.Notify(platform.Note{Title: "Clipboard not sent", Text: err.Error(), Silent: true})
	case n == 0:
		platform.Notify(platform.Note{Title: "No phones yet", Text: "Open Orbithread on your phone and pair it with this PC.", Silent: true})
	default:
		platform.Notify(platform.Note{Title: "Clipboard sent", Text: plural(n, "phone"), Silent: true})
	}
}

// lockAll locks every online PC, this one last (Jump List).
func lockAll(srv *server.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	run, then := srv.LockAllPCs(ctx)
	if len(run.Results) == 0 {
		platform.Notify(platform.Note{Title: "No PC is online", Silent: true})
		return
	}
	var failed []string
	for _, r := range run.Results {
		if !r.OK {
			failed = append(failed, r.Message)
		}
	}
	platform.Notify(platform.Note{Title: run.Message, Text: strings.Join(failed, "\n"), Silent: true})
	then()
}

// ---- shell glue (server.Shell) ---------------------------------------------------------------------------

// shellFile is DataDir\shell.json. Zero values are the defaults, so older files read as before.
type shellFile struct {
	HotkeyOff   bool   `json:"hotkeyOff,omitempty"`
	LauncherOff bool   `json:"launcherOff,omitempty"` // the quick launcher's hotkey is on unless turned off
	LauncherKey string `json:"launcherKey,omitempty"` // its preset id; "" = automatic (the first that registers)
	// LauncherAuto: the preset automatic mode settled on (tried first at every start, so the shortcut doesn't change
	// with which app happened to start first); cleared when the user picks a preset or Automatic again.
	LauncherAuto string   `json:"launcherAuto,omitempty"`
	JumpRemoved  []string `json:"jumpRemoved,omitempty"` // Devices entries the user removed from the Jump List
	// MeetingKey and RecordKey: the meeting shortcuts' presets (PROTOCOL 49.10, shell_actions.go); "" = off
	MeetingKey string `json:"meetingKey,omitempty"`
	RecordKey  string `json:"recordKey,omitempty"`
	// the Ask Claude shortcuts' presets (PROTOCOL 49.16, shell_actions.go); "" = off
	ClaudeKey         string `json:"claudeKey,omitempty"`
	ClaudeChatKey     string `json:"claudeChatKey,omitempty"`
	ClaudeNewKey      string `json:"claudeNewKey,omitempty"`
	ClaudeTerminalKey string `json:"claudeTerminalKey,omitempty"`
	ClaudeLangKey     string `json:"claudeLangKey,omitempty"`
}

const maxJumpRemoved = 64

// setLauncherHotkey registers the quick launcher's hotkey; tests replace it.
var setLauncherHotkey = platform.SetLauncherHotkey

// setHotkey registers the tray flyout's hotkey; tests replace it (on macOS the real one waits for the app's run loop).
var setHotkey = platform.SetHotkey

type shellGlue struct {
	mu        sync.Mutex
	path      string
	st        shellFile
	hotkeyErr string
	onPress   func()
	jumpSig   string // what the Jump List shows now

	launcherMu   sync.Mutex // orders launcher hotkey (re)registrations (held across the platform calls)
	onLaunch     func()     // the launcher hotkey was pressed
	launcherName string     // the active launcher hotkey ("" = none)
	launcherErr  string     // why none is active although on
	// onLauncherKey learns the active launcher hotkey's name after every change ("" = none): the tray's hint.
	onLauncherKey func(name string)

	actionMu sync.Mutex             // orders the meeting shortcuts' (re)registrations (shell_actions.go)
	onAction map[string]func()      // per platform.HotkeyMeeting / HotkeyRecord: its shortcut was pressed
	actions  map[string]actionState // their active names and errors (mu)
}

func newShellGlue(path string, onPress, onLaunch func()) *shellGlue {
	g := &shellGlue{path: path, onPress: onPress, onLaunch: onLaunch}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &g.st); err != nil {
			log.Printf("shell: %s: %v", filepath.Base(path), err)
		}
	}
	return g
}

// start registers the hotkeys unless the user turned them off.
func (g *shellGlue) start() {
	g.mu.Lock()
	on := !g.st.HotkeyOff
	g.mu.Unlock()
	if on {
		g.SetHotkey(true)
	}
	g.applyLauncher()
	g.applyActions()
}

func (g *shellGlue) State() server.ShellState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return server.ShellState{Hotkey: platform.HotkeyName, HotkeyOn: !g.st.HotkeyOff, HotkeyErr: g.hotkeyErr,
		Launcher: server.LauncherState{On: !g.st.LauncherOff, Key: g.launcherKeyLocked(), Name: g.launcherName,
			Err: g.launcherErr}, Meeting: g.actionStateLocked(platform.HotkeyMeeting), Record: g.actionStateLocked(platform.HotkeyRecord),
		Claude: g.claudeStatesLocked()}
}

// launcherKeyLocked is the chosen preset, "" (automatic) when shell.json names none of this OS's (a file copied
// from a Mac to a PC, a preset dropped in an update). Caller holds mu.
func (g *shellGlue) launcherKeyLocked() string {
	if _, known := platform.LauncherKeyByID(g.st.LauncherKey); !known {
		return ""
	}
	return g.st.LauncherKey
}

// SetLauncher turns the quick launcher's hotkey on / off and / or picks its preset (nil = unchanged; the server
// checked key), saves that and registers it again.
func (g *shellGlue) SetLauncher(on *bool, key *string) server.ShellState {
	g.mu.Lock()
	changed := false
	if on != nil && g.st.LauncherOff == *on {
		g.st.LauncherOff, changed = !*on, true
	}
	if key != nil && g.st.LauncherKey != *key {
		g.st.LauncherKey, g.st.LauncherAuto, changed = *key, "", true // Automatic again settles afresh
	}
	if changed {
		g.saveLocked()
	}
	g.mu.Unlock()
	g.applyLauncher()
	return g.State()
}

// applyLauncher (re)registers the quick launcher's hotkey as shell.json says: off → none; a chosen preset → just
// that one; automatic → the preset it settled on before, then this OS's presets in order until one registers
// (Alt+Space / ⌥Space first; the next one when another app has it or PowerToys Run is set up for it), and remembers
// the one it got. What was registered before is dropped first, so a failed switch never leaves an old hotkey working
// that the dashboard doesn't show.
func (g *shellGlue) applyLauncher() {
	g.launcherMu.Lock()
	defer g.launcherMu.Unlock()
	g.mu.Lock()
	off, key, settled := g.st.LauncherOff, g.launcherKeyLocked(), g.st.LauncherAuto
	g.mu.Unlock()

	var name, msg, got string
	if len(platform.LauncherKeys) > 0 {
		if _, err := setLauncherHotkey("", nil); err != nil {
			log.Printf("launcher hotkey: unregister: %v", err)
		}
	}
	auto := false
	if !off && len(platform.LauncherKeys) > 0 {
		var keys []platform.LauncherKey
		if k, ok := platform.LauncherKeyByID(key); ok {
			keys = []platform.LauncherKey{k}
		} else {
			auto, keys = true, autoLauncherKeys(settled)
		}
		taken := 0
		for _, k := range keys {
			n, err := setLauncherHotkey(k.ID, g.onLaunch)
			if err == nil {
				name, got = cmp.Or(n, k.Name), k.ID
				break
			}
			if errors.Is(err, platform.ErrHotkeyTaken) {
				taken++
			} else {
				log.Printf("launcher hotkey %s: %v", k.ID, err)
			}
		}
		switch {
		case name != "":
		case len(keys) == 1 && taken == 1:
			msg = keys[0].Name + " is used by another app"
		case taken == len(keys):
			msg = "Other apps use all of these shortcuts"
		default:
			msg = "Couldn't set up the shortcut"
		}
	}
	g.mu.Lock()
	g.launcherName, g.launcherErr = name, msg
	if auto && got != "" && g.st.LauncherAuto != got && g.launcherKeyLocked() == "" {
		g.st.LauncherAuto = got
		g.saveLocked()
	}
	notify := g.onLauncherKey
	g.mu.Unlock()
	if msg != "" {
		log.Printf("launcher hotkey: %s", msg)
	}
	if notify != nil {
		notify(name)
	}
}

// autoLauncherKeys is what automatic mode tries, in order: the preset it settled on before, then this OS's presets,
// leaving out the ones another launcher is set up for (foreignLauncherKeys).
func autoLauncherKeys(settled string) []platform.LauncherKey {
	avoid := foreignLauncherKeys()
	var keys []platform.LauncherKey
	if k, ok := platform.LauncherKeyByID(settled); ok && !avoid[k.ID] {
		keys = append(keys, k)
	}
	for _, k := range platform.LauncherKeys {
		if k.ID != settled && !avoid[k.ID] {
			keys = append(keys, k)
		}
	}
	return keys
}

func (g *shellGlue) SetHotkey(on bool) server.ShellState {
	_, err := setHotkey(on, g.onPress)
	g.mu.Lock()
	g.hotkeyErr = ""
	switch {
	case errors.Is(err, platform.ErrHotkeyTaken):
		g.hotkeyErr = "Another app already uses " + platform.HotkeyName
	case err != nil:
		g.hotkeyErr = "Couldn't set up the shortcut"
		log.Printf("hotkey: %v", err)
	}
	if g.st.HotkeyOff == on {
		g.st.HotkeyOff = !on
		g.saveLocked()
	}
	herr := g.hotkeyErr
	g.mu.Unlock()
	if herr != "" {
		log.Printf("hotkey: %s", herr)
	}
	return g.State()
}

func (g *shellGlue) OpenSettings(page string) error { return platform.OpenShellSettings(page) }

func (g *shellGlue) saveLocked() {
	data, _ := json.Marshal(g.st)
	if err := os.WriteFile(g.path, data, 0o600); err != nil {
		log.Printf("shell: %v", err)
	}
}

// jumpItems builds the Jump List: the fixed tasks and up to 8 paired devices (minus the ones the user removed).
func jumpItems(devs []model.Device, removed []string) (tasks, devices []platform.JumpItem) {
	for _, t := range jumpTasks {
		tasks = append(tasks, platform.JumpItem{Title: t.title, Desc: t.desc, Args: taskArgs(t.name)})
	}
	for _, d := range devs {
		if len(devices) == 8 {
			break
		}
		args := taskArgs(deviceTask + d.ID)
		if slices.Contains(removed, args) {
			continue
		}
		name := strings.TrimLeft(platform.CleanDisplay(d.Name, 60), "@ ") // "@…" could be read as an indirect string
		if name == "" {
			continue
		}
		desc := "Open " + name + " in Orbithread"
		if !d.Online {
			desc += " (offline)"
		}
		devices = append(devices, platform.JumpItem{Title: name, Desc: desc, Args: args})
	}
	return tasks, devices
}

// refreshJumpList rewrites the Jump List when its content changed (called on the tooltip timer, so changes are
// picked up within 30 s and never more often).
func (g *shellGlue) refreshJumpList(devs []model.Device) {
	g.mu.Lock()
	removed := slices.Clone(g.st.JumpRemoved)
	g.mu.Unlock()
	tasks, devices := jumpItems(devs, removed)
	var sig strings.Builder
	sig.WriteString("jump\x00") // never empty: no devices is a content too
	for _, it := range devices {
		fmt.Fprintf(&sig, "%s\x00%s\x00%s\x00", it.Args, it.Title, it.Desc)
	}
	g.mu.Lock()
	same := g.jumpSig == sig.String() && g.jumpSig != ""
	g.mu.Unlock()
	if same {
		return
	}
	gone, err := platform.SetJumpList(tasks, devices)
	if err != nil {
		if !errors.Is(err, platform.ErrUnsupported) {
			log.Printf("jump list: %v", err)
		}
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.jumpSig = sig.String()
	if len(gone) > 0 {
		for _, a := range gone {
			if !slices.Contains(g.st.JumpRemoved, a) {
				g.st.JumpRemoved = append(g.st.JumpRemoved, a)
			}
		}
		if n := len(g.st.JumpRemoved); n > maxJumpRemoved {
			g.st.JumpRemoved = g.st.JumpRemoved[n-maxJumpRemoved:]
		}
		g.saveLocked()
		g.jumpSig = "" // rebuild without them next time
	}
}

// taskbarButton runs a thumbnail toolbar button (platform.OnTaskbarMedia) and shows the new state soon after.
func taskbarButton(srv *server.Server) func(action string) {
	return func(action string) {
		if err := srv.LocalMediaControl(action); err != nil {
			log.Printf("taskbar media %s: %v", action, err)
		}
		time.Sleep(300 * time.Millisecond)
		platform.SetTaskbarMedia(toTaskbar(srv.LocalMedia()))
	}
}

// taskbarMedia keeps the thumbnail toolbar in step with this PC's media session while the window has a taskbar
// button (the session is read at most every 2 s, as for Status).
func taskbarMedia(srv *server.Server, done <-chan struct{}) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if platform.TaskbarShown() {
				platform.SetTaskbarMedia(toTaskbar(srv.LocalMedia()))
			}
		}
	}
}

func toTaskbar(m *model.Media) platform.TaskbarMedia {
	if m == nil {
		return platform.TaskbarMedia{}
	}
	return platform.TaskbarMedia{Has: true, Playing: m.State == model.MediaPlaying, CanPrev: m.CanPrev, CanNext: m.CanNext}
}

// tooltipText is the tray tooltip: "Orbit — 4 of 6 online · 2 charging" (accessories count as charging, not as
// devices; "Screen shared" first while a screen stream is open).
func tooltipText(devs []model.Device, viewers int) string {
	on, total, charging := 0, 0, 0
	for _, d := range devs {
		if d.Online && d.Battery != nil && d.Battery.Charging {
			charging++
		}
		if d.Source == "accessory" {
			continue
		}
		total++
		if d.Online {
			on++
		}
	}
	s := "Orbithread — "
	if viewers > 0 {
		s += "Screen shared · "
	}
	s += fmt.Sprintf("%d of %d online", on, total)
	if charging > 0 {
		s += fmt.Sprintf(" · %d charging", charging)
	}
	return s
}
