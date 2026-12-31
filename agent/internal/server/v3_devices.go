// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
)

// The device list and settings on the live event stream (docs/V3-API.md 1, 3, 5). Anything that may have changed
// a device (registry rounds, phone reports, config edits, actions) calls devicesChanged; the list is rebuilt at
// most every devicesEvery and published only when it differs from the last one, ignoring fields that move on
// their own (timestamps, latency, a playing track's position).

var (
	devicesEvery = 250 * time.Millisecond // coalescing window: at most 4 "devices" events a second
	devicesPoll  = 3 * time.Second        // while someone listens: this PC's own battery, network, volume, media
)

type devicesFeed struct {
	mu        sync.Mutex
	scheduled bool   // a rebuild is pending
	last      []byte // fingerprint of the last published list (nil = none yet)
	pub       sync.Mutex
}

// devicesEvent is the "devices" event: the full list, same shape as GET /api/devices.
type devicesEvent struct {
	Devices []model.Device `json:"devices"`
}

// configEvent is the "config" event and the hello snapshot's "config". LANPrompt: lanAuto wants the home network
// transport and the dashboard should ask "Allow Orbit on your home network?" (POST /api/connections/lan/allow).
type configEvent struct {
	Labs      config.Labs    `json:"labs"`
	Modules   config.Modules `json:"modules"`
	LANPrompt bool           `json:"lanPrompt,omitempty"`
	Island    config.Island  `json:"island"` // docs/SYNC.md 1
	Sync      config.Sync    `json:"sync"`
	Off       []string       `json:"offFeatures"`      // the features off on this PC (PROTOCOL 48.5, features.go)
	On        []string       `json:"onFeatures"`       // the features on: with Off, every feature this PC has
	Paused    bool           `json:"paused,omitempty"` // Orbit is paused or off (PROTOCOL 48.2)
	OrbitOff  bool           `json:"orbitOff,omitempty"`
	Advanced  bool           `json:"advancedSettings"` // Settings → About → "Advanced settings"
}

func (s *Server) configEvent(c config.Config) configEvent {
	return configEvent{Labs: c.Labs, Modules: c.Modules, LANPrompt: s.lanPrompt(), Island: c.Island, Sync: c.Sync,
		Off: s.offFeatures(c), On: s.onFeatures(c), Paused: c.Privacy.Paused(s.opt.Now()), OrbitOff: c.Privacy.Off,
		Advanced: c.AdvancedSettings}
}

func init() {
	snapshotParts = append(snapshotParts,
		func(s *Server, r *http.Request, snap map[string]any) {
			if s.reg == nil {
				return
			}
			devs := uniqueIDs(s.reg.Snapshot(false), func(d model.Device) string { return d.ID })
			if p := peerOf(r); p == nil || !p.Local {
				devs = withoutTrust(devs)
			}
			if !seesLocation(peerOf(r)) {
				devs = withoutLocation(devs)
			}
			snap["devices"] = devs
		},
		func(s *Server, r *http.Request, snap map[string]any) {
			snap["config"] = s.configEvent(s.cfg.Get())
			snap["now"] = s.now()
		})
}

// devicesChanged schedules a rebuild of the device list (no-op while nobody listens). Never blocks.
func (s *Server) devicesChanged() {
	f := &s.devFeed
	f.mu.Lock()
	defer f.mu.Unlock()
	if s.events.Subscribers() == 0 {
		f.last = nil // the next subscriber starts from its hello snapshot anyway
		return
	}
	if f.scheduled {
		return
	}
	f.scheduled = true
	time.AfterFunc(devicesEvery, s.publishDevices)
}

