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

// overEdge is the way off the screen over the nearest edge: its direction, and how far until nothing of r is left.
func overEdge(r core.Rect, screen core.Screen) (x, y, way float64) {
	left, top, right, bottom := r.X+r.W, r.Y+r.H, screen.W-r.X, screen.H-r.Y
	switch way = math.Min(math.Min(left, right), math.Min(top, bottom)); way {
	case bottom:
		return 0, 1, way
	case top:
		return 0, -1, way
	case left:
		return -1, 0, way
	default:
		return 1, 0, way
	}
}

// slidesFrom is how far from its place a surface sets off that comes over the screen's edge: a third of its size. From beyond the edge
// its first frames would show a narrow line of it, far from where the user looks.
func slidesFrom(r core.Rect, screen core.Screen) (dx, dy float64) {
	x, y, way := overEdge(r, screen)
	return x * math.Min(way, r.W/3), y * math.Min(way, r.H/3)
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

// reach is how far the furthest side of something w by h is from the point that it grows around: what a change of its size moves most.
func reach(x, y, w, h float64) float64 {
	return max(1, math.Abs(x), math.Abs(w-x), math.Abs(y), math.Abs(h-y))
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
	leaveNear  = 700 * time.Millisecond  // while it is just beside the style: a hand slips off the dock and comes back
	leaveSlow  = 1300 * time.Millisecond // and while it is in the style's strip, on its way from one part to another

	nearStyle = 24 // logical px beyond the strip that count as just beside it
)

// leaves says whether a style goes now that the pointer, which is at p, has been off it for since. stand is where the style stands, at edge.
// Not for good there either: with a maximised window someone may work in it. Beside it only the time is another one: a click there is the
// window's.
func leaves(edge string, stand core.Rect, p core.Point, since time.Duration) bool {
	if stand.Contains(p) {
		return since >= leaveSlow
	}
	switch edge { // towards the windows, away from the edge
	case "top":
		stand.H += nearStyle
	case "bottom":
		stand.Y, stand.H = stand.Y-nearStyle, stand.H+nearStyle
	case "left":
		stand.W += nearStyle
	default:
		return true
	}
	return !stand.Contains(p) || since >= leaveNear
}

// ---- the wait at an edge -------------------------------------------------------------------------------

// Nothing opens for a pointer that only passes: it has to stay a moment. On the handle that is short, for who points at those few px means
// them; on the bare edge beside it, where every throw of the mouse ends, it is longer, and the pointer has to have stopped.
const (
	dwellAtNotch = 80 * time.Millisecond  // the handle of styles A and C
	dwellAtTab   = 150 * time.Millisecond // style B's: a maximised browser has its tabs under it
	dwellAtEdge  = 150 * time.Millisecond // the bare edge
	dwellAtHub   = 60 * time.Millisecond  // style D's edge
	dwellAtBead  = 45 * time.Millisecond  // its bead: who points at 6 px means them, and passing over them takes less
	dwellAtSide  = 220 * time.Millisecond // a maximised window has its scroll bar there
	dwellPassing = 90 * time.Millisecond  // at least, where another screen begins behind the edge: the pointer may be on its way there

	dwellNear = 6 // logical px along the bare edge that still count as standing
)

// waitAt is how long the pointer has to stay to call something: panel is what the edge there opens, "" the style itself; notch says that it
// is on the handle or the bead, passes that another screen begins behind the edge.
func waitAt(style core.Style, panel string, notch, passes bool) time.Duration {
	wait := dwellAtEdge
	switch {
	case panel == core.PanelSide:
		return dwellAtSide
	case style == core.Hub && notch:
		return dwellAtBead
	case style == core.Hub:
		wait = dwellAtHub
	case notch && style == core.Bar:
		wait = dwellAtTab
	case notch:
		wait = dwellAtNotch
	}
	if passes {
		return max(wait, dwellPassing)
	}
	return wait
}

// tapWait is how long a style waits after a tap on its handle, which the window below gets. Style B's island comes to the very place that was
// tapped: there at once, it would take that click itself. The others come beside the handle.
func tapWait(style core.Style) time.Duration {
	if style == core.Bar {
		return dwellAtTab
	}
	return 0
}

// spotAt is what of a calling edge the pointer is on.
type spotAt uint8

const (
	offEdge spotAt = iota // neither, for the moment
	onEdge                // the bare edge
	onNotch               // the handle, also on the edge's rows
)

// dwelling is the pointer's wait at the edge of styles A to C.
type dwelling struct {
	edge string
	on   spotAt
	at   core.Point // where it began
}

// moved looks at the pointer, which is at p, in the middle of the wait, and says whether that begins anew: the pointer has gone on along the
// bare edge, or come from that onto the handle, or left it. On the handle it may move.
func (d *dwelling) moved(on spotAt, p core.Point) bool {
	if on != offEdge && on == d.on && (on == onNotch || !movedAlong(d.edge, d.at, p)) {
		return false
	}
	d.on, d.at = on, p
	return true
}

// movedAlong says whether the pointer has gone on along an edge.
func movedAlong(edge string, from, to core.Point) bool {
	d := to.X - from.X
	if edge == "left" || edge == "right" {
		d = to.Y - from.Y
	}
	return math.Abs(d) > dwellNear
}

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
