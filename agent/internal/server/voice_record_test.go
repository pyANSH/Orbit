// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/vault"
	"orbit/internal/voice"
)

// meetDesk is the test desktop that can mark a clip private, as Windows' can.
type meetDesk struct {
	*fakeDesktop
	mu   sync.Mutex
	priv []string
}

func (d *meetDesk) SetClipboardPrivate(text string) error {
	d.mu.Lock()
	d.priv = append(d.priv, text)
	d.mu.Unlock()
	return nil
}

// recEnv is a meeting env with recording on, the vault in a temp folder, no windows to capture, and a fake Claude
// that answers the notes.
type recEnv struct {
	*meetEnv
	desk *meetDesk
	data string // Orbit's data folder's meetings (no vault)
}

func newRecEnv(t *testing.T) *recEnv {
	me := newMeetEnv(t, nil)
	re := &recEnv{meetEnv: me, desk: &meetDesk{fakeDesktop: me.desk}, data: filepath.Join(t.TempDir(), "meetings")}
	me.srv.opt.Desktop = re.desk
	oldData, oldWins, oldEvery, oldOpen, oldFirst := recDataDir, recWindows, recShotEvery, recOpenPath, recShotFirst
	t.Cleanup(func() {
		recDataDir, recWindows, recShotEvery, recOpenPath, recShotFirst = oldData, oldWins, oldEvery, oldOpen, oldFirst
	})
	recDataDir = func() string { return re.data }
	recWindows = func() ([]platform.WindowInfo, error) { return nil, nil }
	recShotEvery, recShotFirst = time.Hour, time.Hour
	me.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.Record = true; return nil })
	return re
}

// meetings is the vault's Meetings folder's recordings.
func (re *recEnv) meetings(t *testing.T) []string {
	list, err := os.ReadDir(filepath.Join(re.srv.vaultDir(), recMeetings))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range list {
		out = append(out, e.Name())
	}
	return out
}

// speak puts what the microphone heard (secs of a level) into the meeting, through the listener's path.
func meetSpeak(r *meetRun, secs float64, level float32) {
	n := int(secs * voice.Rate)
	s := make([]float32, n)
	for i := range s {
		s[i] = level
	}
	r.v.meetMic(0, n)
	r.feedMic(s, false)
}

// buttons are a card's button ids.
func buttons(c platform.IslandCard) []string {
	var ids []string
	for _, b := range c.Buttons {
		ids = append(ids, b.ID)
	}
	return ids
}

