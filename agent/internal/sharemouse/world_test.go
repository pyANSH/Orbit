// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import (
	"testing"
	"time"
)

// A MacBook (2940 × 1912 pixels, 2 to a point, primary) with a monitor showing 1920 × 1080 above it, and a
// Windows PC with one 1920 × 1080 monitor to the right of that monitor.
var (
	macScreens = []Screen{{Index: 0, X: 0, Y: 0, W: 2940, H: 1912, Primary: true}, {Index: 1, X: 0, Y: -2160, W: 3840, H: 2160}}
	macDesk    = Desk{Scale: 2, Rects: []Rect{{0, 0, 2940, 1912}, {0, -2160, 3840, 2160}}}
	winScreens = []Screen{{Index: 0, X: 0, Y: 0, W: 1920, H: 1080, Primary: true}}
	winDesk    = Desk{Scale: 1, Rects: []Rect{{0, 0, 1920, 1080}}}
	winOnMac   = Spot{1920, -1080}
)

func TestDeskOnThePlane(t *testing.T) {
	got := winDesk.On(winOnMac, 2)
	if len(got) != 1 || got[0] != (Rect{3840, -2160, 3840, 2160}) {
		t.Fatalf("the Windows monitor on the Mac's desktop: %+v", got)
	}
	if s := winDesk.SpotAt(Point{3840, -2160}, 2); s != winOnMac {
		t.Fatalf("SpotAt: %+v", s)
	}
	mac := macDesk.On(winOnMac.Mirror(), 1)
	if mac[0] != (Rect{-1920, 1080, 1470, 956}) || mac[1] != (Rect{-1920, 0, 1920, 1080}) {
		t.Fatalf("the Mac's displays on the Windows desktop: %+v", mac)
	}
	if OnScreens(macScreens, got) || OnScreens(winScreens, mac) {
		t.Fatal("neither lies on the other's screens")
	}
	if !OnScreens(macScreens, winDesk.On(Spot{1000, -1080}, 2)) {
		t.Fatal("a monitor set down on a screen lies on it")
	}
}

func TestWorldLinksWhereSidesMeet(t *testing.T) {
	ls := WorldLinks("win", macScreens, winDesk.On(winOnMac, 2), nil)
	if len(ls) != 1 || ls[0].Screen.Index != 1 || ls[0].Edge != Right || ls[0].Span != (Span{-2160, 0}) {
		t.Fatalf("the Mac's links: %+v", ls)
	}
	back := WorldLinks("mac", winScreens, macDesk.On(winOnMac.Mirror(), 1), nil)
	if len(back) != 1 || back[0].Edge != Left || back[0].Span != (Span{0, 1080}) {
		t.Fatalf("the Windows PC's links: %+v", back)
	}
	// The MacBook moved under both monitors: its top side leads to the monitor above it and to the Windows PC.
	under := []Screen{{Index: 0, X: 0, Y: 0, W: 2940, H: 1912, Primary: true}, {Index: 1, X: -2370, Y: -2160, W: 3840, H: 2160}}
	ls = WorldLinks("win", under, winDesk.On(Spot{735, -1080}, 2), nil)
	if len(ls) != 2 {
		t.Fatalf("two stretches lead to the Windows PC: %+v", ls)
	}
	for _, l := range ls {
		switch {
		case l.Screen.Index == 1 && l.Edge == Right && l.Span == (Span{-2160, 0}):
		case l.Screen.Index == 0 && l.Edge == Top && l.Span == (Span{1470, 2940}):
		default:
			t.Fatalf("an unexpected stretch: %+v", l)
		}
	}
	// A phone already on that stretch keeps it.
	taken := []Link{{ID: "phone", Screen: macScreens[1], Edge: Right, Span: Span{-2000, -1000}}}
	if ls := WorldLinks("win", macScreens, winDesk.On(winOnMac, 2), taken); len(ls) != 0 {
		t.Fatalf("a taken stretch isn't shared: %+v", ls)
	}
	// Two pixels apart still meet (rounding between scales); far apart doesn't.
	if ls := WorldLinks("win", macScreens, []Rect{{3842, -2160, 3840, 2160}}, nil); len(ls) != 1 {
		t.Fatalf("a gap of two pixels: %+v", ls)
	}
	if ls := WorldLinks("win", macScreens, []Rect{{3900, -2160, 3840, 2160}}, nil); len(ls) != 0 {
		t.Fatalf("a gap of sixty pixels: %+v", ls)
	}
}

