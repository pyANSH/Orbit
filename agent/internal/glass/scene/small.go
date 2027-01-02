// SPDX-License-Identifier: GPL-3.0-or-later

package scene

import (
	"math"
	"strings"

	"orbit/internal/glass/core"
)

// The small form of styles A to C (core.RestSmall): about half the size, over the windows all the time, and with real
// buttons. The pointer on it makes the style grow, and what it points at has to be under it afterwards as well. So every
// part lies inside the same part of the whole style, and the dock and the rail, whose icons spread as they grow, spread
// around the pointer (hold).

const (
	smallTouch = 24 // no click target of the small form is smaller
	smallHigh  = 32 // style A's capsules
	smallRail  = 40
)

func (b *builder) showAll(all []core.Surface) {
	for _, s := range all {
		b.show(s)
	}
}

// little makes the surface of a small form. It only fades: the whole style moves.
func little(id string, r core.Rect, order int, root *core.Node) core.Surface {
	return core.Surface{ID: id + "/small", R: r, From: r, Small: true, Order: order, Root: root}
}

// growFrom lets a part of the whole style grow out of its small form, around the pointer if that is what it pointed at.
func (b *builder) growFrom(s *core.Surface, from core.Surface) {
	s.From = from.R
	if at := b.ui.At; at != (core.Point{}) && from.R.Contains(at) {
		s.Hold = at
		if s.ID == "dock" || s.ID == "rail" {
			b.hold(s, from)
		}
	}
}

// hold moves a grown row along its edge until what was under the pointer in the small one is there again.
func (b *builder) hold(s *core.Surface, from core.Surface) {
	upright := s.ID == "rail"
	along := func(r core.Rect) (at, long float64) {
		if upright {
			return r.Y, r.H
		}
		return r.X, r.W
	}
	p := b.ui.At.X
	if upright {
		p = b.ui.At.Y
	}
	at, long := along(s.R)
	at0, long0 := along(from.R)
	by := p - (at + (p-at0)/long0*long)
	// Some targets of the small form are a little larger than their share of it: not past the edge of the part itself.
	if n := pointed(from.Root, b.ui.At.X-from.R.X, b.ui.At.Y-from.R.Y); n != nil {
		for _, k := range s.Root.Kids {
			if k.ID == n.ID {
				lo, wide := along(k.R)
				by = clamp(by, p+1-at-lo-wide, p-1-at-lo)
			}
		}
	}
	if upright {
		s.R.Y += by
	} else {
		s.R.X += by
	}
}

// pointed is the part of a row at a point that does something.
func pointed(row *core.Node, x, y float64) *core.Node {
	for i := len(row.Kids) - 1; i >= 0; i-- {
		if k := row.Kids[i]; (k.Click != nil || k.Toggle != "") && k.R.Contains(core.Point{X: x, Y: y}) {
			return k
		}
	}
	return nil
}

// smallRow is the dock or the rail with icons of 24. slack is how far the whole one can move along its edge to either side
// without touching anything. When it is so full that this is too little for the icons to spread, the small ones are further apart.
func (b *builder) smallRow(s core.Surface, slack float64, upright bool) core.Surface {
	f := smallTouch / 44.0
	for _, k := range s.Root.Kids {
		if k.Lift { // an app
			f = smallTouch / k.R.W
			break
		}
	}
	long, thick, r := s.R.W, float64(smallHigh), core.Rect{}
	if upright {
		long, thick = s.R.H, smallRail
	}
	k := math.Min(1, math.Max(f, 1-2*math.Max(0, slack)/long))
	if upright {
		// Inside the rail, and its icons inside the rail's icons.
		r = core.Rect{X: s.R.X + 6, Y: s.R.Y + (long-long*k)/2, W: thick, H: long * k}
	} else {
		r = core.Rect{X: s.R.X + (long-long*k)/2, Y: s.R.Y + s.R.H - 10 - thick, W: long * k, H: thick}
	}
	root := box(s.Root.ID, 0, 0, 0, 0, core.Glass, thick/2)
	for _, kid := range s.Root.Kids {
		var n *core.Node
		switch kid.ID {
		case "bell":
			n = b.smallBell(0, 0, kid.Toggle)
		case "rail/more":
			n = box(kid.ID, 0, 0, smallTouch, smallTouch, core.None, 0, icon(kid.ID+"/i", kid.Kids[0].Icon, 5, 5, 14, 0))
			n.Toggle = kid.Toggle
		case "rail/status": // the time alone: the rest would be too small to read
			n = box(kid.ID, 0, 0, thick-8, math.Max(smallTouch, kid.R.H*f), core.None, 0)
			t := aligned(text("rail/time", b.clock(), 0, 0, n.R.W, 10.5, 600, 0), core.Center)
			t.R.H = n.R.H
			n.Toggle, n.Kids = kid.Toggle, []*core.Node{t}
		default:
			n = shrink(kid, f)
		}
		if upright {
			n.R.X, n.R.Y = (thick-n.R.W)/2, (kid.R.Y+kid.R.H/2)*k-n.R.H/2
		} else {
			n.Fly = "" // pointing at it makes the whole dock come, and that one has the names
			n.R.X, n.R.Y = (kid.R.X+kid.R.W/2)*k-n.R.W/2, (thick-n.R.H)/2
		}
		root.Kids = append(root.Kids, n)
	}
	return little(s.ID, r, s.Order, root)
}

