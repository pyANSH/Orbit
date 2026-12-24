// SPDX-License-Identifier: GPL-3.0-or-later

package audio

import "testing"

func TestPCCaptureProgress(t *testing.T) {
	var p pcProgress
	for range 60 {
		if p.check(0) || p.stable {
			t.Fatal("idle polling counted as failure or sustained delivery")
		}
	}
	for range 5 {
		p.packet(make([]byte, 4))
		if p.check(480) {
			t.Fatal("silent packets made progress")
		}
	}
	if !p.stable || p.frames != 5 || p.silent != 5 {
		t.Fatalf("silent delivery: %+v", p)
	}
	p.packet([]byte{0, 1, 0, 0, 0, 0, 0, 0})
	if p.frames != 7 || p.silent != 6 || p.check(0) {
		t.Fatalf("mixed packet: %+v", p)
	}
	if p.check(480) || p.check(480) || p.check(0) {
		t.Fatal("transient backlog triggered restart")
	}
	if p.check(480) || p.check(480) || !p.check(480) {
		t.Fatal("packets kept waiting for three checks without a single read")
	}
}

// An endpoint peak with no packets (or only zeros) is diagnostic. It
// cannot establish that a particular application was meant to be audible.
func TestPCMeterWindows(t *testing.T) {
	var p pcProgress
	for _, w := range []struct {
		known, peak bool
		pcm         []byte
	}{
		{false, false, nil}, {true, false, nil}, {true, true, nil},
		{true, true, make([]byte, 4)}, {true, true, []byte{0, 1, 0, 0}},
		{true, true, nil}, {true, true, nil}, {true, true, nil},
	} {
		p.packet(w.pcm)
		p.meter(w.known, w.peak)
		if p.check(0) {
			t.Fatal("meter mismatch triggered recovery")
		}
	}
	if p.unknown != 1 || p.quiet != 1 || p.peakEmpty != 4 || p.peakSilent != 1 || p.peakSignal != 1 {
		t.Fatalf("meter windows: %+v", p)
	}
}
