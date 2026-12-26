// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// One pointer size for every device the shared mouse goes to (PROTOCOL 51.2a). It is set on one PC and holds only
// while devices are connected: this PC shows it while at least one is, a Windows PC on the other end of a link while
// that link stands, a phone while the mouse is on it. After that each goes back to its own size, which is never
// overwritten (platform.SetPointerSize doesn't save).
//
// Two Windows PCs tell each other what was set on them and when; the newest choice counts on both, a reset too.

// sharePointerGrace: a link that drops and comes back within this keeps the size, so the pointer doesn't blink.
var sharePointerGrace = 5 * time.Second

// The system's side; tests replace them.
var (
	setPointerSize   = platform.SetPointerSize
	resetPointerSize = platform.ResetPointerSize
)

type pointerSaid struct {
	n    int
	at   int64
	seen time.Time // when that PC was last connected
}

type sharePointerState struct {
	now    atomic.Int32 // the size that holds now (0: each device's own); what the phones are told
	phones atomic.Bool  // a phone can be reached with the mouse now

	// Saving a size takes this while the settings are locked (sharePointerSet): whoever holds it must not ask for the
	// settings, or both wait for good.
	mu      sync.Mutex
	heard   map[string]pointerSaid // Windows PC id → what was set there
	linked  time.Time              // when any device was last connected
	cleaned bool                   // a size an ended process left was put back
	over    bool                   // Orbithread is quitting
}

// choice is the newest size anyone set, connected or not (0: each device's own), and when.
func (p *sharePointerState) choice(cfg config.ShareMouse) (int, int64) {
	n, at := cfg.Pointer, cfg.PointerAt
	for _, h := range p.heard {
		if h.at > at {
			n, at = h.n, h.at
		}
	}
	return min(max(n, 0), platform.PointerSizeMax), at
}

// sharePointerChosen is the size for the dashboard.
func (s *Server) sharePointerChosen() int {
	cfg := s.cfg.Get().ShareMouse
	p := &s.smState().ptr
	p.mu.Lock()
	defer p.mu.Unlock()
	n, _ := p.choice(cfg)
	return n
}

// sharePointerSet sets n in c as the newest choice, also when another PC's clock is ahead.
func (s *Server) sharePointerSet(c *config.Config, n int) {
	p := &s.smState().ptr
	p.mu.Lock()
	defer p.mu.Unlock()
	_, last := p.choice(c.ShareMouse)
	c.ShareMouse.Pointer, c.ShareMouse.PointerAt = n, max(s.now().UnixMilli(), last+1)
}

// sharePointerLine says what was set on this PC; false when nothing ever was.
func (s *Server) sharePointerLine() (shareLine, bool) {
	c := s.cfg.Get().ShareMouse
	return shareLine{T: "ptr", N: c.Pointer, TS: c.PointerAt}, c.PointerAt > 0
}

// sharePointerTell sends this PC's choice to every Windows PC connected now.
func (s *Server) sharePointerTell() {
	m, ok := s.sharePointerLine()
	if !ok {
		return
	}
	links, ins := s.sharePointerLinks()
	for id, l := range links {
		if s.shareAroundID(id) {
			l.send(m)
		}
	}
	for id, in := range ins {
		if s.shareAroundID(id) {
			in.write(m)
		}
	}
}

// sharePointerHeard: PC id says what was set there.
func (s *Server) sharePointerHeard(id string, m shareLine) {
	if m.TS <= 0 || m.N < 0 || m.N > platform.PointerSizeMax || !s.shareAroundID(id) {
		return
	}
	p := &s.smState().ptr
	p.mu.Lock()
	if p.heard == nil {
		p.heard = map[string]pointerSaid{}
	}
	p.heard[id] = pointerSaid{n: m.N, at: m.TS, seen: s.now()}
	p.mu.Unlock()
	s.sharePointerApply()
	s.sharePublish()
}

// sharePointerLinks: the PCs connected now, by the links this one made and the ones made to it.
func (s *Server) sharePointerLinks() (map[string]*pcLink, map[string]*shareInSession) {
	st := s.smState()
	links, ins := map[string]*pcLink{}, map[string]*shareInSession{}
	st.mu.Lock()
	for id, l := range st.links {
		if pc, ok := l.(*pcLink); ok {
			links[id] = pc
		}
	}
	for id, in := range st.ins {
		ins[id] = in
	}
	st.mu.Unlock()
	for id, l := range links {
		if !l.connected() {
			delete(links, id)
		}
	}
	return links, ins
}

// sharePointerApply brings this PC's pointer, and the phone the mouse is on, in line with what holds now. It runs on
// every change and once a second (shareReconcile), which is also what ends a size after its link has gone.
func (s *Server) sharePointerApply() {
	st := s.smState()
	if s.opt.Demo || !st.host.Supported() {
		return
	}
	links, ins := s.sharePointerLinks()
	now, cfg, paused := s.now(), s.cfg.Get().ShareMouse, s.paused()
	p := &st.ptr
	p.mu.Lock()
	if p.over {
		p.mu.Unlock()
		return
	}
	if !p.cleaned {
		p.cleaned = true
		if err := resetPointerSize(); err != nil {
			logf("sharemouse: %v", err)
		}
	}
	for id, h := range p.heard {
		if links[id] != nil || ins[id] != nil {
			h.seen = now
			p.heard[id] = h
		} else if now.Sub(h.seen) > sharePointerGrace {
			delete(p.heard, id)
		}
	}
	if len(links) > 0 || len(ins) > 0 || p.phones.Load() {
		p.linked = now
	}
	n, _ := p.choice(cfg)
	if paused || p.linked.IsZero() || now.Sub(p.linked) > sharePointerGrace {
		n = 0
	}
	changed := s.sharePointerShow(p, n)
	p.mu.Unlock()
	if changed {
		s.sharePointerPhones()
	}
}

// sharePointerShow sets this PC's own pointer (p.mu is held); false when it is so already.
func (s *Server) sharePointerShow(p *sharePointerState, n int) bool {
	if int(p.now.Load()) == n {
		return false
	}
	p.now.Store(int32(n))
	var err error
	if n == 0 {
		err = resetPointerSize()
		logf("sharemouse: the pointer has each device's own size again")
	} else {
		err = setPointerSize(n)
		logf("sharemouse: the pointer has size %d on every connected device", n)
	}
	if err != nil {
		logf("sharemouse: %v", err)
	}
	return true
}

// sharePointerPhones tells the phone the mouse is on; the others hear it when it arrives there.
func (s *Server) sharePointerPhones() {
	st := s.smState()
	st.mu.Lock()
	var all []shareSink
	for _, l := range st.links {
		all = append(all, l)
	}
	st.mu.Unlock()
	for _, l := range all {
		switch l := l.(type) {
		case *appLink:
			if l.entered.Load() {
				if c := l.conn(); c != nil {
					c.pointerSize(int(st.ptr.now.Load()))
				}
			}
		case *phoneLink:
			if ps := l.session(); ps != nil && l.entered.Load() {
				ps.resize()
			}
		}
	}
}

// sharePointerEnd: Orbithread quits; this PC's own size comes back now and nothing changes it any more.
func (s *Server) sharePointerEnd() {
	p := &s.smState().ptr
	p.mu.Lock()
	defer p.mu.Unlock()
	p.over = true
	s.sharePointerShow(p, 0)
}
