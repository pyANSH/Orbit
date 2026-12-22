// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import (
	"fmt"
	"math"
	"slices"
)

// Everything round this PC on one plane (PROTOCOL 51.1): between two Windows PCs a phone may sit at any free side of
// any screen, this PC's or that PC's, that PC's displays may lie as the person drew them instead of as its Windows
// has them, and nothing lies on anything else. (With a Mac the older rules stay: Check, Resolve, Links.)

// PCRects is a PC on the plane: its displays on this PC's desktop, in this PC's pixels, in its own order.
type PCRects struct {
	ID    string
	Rects []Rect
}

// surface is a screen a phone can sit at: one of this PC's (on "") or a display of the PC on.
type surface struct {
	on string
	s  Screen
}

func surfaces(screens []Screen, pcs []PCRects) []surface {
	var out []surface
	for _, s := range screens {
		out = append(out, surface{"", s})
	}
	for _, pc := range pcs {
		for i, r := range pc.Rects {
			out = append(out, surface{pc.ID, Screen{Index: i, X: r.X, Y: r.Y, W: r.W, H: r.H}})
		}
	}
	return out
}

// TileRect is where tile t lies at side e of s, at pixels from the side's start.
func TileRect(s Screen, e Edge, at int, t Size) Rect {
	switch e {
	case Left:
		return Rect{s.X - t.W, s.Y + at, t.W, t.H}
	case Right:
		return Rect{s.X + s.W, s.Y + at, t.W, t.H}
	case Top:
		return Rect{s.X + at, s.Y - t.H, t.W, t.H}
	}
	return Rect{s.X + at, s.Y + s.H, t.W, t.H}
}

func hits(r Rect, solid []Rect) bool {
	return slices.ContainsFunc(solid, func(o Rect) bool { return Overlap(r, o, Touch) })
}

// freeAt is the free position of t along side e of s nearest to want (ok false: the side is full).
func freeAt(s Screen, e Edge, want int, t Size, solid []Rect) (int, bool) {
	n, run := EdgeLen(s, e), Run(t, e)
	try := []int{Clamp(want, n, run)}
	for _, o := range solid { // just before and just after everything in the way
		from, size := o.X-s.X, o.W
		if e.vertical() {
			from, size = o.Y-s.Y, o.H
		}
		try = append(try, from-run, from+size)
	}
	best, ok := 0, false
	for _, at := range try {
		if at != Clamp(at, n, run) || hits(TileRect(s, e, at, t), solid) {
			continue
		}
		if !ok || abs(at-want) < abs(best-want) {
			best, ok = at, true
		}
	}
	return best, ok
}

func abs(v int) int { return max(v, -v) }

// ResolveAround is the arrangement as it applies now, where phones may sit at another PC's displays too. A phone
// whose stored place is taken, or gone with its screen or its PC, moves (the stored place is not rewritten): to a
// side of this PC's screens, which leads there whether the other PC is on or not, the same side first and the
// nearest, else to a side of a PC's display. One that fits nowhere is left out. others: more of what lies on the plane, which only a phone that
// has to move keeps away from.
func ResolveAround(screens []Screen, pcs []PCRects, places []Place, tiles map[string]Size, others []Rect) []Place {
	prim, ok := Primary(screens)
	if !ok {
		return nil
	}
	all := surfaces(screens, pcs)
	var solid []Rect
	for _, a := range all {
		solid = append(solid, a.s.rect())
	}
	type moved struct {
		i    int
		p    Place
		from Rect // where it was drawn
	}
	out := make([]*Place, len(places))
	var move []moved
	for i, p := range places {
		t, known := tiles[p.ID]
		if !known || !ValidEdge(p.Edge) {
			continue
		}
		s, gone := prim, true
		if j := slices.IndexFunc(all, func(a surface) bool { return a.on == p.On && a.s.Index == p.Screen }); j >= 0 {
			s, gone = all[j].s, false
		} else if j := slices.IndexFunc(all, func(a surface) bool { return p.On != "" && a.on == p.On }); j >= 0 {
			s = all[j].s // that display is gone: near the PC's first one
		} else { // the screen is gone, or the PC: the main screen, same side
			p.On, p.Screen, gone = "", prim.Index, false
		}
		p.At = Clamp(p.At, EdgeLen(s, p.Edge), Run(t, p.Edge))
		r := TileRect(s, p.Edge, p.At, t)
		if gone || hits(r, solid) {
			move = append(move, moved{i, p, r})
			continue
		}
		solid = append(solid, r)
		out[i] = &p
	}
	solid = append(solid, others...)
	for _, m := range move { // after the ones that stay, so none loses its place to one that moves
		t := tiles[m.p.ID]
		bestRank, bestD := math.MaxInt, math.MaxFloat64
		for _, a := range all {
			for _, e := range []Edge{Right, Left, Top, Bottom} {
				rank := 2
				if a.on == "" {
					rank = 1
					if e == m.p.Edge {
						rank = 0
					}
				}
				want := m.from.X - a.s.X
				if e.vertical() {
					want = m.from.Y - a.s.Y
				}
				at, ok := freeAt(a.s, e, want, t, solid)
				if !ok {
					continue
				}
				r := TileRect(a.s, e, at, t)
				d := math.Hypot(float64(r.X-m.from.X), float64(r.Y-m.from.Y))
				if rank < bestRank || rank == bestRank && d < bestD {
					bestRank, bestD = rank, d
					out[m.i] = &Place{ID: m.p.ID, On: a.on, Screen: a.s.Index, Edge: e, At: at}
				}
			}
		}
		if p := out[m.i]; p != nil {
			i := slices.IndexFunc(all, func(a surface) bool { return a.on == p.On && a.s.Index == p.Screen })
			solid = append(solid, TileRect(all[i].s, p.Edge, p.At, t))
		}
	}
	var res []Place
	for _, p := range out {
		if p != nil {
			res = append(res, *p)
		}
	}
	return res
}

