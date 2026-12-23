// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	intents "orbit/internal/intent" // window.go has an intent of its own
	"orbit/internal/model"
	"orbit/internal/voice"
)

// Plain sentences (PROTOCOL 49.11): Quick search and voice commands read "put the desk to sleep in half an hour",
// "lock my laptop" or "turn on do not disturb" as one of the things Orbit already does (package intent), against
// this PC's paired devices and shortcuts. Quick search shows what it understood as its top row and runs it the way
// its own rows run; text it doesn't understand can go to Ask Claude, when that is on.
//
//	GET  /api/intent?q=…     (local) → {intent: intents.Command | null, claude: bool, meeting: bool}
//	POST /api/intent/ask     (local) {text} → {ok} — asks Claude (as "Orbit, ask Claude …"); the island shows the answer
//
// claude: Ask Claude is on here; meeting: a meeting is being listened to (so "start listening" / "stop listening"
// rows only show when they'd do that). The text is read and dropped: it isn't logged or kept.

// intentAskMax is the longest question Quick search sends to Claude (runes).
const intentAskMax = 2000

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/intent", s.localOnly(s.getIntent))
		s.mux.Handle("POST /api/intent/ask", s.localOnly(s.postIntentAsk))
	})
}

// intentCtx is what a sentence is read against: the paired devices with a name (not accessories), and the shortcuts.
func (s *Server) intentCtx() intents.Ctx {
	c := s.cfg.Get()
	var x intents.Ctx
	for _, d := range s.reg.Snapshot(false) {
		if d.Hidden || d.Name == "" || d.ParentID != "" || d.Source == "accessory" || d.Note == "not paired" {
			continue
		}
		x.Devices = append(x.Devices, intents.Device{ID: d.ID, Name: d.Name, Kind: d.Kind,
			Self: d.Source == "self" || d.ID == c.ID, Actions: append([]string{}, d.Actions...)})
	}
	for _, sc := range c.Scenes {
		if sc.Name != "" {
			x.Scenes = append(x.Scenes, intents.Scene{ID: sc.ID, Name: sc.Name})
		}
	}
	return x
}

// claudeAsks reports whether Quick search may send text to Ask Claude.
func (s *Server) claudeAsks() bool { return voiceSupported() && s.voice().claudeOn() }

func (s *Server) getIntent(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"intent":  intents.Parse(r.URL.Query().Get("q"), s.intentCtx()),
		"claude":  s.claudeAsks(),
		"meeting": s.voice().meetOn(),
	})
}

