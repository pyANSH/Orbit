// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/voice"
)

// The speech models other than the light one (PROTOCOL 49.1): config voice.model is one of voice.Models, the
// catalogue (Parakeet 0.6B, "heavy", and three Whispers), each a download of its own. The chosen one is one choice for
// everything voice reads. The small model keeps doing what must be instant (the voice detector, spotting "Orbit", the
// words on the island while someone speaks, commands in the middle of speech, "Orbit, stop" over Orbit's voice); the
// chosen one reads a finished stretch said to Orbit once more, and that reading is the command that runs or the
// question for Claude (voice.Session.Final), and it reads meetings (voice_meeting.go). It is loaded while voice is on
// (the listener holds it) and by a meeting, one instance for both, and only one such model is in memory at a time: its
// readings take turns (heavyGate), a command's ahead of a meeting's waiting stretches. A command's reading that fails
// or isn't done within the model's voice.Model.Wait is dropped and the small model's stands. Chosen but not installed,
// or not loadable, everything is read by the small model and GET /api/voice says why. Here "heavy" names that one slot,
// whichever model fills it.
//
//	POST   /api/voice/models/{id}/install (local) download one (and the runtime, if it's missing), in the background
//	DELETE /api/voice/models/{id}/install (local) delete one (the choice goes back to light if it was chosen)
//	POST / DELETE /api/voice/heavy/install        the same for "heavy" (older dashboards)

// heavyReader is the loaded model (a fake in tests).
type heavyReader interface {
	voice.Transcriber
	Close()
}

// The parts that tests replace.
var (
	heavyLoad = func(id string) (heavyReader, error) {
		m, ok := voice.ModelByID(id)
		if !ok || m.Light() {
			return nil, errors.New("no such speech model")
		}
		e, err := voice.LoadModel(voice.PathsIn(voiceDir()).Runtime, m, m.Folder(voiceDir()))
		if err != nil {
			return nil, err
		}
		return e, nil
	}
	heavyInstalled = func(id string) bool {
		m, ok := voice.ModelByID(id)
		return ok && !m.Light() && m.Installed(voiceDir())
	}
	heavyInstall   = voice.InstallModel
	heavySupported = voice.Supported
	// heavyWait is how long a command waits for the model's reading (a question longer than heavyLong waits heavyPer
	// more for each second beyond it)
	heavyWait = func(id string) time.Duration { m, _ := voice.ModelByID(id); return m.Wait }
)

const (
	heavyLong = 10 * voice.Rate // the longest command (voice.Session cuts a stretch there): longer is a question
	heavyPer  = 200 * time.Millisecond

	heavyBusy = "Another speech model is still loaded: the light one reads everything"
)

// modelName is the model's name as shown.
func modelName(id string) string {
	if m, ok := voice.ModelByID(id); ok {
		return m.Name
	}
	return id
}

// modelMissing and modelFailed say why the light model reads although id is chosen.
func modelMissing(id string) string {
	return modelName(id) + " isn't downloaded: the light model reads everything"
}

func modelFailed(id string) string {
	return modelName(id) + " couldn't be loaded: the light model reads everything"
}

var errHeavySlow = errors.New("the speech model took too long")

// heavyState is the chosen model's part of voiceState.
type heavyState struct {
	load  sync.Mutex // one load or free at a time (held while it loads: a few seconds)
	mu    sync.Mutex
	eng   heavyReader // loaded (nil = not)
	id    string      // the model eng is
	users int         // the listener and a meeting
	lent  bool        // eng is one loaded for a use of its own, borrowed (voice_speech_own.go)
	why   string      // the last load failed: modelFailed
	whyID string      // … of this model
	gate  heavyGate
	// downloading one (one at a time)
	installing string // its id ("" = none)
	progress   float64
	err        string // the last download failed
	errID      string // … of this model
}

// heavyAcquire loads model id (once) for a user, or says why it can't (modelMissing, modelFailed, heavyBusy);
// heavyRelease frees it after the last one.
func (v *voiceState) heavyAcquire(id string) (heavyReader, string) {
	h := &v.heavy
	h.load.Lock()
	defer h.load.Unlock()
	h.mu.Lock()
	eng, loaded := h.eng, h.id
	h.mu.Unlock()
	if eng != nil && loaded != id { // only one in memory: the other one's users let go first
		return nil, heavyBusy
	}
	lent := false
	if eng == nil { // loaded already for a meeting or Dictation of its own: that one, not a second (voice_speech_own.go)
		if eng = v.ownBorrow(id); eng != nil {
			lent = true
		}
	}
	if eng == nil {
		if !heavyInstalled(id) {
			return nil, modelMissing(id)
		}
		t0 := time.Now()
		e, err := heavyLoad(id)
		h.mu.Lock()
		h.why, h.whyID = "", id
		if err != nil {
			h.why = modelFailed(id)
		}
		h.mu.Unlock()
		if err != nil {
			logf("voice: the speech model %s: %v", id, err)
			return nil, modelFailed(id)
		}
		logf("voice: the speech model %s loaded in %s", id, time.Since(t0).Round(100*time.Millisecond))
		usageNow.Load().Loaded(id, time.Since(t0))
		eng = e
	}
	h.mu.Lock()
	h.eng, h.id = eng, id
	h.users++
	h.lent = h.lent || lent
	h.mu.Unlock()
	return eng, ""
}

