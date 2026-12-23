// SPDX-License-Identifier: GPL-3.0-or-later

package codingmode

import (
	"context"
	"errors"
	"testing"
	"time"
)

// sim drives a watchdog with a fake clock: each step adds cpu% of one processor's time to the processes named.
type sim struct {
	t     *testing.T
	w     *Watchdog
	now   time.Time
	procs []Proc
	cfg   Config
	env   Env
}

func newSim(t *testing.T, procs ...Proc) *sim {
	s := &sim{t: t, w: NewWatchdog(4), now: t0, procs: procs, cfg: Defaults()}
	s.env = Env{Mode: Decision{On: true, Source: ByAuto}, Away: true, Guard: Guard{Self: 1}}
	s.w.Sample(s.now, s.procs, nil, s.cfg)
	return s
}

// minute advances one minute with pid → % of the whole CPU (4 processors) and samples.
func (s *sim) minute(load map[int]float64, gpu map[int]float64) {
	s.now = s.now.Add(time.Minute)
	for i := range s.procs {
		s.procs[i].CPU += time.Duration(load[s.procs[i].PID] / 100 * 4 * float64(time.Minute))
	}
	s.w.Sample(s.now, s.procs, gpu, s.cfg)
}

func (s *sim) tick() []Effect {
	s.env.Now, s.env.Cfg = s.now, s.cfg
	return s.w.Tick(s.env)
}

func (s *sim) hog(pid int) Hog {
	s.env.Now, s.env.Cfg = s.now, s.cfg
	h, ok := s.w.Find(pid, s.env)
	if !ok {
		s.t.Fatalf("pid %d not tracked", pid)
	}
	return h
}

func kinds(eff []Effect) []string {
	var out []string
	for _, e := range eff {
		out = append(out, e.Kind)
	}
	return out
}

