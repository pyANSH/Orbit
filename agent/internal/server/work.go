// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// Heavy work for another paired PC (PROTOCOL 61): this computer as the helper. It reads sound another of the person's
// PCs sends it, with a speech model of its own, and sends the words back.
//
// Who may ask, and how:
//   - only a paired PC with the "heavy_work" permission here (Settings → Permissions: "Do heavy work for this device"),
//     off for every device until the person at this computer allows it. Ask shows this computer's consent prompt; the
//     other PC reads by itself meanwhile, and a yes counts for workYes.
//   - only over the home network (both ends pinned, PROTOCOL 20.1b) or Tailscale (WhoIs, node pinned). Never Bluetooth,
//     never loopback, never a phone.
//
// What stays here: nothing. The sound is in memory only, wiped when its job ends or fails; the words are in the answer
// and nowhere else: not in a file, not in the log. What is kept is a number a speech model (how fast it reads).
//
//	GET  /api/work                        what this computer can do for the caller, and how busy it is (workOffer)
//	POST /api/work/ready?model=&lang=     load the speech model, the first sound is coming
//	POST /api/work/read?model=&lang=&use= sound (16-bit mono 16 kHz PCM, at most workMaxSound) → {"text","model","ms"}

const (
	workPath     = "/api/work"
	workMaxSound = 60 * voice.Rate * 2 // bytes of one stretch: 60 s
	workYes      = 12 * time.Hour      // a yes to the consent prompt counts this long
	workNo       = 10 * time.Minute    // … a no: the other PC doesn't bring the prompt up again until then
	workPerDev   = 4                   // jobs of one device at once
)

// The parts tests replace.
var (
	workKeep      = 10 * time.Minute // a speech model stays loaded this long after the last job
	workLoad      = platform.LoadNow
	workSpeedPath = func() string { return filepath.Join(platform.DataDir(), "work.json") }
	workModels    = func() []string { // the speech models on this computer, the light one last
		var out []string
		for _, m := range voice.Models {
			if !m.Light() && heavyInstalled(m.ID) {
				out = append(out, m.ID)
			}
		}
		if voice.Installed(voiceDir()) {
			out = append(out, config.SpeechLight)
		}
		return out
	}
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET "+workPath, s.workDev(s.workOfferHTTP))
		s.mux.Handle("POST "+workPath+"/ready", s.workDev(s.workReadyHTTP))
		s.mux.Handle("POST "+workPath+"/read", s.workDev(s.workReadHTTP))
		s.mux.Handle("POST "+workPath+"/claude", s.workDev(s.workClaudeHTTP)) // work_claude.go
		s.cfg.Watch(s.workConfig)
	})
}

// workState is heavy work's part of the server: as the helper (this file) and as the one that asks (work_ask.go).
type workState struct {
	mu     sync.Mutex
	grants map[string]workGrant // device id → its answer at the consent prompt
	jobs   map[*workJob]struct{}
	speed  map[string]int // speech model → ms for 10 s of sound (workNoted); nil: not read from its file yet
	bench  map[string]bool
	hold   workHold
	claude workClaudeSeen
	ask    workAsker
}

type workGrant struct {
	token  string // the record's token hash then: a new pairing asks again
	yes    bool
	asking bool
	until  time.Time
}

type workJob struct {
	dev    string
	claude bool // a question for Claude
	stop   context.CancelFunc
}

var workStates sync.Map // *Server → *workState

func (s *Server) work() *workState {
	v, _ := workStates.LoadOrStore(s, &workState{grants: map[string]workGrant{}, jobs: map[*workJob]struct{}{}, bench: map[string]bool{}})
	return v.(*workState)
}

// ---- who may ask --------------------------------------------------------------------------------------------------

// workDev lets in only a paired PC with the permission, over the home network or Tailscale (see above). "ask" goes
// through to the handler.
func (s *Server) workDev(h http.HandlerFunc) http.Handler { return s.workDevFor(auth.PermWork, h) }