// Ask before recording (the default): the card offers the consent message to copy (on this PC only: marked private,
// so clipboard sync and history skip it) and nothing is written anywhere until Start recording; then the pill says
// Recording and both audio files are written as the meeting goes. Stopping finishes them (as long as each other,
// with a right header), writes transcript.md with every line since recording began, and the notes Claude wrote become
// a row of the Meetings database beside the folder, renamed after their title, which the island's Open shows in Orbit
// Notes.
func TestRecordMeeting(t *testing.T) {
	re := newRecEnv(t)
	re.cfg.Update(func(c *config.Config) error {
		c.Voice.Meeting.Instructions = "I'm the release manager of Orbithread."
		return nil
	})
	re.setSay(func(q string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		return answers("# Release planning\nWith: Sam Lee, Kestrel\n\nWe planned the release.\n\n## Decisions\n\nFriday.")(q)
	})
	if err := re.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	r := re.v.meetNow()
	card, ok := re.card(recCardID)
	if !ok || !slices.Equal(buttons(card), []string{"copy", "skip", "start"}) || !strings.Contains(card.Text, config.DefaultMeetConsent) ||
		!strings.Contains(card.Text, recReminder) || !card.Sticky || card.Until.IsZero() || time.Until(card.Until) > recAskFor {
		t.Fatalf("card %+v", card)
	}
	re.srv.cardClicked(recCardID, "copy")
	if re.desk.priv == nil || re.desk.priv[0] != config.DefaultMeetConsent || re.desk.sets != 0 {
		t.Fatalf("copied %q (plain clipboard %d times)", re.desk.priv, re.desk.sets)
	}
	if c, ok := re.card(recCardID); !ok || len(c.Buttons) != 3 || c.Buttons[0].Label != "Copied" || !c.Until.Equal(card.Until) {
		t.Fatal("the card went after Copy, or its time was re-armed")
	}
	meetSpeak(r, 1, 0.5) // before Start: not recorded
	if p := re.island(); p != meetPill || re.meetings(t) != nil {
		t.Fatalf("recording before Start: pill %+v, %q", p, re.meetings(t))
	}
	if _, err := os.Stat(re.data); err == nil {
		t.Fatal("Orbithread's data folder has a recording before Start")
	}

	re.srv.cardClicked(recCardID, "start")
	list := re.meetings(t)
	if len(list) != 1 || !strings.HasSuffix(list[0], " Meeting") || re.island() != recPill {
		t.Fatalf("after Start: %q, pill %+v", list, re.island())
	}
	if c, ok := re.card(recCardID); !ok || slices.Contains(buttons(c), "start") || c.Until.IsZero() {
		t.Fatalf("card after Start %+v", c)
	}
	dir := filepath.Join(re.srv.vaultDir(), recMeetings, list[0])
	for _, f := range []string{recMarker, "." + recMeFile + ".part", "." + recThemFile + ".part"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("no %s while recording: %v", f, err)
		}
	}
	meetSpeak(r, 2, 0.5)
	r.rec.flush()
	if b, _ := os.ReadFile(filepath.Join(dir, "."+recMeFile+".part")); len(b) < wavHeader+2*2*voice.Rate ||
		int(binary.LittleEndian.Uint32(b[40:])) != len(b)-wavHeader {
		t.Fatalf("the microphone's file while recording: %d bytes", len(b))
	}
	from := r.rec.from
	r.mu.Lock()
	r.t.Add(voice.Them, from-5*voice.Rate, from-4*voice.Rate, "Said before recording.")
	r.t.Add(voice.Them, from+voice.Rate, from+41*voice.Rate, "Can you take the release on Friday?")
	r.t.Add(voice.Me, from+42*voice.Rate, from+72*voice.Rate, "Yes, Friday works.")
	r.mu.Unlock()

	re.v.meetStop("")
	// the notes rename the folder off this goroutine: wait for them, then read the recording where it is now
	meetWait(t, "the notes", func() bool { c, _ := re.card(notesCardID); return c.Title == "Meeting notes saved" })
	now := filepath.Join(re.srv.vaultDir(), recMeetings, r.start.Format("2006-01-02")+" — Release planning")
	me, err1 := os.ReadFile(filepath.Join(now, recMeFile))
	them, err2 := os.ReadFile(filepath.Join(now, recThemFile))
	if err1 != nil || err2 != nil || len(me) != len(them) || int(binary.LittleEndian.Uint32(me[40:])) != len(me)-wavHeader ||
		string(me[:4]) != "RIFF" || binary.LittleEndian.Uint32(me[24:]) != voice.Rate {
		t.Fatalf("audio: %v %v, %d and %d bytes", err1, err2, len(me), len(them))
	}
	if v := int16(binary.LittleEndian.Uint16(them[len(them)-2:])); v != 0 { // padded with quiet to the microphone's length
		t.Fatalf("the end of the PC's sound's file: %d", v)
	}
	if !slices.ContainsFunc(chunks(me[wavHeader:]), func(v int16) bool { return v == 16384 }) {
		t.Fatal("the microphone's words aren't in its file")
	}
	tr, _ := os.ReadFile(filepath.Join(now, recTranscript))
	if !strings.Contains(string(tr), "**[00:01] Them:** Can you take the release on Friday?") ||
		!strings.Contains(string(tr), "**[00:42] Me:** Yes, Friday works.") || strings.Contains(string(tr), "before recording") {
		t.Fatalf("transcript.md:\n%s", tr)
	}
	meetWait(t, "the notes", func() bool { c, _ := re.card(notesCardID); return c.Title == "Meeting notes saved" })
	if c, _ := re.card(notesCardID); c.Text != "Release planning" {
		t.Fatalf("card %+v", c)
	}
	name := r.start.Format("2006-01-02") + " — Release planning"
	if list := re.meetings(t); !slices.Equal(list, []string{name, name + ".md", "_database.json"}) {
		t.Fatalf("Meetings: %q", list)
	}
	if _, err := os.Stat(filepath.Join(dir, recNotes)); err == nil {
		t.Fatal("notes.md in the old folder")
	}
	dir = filepath.Join(re.srv.vaultDir(), recMeetings, name)
	if _, err := os.Stat(filepath.Join(dir, recMarker)); err != nil {
		t.Fatal("the folder wasn't renamed")
	}
	notes, _ := os.ReadFile(dir + ".md")
	link := r.start.Format("2006-01-02") + "%20—%20Release%20planning/"
	for _, want := range []string{"# Release planning", "## Decisions", "[Transcript](" + link + "transcript.md)", "[My microphone](" + link + "audio-me.wav)",
		"[The PC's sound](" + link + "audio-them.wav)", "meeting-notes", "date: " + r.start.Format("2006-01-02T15:04"),
		"with:\n  - Sam Lee\n  - Kestrel\n", "summary: We planned the release.\n"} {
		if !strings.Contains(string(notes), want) {
			t.Fatalf("no %q in notes.md:\n%s", want, notes)
		}
	}
	o := re.opts[len(re.opts)-1]
	q := re.convs[len(re.convs)-1].questions()
	if filepath.Base(o.Prompt) != "notes-prompt.txt" || !o.NoWeb || !slices.Contains(o.AddDirs, re.srv.vaultDir()) || len(q) != 1 ||
		!strings.HasPrefix(q[0], meetMine+"\nI'm the release manager of Orbithread.\n\n"+notesAskHead) ||
		!strings.Contains(q[0], "[00:01] Them: Can you take the release on Friday?") {
		t.Fatalf("Claude: %+v asked %q", o, q)
	}
	if re.convs[len(re.convs)-1].Alive() {
		t.Fatal("the notes' Claude Code is still running")
	}
	if strings.Contains(string(notes), "With:") {
		t.Fatalf("the With: line stayed:\n%s", notes)
	}
	vt, _ := re.srv.vaultOpen()
	if rows, err := vt.QueryDB(recMeetings, vault.Query{}); err != nil || len(rows) != 1 || rows[0].Title != "Release planning" ||
		rows[0].Props["summary"] != "We planned the release." {
		t.Fatalf("rows %+v %v", rows, err)
	}
	if db, err := vt.DB(recMeetings); err != nil || db.Name != "Meetings" || len(db.Fields) != 3 {
		t.Fatalf("database %+v %v", db, err)
	}
	re.srv.cardClicked(notesCardID, "open")
	if re.srv.intent.open != "note:"+recMeetings+"/"+name+".md" {
		t.Fatalf("open %q", re.srv.intent.open)
	}
	if re.island() == recPill || re.island() == meetPill {
		t.Fatal("the pill stayed")
	}
}

