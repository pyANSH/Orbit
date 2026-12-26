// SPDX-License-Identifier: GPL-3.0-or-later

package codingmode

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"
)

func procs() []Proc {
	return []Proc{
		{PID: 1, Name: "Orbit.exe", Created: 10, Owner: OwnerSelf},
		{PID: 10, Name: "chrome.exe", Created: 100, Owner: OwnerSelf, PPID: 9},
		{PID: 11, Name: "chrome.exe", Created: 101, Owner: OwnerSelf, PPID: 10},
		{PID: 12, Name: "Teams.exe", Created: 102, Owner: OwnerSelf},
		{PID: 13, Name: "node.exe", Created: 103, Owner: OwnerSelf},
		{PID: 14, Name: "OneDrive.exe", Created: 104, Owner: OwnerOther}, // another user: never touched
	}
}

// screenOffDefaults are the defaults with the screen turning off (after 2 minutes), which the user has to turn on.
func screenOffDefaults() Config {
	c := Defaults()
	c.Profile.ScreenOff = true
	return c
}

func stepOf(steps []Step, id string) Step {
	for _, s := range steps {
		if s.ID == id {
			return s
		}
	}
	return Step{}
}

func TestEnterExitRoundTrip(t *testing.T) {
	p, pr := newFakePower(), newFakeProcs(procs()...)
	pr.thr[12] = &Throttle{Control: 1, State: 0} // Teams had its own throttling setting
	e, sv, _, sysAwake := engine(t, p, pr)
	steps, err := e.Enter(screenOffDefaults(), Decision{On: true, Source: ByAuto})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, s := range steps {
		ids = append(ids, s.ID)
		if s.Status != StatusOK {
			t.Errorf("step %+v", s)
		}
	}
	if want := []string{StepSave, StepPowerSaver, StepKeepAwake, StepScreen, StepBoost, StepMax, StepEfficiency}; !slices.Equal(ids, want) {
		t.Errorf("order %v", ids)
	}
	if !sv.on || !*sysAwake {
		t.Error("power saver / keep awake not on")
	}
	// values written on the plan active after power saver, AC and DC
	for _, ac := range []bool{true, false} {
		if p.get("saver", SetPerfBoostMode, ac) != 0 || p.get("saver", SetProcThrottleMx, ac) != 70 || p.get("saver", SetVideoIdle, ac) != 120 {
			t.Errorf("values ac=%v: %d %d %d", ac, p.get("saver", SetPerfBoostMode, ac), p.get("saver", SetProcThrottleMx, ac), p.get("saver", SetVideoIdle, ac))
		}
	}
	if p.get("balanced", SetProcThrottleMx, true) != 100 || !slices.Contains(p.applied, "saver") {
		t.Errorf("the other plan was touched or the plan not applied: %v", p.applied)
	}
	if !pr.eff[10] || !pr.eff[11] || !pr.eff[12] || pr.eff[13] || pr.eff[14] || pr.eff[1] {
		t.Errorf("efficiency %v", pr.eff)
	}
	if d := stepOf(steps, StepEfficiency).Detail; d != "For chrome.exe ×2, Teams.exe" {
		t.Errorf("detail %q", d)
	}
	// the file has everything needed
	var st State
	b, _ := os.ReadFile(e.Path)
	if json.Unmarshal(b, &st) != nil || !st.On || st.Scheme != "saver" || len(st.Settings) != 3 || len(st.Procs) != 3 || !st.PowerSaverSet || !st.KeepAwakeSet || st.Source != ByAuto {
		t.Fatalf("state file %s", b)
	}
	// re-apply catches a new app once
	pr.mu.Lock()
	pr.list = append(pr.list, Proc{PID: 20, Name: "msedge.exe", Created: 200, Owner: OwnerSelf})
	pr.class[20] = 0x8000
	pr.mu.Unlock()
	if n := e.Reapply(screenOffDefaults()); n != 1 || e.Reapply(screenOffDefaults()) != 0 {
		t.Errorf("reapply %d", n)
	}
	// Enter again: nothing new, source updated
	if s, _ := e.Enter(screenOffDefaults(), Decision{On: true, Source: ByManual}); s != nil || e.State().Source != ByManual {
		t.Error("enter twice")
	}

	out := e.Exit()
	for _, s := range out {
		if s.Status != StatusOK {
			t.Errorf("exit step %+v", s)
		}
	}
	if ids := func() (o []string) {
		for _, s := range out {
			o = append(o, s.ID)
		}
		return
	}(); !slices.Equal(ids, []string{StepEfficiency, StepMax, StepBoost, StepScreen, StepKeepAwake, StepPowerSaver}) {
		t.Errorf("exit order %v", ids)
	}
	for _, ac := range []bool{true, false} {
		if p.get("saver", SetPerfBoostMode, ac) != 2 || p.get("saver", SetProcThrottleMx, ac) != 100 || p.get("saver", SetVideoIdle, ac) != 600 {
			t.Error("values not restored")
		}
	}
	if sv.on || *sysAwake || p.scheme != "balanced" {
		t.Error("power saver / keep awake still on")
	}
	if pr.eff[10] || pr.class[10] != 0x20 || pr.class[20] != 0x8000 || pr.thr[12] == nil || pr.thr[12].Control != 1 || pr.thr[10] != nil {
		t.Errorf("priorities not restored: %v %v", pr.class, pr.thr)
	}
	if _, err := os.Stat(e.Path); !os.IsNotExist(err) {
		t.Error("state file left behind")
	}
	if e.Exit() != nil {
		t.Error("exit twice did something")
	}
}

