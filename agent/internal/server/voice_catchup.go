// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// Reading what a recorded meeting's reader skipped, after it (PROTOCOL 49.9, config voice.meeting.catchOff unset, the
// default). A slow speech model falls behind the meeting, and what waits for it longer than voice's meetBehind is
// dropped (voice.Backlog). In a recorded meeting each dropped stretch's place (who, from, to on the meeting's clock;
// never its sound) is kept, and written into the recording's marker as it happens, so it survives a crash or a new
// Orbit. When the meeting ends, transcript.md is written as before, then a pass reads each place from the saved WAV
// files with the meeting's own speech model and puts its line into the transcript where it belongs in time, by the
// same rules as live (no words: no line; a Me line that is the PC's sound heard by the microphone is left out);
// transcript.md is written again and only then are the notes written (voice_notes.go). The stretches still waiting
// when the meeting ends are read the same way.
//
// The pass never hurries anything else (voice_catch_side.go): it reads with the instance already loaded (no second
// copy), at below-normal priority, a reading only when no meeting is on, Dictation isn't busy and no command,
// Dictation or meeting reading runs or waits for the processor (heavyGate.enterBack). Passes start side by side, each
// from the moment its meeting ends or Read again is pressed, with its own card, progress and Stop: one never stops
// another. Their readings share catchSlots readers (one unless set: more is slower), handed out in turn
// (voice_catch_clock.go): a pass after a meeting before a Read again, within a kind the one started first, and a pass
// keeps the reader until its stretches are all taken, so one meeting is finished before the next is started. A
// Whisper can read several of one meeting's stretches at once; each line goes into the transcript in the places'
// order whatever order they were read in. The pass after a meeting ends after catchMost of wall clock at most (the
// notes wait for it); Read again after catchMostAgain of its own reading time (waiting for its turn, a meeting or a
// dictation spends none of it). Then, or on Write notes now / Stop, or when it can't go on (the model is gone, a file
// can't be read), it ends and the notes are written from what was read. After a restart the sweep resumes every
// recording whose marker still lists places (voice_record.go).
//
// Read again from the sound does the same for a whole recording whose audio is still there (also one from before
// this was built): the WAV files are cut into stretches as live (voice.Cutter, the light model's detector), read with
// the meeting speech model as set now, and the new transcript replaces transcript.md only when it's complete; then
// the notes are written again (the old ones go to the vault's trash). Stopped before the end, nothing changes, but
// what it read is kept beside the recording (voice_catch_keep.go) and the next Read again with the same model goes
// on from there.
//
// A meeting that isn't recorded keeps nothing: no place, no file, nothing to read after.
//
//	POST /api/voice/meeting/again (local) {id}: read that recording again from its sound → 202
//	POST /api/voice/meeting/now   (local) {id}: stop reading, write the notes from what is read → 200

const (
	catchCardID   = "voice-catchup" // the quiet card with the progress and Write notes now
	catchStatusID = "catchup"
	catchDoneFor  = 10 * time.Second // the island's "54 skipped parts read" line
	catchKeepDone = 10 * time.Minute // … and Settings'
	catchChunk    = voice.Rate       // the WAV files are cut a second at a time
)

// The pass's timings (variables for tests). See voice_catch_clock.go.
var (
	// catchMost is the most a meeting's notes wait for the pass after it, on the wall clock, whatever it waits for:
	// a notes card that never comes is worse than notes with a gap.
	catchMost = time.Hour
	// catchMostAgain is the most reading time a Read again spends (waiting spends none): 24 hours. Whisper large-v3
	// on a 24-thread PC reads about 3.7 stretches of about 5 s a minute, 3.2 times the sound; a three-hour meeting
	// talked through (about 2,100 stretches) takes it about 9.5 hours, a PC two and a half times slower 24. What it
	// read stays (voice_catch_keep.go), so a pass that runs into it goes on from there the next time.
	catchMostAgain = 24 * time.Hour
	catchPoll      = 500 * time.Millisecond // how often a waiting reading looks whether a meeting or Dictation started or ended
)

// catchState is the passes' part of voiceState (meetState.catch).
type catchState struct {
	mu     sync.Mutex
	jobs   []*catchJob   // waiting, reading, and those done in the last catchKeepDone
	cards  int           // the passes' island cards so far (catchCard)
	seq    int           // the passes started so far (catchJob.seq)
	turned chan struct{} // closed (and replaced) when a reader may be free for another pass (catchClaim)
	claude claudeTurns   // the notes' Claude Code runs at once (voice_catch_side.go)
}

// catchJob is one pass.
type catchJob struct {
	dir    string
	again  bool // Read again from the sound
	resume bool // what an earlier Orbit left (its lines are read back from transcript.md)
	model  string
	from   int      // the meeting's clock when recording started (0 for Read again: its places are in the audio)
	gaps   [][2]int // the pauses on that clock
	places []voice.Place
	t      voice.Transcript // the lines so far: the skipped ones go in among them
	d      recDone          // for transcript.md and the notes
	had    bool             // Read again: there was a transcript.md (kept unless the new one is complete)
	// the model when the meeting lent its own (nil: opened when the pass starts)
	eng   voice.Transcriber
	side  bool // eng reads side by side (voice.Engine.SideBySide)
	close func()
	card  string // its island card's ID (catchCard)

	ctx    context.Context
	cancel context.CancelCauseFunc // nil: Stop / Write notes now; errCatchTime, errCatchWall: its bound
	until  time.Time               // the pass after a meeting: when the notes stop waiting for it
	seq    int                     // its place among the passes started (catchBefore)
	keep   *catchKeep              // Read again: what it reads is kept (voice_catch_keep.go)

	// the readers and the clock (catchState.mu; voice_catch_clock.go)
	ready   bool          // its places are known and its readers start (before: the model loads, the speech is found)
	todo    []int         // the places still to read, in order
	next    int           // … the next one to take
	on      int           // its readers running
	claimed int           // its places taken and not read yet (waiting at the gate, or being read)
	allow   time.Duration // the reading time it may spend (0: none, its bound is the wall clock)
	spent   time.Duration // the reading time spent, apart from …
	busy    int           // … its work going on now: readings, the model loading, finding the speech
	since   time.Time     // when busy last went from 0
	timer   *time.Timer   // ends it when allow is spent
	prep    time.Duration // the reading time spent before its first reading (the speed is told without it)

	// progress (catchState.mu)
	loading  bool // the speech model is loading for it
	cutting  bool // Read again: finding the speech in the files
	reading  int  // its stretches being read now
	kept     int  // places read by an earlier Read again it goes on from (voice_catch_keep.go)
	done     int  // places read (in any order)
	empty    int  // read, but no line: no words, or said to Orbit
	echoes   int  // read, but the PC's sound heard by the microphone
	missing  int  // not in the files (before recording started, in a pause, past their end)
	stopped  bool
	ended    time.Time
	result   string
	complete bool
}

