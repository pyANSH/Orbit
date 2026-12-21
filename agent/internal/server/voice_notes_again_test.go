// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/vault"
)

// shotPath is the full path the question gave Claude for screenshot name ("" = none).
func shotPath(q, name string) string {
	for _, l := range strings.Split(q, "\n") {
		if _, rest, ok := strings.Cut(l, "] "+name+" "); ok && strings.HasPrefix(l, "[") {
			return rest
		}
	}
	return ""
}

// wslCopyEnv is a recording env where Claude Code runs in WSL (Ubuntu-20.04, which mounts only C:) and Orbit's data
// folder is C:\Orbit\claude: the vault (a folder of this test's Linux, as G:\ is to WSL) can't be reached from it.
func wslCopyEnv(t *testing.T) *recEnv {
	re := newRecEnv(t)
	useFakeWSL(t)
	winClaudeDir(t)
	setWhere(re.claudeEnv, config.ClaudeWhereWSL, "", "")
	return re
}

// copyOnDisk is the copy Claude was given, as Orbit sees it, from a path Claude was given (/mnt/c/Orbit/claude/…).
func copyOnDisk(p string) string {
	return `C:\Orbit\claude` + strings.TrimPrefix(p, "/mnt/c/Orbit/claude")
}

// The vault's drive isn't mounted in WSL (the owner's G:): Claude reads a copy of the transcript and the screenshots
// in Orbit's data folder, with their paths as WSL sees them, and nothing else changes (read-only tools, no web, the
// model). Orbit writes the notes into the vault itself, with the screenshots Claude placed shown where Claude put
// them, linked into the meeting's own folder; the copy is gone afterwards. The audio is never copied.
func TestNotesFromCopy(t *testing.T) {
	re := wslCopyEnv(t)
	re.cfg.Update(func(c *config.Config) error { c.Voice.Claude.Model = "haiku"; return nil })
	_, d := rowsEnvIn(t, re, "2026-12-09 11-05 Teams call")
	os.MkdirAll(filepath.Join(d.dir, recShotsDir), 0o700)
	for _, f := range []string{recMeFile, "shots/0001.jpg", "shots/0002.jpg"} {
		os.WriteFile(filepath.Join(d.dir, f), []byte("picture "+f), 0o600)
	}
	os.WriteFile(filepath.Join(d.dir, recTranscript), []byte("# Transcript"), 0o600)
	d.shots = []recShot{{"shots/0001.jpg", 0}, {"shots/0002.jpg", 10 * 16000}}
	var seen []string
	re.setSay(func(q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		p := shotPath(q, "0002.jpg")
		if !strings.HasPrefix(p, "/mnt/c/Orbit/claude/"+notesCopyDir+"/") {
			return nil, claudecode.ResultInfo{}, errors.New("not the copy's path: " + p)
		}
		on := copyOnDisk(p)
		b, err := os.ReadFile(on)
		dir := filepath.Dir(filepath.Dir(on))
		_, audio := os.Stat(filepath.Join(dir, recMeFile))
		_, tr := os.Stat(filepath.Join(dir, recTranscript))
		seen = append(seen, string(b), dir)
		if err != nil || audio == nil || tr != nil {
			return nil, claudecode.ResultInfo{}, errors.New("the copy isn't right")
		}
		return answers("# Pricing review\nWith: Acme\n\nWe set prices.\n\n![Pricing slide](" + p + ")\n\n## Decisions\n\n" +
			"We agreed on Friday ![Again](0002.jpg) after the slide.\n\n![Faces](0001.jpg)")(q)
	})
	re.v.recNotes(d)
	if len(seen) != 2 || seen[0] != "picture shots/0002.jpg" {
		t.Fatalf("Claude saw %q", seen)
	}
	if _, err := os.Stat(seen[1]); !os.IsNotExist(err) {
		t.Fatalf("the copy is still there: %v", err)
	}
	o := re.opts[len(re.opts)-1]
	a, err := claudecode.Args(o)
	if err != nil || o.WSL == nil || o.Model != "haiku" || !o.NoWeb || !slices.Contains(a, "Read,Glob,Grep") ||
		len(o.AddDirs) != 1 || !strings.HasPrefix(o.AddDirs[0], `C:\Orbit\claude`) {
		t.Fatalf("options %+v, args %q %v", o, a, err)
	}
	vt, _ := re.srv.vaultOpen()
	name := "2026-12-09 — Pricing review"
	b, err := os.ReadFile(filepath.Join(vt.Root(), recMeetings, name+".md"))
	link := "2026-12-09%20—%20Pricing%20review/shots/"
	if err != nil || !strings.Contains(string(b), "We set prices.\n\n![Pricing slide]("+link+"0002.jpg)\n\n## Decisions") ||
		!strings.Contains(string(b), "We agreed on Friday  after the slide.") || !strings.Contains(string(b), "![Faces]("+link+"0001.jpg)") ||
		strings.Contains(string(b), "/mnt/c") || strings.Contains(string(b), notesCopyDir) {
		t.Fatalf("row %v:\n%s", err, b)
	}
	if c, _ := re.card(notesCardID); c.Title != "Meeting notes saved" {
		t.Fatalf("card %+v", c)
	}
}

