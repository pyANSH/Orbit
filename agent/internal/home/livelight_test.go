// SPDX-License-Identifier: GPL-3.0-or-later

package home

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"testing"
	"time"

	"orbit/internal/platform"
)

type liveVault struct{}

func (liveVault) Protect(b []byte) ([]byte, error)   { return platform.ProtectSecret(b) }
func (liveVault) Unprotect(b []byte) ([]byte, error) { return platform.UnprotectSecret(b) }

// TestLiveLight sets colours and a warmth on a real Tuya bulb through the cloud and reads back what the bulb reports.
// ORBIT_LIGHT_HOME = a Home folder (home.json, secrets.bin; only read), ORBIT_LIGHT_ID = the bulb's id. The bulb goes
// back to how it was. Skipped without them.
func TestLiveLight(t *testing.T) {
	dir, id := os.Getenv("ORBIT_LIGHT_HOME"), os.Getenv("ORBIT_LIGHT_ID")
	if dir == "" || id == "" {
		t.Skip("no ORBIT_LIGHT_HOME and ORBIT_LIGHT_ID")
	}
	real, err := Open(dir, liveVault{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := real.Get()
	d, ok := cfg.Device(id)
	if !ok {
		t.Fatal("no such device")
	}
	// a store of its own with this bulb and the cloud project only: nothing else is polled, nothing is written to dir
	s, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(func(c *Config) error { c.Tuya, c.Devices = cfg.Tuya, []Device{d}; return nil }); err != nil {
		t.Fatal(err)
	}
	s.SetSecrets(map[string]string{SecretTuya(): real.Secret(SecretTuya())})
	m := NewManager(s, Hooks{Log: t.Logf})
	m.Start()
	defer m.Stop()
	cl := m.cloudClient()
	if cl == nil {
		t.Fatal("no Tuya cloud project")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	show := func(what string) map[string]any {
		v, err := cl.CloudStatus(ctx, id)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		t.Logf("%-28s on=%v mode=%v bright=%v temp=%v colour=%v", what, v["switch_led"], v["work_mode"],
			first(v, brightCodes), first(v, tempCodes), first(v, colourCodes))
		if what == "before" {
			t.Logf("names in the reading: %v", slices.Sorted(maps.Keys(v)))
		}
		return modelCodes(d, v)
	}
	was := show("before")
	if v := os.Getenv("ORBIT_LIGHT_BACK"); v != "" { // values (JSON, by code) to end with instead of the ones it has now
		if err := json.Unmarshal([]byte(v), &was); err != nil {
			t.Fatal(err)
		}
	}
	defer func() {
		back := map[string]any{}
		for _, codes := range [][]string{{"switch_led", "work_mode"}, brightCodes, tempCodes, colourCodes} {
			for _, c := range codes {
				if v, ok := was[c]; ok {
					back[c] = v
				}
			}
		}
		if err := cl.ThingSet(ctx, id, thingColours(d, back)); err != nil {
			t.Errorf("putting the bulb back: %v", err)
		}
		time.Sleep(3 * time.Second)
		show("put back")
	}()
	on := true
	if _, err := m.Control(ctx, id, Command{On: &on}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	if os.Getenv("ORBIT_LIGHT_OLD") != "" { // what was sent before: JSON through the thing model
		err := cl.ThingSet(ctx, id, map[string]any{"work_mode": ModeColour, "colour_data": `{"h":300,"s":1000,"v":1000}`})
		time.Sleep(4 * time.Second)
		show("JSON, hue 300 (the old way)")
		t.Logf("the old way's error: %v", err)
	}
	for _, want := range []HSV{{0, 100, 100}, {120, 100, 100}, {240, 100, 60}} {
		if _, err := m.Control(ctx, id, Command{Color: &want}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second)
		got := stateOf(d, show("colour"))
		if got.Mode != ModeColour || got.Color == nil || *got.Color != want {
			t.Errorf("asked for %+v, the bulb reports %+v in mode %q", want, got.Color, got.Mode)
		}
	}
	temp := 20
	if _, err := m.Control(ctx, id, Command{Temp: &temp}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * time.Second)
	if got := stateOf(d, show("warmth 20")); got.Mode != ModeWhite || got.Temp == nil || *got.Temp != temp {
		t.Errorf("warmth: the bulb reports %v in mode %q", got.Temp, got.Mode)
	}
}

func first(v map[string]any, codes []string) any {
	for _, c := range codes {
		if x, ok := v[c]; ok {
			return x
		}
	}
	return nil
}
