// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

func TestShelfRecordStartForMeeting(t *testing.T) {
	re := newRecEnv(t)
	if err := re.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	run := re.v.meetNow()
	seen := re.v.listenNow()
	for _, id := range []string{recCardID, meetCtlCardID} {
		if card, ok := re.card(id); !ok || card.MeetingSince != run.start {
			t.Fatalf("%s does not identify its meeting", id)
		}
	}
	re.srv.HideCard(recCardID) // the question expired, leaving Start recording on the controls
	stale := seen
	stale.MeetingSince = stale.MeetingSince.Add(-time.Second)
	re.srv.islandListenFor(stale, platform.ListenRecordStart)
	unasked := seen
	unasked.Asking = false
	re.srv.islandListenFor(unasked, platform.ListenRecordStart)
	if run.rec.now() != recAsking || len(re.meetings(t)) != 0 {
		t.Fatal("stale controls approved recording")
	}
	re.srv.islandListenFor(seen, platform.ListenRecordStart)
	notice, ok := re.card(recCardID)
	if !ok || !run.rec.recording() || slices.Contains(buttons(notice), "start") {
		t.Fatal("the current meeting did not start recording")
	}
	re.srv.islandListenFor(seen, platform.ListenRecordStart)
	if c, ok := re.card(recCardID); !ok || !c.Until.Equal(notice.Until) || !run.rec.recording() {
		t.Fatal("a delayed second approval changed the recording or its notice")
	}
	re.v.recSkip(run)
	re.srv.islandListenFor(seen, platform.ListenRecordStart)
	if run.rec.now() != recSkipped || len(re.meetings(t)) != 0 {
		t.Fatal("a stale approval restarted a skipped recording")
	}
}

func TestShelfRecordingSession(t *testing.T) {
	re := newRecEnv(t)
	old := islandListenSet
	t.Cleanup(func() { islandListenSet = old })
	var live platform.IslandListen
	islandListenSet = func(l platform.IslandListen) { live = l }
	idle := platform.IslandListen{CanRecord: true}
	re.srv.islandListenFor(idle, platform.ListenRecord)
	r := re.v.meetNow()
	if r == nil || !live.Meeting || !live.Asking || live.Rec || live.MeetingSince != r.start {
		t.Fatalf("record did not ask for consent: %+v", live)
	}
	re.srv.islandListenFor(idle, platform.ListenRecord)
	if re.v.meetNow() != r || !live.Asking || re.meetings(t) != nil {
		t.Fatal("a delayed start ended the meeting or accepted recording")
	}
	stale := live
	stale.MeetingSince = stale.MeetingSince.Add(-time.Second)
	re.srv.islandListenFor(stale, platform.ListenPause)
	re.srv.islandListenFor(stale, platform.ListenStop)
	if r.held() || re.v.meetNow() != r {
		t.Fatal("an earlier meeting's buttons affected this one")
	}
	re.srv.islandListenFor(live, platform.ListenPause)
	if !live.Paused || !live.Asking {
		t.Fatalf("paused meeting: %+v", live)
	}
	re.srv.islandListenFor(live, platform.ListenResume)
	if live.Paused || !live.Asking {
		t.Fatalf("resumed meeting: %+v", live)
	}
	re.srv.islandListenFor(live, platform.ListenStop)
	if live.Meeting || re.v.meetOn() || re.meetings(t) != nil {
		t.Fatal("ending an unapproved recording left a meeting or saved files")
	}
}

func TestShelfDictationSession(t *testing.T) {
	r := newDictRig(t)
	old := islandListenSet
	t.Cleanup(func() { islandListenSet = old })
	islandListenSet = func(platform.IslandListen) {}
	idle := r.v.listenNow()
	if !idle.CanDictate || idle.CanRecord || idle.Dict {
		t.Fatalf("setup: %+v", idle)
	}
	r.e.srv.islandListenFor(idle, platform.ListenDictate)
	r.opened()
	live := r.v.listenNow()
	if !live.Dict || live.DictSince.IsZero() {
		t.Fatalf("not listening: %+v", live)
	}
	r.e.srv.islandListenFor(idle, platform.ListenDictate)
	stale := live
	stale.DictSince = stale.DictSince.Add(-time.Second)
	r.e.srv.islandListenFor(stale, platform.DictActCancel)
	r.e.srv.islandListenFor(stale, platform.ListenDictate)
	if !r.v.listenNow().Dict {
		t.Fatal("an old click stopped the active dictation")
	}
	r.speak(1, 1.5)
	r.e.srv.islandListenFor(live, platform.DictActCancel)
	r.done()
	if r.v.listenNow().Dict || r.text() != "" {
		t.Fatal("cancel left a mic active or typed text")
	}
	r.e.srv.islandListenFor(live, platform.ListenDictate)
	if r.v.listenNow().Dict {
		t.Fatal("a late finish started another dictation")
	}
}

func TestShelfVoiceSetup(t *testing.T) {
	e := newEnv(t, nil)
	for _, c := range []struct{ act, want string }{
		{platform.ListenDictate, "settings:voice-dictate"},
		{platform.ListenRecord, "settings:voice"},
	} {
		e.srv.showIslandListenSetup(c.act)
		if e.srv.intent.open != c.want {
			t.Fatalf("setup for %s: %q", c.act, e.srv.intent.open)
		}
	}
	e.cfg.Update(func(c *config.Config) error { c.FeaturesOff = []string{"meetings"}; return nil })
	e.srv.showIslandListenSetup(platform.ListenRecord)
	if e.srv.intent.open != "settings:feature-meetings" {
		t.Fatalf("meetings off: %q", e.srv.intent.open)
	}
}