// publishDevices rebuilds the list and publishes it if it changed.
func (s *Server) publishDevices() {
	f := &s.devFeed
	f.mu.Lock()
	f.scheduled = false
	f.mu.Unlock()
	if s.reg == nil || s.events.Subscribers() == 0 {
		return
	}
	f.pub.Lock() // one rebuild at a time, so an older list is never published after a newer one
	defer f.pub.Unlock()
	devs := uniqueIDs(s.reg.Snapshot(false), func(d model.Device) string { return d.ID })
	fp := devicesFingerprint(devs)
	f.mu.Lock()
	same := bytes.Equal(fp, f.last)
	f.last = fp
	f.mu.Unlock()
	s.phoneControlPublish() // PROTOCOL 52.2: a phone's report, presence or adb link changed what it shows
	if same {
		return
	}
	public := devicesEvent{withoutTrust(devs)}
	noLocation := devicesEvent{withoutLocation(public.Devices)}
	s.events.publishWith("devices", func(sub *eventSub) (any, bool) {
		if sub.local() {
			return devicesEvent{devs}, true
		}
		if !seesLocation(sub.peer) {
			return noLocation, true
		}
		return public, true
	})
}

// watchDevices re-checks the list every devicesPoll while anyone listens: this PC's battery, network and
// volume are read live, not pushed.
func (s *Server) watchDevices(ctx context.Context) {
	t := time.NewTicker(devicesPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if s.events.Subscribers() > 0 {
				s.devicesChanged()
			}
		}
	}
}

// configChanged runs after every config update: settings (labs, modules) go out as a "config" event, and names,
// overrides, trust and caps may have changed the device list.
func (s *Server) configChanged(old, new config.Config) {
	s.dropPCImages(old, new)
	if old.Labs != new.Labs || old.Modules != new.Modules || !islandEqual(old.Island, new.Island) || old.Sync != new.Sync ||
		!slices.Equal(s.offFeatures(old), s.offFeatures(new)) || old.Privacy.Off != new.Privacy.Off ||
		old.AdvancedSettings != new.AdvancedSettings {
		s.events.Publish("config", s.configEvent(new))
	}
	if old.LANAuto != new.LANAuto {
		s.kickAlt()
	}
	if old.ClipboardSync != new.ClipboardSync {
		s.syncClipWatch()
	}
	s.devicesChanged()
}

// withoutTrust drops the trust level: only the local session sees it (docs/V3-API.md 3).
func withoutTrust(devs []model.Device) []model.Device {
	out := make([]model.Device, len(devs))
	for i, d := range devs {
		d.Trust = ""
		d.IOS = nil // permission readings are for the local dashboard only
		out[i] = d
	}
	return out
}

// seesLocation: positions go to this PC's dashboard and to devices with "location" allowed (PROTOCOL 19.5).
func seesLocation(p *auth.Peer) bool {
	return p != nil && (p.Local || p.Can(auth.PermLocation) == auth.Allow)
}

// withoutLocation drops every position: a phone's or laptop's fix and where an accessory was last seen.
func withoutLocation(devs []model.Device) []model.Device {
	out := make([]model.Device, len(devs))
	for i, d := range devs {
		d.Location = nil
		out[i] = d
	}
	return out
}

// devicesFingerprint is the list without the fields that change on their own. A playing track keeps its start
// time (at − position, to 2 s) instead of its position, so a seek counts and playing on doesn't.
func devicesFingerprint(devs []model.Device) []byte {
	norm := make([]model.Device, len(devs))
	for i, d := range devs {
		d.UpdatedAt, d.LastSeen = time.Time{}, nil
		if d.Network != nil {
			n := *d.Network
			n.LatencyMs = 0
			d.Network = &n
		}
		if d.Media != nil {
			m := *d.Media
			if m.State == model.MediaPlaying {
				m.PositionMs = (m.At.UnixMilli() - m.PositionMs) / 2000
			}
			m.At = time.Time{}
			d.Media = &m
		}
		norm[i] = d
	}
	b, _ := json.Marshal(norm)
	return b
}

// islandEqual compares two island settings by value.
func islandEqual(a, b config.Island) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return bytes.Equal(ja, jb)
}
