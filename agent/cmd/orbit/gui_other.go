// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin && !linux

package main

func installFlowMac(f flags) (done bool, code int)   { return false, 0 }
func installFlowLinux(f flags) (done bool, code int) { return false, 0 }

func trayName() string { return "tray" }

func uninstallText() string {
	return "Remove Orbithread from this PC?\n\nThis removes the program, its autostart entry, Start menu shortcut, Apps entry, " +
		"notification and tel: link registrations and its firewall rules (one admin prompt)."
}

func crashLog() {}
