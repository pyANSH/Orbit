// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// The Ask Claude shortcuts (PROTOCOL 49.16): global shortcuts, each off until picked in Settings (shell.go,
// platform/hotkeyclaude.go), and the same actions in the command palette and the quick launcher. Each press says on
// the island what it did, or why it couldn't (in red, as the meeting shortcuts do: meeting_keys.go).
//
//   - Ask Claude: waits for a question as if "Orbit, ask Claude" had just been said (voice.Session.AskKey, on the
//     listener's goroutine); a press while it waits or the question is said takes it back; a press while an answer
//     is written stops it. With voice listening On demand (PROTOCOL 49.22) and no listener running, a press opens the
//     microphone for one question instead (voice_key.go's listening, keyForAsk).
//   - Chat: opens the chat in the Orbit window, as the island's Reply does.
//   - New conversation: as the chat's New conversation.
//   - Continue in a terminal: the running conversation (the meeting's while one is on), as the chat's Open in terminal.
//   - Language: switches questions between Hindi and English, and English (49.15); to Hindi and English only when the
//     speech model it needs is chosen and downloaded.
//
//	POST /api/voice/claude/key (local) {action} → {ok} (400 for an unknown action; 409 {error} when it couldn't: the
//	island says so too)

// claudeKeys is the Ask Claude shortcut's link to the listener.
type claudeKeys struct {
	once    sync.Once
	press   chan struct{} // a press for the listener (at most one waits)
	waiting atomic.Bool   // the listener waits for a question or hears one (voice.Session.AskWaiting)
}

// presses is the channel the listener takes presses from.
func (k *claudeKeys) presses() chan struct{} {
	k.once.Do(func() { k.press = make(chan struct{}, 1) })
	return k.press
}

// What the island says.
const (
	claudeKeyStopped  = "Stopped"
	claudeKeyNew      = "New conversation"
	claudeKeyTerminal = "Opened in a terminal"
	claudeKeyNoConv   = "There’s no conversation to continue yet"
	claudeKeyLangHi   = "Ask Claude: Hindi and English"
	claudeKeyLangEn   = "Ask Claude: English"
)

var (
	errClaudeKeyOff   = errors.New("Turn on Ask Claude first")
	errClaudeKeyUnkn  = errors.New("unknown action")
	errClaudeKeyNoMic = errors.New("The microphone isn’t connected")
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/voice/claude/key", s.localOnly(s.voiceClaudeKey))
	})
}

// ClaudeHotkey is told about each press of an Ask Claude shortcut (cmd/orbit): action is one of
// platform.ClaudeHotkeys.
func (s *Server) ClaudeHotkey(action string) { s.claudeKey(action) }

// claudeKey does what action's shortcut does; why it couldn't shows on the island and is returned.
func (s *Server) claudeKey(action string) error {
	v := s.voice()
	var err error
	switch action {
	case platform.HotkeyClaude:
		err = v.askKey()
	case platform.HotkeyClaudeChat:
		s.Show(SheetIntent("claude", ""))
	case platform.HotkeyClaudeNew:
		err = v.newKey()
	case platform.HotkeyClaudeTerminal:
		err = s.terminalKey()
	case platform.HotkeyClaudeLang:
		err = s.langKey()
	default:
		return errClaudeKeyUnkn
	}
	if err != nil {
		v.meetCard(err.Error(), "bad")
	}
	return err
}

// askKey is a press of the Ask Claude shortcut: an answer being written stops; else the listener waits for a question
// (or takes the wait back).
func (v *voiceState) askKey() error {
	if v.askOnDemand() {
		return v.askKeyDemand()
	}
	if !v.keys.waiting.Load() && v.claudeBusy() {
		v.claudeStop()
		v.meetCard(claudeKeyStopped, "")
		return nil
	}
	if err := v.askKeyWhyNot(); err != nil {
		return err
	}
	if !v.keys.waiting.Load() {
		v.talkStop() // a question asked now replaces the last answer, also while it's read aloud
	}
	select {
	case v.keys.presses() <- struct{}{}:
	default: // one is waiting for the listener already
	}
	return nil
}

// askKeyWhyNot is why nobody listens for a question now (nil: the listener does).
func (v *voiceState) askKeyWhyNot() error {
	c := v.s.cfg.Get().Voice
	st := v.status()
	v.mu.Lock()
	training := v.training > 0
	v.mu.Unlock()
	switch {
	case v.s.paused():
		return errors.New(v.s.pausedWord())
	case !c.Enabled:
		return errors.New("Turn on voice commands first")
	case !c.Claude.Enabled:
		return errClaudeKeyOff
	case st.Paused:
		return errVoiceHeld
	case st.Gaming:
		return errors.New("Gaming mode: voice commands are off")
	case training:
		return errors.New("Ask again once voice training is done")
	case st.MicMissing:
		return errClaudeKeyNoMic
	case !st.Listening:
		return errors.New("Voice commands aren’t listening yet")
	}
	return nil
}

