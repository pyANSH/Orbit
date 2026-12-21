// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"strings"
	"testing"
	"time"
)

// An agent hears once when the user leaves the PC and once when they come back, through its prompt and tool_done
// events (hookAnswer.Presence); nothing while nothing changes, and nothing on other events.
func TestAgentHookPresencePush(t *testing.T) {
	idle := time.Duration(0)
	cards := liveCards(t)
	e := vaultEnv(t, func(o *Options) { o.UserIdle = func() time.Duration { return idle } })
	h := hookEnv{e, connectAgent(t, e), cards}
	tool := `{"event":"tool_done","agent":"Claude Code","session":"p1","tool":"Bash","summary":"npm test"}`

	if a := h.hook(t, `{"event":"prompt","agent":"Claude Code","session":"p1","text":"fix it"}`); a.Presence != "" {
		t.Fatalf("at the desk from the start: told %q", a.Presence)
	}
	if a := h.hook(t, tool); a.Presence != "" {
		t.Fatalf("still at the desk: told %q", a.Presence)
	}
	idle = 5 * time.Minute
	if a := h.hook(t, `{"event":"working","agent":"Claude Code","session":"p1"}`); a.Presence != "" {
		t.Fatalf("working events don't tell: %q", a.Presence)
	}
	a := h.hook(t, tool)
	if !strings.HasPrefix(a.Presence, "Orbithread: the user stepped away from their PC at ") || !strings.Contains(a.Presence, "Group anything that can wait") {
		t.Fatalf("away: %q", a.Presence)
	}
	if a := h.hook(t, tool); a.Presence != "" {
		t.Fatalf("told twice: %q", a.Presence)
	}
	// another session hears it on its own
	if a := h.hook(t, `{"event":"tool_done","agent":"Codex","session":"p2","tool":"shell"}`); !strings.Contains(a.Presence, "stepped away") {
		t.Fatalf("second session: %q", a.Presence)
	}
	idle = 3 * time.Second
	if a := h.hook(t, tool); a.Presence != "Orbithread: the user is back at their PC. Questions show on its screen again." {
		t.Fatalf("back: %q", a.Presence)
	}
	if a := h.hook(t, tool); a.Presence != "" {
		t.Fatalf("back told twice: %q", a.Presence)
	}
}

// Orbit mcp asks after a tool ("working" with tell): the note rides on its answer, once; its background "working"
// events (no tell) never use it up.
func TestAgentMCPPresenceTell(t *testing.T) {
	idle := 5 * time.Minute
	cards := liveCards(t)
	e := vaultEnv(t, func(o *Options) { o.UserIdle = func() time.Duration { return idle } })
	h := hookEnv{e, connectAgent(t, e), cards}
	if a := h.hook(t, `{"event":"working","agent":"Codex","session":"mcp-1","source":"mcp","silent":true}`); a.Presence != "" {
		t.Fatalf("background event told: %q", a.Presence)
	}
	if a := h.hook(t, `{"event":"working","agent":"Codex","session":"mcp-1","source":"mcp","silent":true,"tell":true}`); !strings.Contains(a.Presence, "stepped away") {
		t.Fatalf("tell: %q", a.Presence)
	}
	if a := h.hook(t, `{"event":"working","agent":"Codex","session":"mcp-1","source":"mcp","silent":true,"tell":true}`); a.Presence != "" {
		t.Fatalf("told twice: %q", a.Presence)
	}
}
