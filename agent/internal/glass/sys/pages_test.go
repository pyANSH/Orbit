// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"orbit/internal/glass/core"
)

func tile(s *Sys, id string) core.Switch {
	for _, w := range state(s).Switches {
		if w.ID == id {
			return w
		}
	}
	return core.Switch{}
}

func show(t *testing.T, s *Sys, page string, on bool) {
	t.Helper()
	v := 0.0
	if on {
		v = 1
	}
	if err := act(t, s, "page", page, "", v); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
}

// A PC that doesn't say which radios it has may still have them: the tiles say so, and it is asked again until it answers.
func TestRadioFailureIsNotAbsent(t *testing.T) {
	p := newFake()
	silent := radio{unread: true}
	p.wifi, p.bt = silent, silent
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		for _, id := range []string{"wifi", "bluetooth"} {
			if w := tile(s, id); w.Missing || !w.Opens || w.On || w.Page != id || strings.HasPrefix(w.Line, "No ") {
				t.Errorf("unanswered: %+v", w)
			}
			p.done()
			if err := act(t, s, "switch", id, "", 1); err != nil || !strings.HasPrefix(p.done(), "launch ms-settings:") {
				t.Errorf("%s: a tile that does nothing: %v", id, err)
			}
		}
		if tile(s, "airplane").Missing {
			t.Error("no radios, though Windows never said so")
		}
		time.Sleep(time.Hour)
		p.mu.Lock()
		if p.radioed < 8 || p.radioed > 30 { // 2 s, 4 s and so on, then every 5 minutes
			t.Errorf("asked %d times in an hour", p.radioed)
		}
		p.wifi, p.bt = radio{present: true, on: true}, radio{}
		p.mu.Unlock()
		time.Sleep(6 * time.Minute)
		if w, b := tile(s, "wifi"), tile(s, "bluetooth"); w.Opens || !w.On || !b.Missing || b.Page != "" {
			t.Errorf("answered: %+v %+v", w, b)
		}
		p.set(func() { p.radioed = 0 })
		time.Sleep(time.Hour)
		if p.set(func() {}); p.radioed != 0 {
			t.Errorf("asked %d times after the answer", p.radioed)
		}
		p.set(func() { p.wifi = silent }) // one that was there doesn't go because Windows is slow once
		p.to.changed(partRadios)
		time.Sleep(time.Second)
		if w := tile(s, "wifi"); w.Missing || w.Opens || !w.On {
			t.Errorf("a known radio went: %+v", w)
		}
	})
}

func TestWifiList(t *testing.T) {
	raw := []wnet{
		{iface: "a", ssid: "Zebra", signal: 90, secured: true},
		{iface: "a", ssid: "Cafe", signal: 30},
		{iface: "a", ssid: "", signal: 99}, // hidden
		{iface: "a", ssid: "Home", signal: 40, secured: true},
		{iface: "a", ssid: "Home", signal: 40, secured: true, profile: "Home 2", connected: true},
		{iface: "b", ssid: "Home", signal: 95, secured: true},
		{iface: "a", ssid: "Office", signal: 10, secured: true, profile: "Office"},
		{iface: "a", ssid: "bad\xffname\n\u202e", signal: 60},
	}
	nets, by := wifiNets(raw, netID("Office"))
	var got []string
	for _, n := range nets {
		got = append(got, n.Name)
	}
	if s := strings.Join(got, "|"); s != "Home|Office|Zebra|bad?name|Cafe" {
		t.Errorf("%q", s)
	}
	if h := nets[0]; !h.Connected || !h.Known || !h.Secured || h.Bars != 4 || h.Busy {
		t.Errorf("%+v", h)
	}
	if b := by[nets[0].ID]; b.profile != "Home 2" || b.iface != "a" {
		t.Errorf("a click would work with %+v", b)
	}
	if !nets[1].Busy || nets[1].Bars != 1 || nets[4].Secured || nets[4].Known {
		t.Errorf("%+v", nets)
	}
	for _, n := range nets {
		if strings.Contains(n.ID, n.Name) {
			t.Error("the ID says the name")
		}
	}
	on := radio{present: true, on: true}
	for _, c := range []struct {
		r    radio
		seen wifiSeen
		ok   bool
		why  string
	}{
		{on, wifiSeen{nets: raw}, true, ""},
		{on, wifiSeen{}, true, "No network"},
		{on, wifiSeen{scanning: true}, true, ""},
		{on, wifiSeen{err: errWifiPlace}, false, "location"},
		{radio{present: true}, wifiSeen{nets: raw}, false, "off"},
		{radio{}, wifiSeen{err: errNoWifi}, false, "No Wi-Fi"},
	} {
		l, _ := wifiPage(c.r, c.seen, "")
		if l.OK != c.ok || (c.why == "") != (l.Why == "") || !strings.Contains(l.Why, c.why) || !l.OK && l.Nets != nil {
			t.Errorf("%+v: %+v", c, l)
		}
	}
}

