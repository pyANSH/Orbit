// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// recNow starts a recorded meeting that doesn't ask first.
func recNow(t *testing.T, re *recEnv) *meetRun {
	t.Helper()
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.AskOff = true; return nil })
	if err := re.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	r := re.v.meetNow()
	if r.rec.now() != recOn {
		t.Fatal("not recording")
	}
	return r
}

func shortSilence(t *testing.T, d time.Duration) {
	old := meetNoSound
	t.Cleanup(func() { meetNoSound = old })
	meetNoSound = int(d.Seconds() * voice.Rate)
}

// No sound for a while while recording: asked once; kept going it isn't asked again until sound came back and went;
// sound takes the question away; Stop saves the recording.
func TestMeetNoSound(t *testing.T) {
	re := newRecEnv(t)
	shortSilence(t, 1200*time.Millisecond)
	r := recNow(t, re)
	up := func() bool { _, ok := re.card(meetAskCardID); return ok }
	meetWait(t, "the question", up)
	c, _ := re.card(meetAskCardID)
	if c.Title != "No sound received" || c.Text != "Stop the recording?" || !c.Sticky || !slices.Equal(buttons(c), []string{"keep", "stop"}) {
		t.Fatalf("card %+v", c)
	}
	re.srv.cardClicked(meetAskCardID, "keep")
	time.Sleep(1500 * time.Millisecond)
	if up() || re.v.meetNow() != r {
		t.Fatal("asked again, or stopped, after Keep going")
	}
	meetSpeak(r, 0.1, 0.05) // sound, then none again
	meetWait(t, "the question again", up)
	meetSpeak(r, 0.1, 0.05)
	meetWait(t, "the question gone with sound", func() bool { return !up() })
	meetWait(t, "the question a third time", up)
	re.srv.cardClicked(meetAskCardID, "stop")
	if re.v.meetOn() || up() || len(re.meetings(t)) != 1 {
		t.Fatalf("after Stop: on %v, card %v, saved %v", re.v.meetOn(), up(), re.meetings(t))
	}
	if c, _ := re.card(voiceCardID); c.Text != recKeySaved {
		t.Fatalf("card %+v", c)
	}
}

// Not asked while paused, nor for a meeting that isn't recorded.
func TestMeetNoSoundNot(t *testing.T) {
	re := newRecEnv(t)
	shortSilence(t, 150*time.Millisecond)
	recNow(t, re)
	re.v.meetHold(true)
	time.Sleep(400 * time.Millisecond)
	if _, ok := re.card(meetAskCardID); ok {
		t.Fatal("asked while paused")
	}
	re.v.meetStop("")
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.Record = false; return nil })
	re.v.meetStart()
	time.Sleep(400 * time.Millisecond)
	if _, ok := re.card(meetAskCardID); ok {
		t.Fatal("asked for a meeting that isn't recorded")
	}
}

// A recording started by hand follows the call seen during it: over, it asks and then stops and saves; the call back
// (its link opened again) takes the question away and the same recording goes on; Keep going lets go of the call.
func TestMeetCallOver(t *testing.T) {
	re := newRecEnv(t)
	r := recNow(t, re)
	c := newCallClock(re.meetEnv)
	c.hold(time.Minute) // no call: nothing
	c.hold(30*time.Second, "Chrome")
	c.hold(28 * time.Second) // moved to another tab: still the call
	c.hold(4*time.Second, "Chrome")
	if _, ok := re.card(meetAskCardID); ok {
		t.Fatal("asked while the call goes on")
	}
	c.hold(32 * time.Second)
	card, ok := re.card(meetAskCardID)
	if !ok || card.Title != "The call ended" || card.Text != "Stop the recording?" {
		t.Fatalf("card %+v", card)
	}
	c.hold(20*time.Second, "Chrome") // its link opened again
	if _, ok := re.card(meetAskCardID); ok || re.v.meetNow() != r {
		t.Fatal("the call is back: still asking, or another meeting")
	}
	c.hold(32 * time.Second)
	re.srv.cardClicked(meetAskCardID, "keep")
	c.hold(5 * time.Minute)
	if re.v.meetNow() != r {
		t.Fatal("stopped after Keep going")
	}
	c.hold(30*time.Second, "Zoom") // the next call is followed again; unanswered, it stops and is saved
	c.hold(32 * time.Second)
	if !re.v.meetOn() {
		t.Fatal("stopped before the question's time")
	}
	c.hold(callOverFor)
	if re.v.meetOn() || len(re.meetings(t)) != 1 {
		t.Fatalf("still on, or not saved: %v", re.meetings(t))
	}
}