func (v *voiceState) heavyRelease() {
	h := &v.heavy
	h.load.Lock()
	defer h.load.Unlock()
	h.mu.Lock()
	h.users--
	eng, id, lent := h.eng, h.id, h.lent
	last := h.users <= 0
	if last {
		h.users, h.eng, h.id, h.lent = 0, nil, "", false
	}
	h.mu.Unlock()
	switch {
	case last && lent:
		v.ownRelease(id)
	case last && eng != nil:
		eng.Close() // waits for a reading still going on
	}
}

// heavyFinal is the listener's voice.Session.Final: the chosen model while it's loaded, else nil.
func (v *voiceState) heavyFinal() voice.Transcriber {
	c := v.s.cfg.Get().Voice
	if !c.Heavy() {
		return nil
	}
	v.heavy.mu.Lock()
	eng, id := v.heavy.eng, v.heavy.id
	v.heavy.mu.Unlock()
	if eng == nil || id != c.Speech() {
		return nil
	}
	return heavyCommand{v: v, eng: eng, wait: heavyWait(id), model: id}
}

// heavyRead reads samples with eng when it's its turn (urgent: ahead of the others waiting). ctx ends the wait; a
// reading that started runs to its end.
func (v *voiceState) heavyRead(ctx context.Context, eng heavyReader, samples []float32, urgent bool) (string, error) {
	if err := v.heavy.gate.enter(ctx, urgent); err != nil {
		return "", err
	}
	defer v.heavy.gate.leave()
	return eng.Transcribe(samples)
}

// heavyCommand reads a stretch said to Orbit with the chosen model, ahead of a meeting's waiting stretches; when that
// takes longer than wait (more for a long question) it gives up with errHeavySlow and the small model's reading
// stands. The listener waits for it meanwhile (the audio queues and is caught up on after).
type heavyCommand struct {
	v    *voiceState
	eng  heavyReader
	wait time.Duration
	lang string // "": English; voice.LangHindiEnglish: a question in Hindi and English (voice_hindi.go)

	model, use string // what its readings are counted as (usage.go; use "": commands)
}

func (c heavyCommand) Transcribe(samples []float32) (string, error) {
	wait := c.wait + time.Duration(max(0, len(samples)-heavyLong))*heavyPer/voice.Rate
	if c.lang != "" && c.lang != voice.LangEnglish {
		wait = hindiWait(c.wait, len(samples))
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	samples = slices.Clone(samples) // the session's buffer moves on if this is given up on
	type reading struct {
		text string
		err  error
	}
	done := make(chan reading, 1)
	go func() {
		t, err := c.v.heavyReadIn(ctx, c.counted(), samples, true, c.lang)
		done <- reading{t, err}
	}()
	select {
	case r := <-done:
		return r.text, r.err
	case <-ctx.Done():
		logf("voice: the speech model took more than %s: the light one's reading was used", wait.Round(100*time.Millisecond))
		usageNow.Load().TooSlow(c.model, c.counted().use)
		return "", errHeavySlow
	}
}

// heavyGate lets one reading of the chosen model run at a time; urgent ones go ahead of the others waiting.
type heavyGate struct {
	mu     sync.Mutex
	busy   bool
	urgent int           // urgent readings waiting
	free   chan struct{} // closed (and replaced) when the gate frees or an urgent one gives up
	// the other readings waiting: a pass after a meeting goes after them all (enterBack, voice_catch_side.go)
	waiting int
	back    int         // readings after a meeting running (enterBack)
	per     map[any]int // … of each model
}

func (g *heavyGate) enter(ctx context.Context, urgent bool) error {
	g.mu.Lock()
	if urgent {
		g.urgent++
	} else {
		g.waiting++
	}
	for g.busy || !urgent && g.urgent > 0 {
		if g.free == nil {
			g.free = make(chan struct{})
		}
		free := g.free
		g.mu.Unlock()
		select {
		case <-free:
			g.mu.Lock()
		case <-ctx.Done():
			g.mu.Lock()
			if urgent {
				g.urgent--
				g.wake() // the others may go now
			} else {
				g.waiting--
				g.wake()
			}
			g.mu.Unlock()
			return ctx.Err()
		}
	}
	g.busy = true
	if urgent {
		g.urgent--
	} else {
		g.waiting--
	}
	g.mu.Unlock()
	return nil
}

func (g *heavyGate) leave() {
	g.mu.Lock()
	g.busy = false
	g.wake()
	g.mu.Unlock()
}

// wake lets the waiting ones look again (g.mu held).
func (g *heavyGate) wake() {
	if g.free != nil {
		close(g.free)
		g.free = nil
	}
}

// ---- API (local) ---------------------------------------------------------------------------------------------------

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/voice/models/{id}/install", s.localOnly(s.installModel))
		s.mux.Handle("DELETE /api/voice/models/{id}/install", s.localOnly(s.uninstallModel))
		s.mux.Handle("POST /api/voice/heavy/install", s.localOnly(s.installModel))
		s.mux.Handle("DELETE /api/voice/heavy/install", s.localOnly(s.uninstallModel))
	})
}

