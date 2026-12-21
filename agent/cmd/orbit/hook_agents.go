// SPDX-License-Identifier: GPL-3.0-or-later

package main

// The other coding agents `Orbit hook <agent>` understands (docs/PROTOCOL.md 42.5). Each reads the agent's own hook
// event (stdin) and maps it to Orbit's events, like claudeEvent. Only Codex's PermissionRequest can be answered from
// Orbit (it fires exactly when Codex would ask, and its decision format is Claude Code's); the others give status
// only, because their hooks either can't decide or fire for every tool call rather than when the agent would ask:
//   - Codex hooks (https://developers.openai.com/codex/hooks): Claude Code's format and field names.
//   - Gemini CLI (https://geminicli.com/docs/hooks/reference/): snake_case, its own event names.
//   - Cursor (https://cursor.com/docs/agent/hooks, now docs.grok.com/build/agents-window/hooks): conversation_id.
//   - GitHub Copilot CLI (https://docs.github.com/en/copilot/reference/hooks-reference): camelCase events carry
//     no event name, so the command names it (`Orbit hook copilot agentStop`).
//   - opencode (https://opencode.ai/v1/docs/plugins/): Orbit's plugin forwards a few events as its own small JSON.

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"

	"orbit/internal/platform"
)

// hookAgents: the agents `Orbit hook <agent>` reads, and the name Orbit gives them (muting goes by it).
var hookAgents = map[string]string{
	"claude":   "Claude Code",
	"codex":    "Codex",
	"gemini":   "Gemini CLI",
	"cursor":   "Cursor",
	"copilot":  "Copilot CLI",
	"opencode": "opencode",
}

// hookFields reads a hook's JSON object; nil when it isn't one.
func hookFields(b []byte) map[string]json.RawMessage {
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	return raw
}

