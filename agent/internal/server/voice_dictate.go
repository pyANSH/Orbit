// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// Dictation (PROTOCOL 49.18): hold a shortcut (or press one, then again), speak, and the words are typed into the app
// that has the keyboard, like Wispr Flow does, offline and free. Settings → Voice → Dictation, off by default, a
// setting of this PC; Windows and the Mac (platform/dictkeys.go watches the keys and types).
//
//   - Hold to dictate: listening starts at the press; at the release the words are typed. A press shorter than
//     dictTap types nothing, and neither does one another key joins within dictJoin (Win+Ctrl+D is Windows').
//   - Hands-free: a press starts it, the next press stops it and types (or Stop in its panel; Cancel types nothing).
//
// Dictations stack: a press starts listening at once, whatever earlier ones are still doing, and none is dropped.
// Listening (dictHear, from the press to the stop) and reading (dictGo: one at a time, in the order spoken) are apart;
// at most dictWaitMax dictations are not typed yet. The texts of dictations that followed one another are typed
// together, once none is being spoken: the second never lands in the middle of the first.
//
// It hears the microphone chosen for voice commands: the listener's audio while it runs (the listener then acts on
// nothing: no command, no "Did you mean", no question for Claude; a meeting keeps hearing it), else the microphone
// is opened from the press to the stop. Orbit's own voice is never typed (audio captured while it speaks is quiet
// here). voice.Dictation reads it at pauses with the speech model of Settings → Voice, in Dictation's language
// (config.Voice.DictHindi); at the stop the rest is read and the text tidied (voice.Tidy). It's typed only once no
// modifier key is down (after dictModsWait it shows on the island with Copy instead), and shown with Copy for
// dictCopyFor when typing can't work there. The sound is never kept, the text never logged or written anywhere, and
// nothing leaves the PC.
//
// The island doesn't open for it: the status pill shows a sign (lively while it hears, steady while it writes), and a
// click on the sign opens a panel beside the pill with everything said (platform.IslandDictPanel). With the pill off,
// the steady pill (voice_pause.go steadyPill) and a quiet controls card do it.
//
// Two steps that stay apart: dictListen reads a dictation and returns the tidy text; dictDeliver puts text into the
// app in front. (A linked app may take the text instead one day: dictListen assumes nothing about typing.)
//
//	GET /api/voice/dictation (local) → dictView
//	PUT /api/voice/dictation (local) {on?, hold?, toggle?, language?} → dictView (400 with the reason a choice is refused)

// The two shortcuts' roles (config.VoiceDictation.Hold and Toggle; platform.WatchDictKeys' roles).
const (
	dictHold   = "hold"
	dictToggle = "toggle"
)

const (
	dictCardID    = "dictate"              // what the island says (didn't catch that, can't start, Copy)
	dictCtlCardID = "dictate-controls"     // the quiet controls card, with the status pill off
	dictStatusID  = "dictate"              // the status pill's sign
	dictWaitMax   = 5                      // dictations not typed yet, at most: a press beyond that starts nothing
	dictTap       = 300 * time.Millisecond // a press shorter than this types nothing
	dictJoin      = 600 * time.Millisecond // another key joining within this of the press: a shortcut of Windows or an app
	dictMax       = 5 * time.Minute        // the longest dictation: then it stops as if released
	dictCopyFor   = 30 * time.Second       // the text stays on the island with Copy this long when it couldn't be typed
	dictBatch     = 64                     // characters typed at once (the modifier keys are checked before each)
	dictSaid      = 1600 * time.Millisecond
	dictMaxSample = int(dictMax/time.Second) * voice.Rate
)

// What the island says.
const (
	dictTitle      = "Dictating"
	dictWriting    = "Writing what you said"
	dictBusy       = "Still writing the earlier ones"
	dictGaming     = "Gaming mode: copy it instead"
	dictNothing    = "Didn’t catch that"
	dictNoMic      = "Choose a microphone in Settings → Voice first"
	dictMicGone    = "The microphone isn’t connected"
	dictCantType   = "Couldn’t type it here"
	dictKeysHeld   = "Let go of the keys to type: copy it instead"
	dictAdminTitle = "Can’t type into a window run as administrator"
	dictNoAccess   = "Allow Orbithread in Accessibility to type: copy it instead"
	dictIslandTill = "Click where the text should go, then dictate again"
)

// The parts tests replace.
var (
	dictWatch     = platform.WatchDictKeys
	dictTyper     = platform.TypeText
	dictMods      = platform.ModifiersDown
	dictClock     = time.Now
	dictKeys      = func() []platform.DictKey { return platform.DictKeys }
	dictKeysClash = platform.DictKeysClash
	// typing waits this long for the modifier keys to be let go, looking this often
	dictModsWait, dictModsPoll = 2 * time.Second, 20 * time.Millisecond
	dictKeep                   = 60 * time.Second // the speech model stays loaded this long after the last dictation
	dictPanelSet               = platform.SetIslandDictPanel
	pointerSet                 = platform.SetPointerSign
	pointerSupported           = func() bool { return platform.PointerSupported }
)

// dictSuggest are the one-click suggestions under the pickers (never defaults): what the owner asked for; a Mac has
// its own (platform.MacDictSuggest).
var dictSuggest = map[string]string{dictHold: "ctrl+win", dictToggle: "ctrl+space"}

func dictSuggestions() map[string]string {
	switch goos {
	case "darwin":
		return platform.MacDictSuggest
	case "linux": // no Ctrl+Space on Linux (platform/dictkeys_linux.go)
		return map[string]string{dictHold: "ctrl+win", dictToggle: "ctrl+shift+win"}
	}
	return dictSuggest
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/voice/dictation", s.localOnly(s.getDictation))
		s.mux.Handle("PUT /api/voice/dictation", s.localOnly(s.putDictation))
	})
}

