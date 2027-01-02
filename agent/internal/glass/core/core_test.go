// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStyles(t *testing.T) {
	want := []Style{"off", "float", "bar", "rail", "hub"}
	for i, s := range Styles() {
		if s != want[i] || !ValidStyle(string(s)) {
			t.Errorf("style %d is %q", i, s)
		}
	}
	for _, s := range []string{"", "Float", "dock"} {
		if ValidStyle(s) {
			t.Errorf("%q is no style", s)
		}
	}
}

func TestRest(t *testing.T) {
	for _, s := range []string{"notch", "small", "always", "none", "clear"} {
		if !ValidRest(s) {
			t.Errorf("%q isn't known", s)
		}
	}
	if ValidRest("") || ValidRest("Notch") || Rests()[0] != RestNotch {
		t.Error("what is no rest, or the default")
	}
	for _, c := range []struct {
		r           Rest
		in, covered bool
		form        Form
	}{
		{"", false, false, FormNotch}, {"", true, true, FormFull}, {RestNotch, false, false, FormNotch}, {RestNotch, false, true, FormNotch}, {RestNotch, true, true, FormFull},
		{RestClear, false, false, FormFull}, {RestClear, false, true, FormNotch}, {RestClear, true, true, FormFull},
		{RestAlways, false, true, FormFull}, {RestAlways, false, false, FormFull},
		{RestSmall, false, false, FormSmall}, {RestSmall, false, true, FormSmall}, {RestSmall, true, false, FormFull},
		{RestNone, false, false, FormNone}, {RestNone, false, true, FormNone}, {RestNone, true, true, FormFull},
	} {
		if got := c.r.Form(c.in, c.covered); got != c.form {
			t.Errorf("%q, in %v, covered %v: form %d", c.r, c.in, c.covered, got)
		}
	}
	for _, c := range []struct {
		ui UI
		in bool
	}{{UI{}, false}, {UI{Called: true}, true}, {UI{Open: []string{PanelLauncher}}, true}, {UI{Open: []string{PanelDock}}, true},
		{UI{Open: []string{PanelSide}}, false}, {UI{Open: []string{PanelSide, PanelFly}}, true}, {UI{Open: []string{PanelHub}}, false},
		{UI{Numbers: true}, true}, {UI{Open: []string{PanelNews}}, true}, {UI{Open: []string{PanelTray}}, true}} {
		if c.ui.In() != c.in {
			t.Errorf("%+v: in %v", c.ui, !c.in)
		}
	}
}

// Style B's apps are in its left tab: opening the dock brings the tabs in, from every rest. The sidecar and the hub stay apart.
func TestInWithDock(t *testing.T) {
	for _, r := range Rests() {
		for _, c := range []struct {
			open []string
			in   bool
		}{{[]string{PanelDock}, true}, {[]string{PanelSide, PanelDock}, true}, {[]string{PanelDock, PanelFly}, true}, {[]string{PanelSide}, false},
			{[]string{PanelHub}, false}, {[]string{PanelSide, PanelHub}, false}, {nil, false}} {
			in := UI{Open: c.open}.In()
			if in != c.in {
				t.Errorf("%v open: in %v", c.open, in)
			}
			if got := r.Form(in, true); c.in && got != FormFull {
				t.Errorf("%s with %v open: form %d", r, c.open, got)
			}
		}
	}
}

func TestSpringSettles(t *testing.T) {
	for _, s := range []Spring{
		{From: 0, To: 100, Period: 300 * time.Millisecond, Damping: 0.8},
		{From: 40, To: -10, V0: 900, Period: 200 * time.Millisecond, Damping: 0.5},
		{From: 1, To: 0, V0: -30, Period: 250 * time.Millisecond, Damping: 1},
		{From: 5, To: 5, Period: 250 * time.Millisecond, Damping: 0.7},
	} {
		if v, vel := s.At(0); v != s.From || vel != s.V0 {
			t.Errorf("%+v starts at %v, %v", s, v, vel)
		}
		eps := 0.01
		at := s.Settle(eps)
		if at > 2*time.Second {
			t.Errorf("%+v takes %v", s, at)
		}
		for d := at; d < at+time.Second; d += 5 * time.Millisecond {
			if v, _ := s.At(d); math.Abs(v-s.To) > eps*1.01 {
				t.Fatalf("%+v: %v after it settled (%v at %v)", s, v, at, d)
			}
		}
	}
}

