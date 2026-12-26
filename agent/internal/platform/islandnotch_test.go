// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "testing"

// The notch layout (docs/wayfinder/island-smoothness/SPEC.md 3.1, 3.2 and 4), with the M4's 156 × 28 notch on a
// 1512 × 982 display.
func TestMxNotchFromTheScreen(t *testing.T) {
	built := iRect{0, 0, 1512, 982}
	n := mxNotchAt(built, 678, 678, 28)
	if n != (iRect{678, 0, 834, 28}) {
		t.Fatalf("notch %+v, want 156 × 28 at the top centre", n)
	}
	// the built-in display beside a bigger primary one, to its left and lower
	side := iRect{-1512, 100, 0, 1082}
	if n := mxNotchAt(side, 678, 678, 28); n != (iRect{-834, 100, -678, 128}) {
		t.Fatalf("notch on a secondary display %+v", n)
	}
	// no notch: no safe-area inset at the top, or no room between the areas beside it
	if n := mxNotchAt(iRect{0, 0, 1920, 1080}, 0, 0, 0); n != (iRect{}) {
		t.Fatalf("a display without a notch has one: %+v", n)
	}
	if n := mxNotchAt(built, 756, 756, 28); n != (iRect{}) {
		t.Fatalf("no width between the areas: %+v", n)
	}
}

func TestMxNotchShapes(t *testing.T) {
	n := iRect{678, 0, 834, 28}
	// the resting black shape: 2 points in from each side and from the bottom, so it stays hidden behind the notch
	if r := mxNotchRest(n, false); r != (iRect{680, 0, 832, 26}) {
		t.Fatalf("rest %+v, want 152 × 26", r)
	}
	// first contact swells it 16 points wider and 4 taller, still flush with the top
	if r := mxNotchRest(n, true); r != (iRect{672, 0, 840, 30}) {
		t.Fatalf("swell %+v, want 168 × 30", r)
	}
	// a layout w × h grows out of it: centred on the notch, flush with the top, its content below the notch
	if r := mxNotchRect(n, 420, 76); r != (iRect{546, 0, 966, 104}) {
		t.Fatalf("card %+v, want 420 × 104 from the top", r)
	}
}

// First contact (SPEC 3.2.5): the notch swells on a spring of damping ratio 0.55 and response 0.22 s (CA stiffness
// ≈ 815.7, damping ≈ 31.4), both sides at once, and brightens over 90 ms; it springs back the same way.
func TestMxSwellSpring(t *testing.T) {
	k, c := mxCASpring(mxSwellDamp, mxSwellResp)
	if !nearf(k, 815.7, 0.1) || !nearf(c, 31.4, 0.05) {
		t.Fatalf("stiffness %v damping %v, want ≈ 815.7 and ≈ 31.4", k, c)
	}
	o := mxOpeningOf("")
	if k, c := mxCASpring(o.Damp, o.Resp); !nearf(k, 815.7, 0.1) || !nearf(c, 40.0, 0.05) {
		t.Fatalf("the open spring changed: %v %v", k, c)
	}
	rest := mxShapeOf(mxNotchRest(iRect{678, 0, 834, 28}, false), mxNotchRad)
	swell := mxShapeOf(mxNotchRest(iRect{678, 0, 834, 28}, true), mxNotchRad)
	pl := mxPlanFor(mxMotionSwell, rest, swell, mxShape{}, mxOpeningOf(""))
	if pl.W.Delay != 0 || pl.H.Delay != 0 {
		t.Fatalf("a side lags: %+v %+v", pl.W, pl.H)
	}
	if s := pl.At(0.03); s.H <= rest.H || s.W <= rest.W {
		t.Fatalf("at 30 ms both sides should move: %+v", s)
	}
	peak := 0.0
	for ms := 0; ms <= 600; ms++ {
		peak = max(peak, pl.At(float64(ms)/1000).W)
	}
	// damping 0.55 overshoots exp(-π·0.55/√(1-0.55²)) ≈ 12.6 %
	if over := (peak - swell.W) / (swell.W - rest.W); !nearf(over, 0.126, 0.003) {
		t.Fatalf("overshoot %.4f, want ≈ 0.126", over)
	}
	if d := pl.Dur(); d <= 0 || d > 0.5 || pl.At(d) != swell {
		t.Fatalf("Dur %v, end %+v", d, pl.At(d))
	}
	if _, _, inAt, inFor := pl.Fades(); !nearf(inAt+inFor, 0.09, 1e-9) {
		t.Fatalf("the glow takes %v s, want 90 ms", inAt+inFor)
	}
	back := mxPlanFor(mxMotionSwell, swell, rest, mxShape{}, mxOpeningOf(""))
	if back.At(back.Dur()) != rest {
		t.Fatal("doesn't spring back to the rest")
	}
}