// ---- the marker ---------------------------------------------------------------------------------------------------

// catchMark is a recording's marker (.orbit-meeting) with what the pass needs: numbers only, never sound or words.
type catchMark struct {
	Start   string        `json:"start"` // RFC 3339 (recMark reads it)
	Call    string        `json:"call"`
	Model   string        `json:"model,omitempty"` // the speech model reading the meeting
	From    int           `json:"from"`            // the meeting's clock when recording started, in 16 kHz samples
	Gaps    [][2]int      `json:"gaps,omitempty"`  // the pauses on that clock (left out of the audio)
	Skipped []voice.Place `json:"skipped,omitempty"`
	// what kind of meeting it is (PROTOCOL 66): "" or "meeting", or "test" (a test session); imported from a file;
	// the routine it was started or imported for ("": any that matches); the title it was given ("": none)
	Kind     string `json:"kind,omitempty"`
	Imported bool   `json:"imported,omitempty"`
	Routine  string `json:"routine,omitempty"`
	Title    string `json:"title,omitempty"`
	Added    string `json:"added,omitempty"` // imported: when (RFC 3339; the sweep keeps its sound from then)
	// PROTOCOL 66.7: recorded on a phone ("phone"), the phone meeting's id (its record, meet_phone.go) and the phone's
	// name ("from" is taken: the meeting's clock)
	Source string `json:"source,omitempty"`
	Phone  string `json:"phone,omitempty"`
	Device string `json:"device,omitempty"`
}

// catchMarkOf reads dir's marker (false: there's none).
func catchMarkOf(dir string) (catchMark, bool) {
	var m catchMark
	b, err := os.ReadFile(filepath.Join(dir, recMarker))
	if err != nil {
		return m, false
	}
	_ = json.Unmarshal(b, &m)
	return m, true
}

// markWrite writes dir's marker: a hidden file put in place, its time kept at when recording started (at), which is
// what a meeting read back from its folder times its screenshots by (recLoad).
func markWrite(dir string, mk catchMark, at time.Time) error {
	defer meetCacheForget(dir)
	b, err := json.Marshal(mk)
	if err != nil {
		return err
	}
	p := filepath.Join(dir, recMarker)
	tmp := p + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		if err = os.Rename(tmp, p); err != nil {
			os.Remove(tmp)
			err = os.WriteFile(p, b, 0o600)
		}
		if err != nil {
			return err
		}
	} else if err := os.WriteFile(p, b, 0o600); err != nil {
		return err
	}
	if !at.IsZero() {
		_ = os.Chtimes(p, at, at)
	}
	return nil
}

// mark is m's marker now (m.mu held).
func (m *meetRec) mark() catchMark {
	return catchMark{Start: m.start.Format(time.RFC3339), Call: m.call, Model: m.model, From: m.from,
		Gaps: slices.Clone(m.gaps), Skipped: slices.Clone(m.skipped), Kind: m.kind, Routine: m.routine, Title: m.title}
}

// keepSkipped keeps the places the backlog dropped and writes them into the marker soon (off the caller's goroutine): only
// while recording, and only those after recording started.
func (m *meetRec) keepSkipped(places []voice.Place) {
	if m == nil || len(places) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state != recOn {
		return
	}
	n := len(m.skipped)
	for _, p := range places {
		if p.To > m.from {
			m.skipped = append(m.skipped, p)
		}
	}
	if len(m.skipped) > n {
		m.markLater()
	}
}

// markLater writes the marker again soon, once for any number of changes (m.mu held).
func (m *meetRec) markLater() {
	m.dirty = true
	if m.marking || m.dir == "" {
		return
	}
	m.marking = true
	go func() {
		for {
			m.mu.Lock()
			if !m.dirty || m.state != recOn {
				m.marking = false
				m.mu.Unlock()
				return
			}
			m.dirty = false
			if err := markWrite(m.dir, m.mark(), m.at); err != nil {
				logf("voice: couldn't write the recording's marker: %v", recErr(err))
			}
			m.mu.Unlock()
		}
	}()
}

// ---- the clock --------------------------------------------------------------------------------------------------

// recAudioPos is where the meeting's clock at is in a recording's audio files: since recording started (from), less
// the pauses (gaps) before it, as recAudio writes it.
func recAudioPos(at, from int, gaps [][2]int) int {
	p := at - from
	for _, g := range gaps {
		if at > g[0] {
			p -= min(at, g[1]) - g[0]
		}
	}
	return p
}

// recMeetPos is the other way: the meeting's clock at audio position p.
func recMeetPos(p, from int, gaps [][2]int) int {
	at := from + p
	for _, g := range gaps {
		if at >= g[0] {
			at += g[1] - g[0]
		}
	}
	return at
}

