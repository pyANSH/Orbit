// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// Listening to a meeting (PROTOCOL 49.8). While the owner is in a meeting Orbit keeps a transcript of it,
// made on this PC by its own speech model: the voice microphone is "Me" (fed from the listener, voice.go, which keeps
// running commands as before) and what the PC plays (WASAPI loopback, down to 16 kHz mono) is "Them". Each source has
// its own voice detector and is cut into stretches (voice.Cutter); one worker reads them in order with the chosen
// speech model (the light one commands use, or the heavy one the listener has loaded too: voice_heavy.go) into a
// voice.Transcript. When the owner asks ("Orbit, answer that", the quick launcher's hotkey, the API, Settings' button)
// the meeting's own Claude session (meet_session.go) gets what was said since its last turn, and the answer shows on
// the island's answer card, never read aloud.
//
// Never on after a restart: it is started by hand, or when a call app holds the microphone (voice_call.go: by
// itself, or when its offer is taken), and stops when asked (or cancelled on the island), when the call that started it ends, after 10
// minutes without speech, after 3 hours, when voice is turned off, when Orbit pauses, when gaming mode is switched on
// by hand (none starts in gaming mode: gaming.go) and when Orbit stops. The
// transcript is in memory only (unless the meeting is recorded, PROTOCOL 49.9: voice_record.go): never written to disk
// and never logged (the log says that a meeting started or stopped and how many lines it had); a stopped meeting's
// transcript is dropped. Its words leave the PC only to the meeting's Claude session while asking Claude is on: the
// new lines with each of its turns, and what its meeting tools read (and a recorded meeting's transcript for its
// notes).
//
//	POST   /api/voice/meeting                 (local) {on} → GET /api/voice (its meeting)
//	POST   /api/voice/meeting/answer          (local) asks Claude what to say → 202 {ok}
//	POST   /api/voice/meeting/record          (local) {on}: start recording it, or skip (voice_record.go)
//	POST   /api/voice/meeting/toggle          (local) {record?}: as the meeting shortcuts do (meeting_keys.go)
//	POST   /api/voice/meeting/pause, …/resume (local) pauses it (and its recording) from the island (voice_pause.go)

const (
	meetCardFor   = 3 * time.Second        // "Meeting: listening" / "Meeting ended"
	meetLag       = 200 * time.Millisecond // the PC's sound is read this far behind real time (what's captured is late)
	meetSoundKeep = voice.Rate             // queued PC sound beyond this (its clock runs fast) is dropped
	meetAnswerQ   = "Answer that"          // a meeting's answer in the recent list and the log
)

// meetTick is how often the PC's sound is taken and the meeting checked (a variable for tests).
var meetTick = 100 * time.Millisecond

// The meeting's parts that tests replace.
var (
	meetSupported = voice.Supported
	meetLoopback  = audio.StartLoopback
	meetHasOutput = audio.HasOutput
)

// meetPill is the island's steady sign while a meeting is listened to (the timer pill's place; pushTimerPill).
var meetPill = &platform.IslandMini{Icon: "mic", Title: "Orbithread is listening to the meeting", Text: "Meeting", Accent: "live", Steady: true}

// meetPillNow is the steady pill while a meeting is on: recPill while it's recorded, else meetPill.
func (v *voiceState) meetPillNow() *platform.IslandMini {
	if r := v.meetNow(); r != nil && r.rec.recording() {
		return recPill
	}
	return meetPill
}

var errMeetWindows = errors.New("listening to a meeting needs Windows, a Mac or Linux")

// meetMine comes before the owner's own instructions (config voice.meeting.instructions) with a recorded meeting's
// notes (a meeting's session has them in its skill: meet_skill.go).
const meetMine = `My own instructions for meetings:`

// meetState is the meeting's part of voiceState.
type meetState struct {
	mu   sync.Mutex
	run  *meetRun    // the meeting (nil = none)
	busy bool        // one is starting
	call callWatch   // calls that start one by themselves (voice_call.go)
	hot  hotkeyState // the quick launcher's hotkey asks for an answer (launcher_hotkey.go)
	// notes are the recorded meetings' notes being written (voice_notes.go)
	notes sync.WaitGroup
	runs  notesRuns // which meetings' notes are being written, and why the last try failed (voice_notes_again.go)
	// catch reads what recorded meetings' readers skipped, after them (voice_catchup.go)
	catch catchState
}

