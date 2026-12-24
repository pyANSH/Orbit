// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/vault"
	"orbit/internal/voice"
)

// Recording a meeting (PROTOCOL 49.9). With config voice.meeting.record on (off by default) a meeting Orbit
// listens to is also recorded: both sources as 16 kHz mono WAV files (the microphone and the PC's sound, on the
// meeting's clock), screenshots of the meeting window (voice_shots.go), the transcript, and notes written from them
// after it (voice_notes.go). Consent comes first: the island offers a consent message to copy into the meeting's
// chat, and with voice.meeting.askOff unset (the default) nothing at all is written to disk until Start recording is
// pressed. Skip discards what was recorded for that meeting at any time. Everything goes in the Orbit Notes vault
// under Meetings/<date> <time> <title>/ (Orbit's data folder when the vault can't be opened); audio and screenshots
// older than voice.meeting.keepDays are deleted by recSweep, the notes and the transcript stay.
//
// The audio is written as the meeting goes under hidden names (the vault's scan and sync skip them), with the WAV
// header made right every recFlushEvery, so a crash loses at most that much; the files get their names when the
// meeting stops, or at the next sweep after a crash.
//
//	POST /api/voice/meeting/record (local) {on}: start recording the meeting on, or skip it → GET /api/voice

const (
	recCardID     = "voice-record" // consent, Copy / Skip / Start recording
	recWinCardID  = "voice-record-window"
	recConsentFor = 3 * time.Second // the consent card once recording runs (its Copy stays on the controls)
	recAskFor     = time.Minute     // the question when asking first (it holds the island open; then Record on the controls)
	recReminder   = "Recording other people usually needs their consent."
	recFlushEvery = 2 * time.Second
	recSweepEvery = 6 * time.Hour
	recSweepFirst = time.Minute
	recMarker     = ".orbit-meeting" // in a recording's folder: Orbit made it (the sweep only deletes in those)
	recMeetings   = "Meetings"       // the vault's folder of recordings
	recMeFile     = "audio-me.wav"
	recThemFile   = "audio-them.wav"
	recShotsDir   = "shots"
	recTranscript = "transcript.md"
	recNotes      = "notes.md"
)

// recDataDir is where recordings go when the vault can't be opened (a variable for tests).
var recDataDir = func() string { return filepath.Join(platform.DataDir(), "meetings") }

// recPill is the island's steady sign while a meeting is recorded (meetPill while it's only listened to): red with the
// record dot, where meetPill is a green mic, so the two are never confused.
var recPill = &platform.IslandMini{Icon: "record", Title: "Orbithread is recording the meeting", Text: "Recording", Accent: "bad", Steady: true}

// A recording's states.
const (
	recAsking  = iota // waiting for Start recording: nothing is on disk
	recOn             // recording
	recSkipped        // skipped (what was recorded is deleted)
	recEnded          // the meeting stopped: the files are done
	recFailed         // writing failed: what was written stays
)

// meetRec is one meeting's recording (meetRun.rec; nil: the meeting isn't recorded).
type meetRec struct {
	mu       sync.Mutex
	state    int
	dir      string // the meeting's folder (absolute)
	note     string // its path in the vault ("" = in Orbit's data folder)
	from     int    // the meeting's clock when recording started
	at       time.Time
	me, them *wavTrack
	why      string // it failed: why
	shots    shotState
	stopShot func()         // ends the screenshots (nil = none running)
	shotDone sync.WaitGroup // the screenshots' goroutine
	shotKick chan struct{}  // take one now (voice_shots_pick.go)
	// paused (voice_pause.go): nothing is written; the pauses are left out of the audio
	held   bool
	heldAt int      // the meeting's clock when it was paused
	skip   int      // samples of pauses left out since recording started
	gaps   [][2]int // those pauses on the meeting's clock, for transcript.md's times
	// for the marker (voice_catchup.go): the meeting's start, call and speech model, the places the reader skipped,
	// and whether it's being written again
	start          time.Time
	call, model    string
	skipped        []voice.Place
	marking, dirty bool
	// a test session's (PROTOCOL 66, meet_test_session.go): its kind ("test"; "" a meeting), the routine chosen for
	// it and its title
	kind, routine, title string
}