// A password is never asked for here: only a network with a stored profile is connected, the rest is for Windows' own list.
func TestWifiConnectKnownOnly(t *testing.T) {
	p := newFake()
	p.wifi = radio{present: true, on: true}
	p.around = wifiSeen{nets: []wnet{{iface: "a", ssid: "Home", profile: "home", secured: true, connected: true, signal: 80},
		{iface: "a", ssid: "Work", profile: "work", secured: true, signal: 60}, {iface: "a", ssid: "Cafe", signal: 90}, {iface: "a", ssid: "Next", secured: true, signal: 90}}}
	home, work, cafe, next := netID("Home"), netID("Work"), netID("Cafe"), netID("Next")
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		if err := act(t, s, "wifi", work, "connect", 0); err == nil || p.done() != "" {
			t.Error("a network from a page that isn't open")
		}
		show(t, s, core.PageWifi, true)
		for _, c := range []struct{ id, arg, did string }{
			{cafe, "connect", "launch ms-availablenetworks:"},
			{next, "connect", "launch ms-availablenetworks:"},
			{home, "connect", ""},
			{work, "disconnect", ""},
			{home, "disconnect", "leave a"},
		} {
			if err := act(t, s, "wifi", c.id, c.arg, 0); err != nil || p.done() != c.did {
				t.Errorf("%+v: %v", c, err)
			}
			time.Sleep(time.Second)
		}
		if err := act(t, s, "wifiMore", "", "", 0); err != nil || p.done() != "launch ms-availablenetworks:" {
			t.Error(err)
		}
		for _, c := range [][2]string{{"net:0", "connect"}, {work, ""}, {work, "password"}} {
			if act(t, s, "wifi", c[0], c[1], 0) == nil || p.done() != "" {
				t.Errorf("%v was done", c)
			}
		}
		busy := func() (n int) {
			for _, w := range state(s).Wifi.Nets {
				if w.Busy {
					n++
				}
			}
			return n
		}
		for _, fail := range []error{errors.New("refused"), nil} {
			p.set(func() { p.slow, p.fail = 3*time.Second, fail })
			got := make(chan error, 1)
			go func() { got <- act(t, s, "wifi", work, "connect", 0) }()
			time.Sleep(time.Second)
			if busy() != 1 {
				t.Error("nothing says that it is connecting")
			}
			if act(t, s, "wifi", home, "disconnect", 0) == nil {
				t.Error("two at a time")
			}
			if err := <-got; err != fail || p.done() != "join work" || busy() != 0 {
				t.Errorf("%v, %d busy", err, busy())
			}
			if n := state(s).Wifi.Nets[0]; (n.ID == work) != (fail == nil) || !n.Connected {
				t.Errorf("after %v another one is connected", fail)
			}
		}
	})
}

