// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/music"
)

// The music screen (PROTOCOL 58, Windows, off by default): while this PC plays music, what it plays is analysed
// from the system audio (audio.StartLoopback → music.Analyzer: 16 bands 30 times a second, the beat, tempo, mood).
// The control screen draws it through GET /api/app/music/stream, and so does the desktop clock (the same page,
// deskclock.go). The audio is analysed in memory, never stored, logged or sent anywhere.
//
//	GET  /api/app/music (local) → musicView
//	PUT  /api/app/music (local) {enabled?, mood?, control?} → musicView
//	GET  /api/app/music/stream (local) → Server-Sent Events: "f" frames {b:[16], l, p, beat} ~30 a second while
//	     music plays, "s" the state (musicState) when it changes

// The parts the music screen uses, as variables so tests can fake them.
var (
	musicLoopback   = audio.StartLoopback
	musicSupported  = func() bool { return runtime.GOOS == "windows" && audio.LoopbackAvailable() }
	musicWatchEvery = 2 * time.Second
	musicStopAfter  = 8 * time.Second // paused or stopped this long ends the run
	musicMoodEvery  = 2 * time.Second
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/app/music", s.localOnly(s.getMusic))
		s.mux.Handle("PUT /api/app/music", s.localOnly(s.putMusic))
		s.mux.Handle("GET /api/app/music/stream", s.localOnly(s.musicStream))
	})
}

// musicFrame is one visualizer frame on the stream.
type musicFrame struct {
	B    [music.NumBands]uint8 `json:"b"`
	L    float64               `json:"l"`
	P    float64               `json:"p"`
	Beat bool                  `json:"beat,omitempty"`
}

// musicState is what the music screen shows besides the bars.
type musicState struct {
	Playing bool                `json:"playing"`
	Title   string              `json:"title,omitempty"`
	Artist  string              `json:"artist,omitempty"`
	App     string              `json:"app,omitempty"`
	Art     string              `json:"art,omitempty"`
	Mood    string              `json:"mood,omitempty"`    // the mood shown (the user's, or guessed)
	Guess   string              `json:"guess,omitempty"`   // the guessed one
	Tempo   float64             `json:"tempo,omitempty"`   // BPM
	Roles   map[string][]string `json:"roles,omitempty"`   // surface → its roles: "control", or a display's name
	Control []string            `json:"control,omitempty"` // the control screen's roles (nil: it isn't one)
}

type musicView struct {
	Supported bool       `json:"supported"`
	Enabled   bool       `json:"enabled"`
	Mood      string     `json:"mood"`
	Control   string     `json:"control"`
	State     musicState `json:"state"`
}

// musicRun is one stretch of music being analysed.
type musicRun struct {
	stop chan struct{}
	done sync.WaitGroup
	pcm  chan []byte
}

type musicHub struct {
	mu      sync.Mutex
	watch   chan struct{} // closed to stop the watcher (nil: not watching)
	watched chan struct{} // closed when the last watcher has ended
	run     *musicRun
	idle    time.Time // when the music last stopped playing during a run
	state   musicState
	frame   musicFrame
	subs    map[chan any]struct{}
	deck    map[*deckReader]struct{} // who reads the bars alone (deck.go): they keep the watcher going too
	mood    music.MoodTracker
	feat    music.Features
	trackID string
}

var musicOf sync.Map // *Server → *musicHub

func (s *Server) musicHub() *musicHub {
	if h, ok := musicOf.Load(s); ok {
		return h.(*musicHub)
	}
	h, _ := musicOf.LoadOrStore(s, &musicHub{subs: map[chan any]struct{}{}, deck: map[*deckReader]struct{}{}})
	return h.(*musicHub)
}

// StartMusic starts watching for music when the music screen or the desktop clock is on (cmd/orbit, after Start;
// and whenever their settings change).
func (s *Server) StartMusic() {
	s.syncDeskClock()
	s.syncMusic()
}

// syncMusic runs the watcher while the music screen is on or somebody reads the bars (deck.go), and only then: one
// watcher and one loopback, whoever wants them.
func (s *Server) syncMusic() {
	c := s.cfg.Get()
	h := s.musicHub()
	h.mu.Lock()
	defer h.mu.Unlock()
	want := (c.Music.Enabled && musicSupported() || len(h.deck) > 0) && !s.opt.Demo // the demo's player plays nothing to hear
	switch {
	case want && h.watch == nil:
		before := h.watched
		h.watch, h.watched = make(chan struct{}), make(chan struct{})
		go func(quit, done chan struct{}) {
			defer close(done)
			if before != nil {
				<-before // the last one lets go of the loopback first
			}
			s.musicWatch(quit)
		}(h.watch, h.watched)
	case !want && h.watch != nil:
		close(h.watch)
		h.watch = nil
	}
}

