// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/platform"
)

func TestMigrateDropsKey(t *testing.T) {
	old, nu := filepath.Join(t.TempDir(), "Roaming", "Orbit"), filepath.Join(t.TempDir(), "Local", "Orbit")
	os.MkdirAll(old, 0o700)
	os.WriteFile(filepath.Join(old, "config.json"), []byte(`{"id":"0123456789abcdef","name":"Desk","key":"ABCDE-FGHJK-LMNPQ-RSTUV","allowLan":true,"port":17800}`), 0o600)
	os.WriteFile(filepath.Join(old, "reports.json"), []byte(`{}`), 0o600)
	if err := Migrate(old, nu); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old directory left behind")
	}
	if _, err := os.Stat(filepath.Join(nu, "reports.json")); err != nil {
		t.Fatal("reports not moved")
	}
	s, created, err := Load(filepath.Join(nu, "config.json"))
	if err != nil || created || s.ID() != "0123456789abcdef" || s.Name() != "Desk" {
		t.Fatalf("load migrated: %v %v", created, err)
	}
	data, _ := os.ReadFile(filepath.Join(nu, "config.json"))
	if regexp.MustCompile(`"key"|allowLan|ABCDE`).Match(data) {
		t.Fatalf("network key survived: %s", data)
	}
	// a second run with a config already in place doesn't touch anything
	os.MkdirAll(old, 0o700)
	os.WriteFile(filepath.Join(old, "config.json"), []byte(`{"id":"other"}`), 0o600)
	if err := Migrate(old, nu); err != nil || s.ID() != "0123456789abcdef" {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(old, "config.json")); err != nil {
		t.Fatal("migrated twice")
	}
}

func TestDevicePermsFilled(t *testing.T) {
	s := Memory(Config{Devices: []Device{{ID: "p1", Kind: "phone", Perms: map[string]auth.Decision{"power": "deny", "bogus": "allow", "ring": "maybe"}},
		{ID: "pc2", Kind: "pc"}}})
	c := s.Get()
	p, _ := c.Device("p1")
	if p.Perms["power"] != auth.Deny || p.Perms["ring"] != auth.Allow || p.Perms["relay"] != auth.Deny || p.Perms["screen_view"] != auth.Ask {
		t.Fatalf("phone perms %v", p.Perms)
	}
	if _, has := p.Perms["bogus"]; has {
		t.Fatal("unknown perm kept")
	}
	pc, _ := c.Device("pc2")
	if pc.Perms["relay"] != auth.Allow || pc.Perms["screen_control"] != auth.Ask || !pc.Agent() || p.Agent() {
		t.Fatalf("pc perms %v", pc.Perms)
	}
	c.Devices[0].Perms["power"] = auth.Allow
	if d, _ := s.Get().Device("p1"); d.Perms["power"] != auth.Deny {
		t.Fatal("Get leaked device perms")
	}
}

func TestLoadCreatesAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	s, created, err := Load(path)
	if err != nil || !created {
		t.Fatalf("Load: created=%v err=%v", created, err)
	}
	c := s.Get()
	if len(c.ID) != 16 || c.Port != 17800 || !c.Autostart || c.Name == "" {
		t.Fatalf("defaults not filled: %+v", c)
	}
	if c.Kind != "pc" && c.Kind != "laptop" {
		t.Fatalf("kind %q", c.Kind)
	}

	s2, created, err := Load(path)
	if err != nil || created {
		t.Fatalf("reload: created=%v err=%v", created, err)
	}
	if s2.Get().ID != c.ID {
		t.Fatal("reload changed identity")
	}

	if _, err := s2.Update(func(c *Config) error { c.Name = "Desk"; c.Overrides["x"] = Override{Hidden: true}; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Update(func(c *Config) error { c.Name = "nope"; return errors.New("abort") }); err == nil {
		t.Fatal("expected abort")
	}
	got, err := Read(path)
	if err != nil || got.Name != "Desk" || !got.Overrides["x"].Hidden {
		t.Fatalf("Read after update: %+v %v", got, err)
	}
	if s2.Name() != "Desk" {
		t.Fatal("aborted update leaked")
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}
}

func TestGetIsDeepCopy(t *testing.T) {
	s := Memory(Config{Commands: []Command{{ID: "a", Args: []string{"x"}}}})
	c := s.Get()
	c.Commands[0].Args[0] = "changed"
	c.Overrides["y"] = Override{Name: "n"}
	if s.Get().Commands[0].Args[0] != "x" || len(s.Get().Overrides) != 0 {
		t.Fatal("Get leaked internal state")
	}
}

// Bluetooth is on by default (v2.7): configs of older versions are migrated once, a choice made since stays.
func TestBluetoothDefault(t *testing.T) {
	for _, tc := range []struct {
		name, file   string
		want, notice bool // notice: the migration flipped an old false to on
	}{
		{"new install", "", true, false},
		{"no key (before v2.2)", `{"id":"0123456789abcdef","name":"Desk"}`, true, false},
		{"v2.2-2.6 default false", `{"id":"0123456789abcdef","name":"Desk","bluetooth":{"enabled":false}}`, true, true},
		{"v2.2-2.6 turned on", `{"id":"0123456789abcdef","name":"Desk","bluetooth":{"enabled":true}}`, true, false},
		{"chosen off", `{"id":"0123456789abcdef","name":"Desk","bluetooth":{"enabled":false,"userSet":true}}`, false, false},
		{"off after migration", `{"id":"0123456789abcdef","name":"Desk","bluetooth":{"enabled":false,"userSet":false}}`, false, false},
		{"chosen on", `{"id":"0123456789abcdef","name":"Desk","bluetooth":{"enabled":true,"userSet":true}}`, true, false},
		{"null", `{"id":"0123456789abcdef","name":"Desk","bluetooth":null}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if tc.file != "" {
				os.WriteFile(path, []byte(tc.file), 0o600)
			}
			if c, err := Read(path); tc.file != "" && (err != nil || c.Bluetooth.Enabled != tc.want) {
				t.Fatalf("Read: enabled %v, want %v (%v)", c.Bluetooth.Enabled, tc.want, err)
			}
			s, _, err := Load(path)
			if b := s.Get().Bluetooth; err != nil || b.Enabled != tc.want || b.Notice != tc.notice {
				t.Fatalf("Load: %+v, want enabled %v notice %v (%v)", b, tc.want, tc.notice, err)
			}
			// migrated once: the file now has "userSet", and loading it again keeps the value and the notice
			data, _ := os.ReadFile(path)
			if !regexp.MustCompile(`"userSet"`).Match(data) {
				t.Fatalf("userSet not persisted: %s", data)
			}
			s2, _, _ := Load(path)
			if b := s2.Get().Bluetooth; b.Enabled != tc.want || b.Notice != tc.notice {
				t.Fatalf("second load changed it: %+v", b)
			}
		})
	}
	// turned off in the dashboard after the migration: stays off
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk"}`), 0o600)
	s, _, _ := Load(path)
	s.Update(func(c *Config) error { c.Bluetooth = Bluetooth{Enabled: false, UserSet: true}; return nil })
	if s2, _, _ := Load(path); s2.Get().Bluetooth.Enabled {
		t.Fatal("user's off was migrated away")
	}
}

// Modules (v3): a fresh install has only remote on; a v2 config turns on what it was using, once; labs never
// migrate on; lanAuto defaults on.
func TestModulesAndLabs(t *testing.T) {
	const phone = `"devices":[{"id":"ph","name":"S24","kind":"phone","nodeId":"n","tokenHash":"h","perms":{}}]`
	for _, tc := range []struct {
		name, file string
		want       Modules
	}{
		{"new install", "", Modules{Remote: true}},
		{"v2 without phones", `{"id":"0123456789abcdef","name":"Desk","screen":true}`, Modules{Remote: true}},
		{"v2 with a phone", `{"id":"0123456789abcdef","name":"Desk",` + phone + `}`, Modules{Calls: true, Notifications: true, Remote: true}},
		{"v2 phone, toasts and call link off", `{"id":"0123456789abcdef","name":"Desk","notify":false,"callReady":false,` + phone + `}`,
			Modules{Remote: true}},
		{"v3 choice", `{"id":"0123456789abcdef","name":"Desk","modules":{"calls":false,"notifications":true,"remote":false},` + phone + `}`,
			Modules{Notifications: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if tc.file != "" {
				os.WriteFile(path, []byte(tc.file), 0o600)
				if c, err := Read(path); err != nil || c.Modules != tc.want {
					t.Fatalf("Read: %+v, want %+v (%v)", c.Modules, tc.want, err)
				}
			}
			s, _, err := Load(path)
			if c := s.Get(); err != nil || c.Modules != tc.want || c.Labs.Screen || !c.LANAuto {
				t.Fatalf("Load: %+v labs %+v lanAuto %v, want %+v (%v)", c.Modules, c.Labs, c.LANAuto, tc.want, err)
			}
			// persisted: a later edit (say, unpairing the phone) doesn't re-run the migration
			s.Update(func(c *Config) error { c.Devices = nil; return nil })
			if s2, _, _ := Load(path); s2.Get().Modules != tc.want {
				t.Fatalf("second load: %+v", s2.Get().Modules)
			}
		})
	}
	if m := Memory(Config{}).Get().Modules; m != (Modules{true, true, true}) {
		t.Fatalf("in-memory default %+v", m)
	}
	if !(Modules{Calls: true}).On("calls") || (Modules{Calls: true}).On("bogus") || (Modules{}).On("remote") {
		t.Fatal("On")
	}
}

func TestWatch(t *testing.T) {
	s := Memory(Config{Name: "A"})
	var got []string
	s.Watch(func(old, new Config) { got = append(got, old.Name+">"+new.Name) })
	s.Update(func(c *Config) error { c.Name = "B"; return nil })
	s.Update(func(c *Config) error { c.Name = "C"; return errors.New("abort") })
	if len(got) != 1 || got[0] != "A>B" {
		t.Fatalf("watch %v", got)
	}
}

// TestIslandAndSync: docs/SYNC.md 1 — defaults for old and new configs, validation, deep copies and the helpers
// the island window uses.
func TestIslandAndSync(t *testing.T) {
	defer func(o string) { islandOS = o }(islandOS)
	islandOS = "windows"
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	// a config from before the island: island on, this PC included, sync off
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","modules":{"remote":true}}`), 0o600)
	s, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Get()
	if !c.Island.Media || !c.Island.ThisPC || c.Island.SnoozeUntil != nil || c.Island.Pos != nil ||
		c.Island.SnoozedDevices == nil || c.Sync.Media || c.Sync.DND || c.Island.Opening != "snappy" ||
		c.Island.Side != "center" {
		t.Fatalf("defaults: %+v %+v", c.Island, c.Sync)
	}
	// a partial island keeps the other defaults; bad values are repaired
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","island":{"thisPc":false,
		"snoozedDevices":["a","a"," ",""],"pos":{"monitor":"m","x":2,"y":0},"opening":"glow","side":"top"},"sync":{"media":true}}`), 0o600)
	if s, _, err = Load(path); err != nil {
		t.Fatal(err)
	}
	c = s.Get()
	if !c.Island.Media || c.Island.ThisPC || len(c.Island.SnoozedDevices) != 1 || c.Island.Pos != nil || !c.Sync.Media ||
		c.Island.Opening != "snappy" || c.Island.Side != "center" {
		t.Fatalf("partial: %+v %+v", c.Island, c.Sync)
	}
	if m := Memory(Config{}).Get(); !m.Island.Media || !m.Island.ThisPC || m.Island.Opening != "snappy" || m.Island.Side != "center" {
		t.Fatalf("memory defaults %+v", m.Island)
	}

	// a valid side is kept
	sidePath := filepath.Join(dir, "side.json")
	os.WriteFile(sidePath, []byte(`{"id":"0123456789abcdef","name":"Desk","island":{"side":"left"}}`), 0o600)
	if ss, _, err := Load(sidePath); err != nil {
		t.Fatal(err)
	} else if i := ss.Get().Island; i.Side != "left" || i.Opening != "snappy" || !i.Media {
		t.Fatalf("side left: %+v", i)
	}
	if m := Memory(Config{Island: Island{Side: "right"}}).Get(); m.Island.Side != "right" {
		t.Fatalf("memory side %+v", m.Island)
	}
	for _, side := range []string{"center", "left", "right"} {
		if !ValidSide(side) {
			t.Errorf("%q invalid", side)
		}
	}
	for _, side := range []string{"", "Left", "top", "centre"} {
		if ValidSide(side) {
			t.Errorf("%q valid", side)
		}
	}

	until := time.Date(2026, 11, 4, 14, 30, 0, 0, time.UTC)
	if _, err := s.SnoozeIsland(until); err != nil {
		t.Fatal(err)
	}
	s.SetIslandPos(&IslandPos{Monitor: `\\.\DISPLAY2`, X: 0.5, Y: 0.02})
	s.HideIslandFor("android-1", true)
	s.HideIslandFor("android-1", true)
	c = s.Get()
	if !c.Island.Snoozed(until.Add(-time.Minute)) || c.Island.Snoozed(until) || c.Island.Pos == nil ||
		c.Island.Pos.Monitor != `\\.\DISPLAY2` || !c.Island.HiddenFor("android-1") || len(c.Island.SnoozedDevices) != 2 {
		t.Fatalf("helpers: %+v", c.Island)
	}
	// Get is a deep copy
	*c.Island.SnoozeUntil = time.Time{}
	c.Island.Pos.X = 0.9
	c.Island.SnoozedDevices[0] = "x"
	if d := s.Get(); d.Island.SnoozeUntil.IsZero() || d.Island.Pos.X != 0.5 || d.Island.SnoozedDevices[0] == "x" {
		t.Fatal("island shared with the store")
	}
	s.SnoozeIsland(time.Time{})
	s.SetIslandPos(nil)
	s.HideIslandFor("android-1", false)
	if c = s.Get(); c.Island.SnoozeUntil != nil || c.Island.Pos != nil || c.Island.HiddenFor("android-1") {
		t.Fatalf("undo: %+v", c.Island)
	}
	// persisted
	r, err := Read(path)
	if err != nil || len(r.Island.SnoozedDevices) != 1 || r.Island.ThisPC {
		t.Fatalf("read back %+v %v", r.Island, err)
	}
}

// TestPackageLANPort: the Microsoft Store package's home network firewall rules open the default LAN port.
func TestPackageLANPort(t *testing.T) {
	if DefaultLANPort != platform.PackageLANPort {
		t.Fatalf("DefaultLANPort %d, platform.PackageLANPort %d", DefaultLANPort, platform.PackageLANPort)
	}
}

// A config from 4.2–4.7 with "extensions" loads: the entry of Orbit's MCP server becomes AgentLink (agents stay
// allowed); extensions are gone (5.1), so the other entries are ignored, whatever they hold.
func TestExtensionsLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	hash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","port":17800,"extensions":[
		{"id":"dev.forge","kind":"service","enabled":true,"manifest":{"id":"dev.forge","name":"Forge","permissions":["notify","panel","island","notes"]},"permissions":["notify","panel"],"token":"`+hash[:63]+`f"},
		{"id":"orbit-mcp","kind":"service","enabled":true,"manifest":{"id":"orbit-mcp","name":"AI agents (MCP)"},"permissions":["notify"],"token":"`+hash+`","addedAt":"2026-10-01T10:00:00Z"}]}`), 0o600)
	s, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	l := s.Get().AgentLink
	if l == nil || l.Token != hash || l.AddedAt.IsZero() {
		t.Fatalf("agent link: %+v", l)
	}
	if s2, _, _ := Load(path); s2.Get().AgentLink == nil || s2.Get().AgentLink.Token != hash {
		t.Fatal("agent link lost on the next load")
	}
	// a disabled or unusable entry doesn't carry over
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","extensions":[{"id":"orbit-mcp","kind":"service","enabled":false,"token":"`+hash+`"}]}`), 0o600)
	if s, _, _ := Load(path); s.Get().AgentLink != nil {
		t.Fatal("a disabled Orbithread MCP entry became the agent link")
	}
	for _, x := range []string{`"garbage"`, `[{"id":7}]`} {
		os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","extensions":`+x+`}`), 0o600)
		if s, _, err := Load(path); err != nil || s.Get().AgentLink != nil {
			t.Fatalf("extensions %s: %v", x, err)
		}
	}
}

