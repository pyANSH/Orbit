// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"strings"
	"testing"
	"time"

	"orbit/internal/model"
)

func TestMediaMachine(t *testing.T) {
	t0 := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	var m mediaMachine
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	want := func(d time.Duration, p islandPhase) {
		t.Helper()
		if got := m.phase(at(d)); got != p {
			t.Fatalf("at %v: phase %d, want %d", d, got, p)
		}
	}
	if m.phase(t0) != phaseHidden || m.next(t0) != 0 || m.wantWindow(t0) {
		t.Fatal("an island that is off shows")
	}
	m.setPrefs(DefaultIslandPrefs) // hideAfter 10 s, bar, reveal, pop up
	want(0, phaseBar)              // nothing playing: the bar
	if !m.wantWindow(t0) {
		t.Fatal("the bar needs its window")
	}
	play := &MediaIslandItem{DeviceID: "ph1", Title: "A", Playing: true, Start: 1}
	m.feed(at(0), play)
	want(0, phaseExpanded) // a play-start peeks …
	if n := m.next(at(0)); n != 10*time.Second {
		t.Fatalf("next: %v", n)
	}
	want(9*time.Second, phaseExpanded)
	want(10*time.Second, phaseBar)   // … for hideAfter, then tucks into the bar
	m.feed(at(11*time.Second), play) // the same item again: no new peek
	want(11*time.Second, phaseBar)

	// the mouse opens it (bar or edge); it stays while the mouse does and 0.7 s after
	m.pointer(at(12*time.Second), true)
	want(60*time.Second, phaseExpanded)
	m.pointer(at(60*time.Second), false)
	want(60*time.Second+600*time.Millisecond, phaseExpanded)
	want(60*time.Second+700*time.Millisecond, phaseBar)

	// hovering a peek pauses it; leaving gives it the same moment
	two := *play
	two.Start = 2
	m.feed(at(70*time.Second), &two)
	m.pointer(at(75*time.Second), true)
	want(90*time.Second, phaseExpanded)
	m.pointer(at(90*time.Second), false)
	want(90*time.Second+700*time.Millisecond, phaseBar)

	// × (or a swipe): back to the bar at once; the mouse still on it doesn't reopen it until it left
	three := *play
	three.Start = 3
	m.feed(at(100*time.Second), &three)
	m.pointer(at(101*time.Second), true)
	m.dismiss()
	want(101*time.Second, phaseBar)
	m.pointer(at(101*time.Second), true)
	want(102*time.Second, phaseBar)
	m.pointer(at(103*time.Second), false)
	m.pointer(at(104*time.Second), true) // back again: opens
	want(104*time.Second, phaseExpanded)
	m.pointer(at(105*time.Second), false)
	want(106*time.Second, phaseBar)

	// settings: open until Done, or 1.5 s after the mouse left
	m.pointer(at(110*time.Second), true)
	m.openSettings(at(110*time.Second), true)
	want(111*time.Second, phaseSettings)
	m.pointer(at(112*time.Second), false)
	want(113*time.Second, phaseSettings)
	want(113*time.Second+500*time.Millisecond, phaseBar)
	m.pointer(at(114*time.Second), true)
	want(114*time.Second, phaseExpanded) // reopening shows the card, not the settings
	m.openSettings(at(115*time.Second), true)
	m.openSettings(at(116*time.Second), false) // Done
	want(116*time.Second, phaseExpanded)       // the mouse is still there
	m.pointer(at(117*time.Second), false)

	// no bar: hidden, but the window stays to watch the edge; neither: no window
	p := DefaultIslandPrefs
	p.Bar = false
	m.setPrefs(p)
	want(120*time.Second, phaseHidden)
	if !m.wantWindow(at(120 * time.Second)) {
		t.Fatal("reveal needs the window")
	}
	p.Reveal = false
	m.setPrefs(p)
	if m.wantWindow(at(120 * time.Second)) {
		t.Fatal("no bar, no reveal, nothing to show: a window")
	}

	// pop up off: a new song doesn't open it
	p = DefaultIslandPrefs
	p.PopUp = false
	m.setPrefs(p)
	four := *play
	four.Start = 4
	m.feed(at(130*time.Second), &four)
	want(130*time.Second, phaseBar)

	// full screen: no peek, no bar; the mouse on it (if it got there) still works
	m.setPrefs(DefaultIslandPrefs)
	m.setQuiet(true)
	five := *play
	five.Start = 5
	m.feed(at(140*time.Second), &five)
	want(140*time.Second, phaseHidden)
	m.setQuiet(false)
	want(141*time.Second, phaseBar)

	// hideAfter 0 (keep showing): the card for 6 s, then the compact pill while it plays; paused, it hides 30 s later
	p = DefaultIslandPrefs
	p.HideAfter = 0
	m.setPrefs(p)
	six := *play
	six.Start = 6
	m.feed(at(150*time.Second), &six)
	want(155*time.Second, phaseExpanded)
	want(156*time.Second, phaseCompact)
	paused := six
	paused.Playing = false
	m.feed(at(160*time.Second), &paused)
	want(189*time.Second, phaseCompact)
	if n := m.next(at(160 * time.Second)); n != islandIdleHide {
		t.Fatalf("idle next: %v", n)
	}
	want(190*time.Second, phaseBar)
	m.feed(at(191*time.Second), &paused)
	want(191*time.Second, phaseBar) // stays tucked away while paused
	m.dismiss()                     // × on a kept pill: the bar until the next song
	seven := *play
	seven.Start = 7
	m.feed(at(200*time.Second), &seven)
	want(207*time.Second, phaseCompact)
	m.dismiss()
	want(208*time.Second, phaseBar)

	// nothing to show any more: the bar; off: nothing
	m.feed(at(210*time.Second), nil)
	want(210*time.Second, phaseBar)
	m.setPrefs(IslandPrefs{})
	want(210*time.Second, phaseHidden)
}

