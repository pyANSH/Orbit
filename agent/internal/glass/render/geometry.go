// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"math"
	"time"

	"orbit/internal/glass/core"
)

// Where things are on the main screen. That can be another screen from one moment to the next: a monitor wakes later than
// the one beside it, a game changes the resolution. Nothing made for the last one may show then.

// geometry is what of the main screen decides where everything is.
type geometry struct {
	mon  box4
	dpi  uint32
	name string
}

// placed is a surface on the screen: the window that it is drawn in, its own place there (px), and the scale its parts were made for.
type placed struct {
	window     box4
	x, y, w, h float64
	scale      float64
}

// placeOf is where a surface at r belongs, on a screen of which area is the shell's.
func placeOf(r core.Rect, mon, area box4, scale float64) placed {
	px := func(v float64) float64 { return math.Round(v * scale) }
	return placed{window: glassBox(mon), x: px(r.X) + float64(area.l-mon.l), y: px(r.Y) + float64(area.t-mon.t), w: px(r.W), h: px(r.H), scale: scale}
}

// glassBox is the window a surface is drawn in. Covering the whole screen would make Explorer think of a full-screen app: one
// column less.
func glassBox(mon box4) box4 { return box4{mon.l, mon.t, mon.r - 1, mon.b} }

// pixelAt is the pixel that has a logical point. Rounded down on both sides of zero: the row above the screen is not its first.
func pixelAt(p core.Point, scale float64, area box4) (x, y int32) {
	return area.l + int32(math.Floor(p.X*scale)), area.t + int32(math.Floor(p.Y*scale))
}

// middleOf is a pixel's middle in logical px.
func middleOf(x, y int32, scale float64, area box4) core.Point {
	return core.Point{X: (float64(x-area.l) + 0.5) / scale, Y: (float64(y-area.t) + 0.5) / scale}
}

func (b box4) has(x, y int32) bool { return x >= b.l && x < b.r && y >= b.t && y < b.b }

func (b box4) empty() bool { return b.r <= b.l || b.b <= b.t }

// comesFrom is what a surface grows out of and sinks back into. What hangs from the screen's edge would leave a gap there if it slid in with
// a bounce: it grows out of the edge instead.
func comesFrom(s core.Surface) core.Rect {
	if s.From.Empty() && hangs(s.Root) {
		return core.Rect{X: s.R.X + s.R.W*0.15, Y: s.R.Y, W: s.R.W * 0.7, H: 1}
	}
	return s.From
}

// growsAround is the point of a surface that holds still meanwhile, in its own logical px.
func growsAround(s core.Surface) core.Point {
	at := s.Hold
	if at == (core.Point{}) {
		f := comesFrom(s)
		at = core.Point{X: f.X + f.W/2, Y: f.Y + f.H/2}
	}
	if hangs(s.Root) {
		at.Y = s.R.Y
	}
	return core.Point{X: at.X - s.R.X, Y: at.Y - s.R.Y}
}

func bounds(rs []box4) (b box4) {
	for i, r := range rs {
		if b = (box4{min(b.l, r.l), min(b.t, r.t), max(b.r, r.r), max(b.b, r.b)}); i == 0 {
			b = r
		}
	}
	return b
}

// ---- between a style and its edge ----------------------------------------------------------------------

// A called-in style stands a few px off the edge that called it, or (style B's tabs) off the corner. Those rows belong to it as soon as it has stood for a
// moment: the pointer that is pushed against the edge is on the style, and a click there is one on what is next to it. A style
// that stands over the windows all the time (always, small) leaves them to the windows.

// cornerNear is how near (logical px) a part has to end to the corner for the strip to reach into that.
const cornerNear = 24

// styleEdge is the edge of the screen a style comes from, "" for style D, which has none.
func styleEdge(s core.Style) string {
	switch s {
	case core.Float:
		return "bottom"
	case core.Bar:
		return "top"
	case core.Rail:
		return "left"
	}
	return ""
}

// ofStyle says whether a surface is one of the style's own parts and no panel: place is Frame.Place.
func ofStyle(s core.Surface, place core.Rect) bool {
	return s.Root != nil && !s.Root.Call && !s.Small && s.R.X >= place.X && s.R.Y >= place.Y &&
		s.R.X+s.R.W <= place.X+place.W && s.R.Y+s.R.H <= place.Y+place.H
}

