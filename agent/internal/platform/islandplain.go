// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"sync/atomic"
	"time"
)

// The plain island (PROTOCOL 49.12). The islands are kept out of screen captures (island_windows.go, pill_darwin.go),
// so people a screen is shared with don't see them. Where that can't be relied on (IslandInCapture) the agent makes
// the island plain while another app shares this screen: only a small icon that Orbit is on, with no words, time,
// media, shortcuts, transcript or answers, and nothing opens. The one card that still shows is the recording consent
// card (IslandCard.Shared). What was hidden is kept, and shows when the sharing ends.
//
//	SetIslandPlain(on bool)     // the agent: this screen is shared now
//	IslandInCapture(inShare) bool // the islands may be seen in a capture (by OS)

var islandPlainOn atomic.Bool

// SetIslandPlain makes the islands plain, or shows everything again. Cheap when nothing changed.
func SetIslandPlain(on bool) {
	if islandPlainOn.Swap(on) != on {
		islandPrefsChanged()
	}
}

func islandPlain() bool { return islandPlainOn.Load() }

// IslandPlain includes a browser share held until the meeting ends, even with automatic privacy off.
func IslandPlain() bool { return islandPlain() }

// plainPrefs are the settings the island draws with: while it is plain nothing beside the icon.
func plainPrefs(p IslandPrefs) IslandPrefs {
	if islandPlain() {
		p.Shortcuts, p.Listen, p.ShowTime, p.ShowDate, p.Batteries, p.FloatSc = false, false, false, false, false, false
	}
	return p
}

// plainCards are the cards that show: while it is plain only the Shared ones.
func plainCards(cards []IslandCard) []IslandCard {
	if !islandPlain() {
		return cards
	}
	var out []IslandCard
	for _, c := range cards {
		if c.Shared {
			out = append(out, c)
		}
	}
	return out
}

// plainMini is the timer pill: while it is plain only a steady sign (a meeting, voice), as its icon alone.
func plainMini(m *IslandMini) *IslandMini {
	if !islandPlain() || m == nil {
		return m
	}
	if !m.Steady {
		return nil
	}
	return &IslandMini{Icon: m.Icon, Title: "Orbithread", Accent: m.Accent, Steady: true, Bare: true}
}

// plainStatus is what is on: while it is plain only a meeting's sign, without words, time or anything to open.
func plainStatus(list []IslandStatus) []IslandStatus {
	if !islandPlain() {
		return list
	}
	var out []IslandStatus
	for _, s := range list {
		if s.ID == "meeting" {
			out = append(out, IslandStatus{ID: s.ID, Icon: s.Icon, Accent: s.Accent, Sign: s.Sign})
		}
	}
	return out
}

// plainPhase is what the plain island shows: the consent card while it is there, else the icon.
func (m *mediaMachine) plainPhase(time.Time) islandPhase {
	switch {
	case m.card:
		return phaseExpanded
	case m.quiet:
		return phaseHidden
	case m.mini:
		return phaseMini
	case m.bar():
		return phaseBar
	}
	return phaseHidden
}
