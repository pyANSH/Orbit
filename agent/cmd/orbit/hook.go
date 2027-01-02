// SPDX-License-Identifier: GPL-3.0-or-later

package main

// `Orbit hook`: runs from an AI agent's own hooks, so Orbit works with no MCP setup (docs/PROTOCOL.md 42).
//   - Claude Code (command hooks, https://code.claude.com/docs/en/hooks): the hook's JSON on stdin. SessionStart,
//     UserPromptSubmit, Stop, Notification and SessionEnd keep Orbit's live list of sessions and show a short status
//     when Claude finishes or needs the user; PermissionRequest becomes Allow / Deny on the island (at this PC) or
//     on the user's devices (away). The hook waits for the answer and prints Claude Code's decision. No answer in
//     time, quiet hours, a muted agent, Orbit not running: no decision, so Claude asks in its terminal as usual.
//     Orbit never allows anything by itself.
//   - Codex, Gemini CLI, Cursor, GitHub Copilot CLI, opencode: `Orbit hook <agent>` (hook_agents.go). Codex's
//     PermissionRequest is answered like Claude Code's; the others give status only. Codex's older `notify`
//     program: `Orbit hook codex <json>` when a turn completes.
// It talks to the running Orbit like `Orbit mcp` (the same token in <ConfigDir>/mcp.json, mcp.go). It always
// exits 0: a hook that fails must never stop the agent. Only the decision goes to stdout; logs go to stderr.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"orbit/internal/platform"
	"orbit/internal/server"
)

// claudeHook is what Claude Code hands a command hook on stdin (the fields Orbit uses).
type claudeHook struct {
	SessionID        string            `json:"session_id"`
	Cwd              string            `json:"cwd"`
	Event            string            `json:"hook_event_name"`
	ToolName         string            `json:"tool_name"`
	ToolInput        json.RawMessage   `json:"tool_input"`
	Suggestions      []json.RawMessage `json:"permission_suggestions"`
	Message          string            `json:"message"`
	Prompt           string            `json:"prompt"`
	NotificationType string            `json:"notification_type"`
	StopHookActive   bool              `json:"stop_hook_active"`
	LastMessage      string            `json:"last_assistant_message"`
	Source           string            `json:"source"`        // SessionStart: startup, resume, clear, compact, fork
	Response         json.RawMessage   `json:"tool_response"` // PostToolUse: what the tool gave back (hook_talk.go)
	Error            string            `json:"error"`
	AgentID          string            `json:"agent_id"` // only inside a subagent
}

// hookPost is the body of POST /api/x/v1/agent/hook (server.hookEvent).
type hookPost struct {
	Event    string   `json:"event"`
	Agent    string   `json:"agent"`
	Session  string   `json:"session"`
	Project  string   `json:"project,omitempty"`
	Source   string   `json:"source,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	Text     string   `json:"text,omitempty"`
	Silent   bool     `json:"silent,omitempty"`
	Tool     string   `json:"tool,omitempty"`
	Summary  string   `json:"summary,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	Note     string   `json:"note,omitempty"`     // the agent's own description of the call (Bash), shown as text
	Complete bool     `json:"complete,omitempty"` // summary shows the whole input exactly: Allow may be on the island
	Cut      int      `json:"cut,omitempty"`      // detail was cut: this many characters are not shown (Allow is never offered)
	Rules    []string `json:"rules,omitempty"`    // what "Allow for this session" adds, as rules ("Bash(npm run:*)")
	Wait     int      `json:"wait,omitempty"`
	PID      int      `json:"pid,omitempty"`    // the agent's process: whoever started this hook or Orbit mcp (Coding mode)
	Done     int      `json:"done,omitempty"`   // tool_done of the agent's plan (planProgress): the items finished…
	Total    int      `json:"total,omitempty"`  // … of this many
	Branch   string   `json:"branch,omitempty"` // the git branch of Project (gitBranch): the context card
	App      string   `json:"app,omitempty"`    // the app the agent runs in ("T3 Code"), hookApp
	Tell     bool     `json:"tell,omitempty"`   // Orbit mcp: the presence note in the answer goes to the agent at once
	Open     *openRef `json:"open,omitempty"`   // the app's chat to go back to ("Open in T3 Code"), hookOpen
	// Writing to a session (hook_talk.go, server.hookEvent)
	Talks      bool   `json:"talks,omitempty"`
	Headless   bool   `json:"headless,omitempty"`
	Distro     string `json:"distro,omitempty"`
	Run        string `json:"run,omitempty"`
	TalkID     string `json:"talkId,omitempty"`
	Woke       bool   `json:"woke,omitempty"`
	StopActive bool   `json:"stopActive,omitempty"`
	Live       bool   `json:"live,omitempty"` // words of a live call may come with the answer: they go to the agent at once (mcp_live.go)
	// inner: a subagent ran the tool. What the hook prints would reach that one, not the agent that talks with the user.
	inner bool
	// content is the change, output or reply Orbit may ask for (hookAnswer.Content), command the whole command of an
	// output; neither is in the event itself
	content *server.AgentItem
	command string
	// hookName: the agent's own event name ("PostToolUse"), for context printed back to it (hookContext); never sent
	hookName string
}

