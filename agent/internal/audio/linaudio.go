// SPDX-License-Identifier: GPL-3.0-or-later

package audio

// Pure parts of Linux audio (audio_linux.go, stream_linux.go): the sound server's devices read from `pw-dump`
// (PipeWire) or `pactl list sinks|sources` (PulseAudio and pipewire-pulse), grouped like Windows' physical devices,
// and the command lines of the stream tools. Untagged so the tests run on every OS.
//
// An endpoint id is the flow and the node's name, as on a Mac (macaudio.go): "out:<sink name>" or
// "in:<source name>". Node names are stable across restarts (alsa_output.pci-0000_00_1f.3.analog-stereo,
// bluez_output.AC_12_34_56_78_9A.1), unlike PipeWire's numeric ids.

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// linNode is one playback (sink) or recording (source) node of the sound server.
type linNode struct {
	ID      int    // PipeWire's object id (wpctl takes it); 0 from pactl
	Name    string // node.name / pactl's Name
	Desc    string // node.description / pactl's Description
	Out     bool   // a sink (Audio/Sink); else a source (Audio/Source)
	Default bool
	Monitor bool   // a sink's monitor (what it plays, as a source)
	Virtual bool   // a null sink, a remap or loopback node, Orbit's own mic
	BTAddr  string // Bluetooth address, 12 uppercase hex ("" = not Bluetooth)
	Card    string // the sound card / device it belongs to (alsa.card, device.id): groups a card's in and out
	Bus     string // device.bus: pci, usb, bluetooth…
}

// Orbit's virtual microphone (VirtualMic): a null sink a remote mic plays into and a source remapped from its
// monitor, which call apps pick as a microphone.
const (
	orbitMicSink   = "orbit_mic_sink"
	orbitMicSource = "orbit_mic"
	orbitMicName   = "Orbithread Mic"
)

// isOrbitMic: one of the virtual mic's two nodes.
func isOrbitMic(name string) bool {
	return name == orbitMicSink || name == orbitMicSource || name == orbitMicSink+".monitor"
}

// btAddr normalises a Bluetooth address ("ac:12:34:56:78:9a", "AC_12_34_56_78_9A") to 12 uppercase hex, "" when s
// isn't one.
func btAddr(s string) string {
	s = strings.ToUpper(strings.NewReplacer(":", "", "_", "", "-", "").Replace(strings.TrimSpace(s)))
	if len(s) != 12 || strings.Trim(s, "0123456789ABCDEF") != "" {
		return ""
	}
	return s
}

// nodeFromProps fills what the properties tell (pw-dump's info.props and pactl's Properties are the same keys).
func nodeFromProps(n *linNode, props map[string]string) {
	if n.Name == "" {
		n.Name = props["node.name"]
	}
	if n.Desc == "" {
		n.Desc = cmpOr(props["node.description"], props["device.description"], props["node.nick"])
	}
	n.Bus = props["device.bus"]
	if a := btAddr(cmpOr(props["api.bluez5.address"], props["bluez5.address"])); a != "" {
		n.BTAddr = a
	} else if a := btAddr(props["device.string"]); a != "" && (n.Bus == "bluetooth" || props["device.api"] == "bluez5" ||
		strings.HasPrefix(n.Name, "bluez_")) {
		n.BTAddr = a // PulseAudio's bluetooth module: device.string is the address
	}
	if n.BTAddr != "" {
		n.Bus = "bluetooth"
	}
	switch {
	case props["alsa.card"] != "":
		n.Card = "alsa:" + props["alsa.card"]
	case props["device.id"] != "":
		n.Card = "dev:" + props["device.id"]
	}
	class := props["media.class"]
	factory := props["factory.name"] + " " + props["node.factory"] + " " + props["pulse.module.id"]
	n.Virtual = n.Virtual || strings.HasSuffix(class, "/Virtual") || strings.Contains(factory, "null-audio-sink") ||
		props["device.class"] == "abstract" || props["node.virtual"] == "true" || isOrbitMic(n.Name) ||
		strings.HasPrefix(props["device.description"], "Null Output") || props["device.class"] == "filter" ||
		(props["node.group"] != "" && strings.Contains(props["node.group"], "loopback"))
	n.Monitor = n.Monitor || props["device.class"] == "monitor"
}

