// SPDX-License-Identifier: GPL-3.0-or-later

package scene

import (
	"math"
	"strconv"
	"time"

	"orbit/internal/glass/core"
)

// What stands in place of the switches (the pages of Wi-Fi, Bluetooth and sound), the calendar's month, and the panel with
// the other programs' icons.

// pageLeast is the room a page needs: its head, one row that can be scrolled, and the way to Windows' own page.
const pageLeast = 136

// maxRows is how many networks, devices or outputs a page draws.
const maxRows = 60

func (b *builder) paged() bool {
	switch b.ui.Page {
	case core.PageWifi, core.PageBluetooth, core.PageSound:
		return true
	}
	return false
}

// page is the open page: its head with the way back, its list, and at the end the way to Windows' own. The list scrolls
// when all of it is higher than limit.
func (b *builder) page(w, limit float64) *core.Node {
	const gap = 8
	c := &column{gap: 6}
	var head, foot *core.Node
	switch b.ui.Page {
	case core.PageWifi:
		head = b.pageHead("Wi-Fi", b.shown("wifi"), w)
		b.networks(c, w)
		foot = goRow("page/more", "Networks in Windows", "wifiMore", w)
	case core.PageBluetooth:
		head = b.pageHead("Bluetooth", b.shown("bluetooth"), w)
		b.paired(c, w)
		foot = goRow("page/more", "Bluetooth in Windows", "btMore", w)
	default:
		head = b.pageHead("Sound", nil, w)
		b.outputs(c, w)
		foot = goRow("page/more", "Sound in Windows", "soundMore", w)
	}
	body := list("page/all", c, w, peek(c, math.Max(touch, limit-head.R.H-foot.R.H-2*gap)), 0)
	return stack("page", w, gap, head, body, foot)
}

// pageHead has the way back to the switches, the page's name and, where there is one, its switch.
func (b *builder) pageHead(name string, s *core.Switch, w float64) *core.Node {
	back := round("page/back", "chevron_left", -4, 4, 18)
	back.Click = act("page", "")
	t := text("page/t", name, 36, 0, w-36-60, 15, 600, 0)
	t.R.H = 44
	n := box("page/head", 0, 0, w, 44, core.None, 0, back, t)
	if s == nil {
		return n
	}
	t.R.Y, t.R.H = 4, 19
	id := b.key("sw:", s.ID)
	line := text(id+"/s", switchLine(s), 36, 24, w-36-60, state, 0, small)
	track, knob, knobColor := uint32(0x40FFFFFF), 2.0, uint32(0)
	if s.On && !s.Missing {
		track, knob = ringOn, 22
	}
	if s.Missing {
		track, knobColor = 0x1FFFFFFF, 0x80FFFFFF
	}
	k := box(id, w-52, 4, 52, touch, core.None, 0, flat(id+"/o", 4, 6, 44, 24, 12, track,
		&core.Node{ID: id + "/k", Kind: core.Fill, R: core.Rect{X: knob, Y: 2, W: 20, H: 20}, Radius: 10, Color: knobColor}))
	press(k, s)
	return with(n, line, k)
}

// goRow is the row that opens Windows' own page.
func goRow(id, say, kind string, w float64) *core.Node {
	t := text(id+"/t", say, 16, 0, w-16-40, 13, 500, 0)
	t.R.H = 40
	n := flat(id, 0, 0, w, 40, 14, tileFill, t, icon(id+"/go", "chevron_right", w-30, 12, 16, soft))
	n.Click = act(kind, "")
	return n
}

// sentence is what a page says when it has nothing to list, or not everything.
func sentence(say string, w float64) *core.Node {
	t := para("page/say/t", clean(say, 300), w-24, 13, 4, soft)
	t.R.X, t.R.Y = 12, 12
	return box("page/say", 0, 0, w, t.R.H+24, core.None, 0, t)
}

// pageRow is one thing in a page's list. room is what stands at its right end.
func pageRow(id string, pic *core.Node, name, below string, w, room float64) *core.Node {
	pic.R.X, pic.R.Y = 14+(20-pic.R.W)/2, (48-pic.R.H)/2
	return flat(id, 0, 0, w, 48, 15, tileFill, pic, text(id+"/t", name, 46, 7.5, w-46-12-room, 13, 600, 0),
		text(id+"/s", below, 46, 25.5, w-46-12-room, state, 0, small))
}

