// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orbit/internal/model"
	"orbit/internal/platform"
)

func TestValidTask(t *testing.T) {
	for task, ok := range map[string]bool{"open": true, "find-phone": true, "lock-all": true, "send-clipboard": true,
		"screen": true, "notifications": true, "device:android-1": true, "device:bt:aabb": true,
		"": false, "quit": false, "show": false, "device:": false, "device:a b": false, "device:\"x": false,
		"open ": false, "OPEN": false, "device:" + strings.Repeat("x", 65): false} {
		if validTask(task) != ok {
			t.Errorf("validTask(%q) = %v", task, !ok)
		}
	}
	for _, j := range jumpTasks {
		if !validTask(j.name) || len(taskArgs(j.name)) > 100 {
			t.Errorf("task %q", j.name)
		}
	}
}

func TestJumpItems(t *testing.T) {
	var devs []model.Device
	for i := range 10 {
		devs = append(devs, model.Device{ID: "pc" + string(rune('a'+i)), Name: "PC‮ " + string(rune('A'+i)), Online: i%2 == 0})
	}
	devs = append([]model.Device{{ID: "blank", Name: "​"}}, devs...)
	tasks, items := jumpItems(devs, []string{"--task device:pcb"})
	if len(tasks) != len(jumpTasks) || tasks[0].Args != "--task open" || tasks[0].Title != "Open Orbithread" {
		t.Fatalf("tasks %+v", tasks)
	}
	if len(items) != 8 || items[0].Args != "--task device:pca" || items[1].Args != "--task device:pcc" {
		t.Fatalf("devices %+v", items)
	}
	if items[0].Title != "PC A" || items[0].Desc != "Open PC A in Orbithread" || !strings.HasSuffix(items[1].Desc, "in Orbithread") {
		t.Fatalf("device item %+v / %+v", items[0], items[1])
	}
	if items[2].Desc != "Open PC D in Orbithread (offline)" {
		t.Fatalf("offline item %+v", items[2])
	}
}

func TestTooltipText(t *testing.T) {
	chg := &model.Battery{Level: 50, Charging: true}
	devs := []model.Device{
		{ID: "self", Source: "self", Online: true},
		{ID: "lap", Source: "agent", Online: true, Battery: chg},
		{ID: "ph", Source: "report", Online: false, Battery: chg}, // offline: last known, not counted
		{ID: "acc", Source: "accessory", Online: true, Battery: chg},
	}
	if got := tooltipText(devs, 0); got != "Orbithread — 2 of 3 online · 2 charging" {
		t.Fatalf("got %q", got)
	}
	if got := tooltipText(devs[:1], 1); got != "Orbithread — Screen shared · 1 of 1 online" {
		t.Fatalf("got %q", got)
	}
}

