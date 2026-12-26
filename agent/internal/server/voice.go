// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/speak"
	"orbit/internal/voice"
)

// Voice commands (PROTOCOL 49). While config "voice" is on, this PC listens to the one microphone chosen in
// Settings (never the default device: earbuds connecting don't move it). A voice detector watches the audio; each
// stretch of speech is written down by an offline speech model, and one that starts with "Orbit" is a command:
// "Orbit pause", "Hey Orbit, next track", "Orbit, find my phone", "Orbit, open Steam" run the same actions as the
// dashboard's buttons, through POST /api/devices/{id}/action's handler as a caller of their own (voicePeer). While
// someone talks to Orbit the island shows a mic and the words as they're heard.
//
//	GET    /api/voice            (local) settings, status, commands, training prompts, claude {…, found, version}
//	PUT    /api/voice            (local) {enabled?, mic?, micName?, allowSleep?, mid?, model?, off?, aliases?, custom?,
//	                                     claude?, meeting?, listen?}
//	POST   /api/voice/install    (local) download the models (once; progress in GET's status)
//	DELETE /api/voice/install    (local) delete it (turns voice off)
//	POST   /api/voice/sample     (local) {prompt, mic?} → records one training sentence → {heard, intent}
//	POST   /api/voice/learn      (local) {samples:[{prompt, heard}]} → {aliases} (saved)
//	POST   /api/voice/claude/say (local) reads a test sentence aloud (voice_speak.go)
//	POST   /api/voice/natural/install, DELETE (local) the natural voice for Claude's answers (voice_speak.go)
//	POST   /api/voice/heavy/install, DELETE (local) the heavy speech model (voice_heavy.go)
//	POST   /api/voice/meeting, /api/voice/meeting/answer (local) meetings (voice_meeting.go, voice_call.go)
//	POST   /api/voice/setup, DELETE (local) one-click setup; remove voice altogether (voice_setup.go)

const (
	voiceCardID    = "voice"
	voiceCardStyle = platform.CardStyleVoice // the island's mic-and-words pill
	voiceRetry     = 5 * time.Second
	voiceSampleMax = 7 * time.Second
	voiceShowDone  = 1600 * time.Millisecond
	voiceActWait   = 15 * time.Second
	voiceLiveFor   = 3 * time.Second // a listening card goes away this long after the words stop coming
)

// voiceDir is where the models live (a variable for tests).
var voiceDir = func() string { return filepath.Join(platform.DataDir(), "voice") }

// voiceEngine is the loaded speech model, voiceVAD a voice detector on it (fakes in tests).
type voiceEngine interface {
	voice.Transcriber
	Detector() (voiceVAD, error)
	Close()
}

type voiceVAD interface {
	voice.Detector
	Close()
}

type sherpaEngine struct{ *voice.Engine }

func (e sherpaEngine) Detector() (voiceVAD, error) {
	v, err := e.NewVAD()
	if err != nil {
		return nil, err
	}
	return v, nil
}

// voiceLoad loads the speech model (a variable for tests).
var voiceLoad = func() (voiceEngine, error) {
	e, err := voice.Load(voice.PathsIn(voiceDir()))
	if err != nil {
		return nil, err
	}
	return sherpaEngine{e}, nil
}

// voicePeer is voice commands as a caller: power (lock, screen off, sleep), saved commands, media, ring and this
// PC's shortcuts; nothing else. Shut down, restart, sign out and hibernate are never targets (voice_open.go).
func voicePeer() *auth.Peer {
	return &auth.Peer{DeviceID: "voice", Name: "Voice commands", Kind: "voice",
		Perms: map[string]auth.Decision{auth.PermPower: auth.Allow, auth.PermMedia: auth.Allow, auth.PermRing: auth.Allow,
			auth.PermScenes: auth.Allow, auth.PermCommands: auth.Allow}}
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/voice", s.localOnly(s.getVoice))
		s.mux.Handle("PUT /api/voice", s.localOnly(s.putVoice))
		s.mux.Handle("POST /api/voice/install", s.localOnly(s.installVoice))
		s.mux.Handle("DELETE /api/voice/install", s.localOnly(s.uninstallVoice))
		s.mux.Handle("POST /api/voice/sample", s.localOnly(s.voiceSample))
		s.mux.Handle("POST /api/voice/learn", s.localOnly(s.voiceLearn))
	})
}

// ---- state ------------------------------------------------------------------------------------------------

type voiceStatus struct {
	Supported  bool         `json:"supported"` // Windows, macOS and Linux (voice.Supported)
	Installed  bool         `json:"installed"`
	Installing bool         `json:"installing"`
	Progress   float64      `json:"progress,omitempty"` // 0..1 while installing
	Listening  bool         `json:"listening"`
	MicMissing bool         `json:"micMissing,omitempty"` // the chosen microphone isn't connected
	Gaming     bool         `json:"gaming,omitempty"`     // off for gaming mode until it ends (gaming.go)
	Saver      bool         `json:"saver,omitempty"`      // paused by Orbit power saver until it's off (orbitsaver.go)
	Paused     bool         `json:"paused,omitempty"`     // paused from the island until resumed or a restart (voice_pause.go)
	Error      string       `json:"error,omitempty"`
	Last       *voiceHeard  `json:"last,omitempty"`
	Recent     []voiceHeard `json:"recent,omitempty"` // the last few things said to Orbit, newest first
}

type voiceHeard struct {
	Heard  string    `json:"heard"`
	Intent string    `json:"intent"`
	Result string    `json:"result"`
	OK     bool      `json:"ok"`
	At     time.Time `json:"at"`
}

type voiceState struct {
	s       *Server
	changed chan struct{}

	mu       sync.Mutex
	st       voiceStatus
	engine   voiceEngine
	users    int         // listener + training samples using engine
	training int         // samples being recorded: commands don't run meanwhile
	keys     claudeKeys  // the Ask Claude shortcut's link to the listener (voice_claude_keys.go)
	asked    *voiceAsked // "Did you mean…?" is up
	shown    string      // the island's text now ("" = no card)
	shownAt  time.Time   // when it was last pushed (kept up while someone talks)
	claude   claudeState // asking Claude (voice_claude.go)
	talk     talkState   // reading its answers aloud (voice_speak.go)
	meet     meetState   // listening to a meeting (voice_meeting.go)
	heavy    heavyState  // the heavy speech model (voice_heavy.go)
	own      ownModels   // models loaded for a meeting or Dictation of their own (voice_speech_own.go)
	setup    setupState  // one-click setup (voice_setup.go)
	dict     dictState   // Dictation (voice_dictate.go)
	shelf    sync.Mutex  // Shelf callbacks run independently, but Dictate and Record must not both start
	words    wordsState  // Dictation's Your words (voice_words.go)
	key      keyState    // the launcher's shortcut opening voice (voice_key.go)
}

