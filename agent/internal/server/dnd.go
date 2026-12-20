// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
)

// Do Not Disturb on this PC (docs/PROTOCOL.md 25.3): one quiet state, on while
//   - the quiet hours of phone notifications run, or they are paused (popups.quiet), or
//   - Do Not Disturb sync is on (sync.dnd) and this PC follows another device's Do Not Disturb, or its own is on.
//
// While it is on, nothing pops up here (toasts, the call island, AI agents' notifications) except its exceptions
// (config.DNDExceptions: the allowed apps, the calls that still show, repeat callers), a one-time code and a call
// notification; everything else still lands in Orbit's Notifications. AI agents' own quiet hours (agents.quiet) are
// separate and stay as they are. Until 5.1 focus sessions did this, with the exceptions as "Allowed during focus";
// the "focus" Home shortcut and voice command now pause Do Not Disturb for dndPause, or resume it.

const (
	repeatWindow = 3 * time.Minute // a second call from the same number within this gets through
	smsApp       = "sms"           // the phones' text messages in the exceptions' apps
	dndPause     = time.Hour       // how long the "focus" shortcut and voice command pause notifications
)

// ringSeen is an incoming call this PC heard of.
type ringSeen struct {
	phone, call, digits string
	at                  time.Time
}

// dndPolicy is what still reaches this PC while Do Not Disturb is on.
type dndPolicy struct {
	apps   []string // packages whose mirrored notifications pop up
	calls  string   // all | starred | none
	repeat bool     // a second call from the same number within repeatWindow gets through
}

func policyOf(f config.DNDExceptions) dndPolicy {
	return dndPolicy{apps: slices.Clone(f.AllowApps), calls: f.CallPolicy(), repeat: f.Repeat()}
}

// allowsApp: an app's notifications pop up during Do Not Disturb.
func (p dndPolicy) allowsApp(pkg string) bool { return pkg != "" && slices.Contains(p.apps, pkg) }

// allowsCall: a call from number (starred: a starred contact) shows during Do Not Disturb — every call, starred
// contacts, or none; and with repeat, anyone calling again within repeatWindow (earlier: the calls heard before).
func (p dndPolicy) allowsCall(number string, starred bool, earlier []ringSeen, now time.Time) bool {
	switch p.calls {
	case config.CallsAll:
		return true
	case config.CallsStarred:
		if starred {
			return true
		}
	}
	d := digitsOf(number)
	return p.repeat && d != "" && slices.ContainsFunc(earlier, func(r ringSeen) bool {
		return now.Sub(r.at) <= repeatWindow && !r.at.After(now) && sameDigits(r.digits, d)
	})
}

// dndOn: Do Not Disturb is on for this PC now (see the top of this file).
func (s *Server) dndOn() bool {
	c := s.cfg.Get()
	return s.quietNow(c, s.opt.Now()) || s.followsDND(c)
}

// followsDND: with Do Not Disturb sync on, another device's Do Not Disturb keeps this PC quiet, or this PC's own
// Do Not Disturb is on (as last read: watchSync).
func (s *Server) followsDND(c config.Config) bool {
	if !c.Sync.DND {
		return false
	}
	s.sync.mu.Lock()
	defer s.sync.mu.Unlock()
	return s.sync.follow != nil || s.sync.dndKnown && s.sync.dnd
}

// dndLets: a phone notification of pkg (category, text) may pop up now as far as Do Not Disturb goes: always while
// it is off; while it is on, a call, a one-time code or an excepted app.
func (s *Server) dndLets(pkg, category, text string) bool {
	if !s.dndOn() {
		return true
	}
	return category == catCall || otpCode(text) != "" || policyOf(s.cfg.Get().DND).allowsApp(pkg)
}

// dndSeenApp remembers an app that sent a notification, for the exceptions' list of apps (GET /api/dnd/apps).
func (s *Server) dndSeenApp(pkg, app string) {
	if pkg == "" || !config.ValidDNDApp(pkg) {
		return
	}
	st := s.p25()
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.apps) >= 200 && st.apps[pkg] == "" {
		return
	}
	if st.apps == nil {
		st.apps = map[string]string{}
	}
	st.apps[pkg] = cmp.Or(cleanLabel(app, 48), st.apps[pkg], pkg)
}