// workDevFor is workDev for another permission (agents' jobs, work_jobs.go).
func (s *Server) workDevFor(perm string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, ok := remoteIP(r)
		if via := viaOf(r); !ok || via != viaLAN && (via != "" || !IsTailscale(ip)) {
			writeErr(w, http.StatusForbidden, "work comes over the home network or Tailscale only")
			return
		}
		s.devSoft(perm, func(w http.ResponseWriter, r *http.Request) {
			p := peerOf(r)
			d, ok := s.cfg.Get().Device(p.DeviceID)
			if p.Local || !ok || !d.Agent() || s.opt.Demo {
				writeErr(w, http.StatusForbidden, "this is for your paired computers only")
				return
			}
			h(w, r)
		}).ServeHTTP(w, r)
	})
}

// workMay: the device may use this computer now. asked: the consent prompt is on this computer's screen, or was
// answered no a moment ago (why says which).
func (s *Server) workMay(p *auth.Peer) (ok bool, why string) {
	d, found := s.cfg.Get().Device(p.DeviceID)
	if !found {
		return false, "not paired"
	}
	switch peerFor(d).Can(auth.PermWork) {
	case auth.Allow:
		return true, ""
	case auth.Ask:
	default:
		return false, permMessage(p, auth.PermWork)
	}
	st, now := s.work(), s.opt.Now()
	st.mu.Lock()
	defer st.mu.Unlock()
	g := st.grants[d.ID]
	if g.token == d.TokenHash && (g.asking || now.Before(g.until)) {
		switch {
		case g.asking:
			return false, s.cfg.Name() + " is asking whether to allow it"
		case g.yes:
			return true, ""
		}
		return false, "it was turned down on " + s.cfg.Name()
	}
	st.grants[d.ID] = workGrant{token: d.TokenHash, asking: true}
	go func() {
		yes := s.allowed(peerFor(d), auth.PermWork, "Dictation, meetings and Claude prompts, until tomorrow")
		g := workGrant{token: d.TokenHash, yes: yes, until: s.opt.Now().Add(workYes)}
		if !yes {
			g.until = s.opt.Now().Add(workNo)
		}
		st.mu.Lock()
		st.grants[d.ID] = g
		st.mu.Unlock()
	}()
	return false, s.cfg.Name() + " is asking whether to allow it"
}

// workRest is why this computer takes no heavy work now ("" = it does).
func (s *Server) workRest() string {
	switch v := s.voice(); {
	case s.isOff():
		return "Orbithread is off there"
	case v.gameRest():
		return "a game is running there"
	case v.saverRest():
		return "Orbithread power saver is on there"
	}
	return ""
}

// workConfig ends the jobs of a device that is unpaired, paired anew or no longer allowed, and lets the speech models
// go when the choice of them changes here.
func (s *Server) workConfig(old, new config.Config) {
	v, ok := workStates.Load(s)
	if !ok {
		return
	}
	st := v.(*workState)
	gone := func(id string) bool {
		o, _ := old.Device(id)
		d, ok := new.Device(id)
		return !ok || d.TokenHash != o.TokenHash || d.Perms[auth.PermWork] == auth.Deny
	}
	st.mu.Lock()
	for j := range st.jobs {
		if gone(j.dev) || j.claude && new.Voice.Work.NoClaude {
			j.stop()
		}
	}
	for id := range st.grants {
		if d, ok := new.Device(id); !ok || d.Perms[auth.PermWork] != auth.Ask {
			delete(st.grants, id)
		}
	}
	st.mu.Unlock()
	if old.Voice.Model != new.Voice.Model || old.Voice.Meeting.Speech != new.Voice.Meeting.Speech ||
		old.Voice.Dictation.Speech != new.Voice.Dictation.Speech {
		go s.workLetGo()
	}
}

// workBegin starts a job for the request's device: its context ends with the request, or when the device may no longer
// ask. The refusal is written when it can't start.
func (s *Server) workBegin(w http.ResponseWriter, r *http.Request) (ctx context.Context, end func(), ok bool) {
	p := peerOf(r)
	if ok, why := s.workMay(p); !ok {
		writeErr(w, http.StatusForbidden, why)
		return nil, nil, false
	}
	if why := s.workRest(); why != "" {
		writeErr(w, http.StatusServiceUnavailable, why)
		return nil, nil, false
	}
	st := s.work()
	st.mu.Lock()
	defer st.mu.Unlock()
	n := 0
	for j := range st.jobs {
		if j.dev == p.DeviceID {
			n++
		}
	}
	if n >= workPerDev {
		writeErr(w, http.StatusTooManyRequests, "too much at once")
		return nil, nil, false
	}
	ctx, stop := context.WithCancel(r.Context())
	j := &workJob{dev: p.DeviceID, claude: r.URL.Path == workPath+"/claude", stop: stop}
	st.jobs[j] = struct{}{}
	return ctx, func() {
		stop()
		st.mu.Lock()
		delete(st.jobs, j)
		st.mu.Unlock()
	}, true
}

