// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// homeFor points every agent's default file at a fresh temporary home.
func homeFor(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, k := range []string{"CODEX_HOME", "COPILOT_HOME", "XDG_CONFIG_HOME", "WSL_DISTRO_NAME"} {
		t.Setenv(k, "")
	}
	return home
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An older Orbit's Claude hooks (PostToolUse async) are brought up to date in place: the command already there is
// kept (here with --remote), the user's own hooks stay, and a second run changes nothing.
func TestUpgradeHookFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	const old = `{
  "model": "opus",
  "hooks": {
    "PostToolUse": [
      { "hooks": [ { "type": "command", "command": "/usr/bin/orbit hook --remote desk", "async": true, "timeout": 30 } ] },
      { "matcher": "Bash", "hooks": [ { "type": "command", "command": "/opt/mine/lint.sh" } ] }
    ]
  }
}
`
	writeFile(t, path, old)
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	msg, err := upgradeHookFile("claude", path, now)
	if err != nil || msg == "" {
		t.Fatalf("upgrade: %q %v", msg, err)
	}
	b, _ := os.ReadFile(path)
	var got struct {
		Model string
		Hooks map[string][]struct {
			Matcher string
			Hooks   []map[string]any
		}
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	if got.Model != "opus" {
		t.Error("another setting was lost")
	}
	var orbitPost map[string]any
	mine := false
	for _, g := range got.Hooks["PostToolUse"] {
		for _, h := range g.Hooks {
			switch h["command"] {
			case "/usr/bin/orbit hook --remote desk":
				orbitPost = h
			case "/opt/mine/lint.sh":
				mine = true
			}
		}
	}
	if orbitPost == nil || orbitPost["async"] != nil || orbitPost["timeout"] != float64(5) {
		t.Fatalf("Orbithread's PostToolUse not updated to synchronous with its command kept: %v\n%s", orbitPost, b)
	}
	if !mine {
		t.Fatalf("the user's own hook was touched:\n%s", b)
	}
	for _, ev := range []string{"SessionStart", "PermissionRequest", "Stop"} { // the events this Orbit installs
		want := "/usr/bin/orbit hook --remote desk"
		if ev == "Stop" { // Stop also waits for late answers (claudeEntry)
			want += " --wake"
		}
		if len(got.Hooks[ev]) == 0 || got.Hooks[ev][0].Hooks[0]["command"] != want {
			t.Errorf("%s: missing or another command: %v", ev, got.Hooks[ev])
		}
	}
	if backups, _ := filepath.Glob(filepath.Join(dir, "settings.json.*")); len(backups) != 1 {
		t.Errorf("no backup of the old file: %v", backups)
	}
	if msg, err := upgradeHookFile("claude", path, now.Add(time.Minute)); msg != "" || err != nil {
		t.Fatalf("second run changed something: %q %v", msg, err)
	}
}

// A file without Orbit's hooks, or no file, is never written by an upgrade.
func TestUpgradeHookFileLeavesOthersAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	const theirs = `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"/opt/other/notify-me","async":true}]}]}}`
	writeFile(t, path, theirs)
	if msg, err := upgradeHookFile("claude", path, time.Now()); msg != "" || err != nil {
		t.Fatalf("a file without Orbithread's hooks: %q %v", msg, err)
	}
	if b, _ := os.ReadFile(path); string(b) != theirs {
		t.Fatalf("changed:\n%s", b)
	}
	missing := filepath.Join(dir, "none.json")
	if msg, err := upgradeHookFile("claude", missing, time.Now()); msg != "" || err != nil {
		t.Fatalf("no file: %q %v", msg, err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an upgrade created a file")
	}
}

// Setup lists the agents installed here, and connects only the ones asked for.
func TestAgentHooksDetectAndConnect(t *testing.T) {
	home := homeFor(t)
	lookPath = func(name string) (string, error) {
		if name == "gemini" {
			return "/usr/bin/gemini", nil
		}
		return "", errors.New("not found")
	}
	setupWSL = func() string { return "" }
	setupExe = func() string { return "/usr/bin/orbit" }
	t.Cleanup(func() { lookPath, setupWSL, setupExe = defaultLookPath, underWSL, hookExe })
	writeFile(t, filepath.Join(home, ".claude", "settings.json"), `{"model":"opus"}`)
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	h := agentHooks()
	found := h.Detect()
	var ids []string
	for _, a := range found {
		ids = append(ids, a.ID)
		if a.Connected {
			t.Errorf("%s connected before anything was written", a.ID)
		}
	}
	if strings.Join(ids, ",") != "claude,codex,gemini" {
		t.Fatalf("found %v", ids)
	}
	res := h.Connect([]string{"claude"})
	if len(res) != 1 || !res[0].OK || res[0].Name != "Claude Code" {
		t.Fatalf("connect: %+v", res)
	}
	b, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if !strings.Contains(string(b), `"PostToolUse"`) || !strings.Contains(string(b), `"model": "opus"`) {
		t.Fatalf("settings after connect:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "hooks.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Codex was written without being asked")
	}
	for _, a := range h.Detect() {
		if a.Connected != (a.ID == "claude") {
			t.Errorf("%s connected = %v", a.ID, a.Connected)
		}
	}
}

// The hook reads the branch from the folder's .git (a worktree's .git file too) and never runs git.
func TestGitBranch(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "api")
	sub := filepath.Join(repo, "src", "db")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/feat/billing\n"), 0o644)
	if b := gitBranch(sub); b != "feat/billing" {
		t.Fatalf("branch: %q", b)
	}
	os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o644)
	if b := gitBranch(repo); b != "0123456" {
		t.Fatalf("detached: %q", b)
	}
	// a worktree: .git is a file naming the real folder
	wt := filepath.Join(dir, "wt")
	real := filepath.Join(repo, ".git", "worktrees", "wt")
	os.MkdirAll(wt, 0o755)
	os.MkdirAll(real, 0o755)
	os.WriteFile(filepath.Join(real, "HEAD"), []byte("ref: refs/heads/fix/login\n"), 0o644)
	os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+real+"\n"), 0o644)
	if b := gitBranch(wt); b != "fix/login" {
		t.Fatalf("worktree: %q", b)
	}
	if b := gitBranch(filepath.Join(dir, "nowhere")); b != "" {
		t.Fatalf("no repo: %q", b)
	}
	if hookApp(func(k string) string { return map[string]string{"CLAUDE_CODE_ENTRYPOINT": "t3-code"}[k] }) != "T3 Code" ||
		hookApp(func(k string) string { return map[string]string{"T3CODE_THREAD_ID": "abc"}[k] }) != "T3 Code" ||
		hookApp(func(string) string { return "" }) != "" {
		t.Fatal("app")
	}
}