// Power saver or keep awake already on: left on, before and after.
func TestEnterLeavesUsersOwnSettings(t *testing.T) {
	p, pr := newFakePower(), newFakeProcs()
	e, sv, userAwake, sysAwake := engine(t, p, pr)
	sv.on, p.scheme, *userAwake = true, "saver", true
	steps, _ := e.Enter(screenOffDefaults(), Decision{On: true, Source: ByManual})
	if s := stepOf(steps, StepPowerSaver); s.Status != StatusSkipped || sv.n != 0 {
		t.Errorf("power saver %+v", s)
	}
	if s := stepOf(steps, StepKeepAwake); s.Status != StatusSkipped || *sysAwake {
		t.Errorf("keep awake %+v", s)
	}
	e.Exit()
	if !sv.on || p.scheme != "saver" || !*userAwake {
		t.Error("the user's power saver / keep awake was turned off")
	}
}

// A refused processor setting is skipped as needs-admin; the rest goes on, and Exit restores what was written.
func TestEnterNeedsAdmin(t *testing.T) {
	p, pr := newFakePower(), newFakeProcs()
	p.deny[SetPerfBoostMode], p.deny[SetProcThrottleMx] = true, true
	e, _, _, _ := engine(t, p, pr)
	steps, err := e.Enter(screenOffDefaults(), Decision{On: true})
	if err != nil {
		t.Fatal(err)
	}
	if s := stepOf(steps, StepBoost); s.Status != StatusFailed || s.Code != CodeNeedsAdmin {
		t.Errorf("boost %+v", s)
	}
	if s := stepOf(steps, StepScreen); s.Status != StatusOK || p.get("saver", SetVideoIdle, true) != 120 {
		t.Errorf("screen %+v", s)
	}
	if !e.NeedsAdmin() {
		t.Error("needs admin not flagged")
	}
	e.Exit()
	if p.get("saver", SetVideoIdle, true) != 600 {
		t.Error("screen timeout not restored")
	}
}

