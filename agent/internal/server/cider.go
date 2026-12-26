// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"time"

	"orbit/internal/platform"
)

// PROTOCOL 22.5: the Cider app on this Mac.
//
//	GET    /api/cider          local  whether it is here, runs and allowed Orbit
//	POST   /api/cider/connect  local  Cider asks the user; answers once they did (up to 2 minutes)
//	DELETE /api/cider          local  forget the token

// Injectable for tests.
var (
	ciderStatus     = platform.Cider
	ciderConnect    = platform.ConnectCider
	ciderDisconnect = platform.DisconnectCider
)

// ciderWait is how long POST /api/cider/connect may take, past the server's own timeouts.
const ciderWait = 135 * time.Second

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/cider", s.localOnly(s.getCider))
		s.mux.Handle("POST /api/cider/connect", s.localOnly(s.connectCider))
		s.mux.Handle("DELETE /api/cider", s.localOnly(s.deleteCider))
	})
}

func (s *Server) getCider(w http.ResponseWriter, r *http.Request) {
	if s.opt.Demo {
		writeJSON(w, http.StatusOK, platform.CiderStatus{})
		return
	}
	writeJSON(w, http.StatusOK, ciderStatus())
}

func (s *Server) connectCider(w http.ResponseWriter, r *http.Request) {
	if s.opt.Demo || s.opt.DryRun {
		writeErr(w, http.StatusConflict, "not in demo or dry-run mode")
		return
	}
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{}) // the server's ReadTimeout would cancel the request context meanwhile
	rc.SetWriteDeadline(time.Now().Add(ciderWait))
	if err := ciderConnect(r.Context()); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.staleMedia()
	writeJSON(w, http.StatusOK, ciderStatus())
}

func (s *Server) deleteCider(w http.ResponseWriter, r *http.Request) {
	if !s.opt.Demo && !s.opt.DryRun {
		if err := ciderDisconnect(); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't forget Cider's token: "+err.Error())
			return
		}
		s.staleMedia()
	}
	writeJSON(w, http.StatusOK, ciderStatus())
}
