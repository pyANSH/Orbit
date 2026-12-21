// SPDX-License-Identifier: GPL-3.0-or-later

package speak

import "testing"

func TestSpoken(t *testing.T) {
	for in, want := range map[string]string{
		"Orbithread 4.9.2 is out.":                   "Orbithread 4 point 9 point 2 is out.",
		"Update to v2.0.3 first.":                 "Update to version 2 point 0 point 3 first.",
		"It costs $12.50 a month.":                "It costs 12 dollars 50 cents a month.",
		"Only $1 or €1.01, not £3.05.":            "Only 1 dollar or 1 euro 1 cent, not 3 pounds 5 pence.",
		"A $1,200 laptop for $5.00.":              "A 1200 dollars laptop for 5 dollars.",
		"Pi is 3.14 and it took 0.5 s.":           "Pi is 3 point 1 4 and it took 0 point 5 s.",
		"It's 2x faster, 21°C or 70 °F, at 90°.":  "It's 2 times faster, 21 degrees Celsius or 70 degrees Fahrenheit, at 90 degrees.",
		"Tools, e.g. a hammer, i.e. heavy; E.G.":  "Tools, for example a hammer, that is heavy; for example",
		"Go vs. Rust vs C++ and vs":               "Go versus Rust versus C plus plus and versus",
		"Version 2.0 is not 2.0.1, and 3x4 isn't": "Version 2 point 0 is not 2 point 0 point 1, and 3x4 isn't",
		"Meet at 4:30 PM on May 5, 2026 (25%).":   "Meet at 4:30 PM on May 5, 2026 (25%).",
		"IP 192.168.1.20":                         "IP 192 point 168 point 1 point 20",
		"Nothing to spell out in this sentence.":  "Nothing to spell out in this sentence.",
	} {
		if got := Spoken(in); got != want {
			t.Errorf("Spoken(%q) = %q, want %q", in, got, want)
		}
	}
}