// field is the first of keys that is text ("" when none is).
func field(raw map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		var s string
		if v, ok := raw[k]; ok && json.Unmarshal(v, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

// boolField is raw[k] when it is true or false.
func boolField(raw map[string]json.RawMessage, k string) bool {
	var b bool
	_ = json.Unmarshal(raw[k], &b)
	return b
}

// objectField is the first of keys holding an object, or a string that holds one (Cursor's MCP input, Copilot's
// toolArgs are sometimes JSON in a string).
func objectField(raw map[string]json.RawMessage, keys ...string) json.RawMessage {
	for _, k := range keys {
		v := raw[k]
		if len(v) == 0 {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			if t := strings.TrimSpace(s); strings.HasPrefix(t, "{") && json.Valid([]byte(t)) {
				return json.RawMessage(t)
			}
			continue
		}
		return v
	}
	return nil
}

// stepTools maps another agent's tool names to the Claude Code tool summarizeTool knows (same input after aliasInput).
var stepTools = map[string]map[string]string{
	"gemini": {"run_shell_command": "Bash", "read_file": "Read", "read_many_files": "Read", "write_file": "Write", "replace": "Edit",
		"glob": "Glob", "search_file_content": "Grep", "grep_search": "Grep", "google_web_search": "WebSearch", "web_fetch": "WebFetch", "list_directory": "Read"},
	"cursor": {"Shell": "Bash", "Read": "Read", "Write": "Write", "Edit": "Edit", "Delete": "Read", "Grep": "Grep", "Glob": "Glob", "Task": "Task"},
	"copilot": {"bash": "Bash", "powershell": "Bash", "view": "Read", "create": "Write", "edit": "Edit", "str_replace_editor": "Edit", "apply_patch": "apply_patch",
		"grep": "Grep", "rg": "Grep", "glob": "Glob", "web_fetch": "WebFetch", "web_search": "WebSearch", "task": "Task"},
	"opencode": {"bash": "Bash", "read": "Read", "write": "Write", "edit": "Edit", "patch": "Edit", "multiedit": "Edit", "list": "Read", "glob": "Glob",
		"grep": "Grep", "webfetch": "WebFetch", "websearch": "WebSearch", "task": "Task"},
}

// aliasInput gives another agent's tool input the key names summarizeTool reads (file_path, old_string…); keys
// already there win.
func aliasInput(input json.RawMessage) json.RawMessage {
	var in map[string]any
	if json.Unmarshal(input, &in) != nil || in == nil {
		return input
	}
	for want, alts := range map[string][]string{
		"file_path":  {"filePath", "absolute_path", "path", "target_file", "dir_path"},
		"old_string": {"oldString"},
		"new_string": {"newString"},
		"command":    {"cmd"},
		"pattern":    {"query", "glob"},
	} {
		if _, ok := in[want]; ok {
			continue
		}
		for _, a := range alts {
			if v, ok := in[a]; ok {
				in[want] = v
				break
			}
		}
	}
	b, _ := json.Marshal(in)
	return b
}

// stepSummary is the one line a session step shows for a tool that ran: the command's first line, the file, the
// pattern or the address. Nothing for a tool Orbit doesn't know (its input could be anything), never its output.
func stepSummary(src, tool string, input json.RawMessage, cwd string) string {
	name := tool
	if src != "claude" && src != "codex" {
		name = stepTools[src][tool]
		if name == "" {
			return ""
		}
		input = aliasInput(input)
	}
	switch name {
	case "Bash", "PowerShell", "Read", "Edit", "MultiEdit", "Write", "NotebookEdit", "WebFetch", "WebSearch", "Glob", "Grep", "Task", "Agent", "apply_patch":
	default:
		return ""
	}
	return summarizeTool(name, input, cwd).Summary
}

// planProgress is how far the agent's own plan is, from the tool that wrote it: Claude Code's TodoWrite
// ({"todos":[{"content","status","activeForm"}]}) and Codex's update_plan ({"plan":[{"step","status"}]}), status
// pending, in_progress or completed. done is the completed items, total all of them; 0, 0 for any other tool and
// for a plan that isn't one (no items, an item without a known status), so Orbit keeps what it had.
func planProgress(tool string, input json.RawMessage) (done, total int) {
	key := map[string]string{"TodoWrite": "todos", "update_plan": "plan"}[tool]
	if key == "" {
		return 0, 0
	}
	var in map[string]json.RawMessage
	var items []struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(input, &in) != nil || json.Unmarshal(in[key], &items) != nil || len(items) == 0 {
		return 0, 0
	}
	for _, it := range items {
		switch it.Status {
		case "completed":
			done++
		case "pending", "in_progress":
		default:
			return 0, 0
		}
	}
	return done, len(items)
}

// promptText: what the user asked, for the session's steps (one line, cut short).
func promptText(s string) string {
	return platform.CleanDisplay(strings.Join(strings.Fields(s), " "), 120)
}

// codexHookEvent maps a Codex hook event (https://developers.openai.com/codex/hooks: Claude Code's field names; no
// Notification) to Orbit's.
func codexHookEvent(b []byte) (hookPost, bool) {
	h, err := parseClaudeHook(b)
	if err != nil {
		log.Printf("not a Codex hook event: %v", err)
		return hookPost{}, false
	}
	h.Suggestions = nil // Codex documents no "allow for this session": updatedPermissions fails closed there
	ev, ok := claudeEvent(h)
	ev.Agent, ev.Rules = hookAgents["codex"], nil
	ev.content, ev.StopActive = nil, false // changes and output are Claude Code's only (PROTOCOL 62)
	if ev.Event == "tool_done" {
		ev.Summary = stepSummary("codex", h.ToolName, h.ToolInput, h.Cwd)
	}
	return ev, ok
}

// geminiEvent maps a Gemini CLI hook event (https://geminicli.com/docs/hooks/reference/). Status only: BeforeTool
// could deny but fires for every tool call, and the ToolPermission notification can't answer.
func geminiEvent(b []byte) (hookPost, bool) {
	raw := hookFields(b)
	if raw == nil {
		return hookPost{}, false
	}
	cwd := cmpOr(field(raw, "cwd"), cmpOr(os.Getenv("GEMINI_CWD"), os.Getenv("GEMINI_PROJECT_DIR")))
	ev := hookPost{Agent: hookAgents["gemini"], Session: cmpOr(field(raw, "session_id"), os.Getenv("GEMINI_SESSION_ID")), Project: cwd}
	if strings.TrimSpace(ev.Session) == "" {
		return ev, false
	}
	switch field(raw, "hook_event_name") {
	case "SessionStart":
		ev.Event = "start"
	case "BeforeAgent":
		ev.Event, ev.Text = "prompt", promptText(field(raw, "prompt"))
	case "BeforeTool":
		ev.Event = "working"
	case "AfterTool":
		tool := field(raw, "tool_name")
		ev.Event, ev.Tool, ev.Summary = "tool_done", toolLabel(tool), stepSummary("gemini", tool, objectField(raw, "tool_input"), cwd)
		ev.hookName = "gemini:AfterTool"
	case "Notification":
		if field(raw, "notification_type") != "ToolPermission" {
			return ev, false
		}
		ev.Event, ev.Kind, ev.Text = "needs", "permission", geminiPermissionText(raw)
	case "AfterAgent":
		ev.Event, ev.Text = "stop", hookText(field(raw, "prompt_response"))
		if boolField(raw, "stop_hook_active") {
			ev.Event, ev.Text = "working", ""
		}
	case "SessionEnd":
		ev.Event = "end"
	default:
		return ev, false
	}
	return ev, true
}

// geminiPermissionText: what Gemini CLI waits to be allowed (its confirmation's details), one line.
func geminiPermissionText(raw map[string]json.RawMessage) string {
	d := hookFields(objectField(raw, "details"))
	verb, what := "", ""
	switch field(d, "type") {
	case "exec":
		verb, what = "Run ", firstCmdLine(cmpOr(field(d, "command"), field(d, "rootCommand")))
	case "edit":
		verb, what = "Edit ", cmpOr(field(d, "fileName"), filepath.Base(field(d, "filePath")))
	case "mcp":
		verb, what = "Use ", field(d, "toolDisplayName")
		if field(d, "serverName") != "" && field(d, "toolName") != "" {
			what = field(d, "serverName") + "/" + field(d, "toolName")
		}
	}
	line := verb + what
	if strings.TrimSpace(what) == "" || what == "." {
		line = field(raw, "message")
	}
	return platform.CleanDisplay(cmpOr(line, "Gemini CLI asks for permission"), 200)
}

// firstCmdLine: a command's first line, marked when there are more.
func firstCmdLine(s string) string {
	l, _ := oneLine(s, 80)
	return l
}

// cursorEvent maps a Cursor hook event (https://cursor.com/docs/agent/hooks, hooks.json version 1; also Claude Code
// hooks Cursor runs from ~/.claude/settings.json, with Claude's event names). Status only: Cursor has no hook for
// "about to ask the user", and its permission hooks fire for every command.
func cursorEvent(b []byte) (hookPost, bool) {
	raw := hookFields(b)
	if raw == nil {
		return hookPost{}, false
	}
	cwd := field(raw, "cwd")
	if cwd == "" {
		var roots []string
		_ = json.Unmarshal(raw["workspace_roots"], &roots)
		if len(roots) > 0 {
			cwd = roots[0]
		}
	}
	cwd = cmpOr(cwd, os.Getenv("CURSOR_PROJECT_DIR"))
	ev := hookPost{Agent: hookAgents["cursor"], Session: field(raw, "conversation_id", "session_id", "sessionId"), Project: cwd}
	if strings.TrimSpace(ev.Session) == "" {
		return ev, false
	}
	switch strings.ToLower(field(raw, "hook_event_name", "hookEventName")) {
	case "sessionstart":
		ev.Event = "start"
	case "beforesubmitprompt", "userpromptsubmit":
		ev.Event, ev.Text = "prompt", promptText(field(raw, "prompt"))
	case "posttooluse", "posttoolusefailure", "aftershellexecution", "aftermcpexecution":
		tool := field(raw, "tool_name")
		if tool == "" && raw["command"] != nil {
			tool = "Shell"
		}
		in := objectField(raw, "tool_input")
		if tool == "Shell" && in == nil {
			in, _ = json.Marshal(map[string]string{"command": field(raw, "command")})
		}
		ev.Event, ev.Tool, ev.Summary = "tool_done", toolLabel(tool), stepSummary("cursor", tool, in, cwd)
		if e := strings.ToLower(field(raw, "hook_event_name", "hookEventName")); e == "posttooluse" || e == "posttoolusefailure" {
			ev.hookName = "cursor:postToolUse" // its additional_context reaches the agent after the tool result
		}
	case "stop":
		ev.Event = "stop"
		switch field(raw, "status") {
		case "aborted":
			ev.Text = "Stopped"
		case "error":
			ev.Text = "Stopped: an error"
		}
	case "sessionend":
		ev.Event = "end"
	default:
		return ev, false
	}
	return ev, true
}

// cursorOutput is what a Cursor hook prints: beforeSubmitPrompt wants an answer (let the prompt through).
func cursorOutput(b []byte) []byte {
	if strings.EqualFold(field(hookFields(b), "hook_event_name"), "beforeSubmitPrompt") {
		return []byte(`{"continue":true}`)
	}
	return nil
}

// cursorNativeHooks: Orbit's own hooks are in Cursor's ~/.cursor/hooks.json, so Claude Code hooks Cursor runs as
// well (third-party hooks, on by default) would tell Orbit everything twice.
var cursorNativeHooks = func() bool {
	b, err := os.ReadFile(defaultHookFile("cursor"))
	if err != nil {
		return false
	}
	var f struct {
		Hooks map[string][]struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if json.Unmarshal(b, &f) != nil {
		return false
	}
	for _, list := range f.Hooks {
		for _, h := range list {
			if orbitHookRe.MatchString(h.Command) {
				return true
			}
		}
	}
	return false
}

// copilotEvent maps a GitHub Copilot CLI hook event (https://docs.github.com/en/copilot/reference/hooks-reference,
// camelCase events: the event name comes from the command line). Status only: its permissionRequest hook runs
// before Copilot's own rules and session approvals, so Orbit would ask about calls you already allowed.
func copilotEvent(event string, b []byte) (hookPost, bool) {
	raw := hookFields(b)
	if raw == nil {
		return hookPost{}, false
	}
	cwd := field(raw, "cwd")
	ev := hookPost{Agent: hookAgents["copilot"], Session: field(raw, "sessionId", "session_id"), Project: cwd}
	if strings.TrimSpace(ev.Session) == "" {
		return ev, false
	}
	switch strings.ToLower(cmpOr(event, field(raw, "hook_event_name"))) {
	case "sessionstart":
		ev.Event = "start"
	case "userpromptsubmitted", "userpromptsubmit":
		ev.Event, ev.Text = "prompt", promptText(field(raw, "prompt"))
	case "posttooluse", "posttoolusefailure":
		tool := field(raw, "toolName", "tool_name")
		ev.Event, ev.Tool, ev.Summary = "tool_done", toolLabel(tool), stepSummary("copilot", tool, objectField(raw, "toolArgs", "tool_input"), cwd)
		ev.hookName = "copilot:postToolUse"
	case "notification":
		ev.Event, ev.Text = "needs", platform.CleanDisplay(cmpOr(field(raw, "message"), field(raw, "title")), 200)
		switch field(raw, "notification_type") {
		case "permission_prompt":
			ev.Kind = "permission"
		case "elicitation_dialog":
			ev.Kind = "input"
		default: // shells and background agents that finished or wait: not about you
			return ev, false
		}
	case "agentstop":
		ev.Event = "stop"
	case "erroroccurred":
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw["error"], &e)
		if boolField(raw, "recoverable") {
			return ev, false
		}
		ev.Event, ev.Text = "stop", "Stopped: "+platform.CleanDisplay(cmpOr(e.Message, "an error"), 120)
	case "sessionend":
		ev.Event = "end"
	default:
		return ev, false
	}
	return ev, true
}

// opencodeEvent maps what Orbit's opencode plugin (hook_install_agents.go, opencodePlugin) forwards:
// {type, sessionID, directory, tool?, args?, text?, status?, permission?, patterns?, title?}. Status only.
func opencodeEvent(b []byte) (hookPost, bool) {
	var in struct {
		Type       string          `json:"type"`
		Session    string          `json:"sessionID"`
		Directory  string          `json:"directory"`
		Tool       string          `json:"tool"`
		Args       json.RawMessage `json:"args"`
		Text       string          `json:"text"`
		Status     string          `json:"status"`
		Permission string          `json:"permission"`
		Patterns   []string        `json:"patterns"`
		Title      string          `json:"title"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return hookPost{}, false
	}
	ev := hookPost{Agent: hookAgents["opencode"], Session: in.Session, Project: in.Directory}
	if strings.TrimSpace(in.Session) == "" {
		return ev, false
	}
	switch in.Type {
	case "session.created":
		ev.Event = "start"
	case "chat.message":
		ev.Event, ev.Text = "prompt", promptText(in.Text)
	case "session.status":
		if in.Status != "busy" {
			return ev, false
		}
		ev.Event = "working"
	case "tool.execute.after":
		ev.Event, ev.Tool, ev.Summary = "tool_done", toolLabel(in.Tool), stepSummary("opencode", in.Tool, in.Args, in.Directory)
	case "permission.asked", "permission.updated":
		what := cmpOr(in.Title, strings.TrimSpace(in.Permission+" "+strings.Join(in.Patterns, " ")))
		ev.Event, ev.Kind, ev.Text = "needs", "permission", platform.CleanDisplay(cmpOr(what, "opencode asks for permission"), 200)
	case "session.idle":
		ev.Event = "stop"
	case "session.error":
		ev.Event, ev.Text = "stop", "Stopped: an error"
	case "session.deleted":
		ev.Event = "end"
	default:
		return ev, false
	}
	return ev, true
}