func TestPlanChangesNothing(t *testing.T) {
	p, pr := newFakePower(), newFakeProcs(procs()...)
	e, sv, _, sysAwake := engine(t, p, pr)
	c := screenOffDefaults()
	c.Profile.ScreenOffAfterMinutes = 0
	steps := e.Plan(c)
	if p.writes != 0 || sv.on || *sysAwake || len(pr.eff) != 0 {
		t.Fatal("Plan changed something")
	}
	if _, err := os.Stat(e.Path); err == nil {
		t.Error("Plan wrote the state")
	}
	if s := stepOf(steps, StepEfficiency); s.Status != StatusPlanned || s.Detail != "For chrome.exe ×2, Teams.exe" {
		t.Errorf("efficiency %+v", s)
	}
	if s := stepOf(steps, StepScreen); s.Status != StatusSkipped {
		t.Errorf("screen %+v", s)
	}
	if s := stepOf(steps, StepMax); s.Status != StatusPlanned || s.Detail != "CPU at most 70%" {
		t.Errorf("max %+v", s)
	}
	// elsewhere: Windows only
	e.Power, e.Procs = Power{}, Procs{}
	if s := stepOf(e.Plan(c), StepBoost); s.Code != CodeUnsupported || s.Message != "Windows only" {
		t.Errorf("unsupported %+v", s)
	}
}

// After a crash: restored at startup, unless the mode should still be on (then what the restart lost is applied).
func TestRecover(t *testing.T) {
	p, pr := newFakePower(), newFakeProcs(procs()...)
	e, sv, _, _ := engine(t, p, pr)
	e.Enter(screenOffDefaults(), Decision{On: true, Source: ByAuto})
	e.SetManual(&Manual{On: true})

	// a new Orbit after a crash: its keep awake is gone, a throttled process ended meanwhile
	pr.dead[11] = true
	e2, _, _, sysAwake2 := engine(t, p, pr)
	e2.Saver, e2.Path = sv, e.Path
	steps := e2.Recover(true, screenOffDefaults())
	if !*sysAwake2 || stepOf(steps, StepKeepAwake).Status != StatusOK || !e2.Running() {
		t.Errorf("keep awake not back: %+v", steps)
	}
	if st := e2.State(); len(st.Procs) != 2 || st.Manual == nil || !st.Manual.On {
		t.Errorf("state after recover: %+v", st)
	}

	// another crash; this time the mode should be off
	e3, _, _, _ := engine(t, p, pr)
	e3.Saver, e3.Path = sv, e.Path
	e3.Recover(false, screenOffDefaults())
	if e3.Running() || sv.on || p.get("saver", SetProcThrottleMx, true) != 100 || pr.eff[10] {
		t.Error("not restored after the crash")
	}
	if st := e3.State(); st.Manual == nil {
		t.Error("the manual choice was lost")
	}
	// nothing saved: nothing
	e4, _, _, _ := engine(t, p, pr)
	if e4.Recover(false, screenOffDefaults()) != nil || e4.Recover(true, screenOffDefaults()) != nil {
		t.Error("recover with nothing saved")
	}
	// an unreadable file counts as on with nothing to restore: it goes
	os.WriteFile(e4.Path, []byte("{nope"), 0o600)
	e5, _, _, _ := engine(t, p, pr)
	e5.Path = e4.Path
	e5.Recover(false, screenOffDefaults())
	if _, err := os.Stat(e4.Path); !os.IsNotExist(err) {
		t.Error("broken state file kept")
	}
}

// The state is on disk before each change: a crash in the middle still knows what to restore.
func TestStateSavedBeforeChanges(t *testing.T) {
	p, pr := newFakePower(), newFakeProcs(procs()...)
	e, _, _, _ := engine(t, p, pr)
	var seen []State
	p2 := e.Power
	e.Power.Write = func(scheme, sub, setting string, ac bool, v uint32) error {
		seen = append(seen, readState(t, e.Path))
		return p2.Write(scheme, sub, setting, ac, v)
	}
	pr2 := e.Procs
	e.Procs.SetEfficiency = func(pid int, created int64) error {
		st := readState(t, e.Path)
		if !slices.ContainsFunc(st.Procs, func(x Throttled) bool { return x.PID == pid }) {
			t.Errorf("pid %d throttled before it was saved", pid)
		}
		return pr2.SetEfficiency(pid, created)
	}
	e.Enter(screenOffDefaults(), Decision{On: true})
	for _, st := range seen {
		if !st.On || !st.PowerSaverSet || st.Scheme == "" || len(st.Settings) == 0 {
			t.Fatalf("a value was written before it was saved: %+v", st)
		}
	}
}

