// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"testing"
)

func TestRoutineMatches(t *testing.T) {
	off := false
	for _, c := range []struct {
		when, has, kind string
		imported        bool
		title           string
		want            bool
	}{
		{"test", "", "test", false, "Test session", true},
		{"test", "", "meeting", true, "Sprint review", false},
		{"meetings", "", "meeting", false, "Sprint review", true},
		{"meetings", "", "test", true, "Test", false},
		{"imported", "", "meeting", false, "Live call", false},
		{"imported", "", "test", true, "Screen recording", true},
		{"all", "", "test", false, "x", true},
		{"all", "Shop", "meeting", false, "Weekly shop sync", true},
		{"all", "shop", "meeting", false, "Weekly sync", false},
		{"bogus", "", "meeting", false, "x", false},
	} {
		r := MeetingRoutine{When: c.when, TitleHas: c.has, AutoHand: &off}
		if got := r.Matches(c.kind, c.imported, c.title); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
	if (MeetingRoutine{}).Auto() != true || (MeetingRoutine{AutoHand: &off}).Auto() {
		t.Fatal("autoHand defaults to true")
	}
}

func TestCleanRoutines(t *testing.T) {
	out, err := CleanRoutines([]MeetingRoutine{{Name: " Fix what testing found ", Project: ` C:\code\shop `, When: ""}})
	if err != nil {
		t.Fatal(err)
	}
	if r := out[0]; !ValidRoutineID(r.ID) || r.Name != "Fix what testing found" || r.Project != `C:\code\shop` || r.When != "all" {
		t.Fatalf("%+v", r)
	}
	for _, bad := range [][]MeetingRoutine{
		{{Name: "", Project: "/p"}},
		{{Name: "a", Project: ""}},
		{{Name: "a", Project: "/p", When: "sometimes"}},
		{{ID: "BAD ID", Name: "a", Project: "/p"}},
		{{ID: "a", Name: "a", Project: "/p"}, {ID: "a", Name: "b", Project: "/p"}},
		{{Name: "a", Project: "/p\n/q"}},
		{{Name: "a", Project: "/p", Instructions: strings.Repeat("x", MaxRoutineInstructs+1)}},
	} {
		if _, err := CleanRoutines(bad); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
	on := true
	a := []MeetingRoutine{{ID: "a", AutoHand: &on}}
	b := CloneRoutines(a)
	*b[0].AutoHand = false
	if !*a[0].AutoHand {
		t.Fatal("not a deep copy")
	}
}
