// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// Home network identity on macOS and Linux (PROTOCOL 20.1). There is no Windows network profile to go by, and an
// interface name (en0, wlan0) is the same on every Wi-Fi the laptop joins, café included. So a network is named
// after its default gateway's MAC address and the subnet: "Home-WiFi · gw 3c:84:6a:12:34:56 · 192.168.1.0/24".
// The SSID in front is only a label, shown when the OS gives it (macOS 14.4+ hides it without location access):
// trust is matched on the "gw …" part alone. Pure parts here, untagged so the tests run on every OS; lan_linux.go
// and lan_darwin.go read the routing and neighbour tables.

import (
	"cmp"
	"encoding/binary"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// gwKeyRe matches the gateway identity at the end of a network name (anchored, so a label can't fake it).
var gwKeyRe = regexp.MustCompile(`(?:^| · )(gw [0-9a-f]{2}(?::[0-9a-f]{2}){5} · \d{1,3}(?:\.\d{1,3}){3}/\d{1,2})$`)

// NetworkKey is the gateway identity a network name ends with ("gw <mac> · <subnet>"), or "" for any other name:
// a Windows SSID or profile name, or an interface name that macOS / Linux builds before 4.9 stored.
func NetworkKey(name string) string {
	if m := gwKeyRe.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	return ""
}

// GatewayNetworkName names a network after its gateway's MAC and subnet, with an optional label (an SSID) first.
// "" when the MAC isn't a usable unicast address (not resolved yet): such a network is never trusted.
func GatewayNetworkName(label string, mac net.HardwareAddr, subnet netip.Prefix) string {
	if len(mac) != 6 || !subnet.Addr().Is4() || mac[0]&1 != 0 || slices.Equal(mac, net.HardwareAddr{0, 0, 0, 0, 0, 0}) {
		return ""
	}
	key := "gw " + mac.String() + " · " + subnet.Masked().String()
	if label = CleanDisplay(label, 32); label != "" {
		return label + " · " + key
	}
	return key
}

// gwIface is one up adapter with private IPv4 addresses, as the OS tables describe it.
type gwIface struct {
	Name    string
	Wifi    bool
	Open    bool           // Wi-Fi the OS says is unencrypted
	Label   string         // the Wi-Fi SSID when known
	Addrs   []netip.Prefix // private IPv4 addresses with their on-link prefix
	Gateway netip.Addr     // its default route's gateway (zero = none: never identified)
	Metric  int            // that route's metric (lower = preferred)
	Primary bool           // carries the system's preferred default route
	MAC     net.HardwareAddr
}

// gatewayLANNets turns adapters into LANNets: adapters with a default gateway first (primary, then by metric),
// each named after its gateway (Name and Key "" while the gateway's MAC isn't known, or without a gateway).
func gatewayLANNets(ifs []gwIface) []LANNet {
	ifs = slices.Clone(ifs)
	slices.SortStableFunc(ifs, func(a, b gwIface) int {
		if a.Gateway.IsValid() != b.Gateway.IsValid() {
			return boolFirst(a.Gateway.IsValid())
		}
		if a.Primary != b.Primary {
			return boolFirst(a.Primary)
		}
		return cmp.Compare(a.Metric, b.Metric)
	})
	var out []LANNet
	for _, i := range ifs {
		if len(i.Addrs) == 0 {
			continue
		}
		n := LANNet{Type: "ethernet", Addrs: i.Addrs}
		if i.Wifi {
			n.Type, n.Open = "wifi", i.Open
		}
		if i.Gateway.IsValid() {
			subnet := i.Addrs[0].Masked()
			for _, p := range i.Addrs {
				if p.Contains(i.Gateway) {
					subnet = p.Masked()
					break
				}
			}
			n.Name = GatewayNetworkName(i.Label, i.MAC, subnet)
			n.Key = NetworkKey(n.Name)
		}
		out = append(out, n)
	}
	return out
}

// boolFirst sorts true before false (a != b).
func boolFirst(a bool) int {
	if a {
		return -1
	}
	return 1
}

// neighKey is a neighbour cache key: an IPv4 address seen on one interface.
func neighKey(iface string, ip netip.Addr) string { return iface + "|" + ip.String() }

// ---- Linux: /proc/net/route and /proc/net/arp ------------------------------------------------------------------

// procRoute is one interface's default route.
type procRoute struct {
	gw     netip.Addr
	metric int
}

// parseProcDefaultGateways reads /proc/net/route: per interface, the gateway of its default route with the lowest
// metric. Routes without a gateway (point-to-point VPNs) don't count. Addresses are in host byte order.
func parseProcDefaultGateways(route string) map[string]procRoute {
	out := map[string]procRoute{}
	for i, line := range strings.Split(route, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&3 != 3 { // RTF_UP | RTF_GATEWAY
			continue
		}
		raw, err := strconv.ParseUint(f[2], 16, 32)
		if err != nil || raw == 0 {
			continue
		}
		var b [4]byte
		binary.NativeEndian.PutUint32(b[:], uint32(raw))
		metric, _ := strconv.Atoi(f[6])
		if r, ok := out[f[0]]; !ok || metric < r.metric {
			out[f[0]] = procRoute{gw: netip.AddrFrom4(b), metric: metric}
		}
	}
	return out
}

// parseProcARP reads /proc/net/arp: complete entries (ATF_COM) by neighKey.
func parseProcARP(arp string) map[string]net.HardwareAddr {
	out := map[string]net.HardwareAddr{}
	for i, line := range strings.Split(arp, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 6 {
			continue
		}
		ip, err := netip.ParseAddr(f[0])
		flags, ferr := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 32)
		mac, merr := net.ParseMAC(f[3])
		if err != nil || ferr != nil || merr != nil || flags&2 == 0 || len(mac) != 6 {
			continue
		}
		out[neighKey(f[5], ip)] = mac
	}
	return out
}

