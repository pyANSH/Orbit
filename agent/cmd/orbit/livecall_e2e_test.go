// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
)

// TestLiveCallE2E runs a whole live call through the real program: Orbit itself, `orbit mcp` and `orbit hook` as the
// agent's children (this test is the agent), and two phones over the home network's TLS. Started by
// testdata/livecall-e2e.sh only: it needs that script's network of its own.

const e2eIP = "192.168.77.1"

type liveE2E struct {
	t     *testing.T
	bin   string
	dir   string
	proj  string
	env   []string
	url   string
	http  *http.Client
	told  strings.Builder // everything the agent was told: tools, hooks, wakes
	sent  []string        // everything the user said
	said  []string        // everything the agent said
	in    io.Writer       // orbit mcp
	out   chan map[string]any
	id    int
	token map[string]string
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}
func (b *syncBuffer) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }

func TestLiveCallE2E(t *testing.T) {
	if os.Getenv("ORBIT_E2E") != "1" {
		t.Skip("run testdata/livecall-e2e.sh")
	}
	e := &liveE2E{t: t, bin: os.Getenv("ORBIT_E2E_BIN"), dir: os.Getenv("ORBIT_E2E_DIR"), out: make(chan map[string]any, 16),
		http: &http.Client{Timeout: 40 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}} // its own certificate, pinned at pairing
	if e.bin == "" || e.dir == "" {
		t.Fatal("ORBIT_E2E_BIN and ORBIT_E2E_DIR are needed: run testdata/livecall-e2e.sh")
	}
	if c, err := net.DialTimeout("tcp", "1.1.1.1:443", time.Second); err == nil {
		c.Close()
		t.Fatal("this is the real network: run testdata/livecall-e2e.sh")
	}
	log := e.start()
	e.startMCP()

	// ---- a call by voice -------------------------------------------------------------------------------------------
	got := make(chan string, 1)
	go func() {
		got <- e.tool("live_call", map[string]any{"topic": "Login page", "opening": e.agentSays("I start on the login page. Google or email first?"),
			"reason": "Two choices", "options": []string{"Google", "Email"}})
	}()
	ring := e.ring("pixel")
	old := e.ring("old")
	if ring.Live.ID == "" || ring.Live.Topic != "Login page" || ring.Live.Quiet || ring.Priority || ring.Alarm || old.Live.ID != ring.Live.ID {
		t.Fatalf("ring: %+v %+v", ring, old)
	}
	call := "/api/agent/live/" + ring.Live.ID
	e.phone("pixel", "POST", call+"/join", `{"mode":"voice"}`, 200)
	e.line("pixel", call, "Google first please")
	first := <-got
	e.want(first, "by voice", ring.Live.ID, "(spoken, Pixel) Google first please")
	id := ring.Live.ID
	e.prompt()

	// both ways: the agent says something and goes on; the user's words come in the middle of its work
	e.want(e.tool("call_say", map[string]any{"call_id": id, "text": e.agentSays("Google it is. I write the button now.")}), "Said.")
	if v := e.view("pixel", call); v.State != "live" || v.Lines[len(v.Lines)-1].Text != e.said[len(e.said)-1] {
		t.Fatalf("the phone sees %+v", v)
	}
	if out := e.toolHook(); strings.Contains(out, "live call") {
		t.Fatalf("nothing was said: %s", out)
	}
	e.line("pixel", call, "make the button blue")
	e.line("pixel", call, "and a bit bigger")
	e.want(e.toolHook(), "additionalContext", "make the button blue", "and a bit bigger")
	if v := e.view("pixel", call); !v.Lines[len(v.Lines)-1].Heard {
		t.Fatalf("not heard: %+v", v)
	}
	e.until("what the agent does", func() bool { v := e.view("pixel", call); return v.Doing != nil && v.Doing.Tool == "Bash" })
	if out := e.tool("call_listen", map[string]any{"call_id": id, "wait": 1}); strings.Contains(out, "button blue") || !strings.Contains(out, "said nothing yet") {
		t.Fatalf("again from call_listen: %s", out)
	}
	go func() {
		got <- e.tool("call_say", map[string]any{"call_id": id, "text": e.agentSays("Shall I remove the old form?"), "wait": 20})
	}()
	e.until("the question", func() bool {
		v := e.view("pixel", call)
		return strings.Contains(v.Lines[len(v.Lines)-1].Text, "old form")
	})
	e.line("pixel", call, "keep it for now")
	e.want(<-got, "Said.", "keep it for now")

	// a permission request: words never answer it, the tap does
	perm := make(chan string, 1)
	go func() {
		out, _, _ := e.hook(`{"hook_event_name":"PermissionRequest","session_id":"s1","cwd":"`+e.proj+`","tool_name":"Bash","tool_input":{"command":"rm -rf build"}}`, "hook", "--wait", "60")
		perm <- out
	}()
	var pending string
	e.until("the permission request", func() bool {
		if v := e.view("pixel", call); v.Pending != nil {
			pending = v.Pending.ID
		}
		return pending != ""
	})
	e.line("pixel", call, "Allow once")
	e.want(e.tool("call_listen", map[string]any{"call_id": id, "wait": 5}), "Allow once", "doesn't approve any permission prompt")
	select {
	case out := <-perm:
		t.Fatalf("words approved it: %q", out)
	case <-time.After(1500 * time.Millisecond):
	}
	if s := e.message("pixel", pending); s != "open" {
		t.Fatalf("the request is %s", s)
	}
	e.phone("pixel", "POST", "/api/agent/messages/"+pending+"/answer", `{"answer":"Allow once"}`, 200)
	e.want(<-perm, `"behavior":"allow"`)
	e.toolHook()

	// the agent's turn ends: words wake it, also after it was woken once
	for i, text := range []string{"one more thing, add a test", "and run it"} {
		stop := fmt.Sprintf(`{"hook_event_name":"Stop","session_id":"s1","cwd":%q,"stop_hook_active":%v,"last_assistant_message":"Done."}`, e.proj, i > 0)
		type woke struct {
			err  string
			code int
		}
		ch := make(chan woke, 1)
		go func() { _, s, code := e.hook(stop, "hook", "--wake"); ch <- woke{s, code} }()
		if i == 0 { // said once the hook waits; the second time before it does
			e.until("the end of the turn", func() bool {
				v := e.view("pixel", call)
				return v.Doing != nil && v.Doing.State != "working" && v.Doing.State != "needs"
			})
		}
		e.line("pixel", call, text)
		w := <-ch
		if w.code != 2 {
			t.Fatalf("the wake hook: exit %d, %q", w.code, w.err)
		}
		e.want(w.err, liveHead+id, text)
		b, _ := json.Marshal(wokenPrompt(w.err))
		e.hook(`{"hook_event_name":"UserPromptSubmit","session_id":"s1","cwd":"`+e.proj+`","prompt":`+string(b)+`}`, "hook")
	}

	// "do that, bye": the last words come with the news that the user hung up
	e.line("pixel", call, "push it when it is green, bye")
	e.phone("pixel", "POST", call+"/end", `{}`, 200)
	e.want(e.tool("call_say", map[string]any{"call_id": id, "text": "Will do."}), "Not said", "the user hung up", "push it when it is green, bye")
	if out := e.toolHook(); strings.Contains(out, "live call") {
		t.Fatalf("the end twice: %s", out)
	}

	// ---- the phone is on Do Not Disturb ----------------------------------------------------------------------------
	go func() {
		got <- e.tool("live_call", map[string]any{"topic": "Tests", "opening": e.agentSays("The tests are green. Shall I push?"), "reason": "Done"})
	}()
	ring = e.ring("pixel")
	e.ring("old")
	call, id = "/api/agent/live/"+ring.Live.ID, ring.Live.ID
	e.phone("pixel", "POST", call+"/mode", `{"mode":"text","why":"dnd"}`, 200)
	e.until("a quiet invitation", func() bool { v := e.view("pixel", call); return v.Quiet && v.State == "ringing" })
	e.line("pixel", call, "yes, push to a branch")
	e.want(<-got, "Do Not Disturb", "text chat", "write normally", "yes, push to a branch")
	if v := e.view("pixel", call); v.State != "text" || v.VoiceBy != "" {
		t.Fatalf("text: %+v", v)
	}
	e.line("pixel", call, "then stop for today")
	e.want(e.tool("call_end", map[string]any{"call_id": id, "closing": e.agentSays("Pushed. Good night.")}), "you hung up", "then stop for today")
	if v := e.view("pixel", call); v.State != "ended" || v.EndReason != "agent" {
		t.Fatalf("ended: %+v", v)
	}

	// ---- a phone whose app knows no live calls answers it like a question -------------------------------------------
	go func() {
		got <- e.tool("live_call", map[string]any{"topic": "Release", "opening": e.agentSays("The release is ready. Which version?"), "reason": "A number"})
	}()
	ring = e.ring("old")
	e.sent = append(e.sent, "five point two")
	e.phone("old", "POST", "/api/agent/messages/"+ring.ID+"/answer", `{"answer":"five point two"}`, 200)
	e.want(<-got, "can't show a live call", "five point two")
	e.tool("call_end", map[string]any{"call_id": ring.Live.ID})
	e.want(e.tool("call_listen", map[string]any{"call_id": ring.Live.ID}), "The call has ended")

	// ---- everything arrived once, and nothing of it was kept ----------------------------------------------------------
	e.toolHook()
	told := e.told.String()
	for _, s := range e.sent {
		if n := strings.Count(told, s); n != 1 {
			t.Errorf("%q reached the agent %d times", s, n)
		}
	}
	secrets := append(append([]string{}, e.sent...), e.said...)
	for _, s := range secrets {
		if s != "Allow once" && strings.Contains(log.String(), s) { // that one is a button's name too
			t.Errorf("the log has %q", s)
		}
	}
	files := 0
	filepath.WalkDir(e.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		files++
		b, _ := os.ReadFile(p)
		for _, s := range secrets {
			if s != "Allow once" && bytes.Contains(b, []byte(s)) {
				t.Errorf("%s has %q", p, s)
			}
		}
		return nil
	})
	if _, err := os.Stat(filepath.Join(e.dir, "data", "orbit", "agent-messages.json")); err != nil || files < 3 {
		t.Errorf("looked at the wrong folder? %d files, %v", files, err)
	}
	if t.Failed() || testing.Verbose() {
		t.Logf("%d lines of the user, %d of the agent", len(e.sent), len(e.said))
	}
}