// A config from before 5.1 still names Extensions, Focus and timers, Leaving and order tracking: it loads without
// an error; featuresOff and Home's shortcuts lose the removed ids, focus's "Allowed during focus" becomes Do Not
// Disturb's exceptions, and the rest is ignored and goes with the save.
func TestRetiredFeaturesLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk",
		"featuresOff":["focus","calendar","leave","extensions"],
		"homeShortcuts":[{"id":"leave","label":"Leaving"},{"id":"focus","label":"Focus"},{"id":"leave:30","label":"In 30"},{"id":"find","label":"Find"}],
		"focus":{"allowApps":["com.Slack","bad pkg","sms"],"calls":"none","repeatCallers":false},
		"leave":{"off":true,"keywords":["flight"],"lead":45,"checklist":["Keys"]},
		"island":{"deliveries":false,"deliveryStyle":"steps","timerPill":false}}`), 0o600)
	s, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Get()
	if !slices.Equal(c.FeaturesOff, []string{"calendar"}) {
		t.Fatalf("featuresOff %v", c.FeaturesOff)
	}
	if len(c.HomeShortcuts) != 2 || c.HomeShortcuts[0].ID != "focus" || c.HomeShortcuts[1].ID != "find" {
		t.Fatalf("home shortcuts %+v", c.HomeShortcuts)
	}
	if !slices.Equal(c.DND.AllowApps, []string{"com.Slack", "sms"}) || c.DND.CallPolicy() != CallsNone || c.DND.Repeat() {
		t.Fatalf("dnd %+v", c.DND)
	}
	if c.Island.TimerPillOn() {
		t.Fatal("island.timerPill lost")
	}
	b, _ := os.ReadFile(path)
	var saved map[string]json.RawMessage
	if json.Unmarshal(b, &saved) != nil || saved["focus"] != nil || saved["leave"] != nil || saved["dnd"] == nil ||
		regexp.MustCompile(`"deliver`).Match(saved["island"]) {
		t.Fatalf("saved: %s", b)
	}
	// the next load keeps it, and Do Not Disturb's own exceptions win over an old "focus" key
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","dnd":{"calls":"all"},"focus":{"calls":"none"}}`), 0o600)
	if s, _, err := Load(path); err != nil || s.Get().DND.CallPolicy() != CallsAll {
		t.Fatalf("dnd and focus: %v %+v", err, s.Get().DND)
	}
	// a focus block of the wrong shape is ignored
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","focus":"on"}`), 0o600)
	if _, _, err := Load(path); err != nil {
		t.Fatalf("a focus string: %v", err)
	}
	if c, err := Read(path); err != nil || c.DND.CallPolicy() != CallsAll {
		t.Fatalf("read: %v %+v", err, c.DND)
	}
}

