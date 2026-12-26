// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"orbit/internal/model"
	"orbit/internal/platform"
)

// Listening phones and PCs share one mute per output. Only the last
// listener restores it, and only if Orbit originally muted that output.

// listenMuteMarker is where "Orbit muted this PC" survives a crash ("" = no marker; tests).
var listenMuteMarker = func() string { return filepath.Join(platform.DataDir(), "listen-muted") }

type muteVolume interface {
	Volume() (int, bool, error)
	SetMute(bool) error
}

// Windows can address the exact output after a default change.
type listenOutputs interface {
	listenOutput(string) (string, muteVolume, error)
	listenOutputIDs() ([]string, error)
}

type muteHold struct {
	id string
	vc muteVolume
}

type endpointMute struct {
	mu      sync.Mutex
	holders map[*activeLink]muteHold
	owned   map[string]bool // marker keys, including disconnected outputs
}

var speakerMute = newEndpointMute()

func newEndpointMute() *endpointMute {
	return &endpointMute{holders: make(map[*activeLink]muteHold), owned: make(map[string]bool)}
}

func (m *endpointMute) held(id string) bool {
	for _, h := range m.holders {
		if h.id == id {
			return true
		}
	}
	return false
}

// Acquire the new mute before releasing the old one. A failed move leaves
// the old hold intact. Reopening the same device respects a manual unmute.
func (m *endpointMute) hold(vc VolumeControl, l *activeLink, id string, live func() bool) bool {
	target := muteHold{vc: vc}
	if outputs, ok := vc.(listenOutputs); ok {
		var err error
		target.id, target.vc, err = outputs.listenOutput(id)
		if err != nil {
			return false
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Discovery may have outlived the link. Recheck under the same lock
	// as release so cleanup cannot finish between validation and the hold.
	if live != nil && !live() {
		return false
	}
	old, exists := m.holders[l]
	if exists && old.id == target.id {
		return true
	}
	if !m.held(target.id) {
		_, muted, err := target.vc.Volume()
		if err != nil || (live != nil && !live()) {
			return false
		}
		if !muted {
			if err := target.vc.SetMute(true); err != nil {
				return false
			}
			m.owned[muteKey(target.id)] = true
			m.writeMarker()
		}
	}
	m.holders[l] = target
	l.muted = true
	if exists {
		m.releaseLast(old)
	}
	return true
}

func (m *endpointMute) release(l *activeLink) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h, ok := m.holders[l]; ok {
		delete(m.holders, l)
		l.muted = false
		m.releaseLast(h)
	}
}

func (m *endpointMute) restore() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for l, h := range m.holders {
		delete(m.holders, l)
		l.muted = false
		m.releaseLast(h)
	}
}

func (m *endpointMute) releaseLast(h muteHold) {
	key := muteKey(h.id)
	if !m.owned[key] || m.held(h.id) {
		return
	}
	if err := h.vc.SetMute(false); err != nil {
		logf("listen: could not restore the muted output")
		return
	}
	delete(m.owned, key)
	m.writeMarker()
}

// Keep endpoint IDs out of the marker. Other platforms use the original
// single-output marker.
func muteKey(id string) string {
	if id == "" {
		return "1"
	}
	hash := sha256.Sum256([]byte(id))
	return hex.EncodeToString(hash[:])
}

func (m *endpointMute) writeMarker() {
	p := listenMuteMarker()
	if p == "" {
		return
	}
	if len(m.owned) == 0 {
		_ = os.Remove(p)
		return
	}
	b := []byte("1")
	if !m.owned["1"] {
		b, _ = json.Marshal(m.owned)
	}
	_ = os.WriteFile(p, b, 0o600)
}

func recoverListenMute(vc VolumeControl) { speakerMute.recover(vc) }

// Restore only an output that Orbit actually muted. A disconnected device
// stays in the marker for the next start or a subsequent listen on that device.
func (m *endpointMute) recover(vc VolumeControl) {
	p := listenMuteMarker()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	outputs, ok := vc.(listenOutputs)
	if !ok {
		if string(b) == "1" {
			if _, muted, err := vc.Volume(); err == nil && muted {
				_ = vc.SetMute(false)
			}
			_ = os.Remove(p)
		}
		return
	}
	// A pre-upgrade marker has no output identity. Never guess the current default.
	if string(b) == "1" {
		_ = os.Remove(p)
		return
	}
	var owned map[string]bool
	if json.Unmarshal(b, &owned) != nil || len(owned) == 0 {
		return
	}
	m.owned = owned
	ids, err := outputs.listenOutputIDs()
	if err != nil {
		return
	}
	for _, id := range ids {
		if id == "" || !m.owned[muteKey(id)] {
			continue
		}
		_, out, err := outputs.listenOutput(id)
		if err != nil {
			continue
		}
		_, muted, err := out.Volume()
		if err == nil && (!muted || out.SetMute(false) == nil) {
			delete(m.owned, muteKey(id))
		}
	}
	m.writeMarker()
}

func (s *Server) listenMute(l *activeLink, on bool) bool {
	if !on {
		speakerMute.release(l)
		return false
	}
	return s.holdListenMute(l, "", nil)
}

func (s *Server) holdListenMute(l *activeLink, id string, current func() bool) bool {
	if s.opt.Demo || s.opt.Volume == nil {
		return false
	}
	h := s.plink()
	return speakerMute.hold(s.opt.Volume, l, id, func() bool {
		// Hub operations drop h.mu before stopping a listener or restoring
		// its mute. Never keep h.mu across a device call.
		h.mu.Lock()
		active := h.active[l.key] == l
		h.mu.Unlock()
		return active && (current == nil || current())
	})
}

// postListenMute: POST /api/phone/link/listen/mute {"on":bool} — the listening phone mutes this PC's speakers or
// gives their sound back mid-stream → {"ok":true,"muted":bool}. 409 when this phone isn't listening.
func (s *Server) postListenMute(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if !linkPhone(p) {
		writeErr(w, http.StatusForbidden, "only paired phones use media links")
		return
	}
	var in struct {
		On bool `json:"on"`
	}
	r.Body = http.MaxBytesReader(baseWriter(w), r.Body, maxLinkReq)
	if !decode(w, r, &in) {
		return
	}
	l, ok := s.plink().running(p.DeviceID, model.LinkListen)
	if !ok {
		writeErr(w, http.StatusConflict, "not listening to "+s.cfg.Name())
		return
	}
	muted := s.listenMute(l, in.On)
	if in.On && !muted {
		writeErr(w, http.StatusConflict, s.cfg.Name()+" couldn't mute its speakers")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "muted": muted})
}
