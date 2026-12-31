// SPDX-License-Identifier: GPL-3.0-or-later

// Package scene lays out the four styles of the glass shell: it turns the state of the PC into the tree of glass,
// text and icons that render draws. It is pure and knows nothing of Windows, so every layout is tested anywhere.
package scene

import (
	"math"
	"strconv"
	"strings"
	"time"

	"orbit/internal/glass/core"
)

// AccessSwitch is the ID of a State.Switches entry that isn't a switch of its own: with Missing set it says that
// Windows doesn't let Orbithread read notifications (Line may say why). The lists of notifications then start with
// a row that asks for Action switch with this ID, which opens the Windows page.
const AccessSwitch = "notifications"

// NoNoticesSwitch is another such entry: there is no way to read Windows' notifications here, and Line says why. An
// empty list of notifications says it too; nothing can be clicked.
const NoNoticesSwitch = "no-notifications"

// ToastFor is how long a new notice stays up in style D.
const ToastFor = 6 * time.Second

// Build lays out one frame.
func Build(set core.Settings, sc core.Screen, st core.State, ui core.UI) core.Frame {
	b := &builder{set: set, sc: sc, st: st, ui: ui, used: make(map[string]int, 128)}
	switch set.Style {
	case core.Float:
		b.float()
	case core.Bar:
		b.bar()
	case core.Rail:
		b.rail()
	case core.Hub:
		b.hub()
	}
	if set.Style != core.Off {
		b.say()
	}
	return b.f
}

type builder struct {
	set  core.Settings
	sc   core.Screen
	st   core.State
	ui   core.UI
	f    core.Frame
	used map[string]int
	apps map[string]*core.App // by ID, and by name for notices that only know that
	pick int                  // the last place given in the keyboard order

	dockApps []core.App
}

// Orders of the surfaces.
const (
	overVeil = iota + 1
	overDesk
	overPanels
	overAll
	overSay
)

// The notch is what styles A to C show at rest: a bright handle as style D's bead, at the middle of their edge. It takes
// the pointer down to the edge, and that part stays while the style is in, so that a pointer resting there keeps it.
const (
	notchLong, notchThick, notchGap = 120, 5, 3
	notchDeep                       = notchThick + notchGap
	tabNotch                        = 6 // style B's hangs from the edge itself, without a gap
)

// form says how much of the style shows now, and shows its notch at an edge if it has one. span is the part of the edge
// that brings the style in too. A style that stands there in some form needs neither.
func (b *builder) form(edge string, span core.Rect) core.Form {
	form := b.set.Rest.Form(b.ui.In(), b.st.Covered)
	if b.stands() && !b.ui.Hidden {
		return form
	}
	r := core.Rect{X: (b.sc.W - notchLong) / 2, W: notchLong, H: notchDeep}
	o := core.Rect{W: notchLong, H: notchThick}
	switch edge {
	case "top":
		o.H = tabNotch
	case "bottom":
		r.Y = b.sc.H - notchDeep
	case "left":
		r = core.Rect{Y: (b.sc.H - notchLong) / 2, W: notchDeep, H: notchLong}
		o = core.Rect{X: notchGap, W: notchThick, H: notchLong}
	}
	none := b.set.Rest == core.RestNone
	if none { // nothing shows where the edge is touched: only there, and not all along it
		span = r
	}
	b.f.HotEdges = append(b.f.HotEdges, core.Edge{Edge: edge, Span: span})
	if b.ui.Hidden || none || b.ui.IsOpen(core.PanelHub) { // the overview stands alone
		return form
	}
	root := box("notch", 0, 0, 0, 0, core.None, 0)
	root.Call = true
	if form == core.FormNotch {
		n := with(box("notch/o", o.X, o.Y, o.W, o.H, core.Bead, 3, b.cue(o)...), b.flash("notch/flash", o))
		if b.set.Style == core.Bar { // black like the tab that comes out of it; its corners cut the colours on it
			n.Mat, n.Radius, n.Hang, n.Clip = core.Island, tabNotch, true, true
			for _, k := range n.Kids {
				k.Radius = 0
			}
		}
		root.Kids = []*core.Node{n}
	}
	b.show(core.Surface{ID: "notch", R: r, Order: overVeil, Root: root})
	return form
}

// stands: some form of the style is over the windows all the time.
func (b *builder) stands() bool {
	return b.set.Rest == core.RestSmall || b.set.Rest == core.RestAlways
}

// cue colours the notch of style B, which has the island's cards: green while something is live (someone is being listened
// to or recorded), blue while a card waits for an answer.
func (b *builder) cue(o core.Rect) []*core.Node {
	color := uint32(0)
	for i := range b.st.Cards {
		if c := &b.st.Cards[i]; c.Live {
			color = green
			break
		} else if len(c.Buttons) > 0 {
			color = blue
		}
	}
	if b.set.Style != core.Bar || color == 0 {
		return nil
	}
	return []*core.Node{{ID: "notch/cue", Kind: core.Fill, R: core.Rect{W: o.W, H: o.H}, Radius: 3, Color: color}}
}

