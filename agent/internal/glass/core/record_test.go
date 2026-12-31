// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const msec = time.Millisecond

func TestWorkBooksPhases(t *testing.T) {
	now := time.Duration(0)
	w := Work{Now: func() time.Duration { return now }}
	if w.Enter(PhaseInk); w.On() {
		t.Error("a phase outside a turn starts one")
	}
	was := w.Begin()
	now += 2 * msec
	in := w.Enter(PhaseDiff)
	now += 3 * msec
	ink := w.Enter(PhaseInk)
	now += 5 * msec
	if w.Enter(ink); ink != PhaseDiff {
		t.Errorf("ink was entered from %v", ink)
	}
	now += 7 * msec
	// Windows calls back in the middle: its own work, and back to the phase that was on.
	back := w.Begin()
	if w.Outer() {
		t.Error("a turn in a turn is the outer one")
	}
	now += 11 * msec
	w.Enter(PhaseWindows)
	now += 13 * msec
	if w.End(back) {
		t.Error("the inner turn ended the outer one")
	}
	now += 17 * msec
	w.Enter(in)
	w.Enter(PhaseIdle) // a menu is open
	now += time.Hour
	if !w.End(was) {
		t.Error("the outer turn doesn't end")
	}
	got := w.Spent()
	want := Spent{PhaseOther: 13 * msec, PhaseDiff: 27 * msec, PhaseInk: 5 * msec, PhaseWindows: 13 * msec, PhaseIdle: time.Hour}
	if got != want {
		t.Errorf("%v, want %v", got, want)
	}
	if got.Total() != 58*msec || got.Worst() != PhaseDiff {
		t.Errorf("total %v, worst %v", got.Total(), got.Worst())
	}
	w.End(w.Begin())
	if s := w.Spent(); s.Total() != 0 {
		t.Errorf("the next turn begins with %v", s)
	}
}

func TestPhaseNames(t *testing.T) {
	seen := map[string]bool{}
	for p := range phases {
		if n := p.String(); n == "" || seen[n] {
			t.Errorf("phase %d is called %q", p, n)
		} else if seen[n] = true; p != PhaseIdle && causes[n] == "" {
			t.Errorf("%s has no words for people", n)
		}
	}
}

var noon = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

func opened(first, rest time.Duration) Interaction {
	return Interaction{At: noon, Kind: "open", What: PanelLauncher, By: "click", First: first, Rest: rest, Whole: rest, Frames: 60}
}

func TestRecorderKeepsTheLast(t *testing.T) {
	r := NewRecorder(noon)
	for i := range keepActs + 50 {
		r.Interaction(opened(time.Duration(i+1)*100*time.Microsecond, 200*msec))
	}
	out := r.Report(noon)
	if len(out.Interactions) != keepActs || out.Interactions[0].First != 25 || out.Interactions[keepActs-1].First != 5.1 {
		t.Errorf("%d kept, from %v to %v", len(out.Interactions), out.Interactions[0].First, out.Interactions[len(out.Interactions)-1].First)
	}
	if out.Openings != keepActs || out.OpensIn != 200 || out.Slow || out.Cause != "" {
		t.Errorf("%+v", out)
	}
	if n := testing.AllocsPerRun(100, func() {
		r.Interaction(Interaction{Kind: "open"})
		r.Call(CallState, msec)
		r.Tick(TickChanged, noon)
		r.Stall(Stall{Took: 20 * msec})
	}); n != 0 {
		t.Errorf("a record costs %v allocations", n)
	}
}

func TestRecorderStalls(t *testing.T) {
	r := NewRecorder(noon)
	for i := range 60 {
		r.Stall(Stall{Turn: "timer ink", Took: time.Duration(17+(i*7)%60) * msec, CPU: msec, Spent: Spent{PhaseInk: 9 * msec, PhaseDiff: 3 * msec}, GC: i == 1})
	}
	out := r.Report(noon)
	if out.StallCount != 60 || len(out.Stalls) != keepStalls {
		t.Fatalf("%d of %d", len(out.Stalls), out.StallCount)
	}
	for i, s := range out.Stalls { // 17 to 76, each once
		if s.Took != float64(76-i) || s.Phase != "ink" || s.Phases["diff"] != 3 {
			t.Errorf("%d: %+v", i, s)
		}
	}
}

