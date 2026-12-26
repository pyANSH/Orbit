// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"testing"

	"orbit/internal/platform"
)

func loadText(t *testing.T, text string) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return s, path
}

// 5.2 turned some defaults on. A file from before it takes them; what it says itself, and any later choice, stays.
func TestDefaults52(t *testing.T) {
	s, path := loadText(t, `{"id":"0123456789abcdef","name":"Desk","lan":{"enabled":false,"port":17801,"networks":["Home"]}}`)
	c := s.Get()
	if !c.LAN.Full || c.LAN.Allowed || !c.WatchDownloads || !c.PCShots.On || c.Defaults != defaultsVersion {
		t.Fatalf("older file: %+v downloads %v shots %v", c.LAN, c.WatchDownloads, c.PCShots.On)
	}
	s.Update(func(c *Config) error {
		c.LAN.Full, c.WatchDownloads, c.PCShots.On = false, false, false
		return nil
	})
	s, _, _ = Load(path)
	if c = s.Get(); c.LAN.Full || c.WatchDownloads || c.PCShots.On {
		t.Fatalf("a later off isn't kept: %+v", c.LAN)
	}
	// full access switched on before 5.2 had the yes to the firewall prompt
	s, _ = loadText(t, `{"id":"0123456789abcdef","name":"Desk","lanAuto":false,"lan":{"port":17801,"full":true}}`)
	if c = s.Get(); !c.LAN.Full || !c.LAN.Allowed {
		t.Fatalf("on before 5.2: %+v", c.LAN)
	}
	// the home network switched off stays off: the new default doesn't turn it on
	s, path = loadText(t, `{"id":"0123456789abcdef","name":"Desk","lanAuto":false,"lan":{"port":17801}}`)
	if c = s.Get(); c.LAN.Full {
		t.Fatal("full access turned the home network on")
	}
	if s, _, _ = Load(path); s.Get().LAN.Full {
		t.Fatal("… on the second start")
	}
}

// An island whose look nobody chose gets 5.2's; a chosen one stays, and so does an old default look picked later.
func TestIslandLook52(t *testing.T) {
	defer func(o string) { islandOS = o }(islandOS)
	islandOS = "windows"
	want := platform.DefaultLookOn("windows")
	const head = `{"id":"0123456789abcdef","name":"Desk","island":{"batteryRingAt":"taskbar",`
	old := `"rest":"notch","player":"card","shortcutStyle":"icons","background":"art","outline":"thin","corners":"round"`
	for name, isl := range map[string]string{
		"5.0's default":                old + `,"bar":true,"opening":"swell"}}`,
		"… hidden at rest (4.9 quiet)": old + `,"bar":false}}`,
		"4.8's default":                `"layout":"minimal","bar":true}}`,
	} {
		s, path := loadText(t, head+isl)
		if i := s.Get().Island; i.Look() != want || i.Opening != "snappy" || !i.Bar {
			t.Errorf("%s: %+v", name, i)
		}
		s.Update(func(c *Config) error { c.Island.SetLook(platform.DefaultIslandLook); return nil })
		if s, _, _ = Load(path); s.Get().Island.Look() != platform.DefaultIslandLook {
			t.Errorf("%s: the old look, picked later, is gone", name)
		}
	}
	s, _ := loadText(t, head+`"rest":"pill","player":"cover","shortcutStyle":"icons","background":"dark","outline":"thin","corners":"round","bar":true,"opening":"bouncy"}}`)
	if i := s.Get().Island; i.Rest != "pill" || i.Player != "cover" || i.Opening != "bouncy" {
		t.Errorf("a chosen look: %+v", i)
	}
	islandOS = "darwin"
	s, _ = loadText(t, head+old+`,"bar":true,"opening":"swell"}}`)
	if i := s.Get().Island; i.Look() != platform.DefaultIslandLook || i.Opening != "swell" {
		t.Errorf("the Mac keeps its look: %+v", i)
	}
}

func TestIslandSetShown(t *testing.T) {
	defer func(o string) { islandOS = o }(islandOS)
	islandOS = "windows"
	i := Island{Media: false, Bar: true, Side: "left", Pos: &IslandPos{Monitor: "m", X: 0.2, Y: 0.9}}
	i.SetShown(false)
	if i.Pos == nil || i.Side != "left" {
		t.Fatal("off resets the place")
	}
	i.SetShown(true)
	if !i.Media || i.Pos != nil || i.Side != DefaultSide || !i.Reveal {
		t.Fatalf("off then on: %+v", i)
	}
	i.Pos = &IslandPos{Monitor: "m"}
	i.SetShown(true)
	if i.Pos == nil {
		t.Fatal("on while on moved it")
	}
	islandOS = "darwin"
	for _, reveal := range []bool{false, true} {
		i := Island{Media: true, Bar: !reveal, Reveal: reveal}
		i.SetShown(false)
		i.SetShown(true)
		if !i.Media || i.Reveal != reveal || i.Bar == reveal {
			t.Fatalf("the Mac's edge choice changed: %+v", i)
		}
	}
}