// hookDeliver is deliverHook (tests replace it).
var hookDeliver = deliverHook

// hookSlack: how long past the question's expiry the hook still waits for a late answer.
var hookSlack = 3 * time.Second

const (
	hookMaxInput  = 4 << 20 // stdin read at most (a Write's content can be big)
	hookMaxDetail = 3000    // characters of a tool's input shown with a permission request
	hookPollWait  = 25      // seconds per long poll (server.agentPollMax)
)

func runHook(args []string) (code int) {
	defer func() { // whatever goes wrong, never in the agent's way: no decision, Claude asks in its terminal
		if r := recover(); r != nil {
			log.Printf("internal error: %v", r)
			code = 0
		}
	}()
	platform.AttachConsole() // keeps pipes (Claude Code, WSL); a console when tried by hand
	log.SetOutput(os.Stderr)
	log.SetFlags(0)
	log.SetPrefix("orbit hook: ")
	if len(args) > 0 && (args[0] == "install" || args[0] == "uninstall") {
		return runHookInstall(args[0], args[1:], os.Stdout)
	}
	src := "claude"
	if len(args) > 0 && hookAgents[args[0]] != "" {
		src, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	wait := fs.Int("wait", 0, "seconds a permission request waits for your answer at most (default: 90 at the PC, 600 away)")
	remote := fs.String("remote", "", "Orbithread runs on this PC of your tailnet (an agent machine paired with orbit agent-pair, PROTOCOL 46)")
	wake := fs.Bool("wake", false, "Claude Code's Stop (an asyncRewake hook): wait for a late answer to its Orbithread question and wake it (exit 2)")
	talk := fs.Bool("talk", false, "Claude Code's SessionStart and Stop (asyncRewake hooks): wait for what you write to the session in Orbithread and hand it over (exit 2)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: Orbithread hook [claude|codex|gemini|cursor|opencode] [--wait S] [--remote PC]   (the agent's hook event: JSON on stdin)\n"+
			"       Orbithread hook copilot [--remote PC] <event>  (a GitHub Copilot CLI hook: JSON on stdin)\n"+
			"       Orbithread hook codex [--remote PC] <json>     (Codex notify)\n"+
			"       Orbithread hook install claude|codex|gemini|cursor|copilot|opencode [--write] [--exe PATH] [--settings FILE] [--remote PC]\n"+
			"       Orbithread hook uninstall <agent> [--write] [--settings FILE]")
	}
	if err := fs.Parse(args); err != nil {
		return 0 // never in the agent's way
	}
	if src == "claude" && os.Getenv("CURSOR_VERSION") != "" { // Cursor runs Claude Code's hooks too (its third-party hooks)
		if cursorNativeHooks() {
			return 0 // Orbit's Cursor hooks tell Orbit already
		}
		src = "cursor"
	}
	var ev hookPost
	var suggestions []json.RawMessage
	var ok bool
	var extra []byte                     // what the agent wants on stdout when there's no decision
	if src == "codex" && fs.NArg() > 0 { // Codex's notify program: the JSON is the last argument
		ev, ok = codexEvent([]byte(fs.Arg(fs.NArg() - 1)))
	} else {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, hookMaxInput))
		if err != nil {
			log.Printf("stdin: %v", err)
			return 0
		}
		switch src {
		case "codex":
			ev, ok = codexHookEvent(b)
		case "gemini":
			ev, ok = geminiEvent(b)
			extra = []byte("{}") // Gemini CLI reads stdout as JSON
		case "cursor":
			ev, ok = cursorEvent(b)
			extra = cursorOutput(b)
		case "copilot":
			ev, ok = copilotEvent(fs.Arg(0), b)
		case "opencode":
			ev, ok = opencodeEvent(b)
		default:
			h, err := parseClaudeHook(b)
			if err != nil {
				log.Printf("not a Claude Code hook event: %v", err)
				return 0
			}
			ev, ok = claudeEvent(h)
			suggestions = h.Suggestions
		}
	}
	printed := false // the agent reads one JSON object: Orbit's context (or decision) replaces the plain answer
	if extra != nil {
		defer func() {
			if !printed {
				os.Stdout.Write(append(extra, '\n'))
			}
		}()
	}
	if !ok {
		return 0
	}
	ev.Wait = max(*wait, 0)
	ev.Branch, ev.App, ev.Open = gitBranch(ev.Project), hookApp(os.Getenv), hookOpen(os.Getenv, readSmall)
	if *remote == "" { // a pid means nothing on another machine
		ev.PID = os.Getppid()
		if src == "claude" {
			talkFields(&ev, *talk, os.Getenv)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	o := newMCPOrbit(platform.ConfigDir())
	if *remote != "" {
		if err := o.useRemote(*remote); err != nil { // remote.go
			log.Print(err)
			return 0
		}
	}
	if out := hookDeliver(ctx, o, ev, suggestions); out != nil {
		printed = true
		os.Stdout.Write(append(out, '\n'))
	}
	if *remote == "" && src == "claude" && (ev.hookName == "Stop" || ev.hookName == "SessionStart") {
		if text := hookWait(ctx, o, ev, *wake && ev.hookName == "Stop"); text != "" {
			fmt.Fprintln(os.Stderr, text) // Claude Code shows it to Claude as a system reminder
			return 2                      // asyncRewake: wakes the idle session
		}
	}
	return 0
}

// parseClaudeHook reads the event field by field: a field of an unexpected type (a newer Claude Code) is logged and
// left empty instead of losing the whole event.
func parseClaudeHook(b []byte) (claudeHook, error) {
	var h claudeHook
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return h, err
	}
	str := func(k string, dst *string) {
		if v, ok := raw[k]; ok && json.Unmarshal(v, dst) != nil {
			log.Printf("%s: field %q isn't text; ignored", cmpOr(h.Event, "event"), k)
		}
	}
	str("hook_event_name", &h.Event)
	for k, dst := range map[string]*string{"session_id": &h.SessionID, "cwd": &h.Cwd, "tool_name": &h.ToolName, "message": &h.Message, "prompt": &h.Prompt,
		"notification_type": &h.NotificationType, "last_assistant_message": &h.LastMessage, "error": &h.Error, "source": &h.Source, "agent_id": &h.AgentID} {
		str(k, dst)
	}
	h.ToolInput, h.Response = raw["tool_input"], raw["tool_response"]
	if v, ok := raw["stop_hook_active"]; ok && json.Unmarshal(v, &h.StopHookActive) != nil {
		log.Printf("%s: field \"stop_hook_active\" isn't true or false; ignored", h.Event)
	}
	if v, ok := raw["permission_suggestions"]; ok && json.Unmarshal(v, &h.Suggestions) != nil {
		log.Printf("%s: field \"permission_suggestions\" isn't a list; ignored", h.Event)
		h.Suggestions = nil
	}
	return h, nil
}

