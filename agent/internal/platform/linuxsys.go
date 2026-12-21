// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// Pure parsers behind the Linux build (*_linux.go), untagged so they are tested on every OS.

import (
	"encoding/hex"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"orbit/internal/model"
)

// parseUserDirs reads ~/.config/user-dirs.dirs (XDG_DOWNLOAD_DIR="$HOME/Downloads", …) into absolute paths.
// Relative or malformed entries are skipped; "$HOME/" alone means the home folder itself and is skipped too (an
// unset Downloads folder points at home: Orbit then uses ~/Downloads).
func parseUserDirs(data, home string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		if len(val) < 2 || val[0] != '"' || val[len(val)-1] != '"' {
			continue
		}
		val = val[1 : len(val)-1]
		switch {
		case strings.HasPrefix(val, "$HOME/"):
			rest := strings.Trim(strings.TrimPrefix(val, "$HOME/"), "/")
			if rest == "" || home == "" {
				continue
			}
			val = strings.TrimRight(home, "/") + "/" + rest
		case strings.HasPrefix(val, "/"):
		default:
			continue
		}
		out[strings.TrimSpace(key)] = val
	}
	return out
}

// parseProcUptime reads /proc/uptime ("12345.67 54321.00").
func parseProcUptime(s string) (time.Duration, bool) {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0, false
	}
	sec, err := strconv.ParseFloat(f[0], 64)
	if err != nil || sec < 0 {
		return 0, false
	}
	return time.Duration(sec * float64(time.Second)), true
}

// ---- power ---------------------------------------------------------------------------------------------------

// sysPower is one /sys/class/power_supply entry's uevent (POWER_SUPPLY_* keys without the prefix).
type sysPower map[string]string

// parseUevent reads a power_supply uevent file ("POWER_SUPPLY_CAPACITY=87" lines).
func parseUevent(s string) sysPower {
	out := sysPower{}
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		out[strings.TrimPrefix(k, "POWER_SUPPLY_")] = v
	}
	return out
}

// batteryFromSys combines the power supplies into one battery (nil without a system battery): the level is the
// energy-weighted average of the batteries (a device's own battery — SCOPE=Device, a mouse — doesn't count), Plugged
// when a mains/USB supply is online (or a battery says Charging/Full/Not charging), Charging when one charges.
func batteryFromSys(supplies []sysPower) *model.Battery {
	var level, weight float64
	found, charging, plugged, acKnown := false, false, false, false
	for _, p := range supplies {
		switch p["TYPE"] {
		case "Mains", "USB", "USB_C", "USB_PD", "USB_PD_DRP", "USB_DCP", "USB_CDP", "USB_ACA":
			acKnown = true
			if p["ONLINE"] == "1" {
				plugged = true
			}
			continue
		case "Battery":
		default:
			continue
		}
		if strings.EqualFold(p["SCOPE"], "Device") || p["PRESENT"] == "0" {
			continue
		}
		pct, ok := supplyPercent(p)
		if !ok {
			continue
		}
		w := 1.0
		if full, err := strconv.ParseFloat(firstOf(p, "ENERGY_FULL", "CHARGE_FULL"), 64); err == nil && full > 0 {
			w = full
		}
		level += pct * w
		weight += w
		found = true
		switch strings.ToLower(p["STATUS"]) {
		case "charging":
			charging, plugged = true, plugged || !acKnown
		case "full", "not charging":
			if !acKnown {
				plugged = true
			}
		}
	}
	if !found || weight == 0 {
		return nil
	}
	return &model.Battery{Level: min(max(int(level/weight+0.5), 0), 100), Charging: charging, Plugged: plugged || charging}
}

func firstOf(p sysPower, keys ...string) string {
	for _, k := range keys {
		if v := p[k]; v != "" {
			return v
		}
	}
	return ""
}

