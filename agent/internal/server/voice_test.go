// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/voice"
)

func TestVoiceAPI(t *testing.T) {
	e := newEnv(t, nil)
	oldG := audioGroups
	audioGroups = func() ([]audio.Group, error) {
		return []audio.Group{{ID: "g1", Name: "Desk mic", Devices: []audio.Device{{ID: "spk", Name: "Speakers", Flow: "render"},
			{ID: "mic1", Name: "Desk mic", Flow: "capture"}}}}, nil
	}
	t.Cleanup(func() { audioGroups = oldG })

	if w := e.req("GET", "/api/voice", tsPeer, testKey, ""); w.Code != 403 {
		t.Fatalf("remote GET: %d", w.Code)
	}
	if w := e.req("GET", "/api/voice", local, testKey, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"commands"`) ||
		!strings.Contains(w.Body.String(), `"prompts"`) || !strings.Contains(w.Body.String(), `"aliases":[]`) ||
		!strings.Contains(w.Body.String(), `"off":[]`) || !strings.Contains(w.Body.String(), `"mid":true`) {
		t.Fatalf("GET: %d %s", w.Code, w.Body)
	}
	// "Orbit, <command>" in the middle of speech: on unless turned off
	if w := e.req("PUT", "/api/voice", local, testKey, `{"mid":false}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"mid":false`) ||
		e.cfg.Get().Voice.MidOn() {
		t.Fatalf("mid off: %d %s", w.Code, w.Body)
	}
	if w := e.req("PUT", "/api/voice", local, testKey, `{"mid":true}`); w.Code != 200 || !e.cfg.Get().Voice.MidOn() {
		t.Fatalf("mid on: %d %s", w.Code, w.Body)
	}
	if w := e.req("PUT", "/api/voice", local, testKey, `{"enabled":true}`); w.Code != 400 || !strings.Contains(errorOf(t, w), "microphone") {
		t.Fatalf("enable without a mic: %d", w.Code)
	}
	if w := e.req("PUT", "/api/voice", local, testKey, `{"mic":"spk"}`); w.Code != 400 {
		t.Fatalf("a speaker as the mic: %d", w.Code)
	}
	if w := e.req("PUT", "/api/voice", local, testKey, `{"mic":"mic1","micName":"Desk mic","off":["sleep","bogus","sleep"],"allowSleep":true}`); w.Code != 200 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	v := e.cfg.Get().Voice
	if v.Mic != "mic1" || v.MicName != "Desk mic" || !slices.Equal(v.Off, []string{"sleep"}) || !v.AllowSleep {
		t.Fatalf("saved %+v", v)
	}
	if !voice.Supported() {
		if w := e.req("PUT", "/api/voice", local, testKey, `{"enabled":true}`); w.Code != 400 {
			t.Fatalf("enable off Windows: %d", w.Code)
		}
	}
	e.cfg.Update(func(c *config.Config) error { c.Voice.Aliases = []string{"a bit", "orbits"}; return nil })
	if w := e.req("PUT", "/api/voice", local, testKey, `{"aliases":["robert"]}`); w.Code != 400 {
		t.Fatalf("adding an alias: %d", w.Code)
	}
	if w := e.req("PUT", "/api/voice", local, testKey, `{"aliases":["orbits"]}`); w.Code != 200 ||
		!slices.Equal(e.cfg.Get().Voice.Aliases, []string{"orbits"}) {
		t.Fatalf("forgetting an alias: %d %v", w.Code, e.cfg.Get().Voice.Aliases)
	}
	body := `{"samples":[{"prompt":"Orbit, pause","heard":["a bit pause"]},{"prompt":"Orbit, play","heard":["a bit play"]}]}`
	if w := e.req("POST", "/api/voice/learn", local, testKey, body); w.Code != 200 || !strings.Contains(w.Body.String(), `"a bit"`) ||
		!slices.Equal(e.cfg.Get().Voice.Aliases, []string{"a bit"}) {
		t.Fatalf("learn: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/voice/sample", local, testKey, `{"prompt":"say something else"}`); w.Code != 400 {
		t.Fatalf("unknown prompt: %d", w.Code)
	}
}

func TestVoiceRun(t *testing.T) {
	oldOS := goos
	goos = "windows"
	t.Cleanup(func() { goos = oldOS })
	e := newEnv(t, nil)
	s := e.srv
	if msg, err := s.voiceRun(voice.Lock); err != nil || msg != "Locking" {
		t.Fatalf("lock: %q %v", msg, err)
	}
	if msg, err := s.voiceRun(voice.Pause); err != nil || msg != "Paused" {
		t.Fatalf("pause: %q %v", msg, err)
	}
	if _, err := s.voiceRun(voice.Sleep); err == nil {
		t.Fatal("sleep ran without allowSleep")
	}
	e.cfg.Update(func(c *config.Config) error { c.Voice.Off = []string{voice.Lock}; return nil })
	if _, err := s.voiceRun(voice.Lock); err == nil {
		t.Fatal("a command that's off ran")
	}
	if _, err := s.voiceRun(voice.FindPhone); err == nil || !strings.Contains(err.Error(), "No phone") {
		t.Fatalf("no phone: %v", err)
	}
	e.exec.mu.Lock()
	calls := slices.Clone(e.exec.calls)
	e.exec.mu.Unlock()
	if !slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, "pause_media/") }) {
		t.Fatalf("exec calls %v", calls)
	}
}

func TestVoiceText(t *testing.T) {
	if got := voiceText("Orbit next track"); got != "Orbit next track" {
		t.Fatal(got)
	}
	got := voiceText("Orbit volume down, mute, unmute, lock the pc, turn the screen off, ring my phone")
	if len([]rune(got)) > voiceShowMax || !strings.HasPrefix(got, "Orbit … ") || !strings.HasSuffix(got, "ring my phone") {
		t.Fatal(got)
	}
}

func TestVoiceAskByVoice(t *testing.T) {
	oldOS := goos
	goos = "windows"
	t.Cleanup(func() { goos = oldOS })
	e := newEnv(t, nil)
	v := e.srv.voice()
	ts := e.srv.voiceTargets()
	ask := func() {
		v.command("Orbit volume", voice.Spoken{Rest: "volume", Rank: voice.Rank("volume", ts)})
		if !v.asking() {
			t.Fatal("didn't ask")
		}
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 400 && !ok(); i++ {
			time.Sleep(5 * time.Millisecond)
		}
		if !ok() {
			t.Fatalf("%s: %+v", what, v.status().Recent)
		}
	}
	ask()
	v.answer("so anyway") // not an answer: the question stays
	if !v.asking() {
		t.Fatal("the question went away")
	}
	v.answer("Yes.")
	wait("yes", func() bool { r := v.status().Recent; return !v.asking() && len(r) > 0 && r[0].OK })
	c := e.cfg.Get().Voice.Custom
	if len(c) != 1 || c[0].Phrase != "volume" || !c[0].Learned {
		t.Fatalf("remembered %+v", c)
	}
	first := c[0].Target
	e.cfg.Update(func(c *config.Config) error { c.Voice.Custom = nil; return nil })
	ask()
	v.answer("the second one")
	wait("second", func() bool { c := e.cfg.Get().Voice.Custom; return len(c) == 1 && c[0].Target != first })
	e.cfg.Update(func(c *config.Config) error { c.Voice.Custom = nil; return nil })
	ask()
	v.answer("No")
	if v.asking() || len(e.cfg.Get().Voice.Custom) != 0 {
		t.Fatal("no didn't close the question")
	}
}

func TestVoiceOpen(t *testing.T) {
	oldOS := goos
	goos = "windows"
	t.Cleanup(func() { goos = oldOS })
	e := newEnv(t, nil)
	s := e.srv
	ts := s.voiceTargets()
	has := func(id string) bool { return slices.ContainsFunc(ts, func(t voice.Target) bool { return t.ID == id }) }
	if !has("act|self1|custom:steam") || !has("intent|"+voice.Pause) || !has("act|self1|lock") {
		t.Fatalf("targets %v", ts)
	}
	for _, t2 := range ts {
		if strings.Contains(t2.ID, "|shutdown") || strings.Contains(t2.ID, "|restart") {
			t.Fatalf("destructive target %s", t2.ID)
		}
	}
	v := s.voice()
	say := func(rest string) {
		v.command("Orbit "+rest, voice.Spoken{Rest: rest, Rank: voice.Rank(rest, s.voiceTargets())})
	}
	say("open steam")
	e.exec.mu.Lock()
	calls := slices.Clone(e.exec.calls)
	e.exec.mu.Unlock()
	st := v.status()
	if st.Last == nil || !st.Last.OK || len(st.Recent) != 1 {
		t.Fatalf("open steam: %+v calls %v", st.Last, calls)
	}
	// a taught phrase runs as is
	s.voiceTeach("game time", "act|self1|custom:steam", "Open Steam")
	if c := e.cfg.Get().Voice.Custom; len(c) != 1 || !c[0].Learned || c[0].Phrase != "game time" {
		t.Fatalf("taught %+v", c)
	}
	say("game time")
	if st := v.status(); !st.Recent[0].OK || st.Recent[0].Intent != "act|self1|custom:steam" {
		t.Fatalf("taught phrase: %+v", st.Recent[0])
	}
	say("what's the weather")
	if st := v.status(); st.Recent[0].OK || !strings.Contains(st.Recent[0].Result, "catch") {
		t.Fatalf("nothing: %+v", st.Recent[0])
	}
}

// ---- the listener on a fake microphone and model ----------------------------------------------------------

// Fake audio: silence is 0; an utterance is a run of samples whose value is its number / 100 (PCM16: number*328).
// A timed one (fakeTimedPCM) adds where in it the sample is, in tenths of a second (under 328), and a reading of it has
// the words whose middle it holds, its words spread evenly over timed[id] seconds.
type fakeVoiceEngine struct {
	texts map[int]string
	timed map[int]float64
	taken *atomic.Int64 // counts the samples the listener took, when set
}

func (e *fakeVoiceEngine) Transcribe(samples []float32) (string, error) {
	id, from, to := 0, -1, -1
	for _, v := range samples {
		if v != 0 {
			n := int(math.Round(float64(v) * 32768))
			id, to = n/328, n%328
			if from < 0 {
				from = to
			}
		}
	}
	secs, ok := e.timed[id]
	if !ok {
		return e.texts[id], nil
	}
	w := strings.Fields(e.texts[id])
	var out []string
	for i := range w {
		if mid := (float64(i) + 0.5) * secs * 10 / float64(len(w)); mid >= float64(from) && mid < float64(to+1) {
			out = append(out, w[i])
		}
	}
	return strings.Join(out, " "), nil
}
func (e *fakeVoiceEngine) Detector() (voiceVAD, error) { return &fakeVoiceVAD{taken: e.taken}, nil }
func (e *fakeVoiceEngine) Close()                      {}

type fakeVoiceVAD struct {
	loud, quiet int
	on          bool
	taken       *atomic.Int64
}

func (v *fakeVoiceVAD) Accept(samples []float32) {
	if v.taken != nil {
		v.taken.Add(int64(len(samples)))
	}
	for _, s := range samples {
		if s != 0 {
			v.loud, v.quiet = v.loud+1, 0
		} else {
			v.quiet, v.loud = v.quiet+1, 0
		}
		if v.loud >= voice.Rate/10 {
			v.on = true
		}
		if v.quiet >= voice.Rate*4/10 {
			v.on = false
		}
	}
}
func (v *fakeVoiceVAD) Speaking() bool { return v.on }
func (v *fakeVoiceVAD) Reset()         { v.loud, v.quiet, v.on = 0, 0, false }
func (v *fakeVoiceVAD) Close()         {}

type fakeMic struct {
	once sync.Once
	done chan struct{}
}

func (m *fakeMic) Stop()                 { m.once.Do(func() { close(m.done) }) }
func (m *fakeMic) Done() <-chan struct{} { return m.done }

// fakePCM is an utterance (0 = silence) of secs as PCM16.
func fakePCM(id int, secs float64) []byte {
	b := make([]byte, int(secs*voice.Rate)*2)
	v := int16(id * 328)
	for i := 0; i < len(b); i += 2 {
		b[i], b[i+1] = byte(v), byte(v>>8)
	}
	return b
}

// fakeTimedPCM is a timed utterance (fakeVoiceEngine) of secs as PCM16.
func fakeTimedPCM(id int, secs float64) []byte {
	b := make([]byte, int(secs*voice.Rate)*2)
	for i := 0; i < len(b); i += 2 {
		v := int16(id*328 + i/2/(voice.Rate/10))
		b[i], b[i+1] = byte(v), byte(v>>8)
	}
	return b
}

// "Orbit, pause" in the middle of other speech (dictating to another app): it runs once, shown as a command at the
// start of a stretch would be; the talk around it runs nothing.
func TestVoiceListenMidSpeech(t *testing.T) {
	oldOS, oldCap := goos, audioCapture
	goos = "windows"
	t.Cleanup(func() { goos, audioCapture = oldOS, oldCap })
	e := newEnv(t, nil)
	e.cfg.Update(func(c *config.Config) error {
		c.Voice = config.Voice{Enabled: true, Mic: "mic1", MicName: "Desk mic"}
		return nil
	})
	pcm := append(fakePCM(0, 1), fakeTimedPCM(1, 8.4)...)
	pcm = append(pcm, fakePCM(0, 1.5)...)
	eng := &fakeVoiceEngine{texts: map[int]string{1: "so I think we should ship it on Friday, Orbit, pause, and then tell the team about it and the plan"},
		timed: map[int]float64{1: 8.4}, taken: new(atomic.Int64)}
	fed := make(chan struct{})
	audioCapture = func(id string, on func([]byte)) (audio.Stream, error) {
		st := &fakeMic{done: make(chan struct{})}
		go func() {
			defer close(fed)
			for i := 0; i < len(pcm); i += 320 {
				on(slices.Clone(pcm[i:min(i+320, len(pcm))]))
				// as live sound: a listener that is behind doesn't look for commands in the middle
				for end := time.Now().Add(10 * time.Second); eng.taken.Load() < int64(min(i+320, len(pcm))/2) && time.Now().Before(end); {
					time.Sleep(50 * time.Microsecond)
				}
			}
		}()
		return st, nil
	}
	v := e.srv.voice()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); v.listenOnce(ctx, eng) }()
	<-fed
	for end := time.Now().Add(3 * time.Second); len(v.status().Recent) == 0 && time.Now().Before(end); { // the listener catches up
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // and acts only once
	cancel()
	<-done
	var heard []string
	for _, h := range slices.Backward(v.status().Recent) {
		heard = append(heard, h.Heard+" = "+h.Intent+": "+h.Result)
	}
	if want := []string{"Orbit pause = pause: Paused"}; !slices.Equal(heard, want) {
		t.Fatalf("heard %q, want %q", heard, want)
	}
	e.exec.mu.Lock()
	defer e.exec.mu.Unlock()
	if n := len(slices.DeleteFunc(slices.Clone(e.exec.calls), func(c string) bool { return !strings.HasPrefix(c, "pause_media/") })); n != 1 {
		t.Fatalf("paused %d times: %v", n, e.exec.calls)
	}
}

func TestVoiceListen(t *testing.T) {
	oldOS, oldCap := goos, audioCapture
	goos = "windows"
	t.Cleanup(func() { goos, audioCapture = oldOS, oldCap })
	e := newEnv(t, nil)
	e.cfg.Update(func(c *config.Config) error {
		c.Voice = config.Voice{Enabled: true, Mic: "mic1", MicName: "Desk mic"}
		return nil
	})
	var pcm []byte
	for _, u := range []struct {
		id   int
		secs float64
	}{{0, 1}, {1, 1.2}, {0, 1}, {2, 3}, {0, 1}, {3, 1.5}, {0, 1}, {4, 0.5}, {0, 1}, {5, 1}, {0, 1}} {
		pcm = append(pcm, fakePCM(u.id, u.secs)...)
	}
	eng := &fakeVoiceEngine{texts: map[int]string{1: "Orbit, pause.", 2: "so the satellite is in orbit now", 3: "Hi orbit open steam",
		4: "orrbit", 5: "volume up"}}
	fed := make(chan struct{})
	audioCapture = func(id string, on func([]byte)) (audio.Stream, error) {
		if id != "mic1" {
			t.Errorf("listening on %q", id)
		}
		st := &fakeMic{done: make(chan struct{})}
		go func() {
			defer close(fed)
			for i := 0; i < len(pcm); i += 320 { // 10 ms packets, faster than real time
				on(slices.Clone(pcm[i:min(i+320, len(pcm))]))
				if i%640 == 0 { // far below the capture queue's size: nothing is dropped
					time.Sleep(time.Millisecond)
				}
			}
		}()
		return st, nil
	}
	v := e.srv.voice()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); v.listenOnce(ctx, eng) }()
	<-fed
	deadline := time.Now().Add(5 * time.Second)
	for len(v.status().Recent) < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	st := v.status()
	var heard []string
	for _, h := range slices.Backward(st.Recent) {
		heard = append(heard, h.Heard+" = "+h.Intent)
	}
	want := []string{"Orbit pause = pause", "Orbit open steam = act|self1|custom:steam", "Orbit volume up = volume_up"}
	if !slices.Equal(heard, want) {
		t.Fatalf("heard %q, want %q", heard, want)
	}
}

func TestVoiceCustomAPI(t *testing.T) {
	e := newEnv(t, nil)
	if w := e.req("PUT", "/api/voice", local, testKey, `{"custom":[{"phrase":"  Game   time ","target":"act|self1|custom:steam"}]}`); w.Code != 200 {
		t.Fatalf("PUT custom: %d %s", w.Code, w.Body)
	}
	if c := e.cfg.Get().Voice.Custom; len(c) != 1 || c[0].Phrase != "Game time" || c[0].Label != "Open Steam" {
		t.Fatalf("saved %+v", c)
	}
	if w := e.req("PUT", "/api/voice", local, testKey, `{"custom":[{"phrase":"x","target":"act|self1|shutdown"}]}`); w.Code != 400 {
		t.Fatalf("shutdown target: %d", w.Code)
	}
	if w := e.req("GET", "/api/voice", local, testKey, ""); !strings.Contains(w.Body.String(), `"targets":[`) ||
		!strings.Contains(w.Body.String(), `"Open Steam"`) {
		t.Fatalf("GET targets: %s", w.Body)
	}
}
