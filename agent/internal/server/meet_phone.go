// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
)

// Recordings from a phone (PROTOCOL 66.7). The phone records (a WAV, maybe photos or a video, marks for issues) and
// this PC reads it as it reads an added recording (meet_import.go, PROTOCOL 66.1). The phone uploads each file with
// the resumable uploads (PROTOCOL 43.1, permission files), then names them in one request; the PC takes the files out
// of its uploads (moved, never copied; only files the same phone uploaded) into a meeting folder: the sound becomes
// audio-them.wav, the video source.mp4, the photos shots/0001.jpg… (each file's time its moment in the recording, as
// a recording's screenshots), the marks issues.json (source "phone"; each with the photos from 5 s before to 2 s after
// it and their sheet, meet_sheet.go). Then it is read, written up (notes, or a test report), and handed to routines
// as an import is. Quiet on this PC; the phone gets an alert when it is done.
//
// A request is known by the phone and its client id (a uuid the phone makes): asking again, also after a restart,
// answers the same meeting. The phone meetings are remembered in .phone-meetings.json in Orbit's meetings data folder.
//
//	POST /api/meeting/phone          (files) {client, title, kind, routine, started, duration, audio, video, photos,
//	                                          marks, camera, device} → 202 {id}
//	GET  /api/meeting/phone/{id}     (files) → {state: reading|writing|done|failed, error?, title, routine?, notes}
//	GET  /api/meeting/phone/routines (files) → {routines: [{id, name, when}]} (the ones that are on)

const (
	phoneMeetsFile     = ".phone-meetings.json"
	phonePhotosMost    = 2000
	phoneMarksMost     = testIssuesMost
	phoneNoteMost      = 500 // letters of a mark's note
	phoneDurationMost  = 24 * time.Hour
	phoneAtSlack       = 2 * time.Second // a photo or mark this far past the end still counts (clocks drift)
	phoneMeetsKeep     = 500
	phoneMeetsKeepDays = 30
	phoneBodyMost      = 2 << 20
)

// A phone meeting's states.
const (
	pmReading = "reading"
	pmWriting = "writing"
	pmDone    = "done"
	pmFailed  = "failed"
)

// phoneAsk follows the notes' instruction for a recording made on a phone: one source, so nobody is "Me".
const phoneAsk = `This recording was made on a phone: everyone in it is labelled "Them", whoever spoke.`

var phoneClientRe = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/meeting/phone", s.dev(auth.PermFiles, s.meetingPhone))
		s.mux.Handle("GET /api/meeting/phone/routines", s.devQuiet(auth.PermFiles, s.meetingPhoneRoutines))
		s.mux.Handle("GET /api/meeting/phone/{id}", s.devQuiet(auth.PermFiles, s.meetingPhoneStatus))
	})
}

// phoneMeet is one phone meeting, as remembered.
type phoneMeet struct {
	Client  string    `json:"client"`
	Device  string    `json:"device"` // the phone's id ("" the user at this PC)
	Name    string    `json:"name,omitempty"`
	ID      string    `json:"id"`  // the meeting folder's name when it was made: what the phone asks about
	Dir     string    `json:"dir"` // the folder now (renamed after its notes)
	Title   string    `json:"title"`
	Routine string    `json:"routine,omitempty"`
	State   string    `json:"state"`
	Error   string    `json:"error,omitempty"`
	Notes   bool      `json:"notes,omitempty"`
	Ready   bool      `json:"ready"` // its files are in the folder and reading started
	Told    bool      `json:"told,omitempty"`
	Created time.Time `json:"created"`
}

// phoneMeets are the phone meetings: the file, and the ones being worked on since Orbit started.
var phoneMeets = struct {
	sync.Mutex
	list   []*phoneMeet
	loaded string // the file the list was read from
	live   map[string]bool
}{live: map[string]bool{}}

func phoneMeetsPath() string { return filepath.Join(recDataDir(), phoneMeetsFile) }

