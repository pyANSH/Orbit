// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"slices"

	"orbit/internal/model"
)

// Look is what was chosen for how this PC looks on other devices (PROTOCOL 69). The zero value is the default: form
// and finish as the PC finds them, no picture, its wallpaper shared with the paired devices.
type Look struct {
	Form        string `json:"form,omitempty"`        // model.LookForms; "" = found by the PC
	Finish      string `json:"finish,omitempty"`      // model.LookFinishes; "" = found by the PC
	NoWallpaper bool   `json:"noWallpaper,omitempty"` // "Show this PC's wallpaper on your other devices" off
	Picture     string `json:"picture,omitempty"`     // the id of the chosen picture, which is also its file's name; "" = the drawing
}

// ValidLookPicture reports whether id may name a picture's file: lower-case hex only, so never a path.
func ValidLookPicture(id string) bool {
	if id == "" || len(id) > model.MaxLookID {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// fix drops values this version doesn't know.
func (l *Look) fix() (changed bool) {
	if l.Form != "" && !slices.Contains(model.LookForms, l.Form) {
		l.Form, changed = "", true
	}
	if l.Finish != "" && !slices.Contains(model.LookFinishes, l.Finish) {
		l.Finish, changed = "", true
	}
	if l.Picture != "" && !ValidLookPicture(l.Picture) {
		l.Picture, changed = "", true
	}
	return changed
}
