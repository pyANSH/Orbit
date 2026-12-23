// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/meetroutine"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// Test sessions (PROTOCOL 66.2): a recording of the owner testing an app, started from Settings ("Start test
// session"), POST /api/voice/meeting/test or "Orbit, start testing". It is a meeting (voice_meeting.go) recorded at
// once with no consent card (only the owner's own microphone and screen are in it; the PC's sound only when asked),
// whose marker says kind "test", and whose notes are a test report (meet_report.go).
//
// While it records, the app picked's window (else the screen the front window that isn't a tool's is on;
// meet_test_window.go) is kept in memory 5 times a second (testRingEvery), the
// last testRingKeep of it, as JPEGs at most testFrameLong across, frames the same as the one before skipped, at most
// testRingMost frames and testRingBytes; testVideoFPS times a second the newest frame goes into screen.avi
// (meet_avi.go). Every finished line is looked at for a cue (meetroutine.Cue: "bug", "doesn't work", "should be"…);
// the meeting key (launcher_hotkey.go) marks one too. The issue is added to issues.json at once: {n, at (seconds into
// the recording), said (the line and the one before), shots, sheet, moment, window (the title of the window
// captured), source (voice or hotkey)}; 2 s after its moment (the line's start, or the key) up to 15 frames from 5 s
// before to 2 s after are made into one sheet (meet_sheet.go): shots/issue-NN-sheet.jpg, and the moment's frame at
// full size, shots/issue-NN-moment.jpg. The island says "Issue N noted" ("Issue N marked" for the key). A cue line
// within testCueJoin of the last one adds to that issue instead. Every testFlowEvery the newest frame is kept as a flow
// screenshot (shots/0001.jpg, as a meeting's) when the screen changed.
//
//	POST /api/voice/meeting/test (local) {routine?, title?, sound?, app?: {id, app, title}} → {ok, id} (id: the
//	recording's folder name; app: the window picked to test, meet_test_window.go)

const (
	meetKindMeeting = "meeting"
	meetKindTest    = "test"
	issuesFile      = "issues.json"
	testRingKeep    = 30 * time.Second
	testRingMost    = 200      // frames in the buffer
	testRingBytes   = 40 << 20 // and their bytes
	testFrameLong   = 1280     // a frame's long side at most
	testVideoFPS    = 2        // screen.avi's frames a second
	testCueJoin     = 8 * time.Second
	testIssuesMost  = 200
	testTitleMost   = 80
	testSameFrame   = 0.002 // shotDiff below which a frame is the same as the one before
)

// The parts tests replace.
var (
	testRingEvery = 200 * time.Millisecond // 5 frames a second
	testFlowEvery = 20 * time.Second
	testSheetWait = sheetAfter // how long after an issue's moment its sheet is made
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/voice/meeting/test", s.localOnly(s.voiceMeetingTest))
		s.mux.Handle("GET /api/voice/meeting/test/windows", s.localOnly(s.testWindows))
	})
}

// testIssue is one entry of issues.json.
type testIssue struct {
	N      int      `json:"n"`
	At     int      `json:"at"` // seconds into the recording
	Said   string   `json:"said"`
	Shots  []string `json:"shots"` // names in shots/
	Window string   `json:"window,omitempty"`
	Source string   `json:"source"` // voice, hotkey or phone (PROTOCOL 66.7: a mark made on the phone)
	// the issue's sheet (meet_sheet.go) and its moment's frame at full size, names in shots/ (also in Shots)
	Sheet  string `json:"sheet,omitempty"`
	Moment string `json:"moment,omitempty"`
}

// issuesRead is dir's issues.json (nil: none, or not readable).
func issuesRead(dir string) []testIssue {
	b, err := os.ReadFile(filepath.Join(dir, issuesFile))
	if err != nil {
		return nil
	}
	var list []testIssue
	if json.Unmarshal(b, &list) != nil {
		return nil
	}
	return list
}

// kindOf takes the kind, imported, routine and title from the recording's marker.
func (d *recDone) kindOf(mk catchMark) {
	d.kind, d.imported, d.routine, d.phone = mk.Kind, mk.Imported, mk.Routine, mk.Phone
	if d.name == "" {
		d.name = mk.Title
	}
}

