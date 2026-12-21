// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestQuietActiveAndEnds(t *testing.T) {
	at := func(day, hour, min int) time.Time { return time.Date(2026, 11, day, hour, min, 0, 0, time.UTC) }
	ptr := func(t time.Time) *time.Time { return &t }
	night := Quiet{Hours: true, From: "22:00", To: "07:00"}
	lunch := Quiet{Hours: true, From: "12:00", To: "13:30"}
	for _, c := range []struct {
		name string
		q    Quiet
		now  time.Time
		ends time.Time // zero = not active
	}{
		{"nothing set", Quiet{}, at(14, 23, 0), time.Time{}},
		{"times without the switch", Quiet{From: "22:00", To: "07:00"}, at(14, 23, 0), time.Time{}},
		{"before the hours", night, at(14, 21, 59), time.Time{}},
		{"at From", night, at(14, 22, 0), at(15, 7, 0)},
		{"before midnight", night, at(14, 23, 30), at(15, 7, 0)},
		{"after midnight", night, at(15, 3, 0), at(15, 7, 0)},
		{"the last minute", night, at(15, 6, 59), at(15, 7, 0)},
		{"at To", night, at(15, 7, 0), time.Time{}},
		{"same-day hours, inside", lunch, at(14, 12, 0), at(14, 13, 30)},
		{"same-day hours, at To", lunch, at(14, 13, 30), time.Time{}},
		{"same-day hours, before", lunch, at(14, 11, 59), time.Time{}},
		{"default times", Quiet{Hours: true}, at(14, 23, 0), at(15, 7, 0)},
		{"default times, day", Quiet{Hours: true}, at(14, 12, 0), time.Time{}},
		{"equal times never apply", Quiet{Hours: true, From: "08:00", To: "08:00"}, at(14, 8, 0), time.Time{}},
		{"paused", Quiet{Until: ptr(at(14, 15, 0))}, at(14, 14, 0), at(14, 15, 0)},
		{"pause over", Quiet{Until: ptr(at(14, 15, 0))}, at(14, 15, 0), time.Time{}},
		{"pause outside the hours", Quiet{Hours: true, Until: ptr(at(14, 15, 0))}, at(14, 14, 0), at(14, 15, 0)},
		{"pause inside the hours: the hours end later", Quiet{Hours: true, Until: ptr(at(14, 23, 30))}, at(14, 23, 0), at(15, 7, 0)},
		{"pause past the hours: the pause ends later", Quiet{Hours: true, Until: ptr(at(15, 9, 0))}, at(14, 23, 0), at(15, 9, 0)},
		{"pause running into the hours", Quiet{Hours: true, Until: ptr(at(14, 22, 30))}, at(14, 21, 0), at(15, 7, 0)},
	} {
		if got := c.q.Active(c.now); got != !c.ends.IsZero() {
			t.Errorf("%s: Active = %v", c.name, got)
		}
		if got := c.q.Ends(c.now); !got.Equal(c.ends) {
			t.Errorf("%s: Ends = %v, want %v", c.name, got, c.ends)
		}
	}
}

// The hours follow the wall clock of now's time zone, also across a DST change.
func TestQuietTimeZoneAndDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no time zone data")
	}
	q := Quiet{Hours: true, From: "22:00", To: "07:00"}
	now := time.Date(2026, 3, 7, 23, 0, 0, 0, ny) // the clocks go forward at 02:00 on the 8th
	end := q.Ends(now)
	if want := time.Date(2026, 3, 8, 7, 0, 0, 0, ny); !end.Equal(want) || end.Sub(now) != 7*time.Hour {
		t.Fatalf("Ends = %v (%v from now), want %v", end, end.Sub(now), want)
	}
	// 03:00 UTC is 22:00 the evening before in New York: quiet there, not in UTC
	utc := time.Date(2026, 11, 15, 3, 0, 0, 0, time.UTC)
	if evening := (Quiet{Hours: true, From: "21:00", To: "23:00"}); evening.Active(utc) || !evening.Active(utc.In(ny)) {
		t.Fatal("the hours don't follow now's time zone")
	}
	if day := time.Date(2026, 11, 15, 15, 0, 0, 0, time.UTC); q.Active(day) || !q.Active(day.In(time.FixedZone("far", 9*3600))) {
		t.Fatal("15:00 UTC is midnight at +09:00")
	}
	// a pause's end comes back in now's zone
	u := time.Date(2026, 11, 15, 20, 0, 0, 0, time.UTC)
	if got := (Quiet{Until: &u}).Ends(utc.In(ny)); !got.Equal(u) || got.Location() != ny {
		t.Fatalf("pause end %v", got)
	}
}

