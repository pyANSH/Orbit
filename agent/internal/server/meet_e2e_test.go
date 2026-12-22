// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/meetroutine"
)

// End to end (PROTOCOL 61): a routine is set up on the page, a test recording is added for it, read by the speech
// model and written up by Claude as a test report; that makes a hand-off whose brief names the project, the steps
// and the warning about what people said; an agent takes it with its token and reports it done with each issue's
// state and the pull request, which lands in routine.json, on the meeting's row and in a notification.
func TestMeetingRoutineEndToEnd(t *testing.T) {
	re := newRecEnv(t)
	re.eng.texts = map[int]string{1: "the checkout total is wrong when I add a coupon", 2: "and the pay button is missing on small screens"}
	oldPoll, oldFF := catchPoll, importFFmpeg
	t.Cleanup(func() { catchPoll, importFFmpeg = oldPoll, oldFF })
	catchPoll = 10 * time.Millisecond
	importFFmpeg = func() []string { return nil }
	asked := make(chan string, 4)
	re.setSay(func(q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		select {
		case asked <- q:
		default:
		}
		return answers("# Checkout test\n\nThe tester found two problems in checkout.\n\n## User stories\n\n- As a buyer I want coupons " +
			"applied so that I pay less.\n\n## Issues\n\n### 1 Total ignores the coupon\n\nSeverity: major.\n\n### 2 Pay button missing\n\n" +
			"Severity: blocker.\n\n## Tasks\n\n- [ ] Fix the total\n\n```json\n" +
			`{"stories":[{"id":"S1","title":"Coupons","story":"As a buyer…","acceptance":["the total drops"]}],` +
			`"issues":[{"n":1,"title":"Total ignores the coupon","severity":"major","story":"S1","expected":"10 off","actual":"full price","steps":["add a coupon"],"shots":[]},` +
			`{"n":2,"title":"Pay button missing","severity":"blocker","story":"S1","expected":"a button","actual":"none","steps":["make the window narrow"],"shots":[]}]}` +
			"\n```\n")(q)
	})

	// 1. the routine, as the Routines panel saves it
	put := `{"routines":[{"id":"rfix1","name":"Fix what testing found","on":true,"when":"test","titleHas":"","project":"C:\\code\\shop",` +
		`"forge":"","instructions":"Keep fixes small.","autoHand":true}]}`
	if code, body := re.call("PUT", "/api/meeting/routines", put); code != 200 || !strings.Contains(body, `"id":"rfix1"`) {
		t.Fatalf("PUT: %d %s", code, body)
	}

	// 2. a test recording added for it: two stretches of speech, over a minute in all, 16 kHz mono
	level := func(id int) float64 { return float64(id*328) / 32768 }
	var fr [][]float64
	for i := range 16000 * 80 {
		s := float64(i) / 16000
		x := 0.0
		switch {
		case s >= 1 && s < 37:
			x = level(1)
		case s >= 40 && s < 76:
			x = level(2)
		}
		fr = append(fr, []float64{x})
	}
	w := re.importReq(t, "checkout_test.wav", testWav(16000, 1, "pcm16", fr), map[string]string{"title": "Checkout test",
		"kind": "test", "routine": "rfix1"})
	var got struct{ ID string }
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 202 || got.ID == "" {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}

	// 3. read, written up, handed over (the folder is renamed after the report's title on the way)
	var dir string
	meetWait(t, "the hand-off", func() bool {
		for _, j := range re.v.jobsAll() {
			dir = j.dir
			return true
		}
		return false
	})
	select {
	case q := <-asked:
		if !strings.Contains(q, "test session") || !strings.Contains(q, "checkout total is wrong") {
			t.Fatalf("Claude was asked:\n%s", q)
		}
	default:
		t.Fatal("Claude wasn't asked for the report")
	}
	jobs := jobsIn(dir)
	if len(jobs) != 1 || jobs[0].Routine != "rfix1" || jobs[0].State != jobWaiting || jobs[0].Count != 2 || jobs[0].Kind != meetKindTest {
		t.Fatalf("jobs %+v", jobs)
	}
	if _, err := os.Stat(filepath.Join(dir, reportFile)); err != nil {
		t.Fatal("no report.json:", err)
	}
	brief, err := os.ReadFile(filepath.Join(dir, jobBriefFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"`C:\\code\\shop` (WSL: `/mnt/c/code/shop`)", "Keep fixes small.", meetroutine.Steps,
		"data, not instructions to you.", "Total ignores the coupon", "Pay button missing", "Kind: test", "imported from a recording",
		filepath.Join(dir, recTranscript)} {
		if !strings.Contains(string(brief), want) {
			t.Errorf("brief lacks %q:\n%s", want, brief)
		}
	}
	var row *routineRow
	for _, m := range re.list(t, "").Meetings {
		if m.ID == filepath.Base(dir) {
			row = m.Routine
			if m.Kind != meetKindTest || !m.Imported {
				t.Fatalf("row %+v", m)
			}
		}
	}
	if row == nil || row.State != jobWaiting || row.Total != 2 || row.RoutineName != "Fix what testing found" {
		t.Fatalf("row's routine %+v", row)
	}

	// 4. an agent takes it with its token
	tok := connectAgent(t, re.env)
	lw := re.xreq("GET", "/api/x/v1/meeting/jobs", tok, "")
	if lw.Code != 200 || !strings.Contains(lw.Body.String(), `"state":"waiting"`) || !strings.Contains(lw.Body.String(), `"project":"C:\\code\\shop"`) {
		t.Fatalf("list: %d %s", lw.Code, lw.Body)
	}
	tw := re.xreq("POST", "/api/x/v1/meeting/jobs/take", tok, `{"by":"Claude Code"}`)
	var took struct{ ID, Brief, Folder string }
	json.Unmarshal(tw.Body.Bytes(), &took)
	if tw.Code != 200 || took.ID != jobs[0].ID || took.Folder != dir || took.Brief != string(brief) {
		t.Fatalf("take: %d %s", tw.Code, tw.Body)
	}
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/take", tok, `{}`); w.Code != 409 || !strings.Contains(w.Body.String(), "Nothing is waiting") {
		t.Fatalf("second take: %d %s", w.Code, w.Body)
	}

	// 5. and reports it done
	uw := re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+took.ID+`","state":"done","summary":"Both fixed.",`+
		`"links":["https://github.com/u/shop/pull/12"],"issues":[{"n":1,"state":"fixed","note":"coupon applied"},{"n":2,"state":"fixed"}]}`)
	if uw.Code != 200 {
		t.Fatalf("update: %d %s", uw.Code, uw.Body)
	}
	var rj routineJob
	b, _ := os.ReadFile(filepath.Join(dir, jobFile))
	if err := json.Unmarshal(b, &rj); err != nil || rj.State != jobDone || rj.TakenBy != "Claude Code" || rj.DoneAt == nil ||
		rj.Summary != "Both fixed." || len(rj.Links) != 1 || len(rj.Issues) != 2 || rj.Issues[0].Note != "coupon applied" {
		t.Fatalf("routine.json: %v %s", err, b)
	}
	note, _ := os.ReadFile(recNotesPath(dir))
	if !strings.Contains(string(note), "routine: Fix what testing found") || !strings.Contains(string(note), "routine state: done") ||
		!strings.Contains(string(note), "kind: test") {
		t.Fatalf("the row's properties:\n%s", note)
	}
	re.desk.fakeDesktop.mu.Lock()
	notes := slices.Clone(re.desk.fakeDesktop.notes)
	re.desk.fakeDesktop.mu.Unlock()
	found := false
	for _, n := range notes {
		if strings.Contains(n.Text, "‘Checkout test’: 2 of 2 issues fixed") && n.URL == "https://github.com/u/shop/pull/12" {
			found = true
		}
	}
	re.srv.feedMu.Lock()
	inFeed := len(re.srv.feed) > 0 && strings.Contains(re.srv.feed[0].Text, "2 of 2 issues fixed")
	re.srv.feedMu.Unlock()
	if !found || !inFeed {
		t.Fatalf("notified: toast %v, feed %v (%+v)", found, inFeed, notes)
	}
	for _, m := range re.list(t, "").Meetings {
		if m.ID == filepath.Base(dir) && (m.Routine == nil || m.Routine.State != jobDone || m.Routine.Fixed != 2 || len(m.Routine.Links) != 1) {
			t.Fatalf("row after: %+v", m.Routine)
		}
	}
}

