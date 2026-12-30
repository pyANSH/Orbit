// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"testing"
	"time"
)

// logind with its IdleHint unset (sway and others never set it) says 0, which isn't known to be "just used".
func TestIdleKnownLogindUnset(t *testing.T) {
	old := idleRead
	reset := func() { idleSrc.src, idleSrc.known = "", false }
	t.Cleanup(func() { idleRead = old; reset() })
	for _, c := range []struct {
		src   string // the only source that answers, "" = none
		idle  time.Duration
		known bool
	}{
		{"logind", 0, false},
		{"logind", time.Minute, true},
		{"mutter", 0, true},
		{"screensaver", 0, true},
		{"", 0, false},
	} {
		reset()
		idleRead = func(s string) (time.Duration, bool) {
			if s != c.src {
				return 0, false
			}
			return c.idle, true
		}
		if d := UserIdle(); d != c.idle || IdleKnown() != c.known {
			t.Errorf("%q %v: idle %v, known %v", c.src, c.idle, d, IdleKnown())
		}
	}
}