// phoneMeetsLoad reads the list when not read yet (phoneMeets held).
func phoneMeetsLoad() {
	p := phoneMeetsPath()
	if phoneMeets.loaded == p {
		return
	}
	phoneMeets.loaded, phoneMeets.list = p, nil
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &phoneMeets.list)
	}
}

// phoneMeetsSave writes the list, the newest phoneMeetsKeep of the last phoneMeetsKeepDays (phoneMeets held).
func phoneMeetsSave() {
	cut := time.Now().Add(-phoneMeetsKeepDays * 24 * time.Hour)
	phoneMeets.list = slices.DeleteFunc(phoneMeets.list, func(m *phoneMeet) bool { return m.Created.Before(cut) })
	if n := len(phoneMeets.list); n > phoneMeetsKeep {
		phoneMeets.list = phoneMeets.list[n-phoneMeetsKeep:]
	}
	b, _ := json.MarshalIndent(phoneMeets.list, "", "  ")
	err := os.MkdirAll(filepath.Dir(phoneMeetsPath()), 0o700)
	if err == nil {
		err = writeFileAtomic(phoneMeetsPath(), b)
	}
	if err != nil {
		logf("voice: couldn't save the phone meetings: %v", recErr(err))
	}
}

// phoneMeetDir: the recording in dir came from a phone (its pass goes where phone recordings are read, Settings →
// Processing device).
func phoneMeetDir(dir string) bool {
	if dir == "" {
		return false
	}
	phoneMeets.Lock()
	defer phoneMeets.Unlock()
	phoneMeetsLoad()
	return phoneMeetFind(func(m *phoneMeet) bool { return m.Dir == dir }) != nil
}

// phoneMeetFind is the phone meeting with id, or the device's with client (phoneMeets held).
func phoneMeetFind(f func(m *phoneMeet) bool) *phoneMeet {
	for i := len(phoneMeets.list) - 1; i >= 0; i-- { // the newest: a folder's name may come back after a rename
		if f(phoneMeets.list[i]) {
			return phoneMeets.list[i]
		}
	}
	return nil
}

// phoneMeetIn is the request's body.
type phoneMeetIn struct {
	Client   string  `json:"client"`
	Title    string  `json:"title"`
	Kind     string  `json:"kind"`
	Routine  string  `json:"routine"`
	Started  int64   `json:"started"`  // epoch ms
	Duration int64   `json:"duration"` // ms
	Audio    string  `json:"audio"`
	Video    *string `json:"video"`
	Photos   []struct {
		FileID string `json:"fileId"`
		At     int64  `json:"at"`
	} `json:"photos"`
	Marks []struct {
		At   int64  `json:"at"`
		Note string `json:"note"`
	} `json:"marks"`
	Camera string `json:"camera"`
	Device string `json:"device"`
}

// phoneFile is a file of the request: its upload, where it goes in the folder, and what it must be.
type phoneFile struct {
	id, to, want string // want: wav, jpeg or mp4
	at           time.Duration
	from         string // the upload's path ("" not there)
}