// A page's list costs something only while it is in sight, and is gone afterwards.
func TestPagesReadOnlyWhileOpen(t *testing.T) {
	p := newFake()
	p.wifi = radio{present: true, on: true}
	p.around = wifiSeen{nets: []wnet{{iface: "a", ssid: "Home", signal: 80}}}
	p.paired = []core.BTDevice{{ID: "2", Name: "Mouse"}, {ID: "1", Name: "Zoom Buds", Connected: true, Battery: 50}}
	p.icons = []trayIcon{{core.TrayItem{ID: "tray:1", Name: "x"}, true}}
	bubble(t, p, func(s *Sys, n *atomic.Int32) {
		asked := func() (out [4]int) {
			p.set(func() {
				out = [4]int{p.scans, p.wifis, p.looks, p.trays}
				p.scans, p.wifis, p.looks, p.trays = 0, 0, 0, 0
			})
			return out
		}
		quiet := func(when string) {
			t.Helper()
			asked()
			for _, x := range []part{partWifi, partDevices, partOutputs, partTray} {
				p.to.changed(x)
			}
			time.Sleep(10 * time.Minute)
			if a := asked(); a != [4]int{} || p.following != 0 {
				t.Errorf("%s: read %v, follows %d", when, a, p.following)
			}
			if st := state(s); st.Wifi.Nets != nil || st.Wifi.Scanning || st.Bluetooth != nil || st.Outputs != nil || st.Tray != nil {
				t.Errorf("%s: a list is kept", when)
			}
		}
		quiet("before")
		show(t, s, core.PageWifi, true)
		if l := state(s).Wifi; !l.OK || len(l.Nets) != 1 || p.following != 1 {
			t.Errorf("%+v", l)
		}
		time.Sleep(58 * time.Second)
		if a := asked(); a[0] != 4 || a[2] != 0 || a[3] != 0 {
			t.Errorf("in a minute of the Wi-Fi page: %v", a)
		}
		for range 5 { // opened again and again
			show(t, s, core.PageWifi, false)
			show(t, s, core.PageWifi, true)
		}
		if a := asked(); a[0] > 1 {
			t.Errorf("%d scans in 10 s", a[0])
		}
		show(t, s, core.PageBluetooth, true) // it takes the other one's place
		if st := state(s); st.Wifi.Nets != nil || len(st.Bluetooth) != 2 || st.Bluetooth[0].ID != "1" || p.following != 0 {
			t.Errorf("%+v", st.Bluetooth)
		}
		show(t, s, core.PageTray, true) // it stands beside it
		if st := state(s); len(st.Bluetooth) != 2 || len(st.Tray) != 1 {
			t.Error("the panel with the icons isn't one of the pages")
		}
		show(t, s, "", true) // the switches again
		if st := state(s); st.Bluetooth != nil || len(st.Tray) != 1 {
			t.Errorf("%+v", st.Bluetooth)
		}
		show(t, s, core.PageTray, false)
		quiet("after")
		if act(t, s, "page", "secrets", "", 1) == nil {
			t.Error("a page that isn't there")
		}
		p.seeing = 5 * time.Second // the page closes while it is being read
		show(t, s, core.PageWifi, true)
		show(t, s, core.PageWifi, false)
		time.Sleep(10 * time.Second)
		if l := state(s).Wifi; l.OK || l.Nets != nil {
			t.Error("the list of a page that closed meanwhile")
		}
		show(t, s, core.PageWifi, true) // Stop ends it too
	})
}

// "None" is only said when Windows gave an empty list: not before its first answer, and not when it gave none.
func TestListsSayWhy(t *testing.T) {
	p := newFake()
	p.deaf = errors.New("the name of a device")
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		for _, c := range []struct {
			page, quiet string
			told        func(core.State) core.Told
			n           func(core.State) int
		}{
			{core.PageBluetooth, btQuiet, func(st core.State) core.Told { return st.BluetoothTold }, func(st core.State) int { return len(st.Bluetooth) }},
			{core.PageSound, soundQuiet, func(st core.State) core.Told { return st.OutputsTold }, func(st core.State) int { return len(st.Outputs) }},
		} {
			is := func(when string, want core.Told, n int) {
				t.Helper()
				if st := state(s); c.told(st) != want || c.n(st) != n {
					t.Errorf("%s, %s: %+v with %d, want %+v with %d", c.page, when, c.told(st), c.n(st), want, n)
				}
			}
			p.set(func() { p.deaf = errors.New("the name of a device") })
			if err := act(t, s, "page", c.page, "", 1); err != nil {
				t.Fatal(err)
			}
			is("not read yet", core.Told{}, 0)
			time.Sleep(3 * time.Second)
			is("refused", core.Told{Why: c.quiet}, 0)
			p.set(func() { p.deaf, p.paired, p.sounds = nil, nil, nil })
			time.Sleep(10 * time.Second) // it is asked again by itself
			is("empty", core.Told{OK: true}, 0)
			p.set(func() {
				p.paired, p.sounds = []core.BTDevice{{ID: "1", Name: "Mouse"}}, []core.Output{{ID: "a", Name: "Speakers"}}
			})
			p.to.changed(pagePart[c.page])
			time.Sleep(3 * time.Second)
			is("read", core.Told{OK: true}, 1)
			p.set(func() { p.deaf = errRefusedTest })
			p.to.changed(pagePart[c.page])
			time.Sleep(10 * time.Second)
			is("refused later: the list stays", core.Told{OK: true}, 1)
			show(t, s, c.page, false)
			is("closed", core.Told{}, 0)
			p.set(func() { p.looks = 0 })
			time.Sleep(time.Minute)
			if p.set(func() {}); p.looks != 0 {
				t.Errorf("%s: asked %d times after it closed", c.page, p.looks)
			}
		}
	})
}

