// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"orbit/internal/glass/core"
)

func TestSoftwareDraws(t *testing.T) {
	warp, old, nvidia, intel := card{0x1414, 0x8c, 2}, card{0x1414, 0x8c, 0}, card{0x10de, 0x2882, 0}, card{0x8086, 0x9a49, 0}
	for _, c := range []struct {
		cards []card
		draws string
		want  bool
	}{
		{[]card{warp}, "Microsoft Hyper-V Video", true}, // GitHub's desktop
		{[]card{old}, "", true},
		{[]card{{0x1234, 1, 2}}, "", true},
		{[]card{nvidia, warp}, "Microsoft Hyper-V Video", false}, // a virtual machine that was given a card
		{[]card{warp, nvidia}, "Microsoft Basic Render Driver", false},
		{[]card{intel}, "Microsoft Basic Display Adapter", false},
		{[]card{{0x1414, 0x8d, 0}}, "", false},
		{nil, "Microsoft Hyper-V Video", true},
		{nil, "Microsoft Basic Render Driver", true},
		{nil, "Microsoft Basic Display Adapter", true},
		{nil, "NVIDIA GeForce RTX 4060", false},
		{nil, "", false},
	} {
		if got := softwareDraws(c.cards, c.draws); got != c.want {
			t.Errorf("%+v, %q: %v", c.cards, c.draws, got)
		}
	}
}

// ---- what the tests on a real desktop go by ------------------------------------------------------------

// openingOver is what is over a budget in one opening of the shell's record. Where no card draws, how many frames Windows leaves out and how long
// it pauses between two says nothing of the shell, and the first one may come as many refreshes later as cmd/orbit-shell allows it against a
// plain window. In return the shell's thread is held to one refresh, so that a frame it would itself be late for still fails.
func openingOver(it core.ActJSON, hz float64, software bool) (over []string) {
	add := func(bad bool, format string, a ...any) {
		if bad {
			over = append(over, fmt.Sprintf(format, a...))
		}
	}
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	every := 1000 / max(hz, 1)
	first, rest := ms(core.MaxFirstFrame), ms(core.MaxRest)
	if software {
		first += 2 * every
		add(it.Stall > every, "the shell's thread was busy for %.1f ms, at most %.1f", it.Stall, every)
	} else {
		share := 100 * float64(it.Missed) / float64(max(1, it.Frames+it.Missed))
		add(share > core.MaxMissed, "%.0f %% of the frames are missing", share)
		add(it.Gap > max(ms(core.MaxGap), 2.5*every), "a pause of %.0f ms", it.Gap)
	}
	add(it.First <= 0 || it.First > first, "the first frame after %.0f ms, at most %.0f", it.First, first)
	add(it.Rest <= 0 || it.Rest > rest, "it stands after %.0f ms", it.Rest)
	add(it.Whole <= 0 || it.Whole > rest, "it is whole after %.0f ms", it.Whole)
	add(it.Cold, "it wasn't made ahead")
	return over
}

// leftAfter is how much is still to be seen of something that sinks by a spring and shows high px at rest, a while after it was seen off px down.
func leftAfter(s core.Spring, off float64, while time.Duration, high float64) float64 {
	at := time.Duration(0)
	for v := s.From; v-s.From < off && at < s.Settle(1); at += time.Millisecond {
		v, _ = s.At(at)
	}
	v, _ := s.At(at + while)
	return max(0, high-(v-s.From))
}

func TestLeftAfter(t *testing.T) {
	s := core.FeelClose.Spring(700, 800)
	for _, c := range []struct {
		off      float64
		while    time.Duration
		min, max float64
	}{
		{0, 0, 76, 77},                         // it hasn't moved
		{41, 0, 30, 36},                        // as it was seen
		{41, 17 * time.Millisecond, 10, 25.6},  // a quick look later
		{41, 100 * time.Millisecond, 0, 0},     // a slow one: it is gone
		{0, 10 * time.Millisecond, 60, 77},     // vanished as it set off: a jump
		{5, 17 * time.Millisecond, 25.7, 72.1}, // and here
	} {
		if got := leftAfter(s, c.off, c.while, 77); got < c.min || got > c.max {
			t.Errorf("%v px down, %v later: %.1f px left", c.off, c.while, got)
		}
	}
}

func TestOpeningOver(t *testing.T) {
	good := core.ActJSON{First: 30, Rest: 320, Whole: 330, Stall: 2, Frames: 18, Missed: 2, Gap: 30}
	with := func(f func(*core.ActJSON)) core.ActJSON { it := good; f(&it); return it }
	for name, c := range map[string]struct {
		it             core.ActJSON
		card, software string // a part of what it says, "" for nothing
	}{
		"good":              {good, "", ""},
		"missing":           {with(func(it *core.ActJSON) { it.Missed = 11 }), "missing", ""},
		"a pause":           {with(func(it *core.ActJSON) { it.Gap = 47 }), "pause", ""},
		"first a bit late":  {with(func(it *core.ActJSON) { it.First = 60 }), "first", ""},
		"first late":        {with(func(it *core.ActJSON) { it.First = 90 }), "first", "first"},
		"no first":          {with(func(it *core.ActJSON) { it.First = 0 }), "first", "first"},
		"stands late":       {with(func(it *core.ActJSON) { it.Rest = 451 }), "stands", "stands"},
		"never stands":      {with(func(it *core.ActJSON) { it.Rest = 0 }), "stands", "stands"},
		"whole late":        {with(func(it *core.ActJSON) { it.Whole = 451 }), "whole", "whole"},
		"cold":              {with(func(it *core.ActJSON) { it.Cold = true }), "ahead", "ahead"},
		"the thread's busy": {with(func(it *core.ActJSON) { it.Stall = 20 }), "", "busy"},
	} {
		for software, want := range map[bool]string{false: c.card, true: c.software} {
			over := strings.Join(openingOver(c.it, 60, software), "; ")
			if want == "" && over != "" || !strings.Contains(over, want) {
				t.Errorf("%s, in software %v: %q, want %q", name, software, over, want)
			}
		}
	}
}
