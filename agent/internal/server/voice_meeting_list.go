// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"orbit/internal/vault"
	"orbit/internal/voice"
)

// The Meetings page's list (PROTOCOL 49.9): every meeting, newest first, from the folders the recordings are in
// (recBases: the vault's Meetings, else Orbit's data folder) by the same layout the recording and the notes use
// (voice_record.go, voice_rows.go), plus the rows of the Meetings database that have no recording of Orbit's (notes
// imported or written by hand). Each one says what is there (notes, transcript, screenshots, sound and the day the
// sweep deletes it) and what is happening to it, in the words the existing routes already use: the reading pass
// (catchView), the notes being written (notesRuns), a Read again stopped part way (voice_catch_keep.go). Only the
// marker and the notes' front matter are read, never a whole transcript, so hundreds of meetings cost little.
//
//	GET    /api/voice/meeting/list (local) [?id=][&limit=&offset=] → {meetings, total, more, model}
//	DELETE /api/voice/meeting/sound (local) {id}: its audio to the vault's trash → 200 {ok}
//	DELETE /api/voice/meeting       (local) {id}: the meeting (folder and notes) to the vault's trash → 200 {ok}

const (
	meetListLimit = 200      // meetings in one answer unless asked
	meetListMost  = 1000     // and at most
	meetPropsMax  = 32 << 10 // bytes of a note read for its front matter
	meetTailMax   = 4 << 10  // bytes of transcript.md's end read for its last line's time
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/voice/meeting/list", s.localOnly(s.voiceMeetingList))
		s.mux.Handle("DELETE /api/voice/meeting/sound", s.localOnly(s.voiceMeetingSoundDelete))
		s.mux.Handle("DELETE /api/voice/meeting", s.localOnly(s.voiceMeetingDelete))
	})
}

// meetingView is one meeting of the list.
type meetingView struct {
	ID         string     `json:"id"`               // its folder's name (what /notes, /again and /now take); a row's name without .md
	Recorded   bool       `json:"recorded"`         // Orbit recorded it (false: a row of Meetings with no recording)
	Note       string     `json:"note,omitempty"`   // the notes' path in the vault ("" none, or not in the vault)
	Folder     string     `json:"folder,omitempty"` // the recording's folder in the vault ("" none, or not in the vault)
	Start      time.Time  `json:"start"`
	Secs       int        `json:"secs,omitempty"` // how long the recording is (0: not known)
	Title      string     `json:"title"`
	Call       string     `json:"call,omitempty"`
	With       []string   `json:"with,omitempty"`
	Summary    string     `json:"summary,omitempty"`
	Notes      bool       `json:"notes"`
	Transcript bool       `json:"transcript"`
	Shots      int        `json:"shots"`
	Pictures   []string   `json:"pictures,omitempty"` // with ?id only: the screenshots' names in shots/
	Sound      []string   `json:"sound,omitempty"`    // the audio files there (audio-me.wav, audio-them.wav)
	SoundUntil *time.Time `json:"soundUntil,omitempty"`
	Recording  bool       `json:"recording,omitempty"` // being recorded now
	Writing    bool       `json:"writing,omitempty"`   // Claude is writing its notes
	Failed     string     `json:"failed,omitempty"`    // why the last try at its notes failed (since Orbit started)
	Reading    *catchView `json:"reading,omitempty"`   // a pass reading it (GET /notes' reading)
	Kept       *keptView  `json:"kept,omitempty"`      // a Read again that stopped part way, kept for the next one
	// PROTOCOL 66: "meeting" or "test" (a test session); imported from a file; the import's step until it is read
	// (decoding, frames, failed with its error); its hand-offs to routines
	Kind     string        `json:"kind"`
	Imported bool          `json:"imported,omitempty"`
	Import   *importView   `json:"import,omitempty"`
	Jobs     []meetJobView `json:"jobs,omitempty"`
	Routine  *routineRow   `json:"routine,omitempty"` // the hand-off that shows on the row (jobLatest)
}

// keptView is how far a stopped Read again got: done of total stretches.
type keptView struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// meetFound is a meeting found, before its details are read.
type meetFound struct {
	id, dir, row string // dir: Orbit's recording ("" a row alone); row: the notes on disk ("" none)
	start        time.Time
	call         string
	props        map[string]any // the row's front matter, when it was read to find its date
}

