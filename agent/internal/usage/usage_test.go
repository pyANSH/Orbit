// SPDX-License-Identifier: GPL-3.0-or-later

package usage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

var ist = time.FixedZone("IST", 5*3600+1800)

// fakeClock is a clock tests move.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

var models = []string{"light", "heavy", "whisper-large"}

// logged keeps what the package logs.
func logged(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var lines []string
	old := Logf
	Logf = func(format string, a ...any) {
		mu.Lock()
		lines = append(lines, fmt.Sprintf(format, a...))
		mu.Unlock()
	}
	t.Cleanup(func() { Logf = old })
	return func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), lines...) }
}

func open(t *testing.T, at time.Time) (*Store, *fakeClock, string) {
	t.Helper()
	c := &fakeClock{t: at}
	p := filepath.Join(t.TempDir(), "usage.json")
	return Open(p, c.now, models), c, p
}

func readFile(t *testing.T, p string) File {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return f
}

func TestCounters(t *testing.T) {
	logged(t)
	s, _, _ := open(t, time.Date(2026, 12, 9, 10, 0, 0, 0, ist))
	s.Read("whisper-large", UseMeeting, 30*time.Second, 51*time.Second)
	s.Read("whisper-large", UseMeeting, 30*time.Second, 49*time.Second)
	s.Read("light", UseCommands, 2*time.Second, 100*time.Millisecond)
	s.TooSlow("heavy", UseCommands)
	s.Loaded("whisper-large", 4*time.Second)
	s.Meeting(MeetingEnd{ByItself: true, Listened: 54 * time.Minute, Paused: time.Minute, Recorded: 54 * time.Minute,
		Model: "whisper-large", Behind: 5, BehindSound: 20 * time.Second, LeftForAfter: 7})
	s.Meeting(MeetingEnd{Listened: 10 * time.Minute, Model: "light", Behind: 2, NeverRead: 3})
	s.After("whisper-large", 6, 1)
	s.Claude(ClaudeAsk, ClaudeCall{Model: "claude-opus-4-5", Wait: 4 * time.Second,
		Spend: map[string]Tokens{"claude-opus-4-5": {In: 10, Out: 20, CacheRead: 30, CacheWrite: 40, CostUSD: 0.05},
			"claude-haiku-4-5": {In: 1, Out: 2, CostUSD: 0.001}}})
	s.Claude(ClaudeAsk, ClaudeCall{Wait: 90 * time.Second, Fail: FailTimeout})
	s.Claude(ClaudeCleanup, ClaudeCall{Wait: time.Second, Fail: FailLimit})
	s.Claude(ClaudeChat, ClaudeCall{Wait: time.Second, Cancelled: true})
	s.Dictated(12 * time.Second)
	s.Typed(42)

	d := s.f.Days["2026-12-09"]
	if d == nil {
		t.Fatalf("days %v", s.f.Days)
	}
	if m := d.Meetings; m.Count != 2 || m.ByItself != 1 || m.ByHand != 1 || m.ListenedSec != 3840 || m.PausedSec != 60 ||
		m.Recorded != 1 || m.RecordedSec != 3240 {
		t.Errorf("meetings %+v", m)
	}
	wl := d.Speech["whisper-large"]
	if wl.Loads != 1 || wl.LoadSec != 4 {
		t.Errorf("loads %+v", wl)
	}
	if m := wl.Uses[UseMeeting]; m.Readings != 2 || m.SoundSec != 60 || m.ComputeSec != 100 || m.Behind != 5 || m.BehindSec != 20 ||
		m.LeftForAfter != 7 || m.NeverRead != 0 {
		t.Errorf("meeting %+v", m)
	}
	if a := wl.Uses[UseAfter]; a.ReadAfter != 6 || a.NeverRead != 1 {
		t.Errorf("after %+v", a)
	}
	if l := d.Speech["light"].Uses; l[UseCommands].Readings != 1 || l[UseMeeting].Behind != 2 || l[UseMeeting].NeverRead != 3 {
		t.Errorf("light %+v %+v", l[UseCommands], l[UseMeeting])
	}
	if h := d.Speech["heavy"].Uses[UseCommands]; h.TooSlow != 1 || h.Readings != 0 {
		t.Errorf("heavy %+v", h)
	}
	ask := d.Claude[ClaudeAsk]
	if o := ask["claude-opus-4-5"]; o.Calls != 1 || o.WaitSec != 4 || o.Reported != 1 || o.TokensIn != 10 || o.TokensOut != 20 ||
		o.CacheRead != 30 || o.CacheWrite != 40 || o.CostUSD != 0.05 {
		t.Errorf("opus %+v", o)
	}
	if h := ask["claude-haiku-4-5"]; h.Calls != 0 || h.TokensOut != 2 {
		t.Errorf("haiku %+v", h)
	}
	if u := ask[ModelUnknown]; u.Calls != 1 || u.Failures[FailTimeout] != 1 || u.Reported != 0 {
		t.Errorf("unknown %+v", u)
	}
	if c := d.Claude[ClaudeCleanup][ModelUnknown]; c.Failures[FailLimit] != 1 {
		t.Errorf("cleanup %+v", c)
	}
	if c := d.Claude[ClaudeChat][ModelUnknown]; c.Cancelled != 1 || len(c.Failures) != 0 {
		t.Errorf("chat %+v", c)
	}
	if n := d.Dictation; n.Count != 1 || n.SpokenSec != 12 || n.Chars != 42 {
		t.Errorf("dictation %+v", n)
	}
}

