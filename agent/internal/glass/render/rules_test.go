// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
)

const ms = time.Millisecond

// What leaves the shell closes its panels, and nothing else does. Kind alone doesn't tell.
func TestClosesByAction(t *testing.T) {
	for _, c := range []struct {
		a    core.Action
		want bool
	}{
		{core.Action{Kind: "notice", ID: "n"}, true},
		{core.Action{Kind: "notice", ID: "n", Arg: "dismiss"}, false},
		{core.Action{Kind: "noticeButton", ID: "n", Arg: "dismiss"}, false},
		{core.Action{Kind: "app", ID: "a"}, true},
		{core.Action{Kind: "app", ID: "a", Arg: "show"}, true},
		{core.Action{Kind: "app", ID: "a", Arg: "new"}, true},
		{core.Action{Kind: "app", ID: "a", Arg: "close"}, false},
		{core.Action{Kind: "window"}, true}, {core.Action{Kind: "closeWindow"}, false},
		{core.Action{Kind: "result"}, true}, {core.Action{Kind: "recent"}, true}, {core.Action{Kind: "ask"}, true}, {core.Action{Kind: "settings"}, true},
		{core.Action{Kind: "hideShell"}, true}, {core.Action{Kind: "showTaskbar"}, true}, {core.Action{Kind: "peekTaskbar"}, false},
		{core.Action{Kind: "wifiMore"}, true}, {core.Action{Kind: "btMore"}, true}, {core.Action{Kind: "soundMore"}, true},
		{core.Action{Kind: "calendar"}, false}, {core.Action{Kind: "month"}, false}, {core.Action{Kind: "page"}, false},
		{core.Action{Kind: "wifi"}, false}, {core.Action{Kind: "btDevice"}, false}, {core.Action{Kind: "output"}, false}, {core.Action{Kind: "tray"}, false},
		{core.Action{Kind: "switch", ID: "wifi"}, false}, {core.Action{Kind: "clearNotices"}, false}, {core.Action{Kind: "media"}, false},
	} {
		if got := closes(c.a); got != c.want {
			t.Errorf("%s %s %q: %v", c.a.Kind, c.a.ID, c.a.Arg, got)
		}
	}
	// The x on a Windows notification is the first of them in the real panel.
	st := demo.State(time.Now())
	st.Notices = []core.Notice{{ID: "win:1", Source: "windows", App: "x", Title: "x", At: st.Now}}
	f := scene.Build(core.Settings{Style: core.Float}, core.Screen{W: 1920, H: 1080, Scale: 1}, st, core.UI{Open: []string{core.PanelStatus}, Hover: "n:win:1"})
	seen := false
	for _, s := range f.Surfaces {
		for _, p := range placesOf(s, nil) {
			if p.Key == "n:win:1/away" {
				seen = true
				if closes(*p.Node.Click) {
					t.Error("the x closes the panel")
				}
			}
		}
	}
	if !seen {
		t.Error("the notification has no x")
	}
}

