// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Cross-device sync (docs/SYNC.md 3, 4): the two sync switches (sync_settings), "start playing anywhere,
// everything else pauses" (media_sync) and Do Not Disturb that follows across devices (dnd_sync).
//
// Rules shared with the phones:
//   - Only local, user-initiated changes are sent. A change this PC makes because of a sync message
//     (appliedFromSync) or a media command Orbit itself issued (a remote control, a call pausing or resuming
//     media) is remembered for syncEcho and never sent.
//   - Only play-starts send media_sync; pauses never do.
//   - Newest `at` wins. A media_sync older than this PC's own latest play-start is ignored; `at` is clamped to at
//     most syncSkew in the future (and 5 min in the past, like every message).
//   - While a call is in progress nothing is sent, and a received media_sync cancels the call's "resume media
//     afterwards": a call never resumes media that another device took over.
//   - Duplicates (PC relay + phone link) are dropped by the message id (seenSet).

const (
	syncEcho      = 5 * time.Second // appliedFromSync, and how long an Orbit-issued media command explains a play-start
	syncSkew      = 2 * time.Second // clock skew tolerance: a sync `at` is never later than now + this
	syncMediaPoll = time.Second     // the media session is read through nowPlaying's 2 s cache
	syncDNDPoll   = 3 * time.Second
)

// Injectable for tests.
var (
	dndRead     = platform.DNDState
	dndSet      = platform.SetDND
	dndSettable = platform.DNDSettable
)

type syncState struct {
	mu           sync.Mutex
	orbitMedia   time.Time // the last media command Orbit issued on this PC
	appliedMedia time.Time // the last media change made because of a media_sync (appliedFromSync)
	appliedDND   time.Time // the last DND change made because of a dnd_sync (appliedFromSync)
	mediaKnown   bool      // playing holds an observed state (false: the next reading is only a baseline)
	playing      bool
	playStart    time.Time // this PC's latest play-start (zero: playing since before Orbit looked)
	dndKnown     bool
	dnd          bool // this PC's DND as last read
	quietKnown   bool
	quiet        bool       // this PC's quiet time (popups.quiet: the hours or a pause) as last seen
	skipHours    time.Time  // another device's "off" ended the quiet hours early: they count as off until then
	dndAt        time.Time  // the newest DND change seen (local or received): older dnd_sync messages lose
	follow       *dndFollow // Windows can't switch DND: the device whose DND Orbit follows by staying quiet
}

// dndFollow: another device is in Do Not Disturb, and this PC (which can't switch its own) keeps Orbit's toasts
// quiet until it turns DND off.
type dndFollow struct {
	device, name string
	at           time.Time
}

// markOrbitMedia records a media command Orbit issues on this PC, so the play-start it causes isn't sent.
func (s *Server) markOrbitMedia() {
	s.sync.mu.Lock()
	s.sync.orbitMedia = s.now()
	s.sync.mu.Unlock()
}

// mediaKeyAction: actions that press a media key on this PC.
func mediaKeyAction(a string) bool {
	switch a {
	case model.ActPlayPause, model.ActNext, model.ActPrevious, model.ActPauseMedia:
		return true
	}
	return false
}

// callInProgress: a call is answered or being placed (not just ringing) — the same test that pauses media.
func (s *Server) callInProgress() bool {
	s.calls.pubMu.Lock()
	defer s.calls.pubMu.Unlock()
	return inProgress(s.calls.pub)
}

// syncAt clamps a sync message's `at`: missing = the message time; at most syncSkew in the future.
func syncAt(at, msgTime, now time.Time) time.Time {
	if at.IsZero() {
		at = msgTime
	}
	at = clampTime(at, now)
	if lim := now.Add(syncSkew); at.After(lim) {
		at = lim
	}
	return at
}

// ---- watchers -------------------------------------------------------------------------------------------

// watchSync follows this PC's media session and DND while the matching switch is on.
func (s *Server) watchSync(ctx context.Context) {
	mt, dt := time.NewTicker(syncMediaPoll), time.NewTicker(syncDNDPoll)
	defer mt.Stop()
	defer dt.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-mt.C:
			if !s.cfg.Get().Sync.Media {
				s.sync.mu.Lock()
				s.sync.mediaKnown = false // switching it on later starts from a fresh baseline
				s.sync.mu.Unlock()
				continue
			}
			s.observeMedia(s.nowPlaying())
		case <-dt.C:
			on, ok := dndRead()
			s.observeDND(on, ok)
			s.observeQuiet()
		}
	}
}

