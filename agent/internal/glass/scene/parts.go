// SPDX-License-Identifier: GPL-3.0-or-later

package scene

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"orbit/internal/glass/core"
)

// The parts all styles are made of. Sizes and colours are those of the approved mockups.

const (
	lineH = 1.25 // line height, in font sizes
	touch = 36   // no click target is smaller

	// How white the quieter texts are.
	soft  uint32 = 0xE0FFFFFF // 88 %
	hint  uint32 = 0xC7FFFFFF // 78 %
	small uint32 = 0xB8FFFFFF // 72 %
	head  uint32 = 0xA8FFFFFF // 66 %

	dark     uint32 = 0xFF101014 // on what is switched on
	darkSoft uint32 = 0xB8101014

	faint  uint32 = 0x2EFFFFFF // 18 %: round buttons and pills
	hair   uint32 = 0x4DFFFFFF // 30 %: dividers
	picked uint32 = 0x38FFFFFF // the keyboard's selection
	lit    uint32 = 0x1CFFFFFF // a row under the pointer
	under  uint32 = 0x29FFFFFF // 16 %: an icon under the pointer that has nothing behind it else

	tileFill uint32 = 0x17FFFFFF // 9 %: a big switch, a row, a pill: calm, without an outline
	ringOff  uint32 = 0x24FFFFFF // 14 %: the round behind a big switch's icon
	ringOn   uint32 = 0xFF3B82F6 // the same when it is on, the only thing about a switch that changes its colour

	blue  uint32 = 0xFF0A84FF
	red   uint32 = 0xFFE0281E // a shade darker than the mockup's, so that the white number on it reads
	green uint32 = 0xFF34D399
	warm  uint32 = 0xFFFFB340 // someone asks for attention
)

func box(id string, x, y, w, h float64, mat core.Mat, radius float64, kids ...*core.Node) *core.Node {
	return &core.Node{ID: id, R: core.Rect{X: x, Y: y, W: w, H: h}, Mat: mat, Radius: radius, Kids: kids}
}

func flat(id string, x, y, w, h, radius float64, color uint32, kids ...*core.Node) *core.Node {
	n := box(id, x, y, w, h, core.Solid, radius, kids...)
	n.Color = color
	return n
}

func text(id, s string, x, y, w, size, weight float64, color uint32) *core.Node {
	return &core.Node{ID: id, Kind: core.Text, R: core.Rect{X: x, Y: y, W: math.Max(0, w), H: size * lineH},
		Text: s, Size: size, Weight: weight, Color: color}
}

func icon(id, name string, x, y, size float64, color uint32) *core.Node {
	return &core.Node{ID: id, Kind: core.Icon, R: core.Rect{X: x, Y: y, W: size, H: size}, Icon: name, Size: size, Color: color}
}

func aligned(n *core.Node, a core.Align) *core.Node { n.Align = a; return n }

func act(kind, id string) *core.Action { return &core.Action{Kind: kind, ID: id} }

// column stacks nodes with a gap.
type column struct {
	x, y, gap float64
	kids      []*core.Node
}

func (c *column) add(n *core.Node) {
	if n == nil {
		return
	}
	if len(c.kids) > 0 {
		c.y += c.gap
	}
	n.R.X, n.R.Y = c.x, c.y
	c.y += n.R.H
	c.kids = append(c.kids, n)
}

// list is a box for a column: as high as what is in it, or, over the limit, a scrolling one. around is room on all
// sides for what reaches over the edges of the items; the box starts that much further up and left.
func list(id string, c *column, w, limit, around float64) *core.Node {
	n := box(id, 0, 0, w, math.Min(c.y, limit), core.None, 0, c.kids...)
	if c.y <= limit {
		return n
	}
	n.Scroll = true
	if around > 0 {
		for _, k := range c.kids {
			k.R.X += around
			k.R.Y += around
		}
		n.R = core.Rect{X: -around, Y: -around, W: w + 2*around, H: limit + 2*around}
	}
	return n
}

// peek is where a list that is too high is best cut off: through the middle of a row, so that it shows that there is
// more below. It gives away at most 60 px of limit.
func peek(c *column, limit float64) float64 {
	if c.y <= limit {
		return limit
	}
	const (
		shown, hidden = 14, 10 // of the row that is cut
		most          = 60
	)
	var rows [][2]float64
	var walk func(n *core.Node, y float64)
	walk = func(n *core.Node, y float64) {
		if y > limit || y+n.R.H < limit-most || n.ID == "tip" { // a tip that comes moves nothing
			return
		}
		if n.Kind == core.Box && n.Mat == core.None && !n.Scroll && len(n.Kids) > 0 {
			for _, k := range n.Kids {
				walk(k, y+k.R.Y)
			}
			return
		}
		rows = append(rows, [2]float64{y, y + n.R.H})
	}
	for _, k := range c.kids {
		walk(k, k.R.Y)
	}
	for at := limit; at > limit-most && at > touch; at-- {
		for _, r := range rows {
			if at-r[0] >= shown && r[1]-at >= hidden {
				return at
			}
		}
	}
	return limit
}

// para is a text of at most limit lines, as high as it needs to be.
func para(id, s string, w, size float64, limit int, color uint32) *core.Node {
	t := text(id, s, 0, 0, w, size, 0, color)
	if lines := linesOf(s, size, w, limit); lines > 1 {
		t.Lines, t.R.H = lines, float64(lines)*size*lineH
	}
	return t
}

// stack puts nodes under each other in one box, with a gap.
func stack(id string, w, gap float64, all ...*core.Node) *core.Node {
	c := &column{gap: gap}
	for _, n := range all {
		c.add(n)
	}
	return box(id, 0, 0, w, c.y, core.None, 0, c.kids...)
}

// round is a button with nothing but an icon: glyph px of it in a target of 36.
func round(id, glyph string, x, y, size float64) *core.Node {
	return box(id, x, y, touch, touch, core.None, 0, icon(id+"/i", glyph, (touch-size)/2, (touch-size)/2, size, 0))
}

// ---- apps ----------------------------------------------------------------------------------------------

type look struct {
	icon   string
	c1, c2 uint32
}

// looks are drawn tiles, for the demo and for what Orbithread itself sends.
var looks = map[string]look{
	"files":  {"folder", 0xFFFFC65C, 0xFFF08A1C},
	"web":    {"globe", 0xFF5AA9FF, 0xFF2563EB},
	"term":   {"terminal", 0xFF3D3D48, 0xFF141418},
	"code":   {"code", 0xFF8492FF, 0xFF4338CA},
	"music":  {"music", 0xFF4ADE80, 0xFF15933F},
	"chat":   {"chat", 0xFFC68BFF, 0xFF7C3AED},
	"mail":   {"mail", 0xFF67D3FF, 0xFF0284C7},
	"notes":  {"note", 0xFFFDE047, 0xFFE0A106},
	"photos": {"image", 0xFFFB7185, 0xFFE11D48},
	"cal":    {"cal", 0xFFFF8A80, 0xFFE5484D},
	"set":    {"gear", 0xFFA8A8B3, 0xFF52525B},
	"orbit":  {"orbit", 0xFF34343C, 0xFF09090B},
}

