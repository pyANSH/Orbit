// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Battery, network and Wake-on-LAN information on Linux: UPower and NetworkManager over the system bus first, then
// the kernel's own files (/sys/class/power_supply, /proc/net/route, /proc/net/wireless, /sys/class/net) and nmcli.

import (
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"orbit/internal/model"
)

// ---- battery ---------------------------------------------------------------------------------------------------

var batt struct {
	sync.Mutex
	b  *model.Battery
	at time.Time
}

// Battery is the system battery (cached 30 s); nil on machines without one.
func Battery() *model.Battery {
	batt.Lock()
	defer batt.Unlock()
	if batt.at.IsZero() || time.Since(batt.at) > 30*time.Second {
		b, ok := upowerBattery()
		if !ok {
			b = sysBattery()
		}
		batt.b, batt.at = b, time.Now()
	}
	if batt.b == nil {
		return nil
	}
	b := *batt.b
	return &b
}

// upowerBattery reads UPower's DisplayDevice (the combined system battery). ok is false when UPower can't be asked.
func upowerBattery() (*model.Battery, bool) {
	conn, err := systemBus()
	if err != nil {
		return nil, false
	}
	const dest = "org.freedesktop.UPower"
	p, err := dbusProps(conn, dest, "/org/freedesktop/UPower/devices/DisplayDevice", "org.freedesktop.UPower.Device")
	if err != nil {
		return nil, false
	}
	onBattery := false
	if v, err := dbusProp(conn, dest, "/org/freedesktop/UPower", dest, "OnBattery"); err == nil {
		onBattery = vBool(v)
	}
	return batteryFromUPower(vBool(p["IsPresent"]), uint32(vInt64(p["Type"])), vFloat(p["Percentage"]),
		uint32(vInt64(p["State"])), onBattery), true
}

// sysBattery reads /sys/class/power_supply/*/uevent.
func sysBattery() *model.Battery {
	dirs, _ := filepath.Glob("/sys/class/power_supply/*/uevent")
	var supplies []sysPower
	for _, f := range dirs {
		if data, err := os.ReadFile(f); err == nil {
			supplies = append(supplies, parseUevent(string(data)))
		}
	}
	return batteryFromSys(supplies)
}

// HibernateAvailable: logind says hibernation can work (swap big enough, not locked down) — CanHibernate "yes".
func HibernateAvailable() bool {
	return logindCan("CanHibernate")
}

// ---- network ---------------------------------------------------------------------------------------------------

var netCache struct {
	sync.Mutex
	n  model.Network
	at time.Time
}

// Network is the connection this machine uses (cached 15 s): NetworkManager's primary connection, else the default
// route's interface; plus the Tailscale address.
func Network() model.Network {
	netCache.Lock()
	defer netCache.Unlock()
	if !netCache.at.IsZero() && time.Since(netCache.at) < 15*time.Second {
		return netCache.n
	}
	n, ok := nmNetwork()
	if !ok {
		n = kernelNetwork()
	}
	n.TailscaleIP = tailscaleIP()
	netCache.n, netCache.at = n, time.Now()
	return n
}

// nmNetwork asks NetworkManager for the primary connection, its type, and for Wi-Fi the access point's SSID and
// strength. ok is false when NetworkManager isn't running.
func nmNetwork() (model.Network, bool) {
	conn, err := systemBus()
	if err != nil {
		return model.Network{}, false
	}
	const nm = "org.freedesktop.NetworkManager"
	v, err := dbusProp(conn, nm, "/org/freedesktop/NetworkManager", nm, "PrimaryConnection")
	if err != nil {
		return model.Network{}, false
	}
	primary, _ := v.Value().(dbus.ObjectPath)
	if primary == "" || primary == "/" {
		return model.Network{Type: "none"}, true
	}
	ac, err := dbusProps(conn, nm, primary, nm+".Connection.Active")
	if err != nil {
		return model.Network{}, false
	}
	n := model.Network{Type: nmConnType(vString(ac["Type"]))}
	devs, _ := ac["Devices"].Value().([]dbus.ObjectPath)
	for _, d := range devs {
		if iface, err := dbusProp(conn, nm, d, nm+".Device", "IpInterface"); err == nil {
			if ifc, err := net.InterfaceByName(vString(iface)); err == nil {
				if ipn, ok := lanIPv4(*ifc); ok {
					n.LanIP = ipn.IP.String()
				}
			}
		}
		if n.Type != "wifi" {
			continue
		}
		apv, err := dbusProp(conn, nm, d, nm+".Device.Wireless", "ActiveAccessPoint")
		if err != nil {
			continue
		}
		ap, _ := apv.Value().(dbus.ObjectPath)
		if ap == "" || ap == "/" {
			continue
		}
		props, err := dbusProps(conn, nm, ap, nm+".AccessPoint")
		if err != nil {
			continue
		}
		ssid, _ := props["Ssid"].Value().([]byte)
		n.SSID = ssidText(ssid)
		n.Signal = int(vInt64(props["Strength"]))
		_, f := props["Flags"]
		_, w := props["WpaFlags"]
		_, r := props["RsnFlags"]
		n.Open = f && w && r && nmOpenAP(vInt64(props["Flags"]), vInt64(props["WpaFlags"]), vInt64(props["RsnFlags"]))
	}
	return n, true
}

