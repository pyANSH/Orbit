// SPDX-License-Identifier: GPL-3.0-or-later

// Package codingmode is Coding mode: a low-power profile for a PC that mostly runs AI agents while nobody sits at
// it (power saver, keep the system awake with the screen off, CPU boost off and capped, efficiency mode for busy
// apps), a schedule that turns it on and off by itself, and a watchdog that finds processes burning power and, in
// auto mode only, throttles and then closes them through a ladder of warnings. Every change is saved to
// coding-state.json before it is made and restored exactly when the mode ends (or at the next start after a
// crash). The logic here is pure; the platform calls sit behind function tables (power, procs) that tests replace.
package codingmode

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Schedule modes, auto-on conditions and CPU boost choices.
const (
	ModeAuto   = "auto"   // turns on and off by itself (Schedule.AutoOnWhen), and by hand
	ModeManual = "manual" // only by hand
	ModeOff    = "off"    // only by hand (the schedule is off)

	OutsideCheapAndIdle = "outsideCheapWindowsAndIdle"
	OutsideCheap        = "outsideCheapWindows"
	IdleOnly            = "idleOnly"

	BoostOff       = "off"
	BoostEfficient = "efficient"
	BoostOn        = "on"

	ElevateAsk   = "ask"   // a refused CPU setting: ask once on the island, then Windows' UAC prompt
	ElevateNever = "never" // the user said no: those two settings are skipped

	SourceNone      = "none"
	SourceTuyaLocal = "tuya-local"
	SourceManual    = "manual-watts"
	SourceComputer  = "computer" // what this computer reports about itself; used by itself while no other source is on
)

// Days are the day names a window may list, Sunday first (time.Weekday order).
var Days = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// Config is "codingMode" in config.json (the owner's schema; every field has a default, Defaults).
type Config struct {
	Schedule   Schedule         `json:"schedule"`
	Profile    Profile          `json:"profile"`
	Agents     Agents           `json:"agents"`
	Watchdog   WatchdogSettings `json:"watchdog"`
	NightSleep NightSleep       `json:"nightSleep"`
	Meter      Meter            `json:"meter"`
}

// Schedule says when Coding mode turns on by itself.
type Schedule struct {
	Mode               string   `json:"mode"`         // auto | manual | off
	CheapWindows       []Window `json:"cheapWindows"` // when power is cheap: auto mode stays off inside them
	AutoOnWhen         string   `json:"autoOnWhen"`   // outsideCheapWindowsAndIdle | outsideCheapWindows | idleOnly
	IdleMinutes        int      `json:"idleMinutes"`
	ExitWhenUserActive bool     `json:"exitWhenUserActive"` // auto mode only
}

// Window is a daily time span in local wall-clock time. End before Start crosses midnight; Days name the day the
// window starts on (a fri 22:00–06:00 window covers Saturday 03:00).
type Window struct {
	Name  string   `json:"name"`
	Start string   `json:"start"` // "09:00"
	End   string   `json:"end"`   // "17:00"
	Days  []string `json:"days"`  // mon … sun
}

// Profile is what Coding mode changes while on.
type Profile struct {
	PowerSaver            bool       `json:"powerSaver"`
	KeepAwake             bool       `json:"keepAwake"`             // the system only: the display may still sleep
	ScreenOff             bool       `json:"screenOff"`             // the screen turns off in it: only when the user turned this on
	ScreenOffAfterMinutes int        `json:"screenOffAfterMinutes"` // … after this long without input; 0 = leave the screen timeout alone
	CPUBoost              string     `json:"cpuBoost"`              // off | efficient | on
	CPUMaxPercent         int        `json:"cpuMaxPercent"`         // 30–100
	EfficiencyMode        Efficiency `json:"efficiencyMode"`
	Elevate               string     `json:"elevate"` // ask | never: admin rights for a CPU setting Windows refused
}

// screenMinutes is after how long without input the screen turns off, 0 = Coding mode leaves the screen alone.
func (p Profile) screenMinutes() int {
	if !p.ScreenOff {
		return 0
	}
	return p.ScreenOffAfterMinutes
}

// Efficiency is Windows efficiency mode (EcoQoS + idle priority) for the listed apps, never the protected ones.
type Efficiency struct {
	Enabled bool     `json:"enabled"`
	Apps    []string `json:"apps"`    // exe patterns (Match)
	Protect []string `json:"protect"` // exe patterns never throttled, killed only as orphans (Orphaned)
}

