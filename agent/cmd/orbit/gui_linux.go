// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime/debug"

	"orbit/internal/platform"
)

func installFlowMac(f flags) (done bool, code int) { return false, 0 }

// installFlowLinux: Orbit comes from the .deb (or runs from where it is); `orbit install` sets up a downloaded copy.
func installFlowLinux(f flags) (done bool, code int) { return false, 0 }

func trayName() string { return "system tray (top bar)" }

func uninstallText() string {
	return "Stop Orbithread from starting at login?\n\nThis disables and stops the orbit systemd user service and removes " +
		"what `orbit install` copied to ~/.local. A package install stays: remove it with `sudo apt remove orbit`."
}

// crashLog sends the Go runtime's crash report (panics, fatal errors) to <DataDir>/crash.log as well (the systemd
// journal keeps stderr too: journalctl --user -u orbit).
func crashLog() {
	f, err := os.OpenFile(filepath.Join(platform.DataDir(), "crash.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		log.Printf("crash log: %v", err)
	}
	f.Close()
}