// The notch card's top corners are square (only its bottom corners round, SPEC 3.2.2), so a click in a top corner
// reaches the card; a bottom corner outside the curve still goes to the app below (SPEC 5).
func TestMxInShapeFlushTop(t *testing.T) {
	s := mxShape{X: 100, Y: 0, W: 200, H: 100, Rad: 24}
	for _, c := range []struct {
		x, y float64
		in   bool
	}{
		{100.5, 0.5, true},   // the top-left corner
		{299.5, 0.5, true},   // the top-right corner
		{100.5, 99.5, false}, // the bottom-left corner, outside the curve
		{299.5, 99.5, false}, // the bottom-right corner, outside the curve
		{110, 90, true},      // … inside the curve
		{200, 101, false},    // under it
	} {
		if got := mxInShape(s, true, c.x, c.y); got != c.in {
			t.Errorf("flush (%v, %v): %v, want %v", c.x, c.y, got, c.in)
		}
	}
	if mxInShape(s, false, 100.5, 0.5) {
		t.Error("a shape that isn't flush has square top corners")
	}
}

// Every display has the Island at its top centre (SPEC 4): the notch where there is one, else the invisible pill, a
// notch-sized hover area (180 points wide, the menu bar's height) over a see-through 120 × 1 resting shape that
// never swells and is never zero-sized (decision 11: a zero-sized rest lost the open's first frames).
func TestMxTuckOnEveryDisplay(t *testing.T) {
	notched := islandMonitor{Bounds: iRect{0, 0, 1512, 982}, Work: iRect{0, 37, 1512, 982}, Notch: iRect{678, 0, 834, 28}}
	tk := mxTuckOf(notched, "")
	if tk.Pill || tk.Area != notched.Notch {
		t.Fatalf("notch display: %+v, want the real notch as the hover area", tk)
	}
	if r := tk.rest(false); r != (iRect{680, 0, 832, 26}) {
		t.Fatalf("notch rest %+v, want 152 × 26", r)
	}
	if r := tk.rest(true); r != (iRect{672, 0, 840, 30}) {
		t.Fatalf("notch swell %+v", r)
	}

	// a 2560 × 1440 display to the right of the built-in, its menu bar 24 points tall
	ext := islandMonitor{Bounds: iRect{1512, -200, 4072, 1240}, Work: iRect{1512, -176, 4072, 1240}}
	tk = mxTuckOf(ext, "")
	if !tk.Pill || tk.Area != (iRect{2702, -200, 2882, -176}) {
		t.Fatalf("display without a notch: %+v, want a 180 × 24 area at the top centre", tk)
	}
	for _, swell := range []bool{false, true} {
		if r := tk.rest(swell); r != (iRect{2732, -200, 2852, -199}) {
			t.Fatalf("pill rest (swell %v) %+v, want 120 × 1 at the top centre", swell, r)
		}
	}
	// a card grows out of it like out of a notch: its content below the menu bar
	if r := mxNotchRect(tk.Area, 420, 76); r != (iRect{2582, -200, 3002, -100}) {
		t.Fatalf("card on the pill %+v", r)
	}

	// the menu bar hidden (the work area reaches the top): the area keeps a menu bar's height
	hidden := islandMonitor{Bounds: iRect{0, 0, 1920, 1080}, Work: iRect{0, 0, 1920, 1080}}
	if tk := mxTuckOf(hidden, ""); tk.Area.h() != mxMenuBarH || tk.rest(false).h() != 1 {
		t.Fatalf("auto-hidden menu bar: %+v", tk)
	}
}