func (s *Server) postIntentAsk(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if !decode(w, r, &in) {
		return
	}
	text := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, in.Text))
	switch {
	case text == "":
		writeErr(w, http.StatusBadRequest, "text is empty")
	case len([]rune(text)) > intentAskMax:
		writeErr(w, http.StatusBadRequest, "That’s too long to ask")
	case s.paused():
		writeErr(w, http.StatusConflict, s.pausedWord())
	case !s.claudeAsks():
		writeErr(w, http.StatusConflict, "Ask Claude is off")
	default:
		s.voice().claudeType(text, false)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// ---- voice ---------------------------------------------------------------------------------------------

// What a sentence's media action is by voice: on this PC the voice command (its rules: turned off, already
// playing), on another device that device's action.
var (
	intentMediaVoice = map[string]string{intents.MediaPause: voice.Pause, intents.MediaPlay: voice.Play,
		intents.MediaNext: voice.Next, intents.MediaPrevious: voice.Previous, intents.MediaVolumeUp: voice.VolumeUp,
		intents.MediaVolumeDown: voice.VolumeDown, intents.MediaMute: voice.Mute, intents.MediaUnmute: voice.Unmute}
	intentMediaAct = map[string]string{intents.MediaPause: model.ActPauseMedia, intents.MediaPlay: model.ActPlayPause,
		intents.MediaNext: model.ActNext, intents.MediaPrevious: model.ActPrevious, intents.MediaVolumeUp: model.ActVolumeUp,
		intents.MediaVolumeDown: model.ActVolumeDown, intents.MediaMute: model.ActMuteOn, intents.MediaUnmute: model.ActMuteOff}
	// this PC's actions that are a voice command of their own (so its switch in Settings counts)
	intentActVoice  = map[string]string{model.ActLock: voice.Lock, model.ActScreenOff: voice.ScreenOff, model.ActSleep: voice.Sleep}
	intentKindVoice = map[string]string{intents.KindDNDOn: voice.DNDOn, intents.KindDNDOff: voice.DNDOff,
		intents.KindMeetingOn: voice.MeetingOn, intents.KindMeetingOff: voice.MeetingOff, intents.KindMeetingAnswer: voice.MeetingAnswer,
		intents.KindTestOn: voice.MeetingTest}
)

// voiceSentence runs what was said as a sentence (PROTOCOL 49.11) when it is one voice may run: an action later
// ("lock the desk in 10 minutes"), or what the voice commands do anyway, said another way. sure: the voice
// commands matched it surely themselves, so only what they can't do (delays) is taken here. ok false: it
// isn't such a sentence (the caller goes on as before). Never shut down, restart, sign out or hibernate by voice.
func (s *Server) voiceSentence(rest string, sure bool) (target, msg string, ok bool, err error) {
	x := s.intentCtx()
	cmd := intents.Parse(rest, x)
	if cmd == nil || sure && cmd.DelaySec == 0 {
		return "", "", false, nil
	}
	c := s.cfg.Get()
	self := cmd.Device != "" && slices.ContainsFunc(x.Devices, func(d intents.Device) bool { return d.Self && d.ID == cmd.Device })
	run := func(in string) (string, string, bool, error) {
		msg, err := s.voiceRun(in)
		return "intent|" + in, msg, true, err
	}
	switch cmd.Kind {
	case intents.KindMedia:
		if self {
			return run(intentMediaVoice[cmd.Action])
		}
		return s.voiceSentenceAct(cmd.Device, intentMediaAct[cmd.Action], 0, cmd.Text)
	case intents.KindAction:
		switch {
		case cmd.Device == "" && cmd.Action == model.ActRing:
			return run(voice.FindPhone)
		case cmd.Device == "" && cmd.Action == model.ActRingStop:
			return run(voice.StopRing)
		case model.Destructive[cmd.Action]:
			return "", "", true, errors.New("That can’t be done by voice")
		}
		if _, ok := voiceVerbs[cmd.Action]; !ok {
			return "", "", false, nil // a screenshot, the clipboard: Quick search only
		}
		if in, ok := intentActVoice[cmd.Action]; ok && self {
			if cmd.DelaySec == 0 {
				return run(in)
			}
			if slices.Contains(c.Voice.Off, in) {
				return "intent|" + in, "", true, errors.New("That command is off")
			}
		}
		if self && cmd.Action == model.ActSleep && !c.Voice.AllowSleep {
			return "intent|" + voice.Sleep, "", true, errors.New("Sleep by voice is off")
		}
		return s.voiceSentenceAct(cmd.Device, cmd.Action, cmd.DelaySec, cmd.Text)
	}
	if in, ok := intentKindVoice[cmd.Kind]; ok {
		return run(in)
	}
	return "", "", false, nil // calls, shortcuts, recordings: Quick search only
}

// voiceSentenceAct runs a device action (delaySec later) for a sentence, as voice commands run them.
func (s *Server) voiceSentenceAct(id, action string, delaySec int, text string) (string, string, bool, error) {
	target := "act|" + id + "|" + action
	if s.paused() {
		return target, "", true, errors.New(s.pausedWord())
	}
	msg, err := s.voiceActionIn(id, action, delaySec)
	return target, nonEmpty(msg, text), true, err
}