// claudeEvent maps a Claude Code hook event to Orbit's; false = nothing to tell Orbit.
func claudeEvent(h claudeHook) (hookPost, bool) {
	ev := hookPost{Agent: "Claude Code", Session: h.SessionID, Project: h.Cwd, hookName: h.Event}
	if strings.TrimSpace(h.SessionID) == "" {
		return ev, false
	}
	switch h.Event {
	case "SessionStart":
		ev.Event, ev.Kind = "start", h.Source
	case "UserPromptSubmit":
		ev.Event = "prompt"
		if ev.Text, ev.TalkID, ev.Woke = talkPrompt(h.Prompt); ev.TalkID == "" && !ev.Woke {
			ev.Text = promptText(h.Prompt)
		}
	case "PreToolUse", "SubagentStart", "SubagentStop":
		ev.Event = "working" // the session is busy; approvals come with PermissionRequest
	case "PostToolUse", "PostToolUseFailure": // the tool ran (or failed): a question about it was answered in the terminal
		ev.Event, ev.Tool, ev.Summary = "tool_done", toolLabel(h.ToolName), stepSummary("claude", h.ToolName, h.ToolInput, h.Cwd)
		if h.Event == "PostToolUse" { // the plan as the agent just wrote it (a failed write changed nothing)
			ev.Done, ev.Total = planProgress(h.ToolName, h.ToolInput)
		}
		ev.content, ev.command = toolItem(h)
		ev.inner = h.AgentID != ""
	case "PermissionRequest":
		if h.ToolName == "AskUserQuestion" || h.ToolName == "ExitPlanMode" { // answered in the terminal only (they need updatedInput)
			ev.Event, ev.Kind, ev.Text = "needs", "input", map[bool]string{true: "Claude has a question for you", false: "Claude wants to leave plan mode"}[h.ToolName == "AskUserQuestion"]
			break
		}
		ev.Event, ev.Tool = "permission", toolLabel(h.ToolName)
		v := summarizeTool(h.ToolName, h.ToolInput, h.Cwd)
		ev.Summary, ev.Detail, ev.Note, ev.Complete, ev.Cut = v.Summary, v.Detail, v.Note, v.Complete, v.Cut
		ev.Rules = ruleTexts(sessionRules(h.Suggestions))
	case "Notification":
		ev.Event, ev.Text = "needs", platform.CleanDisplay(h.Message, 200)
		switch h.NotificationType {
		case "permission_prompt":
			ev.Kind = "permission"
		case "idle_prompt":
			ev.Kind = "idle"
		case "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input", "":
			ev.Kind = "input"
		default: // signed in, a plugin's own news, quota resumes…: not about the user being needed
			return ev, false
		}
	case "Stop":
		ev.Event, ev.Text = "stop", hookText(h.LastMessage)
		if h.StopHookActive { // another stop hook keeps Claude going, or Orbit's own woke it: Orbit knows which
			ev.Event, ev.StopActive = "working", true
		}
		ev.content = replyItem(h.LastMessage)
	case "StopFailure":
		ev.Event, ev.Text = "stop", "Stopped: "+platform.CleanDisplay(cmpOr(h.Error, h.LastMessage), 120)
	case "SessionEnd":
		ev.Event = "end"
	default:
		return ev, false
	}
	return ev, true
}