var voiceOf sync.Map // *Server → *voiceState

func (s *Server) voice() *voiceState {
	if v, ok := voiceOf.Load(s); ok {
		return v.(*voiceState)
	}
	v, _ := voiceOf.LoadOrStore(s, &voiceState{s: s, changed: make(chan struct{}, 1)})
	return v.(*voiceState)
}

func voicePoke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (v *voiceState) status() voiceStatus {
	rest, saver := v.gameRest(), v.saverRest()
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.st
	st.Gaming = rest
	st.Saver = saver && !rest
	st.Supported = voice.Supported()
	if !st.Installing {
		st.Installed = voice.Installed(voiceDir())
	}
	return st
}

func (v *voiceState) set(f func(st *voiceStatus)) {
	v.mu.Lock()
	f(&v.st)
	v.mu.Unlock()
}

// acquire loads the speech model (once) for a user; release frees it after the last one.
func (v *voiceState) acquire() (voiceEngine, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.engine == nil {
		e, err := usageLoad(config.SpeechLight, voiceLoad)
		if err != nil {
			return nil, err
		}
		v.engine = e
	}
	v.users++
	return v.engine, nil
}

func (v *voiceState) release() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.users--; v.users <= 0 && v.engine != nil {
		v.users = 0
		v.engine.Close()
		v.engine = nil
	}
}

// ---- listener -----------------------------------------------------------------------------------------

// voiceSupported: voice runs on this OS (a variable for tests).
var voiceSupported = voice.Supported

// startVoice runs the listener until ctx ends, following config changes (Server.Start, not in demo). With voice off
// (the default) nothing listens, loads a model, looks for calls or records.
func (s *Server) startVoice(ctx context.Context) {
	if !voiceSupported() {
		return
	}
	v := s.voice()
	s.cfg.Watch(func(old, new config.Config) {
		if old.Voice.Key() != new.Voice.Key() || old.Voice.Live() != new.Voice.Live() || old.Privacy.Off != new.Privacy.Off { // off: the microphone is let go
			voicePoke(v.changed)
		}
		if !new.Voice.Enabled && old.Voice.Enabled { // a meeting needs the listener (PROTOCOL 49.8)
			go v.meetStop("voice turned off")
		}
		// a pause ends with the setting; the island's controls follow (voice_pause.go)
		go v.voiceHoldConfig(old, new)
		if new.Privacy.Paused(s.opt.Now()) && !old.Privacy.Paused(s.opt.Now()) { // PROTOCOL 48: nothing listens for Orbit then
			go v.meetStop("Orbithread paused")
		}
		if k := claudeKey(new.Voice); k != claudeKey(old.Voice) || k != "" && new.Vault.Dir != old.Vault.Dir { // turned off, or another folder, model or vault
			go func() {
				if k == "" {
					v.claudeShutdown()
				} else {
					v.claudeEnd()
				}
			}()
		}
		switch { // PROTOCOL 49.7: the voice stops when reading aloud is turned off or Orbit pauses
		case !new.Voice.Claude.SpeakOn() && old.Voice.Claude.SpeakOn(),
			new.Voice.Claude.Natural() != old.Voice.Claude.Natural(): // another engine: this one's memory goes now
			go v.talkClose()
		case new.Privacy.Paused(s.opt.Now()) && !old.Privacy.Paused(s.opt.Now()):
			go v.talkStop()
		}
	})
	go v.manage(ctx)
	go v.dictManage(ctx)          // Dictation's shortcuts (PROTOCOL 49.18)
	go v.callLoop(ctx)            // a call starts a meeting (PROTOCOL 49.8)
	go v.recSweepLoop(ctx.Done()) // old recordings' audio and screenshots go (PROTOCOL 49.9)
}

// manage starts, restarts and stops listening as config "voice" changes or a model gets installed.
func (v *voiceState) manage(ctx context.Context) {
	cur, stop := "", func() {}
	for {
		c := v.s.cfg.Get().Voice
		key := c.Key()
		rest := v.rests() // gaming mode or Orbit power saver: nothing listens or stays loaded (gaming.go, orbitsaver.go)
		switch {
		case key != "" && (rest || !voice.Installed(voiceDir()) || v.micHeld() || v.s.isOff()): // paused (voice_pause.go) or Orbit off (PROTOCOL 48.2): the microphone is let go
			key = ""
		case key != "" && !c.Live() && !v.meetOn(): // On demand (PROTOCOL 49.22): nothing listens for "Orbit" but a meeting
			key = ""
		case key != "" && c.Heavy() && heavyInstalled(c.Speech()): // the chosen model was installed: the listener loads it
			key += "\x00installed"
		}
		if key != cur {
			stop()
			if rest {
				v.gameFree()
			}
			cur, stop = key, func() {}
			if key != "" {
				lctx, cancel := context.WithCancel(ctx)
				done := make(chan struct{})
				go func() { defer close(done); v.listen(lctx) }()
				stop = func() { cancel(); <-done }
			}
		}
		v.controls() // the island's controls follow (voice_pause.go)
		select {
		case <-ctx.Done():
			stop()
			v.meetStop("Orbithread stopping")
			v.claudeShutdown()
			return
		case <-v.changed:
		}
	}
}

// listen keeps a capture of the chosen mic running into the model until ctx ends; a missing mic is retried.
func (v *voiceState) listen(ctx context.Context) {
	defer v.set(func(st *voiceStatus) { st.Listening, st.MicMissing, st.Error = false, false, "" })
	eng, err := v.acquire()
	if err != nil {
		logf("voice: %v", err)
		v.set(func(st *voiceStatus) { st.Error = "Couldn't load the speech model: " + err.Error() })
		return
	}
	defer v.release()
	if c := v.s.cfg.Get().Voice; c.Heavy() { // loaded while voice is on: the final reading of what's said to Orbit (49.1)
		if h, why := v.heavyAcquire(c.Speech()); h != nil {
			defer v.heavyRelease()
		} else {
			logf("voice: %s", why)
		}
	}
	for {
		err := v.listenOnce(ctx, eng)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			logf("voice: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(voiceRetry):
		}
	}
}