// recPlaceAudio reads place p from the recording in dir: (nil, nil) when it isn't in the files (before recording
// started, inside a pause, past their end, or the file is gone).
func recPlaceAudio(dir string, p voice.Place, from int, gaps [][2]int) ([]float32, error) {
	a, b := max(p.From, from), p.To
	if b <= a {
		return nil, nil
	}
	pa, pb := recAudioPos(a, from, gaps), recAudioPos(b, from, gaps)
	if pb <= pa {
		return nil, nil
	}
	name := recMeFile
	if p.Who == voice.Them {
		name = recThemFile
	}
	f, err := recOpenWav(dir, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return wavRead(f, pa, pb)
}

// recOpenWav opens a recording's audio file: its name, else the hidden one a crash left (the sweep names it).
func recOpenWav(dir, name string) (*os.File, error) {
	f, err := os.Open(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		f, err = os.Open(filepath.Join(dir, "."+name+".part"))
	}
	return f, err
}

// wavLen is how many samples one of Orbit's WAV files holds, by its size (after a crash its header can be behind).
func wavLen(f *os.File) (int, error) {
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return max(0, int(st.Size()-wavHeader)/2), nil
}

// wavRead reads samples a..b of one of Orbit's WAV files (16 kHz mono PCM16), cut at its end (nil: none there).
func wavRead(f *os.File, a, b int) ([]float32, error) {
	n, err := wavLen(f)
	if err != nil {
		return nil, err
	}
	b = min(b, n)
	if b <= a {
		return nil, nil
	}
	buf := make([]byte, 2*(b-a))
	if _, err := f.ReadAt(buf, int64(wavHeader+2*a)); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	out := make([]float32, b-a)
	for i := range out {
		out[i] = float32(int16(binary.LittleEndian.Uint16(buf[2*i:]))) / 32768
	}
	return out, nil
}

// ---- starting a pass ----------------------------------------------------------------------------------------------

// catchAfter starts the pass for a meeting that just ended (recFinish, m.mu not held): the places the backlog dropped
// and the stretches still waiting, read with the meeting's model, which it keeps loaded; then transcript.md again and
// the notes. False (nothing started): nothing to read, or the switch is off. It returns how many places it reads.
func (v *voiceState) catchAfter(r *meetRun, d recDone, skipped []voice.Place) (int, bool) {
	r.mu.Lock()
	keep := r.wait.Keep
	places := append(slices.Clone(skipped), r.wait.Rest()...)
	t := r.t.Clone()
	r.mu.Unlock()
	if !keep {
		return 0, false
	}
	if len(places) == 0 {
		return 0, true
	}
	slices.SortStableFunc(places, func(a, b voice.Place) int { return cmp.Compare(a.From, b.From) })
	if mk, ok := catchMarkOf(d.dir); ok { // all of them, the ones still waiting too, for a restart
		mk.Skipped = slices.DeleteFunc(slices.Clone(places), func(p voice.Place) bool { return p.To <= d.from })
		if err := markWrite(d.dir, mk, d.at); err != nil {
			logf("voice: couldn't write the recording's marker: %v", recErr(err))
		}
	}
	j := &catchJob{dir: d.dir, model: r.model, from: d.from, gaps: d.gaps, places: places, t: t, d: d}
	j.t.All = true
	if r.far != nil { // read on another device, as the meeting was: opened when the pass starts (catchOpen)
	} else if r.heavy != nil { // the meeting's own instance, one more user: never loaded again
		if eng, rel, why := v.speechOpen(r.model); eng != nil {
			j.eng, j.side, j.close = eng, catchSide(eng), rel
		} else {
			logf("voice: %s", why)
		}
	} else if eng, err := v.acquire(); err == nil {
		j.eng, j.close = eng, v.release
	}
	v.catchStart(j)
	return len(places), true
}

// keepLast: the meeting stopped while s was being read (work). With what's skipped kept, a reading that finished
// goes in and a stretch that wasn't read goes back in the backlog, for the pass.
func (r *meetRun) keepLast(s voice.Stretch, text string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case !r.wait.Keep:
	case err == nil:
		r.t.Add(s.Who, s.From, s.To, text)
	default:
		r.wait.Back(s)
	}
}

// catchOpen loads model id for a pass over the recording in dir that has none (after a restart, Read again): the light
// model, or the one by id shared with whatever uses it already; when meetings (or, for a recording a phone sent,
// phone recordings) are read on another device, the reader that asks it.
func (v *voiceState) catchOpen(dir, id string) (voice.Transcriber, func(), error) {
	kind := config.WorkMeetings
	if phoneMeetDir(dir) {
		kind = config.WorkPhoneMeetings
	}
	if far := v.workPass(id, kind); far != nil {
		return far, far.Close, nil
	}
	if id == "" || id == config.SpeechLight {
		eng, err := v.acquire()
		if err != nil {
			return nil, nil, errors.New("couldn't load the speech model: " + err.Error())
		}
		return eng, v.release, nil
	}
	eng, rel, why := v.speechOpen(id)
	if eng == nil {
		return nil, nil, errors.New(why)
	}
	return eng, rel, nil
}

// catchStart starts j at once, beside any other pass, with its own card: it reads in its turn (catchClaim) and the
// notes follow. The pass after a meeting ends after catchMost on the wall clock at most; Read again after
// catchMostAgain of its own reading time (catchJob.work).
func (v *voiceState) catchStart(j *catchJob) {
	base, wall := catchCtx(j), context.CancelFunc(func() {})
	if !j.again {
		base, wall = context.WithTimeoutCause(base, catchMost, errCatchWall)
		j.until, _ = base.Deadline()
	} else {
		j.allow = catchMostAgain
	}
	ctx, cancel := context.WithCancelCause(base)
	j.ctx, j.cancel = ctx, func(why error) { cancel(why); wall() }
	c := &v.meet.catch
	c.mu.Lock()
	c.jobs = append(slices.DeleteFunc(c.jobs, func(o *catchJob) bool { return o.dir == j.dir }), j)
	c.seq++
	j.seq = c.seq
	j.card = c.card()
	c.mu.Unlock()
	v.catchShow()
	v.meet.notes.Add(1)
	go func() {
		defer v.meet.notes.Done()
		if j.again {
			logf("voice: reading a meeting again from its sound …")
		} else {
			logf("voice: reading %d skipped stretches of the meeting …", len(j.places))
		}
		v.catchRun(j)
		v.catchEnd(j)
	}()
}

// card is the island card's ID for a pass that starts now (c.mu held): catchCardID when no pass running has it, else
// one of its own.
func (c *catchState) card() string {
	if !slices.ContainsFunc(c.jobs, func(j *catchJob) bool { return j.card == catchCardID && j.ended.IsZero() }) {
		return catchCardID
	}
	c.cards++
	return fmt.Sprintf("%s-%d", catchCardID, c.cards)
}

