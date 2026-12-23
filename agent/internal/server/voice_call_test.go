// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
)

// callClock drives the call watch: every 2 s (as callTick) the apps given hold a microphone.
type callClock struct {
	me  *meetEnv
	now time.Time
}

func newCallClock(me *meetEnv) *callClock {
	return &callClock{me: me, now: time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)}
}

// callStarts makes a call start its meeting by itself (Start by itself; Ask is the default: voice_call_ask_test.go).
func callStarts(me *meetEnv) {
	me.cfg.Update(func(cf *config.Config) error { cf.Voice.Meeting.SetAuto(config.MeetAutoStart); return nil })
}

// hold has apps hold the microphone for d (none: nobody does), looked at every 2 s.
func (c *callClock) hold(d time.Duration, apps ...string) {
	for end := c.now.Add(d); c.now.Before(end); {
		c.now = c.now.Add(2 * time.Second)
		c.me.v.callStep(c.now, apps)
	}
}

// A call app holding the microphone for 15 s (looked at every 2 s, never missing) starts a meeting by itself, with
// "Meeting detected" and Cancel on the island and the steady pill; when it let go for 30 s the meeting ends by itself.
// Shorter holds and holds with breaks (a burst of dictation) start nothing.
func TestVoiceCallStarts(t *testing.T) {
	me := newMeetEnv(t, nil)
	callStarts(me)
	c := newCallClock(me)
	c.hold(16*time.Second, "Zoom") // seen from 2 s to 16 s: held 14 s
	if me.v.meetOn() {
		t.Fatal("a meeting after 14 s held")
	}
	c.hold(2*time.Second, "Zoom")
	r := me.v.meetNow()
	if r == nil || r.call != "Zoom" {
		t.Fatalf("no meeting after 16 s held: %+v", r)
	}
	card, ok := me.card(callCardID)
	if !ok || card.Title != "Meeting detected" || card.Text != "Orbithread is listening" || !card.Sticky || len(card.Buttons) != 1 ||
		card.Buttons[0].Label != "Cancel" {
		t.Fatalf("card %+v", card)
	}
	if p := me.island(); p == nil || !p.Steady {
		t.Fatalf("pill %+v", p)
	}
	if mv := me.v.meetView(); !mv.On || mv.Call != "Zoom" {
		t.Fatalf("view %+v", mv)
	}
	c.hold(10*time.Minute-20*time.Second, "Zoom") // keeps going (the meeting's own quiet stop is in real time)
	c.hold(2 * time.Second)                       // a moment without: still the call
	c.hold(4*time.Second, "Zoom")
	if !me.v.meetOn() {
		t.Fatal("stopped while the call went on")
	}
	c.hold(28 * time.Second)
	if !me.v.meetOn() {
		t.Fatal("stopped 28 s after the call let go")
	}
	c.hold(2 * time.Second)
	if me.v.meetOn() {
		t.Fatal("still on 30 s after the call let go")
	}
	if card, _ := me.card(voiceCardID); card.Text != "Meeting ended" {
		t.Fatalf("card %+v", card)
	}
	if _, ok := me.card(callCardID); ok || me.island() != nil {
		t.Fatal("the detected card or the pill stayed")
	}
	// bursts: held 8 s, let go 4 s, again and again
	for range 6 {
		c.hold(8*time.Second, "Chrome")
		c.hold(4 * time.Second)
	}
	if me.v.meetOn() {
		t.Fatal("bursts started a meeting")
	}
}

// Who counts: only call apps, never the ignored ones (Wispr Flow holds the microphone all the time) or Orbit itself;
// each app once.
func TestVoiceCallHolders(t *testing.T) {
	users := []audio.MicUser{{PID: 1, Exe: "Wispr Flow.exe"}, {PID: uint32(os.Getpid()), Exe: "chrome.exe"}, {PID: 3, Exe: "Zoom.exe"},
		{PID: 4, Exe: "chrome.exe"}, {PID: 5, Exe: "chrome.exe"}, {PID: 6, Exe: "Orbit.exe"}, {PID: 7, Exe: ""}, {PID: 8, Exe: "obs64.exe"},
		{PID: 9, Exe: "ms-teams.exe"}, {PID: 10, Exe: "TextInputHost.exe"}}
	if got := callHolders(users); !slices.Equal(got, []string{"Zoom", "Chrome", "Teams"}) {
		t.Fatalf("call apps %q", got)
	}
	for _, exe := range []string{"Wispr Flow.exe", "wispr flow.EXE", "Orbit.exe", "notepad.exe", "WisprFlow.exe"} {
		if callApp(exe) != "" {
			t.Errorf("%s is a call app", exe)
		}
	}
	me := newMeetEnv(t, nil)
	callStarts(me)
	c := newCallClock(me)
	c.hold(time.Minute, callHolders([]audio.MicUser{{PID: 1, Exe: "Wispr Flow.exe"}})...)
	if me.v.meetOn() {
		t.Fatal("Wispr Flow started a meeting")
	}
}

