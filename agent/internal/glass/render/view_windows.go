// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"fmt"
	"math"
	"slices"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
)

// view is one node on the screen: a container that moves, with the node's material, its content and its kids as
// sprites inside.
type view struct {
	key    string
	node   *core.Node
	base   *visual
	clip   *visual // of a Clip or Scroll node: cuts the kids, not the node's own shadow
	inner  *visual // what the kids are in: base, clip, or the part of a Scroll node that moves
	mat    []*visual
	hung   *visual // of what hangs from the screen's edge: its material, cut off there
	hungs  []*visual
	up     int     // how far that is drawn beyond the edge, px
	body   *visual // of glass: the clipped part, where the pointer's sheen goes
	sheen  *visual
	cont   []*visual // Text, Icon …
	texs   []*tex    // drawn pictures in use, dropped with the view
	matTex []*tex
	kids   []string
	swayed bool    // its music bars move
	dead   []*view // kids that go with it
	short  [2]int  // the box its shadow was drawn for
}

// stage draws one surface: the views of its nodes in one container that grows and sinks as a whole.
type stage struct {
	work  *core.Work
	k     *compositor
	i     *ink
	scale float64
	look  look
	top   *visual // the whole surface; its zoom and opacity are the entrance
	views map[string]*view
	items []core.Item
	dying []dying
	play  bool      // the music bars move
	feel  core.Feel // how its nodes find a new place
	root  string    // key of the node in top
	late  []*view   // their text or picture isn't drawn yet (ink.until)

	home   *stage          // has parts ready that this one may show (branch.go)
	guests map[string]bool // the parts that are here from there
	lent   []string        // the parts of this one that are elsewhere now
	came   bool            // one has come back
}

type dying struct {
	v    *view // with everything in it
	from *visual
	at   time.Duration // when it can go
	back *branch       // where it goes then, nil: nowhere
}

func newStage(k *compositor, i *ink, work *core.Work, scale float64, l look) *stage {
	return &stage{work: work, k: k, i: i, scale: scale, look: l, top: k.container(), feel: core.FeelMove, views: map[string]*view{}}
}

func (s *stage) free() {
	for _, d := range s.dying {
		s.end(d)
	}
	for _, v := range s.views {
		s.release(v)
	}
	s.top.free()
	s.views, s.dying, s.items, s.late = nil, nil, nil, nil
}

func (s *stage) px(v float64) float64 { return math.Round(v * s.scale) }

// apply makes the surface show root. first is the surface's own entrance: its parts don't play theirs too.
func (s *stage) apply(root *core.Node, first bool) {
	next := core.Flatten(root)
	edits, gone := core.Diff(s.items, next)
	if s.borrow(edits) {
		edits, gone = core.Diff(s.items, next)
	}
	s.i.edits += len(edits) + len(gone)
	was := make(map[string]core.Item, len(s.items))
	for _, it := range s.items {
		was[it.Key] = it
	}
	for _, key := range gone {
		if v := s.views[key]; v != nil {
			d := v.base.fadeTo(0, core.FadeOut)
			if !s.k.still {
				v.base.zoomTo(0.94, core.FeelClose)
			}
			leaves := dying{v: v, from: s.parentOf(was[key].Parent), at: s.k.now() + d + 40*time.Millisecond}
			if s.guests[key] {
				b := s.lift(key)
				leaves.back = &b
				delete(s.guests, key)
			} else {
				s.unlist(key, was)
			}
			s.dying = append(s.dying, leaves)
			// Its key may be another node's in this very step, in another place: the old parent mustn't take that for its kid.
			if p := s.views[was[key].Parent]; p != nil {
				p.kids = slices.DeleteFunc(slices.Clone(p.kids), func(k string) bool { return k == key })
			}
			if s.root == key {
				s.root = ""
			}
		}
	}
	var turned []*view
	for _, it := range next { // the nodes are new objects in every frame
		if v := s.views[it.Key]; v != nil {
			if v.node = it.Node; was[it.Key].Node.Hang != it.Node.Hang {
				turned = append(turned, v)
			}
		}
	}
	s.items = next
	order := map[string]bool{}
	for _, e := range edits {
		if e.Change == core.Added {
			s.add(e, first)
			order[e.Parent] = true
			continue
		}
		v := s.views[e.Key]
		if v == nil {
			continue
		}
		n := e.Node
		if e.Change&core.Moved != 0 {
			v.base.moveTo(s.px(n.R.X), s.px(n.R.Y), s.feel)
		}
		if e.Change&core.Sized != 0 {
			v.base.sizeTo(s.px(n.R.W), s.px(n.R.H), s.feel)
			s.center(v)
		}
		if e.Change&(core.Sized|core.Painted) != 0 {
			s.paint(v, was[e.Key].Node)
		}
		if e.Change&core.Faded != 0 {
			v.base.fadeTo(opacity(n), core.FadeIn)
		}
		if e.Change&core.Order != 0 {
			s.center(v) // a part that hangs may have come or gone
			order[e.Key] = true
		}
	}
	for _, v := range turned { // core.Diff doesn't look at that
		if s.views[v.key] == v {
			s.center(v)
			s.strip(v)
			s.paint(v, nil)
		}
	}
	for key := range order {
		s.arrange(key)
	}
}

