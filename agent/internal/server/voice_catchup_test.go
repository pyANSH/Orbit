// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/voice"
)

const sec = voice.Rate

// catchLevel is fakePCM as samples: what the fake model reads as text id.
func catchLevel(id int, secs float64) []float32 {
	s := make([]float32, int(secs*voice.Rate))
	for i := range s {
		s[i] = float32(id*328) / 32768
	}
	return s
}

// notesConvs are the Claude Code conversations that wrote notes, and what each was asked.
func (re *recEnv) notesConvs() [][]string {
	re.mu.Lock()
	defer re.mu.Unlock()
	var out [][]string
	for i, o := range re.opts {
		if filepath.Base(o.Prompt) == "notes-prompt.txt" {
			out = append(out, re.convs[i].questions())
		}
	}
	return out
}

// notesSaved waits for the notes' card to say they are saved.
func (re *recEnv) notesSaved(t *testing.T) {
	t.Helper()
	meetWait(t, "the notes", func() bool { c, _ := re.card(notesCardID); return c.Title == "Meeting notes saved" })
}

// catchSeg is a stretch of sound in one of a test recording's files: text id from..to seconds of the audio.
type catchSeg struct {
	id       int
	from, to float64
}

// catchFolder makes a recording as an earlier Orbit left it, in Orbit's data folder: the marker, the two audio files
// (secs long) and, when lines are given, transcript.md written as at the meeting's end.
func catchFolder(t *testing.T, re *recEnv, name string, mk catchMark, secs float64, me, them []catchSeg, lines []voice.Line) string {
	t.Helper()
	dir := filepath.Join(re.data, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 9, 13, 41, 0, 0, time.Local)
	if mk.Start == "" {
		mk.Start = start.Format(time.RFC3339)
	}
	if err := markWrite(dir, mk, start); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		name string
		segs []catchSeg
	}{{recMeFile, me}, {recThemFile, them}} {
		w, err := newWavTrack(dir, f.name)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range f.segs {
			if err := w.write(int(s.from*sec), catchLevel(s.id, s.to-s.from)); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.close(int(secs * sec)); err != nil {
			t.Fatal(err)
		}
	}
	if lines != nil {
		d := recDone{dir: dir, at: start, start: start, call: mk.Call, from: mk.From, gaps: mk.Gaps, lines: lines}
		if err := re.v.recWriteTranscript(&d); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// moved is where the recording first named name is now (the notes rename it), and its transcript.md.
func (re *recEnv) moved(t *testing.T) (string, string) {
	t.Helper()
	for _, base := range []string{re.data, filepath.Join(re.srv.vaultDir(), recMeetings)} {
		list, _ := os.ReadDir(base)
		for _, e := range list {
			if e.IsDir() {
				b, _ := os.ReadFile(filepath.Join(base, e.Name(), recTranscript))
				return filepath.Join(base, e.Name()), string(b)
			}
		}
	}
	t.Fatal("no recording")
	return "", ""
}

// inOrder checks that each of want is in s once, in this order.
func inOrder(t *testing.T, s string, want ...string) {
	t.Helper()
	at := -1
	for _, w := range want {
		i := strings.Index(s, w)
		if i < 0 || i < at || strings.Count(s, w) != 1 {
			t.Fatalf("%q not once, or out of order, in:\n%s", w, s)
		}
		at = i
	}
}

// A recorded meeting read by a model slower than the talk: the places the backlog drops are kept and written into the
// marker as they happen (numbers only); when it ends, transcript.md is written, the pass reads those places and the
// stretches still waiting from the WAV files with the meeting's model, the lines land in time order among the live
// ones, transcript.md is written again, the marker has no places left, and the notes are written once, from the whole
// transcript, only after that.
func TestCatchMeeting(t *testing.T) {
	re := newRecEnv(t)
	logs := captureLogs(t)
	re.eng.texts = map[int]string{1: "first part", 2: "second part", 3: "third part", 4: "fourth part"}
	re.set(func() { re.heavyThere = true })
	re.heavy.mu.Lock()
	re.heavy.delay = 300 * time.Millisecond
	re.heavy.mu.Unlock()
	re.cfg.Update(func(c *config.Config) error {
		c.Voice.Model, c.Voice.Meeting.AskOff = config.SpeechHeavy, true
		return nil
	})
	re.setSay(answers("# Catch up\nWith: Sam\n\nWe caught up.\n\n## Decisions\n\nNone."))
	if err := re.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	r := re.v.meetNow()
	if r.model != config.SpeechHeavy || r.rec.now() != recOn || !r.wait.Keep {
		t.Fatalf("model %s, recording %d, keep %v", r.model, r.rec.now(), r.wait.Keep)
	}
	from := r.rec.from
	for i := 1; i <= 4; i++ {
		who := voice.Me
		if i%2 == 0 {
			who = voice.Them
		}
		s := voice.Stretch{Who: who, From: from + i*30*sec, To: from + i*30*sec + 25*sec, Samples: catchLevel(i, 25)}
		r.rec.recAudio(who == voice.Me, s.From, s.Samples)
		r.queue(s)
	}
	dir := r.rec.dir
	meetWait(t, "the marker", func() bool { mk, _ := catchMarkOf(dir); return len(mk.Skipped) > 0 })
	r.mu.Lock()
	dropped, kept := r.wait.Dropped, slices.Clone(r.wait.Skipped)
	r.t.Add(voice.Them, from+45*sec, from+50*sec, "A live line between.")
	r.mu.Unlock()
	raw, _ := os.ReadFile(filepath.Join(dir, recMarker))
	var mk catchMark
	_ = json.Unmarshal(raw, &mk)
	if dropped == 0 || !slices.Equal(mk.Skipped, kept) || mk.Model != config.SpeechHeavy || mk.From != from || strings.Contains(string(raw), "part") {
		t.Fatalf("dropped %d, kept %+v, marker %s", dropped, kept, raw)
	}

	re.v.meetStop("")
	re.notesSaved(t)
	_, tr := re.moved(t)
	inOrder(t, tr, "] Me:** heavy: first part", "] Them:** A live line between.", "] Them:** heavy: second part",
		"] Me:** heavy: third part", "] Them:** heavy: fourth part")
	if !strings.Contains(tr, "**[01:00] Them:** heavy: second part") {
		t.Fatalf("the skipped line's time:\n%s", tr)
	}
	n := re.notesConvs()
	if len(n) != 1 || !strings.Contains(n[0][0], "heavy: second part") || !strings.Contains(n[0][0], "heavy: fourth part") {
		t.Fatalf("notes written %d times: %q", len(n), n)
	}
	d, _ := re.moved(t)
	if mk, _ := catchMarkOf(d); len(mk.Skipped) != 0 {
		t.Fatalf("places left in the marker: %+v", mk.Skipped)
	}
	l := logs()
	for _, want := range []string{"stretches left for after", "voice: reading ", " skipped stretches of the meeting …", " without speech, in "} {
		if !strings.Contains(l, want) {
			t.Fatalf("no %q in the log:\n%s", want, l)
		}
	}
	if strings.Contains(l, "stretches dropped") || strings.Contains(l, "part") {
		t.Fatalf("the log:\n%s", l)
	}
	if v := re.v.catchViews(); len(v) != 1 || !v[0].Ended || !strings.HasPrefix(v[0].Result, "") || v[0].Total == 0 {
		t.Fatalf("views %+v", v)
	}
	if _, ok := re.card(catchCardID); ok || re.v.catchStatus() != nil {
		t.Fatal("the progress stayed on the island")
	}
}

// The clock: a place on the meeting's clock is found in the audio files after recording started (from) and less the
// pauses (gaps); a place before recording, inside a pause, past the end or in a file that isn't there is simply not
// there.
func TestCatchClock(t *testing.T) {
	from, gaps := 5*sec, [][2]int{{20 * sec, 30 * sec}}
	for _, c := range []struct{ at, pos int }{{5 * sec, 0}, {12 * sec, 7 * sec}, {25 * sec, 15 * sec}, {40 * sec, 25 * sec}} {
		if p := recAudioPos(c.at, from, gaps); p != c.pos {
			t.Fatalf("audio position of %d: %d", c.at/sec, p/sec)
		}
	}
	for _, p := range []int{0, 7 * sec, 14 * sec, 15 * sec, 25 * sec} {
		if at := recMeetPos(p, from, gaps); recAudioPos(at, from, gaps) != p {
			t.Fatalf("back and forth: %d", p/sec)
		}
	}
	dir := t.TempDir()
	w, _ := newWavTrack(dir, recMeFile)
	w.write(7*sec, catchLevel(1, 2))
	w.close(30 * sec)
	got := func(p voice.Place) int {
		s, err := recPlaceAudio(dir, p, from, gaps)
		if err != nil {
			t.Fatal(err)
		}
		if s == nil {
			return -1
		}
		id, _ := (&fakeVoiceEngine{texts: map[int]string{1: "1"}}).Transcribe(s)
		return len(s)/sec*10 + len(id)
	}
	for _, c := range []struct {
		p    voice.Place
		want int
	}{
		{voice.Place{Who: voice.Me, From: 12 * sec, To: 14 * sec}, 21},   // 2 s, read as text 1
		{voice.Place{Who: voice.Me, From: 2 * sec, To: 4 * sec}, -1},     // before recording
		{voice.Place{Who: voice.Me, From: 22 * sec, To: 28 * sec}, -1},   // in the pause
		{voice.Place{Who: voice.Me, From: 2 * sec, To: 6 * sec}, 10},     // its part after recording started
		{voice.Place{Who: voice.Me, From: 60 * sec, To: 62 * sec}, -1},   // past the end
		{voice.Place{Who: voice.Them, From: 12 * sec, To: 14 * sec}, -1}, // that file isn't there
	} {
		if g := got(c.p); g != c.want {
			t.Fatalf("%+v: %d, want %d", c.p, g, c.want)
		}
	}
}

// After a restart the sweep resumes a recording whose marker still lists places: its transcript.md's lines go back on
// the meeting's clock, each place is read from the files (from and the pauses honoured; one before recording or in a
// pause isn't there and is counted; no words: no line; a Me line that is the PC's sound is left out), transcript.md is
// written again with the right times, the marker has no places left, and the notes follow.
func TestCatchResume(t *testing.T) {
	re := newRecEnv(t)
	re.eng.texts = map[int]string{1: "we start with pricing", 2: "we ship on friday", 3: "we ship on friday", 4: ""}
	mk := catchMark{Call: "Teams", From: 5 * sec, Gaps: [][2]int{{20 * sec, 30 * sec}}, Skipped: []voice.Place{
		{Who: voice.Them, From: 1 * sec, To: 3 * sec},             // before recording
		{Who: voice.Me, From: 12 * sec, To: 14 * sec},             // audio 7-9
		{Who: voice.Me, From: 22 * sec, To: 28 * sec},             // in the pause
		{Who: voice.Them, From: 40 * sec, To: 42 * sec},           // audio 25-27
		{Who: voice.Me, From: 40*sec + sec/2, To: 42*sec + sec/2}, // its echo
		{Who: voice.Me, From: 50 * sec, To: 52 * sec},             // no words
	}}
	lines := []voice.Line{{Who: voice.Them, From: 6 * sec, To: 8 * sec, Text: "hello everyone"},
		{Who: voice.Me, From: 45 * sec, To: 47 * sec, Text: "sounds good"}, {Who: voice.Them, From: 100 * sec, To: 102 * sec, Text: "see you"}}
	catchFolder(t, re, "2026-12-09 13-41 Teams call", mk, 90, []catchSeg{{1, 7, 9}, {3, 25.5, 27.5}, {4, 35, 37}},
		[]catchSeg{{2, 25, 27}}, lines)
	re.setSay(answers("# Pricing\nWith: Sam\n\nPricing.\n\n## Decisions\n\nNone."))
	re.v.recSweep()
	re.notesSaved(t)
	d, tr := re.moved(t)
	inOrder(t, tr, "**[00:01] Them:** hello everyone", "**[00:07] Me:** we start with pricing", "**[00:25] Them:** we ship on friday",
		"**[00:30] Me:** sounds good", "**[01:25] Them:** see you")
	if mk, _ := catchMarkOf(d); len(mk.Skipped) != 0 || mk.From != 5*sec || len(mk.Gaps) != 1 {
		t.Fatalf("marker after: %+v", mk)
	}
	v := re.v.catchViews()
	if len(v) != 1 || v[0].Result != "4 skipped parts read, 1 had no speech, 1 were the PC’s sound, 2 weren’t recorded" {
		t.Fatalf("views %+v", v)
	}
	if n := re.notesConvs(); len(n) != 1 || !strings.Contains(n[0][0], "[00:07] Me: we start with pricing") {
		t.Fatalf("notes %q", n)
	}
	re.v.recSweep() // nothing more to read: nothing starts
	if v := re.v.catchViews(); len(v) != 1 {
		t.Fatalf("a second sweep started a pass: %+v", v)
	}
}

// What comes first: while a meeting is on (or Dictation is busy) the pass waits, and says so on the island and in
// Settings; Write notes now ends it and the notes come from what was read; a pass that runs into its upper bound ends
// the same way; one that is let go reads to the end.
func TestCatchWaits(t *testing.T) {
	// Register first so newMeetEnv joins the readers before the polling interval changes back.
	oldPoll, oldMost := catchPoll, catchMost
	t.Cleanup(func() { catchPoll, catchMost = oldPoll, oldMost })
	re := newRecEnv(t)
	re.eng.texts = map[int]string{1: "alpha words", 2: "beta words"}
	re.setSay(answers("# Waited\nWith: unknown\n\nIt waited.\n\n## Decisions\n\nNone."))
	catchPoll = 10 * time.Millisecond
	// A new pass can say Waiting before its model even starts loading. Wait for a reader
	// to take the stretch before checking that live work holds it at the gate.
	waitForPass := func(n int, what string) {
		t.Helper()
		c := &re.v.meet.catch
		meetWait(t, what, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return len(c.jobs) == n && c.jobs[n-1].claimed > 0
		})
		if v := re.v.catchViews(); len(v) != n || !v[n-1].Waiting {
			t.Fatalf("%s: %+v", what, v)
		}
	}
	lines := []voice.Line{{Who: voice.Them, From: 0, To: 70 * sec, Text: "a long talk"}, {Who: voice.Me, From: 70 * sec, To: 71 * sec, Text: "the end"}}
	mk := catchMark{Skipped: []voice.Place{{Who: voice.Me, From: 72 * sec, To: 74 * sec}}}
	if err := re.v.meetStart(); err != nil { // a new meeting (not recorded until Start: nothing on disk)
		t.Fatal(err)
	}
	a := catchFolder(t, re, "2026-12-09 10-00 Meeting", mk, 80, []catchSeg{{1, 72, 74}}, nil, lines)
	re.v.recSweep()
	waitForPass(1, "the pass to wait")
	c, ok := re.card(catchCardID)
	if st := re.v.catchStatus(); !ok || !c.Quiet || len(c.Buttons) != 1 || c.Buttons[0].Label != "Write notes now" || st == nil ||
		st.Words != "Reading what was skipped: waiting for the meeting to end" || st.Card != catchCardID {
		t.Fatalf("card %+v, status %+v", c, st)
	}
	if code, body := re.call("POST", "/api/voice/meeting/now", `{"id":"`+filepath.Base(a)+`"}`); code != 200 {
		t.Fatalf("Write notes now: %d %s", code, body)
	}
	re.notesSaved(t)
	if v := re.v.catchViews(); v[0].Result != "0 skipped parts read, 0 had no speech; 1 left" {
		t.Fatalf("after Write notes now: %+v", v)
	}
	if n := re.notesConvs(); len(n) != 1 || strings.Contains(n[0][0], "alpha") {
		t.Fatalf("notes %q", n)
	}

	// the upper bound: the notes wait catchMost on the wall clock at most, whatever the pass waits for
	catchMost = 200 * time.Millisecond
	re.srv.HideCard(notesCardID)
	catchFolder(t, re, "2026-12-09 11-00 Meeting", mk, 80, []catchSeg{{2, 72, 74}}, nil, lines)
	re.v.recSweep()
	re.notesSaved(t)
	if v := re.v.catchViews(); len(v) != 2 || !strings.HasPrefix(v[1].Result, "0 skipped parts read, 0 had no speech; 1 left after ") {
		t.Fatalf("after the bound: %+v", v)
	}
	re.v.meetStop("")

	// Dictation goes first too; let go, the pass reads to the end
	catchMost = time.Hour
	re.srv.HideCard(notesCardID)
	catchFolder(t, re, "2026-12-09 12-00 Meeting", mk, 80, []catchSeg{{2, 72, 74}}, nil, lines)
	func() {
		re.v.dict.mu.Lock()
		re.v.dict.q = []*dictRun{{}}
		re.v.dict.mu.Unlock()
		defer func() { // release the reader even if the assertion fails, before cleanup waits for the notes
			re.v.dict.mu.Lock()
			re.v.dict.q = nil
			re.v.dict.mu.Unlock()
		}()
		re.v.recSweep()
		waitForPass(3, "the pass to wait for Dictation")
	}()
	re.notesSaved(t)
	if v := re.v.catchViews(); v[2].Result != "1 skipped parts read, 0 had no speech" {
		t.Fatalf("after Dictation: %+v", v)
	}
}

// A reading after the meeting goes after every other reading waiting for the processor: a command's and a meeting's.
func TestCatchGateLast(t *testing.T) {
	var g heavyGate
	ctx := context.Background()
	off, one := func() bool { return false }, func() int { return 1 }
	if err := g.enter(ctx, false); err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 3)
	go func() { g.enterBack(ctx, "m", true, off, one); order <- "after"; g.leaveBack("m") }()
	time.Sleep(20 * time.Millisecond)
	go func() { g.enter(ctx, false); order <- "meeting"; time.Sleep(10 * time.Millisecond); g.leave() }()
	go func() { g.enter(ctx, true); order <- "command"; time.Sleep(10 * time.Millisecond); g.leave() }()
	time.Sleep(20 * time.Millisecond)
	g.leave()
	got := []string{<-order, <-order, <-order}
	if got[2] != "after" || got[0] != "command" {
		t.Fatalf("order %q", got)
	}
	cctx, cancel := context.WithCancel(ctx)
	g.enter(ctx, false)
	cancel()
	if err := g.enterBack(cctx, "m", true, off, one); err == nil {
		t.Fatal("a cancelled wait went in")
	}
	g.leave()
}

