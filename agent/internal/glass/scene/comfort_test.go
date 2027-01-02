// SPDX-License-Identifier: GPL-3.0-or-later

package scene_test

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene/demo"
)

// short are the switches whose own name has no room below its round.
var short = map[string]string{"airplane": "Airplane", "energy": "Energy", "hotspot": "Hotspot", "mic": "Mute mic"}

func nameOf(s core.Switch) string {
	if n := short[s.ID]; n != "" {
		return n
	}
	return s.Label
}

// wide is how wide a text is for the scene, which a test can only ask with a line that the shell says: 36 are beside it.
func wide(t *testing.T, s string, size float64) float64 {
	t.Helper()
	return (surface(t, build(core.Float, core.Screen{W: 3000, H: 810, Scale: 1}, core.State{Now: now}, core.UI{Called: true, Say: s}), "say").R.W - 36) * size / 13
}

func fly(app string) core.UI {
	return core.UI{Called: true, Open: []string{core.PanelFly}, FlyApp: app}
}

// In A and B pointing at an app shows its name, and its windows if it has some: over the dock, or under the tab.
func TestFlyInDockAndTab(t *testing.T) {
	row := map[core.Style]string{core.Float: "dock", core.Bar: "bar"}
	for s, surf := range row {
		for _, r := range []core.Rest{core.RestNotch, core.RestSmall, core.RestClear, core.RestAlways} {
			for _, sc := range []core.Screen{{W: 1024, H: 768, Scale: 1}, {W: 1366, H: 768, Scale: 1}, {W: 1920, H: 1080, Scale: 1}} {
				for _, windows := range []int{0, 1, 2, 30} {
					for _, n := range []int{1, 5, 12, 40} {
						st := many(n)
						f := rests(s, r, sc, st, core.UI{Called: true})
						var icons []string
						for _, k := range surface(t, f, surf).Root.Kids {
							if k.Fly != "" {
								icons = append(icons, k.Fly)
							}
						}
						if len(icons) == 0 {
							t.Fatalf("%s, %s, %.0f, %d apps: no icon says what it shows", s, r, sc.W, n)
						}
						for _, app := range []string{icons[0], icons[len(icons)-1]} {
							name := fmt.Sprintf("%s, %s, %.0f, app %s of %d, %d windows", s, r, sc.W, app, n, windows)
							st.Windows = nil
							for i := range windows {
								st.Windows = append(st.Windows, core.Window{HWND: uintptr(i + 1), App: app, Title: fmt.Sprint("Title ", i)})
							}
							f := rests(s, r, sc, st, fly(app))
							p, dock, icon := surface(t, f, "fly"), surface(t, f, surf).R, find(t, f, surf, "app:"+app)
							side, far := 24.0, p.R.Y+p.R.H-dock.Y // how deep it reaches into the dock
							if s == core.Bar {
								side, far = 14, dock.Y+dock.H-p.R.Y
							}
							if far > -4 || far < -12 || !inside(p.R, core.Rect{X: side, Y: 12, W: sc.W - 2*side, H: sc.H - 24}) {
								t.Errorf("%s: it is at %.0f, the apps at %.0f", name, p.R, dock)
							}
							for _, o := range f.Surfaces {
								if o.ID != "fly" && !cut(o.R, p.R).Empty() {
									t.Errorf("%s: it lies on %s", name, o.ID)
								}
							}
							off := math.Abs(p.R.X + p.R.W/2 - icon.r.X - icon.r.W/2)
							if p.From != icon.r || off > 1 && p.R.X != side && p.R.X+p.R.W != sc.W-side {
								t.Errorf("%s: it is at %.0f and comes out of %.0f, the icon is at %.0f", name, p.R, p.From, icon.r)
							}
							// The name, and each window with its title and its picture.
							for i := range windows {
								id := fmt.Sprint("w:", i+1)
								if find(t, f, "fly", id+"/p").n == nil || !slices.ContainsFunc(spots(p), func(q spot) bool {
									return strings.Contains(q.path, ">"+id+">") && q.n.Text == fmt.Sprint("Title ", i)
								}) {
									t.Errorf("%s: no window %d", name, i+1)
								}
							}
							if windows == 0 && find(t, f, "fly", "fly/n").n.Text == "" {
								t.Errorf("%s: no name", name)
							}
						}
					}
				}
			}
		}
	}
}