func TestNilStoreDoesNothing(t *testing.T) {
	var s *Store
	s.Read("light", UseCommands, time.Second, time.Second)
	s.Meeting(MeetingEnd{})
	s.Claude(ClaudeAsk, ClaudeCall{})
	s.Typed(3)
	s.Save()
	s.Tick()
	s.Daily()
	s.Import("nowhere")
	if r := s.Report(30, ByTotal); len(r.Periods) != 1 || r.Periods[0].Meetings.Count != 0 {
		t.Fatalf("report %+v", r)
	}
}

// Days follow the clock's time zone, and a count just after midnight is the next day's.
func TestDayRolloverAndTimeZone(t *testing.T) {
	logged(t)
	// 23:59:50 in India is 18:29:50 UTC: the UTC date would be the same both times
	s, c, _ := open(t, time.Date(2026, 12, 9, 23, 59, 50, 0, ist))
	s.Read("light", UseCommands, time.Second, time.Second)
	c.add(20 * time.Second)
	s.Read("light", UseCommands, time.Second, time.Second)
	if len(s.f.Days) != 2 || s.f.Days["2026-12-09"] == nil || s.f.Days["2026-12-10"] == nil {
		t.Fatalf("days %v", s.f.Days)
	}
	// the same instants in UTC are one day
	u, cu, _ := open(t, time.Date(2026, 12, 9, 23, 59, 50, 0, ist).UTC())
	u.Read("light", UseCommands, time.Second, time.Second)
	cu.add(20 * time.Second)
	u.Read("light", UseCommands, time.Second, time.Second)
	if len(u.f.Days) != 1 || u.f.Days["2026-12-09"] == nil {
		t.Fatalf("UTC days %v", u.f.Days)
	}
}

