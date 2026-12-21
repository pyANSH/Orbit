// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// Nothing on the island stays forever (PROTOCOL 49.19): an answer stays as long as it takes to read (held while it's
// pointed at, kept when clicked or with island.answerStay "closed"), and each way a card used to be left with nothing
// that would ever take it away is closed.

// stayEnv is a Claude environment with short reading times, a mouse the test moves and the status pill recorded.
type stayEnv struct {
	*claudeEnv
	pointer atomic.Bool
	smu     sync.Mutex
	status  []platform.IslandStatus
	pushes  int
}

func newStayEnv(t *testing.T) *stayEnv {
	se := &stayEnv{claudeEnv: newClaudeEnv(t)}
	oldN, oldW, oldMin, oldMax, oldRes := answerNotice, answerPerWord, answerMin, answerMax, answerResume
	oldThink, oldRun, oldShow, oldPtr, oldRe := claudeThinkMax, claudeRunMax, claudeOverdueShow, claudePointer, claudeRecheck
	oldSup, oldSet := islandStatusSupported, islandStatusSet
	t.Cleanup(func() {
		answerNotice, answerPerWord, answerMin, answerMax, answerResume = oldN, oldW, oldMin, oldMax, oldRes
		claudeThinkMax, claudeRunMax, claudeOverdueShow, claudePointer, claudeRecheck = oldThink, oldRun, oldShow, oldPtr, oldRe
		islandStatusSupported, islandStatusSet = oldSup, oldSet
	})
	answerMin, answerMax, answerResume, claudeRecheck = 300*time.Millisecond, 300*time.Millisecond, 200*time.Millisecond, 20*time.Millisecond
	claudeFollowFor = 100 * time.Millisecond
	claudePointer = se.pointer.Load
	islandStatusSupported = func() bool { return true }
	islandStatusSet = func(l []platform.IslandStatus) {
		se.smu.Lock()
		se.status, se.pushes = l, se.pushes+1
		se.smu.Unlock()
	}
	return se
}

func (se *stayEnv) icons() map[string]platform.IslandStatus {
	se.smu.Lock()
	defer se.smu.Unlock()
	out := map[string]platform.IslandStatus{}
	for _, s := range se.status {
		out[s.ID] = s
	}
	return out
}

func (se *stayEnv) answerUp() bool { _, ok := se.card(claudeCardID); return ok }

// everyCardEnds: each card on the island goes by itself — it has an Until, or it is the answer with its clock
// running, or a quiet control (true for as long as what it controls runs).
func everyCardEnds(t *testing.T, ce *claudeEnv) {
	t.Helper()
	c := &ce.v.claude
	for _, card := range ce.srv.Cards() {
		switch {
		case card.Quiet, !card.Until.IsZero():
		case card.ID == claudeCardID:
			c.mu.Lock()
			ticking, run := c.hide != nil || c.kept, c.run != nil
			c.mu.Unlock()
			if !ticking && !run {
				t.Fatalf("the answer card %q is up with nothing that will take it away", card.Text)
			}
		default:
			t.Fatalf("card %s (%q) never goes by itself", card.ID, card.Text)
		}
	}
}