func (v *voiceState) listenOnce(ctx context.Context, eng voiceEngine) error {
	c := v.s.cfg.Get().Voice
	vad, err := eng.Detector()
	if err != nil {
		return err
	}
	defer vad.Close()
	// each packet says whether Orbit was speaking aloud when it was captured: the listener may be behind (about 20 s of
	// the capture's 10 ms packets: a slow model's reading of a command, up to 10 s, drops nothing)
	pcm := make(chan voicePacket, 2048)
	st, err := audioCapture(c.Mic, func(b []byte) {
		select {
		case pcm <- voicePacket{b, v.talkPlaying()}:
		default: // the listener fell behind: drop rather than block the capture thread
		}
	})
	if err != nil {
		v.set(func(st *voiceStatus) { st.Listening, st.MicMissing = false, true })
		return nil // not connected: try again later, never another mic
	}
	defer st.Stop()
	v.set(func(st *voiceStatus) { st.Listening, st.MicMissing, st.Error = true, false, "" })
	logf("voice: listening on %s", nonEmpty(c.MicName, c.Mic))
	playing := false // the packets being fed were captured while Orbit spoke
	sess := &voice.Session{Engine: eng, VAD: vad, Aliases: c.Aliases, Targets: v.s.voiceTargets, Live: v.showLive, Said: v.said,
		Asking: v.asking, Answer: v.answer, Playing: func() bool { return playing }, Mid: c.MidOn(), ForOrbit: v.meetSaid,
		Final: v.heavyFinal(), Question: v.heavyQuestion()}
	sess.Engine = speechCounted(eng, config.SpeechLight, useCommands)
	if c.Claude.Enabled { // PROTOCOL 49.7: "Orbit, ask Claude …"; "Orbit, stop" over its voice
		sess.Asked, sess.AskStart, sess.Dictating, sess.FollowUp = v.claudeAsk, v.claudeWarm, v.showAsk, v.claudeFollowing
		sess.Stops, sess.Stop = voiceStops, v.claudeStopHeard
	}
	defer v.keys.waiting.Store(false)
	var samples []float32
	var pkts []voicePacket
	away := false // a training sample has the microphone's attention
	// the samples go to a dictation (voice_dictate.go)
	dictating := false
	for {
		select {
		case <-ctx.Done():
			v.showLive("")
			return nil
		case <-st.Done():
			v.showLive("")
			v.set(func(st *voiceStatus) { st.Listening, st.MicMissing = false, true })
			return errors.New("the microphone went away")
		case <-v.keys.presses(): // the Ask Claude shortcut (PROTOCOL 49.16)
			v.askKeyHeard(sess)
		case p := <-pcm:
			// everything captured so far in one go: after a slow moment the listener catches up instead of lagging
			pkts = append(pkts[:0], p)
		drain:
			for {
				select {
				case p := <-pcm:
					pkts = append(pkts, p)
				default:
					break drain
				}
			}
			v.mu.Lock()
			training := v.training > 0
			v.mu.Unlock()
			if training {
				if !away {
					away = true
					sess.Reset()
				}
				continue
			}
			away = false
			for i := 0; i < len(pkts); { // in runs captured with Orbit speaking and without
				samples, playing = samples[:0], pkts[i].playing
				for ; i < len(pkts) && pkts[i].playing == playing; i++ {
					samples = voiceSamples(samples, pkts[i].pcm)
				}
				meet := v.meetMic(sess.Pos(), len(samples)) // a meeting hears the same microphone (PROTOCOL 49.8)
				// dictating: it's all text, nothing here acts (PROTOCOL 49.18)
				if d := v.dictTapped(); d != nil {
					if !dictating {
						dictating = true
						sess.Reset()
					}
					d.push(samples, playing)
				} else {
					dictating = false
					sess.Feed(samples)
					if !playing && v.hearing() { // a command being heard: its loudness moves the closed island's dots
						islandLevel(platform.RMS(samples))
					}
				}
				if meet != nil {
					meet.feedMic(samples, playing)
				}
			}
			v.keys.waiting.Store(sess.AskWaiting())
		}
	}
}

// hearing: the island shows what's being said to Orbit now (its live voice card).
func (v *voiceState) hearing() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.shown != ""
}

// islandLevel hands the island the loudness of audio just heard (platform.SetIslandLevel; tests replace it).
var islandLevel = platform.SetIslandLevel

// voicePacket is a piece of captured audio, and whether Orbit was speaking aloud then.
type voicePacket struct {
	pcm     []byte
	playing bool
}

// voiceSamples appends 16-bit PCM as samples (-1..1).
func voiceSamples(dst []float32, pcm []byte) []float32 {
	for i := 0; i+1 < len(pcm); i += 2 {
		dst = append(dst, float32(int16(uint16(pcm[i])|uint16(pcm[i+1])<<8))/32768)
	}
	return dst
}

// ---- the island ---------------------------------------------------------------------------------------

// showLive shows what's being said to Orbit ("" = nothing: take a listening card away).
func (v *voiceState) showLive(text string) {
	text = voiceText(text)
	now := time.Now()
	v.mu.Lock()
	if v.training > 0 || text == v.shown && (text == "" || now.Sub(v.shownAt) < time.Second) {
		v.mu.Unlock()
		return
	}
	prev := v.shown
	v.shown, v.shownAt = text, now
	v.mu.Unlock()
	if text == "" {
		if prev != "" {
			v.s.HideCard(voiceCardID)
		}
		return
	}
	v.s.ShowCard(platform.IslandCard{ID: voiceCardID, Kind: "info", Icon: "mic", Style: voiceCardStyle, Text: text,
		Accent: "live", Until: now.Add(voiceLiveFor)}, nil)
}

// showAsk shows a question for Claude as it's said (not "Orbit, ask Claude": the question); "" before its first
// word (the pill says it listens).
func (v *voiceState) showAsk(q string) {
	key := "ask\x00" + q // never "": that's no card
	now := time.Now()
	v.mu.Lock()
	if v.training > 0 || key == v.shown && now.Sub(v.shownAt) < time.Second {
		v.mu.Unlock()
		return
	}
	v.shown, v.shownAt = key, now
	v.mu.Unlock()
	v.s.ShowCard(platform.IslandCard{ID: voiceCardID, Kind: "info", Icon: "mic", Style: voiceCardStyle, Text: q,
		Accent: "live", Until: now.Add(voiceLiveFor)}, nil)
}

// voiceShowMax is about how many characters of speech fit the island's pill.
const voiceShowMax = 44

// voiceText is heard words for the island: the end of a long sentence ("Orbit … screen off, ring my phone").
func voiceText(s string) string {
	return voiceTail(s, "Orbit ")
}

