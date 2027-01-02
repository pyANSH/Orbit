// SPDX-License-Identifier: GPL-3.0-or-later

package scene_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene/demo"
)

// laptops are the four sizes people have, at every scale Windows offers for them.
func laptops() (out []core.Screen) {
	for _, px := range [][2]float64{{1280, 720}, {1366, 768}, {1920, 1080}, {2560, 1440}} {
		for _, k := range []float64{1, 1.25, 1.5, 1.75, 2} {
			out = append(out, core.Screen{W: px[0] / k, H: px[1] / k, Scale: k})
		}
	}
	return out
}

func surface(t *testing.T, f core.Frame, id string) core.Surface {
	t.Helper()
	i := slices.IndexFunc(f.Surfaces, func(s core.Surface) bool { return s.ID == id })
	if i < 0 {
		t.Fatalf("no surface %q", id)
	}
	return f.Surfaces[i]
}

func TestThreeTabs(t *testing.T) {
	st := demo.State(now)
	f := build(core.Bar, mock, st, core.UI{Called: true})
	for id, mat := range map[string]core.Mat{"bar": core.Glass, "island": core.Island, "tray": core.Glass} {
		s := surface(t, f, id)
		tab := s.Root
		if id == "island" {
			tab = find(t, f, id, "isl").n
		}
		if s.R.Y != 0 || s.R.H != 40 || tab.Mat != mat || !tab.Hang || tab.Radius != 18 || tab.R != (core.Rect{W: s.R.W, H: 40}) {
			t.Errorf("%s at %.1f: %.1f of %d, hangs %v, radius %v", id, s.R, tab.R, tab.Mat, tab.Hang, tab.Radius)
		}
	}
	if b, i, r := surface(t, f, "bar").R, surface(t, f, "island").R, surface(t, f, "tray").R; b.X != 14 || i.W != 280 || i.X+i.W/2 != mock.W/2 || r.X+r.W != mock.W-14 {
		t.Errorf("%.1f, %.1f, %.1f", b, i, r)
	}
	if f.Place != (core.Rect{W: mock.W, H: 40}) {
		t.Errorf("it stands at %.0f", f.Place)
	}
	// What each has, and what a click does.
	for id, want := range map[string]string{"bar/start": core.PanelLauncher, "island": core.PanelIsland, "bar/more": core.PanelTray, "bar/status": core.PanelActions, "bell": core.PanelIsland} {
		if p, ok := lookup(f, id); !ok || p.n.Toggle != want || p.r.Y != 0 || p.r.H != 40 || p.r.W < 36 {
			t.Errorf("%s opens %q at %.0f", id, p.n.Toggle, p.r)
		}
	}
	for _, id := range []string{"bar/net", "bar/vol", "bar/bat", "bar/date", "bar/time"} {
		if p := find(t, f, "tray", id); !strings.Contains(p.path, "bar/status>") || !inside(p.r, find(t, f, "tray", "bar/status").r) {
			t.Errorf("%s at %.0f isn't in the status", id, p.r)
		}
	}
	if says(f, st.Windows[0].Title) {
		t.Error("the window's title is still there")
	}
	// The island: a song with its bars or the pause sign, a card, and the date no wider than it is.
	song, by := find(t, f, "island", "isl/t"), find(t, f, "island", "isl/s")
	if song.n.Text != "Slow Tide" || by.n.Text != "Lumen" || by.r.Y < song.r.Y+song.r.H || song.n.Weight != 600 || find(t, f, "island", "isl/eq").n.Kind != core.Eq {
		t.Errorf("a song: %+v over %+v", song.r, by.r)
	}
	quiet := *st.Media
	quiet.Playing = false
	st.Media = &quiet
	f = build(core.Bar, mock, st, core.UI{Called: true})
	if _, ok := lookup(f, "isl/eq"); ok || find(t, f, "island", "isl/paused").n.Icon != "pause" {
		t.Error("a song that stands still has bars that move")
	}
	st.Media = nil
	if r := surface(t, build(core.Bar, mock, st, core.UI{Called: true}), "island").R; r.W != 280 {
		t.Errorf("with a card it is %.0f wide", r.W)
	}
	st.Cards = nil
	f = build(core.Bar, mock, st, core.UI{Called: true})
	if r, d := surface(t, f, "island").R, find(t, f, "island", "isl/s"); r.W > 170 || !inside(d.r, r) || d.n.Text != "Sunday 27 December" {
		t.Errorf("with the date it is %.0f wide", r.W)
	}
	// Its panels: open, the island grows out of its tab at the edge; the others hang 8 under theirs.
	st = demo.State(now)
	for _, sc := range laptops() {
		for panel, from := range map[string]string{core.PanelIsland: "", core.PanelLauncher: "bar/start", core.PanelActions: "bar/status", core.PanelTray: "bar/more"} {
			f := build(core.Bar, sc, st, core.UI{Open: []string{panel}})
			s := surface(t, f, panel)
			if !inside(s.R, core.Rect{W: sc.W, H: sc.H}) {
				t.Errorf("%.0f: %s leaves the screen: %.0f", sc.W, panel, s.R)
			}
			if panel == core.PanelIsland {
				isl := find(t, f, panel, "isl")
				if s.R.Y != 0 || isl.r.Y != 0 || !isl.n.Hang || isl.n.Radius != 30 || isl.n.Mat != core.Island || !cut(s.R, surface(t, f, "tray").R).Empty() ||
					!cut(s.R, find(t, f, "bar", "bar/start").r).Empty() {
					t.Errorf("%.0f: the open island is at %.0f", sc.W, s.R)
				}
				continue
			}
			if s.R.Y != 48 || s.From != find(t, f, map[bool]string{true: "bar", false: "tray"}[from == "bar/start"], from).r {
				t.Errorf("%.0f: %s is at %.0f and comes out of %.0f", sc.W, panel, s.R, s.From)
			}
		}
		if s := surface(t, build(core.Bar, sc, st, core.UI{Called: true, Say: "x"}), "say"); s.R.Y != 48 {
			t.Errorf("a line is said at %.0f", s.R.Y)
		}
	}
}

