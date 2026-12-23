// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"testing"
	"time"
)

func TestAwayRule(t *testing.T) {
	t0 := time.Date(2026, 12, 23, 22, 0, 0, 0, time.UTC)
	away := awaySignals{Away: true}
	var r awayRule
	// at the PC: awake
	if !r.hold(awaySignals{}, t0) {
		t.Fatal("at the PC: hold")
	}
	// away with nothing going on: awake for 10 minutes, then the PC may sleep
	if !r.hold(away, t0) || !r.hold(away, t0.Add(9*time.Minute)) {
		t.Fatal("away under 10 minutes: hold")
	}
	if r.hold(away, t0.Add(awaySleepAfter)) {
		t.Fatal("away and quiet 10 minutes: let it sleep")
	}
	// anything going on keeps it awake while away, and starts the 10 minutes again
	for name, sig := range map[string]awaySignals{
		"agent":  {Away: true, Agents: true},
		"screen": {Away: true, Screen: true},
		"coding": {Away: true, Coding: true},
	} {
		var r awayRule
		r.hold(away, t0)
		if !r.hold(sig, t0.Add(20*time.Minute)) {
			t.Errorf("%s while away: hold", name)
		}
		r.hold(away, t0.Add(21*time.Minute)) // ended: the quiet starts now
		if !r.hold(away, t0.Add(30*time.Minute)) {
			t.Errorf("%s ended 9 minutes ago: hold", name)
		}
		if r.hold(away, t0.Add(31*time.Minute)) {
			t.Errorf("%s ended 10 minutes ago: let it sleep", name)
		}
	}
	// back at the PC: awake again, and the next absence counts from zero
	var b awayRule
	b.hold(away, t0)
	b.hold(awaySignals{}, t0.Add(11*time.Minute))
	if !b.hold(away, t0.Add(12*time.Minute)) {
		t.Fatal("returned and left again: hold")
	}
	// a clock that goes back restarts the count rather than letting it sleep
	var c awayRule
	c.hold(away, t0)
	if !c.hold(away, t0.Add(-time.Hour)) {
		t.Fatal("clock went back: hold")
	}
}