// dictState is Dictation's part of voiceState.
type dictState struct {
	mu        sync.Mutex
	changed   chan struct{}
	run       *dictRun          // the dictation being spoken (nil: none)
	tap       *dictRun          // … the listener's audio goes to it
	q         []*dictRun        // the dictations not typed yet, in the order spoken (run, while spoken, is the last)
	working   bool              // dictGo reads them
	more      chan struct{}     // a dictation joined q (dictGo, keeping the model, waits on it)
	letGo     chan struct{}     // … or the models are to go now (a speech model is being deleted)
	errs      map[string]string // role → why its shortcut isn't set up (another app has it)
	copyText  string            // the text the Copy card shows …
	copyUntil time.Time         // … until then: a later text that can't be typed joins it, in order
	fix       dictFix           // the texts typed a moment ago, for Fix (voice_dictfix.go)
}

// dictRun is one dictation, from the press until its text is typed.
type dictRun struct {
	mode   string // dictHold or dictToggle
	at     time.Time
	end    chan bool     // the stop: true types, false types nothing (the first one counts)
	ended  atomic.Bool   // … it came: the next press starts the next dictation, even before dictHear lets go
	heard  chan struct{} // closed once listening is over (typeIt says how)
	mu     sync.Mutex
	q      [][]float32 // audio waiting to be read
	n      int         // samples queued in all
	wake   chan struct{}
	typeIt bool   // the stop said to type it
	read   bool   // dictGo read it
	said   string // its words so far, then its text (the panel)
}

// finish stops r; type: the text is typed (false: nothing is). Only the first stop counts.
func (r *dictRun) finish(typeIt bool) {
	select {
	case r.end <- typeIt:
		r.ended.Store(true)
	default:
	}
}

// spoken is the dictation being spoken (nil: none; one stopped doesn't count).
func (d *dictState) spoken() *dictRun {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.run == nil || d.run.ended.Load() {
		return nil
	}
	return d.run
}

// push queues captured audio (playing: Orbit spoke aloud then: it's heard as quiet, never typed). Its loudness moves
// the closed island's dots (islandLevel).
func (r *dictRun) push(samples []float32, playing bool) {
	if !playing {
		islandLevel(platform.RMS(samples))
	}
	r.mu.Lock()
	if r.n < dictMaxSample+voice.Rate { // past the limit: the run stops on its own
		b := make([]float32, len(samples))
		if !playing {
			copy(b, samples)
		}
		r.q = append(r.q, b)
		r.n += len(b)
	}
	full := r.n >= dictMaxSample
	r.mu.Unlock()
	voicePoke(r.wake)
	if full { // the longest dictation: it stops as if released
		r.finish(true)
	}
}

// take hands over what's queued.
func (r *dictRun) take() (out [][]float32, n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out, r.q = r.q, nil
	return out, r.n
}

func (d *dictState) poke() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.changed == nil {
		d.changed = make(chan struct{}, 1)
	}
	return d.changed
}

// ---- the shortcuts ------------------------------------------------------------------------------------------------

// dictManage watches Dictation's shortcuts while it's on with one picked, following config, until ctx ends.
func (v *voiceState) dictManage(ctx context.Context) {
	changed := v.dict.poke()
	v.s.cfg.Watch(func(old, new config.Config) {
		if old.Voice.Dictation != new.Voice.Dictation {
			voicePoke(changed)
		}
		if now := v.s.opt.Now(); new.Privacy.Paused(now) && !old.Privacy.Paused(now) { // PROTOCOL 48: nothing listens then
			go v.dictCancel()
		}
	})
	cur, stop := "", func() {}
	for {
		c := v.s.cfg.Get().Voice.Dictation
		if k := c.Keys(); k != cur {
			stop()
			cur, stop = k, func() {}
			errs := map[string]string{}
			if k != "" {
				var e map[string]error
				stop, e = dictWatch(map[string]string{dictHold: c.Hold, dictToggle: c.Toggle}, v.dictKey)
				for role, err := range e {
					errs[role] = dictKeyErr(role, c, err)
					logf("dictation: the %s shortcut: %v", role, err)
				}
			}
			v.dict.mu.Lock()
			v.dict.errs = errs
			v.dict.mu.Unlock()
			if k == "" { // turned off: one under way ends without typing
				v.dictCancel()
			}
		}
		select {
		case <-ctx.Done():
			stop()
			v.dictCancel()
			return
		case <-changed:
		}
	}
}

// dictKeyErr is why role's shortcut isn't set up, as Settings shows it.
func dictKeyErr(role string, c config.VoiceDictation, err error) string {
	id := c.Hold
	if role == dictToggle {
		id = c.Toggle
	}
	name := id
	if k, ok := dictKeyOf(id); ok {
		name = k.Name
	}
	if errors.Is(err, platform.ErrHotkeyTaken) {
		return name + " is used by another app"
	}
	if errors.Is(err, platform.ErrDictAccess) {
		return name + " needs Accessibility: turn Orbithread on in System Settings → Privacy & Security → Accessibility"
	}
	return "Couldn’t set up " + name
}

func dictKeyOf(id string) (platform.DictKey, bool) {
	i := slices.IndexFunc(dictKeys(), func(k platform.DictKey) bool { return k.ID == id })
	if i < 0 {
		return platform.DictKey{}, false
	}
	return dictKeys()[i], true
}

// dictCancel ends the dictation being spoken without typing it; those spoken before it are still typed.
func (v *voiceState) dictCancel() {
	if r := v.dict.spoken(); r != nil {
		r.finish(false)
	}
}

