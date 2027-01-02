// SPDX-License-Identifier: GPL-3.0-or-later

package scene

import (
	"math"
	"strings"

	"orbit/internal/glass/core"
)

// Style B's three tabs hang from the top edge: no line across the screen, and the windows' title bars in between them.
const (
	tabSide, tabHigh = 14, 40 // how far the outer ones are from the sides, and how high all are
	tabRound, tabPad = 18, 12
	tabFree          = 24  // of the title bar between two of them, at least
	tabPanel         = 48  // where their panels start: 8 under them
	tabButtons       = 150 // a maximised window's three buttons are in this corner
	islandWide       = 280
	islandOpenWide   = 460
)

// hang is a tab, or a part of the style that the edge cuts: square above, round below.
func hang(id string, w, h float64, mat core.Mat, radius float64, kids ...*core.Node) *core.Node {
	n := box(id, 0, 0, w, h, mat, radius, kids...)
	n.Hang = true
	return n
}

// bar is style B: the Start button with the apps at the left, the island in the middle, the status at the right.
func (b *builder) bar() {
	w, h := b.sc.W, b.sc.H
	b.f.Place = core.Rect{W: w, H: tabHigh}
	// No wider than the notch: a maximised browser has its tabs there.
	form := b.form("top", core.Rect{X: (w - notchLong) / 2, W: notchLong, H: 1})
	if b.ui.Hidden || b.overview(core.Rect{X: (w - notchLong) / 2, W: notchLong, H: tabNotch}) ||
		form == core.FormNotch || form == core.FormNone {
		return
	}

	end, mid := w-tabSide, w/2
	if b.stands() && w >= 1200 { // always over a maximised window: that keeps its three buttons
		end = w - tabButtons
	}
	right := b.statusTab(end, true)
	if right.R.X < mid+islandOpenWide/2+tabFree {
		right = b.statusTab(end, false)
	}
	// On a narrow screen the island gives way: to the status, and to the first few apps.
	few := tabWide(min(len(b.docked()), 4))
	room := clamp(2*math.Min(right.R.X-tabFree-mid, mid-tabFree-tabSide-few), islandLeast, islandWide)
	pill, iw := b.islandTab(room)
	island := core.Surface{ID: "island", R: core.Rect{X: mid - iw/2, W: iw, H: tabHigh}, Order: overAll, Root: pill}
	// The apps end before the widest island there can be: they stay where they are when a song starts.
	left := b.appsTab(mid - room/2 - tabFree - tabSide)

	if b.set.Rest == core.RestSmall {
		little := []core.Surface{b.smallApps(left), b.smallStatus(right), b.smallIsland(island)}
		if form == core.FormSmall {
			b.showAll(little)
			return
		}
		b.growFrom(&left, little[0])
		b.growFrom(&right, little[1])
		b.growFrom(&island, little[2])
	}
	b.show(left)
	b.show(right)

	bottom := h - 12
	// The open island may lie over the last apps, but not over the Start button or the status.
	from := tabSide + tabWide(0) + 8.0
	pw := math.Min(islandOpenWide, right.R.X-12-from)
	px := math.Max(from, math.Min(mid-pw/2, right.R.X-12-pw))
	b.panels(map[string]func() core.Surface{
		core.PanelIsland: func() core.Surface {
			n := b.islandOpen(pw, bottom)
			s := island // it grows out of its tab
			s.R, s.Root = core.Rect{X: px, W: pw, H: n.R.H}, n
			return s
		},
		core.PanelLauncher: func() core.Surface {
			lw := math.Min(400, math.Max(320, px-tabSide-8))
			n := b.launcher(lw, bottom-tabPanel)
			return core.Surface{ID: "launcher", R: core.Rect{X: tabSide, Y: tabPanel, W: lw, H: n.R.H},
				From: partOf(left, "bar/start"), Focus: true, Order: overPanels, Root: n}
		},
		core.PanelActions: func() core.Surface {
			aw := math.Min(360, w-2*tabSide)
			n := b.actions(aw, bottom-tabPanel)
			return core.Surface{ID: "actions", R: core.Rect{X: w - tabSide - aw, Y: tabPanel, W: aw, H: n.R.H},
				From: partOf(right, "bar/status"), Order: overPanels, Root: n}
		},
		core.PanelTray: func() core.Surface {
			return b.trayPanel(bottom-tabPanel, false, partOf(right, "bar/more"), func(tw, _, _ float64) core.Point {
				return core.Point{X: math.Min(right.R.X, w-tabSide-tw), Y: tabPanel}
			})
		},
		core.PanelFly: b.flyOver(left, tabSide, bottom-tabPanel, func(float64) float64 { return tabPanel }),
	})
	for _, s := range b.f.Surfaces {
		if s.ID == "island" {
			return
		}
	}
	b.show(island)
}