// tile is an app's icon: its picture, a drawn tile, or its first letter on a dark one.
func tile(id, app, name string, img *core.Image, x, y, size float64) *core.Node {
	r := math.Round(size * 0.28)
	if img != nil {
		return &core.Node{ID: id, Kind: core.Picture, R: core.Rect{X: x, Y: y, W: size, H: size}, Radius: r, Img: img}
	}
	l, ok := looks[app]
	if !ok {
		l = looks["term"]
	}
	n := box(id, x, y, size, size, core.Solid, r)
	n.Color, n.Color2 = l.c1, l.c2
	if ok {
		g := math.Round(size * 0.54)
		k := icon(id+"/i", l.icon, (size-g)/2, (size-g)/2, g, 0)
		k.Weight = 2
		n.Kids = []*core.Node{k}
		return n
	}
	letter, _ := utf8.DecodeRuneInString(clean(name, 8))
	if letter == utf8.RuneError {
		letter = '?'
	}
	t := aligned(text(id+"/l", string(unicode.ToUpper(letter)), 0, 0, size, math.Round(size*0.45), 600, 0), core.Center)
	t.R.H = size
	n.Kids = []*core.Node{t}
	return n
}

func (b *builder) appTile(id string, a *core.App, x, y, size float64) *core.Node {
	return tile(id, a.ID, a.Name, a.Icon, x, y, size)
}

// tabIcon is how large an app's icon is in style B's tab; what is on its corners is smaller there too.
const tabIcon = 26

// badge is the red number at the top right of a thing w wide.
func badge(id string, count int, w float64) *core.Node {
	if count <= 0 {
		return nil
	}
	s := "99+"
	if count < 100 {
		s = strconv.Itoa(count)
	}
	size, high, pad := 10.0, 17.0, 7.0
	if w == tabIcon { // beside the number of Win there is only room for one digit
		if size, high, pad = 9, 14, 4; count > 9 {
			s = "9+"
		}
	}
	bw := math.Max(high, math.Round(textW(s, size, true)+pad))
	t := aligned(text(id+"/n", s, 0, 0, bw, size, 600, 0), core.Center)
	t.R.H = high
	return flat(id, w+4-bw, -4, bw, high, math.Ceil(high/2), red, t)
}

func with(n *core.Node, kids ...*core.Node) *core.Node {
	for _, k := range kids {
		if k != nil {
			n.Kids = append(n.Kids, k)
		}
	}
	return n
}

const (
	noMark = iota
	markBelow
	markLeft
)

// slot is the place of one app in a row: its target, the icon in the middle of that, and the gap to the next. side is the space
// between the row's line and the target.
type slot struct{ w, h, size, gap, side float64 }

func square(size float64) slot { return slot{w: size, h: size, size: size} }

// appIcon is an app in a dock: a click opens it, switches to it or puts it away. num is its number while Win is held.
func (b *builder) appIcon(kind string, a *core.App, x, y float64, c slot, mark, num int) *core.Node {
	id, size := b.key(kind, a.ID), c.size
	n := box(id, x, y, c.w, c.h, core.None, 0)
	dx, dy := (c.w-size)/2, (c.h-size)/2
	put := func(k *core.Node) {
		if k != nil {
			k.R.X, k.R.Y = k.R.X+dx, k.R.Y+dy
			n.Kids = append(n.Kids, k)
		}
	}
	n.Click = act("app", a.ID)
	if n.Lift = size > tabIcon; !n.Lift && b.over(id) { // at the screen's edge one that rises would be cut off
		put(flat(id+"/hot", -4, -4, size+8, size+8, 9, under))
	}
	put(b.appTile(id+"/t", a, 0, 0, size))
	put(badge(id+"/b", a.Badge, size))
	put(number(id+"/num", num, size))
	if mark == noMark {
		put(flashDot(id+"/m", a.Flash && !a.Active, size-9, size-9))
		return n
	}
	if a.Running || a.Active || a.Flash {
		long, active, high, off := 4.0, 14.0, 4.0, 3.0
		if size <= tabIcon {
			active, high, off = 12, 3, 2
		}
		m := &core.Node{ID: id + "/m", Kind: core.Fill, Radius: 2, Color: 0xD9FFFFFF}
		if a.Active {
			long, m.Color = active, 0
		} else if a.Flash { // the longest of them, so that not only its colour says it
			long, m.Color = 24, warm
		}
		if mark == markBelow {
			m.R = core.Rect{X: (size - long) / 2, Y: size + off, W: long, H: high}
		} else {
			m.R = core.Rect{X: -8, Y: (size - long) / 2, W: high, H: long}
		}
		put(m)
	}
	return n
}

// number is the small clear badge with the digit that starts an app together with Win: 1 to 9, and 0 for the tenth.
func number(id string, n int, icon float64) *core.Node {
	if n < 1 || n > 10 {
		return nil
	}
	size, high := 11.0, 16.0
	if icon <= tabIcon {
		size, high = 10, 14
	}
	t := aligned(text(id+"/n", strconv.Itoa(n%10), 0, 0, high, size, 700, dark), core.Center)
	t.R.H = high
	return flat(id, -2, -4, high, high, 5, 0xF2FFFFFF, t)
}

// numberOf is the number an app has in the dock, for where the apps stand in another order.
func (b *builder) numberOf(id string) int {
	if !b.ui.Numbers {
		return 0
	}
	for i, a := range b.docked() {
		if i == 10 {
			break
		}
		if a.ID == id {
			return i + 1
		}
	}
	return 0
}

// flashDot is the mark of an app that asks for attention where there is no line under the icons.
func flashDot(id string, on bool, x, y float64) *core.Node {
	if !on {
		return nil
	}
	return flat(id, x, y, 10, 10, 5, 0xFF141418, &core.Node{ID: id + "/d", Kind: core.Fill, R: core.Rect{X: 1, Y: 1, W: 8, H: 8}, Radius: 4, Color: warm})
}

// flashing says whether an app asks for attention; nobody hears of it in Focus.
func (b *builder) flashing() bool {
	if b.st.Quiet {
		return false
	}
	for i := range b.st.Apps {
		if a := &b.st.Apps[i]; a.Flash && !a.Active {
			return true
		}
	}
	return false
}

// fit says how n icons go into a dock's room: the place of each, and how many are shown when there are too many (then the last
// place is for the overflow entry).
func fit(n int, room float64) (c slot, shown int) {
	for size := 44.0; size >= touch; size-- {
		c = square(size)
		c.gap, c.side = 6+math.Round((size-touch)/2), (44-size)/2
		if float64(n)*(size+c.gap)-c.gap <= room {
			return c, n
		}
	}
	return c, fewer(n, room, c)
}

