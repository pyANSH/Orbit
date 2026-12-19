// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestHookOpen(t *testing.T) {
	home := t.TempDir()
	write := func(dir, s string) {
		p := filepath.Join(dir, ".t3", "userdata")
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "environment-id"), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(home, "c20fea20-b876-4f90-b855-57a29a8fafb1\n")
	envOf := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	base := map[string]string{"HOME": home, "T3CODE_THREAD_ID": "1a1116cc-4d54-40e0-8029-841303228076"}

	o := hookOpen(envOf(base), readSmall)
	if o == nil || o.Kind != "t3code" || o.Env != "c20fea20-b876-4f90-b855-57a29a8fafb1" || o.Thread != base["T3CODE_THREAD_ID"] {
		t.Fatalf("home: %+v", o)
	}
	b, _ := json.Marshal(o)
	if string(b) != `{"kind":"t3code","env":"c20fea20-b876-4f90-b855-57a29a8fafb1","thread":"1a1116cc-4d54-40e0-8029-841303228076"}` {
		t.Fatalf("json: %s", b)
	}
	// T3CODE_HOME first; a subagent's thread
	other := t.TempDir()
	write(other, "env-2")
	m := map[string]string{"HOME": home, "T3CODE_HOME": filepath.Join(other, ".t3"), "T3CODE_THREAD_ID": "thread:subagent:6875f496a943bbab"}
	if o := hookOpen(envOf(m), readSmall); o == nil || o.Env != "env-2" || o.Thread != "thread:subagent:6875f496a943bbab" {
		t.Fatalf("T3CODE_HOME: %+v", o)
	}
	// Windows: %USERPROFILE%\.t3 when HOME has none
	m = map[string]string{"HOME": t.TempDir(), "USERPROFILE": home, "T3CODE_THREAD_ID": "t1"}
	if o := hookOpen(envOf(m), readSmall); o == nil || o.Thread != "t1" {
		t.Fatalf("USERPROFILE: %+v", o)
	}
	// nothing: no thread, a bad thread, no environment file, a bad environment id
	for name, m := range map[string]map[string]string{
		"no thread":  {"HOME": home},
		"bad thread": {"HOME": home, "T3CODE_THREAD_ID": "../x"},
		"url thread": {"HOME": home, "T3CODE_THREAD_ID": "https://evil.example"},
		"no file":    {"HOME": t.TempDir(), "T3CODE_THREAD_ID": "t1"},
	} {
		if o := hookOpen(envOf(m), readSmall); o != nil {
			t.Errorf("%s: %+v", name, o)
		}
	}
	bad := t.TempDir()
	write(bad, "not an id/../x")
	if o := hookOpen(envOf(map[string]string{"HOME": bad, "T3CODE_THREAD_ID": "t1"}), readSmall); o != nil {
		t.Errorf("bad env id: %+v", o)
	}
}