// island.layout, batteryRing, floatShortcuts (docs/SYNC.md 2a, 2e): "" / nil mean minimal and on; an unknown layout
// is dropped back to the default.
func TestIslandLayout(t *testing.T) {
	var i Island
	if i.LayoutName() != "minimal" || !i.BatteryRingOn() || !i.FloatShortcutsOn() {
		t.Fatalf("defaults: %q %v %v", i.LayoutName(), i.BatteryRingOn(), i.FloatShortcutsOn())
	}
	for _, l := range []string{"minimal", "compact", "classic"} {
		if !ValidLayout(l) {
			t.Fatalf("%s invalid", l)
		}
	}
	i.Layout = "huge"
	if i.LayoutName() != "minimal" || !i.fix() || i.Layout != "" {
		t.Fatalf("unknown layout kept: %q", i.Layout)
	}
	off := false
	i.Layout, i.BatteryRing, i.FloatShortcuts = "classic", &off, &off
	c := Config{Island: i}
	cl := c.clone()
	*c.Island.BatteryRing = true
	if cl.Island.LayoutName() != "classic" || cl.Island.BatteryRingOn() || cl.Island.FloatShortcutsOn() {
		t.Fatalf("clone: %+v", cl.Island)
	}

	// the design (island.design, SYNC 2f): a stored design wins; before designs, Windows' stored layout is its
	// design, the Mac's never counted (it ignored island.layout); else the platform's default. fix stores it once.
	for _, tc := range []struct{ design, layout, goos, want string }{
		{"ember", "classic", "windows", "ember"}, {"", "classic", "windows", "classic"}, {"", "", "windows", "minimal"},
		{"", "compact", "darwin", "notch"}, {"neon", "", "darwin", "neon"}, {"gone", "compact", "linux", "compact"},
	} {
		def := map[bool]string{true: "notch", false: "minimal"}[tc.goos == "darwin"]
		if got := (Island{Design: tc.design, Layout: tc.layout}).designOn(tc.goos, def); got != tc.want {
			t.Errorf("design %q layout %q on %s: %q, want %q", tc.design, tc.layout, tc.goos, got, tc.want)
		}
	}
	if len(Designs) != 20 || !ValidDesign("notch") || ValidDesign("") || ValidDesign("Minimal") {
		t.Fatalf("designs %v", Designs)
	}
	var d Island
	d.Layout = "classic"
	if !d.fix() || d.Design != d.DesignName() || d.fix() {
		t.Fatalf("fix: design %q", d.Design)
	}
	d.Design, d.ShowTime = "frost", true
	b, _ := json.Marshal(d)
	var back Island
	if json.Unmarshal(b, &back) != nil || back.Design != "frost" || !back.ShowTime || !strings.Contains(string(b), `"design":"frost"`) || !strings.Contains(string(b), `"showTime":true`) {
		t.Fatalf("round trip %s", b)
	}
	if b, _ := json.Marshal(Island{}); strings.Contains(string(b), "showTime") || strings.Contains(string(b), `"design"`) {
		t.Fatalf("empty: %s", b)
	}

	// where the ring shows (island.batteryRingAt): the taskbar by default (4.9); batteryRing false is off wherever it
	// points; an unknown place is the taskbar
	var j Island
	if j.BatteryRingPlace() != RingTaskbar {
		t.Fatalf("default place %q", j.BatteryRingPlace())
	}
	j.fix() // the other defaults
	j.BatteryRingAt = RingIsland
	if j.BatteryRingPlace() != RingIsland || j.fix() {
		t.Fatalf("island: %q", j.BatteryRingPlace())
	}
	no := false
	j.BatteryRing = &no
	if j.BatteryRingPlace() != RingOff || j.BatteryRingAt != RingIsland {
		t.Fatal("off forgets the place, or isn't off")
	}
	on := true
	j.BatteryRing = &on
	if j.BatteryRingPlace() != RingIsland {
		t.Fatal("back on: not where it was")
	}
	j.BatteryRingAt = "tray"
	if !j.fix() || j.BatteryRingAt != RingTaskbar || j.BatteryRingPlace() != RingTaskbar {
		t.Fatalf("unknown place kept: %q", j.BatteryRingAt)
	}
	if !ValidRingPlace("island") || !ValidRingPlace("taskbar") || ValidRingPlace("off") || ValidRingPlace("") {
		t.Fatal("ValidRingPlace")
	}
}

