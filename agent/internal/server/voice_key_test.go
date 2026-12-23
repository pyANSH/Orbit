// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// keyRig is the launcher shortcut's voice (PROTOCOL 49.20) and Claude's quick calls with everything around them
// faked: Dictation's rig (the speech model, the microphone, the log), the launcher window, and Claude Code, which
// answers each quick call with reply(input).
type keyRig struct {
	*dictRig
	cmu    sync.Mutex
	hidden int
	opts   []claudecode.Options
	asked  []string
	reply  func(input string) (string, error)
	block  chan struct{} // non-nil: Claude answers only once this closes (or its call ends)
	ran    chan struct{}
}

// Utterances of the fake speech model.
const (
	saidVolume = 11 // a command Orbit is sure of
	saidLouder = 12 // one it doesn't know
	saidPause  = 13 // "Orbit, pause." after the shortcut
	saidCanb   = 14 // a question
	saidLock   = 15 // a command that can hurt
)

func newKeyRig(t *testing.T) *keyRig {
	r := &keyRig{dictRig: newDictRig(t), ran: make(chan struct{}, 16)}
	for id, text := range map[int]string{saidVolume: "Volume up.", saidLouder: "Make it a bit louder, please.",
		saidPause: "Orbit, pause.", saidCanb: "What's the capital of Australia?", saidLock: "Shut the desk away for now."} {
		r.eng.texts[id] = text
	}
	oldHide, oldLauncher, oldFind, oldStart, oldDir, oldWait, oldWatch := hideLauncher, keyLauncher, claudeFind, claudeStart,
		claudeDir, fallbackWait, keyWatchdog
	t.Cleanup(func() {
		hideLauncher, keyLauncher, claudeFind, claudeStart, claudeDir, fallbackWait, keyWatchdog = oldHide, oldLauncher, oldFind,
			oldStart, oldDir, oldWait, oldWatch
	})
	hideLauncher = func() { r.cmu.Lock(); r.hidden++; r.cmu.Unlock() }
	keyLauncher = func(*Server) bool { return true }
	cdir, home := t.TempDir(), t.TempDir()
	claudeDir = func() string { return cdir }
	claudeFind = func() (string, error) { return `C:\claude.exe`, nil }
	claudeStart = func(o claudecode.Options) (claudeConv, error) {
		r.cmu.Lock()
		r.opts = append(r.opts, o)
		r.cmu.Unlock()
		return &quickClaude{r: r}, nil
	}
	r.reply = func(string) (string, error) { return "NONE", nil }
	r.e.cfg.Update(func(c *config.Config) error {
		c.Voice.Launcher, c.Voice.Fallback.On = config.LauncherVoice, true
		c.Voice.Claude = config.VoiceClaude{Dir: home}
		return nil
	})
	return r
}

// quickClaude is one Claude Code process of a quick call.
type quickClaude struct{ r *keyRig }

func (q *quickClaude) Ask(ctx context.Context, input string, on func(claudecode.Line)) (claudecode.ResultInfo, error) {
	r := q.r
	r.cmu.Lock()
	r.asked = append(r.asked, input)
	block, reply := r.block, r.reply
	r.cmu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return claudecode.ResultInfo{}, ctx.Err()
		}
	}
	text, err := reply(input)
	if err != nil {
		return claudecode.ResultInfo{}, err
	}
	on(claudecode.Line{Kind: claudecode.Text, Text: text})
	return claudecode.ResultInfo{Text: text, Subtype: "success"}, nil
}
func (q *quickClaude) Alive() bool       { return true }
func (q *quickClaude) Close()            {}
func (q *quickClaude) SessionID() string { return "" }

// idOf is the id the call offered for label (as Claude reads it in the list).
func idOf(input, label string) string {
	m := regexp.MustCompile(`(?m)^(c\d+): ` + regexp.QuoteMeta(label) + `$`).FindStringSubmatch(input)
	if m == nil {
		return "c999"
	}
	return m[1]
}

// press is a press of the launcher's shortcut that LauncherHotkey left to the launcher; true: voice took it.
func (r *keyRig) press() bool { return r.e.srv.LauncherVoice() }

