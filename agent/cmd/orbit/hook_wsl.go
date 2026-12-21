// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
)

// Orbit.exe started from WSL (the agent in WSL, Orbit on Windows) sees a Linux variable only when WSLENV names it.
// "Open in T3 Code" (PROTOCOL 42.6) needs the thread id and the WSL home (as a \\wsl.localhost\… path, "/p"), where
// T3 Code's environment id is; WSL_DISTRO_NAME tells Orbit it runs for WSL. Every command line Orbit writes that
// starts Orbit.exe from WSL adds them to the WSLENV already there (T3 Code sets one): never replaces it.

// wslEnvVars: what goes across.
const wslEnvVars = "T3CODE_THREAD_ID:HOME/p:WSL_DISTRO_NAME"

// wslEnvPrefix is put before the program in a hook's shell command: WSLENV as it was, then ours.
const wslEnvPrefix = `WSLENV="${WSLENV:+$WSLENV:}` + wslEnvVars + ":" + wslTalkVars + `" `

// wslTalkVars also go across for a hook: which run of Orbit's own it belongs to, and whether a person sits at the
// agent (hook_talk.go).
const wslTalkVars = claudecode.RunEnv + ":CLAUDE_CODE_ENTRYPOINT"

// wslMCPEnvValue is env.WSLENV of Orbit's MCP server in Claude Code's ~/.claude.json: Claude Code puts the WSLENV
// it has where "${WSLENV:-}" stands (an MCP server's env replaces the variable otherwise).
const wslMCPEnvValue = "${WSLENV:-}:" + wslEnvVars

// wslWindowsExe: prog is a Windows program as WSL mounts it ("/mnt/c/…/Orbit.exe").
func wslWindowsExe(prog string) bool {
	p := strings.ToLower(strings.Trim(strings.TrimSpace(prog), `"'`))
	return strings.HasPrefix(p, "/mnt/") && strings.HasSuffix(p, ".exe")
}

// withWSLEnv gives a hook's command line the WSLENV prefix when its program is a Windows program under WSL and it
// has none yet (an older Orbit wrote it).
func withWSLEnv(line string) string {
	t := strings.TrimSpace(line)
	if strings.HasPrefix(t, "WSLENV=") {
		return line
	}
	prog := t
	if strings.HasPrefix(t, `"`) {
		if i := strings.Index(t[1:], `"`); i >= 0 {
			prog = t[:i+2]
		}
	} else if i := strings.IndexAny(t, " \t"); i >= 0 {
		prog = t[:i]
	}
	if !wslWindowsExe(prog) {
		return line
	}
	return wslEnvPrefix + t
}

// claudeJSONFor is Claude Code's own file (~/.claude.json, its MCP servers) for its settings file
// (~/.claude/settings.json).
func claudeJSONFor(settings string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(settings)), ".claude.json")
}

// wslMCPEnv adds wslEnvVars to the env of Orbit's MCP server in Claude Code's file when that server starts
// Orbit.exe from WSL (command /mnt/…/Orbit.exe, args ["mcp", …]), in the user's servers and each project's. The
// file is copied next to it first; nothing else in it changes. "" = nothing to do.
func wslMCPEnv(path string, now time.Time) (string, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	old, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	next, n, err := mergeWSLMCPEnv(old)
	if err != nil {
		return "", fmt.Errorf("%s: %w (nothing was changed)", path, err)
	}
	if n == 0 {
		return "", nil
	}
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	backup := backupPath(path, now)
	if err := os.WriteFile(backup, old, 0o600); err != nil {
		return "", fmt.Errorf("can't back up %s: %w (nothing was changed)", path, err)
	}
	if err := unchangedSince(path, old, true); err != nil {
		_ = os.Remove(backup)
		return "", err
	}
	if err := config.WriteAtomic(path, next); err != nil {
		return "", err
	}
	_ = os.Chmod(path, mode)
	return "Orbithread's MCP server in " + path + " now gets T3 Code's thread from WSL (env WSLENV), for Open in T3 Code. " +
		"The previous file is kept as " + backup + ". Restart Claude Code to use it.", nil
}

// mergeWSLMCPEnv is wslMCPEnv on the file's content: the new content and how many servers changed.
func mergeWSLMCPEnv(src []byte) ([]byte, int, error) {
	v, err := parseOrdered(src)
	if err != nil {
		return nil, 0, fmt.Errorf("not valid JSON: %v", err)
	}
	root, ok := v.(*jsonObj)
	if !ok {
		return nil, 0, errors.New("not a JSON object")
	}
	n := 0
	fix := func(servers *jsonObj) {
		if servers == nil {
			return
		}
		for _, k := range servers.keys {
			srv, _ := servers.vals[k].(*jsonObj)
			if srv == nil {
				continue
			}
			cmd, _ := srv.vals["command"].(string)
			args, _ := srv.vals["args"].([]any)
			if !wslWindowsExe(cmd) || !orbitExeRe.MatchString(strings.TrimSpace(cmd)) || len(args) == 0 || args[0] != "mcp" {
				continue
			}
			env, _ := srv.vals["env"].(*jsonObj)
			if env == nil {
				env = &jsonObj{}
			}
			cur, _ := env.vals["WSLENV"].(string)
			if strings.Contains(cur, "T3CODE_THREAD_ID") {
				continue
			}
			if cur == "" {
				cur = wslMCPEnvValue
			} else {
				cur += ":" + wslEnvVars
			}
			env.set("WSLENV", cur)
			srv.set("env", env)
			n++
		}
	}
	m, _ := root.vals["mcpServers"].(*jsonObj)
	fix(m)
	if projects, _ := root.vals["projects"].(*jsonObj); projects != nil {
		for _, k := range projects.keys {
			if p, _ := projects.vals[k].(*jsonObj); p != nil {
				m, _ := p.vals["mcpServers"].(*jsonObj)
				fix(m)
			}
		}
	}
	if n == 0 {
		return src, 0, nil
	}
	var buf bytes.Buffer
	writeJSONValue(&buf, root, "")
	buf.WriteByte('\n')
	return buf.Bytes(), n, nil
}