// observeMedia takes one reading of this PC's media and sends media_sync for a local, user-initiated
// play-start. It returns the message body it sent (tests).
func (s *Server) observeMedia(m *model.Media) *model.MediaSyncBody {
	now := s.now()
	playing := m != nil && m.State == model.MediaPlaying
	st := &s.sync
	st.mu.Lock()
	known, was := st.mediaKnown, st.playing
	st.mediaKnown, st.playing = true, playing
	if !known || !playing || was {
		st.mu.Unlock()
		return nil
	}
	st.playStart = now
	byOrbit := now.Sub(st.orbitMedia) < syncEcho || now.Sub(st.appliedMedia) < syncEcho
	st.mu.Unlock()
	if byOrbit || !s.cfg.Get().Sync.Media || s.callInProgress() || !s.featureOn("sync") {
		return nil
	}
	body := model.MediaSyncBody{Device: s.cfg.ID(), App: m.App, Title: m.Title, At: now}
	logf("sync: playing on this PC, pausing the others")
	s.send(s.newMsg(model.MsgMediaSync, model.MsgToAll, body))
	return &body
}

// observeDND takes one reading of this PC's DND and sends dnd_sync for a local change.
func (s *Server) observeDND(on, ok bool) *model.DNDSyncBody {
	if !ok {
		return nil
	}
	now := s.now()
	st := &s.sync
	st.mu.Lock()
	known, was := st.dndKnown, st.dnd
	st.dndKnown, st.dnd = true, on
	if !known || on == was {
		st.mu.Unlock()
		return nil
	}
	echo := now.Sub(st.appliedDND) < syncEcho
	if !echo {
		st.dndAt, st.follow = now, nil // the user switched DND here: that's the newest state
	}
	st.mu.Unlock()
	s.devicesChanged()
	if echo {
		return nil
	}
	return s.sendDND(s.cfg.Get(), on, now)
}

// quietNow: this PC's quiet time (popups.quiet) is on at now. With Do Not Disturb sync on, quiet hours another device
// switched off stay off until they end.
func (s *Server) quietNow(c config.Config, now time.Time) bool {
	q := c.Popups.Quiet
	if c.Sync.DND && !q.Paused(now) {
		s.sync.mu.Lock()
		defer s.sync.mu.Unlock()
		return q.Active(now) && !now.Before(s.sync.skipHours)
	}
	return q.Active(now)
}

// observeQuiet takes one reading of this PC's quiet time: its hours beginning or ending, and a pause, go to the other
// devices as its Do Not Disturb does. It returns the message body it sent (tests).
func (s *Server) observeQuiet() *model.DNDSyncBody {
	c := s.cfg.Get()
	on := s.quietNow(c, s.opt.Now())
	st := &s.sync
	st.mu.Lock()
	known, was := st.quietKnown, st.quiet
	st.quietKnown, st.quiet = true, on
	if !known || on == was {
		st.mu.Unlock()
		return nil
	}
	now := s.now()
	all := on || st.dndKnown && st.dnd // still on by its own switch: nothing changed
	st.dndAt = now
	if !all || on {
		st.follow = nil
	}
	st.mu.Unlock()
	s.devicesChanged()
	if !on && all {
		return nil
	}
	return s.sendDND(c, on, now)
}

// sendDND tells the other devices that Do Not Disturb went on or off here, with Do Not Disturb sync on.
func (s *Server) sendDND(c config.Config, on bool, at time.Time) *model.DNDSyncBody {
	if s.opt.Demo || !c.Sync.DND || !s.featureOn("sync") {
		return nil
	}
	body := model.DNDSyncBody{On: on, Device: c.ID, At: at}
	s.send(s.newMsg(model.MsgDNDSync, model.MsgToAll, body))
	return &body
}

// endQuiet ends this PC's quiet time now: the pause, and with Do Not Disturb sync on also today's quiet hours.
func (s *Server) endQuiet() {
	now := s.opt.Now()
	s.cfg.Update(func(c *config.Config) error {
		if c.Popups.Quiet.Until == nil {
			return errStale // nothing to save
		}
		c.Popups.Quiet.Until = nil
		return nil
	})
	end := s.cfg.Get().Popups.Quiet.Ends(now)
	s.sync.mu.Lock()
	s.sync.skipHours = end
	s.sync.mu.Unlock()
}