// kernelNetwork: the default route's interface (/proc/net/route), Wi-Fi when it has /sys/class/net/<if>/wireless
// (SSID from nmcli or iwgetid, signal from /proc/net/wireless).
func kernelNetwork() model.Network {
	route, _ := os.ReadFile("/proc/net/route")
	iface := defaultRouteIface(string(route))
	if iface == "" {
		return model.Network{Type: "none"}
	}
	n := model.Network{Type: "ethernet"}
	if isDir(filepath.Join("/sys/class/net", iface, "wireless")) {
		n.Type = "wifi"
		if w, err := os.ReadFile("/proc/net/wireless"); err == nil {
			n.Signal = wirelessSignal(string(w), iface)
		}
		if have("nmcli") {
			if out, err := tool(3*time.Second, "nmcli", "-t", "-f", "ACTIVE,SIGNAL,SECURITY,SSID", "device", "wifi"); err == nil {
				if ssid, sig, open := parseNmcliWifi(out); ssid != "" {
					n.SSID, n.Signal, n.Open = ssid, sig, open
				}
			}
		}
		if n.SSID == "" && have("iwgetid") {
			if out, err := tool(2*time.Second, "iwgetid", "-r", iface); err == nil {
				n.SSID = strings.TrimSpace(out)
			}
		}
	} else if strings.HasPrefix(iface, "tun") || strings.HasPrefix(iface, "wg") {
		n.Type = "vpn"
	} else if strings.HasPrefix(iface, "ww") {
		n.Type = "cellular"
	}
	if ifc, err := net.InterfaceByName(iface); err == nil {
		if ipn, ok := lanIPv4(*ifc); ok {
			n.LanIP = ipn.IP.String()
		}
	}
	return n
}

// tailscaleIP is this machine's Tailscale IPv4 (100.64.0.0/10 on tailscale0, else on any interface).
func tailscaleIP() string {
	ifs, _ := net.Interfaces()
	sort.SliceStable(ifs, func(i, j int) bool { return strings.HasPrefix(ifs[i].Name, "tailscale") })
	for _, ifc := range ifs {
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && isTailnetIP(ipn.IP) {
				return ipn.IP.String()
			}
		}
	}
	return ""
}

// lanIPv4 is the interface's first private IPv4 network.
func lanIPv4(ifc net.Interface) (net.IPNet, bool) {
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.To4() == nil || isTailnetIP(ipn.IP) || ipn.IP.IsLoopback() || ipn.IP.IsLinkLocalUnicast() {
			continue
		}
		return net.IPNet{IP: ipn.IP.To4(), Mask: ipn.Mask}, true
	}
	return net.IPNet{}, false
}

// ---- Wake-on-LAN -----------------------------------------------------------------------------------------------

// WakeInfos lists the physical network adapters (wired first, then up before down) with MAC and directed broadcast.
func WakeInfos() []model.WakeInfo {
	type wake struct {
		model.WakeInfo
		wired, up bool
	}
	var list []wake
	ifs, err := net.Interfaces()
	if err != nil {
		log.Printf("wake info: %v", err)
		return nil
	}
	for _, ifc := range ifs {
		base := filepath.Join("/sys/class/net", ifc.Name)
		if ifc.Flags&net.FlagLoopback != 0 || len(ifc.HardwareAddr) != 6 {
			continue
		}
		if _, err := os.Stat(filepath.Join(base, "device")); err != nil {
			continue // virtual (bridge, veth, docker, tun, tailscale)
		}
		if t, _ := os.ReadFile(filepath.Join(base, "type")); strings.TrimSpace(string(t)) != "1" {
			continue // not Ethernet-like (ARPHRD_ETHER)
		}
		w := wake{WakeInfo: model.WakeInfo{MAC: strings.ToUpper(ifc.HardwareAddr.String()), Iface: ifc.Name},
			wired: !isDir(filepath.Join(base, "wireless")), up: ifc.Flags&net.FlagUp != 0}
		if ipn, ok := lanIPv4(ifc); ok {
			w.Broadcast = macBroadcast(ipn)
		}
		list = append(list, w)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].wired != list[j].wired {
			return list[i].wired
		}
		return list[i].up && !list[j].up
	})
	out := make([]model.WakeInfo, len(list))
	for i, w := range list {
		out[i] = w.WakeInfo
	}
	return out
}