// Stands is the last moment that the value is off its place: not a moment too early, and no later than Settle.
func TestSpringStands(t *testing.T) {
	for _, s := range []Spring{
		FeelOpen.Spring(0, 250),
		FeelOpen.Spring(0, 800),
		FeelOpen.Spring(800, 0),
		FeelClose.Spring(0, 800),
		{From: 40, To: -10, V0: 900, Period: 200 * time.Millisecond, Damping: 0.5},
		{From: 100, To: 0, V0: -3000, Period: 250 * time.Millisecond, Damping: 1},
		{From: 5, To: 5, V0: 400, Period: 250 * time.Millisecond, Damping: 0.7},
	} {
		for _, eps := range []float64{0.1, 1, 3} {
			at := s.Stands(eps)
			if at <= 0 || at > s.Settle(eps)+5*time.Millisecond {
				t.Errorf("%+v stands within %v after %v, settles after %v", s, eps, at, s.Settle(eps))
			}
			if v, _ := s.At(at - 100*time.Microsecond); math.Abs(v-s.To) < eps*0.99 {
				t.Errorf("%+v: within %v (%v) before %v", s, eps, v, at)
			}
			for d := at; d < at+time.Second; d += time.Millisecond {
				if v, _ := s.At(d); math.Abs(v-s.To) > eps*1.01 {
					t.Fatalf("%+v: %v at %v, and it stood at %v", s, v, d, at)
				}
			}
		}
	}
	if at := (Spring{From: 5, To: 5, Period: time.Second, Damping: 0.7}).Stands(0.1); at != 0 {
		t.Errorf("what doesn't move stands after %v", at)
	}
	// The swing back after the overshoot is a 470th of the way: a panel whose furthest corner has less to go than that many px stands before it.
	small, big := FeelOpen.Spring(0, 400).Stands(1), FeelOpen.Spring(0, 800).Stands(1)
	if small > 265*time.Millisecond || big < 300*time.Millisecond {
		t.Errorf("400 px stand after %v, 800 after %v", small, big)
	}
	// Within 3 px it is that early on any screen up to 1400 px of way.
	if at := FeelOpen.Spring(0, 1400).Stands(3); at > 265*time.Millisecond {
		t.Errorf("1400 px are within 3 after %v", at)
	}
}

// The speed is the slope of the value, whatever the damping.
func TestSpringSpeed(t *testing.T) {
	for _, z := range []float64{0.3, 0.8, 1} {
		s := Spring{From: 0, To: 100, V0: 200, Period: 300 * time.Millisecond, Damping: z}
		for d := 10 * time.Millisecond; d < 600*time.Millisecond; d += 30 * time.Millisecond {
			const h = 10 * time.Microsecond
			a, _ := s.At(d - h)
			b, _ := s.At(d + h)
			_, vel := s.At(d)
			if slope := (b - a) / (2 * h).Seconds(); math.Abs(slope-vel) > 0.5 {
				t.Errorf("damping %v at %v: speed %v, slope %v", z, d, vel, slope)
			}
		}
	}
}

func TestSpringInterrupted(t *testing.T) {
	s := Spring{From: 0, To: 100, Period: 300 * time.Millisecond, Damping: 0.8}
	at := 60 * time.Millisecond
	v, vel := s.At(at)
	back := s.Turn(at, 0)
	if v2, vel2 := back.At(0); v2 != v || vel2 != vel || vel <= 0 {
		t.Fatalf("turned at %v with %v, was %v with %v", v2, vel2, v, vel)
	}
	// It keeps its momentum: it goes on a little before it comes back.
	if v3, _ := back.At(5 * time.Millisecond); v3 <= v {
		t.Errorf("stopped dead: %v after %v", v3, v)
	}
	if v4, _ := back.At(back.Settle(0.01)); math.Abs(v4) > 0.02 {
		t.Errorf("ends at %v", v4)
	}
}

