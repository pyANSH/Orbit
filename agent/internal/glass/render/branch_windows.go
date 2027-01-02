// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"slices"

	"orbit/internal/glass/core"
)

// Style B's island and its panel are one surface, so that panel can't wait whole and out of sight as the others do: opening it made some
// hundred visuals, 10 to 20 ms of the shell's thread at once. So another stage has the open island made ahead, and its parts go over to the
// one that shows as they are, and back when they have faded.

// branch is a node with all in it, taken out of a stage as it is. views has the node's own first.
type branch struct {
	key, parent string
	items       []core.Item
	views       []*view
}

// lift takes a node with all in it out of the stage's lists. The compositor still has it where it was.
func (s *stage) lift(key string) branch {
	b := branch{key: key}
	in := map[string]bool{}
	for _, it := range s.items { // parents come before their kids
		v := s.views[it.Key]
		if v == nil || it.Key != key && !in[it.Parent] {
			continue
		}
		if in[it.Key] = true; it.Key == key {
			b.parent = it.Parent
		}
		b.items, b.views = append(b.items, it), append(b.views, v)
		delete(s.views, it.Key)
	}
	if p := s.views[b.parent]; p != nil {
		p.kids = slices.DeleteFunc(slices.Clone(p.kids), func(k string) bool { return k == key })
	}
	return b
}

// land puts the views of a branch into the stage's lists.
func (s *stage) land(b branch, late []*view) {
	for i, it := range b.items {
		v := b.views[i]
		s.views[it.Key] = v
		if slices.Contains(late, v) {
			s.late = append(s.late, v)
		}
		if v.node.Kind == core.Eq && v.swayed != (s.play && !s.k.still) {
			s.sway(v)
		}
	}
}

// borrow gets the parts that edits would make anew from home, if that has them. They come as if they had been here before.
func (s *stage) borrow(edits []core.Edit) (any bool) {
	h := s.home
	if h == nil || h.views == nil {
		return false
	}
	for _, e := range edits {
		if e.Change != core.Added || !e.Top || e.Parent == "" {
			continue
		}
		// It may still be here, on its way out.
		if i := slices.IndexFunc(s.dying, func(d dying) bool { return d.back != nil && d.back.key == e.Key && d.back.parent == e.Parent }); i >= 0 {
			d := s.dying[i]
			s.dying = slices.Delete(s.dying, i, i+1)
			d.from.remove(d.v.base)
			s.invite(*d.back, nil)
			any = true
			continue
		}
		v := h.views[e.Key]
		if v == nil || v.node.Kind != e.Node.Kind || !slices.ContainsFunc(h.items, func(it core.Item) bool { return it.Key == e.Key && it.Parent == e.Parent }) {
			continue
		}
		b := h.lift(e.Key)
		h.parentOf(b.parent).remove(v.base)
		h.lent = append(h.lent, e.Key)
		v.base.setOpacity(0)
		if !s.k.still {
			v.base.setZoom(0.9)
		}
		s.invite(b, h.late)
		any = true
	}
	return any
}

func (s *stage) invite(b branch, late []*view) {
	s.items = append(slices.Clone(s.items), b.items...)
	s.land(b, late)
	if s.guests == nil {
		s.guests = map[string]bool{}
	}
	s.guests[b.key] = true
	v := b.views[0]
	v.base.fadeTo(opacity(v.node), core.FadeIn)
	v.base.zoomTo(1, core.FeelMove)
}

// takeBack has a branch in its place again, with what it has become meanwhile; false: this stage isn't there any more.
func (s *stage) takeBack(b branch) bool {
	if s == nil || s.views == nil || s.views[b.parent] == nil {
		return false
	}
	s.lent = slices.DeleteFunc(s.lent, func(k string) bool { return k == b.key })
	// Its old items make room for the new ones.
	at, in, items := -1, map[string]bool{}, make([]core.Item, 0, len(s.items))
	for _, it := range s.items {
		if it.Key == b.key || in[it.Parent] {
			if in[it.Key] = true; at < 0 {
				at = len(items)
			}
			continue
		}
		items = append(items, it)
	}
	s.items = slices.Insert(items, max(at, 0), b.items...)
	s.land(b, nil)
	v := b.views[0]
	v.base.setOpacity(opacity(v.node))
	v.base.setZoom(1)
	s.arrange(b.parent)
	s.came = true
	return true
}