// dictKey is what a shortcut did (platform.WatchDictKeys' goroutine, in order).
func (v *voiceState) dictKey(role string, ev platform.DictEvent) {
	now := dictClock()
	if ev == platform.DictDown {
		v.keyYield() // a follow-up's listening lets the microphone go (PROTOCOL 49.22)
	}
	r := v.dict.spoken()
	switch {
	case ev == platform.DictDown && r == nil:
		v.dictStart(role, now)
	case ev == platform.DictDown && r.mode == dictToggle && role == dictToggle: // the second press
		r.finish(true)
	case r == nil || r.mode != role: // the other shortcut's keys while one runs: nothing
	case ev == platform.DictOther && now.Sub(r.at) < dictJoin: // a shortcut of Windows' or an app's: not dictation
		r.finish(false)
	case ev == platform.DictUp && role == dictHold:
		r.finish(now.Sub(r.at) >= dictTap)
	}
}

// dictWhyNot is why a dictation can't start now ("" when it can).
func (v *voiceState) dictWhyNot() string {
	c := v.s.cfg.Get().Voice
	v.mu.Lock()
	training, installing := v.training > 0, v.st.Installing
	v.mu.Unlock()
	switch {
	case !c.Dictation.On:
		return "Dictation is off"
	case v.s.paused():
		return v.s.pausedWord()
	case v.gameRest():
		return "Gaming mode: voice is off"
	case v.saverRest():
		return saverVoiceText
	case training:
		return "Dictate again once voice training is done"
	case c.Mic == "":
		return dictNoMic
	case installing:
		return "The speech model is still downloading"
	case !voice.Installed(voiceDir()):
		return "Download the speech model in Settings → Voice first"
	}
	return ""
}

// dictStart starts a dictation (mode: the shortcut's role) pressed at at: listening starts now, whatever the earlier
// ones are doing.
func (v *voiceState) dictStart(mode string, at time.Time) {
	if why := v.dictWhyNot(); why != "" {
		v.dictSay(why, "bad")
		return
	}
	r := &dictRun{mode: mode, at: at, end: make(chan bool, 1), heard: make(chan struct{}), wake: make(chan struct{}, 1)}
	v.dict.mu.Lock()
	if v.dict.run != nil && !v.dict.run.ended.Load() {
		v.dict.mu.Unlock()
		return
	}
	if len(v.dict.q) >= dictWaitMax {
		v.dict.mu.Unlock()
		v.dictSay(dictBusy, "")
		return
	}
	v.dict.run = r
	v.dict.q = append(v.dict.q, r)
	if v.dict.more == nil {
		v.dict.more = make(chan struct{}, 1)
	}
	more, work := v.dict.more, !v.dict.working
	v.dict.working = true
	v.dict.mu.Unlock()
	voicePoke(more)
	if work {
		go v.dictGo()
	}
	go v.dictHear(r)
	v.dictShown()
}

// dictGo reads the dictations in the order they were spoken, each as it's spoken (so most of it is read by its
// stop), and types their texts: those of dictations that followed one another together, once none is being spoken
// or waits. It keeps the speech model while there are some and for dictKeep after the last.
func (v *voiceState) dictGo() {
	m := &dictModels{}
	defer v.dictFree(m)
	var ready []string // texts read, waiting for the dictations spoken after them
	nothing := false   // one of them heard nothing
	for {
		r := v.dictNext()
		if r == nil {
			if v.dictIdle() {
				return
			}
			continue
		}
		text, ok := v.dictListen(r, m)
		dictCount(r, ok)
		switch {
		case !ok: // cancelled (or it couldn't be read: the island said why)
		case text == "":
			nothing = true
		default: // the text is ready: it's typed with those before and after it (dictTexts, dictDeliver)
			ready = append(ready, text)
		}
		v.dictRead(r, text, ok)
		if v.dictFollows() || len(ready) > 0 && v.dictSpokenWhileKeys() { // a later one's text goes with these
			continue
		}
		switch {
		case len(ready) > 0:
			v.dictType(dictTexts(ready)) // your words, Claude's cleanup when it's on, typing (voice_dictfix.go)
		case nothing:
			v.dictSay(dictNothing, "")
		}
		ready, nothing = nil, false
		v.dictTyped()
	}
}

// dictTexts are texts typed as one: one space between them, the trailing space once.
func dictTexts(texts []string) string {
	out := make([]string, 0, len(texts))
	for _, t := range texts {
		if t = strings.TrimRight(t, " "); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, " ") + " "
}

// dictNext is the first dictation not read yet (nil: none).
func (v *voiceState) dictNext() *dictRun {
	v.dict.mu.Lock()
	defer v.dict.mu.Unlock()
	for _, r := range v.dict.q {
		r.mu.Lock()
		read := r.read
		r.mu.Unlock()
		if !read {
			return r
		}
	}
	return nil
}

// dictRead marks r read: its text kept for the panel until it's typed (ok false: dropped, nothing to type).
func (v *voiceState) dictRead(r *dictRun, text string, ok bool) {
	r.mu.Lock()
	r.read, r.said = true, text
	r.mu.Unlock()
	if !ok {
		v.dictDrop(r)
	}
	v.dictShown()
}

// dictFollows: a dictation is spoken or waits to be read after those read.
func (v *voiceState) dictFollows() bool { return v.dictNext() != nil }

// dictSpokenWhileKeys waits for the modifier keys to be up before typing, at most dictModsWait (a stuck key: then
// dictDeliver says so); true when a dictation is pressed meanwhile (the shortcut held again): the texts wait for it.
func (v *voiceState) dictSpokenWhileKeys() bool {
	for deadline := time.Now().Add(dictModsWait); ; {
		if v.dictFollows() {
			return true
		}
		if !dictMods() || !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(dictModsPoll)
	}
}

