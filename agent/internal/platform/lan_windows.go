// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"log"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"orbit/internal/channel"
)

// GatewayNetworks is false: Windows names networks itself (SSID, network profile), see lan_other.go.
const GatewayNetworks = false

// LANNets are this PC's connected, physical Ethernet / Wi-Fi adapters with private IPv4 addresses (PROTOCOL 20.1),
// never Tailscale, VPN, VM or loopback adapters; the one Windows prefers (default gateway, lowest metric) first.
// Each is named on its own, so trust is judged per adapter: a Wi-Fi by its SSID, a wired network by the network
// profile Windows identified it as (IP_ADAPTER_ADDRESSES.NetworkGuid → NetworkList\Profiles\{guid}\ProfileName).
func LANNets() []LANNet {
	nics := adapters()
	sort.SliceStable(nics, func(i, j int) bool {
		a, b := nics[i], nics[j]
		if a.gateway != b.gateway {
			return a.gateway
		}
		return a.metric < b.metric
	})
	var ssids map[string]wlanNet
	var out []LANNet
	for _, n := range nics {
		if !n.up || n.virtual() || (n.ifType != ifTypeEthernet && n.ifType != ifTypeWiFi) {
			continue
		}
		ln := LANNet{Type: netType(n.ifType), Adapter: n.name}
		for _, a := range n.ipv4 {
			if ip, ok := netip.AddrFromSlice(a.IP.To4()); ok && ip.IsPrivate() {
				ones, _ := a.Mask.Size()
				ln.Addrs = append(ln.Addrs, netip.PrefixFrom(ip, ones))
			}
		}
		if len(ln.Addrs) == 0 {
			continue
		}
		if n.ifType == ifTypeWiFi {
			if ssids == nil {
				ssids = wlanSSIDs()
			}
			w := ssids[strings.ToUpper(n.guid)]
			ln.Name, ln.Open = w.ssid, w.open
		} else {
			ln.Name = profileName(n.network, n.gateway)
		}
		out = append(out, ln)
	}
	return out
}