// catchBusy reports whether dir has a pass waiting or reading.
func (v *voiceState) catchBusy(dir string) bool {
	return v.catchJobOf(dir) != nil
}

// catchJobOf is dir's pass while it waits or reads (nil: none).
func (v *voiceState) catchJobOf(dir string) *catchJob {
	c := &v.meet.catch
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, j := range c.jobs {
		if j.dir == dir && j.ended.IsZero() {
			return j
		}
	}
	return nil
}

// catchStop ends dir's pass now (Write notes now): the notes are written from what was read. False: none runs.
func (v *voiceState) catchStop(dir string) bool {
	j := v.catchJobOf(dir)
	if j == nil {
		return false
	}
	v.meet.catch.mu.Lock()
	j.stopped = true
	v.meet.catch.mu.Unlock()
	j.cancel(nil)
	v.meet.catch.mu.Lock()
	v.meet.catch.wakeTurns() // the passes after it go on
	v.meet.catch.mu.Unlock()
	return true
}

// ---- reading ------------------------------------------------------------------------------------------------

// catchRun reads j's places (for Read again, first finds them in the files).
func (v *voiceState) catchRun(j *catchJob) {
	defer j.cancel(nil)
	if j.close != nil {
		defer j.close()
	}
	t0 := time.Now()
	err := v.catchRead(j)
	c := &v.meet.catch
	c.mu.Lock()
	j.complete = err == nil && j.ctx.Err() == nil && j.done == len(j.places)
	why := context.Cause(j.ctx)
	read, timedOut := j.done-j.missing, !j.stopped && (errors.Is(why, errCatchTime) || errors.Is(why, errCatchWall))
	spent := j.used()
	res := fmt.Sprintf("%d skipped parts read, %d had no speech", read, j.empty)
	if j.again {
		res = fmt.Sprintf("%d parts read, %d had no speech", read, j.empty)
	}
	if j.echoes > 0 {
		res += fmt.Sprintf(", %d were the PC’s sound", j.echoes)
	}
	if j.missing > 0 {
		res += fmt.Sprintf(", %d weren’t recorded", j.missing)
	}
	left := len(j.places) - j.done
	switch {
	case err != nil:
		res += "; stopped: " + err.Error()
	case timedOut && j.again:
		res += fmt.Sprintf("; %d left after %s of reading", left, catchLen(spent))
	case timedOut:
		res += fmt.Sprintf("; %d left after %s", left, catchLen(time.Since(t0)))
	case j.stopped && left > 0:
		res += fmt.Sprintf("; %d left", left)
	}
	j.result = res
	c.mu.Unlock()
	catchCount(j, read, left)
	how := time.Since(t0).Round(time.Second)
	kept := ""
	if j.keep != nil {
		kept = " (kept for the next Read again)"
	}
	switch {
	case err != nil:
		logf("voice: %d read, %d without speech, %d not in the recording, then stopped: %v", read, j.empty, j.missing, err)
	case timedOut && j.again:
		logf("voice: %d read, %d without speech, %d not in the recording; %d left: its reading time ran out after %s%s", read, j.empty, j.missing, left, catchLen(spent), kept)
	case timedOut:
		logf("voice: %d read, %d without speech, %d not in the recording; %d left: the notes waited %s", read, j.empty, j.missing, left, how)
	case j.stopped && j.again: // Stop
		logf("voice: %d read, %d without speech, %d not in the recording; %d left: stopped%s", read, j.empty, j.missing, left, kept)
	case j.stopped:
		logf("voice: %d read, %d without speech, %d not in the recording; %d left: Write notes now", read, j.empty, j.missing, left)
	default:
		logf("voice: %d read, %d without speech, in %s", read, j.empty, catchLen(how))
	}
}

// catchLen is a duration as the log says it: "3m10s".
func catchLen(d time.Duration) string { return d.Round(time.Second).String() }

