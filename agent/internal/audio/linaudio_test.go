// SPDX-License-Identifier: GPL-3.0-or-later

package audio

import (
	"slices"
	"strings"
	"testing"
)

// A trimmed `pw-dump` of a laptop: its card's speakers and mic, a Bluetooth headset (A2DP sink and hands-free
// source), a sink's monitor-less virtual null sink, Orbit's mic, a stream (left out) and the default metadata.
const pwDumpSample = `[
 {"id": 0, "type": "PipeWire:Interface:Core", "info": {"props": {}}},
 {"id": 40, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Sink",
   "node.name": "alsa_output.pci-0000_00_1f.3.analog-stereo", "node.description": "Built-in Audio Analog Stereo",
   "alsa.card": 0, "device.id": 38, "device.bus": "pci"}}},
 {"id": 41, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source",
   "node.name": "alsa_input.pci-0000_00_1f.3.analog-stereo", "node.description": "Built-in Audio Analog Stereo Mic",
   "alsa.card": 0, "device.id": 38}}},
 {"id": 60, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Sink",
   "node.name": "bluez_output.AC_12_34_56_78_9A.1", "node.description": "WH-1000XM4",
   "api.bluez5.address": "AC:12:34:56:78:9A", "device.api": "bluez5", "device.id": 59}}},
 {"id": 61, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source",
   "node.name": "bluez_input.AC_12_34_56_78_9A.0", "node.description": "WH-1000XM4 Hands-Free",
   "api.bluez5.address": "AC:12:34:56:78:9A", "device.api": "bluez5", "device.id": 59}}},
 {"id": 70, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Sink",
   "node.name": "obs_sink", "node.description": "OBS Sink", "factory.name": "support.null-audio-sink"}}},
 {"id": 71, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Sink",
   "node.name": "orbit_mic_sink", "node.description": "Orbithread Mic (playback)", "node.virtual": true}}},
 {"id": 72, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source/Virtual",
   "node.name": "orbit_mic", "node.description": "Orbithread Mic"}}},
 {"id": 80, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Stream/Output/Audio",
   "node.name": "Firefox"}}},
 {"id": 30, "type": "PipeWire:Interface:Metadata", "props": {"metadata.name": "default"}, "metadata": [
   {"subject": 0, "key": "default.configured.audio.sink", "type": "Spa:String:JSON", "value": {"name": "x"}},
   {"subject": 0, "key": "default.audio.sink", "type": "Spa:String:JSON", "value": {"name": "bluez_output.AC_12_34_56_78_9A.1"}},
   {"subject": 0, "key": "default.audio.source", "type": "Spa:String:JSON", "value": {"name": "alsa_input.pci-0000_00_1f.3.analog-stereo"}}
 ]}
]`