// tabFit is the same for style B's tab, where the targets touch each other and are as high as the tab.
func tabFit(n int, room float64) (c slot, shown int) {
	c = slot{w: touch, h: tabHigh, size: tabIcon}
	if float64(n)*touch <= room {
		return c, n
	}
	return c, fewer(n, room, c)
}

func fewer(n int, room float64, c slot) int {
	return max(0, min(n, int((room+c.gap)/(c.w+c.gap)))-1)
}

// row lays apps along a dock, a rail or a tab from at on; a click on the overflow entry opens the launcher, which has all.
// lead is the space beside them. c and shown are fit's.
func (b *builder) row(kind string, apps []core.App, at, lead float64, c slot, shown int, upright bool) (kids []*core.Node, length float64) {
	if len(apps) == 0 {
		return nil, 0
	}
	mark, step := markBelow, c.w+c.gap
	if upright {
		mark = markLeft
	}
	place := func(i int) (x, y float64) {
		if upright {
			return lead + c.side, at + float64(i)*step
		}
		return at + float64(i)*step, lead + c.side
	}
	order := make([]int, shown)
	for i := range order {
		order[i] = i
	}
	if shown > 0 && shown < len(apps) { // the app in front is never the one left out
		for i := shown; i < len(apps); i++ {
			if apps[i].Active {
				order[shown-1] = i
			}
		}
	}
	for i, j := range order {
		x, y := place(i)
		num := 0
		if b.ui.Numbers {
			num = j + 1 // its place among all of them: that is what the key counts
		}
		n := b.appIcon(kind, &apps[j], x, y, c, mark, num)
		n.Fly = apps[j].ID
		kids = append(kids, n)
	}
	if rest := len(apps) - shown; rest > 0 {
		x, y := place(shown)
		t := aligned(text("more/n", "+"+strconv.Itoa(rest), 0, 0, c.size, math.Min(12, c.size*0.4), 600, 0), core.Center)
		t.R.H = c.size
		n := box("more", x, y, c.size, c.size, core.Cell, math.Round(c.size*0.28), t)
		if c.w > c.size { // the target around what is drawn
			n.ID, n.R = "more/o", core.Rect{X: (c.w - c.size) / 2, Y: (c.h - c.size) / 2, W: c.size, H: c.size}
			n = box("more", x, y, c.w, c.h, core.None, 0, n)
		}
		n.Toggle = core.PanelLauncher
		kids = append(kids, n)
		shown++
	}
	return kids, float64(shown)*step - c.gap
}

func orb(id string, x, y, size float64, toggle string) *core.Node {
	g := math.Round(size * 0.56)
	i := icon(id+"/i", "orbit", (size-g)/2, (size-g)/2, g, 0)
	i.Weight = 2
	n := box(id, x, y, size, size, core.Orb, size/2, i)
	n.Toggle = toggle
	return n
}

func divider(id string, x, y, w, h float64) *core.Node {
	return &core.Node{ID: id, Kind: core.Fill, R: core.Rect{X: x, Y: y, W: w, H: h}, Color: hair}
}

// ---- status --------------------------------------------------------------------------------------------

func (b *builder) bell(x, y, size float64, toggle string) *core.Node {
	round := flat("bell/o", (touch-size)/2, (touch-size)/2, size, size, size/2, faint, icon("bell/i", "bell", (size-18)/2, (size-18)/2, 18, 0))
	with(round, badge("bell/b", len(b.st.Notices), size))
	n := box("bell", x-(touch-size)/2, y-(touch-size)/2, touch, touch, core.None, 0, round)
	n.Toggle = toggle
	return n
}

func (b *builder) netIcon() string {
	switch b.st.Net.Kind {
	case "wifi":
		return "wifi"
	case "ethernet":
		return "ethernet"
	case "":
		return "wifi_off"
	}
	return "globe"
}

func (b *builder) volIcon() string {
	if !b.st.Volume.OK || part(b.st.Volume.Heard()) == 0 {
		return "mute"
	}
	return "vol"
}

// battery is 25 x 12 with a filled part, red when low, green while charging.
func (b *builder) battery(id string, x, y float64) *core.Node {
	if b.st.Battery == nil {
		return nil
	}
	p := part(float64(b.st.Battery.Percent) / 100)
	fill := &core.Node{ID: id + "/f", Kind: core.Fill, R: core.Rect{X: 2, Y: 2, W: math.Max(2, math.Round(21*p)), H: 8}, Radius: 2}
	if b.st.Battery.Charging {
		fill.Color = green
	} else if p <= 0.2 {
		fill.Color = 0xFFFF6961
	}
	return flat(id, x, y, 25, 12, 4, 0x59FFFFFF, fill,
		&core.Node{ID: id + "/n", Kind: core.Fill, R: core.Rect{X: 26, Y: 4, W: 2, H: 4}, Radius: 1, Color: 0xC7FFFFFF})
}

// timeDate is the clock over the short date, right-aligned; w is how wide it wants to be.
func (b *builder) timeDate(id string, x, h, size float64) (n *core.Node, w float64) {
	w = math.Ceil(math.Max(textW(b.clock(), size, true), textW(b.shortDate(), 11, false)))
	th, dh := size*1.15, 11*1.15
	n = box(id, x, (h-touch)/2, w, touch, core.None, 0)
	top := (touch - th - dh) / 2
	t := aligned(text(id+"/t", b.clock(), 0, top, w, size, 600, 0), core.Right)
	d := aligned(text(id+"/d", b.shortDate(), 0, top+th, w, 11, 0, soft), core.Right)
	t.R.H, d.R.H = th, dh
	n.Kids = []*core.Node{t, d}
	return n, w
}

// ---- media ---------------------------------------------------------------------------------------------

func (b *builder) art(id string, x, y, size, radius float64) *core.Node {
	return &core.Node{ID: id, Kind: core.Picture, R: core.Rect{X: x, Y: y, W: size, H: size}, Radius: radius,
		Img: b.st.Media.Art, Color: 0xFFFF9A5C, Color2: 0xFF5B27C4}
}