// 6 s + 0.35 s a word, between 10 s and 2 minutes; Hindi by its spaces, a script without spaces by its letters.
func TestAnswerReadingTime(t *testing.T) {
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("word ", n)) }
	for _, c := range []struct {
		text string
		want time.Duration
	}{
		{"", 10 * time.Second},
		{"Yes.", 10 * time.Second},                         // 6.35 s: at least 10
		{words(11), 10 * time.Second},                      // 6 + 3.85 = 9.85 s: at least 10
		{words(12), 10*time.Second + 200*time.Millisecond}, // just past the floor
		{"It's sunny in Paris today, with a light wind from the west. Take a jacket for the evening, it gets cold after eight.",
			14*time.Second + 50*time.Millisecond}, // two sentences, 23 words
		{words(100), 41 * time.Second},
		{words(326), 2 * time.Minute},  // 6 + 114.1 = 120.1 s → 2 min
		{words(1000), 2 * time.Minute}, // never longer
		{"कल पेरिस में धूप रहेगी और हवा हल्की होगी", 10 * time.Second},                                          // 9 words: 9.15 s → 10
		{strings.Repeat("कल पेरिस में धूप रहेगी और हवा हल्की होगी ", 4), 18*time.Second + 600*time.Millisecond}, // 36 words
		{"明天巴黎是晴天，风很小。晚上会冷，带一件外套。", 10 * time.Second},                                                           // 10 words: 9.5 s → 10
		{strings.Repeat("明天巴黎是晴天，风很小。晚上会冷，带一件外套。", 4), 19*time.Second + 300*time.Millisecond},                   // 38 words (76 letters)
	} {
		got := answerStay(c.text)
		if got != c.want {
			t.Errorf("answerStay(%.30q…) = %v, want %v (%d words)", c.text, got, c.want, answerWords(c.text))
		}
	}
	// the dense script counts a word for every two letters: 19 letters (and four marks) are 10 words, not one
	if n := answerWords("明天巴黎是晴天，风很小。晚上会冷，带一件外套。"); n != 10 {
		t.Fatalf("Chinese: %d words", n)
	}
	if n := answerWords("ok, 12 Orbithread's"); n != 3 {
		t.Fatalf("plain words: %d", n)
	}
}

// The clock runs while nobody points at the island, holds while someone does, and starts again with at least 5 s.
func TestAnswerClock(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	c := newAnswerClock(t0, 15*time.Second)
	if l := c.step(at(4*time.Second), false); l != 11*time.Second {
		t.Fatalf("after 4 s: %v", l)
	}
	if l := c.step(at(5*time.Second), true); l != 11*time.Second { // pointed at: held (the second before it ran)
		t.Fatalf("pointed at: %v", l)
	}
	if l := c.step(at(60*time.Second), true); l != 11*time.Second {
		t.Fatalf("held for a minute: %v", l)
	}
	if l := c.step(at(61*time.Second), false); l != 11*time.Second {
		t.Fatalf("left: %v", l)
	}
	if l := c.step(at(70*time.Second), false); l != 2*time.Second {
		t.Fatalf("then runs: %v", l)
	}
	c.step(at(71*time.Second), true)
	if l := c.step(at(80*time.Second), false); l != answerResume { // left with 1 s: at least 5 s more
		t.Fatalf("at least %v after the pointer left: %v", answerResume, l)
	}
}

