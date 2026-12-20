// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"path/filepath"
	"slices"
	"strings"
)

// Screenshots from phones (PROTOCOL 29.2, 29.3). The zero value is the default: on, saved into the default
// folder and copied to the clipboard.
type Screenshots struct {
	Off         bool   `json:"off,omitempty"`         // "Screenshots from phones" off: POST /api/phone/screenshot answers 409
	NoClipboard bool   `json:"noClipboard,omitempty"` // don't copy them to the clipboard
	NoSave      bool   `json:"noSave,omitempty"`      // don't save them (clipboard and island card only)
	Folder      string `json:"folder,omitempty"`      // absolute folder; "" = DefaultScreenshotsFolder
	Pinned      string `json:"pinned,omitempty"`      // the folder Orbit pinned to Explorer's Quick Access (PROTOCOL 31.3)
}

// MaxFolderLen caps a configured folder path (bytes).
const MaxFolderLen = 1024

// ValidScreenshotsFolder reports whether f may be stored as the folder: "" (the default) or a clean absolute
// path without control characters.
func ValidScreenshotsFolder(f string) bool {
	if f == "" {
		return true
	}
	if len(f) > MaxFolderLen || !filepath.IsAbs(f) || strings.ContainsFunc(f, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return false
	}
	return localFolder(f)
}

// localFolder refuses network and device paths: UNC (\\server\share, //server/share), \\?\ and \\.\ (device
// namespace, \\?\UNC\…), and on Windows anything not on a drive letter ("C:\…") or with a colon past it
// (an alternate data stream). A phone's screenshot must land on this PC's own disk.
func localFolder(f string) bool {
	if len(f) >= 2 && (f[0] == '\\' || f[0] == '/') && (f[1] == '\\' || f[1] == '/') {
		return false
	}
	if filepath.Separator == '\\' {
		v := filepath.VolumeName(f)
		if len(v) != 2 || v[1] != ':' || !(v[0] >= 'A' && v[0] <= 'Z' || v[0] >= 'a' && v[0] <= 'z') || strings.Contains(f[2:], ":") {
			return false
		}
	}
	return true
}

// PCShots puts the screenshots taken on this PC on every paired device's clipboard (PROTOCOL 31.1). On by default
// (a config.json without "on", migratePCShots).
type PCShots struct {
	On bool `json:"on"`
	// Targets are the devices picked before 5.2, when screenshots were sent as files: kept, no longer read.
	Targets []string `json:"targets,omitempty"`
	// Phone is the one phone of 4.0 previews: read once as Targets = [Phone] (fix) and never written again.
	Phone string `json:"phone,omitempty"`
}

// MaxShotTargets caps the devices one screenshot goes to.
const MaxShotTargets = 8

// fix moves the old single phone into Targets and keeps the list trimmed, deduplicated and capped.
func (p *PCShots) fix() (changed bool) {
	if p.Phone != "" {
		if len(p.Targets) == 0 {
			p.Targets = []string{p.Phone}
		}
		p.Phone, changed = "", true
	}
	ids := make([]string, 0, len(p.Targets))
	for _, id := range p.Targets {
		id = strings.TrimSpace(id)
		if id != "" && len(id) <= maxDeviceIDLen && !slices.Contains(ids, id) && len(ids) < MaxShotTargets {
			ids = append(ids, id)
		}
	}
	if !slices.Equal(ids, p.Targets) {
		p.Targets, changed = ids, true
	}
	if len(p.Targets) == 0 && p.Targets != nil {
		p.Targets = nil // stored as no key
	}
	return changed
}