// askOnDemand: a press opens the microphone itself (PROTOCOL 49.22): voice listens on demand and the listener isn't
// running (it does during a meeting, and then takes the press as it does when voice listens all the time).
func (v *voiceState) askOnDemand() bool {
	return !v.s.cfg.Get().Voice.Live() && !v.status().Listening
}

// askKeyDemand is a press of the Ask Claude shortcut with voice listening on demand: a press while the question is
// awaited or said takes it back; while an answer is written it stops it; else the microphone is opened for one question
// (as the launcher's shortcut opens it for one sentence: voice_key.go).
func (v *voiceState) askKeyDemand() error {
	if v.keyEndKind(keyForAsk) {
		return nil
	}
	if v.claudeBusy() {
		v.claudeStop()
		v.meetCard(claudeKeyStopped, "")
		return nil
	}
	if err := v.askDemandWhyNot(); err != nil {
		return err
	}
	v.talkStop() // a question asked now replaces the last answer, also while it's read aloud
	if _, why := v.keyStartFor(keyForAsk); why != "" {
		return errors.New(why)
	}
	return nil
}

// askDemandWhyNot is why the microphone can't be opened for a question now (nil: it can).
func (v *voiceState) askDemandWhyNot() error {
	c := v.s.cfg.Get().Voice
	switch {
	case v.s.paused():
		return errors.New(v.s.pausedWord())
	case !c.Enabled:
		return errors.New("Turn on voice commands first")
	case !c.Claude.Enabled:
		return errClaudeKeyOff
	case v.voiceHeld():
		return errVoiceHeld
	}
	if why := v.keyWhyNot(); why != "" {
		return errors.New(why)
	}
	return nil
}

// askKeyHeard is a press the listener took (its goroutine): sess waits for a question, or doesn't any more.
func (v *voiceState) askKeyHeard(sess *voice.Session) {
	if sess.AskKey() {
		v.claudeWarm() // as when "ask Claude" is heard: Claude gets ready while the question is said
	}
	v.keys.waiting.Store(sess.AskWaiting())
}

// newKey ends the running conversation: the next question starts a new one.
func (v *voiceState) newKey() error {
	switch {
	case !v.claudeOn():
		return errClaudeKeyOff
	case v.meetOn():
		return errors.New("Not while a meeting is on")
	}
	v.chatNew()
	v.meetCard(claudeKeyNew, "")
	return nil
}

// terminalKey opens the running conversation (the meeting's while one is on) in a terminal.
func (s *Server) terminalKey() error {
	v := s.voice()
	if !v.claudeOn() {
		return errClaudeKeyOff
	}
	id := v.chatView().Session
	if id == "" {
		return errors.New(claudeKeyNoConv)
	}
	if code, why := s.claudeTerminal(id); code != http.StatusOK {
		return errors.New(strings.TrimSuffix(why, "."))
	}
	v.meetCard(claudeKeyTerminal, "")
	return nil
}

// langKey switches questions between Hindi and English, and English. Hindi needs a speech model that reads it, chosen
// and downloaded: without one nothing changes.
func (s *Server) langKey() error {
	c := s.cfg.Get().Voice
	if len(c.Languages) > 0 {
		return errors.New("Other languages are chosen in Settings: change them there")
	}
	next, says := config.SpeechHindiEnglish, claudeKeyLangHi
	if c.Lang() == config.SpeechHindiEnglish {
		next, says = config.SpeechEnglish, claudeKeyLangEn
	} else if m := c.Speech(); !slices.Contains(config.SpeechHindiModels, m) {
		names := make([]string, len(config.SpeechHindiModels))
		for i, id := range config.SpeechHindiModels {
			names[i] = modelName(id)
		}
		return errors.New("Hindi needs " + strings.Join(names, " or ") + " as the speech model: choose one in Settings")
	} else if !heavyInstalled(m) {
		return errors.New(modelName(m) + " isn’t downloaded yet: download it in Settings")
	}
	if _, err := s.cfg.Update(func(cf *config.Config) error {
		cf.Voice.Language = next
		if next == config.SpeechEnglish { // the default: unset, as in older configs
			cf.Voice.Language = ""
		}
		return nil
	}); err != nil {
		logf("voice: the language shortcut: %v", err)
		return errors.New("Couldn’t change the language")
	}
	voicePoke(s.voice().changed) // the listener starts again with it
	s.voice().meetCard(says, "")
	return nil
}

func (s *Server) voiceClaudeKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !slices.Contains(platform.ClaudeHotkeys, in.Action) {
		writeErr(w, http.StatusBadRequest, errClaudeKeyUnkn.Error())
		return
	}
	if err := s.claudeKey(in.Action); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
