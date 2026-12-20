// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"path/filepath"
	"strings"

	"orbit/internal/config"
)

// Where files are saved (PROTOCOL 60.4): one folder for what other devices send, files and screenshots alike.
//
//	GET /api/files/folder (local) → {"folder","defaultFolder"}
//	PUT /api/files/folder (local) {"folder"} → the same; "" is the default. The folder is made on first use. A folder
//	    of the screenshots' own (PUT /api/phone/screenshots) keeps working until a folder is set here.

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/files/folder", s.localOnly(s.getFilesFolder))
		s.mux.Handle("PUT /api/files/folder", s.localOnly(s.putFilesFolder))
	})
}

type folderView struct {
	Folder        string `json:"folder"`
	DefaultFolder string `json:"defaultFolder"`
}

// filesFolder is the folder the user chose for files, "" for the default (a hand-edited path that can't be one too).
func (s *Server) filesFolder() string {
	if f := s.cfg.Get().FilesFolder; config.ValidScreenshotsFolder(f) {
		return f
	}
	return ""
}

// SavedDir is the folder received files are saved to now (platform.SavedDir: a file toast may open what is in it).
func (s *Server) SavedDir() string { return s.downloadsDir() }

func (s *Server) folderView() folderView {
	v := folderView{Folder: s.filesFolder(), DefaultFolder: s.defaultDownloadsDir()}
	if v.Folder == "" {
		v.Folder = v.DefaultFolder
	}
	return v
}

func (s *Server) getFilesFolder(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.folderView())
}

func (s *Server) putFilesFolder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Folder *string `json:"folder"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Folder == nil {
		writeErr(w, http.StatusBadRequest, "folder is missing")
		return
	}
	folder, good := cleanSaveFolder(*in.Folder, s.defaultDownloadsDir())
	if !good {
		writeErr(w, http.StatusBadRequest, "the folder must be a full path")
		return
	}
	if _, err := s.cfg.Update(func(c *config.Config) error {
		c.FilesFolder, c.Screenshots.Folder = folder, ""
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	s.syncShotPin("") // PROTOCOL 31.3: Orbit's Quick Access pin was of the folder before
	writeJSON(w, http.StatusOK, s.folderView())
}

// cleanSaveFolder is a folder as it is kept: "" for the default one; false when files can't go there.
func cleanSaveFolder(folder, def string) (string, bool) {
	folder = strings.TrimSpace(folder)
	if folder != "" {
		folder = filepath.Clean(folder)
	}
	if !config.ValidScreenshotsFolder(folder) {
		return "", false
	}
	if folder == filepath.Clean(def) {
		folder = ""
	}
	return folder, true
}
