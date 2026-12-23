// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/voice"
)

// pauseSupported makes voice count as supported here (the controls card shows only where voice runs).
func pauseSupported(t *testing.T) {
	old := voiceSupported
	t.Cleanup(func() { voiceSupported = old })
	voiceSupported = func() bool { return true }
}

// hearMic feeds secs of a level the way the listener does: only when the meeting takes the microphone.
func hearMic(r *meetRun, secs float64, level float32) bool {
	n := int(secs * voice.Rate)
	s := make([]float32, n)
	for i := range s {
		s[i] = level
	}
	m := r.v.meetMic(0, n)
	if m != nil {
		m.feedMic(s, false)
	}
	return m != nil
}

// Voice commands' controls: a quiet card while voice listens. Pause lets the microphone go (the setting stays on),
// the pill says so and a meeting can't start; Resume takes the microphone again; the API does the same; a meeting
// is paused on its own card; Turn off is the setting, and it ends the pause.
func TestVoicePause(t *testing.T) {
	pauseSupported(t) // before the listener's manager starts, restored after it stops
	ge := newGameVoiceEnv(t, nil)
	ge.wait(t, "voice on", 1, 1, 1)
	ge.srv.pushTimerPill()
	c, ok := ge.card(voiceCtlCardID)
	if !ok || !c.Quiet || !slices.Equal(buttons(c), []string{"pause", "off"}) || ge.island() != nil {
		t.Fatalf("card %+v, pill %+v", c, ge.island())
	}

	ge.srv.cardClicked(voiceCtlCardID, "pause")
	ge.wait(t, "paused", 0, 0, 0)
	c, ok = ge.card(voiceCtlCardID)
	if st := ge.v.status(); !st.Paused || !ge.cfg.Get().Voice.Enabled || !ok || !slices.Equal(buttons(c), []string{"resume", "off"}) ||
		ge.island() != voiceHeldPill {
		t.Fatalf("paused: status %+v, card %+v, pill %+v", st, c, ge.island())
	}
	if err := ge.v.meetStart(); !errors.Is(err, errVoiceHeld) || ge.v.meetOn() {
		t.Fatalf("a meeting started while paused: %v", err)
	}
	if w := ge.req("POST", "/api/voice/resume", local, testKey, ""); w.Code != 200 || strings.Contains(w.Body.String(), `"paused":true`) {
		t.Fatalf("resume: %d %s", w.Code, w.Body)
	}
	ge.wait(t, "resumed", 1, 1, 1)
	if ge.island() != nil {
		t.Fatalf("the pill stayed: %+v", ge.island())
	}

	if err := ge.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	if w := ge.req("POST", "/api/voice/pause", local, testKey, ""); w.Code != 409 {
		t.Fatalf("voice paused during a meeting: %d", w.Code)
	}
	if _, ok := ge.card(voiceCtlCardID); ok {
		t.Fatal("voice's card shows with the meeting's")
	}
	ge.v.meetStop("")

	if w := ge.req("POST", "/api/voice/pause", local, testKey, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"paused":true`) {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}
	ge.srv.cardClicked(voiceCtlCardID, "off")
	meetWait(t, "turned off", func() bool {
		_, ok := ge.card(voiceCtlCardID)
		return !ge.cfg.Get().Voice.Enabled && !ge.v.status().Paused && !ok && ge.island() == nil
	})
	if w := ge.req("POST", "/api/voice/pause", local, testKey, ""); w.Code != 409 {
		t.Fatalf("paused while off: %d", w.Code)
	}
}

// A paused meeting hears nothing: the listener lets the microphone go, the capture of the PC's sound stops and
// starts again on resume, and a pause longer than the silence limit doesn't end it (silence counts from the resume).
func TestMeetPauseLetsGo(t *testing.T) {
	pauseSupported(t) // before the listener's manager starts, restored after it stops
	ge := newGameVoiceEnv(t, nil)
	ge.wait(t, "voice on", 1, 1, 1)
	voice.MeetQuiet = voice.Rate * 3 / 2
	if err := ge.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	r := ge.v.meetNow()
	ge.srv.cardClicked(meetCtlCardID, "pause")
	ge.wait(t, "paused", 1, 1, 0) // the models stay for the meeting; the microphone goes
	c, ok := ge.card(meetCtlCardID)
	if !r.held() || !ok || !c.Quiet || !slices.Equal(buttons(c), []string{"resume", "stop"}) || c.Title != "Meeting paused" ||
		ge.island() != meetHeldPill {
		t.Fatalf("paused: card %+v, pill %+v", c, ge.island())
	}
	if hearMic(r, 0.5, 0.5) {
		t.Fatal("the meeting took the microphone while paused")
	}
	time.Sleep(2500 * time.Millisecond) // longer than the silence limit
	if ge.v.meetNow() != r {
		t.Fatal("a pause ended the meeting as silence")
	}
	if n := ge.captures(); n != 1 {
		t.Fatalf("captures of the PC's sound: %d", n)
	}
	if w := ge.req("POST", "/api/voice/meeting/resume", local, testKey, ""); w.Code != 200 {
		t.Fatalf("resume: %d %s", w.Code, w.Body)
	}
	ge.wait(t, "resumed", 1, 1, 1)
	meetWait(t, "the PC's sound captured again", func() bool { return ge.captures() == 2 })
	if l := ge.lines(); len(l) != 1 || !strings.HasPrefix(l[0], "Orbithread: Paused for ") || !strings.HasSuffix(l[0], ": nothing was heard") {
		t.Fatalf("transcript %q", l)
	}
	if ge.island() != meetPill {
		t.Fatalf("pill %+v", ge.island())
	}
	// meetStop clears the meeting before it finishes using the test's voice settings.
	meetWait(t, "silence since the resume ends it", func() bool {
		c, _ := ge.card(voiceCardID)
		return !ge.v.meetOn() && c.Text == "Meeting ended: no one spoke for 10 minutes"
	})
}

// A recorded meeting: the consent card goes after 3 s and comes back for nothing; the controls keep Copy (on this PC
// only, "Copied" for a moment). Paused, nothing is written, the pill and the API say so, and Stop saves it with the
// pause said in transcript.md.
func TestMeetPauseRecording(t *testing.T) {
	re := newRecEnv(t)
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.AskOff = true; return nil })
	if w := re.req("POST", "/api/voice/meeting/pause", local, testKey, ""); w.Code != 409 {
		t.Fatalf("pause without a meeting: %d", w.Code)
	}
	re.v.meetStart()
	r := re.v.meetNow()
	consent, _ := re.card(recCardID)
	c, ok := re.card(meetCtlCardID)
	want := []string{"pause", "stop", "copy"}
	if recPickable() {
		want = append(want, "change")
	}
	if consent.Sticky || time.Until(consent.Until) > recConsentFor || !ok || !c.Quiet || c.Title != "Recording this meeting" ||
		!slices.Equal(buttons(c), want) {
		t.Fatalf("consent %+v, controls %+v", consent, c)
	}
	re.srv.cardClicked(recCardID, "copy")
	if _, ok := re.card(recCardID); ok {
		t.Fatal("Copy brought the consent card back")
	}
	re.srv.cardClicked(meetCtlCardID, "copy")
	c, _ = re.card(meetCtlCardID)
	if len(re.desk.priv) != 2 || re.desk.priv[1] != config.DefaultMeetConsent || re.desk.sets != 0 || c.Buttons[2].Label != "Copied" {
		t.Fatalf("copied %q (plain %d), controls %+v", re.desk.priv, re.desk.sets, c)
	}
	meetWait(t, "Copy again", func() bool { c, _ := re.card(meetCtlCardID); return c.Buttons[2].Label == "Copy" })

	if !hearMic(r, 1, 0.5) {
		t.Fatal("the microphone isn't heard")
	}
	if w := re.req("POST", "/api/voice/meeting/pause", local, testKey, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"paused":true`) {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}
	c, _ = re.card(meetCtlCardID)
	want[0] = "resume"
	if r.rec.recording() || re.island() != recHeldPill || c.Title != "Recording paused" || !slices.Equal(buttons(c), want) {
		t.Fatalf("paused: pill %+v, controls %+v", re.island(), c)
	}
	r.rec.mu.Lock()
	written := r.rec.me.n
	r.rec.mu.Unlock()
	if hearMic(r, 1, 0.5) {
		t.Fatal("heard while paused")
	}
	r.rec.recAudio(true, r.pos(), make([]float32, voice.Rate)) // one that slipped past meetMic: not written either
	r.rec.mu.Lock()
	still := r.rec.me.n
	r.rec.mu.Unlock()
	if still != written {
		t.Fatalf("written while paused: %d → %d samples", written, still)
	}

	dir := filepath.Join(re.srv.vaultDir(), recMeetings, re.meetings(t)[0])
	re.srv.cardClicked(meetCtlCardID, "stop")
	if re.v.meetOn() {
		t.Fatal("Stop while paused")
	}
	if v, _ := re.card(voiceCardID); v.Text != recKeySaved {
		t.Fatalf("said %+v", v)
	}
	if _, ok := re.card(meetCtlCardID); ok {
		t.Fatal("the controls stayed")
	}
	tr, _ := os.ReadFile(filepath.Join(dir, recTranscript))
	if !strings.Contains(string(tr), "Orbithread:** Paused for ") || !strings.Contains(string(tr), "nothing was heard or recorded") {
		t.Fatalf("transcript.md:\n%s", tr)
	}
	if _, err := os.Stat(filepath.Join(dir, recMeFile)); err != nil {
		t.Fatal(err)
	}
}

