// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/platform"
	"orbit/internal/vault"
	"orbit/internal/voice"
)

// Writing a meeting's notes later (PROTOCOL 49.9). A recorded meeting that has its transcript and no notes (Claude
// failed, Ask Claude was off, under a minute of speech, an earlier build) can get them: Write notes on the island's
// card when they failed, or on the Meetings page (voice_meeting_list.go). One that has notes can have them written
// again from its transcript (Write again on that page): the old notes go to the vault's trash first, as Read again
// does. It is the whole run of the meeting's end (voice_notes.go): the meeting read back from its folder (the marker,
// transcript.md, shots/), the notes placed as a row of the Meetings database beside the folder, renamed "<date> —
// <title>".
//
//	GET  /api/voice/meeting/notes (local): the recorded meetings without notes
//	POST /api/voice/meeting/notes (local) {id, again?}: write one's notes (again: it has notes, they're written anew)

const (
	notesListMax  = 20 // meetings listed
	notesAgainFor = 2 * time.Minute
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/voice/meeting/notes", s.localOnly(s.voiceNotesList))
		s.mux.Handle("POST /api/voice/meeting/notes", s.localOnly(s.voiceNotesWrite))
	})
}

// notesRuns are the meetings whose notes are being written (by folder), and why the last try failed.
type notesRuns struct {
	mu   sync.Mutex
	busy map[string]bool
	why  map[string]string
}

// begin marks dir's notes as being written (false: they are already).
func (r *notesRuns) begin(dir string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.busy[dir] {
		return false
	}
	if r.busy == nil {
		r.busy, r.why = map[string]bool{}, map[string]string{}
	}
	r.busy[dir] = true
	return true
}

// end marks them done; why is why they failed ("" = written).
func (r *notesRuns) end(dir, why string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.busy, dir)
	if why == "" {
		delete(r.why, dir)
	} else {
		r.why[dir] = why
	}
}

// state is whether dir's notes are being written, and why they failed last.
func (r *notesRuns) state(dir string) (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.busy[dir], r.why[dir]
}

// notesFailCard says the notes failed and why, with Write notes (the whole run again) and Open (the transcript).
func (v *voiceState) notesFailCard(d recDone, why string) {
	f := d.file(recTranscript)
	v.s.ShowCard(platform.IslandCard{ID: notesCardID, Kind: "info", Icon: "mic", Title: "Meeting saved without notes",
		Text: "The notes failed: " + voiceClipN(why, 90), Accent: "warn", Until: time.Now().Add(notesAgainFor),
		Buttons: []platform.IslandButton{{ID: "notes", Label: "Write notes", Primary: true}, {ID: "open", Label: "Open"}}},
		func(b string) {
			switch {
			case v.s.opt.Demo:
			case b == "notes":
				if err := v.notesAgain(d); err != nil {
					v.notesCard(f, "Meeting saved without notes", err.Error())
				}
			case b == "open":
				v.notesOpen(f)
			}
		})
}

// notesAgain writes d's notes now, off the caller's goroutine: the island says so, then shows them or why not.
func (v *voiceState) notesAgain(d recDone) error {
	if !v.claudeOn() {
		return errors.New(v.claudeOffWhy("Turn on “Ask Claude” for notes"))
	}
	if busy, _ := v.meet.runs.state(d.dir); busy {
		return errors.New("Its notes are being written")
	}
	if _, err := os.Stat(d.dir); err != nil || recNotesPath(d.dir) != "" {
		return errors.New("It has notes already, or its folder is gone")
	}
	v.s.ShowCard(platform.IslandCard{ID: notesCardID, Kind: "info", Icon: "mic", Title: "Writing the meeting’s notes…",
		Text: d.title(), Until: time.Now().Add(2*(notesLimitAbout(d)+notesSlack) + time.Minute)}, nil) // with the pictures, then without
	logf("voice: writing a meeting's notes again")
	v.meet.notes.Add(1)
	go func() { defer v.meet.notes.Done(); v.notesRun(d) }()
	return nil
}