func TestRecorderSums(t *testing.T) {
	r := NewRecorder(noon)
	for i := range 20 {
		it := opened(time.Duration(i+1)*msec, time.Duration(200+i)*msec)
		it.Wait = 60 * msec // the wait at an edge isn't the shell's slowness, but it is felt
		it.First, it.Rest, it.Whole = it.First+it.Wait, it.Rest+it.Wait, it.Whole+it.Wait
		it.Missed = 20
		r.Interaction(it)
	}
	r.Interaction(Interaction{Kind: "close", What: PanelLauncher, First: 900 * msec, Rest: 900 * msec})
	r.Interaction(Interaction{Kind: "act", What: "app", Act: 31 * msec})
	out := r.Report(noon)
	names := []string{}
	for _, k := range out.Kinds {
		names = append(names, k.Kind)
	}
	if strings.Join(names, ",") != "act app,close launcher,open launcher" {
		t.Fatalf("%v", names)
	}
	k := out.Kinds[2]
	if k.Count != 20 || k.FirstP50 != 10 || k.FirstP95 != 19 || k.FeltP95 != 79 || k.RestP50 != 209 || k.RestP95 != 218 || k.WholeP95 != 218 || k.Missed != 25 {
		t.Errorf("%+v", k)
	}
	if out.Slow {
		t.Error("a slow closing makes the openings slow")
	}
	if out.Interactions[0].Act != 31 || out.Kinds[0].FirstP95 != 0 {
		t.Errorf("%+v", out.Interactions[0])
	}
}

func TestSlownessAndItsCause(t *testing.T) {
	slow := func(change func(*Interaction)) Interaction {
		it := opened(20*msec, 700*msec)
		change(&it)
		return it
	}
	for want, change := range map[string]func(*Interaction){
		"ink":    func(i *Interaction) { i.Spent[PhaseInk], i.Spent[PhaseDiff] = 300*msec, 40*msec },
		"missed": func(i *Interaction) { i.Missed = 40; i.Spent[PhaseInk] = 30 * msec },
		"queue":  func(i *Interaction) { i.Queue = 90 * msec; i.Spent[PhaseInk] = 30 * msec },
		"lock":   func(i *Interaction) { i.Spent[PhaseLock] = 30 * msec },
	} {
		r := NewRecorder(noon)
		for range 12 {
			r.Interaction(opened(20*msec, 250*msec))
		}
		r.Interaction(slow(change))
		r.Interaction(slow(change))
		out := r.Report(noon)
		if !out.Slow || out.Phase != want || out.SlowMs != 700 || out.Cause != causes[want] || out.Cause == "" {
			t.Errorf("%s: %v %q %v %q", want, out.Slow, out.Phase, out.SlowMs, out.Cause)
		}
	}
}

// Times within the budgets, and yet it isn't fast.
func TestStutterIsSlow(t *testing.T) {
	for name, c := range map[string]struct {
		it   Interaction
		slow bool
	}{
		"smooth":                        {Interaction{Frames: 60, Every: 4 * msec, Gap: 8 * msec}, false},
		"a few missing":                 {Interaction{Frames: 54, Missed: 6, Every: 4 * msec, Gap: 12 * msec}, false},
		"nine of ten missing":           {Interaction{Frames: 6, Missed: 54, Every: 4 * msec, Gap: 24 * msec}, true},
		"42 frames a second on 240 Hz":  {Interaction{Frames: 10, Missed: 50, Every: 4 * msec, Gap: 24 * msec}, true},
		"one long stop":                 {Interaction{Frames: 55, Missed: 8, Every: 4 * msec, Gap: 40 * msec}, true},
		"60 Hz, one frame late":         {Interaction{Frames: 14, Missed: 1, Every: 16667 * time.Microsecond, Gap: 34 * msec}, false},
		"60 Hz, two late in a row":      {Interaction{Frames: 13, Missed: 2, Every: 16667 * time.Microsecond, Gap: 50 * msec}, true},
		"too short to say, one missing": {Interaction{Frames: 2, Missed: 1, Every: 4 * msec, Gap: 8 * msec}, false},
	} {
		c.it.Kind, c.it.What, c.it.First, c.it.Rest, c.it.Whole = "open", PanelStatus, 20*msec, 262*msec, 262*msec
		r := NewRecorder(noon)
		for range 30 {
			r.Interaction(c.it)
		}
		out := r.Report(noon)
		if out.Slow != c.slow || c.slow && (out.Phase != "missed" || out.SlowMs != 0) || out.OpensIn != 262 {
			t.Errorf("%s: slow %v %q, %v ms, opens in %v", name, out.Slow, out.Phase, out.SlowMs, out.OpensIn)
		}
		if line := r.Complain(noon); (line != "") != c.slow || c.slow && !strings.HasSuffix(line, ": missed") {
			t.Errorf("%s: %q", name, line)
		}
		if out.Missed != out.All.Missed || out.All.GapP95 != tenths(c.it.Gap) {
			t.Errorf("%s: %v %+v", name, out.Missed, out.All)
		}
	}
}