const nlProfiles = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\NetworkList\Profiles\`

// profileName is the network profile name of an identified network ("" while Windows is still identifying it).
// Windows tells wired networks apart by their gateway: every network without one gets the same generic
// "Unidentified network" profile (in the UI language), so trusting that name would trust them all. Gateway-less
// adapters get "" (never trusted); a profile named generically is keyed on "Ethernet {NetworkGuid}" instead,
// which migrateEthernet never picks.
func profileName(g windows.GUID, gateway bool) string {
	if g == (windows.GUID{}) {
		return ""
	}
	id := strings.ToUpper(g.String())
	if !gateway {
		return "" // gateway-less wired networks are "Unidentified" and may share a GUID: never trustable
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, nlProfiles+id, registry.QUERY_VALUE); err == nil {
		v, _, err := k.GetStringValue("ProfileName")
		k.Close()
		if v = strings.TrimSpace(v); err == nil && v != "" && !GenericNetworkName(v) {
			return CleanDisplay(v, 128)
		}
	}
	return "Ethernet " + id
}

// lanRule is the firewall rule name for the home network port; Uninstall deletes it too.
const lanRule = appName + " LAN"

// lanRuleProfiles are the network profiles the home network rules apply on: never Public, where the "local
// subnet" is a café's or hotel's Wi-Fi. Versions before 4.0 used profile=any; EnsureLANFirewall narrows those.
const lanRuleProfiles = "private,domain"

// EnsureLANFirewall allows inbound TCP and UDP on port to Orbit.exe from the local subnet only, on private and
// domain networks (skipped when the rules already exist). Without it Windows drops the home network traffic.
//
// The Microsoft Store build declares these rules in its package instead (pkgfirewall.go) and never elevates.
func EnsureLANFirewall(port int) error {
	if channel.Store {
		return packageLANFirewall(port)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := quotablePath(exe); err != nil {
		return err
	}
	rules := lanRules()
	switch lanRulesState(rules, exe, port) {
	case lanRulesOK:
		return nil
	case lanRulesProfile: // an older version's rules (profile=any): one "set" narrows both
		cmd := fmt.Sprintf(`advfirewall firewall set rule name="%s" new profile=%s`, lanRule, lanRuleProfiles)
		if err := runElevated(netshExe(), cmd, time.Minute); err != nil {
			if errors.Is(err, errUACDeclined) {
				return errors.New("Windows didn't allow the firewall rule (UAC declined)")
			}
			return err
		}
		return nil
	}
	// "set rule … new" can't add the second protocol, so the rules are recreated: delete (if any) then add both.
	cmd := fmt.Sprintf(`advfirewall firewall delete rule name="%s"`, lanRule)
	if len(rules) > 0 {
		if err := runElevated(netshExe(), cmd, time.Minute); err != nil && !errors.Is(err, errUACDeclined) {
			log.Printf("firewall: %v", err)
		}
	}
	for _, proto := range []string{"TCP", "UDP"} {
		args := fmt.Sprintf(`advfirewall firewall add rule name="%s" dir=in action=allow program="%s" protocol=%s localport=%d remoteip=localsubnet profile=%s enable=yes`,
			lanRule, exe, proto, port, lanRuleProfiles)
		if err := runElevated(netshExe(), args, time.Minute); err != nil {
			if errors.Is(err, errUACDeclined) {
				return errors.New("Windows didn't allow the firewall rule (UAC declined)")
			}
			return err
		}
	}
	return nil
}

type lanRulesStatus int

const (
	lanRulesRecreate lanRulesStatus = iota // missing, or for another exe / port / remote than the local subnet
	lanRulesProfile                        // right exe and port, but not only private + domain (older versions: any)
	lanRulesOK
)

// lanRulesState judges the stored "Orbit LAN" rules (raw FirewallRules values; a rule lists one Profile= field
// per profile, none = all profiles, and one RA4= / RA6= field per remote address, none = any address). A rule
// whose remote addresses aren't exactly the local subnet (remoteip=localsubnet: RA4=LocalSubnet|RA6=LocalSubnet)
// is recreated: widened to any address, it would admit the whole internet on a forwarded port.
func lanRulesState(rules []string, exe string, port int) lanRulesStatus {
	tcp, udp, stale, wide := false, false, false, false
	for _, raw := range rules {
		f := map[string]string{}
		var profiles, remotes []string
		for _, part := range strings.Split(raw, "|") {
			if k, v, ok := strings.Cut(part, "="); ok {
				f[k] = v
				switch k {
				case "Profile":
					profiles = append(profiles, strings.ToLower(v))
				case "RA4", "RA6":
					remotes = append(remotes, k+"="+strings.ToLower(v))
				}
			}
		}
		if f["Name"] != lanRule {
			continue
		}
		slices.Sort(profiles)
		if !slices.Equal(profiles, []string{"domain", "private"}) {
			wide = true
		}
		slices.Sort(remotes)
		if f["Action"] != "Allow" || f["Active"] != "TRUE" || f["Dir"] != "In" || f["LPort"] != fmt.Sprint(port) ||
			!equalFoldPath(f["App"], exe) || !slices.Equal(remotes, []string{"RA4=localsubnet", "RA6=localsubnet"}) {
			stale = true
			continue
		}
		switch f["Protocol"] {
		case "6":
			tcp = true
		case "17":
			udp = true
		default:
			stale = true
		}
	}
	switch {
	case !tcp || !udp || stale:
		return lanRulesRecreate
	case wide:
		return lanRulesProfile
	}
	return lanRulesOK
}

// lanRules returns the stored firewall rules named "Orbit LAN" (readable without elevation).
func lanRules() []string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, fwRulesKey, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, err := k.ReadValueNames(0)
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		if v, _, err := k.GetStringValue(n); err == nil && strings.Contains(v, "|Name="+lanRule+"|") {
			out = append(out, v)
		}
	}
	return out
}

func equalFoldPath(a, b string) bool { return a != "" && strings.EqualFold(a, b) }
