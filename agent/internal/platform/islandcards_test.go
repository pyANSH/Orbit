// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"testing"
	"time"
)

// Cards on the island (docs/SYNC.md 2c): when a card opens the island and how it reads.

func TestMachineCards(t *testing.T) {
	t0 := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	var m mediaMachine
	want := func(d time.Duration, p islandPhase) {
		t.Helper()
		if got := m.phase(at(d)); got != p {
			t.Fatalf("at %v: phase %d, want %d", d, got, p)
		}
	}
	m.setPrefs(DefaultIslandPrefs) // hideAfter 10 s, pop up
	want(0, phaseBar)

	// a new card peeks like a new song, alone (nothing plays), for hideAfter
	otp := IslandCard{ID: "otp:1", Kind: "otp", Title: "Code from Bank", Text: "123456", Secret: true}
	m.feedCards(at(0), []IslandCard{otp})
	want(0, phaseExpanded)
	if n := m.next(at(0)); n != 10*time.Second {
		t.Fatalf("next: %v", n)
	}
	want(10*time.Second, phaseBar)
	m.feedCards(at(11*time.Second), []IslandCard{otp}) // the same card again: no new peek
	want(11*time.Second, phaseBar)

	// its countdown or text changing is not a new card; its title (a Pomodoro's next phase) is
	tm := IslandCard{ID: "timer:a", Kind: "timer", Title: "Focus 1/4", Ends: at(25 * time.Minute)}
	m.feedCards(at(20*time.Second), []IslandCard{tm})
	want(20*time.Second, phaseExpanded)
	tm.Ends, tm.Text = at(30*time.Minute), "Paused"
	m.feedCards(at(31*time.Second), []IslandCard{tm})
	want(31*time.Second, phaseBar)
	tm.Title = "Break 1/4"
	m.feedCards(at(40*time.Second), []IslandCard{tm})
	want(40*time.Second, phaseExpanded)

	// × on the island tucks the card away too; it stays in the list (the mouse opens the island to it)
	m.dismiss()
	want(41*time.Second, phaseBar)

	// Sticky: open for islandStickyPeek (longer than hideAfter), then it waits in the bar like any other card —
	// the mouse opens it, and leaving closes it after the usual moment (TestStickyCardPeekIsBounded has the rest)
	done := IslandCard{ID: "timer:a", Kind: "alert", Title: "Time's up", Sticky: true}
	m.feedCards(at(time.Minute), []IslandCard{done})
	want(time.Minute+islandStickyPeek-time.Second, phaseExpanded)
	if n := m.next(at(time.Minute)); n != islandStickyPeek {
		t.Fatalf("a Sticky card's peek ends by itself: next %v, want %v", n, islandStickyPeek)
	}
	want(time.Hour, phaseBar)
	m.pointer(at(2*time.Hour), true)
	want(2*time.Hour, phaseExpanded)
	m.pointer(at(2*time.Hour), false)
	want(2*time.Hour+time.Second, phaseBar)
	if !m.card {
		t.Fatal("a tucked Sticky card is gone: it waits until it is dismissed or its Until")
	}
	m.feedCards(at(3*time.Hour), nil) // dismissed (the server dropped it)
	want(3*time.Hour, phaseBar)

	// popUp off (songs only, 4.9): a card still opens the island by itself; a full-screen app doesn't
	p := DefaultIslandPrefs
	p.PopUp = false
	m.setPrefs(p)
	m.feedCards(at(4*time.Hour), []IslandCard{otp})
	want(4*time.Hour, phaseExpanded)
	m.feedCards(at(4*time.Hour+time.Minute), nil)
	m.setPrefs(DefaultIslandPrefs)
	m.setQuiet(true)
	m.feedCards(at(5*time.Hour), []IslandCard{tm})
	want(5*time.Hour, phaseHidden)
	m.setQuiet(false) // … but has its peek when that app is gone (TestCardPeeksAfterFullScreen)

	// with a song peeking and a card arriving, the card keeps the island open past the song's peek
	m = mediaMachine{}
	m.setPrefs(DefaultIslandPrefs)
	m.feed(at(0), &MediaIslandItem{DeviceID: "ph1", Title: "A", Playing: true, Start: 1})
	m.feedCards(at(8*time.Second), []IslandCard{otp})
	want(15*time.Second, phaseExpanded)
	want(18*time.Second, phaseBar)
}

