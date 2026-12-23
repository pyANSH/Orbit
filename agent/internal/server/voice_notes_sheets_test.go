// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/voice"
)

// slidePic is a picture like a screenshot of a meeting window showing a slide: a dark title bar, a title, bullets lines
// of "text" (dark bars of varying length) and the call's own toolbar along the bottom. mark (0-…) puts a small pointer
// somewhere, the way the mouse moves between two shots of the same slide.
func slidePic(w, h, bullets int, title string, mark int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Rect, &image.Uniform{color.RGBA{0xfa, 0xfa, 0xf7, 0xff}}, image.Point{}, draw.Src)
	fill := func(r image.Rectangle, c color.RGBA) { draw.Draw(img, r, &image.Uniform{c}, image.Point{}, draw.Src) }
	fill(image.Rect(0, 0, w, h/8), color.RGBA{0x1f, 0x3a, 0x5f, 0xff})
	big := image.NewRGBA(image.Rect(0, 0, w, h/8))
	draw.Draw(big, big.Rect, &image.Uniform{color.RGBA{0x1f, 0x3a, 0x5f, 0xff}}, image.Point{}, draw.Src)
	notesText(big, w/20, h/16-14, title)
	draw.Draw(img, big.Rect, big, image.Point{}, draw.Src)
	for i := 0; i < bullets; i++ {
		y := h/8 + h/14 + i*h/11
		fill(image.Rect(w/12, y, w/12+h/40, y+h/40), color.RGBA{0xd0, 0x4a, 0x02, 0xff})
		fill(image.Rect(w/12+h/20, y, w/12+h/20+(w*(5+i*3%5))/12, y+h/36), color.RGBA{0x30, 0x30, 0x30, 0xff})
	}
	fill(image.Rect(0, h-h/12, w, h), color.RGBA{0x29, 0x29, 0x2e, 0xff})
	if mark > 0 {
		x, y := (mark*137)%(w-40), (mark*71)%(h-40)
		fill(image.Rect(x, y, x+14, y+20), color.RGBA{0, 0, 0, 0xff})
	}
	return img
}

// writeJPEG writes img as a screenshot is written.
func writeJPEG(t *testing.T, file string, img image.Image) {
	t.Helper()
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
}

// roundTrip is img written as a JPEG and read back (what notesMakeSheets compares).
func roundTrip(t *testing.T, img image.Image) *image.RGBA {
	t.Helper()
	f := filepath.Join(t.TempDir(), "shot.jpg")
	writeJPEG(t, f, img)
	out, err := notesReadShot(f)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The same slide again (a fresh JPEG of it, the pointer elsewhere) is alike; the slide with one more bullet, the
// next slide, or another window size of a different slide are not.
func TestNotesAlike(t *testing.T) {
	base := notesThumb(roundTrip(t, slidePic(1920, 1080, 3, "Q1 pricing", 1)))
	for name, c := range map[string]struct {
		img  image.Image
		same bool
	}{
		"the same frame":     {slidePic(1920, 1080, 3, "Q1 pricing", 1), true},
		"the pointer moved":  {slidePic(1920, 1080, 3, "Q1 pricing", 5), true},
		"no pointer":         {slidePic(1920, 1080, 3, "Q1 pricing", 0), true},
		"one more bullet":    {slidePic(1920, 1080, 4, "Q1 pricing", 0), false},
		"the next slide":     {slidePic(1920, 1080, 3, "Roadmap 2027", 0), false},
		"another title only": {slidePic(1920, 1080, 3, "Q1 pricing, Europe", 0), false},
		"a blank screen":     {image.NewUniform(color.White), false},
	} {
		img := c.img
		if u, ok := img.(*image.Uniform); ok {
			r := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
			draw.Draw(r, r.Rect, u, image.Point{}, draw.Src)
			img = r
		}
		if got := notesAlike(base, notesThumb(roundTrip(t, img))); got != c.same {
			t.Errorf("%s: alike %v, want %v", name, got, c.same)
		}
	}
}

// The limit: 3 min, a minute for every 10 minutes recorded or every 2 sheets, whichever is more, at most 12.
func TestNotesLimit(t *testing.T) {
	for _, c := range []struct {
		length time.Duration
		sheets int
		want   time.Duration
	}{
		{0, 0, 3 * time.Minute},
		{9 * time.Minute, 1, 3 * time.Minute},
		{25 * time.Minute, 1, 5 * time.Minute},
		{61 * time.Minute, 13, 9 * time.Minute}, // the owner's meeting: 123 screenshots, 41 alike
		{20 * time.Minute, 10, 8 * time.Minute},
		{3 * time.Hour, 2, 12 * time.Minute},
		{10 * time.Minute, 40, 12 * time.Minute},
	} {
		if got := notesLimit(c.length, c.sheets); got != c.want {
			t.Errorf("%v, %d sheets: %v, want %v", c.length, c.sheets, got, c.want)
		}
	}
}

// shotsEnv is a finished recording in the vault with n real screenshots (addShots).
func shotsEnv(t *testing.T, n, alike int) (*recEnv, recDone) {
	re := newRecEnv(t)
	_, d := rowsEnvIn(t, re, "2026-12-09 15-00 Meeting")
	addShots(t, &d, n, alike)
	return re, d
}

// addShots gives d n screenshots, a new slide every alike+1 of them, a minute apart: the meeting lasts n minutes.
func addShots(t *testing.T, d *recDone, n, alike int) {
	os.MkdirAll(filepath.Join(d.dir, recShotsDir), 0o700)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("shots/%04d.jpg", i+1)
		writeJPEG(t, filepath.Join(d.dir, name), slidePic(1600, 900, 1+i/(alike+1)%5, fmt.Sprintf("Slide %d", i/(alike+1)+1), i%3))
		d.shots = append(d.shots, recShot{name, i * 60 * voice.Rate})
	}
	d.lines = []voice.Line{{Who: voice.Them, From: 0, To: n * 60 * voice.Rate, Text: "Next slide."}}
}

