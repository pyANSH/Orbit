// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"slices"
	"strings"
	"time"

	"orbit/internal/model"
)

// Look is what was chosen for how this PC looks on other devices (PROTOCOL 69). The zero value is the default: form
// and finish as the PC finds them, no picture, its wallpaper shared with the paired devices.
type Look struct {
	Form        string `json:"form,omitempty"`        // model.LookForms; "" = found by the PC
	Finish      string `json:"finish,omitempty"`      // model.LookFinishes; "" = found by the PC
	NoWallpaper bool   `json:"noWallpaper,omitempty"` // "Show this PC's wallpaper on your other devices" off
	Covers      bool   `json:"covers,omitempty"`      // "Send full-size album covers to your other devices" on (PROTOCOL 22.1)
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

// DeviceLook is what was chosen for a device that isn't a PC (PROTOCOL 69.1). Without a form and a picture it was set
// back: the entry stays, so an older one of another PC doesn't return.
type DeviceLook struct {
	Form            string `json:"form,omitempty"`    // model.AccessoryForms
	Picture         string `json:"picture,omitempty"` // as Look.Picture
	Wallpaper       string `json:"wallpaper,omitempty"`
	WallpaperAt     string `json:"wallpaperAt,omitempty"`
	WallpaperFuture string `json:"wallpaperFuture,omitempty"`
	// model.Look.WallpaperFrom; "" also when none was ever set (server/lookphone.go)
	WallpaperFrom string `json:"wallpaperFrom,omitempty"`
	At            string `json:"at"` // model.LookTime of the last change
	// Future is the newest time of another PC's entry that lay in the future when it was taken and so counted as then:
	// the same entry isn't newer again at the next look.
	Future string `json:"future,omitempty"`
}

// Look is l as other devices see it.
func (l DeviceLook) Look() model.Look {
	return model.Look{Form: l.Form, Picture: l.Picture, Wallpaper: l.Wallpaper, WallpaperAt: l.WallpaperAt, WallpaperFrom: l.WallpaperFrom, At: l.At}
}

// LookAhead is how far in the future a change may lie before it counts as now: clocks differ.
const LookAhead = time.Minute

// Changed is l after a change made now. Its time is always later than the one before.
func (l DeviceLook) Changed(now time.Time) DeviceLook {
	at := model.LookTime(now)
	if l.At >= at && l.At <= model.LookTime(now.Add(LookAhead)) {
		if t, err := time.Parse(time.RFC3339, l.At); err == nil {
			at = model.LookTime(t.Add(time.Millisecond))
		}
	}
	l.At = at
	if l.WallpaperAt > at {
		l.WallpaperAt = at
	}
	return l
}

// SetLook keeps l as the look of the device id; past model.MaxLooks the oldest entries go.
func (c *Config) SetLook(id string, l DeviceLook) {
	if c.Looks == nil {
		c.Looks = map[string]DeviceLook{}
	}
	c.Looks[id] = l
	for len(c.Looks) > model.MaxLooks {
		delete(c.Looks, c.OldestLook())
	}
}

// OldestLook is the id of the entry changed the longest ago ("" = there is none).
func (c *Config) OldestLook() string {
	oldest := ""
	for id, l := range c.Looks {
		if o := c.Looks[oldest]; oldest == "" || strings.Compare(l.At+id, o.At+oldest) < 0 {
			oldest = id
		}
	}
	return oldest
}

// fixLooks drops entries this version can't use.
func (c *Config) fixLooks() (changed bool) {
	for id, l := range c.Looks {
		if v, ok := l.Look().DeviceLook(id); !ok || v.At != l.At || l.Picture != "" && !ValidLookPicture(l.Picture) || l.Wallpaper != "" && !ValidLookPicture(l.Wallpaper) {
			delete(c.Looks, id)
			changed = true
		}
	}
	for len(c.Looks) > model.MaxLooks {
		delete(c.Looks, c.OldestLook())
		changed = true
	}
	return changed
}