// dictTyped: the texts read are typed (or on the Copy card): those dictations are done.
func (v *voiceState) dictTyped() {
	v.dict.mu.Lock()
	v.dict.q = slices.DeleteFunc(v.dict.q, func(r *dictRun) bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.read
	})
	v.dict.mu.Unlock()
	v.dictShown()
}

// dictDrop takes r out of the dictations not typed yet (cancelled).
func (v *voiceState) dictDrop(r *dictRun) {
	v.dict.mu.Lock()
	v.dict.q = slices.DeleteFunc(v.dict.q, func(x *dictRun) bool { return x == r })
	v.dict.mu.Unlock()
}

// dictIdle waits for a dictation while the model is kept (dictKeep); true: none came, dictGo ends.
func (v *voiceState) dictIdle() bool {
	v.dict.mu.Lock()
	more := v.dict.more
	if v.dict.letGo == nil {
		v.dict.letGo = make(chan struct{}, 1)
	}
	letGo := v.dict.letGo
	v.dict.mu.Unlock()
	t := time.NewTimer(dictKeep)
	defer t.Stop()
	select {
	case <-more:
		return false
	case <-t.C:
	case <-letGo:
	}
	v.dict.mu.Lock()
	defer v.dict.mu.Unlock()
	for _, r := range v.dict.q {
		r.mu.Lock()
		read := r.read
		r.mu.Unlock()
		if !read {
			return false
		}
	}
	v.dict.working = false
	return true
}

// ---- listening ------------------------------------------------------------------------------------------------------

// dictHear listens for r from the press to its stop: the listener's audio while it runs, else the microphone's own,
// opened at once so nothing said is lost while the model loads or earlier dictations are read.
func (v *voiceState) dictHear(r *dictRun) {
	typeIt := false
	defer func() { // after the audio stopped (the defers below ran first)
		r.mu.Lock()
		r.typeIt = typeIt
		r.mu.Unlock()
		close(r.heard)
		voicePoke(r.wake)
		v.dict.mu.Lock()
		if v.dict.run == r {
			v.dict.run = nil
		}
		v.dict.mu.Unlock()
		if !typeIt {
			v.dictDrop(r)
		}
		v.dictShown()
	}()
	var micDone <-chan struct{}
	if v.status().Listening {
		v.dict.mu.Lock()
		v.dict.tap = r
		v.dict.mu.Unlock()
		defer func() {
			v.dict.mu.Lock()
			if v.dict.tap == r {
				v.dict.tap = nil
			}
			v.dict.mu.Unlock()
		}()
	} else {
		st, err := audioCapture(v.s.cfg.Get().Voice.Mic, func(b []byte) { r.push(voiceSamples(nil, b), v.talkPlaying()) })
		if err != nil {
			v.dictSay(dictMicGone, "bad")
			return
		}
		defer st.Stop()
		micDone = st.Done()
	}
	limit := time.NewTimer(dictMax + 5*time.Second) // the audio's own count stops it first; this if the audio stops coming
	defer limit.Stop()
	select {
	case typeIt = <-r.end:
	case <-micDone:
		typeIt = true
	case <-limit.C:
		typeIt = true
	}
}

// dictModels are the speech models dictGo keeps loaded between dictations.
type dictModels struct {
	eng   voiceEngine // the light model (nil: not loaded)
	heavy string      // the model that reads dictations, loaded ("" = none: the light one reads them)
	read  heavyReader // … it
	free  func()      // … letting go of it
	far   *workReader // dictations are read on another device (PROTOCOL 61); it loads the model here only when it must
}

// dictLoad loads the models for a dictation (once; the one that reads them again when Settings chose another).
func (v *voiceState) dictLoad(m *dictModels, c config.Voice) error {
	if m.eng == nil {
		eng, err := v.acquire()
		if err != nil {
			return err
		}
		m.eng = eng
	}
	want := c.DictSpeech() // Dictation's own, or the commands' (PROTOCOL 49.20)
	if want == config.SpeechLight {
		want = ""
	}
	if v.dictAway(m, c, want) {
		want = ""
	}
	if m.heavy != want {
		if m.free != nil {
			m.free()
		}
		m.heavy, m.read, m.free = "", nil, nil
		if want != "" { // the commands' instance when it's theirs, else one of its own (voice_speech_own.go)
			if eng, free, why := v.speechOpen(want); eng != nil {
				m.heavy, m.read, m.free = want, eng, free
			} else {
				logf("dictation: %s", why)
			}
		}
	}
	return nil
}

// dictAway sets up the reading of dictations on another device when that is chosen (false: they're read here).
func (v *voiceState) dictAway(m *dictModels, c config.Voice, model string) bool {
	ids := v.s.workCan(config.WorkDictation)
	if len(ids) == 0 {
		if c.Work.Effective(config.WorkDictation) == config.WorkAuto {
			v.s.workRan(config.WorkDictation, "", 0, "")
		}
		if m.far != nil {
			m.far.Close()
			m.far = nil
		}
		return false
	}
	lang := ""
	if c.DictReadLang() != config.SpeechEnglish && (c.DictHindi() || model == "") { // no model here: the other device may have one
		lang = c.DictReadLang()
	}
	if m.far == nil || m.far.model != model || m.far.lang != lang {
		if m.far != nil {
			m.far.Close()
		}
		m.far = &workReader{v: v, kind: config.WorkDictation, model: model, lang: lang, use: useDictation,
			lost: func(why string) { v.dictSay(why+". Reading it here", "") }}
	}
	m.far.begin(ids)
	return true
}

// dictFree lets the models go (freed unless voice commands or a meeting use them).
func (v *voiceState) dictFree(m *dictModels) {
	if m.free != nil {
		m.free()
	}
	if m.far != nil {
		m.far.Close()
	}
	if m.eng != nil {
		v.release()
	}
	*m = dictModels{}
}

