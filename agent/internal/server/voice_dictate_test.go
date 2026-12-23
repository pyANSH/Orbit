// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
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

// dictRig is Dictation with everything around it faked: the speech model (fakeVoiceEngine), a microphone the test
// speaks into, a clock, the modifier keys and the typing; the log is caught.
type dictRig struct {
	t       *testing.T
	e       *env
	v       *voiceState
	eng     *fakeVoiceEngine
	mu      sync.Mutex
	now     time.Time
	mic     func([]byte) // the open microphone's callback (nil: closed)
	micN    int          // microphones opened
	opens   chan struct{}
	typed   []string
	typeErr error
	mods    bool
	logs    []string
}

func newDictRig(t *testing.T) *dictRig {
	return newDictRigOn(t, func() *env { return newEnv(t, nil) })
}

// newDictRigOn is a dictRig on the PC that pc makes.
func newDictRigOn(t *testing.T, pc func() *env) *dictRig {
	r := &dictRig{t: t, now: time.Unix(1_700_000_000, 0), opens: make(chan struct{}, 8),
		eng: &fakeVoiceEngine{texts: map[int]string{1: "um, hello world.", 2: "Orbit, pause.", 3: "Orbit, ask Claude what's up?",
			4: "[BLANK_AUDIO]", 5: "and send it on friday"}}}
	oldSup, oldCap, oldLoad, oldDir, oldOS := voiceSupported, audioCapture, voiceLoad, voiceDir, goos
	oldWatch, oldTyper, oldMods, oldClock, oldKeys, oldClash, oldWait, oldLog := dictWatch, dictTyper, dictMods, dictClock, dictKeys,
		dictKeysClash, dictModsWait, logf
	oldKeep, oldPanel, oldStSup, oldStSet, oldMini := dictKeep, dictPanelSet, islandStatusSupported, islandStatusSet, islandMiniSet
	oldWords, oldSign, oldRecent := wordsPath, dictFixSign, dictRecentFor // Your words (voice_words.go, voice_dictfix.go)
	t.Cleanup(func() {
		wordsPath, dictFixSign, dictRecentFor = oldWords, oldSign, oldRecent
		voiceSupported, audioCapture, voiceLoad, voiceDir, goos = oldSup, oldCap, oldLoad, oldDir, oldOS
		dictWatch, dictTyper, dictMods, dictClock, dictKeys, dictKeysClash, dictModsWait, logf = oldWatch, oldTyper, oldMods, oldClock,
			oldKeys, oldClash, oldWait, oldLog
		dictKeep, dictPanelSet, islandStatusSupported, islandStatusSet, islandMiniSet = oldKeep, oldPanel, oldStSup, oldStSet, oldMini
	})
	oldPtSet, oldPtSup := pointerSet, pointerSupported
	t.Cleanup(func() { pointerSet, pointerSupported = oldPtSet, oldPtSup })
	pointerSet = func(string) {} // nor the pointer's sign
	pointerSupported = func() bool { return false }
	dictPanelSet = func(*platform.IslandDictPanel, func(string)) {} // the real island is never touched
	islandStatusSet = func([]platform.IslandStatus) {}
	islandMiniSet = func(*platform.IslandMini) {}
	dictKeep = 50 * time.Millisecond
	words := filepath.Join(t.TempDir(), "dictation-words.json")
	wordsPath = func() string { return words }
	dictFixSign, dictRecentFor = 30*time.Millisecond, 60*time.Millisecond // typed texts go quickly here
	goos = "windows"
	vdir := t.TempDir() // the light model "installed"
	for _, d := range []string{filepath.Base(voice.PathsIn("").Runtime), "parakeet-tdt-ctc-110m-en-int8", "silero-vad-5"} {
		os.MkdirAll(filepath.Join(vdir, d), 0o700)
		os.WriteFile(filepath.Join(vdir, d, ".installed"), nil, 0o600)
	}
	voiceDir = func() string { return vdir }
	voiceSupported = func() bool { return true }
	voiceLoad = func() (voiceEngine, error) { return r.eng, nil }
	audioCapture = func(id string, on func([]byte)) (audio.Stream, error) {
		if id != "mic1" {
			t.Errorf("listening on %q", id)
		}
		r.mu.Lock()
		r.mic = on
		r.micN++
		n := r.micN
		r.mu.Unlock()
		r.opens <- struct{}{}
		st := &fakeMic{done: make(chan struct{})}
		go func() {
			<-st.done
			r.mu.Lock()
			if r.micN == n { // not one opened since (dictations stack: the next press opens its own)
				r.mic = nil
			}
			r.mu.Unlock()
		}()
		return st, nil
	}
	dictWatch = func(map[string]string, func(string, platform.DictEvent)) (func(), map[string]error) {
		return func() {}, nil
	}
	dictTyper = func(text string) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.typeErr != nil {
			return r.typeErr
		}
		r.typed = append(r.typed, text)
		return nil
	}
	dictMods = func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.mods }
	dictModsWait = 100 * time.Millisecond
	dictClock = func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now }
	dictKeys = func() []platform.DictKey {
		return []platform.DictKey{{ID: "ctrl+win", Name: "Ctrl+Win"}, {ID: "ctrl+space", Name: "Ctrl+Space"}, {ID: "ctrl+shift+win", Name: "Ctrl+Shift+Win"}}
	}
	dictKeysClash = func(a, b string) bool {
		return a == b || a+b == "ctrl+winctrl+shift+win" || a+b == "ctrl+shift+winctrl+win"
	}
	logf = func(format string, args ...any) {
		r.mu.Lock()
		r.logs = append(r.logs, fmt.Sprintf(format, args...))
		r.mu.Unlock()
	}
	r.e = pc()
	r.e.cfg.Update(func(c *config.Config) error {
		c.Voice = config.Voice{Mic: "mic1", MicName: "Desk mic", Dictation: config.VoiceDictation{On: true, Hold: "ctrl+win", Toggle: "ctrl+space"}}
		return nil
	})
	r.v = r.e.srv.voice()
	t.Cleanup(func() { // before the fakes go back: dictGo, keeping the model, ends
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
			r.v.dict.mu.Lock()
			working := r.v.dict.working
			r.v.dict.mu.Unlock()
			if !working {
				return
			}
		}
		t.Error("dictGo didn't end")
	})
	return r
}

