// SPDX-License-Identifier: GPL-3.0-or-later

package scene_test

import (
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
)

var (
	now    = time.Date(2026, 12, 27, 9, 41, 0, 0, time.UTC)
	mock   = core.Screen{W: 1440, H: 810, Scale: 1}
	styles = []core.Style{core.Float, core.Bar, core.Rail, core.Hub}
	panels = map[core.Style][]string{
		core.Float: {core.PanelLauncher, core.PanelStatus},
		core.Bar:   {core.PanelLauncher, core.PanelIsland, core.PanelActions, core.PanelDock},
		core.Rail:  {core.PanelLauncher, core.PanelSide, core.PanelFly},
		core.Hub:   {core.PanelHub},
	}
	// more are the panels a key opens, or an arrow: some stand where the others do.
	more = map[core.Style][]string{
		core.Float: {core.PanelNews, core.PanelActions, core.PanelTray, core.PanelHub},
		core.Bar:   {core.PanelTray, core.PanelHub},
		core.Rail:  {core.PanelActions, core.PanelTray, core.PanelHub},
		core.Hub:   {core.PanelNews, core.PanelActions, core.PanelTray},
	}
	pages = []string{"", core.PageWifi, core.PageBluetooth, core.PageSound}
)

func build(s core.Style, sc core.Screen, st core.State, ui core.UI) core.Frame {
	return scene.Build(core.Settings{Style: s, TakeKeys: true}, sc, st, ui)
}

// spot is a node with its place on the screen and what its scrolling and clipping parents leave of it.
type spot struct {
	n       *core.Node
	surface string
	r, seen core.Rect
	opacity float64
	path    string // the IDs from the root down to it
}

func cut(a, b core.Rect) core.Rect {
	x, y := math.Max(a.X, b.X), math.Max(a.Y, b.Y)
	return core.Rect{X: x, Y: y, W: math.Max(0, math.Min(a.X+a.W, b.X+b.W)-x), H: math.Max(0, math.Min(a.Y+a.H, b.Y+b.H)-y)}
}

func spots(s core.Surface) (out []spot) {
	var walk func(n *core.Node, x, y float64, seen core.Rect, opacity float64, path string)
	walk = func(n *core.Node, x, y float64, seen core.Rect, opacity float64, path string) {
		path += n.ID + ">"
		r := core.Rect{X: x + n.R.X, Y: y + n.R.Y, W: n.R.W, H: n.R.H}
		if n.Opacity != 0 {
			opacity *= n.Opacity
		}
		out = append(out, spot{n, s.ID, r, cut(r, seen), opacity, path})
		if n.Scroll || n.Clip {
			seen = cut(r, seen)
		}
		for _, k := range n.Kids {
			walk(k, r.X, r.Y, seen, opacity, path)
		}
	}
	walk(s.Root, s.R.X, s.R.Y, core.Rect{X: -1e6, Y: -1e6, W: 2e6, H: 2e6}, 1, "")
	return out
}

func everything(f core.Frame) (out []spot) {
	for _, s := range f.Surfaces {
		out = append(out, spots(s)...)
	}
	return out
}

func find(t *testing.T, f core.Frame, surface, id string) spot {
	t.Helper()
	for _, s := range everything(f) {
		if s.surface == surface && s.n.ID == id {
			return s
		}
	}
	t.Fatalf("no node %q in surface %q", id, surface)
	return spot{}
}

func has(f core.Frame, surface string) bool {
	return slices.ContainsFunc(f.Surfaces, func(s core.Surface) bool { return s.ID == surface })
}

func says(f core.Frame, what string) bool {
	return slices.ContainsFunc(everything(f), func(s spot) bool { return strings.Contains(s.n.Text, what) })
}

// The numbers are the mockups', measured in a browser at 1440 x 810. How wide a text is differs a little.
// Where the shell has more than they had, the numbers are those with it: the smaller switches have names and are ten (89 px
// higher), the date stands over A's notifications and in B's island (48 px), every dock starts with the Start button, and there is an
// arrow to the other programs' icons (33 px of A's capsule, 44 of the rail and of the hub's search). B's three tabs and the calm quick
// actions, which all styles have, are those of round5.html, at their full size.
func TestMockupRects(t *testing.T) {
	full := demo.State(now)
	bars := demo.State(now) // style B's mockup has ten apps in its dock
	bars.Apps[8].Pinned, bars.Apps[10].Pinned = true, true
	seven := demo.State(now) // style C's has seven
	seven.Apps[7].Pinned = false
	hub := demo.State(now) // style D's has four windows and nine apps
	hub.Windows, hub.Apps = hub.Windows[:4], hub.Apps[:9]

	type want struct {
		surface, id string
		x, y, w, h  float64
	}
	for _, c := range []struct {
		name  string
		style core.Style
		st    core.State
		open  []string
		want  []want
	}{
		{"A resting", core.Float, full, nil, []want{
			{"search", "capsule", 24, 734, 250, 52}, {"search", "capsule/i", 42, 751, 18, 18}, {"search", "capsule/k", 225, 750, 35, 20},
			{"dock", "dock", 414.8, 728, 610.5, 64}, {"dock", "orb", 426.8, 738, 44, 44}, {"dock", "app:files", 491.8, 738, 44, 44},
			{"dock", "app:code", 653.8, 738, 44, 44}, {"dock", "app:notes", 869.8, 738, 44, 44}, {"dock", "mini", 934.8, 738, 78.5, 44},
			{"dock", "mini/eq", 987.8, 752, 19.5, 16}, {"tray", "tray", 1146, 734, 270, 52}, {"tray", "tray/net", 1197, 751.5, 17, 17},
			{"tray", "tray/bat", 1255, 754, 25, 12}, {"tray", "bell", 1372, 742, 36, 36},
		}},
		{"A open", core.Float, full, []string{"launcher", "status"}, []want{
			{"launcher", "launcher", 24, 179.3, 400, 542.8}, {"launcher", "search", 38, 193.3, 372, 44},
			{"launcher", "pin:files/t", 60.5, 281, 48, 48}, {"launcher", "pin:orbit/t", 339.5, 444.5, 48, 48},
			{"launcher", "rec:design", 38, 556, 372, 44}, {"launcher", "rec:deck", 38, 664, 372, 44},
			{"status", "n:ask", 1036, 60, 380, 94.5}, {"status", "n:ask/b0/o", 1098, 115.5, 67, 27}, {"status", "n:deploy", 1036, 164.5, 380, 60},
			{"status", "n:review", 1036, 234.5, 380, 60}, {"status", "actions", 1036, 234, 380, 488},
			{"status", "sw:wifi", 1050, 248, 172, 60}, {"status", "sw:coding", 1230, 316, 172, 60},
			{"status", "sw:airplane", 1050, 386, 67.2, 77}, {"status", "sw:night/o", 1131.8, 386, 46, 46}, {"status", "sw:lock", 1334.8, 467, 67.2, 77},
			{"status", "sl:bright", 1084, 554, 236, 36}, {"status", "sl:volume", 1084, 590, 236, 36}, {"status", "media", 1050, 636, 352, 72},
			{"status", "media/art", 1060, 646, 52, 52}, {"status", "media/next/i", 1368, 663, 18, 18},
		}},
		{"B resting", core.Bar, full, nil, []want{
			{"bar", "bar", 14, 0, 338, 40}, {"bar", "orb", 26, 7, 26, 26}, {"bar", "app:files/t", 62, 7, 26, 26}, {"bar", "app:code/m", 177, 35, 12, 3},
			{"island", "isl", 580, 0, 280, 40}, {"island", "isl/art", 592, 9, 22, 22}, {"island", "isl/eq", 828.5, 12, 19.5, 16},
			{"tray", "bell/o", 1388, 6, 28, 28}, {"tray", "bar/bat", 1238, 14, 25, 12}, {"tray", "tray", 1136, 0, 290, 40},
		}},
		{"B open", core.Bar, bars, []string{"island", "actions", "dock"}, []want{
			{"island", "isl", 490, 0, 460, 180}, {"island", "isl/media/art", 504, 14, 64, 64}, {"island", "card:agent/o", 504, 138, 153, 28},
			{"island", "n:ask", 490, 190, 460, 94.5}, {"island", "n:review", 490, 364.5, 460, 60}, {"actions", "actions", 1066, 48, 360, 488},
			{"actions", "sw:bluetooth", 1250, 62, 162, 60}, {"actions", "sw:bluetooth/o", 1262, 74, 36, 36}, {"bar", "bar", 14, 0, 410, 40}, {"bar", "app:set/t", 386, 7, 26, 26},
		}},
		{"C resting", core.Rail, seven, nil, []want{
			{"rail", "rail", 12, 88, 64, 632}, {"rail", "orb", 22, 98, 44, 44}, {"rail", "app:files", 22, 163, 44, 44},
			{"rail", "app:mail", 22, 487, 44, 44}, {"rail", "bell", 26, 596, 36, 36}, {"rail", "rail/bat", 31.5, 669, 25, 12},
		}},
		{"C open", core.Rail, seven, []string{"side", "fly"}, []want{
			{"fly", "fly", 90, 278, 296, 147.8}, {"fly", "w:1", 102, 312.8, 130, 101}, {"fly", "w:5/p", 244, 312.8, 130, 76},
			{"side", "side", 1048, 12, 380, 786}, {"side", "side/when", 1064, 30, 348, 62.3}, {"side", "dev:phone", 1064, 103.3, 169, 52.5},
			{"side", "dev:mac", 1243, 103.3, 169, 52.5}, {"side", "media", 1064, 166.8, 348, 72}, {"side", "sw:airplane", 1064, 388.8, 66.4, 77},
		}},
		{"D resting", core.Hub, hub, nil, []want{
			{"bead", "bead/o", 660, 797, 120, 6}, {"toast", "toast", 469, 740, 502, 46},
		}},
		{"D open", core.Hub, hub, []string{"hub"}, []want{
			{"hub", "hub", 280, 110, 880, 590}, {"hub", "search", 302, 132, 722, 50}, {"hub", "w:1", 302, 227.8, 246, 137},
			{"hub", "w:2/p", 560, 227.8, 246, 112}, {"hub", "w:4", 560, 376.8, 246, 137}, {"hub", "pin:files", 304, 555.5, 44, 44},
			{"hub", "pin:photos", 760, 555.5, 44, 44}, {"hub", "sw:night", 889.2, 198, 59.2, 77}, {"hub", "sl:bright", 860, 366, 196, 36},
			{"hub", "media", 826, 448, 312, 72}, // one line of text where the mockup breaks it in two
			{"hub", "n:ask", 826, 559.8, 312, 110.8},
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := build(c.style, mock, c.st, core.UI{Called: true, Open: c.open, FlyApp: "code"})
			for _, w := range c.want {
				off := 3.0
				if w.id == "bar/bat" || w.id == "card:agent/o" { // beside or around several texts
					off = 6
				}
				got := find(t, f, w.surface, w.id).r
				if math.Abs(got.X-w.x) > off || math.Abs(got.Y-w.y) > 1 || math.Abs(got.W-w.w) > off || math.Abs(got.H-w.h) > 1 {
					t.Errorf("%s: %.1f, the mockup has %.1f", w.id, got, core.Rect{X: w.x, Y: w.y, W: w.w, H: w.h})
				}
			}
		})
	}
}

