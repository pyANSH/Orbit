// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/speak"
	"orbit/internal/voice"
)

// langHeavy is a speech model that can read Hindi: in English it reads english[id], in Hindi and English hindi[id];
// it keeps the language of each reading.
type langHeavy struct {
	mu      sync.Mutex
	english map[int]string
	hindi   map[int]string
	langs   []string
}

func hindiClipID(samples []float32) int {
	for _, v := range samples {
		if v != 0 {
			return int(math.Round(float64(v)*32768)) / 328
		}
	}
	return 0
}

func (h *langHeavy) Transcribe(s []float32) (string, error) {
	return h.TranscribeLang(s, voice.LangEnglish)
}

func (h *langHeavy) TranscribeLang(s []float32, lang string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.langs = append(h.langs, lang)
	if lang == voice.LangHindiEnglish {
		return h.hindi[hindiClipID(s)], nil
	}
	return h.english[hindiClipID(s)], nil
}

func (h *langHeavy) Close() {}

func (h *langHeavy) read() []string { h.mu.Lock(); defer h.mu.Unlock(); return slices.Clone(h.langs) }

// wordsEngine is the light model with word times (voice.WordReader): an utterance's words start at the given seconds.
type wordsEngine struct {
	*fakeVoiceEngine
	words map[int][]voice.WordAt
}

func (e wordsEngine) TranscribeWords(s []float32) (string, []voice.WordAt, error) {
	text, err := e.Transcribe(s)
	lead := slices.IndexFunc(s, func(v float32) bool { return v != 0 })
	var out []voice.WordAt
	for _, w := range e.words[hindiClipID(s)] {
		out = append(out, voice.WordAt{Text: w.Text, At: lead + w.At})
	}
	return text, out, err
}

// Hindi and English is a setting of its own: English by default and in older configs, validated, carried by GET and
// PUT (English is stored as unset); it takes effect with a model that can read Hindi.
func TestVoiceLanguage(t *testing.T) {
	for _, m := range voice.Models {
		if m.Hindi != slices.Contains(config.SpeechHindiModels, m.ID) {
			t.Errorf("%s: Hindi %v in the catalogue, not in config's list", m.ID, m.Hindi)
		}
	}
	me := newMeetEnv(t, nil)
	me.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = false; return nil })
	w := me.req("GET", "/api/voice", local, testKey, "")
	if !strings.Contains(w.Body.String(), `"hindi":{"models":["whisper-turbo","whisper-large"],"voice":""}`) ||
		!strings.Contains(w.Body.String(), `"language":"en","languages":["en"],"languageChoices":[{"id":"en","name":"English"},`) {
		t.Fatalf("GET %s", w.Body)
	}
	if w := me.req("PUT", "/api/voice", local, testKey, `{"language":"fr"}`); w.Code != 400 || me.cfg.Get().Voice.Language != "" {
		t.Fatalf("fr: %d %s", w.Code, w.Body)
	}
	w = me.req("PUT", "/api/voice", local, testKey, `{"language":"hi-en"}`)
	if c := me.cfg.Get().Voice; w.Code != 200 || c.Lang() != config.SpeechHindiEnglish || c.Hindi() ||
		!strings.Contains(w.Body.String(), `"language":"hi-en"`) {
		t.Fatalf("hi-en: %d %+v", w.Code, c)
	}
	me.req("PUT", "/api/voice", local, testKey, `{"model":"whisper-turbo"}`)
	if !me.cfg.Get().Voice.Hindi() {
		t.Fatal("whisper-turbo with hi-en doesn't read Hindi")
	}
	if w := me.req("PUT", "/api/voice", local, testKey, `{"language":"en"}`); w.Code != 200 || me.cfg.Get().Voice.Language != "" {
		t.Fatalf("en: %d %q", w.Code, me.cfg.Get().Voice.Language)
	}
}

