// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"slices"
	"testing"
	"time"

	"orbit/internal/model"
)

func TestMxFlip(t *testing.T) {
	// primary 1440×900; a second display above-right of it
	if r := mxFlip(0, 0, 1440, 900, 900); r != (iRect{0, 0, 1440, 900}) {
		t.Fatalf("primary: %+v", r)
	}
	if r := mxFlip(0, 0, 1440, 875, 900); r != (iRect{0, 25, 1440, 900}) { // visibleFrame under a 25 pt menu bar
		t.Fatalf("visible: %+v", r)
	}
	r := mxFlip(1440, 300, 1920, 1080, 900)
	if r != (iRect{1440, -480, 3360, 600}) {
		t.Fatalf("second: %+v", r)
	}
	if x, y, w, h := mxUnflip(r, 900); x != 1440 || y != 300 || w != 1920 || h != 1080 {
		t.Fatalf("unflip: %v %v %v %v", x, y, w, h)
	}
}

func TestMxScreenNames(t *testing.T) {
	got := mxScreenNames([]string{"Built-in Retina Display", "DELL U2720Q", "dell u2720q", ""}, []uint64{1, 5, 7, 9})
	want := []string{"Built-in Retina Display", "DELL U2720Q (5)", "dell u2720q (7)", "Display 9"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// The media island on a Mac display: top-centre under the menu bar by default, a saved spot round-trips through
// posOf, and the call island pushes it away.
func TestMxMediaPlacement(t *testing.T) {
	mon := islandMonitor{Name: "Built-in", Bounds: mxFlip(0, 0, 1512, 982, 982), Work: mxFlip(0, 0, 1512, 944, 982), DPI: 96, Primary: true}
	mons := []islandMonitor{mon}
	r, _, dragged := placePill(mons, nil, mxMediaCmpW, mxMediaCmpH, mxMediaExpH)
	if dragged || r.T != 38+pillMargin || r.cx() != 756 || r.w() != mxMediaCmpW {
		t.Fatalf("default: %+v", r)
	}
	low := iRect{100, 890, 100 + mxMediaExpW, 890 + mxMediaExpH} // within the snap distance of the bottom
	p := posOf(snapPill(low, mon), mon, mxMediaExpH)
	back, _, ok := placePill(mons, &p, mxMediaExpW, mxMediaExpH, mxMediaExpH)
	if !ok || back.B != mon.Work.B-pillMargin || back.L != 100 {
		t.Fatalf("saved: %+v from %+v", back, p)
	}
}

func TestMxMediaButtons(t *testing.T) {
	it := &MediaIslandItem{Playing: true, CanNext: true}
	acts := func(bs []mxBtn) (out []string) {
		for _, b := range bs {
			out = append(out, b.Act+":"+b.Symbol)
		}
		return out
	}
	if got := acts(mxMediaButtons(it, true)); !slices.Equal(got, []string{model.MediaPlayPause + ":pause.fill", model.MediaNext + ":forward.fill"}) {
		t.Fatalf("expanded: %q", got)
	}
	it.Playing, it.CanPrev = false, true
	if got := acts(mxMediaButtons(it, false)); !slices.Equal(got, []string{model.MediaPlayPause + ":play.fill"}) {
		t.Fatalf("compact: %q", got)
	}
	if got := mxMediaButtons(it, true); len(got) != 3 || got[0].Act != model.MediaPrevious || got[1].Style != mxBig {
		t.Fatalf("expanded paused: %+v", got)
	}
	if s := mxMediaSub(&MediaIslandItem{Artist: "Muse", Device: "Pixel 8"}); s != "Paused · Muse · on Pixel 8" {
		t.Fatalf("sub: %q", s)
	}
}

func btnActs(bs []mxBtn) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Act)
	}
	return out
}

