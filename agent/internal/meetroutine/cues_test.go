// SPDX-License-Identifier: GPL-3.0-or-later

package meetroutine

import "testing"

func TestCue(t *testing.T) {
	for _, c := range []struct {
		line string
		want string
	}{
		{"This button is broken", "broken"},
		{"Issue: the total is wrong", "issue"},
		{"I don't like the spacing, it looks ugly", "ugly"},
		{"the save button doesn’t work at all", "doesn’t work"},
		{"Search is NOT WORKING", "is not working"},
		{"it crashed when I clicked", "crashed"},
		{"there are two bugs here", "bugs"},
		{"this should be blue", "should be"},
		{"I expected a confirmation", "expected"},
		{"the logo is missing", "missing"},
		{"mark this please", "mark this"},
		{"take a screenshot", "screenshot"},
		{"errors everywhere", "errors"},
	} {
		got, ok := Cue(c.line)
		if !ok || got != c.want {
			t.Errorf("%q: got %q %v, want %q", c.line, got, ok, c.want)
		}
	}
	for _, line := range []string{"Now I open the settings page", "the debugger shows it", "an erroneous", "wrongly", "issuer", "crashpad", ""} {
		if got, ok := Cue(line); ok {
			t.Errorf("%q: a cue %q", line, got)
		}
	}
}
