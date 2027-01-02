// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/glass/core"
)

// What the user opens is in the record, with its first frame and the time until it stands, and in the file when the shell ends.
// Nothing that the shell shows is in either.
func TestRecordOfOpening(t *testing.T) {
	screenOn(t)
	dir := t.TempDir()
	st := quietDemo()
	st.Notices[0].Title, st.Notices[0].Text = "SECRET-title", "SECRET-text"
	st.Apps[0].Name = "SECRET-app"
	s, _ := openReal(t, core.Settings{Style: core.Float, Dir: dir}, st)
	time.Sleep(time.Second)
	for range 2 {
		s.Toggle(core.PanelStatus)
		time.Sleep(700 * time.Millisecond)
	}
	r := s.Perf()
	var open, shut *core.ActJSON
	for i := range r.Interactions {
		switch it := &r.Interactions[i]; it.Kind + " " + it.What {
		case "open status":
			open = it
		case "close status":
			shut = it
		}
	}
	if open == nil || shut == nil {
		t.Fatalf("in the record: %+v", r.Interactions)
	}
	drew := 10
	if drawnInSoftware(t, "how many of the opening's frames Windows drew. That all are counted, drawn or missing, is") {
		drew = 1
	}
	if open.First <= 0 || open.First > 100 || open.Rest < 150 || open.Rest > 450 || open.Whole < open.Rest || open.Frames < drew || open.Frames+open.Missed < 10 || open.By != "agent" {
		t.Errorf("opened: %+v", open)
	}
	// The frames it counts are the display's: as many as there is time for between the first and the last.
	if room := (open.Rest - open.First) * r.Around.Hz / 1000; math.Abs(float64(open.Frames+open.Missed)-room) > room/4+2 || open.Gap <= 0 || open.Cut != 0 {
		t.Errorf("%d frames and %d missing in %.0f ms at %v Hz, the longest %v ms", open.Frames, open.Missed, open.Rest-open.First, r.Around.Hz, open.Gap)
	}
	if shut.First <= 0 || shut.Rest < 50 || shut.Rest > 350 {
		t.Errorf("closed: %+v", shut)
	}
	if r.Openings < 1 || r.OpensIn < 150 || r.Calls["update"].Count == 0 || r.Calls["state"].Count == 0 {
		t.Errorf("%+v", r)
	}
	if _, build := windowsBuild(); build >= 22000 && r.Around.FramesBy != "screen" {
		t.Errorf("Windows says what the screen got, and frames are counted by %q", r.Around.FramesBy)
	}
	if slow := slowerScreens(refreshPeriod()); r.Around.FramesBy == "pace" && len(slow) > 0 && (r.Around.CountsMs == 0 || r.Around.CountsMs > 1.5*1000/r.Around.Hz) {
		t.Errorf("a screen at %v beside this one at %v Hz, and Windows goes on every %v ms", slow, r.Around.Hz, r.Around.CountsMs)
	}
	a := r.Around
	if a.CPU == "" || a.Cores < 1 || len(a.Graphics) == 0 || a.Draws == "" || a.Hz < 20 || a.Scale < 100 || a.Glass == "" || a.GlassWhy == "" || a.Style != "float" || a.MemoryMB < 1 || a.HeapMB <= 0 || !strings.Contains(a.Screen, "x") {
		t.Errorf("around it: %+v", a)
	}
	s.Close()
	b, err := os.ReadFile(filepath.Join(dir, perfFile))
	if err != nil {
		t.Fatal(err)
	}
	var kept core.PerfReport
	if err := json.Unmarshal(b, &kept); err != nil || kept.Openings != r.Openings {
		t.Errorf("the file: %v, %d openings", err, kept.Openings)
	}
	if strings.Contains(string(b), "SECRET") {
		t.Error("the record has something in it that the shell shows")
	}
}

// A slower screen beside the shell's: no opening is judged before it is known whose time Windows keeps, nor when it is the
// other one's.
func TestCountsHere(t *testing.T) {
	const hz240, hz75 = 4167 * time.Microsecond, 13333 * time.Microsecond
	defer func(a func(time.Duration) []time.Duration, b func(time.Duration, *atomic.Bool) []time.Duration) {
		slowerScreens, framesAtRest = a, b
	}(slowerScreens, framesAtRest)
	screens, looks, asked := []time.Duration{hz75}, []time.Duration(nil), 0
	slowerScreens = func(time.Duration) []time.Duration { return screens }
	framesAtRest = func(time.Duration, *atomic.Bool) []time.Duration { asked++; return looks }
	s := &Shell{}
	is := func(what string, stands, want bool, times int) {
		t.Helper()
		if got := s.countsHere(hz240, stands, &atomic.Bool{}); got != want || asked != times {
			t.Errorf("%s: %v after %d looks", what, got, asked)
		}
	}
	is("closed before it stood", false, false, 0)
	looks = slices.Repeat([]time.Duration{hz240}, restLooks-1)
	is("closed while it was looked at", true, false, 1)
	looks = slices.Repeat([]time.Duration{hz240}, restLooks)
	is("this screen's", true, true, 2)
	is("known", false, true, 2)
	looks = slices.Repeat([]time.Duration{hz75}, restLooks)
	s.newScreens()
	is("the other one's", true, false, 3)
	is("known", true, false, 3)
	screens = nil
	s.newScreens()
	is("one screen", false, true, 3)
	if c := s.counts.Load(); c == nil || c.every != 0 {
		t.Errorf("%+v", c)
	}
}

