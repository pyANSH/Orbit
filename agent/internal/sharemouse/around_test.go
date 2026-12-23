// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// The arrangement of an owner's two Windows PCs: a desktop with a screen above its main one, a laptop with two
// screens right of it, and two phones. The phone q was placed right of the main screen before the laptop was.
var (
	aScreens = []Screen{{Index: 0, W: 1920, H: 1080, Primary: true}, {Index: 1, Y: -1080, W: 1920, H: 1080}}
	aDesk    = Desk{Scale: 1, Rects: []Rect{{0, 0, 1920, 1080}, {1920, 0, 1920, 1080}}}
	aSpot    = Spot{1920, 108}
	aTiles   = map[string]Size{"m07": {432, 960}, "q": {432, 960}}
	aPlaces  = []Place{{ID: "m07", Screen: 1, Edge: Left, At: 120}, {ID: "q", Screen: 0, Edge: Right, At: 120}}
)

func aPCs(d Desk) []PCRects { return []PCRects{{"z", d.On(aSpot, 1)}} }

func noneOnAnother(t *testing.T, screens []Screen, pcs []PCRects, ps []Place) {
	t.Helper()
	all := surfaces(screens, pcs)
	var rs []Rect
	for _, a := range all {
		rs = append(rs, a.s.rect())
	}
	for _, p := range ps {
		i := slices.IndexFunc(all, func(a surface) bool { return a.on == p.On && a.s.Index == p.Screen })
		rs = append(rs, TileRect(all[i].s, p.Edge, p.At, aTiles[p.ID]))
	}
	for i := range rs {
		for j := i + 1; j < len(rs); j++ {
			if Overlap(rs[i], rs[j], Touch) {
				t.Fatalf("%v lies on %v (%+v)", rs[i], rs[j], ps)
			}
		}
	}
}

func TestResolveAroundMovesThePhoneOffTheLaptop(t *testing.T) {
	pcs := aPCs(aDesk)
	got := ResolveAround(aScreens, pcs, aPlaces, aTiles, nil)
	if len(got) != 2 || got[0] != aPlaces[0] {
		t.Fatalf("a phone in nobody's way moved: %+v", got)
	}
	// The same side of this PC's other screen, so it can be reached whether the laptop is on or not.
	if q := got[1]; q.On != "" || q.Screen != 1 || q.Edge != Right || q.At != 120 {
		t.Fatalf("q: %+v", q)
	}
	noneOnAnother(t, aScreens, pcs, got)
	// Before, q's stretch hid the laptop's whole one: it couldn't be reached at all.
	if ls := WorldLinks("z", aScreens, pcs[0].Rects, Links(aScreens, aPlaces, aTiles)); len(ls) != 0 {
		t.Fatalf("the old rules: %+v", ls)
	}
	if ls := WorldLinks("z", aScreens, pcs[0].Rects, LinksAround(aScreens, pcs, got, aTiles)); len(ls) != 1 || ls[0].Edge != Right {
		t.Fatalf("the laptop's links: %+v", ls)
	}
}

func TestResolveAroundWhenAScreenOrPCIsGone(t *testing.T) {
	at := []Place{{ID: "q", On: "z", Screen: 1, Edge: Right, At: 60}}
	if got := ResolveAround(aScreens, aPCs(aDesk), at, aTiles, nil); len(got) != 1 || got[0] != at[0] {
		t.Fatalf("at the laptop's second screen: %+v", got)
	}
	one := Desk{Scale: 1, Rects: aDesk.Rects[:1]}
	for what, pcs := range map[string][]PCRects{"its display is gone": aPCs(one), "the laptop is gone": nil} {
		got := ResolveAround(aScreens, pcs, at, aTiles, nil)
		if len(got) != 1 || got[0].On != "" || got[0].Edge != Right {
			t.Fatalf("%s: %+v", what, got)
		}
		noneOnAnother(t, aScreens, pcs, got)
	}
}

