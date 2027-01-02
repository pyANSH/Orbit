// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"errors"
	"runtime"
	"slices"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
)

// The rules of how the shell answers the pointer and the windows, without Windows.

// The style gives way to a window at once and comes back when its place was free for half a second without a break.
func TestCoverRule(t *testing.T) {
	type look struct {
		at     time.Duration
		window bool
		on     bool
		again  time.Duration
	}
	for name, looks := range map[string][]look{
		"free from the start":       {{1, false, false, 0}, {900 * ms, false, false, 0}},
		"a window, and it goes":     {{1, true, true, 0}, {200 * ms, false, true, 500 * ms}, {700 * ms, false, false, 0}},
		"looked at too soon":        {{1, true, true, 0}, {200 * ms, false, true, 500 * ms}, {350 * ms, false, true, 350 * ms}, {699 * ms, false, true, 1 * ms}, {700 * ms, false, false, 0}},
		"another window in between": {{1, true, true, 0}, {200 * ms, false, true, 500 * ms}, {600 * ms, true, true, 0}, {700 * ms, false, true, 500 * ms}, {1199 * ms, false, true, 1 * ms}, {1200 * ms, false, false, 0}},
		"and a new one later":       {{1, true, true, 0}, {200 * ms, false, true, 500 * ms}, {800 * ms, false, false, 0}, {810 * ms, true, true, 0}},
		"free when the clock began": {{0, true, true, 0}, {0, false, true, 500 * ms}, {501 * ms, false, false, 0}},
	} {
		var c cover
		for _, l := range looks {
			if again := c.look(l.window, l.at); c.on != l.on || again != l.again {
				t.Errorf("%s, at %v: covered %v, looked at again in %v; want %+v", name, l.at, c.on, again, l)
			}
		}
	}
}

func TestStaysCalled(t *testing.T) {
	for _, c := range []struct {
		what     string
		on, held bool
		open     []string
		want     bool
	}{
		{"nobody is there", false, false, nil, false},
		{"the pointer is on it", true, false, nil, true},
		{"a slider is held", false, true, nil, true},
		{"its launcher is open", false, false, []string{core.PanelLauncher}, true},
		{"C's sidecar stands alone", false, false, []string{core.PanelSide}, false},
		{"and so does the overview", false, false, []string{core.PanelHub}, false},
	} {
		if got := staysCalled(c.on, c.held, c.open); got != c.want {
			t.Errorf("%s: %v", c.what, got)
		}
	}
}

// A window that ends above the style touches its place with nothing but the border that nobody sees.
func TestInvisibleBorder(t *testing.T) {
	place := box4{0, 990, 1920, 1080}
	for _, c := range []struct {
		what          string
		window, frame box4
		ok, want      bool
	}{
		{"only its border reaches in", box4{93, 100, 907, 997}, box4{100, 100, 900, 990}, true, false},
		{"it reaches in itself", box4{93, 100, 907, 998}, box4{100, 100, 900, 991}, true, true},
		{"maximised", box4{-8, -8, 1928, 1088}, box4{0, 0, 1920, 1080}, true, true},
		{"Windows doesn't say", box4{93, 100, 907, 997}, box4{}, false, true},
		{"Windows says nothing of use", box4{93, 100, 907, 997}, box4{}, true, true},
		{"a window without a size", box4{500, 1000, 500, 1000}, box4{}, true, false},
	} {
		if got := covers(shows(c.window, c.frame, c.ok), place, 0, "Notepad"); got != c.want {
			t.Errorf("%s: %v", c.what, got)
		}
	}
}

