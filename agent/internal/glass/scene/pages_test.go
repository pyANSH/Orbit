// SPDX-License-Identifier: GPL-3.0-or-later

package scene_test

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene/demo"
)

var (
	screens  = []core.Screen{{W: 1536, H: 864, Scale: 1.25}, {W: 1920, H: 1080, Scale: 1}, {W: 1280, H: 720, Scale: 1}, {W: 2560, H: 1440, Scale: 1}}
	switches = []string{"wifi", "bluetooth", "focus", "coding", "airplane", "night", "energy", "hotspot", "project", "cast", "accessibility", "shot", "mic", "lock"}
	// holders are the panels with the switches.
	holders = map[core.Style][]string{
		core.Float: {core.PanelStatus, core.PanelActions, core.PanelHub},
		core.Bar:   {core.PanelActions, core.PanelHub},
		core.Rail:  {core.PanelSide, core.PanelActions, core.PanelHub},
		core.Hub:   {core.PanelHub, core.PanelActions},
	}
)

// reach says why the pointer can't get at a node; "" when it can, at once or after its lists were scrolled.
func reach(f core.Frame, sc core.Screen, surface, id string) string {
	why := "it isn't there"
	for _, s := range f.Surfaces {
		if s.ID != surface {
			continue
		}
		// view is what is left of the screen for what is inside; free that the lists around can bring any part of it there.
		var walk func(n *core.Node, x, y float64, view core.Rect, free bool)
		walk = func(n *core.Node, x, y float64, view core.Rect, free bool) {
			r := core.Rect{X: x + n.R.X, Y: y + n.R.Y, W: n.R.W, H: n.R.H}
			if n.ID == id {
				seen := cut(r, view)
				switch {
				case n.Click == nil && n.Toggle == "" && !n.Tip:
					why = "it takes no pointer"
				case r.W < 36 || r.H < 36:
					why = fmt.Sprintf("it is %.0f x %.0f", r.W, r.H)
				case seen.W < 36 || !free && seen.H < 36 || view.H < 36:
					why = fmt.Sprintf("%.0f is outside %.0f", r, view)
				default:
					why = ""
				}
				return
			}
			if n.Scroll || n.Clip {
				view, free = cut(r, view), free || n.Scroll
			}
			for _, k := range n.Kids {
				walk(k, r.X, r.Y, view, free)
			}
		}
		walk(s.Root, s.R.X, s.R.Y, core.Rect{W: sc.W, H: sc.H}, false)
	}
	return why
}

// signed says whether each list that holds a switch and has more below cuts something off, so that one sees it.
func signed(f core.Frame) string {
	for _, s := range f.Surfaces {
		for _, l := range spots(s) {
			if !l.n.Scroll {
				continue
			}
			end, holds, cuts := 0.0, false, false
			for _, p := range spots(core.Surface{ID: s.ID, Root: &core.Node{ID: "x", R: core.Rect{W: l.r.W, H: l.r.H}, Kids: []*core.Node{l.n}}}) {
				if !strings.Contains(p.path, l.n.ID+">") || p.n == l.n {
					continue
				}
				y := p.r.Y - l.n.R.Y
				end = math.Max(end, y+p.r.H)
				holds = holds || strings.HasPrefix(p.n.ID, "sw:") && !strings.Contains(p.n.ID, "/")
				cuts = cuts || (p.n.Mat != core.None || p.n.Kind != core.Box) && y < l.r.H-8 && y+p.r.H > l.r.H+8
			}
			if holds && end > l.r.H+1 && !cuts {
				return fmt.Sprintf("%s ends between two rows, and there is more below", l.n.ID)
			}
		}
	}
	return ""
}