func TestCheckAround(t *testing.T) {
	names := map[string]string{"q": "Q", "z": "Z", "m07": "M07"}
	check := func(ps ...Place) string {
		_, err := CheckAround(aScreens, aPCs(aDesk), ps, aTiles, names)
		if err == nil {
			return ""
		}
		return err.(*PlaceError).Code + " " + err.Error()
	}
	for _, p := range []Place{{ID: "q", On: "z", Screen: 1, Edge: Right}, {ID: "q", On: "z", Screen: 0, Edge: Top}, {ID: "q", On: "z", Screen: 1, Edge: Bottom, At: 400}} {
		if s := check(p); s != "" {
			t.Errorf("%+v refused: %s", p, s)
		}
	}
	for want, ps := range map[string][]Place{
		"overlap": {aPlaces[1]},
		"inner":   {{ID: "q", On: "z", Screen: 0, Edge: Left}},
		"bad":     {{ID: "q", On: "z", Screen: 5, Edge: Left}},
		"unknown": {{ID: "nobody", Screen: 0, Edge: Left}},
	} {
		if s := check(ps...); !strings.HasPrefix(s, want+" ") {
			t.Errorf("%+v: %q, want %s", ps, s, want)
		}
	}
	if s := check(Place{ID: "q", On: "z", Screen: 1, Edge: Right}, Place{ID: "m07", On: "z", Screen: 1, Edge: Right, At: 100}); !strings.HasPrefix(s, "overlap") {
		t.Errorf("two phones: %q", s)
	}
}

func TestSettle(t *testing.T) {
	on := aDesk.On(Spot{1000, 100}, 1) // on top of this PC's main screen
	d, ok := Settle(aScreens, on, nil)
	if !ok || d != (Point{920, 0}) {
		t.Fatalf("moved by %+v %v", d, ok)
	}
	if d, ok := Settle(aScreens, aDesk.On(aSpot, 1), nil); !ok || d != (Point{}) {
		t.Fatalf("one that lies well moved by %+v %v", d, ok)
	}
	if d, ok := Settle(aScreens, aDesk.On(Spot{6000, 100}, 1), nil); !ok || d != (Point{-4080, 0}) {
		t.Fatalf("one that lies apart: %+v %v", d, ok)
	}
	if d, ok := Settle(aScreens, aDesk.On(aSpot, 1), []Rect{{1920, 0, 1920, 1080}}); !ok || d == (Point{}) {
		t.Fatalf("on another PC: %+v %v", d, ok)
	}
}

// The laptop's screens swapped by the person: the pointer crosses as drawn, and what is sent is the laptop's own
// desktop pixel, so its Windows (and an older Orbithread there) needs to know nothing.
func TestArrangedDisplaysAreCrossedAsDrawn(t *testing.T) {
	at, spot := aDesk.Arrange([]Point{{3840, 108}, {1920, 108}}, 1)
	if !slices.Equal(at, []Point{{0, 0}, {-1920, 0}}) || spot != (Spot{3840, 108}) {
		t.Fatalf("arranged %+v at %+v", at, spot)
	}
	drawn := aDesk.Arranged(at).On(spot, 1)
	if drawn[0] != (Rect{3840, 108, 1920, 1080}) || drawn[1] != (Rect{1920, 108, 1920, 1080}) {
		t.Fatalf("drawn %+v", drawn)
	}
	if !Joined(aScreens, drawn) {
		t.Fatal("not joined")
	}
	l := WorldLinks("z", aScreens, drawn, nil)[0]
	m := NewRemap(drawn, aDesk.Rects)
	if p := m.To(l.Enter(Point{1919, 508})); p != (Point{1920, 400}) { // the second screen is next to this PC
		t.Fatalf("entered at %+v", p)
	}
	if p := m.To(FPoint{1919, 400}); p != (Point{3839, 400}) {
		t.Fatalf("its last pixel: %+v", p)
	}
	if p := m.To(FPoint{1920, 400}); p != (Point{0, 400}) { // and on to the first one
		t.Fatalf("across: %+v", p)
	}
}

// Different scales: every pixel sent lies on the display the pointer is drawn on, corners included.
func TestRemapScales(t *testing.T) {
	d := Desk{Scale: 1.25, Rects: []Rect{{0, 0, 1920, 1080}, {1920, -300, 2560, 1440}}}
	at, spot := d.Arrange([]Point{{1920, 100}, {1920, -1053}}, 1) // the second above the first, a pixel off
	drawn := d.Arranged(at).On(spot, 1)
	if !Joined(aScreens, drawn) || Overlap(drawn[0], drawn[1], Touch) || drawn[1].Y+drawn[1].H != drawn[0].Y {
		t.Fatalf("drawn %+v", drawn)
	}
	m, b := NewRemap(drawn, d.Rects), Box(drawn)
	for i, r := range drawn {
		o := d.Rects[i]
		first := m.To(FPoint{float64(r.X - b.X), float64(r.Y - b.Y)})
		last := m.To(FPoint{float64(r.X - b.X + r.W - 1), float64(r.Y - b.Y + r.H - 1)})
		if first != (Point{o.X, o.Y + 300}) || last != (Point{o.X + o.W - 1, o.Y + 300 + o.H - 1}) {
			t.Errorf("display %d: %+v … %+v", i, first, last)
		}
	}
	if NewRemap(drawn[:1], d.Rects) != nil {
		t.Error("a map between different displays")
	}
}