func TestEdgeDwellAndSwipe(t *testing.T) {
	t0 := time.Now()
	var e edgeDwell
	if e.sample(t0, true) || e.sample(t0.Add(150*time.Millisecond), true) {
		t.Fatal("opened before the dwell")
	}
	if !e.sample(t0.Add(200*time.Millisecond), true) {
		t.Fatal("didn't open after the dwell")
	}
	if e.sample(t0.Add(210*time.Millisecond), false) || e.sample(t0.Add(220*time.Millisecond), true) {
		t.Fatal("leaving didn't restart the dwell")
	}
	if !swipeAway(-24, true, 96) || swipeAway(-23, true, 96) || swipeAway(30, true, 96) || !swipeAway(36, false, 144) {
		t.Fatal("swipe thresholds")
	}
	if swipeToward(10, true) != 0 || swipeToward(-10, true) != 10 || swipeToward(10, false) != 10 {
		t.Fatal("swipeToward")
	}
}

func TestRevealZone(t *testing.T) {
	m := testMons[0]
	z := revealZone(m, nil, false, 420)
	if z != (iRect{750, 0, 1170, 3}) {
		t.Fatalf("top: %+v", z)
	}
	z = revealZone(m, &IslandPos{Monitor: m.Name, X: 0.05, Y: 1}, true, 420)
	if z != (iRect{0, 1037, 306, 1040}) {
		t.Fatalf("bottom left, clipped to the display: %+v", z)
	}
}

func TestSnoozeTomorrow(t *testing.T) {
	loc := time.FixedZone("IST", 5*3600+1800)
	for _, c := range []struct{ now, want time.Time }{
		{time.Date(2026, 11, 4, 15, 0, 0, 0, loc), time.Date(2026, 11, 5, 7, 0, 0, 0, loc)},
		{time.Date(2026, 11, 30, 23, 59, 0, 0, loc), time.Date(2026, 12, 1, 7, 0, 0, 0, loc)},
		{time.Date(2026, 11, 4, 2, 0, 0, 0, loc), time.Date(2026, 11, 4, 7, 0, 0, 0, loc)}, // the night: this morning
		{time.Date(2026, 11, 4, 7, 30, 0, 0, loc), time.Date(2026, 11, 5, 7, 0, 0, 0, loc)},
	} {
		if got := snoozeTomorrow(c.now); !got.Equal(c.want) {
			t.Errorf("%v: %v, want %v", c.now, got, c.want)
		}
	}
}

var testMons = []islandMonitor{
	{Name: `\\.\DISPLAY1`, Bounds: iRect{0, 0, 1920, 1080}, Work: iRect{0, 0, 1920, 1040}, DPI: 96, Primary: true},
	{Name: `\\.\DISPLAY2`, Bounds: iRect{1920, -200, 1920 + 2560, -200 + 1440}, Work: iRect{1920, -200, 1920 + 2560, -200 + 1440}, DPI: 144},
}

