// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && store

package platform

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows/registry"
)

// The Microsoft Store build's firewall check. Its rules come with the package (pkgfirewall.go): there is nothing
// to fix through UAC, so FirewallFix is empty and the check only says whether Windows has them.

// FirewallFix: none in the Store build (no elevation; the package declares the rule).
const FirewallFix = ""

// FirewallState reports whether the package's rule lets inbound TCP reach this Orbit.exe on port.
func FirewallState(port int) (state, detail string) {
	if port != PackagePort {
		return "bad", fmt.Sprintf("The Microsoft Store version of Orbithread opens port %d only; set Orbithread's port back to %d", PackagePort, PackagePort)
	}
	exe, err := os.Executable()
	if err != nil {
		return "unknown", "Couldn't find Orbithread's own path"
	}
	rules, err := firewallRules()
	if err != nil {
		return "unknown", "Couldn't read the Windows Firewall rules"
	}
	switch packageRulesState(rules, exe, port, "6") {
	case "ok":
		return "ok", fmt.Sprintf("Windows Firewall lets your devices in on port %d on private networks (Tailscale is one)", port)
	case "blocked":
		return "bad", "A Windows Firewall rule blocks Orbithread: allow it in Windows Security → Firewall & network protection → Allow an app through firewall"
	}
	return "warn", "Windows Firewall shows no rule for Orbithread yet; Windows adds it with the package (reinstall Orbithread from the Microsoft Store if it stays missing)"
}

// FixFirewall is unsupported: the Store build never elevates.
func FixFirewall(port int) error {
	return errors.New("the Microsoft Store version of Orbithread gets its firewall rule from Windows with the package; reinstall it from the Microsoft Store if the rule is missing")
}

// firewallRules reads every stored rule (readable without elevation).
func firewallRules() ([]string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, fwRulesKey, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer k.Close()
	names, err := k.ReadValueNames(0)
	if err != nil {
		return nil, err
	}
	var rules []string
	for _, n := range names {
		if v, _, err := k.GetStringValue(n); err == nil {
			rules = append(rules, v)
		}
	}
	return rules, nil
}
