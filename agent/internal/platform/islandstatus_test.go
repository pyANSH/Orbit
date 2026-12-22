// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"slices"
	"testing"
	"time"
)

// The status pill's model (islandstatus.go): its time, its words, the mic lit by the island's live-words path, the
// quiet controls it takes out of the open island's list, which side it goes, and a click's peek.

func TestStatusClockAndWords(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0:00", 42 * time.Second: "0:42", 12*time.Minute + 4*time.Second: "12:04",
		time.Hour + 2*time.Minute + 3*time.Second: "1:02:03", -time.Second: "0:00", 1500 * time.Millisecond: "0:01"} {
		if got := statusClock(d); got != want {
			t.Errorf("statusClock(%v) = %q, want %q", d, got, want)
		}
	}
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rec := IslandStatus{ID: "meeting", Icon: "record", Since: now.Add(-(12*time.Minute + 4*time.Second)), Words: "Recording the meeting"}
	if got := statusWords(rec, now); got != "Recording the meeting, 12:04" {
		t.Fatalf("words %q", got)
	}
	if got := statusWords(IslandStatus{Words: "Listening for “Orbit”"}, now); got != "Listening for “Orbit”" {
		t.Fatalf("words without a time %q", got)
	}
	if statusText(IslandStatus{}, now) != "" || statusText(rec, now) != "12:04" {
		t.Fatal("the time after an icon")
	}
	// the next tick: on the next whole second of the oldest time; none without one
	if d := statusNextTick([]IslandStatus{rec, {Since: now.Add(-1500 * time.Millisecond)}}, now); d != 500*time.Millisecond {
		t.Fatalf("next tick %v", d)
	}
	if statusNextTick([]IslandStatus{{Icon: "mic"}}, now) != 0 {
		t.Fatal("an icon without a time ticks")
	}
}

// The digits sit in cells as wide as the widest digit: the pill's width never changes as the seconds go by.
func TestStatusShapeIsSteady(t *testing.T) {
	_, w1 := statusShape("11:11", 9, 4)
	_, w2 := statusShape("10:08", 9, 4)
	cells, w3 := statusShape("1:02:03", 9, 4)
	if w1 != w2 || w1 != 4*9+4 || w3 != 5*9+2*4 || len(cells) != 7 {
		t.Fatalf("widths %d %d %d (%v)", w1, w2, w3, cells)
	}
}

// Whatever goes through the island's live-words path (a voice card in the live colour: commands, dictation, a
// question for Claude) makes the mic lively; one is added when none is on.
func TestStatusWithVoiceCard(t *testing.T) {
	quiet := []IslandStatus{{ID: "voice", Icon: "mic", Words: "Listening for “Orbit”"}}
	live := &IslandCard{ID: "voice", Style: CardStyleVoice, Accent: "live", Text: "Orbit, pause"}
	got := statusWith(quiet, live)
	if len(got) != 1 || !got[0].Live || quiet[0].Live {
		t.Fatalf("the mic hears: %+v (the given list untouched: %+v)", got, quiet)
	}
	got = statusWith(nil, live) // dictating with voice commands' own status off
	if len(got) != 1 || got[0].Icon != "mic" || !got[0].Live {
		t.Fatalf("a mic is added: %+v", got)
	}
	meet := []IslandStatus{{ID: "meeting", Icon: "record"}, {ID: "claude", Icon: "message"}}
	if got := statusWith(meet, live); len(got) != 3 || !got[2].Live { // a recorded meeting: the mic is added after
		t.Fatalf("with a meeting %+v", got)
	}
	for _, c := range []*IslandCard{nil, {ID: "voice", Style: CardStyleVoice, Accent: "bad", Text: "Claude didn't answer"},
		{ID: "x", Accent: "live"}} {
		if got := statusWith(quiet, c); got[0].Live {
			t.Fatalf("%+v lights the mic", c)
		}
	}
}

// The open island no longer lists the quiet controls an icon opens, unless that icon was clicked (then first).
func TestStatusCards(t *testing.T) {
	cards := []IslandCard{{ID: "otp:1", Kind: "otp"}, {ID: "voice-claude", Style: CardStyleAnswer},
		{ID: "voice-meeting-controls", Quiet: true}, {ID: "other-quiet", Quiet: true}}
	list := []IslandStatus{{ID: "meeting", Card: "voice-meeting-controls"}, {ID: "claude", Card: "voice-claude"}}
	ids := func(cs []IslandCard) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return out
	}
	if got := ids(statusCards(cards, list, "")); !slices.Equal(got, []string{"otp:1", "voice-claude", "other-quiet"}) {
		t.Fatalf("listed %q", got)
	}
	if got := ids(statusFirst(statusCards(cards, list, "voice-meeting-controls"), "voice-meeting-controls", statusHad(cards))); !slices.Equal(got,
		[]string{"voice-meeting-controls", "otp:1", "voice-claude", "other-quiet"}) {
		t.Fatalf("clicked: %q", got)
	}
	if got := ids(statusCards(cards, nil, "")); len(got) != 4 { // nothing on (or the switch off): today's list
		t.Fatalf("without a status %q", got)
	}
	if got := ids(statusFirst(cards, "", nil)); !slices.Equal(got, ids(cards)) {
		t.Fatal("nothing clicked reorders")
	}
}