// CheckAround is Check where phones may sit at the displays of pcs too, and nothing may lie on anything else.
func CheckAround(screens []Screen, pcs []PCRects, places []Place, tiles map[string]Size, names map[string]string) ([]Place, error) {
	all := surfaces(screens, pcs)
	type tile struct {
		id string
		r  Rect
	}
	var laid []tile
	out := make([]Place, 0, len(places))
	for _, p := range places {
		switch {
		case p.ID == "" || len(p.ID) > 200:
			return nil, &PlaceError{CodeBad, "A device in the arrangement has no id."}
		case slices.ContainsFunc(out, func(o Place) bool { return o.ID == p.ID }):
			return nil, &PlaceError{CodeBad, "A device is in the arrangement twice."}
		}
		t, ok := tiles[p.ID]
		if !ok {
			return nil, &PlaceError{CodeUnknown, "One of the devices isn't one Orbithread can share the mouse with."}
		}
		i := slices.IndexFunc(all, func(a surface) bool { return a.on == p.On && a.s.Index == p.Screen })
		switch {
		case i < 0 && p.On == "":
			return nil, &PlaceError{CodeBad, "That screen isn't connected to this PC."}
		case i < 0:
			return nil, &PlaceError{CodeBad, fmt.Sprintf("%s has no such screen in the arrangement.", nameOf(names, p.On))}
		case !ValidEdge(p.Edge):
			return nil, &PlaceError{CodeBad, "A device must sit on the left, right, top or bottom of a screen."}
		}
		s := all[i].s
		p.At = Clamp(p.At, EdgeLen(s, p.Edge), Run(t, p.Edge))
		r := TileRect(s, p.Edge, p.At, t)
		for _, a := range all {
			if !Overlap(r, a.s.rect(), Touch) {
				continue
			}
			if a.on == "" {
				return nil, &PlaceError{CodeInner, fmt.Sprintf("%s can't lie on top of this PC's screens.", nameOf(names, p.ID))}
			}
			return nil, &PlaceError{CodeOverlap, fmt.Sprintf("%s and %s can't lie on top of each other.", nameOf(names, p.ID), nameOf(names, a.on))}
		}
		for _, o := range laid {
			if Overlap(r, o.r, Touch) {
				return nil, &PlaceError{CodeOverlap, fmt.Sprintf("%s and %s can't lie on top of each other.", nameOf(names, p.ID), nameOf(names, o.id))}
			}
		}
		laid = append(laid, tile{p.ID, r})
		out = append(out, p)
	}
	return out, nil
}