func TestCallFoldMeeting(t *testing.T) {
	p := DefaultIslandPrefs
	if callFoldAfter(p) != 0 {
		t.Fatal("folds without a meeting")
	}
	p.Meeting = true
	if callFoldAfter(p) != meetingFold {
		t.Fatalf("a meeting: %v", callFoldAfter(p))
	}
	p.CallHideAfter = 30 * time.Second
	if callFoldAfter(p) != meetingFold {
		t.Fatal("a longer callHideAfter wins in a meeting")
	}
	p.CallHideAfter = 3 * time.Second
	if callFoldAfter(p) != 3*time.Second {
		t.Fatal("a shorter callHideAfter loses in a meeting")
	}
	var f callFold
	p.CallHideAfter = 0
	f.setPrefs(p)
	t0 := time.Now()
	f.feed(t0, []IslandCall{{PhoneID: "ph1", State: "ringing", Incoming: true}})
	if f.view(t0.Add(4*time.Second)) != foldOpen || f.view(t0.Add(5*time.Second)) != foldBar {
		t.Fatal("a call during a meeting doesn't fold after 5 s")
	}
}

func TestCardHelpers(t *testing.T) {
	now := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		d    time.Duration
		want string
	}{{0, ""}, {-time.Second, ""}, {300 * time.Millisecond, "0:01"}, {time.Second, "0:01"}, {59 * time.Second, "0:59"},
		{5 * time.Minute, "5:00"}, {5*time.Minute - 400*time.Millisecond, "5:00"}, {25 * time.Minute, "25:00"},
		{time.Hour + 2*time.Minute + 3*time.Second, "1:02:03"}} {
		if got := cardCountdown(now.Add(c.d), now); got != c.want {
			t.Errorf("countdown %v: %q, want %q", c.d, got, c.want)
		}
	}
	if cardCountdown(time.Time{}, now) != "" {
		t.Error("no end counts down")
	}
	c := IslandCard{Ends: now.Add(90*time.Second + 250*time.Millisecond)}
	if d := cardNextTick(c, now); d < 250*time.Millisecond || d > 300*time.Millisecond {
		t.Errorf("next tick %v", d)
	}
	if cardNextTick(IslandCard{}, now) != 0 {
		t.Error("a card without a countdown ticks")
	}
	otp := IslandCard{Kind: "otp", Text: "481 516", Secret: true}
	if cardText(otp, false) != cardSecretMask || cardText(otp, true) != "481 516" {
		t.Error("secret")
	}
	if cardText(IslandCard{Text: "a\x1b[31mb"}, false) == "a\x1b[31mb" {
		t.Error("control characters reach the island")
	}
	if cardMore(nil) != "" || cardMore([]IslandCard{{}}) != "" || cardMore(make([]IslandCard, 3)) != "+2" {
		t.Error("+N")
	}
	if cardIcon(IslandCard{Kind: "meeting"}) != "calendar" || cardIcon(IslandCard{Kind: "otp", Icon: "lock"}) != "lock" ||
		cardIcon(IslandCard{Kind: "x"}) != "info" {
		t.Error("icons")
	}
	for _, k := range []string{"key", "calendar", "timer", "bell", "check", "info", "moon", "video"} {
		if _, ok := islandGlyphs[k]; !ok {
			t.Errorf("no Windows glyph for %q", k)
		}
		if _, ok := islandSymbols[k]; !ok {
			t.Errorf("no SF Symbol for %q", k)
		}
	}
	if cardAccent(IslandCard{Accent: "bad"}, true, 1) == 1 || cardAccent(IslandCard{}, true, 1) != 1 {
		t.Error("accent")
	}
	if cardTitle(IslandCard{}) == "" {
		t.Error("an untitled card has no title")
	}
}