// The window now is in and when the next begins, past midnight and across a DST change.
func TestQuietWindow(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no time zone data")
	}
	q := Quiet{Hours: true}
	from, to := time.Date(2026, 3, 7, 22, 0, 0, 0, ny), time.Date(2026, 3, 8, 7, 0, 0, 0, ny) // 8 hours long
	for _, now := range []time.Time{from, from.Add(time.Hour), time.Date(2026, 3, 8, 3, 30, 0, 0, ny), to.Add(-time.Minute)} {
		if a, b, ok := q.Window(now); !ok || !a.Equal(from) || !b.Equal(to) {
			t.Errorf("Window(%v) = %v, %v, %v", now, a, b, ok)
		}
	}
	for _, now := range []time.Time{from.Add(-time.Minute), to} {
		if _, _, ok := q.Window(now); ok {
			t.Errorf("Window(%v) is quiet", now)
		}
	}
	if got := q.NextStart(from.Add(-time.Minute)); !got.Equal(from) {
		t.Errorf("NextStart before = %v", got)
	}
	if got, want := q.NextStart(from), time.Date(2026, 3, 8, 22, 0, 0, 0, ny); !got.Equal(want) {
		t.Errorf("NextStart at the start = %v, want %v", got, want)
	}
	if got := (Quiet{}).NextStart(from); !got.Equal(from.Add(24 * time.Hour)) {
		t.Errorf("NextStart without hours = %v", got)
	}
}

func TestValidQuiet(t *testing.T) {
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	in := func(d time.Duration) *time.Time { u := now.Add(d); return &u }
	for _, c := range []struct {
		q    Quiet
		want string // part of the message; "" = valid
	}{
		{Quiet{}, ""},
		{Quiet{Hours: true}, ""},
		{Quiet{Hours: true, From: "23:59", To: "00:00"}, ""},
		{Quiet{Hours: true, From: "08:00", To: "08:00"}, "differ"},
		{Quiet{From: "08:00", To: "08:00"}, ""}, // off: any two times
		{Quiet{Hours: true, From: "8:00", To: "09:00"}, "times like"},
		{Quiet{Hours: true, From: "24:00", To: "09:00"}, "times like"},
		{Quiet{From: "22:60"}, "times like"},
		{Quiet{To: "10pm"}, "times like"},
		{Quiet{Until: in(-time.Hour)}, ""},
		{Quiet{Until: in(MaxQuietPause)}, ""},
		{Quiet{Until: in(MaxQuietPause + time.Minute)}, "7 days"},
	} {
		if got := ValidQuiet(c.q, now); (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.q, got, c.want)
		}
	}
}

func TestQuietNormalAndJSON(t *testing.T) {
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	past, soon := now.Add(-time.Minute), now.Add(time.Hour).In(time.FixedZone("x", 3600))
	if q := (Quiet{Hours: true, Until: &past}).Normal(now); q.From != QuietFrom || q.To != QuietTo || q.Until != nil {
		t.Fatalf("normal: %+v", q)
	}
	if q := (Quiet{Until: &soon}).Normal(now); q.From != "" || q.Until == nil || q.Until.Location() != time.UTC || !q.Until.Equal(soon) {
		t.Fatalf("normal pause: %+v", q)
	}
	// nothing set: no empty objects in config.json
	b, _ := json.Marshal(struct {
		Agents AgentPrefs `json:"agents,omitzero"`
		Popups Popups     `json:"popups"`
	}{})
	if string(b) != `{"popups":{}}` {
		t.Fatalf("empty: %s", b)
	}
	// a copy shares nothing
	c := Config{Agents: AgentPrefs{Quiet: Quiet{Until: &soon}, Muted: []string{"Codex"}}, Popups: Popups{Quiet: Quiet{Until: &soon}}}
	d := c.clone()
	*d.Agents.Quiet.Until, *d.Popups.Quiet.Until, d.Agents.Muted[0] = past, past, "x"
	if !c.Agents.Quiet.Until.Equal(soon) || !c.Popups.Quiet.Until.Equal(soon) || c.Agents.Muted[0] != "Codex" {
		t.Fatal("clone shares the pause or the muted list")
	}
	if !c.Agents.IsMuted("codex") || c.Agents.IsMuted("") || c.Agents.IsMuted("Claude Code") {
		t.Fatal("IsMuted")
	}
}
