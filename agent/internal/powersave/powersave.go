// SPDX-License-Identifier: GPL-3.0-or-later

// Package powersave is the power saver button (PROTOCOL 18): one switch that moves this PC to the Power saver
// plan, the "Best power efficiency" power mode and energy saver always on, and later back to exactly what it was.
// The previous values live in powersave.json so the switch survives restarts. Every step is best effort: a step
// that fails is reported by name and the others still run.
package powersave

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"orbit/internal/platform"
)

// Power GUIDs (lower case, no braces).
const (
	PlanPowerSaver        = "a1841308-3541-4fab-bc81-f71556f20b4a"
	OverlayBestEfficiency = "961cc777-2547-4f9d-8174-7d86181b8a7a" // power mode "Best power efficiency"
	SubEnergySaver        = "de830923-a562-41af-a086-e3a2c6bad2da" // SUB_ENERGYSAVER
	ESBattThreshold       = "e69653ca-cf7f-4f05-aa73-cb833fa90ad4" // ESBATTTHRESHOLD: energy saver turns on at this charge
	// ESAlways as the threshold keeps energy saver on. The DC index is the battery threshold; the AC index of the
	// same setting is what Windows 11 24H2 "Always use energy saver" uses when plugged in (desktops included).
	ESAlways = 100
)

// Parts named in failure messages (a Mac names its plan "Low Power Mode", powersave_darwin.go).
var PartPlan = "power plan"

const (
	PartMode        = "power mode"
	PartEnergySaver = "energy saver"
)

// api is the per-user power API (powrprof on Windows). Tests replace sys.
type api struct {
	activeScheme    func() (string, error)
	setActiveScheme func(scheme string) error
	schemeExists    func(scheme string) bool
	overlay         func() (string, error) // effective power mode overlay
	setOverlay      func(overlay string) error
	readES          func(scheme string, ac bool) (uint32, error) // energy saver threshold (ESBattThreshold)
	writeES         func(scheme string, ac bool, value uint32) error
	systemOn        func() (bool, error) // the OS's own battery saver is on now (by whoever turned it on)
}

// sys is set by powersave_windows.go (and powersave_linux.go: power-profiles-daemon, where only the plan exists:
// overlay and the energy saver functions stay nil and those parts are skipped); elsewhere every call reports
// platform.ErrUnsupported.
var sys api

// available, when set, says whether the power API answers right now (Linux: power-profiles-daemon runs).
var available func() bool

// Available reports whether the power saver button can work on this machine.
func Available() bool { return sys.activeScheme != nil && (available == nil || available()) }

// State is powersave.json: what to restore. Empty or nil fields were not captured and are left alone on Off.
type State struct {
	Scheme   string    `json:"scheme,omitempty"`   // plan that was active
	Overlay  string    `json:"overlay,omitempty"`  // power mode that was in effect
	ESScheme string    `json:"esScheme,omitempty"` // plan whose energy saver values were changed (the plan in use while on)
	DC       *uint32   `json:"dc,omitempty"`       // its energy saver threshold on battery before
	AC       *uint32   `json:"ac,omitempty"`       // … and plugged in (when the setting has an AC value)
	Time     time.Time `json:"time"`
}

// Saver switches power saver on and off; the zero value uses ConfigDir\powersave.json.
type Saver struct {
	Path string
	mu   sync.Mutex
}

func (s *Saver) path() string {
	if s.Path == "" {
		s.Path = filepath.Join(platform.ConfigDir(), "powersave.json")
	}
	return s.Path
}

// Active reports whether power saver is on (the state file exists).
func (s *Saver) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := os.Stat(s.path())
	return err == nil
}

// SystemOn reports whether the system's battery saver is on now: this power saver's (Active), or the OS's own one
// turned on elsewhere (Windows battery / energy saver, macOS Low Power Mode, Linux's power-saver profile).
// platform.ErrUnsupported where it can't be read.
func (s *Saver) SystemOn() (bool, error) {
	if s.Active() {
		return true, nil
	}
	if sys.systemOn == nil {
		return false, platform.ErrUnsupported
	}
	return sys.systemOn()
}

// load reads the state file; found is false when there is none.
func (s *Saver) load() (st State, found bool, err error) {
	b, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return st, false, nil
	}
	if err != nil {
		return st, true, err
	}
	return st, true, json.Unmarshal(b, &st)
}

func (s *Saver) save(st State) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path())
}

type failures []string

func (f *failures) add(part string) {
	if !slices.Contains(*f, part) {
		*f = append(*f, part)
	}
}

