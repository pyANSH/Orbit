// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// meetEnv is a server with voice and asking Claude on, a fake light model, a fake heavy one, a fake capture of what
// the PC plays, and the island's pill.
type meetEnv struct {
	*claudeEnv
	eng   *fakeVoiceEngine
	heavy *fakeHeavy

	mu         sync.Mutex
	heavyThere bool
	sound      func(on func([]byte)) // plays the PC's sound (nil: nothing plays)
	soundErr   error
	loops      int // captures of the PC's sound started
	pill       *platform.IslandMini
}

// fakeHeavy is the heavy model: it reads what the light one does, marked, or own's texts when set; each reading takes
// delay.
type fakeHeavy struct {
	*fakeVoiceEngine
	mu     sync.Mutex
	own    *fakeVoiceEngine
	delay  time.Duration
	loads  int
	ids    []string // the models loaded, in order
	closed int
	reads  int
}

func (h *fakeHeavy) Transcribe(s []float32) (string, error) {
	h.mu.Lock()
	h.reads++
	own, delay := h.own, h.delay
	h.mu.Unlock()
	time.Sleep(delay)
	if own != nil {
		return own.Transcribe(s)
	}
	t, err := h.fakeVoiceEngine.Transcribe(s)
	if t != "" {
		t = "heavy: " + t
	}
	return t, err
}

func (h *fakeHeavy) Close() { h.mu.Lock(); h.closed++; h.mu.Unlock() }

func (h *fakeHeavy) readings() int { h.mu.Lock(); defer h.mu.Unlock(); return h.reads }

func (h *fakeHeavy) counts() (loads, closed int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.loads, h.closed
}

func newMeetEnv(t *testing.T, texts map[int]string) *meetEnv {
	me := &meetEnv{claudeEnv: newClaudeEnv(t), eng: &fakeVoiceEngine{texts: texts}}
	me.heavy = &fakeHeavy{fakeVoiceEngine: me.eng}
	oldSup, oldLoad, oldLoop, oldOut, oldHeavy, oldHeavyIn, oldInstall, oldMini, oldTick :=
		meetSupported, voiceLoad, meetLoopback, meetHasOutput, heavyLoad, heavyInstalled, heavyInstall, islandMiniSet, meetTick
	oldQuiet, oldLongest, oldHeavySup, oldWait, oldHot := voice.MeetQuiet, voice.MeetLongest, heavySupported, heavyWait, hotkeyNow
	t.Cleanup(func() {
		me.v.meetStop("test over")
		me.v.meet.notes.Wait() // a recorded meeting's notes
		meetSupported, voiceLoad, meetLoopback, meetHasOutput, heavyLoad, heavyInstalled, heavyInstall, islandMiniSet, meetTick =
			oldSup, oldLoad, oldLoop, oldOut, oldHeavy, oldHeavyIn, oldInstall, oldMini, oldTick
		voice.MeetQuiet, voice.MeetLongest, heavySupported, heavyWait, hotkeyNow = oldQuiet, oldLongest, oldHeavySup, oldWait, oldHot
		meetPrepOn = true
	})
	meetSupported, heavySupported = func() bool { return true }, func() bool { return true }
	meetPrepOn = false // the session's silent first turn: TestMeetSession
	voiceLoad = func() (voiceEngine, error) { return me.eng, nil }
	meetHasOutput = func() bool { return true }
	meetLoopback = func(on func([]byte)) (audio.Stream, error) {
		me.mu.Lock()
		defer me.mu.Unlock()
		me.loops++
		if me.soundErr != nil {
			return nil, me.soundErr
		}
		st := &fakeMic{done: make(chan struct{})}
		if me.sound != nil {
			go me.sound(func(b []byte) {
				select {
				case <-st.done:
				default:
					on(b)
				}
			})
		}
		return st, nil
	}
	heavyLoad = func(id string) (heavyReader, error) {
		me.heavy.mu.Lock()
		me.heavy.ids = append(me.heavy.ids, id)
		me.heavy.loads++
		me.heavy.mu.Unlock()
		return me.heavy, nil
	}
	heavyInstalled = func(string) bool { me.mu.Lock(); defer me.mu.Unlock(); return me.heavyThere }
	islandMiniSet = func(m *platform.IslandMini) { me.mu.Lock(); me.pill = m; me.mu.Unlock() }
	return me
}

func (me *meetEnv) island() *platform.IslandMini {
	me.mu.Lock()
	defer me.mu.Unlock()
	return me.pill
}

func (me *meetEnv) set(f func()) { me.mu.Lock(); f(); me.mu.Unlock() }

func (me *meetEnv) captures() int {
	me.mu.Lock()
	defer me.mu.Unlock()
	return me.loops
}

