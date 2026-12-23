// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"slices"
	"strings"
)

// Features removed in 5.1: Extensions, Focus and timers, Leaving (and order tracking, which had no id); in 5.1.8 the
// music screen. A config of an older version still names them; they load without an error and go with the next save.

// retiredFeatures are feature ids (PROTOCOL 48.5) that no longer exist: a featuresOff list may still hold them.
var retiredFeatures = []string{"extensions", "focus", "leave", "music"}

// retiredShortcut: a Home shortcut id of a removed feature ("leave", "leave:<minutes>"). "focus" stays: it now
// pauses Do Not Disturb.
func retiredShortcut(id string) bool { return id == "leave" || strings.HasPrefix(id, "leave:") }

// dropRetired takes the removed features out of featuresOff and Home's shortcuts; true = something changed.
func (c *Config) dropRetired() bool {
	n, m := len(c.FeaturesOff), len(c.HomeShortcuts)
	c.FeaturesOff = slices.DeleteFunc(c.FeaturesOff, func(id string) bool { return slices.Contains(retiredFeatures, id) })
	if len(c.FeaturesOff) == 0 {
		c.FeaturesOff = nil
	}
	c.HomeShortcuts = slices.DeleteFunc(c.HomeShortcuts, func(h HomeShortcut) bool { return retiredShortcut(h.ID) })
	return len(c.FeaturesOff) != n || len(c.HomeShortcuts) != m
}