// supplyPercent is CAPACITY, else ENERGY_NOW/ENERGY_FULL (or CHARGE_*).
func supplyPercent(p sysPower) (float64, bool) {
	if c, err := strconv.Atoi(p["CAPACITY"]); err == nil {
		return float64(c), true
	}
	for _, pre := range []string{"ENERGY", "CHARGE"} {
		now, err1 := strconv.ParseFloat(p[pre+"_NOW"], 64)
		full, err2 := strconv.ParseFloat(p[pre+"_FULL"], 64)
		if err1 == nil && err2 == nil && full > 0 {
			return 100 * now / full, true
		}
	}
	return 0, false
}

// UPower device states (org.freedesktop.UPower.Device.State).
const (
	upCharging         = 1
	upDischarging      = 2
	upEmpty            = 3
	upFullyCharged     = 4
	upPendingCharge    = 5
	upPendingDischarge = 6
)

// batteryFromUPower turns UPower's DisplayDevice into a battery: nil when it isn't present or isn't a battery
// (type 2). onBattery is UPower's OnBattery property.
func batteryFromUPower(present bool, typ uint32, pct float64, state uint32, onBattery bool) *model.Battery {
	if !present || typ != 2 {
		return nil
	}
	b := &model.Battery{Level: min(max(int(pct+0.5), 0), 100)}
	b.Charging = state == upCharging
	b.Plugged = !onBattery || b.Charging || state == upFullyCharged || state == upPendingCharge
	return b
}

// ---- network -------------------------------------------------------------------------------------------------

// defaultRouteIface reads /proc/net/route: the interface of the default route with the lowest metric ("" = none).
func defaultRouteIface(route string) string {
	best, bestMetric := "", -1
	for i, line := range strings.Split(route, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 8 {
			continue
		}
		if f[1] != "00000000" || f[7] != "00000000" { // destination and mask 0.0.0.0
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&1 == 0 { // RTF_UP
			continue
		}
		metric, _ := strconv.Atoi(f[6])
		if best == "" || metric < bestMetric {
			best, bestMetric = f[0], metric
		}
	}
	return best
}

// wirelessSignal reads /proc/net/wireless for iface: link quality as a percentage (of 70, the usual scale).
func wirelessSignal(wireless, iface string) int {
	for _, line := range strings.Split(wireless, "\n") {
		name, rest, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || name != iface {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 2 {
			return 0
		}
		q, err := strconv.ParseFloat(strings.TrimSuffix(f[1], "."), 64)
		if err != nil {
			return 0
		}
		return min(max(int(q*100/70+0.5), 0), 100)
	}
	return 0
}

// nmConnType maps a NetworkManager connection type to Network.Type.
func nmConnType(t string) string {
	switch t {
	case "802-11-wireless", "wifi":
		return "wifi"
	case "802-3-ethernet", "ethernet", "bridge", "bond", "vlan", "team":
		return "ethernet"
	case "gsm", "cdma", "bluetooth":
		return "cellular"
	case "vpn", "wireguard", "tun":
		return "vpn"
	}
	return "unknown"
}

// parseNmcliActive reads `nmcli -t -f TYPE,DEVICE,STATE connection show --active` and returns the first activated
// connection that isn't loopback or Tailscale.
func parseNmcliActive(out string) (typ, device string) {
	for _, line := range strings.Split(out, "\n") {
		f := splitNmcli(strings.TrimSpace(line))
		if len(f) < 3 || f[2] != "activated" {
			continue
		}
		if f[0] == "loopback" || strings.HasPrefix(f[1], "tailscale") || f[1] == "lo" {
			continue
		}
		return nmConnType(f[0]), f[1]
	}
	return "", ""
}

// parseNmcliWifi reads `nmcli -t -f ACTIVE,SIGNAL,SECURITY,SSID device wifi` and returns the active network; open: nmcli
// lists no security for it ("--" in some versions; "OWE-TM" is the unencrypted half of an enhanced open network).
func parseNmcliWifi(out string) (ssid string, signal int, open bool) {
	for _, line := range strings.Split(out, "\n") {
		f := splitNmcli(strings.TrimSpace(line))
		if len(f) < 4 || f[0] != "yes" {
			continue
		}
		s, _ := strconv.Atoi(f[1])
		open = f[2] == "" || f[2] == "--" || f[2] == "OWE-TM"
		return strings.Join(f[3:], ":"), min(max(s, 0), 100), open
	}
	return "", 0, false
}

// nmOpenAP: an access point NetworkManager says has no encryption, by its Flags (0x1 privacy), WpaFlags and RsnFlags.
// RsnFlags 0x1000 alone only says that an encrypted twin exists (enhanced open, transition mode).
func nmOpenAP(flags, wpa, rsn int64) bool { return flags&1 == 0 && wpa == 0 && rsn&^0x1000 == 0 }

// splitNmcli splits nmcli's terse output on unescaped ':' (nmcli escapes ':' and '\' with '\').
func splitNmcli(line string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\' && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
		case c == ':':
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	return append(out, cur.String())
}

// ssidText turns an 802.11 SSID (bytes) into text: printable UTF-8 as it is, else "".
func ssidText(b []byte) string {
	s := strings.ToValidUTF8(string(b), "")
	if s != string(b) {
		return ""
	}
	return strings.TrimRight(s, "\x00")
}

// ---- the dashboard's loopback peer (/proc/net/tcp) -------------------------------------------------------------

// procTCPOwner finds the socket whose local end is local and remote end is remote in /proc/net/tcp or tcp6 text and
// returns its owner's uid. found is false when no such socket is listed.
func procTCPOwner(table string, local, remote netip.AddrPort) (uid uint32, found bool) {
	for i, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 8 {
			continue
		}
		l, ok1 := parseProcAddr(f[1])
		r, ok2 := parseProcAddr(f[2])
		if !ok1 || !ok2 || !sameEnd(l, local) || !sameEnd(r, remote) {
			continue
		}
		u, err := strconv.ParseUint(f[7], 10, 32)
		if err != nil {
			continue
		}
		return uint32(u), true
	}
	return 0, false
}

func sameEnd(a, b netip.AddrPort) bool {
	return a.Port() == b.Port() && a.Addr().Unmap() == b.Addr().Unmap()
}

// parseProcAddr reads "0100007F:1F90" (IPv4) or the 32-hex-digit IPv6 form: the address is in the kernel's
// byte order (each 32-bit word little-endian on the usual little-endian machines), the port big-endian hex.
func parseProcAddr(s string) (netip.AddrPort, bool) {
	h, p, ok := strings.Cut(s, ":")
	if !ok {
		return netip.AddrPort{}, false
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return netip.AddrPort{}, false
	}
	raw, err := hex.DecodeString(h)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.AddrPort{}, false
	}
	for w := 0; w+4 <= len(raw); w += 4 { // each 32-bit word is host (little-endian) order
		raw[w], raw[w+1], raw[w+2], raw[w+3] = raw[w+3], raw[w+2], raw[w+1], raw[w]
	}
	addr, _ := netip.AddrFromSlice(raw)
	return netip.AddrPortFrom(addr.Unmap(), uint16(port)), true
}