func TestPlacePill(t *testing.T) {
	// no position: primary, top-centre, the call island's margin
	r, mon, dragged := placePill(testMons, nil, 248, 40, 76)
	if dragged || mon.Name != `\\.\DISPLAY1` || r != (iRect{836, 10, 1084, 50}) {
		t.Fatalf("default: %+v %s %v", r, mon.Name, dragged)
	}
	// a monitor that is gone → the same
	if r2, _, dragged := placePill(testMons, &IslandPos{Monitor: `\\.\DISPLAY9`, X: 0.1, Y: 0.9}, 248, 40, 76); dragged || r2 != r {
		t.Fatalf("missing monitor: %+v", r2)
	}
	if r2, _, _ := placePill(nil, nil, 248, 40, 76); r2.T != 10 || r2.cx() != 640 {
		t.Fatalf("no monitors at all: %+v", r2)
	}
	// on the 150 % monitor: sizes scale, hanging from the top edge
	pos := &IslandPos{Monitor: `\\.\display2`, X: 0.5, Y: 0.25}
	exp, mon, dragged := placePill(testMons, pos, 392, 76, 76)
	if !dragged || mon.DPI != 144 || exp.w() != 588 || exp.h() != 114 || exp.cx() != 1920+1280 || exp.T != -200+15 {
		t.Fatalf("display2 expanded: %+v", exp)
	}
	cmp, _, _ := placePill(testMons, pos, 248, 40, 76)
	if cmp.T != exp.T || cmp.h() != 60 {
		t.Fatalf("compact keeps the top edge: %+v vs %+v", cmp, exp)
	}
	// lower half: bottom-anchored
	pos = &IslandPos{Monitor: `\\.\DISPLAY1`, X: 0.5, Y: 0.9}
	exp, _, _ = placePill(testMons, pos, 392, 76, 76)
	cmp, _, _ = placePill(testMons, pos, 248, 40, 76)
	if cmp.B != exp.B {
		t.Fatalf("compact keeps the bottom edge: %+v vs %+v", cmp, exp)
	}
	// always inside the work area
	if r, _, _ := placePill(testMons, &IslandPos{Monitor: `\\.\DISPLAY1`, X: 1, Y: 1}, 392, 76, 76); r.R != 1920 || r.B != 1030 {
		t.Fatalf("clamped: %+v", r)
	}
	// round trip through posOf
	for _, p := range []IslandPos{{`\\.\DISPLAY1`, 0.3, 0}, {`\\.\DISPLAY2`, 0.7, 1}, {`\\.\DISPLAY2`, 0.5, 0}} {
		r, mon, _ := placePill(testMons, &p, 392, 76, 76)
		back := posOf(r, mon, 76)
		r2, _, _ := placePill(testMons, &back, 392, 76, 76)
		if back.Monitor != p.Monitor || abs(r2.L-r.L) > 1 || abs(r2.T-r.T) > 1 {
			t.Errorf("round trip %+v → %+v → %+v vs %+v", p, back, r2, r)
		}
	}
}

func abs(v int32) int32 { return max(v, -v) }

func TestSnapPill(t *testing.T) {
	m := testMons[0]
	// near the top and the centre: exactly there
	if r := snapPill(iRect{780, 25, 1172, 101}, m); r != (iRect{764, 10, 1156, 86}) {
		t.Fatalf("top centre: %+v", r)
	}
	// near the bottom (work area minus the margin)
	if r := snapPill(iRect{100, 940, 492, 1016}, m); r.B != 1030 || r.L != 100 {
		t.Fatalf("bottom: %+v", r)
	}
	// in the middle of the display: the nearer edge
	if r := snapPill(iRect{100, 400, 492, 476}, m); r != (iRect{100, 10, 492, 86}) {
		t.Fatalf("upper half: %+v", r)
	}
	if r := snapPill(iRect{100, 600, 492, 676}, m); r != (iRect{100, 954, 492, 1030}) {
		t.Fatalf("lower half: %+v", r)
	}
	// off the work area: pulled in
	if r := snapPill(iRect{-50, 500, 342, 576}, m); r.L != 0 {
		t.Fatalf("pulled in: %+v", r)
	}
	// 24 logical px are 36 device px at 150 %
	m2 := testMons[1]
	top := m2.Work.T + pxAt(pillMargin, m2.DPI)
	if r := snapPill(iRect{2000, top + 35, 2300, top + 95}, m2); r.T != top {
		t.Fatalf("150%% snap: %+v", r)
	}
	if r := snapPill(iRect{2600, top + 40, 2900, top + 100}, m2); r.L != 2600 {
		t.Fatalf("150%% no centre snap: %+v", r)
	}
}

func TestWithCall(t *testing.T) {
	m := testMons[0]
	call := iRect{726, 10, 1194, 74}
	pill := iRect{836, 10, 1084, 50}
	if r, ok := withCall(pill, iRect{}, m); !ok || r != pill {
		t.Fatal("no call: moved")
	}
	if _, ok := withCall(pill, call, m); ok {
		t.Fatal("under a call: shown (it must hide at its spot, not move down)")
	}
	bar := iRect{936, 4, 984, 10} // the tucked-away bar right above the call pill
	if _, ok := withCall(bar, call, m); ok {
		t.Fatal("bar touching the call: shown")
	}
	side := iRect{100, 10, 348, 50} // dragged along the top edge, clear of the call
	if r, ok := withCall(side, call, m); !ok || r != side {
		t.Fatal("beside the call: moved")
	}
	low := iRect{726, 1000, 1194, 1040}
	if r, ok := withCall(low, call, m); !ok || r != low {
		t.Fatal("bottom edge: moved")
	}
}