// start runs Orbit with a folder of its own, two paired phones and a connected agent, and waits until the phones
// reach it. It returns its log.
func (e *liveE2E) start() *syncBuffer {
	t := e.t
	const port, lan = 27800, 27801 // nobody else is in this network
	e.url = fmt.Sprintf("https://%s:%d", e.lanIP(), lan)
	sub := func(name string) string {
		p := filepath.Join(e.dir, name)
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	e.proj = sub("home/site")
	e.env = []string{"PATH=/usr/bin:/bin", "HOME=" + sub("home"), "TMPDIR=" + sub("tmp"), "XDG_DATA_HOME=" + sub("data"), "XDG_CONFIG_HOME=" + sub("cfg"), "XDG_RUNTIME_DIR=" + sub("run")}
	perms := map[string]auth.Decision{}
	for _, p := range auth.AllPerms {
		perms[p] = auth.Allow
	}
	e.token = map[string]string{}
	var devices []map[string]any
	for id, name := range map[string]string{"pixel": "Pixel", "old": "Old phone"} {
		e.token[id] = config.RandomHex(24)
		devices = append(devices, map[string]any{"id": id, "name": name, "kind": "phone", "nodeId": "lan:" + id, "tokenHash": auth.HashToken(e.token[id]),
			"perms": perms, "pairedAt": time.Now()})
	}
	agent := "orbx_" + (config.RandomHex(32))[:43]
	cfg, _ := json.Marshal(map[string]any{"id": "e2e", "name": "Desk", "kind": "desktop", "port": port, "devices": devices,
		"lan":        map[string]any{"enabled": true, "anyNetwork": true, "port": lan},
		"agentLink":  map[string]any{"token": auth.HashToken(agent), "addedAt": time.Now()},
		"agentCalls": map[string]any{"pace": "often"}}) // three calls in ten minutes
	file := filepath.Join(sub("data/orbit"), "config.json")
	tok, _ := json.Marshal(map[string]string{"token": agent})
	if err := errors.Join(os.WriteFile(file, cfg, 0o600), os.WriteFile(filepath.Join(sub("cfg/orbit"), "mcp.json"), tok, 0o600)); err != nil {
		t.Fatal(err)
	}
	log := &syncBuffer{}
	cmd := exec.Command(e.bin, "--headless", "--dry-run", "--config", file)
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = e.env, e.dir, log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { cmd.Wait(); close(ended) }()
	t.Cleanup(func() {
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-ended:
		case <-time.After(10 * time.Second):
			cmd.Process.Kill()
		}
		if t.Failed() {
			t.Logf("Orbit's log:\n%s", log)
		}
	})
	e.until("Orbit", func() bool {
		select {
		case <-ended:
			t.Fatalf("Orbit stopped:\n%s", log)
		default:
		}
		st, _ := e.try("pixel", "POST", "/api/report", `{"id":"pixel","name":"Pixel","kind":"phone","liveCalls":true}`)
		return st == 200
	})
	e.phone("old", "POST", "/api/report", `{"id":"old","name":"Old phone","kind":"phone"}`, 200)
	return log
}