func TestFileShapePermissionsAndSaving(t *testing.T) {
	logged(t)
	s, c, p := open(t, time.Date(2026, 12, 9, 10, 0, 0, 0, ist))
	s.Read("whisper-large", UseMeeting, time.Minute, 2*time.Minute)
	s.Tick() // less than a minute since it opened: not yet
	if _, err := os.Stat(p); err == nil {
		t.Fatal("written before a minute passed")
	}
	c.add(time.Minute)
	s.Tick()
	f := readFile(t, p)
	if f.Version != FileVersion || f.Days["2026-12-09"].Speech["whisper-large"].Uses[UseMeeting].ComputeSec != 120 {
		t.Fatalf("file %+v", f)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode())
		}
	}
	if _, err := os.Stat(p + ".tmp"); err == nil {
		t.Fatal("temporary file left")
	}
	// unchanged: not written again
	os.Remove(p)
	c.add(time.Hour)
	s.Tick()
	if _, err := os.Stat(p); err == nil {
		t.Fatal("written without a change")
	}
	// Orbit stopping: written at once
	s.Typed(5)
	s.Save()
	if f := readFile(t, p); f.Days["2026-12-09"].Dictation.Chars != 5 {
		t.Fatalf("after Save %+v", f.Days["2026-12-09"].Dictation)
	}
	// opened again: the counts are back
	s2 := Open(p, c.now, models)
	if s2.f.Days["2026-12-09"].Dictation.Chars != 5 {
		t.Fatal("not read back")
	}
}

func TestPruning(t *testing.T) {
	logged(t)
	s, c, p := open(t, time.Date(2026, 12, 9, 10, 0, 0, 0, ist))
	s.f.Days["2025-11-04"] = &Day{Dictation: Dictation{Count: 1}} // 400 days before 9 Dec 2026: kept
	s.f.Days["2025-11-03"] = &Day{Dictation: Dictation{Count: 1}} // 401: dropped
	s.Typed(1)
	s.Save()
	f := readFile(t, p)
	if f.Days["2025-11-04"] == nil || f.Days["2025-11-03"] != nil {
		t.Fatalf("days %v", f.Days)
	}
	// and when it's opened a day later
	c.add(24 * time.Hour)
	if s2 := Open(p, c.now, models); s2.f.Days["2025-11-04"] != nil {
		t.Fatal("not pruned on open")
	}
}

func TestCorruptFileAndFullDisk(t *testing.T) {
	lines := logged(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "usage.json")
	os.WriteFile(p, []byte(`{"version":1,"days":{"2026-12-0`), 0o600)
	c := &fakeClock{t: time.Date(2026, 12, 9, 10, 0, 0, 0, ist)}
	s := Open(p, c.now, models)
	s.Read("light", UseCommands, time.Second, time.Second)
	s.Save()
	if f := readFile(t, p); f.Days["2026-12-09"].Speech["light"].Uses[UseCommands].Readings != 1 {
		t.Fatalf("after a bad file %+v", f)
	}
	if l := lines(); len(l) != 1 || !strings.Contains(l[0], "unreadable") {
		t.Fatalf("log %q", l)
	}
	// a version it doesn't know: the same
	os.WriteFile(p, []byte(`{"version":9,"days":{}}`), 0o600)
	if s := Open(p, c.now, models); len(s.f.Days) != 0 || s.f.Version != FileVersion {
		t.Fatalf("other version %+v", s.f)
	}
	// can't be written (its folder is a file): counting goes on, one line in the log until a write works again
	block := filepath.Join(dir, "block")
	os.WriteFile(block, []byte("x"), 0o600)
	s = Open(filepath.Join(block, "usage.json"), c.now, models)
	before := len(lines())
	for range 3 {
		s.Typed(1)
		s.Save()
	}
	s.Typed(1)
	if got := lines()[before:]; len(got) != 1 || !strings.Contains(got[0], "couldn't save") || strings.Contains(got[0], dir) {
		t.Fatalf("log %q", got)
	}
	if s.f.Days["2026-12-09"].Dictation.Chars != 4 {
		t.Fatal("counts lost in memory")
	}
}