// linuxGateways fills in each adapter's default gateway (from /proc/net/route) and its MAC (from /proc/net/arp).
// The primary adapter is the one whose default route has the lowest metric.
func linuxGateways(ifs []gwIface, route, arp string) []gwIface {
	routes, neigh := parseProcDefaultGateways(route), parseProcARP(arp)
	primary := defaultRouteIface(route)
	out := slices.Clone(ifs)
	for i := range out {
		r, ok := routes[out[i].Name]
		if !ok {
			continue
		}
		out[i].Gateway, out[i].Metric, out[i].Primary = r.gw, r.metric, out[i].Name == primary
		out[i].MAC = neigh[neighKey(out[i].Name, r.gw)]
	}
	return out
}

// ---- macOS: `netstat -rn -f inet` and `arp -an` ---------------------------------------------------------------

// parseNetstatDefaults reads `netstat -rn -f inet`: per interface, the gateway of its "default" route, and the
// interface of the first unscoped one (the system's preferred route). Columns are found by the header line, which
// differs between macOS versions ("Destination Gateway Flags Netif Expire", older ones add Refs and Use). Routes
// whose gateway isn't an IPv4 address ("link#20" for a VPN) don't count.
func parseNetstatDefaults(out string) (gws map[string]netip.Addr, primary string) {
	gws = map[string]netip.Addr{}
	col := map[string]int{}
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == "Destination" {
			clear(col)
			for i, h := range f {
				col[h] = i
			}
			continue
		}
		gi, ok1 := col["Gateway"]
		ni, ok2 := col["Netif"]
		fi, ok3 := col["Flags"]
		if !ok1 || !ok2 || !ok3 || f[0] != "default" || len(f) <= max(gi, ni, fi) {
			continue
		}
		gw, err := netip.ParseAddr(f[gi])
		if err != nil || !gw.Is4() || !strings.Contains(f[fi], "G") {
			continue
		}
		iface := f[ni]
		if _, seen := gws[iface]; !seen {
			gws[iface] = gw
		}
		if primary == "" && !strings.Contains(f[fi], "I") { // I = scoped to its interface
			primary = iface
		}
	}
	return gws, primary
}

