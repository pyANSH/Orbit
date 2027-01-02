// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
)

// What the checks decide without asking Windows, so that it is tested on any PC: what a style has to show at rest, where a window is in its
// way, and how fast is fast enough where no graphics card draws the desktop.

type rect struct{ l, t, r, b int32 }

func (r rect) covers(o rect) bool { return r.l <= o.l && r.t <= o.t && r.r >= o.r && r.b >= o.b }

func (r rect) meets(o rect) bool { return r.l < o.r && o.l < r.r && r.t < o.b && o.t < r.b }

// ---- what shows at rest ----------------------------------------------------------------------------------

// wrongForm says what of a style at rest isn't as the setting has it, "" when all is. covered: a window is where the style stands, which
// matters to core.RestClear alone.
func wrongForm(f core.Frame, r core.Rest, covered bool) string {
	count := func(ok func(core.Surface) bool) (n int) {
		for _, s := range f.Surfaces {
			if ok(s) {
				n++
			}
		}
		return n
	}
	small := count(func(s core.Surface) bool { return s.Small })
	notch := count(func(s core.Surface) bool { return s.Root != nil && s.Root.Call })
	all := len(f.Surfaces)
	if r == core.RestClear && covered {
		r = core.RestNotch
	}
	ok := true
	switch r {
	case core.RestNotch:
		ok = all == 1 && notch == 1
	case core.RestSmall:
		ok = all > 0 && small == all
	case core.RestNone:
		ok = all == 0
	case core.RestAlways:
		ok = all > 0 && small == 0 && notch == 0
	case core.RestClear: // the place of the handle is there as well, and nothing is drawn in it
		ok = all > 1 && small == 0 && notch == 1
	}
	if ok {
		return ""
	}
	return fmt.Sprintf("%d surfaces, %d of them small, %d notches", all, small, notch)
}

// stripOf is where a style stands (Frame.Place) in px, on a screen of which area is the shell's.
func stripOf(place core.Rect, scale float64, area rect) rect {
	px := func(v float64) int32 { return int32(math.Round(v * scale)) }
	return rect{area.l + px(place.X), area.t + px(place.Y), area.l + px(place.X+place.W), area.t + px(place.Y+place.H)}
}

// overStrip is a window that is in a style's way as an app's is: half as wide and as high as the screen or more, and over three quarters of the
// strip's depth. The handle, at the very edge, stays in sight beside it.
func overStrip(strip, area rect) rect {
	w, h := area.r-area.l, area.b-area.t
	r := rect{area.l + w/4, area.t + h/4, area.r - w/4, area.b - h/4}
	switch deep := (strip.b - strip.t) / 4; {
	case strip.b-strip.t > strip.r-strip.l: // along the left edge
		r.l = strip.l + (strip.r-strip.l)/4
	case strip.t > area.t+h/2:
		r.b = strip.b - deep
	default:
		r.t = strip.t + deep
	}
	return r
}

// flyApp is the app whose windows the pictures show over its icon: the first one in the dock that has any.
func flyApp(st core.State) string {
	for _, a := range st.Apps {
		if (a.Pinned || a.Running) && slices.ContainsFunc(st.Windows, func(w core.Window) bool { return w.App == a.ID }) {
			return a.ID
		}
	}
	return ""
}

// ---- what opens ------------------------------------------------------------------------------------------

// openWith are the panels a style's mockup has open.
var openWith = map[core.Style][]string{core.Float: {core.PanelLauncher, core.PanelStatus}, core.Bar: {core.PanelIsland, core.PanelActions, core.PanelDock},
	core.Rail: {core.PanelSide}, core.Hub: {core.PanelHub}}

// opens are the panels whose opening is measured. PanelDock brings B's tabs in: where they stand anyway it would show nothing, and the other
// programs' panel is measured instead.
func opens(s core.Style, r core.Rest) []string {
	list := slices.Clone(openWith[s])
	if s == core.Bar && r.Form(false, false) == core.FormFull {
		list[slices.Index(list, core.PanelDock)] = core.PanelTray
	}
	return list
}

// standsAt is where a panel is once it is open; without such a surface the style's largest part.
func standsAt(f core.Frame, panel string) (r core.Rect, ok bool) {
	for _, s := range f.Surfaces {
		if s.ID == panel {
			return s.R, true
		}
		if s.R.W*s.R.H > r.W*r.H {
			r = s.R
		}
	}
	return r, !r.Empty()
}

// largest is where the largest of the panels stands whose opening is measured.
func largest(s core.Style, r core.Rest, sc core.Screen, st core.State) (out core.Rect) {
	for _, p := range opens(s, r) {
		at, ok := standsAt(scene.Build(core.Settings{Style: s, Rest: r}, sc, st, core.UI{Open: []string{p}}), p)
		if ok && at.W*at.H > out.W*out.H {
			out = at
		}
	}
	return out
}

// ---- a desktop without a graphics card -------------------------------------------------------------------

