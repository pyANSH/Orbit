// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"net"
	"net/netip"
	"testing"
)

// What each OS says of a Wi-Fi's encryption (PROTOCOL 60.3).
func TestWifiSecurity(t *testing.T) {
	for _, c := range []struct {
		out, ssid string
		signal    int
		open      bool
	}{
		{"no:90:WPA2:Other\nyes:62:WPA2 WPA3:Home\\: 5G\n", "Home: 5G", 62, false},
		{"yes:40::Cafe\n", "Cafe", 40, true},
		{"yes:40:--:Cafe\n", "Cafe", 40, true},
		{"yes:40:OWE:Cafe\n", "Cafe", 40, false},
		{"yes:40:OWE-TM:Cafe\n", "Cafe", 40, true},
		{"yes:40:WEP:Old\n", "Old", 40, false},
		{"no:40::Cafe\n", "", 0, false}, // not connected: nothing known
		{"", "", 0, false},
	} {
		if ssid, sig, open := parseNmcliWifi(c.out); ssid != c.ssid || sig != c.signal || open != c.open {
			t.Errorf("nmcli %q = %q %d %v", c.out, ssid, sig, open)
		}
	}
	for _, c := range []struct {
		flags, wpa, rsn int64
		open            bool
	}{
		{0, 0, 0, true}, {2, 0, 0, true}, // 2: it offers WPS
		{1, 0, 0x188, false}, {1, 0, 0, false}, {0, 0, 0x1000, true}, {0, 0, 0x800, false},
	} {
		if got := nmOpenAP(c.flags, c.wpa, c.rsn); got != c.open {
			t.Errorf("AP %x %x %x open = %v", c.flags, c.wpa, c.rsn, got)
		}
	}
	for _, c := range []struct {
		out         string
		open, known bool
	}{
		{"<dictionary> {\n  SSID : Home\n  Security : WPA2_PSK\n}", false, true},
		{"  Security : NONE\n", true, true},
		{"  SSID : <redacted>\n  Security : Open\n", true, true},
		{"  SSID : Security\n", false, false},
		{"", false, false},
	} {
		if open, known := parseWifiSecurity(c.out); open != c.open || known != c.known {
			t.Errorf("getsummary %q = %v %v", c.out, open, known)
		}
	}
}

// Only a Wi-Fi can be open: a cable is never held back.
func TestGatewayNetsOpen(t *testing.T) {
	mac := net.HardwareAddr{2, 3, 4, 5, 6, 7}
	addr := []netip.Prefix{netip.MustParsePrefix("192.168.1.5/24")}
	gw := netip.MustParseAddr("192.168.1.1")
	for _, c := range []struct {
		wifi, open, want bool
	}{{true, true, true}, {true, false, false}, {false, true, false}} {
		l := gatewayLANNets([]gwIface{{Name: "x", Wifi: c.wifi, Open: c.open, Addrs: addr, Gateway: gw, MAC: mac}})
		if len(l) != 1 || l[0].Open != c.want {
			t.Errorf("%+v: %+v", c, l)
		}
	}
}