// A pass that can't finish (its model isn't there, a file can't be read) still ends in transcript.md and the notes,
// with the places taken out of the marker so it doesn't start again.
func TestCatchFails(t *testing.T) {
	re := newRecEnv(t)
	re.setSay(answers("# Failed\nWith: unknown\n\nNotes anyway.\n\n## Decisions\n\nNone."))
	lines := []voice.Line{{Who: voice.Them, From: 0, To: 70 * sec, Text: "a long talk"}, {Who: voice.Me, From: 70 * sec, To: 71 * sec, Text: "the end"}}
	mk := catchMark{Model: config.SpeechHeavy, Skipped: []voice.Place{{Who: voice.Me, From: 72 * sec, To: 74 * sec}}}
	catchFolder(t, re, "2026-12-09 10-00 Meeting", mk, 80, []catchSeg{{1, 72, 74}}, nil, lines)
	re.v.recSweep()
	re.notesSaved(t)
	d, tr := re.moved(t)
	if v := re.v.catchViews(); len(v) != 1 || !strings.Contains(v[0].Result, "stopped: "+modelMissing(config.SpeechHeavy)) {
		t.Fatalf("views %+v", v)
	}
	if mk, _ := catchMarkOf(d); len(mk.Skipped) != 0 || !strings.Contains(tr, "a long talk") || len(re.notesConvs()) != 1 {
		t.Fatalf("marker %+v, transcript:\n%s", mk, tr)
	}
}