func readState(t *testing.T, path string) State {
	t.Helper()
	var st State
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &st) != nil {
		t.Fatalf("state: %v %s", err, b)
	}
	return st
}

func TestManualAndPauseSurviveRestart(t *testing.T) {
	p, pr := newFakePower(), newFakeProcs()
	e, _, _, _ := engine(t, p, pr)
	e.SetManual(&Manual{On: true, Until: t0})
	e.SetPause(&Pause{Until: t0, By: "Claude Code"})
	e2 := &Engine{Path: e.Path}
	st := e2.State()
	if st.Manual == nil || !st.Manual.Until.Equal(t0) || st.Pause == nil || st.Pause.By != "Claude Code" || st.On {
		t.Errorf("%+v", st)
	}
	e2.SetManual(nil)
	e2.SetPause(nil)
	if _, err := os.Stat(e.Path); !os.IsNotExist(err) {
		t.Error("empty state file kept")
	}
}

func TestWatchdogThrottleIsRestored(t *testing.T) {
	p, pr := newFakePower(), newFakeProcs(procs()...)
	e, _, _, _ := engine(t, p, pr)
	node := procs()[4]
	if err := e.Throttle(node, screenOffDefaults(), false); err == nil {
		t.Error("a protected process was throttled")
	}
	c := screenOffDefaults()
	if err := e.Throttle(node, c, true); err != nil || !pr.eff[13] || !e.Throttled(13, 103) {
		t.Fatalf("forced throttle of a protected process: %v", err)
	}
	if err := e.Throttle(procs()[0], c, true); err == nil {
		t.Error("Orbithread was throttled")
	}
	e.Enter(screenOffDefaults(), Decision{On: true})
	e.Exit()
	if pr.eff[13] {
		t.Error("watchdog throttle not restored on exit")
	}
}

func TestWatchdogThrottleRestoredWhileOff(t *testing.T) {
	p, pr := newFakePower(), newFakeProcs(procs()...)
	e, _, _, _ := engine(t, p, pr)
	node := procs()[4]
	if err := e.Throttle(node, screenOffDefaults(), true); err != nil || !pr.eff[13] {
		t.Fatalf("throttle: %v", err)
	}
	if n := e.RestoreWatchdogThrottles(); n != 1 || pr.eff[13] || e.Throttled(13, 103) {
		t.Fatalf("restored %d, still throttled %v", n, pr.eff[13])
	}
}

// The screen is left alone until the user turns "screenOff" on, also with a config from before the setting, which
// has the minutes only. Keep awake keeps it on as well.
func TestScreenOffOnlyWhenTurnedOn(t *testing.T) {
	off := 0
	e, _, userAwake, _ := engine(t, newFakePower(), newFakeProcs())
	e.Power = Power{ScreenOff: func() error { off++; return nil }} // a Mac
	old := Defaults()
	if err := json.Unmarshal([]byte(`{"profile":{"screenOffAfterMinutes":2}}`), &old); err != nil {
		t.Fatal(err)
	}
	steps, err := e.Enter(old, Decision{On: true})
	if err != nil {
		t.Fatal(err)
	}
	if s := stepOf(steps, StepScreen); s.Status != StatusSkipped {
		t.Errorf("screen %+v", s)
	}
	if e.ScreenTick(old, time.Hour); off != 0 {
		t.Fatal("the screen was turned off without the setting")
	}
	on := screenOffDefaults()
	*userAwake = true
	if e.ScreenTick(on, time.Hour); off != 0 {
		t.Fatal("the screen was turned off while Keep awake is on")
	}
	*userAwake = false
	e.ScreenTick(on, time.Minute)
	if off != 0 {
		t.Fatal("too early")
	}
	e.ScreenTick(on, 2*time.Minute)
	e.ScreenTick(on, 3*time.Minute)
	if off != 1 {
		t.Errorf("turned off %d times, not once", off)
	}
}