// Every stop of the thread is booked, on what it was busy with.
func TestRecordOfStall(t *testing.T) {
	s, h := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	// Only the turn that hears of the battery stops. The panels that are made ahead ask for scenes too, and the record keeps the 20 longest stops.
	eventually(t, "all is made ahead", func() (ok bool) {
		s.wait(func() { ok = !s.warmed.IsZero() && s.alarms.at[timerWarm] == 0 })
		return ok
	})
	draw, slept := s.opt.Scene, false
	s.wait(func() {
		s.opt.Scene = func(a core.Settings, b core.Screen, c core.State, d core.UI) core.Frame {
			if !slept && c.Battery != nil && c.Battery.Percent == 7 {
				slept = true
				time.Sleep(200 * time.Millisecond)
			}
			return draw(a, b, c, d)
		}
	})
	h.change(func(st *core.State) { st.Battery = &core.Battery{Percent: 7} })
	var stalls []core.StallJSON
	eventually(t, "200 ms of the scene, in a turn for the state", func() bool {
		stalls = s.Perf().Stalls
		return slices.ContainsFunc(stalls, func(x core.StallJSON) bool {
			return x.Phase == "scene" && x.Turn == "state" && x.Took >= 199 && // a sleep may end a little early by the other clock
				x.CPU < 150
		})
	})
	if t.Failed() {
		t.Logf("the record has %+v", stalls)
	}
}

// The lock that others hold is named.
func TestRecordOfLock(t *testing.T) {
	s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	s.do(func() {
		go func() { s.mu.Lock(); time.Sleep(50 * time.Millisecond); s.mu.Unlock() }()
		time.Sleep(10 * time.Millisecond)
		s.lock()
		s.mu.Unlock()
	})
	eventually(t, "the wait", func() bool {
		for _, x := range s.Perf().Stalls {
			if x.Phases["lock"] >= 30 {
				return true
			}
		}
		return false
	})
}

// A host that says "changed" without a difference costs no frame.
func TestNothingChanged(t *testing.T) {
	s, h := openReal(t, core.Settings{Style: core.Float}, quietDemo())
	time.Sleep(200 * time.Millisecond)
	count := func() int { return s.Perf().Calls["update"].Count }
	before := count()
	for range 10 {
		h.change(func(st *core.State) { st.Now = st.Now.Add(time.Second) })
		time.Sleep(40 * time.Millisecond)
	}
	if n := count() - before; n > 1 { // the minute may turn
		t.Errorf("%d frames for nothing", n)
	}
	h.change(func(st *core.State) { st.Volume.Value = 0.11 })
	eventually(t, "a real change", func() bool { return count() > before })
}

// Timers come when they are due, not up to 16 ms later, and the next one too.
func TestAlarmsInTime(t *testing.T) {
	s, _ := openReal(t, core.Settings{Style: core.Hub}, quietDemo())
	time.Sleep(time.Second) // all is made ahead
	late := []time.Duration{}
	for range 12 {
		due := make(chan time.Duration, 1)
		s.wait(func() { s.timer(timerDwell, 21*time.Millisecond); due <- s.alarms.at[timerDwell] })
		at := <-due
		for {
			fired := false
			s.wait(func() { fired = s.alarms.at[timerDwell] == 0 })
			if fired {
				break
			}
			time.Sleep(200 * time.Microsecond)
		}
		late = append(late, clock()-at)
	}
	if d := core.Percentile(late, 50); d > 4*time.Millisecond {
		t.Errorf("half of them later than %v", d)
	}
}

// Lighter glass is chosen and given back while the shell runs.
func TestChosenLight(t *testing.T) {
	set := core.Settings{Style: core.Float}
	s, _ := openReal(t, set, quietDemo())
	if s.env.opaque {
		t.Skip("Windows' transparency effects are off")
	}
	for _, light := range []bool{true, false, true} {
		set.Light = light
		s.Set(set)
		blur := false
		s.wait(func() { s.toggle(core.PanelLauncher); blur = s.surfacesBlur(); s.toggle(core.PanelLauncher) })
		if blur == light {
			t.Errorf("light %v, and blurred %v", light, blur)
		}
		if a := s.Perf().Around; (a.Glass == "tint") != light || light && a.GlassWhy != "chosen in the settings" {
			t.Errorf("light %v: %s, %s", light, a.Glass, a.GlassWhy)
		}
	}
}

// With the display off DwmFlush returns at once: nothing of that counts as frames, or a slow PC would be judged fast.
func TestDark(t *testing.T) {
	d := dark{refresh: 16 * time.Millisecond}
	for range 40 { // one late frame makes the next one short
		if d.is(26*time.Millisecond) || d.is(2*time.Millisecond) {
			t.Fatal("a display that is on")
		}
	}
	off := false
	for range 20 {
		off = d.is(60 * time.Microsecond)
	}
	if !off {
		t.Error("a display that is off")
	}
}
