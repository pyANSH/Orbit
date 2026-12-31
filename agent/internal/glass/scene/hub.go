// SPDX-License-Identifier: GPL-3.0-or-later

package scene

import (
	"math"
	"strings"
	"time"

	"orbit/internal/glass/core"
)

func upperAll(s string) string { return strings.ToUpper(s) }

// hub is style D: nothing but a bead, until the hub opens with everything in it.
func (b *builder) hub() {
	w, h := b.sc.W, b.sc.H
	b.f.HotEdges = []core.Edge{{Edge: "bottom", Panel: core.PanelHub, Span: core.Rect{Y: h - 1, W: w, H: 1}}}
	if b.ui.Hidden {
		return
	}
	bead := core.Rect{X: w/2 - 60, Y: h - 13, W: 120, H: 6}
	if b.overview(bead) {
		return
	}
	bottom := h - 88 // the dock with the numbers may come at any time
	b.panels(map[string]func() core.Surface{
		core.PanelNews:    b.right("news", bottom, bottom-12, 24, bead, b.news),
		core.PanelActions: b.right("actions", bottom, bottom-12, 24, bead, b.actions),
		core.PanelTray:    b.trayRight(bottom, 24, bead),
	})
	docked := b.barDock()
	if n, tw := b.toast(); n != nil {
		r := core.Rect{X: (w - tw) / 2, Y: h - 24 - 46, W: tw, H: 46}
		if docked {
			r.Y = bottom - 46
		}
		free := true
		for _, s := range b.f.Surfaces { // a panel that is in its way was opened on purpose
			free = free && !crosses(s.R, r)
		}
		if free {
			b.show(core.Surface{ID: "toast", R: r, From: bead, Order: overPanels, Root: n})
		}
	}
	// Only what is drawn takes the pointer, and only to notice it: the window below keeps its last rows.
	if b.set.Rest.Form(false, false) == core.FormNone {
		return
	}
	root := box("bead", 0, 0, 0, 0, core.None, 0, with(box("bead/o", 0, 0, bead.W, bead.H, core.Bead, 3), b.flash("bead/flash", bead)))
	root.Call = true
	b.show(core.Surface{ID: "bead", R: bead, Order: overDesk, Root: root})
}

// overview is the hub over the veil: all that style D has, and what Win+Tab opens in the others, which show nothing else
// meanwhile. from is the handle it grows out of; false: it isn't open.
func (b *builder) overview(from core.Rect) bool {
	if b.ui.Hidden || !b.ui.IsOpen(core.PanelHub) {
		return false
	}
	w, h := b.sc.W, b.sc.H
	veil := core.Rect{W: w, H: h}
	b.show(core.Surface{ID: "veil", R: veil, From: veil, Order: overVeil, Root: box("veil", 0, 0, 0, 0, core.Veil, 0)})
	hw, hh := math.Min(880, w-40), math.Min(590, h-40)
	r := core.Rect{X: (w - hw) / 2, Y: (h - hh) / 2, W: hw, H: hh}
	b.show(core.Surface{ID: "hub", R: r, From: from, Focus: true, Order: overPanels, Root: b.hubBody(hw, hh)})
	if b.ui.Numbers && b.set.Style != core.Bar && r.Y+r.H <= h-88 { // else its pinned apps alone have the numbers
		b.barDock()
	}
	return true
}

// toast is Orbithread's newest notice while it is fresh. The pointer on it keeps it up.
func (b *builder) toast() (*core.Node, float64) {
	if b.st.Quiet {
		return nil, 0
	}
	for i := range b.st.Notices {
		n := &b.st.Notices[i]
		if n.Source != "orbit" {
			continue
		}
		age := b.st.Now.Sub(n.At)
		if held := b.over("toast"); age < -2*time.Second || age >= ToastFor && !(held && age < time.Minute) {
			return nil, 0
		} else if age >= ToastFor {
			b.next(b.st.Now.Add(time.Second))
		} else {
			b.next(n.At.Add(ToastFor))
		}
		title, say := clean(n.Title, 120), clean(n.Text, 200)
		if title == "" {
			title = clean(n.App, 80)
		}
		limit := math.Min(560, b.sc.W-48) - 49 - 18
		hw := math.Min(math.Ceil(textW(title, 13, true)), limit)
		sw := math.Ceil(textW(say, 13, false))
		if hw+10+sw > limit {
			hw = math.Min(hw, math.Max(limit*0.45, limit-10-sw))
			sw = limit - hw - 10
		}
		t := text("toast/t", title, 49, 0, hw, 13, 600, 0)
		t.R.H = 46
		root := box("toast", 0, 0, 0, 0, core.DarkGlass, 23, b.noticeTile("toast/i", n, 7, 7, 32), t)
		root.Click = act("notice", n.ID)
		w := 49 + hw + 18
		if say != "" && sw > 20 {
			x := text("toast/x", say, 49+hw+10, 0, sw, 13, 0, soft)
			x.R.H = 46
			root.Kids = append(root.Kids, x)
			w += 10 + sw
		}
		return root, w
	}
	return nil, 0
}