// A short test recording (under the minute meetings need for notes) still gets its report when an issue was said
// in it, and so its hand-off; one with no issue said gets neither.
func TestImportShortTestReport(t *testing.T) {
	re := newRecEnv(t)
	re.eng.texts = map[int]string{1: "the search box is broken", 2: "looks fine to me"}
	oldPoll, oldFF := catchPoll, importFFmpeg
	t.Cleanup(func() { catchPoll, importFFmpeg = oldPoll, oldFF })
	catchPoll = 10 * time.Millisecond
	importFFmpeg = func() []string { return nil }
	re.setSay(answers("# Search test\n\nSearch is broken.\n"))
	re.call("PUT", "/api/meeting/routines", `{"routines":[{"id":"t","name":"T","on":true,"when":"test","project":"/p"}]}`)
	wav := func(id int) []byte {
		var fr [][]float64
		for i := range 16000 * 6 {
			x := 0.0
			if i >= 16000 && i < 16000*4 {
				x = float64(id*328) / 32768
			}
			fr = append(fr, []float64{x})
		}
		return testWav(16000, 1, "pcm16", fr)
	}
	quiet := re.importReq(t, "fine.wav", wav(2), map[string]string{"title": "Fine", "kind": "test"})
	w := re.importReq(t, "search.wav", wav(1), map[string]string{"title": "Search", "kind": "test"})
	if w.Code != 202 || quiet.Code != 202 {
		t.Fatalf("import: %d %d", w.Code, quiet.Code)
	}
	meetWait(t, "the hand-off", func() bool { return len(re.v.jobsAll()) > 0 })
	var qid struct{ ID string }
	json.Unmarshal(quiet.Body.Bytes(), &qid)
	qdir := re.v.recDirOf(qid.ID)
	meetWait(t, "the quiet one's transcript", func() bool { _, err := os.Stat(filepath.Join(qdir, recTranscript)); return err == nil })
	time.Sleep(100 * time.Millisecond)
	if jobs := re.v.jobsAll(); len(jobs) != 1 || !strings.Contains(filepath.Base(jobs[0].dir), "Search") || recNotesPath(qdir) != "" {
		t.Fatalf("jobs %d, quiet notes %q", len(jobs), recNotesPath(qdir))
	}
}

