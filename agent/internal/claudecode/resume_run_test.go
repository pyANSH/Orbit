// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package claudecode

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const runSession = "0b6c2f3e-1a2b-4c3d-8e9f-0123456789ab"

// Continuing a session passes exactly these arguments: no permission mode, no flag that skips a question.
func TestResumeArgs(t *testing.T) {
	if a := resumeArgs(runSession); !slices.Equal(a, []string{"-p", "--resume", runSession}) {
		t.Fatalf("%q", a)
	}
	env := resumeEnv([]string{"A=1", "CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "WSLENV=X/p", RunEnv + "=old"}, "ab12", true)
	if !slices.Equal(env, []string{"A=1", RunEnv + "=ab12", "WSLENV=X/p:" + RunEnv}) {
		t.Fatalf("%q", env)
	}
}

func TestResumeRun(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "claude")
	os.WriteFile(exe, []byte("#!/bin/sh\nprintf '%s|' \"$@\" >args\nprintf '%s' \"$ORBIT_TALK_RUN\" >mark\ncat >prompt\ngrep -q hang prompt && sleep 60\ngrep -q fail prompt && { echo 'No conversation found'; exit 1; }\necho done\n"), 0o755)
	o := ResumeOptions{Exe: exe, Dir: dir, Session: runSession, Prompt: "--dangerous; $(x)\nline 2", Mark: "ab12"}
	r, err := Resume(o)
	if err != nil {
		t.Fatal(err)
	}
	if last, err := r.Wait(); err != nil || last != "done" {
		t.Fatalf("%q %v", last, err)
	}
	for f, want := range map[string]string{"args": "-p|--resume|" + runSession + "|", "mark": "ab12", "prompt": o.Prompt} {
		if b, _ := os.ReadFile(filepath.Join(dir, f)); string(b) != want {
			t.Errorf("%s: %q", f, b)
		}
	}
	o.Prompt = "fail"
	if r, err = Resume(o); err != nil {
		t.Fatal(err)
	}
	if last, err := r.Wait(); err == nil || last != "No conversation found" {
		t.Fatalf("%q %v", last, err)
	}
	o.Prompt = "hang"
	if r, err = Resume(o); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, r.Kill)
	start := time.Now()
	if _, err := r.Wait(); err == nil || time.Since(start) > 10*time.Second {
		t.Fatalf("killed: %v after %s", err, time.Since(start))
	}
	for _, bad := range []ResumeOptions{{Exe: exe, Dir: dir, Session: "--x", Prompt: "p"}, {Exe: exe, Dir: dir, Session: runSession, Prompt: " "},
		{Exe: exe, Dir: filepath.Join(dir, "gone"), Session: runSession, Prompt: "p"}, {Exe: exe, Dir: dir, Session: runSession, Prompt: "p", Mark: "a b"}} {
		if _, err := Resume(bad); err == nil {
			t.Errorf("started %+v", bad)
		}
	}
	if !strings.HasPrefix(wslResumeLine, "echo") {
		t.Error("no pid line")
	}
}