// 4.9: the battery ring moves to the taskbar for configs without island.batteryRingAt, and on Windows the bar and
// the song pop-up go off with it (quietIsland) — once; a config that has batteryRingAt keeps everything. 5.2 then gives
// an island nobody chose a look for its own, which shows at rest (migrateIslandLook).
func TestMigrateRingTaskbar(t *testing.T) {
	defer func(q bool, o string) { quietIsland, islandOS = q, o }(quietIsland, islandOS)
	islandOS = "windows" // the Mac's own migration (hidden at rest) is TestIslandLookMigration's
	for _, q := range []bool{true, false} {
		quietIsland = q
		path := filepath.Join(t.TempDir(), "config.json")
		os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","island":{"media":true,"bar":true,"popUp":true,"reveal":true,"batteryRing":true}}`), 0o600)
		s, _, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		i := s.Get().Island
		if i.BatteryRingPlace() != RingTaskbar || !i.Bar || i.Rest != "line" || i.PopUp == q || !i.Reveal {
			t.Fatalf("quiet %v: migrated %+v", q, i)
		}
		if data, _ := os.ReadFile(path); !strings.Contains(strings.ReplaceAll(string(data), " ", ""), `"batteryRingAt":"taskbar"`) {
			t.Fatalf("not stored: %s", data)
		}
		s.Update(func(c *Config) error { c.Island.Bar, c.Island.PopUp = true, true; return nil }) // turned back on
		if s, _, _ = Load(path); !s.Get().Island.Bar || !s.Get().Island.PopUp {
			t.Fatal("the migration ran again")
		}
		// a config that chose the island keeps it
		os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","island":{"bar":true,"popUp":true,"batteryRingAt":"island"}}`), 0o600)
		if s, _, _ = Load(path); s.Get().Island.BatteryRingPlace() != RingIsland || !s.Get().Island.Bar || !s.Get().Island.PopUp {
			t.Fatalf("chosen place lost: %+v", s.Get().Island)
		}
		// a new install: the defaults, 5.2's look showing at rest
		path = filepath.Join(t.TempDir(), "config.json")
		if s, _, _ = Load(path); s.Get().Island.BatteryRingPlace() != RingTaskbar || !s.Get().Island.Bar || s.Get().Island.PopUp == q ||
			s.Get().Island.Look() != platform.DefaultLookOn("windows") {
			t.Fatalf("quiet %v: new install %+v", q, s.Get().Island)
		}
	}
}