// meetRun is one meeting.
type meetRun struct {
	v      *voiceState
	start  time.Time
	call   string // started by itself for this call app's call ("Zoom"; "": by hand)
	model  string // the model reading it (an id of voice.Models)
	why    string // another model is chosen but the light one reads: why
	eng    voiceEngine
	heavy  heavyReader     // nil: the light model reads
	far    *workReader     // it's read on another device (PROTOCOL 61, work_read.go); nil: here
	own    bool            // heavy is the meeting's own, not the commands' (voice_meet_speech.go)
	ctx    context.Context // ends when it stops
	cancel context.CancelFunc
	done   sync.WaitGroup // the clock and the worker
	wake   chan struct{}
	rec    *meetRec // recording it (voice_record.go); nil: it isn't
	// lean: started while Orbit power saver was on (orbitsaver.go): no speech model, no reading, no Claude; only the
	// sound is recorded (its own microphone capture, leanMic), read and written up once the mode is off
	lean bool
	hold meetHold // paused from the island (voice_pause.go)
	ask  meetAsk  // whether it is over (voice_meet_watch.go)
	test *testRun // a test session (meet_test_session.go); nil: a meeting

	// the microphone: fed on the listener's goroutine (meetMic)
	micMu  sync.Mutex
	mic    *voice.Cutter
	micVAD voiceVAD
	off    int  // mic.Pos() − the listener session's Pos(): its positions on the meeting's clock
	closed bool // the meeting stopped: nothing more is fed

	heardMe, heardThem atomic.Int64 // where speech was last heard on each source

	mu      sync.Mutex
	t       voice.Transcript
	wait    voice.Backlog
	sound   bool       // the PC's sound is heard
	sent    claudeConv // the conversation the transcript was last sent to (its session) …
	sentSeq int        // … up to this line
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/voice/meeting", s.localOnly(s.voiceMeeting))
		s.mux.Handle("POST /api/voice/meeting/answer", s.localOnly(s.voiceMeetingAnswer))
		s.mux.Handle("POST /api/voice/meeting/record", s.localOnly(s.voiceMeetingRecord))
	})
}

// meetNow is the meeting (nil = none).
func (v *voiceState) meetNow() *meetRun {
	v.meet.mu.Lock()
	defer v.meet.mu.Unlock()
	return v.meet.run
}

// meetOn: a meeting is listened to.
func (v *voiceState) meetOn() bool { return v.meetNow() != nil }

// meetStart starts listening to a meeting by hand (nothing when one is on). The caller says so on the island.
func (v *voiceState) meetStart() error { return v.meetBegin("") }

// meetBegin starts listening to a meeting: by itself for a call in app call ("Zoom"), or by hand (""); nothing when
// one is on.
func (v *voiceState) meetBegin(call string) error { return v.meetBeginRec(call, false) }

// meetBeginRec is meetBegin; record: the meeting is recorded even with Record meetings off (the record shortcut,
// meeting_keys.go), with the same consent card.
func (v *voiceState) meetBeginRec(call string, record bool) error {
	return v.meetBeginWith(call, record, nil)
}

