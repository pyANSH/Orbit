// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"net"
	"reflect"
	"runtime"
	"testing"
	"time"

	"orbit/internal/model"
)

func TestParsePmsetBatt(t *testing.T) {
	for _, c := range []struct {
		out  string
		want *model.Battery
	}{
		{"Now drawing from 'Battery Power'\n -InternalBattery-0 (id=4653155)\t77%; discharging; 4:39 remaining present: true\n",
			&model.Battery{Level: 77}},
		{"Now drawing from 'AC Power'\n -InternalBattery-0 (id=4653155)\t41%; charging; 1:02 remaining present: true\n",
			&model.Battery{Level: 41, Charging: true, Plugged: true}},
		{"Now drawing from 'AC Power'\n -InternalBattery-0 (id=4653155)\t100%; charged; 0:00 remaining present: true\n",
			&model.Battery{Level: 100, Plugged: true}},
		{"Now drawing from 'AC Power'\n -InternalBattery-0 (id=1)\t80%; AC attached; not charging present: true\n",
			&model.Battery{Level: 80, Plugged: true}},
		{"Now drawing from 'AC Power'\n -InternalBattery-0 (id=1)\t99%; finishing charge; 0:05 remaining present: true\n",
			&model.Battery{Level: 99, Charging: true, Plugged: true}},
		{"Now drawing from 'AC Power'\n", nil}, // desktop
		{"Now drawing from 'UPS Power'\n -CP1500 (id=2)\t90%; discharging\n", nil},
		{"", nil},
	} {
		got := parsePmsetBatt(c.out)
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("parsePmsetBatt(%q) = %+v, want %+v", c.out, got, c.want)
		}
	}
}

func TestParseRouteAndPorts(t *testing.T) {
	route := "   route to: default\ndestination: default\n       mask: default\n    gateway: 192.168.1.1\n  interface: en0\n      flags: <UP,GATEWAY,DONE,STATIC,PRCLONING,GLOBAL>\n"
	if got := parseRouteInterface(route); got != "en0" {
		t.Errorf("route interface %q", got)
	}
	if got := parseRouteInterface("route: writing to routing socket: not in table\n"); got != "" {
		t.Errorf("no default route → %q", got)
	}
	ports := parseHardwarePorts(`
Hardware Port: Ethernet
Device: en0
Ethernet Address: 3c:22:fb:00:11:22

Hardware Port: Wi-Fi
Device: en1
Ethernet Address: 3c:22:fb:00:11:23

Hardware Port: Thunderbolt Bridge
Device: bridge0
Ethernet Address: 82:aa:bb:cc:dd:01

Hardware Port: iPhone USB
Device: en7
Ethernet Address: N/A

VLAN Configurations
===================
`)
	want := []hwPort{{"Ethernet", "en0", "3c:22:fb:00:11:22"}, {"Wi-Fi", "en1", "3c:22:fb:00:11:23"},
		{"Thunderbolt Bridge", "bridge0", "82:aa:bb:cc:dd:01"}, {"iPhone USB", "en7", ""}}
	if len(ports) != len(want) {
		t.Fatalf("ports %+v", ports)
	}
	for i := range want {
		if ports[i] != want[i] {
			t.Errorf("port %d = %+v, want %+v", i, ports[i], want[i])
		}
	}
	for port, typ := range map[string]string{"Wi-Fi": "wifi", "AirPort": "wifi", "Ethernet": "ethernet",
		"USB 10/100/1000 LAN": "ethernet", "Thunderbolt Ethernet Slot 1": "ethernet", "Thunderbolt Bridge": "",
		"Bluetooth PAN": "", "iPhone USB": "cellular", "Thunderbolt 1": "ethernet"} {
		if got := portType(port); got != typ {
			t.Errorf("portType(%q) = %q, want %q", port, got, typ)
		}
	}
}