// Every switch can be got at, on every screen, in every style: at once, or in a list that shows that it goes on. That is so too with
// what is missing on this PC, and with what nobody said anything about.
func TestEveryTileReachable(t *testing.T) {
	missing := demo.State(now)
	missing.Switches = slices.Clone(missing.Switches)
	for i := range missing.Switches {
		missing.Switches[i].Missing, missing.Switches[i].Line = true, "Not in this PC"
	}
	silent := demo.State(now)
	silent.Switches = nil
	asks := demo.State(now)
	for i := range 6 {
		asks.Cards = append(asks.Cards, core.Card{ID: fmt.Sprint("ask", i), Title: "A question", Text: "Yes?", Buttons: []core.Button{{ID: "y", Label: "Yes"}}})
	}
	bare := demo.State(now)
	bare.Notices, bare.Media, bare.Cards = nil, nil, nil
	states := map[string]core.State{"3 notifications": demo.State(now), "none": bare, "40": full(), "cards": asks, "all missing": missing, "nothing said": silent}
	for _, sc := range screens {
		for s, all := range holders {
			for _, r := range core.Rests() {
				for _, open := range all {
					for what, st := range states {
						for _, cal := range []bool{false, true} {
							name := fmt.Sprintf("%s, %s, %.0fx%.0f, %s, %s, month %v", s, r, sc.W, sc.H, open, what, cal)
							f := rests(s, r, sc, st, core.UI{Open: []string{open}, Calendar: cal})
							for _, id := range switches {
								if why := reach(f, sc, open, "sw:"+id); why != "" {
									t.Fatalf("%s: %s: %s", name, id, why)
								}
							}
							if why := signed(f); why != "" {
								t.Errorf("%s: %s", name, why)
							}
							targets := []string{"sound/page"}
							if what != "all missing" && what != "nothing said" {
								targets = append(targets, "sw:wifi/page", "sw:bluetooth/page")
							}
							for _, id := range targets {
								if why := reach(f, sc, open, id); why != "" {
									t.Errorf("%s: %s: %s", name, id, why)
								}
							}
							// On a page: the way back, its switch, and the way to Windows' own.
							for page, sw := range map[string]string{core.PageWifi: "sw:wifi", core.PageBluetooth: "sw:bluetooth", core.PageSound: ""} {
								f := rests(s, r, sc, st, core.UI{Open: []string{open}, Page: page, Calendar: cal})
								for _, id := range []string{"page/back", "page/more", sw} {
									if id == "" {
										continue
									}
									if why := reach(f, sc, open, id); why != "" {
										t.Errorf("%s: page %s: %s: %s", name, page, id, why)
									}
								}
							}
						}
					}
				}
			}
		}
	}
	// On the usual screen the panel of quick actions has all of them in sight, each with its name.
	for _, sc := range screens[:2] {
		for _, s := range styles {
			st := demo.State(now)
			f := build(s, sc, st, core.UI{Open: []string{core.PanelActions}})
			for _, sw := range st.Switches {
				if p := find(t, f, core.PanelActions, "sw:"+sw.ID); !inside(p.r, p.seen) {
					t.Errorf("%s, %.0f: %s is cut off", s, sc.H, sw.ID)
				}
				if n := find(t, f, core.PanelActions, "sw:"+sw.ID+"/t"); n.n.Text != nameOf(sw) || n.n.Size < 11.5 {
					t.Errorf("%s: %s is called %q in %.1f", s, sw.ID, n.n.Text, n.n.Size)
				}
				_, mark := lookup(f, "sw:"+sw.ID+"/go")
				if mark != sw.Opens {
					t.Errorf("%s: %s opens Windows' page: %v, and the mark says %v", s, sw.ID, sw.Opens, mark)
				}
			}
		}
	}
}

func lookup(f core.Frame, id string) (spot, bool) {
	all := everything(f)
	if i := slices.IndexFunc(all, func(p spot) bool { return p.n.ID == id }); i >= 0 {
		return all[i], true
	}
	return spot{}, false
}

// A panel that opens for a key is never dropped for another that is open already.
func TestNewestPanelShows(t *testing.T) {
	for _, sc := range screens {
		for s := range panels {
			for _, was := range append(slices.Clone(panels[s]), more[s]...) {
				for _, p := range more[s] {
					if was == p || was == core.PanelHub {
						continue
					}
					if f := build(s, sc, demo.State(now), core.UI{Open: []string{was, p}, FlyApp: "code"}); !has(f, p) {
						t.Errorf("%s at %.0f: %s doesn't come while %s is open", s, sc.W, p, was)
					}
				}
			}
		}
	}
}

// A switch that is busy says so before what it was, and one that is missing says why, wherever it is.
func TestSwitchSaysSo(t *testing.T) {
	st := demo.State(now)
	st.Switches = slices.Clone(st.Switches)
	st.Switches[1].Busy, st.Switches[1].Line = true, "Off"
	st.Switches[0].Missing, st.Switches[0].Busy, st.Switches[0].Line = true, true, "No Wi-Fi in this PC"
	f := build(core.Float, mock, st, core.UI{Open: []string{core.PanelActions}})
	if got := find(t, f, core.PanelActions, "sw:bluetooth/s").n.Text; got != "One moment" {
		t.Errorf("busy: %q", got)
	}
	if got := find(t, f, core.PanelActions, "sw:wifi/s").n.Text; got != "No Wi-Fi in this PC" {
		t.Errorf("missing: %q", got)
	}
}

func TestMissingPillSaysWhy(t *testing.T) {
	st := demo.State(now)
	st.Switches = slices.Clone(st.Switches)
	st.Switches[0].Missing, st.Switches[0].Line = true, "No Wi-Fi in this PC"
	ui := core.UI{Open: []string{core.PanelHub}}
	f := build(core.Hub, mock, st, ui)
	pill, pills := find(t, f, "hub", "sw:wifi"), find(t, f, "hub", "pills")
	if !pill.n.Tip || pill.n.Click != nil {
		t.Errorf("the pointer: %+v", pill.n)
	}
	why := find(t, f, "hub", "pills/why")
	if !strings.Contains(why.n.Text, "No Wi-Fi in this PC") || !inside(why.r, pills.r) || !inside(why.r, find(t, f, "hub", "hub/left").r) {
		t.Errorf("%q at %.0f, the pills have %.0f", why.n.Text, why.r, pills.r)
	}
	ui.Hover = "sw:wifi"
	if tip := find(t, build(core.Hub, mock, st, ui), "hub", "tip/t").n.Text; tip != "Wi-Fi · No Wi-Fi in this PC" {
		t.Errorf("pointed at it says %q", tip)
	}
	check(t, "a missing pill", core.Hub, mock, st, ui)
}

