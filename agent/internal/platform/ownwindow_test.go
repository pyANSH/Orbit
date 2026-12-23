// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "testing"

// Of Orbit's own windows only the dashboard's main window is listed, and only for a test session's list
// (ListTestWindows): never the island, overlays or helpers, never the flyout (no dashboard), never for sharing.
func TestOwnWindowListed(t *testing.T) {
	for _, c := range []struct {
		id, dash uint64
		test     bool
		want     bool
	}{
		{7, 7, true, true},   // the dashboard, for a test session
		{7, 7, false, false}, // the dashboard, for sharing a window
		{8, 7, true, false},  // the island or another overlay
		{7, 0, true, false},  // no dashboard open (or it is the flyout)
		{0, 0, true, false},
	} {
		if got := ownWindowListed(c.id, c.dash, c.test); got != c.want {
			t.Errorf("ownWindowListed(%d, %d, %v) = %v", c.id, c.dash, c.test, got)
		}
	}
}