var sheetLineRe = regexp.MustCompile(`(?m)^Sheet (\d+) of (\d+), ([0-9:]+) to ([0-9:]+): (.+)$`)

// A long meeting: the question lists contact sheets (10 screenshots at most each, the alike left off), and, with
// more than 40 screenshots, only the ones on them; Claude can read every sheet while it writes, they're JPEGs of
// about 1640 px across in a folder of Orbit's data folder, never the meeting's; the run's limit follows the meeting's
// length; the sheets are gone afterwards. The notes link every screenshot all the same.
func TestNotesSheets(t *testing.T) {
	logs := captureLogs(t)
	re, d := shotsEnv(t, 60, 2) // 20 slides, each shown 3 times
	var sheets []string
	var q string
	re.setSay(func(question string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		q = question
		for _, m := range sheetLineRe.FindAllStringSubmatch(question, -1) {
			sheets = append(sheets, m[5])
			img, err := notesReadShot(m[5])
			if err != nil || img.Rect.Dx() != 1640 || img.Rect.Dy() < 700 || img.Rect.Dy() > 900 {
				return nil, claudecode.ResultInfo{}, fmt.Errorf("sheet %s: %v %v", m[5], img.Rect, err)
			}
		}
		return answers("# Twenty slides\nWith: Acme\n\nWe went through the slides.\n\n## Discussion\n\n### Slide 4\n\nIt.\n\n" +
			"![Slide 4](0010.jpg)\n\n## Decisions\n\nNone.")(question)
	})
	re.v.recNotes(d)
	if c, _ := re.card(notesCardID); c.Title != "Meeting notes saved" {
		t.Fatalf("card %+v\n%s", c, logs())
	}
	if len(sheets) != 2 || !strings.Contains(q, "Sheet 1 of 2, 00:00 to 27:00: ") || !strings.Contains(q, "Sheet 2 of 2, 30:00 to 57:00: ") {
		t.Fatalf("sheets %q in:\n%s", sheets, q)
	}
	for _, s := range sheets {
		if strings.HasPrefix(s, d.dir) || !strings.HasPrefix(s, filepath.Join(claudeDir(), notesCopyDir)) {
			t.Fatalf("a sheet in the wrong place: %s", s)
		}
		if _, err := os.Stat(s); !os.IsNotExist(err) {
			t.Fatalf("the sheet %s is still there: %v", s, err)
		}
	}
	if !strings.Contains(q, notesAskSheets) || !strings.Contains(q, notesShotsAsk) ||
		!strings.Contains(q, "The screenshots on the sheets, to read one full size (time, file name, full path):\n\n[00:00] 0001.jpg "+
			filepath.Join(d.dir, "shots", "0001.jpg")+"\n[03:00] 0004.jpg ") || strings.Contains(q, "] 0002.jpg ") {
		t.Fatalf("question:\n%s", q)
	}
	if o := re.opts[len(re.opts)-1]; o.RunMax != 9*time.Minute { // 60 minutes (6), 2 sheets (1)
		t.Fatalf("run limit %v", o.RunMax)
	}
	if !strings.Contains(logs(), "voice: the meeting's notes: 2 sheets from 60 screenshots (40 alike left out), up to 9 min\n") {
		t.Fatalf("logs:\n%s", logs())
	}
	vt, _ := re.srv.vaultOpen()
	b, err := os.ReadFile(filepath.Join(vt.Root(), recMeetings, "2026-12-09 — Twenty slides.md"))
	if err != nil || !strings.Contains(string(b), "- Screenshots (60, in shots/):") || !strings.Contains(string(b), "shots/0060.jpg)") ||
		!strings.Contains(string(b), "![Slide 4](2026-12-09%20—%20Twenty%20slides/shots/0010.jpg)") || strings.Contains(string(b), "looked at") {
		t.Fatalf("notes %v:\n%s", err, b)
	}
	if list, _ := os.ReadDir(filepath.Join(claudeDir(), notesCopyDir)); len(list) != 0 {
		t.Fatalf("left in Orbithread's data folder: %d", len(list))
	}
	if _, err := os.Stat(filepath.Join(vt.Root(), recMeetings, "2026-12-09 — Twenty slides", notesSheetsDir)); !os.IsNotExist(err) {
		t.Fatalf("sheets in the meeting's folder: %v", err)
	}
}

