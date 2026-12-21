// SPDX-License-Identifier: GPL-3.0-or-later

package wol

import (
	"bytes"
	"net"
	"testing"
)

func TestParseMAC(t *testing.T) {
	for _, in := range []string{"aa:bb:cc:dd:ee:ff", "AA-BB-CC-DD-EE-FF", "aabb.ccdd.eeff", "AABBCCDDEEFF", " aa:bb:cc:dd:ee:ff "} {
		if got, err := ParseMAC(in); err != nil || got != "AA:BB:CC:DD:EE:FF" {
			t.Errorf("ParseMAC(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "AA:BB:CC:DD:EE", "AA:BB:CC:DD:EE:GG", "AA:BB:CC:DD:EE:FF:00"} {
		if _, err := ParseMAC(bad); err == nil {
			t.Errorf("ParseMAC(%q) accepted", bad)
		}
	}
}

func TestMagicPacket(t *testing.T) {
	p, err := MagicPacket("01-23-45-67-89-ab")
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 102 || !bytes.Equal(p[:6], bytes.Repeat([]byte{0xFF}, 6)) {
		t.Fatalf("bad header/len: %d % x", len(p), p[:6])
	}
	mac := []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xAB}
	if !bytes.Equal(p[6:], bytes.Repeat(mac, 16)) {
		t.Fatal("body is not 16× MAC")
	}
}

func TestDirectedBroadcast(t *testing.T) {
	cases := map[string]string{
		"192.168.1.20/24":  "192.168.1.255",
		"10.0.5.9/16":      "10.0.255.255",
		"100.64.100.16/10": "", // Tailscale
		"192.168.1.20/32":  "",
		"169.254.3.3/16":   "",
	}
	for cidr, want := range cases {
		ip, n, _ := net.ParseCIDR(cidr)
		n.IP = ip
		got := DirectedBroadcast(n)
		if (want == "" && got != nil) || (want != "" && got.String() != want) {
			t.Errorf("%s → %v, want %q", cidr, got, want)
		}
	}
	ts := Targets("192.168.7.255")
	if len(ts) < 2 || ts[0].String() != "192.168.7.255" || ts[1].String() != "255.255.255.255" {
		t.Fatalf("Targets = %v", ts)
	}
}