// testRun is a test session's state (meetRun.test).
type testRun struct {
	title, routine string
	sound          bool // the PC's sound is recorded too

	mu     sync.Mutex
	app    *testApp // the app picked (nil: none), its window's id followed when it opened again
	ring   []testFrame
	issues []testIssue
	cueTo  time.Time // when the last cue line ended (a voice issue)
	flowN  int
	flow   []float32 // the last flow screenshot's thumbnail
	markMu sync.Mutex
}

// testFrame is one frame of the buffer.
type testFrame struct {
	at     time.Time
	pos    int // the meeting's clock
	jpg    []byte
	thumb  []float32
	window string
}

// testBegin starts a test session: its folder's name, or why not.
func (v *voiceState) testBegin(routine, title string, sound bool, app *testApp) (string, error) {
	routine = strings.TrimSpace(routine)
	if routine != "" && routineByID(v.s.cfg.Get().MeetingRoutines, routine) == nil {
		return "", errors.New("There's no such routine")
	}
	title = strings.Join(strings.Fields(title), " ")
	if len([]rune(title)) > testTitleMost {
		title = string([]rune(title)[:testTitleMost])
	}
	t := &testRun{title: title, routine: routine, sound: sound, app: app}
	if err := v.meetBeginWith("", true, t); err != nil {
		return "", err
	}
	r := v.meetNow()
	if r == nil || r.test != t || r.rec == nil {
		return "", errors.New("The test session stopped")
	}
	r.rec.mu.Lock()
	dir := r.rec.dir
	r.rec.mu.Unlock()
	v.meetCard("Test session: say what's wrong as you go", "")
	return filepath.Base(dir), nil
}

func (s *Server) voiceMeetingTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Routine string `json:"routine"`
		Title   string `json:"title"`
		Sound   bool   `json:"sound"`
		App     *struct {
			ID    string `json:"id"`
			App   string `json:"app"`
			Title string `json:"title"`
		} `json:"app"`
	}
	if !decode(w, r, &in) {
		return
	}
	var app *testApp
	if in.App != nil {
		if app = testAppOf(in.App.ID, in.App.App, in.App.Title); app == nil {
			writeErr(w, http.StatusBadRequest, "That isn't a window")
			return
		}
	}
	id, err := s.voice().testBegin(in.Routine, in.Title, in.Sound, app)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

// startShots starts the buffer and the flow screenshots (r.rec's screenshot goroutine, so stopShots ends it).
func (t *testRun) startShots(v *voiceState, r *meetRun) {
	m := r.rec
	ctx, cancel := context.WithCancel(r.ctx)
	m.mu.Lock()
	m.stopShot = cancel
	m.mu.Unlock()
	m.shotDone.Add(1)
	go func() {
		defer m.shotDone.Done()
		tick := time.NewTicker(testRingEvery)
		defer tick.Stop()
		var vid testVideo
		defer vid.close()
		flow, video := time.Now(), time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if !m.recording() {
				continue
			}
			t.frame(r)
			if time.Since(video) >= time.Second/testVideoFPS {
				video = time.Now()
				vid.add(t, m)
			}
			if time.Since(flow) >= testFlowEvery {
				flow = time.Now()
				t.flowShot(r)
			}
		}
	}()
}

// testVideo is a test session's screen.avi (meet_avi.go): the buffer's newest frame testVideoFPS times a second, the
// same frame again as an empty one.
type testVideo struct {
	avi  *aviWriter
	w, h int       // its frames' size (the first frame's)
	last time.Time // the newest frame written
	off  bool      // given up (couldn't write, or full)
}

