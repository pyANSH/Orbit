// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"fmt"
	"os"
	"testing"
	"time"

	"orbit/internal/glass/core"
)

// The first things a user does with the installed Orbithread right after it started (an install, signing in) and right after the PC woke
// up, when the shell makes everything again: so long after its window is there the pointer goes to the notch, a click opens status, Win
// opens the launcher. It is judged by the shell's own record, with the budgets of any other opening. Off unless
// ORBIT_INSTALLED_TEST names the exe (installed.sh <folder> TestInstalledStart). It moves the pointer, and restarts the user's
// Orbithread, which goes on as it was at the end.

var startDelays = []time.Duration{0, 500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

func TestInstalledStart(t *testing.T) {
	want := os.Getenv("ORBIT_INSTALLED_TEST")
	if want == "" {
		t.Skip("ORBIT_INSTALLED_TEST isn't set")
	}
	perMonitor()
	if !visible() {
		t.Fatal("the screen is locked or off: nothing can be seen")
	}
	p := theProduct(t, want)
	if hashOf(t, p.exe) != hashOf(t, want) {
		t.Fatal("the installed Orbithread isn't this build")
	}
	mon, _ := primary()
	away := func() { procCursorSet.Call(uintptr((mon.l+mon.r)/2+137), uintptr(mon.t+(mon.b-mon.t)/3)) }
	defer p.guard(480 * time.Second)() // its check has 600 s, with the build
	p.keepStyle()
	away()
	defer func() {
		away()
		p.leave()
		if !within(20*time.Second, func() bool { return len(p.agents()) == 1 }) {
			t.Error("Orbithread doesn't run at the end")
		}
	}()
	p.quit()
	p.setStyle("float")

	notch := func(pid uint32) (r rect, ok bool) {
		l := parts(pid)
		if len(l) != 1 || l[0].r-l[0].l > 200 {
			return r, false
		}
		return l[0], true
	}
	use := func(pid uint32, when string) {
		t.Helper()
		// Who else worked in this moment: missing frames are the display's, whoever kept it from drawing them.
		was := loadNow(pid)
		defer func() { t.Logf("%s: %s", when, was.till(loadNow(pid))) }()
		n, ok := notch(pid)
		if !ok {
			t.Fatalf("%s: at rest it shows %v", when, parts(pid))
		}
		procCursorSet.Call(uintptr((n.l+n.r)/2), uintptr((n.t+n.b)/2))
		if !within(3*time.Second, func() bool { return len(parts(pid)) == 3 }) {
			t.Fatalf("%s: the pointer doesn't bring it in: %v", when, parts(pid))
		}
		time.Sleep(350 * time.Millisecond)
		l := parts(pid)
		x, y := l[len(l)-1].l+60, (l[len(l)-1].t+l[len(l)-1].b)/2
		for range 2 {
			tap(pid, x, y)
			time.Sleep(600 * time.Millisecond)
		}
		for range 2 {
			winKey(pid)
			time.Sleep(600 * time.Millisecond)
		}
		away()
		if !within(5*time.Second, func() bool { _, ok := notch(pid); return ok }) {
			t.Fatalf("%s: it doesn't go back: %v", when, parts(pid))
		}
		time.Sleep(300 * time.Millisecond)
	}
	check := func(when string, r core.PerfReport, from, to time.Time) {
		opened := 0
		for i := len(r.Interactions) - 1; i >= 0; i-- {
			it := r.Interactions[i]
			at, err := time.Parse(time.RFC3339, it.At)
			if err != nil || at.Before(from.Add(-40*time.Millisecond)) || at.After(to) {
				continue
			}
			took, done := stands(it)
			first := it.First - it.Wait
			share := 100 * float64(it.Missed) / float64(max(1, it.Frames+it.Missed))
			line := fmt.Sprintf("%s: %s %s: first frame %.0f ms, stands %.0f ms, %.0f %% of the frames missing, longest pause %.0f ms (at %.0f), longest stall %.0f ms, cold %v, %v",
				when, it.Kind, it.What, first, took, share, it.Gap, it.GapAt, it.Stall, it.Cold, it.Phases)
			t.Log(line)
			if it.Kind != "open" && it.Kind != "in" {
				continue
			}
			opened++
			// Of one opening, not of twenty: the budgets of the 95th percentile are the limit for each.
			if !done || it.First <= 0 || first > float64(core.MaxFirstFrame/time.Millisecond) || took > float64(core.MaxRest/time.Millisecond) ||
				share > core.MaxMissed || it.Gap > startGap(r.Around.Hz) || it.Cold {
				t.Errorf("over a budget: %s", line)
			}
		}
		if opened != 3 {
			t.Errorf("%s: %d openings in the record", when, opened)
		}
		for _, x := range r.Stalls {
			if at, err := time.Parse(time.RFC3339, x.At); err == nil && !at.Before(from.Add(-10*time.Second)) && !at.After(to) {
				if t.Logf("%s: stall %+v", when, x); x.Took > slowStall {
					t.Errorf("%s: the shell's thread was busy for %.0f ms in one go, at most %.0f", when, x.Took, slowStall)
				}
			}
		}
	}
	for _, d := range startDelays {
		p.step(fmt.Sprintf("%v after a start", d))
		p.quit()
		begun := time.Now()
		pid := p.start()
		for ok := false; !ok; time.Sleep(2 * time.Millisecond) {
			if _, ok = notch(pid); !ok && time.Since(begun) > 25*time.Second {
				t.Fatalf("at rest it shows %v", parts(pid))
			}
		}
		shown := time.Now()
		time.Sleep(d)
		from := time.Now()
		when := fmt.Sprintf("%v after the start (its window came after %v)", d, shown.Sub(begun).Round(time.Millisecond))
		use(pid, when)
		to := time.Now()
		p.quit()
		check(when, p.record(), from, to)
	}
	pid := p.start()
	if !within(25*time.Second, func() bool { _, ok := notch(pid); return ok }) {
		t.Fatal("it doesn't start")
	}
	time.Sleep(8 * time.Second)
	type span struct {
		when     string
		from, to time.Time
	}
	var spans []span
	for _, d := range startDelays {
		p.step(fmt.Sprintf("%v after waking up", d))
		old := shellOf(pid)
		for _, w := range old {
			if w.r.r-w.r.l == 1 && w.r.b-w.r.t == 1 {
				procPostMessage.Call(w.h, 0x7E, 32, 0)    // WM_DISPLAYCHANGE
				procPostMessage.Call(w.h, 0x218, 0x12, 0) // WM_POWERBROADCAST: awake again
			}
		}
		gone := func() bool { // every window that draws is another one
			for _, w := range shellOf(pid) {
				for _, o := range old {
					if w.shown && w.draws && w.h == o.h {
						return false
					}
				}
			}
			_, ok := notch(pid)
			return ok
		}
		if !within(8*time.Second, gone) {
			t.Fatal("it isn't made again")
		}
		time.Sleep(d)
		s := span{when: fmt.Sprintf("%v after waking up", d), from: time.Now()}
		use(pid, s.when)
		s.to = time.Now()
		spans = append(spans, s)
	}
	p.quit()
	r := p.record()
	for _, s := range spans {
		check(s.when, r, s.from, s.to)
	}
}

// startGap is core.MaxGap for one opening (ms).
func startGap(hz float64) float64 {
	return max(float64(core.MaxGap)/1e6, 2.5*1000/max(hz, 1))
}