func TestMxCards(t *testing.T) {
	plain := IslandCard{ID: "a", Title: "A"}
	btns := IslandCard{ID: "b", Title: "B", Buttons: []IslandButton{{ID: "join", Label: "Join", Primary: true}, {ID: "snooze", Label: "Snooze 2 min"}}}
	if mxCardSecH(plain) != mxCardH || mxCardSecH(btns) != mxCardH+mxCardBtnH {
		t.Fatal("section heights")
	}
	if mxShelfHeight(false) != mxShelfBody+mxShelfFooter {
		t.Fatal("the player and tools share a fixed height")
	}
	if h := mxCardSecH(btns); h > mxShelfBody {
		t.Fatalf("card needs %dpt, available %dpt", h, mxShelfBody)
	}
	bs := mxCardButtons(btns)
	if len(bs) != 2 || bs[0].Style != mxOn || bs[1].Style != mxNeutral || bs[0].Title != "Join" {
		t.Fatalf("buttons %+v", bs)
	}
	if id, ok := mxCardAct("cardx"); !ok || id != "" {
		t.Fatalf("cardx still dismisses: %q %v", id, ok)
	}
	for i, want := range []string{"join", "snooze"} {
		if id, ok := mxCardAct(bs[i].Act); !ok || id != want {
			t.Fatalf("act %q → %q %v", bs[i].Act, id, ok)
		}
	}
	if _, ok := mxCardAct("sc:find"); ok {
		t.Fatal("a shortcut is a card's button")
	}
	if mxCardBtnY+mxCardBtnTop+8 > mxCardH+mxCardBtnH {
		t.Fatal("the buttons don't fit their section")
	}
}

// With the bar off (island.bar; e.g. the battery ring went to the taskbar) nothing stays on screen while idle, but
// the island still comes out for real events: a song, an agent's question or a meeting reminder peeks (then waits
// tucked away: the screen edge opens it with island.reveal; TestMxWaitingCardShowsAsWings), and the timer pill stays.
func TestBarOffStillShowsEvents(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	var m mediaMachine
	want := func(d time.Duration, p islandPhase) {
		t.Helper()
		if got := m.phase(at(d)); got != p {
			t.Fatalf("at %v: phase %d, want %d", d, got, p)
		}
	}
	p := DefaultIslandPrefs
	p.Bar, p.Reveal, p.PopUp = false, false, false // the Windows defaults since 4.9, without the screen edge
	m.setPrefs(p)
	want(0, phaseHidden)
	if m.wantWindow(at(0)) {
		t.Fatal("idle, no bar, no reveal: a window")
	}

	// a new song doesn't come out (popUp off) and nothing stays while it plays
	m.feed(at(time.Second), &MediaIslandItem{DeviceID: "ph1", Title: "A", Playing: true, Start: 1})
	want(time.Second, phaseHidden)
	want(20*time.Second, phaseHidden)
	if m.wantWindow(at(20 * time.Second)) {
		t.Fatal("a song playing keeps a window")
	}

	// an agent's question peeks for longer (Sticky), then waits tucked away
	q := IslandCard{ID: "agent:1", Kind: "alert", Title: "Urgent · Claude", Sticky: true}
	m.feedCards(at(time.Minute), []IslandCard{q})
	want(time.Minute, phaseExpanded)
	if !m.wantWindow(at(time.Minute)) {
		t.Fatal("a question without a window")
	}
	want(time.Minute+islandStickyPeek-time.Second, phaseExpanded)
	want(time.Minute+islandStickyPeek+time.Second, phaseHidden)
	m.feedCards(at(10*time.Minute), nil)

	// a meeting reminder and a delivery peek too
	m.feedCards(at(20*time.Minute), []IslandCard{{ID: "meet:1", Kind: "meeting", Title: "Standup"}})
	want(20*time.Minute, phaseExpanded)
	want(21*time.Minute, phaseHidden)
	m.feedCards(at(25*time.Minute), nil)
	m.feedCards(at(26*time.Minute), []IslandCard{{ID: "delivery:1", Kind: "delivery", Title: "Zomato · On the way"}})
	want(26*time.Minute, phaseExpanded)
	m.feedCards(at(27*time.Minute), nil)

	// a timer: the pill stays
	m.feedMini(true)
	want(40*time.Minute, phaseMini)
	m.feedMini(false)
	want(41*time.Minute, phaseHidden)
}