// ---- what this computer offers -------------------------------------------------------------------------------------

// workOffer is what a computer can do for another, and how busy it is.
type workOffer struct {
	V       int         `json:"v"`
	Allowed bool        `json:"allowed"`       // it takes this device's jobs now
	Why     string      `json:"why,omitempty"` // … why not
	Asks    bool        `json:"asks,omitempty"`
	Models  []workModel `json:"models"` // the speech models on it
	Claude  bool        `json:"claude"` // Claude Code is on it, and not kept out
	Cores   int         `json:"cores"`
	CPU     float64     `json:"cpu"` // how much of the processor is in use, 0..1 (-1: not known)
	MemFree int64       `json:"memFree,omitempty"`
	MemAll  int64       `json:"memAll,omitempty"`
	Battery *workPower  `json:"battery,omitempty"` // nil: no battery
	Jobs    int         `json:"jobs"`              // running now, everyone's
}

type workModel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Hindi bool   `json:"hindi,omitempty"` // it reads other languages than English too
	Ms    int    `json:"ms,omitempty"`    // measured: how long 10 s of sound takes (0: not measured yet)
}

type workPower struct {
	Level   int  `json:"level"`
	Plugged bool `json:"plugged"`
}

func workPowerOf(b *model.Battery) *workPower {
	if b == nil {
		return nil
	}
	return &workPower{Level: b.Level, Plugged: b.Plugged || b.Charging}
}

// workHere is this computer's own offer (Allowed and Why are the caller's to say).
func (s *Server) workHere() workOffer {
	l := workLoad()
	o := workOffer{V: 1, Models: []workModel{}, Cores: runtime.NumCPU(), CPU: l.CPU, MemFree: l.Free, MemAll: l.All}
	if s.reg != nil {
		o.Battery = workPowerOf(s.reg.SelfStatus().Battery)
	}
	o.Claude = s.workClaudeHas()
	st := s.work()
	for _, id := range workModels() {
		o.Models = append(o.Models, workModel{ID: id, Name: modelName(id), Hindi: slices.Contains(config.SpeechHindiModels, id),
			Ms: s.workMs(id)})
	}
	st.mu.Lock()
	o.Jobs = len(st.jobs)
	st.mu.Unlock()
	return o
}

func (s *Server) workOfferHTTP(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	o := s.workHere()
	o.Asks = p.Can(auth.PermWork) == auth.Ask
	if o.Asks { // asking what's here never brings the prompt up: a job does
		st := s.work()
		st.mu.Lock()
		g := st.grants[p.DeviceID]
		o.Allowed = g.yes && s.opt.Now().Before(g.until)
		st.mu.Unlock()
		if !o.Allowed {
			o.Why = "it asks first there"
		}
	} else {
		o.Allowed = true
	}
	if why := s.workRest(); why != "" {
		o.Allowed, o.Why = false, why
	} else if o.Allowed {
		if ids := workModels(); len(ids) > 0 {
			s.workMeasure(ids[0])
		}
	}
	writeJSON(w, http.StatusOK, o)
}

// ---- how fast the speech models read here --------------------------------------------------------------------------

// workSpeeds are the measured speeds (st.mu held).
func (st *workState) speeds() map[string]int {
	if st.speed == nil {
		st.speed = map[string]int{}
		if b, err := os.ReadFile(workSpeedPath()); err == nil {
			json.Unmarshal(b, &st.speed)
		}
	}
	return st.speed
}

func (s *Server) workMs(id string) int {
	st := s.work()
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.speeds()[id]
}

