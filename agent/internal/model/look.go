// SPDX-License-Identifier: GPL-3.0-or-later

package model

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// LookForms and LookFinishes are the values of Look.Form and Look.Finish (PROTOCOL 69).
var (
	LookForms    = []string{"laptop", "gamingLaptop", "tower", "allInOne", "mini", "server"}
	LookFinishes = []string{"silver", "graphite", "black"}
	// AccessoryForms are the values of Look.Form for an accessory (PROTOCOL 69.1).
	AccessoryForms = []string{"airPods", "airPodsPro", "earbuds", "airPodsMax", "headphones", "mouse", "ergonomicMouse",
		"flatMouse", "trackpad", "keyboard", "controller", "speaker", "watch", "phone", "tag"}
)

// MaxLookText caps a model or maker name (characters), MaxLookID an image's id, MaxLooks the devices without an agent
// whose look a PC keeps, MaxLookDevice the id of one (bytes).
const (
	MaxLookText   = 80
	MaxLookID     = 64
	MaxLooks      = 200
	MaxLookDevice = 128
)

// Look is how a PC is drawn on the owner's other devices (PROTOCOL 69): what it is, and the ids of its wallpaper and
// of the picture someone chose for it, which change with the image. Each is left out when unknown. A device without an
// agent has only Form, Picture, Wallpaper and their times (PROTOCOL 69.1).
type Look struct {
	Form        string `json:"form,omitempty"`
	Finish      string `json:"finish,omitempty"`
	Model       string `json:"model,omitempty"`
	Maker       string `json:"maker,omitempty"`
	Wallpaper   string `json:"wallpaper,omitempty"`
	WallpaperAt string `json:"wallpaperAt,omitempty"` // also sent after removal, unlike a peer that predates phone wallpapers
	// WallpaperFrom: "phone" = a PC read it from the phone and any PC may read it again, "off" = one read so was removed
	// and none is to be read, "" = chosen (PROTOCOL 69.1).
	WallpaperFrom   string `json:"wallpaperFrom,omitempty"`
	Picture         string `json:"picture,omitempty"`
	PhoneWallpapers bool   `json:"phoneWallpapers,omitempty"`
	Devices         bool   `json:"devices,omitempty"` // a PC that keeps the looks of devices without an agent
	At              string `json:"at,omitempty"`      // when a device's look was last changed (LookTime)
}

// Clean is another PC's look with everything out of bounds left out; nil stays nil.
func (l *Look) Clean() *Look {
	if l == nil {
		return nil
	}
	c := Look{Model: lookText(l.Model), Maker: lookText(l.Maker), Devices: l.Devices, PhoneWallpapers: l.PhoneWallpapers}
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

// lookTime is RFC 3339 in UTC with milliseconds: two of them compare as strings.
const lookTime = "2006-01-02T15:04:05.000Z"

// LookTime is t as Look.At holds it.
func LookTime(t time.Time) string { return t.UTC().Format(lookTime) }

// AccessoryID reports whether id is an accessory's Device.ID.
func AccessoryID(id string) bool { return strings.HasPrefix(id, "acc:") }

// HasOwnLook: d is a PC, with or without Orbithread: nobody else keeps its look.
func (d Device) HasOwnLook() bool {
	return d.Agent || d.Source != "accessory" && (d.Kind == "pc" || d.Kind == "laptop" || d.Kind == "server")
}

// DeviceLook is l as the look of the device id (PROTOCOL 69.1), without what belongs to PCs; false when id, form,
// picture or time can't be right.
func (l Look) DeviceLook(id string) (Look, bool) {
	at, err := time.Parse(time.RFC3339, l.At)
	switch {
	case id == "" || len(id) > MaxLookDevice || !utf8.ValidString(id) || strings.ContainsFunc(id, unicode.IsControl),
		l.Form != "" && !(AccessoryID(id) && slices.Contains(AccessoryForms, l.Form)),
		len(l.Picture) > MaxLookID || len(l.Wallpaper) > MaxLookID,
		err != nil || at.Year() < 2000 || at.Year() > 9998:
		return Look{}, false
	}
	if l.WallpaperAt != "" {
		t, err := time.Parse(time.RFC3339, l.WallpaperAt)
		if err != nil || t.Year() < 2000 || t.After(at) || AccessoryID(id) {
			return Look{}, false
		}
		l.WallpaperAt = LookTime(t)
	} else if l.Wallpaper != "" {
		if AccessoryID(id) {
			return Look{}, false
		}
		l.WallpaperAt = LookTime(at)
	}
	if l.WallpaperAt == "" || l.WallpaperFrom != "phone" && l.WallpaperFrom != "off" {
		l.WallpaperFrom = ""
	}
	return Look{Form: l.Form, Picture: l.Picture, Wallpaper: l.Wallpaper, WallpaperAt: l.WallpaperAt, WallpaperFrom: l.WallpaperFrom, At: LookTime(at)}, true
}

// Looks are the looks of devices without an agent by Device.ID (Status.Looks).
type Looks map[string]Look

// UnmarshalJSON keeps the entries that can be right, so a bad one costs neither the others nor the status they are in.
func (l *Looks) UnmarshalJSON(b []byte) error {
	*l = nil
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	out := Looks{}
	for id, r := range raw {
		var v Look
		if json.Unmarshal(r, &v) != nil {
			continue
		}
		if v, ok := v.DeviceLook(id); ok {
			out[id] = v
		}
	}
	*l = out
	return nil
}
