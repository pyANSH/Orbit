// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !store

package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"orbit/internal/platform"
	"orbit/internal/server"
)

// Self-installation of the direct download (Orbit.exe from GitHub Releases): the first start offers to install,
// a newer Orbit.exe offers to replace the installed copy, and the install / uninstall commands. The Microsoft
// Store build has none of this (install_store.go): Windows installs, updates and removes the package.

// installUsage is the install commands' part of the usage text (main.go).
const installUsage = `  install [--quiet]              install for this user (tray, autostart; Windows: firewall rule; Linux: the
                                 systemd user service, enabled and started)
  uninstall [--quiet] [--purge]  remove Orbithread (--purge also deletes settings and logs)
`

// installText lists exactly what Install does (docs/TRANSPARENCY.md has the same list with how to undo each).
const installText = `Install Orbithread for this Windows user?

Orbithread will:
• copy itself to %s
• start in the tray when you sign in (you can turn this off in Orbithread or in Task Manager → Startup apps)
• add a Start menu shortcut and an entry in Settings → Apps for uninstalling
• appear as a choice for phone-number (tel:) links in Settings → Default apps (your default doesn't change)
• ask Windows once (admin prompt for netsh) to let only your Tailscale devices reach it on port %d

Nothing else is changed. Uninstall removes all of it.

Yes: install.   No: run without installing (this time only, from here).`

// installFlow offers install/update when not running the installed copy. done = this process should exit.
func installFlow(f flags) (done bool, code int) {
	exe, err := os.Executable()
	if err != nil {
		return false, 0
	}
	installed := platform.InstalledExe()
	if samePath(exe, installed) {
		return false, 0
	}
	opt := installOptions(f)
	if !platform.IsInstalled() {
		if !platform.Confirm("Install Orbithread", fmt.Sprintf(installText, platform.InstallDir(), opt.Port)) {
			return false, 0 // portable run
		}
		if err := platform.Install(opt); err != nil {
			// The firewall rule is the last step: the app itself is installed, only remote access may be blocked.
			if !strings.HasPrefix(err.Error(), "firewall rule:") {
				platform.Alert("Orbithread", "Orbithread couldn't be installed:\n\n"+err.Error()+"\n\nIt will run from here this time.")
				return false, 0
			}
			platform.Alert("Orbithread", "Orbithread is installed, but the firewall rule couldn't be added:\n\n"+err.Error())
		}
		return true, launchInstalled(nil)
	}
	if !sameContent(exe, installed) &&
		platform.Confirm("Update Orbithread", fmt.Sprintf("Replace the installed Orbithread with this version (%s)?", version)) {
		if err := platform.Install(opt); err != nil {
			platform.Alert("Orbithread", "Orbithread couldn't be updated:\n\n"+err.Error())
		}
	}
	return true, launchInstalled(nil)
}

func cmdInstall(f flags) int {
	platform.AttachConsole()
	if err := platform.Install(installOptions(f)); err != nil {
		fmt.Fprintln(os.Stderr, "install:", err)
		if !f.quiet {
			platform.Alert("Orbithread", "Orbithread couldn't be installed:\n\n"+err.Error())
		}
		return 1
	}
	fmt.Println("Installed", platform.InstalledExe())
	if runtime.GOOS == "linux" { // Install enabled and started the systemd user service (platform/install_linux.go)
		return 0
	}
	if f.quiet {
		return launchInstalled([]string{"--background"})
	}
	return launchInstalled(nil)
}

func cmdUninstall(f flags) int {
	platform.AttachConsole()
	if !f.quiet && !platform.Confirm("Uninstall Orbithread", uninstallText()+purgeNote(f.purge)) {
		return 0
	}
	quitRunning(f)()
	server.RecoverGlass() // it may have been killed with the Windows taskbar hidden, and what says so may go now
	if err := platform.Uninstall(f.purge); err != nil {
		fmt.Fprintln(os.Stderr, "uninstall:", err)
		if !f.quiet {
			platform.Alert("Orbithread", "Orbithread couldn't be removed:\n\n"+err.Error())
		}
		return 1
	}
	if !f.quiet {
		platform.Alert("Orbithread", "Orbithread was removed.")
	}
	return 0
}

func purgeNote(purge bool) string {
	if purge {
		return " Your settings, pairings and logs are deleted too."
	}
	return " Your settings and pairings stay in " + platform.DataDir() + " (uninstall --purge removes them too)."
}