// The recording leaves a pause out of its audio (the quiet that keeps the meeting's clock is dropped too), and
// transcript.md's times follow the audio.
func TestRecHoldGap(t *testing.T) {
	const R = voice.Rate
	me, err := newWavTrack(t.TempDir(), "me.wav")
	if err != nil {
		t.Fatal(err)
	}
	level := func(v float32, n int) []float32 {
		s := make([]float32, n)
		for i := range s {
			s[i] = v
		}
		return s
	}
	m := &meetRec{state: recOn, from: 10 * R, me: me}
	m.recAudio(true, 10*R, level(0.5, R))
	m.hold(true, 11*R)
	m.recAudio(true, 11*R, level(0.5, R)) // paused: dropped
	m.hold(false, 71*R)
	m.recAudio(true, 11*R, make([]float32, 60*R)) // the quiet that kept the clock while paused
	m.recAudio(true, 71*R, level(0.25, R))
	if me.n != 2*R || m.skip != 60*R || !slices.Equal(m.gaps, [][2]int{{11 * R, 71 * R}}) {
		t.Fatalf("written %d, skip %d, gaps %v", me.n, m.skip, m.gaps)
	}
	if err := me.close(0); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(me.final)
	s := chunks(b[wavHeader:])
	if len(s) != 2*R || s[R-1] != 16384 || s[R] != 8192 {
		t.Fatalf("audio: %d samples", len(s))
	}
	d := recDone{from: 10 * R, gaps: m.gaps}
	for at, want := range map[int]string{10*R + R/2: "00:00", 11 * R: "00:01", 71*R + R/2: "00:01", 72 * R: "00:02"} {
		if got := d.stamp(at); got != want {
			t.Fatalf("stamp(%d) = %s, want %s", at, got, want)
		}
	}
}

