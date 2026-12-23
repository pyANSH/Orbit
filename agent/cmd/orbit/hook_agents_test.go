// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Payloads as each agent's hook docs show them (docs/PROTOCOL.md 42.5 has the links); "" = ignored.
func TestAgentHookEvents(t *testing.T) {
	gem := `"session_id":"g1","transcript_path":"/home/me/.gemini/tmp/x/chats/s.json","cwd":"/home/me/site","timestamp":"2026-12-01T10:00:00Z"`
	cur := `"conversation_id":"c1","generation_id":"gen1","model":"claude-opus-4-7","cursor_version":"3.1.0","workspace_roots":["/project"],"user_email":null,"transcript_path":null`
	for _, c := range []struct {
		src, event, in, want string
	}{
		// Codex hooks (https://developers.openai.com/codex/hooks): Claude Code's field names
		{"codex", "", `{"session_id":"thr_123","transcript_path":"/workspace/.codex/rollout.jsonl","cwd":"/workspace","hook_event_name":"SessionStart","model":"gpt-5.5","source":"startup"}`,
			`{"event":"start","agent":"Codex","session":"thr_123","project":"/workspace","kind":"startup"}`},
		{"codex", "", `{"session_id":"thr_123","transcript_path":null,"cwd":"/workspace","hook_event_name":"UserPromptSubmit","model":"gpt-5.5","turn_id":"t1","prompt":"Make the\nlogin test pass"}`,
			`{"event":"prompt","agent":"Codex","session":"thr_123","project":"/workspace","text":"Make the login test pass"}`},
		{"codex", "", `{"session_id":"thr_123","transcript_path":null,"cwd":"/workspace","hook_event_name":"PermissionRequest","model":"gpt-5.5","permission_mode":"default","turn_id":"t1","tool_name":"Bash","tool_input":{"command":"cargo test","description":"Run the tests outside the sandbox"}}`,
			`{"event":"permission","agent":"Codex","session":"thr_123","project":"/workspace","tool":"Bash","summary":"cargo test","detail":"cargo test","note":"Run the tests outside the sandbox","complete":true}`},
		{"codex", "", `{"session_id":"thr_123","cwd":"/workspace","hook_event_name":"PermissionRequest","turn_id":"t1","tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: /workspace/src/a.rs\n@@\n-a\n+b\n*** End Patch"}}`,
			`{"event":"permission","agent":"Codex","session":"thr_123","project":"/workspace","tool":"apply_patch","summary":"src/a.rs","detail":"*** Begin Patch\n*** Update File: /workspace/src/a.rs\n@@\n-a\n+b\n*** End Patch"}`},
		{"codex", "", `{"session_id":"thr_123","cwd":"/workspace","hook_event_name":"PostToolUse","turn_id":"t1","tool_name":"Bash","tool_use_id":"call_1","tool_input":{"command":"cargo test --all"},"tool_response":"test result: ok. 12 passed"}`,
			`{"event":"tool_done","agent":"Codex","session":"thr_123","project":"/workspace","tool":"Bash","summary":"cargo test --all"}`},
		{"codex", "", `{"session_id":"thr_123","cwd":"/workspace","hook_event_name":"Stop","turn_id":"t1","stop_hook_active":false,"last_assistant_message":"Fixed the flaky login test."}`,
			`{"event":"stop","agent":"Codex","session":"thr_123","project":"/workspace","text":"Fixed the flaky login test."}`},
		{"codex", "", `{"session_id":"thr_123","transcript_path":"/workspace/.codex/rollout.jsonl","cwd":"/workspace","hook_event_name":"SessionEnd","reason":"other"}`,
			`{"event":"end","agent":"Codex","session":"thr_123","project":"/workspace"}`},

		// Gemini CLI (https://geminicli.com/docs/hooks/reference/)
		{"gemini", "", `{` + gem + `,"hook_event_name":"SessionStart","source":"startup"}`, `{"event":"start","agent":"Gemini CLI","session":"g1","project":"/home/me/site"}`},
		{"gemini", "", `{` + gem + `,"hook_event_name":"BeforeAgent","prompt":"Why is the header blank?"}`,
			`{"event":"prompt","agent":"Gemini CLI","session":"g1","project":"/home/me/site","text":"Why is the header blank?"}`},
		{"gemini", "", `{` + gem + `,"hook_event_name":"AfterTool","tool_name":"run_shell_command","tool_input":{"command":"npm test","description":"Run tests"},"tool_response":{"llmContent":"ok","returnDisplay":"ok"}}`,
			`{"event":"tool_done","agent":"Gemini CLI","session":"g1","project":"/home/me/site","tool":"run_shell_command","summary":"npm test"}`},
		{"gemini", "", `{` + gem + `,"hook_event_name":"AfterTool","tool_name":"write_file","tool_input":{"file_path":"/home/me/site/src/header.tsx","content":"secret stuff"}}`,
			`{"event":"tool_done","agent":"Gemini CLI","session":"g1","project":"/home/me/site","tool":"write_file","summary":"src/header.tsx"}`},
		{"gemini", "", `{` + gem + `,"hook_event_name":"AfterTool","tool_name":"mcp_github_create_issue","tool_input":{"title":"x","body":"private"}}`,
			`{"event":"tool_done","agent":"Gemini CLI","session":"g1","project":"/home/me/site","tool":"mcp_github_create_issue"}`},
		{"gemini", "", `{` + gem + `,"hook_event_name":"Notification","notification_type":"ToolPermission","message":"Tool Shell requires execution","details":{"type":"exec","title":"Confirm Shell Command","command":"rm -rf dist","rootCommand":"rm"}}`,
			`{"event":"needs","agent":"Gemini CLI","session":"g1","project":"/home/me/site","kind":"permission","text":"Run rm -rf dist"}`},
		{"gemini", "", `{` + gem + `,"hook_event_name":"Notification","notification_type":"ToolPermission","message":"Tool WriteFile requires execution","details":{"type":"info"}}`,
			`{"event":"needs","agent":"Gemini CLI","session":"g1","project":"/home/me/site","kind":"permission","text":"Tool WriteFile requires execution"}`},
		{"gemini", "", `{` + gem + `,"hook_event_name":"AfterAgent","prompt":"x","prompt_response":"The header was hidden by a CSS rule.","stop_hook_active":false}`,
			`{"event":"stop","agent":"Gemini CLI","session":"g1","project":"/home/me/site","text":"The header was hidden by a CSS rule."}`},
		{"gemini", "", `{` + gem + `,"hook_event_name":"SessionEnd","reason":"exit"}`, `{"event":"end","agent":"Gemini CLI","session":"g1","project":"/home/me/site"}`},
		{"gemini", "", `{` + gem + `,"hook_event_name":"BeforeModel","llm_request":{}}`, ``},

		// Cursor (https://cursor.com/docs/agent/hooks)
		{"cursor", "", `{` + cur + `,"hook_event_name":"sessionStart","session_id":"c1","is_background_agent":false,"composer_mode":"agent"}`,
			`{"event":"start","agent":"Cursor","session":"c1","project":"/project"}`},
		{"cursor", "", `{` + cur + `,"hook_event_name":"beforeSubmitPrompt","prompt":"Add a dark mode","attachments":[]}`,
			`{"event":"prompt","agent":"Cursor","session":"c1","project":"/project","text":"Add a dark mode"}`},
		{"cursor", "", `{` + cur + `,"hook_event_name":"postToolUse","tool_name":"Shell","tool_input":{"command":"npm test"},"tool_output":"{\"exitCode\":0,\"stdout\":\"All tests passed\"}","tool_use_id":"abc123","cwd":"/project","duration":5432}`,
			`{"event":"tool_done","agent":"Cursor","session":"c1","project":"/project","tool":"Shell","summary":"npm test"}`},
		{"cursor", "", `{` + cur + `,"hook_event_name":"stop","status":"aborted","loop_count":0}`, `{"event":"stop","agent":"Cursor","session":"c1","project":"/project","text":"Stopped"}`},
		{"cursor", "", `{` + cur + `,"hook_event_name":"stop","status":"completed","loop_count":0}`, `{"event":"stop","agent":"Cursor","session":"c1","project":"/project"}`},
		{"cursor", "", `{` + cur + `,"hook_event_name":"sessionEnd","session_id":"c1","reason":"completed","duration_ms":45000}`, `{"event":"end","agent":"Cursor","session":"c1","project":"/project"}`},
		{"cursor", "", `{` + cur + `,"hook_event_name":"afterAgentThought","text":"hmm"}`, ``},
		{"cursor", "", `{"hook_event_name":"stop","status":"completed"}`, ``}, // no conversation

		// GitHub Copilot CLI (https://docs.github.com/en/copilot/reference/hooks-reference): the event comes from the command
		{"copilot", "sessionStart", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp/app","source":"new"}`, `{"event":"start","agent":"Copilot CLI","session":"p1","project":"/tmp/app"}`},
		{"copilot", "userPromptSubmitted", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp/app","prompt":"Write a README"}`,
			`{"event":"prompt","agent":"Copilot CLI","session":"p1","project":"/tmp/app","text":"Write a README"}`},
		{"copilot", "postToolUse", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp","toolName":"bash","toolArgs":{"command":"ls"},"toolResult":{"resultType":"success","textResultForLlm":"a b"}}`,
			`{"event":"tool_done","agent":"Copilot CLI","session":"p1","project":"/tmp","tool":"bash","summary":"ls"}`},
		{"copilot", "postToolUse", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp","toolName":"edit","toolArgs":"{\"path\":\"/tmp/a.md\",\"old_str\":\"x\",\"new_str\":\"y\"}"}`,
			`{"event":"tool_done","agent":"Copilot CLI","session":"p1","project":"/tmp","tool":"edit","summary":"a.md"}`},
		{"copilot", "notification", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp","hook_event_name":"Notification","message":"Copilot wants to run: rm -rf build","title":"Permission needed","notification_type":"permission_prompt"}`,
			`{"event":"needs","agent":"Copilot CLI","session":"p1","project":"/tmp","kind":"permission","text":"Copilot wants to run: rm -rf build"}`},
		{"copilot", "notification", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp","hook_event_name":"Notification","message":"Shell completed","notification_type":"shell_completed"}`, ``},
		{"copilot", "agentStop", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp","transcriptPath":"/x","stopReason":"end_turn"}`, `{"event":"stop","agent":"Copilot CLI","session":"p1","project":"/tmp"}`},
		{"copilot", "errorOccurred", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp","error":{"message":"Rate limited","name":"Error"},"recoverable":false}`,
			`{"event":"stop","agent":"Copilot CLI","session":"p1","project":"/tmp","text":"Stopped: Rate limited"}`},
		{"copilot", "errorOccurred", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp","error":{"message":"retrying"},"recoverable":true}`, ``},
		{"copilot", "sessionEnd", `{"sessionId":"p1","timestamp":1704614400000,"cwd":"/tmp","reason":"user_exit"}`, `{"event":"end","agent":"Copilot CLI","session":"p1","project":"/tmp"}`},

		// opencode: what Orbit's plugin forwards (hook_opencode.go)
		{"opencode", "", `{"type":"session.created","sessionID":"ses_1","directory":"/w/api"}`, `{"event":"start","agent":"opencode","session":"ses_1","project":"/w/api"}`},
		{"opencode", "", `{"type":"chat.message","sessionID":"ses_1","directory":"/w/api","text":"add pagination"}`, `{"event":"prompt","agent":"opencode","session":"ses_1","project":"/w/api","text":"add pagination"}`},
		{"opencode", "", `{"type":"session.status","sessionID":"ses_1","directory":"/w/api","status":"busy"}`, `{"event":"working","agent":"opencode","session":"ses_1","project":"/w/api"}`},
		{"opencode", "", `{"type":"session.status","sessionID":"ses_1","directory":"/w/api","status":"idle"}`, ``},
		{"opencode", "", `{"type":"tool.execute.after","sessionID":"ses_1","directory":"/w/api","tool":"edit","args":{"filePath":"/w/api/src/list.ts"}}`,
			`{"event":"tool_done","agent":"opencode","session":"ses_1","project":"/w/api","tool":"edit","summary":"src/list.ts"}`},
		{"opencode", "", `{"type":"permission.asked","sessionID":"ses_1","directory":"/w/api","permission":"bash","patterns":["git push"]}`,
			`{"event":"needs","agent":"opencode","session":"ses_1","project":"/w/api","kind":"permission","text":"bash git push"}`},
		{"opencode", "", `{"type":"session.idle","sessionID":"ses_1","directory":"/w/api"}`, `{"event":"stop","agent":"opencode","session":"ses_1","project":"/w/api"}`},
		{"opencode", "", `{"type":"session.deleted","sessionID":"ses_1","directory":"/w/api"}`, `{"event":"end","agent":"opencode","session":"ses_1","project":"/w/api"}`},
	} {
		var ev hookPost
		var ok bool
		switch c.src {
		case "codex":
			ev, ok = codexHookEvent([]byte(c.in))
		case "gemini":
			ev, ok = geminiEvent([]byte(c.in))
		case "cursor":
			ev, ok = cursorEvent([]byte(c.in))
		case "copilot":
			ev, ok = copilotEvent(c.event, []byte(c.in))
		case "opencode":
			ev, ok = opencodeEvent([]byte(c.in))
		}
		got := ""
		if ok {
			b, _ := json.Marshal(ev)
			got = string(b)
		}
		if got != c.want {
			t.Errorf("%s %s %.90s\n got %s\nwant %s", c.src, c.event, c.in, got, c.want)
		}
	}
}

// A Codex permission request is answered with Claude Code's decision format (Codex reads the same).
func TestCodexPermissionDecision(t *testing.T) {
	for answer, want := range map[string]string{
		"Allow once":      `{"hookSpecificOutput":{"decision":{"behavior":"allow"},"hookEventName":"PermissionRequest"}}`,
		"Ask in terminal": ``,
	} {
		got := string(permissionDecision(agentMsg{State: "answered", Answer: answer}, nil))
		if got != want {
			t.Errorf("%s: %s", answer, got)
		}
	}
	if got := string(permissionDecision(agentMsg{State: "answered", Answer: "Deny"}, nil)); !strings.Contains(got, `"behavior":"deny"`) || strings.Contains(got, "updatedPermissions") {
		t.Errorf("deny: %s", got)
	}
}

func TestCursorOutput(t *testing.T) {
	if got := string(cursorOutput([]byte(`{"hook_event_name":"beforeSubmitPrompt","prompt":"x"}`))); got != `{"continue":true}` {
		t.Fatal(got)
	}
	if cursorOutput([]byte(`{"hook_event_name":"stop"}`)) != nil {
		t.Fatal("stop wants no answer")
	}
}

// Steps never carry a tool Orbit doesn't know (its input could be anything) or file contents.
func TestStepSummary(t *testing.T) {
	for _, c := range []struct{ src, tool, in, want string }{
		{"claude", "Write", `{"file_path":"/p/a.txt","content":"password=hunter2"}`, "a.txt"},
		{"claude", "Bash", `{"command":"make\nmake install"}`, "make ⏎ +1 more line"},
		{"claude", "mcp__db__query", `{"sql":"select * from users"}`, ""},
		{"gemini", "replace", `{"file_path":"/p/x.go","old_string":"a","new_string":"b"}`, "x.go"},
		{"gemini", "some_new_tool", `{"x":"y"}`, ""},
		{"opencode", "write", `{"filePath":"/p/n.md"}`, "n.md"},
		{"copilot", "view", `{"path":"/p/README.md"}`, "README.md"},
		{"cursor", "Shell", `{"command":"go test ./..."}`, "go test ./..."},
	} {
		if got := stepSummary(c.src, c.tool, json.RawMessage(c.in), "/p"); got != c.want {
			t.Errorf("%s %s: %q", c.src, c.tool, got)
		}
	}
}

// Install for each agent: merged next to the user's own hooks, nothing twice, uninstall gives the file back.
func TestHookInstallAgents(t *testing.T) {
	canon := func(s string) []byte {
		v, err := parseOrdered([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		writeJSONValue(&b, v, "")
		b.WriteByte('\n')
		return b.Bytes()
	}
	now := time.Date(2026, 12, 3, 22, 30, 0, 0, time.UTC)
	for _, c := range []struct {
		agent, before string
		has           []string // in the file after install
	}{
		{"codex", `{"hooks":{"PreToolUse":[{"matcher":"^Bash$","hooks":[{"type":"command","command":"./guard.sh","timeout":30}]}],"Stop":[{"hooks":[{"type":"command","command":"say done"}]}]}}`,
			[]string{`"command": "/opt/orbit hook codex"`, `"PermissionRequest": [`, `"timeout": 660`, `"command": "./guard.sh"`, `"command": "say done"`}},
		{"gemini", `{"general":{"vimMode":true},"hooks":{"BeforeTool":[{"matcher":"write_file","hooks":[{"name":"lint","type":"command","command":"lint.sh","timeout":5000}]}]}}`,
			[]string{`"vimMode": true`, `"matcher": "*"`, `"name": "orbit"`, `"command": "/opt/orbit hook gemini"`, `"AfterAgent": [`, `"timeout": 15000`, `"command": "lint.sh"`}},
		{"cursor", `{"version":1,"hooks":{"afterFileEdit":[{"command":"./format.sh"}],"stop":[{"command":"./audit.sh"}]}}`,
			[]string{`"version": 1`, `"command": "/opt/orbit hook cursor"`, `"beforeSubmitPrompt": [`, `"command": "./format.sh"`, `"command": "./audit.sh"`}},
		{"copilot", ``, []string{`"version": 1`, `"exec": "/opt/orbit"`, `"agentStop"`, `"timeoutSec": 30`}},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "hooks.json")
		var orig []byte
		if c.before != "" {
			orig = canon(c.before)
			if err := os.WriteFile(path, orig, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		tg := hookTargets[c.agent]
		cmd := hookCmd{line: "/opt/orbit hook " + c.agent, prog: "/opt/orbit", args: []string{"hook", c.agent}}
		if _, err := writeHookFile(path, tg, cmd, false, now); err != nil {
			t.Fatalf("%s: %v", c.agent, err)
		}
		b, _ := os.ReadFile(path)
		for _, want := range c.has {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s: no %s in\n%s", c.agent, want, b)
			}
		}
		v, _ := parseOrdered(b)
		hooks := v.(*jsonObj).vals["hooks"].(*jsonObj)
		for _, e := range tg.events {
			n := 0
			list, _ := hooks.vals[e.name].([]any)
			for _, x := range list {
				g := x.(*jsonObj)
				if tg.flat {
					if isOrbitHook(g) {
						n++
					}
					continue
				}
				for _, h := range g.vals["hooks"].([]any) {
					if isOrbitHook(h.(*jsonObj)) {
						n++
					}
				}
			}
			if n != 1 {
				t.Errorf("%s: Orbithread's %s hook %d times", c.agent, e.name, n)
			}
		}
		if st, _ := os.Stat(path); c.before != "" && st.Mode().Perm() != 0o644 {
			t.Errorf("%s: mode %v", c.agent, st.Mode())
		}
		if msg, _ := writeHookFile(path, tg, cmd, false, now.Add(time.Minute)); !strings.Contains(msg, "already") {
			t.Errorf("%s: written twice: %s", c.agent, msg)
		}
		if _, err := writeHookFile(path, tg, cmd, true, now.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(path)
		switch {
		case c.before == "" && !os.IsNotExist(err):
			t.Errorf("%s: Orbithread's own file stays: %s", c.agent, after)
		case c.before == "":
			if m, _ := filepath.Glob(path + ".orbit-backup-*"); len(m) == 0 {
				t.Errorf("%s: removed without a backup", c.agent)
			}
		case c.before != "" && !bytes.Equal(after, orig):
			t.Errorf("%s: uninstall left\n%s\nwant\n%s", c.agent, after, orig)
		}
	}
}

func TestHookInstallCLI(t *testing.T) {
	old := underWSL
	t.Cleanup(func() { underWSL = old })
	underWSL = func() string { return "" }
	dir := t.TempDir()
	var out bytes.Buffer
	if code := runHookInstall("install", []string{"gemini", "--exe", "/opt/orbit", "--remote", "mypc"}, &out); code != 0 || !strings.Contains(out.String(), `"command": "/opt/orbit hook gemini --remote mypc"`) {
		t.Fatalf("print: %d %s", code, out.String())
	}
	out.Reset()
	cp := filepath.Join(dir, "orbit.json")
	if code := runHookInstall("install", []string{"copilot", "--write", "--exe", "/opt/orbit", "--remote", "mypc", "--settings", cp}, &out); code != 0 {
		t.Fatalf("copilot: %d %s", code, out.String())
	}
	b, _ := os.ReadFile(cp)
	var f struct {
		Version int `json:"version"`
		Hooks   map[string][]struct {
			Exec string   `json:"exec"`
			Args []string `json:"args"`
		} `json:"hooks"`
	}
	if json.Unmarshal(b, &f) != nil || f.Version != 1 || strings.Join(f.Hooks["notification"][0].Args, " ") != "hook copilot --remote mypc notification" {
		t.Fatalf("copilot file: %s", b)
	}
	if code := runHookInstall("install", []string{"nope"}, &out); code != 2 {
		t.Fatal("an unknown agent was taken")
	}
	underWSL = func() string { return "linux" }
	if code := runHookInstall("install", []string{"cursor", "--write", "--exe", "/opt/orbit"}, &out); code != 2 {
		t.Fatal("wrote under WSL without --settings")
	}
	if msg := wslMessageFor("cursor", "linux", "install"); !strings.Contains(msg, `%USERPROFILE%\.cursor\hooks.json`) || !strings.Contains(msg, "wslpath -w ~/.cursor/hooks.json") {
		t.Fatal(msg)
	}
}

func TestOpencodePlugin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plugins", "orbit.js")
	c := hookCmd{prog: `C:\Program Files\Orbit\Orbit.exe`, args: []string{"hook", "opencode"}}
	now := time.Now()
	if msg, err := writeOpencodePlugin(path, c, false, now); err != nil || !strings.Contains(msg, "Added Orbithread's plugin") {
		t.Fatal(msg, err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), `const ORBIT = ["C:\\Program Files\\Orbit\\Orbit.exe","hook","opencode"]`) || !strings.Contains(string(b), opencodeMark) {
		t.Fatalf("plugin:\n%s", b)
	}
	if msg, _ := writeOpencodePlugin(path, c, false, now); !strings.Contains(msg, "already") {
		t.Fatal(msg)
	}
	other := filepath.Join(dir, "plugins", "mine.js")
	_ = os.WriteFile(other, []byte("export const Mine = async () => ({})\n"), 0o644)
	if _, err := writeOpencodePlugin(other, c, false, now); err == nil {
		t.Fatal("wrote over another plugin")
	}
	if _, err := writeOpencodePlugin(other, c, true, now); err == nil {
		t.Fatal("removed another plugin")
	}
	if _, err := writeOpencodePlugin(path, c, true, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("still there")
	}
	if m, _ := filepath.Glob(path + ".orbit-backup-*"); len(m) == 0 {
		t.Fatal("removed without a backup")
	}
}

// Orbit's entry is the one whose command starts with the program; commands that only mention it are someone else's.
func TestOrbitHookRecognised(t *testing.T) {
	for _, mine := range []string{"orbit hook", "orbit hook codex --remote pc", "  /usr/local/bin/orbit hook gemini", `"/mnt/c/Program Files/Orbit/Orbit.exe" hook`,
		`'/opt/my apps/orbit' hook cursor`, `C:\Orbit\Orbit.exe hook`, "ORBIT.EXE hook"} {
		if !orbitHookRe.MatchString(mine) {
			t.Errorf("%q not recognised", mine)
		}
	}
	for _, other := range []string{"echo orbit hook", "notify-send 'orbit hook'", "bash -c 'orbit hook'", "say orbit hook done", "myorbit hook",
		"/opt/orbital hook", "orbit-notify hook", "orbit hooks", "orbit mcp", `"orbit hook"`, "logger orbit hook >> /tmp/x"} {
		if orbitHookRe.MatchString(other) {
			t.Errorf("%q taken for Orbithread's", other)
		}
	}
	// install and uninstall leave such a look-alike alone
	src := []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo orbit hook done"}]}]}}`)
	got, _, err := mergeClaudeSettings(src, "/usr/bin/orbit hook", false)
	if err != nil || !strings.Contains(string(got), `"echo orbit hook done"`) || !strings.Contains(string(got), `"/usr/bin/orbit hook"`) {
		t.Fatalf("install: %v\n%s", err, got)
	}
	back, _, _ := mergeClaudeSettings(got, "", true)
	if !strings.Contains(string(back), `"echo orbit hook done"`) || strings.Contains(string(back), "/usr/bin/orbit") {
		t.Fatalf("uninstall:\n%s", back)
	}
}

// A file the agent saved after Orbit read it is not overwritten.
func TestUnchangedSince(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if unchangedSince(path, nil, false) != nil {
		t.Fatal("a file that still doesn't exist")
	}
	_ = os.WriteFile(path, []byte(`{"a":1}`), 0o600)
	if err := unchangedSince(path, nil, false); err == nil || !strings.Contains(err.Error(), "changed while Orbithread") {
		t.Fatalf("created meanwhile: %v", err)
	}
	if unchangedSince(path, []byte(`{"a":1}`), true) != nil {
		t.Fatal("unchanged")
	}
	if err := unchangedSince(path, []byte(`{"a":0}`), true); err == nil {
		t.Fatal("changed meanwhile")
	}
}

// Codex never gets "Allow for this session" (updatedPermissions fails closed there), even with suggestions.
func TestCodexNoSessionRules(t *testing.T) {
	ev, ok := codexHookEvent([]byte(`{"session_id":"s","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"ls"},
		"permission_suggestions":[{"type":"addRules","rules":[{"toolName":"Bash"}],"behavior":"allow"}]}`))
	if !ok || ev.Rules != nil {
		t.Fatalf("%+v", ev)
	}
}

// The agent's own plan (Claude Code's TodoWrite, Codex's update_plan) is the only progress Orbit shows.
func TestPlanProgress(t *testing.T) {
	for _, c := range []struct {
		tool, input string
		done, total int
	}{
		{"TodoWrite", `{"todos":[{"content":"a","status":"completed"},{"content":"b","status":"in_progress"},{"content":"c","status":"pending"}]}`, 1, 3},
		{"update_plan", `{"plan":[{"step":"a","status":"completed"},{"step":"b","status":"completed"}]}`, 2, 2},
		{"TodoWrite", `{"todos":[]}`, 0, 0},
		{"TodoWrite", `{"todos":[{"content":"a","status":"maybe"}]}`, 0, 0},
		{"TodoWrite", `not json`, 0, 0},
		{"Bash", `{"todos":[{"status":"completed"}]}`, 0, 0},
	} {
		if d, n := planProgress(c.tool, json.RawMessage(c.input)); d != c.done || n != c.total {
			t.Errorf("%s %s: %d/%d, want %d/%d", c.tool, c.input, d, n, c.done, c.total)
		}
	}
	// the hook sends it with tool_done of PostToolUse only
	ev, ok := claudeEvent(claudeHook{SessionID: "s1", Cwd: "/p/x", Event: "PostToolUse", ToolName: "TodoWrite", ToolInput: json.RawMessage(`{"todos":[{"content":"a","status":"completed"},{"content":"b","status":"pending"}]}`)})
	if !ok || ev.Event != "tool_done" || ev.Done != 1 || ev.Total != 2 {
		t.Fatalf("PostToolUse: %+v", ev)
	}
	ev, _ = claudeEvent(claudeHook{SessionID: "s1", Cwd: "/p/x", Event: "PostToolUseFailure", ToolName: "TodoWrite", ToolInput: json.RawMessage(`{"todos":[{"content":"a","status":"completed"}]}`)})
	if ev.Done != 0 || ev.Total != 0 {
		t.Fatalf("a failed write counted: %+v", ev)
	}
}