// The port bridge (PROTOCOL 28.2) was removed: a config with its "bridge" key and a device's "bridge" permission
// still loads, and the permission is dropped.
func TestLoadRemovedPortBridge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","bridge":{"ports":[3000]},"watchDownloads":true,`+
		`"devices":[{"id":"pc1","name":"Laptop","kind":"pc","perms":{"bridge":"allow","power":"deny"}}]}`), 0o600)
	s, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	c := s.Get()
	if !c.WatchDownloads || len(c.Devices) != 1 {
		t.Fatalf("%+v", c)
	}
	if p := c.Devices[0].Perms; p["power"] != auth.Deny || p["bridge"] != "" {
		t.Errorf("perms %v", p)
	}
}

// Reading answers aloud is on unless turned off; a speed out of range (a hand-edited file) goes back to normal.
func TestVoiceClaudeSpeak(t *testing.T) {
	var c Config
	if !c.Voice.Claude.SpeakOn() {
		t.Fatal("off by default")
	}
	off := false
	c.Voice.Claude.Speak, c.Voice.Claude.SpeakRate, c.Voice.Claude.SpeakVoice = &off, MaxSpeakRate+1, strings.Repeat("x", MaxSpeakVoice+1)
	d := c.clone()
	*d.Voice.Claude.Speak = true
	if c.Voice.Claude.SpeakOn() {
		t.Fatal("clone shares speak")
	}
	if !c.Voice.fix() || c.Voice.Claude.SpeakRate != 0 || c.Voice.Claude.SpeakVoice != "" {
		t.Fatalf("fix: %+v", c.Voice.Claude)
	}
	c.Voice.Claude.SpeakRate = MinSpeakRate
	if c.Voice.fix() {
		t.Fatal("fixed a good speed")
	}
	// the engine: an unknown one is the default (Windows); the natural voice's id is capped
	c.Voice.Claude.SpeakEngine, c.Voice.Claude.NaturalVoice = "sapi6", strings.Repeat("x", MaxNaturalVoice+1)
	if !c.Voice.fix() || c.Voice.Claude.SpeakEngine != "" || c.Voice.Claude.NaturalVoice != "" || c.Voice.Claude.Natural() {
		t.Fatalf("fix engine: %+v", c.Voice.Claude)
	}
	c.Voice.Claude.SpeakEngine, c.Voice.Claude.NaturalVoice = SpeakNatural, "M3"
	if c.Voice.fix() || !c.Voice.Claude.Natural() {
		t.Fatal("fixed a good engine")
	}
}

