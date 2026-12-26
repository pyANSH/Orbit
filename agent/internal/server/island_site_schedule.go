// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/url"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// siteDue returns the record to persist for a single new invitation.
// Slots follow the local wall clock, including repeated hours. The minimum
// gap and explicit snooze use elapsed time instead.
func siteDue(site config.IslandSite, now time.Time) (config.IslandSite, time.Time, bool) {
	q := site.Schedule
	if !site.Enabled || !q.Enabled || !q.Valid() {
		return site, time.Time{}, false
	}
	start, end, inside := (config.Quiet{Hours: true, From: q.Start, To: q.End}).Window(now)
	if !inside {
		return site, end, false
	}
	day := start.Format(time.DateOnly)
	if day < site.Day {
		return site, end, false
	}
	if site.Day != day {
		site.Day, site.Count, site.Slot, site.Skip, site.Later = day, 0, 0, false, time.Time{}
	}
	if site.Skip || now.Before(site.Later) {
		return site, end, false
	}
	from, _ := parseHHMM(q.Start)
	to, _ := parseHHMM(q.End)
	// A whole number of minutes divides evenly into 1 to 6 slots in seconds.
	// After midnight, keep counting from the previous evening's start.
	const dayMinutes = 24 * 60
	seconds := ((to - from + dayMinutes) % dayMinutes) * 60 / q.Limit
	elapsed := ((now.Hour()*60+now.Minute()-from+dayMinutes)%dayMinutes)*60 + now.Second()
	slot := from*60 + (elapsed/seconds)*seconds + 1
	if site.Later.IsZero() {
		if site.Count >= q.Limit || site.Slot >= slot || now.Sub(site.Last) < time.Duration(q.GapMinutes)*time.Minute {
			return site, end, false
		}
		site.Count++
	}
	site.Slot, site.Last, site.Later = max(slot, site.Slot), now.UTC(), time.Time{}
	return site, end, true
}

func (s *Server) inviteIslandSite(old, next config.IslandSite, now, end time.Time) {
	spec := old.Spec
	entry, _ := url.Parse(spec.URL) // validated on import and load
	v := &siteInvite{id: spec.ID, card: sitePrefix + config.RandomHex(8), until: minTime(end, now.Add(5*time.Minute)).Round(0),
		end: end, followup: !old.Later.IsZero() && old.Day == next.Day}
	// Reserve only the slot. If Orbit exits before the visibility receipt,
	// a restart skips this slot without charging the daily limit.
	v.before = &old
	next.Last = old.Last
	if !v.followup {
		next.Count--
	}
	if s.saveIslandSite(spec.ID, next) != nil {
		return
	}
	card := platform.IslandCard{ID: v.card, Visible: &v.visible, Kind: "info", Icon: "globe", Title: spec.Name, Text: entry.Host,
		Until: time.Now().Add(v.until.Sub(now)).Round(0), Buttons: []platform.IslandButton{{ID: "open", Label: spec.Title, Primary: true}}}
	if !v.followup && now.Add(20*time.Minute).Before(end) {
		card.Buttons = append(card.Buttons, platform.IslandButton{ID: "later", Label: "In 20 min"})
	}
	card.Buttons = append(card.Buttons, platform.IslandButton{ID: "skip", Label: "Skip today"})
	c := s.cfg.Get()
	if !s.siteAllowed(c, now) || s.siteQuiet(c, now) || !s.showSiteCard(card, func(button string) {
		s.answerIslandSite(v, button)
	}) {
		_ = s.saveIslandSite(spec.ID, old)
		return
	}
	s.sites.invite = v
}

// A higher priority card or privacy change can hide our invitation before
// the Mac draws it. Release an unseen slot, and count a visible one once.
// sites.mu serializes this with edits, revocation, and the next offer.
func (s *Server) settleSiteInvite(v *siteInvite) {
	if v.before == nil {
		return
	}
	site := *v.before
	if v.visible.Load() {
		site = s.cfg.Get().IslandSites[v.id]
		site.Last = s.opt.Now().UTC()
		if !v.followup {
			site.Count++
		}
	}
	if s.saveIslandSite(v.id, site) == nil {
		v.before = nil
	}
}

// Admit an invitation only into an empty queue. Ordinary cards must never
// lose a place to a scheduled prompt.
func (s *Server) showSiteCard(card platform.IslandCard, on func(string)) bool {
	st := s.cardState()
	st.mu.Lock()
	if len(st.list) != 0 {
		st.mu.Unlock()
		return false
	}
	st.list = append(st.list, cardEntry{card, on})
	st.mu.Unlock()
	s.pushCards()
	return true
}

func (s *Server) answerIslandSite(v *siteInvite, button string) {
	s.sites.mu.Lock()
	defer s.sites.mu.Unlock()
	if s.sites.invite != v {
		return
	}
	s.sites.invite = nil
	v.visible.Store(true) // a click can arrive before the next Island tick
	s.settleSiteInvite(v)
	c, now := s.cfg.Get(), s.opt.Now()
	site := c.IslandSites[v.id]
	if !site.Enabled || !site.Schedule.Enabled || !now.Before(v.until) || !s.siteAllowed(c, now) {
		return
	}
	switch button {
	case "open":
		_ = s.startIslandSite(v.id)
		return
	case "later":
		if v.followup || !now.Add(20*time.Minute).Before(v.end) {
			return
		}
		site.Later = now.Add(20 * time.Minute).UTC()
	case "skip":
		site.Skip, site.Later = true, time.Time{}
	default:
		return
	}
	_ = s.saveIslandSite(v.id, site)
}