// musicStopped stops watching and waits until the run (if any) has ended.
func (s *Server) musicStopped() {
	h := s.musicHub()
	h.mu.Lock()
	if h.watch != nil {
		close(h.watch)
		h.watch = nil
	}
	done := h.watched
	h.mu.Unlock()
	if done != nil {
		<-done
	}
}

// musicWatch follows now playing every 2 s: music that plays starts a run, music paused or stopped for 8 s ends it.
func (s *Server) musicWatch(quit chan struct{}) {
	h := s.musicHub()
	t := time.NewTicker(musicWatchEvery)
	defer t.Stop()
	defer s.musicEnd()
	for {
		np := s.nowPlaying()
		// Orbit power saver pauses the bars (no loopback); they come back when it ends
		saver := s.saverOn()
		playing := np != nil && np.State == model.MediaPlaying && !saver
		now := s.opt.Now()
		h.mu.Lock()
		running := h.run != nil
		if playing {
			h.idle = time.Time{}
		} else if running && h.idle.IsZero() {
			h.idle = now
		}
		ending := running && (saver || !playing && now.Sub(h.idle) >= musicStopAfter)
		h.mu.Unlock()
		switch {
		case playing && !running:
			s.musicBegin(np)
		case ending:
			s.musicEnd()
		}
		if playing {
			s.musicTrack(np)
		}
		select {
		case <-quit:
			return
		case <-t.C:
		}
	}
}

// musicTrack takes the track's details into the state; a new track forgets the mood.
func (s *Server) musicTrack(np *model.Media) {
	h := s.musicHub()
	id := np.App + "\x00" + np.Title + "\x00" + np.Artist
	h.mu.Lock()
	changed := id != h.trackID || h.state.Art != np.Art || !h.state.Playing
	if id != h.trackID {
		h.trackID = id
		h.mood.Reset()
		h.state.Guess = ""
	}
	h.state.Playing, h.state.Title, h.state.Artist, h.state.App, h.state.Art = true, np.Title, np.Artist, np.App, np.Art
	h.mu.Unlock()
	if changed {
		s.musicPublish()
	}
}

func (s *Server) musicBegin(np *model.Media) {
	h := s.musicHub()
	r := &musicRun{stop: make(chan struct{}), pcm: make(chan []byte, 64)}
	st, err := musicLoopback(func(b []byte) {
		select {
		case r.pcm <- b:
		default: // behind: drop, never block the capture thread
		}
	})
	if err != nil {
		logf("music: can't hear what this PC plays: %v", err)
		return
	}
	h.mu.Lock()
	h.run = r
	h.mu.Unlock()
	r.done.Add(1)
	go s.musicAnalyse(r)
	go func() {
		<-r.stop
		st.Stop()
	}()
	logf("music: started (%s)", np.App) // the app's name only: never the track
}

// musicEnd stops the run and forgets its state.
func (s *Server) musicEnd() {
	h := s.musicHub()
	h.mu.Lock()
	r := h.run
	h.run = nil
	h.mu.Unlock()
	if r == nil {
		return
	}
	close(r.stop)
	r.done.Wait() // its goroutines write the state: they finish first
	h.mu.Lock()
	h.state = musicState{}
	h.trackID = ""
	h.mood.Reset()
	h.mu.Unlock()
	s.musicPublish()
}

// musicAnalyse turns the audio into frames (to the stream) and the mood every 2 s.
func (s *Server) musicAnalyse(r *musicRun) {
	defer r.done.Done()
	h := s.musicHub()
	a := music.NewAnalyzer()
	moodAt := time.Now()
	emit := func(f music.Frame) {
		fr := musicFrame{B: f.Bands, L: round2(f.Level), P: round2(f.Pulse), Beat: f.Beat}
		h.mu.Lock()
		h.frame = fr
		for ch := range h.subs {
			select {
			case ch <- fr:
			default:
			}
		}
		for d := range h.deck {
			select {
			case d.ch <- f.Bands:
			default:
			}
		}
		h.mu.Unlock()
	}
	for {
		select {
		case <-r.stop:
			return
		case b := <-r.pcm:
			a.PushPCM16(b, emit)
			if time.Since(moodAt) >= musicMoodEvery {
				moodAt = time.Now()
				s.musicMood(a.Features())
			}
		}
	}
}

func round2(v float64) float64 { return float64(int(v*100+0.5)) / 100 }