// after moves the clock on.
func (r *dictRig) after(d time.Duration) {
	r.mu.Lock()
	r.now = r.now.Add(d)
	r.mu.Unlock()
}

// key is a shortcut event, as the watcher hands it on.
func (r *dictRig) key(role string, ev platform.DictEvent) { r.v.dictKey(role, ev) }

// opened waits for the microphone to be opened.
func (r *dictRig) opened() {
	r.t.Helper()
	select {
	case <-r.opens:
	case <-time.After(2 * time.Second):
		r.t.Fatal("the microphone wasn't opened")
	}
}

// speak plays utterance id (0: quiet) for secs into the open microphone, in 10 ms packets.
func (r *dictRig) speak(id int, secs float64) {
	pcm := fakePCM(id, secs)
	r.mu.Lock()
	on := r.mic
	r.mu.Unlock()
	if on == nil {
		r.t.Fatal("no microphone open")
	}
	for i := 0; i < len(pcm); i += 320 {
		on(slices.Clone(pcm[i:min(i+320, len(pcm))]))
	}
}

// done waits for the dictations to be over (typed, shown or dropped).
func (r *dictRig) done() {
	r.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		r.v.dict.mu.Lock()
		run, n := r.v.dict.run, len(r.v.dict.q)
		r.v.dict.mu.Unlock()
		if run == nil && n == 0 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	r.t.Fatal("the dictation didn't end")
}

