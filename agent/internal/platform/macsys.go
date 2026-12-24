// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// Pure parts of the macOS system layer (*_darwin.go): reading the output of pmset, route, networksetup, ipconfig and
// osascript, and a few small rules. No macOS calls here, so the tests run on any OS.

import (
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"orbit/internal/model"
)

// parsePmsetBatt reads `pmset -g batt`:
//
//	Now drawing from 'Battery Power'
//	 -InternalBattery-0 (id=4653155)	77%; discharging; 4:39 remaining present: true
//
// nil when there is no internal battery (desktop Macs only list the power source, or a UPS).
func parsePmsetBatt(out string) *model.Battery {
	plugged := false
	for line := range strings.Lines(out) {
		if src, ok := strings.CutPrefix(strings.TrimSpace(line), "Now drawing from "); ok {
			plugged = strings.Contains(src, "'AC Power'")
			continue
		}
		_, rest, ok := strings.Cut(line, "InternalBattery")
		if !ok {
			continue
		}
		pct := strings.Index(rest, "%")
		if pct < 0 {
			return nil
		}
		start := pct
		for start > 0 && rest[start-1] >= '0' && rest[start-1] <= '9' {
			start--
		}
		level, err := strconv.Atoi(rest[start:pct])
		if err != nil || level > 100 {
			return nil
		}
		state := ""
		if f := strings.Split(rest[pct+1:], ";"); len(f) > 1 {
			state = strings.ToLower(strings.TrimSpace(f[1]))
		}
		charging := state == "charging" || state == "finishing charge"
		return &model.Battery{Level: level, Charging: charging, Plugged: plugged || charging || strings.HasPrefix(state, "ac attached")}
	}
	return nil
}

// parseRouteInterface reads the interface line of `route -n get default` ("" without a default route).
func parseRouteInterface(out string) string {
	for line := range strings.Lines(out) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "interface:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// hwPort is one block of `networksetup -listallhardwareports`.
type hwPort struct {
	Port   string // "Wi-Fi", "Ethernet", "Thunderbolt Bridge", "USB 10/100/1000 LAN", …
	Device string // en0
	MAC    string // "aa:bb:cc:dd:ee:ff" ("N/A" dropped)
}

// parseHardwarePorts reads `networksetup -listallhardwareports` (blocks of "Hardware Port:", "Device:",
// "Ethernet Address:").
func parseHardwarePorts(out string) []hwPort {
	var ports []hwPort
	for line := range strings.Lines(out) {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "Hardware Port":
			ports = append(ports, hwPort{Port: v})
		case "Device":
			if len(ports) > 0 {
				ports[len(ports)-1].Device = v
			}
		case "Ethernet Address":
			if hw, err := net.ParseMAC(v); err == nil && len(ports) > 0 {
				ports[len(ports)-1].MAC = hw.String()
			}
		}
	}
	return ports
}

// portType is model.Network.Type for a hardware port name: wifi, ethernet, cellular (iPhone tethering), or "" for
// bridges, Bluetooth PAN and anything else that isn't a LAN adapter.
func portType(port string) string {
	p := strings.ToLower(port)
	switch {
	case strings.Contains(p, "wi-fi") || strings.Contains(p, "airport"):
		return "wifi"
	case strings.Contains(p, "iphone") || strings.Contains(p, "ipad"):
		return "cellular"
	case strings.Contains(p, "bridge") || strings.Contains(p, "bluetooth"):
		return ""
	case strings.Contains(p, "ethernet") || strings.Contains(p, "lan") || strings.HasPrefix(p, "thunderbolt"):
		return "ethernet"
	}
	return ""
}

// parseSSID reads the "SSID : …" line of `ipconfig getsummary <wifi interface>`. macOS 14.4+ prints <redacted>
// unless the caller has location access: that is "" (unknown), not a network name.
func parseSSID(out string) string {
	v := summaryField(out, "SSID")
	if v == "<redacted>" {
		return ""
	}
	return v
}

// parseWifiSecurity reads its "Security : …" line, which needs no Location access: open for a network without
// encryption; known false when there is no such line (older macOS).
func parseWifiSecurity(out string) (open, known bool) {
	switch strings.ToUpper(summaryField(out, "Security")) {
	case "":
		return false, false
	case "NONE", "OPEN":
		return true, true
	}
	return false, true
}

// summaryField is the first "<key> : <value>" of `ipconfig getsummary`, "" without one.
func summaryField(out, key string) string {
	for line := range strings.Lines(out) {
		k, v, ok := strings.Cut(strings.TrimSpace(line), " : ")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		return strings.TrimSpace(v)
	}
	return ""
}

var (
	macTailnet4 = net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}
	macTailnet6 = net.IPNet{IP: net.ParseIP("fd7a:115c:a1e0::"), Mask: net.CIDRMask(48, 128)}
)

// isTailnetIP: a Tailscale address (100.64.0.0/10 or fd7a:115c:a1e0::/48).
func isTailnetIP(ip net.IP) bool { return macTailnet4.Contains(ip) || macTailnet6.Contains(ip) }

// macBroadcast is the directed broadcast address of an IPv4 network ("" for IPv6, /31 and /32).
func macBroadcast(n net.IPNet) string {
	ip := n.IP.To4()
	ones, bits := n.Mask.Size()
	if ip == nil || bits != 32 || ones > 30 {
		return ""
	}
	b := make(net.IP, 4)
	for i := range b {
		b[i] = ip[i] | ^n.Mask[i]
	}
	return b.String()
}