// One bad moment makes no slow PC, however few openings there were. The next one like it does, until there are enough others.
func TestOneBadMoment(t *testing.T) {
	hz := 4167 * time.Microsecond
	fine := opened(20*msec, 250*msec)
	fine.Every, fine.Gap = hz, hz
	gap := fine
	gap.Missed, gap.Gap = 6, 29*msec
	late := fine
	late.Rest, late.Whole = 700*msec, 700*msec
	for name, bad := range map[string]Interaction{"a gap": gap, "late": late} {
		for _, n := range []int{3, 10, 19} {
			for times := 1; times <= 2; times++ {
				r := NewRecorder(noon)
				for i := range n {
					if i < times {
						r.Interaction(bad)
					} else {
						r.Interaction(fine)
					}
				}
				out, line := r.Report(noon), r.Complain(noon)
				if out.Slow != (times == 2) || (line != "") != (times == 2 && n >= fewest) {
					t.Errorf("%s, %d of %d: slow %v, %q", name, times, n, out.Slow, line)
				}
				if name == "late" {
					continue
				}
				if out.Stuttered != times || line != "" && (!strings.Contains(line, "2 stuttered") || !strings.Contains(line, "29 ms without a frame") || strings.Contains(line, "frames are missing")) {
					t.Errorf("%s, %d of %d: %d, %q", name, times, n, out.Stuttered, line)
				}
			}
		}
	}
}

// An opening that was cut short counts as long as it was watched when that is over the budget, and else says nothing.
func TestUnfinished(t *testing.T) {
	cut := func(first, after time.Duration) Interaction {
		return Interaction{Kind: "open", What: PanelStatus, First: first, Cut: after, Wait: 60 * msec, Frames: 60}
	}
	of := func(list ...Interaction) PerfReport {
		r := NewRecorder(noon)
		for _, it := range list {
			for range 5 {
				r.Interaction(it)
			}
		}
		return r.Report(noon)
	}
	if out := of(cut(80*msec, 960*msec)); !out.Slow || out.SlowMs != 900 || out.OpensIn != 900 || out.All.FirstP95 != 20 || out.All.Cut != 5 {
		t.Errorf("closed after 900 ms, still moving: %+v", out)
	}
	if out := of(cut(80*msec, 3*time.Second)); !out.Slow || out.SlowMs != 2940 {
		t.Errorf("given up: %+v", out)
	}
	if out := of(cut(80*msec, 200*msec)); out.Slow || out.OpensIn != 0 || out.All.RestP95 != 0 || out.All.WholeP95 != 0 {
		t.Errorf("only closed soon: %+v", out)
	}
	stood := opened(20*msec, 250*msec)
	if out := of(stood, cut(80*msec, 200*msec)); out.Slow || out.OpensIn != 250 || out.All.RestP50 != 250 {
		t.Errorf("some closed soon: %+v", out)
	}
	if out := of(stood, stood, stood, cut(80*msec, 960*msec)); !out.Slow || out.OpensIn != 250 || out.SlowMs != 900 {
		t.Errorf("a quarter never stood: %+v", out)
	}
	if out := of(cut(0, 400*msec)); !out.Slow || out.SlowMs != 340 || out.All.FirstP95 != 340 {
		t.Errorf("no frame ever showed it: %+v", out)
	}
	if out := of(cut(0, 90*msec)); out.Slow || out.All.FirstP95 != 0 {
		t.Errorf("gone before it had to show: %+v", out)
	}
}

// What was made with another glass is kept, and no longer judged.
func TestNewEra(t *testing.T) {
	r := NewRecorder(noon)
	was := opened(20*msec, 700*msec)
	was.Missed = 60
	was.Era = r.Era()
	for range 40 {
		r.Interaction(was)
	}
	if out := r.Report(noon); !out.Slow || out.Cause != causes["missed"] {
		t.Fatalf("%v %q", out.Slow, out.Cause)
	}
	r.NewEra(true)     // Lighter glass
	r.Interaction(was) // began before it
	if out := r.Report(noon); out.Slow || out.Openings != 0 || out.OpensIn != 0 || len(out.Interactions) != 41 || out.All.Count != 41 {
		t.Errorf("just after: %v, %d openings of %d", out.Slow, out.Openings, len(out.Interactions))
	}
	if s := r.Complain(noon); s != "" {
		t.Errorf("the log: %s", s)
	}
	now := opened(20*msec, 250*msec)
	now.Era = r.Era()
	for range 100 {
		r.Interaction(now)
	}
	if out := r.Report(noon); out.Slow || out.OpensIn != 250 || out.Openings != 100 {
		t.Errorf("%v, %v ms, %d", out.Slow, out.OpensIn, out.Openings)
	}
	now.Missed = 60
	for range 50 {
		r.Interaction(now)
	}
	if out := r.Report(noon); !out.Slow || out.Phase != "missed" || strings.Contains(out.Cause, "blur") || out.Cause == "" {
		t.Errorf("without blur it is the fault of %q", out.Cause)
	}
}

