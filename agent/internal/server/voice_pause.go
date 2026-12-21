// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// Pausing from the island (PROTOCOL 49.12). While voice commands listen, a meeting is listened to or a meeting is
// recorded, the island keeps a quiet card with its controls (IslandCard.Quiet: it never pops up; it shows when the
// island is opened, the meeting's pill hovered), so nobody needs a shortcut:
//
//   - Voice commands: Pause (the listener lets the microphone go and nothing is heard until Resume, or until Orbit
//     restarts; the setting stays on) or Resume, and Turn off (the setting, as in Settings). While paused the pill
//     says so.
//   - A meeting: Pause (nothing is heard or transcribed: the listener lets the microphone go and the capture of the
//     PC's sound stops; the transcript gets a line saying how long it was paused) or Resume, and Stop (as the meeting
//     shortcut). While it's asking whether to record, Record (as Start recording).
//   - A recorded meeting: the same, and Copy puts the consent message on the clipboard (on this PC only). Paused,
//     nothing is written: no audio, no screenshot; the audio files leave the pause out (their length is the time
//     heard) and transcript.md's times follow the audio, with the line saying where and how long it was paused.
//
// A global pause (PROTOCOL 48) still wins: it ends a meeting, and no card shows while Orbit is paused. Stopping a
// paused meeting saves it like any other.
//
//	POST /api/voice/pause            (local) pauses voice commands → GET /api/voice
//	POST /api/voice/resume           (local)
//	POST /api/voice/meeting/pause    (local) pauses the meeting (and its recording) → GET /api/voice
//	POST /api/voice/meeting/resume   (local)

const (
	voiceCtlCardID = "voice-controls"         // voice commands: Pause / Resume, Turn off
	meetCtlCardID  = "voice-meeting-controls" // a meeting: Pause / Resume, Stop, and Copy or Record
	recCopiedFor   = 2 * time.Second          // Copy says "Copied" this long
	meetPauseWho   = "Orbithread"                // who says in the transcript that the meeting was paused
	voiceWaiting   = "Listening for “Orbit”"  // voice commands wait for their word (the controls, the pill's mic)
)

// The steady pills while paused: amber with the pause sign, where listening is a green mic and recording a red dot.
var (
	meetHeldPill  = &platform.IslandMini{Icon: "pause", Title: "Orbithread paused listening to the meeting", Text: "Paused", Accent: "warn", Steady: true}
	recHeldPill   = &platform.IslandMini{Icon: "pause", Title: "The meeting’s recording is paused", Text: "Paused", Accent: "warn", Steady: true}
	voiceHeldPill = &platform.IslandMini{Icon: "pause", Title: "Voice commands are paused", Text: "Voice paused", Accent: "warn", Steady: true}
)

var (
	errVoiceHeld = errors.New("Voice commands are paused: resume them first")
	errNoMeeting = errors.New("Start a meeting first")
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/voice/pause", s.localOnly(s.voiceHoldRoute(true)))
		s.mux.Handle("POST /api/voice/resume", s.localOnly(s.voiceHoldRoute(false)))
		s.mux.Handle("POST /api/voice/meeting/pause", s.localOnly(s.meetHoldRoute(true)))
		s.mux.Handle("POST /api/voice/meeting/resume", s.localOnly(s.meetHoldRoute(false)))
	})
}

// ---- voice commands -------------------------------------------------------------------------------------------

// voiceHeld: voice commands are paused (until Resume or a restart).
func (v *voiceState) voiceHeld() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.st.Paused
}

// micHeld: the listener must let the microphone go: voice commands or the meeting are paused.
func (v *voiceState) micHeld() bool {
	if v.voiceHeld() {
		return true
	}
	r := v.meetNow()
	return r != nil && r.held()
}