// codexEvent maps Codex's notify JSON ({"type":"agent-turn-complete","thread-id","turn-id","cwd",
// "last-assistant-message"}) to Orbit's "stop"; false for anything else.
func codexEvent(b []byte) (hookPost, bool) {
	var n struct {
		Type    string `json:"type"`
		Thread  string `json:"thread-id"`
		Turn    string `json:"turn-id"`
		Cwd     string `json:"cwd"`
		Message string `json:"last-assistant-message"`
	}
	if err := json.Unmarshal(b, &n); err != nil || n.Type != "agent-turn-complete" {
		return hookPost{}, false
	}
	return hookPost{Event: "stop", Agent: "Codex", Session: cmpOr(n.Thread, cmpOr(n.Turn, "codex")), Project: n.Cwd,
		Text: hookText(n.Message)}, true
}

// hookText: the agent's last words, cut short (Orbit shows the first line).
func hookText(s string) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "")
	if utf8.RuneCountInString(s) > 500 {
		s = string([]rune(s)[:500])
	}
	return s
}

// toolLabel names a tool for people: "Bash", "github/create_issue" for an MCP tool.
func toolLabel(name string) string {
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if server, tool, ok := strings.Cut(rest, "__"); ok {
			return platform.CleanDisplay(server+"/"+tool, 80)
		}
	}
	return platform.CleanDisplay(cmpOr(name, "a tool"), 80)
}

