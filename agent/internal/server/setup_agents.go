// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"slices"
)

// First-run setup's AI agents (docs/NOTES.md 5.1): the agents found on this PC, and connecting their hooks once the
// user says yes. The work is the `Orbit hook install` code in package main, given here as Options.AgentHooks; nil
// (tests, the demo) = no agents to offer.

// AgentHook is one agent setup can connect.
type AgentHook struct {
	ID        string `json:"id"`        // claude | codex | cursor | gemini | opencode
	Name      string `json:"name"`      // "Claude Code"
	Connected bool   `json:"connected"` // Orbit's hooks are in its file already
}

// AgentHookResult is what connecting one agent did.
type AgentHookResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Message string `json:"message"` // the file changed and where its old copy is kept, or why nothing was changed
}

// AgentHooks finds agents and connects them (cmd/orbit/hook_setup.go).
type AgentHooks struct {
	Detect  func() []AgentHook
	Connect func(ids []string) []AgentHookResult
}

func (s *Server) agentHooksFound() []AgentHook {
	if s.opt.AgentHooks == nil || s.opt.AgentHooks.Detect == nil {
		return []AgentHook{}
	}
	return append([]AgentHook{}, s.opt.AgentHooks.Detect()...)
}

// getSetupAgents: GET /api/setup/agents → {agents: [AgentHook]} (only the ones installed here).
func (s *Server) getSetupAgents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"agents": s.agentHooksFound()})
}

// postSetupAgents: POST /api/setup/agents {agents: [id]} → {results: [AgentHookResult]}. Only agents found here and
// not connected yet; each one's file is written only by this request, the user's "Yes, connect".
func (s *Server) postSetupAgents(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Agents []string `json:"agents"`
	}
	if !decode(w, r, &in) {
		return
	}
	if s.opt.AgentHooks == nil || s.opt.AgentHooks.Connect == nil {
		writeErr(w, http.StatusNotFound, "connecting agents isn't available here")
		return
	}
	found := s.agentHooksFound()
	var ids []string
	for _, id := range in.Agents {
		ok := slices.ContainsFunc(found, func(a AgentHook) bool { return a.ID == id && !a.Connected })
		if ok && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		writeErr(w, http.StatusBadRequest, "no agent to connect: pick one that Orbithread found and that isn't connected yet")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": s.opt.AgentHooks.Connect(ids)})
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/setup/agents", s.localOnly(s.getSetupAgents))
		s.mux.Handle("POST /api/setup/agents", s.localOnly(s.postSetupAgents))
	})
}