// Where the hub's columns start.
const hubPad, hubTop = 22, hubPad + 50 + 16

func (b *builder) hubBody(w, h float64) *core.Node {
	const pad = hubPad
	in := w - 2*pad
	when, cw := b.timeDate("hub/when", 0, 50, 22)
	when.R.X, when.R.Y = w-pad-cw, pad+7
	when.Click = act("calendar", "")
	more := b.chevron("hub/more", "chevron_down", w-pad-cw-10-touch, pad+7)
	find := b.search(in-cw-10-touch-10, 50, 15)
	find.R.X, find.R.Y = pad, pad

	const top = hubTop
	high := h - top - pad
	rw := math.Min(312, in*0.45)
	lw := in - 20 - rw
	left := b.hubLeft(lw, high)
	left.R.X, left.R.Y = pad, top

	right := box("hub/side", pad+lw+20, top, rw, high, core.None, 0)
	room := high
	if b.ui.Calendar {
		right.Kids = append(right.Kids, b.month(rw))
		room -= monthHigh + 10
	}
	side := b.hubRight(rw, high-room, room)
	side.R.Y = high - room
	right.Kids = append(right.Kids, side)
	return box("hub", 0, 0, w, h, core.DarkGlass, 40, find, more, when, left, right)
}

// hubRight is the column at the right, from top on: the switches and the notifications, or in their place a page or the other
// programs' icons.
func (b *builder) hubRight(w, top, high float64) *core.Node {
	if b.ui.IsOpen(core.PanelTray) {
		n, _ := b.others(high, true, true, func(float64) float64 { return (b.sc.H-math.Min(590, b.sc.H-40))/2 + hubTop + top })
		return n
	}
	if b.paged() {
		return b.page(w, high)
	}
	c := &column{gap: 10}
	c.add(b.smallTiles(w))
	c.add(b.levels(w))
	c.add(b.media("media", w, 52, 10, tileFill))
	c.add(b.noticeHeading(w))
	if room := high - c.y - c.gap; room >= 96 {
		c.add(b.notices(w, room, 11))
	} else {
		c.add(b.notices(w, math.Inf(1), 11))
	}
	return list("hub/right", c, w, peek(c, high), 0)
}

// hubLeft is the open windows, the apps and the big switches, or while typing what was found.
func (b *builder) hubLeft(w, h float64) *core.Node {
	if b.ui.Query != "" {
		c := &column{gap: 4}
		b.results(w, c)
		return list("found", c, w, h, 0)
	}
	n := box("hub/left", 0, 0, w, h, core.None, 0)
	pills := b.pills(w)
	below := 0.0
	if pills != nil {
		pills.R.Y = h - pills.R.H
		below = pills.R.H + 14
	}
	b.pick = 1 // as in the launcher; Alt+Tab selects the first window itself
	wins := heading("h-open", "Open now", w)
	open := b.previews(b.st.Windows, w, 112, 10, true)

	const heads = 29.75 + 39.75 // both headings
	pins := b.pins(w, h-heads-below-open.y)
	pinsRoom := 0.0
	if pins != nil {
		pinsRoom = 10 + 19.75 + 10 + pins.R.H
		if pins.Scroll { // less the room around its icons
			pinsRoom -= 8
		}
	}
	n.Kids = append(n.Kids, wins)
	y := 29.75
	if len(b.st.Windows) == 0 {
		t := text("no-windows", "No open windows", 4, y, w-8, 13, 0, soft)
		t.R.H = 44
		n.Kids = append(n.Kids, t)
		y += 44
	} else {
		body := list("windows", open, w, math.Max(100, h-y-pinsRoom-below), 6)
		body.R.Y += y
		n.Kids = append(n.Kids, body)
		y += math.Min(open.y, math.Max(100, h-y-pinsRoom-below))
	}
	if pins != nil {
		hd := heading("h-pinned", "Pinned", w)
		hd.R.Y = y + 10
		pins.R.Y += y + 10 + 19.75 + 10
		n.Kids = append(n.Kids, hd, pins)
	}
	return with(n, pills)
}

// pins are the apps, wrapped. A second row shows if room is left for it; what is further down scrolls, and peeks out
// to say so.
func (b *builder) pins(w, room float64) *core.Node {
	apps := b.st.Apps
	if len(apps) == 0 {
		return nil
	}
	const step, peek = 56, 12
	per := max(1, int((w-4+13)/57))
	c := &column{}
	for i := range apps {
		k := b.appIcon("pin:", &apps[i], 2+float64(i%per)*57, 2+float64(i/per)*step, square(44), noMark, b.numberOf(apps[i].ID))
		k.Click.Arg = "show"
		if b.choose(k) {
			k.Kids = append([]*core.Node{flat(k.ID+"/sel", -5, -5, 54, 54, 15, picked)}, k.Kids...)
		}
		c.kids = append(c.kids, k)
	}
	c.y = float64((len(apps)+per-1)/per)*step - 8
	limit := 48.0 + peek
	if room >= limit+step {
		limit += step
	}
	if c.y <= limit {
		limit = c.y
	}
	return list("pins", c, w, limit, 4)
}