func TestWaitAt(t *testing.T) {
	for _, c := range []struct {
		what   string
		style  core.Style
		panel  string
		notch  bool
		wait   time.Duration
		passes time.Duration // with another screen behind the edge
	}{
		{"A's handle", core.Float, "", true, 80 * ms, 90 * ms},
		{"B's handle", core.Bar, "", true, 150 * ms, 150 * ms},
		{"C's handle", core.Rail, "", true, 80 * ms, 90 * ms},
		{"A's edge", core.Float, "", false, 150 * ms, 150 * ms},
		{"B's edge", core.Bar, "", false, 150 * ms, 150 * ms},
		{"C's edge", core.Rail, "", false, 150 * ms, 150 * ms},
		{"C's right edge", core.Rail, core.PanelSide, false, 220 * ms, 220 * ms},
		{"D's bead", core.Hub, core.PanelHub, true, 45 * ms, 45 * ms},
		{"D's edge", core.Hub, core.PanelHub, false, 60 * ms, 90 * ms},
	} {
		if got := waitAt(c.style, c.panel, c.notch, false); got != c.wait {
			t.Errorf("%s: %v", c.what, got)
		}
		if got := waitAt(c.style, c.panel, c.notch, true); got != c.passes {
			t.Errorf("%s, a screen behind it: %v", c.what, got)
		}
	}
}

// A tap on the handle goes to the window below. A style that comes over the very place has to let it get there first.
func TestTapWait(t *testing.T) {
	for _, style := range []core.Style{core.Float, core.Bar, core.Rail} {
		f := scene.Build(core.Settings{Style: style}, core.Screen{W: 1920, H: 1080, Scale: 1}, demo.State(time.Now()), core.UI{Called: true})
		i := slices.IndexFunc(f.Surfaces, func(s core.Surface) bool { return s.Root.Call })
		if i < 0 {
			t.Fatalf("%s: no handle", style)
		}
		over := slices.ContainsFunc(f.Surfaces, func(s core.Surface) bool { return !s.Root.Call && !overlap(s.R, f.Surfaces[i].R).Empty() })
		if wait := tapWait(style); wait > 0 != over || wait > 150*ms {
			t.Errorf("%s: it waits %v, and comes over its handle: %v", style, wait, over)
		}
	}
}

// A pointer that goes along the edge never stays long enough; one that stands, or is on the handle, does.
func TestDwelling(t *testing.T) {
	p := func(x, y float64) core.Point { return core.Point{X: x, Y: y} }
	type look struct {
		on    spotAt
		at    core.Point
		again bool
	}
	for _, c := range []struct {
		what  string
		d     dwelling
		looks []look
	}{
		{"it stands, a hand trembles", dwelling{"bottom", onEdge, p(500, 1079)}, []look{{onEdge, p(506, 1079), false}, {onEdge, p(494, 1078), false}}},
		{"it goes along", dwelling{"bottom", onEdge, p(500, 1079)}, []look{{onEdge, p(507, 1079), true}, {onEdge, p(512, 1079), false}, {onEdge, p(514, 1079), true}}},
		{"slowly all the same", dwelling{"top", onEdge, p(500, 0)}, []look{{onEdge, p(503, 0), false}, {onEdge, p(506, 0), false}, {onEdge, p(509, 0), true}}},
		{"along the left edge", dwelling{"left", onEdge, p(0, 300)}, []look{{onEdge, p(1, 306), false}, {onEdge, p(0, 307), true}}},
		{"across it is no going along", dwelling{"left", onEdge, p(0, 300)}, []look{{onEdge, p(30, 300), false}}},
		{"on the handle it may move", dwelling{"bottom", onNotch, p(910, 1075)}, []look{{onNotch, p(1010, 1079), false}}},
		{"from the edge onto the handle", dwelling{"bottom", onEdge, p(899, 1079)}, []look{{onNotch, p(901, 1079), true}, {onNotch, p(960, 1079), false}}},
		{"and off it again", dwelling{"bottom", onNotch, p(901, 1079)}, []look{{onEdge, p(899, 1079), true}, {onEdge, p(899, 1079), false}}},
		{"away and back", dwelling{"bottom", onNotch, p(960, 1079)}, []look{{offEdge, p(960, 900), true}, {offEdge, p(960, 900), true}, {onNotch, p(960, 1079), true}, {onNotch, p(960, 1079), false}}},
	} {
		for i, l := range c.looks {
			if got := c.d.moved(l.on, l.at); got != l.again {
				t.Errorf("%s, look %d: begins anew %v", c.what, i, got)
			}
		}
	}
}

