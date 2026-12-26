// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

var (
	siteOpen   = platform.OpenIslandSite
	siteRemove = platform.RemoveIslandSite
	siteHide   = platform.HideIslandSite
	siteBusy   = platform.IslandSiteBusy
)

const sitePrefix = "site:"

// Serialize grants, presentation, and button callbacks. A card queued before
// removal must not work after the user installs the same site again.
type islandSites struct {
	mu        sync.Mutex
	active    string
	removing  map[string]bool // installation IDs waiting for WebKit
	invite    *siteInvite
	shortcuts map[string]string // stable site ID to current native button ID
}

type siteInvite struct {
	id, card   string
	until, end time.Time
	followup   bool
	visible    atomic.Bool
	before     *config.IslandSite // released once the invitation is displayed
}

func (s *Server) runIslandShortcut(id string) error {
	if !strings.HasPrefix(id, sitePrefix) {
		return s.RunHomeShortcut(id)
	}
	s.sites.mu.Lock()
	defer s.sites.mu.Unlock()
	for key, shortcut := range s.sites.shortcuts {
		if shortcut == id {
			return s.startIslandSite(key)
		}
	}
	return errors.New("Unknown Island extension")
}

// siteAllowed applies even to explicit starts. The dashboard app lock also
// protects native shortcuts and buttons which do not carry a session cookie.
func (s *Server) siteAllowed(c config.Config, now time.Time) bool {
	if goos != "darwin" || s.opt.Demo || s.opt.DryRun || !c.Island.Media || c.Island.Snoozed(now) ||
		c.Privacy.Paused(now) || c.Privacy.On || platform.IslandPlain() || screenLocked() {
		return false
	}
	if c.Locked() {
		s.authMu.Lock()
		unlocked := s.mainUnlockedLocked(now)
		s.authMu.Unlock()
		if !unlocked {
			return false
		}
	}
	p := s.priv()
	p.mu.Lock()
	sharing := p.siteSharing
	p.mu.Unlock()
	return !sharing && s.sharingWith() == ""
}

func (s *Server) siteCall() bool {
	calls, _ := s.calls.list(s.now())
	return s.game().inCall.Load() || len(calls) != 0
}

func (s *Server) siteQuiet(c config.Config, now time.Time) bool {
	s.sync.mu.Lock()
	focus := s.sync.dndKnown && s.sync.dnd
	s.sync.mu.Unlock()
	return focus || s.dndOn() || s.gamingNow(c.Agents, now) || s.userIdle() >= 5*time.Minute ||
		s.inMeeting(now) || s.voice().meetOn() || s.siteCall() || siteBusy()
}

// Look up the current installation under sites.mu for every start.
func (s *Server) startIslandSite(id string) error {
	c, now := s.cfg.Get(), s.opt.Now()
	site := c.IslandSites[id]
	if !c.Island.Media {
		return errors.New("Turn on the Island before opening an extension")
	}
	if !site.Enabled || !s.siteAllowed(c, now) || s.siteCall() || shareDetect() != "" {
		return errors.New("Island extension unavailable")
	}
	if siteOpen(site.Instance, site.Spec) != nil {
		return errors.New("Could not open Island extension")
	}
	s.sites.active = id
	if v := s.sites.invite; v != nil {
		s.cancelSiteInvite(v.id)
		site = s.cfg.Get().IslandSites[id]
	}
	site.Last, site.Later = now.UTC(), time.Time{}
	if err := s.saveIslandSite(id, site); err != nil {
		s.hideIslandSite(id)
		return errors.New("Could not save Island extension")
	}
	return nil
}

func (s *Server) hideIslandSite(id string) {
	if s.sites.active == id {
		siteHide(s.cfg.Get().IslandSites[id].Instance)
		s.sites.active = ""
	}
}

func (s *Server) cancelSiteInvite(id string) {
	if v := s.sites.invite; v != nil && v.id == id {
		s.sites.invite = nil
		s.HideCard(v.card)
		s.settleSiteInvite(v)
	}
}

func (s *Server) stopIslandSites() {
	s.sites.mu.Lock()
	defer s.sites.mu.Unlock()
	s.clearIslandSites()
}

func (s *Server) clearIslandSites() {
	if v := s.sites.invite; v != nil {
		s.cancelSiteInvite(v.id)
	}
	if id := s.sites.active; id != "" {
		s.hideIslandSite(id)
	}
}

// The existing Island loop wakes on settings changes and at least every two
// seconds. Only the current slot can be due, even on the first tick after sleep.
func (s *Server) islandSiteStep(shortcuts []platform.IslandShortcut) []platform.IslandShortcut {
	s.sites.mu.Lock()
	defer s.sites.mu.Unlock()
	c, now := s.cfg.Get(), s.opt.Now()
	if !s.siteAllowed(c, now) {
		s.clearIslandSites()
		return shortcuts
	}
	if id := s.sites.active; id != "" && s.siteCall() {
		s.hideIslandSite(id)
	}
	if v := s.sites.invite; v != nil {
		switch {
		case !now.Before(v.until) || s.siteQuiet(c, now):
			s.cancelSiteInvite(v.id)
			c = s.cfg.Get()
		case v.before != nil && v.visible.Load():
			s.settleSiteInvite(v)
		}
	}
	if s.sites.shortcuts == nil {
		s.sites.shortcuts = make(map[string]string)
	}
	for _, id := range c.IslandSites.IDs() {
		site := c.IslandSites[id]
		if !site.Enabled {
			s.hideIslandSite(id)
			s.cancelSiteInvite(id)
			continue
		}
		if s.sites.shortcuts[id] == "" {
			s.sites.shortcuts[id] = sitePrefix + config.RandomHex(16)
		}
		shortcuts = append(shortcuts, platform.IslandShortcut{ID: s.sites.shortcuts[id], Label: site.Spec.Title, Sub: site.Spec.Name, Icon: "globe"})
		if s.sites.invite != nil {
			continue
		}
		next, end, due := siteDue(site, now)
		if !due || s.siteQuiet(c, now) || len(s.Cards()) != 0 {
			continue
		}
		// The first tick on startup or wake can precede the privacy and Focus polls.
		if on, known := dndRead(); known && on || shareDetect() != "" {
			continue
		}
		s.inviteIslandSite(site, next, now, end)
	}
	return shortcuts
}