func TestMonitorAt(t *testing.T) {
	if m := monitorAt(testMons, 2500, 0); m.Name != `\\.\DISPLAY2` {
		t.Fatalf("inside: %s", m.Name)
	}
	if m := monitorAt(testMons, 5000, 100); m.Name != `\\.\DISPLAY2` {
		t.Fatalf("nearest: %s", m.Name)
	}
	if m := monitorAt(testMons, -400, 500); m.Name != `\\.\DISPLAY1` {
		t.Fatalf("nearest left: %s", m.Name)
	}
}

func pngURI(t *testing.T, w, h int, c color.Color) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestDecodeArt(t *testing.T) {
	red := color.RGBA{255, 0, 0, 255}
	img := decodeArt(pngURI(t, 4, 2, red))
	if img == nil || img.Bounds().Dx() != 4 {
		t.Fatal("png art not decoded")
	}
	px := artPixels(img, 2) // centre-cropped to 2×2, all red
	if len(px) != 4 || px[0] != 0xFF0000 || px[3] != 0xFF0000 {
		t.Fatalf("pixels: %x", px)
	}
	for name, uri := range map[string]string{
		"svg":     "data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=",
		"garbage": "data:image/jpeg;base64,!!!",
		"not img": "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("hello")),
		"huge":    pngURI(t, 2000, 1, red),
		"long":    "data:image/png;base64," + strings.Repeat("A", maxIslandArt),
		"empty":   "",
	} {
		if decodeArt(uri) != nil {
			t.Errorf("%s decoded", name)
		}
	}
	if artPixels(nil, 4) != nil || artPixels(img, 0) != nil {
		t.Fatal("artPixels without input")
	}
}

func TestMediaProgress(t *testing.T) {
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	it := &MediaIslandItem{Playing: true, PositionMs: 30000, DurationMs: 120000, At: now.Add(-30 * time.Second)}
	if p, ok := mediaProgress(it, now); !ok || p != 0.5 {
		t.Fatalf("playing: %v %v", p, ok)
	}
	it.Playing = false
	if p, _ := mediaProgress(it, now); p != 0.25 {
		t.Fatalf("paused: %v", p)
	}
	it.PositionMs = 500000
	if p, _ := mediaProgress(it, now); p != 1 {
		t.Fatalf("past the end: %v", p)
	}
	if _, ok := mediaProgress(&MediaIslandItem{}, now); ok {
		t.Fatal("no duration: progress")
	}
}

func TestIslandRow(t *testing.T) {
	mk := func(n int) []IslandShortcut {
		var out []IslandShortcut
		for i := range n {
			out = append(out, IslandShortcut{ID: "scene:" + string(rune('a'+i)), Label: "S"})
		}
		return out
	}
	if row, more := islandRow(mk(4), false); row != nil || more != nil {
		t.Fatal("hidden shortcuts show")
	}
	if row, more := islandRow(nil, true); row != nil || more != nil {
		t.Fatal("no shortcuts: a row")
	}
	for _, n := range []int{1, 4, 6} {
		if row, more := islandRow(mk(n), true); len(row) != n || more != nil {
			t.Fatalf("%d shortcuts: %d in the row, %d behind ⋯", n, len(row), len(more))
		}
	}
	row, more := islandRow(mk(8), true) // 5 buttons and ⋯ with the other 3: never more than 6 round buttons
	if len(row) != islandRowMax-1 || len(more) != 3 || row[4].ID != "scene:e" || more[0].ID != "scene:f" {
		t.Fatalf("8 shortcuts: %v / %v", row, more)
	}
	if xs := islandRowXs(3, 12, 34, 8); len(xs) != 3 || xs[0] != 12 || xs[1] != 54 || xs[2] != 96 {
		t.Fatalf("xs: %v", xs)
	}
}