// ---- Wi-Fi ---------------------------------------------------------------------------------------------

// isOff: the radio is known to be off. A switch that opens Windows' page stands for one that Windows said nothing about.
func isOff(s *core.Switch) bool { return !s.On && !s.Busy && !s.Opens }

func (b *builder) networks(c *column, w float64) {
	l, s := &b.st.Wifi, b.shown("wifi")
	switch {
	case s.Missing:
		c.add(sentence(switchLine(s), w))
		return
	case isOff(s) && l.Why == "" && len(l.Nets) == 0:
		c.add(sentence("Wi-Fi is off.", w))
		return
	}
	for i := range l.Nets {
		if i == maxRows {
			break
		}
		c.add(b.network(&l.Nets[i], w))
	}
	switch {
	case l.Why != "":
		c.add(sentence(l.Why, w))
	case l.Scanning && len(l.Nets) > 0:
		c.add(sentence("Looking for more networks.", w))
	case l.Scanning || !l.OK && len(l.Nets) == 0: // nothing was read yet
		c.add(sentence("Looking for networks.", w))
	case len(l.Nets) == 0:
		c.add(sentence("No network is in range.", w))
	}
}

// network is a row: the connected one has a button to leave it, a known one connects, and any other needs Windows' own list,
// which asks for the password.
func (b *builder) network(n *core.WifiNet, w float64) *core.Node {
	id := b.key("net:", n.ID)
	name := clean(n.Name, 80)
	if name == "" {
		name = "Hidden network"
	}
	below, room := "Open", 24.0
	if n.Secured {
		below = "Needs a password"
	}
	switch {
	case n.Busy:
		below = "One moment"
	case n.Connected:
		below, room = "Connected", 118
	case n.Known:
		below = "Known"
	}
	if !n.Known && !n.Connected {
		room += 22
	}
	k := pageRow(id, signal(id+"/i", n.Bars), name, below, w, room)
	at := w - 14 - 14
	switch {
	case n.Connected:
		kids, _ := buttons(id, "wifi", n.ID, []core.Button{{ID: "disconnect", Label: "Disconnect"}}, w-98, 10.5, 90)
		at = w - 98 - 18
		if n.Busy {
			at, kids = w-28, nil
		}
		k.Kids = append(k.Kids, kids...)
	case n.Busy:
		k.Opacity = 0.8
	case n.Known:
		k.Click = &core.Action{Kind: "wifi", ID: n.ID, Arg: "connect"}
	default:
		k.Click = act("wifiMore", "")
		k.Kids = append(k.Kids, icon(id+"/go", "chevron_right", at, 17, 14, soft))
		at -= 22
	}
	if n.Secured {
		k.Kids = append(k.Kids, icon(id+"/lock", "lock", at, 17, 14, soft))
	}
	return k
}

// signal is a network's strength: four bars, as many of them bright as it has.
func signal(id string, bars int) *core.Node {
	n := box(id, 0, 0, 18, 15, core.None, 0)
	for i := range 4 {
		h := float64(4*i + 3)
		k := &core.Node{ID: id + "/" + strconv.Itoa(i), Kind: core.Fill, R: core.Rect{X: float64(i) * 5, Y: 15 - h, W: 3, H: h}, Radius: 1.5}
		if i >= bars {
			k.Color = 0x40FFFFFF
		}
		n.Kids = append(n.Kids, k)
	}
	return n
}

// ---- Bluetooth and sound -------------------------------------------------------------------------------

func (b *builder) paired(c *column, w float64) {
	s, told := b.shown("bluetooth"), b.st.BluetoothTold
	switch {
	case s.Missing:
		c.add(sentence(switchLine(s), w))
		return
	case isOff(s) && told.Why == "" && len(b.st.Bluetooth) == 0:
		c.add(sentence("Bluetooth is off.", w))
		return
	case told.Why != "":
		c.add(sentence(told.Why, w))
	case len(b.st.Bluetooth) == 0 && !told.OK:
		c.add(sentence("Looking for devices.", w))
	case len(b.st.Bluetooth) == 0:
		c.add(sentence("No paired device was found. Windows' own page adds one.", w))
	}
	for i := range b.st.Bluetooth {
		if i == maxRows {
			break
		}
		d := &b.st.Bluetooth[i]
		id := b.key("bt:", d.ID)
		name, glyph, below := clean(d.Name, 80), d.Kind, "Paired"
		if name == "" {
			name = "Unnamed device"
		}
		if !core.HasIcon(glyph) {
			glyph = "bt"
		}
		if d.Connected {
			below = "Connected"
		}
		if d.Battery >= 0 {
			below += " · " + strconv.Itoa(min(d.Battery, 100)) + "%"
		}
		k := pageRow(id, icon(id+"/i", glyph, 0, 0, 20, 0), name, below, w, 14)
		k.Click = act("btDevice", d.ID)
		if d.Connected {
			k.Kids = append(k.Kids, &core.Node{ID: id + "/on", Kind: core.Fill, R: core.Rect{X: w - 24, Y: 20, W: 8, H: 8}, Radius: 4, Color: green})
		}
		c.add(k)
	}
}