// The meeting shortcut: a press starts listening, the next ends the meeting; each says so on the island; the
// listening pill is the green mic, never the red record sign.
func TestMeetingHotkey(t *testing.T) {
	me := newMeetEnv(t, nil)
	me.srv.MeetingHotkey()
	if !me.v.meetOn() {
		t.Fatal("the shortcut didn't start the meeting")
	}
	if c, ok := me.card(voiceCardID); !ok || c.Text != meetKeyStarted || c.Accent != "live" {
		t.Fatalf("card %+v", c)
	}
	if p := me.island(); p != meetPill || p.Accent == "bad" || p.Icon == "record" || recPill.Accent != "bad" || recPill.Icon != "record" {
		t.Fatalf("pill %+v", p)
	}
	me.srv.MeetingHotkey()
	if me.v.meetOn() {
		t.Fatal("the second press didn't end it")
	}
	if c, ok := me.card(voiceCardID); !ok || c.Text != meetKeyEnded {
		t.Fatalf("card %+v", c)
	}
	me.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = false; return nil })
	me.srv.MeetingHotkey()
	if c, ok := me.card(voiceCardID); me.v.meetOn() || !ok || c.Accent != "bad" || c.Text != "Turn on voice commands first" {
		t.Fatalf("voice off: on %v, card %+v", me.v.meetOn(), c)
	}
}

// The recording shortcut with Ask before recording on (the default) and Record meetings off: a press starts a
// recorded meeting that asks first (nothing on disk), the next is Start recording, the next ends the meeting with
// the recording saved. It never skips.
func TestRecordHotkeyAsks(t *testing.T) {
	re := newRecEnv(t)
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.Record = false; return nil })
	re.srv.RecordHotkey()
	r := re.v.meetNow()
	if r == nil || r.rec == nil || r.rec.now() != recAsking || re.meetings(t) != nil || re.island() != meetPill {
		t.Fatalf("first press: %+v, %q, pill %+v", r, re.meetings(t), re.island())
	}
	if c, ok := re.card(recCardID); !ok || !slices.Contains(buttons(c), "start") {
		t.Fatalf("no consent card: %+v", c)
	}
	re.srv.RecordHotkey()
	if !r.rec.recording() || len(re.meetings(t)) != 1 || re.island() != recPill {
		t.Fatalf("second press: state %d, %q, pill %+v", r.rec.now(), re.meetings(t), re.island())
	}
	if c, ok := re.card(recCardID); !ok || slices.Contains(buttons(c), "start") || c.Title != "Recording this meeting" || c.Icon != "record" {
		t.Fatalf("card after Start %+v", c)
	}
	meetSpeak(r, 1, 0.5)
	re.srv.RecordHotkey()
	if re.v.meetOn() || r.rec.now() != recEnded {
		t.Fatalf("third press: on %v, state %d", re.v.meetOn(), r.rec.now())
	}
	if c, ok := re.card(voiceCardID); !ok || c.Text != recKeySaved {
		t.Fatalf("card %+v", c)
	}
	list := re.meetings(t)
	if len(list) != 1 {
		t.Fatalf("recordings %q", list)
	}
	if _, err := os.Stat(re.srv.vaultDir() + "/" + recMeetings + "/" + list[0] + "/" + recMeFile); err != nil {
		t.Fatalf("the recording wasn't kept: %v", err)
	}
}

// With Ask before recording off a press records at once; a meeting started without recording can't be recorded
// later, and a skipped one stays skipped: the island says why.
func TestRecordHotkeyNoAsk(t *testing.T) {
	re := newRecEnv(t)
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.AskOff = true; return nil })
	re.srv.RecordHotkey()
	r := re.v.meetNow()
	if r == nil || !r.rec.recording() || re.island() != recPill {
		t.Fatalf("not recording: %+v", r)
	}
	re.v.recSkip(r)
	if err := re.v.recToggle(); err != errRecOver || !re.v.meetOn() {
		t.Fatalf("after Skip: %v, on %v", err, re.v.meetOn())
	}
	if c, _ := re.card(voiceCardID); c.Text != errRecOver.Error() || c.Accent != "bad" {
		t.Fatalf("card %+v", c)
	}
	re.v.meetStop("")
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.Record = false; return nil })
	re.srv.MeetingHotkey()
	if err := re.v.recToggle(); err != errRecNotNow || !strings.Contains(err.Error(), "End it") {
		t.Fatalf("a meeting without recording: %v", err)
	}
}

func TestMeetingToggleEndpoint(t *testing.T) {
	re := newRecEnv(t)
	if w := re.req("POST", "/api/voice/meeting/toggle", tsPeer, testKey, `{}`); w.Code != 403 {
		t.Fatalf("from another device: %d", w.Code)
	}
	if w := re.req("POST", "/api/voice/meeting/toggle", local, testKey, `{}`); w.Code != 200 || !re.v.meetOn() {
		t.Fatalf("listen: %d %s", w.Code, w.Body)
	}
	if w := re.req("POST", "/api/voice/meeting/toggle", local, testKey, `{"record":true}`); w.Code != 200 || !re.v.meetNow().rec.recording() {
		t.Fatalf("record: %d %s", w.Code, w.Body)
	}
	re.v.recSkip(re.v.meetNow())
	if w := re.req("POST", "/api/voice/meeting/toggle", local, testKey, `{"record":true}`); w.Code != 409 || !strings.Contains(w.Body.String(), "skipped") {
		t.Fatalf("skipped: %d %s", w.Code, w.Body)
	}
}