// lanIP is the script's network address; without it this would be somebody's real computer.
func (e *liveE2E) lanIP() string {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if strings.HasPrefix(a.String(), e2eIP+"/") {
			return e2eIP
		}
	}
	e.t.Fatalf("no %s here: run testdata/livecall-e2e.sh", e2eIP)
	return ""
}

func (e *liveE2E) until(what string, ok func() bool) {
	e.t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			e.t.Fatalf("%s didn't come", what)
		}
	}
}

// want: text has all parts.
func (e *liveE2E) want(text string, parts ...string) {
	e.t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			e.t.Fatalf("no %q in %q", p, text)
		}
	}
}

// ---- the phones ----------------------------------------------------------------------------------------------------

func (e *liveE2E) try(who, method, path, body string) (int, []byte) {
	r, _ := http.NewRequest(method, e.url+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+e.token[who])
	res, err := e.http.Do(r)
	if err != nil {
		return 0, []byte(err.Error())
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func (e *liveE2E) phone(who, method, path, body string, code int) []byte {
	e.t.Helper()
	st, b := e.try(who, method, path, body)
	if st != code {
		e.t.Fatalf("%s: %s %s: %d %s", who, method, path, st, b)
	}
	return b
}

type e2eRing struct {
	ID              string
	Priority, Alarm bool
	Live            struct {
		ID, Topic string
		Quiet     bool
	}
}

// ring waits for the next agent_call in a phone's inbox (reading it empties it).
func (e *liveE2E) ring(who string) (out e2eRing) {
	e.t.Helper()
	e.until("a ring on "+who, func() bool {
		var in struct{ Msgs []model.Msg }
		json.Unmarshal(e.phone(who, "GET", "/api/inbox?wait=1", "", 200), &in)
		found := false
		for _, m := range in.Msgs {
			if m.Type == model.MsgAgentCall {
				out = e2eRing{}
				found = json.Unmarshal(m.Body, &out) == nil
			}
		}
		return found
	})
	return out
}

// line says text as the phone, twice, as after a lost answer.
func (e *liveE2E) line(who, call, text string) {
	e.t.Helper()
	e.sent = append(e.sent, text)
	b, _ := json.Marshal(map[string]any{"cid": config.RandomHex(8), "text": text, "spoken": true})
	for range 2 {
		e.phone(who, "POST", call+"/lines", string(b), 200)
	}
}

type e2eView struct {
	State, EndReason, VoiceBy string
	Quiet                     bool
	Lines                     []struct {
		From, Text string
		Heard      bool
	}
	Doing   *struct{ State, Tool string }
	Pending *struct{ ID string }
}

func (e *liveE2E) view(who, call string) (v e2eView) {
	e.t.Helper()
	if err := json.Unmarshal(e.phone(who, "GET", call, "", 200), &v); err != nil || len(v.Lines) == 0 {
		e.t.Fatalf("the call: %v %+v", err, v)
	}
	return v
}

// message is the state of a question in the inbox.
func (e *liveE2E) message(who, id string) string {
	e.t.Helper()
	b := e.phone(who, "GET", "/api/agent/messages", "", 200)
	m := regexp.MustCompile(`"id":"` + id + `".*?"state":"([a-z]+)"`).FindSubmatch(b)
	if m == nil {
		e.t.Fatalf("no message %s in %s", id, b)
	}
	return string(m[1])
}

// ---- the agent -----------------------------------------------------------------------------------------------------

// agentSays notes what the agent says, to look for it in the files later.
func (e *liveE2E) agentSays(text string) string {
	e.said = append(e.said, text)
	return text
}

func (e *liveE2E) startMCP() {
	t := e.t
	cmd := exec.Command(e.bin, "mcp")
	cmd.Env, cmd.Dir, cmd.Stderr = e.env, e.proj, os.Stderr
	in, err1 := cmd.StdinPipe()
	out, err2 := cmd.StdoutPipe()
	if err := errors.Join(err1, err2, cmd.Start()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		defer time.AfterFunc(10*time.Second, func() { cmd.Process.Kill() }).Stop() // a tool call that still waits
		cmd.Wait()
	})
	e.in = in
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(nil, 4<<20)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil && m["id"] != nil {
				e.out <- m
			}
		}
		close(e.out)
	}()
	fmt.Fprintln(in, initLine)
	<-e.out
}

