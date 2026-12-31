// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// The quick launcher's shortcut opens voice (PROTOCOL 49.20): Settings → This PC → Quick search → "The shortcut
// opens" Search box (the default, config voice.launcher "") or Voice ("voice"). With Voice a press starts listening at
// once for one sentence, no "Orbit" needed, and the launcher opens to show it; the island shows the listening pill
// and the words as they come. The launcher's microphone button does the same with either choice. It works with voice
// commands off, as Dictation does: the listener's audio while it runs, else the chosen microphone opened for the
// sentence only (the models loaded meanwhile and freed after).
//
// What it's in, and what ends each (every state has an exit, and none leaves anything on the island):
//
//	idle       a press (launcher hidden) or the microphone button → listening; refused (no microphone or model,
//	           paused, gaming, training, a dictation going on) → idle, the island says why for a moment
//	listening  a piece with words and the pause after it → acting (the launcher hides); nothing said for keyQuiet →
//	           idle, "Didn't catch that"; keyLongest of audio → acting with what's there; the shortcut again →
//	           idle, the launcher hides; typing in the launcher → idle there, it's the search box with what was typed;
//	           the launcher closing (Esc, a click elsewhere) → idle; the microphone going away, or no audio for
//	           keyWatchdog → idle with a message; Orbit pausing, gaming mode → idle
//	acting     the sentence is said to Orbit as "Orbit, <sentence>" is (command, voice_open.go): a command it's sure of
//	           runs, else Claude takes it (voice_fallback.go) or "Did you mean…?" asks; "ask Claude …" goes to Ask
//	           Claude. It ends with its result on the island (which goes by itself); the shortcut pressed while Claude
//	           thinks cancels that call, and while a confirmation is up answers it No.
//
//	GET  /api/voice/key       (local) → keyView: the settings of PROTOCOL 49.20 and what they need here
//	PUT  /api/voice/key       (local) {launcher?, fallback?, fallbackModel?, meetModel?, meetSpeech?} → keyView
//	GET  /api/voice/key/now   (a session, locked too) → {can, run, listening, text}: for the launcher page
//	POST /api/voice/key/now   (a session, locked too) {op: "listen" | "typed" | "cancel" | "shown" | "hidden", run?}
//	                          → the same; "shown" also {query}, once, when the glass shell opened it with a text

const (
	keyMode    = "launcher"      // the dictRun's mode: listening for the launcher's shortcut
	keyAskMode = "ask"           // … for a question for Claude, the microphone opened on demand (PROTOCOL 49.22)
	keyQuiet   = 6 * voice.Rate  // nothing said this long after the press: it ends
	keyLongest = 15 * voice.Rate // a sentence is cut here
	keyAskMost = 24 * voice.Rate // … a question here (a little under keyWatchdog, which would end it first)
	keyHeard   = "Listening…"
)

// What a listening is for (keyRun.kind).
const (
	keyForLauncher = iota // the launcher's shortcut or its microphone button
	keyForAsk             // the Ask Claude shortcut while nothing else listens (On demand, PROTOCOL 49.22)
	keyForFollow          // a follow-up question after Claude's answer while nothing else listens (the same)
)

// keyWatchdog ends listening when the audio stops coming (a variable for tests).
var keyWatchdog = 25 * time.Second

// keyLauncher: this Orbit has a quick launcher with a shortcut (a variable for tests).
var keyLauncher = func(s *Server) bool { return s.opt.Shell != nil && len(platform.LauncherKeys) > 0 }

// keyState is the launcher shortcut's voice part of voiceState.
type keyState struct {
	mu   sync.Mutex
	run  *keyRun // listening (nil: not)
	runs int
	act  *keyAct // a call to Claude for what Orbit didn't know (voice_fallback.go)
	up   bool    // the launcher's page says it shows
}

// keyAct is a call to Claude going on.
type keyAct struct{ cancel context.CancelFunc }

// keyRun is one listening, from the press to the sentence's end.
type keyRun struct {
	id   int
	kind int           // keyForLauncher, keyForAsk or keyForFollow
	d    *dictRun      // its audio, as Dictation's (the listener's tap, or the microphone)
	done chan struct{} // closed once it's over: listened, and acted on what was said
	mu   sync.Mutex
	text string // the words so far
}

