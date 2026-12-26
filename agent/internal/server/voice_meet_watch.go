// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/platform"
	"orbit/internal/voice"
)

// A meeting that may be over (PROTOCOL 49.8). Orbithread asks on the island instead of recording a call that ended, and
// instead of stopping one that only moved:
//
//   - No sound: a recorded meeting with nothing on the microphone or from the PC for meetNoSound: "No sound
//     received. Stop the recording?". Kept going, it isn't asked again until sound came back and went. Unanswered,
//     the 10-minute quiet stop saves it.
//   - The call ended (its app let go of the microphone for callEnd): "The call ended. Stop the recording?", and it
//     stops (and saves) callOverFor later unless answered. A call that comes back before that (its link opened again,
//     its tab moved) goes on in the same meeting. A meeting started by hand follows the call seen while it's on. One
//     that a call started and that isn't recorded ends at once, as nothing is lost.
//   - The computer slept: the time away counts as a pause (nothing was heard), the PC's sound is captured again, and
//     the call decides as above; with no call it asks.
//
// While a question is up the meeting goes on as before.

const (
	meetAskCardID = "voice-meeting-over"
	callOverFor   = 60 * time.Second // the call ended: it stops this long after the question
	meetNapMin    = 20 * time.Second // the meeting's clock stood still this long: the computer slept
	meetSoundLow  = 0.003            // the PC's sound counts as sound from this level up (a sample)
	meetSkipGap   = 10 * voice.Rate  // a longer gap is skipped, not fed as quiet
)

// Replaced by tests.
var (
	meetNoSound = 2 * 60 * voice.Rate                             // samples of the meeting's clock
	meetRetry   = 2 * time.Second                                 // the PC's sound is captured again this long after it went away
	wallNow     = func() time.Time { return time.Now().Round(0) } // the wall clock: it goes on while the computer sleeps
)

// What the question on the island is about.
const (
	askNothing = iota
	askSound
	askCall
	askSlept
)

// meetAsk is a meeting's question whether to stop (meetRun.ask).
type meetAsk struct {
	loud atomic.Int64 // where any sound was last received, on the meeting's clock

	mu     sync.Mutex
	about  int
	quiet  int       // kept going without sound: the clock then (asked again only once there was sound after it)
	call   string    // the call it follows ("": none)
	over   time.Time // the followed call ended: it stops at this time (the call watch's clock)
	at     int       // the clock at the last tick …
	wall   time.Time // … and the wall clock
	napped bool      // it slept: the PC's sound must be captured again
}

// sounded notes samples received up to pos, from the microphone or the PC.
func (r *meetRun) sounded(mic bool, pos int, samples []float32) {
	loud := false
	if mic {
		loud = levelLoud(samples)
	} else {
		loud = slices.ContainsFunc(samples, func(x float32) bool { return x > meetSoundLow || x < -meetSoundLow })
	}
	if loud && int64(pos) > r.ask.loud.Load() {
		r.ask.loud.Store(int64(pos))
	}
}

// what the question would stop.
func (r *meetRun) stopWhat() string {
	if r.rec.now() == recOn {
		return "Stop the recording?"
	}
	return "Stop listening?"
}

// meetAskStop puts the question about on the island. Stop ends the meeting as its Stop button does; Keep going, or
// closing the card, carries on.
func (v *voiceState) meetAskStop(r *meetRun, about int, title string, until time.Time) {
	r.ask.mu.Lock()
	r.ask.about = about
	r.ask.mu.Unlock()
	v.s.ShowCard(platform.IslandCard{ID: meetAskCardID, Kind: "info", Icon: "mic", Title: title, Text: r.stopWhat(),
		Accent: "warn", Sticky: true, Until: until,
		Buttons: []platform.IslandButton{{ID: "keep", Label: "Keep going"}, {ID: "stop", Label: "Stop", Primary: true}}},
		func(b string) {
			if v.meetNow() != r {
				return
			}
			if b == "stop" {
				v.meetStopSay(r)
				return
			}
			r.keepGoing()
			logf("voice: meeting: kept going")
		})
}

// keepGoing answers the question: silence counts from now, and a call that ended isn't followed any more.
func (r *meetRun) keepGoing() {
	now := r.pos()
	a := &r.ask
	a.mu.Lock()
	if a.about == askCall {
		a.call, a.over = "", time.Time{}
	}
	a.about, a.quiet = askNothing, max(now, 1)
	a.mu.Unlock()
	r.hold.mu.Lock()
	r.hold.quiet = max(r.hold.quiet, now)
	r.hold.mu.Unlock()
}