// A window that is alone has the whole width of the panel, in the shape of a screen; on a low one it keeps clear of the top. C's stay as they are.
func TestFlyOneWindow(t *testing.T) {
	for _, c := range []struct {
		style   core.Style
		high    float64 // of the screen
		windows int
		w, h    float64 // of the first picture
	}{
		{core.Float, 810, 1, 272, 153}, {core.Float, 810, 2, 130, 76}, {core.Float, 810, 3, 130, 76},
		{core.Bar, 810, 1, 272, 153}, {core.Bar, 810, 2, 130, 76},
		{core.Float, 300, 1, 272, 128.25}, {core.Bar, 250, 1, 272, 118.25},
		{core.Rail, 810, 1, 130, 76}, {core.Rail, 810, 2, 130, 76},
	} {
		name := fmt.Sprintf("%s, %.0f high, %d windows", c.style, c.high, c.windows)
		st := demo.State(now)
		st.Windows = nil
		for i := range c.windows {
			st.Windows = append(st.Windows, core.Window{HWND: uintptr(i + 1), App: "code", Title: "Title"})
		}
		sc := core.Screen{W: 1440, H: c.high, Scale: 1}
		f := build(c.style, sc, st, fly("code"))
		p, pic, title := surface(t, f, "fly").R, find(t, f, "fly", "w:1/p").r, find(t, f, "fly", "w:1/t").r
		if pic.W != c.w || math.Abs(pic.H-c.h) > 0.01 {
			t.Errorf("%s: the picture is %.2f x %.2f", name, pic.W, pic.H)
		}
		if c.windows == 1 && c.style != core.Rail && (pic.X-p.X != 12 || p.X+p.W-pic.X-pic.W != 12) {
			t.Errorf("%s: the picture is at %.0f in a panel at %.0f", name, pic, p)
		}
		if under := p.Y + p.H - title.Y - title.H; c.windows <= 2 && (title.Y < pic.Y+pic.H || math.Abs(under-12) > 0.01) {
			t.Errorf("%s: the title is at %.0f under %.0f, %.2f from the panel's end", name, title, pic, under)
		}
		if p.Y < 12 || p.Y+p.H > c.high-12 {
			t.Errorf("%s: the panel is at %.0f", name, p)
		}
	}
}

// A style that stays over a window because somebody uses it (core.RestClear) looks just as it did before the window came.
func TestCoveredLooksTheSame(t *testing.T) {
	for _, s := range []core.Style{core.Float, core.Bar, core.Rail} {
		for _, ui := range []core.UI{{}, {Open: []string{core.PanelFly}, FlyApp: "code"}, {Open: []string{core.PanelLauncher}}} {
			st := demo.State(now)
			free := rests(s, core.RestClear, mock, st, ui)
			st.Covered, ui.Called = true, true
			if got := rests(s, core.RestClear, mock, st, ui); !reflect.DeepEqual(got, free) {
				t.Errorf("%s with %v open: it is another picture", s, ui.Open)
			}
		}
	}
}

// What was opened on purpose stays, and who has no icon has no panel.
func TestFlyStaysAway(t *testing.T) {
	st := demo.State(now)
	for s, all := range map[core.Style][]string{
		core.Float: {core.PanelLauncher, core.PanelStatus, core.PanelNews, core.PanelActions, core.PanelTray, core.PanelHub},
		core.Bar:   {core.PanelLauncher, core.PanelIsland, core.PanelActions, core.PanelTray, core.PanelHub},
	} {
		if !has(build(s, mock, st, fly("code")), "fly") {
			t.Fatalf("%s: it doesn't come at all", s)
		}
		for _, p := range all {
			for _, open := range [][]string{{p, core.PanelFly}, {core.PanelFly, p}} {
				if f := build(s, mock, st, core.UI{Called: true, Open: open, FlyApp: "code"}); has(f, "fly") || !has(f, p) {
					t.Errorf("%s: %v: the names come: %v, and what was open is there: %v", s, open, has(f, "fly"), has(f, p))
				}
			}
		}
		for _, app := range []string{"", "nobody", "photos"} { // the last is only in the launcher
			if has(build(s, mock, st, fly(app)), "fly") {
				t.Errorf("%s: a panel for %q", s, app)
			}
		}
		crowd := many(40)
		shown := map[string]bool{}
		for _, k := range surface(t, build(s, mock, crowd, core.UI{Called: true}), map[core.Style]string{core.Float: "dock", core.Bar: "bar"}[s]).Root.Kids {
			shown[k.Fly] = true
		}
		for _, a := range crowd.Apps {
			if got := has(build(s, mock, crowd, fly(a.ID)), "fly"); got != shown[a.ID] {
				t.Errorf("%s: app %s has an icon: %v, and a panel: %v", s, a.ID, shown[a.ID], got)
			}
		}
		for _, p := range everything(rests(s, core.RestSmall, mock, st, core.UI{})) {
			if p.n.Fly != "" {
				t.Errorf("%s, small: %s shows its windows instead of making the style grow", s, p.n.ID)
			}
		}
	}
	for _, p := range everything(build(core.Hub, mock, st, core.UI{Numbers: true})) {
		if p.n.Fly != "" {
			t.Errorf("the dock with the numbers: %s", p.n.ID)
		}
	}
	// In C it may still stand beside the sidecar.
	if !has(build(core.Rail, mock, st, core.UI{Open: []string{core.PanelSide, core.PanelFly}, FlyApp: "code"}), "fly") {
		t.Error("C: it doesn't come beside the sidecar")
	}
}