func TestMiddleClick(t *testing.T) {
	node := func(a core.Action) *core.Node { return &core.Node{ID: "n", Click: &a} }
	for _, c := range []struct {
		what string
		n    *core.Node
		want *core.Action
	}{
		{"nothing", nil, nil},
		{"glass", &core.Node{ID: "dock"}, nil},
		{"a button that opens a panel", &core.Node{ID: "orb", Toggle: core.PanelLauncher}, nil},
		{"an app in the dock", node(core.Action{Kind: "app", ID: "web"}), &core.Action{Kind: "app", ID: "web", Arg: "new"}},
		{"an app in the launcher", node(core.Action{Kind: "app", ID: "web", Arg: "show"}), &core.Action{Kind: "app", ID: "web", Arg: "new"}},
		{"a preview", node(core.Action{Kind: "window", ID: "77"}), &core.Action{Kind: "closeWindow", ID: "77"}},
		{"the x on it", node(core.Action{Kind: "closeWindow", ID: "77"}), &core.Action{Kind: "closeWindow", ID: "77"}},
		{"a switch", node(core.Action{Kind: "switch", ID: "wifi", Value: 1}), nil},
		{"another program's icon", node(core.Action{Kind: "tray", ID: "x"}), nil},
	} {
		got := middleClick(c.n)
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: %+v, want %+v", c.what, got, c.want)
		}
	}
}

// The wheel changes the volume on the status of each style as the scene has it, and nowhere else.
func TestTurnsVolume(t *testing.T) {
	sc := core.Screen{W: 1920, H: 1080, Scale: 1}
	for style, want := range map[core.Style][]string{core.Float: {"tray"}, core.Bar: {"tray"}, core.Rail: {"rail/status"}, core.Hub: nil} {
		ui := core.UI{Called: true}
		if style == core.Hub {
			ui.Open = []string{core.PanelHub}
		}
		var found []string
		for _, s := range scene.Build(core.Settings{Style: style}, sc, demo.State(time.Now()), ui).Surfaces {
			ps := placesOf(s, nil)
			for _, p := range ps {
				on := slices.Contains(want, p.Key)
				if on {
					found = append(found, p.Key)
				}
				m := core.Point{X: p.r.X + p.r.W/2, Y: p.r.Y + p.r.H/2}
				if !p.r.Empty() && (on || p.Parent == "" && s.ID != "tray") && turnsVolume(s.ID, ps, m) != (on || s.ID == "rail" && isOver(ps, "rail/status", m)) {
					t.Errorf("%s: on %s in %s the wheel turns the volume: %v", style, p.Key, s.ID, !on)
				}
			}
		}
		if !slices.Equal(found, want) {
			t.Errorf("%s: the status is %q in the scene, not %q", style, found, want)
		}
	}
}

func isOver(ps []place, key string, p core.Point) bool {
	i := at(ps, key)
	return i >= 0 && ps[i].r.Contains(p)
}

func TestTurned(t *testing.T) {
	for _, c := range []struct {
		what    string
		l       core.Level
		notches float64
		v       float64
		ok      bool
		line    string
	}{
		{"up", core.Level{Value: 0.41, OK: true}, 1, 0.45, true, "Volume 45 %"},
		{"down", core.Level{Value: 0.41, OK: true}, -1, 0.37, true, "Volume 37 %"},
		{"three at once", core.Level{Value: 0.5, OK: true}, 3, 0.62, true, "Volume 62 %"},
		{"to the top", core.Level{Value: 0.98, OK: true}, 1, 1, true, "Volume 100 %"},
		{"to nothing", core.Level{Value: 0.02, OK: true}, -1, 0, true, "Volume 0 %"},
		{"muted, down", core.Level{Value: 0.4, OK: true, Muted: true}, -1, 0.4, false, ""},
		{"muted, up", core.Level{Value: 0.4, OK: true, Muted: true}, 1, 0.44, true, "Volume 44 %"},
		{"the PC has none", core.Level{Value: 0.4}, 1, 0.4, false, ""},
	} {
		v, ok := turned(c.l, c.notches)
		if ok != c.ok || v-c.v > 1e-9 || c.v-v > 1e-9 {
			t.Errorf("%s: %v %v", c.what, v, ok)
		}
		if ok && volumeLine(v) != c.line {
			t.Errorf("%s: %q", c.what, volumeLine(v))
		}
	}
}

