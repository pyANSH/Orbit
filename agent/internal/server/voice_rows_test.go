// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"orbit/internal/vault"
	"orbit/internal/voice"
)

// A meeting's name is "<date> — <title>": the title a safe file name of at most 80 characters cut at a word, no dot
// or space at the end; without a usable title, "<App> call HH-MM" or "Meeting HH-MM".
func TestRecRowName(t *testing.T) {
	at := time.Date(2026, 12, 9, 11, 17, 0, 0, time.Local)
	long := strings.Repeat("Quarterly pricing review ", 6) // 150 characters
	for _, c := range []struct{ title, call, want string }{
		{"Pricing review", "", "2026-12-09 — Pricing review"},
		{"  Pricing: Q1/Q2 *draft* <v2>?  ", "", "2026-12-09 — Pricing Q1 Q2 draft v2"},
		{"Kick-off (phase #2) [Acme].", "", "2026-12-09 — Kick-off (phase 2) Acme"},
		{"Budget\u202Etxt.exe", "", "2026-12-09 — Budgettxt.exe"},
		{"", "Zoom", "2026-12-09 — Zoom call 11-17"},
		{"", "", "2026-12-09 — Meeting 11-17"},
		{"???", "", "2026-12-09 — Meeting 11-17"},
		{"...", "Teams", "2026-12-09 — Teams call 11-17"},
	} {
		if got := recRowName(at, c.title, c.call); got != c.want {
			t.Errorf("%q: %q, want %q", c.title, got, c.want)
		}
	}
	got := recRowName(at, long, "")
	title := strings.TrimPrefix(got, "2026-12-09 — ")
	if n := len([]rune(title)); n > recTitleMax || n < 60 || strings.HasSuffix(title, " ") || !strings.HasPrefix(long, title+" ") {
		t.Fatalf("long: %q (%d)", got, n)
	}
	wide := strings.Repeat("会議の議事録 ", 20) // three bytes a character: cut by bytes
	if got := recRowName(at, wide, ""); len(got) > 120-len(" 99.md") || strings.HasSuffix(got, " ") {
		t.Fatalf("wide: %q (%d bytes)", got, len(got))
	}
}

// Claude's reply: the With: line goes into with (unknown or missing: none), the first paragraph after it is the
// summary as one line of plain text, at most 1,000 characters cut at a sentence or a word.
func TestNotesSplit(t *testing.T) {
	p := notesSplit("# Pricing review\n**With:** Sam Lee, *Acme Corp*; sam lee, unknown\n\nWe agreed on **new** prices for [Kestrel](https://x.example)\nand `tiers` ![a](0001.jpg) for snake_case users.\n\n## Decisions\n\nNone.")
	if p.title != "Pricing review" || !slices.Equal(p.with, []string{"Sam Lee", "Acme Corp"}) ||
		p.summary != "We agreed on new prices for Kestrel and tiers for snake_case users." ||
		p.body != "# Pricing review\n\nWe agreed on **new** prices for [Kestrel](https://x.example)\nand `tiers` ![a](0001.jpg) for snake_case users.\n\n## Decisions\n\nNone." {
		t.Fatalf("%+v", p)
	}
	if p := notesSplit("# T\nWith: unknown\n\nShort."); p.with != nil || p.summary != "Short." || strings.Contains(p.body, "With") {
		t.Fatalf("unknown: %+v", p)
	}
	if p := notesSplit("# T\n\nWe met with: the team.\n\n## Decisions"); p.with != nil || p.summary != "We met with: the team." {
		t.Fatalf("no With line: %+v", p)
	}
	if p := notesSplit("# T\n\nWith: Ana\n\nWe met.\n\n## Decisions"); p.body != "# T\n\nWe met.\n\n## Decisions" || p.summary != "We met." {
		t.Errorf("a blank line before With: %+v", p) // the With: line goes with the blank lines after it
	}
	if p := notesSplit("# T\nWith: Ana\n\n## Decisions\n\nNone."); p.summary != "" || !slices.Equal(p.with, []string{"Ana"}) {
		t.Fatalf("no summary: %+v", p)
	}
	if p := notesSplit("No title here.\n\n## Decisions"); p.title != "" || p.summary != "No title here." {
		t.Fatalf("no title: %+v", p)
	}
	sentences := strings.Repeat("This is one sentence of the summary. ", 40) // 1,480 characters
	if s := notesSplit("# T\n\n" + sentences).summary; len(s) > recSummaryMax || !strings.HasSuffix(s, "summary.") {
		t.Fatalf("sentences: %d %q", len(s), s[len(s)-20:])
	}
	words := strings.Repeat("word ", 300) // no sentence end
	if s := notesSplit("# T\n\n" + words).summary; len([]rune(s)) > recSummaryMax || !strings.HasSuffix(s, "word…") {
		t.Fatalf("words: %d %q", len(s), s[len(s)-20:])
	}
}