// voiceHold pauses voice commands (on) or resumes them. A meeting is paused on its own card instead.
func (v *voiceState) voiceHold(on bool) error {
	switch {
	case on && !v.s.cfg.Get().Voice.Enabled:
		return errors.New("Voice commands are off")
	case on && v.meetOn():
		return errors.New("A meeting is on: pause the meeting instead")
	}
	v.mu.Lock()
	same := v.st.Paused == on
	v.st.Paused = on
	v.mu.Unlock()
	if !same {
		voicePoke(v.changed) // the listener stops (the microphone is let go) or starts again
		if on {
			logf("voice: commands paused")
		} else {
			logf("voice: commands resumed")
		}
	}
	v.s.pushTimerPill() // the pill and the controls
	return nil
}

// voiceOff turns voice commands off, as Settings' switch (the island's Turn off); that ends a pause.
func (v *voiceState) voiceOff() error {
	if _, err := v.s.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = false; return nil }); err != nil {
		return err
	}
	v.mu.Lock()
	v.st.Paused = false
	v.mu.Unlock()
	voicePoke(v.changed)
	v.s.pushTimerPill()
	return nil
}

// voiceHoldConfig follows config changes (startVoice's watcher, on its own goroutine): turning voice off ends a
// pause (turned on again, it listens), and a global pause hides the controls until it ends.
func (v *voiceState) voiceHoldConfig(old, new config.Config) {
	if !new.Voice.Enabled && old.Voice.Enabled {
		v.mu.Lock()
		v.st.Paused = false
		v.mu.Unlock()
	}
	v.s.pushTimerPill()
}

// ---- a meeting ------------------------------------------------------------------------------------------------

// meetHold is a meeting's pause (meetRun.hold).
type meetHold struct {
	mu     sync.Mutex
	on     bool
	at     int       // the meeting's clock when it was paused
	since  time.Time // … and the time
	quiet  int       // the meeting's clock when it last resumed: speech isn't expected before (MeetOver)
	copied time.Time // the consent message was copied from the controls: Copy says "Copied" for a moment

	paused time.Duration // how long it was paused in all (counted when it ends: usage.go)
}

// held: the meeting is paused.
func (r *meetRun) held() bool {
	r.hold.mu.Lock()
	defer r.hold.mu.Unlock()
	return r.hold.on
}

// heldSince is when the meeting was paused (nil: it isn't).
func (r *meetRun) heldSince() *time.Time {
	r.hold.mu.Lock()
	defer r.hold.mu.Unlock()
	if !r.hold.on {
		return nil
	}
	t := r.hold.since
	return &t
}

// quietFrom is where on the meeting's clock silence starts counting towards MeetQuiet: its last resume.
func (r *meetRun) quietFrom() int {
	r.hold.mu.Lock()
	defer r.hold.mu.Unlock()
	return r.hold.quiet
}

// meetHold pauses the meeting (on) or resumes it.
func (v *voiceState) meetHold(on bool) error {
	r := v.meetNow()
	if r == nil {
		return errNoMeeting
	}
	if !r.holdSet(on, r.pos()) {
		return nil
	}
	voicePoke(v.changed) // the listener lets the microphone go, or takes it again
	v.s.pushTimerPill()
	if on {
		logf("voice: meeting paused")
	} else {
		logf("voice: meeting resumed")
	}
	return nil
}

// holdSet pauses r at its clock at (on) or resumes it: the recording keeps the pause out of its audio, and on resume
// the transcript says how long it was paused. false: it already was.
func (r *meetRun) holdSet(on bool, at int) bool {
	h := &r.hold
	h.mu.Lock()
	if h.on == on {
		h.mu.Unlock()
		return false
	}
	from, since := h.at, h.since
	h.on = on
	if on {
		h.at, h.since = at, time.Now()
	} else {
		h.quiet = at
		h.paused += time.Since(since)
	}
	h.mu.Unlock()
	rec := r.rec.now() == recOn
	r.rec.hold(on, at)
	if !on {
		text := "Paused for " + pauseLen(time.Since(since)) + ": nothing was heard"
		if rec {
			text += " or recorded"
		}
		r.mu.Lock()
		r.t.Add(meetPauseWho, from, from, text)
		r.mu.Unlock()
	}
	return true
}