// ---- a meeting read back from its folder ----------------------------------------------------------------------

// recLineRe is a line of transcript.md: "**[mm:ss] Who:** text" (recWriteTranscript).
var recLineRe = regexp.MustCompile(`^\*\*\[(?:(\d+):)?(\d+):(\d{2})\] ([^*:]+):\*\* (.*)$`)

// recLoad reads Orbit's recording in dir back for its notes: when (the marker's start; the transcript's meeting
// property for when recording started, else the marker's time), the call, the transcript's lines and the
// screenshots in shots/ (each at its file's time since the marker was written, which is when recording started).
func (v *voiceState) recLoad(dir string) (recDone, error) {
	mark, ok := recMarkOf(dir)
	if !ok {
		return recDone{}, errors.New("not a recording of Orbithread's")
	}
	b, err := os.ReadFile(filepath.Join(dir, recTranscript))
	if err != nil {
		return recDone{}, errors.New("its transcript isn't there")
	}
	d := recDone{dir: dir, start: mark.Start.Local(), call: mark.Call}
	if mk, ok := catchMarkOf(dir); ok {
		d.kindOf(mk) // PROTOCOL 66
	}
	began := d.start
	if st, err := os.Stat(filepath.Join(dir, recMarker)); err == nil {
		began = st.ModTime()
	}
	props, body := vault.SplitProps(string(b))
	if s, _ := props["meeting"].(string); s != "" {
		d.at, _ = time.ParseInLocation("2006-01-02T15:04", s, time.Local)
	}
	if d.at.IsZero() {
		d.at = began
	}
	if d.start.IsZero() {
		d.start = d.at
	}
	if _, rel := v.recInVault(dir); rel != "" {
		d.note = rel
	}
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		m := recLineRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		h, _ := strconv.Atoi(m[1])
		mm, _ := strconv.Atoi(m[2])
		ss, _ := strconv.Atoi(m[3])
		at := ((h*60+mm)*60 + ss) * voice.Rate
		d.lines = append(d.lines, voice.Line{Who: strings.TrimSpace(m[4]), Text: m[5], From: at, To: at + voice.Rate})
	}
	if len(d.lines) == 0 {
		return recDone{}, errors.New("its transcript is empty")
	}
	for i := range d.lines[:len(d.lines)-1] {
		d.lines[i].To = max(d.lines[i].From, d.lines[i+1].From) // a line lasts until the next one
	}
	last := d.lines[len(d.lines)-1].From
	list, _ := os.ReadDir(filepath.Join(dir, recShotsDir))
	for _, e := range list {
		if e.IsDir() || !strings.EqualFold(path.Ext(e.Name()), ".jpg") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		at := 0
		if info, err := e.Info(); err == nil {
			at = min(max(0, int(info.ModTime().Sub(began)/time.Second)*voice.Rate), last)
		}
		d.shots = append(d.shots, recShot{name: recShotsDir + "/" + e.Name(), at: at})
	}
	slices.SortFunc(d.shots, func(a, b recShot) int { return strings.Compare(a.name, b.name) })
	return d, nil
}

// noNotes reports whether dir is Orbit's recording with a transcript and no notes.
func noNotes(dir string) bool {
	if _, ok := recMarkOf(dir); !ok || recNotesPath(dir) != "" {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, recTranscript))
	return err == nil && st.Mode().IsRegular()
}

// noNotesView is a meeting without notes, for Settings.
type noNotesView struct {
	ID      string    `json:"id"` // its folder's name
	Start   time.Time `json:"start"`
	Call    string    `json:"call,omitempty"`
	Shots   int       `json:"shots"`
	Writing bool      `json:"writing"`
	Failed  string    `json:"failed,omitempty"` // why the last try failed (since Orbit started)
}