// dictLetGo frees the models Dictation keeps after its last dictation now, not after dictKeep (a model is deleted).
func (v *voiceState) dictLetGo() {
	v.dict.mu.Lock()
	if v.dict.letGo == nil {
		v.dict.letGo = make(chan struct{}, 1)
	}
	letGo := v.dict.letGo
	v.dict.mu.Unlock()
	voicePoke(letGo)
}

// dictListen reads r as it's spoken, until its stop, and returns the tidy text; false when it was cancelled (or
// couldn't be read: the island says why). It knows nothing of where the text goes.
func (v *voiceState) dictListen(r *dictRun, m *dictModels) (string, bool) {
	c := v.s.cfg.Get().Voice
	fail := func(err error) (string, bool) {
		logf("dictation: %v", err)
		v.dictSay("Couldn’t load the speech model", "bad")
		r.finish(false)
		return "", false
	}
	if err := v.dictLoad(m, c); err != nil {
		return fail(err)
	}
	vad, err := m.eng.Detector()
	if err != nil {
		return fail(err)
	}
	defer vad.Close()
	d := &voice.Dictation{Engine: m.eng, VAD: vad, Final: v.dictFinal(c, m), Live: func(t string) { v.dictLive(r, t) }}
	d.Engine = speechCounted(m.eng, config.SpeechLight, useDictation) // its readings counted (usage.go)
	feed := func() {
		pieces, _ := r.take()
		for _, p := range pieces {
			d.Feed(p)
		}
	}
	for {
		select {
		case <-r.heard:
			r.mu.Lock()
			typeIt := r.typeIt
			r.mu.Unlock()
			if !typeIt {
				return "", false
			}
			feed()
			v.dictLive(r, d.So())
			return d.Text(), true
		case <-r.wake:
			feed()
		}
	}
}

// dictFinal reads a dictation's pieces: the model that reads dictations (Dictation's own or the commands') while it's
// loaded, in Hindi and English when Dictation's language says so (as heavyQuestion reads a question), else in English;
// nil: the light model reads them. The words shown while someone speaks are the light model's either way.
func (v *voiceState) dictFinal(c config.Voice, m *dictModels) voice.Transcriber {
	if m.far != nil {
		return m.far
	}
	if m.read == nil {
		return nil
	}
	h := heavyCommand{v: v, eng: m.read, wait: heavyWait(m.heavy), model: m.heavy, use: useDictation}
	if c.DictHindi() {
		h.lang = c.DictReadLang()
	}
	return h
}

// dictTapped is the dictation the listener's audio goes to (nil: none). The listener's goroutine.
func (v *voiceState) dictTapped() *dictRun {
	v.dict.mu.Lock()
	defer v.dict.mu.Unlock()
	return v.dict.tap
}

// ---- the island ----------------------------------------------------------------------------------------------------

// dictLive takes r's words so far.
func (v *voiceState) dictLive(r *dictRun, text string) {
	r.mu.Lock()
	same := r.said == text
	r.said = text
	r.mu.Unlock()
	if !same {
		v.dictPanelShow()
	}
}

// dictShown shows where Dictation is now: the status pill's sign (statusNow) and its panel, or with the pill off the
// steady pill (steadyPill) and the quiet controls card. The island itself doesn't open for it.
func (v *voiceState) dictShown() {
	if v.s.statusBeside() {
		v.s.pushIslandStatus()
	} else {
		v.s.pushTimerPill()
		islandListenSet(v.listenNow()) // the island's Listen button (meeting_keys.go)
	}
	v.dictPanelShow()
}

// dictAtPointer: Dictation shows at the mouse pointer (its Pointer setting, where the desktop can), not on the island.
func (v *voiceState) dictAtPointer() bool {
	return pointerSupported() && v.s.cfg.Get().Voice.Dictation.Pointer && !v.s.opt.Demo
}

// dictPointerSign is the pointer's sign for where Dictation is now: hearing, writing, else none.
func (v *voiceState) dictPointerSign() string {
	switch s := v.dictStatus(); {
	case s == nil:
		return ""
	case s.Sign == platform.SignHear, s.Sign == platform.SignWrite:
		return s.Sign
	}
	return ""
}

// dictPanelShow updates the panel beside the pill, or with the pill off the controls card; at the pointer, the
// pointer's sign alone (nothing on the island).
func (v *voiceState) dictPanelShow() {
	if v.dictAtPointer() {
		dictPanelSet(nil, nil)
		v.s.HideCard(dictCtlCardID)
		pointerSet(v.dictPointerSign())
		return
	}
	pointerSet("")
	p := v.dictPanel()
	if v.s.statusBeside() {
		v.s.HideCard(dictCtlCardID)
		if p == nil {
			dictPanelSet(nil, nil)
		} else {
			dictPanelSet(p, v.dictAct)
		}
		return
	}
	dictPanelSet(nil, nil)
	if p == nil || !p.Listening {
		v.s.HideCard(dictCtlCardID)
		return
	}
	text := p.Text
	if text == "" {
		text = "Listening…"
	}
	c := platform.IslandCard{ID: dictCtlCardID, Kind: "info", Icon: "mic", Title: dictTitle, Text: dictTail(text),
		Accent: "live", Quiet: true}
	if p.Buttons {
		c.Buttons = []platform.IslandButton{{ID: platform.DictActStop, Label: "Stop", Primary: true},
			{ID: platform.DictActCancel, Label: "Cancel"}}
	}
	v.s.ShowCard(c, v.dictAct)
}