// A few screenshots: still a sheet, and every one listed.
func TestNotesSheetsFew(t *testing.T) {
	re, d := shotsEnv(t, 3, 0)
	var q string
	re.setSay(func(question string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		q = question
		return answers("# Three\n\nThree slides.")(question)
	})
	re.v.recNotes(d)
	if m := sheetLineRe.FindAllStringSubmatch(q, -1); len(m) != 1 || m[0][3] != "00:00" || m[0][4] != "02:00" ||
		!strings.Contains(q, "\nScreenshots (time, file name, full path):\n\n[00:00] 0001.jpg ") || !strings.Contains(q, "\n[02:00] 0003.jpg ") {
		t.Fatalf("question:\n%s", q)
	}
	if o := re.opts[len(re.opts)-1]; o.RunMax != 3*time.Minute {
		t.Fatalf("run limit %v", o.RunMax)
	}
}

// Claude takes too long with the pictures: asked once more, with the transcript alone and the same limit; those
// notes say the screenshots weren't looked at, and the log says so.
func TestNotesWithoutPictures(t *testing.T) {
	logs := captureLogs(t)
	re, d := shotsEnv(t, 25, 0)
	var asked []string
	re.setSay(func(q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		asked = append(asked, q)
		if strings.Contains(q, "Contact sheets") {
			return nil, claudecode.ResultInfo{}, errors.New("Claude took too long")
		}
		return answers("# Slides\nWith: Acme\n\nWe talked.\n\n![Slide](0002.jpg)\n\n## Decisions\n\nNone.")(q)
	})
	re.v.recNotes(d)
	if len(asked) != 2 || !strings.Contains(asked[1], notesAskNone) || strings.Contains(asked[1], "0001.jpg") ||
		strings.Contains(asked[1], notesShotsAsk) || !strings.Contains(asked[1], "[00:00] Them: Next slide.") {
		t.Fatalf("asked %q", asked)
	}
	if a, b := re.opts[len(re.opts)-2].RunMax, re.opts[len(re.opts)-1].RunMax; a != 5*time.Minute || b != a {
		t.Fatalf("limits %v %v", a, b)
	}
	vt, _ := re.srv.vaultOpen()
	b, err := os.ReadFile(filepath.Join(vt.Root(), recMeetings, "2026-12-09 — Slides.md"))
	if err != nil || !strings.Contains(string(b), "- Screenshots (25, in shots/):") ||
		!strings.Contains(string(b), "\n- The screenshots weren't looked at for these notes: Claude took too long with them.\n") {
		t.Fatalf("notes %v:\n%s", err, b)
	}
	for _, want := range []string{"Claude took too long with the screenshots; once more from the transcript only, up to 5 min",
		"the screenshots weren't looked at"} {
		if !strings.Contains(logs(), want) {
			t.Fatalf("no %q in:\n%s", want, logs())
		}
	}
	if c, _ := re.card(notesCardID); c.Title != "Meeting notes saved" {
		t.Fatalf("card %+v", c)
	}
	if list, _ := os.ReadDir(filepath.Join(claudeDir(), notesCopyDir)); len(list) != 0 {
		t.Fatalf("left in Orbithread's data folder: %d", len(list))
	}

	// Claude itself fails (not the time): no second try, the card says why
	_, d2 := rowsEnvIn(t, re, "2026-12-09 16-00 Meeting")
	addShots(t, &d2, 5, 0)
	n := 0
	re.setSay(func(q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		n++
		return nil, claudecode.ResultInfo{Text: "You've hit your limit", IsError: true}, nil
	})
	re.v.recNotes(d2)
	if c, _ := re.card(notesCardID); n != 1 || c.Title != "Meeting saved without notes" {
		t.Fatalf("%d tries, card %+v", n, c)
	}
}

