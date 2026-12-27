// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/orbitsaver"
	"orbit/internal/platform"
)

// PROTOCOL 16 on this machine: sleep timers (Status.pending), keep awake, volume, charge limit, walk-away lock.

// VolumeControl is the default playback device (tests replace it).
type VolumeControl interface {
	Volume() (level int, muted bool, err error)
	SetVolume(level int) error
	SetMute(on bool) error
}

type audioVolume struct{}

func (audioVolume) Volume() (int, bool, error) { return audio.Volume() }
func (audioVolume) SetVolume(level int) error  { return audio.SetVolume(level) }
func (audioVolume) SetMute(on bool) error      { return audio.SetMute(on) }

const (
	volumeTTL     = 2 * time.Second // Status reads the endpoint at most this often
	chargeEvery   = time.Minute
	walkAwayEvery = 10 * time.Second
)

type powerState struct {
	mu      sync.Mutex
	pending *model.Pending
	stop    func() bool // the agent timer behind pending (nil for shutdown.exe timers)
	gen     int         // bumped whenever pending is replaced or cleared
	awake   bool
	vol     *model.Volume
	volAt   time.Time
	demoVol model.Volume
	charge  chargeWatch
	walk    walkAway
}

// delayed schedules action in delaySec (> 0), replacing any earlier delayed action. shutdown/restart use
// shutdown.exe /t (abortable with /a); the others run on an agent timer. The returned func starts it and must
// run after the response is out.
func (s *Server) delayed(action string, delaySec int) func() {
	prev, _ := s.clearTimer()
	s.pw.mu.Lock()
	s.pw.gen++
	gen := s.pw.gen
	s.pw.pending = &model.Pending{Action: action, At: s.opt.Now().Add(time.Duration(delaySec) * time.Second).UTC()}
	s.pw.mu.Unlock()
	return func() {
		if prev == model.ActShutdown || prev == model.ActRestart {
			s.opt.Exec.Do(model.ActCancel, 0) // shutdown.exe takes one timer at a time
		}
		if action == model.ActShutdown || action == model.ActRestart {
			s.schedule(actDelay, func() {
				if err := s.opt.Exec.Do(action, delaySec); err != nil {
					logf("action %s: %v", action, err)
					s.dropPending(gen)
				}
			})
			return
		}
		stop := s.opt.After(time.Duration(delaySec)*time.Second, func() {
			if !s.dropPending(gen) {
				return // cancelled or replaced meanwhile
			}
			s.devicesChanged() // the timer is gone from Status.pending
			if err := s.opt.Exec.Do(action, 0); err != nil {
				logf("delayed %s: %v", action, err)
			}
		})
		s.pw.mu.Lock()
		defer s.pw.mu.Unlock()
		if s.pw.gen != gen {
			stop()
			return
		}
		s.pw.stop = stop
	}
}

// dropPending clears pending if it is still generation gen.
func (s *Server) dropPending(gen int) bool {
	s.pw.mu.Lock()
	defer s.pw.mu.Unlock()
	if s.pw.gen != gen {
		return false
	}
	s.pw.pending, s.pw.stop = nil, nil
	s.pw.gen++
	return true
}

// clearTimer forgets the pending delayed action and stops its agent timer. prev is its action ("" if none or
// already due); stopped reports whether an agent timer was stopped before it fired.
func (s *Server) clearTimer() (prev string, stopped bool) {
	s.pw.mu.Lock()
	defer s.pw.mu.Unlock()
	if p := s.pw.pending; p != nil && p.At.After(s.opt.Now()) {
		prev = p.Action
	}
	if s.pw.stop != nil {
		stopped = s.pw.stop()
	}
	s.pw.pending, s.pw.stop = nil, nil
	s.pw.gen++
	return prev, stopped
}

func (s *Server) setKeepAwake(on bool) error {
	if err := s.opt.KeepAwake(on); err != nil {
		return err
	}
	s.pw.mu.Lock()
	s.pw.awake = on
	s.pw.mu.Unlock()
	logf("keep awake: %v", on)
	return nil
}

func (s *Server) applyVolume(req model.ActionRequest) error {
	var err error
	switch req.Action {
	case model.ActVolumeSet:
		err = s.opt.Volume.SetVolume(*req.Value)
	default:
		err = s.opt.Volume.SetMute(req.Action == model.ActMuteOn)
	}
	s.pw.mu.Lock()
	s.pw.volAt = time.Time{} // re-read on the next status
	s.pw.mu.Unlock()
	return err
}

// demoApply pretends an action ran so the demo dashboard shows timers, keep awake and volume changing.
func (s *Server) demoApply(req model.ActionRequest, delay int) {
	s.pw.mu.Lock()
	defer s.pw.mu.Unlock()
	switch {
	case req.Action == model.ActCancel:
		s.pw.pending = nil
	case req.Action == model.ActKeepAwake || req.Action == model.ActAllowSleep:
		s.pw.awake = req.Action == model.ActKeepAwake
	case req.Action == model.ActVolumeSet:
		s.pw.demoVol.Level = *req.Value
	case req.Action == model.ActMuteOn || req.Action == model.ActMuteOff:
		s.pw.demoVol.Muted = req.Action == model.ActMuteOn
	case delay > 0:
		s.pw.pending = &model.Pending{Action: req.Action, At: s.opt.Now().Add(time.Duration(delay) * time.Second).UTC()}
	}
}