func has(eff []Effect, kind string) bool {
	for _, e := range eff {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

var busy = Proc{PID: 50, PPID: 49, Name: "miner.exe", Created: 500, Owner: OwnerSelf}

func TestWatchdogThresholds(t *testing.T) {
	s := newSim(t, busy, Proc{PID: 49, Name: "explorer.exe", Created: 1, Owner: OwnerSelf})
	for i := 0; i < 9; i++ {
		s.minute(map[int]float64{50: 40}, nil)
	}
	h := s.hog(50)
	if h.CPU != 40 || h.MinutesOver != 9 || h.Hog || h.Watts != 26 || h.ParentName != "explorer.exe" {
		t.Fatalf("after 9 min %+v", h)
	}
	s.minute(map[int]float64{50: 40}, nil)
	if h = s.hog(50); !h.Hog || h.MinutesOver != 10 {
		t.Fatalf("after 10 min %+v", h)
	}
	// one minute under the limit resets the streak
	s.minute(map[int]float64{50: 10}, nil)
	if h = s.hog(50); h.Hog || h.MinutesOver != 0 {
		t.Errorf("after a quiet minute %+v", h)
	}
	s.minute(map[int]float64{50: 40}, nil)
	if h = s.hog(50); h.MinutesOver != 1 {
		t.Errorf("streak restarted at %d", h.MinutesOver)
	}
	// GPU has its own streak
	for i := 0; i < 10; i++ {
		s.minute(nil, map[int]float64{50: 30})
	}
	if h = s.hog(50); !h.Hog || h.GPU != 30 || h.CPU != 0 {
		t.Errorf("gpu %+v", h)
	}
	// at the limit counts, just under doesn't
	s2 := newSim(t, busy)
	s2.minute(map[int]float64{50: 25}, nil)
	if s2.hog(50).MinutesOver != 1 {
		t.Error("25% isn't over a 25% limit")
	}
	s2.minute(map[int]float64{50: 24.9}, nil)
	if s2.hog(50).MinutesOver != 0 {
		t.Error("24.9% is over")
	}
	// a reused pid is a new process
	s2.procs[0].Created = 999
	s2.minute(map[int]float64{50: 90}, nil)
	if h := s2.hog(50); h.Created != 999 || h.CPU != 0 {
		t.Errorf("reused pid %+v", h)
	}
	// Hogs: the busy ones, hogs first
	if hs := s.w.Hogs(Env{Now: s.now, Cfg: s.cfg}, 10); len(hs) != 1 || hs[0].PID != 50 {
		t.Errorf("hogs %+v", hs)
	}
}

func hogFor(s *sim, minutes int) {
	for i := 0; i < minutes; i++ {
		s.minute(map[int]float64{50: 50}, nil)
	}
}

// Auto mode: throttle; if that brings it under the limit, it stops there.
func TestLadderThrottleFixesIt(t *testing.T) {
	s := newSim(t, busy)
	hogFor(s, 10)
	eff := s.tick()
	if len(eff) != 1 || eff[0].Kind != EffThrottle || !eff[0].Auto {
		t.Fatalf("first %v", kinds(eff))
	}
	s.minute(map[int]float64{50: 5}, nil) // throttled: quiet
	eff = s.tick()
	if !has(eff, EffResolved) || s.hog(50).Stage != StageResolved {
		t.Fatalf("not resolved: %v %+v", kinds(eff), s.hog(50))
	}
	for i := 0; i < 10; i++ {
		s.minute(map[int]float64{50: 5}, nil)
		if eff := s.tick(); has(eff, EffKill) || has(eff, EffWarn) {
			t.Fatal("killed after the throttle fixed it")
		}
	}
}

// Throttle doesn't help: warn, then kill when the countdown ends; the report says how.
func TestLadderWarnThenKill(t *testing.T) {
	s := newSim(t, busy)
	hogFor(s, 10)
	s.tick() // throttle
	for i := 0; i < 4; i++ {
		s.minute(map[int]float64{50: 50}, nil)
		if eff := s.tick(); len(eff) > 0 {
			t.Fatalf("minute %d: %v", i+1, kinds(eff))
		}
	}
	s.minute(map[int]float64{50: 50}, nil)
	eff := s.tick()
	if len(eff) != 1 || eff[0].Kind != EffWarn || !eff[0].Hog.Ends.Equal(s.now.Add(2*time.Minute)) {
		t.Fatalf("warn %v %+v", kinds(eff), eff)
	}
	s.now = s.now.Add(119 * time.Second)
	if eff := s.tick(); has(eff, EffKill) {
		t.Fatal("killed before the countdown ended")
	}
	s.now = s.now.Add(time.Second)
	eff = s.tick()
	if len(eff) != 1 || eff[0].Kind != EffKill || !eff[0].Auto || eff[0].Tree {
		t.Fatalf("kill %v", kinds(eff))
	}
	r := s.w.Done(50, 500, s.now, nil, "closed its window")
	if r.Kind != EffReport || r.Hog.Stage != StageKilled || r.Hog.Result != "closed its window" {
		t.Errorf("report %+v", r)
	}
}

func warned(t *testing.T) *sim {
	s := newSim(t, busy)
	hogFor(s, 10)
	s.tick()
	hogFor(s, 5)
	if eff := s.tick(); !has(eff, EffWarn) {
		t.Fatalf("no warning: %v", kinds(eff))
	}
	return s
}

func TestLadderKeepCancels(t *testing.T) {
	s := warned(t)
	s.env.Now = s.now
	eff, err := s.w.Input(50, InKeep, false, s.env)
	if err != nil || !has(eff, EffHide) || s.hog(50).Stage != StageKept {
		t.Fatalf("keep: %v %v", kinds(eff), err)
	}
	s.now = s.now.Add(5 * time.Minute)
	hogFor(s, 30)
	if eff := s.tick(); len(eff) > 0 {
		t.Errorf("after Keep: %v", kinds(eff))
	}
	// Always keep adds it to never-kill
	s = warned(t)
	eff, _ = s.w.Input(50, InAlwaysKeep, false, s.env)
	if !has(eff, EffAddNeverKill) {
		t.Errorf("always keep %v", kinds(eff))
	}
}

func TestLadderUserReturnsMidCountdown(t *testing.T) {
	s := warned(t)
	s.now = s.now.Add(30 * time.Second)
	s.env.Now = s.now
	eff := s.w.UserReturned(s.env)
	if len(eff) != 1 || eff[0].Kind != EffAsk || s.hog(50).Stage != StageAsked {
		t.Fatalf("user back: %v", kinds(eff))
	}
	s.now = s.now.Add(5 * time.Minute)
	if eff := s.tick(); has(eff, EffKill) {
		t.Error("killed after the user came back")
	}
	// the same through presence: not away any more during the countdown
	s = warned(t)
	s.env.Away = false
	s.now = s.now.Add(10 * time.Second)
	eff = s.tick()
	if !has(eff, EffAsk) || has(eff, EffKill) {
		t.Errorf("presence back: %v", kinds(eff))
	}
}

// The kill limit: then only ask; and never two kills in the same minute.
func TestLadderKillLimits(t *testing.T) {
	s := warned(t)
	s.w.kills = []time.Time{s.now.Add(-50 * time.Minute), s.now.Add(-40 * time.Minute), s.now.Add(-30 * time.Minute)}
	s.now = s.now.Add(2 * time.Minute)
	eff := s.tick()
	if has(eff, EffKill) || !has(eff, EffAsk) {
		t.Fatalf("over the limit: %v", kinds(eff))
	}
	// a kill 30 s ago: not now
	s = warned(t)
	s.now = s.now.Add(2 * time.Minute)
	s.w.kills = []time.Time{s.now.Add(-30 * time.Second)}
	if eff := s.tick(); has(eff, EffKill) {
		t.Error("two kills in one minute")
	}
	// maxKillsPerHour 0: never by itself
	s = newSim(t, busy)
	s.cfg.Watchdog.AutoKill.MaxKillsPerHour = 0
	hogFor(s, 10)
	s.tick()
	hogFor(s, 5)
	if eff := s.tick(); has(eff, EffWarn) || !has(eff, EffAsk) {
		t.Errorf("max 0: %v", kinds(eff))
	}
	// two hogs warned together: the second waits a minute (it asks instead)
	two := newSim(t, busy, Proc{PID: 60, Name: "b.exe", Created: 600, Owner: OwnerSelf})
	for i := 0; i < 15; i++ {
		two.minute(map[int]float64{50: 50, 60: 50}, nil)
		two.tick()
	}
	two.now = two.now.Add(2 * time.Minute)
	eff = two.tick()
	n := 0
	for _, e := range eff {
		if e.Kind == EffKill {
			n++
		}
	}
	if n != 1 || !has(eff, EffAsk) {
		t.Errorf("two at once: %v", kinds(eff))
	}
}

// Outside the auto schedule nothing is killed by itself: a card asks, and Kill needs a second tap.
func TestLadderManualModeOnlyAsks(t *testing.T) {
	s := newSim(t, busy)
	s.env.Mode = Decision{On: true, Source: ByManual}
	hogFor(s, 10)
	eff := s.tick()
	if len(eff) != 1 || eff[0].Kind != EffAsk {
		t.Fatalf("manual mode: %v", kinds(eff))
	}
	hogFor(s, 60)
	if eff := s.tick(); len(eff) > 0 {
		t.Errorf("asked twice or acted: %v", kinds(eff))
	}
	s.env.Now = s.now
	eff, err := s.w.Input(50, InKill, false, s.env)
	if err != nil || len(eff) != 1 || eff[0].Kind != EffConfirm || s.hog(50).Stage != StageConfirm {
		t.Fatalf("first tap: %v %v", kinds(eff), err)
	}
	eff, err = s.w.Input(50, InKill, true, s.env)
	if err != nil || !has(eff, EffKill) {
		t.Fatalf("confirmed: %v %v", kinds(eff), err)
	}
	// onlyInAutoMode off: manual mode may auto-kill
	s = newSim(t, busy)
	s.env.Mode = Decision{On: true, Source: ByManual}
	s.cfg.Watchdog.AutoKill.OnlyInAutoMode = false
	hogFor(s, 10)
	if eff := s.tick(); !has(eff, EffThrottle) {
		t.Errorf("onlyInAutoMode off: %v", kinds(eff))
	}
	// mode off, the user at the PC and onlyWhenAway: nothing at all
	s = newSim(t, busy)
	s.env.Mode, s.env.Away = Decision{}, false
	hogFor(s, 20)
	if eff := s.tick(); len(eff) > 0 {
		t.Errorf("at the PC: %v", kinds(eff))
	}
	// auto-kill off: ask
	s = newSim(t, busy)
	s.cfg.Watchdog.AutoKill.Enabled = false
	hogFor(s, 10)
	if eff := s.tick(); !has(eff, EffAsk) {
		t.Errorf("autoKill off: %v", kinds(eff))
	}
}

func TestLadderInputs(t *testing.T) {
	s := newSim(t, busy, Proc{PID: 7, Name: "csrss.exe", Created: 7, Owner: OwnerSelf})
	s.env.Mode = Decision{}
	hogFor(s, 10)
	s.tick()
	s.env.Now = s.now
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{InThrottle, []string{EffHide, EffThrottle}},
		{InIgnore, []string{EffHide}},
		{InAlwaysIgnore, []string{EffHide, EffAddIgnore}},
		{InKillTree, []string{EffConfirm}},
		{InCancel, []string{EffHide}},
	} {
		eff, err := s.w.Input(50, tc.in, false, s.env)
		if err != nil || len(eff) != len(tc.want) || eff[0].Kind != tc.want[0] || eff[len(eff)-1].Kind != tc.want[len(tc.want)-1] {
			t.Errorf("%s: %v %v", tc.in, kinds(eff), err)
		}
	}
	if eff, _ := s.w.Input(50, InKillTree, true, s.env); len(eff) != 2 || !eff[1].Tree {
		t.Errorf("kill tree %+v", eff)
	}
	if _, err := s.w.Input(7, InKill, true, s.env); err == nil {
		t.Error("csrss killed by hand")
	}
	if _, err := s.w.Input(999, InKill, true, s.env); !errors.Is(err, ErrNoHog) {
		t.Errorf("unknown pid: %v", err)
	}
	if _, err := s.w.Input(50, "explode", true, s.env); err == nil {
		t.Error("unknown input")
	}
	// restart only after a kill with a saved command line
	if _, err := s.w.Input(50, InRestart, true, s.env); err == nil {
		t.Error("restart before a kill")
	}
	s.w.SetCommand(50, 500, "node server.js", `C:\w`)
	s.w.Done(50, 500, s.now, nil, "closed")
	if eff, err := s.w.Input(50, InRestart, false, s.env); err != nil || eff[0].Kind != EffRestart || !s.hog(50).CanRestart {
		t.Errorf("restart: %v %v", kinds(eff), err)
	}
	if c, d := s.w.Command(50, 500); c != "node server.js" || d != `C:\w` {
		t.Error("command")
	}
}

func TestLadderProcessEndsByItself(t *testing.T) {
	s := newSim(t, busy)
	s.env.Mode = Decision{}
	hogFor(s, 10)
	s.tick()
	s.procs = nil
	s.minute(nil, nil)
	if eff := s.tick(); !has(eff, EffHide) {
		t.Errorf("ended: %v", kinds(eff))
	}
}

func TestNeverKill(t *testing.T) {
	c := Defaults()
	c.Watchdog.IgnoreList = []string{"steam*"}
	c.Watchdog.AutoKill.NeverKill = []string{"obs64.exe"}
	g := Guard{Self: 1, Foreground: 30, Typed: func(pid int) bool { return pid == 31 }}
	for _, tc := range []struct {
		p    Proc
		hard bool
		ok   bool
	}{
		{Proc{PID: 1, Name: "x.exe", Owner: OwnerSelf}, true, false},
		{Proc{PID: 2, Name: "orbit.exe", Owner: OwnerSelf}, true, false},
		{Proc{PID: 3, Name: "x.exe", Owner: OwnerSystem}, true, false},
		{Proc{PID: 4, Name: "x.exe", Owner: OwnerOther}, true, false},
		{Proc{PID: 5, Name: "x.exe", Owner: OwnerUnknown}, true, false},
		{Proc{PID: 6, Name: "svchost.exe", Owner: OwnerSelf}, true, false},
		{Proc{PID: 7, Name: "EXPLORER.EXE", Owner: OwnerSelf}, true, false},
		{Proc{PID: 8, Name: "MsMpEng.exe", Owner: OwnerSelf}, true, false},
		{Proc{PID: 9, Name: "dwm.exe", Owner: OwnerSelf}, true, false},
		{Proc{PID: 30, Name: "game.exe", Owner: OwnerSelf}, false, false},
		{Proc{PID: 31, Name: "notepad.exe", Owner: OwnerSelf}, false, false},
		{Proc{PID: 32, Name: "steamwebhelper.exe", Owner: OwnerSelf}, false, false},
		{Proc{PID: 33, Name: "obs64.exe", Owner: OwnerSelf}, false, false},
		{Proc{PID: 34, Name: "miner.exe", Owner: OwnerSelf}, false, true},
	} {
		why, soft := NeverKill(tc.p, c, g)
		if (why == "") != tc.ok || why != "" && soft == tc.hard {
			t.Errorf("%d %s: %q soft=%v", tc.p.PID, tc.p.Name, why, soft)
		}
	}
	// a never-kill process becomes no card and no auto-kill
	s := newSim(t, Proc{PID: 8, Name: "MsMpEng.exe", Created: 8, Owner: OwnerSelf})
	for i := 0; i < 20; i++ {
		s.minute(map[int]float64{8: 90}, nil)
	}
	if eff := s.tick(); len(eff) > 0 {
		t.Errorf("security software: %v", kinds(eff))
	}
	// a soft one (foreground) only gets a card
	s = newSim(t, busy)
	s.env.Guard.Foreground = 50
	hogFor(s, 10)
	if eff := s.tick(); len(eff) != 1 || eff[0].Kind != EffAsk {
		t.Errorf("foreground hog: %v", kinds(eff))
	}
}

func TestOrphaned(t *testing.T) {
	term := Proc{PID: 100, PPID: 1, Name: "WindowsTerminal.exe", Created: 1000}
	shell := Proc{PID: 101, PPID: 100, Name: "pwsh.exe", Created: 1100}
	agent := Proc{PID: 102, PPID: 101, Name: "claude.exe", Created: 1200}
	child := Proc{PID: 103, PPID: 102, Name: "node.exe", Created: 1300}
	all := map[int]Proc{100: term, 101: shell, 102: agent, 103: child}
	// a live agent session's child: not orphaned
	if got := Orphaned(child, all, []int{102}, nil); got != OrphanNo {
		t.Errorf("agent child %s", got)
	}
	// its parent runs: not orphaned
	if got := Orphaned(child, all, nil, nil); got != OrphanNo {
		t.Errorf("parent alive %s", got)
	}
	// the agent ended: orphan
	gone := map[int]Proc{100: term, 101: shell, 103: child}
	if got := Orphaned(child, gone, nil, func(int) bool { return false }); got != OrphanYes {
		t.Errorf("parent dead %s", got)
	}
	// … but it is itself a live agent session's process
	if got := Orphaned(child, gone, []int{103}, nil); got != OrphanNo {
		t.Errorf("agent itself %s", got)
	}
	// the parent's pid now belongs to a newer process
	reused := map[int]Proc{102: {PID: 102, Name: "chrome.exe", Created: 5000}, 103: child}
	if got := Orphaned(child, reused, nil, nil); got != OrphanYes {
		t.Errorf("reused %s", got)
	}
	// unsure: no parent id, no times, or a parent outside this session
	for name, tc := range map[string]struct {
		p     Proc
		procs map[int]Proc
		alive func(int) bool
	}{
		"no ppid":        {Proc{PID: 5, Created: 5}, all, nil},
		"no time":        {Proc{PID: 5, PPID: 100}, all, nil},
		"parent no time": {Proc{PID: 5, PPID: 6, Created: 9}, map[int]Proc{6: {PID: 6}}, nil},
		"other session":  {Proc{PID: 5, PPID: 6, Created: 9}, map[int]Proc{}, func(int) bool { return true }},
	} {
		if got := Orphaned(tc.p, tc.procs, nil, tc.alive); got != OrphanUnknown {
			t.Errorf("%s: %s", name, got)
		}
	}
	// the ladder: a protected orphan may be killed by itself, a protected child of a live agent only asks
	s := newSim(t, Proc{PID: 103, PPID: 102, Name: "node.exe", Created: 1300, Owner: OwnerSelf})
	s.env.ParentAlive = func(int) bool { return false }
	for i := 0; i < 10; i++ {
		s.minute(map[int]float64{103: 60}, nil)
	}
	if eff := s.tick(); !has(eff, EffThrottle) {
		t.Errorf("orphan: %v", kinds(eff))
	}
	s = newSim(t, Proc{PID: 103, PPID: 102, Name: "node.exe", Created: 1300, Owner: OwnerSelf})
	s.env.Agents = []int{103}
	for i := 0; i < 10; i++ {
		s.minute(map[int]float64{103: 60}, nil)
	}
	if eff := s.tick(); !has(eff, EffAsk) {
		t.Errorf("agent's child: %v", kinds(eff))
	}
	s = newSim(t, Proc{PID: 103, PPID: 102, Name: "node.exe", Created: 1300, Owner: OwnerSelf})
	s.env.ParentAlive = func(int) bool { return true } // unknown
	for i := 0; i < 10; i++ {
		s.minute(map[int]float64{103: 60}, nil)
	}
	if eff := s.tick(); !has(eff, EffAsk) {
		t.Errorf("unknown: %v", kinds(eff))
	}
}

func TestTyped(t *testing.T) {
	var ty Typed
	ty.Note(t0, 5*time.Second, 40)
	ty.Note(t0, time.Minute, 41) // no input lately: not typed into
	if !ty.Recent(40, t0.Add(29*time.Minute)) || ty.Recent(41, t0) || ty.Recent(40, t0.Add(31*time.Minute)) {
		t.Error("typed")
	}
	ty.Note(t0.Add(31*time.Minute), time.Hour, 0)
	if len(ty.at) != 0 {
		t.Error("old entries kept")
	}
}

func TestKill(t *testing.T) {
	pr := newFakeProcs(busy)
	e := &Engine{Procs: pr.api(), Self: 1}
	pr.closeKill = true
	how, err := e.Kill(context.Background(), busy, false, time.Second)
	if err != nil || how != "closed its window" || len(pr.forced) != 0 {
		t.Errorf("polite: %q %v %v", how, err, pr.forced)
	}
	// it doesn't close: forced after the grace time
	pr = newFakeProcs(busy)
	e.Procs = pr.api()
	start := time.Now()
	how, err = e.Kill(context.Background(), busy, false, 300*time.Millisecond)
	if err != nil || len(pr.forced) != 1 || time.Since(start) < 300*time.Millisecond || how != "closed its window, then forced it to end" {
		t.Errorf("forced: %q %v", how, err)
	}
	// the tree, at once
	pr = newFakeProcs(busy)
	e.Procs = pr.api()
	if _, err := e.Kill(context.Background(), busy, true, time.Minute); err != nil || len(pr.trees) != 1 || len(pr.closed) != 0 {
		t.Errorf("tree: %v", err)
	}
	// gone already
	pr.dead[50] = true
	if how, err := e.Kill(context.Background(), busy, false, time.Second); err != nil || how != "it had ended" {
		t.Errorf("gone: %q %v", how, err)
	}
	if _, err := e.Kill(context.Background(), Proc{PID: 1, Name: "Orbit.exe"}, false, 0); err == nil {
		t.Error("Orbithread killed itself")
	}
}

func TestGPUPID(t *testing.T) {
	for name, want := range map[string]int{"pid_1234_luid_0x00000000_0x0000D1A5_phys_0_eng_0_engtype_3D": 1234, "pid_7": 7, "luid_1": 0, "pid_x_": 0} {
		if got := gpuPID(name); got != want {
			t.Errorf("%s: %d", name, got)
		}
	}
}
