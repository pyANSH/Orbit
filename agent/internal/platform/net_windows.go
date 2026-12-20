// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"net"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/model"
)

// nic is one adapter from GetAdaptersAddresses, reduced to what Orbit needs.
type nic struct {
	index    uint32
	name     string       // FriendlyName ("Ethernet", "Wi-Fi")
	desc     string       // Description ("Intel(R) Wi-Fi 6 AX201 160MHz")
	guid     string       // AdapterName, "{…}" — matches the WLAN interface GUID
	network  windows.GUID // NetworkGuid: the network (profile) Windows identified on this adapter; zero = none
	ifType   uint32
	up       bool
	gateway  bool
	metric   uint32
	mac      net.HardwareAddr
	ipv4     []net.IPNet
	hwKnown  bool // GetIfEntry2Ex answered
	hardware bool // NDIS "HardwareInterface" (what Get-NetAdapter shows as HardwareInterface)
}

const (
	ifTypeEthernet = 6
	ifTypeLoopback = 24
	ifTypeWiFi     = 71
	ifTypeWWANPP   = 243
	ifTypeWWANPP2  = 244
)

// Substrings (lowercase) of FriendlyName/Description that mark tunnels, VMs and other non-LAN adapters.
var virtualMarkers = []string{
	"tailscale", "wintun", "wireguard", "vethernet", "hyper-v", "vmware", "virtualbox", "loopback",
	"bluetooth", "virtual", "wi-fi direct", "wan miniport", "tap-windows", "zerotier", "teredo",
	"6to4", "isatap", "ip-https", "kernel debug", "npcap", "docker", "vpn",
}

