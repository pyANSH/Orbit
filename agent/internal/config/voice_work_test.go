// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each kind follows the Processing device unless it has its own choice; "here" is this computer whatever the device.
func TestVoiceWorkEffective(t *testing.T) {
	w := VoiceWork{Device: "pcA", Meetings: WorkThis, Prompts: WorkAuto, PhoneMeetings: "lap1"}
	for kind, want := range map[string]string{WorkDictation: "pcA", WorkMeetings: WorkHere, WorkPrompts: WorkAuto, WorkJobs: "pcA",
		WorkPhoneMeetings: "lap1", "bogus": WorkHere} {
		if got := w.Effective(kind); got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
	if !w.Away() {
		t.Error("not away")
	}
	if (VoiceWork{}).Away() || (VoiceWork{Dictation: WorkThis}).Away() {
		t.Error("this computer counted as away")
	}
	if !(VoiceWork{Jobs: "pcA"}).Away() || !(VoiceWork{Device: WorkAuto}).Away() {
		t.Error("an override or Automatic not away")
	}
	var x VoiceWork
	if !x.Set(WorkJobs, "pcB") || !x.Set(WorkPhoneMeetings, WorkThis) || x.Set("bogus", "pcB") {
		t.Fatal("Set")
	}
	x.SetDevice(WorkThis)
	if x.Device != WorkHere || x.Effective(WorkJobs) != "pcB" || x.Effective(WorkPhoneMeetings) != WorkHere || x.Effective(WorkDictation) != WorkHere {
		t.Fatalf("%+v", x)
	}
}

func loadWork(t *testing.T, work string) (VoiceWork, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","voice":{"work":`+work+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	r, err := Read(path)
	if err != nil || r.Voice.Work.Device != s.Get().Voice.Work.Device {
		t.Fatalf("Read: %v %+v", err, r.Voice.Work)
	}
	return s.Get().Voice.Work, string(b)
}

// A config from before the Processing device: one choice for all three kinds becomes the Processing device; different
// choices stay as they were, and behave as before.
func TestVoiceWorkMigration(t *testing.T) {
	w, saved := loadWork(t, `{"dictation":"pcA","meetings":"pcA","prompts":"pcA","order":["pcA"]}`)
	if w.Device != "pcA" || w.Dictation != "" || w.Meetings != "" || w.Prompts != "" || w.Version != workVersion || len(w.Order) != 1 {
		t.Fatalf("equal: %+v", w)
	}
	if !strings.Contains(saved, `"device": "pcA"`) || !strings.Contains(saved, `"version": 1`) {
		t.Fatalf("not saved migrated: %s", saved)
	}
	// loaded again: nothing moves
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(saved), 0o600)
	if s, _, err := Load(path); err != nil || s.Get().Voice.Work.Device != "pcA" {
		t.Fatalf("again: %v", err)
	}

	w, _ = loadWork(t, `{"dictation":"auto","meetings":"auto","prompts":"auto"}`)
	if w.Device != WorkAuto || w.Effective(WorkMeetings) != WorkAuto || w.Effective(WorkJobs) != WorkAuto {
		t.Fatalf("auto: %+v", w)
	}

	w, _ = loadWork(t, `{"dictation":"pcA","meetings":"auto"}`)
	if w.Device != "" || w.Dictation != "pcA" || w.Meetings != WorkAuto || w.Prompts != "" {
		t.Fatalf("different: %+v", w)
	}
	for kind, want := range map[string]string{WorkDictation: "pcA", WorkMeetings: WorkAuto, WorkPrompts: WorkHere, WorkJobs: WorkHere,
		WorkPhoneMeetings: WorkAuto} { // a phone's recordings were read where meetings are
		if got := w.Effective(kind); got != want {
			t.Errorf("different, %s: %q, want %q", kind, got, want)
		}
	}

	w, _ = loadWork(t, `{"dictation":"pcA","meetings":"pcA"}`)
	if w.Device != "" || w.Dictation != "pcA" || w.Meetings != "pcA" || w.Effective(WorkPrompts) != WorkHere {
		t.Fatalf("two of three: %+v", w)
	}

	// a config with a version is never migrated: three equal choices stay overrides
	w, _ = loadWork(t, `{"version":1,"dictation":"pcA","meetings":"pcA","prompts":"pcA"}`)
	if w.Device != "" || w.Dictation != "pcA" || w.Effective(WorkJobs) != WorkHere {
		t.Fatalf("new config migrated: %+v", w)
	}
	w, _ = loadWork(t, `{"version":1,"device":"here","jobs":"`+strings.Repeat("x", 65)+`"}`)
	if w.Device != WorkHere || w.Jobs != WorkSame {
		t.Fatalf("not fixed: %+v", w)
	}
}

// Choices made now are never migrated: three equal choices are three overrides, after a restart too.
func TestVoiceWorkUpdateKeepsOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(func(c *Config) error {
		for _, k := range []string{WorkDictation, WorkMeetings, WorkPrompts} {
			c.Voice.Work.Set(k, "pcA")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s2, _, err := Load(path)
	if c := s2.Get(); err != nil || c.Voice.Work.Device != "" || c.Voice.Work.Effective(WorkJobs) != WorkHere || c.Voice.Work.Version != workVersion {
		t.Fatalf("%v %+v", err, c.Voice.Work)
	}
}
