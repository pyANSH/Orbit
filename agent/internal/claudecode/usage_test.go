// SPDX-License-Identifier: GPL-3.0-or-later

package claudecode

import (
	"testing"
	"time"
)

func TestParseUsage(t *testing.T) {
	now := time.Date(2026, 12, 29, 4, 40, 0, 0, time.UTC)
	got := parseUsage(`You are currently using your subscription to power your Claude Code usage

Current session: 10% used · 4h 33m of 5h · resets Dec 29 at 10:40am (UTC)
Current week (all models): 27% used · day 5 of 7 · resets Jan 1, 2027 at 6pm (UTC)
Current week (Fable): 0% used · resets Dec 31 at 10:30pm (UTC)
Current week (Opus): 3% used · resets Jan 2 at 10:30pm (UTC)

What's contributing to your usage?
  76%  Start fresh when you switch tasks`, now)
	want := []UsageWindow{
		{"5h", "5 hours", 10, time.Date(2026, 12, 29, 10, 40, 0, 0, time.UTC)},
		{"week", "Week", 27, time.Date(2027, 1, 1, 18, 0, 0, 0, time.UTC)},
		{"opus", "Opus week", 3, time.Date(2027, 1, 2, 22, 30, 0, 0, time.UTC)},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if g := got[i]; g.ID != want[i].ID || g.Label != want[i].Label || g.Used != want[i].Used || !g.Resets.Equal(want[i].Resets) {
			t.Errorf("got %+v, want %+v", g, want[i])
		}
	}
	for _, s := range []string{"Total cost: $0", "Current session: 0% used"} { // an API key; nothing running
		if l := parseUsage(s, now); len(l) != 0 {
			t.Errorf("%q: %+v", s, l)
		}
	}
	if at, ok := usageReset("3am", "UTC", now); !ok || !at.Equal(time.Date(2026, 12, 30, 3, 0, 0, 0, time.UTC)) {
		t.Errorf("a time alone: %v %v", at, ok)
	}
}