// A meeting that isn't recorded keeps nothing and writes nothing (the log says "dropped"); with the switch off a
// recorded meeting drops them as before: no places in the marker, no pass, the notes at once.
func TestCatchOffAndUnrecorded(t *testing.T) {
	for _, recorded := range []bool{false, true} {
		re := newRecEnv(t)
		logs := captureLogs(t)
		re.set(func() { re.heavyThere = true })
		re.heavy.mu.Lock()
		re.heavy.delay = 200 * time.Millisecond
		re.heavy.mu.Unlock()
		re.cfg.Update(func(c *config.Config) error {
			c.Voice.Model, c.Voice.Meeting.AskOff = config.SpeechHeavy, true
			c.Voice.Meeting.Record, c.Voice.Meeting.CatchOff = recorded, recorded
			return nil
		})
		if err := re.v.meetStart(); err != nil {
			t.Fatal(err)
		}
		r := re.v.meetNow()
		for i := 1; i <= 4; i++ {
			s := voice.Stretch{Who: voice.Me, From: i * 30 * sec, To: i*30*sec + 25*sec, Samples: catchLevel(i, 25)}
			r.queue(s)
		}
		r.mu.Lock()
		dropped, kept := r.wait.Dropped, r.wait.Skipped
		r.mu.Unlock()
		dir := ""
		if r.rec != nil {
			dir = r.rec.dir
		}
		re.v.meetStop("")
		re.v.meet.notes.Wait()
		if dropped == 0 || kept != nil {
			t.Fatalf("recorded %v: dropped %d, kept %+v", recorded, dropped, kept)
		}
		l := logs()
		if !strings.Contains(l, "stretches dropped") || strings.Contains(l, "left for after") || strings.Contains(l, "voice: reading") {
			t.Fatalf("recorded %v, log:\n%s", recorded, l)
		}
		if !recorded {
			if _, err := os.Stat(re.data); err == nil || re.meetings(t) != nil {
				t.Fatal("an unrecorded meeting wrote something")
			}
			continue
		}
		if mk, ok := catchMarkOf(dir); !ok || len(mk.Skipped) != 0 || len(re.v.catchViews()) != 0 {
			t.Fatalf("with the switch off: marker %+v", mk)
		}
	}
}