func TestKeysWait(t *testing.T) {
	for _, c := range []struct {
		byKey bool
		open  []string
		want  time.Duration
	}{
		{true, []string{core.PanelLauncher}, time.Millisecond},
		{true, []string{core.PanelHub}, time.Millisecond},
		{true, []string{core.PanelStatus, core.PanelLauncher}, time.Millisecond},
		{true, []string{core.PanelStatus}, 16 * ms}, // nobody types into it
		{false, []string{core.PanelLauncher}, 16 * ms},
		{true, nil, 16 * ms},
	} {
		if got := keysWait(c.byKey, c.open); got != c.want {
			t.Errorf("by a key %v, open %v: %v", c.byKey, c.open, got)
		}
	}
}

// However the shell's thread ends, it is cleaned up after, once, and the error is known.
func TestUntilOver(t *testing.T) {
	broken := errors.New("broken")
	for _, c := range []struct {
		what string
		f    func() error
		want string
	}{
		{"it returns", func() error { return nil }, ""},
		{"it fails", func() error { return broken }, "broken"},
		{"a panic", func() error { panic(broken) }, "broken"},
		{"a panic without an error", func() error { panic("words") }, "words"},
		{"Goexit", func() error { runtime.Goexit(); return nil }, errThread.Error()},
	} {
		got, times, done := error(nil), 0, make(chan struct{})
		go func() {
			defer close(done)
			untilOver(c.f, func(err error) { got = err; times++ })
		}()
		<-done
		if times != 1 || c.want == "" && got != nil || c.want != "" && (got == nil || got.Error() != c.want) {
			t.Errorf("%s: cleaned up %d times, with %v", c.what, times, got)
		}
	}
}

func TestMayFly(t *testing.T) {
	for _, c := range []struct {
		style core.Style
		open  []string
		want  bool
	}{
		{core.Float, nil, true},
		{core.Float, []string{core.PanelFly}, true},
		{core.Float, []string{core.PanelActions}, false},
		{core.Bar, []string{core.PanelFly, core.PanelStatus}, false},
		{core.Rail, []string{core.PanelSide}, true},
		{core.Rail, []string{core.PanelLauncher}, false},
	} {
		if got := mayFly(c.style, c.open); got != c.want {
			t.Errorf("%v with %v open: %v", c.style, c.open, got)
		}
	}
}

// A click while the small form grows belongs to what stands at its place by then, never to what has just sunk.
func TestFrontmost(t *testing.T) {
	pill, bar, panel := []box4{{100, 0, 300, 40}}, []box4{{20, 0, 500, 50}}, []box4{{0, 0, 400, 400}}
	for _, c := range []struct {
		name string
		all  []layer
		want int
	}{
		{"nothing there", nil, -1},
		{"beside it", []layer{{takes: []box4{{300, 0, 400, 40}}}}, -1},
		{"the small form at rest", []layer{{takes: pill}}, 0},
		{"it sank, the whole one is there", []layer{{takes: pill, sunk: true, order: 9}, {takes: bar}}, 1},
		{"the other way round in the list", []layer{{takes: bar}, {takes: pill, sunk: true, order: 9}}, 0},
		{"it sank for nothing", []layer{{takes: pill, sunk: true}}, -1},
		{"a panel over the bar", []layer{{takes: panel, order: 5}, {takes: bar, order: 1}}, 0},
		{"of the same order the later one", []layer{{takes: panel, born: 2}, {takes: bar, born: 1}}, 0},
		{"one that stepped aside comes last", []layer{{takes: panel, order: 5, aside: true}, {takes: bar, order: 1}}, 1},
		{"also when it comes later in the list", []layer{{takes: bar, order: 1}, {takes: panel, order: 5, aside: true}}, 0},
		{"alone it has the point", []layer{{takes: panel, aside: true}}, 0},
	} {
		if got := frontmost(c.all, 200, 20); got != c.want {
			t.Errorf("%s: %d, not %d", c.name, got, c.want)
		}
	}
}