// island.side (docs/SYNC.md 2a): Centre is the notch or the top-centre pill as ever; Left and Right are always the
// invisible pill, 180 points wide and the menu bar's height, flush with the top, centred at 22 % / 78 % of the
// display's width, moved outward to clear a notch by 8 points and kept inside the display.
func TestMxTuckSides(t *testing.T) {
	notched := islandMonitor{Bounds: iRect{0, 0, 1512, 982}, Work: iRect{0, 37, 1512, 982}, Notch: iRect{678, 0, 834, 28}}
	ext := islandMonitor{Bounds: iRect{1512, -200, 4072, 1240}, Work: iRect{1512, -176, 4072, 1240}}
	for _, side := range []string{"", "center", "top", "LEFT"} { // unknown names are the centre
		if tk := mxTuckOf(notched, side); tk.Pill || tk.Area != notched.Notch {
			t.Fatalf("notch, side %q: %+v", side, tk)
		}
		if tk := mxTuckOf(ext, side); !tk.Pill || tk.Area != (iRect{2702, -200, 2882, -176}) {
			t.Fatalf("no notch, side %q: %+v", side, tk)
		}
	}
	for _, c := range []struct {
		name string
		mon  islandMonitor
		side string
		want iRect
	}{
		{"external left", ext, "left", iRect{1985, -200, 2165, -176}},   // 1512 + 563 - 90
		{"external right", ext, "right", iRect{3418, -200, 3598, -176}}, // 1512 + 1996 - 90
		{"notch left", notched, "left", iRect{242, 0, 422, 37}},         // 332 - 90: clear of the notch already
		{"notch right", notched, "right", iRect{1089, 0, 1269, 37}},     // 1179 - 90
		// an 800-wide display with a wide notch (250 .. 550): at 22 % the area (86 .. 266) would overlap it, at 78 %
		// (534 .. 714) too: both move outward to 8 points clear of it
		{"wide notch left", islandMonitor{Bounds: iRect{0, 0, 800, 600}, Work: iRect{0, 30, 800, 600},
			Notch: iRect{250, 0, 550, 30}}, "left", iRect{62, 0, 242, 30}},
		{"wide notch right", islandMonitor{Bounds: iRect{0, 0, 800, 600}, Work: iRect{0, 30, 800, 600},
			Notch: iRect{250, 0, 550, 30}}, "right", iRect{558, 0, 738, 30}},
		// a notch so wide that clearing it would leave the display: clamped inside it
		{"huge notch left", islandMonitor{Bounds: iRect{0, 0, 600, 400}, Work: iRect{0, 30, 600, 400},
			Notch: iRect{100, 0, 500, 30}}, "left", iRect{0, 0, 180, 30}},
		{"huge notch right", islandMonitor{Bounds: iRect{0, 0, 600, 400}, Work: iRect{0, 30, 600, 400},
			Notch: iRect{100, 0, 500, 30}}, "right", iRect{420, 0, 600, 30}},
		// narrower than the area: as wide as the display
		{"tiny", islandMonitor{Bounds: iRect{0, 0, 150, 100}, Work: iRect{0, 24, 150, 100}}, "right", iRect{0, 0, 150, 24}},
		// a narrow display: 22 % of 400 is 88, the area would start at -2: clamped to the left edge
		{"narrow left", islandMonitor{Bounds: iRect{0, 0, 400, 300}, Work: iRect{0, 24, 400, 300}}, "left", iRect{0, 0, 180, 24}},
		{"narrow right", islandMonitor{Bounds: iRect{0, 0, 400, 300}, Work: iRect{0, 24, 400, 300}}, "right", iRect{220, 0, 400, 24}},
		// the menu bar hidden: a menu bar's height
		{"hidden bar", islandMonitor{Bounds: iRect{0, 0, 1920, 1080}, Work: iRect{0, 0, 1920, 1080}}, "left",
			iRect{332, 0, 512, mxMenuBarH}},
	} {
		tk := mxTuckOf(c.mon, c.side)
		if !tk.Pill || tk.Area != c.want || tk.Bounds != c.mon.Bounds {
			t.Errorf("%s: %+v, want the pill at %v", c.name, tk, c.want)
		}
		if n := c.mon.Notch; n != (iRect{}) && tk.Area.w() == mxPillAreaW && c.mon.Bounds.w() >= n.R+mxSideNotchGap+mxPillAreaW &&
			tk.Area.overlaps(iRect{n.L - mxSideNotchGap, n.T, n.R + mxSideNotchGap, n.B}) {
			t.Errorf("%s: %v overlaps the notch %v", c.name, tk.Area, n)
		}
	}
}