// Nobody who writes the record waits for one who reads it.
func TestReportHoldsNobody(t *testing.T) {
	r := NewRecorder(noon)
	for range keepActs {
		it := opened(20*msec, 700*msec)
		it.Spent[PhaseInk] = msec
		r.Interaction(it)
	}
	held := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			r.copy()
		}
	}).NsPerOp()
	all := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			r.Report(noon)
		}
	}).NsPerOp()
	if held*4 > all {
		t.Errorf("of %d ns for a report the lock is held for up to %d", all, held)
	}
}

func TestFrameWatch(t *testing.T) {
	const hz = 4 * msec
	// steps are looks: after how long, and how many frames came in it.
	type look struct {
		after time.Duration
		drew  int
	}
	run := func(rests time.Duration, looks ...look) (w FrameWatch, done bool) {
		w.Every = hz
		now := time.Duration(100) * msec
		for _, l := range looks {
			last := now
			now += l.after
			done = w.Frame(last, last, now, l.drew, 101*msec, rests)
		}
		return w, done
	}
	every := func(n int, l look) (out []look) {
		for range n {
			out = append(out, l)
		}
		return out
	}
	w, done := run(140*msec, every(10, look{hz, 1})...)
	if !done || w.First != 108*msec || w.Stood != 140*msec || w.Frames != 8 || w.Missed != 0 || w.Gap != hz {
		t.Errorf("smooth: %v %+v", done, w)
	}
	w, done = run(140*msec, append(every(2, look{hz, 1}), every(2, look{24 * msec, 1})...)...)
	if !done || w.Stood != 156*msec || w.Frames != 2 || w.Missed != 10 || w.Gap != 24*msec {
		t.Errorf("a frame in six: it stands when it is seen to: %v %+v", done, w)
	}
	w, _ = run(200*msec, append(every(2, look{hz, 1}), every(10, look{hz, 0})...)...)
	if w.Missed != 10 || w.Gap != 40*msec || w.Stood != 0 {
		t.Errorf("the display goes on, the desktop stands: %+v", w)
	}
	w, done = run(120*msec, append(every(5, look{hz, 1}), every(50, look{hz, 0})...)...)
	if !done || w.Missed != 0 || w.Frames != 3 {
		t.Errorf("nothing has to be drawn once it stands: %+v", w)
	}
	// The desktop is drawn, but from what was there before the interaction, and later not at all: that is no first frame.
	w = FrameWatch{Every: hz}
	for i, l := range []struct {
		began time.Duration
		drew  int
	}{{99 * msec, 1}, {100 * msec, 1}, {104 * msec, 0}, {112 * msec, 1}} {
		at := time.Duration(108+4*i) * msec
		w.Frame(l.began, at-hz, at, l.drew, 101*msec, 200*msec)
	}
	if w.First != 120*msec {
		t.Errorf("the first frame that shows it: %+v", w)
	}
	// Three frames in one look: only what is left of it was a pause.
	w.Frame(120*msec, 120*msec, 140*msec, 3, 101*msec, 200*msec)
	if w.Frames != 3 || w.Missed != 2 || w.Gap != 12*msec || w.GapAt != 120*msec {
		t.Errorf("looked late: %+v", w)
	}
	// It stood, its letters were still to come, and then it moved again.
	w = FrameWatch{Every: hz}
	for now := time.Duration(100) * msec; now < 700*msec; now += hz {
		rests := 350 * msec
		if now >= 500*msec {
			rests = 650 * msec
		}
		drew := 1
		if now >= 350*msec && now < 500*msec {
			drew = 0
		}
		done = w.Frame(now, now, now+hz, drew, 101*msec, rests)
	}
	if !done || w.Stood != 652*msec || w.Missed != 0 || w.Gap != hz {
		t.Errorf("moved again after a pause: %v %+v", done, w)
	}
}