// Nothing but numbers and known names gets into the file, whatever is fed to it.
func TestOnlyNumbersAndKnownNames(t *testing.T) {
	logged(t)
	s, c, p := open(t, time.Date(2026, 12, 9, 10, 0, 0, 0, ist))
	words := []string{"Quarterly board sync with Priya", `C:\Users\priya\Secret plan.docx`, "zoom.us - Standup", "hello",
		"claude please say hi", "Claude-Hello World"}
	for _, w := range words {
		s.Read(w, w, time.Second, time.Second)
		s.TooSlow(w, w)
		s.Loaded(w, time.Second)
		s.Meeting(MeetingEnd{Model: w, Behind: 1})
		s.After(w, 1, 1)
		s.Claude(w, ClaudeCall{Model: w, Fail: w, Spend: map[string]Tokens{w: {In: 1}}})
	}
	// and a log whose lines carry words
	logDir := t.TempDir()
	lp := filepath.Join(logDir, "orbit.log")
	var b strings.Builder
	for _, w := range words {
		fmt.Fprintf(&b, "2026/12/08 10:00:00 voice: asked Claude %q: answered in 4.1s\n", w)
		fmt.Fprintf(&b, "2026/12/08 10:01:00 voice: meeting started by itself: a %s call (the whisper-large model)\n", w)
		fmt.Fprintf(&b, "2026/12/08 10:31:00 voice: meeting ended (%s): 3 lines, 0 echoes left out, 0 stretches dropped\n", w)
	}
	os.WriteFile(lp, []byte(b.String()), 0o600)
	s.Import(lp)
	c.add(time.Minute)
	s.Save()
	raw, _ := os.ReadFile(p)
	text := strings.ToLower(string(raw))
	for _, w := range words {
		for _, part := range strings.FieldsFunc(strings.ToLower(w), func(r rune) bool { return r == ' ' || r == '\\' || r == '.' || r == ':' }) {
			if len(part) > 2 && part != "claude" && strings.Contains(text, part) {
				t.Errorf("%q in the file: %s", part, raw)
			}
		}
	}
	// what's there are known names: the uses, the models, the failure kinds
	var f File
	json.Unmarshal(raw, &f)
	for _, d := range f.Days {
		for m, sm := range d.Speech {
			if m != ModelOther && !s.known[m] {
				t.Errorf("speech model %q", m)
			}
			for u := range sm.Uses {
				if u != ModelOther && !speechUses[u] {
					t.Errorf("speech use %q", u)
				}
			}
		}
		for u, bm := range d.Claude {
			if u != ModelOther && !claudeUses[u] {
				t.Errorf("claude use %q", u)
			}
			for m, e := range bm {
				if ClaudeModel(m) != m {
					t.Errorf("claude model %q", m)
				}
				for k := range e.Failures {
					if k != ModelOther && !failKinds[k] {
						t.Errorf("failure %q", k)
					}
				}
			}
		}
	}
}

func TestClaudeModel(t *testing.T) {
	for m, want := range map[string]string{
		"claude-opus-4-5-20251101": "claude-opus-4-5-20251101", "claude-sonnet-4-5[1m]": "claude-sonnet-4-5[1m]",
		"us.anthropic.claude-sonnet-4-5-20250929-v1:0": "us.anthropic.claude-sonnet-4-5-20250929-v1:0", "opus": "opus",
		"": ModelUnknown, "Claude-Opus": ModelOther, "my meeting": ModelOther, "claude-" + strings.Repeat("x", 80): ModelOther,
		"gpt-5": ModelOther,
	} {
		if got := ClaudeModel(m); got != want {
			t.Errorf("%q: %q, want %q", m, got, want)
		}
	}
}

