// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/orbitsaver"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// Orbit power saver (PROTOCOL 18): Orbit's own low-resource mode, one switch (orbit_saver_on / orbit_saver_off; the
// old power_saver_on / power_saver_off do the same, for phones and PCs from before). It changes nothing of the
// system's power settings: the power plan, Low Power Mode or power-profiles-daemon switch only with Coding mode.
// While it is on:
//
//   - Voice: the listener stops (voice.go manage: rests), so the speech models and the voice detector are unloaded
//     and none is loaded; the wake word, voice commands, Dictation and Ask Claude's shortcut say "Paused by Orbit
//     power saver". Ask Claude's Claude Code process and the natural voice end. A meeting that was on before keeps
//     its models until it ends, as with gaming mode.
//   - Meetings: one started now is lean (voice_meeting.go meetRun.lean): only recorded meetings start, and only their
//     sound is kept, from the microphone (its own capture, no model) and the PC's sound; screenshots every minute
//     instead of every 10 s. Nothing is read, no Claude. The recording's folder goes into the deferral queue
//     (orbitsaver.Queue, saved in the data folder) as soon as recording starts, so a crash or restart keeps it; when
//     the mode is off (or at the next start with it off) each one is read from its sound and its notes are written,
//     as Read again does (voice_catchup.go catchAgain). A meeting without recording doesn't start (errSaverMeet).
//   - Background scans run less often (orbitsaver.Interval): Tailscale discovery and the other PCs' status, this PC's
//     battery, its Bluetooth accessories, the walk-away lock's signal, the power hog watchdog's samples, location.
//   - Screenshots taken here aren't sent to phones and PCs by themselves (pcshots.go: the folder watchers stop).
//   - Hidden web views (tray flyout, quick launcher; Windows) are freed and the phones' thumbnails dropped; the
//     dashboard window's web view is suspended while it is hidden (platform.SuspendHiddenWebViews).
//   - Status: orbitSaver (and powerSaver, for older clients) on this PC's status, so the dashboard, the island and
//     the phones go easy too (no seconds, no motion, no blur, slower refresh).
//
// The battery rule (orbit-saver.json autoBelow, 0 = off by default): on when this PC runs on battery at or below
// that level; off again on the charger, only when the rule turned it on.
//
//	GET /api/saver (local): the switch, why it's on, the battery rule and what waits for it to end
//	PUT /api/saver (local) {on?, autoBelow?}

const (
	saverVoiceText  = "Paused by Orbithread power saver"
	saverShotFactor = 6 // a lean meeting's screenshots: every minute instead of every 10 s
	saverDrainFirst = time.Minute
	// levelOn is the loudness (RMS, 0..1) a lean meeting counts as someone speaking, for its 10-minute quiet stop.
	levelOn   = 0.01
	levelHold = voice.Rate // … and how long after the last loud bit it still counts (samples)
)

// errSaverMeet: a meeting that isn't recorded doesn't start while Orbit power saver is on (nothing would read it).
var errSaverMeet = errors.New("Orbithread power saver: only recorded meetings start (turn on Record meetings, or turn the mode off)")

// The parts tests replace.
var saverSuspendViews = platform.SuspendHiddenWebViews

// saverSrv is the server's part of Orbit power saver.
type saverSrv struct {
	mu       sync.Mutex
	fired    bool // the battery rule's memory of this discharge (orbitsaver.Auto)
	tray     func(on bool)
	draining atomic.Bool
}

var saverOf sync.Map // *Server → *saverSrv

func (s *Server) saverSt() *saverSrv {
	v, _ := saverOf.LoadOrStore(s, &saverSrv{})
	return v.(*saverSrv)
}

// saverOn: Orbit power saver is on here.
func (s *Server) saverOn() bool { return s.opt.Saver.On() }

func isSaverAction(a string) bool {
	return a == model.ActOrbitSaverOn || a == model.ActOrbitSaverOff || a == model.ActSaverOn || a == model.ActSaverOff
}

func saverActionOn(a string) bool { return a == model.ActOrbitSaverOn || a == model.ActSaverOn }

// setOrbitSaver switches the mode and returns the result message.
func (s *Server) setOrbitSaver(on bool, why string) (string, error) {
	if _, err := s.opt.Saver.Set(on, why, s.opt.Now()); err != nil {
		return "", fmt.Errorf("couldn't save Orbithread power saver: %w", err)
	}
	act := model.ActOrbitSaverOff
	if on {
		act = model.ActOrbitSaverOn
	}
	return Message(act, s.cfg.Name(), "", 0), nil
}

