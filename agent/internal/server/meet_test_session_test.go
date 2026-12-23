// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/platform"
	"orbit/internal/voice"
)

func solid(c uint8) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 64, 36))
	for i := range img.Pix {
		img.Pix[i] = c
	}
	return img
}

// A cue said while testing adds the issue to issues.json with its sheet (the buffer's frames from 5 s before the line
// began to 2 s after) and its moment's frame; a cue within 8 s adds to that issue; the key marks another one.
func TestTestSessionIssues(t *testing.T) {
	re := newRecEnv(t)
	oldScreen, oldLocked, oldWins, oldWait := recScreen, recLocked, recWindows, testSheetWait
	t.Cleanup(func() { recScreen, recLocked, recWindows, testSheetWait = oldScreen, oldLocked, oldWins, oldWait })
	testSheetWait = 0
	shade := uint8(0)
	recScreen = func(uint64) (*image.RGBA, error) { shade += 40; return solid(shade), nil }
	recLocked = func() bool { return false }
	recWindows = func() ([]platform.WindowInfo, error) {
		return []platform.WindowInfo{{ID: 1, Title: "Old", Minimized: true}, {ID: 2, Title: "Shop – Checkout"}}, nil
	}
	dir := t.TempDir()
	start := time.Now().Add(-60 * time.Second)
	r := &meetRun{v: re.v, start: start, rec: &meetRec{state: recOn, dir: dir}}
	ts := &testRun{}
	// 20 frames, one a second, up to now; the same frame twice is kept once
	for i := 0; i < 20; i++ {
		f, ok := testCapture(r)
		if !ok {
			t.Fatal("no capture")
		}
		f.at = time.Now().Add(time.Duration(i-20) * time.Second)
		f.pos = r.pos() - (20-i)*voice.Rate
		ts.mu.Lock()
		ts.ring = append(ts.ring, f)
		ts.mu.Unlock()
	}
	ts.frame(r)
	shade -= 40 // the next capture is the same as the last one
	ts.frame(r)
	if len(ts.ring) != 21 {
		t.Fatalf("ring %d", len(ts.ring))
	}
	at := func(s float64) int { return int(time.Since(start).Seconds()*voice.Rate) - int(s*voice.Rate) }
	line := voice.Line{Who: voice.Me, From: at(10), To: at(8), Text: "The total doesn't work here"}
	prev := voice.Line{Who: voice.Me, From: at(14), To: at(12), Text: "I add a coupon."}
	ts.mark(re.v, r, "voice", &line, &prev)
	list := issuesRead(dir)
	if len(list) != 1 || list[0].N != 1 || list[0].Source != "voice" || list[0].Said != "I add a coupon. The total doesn't work here" ||
		list[0].Window != "Shop – Checkout" {
		t.Fatalf("issues %+v", list)
	}
	if !slices.Equal(list[0].Shots, []string{"issue-01-sheet.jpg", "issue-01-moment.jpg"}) || list[0].Sheet != "issue-01-sheet.jpg" ||
		list[0].Moment != "issue-01-moment.jpg" || list[0].At != 50 {
		t.Fatalf("issue %+v", list[0])
	}
	for _, s := range list[0].Shots {
		if _, err := os.Stat(filepath.Join(dir, recShotsDir, s)); err != nil {
			t.Fatal(err)
		}
	}
	// the sheet: 5 tiles wide, two rows for the 7 frames from 15 s to 8 s ago
	f, _ := os.Open(filepath.Join(dir, recShotsDir, "issue-01-sheet.jpg"))
	cfg, err := jpeg.DecodeConfig(f)
	f.Close()
	if err != nil || cfg.Width != notesSheetGap+sheetCols*(notesTileW+notesSheetGap) || cfg.Height != sheetTileAt(2*sheetCols).Y {
		t.Fatalf("sheet %+v %v", cfg, err)
	}
	if len(r.rec.shots.kept) != 2 {
		t.Fatalf("kept %d", len(r.rec.shots.kept))
	}
	more := voice.Line{Who: voice.Me, From: at(5), To: at(4), Text: "It is wrong again"}
	ts.mark(re.v, r, "voice", &more, &line)
	if list = issuesRead(dir); len(list) != 1 || !strings.HasSuffix(list[0].Said, "It is wrong again") {
		t.Fatalf("joined %+v", list)
	}
	ts.mark(re.v, r, "hotkey", nil, nil)
	if list = issuesRead(dir); len(list) != 2 || list[1].Source != "hotkey" || len(list[1].Shots) == 0 ||
		list[1].Shots[0] != "issue-02-sheet.jpg" {
		t.Fatalf("hotkey %+v", list)
	}
	if c, _ := re.card(voiceCardID); c.Text != "Issue 2 marked" {
		t.Fatalf("card %+v", c)
	}
	// a finished line with no cue marks nothing
	ts.heard(re.v, r, voice.Line{Text: "Now the shipping page"}, voice.Line{})
	time.Sleep(20 * time.Millisecond)
	if len(issuesRead(dir)) != 2 {
		t.Fatal("marked without a cue")
	}
}

// The line a stretch became, and the one before it.
func TestTestLineOf(t *testing.T) {
	lines := []voice.Line{{Who: voice.Me, From: 0, To: 10, Text: "a"}, {Who: voice.Them, From: 5, To: 20, Text: "b"},
		{Who: voice.Me, From: 30, To: 50, Text: "c"}}
	l, p := testLineOf(lines, voice.Stretch{Who: voice.Me, From: 30, To: 50})
	if l.Text != "c" || p.Text != "b" {
		t.Fatalf("%v %v", l, p)
	}
	l, p = testLineOf(lines[:1], voice.Stretch{Who: voice.Me, From: 0, To: 10})
	if l.Text != "a" || p.Text != "" {
		t.Fatalf("%v %v", l, p)
	}
}

func TestSpread(t *testing.T) {
	if got := spread([]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, 6); len(got) != 6 || got[5] != 12 || got[0] != 2 {
		t.Fatalf("%v", got)
	}
	if got := spread([]int{1, 2}, 6); len(got) != 2 {
		t.Fatalf("%v", got)
	}
}
