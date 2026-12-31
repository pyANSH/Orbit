// SPDX-License-Identifier: GPL-3.0-or-later

package demo

import (
	"testing"
	"time"

	"orbit/internal/glass/core"
)

// The checks and the pictures stand on this content: every panel needs something to show, and what is shown must
// not depend on the hour it runs at.
func TestState(t *testing.T) {
	now := time.Date(2026, 12, 28, 9, 41, 0, 0, time.UTC)
	t.Run("the mockups'", func(t *testing.T) { testState(t, now, State(now)) })
	t.Run("heavy", func(t *testing.T) {
		st := Heavy(now)
		testState(t, now, st)
		pinned, seen := 0, map[string]bool{}
		for _, a := range st.Apps {
			if a.Pinned && a.Icon != nil && len(a.Icon.Pix) == 4*a.Icon.W*a.Icon.H {
				pinned++
			}
		}
		for _, n := range st.Notices {
			if seen[n.ID] {
				t.Errorf("two notices %q", n.ID)
			}
			seen[n.ID] = true
		}
		if len(st.Notices) != 26 || len(st.Windows) != 12 || pinned != 12 {
			t.Errorf("%d notices, %d windows, %d pinned apps with pictures", len(st.Notices), len(st.Windows), pinned)
		}
		if len(State(now).Notices) != 3 || State(now).Apps[0].Icon != nil {
			t.Error("the mockups' content became heavy too")
		}
	})
}

func testState(t *testing.T, now time.Time, st core.State) {
	if !st.Now.Equal(now) {
		t.Errorf("Now is %v", st.Now)
	}
	if len(st.Apps) == 0 || len(st.Windows) == 0 || len(st.Notices) == 0 || len(st.Switches) == 0 || st.Media == nil {
		t.Fatalf("a panel would be empty: %d apps, %d windows, %d notices, %d switches, media %v",
			len(st.Apps), len(st.Windows), len(st.Notices), len(st.Switches), st.Media != nil)
	}
	flash := 0
	for _, a := range st.Apps {
		if a.Flash && a.Running && !a.Active {
			flash++
		}
	}
	if len(st.Switches) != 14 || len(st.Wifi.Nets) == 0 || len(st.Bluetooth) == 0 || len(st.Outputs) == 0 || len(st.Tray) == 0 || flash != 1 {
		t.Errorf("a page would be empty: %d switches, %d networks, %d devices, %d outputs, %d icons, %d apps that ask for attention",
			len(st.Switches), len(st.Wifi.Nets), len(st.Bluetooth), len(st.Outputs), len(st.Tray), flash)
	}
	ids := map[string]bool{}
	for _, a := range st.Apps {
		if a.ID == "" || a.Name == "" || ids[a.ID] {
			t.Errorf("app %+v has no id or name, or its id is taken", a)
		}
		ids[a.ID] = true
	}
	for _, w := range st.Windows {
		if !ids[w.App] {
			t.Errorf("window %q belongs to no app (%q)", w.Title, w.App)
		}
	}
	for _, n := range st.Notices {
		if n.At.After(now) {
			t.Errorf("notice %q is from the future", n.Title)
		}
	}
}
