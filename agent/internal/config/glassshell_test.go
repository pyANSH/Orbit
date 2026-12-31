// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGlassShell(t *testing.T) {
	off := GlassShell{Style: "off", Rest: "notch", HideTaskbar: true, TakeKeys: true}
	for name, c := range map[string]struct {
		file string // "" = no config yet
		want GlassShell
	}{
		"new":            {"", off},
		"older config":   {`{"id":"a","name":"Desk"}`, off},
		"empty":          {`{"id":"a","glassShell":{}}`, off},
		"unknown style":  {`{"id":"a","glassShell":{"style":"neon","hideTaskbar":true,"takeKeys":true}}`, GlassShell{"off", "notch", true, false, true}},
		"wrong case":     {`{"id":"a","glassShell":{"style":"Float"}}`, off},
		"only the style": {`{"id":"a","glassShell":{"style":"rail"}}`, GlassShell{"rail", "notch", true, false, true}},
		"keys off":       {`{"id":"a","glassShell":{"style":"rail","takeKeys":false}}`, GlassShell{"rail", "notch", true, false, false}},
		"everything":     {`{"id":"a","glassShell":{"style":"hub","rest":"always","hideTaskbar":false,"takeKeys":true}}`, GlassShell{"hub", "always", false, false, true}},
		"light":          {`{"id":"a","glassShell":{"style":"float","light":true}}`, GlassShell{"float", "notch", true, true, true}},
		"unknown rest":   {`{"id":"a","glassShell":{"style":"float","rest":"sometimes"}}`, GlassShell{"float", "notch", true, false, true}},
		"small":          {`{"id":"a","glassShell":{"style":"rail","rest":"small"}}`, GlassShell{"rail", "small", true, false, true}},
		"nothing":        {`{"id":"a","glassShell":{"style":"hub","rest":"none"}}`, GlassShell{"hub", "none", true, false, true}},
		"clear":          {`{"id":"a","glassShell":{"style":"float","rest":"clear"}}`, GlassShell{"float", "clear", true, false, true}},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if c.file != "" {
				if err := os.WriteFile(path, []byte(c.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 { // and again from what was saved
				st, _, err := Load(path)
				if err != nil {
					t.Fatal(err)
				}
				if got := st.Get().GlassShell; got != c.want {
					t.Fatalf("%+v, want %+v", got, c.want)
				}
			}
		})
	}
	if got := Memory(Config{}).Get().GlassShell; got != off {
		t.Errorf("in memory: %+v", got)
	}
}

func TestGlassShellSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	st, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	want := GlassShell{Style: "bar", Rest: "clear"}
	if _, err := st.Update(func(c *Config) error { c.GlassShell = want; return nil }); err != nil {
		t.Fatal(err)
	}
	again, _, err := Load(path)
	if err != nil || again.Get().GlassShell != want {
		t.Fatalf("%+v, %v", again.Get().GlassShell, err)
	}
}

func TestGlassShellTurnOn(t *testing.T) {
	for from, want := range map[string]string{"": "float", "off": "float", "neon": "float", "float": "float", "bar": "bar", "hub": "hub"} {
		g := GlassShell{Style: from}
		if g.TurnOn(); g.Style != want {
			t.Errorf("%q turned on: %q, want %q", from, g.Style, want)
		}
	}
	if s := GlassStyles(); len(s) != 5 || s[0] != "off" || s[1] != "float" {
		t.Errorf("styles %v", s)
	}
	if r := GlassRests(); len(r) != 5 || r[0] != "notch" {
		t.Errorf("rests %v", r)
	}
}