// saverChanged runs after every switch (orbitsaver.Store.Watch): what the mode stops, or lets come back.
func (s *Server) saverChanged(st orbitsaver.State) {
	if st.On {
		logf("Orbithread power saver on (%s): voice paused, meetings record sound only, scans slower", st.Why)
	} else {
		logf("Orbithread power saver off: voice and meeting reading are back")
	}
	if !s.opt.Demo {
		v := s.voice()
		voicePoke(v.changed) // the listener goes, or comes back (voiceState.manage)
		if st.On {
			v.dictCancel()
			s.workLetGo() // nor what another PC used here (work.go)
			if !v.meetOn() {
				v.claudeShutdown()
			}
			s.photos().thumbs.dropAll()
			gameFreeViews()
			saverSuspendViews(true)
			s.memFree()
		} else {
			saverSuspendViews(false)
			go s.saverDrain()
		}
		s.syncPCShots()
		s.pushIslandStatus()
	}
	s.devicesChanged()
	s.saverTrayPush()
	s.saverLinkKick() // the system's battery saver follows (saverlink.go)
}

// OnSaverTray wires the tray's "Orbit power saver" check.
func (s *Server) OnSaverTray(f func(on bool)) {
	ss := s.saverSt()
	ss.mu.Lock()
	ss.tray = f
	ss.mu.Unlock()
	s.saverTrayPush()
}

func (s *Server) saverTrayPush() {
	ss := s.saverSt()
	ss.mu.Lock()
	f := ss.tray
	ss.mu.Unlock()
	if f != nil {
		f(s.saverOn())
	}
}

// SaverCommand runs `Orbit saver on|off|toggle|status` (the CLI over the pipe, the tray) and says what is so now.
func (s *Server) SaverCommand(verb string) (string, error) {
	switch verb {
	case "on", "off", "toggle":
		on := verb == "on" || (verb == "toggle" && !s.saverOn())
		if _, err := s.setOrbitSaver(on, orbitsaver.WhyHand); err != nil {
			return "", err
		}
	case "status":
	default:
		return "", errors.New("bad command (on, off, toggle or status)")
	}
	return s.saverText(), nil
}

// saverText is the mode's state in a line or two, for the command line.
func (s *Server) saverText() string {
	st := s.opt.Saver.Get()
	out := "Orbithread power saver: off\n"
	if st.On {
		out = "Orbithread power saver: on since " + st.Since.Local().Format("15:04")
		if st.Why == orbitsaver.WhyBattery {
			out += " (the battery rule)"
		}
		out += "\n"
	}
	if st.AutoBelow > 0 {
		out += fmt.Sprintf("On by itself on battery at %d%% or less, off on the charger\n", st.AutoBelow)
	}
	if n := s.opt.SaverQueue.Len(); n > 0 {
		out += fmt.Sprintf("%d recorded meeting(s) wait to be read\n", n)
	}
	return out
}

// saverBattery is the battery rule at a battery reading (checkCharge, every chargeEvery; slower while on).
func (s *Server) saverBattery(b *model.Battery) {
	if s.opt.Demo {
		return
	}
	st := s.opt.Saver.Get()
	ss := s.saverSt()
	ss.mu.Lock()
	on, change := orbitsaver.Auto(st, b != nil, batteryLevel(b), b != nil && b.Plugged, &ss.fired)
	ss.mu.Unlock()
	if !change {
		return
	}
	if on {
		logf("Orbithread power saver: on battery at %d%%, at or below %d%%: on", b.Level, st.AutoBelow)
	} else {
		logf("Orbithread power saver: the charger is in: off")
	}
	if _, err := s.setOrbitSaver(on, orbitsaver.WhyBattery); err != nil {
		logf("Orbithread power saver: %v", err)
	}
}

func batteryLevel(b *model.Battery) int {
	if b == nil {
		return 0
	}
	return b.Level
}

// ---- the deferral queue --------------------------------------------------------------------------------------------

// saverQueueMeeting queues a lean meeting's recording (as recording starts).
func (s *Server) saverQueueMeeting(dir string, start time.Time) {
	title := "Meeting " + start.Local().Format("Mon 15:04")
	if err := s.opt.SaverQueue.Add(orbitsaver.Job{Kind: orbitsaver.KindMeeting, Key: dir, Title: title}, s.opt.Now()); err != nil {
		logf("Orbithread power saver: couldn't queue the meeting: %v", err)
	}
}

// saverMeetingDone: a lean meeting ended; with the mode already off it is read now.
func (s *Server) saverMeetingDone() {
	s.voice().meetCard("Recorded: read and written up once Orbithread power saver is off", "")
	if !s.saverOn() {
		go s.saverDrain()
	}
}

