// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && store

package platform

import "errors"

// The Microsoft Store build (MSIX, docs/WINDOWS-STORE.md) has no self-installer: Windows installs, updates and
// removes the package, and its manifest declares what install_windows.go does by hand in the direct download
// (autostart as a StartupTask, the Start menu entry, tel: links, the toast activator, the execution alias, the
// firewall rules).

// ErrStoreManaged: Install and Uninstall in the Microsoft Store build.
var ErrStoreManaged = errors.New("this Orbithread comes from the Microsoft Store: Windows installs, updates and removes it")

// Install is unsupported: the package is already installed.
func Install(opt InstallOptions) error { return ErrStoreManaged }

// Uninstall is unsupported: Settings → Apps → Installed apps → Orbit → Uninstall removes the package.
func Uninstall(purge bool) error { return ErrStoreManaged }

// InstalledVersion is unknown: there is no self-update to compare it with.
func InstalledVersion() string { return "" }

// RemoveReplacedExes has nothing to do: no update ever renames an exe aside.
func RemoveReplacedExes() {}

// Autostart reports whether the package's startup task runs Orbit at sign-in.
func Autostart() bool {
	st, err := startupTaskState()
	return err == nil && (st == stEnabled || st == stEnabledByPolicy)
}

// SetAutostart switches the package's startup task (Settings, tray menu).
func SetAutostart(enabled bool) error {
	st, err := setStartupTask(enabled)
	if err != nil {
		return err
	}
	return startupTaskErr(enabled, st)
}
