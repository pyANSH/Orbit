// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// The Start menu shortcut under the app's old name goes when it is ours; another program's link of that name stays.
func TestRemoveOldShortcut(t *testing.T) {
	dir := t.TempDir()
	exe, other := filepath.Join(dir, "Orbit.exe"), filepath.Join(dir, "other.exe")
	for _, f := range []string{exe, other} {
		if err := os.WriteFile(f, []byte("MZ"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lnk := filepath.Join(dir, "Orbit.lnk")
	for _, c := range []struct {
		target string
		gone   bool
	}{{other, false}, {exe, true}} {
		if err := writeShortcut(lnk, c.target); err != nil {
			t.Fatal(err)
		}
		removeOldShortcut(lnk, exe)
		if isFile(lnk) == c.gone {
			t.Errorf("link to %s: still there %v", filepath.Base(c.target), !c.gone)
		}
	}
	removeOldShortcut(lnk, exe) // none left: nothing happens
}
