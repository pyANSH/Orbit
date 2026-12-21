// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// Setup offers the agents found here; POST connects only found, not yet connected ones, and nothing without it.
func TestSetupAgents(t *testing.T) {
	var asked [][]string
	hooks := &AgentHooks{
		Detect: func() []AgentHook {
			return []AgentHook{{ID: "claude", Name: "Claude Code"}, {ID: "codex", Name: "Codex", Connected: true}}
		},
		Connect: func(ids []string) []AgentHookResult {
			asked = append(asked, ids)
			var out []AgentHookResult
			for _, id := range ids {
				out = append(out, AgentHookResult{ID: id, OK: true, Message: "Added Orbithread's hooks"})
			}
			return out
		},
	}
	e := vaultEnv(t, func(o *Options) { o.AgentHooks = hooks })
	w := e.req("GET", "/api/setup/agents", local, testKey, "")
	var got struct{ Agents []AgentHook }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Agents) != 2 || got.Agents[0].ID != "claude" {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if len(asked) != 0 {
		t.Fatal("listing connected something")
	}
	for _, bad := range []string{`{"agents":[]}`, `{"agents":["codex"]}`, `{"agents":["cursor"]}`, `{"agents":["../x"]}`} {
		if w := e.req("POST", "/api/setup/agents", local, testKey, bad); w.Code != 400 {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	w = e.req("POST", "/api/setup/agents", local, testKey, `{"agents":["claude","codex","claude"]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("connect: %d %s", w.Code, w.Body)
	}
	if len(asked) != 1 || strings.Join(asked[0], ",") != "claude" {
		t.Fatalf("connected %v: only Claude Code (found, not connected yet), once", asked)
	}
	// without the hook code (the demo, tests): nothing offered
	e2 := vaultEnv(t, nil)
	if w := e2.req("GET", "/api/setup/agents", local, testKey, ""); !strings.Contains(w.Body.String(), `"agents":[]`) {
		t.Fatalf("no hooks: %s", w.Body)
	}
}