// A done answer leaves after its time; pointed at it stays, and after the pointer leaves it gets at least
// answerResume more.
func TestAnswerHeldWhilePointed(t *testing.T) {
	se := newStayEnv(t)
	se.v.claudeAsk("weather")
	claudeWait(t, "the answer", func() bool { c, _ := se.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	everyCardEnds(t, se.claudeEnv)
	claudeWait(t, "it leaves by itself", func() bool { return !se.answerUp() })

	se.v.claudeAsk("again")
	claudeWait(t, "the next answer", func() bool { c, _ := se.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	se.pointer.Store(true)
	time.Sleep(answerMax + 200*time.Millisecond)
	if !se.answerUp() {
		t.Fatal("pointed at, it left")
	}
	se.pointer.Store(false)
	left := time.Now()
	claudeWait(t, "it leaves once the pointer left", func() bool { return !se.answerUp() })
	if d := time.Since(left); d < answerResume-30*time.Millisecond {
		t.Fatalf("left %v after the pointer, want at least %v", d, answerResume)
	}
}

// A click on the answer keeps it ("Pinned") until it's closed; so does island.answerStay "closed" for every answer.
func TestAnswerKept(t *testing.T) {
	se := newStayEnv(t)
	se.v.claudeAsk("weather")
	claudeWait(t, "the answer", func() bool { c, _ := se.card(claudeCardID); return c.Text == "Four." && !c.Tail && c.Pin })
	se.srv.cardClicked(claudeCardID, "pin")
	time.Sleep(answerMax + claudeFollowFor + 200*time.Millisecond)
	c, ok := se.card(claudeCardID)
	if !ok || c.Note != "Pinned" {
		t.Fatalf("pinned: %+v %v", c, ok)
	}
	everyCardEnds(t, se.claudeEnv)
	se.srv.cardClicked(claudeCardID, "close")
	if se.answerUp() {
		t.Fatal("Close leaves it")
	}

	se.cfg.Update(func(c *config.Config) error { c.Island.AnswerStay = config.AnswerStayClosed; return nil })
	se.v.claudeAsk("again")
	claudeWait(t, "the next answer", func() bool { c, _ := se.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	time.Sleep(answerMax + claudeFollowFor + 200*time.Millisecond)
	if c, ok := se.card(claudeCardID); !ok || c.Note != "" {
		t.Fatalf("answers stay until closed: %+v %v", c, ok)
	}
	se.srv.cardClicked(claudeCardID, "") // dismissed (×, a swipe)
	if se.answerUp() {
		t.Fatal("dismissed, it stays")
	}
	var old config.Config // an older config: as long as they take to read
	if old.Island.AnswersKept() {
		t.Fatal("an older config keeps answers")
	}
}

// Cause 1: Claude Code dies (or says it failed) after part of the answer was shown. The part used to stay on the
// island for good (its card has no time and no run any more); now it goes with the failure, whose message leaves.
func TestStuckPartialAnswerOnFailure(t *testing.T) {
	se := newStayEnv(t)
	se.say = func(string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		return []claudecode.Line{{Kind: claudecode.Message}, {Kind: claudecode.Text, Text: "The release is on"}},
			claudecode.ResultInfo{}, errors.New("Claude Code stopped")
	}
	se.step = make(chan struct{})
	se.v.claudeAsk("when is the release")
	se.step <- struct{}{}
	se.step <- struct{}{} // both lines
	claudeWait(t, "the part shown", func() bool { c, _ := se.card(claudeCardID); return c.Tail && c.Text != "" })
	se.step <- struct{}{} // the process goes away
	claudeWait(t, "the failure", func() bool { c, _ := se.card(voiceCardID); return c.Accent == "bad" })
	if se.answerUp() {
		t.Fatal("the part of the answer stays after the failure")
	}
	everyCardEnds(t, se.claudeEnv)
}

// Causes 2 and 3: Claude thinks for good (nothing ever written) or stops writing halfway, and its process never says
// so. The net ends the question with a plain message that leaves, the part shown goes, and Claude's icon goes.
func TestStuckOverdue(t *testing.T) {
	se := newStayEnv(t)
	claudeThinkMax, claudeRunMax, claudeOverdueShow = 150*time.Millisecond, 400*time.Millisecond, 300*time.Millisecond
	se.step = make(chan struct{}) // nothing comes unless the test says so
	se.v.claudeAsk("think for good")
	claudeWait(t, "Claude's icon", func() bool { return se.icons()["claude"].Words == "Claude is thinking…" })
	claudeWait(t, "Claude didn't answer", func() bool { c, _ := se.card(voiceCardID); return c.Text == "Claude didn't answer" })
	if se.v.claudeBusy() || se.answerUp() {
		t.Fatal("still answering")
	}
	if c, _ := se.card(voiceCardID); c.Until.IsZero() || time.Until(c.Until) > claudeOverdueShow {
		t.Fatalf("the message stays %v", time.Until(c.Until))
	}
	claudeWait(t, "the icon goes", func() bool { _, on := se.icons()["claude"]; return !on })

	se.v.claudeAsk("stop halfway")
	claudeWait(t, "the question", func() bool { return se.conv(1) != nil && len(se.conv(1).questions()) == 1 })
	se.step <- struct{}{}
	se.step <- struct{}{} // half of it written; the rest never comes
	claudeWait(t, "the part shown", func() bool { c, _ := se.card(claudeCardID); return c.Tail })
	if se.icons()["claude"].Words != "Claude is answering" {
		t.Fatalf("writing: %+v", se.icons())
	}
	claudeWait(t, "Claude took too long", func() bool { c, _ := se.card(voiceCardID); return c.Text == "Claude took too long" })
	if se.answerUp() || se.v.claudeBusy() {
		t.Fatal("the part shown stays")
	}
	everyCardEnds(t, se.claudeEnv)
}

// Cause 4: a show of an answer replaced meanwhile (the old question's last chunk, a Copy or Reply re-showing its card)
// used to bring the old card back after the hide, with nothing left to take it away.
func TestStuckStaleShow(t *testing.T) {
	se := newStayEnv(t)
	se.v.claudeAsk("first")
	claudeWait(t, "the answer", func() bool { c, _ := se.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	c := &se.v.claude
	c.mu.Lock()
	old := c.gen
	c.mu.Unlock()
	se.v.claudeHide()
	se.v.claudeCard(old, "Four.", true, "", false) // late: the old question's last chunk
	if se.answerUp() {
		t.Fatal("a stale show brought the old card back")
	}

	// Copy re-shows the card it read; the card is closed while the clipboard is written
	se.v.claudeAsk("second")
	claudeWait(t, "the next answer", func() bool { c, _ := se.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	hideDuring := &hidingDesk{fakeDesktop: se.desk, hide: se.v.claudeHide}
	se.srv.opt.Desktop = hideDuring
	se.srv.cardClicked(claudeCardID, "copy")
	if se.answerUp() {
		t.Fatal("Copy brought back a card closed meanwhile")
	}
}

// hidingDesk closes the answer while Copy writes the clipboard (the race, made certain).
type hidingDesk struct {
	*fakeDesktop
	hide func()
}

func (d *hidingDesk) SetClipboard(text string) error {
	d.hide()
	return d.fakeDesktop.SetClipboard(text)
}

// The quick launcher's hotkey over an answer in a meeting: a press asks again (the old answer goes, the new one
// leaves on its time); two quick presses open the launcher and the answer still leaves on its time.
func TestStuckLauncherOverAnswer(t *testing.T) {
	me := newMeetEnv(t, nil)
	answerMin, answerMax, claudeRecheck = 300*time.Millisecond, 300*time.Millisecond, 20*time.Millisecond
	oldPtr := claudePointer
	claudePointer = func() bool { return false }
	t.Cleanup(func() { claudePointer = oldPtr })
	now := time.Date(2026, 12, 9, 20, 0, 0, 0, time.UTC)
	hotkeyNow = func() time.Time { return now }
	press := func(after time.Duration) bool { now = now.Add(after); return me.srv.LauncherHotkey() }
	if err := me.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	r := me.v.meetNow()
	r.mu.Lock()
	r.t.Add(voice.Them, 0, voice.Rate, "Can you take the release?")
	r.mu.Unlock()
	if !press(5 * time.Second) {
		t.Fatal("the launcher opened")
	}
	meetWait(t, "the answer", func() bool { c, _ := me.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	if press(time.Second) { // a quick second press: the launcher opens over the answer
		t.Fatal("the launcher didn't open")
	}
	everyCardEnds(t, me.claudeEnv)
	meetWait(t, "the answer leaves with the launcher open", func() bool { _, ok := me.card(claudeCardID); return !ok })

	me.step = make(chan struct{}) // the next answer waits
	for _, c := range me.convs {
		c.step = me.step
	}
	if !press(10 * time.Second) {
		t.Fatal("asking again opened the launcher")
	}
	meetWait(t, "asked", func() bool { return me.v.claudeBusy() })
	if !press(10*time.Second) || press(time.Second) { // asked once more, then the launcher opens while it's answered
		t.Fatal("the presses")
	}
	close(me.step) // the answer arrives while the launcher is open
	meetWait(t, "the answer", func() bool { c, _ := me.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	everyCardEnds(t, me.claudeEnv)
	meetWait(t, "it leaves on its time", func() bool { _, ok := me.card(claudeCardID); return !ok })
}

// The meeting ends while an answer is written: the answer goes with it; ended while a done answer shows: it leaves on
// its time. Gaming mode switched on with an answer up takes it away; voice paused leaves it to its time.
func TestStuckMeetingGamingPause(t *testing.T) {
	me := newMeetEnv(t, nil)
	answerMin, answerMax, claudeRecheck = 300*time.Millisecond, 300*time.Millisecond, 20*time.Millisecond
	oldPtr := claudePointer
	claudePointer = func() bool { return false }
	t.Cleanup(func() { claudePointer = oldPtr })
	start := func() {
		t.Helper()
		if err := me.v.meetStart(); err != nil {
			t.Fatal(err)
		}
		r := me.v.meetNow()
		r.mu.Lock()
		r.t.Add(voice.Them, 0, voice.Rate, "Can you take the release?")
		r.mu.Unlock()
	}
	start()
	me.step = make(chan struct{})
	for _, c := range me.convs {
		c.step = me.step
	}
	if err := me.v.meetAnswer(); err != nil {
		t.Fatal(err)
	}
	meetWait(t, "asked", func() bool { return me.conv(0) != nil && len(me.conv(0).questions()) == 1 })
	me.step <- struct{}{}
	me.step <- struct{}{}
	meetWait(t, "the part shown", func() bool { c, _ := me.card(claudeCardID); return c.Tail })
	me.v.meetStop("")
	if _, ok := me.card(claudeCardID); ok || me.v.claudeBusy() {
		t.Fatal("the meeting ended and its answer stays")
	}

	me.step = nil
	start()
	if err := me.v.meetAnswer(); err != nil {
		t.Fatal(err)
	}
	meetWait(t, "a done answer", func() bool { c, _ := me.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	me.v.meetStop("")
	everyCardEnds(t, me.claudeEnv)
	meetWait(t, "it leaves on its time", func() bool { _, ok := me.card(claudeCardID); return !ok })

	me.v.claudeAsk("weather")
	meetWait(t, "an answer", func() bool { c, _ := me.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	me.v.voiceHold(true)
	everyCardEnds(t, me.claudeEnv)
	meetWait(t, "voice paused: it leaves on its time", func() bool { _, ok := me.card(claudeCardID); return !ok })
	me.v.voiceHold(false)

	me.v.claudeAsk("weather")
	meetWait(t, "an answer", func() bool { c, _ := me.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	until := me.srv.opt.Now().Add(time.Hour)
	me.cfg.Update(func(c *config.Config) error { c.Agents.Gaming.Until = &until; return nil })
	me.srv.gameStep()
	if _, ok := me.card(claudeCardID); ok {
		t.Fatal("gaming mode on: the answer stays")
	}
}

// A second question while the first is answered: the first's card goes at once, the second's leaves on its time.
func TestStuckSecondQuestion(t *testing.T) {
	se := newStayEnv(t)
	se.step = make(chan struct{})
	se.v.claudeAsk("first")
	claudeWait(t, "asked", func() bool { return se.conv(0) != nil && len(se.conv(0).questions()) == 1 })
	se.step <- struct{}{}
	se.step <- struct{}{}
	claudeWait(t, "the first part", func() bool { c, _ := se.card(claudeCardID); return c.Tail })
	se.step = nil
	se.v.claudeAsk("second")
	if c, ok := se.card(claudeCardID); ok && c.Tail {
		t.Fatalf("the first answer's part stays: %+v", c)
	}
	claudeWait(t, "the second answer", func() bool { c, _ := se.card(claudeCardID); return c.Text == "Four." && !c.Tail })
	everyCardEnds(t, se.claudeEnv)
	claudeWait(t, "it leaves", func() bool { return !se.answerUp() })
}

// The status pill: Claude while it thinks and writes, voice commands listening or paused, a meeting listened to,
// recorded or paused (with its time); nothing with the switch off or where the island can't draw it, and then the
// island is today's: the meeting's steady pill and "Claude is thinking…" in the island.
func TestIslandStatusList(t *testing.T) {
	me := newMeetEnv(t, nil)
	sm := &statusRec{}
	oldSup, oldSet := islandStatusSupported, islandStatusSet
	t.Cleanup(func() { islandStatusSupported, islandStatusSet = oldSup, oldSet })
	islandStatusSupported, islandStatusSet = func() bool { return true }, sm.set
	if err := me.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	r := me.v.meetNow()
	meetWait(t, "the meeting's icon", func() bool {
		s := sm.get("meeting")
		return s.Icon == "mic" && s.Since.Equal(r.start) && s.Card == meetCtlCardID
	})
	if me.island() != nil && me.island().Steady {
		t.Fatalf("the steady pill shows with the status pill on: %+v", me.island())
	}
	me.v.meetHold(true)
	if s := sm.get("meeting"); s.Icon != "pause" || s.Accent != "warn" {
		t.Fatalf("paused: %+v", s)
	}
	me.v.meetHold(false)

	// Claude: thinking, then gone with the answer
	me.step = make(chan struct{})
	for _, c := range me.convs {
		c.step = me.step
	}
	me.v.claudeStart(&claudeRun{q: "what now"})
	meetWait(t, "Claude's icon", func() bool { return sm.get("claude").Words == "Claude is thinking…" })
	if _, ok := me.card(voiceCardID); ok {
		t.Fatal("“Claude is thinking…” in the island with the status pill on")
	}
	close(me.step)
	meetWait(t, "the icon goes", func() bool { return sm.get("claude").ID == "" })
	me.step = nil

	// the switch off: nothing in the pill; the steady pill and the controls are today's
	me.cfg.Update(func(c *config.Config) error { off := false; c.Island.FloatStatus = &off; return nil })
	me.srv.pushTimerPill() // as the config watcher does (voiceHoldConfig)
	if !sm.empty() {
		t.Fatal("switch off: the pill keeps its icons")
	}
	if p := me.island(); p == nil || !p.Steady {
		t.Fatalf("switch off: the steady pill %+v", p)
	}
	me.v.claudeStart(&claudeRun{q: "what now"})
	meetWait(t, "“Claude is thinking…” in the island", func() bool { _, ok := me.card(voiceCardID); return ok || !me.v.claudeBusy() })
	meetWait(t, "the answer", func() bool { return !me.v.claudeBusy() })

	// where the island can't draw it (the Mac): the same
	me.cfg.Update(func(c *config.Config) error { c.Island.FloatStatus = nil; return nil })
	islandStatusSupported = func() bool { return false }
	me.srv.pushTimerPill()
	if !sm.empty() || me.island() == nil || !me.island().Steady {
		t.Fatal("no status pill here: today's island")
	}
	islandStatusSupported = func() bool { return true }
	me.v.meetStop("")
	me.srv.pushTimerPill()
	if sm.get("meeting").ID != "" {
		t.Fatal("the meeting's icon stays after it ended")
	}
}

// statusRec records what the status pill was given.
type statusRec struct {
	mu   sync.Mutex
	list []platform.IslandStatus
}

func (s *statusRec) set(l []platform.IslandStatus) { s.mu.Lock(); s.list = l; s.mu.Unlock() }
func (s *statusRec) empty() bool                   { s.mu.Lock(); defer s.mu.Unlock(); return len(s.list) == 0 }
func (s *statusRec) get(id string) platform.IslandStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, st := range s.list {
		if st.ID == id {
			return st
		}
	}
	return platform.IslandStatus{}
}

// Every state the island shows for voice and meetings has an end (the table in PROTOCOL 49.19).
func TestVoiceStatesHaveAnEnd(t *testing.T) {
	for name, c := range map[string]struct{ d, max time.Duration }{
		"words heard (after the last word)":    {voiceLiveFor, 5 * time.Second},
		"a command's result":                   {voiceShowDone, 3 * time.Second},
		"Did you mean…?":                       {voiceAskFor, 30 * time.Second},
		"a meeting's message":                  {meetCardFor, 5 * time.Second},
		"Claude couldn't answer":               {claudeErrShow, 10 * time.Second},
		"Claude thinking (the net)":            {claudeThinkMax, 2 * time.Minute},
		"Claude answering (the net)":           {claudeRunMax, 4 * time.Minute},
		"Claude didn't answer / took too long": {claudeOverdueShow, 10 * time.Second},
		"an answer, at most":                   {answerMax, 2 * time.Minute},
		"the follow-up window":                 {claudeFollowFor, 10 * time.Second},
		"read aloud, at most":                  {talkWait, 2 * time.Minute},
		"notes saved or failed":                {notesCardOn, time.Minute},
		"record this meeting?":                 {recAskFor, time.Minute},
		"Meeting detected":                     {callCardOn, time.Minute},
	} {
		if c.d <= 0 || c.d > c.max {
			t.Errorf("%s: %v (bound %v)", name, c.d, c.max)
		}
	}
	if answerMin != 10*time.Second || answerNotice != 6*time.Second || answerPerWord != 350*time.Millisecond || answerResume != 5*time.Second {
		t.Fatal("the reading time's numbers")
	}
}