// What is between a called-in style and its edge is the style's, for A, B and C, into the near corners, and a click there finds a
// button. Panels and the gaps between two parts stay as they are.
func TestStripBelongsToStyle(t *testing.T) {
	for _, sc := range []core.Screen{{W: 1920, H: 1080, Scale: 1}, {W: 1536, H: 864, Scale: 1.25}, {W: 2560, H: 1440, Scale: 1}} {
		area := box4{0, 0, int32(sc.W * sc.Scale), int32(sc.H * sc.Scale)}
		near := int32(math.Ceil(cornerNear * sc.Scale))
		phys := func(r core.Rect) box4 {
			k := sc.Scale
			return box4{int32(math.Floor(r.X * k)), int32(math.Floor(r.Y * k)), int32(math.Ceil((r.X + r.W) * k)), int32(math.Ceil((r.Y + r.H) * k))}
		}
		for _, c := range []struct {
			style  core.Style
			panel  string
			finds  map[string]string // by a point at the edge (in parts of the screen): what a click there is on
			nobody [][2]float64
		}{
			{core.Bar, core.PanelIsland, map[string]string{"0,0": "bar/start", "0,0.02": "bar/start", "0.02,0": "bar/start", "0.9999,0": "bell", "0.9999,0.02": "bell"}, [][2]float64{{0.5, 0.5}, {0, 0.05}, {0.9999, 0.05}}},
			{core.Float, core.PanelStatus, map[string]string{"0,0.9999": "capsule", "0.05,0.9999": "capsule", "0.9999,0.9999": "bell"}, [][2]float64{{0.25, 0.9999}}},
			{core.Rail, core.PanelSide, map[string]string{"0,0.5": ""}, [][2]float64{{0.5, 0}, {0, 0.001}}},
		} {
			f := scene.Build(core.Settings{Style: c.style}, sc, demo.State(time.Now()), core.UI{Called: true, Open: []string{c.panel}})
			type part struct {
				s  core.Surface
				ps []place
				b  box4
			}
			var parts []part
			for _, s := range f.Surfaces {
				if ofStyle(s, f.Place) {
					if s.Order > 2 && s.ID != "island" || s.ID == "notch" || s.ID == c.panel {
						t.Errorf("%s: %s counts as a part of the style", c.style, s.ID)
					}
					parts = append(parts, part{s, placesOf(s, nil), strip(styleEdge(c.style), phys(s.R), area, near)})
				}
			}
			if len(parts) == 0 {
				t.Fatalf("%s has no parts", c.style)
			}
			at := func(fx, fy float64) (string, bool) {
				x, y := int32(fx*float64(area.r)), int32(fy*float64(area.b))
				for _, p := range parts {
					if phys(p.s.R).has(x, y) { // on the part itself
						if i := hit(p.ps, middleOf(x, y, sc.Scale, area)); i >= 0 {
							return p.ps[i].Key, true
						}
						return "", true
					}
					if p.b.has(x, y) {
						q := inward(styleEdge(c.style), p.ps, p.s.R, middleOf(x, y, sc.Scale, area))
						if !p.s.R.Contains(q) {
							t.Errorf("%s: %d,%d is taken off its part, to %v", c.style, x, y, q)
						}
						if i := hit(p.ps, q); i >= 0 {
							return p.ps[i].Key, true
						}
						return "", true
					}
				}
				return "", false
			}
			for where, want := range c.finds {
				var fx, fy float64
				fmt.Sscanf(where, "%g,%g", &fx, &fy)
				got, taken := at(fx, fy)
				if !taken || want != "" && got != want {
					t.Errorf("%s on %vx%v at %s: taken %v, on %q, want %q", c.style, sc.W, sc.H, where, taken, got, want)
				}
			}
			for _, p := range c.nobody {
				if _, taken := at(p[0], p[1]); taken {
					t.Errorf("%s on %vx%v takes %v", c.style, sc.W, sc.H, p)
				}
			}
			if c.style == core.Bar { // the tabs and the corners beside them, and between two tabs the title bars of the windows, up to the edge
				within := func(x float64) bool {
					if x < 14 || x >= sc.W-14 {
						return true
					}
					for _, p := range parts {
						if x >= p.s.R.X && x < p.s.R.X+p.s.R.W {
							return true
						}
					}
					return false
				}
				free := 0
				for x := 0.5; x < sc.W; x++ {
					if within(x-1) != within(x) || within(x+1) != within(x) {
						continue // half a pixel
					}
					for _, y := range []float64{0, 0.02} {
						if _, taken := at(x/sc.W, y); taken != within(x) {
							t.Errorf("%.0f wide: at %.0f of the top edge it is taken: %v", sc.W, x, taken)
						}
					}
					if !within(x) {
						free++
					}
				}
				if free < 2*20 {
					t.Errorf("%.0f wide: only %d px of the title bars are free", sc.W, free)
				}
			}
		}
	}
	if b := strip("", box4{10, 10, 20, 20}, box4{0, 0, 100, 100}, 5); !b.empty() {
		t.Errorf("style D has a strip: %v", b)
	}
}

// The pixel above the screen isn't its first row, at any scale, and every pixel comes back from its logical point.
func TestEdgeRounding(t *testing.T) {
	area := box4{100, 50, 2020, 1130}
	for _, k := range []float64{1, 1.25, 1.5, 1.75, 2} {
		for d := int32(-3); d <= 3; d++ {
			for _, at := range [][2]int32{{area.l + d, area.t + d}, {area.r + d, area.b + d}} {
				if x, y := pixelAt(middleOf(at[0], at[1], k, area), k, area); x != at[0] || y != at[1] {
					t.Errorf("at %v: pixel %v comes back as %d,%d", k, at, x, y)
				}
			}
		}
		if x, y := pixelAt(middleOf(area.l-1, area.t-1, k, area), k, area); area.has(x, y) {
			t.Errorf("at %v the row above the screen is on it", k)
		}
	}
}

