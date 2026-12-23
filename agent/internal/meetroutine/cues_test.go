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
		{"the header is glitchy", "glitchy"},
		{"why is this so slow", "why is"},
		{"it is supposed to open the cart", "supposed to"},
		{"no issue there, but this crashed", "crashed"},
		{"No, this is broken", "broken"},
		{"yeh total galat hai", "galat"},
		{"button kaam nahin kar rahi", "kaam nahin kar rahi"},
		{"search chal nhi raha", "chal nhi raha"},
		{"यह बटन काम नहीं कर रहा", "काम नहीं कर रहा"},
		{"ये ग़लत है", "गलत"},
		{"login mein dikkat hai", "dikkat"},
		{"issue hai na", "issue"},
	} {
		got, ok := Cue(c.line)
		if !ok || got != c.want {
			t.Errorf("%q: got %q %v, want %q", c.line, got, ok, c.want)
		}
	}
	for _, line := range []string{"Now I open the settings page", "the debugger shows it", "an erroneous", "wrongly", "issuer", "crashpad", "",
		"no issues so far", "not a bug", "there's no problem", "nothing is wrong", "I don't see any errors",
		"it never crashed", "koi dikkat nahi hai", "galat nahi hai", "कोई दिक्कत नहीं", "the tissue box"} {
		if got, ok := Cue(line); ok {
			t.Errorf("%q: a cue %q", line, got)
		}
	}
}
