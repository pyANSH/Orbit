// SPDX-License-Identifier: GPL-3.0-or-later

package server

// Which of the user's computers is in use now (docs/PRESENCE.md 5, PROTOCOL 40). A PC, a laptop and a server are all
// computers (auth.IsPC): each paired one that is online and reachable the way heavy work is (Tailscale or a pinned
// home-network peer, workWay) is asked how long it has had no keyboard or mouse input, side by side and for at most
// computersWait; one that doesn't answer in time is left out. One that answers but can't tell (an older Orbithread, a
// system whose idle time can't be read) still gets agents' messages while no computer known to be in use. The computer with the most recent input, this one
// included, is the one in use, unless none had any for presenceIdleOnly. An agent's message for all devices then shows
// on that computer only (and on the phones, as always), and presence says the user is at a computer.
//
//	GET /api/x/v1/idle (a paired computer, over the home network or Tailscale) → {idleSec, kind, name}

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
)

const (
	idlePath        = "/api/x/v1/idle"
	computersWait   = 1500 * time.Millisecond // the longest the others are waited for
	computersFresh  = 5 * time.Second         // their answers serve this long
	computersRate   = 60                      // idle questions a paired computer may ask a minute
	computersAnswer = 4 << 10
	computersDesk   = time.Minute // how long presence's "their phone lies at this desk" also decides where messages show
)

// ActiveComputer is the computer in use: Presence.activeComputer.
type ActiveComputer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // pc | laptop | server
	IdleSec int    `json:"idleSec"`
	Here    bool   `json:"here"` // this computer
}

// idleAnswer is a computer's answer to GET /api/x/v1/idle.
type idleAnswer struct {
	IdleSec int    `json:"idleSec"` // -1: it can't tell (a server without a desktop)
	Kind    string `json:"kind"`
	Name    string `json:"name"`
}

// peerIdle is another computer's answer, when it came.
type peerIdle struct {
	id, name, kind string
	idle           time.Duration
	unknown        bool // it answered, and can't tell: idle says nothing
}

type computersState struct {
	mu    sync.Mutex // held while the others are asked: callers at the same moment share one round
	at    time.Time  // the last round (time.Now)
	peers []peerIdle

	desk atomic.Int64 // Unix ns: when presence last put the user here by their phone alone; 0 = it doesn't
}

var computersOf sync.Map // *Server → *computersState

func (s *Server) computers() *computersState {
	v, _ := computersOf.LoadOrStore(s, &computersState{})
	return v.(*computersState)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET "+idlePath, s.computerOnly(s.linkIdle))
	})
}

// computerOnly lets in only a paired computer (a PC, laptop or server; never a phone), over the home network or
// Tailscale, at most computersRate times a minute.
func (s *Server) computerOnly(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, ok := remoteIP(r)
		if via := viaOf(r); !ok || via != viaLAN && (via != "" || !IsTailscale(ip)) {
			writeErr(w, http.StatusForbidden, "this comes over the home network or Tailscale only")
			return
		}
		p, ok := s.authenticate(w, r, false)
		if !ok {
			return
		}
		d, found := s.cfg.Get().Device(p.DeviceID)
		switch {
		case p.Local || !found || !d.Agent() || s.opt.Demo:
			writeErr(w, http.StatusForbidden, "this is for your paired computers only")
			return
		case s.paused(): // PROTOCOL 48: a paused Orbit takes nothing from other devices
			s.refusePaused(w)
			return
		case !s.rateKey(w, "idle:"+d.ID, computersRate):
			return
		}
		h(w, r.WithContext(auth.WithPeer(r.Context(), p)))
	})
}

// idleKnown: idle, what userIdle just said, is true: a system that can't tell says 0.
func (s *Server) idleKnown(idle time.Duration) bool {
	return idle > 0 || s.opt.IdleKnown == nil || s.opt.IdleKnown()
}

// linkIdle: GET /api/x/v1/idle → how long this computer has had no input, and what it is.
func (s *Server) linkIdle(w http.ResponseWriter, _ *http.Request) {
	cfg := s.cfg.Get()
	idle := -1
	if d := s.userIdle(); s.idleKnown(d) {
		idle = int(d / time.Second)
	}
	writeJSON(w, http.StatusOK, idleAnswer{IdleSec: idle, Kind: cmp.Or(cfg.Kind, "pc"), Name: cfg.Name})
}

// computersToAsk are the paired computers that may be asked now: paired both ways, online, with an address.
func (s *Server) computersToAsk() []config.Device {
	if s.reg == nil || s.opt.Demo {
		return nil
	}
	var out []config.Device
	for _, d := range s.workPaired() {
		if r, ok := s.reg.Device(d.ID); ok && r.Online && r.Host != "" && r.Source != "self" {
			out = append(out, d)
		}
	}
	return out
}