func TestParseSSID(t *testing.T) {
	out := "<dictionary> {\n  BSSID : 11:22:33:44:55:66\n  InterfaceType : WiFi\n  SSID : Home Net\n}\n"
	if got := parseSSID(out); got != "Home Net" {
		t.Errorf("ssid %q", got)
	}
	if got := parseSSID("  SSID : <redacted>\n"); got != "" {
		t.Errorf("redacted ssid %q", got)
	}
}

func TestMacNetHelpers(t *testing.T) {
	_, n, _ := net.ParseCIDR("192.168.1.20/24")
	n.IP = net.ParseIP("192.168.1.20").To4()
	if got := macBroadcast(*n); got != "192.168.1.255" {
		t.Errorf("broadcast %q", got)
	}
	_, n31, _ := net.ParseCIDR("10.0.0.0/31")
	if got := macBroadcast(*n31); got != "" {
		t.Errorf("/31 broadcast %q", got)
	}
	for ip, want := range map[string]bool{"100.101.102.103": true, "100.128.0.1": false, "fd7a:115c:a1e0::1": true,
		"fd7a:115c:a1e1::1": false, "192.168.1.2": false} {
		if got := isTailnetIP(net.ParseIP(ip)); got != want {
			t.Errorf("isTailnetIP(%s) = %v", ip, got)
		}
	}
}

func TestScriptInterpreter(t *testing.T) {
	for name, want := range map[string]bool{"/bin/sh": true, "zsh": true, "/usr/bin/osascript": true, "python3.12": true,
		"/usr/bin/env": true, "/usr/local/bin/tailscale": false, "/usr/bin/pmset": false, "Tailscale": false} {
		if got := scriptInterpreter(name); got != want {
			t.Errorf("scriptInterpreter(%q) = %v", name, got)
		}
	}
	if cmd := HiddenCommand("/bin/bash", "-c", "true"); cmd.Err == nil && runtime.GOOS == "darwin" {
		t.Error("bash allowed")
	}
}