// meetBeginWith is meetBeginRec; test: a test session (meet_test_session.go): recorded at once with no consent card
// (only the owner's own microphone and screen), the PC's sound only when asked for.
func (v *voiceState) meetBeginWith(call string, record bool, test *testRun) error {
	c := v.s.cfg.Get()
	switch {
	case !meetSupported():
		return errMeetWindows
	case v.s.paused():
		return errors.New(v.s.pausedWord())
	case !v.s.featureOn("meetings"): // turned off here (PROTOCOL 48.5)
		return errors.New("Meetings are turned off in Settings → Features")
	case !c.Voice.Enabled:
		return errors.New("Turn on voice commands first")
	case v.voiceHeld(): // the microphone was let go (voice_pause.go)
		return errVoiceHeld
	}
	m := &v.meet
	m.mu.Lock()
	if m.run != nil || m.busy {
		m.mu.Unlock()
		if test != nil {
			return errors.New("A meeting is on: end it first")
		}
		return nil
	}
	if v.s.gameOn() { // gaming.go
		m.mu.Unlock()
		return errGaming
	}
	lean := v.s.saverOn() // Orbit power saver: the sound is recorded, nothing is read (orbitsaver.go)
	if lean && test != nil {
		m.mu.Unlock()
		return errors.New("Orbithread power saver is on: a test session needs it off")
	}
	if lean && !c.Voice.Meeting.Record && !record {
		m.mu.Unlock()
		return errSaverMeet
	}
	m.busy = true
	m.mu.Unlock()
	var r *meetRun
	var err error
	if lean {
		r = v.meetOpenLean()
	} else {
		r, err = v.meetOpen(c.Voice)
	}
	m.mu.Lock()
	m.busy = false
	if err == nil {
		r.call, r.ask.call, r.test = call, call, test
		if c.Voice.Meeting.Record || record || test != nil { // PROTOCOL 49.9: asked for (or started) below
			r.rec = &meetRec{}
			r.wait.Keep = c.Voice.Meeting.CatchOn() // what the reader skips is read after it (voice_catchup.go)
		}
		m.run = r
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if !c.Voice.Live() { // On demand: the listener starts for the meeting's microphone (PROTOCOL 49.22)
		voicePoke(v.changed)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx, r.cancel = ctx, cancel
	r.done.Add(2)
	go r.clock(ctx)
	go r.work(ctx)
	if r.lean {
		r.done.Add(1)
		go r.leanMic(ctx)
	}
	v.s.pushTimerPill()
	if call != "" {
		logf("voice: meeting started by itself: a %s call (the %s model)", call, r.model)
	} else {
		logf("voice: meeting started (the %s model)", r.model)
	}
	if r.why != "" {
		logf("voice: %s", r.why)
	}
	if r.lean {
		logf("voice: Orbithread power saver: the meeting's sound only, read after the mode ends")
	}
	if test != nil { // started by the owner for their own screen and voice: no consent card
		if err := v.recStart(r); err != nil {
			v.meetStop("couldn't record the test session")
			return errors.New("Couldn't record: " + err.Error())
		}
		logf("voice: test session started")
	} else {
		v.recOffer(r)
	}
	if !r.lean {
		v.meetSessBegin(r) // its Claude session (meet_session.go)
	}
	return nil
}

// meetOpen loads what a meeting needs: the light model (shared with the listener) for the detectors and, unless the
// heavy one reads, the reading; the heavy one (shared with the listener too) when it's chosen and can be loaded.
func (v *voiceState) meetOpen(c config.Voice) (*meetRun, error) {
	eng, err := v.acquire()
	if err != nil {
		return nil, errors.New("couldn't load the speech model: " + err.Error())
	}
	r := &meetRun{v: v, start: time.Now(), model: config.SpeechLight, eng: eng, wake: make(chan struct{}, 1)}
	if r.micVAD, err = eng.Detector(); err != nil {
		v.release()
		return nil, err
	}
	r.mic = &voice.Cutter{VAD: r.micVAD, Who: voice.Me, Out: r.queue}
	if r.far = v.workMeeting(c); r.far != nil { // this computer's own model is loaded when it's needed
		if id := c.MeetSpeech(); id != config.SpeechLight && heavyInstalled(id) {
			r.model = id
		}
	} else if id := c.MeetSpeech(); id != config.SpeechLight { // the commands' model, or the meeting's own (PROTOCOL 49.20)
		if r.heavy, r.own, r.why = v.meetSpeechOpen(c, id); r.heavy != nil {
			r.model = id
		}
	}
	return r, nil
}

// meetStop ends the meeting and drops its transcript; why: "" asked to (the caller says so on the island),
// voice.MeetQuietStop, MeetLongStop or meetCallStop by itself, or the reason for the log (voice turned off, Orbit
// paused or stopping). false: there was none.
func (v *voiceState) meetStop(why string) bool {
	return v.meetStopIf(nil, why)
}

// A control that captured a meeting can only stop that same meeting.
func (v *voiceState) meetStopIf(want *meetRun, why string) bool {
	v.meet.mu.Lock()
	r := v.meet.run
	if want != nil && r != want {
		v.meet.mu.Unlock()
		return false
	}
	v.meet.run = nil
	v.meet.mu.Unlock()
	if r == nil {
		return false
	}
	v.meetSessEnd() // its Claude session (meet_session.go)
	r.cancel()
	r.done.Wait()
	r.holdStop()   // stopped while paused: the pause counts like any other (voice_pause.go)
	r.micMu.Lock() // the listener may be feeding it
	r.closed = true
	r.micVAD.Close()
	r.micMu.Unlock()
	// left: how many stretches the reader skipped are read after (voice_catchup.go; -1: none are)
	left := -1
	if r.rec != nil { // the recording's files, then its notes (voice_record.go)
		r.mu.Lock()
		lines := r.t.Lines()
		r.mu.Unlock()
		left = v.recFinish(r, r.pos(), lines)
	}
	meetCount(r, left)
	if r.heavy != nil {
		v.meetSpeechClose(r)
	}
	if r.far != nil {
		r.far.Close()
	}
	if !r.lean { // a lean one loaded no model (orbitsaver.go)
		v.release()
	}
	if r.call != "" {
		v.s.HideCard(callCardID)
	}
	v.s.HideCard(meetAskCardID)
	v.s.HideCard(recPickCardID)
	r.mu.Lock()
	lines, dropped, echoes := len(r.t.Lines()), r.wait.Dropped, r.t.Echoes
	r.t, r.sent = voice.Transcript{}, nil
	r.mu.Unlock()
	v.s.pushTimerPill()
	voicePoke(v.changed) // in gaming mode the listener a meeting kept can go now (gaming.go)
	text, how := "Meeting ended", nonEmpty(why, "stopped")
	switch why {
	case voice.MeetQuietStop:
		text, how = "Meeting ended: no one spoke for 10 minutes", "no speech for 10 minutes"
	case voice.MeetLongStop:
		text, how = "Meeting ended after 3 hours", "3 hours"
	case meetCallStop:
		how = "the call ended"
	}
	if left >= 0 {
		logf("voice: meeting ended (%s): %d lines, %d echoes left out, %d stretches left for after", how, lines, echoes, left)
	} else {
		logf("voice: meeting ended (%s): %d lines, %d echoes left out, %d stretches dropped", how, lines, echoes, dropped)
	}
	if why != "" {
		v.meetCard(text, "")
	}
	return true
}

// meetCard shows how a meeting goes on the voice pill.
func (v *voiceState) meetCard(text, accent string) {
	v.mu.Lock()
	v.shown = ""
	v.mu.Unlock()
	d := meetCardFor
	if accent == "bad" {
		d = claudeErrShow
	}
	v.s.ShowCard(platform.IslandCard{ID: voiceCardID, Kind: "info", Icon: "mic", Style: voiceCardStyle, Text: text,
		Accent: accent, Until: time.Now().Add(d)}, nil)
}

// pos is the meeting's clock now: samples since it started.
func (r *meetRun) pos() int { return int(time.Since(r.start).Seconds() * voice.Rate) }

// queue hands a stretch to the worker (a Cutter's Out).
func (r *meetRun) queue(s voice.Stretch) {
	r.mu.Lock()
	n := len(r.wait.Skipped)
	r.wait.Push(s)
	skipped := r.wait.Skipped[n:]
	r.mu.Unlock()
	r.rec.keepSkipped(skipped) // into the recording's marker (voice_catchup.go)
	voicePoke(r.wake)
}

// ---- the microphone (the listener's goroutine) -----------------------------------------------------------------

// meetMic is the meeting's microphone before the listener feeds n samples to its session (at pos): nil without a
// meeting. A gap in what the listener fed (the microphone went away, training) is filled with quiet first, so both
// sources stay on the meeting's clock. Feed it the same samples after the session.
func (v *voiceState) meetMic(pos, n int) *meetRun {
	r := v.meetNow()
	if r == nil {
		return nil
	}
	if r.lean { // it has its own microphone capture (leanMic)
		return nil
	}
	r.napCheck()
	r.micMu.Lock()
	defer r.micMu.Unlock()
	if r.closed || r.held() { // paused: it hears nothing (voice_pause.go)
		return nil
	}
	if gap := r.pos() - n - r.mic.Pos(); gap > voice.Rate/2 {
		r.micGap(gap)
	}
	r.off = r.mic.Pos() - pos
	return r
}

// feedMic feeds the microphone's samples (playing: Orbit spoke aloud while they were captured).
func (r *meetRun) feedMic(samples []float32, playing bool) {
	r.micMu.Lock()
	defer r.micMu.Unlock()
	if r.closed {
		return
	}
	r.micIn(samples, playing)
	r.heardMe.Store(int64(r.mic.Heard()))
}

// micIn feeds the microphone's samples to its cutter, and to the recording (r.micMu held).
func (r *meetRun) micIn(samples []float32, playing bool) {
	r.rec.recAudio(true, r.mic.Pos(), samples)
	r.mic.Feed(samples, playing)
	r.sounded(true, r.mic.Pos(), samples)
}

// micGap fills n samples the microphone wasn't heard with quiet (r.micMu held); a long gap is skipped, and the
// recording fills it by itself.
func (r *meetRun) micGap(n int) {
	if n > meetSkipGap {
		r.mic.Skip(n)
		return
	}
	r.micIn(make([]float32, n), false)
}

// meetSaid: the listener heard from..to said to Orbit (voice.Session.ForOrbit, on the session's clock): the meeting
// leaves it out. On the listener's goroutine, right after meetMic.
func (v *voiceState) meetSaid(from, to int) {
	r := v.meetNow()
	if r == nil {
		return
	}
	r.micMu.Lock()
	off := r.off
	r.micMu.Unlock()
	r.mu.Lock()
	r.t.ForOrbit(from+off, to+off)
	r.mu.Unlock()
}

// ---- the PC's sound and the clock ----------------------------------------------------------------------------------

// clock captures what the PC plays and feeds it on the meeting's clock (silence while nothing plays), and stops the
// meeting when it's over. Without an output device, or while the capture fails, the meeting goes on with the
// microphone alone, and the capture is tried again every meetRetry (another output, the computer slept).
func (r *meetRun) clock(ctx context.Context) {
	defer r.done.Done()
	q := &meetSound{}
	var them *voice.Cutter
	var st audio.Stream
	var gone <-chan struct{}
	var tried time.Time // the last capture
	said := ""          // why it couldn't be captured, logged once
	sound := func(on bool) { r.mu.Lock(); r.sound = on; r.mu.Unlock() }
	stop := func() { // it may be stopped and started again by a pause
		if st != nil {
			st.Stop()
		}
		st, gone = nil, nil
	}
	start := func() {
		tried = time.Now()
		if r.test != nil && !r.test.sound || !meetHasOutput() { // a test session hears the microphone alone unless asked
			return
		}
		if them == nil {
			var vad voice.Detector = &levelVAD{} // lean: only where speech was last heard, for the quiet stop (orbitsaver.go)
			var out func(voice.Stretch)
			if !r.lean {
				d, err := r.eng.Detector()
				if err != nil {
					return
				}
				vad, out = d, r.queue
			}
			them = &voice.Cutter{VAD: vad, Who: voice.Them, Out: out}
		}
		s, err := meetLoopback(func(b []byte) { q.push(b, r.v.talkPlaying()) })
		if err != nil {
			if why := err.Error(); why != said {
				said = why
				logf("voice: meeting: the PC's sound: %v", err)
			}
			return
		}
		st, gone, said = s, s.Done(), ""
		sound(true)
	}
	start()
	defer func() {
		stop()
		if them != nil {
			if d, ok := them.VAD.(voiceVAD); ok {
				d.Close()
			}
		}
	}()
	tick := time.NewTicker(meetTick)
	defer tick.Stop()
	flushed := 0 // the recording's audio was written out at this clock
	// paused (voice_pause.go): the PC's sound isn't captured, the microphone is let go
	held := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-gone: // the capture stopped: the microphone alone until it's back
			logf("voice: meeting: the PC's sound went away")
			stop()
			sound(false)
			tried = time.Now()
		case <-tick.C:
		}
		r.napCheck()
		now := r.pos()
		h, woke := r.held(), r.woke()
		switch {
		case h != held && h:
			stop()
		case h:
		case h != held, woke:
			stop()
			start()
			sound(st != nil)
			if woke {
				r.v.askSleep(r)
			}
		case st == nil && time.Since(tried) >= meetRetry:
			start()
		}
		held = h
		if held {
			r.holdMic(now)
		}
		if them != nil {
			due := now - int(meetLag.Seconds()*voice.Rate) - them.Pos()
			if due > meetSkipGap { // nothing was captured then
				them.Skip(due - voice.Rate)
				due = voice.Rate
			}
			if due > 0 {
				samples, played := q.take(due)
				r.rec.recAudio(false, them.Pos(), samples)
				them.Feed(samples, played)
				r.heardThem.Store(int64(them.Heard()))
				r.sounded(false, them.Pos(), samples)
			}
		}
		if now-flushed >= int(recFlushEvery.Seconds()*voice.Rate) {
			r.rec.flush()
			flushed = now
		}
		heard := max(int(max(r.heardMe.Load(), r.heardThem.Load())), r.quietFrom()) // a pause isn't silence
		if why := voice.MeetOver(now, heard); why != "" && (!held || why == voice.MeetLongStop) {
			go r.v.meetStop(why)
			return
		}
		r.v.askQuiet(r, now)
	}
}