// Only this meeting's own screenshots are shown, each once, rewritten to the folder's path; a web address, another
// path or one shown already go with their line; HTML that could show something is written as text. The links follow
// the format the notes viewer reads: spaces, brackets, %, #, ? written %XX.
func TestNotesImages(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "2026-12-09 11-17 Meeting")
	shots := []recShot{{"shots/0001.jpg", 0}, {"shots/0002.jpg", 0}, {"shots/0003.jpg", 0}, {"shots/0004.jpg", 0}}
	prefix := linkPath("2026-12-09 — Q1 (draft) #2 100%?") + "/"
	if prefix != "2026-12-09%20—%20Q1%20%28draft%29%20%232%20100%25%3F/" {
		t.Fatalf("prefix %q", prefix)
	}
	body := strings.Join([]string{
		"Intro.",
		"![Pricing slide](0001.jpg)",
		"![The plan](shots/0002.jpg \"title\")",
		"![Full path](" + filepath.Join(dir, "shots", "0003.jpg") + ")",
		"![Again](0001.jpg)",
		"![Tracker](https://evil.example/0004.jpg)",
		"![Other](C:/Users/me/0004.jpg)",
		"![Up](../0004.jpg)",
		"![[0004.jpg|Wiki]]",
		"Text <img src=\"https://evil.example/x.png\"> here.",
		"![ref][1]",
		"Outro.",
	}, "\n")
	got := notesImages(body, shots, []string{dir}, prefix)
	want := strings.Join([]string{
		"Intro.",
		"![Pricing slide](" + prefix + "shots/0001.jpg)",
		"![The plan](" + prefix + "shots/0002.jpg)",
		"![Full path](" + prefix + "shots/0003.jpg)",
		"![Wiki](" + prefix + "shots/0004.jpg)",
		"Text &lt;img src=\"https://evil.example/x.png\"> here.",
		"Outro.",
	}, "\n")
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if got := notesImages("![a](0009.jpg)\nok", shots, []string{dir}, ""); got != "ok" {
		t.Fatalf("not a screenshot of this meeting: %q", got)
	}
}

// rowsEnv is a recording env with the vault open and a finished recording's folder in its Meetings.
func rowsEnv(t *testing.T, reply string) (*recEnv, recDone) {
	re := newRecEnv(t)
	vt, err := re.srv.vaultOpen()
	if err != nil {
		t.Fatal(err)
	}
	re.setSay(answers(reply))
	start := time.Date(2026, 12, 9, 11, 17, 0, 0, time.Local)
	name := "2026-12-09 11-17 Meeting"
	dir := filepath.Join(vt.Root(), recMeetings, name)
	os.MkdirAll(filepath.Join(dir, recShotsDir), 0o700)
	for _, f := range []string{recMeFile, recThemFile, "shots/0001.jpg", "shots/0002.jpg"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600)
	}
	mark, _ := json.Marshal(map[string]any{"start": start.Format(time.RFC3339), "call": ""})
	os.WriteFile(filepath.Join(dir, recMarker), mark, 0o600)
	d := recDone{dir: dir, note: recMeetings + "/" + name, at: start, start: start,
		lines: []voice.Line{{Who: voice.Them, From: 0, To: 70 * voice.Rate, Text: "Let's look at the pricing slide."}},
		shots: []recShot{{"shots/0001.jpg", 0}, {"shots/0002.jpg", 10 * voice.Rate}}}
	return re, d
}

