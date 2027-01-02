// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/voice"
)

// A spoken answer (docs/PROTOCOL.md 40, "Speaking an answer"): a phone records the user's answer to an agent's question
// and sends the sound to the PC that asked, which writes it down with the best speech model it already has in memory
// (speechPick): Dictation's model, else the voice commands' model, in the language the user set (Dictation's, else
// the voice commands'), with the light model for what those can't read; it never waits for a big model to load. When
// the question has answers, the PC also says which one the words name (speechOption), forgivingly. The text goes back
// to the phone, which shows it for the user to check and send: this never answers the question. Nothing listens, no
// shortcut or setting changes, and it works with voice commands and Dictation switched off, as long as the speech
// files are installed (Settings → Voice). The sound and the text are never kept or logged: one log line says which
// model read it, in which language, how long it was and took, and whether it named an answer.
//
//	POST /api/agent/messages/{id}/speech (perm notify) body: PCM 16-bit little-endian, mono, 16 kHz, at most 60 s
//	  (Content-Type audio/L16;rate=16000;channels=1) → 200 {text, option?}; 404 no such message, or the question is
//	  closed; 413 longer than 60 s; 415 another format; 422 nothing heard; 503 "speech off" (no speech model on this PC)

const (
	agentSpeechMax  = 60 * voice.Rate * 2 // bytes: 60 s of 16 kHz mono 16-bit
	agentSpeechRead = 60 * time.Second    // the upload may take this long (a phone on a slow link)
	agentSpeechWait = 90 * time.Second    // … and the writing down this long (Dictation's model takes turns with a meeting's)
	agentSpeechOff  = "speech off"
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/agent/messages/{id}/speech", s.dev(auth.PermNotify, s.agentSpeech))
	})
}

// agentSpeechPath: the route's body may be up to agentSpeechMax (server.go's body limit).
func agentSpeechPath(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/speech") &&
		(strings.HasPrefix(r.URL.Path, "/api/agent/messages/") || strings.HasPrefix(r.URL.Path, "/api/agent/live/"))
}

// agentSpeechReady: this PC can write down a spoken answer now. Voice runs on this OS (Windows, macOS) and its
// runtime, light model and voice detector are installed; whether voice commands or Dictation are on doesn't matter.
func (s *Server) agentSpeechReady() bool {
	if !voiceSupported() {
		return false
	}
	v := s.voice()
	v.mu.Lock()
	installing := v.st.Installing
	v.mu.Unlock()
	return !installing && voice.Installed(voiceDir())
}

// agentSpeechFormat: Content-Type audio/L16 at 16 kHz, one channel (none said: one).
func agentSpeechFormat(ct string) bool {
	t, p, err := mime.ParseMediaType(ct)
	if err != nil || t != "audio/l16" || p["rate"] != "16000" {
		return false
	}
	ch, ok := p["channels"]
	return !ok || ch == "1"
}

func (s *Server) agentSpeech(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.amsg.mu.Lock()
	s.agentLocked()
	var why string
	var options []string
	switch m := s.agentFind(id); {
	case m == nil:
		why = errAgentGone.Error()
	case m.Kind != "question":
		why = "only questions take an answer"
	case m.State != "open":
		why = "this question is " + m.State
	default:
		options = slices.Clone(m.Options)
	}
	s.amsg.mu.Unlock()
	if why != "" {
		writeErr(w, http.StatusNotFound, why)
		return
	}
	s.speechWrite(w, r, options)
}

// speechWrite writes down the sound in r's body and answers with its text, and with the one of options it names. An
// answer to a question and a line of a live call (livecall_routes.go) share it.
func (s *Server) speechWrite(w http.ResponseWriter, r *http.Request, options []string) {
	if !s.agentSpeechReady() {
		writeErr(w, http.StatusServiceUnavailable, agentSpeechOff)
		return
	}
	if !agentSpeechFormat(r.Header.Get("Content-Type")) {
		writeErr(w, http.StatusUnsupportedMediaType, "send 16 kHz mono 16-bit PCM (audio/L16;rate=16000;channels=1)")
		return
	}
	if r.ContentLength > agentSpeechMax {
		writeErr(w, http.StatusRequestEntityTooLarge, "at most 60 seconds")
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(agentSpeechRead)) // the server's 30 s ReadTimeout is short for 1.9 MB on a slow link
	pcm, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agentSpeechMax))
	if err != nil {
		if _, big := errors.AsType[*http.MaxBytesError](err); big {
			writeErr(w, http.StatusRequestEntityTooLarge, "at most 60 seconds")
		} else {
			writeErr(w, http.StatusBadRequest, "the sound didn't arrive whole")
		}
		return
	}
	_ = rc.SetWriteDeadline(time.Now().Add(agentSpeechWait))
	start := time.Now()
	samples := voiceSamples(nil, pcm)
	text, read, err := s.voice().speechAnswer(samples)
	if err != nil {
		logf("agents: a spoken answer couldn't be written down: %v", err)
		writeErr(w, http.StatusServiceUnavailable, agentSpeechOff)
		return
	}
	option := speechOption(text, options)
	match := "no answers to match"
	switch {
	case option != "":
		match = "named an answer"
	case len(options) > 0:
		match = "named no answer"
	}
	if text == "" {
		match = "nothing heard"
	}
	// never the words: which model, the language, the sound's length, the time it took, whether it named an answer
	logf("agents: a spoken answer: %s, %.1f s of sound, read in %.1f s, %s", read, float64(len(samples))/voice.Rate,
		time.Since(start).Seconds(), match)
	switch {
	case text == "":
		writeErr(w, http.StatusUnprocessableEntity, "nothing heard")
	case option != "":
		writeJSON(w, http.StatusOK, map[string]string{"text": text, "option": option})
	default:
		writeJSON(w, http.StatusOK, map[string]string{"text": text})
	}
}