// saverDrain hands the waiting work out (the mode is off): each recorded meeting is read from its sound and written
// up (catchAgain: its own card and progress, one after the other). One still being recorded waits.
func (s *Server) saverDrain() {
	ss := s.saverSt()
	if s.saverOn() || s.opt.Demo || !ss.draining.CompareAndSwap(false, true) {
		return
	}
	defer ss.draining.Store(false)
	v := s.voice()
	cur := v.recCur()
	jobs := s.opt.SaverQueue.Take(func(j orbitsaver.Job) bool { return j.Key == cur })
	for _, j := range jobs {
		if s.saverOn() { // on again: the rest wait (their try isn't counted twice: Take counted it)
			return
		}
		switch j.Kind {
		case orbitsaver.KindMeeting:
			if _, err := os.Stat(filepath.Join(j.Key, recMarker)); err != nil { // skipped, deleted or swept
				s.opt.SaverQueue.Done(j.Kind, j.Key)
				continue
			}
			err := v.catchAgain(j.Key)
			switch {
			case err == nil:
				logf("Orbithread power saver: reading a meeting recorded while it was on")
				s.opt.SaverQueue.Done(j.Kind, j.Key)
			case v.catchBusy(j.Key), errors.Is(err, errNoSound):
				s.opt.SaverQueue.Done(j.Kind, j.Key)
			default:
				logf("Orbithread power saver: couldn't read a recorded meeting yet: %v", err)
			}
		default:
			s.opt.SaverQueue.Done(j.Kind, j.Key) // a kind this Orbit doesn't know (a newer one's)
		}
	}
}

// saverDrainLater drains what an earlier Orbit queued, a little after the start (Start; nothing while on).
func (s *Server) saverDrainLater(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(saverDrainFirst):
		s.saverDrain()
	}
}

// ---- voice -----------------------------------------------------------------------------------------------------

// rests: nothing listens or stays loaded (gaming mode, or Orbit power saver).
func (v *voiceState) rests() bool { return v.gameRest() || v.saverRest() }

// saverRest: voice rests for Orbit power saver (a meeting from before the mode keeps it until it ends; a lean one
// needs none).
func (v *voiceState) saverRest() bool {
	if !v.s.saverOn() {
		return false
	}
	r := v.meetNow()
	return r == nil || r.lean
}

// meetOpenLean is a lean meeting (Orbit power saver): no model; the microphone's loudness stands in for the voice
// detector, for the quiet stop.
func (v *voiceState) meetOpenLean() *meetRun {
	r := &meetRun{v: v, start: time.Now(), model: config.SpeechLight, lean: true, wake: make(chan struct{}, 1)}
	r.micVAD = &levelVAD{}
	r.mic = &voice.Cutter{VAD: r.micVAD, Who: voice.Me}
	return r
}

// ---- a lean meeting's microphone -------------------------------------------------------------------------------

// leanMic captures the meeting's microphone on its own (the listener rests) and records it on the meeting's clock,
// letting the microphone go while the meeting is paused. A missing microphone is tried again.
func (r *meetRun) leanMic(ctx context.Context) {
	defer r.done.Done()
	mic := r.v.s.cfg.Get().Voice.Mic
	for ctx.Err() == nil {
		if r.held() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(meetTick):
			}
			continue
		}
		pcm := make(chan voicePacket, 2048)
		st, err := audioCapture(mic, func(b []byte) {
			select {
			case pcm <- voicePacket{b, r.v.talkPlaying()}:
			default:
			}
		})
		if err != nil {
			logf("voice: meeting: the microphone: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(voiceRetry):
			}
			continue
		}
		r.leanFeed(ctx, st, pcm)
		st.Stop()
	}
}

// leanFeed records what the capture st hands over until ctx ends, the capture stops or the meeting is paused.
func (r *meetRun) leanFeed(ctx context.Context, st audio.Stream, pcm <-chan voicePacket) {
	var samples []float32
	for {
		select {
		case <-ctx.Done():
			return
		case <-st.Done():
			return
		case p := <-pcm:
			if r.held() {
				return
			}
			samples = voiceSamples(samples[:0], p.pcm)
			r.napCheck()
			r.micMu.Lock()
			if !r.closed {
				if gap := r.pos() - len(samples) - r.mic.Pos(); gap > voice.Rate/2 { // on the meeting's clock
					r.micGap(gap)
				}
				r.micIn(samples, p.playing)
				r.heardMe.Store(int64(r.mic.Heard()))
			}
			r.micMu.Unlock()
		}
	}
}

