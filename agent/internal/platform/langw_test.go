// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func lanFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "lan", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func pfx(s ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, p := range s {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}

func TestNetworkKey(t *testing.T) {
	mac, _ := net.ParseMAC("3c:84:6a:12:34:56")
	name := GatewayNetworkName("Home-WiFi", mac, netip.MustParsePrefix("192.168.1.20/24"))
	if name != "Home-WiFi · gw 3c:84:6a:12:34:56 · 192.168.1.0/24" {
		t.Fatalf("name %q", name)
	}
	if k := NetworkKey(name); k != "gw 3c:84:6a:12:34:56 · 192.168.1.0/24" {
		t.Fatalf("key %q", k)
	}
	if k := NetworkKey("gw 3c:84:6a:12:34:56 · 192.168.1.0/24"); k != "gw 3c:84:6a:12:34:56 · 192.168.1.0/24" {
		t.Fatalf("bare key %q", k)
	}
	// an SSID can't pass for another network's key: only the end of the name counts
	fake := GatewayNetworkName("Home · gw 3c:84:6a:12:34:56 · 192.168.1.0/24", net.HardwareAddr{2, 0, 0, 0, 0, 9}, netip.MustParsePrefix("192.168.1.9/24"))
	if k := NetworkKey(fake); k != "gw 02:00:00:00:00:09 · 192.168.1.0/24" {
		t.Fatalf("fake key %q (%q)", k, fake)
	}
	for _, old := range []string{"en0", "wlan0", "eth0", "Ethernet", "Home", "", "xgw 3c:84:6a:12:34:56 · 192.168.1.0/24",
		"gw 3c:84:6a:12:34:56 · 192.168.1.0/24 ", "gw 3C:84:6A:12:34:56 · 192.168.1.0/24"} {
		if k := NetworkKey(old); k != "" {
			t.Errorf("NetworkKey(%q) = %q", old, k)
		}
	}
	// no usable MAC: unnamed (never trusted)
	for _, m := range []net.HardwareAddr{nil, {0, 0, 0, 0, 0, 0}, {0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, {1, 0, 0x5e, 0, 0, 1}} {
		if n := GatewayNetworkName("x", m, netip.MustParsePrefix("10.0.0.2/24")); n != "" {
			t.Errorf("mac %v: %q", m, n)
		}
	}
}

func TestLinuxGateways(t *testing.T) {
	routes := parseProcDefaultGateways(lanFixture(t, "linux_route"))
	if r := routes["wlan0"]; r.gw != netip.MustParseAddr("192.168.1.1") || r.metric != 600 {
		t.Fatalf("wlan0 %+v", r)
	}
	if _, ok := routes["wg0"]; ok { // no gateway: a point-to-point VPN
		t.Fatal("wg0 has no gateway")
	}
	ifs := []gwIface{
		{Name: "docker0", Addrs: pfx("172.17.0.1/16")},
		{Name: "wlan0", Label: "Home-WiFi", Wifi: true, Addrs: pfx("192.168.1.20/24")},
		{Name: "eth0", Addrs: pfx("10.0.0.5/24")},
	}
	nets := gatewayLANNets(linuxGateways(ifs, lanFixture(t, "linux_route"), lanFixture(t, "linux_arp")))
	if len(nets) != 3 {
		t.Fatalf("%+v", nets)
	}
	// eth0 has the lowest-metric default route, but its gateway isn't resolved yet: listed first, unnamed
	if nets[0].Addrs[0] != pfx("10.0.0.5/24")[0] || nets[0].Name != "" || nets[0].Key != "" {
		t.Errorf("eth0 %+v", nets[0])
	}
	if nets[1].Name != "Home-WiFi · gw 3c:84:6a:12:34:56 · 192.168.1.0/24" || nets[1].Key != "gw 3c:84:6a:12:34:56 · 192.168.1.0/24" || nets[1].Type != "wifi" {
		t.Errorf("wlan0 %+v", nets[1])
	}
	if nets[2].Name != "" || nets[2].Type != "ethernet" { // docker0: no default gateway
		t.Errorf("docker0 %+v", nets[2])
	}
	// the same Wi-Fi name with another router (a café, an evil twin) is another network
	other := gatewayLANNets(linuxGateways(ifs[1:2], lanFixture(t, "linux_route"),
		"IP address HW type Flags HW address Mask Device\n192.168.1.1 0x1 0x2 de:ad:be:ef:00:01 * wlan0\n"))
	if other[0].Key == nets[1].Key || other[0].Key == "" {
		t.Errorf("café %+v", other[0])
	}
}

func TestDarwinGateways(t *testing.T) {
	gws, primary := parseNetstatDefaults(lanFixture(t, "darwin_netstat"))
	if primary != "en0" || gws["en0"] != netip.MustParseAddr("192.168.1.1") || gws["en7"] != netip.MustParseAddr("10.0.0.1") {
		t.Fatalf("%v %q", gws, primary)
	}
	if _, ok := gws["utun3"]; ok {
		t.Fatal("utun3: link gateway")
	}
	if gws, primary := parseNetstatDefaults(lanFixture(t, "darwin_netstat_old")); primary != "en0" || gws["en0"] != netip.MustParseAddr("192.168.1.1") {
		t.Fatalf("old netstat: %v %q", gws, primary)
	}
	arp := parseArpAn(lanFixture(t, "darwin_arp"))
	if m := arp[neighKey("en0", netip.MustParseAddr("192.168.1.23"))]; m.String() != "0a:0b:0c:0d:0e:0f" {
		t.Fatalf("loose MAC %v", m)
	}
	if _, ok := arp[neighKey("en7", netip.MustParseAddr("10.0.0.1"))]; ok {
		t.Fatal("incomplete entry")
	}
	ifs := []gwIface{
		{Name: "en7", Addrs: pfx("10.0.0.5/24")},
		{Name: "bridge100", Addrs: pfx("192.168.64.1/24")},
		{Name: "en0", Addrs: pfx("192.168.1.20/24")},
	}
	nets := gatewayLANNets(darwinGateways(ifs, lanFixture(t, "darwin_netstat"), lanFixture(t, "darwin_arp")))
	if nets[0].Name != "gw 3c:84:6a:12:34:56 · 192.168.1.0/24" || nets[0].Key != nets[0].Name {
		t.Errorf("en0 %+v", nets[0])
	}
	if nets[1].Name != "" || nets[2].Name != "" { // en7: gateway unresolved; bridge100: no gateway
		t.Errorf("%+v", nets[1:])
	}
}

// What scutil printed on a Mac (macOS 27) on Wi-Fi with a VPN up: the VPN's service has no resolved router.
const scutilIPv4 = `<dictionary> {
  AdditionalRoutes : <array> {
    0 : <dictionary> {
      DestinationAddress : 100.64.0.0
      SubnetMask : 255.192.0.0
    }
  }
  Addresses : <array> {
    0 : 100.64.0.9
  }
  InterfaceName : utun4
  Router : 100.64.0.9
  ServerAddress : 127.0.0.1
}

<dictionary> {
  ARPResolvedHardwareAddress : 02:11:22:a:5:8b
  ARPResolvedIPAddress : 192.168.0.1
  AdditionalRoutes : <array> {
    0 : <dictionary> {
      DestinationAddress : 192.168.0.133
      SubnetMask : 255.255.255.255
    }
  }
  Addresses : <array> {
    0 : 192.168.0.133
  }
  ConfirmedInterfaceName : en0
  InterfaceName : en0
  NetworkSignature : IPv4.Router=192.168.0.1;IPv4.RouterHardwareAddress=02:11:22:a:5:8b
  Router : 192.168.0.1
  SubnetMasks : <array> {
    0 : 255.255.255.0
  }
}
`

func TestScutilRouters(t *testing.T) {
	keys := parseScutilKeys("  subKey [0] = State:/Network/Service/AA-1/IPv4\n  subKey [1] = State:/Network/Service/BB-2/IPv4\n\n")
	if len(keys) != 2 || keys[0] != "State:/Network/Service/AA-1/IPv4" || keys[1] != "State:/Network/Service/BB-2/IPv4" {
		t.Fatalf("keys = %q", keys)
	}
	if got := parseScutilKeys("  no key\n"); len(got) != 0 {
		t.Fatalf("keys from nothing = %q", got)
	}
	gw := netip.MustParseAddr("192.168.0.1")
	ifs := []gwIface{
		{Name: "en0", Gateway: gw},
		{Name: "en5", Gateway: gw}, // the same router address on another adapter: not this record
		{Name: "utun4", Gateway: netip.MustParseAddr("100.64.0.9")},
		{Name: "en7"},
	}
	out := darwinRouterMACs(ifs, scutilIPv4)
	if got := out[0].MAC.String(); got != "02:11:22:0a:05:8b" {
		t.Errorf("en0's router = %q", got)
	}
	for _, i := range out[1:] {
		if len(i.MAC) != 0 {
			t.Errorf("%s got a router MAC %v", i.Name, i.MAC)
		}
	}
	// What arp already gave stays.
	had := net.HardwareAddr{1, 2, 3, 4, 5, 6}
	if out := darwinRouterMACs([]gwIface{{Name: "en0", Gateway: gw, MAC: had}}, scutilIPv4); out[0].MAC.String() != had.String() {
		t.Errorf("a known MAC was replaced: %v", out[0].MAC)
	}
	if out := darwinRouterMACs([]gwIface{{Name: "en0", Gateway: gw}}, ""); len(out[0].MAC) != 0 {
		t.Errorf("a MAC from nothing: %v", out[0].MAC)
	}
}
