// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"slices"
	"testing"
)

// Calls in the notch (docs/wayfinder/island-smoothness/SPEC.md 4): the call shows in each display's black card, with
// no window of its own.

// While a call rings it shows on every display; once it is answered, declined or folded it stays on the display the
// pointer was on then, even when the pointer moves on. A display that goes takes it to the pointer's.
func TestMxCallShowsWhereItRings(t *testing.T) {
	names := []string{"Built-in", "BenQ"}
	var s mxCallStay
	if got := s.where(true, names, "BenQ"); !slices.Equal(got, names) {
		t.Fatalf("ringing: %v, want every display", got)
	}
	if got := s.where(false, names, "BenQ"); !slices.Equal(got, []string{"BenQ"}) {
		t.Fatalf("answered with the pointer on the BenQ: %v", got)
	}
	if got := s.where(false, names, "Built-in"); !slices.Equal(got, []string{"BenQ"}) {
		t.Fatalf("the pointer moved on: %v, want the BenQ still", got)
	}
	if got := s.where(false, []string{"Built-in"}, "Built-in"); !slices.Equal(got, []string{"Built-in"}) {
		t.Fatalf("the BenQ went: %v", got)
	}
	if got := s.where(true, names, "BenQ"); !slices.Equal(got, names) {
		t.Fatalf("a second call rings: %v, want every display again", got)
	}
	if got := s.where(false, names, "BenQ"); !slices.Equal(got, []string{"BenQ"}) {
		t.Fatalf("… and is answered on the BenQ: %v", got)
	}
}

// A call shows everywhere while a visible pill rings and the island isn't folded.
func TestMxCallEverywhere(t *testing.T) {
	ring := mxCard{kind: mxRinging}
	onPhone := mxCard{kind: mxOnPhone}
	if !mxCallEverywhere([]mxCard{onPhone, ring}, []int{0, 1}, false) {
		t.Fatal("a second call rings: everywhere")
	}
	if mxCallEverywhere([]mxCard{ring}, []int{0}, true) {
		t.Fatal("folded while ringing: one display")
	}
	if mxCallEverywhere([]mxCard{onPhone, ring}, []int{0}, false) {
		t.Fatal("the ringing pill is hidden: one display")
	}
}

// The primary call shares the player's size. Additional calls remain
// visible, and a full-screen call leaves out the tools.
func TestMxCallCard(t *testing.T) {
	m4 := mxTuck{Area: iRect{678, 0, 834, 28}}
	r, rows := mxCallCard(m4, mxShelfWidth, []int32{64}, true)
	if r != (iRect{541, 0, 971, 243}) || !slices.Equal(rows, []iRect{{12, 0, 418, 136}}) {
		t.Fatalf("one call: %+v, rows %+v", r, rows)
	}
	r, rows = mxCallCard(m4, mxShelfWidth, []int32{64, 48}, true)
	if r != (iRect{541, 0, 971, 297}) || !slices.Equal(rows, []iRect{{12, 0, 418, 136}, {12, 142, 418, 190}}) {
		t.Fatalf("two calls: %+v, rows %+v", r, rows)
	}
	pill := mxTuck{Area: iRect{870, 0, 1050, 24}, Pill: true}
	if r, _ := mxCallCard(pill, 500, []int32{48}, false); r != (iRect{710, 0, 1210, 179}) {
		t.Fatalf("no notch, full screen: %+v", r)
	}
}

// Over a full-screen app a call still shows its card, ringing or answered, but folded wings hide there until full
// screen ends. A display the call isn't on shows none of it.
func TestMxCallOverFullScreen(t *testing.T) {
	cases := []struct {
		on, folded, quiet bool
		want              mxCallShow
	}{
		{true, false, false, mxCallShowsCard},
		{true, false, true, mxCallShowsCard},
		{true, true, false, mxCallShowsWings},
		{true, true, true, mxCallShowsNone},
		{false, false, false, mxCallShowsNone},
	}
	for _, c := range cases {
		if got := mxCallShowOn(c.on, c.folded, c.quiet); got != c.want {
			t.Errorf("on %v folded %v quiet %v: %d, want %d", c.on, c.folded, c.quiet, got, c.want)
		}
	}
}
