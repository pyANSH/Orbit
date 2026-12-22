// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import (
	"math"
	"slices"
)

// Another PC on the plane. A phone is one tile on one side of one screen (Place). Another PC is every one of its
// displays, laid out as that PC has them, set down anywhere beside this PC's screens: the mouse crosses wherever a
// side of one of this PC's screens and a side of one of that PC's displays lie on each other, at the same point,
// and comes back the same way. Both PCs hold the same arrangement (the one mirrors the other's Spot), so the way
// there and the way back are one line.

// Rect is a rectangle in pixels.
type Rect struct{ X, Y, W, H int }

func (r Rect) empty() bool { return r.W <= 0 || r.H <= 0 }

// Touch is how many pixels two sides may be apart, or run into each other, and still lie on each other: two PCs
// with different scales round the same line to different pixels.
const Touch = 2

// MinTouch is the shortest stretch two sides must share to lead anywhere.
const MinTouch = 16

// Desk is another PC's desktop: its displays in its own pixels and how many of those make one of its own units
// (a point on a Mac, 96 dpi on Windows; the primary display's scale counts for all, so the displays keep meeting
// where they meet there).
type Desk struct {
	Scale float64
	Rects []Rect
}

// Known reports whether d says anything.
func (d Desk) Known() bool { return len(d.Rects) > 0 }

func (d Desk) scale() float64 {
	if d.Scale >= 0.25 && d.Scale <= 16 {
		return d.Scale
	}
	return 1
}

// OneDisplay is the desktop of a PC that only said a size (an Orbit from before, or nothing yet): one display.
func OneDisplay(pixels, logical Size) Desk {
	pixels = PCTile(pixels)
	d := Desk{Scale: 1, Rects: []Rect{{0, 0, pixels.W, pixels.H}}}
	if logical.W >= 16 && logical.H >= 16 {
		d.Scale = float64(pixels.W) / float64(logical.W)
	}
	return d
}

// Spot is where another PC's desktop origin (the top left of its primary display) lies on this PC's desktop, in
// this PC's own units. The other PC's spot for this one is the same with both signs turned.
type Spot struct{ X, Y float64 }

// Mirror is the spot as the other PC holds it.
func (s Spot) Mirror() Spot { return Spot{-s.X, -s.Y} }

// On is d's displays on this PC's desktop, in this PC's pixels (local of them to one of its own units).
func (d Desk) On(spot Spot, local float64) []Rect {
	sr := d.scale()
	at := func(q int, o float64) int { return int(math.Round((float64(q)/sr + o) * local)) }
	out := make([]Rect, 0, len(d.Rects))
	for _, r := range d.Rects {
		x0, y0 := at(r.X, spot.X), at(r.Y, spot.Y)
		x1, y1 := at(r.X+r.W, spot.X), at(r.Y+r.H, spot.Y)
		out = append(out, Rect{x0, y0, max(1, x1-x0), max(1, y1-y0)})
	}
	return out
}

// SpotAt is the spot that puts the top left of the box round d's displays at p (this PC's pixels).
func (d Desk) SpotAt(p Point, local float64) Spot {
	b := Box(d.Rects)
	sr := d.scale()
	return Spot{float64(p.X)/local - float64(b.X)/sr, float64(p.Y)/local - float64(b.Y)/sr}
}