// toolView is what a permission request shows of a tool call. Allow applies to all of the input, so nothing may hide
// in a cut: the one line says where lines and characters were left out, and only a call the line shows in full may
// be allowed from the island (the rest from the page that shows Detail, and nothing when Detail itself was cut).
type toolView struct {
	Summary  string // one line: line breaks as ⏎, "+N more lines", "… (+K characters)"
	Detail   string // the input as plain text, at most hookMaxDetail characters
	Note     string // the agent's description of the call (Bash)
	Complete bool   // Summary is the whole input, exactly
	Cut      int    // characters of Detail not shown
}

const hookSummaryMax = 48 // characters of the input on the island card (with the marks, the title stays under 90)

// oneLine shows s on one line of at most n characters; complete: nothing was left out or changed.
func oneLine(s string, n int) (string, bool) {
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	lines := strings.Split(s, "\n")
	first := lines[0]
	shown := platform.CleanDisplay(first, 0)
	complete := len(lines) == 1 && shown == first
	more := ""
	if len(lines) > 1 {
		more = fmt.Sprintf(" ⏎ +%d more line%s", len(lines)-1, map[bool]string{true: "", false: "s"}[len(lines) == 2])
	}
	if r := []rune(shown); len(r) > n {
		shown = string(r[:n]) + fmt.Sprintf("… (+%d characters)", len(r)-n)
		complete = false
	}
	return shown + more, complete
}

// summarizeTool says what a tool call will do. Everything comes from the agent and is shown as text only.
func summarizeTool(tool string, input json.RawMessage, cwd string) toolView {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	get := func(k string) string {
		v, _ := in[k].(string)
		return strings.ToValidUTF8(v, "")
	}
	var v toolView
	line, exact := "", false // exact: line is the whole input (then Complete when oneLine kept it whole)
	switch tool {
	case "Bash", "PowerShell":
		line, exact = get("command"), true
		v.Detail = get("command")
		v.Note = platform.CleanDisplay(get("description"), 200)
	case "Read":
		line, exact = relPath(get("file_path"), cwd), true
		v.Detail = get("file_path")
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		p := cmpOr(get("file_path"), get("notebook_path"))
		line, v.Detail = relPath(p, cwd), p
		switch {
		case get("old_string") != "" || get("new_string") != "":
			v.Detail += "\n\n- " + strings.ReplaceAll(get("old_string"), "\n", "\n- ") + "\n+ " + strings.ReplaceAll(get("new_string"), "\n", "\n+ ")
		case get("content") != "":
			v.Detail += "\n\n" + get("content")
		case get("new_source") != "":
			v.Detail += "\n\n" + get("new_source")
		default:
			if b, err := json.MarshalIndent(in, "", "  "); err == nil && len(in) > 1 { // MultiEdit's edits…
				v.Detail += "\n\n" + string(b)
			}
		}
	case "WebFetch":
		line, v.Detail = get("url"), joinNonEmpty(get("url"), get("prompt"))
	case "WebSearch":
		line, exact = get("query"), true
		v.Detail = get("query")
	case "Glob", "Grep":
		line, v.Detail = get("pattern"), joinNonEmpty(get("pattern"), get("path"))
	case "Task", "Agent":
		line, v.Detail = get("description"), joinNonEmpty(get("description"), get("prompt"))
	case "apply_patch": // Codex: the patch is in "command"; the line names its files
		v.Detail = get("command")
		var files []string
		for l := range strings.SplitSeq(v.Detail, "\n") {
			for _, h := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: "} {
				if f, ok := strings.CutPrefix(strings.TrimSpace(l), h); ok {
					files = append(files, relPath(f, cwd))
				}
			}
		}
		line = strings.Join(files, ", ")
	default:
		if len(in) > 0 {
			b, _ := json.Marshal(in)
			line = string(b)
			if b, err := json.MarshalIndent(in, "", "  "); err == nil {
				v.Detail = string(b)
			}
		}
	}
	if v.Detail == "" && len(bytes.TrimSpace(input)) > 0 && string(bytes.TrimSpace(input)) != "null" { // not the shape this tool has: show what came
		exact = false
		if b, err := json.MarshalIndent(in, "", "  "); err == nil && len(in) > 0 {
			v.Detail = string(b)
		} else {
			v.Detail = strings.ToValidUTF8(string(input), "")
		}
	}
	whole := false
	v.Summary, whole = oneLine(line, hookSummaryMax)
	v.Complete = exact && whole && line != ""
	if r := []rune(v.Detail); len(r) > hookMaxDetail {
		v.Detail, v.Cut = string(r[:hookMaxDetail]), len(r)-hookMaxDetail
		v.Complete = false
	}
	return v
}