// holdStop ends a pause when a paused meeting stops (meetStop, after its clock stopped), so the transcript and the
// recording count it like any other.
func (r *meetRun) holdStop() { r.holdSet(false, r.pos()) }

// pauseLen is how long a pause was, for the transcript: "40 s", "2 min", "1 h 5 min".
func pauseLen(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d min", (s+30)/60)
	}
	m := (s + 30) / 60
	if m%60 == 0 {
		return fmt.Sprintf("%d h", m/60)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// holdMic keeps the meeting's microphone on its clock while paused (the clock's goroutine): silence, which the
// recording leaves out, so the listener carries on without a gap when it's resumed.
func (r *meetRun) holdMic(now int) {
	r.micMu.Lock()
	defer r.micMu.Unlock()
	if r.closed {
		return
	}
	if gap := now - r.mic.Pos(); gap > 0 {
		r.micIn(make([]float32, gap), false)
	}
}

// holdSound stops capturing the PC's sound when the meeting is paused (held) and starts it again when it's resumed
// (want: it was being heard). On resume nil means it couldn't: the microphone alone from now on.
func (r *meetRun) holdSound(held bool, st audio.Stream, want bool, q *meetSound) (audio.Stream, <-chan struct{}) {
	if st != nil {
		st.Stop()
	}
	if held || !want {
		return nil, nil
	}
	st, err := meetLoopback(func(b []byte) { q.push(b, r.v.talkPlaying()) })
	if err != nil {
		logf("voice: meeting: the PC's sound: %v", err)
		return nil, nil
	}
	return st, st.Done()
}

// recCopy puts the consent message on this PC's clipboard (marked private, so clipboard sync and history leave it
// alone) and has the controls say "Copied" for a moment.
func (v *voiceState) recCopy(r *meetRun) {
	if !v.s.opt.Demo {
		consent := v.s.cfg.Get().Voice.Meeting.ConsentText()
		v.s.clip.remember(clipHash(consent))
		if err := v.s.setPrivateClip(consent); err != nil {
			logf("voice: couldn't copy the consent message: %v", err)
		}
	}
	r.hold.mu.Lock()
	r.hold.copied = time.Now()
	r.hold.mu.Unlock()
	v.controls()
	time.AfterFunc(recCopiedFor+50*time.Millisecond, v.controls)
}

// ---- the island's controls --------------------------------------------------------------------------------------

// steadyPill is the island's steady pill for voice now (nil = none: the timers' pill): a dictation's (spoken or
// being written: it lasts seconds), else the meeting's (listening, recording or paused), else voice commands paused.
func (v *voiceState) steadyPill() *platform.IslandMini {
	if p := v.dictPill(); p != nil {
		return p
	}
	r := v.meetNow()
	switch {
	case r != nil && r.held() && r.rec.now() == recOn:
		return recHeldPill
	case r != nil && r.held():
		return meetHeldPill
	case r != nil:
		return v.meetPillNow()
	case v.voiceHeld() && v.s.cfg.Get().Voice.Enabled:
		return voiceHeldPill
	}
	return nil
}

// controls shows the controls card for what runs now (a meeting's, else voice commands'), or none.
func (v *voiceState) controls() {
	r, paused := v.meetNow(), v.s.paused()
	listens := r == nil && !paused && v.voiceListens()
	if r == nil || paused {
		v.s.HideCard(meetCtlCardID)
	}
	if !listens {
		v.s.HideCard(voiceCtlCardID)
	}
	switch {
	case r != nil && !paused:
		v.meetControls(r)
	case listens:
		v.voiceControls()
	}
	v.s.pushIslandStatus() // the status pill's icons follow (island_status.go)
}

// voiceListens: voice commands are on and listen for "Orbit" here all the time (or are paused); not On demand
// (PROTOCOL 49.22), where nothing waits for the word.
func (v *voiceState) voiceListens() bool {
	c := v.s.cfg.Get().Voice
	return c.Enabled && c.Live() && voiceSupported() && voice.Installed(voiceDir()) && !v.rests()
}

// voiceControls is voice commands' card: Pause or Resume, and Turn off.
func (v *voiceState) voiceControls() {
	c := platform.IslandCard{ID: voiceCtlCardID, Kind: "info", Icon: "mic", Title: "Voice commands",
		Text: voiceWaiting, Accent: "live", Quiet: true,
		Buttons: []platform.IslandButton{{ID: "pause", Label: "Pause"}, {ID: "off", Label: "Turn off"}}}
	if v.voiceHeld() {
		c.Icon, c.Text, c.Accent = "pause", "Paused: the microphone is off", "warn"
		c.Buttons[0] = platform.IslandButton{ID: "resume", Label: "Resume", Primary: true}
	}
	v.s.ShowCard(c, func(b string) {
		var err error
		switch b {
		case "pause":
			err = v.voiceHold(true)
		case "resume":
			err = v.voiceHold(false)
		case "off":
			err = v.voiceOff()
		}
		if err != nil {
			v.meetCard(err.Error(), "bad")
		}
	})
}

// meetControls is the meeting's card: Pause or Resume, Stop, and Copy (recorded) or Record (asking first).
func (v *voiceState) meetControls(r *meetRun) {
	r.hold.mu.Lock()
	held, copied := r.hold.on, time.Since(r.hold.copied) < recCopiedFor
	r.hold.mu.Unlock()
	st := r.rec.now()
	c := platform.IslandCard{ID: meetCtlCardID, Kind: "info", Icon: "mic", Title: "Listening to this meeting",
		Text: "Written down on this PC", Accent: "live", Quiet: true}
	pause := platform.IslandButton{ID: "pause", Label: "Pause"}
	if held {
		pause = platform.IslandButton{ID: "resume", Label: "Resume", Primary: true}
	}
	c.Buttons = []platform.IslandButton{pause, {ID: "stop", Label: "Stop"}}
	switch st {
	case recOn, recFailed:
		c.Icon, c.Title, c.Text, c.Accent = "record", "Recording this meeting", "Copy the consent message to share it", "bad"
		cp := platform.IslandButton{ID: "copy", Label: "Copy"}
		if copied {
			cp.Label = "Copied"
		}
		c.Buttons = append(c.Buttons, cp)
	case recAsking:
		c.Text = "Not recorded yet"
		c.Buttons = append(c.Buttons, platform.IslandButton{ID: "record", Label: "Record"})
	}
	if held {
		c.Icon, c.Accent, c.Title, c.Text = "pause", "warn", "Meeting paused", "Nothing is heard until you resume"
		if st == recOn {
			c.Title, c.Text = "Recording paused", "Nothing is heard or recorded until you resume"
		}
	}
	v.s.ShowCard(c, func(b string) {
		if v.meetNow() != r {
			return
		}
		var err error
		switch b {
		case "pause":
			err = v.meetHold(true)
		case "resume":
			err = v.meetHold(false)
		case "stop":
			text := meetKeyEnded
			if r.rec.now() == recOn {
				text = recKeySaved
			}
			if v.meetStop("") {
				v.meetCard(text, "")
			}
		case "copy":
			v.recCopy(r)
		case "record": // as Start recording on the consent card
			if err = v.recStart(r); err == nil {
				v.recCard(r, false)
			} else {
				err = errors.New("Couldn't record: " + err.Error())
			}
		}
		if err != nil {
			v.meetCard(err.Error(), "bad")
		}
	})
}

// ---- API (local) ---------------------------------------------------------------------------------------------------

func (s *Server) voiceHoldRoute(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.voice().voiceHold(on); err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.voiceView())
	}
}

func (s *Server) meetHoldRoute(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.voice().meetHold(on); err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.voiceView())
	}
}
