// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"unicode"
)

// ControlScreen is the control screen (PROTOCOL 55): one full-screen page of controls on a display of the user's
// choosing, usually a small second monitor. Enabled: open it when Orbit starts (and keep it open: it comes back when
// its display does). Monitor: the display's device name as Windows gives it ("\\.\DISPLAY2"); Label: how that
// display was described when it was picked ("1024 × 600"), shown while it isn't connected. Layout: how it looks and
// what is on it (PROTOCOL 55.2, controllayout.go); nil is the default one. Behind: it sits behind every window,
// see-through, instead of in front of them all (PROTOCOL 60.5). Windows only for now.
type ControlScreen struct {
	Enabled bool           `json:"enabled,omitempty"`
	Monitor string         `json:"monitor,omitempty"`
	Label   string         `json:"label,omitempty"`
	Layout  *ControlLayout `json:"layout,omitempty"`
	Behind  bool           `json:"behind,omitempty"`
}

// MaxControlMonitor is the longest display name kept (Windows' are 32 UTF-16 units at most).
const MaxControlMonitor = 64

// ValidControlMonitor: a display name the control screen may keep ("" = none picked yet).
func ValidControlMonitor(s string) bool {
	return len(s) <= MaxControlMonitor && !strings.ContainsFunc(s, unicode.IsControl)
}

// fix drops a display name or label that can't be one and a layout that isn't valid, and turns the screen off when
// no display is picked; it reports whether anything changed.
func (c *ControlScreen) fix() (changed bool) {
	if !ValidControlMonitor(c.Monitor) {
		c.Monitor, c.Label, changed = "", "", true
	}
	if !ValidControlMonitor(c.Label) {
		c.Label, changed = "", true
	}
	if c.Layout != nil && c.Layout.Valid() != nil {
		c.Layout, changed = nil, true
	}
	if c.Enabled && c.Monitor == "" {
		c.Enabled, changed = false, true
	}
	return changed
}