// catchRead reads the places into j.t, several side by side when the model can (catchReaders), in j's turn
// (catchClaim), each line put in in the places' order; nil when it ran to the end or was stopped (Write notes now,
// Stop, its bound), else why it couldn't go on. Read again goes on from what an earlier one kept (catchKeepLoad).
func (v *voiceState) catchRead(j *catchJob) error {
	c := &v.meet.catch
	if j.eng == nil {
		c.mu.Lock()
		j.loading = true
		j.work(1)
		c.mu.Unlock()
		v.catchShow()
		eng, rel, err := v.catchOpen(j.dir, j.model)
		c.mu.Lock()
		j.loading = false
		j.work(-1)
		if err == nil { // under c.mu: the other passes' turns look at it (catchState.turn)
			j.eng, j.side, j.close = eng, catchSide(eng), rel
		}
		c.mu.Unlock()
		if err != nil {
			return err
		}
		defer func() { rel(); j.close = nil }()
	}
	n := 0
	type reading struct {
		text      string
		gone, got bool
	}
	var got []reading
	if j.again {
		places, read, ok := catchKeepLoad(j.dir, j.model)
		if !ok {
			if err := v.catchCut(j); err != nil {
				return err
			}
			if j.ctx.Err() == nil {
				var err error
				if j.keep, err = catchKeepStart(j.dir, j.model, j.places); err != nil {
					logf("voice: couldn't keep what Read again reads: %v", recErr(err))
				}
			}
		} else {
			var err error
			if j.keep, err = catchKeepOpen(j.dir); err != nil {
				logf("voice: couldn't keep what Read again reads: %v", recErr(err))
			}
			c.mu.Lock()
			j.places = places
			got = make([]reading, len(places))
			for i, r := range read {
				got[i] = reading{text: r.Text, gone: r.Gone, got: true}
			}
			j.kept, j.done = len(read), len(read)
			c.mu.Unlock()
			logf("voice: going on with a Read again: %d of %d read before", len(read), len(places))
		}
		if j.keep != nil {
			defer j.keep.close()
		}
	}
	readers := v.catchReaders(j) // outside c.mu: it reads the config
	c.mu.Lock()
	n = len(j.places)
	if got == nil {
		got = make([]reading, n)
	}
	j.todo = j.todo[:0]
	for i := range n {
		if !got[i].got {
			j.todo = append(j.todo, i)
		}
	}
	j.prep = j.used()
	j.on, j.ready = readers, true // at once: no other pass takes a reader it is about to use
	c.wakeTurns()
	kept := 0            // the next place to put in (c.mu)
	put := func(i int) { // c.mu held
		p, r := j.places[i], got[i]
		var added bool
		echoes := j.t.Echoes
		if !r.gone && !(j.resume && catchHas(&j.t, p, r.text)) {
			added = j.t.Add(p.Who, p.From, p.To, r.text)
		}
		switch {
		case r.gone:
			j.missing++
		case added:
		case j.t.Echoes > echoes:
			j.echoes++
		default:
			j.empty++
		}
	}
	flush := func() { // the lines in the places' order, as far as they are read (c.mu held)
		for kept < n && got[kept].got {
			put(kept)
			kept++
		}
	}
	flush() // what an earlier Read again read
	c.mu.Unlock()
	ctx, stop := context.WithCancel(j.ctx)
	defer stop()
	var failed error
	var wg sync.WaitGroup
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				c.mu.Lock()
				j.on--
				c.wakeTurns()
				c.mu.Unlock()
			}()
			for {
				i, ok := v.catchClaim(ctx, j)
				if !ok {
					return
				}
				text, gone, err := v.catchOne(ctx, j, j.places[i])
				if err == nil && j.keep != nil { // kept even when it was stopped meanwhile
					j.keep.add(i, text, gone)
				}
				c.mu.Lock()
				j.claimed--
				c.wakeTurns()
				if ctx.Err() != nil { // stopped meanwhile: as if it hadn't been read
					c.mu.Unlock()
					return
				}
				if err != nil {
					failed = cmp.Or(failed, err)
					c.mu.Unlock()
					stop()
					return
				}
				got[i] = reading{text: text, gone: gone, got: true}
				j.done++
				flush()
				c.mu.Unlock()
				v.catchShow()
			}
		}()
	}
	wg.Wait()
	c.mu.Lock()
	for i := kept; i < n; i++ { // stopped with gaps: what was read goes in all the same
		if got[i].got {
			put(i)
		}
	}
	c.mu.Unlock()
	return failed
}

// catchOne reads place p of j's recording: its text, or gone when it isn't in the files. Its time counts against j's
// allowance (catchJob.work) only while the model reads it, never while it waits at the gate.
func (v *voiceState) catchOne(ctx context.Context, j *catchJob, p voice.Place) (text string, gone bool, err error) {
	defer func() { // a reader that breaks ends this pass, not Orbit nor the other passes
		if r := recover(); r != nil {
			err = fmt.Errorf("couldn't read with the speech model: %v", r)
		}
	}()
	samples, err := recPlaceAudio(j.dir, p, j.from, j.gaps)
	if err != nil {
		return "", false, errors.New("couldn't read the recording: " + recErr(err).Error())
	}
	if samples == nil {
		return "", true, nil
	}
	far, away := j.eng.(*workReader) // on another device: nothing here has to wait or make room
	if !away {
		if v.catchLive() { // its card says what it waits for
			v.catchShow()
		}
		if err := v.heavy.gate.enterBack(ctx, j.eng, !j.side, v.catchLive, v.catchSlots); err != nil {
			return "", false, err
		}
		defer v.heavy.gate.leaveBack(j.eng)
	}
	c := &v.meet.catch
	c.mu.Lock()
	j.reading++
	j.work(1)
	c.mu.Unlock()
	v.catchShow()
	defer func() {
		c.mu.Lock()
		j.reading--
		j.work(-1)
		c.mu.Unlock()
	}()
	if away {
		text, err = far.read(ctx, samples, "")
	} else {
		catchLow(func() { text, err = speechCtx(ctx, j.eng).Transcribe(samples) }) // counted (usage.go)
	}
	if err != nil {
		return "", false, errors.New("couldn't read with the speech model: " + err.Error())
	}
	return text, false, nil
}

// catchHas: after a restart, the line p would give may be in transcript.md already (written just before the marker
// was): the same words from the same source within two seconds.
func catchHas(t *voice.Transcript, p voice.Place, text string) bool {
	text = strings.Join(strings.Fields(text), " ")
	return slices.ContainsFunc(t.Lines(), func(l voice.Line) bool {
		return l.Who == p.Who && l.Text == text && max(l.From-p.From, p.From-l.From) <= 2*voice.Rate
	})
}

// dictBusy: Dictation is listening, or has texts waiting to be read.
func (v *voiceState) dictBusy() bool {
	v.dict.mu.Lock()
	defer v.dict.mu.Unlock()
	return v.dict.run != nil && !v.dict.run.ended.Load() || len(v.dict.q) > 0
}

// ---- the end: transcript.md, the marker, the notes -----------------------------------------------------------

// catchEnd writes what the pass read and then the notes.
func (v *voiceState) catchEnd(j *catchJob) {
	c := &v.meet.catch
	c.mu.Lock()
	j.ended = time.Now()
	res, complete := j.result, j.complete
	c.wakeTurns() // the passes after it go on
	c.mu.Unlock()
	v.s.HideCard(j.card)
	v.catchShow()
	d := j.d
	switch {
	case !j.again:
		d.lines = nil
		for _, l := range j.t.Lines() {
			if l.To > d.from {
				d.lines = append(d.lines, l)
			}
		}
	case complete || !j.had:
		d.lines = j.t.Lines()
	default: // Read again stopped or failed: everything stays as it was, and what it read is kept for the next one
		if d.phone == "" {
			v.notesShowLine("The transcript is as it was", res)
		}
		v.catchMarkDone(j)
		return
	}
	if err := v.recWriteTranscript(&d); err != nil {
		logf("voice: couldn't save the transcript: %v", recErr(err))
	} else if j.again && complete {
		catchKeepDrop(j.dir) // in the transcript now
	}
	v.catchMarkDone(j)
	title := "Read what was skipped"
	if j.again {
		title = "Read again from the sound"
	}
	if d.phone == "" { // from a phone: quiet here (meet_phone.go)
		v.notesShowLine(title, res)
	}
	switch {
	case j.again && recNotesPath(d.dir) != "":
		if d.spoken() < notesMinSpeech || !v.claudeOn() {
			return // the old notes stay: there would be none instead
		}
		if err := v.notesDrop(d.dir); err != nil {
			logf("voice: couldn't put the meeting's old notes away, so they stay: %v", recErr(err))
			return
		}
		v.notesRun(d)
	case j.resume && recNotesPath(d.dir) != "":
	default:
		v.recNotes(d)
	}
}

