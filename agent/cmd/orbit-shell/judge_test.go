// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
)

// waitAtNotch is how long a style waits on purpose for a pointer that may only be passing (render's waitAt). passes: another screen begins
// behind the edge.
func waitAtNotch(s core.Style, passes bool) time.Duration {
	wait := 80 * time.Millisecond
	switch s {
	case core.Hub:
		return 45 * time.Millisecond
	case core.Bar:
		wait = 150 * time.Millisecond
	}
	if passes {
		return max(wait, 90*time.Millisecond)
	}
	return wait
}

func TestWaitAtNotch(t *testing.T) {
	for _, c := range []struct {
		s      core.Style
		passes bool
		ms     int
	}{{core.Float, false, 80}, {core.Float, true, 90}, {core.Rail, false, 80}, {core.Rail, true, 90}, {core.Bar, false, 150}, {core.Bar, true, 150}, {core.Hub, false, 45}, {core.Hub, true, 45}} {
		if got := waitAtNotch(c.s, c.passes); got != time.Duration(c.ms)*time.Millisecond {
			t.Errorf("%s, another screen behind it %v: %v, not %d ms", c.s, c.passes, got, c.ms)
		}
	}
}

// Real frames of every style: what -rest clear shows is told apart with a window there and without, and the other ways to rest are as before.
func TestWrongForm(t *testing.T) {
	sc, st := core.Screen{W: 1536, H: 816, Scale: 1.25}, demo.State(time.Now())
	over := st
	over.Covered = true
	for _, s := range []core.Style{core.Float, core.Bar, core.Rail} {
		build := func(r core.Rest, st core.State) core.Frame {
			return scene.Build(core.Settings{Style: s, Rest: r}, sc, st, core.UI{})
		}
		for _, r := range core.Rests() {
			if why := wrongForm(build(r, st), r, false); why != "" {
				t.Errorf("%s, %s: %s", s, r, why)
			}
			if r != core.RestNotch && wrongForm(build(core.RestNotch, st), r, false) == "" {
				t.Errorf("%s: the handle is taken for %s", s, r)
			}
		}
		if why := wrongForm(build(core.RestClear, over), core.RestClear, true); why != "" {
			t.Errorf("%s, under a window: %s", s, why)
		}
		if wrongForm(build(core.RestClear, st), core.RestClear, true) == "" {
			t.Errorf("%s: all of it over a window is taken for the handle", s)
		}
		if wrongForm(core.Frame{}, core.RestClear, true) == "" || wrongForm(core.Frame{}, core.RestClear, false) == "" {
			t.Errorf("%s: nothing at all is taken for right", s)
		}
	}
}

// The tool's window is in every style's way, on any screen, and is no full-screen app; the handle isn't under it alone: it stays beside it.
func TestOverStrip(t *testing.T) {
	for _, c := range []struct {
		area  rect
		scale float64
	}{{rect{0, 0, 1024, 768}, 1}, {rect{0, 0, 1024, 720}, 1}, {rect{0, 0, 1920, 1080}, 1.25}, {rect{-2560, 100, 0, 1540}, 1.5}} {
		sc := core.Screen{W: float64(c.area.r-c.area.l) / c.scale, H: float64(c.area.b-c.area.t) / c.scale, Scale: c.scale}
		for _, s := range []core.Style{core.Float, core.Bar, core.Rail} {
			strip := stripOf(scene.Build(core.Settings{Style: s, Rest: core.RestClear}, sc, demo.State(time.Now()), core.UI{}).Place, c.scale, c.area)
			if !c.area.covers(strip) || strip.l != c.area.l {
				t.Errorf("%s on %v: the strip is %v", s, c.area, strip)
			}
			w := overStrip(strip, c.area)
			if !w.meets(strip) || !c.area.covers(w) || w.r-w.l < (c.area.r-c.area.l)/2 || w.b-w.t < (c.area.b-c.area.t)/2 || w.covers(c.area) {
				t.Errorf("%s on %v: the window is %v, the strip %v", s, c.area, w, strip)
			}
			// A window has a border of some 8 px that nobody sees: what is seen has to be in the way too.
			if seen := (rect{w.l + 12, w.t, w.r - 12, w.b - 12}); !seen.meets(strip) {
				t.Errorf("%s on %v: what is seen of it, %v, isn't in %v", s, c.area, seen, strip)
			}
			if strip.t == c.area.t && w.t-strip.t < 6 || strip.b == c.area.b && s == core.Float && strip.b-w.b < 6 || s == core.Rail && w.l-strip.l < 6 {
				t.Errorf("%s on %v: the window %v is over the handle", s, c.area, w)
			}
		}
	}
	if (rect{0, 0, 10, 10}).meets(rect{10, 0, 20, 10}) || !(rect{0, 0, 10, 10}).meets(rect{9, 9, 20, 20}) {
		t.Error("windows side by side aren't over each other")
	}
}