func TestJoined(t *testing.T) {
	if Joined(aScreens, []Rect{{1920, 0, 100, 100}, {3000, 0, 100, 100}}) {
		t.Error("one lies apart")
	}
	if !Joined(aScreens, []Rect{{1920, 0, 100, 100}, {-100, 0, 100, 100}}) {
		t.Error("on two sides of this PC")
	}
	if Joined(aScreens, []Rect{{1920, 1080, 100, 100}}) {
		t.Error("corner to corner")
	}
}

// aroundRig: the desktop's machine with the laptop and the phone right of the laptop's second screen.
type aroundRig struct {
	clock *fakeClock
	src   *fakeSource
	z, q  *fakeSink
	m     *Machine
	ts    []Target
}

func newAround(t *testing.T, place Place, state string) *aroundRig {
	t.Helper()
	r := &aroundRig{clock: newClock(), src: &fakeSource{}, z: &fakeSink{}, q: &fakeSink{}}
	r.m = New(r.clock, r.src, func() (Point, error) { return Park(aScreens) }, nil)
	pcs := aPCs(aDesk)
	ls := LinksAround(aScreens, pcs, []Place{place}, aTiles)
	if len(ls) != 1 {
		t.Fatalf("links %+v", ls)
	}
	r.ts = []Target{{Link: ls[0], Sink: r.q, State: state}}
	for _, l := range WorldLinks("z", aScreens, pcs[0].Rects, ls) {
		r.ts = append(r.ts, Target{Link: l, Sink: r.z, State: "ready"})
	}
	r.m.SetTargets(r.ts)
	r.m.Poll(Sample{Pos: Point{1919, 600}, Raw: true, RawDX: 40})
	r.at(t, "z")
	return r
}

func (r *aroundRig) at(t *testing.T, id string) {
	t.Helper()
	if _, on := r.m.Where(); on != id {
		t.Fatalf("the mouse is on %q, want %q", on, id)
	}
}

func (r *aroundRig) move(dx, dy int) {
	r.clock.add(ms(10))
	r.m.Input([]Event{{Kind: EvMove, DX: dx, DY: dy}}, false)
}

var qRight = Place{ID: "q", On: "z", Screen: 1, Edge: Right, At: 60} // y 168..1128 here, 60..1020 on the laptop

func TestMouseGoesOnToThePhoneAtTheLaptop(t *testing.T) {
	r := newAround(t, qRight, "ready")
	r.move(3830, 0) // across both screens, to just before the far side
	r.at(t, "z")
	r.m.Input([]Event{{Kind: EvKey, K: Key{VK: 0x41}}}, false)
	r.move(12, 0) // at the side: only 12 counts, 3 of them past it … it takes a push, not a touch
	r.at(t, "q")
	if r.z.left != 1 || len(r.z.heldAtLeave) != 1 || r.src.captured != 1 || r.src.released != 0 {
		t.Fatalf("left %d holding %v, captured %d, released %d", r.z.left, r.z.heldAtLeave, r.src.captured, r.src.released)
	}
	if r.q.pos.X != 0 || r.q.pos.Y < 430 || r.q.pos.Y > 434 { // y 600 here is 432 down the phone
		t.Fatalf("on the phone at %+v", r.q.pos)
	}
	// and back, at the matching point of the laptop
	r.clock.add(ArriveGuard)
	r.move(0, 100)
	r.move(-5, 0)
	r.at(t, "z")
	if r.q.left != 1 || r.src.released != 0 {
		t.Fatalf("left the phone %d times, released %d", r.q.left, r.src.released)
	}
	if p := r.z.pos; p.X < 3770 || p.X > 3839 || p.Y < 590 || p.Y > 594 { // 532 of the phone is y 700 here, 592 there
		t.Fatalf("back on the laptop at %+v", p)
	}
	r.clock.add(Cooldown)
	// and home through the laptop's near side
	r.move(-3900, 0)
	r.at(t, "")
	if r.src.released != 1 || r.src.at != (Point{1918, 700}) && r.src.at.X > 1918 {
		t.Fatalf("home at %+v", r.src.at)
	}
}