func (m *meetRec) now() int {
	if m == nil {
		return -1
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// recording: audio is being written (not paused).
func (m *meetRec) recording() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state == recOn && !m.held
}

// hold pauses the recording at the meeting's clock at (on) or resumes it: the pause is left out of the audio.
func (m *meetRec) hold(on bool, at int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case on && !m.held:
		m.held, m.heldAt = true, at
	case !on && m.held:
		m.held = false
		if from := max(m.heldAt, m.from); (m.state == recOn || m.state == recFailed) && at > from {
			m.skip += at - from
			m.gaps = append(m.gaps, [2]int{from, at})
			if m.state == recOn {
				m.markLater() // the marker has the pauses, for reading what was skipped (voice_catchup.go)
			}
		}
	}
}

// ---- starting, skipping, finishing -----------------------------------------------------------------------------

// recOffer shows the consent card when a recorded meeting starts: with Ask before recording on it waits for Start
// recording (sticky, until answered, recAskFor or the meeting ends); with it off recording starts now and the card
// shows the consent message with Copy / Skip for recConsentFor (Copy stays on the meeting's controls).
func (v *voiceState) recOffer(r *meetRun) {
	if r.rec == nil {
		return
	}
	if v.s.cfg.Get().Voice.Meeting.AskOn() {
		v.recCard(r, true)
		return
	}
	if err := v.recStart(r); err != nil {
		v.meetCard("Couldn't record: "+err.Error(), "bad")
		return
	}
	v.recCard(r, false)
}

// recCard is the consent card: the message to copy, the reminder, Copy and Skip, and while asking Start recording.
func (v *voiceState) recCard(r *meetRun, asking bool) {
	consent := v.s.cfg.Get().Voice.Meeting.ConsentText()
	c := platform.IslandCard{ID: recCardID, MeetingSince: r.start, Kind: "info", Icon: "mic", Title: "Record this meeting?", Style: platform.CardStyleAnswer,
		Text: "“" + consent + "” " + recReminder, Accent: "warn", Sticky: true, Shared: true, Until: time.Now().Add(recAskFor),
		Buttons: []platform.IslandButton{{ID: "copy", Label: "Copy"}, {ID: "skip", Label: "Skip"}}}
	if asking {
		c.Buttons = append(c.Buttons, platform.IslandButton{ID: "start", Label: "Start recording", Primary: true})
	} else { // a moment only, never re-armed: the controls keep Copy while it records
		c.Title, c.Icon, c.Accent, c.Until, c.Sticky = "Recording this meeting", "record", "bad", time.Now().Add(recConsentFor), false
	}
	var on func(string)
	on = func(b string) {
		if v.meetNow() != r {
			return
		}
		switch b {
		case "copy": // on this PC only (recCopy)
			v.recCopy(r)
			if r.rec.now() == recAsking { // a click takes a card away: the question comes back, until its own time
				c.Buttons = slices.Clone(c.Buttons) // a queued click still holds the previous labels
				c.Buttons[0].Label = "Copied"
				v.s.ShowCard(c, on)
			}
		case "skip":
			v.recSkip(r)
		case "start":
			if err := v.recStart(r); err != nil {
				v.meetCard("Couldn't record: "+err.Error(), "bad")
				return
			}
			v.recCard(r, false)
		}
	}
	v.s.ShowCard(c, on)
}