func TestQuarantineAndBT(t *testing.T) {
	if got := string(quarantineAttr(time.Unix(0x6720a1b2, 0))); got != "0083;6720a1b2;Orbit;" {
		t.Errorf("quarantine %q", got)
	}
	for in, want := range map[string]string{"04-00-00-00-00-50": "bt:040000000050", "AC:80:0A:11:22:33": "bt:AC800A112233",
		"00-00-00-00-00-00": "", "zz-04-c6-d6-dd-50": "", "28-04-c6": ""} {
		if got := btAddrID(in); got != want {
			t.Errorf("btAddrID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseMediaOutput(t *testing.T) {
	now := time.Unix(1000, 0)
	got := parseMediaOutput("playing\x1fSo What\x1fMiles Davis\x1fKind of Blue\x1f61500\x1f562000\n", "com.apple.Music", "Music", now)
	want := MediaInfo{AUMID: "com.apple.Music", App: "Music", Title: "So What", Artist: "Miles Davis", Album: "Kind of Blue",
		State: model.MediaPlaying, Position: 61500 * time.Millisecond, Duration: 562 * time.Second, At: now,
		CanPrev: true, CanNext: true, CanSeek: true}
	if got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("playing = %+v", got)
	}
	got = parseMediaOutput("paused\x1fTrack\x1f\x1f\x1f900000\x1f0\n", "com.spotify.client", "Spotify", now)
	if got == nil || got.State != model.MediaPaused || got.CanSeek || got.Position != 0 || got.Duration != 0 {
		t.Errorf("paused, no duration = %+v", got)
	}
	got = parseMediaOutput("paused\x1fLong\x1fA\x1fB\x1f900000\x1f1000\n", "x", "X", now)
	if got == nil || got.Position != time.Second {
		t.Errorf("position not clamped: %+v", got)
	}
	for _, out := range []string{"", "\n", "stopped\n", "stopped\x1f\x1f\x1f\x1f0\x1f0\n"} {
		if got := parseMediaOutput(out, "x", "X", now); got != nil {
			t.Errorf("%q → %+v, want nil", out, got)
		}
	}
	if got := parseMediaOutput("fast forwarding\x1fT\x1fA\x1fB\x1f1\x1f2\n", "x", "X", now); got == nil || got.State != model.MediaPlaying {
		t.Errorf("fast forwarding = %+v", got)
	}
}

func TestMusicNoteReading(t *testing.T) {
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	const music, app = "com.apple.Music", "Music"
	note := playerNote{State: "Playing", Name: "Song", Artist: "Band", Album: "Record", TotalMs: 95000}

	// A new track: everything from the payload, from the start.
	got := note.reading(nil, music, app, now)
	want := &MediaInfo{AUMID: music, App: app, Title: "Song", Artist: "Band", Album: "Record", State: model.MediaPlaying,
		Duration: 95 * time.Second, At: now, CanPrev: true, CanNext: true, CanSeek: true}
	if got == nil || !reflect.DeepEqual(*got, *want) {
		t.Fatalf("new track = %+v; want %+v", got, want)
	}

	// The same track, paused 2 s ago at 30 s: it starts again from 30 s.
	prev := *want
	prev.State, prev.Position, prev.At = model.MediaPaused, 30*time.Second, now.Add(-2*time.Second)
	if got := note.reading(&prev, music, app, now); got.Position != 30*time.Second || got.State != model.MediaPlaying {
		t.Fatalf("resumed = %v %v; want playing at 30s", got.State, got.Position)
	}

	// The same track, playing since a reading 2 s ago at 30 s, now paused: it stopped at 32 s.
	prev.State = model.MediaPlaying
	paused := note
	paused.State = "Paused"
	if got := paused.reading(&prev, music, app, now); got.Position != 32*time.Second || got.State != model.MediaPaused {
		t.Fatalf("paused = %v %v; want paused at 32s", got.State, got.Position)
	}

	// Another track starts from 0, whatever the last one's position.
	next := note
	next.Name = "Other"
	if got := next.reading(&prev, music, app, now); got.Position != 0 || got.Title != "Other" {
		t.Fatalf("next track = %q at %v; want Other at 0", got.Title, got.Position)
	}

	// Stopped: Music sends only the state, and there is nothing to show.
	if got := (playerNote{State: "Stopped"}).reading(&prev, music, app, now); got != nil {
		t.Fatalf("stopped = %+v; want nil", got)
	}
}

func TestPickMedia(t *testing.T) {
	paused := &MediaInfo{AUMID: "com.apple.Music", State: model.MediaPaused, Title: "a"}
	playing := &MediaInfo{AUMID: "com.spotify.client", State: model.MediaPlaying, Title: "b"}
	order := []string{"com.apple.Music", "com.spotify.client"}
	for _, c := range []struct {
		name string
		read map[string]*MediaInfo
		want *MediaInfo
	}{
		{"nothing", map[string]*MediaInfo{}, nil},
		{"playing beats paused", map[string]*MediaInfo{"com.apple.Music": paused, "com.spotify.client": playing}, playing},
		{"the first paused one", map[string]*MediaInfo{"com.apple.Music": paused, "com.spotify.client": {State: model.MediaPaused, Title: "c"}}, paused},
		{"no track", map[string]*MediaInfo{"com.apple.Music": nil, "com.spotify.client": playing}, playing},
	} {
		got, i := pickMedia(order, c.read, "")
		if got != c.want || (got != nil && c.read[order[i]] != got) {
			t.Errorf("%s: pickMedia = %+v (%d); want %+v", c.name, got, i, c.want)
		}
	}
	// Both paused: the app shown until now stays, unless another one plays.
	spotify := &MediaInfo{State: model.MediaPaused, Title: "c"}
	if got, _ := pickMedia(order, map[string]*MediaInfo{"com.apple.Music": paused, "com.spotify.client": spotify}, "com.spotify.client"); got != spotify {
		t.Errorf("the last one, paused: %+v", got)
	}
	if got, _ := pickMedia(order, map[string]*MediaInfo{"com.apple.Music": playing, "com.spotify.client": spotify}, "com.spotify.client"); got != playing {
		t.Errorf("another one plays: %+v", got)
	}
}
