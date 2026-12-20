// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"strings"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/speak"
	"orbit/internal/voice"
)

// Talking with Claude in Hindi and English (PROTOCOL 49.15). Config voice.language "hi-en" with a speech model that can
// read Hindi (the multilingual Whispers: config.SpeechHindiModels) reads a question for Claude in English or Hindi,
// whichever it is (Hindi in Devanagari, the English words in it mostly in Latin letters): only the question's own
// audio, after "Orbit, ask Claude" (voice.Session.Question), and a follow-up said without "Orbit". The light model
// still hears "Orbit" and the commands, which stay English, and meetings stay English (their transcript keeps only
// words in Latin letters). Claude is told the question may be Hindi, English or both and to answer in the same
// language; an answer with Devanagari in it is read aloud only by a Hindi voice of this PC, else it is shown and not
// read.

// hindiWaitMost caps how long a question in Hindi and English waits for its reading: the listener waits for it, and
// the microphone's audio queues meanwhile (about 20 s of it).
const hindiWaitMost = 15 * time.Second

// hindiWait is how long a question of n samples waits for the model's reading in Hindi and English before the light
// model's reading stands: its wait (voice.Model.Wait) once more for every 4 s of the question, at most hindiWaitMost.
// Hindi takes longer to read than English (more pieces a word): with Whisper large-v3-turbo a 5 s Hindi question took
// 3.5 to 5 s on a busy i7-13700KF, a 9 s one about 6 to 7 s.
func hindiWait(wait time.Duration, n int) time.Duration {
	return min(wait+wait*time.Duration(n)/time.Duration(4*voice.Rate), hindiWaitMost)
}

// heavyQuestion is the listener's voice.Session.Question: with Hindi and English chosen and the chosen model (one that
// can read Hindi) loaded, it reads a question in both languages; else nil (Final reads it, in English).
func (v *voiceState) heavyQuestion() voice.Transcriber {
	c := v.s.cfg.Get().Voice
	if !c.Hindi() {
		return nil
	}
	v.heavy.mu.Lock()
	eng, id := v.heavy.eng, v.heavy.id
	v.heavy.mu.Unlock()
	if eng == nil || id != c.Speech() {
		return nil
	}
	return heavyCommand{v: v, eng: eng, wait: heavyWait(id), lang: c.ReadLang(), model: id}
}

// langReader is a model that reads in a choice of languages (voice.Engine).
type langReader interface {
	TranscribeLang(samples []float32, lang string) (string, error)
}

// heavyReadIn is heavyRead in the languages lang (voice.LangHindiEnglish; a model that reads only English reads it in
// English).
func (v *voiceState) heavyReadIn(ctx context.Context, eng heavyReader, samples []float32, urgent bool, lang string) (string, error) {
	lr, ok := eng.(langReader)
	if !ok || lang == "" || lang == voice.LangEnglish {
		return v.heavyRead(ctx, eng, samples, urgent)
	}
	if err := v.heavy.gate.enter(ctx, urgent); err != nil {
		return "", err
	}
	defer v.heavy.gate.leave()
	return lr.TranscribeLang(samples, lang)
}

// claudePrompt is what Orbit adds to Claude Code's system prompt: claudecode.Prompt, and with Hindi and English chosen
// how to read and answer a question in them.
func (v *voiceState) claudePrompt() string {
	c := v.s.cfg.Get().Voice
	switch {
	case c.ReadLang() == config.SpeechHindiEnglish:
		return claudecode.Prompt + claudecode.PromptHindiEnglish
	case c.ReadLang() == config.SpeechEnglish:
		return claudecode.Prompt
	}
	var names []string
	for _, id := range c.Langs() {
		names = append(names, config.SpeechLanguageName(id))
	}
	return claudecode.Prompt + claudecode.PromptLanguages(names)
}

// hindiView is Hindi and English's part of GET /api/voice (Settings → Voice → Speech model).
type hindiView struct {
	Models []string `json:"models"` // the speech models that can read Hindi (ids of models)
	// Voice is the voice that reads answers in Hindi aloud: the name of a Hindi voice of this PC ("" = none, or the
	// natural voice is chosen: they are shown, not read)
	Voice string `json:"voice"`
}

func (v *voiceState) hindiView() hindiView {
	cl := v.s.cfg.Get().Voice.Claude
	hv := hindiView{Models: config.SpeechHindiModels}
	if !cl.Natural() {
		if h, ok := talkHindi(v.talkVoices(false), cl.SpeakVoice); ok {
			hv.Voice = h.Name
		}
	}
	return hv
}

// talkHindi is the voice that reads a sentence with Devanagari in it: the chosen voice when it is a Hindi one, else,
// with the system's default voice chosen, the first Hindi voice installed. None for a chosen voice of another
// language: it would spell the letters out or say nothing for a long while.
func talkHindi(voices []speak.Voice, chosen string) (speak.Voice, bool) {
	hindi := func(x speak.Voice) bool {
		l := strings.ToLower(x.Lang)
		return l == "hi" || strings.HasPrefix(l, "hi-") || strings.HasPrefix(l, "hi_")
	}
	for _, x := range voices {
		if (chosen == "" || x.ID == chosen) && hindi(x) {
			return x, true
		}
	}
	return speak.Voice{}, false
}

// talkHindiSet gets e ready to read a sentence with Devanagari in it with h (t.mu held; ok: there is one and the
// Windows or Mac engine reads, not the natural voice, which reads English); false: it isn't read.
func (v *voiceState) talkHindiSet(e speak.Engine, h speak.Voice, ok bool) bool {
	t := &v.talk
	if !ok || t.kind != config.SpeakWindows {
		return false
	}
	if h.ID != t.voice {
		if err := e.SetVoice(h.ID); err != nil {
			logf("voice: the Hindi voice for answers: %v", err)
			return false
		}
		t.voice = h.ID
	}
	return true
}
