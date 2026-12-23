// SPDX-License-Identifier: GPL-3.0-or-later

package orbitsaver

import "testing"

func TestLink(t *testing.T) {
	type step struct {
		orbit, byLink, sys bool
		wantOrbit, wantSys Act
	}
	run := func(name string, steps []step) {
		t.Helper()
		var l Link
		for i, s := range steps {
			o, y := l.Step(s.orbit, s.byLink, s.sys)
			if o != s.wantOrbit || y != s.wantSys {
				t.Errorf("%s step %d: got %v %v, want %v %v", name, i, o, y, s.wantOrbit, s.wantSys)
			}
		}
	}
	run("first reading only remembers", []step{{true, false, false, Keep, Keep}, {true, false, false, Keep, Keep}})
	run("Orbit first turns the system's on, then the system's off with it", []step{
		{false, false, false, Keep, Keep},
		{true, false, false, Keep, TurnOn},
		{true, false, true, Keep, Keep}, // the system's own switch, seen: no echo
		{false, false, true, Keep, TurnOff},
		{false, false, false, Keep, Keep},
	})
	run("the system's first turns Orbit's on, and off with it", []step{
		{false, false, false, Keep, Keep},
		{false, false, true, TurnOn, Keep},
		{true, true, true, Keep, Keep},
		{true, true, false, TurnOff, Keep},
		{false, false, false, Keep, Keep},
	})
	run("one turned on by hand stays when the other goes off", []step{
		{false, false, false, Keep, Keep},
		{false, false, true, TurnOn, Keep},
		{true, false, true, Keep, Keep}, // switched on by hand over the link's: no longer the link's
		{true, false, false, Keep, Keep},
	})
	run("the system's on by hand stays when Orbit's goes off", []step{
		{true, false, true, Keep, Keep},
		{false, false, true, Keep, Keep},
	})
	run("both on together: nothing to do", []step{{false, false, false, Keep, Keep}, {true, false, true, Keep, Keep}})
	run("on WhySystem at start with the system's off: off", []step{{true, true, false, TurnOff, Keep}, {false, false, false, Keep, Keep}})

	// a failed switch: the next reading isn't taken for a change
	var l Link
	l.Step(false, false, false)
	if _, y := l.Step(true, false, false); y != TurnOn {
		t.Fatal("want the system's on")
	}
	l.Failed(false)
	if o, y := l.Step(true, false, false); o != Keep || y != Keep {
		t.Fatalf("after a failure: %v %v", o, y)
	}
}