// Agents says how Orbit knows an agent is running.
type Agents struct {
	ProcessNames   []string `json:"processNames"`
	HeavyRunPrompt bool     `json:"heavyRunPrompt"`
}

// WatchdogSettings: the watchdog finds processes over the limits for a while.
type WatchdogSettings struct {
	Enabled          bool     `json:"enabled"`
	CPUPercent       int      `json:"cpuPercent"`
	GPUPercent       int      `json:"gpuPercent"`
	SustainedMinutes int      `json:"sustainedMinutes"`
	OnlyWhenAway     bool     `json:"onlyWhenAway"`
	Notify           []string `json:"notify"` // island | phones
	IgnoreList       []string `json:"ignoreList"`
	CPUFullLoadWatts float64  `json:"cpuFullLoadWatts"` // a process's watts ≈ its CPU% × this (no meter per process)
	AutoKill         AutoKill `json:"autoKill"`
}

// AutoKill is the ladder (throttle → warn → close → report) that runs by itself in auto mode.
type AutoKill struct {
	Enabled                bool     `json:"enabled"`
	OnlyInAutoMode         bool     `json:"onlyInAutoMode"`
	OnlyWhenAway           bool     `json:"onlyWhenAway"`
	ThrottleFirstMinutes   int      `json:"throttleFirstMinutes"`
	WarningSeconds         int      `json:"warningSeconds"`
	GraceSeconds           int      `json:"graceSeconds"`
	MaxKillsPerHour        int      `json:"maxKillsPerHour"`
	KillOrphansOfProtected bool     `json:"killOrphansOfProtected"`
	NeverKill              []string `json:"neverKill"`
}

// NightSleep puts the PC to sleep after a long idle time with no agent running.
type NightSleep struct {
	Enabled                bool `json:"enabled"`
	AfterIdleMinutes       int  `json:"afterIdleMinutes"`
	OnlyWhenNoAgentRunning bool `json:"onlyWhenNoAgentRunning"`
}

// Meter is a power meter plug (phase 2); hidden until set up.
type Meter struct {
	Enabled          bool    `json:"enabled"`
	Source           string  `json:"source"` // none | tuya-local | manual-watts
	Tuya             Tuya    `json:"tuya"`
	ManualWatts      float64 `json:"manualWatts"`
	BaselineWatts    float64 `json:"baselineWatts"` // the PC left alone without Coding mode, for the savings; 0 = measure it
	RatePerUnit      float64 `json:"ratePerUnit"`
	CheapRatePerUnit float64 `json:"cheapRatePerUnit"`
	Currency         string  `json:"currency"`
}

// Tuya is a Tuya-type plug on the home network.
type Tuya struct {
	DeviceID string `json:"deviceId"`
	LocalKey string `json:"localKey"`
	IP       string `json:"ip"`
	Version  string `json:"version"`
}

// platformApps and platformProtect are added to the default efficiency lists on this system (a Mac's app names,
// sys_darwin.go); the Windows names stay first, harmless elsewhere.
var platformApps, platformProtect []string

// Defaults is the owner's schema with its default values (a fresh copy each call).
func Defaults() Config {
	c := defaults()
	c.Profile.EfficiencyMode.Apps = append(c.Profile.EfficiencyMode.Apps, platformApps...)
	c.Profile.EfficiencyMode.Protect = append(c.Profile.EfficiencyMode.Protect, platformProtect...)
	return c
}

