// SPDX-License-Identifier: GPL-3.0-or-later

package codingmode

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"orbit/internal/platform"
)

// Step ids, in the order Enter runs them (Exit runs them backwards).
const (
	StepSave        = "save"
	StepPowerSaver  = "power-saver"
	StepKeepAwake   = "keep-awake"
	StepScreen      = "screen-timeout"
	StepBoost       = "cpu-boost"
	StepMax         = "cpu-max"
	StepEfficiency  = "efficiency"
	StatusOK        = "ok"
	StatusFailed    = "failed"
	StatusSkipped   = "skipped"
	StatusPlanned   = "planned" // Plan: what Enter would do
	CodeNeedsAdmin  = "needs-admin"
	CodeUnsupported = "unsupported"
)

// Step is one change Enter or Exit made (or Plan would make), with how it went.
type Step struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Detail  string `json:"detail,omitempty"` // what is (or would be) changed, in words
	Status  string `json:"status"`           // ok | failed | skipped | planned
	Code    string `json:"code,omitempty"`   // needs-admin | unsupported
	Message string `json:"message,omitempty"`
}

// Saved is a power setting's values before Coding mode changed it (nil = not read, left alone).
type Saved struct {
	Step    string  `json:"step"` // cpu-boost | cpu-max | screen-timeout
	Sub     string  `json:"sub"`
	Setting string  `json:"setting"`
	AC      *uint32 `json:"ac,omitempty"`
	DC      *uint32 `json:"dc,omitempty"`
	Admin   bool    `json:"admin,omitempty"` // written with admin rights (Elevate): the restore may need them too
}

// Throttled is a process put in efficiency mode, with what to give it back.
type Throttled struct {
	PID         int       `json:"pid"`
	Created     int64     `json:"createTime"`
	Name        string    `json:"name"`
	OldClass    uint32    `json:"oldPriorityClass"`
	OldThrottle *Throttle `json:"oldThrottle,omitempty"` // nil: unknown, restored to "system decides"
	ByWatchdog  bool      `json:"byWatchdog,omitempty"`
}

// State is coding-state.json: what to restore, written before each change is made. Manual and Pause outlive the
// mode (an "until 09:00" survives a restart).
type State struct {
	On              bool        `json:"on"`
	Source          string      `json:"source,omitempty"`
	Until           time.Time   `json:"until,omitzero"`
	StartedAt       time.Time   `json:"startedAt,omitzero"`
	PowerSaverWasOn bool        `json:"powerSaverWasOn"`
	PowerSaverSet   bool        `json:"powerSaverSet,omitempty"` // Coding mode turned it on: Exit turns it off
	KeepAwakeWasOn  bool        `json:"keepAwakeWasOn"`
	KeepAwakeSet    bool        `json:"keepAwakeSet,omitempty"`
	Scheme          string      `json:"scheme,omitempty"` // the plan whose values were changed
	Settings        []Saved     `json:"settings,omitempty"`
	Procs           []Throttled `json:"procs,omitempty"`
	Manual          *Manual     `json:"manual,omitempty"`
	Pause           *Pause      `json:"pause,omitempty"`
}

// Saver is the power saver button (powersave.Saver).
type Saver interface {
	Active() bool
	On() (failed []string, err error)
	Off() (failed []string, err error)
}

// ElevateProcessorSettings, when set (Windows: cmd/orbit, `Orbit.exe coding-admin` through one UAC prompt), writes
// the CPU boost and maximum values (each Saved's AC and DC; nil = left alone) on scheme with admin rights and applies
// the plan again. Enter never calls it: a refused write is reported as needs-admin, the server asks the user, and
// Elevate writes them on a yes. Exit uses it for the values Elevate wrote when the per-user restore is refused.
var ElevateProcessorSettings func(scheme string, values []Saved) error

// Engine turns Coding mode's profile on and off with an exact restore. The zero value is unusable: New fills it.
type Engine struct {
	Path        string // coding-state.json; "" keeps the state in memory only (tests, demo)
	Power       Power
	Procs       Procs
	Saver       Saver               // nil: no power saver on this machine
	KeepAwake   func() bool         // the user's own Keep awake is on (then Coding mode leaves it alone)
	SystemAwake func(on bool) error // keep the system awake, the display may sleep
	Self        int                 // Orbit's own pid: never touched

	mu         sync.Mutex
	st         State
	loaded     bool
	needsAdmin bool
	last       []Step
	screenOff  bool // Mac: the display was turned off for this idle stretch
}

