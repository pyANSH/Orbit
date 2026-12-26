// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"orbit/internal/platform"
)

func TestIslandSiteConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	st, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := json.Marshal(st.Get()); err != nil || strings.Contains(string(b), "islandSites") {
		t.Fatal("an unconfigured installation should omit islandSites")
	}
	q := DefaultSiteSchedule()
	q.Enabled = true
	last := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	spec := platform.IslandSiteSpec{Version: 1, ID: "board", Name: "Board", Title: "Open board", URL: "https://board.example.org",
		LoginHosts: []string{"login.example.org"}, Window: &platform.IslandSiteWindow{Width: 500, Height: 640}}
	site := IslandSite{Instance: RandomHex(16), Spec: spec, Enabled: true, Schedule: q, Last: last, Later: last.Add(20 * time.Minute), Day: "2026-12-26", Slot: 9*3600 + 1, Count: 1}
	_, err = st.Update(func(c *Config) error {
		c.IslandSites = IslandSites{"board": site, "unlisted": site}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := st.Get().IslandSites
	snapshot["board"].Spec.LoginHosts[0] = "other.example.org"
	snapshot["board"].Spec.Window.Width = 850
	delete(snapshot, "board")
	if got := st.Get().IslandSites; len(got) != 1 || !reflect.DeepEqual(got["board"], site) {
		t.Fatalf("unexpected settings after cloning: %+v", got)
	}
	reopened, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Get().IslandSites["board"]; !reflect.DeepEqual(got, site) {
		t.Fatalf("restart lost the reminder: %+v", got)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{`"board": {`, `"other": {`},
		{site.Instance, "board"},
		{`"spec": {`, `"spec": {"unknown": true,`},
		{`"https://board.example.org"`, `"https://127.0.0.1"`},
		{`"https://board.example.org"`, `false`},
		{`"https://board.example.org"`, `"https://board.example.org/` + strings.Repeat("a", IslandSiteManifestLimit) + `"`},
	} {
		corrupt := strings.Replace(string(raw), change[0], change[1], 1)
		if err := os.WriteFile(path, []byte(corrupt), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := Read(path)
		if err != nil || len(c.IslandSites) != 0 {
			t.Errorf("bad installation %s was not isolated: %v", change[0], err)
		}
	}
	site.Schedule.Limit = 7
	c := Memory(Config{IslandSites: IslandSites{"board": site}}).Get()
	if got := c.IslandSites["board"]; got.Schedule != DefaultSiteSchedule() || !got.Later.IsZero() {
		t.Fatalf("bad schedule was not disabled: %+v", got)
	}
}

func TestIslandSiteScheduleValidation(t *testing.T) {
	for _, q := range []SiteSchedule{
		{Start: "9:00", End: "18:00", GapMinutes: 90, Limit: 3},
		{Start: "09:00", End: "24:00", GapMinutes: 90, Limit: 3},
		{Start: "09:00", End: "09:00", GapMinutes: 90, Limit: 3},
		{Start: "09:00", End: "18:00", GapMinutes: 14, Limit: 3},
		{Start: "09:00", End: "18:00", GapMinutes: 361, Limit: 3},
		{Start: "09:00", End: "18:00", GapMinutes: 90, Limit: 0},
		{Start: "09:00", End: "18:00", GapMinutes: 90, Limit: 7},
	} {
		if q.Valid() {
			t.Errorf("accepted %+v", q)
		}
	}
	for _, q := range []SiteSchedule{{Start: "23:00", End: "01:00", GapMinutes: 15, Limit: 6}, {Start: "00:00", End: "18:00", GapMinutes: 360, Limit: 1}} {
		if !q.Valid() {
			t.Errorf("rejected %+v", q)
		}
	}
}

func TestIslandSiteManifest(t *testing.T) {
	spec := platform.IslandSiteSpec{Version: 1, ID: "a", Name: "Board", Title: "Open board", URL: "https://board.example.org/tasks"}
	check := func(s platform.IslandSiteSpec, valid bool) {
		t.Helper()
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := ParseIslandSiteSpec(raw)
		if ok != valid || ok && !reflect.DeepEqual(s, got) {
			t.Errorf("got valid=%v for %s", ok, raw)
		}
	}
	check(spec, true)
	full := spec
	full.ID, full.Name, full.Title = "a.2-"+strings.Repeat("x", 60), strings.Repeat("界", 40), strings.Repeat("b", 32)
	full.LoginHosts = []string{"a.example.org", "b.example.org", "c.example.org", "d.example.org"}
	full.Window = &platform.IslandSiteWindow{Width: 320, Height: 960}
	check(full, true)
	full.Window = &platform.IslandSiteWindow{Width: 1200, Height: 280}
	check(full, true)

	for _, id := range []string{"", "A", "0a", "a-", "a.", "a..b", "a-.b", "a--b", "a_b", "a/b", "é", strings.Repeat("x", 65)} {
		s := spec
		s.ID = id
		check(s, false)
	}
	for _, label := range []string{"", "  ", "a\tb", "ab\n", "a\x00", "a\u202eb", "\u200b", "\u200d", "\u2028", "\u3164", strings.Repeat("x", 41)} {
		s := spec
		s.Name = label
		check(s, false)
		s.Name, s.Title = spec.Name, label
		check(s, false)
	}
	s := spec
	s.Title = strings.Repeat("x", 33)
	check(s, false)
	for _, dest := range []string{"", "http://board.example.org", "file:///tmp/board", "https://a:b@board.example.org", "https://@board.example.org",
		"https://board.example.org?", "https://board.example.org#", "https://board.example.org/?a=b", "https://board.example.org/path#part",
		"https://board.example.org:9443", "https://board.example.org:443", "https://board.example.org:", "https://board.example.org/%0A", "https://board.example.org/%E2%80%AE", "https://board.example.org/\\path"} {
		s := spec
		s.URL = dest
		check(s, false)
	}
	for _, host := range []string{"", "*.example.org", "a..org", "-a.example.org", "a.example.org.", "a b.org", "example.界", "localhost", "host", "a.local", "a.localhost", "a.internal", "a.home.arpa", "a.lan",
		"127.0.0.1", "192.168.1.1", "8.8.8.8", "[::1]", "[2001:db8::1]", "2130706433", "0x7f.1", "127.0x1", "0177.1"} {
		s := spec
		s.URL = "https://" + host
		check(s, false)
		s.URL, s.LoginHosts = spec.URL, []string{host}
		check(s, false)
	}
	for _, hosts := range [][]string{{"BOARD.example.org"}, {"login.example.org", "LOGIN.EXAMPLE.ORG"}, {"login.example.org/path"}, {"login.example.org:443"}, append(full.LoginHosts, "e.example.org")} {
		s := spec
		s.LoginHosts = hosts
		check(s, false)
	}
	for _, w := range []platform.IslandSiteWindow{{Width: 319, Height: 500}, {Width: 1201, Height: 500}, {Width: 500, Height: 279}, {Width: 500, Height: 961}} {
		s := spec
		s.Window = &w
		check(s, false)
	}
}