func cmpOr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// parsePwDump reads `pw-dump`: the audio sink and source nodes, the defaults from the "default" metadata.
func parsePwDump(out []byte) ([]linNode, error) {
	var objs []struct {
		ID   int    `json:"id"`
		Type string `json:"type"`
		Info struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
		Props    map[string]any `json:"props"` // metadata objects
		Metadata []struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(out, &objs); err != nil {
		return nil, err
	}
	var nodes []linNode
	var defSink, defSource string
	for _, o := range objs {
		switch o.Type {
		case "PipeWire:Interface:Metadata":
			if s, _ := o.Props["metadata.name"].(string); s != "default" {
				continue
			}
			for _, m := range o.Metadata {
				var v struct {
					Name string `json:"name"`
				}
				if json.Unmarshal(m.Value, &v) != nil {
					continue
				}
				switch m.Key {
				case "default.audio.sink":
					defSink = v.Name
				case "default.audio.source":
					defSource = v.Name
				}
			}
		case "PipeWire:Interface:Node":
			props := map[string]string{}
			for k, v := range o.Info.Props {
				switch t := v.(type) {
				case string:
					props[k] = t
				case float64:
					props[k] = strconv.FormatFloat(t, 'f', -1, 64)
				case bool:
					props[k] = map[bool]string{true: "true", false: "false"}[t]
				}
			}
			class := props["media.class"]
			if !strings.HasPrefix(class, "Audio/Sink") && !strings.HasPrefix(class, "Audio/Source") {
				continue // streams, video, MIDI
			}
			n := linNode{ID: o.ID, Out: strings.HasPrefix(class, "Audio/Sink")}
			nodeFromProps(&n, props)
			if n.Name == "" {
				continue
			}
			nodes = append(nodes, n)
		}
	}
	for i := range nodes {
		nodes[i].Default = nodes[i].Out && nodes[i].Name == defSink || !nodes[i].Out && nodes[i].Name == defSource
	}
	return nodes, nil
}

// parsePactlNodes reads `pactl list sinks` (out true) or `pactl list sources` (LANG=C): names, descriptions and
// properties. def is the default sink's or source's name (pactl info).
func parsePactlNodes(text string, out bool, def string) []linNode {
	var nodes []linNode
	var cur *linNode
	var props map[string]string
	inProps := false
	flush := func() {
		if cur != nil {
			nodeFromProps(cur, props)
			if strings.HasSuffix(cur.Name, ".monitor") && !out {
				cur.Monitor = true
			}
			cur.Default = cur.Name == def
		}
	}
	head := "Source #"
	if out {
		head = "Sink #"
	}
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, head):
			flush()
			nodes = append(nodes, linNode{Out: out})
			cur, props, inProps = &nodes[len(nodes)-1], map[string]string{}, false
		case cur == nil:
		case strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, "\t\t") && strings.HasSuffix(t, ":"):
			inProps = t == "Properties:" // a new section (Ports:, Formats:…) ends the properties
		case strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, "\t\t"):
			inProps = false
			if v, ok := strings.CutPrefix(t, "Name:"); ok {
				cur.Name = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(t, "Description:"); ok {
				cur.Desc = strings.TrimSpace(v)
			} else if v, ok := strings.CutPrefix(t, "Monitor of Sink:"); ok && strings.TrimSpace(v) != "n/a" {
				cur.Monitor = true
			}
		case inProps:
			if k, v, ok := strings.Cut(t, " = "); ok {
				props[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
			}
		}
	}
	flush()
	return slices.DeleteFunc(nodes, func(n linNode) bool { return n.Name == "" })
}

