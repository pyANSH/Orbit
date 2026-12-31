// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"math"
	"testing"
	"time"
)

// runs gives when the spring's value stays within 1 % of the way, how far it swings past and how often it does by more
// than that 1 %. It looks at every tenth of a millisecond instead of trusting Settle.
func runs(s Spring) (settled time.Duration, over float64, swings int) {
	way := s.To - s.From
	out := false
	for d := time.Duration(0); d < 2*time.Second; d += 100 * time.Microsecond {
		v, _ := s.At(d)
		off := (v - s.To) / way
		if math.Abs(off) > 0.01 {
			settled = d
		}
		over = math.Max(over, off)
		if past := off > 0.01; past != out {
			if out = past; past {
				swings++
			}
		}
	}
	return settled, over, swings
}

func TestMotion(t *testing.T) {
	for _, c := range []struct {
		name   string
		f      Feel
		limit  time.Duration
		bounce bool
	}{
		{"open", FeelOpen, MaxOpenSettle, true},
		{"move", FeelMove, MaxSmallSettle, true},
		{"press", FeelPress, MaxSmallSettle, true},
		{"close", FeelClose, MaxCloseSettle, false},
		{"scroll", FeelScroll, MaxSmallSettle, false},
	} {
		for _, way := range [][2]float64{{0.3, 1}, {500, 20}} {
			s := c.f.Spring(way[0], way[1])
			at, over, swings := runs(s)
			t.Logf("%s: settled after %v, %.1f %% too far", c.name, at, over*100)
			if at > c.limit {
				t.Errorf("%s settles after %v, at most %v", c.name, at, c.limit)
			}
			if c.bounce && (over < MinOvershoot || over > MaxOvershoot || swings != 1) {
				t.Errorf("%s swings %.1f %% too far, %d times", c.name, over*100, swings)
			}
			if !c.bounce && over > 1e-6 {
				t.Errorf("%s swings %.2f %% too far", c.name, over*100)
			}
			// It sets off at once: a 60 Hz screen's second frame shows a movement.
			if v, _ := s.At(2 * time.Second / 60); math.Abs(v-s.From) < 0.1*math.Abs(s.To-s.From) {
				t.Errorf("%s: after two frames only from %v to %v", c.name, s.From, v)
			}
		}
	}
	if a, _, _ := runs(FeelClose.Spring(1, 0)); a >= FeelOpen.Spring(0, 1).Settle(0.01) {
		t.Error("closing is no faster than opening")
	}
	// A panel as big as the screen still rests, within one px, in time.
	if d := FeelOpen.Spring(0, 800).Settle(1); d > MaxOpenSettle {
		t.Errorf("800 px take %v", d)
	}
	for _, d := range []time.Duration{FadeOpen, FadeIn, FadeOut, FadeStill, FadeThumb} {
		if d > MaxSmallSettle/2 {
			t.Errorf("a fade of %v", d)
		}
	}
	if FadeClose > MaxCloseSettle || FeelOpen.Spring(0, 800).Settle(1)+FadeThumb > MaxRest {
		t.Error("the fades outlast the movement")
	}
	if FadeHead < 0.1 || FadeHead > 0.4 {
		t.Errorf("a fade from %v: its first frame shows nothing, or it is no fade", FadeHead)
	}
}