func TestCarried(t *testing.T) {
	pack := func(x, y int16) uint32 { return uint32(uint16(x)) | uint32(uint16(y))<<16 }
	pill, bar := box4{100, 8, 300, 40}, box4{20, 0, 500, 50}
	for _, c := range []struct {
		from, to box4
		at, want uint32
	}{
		{pill, bar, pack(5, 6), pack(85, 14)},
		{bar, pill, pack(85, 14), pack(5, 6)},
		{bar, pill, pack(10, 2), pack(-70, -6)},
		{box4{-1920, 0, -1000, 40}, box4{-1900, 10, -1000, 40}, pack(-3, 20), pack(-23, 10)},
	} {
		if got := carried(c.at, c.from, c.to); got != c.want {
			t.Errorf("%v to %v: %#x becomes %#x, not %#x", c.from, c.to, c.at, got, c.want)
		}
	}
}

// What comes over the screen's edge shows in its first frame, and where the user looks: its middle is on the screen.
func TestSlidesFrom(t *testing.T) {
	sc := core.Screen{W: 1920, H: 1080}
	for name, c := range map[string]struct {
		r      core.Rect
		dx, dy float64
	}{
		"rail": {core.Rect{X: 12, Y: 300, W: 63, H: 480}, -21, 0},
		"side": {core.Rect{X: 1528, Y: 12, W: 380, H: 1056}, 380.0 / 3, 0},
		"dock": {core.Rect{X: 700, Y: 1005, W: 520, H: 63}, 0, 21},
		"bar":  {core.Rect{X: 12, Y: 8, W: 600, H: 42}, 0, -14},
	} {
		dx, dy := slidesFrom(c.r, sc)
		if dx != c.dx || dy != c.dy {
			t.Errorf("%s sets off %v, %v from its place, not %v, %v", name, dx, dy, c.dx, c.dy)
		}
		from := c.r
		from.X, from.Y = from.X+dx, from.Y+dy
		if seen := overlap(from, core.Rect{W: sc.W, H: sc.H}); seen.W*seen.H < c.r.W*c.r.H*0.6 {
			t.Errorf("%s: only %v of it shows first", name, seen)
		}
	}
}

// The small form that has just grown keeps its window for a moment: a click may be on its way to it.
func TestSettleLingers(t *testing.T) {
	for _, shows := range []bool{true, false} {
		if got := settle(false, shows, false, true); got != inputStays {
			t.Errorf("lingers, shows %v: %d", shows, got)
		}
	}
}

// What stands takes the pointer and nothing else does, whatever its window was before.
func TestSettle(t *testing.T) {
	at := []box4{{0, 0, 10, 10}}
	for _, c := range []struct {
		name                      string
		takes                     []box4
		sunk, aside, shows, there bool
		want                      int
	}{
		{"it stands", at, false, false, true, true, inputStays},
		{"it stands, and its window was hidden", at, false, false, false, true, inputShows},
		{"Windows moved it", at, false, false, true, false, inputMoves},
		{"hidden and of another shape", at, false, false, false, false, inputMoves},
		{"it has just sunk", nil, true, false, true, false, inputHides},
		{"it sank before", nil, true, false, false, false, inputStays},
		{"sunk, whatever it took", at, true, false, true, true, inputHides},
		{"it stepped aside", at, false, true, false, true, inputStays},
		{"it stepped aside, and something showed it", at, false, true, true, true, inputHides},
		{"nothing in it takes the pointer", nil, false, false, true, true, inputHides},
	} {
		if got := settle(takesPointer(c.takes, c.sunk, c.aside), c.shows, c.there, false); got != c.want {
			t.Errorf("%s: %d, not %d", c.name, got, c.want)
		}
	}
}
