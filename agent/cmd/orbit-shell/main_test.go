// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
)

// A measurement of a shell nobody sees is no measurement.
func TestUnseen(t *testing.T) {
	for _, c := range []struct{ hidden, shown, ok bool }{{false, true, true}, {true, true, false}, {true, false, false}, {false, false, false}} {
		if why := unseen(c.hidden, c.shown); (why == "") != c.ok {
			t.Errorf("hidden %v, shown %v: %q", c.hidden, c.shown, why)
		}
	}
	w := &worker{seen: &onlooker{ever: map[string]bool{}}}
	w.Alone, w.Scene = true, w.seen.scene
	*data = t.TempDir()
	defer w.Stop()
	if err := w.open(core.Float, false); err != nil {
		t.Fatal(err)
	}
	w.shell().Hide(true)
	if !eventually(func() bool { return w.shell().Stats().Hidden && !anyShown() }) {
		t.Fatal("it doesn't hide")
	}
	if w.unseen() == "" {
		t.Error("a hidden shell would be measured")
	}
}

// The wrong size of DWM_TIMING_INFO said that the screen was off, always.
func TestComposing(t *testing.T) {
	procDwmFlush.Call()
	from := time.Now()
	for range 5 {
		procDwmFlush.Call()
	}
	if locked() || time.Since(from) < 5*time.Millisecond {
		t.Skip("the PC is locked or the display is off")
	}
	if !composing() || !visible() {
		t.Error("Windows draws frames, and the tool says it doesn't")
	}
}

// An edge a pixel off is at rest, two pixels off it still moves.
func TestDiffer(t *testing.T) {
	edge := func(at int) []float64 {
		p := make([]float64, 50)
		for i := at; i < 50; i++ {
			p[i] = 200
		}
		return p
	}
	if differ(edge(20), edge(20), 0) || !differ(edge(20), edge(21), 0) {
		t.Error("without slack")
	}
	if differ(edge(20), edge(21), 1) || differ(edge(21), edge(20), 1) || !differ(edge(20), edge(22), 1) {
		t.Error("with a pixel of slack")
	}
	faint := edge(20)
	for i := range faint {
		faint[i] += 5
	}
	if differ(faint, edge(20), 0) {
		t.Error("a shade is no movement")
	}
}

// Half a tab is told from a whole one, and a button that a list has scrolled away isn't clicked.
func TestLooksAtPanels(t *testing.T) {
	whole := []rect{{10, 0, 90, 40}}
	if wrong, drawn := tabsWrong(tabShots(200, whole, nil), tabShots(0, whole, nil), whole); len(wrong) != 0 || !strings.HasPrefix(drawn, "10 to 90 ") {
		t.Errorf("a whole one: %q, %q", wrong, drawn)
	}
	half := []rect{{10, 0, 50, 40}}
	if wrong, _ := tabsWrong(tabShots(200, half, nil), tabShots(0, half, nil), whole); len(wrong) == 0 {
		t.Error("half a tab is taken for a whole one")
	}
	if wrong, _ := tabsWrong(tabShots(200, nil, nil), tabShots(0, nil, nil), whole); len(wrong) == 0 {
		t.Error("nothing is taken for a tab")
	}
	row := func(id string, y float64) *core.Node {
		return &core.Node{ID: id, R: core.Rect{Y: y, W: 50, H: 40}, Click: &core.Action{Kind: "page", ID: id}}
	}
	f := core.Frame{Surfaces: []core.Surface{{ID: "p", R: core.Rect{X: 100, Y: 200, W: 50, H: 60}, Root: &core.Node{ID: "r", R: core.Rect{W: 50, H: 60}, Scroll: true, Kids: []*core.Node{row("wifi", 0), row("sound", 50)}}}}}
	if at, ok := spotOf(f, clicks("page", "wifi")); !ok || at != (core.Point{X: 125, Y: 220}) {
		t.Errorf("wifi at %v, %v", at, ok)
	}
	if at, ok := spotOf(f, clicks("page", "sound")); ok {
		t.Errorf("what is scrolled away is at %v", at)
	}
}