// voiceTail keeps a long text's lead and its last words.
func voiceTail(s, lead string) string {
	r := []rune(s)
	if len(r) <= voiceShowMax || !strings.HasPrefix(s, lead) {
		return s
	}
	tail := string(r[len(r)-(voiceShowMax-len([]rune(lead))-2):])
	if i := strings.IndexByte(tail, ' '); i >= 0 && i < len(tail)-1 {
		tail = tail[i+1:]
	}
	return lead + "… " + tail
}

// ---- commands -----------------------------------------------------------------------------------------

// said runs what was said to Orbit, one command after the other, off the listening loop (an action on another
// device can take seconds).
func (v *voiceState) said(sd voice.Said) {
	v.mu.Lock()
	training := v.training > 0
	v.shown = ""
	v.mu.Unlock()
	if training {
		return
	}
	// "Orbit, stop" while Claude answers (or its answer is up) stops that, not the music (PROTOCOL 49.7)
	if len(sd.Commands) == 1 && slices.Contains(voiceStops, strings.Join(voice.Words(sd.Commands[0].Rest), " ")) && v.claudeStop() {
		v.result(sd.Heard, "claude", "Stopped", nil, "")
		return
	}
	go func() {
		for _, c := range sd.Commands {
			v.command(sd.Heard, c)
		}
	}()
}

// voiceStops cancel an answer from Claude.
var voiceStops = []string{"stop", "cancel", "never mind", "nevermind"}

// claudeStopHeard: "Orbit, stop" was heard over Orbit's voice (voice.Session.Stop, from the listener). false: nothing
// of Claude's was going on.
func (v *voiceState) claudeStopHeard() bool {
	v.mu.Lock()
	training := v.training > 0
	v.mu.Unlock()
	if training || !v.claudeStop() {
		return false
	}
	v.result("Orbit stop", "claude", "Stopped", nil, "")
	return true
}

// voiceActions are the intents that are one action on this PC, with what the island says after.
var voiceActions = map[string][2]string{
	voice.Pause:      {model.ActPauseMedia, "Paused"},
	voice.Play:       {model.ActPlayPause, "Playing"},
	voice.Next:       {model.ActNext, "Next track"},
	voice.Previous:   {model.ActPrevious, "Previous track"},
	voice.VolumeUp:   {model.ActVolumeUp, "Volume up"},
	voice.VolumeDown: {model.ActVolumeDown, "Volume down"},
	voice.Mute:       {model.ActMuteOn, "Muted"},
	voice.Unmute:     {model.ActMuteOff, "Sound on"},
	voice.Lock:       {model.ActLock, "Locking"},
	voice.ScreenOff:  {model.ActScreenOff, "Screen off"},
	voice.Sleep:      {model.ActSleep, "Going to sleep"},
}

// voiceRun runs an intent and says what happened.
func (s *Server) voiceRun(intent string) (string, error) {
	if s.paused() { // PROTOCOL 48: no control while Orbit is paused
		return "", errors.New(s.pausedWord())
	}
	c := s.cfg.Get()
	if slices.Contains(c.Voice.Off, intent) {
		return "", errors.New("That command is off")
	}
	switch intent {
	case voice.Sleep:
		if !c.Voice.AllowSleep {
			return "", errors.New("Sleep by voice is off")
		}
	case voice.Play:
		if np := s.nowPlaying(); np != nil && np.State == model.MediaPlaying {
			return "Already playing", nil
		}
	case voice.DNDOn: // PROTOCOL 25.3: a pause of an hour (dnd.go)
		if err := s.pauseDND(true); err != nil {
			return "", err
		}
		return "Do Not Disturb for an hour", nil
	case voice.DNDOff:
		if s.cfg.Get().Sync.DND && s.dndOn() { // one Do Not Disturb for every device
			if err := s.stopDND(); err != nil {
				return "", err
			}
			return "Do Not Disturb off", nil
		}
		if !s.dndPaused() {
			if s.dndOn() {
				return "Do Not Disturb stays on for your quiet hours or another device", nil
			}
			return "Do Not Disturb is off", nil
		}
		if err := s.pauseDND(false); err != nil {
			return "", err
		}
		return "Do Not Disturb off", nil
	case voice.FindPhone, voice.StopRing:
		return s.voiceRing(intent == voice.FindPhone)
	case voice.MeetingOn: // PROTOCOL 49.8
		if err := s.voice().meetStart(); err != nil {
			return "", err
		}
		return "Meeting: listening", nil
	case voice.MeetingOff:
		if !s.voice().meetStop("") {
			return "No meeting is on", nil
		}
		return "Meeting ended", nil
	case voice.MeetingAnswer:
		if err := s.voice().meetAnswer(); err != nil {
			return "", err
		}
		return "Claude is thinking…", nil
	case voice.MeetingTest: // PROTOCOL 66
		if _, err := s.voice().testBegin("", "", false, nil); err != nil {
			return "", err
		}
		return "Test session: say what's wrong as you go", nil
	}
	a, ok := voiceActions[intent]
	if !ok {
		return "", fmt.Errorf("unknown command %q", intent)
	}
	if _, err := s.voiceAction(c.ID, a[0]); err != nil {
		return "", err
	}
	return a[1], nil
}

// voiceRing rings (or stops ringing) the phones that can ring.
func (s *Server) voiceRing(on bool) (string, error) {
	act := model.ActRingStop
	if on {
		act = model.ActRing
	}
	var names []string
	var last error
	for _, d := range s.reg.Snapshot(false) {
		if d.Kind != "phone" || !slices.Contains(d.Actions, act) || on && !d.Online {
			continue
		}
		if _, err := s.voiceAction(d.ID, act); err != nil {
			last = err
			continue
		}
		names = append(names, d.Name)
	}
	switch {
	case len(names) > 0 && on:
		return "Ringing " + strings.Join(names, ", "), nil
	case len(names) > 0:
		return "Stopped ringing", nil
	case last != nil:
		return "", last
	case on:
		return "", errors.New("No phone to ring")
	}
	return "Nothing is ringing", nil
}

// voiceAction runs an action through POST /api/devices/{id}/action's handler as voicePeer: the same routing,
// validation and permission check as any other caller.
func (s *Server) voiceAction(id, action string) (string, error) {
	return s.voiceActionIn(id, action, 0)
}