// New is the engine on this machine's power and process APIs, with its state in ConfigDir\coding-state.json.
func New(saver Saver, keepAwake func() bool) *Engine {
	return &Engine{Path: filepath.Join(platform.ConfigDir(), "coding-state.json"), Power: sysPower, Procs: sysProcs,
		Saver: saver, KeepAwake: keepAwake, SystemAwake: platform.SetSystemAwake, Self: os.Getpid()}
}

// loadLocked reads the state file once. A file that can't be parsed is treated as on with nothing saved (so the
// mode ends and the file goes) rather than ignored.
func (e *Engine) loadLocked() {
	if e.loaded {
		return
	}
	e.loaded = true
	if e.Path == "" {
		return
	}
	b, err := os.ReadFile(e.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil || json.Unmarshal(b, &e.st) != nil {
		e.st = State{On: true}
	}
}

func (e *Engine) saveLocked() error {
	if e.Path == "" {
		return nil
	}
	if !e.st.On && e.st.Manual == nil && e.st.Pause == nil && len(e.st.Procs) == 0 {
		if err := os.Remove(e.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, _ := json.MarshalIndent(e.st, "", "  ")
	tmp := e.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, e.Path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// State is a copy of the saved state.
func (e *Engine) State() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	st := e.st
	st.Settings, st.Procs = slices.Clone(st.Settings), slices.Clone(st.Procs)
	if st.Manual != nil {
		m := *st.Manual
		st.Manual = &m
	}
	if st.Pause != nil {
		p := *st.Pause
		st.Pause = &p
	}
	return st
}

// SetManual saves a choice by hand (nil = none).
func (e *Engine) SetManual(m *Manual) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	e.st.Manual = m
	return e.saveLocked()
}

// SetPause saves an agent's pause (nil = none).
func (e *Engine) SetPause(p *Pause) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	e.st.Pause = p
	return e.saveLocked()
}

// NeedsAdmin: a CPU setting was refused without admin rights the last time Coding mode came on.
func (e *Engine) NeedsAdmin() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.needsAdmin }

// LastSteps are the steps of the last Enter or Exit.
func (e *Engine) LastSteps() []Step { e.mu.Lock(); defer e.mu.Unlock(); return slices.Clone(e.last) }

// change is one power setting cfg writes, with its new value.
type change struct {
	step, name, sub, setting string
	v                        uint32
}

// settingsFor are the power settings cfg changes, with their new values.
func settingsFor(cfg Config) []change {
	p := cfg.Profile
	var out []change
	if n := p.screenMinutes(); n > 0 {
		out = append(out, change{StepScreen, "Screen turns off", SubVideo, SetVideoIdle, uint32(n * 60)})
	}
	return append(out, change{StepBoost, "CPU boost", SubProcessor, SetPerfBoostMode, BoostValue(p.CPUBoost)},
		change{StepMax, "CPU maximum", SubProcessor, SetProcThrottleMx, uint32(p.CPUMaxPercent)})
}

func settingDetail(step string, v uint32) string {
	switch step {
	case StepScreen:
		return fmt.Sprintf("Screen turns off after %d min", v/60)
	case StepBoost:
		return map[uint32]string{0: "CPU boost off", 2: "CPU boost on", 3: "CPU boost efficient"}[v]
	}
	return fmt.Sprintf("CPU at most %d%%", v)
}