// dictPanel is what the panel shows now (nil: no dictation spoken or waiting to be typed, and none typed a moment ago).
func (v *voiceState) dictPanel() *platform.IslandDictPanel {
	v.dict.mu.Lock()
	defer v.dict.mu.Unlock()
	now := time.Now()
	if len(v.dict.q) == 0 && !v.dictFixShows(now) {
		return nil
	}
	p := &platform.IslandDictPanel{Lang: v.dictLangChip()}
	v.dictFixPanel(p, now) // the typed ones, with Fix (voice_dictfix.go)
	for _, r := range v.dict.q {
		r.mu.Lock()
		said := r.said
		r.mu.Unlock()
		if r == v.dict.run && !r.ended.Load() {
			p.Text, p.Listening, p.Buttons = said, true, r.mode == dictToggle
			continue
		}
		p.Waiting = append(p.Waiting, said)
	}
	return p
}

// dictLangChip is the panel's language chip: the language dictations are read in, when the chosen model gives a
// choice ("" otherwise).
func (v *voiceState) dictLangChip() string {
	c := v.s.cfg.Get().Voice
	switch {
	case !slices.Contains(config.SpeechHindiModels, c.DictSpeech()):
		return ""
	case c.DictHindi() && c.DictReadLang() == config.SpeechHindiEnglish:
		return "Hindi + English"
	case c.DictHindi():
		names := make([]string, len(c.Languages))
		for i, id := range c.Languages {
			names[i] = config.SpeechLanguageName(id)
		}
		return strings.Join(names, " + ")
	}
	return "English"
}

// dictAct is a button of the panel or of the controls card: Stop, Cancel (the dictation being spoken), or the
// language chip (the other language, for the next dictations, saved).
func (v *voiceState) dictAct(act string) {
	if v.dictFixAct(act) { // Fix, Copy, Undo (voice_dictfix.go)
		return
	}
	r := v.dict.spoken()
	switch act {
	case platform.DictActStop:
		if r != nil {
			r.finish(true)
		}
	case platform.DictActCancel:
		if r != nil {
			r.finish(false)
		}
	case platform.DictActLang:
		if v.dictLangChip() == "" {
			return
		}
		if _, err := v.s.cfg.Update(func(c *config.Config) error {
			if c.Voice.DictHindi() {
				c.Voice.Dictation.Language = config.SpeechEnglish
			} else if len(c.Voice.Languages) > 0 {
				c.Voice.Dictation.Language = "" // the languages chosen for voice
			} else {
				c.Voice.Dictation.Language = config.SpeechHindiEnglish
			}
			return nil
		}); err != nil {
			logf("dictation: the language: %v", err)
		}
		v.dictPanelShow()
	}
}

// dictStatus is Dictation's sign in the status pill (nil: none): the microphone, lively, while one is spoken; a
// pencil, steady, while texts are read or wait to be typed. A click opens the panel.
func (v *voiceState) dictStatus() *platform.IslandStatus {
	v.dict.mu.Lock()
	defer v.dict.mu.Unlock()
	switch {
	case v.dict.run != nil && !v.dict.run.ended.Load():
		w := dictTitle
		if v.dict.run.mode == keyAskMode { // a question for Claude, the microphone opened on demand (PROTOCOL 49.22)
			w = keyHeard
		}
		return &platform.IslandStatus{ID: dictStatusID, Icon: "mic", Accent: "live", Live: true, Words: w, Panel: true,
			Sign: platform.SignHear}
	case len(v.dict.q) > 0:
		return &platform.IslandStatus{ID: dictStatusID, Icon: "edit", Accent: "live", Words: dictWriting, Panel: true,
			Sign: platform.SignWrite}
	case v.dictFixSigned(time.Now()): // typed a moment ago: a click opens Fix (voice_dictfix.go)
		return &platform.IslandStatus{ID: dictStatusID, Icon: "check", Accent: "live", Words: dictTypedSign, Panel: true,
			Sign: platform.SignDone}
	}
	return nil
}

// dictPill is Dictation's steady pill with the status pill off (nil: none).
func (v *voiceState) dictPill() *platform.IslandMini {
	switch s := v.dictStatus(); {
	case s == nil || s.Icon == "check" || v.dictAtPointer(): // Fix needs the panel, which needs the status pill
		return nil
	case s.Live:
		return &platform.IslandMini{Icon: "mic", Title: dictTitle, Text: dictTitle, Accent: "live", Steady: true}
	}
	return &platform.IslandMini{Icon: "edit", Title: dictWriting, Text: "Writing", Accent: "live", Steady: true}
}

// dictTail is the end of a long text, as much as the pill shows ("… and then we left").
func dictTail(text string) string {
	r := []rune(text)
	if len(r) <= voiceShowMax {
		return text
	}
	tail := string(r[len(r)-(voiceShowMax-2):])
	if i := strings.IndexByte(tail, ' '); i >= 0 && i < len(tail)-1 {
		tail = tail[i+1:]
	}
	return "… " + tail
}

// dictSay shows a short line on the dictation's card (accent "bad": in red, a little longer).
func (v *voiceState) dictSay(text, accent string) {
	d := dictSaid
	if accent == "bad" {
		d = claudeErrShow
	}
	v.s.ShowCard(platform.IslandCard{ID: dictCardID, Kind: "info", Icon: "mic", Style: voiceCardStyle, Text: text,
		Accent: accent, Until: time.Now().Add(d)}, nil)
}