// meetSound holds the PC's sound between the capture thread and the clock, as 16 kHz mono samples.
type meetSound struct {
	mu     sync.Mutex
	buf    []float32
	played bool // Orbit spoke aloud while some of buf was captured
	// down-mixing 48 kHz stereo PCM16: each sample averages three frames of both channels
	sum float32
	n   int
}

// push adds a packet of 48 kHz stereo PCM16 (audio.StartLoopback). On the capture thread: never waits long.
func (q *meetSound) push(pcm []byte, playing bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := 0; i+3 < len(pcm); i += 4 {
		q.sum += float32(int16(uint16(pcm[i])|uint16(pcm[i+1])<<8)) + float32(int16(uint16(pcm[i+2])|uint16(pcm[i+3])<<8))
		if q.n++; q.n == 3 {
			q.buf = append(q.buf, q.sum/6/32768)
			q.sum, q.n = 0, 0
		}
	}
	if len(q.buf) > meetSoundKeep {
		q.buf = append(q.buf[:0], q.buf[len(q.buf)-meetSoundKeep:]...)
	}
	q.played = q.played || playing
}

// take returns n samples: queued sound first, silence for the rest; and whether Orbit spoke in them.
func (q *meetSound) take(n int) ([]float32, bool) {
	out := make([]float32, n)
	q.mu.Lock()
	defer q.mu.Unlock()
	m := copy(out, q.buf)
	q.buf = append(q.buf[:0], q.buf[m:]...)
	played := q.played
	q.played = false
	return out, played
}