// Plan lists every change Enter would make with cfg, without changing anything (dry run).
func (e *Engine) Plan(cfg Config) []Step {
	p := cfg.Profile
	steps := []Step{{ID: StepSave, Name: "Save the current settings", Detail: "coding-state.json", Status: StatusPlanned}}
	switch {
	case !p.PowerSaver:
		steps = append(steps, Step{ID: StepPowerSaver, Name: "Power saver", Detail: "Not in the profile", Status: StatusSkipped})
	case e.Saver == nil:
		steps = append(steps, unsupported(StepPowerSaver, "Power saver"))
	case e.Saver.Active():
		steps = append(steps, Step{ID: StepPowerSaver, Name: "Power saver", Detail: "Already on: left on", Status: StatusSkipped})
	default:
		steps = append(steps, Step{ID: StepPowerSaver, Name: "Power saver", Detail: "Turn on", Status: StatusPlanned})
	}
	switch {
	case !p.KeepAwake:
		steps = append(steps, Step{ID: StepKeepAwake, Name: "Keep awake", Detail: "Not in the profile", Status: StatusSkipped})
	case e.SystemAwake == nil:
		steps = append(steps, unsupported(StepKeepAwake, "Keep awake"))
	case e.KeepAwake != nil && e.KeepAwake():
		steps = append(steps, Step{ID: StepKeepAwake, Name: "Keep awake", Detail: "Already on: left on", Status: StatusSkipped})
	default:
		steps = append(steps, Step{ID: StepKeepAwake, Name: "Keep awake", Detail: "The PC stays awake; the screen may turn off", Status: StatusPlanned})
	}
	for _, s := range settingsFor(cfg) {
		switch {
		case e.Power.Write == nil && s.step == StepScreen && e.Power.ScreenOff != nil:
			steps = append(steps, Step{ID: s.step, Name: s.name, Detail: settingDetail(s.step, s.v) + " without input", Status: StatusPlanned})
		case e.Power.Write == nil:
			steps = append(steps, unsupported(s.step, s.name))
		default:
			steps = append(steps, Step{ID: s.step, Name: s.name, Detail: settingDetail(s.step, s.v), Status: StatusPlanned})
		}
	}
	if p.screenMinutes() == 0 {
		steps = append(steps, Step{ID: StepScreen, Name: "Screen turns off", Detail: "Left as it is", Status: StatusSkipped})
	}
	switch {
	case !p.EfficiencyMode.Enabled:
		steps = append(steps, Step{ID: StepEfficiency, Name: "Efficiency mode", Detail: "Not in the profile", Status: StatusSkipped})
	case e.Procs.List == nil || e.Procs.SetEfficiency == nil:
		steps = append(steps, unsupported(StepEfficiency, "Efficiency mode"))
	default:
		targets, _ := e.targets(cfg, nil)
		detail := "No listed app is running"
		if len(targets) > 0 {
			detail = "For " + countNames(targets)
		}
		steps = append(steps, Step{ID: StepEfficiency, Name: "Efficiency mode", Detail: detail, Status: StatusPlanned})
	}
	return steps
}

func unsupported(id, name string) Step {
	return Step{ID: id, Name: name, Status: StatusSkipped, Code: CodeUnsupported, Message: ErrUnsupported.Error()}
}

// countNames is "chrome.exe ×8, Teams.exe" for a list of processes.
func countNames(ps []Proc) string {
	n := map[string]int{}
	for _, p := range ps {
		n[p.Name]++
	}
	names := make([]string, 0, len(n))
	for k := range n {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		return n[names[i]] > n[names[j]] || n[names[i]] == n[names[j]] && names[i] < names[j]
	})
	parts := make([]string, len(names))
	for i, k := range names {
		parts[i] = k
		if n[k] > 1 {
			parts[i] += fmt.Sprintf(" ×%d", n[k])
		}
	}
	return strings.Join(parts, ", ")
}

// isOrbit: Orbit itself, by pid or program name.
func (e *Engine) isOrbit(p Proc) bool {
	return p.PID == e.Self || isOrbitName(p.Name)
}