// How listening ended.
const (
	keySaid    = iota // a sentence (or what was there at keyLongest)
	keyNothing        // nothing was said
	keyCancel         // the person ended it (the shortcut, typing, the launcher closing, a pause): nothing to show
	keyFailed         // it couldn't listen: the island says why
)

// keySupported: the shortcut can open voice here: speech (Windows, Mac) and a quick launcher.
func (s *Server) keySupported() bool { return voiceSupported() && keyLauncher(s) }

// LauncherVoice is told about a press of the quick launcher's shortcut that LauncherHotkey left to the launcher
// (cmd/orbit). true: it was voice's: it stopped what voice was doing (listening, Claude thinking, a confirmation) and
// hid the launcher, which stays as it is; false: open or close the launcher as always. With the shortcut opening
// voice, a press while the launcher is hidden starts listening first, and the launcher opens to show it.
func (s *Server) LauncherVoice() bool {
	v := s.voice()
	v.keyYield() // a follow-up's listening lets the microphone go: the press is the launcher's (PROTOCOL 49.22)
	if v.keyStop() {
		hideLauncher()
		return true
	}
	if !s.cfg.Get().Voice.LauncherListens() || !s.keySupported() || v.keyUp() {
		return false
	}
	v.keyStart()
	return false
}

func (v *voiceState) keyUp() bool {
	v.key.mu.Lock()
	defer v.key.mu.Unlock()
	return v.key.up
}

// keyStop stops whatever the shortcut's voice is doing; false: nothing was going on.
func (v *voiceState) keyStop() bool {
	v.key.mu.Lock()
	r, act := v.key.run, v.key.act
	v.key.run, v.key.act = nil, nil
	v.key.mu.Unlock()
	if r != nil {
		r.d.finish(false)
	}
	if act != nil {
		act.cancel()
	}
	confirm := v.fallbackConfirmOff()
	return r != nil || act != nil || confirm
}

// keyEnd ends listening run id, if it still is (the launcher page: typing, closing).
func (v *voiceState) keyEnd(id int) {
	v.key.mu.Lock()
	r := v.key.run
	if r == nil || r.id != id {
		r = nil
	} else {
		v.key.run = nil
	}
	v.key.mu.Unlock()
	if r != nil {
		r.d.finish(false)
	}
}

// keyEndKind ends the listening going on if it is for kind; false: none was.
func (v *voiceState) keyEndKind(kind int) bool {
	v.key.mu.Lock()
	r := v.key.run
	if r == nil || r.kind != kind {
		v.key.mu.Unlock()
		return false
	}
	v.key.run = nil
	v.key.mu.Unlock()
	r.d.finish(false)
	return true
}

// keyYield ends a follow-up's listening at once (PROTOCOL 49.22), so a shortcut pressed meanwhile gets the microphone:
// the launcher's, Ask Claude's or a Dictation's. false: none was going on.
func (v *voiceState) keyYield() bool {
	v.key.mu.Lock()
	r := v.key.run
	if r == nil || r.kind != keyForFollow {
		v.key.mu.Unlock()
		return false
	}
	v.key.run = nil
	v.key.mu.Unlock()
	r.d.finish(false)
	v.dict.mu.Lock()
	if v.dict.run == r.d {
		v.dict.run = nil
	}
	v.dict.mu.Unlock()
	return true
}

// keyWhyNot is why listening can't start now ("" when it can).
func (v *voiceState) keyWhyNot() string {
	c := v.s.cfg.Get().Voice
	v.mu.Lock()
	training, installing := v.training > 0, v.st.Installing
	v.mu.Unlock()
	switch {
	case v.s.paused():
		return v.s.pausedWord()
	case v.gameRest():
		return "Gaming mode: voice is off"
	case v.saverRest():
		return saverVoiceText
	case training:
		return "Try again once voice training is done"
	case c.Mic == "":
		return dictNoMic
	case installing:
		return "The speech model is still downloading"
	case !voice.Installed(voiceDir()):
		return "Download the speech model in Settings → Voice first"
	}
	return ""
}