func (r *dictRig) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.typed, "")
}

func (r *dictRig) card() *platform.IslandCard { return r.cardOf(dictCardID) }

// ctl is the quiet controls card (the status pill off).
func (r *dictRig) ctl() *platform.IslandCard { return r.cardOf(dictCtlCardID) }

func (r *dictRig) cardOf(id string) *platform.IslandCard {
	for _, c := range r.e.srv.Cards() {
		if c.ID == id {
			return &c
		}
	}
	return nil
}

// Held: listening from the press, typed at the release, tidied; the microphone is open only meanwhile (voice
// commands off) and the card goes once it's typed.
func TestDictateHold(t *testing.T) {
	r := newDictRig(t)
	r.key(dictHold, platform.DictDown)
	r.opened()
	if c := r.ctl(); r.card() != nil || c == nil || !c.Quiet || c.Title != dictTitle || len(c.Buttons) != 0 {
		t.Fatalf("cards while held: %+v, controls %+v", r.card(), c)
	}
	r.speak(0, 0.3)
	r.speak(1, 1.5)
	r.speak(0, 0.2)
	r.after(2 * time.Second)
	r.key(dictHold, platform.DictUp)
	r.done()
	if got := r.text(); got != "Hello world. " {
		t.Fatalf("typed %q", got)
	}
	r.mu.Lock()
	open := r.mic != nil
	r.mu.Unlock()
	if open {
		time.Sleep(20 * time.Millisecond)
		r.mu.Lock()
		open = r.mic != nil
		r.mu.Unlock()
	}
	if open {
		t.Error("the microphone stayed open")
	}
	if c, ctl := r.card(), r.ctl(); c != nil || ctl != nil {
		t.Errorf("cards after typing: %+v, %+v", c, ctl)
	}
}

// A press shorter than dictTap types nothing, and neither does one another key joins right away (Win+Ctrl+D); a key
// joining later doesn't stop it.
func TestDictateTapAndOtherKey(t *testing.T) {
	r := newDictRig(t)
	r.key(dictHold, platform.DictDown)
	r.opened()
	r.speak(1, 0.2)
	r.after(200 * time.Millisecond)
	r.key(dictHold, platform.DictUp)
	r.done()

	r.key(dictHold, platform.DictDown)
	r.opened()
	r.speak(1, 1)
	r.after(200 * time.Millisecond)
	r.key(dictHold, platform.DictOther)
	r.done()
	r.after(time.Second)
	r.key(dictHold, platform.DictUp) // the release after: nothing runs
	if got := r.text(); got != "" {
		t.Fatalf("typed %q", got)
	}

	r.key(dictHold, platform.DictDown)
	r.opened()
	r.speak(1, 1.5)
	r.after(time.Second)
	r.key(dictHold, platform.DictOther) // later: typing goes on
	r.after(time.Second)
	r.key(dictHold, platform.DictUp)
	r.done()
	if got := r.text(); got != "Hello world. " {
		t.Fatalf("typed %q", got)
	}
}

// Hands-free: a press starts it, the next press stops it and types; the card has Stop and Cancel, and Cancel types
// nothing. The hold shortcut meanwhile does nothing.
func TestDictateHandsFree(t *testing.T) {
	r := newDictRig(t)
	r.key(dictToggle, platform.DictDown)
	r.opened()
	r.key(dictToggle, platform.DictUp)
	r.after(time.Second)
	r.key(dictHold, platform.DictDown) // the other shortcut while one runs
	r.key(dictHold, platform.DictUp)
	r.speak(1, 1.5)
	r.speak(0, 1)
	c := r.ctl()
	if r.card() != nil || c == nil || !c.Quiet || c.Title != dictTitle || len(c.Buttons) != 2 || c.Buttons[0].ID != "stop" ||
		c.Buttons[1].ID != "cancel" {
		t.Fatalf("card: %+v", c)
	}
	r.key(dictToggle, platform.DictDown)
	r.done()
	if got := r.text(); got != "Hello world. " {
		t.Fatalf("typed %q", got)
	}

	r.key(dictToggle, platform.DictDown)
	r.opened()
	r.speak(5, 1.5)
	r.e.srv.cardClicked(dictCtlCardID, "cancel")
	r.done()
	r.key(dictToggle, platform.DictDown)
	r.opened()
	r.speak(5, 1.5)
	r.e.srv.cardClicked(dictCtlCardID, "stop")
	r.done()
	if got := r.text(); got != "Hello world. And send it on friday " {
		t.Fatalf("typed %q", got)
	}
}

