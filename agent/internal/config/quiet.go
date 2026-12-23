// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"cmp"
	"time"
)

// Quiet is a time when one kind of notification is not shown: daily hours, a one-off pause, or both.
type Quiet struct {
	Hours bool       `json:"hours,omitempty"` // the daily hours are on
	From  string     `json:"from,omitempty"`  // "22:00", local time
	To    string     `json:"to,omitempty"`    // "07:00"; earlier than From = past midnight
	Until *time.Time `json:"until,omitempty"` // paused until then (a past time = not paused)
}

// The daily hours when they are switched on without times, and how far ahead a pause may end.
const (
	QuietFrom     = "22:00"
	QuietTo       = "07:00"
	MaxQuietPause = 7 * 24 * time.Hour
)

// quietMinute parses "HH:MM" (24-hour, two digits each) into minutes after midnight.
func quietMinute(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	h, m := int(s[0]-'0')*10+int(s[1]-'0'), int(s[3]-'0')*10+int(s[4]-'0')
	return h*60 + m, h < 24 && m < 60
}

// span is the daily hours in minutes after midnight, with the defaults; false = off or unusable.
func (q Quiet) span() (from, to int, on bool) {
	from, okFrom := quietMinute(cmp.Or(q.From, QuietFrom))
	to, okTo := quietMinute(cmp.Or(q.To, QuietTo))
	return from, to, q.Hours && okFrom && okTo && from != to
}

// inHours: now is inside the daily hours (From included, To not), in now's time zone.
func (q Quiet) inHours(now time.Time) bool {
	from, to, on := q.span()
	if !on {
		return false
	}
	m := now.Hour()*60 + now.Minute()
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to // past midnight
}

// hoursEnd is when the daily hours that now is in end: the next To on the wall clock, so a DST change in between
// moves it with the clock.
func (q Quiet) hoursEnd(now time.Time) time.Time {
	_, to, _ := q.span()
	y, mo, d := now.Date()
	end := time.Date(y, mo, d, to/60, to%60, 0, 0, now.Location())
	if !end.After(now) {
		end = time.Date(y, mo, d+1, to/60, to%60, 0, 0, now.Location())
	}
	return end
}

// Window is the daily hours that now is in: their start and end on the wall clock; ok false outside them.
func (q Quiet) Window(now time.Time) (start, end time.Time, ok bool) {
	if !q.inHours(now) {
		return start, end, false
	}
	from, _, _ := q.span()
	y, mo, d := now.Date()
	start = time.Date(y, mo, d, from/60, from%60, 0, 0, now.Location())
	if start.After(now) { // past midnight: they began yesterday
		start = time.Date(y, mo, d-1, from/60, from%60, 0, 0, now.Location())
	}
	return start, q.hoursEnd(now), true
}

// NextStart is when the daily hours begin next after now; a day from now while they are off.
func (q Quiet) NextStart(now time.Time) time.Time {
	from, _, on := q.span()
	if !on {
		return now.Add(24 * time.Hour)
	}
	y, mo, d := now.Date()
	next := time.Date(y, mo, d, from/60, from%60, 0, 0, now.Location())
	if !next.After(now) {
		next = time.Date(y, mo, d+1, from/60, from%60, 0, 0, now.Location())
	}
	return next
}

// Paused: the one-off pause is running.
func (q Quiet) Paused(now time.Time) bool { return q.Until != nil && now.Before(*q.Until) }

// Active: now is in the daily hours, or paused.
func (q Quiet) Active(now time.Time) bool { return q.Paused(now) || q.inHours(now) }

// Ends is when the current quiet time ends (zero when not active): the later of the pause's end and the hours'
// end when both apply, and the hours' end when the pause runs into them.
func (q Quiet) Ends(now time.Time) time.Time {
	var end time.Time
	if q.Paused(now) {
		end = q.Until.In(now.Location())
	}
	if q.inHours(now) {
		if e := q.hoursEnd(now); e.After(end) {
			end = e
		}
	}
	if !end.IsZero() && q.inHours(end) {
		end = q.hoursEnd(end)
	}
	return end
}

// ValidQuiet returns "" or what is wrong with q: the times are HH:MM (24-hour) and differ when the hours are on,
// and a pause ends at most 7 days from now.
func ValidQuiet(q Quiet, now time.Time) string {
	from, okFrom := quietMinute(cmp.Or(q.From, QuietFrom))
	to, okTo := quietMinute(cmp.Or(q.To, QuietTo))
	switch {
	case !okFrom || !okTo:
		return `quiet hours: from and to must be times like "22:00"`
	case q.Hours && from == to:
		return "quiet hours: from and to must differ"
	case q.Until != nil && q.Until.After(now.Add(MaxQuietPause)):
		return "a pause can last at most 7 days"
	}
	return ""
}

// Normal is q as it is stored: the default times when the hours are on without them, no pause that is over, and
// the pause's end in UTC.
func (q Quiet) Normal(now time.Time) Quiet {
	if q.Hours {
		q.From, q.To = cmp.Or(q.From, QuietFrom), cmp.Or(q.To, QuietTo)
	}
	if !q.Paused(now) {
		q.Until = nil
	} else {
		u := q.Until.UTC()
		q.Until = &u
	}
	return q
}

func (q Quiet) clone() Quiet {
	if q.Until != nil {
		u := *q.Until
		q.Until = &u
	}
	return q
}