func TestFrame(t *testing.T) {
	st := demo.State(now)
	for _, s := range core.Styles() {
		f := build(s, mock, st, core.UI{Called: true})
		if s == core.Off && (len(f.Surfaces) > 0 || len(f.HotEdges) > 0) {
			t.Error("Off shows something")
		}
		f = build(s, mock, st, core.UI{Hidden: true, Called: true, Open: panels[s]})
		if len(f.Surfaces) > 0 {
			t.Errorf("%s: hidden, but still there", s)
		}
		if s != core.Off && len(f.HotEdges) == 0 {
			t.Errorf("%s: no edge brings it back", s)
		}
	}
	edges := func(s core.Style, r core.Rest, ui core.UI) (out []string) {
		for _, e := range scene.Build(core.Settings{Style: s, Rest: r}, mock, st, ui).HotEdges {
			out = append(out, e.Edge+":"+e.Panel)
		}
		return out
	}
	for _, ui := range []core.UI{{}, {Called: true}, {Hidden: true}} { // the same whatever shows: a pointer resting there stays on it
		if got := [][]string{edges(core.Float, "", ui), edges(core.Bar, "", ui), edges(core.Rail, "", ui), edges(core.Hub, "", ui)}; !reflect.DeepEqual(got,
			[][]string{{"bottom:"}, {"top:"}, {"right:side", "left:"}, {"bottom:hub"}}) {
			t.Errorf("hot edges: %v", got)
		}
	}
	if got := edges(core.Float, core.RestAlways, core.UI{}); got != nil {
		t.Errorf("it always stands there, and still has %v", got)
	}
}

// At rest styles A to C are a notch and nothing else, or what the setting says; brought in they are whole.
func TestNotch(t *testing.T) {
	whole := map[core.Style][]string{core.Float: {"search", "tray", "dock"}, core.Bar: {"bar", "tray", "island"}, core.Rail: {"rail"}}
	at := map[core.Style]core.Rect{core.Float: {X: 660, Y: 802, W: 120, H: 5}, core.Bar: {X: 660, W: 120, H: 6}, core.Rail: {X: 3, Y: 345, W: 5, H: 120}}
	names := func(f core.Frame) (out []string) {
		for _, s := range f.Surfaces {
			out = append(out, s.ID)
		}
		return out
	}
	for s, all := range whole {
		for _, c := range []struct {
			what    string
			rest    core.Rest
			ui      core.UI
			covered bool
			away    bool
		}{
			{"at rest", "", core.UI{}, false, true},
			{"at rest", core.RestNotch, core.UI{}, true, true},
			{"called", core.RestNotch, core.UI{Called: true}, true, false},
			{"its launcher is open", core.RestNotch, core.UI{Open: []string{core.PanelLauncher}}, true, false},
			{"nothing covers it", core.RestClear, core.UI{}, false, false},
			{"a window covers it", core.RestClear, core.UI{}, true, true},
			{"called over the window", core.RestClear, core.UI{Called: true}, true, false},
			{"always there", core.RestAlways, core.UI{}, true, false},
			{"small and called", core.RestSmall, core.UI{Called: true}, true, false},
		} {
			st := demo.State(now)
			st.Covered = c.covered
			f := scene.Build(core.Settings{Style: s, Rest: c.rest}, mock, st, c.ui)
			got := slices.DeleteFunc(names(f), func(id string) bool { return id == "notch" || id == "launcher" })
			if want := map[bool][]string{true: nil, false: all}[c.away]; !slices.Equal(got, want) && len(got)+len(want) > 0 {
				t.Errorf("%s, %s %q: %v, want %v", s, c.what, c.rest, got, want)
			}
			if f.Place.Empty() {
				t.Errorf("%s: nobody knows where it stands", s)
			}
			for _, su := range f.Surfaces {
				if c.what != "its launcher is open" && !inside(su.R, f.Place) {
					t.Errorf("%s: %s %.0f stands outside %.0f", s, su.ID, su.R, f.Place)
				}
			}
			if c.rest == core.RestAlways || c.rest == core.RestSmall {
				if has(f, "notch") {
					t.Errorf("%s: a notch beside the whole style", s)
				}
				continue
			}
			n := find(t, f, "notch", "notch")
			if !n.n.Call || n.r.W > 120 || n.r.H > 120 || math.Min(n.r.W, n.r.H) != 8 {
				t.Errorf("%s: what takes the pointer is %.0f", s, n.r)
			}
			bead := len(n.n.Kids) > 0
			if bead != c.away {
				t.Errorf("%s, %s: the notch is drawn: %v", s, c.what, bead)
			}
			if bead {
				if o := find(t, f, "notch", "notch/o"); o.r != at[s] || o.n.Mat != map[bool]core.Mat{true: core.Island, false: core.Bead}[s == core.Bar] || o.n.Hang != (s == core.Bar) || !inside(o.r, n.r) {
					t.Errorf("%s: the notch is at %.0f, want %.0f", s, o.r, at[s])
				}
			}
		}
	}
	// What comes from an edge of its own comes alone. Style B's apps are in its left tab, which comes with the others.
	for s, want := range map[core.Style][]string{core.Bar: {"notch", "bar", "tray", "island"}, core.Rail: {"notch", core.PanelSide}} {
		p := map[core.Style]string{core.Bar: core.PanelDock, core.Rail: core.PanelSide}[s]
		if f := build(s, mock, demo.State(now), core.UI{Open: []string{p}}); !slices.Equal(names(f), want) {
			t.Errorf("%s with its %s: %v", s, p, names(f))
		}
	}
}

