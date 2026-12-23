// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/voice"
)

// askEnv is a meeting env whose calls are offered (Ask, the default), with Alt+Space as the hotkey on the call
// clock.
func askEnv(t *testing.T) (*meetEnv, *callClock) {
	me := newMeetEnv(t, nil)
	me.srv.opt.Shell = &hotkeyShell{}
	c := newCallClock(me)
	hotkeyNow = func() time.Time { return c.now }
	return me, c
}

// offered: "Meeting detected" offers the call with text, and no meeting is on.
func offered(t *testing.T, me *meetEnv, text string) {
	t.Helper()
	card, ok := me.card(callCardID)
	if !ok || card.Title != "Meeting detected" || card.Text != text || !card.Sticky || len(card.Buttons) != 2 ||
		card.Buttons[0].Label != "Not now" || card.Buttons[1].Label != "Start" || !card.Buttons[1].Primary {
		t.Fatalf("card %+v", card)
	}
	if me.v.meetOn() || me.island() != nil {
		t.Fatal("listening before it was accepted")
	}
}

// Ask: a call is offered, not started; one press of the hotkey starts its meeting as "Orbit, start meeting" does
// (the steady pill, "Meeting: listening"), a second within 2 s opens the launcher and the meeting goes on; it ends by
// itself when the call lets go, and the call isn't offered again meanwhile.
func TestVoiceCallAskHotkey(t *testing.T) {
	me, c := askEnv(t)
	c.hold(16*time.Second, "Zoom")
	if _, ok := me.card(callCardID); ok || me.v.meetOn() {
		t.Fatal("offered after 14 s held")
	}
	c.hold(2*time.Second, "Zoom")
	offered(t, me, "Press Alt+Space to listen")
	c.hold(10*time.Second, "Zoom") // still in time
	if me.captures() != 0 {
		t.Fatal("the PC's sound was captured before it was accepted")
	}
	if !me.srv.LauncherHotkey() {
		t.Fatal("the hotkey opened the launcher instead of starting the meeting")
	}
	r := me.v.meetNow()
	if r == nil || r.call != "Zoom" {
		t.Fatalf("meeting %+v", r)
	}
	if _, ok := me.card(callCardID); ok {
		t.Fatal("the offer stayed")
	}
	if card, _ := me.card(voiceCardID); card.Text != "Meeting: listening" {
		t.Fatalf("card %+v", card)
	}
	if p := me.island(); p == nil || !p.Steady {
		t.Fatalf("pill %+v", p)
	}
	c.now = c.now.Add(1500 * time.Millisecond)
	if me.srv.LauncherHotkey() {
		t.Fatal("a second press within 2 s didn't open the launcher")
	}
	if me.v.meetNow() != r {
		t.Fatal("the second press stopped the meeting")
	}
	c.hold(5*time.Minute, "Zoom")
	if me.v.meetNow() != r {
		t.Fatal("the meeting changed during the call")
	}
	if _, ok := me.card(callCardID); ok {
		t.Fatal("offered again during the call")
	}
	c.hold(30 * time.Second)
	if me.v.meetOn() {
		t.Fatal("still on 30 s after the call let go")
	}
	if card, _ := me.card(voiceCardID); card.Text != "Meeting ended" {
		t.Fatalf("card %+v", card)
	}
	// the next call is offered again
	c.hold(18*time.Second, "Teams")
	offered(t, me, "Press Alt+Space to listen")
}

// Start on the card does the same; "Orbit, stop meeting" stops it and the call isn't offered again. Recorded, the
// card says so and the consent card asks as for any meeting.
func TestVoiceCallAskButton(t *testing.T) {
	me, c := askEnv(t)
	me.cfg.Update(func(cf *config.Config) error { cf.Voice.Meeting.Record = true; return nil })
	c.hold(18*time.Second, "Teams")
	offered(t, me, "Press Alt+Space to record")
	me.srv.cardClicked(callCardID, "start")
	meetWait(t, "the meeting", func() bool { r := me.v.meetNow(); return r != nil && r.call == "Teams" })
	if card, ok := me.card(recCardID); !ok || card.Title != "Record this meeting?" || me.v.meetView().Recording != "asking" {
		t.Fatalf("consent card %+v (%v)", card, ok)
	}
	if text, err := me.srv.voiceRun(voice.MeetingOff); err != nil || text != "Meeting ended" || me.v.meetOn() {
		t.Fatalf("stop meeting: %q %v", text, err)
	}
	c.hold(2*time.Minute, "Teams")
	if _, ok := me.card(callCardID); ok || me.v.meetOn() {
		t.Fatal("offered again after it was stopped")
	}
	if me.srv.LauncherHotkey() {
		t.Fatal("the hotkey didn't open the launcher")
	}
}