// Any number of languages (5.2): one is fixed, more are told apart by the model; English, and English with Hindi, stay
// in "language", where an older Orbit looks.
func TestVoiceLanguages(t *testing.T) {
	me := newMeetEnv(t, nil)
	me.cfg.Update(func(c *config.Config) error { c.Voice.Enabled, c.Voice.Model = false, "whisper-turbo"; return nil })
	for _, x := range []struct{ put, lang, list, read string }{
		{`{"languages":["de"]}`, "en", `["de"]`, "de"},
		{`{"languages":["en","de","fr","de"]}`, "en", `["en","de","fr"]`, "en,de,fr"},
		{`{"languages":["hi","en"]}`, "hi-en", `["en","hi"]`, "hi-en"},
		{`{"languages":["fr","en"]}`, "en", `["fr","en"]`, "fr,en"},
		{`{"language":"hi-en"}`, "hi-en", `["en","hi"]`, "hi-en"},
		{`{"languages":["en"]}`, "en", `["en"]`, "en"},
	} {
		w := me.req("PUT", "/api/voice", local, testKey, x.put)
		c := me.cfg.Get().Voice
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"language":"`+x.lang+`","languages":`+x.list+`,`) ||
			c.ReadLang() != x.read || c.DictReadLang() != x.read || c.Hindi() != (x.read != "en") {
			t.Fatalf("%s: %d %+v", x.put, w.Code, c)
		}
	}
	for _, bad := range []string{`[]`, `["xx"]`, `["en","hi","ar","bg","ca","zh","hr","cs","da"]`} {
		if w := me.req("PUT", "/api/voice", local, testKey, `{"languages":`+bad+`}`); w.Code != 400 {
			t.Fatalf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
}

// The whole way with Hindi and English: "Orbit, ask Claude" is heard by the light model, the question after it is read
// by the chosen model in both languages from where the light model times its first word, and that reading (Devanagari)
// is asked; a command is still read in English. With English chosen, the question is read in English as before.
func TestVoiceHindiListen(t *testing.T) {
	me := newMeetEnv(t, map[int]string{1: "Orbit, ask Claude, kal mosam kesa", 2: "Orbit, pause"})
	h := &langHeavy{english: map[int]string{1: "Orbit, ask Claude, Kal mausam kaisa rahega?", 2: "Orbit, pause."},
		hindi: map[int]string{1: "कल मौसम कैसा रहेगा?"}}
	heavyLoad = func(string) (heavyReader, error) { return h, nil }
	me.set(func() { me.heavyThere = true })
	me.cfg.Update(func(c *config.Config) error {
		c.Voice.Model, c.Voice.Language = "whisper-turbo", config.SpeechHindiEnglish
		return nil
	})
	if eng, _ := me.v.heavyAcquire("whisper-turbo"); eng == nil {
		t.Fatal("not loaded")
	}
	defer me.v.heavyRelease()
	eng := wordsEngine{me.eng, map[int][]voice.WordAt{1: {{Text: "Orbit,", At: 0}, {Text: "ask", At: voice.Rate / 2},
		{Text: "Claude,", At: voice.Rate * 8 / 10}, {Text: "kal", At: voice.Rate * 16 / 10}, {Text: "mosam", At: voice.Rate * 2}}}}
	pcm := slices.Concat(fakePCM(0, 1), fakePCM(1, 3), fakePCM(0, 2), fakePCM(2, 1), fakePCM(0, 1.5))
	hindiFeed(t, me, eng, pcm, func() bool { return len(me.v.status().Recent) >= 2 && !me.v.claudeBusy() })
	if q := me.conv(0).questions(); !slices.Equal(q, []string{"कल मौसम कैसा रहेगा?"}) {
		t.Fatalf("asked %q", q)
	}
	if r := me.v.status().Recent; r[0].Intent != voice.Pause || r[1].Heard != "कल मौसम कैसा रहेगा?" {
		t.Fatalf("recent %+v", r)
	}
	if got := h.read(); !slices.Equal(got, []string{voice.LangHindiEnglish, voice.LangEnglish}) {
		t.Fatalf("read in %q, want the question in Hindi and English, the command in English", got)
	}

	me.cfg.Update(func(c *config.Config) error { c.Voice.Language = ""; return nil })
	if me.v.heavyQuestion() != nil {
		t.Fatal("a question reader with English chosen")
	}
	hindiFeed(t, me, eng, slices.Concat(fakePCM(1, 3), fakePCM(0, 2)), func() bool { return len(me.v.status().Recent) >= 3 && !me.v.claudeBusy() })
	if q := me.conv(0).questions(); len(q) != 2 || q[1] != "Kal mausam kaisa rahega?" {
		t.Fatalf("English: asked %q", q)
	}
}

// hindiFeed is micFeed with the light model eng.
func hindiFeed(t *testing.T, me *meetEnv, eng voiceEngine, pcm []byte, until func() bool) {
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
	go func() { defer close(done); me.v.listenOnce(ctx, eng) }()
	<-fed
	meetWait(t, "the microphone heard", until)
	cancel()
	<-done
}

// A question in Hindi and English waits longer for its reading than a command, at most hindiWaitMost.
func TestHindiWait(t *testing.T) {
	for _, c := range []struct {
		wait time.Duration
		secs float64
		want time.Duration
	}{{4 * time.Second, 2, 6 * time.Second}, {4 * time.Second, 6, 10 * time.Second}, {4 * time.Second, 20, hindiWaitMost},
		{10 * time.Second, 2, hindiWaitMost}} {
		if got := hindiWait(c.wait, int(c.secs*voice.Rate)); got != c.want {
			t.Errorf("hindiWait(%v, %v s) = %v, want %v", c.wait, c.secs, got, c.want)
		}
	}
}

// Claude is told about Hindi and English only when it's chosen.
func TestVoiceHindiPrompt(t *testing.T) {
	ce := newClaudeEnv(t)
	read := func() string {
		o, err := ce.v.claudeOptions()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(o.Prompt)
		return string(b)
	}
	if p := read(); p != claudecode.Prompt {
		t.Fatalf("English: %q", p)
	}
	ce.cfg.Update(func(c *config.Config) error { c.Voice.Language = config.SpeechHindiEnglish; return nil })
	if p := read(); p != claudecode.Prompt+claudecode.PromptHindiEnglish || !strings.Contains(p, "Devanagari") {
		t.Fatalf("Hindi and English: %q", p)
	}
}

// voiceTrack is the speech engine, keeping the voice each sentence was said with.
type voiceTrack struct {
	*fakeSpeech
	mu   sync.Mutex
	with []string // "voice: sentence"
}

func (v *voiceTrack) Say(text string) {
	v.fakeSpeech.mu.Lock()
	id := v.fakeSpeech.voice
	v.fakeSpeech.mu.Unlock()
	v.mu.Lock()
	v.with = append(v.with, id+": "+text)
	v.mu.Unlock()
	v.fakeSpeech.Say(text)
}

func (v *voiceTrack) said() []string { v.mu.Lock(); defer v.mu.Unlock(); return slices.Clone(v.with) }

// A sentence with Devanagari in it is read only by a Hindi voice: the chosen one if it's Hindi, else, with the default
// chosen, an installed one; otherwise the answer is shown and not read from there on (an English voice would spell
// it out or say nothing for a long while). English sentences keep the chosen voice.
func TestVoiceHindiSpeak(t *testing.T) {
	hemant := speak.Voice{ID: "hemant", Name: "Microsoft Hemant", Lang: "hi-IN"}
	answer := "It may rain tomorrow. कल बारिश हो सकती है। Take an umbrella."
	for _, c := range []struct {
		name   string
		voices []speak.Voice
		chosen string
		want   []string
		view   string
	}{
		{"no Hindi voice", fakeVoices, "", []string{": It may rain tomorrow."}, ""},
		{"default voice", append(slices.Clone(fakeVoices), hemant), "",
			[]string{": It may rain tomorrow.", "hemant: कल बारिश हो सकती है।", ": Take an umbrella."}, "Microsoft Hemant"},
		{"English voice chosen", append(slices.Clone(fakeVoices), hemant), "david", []string{"david: It may rain tomorrow."}, ""},
		{"Hindi voice chosen", append(slices.Clone(fakeVoices), hemant), "hemant",
			[]string{"hemant: It may rain tomorrow.", "hemant: कल बारिश हो सकती है।", "hemant: Take an umbrella."}, "Microsoft Hemant"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ce := newClaudeEnv(t)
			tr := &voiceTrack{fakeSpeech: newFakeSpeech()}
			tr.list = c.voices
			speakNew = func() (speak.Engine, error) { return tr, nil }
			speakVoices = func() ([]speak.Voice, error) { return c.voices, nil }
			ce.cfg.Update(func(cf *config.Config) error { cf.Voice.Claude.SpeakVoice = c.chosen; return nil })
			ce.say = answers(answer)
			ce.askSync("kal mausam")
			if got := tr.said(); !slices.Equal(got, c.want) {
				t.Fatalf("read %q, want %q", got, c.want)
			}
			if v := ce.v.hindiView().Voice; v != c.view {
				t.Errorf("view's voice %q, want %q", v, c.view)
			}
		})
	}
	// the natural voice reads English only
	ce := newClaudeEnv(t)
	ce.v.talk.mu.Lock()
	ce.v.talk.kind = config.SpeakNatural
	ok := ce.v.talkHindiSet(newFakeSpeech(), hemant, true)
	ce.v.talk.mu.Unlock()
	if ok {
		t.Fatal("the natural voice reads Hindi")
	}
	if _, ok := talkHindi([]speak.Voice{{ID: "lekha", Lang: "hi_IN"}}, ""); !ok {
		t.Fatal("a Mac's Hindi voice (hi_IN) isn't one")
	}
}

// An answer in Hindi is cut into sentences at "।" too, so the first is read while the rest streams.
func TestSentencesHindi(t *testing.T) {
	var got []string
	s := sentences{emit: func(x string) { got = append(got, x) }}
	for _, p := range []string{"कल बारिश हो", " सकती है। Take an", " umbrella. और ", "छाता।"} {
		s.add(p)
	}
	s.flush()
	if want := []string{"कल बारिश हो सकती है।", "Take an umbrella.", "और छाता।"}; !slices.Equal(got, want) {
		t.Fatalf("sentences %q", got)
	}
}