// live adds pending, keepAwake, gaming mode and volume to this agent's Status (registry.SetLive).
func (s *Server) live(st *model.Status) {
	now := s.opt.Now()
	s.pw.mu.Lock()
	if p := s.pw.pending; p != nil && p.At.After(now) {
		c := *p
		st.Pending = &c
	}
	st.KeepAwake = s.pw.awake
	s.pw.mu.Unlock()
	st.Upcoming = s.upcomingStatus() // PROTOCOL 26.6 (rules_upcoming.go)
	if slices.Contains(st.Actions, model.ActVolumeSet) {
		st.Volume = s.volume(now)
	}
	if s.saverOn() { // PROTOCOL 18: Orbit power saver; powerSaver for phones and PCs from before it
		st.OrbitSaver, st.PowerSaver, st.OrbitSaverWhy = true, true, s.opt.Saver.Get().Why
	}
	if slices.Contains(st.Actions, model.ActGamingOn) { // PROTOCOL 18.1
		p := s.cfg.Get().Agents
		st.Gaming = s.gamingNow(p, now)
		if p.Gaming.On(now) {
			u := p.Gaming.Until.UTC()
			st.GamingUntil = &u
		}
	}
	if slices.Contains(st.Actions, model.ActCodingOn) { // PROTOCOL 53
		st.CodingMode = s.codingStatus()
	}
	c := s.cfg.Get() // PROTOCOL 48.5: what's on here, for other devices' counts
	st.Features = &model.FeatureState{On: s.onFeatures(c), Off: s.offFeatures(c)}
	st.Look = s.look()          // PROTOCOL 69 (look.go)
	st.Looks = looksOf(c)       // PROTOCOL 69.1 (lookdevices.go)
	st.Media = s.nowPlaying()   // PROTOCOL 22.1 (media.go)
	st.DNDState = s.dndStatus() // docs/SYNC.md 4 (sync.go)
}

// ---- the system's power saver (Coding mode's) ---------------------------------------------------------

// PowerSaver is the system's power saver (powersave.Saver; tests replace it): the power plan, Low Power Mode or
// power-profiles-daemon's power-saver profile. Only Coding mode switches it now (its own power saver step); Orbit
// power saver (orbitsaver.go) took the button's place. failed names the parts that couldn't be changed; err means
// nothing could be done.
type PowerSaver interface {
	Active() bool
	On() (failed []string, err error)
	Off() (failed []string, err error)
}

func (s *Server) volume(now time.Time) *model.Volume {
	s.pw.mu.Lock()
	defer s.pw.mu.Unlock()
	if s.opt.Demo {
		v := s.pw.demoVol
		return &v
	}
	if s.pw.volAt.IsZero() || now.Sub(s.pw.volAt) > volumeTTL || now.Before(s.pw.volAt) {
		s.pw.vol, s.pw.volAt = nil, now
		if level, muted, err := s.opt.Volume.Volume(); err == nil {
			s.pw.vol = &model.Volume{Level: level, Muted: muted}
		}
	}
	if s.pw.vol == nil {
		return nil
	}
	v := *s.pw.vol
	return &v
}

// ---- charge limit -------------------------------------------------------------------------------------

// chargeWatch toasts once per charge session (plugged in → unplugged) when the battery reaches the limit.
type chargeWatch struct{ notified bool }

func (c *chargeWatch) step(b *model.Battery, limit int) (notify bool) {
	if limit <= 0 || b == nil || !b.Plugged {
		c.notified = false
		return false
	}
	if b.Level >= limit && !c.notified {
		c.notified = true
		return true
	}
	return false
}

func (s *Server) checkCharge() {
	b := s.opt.Battery()
	s.saverBattery(b)           // Orbit power saver's battery rule (orbitsaver.go)
	if !s.featureOn("alerts") { // Battery alerts turned off here (PROTOCOL 48.5)
		return
	}
	cfg := s.cfg.Get()
	s.pw.mu.Lock()
	notify := s.pw.charge.step(b, cfg.ChargeLimit)
	s.pw.mu.Unlock()
	if notify {
		logf("charge limit %d %% reached (%d %%)", cfg.ChargeLimit, b.Level)
		s.opt.Desktop.Notify(platform.Note{Title: fmt.Sprintf("Unplug — %d%%", b.Level),
			Text: fmt.Sprintf("%s reached its %d%% charge limit.", cfg.Name, cfg.ChargeLimit)})
	}
}

// ---- walk-away lock -----------------------------------------------------------------------------------

// walkAway is the walk-away state machine: armed once the device is seen connected, fires once when it has
// been gone for the grace period, re-armed only by seeing it connected again.
type walkAway struct {
	name  string // BtName the state belongs to
	armed bool
	last  time.Time // last poll that saw it connected
}