// workNoted counts a reading of n samples that took so long: a model's speed is a slow average, as ms for 10 s of
// sound. A Whisper reads a 30 s window however short the sound, so its time counts as it is.
func (s *Server) workNoted(id string, n int, took time.Duration) {
	if n < voice.Rate {
		return
	}
	ms := float64(took.Milliseconds())
	if m, ok := voice.ModelByID(id); !ok || m.Kind != voice.KindWhisper {
		ms *= 10 * voice.Rate / float64(n)
	}
	st := s.work()
	st.mu.Lock()
	defer st.mu.Unlock()
	sp := st.speeds()
	was := sp[id]
	if was > 0 {
		ms = 0.7*float64(was) + 0.3*ms
	}
	now := max(1, int(math.Round(ms)))
	sp[id] = now
	if was == 0 || math.Abs(float64(now-was)) > 0.05*float64(was) {
		if b, err := json.Marshal(sp); err == nil {
			if err := os.WriteFile(workSpeedPath(), b, 0o600); err != nil {
				logf("heavy work: couldn't save the speeds: %v", err)
			}
		}
	}
}

// workMeasure times speech model id here once, in the background, when its speed isn't known yet: 10 s of made-up
// sound, nobody's voice.
func (s *Server) workMeasure(id string) {
	if !slices.Contains(workModels(), id) || s.workMs(id) > 0 {
		return
	}
	st := s.work()
	st.mu.Lock()
	busy := st.bench[id]
	st.bench[id] = true
	st.mu.Unlock()
	if busy {
		return
	}
	go func() {
		eng, done, err := s.workEngine(id)
		if err != nil {
			logf("heavy work: the speed test: %v", err)
			return
		}
		defer done()
		sound := workNoise(10 * voice.Rate)
		t0 := time.Now()
		if _, err := s.workRun(context.Background(), id, eng, sound, false, ""); err != nil {
			return
		}
		s.workNoted(id, len(sound), time.Since(t0))
		logf("heavy work: %s reads 10 s of sound in %d ms here", modelName(id), s.workMs(id))
	}()
}

// workNoise is made-up sound with the rhythm of speech.
func workNoise(n int) []float32 {
	out := make([]float32, n)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range out {
		t := float64(i) / voice.Rate
		loud := math.Max(0, math.Sin(2*math.Pi*3*t)) * 0.2
		out[i] = float32(loud * (0.6*math.Sin(2*math.Pi*140*t) + 0.3*math.Sin(2*math.Pi*720*t) + 0.1*(r.Float64()*2-1)))
	}
	return out
}

// ---- reading -------------------------------------------------------------------------------------------------------

// workHold keeps the last speech model a job used loaded for workKeep.
type workHold struct {
	mu   sync.Mutex
	id   string
	free func()
	t    *time.Timer
}

// workEngine is speech model id, loaded, and how to let go of it once the job ended.
func (s *Server) workEngine(id string) (voice.Transcriber, func(), error) {
	v := s.voice()
	open := func() (voice.Transcriber, func(), error) {
		if id == config.SpeechLight {
			e, err := v.acquire()
			if err != nil {
				return nil, nil, err
			}
			return e, sync.OnceFunc(v.release), nil
		}
		e, free, why := v.speechOpen(id)
		if e == nil {
			return nil, nil, errors.New(why)
		}
		return e, free, nil
	}
	e, done, err := open()
	if err != nil {
		return nil, nil, err
	}
	h := &s.work().hold
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.id != id {
		if h.free != nil {
			h.free()
			h.free, h.id = nil, ""
		}
		if _, free, err := open(); err == nil {
			h.free, h.id = free, id
		}
	}
	if h.t != nil {
		h.t.Stop()
	}
	h.t = time.AfterFunc(workKeep, s.workLetGo)
	return e, done, nil
}

// workLetGo frees the speech model kept for heavy work.
func (s *Server) workLetGo() {
	h := &s.work().hold
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.free != nil {
		h.free()
		h.free, h.id = nil, ""
	}
}

// workPick is the model that reads: the one asked for when it's here, else the quickest measured of the others that
// can read lang (not measured: the catalogue's order), the light one only for English and when there is nothing else.
func (s *Server) workPick(want, lang string) (string, error) {
	english := lang == "" || lang == config.SpeechEnglish
	have := slices.DeleteFunc(workModels(), func(id string) bool {
		return !english && !slices.Contains(config.SpeechHindiModels, id)
	})
	if len(have) == 0 {
		if english {
			return "", errors.New("no speech model is on " + s.cfg.Name())
		}
		return "", errors.New("no speech model for that language is on " + s.cfg.Name())
	}
	if want != "" && slices.Contains(have, want) {
		return want, nil
	}
	best := have[0]
	if best == config.SpeechLight {
		return best, nil
	}
	for _, id := range have[1:] {
		if id == config.SpeechLight {
			continue
		}
		if a, b := s.workMs(id), s.workMs(best); a > 0 && b > 0 && a < b {
			best = id
		}
	}
	return best, nil
}