// sentence says utterance id after a press and waits for it to be acted on.
func (r *keyRig) sentence(id int) {
	r.t.Helper()
	if r.press() {
		r.t.Fatal("the press was taken as a second one")
	}
	run := r.run()
	r.opened()
	r.speak(id, 1.2)
	r.speak(0, 1)
	r.over(run)
}

// run is the listening going on.
func (r *keyRig) run() *keyRun {
	r.t.Helper()
	r.v.key.mu.Lock()
	defer r.v.key.mu.Unlock()
	if r.v.key.run == nil {
		r.t.Fatal("not listening")
	}
	return r.v.key.run
}

// over waits for run to be over: listened, and acted on.
func (r *keyRig) over(run *keyRun) {
	r.t.Helper()
	select {
	case <-run.done:
	case <-time.After(3 * time.Second):
		r.t.Fatal("still listening or acting")
	}
}

func (r *keyRig) cardOf(id string) *platform.IslandCard {
	for _, c := range r.e.srv.Cards() {
		if c.ID == id {
			return &c
		}
	}
	return nil
}

func (r *keyRig) calls() []string { return r.e.exec.got() }

func (r *keyRig) claudeCalls() int {
	r.cmu.Lock()
	defer r.cmu.Unlock()
	return len(r.asked)
}

func (r *keyRig) hides() int {
	r.cmu.Lock()
	defer r.cmu.Unlock()
	return r.hidden
}

// A command Orbit is sure of runs at once, from voice with voice commands off (the microphone opened for the
// sentence only): Claude isn't asked, the launcher hides, the result shows.
func TestKeyOwnCommand(t *testing.T) {
	r := newKeyRig(t)
	r.sentence(saidVolume)
	if got := r.calls(); !slices.Contains(got, "volume_up/0") {
		t.Fatalf("ran %v", got)
	}
	if n := r.claudeCalls(); n != 0 {
		t.Fatalf("Claude was asked %d times", n)
	}
	if r.hides() != 1 {
		t.Fatalf("hidden %d times", r.hides())
	}
	if c := r.cardOf(voiceCardID); c == nil || c.Text != "Volume up" || c.Until.IsZero() {
		t.Fatalf("card %+v", c)
	}
	r.mu.Lock()
	open := r.mic != nil
	r.mu.Unlock()
	if open {
		t.Fatal("the microphone stayed open")
	}
	// "Orbit, …" said after the shortcut is the same
	r.sentence(saidPause)
	if got := r.calls(); !slices.Contains(got, "pause_media/0") {
		t.Fatalf("ran %v", got)
	}
}

// A second press while listening ends it: the launcher hides, nothing runs, nothing stays on the island; the next
// press listens again.
func TestKeySecondPress(t *testing.T) {
	r := newKeyRig(t)
	if r.press() {
		t.Fatal("first press taken")
	}
	run := r.run()
	r.opened()
	r.speak(saidVolume, 0.5)
	if !r.press() {
		t.Fatal("the second press wasn't voice's")
	}
	r.over(run)
	if r.hides() != 1 || len(r.calls()) != 0 {
		t.Fatalf("hidden %d, ran %v", r.hides(), r.calls())
	}
	if c := r.cardOf(voiceCardID); c != nil {
		t.Fatalf("left on the island: %+v", c)
	}
	r.sentence(saidVolume)
	if !slices.Contains(r.calls(), "volume_up/0") {
		t.Fatalf("ran %v", r.calls())
	}
	// with the launcher up (the search box), a press closes it as always and listens to nothing
	r.e.req("POST", "/api/voice/key/now", local, testKey, `{"op":"shown"}`)
	if r.press() {
		t.Fatal("taken")
	}
	r.v.key.mu.Lock()
	listening := r.v.key.run != nil
	r.v.key.mu.Unlock()
	if listening {
		t.Fatal("listening behind a closing launcher")
	}
}