// Nothing of the style leaves a line of the desktop between itself and the edge, at any scale.
func TestTabsFlush(t *testing.T) {
	below := []string{core.PanelLauncher, core.PanelActions, core.PanelTray, "say"}
	for _, sc := range laptops() {
		for _, r := range core.Rests() {
			for what, st := range map[string]core.State{"demo": demo.State(now), "40 apps": many(40), "nothing": {Now: now}} {
				for _, ui := range []core.UI{{}, {Called: true}, {Called: true, At: core.Point{X: 20, Y: 5}}, {Numbers: true}, {Open: []string{core.PanelDock}}, {Open: []string{core.PanelIsland}}, {Open: []string{core.PanelLauncher}},
					{Open: []string{core.PanelActions}, Page: core.PageWifi}, {Open: []string{core.PanelTray}, Say: "x"}, {Open: []string{core.PanelIsland, core.PanelActions, core.PanelLauncher}, Calendar: true}} {
					name := fmt.Sprintf("%.1fx%.1f, %s, %s, %+v", sc.W, sc.H, r, what, ui)
					f := rests(core.Bar, r, sc, st, ui)
					for _, s := range f.Surfaces {
						if slices.Contains(below, s.ID) {
							if s.R.Y != 48 {
								t.Fatalf("%s: %s at %v", name, s.ID, s.R.Y)
							}
							continue
						}
						if s.R.Y != 0 || math.Round(s.R.Y*sc.Scale) != 0 {
							t.Fatalf("%s: %s starts at %v", name, s.ID, s.R.Y)
						}
						// The first thing made of something reaches over all of it, and hangs.
						for _, p := range spots(s) {
							if p.n.Mat == core.None {
								continue
							}
							if p.r.Y != 0 || !p.n.Hang || p.r.X != s.R.X || math.Abs(p.r.W-s.R.W) > 0.01 {
								t.Fatalf("%s: %s, %s is %.1f of %.1f and hangs: %v", name, s.ID, p.n.ID, p.r, s.R, p.n.Hang)
							}
							break
						}
					}
				}
			}
		}
	}
}