// ---- reading ------------------------------------------------------------------------------------------------

// work reads the stretches in order with the meeting's model into the transcript.
func (r *meetRun) work(ctx context.Context) {
	defer r.done.Done()
	if r.lean { // nothing is read while Orbit power saver is on (orbitsaver.go)
		return
	}
	read := speechCounted(r.eng, config.SpeechLight, useMeeting).Transcribe
	if r.heavy != nil { // the listener's commands go first (voice_heavy.go)
		h := speechCounted(r.heavy, r.model, useMeeting)
		read = func(s []float32) (string, error) { return r.v.heavyRead(ctx, h, s, false) }
	}
	if r.far != nil {
		read = func(s []float32) (string, error) { return r.far.read(ctx, s, "") }
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
		for ctx.Err() == nil {
			r.mu.Lock()
			s, ok := r.wait.Pop()
			r.mu.Unlock()
			if !ok {
				break
			}
			text, err := read(s.Samples)
			if ctx.Err() != nil {
				r.keepLast(s, text, err)
				return
			}
			if err != nil {
				logf("voice: meeting: couldn't read a stretch: %v", err)
				continue
			}
			r.mu.Lock()
			added := r.t.Add(s.Who, s.From, s.To, text)
			var line, prev voice.Line
			if added && r.test != nil {
				line, prev = testLineOf(r.t.Lines(), s)
			}
			r.mu.Unlock()
			if added && r.test != nil { // an issue said while testing (meet_test_session.go)
				r.test.heard(r.v, r, line, prev)
			}
		}
	}
}

