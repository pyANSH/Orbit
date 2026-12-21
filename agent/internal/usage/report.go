// SPDX-License-Identifier: GPL-3.0-or-later

package usage

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// The ways a report groups its days.
const (
	ByDay   = "day"
	ByWeek  = "week" // Monday to Sunday
	ByTotal = "total"
)

// ReportNote says what the figures are, for whoever reads the report.
const ReportNote = "Counted by Orbithread on this PC, numbers only. Days follow this PC's time zone; a meeting counts on " +
	"the day it ended. Speech: soundSec is the sound a model was given to read, computeSec the wall time inside the " +
	"recogniser (the light model reads words again as they're said, so its sound is more than what was said); " +
	"computePerSound is computeSec ÷ soundSec, how many times real time the model takes on this PC; the voice " +
	"detector isn't counted. Claude: waitSec runs from the question to the answer; tokens and costUSD are what " +
	"Claude Code reported (costUSD is its estimate at list prices, not a bill) for the calls in reported. " +
	"Entries marked fromLog came from a one-time import of Orbithread's log: meetings' start and end, and the times of " +
	"Claude's answers, without the model (from-log)."

// Report is the counts over a range of days, grouped, with the figures an analyst derives from them.
type Report struct {
	From    string   `json:"from"` // the first day (YYYY-MM-DD)
	To      string   `json:"to"`   // the last day: today
	By      string   `json:"by"`
	Note    string   `json:"note"`
	Periods []Period `json:"periods"` // days with something counted (by day), weeks, or the whole range
	Derived Derived  `json:"derived"` // over the whole range
}

// Period is a day, a week or the whole range, with its counts added up.
type Period struct {
	From string `json:"from"`
	To   string `json:"to"`
	Day
}

// Derived are the figures over the whole range.
type Derived struct {
	MeetingHours  float64                  `json:"meetingHours"`  // listened, pauses left out
	RecordedHours float64                  `json:"recordedHours"` // recorded
	Speech        map[string]SpeechFigures `json:"speech"`        // by speech model
	Claude        ClaudeFigures            `json:"claude"`
	Dictation     Dictation                `json:"dictation"`
}

// SpeechFigures are one speech model's figures.
type SpeechFigures struct {
	Readings     int     `json:"readings"`
	SoundHours   float64 `json:"soundHours"`
	ComputeHours float64 `json:"computeHours"`
	// compute ÷ sound: how many times real time the model takes on this PC (below 1: faster than real time)
	ComputePerSound float64 `json:"computePerSound"`
	Loads           int     `json:"loads"`
	LoadSec         float64 `json:"loadSec"`
	TooSlow         int     `json:"tooSlow"`
	// of a meeting's sound, the share the model fell behind on as it went (skipped, read after or never)
	MeetingBehindShare float64               `json:"meetingBehindShare"`
	LeftForAfter       int                   `json:"leftForAfter"`
	ReadAfter          int                   `json:"readAfter"`
	NeverRead          int                   `json:"neverRead"`
	ByUse              map[string]UseFigures `json:"byUse"`
}

// UseFigures are a speech model's figures for one use.
type UseFigures struct {
	Readings        int     `json:"readings"`
	SoundHours      float64 `json:"soundHours"`
	ComputeHours    float64 `json:"computeHours"`
	ComputePerSound float64 `json:"computePerSound"`
}

// ClaudeFigures are Claude's figures.
type ClaudeFigures struct {
	Calls      int                     `json:"calls"`
	WaitHours  float64                 `json:"waitHours"`
	AvgWaitSec float64                 `json:"avgWaitSec"`
	Cancelled  int                     `json:"cancelled"`
	Failures   map[string]int          `json:"failures"`
	Reported   int                     `json:"reported"` // calls with tokens and price reported
	TokensIn   int64                   `json:"tokensIn"`
	CacheRead  int64                   `json:"cacheReadTokens"`
	CacheWrite int64                   `json:"cacheWriteTokens"`
	TokensOut  int64                   `json:"tokensOut"`
	CostUSD    float64                 `json:"costUSD"`
	ByUse      map[string]ClaudeTotals `json:"byUse"`
	ByModel    map[string]ClaudeTotals `json:"byModel"`
}