// Windows counts the frames of one screen. It has to be the one the shell is on.
func TestOtherScreen(t *testing.T) {
	const hz240, hz75 = 4167 * time.Microsecond, 13333 * time.Microsecond
	of := func(d time.Duration) (out []time.Duration) {
		for i := range 12 {
			out = append(out, d+time.Duration(i%3-1)*200*time.Microsecond)
		}
		return out
	}
	for name, c := range map[string]struct {
		looks  []time.Duration
		others []time.Duration
		want   bool
	}{
		"this one":                 {of(hz240), []time.Duration{hz75}, false},
		"the other one":            {of(hz75), []time.Duration{hz75}, true},
		"the third":                {of(hz75), []time.Duration{hz240 * 2, hz75}, true},
		"slow, every second frame": {of(2 * hz240), []time.Duration{hz75}, false},
		"slow, every third frame":  {of(3 * hz240), []time.Duration{hz75}, false},
		"slow, one screen":         {of(hz75), nil, false},
		"nothing seen":             {nil, []time.Duration{hz75}, false},
	} {
		if got := OtherScreen(c.looks, hz240, c.others); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestMissedOf(t *testing.T) {
	hz := 4 * msec
	for _, c := range []struct {
		in   []time.Duration
		want float64
	}{{nil, 0}, {[]time.Duration{hz, hz + msec, hz - msec}, 0}, {[]time.Duration{2 * hz, hz, hz}, 25}, {[]time.Duration{6 * hz, 6 * hz}, 100 * 10.0 / 12}} {
		if got := MissedOf(c.in, hz); got != c.want {
			t.Errorf("%v: %v, want %v", c.in, got, c.want)
		}
	}
	if len(Over(Report{Frames: 100, Missed: 25})) != 0 || len(Over(Report{Frames: 100, Missed: 26})) != 1 {
		t.Error("it is no budget")
	}
}

func TestComplain(t *testing.T) {
	r := NewRecorder(noon)
	for range fewest - 1 {
		r.Interaction(opened(90*msec, 250*msec))
	}
	if s := r.Complain(noon); s != "" {
		t.Errorf("after a few openings: %s", s)
	}
	r.Interaction(opened(90*msec, 250*msec))
	if s := r.Complain(noon); !strings.Contains(s, "90 ms") || !strings.Contains(s, "the worst of it: other") || strings.Contains(s, "\n") {
		t.Errorf("%q", s)
	}
	if s := r.Complain(noon.Add(59 * time.Minute)); s != "" {
		t.Errorf("again within the hour: %s", s)
	}
	if r.Complain(noon.Add(61*time.Minute)) == "" {
		t.Error("never again")
	}
	r = NewRecorder(noon)
	for range 50 {
		r.Interaction(opened(20*msec, 250*msec))
	}
	if s := r.Complain(noon); s != "" {
		t.Errorf("it is fast: %s", s)
	}
}

func TestDue(t *testing.T) {
	r := NewRecorder(noon)
	if r.Due(noon, false) {
		t.Error("nothing happened, and it wants a file")
	}
	r.Interaction(opened(msec, msec))
	if !r.Due(noon, false) {
		t.Error("the first news isn't written")
	}
	r.Interaction(opened(msec, msec))
	if r.Due(noon.Add(30*time.Second), false) {
		t.Error("twice in a minute")
	}
	if !r.Due(noon.Add(31*time.Second), true) {
		t.Error("the end doesn't write what is new")
	}
	if r.Due(noon.Add(time.Hour), false) {
		t.Error("nothing new since")
	}
}

func TestMinutes(t *testing.T) {
	r := NewRecorder(noon)
	for i := range 90 {
		r.Tick(TickChanged, noon.Add(time.Duration(i)*time.Minute))
	}
	r.Tick(TickSame, noon.Add(89*time.Minute))
	r.Work(3*msec, noon.Add(89*time.Minute))
	r.Work(4*msec, noon.Add(89*time.Minute))
	out := r.Report(noon.Add(89 * time.Minute))
	if len(out.Minutes) != keepMins || out.Minutes[0].Changed != 1 || out.Minutes[0].Same != 1 || out.Minutes[0].Work != 7 || out.Minutes[1].Same != 0 {
		t.Errorf("%d %+v", len(out.Minutes), out.Minutes[:2])
	}
	if out = r.Report(noon.Add(5 * time.Hour)); len(out.Minutes) != 0 {
		t.Errorf("minutes of hours ago: %v", out.Minutes)
	}
}

func TestReportIsJSON(t *testing.T) {
	b, err := json.Marshal(NewRecorder(noon).Report(noon))
	if err != nil || strings.Contains(string(b), "NaN") {
		t.Fatalf("%v %s", err, b)
	}
}