// The notes become a row of the Meetings database (made when there is none, never changed when there is), with the
// screenshot Claude placed shown; Claude was told each screenshot's time, file name and path. The meeting tools
// find the notes beside the folder.
func TestNotesRow(t *testing.T) {
	re, d := rowsEnv(t, "# Pricing (Q1) review\nWith: Acme\n\nWe set prices.\n\n![Pricing slide](0002.jpg)\n\n## Decisions\n\nNone.")
	vt, _ := re.srv.vaultOpen()
	mine := vault.Schema{Name: "My meetings", Fields: []vault.Field{{Name: "date", Type: vault.FDate}, {Name: "agendas", Type: vault.FMulti}}}
	if _, err := vt.CreateDB(recMeetings, mine); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(vt.Root(), recMeetings, vault.SchemaFile))
	re.v.recNotes(d)
	after, _ := os.ReadFile(filepath.Join(vt.Root(), recMeetings, vault.SchemaFile))
	if string(before) != string(after) {
		t.Fatalf("the owner's database changed:\n%s", after)
	}
	q := re.convs[len(re.convs)-1].questions()[0]
	if !strings.Contains(q, "[00:10] 0002.jpg "+filepath.Join(d.dir, "shots", "0002.jpg")+"\n") || !strings.Contains(q, notesShotsAsk) {
		t.Fatalf("question %q", q)
	}
	name := "2026-12-09 — Pricing (Q1) review"
	row := filepath.Join(vt.Root(), recMeetings, name+".md")
	b, err := os.ReadFile(row)
	link := "2026-12-09%20—%20Pricing%20%28Q1%29%20review/"
	if err != nil || !strings.Contains(string(b), "![Pricing slide]("+link+"shots/0002.jpg)") ||
		!strings.Contains(string(b), "[00:10]("+link+"shots/0002.jpg)") || !strings.Contains(string(b), "date: 2026-12-09T11:17\n") {
		t.Fatalf("row %v:\n%s", err, b)
	}
	if _, err := os.Stat(filepath.Join(vt.Root(), recMeetings, name, recMarker)); err != nil {
		t.Fatal("the folder wasn't renamed")
	}
	n, err := vt.Read(recMeetings + "/" + name + ".md")
	if err != nil || !slices.ContainsFunc(n.Links, func(l vault.Link) bool { return l.Path == recMeetings+"/"+name+"/shots/0002.jpg" }) {
		t.Fatalf("the vault reads the links as %q (%v)", n.Links, err)
	}
	list := re.v.pastMeetings(nil)
	if len(list) != 1 || list[0].name != name {
		t.Fatalf("past %+v", list)
	}
	if text, err := re.v.toolMeeting(nil, name, "notes"); err != nil || !strings.Contains(text, "We set prices.") {
		t.Fatalf("notes %q %v", text, err)
	}

	// no database yet: made; a second meeting with the same title: " 2"
	os.Remove(filepath.Join(vt.Root(), recMeetings, vault.SchemaFile))
	_, d2 := rowsEnvIn(t, re, "2026-12-09 15-00 Meeting")
	re.v.recNotes(d2)
	if _, err := os.Stat(filepath.Join(vt.Root(), recMeetings, name+" 2.md")); err != nil {
		t.Fatal("a taken name wasn't numbered")
	}
	if db, err := vt.DB(recMeetings); err != nil || db.Name != "Meetings" || !slices.EqualFunc(db.Fields, recMeetingsDB.Fields,
		func(a, b vault.Field) bool { return a.Name == b.Name && a.Type == b.Type }) {
		t.Fatalf("database %+v %v", db, err)
	}
}

// rowsEnvIn adds another finished recording's folder to re's Meetings.
func rowsEnvIn(t *testing.T, re *recEnv, name string) (*recEnv, recDone) {
	vt, _ := re.srv.vaultOpen()
	dir := filepath.Join(vt.Root(), recMeetings, name)
	os.MkdirAll(dir, 0o700)
	start := time.Date(2026, 12, 9, 15, 0, 0, 0, time.Local)
	mark, _ := json.Marshal(map[string]any{"start": start.Format(time.RFC3339)})
	os.WriteFile(filepath.Join(dir, recMarker), mark, 0o600)
	return re, recDone{dir: dir, note: recMeetings + "/" + name, at: start, start: start,
		lines: []voice.Line{{Who: voice.Them, From: 0, To: 70 * voice.Rate, Text: "Again."}}}
}

