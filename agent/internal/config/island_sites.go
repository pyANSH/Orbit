// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"orbit/internal/platform"
)

const IslandSiteManifestLimit = 16 << 10

// The manifest ID deduplicates imports. Each installation separately owns its browser profile.
type IslandSites map[string]IslandSite

func (sites IslandSites) IDs() []string {
	return slices.Sorted(maps.Keys(sites))
}

func (sites IslandSites) clone() IslandSites {
	out := maps.Clone(sites)
	for id, site := range out {
		site.Spec.LoginHosts = slices.Clone(site.Spec.LoginHosts)
		if site.Spec.Window != nil {
			window := *site.Spec.Window
			site.Spec.Window = &window
		}
		out[id] = site
	}
	return out
}

var (
	siteInstance  = regexp.MustCompile(`^[a-f0-9]{32}$`)
	siteID        = regexp.MustCompile(`^[a-z][a-z0-9]*([.-][a-z0-9]+)*$`)
	siteHostLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

func validSiteHost(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !siteHostLabel.MatchString(label) {
			return false
		}
	}
	host = strings.ToLower(host)
	// A numeric final label includes legacy decimal, octal and hex IPv4 forms.
	if host[strings.LastIndexByte(host, '.')+1] < 'a' {
		return false
	}
	for _, suffix := range []string{".local", ".localhost", ".localdomain", ".internal", ".lan", ".home", ".arpa", ".corp"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}

func siteText(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) || r == utf8.RuneError || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) {
			return false
		}
	}
	return true
}

func siteLabel(s string, limit int) bool {
	return utf8.RuneCountInString(s) <= limit && siteText(s) && strings.IndexFunc(s, func(r rune) bool {
		return !unicode.IsSpace(r) && !unicode.IsMark(r)
	}) >= 0
}

func validSiteSpec(spec platform.IslandSiteSpec) bool {
	if spec.Version != 1 || len(spec.ID) > 64 || !siteID.MatchString(spec.ID) ||
		!siteLabel(spec.Name, 40) || !siteLabel(spec.Title, 32) {
		return false
	}
	if w := spec.Window; w != nil && (w.Width < 320 || w.Width > 1200 || w.Height < 280 || w.Height > 960) {
		return false
	}
	u, err := url.Parse(spec.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || !validSiteHost(u.Host) ||
		strings.ContainsAny(spec.URL, " ?#\\") || !siteText(u.Path) || strings.Contains(u.Path, "\\") {
		return false
	}
	if spec.LoginHosts != nil && (len(spec.LoginHosts) == 0 || len(spec.LoginHosts) > 4) {
		return false
	}
	seen := map[string]bool{strings.ToLower(u.Host): true}
	for _, host := range spec.LoginHosts {
		if !validSiteHost(host) || seen[strings.ToLower(host)] {
			return false
		}
		seen[strings.ToLower(host)] = true
	}
	return true
}

// Decode only exact, unique keys. The usual struct decoder accepts case
// aliases and merges duplicate objects, which can change a reviewed manifest.
func siteObject(raw []byte, fields map[string]any) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok || fields[key] == nil || d.Decode(fields[key]) != nil {
			return false
		}
		delete(fields, key)
	}
	_, err := d.Token()
	return err == nil && d.Decode(new(any)) == io.EOF
}

func ParseIslandSiteSpec(raw []byte) (platform.IslandSiteSpec, bool) {
	var spec platform.IslandSiteSpec
	var hosts, window json.RawMessage
	fields := map[string]any{"version": &spec.Version, "id": &spec.ID, "name": &spec.Name,
		"title": &spec.Title, "url": &spec.URL, "loginHosts": &hosts, "window": &window}
	if !siteObject(raw, fields) {
		return platform.IslandSiteSpec{}, false
	}
	if hosts != nil && (json.Unmarshal(hosts, &spec.LoginHosts) != nil || spec.LoginHosts == nil) {
		return platform.IslandSiteSpec{}, false
	}
	if window != nil {
		w := new(platform.IslandSiteWindow)
		if !siteObject(window, map[string]any{"width": &w.Width, "height": &w.Height}) {
			return platform.IslandSiteSpec{}, false
		}
		spec.Window = w
	}
	// config.json adds indentation and escapes HTML. A valid import at the
	// byte limit must still load, but oversized persisted fields must not.
	if len(raw) > IslandSiteManifestLimit {
		var compact bytes.Buffer
		enc := json.NewEncoder(&compact)
		enc.SetEscapeHTML(false)
		if enc.Encode(spec) != nil || compact.Len()-1 > IslandSiteManifestLimit { // exclude the final newline
			return platform.IslandSiteSpec{}, false
		}
	}
	return spec, validSiteSpec(spec)
}

type SiteSchedule struct {
	Enabled    bool   `json:"enabled"`
	Start      string `json:"start"`
	End        string `json:"end"`
	GapMinutes int    `json:"gapMinutes"`
	Limit      int    `json:"limit"`
}

func DefaultSiteSchedule() SiteSchedule {
	return SiteSchedule{Start: "09:00", End: "18:00", GapMinutes: 90, Limit: 3}
}

func (q SiteSchedule) Valid() bool {
	_, start := quietMinute(q.Start)
	_, end := quietMinute(q.End)
	return start && end && q.Start != q.End && q.GapMinutes >= 15 && q.GapMinutes <= 360 && q.Limit >= 1 && q.Limit <= 6
}

// Presence in IslandSites means installed. Last records both invitations and
// manual starts so restarting Orbit can't replay the current slot.
type IslandSite struct {
	Instance string                  `json:"instance"`
	Spec     platform.IslandSiteSpec `json:"spec"`
	Enabled  bool                    `json:"enabled"`
	Schedule SiteSchedule            `json:"schedule"`
	Last     time.Time               `json:"last,omitzero"`
	Later    time.Time               `json:"later,omitzero"`
	Day      string                  `json:"day,omitempty"`  // local date the window started
	Slot     int                     `json:"slot,omitempty"` // latest slot start in wall seconds, plus one
	Count    int                     `json:"count,omitempty"`
	Skip     bool                    `json:"skip,omitempty"`
}

// A malformed installation must not prevent the rest of the settings from
// loading. fixIslandSites drops the zero entry before the store is used.
func (site *IslandSite) UnmarshalJSON(data []byte) error {
	type record IslandSite
	var in struct {
		record
		Spec json.RawMessage `json:"spec"`
	}
	*site = IslandSite{}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&in) == nil {
		if spec, ok := ParseIslandSiteSpec(in.Spec); ok {
			*site = IslandSite(in.record)
			site.Spec = spec
		}
	}
	return nil
}

func (c *Config) fixIslandSites() (changed bool) {
	for id, site := range c.IslandSites {
		if id != site.Spec.ID || !siteInstance.MatchString(site.Instance) || !validSiteSpec(site.Spec) {
			delete(c.IslandSites, id)
			changed = true
		} else if !site.Schedule.Valid() {
			site.Schedule, site.Later = DefaultSiteSchedule(), time.Time{}
			c.IslandSites[id] = site
			changed = true
		}
	}
	return changed
}