// What -check styles does with the keys, the pages and the menu on an app, in every style. Only while the PC is locked: the panels take the keyboard, and the check
// itself is for the rest of the time.
func TestKeysAndPages(t *testing.T) {
	if visible() {
		t.Skip("the PC is in use: orbit-shell -check styles does this")
	}
	for _, s := range core.Styles()[1:] {
		w := &worker{seen: &onlooker{ever: map[string]bool{}}}
		w.Alone, w.Scene = true, w.seen.scene
		*data = t.TempDir()
		if err := w.open(s, false); err != nil {
			t.Fatal(err)
		}
		r := styleResult{}
		if w.shell().Stats().Hidden {
			t.Skip("a full-screen app is in front")
		}
		w.keys(s, &r, func(format string, a ...any) { t.Errorf(string(s)+": "+format, a...) })
		w.menu(s, &r, func(format string, a ...any) { t.Errorf(string(s)+": "+format, a...) })
		if len(r.Keys) != 3 || len(r.Pages) != 3 || !r.Numbers || !r.Menu {
			t.Errorf("%s: %+v", s, r)
		}
		w.Stop()
	}
}

// What the shell makes ahead isn't on the screen: a check that took it for that looked for buttons where nothing is.
func TestOnlooker(t *testing.T) {
	o := &onlooker{ever: map[string]bool{}}
	set, sc, st := core.Settings{Style: core.Float, Rest: core.RestSmall}, core.Screen{W: 1536, H: 864, Scale: 1.25}, demo.State(time.Now())
	o.scene(set, sc, st, core.UI{})
	_, _, want := o.now()
	if f := o.scene(set, sc, st, core.UI{Called: true, Ahead: true, Open: []string{core.PanelLauncher}}); len(f.Surfaces) <= len(want.Surfaces) {
		t.Errorf("made ahead: %d surfaces", len(f.Surfaces))
	}
	if _, ui, f := o.now(); ui.In() || len(f.Surfaces) != len(want.Surfaces) || o.wasOpen(core.PanelLauncher) {
		t.Errorf("it takes what is made ahead for what shows: %+v", ui)
	}
	o.scene(set, sc, st, core.UI{Called: true})
	if _, ui, _ := o.now(); !ui.In() {
		t.Error("it misses what shows")
	}
	// The renderer opens the panel over the dock for no app; the pictures put one in.
	o.pointAt("web")
	o.scene(set, sc, st, core.UI{Open: []string{core.PanelFly}})
	if _, ui, f := o.now(); ui.FlyApp != "web" || !slices.ContainsFunc(f.Surfaces, func(s core.Surface) bool { return s.ID == core.PanelFly }) {
		t.Errorf("pointed at, it has the panel of %q and %d surfaces", ui.FlyApp, len(f.Surfaces))
	}
	o.scene(set, sc, st, core.UI{Open: []string{core.PanelFly}, FlyApp: "term"})
	if _, ui, _ := o.now(); ui.FlyApp != "term" {
		t.Errorf("the pointer's own app becomes %q", ui.FlyApp)
	}
}