// Wi-Fi is absent only by the word of its service. One that says nothing, for it isn't running yet, leaves it open, and that is asked again.
func TestUnlistedWifi(t *testing.T) {
	for _, c := range []struct {
		w    radio
		ok   bool
		want radio
	}{{radio{}, false, radio{unread: true}}, {radio{}, true, radio{}}, {radio{present: true, on: true}, true, radio{present: true, on: true}}} {
		if got := unlisted(c.w, c.ok); got != c.want {
			t.Errorf("%+v %v: %+v", c.w, c.ok, got)
		}
	}
	if l, _ := wifiPage(radio{unread: true}, wifiSeen{err: errWifiStop}, ""); l.Why != errWifiStop.Error() || strings.Contains(l.Why, "No Wi-Fi") {
		t.Errorf("%+v", l)
	}
}

func TestOutputs(t *testing.T) {
	p := newFake()
	p.sounds = []core.Output{{ID: "a", Name: "Speakers", Default: true}, {ID: "b", Name: "My Headphones"}, {ID: "c", Name: "Screen (HDMI)"}}
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		show(t, s, core.PageSound, true)
		which := func() string {
			var out []string
			for _, o := range state(s).Outputs {
				if !core.HasIcon(o.Icon) {
					t.Errorf("no icon %q", o.Icon)
				}
				if o.Default {
					out = append(out, o.ID)
				}
			}
			return strings.Join(out, " ")
		}
		if which() != "a" || state(s).Outputs[1].Icon != "headphones" {
			t.Errorf("%+v", state(s).Outputs)
		}
		if err := act(t, s, "output", "b", "", 0); err != nil || p.done() != "output b" || which() != "b" {
			t.Errorf("%v, default %s", err, which())
		}
		p.set(func() {
			p.sounds = []core.Output{{ID: "a", Name: "Speakers"}, {ID: "c", Name: "Screen", Default: true}}
		}) // someone else changed it
		p.to.changed(partOutputs)
		time.Sleep(time.Second)
		if which() != "c" || len(state(s).Outputs) != 2 {
			t.Errorf("%+v", state(s).Outputs)
		}
		if act(t, s, "output", "b", "", 0) == nil || p.done() != "" {
			t.Error("a device that is gone")
		}
		p.fail = errors.New("audio: set default {id of Speakers}: no")
		if err := act(t, s, "output", "a", "", 0); err == nil || strings.Contains(err.Error(), "Speakers") || which() != "c" {
			t.Errorf("%v, default %s", err, which())
		}
		p.fail = nil
		p.done()
		if err := act(t, s, "soundMore", "", "", 0); err != nil || p.done() != "launch ms-settings:sound" {
			t.Error(err)
		}
		for _, k := range []string{"btMore", "btDevice"} {
			if err := act(t, s, k, "x", "", 0); err != nil || p.done() != "launch ms-settings:bluetooth" {
				t.Error(k, err)
			}
		}
	})
}