func chunks(b []byte) []int16 {
	out := make([]int16, len(b)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return out
}

// Skip, before or after Start: nothing stays on disk (the meeting's folder goes), the meeting is still listened to,
// and its end writes nothing. With Ask before recording off recording starts at once, the card offering Copy and Skip
// for 3 s; the API starts and skips too.
func TestRecordSkip(t *testing.T) {
	re := newRecEnv(t)
	re.v.meetStart()
	re.srv.cardClicked(recCardID, "skip")
	if !re.v.meetOn() || re.meetings(t) != nil || re.island() != meetPill {
		t.Fatal("skip before Start")
	}
	re.v.meetStop("")
	if re.meetings(t) != nil {
		t.Fatal("a skipped meeting left files")
	}
	if _, ok := re.card(notesCardID); ok {
		t.Fatal("notes for a skipped meeting")
	}

	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.AskOff = true; return nil })
	re.v.meetStart()
	r := re.v.meetNow()
	c, _ := re.card(recCardID)
	if len(re.meetings(t)) != 1 || re.island() != recPill || !slices.Equal(buttons(c), []string{"copy", "skip"}) ||
		c.Until.Sub(time.Now()) > recConsentFor || c.Sticky {
		t.Fatalf("Ask off: %q, card %+v", re.meetings(t), c)
	}
	meetSpeak(r, 1, 0.5)
	if w := re.req("POST", "/api/voice/meeting/record", local, testKey, `{"on":false}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"recording":"skipped"`) {
		t.Fatalf("skip: %d %s", w.Code, w.Body)
	}
	if re.meetings(t) != nil || !re.v.meetOn() {
		t.Fatal("the skipped recording stayed")
	}
	if w := re.req("POST", "/api/voice/meeting/record", local, testKey, `{"on":true}`); w.Code != 409 {
		t.Fatalf("start after skip: %d", w.Code)
	}
	re.v.meetStop("")

	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.AskOff = false; return nil })
	re.v.meetStart()
	if w := re.req("POST", "/api/voice/meeting/record", local, testKey, `{"on":true}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"recording":"on"`) || len(re.meetings(t)) != 1 {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	if _, ok := re.card(recCardID); ok {
		t.Fatal("the consent card stayed after the API started it")
	}
	re.v.meetStop("")

	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.Record = false; return nil })
	re.v.meetStart()
	if _, ok := re.card(recCardID); ok {
		t.Fatal("asked to record with recording off")
	}
	if w := re.req("POST", "/api/voice/meeting/record", local, testKey, `{"on":true}`); w.Code != 409 {
		t.Fatalf("record with recording off: %d", w.Code)
	}
}