func TestPages(t *testing.T) {
	st := demo.State(now)
	for s, all := range holders {
		for _, open := range all {
			at := func(page string, st core.State) core.Frame {
				ui := core.UI{Open: []string{open}, Page: page}
				check(t, fmt.Sprintf("%s, %s, page %q", s, open, page), s, mock, st, ui)
				return build(s, mock, st, ui)
			}
			does := func(f core.Frame, id string, want core.Action) {
				t.Helper()
				if n := find(t, f, open, id).n; n.Click == nil || *n.Click != want {
					t.Errorf("%s, %s: %s does %+v, want %+v", s, open, id, n.Click, want)
				}
			}
			f := at("", st)
			does(f, "sw:wifi/page", core.Action{Kind: "page", ID: core.PageWifi})
			does(f, "sw:bluetooth/page", core.Action{Kind: "page", ID: core.PageBluetooth})
			does(f, "sound/page", core.Action{Kind: "page", ID: core.PageSound})

			f = at(core.PageWifi, st)
			if _, ok := lookup(f, "sw:energy"); ok {
				t.Errorf("%s, %s: the switches stand beside the page", s, open)
			}
			does(f, "page/back", core.Action{Kind: "page"})
			does(f, "net:net1/b0", core.Action{Kind: "wifi", ID: "net1", Arg: "disconnect"})
			does(f, "net:net2", core.Action{Kind: "wifi", ID: "net2", Arg: "connect"})
			does(f, "net:net3", core.Action{Kind: "wifiMore"}) // open, but not known
			does(f, "net:net4", core.Action{Kind: "wifiMore"}) // the shell never asks for a password
			does(f, "page/more", core.Action{Kind: "wifiMore"})
			if find(t, f, open, "net:net1").n.Click != nil || !says(f, "Connected") || !says(f, "Known") {
				t.Errorf("%s, %s: the connected network", s, open)
			}
			if _, ok := lookup(f, "net:net3/lock"); ok || find(t, f, open, "net:net4/lock").n.Icon != "lock" {
				t.Errorf("%s, %s: the locks", s, open)
			}
			lit := 0
			for i := range 4 {
				if find(t, f, open, fmt.Sprint("net:net4/i/", i)).n.Color == 0 {
					lit++
				}
			}
			if lit != 2 {
				t.Errorf("%s, %s: %d bars, not 2", s, open, lit)
			}

			f = at(core.PageBluetooth, st)
			does(f, "bt:bt3", core.Action{Kind: "btDevice", ID: "bt3"})
			does(f, "page/more", core.Action{Kind: "btMore"})
			if !says(f, "Connected · 72%") || !says(f, "Paired") {
				t.Errorf("%s, %s: the devices' states", s, open)
			}
			f = at(core.PageSound, st)
			does(f, "out:out2", core.Action{Kind: "output", ID: "out2"})
			does(f, "page/more", core.Action{Kind: "soundMore"})
			if n := find(t, f, open, "out:out1").n; n.Click != nil || find(t, f, open, "out:out1/on").n.Icon != "check" {
				t.Errorf("%s, %s: the output in use: %+v", s, open, n)
			}
			if find(t, f, open, "sl:volume").n.Drag != "volume" {
				t.Errorf("%s, %s: no volume", s, open)
			}
			if f := at("nonsense", st); !reflect.DeepEqual(f, at("", st)) {
				t.Errorf("%s, %s: an unknown page isn't the switches", s, open)
			}
		}
	}
	// What a page says without a list, or with only a part of one.
	off := func(id int, s core.Switch) []core.Switch {
		all := slices.Clone(st.Switches)
		all[id] = s
		return all
	}
	unread := func(id string) core.Switch {
		return core.Switch{ID: id, Label: id, Line: "Opens Windows settings", Opens: true, Page: id}
	}
	net := st.Wifi.Nets[:1]
	for _, c := range []struct {
		page, want string
		change     func(*core.State)
	}{
		{core.PageWifi, "Looking for networks.", func(s *core.State) { s.Wifi = core.WifiList{} }},
		{core.PageWifi, "Looking for networks.", func(s *core.State) { s.Wifi = core.WifiList{OK: true, Scanning: true} }},
		{core.PageWifi, "Looking for more networks.", func(s *core.State) { s.Wifi = core.WifiList{OK: true, Scanning: true, Nets: net} }},
		{core.PageWifi, "No network is in range.", func(s *core.State) { s.Wifi = core.WifiList{OK: true} }},
		{core.PageWifi, "Windows keeps them back.", func(s *core.State) { s.Wifi = core.WifiList{Why: "Windows keeps them back."} }},
		{core.PageWifi, "Only this one.", func(s *core.State) { s.Wifi = core.WifiList{OK: true, Nets: net, Why: "Only this one."} }},
		{core.PageWifi, "Wi-Fi is off.", func(s *core.State) {
			s.Wifi, s.Switches = core.WifiList{}, off(0, core.Switch{ID: "wifi", Label: "Wi-Fi"})
		}},
		{core.PageWifi, "No Wi-Fi here", func(s *core.State) {
			s.Switches = off(0, core.Switch{ID: "wifi", Label: "Wi-Fi", Missing: true, Line: "No Wi-Fi here"})
		}},
		{core.PageWifi, "One moment", func(s *core.State) {
			s.Wifi = core.WifiList{OK: true, Nets: []core.WifiNet{{ID: "a", Name: "A", Known: true, Busy: true}}}
		}},
		{core.PageWifi, "Hidden network", func(s *core.State) { s.Wifi = core.WifiList{OK: true, Nets: []core.WifiNet{{ID: "a"}}} }},
		// A radio that Windows said nothing about isn't off: the page says what is known.
		{core.PageWifi, "Windows doesn't answer.", func(s *core.State) {
			s.Wifi, s.Switches = core.WifiList{Why: "Windows doesn't answer."}, off(0, unread("wifi"))
		}},
		{core.PageWifi, "Only with your location.", func(s *core.State) {
			s.Wifi, s.Switches = core.WifiList{Why: "Only with your location."}, off(0, unread("wifi"))
		}},
		{core.PageWifi, "Looking for networks.", func(s *core.State) {
			s.Wifi, s.Switches = core.WifiList{OK: true, Scanning: true}, off(0, unread("wifi"))
		}},
		{core.PageWifi, "Looking for networks.", func(s *core.State) { s.Wifi, s.Switches = core.WifiList{}, off(0, unread("wifi")) }},
		{core.PageWifi, "Not shown.", func(s *core.State) {
			s.Wifi, s.Switches = core.WifiList{Why: "Not shown."}, off(0, core.Switch{ID: "wifi", Label: "Wi-Fi"})
		}},
		{core.PageBluetooth, "No paired device was found.", func(s *core.State) { s.Bluetooth, s.Switches = nil, off(1, unread("bluetooth")) }},
		{core.PageBluetooth, "Looking for devices.", func(s *core.State) { s.Bluetooth, s.BluetoothTold = nil, core.Told{} }},
		{core.PageBluetooth, "Looking for devices.", func(s *core.State) {
			s.Bluetooth, s.BluetoothTold, s.Switches = nil, core.Told{}, off(1, unread("bluetooth"))
		}},
		{core.PageBluetooth, "Windows doesn't answer.", func(s *core.State) {
			s.Bluetooth, s.BluetoothTold, s.Switches = nil, core.Told{Why: "Windows doesn't answer."}, off(1, unread("bluetooth"))
		}},
		{core.PageBluetooth, "Not shown.", func(s *core.State) {
			s.Bluetooth, s.BluetoothTold, s.Switches = nil, core.Told{Why: "Not shown."}, off(1, core.Switch{ID: "bluetooth", Label: "Bluetooth"})
		}},
		{core.PageSound, "Looking for sound outputs.", func(s *core.State) { s.Outputs, s.OutputsTold = nil, core.Told{} }},
		{core.PageSound, "Windows doesn't answer.", func(s *core.State) { s.Outputs, s.OutputsTold = nil, core.Told{Why: "Windows doesn't answer."} }},
		{core.PageBluetooth, "No paired device was found.", func(s *core.State) { s.Bluetooth = nil }},
		{core.PageBluetooth, "Bluetooth is off.", func(s *core.State) {
			s.Bluetooth, s.Switches = nil, off(1, core.Switch{ID: "bluetooth", Label: "Bluetooth"})
		}},
		{core.PageSound, "No sound output was found.", func(s *core.State) { s.Outputs = nil }},
	} {
		s := st
		c.change(&s)
		ui := core.UI{Open: []string{core.PanelActions}, Page: c.page}
		f := build(core.Float, mock, s, ui)
		for _, no := range []string{"is off.", "No paired device", "No sound output"} { // only when that is what it has to say
			if says(f, no) && !strings.Contains(c.want, no) {
				t.Errorf("%s says %q beside %q", c.page, no, c.want)
			}
		}
		if !says(f, c.want) {
			t.Errorf("%s doesn't say %q", c.page, c.want)
		} else if why := reach(f, mock, core.PanelActions, "page/more"); why != "" {
			t.Errorf("%s, %q: the way to Windows: %s", c.page, c.want, why)
		}
		check(t, c.want, core.Float, mock, s, ui)
	}
}

