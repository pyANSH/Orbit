// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "testing"

// The Mac's resting shape in each look: behind a notch always the notch's; on a display without one the look's own
// (the Notch hangs from the top edge, the Pill and the Line sit in the menu bar's middle), and the see-through pill
// when the look is Hidden (island.bar off).
func TestMxRestLook(t *testing.T) {
	notched := mxTuckOf(islandMonitor{Bounds: iRect{0, 0, 1512, 982}, Work: iRect{0, 37, 1512, 982}, Notch: iRect{678, 0, 834, 28}}, "")
	ext := mxTuckOf(islandMonitor{Bounds: iRect{1512, -200, 4072, 1240}, Work: iRect{1512, -176, 4072, 1240}}, "")
	for _, rest := range IslandRests {
		l := DefaultIslandLook
		l.Rest = rest
		st := composeIsland(l)
		p := DefaultIslandPrefs
		p.Look, p.Bar = l, true
		shows := mxRestShows(p)
		if shows != (rest != RestHidden) {
			t.Fatalf("%s: shows %v", rest, shows)
		}
		if r, _, flush, vis := mxRestLook(notched, false, st, shows); r != notched.rest(false) || !flush || !vis {
			t.Errorf("%s on a notch: %v (flush %v, visible %v), want the notch", rest, r, flush, vis)
		}
		r, rad, flush, vis := mxRestLook(ext, false, st, shows)
		if rest == RestHidden {
			if vis || r != ext.rest(false) {
				t.Errorf("hidden: %v visible %v, want the see-through pill", r, vis)
			}
			continue
		}
		if !vis || r.w() != st.BarW || r.h() != st.BarH || r.cx() != ext.Area.cx() || r.T < ext.Area.T || r.B > ext.Area.B {
			t.Errorf("%s without a notch: %v (visible %v), want %d×%d in the menu bar at its centre", rest, r, vis, st.BarW, st.BarH)
		}
		if flush != (rest == RestNotch) || (rest == RestNotch) != (r.T == ext.Area.T) || rad <= 0 || rad > float64(st.BarH)/2 {
			t.Errorf("%s without a notch: flush %v, top %d, radius %v", rest, flush, r.T, rad)
		}
	}
	p := DefaultIslandPrefs
	p.Bar = false
	if mxRestShows(p) {
		t.Fatal("bar off still shows")
	}
}

// The media part's height follows the player layout; a custom accent is made readable on the Mac's island.
func TestMxPlayerAndAccent(t *testing.T) {
	seen := map[int32]bool{}
	for _, pl := range IslandPlayers {
		l := DefaultIslandLook
		l.Player = pl
		h := mxPlayerH(composeIsland(l))
		if h < 40 || seen[h] {
			t.Errorf("%s: %d points high", pl, h)
		}
		seen[h] = true
		g := mxPlayerGeom(composeIsland(l), mxMediaExpW, &MediaIslandItem{CanPrev: true, CanNext: true})
		if g.Play.none() || g.Prev.none() || g.Next.none() || g.Title.none() {
			t.Errorf("%s: %+v", pl, g)
		}
	}
	l := DefaultIslandLook
	if mxLookAccent(l, true, 0x123456) != 0x123456 {
		t.Fatal("Same as Orbithread: not the fallback")
	}
	for _, c := range []uint32{0xFFD60A, 0x1E3A8A, 0x000001, 0xFFFFFF} {
		l.Accent = c
		for _, dark := range []bool{true, false} {
			body := map[bool]uint32{true: 0x1C1C1E, false: 0xF2F2F7}[dark]
			if a := mxLookAccent(l, dark, 0); contrastRatio(a, body) < 3 {
				t.Errorf("accent %06x on %06x: %06x reads at %.2f", c, body, a, contrastRatio(a, body))
			}
		}
	}
}