// dictCopyCard shows text that couldn't be typed with Copy, for dictCopyFor; while one shows, a later text joins
// it (in order: nothing is lost to a newer card). Copy puts it on this PC's clipboard only (marked private: never
// synced to other devices or kept in the history); Orbit never does that by itself.
func (v *voiceState) dictCopyCard(title, text string) {
	v.dict.mu.Lock()
	if v.dict.copyText != "" && time.Now().Before(v.dict.copyUntil) {
		text = dictTexts([]string{v.dict.copyText, text})
	}
	v.dict.copyText, v.dict.copyUntil = text, time.Now().Add(dictCopyFor)
	v.dict.mu.Unlock()
	c := platform.IslandCard{ID: dictCardID, Kind: "info", Icon: "mic", Style: platform.CardStyleAnswer, Title: title,
		Text: text, Accent: "warn", Until: time.Now().Add(dictCopyFor),
		Buttons: []platform.IslandButton{{ID: "copy", Label: "Copy", Primary: true}, {ID: "close", Label: "Close"}}}
	v.s.ShowCard(c, func(b string) {
		if b != "copy" {
			v.dict.mu.Lock()
			v.dict.copyText = "" // closed: a later text gets a card of its own
			v.dict.mu.Unlock()
			return
		}
		if v.s.opt.Demo {
			return
		}
		v.s.clip.remember(clipHash(text)) // clipboard sync takes it for Orbit's own write
		if err := v.s.setPrivateClip(text); err != nil {
			logf("dictation: couldn't set the clipboard: %v", err)
		}
	})
}

// ---- typing --------------------------------------------------------------------------------------------------------

// dictDeliver types text into the app in front, a batch at a time, each only once no modifier key is down (with Ctrl
// or Win held, letters would be shortcuts there). What can't be typed shows on the island with Copy; so does all of it
// in gaming mode (letters in a game are moves). True: all of it was typed.
func (v *voiceState) dictDeliver(text string) bool {
	if v.gameRest() {
		v.dictCopyCard(dictGaming, text)
		return false
	}
	rs := []rune(text)
	for i := 0; i < len(rs); i += dictBatch {
		if !dictModsUp() {
			v.dictCopyCard(dictKeysHeld, string(rs[i:]))
			return false
		}
		if err := dictTyper(string(rs[i:min(i+dictBatch, len(rs))])); err != nil {
			logf("dictation: couldn't type: %v", err) // never the text
			title := dictCantType
			switch {
			case errors.Is(err, platform.ErrTypeAdmin):
				title = dictAdminTitle
			case errors.Is(err, platform.ErrTypeIsland):
				title = dictIslandTill
			case errors.Is(err, platform.ErrDictAccess):
				title = dictNoAccess
			}
			v.dictCopyCard(title, string(rs[i:]))
			return false
		}
	}
	return true
}

// dictModsUp waits up to dictModsWait for every modifier key to be up; false if one still is.
func dictModsUp() bool {
	for deadline := time.Now().Add(dictModsWait); dictMods(); {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(dictModsPoll)
	}
	return true
}

// ---- settings (local) ----------------------------------------------------------------------------------------------

// dictView is Dictation's settings and what they need here.
type dictView struct {
	Supported  bool               `json:"supported"` // this OS has Dictation (Windows, a Mac, Linux: dictKeys)
	On         bool               `json:"on"`
	Hold       string             `json:"hold"`   // the preset id ("" = none)
	Toggle     string             `json:"toggle"` // the same
	Keys       []platform.DictKey `json:"keys"`   // this OS's presets
	Suggest    map[string]string  `json:"suggest"`
	HoldErr    string             `json:"holdError,omitempty"`   // why hold's shortcut isn't set up
	ToggleErr  string             `json:"toggleError,omitempty"` // … toggle's
	Mic        bool               `json:"mic"`                   // a microphone is chosen in Settings → Voice
	Installed  bool               `json:"installed"`             // the speech model is on this PC
	Installing bool               `json:"installing"`            // … being downloaded (voice commands' download)
	Download   int64              `json:"downloadBytes"`         // … its size
	Progress   float64            `json:"progress,omitempty"`
	Error      string             `json:"error,omitempty"` // the download failed
	Language   string             `json:"language"`        // "" (as set for voice), "en" or "hi-en"
	Hindi      bool               `json:"hindi"`           // the model reading dictations can read Hindi: "hi-en" is offered
	HindiNeeds []string           `json:"hindiModels"`     // … the models that can (their names)
	// the speech model that reads dictations (PROTOCOL 49.20, voice_dict_speech.go)
	Speech      string            `json:"speech"`         // "" = the one commands use
	Commands    string            `json:"commandsSpeech"` // … that one (an id)
	SpeechCanBe []dictSpeechModel `json:"speechModels"`   // the models on this PC it can be
	// Claude's cleanup (voice_clean.go): on, its model ("" = fastModel), Claude Code there
	Clean      bool   `json:"clean"`
	CleanModel string `json:"cleanModel"`
	FastModel  string `json:"fastModel"`
	Found      bool   `json:"found"`
	Copy       bool   `json:"copy"` // what was typed also goes on the clipboard (private)
	// shown at the mouse pointer instead of on the island: on, and whether this desktop can
	Pointer   bool `json:"pointer"`
	PointerOK bool `json:"pointerSupported"`
}