func TestAScrollBarAtTheLaptopsSideKeepsTheMouse(t *testing.T) {
	r := newAround(t, qRight, "ready")
	r.move(3839, 0)
	for range 5 { // a hand drifting, with pauses
		r.move(2, 0)
		r.clock.add(PushGap)
	}
	r.at(t, "z")
	if r.z.pos.X != 3839 {
		t.Fatalf("at %+v", r.z.pos)
	}
	for range 3 {
		r.move(2, 0)
	}
	r.at(t, "q")
}

func TestNoGoingOnWithAButtonHeld(t *testing.T) {
	r := newAround(t, qRight, "ready")
	r.move(3800, 0)
	r.m.Input([]Event{{Kind: EvButton, B: 1}}, false)
	r.move(500, 0)
	r.at(t, "z")
	if r.z.pos.X != 3839 || r.z.buttons != 1 {
		t.Fatalf("a drag didn't stay at the side: %+v %d", r.z.pos, r.z.buttons)
	}
	r.m.Input([]Event{{Kind: EvButton, B: 1, Up: true}}, false)
	r.move(10, 0)
	r.at(t, "q")
}

func TestAPhoneThatDoesntTakeTheMouse(t *testing.T) {
	r := newAround(t, qRight, "ready")
	r.q.refuse = true
	r.move(3830, 0)
	r.move(50, 0)
	r.at(t, "z")
	r.move(50, 0)
	if r.q.entered != 1 || r.z.left != 0 {
		t.Fatalf("asked %d times, left the laptop %d times", r.q.entered, r.z.left)
	}
	r.move(-20, 0) // away from the side once, and again
	r.q.refuse = false
	r.move(50, 0)
	r.at(t, "q")
}

func TestThePointerIsNeverLostWhenTheLaptopGoes(t *testing.T) {
	onPhone := func() *aroundRig {
		r := newAround(t, qRight, "ready")
		r.move(3830, 0)
		r.move(50, 0)
		r.at(t, "q")
		r.clock.add(ArriveGuard)
		return r
	}
	onScreen := func(r *aroundRig) {
		t.Helper()
		r.at(t, "")
		p := r.src.at
		if r.src.released != 1 || p.X < 0 || p.X >= 1920 || p.Y < -1080 || p.Y >= 1080 {
			t.Fatalf("released %d times, at %+v", r.src.released, p)
		}
	}
	r := onPhone() // the laptop went to sleep: only the phone is left
	r.m.SetTargets(r.ts[:1])
	r.at(t, "q")
	r.move(-50, 0)
	onScreen(r)
	r = onPhone() // its link doesn't take the mouse
	r.z.refuse = true
	r.move(-50, 0)
	onScreen(r)
	r = onPhone() // the phone stops answering
	r.q.dead = ByTimeout
	r.m.Tick(Health{})
	onScreen(r)
	r = onPhone() // Ctrl+Alt+Esc
	r.m.Input([]Event{{Kind: EvChord}}, false)
	onScreen(r)
}

// At home nothing leads to a phone at the laptop, and the keys that jump don't either.
func TestAPhoneAtTheLaptopIsOnlyReachedFromIt(t *testing.T) {
	r := newAround(t, qRight, "ready")
	r.m.Return(ByChord)
	r.clock.add(time.Second)
	r.m.SetTargets(r.ts[:1])
	r.m.Poll(Sample{Pos: Point{5759, 600}, Raw: true, RawDX: 40})
	r.at(t, "")
	if r.m.Jump(Right, Point{5000, 600}, true) || r.m.Jump(Right, Point{}, false) {
		t.Fatal("jumped to it")
	}
}

func TestNearNext(t *testing.T) {
	r := newAround(t, qRight, "ready")
	if got := r.m.NearNext(200); len(got) != 0 {
		t.Fatalf("far: %v", got)
	}
	r.move(3700, 0)
	if got := r.m.NearNext(200); !slices.Equal(got, []string{"q"}) {
		t.Fatalf("near: %v", got)
	}
}
