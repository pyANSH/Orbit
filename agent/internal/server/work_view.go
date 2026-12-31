// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
)

// Settings' side of heavy work (PROTOCOL 61): the Processing device, each kind's own choice (Advanced), and the paired
// computers (PCs, laptops, servers) it could run on.
//
//	GET /api/work/local (local) → workView
//	PUT /api/work/local (local) {device?: "" | "auto" | id, where?: {kind: "" | "here" | "auto" | id}, order?: [id], out?: [id],
//	                             noClaude?: bool} → workView (400 with the reason a choice is refused)

const workLookOld = 5 * time.Second // while the page is open the devices are asked again when what's known is older

// workKindsOn are the kinds that can run elsewhere.
var workKindsOn = config.WorkKinds

type workView struct {
	Device  string           `json:"device"` // the Processing device: "" this computer, "auto", else a device's id
	Kinds   []workKindView   `json:"kinds"`
	Devices []workDeviceView `json:"devices"`
	Here    workOffer        `json:"here"` // this computer
	Name    string           `json:"name"`
	Auto    bool             `json:"auto"` // this Orbithread knows Automatic
	// NoClaude: Claude is kept out of dictations, meetings and questions, here and for other devices
	NoClaude bool `json:"noClaude"`
}

type workKindView struct {
	ID        string    `json:"id"`
	Where     string    `json:"where"`     // its own choice: "" the same as the Processing device, "here", "auto", else a device's id
	Effective string    `json:"effective"` // where it runs: "" this computer, "auto", else a device's id
	Last      *workLast `json:"last,omitempty"`
}

// workDeviceView is a paired computer (a PC, laptop or server) as a place for heavy work.
type workDeviceView struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	OS      string   `json:"os,omitempty"`
	Known   bool     `json:"known"` // it has been asked what it offers
	Can     []string `json:"can"`   // the kinds that can run on it now
	Why     string   `json:"why,omitempty"`
	Via     string   `json:"via,omitempty"`   // "lan" or "tailscale"
	Relay   bool     `json:"relay,omitempty"` // Tailscale goes through a relay now: slower
	RTT     int      `json:"rtt,omitempty"`   // ms there and back
	Offer   any      `json:"offer,omitempty"`
	Resting bool     `json:"resting,omitempty"` // it failed a moment ago
	Out     bool     `json:"out,omitempty"`     // left out of Automatic
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET "+workPath+"/local", s.localOnly(s.getWorkLocal))
		s.mux.Handle("PUT "+workPath+"/local", s.localOnly(s.putWorkLocal))
	})
}

var workLooking atomic.Bool

// workAble is why device p can't run kind ("" = it can).
func workAble(p workPeer, kind string) string {
	switch {
	case p.err != "":
		return p.err
	case kind == config.WorkPrompts:
		if !p.offer.Claude {
			return "Claude Code isn't on it, or Claude is kept out there"
		}
	case kind == config.WorkJobs: // its saved commands are asked for when a job starts (work_jobs.go)
	case len(p.offer.Models) == 0:
		return "no speech model is on it: get one there, in Settings → Voice"
	}
	return ""
}

func (s *Server) workViewNow() workView {
	cfg := s.cfg.Get()
	v := workView{Device: cfg.Voice.Work.Device, Kinds: []workKindView{}, Devices: []workDeviceView{}, Here: s.workHere(), Name: s.cfg.Name(), Auto: true, NoClaude: cfg.Voice.Work.NoClaude}
	v.Here.Allowed = true
	a := s.workAsks()
	a.mu.Lock()
	for _, k := range workKindsOn {
		kv := workKindView{ID: k, Where: cfg.Voice.Work.Where(k), Effective: cfg.Voice.Work.Effective(k)}
		if l, ok := a.last[k]; ok {
			kv.Last = &l
		}
		v.Kinds = append(v.Kinds, kv)
	}
	a.mu.Unlock()
	for _, d := range s.workPaired() {
		p, known := s.workKnown(d.ID)
		dv := workDeviceView{ID: d.ID, Name: d.Name, Kind: d.Kind, OS: d.OS, Known: known, Can: []string{}, Why: p.err, Via: p.via, Relay: p.relay,
			RTT: int(p.rtt.Milliseconds()), Resting: time.Now().Before(p.down),
			Out: slices.Contains(cfg.Voice.Work.Out, d.ID)}
		if known && !p.at.IsZero() {
			for _, k := range workKindsOn {
				if why := workAble(p, k); why == "" {
					dv.Can = append(dv.Can, k)
				} else if dv.Why == "" {
					dv.Why = why
				}
			}
			if p.err == "" && len(dv.Can) > 0 {
				dv.Why = "" // it does some of them
			}
			if p.err == "" {
				dv.Offer = p.offer
			}
		}
		v.Devices = append(v.Devices, dv)
	}
	// in the order Automatic tries them (the first kind's; all are ranked by the same speed), the others after
	rank := append(slices.Clone(cfg.Voice.Work.Order), s.workRanked(workKindsOn[0])...)
	place := func(d workDeviceView) int {
		if i := slices.Index(rank, d.ID); i >= 0 {
			return i
		}
		return len(rank)
	}
	slices.SortStableFunc(v.Devices, func(a, b workDeviceView) int { return place(a) - place(b) })
	return v
}