func TestWorldCrossesAtTheSamePoint(t *testing.T) {
	l := WorldLinks("win", macScreens, winDesk.On(winOnMac, 2), nil)[0]
	p := Point{3839, -1000}
	if !l.Hit(p) {
		t.Fatal("the right side of the monitor leads to the Windows PC")
	}
	pos := l.Enter(p)
	if pos != (FPoint{0, 1160}) {
		t.Fatalf("enters at %+v", pos)
	}
	if out, _ := l.Out(pos); out {
		t.Fatal("on the Windows PC's display is not back")
	}
	if out, _ := l.Out(FPoint{-6, 1160}); !out {
		t.Fatal("past the left side is back on the monitor")
	}
	if at := l.Back(FPoint{-6, 1160}, 1); at != (Point{3834, -1000}) {
		t.Fatalf("comes back at %+v", at)
	}
	// Off the top of the Windows display there is nothing: the pointer stays on it.
	if got := l.Keep(FPoint{500, -40}); got != (FPoint{500, 0}) {
		t.Fatalf("held at %+v", got)
	}
	// Off its bottom left corner lies the MacBook only from x 2940 on the Mac's desktop: not under the Windows PC.
	if out, _ := l.Out(FPoint{100, 2200}); out {
		t.Fatal("nothing lies under the Windows display")
	}
	if in := l.In(FPoint{300, 1160}); in < 300 || in > 302 {
		t.Fatalf("300 pixels in: %v", in)
	}
	// Brought back from the middle of the display (Ctrl+Alt+Esc): the nearest point of this PC's screens.
	if at := l.Back(FPoint{1000, 1000}, 0); at != (Point{3838, -1160}) {
		t.Fatalf("brought back at %+v", at)
	}
}

func TestMachineOnThePlane(t *testing.T) {
	clock, src, sink := newClock(), &fakeSource{}, &fakeSink{}
	m := New(clock, src, func() (Point, error) { return Park(macScreens) }, nil)
	l := WorldLinks("win", macScreens, winDesk.On(winOnMac, 2), nil)[0]
	m.SetTargets([]Target{{Link: l, Sink: sink, State: "ready"}})
	p := Point{3839, -500}
	m.Poll(Sample{Pos: p})
	clock.add(PushTime + ms(10))
	m.Poll(Sample{Pos: p})
	if ph, id := m.Where(); ph != Away || id != "win" {
		t.Fatalf("the mouse didn't go: %v %q", ph, id)
	}
	if sink.pos != (FPoint{0, 1660}) {
		t.Fatalf("arrived at %+v", sink.pos)
	}
	// A pixel or two back just after arriving doesn't send it home.
	m.Input([]Event{{Kind: EvMove, DX: -2}}, false)
	if ph, _ := m.Where(); ph != Away {
		t.Fatal("left again at once")
	}
	m.Input([]Event{{Kind: EvMove, DX: 400, DY: -100}}, false)
	if sink.pos != (FPoint{400, 1560}) {
		t.Fatalf("moved to %+v", sink.pos)
	}
	clock.add(time.Second)
	m.Input([]Event{{Kind: EvMove, DX: -420}}, false)
	if ph, _ := m.Where(); ph != Home {
		t.Fatal("didn't come back through the side it went through")
	}
	if src.at != (Point{3820, -600}) {
		t.Fatalf("came back at %+v", src.at)
	}
}

func TestSpotOfPlace(t *testing.T) {
	s, ok := SpotOfPlace(macScreens, Place{ID: "win", Screen: 1, Edge: Right, At: 0}, winDesk, 2)
	if !ok || s != winOnMac {
		t.Fatalf("right of the monitor, at its top: %+v %v", s, ok)
	}
	s, ok = SpotOfPlace(winScreens, Place{ID: "mac", Screen: 0, Edge: Left, At: 0}, macDesk, 1)
	if !ok || s != winOnMac.Mirror() {
		t.Fatalf("the Mac left of the Windows monitor: %+v %v", s, ok)
	}
}