// month reads the calendar off a frame: its name, the 42 days, and which of them is marked as today.
func month(t *testing.T, f core.Frame) (name string, days []spot, today int) {
	t.Helper()
	today = -1
	var mark *spot
	for _, p := range everything(f) {
		p := p
		switch {
		case p.n.ID == "cal/name/t":
			name = p.n.Text
		case p.n.ID == "cal/today":
			mark = &p
		case strings.HasPrefix(p.n.ID, "cal/d"):
			days = append(days, p)
		}
	}
	if len(days) != 42 {
		t.Fatalf("%q has %d days", name, len(days))
	}
	for i, d := range days {
		if mark != nil && inside(d.r, mark.r) {
			today = i
		}
	}
	return name, days, today
}

func TestCalendarMonth(t *testing.T) {
	firsts, lengths := map[time.Weekday]bool{}, map[int]bool{}
	var frame core.Rect
	for _, from := range []time.Time{time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC), time.Date(2028, 1, 31, 0, 0, 0, 0, time.FixedZone("far", 14*3600)), time.Date(2000, 2, 29, 12, 0, 0, 0, time.UTC)} {
		for off := -26; off <= 26; off++ {
			st := demo.State(from)
			f := build(core.Float, mock, st, core.UI{Open: []string{core.PanelNews}, Month: off})
			name, days, today := month(t, f)
			// What the month has to be, counted without the calendar's own arithmetic.
			y, m := from.Year(), int(from.Month())-1+off
			for m < 0 {
				y, m = y-1, m+12
			}
			y, m = y+m/12, m%12
			long := []int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[m]
			if m == 1 && (y%4 == 0 && y%100 != 0 || y%400 == 0) {
				long = 29
			}
			if want := fmt.Sprintf("%s %d", time.Month(m+1), y); name != want {
				t.Fatalf("%d months from %s: %q, want %q", off, from.Format("2 Jan 2006"), name, want)
			}
			first := slices.IndexFunc(days, func(p spot) bool { return p.n.Text == "1" })
			for i := range long {
				if first < 0 || first > 6 || days[first+i].n.Text != fmt.Sprint(i+1) {
					t.Fatalf("%s: the days from %d on are wrong", name, first)
				}
			}
			if days[first+long].n.Text != "1" {
				t.Errorf("%s is longer than %d days", name, long)
			}
			wd := time.Date(y, time.Month(m+1), 1, 0, 0, 0, 0, time.UTC).Weekday()
			if (int(wd)+6)%7 != first {
				t.Errorf("%s starts in column %d, but on a %s", name, first, wd)
			}
			firsts[wd], lengths[long] = true, true
			if want := first + from.Day() - 1; off == 0 && today != want {
				t.Errorf("%s: today is at %d, want %d", name, today, want)
			}
			if today >= 0 && days[today].n.Text != fmt.Sprint(from.Day()) {
				t.Errorf("%s: %s is marked as today", name, days[today].n.Text)
			}
			if r := find(t, f, "news", "cal").r; frame.H == 0 {
				frame = r
			} else if r != frame {
				t.Errorf("%s: the month jumps from %.0f to %.0f", name, frame, r)
			}
		}
	}
	if len(firsts) != 7 || len(lengths) != 4 {
		t.Errorf("only seen: first days %v, lengths %v", firsts, lengths)
	}
	// Its buttons, and where the clock unfolds it.
	f := build(core.Hub, mock, demo.State(now), core.UI{Open: []string{core.PanelNews}})
	for id, v := range map[string]float64{"cal/back": -1, "cal/next": 1, "cal/name": 0} {
		if n := find(t, f, "news", id).n; n.Click == nil || *n.Click != (core.Action{Kind: "month", Value: v}) {
			t.Errorf("%s does %+v", id, n.Click)
		}
	}
	if find(t, f, "news", "cal/w0").n.Text != "Mon" || find(t, f, "news", "cal/w6").n.Text != "Sun" {
		t.Error("the weeks don't start on Monday")
	}
	for _, c := range []struct {
		style       core.Style
		panel, when string
	}{{core.Float, core.PanelStatus, "news/now"}, {core.Bar, core.PanelIsland, "isl/now"}, {core.Rail, core.PanelSide, "side/when"}, {core.Hub, core.PanelHub, "hub/when"}} {
		for _, sc := range append(slices.Clone(screens), core.Screen{W: 960, H: 540, Scale: 2}) {
			for _, page := range pages {
				ui := core.UI{Open: []string{c.panel}, Page: page}
				if _, ok := lookup(build(c.style, sc, demo.State(now), ui), "cal"); ok {
					t.Errorf("%s: the month is there unasked", c.style)
				}
				ui.Calendar = true
				f := build(c.style, sc, demo.State(now), ui)
				if n := find(t, f, c.panel, c.when).n; n.Click == nil || *n.Click != (core.Action{Kind: "calendar"}) {
					t.Errorf("%s: the clock does %+v", c.style, n.Click)
				}
				month(t, f)
				check(t, fmt.Sprintf("%s, %.0f, page %q, with the month", c.style, sc.H, page), c.style, sc, demo.State(now), ui)
			}
		}
	}
}

