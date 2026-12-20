// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"cmp"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/model"
)

// Network and Wake-on-LAN data from the Go net package plus three system tools, all cached:
//
//	route -n get default                 which interface carries the default route   (15 s, with the result)
//	networksetup -listallhardwareports   interface → Wi-Fi / Ethernet / … and its MAC  (10 min)
//	ipconfig getsummary <wifi interface> SSID (macOS 14.4+ prints <redacted>: then CoreWLAN, wifi_darwin.go)

const (
	macNetTTL   = 15 * time.Second
	macPortsTTL = 10 * time.Minute
)

var macNet struct {
	sync.Mutex
	at      time.Time
	net     model.Network
	portsAt time.Time
	ports   []hwPort
}

// Network describes the connection the Mac uses to reach its LAN (cached 15 s).
func Network() model.Network {
	macNet.Lock()
	defer macNet.Unlock()
	if !macNet.at.IsZero() && time.Since(macNet.at) < macNetTTL {
		return macNet.net
	}
	n := model.Network{Type: "none", TailscaleIP: tailscaleIP()}
	out, err := tool(3*time.Second, "/sbin/route", "-n", "get", "default")
	if iface := parseRouteInterface(out); iface != "" {
		n.Type = ifaceType(iface)
		if ifc, err := net.InterfaceByName(iface); err == nil {
			if ip, ok := lanIPv4(*ifc); ok {
				n.LanIP = ip.IP.String()
			}
		}
		if n.Type == "wifi" {
			known := false // whether macOS said how the network is secured
			if out, err := tool(3*time.Second, "/usr/sbin/ipconfig", "getsummary", iface); err == nil {
				n.SSID = parseSSID(out)
				n.Open, known = parseWifiSecurity(out)
			}
			if n.SSID == "" || !known {
				ssid, open := wifiSSID(iface)
				n.SSID = cmp.Or(n.SSID, ssid)
				if !known {
					n.Open = open
				}
			}
		}
	} else if err != nil && !strings.Contains(err.Error(), "not in table") {
		log.Printf("network: %v", err)
	}
	macNet.net, macNet.at = n, time.Now()
	return n
}

// ifaceType maps the default route's interface: a hardware port's type, "vpn" for tunnels (utun, ipsec, ppp —
// also a Tailscale exit node), else "unknown". Caller holds macNet.
func ifaceType(iface string) string {
	for _, p := range hardwarePorts() {
		if p.Device == iface {
			if t := portType(p.Port); t != "" {
				return t
			}
			return "unknown"
		}
	}
	for _, pre := range []string{"utun", "ipsec", "ppp", "tun", "tap", "wg"} {
		if strings.HasPrefix(iface, pre) {
			return "vpn"
		}
	}
	return "unknown"
}

// hardwarePorts is networksetup's port list (cached 10 min; ports only change when adapters are plugged in).
// Caller holds macNet.
func hardwarePorts() []hwPort {
	if macNet.portsAt.IsZero() || time.Since(macNet.portsAt) > macPortsTTL {
		out, err := tool(5*time.Second, "/usr/sbin/networksetup", "-listallhardwareports")
		if err != nil {
			log.Printf("network ports: %v", err)
		}
		macNet.ports, macNet.portsAt = parseHardwarePorts(out), time.Now()
	}
	return macNet.ports
}

// tailscaleIP is this Mac's tailnet address (an interface address in 100.64.0.0/10, else fd7a:115c:a1e0::/48).
func tailscaleIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	v6 := ""
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || !isTailnetIP(ipn.IP) {
			continue
		}
		if ipn.IP.To4() != nil {
			return ipn.IP.String()
		}
		if v6 == "" {
			v6 = ipn.IP.String()
		}
	}
	return v6
}

// lanIPv4 is the first usable (not link-local, not tailnet) IPv4 address of the interface.
func lanIPv4(ifc net.Interface) (net.IPNet, bool) {
	addrs, err := ifc.Addrs()
	if err != nil {
		return net.IPNet{}, false
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip := ipn.IP.To4(); ip != nil && !ip.IsLinkLocalUnicast() && !ip.IsLoopback() && !isTailnetIP(ip) {
				return net.IPNet{IP: ip, Mask: ipn.Mask}, true
			}
		}
	}
	return net.IPNet{}, false
}

// WakeInfos lists the Mac's Ethernet and Wi-Fi ports (Ethernet first, connected first), also disconnected ones:
// an unplugged-at-the-moment Ethernet port is usually exactly the one wired for Wake-on-LAN. The MAC is the
// port's hardware address (networksetup), not a private Wi-Fi address.
func WakeInfos() []model.WakeInfo {
	macNet.Lock()
	ports := append([]hwPort(nil), hardwarePorts()...)
	macNet.Unlock()
	type wake struct {
		model.WakeInfo
		ethernet, up bool
		index        int
	}
	var list []wake
	for _, p := range ports {
		t := portType(p.Port)
		if (t != "ethernet" && t != "wifi") || !strings.HasPrefix(p.Device, "en") {
			continue
		}
		w := wake{WakeInfo: model.WakeInfo{MAC: strings.ToUpper(p.MAC), Iface: p.Port}, ethernet: t == "ethernet", index: 1 << 30}
		if ifc, err := net.InterfaceByName(p.Device); err == nil {
			if w.MAC == "" && len(ifc.HardwareAddr) == 6 {
				w.MAC = strings.ToUpper(ifc.HardwareAddr.String())
			}
			w.index = ifc.Index
			if ip, ok := lanIPv4(*ifc); ok {
				w.up, w.Broadcast = ifc.Flags&net.FlagUp != 0, macBroadcast(ip)
			}
		}
		if w.MAC != "" {
			list = append(list, w)
		}
	}
	slices.SortStableFunc(list, func(a, b wake) int {
		if a.ethernet != b.ethernet {
			return boolFirst(a.ethernet)
		}
		if a.up != b.up {
			return boolFirst(a.up)
		}
		return cmp.Compare(a.index, b.index)
	})
	out := make([]model.WakeInfo, 0, len(list))
	for _, w := range list {
		out = append(out, w.WakeInfo)
	}
	return out
}
