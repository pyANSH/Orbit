// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"testing"
	"time"
)

// While Orbit is off (PROTOCOL 48.2) an agent's message is kept and the answer says so, not "muted".
func TestQuietAnswerWhileOrbitIsOff(t *testing.T) {
	var q quietAnswer
	if err := json.Unmarshal([]byte(`{"ok":true,"quiet":true,"off":true}`), &q); err != nil {
		t.Fatal(err)
	}
	want := "Orbithread is off on the user's PC until they turn it on: stored in the inbox, the user will see it then."
	if got := q.line(inInbox); got != want {
		t.Errorf("line %q, want %q", got, want)
	}
	var muted quietAnswer
	json.Unmarshal([]byte(`{"ok":true,"quiet":true}`), &muted)
	if got := muted.why(); got != "The user muted this agent in Orbithread" {
		t.Errorf("muted: %q", got)
	}
}

// A hushed answer says the true reason: quiet hours, a pause, gaming mode or a game (from Orbit's "reason").
func TestQuietAnswerReason(t *testing.T) {
	until := time.Now().Add(time.Hour)
	at := until.Local().Format("15:04")
	for reason, want := range map[string]string{
		"":       "Quiet hours until " + at,
		"quiet":  "Quiet hours until " + at,
		"paused": "Agents are paused until " + at,
		"gaming": "Gaming mode is on until " + at,
		"game":   "The user is playing a game",
	} {
		if got := (quietAnswer{Quiet: true, Until: until, Reason: reason}).why(); got != want {
			t.Errorf("%q: %q, want %q", reason, got, want)
		}
	}
}
