// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"testing"
	"time"
)

// Drop to send: the circles' row, hit-testing and labels.
func TestDropLayout(t *testing.T) {
	w, h, slots := dropLayout(3, 420)
	if w != 420 || h != dropTitleH+dropCircle+dropNameH+dropPadB || len(slots) != 3 {
		t.Fatalf("3 devices: %d×%d %v", w, h, slots)
	}
	// centred, evenly spaced, one row under the title
	if l, r := slots[0].X-slots[0].R, w-(slots[2].X+slots[2].R); l-r > 1 || r-l > 1 {
		t.Fatalf("not centred: %d left, %d right", l, r)
	}
	for i, s := range slots {
		if s.Y != dropTitleH+dropCircle/2 || s.R != dropCircle/2 || i > 0 && s.X-slots[i-1].X != dropCircle+dropGap {
			t.Fatalf("slot %d %+v", i, s)
		}
	}
	// many devices: wider than the island, at most dropMax; none: a panel for the hint
	w, _, slots = dropLayout(20, 420)
	if len(slots) != dropMax || w != dropMax*dropCircle+(dropMax-1)*dropGap+2*dropPadX {
		t.Fatalf("20 devices: %d wide, %d slots", w, len(slots))
	}
	if w, _, slots = dropLayout(0, 0); w != dropMinW || len(slots) != 0 {
		t.Fatalf("none: %d %v", w, slots)
	}
	// every circle stays inside the panel
	for n := 1; n <= dropMax; n++ {
		w, h, slots := dropLayout(n, 300)
		for _, s := range slots {
			if s.X-s.R < dropPadX/2 || s.X+s.R > w-dropPadX/2 || s.Y+s.R > h {
				t.Fatalf("%d devices: %+v outside %d×%d", n, s, w, h)
			}
		}
	}
}

func TestDropHit(t *testing.T) {
	_, _, slots := dropLayout(3, 420)
	for i, s := range slots {
		if got := dropHit(slots, s.X, s.Y); got != i {
			t.Fatalf("centre of %d hits %d", i, got)
		}
		if got := dropHit(slots, s.X+s.R+dropHitSlop-1, s.Y); got != i {
			t.Fatalf("slop of %d hits %d", i, got)
		}
	}
	mid := (slots[0].X + slots[1].X) / 2 // between two circles
	if got := dropHit(slots, mid, slots[0].Y); got != -1 {
		t.Fatalf("between circles hits %d", got)
	}
	if got := dropHit(slots, slots[1].X, 8); got != -1 { // the title row
		t.Fatalf("title hits %d", got)
	}
	// at 150 % the scaled slots hit the same circles
	for i, s := range slots {
		d := dropScale(s, 144)
		if d.R != s.R*3/2 || dropHit(slots, d.X*96/144, d.Y*96/144) != i {
			t.Fatalf("scaled %d: %+v", i, d)
		}
	}
}

func TestDropLabels(t *testing.T) {
	for in, want := range map[string]string{"Pixel": "Pixel", "Desktop-7HK2": "Desktop-7H…", "Alex's Pixel 8 Pro": "Alex's…",
		"Supercalifragilistic phone": "Supercalif…", "  ": ""} {
		if got := shortDeviceName(in, 11); got != want {
			t.Errorf("shortDeviceName(%q) = %q, want %q", in, got, want)
		}
	}
	for kind, want := range map[string]string{"phone": "phone", "Laptop": "laptop", "desktop": "pc", "": "pc", "tablet": "tablet"} {
		if got := deviceIcon(kind); got != want {
			t.Errorf("deviceIcon(%q) = %q", kind, got)
		}
	}
	if deviceInitial(" alex") != "A" || deviceInitial("--") != "?" {
		t.Fatal("initials")
	}
	px := &IslandDevice{Name: "Pixel", Online: true}
	if dropTitle(nil, 2, "") != "Drop to send" || dropTitle(px, 2, "") != "Send to Pixel" || dropTitle(nil, 0, "") != "No devices to send to" ||
		dropTitle(px, 2, "Pixel") != "Sending to Pixel…" {
		t.Fatal("titles")
	}
	for _, c := range []struct {
		first       string
		files, devs int
		hover       *IslandDevice
		want        string
	}{{"report.pdf", 1, 2, nil, "report.pdf · pick a device"}, {"a.png", 3, 2, nil, "a.png + 2 more · pick a device"},
		{"", 3, 2, nil, "3 files · pick a device"}, {"", 0, 2, nil, "Pick a device below"},
		{"report.pdf", 1, 2, px, "Release to send report.pdf"}, {"", 0, 2, px, "Release to send"},
		{"x", 1, 2, &IslandDevice{Name: "Pixel"}, "Offline now: it may arrive later"},
		{"x", 1, 0, nil, "Pair a phone or PC with Orbithread to send it files"}} {
		if got := dropSubtitle(c.first, c.files, c.hover, c.devs); got != c.want {
			t.Errorf("subtitle %+v = %q", c, got)
		}
	}
	list := make([]IslandDevice, dropMax+3)
	list[dropMax].ID = "another"
	SetIslandDevices(list)
	defer SetIslandDevices(nil)
	if n := len(currentIslandDevices()); n != dropMax {
		t.Fatalf("%d drop targets", n)
	}
	all := allIslandDevices()
	if len(all) != len(list) || all[dropMax].ID != "another" {
		t.Fatalf("incomplete Shelf targets: %v", all)
	}
	all[dropMax].ID = "changed"
	if allIslandDevices()[dropMax].ID != "another" {
		t.Fatal("mutating the returned list changed another panel's snapshot")
	}
}

// The idle island: the agent's text, else the date and "Nothing playing".
func TestIslandIdleText(t *testing.T) {
	now := time.Date(2026, 11, 18, 9, 0, 0, 0, time.Local)
	if got := idleOrDate(IslandIdle{}, now); got.Title != "Wed 18 Nov" || got.Sub != "Nothing playing" {
		t.Fatalf("fallback %+v", got)
	}
	if got := idleOrDate(IslandIdle{Title: "Standup in 5 min\n", Sub: "Wed 18 Nov"}, now); got.Title != "Standup in 5 min" || got.Sub != "Wed 18 Nov" {
		t.Fatalf("agent's %+v", got)
	}
	SetIslandIdle(IslandIdle{Title: "Lunch at 12:00"})
	defer SetIslandIdle(IslandIdle{})
	if got := currentIslandIdle(now); got.Title != "Lunch at 12:00" || got.Sub != "Nothing playing" {
		t.Fatalf("current %+v", got)
	}
}