func apps(n int, badge int) core.State {
	st := many(n)
	for i := range st.Apps {
		st.Apps[i].Badge = badge
	}
	return st
}

// The title bars between the tabs are the windows'.
func TestTabsFree(t *testing.T) {
	long := demo.State(now)
	long.Media = &core.Media{Title: strings.Repeat("A song without an end ", 9), Artist: strings.Repeat("Somebody ", 20), Playing: true}
	long.Battery = nil
	card := demo.State(now)
	card.Media, card.Cards = nil, []core.Card{{ID: "c", Title: strings.Repeat("Long ", 30), Text: strings.Repeat("words ", 30)}}
	date := many(40)
	date.Media, date.Cards = nil, nil
	states := map[string]core.State{"0": many(0), "5": many(5), "12": many(12), "40": many(40), "a long title": long, "a long card": card, "the date": date}
	for _, sc := range append(laptops(), core.Screen{W: 960, H: 540, Scale: 1}, core.Screen{W: 1199, H: 700, Scale: 1}, core.Screen{W: 1200, H: 700, Scale: 1}, core.Screen{W: 5120, H: 1440, Scale: 1}) {
		for _, r := range core.Rests() {
			for what, st := range states {
				for _, ui := range []core.UI{{}, {Called: true}, {Numbers: true}} {
					name := fmt.Sprintf("%.0fx%.0f, %s, %s, %+v", sc.W, sc.H, r, what, ui)
					f := rests(core.Bar, r, sc, st, ui)
					tabs := slices.DeleteFunc(slices.Clone(f.Surfaces), func(s core.Surface) bool { return s.ID == "notch" })
					if len(tabs) == 0 {
						continue
					}
					if len(tabs) != 3 {
						t.Fatalf("%s: %d tabs", name, len(tabs))
					}
					slices.SortFunc(tabs, func(a, b core.Surface) int { return int(a.R.X - b.R.X) })
					end := sc.W - 14
					if (r == core.RestAlways || r == core.RestSmall) && sc.W >= 1200 {
						end = sc.W - 150
					}
					if tabs[0].R.X != 14 || tabs[2].R.X+tabs[2].R.W > end+0.01 {
						t.Fatalf("%s: from %.1f to %.1f, not to %.1f", name, tabs[0].R.X, tabs[2].R.X+tabs[2].R.W, end)
					}
					for i := range 2 {
						if gap := tabs[i+1].R.X - tabs[i].R.X - tabs[i].R.W; gap < 23.99 {
							t.Fatalf("%s: %.1f between %s and %s", name, gap, tabs[i].ID, tabs[i+1].ID)
						}
					}
					if mid := tabs[1].R.X + tabs[1].R.W/2; math.Abs(mid-sc.W/2) > 0.01 {
						t.Fatalf("%s: the island's middle is at %.1f", name, mid)
					}
				}
			}
		}
	}
	// Three apps and the entry with the rest fit on the smallest of them, the one in front among them.
	f := build(core.Bar, core.Screen{W: 640, H: 360, Scale: 2}, demo.State(now), core.UI{Called: true})
	for _, id := range []string{"app:files", "app:web", "app:code", "more"} {
		if _, ok := lookup(f, id); !ok {
			t.Errorf("640 wide: no %s", id)
		}
	}
}