// shrink is a node and all in it at f of its size, with letters that can still be read. The number on an app's icon becomes a dot.
func shrink(n *core.Node, f float64) *core.Node {
	c := *n
	c.R = core.Rect{X: n.R.X * f, Y: n.R.Y * f, W: n.R.W * f, H: n.R.H * f}
	c.Radius, c.Size = n.Radius*f, n.Size*f
	if n.Kind == core.Text {
		c.Size = math.Max(9, c.Size)
	}
	c.Kids = make([]*core.Node, 0, len(n.Kids))
	for _, k := range n.Kids {
		if k.Mat == core.Solid && k.Color == red && strings.HasSuffix(k.ID, "/b") {
			c.Kids = append(c.Kids, flat(k.ID, c.R.W-6, -2, 8, 8, 4, red))
			continue
		}
		c.Kids = append(c.Kids, shrink(k, f))
	}
	return &c
}

// smallBell is the bell with its count in a target of 24.
func (b *builder) smallBell(x, y float64, toggle string) *core.Node {
	n := box("bell", x, y, smallTouch, smallTouch, core.None, 0, icon("bell/i", "bell", 4.5, 4.5, 15, 0))
	if k := badge("bell/b", len(b.st.Notices), 0); k != nil {
		k.R = core.Rect{X: smallTouch + 1 - k.R.W + 2, Y: 0, W: k.R.W - 2, H: 12}
		k.Radius = 6
		k.Kids[0].R, k.Kids[0].Size = core.Rect{W: k.R.W, H: 12}, 9
		n.Kids = append(n.Kids, k)
	}
	n.Toggle = toggle
	return n
}

// smallSearch is the search capsule's icon alone, where the capsule has it.
func (b *builder) smallSearch(s core.Surface) core.Surface {
	i := s.Root.Kids[0].R
	r := core.Rect{X: s.R.X + i.X + i.W/2 - smallHigh/2, Y: s.R.Y + s.R.H - 4 - smallHigh, W: smallHigh, H: smallHigh}
	n := box("capsule", 0, 0, 0, 0, core.Glass, smallHigh/2, icon("capsule/i", "search", 8, 8, 16, 0))
	n.Toggle = s.Root.Toggle
	return little(s.ID, r, s.Order, n)
}

// smallTray is the status capsule with the time and the bell alone, the bell where the capsule has it.
func (b *builder) smallTray(s core.Surface) core.Surface {
	tw := math.Ceil(textW(b.clock(), 13, true))
	w := 12 + tw + 6 + smallTouch + 4
	bell := s.R.X + s.R.W - 8 - touch/2 // its middle
	r := core.Rect{X: bell + smallTouch/2 + 4 - w, Y: s.R.Y + s.R.H - 4 - smallHigh, W: w, H: smallHigh}
	t := text("tray/time", b.clock(), 12, 0, tw, 13, 600, 0)
	t.R.H = smallHigh
	n := box("tray", 0, 0, 0, 0, core.Glass, smallHigh/2, t, b.smallBell(12+tw+6, 4, s.Root.Toggle))
	n.Toggle = s.Root.Toggle
	return little(s.ID, r, s.Order, n)
}

// smallApps is the left tab, 24 high: the Start button and the name of the app in front.
func (b *builder) smallApps(s core.Surface) core.Surface {
	name := "Desktop"
	for i := range b.st.Windows {
		if b.st.Windows[i].HWND == b.st.Active {
			name = clean(b.st.Windows[i].App, 60)
			if a := b.app(b.st.Windows[i].App); a != nil {
				name = clean(a.Name, 60)
			}
		}
	}
	const from = 8 // inside the whole tab's target
	start := box("bar/start", from, 0, smallTouch, smallTouch, core.None, 0, orb("orb", 3, 3, 18, ""))
	start.Toggle = core.PanelLauncher
	with(start, flashDot("orb/flash", b.flashing(), 14, 1))
	root := hang("bar", from+smallTouch+from, smallTouch, core.Glass, smallTouch/2, start)
	const at = from + smallTouch + 4
	if nw := math.Min(math.Min(math.Ceil(textW(name, 11, true)), 140), s.R.W-at-12); nw >= 20 { // no wider than the whole tab
		t := text("bar/app", name, at, 0, nw, 11, 600, 0)
		t.R.H = smallTouch
		root.Kids, root.R.W = append(root.Kids, t), at+nw+12
	}
	return little(s.ID, core.Rect{X: s.R.X, W: root.R.W, H: smallTouch}, s.Order, root)
}

// smallStatus is the right tab, 24 high: the time, and the bell where the whole tab has it.
func (b *builder) smallStatus(s core.Surface) core.Surface {
	tw := math.Ceil(textW(b.clock(), 11, true))
	bell := partOf(s, "bell")
	wide := 12 + tw + 2
	x := wide + (bell.W-smallTouch)/2 // the whole tab's bell takes the pointer from here on
	when := box("bar/status", 0, 0, wide, smallTouch, core.None, 0, text("bar/time", b.clock(), 12, 0, tw, 11, 600, 0))
	when.Kids[0].R.H = smallTouch
	when.Toggle = core.PanelActions
	root := hang("tray", x+smallTouch+6, smallTouch, core.Glass, smallTouch/2, when, b.smallBell(x, 0, core.PanelIsland))
	return little(s.ID, core.Rect{X: bell.X + (bell.W-smallTouch)/2 - x, W: root.R.W, H: smallTouch}, s.Order, root)
}

// smallIsland is the middle tab, 24 high, in the middle of the whole one.
func (b *builder) smallIsland(s core.Surface) core.Surface {
	n, w := b.islandSmall(s.R.W * 0.86)
	return little(s.ID, core.Rect{X: s.R.X + (s.R.W-w)/2, W: w, H: smallTouch}, s.Order, n)
}