func (me *meetEnv) lines() []string {
	r := me.v.meetNow()
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, l := range r.t.Lines() {
		out = append(out, l.Who+": "+l.Text)
	}
	return out
}

// meetWait is claudeWait with more time: the PC's sound plays at real speed.
func meetWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	for !ok() {
		if !time.Now().Before(end) {
			t.Fatalf("waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// pcm48 is fakePCM as the PC's sound: 48 kHz stereo (each sample three frames, both channels).
func pcm48(id int, secs float64) []byte {
	mono := fakePCM(id, secs)
	out := make([]byte, 0, len(mono)*6)
	for i := 0; i+1 < len(mono); i += 2 {
		for range 6 {
			out = append(out, mono[i], mono[i+1])
		}
	}
	return out
}

// playPaced plays pcm as the PC's sound at real speed, in 10 ms packets.
func playPaced(pcm []byte) func(on func([]byte)) {
	return func(on func([]byte)) {
		const pkt = 48000 * 4 / 100
		start := time.Now()
		for i := 0; i < len(pcm); i += pkt {
			on(slices.Clone(pcm[i:min(i+pkt, len(pcm))]))
			time.Sleep(time.Until(start.Add(time.Duration(i/pkt+1) * 10 * time.Millisecond)))
		}
	}
}

// micFeed runs the listener on a fake microphone that plays pcm (faster than real time) until until.
func (me *meetEnv) micFeed(t *testing.T, pcm []byte, until func() bool) {
	oldCap := audioCapture
	defer func() { audioCapture = oldCap }()
	fed := make(chan struct{})
	audioCapture = func(id string, on func([]byte)) (audio.Stream, error) {
		st := &fakeMic{done: make(chan struct{})}
		go func() {
			defer close(fed)
			for i := 0; i < len(pcm); i += 320 {
				on(slices.Clone(pcm[i:min(i+320, len(pcm))]))
				if i%640 == 0 {
					time.Sleep(time.Millisecond)
				}
			}
		}()
		return st, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); me.v.listenOnce(ctx, me.eng) }()
	<-fed
	meetWait(t, "the microphone heard", until)
	cancel()
	<-done
}

// Starting and stopping through the API (this PC only): the errors, the island's steady pill and cards, the model
// shared with the listener, the PC's sound or the microphone alone.
func TestVoiceMeetingAPI(t *testing.T) {
	me := newMeetEnv(t, nil)
	for _, p := range []string{"/api/voice/meeting", "/api/voice/meeting/answer", "/api/voice/heavy/install"} {
		if w := me.req("POST", p, tsPeer, testKey, `{"on":true}`); w.Code != 403 {
			t.Fatalf("%s from another PC: %d", p, w.Code)
		}
	}
	if w := me.req("POST", "/api/voice/meeting", local, testKey, `{}`); w.Code != 400 {
		t.Fatalf("no on: %d", w.Code)
	}
	meetSupported = func() bool { return false }
	if w := me.req("POST", "/api/voice/meeting", local, testKey, `{"on":true}`); w.Code != 400 || errorOf(t, w) != errMeetWindows.Error() {
		t.Fatalf("off Windows: %d", w.Code)
	}
	if w := me.req("POST", "/api/voice/meeting/answer", local, testKey, ""); w.Code != 400 {
		t.Fatalf("answer off Windows: %d", w.Code)
	}
	if w := me.req("GET", "/api/voice", local, testKey, ""); !strings.Contains(w.Body.String(), `"meeting":{"supported":false,"auto":true,"hotkey":true,"hotkeyName":"","on":false,`) {
		t.Fatalf("GET off Windows: %s", w.Body)
	}
	meetSupported = func() bool { return true }
	me.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = false; return nil })
	if w := me.req("POST", "/api/voice/meeting", local, testKey, `{"on":true}`); w.Code != 409 || errorOf(t, w) != "Turn on voice commands first" {
		t.Fatalf("voice off: %d", w.Code)
	}
	me.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = true; return nil })

	if w := me.req("POST", "/api/voice/meeting/answer", local, testKey, ""); w.Code != 409 || errorOf(t, w) != "Start a meeting first" {
		t.Fatalf("answer without a meeting: %d", w.Code)
	}
	if c, ok := me.card(voiceCardID); !ok || c.Text != "Start a meeting first" || c.Accent != "bad" {
		t.Fatalf("card %+v", c)
	}
	if me.island() != nil {
		t.Fatal("a pill before the meeting")
	}
	w := me.req("POST", "/api/voice/meeting", local, testKey, `{"on":true}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"on":true,"reading":"light"`) {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	if c, ok := me.card(voiceCardID); !ok || c.Text != "Meeting: listening" {
		t.Fatalf("card %+v", c)
	}
	if p := me.island(); p == nil || !p.Steady || p.Text != "Meeting" {
		t.Fatalf("pill %+v", p)
	}
	meetWait(t, "the PC's sound", func() bool { return me.v.meetView().Sound })
	if w := me.req("POST", "/api/voice/meeting/answer", local, testKey, ""); w.Code != 409 || errorOf(t, w) != "Nothing was heard yet" {
		t.Fatalf("answer before anything was said: %d", w.Code)
	}
	if w := me.req("POST", "/api/voice/meeting", local, testKey, `{"on":true}`); w.Code != 200 || me.captures() != 1 {
		t.Fatalf("start again: %d, %d captures", w.Code, me.captures())
	}
	if w := me.req("POST", "/api/voice/meeting", local, testKey, `{"on":false}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"on":false`) {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	if c, ok := me.card(voiceCardID); !ok || c.Text != "Meeting ended" {
		t.Fatalf("card %+v", c)
	}
	if me.island() != nil || me.v.engine != nil {
		t.Fatal("the pill or the model stayed")
	}

	// "Ask Claude" off: the card says where to turn it on
	me.cfg.Update(func(c *config.Config) error { c.Voice.Claude.Enabled = false; return nil })
	if err := me.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	if w := me.req("POST", "/api/voice/meeting/answer", local, testKey, ""); w.Code != 409 {
		t.Fatalf("answer with asking off: %d", w.Code)
	}
	if c, _ := me.card(voiceCardID); c.Text != "Turn on “Ask Claude” in Settings" {
		t.Fatalf("card %+v", c)
	}
	// the PC's sound can't be captured: the microphone alone
	me.v.meetStop("")
	me.set(func() { me.soundErr = errors.New("no device") })
	me.v.meetStart()
	meetWait(t, "a capture tried", func() bool { return me.captures() == 3 })
	time.Sleep(50 * time.Millisecond)
	if mv := me.v.meetView(); !mv.On || mv.Sound {
		t.Fatalf("view %+v", mv)
	}
	// stopping by voice when none is on
	me.v.meetStop("")
	if res, _ := me.srv.voiceRun(voice.MeetingOff); res != "No meeting is on" {
		t.Fatalf("stop by voice: %q", res)
	}
}

// The whole way: the microphone (through the listener, which still runs commands) and the PC's sound make the
// transcript, Me and Them in the order said, commands left out; "answer that" sends it to the meeting's session with
// the ask and shows the answer silently for its reading time; the next answer in the same session sends only what's new; a
// question for Claude during the meeting goes to the same session with the new lines.
func TestVoiceMeetingListen(t *testing.T) {
	me := newMeetEnv(t, map[int]string{1: "I can take that one.", 2: "Orbit, volume up", 3: "Can you take the release?"})
	answerMin, answerMax = time.Second, time.Second // an answer's reading time (a meeting's too): long enough to look at it
	me.set(func() { me.sound = playPaced(pcm48(3, 1.5)) })
	if err := me.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	var pcm []byte
	for _, u := range []struct {
		id   int
		secs float64
	}{{0, 1}, {2, 1}, {0, 2}, {1, 1.5}, {0, 1}} {
		pcm = append(pcm, fakePCM(u.id, u.secs)...)
	}
	me.micFeed(t, pcm, func() bool { return len(me.v.status().Recent) > 0 && len(me.lines()) >= 2 })
	want := []string{"Them: Can you take the release?", "Me: I can take that one."}
	if got := me.lines(); !slices.Equal(got, want) {
		t.Fatalf("lines %q, want %q", got, want)
	}
	if r := me.v.status().Recent; len(r) != 1 || r[0].Intent != voice.VolumeUp {
		t.Fatalf("recent %+v", r)
	}

	if w := me.req("POST", "/api/voice/meeting/answer", local, testKey, ""); w.Code != 202 {
		t.Fatalf("answer: %d", w.Code)
	}
	meetWait(t, "the answer", func() bool { c, _ := me.card(claudeCardID); return c.Text == "Four." })
	q := me.conv(0).questions()
	if len(q) != 1 || q[0] != meetNewLines+"\n\n"+strings.Join(want, "\n")+"\n\n"+meetAnswerAsk {
		t.Fatalf("asked %q", q)
	}
	time.Sleep(200 * time.Millisecond)
	if c, ok := me.card(claudeCardID); !ok || c.Text != "Four." || len(me.speech.spoken()) != 0 {
		t.Fatalf("card %+v, spoken %q", c, me.speech.spoken())
	}
	for _, h := range me.v.status().Recent {
		if strings.Contains(h.Heard+h.Result, "take") {
			t.Fatalf("the meeting's words in the recent list: %+v", h)
		}
	}

	me.v.meetAnswer()
	meetWait(t, "the next answer", func() bool { return len(me.conv(0).questions()) == 2 })
	if q := me.conv(0).questions()[1]; q != meetNoLines+"\n\n"+meetAnswerAsk {
		t.Fatalf("asked %q", q)
	}
	meetWait(t, "the answer ends", func() bool { return !me.v.claudeBusy() })
	r := me.v.meetNow()
	r.mu.Lock()
	at := r.pos() + 10*voice.Rate // after what the microphone fed (faster than real time)
	r.t.Add(voice.Them, at, at+voice.Rate, "Friday works for us.")
	r.mu.Unlock()
	me.v.claudeAsk("when is the release?")
	meetWait(t, "the question", func() bool { return len(me.conv(0).questions()) == 3 })
	if q := me.conv(0).questions()[2]; q != meetNewLines+"\n\nThem: Friday works for us.\n\nMy question: when is the release?" {
		t.Fatalf("asked %q", q)
	}
	meetWait(t, "the answer ends", func() bool { return !me.v.claudeBusy() })
	if s := me.speech.spoken(); len(s) != 0 {
		t.Fatalf("spoken %q", s)
	}
	// a new session gets the meeting's recent lines with its first question
	if p := r.prompt(&fakeClaude{}, "", "who is Them?"); !strings.HasPrefix(p, meetNewLines+"\n\n"+want[0]+"\n") ||
		!strings.HasSuffix(p, "Them: Friday works for us.\n\nMy question: who is Them?") {
		t.Fatalf("prompt %q", p)
	}
	me.v.meetStop("")
	if r.t.Lines() != nil {
		t.Fatal("the transcript stayed after the meeting")
	}
	// The meeting's words (other people's) went to a conversation without the web; the next plain question gets one
	// with the web again, never the meeting's.
	me.v.claudeAsk("what's two and two?")
	meetWait(t, "a plain question", func() bool { me.claudeEnv.mu.Lock(); defer me.claudeEnv.mu.Unlock(); return len(me.convs) == 2 })
	meetWait(t, "the answer ends", func() bool { return !me.v.claudeBusy() })
	me.claudeEnv.mu.Lock()
	opts := slices.Clone(me.opts)
	me.claudeEnv.mu.Unlock()
	if !opts[0].NoWeb || opts[1].NoWeb || me.conv(0).Alive() {
		t.Fatalf("meeting conversation NoWeb %v (alive %v), plain one NoWeb %v", opts[0].NoWeb, me.conv(0).Alive(), opts[1].NoWeb)
	}
}

// A meeting stops by itself after a while with no speech, and after the longest it may last; the island says so.
func TestVoiceMeetingAutoStop(t *testing.T) {
	me := newMeetEnv(t, nil)
	meetTick = 10 * time.Millisecond
	voice.MeetQuiet = voice.Rate / 5
	me.v.meetStart()
	// meetStop (on a goroutine of its own) shows the card last: wait for it, not for meetOn
	meetWait(t, "the quiet stop", func() bool {
		c, _ := me.card(voiceCardID)
		return c.Text == "Meeting ended: no one spoke for 10 minutes"
	})
	if me.v.meetOn() || me.island() != nil {
		t.Fatal("still on after the quiet stop")
	}
	voice.MeetQuiet, voice.MeetLongest = voice.Rate*60, voice.Rate/5
	me.v.meetStart()
	meetWait(t, "the longest", func() bool { c, _ := me.card(voiceCardID); return c.Text == "Meeting ended after 3 hours" })
	if me.v.meetOn() {
		t.Fatal("still on after the longest")
	}
}

// The PC's sound, 48 kHz stereo PCM16, becomes 16 kHz mono: each sample the mean of three frames of both channels;
// at most meetSoundKeep is queued; silence fills what wasn't captured.
func TestVoiceMeetingSound(t *testing.T) {
	var q meetSound
	frame := func(l, r int16) []byte { return []byte{byte(l), byte(uint16(l) >> 8), byte(r), byte(uint16(r) >> 8)} }
	var pcm []byte
	for range 3 {
		pcm = append(pcm, frame(1000, 2000)...)
	}
	for range 3 {
		pcm = append(pcm, frame(-3000, -3000)...)
	}
	q.push(pcm[:8], false) // a sample's frames in two packets
	q.push(pcm[8:], true)
	got, played := q.take(3)
	if want := []float32{1500.0 / 32768, -3000.0 / 32768, 0}; !slices.Equal(got, want) || !played {
		t.Fatalf("took %v %v, want %v", got, played, want)
	}
	if _, played := q.take(1); played {
		t.Fatal("played twice")
	}
	q.push(make([]byte, (meetSoundKeep+10)*12), false)
	if len(q.buf) != meetSoundKeep {
		t.Fatalf("kept %d", len(q.buf))
	}
}