// ClaudeTotals are calls, time and spend of one use or one model.
type ClaudeTotals struct {
	Calls      int     `json:"calls"`
	WaitSec    float64 `json:"waitSec"`
	Failures   int     `json:"failures"`
	TokensIn   int64   `json:"tokensIn"`
	CacheRead  int64   `json:"cacheReadTokens"`
	CacheWrite int64   `json:"cacheWriteTokens"`
	TokensOut  int64   `json:"tokensOut"`
	CostUSD    float64 `json:"costUSD"`
}

// Report is the last days days (1..KeepDays; today the last) grouped by (ByDay, ByWeek, ByTotal).
func (s *Store) Report(days int, by string) Report {
	days = min(max(days, 1), KeepDays)
	if by != ByDay && by != ByWeek {
		by = ByTotal
	}
	var all map[string]*Day
	today := time.Now()
	if s != nil {
		s.mu.Lock()
		all = s.snapshot()
		today = s.now()
		s.mu.Unlock()
	}
	to := dateOf(today)
	from := to.AddDate(0, 0, -(days - 1))
	r := Report{From: from.Format(dayKey), To: to.Format(dayKey), By: by, Note: ReportNote, Periods: []Period{}}
	var total Day
	var cur *Period
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		k := d.Format(dayKey)
		day := all[k]
		if day != nil {
			addDay(&total, day)
		}
		switch by {
		case ByDay:
			if day != nil {
				r.Periods = append(r.Periods, Period{From: k, To: k, Day: *day})
			}
		case ByWeek:
			if cur == nil || d.Weekday() == time.Monday {
				r.Periods = append(r.Periods, Period{From: k, To: k})
				cur = &r.Periods[len(r.Periods)-1]
			}
			cur.To = k
			if day != nil {
				addDay(&cur.Day, day)
			}
		}
	}
	if by == ByTotal {
		r.Periods = append(r.Periods, Period{From: r.From, To: r.To, Day: total})
	}
	for i := range r.Periods {
		roundDay(&r.Periods[i].Day)
	}
	r.Derived = derive(&total)
	return r
}

// dateOf is t's date at noon UTC: days counted without time zones or summer time getting in the way.
func dateOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 12, 0, 0, 0, time.UTC)
}

// addDay adds b's counts to a.
func addDay(a, b *Day) {
	a.FromLog = a.FromLog || b.FromLog
	am, bm := &a.Meetings, &b.Meetings
	am.Count += bm.Count
	am.ByItself += bm.ByItself
	am.ByHand += bm.ByHand
	am.ListenedSec += bm.ListenedSec
	am.PausedSec += bm.PausedSec
	am.Recorded += bm.Recorded
	am.RecordedSec += bm.RecordedSec
	am.FromLog += bm.FromLog
	for m, bs := range b.Speech {
		if a.Speech == nil {
			a.Speech = map[string]*SpeechModel{}
		}
		as := a.Speech[m]
		if as == nil {
			as = &SpeechModel{}
			a.Speech[m] = as
		}
		as.Loads += bs.Loads
		as.LoadSec += bs.LoadSec
		for u, bu := range bs.Uses {
			if as.Uses == nil {
				as.Uses = map[string]*Speech{}
			}
			au := as.Uses[u]
			if au == nil {
				au = &Speech{}
				as.Uses[u] = au
			}
			au.Readings += bu.Readings
			au.SoundSec += bu.SoundSec
			au.ComputeSec += bu.ComputeSec
			au.TooSlow += bu.TooSlow
			au.Behind += bu.Behind
			au.BehindSec += bu.BehindSec
			au.LeftForAfter += bu.LeftForAfter
			au.ReadAfter += bu.ReadAfter
			au.NeverRead += bu.NeverRead
		}
	}
	for u, bm := range b.Claude {
		for m, bc := range bm {
			ac := claudeAt(a, u, m)
			ac.Calls += bc.Calls
			ac.WaitSec += bc.WaitSec
			ac.Cancelled += bc.Cancelled
			for k, n := range bc.Failures {
				if ac.Failures == nil {
					ac.Failures = map[string]int{}
				}
				ac.Failures[k] += n
			}
			ac.Reported += bc.Reported
			ac.TokensIn += bc.TokensIn
			ac.CacheRead += bc.CacheRead
			ac.CacheWrite += bc.CacheWrite
			ac.TokensOut += bc.TokensOut
			ac.CostUSD += bc.CostUSD
		}
	}
	a.Dictation.Count += b.Dictation.Count
	a.Dictation.SpokenSec += b.Dictation.SpokenSec
	a.Dictation.Chars += b.Dictation.Chars
}