func TestShortcutUI(t *testing.T) {
	t0 := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	lock := IslandShortcut{ID: "lockall", Label: "Lock all", Sub: "All PCs"}
	sleep := IslandShortcut{ID: "scene:night", Label: "Goodnight", Icon: "sleep", Hold: true}
	list := []IslandShortcut{lock, sleep}
	var u shortcutUI
	if !u.click(t0, lock) { // a plain shortcut runs on the first click
		t.Fatal("lock didn't run")
	}
	u.started(lock.ID)
	if u.look(t0, lock.ID) != scRunning || !u.busy() || u.click(t0, lock) {
		t.Fatal("running: not a spinner, or it ran twice")
	}
	if ti, sub, l := u.caption(t0, list, ""); ti != "Lock all" || sub != "Running…" || l != scRunning {
		t.Fatalf("running caption: %q %q %v", ti, sub, l)
	}
	u.finished(at(time.Second), lock.ID, "")
	if u.look(at(time.Second), lock.ID) != scOK || u.busy() {
		t.Fatal("no ✓")
	}
	if n := u.next(at(time.Second)); n != islandScOK {
		t.Fatalf("next: %v", n)
	}
	if u.look(at(time.Second+islandScOK), lock.ID) != scIdle {
		t.Fatal("✓ stays")
	}
	if ti, _, _ := u.caption(at(time.Second+islandScOK), list, ""); ti != "" {
		t.Fatalf("an old run still in the caption: %q", ti)
	}
	if ti, sub, l := u.caption(at(5*time.Second), list, lock.ID); ti != "Lock all" || sub != "All PCs" || l != scIdle {
		t.Fatalf("hover caption: %q %q", ti, sub)
	}

	// Hold: the first click arms, a second within islandHoldArm runs, later re-arms; anything else disarms
	if u.click(at(10*time.Second), sleep) || u.look(at(10*time.Second), sleep.ID) != scArmed {
		t.Fatal("hold ran on the first click")
	}
	if ti, sub, l := u.caption(at(11*time.Second), list, lock.ID); ti != "Goodnight" || sub != "Click again to run" || l != scArmed {
		t.Fatalf("armed caption: %q %q", ti, sub)
	}
	if !u.click(at(12*time.Second), sleep) {
		t.Fatal("second click didn't run")
	}
	if u.click(at(20*time.Second), sleep) || u.click(at(20*time.Second+islandHoldArm), sleep) {
		t.Fatal("a click after the arm ran out ran")
	}
	if u.look(at(20*time.Second+islandHoldArm+time.Second), sleep.ID) != scArmed {
		t.Fatal("not re-armed")
	}
	u.disarm()
	if u.look(at(25*time.Second), sleep.ID) != scIdle || u.click(at(25*time.Second), sleep) {
		t.Fatal("disarm: still armed")
	}
	if u.look(at(25*time.Second+islandHoldArm), sleep.ID) != scIdle {
		t.Fatal("arm doesn't run out")
	}

	// a failure: ✕ and the error, the ⋯ button shows the worst of what's behind it
	u.started(sleep.ID)
	if u.lookOf(at(30*time.Second), list) != scRunning {
		t.Fatal("⋯ doesn't spin")
	}
	u.finished(at(31*time.Second), sleep.ID, "Laptop is offline")
	if ti, sub, l := u.caption(at(32*time.Second), list, ""); ti != "Goodnight" || sub != "Laptop is offline" || l != scFailed {
		t.Fatalf("failure caption: %q %q", ti, sub)
	}
	if u.lookOf(at(32*time.Second), list) != scFailed {
		t.Fatal("⋯ doesn't show the failure")
	}
	if u.look(at(31*time.Second+islandScFailed), sleep.ID) != scIdle {
		t.Fatal("✕ stays")
	}
}

func TestIslandIcons(t *testing.T) {
	if islandGlyph("lock") != "" || islandGlyph("sleep") != "" || islandGlyph("bell") != "" {
		t.Fatal("glyphs")
	}
	if islandGlyph("") != string(rune(islandGlyphDefault)) || islandGlyph("no_such") != string(rune(islandGlyphDefault)) {
		t.Fatal("unknown icon: no fallback glyph")
	}
	if islandSymbol("lock") != "lock.fill" || islandSymbol("monitor") != "display" || islandSymbol("nope") != islandSymbolDefault {
		t.Fatal("symbols")
	}
	// Hibernate has its own snowflake, not sleep's moon (a hibernate shortcut showed the sleep icon).
	if islandGlyph("hibernate") == islandGlyph("sleep") || islandSymbol("hibernate") == islandSymbol("sleep") {
		t.Fatal("hibernate drawn as sleep")
	}
	for _, name := range []string{"bell", "lock", "clipboard", "monitor", "app_window", "sleep", "hibernate", "sun", "power", "play",
		"film", "gamepad", "briefcase", "home", "coffee", "volume", "mute", "phone", "laptop", "pc", "wifi", "search",
		"keyboard", "mouse"} { // the shortcuts' icons (web/ui/src/lib/shortcuts.svelte.ts, devices.ts)
		if _, ok := islandGlyphs[name]; !ok {
			t.Errorf("no glyph for %s", name)
		}
		if _, ok := islandSymbols[name]; !ok {
			t.Errorf("no symbol for %s", name)
		}
	}
}