func digits(f core.Frame) map[string]string {
	out := map[string]string{}
	for _, p := range everything(f) {
		if id, ok := strings.CutSuffix(p.n.ID, "/num/n"); ok {
			out[id] = p.n.Text
		}
	}
	return out
}

func TestNumbersOnDock(t *testing.T) {
	for _, sc := range screens {
		for _, s := range styles {
			for _, r := range core.Rests() {
				name := fmt.Sprintf("%s, %s, %.0f", s, r, sc.W)
				st := many(13)
				if n := digits(rests(s, r, sc, st, core.UI{Called: true, Open: []string{core.PanelDock}})); len(n) != 0 {
					t.Errorf("%s: numbers without the key: %v", name, n)
				}
				f := rests(s, r, sc, st, core.UI{Numbers: true})
				row := map[core.Style]string{core.Rail: "rail", core.Bar: "bar"}[s]
				if row == "" {
					row = "dock"
				}
				if !has(f, row) || has(f, "notch") && len(find(t, f, "notch", "notch").n.Kids) > 0 {
					t.Fatalf("%s: no %s", name, row)
				}
				got := digits(f)
				for i := range 13 {
					id := fmt.Sprint("app:", i)
					_, there := lookup(f, id)
					want := ""
					if there && i < 10 {
						want = fmt.Sprint((i + 1) % 10)
					}
					if got[id] != want {
						t.Errorf("%s: %s has %q, want %q", name, id, got[id], want)
					}
				}
				if got["app:0"] != "1" || got["app:4"] != "5" {
					t.Errorf("%s: %v", name, got)
				}
				check(t, name, s, sc, st, core.UI{Numbers: true})
			}
		}
	}
	// The Start button is first and the first pinned app right after it, in every dock.
	for s, ui := range map[core.Style]core.UI{core.Float: {Called: true}, core.Bar: {Open: []string{core.PanelDock}}, core.Rail: {Called: true}, core.Hub: {Numbers: true}} {
		row, first := "dock", "orb"
		switch s {
		case core.Rail:
			row = "rail"
		case core.Bar:
			row, first = "bar", "bar/start"
		}
		var ids []string
		for _, k := range find(t, build(s, mock, demo.State(now), ui), row, row).n.Kids {
			if k.Click != nil || k.Toggle != "" {
				ids = append(ids, k.ID)
			}
		}
		if len(ids) < 9 || ids[0] != first || ids[1] != "app:files" || ids[2] != "app:web" {
			t.Errorf("%s: %v", s, ids)
		}
	}
}