// partOf is where a kid of a surface's root is on the screen.
func partOf(s core.Surface, id string) core.Rect {
	for _, k := range s.Root.Kids {
		if k.ID == id {
			return inset(s.R, k.R)
		}
	}
	return s.R
}

// barDock shows the dock at the bottom for style D while its numbers show, or something opened it; false: it isn't there.
func (b *builder) barDock() bool {
	if !b.ui.IsOpen(core.PanelDock) && !b.ui.Numbers {
		return false
	}
	n, dw := b.dock(b.sc.W-40, false)
	b.show(core.Surface{ID: "dock", R: core.Rect{X: (b.sc.W - dw) / 2, Y: b.sc.H - 14 - 64, W: dw, H: 64}, Order: overPanels, Root: n})
	return true
}

// tabWide is how wide the left tab is with n apps: its targets touch each other, and what is drawn starts and ends tabPad inside.
func tabWide(n int) float64 { return 2*tabPad + tabIcon + float64(n)*touch }

// appsTab is the left tab: the Start button, then the dock's apps, as many as fit.
func (b *builder) appsTab(room float64) core.Surface {
	const at = tabPad - (touch-tabIcon)/2 // of the first target
	start := box("bar/start", at, 0, touch, tabHigh, core.None, 0, orb("orb", (touch-tabIcon)/2, (tabHigh-tabIcon)/2, tabIcon, ""))
	start.Toggle = core.PanelLauncher
	with(start, flashDot("orb/flash", b.flashing(), 23, 4))
	apps := b.docked()
	c, shown := tabFit(len(apps), room-tabWide(0))
	kids, long := b.row("app:", apps, at+touch, 0, c, shown, false)
	w := tabWide(0) + long
	root := hang("bar", w, tabHigh, core.Glass, tabRound, append([]*core.Node{start}, kids...)...)
	return core.Surface{ID: "bar", R: core.Rect{X: tabSide, W: w, H: tabHigh}, Order: overDesk, Root: root}
}

// statusTab is the right tab, which ends at end: the arrow to the other programs' icons, what is on (network, sound, battery, the date where
// there is room, the time) and the bell.
func (b *builder) statusTab(end float64, date bool) core.Surface {
	const at = 6
	more := b.chevron("bar/more", "chevron_down", at, 0)
	more.R.H, more.Kids[0].R.Y = tabHigh, (tabHigh-16)/2
	status := box("bar/status", at+touch, 0, 0, tabHigh, core.None, 0)
	status.Toggle = core.PanelActions
	x := 6.0
	put := func(n *core.Node, wide, gap float64) {
		n.R.X = x
		status.Kids = append(status.Kids, n)
		x += wide + gap
	}
	words := func(id, s string, size, weight float64, color uint32, gap float64) {
		t := text(id, s, 0, 0, math.Ceil(textW(s, size, weight > 500)), size, weight, color)
		t.R.H = tabHigh
		put(t, t.R.W, gap)
	}
	put(icon("bar/net", b.netIcon(), 0, 12, 16, 0), 16, 11)
	put(icon("bar/vol", b.volIcon(), 0, 12, 16, 0), 16, 11)
	if n := b.battery("bar/bat", 0, 14); n != nil {
		put(n, 28, 9)
	}
	if date {
		words("bar/date", b.shortDate(), 12.5, 0, soft, 10)
	}
	words("bar/time", b.clock(), 13, 600, 0, 8)
	status.R.W = x
	bell := b.bell(at+touch+x+4, 6, 28, core.PanelIsland)
	bell.R.Y, bell.R.H, bell.Kids[0].R.Y = 0, tabHigh, 6 // up to the edge, like the others
	w := bell.R.X + touch + at
	return core.Surface{ID: "tray", R: core.Rect{X: end - w, W: w, H: tabHigh}, Order: overDesk,
		Root: hang("tray", w, tabHigh, core.Glass, tabRound, more, status, bell)}
}

// ---- the island ----------------------------------------------------------------------------------------

func secret(c *core.Card, shown bool) string {
	if c.Secret && !shown {
		return "Point here to show"
	}
	return clean(c.Text, 200)
}

// islandLeast is room for the cover alone.
const islandLeast = 2*tabPad + 22

