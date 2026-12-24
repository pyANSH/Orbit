// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "testing"

// A custom accent remains readable against the Island.
func TestMxLookAccent(t *testing.T) {
	l := DefaultIslandLook
	if mxLookAccent(l, true, 0x123456) != 0x123456 {
		t.Fatal("Same as Orbithread: not the fallback")
	}
	for _, c := range []uint32{0xFFD60A, 0x1E3A8A, 0x000001, 0xFFFFFF} {
		l.Accent = c
		for _, dark := range []bool{true, false} {
			body := map[bool]uint32{true: 0x1C1C1E, false: 0xF2F2F7}[dark]
			if a := mxLookAccent(l, dark, 0); contrastRatio(a, body) < 3 {
				t.Errorf("accent %06x on %06x: %06x reads at %.2f", c, body, a, contrastRatio(a, body))
			}
		}
	}
}