// When the folder can't be renamed, the notes go in it as notes.md, as before (one line logged), and nothing is lost;
// the tools and Open find them there. The same in Orbit's data folder, as plain files.
func TestNotesRenameFails(t *testing.T) {
	re, d := rowsEnv(t, "# Pricing review\nWith: Acme\n\nWe set prices.\n\n![Slide](0001.jpg)")
	log := captureLog(t)
	parent := filepath.Dir(d.dir)
	for i := 1; i < 100; i++ { // every name taken: the rename fails
		n := "2026-12-09 — Pricing review"
		if i > 1 {
			n += " " + strconv.Itoa(i)
		}
		os.WriteFile(filepath.Join(parent, n+".md"), []byte("mine"), 0o600)
	}
	re.v.recNotes(d)
	b, err := os.ReadFile(filepath.Join(d.dir, recNotes))
	if err != nil || !strings.Contains(string(b), "![Slide](shots/0001.jpg)") || !strings.Contains(string(b), "[Transcript](transcript.md)") ||
		!strings.Contains(string(b), "with:\n  - Acme") {
		t.Fatalf("notes.md %v:\n%s", err, b)
	}
	if !strings.Contains(log(), "voice: couldn't rename the meeting's folder, so its notes are in it as notes.md: no free name") {
		t.Fatalf("log:\n%s", log())
	}
	if strings.Contains(log(), "Pricing") {
		t.Fatal("the log has the meeting's title")
	}
	re.srv.cardClicked(notesCardID, "open")
	if re.srv.intent.open != "note:"+d.note+"/"+recNotes {
		t.Fatalf("open %q", re.srv.intent.open)
	}
	if text, err := re.v.toolMeeting(nil, filepath.Base(d.dir), "notes"); err != nil || !strings.Contains(text, "We set prices.") {
		t.Fatalf("tool %q %v", text, err)
	}

	// Orbit's data folder: the same layout, as plain files, no database
	data := filepath.Join(re.data, "2026-12-09 16-00 Zoom call")
	os.MkdirAll(data, 0o700)
	os.WriteFile(filepath.Join(data, recMarker), []byte(`{"start":"2026-12-09T16:00:00Z","call":"Zoom"}`), 0o600)
	var opened string
	recOpenPath = func(p string) error { opened = p; return nil }
	at := time.Date(2026, 12, 9, 16, 0, 0, 0, time.Local)
	re.setSay(answers("No title, just notes."))
	re.v.recNotes(recDone{dir: data, at: at, start: at, call: "Zoom", lines: d.lines})
	row := filepath.Join(re.data, "2026-12-09 — Zoom call 16-00.md")
	if b, err := os.ReadFile(row); err != nil || !strings.Contains(string(b), "# Zoom call, 9 December 2026 16:00") {
		t.Fatalf("data folder's row %v:\n%s", err, b)
	}
	if _, err := os.Stat(filepath.Join(re.data, vault.SchemaFile)); err == nil {
		t.Fatal("a database in the data folder")
	}
	re.srv.cardClicked(notesCardID, "open")
	if opened != row {
		t.Fatalf("opened %q", opened)
	}
}

// The sweep keeps the screenshots the notes show; the others and the audio go as before.
func TestRecordSweepShown(t *testing.T) {
	re, d := rowsEnv(t, "# Pricing review\n\nWe set prices.\n\n![Slide](0002.jpg)")
	re.v.recNotes(d)
	dir := filepath.Join(filepath.Dir(d.dir), "2026-12-09 — Pricing review")
	recSweepIn(filepath.Dir(dir), "", 7, d.start.Add(8*24*time.Hour))
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(dir, p)); return err == nil }
	if exists(recMeFile) || exists("shots/0001.jpg") || !exists("shots/0002.jpg") {
		t.Fatalf("after the sweep: me %v, 0001 %v, 0002 %v", exists(recMeFile), exists("shots/0001.jpg"), exists("shots/0002.jpg"))
	}
	if !exists(recMarker) {
		t.Fatal("the marker went")
	}
}

