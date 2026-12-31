// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"os"
	"path/filepath"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

func init() { glassGuard = guardExe }

// guardExe is the program that puts the taskbar back when Windows removes the Microsoft Store package while the shell is
// on; "" in the direct download, whose own uninstall does it.
func guardExe() string {
	if !platform.Packaged() {
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return core.GuardName // it won't be found, and the taskbar stays
	}
	return filepath.Join(filepath.Dir(exe), core.GuardName)
}