func TestTabDock(t *testing.T) {
	st := demo.State(now)
	f := build(core.Bar, mock, st, core.UI{Called: true})
	var got, want []string
	for _, k := range surface(t, f, "bar").Root.Kids {
		got = append(got, k.ID)
	}
	want = append(want, "bar/start")
	for _, a := range core.DockApps(st) {
		want = append(want, "app:"+a.ID)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	x := find(t, f, "bar", "bar/start").r
	for _, a := range core.DockApps(st) {
		n, pic := find(t, f, "bar", "app:"+a.ID), find(t, f, "bar", "app:"+a.ID+"/t")
		if n.r.W != 36 || n.r.H != 40 || n.r.Y != 0 || n.r.X != x.X+x.W || pic.r.W != 26 || pic.r.H != 26 || pic.n.Radius != 7 {
			t.Errorf("%s: its target is %.0f and its icon %.0f, radius %.0f", a.ID, n.r, pic.r, pic.n.Radius)
		}
		if *n.n.Click != (core.Action{Kind: "app", ID: a.ID}) || n.n.Lift {
			t.Errorf("%s does %+v, and rises over the edge: %v", a.ID, n.n.Click, n.n.Lift)
		}
		m, marked := lookup(f, "app:"+a.ID+"/m")
		wide := 4.0
		if a.Active {
			wide = 12
		} else if a.Flash {
			wide = 24
		}
		if marked != (a.Running || a.Active || a.Flash) || marked && (m.r.W != wide || m.r.H != 3 || m.r.Y+m.r.H != pic.r.Y+pic.r.H+5) {
			t.Errorf("%s: marked %v, %.0f under %.0f", a.ID, marked, m.r, pic.r)
		}
		x = n.r
	}
	if _, ok := lookup(build(core.Bar, mock, st, core.UI{Called: true, Hover: "app:web"}), "app:web/hot"); !ok {
		t.Error("the pointer on an app changes nothing")
	}
	// Badges and numbers beside each other, and nothing above the edge or out of its tab.
	for _, badge := range []int{1, 12, 250} {
		f := build(core.Bar, mock, apps(12, badge), core.UI{Numbers: true})
		for i := range 10 {
			id := fmt.Sprint("app:", i)
			if _, ok := lookup(f, id); !ok {
				continue
			}
			b, n, tab := find(t, f, "bar", id+"/b"), find(t, f, "bar", id+"/num"), surface(t, f, "bar").R
			if !cut(b.r, n.r).Empty() || b.r.Y < 0 || n.r.Y < 0 || !inside(b.r, tab) || !inside(n.r, tab) || !inside(find(t, f, "bar", id+"/b/n").r, b.r) {
				t.Errorf("%s with %d: badge %.1f, number %.1f", id, badge, b.r, n.r)
			}
		}
	}
	// Too many: the rest behind one entry before the island, and the app in front among those that show.
	for _, sc := range laptops() {
		for _, n := range []int{0, 1, 5, 12, 40} {
			f := build(core.Bar, sc, many(n), core.UI{Numbers: true})
			shown := 0
			for _, k := range surface(t, f, "bar").Root.Kids {
				if k.Click != nil {
					shown++
				}
			}
			more, over := lookup(f, "more")
			if over != (shown < n) || over && (more.n.Toggle != core.PanelLauncher || more.r.W < 36 || more.r.H != 40 || !says(f, fmt.Sprint("+", n-shown))) {
				t.Errorf("%.0f, %d apps: %d show, and the entry %v", sc.W, n, shown, over)
			}
			if _, ok := lookup(f, fmt.Sprint("app:", n-1)); n > 0 && !ok {
				t.Errorf("%.0f, %d apps: the one in front is left out", sc.W, n)
			}
			if isl := surface(t, f, "island").R; surface(t, f, "bar").R.W+14 > isl.X-23.99 {
				t.Errorf("%.0f, %d apps: the tab reaches the island", sc.W, n)
			}
		}
	}
	// A song that starts moves no app.
	a, b := many(40), many(40)
	a.Media, a.Cards = nil, nil
	if x, y := surface(t, build(core.Bar, mock, a, core.UI{Called: true}), "bar").R, surface(t, build(core.Bar, mock, b, core.UI{Called: true}), "bar").R; x != y {
		t.Errorf("the apps have %.0f, and %.0f with a song", x, y)
	}
}

func TestTabRests(t *testing.T) {
	st := demo.State(now)
	for _, sc := range laptops() {
		names := func(r core.Rest, ui core.UI) (out []string) {
			for _, s := range rests(core.Bar, r, sc, st, ui).Surfaces {
				out = append(out, s.ID)
			}
			slices.Sort(out)
			return out
		}
		for r, want := range map[core.Rest][]string{core.RestAlways: {"bar", "island", "tray"}, core.RestSmall: {"bar/small", "island/small", "tray/small"}, core.RestNotch: {"notch"}, core.RestNone: nil} {
			if got := names(r, core.UI{}); !slices.Equal(got, want) {
				t.Errorf("%s at rest: %v", r, got)
			}
			got := slices.DeleteFunc(names(r, core.UI{Called: true}), func(id string) bool { return id == "notch" })
			if !slices.Equal(got, []string{"bar", "island", "tray"}) {
				t.Errorf("%s brought in: %v", r, got)
			}
		}
		little, whole := rests(core.Bar, core.RestSmall, sc, st, core.UI{}), rests(core.Bar, core.RestSmall, sc, st, core.UI{Called: true})
		for _, id := range []string{"bar", "island", "tray"} {
			s, w := surface(t, little, id+"/small"), surface(t, whole, id)
			if s.R.Y != 0 || s.R.H != 24 || !inside(s.R, w.R) || !s.Small || w.From != s.R {
				t.Errorf("%.0f: small, %s is %.1f of %.1f, and it grows out of %.1f", sc.W, id, s.R, w.R, w.From)
			}
		}
		if !says(little, "Code") || !says(little, "9:41") {
			t.Errorf("%.0f: small, it doesn't say the app or the time", sc.W)
		}
		f := rests(core.Bar, core.RestNotch, sc, st, core.UI{})
		o, s := find(t, f, "notch", "notch/o"), surface(t, f, "notch")
		if o.r != (core.Rect{X: (sc.W - 120) / 2, W: 120, H: 6}) || o.n.Mat != core.Island || !o.n.Hang || s.R.Y != 0 || !s.Root.Call {
			t.Errorf("%.0f: the notch is at %.1f", sc.W, o.r)
		}
	}
}

func TestTrayGrid(t *testing.T) {
	icon := &core.Image{Key: "x", W: 1, H: 1, Pix: []byte{1, 1, 1, 255}}
	for _, s := range styles {
		for _, open := range [][]string{{core.PanelTray}, {core.PanelHub, core.PanelTray}} {
			in := map[int]string{1: core.PanelTray, 2: "hub"}[len(open)]
			for _, sc := range append(laptops(), mock) {
				for _, n := range []int{0, 1, 3, 5, 6, 40} {
					st := demo.State(now)
					st.Tray, st.TrayWhy = nil, "Some of these open in Windows' own taskbar"
					for i := range n {
						it := core.TrayItem{ID: fmt.Sprint(i), Name: fmt.Sprint("Program ", i), CanMenu: i%2 == 0}
						if i%3 == 0 {
							it.Icon = icon
						}
						st.Tray = append(st.Tray, it)
					}
					name := fmt.Sprintf("%s in %s, %.0fx%.0f, %d icons", s, in, sc.W, sc.H, n)
					ui := core.UI{Open: open}
					f := build(s, sc, st, ui)
					su := surface(t, f, in)
					all := find(t, f, in, "others")
					line, bar := find(t, f, in, "others/line"), find(t, f, in, "others/bar")
					if line.r.H != 1 || line.r.Y > bar.r.Y || bar.r.H < 34 || !inside(bar.r, bar.seen) || !bar.n.Peek || *bar.n.Click != (core.Action{Kind: "peekTaskbar"}) ||
						find(t, f, in, "others/bar/t").n.Text != "Windows taskbar" || find(t, f, in, "others/bar/i").n.Icon != "chevron_right" {
						t.Errorf("%s: the way to the taskbar: %.0f under %.0f", name, bar.r, line.r)
					}
					if _, ok := lookup(f, "others/back"); ok != (in == "hub") {
						t.Errorf("%s: the way back: %v", name, ok)
					}
					if in != "hub" {
						g := find(t, f, in, "others/glass")
						if g.n.Mat != core.DarkGlass || g.n.Radius != 20 || !inside(g.r, core.Rect{W: sc.W, H: sc.H}) || su.Root.Mat != core.None {
							t.Errorf("%s: the panel is %.0f", name, g.r)
						}
						wide := math.Max(bar.r.W, float64(min(n, 5)*36-2))
						if n == 0 && g.r.W > 202 || n > 0 && g.r.W != wide+24 || g.r.H != all.r.H+24 {
							t.Errorf("%s: %.0f, for icons of %.0f", name, g.r, wide)
						}
						if n == 1 && (g.r.W > 200 || g.r.H > 110) {
							t.Errorf("%s: %.0f is a big panel for one icon", name, g.r)
						}
					}
					if n == 0 {
						if !says(f, st.TrayWhy) {
							t.Errorf("%s: it doesn't say why", name)
						}
						continue
					}
					if says(f, st.TrayWhy) || says(f, "Program") || says(f, "Other programs") {
						t.Errorf("%s: it talks without the pointer", name)
					}
					list := find(t, f, in, "others/all")
					if list.r.H > 7*36 || n == 40 && !list.n.Scroll || n < 40 && list.n.Scroll && sc.H > 400 {
						t.Errorf("%s: the list is %.0f high and scrolls: %v", name, list.r.H, list.n.Scroll)
					}
					for i := range n {
						id := fmt.Sprint("tray:", i)
						hit, pic := find(t, f, in, id), find(t, f, in, id+"/t")
						at := core.Rect{X: list.r.X + float64(i%5)*36, Y: list.r.Y + float64(i/5)*36, W: 34, H: 34}
						if hit.r != at || hit.n.Radius != 9 || hit.n.Mat != core.None || pic.r != (core.Rect{X: at.X + 7, Y: at.Y + 7, W: 20, H: 20}) {
							t.Fatalf("%s: %s is %.0f with %.0f in it, not %.0f", name, id, hit.r, pic.r, at)
						}
						if (pic.n.Kind == core.Picture) != (st.Tray[i].Icon != nil) {
							t.Errorf("%s: %s is a letter though it has an icon, or the other way round", name, id)
						}
					}
					for _, over := range []string{"tray:0", fmt.Sprint("tray:", n-1), fmt.Sprint("tray:", n/2), "others/bar"} {
						under := find(t, f, in, over).seen
						if under.Empty() { // further down in the list: the pointer can't be on it
							continue
						}
						ui.Hover, ui.Pointer = over, core.Point{X: under.X + under.W/2, Y: under.Y + under.H/2}
						g := build(s, sc, st, ui)
						tip, hot := find(t, g, in, "tip"), find(t, g, in, over)
						if got := surface(t, g, in).R; got != su.R || find(t, g, in, "others").r != all.r {
							t.Fatalf("%s: the pointer on %s makes it %.0f, not %.0f", name, over, got, su.R)
						}
						if hot.n.Mat != core.Solid || hot.n.Color != 0x29FFFFFF {
							t.Errorf("%s: %s isn't lit", name, over)
						}
						if !inside(tip.r, su.R) || !inside(tip.r, core.Rect{W: sc.W, H: sc.H}) || !cut(tip.r, hot.r).Empty() || tip.n.Tip || tip.n.Click != nil || find(t, g, in, "tip/t").n.Size != 11 {
							t.Errorf("%s: the tip of %s at %.0f is %.0f, in %.0f", name, over, hot.r, tip.r, su.R)
						}
						if in != "hub" && !strings.Contains(tip.path, "others/glass>") { // else the renderer takes the pointer there
							t.Errorf("%s: the tip is %s", name, tip.path)
						}
						if !inside(tip.r, tip.seen) {
							t.Errorf("%s: the tip of %s is cut", name, over)
						}
					}
					if n == 40 { // wound down: over the icon in the lower half of what shows, under it in the upper one
						for _, low := range []bool{false, true} {
							ui.Hover, ui.Pointer = "tray:17", core.Point{X: list.r.X, Y: list.r.Y + 5}
							if low {
								ui.Pointer.Y = list.r.Y + list.r.H - 5
							}
							g := build(s, sc, st, ui)
							if tip, hot := find(t, g, in, "tip").r, find(t, g, in, "tray:17").r; (tip.Y < hot.Y) != low {
								t.Errorf("%s: low %v, and the tip is %.0f for %.0f", name, low, tip, hot)
							}
						}
						ui.Pointer = core.Point{}
					}
				}
			}
		}
	}
}

func TestQuickCalm(t *testing.T) {
	st := demo.State(now)
	const on = 0xFF3B82F6
	for _, s := range styles {
		for _, page := range pages {
			f := build(s, mock, st, core.UI{Open: []string{core.PanelActions}, Page: page})
			root := surface(t, f, core.PanelActions).Root
			if root.Mat != core.Frost || root.Radius < 20 || root.Radius > 24 {
				t.Errorf("%s: the panel is of %d, radius %.0f", s, root.Mat, root.Radius)
			}
			for _, p := range spots(surface(t, f, core.PanelActions)) {
				if p.n != root && p.n.Mat != core.None && p.n.Mat != core.Solid {
					t.Errorf("%s, page %q: %s has an outline", s, page, p.n.ID)
				}
			}
		}
		f := build(s, mock, st, core.UI{Open: []string{core.PanelActions}})
		for i, sw := range st.Switches {
			id := "sw:" + sw.ID
			k, o, name := find(t, f, core.PanelActions, id), find(t, f, core.PanelActions, id+"/o"), find(t, f, core.PanelActions, id+"/t")
			if (o.n.Color == on) != sw.On || o.n.Radius != o.r.W/2 || o.r.W != o.r.H {
				t.Errorf("%s: %s is on: %v, and its round is %x, %.0f", s, id, sw.On, o.n.Color, o.r)
			}
			if name.n.Text != nameOf(sw) || name.n.Color == 0xFF101014 {
				t.Errorf("%s: %q in %x", s, name.n.Text, name.n.Color)
			}
			if i < 4 {
				if k.n.Color != 0x17FFFFFF || k.r.H != 60 || o.r.W != 36 || find(t, f, core.PanelActions, id+"/s").n.Text != sw.Line {
					t.Errorf("%s: %s is %x, %.0f, with a round of %.0f", s, id, k.n.Color, k.r, o.r)
				}
				continue
			}
			if k.n.Mat != core.None || o.r.W < 44 || o.r.W > 48 || name.r.Y < o.r.Y+o.r.H || name.n.Size < 11.5 || name.n.Lines > 1 || !inside(name.r, k.r) {
				t.Errorf("%s: %s: round %.0f, name %.0f", s, id, o.r, name.r)
			}
		}
		for id, page := range map[string]string{"sw:wifi/page": core.PageWifi, "sw:bluetooth/page": core.PageBluetooth, "sound/page": core.PageSound} {
			if p := find(t, f, core.PanelActions, id); p.r.W < 36 || p.r.H < 36 || *p.n.Click != (core.Action{Kind: "page", ID: page}) {
				t.Errorf("%s: %s at %.0f does %+v", s, id, p.r, p.n.Click)
			}
		}
	}
	// The other places have the same switches.
	for s, all := range holders {
		for _, open := range all {
			f := build(s, mock, st, core.UI{Open: []string{open}})
			for _, sw := range st.Switches {
				if o := find(t, f, open, "sw:"+sw.ID+"/o"); (o.n.Color == on) != sw.On {
					t.Errorf("%s in %s: %x", sw.ID, open, o.n.Color)
				}
			}
			for _, p := range everything(f) {
				if p.n.Mat == core.CellOn {
					t.Errorf("%s: %s is white", open, p.n.ID)
				}
			}
		}
	}
	// One that is missing is dimmed and says why.
	st.Switches = slices.Clone(st.Switches)
	st.Switches[5].Missing, st.Switches[5].Line = true, "This screen can't"
	f := build(core.Bar, mock, st, core.UI{Open: []string{core.PanelActions}})
	if o := find(t, f, core.PanelActions, "sw:night/o"); o.n.Color == on || o.n.Color>>24 >= 0x1A || !find(t, f, core.PanelActions, "sw:night").n.Tip || !says(f, "Night light: This screen can't") {
		t.Errorf("missing: %x", o.n.Color)
	}
}

func TestSliderSaysValue(t *testing.T) {
	for _, s := range styles {
		for _, open := range holders[s] {
			for _, c := range []struct {
				l    core.Level
				says string
				at   float64
			}{{core.Level{OK: true}, "0", 0}, {core.Level{Value: 0.45, OK: true}, "45", 0.45}, {core.Level{Value: 1, OK: true}, "100", 1}, {core.Level{Value: 0.45, OK: true, Muted: true}, "Muted", 0},
				{core.Level{Value: 7, OK: true}, "100", 1}, {core.Level{Value: math.NaN(), OK: true}, "0", 0}} {
				st := demo.State(now)
				st.Volume, st.Bright = c.l, core.Level{Value: c.l.Value, OK: true}
				f := build(s, mock, st, core.UI{Open: []string{open}})
				track := find(t, f, open, "sl:volume")
				line, fill, knob := find(t, f, open, "sl:volume/o"), find(t, f, open, "sl:volume/f"), find(t, f, open, "sl:volume/k")
				if got := find(t, f, open, "sl:volume/v").n.Text; got != c.says {
					t.Errorf("%s: %+v says %q", open, c.l, got)
				}
				// The pointer's place across the target is the value: the line starts and ends with it, and the knob's middle is there.
				if track.n.Drag != "volume" || track.r.H < 36 || line.r.X != track.r.X || line.r.W != track.r.W || line.r.H != 5 || knob.r.W < 13 || knob.r.W > 14 ||
					math.Abs(knob.r.X+knob.r.W/2-track.r.X-c.at*track.r.W) > 0.51 || math.Abs(fill.r.W-c.at*track.r.W) > 0.51 || fill.n.Color != 0xFF3B82F6 {
					t.Errorf("%s: %+v: target %.1f, line %.1f, blue %.1f, knob %.1f", open, c.l, track.r, line.r, fill.r, knob.r)
				}
				for _, id := range []string{"sl:volume/v", "sl:volume/i", "sound/page"} {
					if p := find(t, f, open, id); !cut(p.r, track.r).Empty() || !cut(p.r, knob.r).Empty() {
						t.Errorf("%s: %s %.0f lies on the slider %.0f", open, id, p.r, track.r)
					}
				}
				if b := find(t, f, open, "sl:bright"); b.n.Drag != "bright" || b.r.X != track.r.X || b.r.W != track.r.W {
					t.Errorf("%s: the two sliders are %.0f and %.0f", open, b.r, track.r)
				}
			}
			st := demo.State(now)
			st.Volume, st.Bright = core.Level{Value: 0.5}, core.Level{Value: 0.5}
			f := build(s, mock, st, core.UI{Open: []string{open}})
			for _, p := range everything(f) {
				if p.n.Drag != "" || strings.HasPrefix(p.n.ID, "sl:") && strings.HasSuffix(p.n.ID, "/v") {
					t.Errorf("%s: %s for something this PC hasn't", open, p.n.ID)
				}
			}
			if !says(f, "No sound output") || !says(f, "This screen has no brightness control") {
				t.Errorf("%s doesn't say what is missing", open)
			}
		}
	}
}