// ---- answers --------------------------------------------------------------------------------------------------

// meetAnswer asks Claude what to say ("Orbit, answer that", the API, Settings): the meeting's session gets what was
// said since its last turn with the ask; the answer shows on the island and is never read aloud. An error is for the
// caller to show.
func (v *voiceState) meetAnswer() error {
	r := v.meetNow()
	err := error(nil)
	switch {
	case r == nil:
		err = errors.New("Start a meeting first")
	case r.lean:
		err = errors.New("Orbithread power saver: Claude reads this meeting once the mode is off")
	case !v.claudeOn():
		err = errors.New(v.claudeOffWhy("Turn on “Ask Claude” in Settings"))
	case r.empty():
		err = errors.New("Nothing was heard yet")
	}
	if err != nil {
		return err
	}
	v.claudeStart(&claudeRun{q: meetAnswerQ, silent: true, meeting: true,
		conv: func() (claudeConv, error) { return v.meetSessFor(r) },
		send: func(conv claudeConv) string { return r.prompt(conv, meetAnswerAsk, "") }})
	return nil
}

// meetQuestion is a question for Claude: while a meeting is on, it goes to the meeting's session with what was said
// since its last turn, and the answer is silent.
func (v *voiceState) meetQuestion(q string) *claudeRun {
	r := v.meetNow()
	if r == nil || r.lean {
		return &claudeRun{q: q}
	}
	return &claudeRun{q: q, silent: true, meeting: true, conv: func() (claudeConv, error) { return v.meetSessFor(r) },
		send: func(conv claudeConv) string { return r.prompt(conv, "", q) }}
}