func TestIslandTint(t *testing.T) {
	for _, c := range []uint32{0xFF0000, 0x00FF00, 0x336699, 0x808080, 0xFFFFFF, 0x000000, 0xC8A0B4} {
		h, s, l := toHSL(c)
		if got := fromHSL(h, s, l); got != c {
			t.Errorf("hsl round trip %06X → %06X", c, got)
		}
	}
	grey := make([]uint32, 64)
	for i := range grey {
		grey[i] = uint32(i*4) * 0x010101
	}
	if _, ok := artTint(grey); ok {
		t.Fatal("grey art has a tint")
	}
	px := make([]uint32, 100) // mostly a muted blue, some saturated orange: the orange wins
	for i := range px {
		px[i] = 0x405060
		if i%3 == 0 {
			px[i] = 0xF07010
		}
	}
	c, ok := artTint(px)
	if h, _, _ := toHSL(c); !ok || h > 0.12 {
		t.Fatalf("tint %06X %v", c, ok)
	}
	for _, dark := range []bool{true, false} {
		body, accent := islandTint(c, dark)
		fg := uint32(0xFAFAFA)
		if !dark {
			fg = 0x09090B
		}
		if contrast(fg, body) < 7 { // the title on the tinted card
			t.Errorf("dark %v: title contrast %.1f on %06X", dark, contrast(fg, body), body)
		}
		if contrast(accent, body) < 3 { // the progress on it
			t.Errorf("dark %v: accent contrast %.1f", dark, contrast(accent, body))
		}
		if contrast(readableOn(accent), accent) < 4.5 { // a selected chip's text
			t.Errorf("dark %v: chip text contrast", dark)
		}
	}
}

func contrast(a, b uint32) float64 {
	la, lb := luminance(a)+0.05, luminance(b)+0.05
	return max(la, lb) / min(la, lb)
}

// The card appears when it opens or peeks from the bar, the compact pill or nothing; not when it was already
// there (the settings view is the card too) or when it goes.
func TestCardAppears(t *testing.T) {
	for _, c := range []struct {
		from, to islandPhase
		want     bool
	}{
		{phaseHidden, phaseExpanded, true},
		{phaseBar, phaseExpanded, true},
		{phaseCompact, phaseExpanded, true},
		{phaseExpanded, phaseExpanded, false},
		{phaseSettings, phaseExpanded, false},
		{phaseExpanded, phaseSettings, false},
		{phaseExpanded, phaseBar, false},
		{phaseHidden, phaseBar, false},
	} {
		if got := cardAppears(c.from, c.to); got != c.want {
			t.Errorf("cardAppears(%v, %v) = %v; want %v", c.from, c.to, got, c.want)
		}
	}
}

// pressAt is a pending press test's clock: t0 plus d.
var pressT0 = time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

func pressAt(d time.Duration) time.Time { return pressT0.Add(d) }

func TestPendingPressPlayPause(t *testing.T) {
	var m pressModel
	song := &MediaIslandItem{DeviceID: "mac", Local: true, Title: "A", Playing: true, PositionMs: 10_000, DurationMs: 100_000, At: pressAt(0)}
	m.feed(pressAt(0), song)

	cmds := m.press(pressAt(time.Second), model.MediaPlayPause)
	if len(cmds) != 1 || cmds[0].dev != "mac" || cmds[0].act != model.MediaPause {
		t.Fatalf("⏯ on a playing song sends %+v, want pause", cmds)
	}
	it, skipping := m.show(pressAt(time.Second))
	if it.Playing || skipping {
		t.Fatalf("after ⏯ the island shows playing=%v skipping=%v, want paused and not dimmed", it.Playing, skipping)
	}
	if p, _ := mediaProgress(it, pressAt(5*time.Second)); p != 0.11 {
		t.Fatalf("a paused press freezes the bar where it was (0.11), got %v", p)
	}
}