func round(x float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(x*p) / p
}

func ratio(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return round(a/b, 3)
}

// roundDay rounds a day's seconds for reading (to a tenth; dollars to a hundredth of a cent).
func roundDay(d *Day) {
	m := &d.Meetings
	m.ListenedSec, m.PausedSec, m.RecordedSec = round(m.ListenedSec, 1), round(m.PausedSec, 1), round(m.RecordedSec, 1)
	for _, sm := range d.Speech {
		sm.LoadSec = round(sm.LoadSec, 1)
		for _, sp := range sm.Uses {
			sp.SoundSec, sp.ComputeSec, sp.BehindSec = round(sp.SoundSec, 1), round(sp.ComputeSec, 1), round(sp.BehindSec, 1)
		}
	}
	for _, bm := range d.Claude {
		for _, c := range bm {
			c.WaitSec, c.CostUSD = round(c.WaitSec, 1), round(c.CostUSD, 4)
		}
	}
	d.Dictation.SpokenSec = round(d.Dictation.SpokenSec, 1)
}

// derive is the figures of a range's total.
func derive(t *Day) Derived {
	out := Derived{MeetingHours: round(t.Meetings.ListenedSec/3600, 3), RecordedHours: round(t.Meetings.RecordedSec/3600, 3),
		Speech: map[string]SpeechFigures{}, Dictation: t.Dictation}
	out.Dictation.SpokenSec = round(out.Dictation.SpokenSec, 1)
	for m, sm := range t.Speech {
		f := SpeechFigures{Loads: sm.Loads, LoadSec: round(sm.LoadSec, 1), ByUse: map[string]UseFigures{}}
		var sound, compute, meetSound, behind float64
		for u, sp := range sm.Uses {
			f.Readings += sp.Readings
			sound += sp.SoundSec
			compute += sp.ComputeSec
			f.TooSlow += sp.TooSlow
			f.LeftForAfter += sp.LeftForAfter
			f.ReadAfter += sp.ReadAfter
			f.NeverRead += sp.NeverRead
			if u == UseMeeting {
				meetSound += sp.SoundSec
				behind += sp.BehindSec
			}
			if sp.Readings > 0 {
				f.ByUse[u] = UseFigures{Readings: sp.Readings, SoundHours: round(sp.SoundSec/3600, 3),
					ComputeHours: round(sp.ComputeSec/3600, 3), ComputePerSound: ratio(sp.ComputeSec, sp.SoundSec)}
			}
		}
		f.SoundHours, f.ComputeHours, f.ComputePerSound = round(sound/3600, 3), round(compute/3600, 3), ratio(compute, sound)
		f.MeetingBehindShare = ratio(behind, meetSound+behind)
		out.Speech[m] = f
	}
	c := ClaudeFigures{Failures: map[string]int{}, ByUse: map[string]ClaudeTotals{}, ByModel: map[string]ClaudeTotals{}}
	var wait float64
	for u, bm := range t.Claude {
		for m, e := range bm {
			fails := 0
			for k, n := range e.Failures {
				c.Failures[k] += n
				fails += n
			}
			c.Calls += e.Calls
			wait += e.WaitSec
			c.Cancelled += e.Cancelled
			c.Reported += e.Reported
			c.TokensIn += e.TokensIn
			c.CacheRead += e.CacheRead
			c.CacheWrite += e.CacheWrite
			c.TokensOut += e.TokensOut
			c.CostUSD += e.CostUSD
			for _, p := range []struct {
				m map[string]ClaudeTotals
				k string
			}{{c.ByUse, u}, {c.ByModel, m}} {
				x := p.m[p.k]
				x.Calls += e.Calls
				x.WaitSec = round(x.WaitSec+e.WaitSec, 1)
				x.Failures += fails
				x.TokensIn += e.TokensIn
				x.CacheRead += e.CacheRead
				x.CacheWrite += e.CacheWrite
				x.TokensOut += e.TokensOut
				x.CostUSD = round(x.CostUSD+e.CostUSD, 4)
				p.m[p.k] = x
			}
		}
	}
	c.WaitHours, c.CostUSD = round(wait/3600, 3), round(c.CostUSD, 4)
	if c.Calls > 0 {
		c.AvgWaitSec = round(wait/float64(c.Calls), 1)
	}
	out.Claude = c
	return out
}

