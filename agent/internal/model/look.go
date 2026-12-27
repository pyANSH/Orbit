// SPDX-License-Identifier: GPL-3.0-or-later

package model

import (
	"slices"
	"strings"
)

// LookForms and LookFinishes are the values of Look.Form and Look.Finish (PROTOCOL 69).
var (
	LookForms    = []string{"laptop", "tower", "allInOne", "mini", "server"}
	LookFinishes = []string{"silver", "graphite", "black"}
)

// MaxLookText caps a model or maker name (characters), MaxLookID an image's id.
const (
	MaxLookText = 80
	MaxLookID   = 64
)

// Look is how a PC is drawn on the owner's other devices (PROTOCOL 69): what it is, and the ids of its wallpaper and
// of the picture someone chose for it, which change with the image. Each is left out when unknown.
type Look struct {
	Form      string `json:"form,omitempty"`
	Finish    string `json:"finish,omitempty"`
	Model     string `json:"model,omitempty"`
	Maker     string `json:"maker,omitempty"`
	Wallpaper string `json:"wallpaper,omitempty"`
	Picture   string `json:"picture,omitempty"`
}

// Clean is another PC's look with everything out of bounds left out; nil stays nil.
func (l *Look) Clean() *Look {
	if l == nil {
		return nil
	}
	c := Look{Model: lookText(l.Model), Maker: lookText(l.Maker)}
	if slices.Contains(LookForms, l.Form) {
		c.Form = l.Form
	}
	if slices.Contains(LookFinishes, l.Finish) {
		c.Finish = l.Finish
	}
	if len(l.Wallpaper) <= MaxLookID {
		c.Wallpaper = l.Wallpaper
	}
	if len(l.Picture) <= MaxLookID {
		c.Picture = l.Picture
	}
	return &c
}

func lookText(s string) string {
	if r := []rune(s); len(r) > MaxLookText {
		s = strings.TrimSpace(string(r[:MaxLookText]))
	}
	return s
}