// voiceActionIn is voiceAction delaySec later (a delayable action, PROTOCOL 4.1; a plain sentence, 49.11).
func (s *Server) voiceActionIn(id, action string, delaySec int) (string, error) {
	body, _ := json.Marshal(model.ActionRequest{Action: action, DelaySec: delaySec})
	ctx, cancel := context.WithTimeout(auth.WithPeer(context.Background(), voicePeer()), voiceActWait)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "/api/devices/"+url.PathEscape(id)+"/action", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = "voice"
	r.SetPathValue("id", id)
	w := &bufferWriter{h: http.Header{}}
	s.deviceAction(w, r)
	var res struct{ Message, Error string }
	_ = json.Unmarshal(w.body.Bytes(), &res)
	if w.code >= 400 {
		return "", errors.New(nonEmpty(res.Error, http.StatusText(w.code)))
	}
	return res.Message, nil
}

// ---- API (local) ------------------------------------------------------------------------------------------

type voiceView struct {
	config.Voice
	Aliases  []string              `json:"aliases"` // always a list (config's are omitempty)
	Off      []string              `json:"off"`
	Custom   []config.VoiceCommand `json:"custom"`
	Mid      bool                  `json:"mid"`     // "Orbit, <command>" in the middle of speech runs (config's nil = on)
	Model    string                `json:"model"`   // the speech model chosen: an id of voice.Models (49.1)
	Models   []modelView           `json:"models"`  // the catalogue: each one's cost and state here
	Heavy    heavyView             `json:"heavy"`   // Parakeet 0.6B's part of models, as older dashboards read it
	Targets  []voiceTargetView     `json:"targets"` // what a voice command can run (the custom-command picker)
	Status   voiceStatus           `json:"status"`
	Commands []voice.Command       `json:"commands"`
	Prompts  []string              `json:"prompts"`
	Download int64                 `json:"downloadBytes"`
	Claude   voiceClaudeView       `json:"claude"`  // over config.Voice's own
	Meeting  meetView              `json:"meeting"` // over config.Voice's own (PROTOCOL 49.8)
	Setup    voiceSetupView        `json:"setup"`   // one-click setup (voice_setup.go)
	// what questions are said in (en | hi-en), and what Hindi and English needs here (49.15)
	Language string `json:"language"`
	// … in full: the languages chosen, and all there are to choose from (they need a model of hindi.models)
	Languages []string                `json:"languages"`
	CanSpeak  []config.SpeechLanguage `json:"languageChoices"`
	Hindi     hindiView               `json:"hindi"`
	// how voice listens (PROTOCOL 49.22): live (always for "Orbit, …") | demand (only when a shortcut asks)
	Listen string `json:"listen"`
}

// voiceClaudeView is asking Claude's settings, and whether Claude Code is installed (PROTOCOL 49.7).
type voiceClaudeView struct {
	Enabled    bool          `json:"enabled"`
	Dir        string        `json:"dir"`
	Home       string        `json:"home"` // the folder an empty dir means
	FollowUp   bool          `json:"followUp"`
	Model      string        `json:"model"`
	Found      bool          `json:"found"`
	Version    string        `json:"version,omitempty"`
	Speak      bool          `json:"speak"`      // read answers aloud
	SpeakVoice string        `json:"speakVoice"` // the Windows voice: "" = the system's default voice
	SpeakRate  int           `json:"speakRate"`
	Voices     []speak.Voice `json:"voices"`      // the Windows voices installed on this PC
	Engine     string        `json:"speakEngine"` // config.SpeakWindows or config.SpeakNatural
	Natural    naturalView   `json:"natural"`     // the natural voice: installed, its download, its voices
	NatVoice   string        `json:"naturalVoice"`
	// where Claude Code runs (voice_claude_where.go): found and version are for that place
	Where   string  `json:"where"`
	Distro  string  `json:"distro"`
	WSLDir  string  `json:"wslDir"`
	WSLHome string  `json:"wslHome"` // the folder an empty wslDir means ("" = unknown)
	WSL     wslView `json:"wsl"`
	MCPAsk  string  `json:"mcpAsk"` // the MCP servers outside meetings: "" none, "ticked", "all" (PROTOCOL 49.17)
}

type voiceTargetView struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (s *Server) voiceView() voiceView {
	c := s.cfg.Get().Voice
	if c.Aliases == nil {
		c.Aliases = []string{}
	}
	if c.Off == nil {
		c.Off = []string{}
	}
	if c.Custom == nil {
		c.Custom = []config.VoiceCommand{}
	}
	ts := []voiceTargetView{}
	for _, t := range s.voiceTargets() {
		ts = append(ts, voiceTargetView{t.ID, t.Label})
	}
	home, _ := os.UserHomeDir()
	cl := voiceClaudeView{Enabled: c.Claude.Enabled, Dir: c.Claude.Dir, Home: home, FollowUp: c.Claude.FollowUpOn(), Model: c.Claude.Model,
		Speak: c.Claude.SpeakOn(), SpeakVoice: c.Claude.SpeakVoice, SpeakRate: c.Claude.SpeakRate, Voices: s.voice().talkVoices(false),
		Engine: config.SpeakWindows, Natural: s.voice().naturalView(), NatVoice: nonEmpty(c.Claude.NaturalVoice, speak.DefaultNaturalVoice)}
	if c.Claude.Natural() {
		cl.Engine = config.SpeakNatural
	}
	s.voice().claudeWhereView(&cl, c.Claude)
	cl.MCPAsk = c.Claude.MCPAsk
	if voice.Supported() {
		cl.Found, cl.Version = s.voice().claudeStatus()
		cl.Found = cl.Found || s.voice().claudeAny() // or on the device its answers come from (work_claude.go)
	}
	models := s.voice().modelViews()
	return voiceView{Voice: c, Aliases: c.Aliases, Off: c.Off, Custom: c.Custom, Mid: c.MidOn(), Model: c.Speech(), Models: models, Heavy: heavyOf(models),
		Language: c.Lang(), Languages: c.Langs(), CanSpeak: config.SpeechLanguages, Hindi: s.voice().hindiView(),
		Targets: ts, Status: s.voice().status(), Commands: voice.Commands, Prompts: voice.Prompts, Download: voice.DownloadSize(), Claude: cl,
		Meeting: s.voice().meetView(), Setup: s.voice().setupView(), Listen: listenName(c)}
}

// listenName is how voice listens as the API says it (PROTOCOL 49.22).
func listenName(c config.Voice) string {
	if c.Live() {
		return "live"
	}
	return "demand"
}

func (s *Server) getVoice(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.voiceView())
}

