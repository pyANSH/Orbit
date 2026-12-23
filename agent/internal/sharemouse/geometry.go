// SPDX-License-Identifier: GPL-3.0-or-later

// Package sharemouse is the platform-free part of "Shared mouse and keyboard" (PROTOCOL 51): where the owner's
// devices sit around this PC's screens, which stretch of which screen edge leads to which device, the state
// machine that moves the mouse over and back, the low-level hook filter's decisions and the key tables. Nothing
// here calls the operating system; the Windows hooks (platform/sharemouse_windows.go) and the server glue
// (server/sharemouse*.go) are thin and call into it.
package sharemouse

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// Screen is one of this PC's displays in physical pixels of the virtual desktop (platform.Monitors).
type Screen struct {
	Index   int
	X, Y    int
	W, H    int
	Primary bool
}

// Size is a width and a height in pixels.
type Size struct{ W, H int }

// Point is a position in pixels.
type Point struct{ X, Y int }

// Edge is the side of a screen a device sits on.
type Edge string

const (
	Left   Edge = "left"
	Right  Edge = "right"
	Top    Edge = "top"
	Bottom Edge = "bottom"
)

// ValidEdge reports whether e is one of the four sides.
func ValidEdge(e Edge) bool { return e == Left || e == Right || e == Top || e == Bottom }

// vertical: the edge runs top to bottom (left, right).
func (e Edge) vertical() bool { return e == Left || e == Right }

// Place is where one device sits: on screen index Screen, on its side Edge, At pixels from the start of that
// edge (the top for left / right, the left for top / bottom) to the start of the tile.
type Place struct {
	ID     string `json:"id"`
	Screen int    `json:"screen"`
	Edge   Edge   `json:"edge"`
	At     int    `json:"at"`
	// On: the PC whose display Screen is, a phone at another PC's screen (around.go); "" = one of this PC's own.
	On string `json:"on,omitempty"`
}

// Defaults of the tile sizes until the device says (PROTOCOL 51.1).
var (
	DefaultPC    = Size{1920, 1080}
	DefaultPhone = Size{1080, 2400}
)

// PhoneScale: a phone is drawn at 0.4 of its pixel count (its pixels are much smaller than a monitor's).
const PhoneScale = 0.4

// Corner is how close to a screen's corner the mouse never crosses (pixels).
const Corner = 24

// PCTile is another PC's tile: its own virtual desktop at 1:1 (DefaultPC until known).
func PCTile(desk Size) Size {
	if desk.W < 16 || desk.H < 16 {
		return DefaultPC
	}
	return desk
}

// PhoneTile is a phone's tile: its screen as turned now × PhoneScale (DefaultPhone until known).
func PhoneTile(screen Size) Size {
	if screen.W < 16 || screen.H < 16 {
		screen = DefaultPhone
	}
	return Size{max(1, int(math.Round(float64(screen.W)*PhoneScale))), max(1, int(math.Round(float64(screen.H)*PhoneScale)))}
}

// EdgeLen is the length of side e of s.
func EdgeLen(s Screen, e Edge) int {
	if e.vertical() {
		return s.H
	}
	return s.W
}

// edgeStart is the absolute coordinate along the edge's axis where it starts (y for left / right, x for top / bottom).
func edgeStart(s Screen, e Edge) int {
	if e.vertical() {
		return s.Y
	}
	return s.X
}

// Run is how long tile t lies along edge e (h on left / right, w on top / bottom).
func Run(t Size, e Edge) int {
	if e.vertical() {
		return t.H
	}
	return t.W
}

// Clamp puts at into 0 … edgeLen − run (0 when the tile is longer than the edge).
func Clamp(at, edgeLen, run int) int {
	if run >= edgeLen {
		return 0
	}
	return min(max(at, 0), edgeLen-run)
}

// Span is a stretch [From, To) along an edge's axis, absolute (desktop) coordinates.
type Span struct{ From, To int }

func (a Span) overlaps(b Span) bool { return a.From < b.To && b.From < a.To }

