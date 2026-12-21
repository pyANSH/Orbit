// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"orbit/internal/server"
)

// Agent hooks out of the box (docs/NOTES.md 5.1):
//   - First-run setup lists the agents found on this PC and connects the ones the user leaves checked, only after
//     they press "Yes, connect" (agentHooks().Connect, through POST /api/setup/agents). Same files, same merge and
//     same backup as `Orbit hook install <agent> --write`.
//   - At start, Orbit brings its own hooks that an older Orbit wrote up to date (upgradeHooks): only files that
//     already hold an Orbit hook, only Orbit's entries (isOrbitHook), with the command line already there kept.

// setupAgents are the agents first-run setup offers, in the order it lists them.
var setupAgents = []string{"claude", "codex", "cursor", "gemini", "opencode"}

var agentNames = map[string]string{"claude": "Claude Code", "codex": "Codex", "cursor": "Cursor", "gemini": "Gemini CLI", "opencode": "OpenCode"}

// agentBinaries are the programs that show an agent is installed when its settings folder isn't there yet.
var agentBinaries = map[string][]string{"claude": {"claude"}, "codex": {"codex"}, "cursor": {"cursor-agent", "cursor"},
	"gemini": {"gemini"}, "opencode": {"opencode"}}

// lookPath is exec.LookPath (tests replace it).
var lookPath = defaultLookPath

var defaultLookPath = exec.LookPath

// setupExe is hookExe (tests replace it: a test binary isn't named orbit).
var setupExe = hookExe

// setupWSL is underWSL (tests replace it): under WSL an agent has two homes, so setup offers none.
var setupWSL = underWSL

// agentFound: the agent's settings folder exists or its program is on PATH.
func agentFound(agent string) bool {
	dir := filepath.Dir(defaultHookFile(agent))
	if agent == "opencode" { // …/opencode/plugins/orbit.js: the opencode folder
		dir = filepath.Dir(dir)
	}
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		return true
	}
	for _, b := range agentBinaries[agent] {
		if _, err := lookPath(b); err == nil {
			return true
		}
	}
	return false
}

// agentConnected: the agent's file already holds Orbit's hooks (opencode: Orbit's plugin).
func agentConnected(agent string) bool {
	b, err := os.ReadFile(defaultHookFile(agent))
	if err != nil {
		return false
	}
	if agent == "opencode" {
		return bytes.Contains(b, []byte(opencodeMark))
	}
	_, ok := existingOrbitCmd(hookTargets[agent], b)
	return ok
}

// setupHookCmd is the hook command for an agent on this PC, as `Orbit hook install <agent>` writes it.
func setupHookCmd(agent string) hookCmd {
	prog := setupExe()
	c := hookCmd{line: hookCommand(prog), prog: prog, args: []string{"hook", agent}}
	if agent != "claude" {
		c.line += " " + agent
	}
	return c
}

// agentHooks is what the server's first-run setup uses (server.Options.AgentHooks).
func agentHooks() *server.AgentHooks {
	return &server.AgentHooks{
		Detect: func() []server.AgentHook {
			var out []server.AgentHook
			if setupWSL() != "" { // two homes: the user picks the file by hand (wslMessageFor)
				return nil
			}
			for _, a := range setupAgents {
				if agentFound(a) {
					out = append(out, server.AgentHook{ID: a, Name: agentNames[a], Connected: agentConnected(a)})
				}
			}
			return out
		},
		Connect: func(ids []string) []server.AgentHookResult {
			now := time.Now()
			var out []server.AgentHookResult
			for _, a := range ids {
				r := server.AgentHookResult{ID: a, Name: agentNames[a]}
				msg, err := connectAgent(a, now)
				r.OK, r.Message = err == nil, msg
				if err != nil {
					r.Message = err.Error()
				}
				log.Printf("agent hooks: %s: %s", a, r.Message)
				out = append(out, r)
			}
			return out
		},
	}
}