// The computer slept (a jump of the wall clock): the time away is left out like a pause, with a line saying so, the
// PC's sound is captured again, and without a call the island asks.
func TestMeetSleep(t *testing.T) {
	re := newRecEnv(t)
	oldWall := wallNow
	t.Cleanup(func() { re.v.meetStop("test over"); wallNow = oldWall })
	var skew time.Duration
	wallNow = func() time.Time { re.mu.Lock(); defer re.mu.Unlock(); return time.Now().Round(0).Add(skew) }
	r := recNow(t, re)
	meetSpeak(r, 0.1, 0.05)
	n := re.captures()
	re.set(func() { skew = 12 * time.Minute })
	meetWait(t, "the question", func() bool { _, ok := re.card(meetAskCardID); return ok })
	if c, _ := re.card(meetAskCardID); c.Title != "This computer was asleep" || c.Text != "Stop the recording?" {
		t.Fatalf("card %+v", c)
	}
	if re.captures() != n+1 {
		t.Fatalf("captures %d, then %d", n, re.captures())
	}
	r.mu.Lock()
	lines := r.t.Lines()
	r.mu.Unlock()
	if len(lines) != 1 || lines[0].Text != "The computer slept for 12 min: nothing was heard or recorded" {
		t.Fatalf("lines %+v", lines)
	}
	re.srv.cardClicked(meetAskCardID, "keep")
	if re.v.meetNow() != r {
		t.Fatal("stopped")
	}
}

// A call has callEnd after a sleep to take the microphone again; the look before it was long ago.
func TestCallSleep(t *testing.T) {
	var w callWatch
	now := time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)
	for range 12 {
		now = now.Add(2 * time.Second)
		w.see(now, []string{"Zoom"})
	}
	now = now.Add(3 * time.Hour)
	w.see(now, nil)
	if w.inCall() != "Zoom" {
		t.Fatal("the call is over right after a sleep")
	}
	for range 15 {
		now = now.Add(2 * time.Second)
		w.see(now, nil)
	}
	if w.inCall() != "" {
		t.Fatal("the call never ends after a sleep")
	}
}

// The PC's sound that went away is captured again.
func TestMeetSoundBack(t *testing.T) {
	re := newRecEnv(t)
	old := meetRetry
	t.Cleanup(func() { re.v.meetStop("test over"); meetRetry = old })
	meetRetry = 50 * time.Millisecond
	re.set(func() { re.soundErr = errors.New("no device") })
	recNow(t, re)
	meetWait(t, "tries", func() bool { return re.captures() > 2 })
	re.set(func() { re.soundErr = nil })
	meetWait(t, "the PC's sound", func() bool { return re.v.meetView().Sound })
}