// keyStart starts listening for one sentence: its run's id, or 0 and why not (the island says it).
func (v *voiceState) keyStart() (int, string) { return v.keyStartFor(keyForLauncher) }

// keyStartFor starts listening for one sentence for kind: its run's id, or 0 and why not (for the launcher the island
// says it; the callers of the others say it, or nothing).
func (v *voiceState) keyStartFor(kind int) (int, string) {
	if why := v.keyWhyNot(); why != "" {
		if kind == keyForLauncher {
			v.keySay(why, "bad")
		}
		return 0, why
	}
	v.keyYield()
	mode := keyMode
	if kind != keyForLauncher {
		mode = keyAskMode
	}
	d := &dictRun{mode: mode, at: dictClock(), end: make(chan bool, 1), wake: make(chan struct{}, 1)}
	v.dict.mu.Lock()
	if v.dict.run != nil { // a dictation, or listening already
		v.dict.mu.Unlock()
		return 0, "Already listening"
	}
	v.dict.run = d // a Dictation shortcut starts nothing meanwhile, and a pause ends this (dictCancel)
	v.dict.mu.Unlock()
	v.key.mu.Lock()
	v.key.runs++
	r := &keyRun{id: v.key.runs, kind: kind, d: d, done: make(chan struct{})}
	v.key.run = r
	v.key.mu.Unlock()
	go v.keyGo(r)
	return r.id, ""
}

// keyGo listens for r's sentence, then acts on it.
func (v *voiceState) keyGo(r *keyRun) {
	defer close(r.done)
	if r.kind == keyForAsk {
		v.claudeWarm() // as when "ask Claude" is heard: Claude gets ready while the question is said
	}
	text, end := v.keyListen(r)
	v.dict.mu.Lock()
	if v.dict.run == r.d {
		v.dict.run = nil
	}
	v.dict.mu.Unlock()
	v.key.mu.Lock()
	if v.key.run == r {
		v.key.run = nil
	}
	v.key.mu.Unlock()
	if r.kind != keyForLauncher { // a question for Claude (On demand, PROTOCOL 49.22)
		v.keyAsked(r, text, end)
		return
	}
	switch {
	case end == keyCancel:
		v.s.HideCard(voiceCardID)
	case end == keyFailed:
		hideLauncher()
	case end == keyNothing || !voice.HasWords(text):
		hideLauncher()
		v.keySay(dictNothing, "")
	default:
		hideLauncher() // what was said acts on the app in front, not on the launcher
		v.keyAct(text)
	}
}

// keyAsked ends a listening for a question: what was said goes to Ask Claude. A follow-up that heard nothing ends
// without a word (the answer's card says when its window closes).
func (v *voiceState) keyAsked(r *keyRun, text string, end int) {
	r.mu.Lock()
	shown := r.text != ""
	r.mu.Unlock()
	switch {
	case end == keyCancel, end == keyFailed:
		if end == keyCancel && (r.kind == keyForAsk || shown) {
			v.s.HideCard(voiceCardID)
		}
	case end == keyNothing || !voice.HasWords(text):
		if r.kind == keyForAsk {
			v.keySay(dictNothing, "")
		} else if shown {
			v.s.HideCard(voiceCardID)
		}
	default:
		v.claudeAsk(strings.TrimSpace(text))
	}
}