// Typing waits for the modifier keys to be let go; still down after the wait, the text is shown with Copy instead.
// Nothing at all heard: "Didn't catch that", nothing typed.
func TestDictateModifiersAndNothing(t *testing.T) {
	r := newDictRig(t)
	r.mu.Lock()
	r.mods = true
	r.mu.Unlock()
	go func() { time.Sleep(30 * time.Millisecond); r.mu.Lock(); r.mods = false; r.mu.Unlock() }()
	r.key(dictHold, platform.DictDown)
	r.opened()
	r.speak(1, 1.5)
	r.after(2 * time.Second)
	r.key(dictHold, platform.DictUp)
	r.done()
	if got := r.text(); got != "Hello world. " {
		t.Fatalf("typed once the keys were up: %q", got)
	}

	r.mu.Lock()
	r.mods, r.typed = true, nil
	r.mu.Unlock()
	r.key(dictHold, platform.DictDown)
	r.opened()
	r.speak(5, 1.5)
	r.after(2 * time.Second)
	r.key(dictHold, platform.DictUp)
	r.done()
	if got := r.text(); got != "" {
		t.Fatalf("typed with a modifier down: %q", got)
	}
	if c := r.card(); c == nil || c.Title != dictKeysHeld || c.Text != "And send it on friday " || c.Buttons[0].ID != "copy" ||
		time.Until(c.Until) > dictCopyFor || time.Until(c.Until) < dictCopyFor-time.Second {
		t.Fatalf("copy card: %+v", c)
	}

	r.mu.Lock()
	r.mods = false
	r.mu.Unlock()
	r.key(dictHold, platform.DictDown)
	r.opened()
	r.speak(4, 1.5)
	r.after(2 * time.Second)
	r.key(dictHold, platform.DictUp)
	r.done()
	if c := r.card(); c == nil || c.Text != dictNothing || r.text() != "" {
		t.Fatalf("nothing heard: %+v, typed %q", c, r.text())
	}
}

// Typing that can't work (an administrator window in front) shows the text with Copy; Copy puts it on this PC's
// clipboard. The text is never in the log.
func TestDictateTypeFails(t *testing.T) {
	r := newDictRig(t)
	r.mu.Lock()
	r.typeErr = platform.ErrTypeAdmin
	r.mu.Unlock()
	r.key(dictToggle, platform.DictDown)
	r.opened()
	r.speak(5, 1.5)
	r.key(dictToggle, platform.DictDown)
	r.done()
	c := r.card()
	if c == nil || c.Title != dictAdminTitle || c.Text != "And send it on friday " {
		t.Fatalf("card: %+v", c)
	}
	r.e.srv.cardClicked(dictCardID, "copy")
	r.e.desk.mu.Lock()
	clip := r.e.desk.clip
	r.e.desk.mu.Unlock()
	if clip != "And send it on friday " {
		t.Errorf("clipboard %q", clip)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.logs) == 0 {
		t.Error("the failure wasn't logged")
	}
	for _, l := range r.logs {
		if strings.Contains(strings.ToLower(l), "friday") || strings.Contains(strings.ToLower(l), "send it") {
			t.Errorf("the text is in the log: %q", l)
		}
	}
}