func tree(kids ...*Node) *Node { return &Node{ID: "root", Kids: kids} }

func editsOf(old, next *Node) (map[string]Change, []string) {
	e, gone := Diff(Flatten(old), Flatten(next))
	m := map[string]Change{}
	for _, x := range e {
		m[x.Key] = x.Change
	}
	return m, gone
}

func TestDiff(t *testing.T) {
	click := func() *Action { return &Action{Kind: "app", ID: "x"} }
	old := tree(
		&Node{ID: "a", R: Rect{0, 0, 10, 10}, Click: click()},
		&Node{ID: "b", Kind: Text, Text: "one", Kids: []*Node{{ID: "b1"}}},
		&Node{ID: "c", Kind: Picture, Img: &Image{Key: "k", W: 2, H: 2}, Kids: []*Node{{ID: "c1"}, {ID: "c2"}}},
	)
	if m, gone := editsOf(old, old); len(m)+len(gone) != 0 {
		t.Errorf("same tree: %v %v", m, gone)
	}
	next := tree(
		&Node{ID: "b", Kind: Text, Text: "two", R: Rect{X: 5}, Opacity: 0.5, Kids: []*Node{{ID: "b1"}}},
		&Node{ID: "a", R: Rect{0, 0, 10, 12}, Click: click()},
		&Node{ID: "d", Kids: []*Node{{ID: "d1"}}},
	)
	e, gone := Diff(Flatten(old), Flatten(next))
	want := map[string]Change{"root": Order, "b": Painted | Moved | Faded, "a": Sized, "d": Added, "d1": Added}
	for _, x := range e {
		if want[x.Key] != x.Change {
			t.Errorf("%s: %b, want %b", x.Key, x.Change, want[x.Key])
		}
		if x.Top != (x.Key == "d") {
			t.Errorf("%s: top %v", x.Key, x.Top)
		}
		delete(want, x.Key)
	}
	if len(want) != 0 {
		t.Errorf("missed %v", want)
	}
	if len(gone) != 1 || gone[0] != "c" { // its kids go with it
		t.Errorf("gone %v", gone)
	}
}

func TestDiffRebuilds(t *testing.T) {
	// Equal pictures in new objects are no change; another kind or parent is a new node with all below it.
	m, _ := editsOf(tree(&Node{ID: "p", Kind: Picture, Img: &Image{Key: "k", W: 1, H: 1}}),
		tree(&Node{ID: "p", Kind: Picture, Img: &Image{Key: "k", W: 1, H: 1}}))
	if len(m) != 0 {
		t.Errorf("equal picture: %v", m)
	}
	m, gone := editsOf(tree(&Node{ID: "p", Kids: []*Node{{ID: "k"}}}), tree(&Node{ID: "p", Kind: Text, Kids: []*Node{{ID: "k"}}}))
	if m["p"] != Added || m["k"] != Added || len(gone) != 1 || gone[0] != "p" {
		t.Errorf("another kind: %v %v", m, gone)
	}
	m, gone = editsOf(tree(&Node{ID: "p", Kids: []*Node{{ID: "k"}}}, &Node{ID: "q"}), tree(&Node{ID: "p"}, &Node{ID: "q", Kids: []*Node{{ID: "k"}}}))
	if m["k"] != Added || len(gone) != 1 || gone[0] != "k" {
		t.Errorf("another parent: %v %v", m, gone)
	}
}

func TestFlattenKeys(t *testing.T) {
	seen := map[string]bool{}
	for _, it := range Flatten(tree(&Node{}, &Node{ID: "x"}, &Node{ID: "x"}, nil, &Node{ID: "x", Kids: []*Node{{}}})) {
		if seen[it.Key] {
			t.Errorf("%q twice", it.Key)
		}
		seen[it.Key] = true
	}
	if len(seen) != 6 {
		t.Errorf("%d keys: %v", len(seen), seen)
	}
	if Flatten(nil) != nil {
		t.Error("nil tree")
	}
}

