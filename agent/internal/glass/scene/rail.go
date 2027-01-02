// SPDX-License-Identifier: GPL-3.0-or-later

package scene

import (
	"math"
	"slices"
	"strconv"

	"orbit/internal/glass/core"
)

const (
	railX, railW = 12, 64
	railRoom     = railX + railW + railX
	besideRail   = 90
)

// rail is style C: the apps in a rail along the left edge, and a sidecar with all else on the right.
func (b *builder) rail() {
	w, h := b.sc.W, b.sc.H
	// Not the corners: a maximised window has its close button and the end of its scroll bar there.
	side := core.Edge{Edge: "right", Panel: core.PanelSide, Span: core.Rect{X: w - 1, Y: 48, W: 1, H: h - 96}}
	b.f.HotEdges = []core.Edge{side}
	b.f.Place = core.Rect{W: railRoom, H: h}
	form := b.form("left", core.Rect{W: 1, H: h})
	if b.ui.Hidden || b.overview(core.Rect{X: notchGap, Y: (h - notchLong) / 2, W: notchThick, H: notchLong}) {
		return
	}

	root, icons := b.railBody(h - 24)
	part := func(id string) core.Rect { // where a part of the rail is on the screen
		for _, k := range root.Kids {
			if k.ID == id {
				return k.R
			}
		}
		return core.Rect{W: railW, H: railW}
	}
	// In the middle, on an even pixel so that nothing blurs.
	r := core.Rect{X: railX, Y: math.Floor((h-root.R.H)/2/2) * 2, W: railW, H: root.R.H}
	rail := core.Surface{ID: "rail", R: r, Order: overDesk, Root: root}
	if b.set.Rest == core.RestSmall {
		little := b.smallRow(rail, math.Min(r.Y-12, h-12-r.Y-r.H), true)
		if form == core.FormSmall {
			b.show(little)
		} else {
			b.growFrom(&rail, little)
			r = rail.R
		}
	}
	if form == core.FormFull {
		b.show(rail)
	}

	all := map[string]func() core.Surface{
		core.PanelLauncher: func() core.Surface {
			n := b.launcher(math.Min(400, w-besideRail-12), h-24)
			y := clamp(r.Y, 12, math.Max(12, h-12-n.R.H))
			return core.Surface{ID: "launcher", R: core.Rect{X: besideRail, Y: y, W: n.R.W, H: n.R.H},
				From: inset(r, core.Rect{X: 10, Y: 10, W: 44, H: 44}), Focus: true, Order: overPanels, Root: n}
		},
		core.PanelSide: func() core.Surface {
			n := b.sidecar(math.Min(380, w-besideRail-12), h-24)
			return core.Surface{ID: "side", R: core.Rect{X: w - 12 - n.R.W, Y: 12, W: n.R.W, H: n.R.H}, Order: overPanels, Root: n}
		},
		core.PanelActions: b.right("actions", h-12, h-24, 12, inset(r, part("bell")), b.actions),
		core.PanelTray: func() core.Surface {
			at := part("rail/more")
			return b.trayPanel(h-24, true, inset(r, at), func(_, high, over float64) core.Point {
				return core.Point{X: besideRail, Y: math.Floor(clamp(r.Y+at.Y+at.H-high, 12+over, math.Max(12+over, h-12-high)))}
			})
		},
	}
	if at, ok := icons[b.ui.FlyApp]; ok && !b.ui.IsOpen(core.PanelLauncher) { // the pointer passing by moves no open launcher
		all[core.PanelFly] = func() core.Surface {
			n := b.fly(b.ui.FlyApp, h-24, false)
			y := clamp(r.Y+at.Y-47, 12, h-12-n.R.H)
			if n.R.H < 60 { // only the name: beside its icon
				y = r.Y + at.Y + (at.H-n.R.H)/2
			}
			return core.Surface{ID: "fly", R: core.Rect{X: besideRail, Y: y, W: n.R.W, H: n.R.H}, From: inset(r, at), Order: overPanels, Root: n}
		}
	}
	b.panels(all)
}