// dndHoldsCall decides whether a phone's call stays off this PC (no island, no toast) during Do Not Disturb, and
// remembers incoming calls for "repeat callers". A held call stays held until it ends.
func (s *Server) dndHoldsCall(phone string, b model.CallBody) bool {
	on := s.dndOn()
	policy := policyOf(s.cfg.Get().DND)
	st := s.p25()
	now := s.now()
	st.mu.Lock()
	defer st.mu.Unlock()
	if b.State == model.CallIdle {
		delete(st.held, phone)
		return false
	}
	if id, ok := st.held[phone]; ok && (id == b.CallID || b.CallID == "") {
		return true
	}
	if !b.Incoming || b.State != model.CallRinging {
		return false
	}
	st.rings = slices.DeleteFunc(st.rings, func(r ringSeen) bool { return now.Sub(r.at) > repeatWindow })
	earlier := slices.DeleteFunc(slices.Clone(st.rings), func(r ringSeen) bool { return r.phone == phone && r.call == b.CallID })
	if !slices.ContainsFunc(st.rings, func(r ringSeen) bool { return r.phone == phone && r.call == b.CallID }) {
		st.rings = append(st.rings, ringSeen{phone: phone, call: b.CallID, digits: digitsOf(b.Number), at: now})
	}
	if !on {
		return false
	}
	starred := b.Starred || s.contactStarred(phone, b.Number)
	if policy.allowsCall(b.Number, starred, earlier, now) {
		return false
	}
	if st.held == nil {
		st.held = map[string]string{}
	}
	st.held[phone] = b.CallID
	logf("do not disturb: kept a call off this PC")
	return true
}

// dndHidesCall: phone's current call is held off this PC (call_island.go).
func (s *Server) dndHidesCall(phone string) bool {
	st := s.p25()
	st.mu.Lock()
	defer st.mu.Unlock()
	_, ok := st.held[phone]
	return ok
}

// contactStarred: number is a starred contact in phone's synced contacts.
func (s *Server) contactStarred(phone, number string) bool {
	d := digitsOf(number)
	if d == "" {
		return false
	}
	s.cts.mu.Lock()
	defer s.cts.mu.Unlock()
	b := s.cts.m[phone]
	if b == nil {
		return false
	}
	for i, ds := range b.digits {
		if b.contacts[i].Starred && slices.ContainsFunc(ds, func(x string) bool { return sameDigits(x, d) }) {
			return true
		}
	}
	return false
}

// pauseDND pauses phone notifications for dndPause (on), or ends the pause (off): what the "focus" Home shortcut
// and the "focus on" / "focus off" voice commands do since 5.1. The quiet hours are left as they are.
func (s *Server) pauseDND(on bool) error {
	now := s.opt.Now()
	_, err := s.cfg.Update(func(c *config.Config) error {
		if on {
			u := now.Add(dndPause).UTC()
			c.Popups.Quiet.Until = &u
		} else {
			c.Popups.Quiet.Until = nil
		}
		return nil
	})
	if err == nil {
		s.observeQuiet()
	}
	return err
}

// stopDND turns Do Not Disturb off by hand with Do Not Disturb sync on: here (the pause, today's quiet hours, the OS
// switch where Orbit can) and, by telling them, on every device.
func (s *Server) stopDND() error {
	now := s.now()
	st := &s.sync
	st.mu.Lock()
	own := dndSettable() && st.dnd
	st.follow, st.quiet, st.dndAt = nil, false, now
	if own {
		st.appliedDND = now // said once, below
	}
	st.mu.Unlock()
	s.endQuiet()
	var err error
	if own && !s.opt.Demo {
		err = dndSet(false)
	}
	s.devicesChanged()
	s.sendDND(s.cfg.Get(), false, now)
	return err
}

// dndPaused: phone notifications are paused now (popups.quiet.until).
func (s *Server) dndPaused() bool { return s.cfg.Get().Popups.Quiet.Paused(s.opt.Now()) }

// ToggleDND is the Home / island shortcut "focus": Do Not Disturb for an hour, or end that. With Do Not Disturb sync
// on it is one switch for every device: off when it's on here for any reason.
func (s *Server) ToggleDND() error {
	if s.cfg.Get().Sync.DND && s.dndOn() {
		return s.stopDND()
	}
	return s.pauseDND(!s.dndPaused())
}

// getDNDApps: GET /api/dnd/apps (local) — the apps whose notifications reached this PC, for picking the exceptions.
func (s *Server) getDNDApps(w http.ResponseWriter, r *http.Request) {
	type app struct {
		Pkg string `json:"pkg"`
		App string `json:"app"`
	}
	seen := map[string]string{smsApp: "Text messages"}
	s.feedMu.Lock()
	for _, it := range s.feed {
		if it.Pkg != "" && config.ValidDNDApp(it.Pkg) && seen[it.Pkg] == "" {
			seen[it.Pkg] = cmp.Or(cleanLabel(it.App, 48), it.Pkg)
		}
	}
	s.feedMu.Unlock()
	st := s.p25()
	st.mu.Lock()
	for p, n := range st.apps {
		seen[p] = cmp.Or(seen[p], n)
	}
	st.mu.Unlock()
	out := make([]app, 0, len(seen))
	for p, n := range seen {
		out = append(out, app{p, n})
	}
	slices.SortFunc(out, func(a, b app) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.App), strings.ToLower(b.App)), cmp.Compare(a.Pkg, b.Pkg))
	})
	writeJSON(w, http.StatusOK, map[string]any{"apps": out})
}