// modelView is one model of the catalogue for Settings (GET /api/voice's models): what it is and costs (from the
// catalogue), and its state here.
type modelView struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	Line       string  `json:"line"`
	Licence    string  `json:"licence"`
	Download   int64   `json:"downloadBytes"` // what downloading it fetches (the runtime too, if it's missing)
	Memory     int64   `json:"memoryBytes"`   // about what it holds while loaded
	Installed  bool    `json:"installed"`
	Installing bool    `json:"installing"`
	Progress   float64 `json:"progress,omitempty"` // 0..1 while installing
	Error      string  `json:"error,omitempty"`    // its download failed
	Chosen     bool    `json:"chosen"`
	Loaded     bool    `json:"loaded"`         // in memory now
	Note       string  `json:"note,omitempty"` // it's chosen, but the light one reads everything: why
}

func (v *voiceState) modelViews() []modelView {
	c := v.s.cfg.Get().Voice
	dir := voiceDir()
	st := v.status()
	v.mu.Lock()
	lightLoaded := v.engine != nil
	v.mu.Unlock()
	h := &v.heavy
	h.mu.Lock()
	installing, progress, err, errID, loaded, why, whyID := h.installing, h.progress, h.err, h.errID, h.id, h.why, h.whyID
	h.mu.Unlock()
	out := []modelView{}
	for _, m := range voice.Models {
		mv := modelView{ID: m.ID, Name: m.Name, Kind: m.Kind, Line: m.Line, Licence: m.Licence, Download: m.DownloadSize(dir),
			Memory: m.Memory, Chosen: c.Speech() == m.ID}
		if m.Light() { // listening's own download
			mv.Installed, mv.Installing, mv.Loaded = st.Installed, st.Installing, lightLoaded
			if st.Installing {
				mv.Progress = st.Progress
			}
			out = append(out, mv)
			continue
		}
		mv.Installing, mv.Loaded = installing == m.ID, loaded == m.ID
		if mv.Installing {
			mv.Progress = progress
		} else {
			mv.Installed = heavyInstalled(m.ID)
		}
		if errID == m.ID {
			mv.Error = err
		}
		switch {
		case !mv.Chosen || mv.Installing:
		case !mv.Installed:
			mv.Note = modelMissing(m.ID)
		case c.Enabled && !mv.Loaded && whyID == m.ID && why != "":
			mv.Note = why
		}
		out = append(out, mv)
	}
	return out
}

// heavyView is Parakeet 0.6B ("heavy") as older dashboards read it (GET /api/voice's heavy).
type heavyView struct {
	Installed  bool    `json:"installed"`
	Installing bool    `json:"installing"`
	Progress   float64 `json:"progress,omitempty"` // 0..1 while installing
	Error      string  `json:"error,omitempty"`    // the download failed
	Download   int64   `json:"downloadBytes"`      // what installing fetches (the runtime too, if it's missing)
	Loaded     bool    `json:"loaded"`             // in memory now
	Note       string  `json:"note,omitempty"`     // it's chosen, but the light one reads everything: why
}

func heavyOf(ms []modelView) heavyView {
	for _, m := range ms {
		if m.ID == config.SpeechHeavy {
			return heavyView{Installed: m.Installed, Installing: m.Installing, Progress: m.Progress, Error: m.Error,
				Download: m.Download, Loaded: m.Loaded, Note: m.Note}
		}
	}
	return heavyView{}
}

