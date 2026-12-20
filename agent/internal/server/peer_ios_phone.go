// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"slices"

	"orbit/internal/config"
)

// What this PC does only with an iPhone (compat.Profile.Push.Relay): which phones are reached through the push
// relay while their app is closed (iospush.go sends). The iPhone's clipboard and files come and go through the same
// inboxes as any phone's (the app takes them while it is open); nothing on this side depends on the system.

// pushTargets lists the paired iPhones to push to (none while the Labs switch is off). An Android phone never
// counts, even with a stray target.
func (s *Server) pushTargets() []config.Device {
	cfg := s.cfg.Get()
	if !cfg.Labs.IOSPush || s.opt.Demo {
		return nil
	}
	return slices.DeleteFunc(cfg.Devices, func(d config.Device) bool {
		// a device that isn't a PC is a phone here (pairing's default kind), so one that didn't say its kind is too
		return d.Push == nil || d.Agent() || !peerProfile(cmp.Or(d.Kind, "phone"), d.OS).Push.Relay
	})
}
