// SPDX-License-Identifier: GPL-3.0-or-later

package codingmode

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestDefaultsAreValid(t *testing.T) {
	d := Defaults()
	got, problems := Validate(d)
	if len(problems) > 0 {
		t.Fatalf("defaults have problems: %v", problems)
	}
	if !reflect.DeepEqual(got, d) {
		t.Errorf("Validate changed the defaults:\n%+v\n%+v", got, d)
	}
	if d.IsZero() || !(Config{}).IsZero() {
		t.Error("IsZero")
	}
}

// The schema's JSON names, as the owner wrote them.
func TestConfigJSONNames(t *testing.T) {
	b, _ := json.Marshal(Defaults())
	s := string(b)
	for _, k := range []string{`"schedule":{"mode":"auto","cheapWindows":[{"name":"MSEDCL daytime discount","start":"09:00","end":"17:00","days":["mon"`,
		`"autoOnWhen":"outsideCheapWindowsAndIdle"`, `"idleMinutes":10`, `"exitWhenUserActive":true`, `"screenOff":false`, `"screenOffAfterMinutes":2`,
		`"cpuBoost":"off"`, `"cpuMaxPercent":70`, `"efficiencyMode":{"enabled":true,"apps":["chrome.exe"`, `"protect":["Orbit.exe"`,
		`"agents":{"processNames":["claude*","codex*"],"heavyRunPrompt":true}`, `"cpuPercent":25`, `"gpuPercent":25`,
		`"sustainedMinutes":10`, `"onlyWhenAway":true`, `"notify":["island","phones"]`, `"ignoreList":[]`, `"cpuFullLoadWatts":65`,
		`"autoKill":{"enabled":true,"onlyInAutoMode":true,"onlyWhenAway":true,"throttleFirstMinutes":5,"warningSeconds":120,"graceSeconds":15,"maxKillsPerHour":3,"killOrphansOfProtected":true,"neverKill":[]}`,
		`"nightSleep":{"enabled":false,"afterIdleMinutes":30,"onlyWhenNoAgentRunning":true}`,
		`"meter":{"enabled":false,"source":"none","tuya":{"deviceId":"","localKey":"","ip":"","version":"3.3"},"manualWatts":0,"baselineWatts":0,"ratePerUnit":15,"cheapRatePerUnit":14.15,"currency":"INR"}`} {
		if !strings.Contains(s, k) {
			t.Errorf("JSON lacks %s\n%s", k, s)
		}
	}
	// a partial object over the defaults keeps the rest
	c := Defaults()
	if err := json.Unmarshal([]byte(`{"schedule":{"mode":"manual"},"watchdog":{"cpuPercent":40}}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.Schedule.Mode != "manual" || c.Schedule.IdleMinutes != 10 || c.Watchdog.CPUPercent != 40 || c.Watchdog.GPUPercent != 25 {
		t.Errorf("partial: %+v %+v", c.Schedule, c.Watchdog)
	}
}

// Each bad field goes back to its default, with a problem naming it; the good ones stay.
func TestValidateFixesEachField(t *testing.T) {
	for _, tc := range []struct {
		field string
		bad   func(c *Config)
		ok    func(c Config) bool
	}{
		{"schedule.mode", func(c *Config) { c.Schedule.Mode = "sometimes" }, func(c Config) bool { return c.Schedule.Mode == ModeAuto }},
		{"schedule.autoOnWhen", func(c *Config) { c.Schedule.AutoOnWhen = "x" }, func(c Config) bool { return c.Schedule.AutoOnWhen == OutsideCheapAndIdle }},
		{"schedule.idleMinutes", func(c *Config) { c.Schedule.IdleMinutes = 0 }, func(c Config) bool { return c.Schedule.IdleMinutes == 10 }},
		{"schedule.idleMinutes", func(c *Config) { c.Schedule.IdleMinutes = 241 }, func(c Config) bool { return c.Schedule.IdleMinutes == 10 }},
		{"schedule.cheapWindows[0].start", func(c *Config) { c.Schedule.CheapWindows[0].Start = "9am" }, func(c Config) bool { return len(c.Schedule.CheapWindows) == 0 }},
		{"schedule.cheapWindows[0].end", func(c *Config) { c.Schedule.CheapWindows[0].End = "24:00" }, func(c Config) bool { return len(c.Schedule.CheapWindows) == 0 }},
		{"schedule.cheapWindows[0]", func(c *Config) { c.Schedule.CheapWindows[0].End = "09:00" }, func(c Config) bool { return len(c.Schedule.CheapWindows) == 0 }},
		{"schedule.cheapWindows[0].days", func(c *Config) { c.Schedule.CheapWindows[0].Days = []string{"Mon", "funday"} },
			func(c Config) bool { return reflect.DeepEqual(c.Schedule.CheapWindows[0].Days, []string{"mon"}) }},
		{"profile.screenOffAfterMinutes", func(c *Config) { c.Profile.ScreenOffAfterMinutes = -1 }, func(c Config) bool { return c.Profile.ScreenOffAfterMinutes == 2 }},
		{"profile.cpuBoost", func(c *Config) { c.Profile.CPUBoost = "turbo" }, func(c Config) bool { return c.Profile.CPUBoost == BoostOff }},
		{"profile.cpuMaxPercent", func(c *Config) { c.Profile.CPUMaxPercent = 29 }, func(c Config) bool { return c.Profile.CPUMaxPercent == 70 }},
		{"profile.cpuMaxPercent", func(c *Config) { c.Profile.CPUMaxPercent = 101 }, func(c Config) bool { return c.Profile.CPUMaxPercent == 70 }},
		{"profile.efficiencyMode.apps", func(c *Config) {
			c.Profile.EfficiencyMode.Apps = []string{`C:\x\chrome.exe`, "chrome.exe", " CHROME.EXE ", ""}
		},
			func(c Config) bool { return reflect.DeepEqual(c.Profile.EfficiencyMode.Apps, []string{"chrome.exe"}) }},
		{"watchdog.cpuPercent", func(c *Config) { c.Watchdog.CPUPercent = 0 }, func(c Config) bool { return c.Watchdog.CPUPercent == 25 }},
		{"watchdog.gpuPercent", func(c *Config) { c.Watchdog.GPUPercent = 101 }, func(c Config) bool { return c.Watchdog.GPUPercent == 25 }},
		{"watchdog.sustainedMinutes", func(c *Config) { c.Watchdog.SustainedMinutes = 0 }, func(c Config) bool { return c.Watchdog.SustainedMinutes == 10 }},
		{"watchdog.cpuFullLoadWatts", func(c *Config) { c.Watchdog.CPUFullLoadWatts = math.NaN() }, func(c Config) bool { return c.Watchdog.CPUFullLoadWatts == 65 }},
		{"watchdog.notify", func(c *Config) { c.Watchdog.Notify = []string{"phones", "email"} }, func(c Config) bool { return reflect.DeepEqual(c.Watchdog.Notify, []string{"phones"}) }},
		{"watchdog.autoKill.throttleFirstMinutes", func(c *Config) { c.Watchdog.AutoKill.ThrottleFirstMinutes = 0 }, func(c Config) bool { return c.Watchdog.AutoKill.ThrottleFirstMinutes == 5 }},
		{"watchdog.autoKill.warningSeconds", func(c *Config) { c.Watchdog.AutoKill.WarningSeconds = 9 }, func(c Config) bool { return c.Watchdog.AutoKill.WarningSeconds == 120 }},
		{"watchdog.autoKill.warningSeconds", func(c *Config) { c.Watchdog.AutoKill.WarningSeconds = 601 }, func(c Config) bool { return c.Watchdog.AutoKill.WarningSeconds == 120 }},
		{"watchdog.autoKill.graceSeconds", func(c *Config) { c.Watchdog.AutoKill.GraceSeconds = 121 }, func(c Config) bool { return c.Watchdog.AutoKill.GraceSeconds == 15 }},
		{"watchdog.autoKill.maxKillsPerHour", func(c *Config) { c.Watchdog.AutoKill.MaxKillsPerHour = 21 }, func(c Config) bool { return c.Watchdog.AutoKill.MaxKillsPerHour == 3 }},
		{"watchdog.autoKill.maxKillsPerHour", func(c *Config) { c.Watchdog.AutoKill.MaxKillsPerHour = -1 }, func(c Config) bool { return c.Watchdog.AutoKill.MaxKillsPerHour == 3 }},
		{"nightSleep.afterIdleMinutes", func(c *Config) { c.NightSleep.AfterIdleMinutes = 0 }, func(c Config) bool { return c.NightSleep.AfterIdleMinutes == 30 }},
		{"meter.source", func(c *Config) { c.Meter.Source = "smart" }, func(c Config) bool { return c.Meter.Source == SourceNone }},
		{"meter.tuya.version", func(c *Config) { c.Meter.Tuya.Version = "9" }, func(c Config) bool { return c.Meter.Tuya.Version == "3.3" }},
		{"meter.ratePerUnit", func(c *Config) { c.Meter.RatePerUnit = -1 }, func(c Config) bool { return c.Meter.RatePerUnit == 15 }},
		{"meter.currency", func(c *Config) { c.Meter.Currency = "rupees" }, func(c Config) bool { return c.Meter.Currency == "INR" }},
	} {
		c := Defaults()
		tc.bad(&c)
		got, problems := Validate(c)
		if !tc.ok(got) {
			t.Errorf("%s: not fixed: %+v", tc.field, got)
		}
		if len(problems) == 0 || !strings.HasPrefix(problems[0], tc.field+":") {
			t.Errorf("%s: problems %v", tc.field, problems)
		}
		if len(problems) != 1 && !strings.Contains(tc.field, "[0]") {
			t.Errorf("%s: more than one problem: %v", tc.field, problems)
		}
	}
	// limits that are fine stay, 0 screen timeout means "leave alone", lower-case currency is fixed up
	c := Defaults()
	c.Profile.ScreenOffAfterMinutes, c.Profile.CPUMaxPercent, c.Watchdog.AutoKill.MaxKillsPerHour, c.Meter.Currency = 0, 30, 0, "eur"
	got, problems := Validate(c)
	if len(problems) > 0 || got.Profile.ScreenOffAfterMinutes != 0 || got.Profile.CPUMaxPercent != 30 || got.Watchdog.AutoKill.MaxKillsPerHour != 0 || got.Meter.Currency != "EUR" {
		t.Errorf("good values: %v %+v", problems, got.Profile)
	}
	// a window without days runs every day; nil lists become empty
	c = Defaults()
	c.Schedule.CheapWindows = []Window{{Start: "22:00", End: "06:00"}}
	c.Watchdog.IgnoreList = nil
	got, _ = Validate(c)
	if len(got.Schedule.CheapWindows[0].Days) != 7 || got.Watchdog.IgnoreList == nil {
		t.Errorf("days %v, ignore %v", got.Schedule.CheapWindows[0].Days, got.Watchdog.IgnoreList)
	}
}

func TestValidateDoesNotShareSlices(t *testing.T) {
	c := Defaults()
	got, _ := Validate(c)
	got.Profile.EfficiencyMode.Apps[0] = "x"
	if c.Profile.EfficiencyMode.Apps[0] != "chrome.exe" {
		t.Error("Validate shares the apps list")
	}
	cl := c.Clone()
	cl.Schedule.CheapWindows[0].Days[0] = "x"
	if c.Schedule.CheapWindows[0].Days[0] != "mon" {
		t.Error("Clone shares days")
	}
}

func TestMatch(t *testing.T) {
	for _, tc := range []struct {
		pattern, exe string
		want         bool
	}{
		{"node.exe", "node.exe", true},
		{"node.exe", "NODE.EXE", true},
		{"Node.exe", "node.exe", true},
		{"node", "node.exe", true}, // no .exe in the pattern: the name without it
		{"node", "nodejs.exe", false},
		{"node.exe", "node", false},
		{"python*.exe", "python3.12.exe", true},
		{"python*.exe", "python.exe", true},
		{"python*.exe", "pythonw.exe", true},
		{"python*.exe", "ipython.exe", false},
		{"claude*", "claude.exe", true},
		{"claude*", "Claude Desktop.exe", true},
		{"claude*", "myclaude.exe", false},
		{"*", "anything.exe", true},
		{"vmmem*", "vmmemWSL", true},
		{"com.docker*", "com.docker.backend.exe", true},
		{"te?ms.exe", "Teams.exe", true},
		{"te?ms.exe", "Teeams.exe", false},
		{"*code*", "VSCode.exe", true},
		{"a*b*c", "aXbYc.exe", true},
		{"a*b*c", "aXbY.exe", false},
		{"", "node.exe", false},
		{"node.exe", "", false},
	} {
		if got := Match(tc.pattern, tc.exe); got != tc.want {
			t.Errorf("Match(%q, %q) = %v", tc.pattern, tc.exe, got)
		}
	}
	if !MatchAny(Defaults().Profile.EfficiencyMode.Protect, "WindowsTerminal.exe") || MatchAny(nil, "x.exe") {
		t.Error("MatchAny")
	}
}