func TestReport(t *testing.T) {
	logged(t)
	// Wednesday 9 Dec 2026
	s, c, _ := open(t, time.Date(2026, 12, 7, 9, 0, 0, 0, ist)) // Monday
	s.Read("whisper-large", UseMeeting, 30*time.Minute, 50*time.Minute)
	s.Meeting(MeetingEnd{Listened: time.Hour, Recorded: time.Hour, Model: "whisper-large", Behind: 3, BehindSound: 10 * time.Minute})
	c.add(-48 * time.Hour) // Saturday 5 Dec: the week before
	s.Read("light", UseCommands, time.Minute, 6*time.Second)
	s.Claude(ClaudeAsk, ClaudeCall{Model: "opus", Wait: 10 * time.Second, Spend: map[string]Tokens{"opus": {In: 100, Out: 50, CostUSD: 0.5}}})
	c.add(96 * time.Hour) // Wednesday 9 Dec: today
	s.Claude(ClaudeAsk, ClaudeCall{Wait: 20 * time.Second, Fail: FailOther})

	tot := s.Report(30, "")
	if tot.By != ByTotal || tot.From != "2026-11-10" || tot.To != "2026-12-09" || len(tot.Periods) != 1 || tot.Note == "" {
		t.Fatalf("total %+v", tot)
	}
	dv := tot.Derived
	wl := dv.Speech["whisper-large"]
	if wl.SoundHours != 0.5 || wl.ComputePerSound != 1.667 || wl.MeetingBehindShare != 0.25 || wl.ByUse[UseMeeting].Readings != 1 {
		t.Errorf("whisper %+v", wl)
	}
	if l := dv.Speech["light"]; l.ComputePerSound != 0.1 {
		t.Errorf("light %+v", l)
	}
	if dv.MeetingHours != 1 || dv.RecordedHours != 1 {
		t.Errorf("meetings %+v", dv)
	}
	cl := dv.Claude
	if cl.Calls != 2 || cl.AvgWaitSec != 15 || cl.Failures[FailOther] != 1 || cl.CostUSD != 0.5 || cl.Reported != 1 ||
		cl.ByModel["opus"].CostUSD != 0.5 || cl.ByUse[ClaudeAsk].Calls != 2 {
		t.Errorf("claude %+v", cl)
	}
	days := s.Report(30, ByDay)
	if len(days.Periods) != 3 || days.Periods[0].From != "2026-12-05" || days.Periods[2].From != "2026-12-09" {
		t.Fatalf("by day %+v", days.Periods)
	}
	weeks := s.Report(10, ByWeek) // 30 Nov .. 9 Dec: the week of 30 Nov, and this one from 7 Dec
	if len(weeks.Periods) != 2 || weeks.Periods[0].From != "2026-11-30" || weeks.Periods[0].To != "2026-12-06" ||
		weeks.Periods[1].From != "2026-12-07" || weeks.Periods[1].To != "2026-12-09" ||
		weeks.Periods[0].Claude[ClaudeAsk]["opus"].Calls != 1 || weeks.Periods[1].Meetings.Count != 1 {
		t.Fatalf("by week %+v", weeks.Periods)
	}
	if one := s.Report(1, ByTotal); one.From != "2026-12-09" || one.Periods[0].Meetings.Count != 0 {
		t.Fatalf("one day %+v", one)
	}
	if r := s.Report(0, "nonsense"); r.From != r.To || r.By != ByTotal {
		t.Fatalf("bounds %+v", r)
	}
	if r := s.Report(10000, ByTotal); r.From != "2025-11-05" {
		t.Fatalf("at most 400 days: %s", r.From)
	}
	// the JSON
	b, _ := json.Marshal(tot)
	for _, k := range []string{`"computePerSound":1.667`, `"meetingBehindShare":0.25`, `"periods":[`, `"derived":`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("%s not in %s", k, b)
		}
	}
}