// recStart starts recording r (nothing when it isn't asking): the meeting's folder, its two audio files, the
// screenshots. From now on the transcript keeps every line, for transcript.md.
func (v *voiceState) recStart(r *meetRun) error {
	m := r.rec
	if m == nil {
		return errors.New("recording is off")
	}
	m.mu.Lock()
	if m.state != recAsking {
		m.mu.Unlock()
		return nil
	}
	err := m.open(v, r)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.t.All = true
	r.mu.Unlock()
	if r.test != nil {
		r.test.startShots(v, r) // the screen the window in front is on, kept for issues (meet_test_session.go)
	} else {
		m.startShots(v, r)
	}
	v.s.pushTimerPill()
	logf("voice: recording the meeting")
	if r.lean { // queued now, so a crash or a restart during the meeting still gets it read (orbitsaver.go)
		v.s.saverQueueMeeting(m.dir, r.start)
	}
	return nil
}

// open makes the meeting's folder and its two audio files and starts recording (m.mu held).
func (m *meetRec) open(v *voiceState, r *meetRun) error {
	dir, note, err := v.recFolder(r)
	if err != nil {
		return err
	}
	from := r.pos()
	m.start, m.call, m.model, m.from = r.start, r.call, r.model, from
	if r.test != nil { // a test session (meet_test_session.go)
		m.kind, m.routine, m.title = meetKindTest, r.test.routine, r.test.title
	}
	mark, _ := json.Marshal(m.mark()) // {start, call, model, from}: voice_catchup.go
	if err := os.WriteFile(filepath.Join(dir, recMarker), mark, 0o600); err != nil {
		os.RemoveAll(dir)
		return err
	}
	if m.me, err = newWavTrack(dir, recMeFile); err == nil {
		m.them, err = newWavTrack(dir, recThemFile)
	}
	if err != nil {
		m.me.close(0)
		m.me = nil
		os.RemoveAll(dir)
		return err
	}
	m.state, m.dir, m.note, m.at = recOn, dir, note, time.Now()
	return nil
}

// recFolder makes the meeting's folder: Meetings/<date> <time> <title> in the vault, else in Orbit's data folder.
func (v *voiceState) recFolder(r *meetRun) (dir, note string, err error) {
	title := "Meeting"
	switch {
	case r.test != nil:
		title = nonEmpty(r.test.title, "Test session")
	case r.call != "":
		title = r.call + " call"
	}
	return v.recMakeFolder(r.start, title)
}

// recMakeFolder makes a recording's folder, Meetings/<date> <time> <title> (numbered when taken), in the vault, else
// in Orbit's data folder.
func (v *voiceState) recMakeFolder(start time.Time, title string) (dir, note string, err error) {
	name := start.Format("2006-01-02 15-04") + " " + vault.SafeName(title)
	base, rel := recDataDir(), ""
	if vt, verr := v.s.vaultOpen(); verr == nil {
		base, rel = filepath.Join(vt.Root(), recMeetings), recMeetings+"/"
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", "", err
	}
	for i := 1; i < 100; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s %d", name, i)
		}
		dir = filepath.Join(base, n)
		if err = os.Mkdir(dir, 0o700); err == nil {
			if rel != "" {
				note = rel + n
			}
			return dir, note, nil
		}
		if !os.IsExist(err) {
			return "", "", err
		}
	}
	return "", "", errors.New("no free folder name")
}

// recSkip skips recording r: nothing more is recorded and what was is deleted (its folder, which Orbit made). The
// meeting is still listened to.
func (v *voiceState) recSkip(r *meetRun) {
	m := r.rec
	if m == nil {
		return
	}
	m.stopShots()
	m.mu.Lock()
	was, dir := m.state, m.dir
	if was == recAsking || was == recOn {
		m.state = recSkipped
	}
	me, them := m.me, m.them
	m.me, m.them = nil, nil
	m.mu.Unlock()
	if was != recAsking && was != recOn {
		return
	}
	me.close(0)
	them.close(0)
	if dir != "" {
		if _, err := os.Stat(filepath.Join(dir, recMarker)); err == nil { // Orbit's folder: never anything else
			if err := os.RemoveAll(dir); err != nil {
				logf("voice: couldn't delete the skipped recording: %v", err)
			}
		}
	}
	r.mu.Lock()
	r.t.All = false
	r.wait.Keep, r.wait.Skipped = false, nil // nothing of it is kept
	r.mu.Unlock()
	v.s.HideCard(recCardID)
	v.s.HideCard(recWinCardID)
	v.s.HideCard(recPickCardID)
	v.askDone(r, askSound)
	v.s.pushTimerPill()
	if was == recOn {
		logf("voice: recording skipped: what was recorded is deleted")
	}
	v.meetCard("Not recording this meeting", "")
}

