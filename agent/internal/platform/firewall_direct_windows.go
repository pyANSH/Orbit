// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && !store

package platform

import (
	"errors"
	"fmt"
	"os"
)

// The direct download's firewall check and fix: the "Orbit" rule Install adds through UAC (install_windows.go).
// The Microsoft Store build declares its rules in the package instead (firewall_store_windows.go).

// FirewallFix adds the "Orbit" inbound rule (one UAC prompt).
const FirewallFix = "firewall.allow"

// FirewallState reports whether the "Orbit" inbound rule (the one Install adds: TCP port to this Orbit.exe,
// tailnet remote and local addresses, all profiles) exists, matches and is enabled.
func FirewallState(port int) (state, detail string) {
	exe, err := os.Executable()
	if err != nil {
		return "unknown", "Couldn't find Orbithread's own path"
	}
	switch firewallRule(exe, port) {
	case ruleOK:
		return "ok", fmt.Sprintf("Orbithread's firewall rule lets your devices in on port %d", port)
	case ruleDiffers:
		return "bad", "Orbithread's firewall rule is turned off or for another port or copy of Orbithread"
	case ruleMissing:
		return "bad", "Windows Firewall has no rule letting your devices reach Orbithread"
	}
	return "unknown", "Couldn't read the Windows Firewall rules"
}

// FixFirewall adds (or rewrites) the "Orbit" rule for the running Orbit.exe through one UAC prompt.
func FixFirewall(port int) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := writeFirewallRule(exe, port); err != nil {
		if errors.Is(err, errUACDeclined) {
			return errors.New("Windows didn't allow the firewall rule (UAC declined)")
		}
		return err
	}
	return nil
}
