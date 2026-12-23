// SPDX-License-Identifier: GPL-3.0-or-later

package home

import "testing"

func TestTurnsOff(t *testing.T) {
	on, off := true, false
	cases := []struct {
		st   DeviceState
		c    Command
		want bool
	}{
		{DeviceState{}, Command{On: &off}, true},
		{DeviceState{}, Command{On: &on}, false},
		{DeviceState{On: &on}, Command{Toggle: true}, true},
		{DeviceState{On: &off}, Command{Toggle: true}, false},
		{DeviceState{}, Command{Toggle: true}, false}, // unknown: a toggle turns it on (values)
		{DeviceState{On: &on}, Command{Values: map[string]any{"switch_led": false}}, true},
		{DeviceState{On: &on}, Command{Values: map[string]any{"1": false}}, true},
		{DeviceState{On: &on}, Command{Values: map[string]any{"child_lock": false}}, false},
		{DeviceState{On: &on}, Command{Brightness: new(10)}, false},
	}
	for i, c := range cases {
		if got := TurnsOff(c.st, c.c); got != c.want {
			t.Errorf("%d: %v", i, got)
		}
	}
}
