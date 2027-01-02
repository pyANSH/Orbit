// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeOrbit is the agents' API of a running Orbit (docs/PROTOCOL.md 40), just enough for `Orbit mcp`.
type fakeOrbit struct {
	mu        sync.Mutex
	tokens    map[string]bool // valid tokens
	questions string          // GET /api/x/v1/agent/config ("" = auto)
	live      int             // the pending connect request (r<live>, poll p<live>); a new one replaces it
	answer    string          // connect poll: "pending", "allowed", "denied"
	issue     string          // the token "allowed" hands out
	connects  int
	asked     map[string]any // the last connect request's body
	notifies  []map[string]any
	cards     map[string]map[string]any
	bad       []string          // protocol violations seen
	vault     map[string][]byte // Orbit Notes, by path
	agentMsgs []map[string]any  // posted agent messages
	answer2   string            // the answer a question gets on its first poll
	form      []any             // the last form posted (questions), echoed back like Orbit stores it
	answers2  []string          // … and its answers on the first poll
	callBody  map[string]any    // the last /call request
	atPC      *bool             // GET /api/x/v1/presence answers this (nil: 404, an older Orbit)
	quiet     map[string]any    // added to what notify, island and a posted agent message answer (quiet hours, muted)
	notCalled map[string]any    // added to a posted call's answer: it didn't ring (agentcalls.go)
	dnd       bool              // Do Not Disturb on the PC: notify and alerts answer "dnd"
	active    map[string]any    // … with this activeComputer
	presence  string            // POST /api/x/v1/agent/hook with tell answers this note (once)
	wakes     []map[string]any  // GET /api/x/v1/agent/wake answers these in turn (then "none")
}

// withQuiet is out plus the quiet members, when the fake Orbit is quiet; f.mu is held.
func (f *fakeOrbit) withQuiet(out map[string]any) map[string]any {
	for k, v := range f.quiet {
		out[k] = v
	}
	return out
}

func TestMain(m *testing.M) {
	remoteAllowLoopback = true // remote_test.go runs Orbit behind 127.0.0.1
	os.Exit(m.Run())
}

func newFakeOrbit(t *testing.T) (*fakeOrbit, *mcpOrbit) {
	t.Helper()
	f := &fakeOrbit{tokens: map[string]bool{}, answer: "allowed", issue: "orbx_new", cards: map[string]map[string]any{},
		vault: map[string][]byte{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"`+srv.URL+`","version":"4.2.2","pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
	o := newMCPOrbit(dir)
	o.poll, o.wait = 10*time.Millisecond, 2*time.Second
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, b := range f.bad {
			t.Error(b)
		}
	})
	return f, o
}