func (r *meetRun) empty() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.t.Lines()) == 0
}

// ---- API (local) ---------------------------------------------------------------------------------------------------

// meetView is the meeting's state for Settings (GET /api/voice's meeting).
type meetView struct {
	Supported bool       `json:"supported"`
	Auto      bool       `json:"auto"`       // calls are watched for (AutoMode isn't off; for older dashboards)
	Hotkey    bool       `json:"hotkey"`     // the quick launcher's hotkey asks for an answer (voice.meeting.hotkeyOff unset)
	HotkeyKey string     `json:"hotkeyName"` // that hotkey ("Alt+Space"; "": none is registered)
	On        bool       `json:"on"`
	Call      string     `json:"call,omitempty"`    // it started by itself for this app's call
	Reading   string     `json:"reading,omitempty"` // the model reading the meeting now
	Sound     bool       `json:"sound"`             // the PC's sound is heard (else the microphone only)
	Note      string     `json:"note,omitempty"`    // another model is chosen but the light one reads: why
	Since     *time.Time `json:"since,omitempty"`
	Lines     int        `json:"lines"`
	Dropped   int        `json:"dropped"` // stretches dropped because reading fell behind (read after it when recorded)
	Catch     bool       `json:"catch"`   // what the reader skips in a recorded meeting is read after it (voice_catchup.go)
	// stretches read side by side after meetings: the setting (0: decide), and what deciding gives on this PC
	Readers     int `json:"readers"`
	ReadersAuto int `json:"readersAuto"`
	// paused from the island (voice_pause.go), and since when
	Paused   bool       `json:"paused"`
	PausedAt *time.Time `json:"pausedSince,omitempty"`
	// recording (PROTOCOL 49.9): the settings, where recordings go, and this meeting's
	Record       bool   `json:"record"`
	Ask          bool   `json:"ask"`                 // wait for Start recording (voice.meeting.askOff unset)
	Consent      string `json:"consent"`             // the message to copy ("" = the default)
	ConsentDef   string `json:"consentDefault"`      // the default message
	KeepDays     int    `json:"keepDays"`            // -1 never deleted, else days
	Instructions string `json:"instructions"`        // the owner's own instructions for Claude in meetings
	Folder       string `json:"folder"`              // where recordings go
	Recording    string `json:"recording,omitempty"` // this meeting's: asking | on | skipped | failed
	RecWhy       string `json:"recordingError,omitempty"`
	RecFolder    string `json:"recordingFolder,omitempty"`
	AutoMode     string `json:"autoMode"` // what a call does: off | ask | start (config voice.meeting.auto)

	// the screenshots: what they are of (config voice.meeting.shots), and this recording's: how many kept, in which
	// folder, why none are being taken now
	Shots     string `json:"shots"`
	ShotsKept int    `json:"shotsKept,omitempty"`
	ShotsDir  string `json:"shotsFolder,omitempty"`
	ShotsWhy  string `json:"shotsNote,omitempty"`
}