func TestMxCallButtons(t *testing.T) {
	cases := []struct {
		call IslandCall
		host bool
		want []string
	}{
		{IslandCall{State: "ringing", Incoming: true}, true, []string{CallDecline, CallAnswerPhone, "close"}},
		{IslandCall{State: "active"}, true, []string{CallHangup, "close"}},
		{IslandCall{State: "answering"}, true, []string{CallHangup, "close"}},
	}
	for _, tc := range cases {
		c := &mxCard{IslandCall: tc.call, kind: mxKind(tc.call)}
		if got := btnActs(mxCallButtons(c, tc.host)); !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.call, got, tc.want)
		}
	}
	ended := &mxCard{IslandCall: IslandCall{Number: "+1555"}, kind: mxEnded}
	if got := btnActs(mxCallButtons(ended, true)); !slices.Equal(got, []string{CallText, "call_back"}) {
		t.Errorf("ended: %q", got)
	}
	if got := mxCallButtons(ended, false); got != nil {
		t.Errorf("ended without host: %+v", got)
	}
	dial := &mxCard{kind: mxDial, dial: &mxDialing{phones: []IslandPhone{{ID: "a", Name: "S24"}}}}
	if got := mxCallButtons(dial, true); !slices.Equal(btnActs(got), []string{CallDialPhone, "dial_cancel"}) || got[0].Style != mxGreen {
		t.Errorf("dial: %+v", got)
	}
}

func TestMxCallsLifecycle(t *testing.T) {
	t0 := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	var s mxCalls
	hidden := map[string]int{}
	ring := IslandCall{PhoneID: "p1", Phone: "S24", Caller: "Mom", Number: "+1555", State: "ringing", Incoming: true}
	s.refresh(t0, []IslandCall{ring}, nil, nil, hidden, false, true)
	if len(s.visible()) != 1 || s.cards[0].kind != mxRinging {
		t.Fatalf("ringing: %+v", s.cards)
	}
	if sub, _ := mxCallSub(&s.cards[0], t0); sub != "Incoming call · S24" {
		t.Fatalf("sub: %q", sub)
	}
	// answered on the phone: same pill, on phone, with a timer
	on := ring
	on.State, on.Since = "active", t0
	s.refresh(t0.Add(time.Second), []IslandCall{on}, nil, nil, hidden, false, true)
	if s.cards[0].kind != mxOnPhone || s.cards[0].key != "c|p1" {
		t.Fatalf("on phone: %+v", s.cards[0])
	}
	if sub, _ := mxCallSub(&s.cards[0], t0.Add(75*time.Second)); sub != "01:15 · on S24" {
		t.Fatalf("timer: %q", sub)
	}
	if d := s.next(t0.Add(1500 * time.Millisecond)); d <= 0 || d > time.Second {
		t.Fatalf("timer tick: %v", d)
	}
	// ended: shows 2 s (longer while hovered), then goes
	s.refresh(t0.Add(4*time.Minute), nil, nil, nil, hidden, false, true)
	if len(s.cards) != 1 || s.cards[0].kind != mxEnded {
		t.Fatalf("ended: %+v", s.cards)
	}
	if sub, _ := mxCallSub(&s.cards[0], t0); sub != "Call ended · 04:00" {
		t.Fatalf("ended sub: %q", sub)
	}
	s.refresh(t0.Add(4*time.Minute+3*time.Second), nil, nil, nil, hidden, true, true)
	if len(s.cards) != 1 {
		t.Fatal("hovered ended pill went")
	}
	s.refresh(t0.Add(4*time.Minute+3*time.Second), nil, nil, nil, hidden, false, true)
	if len(s.cards) != 0 {
		t.Fatalf("ended pill stayed: %+v", s.cards)
	}

	// a declined call reads Declined; a hidden one stays hidden until it ends
	s.refresh(t0, []IslandCall{ring}, nil, nil, hidden, false, true)
	s.cards[0].busy = CallDecline
	s.refresh(t0, []IslandCall{ring}, nil, []mxDone{{key: "c|p1", act: CallDecline}}, hidden, false, true)
	s.refresh(t0.Add(time.Second), nil, nil, nil, hidden, false, true)
	if sub, _ := mxCallSub(&s.cards[0], t0); sub != "Declined" {
		t.Fatalf("declined: %q", sub)
	}
	ring2 := ring
	ring2.PhoneID = "p2"
	t1 := t0.Add(10 * time.Second) // the declined pill has gone
	s.refresh(t1, []IslandCall{ring2}, nil, nil, hidden, false, true)
	hidden["c|p2"] = mxRinging
	if mxWants([]IslandCall{ring2}, hidden, false) {
		t.Fatal("a hidden ringing call wants the island")
	}
	s.refresh(t1, []IslandCall{ring2}, nil, nil, hidden, false, true)
	if len(s.visible()) != 0 {
		t.Fatalf("hidden pill shows: %+v", s.cards)
	}
	if mxWants(nil, hidden, false) || len(hidden) != 0 {
		t.Fatal("hidden entries of gone calls stay")
	}
}

