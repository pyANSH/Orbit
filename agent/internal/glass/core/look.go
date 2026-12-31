// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"encoding/json"
	"math/bits"
	"os"
	"path/filepath"
	"time"
)

// Look decides whether this PC draws the full glass in time. The blur behind the glass is the graphics card's work. One that
// is weak, or busy with something else, leaves frames out with it: then the glass is a tint without blur, for a while.
// Every opening of a panel is judged, so it goes both ways. What was found is remembered for the screen.
type Look struct {
	Rule   int    `json:"rule"`   // how it was judged: a file of another rule doesn't count
	Screen string `json:"screen"` // what it was judged on: size and scale
	Light  bool   `json:"light"`
	Until  int64  `json:"until"` // light until then (Unix seconds), and then the blur is tried again
	Again  int    `json:"again"` // minutes the next light spell lasts
	Seen   int    `json:"seen"`  // openings judged of late, lookLast at most
	Marks  uint8  `json:"marks"` // which of them stuttered, the latest in the lowest bit
}

const (
	lookFile  = "glass-look.json"
	lookRule  = 2
	lookLast  = 5 // the openings that count
	lookSlow  = 3 // so many slow ones of them make it light
	lookFirst = 2 // minutes until the blur is tried again, twice as long each time it is no better
	lookMost  = 24 * 60
)

func newLook(screen string) Look { return Look{Rule: lookRule, Screen: screen, Again: lookFirst} }

// Slow is how many of the openings judged of late stuttered.
func (l Look) Slow() int { return bits.OnesCount8(l.Marks) }

// Judge counts one opening with the blur. It says whether the glass has to become light.
func (l *Look) Judge(stutters bool, now time.Time) bool {
	if l.Light {
		return false
	}
	l.Marks = l.Marks << 1 & (1<<lookLast - 1)
	if stutters {
		l.Marks |= 1
	}
	l.Seen = min(l.Seen+1, lookLast)
	switch slow := l.Slow(); {
	case slow >= lookSlow:
		l.Light, l.Until = true, now.Add(time.Duration(l.Again)*time.Minute).Unix()
		l.Again = min(2*l.Again, lookMost)
		return true
	case l.Seen == lookLast && slow == 0:
		l.Again = lookFirst // all is well again
	}
	return false
}

// Retry goes back to the blur when its time has come, to see whether the graphics card has time for it now.
func (l *Look) Retry(now time.Time) bool {
	if !l.Light || now.Unix() < l.Until {
		return false
	}
	l.Light, l.Until, l.Seen, l.Marks = false, 0, 0, 0
	return true
}

// ReadLook gives what was found for a screen, else a new Look for it.
func ReadLook(dir, screen string) Look {
	var l Look
	if dir != "" {
		if b, err := os.ReadFile(filepath.Join(dir, lookFile)); err == nil && json.Unmarshal(b, &l) == nil &&
			l.Rule == lookRule && l.Screen == screen && l.Again >= lookFirst && l.Again <= lookMost {
			return l
		}
	}
	return newLook(screen)
}

// Write remembers it; without a folder it is forgotten with the shell.
func (l Look) Write(dir string) error {
	if dir == "" {
		return nil
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, lookFile), b, 0o600)
}