func (b *builder) outputs(c *column, w float64) {
	switch told := b.st.OutputsTold; {
	case told.Why != "":
		c.add(sentence(told.Why, w))
	case len(b.st.Outputs) == 0 && !told.OK:
		c.add(sentence("Looking for sound outputs.", w))
	case len(b.st.Outputs) == 0:
		c.add(sentence("No sound output was found.", w))
	}
	for i := range b.st.Outputs {
		if i == maxRows {
			break
		}
		o := &b.st.Outputs[i]
		id := b.key("out:", o.ID)
		name, glyph, below := clean(o.Name, 80), o.Icon, "Click to use it"
		if name == "" {
			name = "Unnamed output"
		}
		if !core.HasIcon(glyph) {
			glyph = "speaker"
		}
		if o.Default {
			below = "In use"
		}
		k := pageRow(id, icon(id+"/i", glyph, 0, 0, 20, 0), name, below, w, 24)
		if o.Default {
			k.Kids = append(k.Kids, icon(id+"/on", "check", w-32, 15, 18, 0))
		} else {
			k.Click = act("output", o.ID)
		}
		c.add(k)
	}
	c.add(b.volume(w))
}

// ---- the calendar --------------------------------------------------------------------------------------

const (
	dayHigh   = 48  // the row with the time and the date, with the room around it, over the loose notifications
	weekHigh  = 25  // one of the six weeks
	monthHigh = 202 // always the same, so that nothing jumps from month to month
)

// day is the time and the date. fold: a click on it folds and unfolds the month.
func (b *builder) day(id string, w float64, fold bool) *core.Node {
	end := w - 4
	n := box(id, 0, 0, w, touch, core.None, 0)
	if fold {
		n.Click = act("calendar", "")
		n.Kids = append(n.Kids, b.foldMark(id+"/fold", w-18, 10))
		end = w - 26
	}
	tw := math.Ceil(textW(b.clock(), 26, true)) + 6
	big := text(id+"/time", b.clock(), 4, 0, tw, 26, 600, 0)
	date := aligned(text(id+"/date", b.longDate(), 4+tw+10, 0, end-14-tw, 13, 0, soft), core.Right)
	big.R.H, date.R.H = touch, touch
	n.Kids = append(n.Kids, big, date)
	return n
}

// foldMark says which way the month goes.
func (b *builder) foldMark(id string, x, y float64) *core.Node {
	glyph := "chevron_down"
	if b.ui.Calendar {
		glyph = "chevron_up"
	}
	return icon(id, glyph, x, y, 16, soft)
}