func (n nic) virtual() bool {
	s := strings.ToLower(n.name + "\n" + n.desc)
	for _, m := range virtualMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func (n nic) tailscale() bool {
	return strings.Contains(strings.ToLower(n.name+"\n"+n.desc), "tailscale")
}

// physical: a real Ethernet or Wi-Fi NIC with a MAC (candidate for Wake-on-LAN).
func (n nic) physical() bool {
	if n.ifType != ifTypeEthernet && n.ifType != ifTypeWiFi {
		return false
	}
	if len(n.mac) != 6 || isZeroMAC(n.mac) || n.virtual() {
		return false
	}
	return !n.hwKnown || n.hardware
}

func isZeroMAC(m net.HardwareAddr) bool {
	for _, b := range m {
		if b != 0 {
			return false
		}
	}
	return true
}

// lanIPv4 is the first usable (non link-local) IPv4 of the adapter.
func (n nic) lanIPv4() (net.IPNet, bool) {
	for _, a := range n.ipv4 {
		if !a.IP.IsLinkLocalUnicast() && !a.IP.IsLoopback() {
			return a, true
		}
	}
	return net.IPNet{}, false
}

func netType(ifType uint32) string {
	switch ifType {
	case ifTypeWiFi:
		return "wifi"
	case ifTypeEthernet:
		return "ethernet"
	case ifTypeWWANPP, ifTypeWWANPP2:
		return "cellular"
	}
	return "unknown"
}

var tailnet = net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

var netCache struct {
	sync.Mutex
	at   time.Time
	nics []nic
	net  model.Network
}

const netTTL = 15 * time.Second

// Network describes the connection the machine uses to reach its LAN (cached 15 s).
func Network() model.Network {
	netCache.Lock()
	defer netCache.Unlock()
	refreshNICs()
	if netCache.net.Type == "" {
		n, via := pickNetwork(netCache.nics)
		if n.Type == "wifi" {
			n.SSID, n.Signal = wlanInfo(via.guid)
		}
		netCache.net = n
	}
	return netCache.net
}

// WakeInfos lists the physical NICs (ethernet first, connected first) — also disconnected ones,
// since an unplugged-at-the-moment ethernet port is usually exactly the one wired for Wake-on-LAN.
func WakeInfos() []model.WakeInfo {
	netCache.Lock()
	refreshNICs()
	nics := append([]nic(nil), netCache.nics...)
	netCache.Unlock()
	return wakeInfos(nics)
}

// refreshNICs re-reads the adapters when the cache is stale. Caller holds netCache.
func refreshNICs() {
	if !netCache.at.IsZero() && time.Since(netCache.at) < netTTL {
		return
	}
	netCache.nics, netCache.net, netCache.at = adapters(), model.Network{}, time.Now()
}

// pickNetwork chooses the adapter that carries the LAN connection (nil when offline).
func pickNetwork(nics []nic) (model.Network, *nic) {
	n := model.Network{Type: "none"}
	for _, c := range nics {
		for _, a := range c.ipv4 {
			if tailnet.Contains(a.IP) && (n.TailscaleIP == "" || c.tailscale()) {
				n.TailscaleIP = a.IP.String()
			}
		}
	}
	// Up adapters with a default gateway; real NICs first, then by interface metric (Windows' own preference).
	// Virtual ones only count as a fallback, e.g. a Hyper-V external switch that took over the NIC's IP.
	rank := func(c nic) int {
		r := 0
		if c.virtual() {
			r += 2
		}
		if c.hwKnown && !c.hardware {
			r++
		}
		return r
	}
	var best *nic
	for i := range nics {
		c := &nics[i]
		if !c.up || !c.gateway || c.tailscale() || c.ifType == ifTypeLoopback {
			continue
		}
		if best == nil || rank(*c) < rank(*best) || (rank(*c) == rank(*best) && c.metric < best.metric) {
			best = c
		}
	}
	if best == nil {
		return n, nil
	}
	n.Type = netType(best.ifType)
	if n.Type == "unknown" && best.virtual() {
		n.Type = "vpn"
	}
	if ip, ok := best.lanIPv4(); ok {
		n.LanIP = ip.IP.String()
	}
	return n, best
}

func wakeInfos(nics []nic) []model.WakeInfo {
	var phys []nic
	for _, c := range nics {
		if c.physical() {
			phys = append(phys, c)
		}
	}
	sort.SliceStable(phys, func(i, j int) bool {
		a, b := phys[i], phys[j]
		if (a.ifType == ifTypeEthernet) != (b.ifType == ifTypeEthernet) {
			return a.ifType == ifTypeEthernet
		}
		if a.up != b.up {
			return a.up
		}
		return a.index < b.index
	})
	var out []model.WakeInfo
	for _, c := range phys {
		w := model.WakeInfo{MAC: strings.ToUpper(c.mac.String()), Iface: c.name}
		if ip, ok := c.lanIPv4(); ok {
			w.Broadcast = broadcast(ip)
		}
		out = append(out, w)
	}
	return out
}

// broadcast is the directed broadcast address of an IPv4 network ("" for /31 and /32).
func broadcast(n net.IPNet) string {
	ip := n.IP.To4()
	if ip == nil {
		return ""
	}
	ones, bits := n.Mask.Size()
	if bits != 32 || ones > 30 {
		return ""
	}
	b := make(net.IP, 4)
	for i := range b {
		b[i] = ip[i] | ^n.Mask[i]
	}
	return b.String()
}

func adapters() []nic {
	const flags = windows.GAA_FLAG_INCLUDE_GATEWAYS | windows.GAA_FLAG_SKIP_ANYCAST |
		windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	size := uint32(16 << 10)
	var buf []byte
	for range 4 {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		buf = nil
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil
		}
	}
	if buf == nil {
		return nil
	}
	defer runtime.KeepAlive(buf)
	var out []nic
	for aa := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); aa != nil; aa = aa.Next {
		n := nic{
			index:   aa.IfIndex,
			name:    windows.UTF16PtrToString(aa.FriendlyName),
			desc:    windows.UTF16PtrToString(aa.Description),
			guid:    windows.BytePtrToString(aa.AdapterName),
			ifType:  aa.IfType,
			up:      aa.OperStatus == windows.IfOperStatusUp,
			metric:  aa.Ipv4Metric,
			network: aa.NetworkGuid,
		}
		if aa.PhysicalAddressLength == 6 {
			n.mac = append(net.HardwareAddr(nil), aa.PhysicalAddress[:6]...)
		}
		for g := aa.FirstGatewayAddress; g != nil; g = g.Next {
			if ip := g.Address.IP(); ip != nil && !ip.IsUnspecified() {
				n.gateway = true
			}
		}
		for u := aa.FirstUnicastAddress; u != nil; u = u.Next {
			if ip := u.Address.IP().To4(); ip != nil {
				n.ipv4 = append(n.ipv4, net.IPNet{IP: ip, Mask: net.CIDRMask(int(u.OnLinkPrefixLength), 32)})
			}
		}
		row := windows.MibIfRow2{InterfaceLuid: aa.Luid}
		if windows.GetIfEntry2Ex(windows.MibIfTableNormalWithoutStatistics, &row) == nil {
			n.hwKnown, n.hardware = true, row.InterfaceAndOperStatusFlags&1 != 0
		}
		out = append(out, n)
	}
	return out
}

// ---- Wi-Fi (wlanapi.dll: locale independent, unlike parsing netsh) -------------------------------------

var (
	wlanapi                = windows.NewLazySystemDLL("wlanapi.dll")
	procWlanOpenHandle     = wlanapi.NewProc("WlanOpenHandle")
	procWlanCloseHandle    = wlanapi.NewProc("WlanCloseHandle")
	procWlanEnumInterfaces = wlanapi.NewProc("WlanEnumInterfaces")
	procWlanQueryInterface = wlanapi.NewProc("WlanQueryInterface")
	procWlanFreeMemory     = wlanapi.NewProc("WlanFreeMemory")
)

const (
	wlanStateConnected        = 1
	wlanOpcodeCurrentConn     = 7          // wlan_intf_opcode_current_connection
	wlanOpcodeRSSI            = 0x10000102 // wlan_intf_opcode_rssi (dBm)
	wlanInterfaceInfoListHead = 8          // dwNumberOfItems + dwIndex
)

type wlanInterfaceInfo struct {
	GUID  windows.GUID
	Desc  [256]uint16
	State uint32
}

