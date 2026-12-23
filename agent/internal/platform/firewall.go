// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "strings"

// First-run setup's "firewall" check (docs/ONBOARDING.md 2). Per OS: FirewallState, FixFirewall, FirewallFix
// (the fix id the dashboard shows, "" = none) and OpenTailscaleApp (firewall_windows.go, firewall_darwin.go,
// firewall_other.go). States are "ok", "warn", "bad" or "unknown".

// macFirewall judges socketfilterfw's answers: --getglobalstate, --getblockall and --getappblocked <exe>.
func macFirewall(global, blockAll, app string) (state, detail string) {
	g := strings.ToLower(global)
	switch {
	case strings.Contains(g, "disabled") || strings.Contains(g, "state = 0"):
		return "ok", "The macOS firewall is off"
	case !strings.Contains(g, "enabled"):
		return "unknown", "Couldn't read the macOS firewall state"
	}
	if b := strings.ToLower(blockAll); strings.Contains(b, "enabled") && !strings.Contains(b, "disabled") {
		return "bad", "The firewall blocks all incoming connections — turn that off for Orbithread to be reachable"
	}
	a := strings.ToLower(app)
	switch {
	case strings.Contains(a, "block") && !strings.Contains(a, "not block"):
		return "bad", "The macOS firewall blocks Orbithread"
	case strings.Contains(a, "permit") || strings.Contains(a, "allow"):
		return "ok", "The firewall is on and lets Orbithread in"
	}
	return "ok", "The firewall is on; macOS asks the first time a device connects"
}