// The numbers are those of core.DockApps, which the keys count in, whatever the order of State.Apps and however many fit.
func TestNumbersFollowDockApps(t *testing.T) {
	for n := range 40 {
		st := demo.State(now)
		st.Apps = nil
		for i := range n {
			st.Apps = append(st.Apps, core.App{ID: fmt.Sprint("a", i), Name: "App", Pinned: i%3 == 1, Running: i%4 != 0, Active: i == n-1})
		}
		want := map[string]string{}
		for i, a := range core.DockApps(st) {
			if i < 10 {
				want[a.ID] = fmt.Sprint((i + 1) % 10)
			}
		}
		for _, s := range styles {
			for _, ui := range []core.UI{{Numbers: true}, {Numbers: true, Open: []string{core.PanelHub}}} {
				got := digits(build(s, mock, st, ui))
				for id, d := range got {
					app := id[strings.Index(id, ":")+1:]
					if want[app] != d {
						t.Fatalf("%d apps, %s: %s has %s, the key for it is %q", n, s, app, d, want[app])
					}
				}
				if (len(got) == 0) != (len(want) == 0) {
					t.Errorf("%d apps, %s, %v: %d numbers", n, s, ui.Open, len(got))
				}
			}
		}
	}
}

func TestOverviewInEveryStyle(t *testing.T) {
	st := demo.State(now)
	hub := func(f core.Frame) core.Surface {
		return f.Surfaces[slices.IndexFunc(f.Surfaces, func(s core.Surface) bool { return s.ID == "hub" })]
	}
	want := hub(build(core.Hub, mock, st, core.UI{Open: []string{core.PanelHub}}))
	for _, s := range styles {
		for _, r := range core.Rests() {
			ui := core.UI{Open: []string{core.PanelHub}}
			f := rests(s, r, mock, st, ui)
			if len(f.Surfaces) != 2 || f.Surfaces[0].ID != "veil" || f.Surfaces[0].R != (core.Rect{W: mock.W, H: mock.H}) {
				t.Fatalf("%s, %s: %d surfaces", s, r, len(f.Surfaces))
			}
			got := hub(f)
			if got.R != want.R || !got.Focus || !reflect.DeepEqual(got.Root, want.Root) || got.Order <= f.Surfaces[0].Order {
				t.Errorf("%s, %s: it isn't style D's", s, r)
			}
			if got.From.Empty() || !inside(got.From, f.Surfaces[0].R) {
				t.Errorf("%s: it comes out of %.0f", s, got.From)
			}
			ui.Hidden = true
			if f := rests(s, r, mock, st, ui); len(f.Surfaces) != 0 {
				t.Errorf("%s, %s: hidden, and there", s, r)
			}
		}
	}
}

func TestTrayPanel(t *testing.T) {
	st := demo.State(now)
	arrow := map[core.Style]core.UI{core.Float: {Called: true}, core.Bar: {Called: true}, core.Rail: {Called: true}, core.Hub: {Open: []string{core.PanelHub}}}
	for _, s := range styles {
		for _, sc := range screens {
			n := 0
			for _, p := range everything(build(s, sc, st, arrow[s])) {
				if p.n.Toggle == core.PanelTray && p.r.W >= 36 && p.r.H >= 36 && inside(p.r, p.seen) {
					n++
				}
			}
			if n != 1 {
				t.Errorf("%s, %.0f: %d arrows to the other programs", s, sc.W, n)
			}
		}
		opens := [][]string{{core.PanelTray}, {core.PanelHub, core.PanelTray}}
		for i, open := range opens {
			in := []string{core.PanelTray, "hub"}[i]
			ui := core.UI{Open: open}
			f := build(s, mock, st, ui)
			for _, it := range st.Tray {
				n := find(t, f, in, "tray:"+it.ID)
				if n.n.Click == nil || *n.n.Click != (core.Action{Kind: "tray", ID: it.ID}) {
					t.Errorf("%s: %s does %+v", s, it.ID, n.n.Click)
				}
				tip := find(t, build(s, mock, st, core.UI{Open: open, Hover: "tray:" + it.ID}), in, "tip/t").n.Text
				if !strings.Contains(tip, it.Name) || strings.Contains(tip, "Its menu is in the Windows taskbar") == it.CanMenu {
					t.Errorf("%s: %s can show its menu: %v, and its tip says %q", s, it.ID, it.CanMenu, tip)
				}
			}
			if says(f, "Voice chat") {
				t.Errorf("%s: a name without the pointer", s)
			}
			ui.Hover = "tray:tray4"
			if f := build(s, mock, st, ui); !says(f, "Voice chat") {
				t.Errorf("%s: the pointer on it and no name", s)
			}
			check(t, string(s)+", the other programs", s, mock, st, ui)
			// The way to the real taskbar is always there.
			for what, c := range map[string]struct {
				items []core.TrayItem
				why   string
			}{"some": {st.Tray, ""}, "none": {nil, ""}, "none, and why": {nil, "Windows does not show them to other programs."}, "40": {full().Tray, "Some are missing. " + strings.Repeat("It is long. ", 20)}} {
				odd := st
				odd.Tray, odd.TrayWhy = c.items, c.why
				for _, sc := range screens {
					f := build(s, sc, odd, core.UI{Open: open})
					n := find(t, f, in, "others/bar")
					if !n.n.Peek || n.n.Click == nil || n.n.Click.Kind != "peekTaskbar" || reach(f, sc, in, "others/bar") != "" || !inside(n.r, n.seen) {
						t.Errorf("%s, %s: the taskbar's button: %+v at %.0f", s, what, n.n, n.r)
					}
					if len(c.items) > 0 { // then it is the tip of the way to the taskbar
						f = build(s, sc, odd, core.UI{Open: open, Hover: "others/bar"})
						check(t, fmt.Sprintf("%s, %s, %.0f, the reason", s, what, sc.H), s, sc, odd, core.UI{Open: open, Hover: "others/bar"})
					}
					if c.why != "" && !says(f, c.why[:16]) {
						t.Errorf("%s, %s: it doesn't say why", s, what)
					}
					check(t, fmt.Sprintf("%s, %s, %.0f", s, what, sc.H), s, sc, odd, core.UI{Open: open})
				}
			}
		}
	}
}