// Not now, or dismissing the card, lets the call go: nothing is listened to, the hotkey opens the launcher, and that
// call isn't offered again until the microphone was let go.
func TestVoiceCallAskDeclined(t *testing.T) {
	for _, b := range []string{"later", ""} {
		t.Run(b, func(t *testing.T) { askDeclined(t, b) })
	}
}

func askDeclined(t *testing.T, b string) {
	me, c := askEnv(t)
	c.hold(18*time.Second, "Zoom")
	offered(t, me, "Press Alt+Space to listen")
	me.srv.cardClicked(callCardID, b)
	if me.srv.LauncherHotkey() {
		t.Fatalf("%q: the hotkey didn't open the launcher", b)
	}
	c.hold(5*time.Minute, "Zoom")
	if _, ok := me.card(callCardID); ok || me.v.meetOn() || me.captures() != 0 {
		t.Fatalf("%q: offered or listened to again", b)
	}
	c.hold(20 * time.Second)
	c.hold(20*time.Second, "Zoom") // a break of 20 s: the same call
	if _, ok := me.card(callCardID); ok {
		t.Fatalf("%q: offered again after a break in the call", b)
	}
	c.hold(30 * time.Second)
	c.hold(18*time.Second, "Zoom")
	offered(t, me, "Press Alt+Space to listen")
}

// After 15 s the offer goes: the card closes, nothing was listened to, the hotkey is the launcher's again (also in
// the moment before the watch looks next), and the call isn't offered again.
func TestVoiceCallAskTimedOut(t *testing.T) {
	me, c := askEnv(t)
	c.hold(18*time.Second, "Zoom")
	offered(t, me, "Press Alt+Space to listen")
	asked := c.now
	c.hold(14*time.Second, "Zoom")
	offered(t, me, "Press Alt+Space to listen")
	c.now = asked.Add(callAskFor)
	if me.srv.LauncherHotkey() {
		t.Fatal("the hotkey started a meeting after 15 s")
	}
	me.srv.cardClicked(callCardID, "start") // too late as well
	c.hold(2*time.Second, "Zoom")
	time.Sleep(20 * time.Millisecond) // a Start that went through would be starting now
	if _, ok := me.card(callCardID); ok || me.v.meetOn() || me.captures() != 0 {
		t.Fatal("the offer stayed or something was listened to")
	}
	c.hold(5*time.Minute, "Zoom")
	if _, ok := me.card(callCardID); ok || me.v.meetOn() {
		t.Fatal("offered again for the same call")
	}
	c.now = c.now.Add(3 * time.Second)
	if me.srv.LauncherHotkey() {
		t.Fatal("the hotkey isn't the launcher's again")
	}
}

// With the hotkey's setting off, or no hotkey, the card has no key to name and the hotkey stays the launcher's; Start
// still works. Paused, or a meeting started by hand meanwhile, takes the offer away.
func TestVoiceCallAskNoHotkey(t *testing.T) {
	t.Run("setting off", askHotkeyOff)
	t.Run("by hand", askByHand)
	t.Run("paused", askPaused)
}

func askHotkeyOff(t *testing.T) {
	me, c := askEnv(t)
	me.cfg.Update(func(cf *config.Config) error { cf.Voice.Meeting.HotkeyOff = true; return nil })
	c.hold(18*time.Second, "Zoom")
	offered(t, me, "Orbithread can listen to it")
	if me.srv.LauncherHotkey() {
		t.Fatal("the hotkey started it with its setting off")
	}
	me.srv.cardClicked(callCardID, "start")
	meetWait(t, "the meeting", func() bool { return me.v.meetOn() })
	me.v.meetStop("")
}