// Where a surface belongs, by the screen of now. One made for another screen, size or scale isn't there.
func TestPlaced(t *testing.T) {
	bar := func(w float64) core.Rect { return core.Rect{X: 10, Y: 8, W: w - 20, H: 40} }
	big, small := box4{0, 0, 3840, 2160}, box4{0, 0, 1920, 1080}
	want := placeOf(bar(3840), big, big, 1)
	if want.w != 3820 || want.window != (box4{0, 0, 3839, 2160}) {
		t.Errorf("%+v", want)
	}
	for what, got := range map[string]placed{
		"half as wide":             placeOf(bar(1920), big, big, 1),
		"in the last one's window": placeOf(bar(3840), small, big, 1),
		"at another scale":         placeOf(bar(3840/1.25), big, big, 1.25),
		"on the other side":        placeOf(bar(3840), box4{3840, 0, 7680, 2160}, box4{3840, 0, 7680, 2160}, 1),
	} {
		if got == want {
			t.Errorf("%s: it counts as in its place", what)
		}
	}
	// Style B's tabs begin with the screen's first row and are as far from its two sides, in whole px, wherever they stand.
	for _, k := range []float64{1, 1.25, 1.5, 1.75} {
		for _, w := range []int32{1280, 1920, 2560, 3840} {
			mon := box4{0, 0, w, w * 9 / 16}
			for _, set := range []core.Rest{core.RestNotch, core.RestNone} {
				f := scene.Build(core.Settings{Style: core.Bar, Rest: set}, core.Screen{W: float64(w) / k, H: float64(mon.b) / k, Scale: k}, demo.State(time.Now()), core.UI{Called: true})
				at := map[string]placed{}
				for _, s := range f.Surfaces {
					at[s.ID] = placeOf(s.R, mon, mon, k)
				}
				for _, id := range []string{"bar", "island", "tray"} {
					if p, ok := at[id]; !ok || p.y != 0 || p.h != math.Round(40*k) || p.w <= 0 {
						t.Errorf("%d px at %v: %s is there: %v, at %v, %v high", w, k, id, ok, p.y, p.h)
					}
				}
				if l, r := at["bar"].x, float64(w)-at["tray"].x-at["tray"].w; math.Abs(l-r) > 1 || math.Abs(l-14*k) > 1 {
					t.Errorf("%d px at %v: %v free at the left, %v at the right", w, k, l, r)
				}
			}
		}
	}
}

// The numbers come when Win is held, stay while it is, and end without opening anything. A tap is what it was.
func TestNumbersHold(t *testing.T) {
	var n numbers
	n.down()
	if n.on || !n.tap() {
		t.Error("a tap doesn't open the launcher")
	}
	n.down()
	if !n.look(true, true) || !n.on || !n.look(true, true) {
		t.Error("held, and no numbers")
	}
	if n.tap() || n.on {
		t.Error("letting go after the numbers opens something, or they stay")
	}
	n.down()
	if n.tap(); n != (numbers{}) {
		t.Error("the next tap isn't a new one")
	}
	n.down()
	if n.look(false, true) || n.on {
		t.Error("let go before they came, and they come")
	}
	n.down()
	n.look(true, true)
	if n.look(false, true) || n.on {
		t.Error("the release got lost, and they stay")
	}
	if n.tap() {
		t.Error("the release comes after all, and opens the launcher")
	}
	n.down()
	if n.look(true, false) || n.on {
		t.Error("they come over a full-screen app")
	}
	n.down()
	n.look(true, true)
	if n.look(true, false); n.on {
		t.Error("they stay over a full-screen app that comes")
	}
	n.down()
	n.look(true, true)
	n.over() // Win+D
	if n.on || !n.tap() {
		t.Error("another key doesn't end them")
	}
}