// The pictures of the names and previews have some in them, in A and B.
func TestFlyApp(t *testing.T) {
	st := demo.State(time.Now())
	id := flyApp(st)
	if id != "web" {
		t.Errorf("the first app with windows is %q", id)
	}
	for _, s := range []core.Style{core.Float, core.Bar} {
		for _, sc := range []core.Screen{{W: 1024, H: 768, Scale: 1}, {W: 1920, H: 1080, Scale: 1}} {
			f := scene.Build(core.Settings{Style: s}, sc, st, core.UI{Called: true, Open: []string{core.PanelFly}, FlyApp: id})
			i := slices.IndexFunc(f.Surfaces, func(s core.Surface) bool { return s.ID == core.PanelFly })
			if i < 0 || f.Surfaces[i].R.H < 60 {
				t.Errorf("%s at %v: no previews", s, sc.W)
			}
		}
	}
	st.Windows = []core.Window{{HWND: 1, App: "photos"}} // in the launcher only
	if id := flyApp(st); id != "" {
		t.Errorf("%q has no icon in the dock", id)
	}
}

func TestJudged(t *testing.T) {
	const ms = time.Millisecond
	// As GitHub's desktop was on 2 January 2027.
	shell := core.Report{Device: "software", AnimFor: 10 * time.Second, AnimCPU: 2, Frames: 600, Missed: 26, FrameP95: 32 * ms, Opens: 15, OpenFirst: 63 * ms, OpenP95: 81 * ms, RestP95: 220 * ms, PrivateBytes: 64 << 20}
	alone := &plain{missed: 24, p95: 30 * ms, first: 62 * ms, worst: 78 * ms, frame: 16 * ms, frames: 600}
	with := func(f func(*core.Report)) core.Report { r := shell; f(&r); return r }
	panel := func(each ...time.Duration) []panelFirsts {
		return []panelFirsts{{"good", []time.Duration{62 * ms, 64 * ms, 63 * ms}}, {"side", each}}
	}
	good := panel(61*ms, 63*ms, 78*ms, 81*ms, 64*ms)
	// Of 600 frames and 600 chance makes 4.06 points at 24 %.
	for name, c := range map[string]struct {
		r    core.Report
		p    *plain
		o    []panelFirsts
		says []string // a part of each line, nil: nothing is over
	}{
		"as good as the plain window":  {shell, alone, good, nil},
		"at the limits":                {with(func(r *core.Report) { r.Missed, r.FrameP95 = 33, 46*ms }), alone, panel(110*ms, 110*ms, 142*ms), nil},
		"too many missing":             {with(func(r *core.Report) { r.Missed = 33.1 }), alone, good, []string{"are missing"}},
		"one frame and more too late":  {with(func(r *core.Report) { r.FrameP95 = 47 * ms }), alone, good, []string{"frame interval"}},
		"C's rail, late every time":    {shell, alone, panel(141*ms, 126*ms, 142*ms, 140*ms, 139*ms), []string{"side shows after 140 ms as a rule"}},
		"late once, by little":         {shell, alone, panel(62*ms, 109*ms, 64*ms, 142*ms, 63*ms), nil},
		"late once, by much":           {shell, alone, panel(62*ms, 64*ms, 143*ms, 61*ms, 63*ms), []string{"side shows after 143 ms once"}},
		"processor, memory and rest":   {with(func(r *core.Report) { r.AnimCPU, r.PrivateBytes, r.RestP95 = 11, 81<<20, 451*ms }), alone, good, []string{"private memory", "CPU while animating", "rests after"}},
		"a plain window without a bar": {with(func(r *core.Report) { r.RestP95 = 451 * ms }), &plain{missed: 90, p95: time.Second, first: time.Second, worst: time.Second, frame: 16 * ms, frames: 600}, good, []string{"rests after"}},
	} {
		over, err := judged(true, c.r, c.p, c.o)
		if err != nil || len(over) != len(c.says) {
			t.Errorf("%s: %q, %v", name, over, err)
			continue
		}
		for i, x := range c.says {
			if !strings.Contains(over[i], x) {
				t.Errorf("%s: %q, not %q", name, over[i], x)
			}
		}
	}
	// C's rail as it was in the second run, with the worst plain window of that day.
	day := alone.worse(plain{missed: 31.6, p95: 32 * ms, first: 78 * ms, worst: 108 * ms, frame: 16 * ms, frames: 590})
	for _, each := range [][]time.Duration{{141 * ms, 126 * ms, 157 * ms, 156 * ms, 142 * ms}, {125 * ms, 141 * ms, 155 * ms, 173 * ms, 141 * ms}} {
		if over, _ := judged(true, shell, &day, panel(each...)); len(over) == 0 {
			t.Errorf("%v passes", each)
		}
	}
	// A graphics card: core.Over's word, whatever a plain window did.
	for _, p := range []*plain{nil, alone} {
		if over, err := judged(false, shell, p, panel(time.Second)); err != nil || !slices.Equal(over, core.Over(shell)) || len(over) != 4 {
			t.Errorf("%q, %v", over, err)
		}
	}
	// Nothing to compare with is no pass.
	for _, p := range []*plain{nil, {}, {missed: 24, p95: 30 * ms, first: 45 * ms, worst: 50 * ms, frames: 9}, {p95: 30 * ms, frame: 16 * ms}, {p95: 30 * ms, first: 45 * ms, worst: 50 * ms, frame: 16 * ms}} {
		if _, err := judged(true, shell, p, good); err == nil {
			t.Errorf("judged by %+v", p)
		}
	}
}

