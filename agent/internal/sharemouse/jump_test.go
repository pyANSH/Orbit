// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import "testing"

// jumpRig: a phone (432×960) on the primary's left side at 240 (stretch y 240..1200), a PC (1920×1080) on the
// second screen's right side, and a small second tile on the primary's left side at 1200 (stretch y 1200..1400).
func jumpRig(t *testing.T) (*rig, map[string]*fakeSink) {
	t.Helper()
	r := &rig{clock: newClock(), src: &fakeSource{}}
	r.m = New(r.clock, r.src, func() (Point, error) { return Park(twoScreens) }, nil)
	tiles := map[string]Size{"phone": {432, 960}, "pc": {1920, 1080}, "phone2": {432, 200}}
	ls := Links(twoScreens, []Place{{"phone", 0, Left, 240, ""}, {"pc", 1, Right, 0, ""}, {"phone2", 0, Left, 1200, ""}}, tiles)
	if len(ls) != 3 {
		t.Fatalf("links %+v", ls)
	}
	sinks := map[string]*fakeSink{}
	var ts []Target
	for _, l := range ls {
		s := &fakeSink{}
		sinks[l.ID] = s
		ts = append(ts, Target{Link: l, Sink: s, State: "ready"})
	}
	r.m.SetTargets(ts)
	return r, sinks
}

func TestJumpPicksTheDeviceOnThatSide(t *testing.T) {
	cases := []struct {
		name  string
		side  Edge
		p     Point
		known bool
		want  string // "" = doesn't go
	}{
		{"unknown pointer: primary screen, nearest the middle of the edge", Left, Point{}, false, "phone"},
		{"pointer on the primary, low: the stretch holding it", Left, Point{500, 1300}, true, "phone2"},
		{"pointer on the primary, high: nearest stretch", Left, Point{500, 10}, true, "phone"},
		{"pointer on the second screen, right", Right, Point{3000, 600}, true, "pc"},
		{"pointer on the second screen, left: none there, the primary's", Left, Point{3000, 600}, true, "phone"},
		{"right of the primary: nothing there (the second screen's right isn't the primary's)", Right, Point{100, 100}, true, ""},
		{"unknown pointer, right: nothing on the primary's right", Right, Point{}, false, ""},
		{"top: nothing", Top, Point{}, false, ""},
		{"not a side", Edge("up"), Point{}, false, ""},
	}
	for _, c := range cases {
		r, sinks := jumpRig(t)
		went := r.m.Jump(c.side, c.p, c.known)
		ph, id := r.m.Where()
		if went != (c.want != "") || c.want != "" && (ph != Away || id != c.want) || c.want == "" && ph != Home {
			t.Errorf("%s: went %v, %v %q, want %q", c.name, went, ph, id, c.want)
			continue
		}
		if c.want == "" {
			continue
		}
		s := sinks[c.want]
		if s.entered != 1 || r.src.captured != 1 {
			t.Errorf("%s: entered %d captured %d", c.name, s.entered, r.src.captured)
		}
	}
}

func TestJumpEntersAtTheMiddleOfTheFacingSide(t *testing.T) {
	r, sinks := jumpRig(t)
	if !r.m.Jump(Left, Point{}, false) {
		t.Fatal("didn't go")
	}
	// The phone is on the left: its right side faces this PC; the middle of it.
	if p := sinks["phone"].pos; p.X != 431 || p.Y < 470 || p.Y > 490 {
		t.Fatalf("entered at %+v", p)
	}
	r2, sinks2 := jumpRig(t)
	if !r2.m.Jump(Right, Point{3000, 200}, true) {
		t.Fatal("didn't go to the pc")
	}
	if p := sinks2["pc"].pos; p.X != 0 || p.Y < 530 || p.Y > 550 {
		t.Fatalf("pc entered at %+v", p)
	}
	// And comes back through that side, as after an edge crossing (once it has settled there: ArriveGuard).
	r2.clock.add(ArriveGuard)
	r2.m.Input([]Event{{Kind: EvMove, DX: -5}}, false)
	if ph, _ := r2.m.Where(); ph != Home || r2.src.released != 1 {
		t.Fatalf("not back: %v released %d", ph, r2.src.released)
	}
	if a := r2.src.at; a.X < 4400 || a.X > 4479 || a.Y < 700 || a.Y > 740 {
		t.Fatalf("back at %+v", a)
	}
}

func TestJumpRespectsBlockedCooldownAwayAndState(t *testing.T) {
	r, sinks := jumpRig(t)
	r.m.SetBlocked("locked")
	if r.m.Jump(Left, Point{}, false) {
		t.Fatal("went while blocked")
	}
	r.m.SetBlocked("")
	if !r.m.Jump(Left, Point{}, false) {
		t.Fatal("didn't go")
	}
	if r.m.Jump(Right, Point{3000, 600}, true) || sinks["pc"].entered != 0 {
		t.Fatal("jumped again while away")
	}
	r.m.Return(ByChord)
	if r.m.Jump(Left, Point{}, false) {
		t.Fatal("went inside the cool-down")
	}
	r.clock.add(Cooldown + ms(1))
	if !r.m.Jump(Left, Point{}, false) {
		t.Fatal("didn't go after the cool-down")
	}
	r.m.Return(ByChord)
	r.clock.add(Cooldown + ms(1))

	// A device that asks its person is knocked on, not entered; one that refuses leaves the mouse home.
	knocks := 0
	ts := []Target{{Link: Links(twoScreens, []Place{{"pc", 0, Top, 100, ""}}, map[string]Size{"pc": {800, 600}})[0],
		Sink: &fakeSink{}, State: "ask", Knock: func() { knocks++ }}}
	r.m.SetTargets(ts)
	if r.m.Jump(Top, Point{}, false) || knocks != 1 {
		t.Fatalf("ask: knocks %d", knocks)
	}
	refuse := &fakeSink{refuse: true}
	ts[0].Sink, ts[0].State = refuse, "ready"
	r.m.SetTargets(ts)
	if r.m.Jump(Top, Point{}, false) || refuse.entered != 1 {
		t.Fatalf("refused: entered %d", refuse.entered)
	}
	if ph, _ := r.m.Where(); ph != Home {
		t.Fatalf("phase %v", ph)
	}
	// A capture that fails: the device is told to leave, the mouse stays.
	r.src.err = errTest
	ok := &fakeSink{}
	ts[0].Sink = ok
	r.m.SetTargets(ts)
	if r.m.Jump(Top, Point{}, false) || ok.left != 1 {
		t.Fatalf("capture failed: left %d", ok.left)
	}
}

var errTest = testErr("no capture")

type testErr string

func (e testErr) Error() string { return string(e) }