// A capsule that is a button has others in it, at either end: the check has to click where the capsule itself is meant.
func TestButtons(t *testing.T) {
	in := func(id, opens string, x, w float64) *core.Node {
		return &core.Node{ID: id, R: core.Rect{X: x, Y: 8, W: w, H: 36}, Toggle: opens}
	}
	root := &core.Node{ID: "tray", R: core.Rect{W: 200, H: 52}, Toggle: core.PanelStatus, Kids: []*core.Node{in("more", core.PanelTray, 8, 36), in("bell", core.PanelStatus, 156, 36)}}
	f := core.Frame{Surfaces: []core.Surface{{ID: "tray", R: core.Rect{X: 1000, Y: 500, W: 200, H: 52}, Root: root}}}
	want := map[string][2]float64{core.PanelStatus: {1044, 1156}, core.PanelTray: {1008, 1044}}
	got := buttons(f)
	for _, b := range got {
		if r := want[b.panel]; b.at.X < r[0] || b.at.X >= r[1] || b.at.Y < 508 || b.at.Y >= 544 {
			t.Errorf("%s is clicked at %v, not between %v", b.panel, b.at, r)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d buttons", len(got))
	}
}

// The time changes with the minute: an opening that was watched then seemed to move until the end.
func TestUntilStill(t *testing.T) {
	minute := time.Date(2026, 12, 29, 8, 17, 0, 0, time.Local)
	for _, at := range []time.Duration{0, 100 * time.Millisecond, 20 * time.Second, 59 * time.Second, 59500 * time.Millisecond, 59999 * time.Millisecond} {
		from := minute.Add(at)
		from = from.Add(untilStill(from))
		if to := from.Add(watchFor); !from.Truncate(time.Minute).Equal(to.Truncate(time.Minute)) || from.Sub(from.Truncate(time.Minute)) < 300*time.Millisecond {
			t.Errorf("%v: watched from %v to %v", at, from, to)
		}
	}
	if untilStill(minute.Add(20*time.Second)) != 0 {
		t.Error("it waits in the middle of a minute")
	}
}

// tabShots are made-up pictures of the top of a screen: tabs with their shadow, letters and round lower corners over a desktop of one grey. At
// rest the notch is there. spoil changes the picture with the tabs in.
func tabShots(back uint8, tabs []rect, spoil func(img *image.RGBA)) topShot {
	const wide, high = 700, 40 + tabBelow
	paint := func(img *image.RGBA, r rect, c color.RGBA) {
		for y := r.t; y < r.b; y++ {
			for x := r.l; x < r.r; x++ {
				img.SetRGBA(int(x), int(y), c)
			}
		}
	}
	desk := func() *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, wide, high))
		paint(img, rect{0, 0, wide, high}, color.RGBA{back, back, back, 255})
		return img
	}
	before, now := desk(), desk()
	paint(before, rect{290, 0, 410, 6}, color.RGBA{5, 5, 8, 255})
	for _, r := range tabs {
		for d := int32(20); d > 0; d-- { // black at 35 % beside the tab, less farther off
			v := uint8(float64(back) * (1 - 0.35*float64(20-d)/20))
			paint(now, rect{max(0, r.l-d), 0, min(wide, r.r+d), min(high, r.b+d)}, color.RGBA{v, v, v, 255})
		}
	}
	for i, r := range tabs {
		c := color.RGBA{70, 70, 90, 255}
		if back < 128 {
			c = color.RGBA{24, 24, 34, 255}
		}
		if i == 1 {
			c = color.RGBA{5, 5, 8, 255}
		}
		paint(now, r, c)
		paint(now, rect{r.l + 14, 12, r.l + 26, 28}, color.RGBA{255, 255, 255, 255}) // an icon
		for y := range int32(12) {                                                   // the corners below
			cut := 12 - y
			paint(now, rect{r.l, r.b - y - 1, r.l + max(0, cut-6), r.b - y}, color.RGBA{back, back, back, 255})
			paint(now, rect{r.r - max(0, cut-6), r.b - y - 1, r.r, r.b - y}, color.RGBA{back, back, back, 255})
		}
	}
	if spoil != nil {
		spoil(now)
	}
	return topShot{back: float64(back), before: before, now: now}
}