func (s *Server) meetingPhone(w http.ResponseWriter, r *http.Request) {
	if !meetSupported() {
		writeErr(w, http.StatusNotFound, "This PC can't read recordings")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, phoneBodyMost)
	var in phoneMeetIn
	if !decode(w, r, &in) {
		return
	}
	dev := ""
	if p := peerOf(r); p != nil && !p.Local {
		dev = p.DeviceID
	}
	files, why := phoneCheck(&in, s.cfg.Get().MeetingRoutines)
	if why != "" {
		writeErr(w, http.StatusBadRequest, why)
		return
	}
	phoneMeets.Lock()
	defer phoneMeets.Unlock()
	phoneMeetsLoad()
	m := phoneMeetFind(func(m *phoneMeet) bool { return m.Device == dev && m.Client == in.Client })
	if m != nil && m.Ready {
		writeJSON(w, http.StatusAccepted, map[string]string{"id": m.ID})
		return
	}
	// each file: an upload of this phone, of the right kind; or, asked again after a try that broke off, in place
	have := s.uploadIndex()
	for i := range files {
		f := &files[i]
		p, ok := have[f.id]
		if ok && !s.phoneOwns(f.id, dev) {
			ok = false
		}
		if !ok {
			if m != nil && m.Dir != "" {
				if _, err := os.Stat(filepath.Join(m.Dir, f.to)); err == nil {
					continue
				}
			}
			writeErr(w, http.StatusNotFound, "There's no file "+f.id+" from this device here: upload it first")
			return
		}
		if why := phoneSniff(p, f.want); why != "" {
			writeErr(w, http.StatusBadRequest, why)
			return
		}
		f.from = p
	}
	start := time.UnixMilli(in.Started)
	if m == nil || m.Dir == "" || !dirThere(m.Dir) {
		v := s.voice()
		ftitle := nonEmpty(in.Title, map[string]string{meetKindMeeting: "Phone meeting", meetKindTest: "Test session"}[in.Kind])
		dir, _, err := v.recMakeFolder(start, ftitle)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, recErr(err).Error())
			return
		}
		if m == nil {
			m = &phoneMeet{Client: in.Client, Device: dev, Created: time.Now()}
			phoneMeets.list = append(phoneMeets.list, m)
		}
		m.ID, m.Dir = filepath.Base(dir), dir
		mk := catchMark{Start: start.Format(time.RFC3339), Kind: in.Kind, Imported: true, Routine: in.Routine,
			Title: in.Title, Added: time.Now().Format(time.RFC3339), Source: "phone", Phone: m.ID, Device: in.Device}
		if err := markWrite(dir, mk, start); err != nil {
			os.RemoveAll(dir)
			writeErr(w, http.StatusInternalServerError, recErr(err).Error())
			return
		}
	}
	m.Name, m.Title, m.Routine, m.State, m.Error = in.Device, in.Title, in.Routine, pmReading, ""
	phoneMeetsSave() // known before the files move: asked again, the same meeting goes on
	for _, f := range files {
		if f.from == "" {
			continue
		}
		to := filepath.Join(m.Dir, f.to)
		if err := phoneMove(f.from, to); err != nil {
			writeErr(w, http.StatusInternalServerError, "Couldn't take the file "+f.id+": "+recErr(err).Error())
			return
		}
		s.uploadForget(f.id)
		if f.want == "jpeg" {
			at := start.Add(f.at)
			_ = os.Chtimes(to, at, at) // recLoad times screenshots by their files
		}
	}
	m.Ready = true
	phoneMeets.live[m.ID] = true
	phoneMeetsSave()
	marks := make([]phoneMark, 0, len(in.Marks))
	for _, k := range in.Marks {
		marks = append(marks, phoneMark{at: time.Duration(k.At) * time.Millisecond, note: oneLine(k.Note)})
	}
	var photos []phoneFile
	for _, f := range files {
		if f.want == "jpeg" {
			photos = append(photos, f)
		}
	}
	logf("voice: a recording from a phone: %d photos, %d marks", len(photos), len(marks))
	go s.voice().phoneRun(m.ID, m.Dir, marks, photos)
	writeJSON(w, http.StatusAccepted, map[string]string{"id": m.ID})
}