func askByHand(t *testing.T) {
	me, c := askEnv(t)
	me.srv.opt.Shell = nil // no hotkey registered
	c.hold(18*time.Second, "Zoom")
	offered(t, me, "Orbithread can listen to it")
	if err := me.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	c.hold(2*time.Second, "Zoom")
	if _, ok := me.card(callCardID); ok {
		t.Fatal("the offer stayed with a meeting on")
	}
	me.srv.opt.Shell = &hotkeyShell{}
	if !me.srv.LauncherHotkey() || me.v.meetNow().call != "" { // it answers in the meeting by hand
		t.Fatal("the hotkey didn't answer in the meeting by hand")
	}
}

func askPaused(t *testing.T) {
	me, c := askEnv(t)
	c.hold(18*time.Second, "Zoom")
	until := time.Now().Add(time.Hour)
	me.cfg.Update(func(cf *config.Config) error { cf.Privacy.PausedUntil = &until; return nil })
	c.hold(2*time.Second, "Zoom")
	if _, ok := me.card(callCardID); ok || me.srv.LauncherHotkey() {
		t.Fatal("the offer stayed while paused")
	}
}

// Settings: a config with the older switch on reads as Ask (off stays off); the choice through PUT autoMode, the
// older auto (false: off; true: Ask unless one is chosen) still works; anything else is refused. Off offers nothing.
func TestVoiceCallAskSettings(t *testing.T) {
	me, c := askEnv(t)
	if mv := me.v.meetView(); !mv.Auto || mv.AutoMode != config.MeetAutoAsk {
		t.Fatalf("default %+v", mv)
	}
	me.cfg.Update(func(cf *config.Config) error { cf.Voice.Meeting.AutoOff = true; return nil }) // the older switch off
	if mv := me.v.meetView(); mv.Auto || mv.AutoMode != config.MeetAutoOff {
		t.Fatalf("older off %+v", mv)
	}
	me.cfg.Update(func(cf *config.Config) error { cf.Voice.Enabled = false; return nil }) // PUT turns voice on only on Windows
	put := func(body string) (int, config.VoiceMeeting) {
		w := me.req("PUT", "/api/voice", local, testKey, body)
		if w.Code == 200 && !strings.Contains(w.Body.String(), `"autoMode":"`+me.cfg.Get().Voice.Meeting.AutoMode()+`"`) {
			t.Fatalf("PUT %s: %s", body, w.Body)
		}
		return w.Code, me.cfg.Get().Voice.Meeting
	}
	if code, m := put(`{"meeting":{"auto":true}}`); code != 200 || m.AutoMode() != config.MeetAutoAsk || m.AutoOff {
		t.Fatalf("auto on: %d %+v", code, m)
	}
	if code, m := put(`{"meeting":{"autoMode":"start"}}`); code != 200 || m.AutoMode() != config.MeetAutoStart || m.AutoOff {
		t.Fatalf("start: %d %+v", code, m)
	}
	if code, m := put(`{"meeting":{"auto":true}}`); code != 200 || m.AutoMode() != config.MeetAutoStart {
		t.Fatalf("auto on kept start: %d %+v", code, m)
	}
	if code, m := put(`{"meeting":{"auto":false}}`); code != 200 || m.AutoMode() != config.MeetAutoOff || !m.AutoOff {
		t.Fatalf("auto off: %d %+v", code, m)
	}
	if code, m := put(`{"meeting":{"autoMode":"loud"}}`); code != 400 || m.AutoMode() != config.MeetAutoOff {
		t.Fatalf("bad: %d %+v", code, m)
	}
	me.cfg.Update(func(cf *config.Config) error { cf.Voice.Enabled = true; return nil })
	c.hold(time.Minute, "Zoom")
	if _, ok := me.card(callCardID); ok || me.v.meetOn() {
		t.Fatal("offered with the setting off")
	}
}