// peerIdles asks the other computers how long they've been idle, unless they were asked less than fresh ago; the ones
// that didn't answer are left out, the ones that answered and can't tell are unknown.
func (s *Server) peerIdles(ctx context.Context, fresh time.Duration) []peerIdle {
	devs := s.computersToAsk()
	if len(devs) == 0 {
		return nil
	}
	st := s.computers()
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.at.IsZero() && time.Since(st.at) < fresh {
		age := time.Since(st.at)
		out := slices.Clone(st.peers)
		for i := range out {
			out[i].idle += age
		}
		return out
	}
	caller := ctx
	ctx, cancel := context.WithTimeout(ctx, computersWait)
	defer cancel()
	got := make([]*peerIdle, len(devs))
	var wg sync.WaitGroup
	for i, d := range devs {
		wg.Go(func() {
			var a idleAnswer
			if err := s.workDo(ctx, http.MethodGet, d.ID, idlePath, "", nil, computersAnswer, &a); err != nil {
				no, refused := errors.AsType[workRefused](err) // an older Orbithread has no such route
				if refused && (no.code == http.StatusNotFound || no.code == http.StatusMethodNotAllowed) {
					got[i] = &peerIdle{id: d.ID, unknown: true}
				}
				return
			}
			if a.IdleSec < 0 {
				got[i] = &peerIdle{id: d.ID, unknown: true}
				return
			}
			kind := a.Kind // what it says it is: one paired over the home network by an older Orbithread is stored as a PC
			if !auth.IsPC(kind) {
				kind = cmp.Or(d.Kind, "pc")
			}
			got[i] = &peerIdle{id: d.ID, name: cmp.Or(d.Name, a.Name), kind: kind, idle: time.Duration(a.IdleSec) * time.Second}
		})
	}
	wg.Wait()
	var out []peerIdle
	for _, p := range got {
		if p != nil {
			out = append(out, *p)
		}
	}
	if caller.Err() == nil { // else it was the caller that left, not the others that didn't answer
		st.at, st.peers = time.Now(), out
	}
	return slices.Clone(out)
}

// lastUsedComputer is the computer with the most recent keyboard or mouse input, this one included (it wins a tie);
// nil when none had any for presenceIdleOnly. It waits for the others at most computersWait. When this one can't tell
// (a server without a desktop), it counts only while no other computer is in use.
func (s *Server) lastUsedComputer(ctx context.Context) *ActiveComputer {
	a, _ := s.lastUsedWithin(ctx, computersFresh)
	return a
}

// lastUsedWithin is lastUsedComputer with the others' answers of up to fresh ago. unsure: the computers that answered
// and can't tell, when no computer is known to be in use (the user may be at one of them).
func (s *Server) lastUsedWithin(ctx context.Context, fresh time.Duration) (a *ActiveComputer, unsure []string) {
	cfg := s.cfg.Get()
	idle := s.userIdle()
	known := s.idleKnown(idle)
	selfKnown := known
	best := ActiveComputer{ID: cfg.ID, Name: cfg.Name, Kind: cmp.Or(cfg.Kind, "pc"), Here: true}
	for _, p := range s.peerIdles(ctx, fresh) {
		if p.unknown {
			unsure = append(unsure, p.id)
			continue
		}
		if p.idle < idle || !known && p.idle < presenceIdleOnly {
			known = true
			best, idle = ActiveComputer{ID: p.id, Name: p.name, Kind: p.kind}, p.idle
		}
	}
	if idle >= presenceIdleOnly {
		// No input for a while, but presence just found their phone at this desk: they're here.
		if at := s.computers().desk.Load(); at != 0 && time.Since(time.Unix(0, at)) < computersDesk {
			return s.selfInUse(), nil
		}
		return nil, unsure
	}
	best.IdleSec = int(idle / time.Second)
	if !best.Here || selfKnown {
		unsure = nil
	}
	return &best, unsure
}

// selfInUse is this computer as the one in use.
func (s *Server) selfInUse() *ActiveComputer {
	cfg := s.cfg.Get()
	return &ActiveComputer{ID: cfg.ID, Name: cfg.Name, Kind: cmp.Or(cfg.Kind, "pc"), IdleSec: int(s.userIdle() / time.Second), Here: true}
}

// agentRoute is where an agent's message for all devices shows: on this computer (here), on others (to), or on
// none; the phones get it in every case. What no other computer takes shows here after all (sendToComputer).
type agentRoute struct {
	here bool
	to   []string
}

// agentRouteNow is agentRoute for the computer in use now.
func (s *Server) agentRouteNow() agentRoute {
	return s.routeFor(s.lastUsedWithin(context.Background(), computersFresh))
}

// routeFor is the route to computer a. nil, no computer is in use: the phones, and the computers that can't tell
// (unsure). Here too, as ever, when this is the
// user's only computer or no phone is paired: there is no other place it could be meant for.
func (s *Server) routeFor(a *ActiveComputer, unsure []string) agentRoute {
	switch {
	case a == nil:
		phone := slices.ContainsFunc(s.cfg.Get().Devices, func(d config.Device) bool { return !d.Agent() })
		return agentRoute{here: !phone || len(s.workPaired()) == 0, to: unsure}
	case a.Here:
		return agentRoute{here: true, to: unsure}
	}
	return agentRoute{to: []string{a.ID}}
}

// computerWord is how a kind of computer is named to the user and to agents.
func computerWord(kind string) string {
	switch kind {
	case "laptop", "server":
		return kind
	}
	return "PC"
}