// month is one month of the calendar, UI.Month from now: weeks start on Monday, today is marked, and there are always six
// weeks. A click on its name goes back to this month.
func (b *builder) month(w float64) *core.Node {
	now := b.st.Now
	// At noon, and by the day: no change of the clocks moves a date.
	first := time.Date(now.Year(), now.Month()+time.Month(b.ui.Month), 1, 12, 0, 0, 0, time.UTC)
	start := first.AddDate(0, 0, -((int(first.Weekday()) + 6) % 7))

	name := text("cal/name/t", first.Format("January 2006"), 8, 0, w-2*touch-16, 13, 600, 0)
	name.R.H = touch
	title := box("cal/name", 0, 0, w-2*touch, touch, core.None, 0, name)
	title.Click = act("month", "")
	back, next := round("cal/back", "chevron_left", w-2*touch, 0, 16), round("cal/next", "chevron_right", w-touch, 0, 16)
	back.Click, next.Click = &core.Action{Kind: "month", Value: -1}, &core.Action{Kind: "month", Value: 1}

	n := box("cal", 0, 0, w, monthHigh, core.None, 0, title, back, next)
	each := w / 7
	for i, d := range []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"} {
		t := aligned(text("cal/w"+strconv.Itoa(i), d, float64(i)*each, touch, each, 10.5, 500, small), core.Center)
		t.R.H = 14
		n.Kids = append(n.Kids, t)
	}
	for i := range 42 {
		at := start.AddDate(0, 0, i)
		id := "cal/d" + strconv.Itoa(i)
		x, y := float64(i%7)*each, touch+16+float64(i/7)*weekHigh
		t := aligned(text(id, strconv.Itoa(at.Day()), x, y, each, 12, 0, 0), core.Center)
		t.R.H = weekHigh
		switch {
		case at.Year() == now.Year() && at.YearDay() == now.YearDay():
			n.Kids = append(n.Kids, flat("cal/today", x+each/2-12, y+0.5, 24, 24, 12, 0xF2FFFFFF))
			t.R, t.Color, t.Weight = core.Rect{X: x + each/2 - 12, Y: y + 0.5, W: 24, H: 24}, dark, 700
		case at.Month() != first.Month():
			t.Color = 0x85FFFFFF
		}
		n.Kids = append(n.Kids, t)
	}
	return n
}

// ---- other programs ------------------------------------------------------------------------------------

const (
	trayHit  = 34 // as Windows' own overflow has it
	trayGap  = 2
	trayPer  = 5
	trayRows = 6 // more than these scroll
	trayPad  = 12
)

// trayPanel is the panel with the other programs' icons, only as large as they need. at says where its glass goes: it gets that
// size, and how much more room a tip needs above it (up) or below. The surface has that room from the start, so that nothing changes
// its size when the pointer comes; it takes no pointer there.
func (b *builder) trayPanel(limit float64, up bool, from core.Rect, at func(w, h, over float64) core.Point) core.Surface {
	n, over := b.others(limit-2*trayPad, false, up, func(h float64) float64 { return at(0, h+2*trayPad, 0).Y + trayPad })
	n.R.X, n.R.Y = trayPad, trayPad
	over = math.Max(0, over-trayPad)
	glass := box("others/glass", 0, 0, n.R.W+2*trayPad, n.R.H+2*trayPad, core.DarkGlass, 20, n)
	p := at(glass.R.W, glass.R.H, over)
	r := core.Rect{X: p.X, Y: p.Y, W: glass.R.W, H: glass.R.H + over}
	if up {
		r.Y, glass.R.Y = r.Y-over, over
	}
	return core.Surface{ID: core.PanelTray, R: r, From: from, Order: overPanels, Root: box("others/panel", 0, 0, 0, 0, core.None, 0, glass)}
}