// The controls say which window is pictured, with a preview and Change; Change works while recording.
func TestShotPick(t *testing.T) {
	re := newRecEnv(t)
	oldP, oldM, oldS, oldC, oldW, oldL := recPickable, recMonitors, recMonShot, recCapture, recScreen, recLocked
	t.Cleanup(func() {
		recPickable, recMonitors, recMonShot, recCapture, recScreen, recLocked = oldP, oldM, oldS, oldC, oldW, oldL
	})
	var got []string
	recPickable, recLocked = func() bool { return true }, func() bool { return false }
	recMonitors = func() ([]platform.Monitor, error) {
		return []platform.Monitor{{Width: 1920, Height: 1080, Primary: true}, {Index: 1, X: 1920, Width: 1280, Height: 720}}, nil
	}
	recMonShot = func(m platform.Monitor) (*image.RGBA, error) { got = append(got, "screen"); return slide(m.Index), nil }
	recCapture = func(id uint64) (*image.RGBA, error) { got = append(got, "window"); return slide(int(id)), nil }
	recScreen = func(uint64) (*image.RGBA, error) { got = append(got, "whole"); return slide(9), nil }
	wins := []platform.WindowInfo{{ID: 1, Title: "Meet - abc - Google Chrome"}, {ID: 2, Title: "Notes"}, {ID: 3, Title: "Slides"},
		{ID: 4, Title: "Terminal"}, {ID: 5, Title: "Hidden", Minimized: true}}
	shotWins(t, wins, map[uint64]string{1: "chrome.exe", 2: "notepad.exe", 3: "powerpnt.exe", 4: "wt.exe", 5: "x.exe"})
	r := recNow(t, re)
	m := r.rec
	m.stopShots() // taken by hand here
	shot := func() platform.IslandCard { m.shot(r.ctx, re.v, r); c, _ := re.card(meetCtlCardID); return c }
	c := shot()
	if c.Text != "Pictures of Meet - abc - Google Chrome" || !strings.HasPrefix(c.Thumb, "data:image/jpeg;base64,") || len(c.Thumb) > 64<<10 ||
		!slices.Equal(buttons(c), []string{"pause", "stop", "copy", "change"}) {
		t.Fatalf("controls %q %v thumb %d", c.Text, buttons(c), len(c.Thumb))
	}
	// the call's tab isn't in front any more: nothing of the other tab is pictured
	wins[0].Title, got = "My bank - Google Chrome", nil
	shot()
	if len(got) != 0 || m.shots.why != "the call's browser shows another tab" {
		t.Fatalf("another tab: %v %q", got, m.shots.why)
	}
	pick := func(id, title string, want []string, press string) {
		t.Helper()
		c, ok := re.card(recPickCardID)
		if !ok || c.Title != title || !slices.Equal(buttons(c), want) {
			t.Fatalf("%s: %+v", id, c)
		}
		re.srv.cardClicked(recPickCardID, press)
	}
	first := []string{"window", "screen", "whole", "none"}
	const ask = "What should the pictures show?"
	re.srv.cardClicked(meetCtlCardID, "change")
	pick("window", ask, first, "window")
	pick("page 1", "Which window?", []string{"w0", "w1", "w2", "more"}, "more")
	pick("page 2", "Which window?", []string{"w0", "more"}, "w0")
	if c = shot(); c.Text != "Pictures of Terminal" || !slices.Equal(got, []string{"window"}) {
		t.Fatalf("picked window: %q %v", c.Text, got)
	}
	re.srv.cardClicked(meetCtlCardID, "change")
	pick("screen", ask, first, "screen")
	pick("screens", "Which screen?", []string{"s0", "s1"}, "s1")
	if c = shot(); c.Text != "Pictures of Screen 2" || c.Thumb == "" || got[len(got)-1] != "screen" {
		t.Fatalf("picked screen: %q %v", c.Text, got)
	}
	// the whole screen: nothing is said, only Change stays
	re.srv.cardClicked(meetCtlCardID, "change")
	pick("whole", ask, first, "whole")
	if c = shot(); strings.Contains(c.Text, "Pictures") || c.Thumb != "" || got[len(got)-1] != "whole" {
		t.Fatalf("whole: %q %v", c.Text, got)
	}
	n := len(got)
	re.srv.cardClicked(meetCtlCardID, "change")
	pick("none", ask, first, "none")
	if c = shot(); c.Text != "No pictures are taken" || len(got) != n {
		t.Fatalf("none: %q %v", c.Text, got)
	}
	// Settings' choice changed: it counts again; the whole screen there says nothing at all
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.Shots = config.MeetShotsScreen; return nil })
	shot()
	re.v.controls()
	if c, _ = re.card(meetCtlCardID); c.Thumb != "" || !slices.Equal(buttons(c), []string{"pause", "stop", "copy"}) || got[len(got)-1] != "whole" {
		t.Fatalf("Settings: %+v %v", c, got)
	}
}

// While an app shares this screen the island is plain wherever a share could show it, whatever privacy mode says; a
// browser's bar can be hidden, so after it the island stays plain until the meeting ends. The consent card is Shared.
func TestIslandPlainShare(t *testing.T) {
	re := newRecEnv(t)
	oldD, oldS, oldC := shareDetect, islandPlainSet, islandCaptured
	t.Cleanup(func() { shareDetect, islandPlainSet, islandCaptured = oldD, oldS, oldC })
	app, seen, plain := "Zoom", true, false
	shareDetect = func() string { return app }
	islandPlainSet = func(on bool) { plain = on }
	islandCaptured = func(bool) bool { return seen }
	re.cfg.Update(func(c *config.Config) error { c.Privacy.AutoOff = true; return nil })
	if re.srv.shareLook() != "" || !plain {
		t.Fatal("not plain with privacy mode's switch off, or privacy mode on")
	}
	seen = false
	if re.srv.shareLook(); plain {
		t.Fatal("plain though no share shows it")
	}
	seen, app = true, ""
	if re.srv.shareLook(); plain {
		t.Fatal("plain without a share")
	}
	re.v.meetStart()
	if c, ok := re.card(recCardID); !ok || !c.Shared {
		t.Fatalf("consent card %+v", c)
	}
	if c, _ := re.card(meetCtlCardID); c.Shared {
		t.Fatal("the controls show in a share")
	}
	app = "Google Chrome"
	re.srv.shareLook()
	app = ""
	if re.srv.shareLook(); !plain {
		t.Fatal("not plain once the browser's bar was hidden")
	}
	re.v.meetStop("")
	if re.srv.shareLook(); plain {
		t.Fatal("plain after the meeting")
	}
}