type voicePut struct {
	Enabled    *bool     `json:"enabled"`
	Mic        *string   `json:"mic"`
	MicName    *string   `json:"micName"`
	AllowSleep *bool     `json:"allowSleep"`
	Mid        *bool     `json:"mid"`   // "Orbit, <command>" in the middle of speech
	Model      *string   `json:"model"` // the speech model: an id of voice.Models
	Off        *[]string `json:"off"`
	Aliases    *[]string `json:"aliases"` // only a subset of the learned ones (forget some or all)
	Custom     *[]struct {
		Phrase string `json:"phrase"`
		Target string `json:"target"`
	} `json:"custom"` // the user's own voice commands, the whole list
	Claude *struct {
		Enabled    *bool   `json:"enabled"`
		Dir        *string `json:"dir"`
		FollowUp   *bool   `json:"followUp"`
		Model      *string `json:"model"`
		Speak      *bool   `json:"speak"`
		SpeakVoice *string `json:"speakVoice"`
		SpeakRate  *int    `json:"speakRate"`
		Engine     *string `json:"speakEngine"`
		NatVoice   *string `json:"naturalVoice"`
		Where      *string `json:"where"`  // where Claude Code runs: "" this computer, "wsl" (PROTOCOL 49.13)
		Distro     *string `json:"distro"` // … in this WSL distribution ("" the default one)
		WSLDir     *string `json:"wslDir"` // … in this Linux folder ("" the home folder)
		MCPAsk     *string `json:"mcpAsk"` // the MCP servers outside meetings: "" none, "ticked", "all" (PROTOCOL 49.17)
	} `json:"claude"` // asking Claude (PROTOCOL 49.7)
	Meeting *struct {
		Auto         *bool   `json:"auto"`         // calls are watched for (older dashboards: true keeps or picks ask)
		AutoMode     *string `json:"autoMode"`     // what a call does: off | ask | start (wins over auto)
		Hotkey       *bool   `json:"hotkey"`       // the quick launcher's hotkey asks for an answer during one
		Record       *bool   `json:"record"`       // record meetings (PROTOCOL 49.9)
		Ask          *bool   `json:"ask"`          // … only after Start recording on the island
		Consent      *string `json:"consent"`      // the consent message to copy ("" = the default)
		KeepDays     *int    `json:"keepDays"`     // audio and screenshots deleted after: -1 never, 7, 30, 90
		Instructions *string `json:"instructions"` // the owner's own instructions for Claude in meetings
		Shots        *string `json:"shots"`        // a recording's screenshots: window | screen | off
		Catch        *bool   `json:"catch"`        // read what the reader skipped after a recorded meeting
		Readers      *int    `json:"readers"`      // stretches read side by side after meetings (0: decide)
	} `json:"meeting"` // listening to a meeting (PROTOCOL 49.8)
	// what questions are said in: en | hi-en (PROTOCOL 49.15)
	Language *string `json:"language"`
	// … or any of config.SpeechLanguages, one or more (it replaces language)
	Languages *[]string `json:"languages"`
	// how voice listens: live | demand (PROTOCOL 49.22)
	Listen *string `json:"listen"`
}