// phoneCheck checks a request and normalises it: the files it names (or why it can't be).
func phoneCheck(in *phoneMeetIn, routines []config.MeetingRoutine) ([]phoneFile, string) {
	in.Title = oneLine(in.Title)
	if len([]rune(in.Title)) > testTitleMost {
		in.Title = string([]rune(in.Title)[:testTitleMost])
	}
	in.Device = cleanText(oneLine(in.Device), 60)
	in.Kind = nonEmpty(in.Kind, meetKindMeeting)
	dur := time.Duration(in.Duration) * time.Millisecond
	now := time.Now()
	switch {
	case !phoneClientRe.MatchString(in.Client):
		return nil, "client must be the recording's uuid"
	case in.Kind != meetKindMeeting && in.Kind != meetKindTest:
		return nil, "kind must be meeting or test"
	case in.Camera != "" && in.Camera != "off" && in.Camera != "photos" && in.Camera != "video":
		return nil, "camera must be off, photos or video"
	case in.Routine != "" && routineByID(routines, in.Routine) == nil:
		return nil, "There's no such routine"
	case in.Started <= 0 || time.UnixMilli(in.Started).After(now.Add(24*time.Hour)) || time.UnixMilli(in.Started).Year() < 2020:
		return nil, "started must be when recording started (epoch ms)"
	case dur <= 0 || dur > phoneDurationMost:
		return nil, "duration must be the recording's length in ms (at most 24 hours)"
	case !validFileID(in.Audio):
		return nil, "audio must be an upload's fileId"
	case in.Video != nil && *in.Video != "" && !validFileID(*in.Video):
		return nil, "video must be an upload's fileId or null"
	case len(in.Photos) > phonePhotosMost:
		return nil, fmt.Sprintf("at most %d photos", phonePhotosMost)
	case len(in.Marks) > phoneMarksMost:
		return nil, fmt.Sprintf("at most %d marks", phoneMarksMost)
	}
	inTime := func(ms int64) bool {
		return ms >= 0 && time.Duration(ms)*time.Millisecond <= dur+phoneAtSlack
	}
	for i, k := range in.Marks {
		if !inTime(k.At) {
			return nil, fmt.Sprintf("mark %d is outside the recording", i+1)
		}
		if len([]rune(k.Note)) > phoneNoteMost {
			return nil, fmt.Sprintf("mark %d's note is longer than %d letters", i+1, phoneNoteMost)
		}
	}
	files := []phoneFile{{id: in.Audio, to: "source.wav", want: "wav"}}
	if in.Video != nil && *in.Video != "" {
		files = append(files, phoneFile{id: *in.Video, to: "source.mp4", want: "mp4"})
	}
	photos := slices.Clone(in.Photos)
	sort.SliceStable(photos, func(a, b int) bool { return photos[a].At < photos[b].At })
	for i, p := range photos {
		if !validFileID(p.FileID) {
			return nil, fmt.Sprintf("photo %d's fileId isn't an upload's", i+1)
		}
		if !inTime(p.At) {
			return nil, fmt.Sprintf("photo %d is outside the recording", i+1)
		}
		files = append(files, phoneFile{id: p.FileID, to: filepath.Join(recShotsDir, fmt.Sprintf("%04d.jpg", i+1)),
			want: "jpeg", at: time.Duration(p.At) * time.Millisecond})
	}
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f.id] {
			return nil, "a file is named twice: " + f.id
		}
		seen[f.id] = true
	}
	return files, ""
}

// uploadIndex is every finished upload here, by fileId: its path.
func (s *Server) uploadIndex() map[string]string {
	out := map[string]string{}
	ents, err := os.ReadDir(s.filesDir())
	if err != nil {
		return out
	}
	for _, e := range ents {
		if id, _, ok := strings.Cut(e.Name(), "-"); ok && validFileID(id) && e.Type().IsRegular() {
			out[id] = filepath.Join(s.filesDir(), e.Name())
		}
	}
	return out
}

// phoneOwns: upload id was uploaded by dev (PROTOCOL 43.2's owner; "" the user at this PC).
func (s *Server) phoneOwns(id, dev string) bool {
	a, ok := s.readACL(id)
	if !ok {
		return false // an upload with no owner recorded (an app older than 4.9) is nobody's to take
	}
	return a.Owner == dev
}

// uploadForget removes what is kept beside a taken upload: its SHA-256 and who may fetch it.
func (s *Server) uploadForget(id string) {
	for _, p := range []string{s.shaPath(id), s.aclPath(id)} {
		if p != "" {
			os.Remove(p)
		}
	}
}