// railBody is the rail; icons says where in it each app is.
func (b *builder) railBody(limit float64) (n *core.Node, icons map[string]core.Rect) {
	n = box("rail", 0, 0, railW, 0, core.Glass, 32, orb("orb", 10, 10, 44, core.PanelLauncher))
	icons = map[string]core.Rect{}
	// Under the apps: the arrow to the other programs' icons, and the bell, network, battery and time, which open the sidecar.
	under := 1.0 + 10 + 44 + 36 + 10 + 17 + 10 + 19 + 10
	if b.st.Battery != nil {
		under += 22
	}
	y := 54.0
	if apps := b.docked(); len(apps) > 0 {
		n.Kids = append(n.Kids, divider("rail/s1", 18, y+10, 28, 1))
		y += 21
		c, shown := fit(len(apps), limit-y-10-under)
		kids, long := b.row("app:", apps, y, 10, c, shown, true)
		n.Kids = append(n.Kids, kids...)
		for _, k := range kids {
			if k.Fly != "" {
				icons[k.Fly] = k.R
			}
		}
		y += long
	}
	n.Kids = append(n.Kids, divider("rail/s2", 18, y+10, 28, 1))
	y += 21
	n.Kids = append(n.Kids, b.chevron("rail/more", "chevron_right", 14, y))
	y += 44
	n.Kids = append(n.Kids, b.bell(14, y, 36, core.PanelSide))
	y += 46
	k := box("rail/status", 10, y, 44, 0, core.None, 0, icon("rail/net", b.netIcon(), 13.5, 0, 17, 0))
	k.Toggle = core.PanelSide
	in := 27.0
	if bat := b.battery("rail/bat", 9.5, in); bat != nil {
		k.Kids = append(k.Kids, bat)
		in += 22
	}
	k.Kids = append(k.Kids, aligned(text("rail/time", b.clock(), -4, in, 52, 12, 600, 0), core.Center))
	k.R.H = in + 19
	n.Kids = append(n.Kids, k)
	n.R.H = y + k.R.H + 10
	return n, icons
}

// flyOver is the fly panel of a row of apps along the bottom or the top edge: its middle is over the icon's, and it stays side away
// from the screen's sides. top says where one so high starts. nil: the app has no icon in the row, or another panel is open. That one
// would have to go where the two cross, and a pointer that only passes by must not close what was opened on purpose.
func (b *builder) flyOver(row core.Surface, side, limit float64, top func(high float64) float64) func() core.Surface {
	if slices.ContainsFunc(b.ui.Open, func(p string) bool { return p != core.PanelFly }) {
		return nil
	}
	for _, k := range row.Root.Kids {
		if k.Fly == "" || k.Fly != b.ui.FlyApp {
			continue
		}
		return func() core.Surface {
			from, n := inset(row.R, k.R), b.fly(k.Fly, limit, true)
			x := clamp(math.Round(from.X+(from.W-n.R.W)/2), side, math.Max(side, b.sc.W-side-n.R.W))
			return core.Surface{ID: "fly", R: core.Rect{X: x, Y: top(n.R.H), W: n.R.W, H: n.R.H}, From: from, Order: overPanels, Root: n}
		}
	}
	return nil
}