func (f *fakeOrbit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Origin") != "" {
		f.bad = append(f.bad, "Origin header sent")
	}
	write := func(st int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(st)
		json.NewEncoder(w).Encode(v)
	}
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	switch {
	case r.Method == "POST" && r.URL.Path == "/api/x/v1/connect":
		if r.Header.Get("X-Orbit-Extension") != "1" {
			f.bad = append(f.bad, "connect without X-Orbit-Extension")
		}
		f.connects++
		f.live = f.connects
		f.asked = nil
		json.NewDecoder(r.Body).Decode(&f.asked)
		n := strconv.Itoa(f.live)
		write(202, map[string]any{"request": "r" + n, "poll": "p" + n, "expiresIn": 300})
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/x/v1/connect/"):
		n := strconv.Itoa(f.live)
		if f.live == 0 || r.URL.Path != "/api/x/v1/connect/r"+n || tok != "p"+n {
			write(404, map[string]string{"error": "unknown or expired request"})
			return
		}
		switch f.answer {
		case "allowed":
			f.tokens[f.issue] = true
			write(200, map[string]string{"state": "allowed", "id": "orbit-mcp", "token": f.issue})
		case "denied":
			write(403, map[string]string{"state": "denied"})
		default:
			write(202, map[string]string{"state": "pending"})
		}
	case r.Method == "GET" && r.URL.Path == "/api/x/v1/agent/config":
		if tok != "" {
			f.bad = append(f.bad, "token sent to agent/config")
		}
		write(200, map[string]string{"questions": cmpOr(f.questions, "auto")})
	case !f.tokens[tok]:
		write(401, map[string]string{"error": "unauthorized"})
	case r.Method == "POST" && r.URL.Path == "/api/x/v1/notify":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.notifies = append(f.notifies, in)
		out := map[string]any{"ok": true}
		if f.dnd {
			out["dnd"] = true
		}
		write(200, f.withQuiet(out))
	case strings.HasPrefix(r.URL.Path, "/api/x/v1/agent/messages"):
		f.serveAgent(w, r, write)
	case r.Method == "GET" && r.URL.Path == "/api/x/v1/agent/wake" && f.tokens[tok]:
		if r.URL.Query().Get("pid") != "4242" || len(f.wakes) == 0 {
			write(200, map[string]any{"state": "none"})
			return
		}
		a := f.wakes[0]
		f.wakes = f.wakes[1:]
		write(200, a)
	case r.Method == "POST" && r.URL.Path == "/api/x/v1/agent/hook" && f.tokens[tok]:
		var ev map[string]any
		json.NewDecoder(r.Body).Decode(&ev)
		note := ""
		if ev["tell"] == true {
			note, f.presence = f.presence, ""
		}
		write(200, map[string]any{"shown": "none", "presence": note})
	case r.Method == "GET" && r.URL.Path == "/api/x/v1/presence" && f.atPC != nil:
		reason := "Phone signal -70 dBm is 25 dB weaker than next to the PC (-45 ±5 dBm); no keyboard or mouse input for 6m0s."
		if *f.atPC {
			reason = "Using this PC (last input 5s ago)."
		}
		p := map[string]any{"atPC": *f.atPC, "confident": true, "reason": reason, "calibrated": true}
		if f.active != nil {
			p["activeComputer"] = f.active
		}
		write(200, p)
	case strings.HasPrefix(r.URL.Path, "/api/x/v1/vault/"):
		f.serveVault(w, r, tok, write)
	case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/x/v1/island/"):
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.cards[strings.TrimPrefix(r.URL.Path, "/api/x/v1/island/")] = in
		write(200, f.withQuiet(map[string]any{"ok": true}))
	default:
		write(404, map[string]string{"error": "not found"})
	}
}

// session pipes JSON-RPC lines through the server and returns the answers by id.
func session(t *testing.T, o *mcpOrbit, lines ...string) map[string]map[string]any {
	t.Helper()
	var out strings.Builder
	newMCPServer(o, &out).serve(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	got := map[string]map[string]any{}
	sc := bufio.NewScanner(strings.NewReader(out.String()))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("stdout line is not JSON: %q", sc.Text())
		}
		if m["jsonrpc"] != "2.0" {
			t.Errorf("no jsonrpc 2.0: %v", m)
		}
		id, _ := json.Marshal(m["id"])
		got[string(id)] = m
	}
	return got
}

const initLine = `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.1.0"}}}`

func callLine(id int, tool, args string) string {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": json.RawMessage(args)}})
	return string(b)
}

// toolText returns a tools/call result's text and isError.
func toolText(t *testing.T, m map[string]any) (string, bool) {
	t.Helper()
	res, ok := m["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", m)
	}
	content := res["content"].([]any)
	return content[0].(map[string]any)["text"].(string), res["isError"] == true
}

func saveToken(t *testing.T, o *mcpOrbit, tok string) {
	t.Helper()
	if err := o.saveToken(tok); err != nil {
		t.Fatal(err)
	}
}