// Style B has the island: its notch says that someone is listened to, or that a question waits.
func TestNotchCue(t *testing.T) {
	color := func(s core.Style, cards ...core.Card) uint32 {
		st := demo.State(now)
		st.Cards = cards
		for _, p := range everything(build(s, mock, st, core.UI{})) {
			if p.n.ID == "notch/cue" {
				return p.n.Color
			}
		}
		return 0
	}
	ask, live := core.Card{ID: "q", Buttons: []core.Button{{ID: "a"}}}, core.Card{ID: "steady", Live: true}
	none, blue, green := color(core.Bar, core.Card{ID: "x"}), color(core.Bar, ask), color(core.Bar, ask, live)
	if none != 0 || blue == 0 || green == 0 || blue == green {
		t.Errorf("%x %x %x", none, blue, green)
	}
	if color(core.Float, live) != 0 {
		t.Error("the island shows it itself beside style A")
	}
}

func TestBarDock(t *testing.T) {
	st := demo.State(now)
	for _, r := range core.Rests() {
		for _, ui := range []core.UI{{}, {Called: true}, {Open: []string{core.PanelDock}}, {Numbers: true}, {Open: []string{core.PanelHub}, Numbers: true}} {
			f := scene.Build(core.Settings{Style: core.Bar, Rest: r}, mock, st, ui)
			if has(f, "dock") || has(f, "handle") || slices.ContainsFunc(f.HotEdges, func(e core.Edge) bool { return e.Edge != "top" }) {
				t.Errorf("%s, %+v: something of it is still at the bottom", r, ui)
			}
			if _, ok := lookup(f, "app:files"); (ui.Numbers || ui.IsOpen(core.PanelDock)) && !ui.IsOpen(core.PanelHub) && !ok {
				t.Errorf("%s, %+v: the apps don't come", r, ui)
			}
		}
	}
}

// The island shows media, else the newest card, else the date.
func TestIsland(t *testing.T) {
	st := demo.State(now)
	first := func() string {
		var out []string
		for _, s := range everything(build(core.Bar, mock, st, core.UI{Called: true})) {
			if s.surface == "island" && s.n.Text != "" {
				out = append(out, s.n.Text)
			}
		}
		return strings.Join(out, "|")
	}
	if got := first(); got != "Slow Tide|Lumen" {
		t.Error(got)
	}
	st.Media = nil
	if got := first(); got != "Claude Code|working" {
		t.Error(got)
	}
	st.Cards = nil
	if got := first(); got != "Sunday 27 December" {
		t.Error(got)
	}
}

func TestSecretCard(t *testing.T) {
	st := demo.State(now)
	st.Media = nil
	st.Cards = []core.Card{{ID: "a", Title: "Bank", Text: "code 4711", Secret: true}, {ID: "b", Title: "Mail", Text: "pin 0815", Secret: true, Buttons: []core.Button{{ID: "ok", Label: "Copy"}}}}
	open := []string{"island"}
	for _, ui := range []core.UI{{}, {Called: true}, {Open: open}, {Open: open, Hover: "card:abc"}} {
		if f := build(core.Bar, mock, st, ui); says(f, "4711") || says(f, "0815") {
			t.Errorf("%+v: the secret shows", ui)
		}
	}
	if f := build(core.Bar, mock, st, core.UI{Open: open, Hover: "card:a"}); !says(f, "4711") || says(f, "0815") {
		t.Error("pointing at one card shows that one only")
	}
	if f := build(core.Bar, mock, st, core.UI{Open: open, Hover: "card:b/b0"}); !says(f, "0815") {
		t.Error("pointing at its button hides the card again")
	}
}

func TestToast(t *testing.T) {
	st := demo.State(now)
	st.Now = now.Add(2 * time.Second)
	f := build(core.Hub, mock, st, core.UI{})
	if !has(f, "toast") || !f.Next.Equal(now.Add(scene.ToastFor)) {
		t.Fatalf("no toast, or it wouldn't go: next %v", f.Next)
	}
	st.Now = now.Add(scene.ToastFor)
	if has(build(core.Hub, mock, st, core.UI{}), "toast") {
		t.Error("it stays")
	}
	if f := build(core.Hub, mock, st, core.UI{Hover: "toast"}); !has(f, "toast") || f.Next.IsZero() {
		t.Error("it goes while the pointer is on it")
	}
	st.Now = now
	st.Quiet = true
	if has(build(core.Hub, mock, st, core.UI{}), "toast") {
		t.Error("a toast while Quiet")
	}
	st.Quiet = false
	st.Notices = st.Notices[1:] // Windows shows its own banners
	st.Notices[0].At = now
	if has(build(core.Hub, mock, st, core.UI{}), "toast") {
		t.Error("a toast for one of Windows' notifications")
	}
	if f := build(core.Hub, mock, demo.State(now), core.UI{Open: []string{"hub"}}); has(f, "toast") || has(f, "bead") {
		t.Error("the hub is open: no toast, no bead")
	}
}

// Style D at rest leaves the window below its last rows: only the bead that is drawn notices the pointer, and it is no
// button, with a toast over it or without.
func TestBeadTakesNoRoom(t *testing.T) {
	for _, quiet := range []bool{true, false} {
		st := demo.State(now)
		st.Quiet = quiet
		f := build(core.Hub, mock, st, core.UI{})
		if has(f, "toast") == quiet {
			t.Fatalf("quiet %v: the toast is there: %v", quiet, !quiet)
		}
		n, drawn := find(t, f, "bead", "bead"), find(t, f, "bead", "bead/o")
		if n.r != drawn.r || drawn.n.Mat != core.Bead {
			t.Errorf("quiet %v: the pointer is taken at %.0f, the bead is drawn at %.0f", quiet, n.r, drawn.r)
		}
		if !n.n.Call || n.n.Toggle != "" || n.n.Click != nil {
			t.Errorf("quiet %v: the bead keeps clicks for itself", quiet)
		}
	}
}

func TestSaysWhatIsMissing(t *testing.T) {
	st := demo.State(now)
	st.Notices, st.Media, st.Battery, st.Bright = nil, nil, nil, core.Level{}
	st.Switches = append([]core.Switch(nil), st.Switches...)
	st.Switches[1].Missing, st.Switches[1].Line = true, "No Bluetooth radio"
	st.Switches[5].Missing, st.Switches[5].Line = true, "This screen can't"
	for _, s := range styles {
		f := build(s, mock, st, core.UI{Open: panels[s]})
		for _, w := range []string{"No notifications", "This screen has no brightness control", "This screen can't"} {
			if !says(f, w) {
				t.Errorf("%s doesn't say %q", s, w)
			}
		}
		for _, n := range everything(f) {
			if (n.n.ID == "sw:bluetooth" || n.n.ID == "sw:night") && n.n.Click != nil {
				t.Errorf("%s: %s is missing but can be clicked", s, n.n.ID)
			}
			if n.n.Drag == "bright" {
				t.Errorf("%s: a brightness slider without brightness", s)
			}
		}
	}
	if !says(build(core.Float, mock, st, core.UI{Open: []string{"status"}}), "No Bluetooth radio") {
		t.Error("the reason isn't on the tile")
	}
	st.Switches = append(st.Switches, core.Switch{ID: scene.AccessSwitch, Missing: true})
	for _, s := range styles {
		f := build(s, mock, st, core.UI{Open: panels[s]})
		rows := 0
		for _, n := range everything(f) {
			if n.n.Click != nil && *n.n.Click == (core.Action{Kind: "switch", ID: scene.AccessSwitch, Value: 1}) {
				rows++
			}
		}
		if rows != 1 || says(f, "No notifications") {
			t.Errorf("%s: %d rows for the missing access", s, rows)
		}
	}
	st.Switches = nil
	st.Apps, st.Windows, st.Devices, st.Recent, st.Cards = nil, nil, nil, nil, nil
	for _, s := range styles {
		check(t, string(s)+" with nothing", s, mock, st, core.UI{Open: panels[s]})
	}
	if !says(build(core.Hub, mock, st, core.UI{Open: []string{"hub"}}), "No open windows") {
		t.Error("the hub doesn't say that no window is open")
	}
}