// islandTab is the tab in the middle: what plays, else the newest card, else the date. The first two have islandWide, or the limit; the
// date is as narrow as its text.
func (b *builder) islandTab(limit float64) (*core.Node, float64) {
	const at, beside, bars = tabPad + 22 + 10, 10, 19.5
	pill := hang("isl", limit, tabHigh, core.Island, tabRound)
	var bold, plain string
	end := limit - tabPad // of the words
	switch {
	case b.st.Media != nil:
		m := b.st.Media
		pill.Kids = append(pill.Kids, b.art("isl/art", tabPad, 9, 22, 6))
		if bold, plain = clean(m.Title, 100), clean(m.Artist, 100); bold == "" {
			bold = "Unknown title"
		}
		if limit < at+bars+tabPad { // nothing else has room
			return b.islandRoot(pill, islandLeast)
		}
		if end -= bars + beside; end-at < 24 {
			limit, bold, plain = tabPad+22+beside+bars+tabPad, "", ""
		}
		x := limit - tabPad - bars
		if m.Playing {
			pill.Kids = append(pill.Kids, &core.Node{ID: "isl/eq", Kind: core.Eq, R: core.Rect{X: x, Y: 12, W: bars, H: 16}})
		} else {
			pill.Kids = append(pill.Kids, icon("isl/paused", "pause", x+3, 12, 16, soft))
		}
	case len(b.st.Cards) > 0:
		c := &b.st.Cards[0]
		pill.Kids = append(pill.Kids, cardMark("isl/mark", c, tabPad+4, 13))
		bold = clean(c.Title, 100)
		if !c.Secret {
			plain = clean(c.Text, 100)
		}
		if end-at < 24 {
			limit, bold, plain = islandLeast, "", ""
		}
	default:
		say := b.longDate()
		if textW(say, 13, false)+32 > limit {
			say = b.shortDate()
		}
		w := math.Min(limit, math.Ceil(textW(say, 13, false))+32)
		t := aligned(text("isl/s", say, tabPad, 0, w-2*tabPad, 13, 0, soft), core.Center)
		t.R.H = tabHigh
		pill.Kids = append(pill.Kids, t)
		return b.islandRoot(pill, w)
	}
	t, s := text("isl/t", bold, at, 4, end-at, 13, 600, 0), text("isl/s", plain, at, 20.5, end-at, 11.5, 0, small)
	if plain == "" {
		t.R.Y, t.R.H = 0, tabHigh
	} else if bold == "" {
		s.R.Y, s.R.H = 0, tabHigh
	}
	if bold != "" {
		pill.Kids = append(pill.Kids, t)
	}
	if plain != "" {
		pill.Kids = append(pill.Kids, s)
	}
	return b.islandRoot(pill, limit)
}

func (b *builder) islandRoot(pill *core.Node, w float64) (*core.Node, float64) {
	pill.R.W = w
	root := box("island", 0, 0, w, pill.R.H, core.None, 0, pill)
	root.Toggle = core.PanelIsland
	return root, w
}

// islandSmall is the same on one line, for the small form.
func (b *builder) islandSmall(limit float64) (*core.Node, float64) {
	const font, high, f = 11.0, smallTouch, smallTouch / 32.0
	pill := hang("isl", 0, high, core.Island, smallTouch/2)
	x, after := 0.0, 13*f
	var bold, plain string
	var last *core.Node
	switch {
	case b.st.Media != nil:
		m := b.st.Media
		pill.Kids = append(pill.Kids, b.art("isl/art", 5*f, 5*f, 22*f, 7*f))
		x = 36 * f
		if bold, plain = clean(m.Title, 100), clean(m.Artist, 100); bold == "" {
			bold = "Unknown title"
		}
		if last = icon("isl/paused", "pause", 0, 6, 12, soft); m.Playing {
			last = &core.Node{ID: "isl/eq", Kind: core.Eq, R: core.Rect{Y: 8 * f, W: 19.5 * f, H: 16 * f}}
		}
		after += (9 + 19.5) * f
	case len(b.st.Cards) > 0:
		c := &b.st.Cards[0]
		x = 34 * f
		pill.Kids = append(pill.Kids, shrink(cardMark("isl/mark", c, 12, 9), f))
		bold = clean(c.Title, 100)
		if !c.Secret {
			plain = clean(c.Text, 100)
		}
	default:
		x, after = 16*f, 16*f
		plain = b.longDate()
	}
	room := math.Max(0, limit-x-after)
	bw, pw := math.Ceil(textW(bold, font, true)), math.Ceil(textW(plain, font, false))
	gap := 0.0
	if bw > 0 && pw > 0 {
		gap = 9
		if bw+gap+pw > room { // the title keeps the larger part
			bw = math.Min(bw, math.Max(room*0.62, room-gap-pw))
			if pw = room - gap - bw; pw < 24 {
				bw, pw, gap = math.Min(math.Ceil(textW(bold, font, true)), room), 0, 0
			}
		}
	} else {
		bw, pw = math.Min(bw, room), math.Min(pw, room)
	}
	if bw > 0 {
		t := text("isl/t", bold, x, 0, bw, font, 600, 0)
		t.R.H = high
		pill.Kids = append(pill.Kids, t)
		x += bw + gap
	}
	if pw > 0 {
		t := text("isl/s", plain, x, 0, pw, font, 0, small)
		t.R.H = high
		if len(pill.Kids) == 0 { // the date
			t.Color = soft
		}
		pill.Kids = append(pill.Kids, t)
		x += pw
	}
	if last != nil {
		last.R.X = x + 9*f
		pill.Kids = append(pill.Kids, last)
	}
	return b.islandRoot(pill, x+after)
}