// connectAgent installs Orbit's hooks for one agent, as `Orbit hook install <agent> --write` does.
func connectAgent(agent string, now time.Time) (string, error) {
	if agentNames[agent] == "" {
		return "", errors.New("unknown agent")
	}
	path, c := defaultHookFile(agent), setupHookCmd(agent)
	if agent == "opencode" {
		return writeOpencodePlugin(path, c, false, now)
	}
	return writeHookFile(path, hookTargets[agent], c, false, now)
}

// existingOrbitCmd finds the command of the first Orbit hook in an agent's hook file: the line as written (with its
// --remote, its program path), or Copilot's program and arguments.
func existingOrbitCmd(t *hookTarget, src []byte) (hookCmd, bool) {
	if t == nil || len(bytes.TrimSpace(src)) == 0 {
		return hookCmd{}, false
	}
	v, err := parseOrdered(src)
	if err != nil {
		return hookCmd{}, false
	}
	root, _ := v.(*jsonObj)
	if root == nil {
		return hookCmd{}, false
	}
	hooks, _ := root.vals["hooks"].(*jsonObj)
	if hooks == nil {
		return hookCmd{}, false
	}
	var found hookCmd
	ok := false
	try := func(e any) {
		h, _ := e.(*jsonObj)
		if ok || h == nil || !isOrbitHook(h) {
			return
		}
		if exe, _ := h.vals["exec"].(string); exe != "" { // Copilot: exec + args, the event last
			args, _ := h.vals["args"].([]any)
			found.prog = exe
			for i, a := range args {
				if s, _ := a.(string); i < len(args)-1 {
					found.args = append(found.args, s)
				}
			}
			ok = true
			return
		}
		for _, k := range []string{"command", "bash", "powershell"} {
			if s, _ := h.vals[k].(string); orbitHookRe.MatchString(s) {
				for _, f := range claudeFlags { // Claude Code's SessionStart and Stop have more (claudeEntry)
					s = strings.TrimSuffix(s, f)
				}
				found.line, ok = withWSLEnv(s), true
				return
			}
		}
	}
	for _, ev := range hooks.keys {
		list, _ := hooks.vals[ev].([]any)
		for _, item := range list {
			if t.flat {
				try(item)
				continue
			}
			g, _ := item.(*jsonObj)
			if g == nil {
				continue
			}
			inner, _ := g.vals["hooks"].([]any)
			for _, h := range inner {
				try(h)
			}
		}
	}
	return found, ok
}

// upgradeHookFile brings the Orbit hooks in one agent's file up to the shape this Orbit writes (events, async,
// timeouts), keeping the command already there. "" = nothing to do; else what changed, for the log.
func upgradeHookFile(agent, path string, now time.Time) (string, error) {
	t := hookTargets[agent]
	old, err := os.ReadFile(path)
	if err != nil {
		return "", nil // not there: never created by an upgrade
	}
	c, ok := existingOrbitCmd(t, old)
	if !ok {
		return "", nil // Orbit's hooks were never installed here (or were taken out): left alone
	}
	if _, changed, err := mergeHooks(old, t, c, false); err != nil || !changed {
		return "", err
	}
	return writeHookFile(path, t, c, false, now)
}

// upgradeHooks runs upgradeHookFile for every agent whose file Orbit knows (opencode's plugin is left as it is).
func upgradeHooks(now time.Time) []string {
	var done []string
	if setupWSL() != "" {
		return nil
	}
	for _, a := range []string{"claude", "codex", "cursor", "gemini", "copilot"} {
		msg, err := upgradeHookFile(a, defaultHookFile(a), now)
		switch {
		case err != nil:
			log.Printf("agent hooks: couldn't update Orbithread's %s hooks: %v", a, err)
		case msg != "":
			log.Printf("agent hooks: updated Orbithread's %s hooks to this version: %s", a, msg)
			done = append(done, a)
		}
	}
	return done
}

// agentHooksIf is agentHooks when on (not the demo, not a dry run), else nil.
func agentHooksIf(on bool) *server.AgentHooks {
	if !on {
		return nil
	}
	return agentHooks()
}
