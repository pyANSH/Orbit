// SPDX-License-Identifier: GPL-3.0-or-later

package main

// Live sessions through MCP (docs/PROTOCOL.md 42.4): each `Orbit mcp` is one agent session. It tells Orbit when it
// works and when it waits for the user's answer, so the Agent inbox's "Running now" lists agents that have no hooks
// too. Only once Orbit is connected (it never asks to connect for this), never shown on screen (silent), at most
// every 30 s for the same state, and nothing at all from an Orbit too old for it.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
)

const mcpTrackEvery = 30 * time.Second

type mcpTrack struct {
	mu    sync.Mutex
	id    string // this session, "mcp-<random>"
	state string // the last event told
	at    time.Time
	off   bool // Orbit doesn't know hook events (404): stop trying
}

// track tells Orbit this session's state ("working" or "needs") in the background.
func (s *mcpServer) track(event string) {
	if !s.trackDue(event, time.Now()) {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.trackPost(ctx, event)
	}()
}

// trackDue: should this event go out now (a new state, or the same one 30 s later); also starts the session.
func (s *mcpServer) trackDue(event string, now time.Time) bool {
	if s.orbit.loadToken() == "" {
		return false
	}
	t := &s.tracked
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.off || t.state == event && now.Sub(t.at) < mcpTrackEvery {
		return false
	}
	if t.id == "" {
		t.id = "mcp-" + config.RandomHex(6)
	}
	t.state, t.at = event, now
	return true
}

// withSession puts this session's id on a message for Orbit (POST /api/x/v1/agent/messages), so the message is
// listed with the session it came from; nothing before the session told Orbit about itself.
func (s *mcpServer) withSession(body map[string]any) {
	t := &s.tracked
	t.mu.Lock()
	id := t.id
	t.mu.Unlock()
	if id != "" {
		body["session"] = id
	}
}

// trackEnd says the session ended (stdin closed); only if it ever said it started.
func (s *mcpServer) trackEnd() {
	t := &s.tracked
	t.mu.Lock()
	started := t.id != "" && !t.off
	t.mu.Unlock()
	if !started {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s.trackPost(ctx, "end")
}

func (s *mcpServer) trackPost(ctx context.Context, event string) {
	t := &s.tracked
	t.mu.Lock()
	id := t.id
	t.mu.Unlock()
	cwd, _ := os.Getwd()
	body := hookPost{Event: event, Agent: s.title(""), Session: id, Project: cwd, Source: "mcp", Silent: true,
		Open: hookOpen(os.Getenv, readSmall)}
	if s.orbit.remote == nil { // a pid means nothing on another machine
		body.PID = os.Getppid()
	}
	tok := s.orbit.loadToken()
	if tok == "" {
		return
	}
	st, _, err := s.orbit.do(ctx, http.MethodPost, "/api/x/v1/agent/hook", tok, body)
	if err == nil && st == http.StatusNotFound {
		t.mu.Lock()
		t.off = true
		t.mu.Unlock()
	}
}

// mcpTellWait bounds the presence check after a tool: a tool's answer is never held up long for it.
const mcpTellWait = 1500 * time.Millisecond

// mcpClaudeHooked: Claude Code with Orbit's hooks hears presence from its PostToolUse hook already (tests replace it).
var mcpClaudeHooked = func() bool { return agentConnected("claude") }

// presenceNote asks Orbit, after a tool ran, whether the user left the PC or came back since this session was last
// told, and returns the note for the agent ("" = nothing new). This is presence push for agents whose hooks can't
// put text in the agent's context (docs/NOTES.md 6): it rides on Orbit's own tool answers. Claude Code with Orbit's
// hooks is told by its hook instead (never twice); nothing before Orbit is connected or on another machine.
func (s *mcpServer) presenceNote(ctx context.Context) string {
	if s.orbit.remote != nil || s.orbit.loadToken() == "" {
		return ""
	}
	s.mu.Lock()
	client := s.client
	s.mu.Unlock()
	if strings.Contains(strings.ToLower(client), "claude") && mcpClaudeHooked() {
		return ""
	}
	t := &s.tracked
	t.mu.Lock()
	if t.off {
		t.mu.Unlock()
		return ""
	}
	if t.id == "" {
		t.id = "mcp-" + config.RandomHex(6)
	}
	id := t.id
	t.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, mcpTellWait)
	defer cancel()
	cwd, _ := os.Getwd()
	body := hookPost{Event: "working", Agent: s.title(""), Session: id, Project: cwd, Source: "mcp", Silent: true, Tell: true,
		Open: hookOpen(os.Getenv, readSmall)}
	st, b, err := s.orbit.do(ctx, http.MethodPost, "/api/x/v1/agent/hook", s.orbit.loadToken(), body)
	if err != nil || st != http.StatusOK {
		return ""
	}
	var a hookAnswer
	if json.Unmarshal(b, &a) != nil {
		return ""
	}
	return a.Presence
}
