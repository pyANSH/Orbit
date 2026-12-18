// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"sync"
	"time"

	"orbit/internal/model"
	"orbit/internal/platform"
)

// A PC woken over the network comes up with its screen off, and goes to sleep again two minutes later: Windows
// takes a wake nobody touched a key for as one nobody is there for ("System unattended sleep timeout"). The PC
// that sent the wake packet knows better. Its mouse link to the woken PC says so as soon as it stands ("woke",
// understood from "hello" v shareHelloWoke on), and that PC turns its screen on and counts somebody as present
// (platform.WakeDisplay).
//
// The line is sent on the link that stands when the packet goes out, which lights the screen of a PC that was
// awake with its display off, and on every link to that PC that comes up in the next wokeFor: the first may be a
// dead one that hasn't been found out yet. Hearing it twice does nothing more.

// shareHelloWoke: "hello" v from this version on: "woke" is understood.
const shareHelloWoke = 5

const (
	// wokeFor: a link to a PC that comes up this long after its wake packet is told.
	wokeFor = 3 * time.Minute
	// wokeApart: "woke" lines closer together than this are one.
	wokeApart = 3 * time.Second
	// wokeLook, wokeLookFor: how often and for how long this PC looks for one it just woke. The usual discovery
	// round found a woken PC only 40 s after it was up, a third of the two minutes Windows gives it.
	wokeLook    = 3 * time.Second
	wokeLookFor = 90 * time.Second
)

// wakeDisplay is the operating system's part; tests replace it.
var wakeDisplay = platform.WakeDisplay

type wokeState struct {
	mu    sync.Mutex
	at    map[string]time.Time // device id → when this PC sent its wake packet
	look  map[string]bool      // device id → this PC is looking for it (shareWokeLook)
	heard time.Time            // when this PC last turned its screen on for a "woke"
}

var wokeStates sync.Map // *Server → *wokeState

func (s *Server) wokeSt() *wokeState {
	v, _ := wokeStates.LoadOrStore(s, &wokeState{at: map[string]time.Time{}, look: map[string]bool{}})
	return v.(*wokeState)
}

// shareWoke notes that a wake packet just went to device id, and tells the link to it that stands.
func (s *Server) shareWoke(id string) {
	if id == "" {
		return
	}
	w := s.wokeSt()
	w.mu.Lock()
	w.at[id] = s.now()
	looking := w.look[id]
	w.look[id] = true
	w.mu.Unlock()
	st := s.smState()
	st.mu.Lock()
	l, _ := st.links[id].(*pcLink)
	st.mu.Unlock()
	if l != nil {
		s.shareWokeTell(l)
	}
	if !looking && !s.opt.Demo {
		go s.shareWokeLook(id)
	}
}

// shareWokeLook looks for the PC this one just woke every wokeLook, until it answers or wokeLookFor is over, so
// the mouse link (and with it "woke") stands seconds after the PC is up.
func (s *Server) shareWokeLook(id string) {
	w := s.wokeSt()
	defer func() {
		w.mu.Lock()
		delete(w.look, id)
		w.mu.Unlock()
	}()
	if s.reg == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), wokeLookFor)
	defer cancel()
	t := time.NewTicker(wokeLook)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.reg.RefreshNow(ctx)
		if d, ok := s.reg.Device(id); ok && d.Online {
			s.shareKick()
			return
		}
	}
}

// shareWokeTell sends "woke" on l when this PC sent its PC a wake packet in the last wokeFor.
func (s *Server) shareWokeTell(l *pcLink) {
	w := s.wokeSt()
	w.mu.Lock()
	at, ok := w.at[l.dev.ID]
	if ok && s.now().Sub(at) > wokeFor {
		delete(w.at, l.dev.ID)
		ok = false
	}
	w.mu.Unlock()
	if ok && l.peerV.Load() >= shareHelloWoke {
		l.send(shareLine{T: "woke"})
	}
}

// shareWokeHeard: the PC named from says it woke this one on purpose.
func (s *Server) shareWokeHeard(from string) {
	if s.opt.Demo {
		return
	}
	w := s.wokeSt()
	w.mu.Lock()
	again := s.now().Sub(w.heard) < wokeApart
	if !again {
		w.heard = s.now()
	}
	w.mu.Unlock()
	if again {
		return
	}
	if err := wakeDisplay(); err != nil {
		logf("wake: %s woke this PC, but its screen couldn't be turned on: %v", from, err)
		return
	}
	logf("wake: %s woke this PC: its screen is on and somebody counts as here", from)
}

// shareDevice is the registry's device id, or false when there is no registry (tests, demo).
func (s *Server) shareDevice(id string) (model.Device, bool) {
	if s.reg == nil {
		return model.Device{}, false
	}
	return s.reg.Device(id)
}