// The Windows taskbar stays while the pointer is at its button, on the way to it, or on it, and goes soon after.
func TestPeekMachine(t *testing.T) {
	button, bar := box4{900, 300, 1100, 340}, box4{0, 1032, 1920, 1080}
	var p peeker
	if p.look(950, 320, bar, true, 0) {
		t.Error("it stays though nobody asked for it")
	}
	now := time.Second
	p.begin(button, now)
	step := func(what string, x, y int32, has bool, after time.Duration, want bool) {
		t.Helper()
		if now += after; p.look(x, y, bar, has, now) != want {
			t.Errorf("%s: stays %v", what, !want)
		}
	}
	step("on the button, for long", 950, 320, false, 10*time.Second, true)
	step("just off it", 950, 345, false, 100*ms, true)
	for y := int32(400); y < 1032; y += 40 { // slowly: longer than the grace
		step("on the way", 950, y, false, 100*ms, true)
	}
	step("on the taskbar", 950, 1050, true, 100*ms, true)
	step("on it for long", 950, 1050, true, 10*time.Second, true)
	step("on a flyout of it", 1800, 700, true, 10*time.Second, true)
	step("off it", 1800, 600, false, 100*ms, true)
	step("away, a moment later", 1800, 500, false, 500*ms, true)
	step("away", 1800, 400, false, 200*ms, false)
	step("back, too late", 950, 1050, true, 100*ms, false)

	p.begin(button, now)
	step("the pointer never was there", 100, 100, false, 100*ms, true)
	step("nor comes", 100, 100, false, 601*ms, true)
	step("it goes by itself", 100, 100, false, 100*ms, false)

	mon := box4{0, 0, 1920, 1080}
	for _, c := range [][2]box4{
		{{0, 1078, 1920, 1126}, {0, 1032, 1920, 1080}}, {{0, 1032, 1920, 1080}, {0, 1032, 1920, 1080}}, {{0, -46, 1920, 2}, {0, 0, 1920, 48}},
		{{-60, 0, 2, 1080}, {0, 0, 62, 1080}}, {{1918, 0, 1980, 1080}, {1858, 0, 1920, 1080}}, {{}, {}},
	} {
		if got := barStrip(mon, c[0]); got != c[1] {
			t.Errorf("a taskbar at %v shows at %v, not %v", c[0], got, c[1])
		}
	}
}

// Nothing of the shell lies over the taskbar meanwhile, and the panel with the button stays.
func TestClearOfTaskbar(t *testing.T) {
	sc := core.Screen{W: 1920, H: 1080, Scale: 1}
	st := demo.State(time.Now())
	for _, style := range []core.Style{core.Float, core.Bar, core.Hub} {
		f := clearOf(scene.Build(core.Settings{Style: style}, sc, st, core.UI{Called: true, Open: []string{core.PanelTray}}), core.Rect{Y: 1032, W: 1920, H: 48})
		panel := false
		for _, s := range f.Surfaces {
			panel = panel || s.ID == core.PanelTray
			if s.R.Y+s.R.H > 1032 {
				t.Errorf("%s: %s lies over it", style, s.ID)
			}
		}
		if !panel {
			t.Errorf("%s: the panel with the button goes", style)
		}
		for _, e := range f.HotEdges {
			if e.Edge == "bottom" {
				t.Errorf("%s: its bottom edge takes the pointer", style)
			}
		}
	}
}

// Which entries a right click has, without any name.
func TestAppMenu(t *testing.T) {
	apps := []core.App{{ID: "files", Name: "Files", Pinned: true}, {ID: "web", Name: "Browser", Running: true, Windows: 1}, {ID: "code", Name: "Editor", Running: true, Windows: 4}, {ID: "quiet", Name: "Quiet", Running: true}}
	words := func(items []menuItem) string {
		var out []string
		for _, it := range items {
			for _, a := range apps {
				if strings.Contains(it.text, a.Name) {
					t.Errorf("%q names the app", it.text)
				}
			}
			w := it.text
			if it.checked {
				w += "*"
			}
			out = append(out, w+">"+it.act.Kind+","+it.act.ID+","+it.act.Arg)
		}
		return strings.Join(out, "|")
	}
	const bar = "|>,,|Show Windows taskbar\tto pin or unpin>showTaskbar,,"
	for id, want := range map[string]string{
		"files": "Open>app,files,new" + bar,
		"web":   "New window>app,web,new|Close window>app,web,close" + bar,
		"code":  "New window>app,code,new|Close all 4 windows>app,code,close" + bar,
		"quiet": "New window>app,quiet,new" + bar,
	} {
		for _, arg := range []string{"", "show"} { // dock and rail, launcher and hub
			items, act := menuFor(&core.Node{Click: &core.Action{Kind: "app", ID: id, Arg: arg}}, apps, true, false)
			if got := words(items); got != want || act != nil {
				t.Errorf("%s: %q, want %q", id, got, want)
			}
		}
	}
	if got := words(appMenu(apps[1], false, false)); strings.Contains(got, "taskbar") {
		t.Errorf("the taskbar isn't hidden: %q", got)
	}
	if got := words(appMenu(apps[1], true, true)); !strings.Contains(got, "unpin*") {
		t.Errorf("the taskbar shows: %q", got)
	}
	general := "Show Windows taskbar>showTaskbar,,|Hide\t" + HotkeyName + ">hideShell,,|>,,|Settings>settings,,"
	for _, n := range []*core.Node{nil, {Toggle: "status"}, {Click: &core.Action{Kind: "window", ID: "1"}}, {Click: &core.Action{Kind: "app", ID: "gone"}}} {
		if items, act := menuFor(n, apps, true, false); words(items) != general || act != nil {
			t.Errorf("%+v: %q", n, words(items))
		}
	}
	items, act := menuFor(&core.Node{Click: &core.Action{Kind: "tray", ID: "tray:1"}}, apps, true, false)
	if items != nil || act == nil || *act != (core.Action{Kind: "tray", ID: "tray:1", Arg: "menu"}) {
		t.Errorf("another program's icon: %v, %v", items, act)
	}
}