func TestWorse(t *testing.T) {
	a, b := plain{missed: 24, p95: 32, first: 60, worst: 90, frame: 16, frames: 600}, plain{missed: 30, p95: 31, first: 62, worst: 80, frame: 16, frames: 590}
	if want := (plain{missed: 30, p95: 32, first: 62, worst: 90, frame: 16, frames: 590}); a.worse(b) != want || b.worse(a) != want {
		t.Errorf("%+v", a.worse(b))
	}
	if few, many := byChance(25, 100, 100), byChance(25, 10000, 10000); few < 10 || few > 10.2 || many < 1 || many > 1.02 || byChance(0, 600, 600) != 0 {
		t.Errorf("%v of few frames, %v of many", few, many)
	}
}

// The plain window can be seen from its first frame on, never jumps, and stands or is gone at the end.
func TestPlainAt(t *testing.T) {
	if off, a := plainAt(0, true); off != plainFar || a != plainFaint {
		t.Errorf("it begins at %v, %d", off, a)
	}
	for _, d := range []time.Duration{plainMoves, time.Hour} {
		if off, a := plainAt(d, true); off != 0 || a != 255 {
			t.Errorf("it stands at %v, %d", off, a)
		}
		if off, a := plainAt(d, false); off != plainFar || a != 0 {
			t.Errorf("gone it is at %v, %d", off, a)
		}
	}
	if off, a := plainAt(0, false); off != 0 || a != 255 {
		t.Errorf("it goes from %v, %d", off, a)
	}
	was, shown := plainAt(0, true)
	for d := time.Duration(0); d <= plainMoves; d += 16 * time.Millisecond {
		off, a := plainAt(d, true)
		if off > was || a < shown || was-off > plainFar/4 {
			t.Errorf("after %v it is at %v, %d, before at %v, %d", d, off, a, was, shown)
		}
		was, shown = off, a
	}
}

// It is as large as the largest panel, and on the screen.
func TestLargest(t *testing.T) {
	st := demo.Heavy(time.Now())
	for _, sc := range []core.Screen{{W: 1024, H: 768, Scale: 1}, {W: 1920, H: 1080, Scale: 1}} {
		for _, s := range core.Styles()[1:] {
			for _, r := range core.Rests() {
				at := largest(s, r, sc, st)
				if at.W < 250 || at.H < 30 || at.X < 0 || at.Y < 0 || at.X+at.W > sc.W || at.Y+at.H > sc.H {
					t.Errorf("%s, %s on %vx%v: %v", s, r, sc.W, sc.H, at)
				}
				for _, p := range opens(s, r) {
					if o, ok := standsAt(scene.Build(core.Settings{Style: s, Rest: r}, sc, st, core.UI{Open: []string{p}}), p); ok && o.W*o.H > at.W*at.H {
						t.Errorf("%s, %s: %s is larger", s, r, p)
					}
				}
			}
		}
	}
}