// Box is the smallest rectangle round rects.
func Box(rects []Rect) Rect {
	if len(rects) == 0 {
		return Rect{}
	}
	x0, y0, x1, y1 := math.MaxInt, math.MaxInt, math.MinInt, math.MinInt
	for _, r := range rects {
		x0, y0 = min(x0, r.X), min(y0, r.Y)
		x1, y1 = max(x1, r.X+r.W), max(y1, r.Y+r.H)
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

func (s Screen) rect() Rect { return Rect{s.X, s.Y, s.W, s.H} }

// Overlap reports whether a and b share more than tol pixels both ways.
func Overlap(a, b Rect, tol int) bool {
	return min(a.X+a.W, b.X+b.W)-max(a.X, b.X) > tol && min(a.Y+a.H, b.Y+b.H)-max(a.Y, b.Y) > tol
}

// OnScreens reports whether one of rects lies on one of this PC's screens (more than Touch pixels of it).
func OnScreens(screens []Screen, rects []Rect) bool {
	for _, s := range screens {
		for _, r := range rects {
			if Overlap(s.rect(), r, Touch) {
				return true
			}
		}
	}
	return false
}

// SpotOfPlace is the spot an arrangement from before the plane meant: the box round the PC's displays against
// side p.Edge of screen p.Screen, p.At pixels from its start.
func SpotOfPlace(screens []Screen, p Place, d Desk, local float64) (Spot, bool) {
	rs := d.On(Spot{}, local)
	if len(rs) == 0 || !ValidEdge(p.Edge) {
		return Spot{}, false
	}
	b := Box(rs)
	tiles := map[string]Size{p.ID: {b.W, b.H}}
	ok := Resolve(screens, []Place{p}, tiles)
	if len(ok) == 0 {
		return Spot{}, false
	}
	p = ok[0]
	i, _ := screenAt(screens, p.Screen)
	s := screens[i]
	var at Point
	switch p.Edge {
	case Left:
		at = Point{s.X - b.W, s.Y + p.At}
	case Right:
		at = Point{s.X + s.W, s.Y + p.At}
	case Top:
		at = Point{s.X + p.At, s.Y - b.H}
	default:
		at = Point{s.X + p.At, s.Y + s.H}
	}
	return d.SpotAt(at, local), true
}

// World is what the links of a PC on the plane share: positions on it ("tile pixels") count from Origin.
type World struct {
	Origin  Point    // the top left of the box round the PC's displays, on this PC's desktop
	Rects   []Rect   // the PC's displays, from Origin
	Screens []Screen // this PC's screens
}

// WorldLinks is the links to the PC id whose displays lie at rects on this PC's desktop: one for every stretch
// where a side of a screen and the opposite side of a display lie on each other. A stretch another screen touches,
// or one of taken already covers (a phone sits there), is left out.
func WorldLinks(id string, screens []Screen, rects []Rect, taken []Link) []Link {
	rects = slices.DeleteFunc(slices.Clone(rects), Rect.empty)
	if len(rects) == 0 || len(screens) == 0 {
		return nil
	}
	b := Box(rects)
	w := &World{Origin: Point{b.X, b.Y}, Screens: screens}
	for _, r := range rects {
		w.Rects = append(w.Rects, Rect{r.X - b.X, r.Y - b.Y, r.W, r.H})
	}
	near := func(a, b int) bool { return a-b <= Touch && b-a <= Touch }
	var out []Link
	for i, s := range screens {
		for _, e := range []Edge{Right, Left, Top, Bottom} {
			inner := Touching(screens, i, e)
			for _, r := range rects {
				var on bool
				var sp Span
				switch e {
				case Right:
					on, sp = near(r.X, s.X+s.W), Span{max(s.Y, r.Y), min(s.Y+s.H, r.Y+r.H)}
				case Left:
					on, sp = near(r.X+r.W, s.X), Span{max(s.Y, r.Y), min(s.Y+s.H, r.Y+r.H)}
				case Bottom:
					on, sp = near(r.Y, s.Y+s.H), Span{max(s.X, r.X), min(s.X+s.W, r.X+r.W)}
				case Top:
					on, sp = near(r.Y+r.H, s.Y), Span{max(s.X, r.X), min(s.X+s.W, r.X+r.W)}
				}
				if !on || sp.To-sp.From < MinTouch {
					continue
				}
				// a pixel or two shared with the next screen's stretch is rounding, not a clash
				clash := func(o Span) bool { return min(sp.To, o.To)-max(sp.From, o.From) > 2*Touch }
				if slices.ContainsFunc(inner, clash) {
					continue
				}
				same := func(l Link) bool { return l.On == "" && l.Screen.Index == s.Index && l.Edge == e && clash(l.Span) }
				if slices.ContainsFunc(taken, same) || slices.ContainsFunc(out, same) {
					continue
				}
				out = append(out, Link{ID: id, Screen: s, Edge: e, Span: sp, Tile: Size{b.W, b.H}, World: w})
			}
		}
	}
	return out
}

// in reports whether pos is on one of the PC's displays.
func (w *World) in(pos FPoint) bool {
	for _, r := range w.Rects {
		if pos.X >= float64(r.X) && pos.X < float64(r.X+r.W) && pos.Y >= float64(r.Y) && pos.Y < float64(r.Y+r.H) {
			return true
		}
	}
	return false
}

// hold is the point of the PC's displays nearest to pos.
func (w *World) hold(pos FPoint) FPoint {
	best, bestD := pos, math.MaxFloat64
	for _, r := range w.Rects {
		p := FPoint{min(max(pos.X, float64(r.X)), float64(r.X+r.W-1)), min(max(pos.Y, float64(r.Y)), float64(r.Y+r.H-1))}
		if d := math.Hypot(p.X-pos.X, p.Y-pos.Y); d < bestD {
			best, bestD = p, d
		}
	}
	return best
}

// home is the screen of this PC that pos has reached (ok false: none). A screen counts from a little outside its
// sides, so a gap of a pixel between it and the display doesn't hold the pointer.
func (w *World) home(pos FPoint) (Screen, bool) {
	if w.in(pos) {
		return Screen{}, false
	}
	x, y := pos.X+float64(w.Origin.X), pos.Y+float64(w.Origin.Y)
	g := float64(Touch + 1)
	for _, s := range w.Screens {
		if x >= float64(s.X)-g && x < float64(s.X+s.W)+g && y >= float64(s.Y)-g && y < float64(s.Y+s.H)+g {
			return s, true
		}
	}
	return Screen{}, false
}

// enter is where the mouse appears on the PC when it leaves this one at p through side e: the same point, just
// across the line.
func (w *World) enter(e Edge, p Point) FPoint {
	q := FPoint{float64(p.X - w.Origin.X), float64(p.Y - w.Origin.Y)}
	switch e {
	case Right:
		q.X++
	case Left:
		q.X--
	case Bottom:
		q.Y++
	default:
		q.Y--
	}
	return w.hold(q)
}

// away is how far pos is from this PC's nearest screen (0 on one).
func (w *World) away(pos FPoint) float64 {
	x, y := pos.X+float64(w.Origin.X), pos.Y+float64(w.Origin.Y)
	best := math.MaxFloat64
	for _, s := range w.Screens {
		dx := max(float64(s.X)-x, 0, x-float64(s.X+s.W-1))
		dy := max(float64(s.Y)-y, 0, y-float64(s.Y+s.H-1))
		best = min(best, math.Hypot(dx, dy))
	}
	if best == math.MaxFloat64 {
		return 0
	}
	return best
}

// back is where the pointer comes back on this PC from pos: that point when it is on a screen, else the nearest
// point of the nearest screen. Always a pixel inside the screen's sides, so it doesn't rest on a line that leads
// away again.
func (w *World) back(pos FPoint) Point {
	return nearestOn(w.Screens, pos.X+float64(w.Origin.X), pos.Y+float64(w.Origin.Y))
}

// nearestOn is the point of screens nearest to (x, y), a pixel inside their sides.
func nearestOn(screens []Screen, x, y float64) Point {
	var best Point
	bestD := math.MaxFloat64
	for _, s := range screens {
		in := 1
		if s.W < 3 || s.H < 3 {
			in = 0
		}
		cx := min(max(x, float64(s.X+in)), float64(s.X+s.W-1-in))
		cy := min(max(y, float64(s.Y+in)), float64(s.Y+s.H-1-in))
		if d := math.Hypot(cx-x, cy-y); d < bestD {
			best, bestD = Point{int(math.Round(cx)), int(math.Round(cy))}, d
		}
	}
	return best
}