// The host hears of every page once when it comes and once when it goes, in that order, whatever closes it.
func TestPageTold(t *testing.T) {
	var d desk
	var heard []string
	seen := sight{}
	step := func(what string, hidden bool, want ...string) {
		t.Helper()
		now := sightOf(d.UI, hidden)
		heard = nil
		for _, a := range seen.pageTells(now) {
			if a.Kind != "page" {
				t.Errorf("%s: %+v", what, a)
			}
			heard = append(heard, fmt.Sprint(a.ID, a.Value))
		}
		if seen = now; !slices.Equal(heard, want) {
			t.Errorf("%s: the host hears %v, want %v", what, heard, want)
		}
	}
	d.Page = "wifi"
	step("no panel shows it", false)
	d.open(core.PanelActions, false)
	d.Page = "wifi"
	step("the page opens", false, "wifi1")
	step("the same again", false)
	d.Page = "bluetooth"
	step("another", false, "wifi0", "bluetooth1")
	step("the shell hides", true, "bluetooth0")
	step("and comes back", false, "bluetooth1")
	d.open(core.PanelTray, false)
	step("the other programs' icons", false, "tray1")
	d.Month, d.Calendar = 3, true
	d.open(core.PanelNews, false) // the notifications instead of the switches
	if d.Page != "" || d.Month != 0 || d.Calendar {
		t.Errorf("the panel has closed, and page %q, month %d stay", d.Page, d.Month)
	}
	step("its panel goes", false, "bluetooth0")
	d.closeAll()
	step("all closes", false, "tray0")
	d.open(core.PanelHub, false)
	d.open(core.PanelTray, false)
	d.Page, d.Calendar = "sound", true
	step("in the hub", false, "sound1", "tray1")
	d.close(core.PanelHub)
	if len(d.Open) != 0 || d.Page != "" || d.Calendar {
		t.Errorf("the hub leaves %+v", d.UI)
	}
	step("the hub closes", false, "sound0", "tray0")

	// In order, one at a time, and all before the shell has ended.
	busy := make(chan struct{}, 1)
	var got []float64
	tl := teller{act: func(a core.Action) error {
		select {
		case busy <- struct{}{}:
		default:
			t.Error("two at once")
		}
		time.Sleep(ms)
		got = append(got, a.Value)
		<-busy
		return errors.New("nobody hears this")
	}}
	tl.wait(time.Second)
	for i := range 30 {
		tl.tell([]core.Action{{Value: float64(i)}})
	}
	tl.wait(5 * time.Second)
	if len(got) != 30 || !slices.IsSorted(got) {
		t.Errorf("told %v", got)
	}
}