// center has a node grow and shrink around its middle, or from the screen's edge if it hangs there.
func (s *stage) center(v *view) {
	n := v.node
	y := s.px(n.R.H) / 2
	if hangs(n) {
		y = 0
	}
	v.base.setCenter(s.px(n.R.W)/2, y)
}

// moves says whether a node of the surface is on its way.
func (s *stage) moves(now time.Duration) bool {
	for _, v := range s.views {
		if b := v.base; b.pos.rests(0.5) > now || b.size.rests(0.5) > now || b.zoom.rests(0.005) > now {
			return true
		}
	}
	return false
}

func opacity(n *core.Node) float64 {
	if n.Opacity == 0 {
		return 1
	}
	return clamp01(n.Opacity)
}

func (s *stage) parentOf(key string) *visual {
	if v := s.views[key]; v != nil {
		return v.inner
	}
	return s.top
}

// unlist takes a view and all in it out of the live ones; the views stay whole until discard.
func (s *stage) unlist(key string, was map[string]core.Item) {
	v := s.views[key]
	if v == nil {
		return
	}
	delete(s.views, key)
	v.kids = nil
	for k, it := range was {
		if it.Parent == key {
			if kid := s.views[k]; kid != nil {
				s.unlist(k, was)
				kid.key = k
				v.gone(kid)
			}
		}
	}
}

// gone keeps a kid of a fading view, so that it is freed with it.
func (v *view) gone(kid *view) { v.dead = append(v.dead, kid) }

// sweep removes what has faded out and says when to come again (0: nothing left).
func (s *stage) sweep(now time.Duration) time.Duration {
	next := time.Duration(0)
	s.dying = slices.DeleteFunc(s.dying, func(d dying) bool {
		if d.at > now {
			if next == 0 || d.at < next {
				next = d.at
			}
			return false
		}
		if d.from != nil && d.from.v != nil {
			d.from.remove(d.v.base)
		}
		if d.back == nil || !s.home.takeBack(*d.back) {
			s.end(d)
		}
		return true
	})
	return next
}

func (s *stage) discard(v *view) {
	for _, k := range v.dead {
		s.discard(k)
	}
	s.release(v)
}

// release frees one view's visuals and pictures, not its kids'.
func (s *stage) release(v *view) {
	s.bare(v)
	s.strip(v)
	if v.clip != nil {
		if v.inner != v.clip {
			v.inner.free()
		}
		v.clip.free()
	}
	v.base.free()
}

