// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/model"
	"orbit/internal/music"
)

// The deck's sound bars (deck.go, GET /api/deck/bands): while somebody reads them and this PC plays music, what it
// plays is analysed from the system audio (audio.StartLoopback → music.Analyzer: 16 bands 30 times a second). The
// audio is analysed in memory, never stored, logged or sent anywhere; only the band levels leave. One watcher and one
// loopback, however many read.

// The parts the bars use, as variables so tests can fake them.
var (
	soundLoopback   = audio.StartLoopback
	soundWatchEvery = 2 * time.Second
	soundStopAfter  = 8 * time.Second // paused or stopped this long ends the run
)

// soundRun is one stretch of music being analysed.
type soundRun struct {
	stop chan struct{}
	done sync.WaitGroup
	pcm  chan []byte
}

type soundHub struct {
	mu      sync.Mutex
	watch   chan struct{} // closed to stop the watcher (nil: not watching)
	watched chan struct{} // closed when the last watcher has ended
	run     *soundRun
	idle    time.Time                // when the music last stopped playing during a run
	deck    map[*deckReader]struct{} // who reads the bars
}

var soundOf sync.Map // *Server → *soundHub

func (s *Server) soundHub() *soundHub {
	if h, ok := soundOf.Load(s); ok {
		return h.(*soundHub)
	}
	h, _ := soundOf.LoadOrStore(s, &soundHub{deck: map[*deckReader]struct{}{}})
	return h.(*soundHub)
}

// syncSound runs the watcher while somebody reads the bars, and only then.
func (s *Server) syncSound() {
	h := s.soundHub()
	h.mu.Lock()
	defer h.mu.Unlock()
	want := len(h.deck) > 0 && !s.opt.Demo // the demo's player plays nothing to hear
	switch {
	case want && h.watch == nil:
		before := h.watched
		h.watch, h.watched = make(chan struct{}), make(chan struct{})
		go func(quit, done chan struct{}) {
			defer close(done)
			if before != nil {
				<-before // the last one lets go of the loopback first
			}
			s.soundWatch(quit)
		}(h.watch, h.watched)
	case !want && h.watch != nil:
		close(h.watch)
		h.watch = nil
	}
}

// soundStopped stops watching and waits until the run (if any) has ended.
func (s *Server) soundStopped() {
	h := s.soundHub()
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

// soundWatch follows now playing every 2 s: music that plays starts a run, music paused or stopped for 8 s ends it.
func (s *Server) soundWatch(quit chan struct{}) {
	h := s.soundHub()
	t := time.NewTicker(soundWatchEvery)
	defer t.Stop()
	defer s.soundEnd()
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
		ending := running && (saver || !playing && now.Sub(h.idle) >= soundStopAfter)
		h.mu.Unlock()
		switch {
		case playing && !running:
			s.soundBegin(np)
		case ending:
			s.soundEnd()
		}
		select {
		case <-quit:
			return
		case <-t.C:
		}
	}
}

func (s *Server) soundBegin(np *model.Media) {
	h := s.soundHub()
	r := &soundRun{stop: make(chan struct{}), pcm: make(chan []byte, 64)}
	st, err := soundLoopback(func(b []byte) {
		select {
		case r.pcm <- b:
		default: // behind: drop, never block the capture thread
		}
	})
	if err != nil {
		logf("deck: can't hear what this PC plays: %v", err)
		return
	}
	h.mu.Lock()
	h.run = r
	h.mu.Unlock()
	r.done.Add(1)
	go s.soundAnalyse(r)
	go func() {
		<-r.stop
		st.Stop()
	}()
	logf("deck: sound bars started (%s)", np.App) // the app's name only: never the track
}

// soundEnd stops the run.
func (s *Server) soundEnd() {
	h := s.soundHub()
	h.mu.Lock()
	r := h.run
	h.run = nil
	h.mu.Unlock()
	if r == nil {
		return
	}
	close(r.stop)
	r.done.Wait()
}

// soundAnalyse turns the audio into band levels for the readers.
func (s *Server) soundAnalyse(r *soundRun) {
	defer r.done.Done()
	h := s.soundHub()
	a := music.NewAnalyzer()
	emit := func(f music.Frame) {
		h.mu.Lock()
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
		}
	}
}