// keyListen listens to r until a sentence was said (keySaid, with its text) or it ends otherwise.
func (v *voiceState) keyListen(r *keyRun) (string, int) {
	c := v.s.cfg.Get().Voice
	quiet, longest := keyQuiet, keyLongest
	switch r.kind {
	case keyForAsk:
		longest = keyAskMost
	case keyForFollow: // the follow-up window, and the answer's card says "Listening…" already
		quiet, longest = int(claudeFollowFor/time.Second)*voice.Rate, keyAskMost
	}
	if r.kind != keyForFollow {
		v.keyShow(r, "")
	}
	// the audio first, so nothing said while the models load is lost: the listener's, else the microphone's own
	var micDone <-chan struct{}
	if v.status().Listening {
		v.dict.mu.Lock()
		v.dict.tap = r.d
		v.dict.mu.Unlock()
		defer func() {
			v.dict.mu.Lock()
			if v.dict.tap == r.d {
				v.dict.tap = nil
			}
			v.dict.mu.Unlock()
		}()
	} else {
		st, err := audioCapture(c.Mic, func(b []byte) { r.d.push(voiceSamples(nil, b), v.talkPlaying()) })
		if err != nil {
			v.keySay(dictMicGone, "bad")
			return "", keyFailed
		}
		defer st.Stop()
		micDone = st.Done()
	}
	eng, err := v.acquire()
	if err != nil {
		logf("voice: the launcher's shortcut: %v", err)
		v.keySay("Couldn’t load the speech model", "bad")
		return "", keyFailed
	}
	defer v.release()
	if c.Heavy() { // the chosen model reads it, as it reads a command
		if _, why := v.heavyAcquire(c.Speech()); why == "" {
			defer v.heavyRelease()
		}
	}
	vad, err := eng.Detector()
	if err != nil {
		logf("voice: the launcher's shortcut: %v", err)
		v.keySay("Couldn’t load the speech model", "bad")
		return "", keyFailed
	}
	defer vad.Close()
	d := &voice.Dictation{Engine: eng, VAD: vad, Final: v.heavyFinal(), Live: func(t string) {
		if t != "" || r.kind != keyForFollow {
			v.keyShow(r, t)
		}
	}}
	d.Engine, d.Final = speechCounted(eng, config.SpeechLight, useShortcut), speechUse(d.Final, useShortcut) // usage.go
	watchdog := time.NewTimer(keyWatchdog)
	defer watchdog.Stop()
	// over: a sentence was said, the longest was reached, or nothing was said for keyQuiet
	over := func() (bool, int) {
		pieces, n := r.d.take()
		for _, p := range pieces {
			d.Feed(p)
		}
		switch {
		case d.Said() || n >= longest:
			return true, keySaid
		case n >= quiet && !d.Speaking() && d.So() == "":
			return true, keyNothing
		}
		return false, 0
	}
	for {
		select {
		case <-r.d.end: // stopped: the shortcut, typing, the launcher closing, a pause
			return "", keyCancel
		case <-r.d.wake:
			if done, end := over(); done {
				return d.Text(), end
			}
		case <-micDone:
			over()
			if t := d.Text(); voice.HasWords(t) {
				return t, keySaid
			}
			v.keySay(dictMicGone, "bad")
			return "", keyFailed
		case <-watchdog.C:
			over()
			return d.Text(), keySaid
		}
	}
}

// keyShow shows the listening pill with the words so far ("" before the first).
func (v *voiceState) keyShow(r *keyRun, text string) {
	r.mu.Lock()
	r.text = text
	r.mu.Unlock()
	t := keyHeard
	if text != "" {
		t = dictTail(text)
	}
	v.mu.Lock()
	v.shown = "" // the listener's pill isn't up: it never takes this one away
	v.mu.Unlock()
	v.s.ShowCard(platform.IslandCard{ID: voiceCardID, Kind: "info", Icon: "mic", Style: voiceCardStyle, Text: t,
		Accent: "live", Until: time.Now().Add(keyWatchdog + 5*time.Second)}, nil)
}

// keySay shows a short line on the voice pill (accent "bad": in red, a little longer).
func (v *voiceState) keySay(text, accent string) {
	d := dictSaid
	if accent == "bad" {
		d = claudeErrShow
	}
	v.s.ShowCard(platform.IslandCard{ID: voiceCardID, Kind: "info", Icon: "mic", Style: voiceCardStyle, Text: text,
		Accent: accent, Until: time.Now().Add(d)}, nil)
}