// Claude fails on the copy: the copy is gone all the same, the card says why and offers Write notes, which writes
// them once Claude works again.
func TestNotesFromCopyFails(t *testing.T) {
	re := wslCopyEnv(t)
	_, d := rowsEnvIn(t, re, "2026-12-09 11-05 Teams call")
	os.MkdirAll(filepath.Join(d.dir, recShotsDir), 0o700)
	os.WriteFile(filepath.Join(d.dir, "shots/0001.jpg"), []byte("x"), 0o600)
	d.shots = []recShot{{"shots/0001.jpg", 0}}
	var copyDir string
	re.setSay(func(q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		copyDir = filepath.Dir(filepath.Dir(copyOnDisk(shotPath(q, "0001.jpg"))))
		return nil, claudecode.ResultInfo{Text: "You've hit your limit", IsError: true}, nil
	})
	re.v.recNotes(d)
	if _, err := os.Stat(copyDir); copyDir == "" || !os.IsNotExist(err) {
		t.Fatalf("the copy %q: %v", copyDir, err)
	}
	c, ok := re.card(notesCardID)
	if !ok || c.Title != "Meeting saved without notes" || c.Text != "The notes failed: Claude: You've hit your limit" ||
		!slices.Equal(buttons(c), []string{"notes", "open"}) {
		t.Fatalf("card %+v", c)
	}
	if list := re.v.noNotesList(); len(list) != 0 {
		t.Fatalf("listed without a transcript: %+v", list) // rowsEnvIn writes none
	}
	os.WriteFile(filepath.Join(d.dir, recTranscript), []byte("**[00:00] Them:** Again.\n"), 0o600)
	if list := re.v.noNotesList(); len(list) != 1 || list[0].Failed != "Claude: You've hit your limit" || list[0].Shots != 1 {
		t.Fatalf("list %+v", list)
	}

	re.setSay(answers("# Pricing review\n\nWe set prices."))
	re.srv.cardClicked(notesCardID, "notes")
	meetWait(t, "the notes", func() bool { c, _ := re.card(notesCardID); return c.Title == "Meeting notes saved" })
	vt, _ := re.srv.vaultOpen()
	if _, err := os.Stat(filepath.Join(vt.Root(), recMeetings, "2026-12-09 — Pricing review.md")); err != nil {
		t.Fatal(err)
	}
	if list := re.v.noNotesList(); len(list) != 0 {
		t.Fatalf("still listed: %+v", list)
	}
	if list, _ := os.ReadDir(filepath.Join(`C:\Orbit\claude`, notesCopyDir)); len(list) != 0 {
		t.Fatalf("copies left: %d", len(list))
	}
}

// A vault Claude Code can reach makes no copy: Claude reads the meeting's own folder.
func TestNotesNoCopy(t *testing.T) {
	re, d := rowsEnv(t, "")
	re.setSay(func(q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		if p := shotPath(q, "0002.jpg"); p != filepath.Join(d.dir, "shots", "0002.jpg") {
			return nil, claudecode.ResultInfo{}, errors.New("not the folder's own: " + p)
		}
		return answers("# Pricing review\n\nWe set prices.")(q)
	})
	re.v.recNotes(d)
	if c, _ := re.card(notesCardID); c.Title != "Meeting notes saved" {
		t.Fatalf("card %+v", c)
	}
	// the contact sheets' own folder (none here: the screenshots aren't pictures) is gone too
	if list, _ := os.ReadDir(filepath.Join(claudeDir(), notesCopyDir)); len(list) != 0 {
		t.Fatalf("a copy was left: %d", len(list))
	}
}

// Copies a stop left are deleted when Orbit starts (recSweepLoop), never one being read.
func TestNotesCopyClean(t *testing.T) {
	newClaudeEnv(t)
	base := filepath.Join(claudeDir(), notesCopyDir)
	left, now := filepath.Join(base, "0011223344556677"), filepath.Join(base, "8899aabbccddeeff")
	for _, d := range []string{left, now} {
		os.MkdirAll(filepath.Join(d, recShotsDir), 0o700)
		os.WriteFile(filepath.Join(d, "shots", "0001.jpg"), []byte("x"), 0o600)
	}
	notesCopies.Lock()
	notesCopies.on[now] = true
	notesCopies.Unlock()
	t.Cleanup(func() { notesCopies.Lock(); delete(notesCopies.on, now); notesCopies.Unlock() })
	stop := make(chan struct{})
	close(stop)
	(&voiceState{}).recSweepLoop(stop) // what Orbit runs when it starts: it cleans, then stops at once here
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatalf("left over: %v", err)
	}
	if _, err := os.Stat(now); err != nil {
		t.Fatalf("the copy being read went: %v", err)
	}
}