// noNotesList are the recorded meetings without notes, newest first (at most notesListMax); not the one being
// recorded.
func (v *voiceState) noNotesList() []noNotesView {
	cur := v.recCur()
	var out []noNotesView
	for _, base := range v.recBases() {
		list, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range list {
			dir := filepath.Join(base, e.Name())
			if !e.IsDir() || dir == cur || !noNotes(dir) {
				continue
			}
			mark, _ := recMarkOf(dir)
			n := noNotesView{ID: e.Name(), Start: mark.Start, Call: mark.Call}
			if mark.Start.IsZero() {
				if st, err := os.Stat(filepath.Join(dir, recMarker)); err == nil {
					n.Start = st.ModTime()
				}
			}
			shots, _ := os.ReadDir(filepath.Join(dir, recShotsDir))
			for _, s := range shots {
				if !s.IsDir() && strings.EqualFold(path.Ext(s.Name()), ".jpg") {
					n.Shots++
				}
			}
			n.Writing, n.Failed = v.meet.runs.state(dir)
			out = append(out, n)
		}
	}
	slices.SortStableFunc(out, func(a, b noNotesView) int { return b.Start.Compare(a.Start) })
	return out[:min(len(out), notesListMax)]
}

// noNotesDir is the folder of the meeting without notes named id ("" = none such): only a folder directly in a
// folder of recordings, never a path from outside.
func (v *voiceState) noNotesDir(id string) string {
	if id = plainName(id); id == "" {
		return ""
	}
	for _, base := range v.recBases() {
		dir := filepath.Join(base, id)
		if st, err := os.Stat(dir); err == nil && st.IsDir() && dir != v.recCur() && noNotes(dir) {
			return dir
		}
	}
	return ""
}

func (s *Server) voiceNotesList(w http.ResponseWriter, r *http.Request) {
	list := s.voice().noNotesList()
	if list == nil {
		list = []noNotesView{}
	}
	// reading: what was skipped, or a whole recording again; sound: the recordings Read again works on (voice_catchup.go)
	writeJSON(w, http.StatusOK, map[string]any{"meetings": list, "reading": s.voice().catchViews(), "sound": s.voice().soundList()})
}

func (s *Server) voiceNotesWrite(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID    string `json:"id"`
		Again bool   `json:"again"`
	}
	if !decode(w, r, &in) {
		return
	}
	v := s.voice()
	if in.Again {
		v.notesWriteAgain(w, in.ID)
		return
	}
	dir := v.noNotesDir(in.ID)
	if dir != "" && v.catchStop(dir) { // its skipped parts are being read: stop, the notes follow (voice_catchup.go)
		writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
		return
	}
	if dir == "" {
		writeErr(w, http.StatusNotFound, "That meeting isn't there, or it has notes")
		return
	}
	d, err := v.recLoad(dir)
	if err != nil {
		writeErr(w, http.StatusConflict, "Can't write its notes: "+err.Error())
		return
	}
	if err := v.notesAgain(d); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

// notesWriteAgain writes the notes of the meeting named id again from its transcript: the old ones to the vault's
// trash first (only once nothing stands in the way, so a refusal leaves them), then the whole run of its end.
func (v *voiceState) notesWriteAgain(w http.ResponseWriter, id string) {
	dir := v.recDirOf(id)
	if dir == "" || recNotesPath(dir) == "" {
		writeErr(w, http.StatusNotFound, "That meeting isn't there, or it has no notes")
		return
	}
	busy, _ := v.meet.runs.state(dir)
	switch {
	case !v.claudeOn():
		writeErr(w, http.StatusConflict, v.claudeOffWhy("Turn on “Ask Claude” for notes"))
		return
	case busy:
		writeErr(w, http.StatusConflict, "Its notes are being written")
		return
	case dir == v.recCur():
		writeErr(w, http.StatusConflict, "It is being recorded")
		return
	case v.catchBusy(dir):
		writeErr(w, http.StatusConflict, "It is being read: its notes follow")
		return
	}
	d, err := v.recLoad(dir)
	if err != nil {
		writeErr(w, http.StatusConflict, "Can't write its notes: "+err.Error())
		return
	}
	if err := v.notesDrop(dir); err != nil {
		writeErr(w, http.StatusInternalServerError, "Couldn't put the old notes away: "+recErr(err).Error())
		return
	}
	if err := v.notesAgain(d); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}