// end frees what has faded out.
func (s *stage) end(d dying) {
	if d.back == nil {
		s.discard(d.v)
		return
	}
	for _, v := range d.back.views {
		s.discard(v)
	}
}

// ---- the island ----------------------------------------------------------------------------------------

// host lets a surface use the parts that are made ahead for it.
func (s *Shell) host(f *surface) {
	if d := s.parked[f.ID+drawnOnly]; d != nil && f.st.home == nil {
		f.st.home = d.st
	}
}

// swapInput gives a surface the input window that has its new shape already: cutting one out takes 4 ms. rs is that shape.
func (s *Shell) swapInput(f *surface, rs []box4) bool {
	was := f.input
	if d := s.parked[f.ID+drawnOnly]; d != nil {
		if o := (shaped{d.input, d.shape}); o.has(rs) {
			s.showOther(f, &o)
			d.input, d.shape = o.input, o.shape
			s.watchTraded(f, was)
			return true
		}
	}
	if s.press.surface == f.ID || !f.spare.has(rs) { // a pressed one has the mouse, and would lose it with its window
		return false
	}
	s.showOther(f, &f.spare)
	s.watchTraded(f, was)
	return true
}

// watchTraded has the new input window tell when the pointer leaves it, or that it isn't on it: the last one was watched, and nobody listens to
// that any more. Without it an island that closes under the pointer keeps the style in for good.
func (s *Shell) watchTraded(f *surface, was uintptr) {
	if s.inside && s.on == f.ID && f.input != was {
		s.watchLeave(f.input)
	}
}

// shaped is an input window with its shape.
type shaped struct {
	input uintptr
	shape []box4
}

// has says whether it takes the pointer at rs and nowhere else. Windows may have moved it meanwhile.
func (o *shaped) has(rs []box4) bool {
	return o.input != 0 && slices.Equal(o.shape, rs) && windowRect(o.input) == bounds(rs)
}

func (f *surface) trade(o *shaped) {
	f.input, o.input = o.input, f.input
	f.shape, o.shape = o.shape, f.shape
}

// showOther trades the input window of a surface that is on the screen.
func (s *Shell) showOther(f *surface, o *shaped) {
	if !f.fresh { // else restack shows it
		clicks, at := takeClicks(f.input), windowRect(f.input)
		defer func() { s.handOn(f.input, clicks, at) }()                      // the new one by then
		procSetWindowPos.Call(o.input, f.input, 0, 0, 0, 0, swpFlags|swpShow) // where the other is
		procShowWindow.Call(f.input, 0)
	}
	f.trade(o)
}

// spareAhead cuts out the other shape of a style's part: it has its strip when it has stood for a moment, and none when it comes in. Without
// that every coming and going cuts out all parts of the style. true: there was something to do.
func (s *Shell) spareAhead(f *surface) bool {
	b := s.ownStrip(f)
	if f.hwnd == 0 || b.empty() {
		return false
	}
	without := s.solid(f)
	with := append(slices.Clone(without), b)
	want := with
	if slices.Equal(f.shape, with) {
		want = without
	} else if !slices.Equal(f.shape, without) {
		return false
	}
	if len(want) == 0 || f.spare.has(want) {
		return false
	}
	defer s.pace.Enter(s.pace.Enter(core.PhaseShape))
	if f.spare.input == 0 {
		f.spare.input = newInputWindow()
	}
	cutWindow(f.spare.input, want)
	f.spare.shape = want
	return true
}