// LinksAround turns what ResolveAround gave into links: the side each phone was put down with, and every other side
// of it that lies on a screen or a display too (Side), so the mouse crosses wherever the picture shows them touching.
func LinksAround(screens []Screen, pcs []PCRects, places []Place, tiles map[string]Size) []Link {
	all := surfaces(screens, pcs)
	var out []Link
	for _, p := range places {
		i := slices.IndexFunc(all, func(a surface) bool { return a.on == p.On && a.s.Index == p.Screen })
		t, known := tiles[p.ID]
		if i < 0 || !known {
			continue
		}
		sp := span(all[i].s, p.Edge, p.At, Run(t, p.Edge))
		if sp.From >= sp.To {
			continue
		}
		l := Link{ID: p.ID, On: p.On, Screen: all[i].s, Edge: p.Edge, Span: sp, Tile: t}
		if p.On != "" {
			l.Screens = screens
		}
		out = append(out, l)
		r := TileRect(all[i].s, p.Edge, p.At, t)
		for j, a := range all {
			if j == i {
				continue
			}
			for _, e := range []Edge{Right, Left, Top, Bottom} {
				if sp, full, ok := touch(a.s, e, r); ok {
					out = append(out, Link{ID: p.ID, On: a.on, Screen: a.s, Edge: e, Span: sp, Tile: t, Screens: screens, Side: true, Full: full})
				}
			}
		}
	}
	return out
}

// touch is the stretch of side e of s that r lies on, and r's whole side there; ok false: they don't meet there.
func touch(s Screen, e Edge, r Rect) (sp, full Span, ok bool) {
	gap := 0
	switch e {
	case Right:
		gap = r.X - (s.X + s.W)
	case Left:
		gap = r.X + r.W - s.X
	case Bottom:
		gap = r.Y - (s.Y + s.H)
	default:
		gap = r.Y + r.H - s.Y
	}
	full = Span{r.X, r.X + r.W}
	if e.vertical() {
		full = Span{r.Y, r.Y + r.H}
	}
	start := edgeStart(s, e)
	sp = Span{max(full.From, start), min(full.To, start+EdgeLen(s, e))}
	return sp, full, abs(gap) <= Touch && sp.To-sp.From >= MinTouch
}

// Joined reports whether every one of rects can be reached from screens over sides that lie on each other: no
// display of a PC lies apart.
func Joined(screens []Screen, rects []Rect) bool {
	got := make([]bool, len(rects))
	var todo []Rect
	for _, s := range screens {
		todo = append(todo, s.rect())
	}
	n := 0
	for len(todo) > 0 {
		a := todo[0]
		todo = todo[1:]
		for i, r := range rects {
			if !got[i] && meets(a, r) {
				got[i] = true
				n++
				todo = append(todo, r)
			}
		}
	}
	return n == len(rects)
}

// meets: a side of a and the opposite side of b lie on each other for at least MinTouch.
func meets(a, b Rect) bool {
	x := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	y := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	return abs(x) <= Touch && y >= MinTouch || abs(y) <= Touch && x >= MinTouch
}

// maxSettle bounds the work of Settle for a PC that says very many displays.
const maxSettle = 64

// Settle is how far rects (one PC's displays) must move to lie against one of screens and on nothing (solid: what
// else is there), as little as can be. ok false: nowhere.
func Settle(screens []Screen, rects, solid []Rect) (Point, bool) {
	all := slices.Clone(solid)
	for _, s := range screens {
		all = append(all, s.rect())
	}
	if len(rects) == 0 || len(rects)*len(all) > maxSettle*4 {
		return Point{}, false
	}
	at := func(d Point) []Rect {
		out := slices.Clone(rects)
		for i := range out {
			out[i].X, out[i].Y = out[i].X+d.X, out[i].Y+d.Y
		}
		return out
	}
	best, bestD := Point{}, math.MaxFloat64
	try := func(d Point) {
		if h := math.Hypot(float64(d.X), float64(d.Y)); h < bestD {
			moved := at(d)
			if !slices.ContainsFunc(moved, func(r Rect) bool { return hits(r, all) }) && len(WorldLinks("", screens, moved, nil)) > 0 {
				best, bestD = d, h
			}
		}
	}
	try(Point{})
	// how far along the side: as it is, just enough to share a good stretch, or flush with anything there
	along := func(from, size int, s0, s1 int, ends func(Rect) (int, int)) []int {
		share := min(size, s1-s0) / 2
		out := []int{min(max(0, s0+share-from-size), s1-share-from)}
		for _, o := range all {
			a, b := ends(o)
			for _, r := range rects {
				ra, rb := ends(r)
				out = append(out, a-rb, b-ra, a-ra, b-rb)
			}
		}
		return out
	}
	xs := func(r Rect) (int, int) { return r.X, r.X + r.W }
	ys := func(r Rect) (int, int) { return r.Y, r.Y + r.H }
	for _, s := range screens {
		for _, r := range rects {
			for _, dy := range along(r.Y, r.H, s.Y, s.Y+s.H, ys) {
				try(Point{s.X + s.W - r.X, dy})
				try(Point{s.X - r.X - r.W, dy})
			}
			for _, dx := range along(r.X, r.W, s.X, s.X+s.W, xs) {
				try(Point{dx, s.Y + s.H - r.Y})
				try(Point{dx, s.Y - r.Y - r.H})
			}
		}
	}
	return best, bestD < math.MaxFloat64
}