// marked says whether a card has a dot instead of an icon.
func marked(c *core.Card) bool { return c.Live || !core.HasIcon(c.Icon) }

// cardMark is a green dot for something that runs, else the card's icon, 14 px in both cases.
func cardMark(id string, c *core.Card, x, y float64) *core.Node {
	if marked(c) {
		color := green
		if !c.Live {
			color = 0x99FFFFFF
		}
		return box(id, x, y, 14, 14, core.None, 0, &core.Node{ID: id + "/d", Kind: core.Fill, R: core.Rect{X: 3.5, Y: 3.5, W: 7, H: 7}, Radius: 4, Color: color})
	}
	return icon(id, c.Icon, x, y, 14, 0)
}

// islandOpen is the island grown: what plays, the cards, and the notifications under it.
func (b *builder) islandOpen(w, limit float64) *core.Node {
	in := w - 28
	c := &column{gap: 12}
	c.add(b.media("isl/media", in, 64, 0, 0))
	c.add(b.day("isl/now", in, true))
	if b.ui.Calendar {
		c.add(b.month(in))
	}
	c.add(b.chips(in))
	n := 0
	for i := range b.st.Cards {
		if len(b.st.Cards[i].Buttons) > 0 && n < 6 {
			c.add(b.card(&b.st.Cards[i], in))
			n++
		}
	}
	body := list("isl/all", c, in, peek(c, math.Max(touch, limit-28-10-110)), 0)
	body.R.X, body.R.Y = 14, 14
	pill := hang("isl", w, body.R.H+28, core.Island, 30, body)
	news := b.looseNotices(w, limit-pill.R.H-10, false)
	news.R.Y = pill.R.H + 10
	return box("island", 0, 0, w, news.R.Y+news.R.H, core.None, 0, pill, news)
}

// chips are the cards that ask nothing, as many as go into two rows.
func (b *builder) chips(w float64) *core.Node {
	n := box("chips", 0, 0, w, 0, core.None, 0)
	x, y := 0.0, 0.0
	for i := range b.st.Cards {
		c := &b.st.Cards[i]
		if len(c.Buttons) > 0 {
			continue
		}
		id := b.key("card:", c.ID)
		say := clean(c.Title, 80)
		if t := secret(c, b.over(id)); t != "" {
			say = strings.TrimPrefix(say+" · "+t, " · ")
		}
		if say == "" {
			continue
		}
		mark := 14.0
		if marked(c) {
			mark = 7
		}
		cw := clamp(11+mark+6+math.Ceil(textW(say, 12, false))+11, touch, w)
		if x > 0 && x+cw > w {
			if y > 0 {
				break
			}
			x, y = 0, touch
		}
		t := text(id+"/t", say, 17+mark, 0, cw-28-mark, 12, 0, 0)
		t.R.H = 28
		k := box(id, x, y-4, cw, touch, core.None, 0, flat(id+"/o", 0, 4, cw, 28, 14, 0x1FFFFFFF, cardMark(id+"/m", c, 11+(mark-14)/2, 7), t))
		k.Click = act("card", c.ID)
		n.Kids = append(n.Kids, k)
		x += cw + 8
	}
	if len(n.Kids) == 0 {
		return nil
	}
	n.R.H = y + 28
	return n
}

// card is one that asks something: its text and its buttons.
func (b *builder) card(c *core.Card, w float64) *core.Node {
	id := b.key("card:", c.ID)
	n := box(id, 0, 0, w, 0, core.Cell, 20, cardMark(id+"/m", c, 14, 13), text(id+"/t", clean(c.Title, 200), 38, 12, w-52, 13, 600, 0))
	n.Click = act("card", c.ID)
	y := 30.25
	if say := secret(c, b.over(id)); say != "" {
		lines := linesOf(say, 13, w-52, 2)
		if c.Secret { // it doesn't change its size under the pointer
			lines = 1
		}
		t := text(id+"/x", say, 38, y, w-52, 13, 0, soft)
		t.R.H = float64(lines) * 13 * lineH
		if lines > 1 {
			t.Lines = lines
		}
		n.Kids = append(n.Kids, t)
		y += t.R.H
	}
	kids, h := buttons(id, "card", c.ID, c.Buttons, 38, y+9, w-52)
	n.Kids = append(n.Kids, kids...)
	n.R.H = y + 9 + h + 12
	return n
}