func TestPanelNews(t *testing.T) {
	for _, s := range []core.Style{core.Float, core.Hub} {
		for _, sc := range append(slices.Clone(screens), core.Screen{W: 960, H: 540, Scale: 2}, core.Screen{W: 960, H: 480, Scale: 2}) {
			for what, st := range map[string]core.State{"3": demo.State(now), "40": full()} {
				name := fmt.Sprintf("%s, %.0f, %s", s, sc.H, what)
				ui := core.UI{Open: []string{core.PanelNews}}
				f := build(s, sc, st, ui)
				check(t, name, s, sc, st, ui)
				day, list := find(t, f, "news", "news/now"), find(t, f, "news", "notices")
				cal, open := lookup(f, "cal")
				if open != (sc.H >= 540) {
					t.Errorf("%s: the month is open: %v", name, open)
				}
				if open && (cal.r.Y < day.r.Y+day.r.H || list.r.Y < cal.r.Y+cal.r.H || day.n.Click != nil) {
					t.Errorf("%s: time %.0f, month %.0f, notifications %.0f", name, day.r, cal.r, list.r)
				}
				if !open {
					if day.n.Click == nil || day.n.Click.Kind != "calendar" {
						t.Errorf("%s: nothing opens the month", name)
					}
					ui.Calendar = true
					check(t, name, s, sc, st, ui)
					month(t, build(s, sc, st, ui))
				}
				if list.seen.H < 60 || !says(f, "9:41") || !says(f, "Sunday 27 December") {
					t.Errorf("%s: the notifications have %.0f", name, list.seen)
				}
				if a := find(t, f, "news", "clear").n.Click; a == nil || a.Kind != "clearNotices" {
					t.Errorf("%s: nothing clears them", name)
				}
			}
		}
	}
}

func TestSay(t *testing.T) {
	const what = "Windows did not allow it."
	for _, sc := range screens {
		for _, s := range styles {
			for _, r := range core.Rests() {
				for _, open := range [][]string{nil, panels[s], {core.PanelHub}} {
					name := fmt.Sprintf("%s, %s, %.0f, %v", s, r, sc.W, open)
					f := rests(s, r, sc, demo.State(now), core.UI{Open: open, Say: what})
					i := slices.IndexFunc(f.Surfaces, func(x core.Surface) bool { return x.ID == "say" })
					if i < 0 || !says(f, what) {
						t.Fatalf("%s: it isn't said", name)
					}
					say := f.Surfaces[i]
					if say.Root.Mat != core.DarkGlass || say.Focus || say.R != say.From || !inside(say.R, core.Rect{W: sc.W, H: sc.H}) {
						t.Errorf("%s: %+v", name, say)
					}
					for _, o := range f.Surfaces {
						if o.ID != "say" && o.Order >= say.Order {
							t.Errorf("%s: %s is over it", name, o.ID)
						}
					}
					near := map[core.Style]bool{core.Float: say.R.Y > sc.H-150, core.Hub: say.R.Y > sc.H-150, core.Bar: say.R.Y < 100, core.Rail: say.R.X < 100}
					if !near[s] {
						t.Errorf("%s: it is far from the style, at %.0f", name, say.R)
					}
				}
				if has(rests(s, r, sc, demo.State(now), core.UI{}), "say") || has(rests(s, r, sc, demo.State(now), core.UI{Say: what, Hidden: true}), "say") {
					t.Errorf("%s, %s: a line without anything to say, or while hidden", s, r)
				}
			}
		}
	}
	long := strings.Repeat("A line that is far too long. ", 40)
	for _, s := range styles {
		check(t, "a long line", s, core.Screen{W: 960, H: 540, Scale: 2}, demo.State(now), core.UI{Say: long})
	}
}