func TestBudgets(t *testing.T) {
	if o := Over(Report{PrivateBytes: 80 << 20}); o != nil {
		t.Errorf("nothing measured: %v", o)
	}
	fine := Report{PrivateBytes: 40 << 20, IdleFor: time.Second, IdleCPU: 0.5, AnimFor: time.Second, AnimCPU: 10, Frames: 9,
		FrameP95: MaxFrameP95, KeyCount: 5, KeyP99: time.Millisecond, Opens: 3, OpenFirst: MaxFirstFrame, OpenP95: MaxFirstFrame, RestP95: MaxRest}
	if o := Over(fine); o != nil {
		t.Errorf("at the budget: %v", o)
	}
	bad := Report{PrivateBytes: 81 << 20, IdleFor: time.Second, IdleCPU: 0.51, AnimFor: time.Second, AnimCPU: 11, Frames: 9,
		FrameP95: 17 * time.Millisecond, KeyCount: 5, KeyP99: 1001 * time.Microsecond,
		Opens: 3, OpenFirst: 62 * time.Millisecond, OpenP95: 51 * time.Millisecond, RestP95: 460 * time.Millisecond}
	o := Over(bad)
	if len(o) != 8 {
		t.Fatalf("over: %v", o)
	}
	for i, w := range []string{"idle CPU 0.51", "81.0 MB", "17.0 ms", "11.0 %", "1.00 ms", "62 ms", "51 ms", "460 ms"} {
		if !strings.Contains(o[i], w) {
			t.Errorf("%q lacks %q", o[i], w)
		}
	}
}

func TestPercentiles(t *testing.T) {
	var ds []time.Duration
	var ts Timings
	if n, _ := ts.Percentile(99); n != 0 || Percentile(nil, 95) != 0 {
		t.Error("empty")
	}
	for i := 100; i >= 1; i-- {
		ds = append(ds, time.Duration(i)*time.Microsecond)
		ts.Add(time.Duration(i) * time.Microsecond)
	}
	if p := Percentile(ds, 95); p != 95*time.Microsecond {
		t.Errorf("p95 %v", p)
	}
	if n, p := ts.Percentile(99); n != 100 || p != 100*time.Microsecond {
		t.Errorf("p99 of %d: %v", n, p)
	}
	ts.Add(time.Hour)
	ts.Add(-time.Second)
	if a := testing.AllocsPerRun(100, func() { ts.Add(time.Microsecond) }); a != 0 {
		t.Errorf("%v allocations", a)
	}
}

// Who waited for done may take owner at once: Stop and the next Start rely on it.
func TestReleaseOrder(t *testing.T) {
	var owner sync.Mutex
	for i := range 100_000 {
		if !owner.TryLock() {
			t.Fatalf("still taken in round %d", i)
		}
		done := make(chan struct{})
		go func() { defer release(&owner, done) }()
		<-done
	}
}

func TestLevelMoved(t *testing.T) {
	muted := Level{Value: 0.5, OK: true, Muted: true}
	if muted.Heard() != 0 || (Level{Value: 0.5}).Heard() != 0.5 {
		t.Error("what is heard")
	}
	if l := muted.Moved(0.54); l != (Level{Value: 0.54, OK: true}) {
		t.Errorf("moved up: %+v", l)
	}
	if l := muted.Moved(0); l != (Level{OK: true, Muted: true}) {
		t.Errorf("moved to nothing: %+v", l)
	}
}

func TestNewIcons(t *testing.T) {
	for _, n := range []string{"energy", "hotspot", "project", "accessibility", "chevron_up", "chevron_down", "taskbar", "pin", "check"} {
		if !HasIcon(n) {
			t.Errorf("no icon %q", n)
		}
	}
}
