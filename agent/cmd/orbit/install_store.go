// SPDX-License-Identifier: GPL-3.0-or-later

//go:build store

package main

import (
	"fmt"
	"os"

	"orbit/internal/platform"
)

// The Microsoft Store build is installed, updated and removed by Windows (MSIX, docs/WINDOWS-STORE.md): it never
// offers to install itself, and the install / uninstall commands only say so. Autostart, the Start menu entry,
// tel: links, toasts and the firewall rule come from the package manifest instead
// (packaging/windows/msix/AppxManifest.xml.in).

const storeManaged = "This copy of Orbithread comes from the Microsoft Store: Windows installs, updates and removes it " +
	"(Settings → Apps → Installed apps → Orbithread → Uninstall)."

// installUsage: no install commands in the usage text.
const installUsage = ""

// installFlow: the packaged app always runs where Windows installed it.
func installFlow(f flags) (done bool, code int) { return false, 0 }

func cmdInstall(f flags) int { return storeOnly(f) }

func cmdUninstall(f flags) int { return storeOnly(f) }

func storeOnly(f flags) int {
	platform.AttachConsole()
	fmt.Fprintln(os.Stderr, storeManaged)
	if !f.quiet {
		platform.Alert("Orbithread", storeManaged)
	}
	return 2
}