// modelID is the model a request is about: {id}, or "heavy" on the older route.
func modelID(r *http.Request) string {
	if id := r.PathValue("id"); id != "" {
		return id
	}
	return config.SpeechHeavy
}

// installModel downloads a model (and the runtime, if it's missing) in the background, one at a time; once it's there
// and chosen, the listener loads it. The light one is listening's own download (POST /api/voice/install).
func (s *Server) installModel(w http.ResponseWriter, r *http.Request) {
	id := modelID(r)
	m, ok := voice.ModelByID(id)
	switch {
	case !ok:
		writeErr(w, http.StatusNotFound, "no such speech model")
		return
	case m.Light():
		s.installVoice(w, r)
		return
	case !heavySupported():
		writeErr(w, http.StatusBadRequest, "the speech models need Windows, a Mac or Linux")
		return
	}
	v := s.voice()
	h := &v.heavy
	h.mu.Lock()
	if h.installing != "" {
		other := h.installing
		h.mu.Unlock()
		if other != id {
			writeErr(w, http.StatusConflict, modelName(other)+" is still downloading: one at a time")
			return
		}
		writeJSON(w, http.StatusAccepted, s.voiceView())
		return
	}
	h.installing, h.progress = id, 0
	if h.errID == id {
		h.err, h.errID = "", ""
	}
	h.mu.Unlock()
	go func() {
		client := &http.Client{Timeout: time.Hour}
		err := heavyInstall(context.Background(), voiceDir(), id, client, func(done, total int64) {
			h.mu.Lock()
			h.progress = min(float64(done)/float64(max(total, 1)), 1)
			h.mu.Unlock()
		})
		h.mu.Lock()
		h.installing, h.progress = "", 0
		if err != nil {
			h.err, h.errID = "Couldn't download "+m.Name+": "+err.Error(), id
		}
		h.mu.Unlock()
		if err != nil {
			logf("voice: speech model %s install: %v", id, err)
			return
		}
		logf("voice: speech model %s installed", id)
		voicePoke(v.changed) // the listener loads it when it's chosen
	}()
	writeJSON(w, http.StatusAccepted, s.voiceView())
}

// uninstallModel deletes a model; the others stay. If it's chosen, the choice goes back to light, so the listener
// lets go of it. The light one goes only with the whole of voice (DELETE /api/voice/install).
func (s *Server) uninstallModel(w http.ResponseWriter, r *http.Request) {
	id := modelID(r)
	m, ok := voice.ModelByID(id)
	switch {
	case !ok:
		writeErr(w, http.StatusNotFound, "no such speech model")
		return
	case m.Light():
		writeErr(w, http.StatusBadRequest, "the light model listens for “Orbit”: it goes only with voice commands")
		return
	}
	v := s.voice()
	v.heavy.mu.Lock()
	busy := v.heavy.installing == id
	v.heavy.mu.Unlock()
	switch run := v.meetNow(); {
	case busy:
		writeErr(w, http.StatusConflict, m.Name+" is still downloading")
		return
	case run != nil && run.heavy != nil && run.model == id:
		writeErr(w, http.StatusConflict, "stop the meeting first: it is read with "+m.Name)
		return
	}
	if s.cfg.Get().Voice.Speech() == id {
		if _, err := s.cfg.Update(func(c *config.Config) error {
			c.Voice.Model, c.Voice.Meeting.Model = "", ""
			return nil
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		voicePoke(v.changed)
	}
	if s.cfg.Get().Voice.Meeting.Speech == id { // meetings' own choice (PROTOCOL 49.20): back to the commands' model
		if _, err := s.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.Speech = ""; return nil }); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if s.cfg.Get().Voice.Dictation.Speech == id { // Dictation's own choice: the same
		if _, err := s.cfg.Update(func(c *config.Config) error { c.Voice.Dictation.Speech = ""; return nil }); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	// Dictation keeps its models a while after the last dictation: not this time
	v.dictLetGo()
	s.workLetGo()             // … nor does what another PC used it for (work.go)
	for i := 0; i < 50; i++ { // the listener lets go of the model when it restarts without it
		v.heavy.mu.Lock()
		loaded := v.heavy.eng != nil && v.heavy.id == id || v.ownLoaded(id)
		v.heavy.mu.Unlock()
		if !loaded {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := voice.RemoveModel(voiceDir(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't delete "+m.Name+": "+err.Error())
		return
	}
	v.heavy.mu.Lock()
	if v.heavy.errID == id {
		v.heavy.err, v.heavy.errID = "", ""
	}
	v.heavy.mu.Unlock()
	writeJSON(w, http.StatusOK, s.voiceView())
}
