// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// "Open in T3 Code" (PROTOCOL 42.6): where the agent's chat is, so the user can go back to it from Orbit. The hook and
// Orbit mcp send only ids ({kind, env, thread}), never a link: Orbit builds the link itself from its own table of
// kinds (server/agentopen.go), so nothing an agent or a notification says can make the PC open another address.

// openRef is the "open" field of a hook event and of an agent message.
type openRef struct {
	Kind   string `json:"kind"`
	Env    string `json:"env,omitempty"`
	Thread string `json:"thread"`
}

// openIDRe: one id of an app's link. T3 Code's are UUIDs; a subagent's thread is "thread:subagent:<hex>".
var openIDRe = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,128}$`)

// openSources: how each app that can be opened again is recognised, first match wins. One row per app.
//
//	TODO(later): Cursor ("cursor") and VS Code ("vscode") rows go here, with the same row in the server's openKinds.
var openSources = []func(env func(string) string, read func(string) ([]byte, error)) *openRef{
	t3codeOpen,
}

// hookOpen is the app (and its chat) the agent runs in, nil when it isn't one Orbit can open.
func hookOpen(env func(string) string, read func(string) ([]byte, error)) *openRef {
	for _, f := range openSources {
		if o := f(env, read); o != nil {
			return o
		}
	}
	return nil
}

// t3codeOpen: T3 Code starts its agents with T3CODE_THREAD_ID; the environment (the T3 Code server the thread lives
// on) is in <T3 home>/userdata/environment-id, T3 home being $T3CODE_HOME, else ~/.t3. Orbit.exe started from WSL
// sees the WSL home only when WSLENV passes HOME (HOME/p), and the thread id only when it passes T3CODE_THREAD_ID.
func t3codeOpen(env func(string) string, read func(string) ([]byte, error)) *openRef {
	thread := strings.TrimSpace(env("T3CODE_THREAD_ID"))
	if !openIDRe.MatchString(thread) {
		return nil
	}
	for _, home := range t3Homes(env) {
		b, err := read(filepath.Join(home, "userdata", "environment-id"))
		if err != nil {
			continue
		}
		if id := strings.TrimSpace(string(b)); openIDRe.MatchString(id) {
			return &openRef{Kind: "t3code", Env: id, Thread: thread}
		}
	}
	return nil
}

// t3Homes: where T3 Code's folder may be, in order: $T3CODE_HOME, ~/.t3 ($HOME; from WSL with HOME/p, the WSL home),
// %USERPROFILE%\.t3 (Windows).
func t3Homes(env func(string) string) []string {
	var out []string
	if h := strings.TrimSpace(env("T3CODE_HOME")); h != "" {
		out = append(out, h)
	}
	for _, v := range []string{"HOME", "USERPROFILE"} {
		if h := strings.TrimSpace(env(v)); h != "" {
			out = append(out, filepath.Join(h, ".t3"))
		}
	}
	return out
}

// readSmall reads a small file (an id): at most 4 KB.
func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 4<<10))
}
