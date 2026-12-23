// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// What Claude Code makes of a woken session's prompt (2.1.353), with the text Orbit handed it.
func wokenPrompt(text string) string {
	return "<task-notification>\n<summary>Stop hook feedback\n</task-notification>\n<system-reminder>\nStop hook blocking error from command \"Stop\": " + text + "\n</system-reminder>"
}

func TestTalkPrompt(t *testing.T) {
	const id = "0123456789abcdef"
	if _, got, woke := talkPrompt(wokenPrompt(talkText(id, "Pixel", "run the tests\nand fix them"))); got != id || woke {
		t.Fatalf("handed over: %q %v", got, woke)
	}
	line, got, woke := talkPrompt(wokenPrompt(`Orbithread: the user answered your question "Push?" on Pixel: yes`))
	if got != "" || !woke || line != `the user answered your question "Push?" on Pixel: yes` {
		t.Fatalf("late answer: %q %q %v", line, got, woke)
	}
	for _, p := range []string{"fix the login", "what does \"Orbithread message 0123456789abcdef.\" mean?", wokenPrompt("other hook"), ""} {
		if _, got, woke := talkPrompt(p); got != "" || woke {
			t.Errorf("%q taken for Orbit's: %q %v", p, got, woke)
		}
	}
}

func TestTalkFields(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	var ev hookPost
	talkFields(&ev, true, env(map[string]string{"CLAUDE_CODE_ENTRYPOINT": "cli", "WSL_DISTRO_NAME": "Ubuntu"}))
	if !ev.Talks || ev.Headless || ev.Run != "" || ev.Distro != "Ubuntu" {
		t.Fatalf("a terminal: %+v", ev)
	}
	ev = hookPost{}
	talkFields(&ev, true, env(map[string]string{"CLAUDE_CODE_ENTRYPOINT": "sdk-cli", "ORBIT_TALK_RUN": "ab12"}))
	if !ev.Headless || ev.Run != "ab12" {
		t.Fatalf("Orbit's own run: %+v", ev)
	}
}

func TestToolItem(t *testing.T) {
	item := func(event, tool, input, response string) (string, string) {
		h, err := parseClaudeHook([]byte(`{"session_id":"s","cwd":"/p","hook_event_name":"` + event + `","tool_name":"` + tool + `","tool_input":` + input + `,"tool_response":` + response + `,"error":"exit 1\nboom"}`))
		if err != nil {
			t.Fatal(err)
		}
		it, cmd := toolItem(h)
		if it == nil {
			return "", cmd
		}
		return it.Kind + "|" + it.Title + "|" + it.Text + "|" + strconv.Itoa(it.Added) + "/" + strconv.Itoa(it.Removed) + "|" +
			strconv.FormatBool(it.Created) + strconv.FormatBool(it.Failed) + it.Hidden, cmd
	}
	for _, c := range []struct{ event, tool, in, out, want, cmd string }{
		{"PostToolUse", "Edit", `{"file_path":"/p/a/b.txt"}`,
			`{"filePath":"/p/a/b.txt","originalFile":"SECRET","structuredPatch":[{"oldStart":1,"oldLines":2,"newStart":1,"newLines":2,"lines":[" one","-two","+TWO"]}]}`,
			"diff|a/b.txt|@@ -1,2 +1,2 @@\n one\n-two\n+TWO\n|1/1|falsefalse", ""},
		{"PostToolUse", "Write", `{"file_path":"/p/new.txt"}`, `{"type":"create","filePath":"/p/new.txt","content":"x\ny\n","structuredPatch":[]}`,
			"diff|new.txt|@@ -0,0 +1,2 @@\n+x\n+y\n|2/0|truefalse", ""},
		{"PostToolUse", "Bash", `{"command":"npm test\n# more"}`, `{"stdout":"ok\n","stderr":"warn","interrupted":false,"isImage":false}`,
			"output|npm test ⏎ +1 more line|ok\n\nwarn|0/0|falsefalse", "npm test\n# more"},
		{"PostToolUseFailure", "Bash", `{"command":"npm test"}`, `null`, "output|npm test|exit 1\nboom|0/0|falsetrue", "npm test"},
		{"PostToolUse", "Bash", `{"command":"cat a.png"}`, `{"stdout":"iVBOR","stderr":"","isImage":true}`, "output|cat a.png||0/0|falsefalseimage", "cat a.png"},
		{"PostToolUse", "Read", `{"file_path":"/p/a"}`, `{"file":{"content":"what it holds"}}`, "", ""}, // only read: never kept
		{"PostToolUse", "mcp__db__query", `{}`, `{"rows":[1]}`, "", ""},
		{"PostToolUseFailure", "Edit", `{"file_path":"/p/a"}`, `null`, "", ""},
	} {
		got, cmd := item(c.event, c.tool, c.in, c.out)
		if got != c.want || cmd != c.cmd {
			t.Errorf("%s %s:\n got %q %q\nwant %q %q", c.event, c.tool, got, cmd, c.want, c.cmd)
		}
	}
	// Codex's events go through the same parser; its content is never sent
	if ev, _ := codexHookEvent([]byte(`{"session_id":"s","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"ls"},"tool_response":{"stdout":"x"}}`)); ev.content != nil {
		t.Fatalf("Codex: %+v", ev.content)
	}
}

// talkOrbit answers the hook's polls with a script, one state after another.
type talkOrbit struct {
	mu      sync.Mutex
	script  []string
	polls   []string
	posted  []map[string]any
	items   []string
	content bool
}

