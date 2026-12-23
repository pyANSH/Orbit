// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"

	"orbit/internal/platform"
)

// macInstallText lists exactly what Install does on macOS (docs/TRANSPARENCY.md, macOS).
const macInstallText = `Orbithread works best from your Applications folder.

Orbithread will:
• copy itself to %s
• open at login, in the menu bar (turn this off in Orbithread's menu or in System Settings → General → Login Items)

Nothing else is changed. To remove Orbithread, choose Uninstall in its settings or drag it from Applications to the Trash.`

// installFlowMac offers "Move to Applications" (or an update of the installed copy) when Orbit.app runs from
// somewhere else, e.g. Downloads. done = this process should exit (the installed copy was started).
func installFlowMac(f flags) (done bool, code int) {
	app := platform.RunningApp()
	if app == "" || platform.Sandboxed() || samePath(app, platform.InstalledApp()) {
		// a bare binary (development), the App Store build (macOS installs it; it never copies itself or hands
		// over to a Developer ID copy in /Applications), or already the installed copy
		return false, 0
	}
	opt := installOptions(f)
	if !platform.IsInstalled() {
		if !platform.Ask("Move Orbithread to Applications?", fmt.Sprintf(macInstallText, platform.InstallDir()), "Move to Applications", "Not Now") {
			return false, 0
		}
		if err := platform.Install(opt); err != nil {
			platform.Alert("Orbithread couldn't be installed", err.Error()+"\n\nIt will run from here this time.")
			return false, 0
		}
		return true, openInstalled()
	}
	exe, _ := os.Executable()
	if !sameContent(exe, platform.InstalledExe()) &&
		platform.Ask("Update Orbithread?", fmt.Sprintf("Replace the Orbithread in %s with this version (%s)?", platform.InstallDir(), version), "Update", "Open Installed") {
		opt.KeepAutostart = true
		if err := platform.Install(opt); err != nil {
			platform.Alert("Orbithread couldn't be updated", err.Error())
		}
	}
	return true, openInstalled()
}

// openInstalled starts the installed Orbit.app through Launch Services (-n: this process is "Orbit" too).
func openInstalled() int {
	if err := exec.Command("/usr/bin/open", "-n", platform.InstalledApp()).Start(); err != nil {
		platform.Alert("Orbithread couldn't be started", err.Error())
		return 1
	}
	return 0
}

func installFlowLinux(f flags) (done bool, code int) { return false, 0 }

func trayName() string { return "menu bar" }

func uninstallText() string {
	return "Remove Orbithread from this Mac?\n\nThis removes the app and its Open at Login entry."
}

// crashLog sends the Go runtime's crash report (panics, fatal errors) to <DataDir>/crash.log as well.
func crashLog() {
	f, err := os.OpenFile(filepath.Join(platform.DataDir(), "crash.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		log.Printf("crash log: %v", err)
	}
	f.Close() // SetCrashOutput keeps its own duplicate
}