// Touching lists the stretches of side e of screens[i] where another screen touches it (the pointer goes on to
// that screen there, so no device may sit on them). The same rule as the dashboard's (lib/sharemouse.ts inner):
// the other screen's opposite side lies exactly on this edge's line and the two ranges share more than zero pixels;
// a shared corner alone doesn't count.
func Touching(screens []Screen, i int, e Edge) []Span {
	s := screens[i]
	var out []Span
	for j, o := range screens {
		if j == i {
			continue
		}
		var touch bool
		var sp Span
		switch e {
		case Right:
			touch, sp = o.X == s.X+s.W, Span{max(s.Y, o.Y), min(s.Y+s.H, o.Y+o.H)}
		case Left:
			touch, sp = o.X+o.W == s.X, Span{max(s.Y, o.Y), min(s.Y+s.H, o.Y+o.H)}
		case Bottom:
			touch, sp = o.Y == s.Y+s.H, Span{max(s.X, o.X), min(s.X+s.W, o.X+o.W)}
		case Top:
			touch, sp = o.Y+o.H == s.Y, Span{max(s.X, o.X), min(s.X+s.W, o.X+o.W)}
		}
		if touch && sp.From < sp.To {
			out = append(out, sp)
		}
	}
	return out
}

// Refusal codes of PUT /api/sharemouse (PROTOCOL 51.2).
const (
	CodeOverlap = "overlap"
	CodeInner   = "inner"
	CodeUnknown = "unknown"
	CodeBad     = "bad"
	CodeApart   = "apart" // a display of a PC lies against no other screen (around.go)
)

// PlaceError is a refused arrangement: Code is one of the Code* constants, the message a sentence for people.
type PlaceError struct {
	Code string
	Msg  string
}

func (e *PlaceError) Error() string { return e.Msg }

// screenAt is the screen with index idx.
func screenAt(screens []Screen, idx int) (int, bool) {
	for i, s := range screens {
		if s.Index == idx {
			return i, true
		}
	}
	return 0, false
}

// span is the stretch a tile placed at p covers, absolute coordinates, clipped to the edge.
func span(s Screen, e Edge, at, run int) Span {
	n := EdgeLen(s, e)
	from := edgeStart(s, e) + at
	return Span{from, from + min(run, n-at)}
}

// Check validates places against screens, the known devices and their tiles, and returns them with at clamped.
// names gives a device's name for the messages. It refuses (PlaceError) an unknown id, a malformed place, a tile on
// a stretch another screen touches (inner) and two tiles sharing a stretch (overlap).
func Check(screens []Screen, places []Place, tiles map[string]Size, names map[string]string) ([]Place, error) {
	out := make([]Place, 0, len(places))
	seen := map[string]bool{}
	for _, p := range places {
		switch {
		case p.ID == "" || len(p.ID) > 200:
			return nil, &PlaceError{CodeBad, "A device in the arrangement has no id."}
		case seen[p.ID]:
			return nil, &PlaceError{CodeBad, "A device is in the arrangement twice."}
		}
		t, ok := tiles[p.ID]
		if !ok {
			return nil, &PlaceError{CodeUnknown, "One of the devices isn't one Orbithread can share the mouse with."}
		}
		i, ok := screenAt(screens, p.Screen)
		if !ok {
			return nil, &PlaceError{CodeBad, "That screen isn't connected to this PC."}
		}
		if !ValidEdge(p.Edge) {
			return nil, &PlaceError{CodeBad, "A device must sit on the left, right, top or bottom of a screen."}
		}
		seen[p.ID] = true
		s := screens[i]
		p.At = Clamp(p.At, EdgeLen(s, p.Edge), Run(t, p.Edge))
		sp := span(s, p.Edge, p.At, Run(t, p.Edge))
		for _, in := range Touching(screens, i, p.Edge) {
			if sp.overlaps(in) {
				return nil, &PlaceError{CodeInner, fmt.Sprintf("%s can't sit where two screens meet.", nameOf(names, p.ID))}
			}
		}
		out = append(out, p)
	}
	for a := range out {
		for b := a + 1; b < len(out); b++ {
			pa, pb := out[a], out[b]
			if pa.Screen != pb.Screen || pa.Edge != pb.Edge {
				continue
			}
			i, _ := screenAt(screens, pa.Screen)
			s := screens[i]
			if span(s, pa.Edge, pa.At, Run(tiles[pa.ID], pa.Edge)).overlaps(span(s, pb.Edge, pb.At, Run(tiles[pb.ID], pb.Edge))) {
				return nil, &PlaceError{CodeOverlap, fmt.Sprintf("%s and %s can't share the same stretch of a screen's edge.",
					nameOf(names, pa.ID), nameOf(names, pb.ID))}
			}
		}
	}
	return out, nil
}