func TestLogLine(t *testing.T) {
	d := &Day{Meetings: Meetings{Count: 3, ListenedSec: 54 * 60, Recorded: 3, RecordedSec: 54 * 60},
		Speech: map[string]*SpeechModel{
			"whisper-large": {Uses: map[string]*Speech{UseMeeting: {SoundSec: 31 * 60, ComputeSec: 52 * 60, LeftForAfter: 102}}},
		},
		Claude: map[string]map[string]*Claude{ClaudeAsk: {"opus": {Calls: 20, WaitSec: 200}}, ClaudeNotes: {ModelUnknown: {Calls: 1, WaitSec: 46}}}}
	want := "usage: 9 Dec: meetings 3 (54 min, 54 recorded); speech whisper-large 31 min of sound in 52 min of compute (1.7x), " +
		"102 stretches left for after; Claude 21 calls, 4.1 min"
	if got := LogLine("2026-12-09", d); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	d.Claude[ClaudeAsk]["opus"].Reported, d.Claude[ClaudeAsk]["opus"].CostUSD = 20, 0.42
	d.Dictation = Dictation{Count: 2, SpokenSec: 30, Chars: 120}
	if got := LogLine("2026-12-09", d); !strings.HasSuffix(got, "Claude 21 calls, 4.1 min ($0.42 by Claude Code’s estimate); dictation 2 (0.5 min, 120 characters)") {
		t.Fatalf("got %s", got)
	}
	if got := LogLine("2026-12-09", &Day{}); got != "usage: 9 Dec: nothing counted" {
		t.Fatalf("empty: %s", got)
	}
}

func TestDailyLine(t *testing.T) {
	lines := logged(t)
	s, c, p := open(t, time.Date(2026, 12, 9, 23, 58, 0, 0, ist))
	s.Daily() // yesterday has nothing: no line, but it's said
	s.Claude(ClaudeAsk, ClaudeCall{Wait: 6 * time.Second})
	s.Daily()
	if l := lines(); len(l) != 0 {
		t.Fatalf("before midnight: %q", l)
	}
	c.add(3 * time.Minute) // 10 Dec, 00:01
	s.Daily()
	s.Daily()
	if l := lines(); len(l) != 1 || l[0] != "usage: 9 Dec: Claude 1 call, 0.1 min" {
		t.Fatalf("after midnight: %q", l)
	}
	// Orbit started again the same day: said already
	s.Save()
	s2 := Open(p, c.now, models)
	s2.Daily()
	if l := lines(); len(l) != 1 {
		t.Fatalf("again: %q", l)
	}
	// started two days later: yesterday (11 Dec) had nothing, no line
	c.add(48 * time.Hour)
	s3 := Open(p, c.now, models)
	s3.Daily()
	if l := lines(); len(l) != 1 || s3.f.Said != "2026-12-11" {
		t.Fatalf("later: %q %s", l, s3.f.Said)
	}
}