func (f *talkOrbit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var in map[string]any
	switch r.URL.Path {
	case "/api/x/v1/agent/hook":
		json.NewDecoder(r.Body).Decode(&in)
		f.posted = append(f.posted, in)
		json.NewEncoder(w).Encode(map[string]any{"shown": "none", "content": f.content})
	case "/api/x/v1/agent/hook/content":
		json.NewDecoder(r.Body).Decode(&in)
		b, _ := json.Marshal(in)
		f.items = append(f.items, string(b))
		w.Write([]byte(`{"ok":true}`))
	case "/api/x/v1/agent/wake":
		w.Write([]byte(`{"state":"none"}`))
	case "/api/x/v1/agent/talk":
		f.polls = append(f.polls, r.URL.Query().Get("first")+r.URL.Query().Get("session"))
		s := "none"
		if len(f.script) > 0 {
			s, f.script = f.script[0], f.script[1:]
		}
		if s == "500" {
			w.WriteHeader(500)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"state": s, "id": "0123456789abcdef", "text": "run it", "by": "Pixel"})
	default:
		w.WriteHeader(404)
	}
}

func newTalkOrbit(t *testing.T, f *talkOrbit) *mcpOrbit {
	slow := hookTalkSlow
	hookTalkSlow = 5 * time.Millisecond
	t.Cleanup(func() { hookTalkSlow = slow })
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"`+srv.URL+`","pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
	o := newMCPOrbit(dir)
	o.saveToken("orbx_ok")
	return o
}

func TestHookTalk(t *testing.T) {
	ev := hookPost{Event: "stop", Agent: "Claude Code", Session: "s1", Project: "/p", hookName: "Stop", Talks: true}
	f := &talkOrbit{script: []string{"open", "500", "unknown", "open", "message"}}
	got := hookWait(context.Background(), newTalkOrbit(t, f), ev, true)
	if !strings.HasPrefix(got, "Orbithread message 0123456789abcdef. ") || !strings.HasSuffix(got, ":\n\nrun it") || !strings.Contains(got, "on Pixel") {
		t.Fatalf("handed over: %q", got)
	}
	if len(f.polls) != 5 || f.polls[0] != "1s1" || f.polls[1] != "s1" {
		t.Fatalf("polls: %q", f.polls)
	}
	if len(f.posted) != 1 || f.posted[0]["event"] != "start" || f.posted[0]["kind"] != "relisten" || f.posted[0]["silent"] != true || f.posted[0]["talks"] != true {
		t.Fatalf("after a restart of Orbit: %v", f.posted)
	}

	// an Orbit that never knows the session: it gives up
	f = &talkOrbit{script: strings.Fields(strings.Repeat("unknown ", 50))}
	if got := hookWait(context.Background(), newTalkOrbit(t, f), ev, false); got != "" || len(f.polls) > 6 {
		t.Fatalf("%q after %d polls", got, len(f.polls))
	}
	// Orbit's own run, a program's session and a hook without --talk never wait
	for _, e := range []hookPost{{Session: "s1", Talks: true, Run: "ab"}, {Session: "s1", Talks: true, Headless: true}, {Session: "s1"}} {
		f = &talkOrbit{script: []string{"message"}}
		if got := hookWait(context.Background(), newTalkOrbit(t, f), e, false); got != "" || len(f.polls) != 0 {
			t.Fatalf("%+v waited: %q", e, got)
		}
	}
}

// Content leaves the hook only when Orbit asks for it, and without the secrets.
func TestSendContent(t *testing.T) {
	h, _ := parseClaudeHook([]byte(`{"session_id":"s","cwd":"/p","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"deploy"},"tool_response":{"stdout":"API_KEY=abcdef123456 deployed-fine"}}`))
	ev, _ := claudeEvent(h)
	for _, on := range []bool{false, true} {
		f := &talkOrbit{content: on}
		deliverHook(context.Background(), newTalkOrbit(t, f), ev, nil)
		if b, _ := json.Marshal(f.posted); strings.Contains(string(b), "deployed-fine") {
			t.Fatalf("output in the event: %s", b)
		}
		if !on && len(f.items) != 0 || on && (len(f.items) != 1 || !strings.Contains(f.items[0], "deployed-fine") || strings.Contains(f.items[0], "abcdef123456")) {
			t.Fatalf("on %v: %v", on, f.items)
		}
	}
}

func TestClaudeEntryTalk(t *testing.T) {
	for _, c := range []struct {
		line, event, want string
		timeout           int
	}{
		{"/usr/bin/orbit hook", "SessionStart", "/usr/bin/orbit hook --talk", claudeTalkTimeout},
		{"/usr/bin/orbit hook", "Stop", "/usr/bin/orbit hook --wake --talk", claudeTalkTimeout},
		{"/usr/bin/orbit hook --remote desk", "Stop", "/usr/bin/orbit hook --remote desk --wake", claudeWakeTimeout},
	} {
		got := entryJSON(t, claudeEntry(hookCmd{line: c.line}, hookEventSpec{name: c.event, async: true}))
		if !strings.Contains(got, `"`+c.want+`"`) || !strings.Contains(got, `"asyncRewake":true`) || !strings.Contains(got, `"timeout":`+strconv.Itoa(c.timeout)) {
			t.Errorf("%s %s: %s", c.line, c.event, got)
		}
	}
	if got := entryJSON(t, claudeEntry(hookCmd{line: "/usr/bin/orbit hook --remote desk"}, hookEventSpec{name: "SessionStart", async: true})); strings.Contains(got, "--talk") || strings.Contains(got, "asyncRewake") {
		t.Errorf("an agent machine's session start waits: %s", got)
	}
}

func entryJSON(t *testing.T, o *jsonObj) string {
	t.Helper()
	b, err := json.Marshal(o.vals)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