// workRun reads samples with eng when it's its turn (urgent: someone waits for it). This computer's own commands go
// first all the same: they're urgent too and came earlier or wait no longer than one reading.
func (s *Server) workRun(ctx context.Context, id string, eng voice.Transcriber, samples []float32, urgent bool, lang string) (string, error) {
	if hr, ok := eng.(heavyReader); ok && id != config.SpeechLight {
		return s.voice().heavyReadIn(ctx, hr, samples, urgent, lang)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return eng.Transcribe(samples)
}

// workAsked reads the model and languages a request names ("" when it names none); false: a 400 was written.
func workAsked(w http.ResponseWriter, r *http.Request) (want, lang string, ok bool) {
	q := r.URL.Query()
	want, lang = q.Get("model"), q.Get("lang")
	if want != "" && !slices.Contains(config.SpeechModels, want) {
		want = "" // a newer Orbithread's: this one picks
	}
	if lang != "" && lang != config.SpeechEnglish && lang != config.SpeechHindiEnglish {
		ids := strings.Split(lang, ",")
		if len(ids) > config.MaxSpeechLanguages || slices.ContainsFunc(ids, func(id string) bool { return config.SpeechLanguageName(id) == "" }) {
			writeErr(w, http.StatusBadRequest, "unknown language")
			return "", "", false
		}
	}
	return want, lang, true
}

// workReadyHTTP loads the speech model for the sound that is about to come.
func (s *Server) workReadyHTTP(w http.ResponseWriter, r *http.Request) {
	want, lang, ok := workAsked(w, r)
	if !ok {
		return
	}
	_, end, ok := s.workBegin(w, r)
	if !ok {
		return
	}
	id, err := s.workPick(want, lang)
	if err != nil {
		end()
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	go func() {
		defer end()
		if _, done, err := s.workEngine(id); err != nil {
			logf("heavy work: %v", err)
		} else {
			done()
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"model": id, "ms": s.workMs(id)})
}

// workReadHTTP reads one stretch of sound. The sound is wiped however the job ends; the words go into the answer only.
func (s *Server) workReadHTTP(w http.ResponseWriter, r *http.Request) {
	want, lang, ok := workAsked(w, r)
	if !ok {
		return
	}
	ctx, end, ok := s.workBegin(w, r)
	if !ok {
		return
	}
	defer end()
	longTransfer(w) // the reading may take longer than a request's usual time
	pcm, err := io.ReadAll(io.LimitReader(r.Body, workMaxSound+1))
	defer clear(pcm)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "the sound didn't arrive whole")
		return
	}
	if len(pcm) == 0 || len(pcm)%2 != 0 || len(pcm) > workMaxSound {
		writeErr(w, http.StatusBadRequest, "not a stretch of sound of at most 60 s")
		return
	}
	id, err := s.workPick(want, lang)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	eng, done, err := s.workEngine(id)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	defer done()
	samples := voiceSamples(make([]float32, 0, len(pcm)/2), pcm)
	defer clear(samples)
	use := r.URL.Query().Get("use")
	t0 := time.Now()
	text, err := s.workRun(ctx, id, eng, samples, use == config.WorkDictation, lang)
	took := time.Since(t0)
	if err == nil {
		err = ctx.Err() // unpaired, or no longer allowed, meanwhile: the words go nowhere
	}
	if err != nil {
		if ctx.Err() == nil {
			logf("heavy work: %s for %s: %v", id, peerOf(r).Name, err)
		}
		writeErr(w, http.StatusServiceUnavailable, "the reading was stopped")
		return
	}
	s.workNoted(id, len(samples), took)
	writeJSON(w, http.StatusOK, workReading{Text: text, Model: id, Ms: int(took.Milliseconds())})
}

type workReading struct {
	Text  string `json:"text"`
	Model string `json:"model"`
	Ms    int    `json:"ms"`
}