// The switches and the notifications are in several panels, and one of those is open at a time. The overview stands alone.
func TestOnePanelAtATime(t *testing.T) {
	all := []string{core.PanelActions, core.PanelNews, core.PanelStatus, core.PanelSide, core.PanelHub}
	for _, a := range all {
		for _, b := range all {
			var d desk
			d.toggle(a)
			d.toggle(b)
			if want := b; a != b && !slices.Equal(d.Open, []string{want}) || a == b && len(d.Open) != 0 {
				t.Errorf("%s, then %s: %v", a, b, d.Open)
			}
		}
	}
	for _, c := range []struct{ open, want string }{
		{"launcher status", "launcher status"}, {"island actions", "island actions"}, {"status overflow", "status overflow"},
		{"launcher island dock hub", "hub"}, {"hub overflow", "hub overflow"}, {"hub launcher", "launcher"}, {"hub island", "island"}, {"overflow hub", "hub"},
	} {
		var d desk
		for _, p := range strings.Fields(c.open) {
			d.open(p, false)
		}
		if got := strings.Join(d.Open, " "); got != c.want {
			t.Errorf("%s: %s", c.open, got)
		}
	}
	for _, s := range core.Styles()[1:] { // the three keys, one after another and twice
		var d desk
		for _, m := range []core.KeyMsg{core.KeyActions, core.KeyNotices, core.KeyOverview, core.KeyActions, core.KeyActions} {
			d.toggle(core.KeyPanel(s, m))
		}
		if d.IsOpen(core.PanelActions) || d.IsOpen(core.PanelHub) {
			t.Errorf("%s: %v", s, d.Open)
		}
	}
}

// Text typed into the launcher survives a panel that only the pointer opened, and goes with the launcher.
func TestTypedTextStays(t *testing.T) {
	var d desk
	d.open(core.PanelLauncher, false)
	for _, r := range "note" {
		d.typed(r)
	}
	d.Sel = 2
	for _, p := range []string{core.PanelDock, core.PanelFly, core.PanelSide, core.PanelStatus} {
		if d.open(p, true); d.Query != "note" || d.Sel != 2 {
			t.Errorf("%s comes, and the launcher has %q", p, d.Query)
		}
	}
	if d.close(core.PanelLauncher); d.Query != "" || d.Sel != 0 {
		t.Errorf("under an open dock the text outlives the launcher: %q", d.Query)
	}
}

// Between two parts of the style the pointer has time, but not for ever.
func TestGapKeepsStyle(t *testing.T) {
	bottom, top, left := core.Rect{Y: 990, W: 1920, H: 90}, core.Rect{W: 1920, H: 40}, core.Rect{W: 90, H: 1080}
	for _, c := range []struct {
		what  string
		edge  string
		stand core.Rect
		at    core.Point
		stays time.Duration // it goes from then on
	}{
		{"between two parts", "bottom", bottom, core.Point{X: 500, Y: 1040}, 1300 * ms},
		{"just above it", "bottom", bottom, core.Point{X: 500, Y: 989}, 700 * ms},
		{"24 px above it", "bottom", bottom, core.Point{X: 500, Y: 966}, 700 * ms},
		{"farther", "bottom", bottom, core.Point{X: 500, Y: 965}, 400 * ms},
		{"on another screen", "bottom", bottom, core.Point{X: -5, Y: 980}, 400 * ms},
		{"B, between two tabs", "top", top, core.Point{X: 500, Y: 20}, 1300 * ms},
		{"B, just below", "top", top, core.Point{X: 500, Y: 63}, 700 * ms},
		{"B, farther", "top", top, core.Point{X: 500, Y: 64}, 400 * ms},
		{"C, beside the rail", "left", left, core.Point{X: 113, Y: 500}, 700 * ms},
		{"C, farther", "left", left, core.Point{X: 114, Y: 500}, 400 * ms},
		{"D has no strip", "", core.Rect{}, core.Point{X: 5, Y: 5}, 400 * ms},
	} {
		for since := leaveAfter; since <= 2*time.Second; since += 50 * ms { // nobody asks before
			if got := leaves(c.edge, c.stand, c.at, since); got != (since >= c.stays) {
				t.Errorf("%s, after %v: goes %v", c.what, since, got)
			}
		}
	}
	// 485 px from the dock to the search capsule: that is what has to count as between.
	f := scene.Build(core.Settings{Style: core.Float}, core.Screen{W: 1920, H: 1080, Scale: 1}, demo.State(time.Now()), core.UI{Called: true})
	if !f.Place.Contains(core.Point{X: 500, Y: 1040}) || f.Place.Contains(core.Point{X: 500, Y: 900}) {
		t.Errorf("the style stands in %v", f.Place)
	}
}