// ---- a PC's displays as the person laid them out ----------------------------------------------------------------

// Arranged is d with its displays' top left corners at at (its own pixels, d's order): what is drawn and crossed.
// Positions on it are turned back into d's own by Remap.
func (d Desk) Arranged(at []Point) Desk {
	if len(at) != len(d.Rects) {
		return d
	}
	out := Desk{Scale: d.Scale, Rects: slices.Clone(d.Rects)}
	for i, p := range at {
		out.Rects[i].X, out.Rects[i].Y = p.X, p.Y
	}
	return out
}

// main is the index of d's primary display: the one at the desktop's origin.
func (d Desk) main() int {
	return max(0, slices.IndexFunc(d.Rects, func(r Rect) bool { return r.X == 0 && r.Y == 0 }))
}

// Arrange turns the displays' corners as drawn on this PC's desktop (its pixels, d's order) into d's own pixels, for
// Arranged, and says where the desktop then lies. Sides a rounding apart are put on each other; the primary display
// keeps its place in d, so the spot means the same with and without the arrangement.
func (d Desk) Arrange(drawn []Point, local float64) ([]Point, Spot) {
	sr := d.scale()
	at := make([]Point, len(drawn))
	for i, p := range drawn {
		at[i] = Point{int(math.Round(float64(p.X-drawn[0].X) / local * sr)), int(math.Round(float64(p.Y-drawn[0].Y) / local * sr))}
	}
	tol := int(math.Ceil(sr/local)) + 1
	stick := func(v int, n int, o, on int) int {
		for _, w := range []int{o + on, o - n, o, o + on - n} {
			if abs(v-w) <= tol {
				return w
			}
		}
		return v
	}
	for i := range at {
		for j := range i {
			ri, rj := d.Rects[i], d.Rects[j]
			at[i].X = stick(at[i].X, ri.W, at[j].X, rj.W)
			at[i].Y = stick(at[i].Y, ri.H, at[j].Y, rj.H)
		}
	}
	m := d.main()
	o := Point{at[m].X - d.Rects[m].X, at[m].Y - d.Rects[m].Y}
	for i := range at {
		at[i].X, at[i].Y = at[i].X-o.X, at[i].Y-o.Y
	}
	return at, Spot{float64(drawn[m].X)/local - float64(d.Rects[m].X)/sr, float64(drawn[m].Y)/local - float64(d.Rects[m].Y)/sr}
}

// Remap turns a position on a PC's displays as drawn (from the box round them, this PC's pixels) into the PC's own
// desktop pixels (from the box round its own displays).
type Remap struct {
	drawn, own []Rect // the same displays, each from its box
}

// NewRemap maps drawn (this PC's pixels) onto own (the PC's), display by display; nil when they don't match.
func NewRemap(drawn, own []Rect) *Remap {
	if len(drawn) == 0 || len(drawn) != len(own) {
		return nil
	}
	from := func(rs []Rect) []Rect {
		b, out := Box(rs), slices.Clone(rs)
		for i := range out {
			out[i].X, out[i].Y = out[i].X-b.X, out[i].Y-b.Y
		}
		return out
	}
	return &Remap{from(drawn), from(own)}
}

// To is pos as the PC's own desktop pixel: always one on a display.
func (r *Remap) To(pos FPoint) Point {
	best, bestD := 0, math.MaxFloat64
	for i, d := range r.drawn {
		dx := max(float64(d.X)-pos.X, 0, pos.X-float64(d.X+d.W-1))
		dy := max(float64(d.Y)-pos.Y, 0, pos.Y-float64(d.Y+d.H-1))
		if h := math.Hypot(dx, dy); h < bestD {
			best, bestD = i, h
		}
	}
	d, o := r.drawn[best], r.own[best]
	on := func(v float64, from, n, to, m int) int {
		if n < 2 {
			return to
		}
		t := min(max((v-float64(from))/float64(n-1), 0), 1) // its last pixel is the last pixel there
		return to + int(math.Round(t*float64(m-1)))
	}
	return Point{on(pos.X, d.X, d.W, o.X, o.W), on(pos.Y, d.Y, d.H, o.Y, o.H)}
}