// keyAct does what a sentence said after the shortcut says, as "Orbit, <sentence>" would (command), off the
// listening loop and waiting for it: "ask Claude …" goes to Ask Claude while it's on; else each command in it runs,
// or Claude takes it (voice_fallback.go), or "Did you mean…?" asks.
func (v *voiceState) keyAct(text string) {
	c := v.s.cfg.Get().Voice
	heard := strings.TrimSpace(text)
	if q, ok := voice.AskAfterKey(text, c.Aliases); ok && voice.HasWords(q) && v.claudeOn() {
		v.claudeAsk(q)
		return
	}
	cmds := voice.Sentence(text, c.Aliases, v.s.voiceTargets())
	v.mu.Lock()
	v.shown = ""
	v.mu.Unlock()
	if len(cmds) == 1 && slices.Contains(voiceStops, cmds[0].Rest) && v.claudeStop() { // as "Orbit, stop" does
		v.result(heard, "claude", "Stopped", nil, "")
		return
	}
	for _, cmd := range cmds {
		v.command(heard, cmd)
	}
}

// ---- API ------------------------------------------------------------------------------------------------------

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/voice/key", s.localOnly(s.getVoiceKey))
		s.mux.Handle("PUT /api/voice/key", s.localOnly(s.putVoiceKey))
		s.mux.Handle("GET /api/voice/key/now", s.sessionAny(s.getVoiceKeyNow))
		s.mux.Handle("POST /api/voice/key/now", s.sessionAny(s.postVoiceKeyNow))
	})
}

// keyView is the settings of PROTOCOL 49.20 and what they need here.
type keyView struct {
	Supported     bool    `json:"supported"`       // the shortcut can open voice here (speech and a quick launcher)
	Launcher      string  `json:"launcher"`        // what the shortcut opens: "search" | "voice"
	Key           string  `json:"key"`             // the shortcut ("Alt+Space"; "": none is registered)
	Claude        bool    `json:"claudeSupported"` // Claude Code can be asked here (Windows, Mac)
	Found         bool    `json:"found"`           // Claude Code is installed where Ask Claude looks for it
	Fallback      bool    `json:"fallback"`        // Claude takes what Orbit doesn't know
	FallbackModel string  `json:"fallbackModel"`   // its model ("" = fastModel)
	MeetModel     string  `json:"meetModel"`       // meetings' Claude model (config.Voice.MeetModel)
	MeetSpeech    string  `json:"meetSpeech"`      // meetings' speech model ("" = the one commands use)
	FastModel     string  `json:"fastModel"`       // the quick calls' default
	Mic           bool    `json:"mic"`             // a microphone is chosen in Settings → Voice
	Installed     bool    `json:"installed"`       // the speech model is on this PC
	Installing    bool    `json:"installing"`
	Progress      float64 `json:"progress,omitempty"`
}

func (s *Server) keyView() keyView {
	v := s.voice()
	c := s.cfg.Get().Voice
	st := v.status()
	kv := keyView{Supported: s.keySupported(), Launcher: "search", Key: s.launcherKeyName(), Claude: voiceSupported(),
		Fallback: c.Fallback.On, FallbackModel: c.Fallback.Model, MeetModel: c.MeetModel(), MeetSpeech: c.Meeting.Speech,
		FastModel: config.ClaudeModelFast, Mic: c.Mic != "", Installed: st.Installed, Installing: st.Installing, Progress: st.Progress}
	if c.LauncherListens() {
		kv.Launcher = "voice"
	}
	if kv.Claude {
		kv.Found = v.claudeAny()
	}
	return kv
}

func (s *Server) getVoiceKey(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.keyView())
}

