// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/voice"
)

// A phone speaks its answer to an agent's question; this PC writes it down with its speech model (a fake here) and
// sends the text back, never answering the question itself.
func TestAgentSpeech(t *testing.T) {
	e := vaultEnv(t, nil)
	tok := connectAgent(t, e)
	oldSup, oldLoad, oldDir := voiceSupported, voiceLoad, voiceDir
	t.Cleanup(func() { voiceSupported, voiceLoad, voiceDir = oldSup, oldLoad, oldDir })
	vdir := t.TempDir()
	voiceDir = func() string { return vdir }
	voiceSupported = func() bool { return true }
	eng := &fakeVoiceEngine{texts: map[int]string{1: "the second one", 2: "[BLANK_AUDIO]"}}
	var loadErr error
	voiceLoad = func() (voiceEngine, error) { return eng, loadErr }

	e.phone(t, "ph1")
	ip, ptok := e.phoneAuth(t, "ph1")
	speak := func(id string, pcm []byte, ct string, chunked bool) (int, string) {
		t.Helper()
		r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/agent/messages/"+id+"/speech", bytes.NewReader(pcm))
		r.RemoteAddr = ip + ":1"
		r.Header.Set("Authorization", "Bearer "+ptok)
		r.Header.Set("Content-Type", ct)
		if chunked {
			r.ContentLength = -1
		}
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	const l16 = "audio/L16;rate=16000;channels=1"
	said := append(fakePCM(1, 1), fakePCM(0, 0.5)...)

	w := e.xreq("POST", "/api/x/v1/agent/messages", tok, `{"kind":"question","title":"Which one?","options":["First","Second"],"call":true}`)
	var q AgentMsg
	json.Unmarshal(w.Body.Bytes(), &q)
	if w.Code != 200 || q.State != "open" {
		t.Fatalf("question: %d %s", w.Code, w.Body)
	}
	listed := func() string {
		t.Helper()
		return e.asPhone(t, "ph1", "GET", "/api/agent/messages", "").Body.String()
	}

	// Nothing installed (or Linux): phones are told, and a spoken answer is refused.
	if l := listed(); strings.Contains(l, `"speech"`) {
		t.Fatalf("speech without a model: %s", l)
	}
	calls := ofType(e.inbox(t, "ph1"), model.MsgAgentCall)
	if len(calls) != 1 || !strings.Contains(string(calls[0].Body), `"speech":false`) {
		t.Fatalf("agent_call without a model: %+v", calls)
	}
	if code, b := speak(q.ID, said, l16, false); code != 503 || !strings.Contains(b, "speech off") {
		t.Fatalf("no model: %d %s", code, b)
	}

	// The runtime, the light model and the voice detector installed: voice commands and Dictation stay off.
	fakeVoiceFiles(vdir)
	if l := listed(); !strings.Contains(l, `"speech":true`) {
		t.Fatalf("speech not reported: %s", l)
	}
	if e.cfg.Get().Voice.Enabled || e.cfg.Get().Voice.Dictation.On {
		t.Fatal("voice switched on by the test")
	}
	var logMu sync.Mutex
	var logged []string
	oldLog := logf
	logf = func(format string, a ...any) {
		logMu.Lock()
		logged = append(logged, fmt.Sprintf(format, a...))
		logMu.Unlock()
	}
	t.Cleanup(func() { logf = oldLog })
	spokenLines := func() []string {
		logMu.Lock()
		defer logMu.Unlock()
		var out []string
		for _, l := range logged {
			if strings.HasPrefix(l, "agents: a spoken answer:") {
				out = append(out, l)
			}
		}
		logged = nil
		return out
	}
	// the words name the second answer: the PC says so, and logs one line without the words
	if code, b := speak(q.ID, said, l16, false); code != 200 || b != "{\"option\":\"Second\",\"text\":\"The second one\"}\n" {
		t.Fatalf("spoken: %d %q", code, b)
	}
	if l := spokenLines(); len(l) != 1 || !strings.Contains(l[0], "the light model, en, 1.5 s of sound, read in ") || !strings.HasSuffix(l[0], ", named an answer") ||
		strings.Contains(strings.ToLower(l[0]), "second") {
		t.Fatalf("log: %q", l)
	}
	if code, b := speak(q.ID, said, "audio/L16; rate=16000", false); code != 200 { // channels left out: one
		t.Fatalf("no channels: %d %s", code, b)
	}
	e.srv.amsg.mu.Lock()
	state := e.srv.agentFind(q.ID).State
	e.srv.amsg.mu.Unlock()
	if state != "open" {
		t.Fatalf("writing it down answered the question: %s", state)
	}
	// the format and the length
	for _, ct := range []string{"audio/L16;rate=44100;channels=1", "audio/L16;rate=16000;channels=2", "audio/wav", ""} {
		if code, _ := speak(q.ID, said, ct, false); code != 415 {
			t.Fatalf("%q: %d", ct, code)
		}
	}
	long := make([]byte, agentSpeechMax+2)
	for _, chunked := range []bool{false, true} {
		if code, b := speak(q.ID, long, l16, chunked); code != 413 {
			t.Fatalf("61 s (chunked %v): %d %s", chunked, code, b)
		}
	}
	if code, _ := speak(q.ID, make([]byte, agentSpeechMax), l16, false); code != 422 { // 60 s exactly (of silence) is fine
		t.Fatalf("60 s: %d", code)
	}
	// nothing heard: silence, or only a model's noise
	if code, b := speak(q.ID, fakePCM(0, 2), l16, false); code != 422 || !strings.Contains(b, "nothing heard") {
		t.Fatalf("silence: %d %s", code, b)
	}
	if l := spokenLines(); len(l) == 0 || !strings.Contains(l[len(l)-1], ", 2.0 s of sound, ") || !strings.HasSuffix(l[len(l)-1], ", nothing heard") {
		t.Fatalf("log of silence: %q", l)
	}
	if code, _ := speak(q.ID, append(fakePCM(2, 1), fakePCM(0, 0.5)...), l16, false); code != 422 {
		t.Fatalf("[BLANK_AUDIO]: %d", code)
	}
	if code, _ := speak(q.ID, nil, l16, false); code != 422 {
		t.Fatalf("empty: %d", code)
	}
	// the model doesn't load: as without one
	loadErr = errors.New("broken")
	if code, b := speak(q.ID, said, l16, false); code != 503 || !strings.Contains(b, "speech off") {
		t.Fatalf("model failed: %d %s", code, b)
	}
	loadErr = nil

	// only an open question takes one
	if code, b := speak("nope", said, l16, false); code != 404 || !strings.Contains(b, "no such message") {
		t.Fatalf("unknown: %d %s", code, b)
	}
	if w := e.asPhone(t, "ph1", "POST", "/api/agent/messages/"+q.ID+"/answer", `{"answer":"Second"}`); w.Code != 200 {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	if code, b := speak(q.ID, said, l16, false); code != 404 || !strings.Contains(b, "answered") {
		t.Fatalf("closed: %d %s", code, b)
	}
	if l := listed(); strings.Contains(l, `"speech"`) {
		t.Fatalf("speech on a closed question: %s", l)
	}

	// a call rung now says the PC writes spoken answers down
	w = e.xreq("POST", "/api/x/v1/agent/messages", tok, `{"kind":"question","title":"Ship?","call":true}`)
	if w.Code != 200 {
		t.Fatalf("second call: %d %s", w.Code, w.Body)
	}
	calls = ofType(e.inbox(t, "ph1"), model.MsgAgentCall)
	if len(calls) != 1 || !strings.Contains(string(calls[0].Body), `"speech":true`) {
		t.Fatalf("agent_call with a model: %+v", calls)
	}
}

// A spoken answer names one of the question's answers when it clearly does, forgivingly (speechOption).
func TestSpeechOption(t *testing.T) {
	yn := []string{"Yes", "No"}
	three := []string{"Deploy now", "Wait until Monday", "Roll back"}
	for _, tc := range []struct {
		heard   string
		options []string
		want    string
	}{
		{"Yes.", yn, "Yes"},
		{"yes please", yn, "Yes"},
		{"Yeah", yn, "Yes"},
		{"Haan ji", yn, ""}, // two words that aren't an answer: no guess
		{"haan", yn, "Yes"},
		{"Nahi.", yn, "No"},
		{"nope", yn, "No"},
		{"Option two", three, "Wait until Monday"},
		{"the second one", three, "Wait until Monday"},
		{"number 3", three, "Roll back"},
		{"The last one.", three, "Roll back"},
		{"teesra", three, "Roll back"},
		{"Deploy", three, "Deploy now"},
		{"deploy now!", three, "Deploy now"},
		{"wait", three, "Wait until Monday"},
		{"roll back please", three, "Roll back"},
		{"option seven", three, ""},
		{"I think we should deploy now", three, ""},
		{"yes", three, ""},
		{"", three, ""},
		{"two", []string{"1", "2", "3"}, "2"},
		{"Deploy", []string{"Deploy now", "Deploy Friday"}, ""}, // two answers start so
		{"deploy kar do", three, "Deploy now"},                  // Hinglish: "deploy it"
		{"anything", nil, ""},
	} {
		if got := speechOption(tc.heard, tc.options); got != tc.want {
			t.Errorf("%q in %v: %q, want %q", tc.heard, tc.options, got, tc.want)
		}
	}
}

// The model that reads a spoken answer: Dictation's when it's in memory, else the voice commands', never one that
// has to load; in the language the user set, Hindi only with a model that reads it.
func TestSpeechPick(t *testing.T) {
	in := func(ids ...string) func(string) bool { return func(id string) bool { return slices.Contains(ids, id) } }
	owner := config.Voice{Model: "whisper-turbo", Language: config.SpeechHindiEnglish}
	owner.Dictation.On, owner.Dictation.Language = true, config.SpeechHindiEnglish
	for _, tc := range []struct {
		name   string
		c      func() config.Voice
		loaded func(string) bool
		id     string
		hindi  bool
	}{
		{"the owner's setup: turbo for commands and Dictation, in memory", func() config.Voice { return owner }, in("whisper-turbo"), "whisper-turbo", true},
		{"nothing in memory: the light model", func() config.Voice { return owner }, in(), "", false},
		{"Dictation's own model not loaded: the commands' one", func() config.Voice {
			c := owner
			c.Dictation.Speech = "whisper-large"
			return c
		}, in("whisper-turbo"), "whisper-turbo", true},
		{"Dictation's own model loaded", func() config.Voice {
			c := owner
			c.Dictation.Speech = "whisper-large"
			return c
		}, in("whisper-turbo", "whisper-large"), "whisper-large", true},
		{"Dictation in English", func() config.Voice {
			c := owner
			c.Dictation.Language = config.SpeechEnglish
			return c
		}, in("whisper-turbo"), "whisper-turbo", false},
		{"Dictation's language unset: the voice language", func() config.Voice {
			c := owner
			c.Dictation.Language = ""
			return c
		}, in("whisper-turbo"), "whisper-turbo", true},
		{"a model that can't read Hindi", func() config.Voice {
			c := owner
			c.Model = "whisper-distil"
			return c
		}, in("whisper-distil"), "whisper-distil", false},
		{"Dictation on the light model, commands' model loaded", func() config.Voice {
			c := owner
			c.Dictation.Speech = config.SpeechLight
			return c
		}, in("whisper-turbo"), "whisper-turbo", true},
	} {
		id, hindi := speechPick(tc.c(), tc.loaded)
		if id != tc.id || hindi != tc.hindi {
			t.Errorf("%s: %q hindi %v, want %q %v", tc.name, id, hindi, tc.id, tc.hindi)
		}
	}
}

// fakeVoiceFiles makes the speech files look installed in dir: the runtime, the light model and the voice detector.
func fakeVoiceFiles(dir string) {
	for _, d := range []string{filepath.Base(voice.PathsIn("").Runtime), "parakeet-tdt-ctc-110m-en-int8", "silero-vad-5"} {
		os.MkdirAll(filepath.Join(dir, d), 0o700)
		os.WriteFile(filepath.Join(dir, d, ".installed"), nil, 0o600)
	}
}