// recFail stops recording after a write failed; what was written stays. m.mu held.
func (m *meetRec) fail(err error) {
	if m.state != recOn {
		return
	}
	m.state, m.why = recFailed, err.Error()
	logf("voice: recording stopped: %v", err)
}

// recFinish finishes r's recording when the meeting stopped (end: its clock then; lines: the whole transcript): both
// audio files as long as the meeting, transcript.md, then the notes (voice_notes.go), after reading what the reader
// skipped (voice_catchup.go). Off the caller's goroutine for the notes. It returns how many skipped stretches are
// read after (-1: none are, the switch is off or nothing was recorded).
func (v *voiceState) recFinish(r *meetRun, end int, lines []voice.Line) int {
	m := r.rec
	if m == nil {
		return -1
	}
	m.stopShots()
	v.s.HideCard(recCardID)
	v.s.HideCard(recWinCardID)
	m.mu.Lock()
	was := m.state
	if was == recAsking {
		m.state = recSkipped
	}
	if was != recOn && was != recFailed {
		m.mu.Unlock()
		return -1
	}
	m.state = recEnded
	var errs []string
	n := end - m.from - m.skip // both as long as the meeting less its pauses, or as the longer one (its clock ran ahead)
	for _, t := range []*wavTrack{m.me, m.them} {
		if t != nil {
			n = max(n, t.n)
		}
	}
	for _, t := range []*wavTrack{m.me, m.them} {
		if err := t.close(n); err != nil {
			errs = append(errs, err.Error())
		}
	}
	m.me, m.them = nil, nil
	rec := recDone{dir: m.dir, note: m.note, at: m.at, start: r.start, call: r.call, from: m.from, shots: m.shots.files(), why: m.why,
		shotsWhy: m.shots.why, gaps: slices.Clone(m.gaps), kind: m.kind, routine: m.routine, name: m.title}
	skipped := slices.Clone(m.skipped)
	m.mu.Unlock()
	if len(errs) > 0 {
		logf("voice: recording: %s", strings.Join(errs, "; "))
	}
	// before the notes, which use it (meet_context.go)
	v.meetCtxKeep(rec, end)
	if r.lean { // only the sound: read and written up once Orbit power saver is off (orbitsaver.go)
		logf("voice: meeting recorded while Orbithread power saver is on: %d screenshots, read after the mode ends", len(rec.shots))
		v.s.saverMeetingDone()
		return -1
	}
	for _, l := range lines {
		if l.To > rec.from {
			rec.lines = append(rec.lines, l)
		}
	}
	if err := v.recWriteTranscript(&rec); err != nil {
		logf("voice: couldn't save the transcript: %v", err)
	}
	if len(rec.shots) == 0 && rec.shotsWhy != "" {
		logf("voice: meeting recorded: %d lines, 0 screenshots (%s)", len(rec.lines), rec.shotsWhy)
	} else {
		logf("voice: meeting recorded: %d lines, %d screenshots", len(rec.lines), len(rec.shots))
	}
	left, on := v.catchAfter(r, rec, skipped) // the notes wait for it
	if left > 0 {
		return left
	}
	v.meet.notes.Add(1)
	go func() { defer v.meet.notes.Done(); v.recNotes(rec) }()
	if !on {
		return -1
	}
	return 0
}