// Typing in the launcher turns it into the search box: listening ends, nothing stays, the launcher doesn't hide.
// The launcher closing (Esc, a click elsewhere) ends it too; a stale run id changes nothing.
func TestKeyTypedAndClosed(t *testing.T) {
	r := newKeyRig(t)
	for _, op := range []string{"typed", "cancel"} {
		r.press()
		r.opened()
		r.speak(saidVolume, 0.5)
		w := r.e.req("GET", "/api/voice/key/now", local, testKey, "")
		var now keyNow
		json.Unmarshal(w.Body.Bytes(), &now)
		if w.Code != 200 || !now.Listening || now.Run == 0 || !now.Can {
			t.Fatalf("now: %d %s", w.Code, w.Body)
		}
		r.e.req("POST", "/api/voice/key/now", local, testKey, fmt.Sprintf(`{"op":%q,"run":%d}`, op, now.Run+1))
		if r.e.srv.keyNowView().Run != now.Run {
			t.Fatalf("%s: another run's id ended it", op)
		}
		run := r.run()
		r.e.req("POST", "/api/voice/key/now", local, testKey, fmt.Sprintf(`{"op":%q,"run":%d}`, op, now.Run))
		r.over(run)
		if r.hides() != 0 || len(r.calls()) != 0 || r.cardOf(voiceCardID) != nil {
			t.Fatalf("%s: hidden %d, ran %v, card %+v", op, r.hides(), r.calls(), r.cardOf(voiceCardID))
		}
	}
	if w := r.e.req("POST", "/api/voice/key/now", tsPeer, testKey, `{"op":"listen"}`); w.Code != 403 {
		t.Fatalf("from another device: %d", w.Code)
	}
}

// Nothing said: it ends by itself after keyQuiet of audio with "Didn't catch that" (which goes by itself); the
// microphone button starts the same listening.
func TestKeyNothingAndButton(t *testing.T) {
	r := newKeyRig(t)
	if w := r.e.req("POST", "/api/voice/key/now", local, testKey, `{"op":"listen"}`); w.Code != 200 {
		t.Fatalf("listen: %d %s", w.Code, w.Body)
	}
	run := r.run()
	r.opened()
	r.speak(0, float64(keyQuiet)/voice.Rate+0.2)
	r.over(run)
	if c := r.cardOf(voiceCardID); c == nil || c.Text != dictNothing || c.Until.IsZero() || c.Until.After(time.Now().Add(5*time.Second)) {
		t.Fatalf("card %+v", c)
	}
	if r.hides() != 1 {
		t.Fatalf("hidden %d", r.hides())
	}
	// without a microphone chosen it says so and doesn't listen
	r.e.cfg.Update(func(c *config.Config) error { c.Voice.Mic = ""; return nil })
	if w := r.e.req("POST", "/api/voice/key/now", local, testKey, `{"op":"listen"}`); w.Code != 409 {
		t.Fatalf("listen without a microphone: %d", w.Code)
	}
}

// The audio stopping (the watchdog) ends it with what was there: nothing.
func TestKeyWatchdog(t *testing.T) {
	r := newKeyRig(t)
	keyWatchdog = 50 * time.Millisecond
	r.press()
	run := r.run()
	r.opened()
	r.over(run)
	if c := r.cardOf(voiceCardID); c == nil || c.Text != dictNothing {
		t.Fatalf("card %+v", c)
	}
}