// Whatever grows out of an off-centre pill stays on the display: the card, wings and the call card move sideways
// inside it (flush with the top); at the centre nothing moves.
func TestMxTuckSideCardsFit(t *testing.T) {
	narrow := islandMonitor{Bounds: iRect{0, 0, 800, 600}, Work: iRect{0, 24, 800, 600}}
	left := mxTuckOf(narrow, "left") // 176 - 90 = 86 .. 266
	if left.Area != (iRect{86, 0, 266, 24}) {
		t.Fatalf("left %+v", left)
	}
	if r := left.grown(mxMediaSetW, mxMediaSetH); r != (iRect{0, 0, mxMediaSetW, 24 + mxMediaSetH}) {
		t.Fatalf("settings card on the left %+v, want flush with the display's left and top", r)
	}
	if r := left.grown(100, 50); r != (iRect{126, 0, 226, 74}) {
		t.Fatalf("a small layout stays centred on the pill: %+v", r)
	}
	if r := mxWingsRect(left, 300); r != (iRect{26, 0, 326, 24}) {
		t.Fatalf("wings %+v", r)
	}
	if r, _ := mxCallCard(left, mxMediaExpW, []int32{64}, true); r.L != 0 || r.T != 0 || r.w() != mxMediaExpW {
		t.Fatalf("call card %+v", r)
	}
	right := mxTuckOf(narrow, "right") // 624 - 90 = 534 .. 714
	if r := right.grown(mxMediaSetW, mxMediaSetH); r.R != 800 || r.T != 0 || r.w() != mxMediaSetW {
		t.Fatalf("settings card on the right %+v", r)
	}
	if r := mxWingsRect(right, 300); r != (iRect{474, 0, 774, 24}) {
		t.Fatalf("wings on the right %+v", r)
	}
	// wider than the display: it sticks to the left
	tiny := mxTuckOf(islandMonitor{Bounds: iRect{0, 0, 300, 200}, Work: iRect{0, 24, 300, 200}}, "right")
	if r := tiny.grown(mxMediaSetW, 10); r.L != 0 {
		t.Fatalf("too wide %+v", r)
	}
	// centre: exactly mxNotchRect
	n := mxTuckOf(islandMonitor{Bounds: iRect{0, 0, 1512, 982}, Work: iRect{0, 37, 1512, 982}, Notch: iRect{678, 0, 834, 28}}, "")
	if r := n.grown(420, 76); r != mxNotchRect(n.Area, 420, 76) {
		t.Fatalf("centre card %+v", r)
	}
	// a hand-made tuck (no display bounds) never moves
	if r := (mxTuck{Area: iRect{-50, 0, 50, 24}, Pill: true}).grown(200, 0); r != (iRect{-100, 0, 100, 24}) {
		t.Fatalf("no bounds %+v", r)
	}
}