// ---- receiving --------------------------------------------------------------------------------------------

// onSyncSettings stores the switches of a newer sync_settings (no re-broadcast: only a user's PUT sends). Turning
// Do Not Disturb sync on (it quiets this PC's toasts) takes the notify permission — "full" trust — on top of the
// media permission every sync message needs ("control" devices take part once it is on).
func (s *Server) onSyncSettings(m model.Msg) {
	var b model.SyncSettingsBody
	if json.Unmarshal(m.Body, &b) != nil {
		return
	}
	at := syncAt(b.At, m.Time, s.now())
	mayDND, refused := s.senderAllows(m, auth.PermNotify), false
	_, err := s.cfg.Update(func(c *config.Config) error {
		if !at.After(c.Sync.At) {
			return errStale
		}
		dnd := b.DND
		if dnd && !c.Sync.DND && !mayDND {
			dnd, refused = false, true
		}
		c.Sync = config.Sync{Media: b.Media, DND: dnd, At: at}
		return nil
	})
	if refused {
		logf("sync: %s can't turn Do Not Disturb sync on (needs the notify permission)", s.senderName(m))
	}
	if err == nil {
		logf("sync: settings from %s: media %v, Do Not Disturb %v", s.senderName(m), b.Media, b.DND && !refused)
	}
}

var errStale = errors.New("stale")

// senderAllows: the message's sender — and the PC that relayed it, if one did — holds perm as "allow" here (no
// prompt: messages are handled in the background). A relayed sender this PC doesn't know is vouched for by the relay.
func (s *Server) senderAllows(m model.Msg, perm string) bool {
	cfg := s.cfg.Get()
	allows := func(id string) bool {
		d, ok := cfg.Device(id)
		return ok && peerFor(d).Can(perm) == auth.Allow
	}
	if m.RelayedBy != "" && !allows(m.RelayedBy) {
		return false
	}
	if _, known := cfg.Device(m.From); known || m.RelayedBy == "" {
		return allows(m.From)
	}
	return true
}

// onMediaSync pauses this PC's media when another device started playing after it did.
func (s *Server) onMediaSync(m model.Msg) {
	var b model.MediaSyncBody
	if json.Unmarshal(m.Body, &b) != nil || !s.cfg.Get().Sync.Media || b.Device == s.cfg.ID() {
		return
	}
	now := s.now()
	at := syncAt(b.At, m.Time, now)
	st := &s.sync
	st.mu.Lock()
	newer := at.Before(st.playStart) // this PC started playing after that device did
	st.mu.Unlock()
	if newer {
		return
	}
	s.calls.media.do(func() { s.calls.media.paused = "" }) // never resume after the call: it moved on
	if s.opt.Demo {
		return
	}
	s.staleMedia()
	cur := s.nowPlaying()
	if cur == nil || cur.State != model.MediaPlaying {
		return
	}
	st.mu.Lock()
	st.appliedMedia = now
	st.mu.Unlock()
	if aerr := s.runMedia(model.MediaRequest{Action: model.MediaPause}); aerr != nil {
		logf("sync: pausing media: %s", aerr.msg)
		return
	}
	logf("sync: paused %s, %s started playing", cur.App, s.senderName(m))
}

// onDNDSync follows another device's DND, whatever this PC's own setting is: switches this PC's when Orbit can, else
// keeps Orbit's own toasts quiet. "off" also ends this PC's pause and its quiet hours for today.
func (s *Server) onDNDSync(m model.Msg) {
	var b model.DNDSyncBody
	if json.Unmarshal(m.Body, &b) != nil || !s.cfg.Get().Sync.DND || b.Device == s.cfg.ID() {
		return
	}
	at := syncAt(b.At, m.Time, s.now())
	st := &s.sync
	st.mu.Lock()
	if at.Before(st.dndAt) {
		st.mu.Unlock()
		return
	}
	st.dndAt = at
	settable := dndSettable()
	if !settable {
		if b.On {
			st.follow = &dndFollow{device: cmp.Or(b.Device, m.From), name: s.senderName(m), at: at}
		} else {
			st.follow = nil
		}
	}
	cur := st.dnd
	if settable && cur != b.On {
		st.appliedDND = s.now()
	}
	if !b.On {
		st.quiet = false // ended below because that device said so: not sent back
	}
	st.mu.Unlock()
	if !b.On {
		s.endQuiet()
	}
	if settable && cur != b.On {
		if err := dndSet(b.On); err != nil {
			logf("sync: Do Not Disturb: %v", err)
		}
	}
	s.devicesChanged()
}