func TestPendingPressPlayPauseConfirm(t *testing.T) {
	playing := func(title string, on bool, at time.Duration) *MediaIslandItem {
		return &MediaIslandItem{DeviceID: "ph1", Title: title, Playing: on, PositionMs: 10_000, DurationMs: 100_000, At: pressAt(at)}
	}
	shows := func(m *pressModel, at time.Duration, want bool, why string) {
		t.Helper()
		if it, _ := m.show(pressAt(at)); it.Playing != want {
			t.Fatalf("%s: shows playing=%v, want %v", why, it.Playing, want)
		}
	}
	var m pressModel
	m.feed(pressAt(0), playing("A", true, 0))
	cmds := m.press(pressAt(time.Second), model.MediaPlayPause)
	m.done(pressAt(1200*time.Millisecond), cmds[0].id, false)
	m.feed(pressAt(1300*time.Millisecond), playing("A", true, 0)) // the cache from before the click
	shows(&m, 1300*time.Millisecond, false, "a stale reading of the same track doesn't flip the press back")
	m.feed(pressAt(2*time.Second), playing("A", false, 2*time.Second))
	m.feed(pressAt(3*time.Second), playing("A", true, 3*time.Second)) // played again elsewhere
	shows(&m, 3*time.Second, true, "a confirmed press no longer covers the reading")

	m = pressModel{}
	m.feed(pressAt(0), playing("A", true, 0))
	m.press(pressAt(time.Second), model.MediaPlayPause)
	m.feed(pressAt(2*time.Second), playing("B", true, 2*time.Second))
	shows(&m, 2*time.Second, true, "a different track cancels a pending ⏯ and shows the real state")

	m = pressModel{} // pause, then play again before either is confirmed
	m.feed(pressAt(0), playing("A", true, 0))
	m.press(pressAt(time.Second), model.MediaPlayPause)
	if c := m.press(pressAt(1100*time.Millisecond), model.MediaPlayPause); c != nil {
		t.Fatalf("the second press waits for the first command to return, got %+v", c)
	}
	shows(&m, 1100*time.Millisecond, true, "⏯ twice")
	m.feed(pressAt(2*time.Second), playing("A", false, 2*time.Second)) // the pause landed, the play hasn't yet
	shows(&m, 2*time.Second, true, "the pause confirmed, the play still pending")
}

func TestPendingPressAlbumUpdate(t *testing.T) {
	var m pressModel
	item := MediaIslandItem{DeviceID: "device", App: "Player", Title: "Song", Playing: true}
	m.feed(pressAt(0), &item)
	first := m.press(pressAt(time.Millisecond), model.MediaPlayPause)
	item.Album = "Album"
	m.feed(pressAt(2*time.Millisecond), &item)
	m.press(pressAt(3*time.Millisecond), model.MediaPlayPause)
	next := m.done(pressAt(4*time.Millisecond), first[0].id, false)
	want := model.MediaPlay // Windows still shows the pending pause.
	if runtime.GOOS == "darwin" {
		want = model.MediaPause // The Shelf treats a different album as a different track.
	}
	if len(next) != 1 || next[0].act != want {
		t.Fatalf("second press after album update: got %+v, want %s", next, want)
	}
}

func TestPendingPressRetainsShownTrack(t *testing.T) {
	var m pressModel
	item := MediaIslandItem{DeviceID: "device", App: "Player", Title: "Song", Album: "First", Start: 1, Playing: true}
	m.feed(pressAt(0), &item)
	run := m.press(pressAt(0), model.MediaNext)
	m.press(pressAt(time.Millisecond), model.MediaPlayPause)
	item.Album, item.Start = "Second", 2
	m.feed(pressAt(2*time.Millisecond), &item)
	next := m.done(pressAt(3*time.Millisecond), run[0].id, false)
	if len(next) != 1 || next[0].seen.Album != "First" || next[0].seen.Start != 1 {
		t.Fatalf("queued press changed track: %+v", next)
	}
}

func TestPendingPressSkips(t *testing.T) {
	track := func(title string, posMs int64, at time.Duration) *MediaIslandItem {
		return &MediaIslandItem{DeviceID: "ph1", Title: title, Playing: true, PositionMs: posMs, DurationMs: 100_000, At: pressAt(at)}
	}
	var m pressModel
	m.feed(pressAt(0), track("A", 40_000, 0))
	cmds := m.press(pressAt(time.Second), model.MediaNext)
	if len(cmds) != 1 || cmds[0].act != model.MediaNext {
		t.Fatalf("⏭ sends %+v", cmds)
	}
	for i := 2; i <= 3; i++ {
		if c := m.press(pressAt(time.Duration(i)*time.Second), model.MediaNext); c != nil {
			t.Fatalf("⏭ #%d starts before the one before it returned: %+v", i, c)
		}
	}
	for i := 2; i <= 3; i++ { // each starts when the one before it returns, in order
		if c := m.done(pressAt(time.Duration(i)*time.Second+500*time.Millisecond), cmds[0].id, false); len(c) != 1 || c[0].id != cmds[0].id+1 {
			t.Fatalf("after ⏭ #%d returned, next: %+v", i-1, c)
		} else {
			cmds = c
		}
	}
	m.done(pressAt(4*time.Second), cmds[0].id, false)
	it, skipping := m.show(pressAt(4 * time.Second))
	if !skipping {
		t.Fatal("⏭ dims the title")
	}
	if p, _ := mediaProgress(it, pressAt(10*time.Second)); p != 0 {
		t.Fatalf("⏭ holds the progress bar at 0, got %v", p)
	}
	for i, title := range []string{"B", "B", "C"} { // B twice: only a new track confirms one
		m.feed(pressAt(4*time.Second+time.Duration(i)*100*time.Millisecond), track(title, 0, 4*time.Second))
		if _, skipping := m.show(pressAt(4*time.Second + time.Duration(i)*100*time.Millisecond)); !skipping {
			t.Fatalf("%s: still dimmed until the track after the last press", title)
		}
	}
	m.feed(pressAt(5*time.Second), track("D", 0, 5*time.Second))
	if it, skipping := m.show(pressAt(5 * time.Second)); skipping || it.Title != "D" {
		t.Fatalf("the third new track confirms the last ⏭: %q skipping=%v", it.Title, skipping)
	}

	m = pressModel{} // ⏮ that restarts the track
	m.feed(pressAt(0), track("A", 40_000, 0))
	m.press(pressAt(time.Second), model.MediaPrevious)
	m.feed(pressAt(1100*time.Millisecond), track("A", 41_000, time.Second-time.Millisecond)) // read before the click
	if _, skipping := m.show(pressAt(1100 * time.Millisecond)); !skipping {
		t.Fatal("a stale reading of the same track doesn't confirm ⏮")
	}
	m.feed(pressAt(1500*time.Millisecond), track("A", 300, 1500*time.Millisecond))
	if _, skipping := m.show(pressAt(1500 * time.Millisecond)); skipping {
		t.Fatal("the same track back near 0 confirms ⏮")
	}
	m.press(pressAt(2*time.Second), model.MediaPrevious)
	m.feed(pressAt(2500*time.Millisecond), track("Z", 0, 2500*time.Millisecond))
	if _, skipping := m.show(pressAt(2500 * time.Millisecond)); skipping {
		t.Fatal("a new track confirms ⏮")
	}
}