// meetFind is every meeting in the folders of recordings, newest first: Orbit's recordings (by their marker) and,
// in the vault's Meetings, the notes beside no recording of Orbit's.
func (v *voiceState) meetFind() []meetFound {
	var out []meetFound
	vaultBase := ""
	if nd := v.notesDir(); nd != "" {
		vaultBase = filepath.Join(nd, recMeetings)
	}
	for _, base := range v.recBases() {
		list, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		recs := map[string]bool{}
		for _, e := range list {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			dir := filepath.Join(base, e.Name())
			mark, ok := recMarkOf(dir)
			if !ok {
				continue
			}
			recs[e.Name()] = true
			f := meetFound{id: e.Name(), dir: dir, row: recNotesPath(dir), start: mark.Start.Local(), call: mark.Call}
			if mark.Start.IsZero() {
				if st, err := os.Stat(filepath.Join(dir, recMarker)); err == nil {
					f.start = st.ModTime()
				}
			}
			out = append(out, f)
		}
		if base != vaultBase {
			continue
		}
		for _, e := range list {
			name := e.Name()
			if e.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !strings.EqualFold(path.Ext(name), ".md") {
				continue
			}
			id := strings.TrimSuffix(name, path.Ext(name))
			if recs[id] {
				continue // a recording's notes
			}
			row := filepath.Join(base, name)
			props := meetProps(row)
			f := meetFound{id: id, row: row, props: props, start: meetDate(props["date"])}
			if f.start.IsZero() {
				if info, err := e.Info(); err == nil {
					f.start = info.ModTime()
				}
			}
			out = append(out, f)
		}
	}
	slices.SortStableFunc(out, func(a, b meetFound) int {
		if c := b.start.Compare(a.start); c != 0 {
			return c
		}
		return strings.Compare(b.id, a.id)
	})
	return out
}

// meetDate is a row's date property ("2006-01-02T15:04" or "2006-01-02", local) or zero.
func meetDate(p any) time.Time {
	s, _ := p.(string)
	for _, f := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, strings.TrimSpace(s), time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

// meetProps are a note's properties, from its first meetPropsMax bytes (nil: none).
func meetProps(p string) map[string]any {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, meetPropsMax))
	props, _ := vault.SplitProps(string(b))
	return props
}

// meetTitle is a meeting's title from its folder's or row's name: what follows "<date> — " (the notes' title), else
// "<App> call" / "Meeting" (a recording before its notes), else the name.
func meetTitle(id, call string, recorded bool) string {
	if _, t, ok := strings.Cut(id, recSep); ok && strings.TrimSpace(t) != "" {
		return strings.TrimSpace(t)
	}
	if recorded {
		if call != "" {
			return call + " call"
		}
		return "Meeting"
	}
	return id
}

// meetSecs is how long the recording in dir is: its longer audio file, else the time of transcript.md's last line.
func meetSecs(dir string) int {
	n := 0
	for _, name := range []string{recMeFile, recThemFile} {
		if f, err := recOpenWav(dir, name); err == nil {
			s, _ := wavLen(f)
			f.Close()
			n = max(n, s/voice.Rate)
		}
	}
	if n > 0 {
		return n
	}
	f, err := os.Open(filepath.Join(dir, recTranscript))
	if err != nil {
		return 0
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > meetTailMax {
		f.Seek(st.Size()-meetTailMax, io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(f, meetTailMax))
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if m := recLineRe.FindStringSubmatch(strings.TrimSpace(lines[i])); m != nil {
			h, _ := strconv.Atoi(m[1])
			mm, _ := strconv.Atoi(m[2])
			ss, _ := strconv.Atoi(m[3])
			return (h*60+mm)*60 + ss
		}
	}
	return 0
}

// catchKeptOf is how far the Read again kept in dir got (nil: none kept).
func catchKeptOf(dir string) *keptView {
	f, err := os.Open(filepath.Join(dir, catchKeptFile))
	if err != nil {
		return nil
	}
	defer f.Close()
	r := bufio.NewReader(f)
	line, err := r.ReadBytes('\n')
	var h catchKeepHead
	if err != nil || json.Unmarshal(line, &h) != nil || len(h.Places) == 0 {
		return nil
	}
	seen := map[int]bool{}
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break // the end, or a line a stop cut short
		}
		var o catchKeepOne
		if json.Unmarshal(bytes.TrimSpace(line), &o) == nil && o.I >= 0 && o.I < len(h.Places) {
			seen[o.I] = true
		}
	}
	return &keptView{Done: len(seen), Total: len(h.Places)}
}

