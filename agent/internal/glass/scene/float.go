// SPDX-License-Identifier: GPL-3.0-or-later

package scene

import (
	"math"

	"orbit/internal/glass/core"
)

// float is style A: a search capsule, a dock and a status capsule float at the bottom, and each panel grows out of
// the capsule that was touched.
func (b *builder) float() {
	const side, high = 24, 52
	w, h := b.sc.W, b.sc.H
	b.f.Place = core.Rect{Y: h - 90, W: w, H: 90}
	form := b.form("bottom", core.Rect{Y: h - 1, W: w, H: 1})
	if b.overview(core.Rect{X: (w - notchLong) / 2, Y: h - notchDeep, W: notchLong, H: notchThick}) {
		return
	}
	if b.ui.Hidden || form == core.FormNotch || form == core.FormNone {
		return
	}
	low := 0.0 // the small form is near the edge, and what grows out of it covers its place
	if b.set.Rest == core.RestSmall {
		low = 10
	}

	search := core.Rect{X: side, Y: h - side - high + low, W: 250, H: high}
	if w < 1200 {
		search.W = high
	}
	tray, tw := b.tray(high)
	status := core.Rect{X: w - side - tw, Y: search.Y, W: tw, H: high}

	// The dock is in the middle of the screen, so the wider capsule decides how much room it has.
	room := 2 * math.Min(w/2-search.X-search.W-12, status.X-12-w/2)
	dock, dw := b.dock(room, true)
	all := []core.Surface{
		{ID: "search", R: search, Order: overDesk, Root: b.searchCapsule(search)},
		{ID: "tray", R: status, Order: overDesk, Root: tray},
		{ID: "dock", R: core.Rect{X: (w - dw) / 2, Y: h - 18 - 64 + low, W: dw, H: 64}, Order: overDesk, Root: dock},
	}
	if b.set.Rest == core.RestSmall {
		little := []core.Surface{b.smallSearch(all[0]), b.smallTray(all[1]), b.smallRow(all[2], (room-dw)/2, false)}
		if form == core.FormSmall {
			b.showAll(little)
			return
		}
		for i := range all {
			b.growFrom(&all[i], little[i])
		}
		search, status = all[0].R, all[1].R
	}
	b.showAll(all)

	bottom := h - 88 + low
	b.panels(map[string]func() core.Surface{
		core.PanelLauncher: func() core.Surface {
			root := b.launcher(math.Min(400, w-2*side), bottom-12)
			return core.Surface{ID: "launcher", R: core.Rect{X: side, Y: bottom - root.R.H, W: root.R.W, H: root.R.H},
				From: search, Focus: true, Order: overPanels, Root: root}
		},
		core.PanelStatus: func() core.Surface {
			pw := math.Min(380, w-2*side)
			// The switches come first when the screen is low, but two lines of news are always in sight.
			room := bottom - 12 - 10
			keep := dayHigh + 110.0
			if b.ui.Calendar {
				keep = dayHigh + monthHigh + 10 // a low screen: the month has the place of the news
				if room-keep-110 >= 170 {
					keep += 110
				}
			}
			acts := b.actions(pw, room-keep)
			news := b.looseNotices(pw, room-acts.R.H, true)
			acts.R.Y = news.R.H + 10
			all := acts.R.Y + acts.R.H
			return core.Surface{ID: "status", R: core.Rect{X: w - side - pw, Y: bottom - all, W: pw, H: all},
				From: status, Order: overPanels, Root: box("status", 0, 0, pw, all, core.None, 0, news, acts)}
		},
		core.PanelNews:    b.right("news", bottom, bottom-12, side, status, b.news),
		core.PanelActions: b.right("actions", bottom, bottom-12, side, status, b.actions),
		core.PanelTray:    b.trayRight(bottom, side, status),
		core.PanelFly:     b.flyOver(all[2], side, bottom-12, func(h float64) float64 { return bottom - h }),
	})
}

// right makes a panel at the right of the screen whose lower edge is at bottom.
func (b *builder) right(id string, bottom, limit, side float64, from core.Rect, draw func(w, limit float64) *core.Node) func() core.Surface {
	return func() core.Surface {
		wide := 380.0
		if id == core.PanelActions {
			wide = 360
		}
		n := draw(math.Min(wide, b.sc.W-2*side), limit)
		return core.Surface{ID: id, R: core.Rect{X: b.sc.W - side - n.R.W, Y: bottom - n.R.H, W: n.R.W, H: n.R.H}, From: from, Order: overPanels, Root: n}
	}
}