// strip is what lies between a part and the edge, into the corner where that is near; empty without such a gap. A part that hangs from the
// edge has only the corner beside it, where it is near: what is between two such parts is the windows' title bar.
func strip(edge string, part, area box4, near int32) box4 {
	r := part
	if edge == "top" && part.t <= area.t {
		switch {
		case part.l > area.l && part.l-area.l <= near:
			return box4{area.l, part.t, part.l, part.b}
		case part.r < area.r && area.r-part.r <= near:
			return box4{part.r, part.t, area.r, part.b}
		}
		return box4{}
	}
	switch edge {
	case "top":
		r.t, r.b = area.t, part.t
	case "bottom":
		r.t, r.b = part.b, area.b
	case "left":
		r.l, r.r = area.l, part.l
	default:
		return box4{}
	}
	if edge == "left" {
		if r.t-area.t <= near {
			r.t = area.t
		}
		if area.b-r.b <= near {
			r.b = area.b
		}
	} else {
		if r.l-area.l <= near {
			r.l = area.l
		}
		if area.r-r.r <= near {
			r.r = area.r
		}
	}
	if r.empty() {
		return box4{}
	}
	return r
}

// inward moves a point of the strip onto the part it belongs to: to the button nearest to the edge, if there is one within a few
// px, else just onto the part.
func inward(edge string, ps []place, r core.Rect, p core.Point) core.Point {
	const deep = 14
	in, end := 0.5, 14.0 // a part's first button begins a little after its end, and the corner is that button's
	if edge == "left" {
		in, end = end, in
	}
	p.X = math.Max(r.X+end, math.Min(r.X+r.W-end, p.X))
	p.Y = math.Max(r.Y+in, math.Min(r.Y+r.H-in, p.Y))
	for d := 0.0; d <= deep; d++ {
		q := p
		switch edge {
		case "top":
			q.Y += d
		case "bottom":
			q.Y -= d
		case "left":
			q.X += d
		}
		// The whole part may be a button (a capsule): one inside it counts first.
		if i := hit(ps, q); i >= 0 && ps[i].Parent != "" {
			return q
		}
	}
	return p
}

// beyond are points just past an edge, along r: a screen there makes the edge a way through.
func beyond(edge string, r, mon box4) (out [3][2]int32) {
	for i := range out {
		x, y := r.l+(r.r-1-r.l)*int32(i)/2, r.t+(r.b-1-r.t)*int32(i)/2
		switch edge {
		case "top":
			y = mon.t - 1
		case "bottom":
			y = mon.b
		case "left":
			x = mon.l - 1
		case "right":
			x = mon.r
		}
		out[i] = [2]int32{x, y}
	}
	return out
}

const (
	leaveAfter = 400 * time.Millisecond  // how long after the pointer has left the style goes
	leaveSlow  = 1300 * time.Millisecond // and while the pointer is in the style's strip, on its way from one part to another
)

// leaves says whether a style goes now that the pointer has been off it for since. between: the pointer is still where the
// style stands. Not for good: with a maximised window someone may work there.
func leaves(between bool, since time.Duration) bool { return !between || since >= leaveSlow }

// ---- the Windows taskbar's strip -----------------------------------------------------------------------

// barStrip is where a taskbar shows when it has slid in. One that hides by itself lies outside but for 2 px, and tells only its size.
func barStrip(mon, bar box4) box4 {
	w, h := bar.r-bar.l, bar.b-bar.t
	if w <= 0 || h <= 0 {
		return box4{}
	}
	s := mon
	switch {
	case w >= h && bar.t+h/2 < (mon.t+mon.b)/2:
		s.b = mon.t + h
	case w >= h:
		s.t = mon.b - h
	case bar.l+w/2 < (mon.l+mon.r)/2:
		s.r = mon.l + w
	default:
		s.l = mon.r - w
	}
	return s
}

// clearOf takes out of a frame what would lie over a strip of the screen, or take the pointer there.
func clearOf(f core.Frame, strip core.Rect) core.Frame {
	off := func(r core.Rect) bool { return overlap(r, strip).Empty() }
	out := f
	out.Surfaces, out.HotEdges = nil, nil
	for _, s := range f.Surfaces {
		if off(s.R) {
			out.Surfaces = append(out.Surfaces, s)
		}
	}
	for _, e := range f.HotEdges {
		if off(e.Span) {
			out.HotEdges = append(out.HotEdges, e)
		}
	}
	return out
}
