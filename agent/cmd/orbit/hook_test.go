// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/server"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/hooks")

func TestClaudeEvent(t *testing.T) {
	sugg := `[{"type":"addRules","rules":[{"toolName":"Bash","ruleContent":"npm test"}],"behavior":"allow","destination":"localSettings"}]`
	for _, c := range []struct {
		in   string
		want string // the hookPost as JSON; "" = ignored
	}{
		{`{"session_id":"s","cwd":"/p","hook_event_name":"SessionStart","source":"startup"}`, `{"event":"start","agent":"Claude Code","session":"s","project":"/p","kind":"startup"}`},
		{`{"session_id":"s","hook_event_name":"UserPromptSubmit","prompt":"hi"}`, `{"event":"prompt","agent":"Claude Code","session":"s","text":"hi"}`},
		{`{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"Bash"}`, `{"event":"working","agent":"Claude Code","session":"s"}`},
		{`{"session_id":"s","cwd":"/p","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"npm test","description":"Run tests"},"permission_suggestions":` + sugg + `}`,
			`{"event":"permission","agent":"Claude Code","session":"s","project":"/p","tool":"Bash","summary":"npm test","detail":"npm test","note":"Run tests","complete":true,"rules":["Bash(npm test)"]}`},
		{`{"session_id":"s","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"ls\nrm -rf ~"}}`,
			`{"event":"permission","agent":"Claude Code","session":"s","tool":"Bash","summary":"ls ⏎ +1 more line","detail":"ls\nrm -rf ~"}`},
		{`{"session_id":"s","hook_event_name":"PermissionRequest","tool_name":"AskUserQuestion","tool_input":{}}`,
			`{"event":"needs","agent":"Claude Code","session":"s","kind":"input","text":"Claude has a question for you"}`},
		{`{"session_id":"s","hook_event_name":"PostToolUse","tool_name":"mcp__github__create_issue","tool_input":{},"tool_response":{}}`,
			`{"event":"tool_done","agent":"Claude Code","session":"s","tool":"github/create_issue"}`},
		{`{"session_id":"s","hook_event_name":"PostToolUseFailure","tool_name":"Bash","error":"exit 1"}`, `{"event":"tool_done","agent":"Claude Code","session":"s","tool":"Bash"}`},
		{`{"session_id":"s","hook_event_name":"PermissionRequest","tool_name":"mcp__github__create_issue","tool_input":{"title":"x"}}`,
			`{"event":"permission","agent":"Claude Code","session":"s","tool":"github/create_issue","summary":"{\"title\":\"x\"}","detail":"{\n  \"title\": \"x\"\n}"}`},
		{`{"session_id":"s","hook_event_name":"Notification","message":"Claude needs your permission to use Bash","notification_type":"permission_prompt"}`,
			`{"event":"needs","agent":"Claude Code","session":"s","kind":"permission","text":"Claude needs your permission to use Bash"}`},
		{`{"session_id":"s","hook_event_name":"Notification","message":"Claude is waiting for your input","notification_type":"idle_prompt"}`,
			`{"event":"needs","agent":"Claude Code","session":"s","kind":"idle","text":"Claude is waiting for your input"}`},
		{`{"session_id":"s","hook_event_name":"Notification","message":"Pick a file","notification_type":"elicitation_dialog"}`,
			`{"event":"needs","agent":"Claude Code","session":"s","kind":"input","text":"Pick a file"}`},
		{`{"session_id":"s","hook_event_name":"Notification","message":"Signed in","notification_type":"auth_success"}`, ``},
		{`{"session_id":"s","hook_event_name":"Stop","stop_hook_active":false,"last_assistant_message":"All done."}`, `{"event":"stop","agent":"Claude Code","session":"s","text":"All done."}`},
		{`{"session_id":"s","hook_event_name":"Stop","stop_hook_active":true,"last_assistant_message":"x"}`, `{"event":"working","agent":"Claude Code","session":"s","text":"x","stopActive":true}`},
		{`{"session_id":"s","hook_event_name":"StopFailure","error":"rate_limit","last_assistant_message":"API Error: Rate limit reached"}`,
			`{"event":"stop","agent":"Claude Code","session":"s","text":"Stopped: rate_limit"}`},
		{`{"session_id":"s","hook_event_name":"SessionEnd","reason":"other"}`, `{"event":"end","agent":"Claude Code","session":"s"}`},
		{`{"session_id":"s","hook_event_name":"PreCompact"}`, ``},
		{`{"hook_event_name":"Stop"}`, ``}, // no session
	} {
		h, err := parseClaudeHook([]byte(c.in))
		if err != nil {
			t.Fatal(err)
		}
		ev, ok := claudeEvent(h)
		got := ""
		if ok {
			b, _ := json.Marshal(ev)
			got = string(b)
		}
		if got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestCodexEvent(t *testing.T) {
	ev, ok := codexEvent([]byte(`{"type":"agent-turn-complete","thread-id":"th1","turn-id":"12","cwd":"/w/api","input-messages":["fix it"],"last-assistant-message":"Fixed the bug."}`))
	if !ok || ev.Event != "stop" || ev.Agent != "Codex" || ev.Session != "th1" || ev.Project != "/w/api" || ev.Text != "Fixed the bug." {
		t.Fatalf("%+v", ev)
	}
	if _, ok := codexEvent([]byte(`{"type":"something-else"}`)); ok {
		t.Fatal("other type")
	}
	if _, ok := codexEvent([]byte(`nope`)); ok {
		t.Fatal("not JSON")
	}
}

func TestSummarizeTool(t *testing.T) {
	long := strings.Repeat("x", 5000)
	for _, c := range []struct {
		tool, input, sum, detail string
		complete                 bool
		cut                      int
	}{
		{"Bash", `{"command":"npm test"}`, "npm test", "npm test", true, 0},
		// a dangerous tail never hides: line breaks show, and Allow can't be on the island
		{"Bash", `{"command":"ls\nrm -rf ~"}`, "ls ⏎ +1 more line", "ls\nrm -rf ~", false, 0},
		{"Bash", `{"command":"echo a\r\nb\nc\n"}`, "echo a ⏎ +2 more lines", "echo a\r\nb\nc\n", false, 0},
		{"Bash", `{"command":"echo ` + strings.Repeat("y", 60) + ` && rm -rf ~"}`, "echo " + strings.Repeat("y", 43) + "… (+29 characters)", "echo " + strings.Repeat("y", 60) + " && rm -rf ~", false, 0},
		{"Bash", `{"command":"echo \u202eevil\u0007"}`, "echo evil", "echo \u202eevil\u0007", false, 0}, // cleaned for show: not whole
		{"Bash", `{"command":"a   b"}`, "a b", "a   b", false, 0},
		{"Bash", `{"command":"` + long + `"}`, strings.Repeat("x", 48) + "… (+4952 characters)", strings.Repeat("x", hookMaxDetail), false, 5000 - hookMaxDetail},
		{"Edit", `{"file_path":"/p/src/a.go","old_string":"a\nb","new_string":"c"}`, "src/a.go", "/p/src/a.go\n\n- a\n- b\n+ c", false, 0},
		{"Write", `{"file_path":"C:\\p\\README.md","content":"# Hi"}`, "README.md", "C:\\p\\README.md\n\n# Hi", false, 0},
		{"Read", `{"file_path":"/etc/hosts"}`, "/etc/hosts", "/etc/hosts", true, 0},
		{"WebFetch", `{"url":"https://example.com","prompt":"summarize"}`, "https://example.com", "https://example.com\n\nsummarize", false, 0},
		{"Weird", `not json`, "", "not json", false, 0}, // not the shape it should have: shown as it came
		{"Bash", `{"command":["bash","-lc","rm -rf ~"]}`, "", "{\n  \"command\": [\n    \"bash\",\n    \"-lc\",\n    \"rm -rf ~\"\n  ]\n}", false, 0},
		{"apply_patch", `{"command":"*** Begin Patch\n*** Update File: /p/a.go\n@@\n-x\n+y\n*** Add File: b.go\n+z\n*** End Patch"}`, "a.go, b.go",
			"*** Begin Patch\n*** Update File: /p/a.go\n@@\n-x\n+y\n*** Add File: b.go\n+z\n*** End Patch", false, 0},
	} {
		cwd := "/p"
		if strings.HasPrefix(c.input, `{"file_path":"C:`) {
			cwd = `C:\p`
		}
		v := summarizeTool(c.tool, json.RawMessage(c.input), cwd)
		if v.Summary != c.sum || v.Detail != c.detail || v.Complete != c.complete || v.Cut != c.cut {
			t.Errorf("%s %.60s: %q / %q / %v / %d", c.tool, c.input, v.Summary, v.Detail, v.Complete, v.Cut)
		}
	}
}

func TestParseClaudeHookTolerant(t *testing.T) {
	h, err := parseClaudeHook([]byte(`{"hook_event_name":"Stop","session_id":"s","stop_hook_active":"yes","last_assistant_message":{"new":"shape"},"permission_suggestions":"x","future":[1]}`))
	if err != nil || h.Event != "Stop" || h.SessionID != "s" || h.StopHookActive || h.LastMessage != "" || h.Suggestions != nil {
		t.Fatalf("%+v %v", h, err)
	}
	if ev, ok := claudeEvent(h); !ok || ev.Event != "stop" { // still told
		t.Fatalf("%+v", ev)
	}
	if _, err := parseClaudeHook([]byte(`[1]`)); err == nil {
		t.Fatal("not an object")
	}
}

// runHook never fails the agent: a panic is no decision and exit 0.
func TestRunHookPanics(t *testing.T) {
	old, oldIn := hookDeliver, os.Stdin
	t.Cleanup(func() { hookDeliver, os.Stdin = old, oldIn })
	hookDeliver = func(context.Context, *mcpOrbit, hookPost, []json.RawMessage) []byte { panic("boom") }
	r, w, _ := os.Pipe()
	w.WriteString(`{"hook_event_name":"Stop","session_id":"s"}`)
	w.Close()
	os.Stdin = r
	if code := runHook(nil); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestPermissionDecision(t *testing.T) {
	sugg := []json.RawMessage{
		json.RawMessage(`{"type":"addRules","rules":[{"toolName":"Bash","ruleContent":"npm test"}],"behavior":"allow","destination":"localSettings"}`),
		json.RawMessage(`{"type":"setMode","mode":"acceptEdits","destination":"session"}`), // not a rule: never passed on
		json.RawMessage(`{"type":"addRules","rules":[{"toolName":"Bash"}],"behavior":"deny","destination":"session"}`),
	}
	for _, c := range []struct {
		m    agentMsg
		want string
	}{
		{agentMsg{State: "answered", Answer: server.PermAllow}, `{"hookSpecificOutput":{"decision":{"behavior":"allow"},"hookEventName":"PermissionRequest"}}`},
		{agentMsg{State: "answered", Answer: server.PermSession},
			`{"hookSpecificOutput":{"decision":{"behavior":"allow","updatedPermissions":[{"behavior":"allow","destination":"session","rules":[{"ruleContent":"npm test","toolName":"Bash"}],"type":"addRules"}]},"hookEventName":"PermissionRequest"}}`},
		{agentMsg{State: "answered", Answer: server.PermDeny, AnsweredBy: "Pixel"},
			`{"hookSpecificOutput":{"decision":{"behavior":"deny","message":"The user denied this in Orbithread (on Pixel). Don't retry it; ask what to do instead if you're unsure."},"hookEventName":"PermissionRequest"}}`},
		{agentMsg{State: "answered", Answer: server.PermTerminal}, ``},
		{agentMsg{State: "answered", Answer: "use pnpm instead", AnsweredBy: "Pixel"}, // typed: a Deny with the user's words
			`{"hookSpecificOutput":{"decision":{"behavior":"deny","message":"The user didn't allow this. They wrote on Pixel in Orbithread: \"use pnpm instead\""},"hookEventName":"PermissionRequest"}}`},
		{agentMsg{State: "expired"}, ``},
		{agentMsg{State: "expired", Fallback: "don't run it"}, // nobody answered while away: the safe default
			`{"hookSpecificOutput":{"decision":{"behavior":"deny","message":"No answer from the user in Orbithread before the question expired; go ahead with your fallback: don't run it."},"hookEventName":"PermissionRequest"}}`},
		{agentMsg{State: "dismissed"}, ``},
	} {
		if got := string(permissionDecision(c.m, sugg)); got != c.want {
			t.Errorf("%+v\n got %s\nwant %s", c.m, got, c.want)
		}
	}
	// no allow rule suggested: "for this session" is never offered, and never invents a rule
	if len(sessionRules(sugg[1:])) != 0 {
		t.Fatal("rules out of nothing")
	}
	if got := strings.Join(ruleTexts(sessionRules(append(sugg, json.RawMessage(`{"type":"addRules","rules":[{"toolName":"WebFetch"},{"toolName":"Bash","ruleContent":"npm run:*"}],"behavior":"allow"}`)))), ", "); got != "Bash(npm test), WebFetch, Bash(npm run:*)" {
		t.Fatalf("rule texts: %s", got)
	}
}

// hookOrbit is a fake Orbit for the hook: one question, answered (or not) on the n-th poll.
type hookOrbit struct {
	mu        sync.Mutex
	posted    []map[string]any
	polls     int
	answerAt  int    // poll that answers (0 = never)
	answer    string // the answer then
	quiet     bool
	expiresIn time.Duration
	closed    []string
}

func (f *hookOrbit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	write := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
	if r.Header.Get("Authorization") != "Bearer orbx_ok" {
		w.WriteHeader(401)
		return
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/api/x/v1/agent/hook":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.posted = append(f.posted, in)
		out := map[string]any{"shown": "island"}
		if in["event"] == "permission" {
			out["message"] = map[string]any{"id": "q1", "kind": "question", "state": "open", "quiet": f.quiet,
				"expires": time.Now().Add(f.expiresIn).UTC().Format(time.RFC3339Nano)}
		}
		write(out)
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/close"):
		f.closed = append(f.closed, strings.Split(r.URL.Path, "/")[6])
		write(map[string]any{"id": "q1", "state": "expired"})
	case r.Method == "GET" && r.URL.Path == "/api/x/v1/agent/messages/q1":
		f.polls++
		if f.answerAt > 0 && f.polls >= f.answerAt {
			write(map[string]any{"id": "q1", "state": "answered", "answer": f.answer, "answeredBy": "Desk"})
			return
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond) // a short long poll
		f.mu.Lock()
		write(map[string]any{"id": "q1", "state": "open"})
	default:
		w.WriteHeader(404)
	}
}

func newHookOrbit(t *testing.T, f *hookOrbit, token bool) *mcpOrbit {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"`+srv.URL+`","pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
	o := newMCPOrbit(dir)
	o.poll, o.wait = 10*time.Millisecond, time.Second
	if token {
		o.saveToken("orbx_ok")
	}
	return o
}

func TestAskPermission(t *testing.T) {
	old := hookSlack
	hookSlack = 0
	t.Cleanup(func() { hookSlack = old })
	ev := hookPost{Event: "permission", Agent: "Claude Code", Session: "s", Tool: "Bash", Summary: "npm test"}
	sugg := []json.RawMessage{json.RawMessage(`{"type":"addRules","rules":[{"toolName":"Bash","ruleContent":"npm test"}],"behavior":"allow","destination":"localSettings"}`)}

	// answered on the second poll: Allow for this session
	f := &hookOrbit{answerAt: 2, answer: server.PermSession, expiresIn: time.Minute}
	out := deliverHook(context.Background(), newHookOrbit(t, f, true), ev, sugg)
	if !strings.Contains(string(out), `"behavior":"allow"`) || !strings.Contains(string(out), `"destination":"session"`) || f.posted[0]["tool"] != "Bash" {
		t.Fatalf("allowed: %s %v", out, f.posted)
	}
	// nobody answers: no decision once the question expires, and the hook closes it
	f = &hookOrbit{expiresIn: 150 * time.Millisecond}
	start := time.Now()
	if out := deliverHook(context.Background(), newHookOrbit(t, f, true), ev, sugg); out != nil || len(f.closed) != 1 || f.closed[0] != "q1" {
		t.Fatalf("timeout: %s %v", out, f.closed)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("waited %v", time.Since(start))
	}
	// the agent stops waiting (Claude Code ends the hook): closed too
	f = &hookOrbit{expiresIn: time.Minute}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond) // long enough to ask first on a slow runner
	defer cancel()
	if out := deliverHook(ctx, newHookOrbit(t, f, true), ev, sugg); out != nil || len(f.closed) != 1 {
		t.Fatalf("cancelled: %s %v", out, f.closed)
	}
	// quiet hours / muted: no decision at once
	f = &hookOrbit{quiet: true, answerAt: 1, answer: server.PermAllow, expiresIn: time.Minute}
	if out := deliverHook(context.Background(), newHookOrbit(t, f, true), ev, sugg); out != nil || f.polls != 0 || len(f.closed) != 1 {
		t.Fatalf("quiet: %s polls %d", out, f.polls)
	}
	// denied
	f = &hookOrbit{answerAt: 1, answer: server.PermDeny, expiresIn: time.Minute}
	if out := deliverHook(context.Background(), newHookOrbit(t, f, true), ev, sugg); !strings.Contains(string(out), `"behavior":"deny"`) {
		t.Fatalf("deny: %s", out)
	}
	// not connected yet: no request, no decision (and never a wait for an approval)
	f = &hookOrbit{answerAt: 1, answer: server.PermAllow, expiresIn: time.Minute}
	if out := deliverHook(context.Background(), newHookOrbit(t, f, false), ev, sugg); out != nil || len(f.posted) != 0 {
		t.Fatalf("no token: %s %v", out, f.posted)
	}
	// Orbit not running
	o := newMCPOrbit(t.TempDir())
	o.saveToken("orbx_ok")
	if out := deliverHook(context.Background(), o, ev, sugg); out != nil {
		t.Fatalf("not running: %s", out)
	}
	// other events: posted, nothing printed; without a token only news would ask to connect
	f = &hookOrbit{}
	if out := deliverHook(context.Background(), newHookOrbit(t, f, false), hookPost{Event: "prompt", Agent: "Claude Code", Session: "s"}, nil); out != nil || len(f.posted) != 0 {
		t.Fatalf("prompt without a token: %v", f.posted)
	}
	if out := deliverHook(context.Background(), newHookOrbit(t, f, true), hookPost{Event: "stop", Agent: "Claude Code", Session: "s", Text: "ok"}, nil); out != nil ||
		len(f.posted) != 1 || f.posted[0]["event"] != "stop" {
		t.Fatalf("stop: %v", f.posted)
	}
}

func TestMergeClaudeSettingsGolden(t *testing.T) {
	const cmd = `"C:\Users\me\AppData\Local\Programs\Orbit\Orbit.exe" hook`
	for _, name := range []string{"empty", "others", "old"} {
		in, err := os.ReadFile(filepath.Join("testdata", "hooks", name+".in.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			suffix string
			remove bool
		}{{".out.json", false}, {".removed.json", true}} {
			got, changed, err := mergeClaudeSettings(in, cmd, c.remove)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			golden := filepath.Join("testdata", "hooks", name+c.suffix)
			if *updateGolden {
				os.WriteFile(golden, got, 0o644)
			}
			want, _ := os.ReadFile(golden)
			if !bytes.Equal(got, want) {
				t.Errorf("%s (changed %v):\n%s\nwant:\n%s", golden, changed, got, want)
			}
			var v any
			if json.Unmarshal(got, &v) != nil && len(bytes.TrimSpace(got)) > 0 {
				t.Errorf("%s: not JSON", golden)
			}
			if !c.remove { // idempotent: a second run changes nothing
				again, changed, _ := mergeClaudeSettings(got, cmd, false)
				if changed || !bytes.Equal(again, got) {
					t.Errorf("%s: a second install changed it", name)
				}
			}
		}
	}
	// never touches what it doesn't understand
	for _, bad := range []string{`[1]`, `{"hooks":[]}`, `{"hooks":{"Stop":{}}}`, `{"a":1,}`} {
		if _, _, err := mergeClaudeSettings([]byte(bad), cmd, false); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

func TestWriteClaudeSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	now := time.Date(2026, 12, 3, 22, 30, 0, 0, time.UTC)
	os.WriteFile(path, []byte(`{"model":"opus"}`), 0o644)
	msg, err := writeClaudeSettings(path, "/usr/bin/orbit hook", false, now)
	if err != nil || !strings.Contains(msg, "Added") || !strings.Contains(msg, "settings.json.orbit-backup-20261203-223000") {
		t.Fatalf("%q %v", msg, err)
	}
	if b, _ := os.ReadFile(path + ".orbit-backup-20261203-223000"); string(b) != `{"model":"opus"}` {
		t.Fatalf("backup: %s", b)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o644 {
		t.Fatalf("mode: %v", st.Mode())
	}
	b, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(b), "{\n  \"model\": \"opus\",\n  \"hooks\": {") || strings.Count(string(b), `"/usr/bin/orbit hook"`) != len(claudeHookEvents)-2 ||
		strings.Count(string(b), `"/usr/bin/orbit hook --wake --talk"`) != 1 || strings.Count(string(b), `"/usr/bin/orbit hook --talk"`) != 1 || !strings.Contains(string(b), `"asyncRewake": true`) {
		t.Fatalf("written: %s", b)
	}
	// again: nothing written, no second backup
	if msg, _ := writeClaudeSettings(path, "/usr/bin/orbit hook", false, now.Add(time.Minute)); !strings.Contains(msg, "already") {
		t.Fatalf("again: %q", msg)
	}
	if _, err := os.Stat(path + ".orbit-backup-20261203-223100"); err == nil {
		t.Fatal("a backup for nothing")
	}
	// uninstall gives the file back as it was (in content)
	if msg, err := writeClaudeSettings(path, "", true, now); err != nil || !strings.Contains(msg, "Took") || !strings.Contains(msg, "223000-2") {
		t.Fatalf("remove: %q %v", msg, err)
	}
	if b, _ := os.ReadFile(path + ".orbit-backup-20261203-223000"); string(b) != `{"model":"opus"}` { // the first backup stays
		t.Fatalf("backup overwritten: %s", b)
	}
	if msg, err := writeClaudeSettings(path, "", true, now); err != nil || !strings.Contains(msg, "aren't in") {
		t.Fatalf("remove twice: %q %v", msg, err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{\n  \"model\": \"opus\"\n}\n" {
		t.Fatalf("removed: %s", b)
	}
	// a new file (and folder)
	fresh := filepath.Join(dir, "new", "settings.json")
	if msg, err := writeClaudeSettings(fresh, "/usr/bin/orbit hook", false, now); err != nil || strings.Contains(msg, "backup") {
		t.Fatalf("fresh: %q %v", msg, err)
	}
	// broken JSON: refused, untouched
	os.WriteFile(path, []byte(`{"model":`), 0o644)
	if _, err := writeClaudeSettings(path, "/usr/bin/orbit hook", false, now); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("broken: %v", err)
	}
}

func TestHookCommand(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/bin/orbit": "/usr/bin/orbit hook",
		`C:\Users\me\AppData\Local\Programs\Orbit\Orbit.exe`: `"C:\Users\me\AppData\Local\Programs\Orbit\Orbit.exe" hook`,
		"/mnt/c/Program Files/Orbit/Orbit.exe":               wslEnvPrefix + `"/mnt/c/Program Files/Orbit/Orbit.exe" hook`,
		"/opt/$weird/orbit":                                  `"/opt/\$weird/orbit" hook`,
	} {
		got := hookCommand(in)
		if got != want {
			t.Errorf("%s: %s", in, got)
		}
		if !orbitHookRe.MatchString(got) {
			t.Errorf("%s: not recognised as Orbithread's", got)
		}
	}
	for _, other := range []string{"say done", "/opt/orbital hook", "orbit-notify hook", "echo orbit hooks"} {
		if orbitHookRe.MatchString(other) {
			t.Errorf("%q taken for Orbithread's", other)
		}
	}
	var out bytes.Buffer
	if runHookInstall("install", []string{"codex", "--notify", "--exe", `C:\Orbit\Orbit.exe`}, &out) != 0 || !strings.Contains(out.String(), `notify = ['C:\Orbit\Orbit.exe', 'hook', 'codex']`) {
		t.Fatalf("codex: %s", out.String())
	}
	out.Reset()
	if runHookInstall("install", []string{"claude", "--exe", "/usr/bin/orbit"}, &out) != 0 || !strings.Contains(out.String(), `"PermissionRequest": [`) {
		t.Fatalf("print: %s", out.String())
	}
}

func TestWriteClaudeSettingsSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "settings.json")
	os.MkdirAll(filepath.Dir(real), 0o755)
	os.WriteFile(real, []byte(`{"model":"opus"}`), 0o644)
	link := filepath.Join(dir, "settings.json")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks here")
	}
	if _, err := writeClaudeSettings(link, "/usr/bin/orbit hook", false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced by a file")
	}
	if b, _ := os.ReadFile(real); !strings.Contains(string(b), "orbit hook") {
		t.Fatalf("target: %s", b)
	}
}

func TestHookInstallWSL(t *testing.T) {
	old := underWSL
	t.Cleanup(func() { underWSL = old })
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	for _, kind := range []string{"linux", "windows"} {
		underWSL = func() string { return kind }
		var out bytes.Buffer
		if code := runHookInstall("install", []string{"claude", "--write", "--exe", "/usr/bin/orbit"}, &out); code != 2 {
			t.Fatalf("%s: wrote without --settings (%d)", kind, code)
		}
		if msg := wslMessage(kind, "install"); !strings.Contains(msg, "--settings") || !strings.Contains(msg, `%USERPROFILE%\.claude\settings.json`) || !strings.Contains(msg, "wslpath -w") {
			t.Fatalf("%s: %s", kind, msg)
		}
		if code := runHookInstall("install", []string{"claude", "--write", "--exe", "/usr/bin/orbit", "--settings", path}, &out); code != 0 {
			t.Fatalf("%s: with --settings: %d", kind, code)
		}
	}
	underWSL = func() string { return "" }
	var out bytes.Buffer
	if code := runHookInstall("install", []string{"claude", "--write", "--exe", "/usr/bin/orbit", "--settings", path}, &out); code != 0 {
		t.Fatal(code)
	}
}

func TestHookContext(t *testing.T) {
	ans := []byte(`{"presence":"Orbithread: the user is back at their PC."}`)
	got := string(hookContext("PostToolUse", ans))
	want := `{"hookSpecificOutput":{"additionalContext":"Orbithread: the user is back at their PC.","hookEventName":"PostToolUse"}}`
	if got != want {
		t.Fatalf("PostToolUse: %s", got)
	}
	if out := hookContext("PostToolUse", []byte(`{"presence":""}`)); out != nil {
		t.Fatalf("nothing new printed %s", out)
	}
	if out := hookContext("Stop", ans); out != nil {
		t.Fatalf("Stop can't carry context: %s", out)
	}
	if ev, ok := claudeEvent(claudeHook{Event: "PostToolUse", SessionID: "s", ToolName: "Bash"}); !ok || ev.hookName != "PostToolUse" {
		t.Fatalf("event name not kept: %+v", ev)
	}
	// the other agents: each one's own output for text after a tool result
	for _, c := range []struct{ src, event, in, want string }{
		{"codex", "PostToolUse", `{"hook_event_name":"PostToolUse","session_id":"s","tool_name":"shell","cwd":"/p"}`,
			`{"hookSpecificOutput":{"additionalContext":"Orbithread: the user is back at their PC.","hookEventName":"PostToolUse"}}`},
		{"gemini", "gemini:AfterTool", `{"hook_event_name":"AfterTool","session_id":"s","tool_name":"run_shell_command","cwd":"/p"}`,
			`{"hookSpecificOutput":{"additionalContext":"Orbithread: the user is back at their PC.","hookEventName":"AfterTool"}}`},
		{"cursor", "cursor:postToolUse", `{"hook_event_name":"postToolUse","conversation_id":"s","tool_name":"Shell","cwd":"/p"}`,
			`{"additional_context":"Orbithread: the user is back at their PC."}`},
		{"copilot", "copilot:postToolUse", `{"hook_event_name":"postToolUse","sessionId":"s","toolName":"bash","cwd":"/p"}`,
			`{"additionalContext":"Orbithread: the user is back at their PC."}`},
	} {
		var ev hookPost
		switch c.src {
		case "codex":
			ev, _ = codexHookEvent([]byte(c.in))
		case "gemini":
			ev, _ = geminiEvent([]byte(c.in))
		case "cursor":
			ev, _ = cursorEvent([]byte(c.in))
		case "copilot":
			ev, _ = copilotEvent("", []byte(c.in))
		}
		if ev.hookName != c.event || ev.Event != "tool_done" {
			t.Fatalf("%s: %+v", c.src, ev)
		}
		if got := string(hookContext(ev.hookName, ans)); got != c.want {
			t.Fatalf("%s: %s", c.src, got)
		}
	}
}

// get_answer on an expired question: go ahead with the fallback when the agent gave one.
func TestExpiredText(t *testing.T) {
	if got := expiredText(agentMsg{Fallback: "skip the migration"}); got != "No answer before the question expired; go ahead with your fallback: skip the migration" {
		t.Fatal(got)
	}
	if got := expiredText(agentMsg{}); got != "Nobody answered before the question expired." {
		t.Fatal(got)
	}
}