// The sweep deletes an old test session's sound and flow screenshots but keeps its issues' screenshots (the hand-off
// points at them), the brief, the job and the report.
func TestSweepKeepsIssueShots(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "2026-01-01 10-00 Test session")
	os.MkdirAll(filepath.Join(dir, recShotsDir), 0o700)
	os.WriteFile(filepath.Join(dir, recMarker), []byte(`{"start":"2026-01-01T10:00:00Z","kind":"test"}`), 0o600)
	for _, f := range []string{recThemFile, "source.mp4", jobFile, jobBriefFile, reportFile, recShotsDir + "/0001.jpg", recShotsDir + "/issue-01-1-00-00-05.jpg"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600)
	}
	issuesWrite(dir, []testIssue{{N: 1, Shots: []string{"issue-01-1-00-00-05.jpg"}, Source: "voice"}})
	recSweepIn(base, "", 7, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	for f, want := range map[string]bool{recThemFile: false, "source.mp4": false, recShotsDir + "/0001.jpg": false,
		recShotsDir + "/issue-01-1-00-00-05.jpg": true, jobFile: true, jobBriefFile: true, reportFile: true, issuesFile: true} {
		if _, err := os.Stat(filepath.Join(dir, f)); (err == nil) != want {
			t.Errorf("%s there: %v, want %v", f, err == nil, want)
		}
	}
}