func (s *stage) add(e core.Edit, first bool) {
	n := e.Node
	v := &view{key: e.Key, node: n, base: s.k.container()}
	v.inner = v.base
	v.base.setOffset(s.px(n.R.X), s.px(n.R.Y))
	v.base.setSize(s.px(n.R.W), s.px(n.R.H))
	s.center(v)
	v.base.setZoom(1)
	v.base.setOpacity(opacity(n))
	s.views[e.Key] = v
	s.paint(v, nil)
	if e.Top && !first {
		v.base.setOpacity(0)
		v.base.fadeTo(opacity(n), core.FadeIn)
		if !s.k.still {
			v.base.setZoom(0.9)
			v.base.zoomTo(1, core.FeelMove)
		}
	}
}

// arrange puts a node's kids into their drawing order, over its own parts.
func (s *stage) arrange(key string) {
	var kids []string
	for _, it := range s.items {
		if it.Parent == key && s.views[it.Key] != nil { // else it is lent
			kids = append(kids, it.Key)
		}
	}
	in, had := s.top, []string(nil)
	if v := s.views[key]; v != nil {
		in, had = v.inner, v.kids
	} else if key != "" {
		return
	} else if len(kids) > 0 && s.root == kids[0] {
		return
	}
	if slices.Equal(kids, had) {
		return
	}
	for _, k := range kids {
		v := s.views[k]
		if slices.Contains(had, k) {
			in.remove(v.base)
		}
		in.add(v.base)
	}
	if v := s.views[key]; v != nil {
		v.kids = kids
	} else {
		s.root = kids[0]
	}
}

// ---- painting ------------------------------------------------------------------------------------------

// paint draws a node's material and content; old is what it was (nil: new).
func (s *stage) paint(v *view, old *core.Node) {
	n := v.node
	same := old != nil && old.Mat == n.Mat && old.Radius == n.Radius && old.Color == n.Color && old.Color2 == n.Color2 && old.Hang == n.Hang && s.radius(old) == s.radius(n)
	if !same {
		s.strip(v)
		s.material(v)
	} else if old.R != n.R && (n.Mat == core.Orb || v.short != [2]int{}) {
		s.strip(v)
		s.material(v)
	}
	s.draw(v)
	s.house(v)
	if v.clip != nil {
		up := 0.0
		if hanging(n) {
			up = s.radius(n)
		}
		v.clip.roundClip(v.base, s.radius(n), up)
	}
	s.raise(v)
}

// house gives the kids of a node that clips or scrolls a visual of their own, and takes it away again when a list has become
// short. The kids that are there move along.
func (s *stage) house(v *view) {
	n, was, clip := v.node, v.inner, v.clip
	clips := n.Scroll || n.Clip
	if clips == (clip != nil) && n.Scroll == (clip != nil && v.inner != clip) {
		return
	}
	v.clip, v.inner = nil, v.base
	if clips {
		v.clip = s.k.container()
		v.clip.fill(0, 0)
		v.base.add(v.clip)
		v.inner = v.clip
		if n.Scroll {
			v.inner = s.k.container()
			v.inner.setOffset(0, 0)
			v.clip.add(v.inner)
		}
	}
	for _, k := range v.kids {
		if kid := s.views[k]; kid != nil {
			was.remove(kid.base)
			v.inner.add(kid.base)
		}
	}
	for i := range s.dying { // what fades out stays where it is seen
		if d := &s.dying[i]; d.from == was {
			was.remove(d.v.base)
			v.inner.add(d.v.base)
			d.from = v.inner
		}
	}
	if clip != nil {
		v.base.remove(clip)
		if was != clip {
			was.free()
		}
		clip.free()
	}
}

// draw makes the content anew. What isn't drawn in time stays empty and comes with ink.
func (s *stage) draw(v *view) {
	s.bare(v)
	s.i.short = false
	if s.content(v); s.i.short {
		s.late = append(s.late, v)
	}
}