func TestSwitchActions(t *testing.T) {
	st := demo.State(now)
	st.Switches = append([]core.Switch(nil), st.Switches...)
	st.Switches[2].Opens, st.Switches[2].On = true, true
	f := build(core.Float, mock, st, core.UI{Open: []string{"status"}})
	for id, v := range map[string]float64{"wifi": 0, "focus": 1, "coding": 1, "night": 0, "lock": 1} {
		if a := find(t, f, "status", "sw:"+id).n.Click; a == nil || *a != (core.Action{Kind: "switch", ID: id, Value: v}) {
			t.Errorf("%s: %+v", id, a)
		}
	}
}

func TestSearch(t *testing.T) {
	st := demo.State(now)
	st.Results = []core.Result{{ID: "r1", Icon: "code", Title: "Code", Line: "App"}, {ID: "r2", Icon: "nonsense", Title: "deck.go"}}
	for s, surface := range map[core.Style]string{core.Float: "launcher", core.Bar: "launcher", core.Rail: "launcher", core.Hub: "hub"} {
		ui := core.UI{Open: []string{surface}, Query: "de  ck", Sel: 1}
		f := build(s, mock, st, ui)
		for id, want := range map[string]core.Action{"res:r1": {Kind: "result", ID: "r1"}, "res:r2": {Kind: "result", ID: "r2"}, "ask": {Kind: "ask", Arg: "de  ck"}} {
			if n := find(t, f, surface, id).n; n.Click == nil || *n.Click != want {
				t.Errorf("%s %s: %+v", s, id, n.Click)
			}
		}
		if find(t, f, surface, "res:r1").n.Pick != 1 || find(t, f, surface, "res:r2").n.Mat != core.Solid || find(t, f, surface, "res:r1").n.Mat == core.Solid {
			t.Errorf("%s: the selection isn't the second result", s)
		}
		// Without a question Enter must not start the first app by accident.
		ui.Query, ui.Sel = "", 0
		for _, n := range everything(build(s, mock, st, ui)) {
			if n.n.Pick == 1 {
				t.Errorf("%s: %s is selected from the start", s, n.n.ID)
			}
		}
	}
	long := strings.Repeat("слово ", 30) + "END"
	if !says(build(core.Float, mock, st, core.UI{Open: []string{"launcher"}, Query: long}), "END") {
		t.Error("the end of a long question isn't in sight")
	}
}

func TestHubSelection(t *testing.T) {
	st := demo.State(now)
	f := build(core.Hub, mock, st, core.UI{Open: []string{"hub"}})
	var picks []int
	for _, s := range everything(f) {
		if s.n.Click != nil && s.n.Click.Kind == "window" {
			picks = append(picks, s.n.Pick)
		}
	}
	if len(picks) != len(st.Windows) || !slices.IsSorted(picks) {
		t.Fatalf("windows in the keyboard order: %v", picks)
	}
	f = build(core.Hub, mock, st, core.UI{Open: []string{"hub"}, Sel: picks[1] - 1})
	marked := 0
	for _, s := range everything(f) {
		if strings.HasSuffix(s.n.ID, "/sel") {
			marked++
			if s.n.ID != "w:2/sel" {
				t.Errorf("%s is marked", s.n.ID)
			}
		}
	}
	if marked != 1 {
		t.Errorf("%d marks", marked)
	}
}

// Many apps: the icons shrink, then the rest is behind one entry, and the app in front is never left out.
func TestDockOverflow(t *testing.T) {
	size := func(n int, sc core.Screen) (icon float64, shown int, more bool) {
		st := demo.State(now)
		st.Apps = nil
		for i := range n {
			st.Apps = append(st.Apps, core.App{ID: fmt.Sprint(i), Name: "App", Running: true, Active: i == n-1})
		}
		front := false
		for _, s := range everything(build(core.Float, sc, st, core.UI{Called: true})) {
			if s.surface == "dock" && s.n.Click != nil && s.n.Click.Kind == "app" {
				icon = s.r.W
				shown++
				front = front || s.n.Click.ID == fmt.Sprint(n-1)
			}
			more = more || s.n.ID == "more" && s.n.Toggle == core.PanelLauncher
		}
		if !front {
			t.Errorf("%d apps: the one in front is left out", n)
		}
		return icon, shown, more
	}
	if s, n, more := size(8, mock); s != 44 || n != 8 || more {
		t.Error(s, n, more)
	}
	if s, n, more := size(14, mock); s >= 44 || s < 36 || n != 14 || more {
		t.Error(s, n, more)
	}
	if s, n, more := size(30, mock); s != 36 || n >= 30 || !more {
		t.Error(s, n, more)
	}
	if s, n, more := size(30, core.Screen{W: 3440, H: 1440, Scale: 1}); s != 44 || n != 30 || more {
		t.Error(s, n, more)
	}
}

func TestDismiss(t *testing.T) {
	f := build(core.Float, mock, demo.State(now), core.UI{Open: []string{"status"}, Hover: "n:deploy"})
	if a := find(t, f, "status", "n:deploy/away").n.Click; *a != (core.Action{Kind: "notice", ID: "deploy", Arg: "dismiss"}) {
		t.Errorf("%+v", a)
	}
}

// ---- what holds for every frame ------------------------------------------------------------------------

var kinds = map[string]bool{"app": true, "window": true, "closeWindow": true, "media": true, "switch": true, "notice": true,
	"noticeButton": true, "clearNotices": true, "card": true, "result": true, "recent": true, "ask": true, "calendar": true,
	"page": true, "month": true, "wifi": true, "wifiMore": true, "btDevice": true, "btMore": true, "output": true, "soundMore": true, "tray": true, "peekTaskbar": true}

// whole are the actions without an ID.
var whole = map[string]bool{"clearNotices": true, "calendar": true, "ask": true, "page": true, "month": true, "wifiMore": true, "btMore": true, "soundMore": true, "peekTaskbar": true}

// least is how small a target may be: another program's icon is as small as in Windows' own overflow.
func least(n *core.Node) float64 {
	if n.Click != nil && n.Click.Kind == "tray" {
		return 34
	}
	return 36
}

func inside(in, out core.Rect) bool {
	const e = 0.01
	return in.X >= out.X-e && in.Y >= out.Y-e && in.X+in.W <= out.X+out.W+e && in.Y+in.H <= out.Y+out.H+e
}