// phoneSniff: the file at p is what want says (by its content, not its name): why not.
func phoneSniff(p, want string) string {
	f, err := os.Open(p)
	if err != nil {
		return "Couldn't read an upload"
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	switch want {
	case "wav":
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return "Couldn't read the audio"
		}
		errEnough := errors.New("enough")
		err := wavDecodeFrom(f, func([]float32) error { return errEnough })
		if err != nil && err != errEnough {
			return "The audio must be a WAV file Orbithread reads (16-bit PCM): " + err.Error()
		}
	case "jpeg":
		if http.DetectContentType(head) != "image/jpeg" {
			return "A photo isn't a JPEG"
		}
	case "mp4":
		if n < 12 || string(head[4:8]) != "ftyp" {
			return "The video isn't an MP4"
		}
	}
	return ""
}

// phoneMove moves an upload to to (a copy and a delete across drives), making its folder.
func phoneMove(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	if err := os.Rename(from, to); err == nil {
		return nil
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := to + ".part"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, to)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	in.Close()
	return os.Remove(from)
}

func dirThere(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// phoneMark is a mark made on the phone.
type phoneMark struct {
	at   time.Duration
	note string
}

// phoneRun reads a phone meeting: its sound into audio-them.wav, its marks into issues.json, then the reading pass;
// its notes and routines follow as for any recording (phoneMeetEnd hears how it ends).
func (v *voiceState) phoneRun(id, dir string, marks []phoneMark, photos []phoneFile) {
	fail := func(why string) {
		importStep(dir, "failed", why)
		logf("voice: a recording from a phone failed: %s", why)
		v.s.phoneMeetEnd(dir, pmFailed, why, recFile{}, "")
	}
	importStep(dir, "decoding", "")
	src := filepath.Join(dir, "source.wav")
	if _, err := os.Stat(src); err == nil {
		n, err := importAudio(dir, src)
		switch {
		case err != nil:
			fail(err.Error())
			return
		case n == 0:
			fail("The recording has no sound")
			return
		}
		os.Remove(src) // its sound is audio-them.wav now
	} else if !recHasSound(dir) {
		fail("The recording's sound is missing")
		return
	}
	if len(marks) > 0 {
		issuesWrite(dir, phoneIssues(dir, marks, photos))
	}
	importStep(dir, "", "")
	if err := v.catchAgain(dir); err != nil {
		fail(err.Error())
	}
}

// phoneIssues are the issues of a phone's marks: each with the photos from sheetBefore before it to sheetAfter after
// it (its sheet, and the nearest at full size).
func phoneIssues(dir string, marks []phoneMark, photos []phoneFile) []testIssue {
	offs := make([]time.Duration, len(photos))
	out := make([]testIssue, 0, len(marks))
	for i, k := range marks {
		n := i + 1
		is := testIssue{N: n, At: int(k.at / time.Second), Said: k.note, Shots: []string{}, Source: "phone"}
		for j, p := range photos {
			offs[j] = p.at - k.at
		}
		picked, moment := sheetPick(offs)
		var frames []sheetFrame
		for _, j := range picked {
			b, err := os.ReadFile(filepath.Join(dir, photos[j].to))
			if err != nil {
				continue
			}
			frames = append(frames, sheetFrame{jpg: b, off: offs[j]})
			is.Shots = append(is.Shots, filepath.Base(photos[j].to))
		}
		if len(frames) != len(picked) {
			moment = -1
		}
		is.Sheet, is.Moment = sheetSave(dir, n, frames, moment)
		for _, name := range []string{is.Moment, is.Sheet} {
			if name != "" {
				is.Shots = append([]string{name}, is.Shots...)
			}
		}
		out = append(out, is)
	}
	return out
}

// phoneMeetEnd hears how a recording made on a phone goes (meet_phone's own steps, voice_notes.go): writing, done
// (f: its notes, when written) or failed. Done and failed tell the phone, once.
func (s *Server) phoneMeetEnd(dir, state, why string, f recFile, title string) {
	mk, ok := catchMarkOf(dir)
	if !ok || mk.Phone == "" {
		return
	}
	phoneMeets.Lock()
	phoneMeetsLoad()
	m := phoneMeetFind(func(m *phoneMeet) bool { return m.ID == mk.Phone })
	if m == nil {
		phoneMeets.Unlock()
		return
	}
	m.Dir, m.State, m.Error = dir, state, ""
	if state == pmFailed {
		m.Error = why
	}
	if state == pmDone {
		m.Notes = f.note != "" || f.disk != ""
	}
	end := state == pmDone || state == pmFailed
	if end {
		delete(phoneMeets.live, m.ID)
	} else {
		phoneMeets.live[m.ID] = true
	}
	tell := end && !m.Told && m.Device != ""
	if tell {
		m.Told = true
	}
	name := nonEmpty(nonEmpty(m.Title, title), nonEmpty(mk.Title, meetTitle(filepath.Base(dir), "", true)))
	dev := m.Device
	phoneMeetsSave()
	phoneMeets.Unlock()
	if !tell {
		return
	}
	a := model.AlertBody{DeviceID: s.cfg.ID()}
	switch {
	case state == pmFailed:
		a.Title, a.Text = "Couldn't read a recording", fmt.Sprintf("‘%s’: %s", name, why)
	case f.note != "":
		a.Title, a.Text, a.Note = "Notes ready", fmt.Sprintf("Notes ready for ‘%s’", name), f.note
	case f.disk != "":
		a.Title, a.Text = "Notes ready", fmt.Sprintf("Notes ready for ‘%s’", name)
	default:
		a.Title, a.Text = "Recording read", fmt.Sprintf("‘%s’: %s", name, why)
	}
	a.Title, a.Text = cleanText(a.Title, 80), cleanText(a.Text, 300)
	s.send(s.newMsg(model.MsgAlert, dev, a))
}

func (s *Server) meetingPhoneStatus(w http.ResponseWriter, r *http.Request) {
	if !meetSupported() {
		writeErr(w, http.StatusNotFound, "This PC can't read recordings")
		return
	}
	dev := ""
	if p := peerOf(r); p != nil && !p.Local {
		dev = p.DeviceID
	}
	id := r.PathValue("id")
	phoneMeets.Lock()
	phoneMeetsLoad()
	var out map[string]any
	if m := phoneMeetFind(func(m *phoneMeet) bool { return m.ID == id && m.Device == dev }); m != nil {
		state, why := m.State, m.Error
		if (state == pmReading || state == pmWriting) && !phoneMeets.live[m.ID] {
			state, why = pmFailed, "Orbithread stopped on the PC before it finished: use Read again on its Meetings page"
		}
		if !m.Ready && state != pmFailed {
			state, why = pmFailed, "Its files didn't all arrive: send it again"
		}
		out = map[string]any{"state": state, "title": nonEmpty(m.Title, meetTitle(filepath.Base(m.Dir), "", true)),
			"notes": m.Notes}
		if why != "" && state == pmFailed {
			out["error"] = why
		}
		if m.Routine != "" {
			out["routine"] = m.Routine
			if rt := routineByID(s.cfg.Get().MeetingRoutines, m.Routine); rt != nil {
				out["routineName"] = rt.Name
			}
		}
	}
	phoneMeets.Unlock()
	if out == nil {
		writeErr(w, http.StatusNotFound, "There's no such recording from this device")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) meetingPhoneRoutines(w http.ResponseWriter, r *http.Request) {
	if !meetSupported() {
		writeErr(w, http.StatusNotFound, "This PC can't read recordings")
		return
	}
	type item struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		When string `json:"when"`
	}
	out := []item{}
	for _, rt := range s.cfg.Get().MeetingRoutines {
		if rt.On {
			out = append(out, item{rt.ID, rt.Name, nonEmpty(rt.When, "all")})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"routines": out})
}