// A close button that comes up under the pointer takes no click before anyone could see it. Its window does.
func TestYoungButton(t *testing.T) {
	click := func(k string) *core.Action { return &core.Action{Kind: k} }
	s := core.Surface{R: box2(0, 0, 300, 200), Root: &core.Node{ID: "root", R: box2(0, 0, 300, 200), Kids: []*core.Node{
		{ID: "w:1", R: box2(0, 0, 100, 100), Click: click("window"), Kids: []*core.Node{{ID: "in", R: box2(0, 0, 100, 100), Kids: []*core.Node{{ID: "w:1/x", R: box2(70, 70, 36, 36), Click: click("closeWindow")}}}}},
		{ID: "w:2", R: box2(150, 0, 100, 100), Click: click("window")},
	}}}
	ps := placesOf(s, nil)
	x := hit(ps, core.Point{X: 90, Y: 90})
	if ps[x].Key != "w:1/x" {
		t.Fatalf("on %s", ps[x].Key)
	}
	young := func(k string) bool { return k == "w:1/x" }
	if i := meant(ps, x, young); i < 0 || ps[i].Key != "w:1" {
		t.Errorf("a young button: node %d", i)
	}
	if i := meant(ps, x, func(string) bool { return false }); i != x {
		t.Error("an old one isn't meant")
	}
	if meant(ps, -1, young) != -1 {
		t.Error("nothing is something")
	}
	if b := buttonsIn(ps, "w:1"); len(b) != 1 || !b["w:1/x"] {
		t.Errorf("buttons in it: %v", b)
	}
	// Let go on what wasn't there at the press: still a click on what was pressed.
	for _, c := range []struct {
		press string
		had   map[string]bool
		want  bool
	}{{"w:1", nil, true}, {"w:1", map[string]bool{"w:1/x": true}, false}, {"w:1/x", nil, true}, {"w:2", nil, false}, {"", nil, false}} {
		if got := released(ps, x, c.press, c.had); got != c.want {
			t.Errorf("pressed on %q, let go on the x: %v", c.press, got)
		}
	}
	if released(ps, -1, "w:1", nil) {
		t.Error("let go on nothing")
	}
}

// A failed click says why in words for people, and the log has none of them.
func TestSentence(t *testing.T) {
	for _, c := range []struct {
		err        error
		want, logs string
	}{
		{errors.New("that app is gone"), "That app is gone", "refused"},
		{errors.New("Windows doesn't let apps switch radios (Settings, Privacy & security, Radios)"), "Windows doesn't let apps switch radios (Settings, Privacy & security, Radios)", "refused"},
		{syscall.Errno(5), "That didn't work. Windows gave no reason", "Windows' error 5"},
		{fmt.Errorf("activate: %w", syscall.Errno(1400)), "That didn't work. Windows gave no reason", "Windows' error 1400"},
		{errors.New("SetVolume: 0x80070005"), "That didn't work. Windows gave no reason", "a call of Windows failed"},
		{errors.New(`no window "Secret plans"`), "That didn't work. Windows gave no reason", "refused"},
		{errors.Join(errors.New("one"), errors.New("two")), "That didn't work. Windows gave no reason", "refused"},
		{errors.New("élan"), "Élan", "refused"},
		{core.ErrTaskbar, "This needs Windows' own taskbar", "it needs Windows' own taskbar"},
	} {
		if got := sentence(c.err); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
		if got := errClass(c.err); got != c.logs {
			t.Errorf("the log has %q, want %q", got, c.logs)
		}
	}
}

// A missing switch takes the pointer, to say why. A click on it does nothing.
func TestTipTakesPointer(t *testing.T) {
	if !canHit(&core.Node{Tip: true}) || canHit(&core.Node{}) {
		t.Error("a node that only has a tip isn't noticed")
	}
}

// Behind the edge of the main screen another one may begin.
func TestBeyond(t *testing.T) {
	mon := box4{0, 0, 1920, 1080}
	for edge, r := range map[string]box4{"top": {900, 0, 1020, 8}, "bottom": {900, 1072, 1020, 1080}, "left": {0, 480, 8, 600}, "right": {1918, 48, 1920, 1000}} {
		for _, p := range beyond(edge, r, mon) {
			if mon.has(p[0], p[1]) || !(box4{-1, -1, 1921, 1081}).has(p[0], p[1]) {
				t.Errorf("%s: %v", edge, p)
			}
		}
	}
}