// catchMarkDone takes the places out of the marker: read, or given up on (the notes are written from what there is).
func (v *voiceState) catchMarkDone(j *catchJob) {
	mk, ok := catchMarkOf(j.dir)
	if !ok || len(mk.Skipped) == 0 {
		return
	}
	mk.Skipped = nil
	at := j.d.at
	if st, err := os.Stat(filepath.Join(j.dir, recMarker)); err == nil {
		at = st.ModTime()
	}
	if err := markWrite(j.dir, mk, at); err != nil {
		logf("voice: couldn't write the recording's marker: %v", recErr(err))
	}
}

// notesDrop puts the old notes of the recording in dir away before new ones are written: the row beside it (or
// notes.md in it) to the vault's trash, or deleted outside the vault.
func (v *voiceState) notesDrop(dir string) error {
	p := recNotesPath(dir)
	if p == "" {
		return nil
	}
	if vt, rel := v.recInVault(p); vt != nil {
		return vt.Delete(rel)
	}
	return os.Remove(p)
}

// notesShowLine shows what the pass did on the notes' card, a moment (the notes' own card follows).
func (v *voiceState) notesShowLine(title, line string) {
	v.s.ShowCard(platform.IslandCard{ID: notesCardID, Kind: "info", Icon: "check", Title: title, Text: line,
		Until: time.Now().Add(catchDoneFor)}, nil)
}

// ---- Read again from the sound --------------------------------------------------------------------------------

// errNoSound: a recording's audio was swept (or never written).
var errNoSound = errors.New("Its sound isn't there any more")

// catchAgain reads the recording in dir again from its sound (one with audio, not being recorded, no pass running).
func (v *voiceState) catchAgain(dir string) error {
	switch {
	case v.catchBusy(dir):
		return errors.New("It is being read already")
	case dir == v.recCur():
		return errors.New("It is being recorded")
	}
	mk, ok := catchMarkOf(dir)
	if !ok {
		return errors.New("not a recording of Orbithread's")
	}
	secs := 0
	for _, name := range []string{recMeFile, recThemFile} {
		if f, err := recOpenWav(dir, name); err == nil {
			n, _ := wavLen(f)
			f.Close()
			secs = max(secs, n/voice.Rate)
		}
	}
	if secs == 0 {
		return errNoSound
	}
	j := &catchJob{dir: dir, again: true, model: v.s.cfg.Get().Voice.MeetSpeech(), t: voice.Transcript{All: true}}
	j.d, j.had = v.catchDone(dir, mk)
	v.catchStart(j)
	return nil
}

// catchDone is the recording in dir for transcript.md and the notes, from its folder (recLoad), with the audio's
// clock (Read again's lines are on it); had: it has a transcript.
func (v *voiceState) catchDone(dir string, mk catchMark) (recDone, bool) {
	d, err := v.recLoad(dir)
	_, terr := os.Stat(filepath.Join(dir, recTranscript))
	if err != nil {
		d = recDone{dir: dir, call: mk.Call}
		d.kindOf(mk) // PROTOCOL 66
		d.start, _ = time.Parse(time.RFC3339, mk.Start)
		d.start = d.start.Local()
		d.at = d.start
		if st, err := os.Stat(filepath.Join(dir, recMarker)); err == nil {
			d.at = st.ModTime()
		}
		if d.start.IsZero() {
			d.start = d.at
		}
		if _, rel := v.recInVault(dir); rel != "" {
			d.note = rel
		}
	}
	d.lines, d.from, d.gaps = nil, 0, nil
	return d, terr == nil
}

// catchCut finds the speech in the recording's two files as a meeting does live (voice.Cutter with the light model's
// detector), as places on the audio's clock, in order.
func (v *voiceState) catchCut(j *catchJob) error {
	v.meet.catch.mu.Lock()
	j.cutting = true
	j.work(1) // its own work: it counts against its allowance
	v.meet.catch.mu.Unlock()
	v.catchShow()
	defer func() {
		v.meet.catch.mu.Lock()
		j.cutting = false
		j.work(-1)
		v.meet.catch.mu.Unlock()
	}()
	eng, err := v.acquire()
	if err != nil {
		return errors.New("couldn't load the speech model: " + err.Error())
	}
	defer v.release()
	catchLow(func() { err = v.catchCutIn(j, eng) })
	return err
}

// catchCutIn is catchCut's work with the light model eng (below normal priority: catchLow).
func (v *voiceState) catchCutIn(j *catchJob, eng voiceEngine) error {
	var places []voice.Place
	for _, src := range []struct{ who, name string }{{voice.Me, recMeFile}, {voice.Them, recThemFile}} {
		f, err := recOpenWav(j.dir, src.name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return errors.New("couldn't read the recording: " + recErr(err).Error())
		}
		vad, err := eng.Detector()
		if err != nil {
			f.Close()
			return err
		}
		cut := &voice.Cutter{VAD: vad, Who: src.who, Out: func(s voice.Stretch) {
			places = append(places, voice.Place{Who: s.Who, From: s.From, To: s.To})
		}}
		n, _ := wavLen(f)
		for at := 0; at < n && err == nil; at += catchChunk {
			if j.ctx.Err() != nil {
				break
			}
			var s []float32
			if s, err = wavRead(f, at, at+catchChunk); err == nil {
				cut.Feed(s, false)
			}
		}
		if err == nil {
			cut.Feed(make([]float32, catchChunk), false) // the quiet that ends a stretch still going on at the end
		}
		vad.Close()
		f.Close()
		if err != nil {
			return errors.New("couldn't read the recording: " + recErr(err).Error())
		}
		if j.ctx.Err() != nil {
			return nil
		}
	}
	slices.SortStableFunc(places, func(a, b voice.Place) int { return cmp.Compare(a.From, b.From) })
	v.meet.catch.mu.Lock()
	j.places = places
	v.meet.catch.mu.Unlock()
	return nil
}