// ---- Bluetooth (BlueZ) -----------------------------------------------------------------------------------------

// bluezKind maps a BlueZ device Icon (freedesktop icon name) and its Class of Device to an accessory kind.
func bluezKind(icon string, class uint32) string {
	switch icon {
	case "audio-headset", "audio-headphones":
		return "headphones"
	case "audio-card", "audio-speakers":
		return "speaker"
	case "input-mouse", "input-tablet":
		return "mouse"
	case "input-keyboard":
		return "keyboard"
	case "input-gaming":
		return "controller"
	case "phone":
		return "phone"
	}
	// Class of Device: major class bits 8..12.
	switch (class >> 8) & 0x1f {
	case 2:
		return "phone"
	case 4:
		minor := (class >> 2) & 0x3f
		switch minor {
		case 1, 2, 6: // wearable headset, hands-free, headphones
			return "headphones"
		case 5, 7: // loudspeaker, portable audio
			return "speaker"
		}
		return "speaker"
	case 5:
		switch (class >> 6) & 0x3 {
		case 1:
			return "keyboard"
		case 2:
			return "mouse"
		}
		return "controller"
	case 7:
		return "watch"
	}
	return "other"
}

// ---- MPRIS -----------------------------------------------------------------------------------------------------

// mprisState maps an MPRIS PlaybackStatus to a media state.
func mprisState(s string) string {
	switch s {
	case "Playing":
		return model.MediaPlaying
	case "Paused":
		return model.MediaPaused
	}
	return model.MediaStopped
}