func defaults() Config {
	return Config{
		Schedule: Schedule{
			Mode: ModeAuto,
			CheapWindows: []Window{{Name: "MSEDCL daytime discount", Start: "09:00", End: "17:00",
				Days: []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}}},
			AutoOnWhen: OutsideCheapAndIdle, IdleMinutes: 10, ExitWhenUserActive: true,
		},
		Profile: Profile{PowerSaver: true, KeepAwake: true, ScreenOffAfterMinutes: 2, CPUBoost: BoostOff, CPUMaxPercent: 70, Elevate: ElevateAsk,
			EfficiencyMode: Efficiency{Enabled: true,
				Apps: []string{"chrome.exe", "msedge.exe", "firefox.exe", "Teams.exe", "ms-teams.exe", "Discord.exe", "Spotify.exe",
					"Slack.exe", "steam.exe", "EpicGamesLauncher.exe", "OneDrive.exe", "Dropbox.exe"},
				Protect: []string{"Orbit.exe", "WindowsTerminal.exe", "pwsh.exe", "powershell.exe", "cmd.exe", "node.exe", "bun.exe",
					"deno.exe", "python*.exe", "git.exe", "claude*", "codex*", "Code.exe", "Cursor.exe", "docker*", "com.docker*", "wsl*",
					"vmmem*", "tailscale*"}}},
		Agents: Agents{ProcessNames: []string{"claude*", "codex*"}, HeavyRunPrompt: true},
		Watchdog: WatchdogSettings{Enabled: true, CPUPercent: 25, GPUPercent: 25, SustainedMinutes: 10, OnlyWhenAway: true,
			Notify: []string{"island", "phones"}, IgnoreList: []string{}, CPUFullLoadWatts: 65,
			AutoKill: AutoKill{Enabled: true, OnlyInAutoMode: true, OnlyWhenAway: true, ThrottleFirstMinutes: 5, WarningSeconds: 120,
				GraceSeconds: 15, MaxKillsPerHour: 3, KillOrphansOfProtected: true, NeverKill: []string{}}},
		NightSleep: NightSleep{Enabled: false, AfterIdleMinutes: 30, OnlyWhenNoAgentRunning: true},
		Meter: Meter{Enabled: false, Source: SourceNone, Tuya: Tuya{Version: "3.3"}, RatePerUnit: 15.0, CheapRatePerUnit: 14.15,
			Currency: "INR"},
	}
}

// IsZero: no field set at all (an in-memory config built without codingMode).
func (c Config) IsZero() bool {
	return c.Schedule.Mode == "" && c.Schedule.AutoOnWhen == "" && c.Profile.CPUBoost == "" && c.Profile.CPUMaxPercent == 0 &&
		c.Watchdog.CPUPercent == 0 && c.Watchdog.SustainedMinutes == 0 && c.Meter.Source == "" && c.Meter.Currency == ""
}

// Clone is a deep copy.
func (c Config) Clone() Config {
	out := c
	out.Schedule.CheapWindows = make([]Window, len(c.Schedule.CheapWindows))
	for i, w := range c.Schedule.CheapWindows {
		w.Days = slices.Clone(w.Days)
		out.Schedule.CheapWindows[i] = w
	}
	out.Profile.EfficiencyMode.Apps = slices.Clone(c.Profile.EfficiencyMode.Apps)
	out.Profile.EfficiencyMode.Protect = slices.Clone(c.Profile.EfficiencyMode.Protect)
	out.Agents.ProcessNames = slices.Clone(c.Agents.ProcessNames)
	out.Watchdog.Notify = slices.Clone(c.Watchdog.Notify)
	out.Watchdog.IgnoreList = slices.Clone(c.Watchdog.IgnoreList)
	out.Watchdog.AutoKill.NeverKill = slices.Clone(c.Watchdog.AutoKill.NeverKill)
	return out
}

// Limits of the lists and texts.
const (
	MaxWindows  = 12
	MaxPatterns = 100
	maxPattern  = 260
	maxName     = 60
)