// No notes without a minute of speech, or without asking Claude (the card says so; Claude isn't started); without a
// vault the recording goes to Orbit's data folder and Open opens the file there.
func TestRecordNoNotes(t *testing.T) {
	re := newRecEnv(t)
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.AskOff = true; return nil })
	re.v.meetStart()
	r := re.v.meetNow()
	r.mu.Lock()
	r.t.Add(voice.Them, r.rec.from, r.rec.from+20*voice.Rate, "Hello.")
	r.mu.Unlock()
	re.v.meetStop("")
	meetWait(t, "the card", func() bool { _, ok := re.card(notesCardID); return ok })
	if c, _ := re.card(notesCardID); c.Title != "Meeting saved" || !strings.Contains(c.Text, "under a minute") || len(re.convs) != 0 {
		t.Fatalf("short: %+v", c)
	}
	re.srv.HideCard(notesCardID)

	re.cfg.Update(func(c *config.Config) error {
		c.Voice.Claude.Enabled, c.Vault.Dir = false, string([]byte{0})
		return nil
	})
	var opened string
	recOpenPath = func(p string) error { opened = p; return nil }
	re.v.meetStart()
	r = re.v.meetNow()
	r.mu.Lock()
	r.t.Add(voice.Them, r.rec.from, r.rec.from+70*voice.Rate, "A long talk.")
	r.mu.Unlock()
	re.v.meetStop("")
	meetWait(t, "the card", func() bool { _, ok := re.card(notesCardID); return ok })
	if c, _ := re.card(notesCardID); !strings.Contains(c.Text, "Turn on “Ask Claude” for notes") || len(re.convs) != 0 {
		t.Fatalf("Claude off: %+v", c)
	}
	list, _ := os.ReadDir(re.data)
	if len(list) != 1 {
		t.Fatalf("data folder: %v", list)
	}
	re.srv.cardClicked(notesCardID, "open")
	if opened != filepath.Join(re.data, list[0].Name(), recTranscript) {
		t.Fatalf("opened %q", opened)
	}
}