func (s *Server) dictView() dictView {
	v := s.voice()
	c := s.cfg.Get().Voice
	st := v.status()
	keys := dictKeys()
	if keys == nil {
		keys = []platform.DictKey{}
	}
	dv := dictView{Supported: voiceSupported() && len(keys) > 0, On: c.Dictation.On, Hold: c.Dictation.Hold, Toggle: c.Dictation.Toggle,
		Keys: keys, Suggest: dictSuggestions(), Mic: c.Mic != "", Installed: st.Installed, Installing: st.Installing,
		Download: voice.DownloadSize(), Progress: st.Progress, Language: c.Dictation.Language,
		Hindi: slices.Contains(config.SpeechHindiModels, c.DictSpeech()), Speech: c.Dictation.Speech, Commands: c.Speech(),
		SpeechCanBe: dictSpeechModels()}
	for _, id := range config.SpeechHindiModels {
		dv.HindiNeeds = append(dv.HindiNeeds, modelName(id))
	}
	if !st.Installing && !st.Installed {
		dv.Error = st.Error
	}
	dv.Copy, dv.Pointer, dv.PointerOK = c.Dictation.Copy, c.Dictation.Pointer, pointerSupported()
	dv.Clean, dv.CleanModel, dv.FastModel = c.Dictation.Clean, c.Dictation.CleanModel, config.ClaudeModelFast
	if dv.Supported {
		dv.Found = v.claudeAny()
	}
	v.dict.mu.Lock()
	dv.HoldErr, dv.ToggleErr = v.dict.errs[dictHold], v.dict.errs[dictToggle]
	v.dict.mu.Unlock()
	if _, ok := dictKeyOf(dv.Hold); !ok { // a preset another OS (or an older Orbit) had
		dv.Hold = ""
	}
	if _, ok := dictKeyOf(dv.Toggle); !ok {
		dv.Toggle = ""
	}
	return dv
}

func (s *Server) getDictation(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.dictView())
}

func (s *Server) putDictation(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		On       *bool   `json:"on"`
		Hold     *string `json:"hold"`
		Toggle   *string `json:"toggle"`
		Language *string `json:"language"`
		Speech   *string `json:"speech"` // PROTOCOL 49.20
		// Claude's cleanup (voice_clean.go)
		Clean      *bool   `json:"clean"`
		CleanModel *string `json:"cleanModel"`
		Copy       *bool   `json:"copy"` // what was typed also goes on the clipboard
		Pointer    *bool   `json:"pointer"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !s.dictView().Supported {
		writeErr(w, http.StatusBadRequest, "Dictation needs Windows, a Mac or Linux")
		return
	}
	for _, id := range []*string{in.Hold, in.Toggle} {
		if id != nil && *id != "" {
			if _, ok := dictKeyOf(*id); !ok {
				writeErr(w, http.StatusBadRequest, "unknown shortcut")
				return
			}
		}
	}
	cur := st.Get().Voice
	next := cur // with the speech model asked for (the language follows it)
	if m := in.Speech; m != nil {
		if why := dictSpeechWhyNot(*m); why != "" {
			writeErr(w, http.StatusBadRequest, why)
			return
		}
		next.Dictation.Speech = *m
	}
	if l := in.Language; l != nil {
		switch {
		case *l != "" && *l != config.SpeechEnglish && *l != config.SpeechHindiEnglish:
			writeErr(w, http.StatusBadRequest, "unknown language")
			return
		case *l == config.SpeechHindiEnglish && !slices.Contains(config.SpeechHindiModels, next.DictSpeech()):
			writeErr(w, http.StatusBadRequest, "Hindi needs "+strings.Join(s.dictView().HindiNeeds, " or ")+" to read dictations")
			return
		}
	}
	d := cur.Dictation
	if in.On != nil {
		d.On = *in.On
	}
	if in.Hold != nil {
		d.Hold = *in.Hold
	}
	if in.Toggle != nil {
		d.Toggle = *in.Toggle
	}
	if in.Clean != nil {
		d.Clean = *in.Clean
	}
	if in.Copy != nil {
		d.Copy = *in.Copy
	}
	if in.Pointer != nil {
		d.Pointer = *in.Pointer
	}
	if m := in.CleanModel; m != nil {
		if len(*m) > config.MaxClaudeModel || !claudecode.ValidModel(*m) {
			writeErr(w, http.StatusBadRequest, "not a model name")
			return
		}
		d.CleanModel = *m
	}
	if in.Language != nil {
		d.Language = *in.Language
	}
	if in.Speech != nil {
		d.Speech = *in.Speech
	}
	if why := dictClash(d, in.Hold != nil); why != "" {
		writeErr(w, http.StatusBadRequest, why)
		return
	}
	if d.On && !cur.Dictation.On && cur.Mic == "" {
		writeErr(w, http.StatusBadRequest, "Choose a microphone above first")
		return
	}
	if _, err := st.Update(func(c *config.Config) error { c.Voice.Dictation = d; return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	if d.Pointer != cur.Dictation.Pointer {
		s.voice().dictShown() // a dictation on now moves to (or from) the pointer
	}
	if d.On && !cur.Dictation.On {
		s.voice().dictInstall() // the speech model, as voice commands download it (nothing when it's there)
	}
	writeJSON(w, http.StatusOK, s.dictView())
}

// dictClash is why the two shortcuts can't be these ("" when they can); holdNew: hold was the one just picked.
func dictClash(d config.VoiceDictation, holdNew bool) string {
	if d.Hold == "" || d.Toggle == "" || !dictKeysClash(d.Hold, d.Toggle) {
		return ""
	}
	mine, other, otherRole := d.Toggle, d.Hold, "Hold to dictate"
	if holdNew {
		mine, other, otherRole = d.Hold, d.Toggle, "Hands-free"
	}
	km, _ := dictKeyOf(mine)
	ko, _ := dictKeyOf(other)
	if mine == other {
		return otherRole + " already uses " + ko.Name
	}
	return otherRole + " uses " + ko.Name + ": " + km.Name + " would start both"
}

// dictInstall downloads the speech model, with voice commands' progress (GET /api/voice's status), unless it's there
// or already coming.
func (v *voiceState) dictInstall() {
	v.mu.Lock()
	if v.st.Installing || voice.Installed(voiceDir()) {
		v.mu.Unlock()
		return
	}
	v.st.Installing, v.st.Progress, v.st.Error = true, 0, ""
	v.mu.Unlock()
	go func() {
		client := &http.Client{Timeout: 15 * time.Minute}
		err := voiceInstall(context.Background(), voiceDir(), client, func(done, total int64) {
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
}