func (tv *testVideo) add(t *testRun, m *meetRec) {
	if tv.off {
		return
	}
	t.mu.Lock()
	var f testFrame
	if n := len(t.ring); n > 0 {
		f = t.ring[n-1]
	}
	t.mu.Unlock()
	if f.jpg == nil {
		return
	}
	if tv.avi == nil {
		img, err := jpeg.DecodeConfig(bytes.NewReader(f.jpg))
		m.mu.Lock()
		dir := m.dir
		m.mu.Unlock()
		if err == nil {
			tv.w, tv.h = img.Width, img.Height
			tv.avi, err = aviCreate(filepath.Join(dir, testScreenFile), testVideoFPS, img.Width, img.Height)
		}
		if err != nil {
			logf("voice: couldn't record the test session's screen as a video: %v", recErr(err))
			tv.off = true
			return
		}
	}
	var jpg []byte // nil: the same frame again
	if !f.at.Equal(tv.last) {
		jpg, tv.last = aviFit(f.jpg, tv.w, tv.h), f.at
	}
	if err := tv.avi.frame(jpg); err != nil {
		if !errors.Is(err, errAviFull) {
			logf("voice: the test session's screen video stopped: %v", recErr(err))
		}
		tv.off = true
	}
}

func (tv *testVideo) close() {
	if tv.avi == nil {
		return
	}
	if err := tv.avi.close(); err != nil {
		logf("voice: couldn't finish the test session's screen video: %v", recErr(err))
	}
	tv.avi = nil
}

// aviFit is a frame drawn at w × h (in proportion, on black) when it is another size: every frame of screen.avi is the
// size its header says, also after the window in front moved to a screen of another size. nil: not readable (the
// frame before is shown again).
func aviFit(jpg []byte, w, h int) []byte {
	c, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
	if err != nil || c.Width < 1 || c.Height < 1 {
		return nil
	}
	if c.Width == w && c.Height == h {
		return jpg
	}
	img, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		return nil
	}
	src := image.NewRGBA(image.Rect(0, 0, c.Width, c.Height))
	draw.Draw(src, src.Rect, img, img.Bounds().Min, draw.Src)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Rect, image.Black, image.Point{}, draw.Src)
	fw, fh := w, c.Height*w/c.Width
	if fh > h {
		fw, fh = c.Width*h/c.Height, h
	}
	fw, fh = max(fw, 1), max(fh, 1)
	x, y := (w-fw)/2, (h-fh)/2
	notesScale(out, image.Rect(x, y, x+fw, y+fh), src)
	var b bytes.Buffer
	if jpeg.Encode(&b, out, &jpeg.Options{Quality: recShotJPEG}) != nil {
		return nil
	}
	return b.Bytes()
}

// fitLong is img made at most most pixels on its long side (as it is when it fits).
func fitLong(img *image.RGBA, most int) *image.RGBA {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if max(w, h) <= most || w < 1 || h < 1 {
		return img
	}
	nw, nh := most, h*most/w
	if h > w {
		nw, nh = w*most/h, most
	}
	out := image.NewRGBA(image.Rect(0, 0, max(nw, 1), max(nh, 1)))
	if img.Rect.Min != (image.Point{}) {
		c := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(c, c.Rect, img, img.Rect.Min, draw.Src)
		img = c
	}
	notesScale(out, out.Rect, img)
	return out
}

// testCapture is the app picked's window, else the screen the window in front that isn't a tool's is on
// (meet_test_window.go), as a JPEG: the frame (ok false: none now).
func testCapture(r *meetRun) (testFrame, bool) {
	if recLocked() {
		return testFrame{}, false
	}
	t := r.test
	var want *testApp
	if t != nil {
		t.mu.Lock()
		if t.app != nil {
			a := *t.app
			want = &a
		}
		t.mu.Unlock()
	}
	var w platform.WindowInfo
	picked := false
	if list, err := testWins(); err == nil {
		w, picked, _ = testPick(list, func(id uint64) string { _, e := recWindowProc(id); return e }, want)
	}
	if picked && w.ID != want.ID { // the app's window opened again: follow the new one
		t.mu.Lock()
		if t.app != nil {
			t.app.ID = w.ID
		}
		t.mu.Unlock()
	}
	var img *image.RGBA
	err := errors.New("not captured")
	if picked {
		img, err = recCapture(w.ID)
	}
	if err != nil || img == nil {
		img, err = recScreen(w.ID) // its screen (0: the main one) when the window itself can't be
	}
	title := w.Title
	if err != nil || img == nil {
		return testFrame{}, false
	}
	img = fitLong(img, testFrameLong)
	var b bytes.Buffer
	if jpeg.Encode(&b, image.Image(img), &jpeg.Options{Quality: recShotJPEG}) != nil {
		return testFrame{}, false
	}
	return testFrame{at: time.Now(), pos: r.pos(), jpg: b.Bytes(), thumb: shotThumb(img), window: title}, true
}