// Validate returns c with every bad field set back to its default, and one problem per field it fixed
// ("schedule.idleMinutes: 0 isn't between 1 and 240; using 10"). Lists are trimmed, deduplicated and capped.
func Validate(c Config) (Config, []string) {
	d := Defaults()
	c = c.Clone()
	var problems []string
	bad := func(field string, got any, why string, def any) {
		problems = append(problems, fmt.Sprintf("%s: %v %s; using %v", field, got, why, def))
	}
	oneOf := func(field string, v *string, def string, allowed ...string) {
		if !slices.Contains(allowed, *v) {
			bad(field, fmt.Sprintf("%q", *v), "isn't one of "+strings.Join(allowed, ", "), def)
			*v = def
		}
	}
	between := func(field string, v *int, lo, hi, def int) {
		if *v < lo || *v > hi {
			bad(field, *v, fmt.Sprintf("isn't between %d and %d", lo, hi), def)
			*v = def
		}
	}
	betweenF := func(field string, v *float64, lo, hi, def float64) {
		if !(*v >= lo && *v <= hi) { // NaN too
			bad(field, *v, fmt.Sprintf("isn't between %g and %g", lo, hi), def)
			*v = def
		}
	}
	list := func(field string, v *[]string) {
		out := []string{}
		for _, p := range *v {
			p = strings.TrimSpace(p)
			switch {
			case p == "":
			case len(p) > maxPattern || strings.ContainsAny(p, `/\`):
				bad(field, fmt.Sprintf("%q", p), "isn't a program name", "nothing")
			case slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, p) }):
			case len(out) >= MaxPatterns:
				bad(field, len(*v), fmt.Sprintf("names are more than %d", MaxPatterns), MaxPatterns)
				*v = out
				return
			default:
				out = append(out, p)
			}
		}
		*v = out
	}

	s := &c.Schedule
	oneOf("schedule.mode", &s.Mode, d.Schedule.Mode, ModeAuto, ModeManual, ModeOff)
	oneOf("schedule.autoOnWhen", &s.AutoOnWhen, d.Schedule.AutoOnWhen, OutsideCheapAndIdle, OutsideCheap, IdleOnly)
	between("schedule.idleMinutes", &s.IdleMinutes, 1, 240, d.Schedule.IdleMinutes)
	if s.CheapWindows == nil {
		s.CheapWindows = []Window{}
	}
	ws := []Window{}
	for i, w := range s.CheapWindows {
		f := fmt.Sprintf("schedule.cheapWindows[%d]", i)
		w.Name = strings.TrimSpace(w.Name)
		if len([]rune(w.Name)) > maxName {
			w.Name = string([]rune(w.Name)[:maxName])
		}
		_, okS := parseHHMM(w.Start)
		_, okE := parseHHMM(w.End)
		switch {
		case !okS:
			bad(f+".start", fmt.Sprintf("%q", w.Start), "isn't a time like 09:00", "no window")
			continue
		case !okE:
			bad(f+".end", fmt.Sprintf("%q", w.End), "isn't a time like 17:00", "no window")
			continue
		case w.Start == w.End:
			bad(f, w.Start+"–"+w.End, "is empty", "no window")
			continue
		case len(ws) >= MaxWindows:
			bad("schedule.cheapWindows", len(s.CheapWindows), fmt.Sprintf("windows are more than %d", MaxWindows), MaxWindows)
		}
		if len(ws) >= MaxWindows {
			break
		}
		days := []string{}
		for _, day := range w.Days {
			day = strings.ToLower(strings.TrimSpace(day))
			if !slices.Contains(Days, day) {
				bad(f+".days", fmt.Sprintf("%q", day), "isn't a day (mon … sun)", "left out")
				continue
			}
			if !slices.Contains(days, day) {
				days = append(days, day)
			}
		}
		if len(days) == 0 {
			if len(w.Days) > 0 {
				bad(f+".days", w.Days, "has no day", "every day")
			}
			days = slices.Clone(d.Schedule.CheapWindows[0].Days)
		}
		w.Days = days
		ws = append(ws, w)
	}
	s.CheapWindows = ws

	p := &c.Profile
	between("profile.screenOffAfterMinutes", &p.ScreenOffAfterMinutes, 0, 240, d.Profile.ScreenOffAfterMinutes)
	oneOf("profile.cpuBoost", &p.CPUBoost, d.Profile.CPUBoost, BoostOff, BoostEfficient, BoostOn)
	between("profile.cpuMaxPercent", &p.CPUMaxPercent, 30, 100, d.Profile.CPUMaxPercent)
	if p.Elevate == "" { // a config from before the setting
		p.Elevate = d.Profile.Elevate
	}
	oneOf("profile.elevate", &p.Elevate, d.Profile.Elevate, ElevateAsk, ElevateNever)
	list("profile.efficiencyMode.apps", &p.EfficiencyMode.Apps)
	list("profile.efficiencyMode.protect", &p.EfficiencyMode.Protect)
	list("agents.processNames", &c.Agents.ProcessNames)

	w := &c.Watchdog
	between("watchdog.cpuPercent", &w.CPUPercent, 1, 100, d.Watchdog.CPUPercent)
	between("watchdog.gpuPercent", &w.GPUPercent, 1, 100, d.Watchdog.GPUPercent)
	between("watchdog.sustainedMinutes", &w.SustainedMinutes, 1, 240, d.Watchdog.SustainedMinutes)
	betweenF("watchdog.cpuFullLoadWatts", &w.CPUFullLoadWatts, 1, 2000, d.Watchdog.CPUFullLoadWatts)
	notify := []string{}
	for _, n := range w.Notify {
		if n != "island" && n != "phones" {
			bad("watchdog.notify", fmt.Sprintf("%q", n), "isn't island or phones", "left out")
		} else if !slices.Contains(notify, n) {
			notify = append(notify, n)
		}
	}
	w.Notify = notify
	list("watchdog.ignoreList", &w.IgnoreList)
	k := &w.AutoKill
	between("watchdog.autoKill.throttleFirstMinutes", &k.ThrottleFirstMinutes, 1, 60, d.Watchdog.AutoKill.ThrottleFirstMinutes)
	between("watchdog.autoKill.warningSeconds", &k.WarningSeconds, 10, 600, d.Watchdog.AutoKill.WarningSeconds)
	between("watchdog.autoKill.graceSeconds", &k.GraceSeconds, 1, 120, d.Watchdog.AutoKill.GraceSeconds)
	between("watchdog.autoKill.maxKillsPerHour", &k.MaxKillsPerHour, 0, 20, d.Watchdog.AutoKill.MaxKillsPerHour)
	list("watchdog.autoKill.neverKill", &k.NeverKill)

	between("nightSleep.afterIdleMinutes", &c.NightSleep.AfterIdleMinutes, 1, 720, d.NightSleep.AfterIdleMinutes)

	m := &c.Meter
	oneOf("meter.source", &m.Source, d.Meter.Source, SourceNone, SourceComputer, SourceTuyaLocal, SourceManual)
	oneOf("meter.tuya.version", &m.Tuya.Version, d.Meter.Tuya.Version, "3.1", "3.3", "3.4")
	betweenF("meter.manualWatts", &m.ManualWatts, 0, 5000, d.Meter.ManualWatts)
	betweenF("meter.baselineWatts", &m.BaselineWatts, 0, 5000, d.Meter.BaselineWatts)
	betweenF("meter.ratePerUnit", &m.RatePerUnit, 0, 1000, d.Meter.RatePerUnit)
	betweenF("meter.cheapRatePerUnit", &m.CheapRatePerUnit, 0, 1000, d.Meter.CheapRatePerUnit)
	m.Tuya.DeviceID, m.Tuya.IP, m.Tuya.LocalKey = strings.TrimSpace(m.Tuya.DeviceID), strings.TrimSpace(m.Tuya.IP), strings.TrimSpace(m.Tuya.LocalKey)
	if len(m.Tuya.DeviceID) > 64 || len(m.Tuya.IP) > 64 || len(m.Tuya.LocalKey) > 64 {
		bad("meter.tuya", "a value", "is longer than 64 characters", "empty")
		m.Tuya = Tuya{Version: m.Tuya.Version}
	}
	if cur := strings.ToUpper(strings.TrimSpace(m.Currency)); len(cur) == 3 && strings.Trim(cur, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
		m.Currency = cur
	} else {
		bad("meter.currency", fmt.Sprintf("%q", m.Currency), "isn't a currency code like INR", d.Meter.Currency)
		m.Currency = d.Meter.Currency
	}
	return c, problems
}

// parseHHMM reads "HH:MM" (00:00–23:59) as minutes after midnight.
func parseHHMM(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// Match reports whether exe (a program's file name, "node.exe") matches pattern, case-insensitively: "*" is any
// run of characters, "?" one character. A pattern without ".exe" also matches "<name>.exe" ("Code" matches
// "Code.exe", "claude*" matches "claude.exe").
func Match(pattern, exe string) bool {
	p, e := strings.ToLower(strings.TrimSpace(pattern)), strings.ToLower(exe)
	if p == "" || e == "" {
		return false
	}
	if glob(p, e) {
		return true
	}
	if !strings.HasSuffix(p, ".exe") {
		if base, ok := strings.CutSuffix(e, ".exe"); ok {
			return glob(p, base)
		}
	}
	return false
}

// MatchAny: exe matches one of patterns.
func MatchAny(patterns []string, exe string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool { return Match(p, exe) })
}

// glob matches s against p ("*" and "?" only), iteratively with one backtrack point.
func glob(p, s string) bool {
	pr, sr := []rune(p), []rune(s)
	pi, si, star, mark := 0, 0, -1, 0
	for si < len(sr) {
		switch {
		case pi < len(pr) && (pr[pi] == '?' || pr[pi] == sr[si]):
			pi++
			si++
		case pi < len(pr) && pr[pi] == '*':
			star, mark = pi, si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(pr) && pr[pi] == '*' {
		pi++
	}
	return pi == len(pr)
}