func TestImportFromLog(t *testing.T) {
	lines := logged(t)
	dir := t.TempDir()
	old := `2026/12/07 21:00:00 voice: meeting started (the whisper-large model)
2026/12/07 21:00:05 voice: recording the meeting
2026/12/07 21:30:00 voice: meeting ended (stopped): 40 lines, 2 echoes left out, 0 stretches left for after
2026/12/07 21:31:00 voice: the meeting's notes written in 1m10s
garbage line with no time
2026/12/07 22:00:00 voice: asked Claude "what's 2+2: answered in 99s": answered in 4.1s
`
	cur := `2026/12/08 09:00:00 voice: meeting started by itself: a Zoom call (the light model)
2026/12/08 09:00:00 voice: meeting started by itself: a Zoom call (the light model)
2026/12/08 09:20:00 voice: meeting ended (the call ended): 3 lines, 0 echoes left out, 1 stretches dropped
2026/12/08 09:25:00 voice: meeting ended (stopped): 0 lines, 0 echoes left out, 0 stretches dropped
2026/12/08 10:00:00 voice: asked Claude in a meeting: answered in 2.5s
2026/12/08 10:01:00 voice: Claude answered a sentence Orbithread didn't know: answered in 900ms
2026/12/08 10:02:00 dictation: cleaned up by Claude in 1.2s
2026/12/08 10:03:00 dictation: cleaned up by Claude in nonsense
2026/12/08 10:04:00 voice: asked Claude "x": answered in 5h
2026/12/08 23:00:00 voice: meeting started (the light model)
2026/12/09 00:10:00 voice: meeting ended (stopped): 9 lines, 0 echoes left out, 0 stretches dropped
2026/12/09 11:00:00 voice: asked Claude "after the store opened": answered in 3s
`
	os.WriteFile(filepath.Join(dir, "orbit.log.1"), []byte(old), 0o600)
	long := "2026/12/08 08:00:00 " + strings.Repeat("x", 2<<20) + "\n" // too long for a line of Orbit's: skipped
	os.WriteFile(filepath.Join(dir, "orbit.log"), []byte(long+cur), 0o600)
	s, c, _ := open(t, time.Date(2026, 12, 9, 10, 0, 0, 0, ist))
	s.Claude(ClaudeAsk, ClaudeCall{Wait: time.Second}) // counted live before the import: kept
	s.Import(filepath.Join(dir, "orbit.log.1"), filepath.Join(dir, "orbit.log"), filepath.Join(dir, "missing"))
	d7, d8, d9 := s.f.Days["2026-12-07"], s.f.Days["2026-12-08"], s.f.Days["2026-12-09"]
	if d7 == nil || d8 == nil || d9 == nil || !d7.FromLog || !d8.FromLog || !d9.FromLog || !s.f.Imported {
		t.Fatalf("days %v", s.f.Days)
	}
	if m := d7.Meetings; m.Count != 1 || m.ByHand != 1 || m.ListenedSec != 1800 || m.Recorded != 1 || m.RecordedSec != 1795 || m.FromLog != 1 {
		t.Errorf("7 Dec meetings %+v", m)
	}
	if c := d7.Claude[ClaudeNotes][ModelFromLog]; c.Calls != 1 || c.WaitSec != 70 {
		t.Errorf("notes %+v", c)
	}
	if c := d7.Claude[ClaudeAsk][ModelFromLog]; c.Calls != 1 || c.WaitSec != 4.1 {
		t.Errorf("ask %+v", c)
	}
	// the second start replaces the first; the end with none open is skipped
	if m := d8.Meetings; m.Count != 1 || m.ByItself != 1 || m.ListenedSec != 1200 || m.Recorded != 0 {
		t.Errorf("8 Dec meetings %+v", m)
	}
	if d8.Claude[ClaudeMeeting][ModelFromLog].Calls != 1 || d8.Claude[ClaudeFallbackAnswer][ModelFromLog].WaitSec != 0.9 ||
		d8.Claude[ClaudeCleanup][ModelFromLog].Calls != 1 || d8.Claude[ClaudeAsk] != nil {
		t.Errorf("8 Dec Claude %+v", d8.Claude)
	}
	// a meeting over midnight counts on the day it ended; a line after the store opened isn't taken
	if m := d9.Meetings; m.Count != 1 || m.ListenedSec != 4200 {
		t.Errorf("9 Dec meetings %+v", m)
	}
	if c := d9.Claude[ClaudeAsk]; c[ModelFromLog] != nil || c[ModelUnknown].Calls != 1 {
		t.Errorf("9 Dec ask %+v", c)
	}
	if l := lines(); len(l) != 1 || l[0] != "usage: counts of 3 days taken from the log (3 meetings, 5 calls to Claude)" {
		t.Errorf("log %q", l)
	}
	// once
	c.add(time.Hour)
	s.Import(filepath.Join(dir, "orbit.log.1"))
	if s.f.Days["2026-12-07"].Meetings.Count != 1 {
		t.Fatal("imported twice")
	}
}

// After Close (Orbit stopping) a count is written at once: a meeting the listener ends as Orbit stops.
func TestCloseThenCount(t *testing.T) {
	logged(t)
	s, _, p := open(t, time.Date(2026, 12, 9, 10, 0, 0, 0, ist))
	s.Typed(1)
	s.Close()
	s.Meeting(MeetingEnd{Listened: time.Minute})
	if f := readFile(t, p); f.Days["2026-12-09"].Meetings.Count != 1 || f.Days["2026-12-09"].Dictation.Chars != 1 {
		t.Fatalf("file %+v", f.Days["2026-12-09"])
	}
}