// The judgement on style B's tabs: right ones pass, and each thing the user would see fails.
func TestTabsAreMeasured(t *testing.T) {
	tabs := []rect{{14, 0, 200, 40}, {280, 0, 420, 40}, {500, 0, 686, 40}}
	judge := func(back uint8, now []rect, spoil func(back uint8, img *image.RGBA)) topShot {
		return tabShots(back, now, func(img *image.RGBA) {
			if spoil != nil {
				spoil(back, img)
			}
		})
	}
	row := func(img *image.RGBA, y, from, to int, v uint8) {
		for x := from; x < to; x++ {
			img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	moved := func(change func([]rect)) []rect { l := slices.Clone(tabs); change(l); return l }
	for name, c := range map[string]struct {
		now   []rect
		spoil func(back uint8, img *image.RGBA)
		says  string // "" all is right
	}{
		"all right": {tabs, nil, ""},
		"icons as bright as the desktop, and an app's mark in the middle": {tabs, func(_ uint8, img *image.RGBA) {
			for x := 24; x < 190; x++ {
				if x%36 < 28 {
					for y := 7; y < 33; y++ {
						img.SetRGBA(x, y, color.RGBA{255, 190, 80, 255})
					}
				}
			}
			for y := 35; y < 38; y++ {
				row(img, y, 100, 114, 255)
			}
		}, ""},
		"nothing but its edges and its mark": {tabs, func(back uint8, img *image.RGBA) {
			for y := 1; y < 40; y++ {
				row(img, y, 18, 196, back)
			}
		}, "tab 1 "},
		"a pixel off":        {moved(func(l []rect) { l[0].r--; l[2].l++ }), nil, ""}, // rounding
		"a gap of one row":   {tabs, func(back uint8, img *image.RGBA) { row(img, 0, 0, 700, back) }, "1 rows of the desktop"},
		"a gap over one tab": {tabs, func(back uint8, img *image.RGBA) { row(img, 0, 500, 686, back) }, "tab 3: 1 rows"},
		"a gap of three rows": {tabs, func(back uint8, img *image.RGBA) {
			for y := range 3 {
				row(img, y, 280, 420, back)
			}
		}, "tab 2: 3 rows"},
		"round corners at the top": {tabs, func(back uint8, img *image.RGBA) {
			for y := range 6 {
				row(img, y, 14, 14+6-y+4, back)
			}
		}, "tab 1: "},
		"a dark line between them":   {tabs, func(_ uint8, img *image.RGBA) { row(img, 39, 0, 700, 40) }, "between the tabs"},
		"a bright line between them": {tabs, func(_ uint8, img *image.RGBA) { row(img, 0, 200, 280, 235) }, "between the tabs"},
		"a faint line between them":  {tabs, func(back uint8, img *image.RGBA) { row(img, 38, 200, 280, back+12) }, "over the black desktop"},
		"one bar as wide as all":     {[]rect{{14, 0, 686, 40}}, nil, "between the tabs"},
		"one is missing":             {tabs[:2], nil, "tab 3"},
		"too narrow":                 {moved(func(l []rect) { l[0].r -= 12 }), nil, "tab 1 is drawn from 14 to 188"},
		"too wide":                   {moved(func(l []rect) { l[2].l -= 6 }), nil, "tab 3 is drawn from 494"},
		"not high enough":            {moved(func(l []rect) { l[1].b = 30 }), nil, "tab 2 isn't 40 high"},
		"too high":                   {moved(func(l []rect) { l[1].b = 46 }), nil, "tab 2 isn't 40 high"},
	} {
		wrong, drawn := tabsWrong(judge(200, c.now, c.spoil), judge(0, c.now, c.spoil), tabs)
		if all := strings.Join(wrong, "; "); c.says == "" && all != "" || c.says != "" && !strings.Contains(all, c.says) {
			t.Errorf("%s: %q, want %q (%s)", name, all, c.says, drawn)
		}
	}
	// What was there before is another program's.
	light, dark := tabShots(200, tabs, nil), tabShots(0, tabs, nil)
	for _, s := range []topShot{light, dark} {
		row(s.before, 20, 220, 260, 120)
		row(s.now, 20, 220, 260, 120)
	}
	if wrong, _ := tabsWrong(light, dark, tabs); len(wrong) != 0 {
		t.Errorf("another program's line: %q", wrong)
	}
	// A frame that wants a gap itself is no measure.
	if wrong, _ := tabsWrong(light, dark, []rect{{14, 1, 200, 41}}); len(wrong) == 0 {
		t.Error("a tab a row below the edge is as wanted")
	}
}

// What see() watches for each opening lies on something that this opening brings, in every style and form at rest.
func TestWatchesWhatOpens(t *testing.T) {
	st := demo.Heavy(time.Now())
	for _, sc := range []core.Screen{{W: 1536, H: 864, Scale: 1.25}, {W: 1920, H: 1080, Scale: 1}} {
		for _, s := range core.Styles()[1:] {
			for _, r := range []core.Rest{core.RestNotch, core.RestSmall, core.RestAlways, core.RestNone, core.RestClear} {
				set := core.Settings{Style: s, Rest: r}
				idle := scene.Build(set, sc, st, core.UI{})
				list := opens(s, r)
				if len(list) != len(openWith[s]) {
					t.Errorf("%s, %s: %v", s, r, list)
				}
				for _, p := range list {
					at, ok := standsAt(scene.Build(set, sc, st, core.UI{Open: []string{p}}), p)
					if !ok {
						t.Errorf("%s, %s: %s has no surface", s, r, p)
					}
					if slices.ContainsFunc(idle.Surfaces, func(su core.Surface) bool { return su.R == at }) {
						t.Errorf("%s, %s: %s is watched at %v, where the same stands at rest", s, r, p, at)
					}
				}
			}
		}
	}
	if !slices.Contains(openWith[core.Bar], core.PanelDock) {
		t.Error("opens changes the list that all share")
	}
}

// An opening that nothing was seen of says what is known of it.
func TestWhyUnseen(t *testing.T) {
	from := time.Now()
	win := func(h uintptr) ownWindow { return ownWindow{h: h, draws: true} }
	side := core.Frame{Surfaces: []core.Surface{{ID: core.PanelSide}}}
	of := core.PerfReport{Interactions: []core.ActJSON{
		{At: from.Add(time.Second).Format(time.RFC3339Nano), Kind: "open", What: "side", By: "agent", Cut: 700},
		{At: from.Add(-time.Minute).Format(time.RFC3339Nano), Kind: "close", What: "launcher"}},
		Stalls: []core.StallJSON{{At: from.Add(time.Second).Format(time.RFC3339Nano), Turn: "timer make", Took: 41}}}
	opened := core.UI{Open: []string{core.PanelSide}}
	for i, c := range []struct {
		panel   string
		ui, now core.UI
		f       core.Frame
		was, is []ownWindow
		of      core.PerfReport
		says    []string
	}{
		{core.PanelSide, core.UI{}, opened, side, []ownWindow{win(1), win(2)}, []ownWindow{win(3)}, of,
			[]string{"closed before and is open now", "has the panel", "was made again", "open side by agent", "unfinished 700 ms", "timer make"}},
		{core.PanelSide, opened, core.UI{Hidden: true}, core.Frame{}, []ownWindow{win(1), win(2)}, []ownWindow{win(2)}, core.PerfReport{},
			[]string{"open before and is closed now", "is hidden", "no such panel", "wasn't made again", "has nothing of it"}},
		{"in from the notch", core.UI{}, core.UI{Called: true}, side, nil, nil, core.PerfReport{}, []string{"closed before and is open now", "wasn't made again"}},
	} {
		why := whyUnseen(c.panel, c.ui, c.now, c.f, c.was, c.is, c.of, from)
		for _, x := range c.says {
			if !strings.Contains(why, x) {
				t.Errorf("%d: %q is not in %q", i, x, why)
			}
		}
		if strings.Contains(why, "close launcher") {
			t.Errorf("%d: what was before is in it: %q", i, why)
		}
	}
}

// What the installed tests look for in style B, on a real shell with made-up content: the notch alone at rest, then the three tabs, and a click
// where they click opens the quick actions.
func TestTabParts(t *testing.T) {
	w := &worker{seen: &onlooker{ever: map[string]bool{}}}
	w.Alone, w.Scene = true, w.seen.scene
	*data = t.TempDir()
	defer w.Stop()
	if err := w.open(core.Bar, false); err != nil {
		t.Fatal(err)
	}
	me := windows.GetCurrentProcessId()
	mon, _ := primary()
	if !eventually(func() bool { return slowAtRest("bar", parts(me), mon) }) {
		t.Fatalf("at rest it shows %v", parts(me))
	}
	pressHotkey()
	if !eventually(func() bool { _, _, in := slowParts("bar", parts(me), mon); return in }) {
		t.Fatalf("the shortcut brings %v", parts(me))
	}
	time.Sleep(700 * time.Millisecond)
	l := parts(me)
	sc, _, _ := w.seen.now()
	if why := notTabs(l, mon, sc.Scale); why != "" {
		t.Errorf("%s: %v", why, l)
	}
	x, y, _ := slowParts("bar", l, mon)
	if !tap(me, x, y) || !eventually(func() bool { return w.ui().IsOpen(core.PanelActions) }) {
		t.Errorf("a click at %d, %d of %v opens %v", x, y, l, w.ui().Open)
	}
	tap(me, x, y)
	if !eventually(func() bool { return len(w.ui().Open) == 0 }) {
		t.Errorf("a second click leaves %v open", w.ui().Open)
	}
	if !within(5*time.Second, func() bool { return slowAtRest("bar", parts(me), mon) }) {
		t.Errorf("unused for 5 s it still shows %v", parts(me))
	}
}