func TestMCPInitializeAndList(t *testing.T) {
	_, o := newFakeOrbit(t)
	got := session(t, o,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","clientInfo":{"name":"claude-code"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/something-new","params":{}}`,
		`{"jsonrpc":"2.0","id":"p","method":"ping"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"resources/list"}`,
		`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocolVersion":"2099-01-01"}}`,
		`not json`,
	)
	if len(got) != 6 { // 1, "p", 2, 3, 4 and the parse error (id null); nothing for the notifications
		t.Fatalf("got %d answers: %v", len(got), got)
	}
	init := got["1"]["result"].(map[string]any)
	if init["protocolVersion"] != "2024-11-05" || init["serverInfo"].(map[string]any)["name"] != "orbit" ||
		init["capabilities"].(map[string]any)["tools"] == nil || init["instructions"] == "" {
		t.Errorf("initialize: %v", init)
	}
	if v := got["4"]["result"].(map[string]any)["protocolVersion"]; v != mcpLatest {
		t.Errorf("unknown version negotiated to %v", v)
	}
	if r, ok := got[`"p"`]["result"].(map[string]any); !ok || len(r) != 0 {
		t.Errorf("ping: %v", got[`"p"`])
	}
	var names []string
	for _, tool := range got["2"]["result"].(map[string]any)["tools"].([]any) {
		tm := tool.(map[string]any)
		names = append(names, tm["name"].(string))
		if tm["inputSchema"].(map[string]any)["type"] != "object" {
			t.Errorf("%v: schema", tm["name"])
		}
	}
	if strings.Join(names, ",") != "notify,island,alert,ask,get_answer,report,call_me,coding_mode,power_hogs,kill_process,pc_jobs,pc_job_run,pc_job_check,live_call,call_say,call_listen,call_end,device_look,set_device_look,meeting_jobs,meeting_job_take,meeting_job_update,notes_search,notes_read,notes_write,notes_list,notes_move,notes_delete,"+
		"notes_update_props,db_list,db_create,db_query,db_add_row,db_update_row,base_list,base_create,book_create,book_marks,files_put,notes_import,files_get,checklist,notifications,presence,calibrate_presence,reach_me,usage" {
		t.Errorf("tools %v", names)
	}
	if e := got["3"]["error"].(map[string]any); e["code"] != float64(-32601) {
		t.Errorf("unknown method: %v", e)
	}
	if e := got["null"]["error"].(map[string]any); e["code"] != float64(-32700) {
		t.Errorf("parse error: %v", e)
	}
}

func TestMCPNotify(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	saveToken(t, o, "orbx_ok")
	got := session(t, o, initLine,
		callLine(1, "notify", `{"message":"  Build finished: 312 tests passed  "}`),
		callLine(2, "notify", `{"message":"Need your OK","title":"Deploy","devices":"here"}`),
		callLine(3, "notify", `{"message":""}`),
		callLine(4, "notify", `{"message":"x","devices":"phones"}`),
		callLine(5, "nope", `{}`),
	)
	if text, isErr := toolText(t, got["1"]); isErr || text != "Sent to all your devices." {
		t.Errorf("1: %q %v", text, isErr)
	}
	if text, isErr := toolText(t, got["2"]); isErr || text != "Shown on this computer." {
		t.Errorf("2: %q %v", text, isErr)
	}
	for _, id := range []string{"3", "4"} {
		if _, isErr := toolText(t, got[id]); !isErr {
			t.Errorf("%s: no error", id)
		}
	}
	if e, _ := got["5"]["error"].(map[string]any); e == nil || e["code"] != float64(-32602) {
		t.Errorf("unknown tool: %v", got["5"])
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.notifies) != 2 || f.connects != 0 {
		t.Fatalf("notifies %v, connects %d", f.notifies, f.connects)
	}
	n, n2 := f.notifies[0], f.notifies[1] // tool calls run concurrently
	if n["devices"] != "all" {
		n, n2 = n2, n
	}
	if n["title"] != "Claude Code" || n["body"] != "Build finished: 312 tests passed" || n["devices"] != "all" {
		t.Errorf("first: %v", n)
	}
	if n2["title"] != "Deploy" || n2["devices"] != "here" || n2["body"] != "Need your OK" {
		t.Errorf("second: %v", n2)
	}
}