// fly shows the windows of the app pointed at; without any it is the app's name. fill: a window that is alone is as wide as the panel.
func (b *builder) fly(id string, limit float64, fill bool) *core.Node {
	const w = 296
	wins := b.windowsOf(id)
	name := id
	if a := b.app(id); a != nil {
		name = a.Name
	}
	name = clean(name, 80)
	if len(wins) == 0 {
		tw := math.Min(w, math.Ceil(textW(name, 13, true))+28)
		t := text("fly/n", name, 14, 0, tw-28, 13, 600, 0)
		t.R.H = touch
		return box("fly", 0, 0, tw, touch, core.DarkGlass, touch/2, t)
	}
	say := " · 1 window"
	if len(wins) > 1 {
		say = " · " + strconv.Itoa(len(wins)) + " windows"
	}
	sw := textW(say, 11, true) + 14
	nw := math.Min(math.Ceil(textW(name, 11, true)*1.35), w-28-sw)
	h1 := text("fly/h", upperAll(name), 14, 12, nw, 11, 600, head)
	h2 := text("fly/c", upperAll(say[1:]), 14+nw, 12, w-28-nw, 11, 600, head)
	h1.Spacing, h2.Spacing = 0.06, 0.06
	var c *column
	if fill && len(wins) == 1 {
		const title = 25 // under the picture, which is 16:9, or what a low screen has room for
		high := clamp(limit-34.75-12-title, 76, (w-24)*9/16)
		c = &column{kids: []*core.Node{b.preview(&wins[0], 0, 0, w-24, high, 10, false)}, y: high + title}
	} else {
		c = b.previews(wins, w-24, 76, 10, false)
	}
	body := list("fly/all", c, w-24, math.Max(101, limit-34.75-12), 6)
	body.R.X += 12
	body.R.Y += 34.75
	high := body.R.H
	if body.Scroll {
		high -= 12
	}
	return box("fly", 0, 0, w, 34.75+high+12, core.DarkGlass, 22, h1, h2, body)
}

// sidecar is the panel on the right: clock, devices, music, switches and notifications.
func (b *builder) sidecar(w, h float64) *core.Node {
	in := w - 32
	c := &column{gap: 11}
	big := text("side/time", b.clock(), 6, 0, in-12, 46, 600, 0)
	big.Spacing, big.R.H = -0.033, 46
	when := box("side/when", 0, 0, in, 62.25, core.None, 0, big, text("side/date", b.longDate(), 6, 46, in-12, 13, 0, hint), b.foldMark("side/fold", in-22, 23))
	when.Click = act("calendar", "")
	c.add(when)
	if b.ui.Calendar {
		c.add(b.month(in))
	}
	room := h - 36
	if b.paged() {
		c.add(b.page(in, math.Max(pageLeast, room-c.y-c.gap)))
	} else {
		c.add(b.devices(in))
		c.add(b.media("media", in, 52, 10, tileFill))
		c.add(b.tiles(in))
		c.add(b.smallTiles(in))
		c.add(b.levels(in))
		c.add(b.noticeHeading(in))
		if left := room - c.y - c.gap; left >= 96 {
			c.add(b.notices(in, left, 11))
		} else {
			c.add(b.notices(in, math.Inf(1), 11)) // a low screen: all of it scrolls
		}
	}
	body := list("side/all", c, in, peek(c, room), 0)
	body.R.X, body.R.Y = 16, 18
	return box("side", 0, 0, w, h, core.DarkGlass, 34, body)
}

// devices are Orbithread's, two in a row, four at most.
func (b *builder) devices(w float64) *core.Node {
	n := box("devices", 0, 0, w, 0, core.None, 0)
	each := (w - 10) / 2
	count := min(len(b.st.Devices), 4)
	for i := range count {
		d := &b.st.Devices[i]
		id := b.key("dev:", d.ID)
		dw := each
		if i == count-1 && i%2 == 0 {
			dw = w
		}
		glyph := d.Kind
		if !core.HasIcon(glyph) {
			glyph = "pc"
		}
		line := clean(d.Line, 80)
		if line == "" {
			if line = "Online"; !d.Online {
				line = "Offline"
			}
		}
		if d.Battery >= 0 && d.Online {
			line = strconv.Itoa(min(d.Battery, 100)) + "% · " + line
		}
		name, color := uint32(0), uint32(0)
		if !d.Online {
			name, color = small, 0x80FFFFFF
		}
		n.Kids = append(n.Kids, box(id, float64(i%2)*(each+10), float64(i/2)*62.5, dw, 52.5, core.Cell, 18,
			icon(id+"/i", glyph, 12, 16.25, 20, color), text(id+"/t", clean(d.Name, 80), 42, 10, dw-54, 13, 600, name),
			text(id+"/s", line, 42, 27.5, dw-54, 11, 0, small)))
	}
	if count == 0 {
		return nil
	}
	n.R.H = float64((count+1)/2)*62.5 - 10
	return n
}