func check(t *testing.T, name string, s core.Style, sc core.Screen, st core.State, ui core.UI) {
	t.Helper()
	f := build(s, sc, st, ui)
	screen := core.Rect{W: sc.W, H: sc.H}
	for i, a := range f.Surfaces {
		if a.ID == "veil" || a.ID == "say" && inside(a.R, screen) { // the line stands over everything
			continue
		}
		if a.R.Empty() || !inside(a.R, screen) {
			t.Errorf("%s: %s leaves the screen: %.1f", name, a.ID, a.R)
		}
		if a.Root.R != (core.Rect{W: a.R.W, H: a.R.H}) {
			t.Errorf("%s: the root of %s isn't the surface", name, a.ID)
		}
		for _, b := range f.Surfaces[i+1:] {
			if a.ID == "notch" && b.ID == "island" && a.Order < b.Order { // the island hangs over the notch it came out of
				continue
			}
			if b.ID == "veil" || b.ID == "say" || a.ID == "bar" && b.ID == "island" && slices.Contains(ui.Open, core.PanelIsland) { // the open island may lie over the last apps
				continue
			}
			if o := cut(a.R, b.R); o.W > 0.01 && o.H > 0.01 {
				t.Errorf("%s: %s %.1f and %s %.1f overlap", name, a.ID, a.R, b.ID, b.R)
			}
		}
	}
	for _, su := range f.Surfaces {
		ids := map[string]bool{}
		var hot []spot
		for _, p := range spots(su) {
			n := p.n
			if n.ID == "" || ids[n.ID] {
				t.Errorf("%s: %s has no ID of its own: %q", name, su.ID, n.ID)
			}
			ids[n.ID] = true
			if math.IsNaN(p.r.X+p.r.Y+p.r.W+p.r.H) || p.r.W < 0 || p.r.H < 0 {
				t.Errorf("%s: %s is %.1f", name, n.ID, p.r)
			}
			if n.Kind == core.Icon && !core.HasIcon(n.Icon) {
				t.Errorf("%s: %s: no icon %q", name, n.ID, n.Icon)
			}
			if n.Toggle != "" && !slices.Contains([]string{"launcher", "status", "dock", "island", "actions", "side", "hub", core.PanelTray}, n.Toggle) {
				t.Errorf("%s: %s toggles %q", name, n.ID, n.Toggle)
			}
			if a := n.Click; a != nil {
				if !kinds[a.Kind] || a.ID == "" && !whole[a.Kind] || a.Kind == "wifi" && a.Arg != "connect" && a.Arg != "disconnect" ||
					a.Kind == "media" && !slices.Contains([]string{"prev", "toggle", "next"}, a.ID) || a.Kind == "ask" && a.Arg == "" ||
					a.Kind == "noticeButton" && a.Arg == "" {
					t.Errorf("%s: %s does %+v", name, n.ID, *a)
				}
			}
			if (n.Click != nil || n.Toggle != "" || n.Drag != "" || n.Fly != "" || n.Tip || n.Peek) && (p.r.W < least(n) || p.r.H < least(n)) {
				t.Errorf("%s: %s is too small to hit: %.1f", name, n.ID, p.r)
			}
			if (n.Click != nil || n.Toggle != "" || n.Drag != "") && !p.seen.Empty() {
				for _, q := range hot { // a button may lie on the card it belongs to, never on another thing's
					if o := cut(p.seen, q.seen); o.W > 3 && o.H > 3 && !strings.HasPrefix(p.path, q.path) {
						t.Errorf("%s: %s %.1f lies on %s %.1f", name, n.ID, p.seen, q.n.ID, q.seen)
					}
				}
				hot = append(hot, p)
			}
			// Text stays in its surface, and what isn't in a list isn't cut.
			if n.Kind == core.Text && !p.seen.Empty() && !inside(p.seen, su.R) {
				t.Errorf("%s: %s (%q) %.1f leaves %s %.1f", name, n.ID, n.Text, p.seen, su.ID, su.R)
			}
		}
	}
	if t.Failed() {
		t.FailNow()
	}
}

func shuffled(r *rand.Rand) core.State {
	words := []string{"", "Mail", "长标题测试通知内容非常长", "Очень длинный заголовок", "مرحبا بالعالم", "हिन्दी पाठ", "👩‍👩‍👧 family", "a\nb\tc", "Wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww", "one two three four five six seven", "x"}
	say := func() string {
		s := ""
		for range r.Intn(6) {
			s += words[r.Intn(len(words))] + " "
		}
		return s
	}
	yes := func() bool { return r.Intn(2) == 0 }
	id := func(i int) string { // now and then one twice
		if r.Intn(20) == 0 {
			i = 0
		}
		return fmt.Sprint("id", i)
	}
	st := core.State{Now: now, Bright: core.Level{Value: r.Float64()*1.4 - 0.2, OK: yes()}, Volume: core.Level{Value: r.Float64(), OK: yes()},
		Net: core.Net{Kind: []string{"wifi", "ethernet", "", "odd"}[r.Intn(4)]}, Quiet: yes()}
	buttons := func() (out []core.Button) {
		for i := range r.Intn(8) {
			out = append(out, core.Button{ID: fmt.Sprint(i), Label: say(), Primary: i == 0})
		}
		return out
	}
	for i := range r.Intn(35) {
		st.Apps = append(st.Apps, core.App{ID: id(i), Name: say(), Pinned: yes(), Running: yes(), Active: i == 3, Badge: r.Intn(3) * r.Intn(150)})
	}
	for i := range r.Intn(16) {
		w := core.Window{HWND: uintptr(i + 1), App: fmt.Sprint("id", r.Intn(6)), Title: say(), Minimized: yes()}
		st.Windows = append(st.Windows, w)
		st.Active = 1
	}
	if yes() {
		st.Media = &core.Media{Title: say(), Artist: say(), Device: say(), Playing: yes(), PosMs: r.Int63n(300000), DurMs: r.Int63n(2) * 200000, At: now.Add(-time.Minute)}
	}
	if yes() {
		st.Battery = &core.Battery{Percent: r.Intn(140) - 20, Charging: yes()}
	}
	for i := range r.Intn(7) {
		st.Devices = append(st.Devices, core.Device{ID: id(i), Name: say(), Kind: []string{"phone", "?"}[r.Intn(2)], Line: say(), Online: yes(), Battery: r.Intn(102) - 1})
	}
	for i := range r.Intn(3) * r.Intn(30) {
		st.Notices = append(st.Notices, core.Notice{ID: id(i), Source: []string{"windows", "orbit"}[r.Intn(2)], App: say(), Title: say(), Text: say() + say(),
			At: now.Add(-time.Duration(r.Intn(10)) * time.Second), Buttons: buttons()})
	}
	for _, s := range []string{"wifi", "bluetooth", "focus", "coding", "airplane", "night", "energy", "hotspot", "project", "cast", "accessibility", "shot", "mic", "lock", scene.AccessSwitch} {
		if r.Intn(5) > 0 {
			st.Switches = append(st.Switches, core.Switch{ID: s, Label: "Switch " + s, Line: say(), On: yes(), Busy: r.Intn(4) == 0, Missing: r.Intn(4) == 0, Opens: r.Intn(4) == 0})
			if s == "wifi" || s == "bluetooth" {
				st.Switches[len(st.Switches)-1].Page = s
			}
		}
	}
	for i := range r.Intn(12) {
		c := core.Card{ID: id(i), Icon: []string{"phone", "", "zzz"}[r.Intn(3)], Title: say(), Text: say(), Live: yes(), Secret: yes()}
		if yes() {
			c.Buttons = buttons()
		}
		st.Cards = append(st.Cards, c)
	}
	for i := range r.Intn(12) {
		st.Recent = append(st.Recent, core.Recent{ID: id(i), Icon: "note", Title: say(), Line: say()})
		st.Results = append(st.Results, core.Result{ID: id(i), Icon: id(i), Title: say(), Line: say()})
	}
	for i := range st.Apps {
		st.Apps[i].Flash = r.Intn(6) == 0
	}
	st.Wifi = core.WifiList{OK: yes(), Scanning: yes(), Why: say()}
	for i := range r.Intn(3) * r.Intn(25) {
		st.Wifi.Nets = append(st.Wifi.Nets, core.WifiNet{ID: id(i), Name: say(), Bars: r.Intn(7) - 1, Secured: yes(), Known: yes(), Connected: i == 0, Busy: r.Intn(5) == 0})
	}
	st.BluetoothTold, st.OutputsTold = core.Told{OK: yes(), Why: say()}, core.Told{OK: yes(), Why: say()}
	for i := range r.Intn(9) {
		st.Bluetooth = append(st.Bluetooth, core.BTDevice{ID: id(i), Name: say(), Kind: []string{"mouse", "?"}[r.Intn(2)], Connected: yes(), Battery: r.Intn(130) - 1})
		st.Outputs = append(st.Outputs, core.Output{ID: id(i), Name: say(), Icon: []string{"headphones", ""}[r.Intn(2)], Default: i == 0})
	}
	for i := range r.Intn(3) * r.Intn(20) {
		st.Tray = append(st.Tray, core.TrayItem{ID: id(i), Name: say(), CanMenu: yes()})
	}
	if yes() {
		st.TrayWhy = say() + say()
	}
	return st
}