func TestPendingPressFails(t *testing.T) {
	song := func(dev string, local bool) *MediaIslandItem {
		return &MediaIslandItem{DeviceID: dev, Local: local, Title: "A", Playing: true, DurationMs: 100_000, At: pressAt(0)}
	}
	paused := func(m *pressModel, at time.Duration) bool {
		it, _ := m.show(pressAt(at))
		return !it.Playing
	}

	var m pressModel
	m.feed(pressAt(0), song("ph1", false))
	c := m.press(pressAt(0), model.MediaPlayPause)
	m.done(pressAt(300*time.Millisecond), c[0].id, true)
	if paused(&m, 300*time.Millisecond) {
		t.Fatal("an error snaps the press back at once")
	}

	for _, tc := range []struct {
		local bool
		quiet time.Duration
	}{{true, 2 * time.Second}, {false, 6 * time.Second}} {
		m := pressModel{}
		m.feed(pressAt(0), song("dev", tc.local))
		c := m.press(pressAt(0), model.MediaPlayPause)
		if !paused(&m, 5*time.Second) || m.next(pressAt(5*time.Second)) != 0 {
			t.Fatalf("local=%v: a command still running doesn't snap back", tc.local)
		}
		ret := 5 * time.Second // a slow command: the quiet time starts when it returns
		m.done(pressAt(ret), c[0].id, false)
		if n := m.next(pressAt(ret)); n != tc.quiet {
			t.Fatalf("local=%v: runs out in %v, want %v", tc.local, n, tc.quiet)
		}
		if !paused(&m, ret+tc.quiet-time.Millisecond) || paused(&m, ret+tc.quiet) {
			t.Fatalf("local=%v: nothing confirmed: the real state after %v", tc.local, tc.quiet)
		}
	}

	m = pressModel{} // another device shows: the press goes from view, its command still goes through
	m.feed(pressAt(0), song("ph1", false))
	c = m.press(pressAt(0), model.MediaNext)
	m.feed(pressAt(100*time.Millisecond), song("mac", true))
	if it, skipping := m.show(pressAt(100 * time.Millisecond)); skipping || it.DeviceID != "mac" {
		t.Fatalf("after a device switch: %q skipping=%v", it.DeviceID, skipping)
	}
	if c2 := m.press(pressAt(200*time.Millisecond), model.MediaNext); len(c2) != 1 || c2[0].dev != "mac" {
		t.Fatalf("each device has its own order: %+v", c2)
	}
	if next := m.done(pressAt(300*time.Millisecond), c[0].id, false); next != nil {
		t.Fatalf("ph1 had nothing else waiting: %+v", next)
	}
}

func TestToEdge(t *testing.T) {
	m := testMons[0]
	pill := iRect{836, m.Work.T + 10, 1084, m.Work.T + 50}
	if r := toEdge(pill, m, true); r.T != m.Bounds.T || r.B != pill.B || r.L != pill.L || r.R != pill.R {
		t.Fatalf("top: %+v", r)
	}
	low := iRect{836, m.Work.B - 50, 1084, m.Work.B - 10}
	if r := toEdge(low, m, false); r.B != m.Work.B || r.T != low.T {
		t.Fatalf("bottom: %+v", r)
	}
}
