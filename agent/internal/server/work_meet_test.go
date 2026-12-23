// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/voice"
)

// newWorkMeet is a work rig whose laptop records meetings without asking; its own model for them is whisper-turbo.
func newWorkMeet(t *testing.T) (w *workRig, data string) {
	w = newWorkRig(t)
	w.lap.srv.opt.VaultDir, w.help.srv.opt.VaultDir = t.TempDir(), t.TempDir()
	w.eng.texts = map[int]string{1: "first part", 2: "second part", 3: "third part", 4: "fourth part", 5: "fifth part", 6: "sixth part"}
	data = filepath.Join(t.TempDir(), "meetings")
	oldSup, oldLoop, oldOut, oldPrep, oldData, oldWins, oldEvery, oldFirst := meetSupported, meetLoopback, meetHasOutput, meetPrepOn,
		recDataDir, recWindows, recShotEvery, recShotFirst
	v := w.lap.srv.voice()
	t.Cleanup(func() {
		v.meetStop("test over")
		v.meet.notes.Wait()
		meetSupported, meetLoopback, meetHasOutput, meetPrepOn, recDataDir, recWindows, recShotEvery, recShotFirst = oldSup, oldLoop, oldOut,
			oldPrep, oldData, oldWins, oldEvery, oldFirst
	})
	meetSupported, meetHasOutput, meetPrepOn = func() bool { return true }, func() bool { return true }, false
	meetLoopback = func(func([]byte)) (audio.Stream, error) { return &fakeMic{done: make(chan struct{})}, nil }
	recDataDir = func() string { return data }
	recWindows = func() ([]platform.WindowInfo, error) { return nil, nil }
	recShotEvery, recShotFirst = time.Hour, time.Hour
	w.lap.cfg.Update(func(c *config.Config) error {
		c.Voice.Enabled = true
		c.Voice.Meeting.Record, c.Voice.Meeting.AskOff, c.Voice.Meeting.Speech = true, true, "whisper-turbo"
		return nil
	})
	return w, data
}

// say puts stretch i into the running meeting and its recording.
func (w *workRig) say(r *meetRun, i int) {
	who := voice.Me
	if i%2 == 0 {
		who = voice.Them
	}
	from := r.rec.from + i*10*sec
	s := voice.Stretch{Who: who, From: from, To: from + 5*sec, Samples: catchLevel(i, 5)}
	r.rec.recAudio(who == voice.Me, s.From, s.Samples)
	r.queue(s)
}

func (w *workRig) lines(r *meetRun) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, l := range r.t.Lines() {
		out = append(out, l.Text)
	}
	return strings.Join(out, "\n")
}

// transcript is the finished recording's, wherever it went.
func (w *workRig) transcript(data string) string {
	for _, base := range []string{data, filepath.Join(w.lap.srv.vaultDir(), recMeetings)} {
		list, _ := os.ReadDir(base)
		for _, e := range list {
			if b, err := os.ReadFile(filepath.Join(base, e.Name(), recTranscript)); err == nil {
				return string(b)
			}
		}
	}
	return ""
}

// A meeting is read on the helper as it goes; the recording and the transcript are on the laptop only. The network goes
// halfway: the rest is read on the laptop, and no stretch is lost or read twice.
func TestWorkMeeting(t *testing.T) {
	w, data := newWorkMeet(t)
	w.use(config.WorkMeetings)
	v := w.lap.srv.voice()
	if err := v.meetStart(); err != nil {
		t.Fatal(err)
	}
	r := v.meetNow()
	if l, _ := w.m.count("whisper-turbo"); l != 0 {
		t.Fatal("the laptop loaded its own model although the helper reads")
	}
	w.say(r, 1)
	w.say(r, 2)
	meetWait(t, "the helper's lines", func() bool { return strings.Count(w.lines(r), "via-whisper-large") == 2 })
	if l := w.last(config.WorkMeetings); l.Device != "pcA" {
		t.Fatalf("last %+v", l)
	}
	w.cut.Store(true)
	w.say(r, 3)
	w.say(r, 4)
	for i := 0; i < 20 && strings.Count(w.lines(r), "via-whisper-turbo") < 2; i++ { // three missed checks first
		time.Sleep(time.Second)
	}
	if got := w.lines(r); got != "first part via-whisper-large\nsecond part via-whisper-large\nthird part via-whisper-turbo\nfourth part via-whisper-turbo" {
		t.Fatalf("lines:\n%s\n%s", got, w.logged())
	}
	v.meetStop("")
	v.meet.notes.Wait()
	inOrder(t, w.transcript(data), "first part", "second part", "third part", "fourth part")
	if strings.Contains(w.logged(), " part via") {
		t.Fatal("the words are in a log")
	}
	for _, dir := range []string{w.help.srv.opt.FilesDir, w.help.srv.vaultDir()} {
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, _ := os.ReadFile(p); strings.Contains(string(b), "part") || strings.HasSuffix(p, ".wav") {
					t.Errorf("the helper kept %s", p)
				}
			}
			return nil
		})
	}
	if l, c := w.m.count("whisper-turbo"); l != c {
		t.Errorf("the laptop's model: loaded %d, freed %d", l, c)
	}
}

// What is still waiting when a meeting stops is read after it, on the helper too, and here when that one goes.
func TestWorkMeetingAfter(t *testing.T) {
	for _, how := range []string{"helper", "lost"} {
		t.Run(how, func(t *testing.T) {
			w, data := newWorkMeet(t)
			w.use(config.WorkMeetings)
			var n atomic.Int32
			start := make(chan struct{})
			old := heavyLoad
			heavyLoad = func(id string) (heavyReader, error) { // the helper's model takes its time to load
				if id == "whisper-large" && n.Add(1) == 1 {
					<-start
				}
				return old(id)
			}
			t.Cleanup(func() { heavyLoad = old })
			v := w.lap.srv.voice()
			if err := v.meetStart(); err != nil {
				t.Fatal(err)
			}
			r := v.meetNow()
			for i := 1; i <= 6; i++ {
				w.say(r, i)
			}
			time.Sleep(100 * time.Millisecond)
			if how == "lost" {
				w.cut.Store(true)
			}
			v.meetStop("")
			close(start)
			v.meet.notes.Wait()
			tr := w.transcript(data)
			inOrder(t, tr, "first part", "second part", "third part", "fourth part", "fifth part", "sixth part")
			want := map[string]string{"helper": "via-whisper-large", "lost": "via-whisper-turbo"}[how]
			if strings.Count(tr, want) != 6 {
				t.Fatalf("not all %s:\n%s", want, tr)
			}
		})
	}
}

// The laptop's choice is off: a meeting never asks the helper, though it would be allowed.
func TestWorkMeetingHere(t *testing.T) {
	w, _ := newWorkMeet(t)
	w.use()
	v := w.lap.srv.voice()
	if err := v.meetStart(); err != nil {
		t.Fatal(err)
	}
	r := v.meetNow()
	w.say(r, 1)
	meetWait(t, "the line", func() bool { return w.lines(r) == "first part via-whisper-turbo" })
	if l := w.last(config.WorkMeetings); l.Name != "" || r.far != nil {
		t.Fatalf("last %+v", l)
	}
}