func nameOf(names map[string]string, id string) string {
	if n := names[id]; n != "" {
		return n
	}
	return "That device"
}

// Primary is the primary screen (the first one when none says so); ok false without screens.
func Primary(screens []Screen) (Screen, bool) {
	for _, s := range screens {
		if s.Primary {
			return s, true
		}
	}
	if len(screens) > 0 {
		return screens[0], true
	}
	return Screen{}, false
}

// Resolve is the arrangement as it applies now: a place whose screen is gone moves to the primary screen, same
// edge (the stored place is not rewritten); at is clamped to the tile's size now. Places without a tile (a device
// no longer listed) are left out.
func Resolve(screens []Screen, places []Place, tiles map[string]Size) []Place {
	prim, ok := Primary(screens)
	if !ok {
		return nil
	}
	out := make([]Place, 0, len(places))
	for _, p := range places {
		t, known := tiles[p.ID]
		if !known || !ValidEdge(p.Edge) {
			continue
		}
		i, found := screenAt(screens, p.Screen)
		s := prim
		if found {
			s = screens[i]
		}
		p.Screen = s.Index
		p.At = Clamp(p.At, EdgeLen(s, p.Edge), Run(t, p.Edge))
		out = append(out, p)
	}
	return out
}

// Link is one placed device as the mouse sees it: the stretch [From, To) of side Edge of Screen leads to it.
type Link struct {
	ID     string
	Screen Screen
	Edge   Edge
	Span   Span // absolute coordinates along the edge's axis
	Tile   Size
	// World: the device is another PC on the plane (world.go): positions count from its Origin and cross at the
	// same point. nil: one tile on this side (a phone), the stretch mapped onto the tile's whole facing side.
	World *World
	// On: a phone at a display of this PC on the plane (around.go): the mouse goes there from that PC and back to it.
	// Screen is then that display, on this PC's desktop, and Screens this PC's own.
	On      string
	Screens []Screen
	// Side: another side of the phone than the one it was put down with, which lies on this screen or display too
	// (around.go). Only Span of it leads here; Full is that whole side of the phone, on this PC's desktop.
	Side bool
	Full Span
}

// Links turns the resolved arrangement into links. A place that would cover a stretch another screen touches, or
// one another place already covers (possible after a monitor was unplugged and its places moved), is left out.
func Links(screens []Screen, places []Place, tiles map[string]Size) []Link {
	var out []Link
	for _, p := range Resolve(screens, places, tiles) {
		i, _ := screenAt(screens, p.Screen)
		s, t := screens[i], tiles[p.ID]
		sp := span(s, p.Edge, p.At, Run(t, p.Edge))
		if sp.From >= sp.To || slices.ContainsFunc(Touching(screens, i, p.Edge), sp.overlaps) ||
			slices.ContainsFunc(out, func(l Link) bool { return l.Screen.Index == s.Index && l.Edge == p.Edge && l.Span.overlaps(sp) }) {
			continue
		}
		out = append(out, Link{ID: p.ID, Screen: s, Edge: p.Edge, Span: sp, Tile: t})
	}
	return out
}

// along is p's coordinate along the edge's axis.
func (l Link) along(p Point) int {
	if l.Edge.vertical() {
		return p.Y
	}
	return p.X
}