// The longest dictation: after dictMax of audio it stops as if released.
func TestDictateLimit(t *testing.T) {
	r := newDictRig(t)
	r.key(dictToggle, platform.DictDown)
	r.opened()
	r.speak(5, 1.5)
	r.speak(0, dictMax.Seconds())
	r.done()
	if got := r.text(); got != "And send it on friday " {
		t.Fatalf("typed %q", got)
	}
}

// With voice commands listening, the listener's audio is the dictation's: "Orbit, pause" and "Orbit, ask Claude …"
// said meanwhile are typed, never run or asked, and the microphone isn't opened a second time. After it the listener
// acts again.
func TestDictateWithListener(t *testing.T) {
	r := newDictRig(t)
	r.e.cfg.Update(func(c *config.Config) error {
		c.Voice.Enabled, c.Voice.Claude.Enabled = true, true
		return nil
	})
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
	r.key(dictHold, platform.DictDown)
	for deadline := time.Now().Add(2 * time.Second); r.v.dictTapped() == nil; {
		if time.Now().After(deadline) {
			t.Fatal("the dictation doesn't hear the listener")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-r.opens:
		t.Fatal("the microphone was opened twice")
	default:
	}
	r.speak(2, 1.2)
	r.speak(0, 1)
	r.speak(3, 2)
	r.speak(0, 1)
	run := r.v.dictTapped()
	for deadline := time.Now().Add(2 * time.Second); ; { // the listener hands it all over
		run.mu.Lock()
		n := run.n
		run.mu.Unlock()
		if n >= int(5.2*voice.Rate) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("handed over %d samples", n)
		}
		time.Sleep(time.Millisecond)
	}
	r.after(5 * time.Second)
	r.key(dictHold, platform.DictUp)
	r.done()
	if got := r.text(); got != "Orbit, pause. Orbit, ask Claude what's up? " {
		t.Fatalf("typed %q", got)
	}
	if rec := r.v.status().Recent; len(rec) != 0 {
		t.Fatalf("acted on: %+v", rec)
	}
	r.e.exec.mu.Lock()
	calls := slices.Clone(r.e.exec.calls)
	r.e.exec.mu.Unlock()
	if slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, "pause_media/") }) {
		t.Fatalf("paused: %v", calls)
	}
	// afterwards "Orbit, pause" is a command again
	r.speak(2, 1.2)
	r.speak(0, 1)
	for deadline := time.Now().Add(2 * time.Second); len(r.v.status().Recent) == 0; {
		if time.Now().After(deadline) {
			t.Fatal("the listener didn't act after the dictation")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Settings: off until turned on (with a microphone chosen), each shortcut a preset of this OS, never the same
// keys for both; turning it on downloads the speech model when it's missing.
func TestDictateAPI(t *testing.T) {
	r := newDictRig(t)
	e := r.e
	if w := e.req("GET", "/api/voice/dictation", tsPeer, testKey, ""); w.Code != 403 {
		t.Fatalf("remote GET: %d", w.Code)
	}
	e.cfg.Update(func(c *config.Config) error { c.Voice = config.Voice{}; return nil })
	w := e.req("GET", "/api/voice/dictation", local, testKey, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"on":false`) || !strings.Contains(w.Body.String(), `"hold":""`) ||
		!strings.Contains(w.Body.String(), `"suggest":{"hold":"ctrl+win","toggle":"ctrl+space"}`) || !strings.Contains(w.Body.String(), `"supported":true`) {
		t.Fatalf("GET: %d %s", w.Code, w.Body)
	}
	if w := e.req("PUT", "/api/voice/dictation", local, testKey, `{"on":true}`); w.Code != 400 || !strings.Contains(errorOf(t, w), "microphone") {
		t.Fatalf("on without a microphone: %d", w.Code)
	}
	e.cfg.Update(func(c *config.Config) error { c.Voice.Mic = "mic1"; return nil })
	if w := e.req("PUT", "/api/voice/dictation", local, testKey, `{"hold":"alt+f4"}`); w.Code != 400 {
		t.Fatalf("unknown preset: %d", w.Code)
	}
	if w := e.req("PUT", "/api/voice/dictation", local, testKey, `{"on":true,"hold":"ctrl+win"}`); w.Code != 200 ||
		e.cfg.Get().Voice.Dictation != (config.VoiceDictation{On: true, Hold: "ctrl+win"}) {
		t.Fatalf("on: %d %s %+v", w.Code, w.Body, e.cfg.Get().Voice.Dictation)
	}
	if w := e.req("PUT", "/api/voice/dictation", local, testKey, `{"toggle":"ctrl+win"}`); w.Code != 400 ||
		errorOf(t, w) != "Hold to dictate already uses Ctrl+Win" {
		t.Fatalf("the same keys twice: %d", w.Code)
	}
	if w := e.req("PUT", "/api/voice/dictation", local, testKey, `{"toggle":"ctrl+shift+win"}`); w.Code != 400 ||
		errorOf(t, w) != "Hold to dictate uses Ctrl+Win: Ctrl+Shift+Win would start both" {
		t.Fatalf("keys within keys: %d", w.Code)
	}
	if w := e.req("PUT", "/api/voice/dictation", local, testKey, `{"toggle":"ctrl+space"}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"toggle":"ctrl+space"`) {
		t.Fatalf("toggle: %d %s", w.Code, w.Body)
	}
	// on with the model missing: voice commands' download starts
	empty := t.TempDir()
	voiceDir = func() string { return empty }
	oldInstall := voiceInstall
	t.Cleanup(func() { voiceInstall = oldInstall })
	got := make(chan string, 1)
	voiceInstall = func(_ context.Context, dir string, _ *http.Client, _ func(int64, int64)) error {
		got <- dir
		return errors.New("offline")
	}
	e.req("PUT", "/api/voice/dictation", local, testKey, `{"on":false}`)
	if w := e.req("PUT", "/api/voice/dictation", local, testKey, `{"on":true}`); w.Code != 200 {
		t.Fatalf("on again: %d", w.Code)
	}
	select {
	case d := <-got:
		if d != empty {
			t.Errorf("downloaded into %q", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no download")
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) { // its goroutine is done with logf
		r.mu.Lock()
		logged := slices.ContainsFunc(r.logs, func(l string) bool { return strings.HasPrefix(l, "voice: install") })
		r.mu.Unlock()
		if logged || time.Now().After(deadline) {
			break
		}
	}
	// a press while it isn't downloaded says so
	r.key(dictHold, platform.DictDown)
	if c := r.card(); c == nil || c.Accent != "bad" || !strings.Contains(c.Text, "speech model") {
		t.Fatalf("card: %+v", c)
	}
}

// The watcher follows config: started with the picked shortcuts once on with one, stopped when turned off; a
// shortcut another app has says so.
func TestDictateManage(t *testing.T) {
	r := newDictRig(t)
	type call struct {
		keys map[string]string
	}
	calls := make(chan call, 4)
	stops := make(chan struct{}, 4)
	dictWatch = func(keys map[string]string, on func(string, platform.DictEvent)) (func(), map[string]error) {
		calls <- call{keys}
		return func() { stops <- struct{}{} }, map[string]error{dictToggle: platform.ErrHotkeyTaken}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.v.dictManage(ctx)
	select {
	case c := <-calls:
		if c.keys[dictHold] != "ctrl+win" || c.keys[dictToggle] != "ctrl+space" {
			t.Fatalf("watching %v", c.keys)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not watching")
	}
	for deadline := time.Now().Add(2 * time.Second); r.e.srv.dictView().ToggleErr == ""; {
		if time.Now().After(deadline) {
			t.Fatal("no error for the taken shortcut")
		}
		time.Sleep(time.Millisecond)
	}
	if got := r.e.srv.dictView().ToggleErr; got != "Ctrl+Space is used by another app" {
		t.Errorf("error %q", got)
	}
	r.e.cfg.Update(func(c *config.Config) error { c.Voice.Dictation.On = false; return nil })
	select {
	case <-stops:
	case <-time.After(2 * time.Second):
		t.Fatal("still watching after it was turned off")
	}
}

// Audio captured while Orbit speaks aloud is quiet to a dictation: its own voice is never typed.
func TestDictatePlayingIsQuiet(t *testing.T) {
	r := &dictRun{wake: make(chan struct{}, 1)}
	r.push([]float32{0.5, 0.5}, true)
	r.push([]float32{0.25}, false)
	q, n := r.take()
	if n != 3 || len(q) != 2 || q[0][0] != 0 || q[0][1] != 0 || q[1][0] != 0.25 {
		t.Fatalf("queued %v (%d)", q, n)
	}
}

// With Copy on, what was typed also goes on this PC's clipboard; off (the default), the clipboard is left alone.
func TestDictateCopyTyped(t *testing.T) {
	r := newDictRig(t)
	clip := func() string {
		r.e.desk.mu.Lock()
		defer r.e.desk.mu.Unlock()
		return r.e.desk.clip
	}
	r.key(dictHold, platform.DictDown)
	r.opened()
	r.speak(1, 1.5)
	r.after(2 * time.Second)
	r.key(dictHold, platform.DictUp)
	r.done()
	if r.text() != "Hello world. " || clip() != "" {
		t.Fatalf("copy off: typed %q, clipboard %q", r.text(), clip())
	}

	r.e.cfg.Update(func(c *config.Config) error { c.Voice.Dictation.Copy = true; return nil })
	r.mu.Lock()
	r.typed = nil
	r.mu.Unlock()
	r.key(dictHold, platform.DictDown)
	r.opened()
	r.speak(1, 1.5)
	r.after(2 * time.Second)
	r.key(dictHold, platform.DictUp)
	r.done()
	if r.text() != "Hello world. " || clip() != "Hello world. " {
		t.Fatalf("copy on: typed %q, clipboard %q", r.text(), clip())
	}
	if !r.e.srv.dictView().Copy {
		t.Error("the view doesn't say Copy is on")
	}
}

// At the pointer: while heard and written the pointer shows the sign, and the island gets neither the sign nor the
// panel; once typed the pointer's sign goes.
func TestDictatePointer(t *testing.T) {
	r := newDictRig(t)
	var mu sync.Mutex
	var signs []string
	var panels int
	pointerSupported = func() bool { return true }
	pointerSet = func(s string) { mu.Lock(); signs = append(signs, s); mu.Unlock() }
	dictPanelSet = func(p *platform.IslandDictPanel, _ func(string)) {
		if p != nil {
			mu.Lock()
			panels++
			mu.Unlock()
		}
	}
	r.e.cfg.Update(func(c *config.Config) error { c.Voice.Dictation.Pointer = true; return nil })
	r.key(dictHold, platform.DictDown)
	r.opened()
	r.speak(1, 1.5)
	if st := r.v.statusNow(); slices.ContainsFunc(st, func(s platform.IslandStatus) bool { return s.ID == dictStatusID }) {
		t.Errorf("the island has Dictation's sign: %+v", st)
	}
	r.after(2 * time.Second)
	r.key(dictHold, platform.DictUp)
	r.done()
	mu.Lock()
	defer mu.Unlock()
	if r.text() != "Hello world. " {
		t.Fatalf("typed %q", r.text())
	}
	if panels != 0 || !slices.Contains(signs, platform.SignHear) || signs[len(signs)-1] != "" {
		t.Fatalf("panels %d, pointer signs %q", panels, signs)
	}
	if v := r.e.srv.dictView(); !v.Pointer || !v.PointerOK {
		t.Errorf("view: %+v", v)
	}
}
