// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"

	"orbit/internal/config"
)

// Developer flow settings (PROTOCOL 28): the Downloads watch (local dashboard).

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/devflow", s.localOnly(s.getDevFlow))
		s.mux.Handle("PUT /api/devflow", s.localOnly(s.putDevFlow))
	})
}

type devFlowSettings struct {
	WatchDownloads bool `json:"watchDownloads"`
}

func (s *Server) devFlowSettings() devFlowSettings {
	return devFlowSettings{WatchDownloads: s.cfg.Get().WatchDownloads}
}

// getDevFlow: GET /api/devflow → {"watchDownloads":bool}.
func (s *Server) getDevFlow(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.devFlowSettings())
}

// putDevFlow: PUT /api/devflow {"watchDownloads"?} → the settings as GET.
func (s *Server) putDevFlow(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		WatchDownloads *bool `json:"watchDownloads"`
	}
	if !decode(w, r, &in) {
		return
	}
	_, err := st.Update(func(c *config.Config) error {
		if in.WatchDownloads != nil {
			c.WatchDownloads = *in.WatchDownloads
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	writeJSON(w, http.StatusOK, s.devFlowSettings())
}