// parsePactlDefault reads `pactl info`'s "Default Sink:" or "Default Source:" line.
func parsePactlDefault(info, key string) string {
	for _, line := range strings.Split(info, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), key+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// linShown: a node the dashboard lists and a default can be set to: no monitors, not Orbit's own virtual mic, not the
// sound server's dummy output. Other virtual devices are listed, as on a Mac (a virtual cable the user made).
func linShown(n linNode) bool {
	return !n.Monitor && !isOrbitMic(n.Name) && n.Name != "auto_null" && n.Name != "auto_null.monitor"
}

// linGroups groups the nodes like Windows' physical devices: a Bluetooth device by its address, a sound card's
// playback and recording nodes together, any other node on its own. Monitors and Orbit's mic are left out.
func linGroups(nodes []linNode) []Group {
	var groups []Group
	index := map[string]int{}
	for _, n := range nodes {
		if !linShown(n) {
			continue
		}
		name := cmpOr(n.Desc, n.Name)
		key := "dev:" + n.Name
		switch {
		case n.BTAddr != "":
			key = "bt:" + n.BTAddr
		case n.Card != "":
			key = n.Card
		}
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, Group{ID: key, Name: name})
		}
		if g := &groups[i]; len(name) < len(g.Name) {
			g.Name = name // "Headset" over "Headset Hands-Free"; a card's shortest node name
		}
		d := Device{Name: name, Default: n.Default, DefaultComm: n.Default}
		if n.Out {
			d.ID, d.Flow = macOut+n.Name, "render"
		} else {
			d.ID, d.Flow = macIn+n.Name, "capture"
		}
		groups[i].Devices = append(groups[i].Devices, d)
	}
	return groups
}

// linRenders lists the playback nodes a ring could use (no virtual ones, no hands-free profile).
func linRenders(nodes []linNode) []Render {
	var out []Render
	for _, n := range nodes {
		name := cmpOr(n.Desc, n.Name)
		if !n.Out || !linShown(n) || n.Virtual || !pickable(name, n.Name, "", "") {
			continue
		}
		out = append(out, Render{ID: macOut + n.Name, Name: name, Addr: n.BTAddr})
	}
	slices.SortStableFunc(out, func(a, b Render) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// pwCatArgs is pw-cat's command line for raw PCM16 on stdin/stdout. target "" = the default device; monitor records
// what a sink plays (target the sink, or the default sink).
func pwCatArgs(record bool, target string, rate, channels int, monitor bool, latencyMs int) []string {
	args := []string{"--playback"}
	if record {
		args = []string{"--record"}
	}
	args = append(args, "--raw", "--format", "s16", "--rate", strconv.Itoa(rate), "--channels", strconv.Itoa(channels),
		"--latency", strconv.Itoa(latencyMs)+"ms", "-P", "{ node.name = orbit node.description = Orbithread media.role = Communication }")
	if monitor {
		args[len(args)-1] = "{ node.name = orbit-loopback node.description = Orbithread stream.capture.sink = true }"
	}
	if target != "" {
		args = append(args, "--target", target)
	}
	return append(args, "-")
}

// pacatArgs is pacat's / parec's command line for raw PCM16 (PulseAudio's tools; parec is pacat --record).
func pacatArgs(record bool, device string, rate, channels int, latencyMs int) []string {
	args := []string{"--playback"}
	if record {
		args = []string{"--record"}
	}
	args = append(args, "--raw", "--format=s16le", "--rate="+strconv.Itoa(rate), "--channels="+strconv.Itoa(channels),
		"--latency-msec="+strconv.Itoa(latencyMs), "--client-name=Orbithread", "--stream-name=Orbithread")
	if device != "" {
		args = append(args, "--device="+device)
	}
	return args
}
