// SPDX-License-Identifier: GPL-3.0-or-later

package usage

import (
	"bufio"
	"io"
	"os"
	"regexp"
	"time"
)

// The one-time import: what Orbit's log already holds, so the counts don't start at zero. Meetings' start and end
// (and their recording), and how long Claude's answers, a meeting's notes and Dictation's cleanup took. Only the
// times are taken from a line, never its words; a line that doesn't parse is skipped. What it adds is marked
// (Day.FromLog, Meetings.FromLog, the Claude model ModelFromLog).

const logStamp = "2006/01/02 15:04:05"

var (
	logLineRe = regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}) (.*)$`)
	// meetings
	logMeetAuto  = regexp.MustCompile(`^voice: meeting started by itself: a .* call \(the [a-z0-9-]+ model\)$`)
	logMeetHand  = regexp.MustCompile(`^voice: meeting started \(the [a-z0-9-]+ model\)$`)
	logMeetRec   = regexp.MustCompile(`^voice: recording the meeting$`)
	logMeetEnded = regexp.MustCompile(`^voice: meeting ended \(`)
	// Claude: the duration at the end of the line
	logClaude = []struct {
		re  *regexp.Regexp
		use string
	}{
		{regexp.MustCompile(`^voice: asked Claude in a meeting: answered in ([0-9.hmµs]+)$`), ClaudeMeeting},
		{regexp.MustCompile(`^voice: Claude answered a sentence Orbithread didn't know: answered in ([0-9.hmµs]+)$`), ClaudeFallbackAnswer},
		{regexp.MustCompile(`^voice: asked Claude .*: answered in ([0-9.hmµs]+)$`), ClaudeAsk},
		{regexp.MustCompile(`^voice: the meeting's notes written in ([0-9.hmµs]+)$`), ClaudeNotes},
		{regexp.MustCompile(`^dictation: cleaned up by Claude in ([0-9.hmµs]+)$`), ClaudeCleanup},
	}
)

// the longest a meeting runs (it ends by itself after 3 hours) and a Claude call is believed to take
const (
	logMeetMax   = 4 * time.Hour
	logClaudeMax = time.Hour
)

// Import adds what the log files hold (oldest first: orbit.log.1, then orbit.log), up to the time the store was
// opened, once: it does nothing after it ran (whatever it found). Files that aren't there are skipped.
func (s *Store) Import(paths ...string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	done, until, loc := s.f.Imported, s.opened, s.now().Location()
	s.mu.Unlock()
	if done {
		return
	}
	var im logImport
	im.until, im.loc = until, loc
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		im.read(f)
		f.Close()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.f.Imported, s.dirty = true, true
	for k, d := range im.days {
		cur := s.f.Days[k]
		if cur == nil {
			cur = &Day{}
			s.f.Days[k] = cur
		}
		addDay(cur, d)
	}
	s.prune()
	if n := len(im.days); n > 0 {
		Logf("usage: counts of %d days taken from the log (%d meetings, %d calls to Claude)", n, im.meetings, im.calls)
	}
}

// logImport is an import going on.
type logImport struct {
	until           time.Time
	loc             *time.Location
	days            map[string]*Day
	start, rec      time.Time // the meeting started (zero: none), its recording
	auto            bool
	meetings, calls int
}

func (im *logImport) day(t time.Time) *Day {
	if im.days == nil {
		im.days = map[string]*Day{}
	}
	k := t.Format(dayKey)
	d := im.days[k]
	if d == nil {
		d = &Day{FromLog: true}
		im.days[k] = d
	}
	return d
}

// read goes through one file's lines; one too long for a line of Orbit's is skipped.
func (im *logImport) read(r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	for {
		l, long, err := br.ReadLine()
		if err != nil {
			return
		}
		if long {
			for long && err == nil {
				_, long, err = br.ReadLine()
			}
			continue
		}
		im.line(string(l))
	}
}

func (im *logImport) line(l string) {
	m := logLineRe.FindStringSubmatch(l)
	if m == nil {
		return
	}
	at, err := time.ParseInLocation(logStamp, m[1], im.loc)
	if err != nil || !at.Before(im.until) {
		return
	}
	msg := m[2]
	switch {
	case logMeetAuto.MatchString(msg), logMeetHand.MatchString(msg):
		im.start, im.rec, im.auto = at, time.Time{}, logMeetAuto.MatchString(msg)
		return
	case logMeetRec.MatchString(msg):
		if !im.start.IsZero() {
			im.rec = at
		}
		return
	case logMeetEnded.MatchString(msg):
		if !im.start.IsZero() {
			if took := at.Sub(im.start); took >= 0 && took <= logMeetMax {
				mt := &im.day(at).Meetings
				mt.Count++
				mt.FromLog++
				if im.auto {
					mt.ByItself++
				} else {
					mt.ByHand++
				}
				mt.ListenedSec += took.Seconds()
				if !im.rec.IsZero() {
					mt.Recorded++
					mt.RecordedSec += at.Sub(im.rec).Seconds()
				}
				im.meetings++
			}
		}
		im.start, im.rec = time.Time{}, time.Time{}
		return
	}
	for _, c := range logClaude {
		sm := c.re.FindStringSubmatch(msg)
		if sm == nil {
			continue
		}
		took, err := time.ParseDuration(sm[1])
		if err != nil || took < 0 || took > logClaudeMax {
			return
		}
		e := claudeAt(im.day(at), c.use, ModelFromLog)
		e.Calls++
		e.WaitSec += took.Seconds()
		im.calls++
		return
	}
}
