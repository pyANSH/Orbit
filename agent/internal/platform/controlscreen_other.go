// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

// No control screen here yet (macOS can come later): the dashboard says it isn't available.

// ControlDisplays: none listed.
func ControlDisplays() []ControlDisplay { return nil }

// OpenControl: false, not supported here.
func OpenControl(monitor string, launch func() string) bool { return false }

// CloseControl: nothing to close.
func CloseControl() {}

// ResetControl: nothing to reload.
func ResetControl() {}

// SetControlOnTop: no window to move.
func SetControlOnTop(top bool) {}

// ControlShown: never.
func ControlShown() bool { return false }

// ControlSupported: no control screen on this OS.
func ControlSupported() bool { return false }