// tool calls one of Orbit's tools, one at a time.
func (e *liveE2E) tool(name string, args map[string]any) string {
	e.id++
	b, _ := json.Marshal(args)
	fmt.Fprintln(e.in, callLine(e.id, name, string(b)))
	select {
	case m := <-e.out:
		text, isErr := toolText(e.t, m)
		if isErr {
			e.t.Errorf("%s: %s", name, text)
		}
		e.told.WriteString(text + "\n")
		return text
	case <-time.After(60 * time.Second):
		e.t.Errorf("%s gave no answer", name)
		return ""
	}
}

// hook runs `orbit hook` with an event.
func (e *liveE2E) hook(event string, args ...string) (stdout, stderr string, code int) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.bin, args...)
	var out, errs bytes.Buffer
	cmd.Env, cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = e.env, e.proj, strings.NewReader(event), &out, &errs
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		e.t.Errorf("hook: %v", err)
		return "", "", -1
	}
	if code = cmd.ProcessState.ExitCode(); code == 2 {
		e.told.WriteString(errs.String())
	}
	return out.String(), errs.String(), code
}

func (e *liveE2E) prompt() {
	e.hook(`{"hook_event_name":"UserPromptSubmit","session_id":"s1","cwd":"`+e.proj+`","prompt":"fix the login page"}`, "hook")
}

// toolHook: the agent ran a command; what its PostToolUse hook tells it.
func (e *liveE2E) toolHook() string {
	e.t.Helper()
	out, errs, code := e.hook(`{"hook_event_name":"PostToolUse","session_id":"s1","cwd":"`+e.proj+`","tool_name":"Bash","tool_input":{"command":"ls"},"tool_response":{"stdout":"a"}}`, "hook")
	if code != 0 {
		e.t.Fatalf("PostToolUse: %d %s", code, errs)
	}
	e.told.WriteString(out)
	return out
}
