// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

import (
	"net"
	"net/netip"
)

// GatewayNetworks: networks are named after their default gateway (langw.go), so a trusted entry without a
// gateway identity is one an older version stored (an interface name) and matches no network.
const GatewayNetworks = true

// LANNets lists the up, non-loopback adapters with private IPv4 addresses, each named after its network's default
// gateway MAC and subnet (langw.go), never after the adapter: en0 / wlan0 is the same on every Wi-Fi. Adapters
// without a default gateway, or whose gateway's MAC isn't known yet, are listed unnamed (never trusted).
func LANNets() []LANNet {
	ifs := gatewayIfaces(lanIfaces())
	if n := Network(); n.SSID != "" || n.Open { // the Wi-Fi name as a label only (trust is matched on the gateway)
		if ip, err := netip.ParseAddr(n.LanIP); err == nil {
			for i := range ifs {
				for _, p := range ifs[i].Addrs {
					if p.Addr() == ip {
						ifs[i].Label, ifs[i].Wifi, ifs[i].Open = n.SSID, true, n.Open
					}
				}
			}
		}
	}
	return gatewayLANNets(ifs)
}

// lanIfaces: up, non-loopback interfaces with private IPv4 addresses.
func lanIfaces() []gwIface {
	var out []gwIface
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		n := gwIface{Name: i.Name}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(ipn.IP.To4()); ok && ip.IsPrivate() {
					ones, _ := ipn.Mask.Size()
					n.Addrs = append(n.Addrs, netip.PrefixFrom(ip, ones))
				}
			}
		}
		if len(n.Addrs) > 0 {
			out = append(out, n)
		}
	}
	return out
}

// EnsureLANFirewall is a no-op outside Windows.
func EnsureLANFirewall(port int) error { return nil }