// levelVAD is a lean meeting's voice detector: loudness only (no model), enough for "no one spoke for 10 minutes".
type levelVAD struct {
	quiet int // samples since the last loud bit
	on    bool
}

// levelLoud: s is loud enough to be sound rather than a quiet room.
func levelLoud(s []float32) bool {
	if len(s) == 0 {
		return false
	}
	var sum float64
	for _, x := range s {
		sum += float64(x) * float64(x)
	}
	return math.Sqrt(sum/float64(len(s))) >= levelOn
}

func (l *levelVAD) Accept(s []float32) {
	if len(s) == 0 {
		return
	}
	if levelLoud(s) {
		l.quiet, l.on = 0, true
		return
	}
	l.quiet += len(s)
	if l.quiet > levelHold {
		l.on = false
	}
}

func (l *levelVAD) Speaking() bool { return l.on }
func (l *levelVAD) Reset()         { *l = levelVAD{} }
func (l *levelVAD) Close()         {}

// ---- the island ------------------------------------------------------------------------------------------------

// saverStatus is the island's sprout ("eco") while the mode is on (island_status.go).
func (s *Server) saverStatus() *platform.IslandStatus {
	if !s.saverOn() {
		return nil
	}
	return &platform.IslandStatus{ID: "saver", Icon: "eco", Words: "Orbithread power saver is on"}
}

// ---- the API ---------------------------------------------------------------------------------------------------

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/saver", s.localOnly(s.getSaver))
		s.mux.Handle("PUT /api/saver", s.localOnly(s.putSaver))
	})
}

type saverJobView struct {
	Kind  string    `json:"kind"`
	Title string    `json:"title"`
	At    time.Time `json:"at"`
}

type saverView struct {
	On         bool           `json:"on"`
	Why        string         `json:"why,omitempty"`
	Since      *time.Time     `json:"since,omitempty"`
	AutoBelow  int            `json:"autoBelow"`  // 0: the battery rule is off
	HasBattery bool           `json:"hasBattery"` // the battery rule can act here
	Waiting    []saverJobView `json:"waiting"`    // what waits for the mode to end, oldest first
	// Scans: each slowed scan's interval normally and while on, in seconds
	Scans []saverScan `json:"scans"`
}

type saverScan struct {
	ID    string `json:"id"`
	Every int    `json:"every"`
	Saver int    `json:"saver"`
}

// scanBases are the scans' usual intervals (registry, power.go, codingmode).
func scanBases() map[string]time.Duration {
	return map[string]time.Duration{
		orbitsaver.ScanDiscovery: 30 * time.Second, orbitsaver.ScanBattery: chargeEvery,
		orbitsaver.ScanBluetooth: 90 * time.Second, orbitsaver.ScanWalkAway: walkAwayEvery,
		orbitsaver.ScanHogs: time.Minute, orbitsaver.ScanLocation: 30 * time.Minute,
	}
}

func (s *Server) saverView() saverView {
	st := s.opt.Saver.Get()
	out := saverView{On: st.On, Why: st.Why, AutoBelow: st.AutoBelow, Waiting: []saverJobView{}}
	if st.On && !st.Since.IsZero() {
		t := st.Since
		out.Since = &t
	}
	out.HasBattery = s.opt.Battery() != nil
	for _, j := range s.opt.SaverQueue.List() {
		out.Waiting = append(out.Waiting, saverJobView{Kind: j.Kind, Title: j.Title, At: j.At})
	}
	bases := scanBases()
	for _, id := range orbitsaver.Scans() {
		b := bases[id]
		out.Scans = append(out.Scans, saverScan{ID: id, Every: int(b / time.Second),
			Saver: int(orbitsaver.Interval(id, b, true) / time.Second)})
	}
	return out
}

func (s *Server) getSaver(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.saverView())
}

func (s *Server) putSaver(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On        *bool `json:"on"`
		AutoBelow *int  `json:"autoBelow"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request")
		return
	}
	if trial(r) {
		if n := req.AutoBelow; n != nil && (*n < 0 || *n > orbitsaver.MaxAutoBelow) {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("autoBelow is 0 (off) to %d", orbitsaver.MaxAutoBelow))
			return
		}
		ok(w)
		return
	}
	if req.AutoBelow != nil {
		if err := s.opt.Saver.SetAutoBelow(*req.AutoBelow); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.On != nil {
		if _, err := s.setOrbitSaver(*req.On, orbitsaver.WhyHand); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, s.saverView())
}