// The sweep deletes the audio and screenshots of Orbit's recordings older than the setting (the notes and the
// transcript stay), never in folders Orbit didn't make or the one being recorded, nothing with "never"; it names
// audio a crash left behind.
func TestRecordSweep(t *testing.T) {
	base := t.TempDir()
	now := time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)
	mk := func(name string, age time.Duration, mark bool) string {
		d := filepath.Join(base, name)
		os.MkdirAll(filepath.Join(d, recShotsDir), 0o700)
		for _, f := range []string{recMeFile, recThemFile, recNotes, recTranscript, recShotsDir + "/0001.jpg"} {
			os.WriteFile(filepath.Join(d, f), []byte("x"), 0o600)
		}
		if mark {
			b, _ := json.Marshal(map[string]any{"start": now.Add(-age).Format(time.RFC3339)})
			os.WriteFile(filepath.Join(d, recMarker), b, 0o600)
		}
		return d
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	old, recent, other, cur := mk("old", 31*24*time.Hour, true), mk("recent", 29*24*time.Hour, true),
		mk("other", 400*24*time.Hour, false), mk("cur", 60*24*time.Hour, true)
	crash := mk("crash", time.Hour, true)
	os.Remove(filepath.Join(crash, recMeFile))
	os.WriteFile(filepath.Join(crash, "."+recMeFile+".part"), []byte("y"), 0o600)
	recSweepIn(base, cur, -1, now)
	if !exists(filepath.Join(old, recMeFile)) || !exists(filepath.Join(crash, recMeFile)) {
		t.Fatal("never: deleted, or a crash's audio not named")
	}
	recSweepIn(base, cur, 30, now)
	for _, p := range []string{recMeFile, recThemFile, recShotsDir} {
		if exists(filepath.Join(old, p)) {
			t.Errorf("old %s stayed", p)
		}
		for _, d := range []string{recent, other, cur} {
			if !exists(filepath.Join(d, p)) {
				t.Errorf("%s %s deleted", filepath.Base(d), p)
			}
		}
	}
	if !exists(filepath.Join(old, recNotes)) || !exists(filepath.Join(old, recTranscript)) {
		t.Fatal("the notes went too")
	}
}

// The sweep goes on with recording off (old audio still goes after the owner turned it off), in the vault's Meetings
// folder and Orbit's data folder, and never makes the vault when there is none.
func TestRecordSweepVault(t *testing.T) {
	vaultDir, data := filepath.Join(t.TempDir(), "Orbit Vault"), t.TempDir()
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.VaultDir = vaultDir })
	old := recDataDir
	t.Cleanup(func() { recDataDir = old })
	recDataDir = func() string { return data }
	v := e.srv.voice()
	v.recSweep()
	if _, err := os.Stat(vaultDir); err == nil {
		t.Fatal("the sweep made the vault")
	}
	mark, _ := json.Marshal(map[string]any{"start": time.Now().Add(-40 * 24 * time.Hour).Format(time.RFC3339)})
	var dirs []string
	for _, base := range []string{filepath.Join(vaultDir, recMeetings), data} {
		d := filepath.Join(base, "2026-10-28 10-00 Meeting")
		os.MkdirAll(d, 0o700)
		os.WriteFile(filepath.Join(d, recMarker), mark, 0o600)
		os.WriteFile(filepath.Join(d, recMeFile), []byte("x"), 0o600)
		os.WriteFile(filepath.Join(d, recNotes), []byte("x"), 0o600)
		dirs = append(dirs, d)
	}
	if e.cfg.Get().Voice.Meeting.Record {
		t.Fatal("recording on")
	}
	v.recSweep()
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, recMeFile)); err == nil {
			t.Errorf("%s: the old audio stayed", d)
		}
		if _, err := os.Stat(filepath.Join(d, recNotes)); err != nil {
			t.Errorf("%s: the notes went", d)
		}
	}
}