func TestMxDialFlow(t *testing.T) {
	t0 := time.Now()
	var s mxCalls
	d := &mxDialing{number: "+1 555 0100", phones: []IslandPhone{{ID: "a", Name: "S24"}, {ID: "b", Name: "Pixel"}}, seq: 1}
	if !mxWants(nil, map[string]int{}, true) {
		t.Fatal("a dial prompt wants the island")
	}
	s.refresh(t0, nil, d, nil, nil, false, true)
	if len(s.cards) != 1 || s.cards[0].kind != mxDial {
		t.Fatalf("dial: %+v", s.cards)
	}
	c := &s.cards[0]
	if mxCallTitle(c) != "+1 555 0100" {
		t.Fatalf("title %q", mxCallTitle(c))
	}
	if sub, _ := mxCallSub(c, t0); sub != "Call from S24 ▾" {
		t.Fatalf("sub %q", sub)
	}
	c.dialPhone++
	if ph, _ := mxDialPhone(c); ph.ID != "b" {
		t.Fatalf("next phone: %+v", ph)
	}
	// a failed call keeps the prompt with the error; a placed one goes
	c.busy = CallDialPhone
	if placed := s.refresh(t0, nil, d, []mxDone{{key: c.key, act: CallDialPhone, err: "phone offline"}}, nil, false, true); placed != nil {
		t.Fatal("failed dial reported placed")
	}
	if sub, isErr := mxCallSub(&s.cards[0], t0); !isErr || sub != "phone offline" {
		t.Fatalf("error: %q", sub)
	}
	if placed := s.refresh(t0, nil, d, []mxDone{{key: s.cards[0].key, act: CallDialPhone}}, nil, false, true); placed != d {
		t.Fatal("placed dial not reported")
	}
	if len(s.visible()) != 0 {
		t.Fatalf("placed dial still shows: %+v", s.cards)
	}
	s.refresh(t0, nil, nil, nil, nil, false, true)
	if len(s.cards) != 0 {
		t.Fatalf("cards left: %+v", s.cards)
	}
}

func TestMxImages(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for i := range src.Pix {
		src.Pix[i] = 0x80
	}
	src.Set(0, 0, color.RGBA{255, 0, 0, 255})
	out, err := png.Decode(bytes.NewReader(mxArtPNG(src, 16)))
	if err != nil || out.Bounds().Dx() != 16 || out.Bounds().Dy() != 16 {
		t.Fatalf("art: %v %v", err, out)
	}
	if mxArtPNG(nil, 16) != nil {
		t.Fatal("no art, no PNG")
	}
}