// Read again from the sound: the recording's files are cut and read as live, offline, with the meeting model as set
// now; the old transcript stays until the new one is complete, then is replaced, and the notes are written again (the
// old ones go). Stopped before the end, nothing changes. Settings lists the recordings whose sound is there.
func TestCatchAgain(t *testing.T) {
	re := newRecEnv(t)
	re.eng.texts = map[int]string{1: "hello there", 2: "hi back", 3: "the plan is", 4: "sounds right", 5: "bye now"}
	oldPoll := catchPoll
	t.Cleanup(func() { catchPoll = oldPoll })
	catchPoll = 10 * time.Millisecond
	re.setSay(answers("# New notes\nWith: Sam\n\nRead again.\n\n## Decisions\n\nNone."))
	name := "2026-12-09 — Old notes"
	dir := catchFolder(t, re, name, catchMark{Call: "Teams"}, 80, []catchSeg{{1, 1, 14}, {3, 31, 44}, {5, 61, 74}},
		[]catchSeg{{2, 16, 29}, {4, 46, 59}}, []voice.Line{{Who: voice.Me, From: 0, To: sec, Text: "old words"}})
	os.WriteFile(dir+".md", []byte("# Old notes\n"), 0o600)
	old, _ := os.ReadFile(filepath.Join(dir, recTranscript))

	list := func() map[string]json.RawMessage {
		_, body := re.call("GET", "/api/voice/meeting/notes", "")
		var out map[string]json.RawMessage
		json.Unmarshal([]byte(body), &out)
		return out
	}
	if s := string(list()["sound"]); !strings.Contains(s, `"id":"`+name+`"`) || !strings.Contains(s, `"notes":true`) {
		t.Fatalf("sound list %s", s)
	}
	if code, _ := re.call("POST", "/api/voice/meeting/again", `{"id":"../x"}`); code != 404 {
		t.Fatalf("a path from outside: %d", code)
	}
	if err := re.v.meetStart(); err != nil { // it waits for this one
		t.Fatal(err)
	}
	if code, body := re.call("POST", "/api/voice/meeting/again", `{"id":"`+name+`"}`); code != 202 {
		t.Fatalf("again: %d %s", code, body)
	}
	meetWait(t, "the pass to wait", func() bool { v := re.v.catchViews(); return len(v) == 1 && v[0].Waiting && v[0].Again })
	if c, _ := re.card(catchCardID); c.Buttons[0].Label != "Stop" {
		t.Fatalf("card %+v", c)
	}
	if code, _ := re.call("POST", "/api/voice/meeting/now", `{"id":"`+name+`"}`); code != 200 {
		t.Fatal("Stop")
	}
	meetWait(t, "the pass to end", func() bool { v := re.v.catchViews(); return len(v) == 1 && v[0].Ended })
	re.v.meet.notes.Wait()
	if now, _ := os.ReadFile(filepath.Join(dir, recTranscript)); string(now) != string(old) || len(re.notesConvs()) != 0 {
		t.Fatalf("stopped, but the transcript changed:\n%s", now)
	}

	re.v.meetStop("")
	if code, body := re.call("POST", "/api/voice/meeting/again", `{"id":"`+name+`"}`); code != 202 {
		t.Fatalf("again: %d %s", code, body)
	}
	re.notesSaved(t)
	d, tr := re.moved(t)
	inOrder(t, tr, "**[00:0", "Me:** hello there", "Them:** hi back", "Me:** the plan is", "Them:** sounds right", "Me:** bye now")
	if strings.Contains(tr, "old words") || filepath.Base(d) != "2026-12-09 — New notes" {
		t.Fatalf("%s:\n%s", d, tr)
	}
	if _, err := os.Stat(filepath.Join(re.data, name+".md")); err == nil {
		t.Fatal("the old notes stayed")
	}
	if b, _ := os.ReadFile(d + ".md"); !strings.Contains(string(b), "Read again.") {
		t.Fatalf("new notes:\n%s", b)
	}
	if v := re.v.catchViews(); len(v) != 1 || v[0].Result != "5 parts read, 0 had no speech" {
		t.Fatalf("views %+v", v)
	}
}

// call is a request from this PC: its status and body.
func (re *recEnv) call(method, path, body string) (int, string) {
	w := re.req(method, path, local, testKey, body)
	return w.Code, w.Body.String()
}

// The switch: on by default, in GET /api/voice's meeting, and PUT turns it off (stored as catchOff) and on again.
func TestCatchSetting(t *testing.T) {
	re := newRecEnv(t)
	if !re.v.meetView().Catch {
		t.Fatal("off by default")
	}
	for _, on := range []bool{false, true} {
		body := `{"enabled":false,"meeting":{"catch":false}}` // voice off: this Linux can't run it
		if on {
			body = `{"enabled":false,"meeting":{"catch":true}}`
		}
		if code, out := re.call("PUT", "/api/voice", body); code != 200 || !strings.Contains(out, `"catch":`+map[bool]string{true: "true", false: "false"}[on]) {
			t.Fatalf("PUT %s: %d %s", body, code, out)
		}
		if re.cfg.Get().Voice.Meeting.CatchOff == on {
			t.Fatalf("stored catchOff %v", !on)
		}
	}
}
