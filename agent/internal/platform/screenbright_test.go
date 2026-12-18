// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"math"
	"testing"
)

func TestDDCPackets(t *testing.T) {
	if got := ddcGet(0x10); string(got) != "\x82\x01\x10\xfd" {
		t.Errorf("get brightness: % x", got)
	}
	if got := ddcSet(0x10, 50); string(got) != "\x84\x03\x10\x00\x32\x9a" {
		t.Errorf("set brightness to 50: % x", got)
	}
	// An LG's answer: brightness 23 of 100.
	r := []byte{0x6E, 0x88, 0x02, 0x00, 0x10, 0x00, 0x00, 0x64, 0x00, 0x17, 0}
	sum := byte(0x50)
	for _, b := range r[:10] {
		sum ^= b
	}
	r[10] = sum
	if cur, max, ok := ddcReply(r, 0x10); !ok || cur != 23 || max != 100 {
		t.Errorf("reply: %d of %d, %v", cur, max, ok)
	}
	if _, _, ok := ddcReply(r, 0x12); ok {
		t.Error("an answer about another feature was taken")
	}
	// What a USB-C to HDMI cable's converter gave instead of an answer.
	if _, _, ok := ddcReply([]byte{0x41, 0x42, 0x43, 0x31, 0x32, 0x33, 0x34, 0x0a, 0x20, 0, 0}, 0x10); ok {
		t.Error("a converter's leftovers were taken as an answer")
	}
	r[9] = 0x18
	if _, _, ok := ddcReply(r, 0x10); ok {
		t.Error("an answer with a wrong checksum was taken")
	}
}

func TestBrightSteps(t *testing.T) {
	for _, c := range []struct{ cur, max, steps, want int }{
		{23, 100, 1, 29}, {23, 100, -1, 17}, {3, 100, -1, 0}, {98, 100, 1, 100}, {5, 10, 1, 6}, {0, 0, 1, 0}, {50, 100, 4, 74},
	} {
		if got := brightDDCStep(c.cur, c.max, c.steps); got != c.want {
			t.Errorf("%d of %d by %d: %d, want %d", c.cur, c.max, c.steps, got, c.want)
		}
	}
	if got := brightLevelStep(0.2, -3, brightSoftMin); got != brightSoftMin {
		t.Errorf("software dimming went below its floor: %v", got)
	}
	if got := brightLevelStep(0.5, 1, 0); math.Abs(got-0.5625) > 1e-9 {
		t.Errorf("one step up from a half: %v", got)
	}
	if got := brightLevelStep(0.97, 2, 0); got != 1 {
		t.Errorf("past full: %v", got)
	}
}

func TestEDIDIdent(t *testing.T) {
	// A BenQ GW2490's first bytes, as read over its cable.
	e := []byte{0x00, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x00, 0x09, 0xd1, 0xf7, 0x78, 0x34, 0x12, 0x00, 0x00}
	v, m, s, ok := edidIdent(e)
	if !ok || v != 0x9d1 || m != 0x78f7 || s != 0x1234 {
		t.Errorf("vendor %x model %x serial %x, %v", v, m, s, ok)
	}
	if _, _, _, ok := edidIdent(e[:8]); ok {
		t.Error("half an EDID was taken")
	}
}
