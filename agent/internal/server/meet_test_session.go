// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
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
// meet_test_window.go) is kept in memory once a second (testRingEvery), the last testRingKeep of it, as JPEGs,
// frames the same as the one before skipped, at most testRingMost. Every finished line is looked at for a cue
// (meetroutine.Cue: "bug", "doesn't work", "should be"…); the meeting key (launcher_hotkey.go) marks one too. On a cue the frames from 3 s before the line began until now (at most 6, spread evenly) and a fresh
// capture are saved as shots/issue-NN-<seq>-<hh-mm-ss>.jpg (the time in the recording), and the issue is added to
// issues.json: {n, at (seconds into the recording), said (the line and the one before), shots (names in shots/),
// window (the title of the window captured), source (voice or hotkey)}. The island says "Issue N noted" ("Issue N
// marked" for the key). A cue line within testCueJoin of the last one adds to that issue instead. Every testFlowEvery
// the newest frame is kept as a flow screenshot (shots/0001.jpg, as a meeting's) when the screen changed.
//
//	POST /api/voice/meeting/test (local) {routine?, title?, sound?, app?: {id, app, title}} → {ok, id} (id: the
//	recording's folder name; app: the window picked to test, meet_test_window.go)

const (
	meetKindMeeting = "meeting"
	meetKindTest    = "test"
	issuesFile      = "issues.json"
	testRingKeep    = 30 * time.Second
	testRingMost    = 40
	testIssueShots  = 6 // frames from the buffer per issue, besides the fresh capture
	testCueBefore   = 3 * time.Second
	testCueJoin     = 8 * time.Second
	testIssuesMost  = 200
	testTitleMost   = 80
	testSameFrame   = 0.002 // shotDiff below which a frame is the same as the one before
)

// The parts tests replace.
var (
	testRingEvery = time.Second
	testFlowEvery = 20 * time.Second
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
	Source string   `json:"source"` // voice or hotkey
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
	d.kind, d.imported, d.routine = mk.Kind, mk.Imported, mk.Routine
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
		flow := time.Now()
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
			if time.Since(flow) >= testFlowEvery {
				flow = time.Now()
				t.flowShot(r)
			}
		}
	}()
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
	if list, err := recWindows(); err == nil {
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
	for img.Bounds().Dx() > recShotWide {
		img = halve(img)
	}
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
	cut := 0
	for cut < len(t.ring) && (f.at.Sub(t.ring[cut].at) > testRingKeep || len(t.ring)-cut > testRingMost) {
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

// mark saves an issue: its frames, a fresh capture and issues.json. line: the cue line (nil: the key).
func (t *testRun) mark(v *voiceState, r *meetRun, source string, line, prev *voice.Line) {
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
	now := time.Now()
	from := now.Add(-5 * time.Second)
	said := ""
	var lineEnd time.Time
	if line != nil {
		from = r.start.Add(time.Duration(line.From)*time.Second/voice.Rate - testCueBefore)
		lineEnd = r.start.Add(time.Duration(line.To) * time.Second / voice.Rate)
		said = strings.TrimSpace(line.Text)
		if prev != nil && strings.TrimSpace(prev.Text) != "" {
			said = strings.TrimSpace(prev.Text) + " " + said
		}
	}
	t.mu.Lock()
	if line != nil && len(t.issues) > 0 && t.issues[len(t.issues)-1].Source == "voice" && !t.cueTo.IsZero() &&
		r.start.Add(time.Duration(line.From)*time.Second/voice.Rate).Sub(t.cueTo) <= testCueJoin {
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
	var frames []testFrame
	for _, f := range t.ring {
		if !f.at.Before(from) {
			frames = append(frames, f)
		}
	}
	n := len(t.issues) + 1
	t.mu.Unlock()
	frames = spread(frames, testIssueShots)
	if f, ok := testCapture(r); ok {
		frames = append(frames, f)
	}
	is := testIssue{N: n, At: clock.secs(r.pos()), Said: said, Shots: []string{}, Source: source}
	if line != nil {
		is.At = clock.secs(line.From)
	}
	var kept []recShot
	for i, f := range frames {
		s := clock.secs(f.pos)
		name := fmt.Sprintf("issue-%02d-%d-%02d-%02d-%02d.jpg", n, i+1, s/3600, s/60%60, s%60)
		if err := testSave(dir, name, f); err != nil {
			logf("voice: couldn't save an issue's screenshot: %v", recErr(err))
			continue
		}
		is.Shots = append(is.Shots, name)
		kept = append(kept, recShot{recShotsDir + "/" + name, f.pos})
		if f.window != "" {
			is.Window = f.window
		}
	}
	t.mu.Lock()
	t.issues = append(t.issues, is)
	if line != nil {
		t.cueTo = lineEnd
	} else {
		t.cueTo = time.Time{}
	}
	list := append([]testIssue(nil), t.issues...)
	t.mu.Unlock()
	issuesWrite(dir, list)
	m.mu.Lock()
	if m.state == recOn {
		m.shots.kept = append(m.shots.kept, kept...)
	}
	m.mu.Unlock()
	word := "noted"
	if source == "hotkey" {
		word = "marked"
	}
	v.meetCard(fmt.Sprintf("Issue %d %s", n, word), "")
	logf("voice: test session: issue %d %s (%d screenshots)", n, word, len(is.Shots))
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