// others are the icons other programs have in Windows' notification area, bare as there, and under a thin line the way to
// Windows' own taskbar, which has whatever is missing here. The one pointed at says its name in a tip. A tip that finds no room between
// the icons goes past the end: over them (up) or below all; over is how far any of them can reach. top gives the screen's row
// that this begins at, by its height.
func (b *builder) others(limit float64, back, up bool, top func(h float64) float64) (n *core.Node, over float64) {
	const row = "Windows taskbar"
	count := min(len(b.st.Tray), 2*maxRows)
	per := min(trayPer, max(1, count))
	rows := (count + per - 1) / per
	w := math.Max(float64(per)*(trayHit+trayGap)-trayGap, 6+math.Ceil(textW(row, 12, false))+10+14+4)
	why := clean(b.st.TrayWhy, 300)

	n = box("others", 0, 0, w, 0, core.None, 0)
	y := 0.0
	if back {
		k := round("others/back", "chevron_left", -8, 0, 18)
		k.Toggle = core.PanelTray
		n.Kids, y = append(n.Kids, k), touch+4
	}
	const foot = 6 + 1 + 3 + touch // the line and the row under the icons

	name := func(it *core.TrayItem) string {
		s := clean(it.Name, 120)
		if s == "" {
			s = "A program without a name"
		}
		return s
	}
	tipOf := func(it *core.TrayItem) string {
		if it.CanMenu {
			return name(it)
		}
		return name(it) + " · Its menu is in the Windows taskbar"
	}
	var icons, tip *core.Node // tip is outside the list, icons its box
	if count == 0 {
		if why == "" {
			why = "No icons to show"
		}
		w = trayPer*(trayHit+trayGap) - trayGap
		t := para("others/why", why, w-8, 12, 8, soft)
		t.R.X, t.R.Y = 4, y+4
		n.Kids, y = append(n.Kids, t), t.R.Y+t.R.H+4
		why = "" // it is said
	} else {
		c := &column{y: float64(rows)*(trayHit+trayGap) - trayGap}
		hot := -1
		for i := range count {
			it := &b.st.Tray[i]
			id := b.key("tray:", it.ID)
			k := box(id, float64(i%per)*(trayHit+trayGap), float64(i/per)*(trayHit+trayGap), trayHit, trayHit, core.None, 9)
			if b.over(id) {
				hot = i
			}
			const at, size = (trayHit - 20) / 2, 20
			pic := tile(id+"/t", "", name(it), it.Icon, at, at, size)
			if it.Icon != nil { // it has its own shape
				pic.Radius = 0
			}
			k.Kids = append(k.Kids, pic)
			k.Click = act("tray", it.ID)
			c.kids = append(c.kids, k)
			if i/per == rows-1 { // its tip goes over it: into the free room, and past the glass's edge if that is too little
				h, free := b.nameTip(tipOf(it), 0, w).R.H+4, y+k.R.Y
				if up {
					over = math.Max(over, h-free)
				} else if h > free+trayPad {
					over = math.Max(over, h)
				}
			}
		}
		most := float64(trayRows)*(trayHit+trayGap) + trayHit/2.0 // half of one more shows that they go on
		icons = list("others/all", c, w, peek(c, math.Max(touch, math.Min(most, limit-y-foot))), 0)
		icons.R.Y = y
		y += icons.R.H
		if hot >= 0 {
			k := c.kids[hot]
			k.Mat, k.Color = core.Solid, under // only now: it must not move where the list is cut off
			t := b.nameTip(tipOf(&b.st.Tray[hot]), k.R.X+trayHit/2, w)
			above := hot/per == rows-1
			if icons.Scroll { // only the pointer knows how far it is wound down
				above = above || b.ui.Pointer.Y-top(y+foot)-icons.R.Y > icons.R.H/2
			}
			switch {
			case hot/per == rows-1 && !up && t.R.H+4 > k.R.Y+icons.R.Y+trayPad:
				t.R.Y, tip = y+foot+4+trayPad, t
			case above:
				t.R.Y = k.R.Y - 4 - t.R.H
			default:
				t.R.Y = k.R.Y + trayHit + 4
			}
			if tip == nil && icons.Scroll {
				icons.Kids = append(icons.Kids, t)
			} else if tip == nil {
				t.R.Y, tip = t.R.Y+icons.R.Y, t
			}
		}
		n.Kids = append(n.Kids, icons)
	}

	line := divider("others/line", 0, y+6, w, 1)
	line.Color = under
	t := text("others/bar/t", row, 6, 0, w-6-14-4, 12, 0, soft)
	t.R.H = touch
	bar := box("others/bar", 0, y+6+1+3, w, touch, core.None, 9, t, icon("others/bar/i", "chevron_right", w-4-14, 11, 14, soft))
	bar.Click, bar.Peek = act("peekTaskbar", ""), true
	if b.over(bar.ID) {
		bar.Mat, bar.Color = core.Solid, under
	}
	n.Kids, n.R.W, n.R.H = append(n.Kids, line, bar), w, y+foot
	if why != "" { // why some are missing
		t := b.nameTip(why, w/2, w)
		if up || rows > 1 {
			t.R.Y = bar.R.Y - 4 - t.R.H
			if up {
				over = math.Max(over, -t.R.Y)
			}
		} else {
			t.R.Y = n.R.H + 4 + trayPad
			over = math.Max(over, t.R.H+4)
		}
		if b.over(bar.ID) {
			tip = t
		}
	}
	if over > 0 && !up {
		over += trayPad
	}
	return with(n, tip), over
}

// nameTip is the small dark tip of an icon in a panel w wide: mid is its middle. A long one gets more lines.
func (b *builder) nameTip(say string, mid, w float64) *core.Node {
	tw := math.Min(w, math.Ceil(textW(say, 11, false))+18)
	t := para("tip/t", say, tw-18, 11, 5, 0)
	t.R.X, t.R.Y = 9, 4
	return flat("tip", clamp(mid-tw/2, 0, w-tw), 0, tw, t.R.H+8, 9, 0xF5050508, t)
}
