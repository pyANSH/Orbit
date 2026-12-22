// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http"

	"orbit/internal/vault"
)

// Folders read as books, and their bookmarks and highlights (docs/NOTES.md 10).

func (s *Server) vaultBooks(w http.ResponseWriter, _ *http.Request) {
	if v := s.vaultOr(w); v != nil {
		writeJSON(w, http.StatusOK, map[string]any{"books": v.Books()})
	}
}

func (s *Server) vaultMakeBook(w http.ResponseWriter, r *http.Request) {
	v := s.vaultOr(w)
	if v == nil {
		return
	}
	var in struct {
		Path        string   `json:"path"`
		Title       *string  `json:"title"`
		Description *string  `json:"description"`
		Order       []string `json:"order"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		vaultErr(w, err)
		return
	}
	b, err := v.MakeBook(in.Path, in.Title, in.Description, in.Order, vaultOrigin(r))
	if err != nil {
		vaultErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) vaultMarks(w http.ResponseWriter, r *http.Request) {
	v := s.vaultOr(w)
	if v == nil {
		return
	}
	p, err := vault.CleanPath(qpath(r))
	if err != nil {
		vaultErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"marks": v.Marks(p)})
}

func (s *Server) vaultSetMarks(w http.ResponseWriter, r *http.Request) {
	v := s.vaultOr(w)
	if v == nil {
		return
	}
	var in struct {
		Book string       `json:"book"`
		Set  []vault.Mark `json:"set"`
		Del  []string     `json:"del"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		vaultErr(w, err)
		return
	}
	ms, err := v.SetMarks(in.Book, in.Set, in.Del, vaultOrigin(r))
	if err != nil {
		vaultErr(w, err)
		return
	}
	if ms == nil {
		ms = []vault.Mark{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"marks": ms})
}