// inkLate draws what had to wait, until ink.until; false: there is more.
func (s *stage) inkLate() bool {
	for len(s.late) > 0 {
		v := s.late[0]
		if s.views[v.key] == v {
			s.i.short = false
			s.bare(v)
			s.content(v)
			s.raise(v)
			if s.i.short {
				return false
			}
		}
		s.late = s.late[1:]
	}
	return true
}

// raise puts the kids over the node's own parts again: new ones were put on top.
func (s *stage) raise(v *view) {
	if v.clip != nil {
		v.base.remove(v.clip)
		v.base.add(v.clip)
		return
	}
	for _, k := range v.kids {
		if kv := s.views[k]; kv != nil {
			v.base.remove(kv.base)
			v.base.add(kv.base)
		}
	}
}

// strip takes the material away.
func (s *stage) strip(v *view) {
	for _, m := range v.mat {
		v.base.remove(m)
		m.free()
	}
	if v.sheen != nil {
		v.sheen.free()
		v.sheen = nil
	}
	for _, m := range v.hungs {
		m.free()
	}
	v.hung, v.hungs, v.up = nil, nil, 0
	v.mat, v.body, v.short = nil, nil, [2]int{}
	for _, t := range v.matTex {
		s.i.drop(t)
	}
	v.matTex = nil
}

// bare takes the content away.
func (s *stage) bare(v *view) {
	for _, c := range v.cont {
		v.base.remove(c)
		c.free()
	}
	for _, t := range v.texs {
		s.i.drop(t)
	}
	v.cont, v.texs, v.swayed = nil, nil, false
}

func (s *stage) radius(n *core.Node) float64 {
	return roundOf(n, s.scale)
}

// part adds a sprite as big as the node (plus margin px on every side) to its material and gives brush away.
func (s *stage) part(v *view, brush unsafe.Pointer, margin float64) *visual {
	p := s.k.spriteOf(brush)
	release(brush)
	p.setOffset(-margin, -margin-float64(v.up))
	p.fill(2*margin, 2*margin+float64(v.up))
	s.lay(v, p)
	return p
}

// lay puts a visual over the others of the material.
func (s *stage) lay(v *view, p *visual) {
	if v.hung != nil {
		v.hung.add(p)
		v.hungs = append(v.hungs, p)
		return
	}
	v.base.add(p)
	v.mat = append(v.mat, p)
}

// hang makes room for a material that the screen's edge cuts: all of it goes into one visual that ends there. r is the radius.
func (s *stage) hang(v *view, r int) {
	const far = 1000 // to the other sides: the shadow is outside the node
	v.hung, v.up = s.k.container(), r
	v.hung.fill(0, 0)
	c := newObj("CreateInsetClipWithInsets", s.k.c, 16, f32(-far), f32(0), f32(-far), f32(-far))
	v.hung.setClip(c)
	release(c)
	v.base.add(v.hung)
	v.mat = append(v.mat, v.hung)
}

func (s *stage) use(v *view, t *tex) *tex {
	v.matTex = append(v.matTex, t)
	return t
}

// keep takes a reference to a brush that someone else owns, so that part can release it.
func keep(brush unsafe.Pointer) unsafe.Pointer {
	call(brush, 1)
	return brush
}

// filled is brush in the node's rounded shape; it takes brush.
func (s *stage) filled(v *view, r int, brush unsafe.Pointer) unsafe.Pointer {
	if r == 0 {
		return brush
	}
	b := s.k.masked(brush, s.use(v, s.i.round(r)).nine)
	release(brush)
	return b
}