// targets are the running processes efficiency mode is for and that aren't throttled already: listed apps of this
// user, never a protected one or Orbit.
func (e *Engine) targets(cfg Config, have []Throttled) ([]Proc, error) {
	ps, err := e.Procs.List()
	if err != nil {
		return nil, err
	}
	ef := cfg.Profile.EfficiencyMode
	var out []Proc
	for _, p := range ps {
		if p.Owner != OwnerSelf || e.isOrbit(p) || !MatchAny(ef.Apps, p.Name) || MatchAny(ef.Protect, p.Name) {
			continue
		}
		if slices.ContainsFunc(have, func(t Throttled) bool { return t.PID == p.PID && t.Created == p.Created }) {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

// Enter turns Coding mode on with cfg's profile: it saves the state first, then power saver (unless it is on
// already), keep awake for the system only (unless the user's Keep awake is on), the screen timeout, CPU boost and
// maximum state on the active plan, and efficiency mode. Each change's undo is on disk before the change is made.
// Already on: the source and end are updated and efficiency mode is re-applied. err only when nothing could start
// (the state couldn't be saved).
func (e *Engine) Enter(cfg Config, d Decision) ([]Step, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	if e.st.On {
		e.st.Source, e.st.Until = d.Source, d.Until
		e.saveLocked()
		e.reapplyLocked(cfg)
		return nil, nil
	}
	p := cfg.Profile
	st := &e.st
	st.On, st.Source, st.Until, st.StartedAt = true, d.Source, d.Until, time.Now().UTC()
	st.PowerSaverWasOn = e.Saver != nil && e.Saver.Active()
	st.KeepAwakeWasOn = e.KeepAwake != nil && e.KeepAwake()
	st.PowerSaverSet, st.KeepAwakeSet, st.Scheme, st.Settings = false, false, "", nil
	if err := e.saveLocked(); err != nil {
		st.On = false
		e.last = []Step{{ID: StepSave, Name: "Save the current settings", Status: StatusFailed, Message: err.Error()}}
		return slices.Clone(e.last), fmt.Errorf("couldn't save the current settings: %w", err)
	}
	steps := []Step{{ID: StepSave, Name: "Save the current settings", Detail: "coding-state.json", Status: StatusOK}}
	e.needsAdmin = false

	// power saver
	ps := Step{ID: StepPowerSaver, Name: "Power saver", Status: StatusOK, Detail: "Turned on"}
	switch {
	case !p.PowerSaver:
		ps.Status, ps.Detail = StatusSkipped, "Not in the profile"
	case e.Saver == nil:
		ps = unsupported(StepPowerSaver, "Power saver")
	case st.PowerSaverWasOn:
		ps.Status, ps.Detail = StatusSkipped, "Already on: left on"
	default:
		st.PowerSaverSet = true // before: a crash in On still turns it off again
		e.saveLocked()
		failed, err := e.Saver.On()
		switch {
		case err != nil:
			st.PowerSaverSet = e.Saver.Active()
			ps.Status, ps.Message = StatusFailed, err.Error()
		case len(failed) > 0:
			ps.Message = "Couldn't change: " + strings.Join(failed, ", ")
		}
		e.saveLocked()
	}
	steps = append(steps, ps)

	// keep awake, the system only
	ka := Step{ID: StepKeepAwake, Name: "Keep awake", Status: StatusOK, Detail: "The PC stays awake; the screen may turn off"}
	switch {
	case !p.KeepAwake:
		ka.Status, ka.Detail = StatusSkipped, "Not in the profile"
	case e.SystemAwake == nil:
		ka = unsupported(StepKeepAwake, "Keep awake")
	case st.KeepAwakeWasOn:
		ka.Status, ka.Detail = StatusSkipped, "Already on: left on"
	default:
		st.KeepAwakeSet = true
		e.saveLocked()
		if err := e.SystemAwake(true); err != nil {
			st.KeepAwakeSet = false
			ka.Status, ka.Message, ka.Code = StatusFailed, err.Error(), codeOf(err)
			if ka.Code == CodeUnsupported {
				ka = unsupported(StepKeepAwake, "Keep awake")
			}
			e.saveLocked()
		}
	}
	steps = append(steps, ka)

	// screen timeout, CPU boost and maximum on the active plan
	steps = append(steps, e.writeSettingsLocked(cfg)...)

	// efficiency mode
	steps = append(steps, e.efficiencyLocked(cfg))
	e.last = slices.Clone(steps)
	return steps, nil
}

func codeOf(err error) string {
	switch {
	case errors.Is(err, ErrAccessDenied):
		return CodeNeedsAdmin
	case errors.Is(err, ErrUnsupported), errors.Is(err, platform.ErrUnsupported):
		return CodeUnsupported
	}
	return ""
}

// writeSettingsLocked reads, saves and then writes each power setting (AC and DC) on the active plan, and applies the
// plan again so they take effect.
func (e *Engine) writeSettingsLocked(cfg Config) []Step {
	var steps []Step
	list := settingsFor(cfg)
	if cfg.Profile.screenMinutes() == 0 {
		steps = append(steps, Step{ID: StepScreen, Name: "Screen turns off", Detail: "Left as it is", Status: StatusSkipped})
	}
	if e.Power.Write == nil || e.Power.ActiveScheme == nil {
		for _, s := range list {
			if s.step == StepScreen && e.Power.ScreenOff != nil { // Mac: Orbit turns the display off (ScreenTick)
				steps = append(steps, Step{ID: s.step, Name: s.name, Detail: settingDetail(s.step, s.v) + " without input", Status: StatusOK})
				continue
			}
			steps = append(steps, unsupported(s.step, s.name))
		}
		return steps
	}
	scheme, err := e.Power.ActiveScheme()
	if err != nil {
		for _, s := range list {
			steps = append(steps, Step{ID: s.step, Name: s.name, Status: StatusFailed, Message: "couldn't read the power plan: " + err.Error()})
		}
		return steps
	}
	e.st.Scheme = scheme
	wrote := false
	for _, s := range list {
		step := Step{ID: s.step, Name: s.name, Detail: settingDetail(s.step, s.v), Status: StatusOK}
		sv := Saved{Step: s.step, Sub: s.sub, Setting: s.setting}
		if v, err := e.Power.Read(scheme, s.sub, s.setting, true); err == nil {
			sv.AC = &v
		}
		if v, err := e.Power.Read(scheme, s.sub, s.setting, false); err == nil {
			sv.DC = &v
		}
		if sv.AC == nil && sv.DC == nil {
			step.Status, step.Message = StatusFailed, "couldn't read the current value"
			steps = append(steps, step)
			continue
		}
		e.st.Settings = append(e.st.Settings, sv)
		if err := e.saveLocked(); err != nil {
			e.st.Settings = e.st.Settings[:len(e.st.Settings)-1]
			step.Status, step.Message = StatusFailed, "couldn't save the current value: "+err.Error()
			steps = append(steps, step)
			continue
		}
		var werr error
		for _, ac := range []bool{true, false} {
			if (ac && sv.AC == nil) || (!ac && sv.DC == nil) {
				continue
			}
			if err := e.Power.Write(scheme, s.sub, s.setting, ac, s.v); err != nil && werr == nil {
				werr = err
			} else if err == nil {
				wrote = true
			}
		}
		if werr != nil {
			step.Status, step.Code, step.Message = StatusFailed, codeOf(werr), werr.Error()
			if step.Code == CodeNeedsAdmin {
				e.needsAdmin = true
				step.Message = "Windows needs admin rights to change this on this PC"
			}
		}
		steps = append(steps, step)
	}
	if wrote && e.Power.Apply != nil {
		if err := e.Power.Apply(scheme); err != nil {
			steps = append(steps, Step{ID: StepMax, Name: "Apply the power plan", Status: StatusFailed, Message: err.Error()})
		}
	}
	return steps
}

// efficiencyLocked puts the listed apps in efficiency mode, saving each one's priority first.
func (e *Engine) efficiencyLocked(cfg Config) Step {
	st := Step{ID: StepEfficiency, Name: "Efficiency mode", Status: StatusOK}
	switch {
	case !cfg.Profile.EfficiencyMode.Enabled:
		st.Status, st.Detail = StatusSkipped, "Not in the profile"
		return st
	case e.Procs.List == nil || e.Procs.SetEfficiency == nil || e.Procs.ReadPriority == nil:
		return unsupported(StepEfficiency, "Efficiency mode")
	}
	done, failed, err := e.throttleLocked(cfg)
	switch {
	case err != nil:
		st.Status, st.Message = StatusFailed, err.Error()
	case len(done) == 0 && failed == 0:
		st.Detail = "No listed app is running"
	default:
		st.Detail = "For " + countNames(done)
		if failed > 0 {
			st.Message = fmt.Sprintf("Couldn't change %d", failed)
		}
	}
	return st
}

// throttleLocked throttles the targets not throttled yet.
func (e *Engine) throttleLocked(cfg Config) (done []Proc, failed int, err error) {
	targets, err := e.targets(cfg, e.st.Procs)
	if err != nil {
		return nil, 0, err
	}
	// forget the ones that ended (browsers start and end helpers all day): nothing to give back to them
	if e.Procs.Alive != nil {
		n := len(e.st.Procs)
		e.st.Procs = slices.DeleteFunc(e.st.Procs, func(t Throttled) bool { return !e.Procs.Alive(t.PID, t.Created) })
		if len(e.st.Procs) != n && len(targets) == 0 {
			e.saveLocked()
		}
	}
	for _, p := range targets {
		if e.throttleOneLocked(p, false) == nil {
			done = append(done, p)
		} else {
			failed++
		}
	}
	return done, failed, nil
}

func (e *Engine) throttleOneLocked(p Proc, watchdog bool) error {
	if e.Procs.ReadPriority == nil || e.Procs.SetEfficiency == nil {
		return ErrUnsupported
	}
	class, thr, err := e.Procs.ReadPriority(p.PID, p.Created)
	if err != nil {
		return err
	}
	e.st.Procs = append(e.st.Procs, Throttled{PID: p.PID, Created: p.Created, Name: p.Name, OldClass: class, OldThrottle: thr, ByWatchdog: watchdog})
	if err := e.saveLocked(); err != nil {
		e.st.Procs = e.st.Procs[:len(e.st.Procs)-1]
		return err
	}
	if err := e.Procs.SetEfficiency(p.PID, p.Created); err != nil {
		e.st.Procs = slices.DeleteFunc(e.st.Procs, func(t Throttled) bool { return t.PID == p.PID && t.Created == p.Created })
		e.saveLocked()
		return err
	}
	return nil
}

// Reapply puts newly started listed apps in efficiency mode (every 30 s while on); it returns how many.
func (e *Engine) Reapply(cfg Config) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	return e.reapplyLocked(cfg)
}

func (e *Engine) reapplyLocked(cfg Config) int {
	if !e.st.On || !cfg.Profile.EfficiencyMode.Enabled || e.Procs.List == nil || e.Procs.SetEfficiency == nil {
		return 0
	}
	done, _, _ := e.throttleLocked(cfg)
	return len(done)
}

// Throttle puts one process in efficiency mode for the watchdog (saved like the others: Exit gives its priority
// back; until then it stays throttled). Orbit and other users' processes are refused; protected ones too unless
// force (the user tapped Throttle, or the watchdog found it orphaned: the protect list only keeps the profile's
// efficiency mode off them).
func (e *Engine) Throttle(p Proc, cfg Config, force bool) error {
	if e.isOrbit(p) || p.Owner != OwnerSelf || (!force && MatchAny(cfg.Profile.EfficiencyMode.Protect, p.Name)) {
		return fmt.Errorf("%s is never throttled", p.Name)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	if slices.ContainsFunc(e.st.Procs, func(t Throttled) bool { return t.PID == p.PID && t.Created == p.Created }) {
		return nil
	}
	return e.throttleOneLocked(p, true)
}

// Throttled reports whether the process is in efficiency mode through Orbit.
func (e *Engine) Throttled(pid int, created int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	return slices.ContainsFunc(e.st.Procs, func(t Throttled) bool { return t.PID == pid && t.Created == created })
}

// Elevate writes cfg's CPU boost and maximum with admin rights (ElevateProcessorSettings: one UAC prompt) after the
// user allowed it, on the plan Enter saved them from; their old values are already saved, and Exit restores them the
// same way if it must. Not on, nothing saved or no helper: an error.
func (e *Engine) Elevate(cfg Config) ([]Step, error) {
	if ElevateProcessorSettings == nil {
		return nil, ErrUnsupported
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	if !e.st.On || e.st.Scheme == "" {
		return nil, errors.New("Coding mode isn't on")
	}
	want := map[string]change{}
	for _, c := range settingsFor(cfg) {
		if c.step != StepScreen {
			want[c.setting] = c
		}
	}
	var vals []Saved
	var idx []int
	for i, sv := range e.st.Settings {
		c, ok := want[sv.Setting]
		if !ok {
			continue
		}
		v := Saved{Step: sv.Step, Sub: sv.Sub, Setting: sv.Setting}
		if sv.AC != nil {
			v.AC = &c.v
		}
		if sv.DC != nil {
			v.DC = &c.v
		}
		vals, idx = append(vals, v), append(idx, i)
	}
	if len(vals) == 0 {
		return nil, errors.New("no CPU setting to change")
	}
	for _, i := range idx { // saved first: a crash during the prompt still restores with admin rights
		e.st.Settings[i].Admin = true
	}
	if err := e.saveLocked(); err != nil {
		return nil, err
	}
	err := ElevateProcessorSettings(e.st.Scheme, vals)
	var steps []Step
	for _, v := range vals {
		c := want[v.Setting]
		st := Step{ID: c.step, Name: c.name, Detail: settingDetail(c.step, c.v) + " (with admin rights)", Status: StatusOK}
		if err != nil {
			st.Status, st.Message = StatusFailed, err.Error()
		}
		steps = append(steps, st)
	}
	if err != nil {
		for _, i := range idx {
			e.st.Settings[i].Admin = false
		}
		e.saveLocked()
		return steps, err
	}
	e.needsAdmin = false
	for i := range e.last { // the last run's steps show the settings as changed now
		for _, st := range steps {
			if e.last[i].ID == st.ID && e.last[i].Code == CodeNeedsAdmin {
				e.last[i] = st
			}
		}
	}
	return steps, nil
}

// Exit restores everything Enter changed, in reverse order (efficiency mode, the power settings, keep awake, power
// saver), and forgets it; Manual and Pause are kept. Off already: nothing.
// RestoreWatchdogThrottles gives the processes the watchdog throttled while Coding mode was off their priority back
// (the user is back, or the watchdog was turned off); while the mode is on, Exit does that. It returns how many.
func (e *Engine) RestoreWatchdogThrottles() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	if e.st.On || e.Procs.Restore == nil {
		return 0
	}
	n := 0
	keep := e.st.Procs[:0]
	for _, t := range e.st.Procs {
		if !t.ByWatchdog {
			keep = append(keep, t)
			continue
		}
		if err := e.Procs.Restore(t.PID, t.Created, t.OldClass, t.OldThrottle); err == nil {
			n++
		}
	}
	if len(keep) != len(e.st.Procs) {
		e.st.Procs = keep
		e.saveLocked()
	}
	return n
}

func (e *Engine) Exit() []Step {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	if !e.st.On {
		return nil
	}
	st := &e.st
	var steps []Step

	if len(st.Procs) > 0 {
		step := Step{ID: StepEfficiency, Name: "Efficiency mode", Status: StatusOK}
		var back []Proc
		failed := 0
		for _, t := range st.Procs {
			if e.Procs.Restore == nil {
				failed++
				continue
			}
			err := e.Procs.Restore(t.PID, t.Created, t.OldClass, t.OldThrottle)
			switch {
			case err == nil:
				back = append(back, Proc{Name: t.Name})
			case errors.Is(err, ErrGone):
			default:
				failed++
			}
		}
		step.Detail = "Back to normal"
		if len(back) > 0 {
			step.Detail = "Back to normal for " + countNames(back)
		}
		if failed > 0 {
			step.Status, step.Message = StatusFailed, fmt.Sprintf("Couldn't restore %d", failed)
		}
		steps = append(steps, step)
		st.Procs = nil
	}

	if len(st.Settings) > 0 {
		wrote := false
		var admin []Saved // refused, but written with admin rights before: restored the same way, together
		var adminAt []int
		for i := len(st.Settings) - 1; i >= 0; i-- {
			sv := st.Settings[i]
			step := Step{ID: sv.Step, Name: map[string]string{StepScreen: "Screen turns off", StepBoost: "CPU boost", StepMax: "CPU maximum"}[sv.Step],
				Detail: "Restored", Status: StatusOK}
			denied := false
			for _, v := range []struct {
				ac  bool
				was *uint32
			}{{true, sv.AC}, {false, sv.DC}} {
				if v.was == nil {
					continue
				}
				if e.Power.Write == nil {
					step.Status, step.Message = StatusFailed, ErrUnsupported.Error()
					break
				}
				if err := e.Power.Write(st.Scheme, sv.Sub, sv.Setting, v.ac, *v.was); err != nil {
					step.Status, step.Code, step.Message = StatusFailed, codeOf(err), err.Error()
					denied = denied || errors.Is(err, ErrAccessDenied)
				} else {
					wrote = true
				}
			}
			if denied && sv.Admin && sv.Step != StepScreen && ElevateProcessorSettings != nil {
				admin, adminAt = append(admin, sv), append(adminAt, len(steps))
			}
			steps = append(steps, step)
		}
		if len(admin) > 0 {
			err := ElevateProcessorSettings(st.Scheme, admin)
			for _, i := range adminAt {
				if err == nil {
					steps[i].Status, steps[i].Code, steps[i].Message, steps[i].Detail = StatusOK, "", "", "Restored with admin rights"
				} else {
					steps[i].Message = "Couldn't restore with admin rights: " + err.Error()
				}
			}
		}
		if wrote && e.Power.Apply != nil { // the plan in use now (the saved one, or another the user picked meanwhile)
			cur := st.Scheme
			if e.Power.ActiveScheme != nil {
				if a, err := e.Power.ActiveScheme(); err == nil {
					cur = a
				}
			}
			e.Power.Apply(cur)
		}
		st.Settings, st.Scheme = nil, ""
	}

	if st.KeepAwakeSet {
		step := Step{ID: StepKeepAwake, Name: "Keep awake", Detail: "Off again", Status: StatusOK}
		if e.SystemAwake != nil {
			if err := e.SystemAwake(false); err != nil {
				step.Status, step.Message = StatusFailed, err.Error()
			}
		}
		steps = append(steps, step)
	} else if st.KeepAwakeWasOn {
		steps = append(steps, Step{ID: StepKeepAwake, Name: "Keep awake", Detail: "Was on before: left on", Status: StatusSkipped})
	}

	if st.PowerSaverSet {
		step := Step{ID: StepPowerSaver, Name: "Power saver", Detail: "Off again", Status: StatusOK}
		if e.Saver != nil {
			failed, err := e.Saver.Off()
			switch {
			case err != nil:
				step.Status, step.Message = StatusFailed, err.Error()
			case len(failed) > 0:
				step.Status, step.Message = StatusFailed, "Couldn't restore: "+strings.Join(failed, ", ")
			}
		}
		steps = append(steps, step)
	} else if st.PowerSaverWasOn {
		steps = append(steps, Step{ID: StepPowerSaver, Name: "Power saver", Detail: "Was on before: left on", Status: StatusSkipped})
	}

	manual, pause := st.Manual, st.Pause
	e.st = State{Manual: manual, Pause: pause}
	e.screenOff = false
	if err := e.saveLocked(); err != nil {
		steps = append(steps, Step{ID: StepSave, Name: "Forget the saved settings", Status: StatusFailed, Message: err.Error()})
	}
	e.last = slices.Clone(steps)
	return steps
}

// Recover runs at startup. Nothing saved: nothing. The mode was on (Orbit crashed or the PC restarted): if it should
// still be on, what a restart lost is applied again (keep awake, efficiency mode for the apps running now); else
// everything is restored.
func (e *Engine) Recover(shouldBeOn bool, cfg Config) []Step {
	e.mu.Lock()
	e.loadLocked()
	on := e.st.On
	if on && shouldBeOn {
		var steps []Step
		if e.st.KeepAwakeSet && e.SystemAwake != nil { // a process's execution state ends with it
			step := Step{ID: StepKeepAwake, Name: "Keep awake", Detail: "On again", Status: StatusOK}
			if err := e.SystemAwake(true); err != nil {
				step.Status, step.Message = StatusFailed, err.Error()
			}
			steps = append(steps, step)
		}
		// processes throttled before the restart that are gone or reused are forgotten; the rest keep their saved values
		if e.Procs.Alive != nil {
			e.st.Procs = slices.DeleteFunc(e.st.Procs, func(t Throttled) bool { return !e.Procs.Alive(t.PID, t.Created) })
			e.saveLocked()
		}
		if cfg.Profile.EfficiencyMode.Enabled && e.Procs.List != nil {
			steps = append(steps, e.efficiencyLocked(cfg))
		}
		e.mu.Unlock()
		return steps
	}
	e.mu.Unlock()
	if on {
		return e.Exit()
	}
	return nil
}

// ScreenTick turns the display off after screenOffAfterMinutes without input while on, where the plan has no
// screen timeout to set (Mac). Once per idle stretch, and never while the user's Keep awake is on: that keeps the
// display on too, but doesn't stop a display that is told to sleep.
func (e *Engine) ScreenTick(cfg Config, idle time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	n := cfg.Profile.screenMinutes()
	if !e.st.On || n == 0 || e.Power.Write != nil || e.Power.ScreenOff == nil || (e.KeepAwake != nil && e.KeepAwake()) {
		return
	}
	if idle < time.Duration(n)*time.Minute {
		e.screenOff = false
		return
	}
	if !e.screenOff {
		e.screenOff = true
		e.Power.ScreenOff()
	}
}

// Running: the mode is applied (the state says on).
func (e *Engine) Running() bool { e.mu.Lock(); defer e.mu.Unlock(); e.loadLocked(); return e.st.On }