// From a copy (the vault's drive isn't mounted in WSL): the sheets are made in the copy, given as WSL sees them,
// and go with it.
func TestNotesSheetsFromCopy(t *testing.T) {
	re := wslCopyEnv(t)
	_, d := rowsEnvIn(t, re, "2026-12-09 11-05 Teams call")
	os.MkdirAll(filepath.Join(d.dir, recShotsDir), 0o700)
	for i := range 4 {
		name := fmt.Sprintf("shots/%04d.jpg", i+1)
		writeJPEG(t, filepath.Join(d.dir, name), slidePic(1280, 720, i+1, "Plan", 0))
		d.shots = append(d.shots, recShot{name, i * 30 * voice.Rate})
	}
	var on string
	re.setSay(func(q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		m := sheetLineRe.FindStringSubmatch(q)
		if m == nil || !strings.HasPrefix(m[5], "/mnt/c/Orbit/claude/"+notesCopyDir+"/") || !strings.HasSuffix(m[5], "/sheets/sheet-01.jpg") {
			return nil, claudecode.ResultInfo{}, fmt.Errorf("sheet %q", m)
		}
		on = copyOnDisk(m[5])
		if _, err := os.Stat(on); err != nil {
			return nil, claudecode.ResultInfo{}, err
		}
		if !strings.HasPrefix(shotPath(q, "0002.jpg"), "/mnt/c/Orbit/claude/"+notesCopyDir+"/") {
			return nil, claudecode.ResultInfo{}, errors.New("not the copy's screenshot")
		}
		return answers("# Plan\n\nThe plan.")(q)
	})
	re.v.recNotes(d)
	if c, _ := re.card(notesCardID); c.Title != "Meeting notes saved" {
		t.Fatalf("card %+v", c)
	}
	if o := re.opts[len(re.opts)-1]; len(o.AddDirs) != 1 {
		t.Fatalf("folders %q", o.AddDirs)
	}
	if _, err := os.Stat(filepath.Dir(filepath.Dir(on))); on == "" || !os.IsNotExist(err) {
		t.Fatalf("the copy %q: %v", on, err)
	}
}

// TestNotesSheetPicture makes one sheet from synthetic screenshots, to look at: in ORBIT_SHEET_OUT when set (the
// report's picture), else in a temp folder.
func TestNotesSheetPicture(t *testing.T) {
	dir := os.Getenv("ORBIT_SHEET_OUT")
	if dir == "" {
		dir = t.TempDir()
	}
	src := t.TempDir()
	d := &recDone{lines: []voice.Line{{From: 0, To: 3700 * voice.Rate}}}
	titles := []string{"Welcome", "Agenda", "Q1 pricing", "Q1 pricing", "Roadmap 2027", "Hiring plan", "Budget", "Risks",
		"Open questions", "Next steps", "Thanks"}
	for i, title := range titles {
		name := fmt.Sprintf("shots/%04d.jpg", i+1)
		os.MkdirAll(filepath.Join(src, "shots"), 0o700)
		bullets := 2 + i%4
		if i == 3 {
			bullets = 2 + 2 // the same slide as the one before: left off
		}
		writeJPEG(t, filepath.Join(src, name), slidePic(1920, 1080, bullets, title, 0))
		d.shots = append(d.shots, recShot{name, (i*360 + 37) * voice.Rate}) // the last past an hour: [1:00:37]
	}
	out := filepath.Join(t.TempDir(), "sheets")
	sh, err := notesMakeSheets(d, src, out)
	if err != nil || len(sh.list) != 1 || sh.alike != 1 || len(sh.kept) != 10 {
		t.Fatalf("%+v %v", sh, err)
	}
	b, err := os.ReadFile(sh.list[0].file)
	if err != nil {
		t.Fatal(err)
	}
	img, err := notesReadShot(sh.list[0].file)
	if err != nil || img.Rect.Dx() != 1640 || img.Rect.Dy() != 8+3*(225+notesLabelH+8) {
		t.Fatalf("sheet %v %v", img.Rect, err)
	}
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "sheet-sample.jpg"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("sheet: %d×%d, %d KB, in %s", img.Rect.Dx(), img.Rect.Dy(), len(b)/1024, dir)
}