func (s *Server) putVoice(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in voicePut
	if !decode(w, r, &in) {
		return
	}
	if in.Listen != nil && *in.Listen != "live" && *in.Listen != "demand" {
		writeErr(w, http.StatusBadRequest, `listen must be "live" or "demand"`)
		return
	}
	if in.Mic != nil && *in.Mic != "" && !audioEndpoint(*in.Mic, "capture") {
		writeErr(w, http.StatusBadRequest, "unknown microphone")
		return
	}
	var custom []config.VoiceCommand
	if in.Custom != nil {
		labels := map[string]string{}
		for _, t := range s.voiceTargets() {
			labels[t.ID] = t.Label
		}
		old := st.Get().Voice.Custom
		for _, cu := range *in.Custom {
			ph := strings.Join(strings.Fields(cu.Phrase), " ")
			l, ok := labels[cu.Target]
			if !ok { // a target gone since (a device renamed or removed): keep what was saved
				if i := slices.IndexFunc(old, func(o config.VoiceCommand) bool { return o.Target == cu.Target }); i >= 0 {
					l, ok = old[i].Label, true
				}
			}
			if ph == "" || len(ph) > config.MaxVoicePhrase || voice.Key(ph) == "" || !ok {
				writeErr(w, http.StatusBadRequest, "each voice command needs a phrase and something it runs")
				return
			}
			learned := slices.ContainsFunc(old, func(o config.VoiceCommand) bool { return o.Learned && o.Phrase == ph && o.Target == cu.Target })
			custom = append(custom, config.VoiceCommand{Phrase: ph, Target: cu.Target, Label: l, Learned: learned})
		}
		if len(custom) > config.MaxVoiceCustom {
			writeErr(w, http.StatusBadRequest, "too many voice commands")
			return
		}
	}
	if cl := in.Claude; cl != nil {
		if code, msg := s.claudeWhereCheck(&cl.Where, &cl.Distro, &cl.WSLDir); msg != "" {
			writeErr(w, code, msg)
			return
		}
		if cl.Dir != nil {
			d := strings.TrimSpace(*cl.Dir)
			if d != "" {
				if st, err := os.Stat(d); err != nil || !st.IsDir() || !filepath.IsAbs(d) || len(d) > config.MaxClaudeDir {
					writeErr(w, http.StatusBadRequest, "that folder isn't there")
					return
				}
			}
			cl.Dir = &d
		}
		if cl.Model != nil {
			m := strings.TrimSpace(*cl.Model)
			if !claudecode.ValidModel(m) {
				writeErr(w, http.StatusBadRequest, "that isn't a model name")
				return
			}
			cl.Model = &m
		}
		if cl.SpeakVoice != nil && (len(*cl.SpeakVoice) > config.MaxSpeakVoice || !s.voice().knownVoice(*cl.SpeakVoice)) {
			writeErr(w, http.StatusBadRequest, "that voice isn't installed on this PC")
			return
		}
		if cl.SpeakRate != nil && (*cl.SpeakRate < config.MinSpeakRate || *cl.SpeakRate > config.MaxSpeakRate) {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("the speed goes from %d to %d", config.MinSpeakRate, config.MaxSpeakRate))
			return
		}
		if e := cl.Engine; e != nil {
			switch {
			case *e != config.SpeakWindows && *e != config.SpeakNatural:
				writeErr(w, http.StatusBadRequest, "the voice is either windows or natural")
				return
			case *e == config.SpeakNatural && !naturalInstalled():
				writeErr(w, http.StatusBadRequest, "install the natural voice first")
				return
			}
		}
		if cl.NatVoice != nil && !naturalVoice(*cl.NatVoice) {
			writeErr(w, http.StatusBadRequest, "that isn't one of the natural voices")
			return
		}
		if cl.MCPAsk != nil && !config.ClaudeMCPAskOK(*cl.MCPAsk) {
			writeErr(w, http.StatusBadRequest, `mcpAsk is "" (none), "ticked" or "all"`)
			return
		}
	}
	if m := in.Model; m != nil && !slices.Contains(config.SpeechModels, *m) {
		writeErr(w, http.StatusBadRequest, "there's no such speech model")
		return
	}
	if l := in.Language; l != nil && *l != config.SpeechEnglish && *l != config.SpeechHindiEnglish {
		writeErr(w, http.StatusBadRequest, "the language is en or hi-en")
		return
	}
	if l := in.Languages; l != nil && !new(config.Voice).SetLangs(*l) {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("languages: 1 to %d of the ones Orbithread can read", config.MaxSpeechLanguages))
		return
	}
	if run := s.voice().meetNow(); in.Model != nil && *in.Model != config.SpeechLight && run != nil && run.heavy != nil &&
		run.model != *in.Model { // one model besides the light one in memory: the meeting's stays till it ends
		writeErr(w, http.StatusConflict, "stop the meeting first: it is read with "+modelName(run.model))
		return
	}
	if m := in.Meeting; m != nil {
		if m.Consent != nil {
			c := strings.Join(strings.Fields(*m.Consent), " ")
			if c == config.DefaultMeetConsent {
				c = ""
			}
			m.Consent = &c
		}
		if m.Instructions != nil {
			t := strings.TrimSpace(strings.ReplaceAll(*m.Instructions, "\r\n", "\n"))
			m.Instructions = &t
		}
		if a := m.AutoMode; a != nil && *a != config.MeetAutoOff && *a != config.MeetAutoAsk && *a != config.MeetAutoStart {
			writeErr(w, http.StatusBadRequest, "autoMode is off, ask or start")
			return
		}
		if err := recConfigOK(m.Consent, m.Instructions, m.KeepDays); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if sh := m.Shots; sh != nil && *sh != config.MeetShotsWindow && *sh != config.MeetShotsScreen && *sh != config.MeetShotsOff {
			writeErr(w, http.StatusBadRequest, "shots is window, screen or off")
			return
		}
	}
	var bad string
	_, err := st.Update(func(c *config.Config) error {
		v := c.Voice
		if m := in.Model; m != nil { // one may be chosen before it's installed: the light one reads till then
			v.Model, v.Meeting.Model = *m, ""
		}
		if l := in.Language; l != nil {
			v.Language, v.Languages = *l, nil
			if *l == config.SpeechEnglish { // the default: unset, as in older configs
				v.Language = ""
			}
		}
		if l := in.Languages; l != nil {
			v.SetLangs(*l)
		}
		if m := in.Meeting; m != nil {
			switch {
			case m.AutoMode != nil:
				v.Meeting.SetAuto(*m.AutoMode)
			case m.Auto != nil && !*m.Auto:
				v.Meeting.SetAuto(config.MeetAutoOff)
			case m.Auto != nil && !v.Meeting.AutoOn():
				v.Meeting.SetAuto(config.MeetAutoAsk)
			}
			if m.Hotkey != nil {
				v.Meeting.HotkeyOff = !*m.Hotkey
			}
			if m.Record != nil {
				v.Meeting.Record = *m.Record
			}
			if m.Ask != nil {
				v.Meeting.AskOff = !*m.Ask
			}
			if m.Consent != nil {
				v.Meeting.Consent = *m.Consent
			}
			if m.KeepDays != nil {
				v.Meeting.KeepDays = *m.KeepDays
				if *m.KeepDays == config.MeetKeepDefault {
					v.Meeting.KeepDays = 0
				}
			}
			if m.Instructions != nil {
				v.Meeting.Instructions = *m.Instructions
			}
			if m.Shots != nil {
				v.Meeting.Shots = *m.Shots
				if *m.Shots == config.MeetShotsWindow {
					v.Meeting.Shots = "" // the default
				}
			}
			if m.Catch != nil {
				v.Meeting.CatchOff = !*m.Catch
			}
			if m.Readers != nil {
				if *m.Readers < 0 || *m.Readers > config.MeetReadersMost {
					return errors.New("stretches read side by side: 0 to 8")
				}
				v.Meeting.Readers = *m.Readers
			}
		}
		if cl := in.Claude; cl != nil {
			if cl.Enabled != nil {
				v.Claude.Enabled = *cl.Enabled
			}
			if cl.Dir != nil {
				v.Claude.Dir = *cl.Dir
			}
			if cl.FollowUp != nil {
				f := *cl.FollowUp
				v.Claude.FollowUp = &f
			}
			if cl.Model != nil {
				if *cl.Model != v.Claude.Model {
					v.KeepMeetModel() // meetings keep theirs (PROTOCOL 49.20)
				}
				v.Claude.Model = *cl.Model
			}
			if cl.Speak != nil {
				on := *cl.Speak
				v.Claude.Speak = &on
			}
			if cl.SpeakVoice != nil {
				v.Claude.SpeakVoice = *cl.SpeakVoice
			}
			if cl.SpeakRate != nil {
				v.Claude.SpeakRate = *cl.SpeakRate
			}
			if cl.Engine != nil {
				v.Claude.SpeakEngine = *cl.Engine
			}
			if cl.NatVoice != nil {
				v.Claude.NaturalVoice = *cl.NatVoice
			}
			if cl.MCPAsk != nil {
				v.Claude.MCPAsk = *cl.MCPAsk
			}
			claudeWhereSet(&v.Claude, cl.Where, cl.Distro, cl.WSLDir)
			if cl.Enabled != nil && *cl.Enabled && !voice.Supported() { // only turning it on (other fields are kept)
				bad = "asking Claude needs Windows, a Mac or Linux"
				return errors.New(bad)
			}
		}
		if in.Custom != nil {
			v.Custom = custom
		}
		if in.Mic != nil {
			v.Mic = *in.Mic
		}
		if in.MicName != nil {
			v.MicName = strings.TrimSpace(*in.MicName)
		}
		if in.AllowSleep != nil {
			v.AllowSleep = *in.AllowSleep
		}
		if in.Mid != nil {
			on := *in.Mid
			v.Mid = &on
		}
		if in.Listen != nil {
			v.Listen = config.ListenLive
			if *in.Listen == "demand" {
				v.Listen = config.ListenDemand
			}
		}
		if in.Off != nil {
			var off []string
			for _, i := range *in.Off {
				if _, ok := voice.Find(i); ok && !slices.Contains(off, i) {
					off = append(off, i)
				}
			}
			v.Off = off
		}
		if in.Aliases != nil {
			for _, a := range *in.Aliases {
				if !slices.Contains(v.Aliases, a) {
					bad = "aliases can only be removed (train to learn new ones)"
					return errors.New(bad)
				}
			}
			v.Aliases = slices.Clone(*in.Aliases)
		}
		if in.Enabled != nil {
			v.Enabled = *in.Enabled
		}
		if v.Enabled && v.Mic == "" {
			bad = "choose a microphone first"
			return errors.New(bad)
		}
		if v.Enabled && !voice.Supported() {
			bad = "voice commands need Windows, a Mac or Linux"
			return errors.New(bad)
		}
		c.Voice = v
		return nil
	})
	switch {
	case bad != "":
		writeErr(w, http.StatusBadRequest, bad)
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	case trial(r):
		ok(w)
	default:
		voicePoke(s.voice().changed)
		writeJSON(w, http.StatusOK, s.voiceView())
	}
}