// Settings: GET shows the recording settings (all off or default), PUT changes them and refuses bad values; the
// owner's instructions go before Orbit's with every answer.
func TestRecordSettings(t *testing.T) {
	re := newRecEnv(t)
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.Record = false; return nil })
	w := re.req("GET", "/api/voice", local, testKey, "")
	if !strings.Contains(w.Body.String(), `"record":false,"ask":true,"consent":"","consentDefault":"`+config.DefaultMeetConsent+
		`","keepDays":30,"instructions":"","folder":"`) {
		t.Fatalf("GET %s", w.Body)
	}
	re.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = false; return nil })
	for _, bad := range []string{`{"meeting":{"keepDays":12}}`, `{"meeting":{"consent":"` + strings.Repeat("a", 501) + `"}}`,
		`{"meeting":{"instructions":"` + strings.Repeat("a", 4001) + `"}}`} {
		if w := re.req("PUT", "/api/voice", local, testKey, bad); w.Code != 400 {
			t.Errorf("%.40s: %d", bad, w.Code)
		}
	}
	w = re.req("PUT", "/api/voice", local, testKey, `{"meeting":{"record":true,"ask":false,"consent":"  Recording   for notes. ","keepDays":-1,"instructions":" I lead QA.\r\n "}}`)
	m := re.cfg.Get().Voice.Meeting
	if w.Code != 200 || !m.Record || m.AskOn() || m.Consent != "Recording for notes." || m.Keep() != -1 || m.Instructions != "I lead QA." {
		t.Fatalf("PUT %d %+v %s", w.Code, m, w.Body)
	}
	w = re.req("PUT", "/api/voice", local, testKey, `{"meeting":{"consent":"`+config.DefaultMeetConsent+`","keepDays":30}}`)
	if m := re.cfg.Get().Voice.Meeting; m.Consent != "" || m.KeepDays != 0 {
		t.Fatalf("defaults: %+v", m)
	}
	re.cfg.Update(func(c *config.Config) error { c.Voice.Enabled = true; return nil })
	re.v.meetStart()
	if s := meetSkill(re.cfg.Get().Voice.Meeting.Instructions, re.v.notesDir() != "", re.v.notesDir(), nil); !strings.HasSuffix(s, "## The user's own instructions for meetings\n\nI lead QA.\n") {
		t.Fatalf("skill %q", s)
	}
	// the vault, once it's there, is where the meeting's session looks too, and Claude may read it
	if _, err := re.srv.vaultOpen(); err != nil {
		t.Fatal(err)
	}
	if s := meetSkill("", true, re.v.notesDir(), nil); !strings.Contains(s, "The same notes are the files in "+re.srv.vaultDir()+",") {
		t.Fatalf("skill %q", s)
	}
	if o, err := re.v.claudeOptions(); err != nil || !slices.Equal(o.AddDirs, []string{re.srv.vaultDir()}) {
		t.Fatalf("options %+v %v", o, err)
	}
}

