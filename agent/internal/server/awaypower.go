// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"time"

	"orbit/internal/model"
)

// The away rule (docs/stories/2026-12-23-home-settings-permissions.md S5): this PC stays awake (the display may
// sleep) so it can be reached, and lets the OS sleep it again only once the user has been away with nothing going on
// here — no agent at work, nobody viewing the screen, nothing playing, Coding mode off — for awaySleepAfter. Orbit
// itself never sleeps or shuts the PC down for it: the OS's own sleep timer does, once the hold is gone.
const (
	awaySleepAfter = 10 * time.Minute
	awayEvery      = time.Minute
)

// awaySignals is what the rule looks at, read once a minute.
type awaySignals struct {
	Away   bool // presence: the user isn't at this PC (no input, the phone not at the desk)
	Agents bool // an AI agent session is at work here
	Screen bool // the screen is in use: someone views it from another device, or something plays
	Coding bool // Coding mode is on
}

// busy: something here still needs the PC.
func (a awaySignals) busy() bool { return a.Agents || a.Screen || a.Coding }

// awayRule remembers since when the PC has been quiet (the user away, nothing going on).
type awayRule struct {
	quietSince time.Time
}

// hold reports whether the PC must stay awake now; quiet for awaySleepAfter lets it sleep.
func (r *awayRule) hold(sig awaySignals, now time.Time) bool {
	if !sig.Away || sig.busy() {
		r.quietSince = time.Time{}
		return true
	}
	if r.quietSince.IsZero() || now.Before(r.quietSince) {
		r.quietSince = now
	}
	return now.Sub(r.quietSince) < awaySleepAfter
}

// awaySignalsNow reads the signals. Presence (which may ask the phone to measure, ≤ 10 s) is read only when nothing
// else keeps the PC awake and input stopped a while ago.
func (s *Server) awaySignalsNow(ctx context.Context) awaySignals {
	sig := awaySignals{Agents: s.deckWorking() > 0, Screen: s.Viewers() > 0, Coding: s.coding().eng.State().On}
	if !sig.busy() {
		if m := s.nowPlaying(); m != nil && m.State == model.MediaPlaying {
			sig.Screen = true
		}
	}
	if sig.busy() {
		return sig
	}
	if s.userIdle() >= agentAwayAfter {
		pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		sig.Away = !s.presenceHere(pctx).AtPC // away from this computer: at another one it still saves power
		cancel()
	}
	return sig
}

// watchAwayPower applies the away rule once a minute until ctx ends, then lets the PC sleep again.
func (s *Server) watchAwayPower(ctx context.Context) {
	if s.opt.AwayAwake == nil {
		return
	}
	var rule awayRule
	held, set := false, false
	apply := func(on bool) {
		if set && on == held {
			return
		}
		if err := s.opt.AwayAwake(on); err != nil {
			if !set {
				logf("away rule: couldn't keep the PC awake: %v", err)
			}
			set = true // tried: don't log this every minute
			held = on
			return
		}
		set, held = true, on
		if on {
			logf("away rule: the PC stays awake (the display may sleep)")
		} else {
			logf("away rule: you're away and nothing runs here for %s: the PC may sleep", awaySleepAfter)
		}
	}
	tick := time.NewTicker(awayEvery)
	defer tick.Stop()
	for {
		apply(rule.hold(s.awaySignalsNow(ctx), s.opt.Now()))
		select {
		case <-ctx.Done():
			if held {
				s.opt.AwayAwake(false)
			}
			return
		case <-tick.C:
		}
	}
}