func TestManyStates(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	screens := []core.Screen{{W: 1280, H: 720}, {W: 1440, H: 810}, {W: 1366, H: 768}, {W: 1920, H: 1080}, {W: 3440, H: 1440}, {W: 5120, H: 1440}, {W: 1080, H: 1920}, {W: 960, H: 600}, {W: 960, H: 540}}
	for i := range 3000 {
		s := styles[i%4]
		sc := screens[r.Intn(len(screens))]
		sc.Scale = 1
		st := shuffled(r)
		ui := core.UI{Called: r.Intn(3) > 0}
		for _, j := range r.Perm(len(panels[s])) {
			if r.Intn(3) > 0 {
				ui.Open = append(ui.Open, panels[s][j])
			}
		}
		for _, p := range more[s] {
			if r.Intn(5) == 0 {
				ui.Open = append(ui.Open, p)
			}
		}
		ui.Page, ui.Calendar, ui.Month, ui.Numbers = pages[r.Intn(4)], r.Intn(3) == 0, r.Intn(40)-20, r.Intn(4) == 0
		if r.Intn(4) == 0 {
			ui.Say = "Windows refused it. " + strings.Repeat("Why, nobody knows. ", r.Intn(8))
		}
		ui.FlyApp, ui.Sel = fmt.Sprint("id", r.Intn(6)), r.Intn(5)
		if (s == core.Float || s == core.Bar) && r.Intn(5) == 0 { // alone: beside another panel it doesn't come
			ui.Open = []string{core.PanelFly}
		}
		if r.Intn(4) == 0 {
			ui.Query = "a query"
		}
		var hot []string
		for _, p := range everything(build(s, sc, st, ui)) {
			if p.n.Click != nil || p.n.Tip {
				hot = append(hot, p.n.ID)
			}
		}
		if len(hot) > 0 {
			ui.Hover = hot[r.Intn(len(hot))]
		}
		check(t, fmt.Sprintf("round %d, %s, %.0fx%.0f, %+v", i, s, sc.W, sc.H, ui), s, sc, st, ui)
	}
}

// On the screens people have, all panels of a style fit side by side: none has to wait for another.
func TestAllPanelsFit(t *testing.T) {
	for _, sc := range []core.Screen{{W: 1280, H: 720, Scale: 1}, mock, {W: 3440, H: 1440, Scale: 1}} {
		for s, want := range map[core.Style][]string{core.Float: {"launcher", "status"}, core.Bar: {"launcher", "island", "actions", "bar", "tray"}, core.Rail: {"side", "fly"}} {
			f := build(s, sc, demo.State(now), core.UI{Open: want, FlyApp: "code"})
			for _, p := range want {
				if !has(f, p) {
					t.Errorf("%s at %.0f: no %s", s, sc.W, p)
				}
			}
		}
	}
}

func TestSameTwice(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	for i := range 80 {
		st, s := shuffled(r), styles[i%4]
		ui := core.UI{Open: panels[s], FlyApp: "id1"}
		if a, b := build(s, mock, st, ui), build(s, mock, st, ui); !reflect.DeepEqual(a, b) {
			t.Fatalf("round %d: two builds of one state differ", i)
		}
	}
	// A notice that comes leaves the others the nodes they are.
	st := demo.State(now)
	ui := core.UI{Open: []string{"side"}}
	was := core.Flatten(find(t, build(core.Rail, mock, st, ui), "side", "side").n)
	st.Notices = append([]core.Notice{{ID: "fresh", Source: "windows", App: "mail", Title: "New", At: now}}, st.Notices...)
	_, gone := core.Diff(was, core.Flatten(find(t, build(core.Rail, mock, st, ui), "side", "side").n))
	for _, id := range gone {
		if strings.HasPrefix(id, "n:") {
			t.Errorf("%s was replaced", id)
		}
	}
}

// ---- contrast ------------------------------------------------------------------------------------------

type rgb [3]float64

func of(c uint32) rgb { return rgb{float64(c >> 16 & 255), float64(c >> 8 & 255), float64(c & 255)} }

func (b rgb) under(c uint32, opacity float64) rgb {
	a, f := float64(c>>24)/255*opacity, of(c)
	for i := range b {
		b[i] = b[i]*(1-a) + f[i]*a
	}
	return b
}