func TestMxInitial(t *testing.T) {
	for in, want := range map[string]string{"mom": "M", "Élodie": "É", "+1 555": "", "": "", "  bob": "B"} {
		if got := mxInitial(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestMxSettingsRows(t *testing.T) {
	sel := func(rows []mxPrefRow) (out []string) {
		for _, r := range rows {
			for _, c := range r.Chips {
				if c.Style == mxOn {
					out = append(out, r.Label+"="+c.Title)
				}
			}
		}
		return out
	}
	rows := mxSettingsRows(DefaultIslandPrefs)
	want := []string{"Hide after=10 s", "Calls=Keep showing", "Pop up on new songs=On", "Open from the screen edge=On",
		"Opening=Swell", "Position=Centre", "Shortcuts=On"}
	if got := sel(rows); !slices.Equal(got, want) {
		t.Fatalf("defaults: %q", got)
	}
	if len(rows[0].Chips) != 5 || rows[0].Chips[4].Title != "Never" {
		t.Fatalf("hide after chips: %+v", rows[0].Chips)
	}
	p := DefaultIslandPrefs
	if r := rows[4]; r.Label != "Opening" || len(r.Chips) != 4 || r.Chips[0].Title != "Classic" || r.Chips[1].Title != "Swell" ||
		r.Chips[2].Title != "Bouncy" || r.Chips[3].Title != "Snappy" {
		t.Fatalf("opening chips: %+v", r)
	}
	if r := rows[5]; r.Label != "Position" || len(r.Chips) != 3 || r.Chips[0].Title != "Centre" || r.Chips[1].Title != "Left" ||
		r.Chips[2].Title != "Right" || r.Chips[1].Act != "side:left" {
		t.Fatalf("position chips: %+v", r)
	}
	for _, act := range []string{"hide_after:0", "call_hide_after:10", "pop_up:0", "reveal:0", "opening:snappy", "side:right", "shortcuts:0"} {
		var ok bool
		if p, ok = mxApplyPref(p, act); !ok {
			t.Fatalf("%s not applied", act)
		}
	}
	if p.HideAfter != 0 || p.CallHideAfter != 10*time.Second || p.PopUp || !p.Bar || p.Reveal || p.Shortcuts || !p.On ||
		p.Opening != "snappy" || p.Side != "right" {
		t.Fatalf("applied: %+v", p)
	}
	want = []string{"Hide after=Never", "Calls=Fold after 10 s", "Pop up on new songs=Off", "Open from the screen edge=Off",
		"Opening=Snappy", "Position=Right", "Shortcuts=Off"}
	if got := sel(mxSettingsRows(p)); !slices.Equal(got, want) {
		t.Fatalf("changed: %q", got)
	}
	// every chip's act applies; other acts don't
	for _, r := range rows {
		for _, c := range r.Chips {
			if _, ok := mxApplyPref(DefaultIslandPrefs, c.Act); !ok {
				t.Errorf("chip %q (%s) doesn't apply", c.Title, c.Act)
			}
		}
	}
	for _, act := range []string{"settings", "on:1", "bar:0", "hide_after:-1", "hide_after:x", "opening:glow", "opening:instant", "opening:1",
		"side:", "side:top", "side:Left",
		model.MediaNext} {
		if _, ok := mxApplyPref(DefaultIslandPrefs, act); ok {
			t.Errorf("%q applied", act)
		}
	}
}

// Shortcut actions retain their feedback.
func TestMxShortcutRow(t *testing.T) {
	lock := IslandShortcut{ID: "a", Label: "Lock", Icon: "lock", Sub: "Office PC", Hold: true}
	b := mxScButton(lock, scIdle)
	if b.Act != "sc:a" || mxScID(b.Act) != "a" || b.Symbol != "lock.fill" || b.Style != mxNeutral ||
		b.Tip != "Lock — Office PC (click twice to run)" {
		t.Fatalf("idle: %+v", b)
	}
	if b := mxScButton(lock, scArmed); b.Style != mxRed || b.Symbol != "lock.fill" || b.Tip != "Click again to run" {
		t.Fatalf("armed: %+v", b)
	}
	if b := mxScButton(lock, scOK); b.Style != mxGreen || b.Symbol != "checkmark" {
		t.Fatalf("ok: %+v", b)
	}
	if b := mxScButton(lock, scFailed); b.Style != mxRed || b.Symbol != "xmark" {
		t.Fatalf("failed: %+v", b)
	}
	if b := mxScButton(IslandShortcut{ID: "b", Icon: "nope"}, scRunning); b.Symbol != islandSymbolDefault || b.Tip != "Shortcut" {
		t.Fatalf("unknown: %+v", b)
	}
	if m := mxScMoreButton(scIdle); m.Act != "sc_more" || mxScID(m.Act) != "" || m.Symbol != "ellipsis" {
		t.Fatalf("more: %+v", m)
	}
	if mxScID(model.MediaNext) != "" || mxScTitle(IslandShortcut{Label: "Mute"}) != "Mute" {
		t.Fatal("id / title")
	}
}

func TestMxZoneRest(t *testing.T) {
	t0 := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	ms := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }
	dwell := 100 // SPEC 6: the Mac's rest
	var z mxZone
	// tucked away: the pointer has to rest in the hover area before it counts
	z.at(ms(0), true, true)
	if z.on() || z.restLeft(ms(0)) != ms(dwell).Sub(t0) {
		t.Fatalf("tucked away: on %v, rest left %v", z.on(), z.restLeft(ms(0)))
	}
	if !z.resting() {
		t.Fatal("no rest runs after first contact (the notch swells while it does)")
	}
	if z.rested(ms(dwell-1), true) || z.on() || z.restLeft(ms(dwell-1)) != time.Millisecond {
		t.Fatal("counted before the rest ended")
	}
	if !z.rested(ms(dwell), true) || !z.on() || z.restLeft(ms(dwell)) != 0 {
		t.Fatal("didn't count after the rest")
	}
	if z.resting() {
		t.Fatal("still resting once it counts")
	}
	z.at(ms(dwell+500), false, true)
	if z.on() {
		t.Fatal("still counts after leaving the hover area")
	}
	// passing through doesn't open it
	z.at(ms(1000), true, true)
	z.at(ms(1050), false, true)
	if z.resting() {
		t.Fatal("still resting after the pointer left (the notch springs back)")
	}
	if z.restLeft(ms(1050)) != 0 || z.rested(ms(1000+dwell), true) || z.on() {
		t.Fatal("a pass-through counted")
	}
	// the rest ends but the pointer already left without an exit (the read at the rest's end says so)
	z.at(ms(2000), true, true)
	if z.rested(ms(2000+dwell), false) || z.on() {
		t.Fatal("counted with the pointer gone")
	}
	z.at(ms(2500), true, true) // so the next enter starts a new rest
	if z.restLeft(ms(2500)) != ms(dwell).Sub(t0) {
		t.Fatal("a later enter didn't rest")
	}
	// while the card shows (a peek, the open card, a close running) it counts at once
	z.reset()
	z.at(ms(3000), true, false)
	if !z.on() || z.restLeft(ms(3000)) != 0 {
		t.Fatal("didn't count at once while the card shows")
	}
	z.reset()
	if z.on() {
		t.Fatal("counts after a reset")
	}
}

// The hover area counts in every state (SPEC 4): a peek with the pointer resting in the hover area stays past
// hideAfter, and closes the stay after the pointer leaves it.
func TestMxZoneKeepsPeek(t *testing.T) {
	t0 := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	m := mediaMachine{mac: true}
	var z mxZone
	m.setPrefs(DefaultIslandPrefs) // hideAfter 10 s
	m.feed(at(0), &MediaIslandItem{DeviceID: "ph1", Title: "A", Playing: true, Start: 1})
	if m.phase(at(0)) != phaseExpanded {
		t.Fatal("no peek")
	}
	z.at(at(time.Second), true, false) // the peeking card shows: no rest
	m.pointer(at(time.Second), z.on())
	if p := m.phase(at(30 * time.Second)); p != phaseExpanded {
		t.Fatalf("the peek ran out under the pointer: phase %d", p)
	}
	z.at(at(30*time.Second), false, false)
	m.pointer(at(30*time.Second), z.on())
	stay := 550 * time.Millisecond // SPEC 6: the Mac's stay
	if p := m.phase(at(30*time.Second + stay - time.Millisecond)); p != phaseExpanded {
		t.Fatalf("closed before the stay: phase %d", p)
	}
	if p := m.phase(at(30*time.Second + stay)); p != phaseHidden {
		t.Fatalf("didn't close after the stay: phase %d", p)
	}
}

func TestMxQuiet(t *testing.T) {
	mon := islandMonitor{Bounds: iRect{0, 0, 1512, 982}, Work: iRect{0, 38, 1512, 926}, DPI: 96, Primary: true}
	other := islandMonitor{Bounds: iRect{1512, 0, 3432, 1080}, Work: iRect{1512, 25, 3432, 1080}, DPI: 96}
	zoomed := iRect{0, 38, 1512, 926}
	full := iRect{0, 0, 1512, 982}
	notch := iRect{0, 38, 1512, 982} // a full-screen app below the notch
	if mxQuiet(0, []iRect{zoomed}, true, mon) {
		t.Fatal("a zoomed window is quiet")
	}
	if !mxQuiet(0, []iRect{zoomed, full}, true, mon) {
		t.Fatal("a window over the whole display isn't quiet")
	}
	if mxQuiet(0, []iRect{notch}, true, mon) || !mxQuiet(mxPresFullScreen, []iRect{notch}, true, mon) {
		t.Fatal("full screen below the notch")
	}
	if mxQuiet(mxPresFullScreen, []iRect{notch}, true, other) {
		t.Fatal("full screen on another display is quiet")
	}
	if !mxQuiet(mxPresHideMenuBar, nil, false, mon) || mxQuiet(0, nil, false, mon) {
		t.Fatal("no window list")
	}
}

func TestMxSwipe(t *testing.T) {
	if mxSwipeOffset(0) != 0 || mxSwipeOffset(40) != 40 {
		t.Fatal("follows the mouse")
	}
	if mxSwipeAlpha(0, 84) != 1 || mxSwipeAlpha(42, 84) != 0.5 || mxSwipeAlpha(500, 84) > 0.11 {
		t.Fatal("alpha")
	}
}

func TestMxFold(t *testing.T) {
	t0 := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	at := func(s float64) time.Time { return t0.Add(time.Duration(s * float64(time.Second))) }
	ring := []mxCard{{key: "c|p1", kind: mxRinging, IslandCall: IslandCall{State: "ringing"}}}
	vis := []int{0}
	var f mxFold
	after := 10 * time.Second
	f.see(at(0), mxFoldSig(ring, vis))
	can := mxCanFold(ring, vis)
	if !can || f.folded(at(9), after, can) || !f.folded(at(10), after, can) {
		t.Fatal("ringing call doesn't fold after 10 s")
	}
	if f.folded(at(60), 0, can) {
		t.Fatal("folds with callHideAfter 0")
	}
	if d := f.next(at(4), after, can); d != 6*time.Second {
		t.Fatalf("next: %v", d)
	}
	// the mouse unfolds it while it stays; it refolds mxLeave after it left
	f.pointer(at(20), true)
	if f.folded(at(30), after, can) || f.next(at(30), after, can) != 0 {
		t.Fatal("folded under the mouse")
	}
	f.pointer(at(30), false)
	if f.folded(at(30.5), after, can) || !f.folded(at(30.7), after, can) {
		t.Fatal("refold after the mouse left")
	}
	// answered: a meaningful change restarts the countdown; the timer ticking (same sig) doesn't
	on := []mxCard{{key: "c|p1", kind: mxOnPhone, IslandCall: IslandCall{State: "active"}}}
	f.see(at(40), mxFoldSig(on, vis))
	if f.folded(at(45), after, true) || !f.folded(at(50), after, true) {
		t.Fatal("answered call")
	}
	f.see(at(55), mxFoldSig(on, vis))
	if !f.folded(at(55), after, true) {
		t.Fatal("same calls restarted the countdown")
	}
	on[0].err = "couldn't hang up"
	if f.see(at(56), mxFoldSig(on, vis)); f.folded(at(57), after, true) {
		t.Fatal("a failed action didn't unfold it")
	}
	// never the ended pill or a dial prompt
	ended := []mxCard{on[0], {key: "e|p1|1", kind: mxEnded}}
	if mxCanFold(ended, []int{0, 1}) || mxCanFold([]mxCard{{kind: mxDial}}, vis) || mxCanFold(nil, nil) {
		t.Fatal("ended / dial / nothing folds")
	}
	mons := []islandMonitor{{Bounds: iRect{0, 0, 1440, 900}, Work: iRect{0, 25, 1440, 900}, DPI: 96, Primary: true}}
	if b := mxWingsRect(mxTuckOf(mons[0], ""), mxWingsW); b != (iRect{595, 0, 845, 25}) {
		t.Fatalf("folded: %+v, want 250 × 25 wings at the top centre", b)
	}
}