func (s *stage) material(v *view) {
	defer s.work.Enter(s.work.Enter(core.PhaseMaterial))
	n, k := v.node, s.k
	r := int(s.radius(n))
	if hanging(n) {
		s.hang(v, r)
	}
	switch n.Mat {
	case core.Glass, core.DarkGlass, core.Island, core.Frost:
		g, _ := glassOf(n)
		s.shadow(v, r, g.drops)
		if s.look.flat() {
			s.part(v, s.filled(v, r, k.colorBrush(s.look.tint(n.Mat))), 0)
		} else {
			body := k.container()
			body.fill(0, 0)
			body.roundClip(v.base, float64(r), float64(v.up))
			if g.blur {
				back := k.spriteOf(k.behind(n.Mat))
				back.fill(0, 0)
				body.add(back)
				back.free()
			}
			tint := k.gradient(135, g.tint...)
			t := k.spriteOf(tint)
			release(tint)
			t.fill(0, 0)
			body.add(t)
			t.free()
			s.lay(v, body)
			v.body = body
		}
		if g.inner != (light{}) {
			in := s.use(v, s.i.nineOf(fmt.Sprintf("inner|%d|%d", n.Mat, r), func() nine { return innerLight(r, g.inner, s.scale) }))
			s.part(v, keep(in.nine), 0)
		}
		if g.rim > 0 {
			s.part(v, s.rim(v, r, g.rim), 0)
		} else if g.line != 0 {
			line := k.colorBrush(g.line)
			b := k.masked(line, s.use(v, s.i.ring(r, s.scale)).nine)
			release(line)
			s.part(v, b, 0)
		}
	case core.Cell:
		s.part(v, s.filled(v, r, k.colorBrush(uint32(math.Round(cellTint*255))<<24|0xFFFFFF)), 0)
		s.topLight(v, r, 0.28)
		s.part(v, s.rim(v, r, 1.2), 0).setOpacity(0.45)
	case core.CellOn:
		s.part(v, s.filled(v, r, k.colorBrush(0xEDFFFFFF)), 0)
	case core.Solid:
		if n.Color2 == 0 {
			s.part(v, s.filled(v, r, k.colorBrush(n.Color)), 0)
			break
		}
		s.shadow(v, r, []drop{{2, 6, 0.28}})
		s.part(v, s.filled(v, r, k.gradient(160, stop{0, n.Color}, stop{1, n.Color2})), 0)
		s.topLight(v, r, 0.38)
	case core.Orb:
		d := int(s.px(math.Min(n.R.W, n.R.H)))
		margin := math.Ceil(10 * s.scale)
		t := s.use(v, s.i.picture(fmt.Sprintf("orb|%d", d), func() pic { p, _ := drawOrb(d, s.scale); return p }))
		s.part(v, keep(t.brush), margin)
	case core.Veil:
		if s.look.flat() { // it can't blur: it dims more
			s.part(v, k.colorBrush(0x94060816), 0)
			break
		}
		s.part(v, keep(k.behind(core.Veil)), 0)
		s.part(v, k.colorBrush(0x52060816), 0)
	case core.Bead:
		s.shadow(v, r, []drop{{2, 8, 0.4}})
		s.part(v, s.filled(v, r, k.colorBrush(0x9EFFFFFF)), 0)
		if v.up == 0 && v.hung == nil {
			s.topLight(v, r, 1)
		}
	}
}

// shadow adds the material's shadow, drawn for this size where the size matters.
func (s *stage) shadow(v *view, r int, drops []drop) {
	reach := shadowReach(drops, s.scale)
	w, h := shadowBox(int(s.px(v.node.R.W)), int(s.px(v.node.R.H))+v.up, r, reach)
	t := s.use(v, s.i.nineOf(fmt.Sprintf("shadow|%v|%d|%d|%d", drops, w, h, r), func() nine { return shadow(w, h, r, drops, s.scale) }))
	s.part(v, keep(t.nine), float64(reach))
	v.short = [2]int{w, h}
}

// rim is the bright edge: strong at the top left, faint in between, clear at the bottom right.
func (s *stage) rim(v *view, r int, width float64) unsafe.Pointer {
	g := s.k.gradient(135, rimStops...)
	b := s.k.masked(g, s.use(v, s.i.ring(r, width*s.scale)).nine)
	release(g)
	return b
}