func TestShellGluePersists(t *testing.T) {
	defer func(f func(bool, func()) (string, error)) { setHotkey = f }(setHotkey)
	setHotkey = func(bool, func()) (string, error) { return platform.HotkeyName, nil }
	path := filepath.Join(t.TempDir(), "shell.json")
	g := newShellGlue(path, nil, nil)
	if st := g.State(); !st.HotkeyOn || st.Hotkey != platform.HotkeyName {
		t.Fatalf("default %+v", st)
	}
	g.SetHotkey(false)
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"hotkeyOff":true`) {
		t.Fatalf("saved %s", data)
	}
	if st := newShellGlue(path, nil, nil).State(); st.HotkeyOn {
		t.Fatal("off not remembered")
	}
	os.WriteFile(path, []byte("{bad"), 0o600)
	if st := newShellGlue(path, nil, nil).State(); !st.HotkeyOn {
		t.Fatal("a broken file must fall back to the defaults")
	}
}

func TestShellGlueLauncher(t *testing.T) {
	defer func(k []platform.LauncherKey, f func(string, func()) (string, error)) {
		platform.LauncherKeys, setLauncherHotkey = k, f
	}(platform.LauncherKeys, setLauncherHotkey)
	platform.LauncherKeys = []platform.LauncherKey{{ID: "alt+space", Name: "Alt+Space"}, {ID: "ctrl+alt+space", Name: "Ctrl+Alt+Space"},
		{ID: "win+shift+k", Name: "Win+Shift+K"}}
	taken := map[string]bool{}
	var active string // what is registered now
	var calls []string
	setLauncherHotkey = func(id string, onPress func()) (string, error) {
		calls = append(calls, id)
		if id == "" {
			active = ""
			return "", nil
		}
		if taken[id] {
			return "", platform.ErrHotkeyTaken
		}
		if id == "win+shift+k" {
			return "", errors.New("boom")
		}
		if onPress == nil {
			t.Fatal("no callback")
		}
		active = id
		k, _ := platform.LauncherKeyByID(id)
		return k.Name, nil
	}
	path := filepath.Join(t.TempDir(), "shell.json")
	os.WriteFile(path, []byte(`{"hotkeyOff":true,"launcherKey":"cmd+shift+space"}`), 0o600) // a Mac's preset on a PC
	var hint []string
	g := newShellGlue(path, nil, func() {})
	g.onLauncherKey = func(name string) { hint = append(hint, name) }
	g.applyLauncher() // what start does for the launcher
	if st := g.State().Launcher; !st.On || st.Key != "" || st.Name != "Alt+Space" || st.Err != "" || active != "alt+space" {
		t.Fatalf("automatic: %+v (%s)", st, active)
	}

	// Automatic falls back to the next free preset; a chosen one that is taken stays off with a reason.
	taken["alt+space"] = true
	g.applyLauncher()
	if st := g.State().Launcher; st.Name != "Ctrl+Alt+Space" || active != "ctrl+alt+space" {
		t.Fatalf("fallback: %+v", st)
	}
	key := "alt+space"
	if st := g.SetLauncher(nil, &key).Launcher; st.Key != "alt+space" || st.Name != "" || st.Err != "Alt+Space is used by another app" || active != "" {
		t.Fatalf("chosen, taken: %+v (%s)", st, active)
	}
	taken["ctrl+alt+space"] = true
	key = ""
	if st := g.SetLauncher(nil, &key).Launcher; st.Name != "" || st.Err != "Couldn't set up the shortcut" { // the last one failed otherwise
		t.Fatalf("none free: %+v", st)
	}
	off := false
	calls = nil
	if st := g.SetLauncher(&off, nil).Launcher; st.On || st.Name != "" || st.Err != "" || len(calls) != 1 || calls[0] != "" {
		t.Fatalf("off: %+v %v", st, calls)
	}
	if hint[0] != "Alt+Space" || hint[1] != "Ctrl+Alt+Space" || hint[len(hint)-1] != "" {
		t.Fatalf("tray hints %q", hint)
	}

	// Saved with the other settings; older fields kept.
	key = "ctrl+alt+space"
	g.SetLauncher(nil, &key)
	data, _ := os.ReadFile(path)
	if s := string(data); !strings.Contains(s, `"hotkeyOff":true`) || !strings.Contains(s, `"launcherOff":true`) ||
		!strings.Contains(s, `"launcherKey":"ctrl+alt+space"`) {
		t.Fatalf("saved %s", data)
	}
	if st := newShellGlue(path, nil, nil).State(); st.HotkeyOn || st.Launcher.On || st.Launcher.Key != "ctrl+alt+space" {
		t.Fatalf("reloaded %+v", st)
	}
	on := true
	key = ""
	g.SetLauncher(&on, &key)
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "launcher") { // defaults leave no trace
		t.Fatalf("saved %s", data)
	}

	// Automatic remembers what it got: the next start keeps Ctrl+Alt+Space although Alt+Space is free again (the
	// other app just hadn't started yet), and skips a preset PowerToys Run is set up for.
	defer func(f func() map[string]bool) { foreignLauncherKeys = f }(foreignLauncherKeys)
	foreignLauncherKeys = func() map[string]bool { return map[string]bool{"alt+space": true} }
	taken = map[string]bool{}
	g = newShellGlue(path, nil, func() {})
	g.applyLauncher()
	if st := g.State().Launcher; st.Name != "Ctrl+Alt+Space" || active != "ctrl+alt+space" {
		t.Fatalf("PowerToys Run: %+v", st)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"launcherAuto":"ctrl+alt+space"`) {
		t.Fatalf("saved %s", data)
	}
	foreignLauncherKeys = func() map[string]bool { return nil }
	g = newShellGlue(path, nil, func() {})
	g.applyLauncher()
	if st := g.State().Launcher; st.Key != "" || st.Name != "Ctrl+Alt+Space" || active != "ctrl+alt+space" {
		t.Fatalf("settled: %+v", st)
	}
	key = "alt+space"
	g.SetLauncher(nil, &key)
	key = ""
	if st := g.SetLauncher(nil, &key).Launcher; st.Name != "Alt+Space" { // picking Automatic again settles afresh
		t.Fatalf("automatic again: %+v", st)
	}

	platform.LauncherKeys = nil // Linux: never asks the platform
	calls = nil
	g = newShellGlue(path, nil, nil)
	g.applyLauncher()
	if st := g.State().Launcher; !st.On || st.Name != "" || st.Err != "" || len(calls) != 0 {
		t.Fatalf("no launcher: %+v %v", st, calls)
	}
}

func TestPowerToysRunKeys(t *testing.T) {
	dir := t.TempDir()
	if powerToysRunKeysIn(dir) != nil {
		t.Fatal("not installed")
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"enabled":{"FancyZones":true}}`), 0o600)
	if k := powerToysRunKeysIn(dir); !k["alt+space"] || len(k) != 1 {
		t.Fatalf("default: %v", k)
	}
	os.MkdirAll(filepath.Join(dir, "PowerToys Run"), 0o700)
	os.WriteFile(filepath.Join(dir, "PowerToys Run", "settings.json"),
		[]byte(`{"properties":{"open_powerlauncher":{"win":false,"ctrl":true,"alt":false,"shift":true,"code":32,"key":"Space"}},"name":"PowerToys Run"}`), 0o600)
	if k := powerToysRunKeysIn(dir); !k["ctrl+shift+space"] || len(k) != 1 {
		t.Fatalf("custom: %v", k)
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"enabled":{"PowerToys Run":false}}`), 0o600)
	if powerToysRunKeysIn(dir) != nil {
		t.Fatal("PowerToys Run turned off")
	}
	for want, got := range map[string]string{"alt+space": hotkeyID(false, false, true, false, 32),
		"win+shift+k": hotkeyID(true, false, false, true, 'K'), "ctrl+alt+space": hotkeyID(false, true, true, false, 32),
		"": hotkeyID(false, false, true, false, 0x70)} {
		if want != got {
			t.Errorf("hotkeyID %q != %q", got, want)
		}
	}
}
