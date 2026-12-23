// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// The keyboard's brightness keys act on the screen the pointer is on (PROTOCOL 51.10; platform/screenbright.go).
//
// The PC with the keys (a Mac: platform.WatchBrightKeys) is asked at every press:
//
//   - The mouse is on another PC that says it understands ("hello" v shareHelloBright): a "bright" line with the
//     steps goes there, and that PC changes the screen under the mouse.
//   - The pointer is here, on a screen the keys don't dim themselves (an external monitor): this PC changes it.
//   - Anything else, or the switch off: the press is left to the system, as before.
//
// The switch (ShareMouse.BrightOff) counts on both PCs: with it off the PC with the keys leaves them alone, and a PC
// the mouse is on changes no screen for another's keys.
//
// Presses come faster than a monitor answers, so they are added up and one change at a time is made. Each change
// shows a bar with the new level on the screen that changed (platform.ShowBright), on the PC that screen is on.
//
// A monitor keeps its backlight setting. A screen that can only be dimmed in software forgets it when Orbit ends,
// so its level is kept in the config (ShareMouse.Dim) and handed back to the platform at the start. With the
// switch off no picture stays darkened: the keys couldn't brighten it again.

// shareHelloBright: "hello" v from this version on: "bright" is understood.
const shareHelloBright = 4

// brightMaxSteps: what one "bright" line, or one change, may move a screen by.
const brightMaxSteps = 4

// The operating system's part; tests replace these.
var (
	brightWatch = platform.WatchBrightKeys
	brightOwn   = platform.ScreenBrightOwn
	brightStep  = platform.ScreenBrightStep
	brightDim   = platform.ScreenDimRestore
	brightShow  = platform.ShowBright
	// brightSaveAfter: a level is written to the config this long after the last press (a held key writes once).
	brightSaveAfter = 1500 * time.Millisecond
)

type brightState struct {
	mu      sync.Mutex
	pending int
	running bool
	said    string // the last line logged, and when
	saidAt  time.Time
	noted   map[string]bool    // screens the person was told are dimmed in software
	dim     map[string]float64 // levels not written to the config yet (1: no longer dimmed)
	dimSave *time.Timer
}

var brightStates sync.Map // *Server → *brightState

func (s *Server) brightSt() *brightState {
	v, _ := brightStates.LoadOrStore(s, &brightState{noted: map[string]bool{}})
	return v.(*brightState)
}

// watchBrightKeys watches this PC's brightness keys for as long as ctx lives.
func (s *Server) watchBrightKeys(ctx context.Context) {
	if !s.opt.Demo {
		if c := s.cfg.Get().ShareMouse; !c.BrightOff && len(c.Dim) > 0 {
			brightDim(c.Dim)
		}
		s.cfg.Watch(func(old, new config.Config) {
			if old.ShareMouse.BrightOff == new.ShareMouse.BrightOff {
				return
			}
			dim := new.ShareMouse.Dim
			if new.ShareMouse.BrightOff {
				dim = nil
			}
			go brightDim(dim) // it waits for a monitor that is being talked to
		})
	}
	stop, err := brightWatch(s.brightKey)
	if err != nil {
		if !errors.Is(err, platform.ErrUnsupported) {
			logf("brightness keys: they can't be watched: %v", err)
		}
		return
	}
	volumeKeys(s.volumeKey) // the volume keys ride on the same watch (sharevolume.go)
	<-ctx.Done()
	volumeKeys(nil)
	stop()
	s.brightSave(s.brightSt())
}

// brightKey is asked at every press of a brightness key (on the hook's thread: it never blocks): true takes the
// press from the system.
func (s *Server) brightKey(up bool) bool {
	if s.cfg.Get().ShareMouse.BrightOff || s.paused() {
		return false
	}
	step := -1
	if up {
		step = 1
	}
	st := s.smState()
	if ph, id := st.m.Where(); ph == sharemouse.Away {
		st.mu.Lock()
		l, _ := st.links[id].(*pcLink)
		st.mu.Unlock()
		if l == nil || l.peerV.Load() < shareHelloBright {
			return false // a phone, or a PC with an older Orbit: this PC's own screen, as before
		}
		l.send(shareLine{T: "bright", N: step})
		return true
	}
	if brightOwn() {
		return false
	}
	s.brightQueue(step, "")
	return true
}