// parseArpAn reads `arp -an` ("? (192.168.1.1) at 3c:84:6a:2:4:56 on en0 ifscope [ethernet]") by neighKey.
// macOS prints MAC bytes without leading zeros; "(incomplete)" entries are skipped.
func parseArpAn(out string) map[string]net.HardwareAddr {
	res := map[string]net.HardwareAddr{}
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 6 || f[2] != "at" || f[4] != "on" {
			continue
		}
		ip, err := netip.ParseAddr(strings.Trim(f[1], "()"))
		if err != nil {
			continue
		}
		if mac := parseLooseMAC(f[3]); mac != nil {
			res[neighKey(f[5], ip)] = mac
		}
	}
	return res
}

// parseLooseMAC reads a 6-byte MAC whose bytes may have 1 or 2 hex digits ("3c:84:6a:2:4:56"); nil otherwise.
func parseLooseMAC(s string) net.HardwareAddr {
	parts := strings.Split(s, ":")
	if len(parts) != 6 {
		return nil
	}
	mac := make(net.HardwareAddr, 6)
	for i, p := range parts {
		if len(p) < 1 || len(p) > 2 {
			return nil
		}
		v, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return nil
		}
		mac[i] = byte(v)
	}
	return mac
}

// parseScutilKeys reads the keys out of scutil's answer to `list <pattern>` ("  subKey [0] = State:/…").
func parseScutilKeys(out string) []string {
	var keys []string
	for line := range strings.Lines(out) {
		if _, k, ok := strings.Cut(line, "] = "); ok && strings.Contains(line, "subKey [") {
			keys = append(keys, strings.TrimSpace(k))
		}
	}
	return keys
}

// parseScutilRouters reads the router macOS itself resolved for each adapter out of scutil's `show` of the
// State:/Network/Service/<id>/IPv4 dictionaries, one after another: InterfaceName, ARPResolvedIPAddress and
// ARPResolvedHardwareAddress, keyed like parseArpAn's result. A service without a resolved router (a VPN) has none.
func parseScutilRouters(out string) map[string]net.HardwareAddr {
	res := map[string]net.HardwareAddr{}
	var name string
	var ip netip.Addr
	var mac net.HardwareAddr
	flush := func() {
		if name != "" && ip.IsValid() && mac != nil {
			res[neighKey(name, ip)] = mac
		}
		name, ip, mac = "", netip.Addr{}, nil
	}
	for line := range strings.Lines(out) {
		if strings.HasPrefix(line, "<dictionary>") {
			flush()
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSpace(line), " : ")
		if !ok {
			continue
		}
		switch k {
		case "InterfaceName":
			name = v
		case "ARPResolvedIPAddress":
			ip, _ = netip.ParseAddr(v)
		case "ARPResolvedHardwareAddress":
			mac = parseLooseMAC(v)
		}
	}
	flush()
	return res
}

// darwinRouterMACs fills in the gateway MACs arp didn't give from what scutil showed.
func darwinRouterMACs(ifs []gwIface, scutil string) []gwIface {
	known := parseScutilRouters(scutil)
	for i := range ifs {
		if ifs[i].Gateway.IsValid() && len(ifs[i].MAC) == 0 {
			ifs[i].MAC = known[neighKey(ifs[i].Name, ifs[i].Gateway)]
		}
	}
	return ifs
}

// darwinGateways fills in each adapter's default gateway and its MAC from netstat and arp output.
func darwinGateways(ifs []gwIface, netstat, arp string) []gwIface {
	gws, primary := parseNetstatDefaults(netstat)
	neigh := parseArpAn(arp)
	out := slices.Clone(ifs)
	for i := range out {
		gw, ok := gws[out[i].Name]
		if !ok {
			continue
		}
		out[i].Gateway, out[i].Primary = gw, out[i].Name == primary
		out[i].MAC = neigh[neighKey(out[i].Name, gw)]
	}
	return out
}