func TestParsePwDump(t *testing.T) {
	ns, err := parsePwDump([]byte(pwDumpSample))
	if err != nil {
		t.Fatal(err)
	}
	if len(ns) != 7 {
		t.Fatalf("%d nodes: %+v", len(ns), ns)
	}
	byName := map[string]linNode{}
	for _, n := range ns {
		byName[n.Name] = n
	}
	bt := byName["bluez_output.AC_12_34_56_78_9A.1"]
	if bt.ID != 60 || !bt.Out || !bt.Default || bt.BTAddr != "AC123456789A" || bt.Bus != "bluetooth" {
		t.Errorf("headset sink: %+v", bt)
	}
	mic := byName["alsa_input.pci-0000_00_1f.3.analog-stereo"]
	if mic.Out || !mic.Default || mic.Card != "alsa:0" {
		t.Errorf("built-in mic: %+v", mic)
	}
	if !byName["obs_sink"].Virtual || !byName["orbit_mic"].Virtual || byName["alsa_output.pci-0000_00_1f.3.analog-stereo"].Virtual {
		t.Error("virtual nodes")
	}

	groups := linGroups(ns)
	var got []string
	for _, g := range groups {
		var ds []string
		for _, d := range g.Devices {
			ds = append(ds, d.ID)
		}
		got = append(got, g.ID+"="+g.Name+":"+strings.Join(ds, ","))
	}
	want := []string{
		"alsa:0=Built-in Audio Analog Stereo:out:alsa_output.pci-0000_00_1f.3.analog-stereo,in:alsa_input.pci-0000_00_1f.3.analog-stereo",
		"bt:AC123456789A=WH-1000XM4:out:bluez_output.AC_12_34_56_78_9A.1,in:bluez_input.AC_12_34_56_78_9A.0",
		"dev:obs_sink=OBS Sink:out:obs_sink",
	}
	if !slices.Equal(got, want) {
		t.Errorf("groups:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	rs := linRenders(ns)
	if len(rs) != 2 || rs[0].ID != "out:alsa_output.pci-0000_00_1f.3.analog-stereo" || rs[1].Addr != "AC123456789A" {
		t.Errorf("renders: %+v", rs)
	}
	if r, ok := FindRender(rs, "ac:12:34:56:78:9a", ""); !ok || r.ID != "out:bluez_output.AC_12_34_56_78_9A.1" {
		t.Errorf("FindRender: %+v %v", r, ok)
	}
}

// `pactl list sources` (LANG=C) from PulseAudio with a Bluetooth headset (device.string is its address) and a monitor.
const pactlSourcesSample = `Source #1
	State: SUSPENDED
	Name: alsa_output.pci-0000_00_1f.3.analog-stereo.monitor
	Description: Monitor of Built-in Audio Analog Stereo
	Driver: module-alsa-card.c
	Monitor of Sink: alsa_output.pci-0000_00_1f.3.analog-stereo
	Properties:
		device.description = "Monitor of Built-in Audio Analog Stereo"
		device.class = "monitor"
		alsa.card = "0"
	Formats:
		pcm
Source #2
	State: RUNNING
	Name: alsa_input.pci-0000_00_1f.3.analog-stereo
	Description: Built-in Audio Analog Stereo
	Monitor of Sink: n/a
	Properties:
		alsa.card = "0"
		device.bus = "pci"
		device.description = "Built-in Audio Analog Stereo"
	Ports:
		analog-input-mic: Microphone (type: Mic, priority: 8700, availability unknown)
	Active Port: analog-input-mic
Source #5
	State: IDLE
	Name: bluez_source.AC_12_34_56_78_9A.handsfree_head_unit
	Description: WH-1000XM4
	Monitor of Sink: n/a
	Properties:
		bluetooth.protocol = "handsfree_head_unit"
		device.string = "AC:12:34:56:78:9A"
		device.api = "bluez"
		device.bus = "bluetooth"
`

const pactlInfoSample = `Server String: /run/user/1000/pulse/native
Server Name: pulseaudio
Default Sink: alsa_output.pci-0000_00_1f.3.analog-stereo
Default Source: bluez_source.AC_12_34_56_78_9A.handsfree_head_unit
`

func TestParsePactlNodes(t *testing.T) {
	ns := parsePactlNodes(pactlSourcesSample, false, parsePactlDefault(pactlInfoSample, "Default Source"))
	if len(ns) != 3 {
		t.Fatalf("%d nodes: %+v", len(ns), ns)
	}
	if !ns[0].Monitor || ns[0].Card != "alsa:0" {
		t.Errorf("monitor: %+v", ns[0])
	}
	if ns[1].Monitor || ns[1].Default || ns[1].Card != "alsa:0" || ns[1].Desc != "Built-in Audio Analog Stereo" {
		t.Errorf("mic: %+v", ns[1])
	}
	if !ns[2].Default || ns[2].BTAddr != "AC123456789A" || ns[2].Out {
		t.Errorf("headset: %+v", ns[2])
	}
	g := linGroups(ns)
	if len(g) != 2 || g[0].ID != "alsa:0" || len(g[0].Devices) != 1 || g[1].ID != "bt:AC123456789A" {
		t.Errorf("groups: %+v", g)
	}
	if parsePactlDefault(pactlInfoSample, "Default Sink") != "alsa_output.pci-0000_00_1f.3.analog-stereo" {
		t.Error("default sink")
	}
}

func TestStreamArgs(t *testing.T) {
	a := strings.Join(pacatArgs(true, "@DEFAULT_MONITOR@", 48000, 2, 60), " ")
	if a != "--record --raw --format=s16le --rate=48000 --channels=2 --latency-msec=60 --client-name=Orbithread "+
		"--stream-name=Orbithread --device=@DEFAULT_MONITOR@" {
		t.Error(a)
	}
	if a := pacatArgs(false, "", 16000, 1, 60); slices.ContainsFunc(a, func(s string) bool { return strings.HasPrefix(s, "--device") }) {
		t.Error("default device given a --device")
	}
	w := pwCatArgs(true, "", 48000, 2, true, 60)
	if w[len(w)-1] != "-" || !strings.Contains(strings.Join(w, " "), "stream.capture.sink = true") || slices.Contains(w, "--target") {
		t.Error(w)
	}
	if w := pwCatArgs(false, "headset", 48000, 1, false, 60); !slices.Contains(w, "--target") || !slices.Contains(w, "--playback") {
		t.Error(w)
	}
}

func TestBTAddr(t *testing.T) {
	for in, want := range map[string]string{"AC:12:34:56:78:9a": "AC123456789A", "AC_12_34_56_78_9A": "AC123456789A",
		"hw:0": "", "": "", "AC:12:34:56:78:9G": ""} {
		if got := btAddr(in); got != want {
			t.Errorf("btAddr(%q) = %q", in, got)
		}
	}
}