// AtEdge reports whether p is on the outermost pixel line of the link's side of its screen, inside the screen.
func (l Link) AtEdge(p Point) bool {
	s := l.Screen
	if p.X < s.X || p.X >= s.X+s.W || p.Y < s.Y || p.Y >= s.Y+s.H {
		return false
	}
	switch l.Edge {
	case Left:
		return p.X == s.X
	case Right:
		return p.X == s.X+s.W-1
	case Top:
		return p.Y == s.Y
	}
	return p.Y == s.Y+s.H-1
}

// Hit reports whether p is on the link's stretch of edge and at least Corner pixels from the screen's corners.
func (l Link) Hit(p Point) bool {
	if !l.AtEdge(p) {
		return false
	}
	a := l.along(p)
	start := edgeStart(l.Screen, l.Edge)
	end := start + EdgeLen(l.Screen, l.Edge)
	return a >= l.Span.From && a < l.Span.To && a >= start+Corner && a < end-Corner
}

// Near reports whether p is within d pixels of the link's stretch (the edge watcher looks more often then).
func (l Link) Near(p Point, d int) bool {
	s := l.Screen
	a := l.along(p)
	if a < l.Span.From-d || a >= l.Span.To+d {
		return false
	}
	switch l.Edge {
	case Left:
		return p.X-s.X <= d
	case Right:
		return s.X+s.W-1-p.X <= d
	case Top:
		return p.Y-s.Y <= d
	}
	return s.Y+s.H-1-p.Y <= d
}

// FPoint is a position in tile pixels (fractions kept, so slow movement adds up).
type FPoint struct{ X, Y float64 }

// Enter is where the mouse appears on the device when it crosses at p: the matching point of the device's side
// that faces this PC, in tile pixels. The stretch maps linearly onto that whole side.
func (l Link) Enter(p Point) FPoint {
	if l.World != nil {
		return l.World.enter(l.Edge, p)
	}
	f := l.full()
	t := (float64(l.along(p)-f.From) + 0.5) / float64(f.To-f.From)
	t = min(max(t, 0), 1)
	w, h := float64(l.Tile.W), float64(l.Tile.H)
	switch l.Edge {
	case Right: // the device is to the right: its left side faces this PC
		return FPoint{0, t * h}
	case Left:
		return FPoint{w - 1, t * h}
	case Bottom:
		return FPoint{t * w, 0}
	}
	return FPoint{t * w, h - 1}
}

// Out reports whether pos (tile pixels) went out through the side facing this PC, and by how many pixels.
func (l Link) Out(pos FPoint) (bool, int) {
	if l.World != nil { // on the plane: back on one of this PC's screens
		if _, ok := l.World.home(pos); ok {
			return true, 1
		}
		return false, 0
	}
	w, h := float64(l.Tile.W), float64(l.Tile.H)
	var over float64
	switch l.Edge {
	case Right:
		over = -pos.X
	case Left:
		over = pos.X - (w - 1)
	case Bottom:
		over = -pos.Y
	default:
		over = pos.Y - (h - 1)
	}
	if over <= 0 {
		return false, 0
	}
	return true, int(math.Ceil(over))
}

// full is the stretch the device's whole facing side lies on.
func (l Link) full() Span {
	if l.Side {
		return l.Full
	}
	return l.Span
}

// leads reports whether pos (tile pixels), out through the link's side, is where that side leads to its screen.
func (l Link) leads(pos FPoint) bool {
	if !l.Side {
		return true
	}
	v, run := pos.X, float64(Run(l.Tile, l.Edge))
	if l.Edge.vertical() {
		v = pos.Y
	}
	a := float64(l.Full.From) + min(max(v/run, 0), 1)*float64(l.Full.To-l.Full.From)
	return a >= float64(l.Span.From) && a < float64(l.Span.To)
}

