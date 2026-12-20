// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"runtime"
	"time"

	"orbit/internal/platform"
)

// The island's look (docs/SYNC.md 2f): the dashboard draws its choices' previews from the same data the islands
// draw with (GET /api/island/look), and "Try it" puts a sample card on this PC's real island (POST
// /api/island/try; DELETE takes it down early). All for the dashboard on
// this PC only.

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/island/look", s.localOnly(s.getIslandLook))
		s.mux.Handle("POST /api/island/try", s.localOnly(s.postIslandTry))
		s.mux.Handle("DELETE /api/island/try", s.localOnly(s.deleteIslandTry))
	})
}

// islandTryCard is the sample card's id, and how long it stays.
const (
	islandTryCard = "island:try"
	islandTryFor  = 8 * time.Second
)

// getIslandLook: {choices: {rest, player, shortcutsAt, shortcutStyle, background, outline, corners: [{id, name,
// desc, preview}], openings, widths, sampleArt}, default: the look a new install has}.
func (s *Server) getIslandLook(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"choices": platform.IslandLookChoices(), "default": platform.DefaultLookOn(runtime.GOOS)})
}

// postIslandTry shows a sample card on the island in its current look for a few seconds. 409 while the island
// can't show it (off, snoozed, or this app runs none).
func (s *Server) postIslandTry(w http.ResponseWriter, r *http.Request) {
	now := s.opt.Now()
	if !s.islandShows(now) {
		writeErr(w, http.StatusConflict, "the island is off")
		return
	}
	s.ShowCard(platform.IslandCard{ID: islandTryCard, Kind: "info", Icon: "sparkles", Title: "Your island",
		Text: "A sample card. It goes by itself.", Until: time.Now().Add(islandTryFor),
		Buttons: []platform.IslandButton{{ID: "ok", Label: "Looks good", Primary: true}}}, nil) // a click closes it
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// deleteIslandTry takes the sample card down now. Fine when it's gone already.
func (s *Server) deleteIslandTry(w http.ResponseWriter, r *http.Request) {
	s.HideCard(islandTryCard)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