// brightQueue adds steps to what the screen under the pointer is still to move by; from: the PC whose keys they
// are ("" this one).
func (s *Server) brightQueue(steps int, from string) {
	steps = min(max(steps, -brightMaxSteps), brightMaxSteps)
	if steps == 0 || s.opt.Demo || s.cfg.Get().ShareMouse.BrightOff {
		return
	}
	b := s.brightSt()
	b.mu.Lock()
	b.pending = min(max(b.pending+steps, -brightMaxSteps), brightMaxSteps)
	start := !b.running
	b.running = true
	b.mu.Unlock()
	if start {
		go s.brightRun(b, from)
	}
}

func (s *Server) brightRun(b *brightState, from string) {
	for {
		b.mu.Lock()
		n := b.pending
		b.pending = 0
		if n == 0 {
			b.running = false
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		res, err := brightStep(n)
		s.brightSay(b, res, err, from)
		if err == nil {
			brightShow(res)
			s.brightRemember(b, res)
		}
	}
}

// brightRemember keeps a screen's software dimming for the next start, and forgets it once the screen is back at
// full or its own backlight answers.
func (s *Server) brightRemember(b *brightState, res platform.BrightResult) {
	if res.Key == "" {
		return
	}
	lv := 1.0
	if res.How == platform.BrightSoft && res.Level < 1 {
		lv = res.Level
	}
	b.mu.Lock()
	if b.dim == nil {
		b.dim = map[string]float64{}
	}
	b.dim[res.Key] = lv
	if b.dimSave == nil {
		b.dimSave = time.AfterFunc(brightSaveAfter, func() { s.brightSave(b) })
	} else {
		b.dimSave.Reset(brightSaveAfter)
	}
	b.mu.Unlock()
}

// brightSave writes the levels brightRemember collected, when they differ from what the config holds.
func (s *Server) brightSave(b *brightState) {
	b.mu.Lock()
	dim := b.dim
	b.dim = nil
	b.mu.Unlock()
	have := s.cfg.Get().ShareMouse.Dim
	changed := false
	for k, v := range dim {
		old, ok := have[k]
		changed = changed || (v >= 1 && ok) || (v < 1 && (!ok || old != v))
	}
	if !changed {
		return
	}
	if _, err := s.cfg.Update(func(c *config.Config) error {
		for k, v := range dim {
			if v >= 1 {
				delete(c.ShareMouse.Dim, k)
				continue
			}
			if c.ShareMouse.Dim == nil {
				c.ShareMouse.Dim = map[string]float64{}
			}
			c.ShareMouse.Dim[k] = v
		}
		if len(c.ShareMouse.Dim) == 0 {
			c.ShareMouse.Dim = nil
		}
		return nil
	}); err != nil {
		logf("brightness: the dimming couldn't be saved for the next start: %v", err)
	}
}

// brightSay logs what a change did (the same thing at most once in ten seconds: a held key makes many), and tells
// the person once when a screen can only be dimmed in software.
func (s *Server) brightSay(b *brightState, res platform.BrightResult, err error, from string) {
	name := res.Screen
	if name == "" {
		name = "the screen under the pointer"
	}
	var line string
	switch {
	case err != nil:
		line = fmt.Sprintf("brightness: %s wasn't changed: %v", name, err)
	case res.How == platform.BrightSoft:
		line = fmt.Sprintf("brightness: %s is dimmed in software (its cable carries no brightness commands, or the monitor takes none)", name)
	case res.How == platform.BrightPanel:
		line = fmt.Sprintf("brightness: %s, the built-in screen, was changed", name)
	default:
		line = fmt.Sprintf("brightness: %s's own backlight was changed", name)
	}
	if from != "" {
		line += " by " + from + "'s keys"
	}
	b.mu.Lock()
	say := line != b.said || s.now().Sub(b.saidAt) > 10*time.Second
	if say {
		b.said, b.saidAt = line, s.now()
	}
	note := err == nil && res.How == platform.BrightSoft && !b.noted[name]
	if note {
		b.noted[name] = true
	}
	b.mu.Unlock()
	if say {
		if err == nil {
			line += fmt.Sprintf(" (now %d%%)", int(res.Level*100+0.5))
		}
		logf("%s", line)
	}
	if note {
		s.notify(platform.Note{Title: name + " is dimmed in software", Silent: true,
			Text: "Its cable carries no brightness commands, so Orbithread darkens the picture instead of the backlight. A USB-C to DisplayPort cable usually carries them."})
	}
}