// ---- after a restart --------------------------------------------------------------------------------------------

// catchResume resumes the passes an earlier Orbit left: Orbit's recordings (not the one being recorded) whose marker
// still lists places. With a transcript.md the places are read into it; without one (Orbit stopped during the
// meeting, so its live lines are gone) the whole recording is read again. Then the notes, unless it has some.
func (v *voiceState) catchResume() {
	cur := v.recCur()
	for _, base := range v.recBases() {
		list, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range list {
			dir := filepath.Join(base, e.Name())
			if !e.IsDir() || dir == cur || v.catchBusy(dir) {
				continue
			}
			mk, ok := catchMarkOf(dir)
			if !ok || len(mk.Skipped) == 0 {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, recTranscript)); err != nil {
				logf("voice: a recording an earlier Orbithread left has no transcript: reading it again from its sound")
				if err := v.catchAgain(dir); err != nil {
					logf("voice: couldn't read it again: %v", err)
				}
				continue
			}
			v.catchResumeOne(dir, mk)
		}
	}
}

// catchResumeOne resumes the pass of the recording in dir: transcript.md's lines put back on the meeting's clock.
func (v *voiceState) catchResumeOne(dir string, mk catchMark) {
	d, err := v.recLoad(dir)
	if err != nil {
		logf("voice: couldn't resume reading a meeting: %v", err)
		return
	}
	d.from, d.gaps = mk.From, mk.Gaps
	j := &catchJob{dir: dir, resume: true, model: mk.Model, from: mk.From, gaps: mk.Gaps,
		places: slices.Clone(mk.Skipped), t: voice.Transcript{All: true}}
	for _, l := range d.lines {
		j.t.Add(l.Who, recMeetPos(l.From, mk.From, mk.Gaps), recMeetPos(l.To, mk.From, mk.Gaps), l.Text)
	}
	for i := range d.shots {
		d.shots[i].at += mk.From // since recording started: on the meeting's clock
	}
	d.lines = nil
	j.d = d
	slices.SortStableFunc(j.places, func(a, b voice.Place) int { return cmp.Compare(a.From, b.From) })
	v.catchStart(j)
}

// ---- on the island and in Settings -------------------------------------------------------------------------------

// catchLiveNow is what live goes first now: a meeting on, Dictation busy (catchLive).
type catchLiveNow struct{ meet, dict bool }

func (l catchLiveNow) on() bool { return l.meet || l.dict }

// catchLives is what live goes first now.
func (v *voiceState) catchLives() catchLiveNow {
	return catchLiveNow{meet: v.meetOn(), dict: v.dictBusy()}
}

// words say how pass j goes: "Reading what was skipped, 12 of 56", with the time left while it reads once its own
// speed tells it; or what it waits for: "Reading again: waiting for ‘2026-12-09 10-00 Teams call’ to be read first",
// "…: waiting for the meeting to end" (c.mu held).
func (c *catchState) words(j *catchJob, live catchLiveNow) string {
	what := "Reading what was skipped"
	if j.again {
		what = "Reading again"
	}
	switch {
	case j.loading:
		return what + ": loading the speech model"
	case j.cutting:
		return what + ": finding the speech"
	case !j.waiting(live.on()):
		return fmt.Sprintf("%s, %d of %d%s", what, j.done, len(j.places), catchLeftWords(j.left()))
	case live.meet:
		return what + ": waiting for the meeting to end"
	case live.dict:
		return what + ": waiting for the dictation to end"
	}
	if a := c.ahead(j); a != nil {
		return what + ": waiting for ‘" + filepath.Base(a.dir) + "’ to be read first"
	}
	return what + ": waiting its turn"
}

// waiting: none of its stretches is being read now, though some are left: it waits for its turn, or (live) for a
// meeting or Dictation (c.mu held).
func (j *catchJob) waiting(live bool) bool {
	return !j.cutting && !j.loading && j.reading == 0 && (j.claimed == 0 || live) && j.done < len(j.places) && j.ended.IsZero()
}

// left is about how long j still reads, from its own speed in this run (its reading time, not the time it waited):
// only while it reads (0: it isn't, or it can't be told yet; c.mu held).
func (j *catchJob) left() time.Duration {
	n := j.done - j.kept
	if j.reading == 0 && j.claimed == 0 || n < catchLeftAfter {
		return 0
	}
	took := j.used() - j.prep
	if took < catchLeftFor {
		return 0
	}
	return time.Duration(float64(took) / float64(n) * float64(len(j.places)-j.done))
}

// The time left is told after catchLeftAfter stretches and catchLeftFor of reading.
const (
	catchLeftAfter = 3
	catchLeftFor   = 20 * time.Second
)

// catchLeftWords is ", about 8 min left" (", under a minute left"; "" when it can't be told).
func catchLeftWords(d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d < time.Minute:
		return ", under a minute left"
	}
	return fmt.Sprintf(", about %d min left", int((d+30*time.Second)/time.Minute))
}

// catchNow are the passes waiting or reading, in the order they started, and the words for them all on one line:
// the one's own, or "Reading 2 meetings, 310 of 600, about 8 min left" (the time only when each one tells its own:
// they read at once).
func (v *voiceState) catchNow() ([]*catchJob, []string, string) {
	live := v.catchLives()
	c := &v.meet.catch
	c.mu.Lock()
	defer c.mu.Unlock()
	var on []*catchJob
	var words []string
	done, total, left, told := 0, 0, time.Duration(0), true
	for _, j := range c.jobs {
		if j.ended.IsZero() {
			on = append(on, j)
			words = append(words, c.words(j, live))
			l := j.left()
			done, total, left, told = done+j.done, total+len(j.places), max(left, l), told && l > 0
		}
	}
	switch len(on) {
	case 0:
		return nil, nil, ""
	case 1:
		return on, words, words[0]
	}
	if !told {
		left = 0
	}
	return on, words, fmt.Sprintf("Reading %d meetings, %d of %d%s", len(on), done, total, catchLeftWords(left))
}