// media is the row with the cover, what plays, how far it is, and the buttons. nil when nothing plays. Without a colour nothing
// is behind it.
func (b *builder) media(id string, w, cover, pad float64, color uint32) *core.Node {
	m := b.st.Media
	if m == nil {
		return nil
	}
	h := cover + 2*pad
	n := box(id, 0, 0, w, h, core.None, 0, b.art(id+"/art", pad, pad, cover, math.Round(cover*0.27)))
	if color != 0 {
		n.Mat, n.Radius, n.Color = core.Solid, tileRound, color
	}
	mid, end := h/2, w-pad
	button := func(name, glyph string, cx, size float64) {
		k := box(id+"/"+name, cx-touch/2, mid-touch/2, touch, touch, core.None, 0,
			icon(id+"/"+name+"/i", glyph, (touch-size)/2, (touch-size)/2, size, 0))
		k.Click = act("media", name)
		n.Kids = append(n.Kids, k)
	}
	play := "play"
	if m.Playing {
		play = "pause"
	}
	button("prev", "prev", end-87, 18)
	button("toggle", play, end-51, 22)
	button("next", "next", end-15, 18)

	x := pad + cover + 12
	tw := end - 87 - touch/2 - 4 - x
	top := mid - 17.5
	if m.DurMs > 0 {
		top = mid - 22.9
	}
	title := clean(m.Title, 200)
	if title == "" {
		title = "Unknown title"
	}
	n.Kids = append(n.Kids, text(id+"/t", title, x, top, tw, 14, 600, 0), text(id+"/s", mediaLine(m), x, top+18, tw, 12, 0, small))
	if m.DurMs > 0 {
		pos := m.PosMs
		if m.Playing && !m.At.IsZero() {
			pos += b.st.Now.Sub(m.At).Milliseconds()
			// The bar only needs a new frame when it grows by a pixel.
			step := time.Duration(float64(m.DurMs)/math.Max(1, tw)) * time.Millisecond
			b.next(b.st.Now.Add(max(step, time.Second)))
		}
		done := &core.Node{ID: id + "/p/f", Kind: core.Fill, Radius: 2,
			R: core.Rect{W: math.Round(tw * part(float64(pos)/float64(m.DurMs))), H: 4}}
		n.Kids = append(n.Kids, flat(id+"/p", x, top+41.8, math.Max(0, tw), 4, 2, 0x38FFFFFF, done))
	}
	return n
}

func mediaLine(m *core.Media) string {
	var on string
	if m.Device != "" {
		if on = "playing on "; !m.Playing {
			on = "paused on "
		}
		on += clean(m.Device, 60)
	} else if !m.Playing {
		on = "paused"
	}
	who := clean(m.Artist, 120)
	if who == "" {
		return upper(on)
	}
	if on == "" {
		return who
	}
	return who + " · " + on
}

