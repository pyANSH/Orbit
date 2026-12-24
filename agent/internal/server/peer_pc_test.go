// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"testing"

	"orbit/internal/model"
	"orbit/internal/sharemouse"
)

type wheelSink struct {
	sharemouse.Sink
	whole [][2]float64
}

func (w *wheelSink) Wheel(dx, dy float64) { w.whole = append(w.whole, [2]float64{dx, dy}) }

type fineWheelSink struct {
	wheelSink
	fine [][2]float64
}

func (w *fineWheelSink) WheelFine(dx, dy float64) { w.fine = append(w.fine, [2]float64{dx, dy}) }

// The scroll speed counts once for the wheel and for smooth scrolling, on a device that takes the latter and on one
// that doesn't; it is kept, and one out of range is refused.
func TestShareScrollSpeed(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	e := newEnv(t, nil)
	st := e.srv.smState()
	put := func(body string) int { return e.req("PUT", "/api/sharemouse", local, "s", body).Code }
	set := func(want int32) {
		t.Helper()
		e.srv.shareReconcile(t.Context(), false)
		if k := st.scroll.Load(); k != want {
			t.Fatalf("speed %v, want %v", k, want)
		}
	}
	set(100)
	for _, bad := range []string{`{"scroll":0}`, `{"scroll":24}`, `{"scroll":401}`} {
		if c := put(bad); c != 400 {
			t.Errorf("%s: %d", bad, c)
		}
	}
	if c := put(`{"scroll":250}`); c != 200 || e.cfg.Get().ShareMouse.Scroll != 250 || e.srv.smView().Scroll != 250 {
		t.Fatalf("%d, kept %d", c, e.cfg.Get().ShareMouse.Scroll)
	}
	set(250)
	pc, phone := &fineWheelSink{}, &wheelSink{}
	for _, sink := range []sharemouse.Sink{pc, phone} {
		o := osSink{Sink: sink, scroll: &st.scroll}
		o.Wheel(0, -2)
		o.WheelFine(0.4, 0)
	}
	if len(pc.whole) != 1 || pc.whole[0] != [2]float64{0, -5} || len(pc.fine) != 1 || pc.fine[0] != [2]float64{1, 0} {
		t.Errorf("PC: %v, smooth %v", pc.whole, pc.fine)
	}
	if len(phone.whole) != 2 || phone.whole[0] != [2]float64{0, -5} || phone.whole[1] != [2]float64{1, 0} {
		t.Errorf("phone: %v", phone.whole)
	}
}

// The keys a Mac's capture sends onto each kind of shared-mouse target are what platform.ShareTargetOS made of the
// device's raw OS before compat: Command as Ctrl for any device but a Mac, Windows' shortcuts for Windows only.
// Other hosts' captures ignore them, and their profiles leave them off.
func TestShareKeys(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	for _, c := range []struct {
		kind, os  string
		ctrl, win bool
	}{
		{"pc", "darwin", false, false}, {"laptop", "macOS", false, false}, {"pc", "windows", true, true},
		{"pc", "Windows", true, true}, {"server", "linux", true, false}, {"phone", "android", true, false},
		{"pc", "", true, false}, {"phone", "", true, false},
	} {
		goos = "darwin"
		k := shareKeys(model.Device{Kind: c.kind, OS: c.os})
		if k.CtrlForCommand != c.ctrl || k.WindowsShortcuts != c.win {
			t.Errorf("Mac → %s/%s: %+v", c.kind, c.os, k)
		}
		for _, g := range []string{"windows", "linux"} {
			goos = g
			if k := shareKeys(model.Device{Kind: c.kind, OS: c.os}); k.CtrlForCommand || k.WindowsShortcuts {
				t.Errorf("%s → %s/%s: %+v", g, c.kind, c.os, k)
			}
		}
	}
}