// askDone takes the question about away, if it's the one on the island.
func (v *voiceState) askDone(r *meetRun, about int) {
	r.ask.mu.Lock()
	was := r.ask.about == about
	if was {
		r.ask.about = askNothing
	}
	r.ask.mu.Unlock()
	if was {
		v.s.HideCard(meetAskCardID)
	}
}

// meetStopSay stops the meeting as asked on the island, and says so.
func (v *voiceState) meetStopSay(r *meetRun) {
	text := meetKeyEnded
	if r.rec.now() == recOn {
		text = recKeySaved
	}
	if v.meetStopIf(r, "") {
		v.meetCard(text, "")
	}
}

// ---- no sound ----------------------------------------------------------------------------------------------------

// askQuiet asks once a recorded meeting received no sound for meetNoSound at now (the clock's goroutine).
func (v *voiceState) askQuiet(r *meetRun, now int) {
	if !r.rec.recording() {
		v.askDone(r, askSound)
		return
	}
	r.rec.mu.Lock()
	from := r.rec.from
	r.rec.mu.Unlock()
	last := int(max(r.ask.loud.Load(), r.heardMe.Load(), r.heardThem.Load()))
	silent := now-max(last, from, r.quietFrom()) >= meetNoSound
	r.ask.mu.Lock()
	about, kept := r.ask.about, r.ask.quiet
	if kept > 0 && last > kept {
		r.ask.quiet, kept = 0, 0
	}
	r.ask.mu.Unlock()
	switch {
	case !silent:
		v.askDone(r, askSound)
	case about == askNothing && kept == 0:
		logf("voice: meeting: no sound for a while: asked whether to stop")
		v.meetAskStop(r, askSound, "No sound received", time.Time{})
	}
}

// ---- the call ----------------------------------------------------------------------------------------------------

// callFollow keeps meeting r with its call: call is the one on now ("": none), at now on the call watch's clock.
func (v *voiceState) callFollow(r *meetRun, now time.Time, call string) {
	a := &r.ask
	a.mu.Lock()
	switch {
	case call != "":
		if a.call == "" {
			a.call = call
		}
		back := !a.over.IsZero()
		a.over = time.Time{}
		a.mu.Unlock()
		if back {
			logf("voice: meeting: the call is back")
		}
		v.askDone(r, askCall)
		return
	case a.call == "": // no call was seen: it goes on by itself
		a.mu.Unlock()
		return
	case !a.over.IsZero():
		late := !now.Before(a.over)
		a.mu.Unlock()
		if late {
			v.meetStop(meetCallStop)
		}
		return
	}
	st := r.rec.now()
	if r.call != "" && st != recOn && st != recFailed { // the call started it, and nothing is recorded
		a.mu.Unlock()
		v.meetStop(meetCallStop)
		return
	}
	a.over = now.Add(callOverFor)
	a.mu.Unlock()
	logf("voice: meeting: the call ended: asked whether to stop")
	v.meetAskStop(r, askCall, "The call ended", time.Now().Add(callOverFor+2*callTick))
}

// ---- sleep -------------------------------------------------------------------------------------------------------

// napCheck notices that the computer slept since the last look and leaves that time out, like a pause. Called by the
// clock and before the microphone is fed, whichever comes first.
func (r *meetRun) napCheck() {
	a := &r.ask
	a.mu.Lock()
	wall, now := wallNow(), r.pos()
	at, away := a.at, wall.Sub(a.wall)
	slept := !a.wall.IsZero() && away >= meetNapMin
	a.wall, a.at = wall, now
	if slept {
		a.napped = true
	}
	a.mu.Unlock()
	if !slept || r.held() { // paused: that time is left out already
		return
	}
	r.hold.mu.Lock()
	r.hold.quiet = max(r.hold.quiet, now)
	r.hold.paused += away
	r.hold.mu.Unlock()
	text := "The computer slept for " + pauseLen(away) + ": nothing was heard"
	if r.rec.now() == recOn {
		text += " or recorded"
	}
	r.rec.hold(true, at)
	r.rec.hold(false, now)
	r.mu.Lock()
	r.t.Add(meetPauseWho, at, at, text)
	r.mu.Unlock()
	logf("voice: meeting: the computer slept for %s", pauseLen(away))
}

// woke: the computer slept since the last call of it.
func (r *meetRun) woke() bool {
	r.ask.mu.Lock()
	defer r.ask.mu.Unlock()
	n := r.ask.napped
	r.ask.napped = false
	return n
}

// askSleep asks after a sleep when no call can tell whether the meeting is over.
func (v *voiceState) askSleep(r *meetRun) {
	r.ask.mu.Lock()
	ask := r.ask.call == "" && r.ask.about == askNothing
	r.ask.mu.Unlock()
	if ask && !r.held() {
		v.meetAskStop(r, askSlept, "This computer was asleep", time.Time{})
	}
}
