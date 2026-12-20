// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orbit/internal/platform"
)

// A config from before the look's choices (island.design, or only island.layout) gets the nearest combination by
// the table, for every one of the twenty ids, and keeps its design for an older Orbit; the Mac stays hidden at rest
// where it had nothing; stored choices are kept, checked and written back as the nearest old design.
func TestIslandLookMigration(t *testing.T) {
	defer func(o string) { islandOS = o }(islandOS)
	islandOS = "windows"
	if len(Designs) != 20 {
		t.Fatalf("%d designs", len(Designs))
	}
	for _, id := range Designs {
		want, ok := platform.IslandLookOfDesign(id)
		if !ok {
			t.Fatalf("%s: not in the table", id)
		}
		i := Island{Design: id, Bar: true}
		if !i.fixLook("windows") {
			t.Fatalf("%s: nothing filled in", id)
		}
		if got := i.Look(); got != want {
			t.Errorf("%s: %+v, want %+v", id, got, want)
		}
		if i.Design != id || i.Rest == "" || i.Player == "" || i.Background == "" || i.Outline == "" || i.Corners == "" || i.ShortcutStyle == "" {
			t.Errorf("%s: stored %+v", id, i)
		}
		if i.fixLook("windows") {
			t.Errorf("%s: fixLook changed it again", id)
		}
		// on the Mac: the same choices, hidden at rest as it was (no notch: nothing there)
		m := Island{Design: id, Bar: true}
		m.fixLook("darwin")
		if got := m.Look(); m.Bar || got.Rest != platform.RestHidden || got.Player != want.Player || got.Background != want.Background {
			t.Errorf("%s on the Mac: %+v (bar %v)", id, got, m.Bar)
		}
	}
	// the notch stays the notch
	n := Island{Design: "notch", Bar: true}
	n.fixLook("windows")
	if n.Look().Rest != platform.RestNotch {
		t.Fatalf("notch: %+v", n.Look())
	}
	// a layout alone (before designs) is its design
	for _, l := range []string{"minimal", "compact", "classic"} {
		want, _ := platform.IslandLookOfDesign(l)
		i := Island{Layout: l, Bar: true}
		i.fixLook("windows")
		if i.Look() != want {
			t.Errorf("layout %s: %+v", l, i.Look())
		}
	}
	// stored choices win over the design; unknown ones become the design's; the accent is checked
	i := Island{Design: "notch", Bar: true, Rest: "pill", Player: "cover", Background: "plaid", Outline: "glow", Corners: "square",
		ShortcutStyle: "tiles", Accent: "#ABCDEF"}
	i.fixLook("windows")
	notch, _ := platform.IslandLookOfDesign("notch")
	if l := i.Look(); l.Rest != "pill" || l.Player != "cover" || l.Background != notch.Background || l.Outline != "glow" || !l.Tiles ||
		l.Accent != 0xABCDEF || i.Accent != "#abcdef" {
		t.Fatalf("stored choices: %+v (%+v)", l, i)
	}
	i.Accent = "teal"
	i.fixLook("windows")
	if i.Accent != "" {
		t.Fatalf("a bad accent kept: %q", i.Accent)
	}
	// SetLook writes the nearest old design back; Hidden turns the bar off and keeps the shape for later
	var s Island
	s.SetLook(platform.IslandLook{Rest: platform.RestHidden, Player: "wide", Background: "dark", Outline: "none", Corners: "soft"})
	if s.Bar || s.Look().Rest != platform.RestHidden || !ValidDesign(s.Design) || !ValidLayout(s.Layout) {
		t.Fatalf("SetLook hidden: %+v", s)
	}
	s.SetLook(platform.IslandLook{Rest: "line", Player: "wide", Background: "dark", Outline: "none", Corners: "soft"})
	if !s.Bar || s.Look().Rest != "line" {
		t.Fatalf("SetLook line: %+v", s)
	}
	// a new install: one look per OS, showing at rest; stored in the file
	path := filepath.Join(t.TempDir(), "config.json")
	st, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if l := st.Get().Island.Look(); l != platform.DefaultLookOn("windows") || st.Get().Island.Opening != "snappy" ||
		(platform.IslandLook{Rest: "line", Player: "compact", Background: "glass", Outline: "none", Corners: "soft"}) != l {
		t.Fatalf("new install: %+v", l)
	}
	data, _ := os.ReadFile(path)
	var back struct{ Island map[string]any }
	json.Unmarshal(data, &back)
	if back.Island["rest"] != "line" || back.Island["player"] != "compact" || back.Island["design"] == nil {
		t.Fatalf("new install stored: %v", back.Island)
	}
	// an older config is migrated on load and keeps its design for an older Orbit
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","island":{"bar":true,"design":"ember","batteryRingAt":"island"}}`), 0o600)
	st, _, _ = Load(path)
	ember, _ := platform.IslandLookOfDesign("ember")
	if st.Get().Island.Look() != ember || st.Get().Island.Design != "ember" {
		t.Fatalf("ember on load: %+v", st.Get().Island)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(strings.ReplaceAll(string(data), " ", ""), `"design":"ember"`) {
		t.Fatalf("ember's design not kept: %s", data)
	}
	// the same config on the Mac: ember's choices, hidden at rest as it was
	islandOS = "darwin"
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","island":{"bar":true,"design":"ember","batteryRingAt":"island"}}`), 0o600)
	st, _, _ = Load(path)
	if m := st.Get().Island; m.Bar || m.Look().Rest != platform.RestHidden || m.Look().Player != ember.Player || m.Design != "ember" {
		t.Fatalf("ember on load on the Mac: %+v", m)
	}
	islandOS = "windows"
}