func TestMCPReconnectsAfter401(t *testing.T) {
	f, o := newFakeOrbit(t)
	saveToken(t, o, "orbx_revoked")
	got := session(t, o, initLine, callLine(1, "notify", `{"message":"done"}`))
	if text, isErr := toolText(t, got["1"]); isErr {
		t.Fatalf("%q", text)
	}
	if f.connects != 1 || len(f.notifies) != 1 {
		t.Errorf("connects %d, notifies %v", f.connects, f.notifies)
	}
	if f.asked["name"] != "Orbithread MCP" {
		t.Errorf("connect request %v", f.asked)
	}
	if tok := o.loadToken(); tok != "orbx_new" {
		t.Errorf("saved token %q", tok)
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(o.tokenPath()); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("mcp.json: %v %v", st.Mode(), err)
		}
	}
}

func toStrings(v any) (out []string) {
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestMCPConnectPendingThenAllowed(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.answer = "pending"
	o.wait = 50 * time.Millisecond
	got := session(t, o, callLine(1, "notify", `{"message":"done"}`), callLine(2, "island", `{"message":"hi"}`))
	for _, id := range []string{"1", "2"} {
		text, isErr := toolText(t, got[id])
		if !isErr || !strings.Contains(text, "allow 'Orbithread MCP' in Orbithread") {
			t.Errorf("%s: %q %v", id, text, isErr)
		}
	}
	if text, _ := toolText(t, got["1"]); !strings.HasSuffix(text, "then call notify again.") {
		t.Errorf("%q", text)
	}
	f.mu.Lock()
	if f.connects != 1 { // one flow at a time
		t.Errorf("connects %d", f.connects)
	}
	f.answer = "allowed" // the user clicks Allow; the background poll collects the token
	f.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for o.loadToken() == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	got = session(t, o, callLine(3, "island", `{"message":"hi","seconds":1}`))
	if text, isErr := toolText(t, got["3"]); isErr || !strings.Contains(text, "for 5 s") {
		t.Errorf("3: %q %v", text, isErr)
	}
	c := f.cards["mcp"]
	if c["title"] != "AI agent" || c["text"] != "hi" || c["icon"] != "sparkles" || c["ttl"] != float64(5) || f.connects != 1 {
		t.Errorf("card %v, connects %d", c, f.connects)
	}
}

func TestMCPConnectDenied(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.answer = "denied"
	got := session(t, o, callLine(1, "notify", `{"message":"done"}`))
	if text, isErr := toolText(t, got["1"]); !isErr || !strings.Contains(text, "Deny") {
		t.Errorf("%q %v", text, isErr)
	}
	if len(f.notifies) != 0 || o.loadToken() != "" {
		t.Errorf("sent anyway")
	}
}

func TestMCPOrbitNotRunning(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"http://`+addr+`"}`), 0o600)
	got := session(t, newMCPOrbit(dir), callLine(1, "notify", `{"message":"done"}`))
	if text, isErr := toolText(t, got["1"]); !isErr || !strings.Contains(text, "Orbithread isn't running on this computer") {
		t.Errorf("%q %v", text, isErr)
	}
}

func TestMCPBase(t *testing.T) {
	dir := t.TempDir()
	o := newMCPOrbit(dir)
	if b, err := o.base(""); b != "http://127.0.0.1:17800" || err != nil {
		t.Errorf("default %s %v", b, err)
	}
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"http://evil.example:80"}`), 0o600)
	if b, _ := o.base(""); b != "http://127.0.0.1:17800" {
		t.Errorf("non-loopback endpoint used: %s", b)
	}
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"http://127.0.0.1:17801"}`), 0o600)
	if b, err := o.base("orbx_tok"); b != "http://127.0.0.1:17801" || err != nil {
		t.Errorf("endpoint %s %v", b, err)
	}
	// A file left by an Orbit that crashed: its process is gone, the port may be someone else's. No token goes there.
	gone := exec.Command(os.Args[0], "-test.run=^$")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	stale := `{"url":"http://127.0.0.1:17801","pid":` + strconv.Itoa(gone.Process.Pid) + `}`
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(stale), 0o600)
	if b, err := o.base("orbx_tok"); err == nil {
		t.Errorf("a stale endpoint was used with a token: %s", b)
	}
	live := `{"url":"http://127.0.0.1:17801","pid":` + strconv.Itoa(os.Getpid()) + `}`
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(live), 0o600)
	if b, err := o.base("orbx_tok"); b != "http://127.0.0.1:17801" || err != nil {
		t.Errorf("live endpoint %s %v", b, err)
	}
}

// With a token to send there is no fallback port: a missing or invalid endpoint.json means Orbit isn't running,
// and whoever listens on the default port must not get the token.
func TestMCPTokenNeverGoesToFallbackPort(t *testing.T) {
	dir := t.TempDir()
	o := newMCPOrbit(dir)
	var asked atomic.Int32
	o.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		asked.Add(1)
		return nil, errors.New("no network in this test")
	})}
	saveToken(t, o, "orbx_secret")
	for _, ep := range []string{"", `{"url":"http://evil.example:80"}`, `not json`} {
		os.Remove(filepath.Join(dir, "endpoint.json"))
		if ep != "" {
			os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(ep), 0o600)
		}
		if b, err := o.base("orbx_secret"); b != "" || !errors.Is(err, errMCPNotRunning) {
			t.Errorf("endpoint %q: base %q %v", ep, b, err)
		}
		if _, _, err := o.do(context.Background(), "GET", "/api/x/v1/me", "orbx_secret", nil); !errors.Is(err, errMCPNotRunning) {
			t.Errorf("endpoint %q: do: %v", ep, err)
		}
		if _, _, err := o.raw(context.Background(), "GET", "/api/x/v1/vault/tree", "orbx_secret", nil, nil, nil); !errors.Is(err, errMCPNotRunning) {
			t.Errorf("endpoint %q: raw: %v", ep, err)
		}
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("%d request(s) left with the token", n)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMCPClientTitle(t *testing.T) {
	for in, want := range map[string]string{"claude-code": "Claude Code", "claude-ai": "Claude", "t3code": "T3 Code",
		"T3 Code": "T3 Code", "codex-mcp-client": "Codex", "cursor-vscode": "Cursor", "Visual Studio Code": "VS Code",
		"my-agent": "my-agent", "": "AI agent"} {
		if got := mcpClientTitle(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
	if got := clip("abcdef", 4); got != "abc…" {
		t.Errorf("clip %q", got)
	}
}

// Two agent sessions (two `Orbit mcp` processes) without a token: only one asks Orbit, so neither request
// replaces the other; the second picks up the token the first saves.
func TestMCPConnectSharedBetweenProcesses(t *testing.T) {
	f, o1 := newFakeOrbit(t)
	f.answer = "pending"
	o2 := newMCPOrbit(o1.dir)
	o2.poll = o1.poll
	o1.wait, o2.wait = 50*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { o1.releaseLock(); o2.releaseLock() })
	for _, o := range []*mcpOrbit{o1, o2} {
		got := session(t, o, callLine(1, "notify", `{"message":"done"}`))
		if text, isErr := toolText(t, got["1"]); !isErr || !strings.Contains(text, "allow 'Orbithread MCP' in Orbithread") {
			t.Errorf("%q %v", text, isErr)
		}
	}
	time.Sleep(50 * time.Millisecond) // several polls: o1's request must not have been replaced
	f.mu.Lock()
	if f.connects != 1 {
		t.Errorf("connects %d", f.connects)
	}
	f.answer = "allowed"
	f.mu.Unlock()
	// o1 polls Orbit, saves the token, and o2 picks it up from mcp.json: give that time on a busy machine (each call
	// still returns as soon as the token is there)
	o1.wait, o2.wait = 2*time.Second, 2*time.Second
	got := session(t, o2, callLine(2, "notify", `{"message":"done"}`))
	if text, isErr := toolText(t, got["2"]); isErr || text != "Sent to all your devices." {
		t.Errorf("o2: %q %v", text, isErr)
	}
	got = session(t, o1, callLine(3, "notify", `{"message":"done"}`))
	if text, isErr := toolText(t, got["3"]); isErr || text != "Sent to all your devices." {
		t.Errorf("o1: %q %v", text, isErr)
	}
	if f.connects != 1 || len(f.notifies) != 2 {
		t.Errorf("connects %d, notifies %d", f.connects, len(f.notifies))
	}
	if _, err := os.Stat(o1.lockPath()); !os.IsNotExist(err) {
		t.Errorf("connect lock left behind: %v", err)
	}
}

// The request vanishes long before it expires (Orbit restarted): say so, not "nobody approved within 5 minutes".
func TestMCPConnectLost(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.answer = "pending"
	go func() {
		time.Sleep(100 * time.Millisecond)
		f.mu.Lock()
		f.live = 0
		f.mu.Unlock()
	}()
	got := session(t, o, callLine(1, "notify", `{"message":"done"}`))
	if text, isErr := toolText(t, got["1"]); !isErr || !strings.Contains(text, "dropped the request") {
		t.Errorf("%q %v", text, isErr)
	}
}

// A lock another process left behind (it ended without cleaning up) doesn't block connecting.
func TestMCPConnectStaleLock(t *testing.T) {
	f, o := newFakeOrbit(t)
	b, _ := json.Marshal(mcpLock{Owner: "gone", Until: time.Now().Add(-time.Second).UnixMilli()})
	os.WriteFile(o.lockPath(), b, 0o600)
	got := session(t, o, callLine(1, "notify", `{"message":"done"}`))
	if text, isErr := toolText(t, got["1"]); isErr {
		t.Errorf("%q", text)
	}
	if f.connects != 1 {
		t.Errorf("connects %d", f.connects)
	}
}

// Presence push through Orbit's own answers (agents whose hooks can't take context): the note follows a tool's
// answer once; Claude Code with Orbit's hooks hears it from its hook instead.
func TestMCPPresenceNote(t *testing.T) {
	f, o := newFakeOrbit(t)
	saveToken(t, o, "orbx_ok")
	f.tokens["orbx_ok"] = true
	f.presence = "Orbithread: the user stepped away from their PC at 15:04."
	hooked := mcpClaudeHooked
	t.Cleanup(func() { mcpClaudeHooked = hooked })
	mcpClaudeHooked = func() bool { return false }
	s := newMCPServer(o, io.Discard)
	s.client = "codex-mcp-client"
	if got := s.presenceNote(context.Background()); got != "Orbithread: the user stepped away from their PC at 15:04." {
		t.Fatalf("note: %q", got)
	}
	if got := s.presenceNote(context.Background()); got != "" {
		t.Fatalf("told twice: %q", got)
	}
	f.presence = "Orbithread: the user is back at their PC."
	mcpClaudeHooked = func() bool { return true }
	s.client = "claude-code"
	if got := s.presenceNote(context.Background()); got != "" {
		t.Fatalf("Claude Code with hooks: %q", got)
	}
}

// The Stop hook's wake: it waits while the question is open and returns what Claude is told once it's answered.
func TestHookWake(t *testing.T) {
	f, o := newFakeOrbit(t)
	saveToken(t, o, "orbx_ok")
	f.tokens["orbx_ok"] = true
	f.wakes = []map[string]any{{"state": "open"}, {"state": "answered", "title": "Migrate?", "answer": "Yes, back up first", "by": "Pixel"}}
	if got := hookWake(context.Background(), o, 4242); got != `Orbithread: the user answered your question "Migrate?" on Pixel: Yes, back up first` {
		t.Fatalf("wake: %q", got)
	}
	if got := hookWake(context.Background(), o, 4242); got != "" {
		t.Fatalf("nothing to wait for: %q", got)
	}
	if got := hookWake(context.Background(), o, 1); got != "" {
		t.Fatalf("another process: %q", got)
	}
}
