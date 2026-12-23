// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package server

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
)

// A meeting's context with the real Claude Code (PROTOCOL 49.8), run by hand: ORBIT_MEET_CONTEXT=<a PDF that says when
// the Heron pilot starts> and `claude` signed in on the PATH. It costs a little of the user's Claude usage (Haiku).
func TestMeetContextRealClaude(t *testing.T) {
	pdf, err := os.ReadFile(os.Getenv("ORBIT_MEET_CONTEXT"))
	if err != nil {
		t.Skip("set ORBIT_MEET_CONTEXT to a PDF to run the real Claude Code")
	}
	exe, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("no claude on the PATH")
	}
	me := newMeetEnv(t, nil)
	meetPrepOn = true
	me.cfg.Update(func(c *config.Config) error { c.Voice.Claude.Model = "haiku"; return nil })
	var mu sync.Mutex
	results := 0
	claudeStart = func(o claudecode.Options) (claudeConv, error) {
		o.Exe = exe
		a, err := claudecode.Args(o)
		if err != nil {
			return nil, err
		}
		return startReal(exe, o.Dir, a, func(l claudecode.Line) {
			if l.Kind == claudecode.Tool {
				t.Log("tool:", l.Tool)
			} else if l.Kind == claudecode.Result {
				mu.Lock()
				results++
				mu.Unlock()
			}
		})
	}
	me.ctxCall(t, "PUT", "", "", []byte(`{"text":"The budget we ask for is 41,500 euros. Priya Raman decides."}`))
	me.ctxCall(t, "POST", "/file", "Heron plan.pdf", pdf)
	if err := me.v.meetStart(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 900; i++ {
		mu.Lock()
		n := results
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	r := me.v.meetNow()
	me.v.claude.mu.Lock()
	s := me.v.claude.meet
	me.v.claude.mu.Unlock()
	t0 := time.Now()
	res, err := s.conv.Ask(t.Context(), r.prompt(s, "", "What budget do we ask for, who decides, and when does the Heron pilot start?"), nil)
	t.Logf("%s: %q %v", time.Since(t0).Round(100*time.Millisecond), res.Text, err)
	if err != nil || !strings.Contains(res.Text, "41,500") || !strings.Contains(res.Text, "Priya") || !strings.Contains(res.Text, "9") {
		t.Fatal("not answered from the context")
	}
}