// scriptInterpreter reports shells, script hosts and other programs that run code given on their command line:
// HiddenCommand refuses them on macOS as it refuses cmd and PowerShell on Windows.
func scriptInterpreter(name string) bool {
	b := strings.ToLower(filepath.Base(name))
	for _, p := range []string{"python", "perl", "ruby", "php", "lua", "tclsh", "wish"} {
		if strings.HasPrefix(b, p) {
			return true
		}
	}
	switch b {
	case "sh", "bash", "zsh", "dash", "ksh", "csh", "tcsh", "fish", "pwsh", "osascript", "osacompile", "jxa", "node",
		"deno", "bun", "swift", "env", "xargs", "awk", "expect", "script", "launchctl", "automator":
		return true
	}
	return false
}

// quarantineAttr is the com.apple.quarantine value Orbit puts on received files ("flags;hex time;agent;"): 0083 =
// downloaded, Gatekeeper checks it on first open, like a browser download (Mark of the Web on Windows).
func quarantineAttr(t time.Time) []byte {
	return fmt.Appendf(nil, "0083;%08x;Orbit;", t.Unix())
}

// btAddrID turns an IOBluetooth addressString ("aa-bb-cc-dd-ee-ff") into the accessory id Windows uses
// ("bt:AABBCCDDEEFF"); "" when it isn't a 6-byte address.
func btAddrID(addr string) string {
	h := strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'F':
			return r
		case r >= 'a' && r <= 'f':
			return r - 'a' + 'A'
		case r == '-' || r == ':':
			return -1
		}
		return '!'
	}, addr)
	if len(h) != 12 || strings.Contains(h, "!") || h == "000000000000" {
		return ""
	}
	return "bt:" + h
}

// mediaSep separates the fields the now-playing scripts return (ASCII unit separator: never in a title).
const mediaSep = "\x1f"

// parseMediaOutput reads a now-playing script's answer: state, title, artist, album, position ms, duration ms,
// separated by mediaSep. nil when the app has nothing loaded ("" or "stopped" without a track).
func parseMediaOutput(out, bundleID, app string, now time.Time) *MediaInfo {
	f := strings.Split(strings.TrimRight(out, "\r\n"), mediaSep)
	for len(f) < 6 {
		f = append(f, "")
	}
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	n := &MediaInfo{AUMID: bundleID, App: app, Title: f[1], Artist: f[2], Album: f[3], State: playerState(f[0]), At: now,
		CanPrev: true, CanNext: true}
	if n.Title == "" && n.State == model.MediaStopped {
		return nil
	}
	pos, _ := strconv.ParseInt(f[4], 10, 64)
	dur, _ := strconv.ParseInt(f[5], 10, 64)
	if dur > 0 {
		n.Duration = time.Duration(dur) * time.Millisecond
		n.Position = time.Duration(min(max(pos, 0), dur)) * time.Millisecond
	}
	n.CanSeek = n.Duration > 0
	return n
}

// playerNote is the payload of a player's playback notification (com.apple.Music.playerInfo,
// com.spotify.client.PlaybackStateChanged): Player State, Name, Artist, Album and Total Time (ms). Music sends no
// position and no artwork, and a stopped player sends only its state.
type playerNote struct {
	State, Name, Artist, Album string
	TotalMs                    int64
}

// playerState maps a player's state, from the now-playing script or a notification's Player State (Playing,
// Paused, Stopped; the script also says fast forwarding or rewinding).
func playerState(s string) string {
	switch strings.ToLower(s) {
	case "playing", "fast forwarding", "rewinding":
		return model.MediaPlaying
	case "paused":
		return model.MediaPaused
	}
	return model.MediaStopped
}

// reading is Music's notification as a reading at now. The position comes from prev when it is the same track
// (moved on while it played) and is 0 for another track, until Orbit reads the real one. nil when the player
// stopped without a track.
func (p playerNote) reading(prev *MediaInfo, bundleID, app string, now time.Time) *MediaInfo {
	n := &MediaInfo{AUMID: bundleID, App: app, Title: p.Name, Artist: p.Artist, Album: p.Album, State: playerState(p.State),
		At: now, CanPrev: true, CanNext: true}
	if n.Title == "" && n.State == model.MediaStopped {
		return nil
	}
	if p.TotalMs > 0 {
		n.Duration = time.Duration(p.TotalMs) * time.Millisecond
	}
	n.CanSeek = n.Duration > 0
	if prev != nil && prev.Key() == n.Key() {
		n.Position = prev.positionAt(now)
	}
	return n
}

// positionAt is the position at now: a playing track moved on since it was read (at most to its end).
func (n *MediaInfo) positionAt(now time.Time) time.Duration {
	pos := n.Position
	if n.State == model.MediaPlaying && now.After(n.At) {
		pos += now.Sub(n.At)
	}
	if n.Duration > 0 {
		pos = min(pos, n.Duration)
	}
	return pos
}

// pickMedia is the reading to show and its index in order (bundle ids, in mediaApps order): the first playing one,
// else the one of last (the app shown until now: pausing it must not bring up another app's old song), else the first
// with a track; nil when none has one.
func pickMedia(order []string, read map[string]*MediaInfo, last string) (*MediaInfo, int) {
	best, at := (*MediaInfo)(nil), -1
	for i, b := range order {
		n := read[b]
		if n != nil && (best == nil || best.State != model.MediaPlaying && (n.State == model.MediaPlaying || b == last)) {
			best, at = n, i
		}
	}
	return best, at
}