func (w *walkAway) step(cfg config.WalkAway, devs []platform.BTDevice, now time.Time) (lock bool) {
	name := strings.TrimSpace(cfg.BtName)
	if !cfg.Enabled || name == "" {
		*w = walkAway{}
		return false
	}
	if !strings.EqualFold(w.name, name) {
		*w = walkAway{name: name}
	}
	if slices.ContainsFunc(devs, func(d platform.BTDevice) bool { return d.Connected && strings.EqualFold(d.Name, name) }) {
		w.armed, w.last = true, now
		return false
	}
	if w.armed && now.Sub(w.last) >= cfg.Grace() {
		w.armed = false
		return true
	}
	return false
}

func (s *Server) checkWalkAway(ctx context.Context) {
	cfg := s.cfg.Get().WalkAwayLock
	var devs []platform.BTDevice
	if cfg.Enabled && strings.TrimSpace(cfg.BtName) != "" {
		var err error
		if devs, err = s.opt.Bluetooth(ctx); err != nil {
			if ctx.Err() == nil && !errors.Is(err, platform.ErrUnsupported) {
				logf("walk-away lock: %v", err)
			}
			return // unknown is not "gone"
		}
	}
	devs = s.walkAwayDistance(ctx, cfg, devs)
	s.pw.mu.Lock()
	lock := s.pw.walk.step(cfg, devs, s.opt.Now())
	s.pw.mu.Unlock()
	if !lock {
		return
	}
	if s.opt.DryRun {
		logf("dry-run: walk-away lock (%s gone)", cfg.BtName)
		return
	}
	logf("walk-away lock: %s gone for %s", cfg.BtName, cfg.Grace())
	if err := s.opt.Exec.Do(model.ActLock, 0); err != nil {
		logf("walk-away lock: %v", err)
	}
}

// walkAwayScan is how long each walk-away check listens to BLE advertisements when MinRSSI is set.
const walkAwayScan = 4 * time.Second

// walkAwayDistance applies MinRSSI: it listens to BLE advertisements for walkAwayScan and, for the picked device
// when it was heard, sets Connected to "heard at least MinRSSI strong" (median of the scan). Not heard, no BLE
// radio, or MinRSSI 0: devs is returned as is, and the connection alone decides.
func (s *Server) walkAwayDistance(ctx context.Context, cfg config.WalkAway, devs []platform.BTDevice) []platform.BTDevice {
	if cfg.MinRSSI >= 0 || !cfg.Enabled || s.opt.BLERSSI == nil {
		return devs
	}
	i := slices.IndexFunc(devs, func(d platform.BTDevice) bool { return strings.EqualFold(d.Name, strings.TrimSpace(cfg.BtName)) })
	if i < 0 {
		return devs
	}
	r, err := s.opt.BLERSSI(ctx, walkAwayScan)
	if err != nil {
		return devs
	}
	m, ok := platform.RSSIMedian(r[platform.BTAddrKey(devs[i].ID)])
	if !ok {
		return devs
	}
	out := slices.Clone(devs)
	out[i].Connected = m >= cfg.MinRSSI
	return out
}

// watch runs the charge limit (with Orbit power saver's battery rule) and walk-away loops until ctx ends. While Orbit
// power saver is on both look less often (orbitsaver.Interval).
func (s *Server) watch(ctx context.Context) {
	tick := time.NewTicker(walkAwayEvery)
	defer tick.Stop()
	s.checkCharge()
	now := time.Now()
	charged, walked := now, now
	for {
		select {
		case <-ctx.Done():
			return
		case now = <-tick.C:
		}
		on := s.saverOn()
		if now.Sub(charged) >= orbitsaver.Interval(orbitsaver.ScanBattery, chargeEvery, on)-time.Second {
			charged = now
			s.checkCharge()
		}
		if every := orbitsaver.Interval(orbitsaver.ScanWalkAway, walkAwayEvery, on); now.Sub(walked) >= every-time.Second {
			walked = now
			c, cancel := context.WithTimeout(ctx, walkAwayEvery)
			s.checkWalkAway(c)
			cancel()
		}
	}
}

// getBluetooth lists the paired Bluetooth devices (Settings → Walk-away lock).
func (s *Server) getBluetooth(w http.ResponseWriter, r *http.Request) {
	if s.opt.Demo {
		writeJSON(w, http.StatusOK, map[string]any{"devices": []platform.BTDevice{
			{ID: "bt:A0B1C2D3E4F5", Name: "Pixel 8", Connected: true},
			{ID: "bt:F8DF15A1B2C3", Name: "WH-1000XM5", Connected: true}}})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	devs, err := s.opt.Bluetooth(ctx)
	if err != nil && !errors.Is(err, platform.ErrUnsupported) {
		writeErr(w, http.StatusInternalServerError, "couldn't list Bluetooth devices: "+err.Error())
		return
	}
	if devs == nil {
		devs = []platform.BTDevice{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devs})
}