// recDone is a finished recording, for transcript.md and the notes.
type recDone struct {
	dir, note string // as meetRec's
	at        time.Time
	start     time.Time // when the meeting started (its row's date and name)
	call      string
	from      int // the meeting's clock when recording started
	lines     []voice.Line
	shots     []recShot
	why       string // recording stopped early: why
	shotsWhy  string // why no screenshot was being taken at the end ("" = they were)
	// shotsUnseen: the notes were written from the transcript alone (Claude took too long with the screenshots)
	shotsUnseen bool
	// shotsAt are the folder whose screenshots' paths Claude was given for the notes, as Orbit and as Claude Code see
	// it (nil: dir): a copy when dir can't be reached from where Claude Code runs (voice_notes_copy.go)
	shotsAt []string
	// the pauses on the meeting's clock (left out of the audio)
	gaps [][2]int
	// PROTOCOL 66: the meeting's kind ("" a meeting, "test"), imported from a file, the routine chosen for it, and the
	// title it was given ("": none, the call's or "Meeting")
	kind     string
	imported bool
	routine  string
	name     string
	phone    string // PROTOCOL 66.7: the phone meeting's id ("": not from a phone)
}

// stamp is a line's time in the audio (since recording started, less the pauses before it), "mm:ss" (or "h:mm:ss").
func (d *recDone) stamp(at int) string {
	s := d.secs(at)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

// secs is a time on the meeting's clock as seconds in the audio (since recording started, less the pauses before it).
func (d *recDone) secs(at int) int {
	p := at - d.from
	for _, g := range d.gaps {
		if at > g[0] {
			p -= min(at, g[1]) - g[0]
		}
	}
	return max(0, p/voice.Rate)
}

// length is how long the recording is, as far as its lines and screenshots go.
func (d *recDone) length() time.Duration {
	end := 0
	for _, l := range d.lines {
		end = max(end, d.secs(l.To))
	}
	for _, s := range d.shots {
		end = max(end, d.secs(s.at))
	}
	return time.Duration(end) * time.Second
}

// transcript is the lines as text: "[mm:ss] Me: …" each.
func (d *recDone) transcript() string {
	var b strings.Builder
	for _, l := range d.lines {
		fmt.Fprintf(&b, "[%s] %s: %s\n", d.stamp(l.From), l.Who, l.Text)
	}
	return b.String()
}

// title is the meeting's name in its notes.
func (d *recDone) title() string {
	t := "Meeting"
	switch {
	case d.name != "":
		t = d.name
	case d.kind == meetKindTest:
		t = "Test session"
	case d.call != "":
		t = d.call + " call"
	}
	return t + ", " + d.at.Format("2 January 2006 15:04")
}

// spoken is how long people spoke in it (the lines' lengths).
func (d *recDone) spoken() time.Duration {
	n := 0
	for _, l := range d.lines {
		n += l.To - l.From
	}
	return time.Duration(n) * time.Second / voice.Rate
}

func (v *voiceState) recWriteTranscript(d *recDone) error {
	var b strings.Builder
	b.WriteString(vault.SetProps("", map[string]any{"meeting": d.at.Format("2006-01-02T15:04"), "tags": []any{"meeting"}}))
	b.WriteString("\n# Transcript: " + d.title() + "\n\n")
	switch {
	case d.phone != "":
		b.WriteString("Written down on this PC by a speech model from a recording made on a phone, so some words may be misheard. Everyone in it is Them.\n\n")
	case d.imported:
		b.WriteString("Written down on this PC by a speech model from an imported recording, so some words may be misheard. Everyone in it is Them.\n\n")
	default:
		b.WriteString("Written down on this PC by a speech model, so some words may be misheard. Me is the microphone, Them the PC's sound.\n\n")
	}
	for _, l := range d.lines {
		fmt.Fprintf(&b, "**[%s] %s:** %s\n\n", d.stamp(l.From), l.Who, l.Text)
	}
	return v.recWriteNote(d, recTranscript, b.String())
}

// recWriteNote writes a Markdown file into the meeting's folder: through the vault when it's there (so it's indexed
// and synced at once), else as a file.
func (v *voiceState) recWriteNote(d *recDone, name, content string) error {
	if d.note != "" {
		if vt, err := v.s.vaultOpen(); err == nil && strings.HasPrefix(filepath.Clean(d.dir), filepath.Clean(vt.Root())) {
			_, err := vt.Write(d.note+"/"+name, content, "")
			return err
		}
	}
	return os.WriteFile(filepath.Join(d.dir, name), []byte(content), 0o600)
}

// ---- the audio --------------------------------------------------------------------------------------------------

// recAudio writes what one source heard (me: the microphone) at the meeting's clock at.
func (m *meetRec) recAudio(me bool, at int, samples []float32) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != recOn || m.held {
		return
	}
	t := m.them
	if me {
		t = m.me
	}
	if err := t.write(at-m.from-m.skip, samples); err != nil { // the pauses left out
		m.fail(err)
	}
}