// oldStyle makes the owner's 11:05 meeting: its first folder name, the marker, transcript.md as Orbit writes it, three
// screenshots and the audio, and no notes.
func oldStyle(t *testing.T, re *recEnv) string {
	vt, err := re.srv.vaultOpen()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 9, 11, 5, 46, 0, time.Local)
	dir := filepath.Join(vt.Root(), recMeetings, "2026-12-09 11-05 Teams call")
	os.MkdirAll(filepath.Join(dir, recShotsDir), 0o700)
	mark, _ := json.Marshal(map[string]any{"start": start.Format(time.RFC3339), "call": "Teams"})
	os.WriteFile(filepath.Join(dir, recMarker), mark, 0o600)
	os.Chtimes(filepath.Join(dir, recMarker), start, start)
	tr := vault.SetProps("", map[string]any{"meeting": "2026-12-09T11:05", "tags": []any{"meeting"}}) +
		"\n# Transcript: Teams call, 9 December 2026 11:05\n\nWritten down on this PC by a speech model, so some words may be misheard. Me is the microphone, Them the PC's sound.\n\n" +
		"**[00:05] Them:** Let's start with the pricing slide.\n\n**[00:40] Me:** The new tier is ten dollars.\n\n**[01:10] Them:** Next, the roadmap.\n\n**[1:02:03] Them:** Bye.\n\n"
	os.WriteFile(filepath.Join(dir, recTranscript), []byte(tr), 0o600)
	for i, f := range []string{"shots/0001.jpg", "shots/0002.jpg", "shots/0003.jpg", recMeFile, recThemFile} {
		p := filepath.Join(dir, f)
		os.WriteFile(p, []byte("x"), 0o600)
		at := start.Add(time.Duration(10+30*i) * time.Second)
		os.Chtimes(p, at, at)
	}
	return dir
}

// The owner's meeting whose notes failed (an old-style folder: transcript, screenshots, no notes) is listed, and
// Write notes does the whole run from what's on disk, also from a copy when the vault isn't reachable from WSL:
// title, With:, summary, the screenshots placed, the row beside the folder renamed "<date> — <title>".
func TestNotesRescue(t *testing.T) {
	re := wslCopyEnv(t)
	dir := oldStyle(t, re)
	w := re.req("GET", "/api/voice/meeting/notes", local, testKey, "")
	var got struct{ Meetings []noNotesView }
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 200 || len(got.Meetings) != 1 || got.Meetings[0].ID != "2026-12-09 11-05 Teams call" || got.Meetings[0].Call != "Teams" ||
		got.Meetings[0].Shots != 3 || got.Meetings[0].Writing {
		t.Fatalf("list %d %s", w.Code, w.Body)
	}
	for _, c := range []struct {
		peer, body string
		code       int
	}{
		{tsPeer, `{"id":"2026-12-09 11-05 Teams call"}`, 403},
		{local, `{"id":"../x"}`, 404},
		{local, `{"id":"nope"}`, 404},
		{local, `{"id":""}`, 404},
	} {
		if w := re.req("POST", "/api/voice/meeting/notes", c.peer, testKey, c.body); w.Code != c.code {
			t.Fatalf("%+v: %d %s", c, w.Code, w.Body)
		}
	}
	var q string
	re.setSay(func(question string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		q = question
		p := shotPath(question, "0002.jpg")
		return answers("# Pricing and roadmap\nWith: Acme\n\nAcme showed the new pricing and the roadmap.\n\n![The pricing slide](" + p +
			")\n\n## Decisions\n\nThe new tier is ten dollars.\n\n![Roadmap](0003.jpg)")(question)
	})
	if w := re.req("POST", "/api/voice/meeting/notes", local, testKey, `{"id":"2026-12-09 11-05 Teams call"}`); w.Code != 202 {
		t.Fatalf("write %d %s", w.Code, w.Body)
	}
	re.v.meet.notes.Wait()
	for _, want := range []string{"The meeting: Teams call, 9 December 2026 11:05.", "[00:05] Them: Let's start with the pricing slide.\n",
		"[1:02:03] Them: Bye.\n", "[00:40] 0002.jpg /mnt/c/Orbit/claude/" + notesCopyDir + "/", "[00:10] 0001.jpg ", "[01:10] 0003.jpg "} {
		if !strings.Contains(q, want) {
			t.Fatalf("question without %q:\n%s", want, q)
		}
	}
	vt, _ := re.srv.vaultOpen()
	name := "2026-12-09 — Pricing and roadmap"
	b, err := os.ReadFile(filepath.Join(vt.Root(), recMeetings, name+".md"))
	link := "2026-12-09%20—%20Pricing%20and%20roadmap/"
	for _, want := range []string{"date: 2026-12-09T11:05\n", "with:\n  - Acme\n", "summary: Acme showed the new pricing and the roadmap.\n",
		"the roadmap.\n\n![The pricing slide](" + link + "shots/0002.jpg)\n\n## Decisions", "![Roadmap](" + link + "shots/0003.jpg)",
		"- [Transcript](" + link + "transcript.md)", "- Screenshots (3, in shots/): [00:10](" + link + "shots/0001.jpg)"} {
		if err != nil || !strings.Contains(string(b), want) {
			t.Fatalf("row without %q (%v):\n%s", want, err, b)
		}
	}
	if _, err := os.Stat(filepath.Join(vt.Root(), recMeetings, name, recMarker)); err != nil || dir == "" {
		t.Fatal("the folder wasn't renamed")
	}
	if c, _ := re.card(notesCardID); c.Title != "Meeting notes saved" {
		t.Fatalf("card %+v", c)
	}
	w = re.req("GET", "/api/voice/meeting/notes", local, testKey, "")
	if w.Body.String() != "{\"meetings\":[],\"reading\":[],\"sound\":[]}\n" {
		t.Fatalf("list after: %s", w.Body)
	}

	// Ask Claude off: said plainly, nothing started
	dir2 := oldStyle(t, re)
	re.cfg.Update(func(c *config.Config) error { c.Voice.Claude.Enabled = false; return nil })
	if w := re.req("POST", "/api/voice/meeting/notes", local, testKey, `{"id":"`+filepath.Base(dir2)+`"}`); w.Code != 409 ||
		errorOf(t, w) != "Turn on “Ask Claude” for notes" {
		t.Fatalf("Claude off: %d %s", w.Code, w.Body)
	}
}