type wlanConnectionAttributes struct {
	State, Mode uint32
	Profile     [256]uint16
	// WLAN_ASSOCIATION_ATTRIBUTES
	SSIDLen        uint32
	SSID           [32]byte
	BSSType        uint32
	BSSID          [6]byte
	PhyType        uint32
	PhyIndex       uint32
	SignalQuality  uint32 // 0..100
	RxRate, TxRate uint32
	SecurityAttrs  [4]uint32
}

type wlanIface struct {
	guid  windows.GUID
	desc  string
	state uint32
}

// wlanInterfaces lists the WLAN interfaces; returns the open client handle (caller closes) or 0.
func wlanInterfaces() (windows.Handle, []wlanIface) {
	if procWlanOpenHandle.Find() != nil {
		return 0, nil
	}
	var ver uint32
	var h windows.Handle
	if r, _, _ := procWlanOpenHandle.Call(2, 0, uintptr(unsafe.Pointer(&ver)), uintptr(unsafe.Pointer(&h))); r != 0 {
		return 0, nil // e.g. WLAN AutoConfig service not running
	}
	var list unsafe.Pointer
	if r, _, _ := procWlanEnumInterfaces.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&list))); r != 0 || list == nil {
		return h, nil
	}
	defer procWlanFreeMemory.Call(uintptr(list))
	count := *(*uint32)(list)
	items := unsafe.Slice((*wlanInterfaceInfo)(unsafe.Add(list, wlanInterfaceInfoListHead)), count)
	out := make([]wlanIface, 0, count)
	for _, it := range items {
		out = append(out, wlanIface{it.GUID, windows.UTF16ToString(it.Desc[:]), it.State})
	}
	return h, out
}

// wlanInfo returns SSID and signal (0..100) of the connected WLAN interface with this adapter GUID
// (or the first connected one). Best effort: Windows 11 24H2+ withholds the SSID from apps without
// location permission — then only the signal is reported (from RSSI if needed).
func wlanInfo(adapterGUID string) (ssid string, signal int) {
	h, ifs := wlanInterfaces()
	if h == 0 {
		return "", 0
	}
	defer procWlanCloseHandle.Call(uintptr(h), 0)
	var pick *wlanIface
	for i := range ifs {
		if ifs[i].state != wlanStateConnected {
			continue
		}
		if strings.EqualFold(ifs[i].guid.String(), adapterGUID) {
			pick = &ifs[i]
			break
		}
		if pick == nil {
			pick = &ifs[i]
		}
	}
	if pick == nil {
		return "", 0
	}
	w := wlanQuery(h, &pick.guid)
	return w.ssid, w.signal
}

// wlanSSIDs maps the adapter GUID ("{…}", upper case) of every connected WLAN interface to its network.
func wlanSSIDs() map[string]wlanNet {
	h, ifs := wlanInterfaces()
	if h == 0 {
		return nil
	}
	defer procWlanCloseHandle.Call(uintptr(h), 0)
	out := map[string]wlanNet{}
	for i := range ifs {
		if ifs[i].state == wlanStateConnected {
			out[strings.ToUpper(ifs[i].guid.String())] = wlanQuery(h, &ifs[i].guid)
		}
	}
	return out
}

// wlanNet is the network a WLAN interface is on. open: Windows says it has no security (bSecurityEnabled false;
// "enhanced open" has it on); false too while Windows doesn't answer.
type wlanNet struct {
	ssid   string
	signal int
	open   bool
}

// wlanQuery reads SSID, signal and security of one WLAN interface.
func wlanQuery(h windows.Handle, guid *windows.GUID) (n wlanNet) {
	var size, valueType uint32
	var data unsafe.Pointer
	r, _, _ := procWlanQueryInterface.Call(uintptr(h), uintptr(unsafe.Pointer(guid)), wlanOpcodeCurrentConn, 0,
		uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&valueType)))
	if r == 0 && data != nil {
		if size >= uint32(unsafe.Sizeof(wlanConnectionAttributes{})) {
			a := (*wlanConnectionAttributes)(data)
			if a.State == wlanStateConnected {
				n.open = a.SecurityAttrs[0] == 0 // bSecurityEnabled
				n.ssid = ssidString(a.SSID[:min(a.SSIDLen, 32)])
				n.signal = int(min(a.SignalQuality, 100))
			}
		}
		procWlanFreeMemory.Call(uintptr(data))
	}
	if n.signal == 0 {
		data = nil
		r, _, _ = procWlanQueryInterface.Call(uintptr(h), uintptr(unsafe.Pointer(guid)), wlanOpcodeRSSI, 0,
			uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&valueType)))
		if r == 0 && data != nil {
			if size >= 4 {
				n.signal = rssiQuality(*(*int32)(data))
			}
			procWlanFreeMemory.Call(uintptr(data))
		}
	}
	return n
}

func ssidString(b []byte) string {
	if !utf8.Valid(b) {
		return strings.ToValidUTF8(string(b), "?")
	}
	return string(b)
}

// rssiQuality maps dBm to 0..100 the way Windows does for signal quality (-100 dBm → 0, -50 dBm → 100).
func rssiQuality(dbm int32) int {
	if dbm >= 0 {
		return 0 // not a real reading
	}
	return int(min(max(2*(dbm+100), 0), 100))
}
