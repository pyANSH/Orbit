// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"testing"
	"time"
)

// A pointer move takes the displays kept from the last one, a monitor that isn't among them makes them read again,
// and one that isn't there then is gone. Nothing is posted.
func TestInputDisplaysKept(t *testing.T) {
	mons, err := Monitors()
	if err != nil {
		t.Skipf("no display here: %v", err)
	}
	inputState.Lock()
	defer inputState.Unlock()
	defer func() { inputState.displays, inputState.displaysAt = nil, time.Time{} }()

	fake := macDisplay{id: 1, bounds: macRect{W: 123, H: 77}, pixW: 246, pixH: 154}
	other := monitorsOf([]macDisplay{fake})[0]
	keep := func(at time.Time) { inputState.displays, inputState.displaysAt = []macDisplay{fake}, at }

	keep(time.Now())
	if d, err := inputDisplayOf(other); err != nil || d != fake {
		t.Errorf("kept displays: got %+v, %v", d, err)
	}
	if ds, err := inputDisplays(inputDisplaysKeep); err != nil || len(ds) != 1 || ds[0] != fake {
		t.Errorf("kept displays were read again: %+v, %v", ds, err)
	}
	keep(time.Now().Add(-inputDisplaysKeep))
	if ds, err := inputDisplays(inputDisplaysKeep); err != nil || len(ds) != len(mons) || ds[0] == fake {
		t.Errorf("old displays were used: %+v, %v", ds, err)
	}
	m := mons[len(mons)-1]
	keep(time.Now())
	inputState.displays = nil // not fake: displayOf finds a display by its place alone too, and a lone one is always at 0, 0
	if d, err := inputDisplayOf(m); err != nil || d.pixW != m.Width || d.pixH != m.Height {
		t.Errorf("a monitor that came since: got %+v, %v", d, err)
	}
	if _, err := inputDisplayOf(Monitor{Index: 77, X: 987654, Y: 1, Width: 3, Height: 3}); err == nil {
		t.Error("a monitor that isn't there was found")
	}
}