// mprisMeta is the part of an MPRIS Metadata map Orbit shows (the D-Bus layer turns variants into these Go values).
type mprisMeta struct {
	Title, Album, ArtURL string
	Artists              []string
	Length               time.Duration
}

// parseMprisMeta reads xesam:title, xesam:artist (as), xesam:album, mpris:length (x or t, µs) and mpris:artUrl from
// a metadata map whose values are already unwrapped from their variants.
func parseMprisMeta(m map[string]any) mprisMeta {
	var out mprisMeta
	out.Title, _ = m["xesam:title"].(string)
	out.Album, _ = m["xesam:album"].(string)
	out.ArtURL, _ = m["mpris:artUrl"].(string)
	switch a := m["xesam:artist"].(type) {
	case []string:
		for _, s := range a {
			if s = strings.TrimSpace(s); s != "" {
				out.Artists = append(out.Artists, s)
			}
		}
	case string: // some players send a plain string
		if s := strings.TrimSpace(a); s != "" {
			out.Artists = []string{s}
		}
	}
	var us int64
	switch v := m["mpris:length"].(type) {
	case int64:
		us = v
	case uint64:
		us = int64(v)
	case int32:
		us = int64(v)
	case uint32:
		us = int64(v)
	case float64:
		us = int64(v)
	}
	if us > 0 {
		out.Length = time.Duration(us) * time.Microsecond
	}
	return out
}

// mprisApp names a player from its bus name ("org.mpris.MediaPlayer2.spotify" → "Spotify",
// "org.mpris.MediaPlayer2.firefox.instance_1_23" → "Firefox") when it has no Identity.
func mprisApp(bus string) string {
	id := strings.TrimPrefix(bus, "org.mpris.MediaPlayer2.")
	id, _, _ = strings.Cut(id, ".instance")
	id, _, _ = strings.Cut(id, ".")
	return pretty(id)
}

// mprisPick chooses the player to show: the first playing one in order, else the first paused, else the first.
// -1 when there is none.
func mprisPick(states []string) int {
	for _, want := range []string{model.MediaPlaying, model.MediaPaused} {
		for i, s := range states {
			if s == want {
				return i
			}
		}
	}
	if len(states) > 0 {
		return 0
	}
	return -1
}

// ---- systemd user unit -----------------------------------------------------------------------------------------

// userUnit is the systemd user service Orbit writes when it isn't installed from the package (which ships
// /usr/lib/systemd/user/orbit.service with the same content).
func userUnit(exe string) string {
	return `[Unit]
Description=Orbithread agent (your devices over Tailscale)
Documentation=https://github.com/pyANSH/Orbit/blob/main/docs/LINUX.md
PartOf=graphical-session.target
After=graphical-session.target

[Service]
ExecStart=` + systemdQuote(exe) + ` --background
Restart=on-failure
RestartSec=5

[Install]
WantedBy=graphical-session.target
`
}

// systemdQuote quotes a path for ExecStart ("" and '\' escaped; '%' doubled: specifiers).
func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%")
	return `"` + r.Replace(s) + `"`
}

// ---- ufw -------------------------------------------------------------------------------------------------------

// ufwEnabled reads /etc/ufw/ufw.conf (world readable, unlike `ufw status`): ENABLED=yes.
func ufwEnabled(conf string) bool {
	for _, line := range strings.Split(conf, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && strings.TrimSpace(k) == "ENABLED" {
			return strings.EqualFold(strings.Trim(strings.TrimSpace(v), `"'`), "yes")
		}
	}
	return false
}

// UFWAllowArgs is the ufw rule that lets only Tailscale devices reach Orbit's port.
func UFWAllowArgs(port int) []string {
	return []string{"allow", "in", "on", "tailscale0", "to", "any", "port", strconv.Itoa(port), "proto", "tcp",
		"comment", "Orbithread (Tailscale only)"}
}