// speechAnswer writes down samples (16 kHz mono) as Dictation reads a dictation: the light model (loaded for this
// unless something else holds it already), and the best model already in memory (speechPick) for each piece it can
// read in time; a reading never waits for a big model to load. "" when nothing was said. read says which models read
// it, in which language, for the log. The models are let go at once (freed unless something else uses them).
func (v *voiceState) speechAnswer(samples []float32) (text string, read speechRead, err error) {
	eng, err := v.acquire()
	if err != nil {
		return "", read, err
	}
	defer v.release()
	vad, err := eng.Detector()
	if err != nil {
		return "", read, err
	}
	defer vad.Close()
	c := v.s.cfg.Get().Voice
	read = speechRead{model: config.SpeechLight, lang: config.SpeechEnglish}
	var final voice.Transcriber
	if id, hindi := speechPick(c, v.speechLoaded); id != "" {
		if r, free, _ := v.speechOpen(id); r != nil {
			defer free()
			h := heavyCommand{v: v, eng: r, wait: heavyWait(id), model: id, use: useDictation}
			if hindi {
				h.lang, read.lang = c.DictReadLang(), c.DictReadLang()
			}
			read.model = id
			final = &speechPieces{t: h, read: &read}
		}
	}
	d := &voice.Dictation{Engine: speechCounted(eng, config.SpeechLight, useDictation), VAD: vad, Final: final}
	d.Feed(samples)
	return strings.TrimSpace(d.Text()), read, nil
}

// speechPick is the model that reads a spoken answer besides the light one, and whether in Hindi and English: the
// one Dictation reads with when it is in memory, else the voice commands' one when it is, never one that has to load
// first ("" = the light model alone). The language is the one the user set: Dictation's own, else the voice
// commands', in Hindi only with a model that can read it. loaded says whether a model is in memory now.
func speechPick(c config.Voice, loaded func(id string) bool) (id string, hindi bool) {
	for _, m := range []string{c.DictSpeech(), c.Speech()} {
		if m != "" && m != config.SpeechLight && loaded(m) {
			return m, c.DictReadLang() != config.SpeechEnglish && slices.Contains(config.SpeechHindiModels, m)
		}
	}
	return "", false
}

// speechRead is what read a spoken answer, for its log line: the model picked, its language, and how many of the
// pieces it heard it read itself (the light model read the others: it was too slow, or heard no words).
type speechRead struct {
	model, lang   string
	pieces, ownly int
}

func (r speechRead) String() string {
	if r.model == config.SpeechLight {
		return "the light model, en"
	}
	out := r.model + ", " + r.lang
	if r.pieces > r.ownly {
		out += fmt.Sprintf(" (the light model read %d of %d pieces)", r.pieces-r.ownly, r.pieces)
	}
	return out
}

// speechPieces counts the pieces the picked model read (speechRead).
type speechPieces struct {
	t    voice.Transcriber
	read *speechRead
}

func (c *speechPieces) Transcribe(samples []float32) (string, error) {
	c.read.pieces++
	t, err := c.t.Transcribe(samples)
	if err == nil && voice.HasWords(t) {
		c.read.ownly++
	}
	return t, err
}

// speechLoaded: model id is in memory now, for voice commands or for a use of its own.
func (v *voiceState) speechLoaded(id string) bool {
	v.heavy.mu.Lock()
	slot := v.heavy.eng != nil && v.heavy.id == id
	v.heavy.mu.Unlock()
	return slot || v.ownLoaded(id)
}