// Change on the recording's controls: the question it asks is in front of the controls (the island shows only the first
// card), also when it's asked again; answered, the controls are back in front.
func TestStatusQuestionBeforeControls(t *testing.T) {
	const ctl = "voice-meeting-controls"
	at := time.Date(2026, 12, 22, 23, 41, 0, 0, time.UTC)
	other, controls := IslandCard{ID: "job"}, IslandCard{ID: ctl, Quiet: true}
	ask := IslandCard{ID: "voice-record-shots", Title: "Which window?", Sticky: true, Until: at}
	first := func(had []string, cards ...IslandCard) string { return statusFirst(cards, ctl, had)[0].ID }
	had := statusHad([]IslandCard{other, controls})
	if got := first(had, other, controls); got != ctl {
		t.Fatalf("clicked: %s first", got)
	}
	if got := first(had, other, IslandCard{ID: "news", Until: at}, controls); got != ctl {
		t.Fatalf("news: %s first", got)
	}
	if got := first(had, other, ask, controls); got != ask.ID {
		t.Fatalf("asked: %s first", got)
	}
	if got := first(had, other, controls); got != ctl {
		t.Fatalf("answered: %s first", got)
	}
	had = statusHad([]IslandCard{ask, controls}) // the icon clicked while the question waits: the controls
	if got := first(had, ask, controls); got != ctl {
		t.Fatalf("clicked again: %s first", got)
	}
	ask.Until = at.Add(5 * time.Second)
	if got := first(had, ask, controls); got != ask.ID {
		t.Fatalf("asked again: %s first", got)
	}
}

// Right of the island unless that edge is too near and the left one isn't (the shortcuts' rule, mirrored).
func TestStatusSide(t *testing.T) {
	for _, c := range []struct {
		l, r, need int32
		want       bool
	}{{800, 1200, 200, true}, {1500, 1880, 100, false}, {1500, 1880, 40, true}, {10, 1900, 200, true}} {
		if got := statusRight(c.l, c.r, c.need, 0, 1920); got != c.want {
			t.Errorf("statusRight(%d, %d, %d) = %v", c.l, c.r, c.need, got)
		}
	}
}

// A click on an icon while tucked away opens the island with its controls for a moment; the mouse coming and going
// ends that like a card's peek.
func TestStatusPeek(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var m mediaMachine
	m.setPrefs(DefaultIslandPrefs)
	if m.phase(t0) != phaseBar {
		t.Fatal("tucked away")
	}
	m.peekStatus(t0)
	if m.phase(t0.Add(time.Second)) != phaseExpanded || m.next(t0) != statusPeekFor {
		t.Fatalf("the click opens it: %d, next %v", m.phase(t0.Add(time.Second)), m.next(t0))
	}
	if m.phase(t0.Add(statusPeekFor)) != phaseBar {
		t.Fatal("… for a moment")
	}
	m.peekStatus(t0)
	m.pointer(t0.Add(time.Second), true)
	m.pointer(t0.Add(2*time.Second), false)
	if m.phase(t0.Add(2*time.Second+m.leaveFor())) != phaseBar {
		t.Fatal("hovered and left: it folds like a card")
	}
	m.setQuiet(true)
	m.peekStatus(t0.Add(time.Minute))
	if m.phase(t0.Add(time.Minute+time.Second)) != phaseHidden {
		t.Fatal("over a full-screen app nothing opens")
	}
}

// The island turned off (or snoozed) with the mouse on it: nothing shows, so no mouse is on it any more — an answer
// that waits for the mouse to leave would otherwise wait for good.
func TestIslandOffDropsTheHover(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var m mediaMachine
	m.setPrefs(DefaultIslandPrefs)
	m.pointer(t0, true)
	if !IslandPointerOn() {
		t.Fatal("the mouse is on it")
	}
	off := DefaultIslandPrefs
	off.On = false
	m.setPrefs(off)
	if IslandPointerOn() || m.hover {
		t.Fatal("the island is off and the mouse still counts as on it")
	}
	m.setPrefs(DefaultIslandPrefs)
	m.pointer(t0.Add(time.Second), true) // back on: the mouse counts again
	if !IslandPointerOn() {
		t.Fatal("on again")
	}
	m.pointer(t0.Add(2*time.Second), false)
}

// The pill shows only with the switch and the bar on, where the island can draw it.
func TestStatusBeside(t *testing.T) {
	old := IslandStatusSupported
	defer func() { IslandStatusSupported = old }()
	IslandStatusSupported = true
	p := DefaultIslandPrefs
	if !statusBeside(p) {
		t.Fatal("on by default")
	}
	p.FloatSt = false
	if statusBeside(p) {
		t.Fatal("the switch off: today's layout")
	}
	p.FloatSt, p.Bar = true, false
	if statusBeside(p) {
		t.Fatal("the Hidden rest (bar off): today's layout")
	}
	IslandStatusSupported = false
	if statusBeside(DefaultIslandPrefs) {
		t.Fatal("where the island can't draw it")
	}
}