// ---- the log's daily line ------------------------------------------------------------------------------------------

// LogLine is a day's line for the log: "usage: 9 Dec: meetings 3 (54 min, 54 recorded); speech whisper-large 31 min
// of sound in 52 min of compute (1.7x), 102 stretches left for after; Claude 21 calls, 4.1 min".
func LogLine(day string, d *Day) string {
	t, err := time.Parse(dayKey, day)
	if err != nil {
		return ""
	}
	var parts []string
	if m := d.Meetings; m.Count > 0 {
		p := fmt.Sprintf("meetings %d (%s", m.Count, minutes(m.ListenedSec))
		if m.RecordedSec > 0 {
			p += ", " + strings.TrimSuffix(minutes(m.RecordedSec), " min") + " recorded"
		}
		parts = append(parts, p+")")
	}
	type model struct {
		name           string
		sound, compute float64
		left           int
	}
	var models []model
	for name, sm := range d.Speech {
		x := model{name: name}
		for _, sp := range sm.Uses {
			x.sound += sp.SoundSec
			x.compute += sp.ComputeSec
			x.left += sp.LeftForAfter
		}
		if x.sound > 0 || x.left > 0 {
			models = append(models, x)
		}
	}
	slices.SortFunc(models, func(a, b model) int {
		return cmp.Or(cmp.Compare(b.compute, a.compute), cmp.Compare(a.name, b.name))
	})
	for _, x := range models {
		p := fmt.Sprintf("speech %s %s of sound in %s of compute", x.name, minutes(x.sound), minutes(x.compute))
		if x.sound > 0 {
			p += fmt.Sprintf(" (%.1fx)", x.compute/x.sound)
		}
		if x.left > 0 {
			p += fmt.Sprintf(", %s left for after", plural(x.left, "stretch", "stretches"))
		}
		parts = append(parts, p)
	}
	var calls int
	var wait, cost float64
	reported := false
	for _, u := range slices.Sorted(maps.Keys(d.Claude)) {
		for _, c := range d.Claude[u] {
			calls += c.Calls
			wait += c.WaitSec
			cost += c.CostUSD
			reported = reported || c.Reported > 0
		}
	}
	if calls > 0 {
		p := fmt.Sprintf("Claude %s, %s", plural(calls, "call", "calls"), minutes(wait))
		if reported {
			p += fmt.Sprintf(" ($%.2f by Claude Code’s estimate)", cost)
		}
		parts = append(parts, p)
	}
	if n := d.Dictation; n.Count > 0 {
		parts = append(parts, fmt.Sprintf("dictation %d (%s, %s)", n.Count, minutes(n.SpokenSec), plural(n.Chars, "character", "characters")))
	}
	if len(parts) == 0 {
		parts = []string{"nothing counted"}
	}
	return "usage: " + t.Format("2 Jan") + ": " + strings.Join(parts, "; ")
}

// plural is n with the word for it.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// minutes is seconds as the log says them: "4.1 min" under 10, else "54 min".
func minutes(sec float64) string {
	m := sec / 60
	if m < 10 {
		return fmt.Sprintf("%.1f min", m)
	}
	return fmt.Sprintf("%.0f min", m)
}

// Daily writes the log's line for yesterday when it wasn't written yet (Orbit starting, and every minute: so once
// a day, just after midnight while Orbit runs). A day with nothing counted gets no line.
func (s *Store) Daily() {
	if s == nil {
		return
	}
	s.mu.Lock()
	yesterday := dateOf(s.now()).AddDate(0, 0, -1).Format(dayKey)
	if s.f.Said >= yesterday {
		s.mu.Unlock()
		return
	}
	s.f.Said, s.dirty = yesterday, true
	var line string
	if d := s.f.Days[yesterday]; d != nil {
		line = LogLine(yesterday, d)
	}
	s.mu.Unlock()
	if line != "" {
		Logf("%s", line)
	}
}