// Settings says when Claude Code in WSL can't read Orbit Notes: the vault's drive isn't mounted in that distribution and
// Orbit's notes tools can't run there either. With the tools, nothing is said.
func TestClaudeWSLNotesLine(t *testing.T) {
	ce := newClaudeEnv(t)
	f := useFakeWSL(t)
	winClaudeDir(t)
	view := func() wslView {
		var cl voiceClaudeView
		ce.v.claudeWhereView(&cl, ce.cfg.Get().Voice.Claude)
		return cl.WSL
	}
	setWhere(ce, config.ClaudeWhereWSL, "", "")
	if v := view(); v.Notes != "" {
		t.Fatalf("no vault yet: %q", v.Notes)
	}
	if _, err := ce.srv.vaultOpen(); err != nil { // the vault folder made (a folder WSL has no path for)
		t.Fatal(err)
	}
	// the vault's drive isn't mounted there: Orbit's notes tools serve, and nothing is said (voice_claude_notes.go)
	oldExe := meetExe
	meetExe = func() (string, error) { return `C:\Program Files\Orbit\Orbit.exe`, nil }
	t.Cleanup(func() { meetExe = oldExe })
	if v := view(); v.Notes != "" {
		t.Fatalf("with the tools: %q", v.Notes)
	}
	// nor can the tools run there: the line says why
	f.mu.Lock()
	f.info.Interop = false
	f.mu.Unlock()
	ce.v.wslForget()
	if v := view(); v.Notes != "Claude can't read Orbithread Notes from Ubuntu-20.04: the vault's drive isn't mounted there, and "+
		"Windows programs can't be started there (WSL's interop is off)." {
		t.Fatalf("line %q", v.Notes)
	}
	w := ce.req("GET", "/api/voice", local, testKey, "")
	if !strings.Contains(w.Body.String(), `"notes":"Claude can't read Orbithread Notes from Ubuntu-20.04`) {
		t.Fatalf("GET: %s", w.Body)
	}
	f.mu.Lock()
	f.info.Interop = true
	f.mu.Unlock()
	ce.v.wslForget()
	meetExe = func() (string, error) { return `D:\Apps\Orbit.exe`, nil } // a drive WSL doesn't mount
	if v := view(); !strings.HasSuffix(v.Notes, "and Orbithread's own folder isn't reachable there.") {
		t.Fatalf("line %q", v.Notes)
	}
	setWhere(ce, "", "", "")
	if v := view(); v.Notes != "" {
		t.Fatalf("on this PC: %q", v.Notes)
	}
}
