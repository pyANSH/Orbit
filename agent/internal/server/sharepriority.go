// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// Orbit's own priority. On 2026-12-19 an Android build and an emulator on the Windows PC took the CPU from the
// shared mouse and the sound for minutes: the mic stream into a call dropped 19 s in 6 minutes and the mouse came
// home with "the device stopped answering". While this PC shares its mouse, takes another's, or plays another PC's
// sound, Orbit runs above normal priority (Windows), so such work waits for it instead.

// setPriority: tests say.
var setPriority = platform.SetAbovePriority

// shareWantsPriority: the config uses the shared mouse or another PC's sound.
func shareWantsPriority(c config.Config) bool {
	sm := c.ShareMouse
	return sm.On || sm.Accept || len(sm.Sound) > 0
}

// startPriority sets Orbit's priority and keeps it in line with the config from now on.
func (s *Server) startPriority() {
	apply := func(on bool) {
		if err := setPriority(on); err != nil {
			if !errors.Is(err, platform.ErrUnsupported) {
				logf("priority: %v", err)
			}
			return
		}
		if on {
			logf("priority: above normal (shared mouse and sound come before other programs' work)")
		} else {
			logf("priority: normal")
		}
	}
	on := shareWantsPriority(s.cfg.Get())
	if on {
		apply(true)
	}
	s.cfg.Watch(func(old, new config.Config) {
		if a, b := shareWantsPriority(old), shareWantsPriority(new); a != b {
			apply(b)
		}
	})
}