// Nothing holds the shell's budgets there, a plain window neither: what the shell may take more than one.
const (
	relMissed = 5.0 // points, and what chance alone makes of two counts of so many frames (byChance)
	relFrame  = 1   // frames of the display, for the time from one to the next
	relFirst  = 3   // the same, until the first that shows something: half of a panel's openings
	relWorst  = 4   // and each of them, against the plain window's worst
)

// plain is how a plain window does on this desktop, without the shell.
type plain struct {
	missed float64       // % of the display's frames
	p95    time.Duration // from one frame to the next
	frames int           // of the display in that time, drawn or not
	first  time.Duration // from the call to the first frame that shows it, the median
	worst  time.Duration // the same, the slowest
	frame  time.Duration // how long the display shows one
}

// worse has the worse of each of two measurements, before the shell and after it: this desktop has other work too, and not evenly.
func (c plain) worse(o plain) plain {
	return plain{missed: max(c.missed, o.missed), p95: max(c.p95, o.p95), frames: min(c.frames, o.frames), first: max(c.first, o.first),
		worst: max(c.worst, o.worst), frame: max(c.frame, o.frame)}
}

// byChance is how many points two shares can be apart though the same happens in both, in 19 of 20 times: each frame is left out or not.
func byChance(share float64, a, b int) float64 {
	p := share / 100
	return 100 * 1.645 * math.Sqrt(p*(1-p)*(1/float64(max(a, 1))+1/float64(max(b, 1))))
}

func (c plain) mostMissed(frames int) float64 {
	return c.missed + relMissed + byChance(c.missed, c.frames, frames)
}
func (c plain) mostP95() time.Duration   { return c.p95 + relFrame*c.frame }
func (c plain) mostFirst() time.Duration { return c.first + relFirst*c.frame }
func (c plain) mostWorst() time.Duration { return c.worst + relWorst*c.frame }
func millis(d time.Duration) float64     { return round(float64(d) / float64(time.Millisecond)) }
func round(v float64) float64            { return math.Round(v*100) / 100 }

// judged is what is over budget in a report. software is render.SoftwareDesktop's word (core.Report.Device doesn't tell: it is what draws the
// shell's letters, "software" on every PC). On a desktop that a graphics card draws that is core.Over's word and c is nil. On one without, how
// fast frames come is compared with the plain window; the processor time, the memory and the time until a panel rests are judged as anywhere.
func judged(software bool, r core.Report, c *plain, panels []panelFirsts) (over []string, err error) {
	if !software {
		return core.Over(r), nil
	}
	if c == nil || c.frame <= 0 || c.p95 <= 0 || c.first <= 0 || c.worst <= 0 || c.frames <= 0 {
		return nil, errors.New("the desktop is drawn in software, and there is no plain window to compare with")
	}
	alone := r
	alone.Frames, alone.OpenFirst, alone.OpenP95 = 0, 0, 0 // core.Over skips what nobody measured
	over = core.Over(alone)
	add := func(format string, a ...any) { over = append(over, fmt.Sprintf(format, a...)) }
	if most := c.mostMissed(r.Frames); r.Frames > 0 && r.Missed > most {
		add("%.1f %% of the frames are missing, at most %.1f %%: a plain window misses %.1f %%", r.Missed, most, c.missed)
	}
	if r.Frames > 0 && r.FrameP95 > c.mostP95() {
		add("frame interval %.1f ms at p95, at most %.1f ms: a plain window's is %.1f ms", millis(r.FrameP95), millis(c.mostP95()), millis(c.p95))
	}
	for _, p := range panels {
		half, worst := core.Percentile(slices.Clone(p.took), 50), core.Percentile(slices.Clone(p.took), 100)
		if half > c.mostFirst() {
			add("%s shows after %.0f ms as a rule, at most %.0f ms: a plain window does after %.0f ms", p.panel, millis(half), millis(c.mostFirst()), millis(c.first))
		}
		if worst > c.mostWorst() {
			add("%s shows after %.0f ms once, at most %.0f ms: a plain window takes up to %.0f ms", p.panel, millis(worst), millis(c.mostWorst()), millis(c.worst))
		}
	}
	return over, nil
}

// panelFirsts is how long each opening of a panel took until it showed.
type panelFirsts struct {
	panel string
	took  []time.Duration
}

// How the plain window comes and goes: about as far and as long as a panel does.
const (
	plainMoves = 300 * time.Millisecond
	plainFar   = 40 // logical px
	plainFaint = 64 // of 255: it can be seen from its very first frame on
)

// plainAt is how far from its place the plain window is and how much of it shows, so long after it began to come or to go.
func plainAt(since time.Duration, comes bool) (off float64, alpha uint8) {
	left := 1 - math.Max(0, math.Min(1, float64(since)/float64(plainMoves)))
	left = left * left * left // fast first, as the panels' springs are
	if comes {
		return plainFar * left, uint8(math.Round(plainFaint + (255-plainFaint)*(1-left)))
	}
	return plainFar * (1 - left), uint8(math.Round(255 * left))
}
