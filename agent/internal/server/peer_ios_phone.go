// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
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

const openIPhone = "Open Orbithread on iPhone and try again."

// iPhoneRingError covers the two ways a ring can arrive. Local playback needs
// no notification permission. A push alert can repeat, but has no remote stop.
func (s *Server) iPhoneRingError(d model.Device, stop bool) string {
	if d.IOS == nil || s.opt.Demo {
		return ""
	}
	if !d.IOS.Find && !stop {
		return "Turn on Find my devices in Orbithread on iPhone."
	}
	if d.IOS.Foreground {
		return ""
	}
	if stop {
		return "Open Orbithread on iPhone to stop the alert."
	}
	if d.IOS.Push == "on" {
		if d.IOS.Notifications != "allowed" {
			return "Allow notifications for Orbithread on iPhone or open the app."
		}
		if s.canAlertIPhone(d) {
			return ""
		}
	}
	return openIPhone
}

func (s *Server) canAlertIPhone(d model.Device) bool {
	return d.IOS != nil && d.IOS.Push == "on" && d.IOS.Notifications == "allowed" &&
		slices.ContainsFunc(s.pushTargets(), func(target config.Device) bool { return target.ID == d.ID })
}

// The phone fetches each file with its own pairing. An explicit denial
// on this PC makes the download impossible, even for a send started here.
func (s *Server) iPhoneFilesDenied(id string) bool {
	rep, ok := s.reg.Report(id)
	if !ok || !strings.EqualFold(rep.OS, "ios") {
		return false
	}
	d, paired := s.cfg.Get().Device(id)
	return paired && peerFor(d).Can(auth.PermFiles) == auth.Deny
}

const allowIPhoneFiles = "Allow Files for this iPhone in Orbithread's paired device settings on this PC."

// The app can close just after a poll. Withdraw an unread request without
// expiring a camera prompt that the user is already considering.
func (b *inboxes) withdraw(phone, id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	in := b.m[phone]
	if in == nil {
		return false
	}
	for i, q := range in.msgs {
		if q.msg.ID == id {
			in.bytes -= q.size
			b.total -= q.size
			in.msgs = slices.Delete(in.msgs, i, i+1)
			return true
		}
	}
	return false
}

const iPhonePickupWait = 5 * time.Second

func (s *Server) sendPhoneRing(d model.Device, req model.ActionRequest) {
	m := s.newMsg(req.Action, d.ID, model.RingBody{})
	s.send(m)
	if d.IOS == nil || !d.IOS.Foreground || req.Action != model.ActRing {
		return
	}
	s.opt.After(iPhonePickupWait, func() {
		if s.inbox.withdraw(d.ID, m.ID) && req.ActionID != "" {
			s.publishAction(model.ActionEvent{ActionID: req.ActionID, Device: d.ID, Action: req.Action, State: model.ActionFailed, Error: openIPhone})
		}
	})
}
