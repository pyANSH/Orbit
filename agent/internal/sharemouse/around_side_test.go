// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import "testing"

// A phone left of this PC's screen, right under the other PC's second display: the mouse goes from either to it and
// back, wherever their sides lie on each other (the picture shows them touching).
type sideRig struct {
	*aroundRig
	links []Link
}

func newSide(t *testing.T, zState string) *sideRig {
	t.Helper()
	screens := []Screen{{Index: 0, X: 0, Y: 0, W: 1920, H: 1080, Primary: true}, {Index: 1, X: 0, Y: -1080, W: 1920, H: 1080}}
	pcs := []PCRects{{ID: "z", Rects: []Rect{{1920, 216, 1536, 864}, {-1536, -744, 1536, 864}}}}
	tiles := map[string]Size{"q": {432, 960}}
	r := &sideRig{aroundRig: &aroundRig{clock: newClock(), src: &fakeSource{}, z: &fakeSink{}, q: &fakeSink{}}}
	r.m = New(r.clock, r.src, func() (Point, error) { return Park(screens) }, nil)
	r.links = LinksAround(screens, pcs, []Place{{ID: "q", Screen: 0, Edge: Left, At: 120}}, tiles)
	for _, l := range r.links {
		r.ts = append(r.ts, Target{Link: l, Sink: r.q, State: "ready"})
	}
	if zState != "" {
		for _, l := range WorldLinks("z", screens, pcs[0].Rects, r.links) {
			r.ts = append(r.ts, Target{Link: l, Sink: r.z, State: zState})
		}
	}
	r.m.SetTargets(r.ts)
	return r
}

// toPhone brings the mouse from this PC to the phone.
func (r *sideRig) toPhone(t *testing.T) {
	t.Helper()
	r.m.Poll(Sample{Pos: Point{0, 600}, Raw: true, RawDX: -40})
	r.at(t, "q")
	r.clock.add(ArriveGuard)
}

func TestLinksOfAPhoneBetweenTwoPCs(t *testing.T) {
	r := newSide(t, "ready")
	if len(r.links) != 2 {
		t.Fatalf("links %+v", r.links)
	}
	l := r.links[1]
	if !l.Side || l.On != "z" || l.Screen.Index != 1 || l.Edge != Bottom || l.Span != (Span{-432, 0}) || l.Full != l.Span {
		t.Fatalf("the side under z's display: %+v", l)
	}
}

func TestFromThePhoneToTheOtherPCsScreenAndBack(t *testing.T) {
	r := newSide(t, "ready")
	r.toPhone(t)
	r.move(-200, 0)
	r.move(0, -2000) // up, out of the phone's top
	r.at(t, "z")
	if r.q.left != 1 || r.src.released != 0 {
		t.Fatalf("left the phone %d times, released %d", r.q.left, r.src.released)
	}
	// 231 across the phone is x -201 here: 1335 on that display, whose box starts at -1536, -744
	if p := r.z.pos; p.X < 1330 || p.X > 1340 || p.Y < 790 || p.Y > 863 {
		t.Fatalf("on z at %+v", p)
	}
	r.clock.add(Cooldown)
	r.move(0, 100) // down again, through that display's lower side
	r.at(t, "q")
	if p := r.q.pos; p.X < 225 || p.X > 237 || p.Y > 1 {
		t.Fatalf("on the phone at %+v", p)
	}
	r.clock.add(ArriveGuard)
	r.move(0, 300)
	r.move(600, 0) // and home through the side it was put down with, though it came by the other one
	r.at(t, "")
	if p := r.src.at; p.X < 1 || p.X > 70 || p.Y < 400 || p.Y > 440 {
		t.Fatalf("home at %+v", p)
	}
}

func TestThePhonesOtherSidesHoldTheMouse(t *testing.T) {
	stays := func(name string, r *sideRig, dx, dy int) {
		t.Helper()
		for range 3 {
			r.move(dx, dy)
		}
		if _, on := r.m.Where(); on != "q" {
			t.Fatalf("%s: the mouse is on %q", name, on)
		}
		if p := r.q.pos; p.X < 0 || p.X > 431 || p.Y < 0 || p.Y > 959 {
			t.Fatalf("%s: off the phone at %+v", name, p)
		}
	}
	r := newSide(t, "ready")
	r.toPhone(t)
	stays("left", r, -900, 0)
	stays("bottom", r, 0, 2000)
	r = newSide(t, "")
	r.toPhone(t)
	stays("the other PC is off", r, 0, -2000)
	r = newSide(t, "ask")
	r.toPhone(t)
	stays("the other PC asks first", r, 0, -2000)
	r = newSide(t, "ready")
	r.toPhone(t)
	r.z.refuse = true
	stays("the other PC refuses", r, 0, -2000)
	if r.z.entered != 1 || r.q.left != 0 {
		t.Fatalf("asked %d times, left the phone %d times", r.z.entered, r.q.left)
	}
	r = newSide(t, "ready")
	r.toPhone(t)
	r.m.Input([]Event{{Kind: EvButton, B: 1}}, false) // pulling down or dragging something
	stays("a button is held", r, 0, -2000)
}

// Only the part of the phone's side that lies on the display leads there, at the matching point.
func TestPartOfThePhonesSide(t *testing.T) {
	sp, full, ok := touch(Screen{X: 0, Y: 0, W: 1000, H: 500}, Bottom, Rect{900, 501, 400, 800})
	if !ok || sp != (Span{900, 1000}) || full != (Span{900, 1300}) {
		t.Fatalf("%v %v %v", sp, full, ok)
	}
	l := Link{ID: "q", Screen: Screen{X: 0, Y: 0, W: 1000, H: 500}, Edge: Bottom, Span: sp, Tile: Size{400, 800}, Side: true, Full: full}
	if !l.leads(FPoint{50, -3}) || l.leads(FPoint{150, -3}) {
		t.Fatal("which part leads there")
	}
	if p := l.Enter(Point{950, 499}); p.X < 50 || p.X > 51 || p.Y != 0 {
		t.Fatalf("enters at %+v", p)
	}
	if p := l.Back(FPoint{50, -1}, 1); p.X != 950 {
		t.Fatalf("back at %+v", p)
	}
	if _, _, ok := touch(Screen{X: 0, Y: 0, W: 1000, H: 500}, Bottom, Rect{990, 500, 400, 800}); ok {
		t.Fatal("ten pixels at a corner")
	}
}