// flash is the warm end of the notch or the bead while an app asks for attention.
func (b *builder) flash(id string, o core.Rect) *core.Node {
	if !b.flashing() {
		return nil
	}
	const long = 30
	r := core.Rect{X: o.W - long, W: long, H: o.H}
	if o.H > o.W {
		r = core.Rect{W: o.W, H: long}
	}
	return &core.Node{ID: id, Kind: core.Fill, R: r, Radius: 3, Color: warm}
}

// say shows the one short line of UI.Say near the style's edge, over everything.
func (b *builder) say() {
	what := clean(b.ui.Say, 160)
	if what == "" || b.ui.Hidden {
		return
	}
	w := math.Min(math.Ceil(textW(what, 13, false))+36, math.Min(620, b.sc.W-2*railRoom))
	r := core.Rect{X: math.Round((b.sc.W - w) / 2), Y: b.sc.H - 88 - 10 - touch, W: w, H: touch}
	switch b.set.Style {
	case core.Bar:
		r.Y = tabPanel
	case core.Rail:
		r.X, r.Y = besideRail, math.Round((b.sc.H-touch)/2)
	}
	t := aligned(text("say/t", what, 18, 0, w-36, 13, 0, 0), core.Center)
	t.R.H = touch
	b.show(core.Surface{ID: "say", R: r, From: r, Order: overSay, Root: box("say", 0, 0, 0, 0, core.DarkGlass, touch/2, t)})
}

func (b *builder) show(s core.Surface) {
	s.Root.R = core.Rect{W: s.R.W, H: s.R.H}
	b.f.Surfaces = append(b.f.Surfaces, s)
}

// panels shows what the panels made, the one opened last first: on a screen too small for all, a panel that would
// cover a newer one waits until that is closed.
func (b *builder) panels(all map[string]func() core.Surface) {
	var placed []core.Rect
	for i := len(b.ui.Open) - 1; i >= 0; i-- {
		draw := all[b.ui.Open[i]]
		if draw == nil {
			continue
		}
		delete(all, b.ui.Open[i])
		s := draw()
		if s.Root == nil || s.R.Empty() {
			continue
		}
		free := true
		for _, r := range placed {
			free = free && !crosses(r, s.R)
		}
		if free {
			placed = append(placed, s.R)
			b.show(s)
		}
	}
}

func crosses(a, b core.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// next asks for a new frame at t, if nothing asks for an earlier one.
func (b *builder) next(t time.Time) {
	if t.After(b.st.Now) && (b.f.Next.IsZero() || t.Before(b.f.Next)) {
		b.f.Next = t
	}
}

// key makes a node ID of a thing's own ID; a second thing with a taken ID gets a number.
func (b *builder) key(kind, id string) string {
	k := kind + id
	n := b.used[k] + 1
	b.used[k] = n
	if n > 1 {
		k += "#" + strconv.Itoa(n)
	}
	return k
}

// over says whether the pointer is on the node id or on something in it.
func (b *builder) over(id string) bool {
	h := b.ui.Hover
	return h == id || len(h) > len(id) && h[len(id)] == '/' && strings.HasPrefix(h, id)
}

// app finds an app by its ID or name; nil when it isn't in the dock.
func (b *builder) app(id string) *core.App {
	if b.apps == nil {
		b.apps = make(map[string]*core.App, 2*len(b.st.Apps))
		for i := range b.st.Apps {
			b.apps[b.st.Apps[i].Name] = &b.st.Apps[i]
		}
		for i := range b.st.Apps {
			b.apps[b.st.Apps[i].ID] = &b.st.Apps[i]
		}
	}
	return b.apps[id]
}

// docked are the apps a dock shows; the launcher shows them all.
func (b *builder) docked() []core.App {
	if b.dockApps == nil {
		b.dockApps = core.DockApps(b.st)
	}
	return b.dockApps
}

func (b *builder) switchOf(id string) *core.Switch {
	for i := range b.st.Switches {
		if b.st.Switches[i].ID == id {
			return &b.st.Switches[i]
		}
	}
	return nil
}

func (b *builder) windowsOf(app string) []core.Window {
	var out []core.Window
	for _, w := range b.st.Windows {
		if w.App == app {
			out = append(out, w)
		}
	}
	return out
}

func (b *builder) clock() string {
	return strconv.Itoa(b.st.Now.Hour()) + b.st.Now.Format(":04")
}

func (b *builder) shortDate() string { return b.st.Now.Format("Mon 2 Jan") }
func (b *builder) longDate() string  { return b.st.Now.Format("Monday 2 January") }

func (b *builder) ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	switch d := b.st.Now.Sub(t); {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	default:
		return strconv.Itoa(int(d.Hours()/24)) + "d"
	}
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// part is a level from 0 to 1, whatever the PC says.
func part(v float64) float64 {
	if !(v > 0) { // NaN too
		return 0
	}
	return math.Min(v, 1)
}

// inset moves a rect into another's coordinates.
func inset(outer, r core.Rect) core.Rect {
	return core.Rect{X: outer.X + r.X, Y: outer.Y + r.Y, W: r.W, H: r.H}
}