func (v *voiceState) meetView() meetView {
	c := v.s.cfg.Get().Voice.Meeting
	mv := meetView{Supported: meetSupported(), Auto: c.AutoOn(), Hotkey: c.HotkeyOn(), HotkeyKey: v.s.launcherKeyName(),
		Record: c.Record, Ask: c.AskOn(), Consent: c.Consent, ConsentDef: config.DefaultMeetConsent, KeepDays: c.Keep(),
		Instructions: c.Instructions, Folder: recDataDir(), AutoMode: c.AutoMode(), Shots: c.ShotsMode(), Catch: c.CatchOn(),
		Readers: c.Readers, ReadersAuto: catchSlotsAuto()}
	if d := v.notesDir(); d != "" {
		mv.Folder = filepath.Join(d, recMeetings)
	}
	r := v.meetNow()
	if r != nil && r.rec != nil {
		m := r.rec
		m.mu.Lock()
		mv.Recording = [...]string{"asking", "on", "skipped", "on", "failed"}[m.state]
		mv.RecWhy, mv.RecFolder = m.why, m.dir
		if m.state == recOn || m.state == recEnded || m.state == recFailed {
			mv.ShotsKept, mv.ShotsWhy = len(m.shots.kept), m.shots.why
			mv.ShotsDir = filepath.Join(m.dir, recShotsDir)
		}
		m.mu.Unlock()
	}
	if r != nil {
		since := r.start
		mv.On, mv.Call, mv.Reading, mv.Note, mv.Since = true, r.call, r.model, r.why, &since
		mv.PausedAt = r.heldSince()
		mv.Paused = mv.PausedAt != nil
		r.mu.Lock()
		mv.Sound, mv.Lines, mv.Dropped = r.sound, len(r.t.Lines()), r.wait.Dropped
		r.mu.Unlock()
	}
	return mv
}

func (s *Server) voiceMeeting(w http.ResponseWriter, r *http.Request) {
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
	v := s.voice()
	switch {
	case !*in.On:
		if v.meetStop("") {
			v.meetCard("Meeting ended", "")
		}
	default:
		on := v.meetOn()
		err := v.meetStart()
		switch {
		case errors.Is(err, errMeetWindows):
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			writeErr(w, http.StatusConflict, err.Error())
			return
		case !on:
			v.meetCard("Meeting: listening", "live")
		}
	}
	writeJSON(w, http.StatusOK, s.voiceView())
}

// voiceMeetingRecord starts recording the meeting on ({on:true}, as Start recording on the island) or skips it
// ({on:false}: what was recorded is deleted).
func (s *Server) voiceMeetingRecord(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On *bool `json:"on"`
	}
	if !decode(w, r, &in) {
		return
	}
	v := s.voice()
	run := v.meetNow()
	switch {
	case in.On == nil:
		writeErr(w, http.StatusBadRequest, "on is required")
		return
	case run == nil:
		writeErr(w, http.StatusConflict, "Start a meeting first")
		return
	case run.rec == nil:
		writeErr(w, http.StatusConflict, "This meeting isn't recorded: turn on “Record meetings” before it starts")
		return
	case !*in.On:
		v.recSkip(run)
	default:
		if st := run.rec.now(); st != recAsking && st != recOn {
			writeErr(w, http.StatusConflict, "This meeting's recording was skipped or has stopped")
			return
		}
		if err := v.recStart(run); err != nil {
			writeErr(w, http.StatusInternalServerError, "Couldn't record: "+err.Error())
			return
		}
		v.s.HideCard(recCardID)
	}
	writeJSON(w, http.StatusOK, s.voiceView())
}

func (s *Server) voiceMeetingAnswer(w http.ResponseWriter, r *http.Request) {
	if !meetSupported() {
		writeErr(w, http.StatusBadRequest, errMeetWindows.Error())
		return
	}
	if err := s.voice().meetAnswer(); err != nil {
		s.voice().meetCard(err.Error(), "bad")
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}