func (s *stage) topLight(v *view, r int, a float64) {
	t := s.use(v, s.i.nineOf(fmt.Sprintf("top|%d|%.2f", r, a), func() nine { return innerLight(r, light{top: a}, s.scale) }))
	s.part(v, keep(t.nine), 0)
}

// piece adds one sprite of w by h px at x, y to the content; it doesn't keep the brush.
func (s *stage) piece(v *view, brush unsafe.Pointer, x, y, w, h float64) *visual {
	p := s.k.spriteOf(brush)
	p.setOffset(x, y)
	p.setSize(w, h)
	v.base.add(p)
	v.cont = append(v.cont, p)
	return p
}

func (s *stage) content(v *view) {
	n := v.node
	w, h := s.px(n.R.W), s.px(n.R.H)
	hold := func(t *tex) *tex { v.texs = append(v.texs, t); return t }
	switch n.Kind {
	case core.Text:
		t := hold(s.i.words(n, w, s.scale))
		x, y := t.left, 0.0
		if n.Lines <= 1 {
			y = math.Round((h - float64(t.h)) / 2)
			switch n.Align {
			case core.Center:
				x += math.Round((w - t.wide) / 2)
			case core.Right:
				x += math.Round(w - t.wide)
			}
		}
		if t.brush != nil {
			s.piece(v, t.brush, x, y, float64(t.w), float64(t.h))
		}
		if n.Caret {
			c := s.k.colorBrush(0xFFFFFFFF)
			size := n.Size
			if size == 0 {
				size = 13
			}
			ch := s.px(size * 1.3)
			s.piece(v, c, x-t.left+math.Ceil(t.wide)+s.px(1), math.Round((h-ch)/2), math.Max(1, s.px(1.2)), ch)
			release(c)
		}
	case core.Icon:
		size := n.Size
		if size == 0 {
			size = math.Min(n.R.W, n.R.H)
		}
		s.glyph(v, n.Icon, s.px(size), n.Weight, n.Color)
	case core.Picture:
		r := int(s.radius(n))
		if n.Img == nil {
			g := s.k.gradient(135, stop{0, n.Color}, stop{1, n.Color2})
			if r > 0 {
				b := s.k.masked(g, hold(s.i.round(r)).nine)
				release(g)
				g = b
			}
			p := s.piece(v, g, 0, 0, w, h)
			p.fill(0, 0)
			release(g)
			break
		}
		t := hold(s.i.image(n.Img, int(w), int(h)))
		if t.brush == nil {
			break
		}
		if r > 0 {
			b := s.k.masked(t.brush, hold(s.i.round(r)).nine)
			s.piece(v, b, 0, 0, w, h)
			release(b)
		} else {
			s.piece(v, t.brush, 0, 0, w, h)
		}
	case core.Thumb: // what shows until, or instead of, the live preview
		side := math.Min(w, h) * 0.45
		if n.Img != nil {
			if t := hold(s.i.image(n.Img, int(side), int(side))); t.brush != nil {
				s.piece(v, t.brush, math.Round((w-side)/2), math.Round((h-side)/2), math.Floor(side), math.Floor(side))
			}
		} else if n.Icon != "" {
			s.glyph(v, n.Icon, side, n.Weight, n.Color)
		}
	case core.Fill:
		argb := n.Color
		if argb == 0 {
			argb = 0xFFFFFFFF
		}
		c := s.k.colorBrush(argb)
		if r := int(s.radius(n)); r > 0 {
			b := s.k.masked(c, hold(s.i.round(r)).nine)
			release(c)
			c = b
		}
		s.piece(v, c, 0, 0, 0, 0).fill(0, 0)
		release(c)
	case core.Eq:
		s.bars(v, w, h)
	}
}

func (s *stage) glyph(v *view, icon string, size, stroke float64, argb uint32) {
	if stroke == 0 {
		stroke = 1.8
	}
	if argb == 0 {
		argb = 0xFFFFFFFF
	}
	w, h := s.px(v.node.R.W), s.px(v.node.R.H)
	size = math.Round(size)
	t := s.i.icon(icon, int(size), stroke, argb)
	v.texs = append(v.texs, t)
	if t.brush != nil {
		s.piece(v, t.brush, math.Round((w-size)/2), math.Round((h-size)/2), size, size)
	}
}