func (s *Server) getWorkLocal(w http.ResponseWriter, _ *http.Request) {
	old := false
	for _, d := range s.workPaired() {
		if p, ok := s.workKnown(d.ID); !ok || time.Since(p.at) > workLookOld {
			old = true
		}
	}
	if old && !s.opt.Demo && workLooking.CompareAndSwap(false, true) { // the page asks again in a moment
		go func() {
			defer workLooking.Store(false)
			s.workLookAll(context.Background())
		}()
	}
	writeJSON(w, http.StatusOK, s.workViewNow())
}

func (s *Server) putWorkLocal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Device *string           `json:"device"`
		Where  map[string]string `json:"where"`
		Order  []string          `json:"order"`
		Out    []string          `json:"out"`

		NoClaude *bool `json:"noClaude"`
	}
	if !decode(w, r, &in) {
		return
	}
	cur := s.cfg.Get().Voice.Work
	for _, id := range slices.Concat(in.Order, in.Out) {
		if d, ok := s.cfg.Get().Device(id); !ok || !d.Agent() {
			writeErr(w, http.StatusBadRequest, "not one of your paired computers")
			return
		}
	}
	// check asks device where (a paired computer's id) whether it takes kind ("" any of them); false: refused, written
	check := func(where, kind string) bool {
		d, ok := s.cfg.Get().Device(where)
		if !ok || !d.Agent() || d.OutToken == "" {
			writeErr(w, http.StatusBadRequest, "not one of your paired computers")
			return false
		}
		p := s.workLookAt(r.Context(), where)
		if p.denied && s.winPeer(where) {
			writeJSON(w, http.StatusForbidden, refusal{Error: p.err, Perm: auth.PermWork, PC: &refuseBy{d.ID, d.Name}})
			return false
		}
		why := p.err
		if kind != "" {
			why = workAble(p, kind)
		} else if why == "" && !slices.ContainsFunc(workKindsOn, func(k string) bool { return workAble(p, k) == "" }) {
			why = workAble(p, config.WorkDictation)
		}
		if why != "" {
			writeErr(w, http.StatusBadRequest, d.Name+": "+why)
			return false
		}
		return true
	}
	if in.Device != nil {
		if dev := *in.Device; dev != config.WorkHere && dev != config.WorkThis && dev != config.WorkAuto && dev != cur.Device && !check(dev, "") {
			return
		}
	}
	for kind, where := range in.Where {
		if !slices.Contains(workKindsOn, kind) {
			writeErr(w, http.StatusBadRequest, "unknown kind of work")
			return
		}
		if where == config.WorkSame || where == config.WorkThis || where == config.WorkAuto || where == cur.Where(kind) {
			continue
		}
		if !check(where, kind) {
			return
		}
	}
	if _, err := s.cfg.Update(func(c *config.Config) error {
		if in.Device != nil {
			c.Voice.Work.SetDevice(*in.Device)
		}
		for kind, where := range in.Where {
			c.Voice.Work.Set(kind, where)
		}
		c.Voice.Work.SetLists(in.Order, in.Out)
		if in.NoClaude != nil {
			c.Voice.Work.NoClaude = *in.NoClaude
		}
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.workKick()
	writeJSON(w, http.StatusOK, s.workViewNow())
}