// flush writes the audio out and makes the files' headers right (the meeting's clock, every recFlushEvery).
func (m *meetRec) flush() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != recOn {
		return
	}
	for _, t := range []*wavTrack{m.me, m.them} {
		if err := t.flush(); err != nil {
			m.fail(err)
			return
		}
	}
}

// wavTrack is one audio file being written: 16 kHz mono PCM16 under a hidden name, renamed when it's closed.
type wavTrack struct {
	f     *os.File
	w     *bufio.Writer
	n     int    // samples written
	final string // its name when done
}

const wavHeader = 44

func newWavTrack(dir, name string) (*wavTrack, error) {
	f, err := os.OpenFile(filepath.Join(dir, "."+name+".part"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	t := &wavTrack{f: f, w: bufio.NewWriterSize(f, 64<<10), final: filepath.Join(dir, name)}
	if _, err := f.Write(wavHead(0)); err != nil {
		f.Close()
		return nil, err
	}
	return t, nil
}

// wavHead is a 16 kHz mono PCM16 WAV header for n samples.
func wavHead(n int) []byte {
	b := make([]byte, wavHeader)
	data := uint32(n * 2)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], 36+data)
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1) // PCM
	binary.LittleEndian.PutUint16(b[22:], 1) // mono
	binary.LittleEndian.PutUint32(b[24:], voice.Rate)
	binary.LittleEndian.PutUint32(b[28:], voice.Rate*2)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], data)
	return b
}

// write puts samples at sample at (from the file's start): what's already written is skipped, a gap is quiet.
func (t *wavTrack) write(at int, samples []float32) error {
	if t == nil || at+len(samples) <= t.n {
		return nil
	}
	if at < t.n {
		samples, at = samples[t.n-at:], t.n
	}
	var b [2]byte
	for ; t.n < at; t.n++ {
		if _, err := t.w.Write(b[:]); err != nil {
			return err
		}
	}
	for _, s := range samples {
		v := int16(math.Round(float64(max(-1, min(1, s))) * 32767))
		binary.LittleEndian.PutUint16(b[:], uint16(v))
		if _, err := t.w.Write(b[:]); err != nil {
			return err
		}
		t.n++
	}
	return nil
}

// flush writes the buffer out and the header's sizes for what's written.
func (t *wavTrack) flush() error {
	if t == nil {
		return nil
	}
	if err := t.w.Flush(); err != nil {
		return err
	}
	_, err := t.f.WriteAt(wavHead(t.n), 0)
	return err
}

// close pads the file with quiet to n samples (both files as long as the meeting: n 0 leaves it as it is), finishes
// it and gives it its name.
func (t *wavTrack) close(n int) error {
	if t == nil {
		return nil
	}
	err := errors.Join(t.write(t.n, make([]float32, max(0, n-t.n))), t.flush(), t.f.Close())
	if err != nil {
		return err
	}
	return os.Rename(t.f.Name(), t.final)
}

// ---- keeping -----------------------------------------------------------------------------------------------------

// recSweep deletes the audio and screenshots of recordings older than voice.meeting.keepDays (their notes and
// transcript stay) and names audio a crash left unfinished. It only looks in folders that exist (it never makes the
// vault), so it costs nothing when nothing was ever recorded, and it goes on after recording is turned off.
func (v *voiceState) recSweep() {
	c := v.s.cfg.Get().Voice.Meeting
	cur := v.recCur()
	for _, base := range v.recBases() {
		recSweepIn(base, cur, c.Keep(), time.Now())
	}
	v.catchResume() // what an earlier Orbit left unread (voice_catchup.go)
}