// frame adds a capture to the buffer unless it is the same as the last one.
func (t *testRun) frame(r *meetRun) {
	f, ok := testCapture(r)
	if !ok {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if n := len(t.ring); n > 0 && shotDiff(t.ring[n-1].thumb, f.thumb) < testSameFrame {
		return
	}
	t.ring = append(t.ring, f)
	size := 0
	for _, g := range t.ring {
		size += len(g.jpg)
	}
	cut := 0
	for cut < len(t.ring)-1 && (f.at.Sub(t.ring[cut].at) > testRingKeep || len(t.ring)-cut > testRingMost || size > testRingBytes) {
		size -= len(t.ring[cut].jpg)
		cut++
	}
	t.ring = append(t.ring[:0:0], t.ring[cut:]...)
}

// flowShot keeps the newest frame as a flow screenshot when the screen changed since the last one.
func (t *testRun) flowShot(r *meetRun) {
	t.mu.Lock()
	if len(t.ring) == 0 {
		t.mu.Unlock()
		return
	}
	f := t.ring[len(t.ring)-1]
	if t.flow != nil && shotDiff(t.flow, f.thumb) < recShotDiff {
		t.mu.Unlock()
		return
	}
	t.flowN++
	n := t.flowN
	t.flow = f.thumb
	t.mu.Unlock()
	m := r.rec
	m.mu.Lock()
	dir, full := m.dir, len(m.shots.kept) >= recShotsMax
	m.mu.Unlock()
	if full {
		return
	}
	name := fmt.Sprintf("%04d.jpg", n)
	if err := testSave(dir, name, f); err != nil {
		logf("voice: couldn't save a screenshot of the test session: %v", recErr(err))
		return
	}
	m.mu.Lock()
	if m.state == recOn {
		m.shots.kept = append(m.shots.kept, recShot{recShotsDir + "/" + name, f.pos})
	}
	m.mu.Unlock()
}

// testSave writes frame f as shots/name in dir, its time the frame's.
func testSave(dir, name string, f testFrame) error {
	p := filepath.Join(dir, recShotsDir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(p, f.jpg, 0o600); err != nil {
		return err
	}
	_ = os.Chtimes(p, f.at, f.at) // recLoad times the screenshots by their files
	return nil
}

// testLineOf is the transcript's line stretch s became (merged into, maybe) and the one before it.
func testLineOf(lines []voice.Line, s voice.Stretch) (line, prev voice.Line) {
	i := len(lines) - 1
	for j := len(lines) - 1; j >= 0; j-- {
		if l := lines[j]; l.Who == s.Who && l.From <= s.From && l.To >= s.To-voice.Rate {
			i = j
			break
		}
	}
	if i < 0 {
		return
	}
	line = lines[i]
	if i > 0 {
		prev = lines[i-1]
	}
	return
}

// heard looks at a finished line for a cue (the work loop's goroutine; nothing held).
func (t *testRun) heard(v *voiceState, r *meetRun, line, prev voice.Line) {
	if _, ok := meetroutine.Cue(line.Text); !ok {
		return
	}
	go t.mark(v, r, "voice", &line, &prev)
}

// markNow marks an issue now (the meeting key).
func (t *testRun) markNow(v *voiceState, r *meetRun) { go t.mark(v, r, "hotkey", nil, nil) }

// mark saves an issue: issues.json at once, then (sheetAfter after the moment, so the frames after it are there) its
// sheet of the buffer's frames from sheetBefore before the moment to sheetAfter after it and the moment's frame at full
// size (meet_sheet.go). The moment: when the cue line began (line), else now (the key).
func (t *testRun) mark(v *voiceState, r *meetRun, source string, line, prev *voice.Line) {
	now := time.Now() // before waiting for another mark: the key's moment is when it was pressed
	t.markMu.Lock()
	defer t.markMu.Unlock()
	m := r.rec
	if !m.recording() {
		return
	}
	m.mu.Lock()
	dir := m.dir
	clock := recDone{from: m.from, gaps: slices.Clone(m.gaps)}
	m.mu.Unlock()
	moment, pos := now, r.pos()
	said := ""
	var lineEnd time.Time
	if line != nil {
		moment, pos = r.start.Add(time.Duration(line.From)*time.Second/voice.Rate), line.From
		lineEnd = r.start.Add(time.Duration(line.To) * time.Second / voice.Rate)
		said = strings.TrimSpace(line.Text)
		if prev != nil && strings.TrimSpace(prev.Text) != "" {
			said = strings.TrimSpace(prev.Text) + " " + said
		}
	}
	t.mu.Lock()
	if line != nil && len(t.issues) > 0 && t.issues[len(t.issues)-1].Source == "voice" && !t.cueTo.IsZero() &&
		moment.Sub(t.cueTo) <= testCueJoin {
		is := &t.issues[len(t.issues)-1] // said soon after the last cue: the same issue
		if !strings.Contains(is.Said, strings.TrimSpace(line.Text)) {
			is.Said = strings.TrimSpace(is.Said + " " + strings.TrimSpace(line.Text))
		}
		t.cueTo = lineEnd
		list := append([]testIssue(nil), t.issues...)
		t.mu.Unlock()
		issuesWrite(dir, list)
		return
	}
	if len(t.issues) >= testIssuesMost {
		t.mu.Unlock()
		return
	}
	n := len(t.issues) + 1
	t.issues = append(t.issues, testIssue{N: n, At: clock.secs(pos), Said: said, Shots: []string{}, Source: source})
	if line != nil {
		t.cueTo = lineEnd
	} else {
		t.cueTo = time.Time{}
	}
	list := append([]testIssue(nil), t.issues...)
	t.mu.Unlock()
	issuesWrite(dir, list)
	word := "noted"
	if source == "hotkey" {
		word = "marked"
	}
	v.meetCard(fmt.Sprintf("Issue %d %s", n, word), "")

	if wait := time.Until(moment.Add(testSheetWait)); wait > 0 {
		time.Sleep(wait)
	}
	t.mu.Lock()
	offs := make([]time.Duration, len(t.ring))
	for i, f := range t.ring {
		offs[i] = f.at.Sub(moment)
	}
	picked, mi := sheetPick(offs)
	frames := make([]sheetFrame, 0, len(picked))
	window := ""
	for k, i := range picked {
		frames = append(frames, sheetFrame{jpg: t.ring[i].jpg, off: offs[i]})
		if k == mi || window == "" {
			window = nonEmpty(t.ring[i].window, window)
		}
	}
	t.mu.Unlock()
	if len(frames) == 0 { // nothing in the buffer (a locked screen, a capture that failed): a fresh capture
		if f, ok := testCapture(r); ok {
			frames, mi, window = []sheetFrame{{jpg: f.jpg, off: f.at.Sub(moment)}}, 0, f.window
		}
	}
	sheet, mom := sheetSave(dir, n, frames, mi)
	var kept []recShot
	t.mu.Lock()
	is := &t.issues[n-1]
	is.Sheet, is.Moment, is.Window = sheet, mom, window
	for _, name := range []string{sheet, mom} {
		if name != "" {
			is.Shots = append(is.Shots, name)
			kept = append(kept, recShot{recShotsDir + "/" + name, pos})
		}
	}
	list = append([]testIssue(nil), t.issues...)
	t.mu.Unlock()
	issuesWrite(dir, list)
	m.mu.Lock()
	if m.state == recOn {
		m.shots.kept = append(m.shots.kept, kept...)
	}
	m.mu.Unlock()
	logf("voice: test session: issue %d %s (a sheet of %d frames)", n, word, len(frames))
}

// issuesWrite saves issues.json in dir.
func issuesWrite(dir string, list []testIssue) {
	b, _ := json.MarshalIndent(list, "", "  ")
	if err := writeFileAtomic(filepath.Join(dir, issuesFile), b); err != nil {
		logf("voice: couldn't save issues.json: %v", recErr(err))
	}
}

// spread is at most n of list, spread evenly, the last always among them.
func spread[T any](list []T, n int) []T {
	if len(list) <= n {
		return list
	}
	out := make([]T, 0, n)
	for i := range n {
		out = append(out, list[(i+1)*len(list)/n-1])
	}
	return out
}