// However many windows an app has, the panel of them is one piece of glass.
func TestFlyGlass(t *testing.T) {
	for _, s := range []core.Style{core.Float, core.Bar} {
		for what, st := range map[string]core.State{"the mockups'": demo.State(now), "much": demo.Heavy(now)} {
			n := 0
			for _, p := range spots(surface(t, build(s, mock, st, fly("code")), "fly")) {
				if slices.Contains([]core.Mat{core.Glass, core.DarkGlass, core.Island, core.Veil, core.Frost}, p.n.Mat) {
					n++
				}
			}
			if n != 1 {
				t.Errorf("%s with %s content: %d pieces of glass", s, what, n)
			}
		}
	}
}

// The quick actions at 360 and at 320: each name whole and on one line, and nothing too small to read.
func TestQuickLabels(t *testing.T) {
	st := demo.State(now)
	// The names as the PC gives them, where the demo has others.
	pc := demo.State(now)
	for i := range pc.Switches {
		if pc.Switches[i].ID == "hotspot" {
			pc.Switches[i].Label = "Mobile hotspot"
		}
	}
	order := []string{"wifi", "bluetooth", "focus", "coding", "airplane", "night", "energy", "hotspot", "project", "cast", "accessibility", "shot", "mic", "lock"}
	beside := map[core.Style]float64{core.Float: 48, core.Bar: 28, core.Rail: 24, core.Hub: 48}
	for s, margin := range beside {
		for _, w := range []float64{360, 320} {
			for what, st := range map[string]core.State{"demo": st, "PC": pc} {
				sc := mock
				if w < 360 {
					sc.W = w + margin
				}
				f := build(s, sc, st, core.UI{Open: []string{core.PanelActions}})
				panel := surface(t, f, core.PanelActions)
				if panel.R.W != w {
					t.Fatalf("%s: the panel is %.0f wide, not %.0f", s, panel.R.W, w)
				}
				var got []string
				for _, p := range spots(panel) {
					if id, ok := strings.CutPrefix(p.n.ID, "sw:"); ok && !strings.Contains(id, "/") {
						got = append(got, id)
					}
				}
				if !reflect.DeepEqual(got, order) {
					t.Errorf("%s: the switches are %v", s, got)
				}
				lows := map[float64]int{}
				for i, id := range order {
					k, n := find(t, f, core.PanelActions, "sw:"+id), find(t, f, core.PanelActions, "sw:"+id+"/t")
					need := wide(t, n.n.Text, n.n.Size)
					if n.n.Weight > 500 { // that line is regular, and bold letters are a little wider
						need *= 1.06
					}
					if n.n.Text == "" || n.n.Lines > 1 || n.n.Size < 11.5 || need > n.r.W+0.6 || !inside(n.r, k.r) {
						t.Errorf("%s, %s, %.0f: %q needs %.1f of %.1f, in %.1f, %d lines", s, what, w, n.n.Text, need, n.r.W, n.n.Size, n.n.Lines)
					}
					if i < 4 {
						l := find(t, f, core.PanelActions, "sw:"+id+"/s")
						if l.n.Size < 11.5 || !inside(l.r, k.r) || !cut(l.r, n.r).Empty() || !cut(l.r, find(t, f, core.PanelActions, "sw:"+id+"/o").r).Empty() {
							t.Errorf("%s, %.0f: %s says how it is at %.1f in %.1f", s, w, id, l.r, l.n.Size)
						}
						continue
					}
					lows[n.r.Y]++
				}
				if len(lows) != 2 {
					t.Errorf("%s, %.0f: the names aren't in two even rows: %v", s, w, lows)
				}
			}
		}
	}
	// One that is missing still says its whole name below, and so does the tip.
	pc.Switches = slices.Clone(pc.Switches)
	pc.Switches[4].Missing, pc.Switches[4].Line = true, "No radios in this PC"
	f := build(core.Float, mock, pc, core.UI{Open: []string{core.PanelActions}, Hover: "sw:mic"})
	if !says(f, "Airplane mode: No radios in this PC") || !says(f, "Mute microphone · ") {
		t.Error("nothing says the whole names")
	}
	for _, p := range spots(surface(t, f, core.PanelActions)) {
		if p.n.Kind == core.Text && p.n.Size < 11.5 {
			t.Errorf("%s (%q) is in %.1f", p.n.ID, p.n.Text, p.n.Size)
		}
	}
	// The pages that stand in the panel's place as well.
	for _, page := range pages[1:] {
		for _, p := range spots(surface(t, build(core.Float, mock, pc, core.UI{Open: []string{core.PanelActions}, Page: page}), core.PanelActions)) {
			if p.n.Kind == core.Text && p.n.Size < 11.5 {
				t.Errorf("page %s: %s (%q) is in %.1f", page, p.n.ID, p.n.Text, p.n.Size)
			}
		}
	}
}
