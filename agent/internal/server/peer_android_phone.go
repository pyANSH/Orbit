// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"net/netip"
	"strings"

	"orbit/internal/config"
	"orbit/internal/model"
)

// What this PC does only with an Android phone (compat.Profile.PhoneControl, ShareMouse.PhoneTarget): which phones
// it controls, through the Orbit app or Wireless debugging (adb), and where Phone screen's adb finds the phone. The
// features that use them stay in their own files: phonecontrol.go (the choice per phone), mirror*.go (Phone screen),
// sharemouse_phone.go and sharemouse_app.go (the shared mouse's phone tile).

// controlPhones lists the owner's Android phones (paired, never an iPhone or an accessory).
func (s *Server) controlPhones() []model.Device {
	cfg := s.cfg.Get()
	var out []model.Device
	for _, d := range s.reg.Snapshot(false) {
		if d.Kind != "phone" || !peerProfile(d.Kind, d.OS).PhoneControl || d.Source == "accessory" || d.Source == "self" || d.ParentID != "" {
			continue
		}
		if _, paired := cfg.Device(d.ID); !paired && !s.opt.Demo {
			continue
		}
		out = append(out, d)
	}
	return out
}

// phoneVia is the way in force for phone id, and whether it is the default (nothing stored): Wireless debugging
// when this PC already has an endpoint for the phone, else the Orbit app.
func phoneVia(c config.Config, id string) (via string, def bool) {
	if v := c.PhoneVia[id]; v == config.PhoneViaApp || v == config.PhoneViaAdb {
		return v, false
	}
	if c.Adb[id] != "" {
		return config.PhoneViaAdb, true
	}
	return config.PhoneViaApp, true
}

// viaApp reports whether this PC controls the phone through the Orbit app.
func (s *Server) viaApp(id string) bool {
	v, _ := phoneVia(s.cfg.Get(), id)
	return v == config.PhoneViaApp
}

// appStatus: ready | off (Control from your PC is off on the phone) | update (its app says nothing about control) |
// offline.
func appStatus(d model.Device) string {
	switch {
	case !d.Online || d.Off:
		return "offline"
	case d.Control == nil:
		return "update"
	case !d.Control.On:
		return "off"
	}
	return "ready"
}

// adbStatusOf: ready | setup (no Wireless debugging link on this PC) | offline.
func (s *Server) adbStatusOf(c config.Config, d model.Device) string {
	switch {
	case c.Adb[d.ID] == "" || s.adbClient().Path == "":
		return "setup"
	case !d.Online || d.Off:
		return "offline"
	}
	return "ready"
}

// adbPhone is the {id} device when it's a phone; else the reply is written.
func (s *Server) adbPhone(w http.ResponseWriter, r *http.Request) (model.Device, bool) {
	d, ok := s.reg.Device(r.PathValue("id"))
	switch {
	case !ok:
		writeErr(w, http.StatusNotFound, "unknown device")
	case d.Kind != "phone" || d.Source == "accessory" || d.ParentID != "" || d.Source == "self":
		writeErr(w, http.StatusBadRequest, "only an Android phone's screen can be shown here")
	default:
		return d, true
	}
	return model.Device{}, false
}

// phoneHost: the phone's Tailscale IP, else its home-network IP, else "". Only addresses of those two kinds: the
// phone reports them itself, and adb pair / connect go there with this PC's pairing code and files.
func phoneHost(d model.Device) string {
	ip := func(s string) string {
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil || a.Zone() != "" || a.IsUnspecified() || a.IsLoopback() {
			return ""
		}
		return a.Unmap().String()
	}
	var ts, lan string
	if n := d.Network; n != nil {
		ts, lan = ip(n.TailscaleIP), ip(n.LanIP)
	}
	if h := ip(d.Host); ts == "" && h != "" {
		if a, _ := netip.ParseAddr(h); IsTailscale(a) {
			ts = h
		} else if lan == "" {
			lan = h
		}
	}
	if a, err := netip.ParseAddr(ts); err == nil && IsTailscale(a) {
		return ts
	}
	if a, err := netip.ParseAddr(lan); err == nil && lanSource(a) {
		return lan
	}
	return ""
}