// "Orbit, <command>" in the middle of speech is on unless turned off; changing it restarts the listener.
func TestVoiceMid(t *testing.T) {
	var c Config
	if !c.Voice.MidOn() {
		t.Fatal("off by default")
	}
	c.Voice.Enabled, c.Voice.Mic = true, "mic1"
	on := c.Voice.Key()
	off := false
	c.Voice.Mid = &off
	if c.Voice.Key() == on {
		t.Fatal("same key with it off")
	}
	d := c.clone()
	*d.Voice.Mid = true
	if c.Voice.MidOn() {
		t.Fatal("clone shares mid")
	}
}

// The speech model is the light one unless the heavy one is chosen; anything else is the light one. Choosing the
// heavy one restarts the listener (it loads the model). The meeting's older choice is read as the fallback and moved
// to voice.model by fix, so it's never written again. Calls are watched for and the hotkey answers unless
// turned off.
func TestVoiceModel(t *testing.T) {
	var c Config
	if c.Voice.Heavy() || c.Voice.Model != "" || !c.Voice.Meeting.AutoOn() || !c.Voice.Meeting.HotkeyOn() {
		t.Fatalf("defaults: %+v", c.Voice)
	}
	c.Voice.Enabled, c.Voice.Mic = true, "mic1"
	key := c.Voice.Key()
	c.Voice.Model = SpeechHeavy
	if !c.Voice.Heavy() || c.Voice.fix() || c.Voice.Key() == key {
		t.Fatalf("heavy: %+v", c.Voice)
	}
	heavyKey := c.Voice.Key()
	c.Voice.Model = "whisper-turbo"
	if !c.Voice.Heavy() || c.Voice.Speech() != "whisper-turbo" || c.Voice.fix() || c.Voice.Key() == heavyKey {
		t.Fatalf("whisper: %+v", c.Voice)
	}
	c.Voice.Model = "huge"
	if !c.Voice.fix() || c.Voice.Model != "" || c.Voice.Heavy() || c.Voice.Speech() != SpeechLight {
		t.Fatalf("fix: %+v", c.Voice)
	}
	// tonight's choice in voice.meeting.model survives
	var old Config
	if err := json.Unmarshal([]byte(`{"voice":{"meeting":{"model":"heavy"}}}`), &old); err != nil {
		t.Fatal(err)
	}
	if !old.Voice.Heavy() || !old.Voice.fix() || old.Voice.Model != SpeechHeavy || old.Voice.Meeting.Model != "" || !old.Voice.Heavy() {
		t.Fatalf("older choice: %+v", old.Voice)
	}
	if b, _ := json.Marshal(old.Voice.Meeting); string(b) != `{}` {
		t.Fatalf("meeting written as %s", b)
	}
	// voice.model wins over the older place
	old.Voice.Model, old.Voice.Meeting.Model = SpeechLight, SpeechHeavy
	if old.Voice.Heavy() || !old.Voice.fix() || old.Voice.Model != SpeechLight {
		t.Fatalf("both: %+v", old.Voice)
	}
	old.Voice.Meeting.AutoOff, old.Voice.Meeting.HotkeyOff = true, true
	if old.Voice.Meeting.AutoOn() || old.Voice.Meeting.HotkeyOn() || old.Voice.fix() {
		t.Fatalf("off: %+v", old.Voice.Meeting)
	}
}