func (b rgb) light() float64 {
	for i := range b {
		if b[i] /= 255; b[i] <= 0.04045 {
			b[i] /= 12.92
		} else {
			b[i] = math.Pow((b[i]+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*b[0] + 0.7152*b[1] + 0.0722*b[2]
}

// With Windows' transparency effects off the glass is a flat tint (render.opaqueTint); every text must read on it.
func TestContrast(t *testing.T) {
	tints := map[core.Mat]uint32{core.Glass: 0xFF2A2C3C, core.DarkGlass: 0xFF1E1F2B, core.Island: 0xFF0C0C12, core.Frost: 0xDB181926, core.Cell: 0x21FFFFFF, core.CellOn: 0xEDFFFFFF}
	st := demo.State(now)
	st.Switches = append([]core.Switch(nil), st.Switches...)
	st.Switches[2].Missing, st.Switches[5].Missing, st.Switches[3].Busy = true, true, true
	odd := demo.State(now)
	odd.Media, odd.Bright, odd.Volume, odd.Notices = nil, core.Level{}, core.Level{}, nil
	odd.Devices[1].Online = false
	odd.Apps = append(odd.Apps, core.App{ID: "?", Name: "Zed", Running: true})
	odd.Windows[1].Minimized = true
	odd.Switches = append(odd.Switches, core.Switch{ID: scene.AccessSwitch, Missing: true})
	seen := 0
	for _, st := range []core.State{st, odd} {
		for _, s := range styles {
			for _, ui := range []core.UI{{}, {Called: true}, {Open: panels[s], FlyApp: "code", Sel: 2, Hover: "sw:lock"}, {Open: panels[s][1:], FlyApp: "web"}, {Open: []string{core.PanelFly}, FlyApp: "code"}, {Open: []string{core.PanelFly}, FlyApp: "mail"}, {Open: panels[s], Query: "deck", Hover: "w:2"},
				{Open: panels[s], Page: core.PageWifi, Calendar: true}, {Open: panels[s], Page: core.PageBluetooth, Numbers: true, Say: "Windows refused it."}, {Open: panels[s], Page: core.PageSound},
				{Open: more[s][:1], Hover: "sw:hotspot"}, {Open: more[s][1:2], Hover: "sw:night", Numbers: true}, {Open: []string{core.PanelTray}, Hover: "tray:tray4"}, {Open: []string{core.PanelHub, core.PanelTray}, Calendar: true}} {
				for _, su := range build(s, mock, st, ui).Surfaces {
					all := spots(su)
					for i, p := range all {
						if p.n.Kind != core.Text || p.n.Text == "" || p.seen.Empty() {
							continue
						}
						var back []rgb // a gradient counts with both its ends
						back = append(back, rgb{255, 255, 255})
						for _, q := range all[:i] {
							if !inside(p.seen, q.r) {
								continue
							}
							c := tints[q.n.Mat]
							if q.n.Mat == core.Solid || q.n.Kind == core.Fill {
								if c = q.n.Color; c == 0 {
									c = 0xFFFFFFFF
								}
							}
							if q.n.Mat == core.Solid && q.n.Color2 != 0 {
								back = []rgb{of(q.n.Color), of(q.n.Color2)}
							} else if c != 0 {
								for j := range back {
									back[j] = back[j].under(c, q.opacity)
								}
							}
						}
						c := p.n.Color
						if c == 0 {
							c = 0xFFFFFFFF
						}
						for _, b := range back {
							x, y := b.light(), b.under(c, p.opacity).light()
							if ratio := (math.Max(x, y) + 0.05) / (math.Min(x, y) + 0.05); ratio < 4.5 {
								t.Errorf("%s: %s %q has %.2f:1", s, p.n.ID, p.n.Text, ratio)
							}
							seen++
						}
					}
				}
			}
		}
	}
	if seen < 200 {
		t.Errorf("only %d texts looked at", seen)
	}
}

// ---- speed ---------------------------------------------------------------------------------------------

func full() core.State {
	st := demo.State(now)
	for i := len(st.Apps); i < 30; i++ {
		st.Apps = append(st.Apps, core.App{ID: fmt.Sprint("app", i), Name: "Some program", Running: true, Badge: i})
	}
	for i := len(st.Notices); i < 40; i++ {
		st.Notices = append(st.Notices, core.Notice{ID: fmt.Sprint(i), Source: "windows", App: "mail", Title: "A title of some length for a row",
			Text: "The text of a message that goes over more than one line in every panel that shows it, and then on.", At: now,
			Buttons: []core.Button{{ID: "a", Label: "Reply", Primary: true}, {ID: "b", Label: "Later"}}})
	}
	st.Wifi.Nets, st.Bluetooth, st.Outputs, st.Tray = nil, nil, nil, nil
	for i := range 40 {
		id := fmt.Sprint("x", i)
		st.Wifi.Nets = append(st.Wifi.Nets, core.WifiNet{ID: id, Name: "A network with a name", Bars: i % 5, Secured: true, Known: i < 5, Connected: i == 0})
		st.Bluetooth = append(st.Bluetooth, core.BTDevice{ID: id, Name: "A device with a name", Kind: "mouse", Connected: i < 5, Battery: 50})
		st.Outputs = append(st.Outputs, core.Output{ID: id, Name: "An output with a name", Default: i == 0})
		st.Tray = append(st.Tray, core.TrayItem{ID: id, Name: "Some program"})
	}
	return st
}

func TestBuildIsFast(t *testing.T) {
	st := full()
	for _, s := range styles {
		uis := map[string]core.UI{"the icons": {Open: append(slices.Clone(panels[s]), core.PanelTray), Calendar: true}}
		for _, p := range pages {
			uis["page "+p] = core.UI{Open: panels[s], FlyApp: "code", Page: p, Calendar: p != "", Numbers: p != ""}
		}
		for what, ui := range uis {
			// The best of a few rounds: this says what it costs, not how busy the PC is. Windows' clock is too coarse for one.
			const each = 40
			best := time.Hour
			for range 6 {
				at := time.Now()
				for range each {
					build(s, mock, st, ui)
				}
				best = min(best, time.Since(at)/each)
			}
			if best > time.Millisecond {
				t.Errorf("%s, %s takes %v", s, what, best)
			}
			t.Logf("%s, %s: %v", s, what, best)
		}
	}
}

// The graphics card blurs the desktop once for every piece of glass and draws its large shadow: their number must not grow with
// what the user has.
func TestGlassDoesNotGrow(t *testing.T) {
	glass := func(f core.Frame) (n int) {
		for _, p := range everything(f) {
			switch p.n.Mat {
			case core.Glass, core.DarkGlass, core.Island, core.Veil, core.Frost:
				n++
			}
		}
		return n
	}
	for _, s := range styles {
		ui := core.UI{Open: panels[s], FlyApp: "code"}
		few, many := glass(build(s, mock, demo.State(now), ui)), 0
		for what, st := range map[string]core.State{"26 notifications": demo.Heavy(now), "40, and 30 apps": full()} {
			if many = glass(build(s, mock, st, ui)); many != few {
				t.Errorf("%s: %d pieces of glass with %s, %d with the mockups' content", s, many, what, few)
			}
		}
	}
	for style, most := range map[core.Style]int{core.Float: 2, core.Rail: 1, core.Hub: 1} { // the panel with the notifications
		panel := map[core.Style]string{core.Float: core.PanelStatus, core.Rail: core.PanelSide, core.Hub: core.PanelHub}[style]
		n := 0
		for _, su := range build(style, mock, demo.Heavy(now), core.UI{Open: []string{panel}}).Surfaces {
			for _, p := range spots(su) {
				if su.ID == panel && (p.n.Mat == core.DarkGlass || p.n.Mat == core.Frost) {
					n++
				}
			}
		}
		if n != most {
			t.Errorf("%s has %d pieces of glass, not %d", panel, n, most)
		}
	}
}

func BenchmarkBuild(b *testing.B) {
	st := full()
	for _, s := range styles {
		b.Run(string(s), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				build(s, mock, st, core.UI{Open: panels[s], FlyApp: "code"})
			}
		})
	}
}

// Where Windows' notifications can't be read an empty list says why, and nothing about it can be clicked.
func TestNoNoticesHere(t *testing.T) {
	st := demo.State(time.Unix(1_700_000_000, 0))
	line := "Windows' own aren't available in the Microsoft Store version"
	st.Switches = append(slices.Clone(st.Switches), core.Switch{ID: scene.NoNoticesSwitch, Missing: true, Line: line})
	for _, s := range styles {
		if says(build(s, mock, st, core.UI{Open: panels[s]}), line) {
			t.Errorf("%s says it beside other notifications", s)
		}
	}
	st.Notices = nil
	for _, s := range styles {
		f := build(s, mock, st, core.UI{Open: panels[s]})
		check(t, string(s)+" without Windows' notifications", s, mock, st, core.UI{Open: panels[s]})
		if !says(f, "No notifications") || !says(f, line) {
			t.Errorf("%s doesn't say it", s)
		}
		for _, n := range everything(f) {
			if n.n.Click != nil && (n.n.Click.ID == scene.NoNoticesSwitch || n.n.Click.ID == scene.AccessSwitch) {
				t.Errorf("%s: it can be clicked", s)
			}
		}
	}
}

func TestMutedVolume(t *testing.T) {
	st := demo.State(time.Unix(1_700_000_000, 0))
	st.Volume = core.Level{Value: 0.5, OK: true, Muted: true}
	for _, s := range styles {
		for _, n := range everything(build(s, mock, st, core.UI{Open: panels[s]})) {
			if n.n.ID == "sl:volume/f" && n.n.R.W != 0 || n.n.ID == "sl:volume/i" && n.n.Icon != "mute" || n.n.ID == "sl:volume/v" && n.n.Text != "Muted" {
				t.Errorf("%s: %s %+v %s", s, n.n.ID, n.n.R, n.n.Icon)
			}
		}
	}
}

// A maximised browser has its tabs at the top of the screen: style B takes no more of that edge than its notch.
func TestTopEdgeIsShort(t *testing.T) {
	for _, ui := range []core.UI{{}, {Called: true}, {Hidden: true}} {
		for _, e := range build(core.Bar, mock, demo.State(now), ui).HotEdges {
			if e.Edge == "top" && (e.Span.X != 660 || e.Span.W != 120) {
				t.Errorf("%+v: the edge is %.0f", ui, e.Span)
			}
		}
	}
}

// ---- the small form ------------------------------------------------------------------------------------

func rests(s core.Style, r core.Rest, sc core.Screen, st core.State, ui core.UI) core.Frame {
	return scene.Build(core.Settings{Style: s, Rest: r, TakeKeys: true}, sc, st, ui)
}

func many(n int) core.State {
	st := demo.State(now)
	st.Apps = nil
	for i := range n {
		st.Apps = append(st.Apps, core.App{ID: fmt.Sprint(i), Name: "App", Running: true, Active: i == n-1, Badge: i % 3})
	}
	return st
}

// target is the button at a point, as the renderer finds it.
func target(f core.Frame, p core.Point) (out spot) {
	order := -1
	for _, s := range f.Surfaces {
		if s.Order < order {
			continue
		}
		for _, q := range spots(s) {
			if (q.n.Click != nil || q.n.Toggle != "") && q.seen.Contains(p) {
				out, order = q, s.Order
			}
		}
	}
	return out
}

func does(n *core.Node) string {
	if n == nil {
		return ""
	}
	if n.Click != nil {
		return n.Click.Kind + " " + n.Click.ID
	}
	return n.Toggle
}

// The small form of every style: small enough, on the screen, its buttons large enough to hit, nothing over anything else. Wherever
// the pointer makes it grow, it is on the same thing afterwards, and the grown style is where it may be.
func TestSmallForm(t *testing.T) {
	names := map[core.Style][]string{core.Float: {"search/small", "tray/small", "dock/small"}, core.Bar: {"bar/small", "tray/small", "island/small"}, core.Rail: {"rail/small"}}
	cards := demo.State(now)
	cards.Media, cards.Battery = nil, nil
	few := many(1)
	few.Media = nil
	states := map[string]core.State{"demo": demo.State(now), "cards": cards, "one app": few, "15 apps": many(15), "40 apps": many(40)}
	for _, sc := range []core.Screen{{W: 1536, H: 864, Scale: 1.25}, {W: 1920, H: 1080, Scale: 1}, {W: 1280, H: 720, Scale: 1}, {W: 960, H: 600, Scale: 2}} {
		for s, want := range names {
			for what, st := range states {
				name := fmt.Sprintf("%s, %.0fx%.0f, %s", s, sc.W, sc.H, what)
				f := rests(s, core.RestSmall, sc, st, core.UI{})
				var got []string
				for i, su := range f.Surfaces {
					got = append(got, su.ID)
					if !su.Small || !inside(su.R, core.Rect{W: sc.W, H: sc.H}) {
						t.Errorf("%s: %s %.1f isn't small, or leaves the screen", name, su.ID, su.R)
					}
					switch s {
					case core.Float:
						if su.R.H > 32 {
							t.Errorf("%s: %s is %.1f high", name, su.ID, su.R.H)
						}
					case core.Bar:
						if su.R.H != 24 {
							t.Errorf("%s: %s is %.1f high", name, su.ID, su.R.H)
						}
					case core.Rail:
						if su.R.W != 40 {
							t.Errorf("%s: the rail is %.1f wide", name, su.R.W)
						}
					}
					for _, o := range f.Surfaces[i+1:] {
						if c := cut(su.R, o.R); !c.Empty() {
							t.Errorf("%s: %s and %s overlap", name, su.ID, o.ID)
						}
					}
				}
				if !slices.Equal(got, want) {
					t.Fatalf("%s: %v, want %v", name, got, want)
				}
				whole := rests(s, core.RestSmall, sc, st, core.UI{Called: true})
				if s != core.Bar { // about half
					small, big := area(f), area(whole)
					if small > big*0.6 && what == "demo" && sc.H > 800 {
						t.Errorf("%s: %.0f px², the whole style has %.0f", name, small, big)
					}
				}
				var hot []spot
				glass := map[string]core.Rect{}
				for _, p := range everything(f) {
					n := p.n
					if n.Mat == core.Glass {
						for o, r := range glass {
							if !cut(r, p.r).Empty() {
								t.Errorf("%s: %s lies on %s", name, n.ID, o)
							}
						}
						glass[p.surface+n.ID] = p.r
					}
					if n.Kind == core.Icon && !core.HasIcon(n.Icon) {
						t.Errorf("%s: %s: no icon %q", name, n.ID, n.Icon)
					}
					if n.Kind == core.Text && n.Size < 9 {
						t.Errorf("%s: %s has letters of %.1f", name, n.ID, n.Size)
					}
					if n.Kind == core.Text {
						for _, su := range f.Surfaces {
							if su.ID == p.surface && !inside(p.r, su.R) {
								t.Errorf("%s: %s %.1f leaves %s %.1f", name, n.ID, p.r, su.ID, su.R)
							}
						}
					}
					if n.Click == nil && n.Toggle == "" {
						continue
					}
					if p.r.W < 23.99 || p.r.H < 23.99 {
						t.Errorf("%s: %s is too small to hit: %.1f", name, n.ID, p.r)
					}
					for _, q := range hot {
						if o := cut(p.r, q.r); o.W > 0.01 && o.H > 0.01 && !strings.HasPrefix(p.path, q.path) {
							t.Errorf("%s: %s %.1f lies on %s %.1f", name, n.ID, p.r, q.n.ID, q.r)
						}
					}
					hot = append(hot, p)
				}
				if len(hot) < 3 {
					t.Errorf("%s: only %d buttons", name, len(hot))
				}
				for _, p := range hot {
					for _, x := range []float64{0.5, p.r.W / 2, p.r.W - 0.5} {
						for _, y := range []float64{0.5, p.r.H / 2, p.r.H - 0.5} {
							at := core.Point{X: p.r.X + x, Y: p.r.Y + y}
							was := does(target(f, at).n)
							g := rests(s, core.RestSmall, sc, st, core.UI{Called: true, At: at})
							if now := does(target(g, at).n); now != was {
								t.Errorf("%s: the pointer at %.1f was on %q (%s), and is on %q when it has grown", name, at, was, p.n.ID, now)
							}
							fits(t, name, g, sc)
						}
					}
				}
				if t.Failed() {
					t.FailNow()
				}
				// Between its buttons it has to stay under the pointer too, or it would shrink again at once.
				for _, r := range glass {
					for x := r.X + 0.5; x < r.X+r.W; x += 3 {
						at := core.Point{X: x, Y: r.Y + r.H/2}
						g := rests(s, core.RestSmall, sc, st, core.UI{Called: true, At: at})
						if !slices.ContainsFunc(g.Surfaces, func(su core.Surface) bool { return su.R.Contains(at) }) {
							t.Errorf("%s: grown from %.1f it isn't there", name, at)
						}
						fits(t, name, g, sc)
					}
				}
			}
		}
	}
}

func area(f core.Frame) (sum float64) {
	for _, s := range f.Surfaces {
		sum += s.R.W * s.R.H
	}
	return sum
}

// fits: nothing of a grown style leaves the screen or lies on another part.
func fits(t *testing.T, name string, f core.Frame, sc core.Screen) {
	t.Helper()
	for i, a := range f.Surfaces {
		if a.Small || !inside(a.R, core.Rect{W: sc.W, H: sc.H}) {
			t.Errorf("%s: grown, %s is at %.1f", name, a.ID, a.R)
		}
		for _, b := range f.Surfaces[i+1:] {
			if a.ID == "bar" && b.ID == "island" && b.R.H > 40 { // open: over the last apps
				continue
			}
			if o := cut(a.R, b.R); o.W > 0.01 && o.H > 0.01 {
				t.Errorf("%s: grown, %s %.1f and %s %.1f overlap", name, a.ID, a.R, b.ID, b.R)
			}
		}
	}
}

// What a small form always shows, a click on it, and that its panels are where they fit.
func TestSmallSays(t *testing.T) {
	st := demo.State(now)
	for _, s := range []core.Style{core.Float, core.Bar, core.Rail} {
		f := rests(s, core.RestSmall, mock, st, core.UI{})
		if !says(f, "9:41") || !says(f, fmt.Sprint(len(st.Notices))) {
			t.Errorf("%s: no time or no count", s)
		}
		if len(slices.DeleteFunc(f.HotEdges, func(e core.Edge) bool { return e.Panel != "" })) != 0 {
			t.Errorf("%s stands there and has an edge to bring it in", s)
		}
		for _, r := range []core.Rest{core.RestSmall, core.RestAlways, core.RestNone} {
			if g := rests(s, r, mock, st, core.UI{Hidden: true}); len(g.Surfaces) != 0 || !slices.ContainsFunc(g.HotEdges, func(e core.Edge) bool { return e.Panel == "" }) {
				t.Errorf("%s, %s: hidden by the hotkey, %d surfaces, edges %v", s, r, len(g.Surfaces), g.HotEdges)
			}
			for _, sc := range []core.Screen{mock, {W: 1536, H: 864, Scale: 1.25}, {W: 1920, H: 1080, Scale: 1}} {
				fits(t, fmt.Sprintf("%s, %s, panels", s, r), rests(s, r, sc, st, core.UI{Called: true, Open: panels[s], FlyApp: "code"}), sc)
			}
		}
	}
	// Over a maximised window all the time: its buttons stay free.
	for _, r := range []core.Rest{core.RestSmall, core.RestAlways} {
		for _, p := range everything(rests(core.Bar, r, core.Screen{W: 1536, H: 864, Scale: 1.25}, st, core.UI{})) {
			if p.r.X+p.r.W > 1536-138 {
				t.Errorf("%s: %s %.0f covers the window's buttons", r, p.n.ID, p.r)
			}
		}
	}
}

// With RestNone nothing is drawn; the edge where the notch would be brings A to C in, and only there.
func TestRestNone(t *testing.T) {
	st := demo.State(now)
	st.Quiet = true
	want := map[core.Style]core.Edge{core.Float: {Edge: "bottom", Span: core.Rect{X: 660, Y: 802, W: 120, H: 8}}, core.Bar: {Edge: "top", Span: core.Rect{X: 660, W: 120, H: 8}},
		core.Rail: {Edge: "left", Span: core.Rect{Y: 345, W: 8, H: 120}}}
	for _, s := range styles {
		f := rests(s, core.RestNone, mock, st, core.UI{})
		if len(f.Surfaces) != 0 {
			t.Errorf("%s: %s shows", s, f.Surfaces[0].ID)
		}
		if s == core.Hub {
			if len(f.HotEdges) != 1 || f.HotEdges[0].Panel != core.PanelHub {
				t.Errorf("the hub's edges: %v", f.HotEdges)
			}
			continue
		}
		in := rests(s, core.RestNone, mock, st, core.UI{Called: true})
		if !slices.Contains(f.HotEdges, want[s]) || !reflect.DeepEqual(f.HotEdges, in.HotEdges) {
			t.Errorf("%s: edges %v, and brought in %v", s, f.HotEdges, in.HotEdges)
		}
		if len(in.Surfaces) == 0 || has(in, "notch") {
			t.Errorf("%s: brought in it has %d surfaces", s, len(in.Surfaces))
		}
	}
	for _, r := range core.Rests() {
		if f := rests(core.Hub, r, mock, st, core.UI{}); has(f, "bead") != (r != core.RestNone) {
			t.Errorf("%s: the bead is there: %v", r, has(f, "bead"))
		}
	}
}