// While Orbit is paused (PROTOCOL 48) no controls show; when it resumes they come back.
func TestControlsOrbitPaused(t *testing.T) {
	pauseSupported(t) // before the listener's manager starts, restored after it stops
	ge := newGameVoiceEnv(t, nil)
	ge.wait(t, "voice on", 1, 1, 1)
	ge.srv.pushTimerPill()
	until := time.Now().Add(time.Hour)
	ge.cfg.Update(func(c *config.Config) error { c.Privacy.PausedUntil = &until; return nil })
	ge.srv.pushTimerPill()
	if _, ok := ge.card(voiceCtlCardID); ok {
		t.Fatal("controls while Orbithread is paused")
	}
	ge.cfg.Update(func(c *config.Config) error { c.Privacy.PausedUntil = nil; return nil })
	ge.srv.pushTimerPill()
	if _, ok := ge.card(voiceCtlCardID); !ok {
		t.Fatal("no controls after the pause")
	}
}

func TestPauseLen(t *testing.T) {
	for d, want := range map[time.Duration]string{40 * time.Second: "40 s", 2*time.Minute + 10*time.Second: "2 min",
		time.Hour: "1 h", time.Hour + 5*time.Minute: "1 h 5 min"} {
		if got := pauseLen(d); got != want {
			t.Fatalf("pauseLen(%v) = %q, want %q", d, got, want)
		}
	}
}
