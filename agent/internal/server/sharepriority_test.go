// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"sync"
	"testing"

	"orbit/internal/config"
)

// Orbit goes above normal priority while the shared mouse or another PC's sound is used, and back when none is.
func TestPriorityFollowsSharing(t *testing.T) {
	var mu sync.Mutex
	var got []bool
	old := setPriority
	setPriority = func(on bool) error { mu.Lock(); got = append(got, on); mu.Unlock(); return nil }
	t.Cleanup(func() { setPriority = old })
	seen := func() []bool { mu.Lock(); defer mu.Unlock(); return append([]bool(nil), got...) }

	f := newFeat(t, nil)
	f.cfg.Update(func(c *config.Config) error { c.ShareMouse = config.ShareMouse{}; return nil })
	f.srv.startPriority()
	f.cfg.Update(func(c *config.Config) error { c.ShareMouse.Accept = true; return nil })
	waitUntil(t, func() bool { s := seen(); return len(s) == 1 && s[0] })
	f.cfg.Update(func(c *config.Config) error { c.ShareMouse.Sound = []string{"lap1"}; return nil }) // still wanted: no call
	f.cfg.Update(func(c *config.Config) error { c.ShareMouse.Accept, c.ShareMouse.Sound = false, nil; return nil })
	waitUntil(t, func() bool { s := seen(); return len(s) == 2 && !s[1] })
}