func upper(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// ---- switches ------------------------------------------------------------------------------------------

var (
	bigSwitches   = []string{"wifi", "bluetooth", "focus", "coding"}
	smallSwitches = []string{"airplane", "night", "energy", "hotspot", "project", "cast", "accessibility", "shot", "mic", "lock"}
	switchIcons   = map[string]string{"wifi": "wifi", "bluetooth": "bt", "focus": "moon", "coding": "code", "airplane": "plane",
		"night": "night", "energy": "energy", "hotspot": "hotspot", "project": "project", "cast": "cast", "accessibility": "accessibility",
		"shot": "shot", "mic": "mic", "lock": "lock"}
	switchNames = map[string]string{"wifi": "Wi-Fi", "bluetooth": "Bluetooth", "focus": "Focus", "coding": "Coding mode", "airplane": "Airplane mode",
		"night": "Night light", "energy": "Energy saver", "hotspot": "Hotspot", "project": "Project", "cast": "Cast", "accessibility": "Accessibility",
		"shot": "Screenshot", "mic": "Mute microphone", "lock": "Lock"}
)

// shown is the switch a tile shows. One that nobody told about keeps its place and says so: a tile that is simply not
// there looks like a mistake, and nobody learns why.
func (b *builder) shown(id string) *core.Switch {
	if s := b.switchOf(id); s != nil {
		return s
	}
	return &core.Switch{ID: id, Label: switchNames[id], Missing: true, Line: "Windows has not told yet"}
}

func switchIcon(s *core.Switch) string {
	if core.HasIcon(s.Icon) {
		return s.Icon
	}
	if i := switchIcons[s.ID]; i != "" {
		return i
	}
	return "other"
}

func switchLine(s *core.Switch) string {
	switch {
	case s.Missing && s.Line == "":
		return "Not on this PC"
	case s.Busy && !s.Missing: // before its line, which still has what it was
		return "One moment"
	case s.Line != "":
		return clean(s.Line, 120)
	case s.Opens:
		return "Windows settings"
	case s.On:
		return "On"
	}
	return "Off"
}

func press(n *core.Node, s *core.Switch) {
	if s.Missing { // it can be pointed at, for the reason
		n.Tip = true
		return
	}
	n.Click = act("switch", s.ID)
	if !s.On || s.Opens {
		n.Click.Value = 1
	}
	if s.Busy {
		n.Opacity = 0.8
	}
}

// state is the size of the names of the smaller switches and of every line that says how a switch is: smaller than this it tires the eye.
const state = 11.5

// brief are names that fit on one line below a switch's round, in every panel. Its tip has the whole name.
var brief = map[string]string{"airplane": "Airplane", "energy": "Energy", "hotspot": "Hotspot", "mic": "Mute mic"}

// briefer are for a panel so narrow that the switch's own name doesn't fit either.
var briefer = map[string]string{"night": "Night", "accessibility": "Access", "shot": "Snip"}

// shortName is what stands below the round of a smaller switch in a place w wide, on one line.
func shortName(s *core.Switch, w float64) string {
	if n := brief[s.ID]; n != "" {
		return n
	}
	name := clean(s.Label, 40)
	if n := briefer[s.ID]; n != "" && textW(name, state, false) > w {
		return n
	}
	return name
}

// tileHigh is a big switch, and tileRound its corners and those of every calm row.
const tileHigh, tileRound = 60, 17

// ring is the round behind a switch's icon: the only part of a switch that says by its colour that it is on.
func ring(id string, s *core.Switch, x, y, size, glyph float64, off uint32) *core.Node {
	color := uint32(0)
	if s.Missing {
		off, color = 0x0FFFFFFF, 0x80FFFFFF
	} else if s.On {
		off = ringOn
	}
	return flat(id+"/o", x, y, size, size, size/2, off, icon(id+"/i", switchIcon(s), (size-glyph)/2, (size-glyph)/2, glyph, color))
}

// switchTile is a big switch: icon, name and state.
func (b *builder) switchTile(s *core.Switch, x, y, w float64) *core.Node {
	id := b.key("sw:", s.ID)
	n := flat(id, x, y, w, tileHigh, tileRound, tileFill)
	name := uint32(0)
	if s.Missing {
		name = small
	}
	pad, circle, glyph, from := 12.0, 36.0, 19.0, 58.0
	if w < 150 { // a narrow panel: the name needs the room more than the round does
		pad, circle, glyph, from = 8, 28, 17, 41
	}
	tw := w - from - 12
	page := s.Page != "" && !s.Missing
	if page {
		tw = w - from - pageWide
	} else if s.Opens && !s.Missing {
		tw -= 14
		n.Kids = append(n.Kids, icon(id+"/go", "chevron_right", w-24, 23, 14, small))
	}
	n.Kids = append(n.Kids, ring(id, s, pad, (tileHigh-circle)/2, circle, glyph, ringOff),
		text(id+"/t", clean(s.Label, 60), from, 13.8, tw, 13, 600, name), text(id+"/s", switchLine(s), from, 31, tw, state, 0, hint))
	press(n, s)
	if page {
		n.Kids = append(n.Kids, pageTarget(id+"/page", s.Page, w-pageWide, pageWide, tileHigh, small))
	}
	return n
}

// pageWide is how wide the part of a tile is that opens its page.
const pageWide = 38

func pageTarget(id, page string, x, w, h float64, color uint32) *core.Node {
	n := box(id, x, 0, w, h, core.None, 0, icon(id+"/i", "chevron_right", (w-16)/2, (h-16)/2, 16, color))
	n.Click = act("page", page)
	return n
}

// tiles are the four big switches, two in a row.
func (b *builder) tiles(w float64) *core.Node {
	const gap = 8
	each := (w - gap) / 2
	n := box("tiles", 0, 0, w, 2*tileHigh+gap, core.None, 0)
	var tip *core.Node
	for i, id := range bigSwitches {
		s := b.shown(id)
		k := b.switchTile(s, float64(i%2)*(each+gap), float64(i/2)*(tileHigh+gap), each)
		if s.Missing && b.over(k.ID) { // the tile may cut its reason off
			y := k.R.Y
			if i < 2 { // below it: over it is the edge of the panel
				y = tileHigh + 5 + 31
			}
			tip = b.tip(s, k.R.X+each/2, y, w)
		}
		n.Kids = append(n.Kids, k)
	}
	return with(n, tip)
}

// smallTiles are the smaller switches, five in a row: a round each, with its name on one line below. The arrow at its corner says that Windows'
// own page opens. The reasons of those that are missing on this PC stand below.
func (b *builder) smallTiles(w float64) *core.Node {
	const per, gap, beside, circle, high = 5, 4, 2, 46, 46 + 4 + 27
	n := box("switches", 0, 0, w, 2*high+gap, core.None, 0)
	each := (w - (per-1)*beside) / per
	var why []string
	var tip *core.Node
	for i, sid := range smallSwitches {
		s := b.shown(sid)
		id := b.key("sw:", s.ID)
		x, y := float64(i%per)*(each+beside), float64(i/per)*(high+gap)
		k := box(id, x, y, each, high, core.None, 0, ring(id, s, (each-circle)/2, 0, circle, 20, 0x1AFFFFFF))
		name := soft
		if s.Missing {
			name = small
			why = append(why, clean(s.Label, 40)+": "+switchLine(s))
		} else if s.Opens { // beside the round, where that leaves the corner free
			k.Kids = append(k.Kids, icon(id+"/go", "chevron_right", math.Min(each-11, each/2+18), 0, 11, soft))
		}
		t := aligned(text(id+"/t", shortName(s, each), 0, circle+4, each, state, 0, name), core.Center)
		k.Kids = append(k.Kids, t)
		press(k, s)
		if b.over(id) {
			tip = b.tip(s, x+each/2, y, w)
		}
		n.Kids = append(n.Kids, k)
	}
	if len(why) > 0 {
		b.why(n, why, w)
	}
	return with(n, tip)
}

// why puts the reasons of missing switches below their box and makes it that much higher.
func (b *builder) why(n *core.Node, why []string, w float64) {
	t := para(n.ID+"/why", strings.Join(why, " · "), w-8, state, 4, small)
	t.R.X, t.R.Y = 4, n.R.H+6
	n.Kids, n.R.H = append(n.Kids, t), t.R.Y+t.R.H
}

// tip says a switch's name and state over it: mid is its middle, y its top.
func (b *builder) tip(s *core.Switch, mid, y, w float64) *core.Node {
	say := clean(s.Label, 40) + " · " + switchLine(s)
	tw := math.Min(w, math.Ceil(textW(say, 12, false))+20)
	t := aligned(text("tip/t", say, 10, 0, tw-20, 12, 0, 0), core.Center)
	t.R.H = 26
	return flat("tip", clamp(mid-tw/2, 0, w-tw), y-31, tw, 26, 13, 0xF51E1F2B, t)
}

// pills are the big switches where there is only room for one row: with their names if these fit, else the icons. The
// reasons of missing ones stand below.
func (b *builder) pills(w float64) *core.Node {
	const h, gap, pad, circle, beside = 40, 10, 6, 28, 7
	var why []string
	var need [4]float64
	sum := gap * float64(len(bigSwitches)-1)
	for i, id := range bigSwitches {
		s := b.shown(id)
		need[i] = pad + circle + beside + math.Ceil(textW(clean(s.Label, 40), 12, true)) + 2*pad
		if s.Page != "" && !s.Missing {
			need[i] += touch - 2*pad
		}
		sum += need[i]
	}
	named := sum <= w
	n := box("pills", 0, 0, w, h, core.None, 0)
	spare := (w - sum) / float64(len(bigSwitches))
	each := (w - gap*float64(len(bigSwitches)-1)) / float64(len(bigSwitches))
	x := 0.0
	var tip *core.Node
	for i, sid := range bigSwitches {
		s := b.shown(sid)
		id := b.key("sw:", s.ID)
		color := uint32(0)
		if s.Missing {
			color = small
			why = append(why, clean(s.Label, 40)+": "+switchLine(s))
		}
		pw := each
		if named {
			pw = need[i] + spare
		}
		k := flat(id, x, 0, pw, h, h/2, tileFill)
		in := pw // what the switch itself has of it
		if s.Page != "" && !s.Missing && pw >= 2*touch {
			in -= touch
			k.Kids = append(k.Kids, pageTarget(id+"/page", s.Page, in, touch, h, small))
		}
		if named {
			label := clean(s.Label, 40)
			t := text(id+"/t", label, pad+circle+beside, 0, math.Ceil(textW(label, 12, true)), 12, 600, color)
			t.R.H = h
			k.Kids = append(k.Kids, ring(id, s, pad, pad, circle, 17, ringOff), t)
		} else {
			k.Kids = append(k.Kids, ring(id, s, (in-circle)/2, pad, circle, 17, ringOff))
		}
		press(k, s)
		if b.over(id) {
			tip = b.tip(s, x+pw/2, 0, w)
		}
		x += pw + gap
		n.Kids = append(n.Kids, k)
	}
	if len(why) > 0 {
		b.why(n, why, w)
	}
	return with(n, tip)
}

// slider sets a level and says it in numbers, or that it is muted. Without a level it says so. Only the track takes the pointer: its place
// across that is the value.
func (b *builder) slider(which, glyph string, l core.Level, none string, w float64) *core.Node {
	const from, says, knob, thin = 34, 46, 14, 5
	id := "sl:" + which
	n := box(id+"/row", 0, 0, w, touch, core.None, 0)
	if !l.OK {
		t := text(id+"/no", none, from, 0, w-from-4, 12, 0, small)
		t.R.H = touch
		return with(n, icon(id+"/i", glyph, 6, 9, 18, 0x80FFFFFF), t)
	}
	level := part(l.Heard())
	say := strconv.Itoa(int(math.Round(100 * level)))
	if l.Muted {
		say = "Muted"
	}
	long := math.Max(0, w-from-says)
	fill := math.Round(long * level)
	track := box(id, from, 0, long, touch, core.None, 0,
		&core.Node{ID: id + "/o", Kind: core.Fill, R: core.Rect{Y: (touch - thin) / 2.0, W: long, H: thin}, Radius: thin / 2.0, Color: under},
		&core.Node{ID: id + "/f", Kind: core.Fill, R: core.Rect{Y: (touch - thin) / 2.0, W: fill, H: thin}, Radius: thin / 2.0, Color: ringOn},
		&core.Node{ID: id + "/k", Kind: core.Fill, R: core.Rect{X: fill - knob/2, Y: (touch - knob) / 2, W: knob, H: knob}, Radius: knob / 2})
	track.Drag = which
	t := aligned(text(id+"/v", say, w-says+8, 0, says-10, 12, 0, 0), core.Right)
	t.R.H = touch
	return with(n, icon(id+"/i", glyph, 6, 9, 18, 0), track, t)
}

func (b *builder) brightness(w float64) *core.Node {
	return b.slider("bright", "sun", b.st.Bright, "This screen has no brightness control", w)
}

func (b *builder) volume(w float64) *core.Node {
	return b.slider("volume", b.volIcon(), b.st.Volume, "No sound output", w)
}

// levels are the two sliders, as long as each other, and beside the volume the arrow to the outputs.
func (b *builder) levels(w float64) *core.Node {
	bright, sound := b.brightness(w-touch), b.volume(w-touch)
	if !b.st.Bright.OK {
		bright = b.brightness(w) // a sentence needs the room
	}
	sound.R.Y = touch
	k := box("sound/page", w-touch, touch, touch, touch, core.None, 0, icon("sound/page/i", "chevron_right", 12, 10, 16, soft))
	k.Click = act("page", core.PageSound)
	return box("levels", 0, 0, w, 2*touch, core.None, 0, bright, sound, k)
}

// actions is the panel of quick actions, or the page that stands in their place.
func (b *builder) actions(w, limit float64) *core.Node {
	in := w - 28
	var body *core.Node
	if b.paged() {
		body = b.page(in, limit-28)
	} else {
		c := &column{gap: 10}
		c.add(b.tiles(in))
		c.add(b.smallTiles(in))
		c.add(b.levels(in))
		c.add(b.media("media", in, 52, 10, tileFill))
		body = list("actions/all", c, in, peek(c, math.Max(touch, limit-28)), 0)
	}
	body.R.X, body.R.Y = 14, 14
	return box("actions", 0, 0, w, body.R.H+28, core.Frost, 22, body)
}

// ---- notifications -------------------------------------------------------------------------------------

// maxNotices is how many are drawn; the rest are only counted.
const maxNotices = 40

// noticeRound is the radius of a notification.
const noticeRound = 24

func (b *builder) noticeTile(id string, n *core.Notice, x, y, size float64) *core.Node {
	if n.Icon != nil {
		return tile(id, "", "", n.Icon, x, y, size)
	}
	if a := b.app(n.App); a != nil {
		return b.appTile(id, a, x, y, size)
	}
	app := n.App
	if _, ok := looks[app]; !ok && n.Source == "orbit" {
		app = "orbit"
	}
	return tile(id, app, n.App, nil, x, y, size)
}

// notice is one notification with its buttons. It is a cell, never glass of its own: each piece of glass is a blur of what is behind it,
// and someone has 40 of these.
func (b *builder) notice(n *core.Notice, w float64) *core.Node {
	id := b.key("n:", n.ID)
	out := box(id, 0, 0, w, 60, core.Cell, noticeRound, b.noticeTile(id+"/t", n, 14, 12, 36))
	out.Click = act("notice", n.ID)
	tw := w - 28 - 48
	when := b.ago(n.At)
	ww := math.Ceil(textW(when, 11, false))
	title := clean(n.Title, 200)
	if title == "" {
		title = clean(n.App, 80)
	}
	out.Kids = append(out.Kids, text(id+"/h", title, 62, 12, tw-math.Max(ww, 16)-8, 13, 600, 0))
	if n.Source == "windows" && b.over(id) { // the way to put this one away takes the place of its time
		x := box(id+"/away", w-14-26, 0, touch, touch, core.None, 0,
			flat(id+"/away/o", 8, 8, 20, 20, 10, faint, icon(id+"/away/i", "close", 4, 4, 12, 0)))
		x.Click = &core.Action{Kind: "notice", ID: n.ID, Arg: "dismiss"}
		out.Kids = append(out.Kids, x)
	} else {
		out.Kids = append(out.Kids, aligned(text(id+"/w", when, 62+tw-ww, 13.5, ww, 11, 0, head), core.Right))
	}
	y := 30.25
	if say := clean(n.Text, 400); say != "" {
		lines := linesOf(say, 13, tw, 3)
		t := text(id+"/x", say, 62, y, tw, 13, 0, soft)
		t.R.H = float64(lines) * 13 * lineH
		if lines > 1 {
			t.Lines = lines
		}
		out.Kids = append(out.Kids, t)
		y += t.R.H
	}
	if kids, h := buttons(id, "noticeButton", n.ID, n.Buttons, 62, y+9, tw); h > 0 {
		out.Kids = append(out.Kids, kids...)
		y += 9 + h
	}
	out.R.H = math.Max(60, y+12)
	return out
}

// buttons flow into rows w wide; the pills are 27 high in the middle of a target that is higher.
func buttons(id, kind, of string, all []core.Button, x, y, w float64) (kids []*core.Node, h float64) {
	const high, gap, rowStep = 27, 8, touch
	at, top := 0.0, 0.0
	for i, b := range all {
		if i == 6 {
			break
		}
		label := clean(b.Label, 80)
		if label == "" {
			label = "Open"
		}
		pw := math.Min(w, math.Round(textW(label, 12, true))+26)
		if at > 0 && at+pw > w {
			at, top = 0, top+rowStep
		}
		k := id + "/b" + strconv.Itoa(i)
		back, color := faint, uint32(0)
		if b.Primary {
			back, color = 0xFFFFFFFF, 0xFF111111
		}
		t := aligned(text(k+"/t", label, 11, 0, pw-22, 12, 600, color), core.Center)
		t.R.H = high
		tap := math.Max(pw, touch)
		n := box(k, x+at, y+top-(touch-high)/2.0, tap, touch, core.None, 0,
			flat(k+"/o", (tap-pw)/2, (touch-high)/2.0, pw, high, 14, back, t))
		n.Click = &core.Action{Kind: kind, ID: of, Arg: b.ID}
		kids = append(kids, n)
		at += tap + gap
		h = top + high
	}
	return kids, h
}

// notices is the list of notifications, scrolling when it is higher than limit.
func (b *builder) notices(w, limit, gap float64) *core.Node {
	c := &column{gap: gap}
	denied := false
	if s := b.switchOf(AccessSwitch); s != nil && s.Missing {
		denied = true
		c.add(b.accessRow(s, w))
	}
	for i := range b.st.Notices {
		if i == maxNotices {
			t := aligned(text("n-more", "And "+strconv.Itoa(len(b.st.Notices)-i)+" more", 0, 0, w, 12, 0, soft), core.Center)
			t.R.H = touch
			c.add(t)
			break
		}
		c.add(b.notice(&b.st.Notices[i], w))
	}
	if len(b.st.Notices) == 0 && !denied {
		t := aligned(text("n-none/t", "No notifications", 14, 0, w-28, 13, 0, soft), core.Center)
		t.R.H = 44
		none := box("n-none", 0, 0, w, 44, core.Cell, 22, t)
		if s := b.switchOf(NoNoticesSwitch); s != nil {
			t.R.Y, t.R.H = 9, 18
			why := aligned(text("n-none/x", clean(s.Line, 200), 14, 29, w-28, 12, 0, small), core.Center)
			why.Lines, why.R.H = 2, 34
			none.R.H = 72
			with(none, why)
		}
		c.add(none)
	}
	return list("notices", c, w, limit, 0)
}

func (b *builder) accessRow(s *core.Switch, w float64) *core.Node {
	line := "Allow them in Windows settings"
	if s.Line != "" {
		line = clean(s.Line, 200)
	}
	n := box("n-access", 0, 0, w, 60, core.Cell, noticeRound,
		flat("n-access/o", 14, 12, 36, 36, 18, faint, icon("n-access/i", "bell", 9, 9, 18, 0)),
		text("n-access/h", "Windows hides its notifications", 62, 12, w-62-40, 13, 600, 0),
		text("n-access/x", line, 62, 31, w-62-40, 12, 0, soft),
		icon("n-access/go", "chevron_right", w-32, 21, 18, soft))
	n.Click = &core.Action{Kind: "switch", ID: AccessSwitch, Value: 1}
	return n
}

// clearAll is the button that takes all notifications away; its right edge is at right.
func clearAll(right, y float64, mat core.Mat) *core.Node {
	w := math.Ceil(textW("Clear all", 12, true)) + 26
	t := aligned(text("clear/t", "Clear all", 0, 0, w, 12, 600, soft), core.Center)
	t.R.H = 27
	pill := box("clear/o", 0, 4.5, w, 27, mat, 14, t)
	n := box("clear", right-w, y, w, touch, core.None, 0, pill)
	n.Click = act("clearNotices", "")
	return n
}

// looseNotices is the list where it is no part of a panel: on one dark glass behind all of it, with a button over it that clears it
// when it is long. day puts the time and the date over it, with the month folded behind them.
func (b *builder) looseNotices(w, limit float64, day bool) *core.Node {
	const gap = 10
	n := box("news", 0, 0, w, 0, core.DarkGlass, noticeRound)
	top := 0.0
	if day {
		d := b.day("news/now", w-28, true)
		d.R.X, d.R.Y = 14, 6
		n.Kids, top = append(n.Kids, d), dayHigh
		if b.ui.Calendar {
			m := b.month(w - 28)
			m.R.X, m.R.Y = 14, top
			n.Kids, top = append(n.Kids, m), top+monthHigh+10
		}
		if limit-top < 60 { // a low screen: the month has the room
			n.R.H = top
			return n
		}
	}
	if len(b.st.Notices) > 3 && limit-top >= 100 {
		n.Kids = append(n.Kids, clearAll(w-8, top+2, core.Cell))
		top += touch + 4
	}
	l := b.notices(w, limit-top, gap)
	l.R.Y, l.Radius = top, noticeRound // what is scrolled stays inside the glass's corners
	if len(b.st.Notices) == 0 && !day {
		n.Radius = min(n.Radius, l.R.H/2)
	}
	n.Kids, n.R.H = append(n.Kids, l), top+l.R.H
	return n
}

// news is the panel of notifications: the time and the date, the month under them, then the list.
func (b *builder) news(w, limit float64) *core.Node {
	const gap, pad = 10, 14
	in := w - 2*pad
	c := &column{gap: gap}
	open := limit >= 2*pad+touch+gap+monthHigh+gap+20+gap+96 // else the month is behind the date
	c.add(b.day("news/now", in, !open))
	if open || b.ui.Calendar {
		c.add(b.month(in))
	}
	if room := limit - 2*pad - c.y - 2*gap - 20; room >= 60 {
		c.add(b.noticeHeading(in))
		c.add(b.notices(in, room, gap))
	}
	body := list("news/all", c, in, math.Max(touch, limit-2*pad), 0)
	body.R.X, body.R.Y = pad, pad
	return box("news", 0, 0, w, body.R.H+2*pad, core.DarkGlass, 30, body)
}

// heading is a small title in capitals; the first line of a part of a panel.
func heading(id, s string, w float64) *core.Node {
	t := text(id+"/t", strings.ToUpper(s), 4, 6, w-8, 11, 600, head)
	t.Spacing = 0.06
	return box(id, 0, 0, w, 6+11*lineH, core.None, 0, t)
}

func (b *builder) noticeHeading(w float64) *core.Node {
	n := heading("h-news", "Notifications", w)
	if len(b.st.Notices) > 0 {
		c := clearAll(w+9, n.R.H-26, core.None)
		n.Kids[0].R.W -= c.R.W
		n.Kids = append(n.Kids, c)
	}
	return n
}

// ---- search and apps -----------------------------------------------------------------------------------

// search is the field; what is typed anywhere in its surface shows here.
func (b *builder) search(w, h, size float64) *core.Node {
	n := box("search", 0, 0, w, h, core.Cell, h/2, icon("search/i", "search", 16, (h-18)/2, 18, 0))
	tw := w - 44 - 16
	var t *core.Node
	if q := clean(b.ui.Query, 200); b.ui.Query != "" {
		t = text("search/q", tail(q, size, tw-4), 44, 0, tw, size, 0, 0)
		t.Caret = true
	} else {
		t = text("search/p", "Search apps, files, or ask an agent", 44, 0, tw, size, 0, hint)
		c := text("search/c", "", 43, 0, 4, size, 0, 0)
		c.Caret, c.R.H = true, h
		n.Kids = append(n.Kids, c)
	}
	t.R.H = h
	n.Kids = append(n.Kids, t)
	return n
}

// choose gives a node its place in the keyboard order and says whether it is the selected one.
func (b *builder) choose(n *core.Node) bool {
	b.pick++
	n.Pick = b.pick
	return b.ui.Sel == n.Pick-1
}

// line is a row with an icon, a title and a line below: a file, a search result.
func (b *builder) line(id, glyph, title, below string, w float64, click *core.Action) *core.Node {
	n := box(id, 0, 0, w, 44, core.None, 14)
	n.Click = click
	if b.choose(n) {
		n.Mat, n.Color = core.Solid, picked
	} else if b.over(id) {
		n.Mat, n.Color = core.Solid, lit
	}
	var pic *core.Node
	if core.HasIcon(glyph) {
		pic = flat(id+"/o", 8, 5, 34, 34, 10, 0x26FFFFFF, icon(id+"/i", glyph, 8, 8, 18, 0))
	} else if a := b.app(glyph); a != nil {
		pic = b.appTile(id+"/a", a, 8, 5, 34)
	} else {
		pic = flat(id+"/o", 8, 5, 34, 34, 10, 0x26FFFFFF, icon(id+"/i", "note", 8, 8, 18, 0))
	}
	t := text(id+"/t", clean(title, 200), 54, 6.4, w-62, 13, 500, 0)
	n.Kids = []*core.Node{pic, t}
	if below = clean(below, 200); below != "" {
		n.Kids = append(n.Kids, text(id+"/s", below, 54, 23.4, w-62, 11, 0, small))
	} else {
		t.R.Y = 13.9
	}
	return n
}

// results is what was found, and the way to ask an agent instead.
func (b *builder) results(w float64, c *column) {
	b.pick = 0 // Enter takes the first
	for i, r := range b.st.Results {
		if i == 12 {
			break
		}
		c.add(b.line(b.key("res:", r.ID), r.Icon, r.Title, r.Line, w, act("result", r.ID)))
	}
	c.add(b.line("ask", "spark", "Ask an agent", b.ui.Query, w, &core.Action{Kind: "ask", Arg: b.ui.Query}))
}

// grid is all apps, four in a row, with their names.
func (b *builder) grid(w float64) *core.Node {
	const cellH, step = 48 + 6 + 11*lineH, 48 + 6 + 11*lineH + 14
	each := w / 4
	n := box("grid", 0, 0, w, 0, core.None, 0)
	for i := range b.st.Apps {
		a := &b.st.Apps[i]
		id := b.key("pin:", a.ID)
		k := box(id, float64(i%4)*each, 4+float64(i/4)*step, each, cellH, core.None, 14)
		t := b.appTile(id+"/t", a, (each-48)/2, 0, 48)
		with(t, badge(id+"/b", a.Badge, 48), flashDot(id+"/m", a.Flash && !a.Active, 39, 39))
		if b.choose(k) {
			k.Kids = append(k.Kids, flat(id+"/sel", 4, -5, each-8, cellH+10, 14, picked))
		}
		k.Click, k.Lift = &core.Action{Kind: "app", ID: a.ID, Arg: "show"}, true
		k.Kids = append(k.Kids, t, aligned(text(id+"/n", clean(a.Name, 80), 3, 54, each-6, 11, 0, soft), core.Center))
		n.Kids = append(n.Kids, k)
	}
	n.R.H = 8 + float64((len(b.st.Apps)+3)/4)*step - 14
	return n
}

// launcher is the panel to start things: search, the apps, the last files; the results while typing.
func (b *builder) launcher(w, limit float64) *core.Node {
	in := w - 28
	s := b.search(in, 44, 13)
	s.R.X, s.R.Y = 14, 14
	c := &column{gap: 10}
	if b.ui.Query != "" {
		c.gap = 4
		b.results(in, c)
	} else {
		b.pick = 1 // nothing is selected until an arrow key is used: Enter alone opens nothing
		if len(b.st.Apps) > 0 {
			c.add(heading("h-pinned", "Pinned", in))
			c.add(b.grid(in))
		}
		if len(b.st.Recent) > 0 {
			c.add(heading("h-recent", "Recent", in))
		}
		for i, r := range b.st.Recent {
			if i == 6 {
				break
			}
			c.add(b.line(b.key("rec:", r.ID), r.Icon, r.Title, r.Line, in, act("recent", r.ID)))
		}
	}
	body := list("launcher/all", c, in, math.Max(touch, limit-28-54), 0)
	body.R.X, body.R.Y = 14, 68
	return box("launcher", 0, 0, w, 68+body.R.H+14, core.DarkGlass, 30, s, body)
}

// ---- windows -------------------------------------------------------------------------------------------

func hwnd(w *core.Window) string { return strconv.FormatUint(uint64(w.HWND), 10) }

// preview is a window's live picture over its title; a click switches to it.
func (b *builder) preview(w *core.Window, x, y, wide, high, radius float64, pick bool) *core.Node {
	id := b.key("w:", hwnd(w))
	n := box(id, x, y, wide, high+25, core.None, 0)
	n.Click = act("window", hwnd(w))
	on := b.over(id)
	if pick && b.choose(n) {
		n.Kids = append(n.Kids, flat(id+"/sel", -6, -6, wide+12, high+37, radius+6, picked))
	} else if on {
		n.Kids = append(n.Kids, flat(id+"/sel", -6, -6, wide+12, high+37, radius+6, lit))
	}
	p := &core.Node{ID: id + "/p", Kind: core.Thumb, R: core.Rect{W: wide, H: high}, Radius: radius, Mat: core.Cell, HWND: w.HWND}
	a := b.app(w.App)
	if a == nil {
		a = &core.App{ID: w.App, Name: w.App}
	}
	if p.Img = a.Icon; p.Img == nil {
		if p.Icon = looks[a.ID].icon; p.Icon == "" {
			p.Icon = "pc"
		}
	}
	title, color := clean(w.Title, 200), uint32(0)
	if title == "" {
		title = clean(a.Name, 80)
	}
	if w.Minimized {
		color = small
	}
	tw := wide - 25
	n.Kids = append(n.Kids, p, b.appTile(id+"/a", a, 0, high+7, 18))
	if on { // over the caption, not over the picture: Windows draws that on top
		tw -= 28
		k := box(id+"/x", wide-30, high-2, touch, touch, core.None, 0,
			flat(id+"/x/o", 8, 8, 20, 20, 10, faint, icon(id+"/x/i", "close", 4, 4, 12, 0)))
		k.Click = act("closeWindow", hwnd(w))
		defer func() { n.Kids = append(n.Kids, k) }()
	}
	t := text(id+"/t", title, 25, high+7, tw, 12, 0, color)
	t.R.H = 18
	n.Kids = append(n.Kids, t)
	return n
}

// previews are windows, two in a row.
func (b *builder) previews(all []core.Window, w, high, radius float64, pick bool) *column {
	each := (w - 12) / 2
	c := &column{}
	for i := range all {
		c.kids = append(c.kids, b.preview(&all[i], float64(i%2)*(each+12), float64(i/2)*(high+37), each, high, radius, pick))
	}
	c.y = float64((len(all)+1)/2)*(high+37) - 12
	return c
}