// On turns power saver on. The current values are saved first (unless it is on already, then the saved ones
// are kept and the saver settings re-applied). failed names the parts that could not be changed; err is set
// when nothing could be done at all.
func (s *Saver) On() (failed []string, err error) {
	if sys.activeScheme == nil {
		return nil, platform.ErrUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, found, err := s.load()
	if found && err != nil {
		return nil, fmt.Errorf("the saved power settings are unreadable (%v); turn power saver off first", err)
	}
	var f failures
	if !found {
		st = capture(&f)
		if st.Scheme == "" && st.Overlay == "" && st.ESScheme == "" {
			return f, errors.New("couldn't read the current power settings")
		}
		if err := s.save(st); err != nil {
			return nil, fmt.Errorf("couldn't save the current power settings: %w", err)
		}
	}
	changed, why := apply(st, &f)
	if !changed && !found {
		os.Remove(s.path()) // nothing was changed: nothing to restore
		if why != nil {
			return f, fmt.Errorf("couldn't change any power setting: %w", why)
		}
		return f, errors.New("couldn't change any power setting")
	}
	return f, nil
}

// capture reads everything On changes; reads that fail leave their field empty (and that part unchanged).
// Energy saver values are read from the plan that will be active while on.
func capture(f *failures) State {
	st := State{Time: time.Now().UTC()}
	if cur, err := sys.activeScheme(); err == nil {
		st.Scheme = cur
		st.ESScheme = cur
		if cur != PlanPowerSaver && sys.schemeExists(PlanPowerSaver) {
			st.ESScheme = PlanPowerSaver
		}
	} else {
		f.add(PartPlan)
	}
	if sys.overlay == nil {
		// no power mode on this system
	} else if ov, err := sys.overlay(); err == nil {
		st.Overlay = ov
	} else {
		f.add(PartMode)
	}
	if st.ESScheme != "" && sys.readES != nil {
		if v, err := sys.readES(st.ESScheme, false); err == nil {
			st.DC = &v
		}
		if v, err := sys.readES(st.ESScheme, true); err == nil {
			st.AC = &v // no AC value (older Windows): skipped silently
		}
	}
	if st.DC == nil && st.AC == nil && sys.readES != nil {
		f.add(PartEnergySaver) // ESScheme stays: it is also the plan to switch to
	}
	return st
}

// apply sets the saver values for everything st captured; it reports whether anything was changed, and why the plan
// couldn't be switched (the Mac's Low Power Mode says what to do, powersave_darwin.go).
func apply(st State, f *failures) (changed bool, planErr error) {
	plan := st.ESScheme
	if plan == "" {
		plan = st.Scheme
	}
	if plan != "" && plan != st.Scheme {
		if err := sys.setActiveScheme(plan); err != nil {
			f.add(PartPlan)
			planErr = err
		} else {
			changed = true
		}
	}
	es := false
	for _, v := range []struct {
		ac  bool
		was *uint32
	}{{false, st.DC}, {true, st.AC}} {
		if v.was == nil || st.ESScheme == "" {
			continue
		}
		if err := sys.writeES(st.ESScheme, v.ac, ESAlways); err != nil {
			f.add(PartEnergySaver)
		} else {
			es = true
		}
	}
	if es { // re-apply the plan so the new values take effect
		if err := sys.setActiveScheme(st.ESScheme); err != nil {
			f.add(PartEnergySaver)
		} else {
			changed = true
		}
	}
	if st.Overlay != "" && sys.setOverlay != nil {
		if err := sys.setOverlay(OverlayBestEfficiency); err != nil {
			f.add(PartMode)
		} else {
			changed = true
		}
	}
	return changed, planErr
}

// Off restores exactly the saved values and deletes the state file. Off when already off does nothing.
func (s *Saver) Off() (failed []string, err error) {
	if sys.activeScheme == nil {
		return nil, platform.ErrUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, found, err := s.load()
	if !found {
		return nil, nil
	}
	if err != nil {
		os.Remove(s.path())
		return nil, fmt.Errorf("the saved power settings were unreadable (%v); power settings left as they are", err)
	}
	var f failures
	es := false
	for _, v := range []struct {
		ac  bool
		was *uint32
	}{{false, st.DC}, {true, st.AC}} {
		if v.was == nil || st.ESScheme == "" {
			continue
		}
		if err := sys.writeES(st.ESScheme, v.ac, *v.was); err != nil {
			f.add(PartEnergySaver)
		} else {
			es = true
		}
	}
	switch {
	case st.Scheme != "":
		if err := sys.setActiveScheme(st.Scheme); err != nil {
			f.add(PartPlan)
			if es {
				f.add(PartEnergySaver)
			}
		}
	case es:
		if err := sys.setActiveScheme(st.ESScheme); err != nil {
			f.add(PartEnergySaver)
		}
	}
	if st.Overlay != "" && sys.setOverlay != nil {
		if err := sys.setOverlay(st.Overlay); err != nil {
			f.add(PartMode)
		}
	}
	if err := os.Remove(s.path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return f, fmt.Errorf("couldn't delete %s: %w", s.path(), err)
	}
	return f, nil
}