// meetDetail fills in f's view: what is in its folder, its notes' front matter and what is happening to it.
func (v *voiceState) meetDetail(f meetFound, cur string, reading map[string]catchView, keep int, pictures bool) meetingView {
	m := meetingView{ID: f.id, Recorded: f.dir != "", Start: f.start, Call: f.call, Notes: f.row != ""}
	m.Title = meetTitle(f.id, f.call, m.Recorded)
	props := f.props
	if props == nil && f.row != "" {
		props = meetProps(f.row)
	}
	if s, ok := props["summary"].(string); ok {
		m.Summary = strings.TrimSpace(s)
	}
	switch w := props["with"].(type) {
	case []any:
		for _, x := range w {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				m.With = append(m.With, strings.TrimSpace(s))
			}
		}
	case string:
		if s := strings.TrimSpace(w); s != "" {
			m.With = []string{s}
		}
	}
	if f.row != "" {
		if _, rel := v.recInVault(f.row); rel != "" {
			m.Note = rel
		}
	}
	if f.dir == "" {
		return m
	}
	if _, rel := v.recInVault(f.dir); rel != "" {
		m.Folder = rel
	}
	if st, err := os.Stat(filepath.Join(f.dir, recTranscript)); err == nil && st.Mode().IsRegular() {
		m.Transcript = true
	}
	shots, _ := os.ReadDir(filepath.Join(f.dir, recShotsDir))
	for _, s := range shots {
		if !s.IsDir() && !strings.HasPrefix(s.Name(), ".") && strings.EqualFold(path.Ext(s.Name()), ".jpg") {
			m.Shots++
			if pictures {
				m.Pictures = append(m.Pictures, s.Name())
			}
		}
	}
	slices.Sort(m.Pictures)
	for _, name := range []string{recMeFile, recThemFile} {
		if st, err := os.Stat(filepath.Join(f.dir, name)); err == nil && st.Size() > wavHeader {
			m.Sound = append(m.Sound, name)
		}
	}
	if len(m.Sound) > 0 && keep >= 0 {
		if mark, ok := recMarkOf(f.dir); ok && !mark.Start.IsZero() {
			from := mark.Start
			if mk, ok := catchMarkCached(f.dir); ok && mk.Added != "" { // imported: kept from when it was added
				if t, err := time.Parse(time.RFC3339, mk.Added); err == nil {
					from = t
				}
			}
			t := from.Add(time.Duration(keep) * 24 * time.Hour).Local()
			m.SoundUntil = &t
		}
	}
	m.Secs = meetSecs(f.dir)
	m.Recording = f.dir == cur
	m.Writing, m.Failed = v.meet.runs.state(f.dir)
	if r, ok := reading[f.id]; ok {
		m.Reading = &r
	}
	if m.Reading == nil || m.Reading.Ended {
		m.Kept = catchKeptOf(f.dir)
	}
	if mk, ok := catchMarkCached(f.dir); ok { // PROTOCOL 66
		m.Kind, m.Imported = mk.Kind, mk.Imported
	}
	m.Kind = nonEmpty(m.Kind, meetKindMeeting)
	if m.Import = importOf(f.dir); m.Import != nil && m.Reading == nil { // before reading, as a pass would show it
		m.Reading = &catchView{ID: f.id, Again: true, Waiting: true, Words: importWords[m.Import.Step],
			Ended: m.Import.Step == "failed", Result: m.Import.Error}
	}
	for _, j := range jobsInCached(f.dir) {
		m.Jobs = append(m.Jobs, j.view())
	}
	m.Routine = jobLatest(m.Jobs)
	return m
}