// relPath shows p relative to the project when it's inside it.
func relPath(p, cwd string) string {
	if p == "" || cwd == "" {
		return p
	}
	norm := func(s string) string { return strings.TrimRight(strings.ReplaceAll(s, `\`, "/"), "/") }
	pp, cc := norm(p), norm(cwd)
	if rest, ok := strings.CutPrefix(pp, cc+"/"); ok && rest != "" {
		return rest
	}
	return p
}

// sessionRules is what "Allow for this session" adds: Claude Code's own suggestions to allow (addRules), kept in
// memory for this session only. None: the option isn't offered (Orbit never makes up a rule, which could allow too much).
func sessionRules(suggestions []json.RawMessage) []map[string]any {
	var out []map[string]any
	for _, raw := range suggestions {
		var s map[string]any
		if json.Unmarshal(raw, &s) != nil || s["type"] != "addRules" || s["behavior"] != "allow" {
			continue
		}
		if rules, ok := s["rules"].([]any); !ok || len(rules) == 0 {
			continue
		}
		s["destination"] = "session"
		out = append(out, s)
	}
	return out
}

// ruleTexts shows rules as people write them in settings: Bash(npm run:*), WebFetch.
func ruleTexts(entries []map[string]any) []string {
	var out []string
	for _, e := range entries {
		rules, _ := e["rules"].([]any)
		for _, r := range rules {
			m, _ := r.(map[string]any)
			name, _ := m["toolName"].(string)
			if name == "" {
				continue
			}
			if c, _ := m["ruleContent"].(string); c != "" {
				name += "(" + c + ")"
			}
			out = append(out, name)
		}
	}
	return out
}

// permissionDecision is what the hook prints for an answer (Claude Code's PermissionRequest output); nil = no
// decision, Claude asks in its terminal.
func permissionDecision(m agentMsg, suggestions []json.RawMessage) []byte {
	if m.State == "expired" && m.Fallback != "" { // the safe default: nobody answered while the user was away
		d := map[string]any{"behavior": "deny", "message": "No answer from the user in Orbithread before the question expired; go ahead with your fallback: " + m.Fallback + "."}
		b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": d}})
		return b
	}
	if m.State != "answered" {
		return nil
	}
	var d map[string]any
	switch m.Answer {
	case server.PermAllow:
		d = map[string]any{"behavior": "allow"}
	case server.PermSession:
		d = map[string]any{"behavior": "allow"}
		if rules := sessionRules(suggestions); len(rules) > 0 {
			d["updatedPermissions"] = rules
		}
	case server.PermDeny:
		by := ""
		if m.AnsweredBy != "" {
			by = " (on " + m.AnsweredBy + ")"
		}
		d = map[string]any{"behavior": "deny", "message": "The user denied this in Orbithread" + by + ". Don't retry it; ask what to do instead if you're unsure."}
	case server.PermTerminal, "":
		return nil
	default: // typed on the call or the island: not an Allow, so a Deny that carries the user's words
		by := ""
		if m.AnsweredBy != "" {
			by = " on " + m.AnsweredBy
		}
		d = map[string]any{"behavior": "deny", "message": "The user didn't allow this. They wrote" + by + " in Orbithread: " + strconv.Quote(m.Answer)}
	}
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": d}})
	return b
}

// deliverHook tells Orbit; for a permission request it waits for the answer and returns the decision to print.
func deliverHook(ctx context.Context, o *mcpOrbit, ev hookPost, suggestions []json.RawMessage) []byte {
	if ev.Event == "permission" {
		return askPermission(ctx, o, ev, suggestions)
	}
	var st int
	var b []byte
	var err error
	if ev.Event == "stop" || ev.Event == "needs" { // news may ask Orbit to connect (the user approves once): async hooks
		st, b, err = o.call(ctx, "the hook", http.MethodPost, "/api/x/v1/agent/hook?wait=12", ev)
	} else if tok := o.loadToken(); tok != "" { // the rest only once connected, and never waits for an approval
		if hookContextEvents[ev.hookName] != nil { // the agent waits for this one (a synchronous hook): never long
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, hookContextWait)
			defer cancel()
			ev.Live = ev.Event == "tool_done" && o.remote == nil && !ev.inner
		}
		st, b, err = o.do(ctx, http.MethodPost, "/api/x/v1/agent/hook", tok, ev)
	} else {
		return nil
	}
	switch {
	case err != nil:
		log.Print(err)
	case st == http.StatusNotFound:
		log.Print("This Orbithread is too old for agent hooks. Update Orbithread.")
	case st != http.StatusOK:
		log.Print(refusal(st, b))
	default:
		words := ""
		if ev.Live { // acknowledged first, printed after
			words = liveHookWords(ctx, o, b)
		}
		sendContent(ctx, o, ev, b)
		return hookContext(ev.hookName, b, words)
	}
	return nil
}

// hookContextEvents are the events whose output Orbit uses to tell the agent that the user left the PC or came back
// (hookAnswer.Presence), each with the stdout that carries the text into the agent's context after the tool ran.
// Only synchronous hooks: an async hook's output arrives on the next turn at the earliest, too late for "the user
// just left". Claude Code and Codex: PostToolUse's additionalContext; Gemini CLI: AfterTool's; Cursor: postToolUse's
// additional_context; Copilot CLI: postToolUse's additionalContext. OpenCode's plugin API documents no such output:
// it hears it in Orbit's MCP answers instead (mcp_session.go presenceNote).
var hookContextEvents = map[string]func(note string) any{
	"PostToolUse": func(n string) any {
		return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PostToolUse", "additionalContext": n}}
	},
	"gemini:AfterTool": func(n string) any {
		return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "AfterTool", "additionalContext": n}}
	},
	"cursor:postToolUse":  func(n string) any { return map[string]any{"additional_context": n} },
	"copilot:postToolUse": func(n string) any { return map[string]any{"additionalContext": n} },
}

// hookContextWait: the most a synchronous PostToolUse hook keeps the agent waiting for Orbit.
const hookContextWait = 2 * time.Second

// hookContext is the hook's stdout for Orbit's answer b: the presence news and the user's words in a live call (acknowledged
// already) as context for the agent, nil = none.
func hookContext(event string, b []byte, words ...string) []byte {
	shape := hookContextEvents[event]
	if shape == nil {
		return nil
	}
	var a hookAnswer
	_ = json.Unmarshal(b, &a)
	text := joinNonEmpty(append([]string{a.Presence}, words...)...)
	if text == "" {
		return nil
	}
	out, _ := json.Marshal(shape(text))
	return out
}

// hookAnswer is POST /api/x/v1/agent/hook's answer (the part the hook uses).
type hookAnswer struct {
	Message  *agentMsg `json:"message"`
	Presence string    `json:"presence"` // the user left the PC or came back: context for the agent
}

// askPermission posts the request and waits for the answer until the question expires; nil = no decision.
func askPermission(ctx context.Context, o *mcpOrbit, ev hookPost, suggestions []json.RawMessage) []byte {
	tok := o.loadToken()
	if tok == "" {
		log.Print("Orbithread isn't connected yet: allow 'Orbithread MCP' in Orbithread once (a finished status or any MCP tool asks). Asking in the terminal.")
		return nil
	}
	st, b, err := o.do(ctx, http.MethodPost, "/api/x/v1/agent/hook?wait=12", tok, ev) // never waits for an approval
	var a hookAnswer
	switch {
	case err != nil:
		log.Print(err)
		return nil
	case st == http.StatusNotFound:
		log.Print("This Orbithread is too old for agent hooks. Update Orbithread.")
		return nil
	case st != http.StatusOK:
		log.Print(refusal(st, b))
		return nil
	case json.Unmarshal(b, &a) != nil || a.Message == nil || a.Message.ID == "":
		log.Print("Orbithread gave an unexpected answer.")
		return nil
	}
	m := *a.Message
	if m.Quiet {
		log.Print(m.line("asking in the terminal"))
		closeAsk(o, m.ID)
		return nil
	}
	deadline := time.Now().Add(min(time.Until(m.Expires)+hookSlack, 11*time.Minute))
	for m.State == "open" {
		left := time.Until(deadline)
		if left <= 0 || ctx.Err() != nil {
			closeAsk(o, m.ID)
			return nil
		}
		w := min(int(left/time.Second)+1, hookPollWait)
		st, b, err := o.do(ctx, http.MethodGet, "/api/x/v1/agent/messages/"+url.PathEscape(m.ID)+"?wait="+fmt.Sprint(w), tok, nil)
		switch {
		case ctx.Err() != nil:
			closeAsk(o, m.ID)
			return nil
		case err != nil:
			log.Print(err)
			if errors.Is(err, errMCPNotRunning) {
				return nil
			}
			time.Sleep(time.Second)
		case st == http.StatusNotFound: // deleted from the inbox
			return nil
		case st != http.StatusOK:
			log.Print(refusal(st, b))
			return nil
		default:
			if err := json.Unmarshal(b, &m); err != nil {
				return nil
			}
		}
	}
	return permissionDecision(m, suggestions)
}

// closeAsk takes the question off the island and the phones: the agent asks in its terminal now.
func closeAsk(o *mcpOrbit, id string) {
	tok := o.loadToken()
	if tok == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _, _ = o.do(ctx, http.MethodPost, "/api/x/v1/agent/messages/"+url.PathEscape(id)+"/close", tok, map[string]any{})
}

// hookExe is how agents run this program: its absolute path (symlinks resolved).
func hookExe() string {
	exe, err := os.Executable()
	if err != nil {
		return "orbit"
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return exe
}

// hookWakeFor: how long Claude Code's Stop hook waits in the background for a late answer (its timeout is longer).
var hookWakeFor = 30 * time.Minute

// hookWake waits for the answer to an Orbit question of agent process pid that the agent stopped waiting for, and for
// the user's words in its live call (mcp_live.go), and returns what Claude is told; "" = nothing to wait for, or nothing in
// time.
func hookWake(ctx context.Context, o *mcpOrbit, pid int) string {
	return hookWakeLive(ctx, o, pid, "", false)
}

// wokeText is what Claude is told of a late answer.
func wokeText(title, by, answer string) string {
	if by != "" {
		by = " on " + by
	}
	return fmt.Sprintf("Orbithread: the user answered your question %q%s: %s", title, by, answer)
}