// In is how far pos (tile pixels) is from the side facing this PC, inwards (0 on it or outside).
func (l Link) In(pos FPoint) float64 {
	if l.World != nil {
		return l.World.away(pos)
	}
	w, h := float64(l.Tile.W), float64(l.Tile.H)
	var in float64
	switch l.Edge {
	case Right:
		in = pos.X
	case Left:
		in = (w - 1) - pos.X
	case Bottom:
		in = pos.Y
	default:
		in = (h - 1) - pos.Y
	}
	return max(in, 0)
}

// Keep holds pos inside the tile on every side but the one facing this PC (so the mouse can come back there).
func (l Link) Keep(pos FPoint) FPoint {
	if l.World != nil {
		if _, ok := l.World.home(pos); ok {
			return pos
		}
		return l.World.hold(pos)
	}
	w, h := float64(l.Tile.W), float64(l.Tile.H)
	clampTo := func(v, lo, hi float64) float64 { return min(max(v, lo), hi) }
	switch l.Edge {
	case Right:
		pos.X, pos.Y = min(pos.X, w-1), clampTo(pos.Y, 0, h-1)
	case Left:
		pos.X, pos.Y = max(pos.X, 0), clampTo(pos.Y, 0, h-1)
	case Bottom:
		pos.X, pos.Y = clampTo(pos.X, 0, w-1), min(pos.Y, h-1)
	default:
		pos.X, pos.Y = clampTo(pos.X, 0, w-1), max(pos.Y, 0)
	}
	return pos
}

// Back is where the pointer comes back on this PC when it left the device at pos through the facing side, over
// pixels past it: the matching point of the stretch, just inside the edge (the overshoot carried on, up to 64 px).
func (l Link) Back(pos FPoint, over int) Point {
	if l.World != nil {
		return l.World.back(pos)
	}
	run := float64(Run(l.Tile, l.Edge))
	var t float64
	if l.Edge.vertical() {
		t = pos.Y / run
	} else {
		t = pos.X / run
	}
	t = min(max(t, 0), 1)
	f := l.full()
	a := f.From + int(t*float64(f.To-f.From))
	a = min(max(a, l.Span.From), l.Span.To-1)
	in := 1 + min(max(over, 0), 64)
	s := l.Screen
	switch l.Edge {
	case Right:
		return Point{max(s.X, s.X+s.W-1-in), a}
	case Left:
		return Point{min(s.X+s.W-1, s.X+in), a}
	case Bottom:
		return Point{a, max(s.Y, s.Y+s.H-1-in)}
	}
	return Point{a, min(s.Y+s.H-1, s.Y+in)}
}

// Home is Back when the mouse comes home whatever the device sits at: a point of this PC's screens.
func (l Link) Home(pos FPoint) Point {
	p := l.Back(pos, 0)
	if l.On == "" {
		return p
	}
	return nearestOn(l.Screens, float64(p.X), float64(p.Y))
}

// Hold keeps pos on the device on every side (dragging, or just arrived).
func (l Link) Hold(pos FPoint) FPoint {
	if l.World != nil {
		return l.World.hold(pos)
	}
	return FPoint{min(max(pos.X, 0), float64(l.Tile.W-1)), min(max(pos.Y, 0), float64(l.Tile.H-1))}
}

// Norm is pos as 0..1 of the tile (what a phone takes).
func (l Link) Norm(pos FPoint) (float64, float64) {
	return min(max(pos.X/float64(l.Tile.W), 0), 1), min(max(pos.Y/float64(l.Tile.H), 0), 1)
}

// Park is where the local pointer waits while the mouse is away: on the primary screen, near its bottom-right
// corner but far enough in (a quarter of the screen, at most 256 px) that a fast movement of the real mouse never
// meets the screen's edge (so there is no dead zone: every movement is read in full).
func Park(screens []Screen) (Point, error) {
	s, ok := Primary(screens)
	if !ok {
		return Point{}, errors.New("no screen")
	}
	in := min(256, s.W/4, s.H/4)
	return Point{s.X + s.W - 1 - in, s.Y + s.H - 1 - in}, nil
}