func (s *Server) installVoice(w http.ResponseWriter, r *http.Request) {
	v := s.voice()
	if !voice.Supported() {
		writeErr(w, http.StatusBadRequest, "voice commands need Windows, a Mac or Linux")
		return
	}
	v.mu.Lock()
	if v.st.Installing {
		v.mu.Unlock()
		writeJSON(w, http.StatusAccepted, s.voiceView())
		return
	}
	v.st.Installing, v.st.Progress, v.st.Error = true, 0, ""
	v.mu.Unlock()
	go func() {
		client := &http.Client{Timeout: 15 * time.Minute}
		err := voice.Install(context.Background(), voiceDir(), client, func(done, total int64) {
			v.set(func(st *voiceStatus) { st.Progress = min(float64(done)/float64(max(total, 1)), 1) })
		})
		v.set(func(st *voiceStatus) {
			st.Installing, st.Progress = false, 0
			if err != nil {
				st.Error = "Couldn't download the speech model: " + err.Error()
			}
		})
		if err != nil {
			logf("voice: install: %v", err)
			return
		}
		logf("voice: speech model installed")
		voicePoke(v.changed)
	}()
	writeJSON(w, http.StatusAccepted, s.voiceView())
}

func (s *Server) uninstallVoice(w http.ResponseWriter, r *http.Request) {
	if _, err := s.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = false; return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	v := s.voice()
	voicePoke(v.changed)
	// the listener lets go of the model when it stops; wait a moment for it
	for i := 0; i < 50; i++ {
		v.mu.Lock()
		busy := v.engine != nil
		v.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := voice.Remove(voiceDir()); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't delete the speech model: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.voiceView())
}

// voiceSample records one training sentence from the mic (the chosen one, or in.Mic) until it ends, and returns
// how the model read it (a few readings, the best first) and the built-in command the listener would run.
func (s *Server) voiceSample(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Prompt string `json:"prompt"`
		Mic    string `json:"mic"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !slices.Contains(voice.Prompts, in.Prompt) {
		writeErr(w, http.StatusBadRequest, "unknown prompt")
		return
	}
	c := s.cfg.Get().Voice
	mic := nonEmpty(in.Mic, c.Mic)
	if mic == "" {
		writeErr(w, http.StatusBadRequest, "choose a microphone first")
		return
	}
	if !audioEndpoint(mic, "capture") {
		writeErr(w, http.StatusBadRequest, "that microphone isn't connected")
		return
	}
	if !voice.Installed(voiceDir()) {
		writeErr(w, http.StatusConflict, "the speech model isn't downloaded yet")
		return
	}
	v := s.voice()
	eng, err := v.acquire()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't load the speech model: "+err.Error())
		return
	}
	defer v.release()
	v.mu.Lock()
	v.training++
	v.mu.Unlock()
	defer func() { v.mu.Lock(); v.training--; v.mu.Unlock() }()
	vad, err := eng.Detector()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer vad.Close()

	pcm := make(chan []byte, 512)
	st, err := audioCapture(mic, func(b []byte) {
		select {
		case pcm <- b:
		default:
		}
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't open the microphone: "+err.Error())
		return
	}
	defer st.Stop()
	targets := s.voiceTargets()
	heard := []string{}
	sess := &voice.Session{Engine: eng, VAD: vad, Aliases: c.Aliases, Targets: func() []voice.Target { return targets },
		Thorough: true, Heard: func(readings []string) {
			for _, t := range readings {
				if t = strings.Join(voice.Words(t), " "); t != "" && !slices.Contains(heard, t) {
					heard = append(heard, t)
				}
			}
		}}
	timeout := time.After(voiceSampleMax)
	var samples []float32
loop:
	for len(heard) == 0 { // until a sentence was said and ended
		select {
		case <-r.Context().Done():
			return
		case <-timeout:
			break loop
		case <-st.Done():
			writeErr(w, http.StatusInternalServerError, "the microphone went away")
			return
		case b := <-pcm:
			samples = voiceSamples(samples[:0], b)
			sess.Feed(samples)
		}
	}
	intent := ""
	for _, t := range heard {
		p := voice.Parse(t, c.Aliases)
		if !p.Wake || len(p.Commands) == 0 {
			continue
		}
		if run, _ := voice.Decide(voice.Rank(p.Commands[0], targets)); run != nil && strings.HasPrefix(run.ID, "intent|") {
			intent = strings.TrimPrefix(run.ID, "intent|")
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"heard": heard, "intent": intent})
}

// voiceLearn learns the ways of saying "Orbit" from training samples and saves them.
func (s *Server) voiceLearn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Samples []voice.Sample `json:"samples"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Samples) > 20 {
		writeErr(w, http.StatusBadRequest, "too many samples")
		return
	}
	for i := range in.Samples {
		if len(in.Samples[i].Heard) > 10 {
			in.Samples[i].Heard = in.Samples[i].Heard[:10]
		}
	}
	learned := voice.Learn(in.Samples)
	var aliases []string
	for _, a := range learned {
		if config.VoiceAlias(a) {
			aliases = append(aliases, a)
		}
	}
	if _, err := s.cfg.Update(func(c *config.Config) error { c.Voice.Aliases = aliases; return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if aliases == nil {
		aliases = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"aliases": aliases})
}