// trayRight is right for the other programs' icons.
func (b *builder) trayRight(bottom, side float64, from core.Rect) func() core.Surface {
	return func() core.Surface {
		return b.trayPanel(bottom-12, true, from, func(w, h, _ float64) core.Point {
			return core.Point{X: b.sc.W - side - w, Y: bottom - h}
		})
	}
}

func (b *builder) searchCapsule(r core.Rect) *core.Node {
	n := box("capsule", 0, 0, r.W, r.H, core.Glass, 26, icon("capsule/i", "search", 17, 17, 18, 0))
	n.Toggle = core.PanelLauncher
	if r.W < 100 {
		return n
	}
	n.Kids[0].R.X = 18
	t := text("capsule/t", "Search or ask", 46, 0, r.W-46-14, 13, 0, soft)
	t.R.H = r.H
	n.Kids = append(n.Kids, t)
	if b.set.TakeKeys { // only then the key opens it
		t.R.W -= 45
		k := aligned(text("capsule/k/t", "Win", 0, 0, 35, 11, 0, 0), core.Center)
		k.R.H = 20
		n.Kids = append(n.Kids, flat("capsule/k", r.W-14-35, 16, 35, 20, 8, 0x33FFFFFF, k))
	}
	return n
}

// tray is the status capsule: the arrow to the other programs' icons, network, sound, battery, time and the bell.
func (b *builder) tray(h float64) (n *core.Node, w float64) {
	n = box("tray", 0, 0, 0, h, core.Glass, 26, b.chevron("tray/more", "chevron_up", 8, (h-touch)/2),
		icon("tray/net", b.netIcon(), 48, (h-17)/2, 17, 0), icon("tray/vol", b.volIcon(), 77, (h-17)/2, 17, 0))
	n.Toggle = core.PanelStatus
	x := 106.0
	if k := b.battery("tray/bat", x, (h-12)/2); k != nil {
		n.Kids = append(n.Kids, k)
		x += 37
	}
	when, tw := b.timeDate("tray/when", x+13, h, 15)
	n.Kids = append(n.Kids, divider("tray/s", x, (h-28)/2, 1, 28), when)
	x += 13 + tw + 12
	n.Kids = append(n.Kids, b.bell(x, (h-touch)/2, touch, core.PanelStatus))
	return n, x + touch + 8
}

// chevron is the arrow that opens the panel of the other programs' icons.
func (b *builder) chevron(id, glyph string, x, y float64) *core.Node {
	n := round(id, glyph, x, y, 16)
	n.Toggle = core.PanelTray
	return n
}

// dock is the row of apps in glass, 64 high: Orbithread's button, then the pinned apps right after it, then the others that
// run. full has what plays behind them.
func (b *builder) dock(room float64, full bool) (n *core.Node, w float64) {
	x, after := 56.0, 12.0
	n = box("dock", 0, 0, 0, 64, core.Glass, 32, orb("orb", 12, 10, 44, core.PanelLauncher))
	mini := full && b.st.Media != nil && b.sc.W >= 1100
	if mini {
		after += 21 + 78.5
	}
	if apps := b.docked(); len(apps) > 0 {
		n.Kids = append(n.Kids, divider("dock/s1", x+10, 18, 1, 28))
		x += 21
		c, shown := fit(len(apps), room-x-after)
		kids, long := b.row("app:", apps, x, 10, c, shown, false)
		if !full { // style D's goes away again with the key that showed it
			for _, k := range kids {
				k.Fly = ""
			}
		}
		n.Kids = append(n.Kids, kids...)
		x += long
	}
	if mini {
		k := box("mini", x+21, 10, 78.5, 44, core.None, 0, b.art("mini/art", 0, 0, 44, 12),
			&core.Node{ID: "mini/eq", Kind: core.Eq, R: core.Rect{X: 53, Y: 14, W: 19.5, H: 16}})
		k.Toggle = core.PanelStatus
		n.Kids = append(n.Kids, divider("dock/s2", x+10, 18, 1, 28), k)
	}
	return n, x + after
}
