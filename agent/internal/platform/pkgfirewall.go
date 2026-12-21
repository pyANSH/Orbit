// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"strconv"
	"strings"
)

// The Microsoft Store package declares Orbit's inbound firewall rules in its manifest (desktop2:FirewallRules,
// packaging/windows/msix/AppxManifest.xml.in); Windows adds them for the packaged Orbit.exe when the package is
// installed and removes them with it. They can name only a direction, protocol, port range and network profile —
// no interface and no remote or local address (docs/WINDOWS-STORE.md) — so the tailnet-only scope of the direct
// download's rule comes from Orbit's own listeners there (127.0.0.1 + this PC's Tailscale addresses only).

const (
	// PackagePort is the API port the Store package's firewall rule opens (TCP, private networks: Tailscale
	// marks its adapter private). model.DefaultPort; another port needs a rule of the user's own.
	PackagePort = 17800
	// PackageLANPort is the home network port the Store package's rules open (TCP + UDP, private and domain
	// networks). config.DefaultLANPort.
	PackageLANPort = 17801
)

// packageRule is what one stored firewall rule (a FirewallRules registry value: "v2.33|Action=Allow|Active=TRUE|
// Dir=In|Protocol=6|LPort=17800|Profile=Private|App=…|Name=…|EmbedCtxt=…|") says about inbound traffic to exe on
// port over protocol ("6" TCP, "17" UDP): allow = an active Allow rule covers it on private networks, block = an
// active Block rule does (Windows' "allow access?" prompt leaves one behind when it is declined; block wins).
func packageRule(raw, exe string, port int, protocol string) (allow, block bool) {
	f := map[string]string{}
	var profiles []string
	for _, part := range strings.Split(raw, "|") {
		if k, v, ok := strings.Cut(part, "="); ok {
			f[k] = v
			if k == "Profile" {
				profiles = append(profiles, strings.ToLower(v))
			}
		}
	}
	if f["Active"] != "TRUE" || f["Dir"] != "In" || !strings.EqualFold(f["App"], exe) || exe == "" {
		return false, false
	}
	if p := f["Protocol"]; p != "" && p != protocol {
		return false, false
	}
	if lp, ok := f["LPort"]; ok && !portIn(lp, port) {
		return false, false
	}
	private := len(profiles) == 0 // none = all profiles
	for _, p := range profiles {
		private = private || p == "private"
	}
	if !private {
		return false, false
	}
	return f["Action"] == "Allow", f["Action"] == "Block"
}

// portIn reports whether port is in an LPort value: "17800", "17800-17801" or a comma list of those.
func portIn(v string, port int) bool {
	for _, item := range strings.Split(v, ",") {
		lo, hi, ok := strings.Cut(strings.TrimSpace(item), "-")
		if !ok {
			hi = lo
		}
		a, err1 := strconv.Atoi(lo)
		b, err2 := strconv.Atoi(hi)
		if err1 == nil && err2 == nil && a <= port && port <= b {
			return true
		}
	}
	return false
}

// packageRulesState judges the stored rules for exe, port and protocol: "ok" (allowed), "blocked" or "missing".
func packageRulesState(rules []string, exe string, port int, protocol string) string {
	allowed := false
	for _, raw := range rules {
		allow, block := packageRule(raw, exe, port, protocol)
		if block {
			return "blocked"
		}
		allowed = allowed || allow
	}
	if allowed {
		return "ok"
	}
	return "missing"
}

// packageLANFirewall is EnsureLANFirewall in the Store build: the package's rules cover the default home network
// port, and nothing is added through UAC.
func packageLANFirewall(port int) error {
	if port != PackageLANPort {
		return fmt.Errorf("the Microsoft Store version of Orbithread opens the home network port %d only; set it back to %d", PackageLANPort, PackageLANPort)
	}
	return nil
}