// catchStatus is the passes' sign in the status pill, one for them all (island_status.go; nil: none runs): a click
// opens the first one's card.
func (v *voiceState) catchStatus() *platform.IslandStatus {
	on, _, all := v.catchNow()
	if len(on) == 0 {
		return nil
	}
	return &platform.IslandStatus{ID: catchStatusID, Icon: "list_checks", Accent: "live", Words: all, Card: on[0].card}
}

// catchShow brings the island up to date: each pass's quiet card (its progress, and Write notes now, or Stop for Read
// again) and the status pill.
func (v *voiceState) catchShow() {
	on, words, _ := v.catchNow()
	for i, j := range on {
		text, label := "The notes are written when it’s done.", "Write notes now"
		if j.again {
			text, label = "The transcript is replaced when it’s done.", "Stop"
		}
		v.meet.catch.mu.Lock()
		progress := float64(j.done) / float64(max(1, len(j.places)))
		if j.kept > 0 { // an earlier Read again's part
			text = fmt.Sprintf("Continuing: %d of %d already read. %s", j.kept, len(j.places), text)
		}
		v.meet.catch.mu.Unlock()
		if len(on) > 1 { // which meeting
			text = filepath.Base(j.dir) + ". " + text
		}
		dir := j.dir
		v.s.ShowCard(platform.IslandCard{ID: j.card, Kind: "info", Icon: "list_checks", Title: words[i], Text: text,
			Accent: "live", Quiet: true, Until: j.until, Progress: progress,
			Buttons: []platform.IslandButton{{ID: "now", Label: label, Primary: true}}},
			func(b string) {
				if b == "now" && !v.s.opt.Demo {
					v.catchStop(dir)
				}
			})
	}
	v.s.pushIslandStatus()
}

// catchView is a pass for Settings (GET /api/voice/meeting/notes' reading).
type catchView struct {
	ID      string `json:"id"` // the recording's folder name (now; the notes may rename it after)
	Again   bool   `json:"again"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Kept    int    `json:"kept,omitempty"`   // Read again: of Done, read by an earlier one it goes on from
	Waiting bool   `json:"waiting"`          // none of its stretches is being read now (something else goes first)
	Left    int    `json:"left,omitempty"`   // about how many seconds it still reads (0: not reading, or can't be told yet)
	Words   string `json:"words"`            // "Reading what was skipped, 12 of 56, about 3 min left"
	Ended   bool   `json:"ended"`            // done: Result says what happened
	Result  string `json:"result,omitempty"` // "54 skipped parts read, 2 had no speech"
}

// catchViews are the passes waiting or reading, and those done in the last catchKeepDone.
func (v *voiceState) catchViews() []catchView {
	live := v.catchLives()
	c := &v.meet.catch
	c.mu.Lock()
	defer c.mu.Unlock()
	c.jobs = slices.DeleteFunc(c.jobs, func(j *catchJob) bool { return !j.ended.IsZero() && time.Since(j.ended) > catchKeepDone })
	out := []catchView{}
	for _, j := range c.jobs {
		out = append(out, catchView{ID: filepath.Base(j.dir), Again: j.again, Done: j.done, Total: len(j.places), Kept: j.kept,
			Waiting: j.waiting(live.on()), Left: int(j.left().Seconds()), Words: c.words(j, live), Ended: !j.ended.IsZero(),
			Result: j.result})
	}
	return out
}

// soundView is a recording whose sound is still there, for Read again from the sound.
type soundView struct {
	ID    string    `json:"id"`
	Start time.Time `json:"start"`
	Call  string    `json:"call,omitempty"`
	Notes bool      `json:"notes"` // it has notes (they are written again)
}

// soundList are Orbit's recordings with their audio, newest first (at most notesListMax); not the one being recorded.
func (v *voiceState) soundList() []soundView {
	cur := v.recCur()
	out := []soundView{}
	for _, base := range v.recBases() {
		list, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range list {
			dir := filepath.Join(base, e.Name())
			if !e.IsDir() || dir == cur || !recHasSound(dir) {
				continue
			}
			mark, ok := recMarkOf(dir)
			if !ok {
				continue
			}
			s := soundView{ID: e.Name(), Start: mark.Start, Call: mark.Call, Notes: recNotesPath(dir) != ""}
			if mark.Start.IsZero() {
				if st, err := os.Stat(filepath.Join(dir, recMarker)); err == nil {
					s.Start = st.ModTime()
				}
			}
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b soundView) int { return b.Start.Compare(a.Start) })
	return out[:min(len(out), notesListMax)]
}

// recHasSound: the recording in dir still has an audio file.
func recHasSound(dir string) bool {
	for _, name := range []string{recMeFile, recThemFile} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && st.Size() > wavHeader {
			return true
		}
	}
	return false
}

// recDirOf is Orbit's recording named id among the folders of recordings ("" = none such): never a path from outside.
func (v *voiceState) recDirOf(id string) string {
	if id = plainName(id); id == "" {
		return ""
	}
	for _, base := range v.recBases() {
		dir := filepath.Join(base, id)
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			if _, ok := recMarkOf(dir); ok {
				return dir
			}
		}
	}
	return ""
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/voice/meeting/again", s.localOnly(s.voiceMeetingAgain))
		s.mux.Handle("POST /api/voice/meeting/now", s.localOnly(s.voiceMeetingNow))
	})
}

func (s *Server) voiceMeetingAgain(w http.ResponseWriter, r *http.Request) {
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
	case !meetSupported():
		writeErr(w, http.StatusBadRequest, "Reading a recording needs Windows, a Mac or Linux")
		return
	}
	if err := v.catchAgain(dir); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

func (s *Server) voiceMeetingNow(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &in) {
		return
	}
	v := s.voice()
	dir := v.recDirOf(in.ID)
	if dir == "" || !v.catchStop(dir) {
		writeErr(w, http.StatusNotFound, "Nothing is being read for that meeting")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
