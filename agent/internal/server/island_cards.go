// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/platform"
)

// Island cards (docs/SYNC.md 2c): features show short cards on this PC's island — a one-time code, a meeting about
// to start, a timer, an alert, a finished job — and get the clicks on their buttons back.

// islandCardsSet hands the cards to the island; tests replace it.
var islandCardsSet = platform.SetIslandCards

const maxCards = 8

type cardEntry struct {
	card platform.IslandCard
	on   func(buttonID string) // "" = dismissed
}

type islandCards struct {
	mu    sync.Mutex
	list  []cardEntry // most important first
	timer *time.Timer
	push  sync.Mutex // one hand-over to the island at a time, so a stale list never lands after a newer one
}

func (s *Server) cardState() *islandCards { return &s.ext().cards }

// ShowCard shows (or updates, by ID) a card on this PC's island; on gets its button clicks ("" = dismissed). A card
// of an urgent kind (otp, meeting, alert) goes first, others after the ones already there.
func (s *Server) ShowCard(c platform.IslandCard, on func(buttonID string)) {
	if c.ID == "" || s.opt.Demo {
		return
	}
	// PROTOCOL 48: a pause shows nothing but this screen's own screenshots; privacy mode keeps codes off
	if s.paused() && !strings.HasPrefix(c.ID, grabCardPrefix) || c.Kind == "otp" && s.privacyOn() {
		return
	}
	if len(c.Buttons) > 4 {
		c.Buttons = c.Buttons[:4]
	}
	st := s.cardState()
	st.mu.Lock()
	e := cardEntry{c, on}
	if i := slices.IndexFunc(st.list, func(x cardEntry) bool { return x.card.ID == c.ID }); i >= 0 {
		st.list[i] = e
	} else if c.Kind == "otp" || c.Kind == "meeting" || c.Kind == "alert" || strings.HasPrefix(c.ID, grabCardPrefix) {
		// a screenshot taken of this screen is always shown (PROTOCOL 31.2): a full list can't push it out
		st.list = slices.Insert(st.list, 0, e)
	} else {
		st.list = append(st.list, e)
	}
	if len(st.list) > maxCards {
		// A scheduled invitation must never displace another notification.
		if i := slices.IndexFunc(st.list, func(x cardEntry) bool { return x.card.Visible != nil }); i >= 0 {
			st.list = slices.Delete(st.list, i, i+1)
		} else {
			st.list = st.list[:maxCards]
		}
	}
	st.mu.Unlock()
	s.pushCards()
}

// HideCard removes a card (no callback).
func (s *Server) HideCard(id string) {
	st := s.cardState()
	st.mu.Lock()
	n := len(st.list)
	st.list = slices.DeleteFunc(st.list, func(x cardEntry) bool { return x.card.ID == id })
	changed := len(st.list) != n
	st.mu.Unlock()
	if changed {
		s.pushCards()
	}
}

// Cards are the cards showing now (dashboard mirrors them; tests).
func (s *Server) Cards() []platform.IslandCard {
	st := s.cardState()
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]platform.IslandCard, len(st.list))
	for i, e := range st.list {
		out[i] = e.card
	}
	return out
}

// cardClicked runs a card's button (the island's host.Card); a dismissal or a button removes the card unless its
// handler shows it again, or it's Quiet (controls).
func (s *Server) cardClicked(id, button string) {
	s.runCardClick(id, button, nil)
}

func (s *Server) cardClickedFor(seen platform.IslandCard, button string) {
	s.runCardClick(seen.ID, button, &seen)
}

func (s *Server) runCardClick(id, button string, seen *platform.IslandCard) {
	st := s.cardState()
	st.mu.Lock()
	i := slices.IndexFunc(st.list, func(x cardEntry) bool { return x.card.ID == id })
	var on func(string)
	if i >= 0 {
		// A click can queue while another meeting replaces this card or the
		// picker advances. Each picker step gets a new expiry, even for the
		// same button IDs. Check it before taking the callback or the card.
		c := st.list[i].card
		if seen != nil && (!seen.MeetingSince.IsZero() || !c.MeetingSince.IsZero()) {
			expired := !c.Until.IsZero() && !time.Now().Before(c.Until.Round(0))
			if expired || c.MeetingSince != seen.MeetingSince || !c.Until.Equal(seen.Until) ||
				c.Title != seen.Title || c.Text != seen.Text || !slices.Equal(c.Buttons, seen.Buttons) {
				st.mu.Unlock()
				return
			}
		}
		on = st.list[i].on
		if !c.Quiet { // controls stay: their handler updates them
			st.list = slices.Delete(st.list, i, i+1)
		}
	}
	st.mu.Unlock()
	s.pushCards()
	if on != nil {
		on(button)
	}
}

// pushCards drops expired cards, hands the rest to the island and wakes up when the next one expires.
func (s *Server) pushCards() {
	now := time.Now() // the island's clock: cards expire in real time
	st := s.cardState()
	st.push.Lock()
	defer st.push.Unlock()
	st.mu.Lock()
	st.list = slices.DeleteFunc(st.list, func(x cardEntry) bool { return !x.card.Until.IsZero() && !now.Before(x.card.Until) })
	cards := make([]platform.IslandCard, len(st.list))
	var next time.Time
	for i, e := range st.list {
		cards[i] = e.card
		if u := e.card.Until; !u.IsZero() && (next.IsZero() || u.Before(next)) {
			next = u
		}
	}
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	if !next.IsZero() {
		st.timer = time.AfterFunc(next.Sub(now)+10*time.Millisecond, s.pushCards)
	}
	st.mu.Unlock()
	islandCardsSet(cards)
}