func (s *Server) putVoiceKey(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		Launcher      *string `json:"launcher"`
		Fallback      *bool   `json:"fallback"`
		FallbackModel *string `json:"fallbackModel"`
		MeetModel     *string `json:"meetModel"`
		MeetSpeech    *string `json:"meetSpeech"`
	}
	if !decode(w, r, &in) {
		return
	}
	cur := st.Get().Voice
	voiceOn := false
	if in.Launcher != nil {
		switch *in.Launcher {
		case "search":
		case "voice":
			switch {
			case !s.keySupported():
				writeErr(w, http.StatusBadRequest, "Voice from the shortcut needs Windows, a Mac or Linux")
				return
			case cur.Mic == "":
				writeErr(w, http.StatusBadRequest, dictNoMic)
				return
			}
			voiceOn = !cur.LauncherListens()
		default:
			writeErr(w, http.StatusBadRequest, `launcher must be "search" or "voice"`)
			return
		}
	}
	if in.Fallback != nil && *in.Fallback && !voiceSupported() {
		writeErr(w, http.StatusBadRequest, "Claude needs Windows, a Mac or Linux")
		return
	}
	for _, m := range []*string{in.FallbackModel, in.MeetModel} {
		if m != nil && (len(*m) > config.MaxClaudeModel || !claudecode.ValidModel(*m)) {
			writeErr(w, http.StatusBadRequest, "not a model name")
			return
		}
	}
	if in.MeetSpeech != nil && *in.MeetSpeech != "" && !slices.Contains(config.SpeechModels, *in.MeetSpeech) {
		writeErr(w, http.StatusBadRequest, "unknown speech model")
		return
	}
	_, err := st.Update(func(c *config.Config) error {
		if in.Launcher != nil {
			c.Voice.Launcher = config.LauncherSearch
			if *in.Launcher == "voice" {
				c.Voice.Launcher = config.LauncherVoice
			}
		}
		if in.Fallback != nil {
			c.Voice.Fallback.On = *in.Fallback
		}
		if in.FallbackModel != nil {
			c.Voice.Fallback.Model = *in.FallbackModel
		}
		if in.MeetModel != nil {
			c.Voice.Meeting.ClaudeModel = cmp.Or(*in.MeetModel, config.ClaudeModelDefault) // its own from now on
		}
		if in.MeetSpeech != nil {
			c.Voice.Meeting.Speech = *in.MeetSpeech
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	if voiceOn {
		s.voice().dictInstall() // the speech model, as voice commands download it (nothing when it's there)
	}
	writeJSON(w, http.StatusOK, s.keyView())
}

// keyNow is the launcher page's view of listening.
type keyNow struct {
	Can       bool   `json:"can"`             // listening can start here now (the microphone button)
	Run       int    `json:"run"`             // the listening's id (0: none)
	Listening bool   `json:"listening"`       // it goes on
	Text      string `json:"text"`            // the words so far
	Query     string `json:"query,omitempty"` // the answer to "shown", once: what the search box starts with (heldText)
}

func (s *Server) keyNowView() keyNow {
	v := s.voice()
	n := keyNow{Can: s.keySupported() && v.keyWhyNot() == ""}
	v.key.mu.Lock()
	r := v.key.run
	v.key.mu.Unlock()
	if r != nil && r.kind == keyForLauncher { // a question for Claude (PROTOCOL 49.22) isn't the launcher's
		r.mu.Lock()
		n.Run, n.Listening, n.Text = r.id, true, r.text
		r.mu.Unlock()
	}
	return n
}

func (s *Server) getVoiceKeyNow(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.keyNowView())
}

func (s *Server) postVoiceKeyNow(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op  string `json:"op"`
		Run int    `json:"run"`
	}
	if !decode(w, r, &in) {
		return
	}
	v := s.voice()
	switch in.Op {
	case "listen": // the microphone button
		if !s.keySupported() {
			writeErr(w, http.StatusBadRequest, "Voice needs Windows, a Mac or Linux")
			return
		}
		if _, why := v.keyStart(); why != "" {
			writeErr(w, http.StatusConflict, why)
			return
		}
	case "typed", "cancel": // typing turned it into the search box; the launcher closed
		v.keyEnd(in.Run)
	case "shown", "hidden":
		v.key.mu.Lock()
		v.key.up = in.Op == "shown"
		v.key.mu.Unlock()
		if in.Op == "shown" && s.checkSession(r) != sessionLocked { // locked, its field takes the PIN
			n := s.keyNowView()
			n.Query = s.launcherText.take()
			writeJSON(w, http.StatusOK, n)
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, `op must be "listen", "typed", "cancel", "shown" or "hidden"`)
		return
	}
	writeJSON(w, http.StatusOK, s.keyNowView())
}