// The meeting's window: a call app's, a browser's only when titled like a call; one is taken, more are asked about
// once (None: no screenshots). A picture is kept only when it differs enough from the last one kept; nothing while
// the window is minimised; a window that went is looked for again.
func TestRecordShots(t *testing.T) {
	re := newRecEnv(t)
	re.cfg.Update(func(c *config.Config) error { c.Voice.Meeting.AskOff = true; return nil })
	wins := []platform.WindowInfo{{ID: 1, Title: "Inbox - Google Chrome"}, {ID: 2, Title: "Notepad"}, {ID: 3, Title: "Zoom Workplace"},
		{ID: 4, Title: "Zoom Meeting"}, {ID: 5, Title: "Meet - abc-defg-hij - Google Chrome"}}
	exes := map[uint64]string{1: "chrome.exe", 2: "notepad.exe", 3: "Zoom.exe", 4: "Zoom.exe", 5: "chrome.exe"}
	oldProc, oldCap := recWindowProc, recCapture
	t.Cleanup(func() { recWindowProc, recCapture = oldProc, oldCap })
	recWindows = func() ([]platform.WindowInfo, error) { return wins, nil }
	recWindowProc = func(id uint64) (uint32, string) { return uint32(id), exes[id] }
	if id, _, _ := meetWindow("Zoom"); id != 4 {
		t.Fatalf("Zoom's call window: %d", id)
	}
	if id, _, _ := meetWindow("Chrome"); id != 5 {
		t.Fatalf("Meet in Chrome: %d", id)
	}
	if id, cands, _ := meetWindow(""); id != 0 || len(cands) != 2 {
		t.Fatalf("by hand: %d %+v", id, cands)
	}

	var mu sync.Mutex
	pic, captured := slide(0), []uint64{}
	recCapture = func(id uint64) (*image.RGBA, error) {
		mu.Lock()
		defer mu.Unlock()
		captured = append(captured, id)
		if pic == nil {
			return nil, platform.ErrWindowMinimized
		}
		return pic, nil
	}
	set := func(p *image.RGBA) { mu.Lock(); pic = p; mu.Unlock() }
	re.v.meetStart() // by hand: two candidates
	r := re.v.meetNow()
	m := r.rec
	m.shot(r.ctx, re.v, r)
	c, ok := re.card(recWinCardID)
	if !ok || c.Title != "Which window is the meeting?" || !slices.Equal(buttons(c), []string{"w0", "w1", "none"}) || len(captured) != 0 {
		t.Fatalf("ask: %+v %v", c, captured)
	}
	m.shot(r.ctx, re.v, r) // still asking: nothing
	re.srv.cardClicked(recWinCardID, "w1")
	m.shot(r.ctx, re.v, r)
	m.shot(r.ctx, re.v, r)     // the same picture: not kept
	set(withPointer(slide(0))) // the pointer moved: not kept
	m.shot(r.ctx, re.v, r)
	set(nil) // minimised
	m.shot(r.ctx, re.v, r)
	set(slide(1)) // the next slide
	m.shot(r.ctx, re.v, r)
	if got := m.shots.files(); len(got) != 2 || got[0].name != "shots/0001.jpg" || got[1].name != "shots/0002.jpg" ||
		!slices.Equal(captured, []uint64{5, 5, 5, 5, 5}) {
		t.Fatalf("kept %+v, captured %v", got, captured)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "shots", "0002.jpg")); err != nil {
		t.Fatal(err)
	}
	recCapture = func(uint64) (*image.RGBA, error) { return nil, errors.New("the window is gone") }
	m.shot(r.ctx, re.v, r)
	if m.shots.win != winLook {
		t.Fatal("a window that went isn't looked for again")
	}
	re.v.meetStop("")

	re.v.meetStart()
	r = re.v.meetNow()
	r.rec.shot(r.ctx, re.v, r)
	re.srv.cardClicked(recWinCardID, "none")
	captured = nil
	r.rec.shot(r.ctx, re.v, r)
	if r.rec.shots.win != winNone || len(captured) != 0 {
		t.Fatal("None: screenshots taken")
	}
}

// slide is a 1280×720 white slide with a block of "text" lines that differ per n.
func slide(n int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	for line := range 8 {
		y := 120 + line*60
		w := 300 + (line*137+n*411)%700
		x0 := 100 + n*30
		for yy := y; yy < y+24; yy++ {
			for x := x0; x < x0+w; x++ {
				img.Set(x, yy, color.RGBA{30, 30, 30, 255})
			}
		}
	}
	return img
}

// withPointer is img with a mouse pointer drawn on it.
func withPointer(img *image.RGBA) *image.RGBA {
	out := image.NewRGBA(img.Bounds())
	copy(out.Pix, img.Pix)
	for y := 400; y < 420; y++ {
		for x := 600; x < 612; x++ {
			out.Set(x, y, color.Black)
		}
	}
	return out
}

// The threshold: a moving pointer or a caret stays under it, a new slide or a scrolled page goes over.
func TestRecShotDiff(t *testing.T) {
	a := shotThumb(slide(0))
	if d := shotDiff(a, shotThumb(withPointer(slide(0)))); d >= recShotDiff {
		t.Errorf("pointer: %.4f", d)
	}
	if d := shotDiff(a, shotThumb(slide(1))); d < recShotDiff {
		t.Errorf("next slide: %.4f", d)
	}
	scrolled := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	copy(scrolled.Pix, slide(0).Pix[60*scrolled.Stride:])
	if d := shotDiff(a, shotThumb(scrolled)); d < recShotDiff {
		t.Errorf("scrolled: %.4f", d)
	}
	if h := halve(slide(0)); h.Bounds().Dx() != 640 || h.Bounds().Dy() != 360 {
		t.Fatal("halve")
	}
}