// onDNDSet: the dashboard of a paired PC switched this device's DND (only offered where caps has "dnd"). Switching
// it on quiets this PC's toasts: like turning DND sync on, that takes the notify permission.
func (s *Server) onDNDSet(m model.Msg) {
	var b model.DNDSetBody
	if json.Unmarshal(m.Body, &b) != nil || !dndSettable() || b.On && !s.senderAllows(m, auth.PermNotify) {
		return
	}
	if err := dndSet(b.On); err != nil {
		logf("Do Not Disturb: %v", err)
	}
	s.devicesChanged()
}

// dndQuiet: Orbit's own toasts stay quiet because this PC follows another device's DND (docs/SYNC.md 4).
func (s *Server) dndQuiet() bool {
	on := s.cfg.Get().Sync.DND
	s.sync.mu.Lock()
	defer s.sync.mu.Unlock()
	return on && s.sync.follow != nil
}

// dndStatus is this PC's DND for its Status (dnd nil when it can't be read).
func (s *Server) dndStatus() model.DNDState {
	off, on := false, true
	if s.opt.Demo {
		return model.DNDState{DND: &off}
	}
	s.sync.mu.Lock()
	f := s.sync.follow
	s.sync.mu.Unlock()
	if f != nil && s.cfg.Get().Sync.DND {
		return model.DNDState{DND: &on, DNDFollowing: f.name}
	}
	cur, ok := dndRead()
	if !ok {
		return model.DNDState{}
	}
	return model.DNDState{DND: &cur, DNDSettable: dndSettable()}
}

// ---- sending ----------------------------------------------------------------------------------------------

// sendSyncSettings tells every device about switches the user just changed here (PUT /api/config).
func (s *Server) sendSyncSettings(c config.Sync) {
	if s.opt.Demo {
		return
	}
	s.send(s.newMsg(model.MsgSyncSettings, model.MsgToAll, model.SyncSettingsBody{Media: c.Media, DND: c.DND, At: c.At}))
}

// ---- dashboard: a device's DND switch -------------------------------------------------------------------

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/devices/{id}/dnd", s.localOnly(s.deviceDND))
	})
}

// deviceDND: POST /api/devices/{id}/dnd {"on":bool} (local) — switches DND on a device whose caps has "dnd":
// this PC directly, a paired phone with a dnd_set message.
func (s *Server) deviceDND(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On *bool `json:"on"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.On == nil {
		writeErr(w, http.StatusBadRequest, "on is required")
		return
	}
	dev, found := s.reg.Device(r.PathValue("id"))
	switch {
	case !found:
		writeErr(w, http.StatusNotFound, "unknown device")
	case dev.Source == "self":
		if s.opt.Demo {
			ok(w)
			return
		}
		if !dndSettable() {
			writeErr(w, http.StatusConflict, "Windows can't switch Do Not Disturb from Orbithread on this PC")
			return
		}
		if err := dndSet(*in.On); err != nil {
			writeErr(w, http.StatusBadGateway, "Couldn't switch Do Not Disturb: "+err.Error())
			return
		}
		s.devicesChanged()
		ok(w)
	case dev.Source == "report":
		if !s.pairedPhone(dev.ID) {
			writeErr(w, http.StatusBadRequest, dev.Name+" isn't paired with this PC")
			return
		}
		if dev.DND == nil || !dev.DNDSettable {
			writeErr(w, http.StatusConflict, "Allow Do Not Disturb access in Orbithread on "+dev.Name+" first")
			return
		}
		if !s.opt.Demo {
			s.send(s.newMsgFor(r, model.MsgDNDSet, dev.ID, model.DNDSetBody{On: *in.On}))
		}
		ok(w)
	default:
		writeErr(w, http.StatusBadRequest, "Orbithread can't switch Do Not Disturb on "+dev.Name)
	}
}
