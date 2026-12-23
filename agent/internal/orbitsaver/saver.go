// SPDX-License-Identifier: GPL-3.0-or-later

// Package orbitsaver is Orbit power saver (PROTOCOL 18): Orbit's own low-resource mode. While it is on, Orbit
// itself takes as little as it can: the speech models are unloaded and the wake word and voice commands pause, a
// recorded meeting keeps only its sound (reading it, the notes and the screenshots' reading wait in a queue that
// survives restarts), background scans run less often, screenshots aren't sent to phones by themselves, and the
// dashboard, the island and the phones go easy (no seconds, no motion, no blur, slower refresh).
//
// It changes nothing of the system's own power settings: the power plan, Low Power Mode or power-profiles-daemon
// switch only with Coding mode now (internal/codingmode, internal/powersave).
//
// Here: the switch and its settings (orbit-saver.json), the deferral queue (orbit-saver-queue.json), the longer
// intervals of the background scans, and the battery rule (on below N % on battery, off on the charger).
package orbitsaver

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Why the mode is on.
const (
	WhyHand    = "hand"    // switched on by hand (dashboard, island, tray, phone, scene, CLI)
	WhyBattery = "battery" // the battery rule: on battery below the setting
	WhySystem  = "system"  // with the system's battery saver (Link)
)

// MaxAutoBelow is the highest battery level the rule may be set to.
const MaxAutoBelow = 80

// State is orbit-saver.json.
type State struct {
	On    bool      `json:"on,omitempty"`
	Since time.Time `json:"since,omitzero"`
	Why   string    `json:"why,omitempty"` // WhyHand or WhyBattery while on
	// AutoBelow turns the mode on when the PC runs on battery at or below this level (%); 0 (the default): never.
	// The battery rule turns it off again on the charger, only when it was the one that turned it on.
	AutoBelow int `json:"autoBelow,omitempty"`
}

// active mirrors the process's own Store (Default), for the loops that have no Server at hand (the registry's scans).
var active atomic.Bool

// Active reports whether Orbit power saver is on in this process.
func Active() bool { return active.Load() }

// Store keeps the switch; the zero value is unusable, use Open.
type Store struct {
	path   string
	global bool // mirrors into Active
	mu     sync.Mutex
	st     State
	on     atomic.Bool
	watch  []func(State)
}

// Open reads the store at path (a missing or unreadable file: off). global: Active follows it.
func Open(path string, global bool) *Store {
	s := &Store{path: path, global: global}
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &s.st) != nil {
			s.st = State{}
		}
	}
	s.st.AutoBelow = clampAuto(s.st.AutoBelow)
	s.mirror()
	return s
}

// DefaultPath is orbit-saver.json in dir (the config folder).
func DefaultPath(dir string) string { return filepath.Join(dir, "orbit-saver.json") }

func clampAuto(n int) int { return min(max(n, 0), MaxAutoBelow) }

func (s *Store) mirror() {
	s.on.Store(s.st.On)
	if s.global {
		active.Store(s.st.On)
	}
}

// On reports whether the mode is on (no lock).
func (s *Store) On() bool { return s != nil && s.on.Load() }

// Get returns the state.
func (s *Store) Get() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

// Watch calls f (on the caller's goroutine of Set) after every change of the switch.
func (s *Store) Watch(f func(State)) {
	s.mu.Lock()
	s.watch = append(s.watch, f)
	s.mu.Unlock()
}

// Set switches the mode; why is WhyHand or WhyBattery. changed is false when it was so already (a hand switch-on over
// the battery's makes it the hand's, so the charger leaves it on).
func (s *Store) Set(on bool, why string, now time.Time) (changed bool, err error) {
	s.mu.Lock()
	st := s.st
	if on == st.On && (!on || why == st.Why || why == WhyBattery) {
		s.mu.Unlock()
		return false, nil
	}
	changed = on != st.On
	st.On = on
	if on {
		if changed {
			st.Since = now.UTC()
		}
		st.Why = why
	} else {
		st.Since, st.Why = time.Time{}, ""
	}
	if err := s.save(st); err != nil {
		s.mu.Unlock()
		return false, err
	}
	s.st = st
	s.mirror()
	watch := slices.Clone(s.watch)
	s.mu.Unlock()
	if changed {
		for _, f := range watch {
			f(st)
		}
	}
	return changed, nil
}

// SetAutoBelow sets the battery rule's level (0: off).
func (s *Store) SetAutoBelow(n int) error {
	if n < 0 || n > MaxAutoBelow {
		return errors.New("autoBelow is 0 (off) to 80")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.st
	st.AutoBelow = n
	if err := s.save(st); err != nil {
		return err
	}
	s.st = st
	return nil
}

// save writes st (s.mu held); a store without a path keeps it in memory.
func (s *Store) save(st State) error {
	if s.path == "" {
		return nil
	}
	if st == (State{}) {
		if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeJSON(s.path, st)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Auto is the battery rule at one reading: level and plugged of this PC's battery (hasBattery false: a desktop, the
// rule never acts). It returns what the switch should become and whether to change it at all: on when unplugged at or
// below AutoBelow (and it's off); off when plugged in and the rule turned it on (never one switched on by hand).
// fired is the rule's memory of this unplugged stretch: once the mode was on below the level, it doesn't turn it on
// again until the charger was in (so turning it off by hand below the level sticks for this discharge).
func Auto(st State, hasBattery bool, level int, plugged bool, fired *bool) (on, change bool) {
	if !hasBattery || level <= 0 {
		return st.On, false
	}
	if plugged {
		*fired = false
		if st.On && st.Why == WhyBattery {
			return false, true
		}
		return st.On, false
	}
	if st.AutoBelow > 0 && level <= st.AutoBelow && !st.On && !*fired {
		*fired = true
		return true, true
	}
	if st.On && st.AutoBelow > 0 && level <= st.AutoBelow {
		*fired = true // on below the level: turned off by hand from here, it stays off until the charger
	}
	return st.On, false
}
