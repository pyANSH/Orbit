// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"slices"
	"testing"
)

// Dictation's presets are none of Orbit's other shortcuts, Ctrl+Win and Ctrl+Space (what the owner asked for) are
// there, and a preset whose keys are all part of another's can't be picked with it.
func TestDictKeysPresets(t *testing.T) {
	var taken []string
	for _, k := range LauncherKeys {
		taken = append(taken, k.Name)
	}
	for _, keys := range ActionKeys {
		for _, k := range keys {
			taken = append(taken, k.Name)
		}
	}
	taken = append(taken, HotkeyName)
	for _, k := range DictKeys {
		if slices.Contains(taken, k.Name) {
			t.Errorf("%s is another shortcut of Orbithread's", k.Name)
		}
		if k.Modifiers() != (k.hk == 0) {
			t.Errorf("%s: an ordinary key needs RegisterHotKey's modifiers", k.Name)
		}
	}
	for _, id := range []string{"ctrl+win", "ctrl+space"} {
		if _, ok := DictKeyByID(id); !ok {
			t.Errorf("no %s", id)
		}
	}
	if !DictKeysClash("ctrl+win", "ctrl+shift+win") || !DictKeysClash("ctrl+space", "ctrl+space") || DictKeysClash("ctrl+win", "ctrl+space") {
		t.Error("clashes")
	}
}