// Ask Claude's model is Opus unless another is chosen; the MCP servers allowed in meetings are names only, at most
// MaxClaudeMCP, never twice.
func TestVoiceClaudeModelAndMCP(t *testing.T) {
	var c VoiceClaude
	if c.ModelName() != "opus" {
		t.Fatalf("default model %q", c.ModelName())
	}
	if c.Model = "fable"; c.ModelName() != "fable" {
		t.Fatalf("model %q", c.ModelName())
	}
	v := Voice{Claude: VoiceClaude{MCP: []string{"github", "a b", "github", "linear", strings.Repeat("x", MaxClaudeMCPLen+1), "x,y"}}}
	if !v.fix() || strings.Join(v.Claude.MCP, ",") != "github,linear" {
		t.Fatalf("fix: %q", v.Claude.MCP)
	}
	if v.fix() {
		t.Fatal("fixed twice")
	}
	d := v.Claude.clone()
	d.MCP[0] = "changed"
	if v.Claude.MCP[0] != "github" {
		t.Fatal("clone shares the list")
	}
}

func TestKeepChecklists(t *testing.T) {
	n := func(d int) *int { return &d }
	for _, c := range []struct {
		days *int
		want int
	}{{nil, 7}, {n(0), 0}, {n(1), 1}, {n(30), 30}, {n(5), 7}, {n(-1), 7}} {
		if got := (Vault{ChecklistDays: c.days}).KeepChecklists(); got != c.want {
			t.Errorf("%v: %d, want %d", c.days, got, c.want)
		}
	}
	var c Config
	if err := json.Unmarshal([]byte(`{"vault":{"checklistDays":0}}`), &c); err != nil || c.Vault.KeepChecklists() != 0 {
		t.Errorf("until deleted from JSON: %v %d", err, c.Vault.KeepChecklists())
	}
}

// The music screen, the control screen and the desktop clock were removed in 5.1.8: a config from before still
// loads, their keys and the "music" feature id go with the next save.
func TestRemovedScreensDropped(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"id":"0123456789abcdef","name":"Desk","featuresOff":["music","calls"],`+
		`"music":{"enabled":true,"captions":"windows","mood":"sad"},"controlScreen":{"enabled":true,"monitor":"all"},`+
		`"deskClock":{"enabled":true}}`), 0o600)
	s, _, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if off := s.Get().FeaturesOff; len(off) != 1 || off[0] != "calls" {
		t.Errorf("featuresOff %v", off)
	}
	if _, err := s.Update(func(*Config) error { return nil }); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	for _, k := range []string{`"music"`, `"controlScreen"`, `"deskClock"`} {
		if strings.Contains(string(b), k) {
			t.Errorf("%s still saved: %s", k, b)
		}
	}
}
