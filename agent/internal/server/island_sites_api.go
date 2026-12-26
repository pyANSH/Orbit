// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

const islandSitesPath = "/api/island/extensions"

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		h := s.localOnly(s.islandSitesAPI)
		s.mux.Handle("GET "+islandSitesPath, h)
		s.mux.Handle("POST "+islandSitesPath, h)
		s.mux.Handle("PUT "+islandSitesPath+"/{instance}", h)
		s.mux.Handle("DELETE "+islandSitesPath+"/{instance}", h)
		s.mux.Handle("POST "+islandSitesPath+"/{instance}/open", h)
	})
}

type islandSiteView struct {
	platform.IslandSiteSpec
	Instance  string              `json:"instance"`
	Installed bool                `json:"installed"`
	Enabled   bool                `json:"enabled"`
	Schedule  config.SiteSchedule `json:"schedule"`
}

func (s *Server) listIslandSites(w http.ResponseWriter) {
	sites := s.cfg.Get().IslandSites
	list := make([]islandSiteView, 0, len(sites))
	for _, id := range sites.IDs() {
		site := sites[id]
		list = append(list, islandSiteView{site.Spec, site.Instance, true, site.Enabled, site.Schedule})
	}
	writeJSON(w, http.StatusOK, map[string]any{"extensions": list})
}

func siteBody(r *http.Request, v any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

func (s *Server) importIslandSite(w http.ResponseWriter, r *http.Request) {
	const maxSize = config.IslandSiteManifestLimit
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxSize+1))
	if len(raw) > maxSize {
		writeErr(w, http.StatusRequestEntityTooLarge, "Island extension manifest exceeds 16 KiB")
		return
	}
	spec, valid := config.ParseIslandSiteSpec(raw)
	if err != nil || !valid {
		writeErr(w, http.StatusBadRequest, "Invalid Island extension manifest")
		return
	}

	s.sites.mu.Lock()
	defer s.sites.mu.Unlock()
	if _, installed := s.cfg.Get().IslandSites[spec.ID]; installed {
		writeErr(w, http.StatusConflict, "Island extension already installed")
		return
	}
	site := config.IslandSite{Spec: spec, Instance: config.RandomHex(16), Enabled: true, Schedule: config.DefaultSiteSchedule()}
	if err := s.saveIslandSite(spec.ID, site); err != nil {
		writeErr(w, http.StatusInternalServerError, "Could not save Island extension")
		return
	}
	s.listIslandSites(w)
}

func (s *Server) islandSitesAPI(w http.ResponseWriter, r *http.Request) {
	if goos != "darwin" {
		writeErr(w, http.StatusNotFound, "Island extensions require macOS")
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		s.listIslandSites(w)
		return
	}
	if s.opt.Demo || s.opt.DryRun {
		writeErr(w, http.StatusConflict, "Island extensions are unavailable in this mode")
		return
	}
	instance := r.PathValue("instance")
	if r.Method == http.MethodPost && instance == "" {
		s.importIslandSite(w, r)
		return
	}
	var in struct {
		Enabled  *bool               `json:"enabled"`
		Schedule config.SiteSchedule `json:"schedule"`
	}
	switch r.Method {
	case http.MethodPost:
		var empty *struct{}
		if !siteBody(r, &empty) || empty == nil {
			writeErr(w, http.StatusBadRequest, "Expected an empty object")
			return
		}
	case http.MethodPut:
		if !siteBody(r, &in) || in.Enabled == nil || !in.Schedule.Valid() {
			writeErr(w, http.StatusBadRequest, "Invalid Island extension settings")
			return
		}
	}

	s.sites.mu.Lock()
	defer s.sites.mu.Unlock()
	// A second dashboard may still show a previous installation with the
	// same manifest ID. Only accept the specific grant it received.
	var site config.IslandSite
	for _, candidate := range s.cfg.Get().IslandSites {
		if candidate.Instance == instance {
			site = candidate
			break
		}
	}
	id := site.Spec.ID
	remove := r.Method == http.MethodDelete
	if id == "" {
		if remove {
			s.listIslandSites(w)
		} else {
			writeErr(w, http.StatusNotFound, "Unknown Island extension")
		}
		return
	}
	if s.sites.removing[instance] {
		writeErr(w, http.StatusConflict, "Removal is in progress")
		return
	}
	if r.Method == http.MethodPost {
		if err := s.startIslandSite(id); err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		ok(w)
		return
	}
	s.cancelSiteInvite(id)
	site = s.cfg.Get().IslandSites[id]
	if remove {
		// Revoke first. A failed WebKit cleanup leaves a disabled installation
		// so the user can retry without losing track of the profile.
		site.Enabled, site.Later = false, time.Time{}
	} else {
		if !*in.Enabled || site.Schedule != in.Schedule {
			site.Later = time.Time{}
		}
		site.Enabled, site.Schedule = *in.Enabled, in.Schedule
	}
	if err := s.saveIslandSite(id, site); err != nil {
		writeErr(w, http.StatusInternalServerError, "Could not save Island extension")
		return
	}
	if !site.Enabled {
		delete(s.sites.shortcuts, id)
		s.hideIslandSite(id)
	}
	if remove {
		// WebKit can take several seconds. Privacy withdrawal and other
		// installations must remain responsive while this one is revoked.
		if s.sites.removing == nil {
			s.sites.removing = make(map[string]bool)
		}
		s.sites.removing[instance] = true
		s.sites.mu.Unlock()
		err := siteRemove(instance)
		s.sites.mu.Lock()
		delete(s.sites.removing, instance)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "Could not clear Island extension data")
			return
		}
		if _, err := s.cfg.Update(func(c *config.Config) error {
			if c.IslandSites[id].Instance == instance {
				delete(c.IslandSites, id)
			}
			return nil
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, "Could not remove Island extension")
			return
		}
	}
	s.listIslandSites(w)
}

func (s *Server) saveIslandSite(id string, site config.IslandSite) error {
	_, err := s.cfg.Update(func(c *config.Config) error {
		if c.IslandSites == nil {
			c.IslandSites = make(config.IslandSites)
		}
		c.IslandSites[id] = site
		return nil
	})
	return err
}