// Cancel stops the meeting and drops its transcript, and that call doesn't start one again; once it ended (let go for
// 30 s) the next call does. A meeting stopped any other way during the call doesn't come back either.
func TestVoiceCallCancel(t *testing.T) {
	me := newMeetEnv(t, nil)
	callStarts(me)
	c := newCallClock(me)
	c.hold(18*time.Second, "Teams")
	r := me.v.meetNow()
	if r == nil {
		t.Fatal("no meeting")
	}
	r.mu.Lock()
	r.t.Add("Them", 0, 100, "Can you hear me?")
	r.mu.Unlock()
	me.srv.cardClicked(callCardID, "cancel")
	if me.v.meetOn() || r.t.Lines() != nil {
		t.Fatal("still listening after Cancel")
	}
	if card, _ := me.card(voiceCardID); card.Text != "Stopped listening" {
		t.Fatalf("card %+v", card)
	}
	c.hold(5*time.Minute, "Teams")
	if me.v.meetOn() {
		t.Fatal("started again for the same call")
	}
	c.hold(20 * time.Second)
	c.hold(20*time.Second, "Teams") // a break of 20 s: the same call
	if me.v.meetOn() {
		t.Fatal("started again after a break in the call")
	}
	c.hold(30 * time.Second)
	c.hold(18*time.Second, "Teams")
	if r := me.v.meetNow(); r == nil || r.call != "Teams" {
		t.Fatal("the next call didn't start one")
	}
	// stopped by voice ("Orbit, stop meeting") during the call: it stays off
	me.v.meetStop("")
	c.hold(time.Minute, "Teams")
	if me.v.meetOn() {
		t.Fatal("started again after it was stopped")
	}
	// a dismissed card (not Cancel) leaves the meeting on
	c.hold(30 * time.Second)
	c.hold(18*time.Second, "Teams")
	me.srv.cardClicked(callCardID, "")
	if !me.v.meetOn() {
		t.Fatal("dismissing the card stopped the meeting")
	}
}

// A call during a meeting started by hand starts nothing; when it ends the island asks, and Keep going carries on
// (unanswered it stops: TestMeetCallOver).
func TestVoiceCallManual(t *testing.T) {
	me := newMeetEnv(t, nil)
	callStarts(me)
	c := newCallClock(me)
	if err := me.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	c.hold(time.Minute, "Zoom")
	if r := me.v.meetNow(); r == nil || r.call != "" {
		t.Fatalf("meeting %+v", r)
	}
	if _, ok := me.card(callCardID); ok {
		t.Fatal("a detected card for a meeting started by hand")
	}
	c.hold(time.Minute)
	if card, _ := me.card(meetAskCardID); !me.v.meetOn() || card.Title != "The call ended" || card.Text != "Stop listening?" {
		t.Fatalf("the call's end: on %v, card %+v", me.v.meetOn(), card)
	}
	me.srv.cardClicked(meetAskCardID, "keep")
	// stopped by hand during a call that came while it was on: that call doesn't start one
	c.hold(time.Minute, "Zoom")
	me.v.meetStop("")
	c.hold(time.Minute, "Zoom")
	if me.v.meetOn() {
		t.Fatal("the call started one after the meeting by hand was stopped")
	}
}

// Paused, nothing starts; once Orbit isn't, the call still on starts it. The watch lists who holds the microphone
// only while voice and the setting are on, and asks about the voice microphone too.
func TestVoiceCallSetting(t *testing.T) {
	me := newMeetEnv(t, nil)
	callStarts(me)
	c := newCallClock(me)
	until := time.Now().Add(time.Hour)
	me.cfg.Update(func(cf *config.Config) error { cf.Privacy.PausedUntil = &until; return nil })
	c.hold(time.Minute, "Zoom")
	if me.v.meetOn() {
		t.Fatal("started while Orbithread is paused")
	}
	me.cfg.Update(func(cf *config.Config) error { cf.Privacy.PausedUntil = nil; return nil })
	c.hold(2*time.Second, "Zoom")
	if !me.v.meetOn() {
		t.Fatal("didn't start once Orbithread isn't paused")
	}
	me.v.meetStop("")

	oldTick, oldUsers := callTick, micUsers
	t.Cleanup(func() { callTick, micUsers = oldTick, oldUsers })
	callTick = 5 * time.Millisecond
	var mu sync.Mutex
	var asked [][]string
	micUsers = func(ids ...string) ([]audio.MicUser, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, ids)
		return nil, nil
	}
	polls := func() int { mu.Lock(); defer mu.Unlock(); return len(asked) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	me.cfg.Update(func(cf *config.Config) error { cf.Voice.Meeting.SetAuto(config.MeetAutoOff); return nil })
	go me.v.callLoop(ctx)
	time.Sleep(60 * time.Millisecond)
	if polls() != 0 {
		t.Fatal("listed with the setting off")
	}
	me.cfg.Update(func(cf *config.Config) error {
		cf.Voice.Meeting.Auto, cf.Voice.Enabled = config.MeetAutoStart, false
		return nil
	})
	time.Sleep(60 * time.Millisecond)
	if polls() != 0 {
		t.Fatal("listed with voice off")
	}
	me.cfg.Update(func(cf *config.Config) error { cf.Voice.Enabled = true; return nil })
	meetWait(t, "a look", func() bool { return polls() > 0 })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(asked[0], []string{"mic1"}) {
		t.Fatalf("asked about %q", asked[0])
	}
}

// A Mac's program names (WindowProcess, macOS): the call apps under their macOS executables.
func TestCallAppMac(t *testing.T) {
	for exe, want := range map[string]string{"zoom.us": "Zoom", "Google Chrome": "Chrome", "Microsoft Teams": "Teams",
		"MSTeams": "Teams", "Slack": "Slack", "Microsoft Edge": "Edge", "Brave Browser": "Brave", "firefox": "Firefox"} {
		if got := callApp(exe); got != want {
			t.Errorf("callApp(%q) = %q, want %q", exe, got, want)
		}
	}
}