func (s *Server) voiceMeetingList(w http.ResponseWriter, r *http.Request) {
	v := s.voice()
	q := r.URL.Query()
	limit, offset := meetListLimit, 0
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		limit = min(n, meetListMost)
	}
	if n, err := strconv.Atoi(q.Get("offset")); err == nil && n > 0 {
		offset = n
	}
	all := v.meetFind()
	one := q.Get("id")
	if one != "" {
		all = slices.DeleteFunc(all, func(f meetFound) bool { return f.id != one })
		if len(all) == 0 {
			writeErr(w, http.StatusNotFound, "That meeting isn't there")
			return
		}
		all, offset, limit = all[:1], 0, 1
	}
	reading := map[string]catchView{}
	for _, c := range v.catchViews() {
		reading[c.ID] = c
	}
	cur, keep := v.recCur(), v.s.cfg.Get().Voice.Meeting.Keep()
	out := []meetingView{}
	page := all[min(offset, len(all)):min(offset+limit, len(all))]
	for _, f := range page {
		out = append(out, v.meetDetail(f, cur, reading, keep, one != ""))
	}
	id := v.s.cfg.Get().Voice.MeetSpeech()
	writeJSON(w, http.StatusOK, map[string]any{"meetings": out, "total": len(all), "more": offset+len(page) < len(all),
		"model": map[string]string{"id": id, "name": modelName(id)}}) // what Read again reads with
}

// meetDeleteOf is the meeting named id for deleting: Orbit's recording (dir), else a row alone in the vault's
// Meetings (row); a 404 / 409 when there's none, or it's busy.
func (v *voiceState) meetDeleteOf(w http.ResponseWriter, id string) (dir, row string, ok bool) {
	if dir = v.recDirOf(id); dir != "" {
		switch busy, _ := v.meet.runs.state(dir); {
		case dir == v.recCur():
			writeErr(w, http.StatusConflict, "It is being recorded: end the meeting first")
			return "", "", false
		case v.catchBusy(dir):
			writeErr(w, http.StatusConflict, "It is being read: stop that first")
			return "", "", false
		case busy:
			writeErr(w, http.StatusConflict, "Its notes are being written")
			return "", "", false
		}
		return dir, "", true
	}
	if nd, id := v.notesDir(), plainName(id); nd != "" && id != "" && !strings.HasPrefix(id, ".") {
		p := filepath.Join(nd, recMeetings, id+".md")
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return "", p, true
		}
	}
	writeErr(w, http.StatusNotFound, "That meeting isn't there")
	return "", "", false
}

// meetTrash deletes p (a file or folder): to the vault's trash when it's in the vault (so the index, the sync and
// the Meetings database follow), else from the disk. Nothing there: nothing happens.
func (v *voiceState) meetTrash(p string) error {
	if _, err := os.Lstat(p); err != nil {
		return nil
	}
	if vt, rel := v.recInVault(p); vt != nil {
		err := vt.Delete(rel)
		if errors.Is(err, vault.ErrNotFound) { // made a moment ago: not in the index yet
			vt.Rescan()
			err = vt.Delete(rel)
		}
		return err
	}
	return os.RemoveAll(p)
}

func (s *Server) voiceMeetingDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &in) {
		return
	}
	v := s.voice()
	dir, row, ok := v.meetDeleteOf(w, in.ID)
	if !ok {
		return
	}
	if dir != "" {
		if err := v.meetTrash(dir); err != nil {
			logf("voice: couldn't delete a meeting: %v", recErr(err))
			writeErr(w, http.StatusInternalServerError, "Couldn't delete it: "+recErr(err).Error())
			return
		}
		row = recNotesPath(dir) // notes.md went with the folder; the row beside it is left
		if row == "" {
			row = dir + ".md"
		}
	}
	if err := v.meetTrash(row); err != nil {
		logf("voice: couldn't delete a meeting's notes: %v", recErr(err))
		writeErr(w, http.StatusInternalServerError, "Couldn't delete its notes: "+recErr(err).Error())
		return
	}
	logf("voice: deleted a meeting")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) voiceMeetingSoundDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &in) {
		return
	}
	v := s.voice()
	dir := v.recDirOf(in.ID)
	switch {
	case dir == "" || !recHasSound(dir):
		writeErr(w, http.StatusNotFound, "That recording isn't there, or its sound was deleted")
		return
	case dir == v.recCur():
		writeErr(w, http.StatusConflict, "It is being recorded: end the meeting first")
		return
	case v.catchBusy(dir):
		writeErr(w, http.StatusConflict, "It is being read: stop that first")
		return
	}
	for _, name := range []string{recMeFile, recThemFile} {
		if err := v.meetTrash(filepath.Join(dir, name)); err != nil {
			logf("voice: couldn't delete a meeting's sound: %v", recErr(err))
			writeErr(w, http.StatusInternalServerError, "Couldn't delete its sound: "+recErr(err).Error())
			return
		}
	}
	catchKeepDrop(dir) // what a stopped Read again read is no use without the sound
	logf("voice: deleted a meeting's sound")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