// Style B's tabs reach from one side of the screen to the other, whatever is open and wherever the pointer brought them in. Only where they
// stand over maximised windows all the time they leave their three buttons free.
func TestBarFullWidth(t *testing.T) {
	var sizes []core.Screen
	for _, px := range [][2]float64{{1280, 720}, {1366, 768}, {1920, 1080}, {2560, 1440}, {3840, 2160}, {3440, 1440}, {1080, 1920}} {
		for _, k := range []float64{1, 1.25, 1.5, 1.75, 2, 2.5} {
			if px[0]/k >= 960 && px[1]/k >= 540 {
				sizes = append(sizes, core.Screen{W: px[0] / k, H: px[1] / k, Scale: k})
			}
		}
	}
	all := append(slices.Clone(panels[core.Bar]), core.PanelTray)
	opens := [][]string{nil, all}
	for _, p := range all {
		opens = append(opens, []string{p})
	}
	for _, sc := range sizes {
		for _, r := range core.Rests() {
			end := sc.W - 14
			if (r == core.RestSmall || r == core.RestAlways) && sc.W >= 1200 {
				end = sc.W - 150
			}
			for what, st := range map[string]core.State{"demo": demo.State(now), "full": full(), "nothing": {Now: now}} {
				for _, open := range opens {
					for _, at := range []core.Point{{}, {X: 20, Y: 20}, {X: sc.W / 2, Y: 20}, {X: end - 10, Y: 20}} {
						for _, ui := range []core.UI{{Called: true}, {Called: true, Numbers: true, Say: "x"}, {Called: true, Page: core.PageWifi, Calendar: true}} {
							ui.Open, ui.At = open, at
							f := rests(core.Bar, r, sc, st, ui)
							bar, tray, isl := find(t, f, "bar", "bar").r, find(t, f, "tray", "tray").r, find(t, f, "island", "isl").r
							if math.Abs(bar.X-14) > 0.01 || math.Abs(tray.X+tray.W-end) > 0.01 || bar.Y != 0 || tray.Y != 0 || isl.Y != 0 {
								t.Fatalf("%.0fx%.0f at %.2f, %s, %s, %v: the tabs are %.1f, %.1f and %.1f, to %.1f", sc.W, sc.H, sc.Scale, r, what, open, bar, isl, tray, end)
							}
							if bell := find(t, f, "tray", "bell").r; bell.X+bell.W < end-10 {
								t.Fatalf("%.0f: what is in it ends at %.0f of %.0f", sc.W, bell.X+bell.W, end)
							}
							if open == nil && math.Abs(isl.X+isl.W/2-sc.W/2) > 0.01 {
								t.Fatalf("%.0f: the island is at %.1f, not in the middle", sc.W, isl)
							}
						}
					}
				}
			}
		}
	}
}

// An app that asks for attention: a longer mark in its own colour in the dock, and at rest the end of the notch or the bead, but not
// in Focus.
func TestFlash(t *testing.T) {
	st := demo.State(now)
	calm := demo.State(now)
	calm.Apps[4].Flash = false
	for s, ui := range map[core.Style]core.UI{core.Float: {Called: true}, core.Bar: {Open: []string{core.PanelDock}}, core.Rail: {Called: true}, core.Hub: {Numbers: true}} {
		f, g := build(s, mock, st, ui), build(s, mock, calm, ui)
		on, _ := lookup(f, "app:music/m")
		off, _ := lookup(g, "app:music/m")
		front, _ := lookup(f, "app:code/m")
		if long := func(p spot) float64 { return math.Max(p.r.W, p.r.H) }; long(on) <= long(front) || long(on) <= long(off) || on.n.Color == off.n.Color {
			t.Errorf("%s: the mark is %.0f, else %.0f", s, on.r, off.r)
		}
		mark := map[bool]string{true: "bead", false: "notch"}[s == core.Hub]
		f, g = build(s, mock, st, core.UI{}), build(s, mock, calm, core.UI{})
		m, ok := lookup(f, mark+"/flash")
		if whole := find(t, f, mark, mark+"/o"); !ok || !inside(m.r, whole.r) || m.r == whole.r {
			t.Errorf("%s: at rest the mark is %.0f in %.0f", s, m.r, whole.r)
		}
		quiet := st
		quiet.Quiet = true
		for _, f := range []core.Frame{g, build(s, mock, quiet, core.UI{})} {
			if _, ok := lookup(f, mark+"/flash"); ok {
				t.Errorf("%s: it flashes for nothing, or in Focus", s)
			}
		}
	}
	// The dot where there is no line: the hub and the launcher.
	for s, open := range map[core.Style]string{core.Hub: core.PanelHub, core.Float: core.PanelLauncher} {
		if _, ok := lookup(build(s, mock, st, core.UI{Open: []string{open}}), "pin:music/m"); !ok {
			t.Errorf("%s: no mark", open)
		}
	}
}

// An app chosen from a list comes to the front and is never put away; the dock's click and a number may do that.
func TestAppsShowFromLists(t *testing.T) {
	st := demo.State(now)
	for _, c := range []struct {
		style core.Style
		open  string
		id    string
		arg   string
	}{{core.Float, core.PanelLauncher, "pin:web", "show"}, {core.Hub, core.PanelHub, "pin:web", "show"}, {core.Bar, core.PanelDock, "app:web", ""}, {core.Rail, core.PanelLauncher, "app:web", ""}} {
		p, ok := lookup(build(c.style, mock, st, core.UI{Open: []string{c.open}}), c.id)
		if !ok || *p.n.Click != (core.Action{Kind: "app", ID: "web", Arg: c.arg}) {
			t.Errorf("%s, %s: %+v", c.open, c.id, p.n.Click)
		}
	}
}