// bars are the four music bars, 3 px wide with 2.5 px between, standing on the bottom.
func (s *stage) bars(v *view, w, h float64) {
	argb := v.node.Color
	if argb == 0 {
		argb = 0xFFFFFFFF
	}
	f := math.Min(1, v.node.R.W/19.5) // narrower in the small form
	bw, gap := math.Max(2, s.px(3*f)), math.Max(1, s.px(2.5*f))
	x := math.Round((w - 4*bw - 3*gap) / 2)
	c := s.k.colorBrush(argb)
	round := s.i.round(int(bw / 2))
	v.texs = append(v.texs, round)
	b := s.k.masked(c, round.nine)
	for range 4 {
		p := s.piece(v, b, x, 0, bw, h)
		p.setCenter(0, h)
		x += bw + gap
	}
	release(b, c)
	s.sway(v)
}

var barRest = [4]float64{0.38, 0.81, 0.56, 0.94}

// sway starts or stops a node's music bars.
func (s *stage) sway(v *view) {
	for i, p := range v.cont {
		if i >= len(barRest) {
			break
		}
		if v.swayed {
			p.halt("Scale.Y")
		}
		z := [3]float32{1, float32(barRest[i]), 1}
		must("SetScale", call(p.v, 34, uintptr(unsafe.Pointer(&z))))
		if s.play && !s.k.still {
			p.sway("Scale.Y", barRest[i], 1, 1800*time.Millisecond, time.Duration(i)*130*time.Millisecond)
		}
	}
	v.swayed = s.play && !s.k.still
}

func (s *stage) setPlaying(on bool) {
	if s.play == on {
		return
	}
	s.play = on
	for _, v := range s.views {
		if v.node.Kind == core.Eq {
			s.sway(v)
		}
	}
}

// ---- under the pointer ---------------------------------------------------------------------------------

// shine moves the light on a glass to the pointer (px from the node's corner), or puts it out.
func (s *stage) shine(key string, x, y float64, on bool) {
	v := s.views[key]
	if v == nil || v.body == nil {
		return
	}
	r := 170 * s.scale
	if v.sheen == nil {
		if !on {
			return
		}
		b := s.k.spot(stop{0, 0x2EFFFFFF}, stop{0.5, 0x12FFFFFF}, stop{1, 0x00FFFFFF})
		v.sheen = s.k.spriteOf(b)
		release(b)
		v.sheen.setSize(2*r, 2*r)
		v.sheen.setOpacity(0)
		v.body.add(v.sheen)
	}
	if !on {
		v.sheen.fadeTo(0, core.FadeOut)
		v.sheen.lit = false
		return
	}
	v.sheen.setOffset(x-r, y-r)
	if !v.sheen.lit {
		v.sheen.lit = true
		v.sheen.fadeTo(1, core.FadeIn)
	}
}

// touch lifts a node under the pointer and squeezes it while it is pressed.
func (s *stage) touch(key string, hover, press bool) {
	v := s.views[key]
	if v == nil || s.k.still {
		return
	}
	z, up := 1.0, 0.0
	if hover && v.node.Lift {
		z, up = 1.14, 5
	}
	if press {
		z *= 0.93
	}
	f := core.FeelMove
	if press {
		f = core.FeelPress
	}
	v.base.zoomTo(z, f)
	v.base.moveTo(s.px(v.node.R.X), s.px(v.node.R.Y-up), f)
}

// scrollTo winds a Scroll node down.
func (s *stage) scrollTo(key string, y float64) {
	if v := s.views[key]; v != nil && v.inner != v.clip && v.inner != v.base {
		v.inner.moveTo(0, -s.px(y), core.FeelScroll)
	}
}