// recSweepIn sweeps the recordings in base (but not the one in cur, being recorded) at now. The screenshots the notes
// show stay.
func recSweepIn(base, cur string, keep int, now time.Time) {
	list, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, e := range list {
		dir := filepath.Join(base, e.Name())
		if !e.IsDir() || dir == cur || importOf(dir) != nil { // being recorded, or imported (meet_import.go)
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, recMarker))
		if err != nil {
			continue // not Orbit's
		}
		var mark struct {
			Start time.Time `json:"start"`
			Added time.Time `json:"added"` // imported: kept from when it was added, not from when it was recorded
		}
		_ = json.Unmarshal(b, &mark)
		if !mark.Added.IsZero() {
			mark.Start = mark.Added
		}
		for _, name := range []string{recMeFile, recThemFile} { // a crash: the header is at most recFlushEvery behind
			part := filepath.Join(dir, "."+name+".part")
			if _, err := os.Stat(part); err == nil {
				if err := os.Rename(part, filepath.Join(dir, name)); err == nil {
					logf("voice: a recording a crash left unfinished is in %s", e.Name())
				}
			}
		}
		if !recHasSound(dir) { // what an unfinished Read again read is no use without the sound (voice_catch_keep.go)
			if _, err := os.Stat(filepath.Join(dir, catchKeptFile)); err == nil {
				catchKeepDrop(dir)
			}
		}
		if keep < 0 || mark.Start.IsZero() || now.Sub(mark.Start) < time.Duration(keep)*24*time.Hour {
			continue
		}
		gone, shown := 0, recShownShots(dir)
		for _, is := range issuesRead(dir) { // a test session's issue screenshots: its hand-off's brief points at them
			for _, n := range is.Shots {
				if shown == nil {
					shown = map[string]bool{}
				}
				shown[filepath.Base(filepath.FromSlash(n))] = true
			}
		}
		for _, name := range append([]string{recMeFile, recThemFile, recShotsDir, catchKeptFile, testScreenFile}, importSources(dir)...) {
			p := filepath.Join(dir, name)
			if name == recShotsDir && len(shown) > 0 {
				gone += recSweepShots(p, shown)
				continue
			}
			if _, err := os.Stat(p); err == nil {
				if os.RemoveAll(p) == nil {
					gone++
				}
			}
		}
		if gone > 0 {
			logf("voice: deleted the audio and screenshots of a meeting recorded %s", mark.Start.Format("2006-01-02"))
		}
	}
}

// recSweepLoop sweeps a minute after Orbit starts, then every recSweepEvery.
func (v *voiceState) recSweepLoop(stop <-chan struct{}) {
	notesCopyClean() // copies a stop halfway through a meeting's notes left (voice_notes_copy.go)
	first := time.NewTimer(recSweepFirst)
	defer first.Stop()
	select {
	case <-stop:
		return
	case <-first.C:
	}
	t := time.NewTicker(recSweepEvery)
	defer t.Stop()
	v.recMoveOld() // the folders earlier builds made, to the new layout (voice_rows.go)
	for {
		v.recSweep()
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}

// recConfigOK checks a PUT's recording settings.
func recConfigOK(consent, instructions *string, keep *int) error {
	switch {
	case consent != nil && utf8.RuneCountInString(*consent) > config.MaxMeetConsent:
		return errors.New("the consent message is too long")
	case instructions != nil && utf8.RuneCountInString(*instructions) > config.MaxMeetInstruct:
		return fmt.Errorf("the instructions are too long (at most %d characters)", config.MaxMeetInstruct)
	case keep != nil && *keep != 0 && !slices.Contains(config.MeetKeepDays, *keep):
		return errors.New("keep recordings for 7, 30 or 90 days, or always (-1)")
	}
	return nil
}
