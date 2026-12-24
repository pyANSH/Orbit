// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"math"
	"time"
)

// Gliding over a pause of the network (PROTOCOL 51.5). A Mac's Wi-Fi radio leaves the channel for 75 to 95 ms about
// twice a second, and the positions of that time come in one burst: the pointer stood still and then jumped. The
// positions say when they were sent, so the receiving side can tell the ones that waited on the way, and takes the
// pointer there over a few small steps. Positions that come on time are never held back.
//
// Only arithmetic here: the times (shareClock) are given, and shareIn's loop does the injecting.

const (
	shareLateFrom    = 20 * time.Millisecond // this much later than usual: it waited somewhere on the way
	shareLateWindow  = 10 * time.Second      // "usual" is the quickest of the last one or two of these
	shareGlideTime   = 32 * time.Millisecond // a glide is at the newest position this long after it began
	shareGlideStep   = 4 * time.Millisecond
	shareGlideNearby = 8 // pixels: not worth a glide
)

// shareLate tells how much later than usual a position came. The two PCs' clocks have nothing to do with each other:
// arrival less stamp is the way's time plus an unknown offset, and the smallest of the last while stands for a quick
// way plus that offset. It is forgotten after two windows, so clocks that drift apart don't add up.
type shareLate struct {
	since     time.Duration // when the window now began
	now, last time.Duration // the smallest difference in it, and in the one before
	any       bool
}

// of is how late the position stamped stamp, which came at at, is.
func (l *shareLate) of(at, stamp time.Duration) time.Duration {
	d := at - stamp
	switch age := at - l.since; {
	case !l.any || age >= 2*shareLateWindow:
		l.any, l.since, l.now, l.last = true, at, d, d
	case age >= shareLateWindow:
		l.since, l.now, l.last = at, d, l.now
	}
	l.now = min(l.now, d)
	return d - min(l.now, l.last)
}

// shareGlide is the pointer's way to the newest position. All of it belongs to shareIn's loop.
type shareGlide struct {
	late   shareLate
	placed bool    // x, y and b are the last ones injected in this visit
	x, y   float64 // desktop pixels, as in "pos"
	b      int
	on     bool // on its way to tx, ty
	tx, ty int
	last   time.Duration // the last step
	end    time.Duration // when it must be there
}

// lateness is how late m is; 0 for anything but a position with a stamp (an Orbithread from before it sends none).
func (g *shareGlide) lateness(m shareLine, now time.Duration) time.Duration {
	if m.T != "pos" || m.MS <= 0 {
		return 0
	}
	return g.late.of(now, time.Duration(m.MS)*time.Millisecond)
}

// take takes a position that came late: true, the pointer glides there; false, it goes there now, after a glide that
// is still on has been finished. Other buttons never glide: a click lands where it was made.
func (g *shareGlide) take(m shareLine, late, now time.Duration) bool {
	switch {
	case !g.placed || m.B != g.b:
		return false
	case g.on: // whether this one was late or not: it only changes where the glide ends
	case late < shareLateFrom || math.Hypot(float64(m.X)-g.x, float64(m.Y)-g.y) <= shareGlideNearby:
		return false
	default:
		g.on, g.last, g.end = true, now, now+shareGlideTime
	}
	g.tx, g.ty = m.X, m.Y
	return true
}

// put notes a position that is injected as it is.
func (g *shareGlide) put(m shareLine) {
	g.placed, g.x, g.y, g.b = true, float64(m.X), float64(m.Y), m.B
}

// step is the position to inject now. Each step covers its share of the time left of the way left, so a target that
// moves on meanwhile is still met at the end; a step that comes late covers more.
func (g *shareGlide) step(now time.Duration) shareLine {
	if now+shareGlideStep/2 >= g.end { // the next step would be too late
		return g.finish()
	}
	f := float64(now-g.last) / float64(g.end-g.last)
	g.x += (float64(g.tx) - g.x) * f
	g.y += (float64(g.ty) - g.y) * f
	g.last = now
	return shareLine{T: "pos", X: int(math.Round(g.x)), Y: int(math.Round(g.y)), B: g.b}
}

// finish ends the glide: the position it was going to, to inject.
func (g *shareGlide) finish() shareLine {
	m := shareLine{T: "pos", X: g.tx, Y: g.ty, B: g.b}
	g.put(m)
	g.on = false
	return m
}

// drop forgets the glide and where the pointer was: the mouse left, or just came.
func (g *shareGlide) drop() { g.on, g.placed = false, false }