// Folders earlier builds made (the marker and notes.md in them) move to the new layout at the first sweep: renamed
// after their title, the notes beside them with date and summary and their links rewritten; folders without the
// marker or without notes.md stay as they are, and a second run changes nothing.
func TestRecordMoveOld(t *testing.T) {
	re := newRecEnv(t)
	vt, err := re.srv.vaultOpen()
	if err != nil {
		t.Fatal(err)
	}
	log := captureLog(t)
	meetings := filepath.Join(vt.Root(), recMeetings)
	mk := func(base, name, start, notes string, mark bool) string {
		d := filepath.Join(base, name)
		os.MkdirAll(filepath.Join(d, recShotsDir), 0o700)
		os.WriteFile(filepath.Join(d, recShotsDir, "0001.jpg"), []byte("x"), 0o600)
		os.WriteFile(filepath.Join(d, recTranscript), []byte("# Transcript\n"), 0o600)
		switch {
		case mark && start == "":
			os.WriteFile(filepath.Join(d, recMarker), []byte(`{"call":"Zoom"}`), 0o600)
		case mark:
			os.WriteFile(filepath.Join(d, recMarker), []byte(`{"start":"`+start+`","call":"Zoom"}`), 0o600)
		}
		if notes != "" {
			os.WriteFile(filepath.Join(d, recNotes), []byte(notes), 0o600)
		}
		return d
	}
	old := "---\nmeeting: 2026-12-08T11:17\ntags:\n  - meeting\n  - meeting-notes\n---\n\n# Launch plan\n\nWe planned the *launch*.\n\n" +
		"## Decisions\n\nNone.\n\n## Recording\n\n- [Transcript](transcript.md)\n- [My microphone](audio-me.wav)\n" +
		"- Screenshots (1, in shots/): [00:00](shots/0001.jpg)\n- [Elsewhere](https://example.com/x)\n"
	start := time.Date(2026, 12, 8, 11, 17, 0, 0, time.Local).Format(time.RFC3339)
	mk(meetings, "2026-12-08 11-17 Zoom call", start, old, true)
	mk(meetings, "2026-12-08 15-00 Meeting", "", "---\nmeeting: 2026-12-08T15:00\n---\n\n# Meeting, 8 December 2026 15:00\n\nShort.\n", true)
	mk(meetings, "2026-12-07 09-00 Meeting", start, "", true)            // no notes: stays
	mk(meetings, "Not Orbithread's", start, "# Mine\n", false)              // no marker: never touched
	mk(re.data, "2026-12-06 10-00 Meeting", start, "# Data one\n", true) // the data folder: plain files
	re.v.recMoveOld()

	ls := func(d string) []string {
		var out []string
		filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
			if rel, _ := filepath.Rel(d, p); rel != "." && !strings.HasPrefix(filepath.Base(p), ".") {
				out = append(out, filepath.ToSlash(rel))
			}
			return nil
		})
		return out
	}
	if got := ls(meetings); !slices.Contains(got, "2026-12-08 — Launch plan.md") || !slices.Contains(got, "2026-12-08 — Launch plan/shots/0001.jpg") ||
		slices.Contains(got, "2026-12-08 — Launch plan/notes.md") || !slices.Contains(got, "2026-12-08 — Zoom call 15-00.md") ||
		!slices.Contains(got, "2026-12-07 09-00 Meeting/transcript.md") || !slices.Contains(got, "Not Orbithread's/notes.md") ||
		!slices.Contains(got, vault.SchemaFile) {
		t.Fatalf("Meetings: %q", got)
	}
	b, _ := os.ReadFile(filepath.Join(meetings, "2026-12-08 — Launch plan.md"))
	p := "2026-12-08%20—%20Launch%20plan/"
	for _, want := range []string{"date: 2026-12-08T11:17\n", "summary: We planned the launch.\n", "meeting: 2026-12-08T11:17\n",
		"[Transcript](" + p + "transcript.md)", "[My microphone](" + p + "audio-me.wav)", "[00:00](" + p + "shots/0001.jpg)",
		"[Elsewhere](https://example.com/x)"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("no %q in\n%s", want, b)
		}
	}
	if got := ls(re.data); !slices.Equal(got, []string{"2026-12-08 — Data one", "2026-12-08 — Data one/shots",
		"2026-12-08 — Data one/shots/0001.jpg", "2026-12-08 — Data one/transcript.md", "2026-12-08 — Data one.md"}) {
		t.Fatalf("data: %q", got)
	}
	if !strings.Contains(log(), "voice: an earlier meeting's notes (2026-12-08) are now a row of Meetings") || strings.Contains(log(), "Launch") {
		t.Fatalf("log:\n%s", log())
	}
	if text, err := re.v.toolMeeting(nil, "2026-12-08 — Launch plan", "notes"); err != nil || !strings.Contains(text, "We planned") {
		t.Fatalf("tool %q %v", text, err)
	}

	snap := func() map[string]string {
		m := map[string]string{}
		for _, base := range []string{meetings, re.data} {
			for _, f := range ls(base) {
				b, _ := os.ReadFile(filepath.Join(base, f))
				m[base+"/"+f] = string(b)
			}
		}
		return m
	}
	first := snap()
	re.v.recMoveOld()
	second := snap()
	if len(first) != len(second) {
		t.Fatalf("a second run changed the files: %d, then %d", len(first), len(second))
	}
	for k, v := range first {
		if second[k] != v {
			t.Fatalf("a second run changed %s", k)
		}
	}
}
