// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http"
	"path/filepath"

	"orbit/internal/platform"
)

// vaultShow shows a file in this computer's file manager; tests replace it.
var vaultShow = platform.ShowInFolder

// vaultReveal: POST /api/vault/reveal {"path"} (this computer's dashboard only) shows a note or file of the vault in
// the file manager, selected. An empty path answers 400: the dashboard asks that way whether this Orbit has it.
func (s *Server) vaultReveal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in) != nil || in.Path == "" {
		writeErr(w, http.StatusBadRequest, "path is required")
		return
	}
	v := s.vaultOr(w)
	if v == nil {
		return
	}
	f, e, err := v.OpenFile(in.Path) // exists, inside the vault, and no link out of it
	if err != nil {
		vaultErr(w, err)
		return
	}
	f.Close()
	if err := vaultShow(filepath.Join(v.Root(), filepath.FromSlash(e.Path))); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't open the file manager: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