func pngOf(t *testing.T, c color.Color, w, h int) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		m.Set(i%w, i/w, c)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestTrayItems(t *testing.T) {
	folder := func(g string) string {
		if g == "{6D809377-6AF0-444B-8957-A3773F02200E}" {
			return `C:\Program Files\`
		}
		return ""
	}
	for in, want := range map[string]string{
		`{6D809377-6AF0-444B-8957-A3773F02200E}\Chat\chat.exe`: `C:\Program Files\Chat\chat.exe`,
		`C:\x\y.exe`: `C:\x\y.exe`, `{0}\y.exe`: "", `{broken`: `{broken`, "": "",
	} {
		if got := knownPath(in, folder); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	var blob []byte
	for _, n := range []uint64{33, 18446744073709551615, 11} {
		blob = binary.LittleEndian.AppendUint64(blob, n)
	}
	order := trayRanks(append(blob, 1, 2)) // cut short
	if len(order) != 3 || order["33"] != 1 || order["18446744073709551615"] != 2 {
		t.Errorf("%v", order)
	}
	name := func(exe string) string { return "name of " + base(exe) }
	in := []trayEntry{
		{id: "11", exe: `C:\a\one.exe`, tip: "old words", running: true, there: true, png: pngOf(t, color.NRGBA{255, 0, 0, 128}, 4, 2)},
		{id: "33", exe: `C:\a\two.exe`, running: true, there: true},
		{id: "44", exe: `C:\a\three.exe`, running: true, there: true, live: true, liveTip: "Three: ready\nmore"},
		{id: "55", exe: `C:\a\ended.exe`, png: []byte("no picture")},
		{id: "66", exe: `C:\a\quiet.exe`, running: true},
		{id: "77", exe: `C:\me\ORBIT.exe`, running: true, there: true, live: true},
		{id: "88", exe: `C:\Windows\explorer.exe`, tip: "Safely remove", running: true, there: true},
		{id: "99", exe: `C:\Windows\explorer.exe`, tip: "Something old", running: true},
	}
	out, why := trayItems(in, order, `C:\me\Orbit.exe`, name)
	var got []string
	for _, i := range out {
		got = append(got, i.Name)
	}
	if s := strings.Join(got, "|"); s != "Three: ready|name of two.exe|name of one.exe|Safely remove" || why != traySome {
		t.Errorf("%s (%s)", s, why)
	}
	if !out[0].live || !out[0].CanMenu || out[1].live || out[1].CanMenu || out[1].Icon != nil {
		t.Errorf("%+v", out)
	}
	if m := out[2].Icon; m == nil || m.W != 4 || m.H != 2 || !bytes.Equal(m.Pix[:4], []byte{0, 0, 128, 128}) {
		t.Errorf("%+v", m)
	}
	if pngImage(pngOf(t, color.White, 300, 1)) != nil || pngImage(nil) != nil {
		t.Error("a picture that is none, or far too large")
	}
	// An Explorer that doesn't say which icons there are: those of the programs that run.
	for i := range in {
		in[i].there, in[i].live = false, false
	}
	if out, why = trayItems(in, order, `C:\me\Orbit.exe`, name); len(out) != 4 || why != trayOnly {
		t.Errorf("%d icons (%s)", len(out), why)
	}
	if out, why = trayItems(nil, nil, "", name); len(out) != 0 || why != trayNone {
		t.Errorf("%d icons (%s)", len(out), why)
	}
}

// Whatever can't be clicked from here ends at Windows' own taskbar, never in silence.
func TestTrayFallsBack(t *testing.T) {
	p := newFake()
	p.icons, p.noIcons = []trayIcon{{core.TrayItem{ID: "tray:1", CanMenu: true}, true}, {core.TrayItem{ID: "tray:2"}, false}}, traySome
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		if err := act(t, s, "tray", "tray:1", "", 0); err == nil {
			t.Error("the panel isn't open")
		}
		show(t, s, core.PageTray, true)
		if st := state(s); len(st.Tray) != 2 || st.TrayWhy != traySome {
			t.Errorf("%+v", st.Tray)
		}
		for _, c := range []struct {
			id, arg, did string
			fail, err    error
		}{
			{"tray:1", "", "tray 1 menu false", nil, nil},
			{"tray:1", "menu", "tray 1 menu true", nil, nil},
			{"tray:1", "menu", "tray 1 menu true", errRefusedTest, core.ErrTaskbar},
			{"tray:2", "", "", nil, core.ErrTaskbar},
			{"tray:2", "menu", "", nil, core.ErrTaskbar},
		} {
			p.fail = c.fail
			if err := act(t, s, "tray", c.id, c.arg, 0); !errors.Is(err, c.err) || p.done() != c.did {
				t.Errorf("%+v: %v", c, err)
			}
		}
		if err := act(t, s, "tray", "tray:3", "", 0); err == nil || err == core.ErrTaskbar {
			t.Errorf("an icon that is gone: %v", err)
		}
	})
}

func TestNewSwitches(t *testing.T) {
	p := newFake()
	p.wifi, p.share = radio{present: true, on: true}, hotspot{ok: true}
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		var ids []string
		for _, w := range state(s).Switches {
			ids = append(ids, w.ID)
			if w.Opens && !strings.Contains(w.Line, "Windows") {
				t.Errorf("%s opens Windows' page and doesn't say so: %s", w.ID, w.Line)
			}
			if want := map[string]string{"wifi": core.PageWifi, "bluetooth": core.PageBluetooth}[w.ID]; w.Page != want {
				t.Errorf("%s: page %q", w.ID, w.Page)
			}
		}
		if got := strings.Join(ids, " "); got != "wifi bluetooth focus airplane night energy hotspot project cast accessibility shot mic lock" {
			t.Error(got)
		}
		for id, did := range map[string]string{"energy": "launch ms-settings:powersleep", "project": "project",
			"accessibility": "launch ms-settings:easeofaccess", "cast": "launch ms-settings-connectabledevices:devicediscovery"} {
			if err := act(t, s, "switch", id, "", 1); err != nil || p.done() != did || !tile(s, id).Opens {
				t.Errorf("%s: %v", id, err)
			}
		}
		if err := act(t, s, "switch", "hotspot", "", 1); err != nil || p.done() != "hotspot true" || !tile(s, "hotspot").On || tile(s, "hotspot").Opens {
			t.Errorf("%v %+v", err, tile(s, "hotspot"))
		}
		p.set(func() { p.share, p.saving = hotspot{}, true }) // no connection to share any more
		p.to.changed(partHotspot)
		p.to.changed(partBattery)
		time.Sleep(3 * time.Second)
		if err := act(t, s, "switch", "hotspot", "", 1); err != nil || p.done() != "launch ms-settings:network-mobilehotspot" || !tile(s, "hotspot").Opens {
			t.Errorf("%v %+v", err, tile(s, "hotspot"))
		}
		if !tile(s, "energy").On {
			t.Error("energy saver is on")
		}
	})
	// Without the right to the location Windows keeps the network's name to itself.
	for _, w := range switches(&facts{wifi: radio{present: true, on: true}, net: core.Net{Kind: "wifi"}}) {
		if w.ID == "wifi" && w.Line != "Connected" || w.ID == "energy" && !w.Missing {
			t.Errorf("%+v", w)
		}
	}
}

func TestOpenAppRules(t *testing.T) {
	p := newFake()
	p.wins = []win{{h: 1, id: "Edit"}, {h: 3, id: "Term"}, {h: 2, id: "Edit"}, {h: 4, id: "Edit"}}
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		// go brings a window to the front as Windows would tell of it.
		front := func(h uintptr) {
			p.set(func() { p.front = h })
			p.to.changed(partWindows)
			time.Sleep(time.Second)
		}
		click := func(id, arg, want string) {
			t.Helper()
			if err := act(t, s, "app", id, arg, 0); err != nil {
				t.Errorf("%s %s: %v", id, arg, err)
			}
			if did := p.done(); did != want {
				t.Errorf("%s %q: %s, not %s", id, arg, did, want)
			}
		}
		for _, h := range []uintptr{4, 2, 3, 1} {
			front(h)
		}
		// Several windows: every one is reached, none goes away. Quick clicks, before Windows' list is read again.
		for _, want := range []string{"activate 4", "activate 2", "activate 1", "activate 4"} {
			click("Edit", "", want)
		}
		// One window: to the front, and away.
		click("Term", "", "activate 3")
		click("Term", "", "minimize 3")
		p.set(func() { p.wins[1].minimized = true })
		front(1)
		click("Term", "", "activate 3")
		p.set(func() { p.wins[1].minimized = false })
		front(3)
		// Whoever asks for an app wants to see it.
		click("Term", "show", "activate 3")
		if err := act(t, s, "result", "id:Zed", "", 0); err != nil || p.done() != "app id:Zed" {
			t.Error(err)
		}
		front(2)
		click("Edit", "show", "activate 2")
		click("Edit", "new", "launch edit.lnk")
		click("Files", "", "launch files.lnk")
		click("Files", "show", "launch files.lnk")
		if err := act(t, s, "app", "Edit", "close", 0); err != nil {
			t.Error(err)
		}
		if did := strings.Split(p.done(), "; "); len(did) != 3 || !strings.HasPrefix(did[0], "close ") {
			t.Errorf("%v", did)
		}
		if act(t, s, "app", "Files", "close", 0) == nil || p.done() != "" {
			t.Error("closed an app that has no window")
		}
	})
}

// actions-2: with two windows of an app the dock reaches both, whatever was clicked before.
func TestEveryWindowIsReached(t *testing.T) {
	p := newFake()
	p.wins = []win{{h: 1, id: "Web"}, {h: 3, id: "Term"}, {h: 2, id: "Web"}}
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		seen := map[string]int{}
		for range 6 {
			_ = act(t, s, "app", "Web", "", 0)
			seen[p.done()]++
		}
		if seen["activate 1"] != 3 || seen["activate 2"] != 3 {
			t.Errorf("%v", seen)
		}
	})
}

// actions-3, state-1: a search result or an app of the launcher shows the app, also when it was in front.
func TestShowNeverHides(t *testing.T) {
	p := newFake()
	p.wins = []win{{h: 5, id: "id:Zed"}}
	p.front = 5
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		s.poke(partIndex)
		time.Sleep(time.Second)
		if err := act(t, s, "result", "id:Zed", "", 0); err != nil || p.done() != "activate 5" {
			t.Errorf("a result: %v", err)
		}
		if err := act(t, s, "app", "id:Zed", "show", 0); err != nil || p.done() != "activate 5" {
			t.Errorf("the launcher: %v", err)
		}
	})
}

// actions-5: a program that runs as administrator doesn't hear the usual way.
func TestRestoreHasASecondWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, c := range []struct {
			asks, forces bool // whether that way works
			up           bool
			most         time.Duration
		}{{true, false, true, 0}, {false, true, true, 200 * time.Millisecond}, {false, false, false, 700 * time.Millisecond}} {
			down, forced, at := true, false, time.Now()
			up := restore(func() bool { return down }, func() { down = down && !c.asks }, func() { forced = true; down = down && !c.forces })
			if up != c.up || forced == c.asks || time.Since(at) > c.most {
				t.Errorf("%+v: up %v, forced %v, after %v", c, up, forced, time.Since(at))
			}
		}
	})
}

// actions-6: Windows may need seconds to remove a notification while it lists them. It goes from the panel at once, and comes back when
// Windows refuses.
func TestNoticeGoesBeforeWindowsAnswers(t *testing.T) {
	p := newFake()
	p.refuse = 5 * time.Second
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		for _, c := range []struct {
			kind, id string
			left     int
		}{{"noticeButton", "win:7", 1}, {"clearNotices", "", 0}} {
			p.set(func() { p.fail = errRefusedTest })
			got := make(chan error, 1)
			go func() { got <- act(t, s, c.kind, c.id, "dismiss", 0) }()
			time.Sleep(100 * time.Millisecond)
			if n := len(state(s).Notices); n != c.left {
				t.Errorf("%s: %d notifications right after the click", c.kind, n)
			}
			p.to.changed(partNotices) // a listing meanwhile
			time.Sleep(3 * time.Second)
			if n := len(state(s).Notices); n != c.left {
				t.Errorf("%s: %d notifications while Windows is at it", c.kind, n)
			}
			if err := <-got; err != errRefusedTest || len(state(s).Notices) != 2 {
				t.Errorf("%s: %v, %d notifications after Windows refused", c.kind, err, len(state(s).Notices))
			}
			time.Sleep(10 * time.Second)
			if n := len(state(s).Notices); n != 2 {
				t.Errorf("%s: the next listing hides one that is still there: %d", c.kind, n)
			}
		}
	})
}

// actions-7: when a switch is ready again it shows its new state, though Windows' own word takes longer.
func TestSwitchReadyWithNewState(t *testing.T) {
	p := newFake()
	p.slow = 2 * time.Second
	p.wifi, p.share = radio{present: true}, hotspot{ok: true}
	synctest.Test(t, func(t *testing.T) {
		s := newSys(p, "Orbit")
		wrong := atomic.Int32{}
		var mu sync.Mutex
		busy := map[string]bool{}
		s.Start(func() {
			mu.Lock()
			defer mu.Unlock()
			for _, w := range state(s).Switches {
				if busy[w.ID] && !w.Busy && !w.On {
					wrong.Add(1)
				}
				busy[w.ID] = w.Busy
			}
		})
		time.Sleep(3 * time.Second)
		for _, id := range []string{"wifi", "bluetooth", "focus", "hotspot", "mic"} {
			go act(t, s, "switch", id, "", 1)
			time.Sleep(time.Second)
			if !tile(s, id).Busy {
				t.Errorf("%s isn't busy", id)
			}
			time.Sleep(1500 * time.Millisecond)
			if w := tile(s, id); w.Busy || !w.On {
				t.Errorf("%+v", w)
			}
		}
		if wrong.Load() != 0 {
			t.Errorf("%d switches were ready with their old state", wrong.Load())
		}
		s.Stop()
	})
}