// With voice commands on, the listener's audio is taken (no second microphone) and the listener acts on none of it;
// afterwards "Orbit, pause" said to the listener runs again.
func TestKeyWithListener(t *testing.T) {
	r := newKeyRig(t)
	r.e.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = true; return nil })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.v.listenOnce(ctx, r.eng) }()
	defer func() { cancel(); <-done }()
	r.opened()
	for deadline := time.Now().Add(2 * time.Second); !r.v.status().Listening; {
		if time.Now().After(deadline) {
			t.Fatal("not listening")
		}
		time.Sleep(time.Millisecond)
	}
	r.press()
	run := r.run()
	for deadline := time.Now().Add(2 * time.Second); r.v.dictTapped() == nil; {
		if time.Now().After(deadline) {
			t.Fatal("the listener's audio isn't taken")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-r.opens:
		t.Fatal("the microphone was opened twice")
	default:
	}
	r.speak(saidPause, 1.2)
	r.speak(0, 1)
	r.over(run)
	if got := r.calls(); len(got) != 1 || got[0] != "pause_media/0" {
		t.Fatalf("ran %v", got) // once: by the shortcut's sentence, not by the listener too
	}
	r.speak(saidPause, 1.2)
	r.speak(0, 1)
	for deadline := time.Now().Add(2 * time.Second); len(r.calls()) < 2; {
		if time.Now().After(deadline) {
			t.Fatal("the listener didn't act afterwards")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Settings: GET and PUT /api/voice/key, local only; voice needs a microphone and starts the model's download.
func TestKeyAPI(t *testing.T) {
	r := newKeyRig(t)
	e := r.e
	if w := e.req("GET", "/api/voice/key", tsPeer, testKey, ""); w.Code != 403 {
		t.Fatalf("remote: %d", w.Code)
	}
	e.cfg.Update(func(c *config.Config) error {
		c.Voice.Launcher, c.Voice.Fallback = "", config.VoiceFallback{}
		return nil
	})
	w := e.req("GET", "/api/voice/key", local, testKey, "")
	var kv keyView
	json.Unmarshal(w.Body.Bytes(), &kv)
	if w.Code != 200 || !kv.Supported || kv.Launcher != "search" || kv.Fallback || kv.FastModel != "haiku" || !kv.Found {
		t.Fatalf("GET: %d %s", w.Code, w.Body)
	}
	for body, want := range map[string]int{`{"launcher":"mic"}`: 400, `{"fallbackModel":"a b"}`: 400, `{"meetModel":"x;rm"}`: 400,
		`{"meetSpeech":"nope"}`: 400, `{"launcher":"voice","fallback":true,"fallbackModel":"sonnet","meetModel":"fable","meetSpeech":"whisper-turbo"}`: 200} {
		if w := e.req("PUT", "/api/voice/key", local, testKey, body); w.Code != want {
			t.Fatalf("PUT %s: %d %s", body, w.Code, w.Body)
		}
	}
	c := e.cfg.Get().Voice
	if !c.LauncherListens() || !c.Fallback.On || c.FallbackModel() != "sonnet" || c.MeetModel() != "fable" || c.MeetSpeech() != "whisper-turbo" {
		t.Fatalf("saved %+v", c)
	}
	e.cfg.Update(func(c *config.Config) error { c.Voice.Mic, c.Voice.Launcher = "", ""; return nil })
	if w := e.req("PUT", "/api/voice/key", local, testKey, `{"launcher":"voice"}`); w.Code != 400 || errorOf(t, w) != dictNoMic {
		t.Fatalf("voice without a microphone: %d", w.Code)
	}
	// unsupported here (no launcher): refused
	keyLauncher = func(*Server) bool { return false }
	e.cfg.Update(func(c *config.Config) error { c.Voice.Mic = "mic1"; return nil })
	if w := e.req("PUT", "/api/voice/key", local, testKey, `{"launcher":"voice"}`); w.Code != 400 {
		t.Fatalf("voice without a launcher: %d", w.Code)
	}
	if r.press() || r.claudeCalls() != 0 {
		t.Fatal("a press listened without a launcher")
	}
}

// ---- Claude takes what Orbit doesn't know -----------------------------------------------------------------------

// What Orbit doesn't know goes to Claude once, read-only (a quick call: no tools, the fastest model by default), with
// the built-in commands and the launcher's best matches each under an id made up for the call; an offered id runs
// through the launcher's own path. The log has no words of the sentence.
func TestFallbackRunsOfferedID(t *testing.T) {
	r := newKeyRig(t)
	r.reply = func(in string) (string, error) { return "RUN " + idOf(in, "Volume up"), nil }
	r.sentence(saidLouder)
	if got := r.calls(); !slices.Contains(got, "volume_up/0") {
		t.Fatalf("ran %v", got)
	}
	r.cmu.Lock()
	o, in := r.opts[0], r.asked[0]
	r.cmu.Unlock()
	if !o.Quick || o.Model != config.ClaudeModelFast || len(o.AddDirs) != 0 || o.Resume != "" {
		t.Fatalf("options %+v", o)
	}
	args, err := claudecode.Args(o)
	if err != nil || !slices.Contains(args, "--safe-mode") || args[slices.Index(args, "--tools")+1] != "" {
		t.Fatalf("args %v %v", args, err)
	}
	if !strings.Contains(in, "<sentence>\nmake it a bit louder please\n</sentence>") || !strings.Contains(in, ": Pause music or video\n") ||
		!strings.Contains(in, ": Volume up Desk\n") {
		t.Fatalf("asked %q", in)
	}
	r.mu.Lock()
	logs := strings.Join(r.logs, "\n")
	r.mu.Unlock()
	for _, w := range []string{"louder", "bit", "please"} {
		if strings.Contains(strings.ToLower(logs), w) {
			t.Fatalf("the log has %q:\n%s", w, logs)
		}
	}
	if !strings.Contains(logs, "voice: a sentence went to Claude: a command in ") {
		t.Fatalf("log:\n%s", logs)
	}
	// its own model when one is chosen
	r.e.cfg.Update(func(c *config.Config) error { c.Voice.Fallback.Model = "sonnet"; return nil })
	r.sentence(saidLouder)
	r.cmu.Lock()
	defer r.cmu.Unlock()
	if r.opts[1].Model != "sonnet" {
		t.Fatalf("model %q", r.opts[1].Model)
	}
}

// A reply that isn't an offered id or an answer runs nothing: "Claude didn't understand that".
func TestFallbackDropsTheRest(t *testing.T) {
	r := newKeyRig(t)
	for _, reply := range []string{"RUN c999", `RUN C:\Windows\System32\cmd.exe`, "RUN notepad.exe && del /q *", "RUN volume_up",
		"Sure! I've turned it up for you.", "RUN c1\nRUN c2", "run c1", "RUN intent|volume_up"} {
		r.reply = func(string) (string, error) { return reply, nil }
		r.sentence(saidLouder)
		if got := r.calls(); len(got) != 0 {
			t.Fatalf("%q ran %v", reply, got)
		}
		if c := r.cardOf(voiceCardID); c == nil || c.Text != fallbackNotKnown {
			t.Fatalf("%q: card %+v", reply, c)
		}
	}
	r.reply = func(string) (string, error) { return "NONE", nil }
	r.sentence(saidLouder)
	if c := r.cardOf(voiceCardID); c == nil || c.Text != fallbackNothing || len(r.calls()) != 0 {
		t.Fatalf("NONE: card %+v, ran %v", c, r.calls())
	}
}

// A command that can hurt asks first: No (a tap, or "no" said) does nothing; Yes runs it, and it isn't learned. A
// press of the shortcut while it asks answers No.
func TestFallbackRiskyAsks(t *testing.T) {
	r := newKeyRig(t)
	oldOS := goos
	goos = "windows" // locking as TestVoiceRun does
	t.Cleanup(func() { goos = oldOS })
	r.reply = func(in string) (string, error) { return "RUN " + idOf(in, "Lock this PC"), nil }
	r.sentence(saidLock)
	c := r.cardOf(voiceAskCard)
	if c == nil || c.Title != "Lock this PC?" || len(c.Buttons) != 2 || c.Buttons[0].Label != "Yes" || c.Until.IsZero() {
		t.Fatalf("card %+v", c)
	}
	r.v.answer("no")
	time.Sleep(20 * time.Millisecond)
	if len(r.calls()) != 0 || r.v.asking() {
		t.Fatalf("no: ran %v", r.calls())
	}
	r.sentence(saidLock)
	r.v.answer("yes")
	for deadline := time.Now().Add(3 * time.Second); ; {
		if c := r.cardOf(voiceCardID); c != nil && c.Text == "Locking" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("yes: ran %v, card %+v", r.calls(), r.cardOf(voiceCardID))
		}
		time.Sleep(2 * time.Millisecond)
	}
	if cu := r.e.cfg.Get().Voice.Custom; len(cu) != 0 {
		t.Fatalf("learned %+v", cu)
	}
	r.sentence(saidLock)
	if !r.press() || r.v.asking() || r.cardOf(voiceAskCard) != nil {
		t.Fatal("the press didn't take the question away")
	}
	time.Sleep(20 * time.Millisecond)
	if c := r.cardOf(voiceCardID); c != nil && c.Text == "Locking" {
		t.Fatal("locked again")
	}
	// the one list
	for id, asks := range map[string]bool{"intent|lock": true, "intent|sleep": true, "intent|find_phone": true, "intent|volume_up": false,
		"intent|screen_off": false, "act|x|ring": true, "act|x|custom:steam": true, "act|x|mute": false, "act|x|shutdown": true,
		"scene|none": true} {
		if got := r.e.srv.fallbackAsks(id); got != asks {
			t.Errorf("%s asks first: %v", id, got)
		}
	}
}

// A question shows as Ask Claude's answers do: the answer card, the chat's record, the recent list; logged without
// words.
func TestFallbackAnswer(t *testing.T) {
	r := newKeyRig(t)
	r.reply = func(string) (string, error) { return "ANSWER Canberra is the capital of Australia.", nil }
	r.sentence(saidCanb)
	c := r.cardOf(claudeCardID)
	if c == nil || c.Text != "Canberra is the capital of Australia." {
		t.Fatalf("card %+v", c)
	}
	chat := r.v.chatView()
	b, _ := json.Marshal(chat)
	if !strings.Contains(string(b), "Canberra is the capital of Australia.") || !strings.Contains(string(b), "capital of australia") {
		t.Fatalf("chat %s", b)
	}
	if rec := r.v.status().Recent; len(rec) == 0 || rec[0].Intent != "claude" {
		t.Fatalf("recent %+v", rec)
	}
	r.mu.Lock()
	logs := strings.Join(r.logs, "\n")
	r.mu.Unlock()
	if strings.Contains(strings.ToLower(logs), "australia") || strings.Contains(logs, "Canberra") {
		t.Fatalf("the log has words:\n%s", logs)
	}
	r.v.claudeStop()
}

// "ASK": answering needs Ask Claude's (the web, notes): the sentence goes to its conversation; with Ask Claude off
// the island says so.
func TestFallbackHandsToAskClaude(t *testing.T) {
	r := newKeyRig(t)
	r.reply = func(string) (string, error) { return "ASK", nil }
	r.sentence(saidCanb)
	if c := r.cardOf(voiceCardID); c == nil || c.Text != fallbackAskOff {
		t.Fatalf("Ask Claude off: card %+v", c)
	}
	off := false
	r.e.cfg.Update(func(c *config.Config) error {
		c.Voice.Enabled, c.Voice.Claude.Enabled, c.Voice.Claude.Speak = true, true, &off
		return nil
	})
	r.sentence(saidCanb)
	for deadline := time.Now().Add(2 * time.Second); ; {
		r.cmu.Lock()
		n := len(r.opts)
		var last claudecode.Options
		if n > 0 {
			last = r.opts[n-1]
		}
		q := ""
		if len(r.asked) > 0 {
			q = r.asked[len(r.asked)-1]
		}
		r.cmu.Unlock()
		if n == 3 && !last.Quick && strings.Contains(q, "capital of australia") {
			if last.Model != config.ClaudeModelDefault {
				t.Fatalf("Ask Claude's model %q", last.Model)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not handed over: %d calls, %+v, %q", n, last, q)
		}
		time.Sleep(2 * time.Millisecond)
	}
	r.v.claudeShutdown()
	r.v.claude.answers.Wait()
}

// Too slow, failing, not installed: a plain message; the shortcut pressed while Claude thinks cancels the call and
// leaves nothing.
func TestFallbackSlowFailedCancelled(t *testing.T) {
	r := newKeyRig(t)
	fallbackWait = 200 * time.Millisecond
	r.block = make(chan struct{})
	r.sentence(saidLouder)
	if c := r.cardOf(voiceCardID); c == nil || c.Text != fallbackSlow || c.Accent != "bad" {
		t.Fatalf("slow: card %+v", c)
	}
	fallbackWait = 5 * time.Second
	r.press()
	run := r.run()
	r.opened()
	r.speak(saidLouder, 1.2)
	r.speak(0, 1)
	for deadline := time.Now().Add(2 * time.Second); r.claudeCalls() < 2; {
		if time.Now().After(deadline) {
			t.Fatal("Claude wasn't asked")
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !r.press() {
		t.Fatal("the press while Claude thinks wasn't voice's")
	}
	r.over(run)
	if c := r.cardOf(voiceCardID); c != nil {
		t.Fatalf("left on the island: %+v", c)
	}
	r.block = nil
	r.reply = func(string) (string, error) { return "", errors.New("exit status 1") }
	r.sentence(saidLouder)
	if c := r.cardOf(voiceCardID); c == nil || c.Text != fallbackFailed {
		t.Fatalf("failed: card %+v", c)
	}
	claudeFind = func() (string, error) { return "", claudecode.ErrNotFound }
	r.sentence(saidLouder)
	if c := r.cardOf(voiceCardID); c == nil || c.Text != fallbackNoClaude {
		t.Fatalf("not installed: card %+v", c)
	}
}

// The switch off keeps "Did you mean…?"; on, Claude takes it instead. Never for "Orbit" in the middle of speech or
// during a meeting.
func TestFallbackWhenNot(t *testing.T) {
	r := newKeyRig(t)
	ts := r.e.srv.voiceTargets()
	i := slices.IndexFunc(ts, func(x voice.Target) bool { return x.ID == "intent|volume_up" })
	unsure := voice.Spoken{Rest: "volume upward", Rank: []voice.Scored{{Target: ts[i], Score: 0.6}}}
	clearAsk := func() {
		r.v.mu.Lock()
		a := r.v.asked
		r.v.mu.Unlock()
		if a != nil {
			r.v.choose(a, "")
		}
		r.e.srv.HideCard(voiceAskCard)
	}
	r.e.cfg.Update(func(c *config.Config) error { c.Voice.Fallback.On = false; return nil })
	r.v.command("Orbit volume upward", unsure)
	if c := r.cardOf(voiceAskCard); c == nil || c.Title != "Did you mean…?" || r.claudeCalls() != 0 {
		t.Fatalf("off: card %+v, Claude asked %d", c, r.claudeCalls())
	}
	clearAsk()
	r.e.cfg.Update(func(c *config.Config) error { c.Voice.Fallback.On = true; return nil })
	mid := unsure
	mid.Mid = true
	r.v.command("Orbit volume upward", mid)
	if r.claudeCalls() != 0 {
		t.Fatal("a command in the middle of speech went to Claude")
	}
	clearAsk()
	r.v.meet.mu.Lock()
	r.v.meet.run = &meetRun{}
	r.v.meet.mu.Unlock()
	r.v.command("Orbit volume upward", unsure)
	r.v.meet.mu.Lock()
	r.v.meet.run = nil
	r.v.meet.mu.Unlock()
	if r.claudeCalls() != 0 {
		t.Fatal("went to Claude during a meeting")
	}
	clearAsk()
	r.v.command("Orbit volume upward", unsure)
	if r.claudeCalls() != 1 || r.cardOf(voiceAskCard) != nil {
		t.Fatalf("on: Claude asked %d", r.claudeCalls())
	}
}

// fallbackRead takes exactly what the prompt asks for.
func TestFallbackRead(t *testing.T) {
	ids := map[string]voice.Target{"c1": {ID: "intent|pause"}, "c12": {ID: "act|d|lock"}}
	for reply, want := range map[string]string{"RUN c1": "run c1", "RUN c12.": "run c12", "```\nRUN c12\n```": "run c12", "RUN c2": "",
		"ANSWER It's **4**.": "answer It's 4.", "ANSWER Two lines\nof it.": "answer Two lines of it.", "ANSWER": "", "ASK": "ask ",
		"ASK now": "", "NONE.": "none ", "NONE\nbecause": "", "": "", "c1": "", "RUN  c1": "run c1"} {
		k, a := fallbackRead(reply, ids)
		if got := strings.TrimSpace(k + " " + a); got != strings.TrimSpace(want) {
			t.Errorf("%q: %q, want %q", reply, got, want)
		}
	}
}