func (s *Server) musicMood(f music.Features) {
	h := s.musicHub()
	pick := s.cfg.Get().Music.Mood
	h.mu.Lock()
	hint := h.state.Title + " " + h.state.Artist + " " + h.state.App
	guess := h.mood.Update(f, hint)
	h.feat = f
	mood := guess
	if pick != "" {
		mood = pick
	}
	changed := guess != h.state.Guess || mood != h.state.Mood || f.Tempo != h.state.Tempo
	h.state.Guess, h.state.Mood, h.state.Tempo = guess, mood, f.Tempo
	h.mu.Unlock()
	if changed {
		s.musicPublish()
	}
}

// ---- roles across the screens -----------------------------------------------------------------------------------

// musicSurfaces are the screens that show the music, in the order roles go to them: the control page ("control"),
// when the control screen or the desktop clock shows it and its music mode is on. The desktop clock's windows show
// the same page, so they share its roles.
func (s *Server) musicSurfaces() []string {
	c := s.cfg.Get()
	if c.Music.Control != "off" && (controlShown() || deskShown()) {
		return []string{"control"}
	}
	return nil
}

func musicRolesFor(surfaces []string) map[string][]string {
	out := map[string][]string{}
	for i, r := range music.Roles(len(surfaces)) {
		out[surfaces[i]] = r
	}
	return out
}

// musicPublish sends the state to the streams (with the roles worked out again).
func (s *Server) musicPublish() {
	h := s.musicHub()
	roles := musicRolesFor(s.musicSurfaces())
	h.mu.Lock()
	h.state.Roles = roles
	h.state.Control = roles["control"]
	st := h.state
	if !s.cfg.Get().Music.Enabled { // analysed for the deck only
		st = musicState{}
	}
	for ch := range h.subs {
		select {
		case ch <- st:
		default:
		}
	}
	h.mu.Unlock()
}

// ---- endpoints -------------------------------------------------------------------------------------------------

func (s *Server) musicView() musicView {
	c := s.cfg.Get().Music
	v := musicView{Supported: musicSupported(), Enabled: c.Enabled, Mood: nonEmpty(c.Mood, "auto"),
		Control: nonEmpty(c.Control, "on")}
	h := s.musicHub()
	h.mu.Lock()
	if c.Enabled { // else it is analysed for the deck only, if at all
		v.State = h.state
	}
	h.mu.Unlock()
	return v
}

func (s *Server) getMusic(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.musicView())
}

func (s *Server) putMusic(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		Enabled *bool   `json:"enabled"`
		Mood    *string `json:"mood"`
		Control *string `json:"control"`
	}
	if !decode(w, r, &in) {
		return
	}
	pick := func(p *string, ok func(string) bool, auto string) (string, error) {
		v := strings.TrimSpace(*p)
		if v == auto {
			return "", nil
		}
		if !ok(v) {
			return "", errors.New("bad value " + v)
		}
		return v, nil
	}
	var err error
	_, uerr := st.Update(func(c *config.Config) error {
		m := &c.Music
		if in.Enabled != nil {
			if *in.Enabled && !musicSupported() {
				return errors.New("The music screen needs Windows")
			}
			m.Enabled = *in.Enabled
		}
		if in.Control != nil {
			if m.Control, err = pick(in.Control, func(v string) bool { return v == "off" }, "on"); err != nil {
				return errors.New("control: on or off")
			}
		}
		if in.Mood != nil {
			if m.Mood, err = pick(in.Mood, music.ValidMood, "auto"); err != nil {
				return errors.New("mood: auto, calm, sad, upbeat or energetic")
			}
		}
		return nil
	})
	if uerr != nil {
		writeErr(w, http.StatusBadRequest, uerr.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	s.StartMusic()
	if in.Mood != nil { // the user's mood shows at once
		h := s.musicHub()
		h.mu.Lock()
		f := h.feat
		h.mu.Unlock()
		s.musicMood(f)
	}
	writeJSON(w, http.StatusOK, s.musicView())
}

// musicStream is the frames and the state as Server-Sent Events, for the control screen.
func (s *Server) musicStream(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	_ = rc.SetReadDeadline(time.Time{})
	h := s.musicHub()
	ch := make(chan any, 8)
	h.mu.Lock()
	if len(h.subs) >= 8 {
		h.mu.Unlock()
		writeErr(w, http.StatusTooManyRequests, "too many music streams")
		return
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}()
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(typ string, v any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(eventWriteWait))
		b, err := json.Marshal(v)
		if err != nil {
			return true
		}
		if _, err := w.Write([]byte("event: " + typ + "\ndata: " + string(b) + "\n\n")); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("s", s.musicView().State) {
		return
	}
	tick := time.NewTicker(eventKeepAlive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case v := <-ch:
			typ := "s"
			if _, ok := v.(musicFrame); ok {
				typ = "f"
			}
			if !send(typ, v) {
				return
			}
		case <-tick.C:
			if _, err := w.Write([]byte(": keep-alive\n\n")); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}
