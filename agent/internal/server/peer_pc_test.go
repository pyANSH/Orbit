// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"testing"

	"orbit/internal/model"
)

// The keys a Mac's capture sends onto each kind of shared-mouse target are what platform.ShareTargetOS made of the
// device's raw OS before compat: Command as Ctrl for any device but a Mac, Windows' shortcuts for Windows only.
// Other hosts' captures ignore them, and their profiles leave them off.
func TestShareKeys(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	for _, c := range []struct {
		kind, os  string
		ctrl, win bool
	}{
		{"pc", "darwin", false, false}, {"laptop", "macOS", false, false}, {"pc", "windows", true, true},
		{"pc", "Windows", true, true}, {"server", "linux", true, false}, {"phone", "android", true, false},
		{"pc", "", true, false}, {"phone", "", true, false},
	} {
		goos = "darwin"
		k := shareKeys(model.Device{Kind: c.kind, OS: c.os})
		if k.CtrlForCommand != c.ctrl || k.WindowsShortcuts != c.win {
			t.Errorf("Mac → %s/%s: %+v", c.kind, c.os, k)
		}
		for _, g := range []string{"windows", "linux"} {
			goos = g
			if k := shareKeys(model.Device{Kind: c.kind, OS: c.os}); k.CtrlForCommand || k.WindowsShortcuts {
				t.Errorf("%s → %s/%s: %+v", g, c.kind, c.os, k)
			}
		}
	}
}
