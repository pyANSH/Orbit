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

func TestBySoftware(t *testing.T) {
	for name, want := range map[string]bool{"Microsoft Basic Render Driver": true, "": false, "software": false, "Microsoft Hyper-V Video": false, "NVIDIA GeForce RTX 4060": false, "Intel(R) Iris(R) Xe Graphics": false} {
		if bySoftware(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}

func TestJudged(t *testing.T) {
	const ms = time.Millisecond
	// As GitHub's desktop was on 2 January 2027.
	shell := core.Report{Device: "software", AnimFor: 10 * time.Second, AnimCPU: 2, Frames: 474, Missed: 26, FrameP95: 32 * ms, Opens: 15, OpenFirst: 50 * ms, OpenP95: 60 * ms, RestP95: 220 * ms, PrivateBytes: 64 << 20}
	alone := &plain{missed: 24, p95: 30 * ms, first: 45 * ms, frame: 16 * ms}
	with := func(f func(*core.Report)) core.Report { r := shell; f(&r); return r }
	for name, c := range map[string]struct {
		draws string
		r     core.Report
		p     *plain
		says  []string // a part of each line, nil: nothing is over
	}{
		"as good as the plain window":  {softwareDesktop, shell, alone, nil},
		"at the limits":                {softwareDesktop, with(func(r *core.Report) { r.Missed, r.FrameP95, r.OpenFirst, r.OpenP95 = 29, 46*ms, 77*ms, 77*ms }), alone, nil},
		"too many missing":             {softwareDesktop, with(func(r *core.Report) { r.Missed = 29.1 }), alone, []string{"are missing"}},
		"one frame and more too late":  {softwareDesktop, with(func(r *core.Report) { r.FrameP95 = 47 * ms }), alone, []string{"frame interval"}},
		"the very first one late":      {softwareDesktop, with(func(r *core.Report) { r.OpenFirst = 78 * ms }), alone, []string{"an opening shows"}},
		"the others late":              {softwareDesktop, with(func(r *core.Report) { r.OpenP95 = 78 * ms }), alone, []string{"an opening shows"}},
		"processor, memory and rest":   {softwareDesktop, with(func(r *core.Report) { r.AnimCPU, r.PrivateBytes, r.RestP95 = 11, 81<<20, 451*ms }), alone, []string{"private memory", "CPU while animating", "rests after"}},
		"a plain window without a bar": {softwareDesktop, with(func(r *core.Report) { r.RestP95 = 451 * ms }), &plain{missed: 90, p95: time.Second, first: time.Second, frame: 16 * ms}, []string{"rests after"}},
	} {
		over, err := judged(c.draws, c.r, c.p)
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
	// A graphics card: core.Over's word, whatever a plain window did.
	for _, draws := range []string{"NVIDIA GeForce RTX 4060", "", "Microsoft Hyper-V Video"} {
		for _, p := range []*plain{nil, alone} {
			if over, err := judged(draws, shell, p); err != nil || !slices.Equal(over, core.Over(shell)) || len(over) != 3 {
				t.Errorf("%q: %q, %v", draws, over, err)
			}
		}
	}
	// Nothing to compare with is no pass.
	for _, p := range []*plain{nil, {}, {missed: 24, p95: 30 * ms, first: 45 * ms}, {p95: 30 * ms, frame: 16 * ms}} {
		if _, err := judged(softwareDesktop, shell, p); err == nil {
			t.Errorf("judged by %+v", p)
		}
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
