// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"io"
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

// liveOrbit is an Orbit with one live call "c1", as far as `Orbit mcp` and the hooks see it.
type liveOrbit struct {
	mu     sync.Mutex
	open   string           // the answer to opening one ("" = the call rings)
	openSt int              // … with this status
	call   map[string]any   // the call now
	takes  []map[string]any // what the next requests hand over, one each (a nil one: nothing yet)
	ackSt  []int            // the answers to the next acknowledgements (then 200)
	sayEnd bool             // call_say comes too late
	slow   int              // this many call_say requests give no answer in time
	log    []string         // what was asked, in order
	bodies map[string][]map[string]any
	query  []string // the wake requests' queries
}

func (f *liveOrbit) take() map[string]any {
	if len(f.takes) == 0 {
		return nil
	}
	t := f.takes[0]
	f.takes = f.takes[1:]
	return t
}

func (f *liveOrbit) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	write := func(st int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(st)
		json.NewEncoder(w).Encode(v)
	}
	if r.Header.Get("Authorization") != "Bearer orbx_ok" {
		write(401, map[string]string{"error": "unauthorized"})
		return
	}
	var in map[string]any
	if b, _ := io.ReadAll(r.Body); len(b) > 0 {
		json.Unmarshal(b, &in)
	}
	step := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/x/v1/agent/")
	f.log = append(f.log, step)
	if f.bodies == nil {
		f.bodies = map[string][]map[string]any{}
	}
	f.bodies[step] = append(f.bodies[step], in)
	answer := func() {
		out := map[string]any{"call": f.call}
		if t := f.take(); t != nil {
			out["take"] = t
		}
		write(200, out)
	}
	switch step {
	case "POST live":
		if f.open != "" {
			write(f.openSt, json.RawMessage(f.open))
			return
		}
		write(200, map[string]any{"call": f.call})
	case "GET live/c1":
		if len(f.takes) == 0 && r.URL.Query().Get("wait") != "0" { // a short long poll
			f.mu.Unlock()
			time.Sleep(20 * time.Millisecond)
			f.mu.Lock()
		}
		answer()
	case "POST live/c1/say":
		if f.slow > 0 {
			f.slow--
			f.mu.Unlock()
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
			f.mu.Lock()
			return
		}
		if f.sayEnd {
			write(409, map[string]string{"error": "the call has ended"})
			return
		}
		write(200, map[string]any{"call": f.call})
	case "POST live/c1/end":
		f.call["state"], f.call["endReason"] = "ended", "agent"
		answer()
	case "POST live/ack":
		st := 200
		if len(f.ackSt) > 0 {
			st, f.ackSt = f.ackSt[0], f.ackSt[1:]
		}
		write(st, map[string]any{"ok": st == 200})
	case "POST hook":
		out := map[string]any{"shown": "none", "presence": "Orbithread: the user left the PC."}
		if in["live"] == true {
			if t := f.take(); t != nil {
				out["live"] = t
			}
		}
		write(200, out)
	case "GET wake":
		f.query = append(f.query, r.URL.RawQuery)
		if t := f.take(); t != nil {
			if t["state"] == nil {
				t = map[string]any{"state": "live", "take": t}
			}
			write(200, t)
			return
		}
		write(200, map[string]any{"state": "none"})
	default:
		write(404, map[string]string{"error": "no such live call"})
	}
}

func words(ended string, texts ...string) map[string]any {
	lines := []map[string]any{}
	for i, t := range texts {
		lines = append(lines, map[string]any{"seq": i + 2, "text": t, "by": "Pixel", "spoken": i == 0})
	}
	return map[string]any{"lease": "l1", "call": "c1", "lines": lines, "ended": ended}
}

func newLiveOrbit(t *testing.T, state string) (*liveOrbit, *mcpOrbit) {
	t.Helper()
	f := &liveOrbit{call: map[string]any{"id": "c1", "state": state, "mode": "voice", "joined": state == "live" || state == "text"}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"`+srv.URL+`","pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
	o := newMCPOrbit(dir)
	o.poll, o.wait = 10*time.Millisecond, time.Second
	saveToken(t, o, "orbx_ok")
	first, invite, retry, ack := liveFirstWords, liveInviteWait, liveAckRetry, liveAckFor
	liveFirstWords, liveInviteWait, liveAckRetry, liveAckFor = 100*time.Millisecond, 100*time.Millisecond, 5*time.Millisecond, time.Second
	t.Cleanup(func() { liveFirstWords, liveInviteWait, liveAckRetry, liveAckFor = first, invite, retry, ack })
	return f, o
}

func (f *liveOrbit) count(step string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.log {
		if s == step {
			n++
		}
	}
	return n
}

const liveArgs = `{"topic":"Login page","opening":"Hi, it's about the login page.","reason":"Two choices"}`

// What each tool tells the agent, state by state.
func TestLiveCallTools(t *testing.T) {
	ended := func(reason string, joined bool) func(*liveOrbit) {
		return func(f *liveOrbit) { f.call["state"], f.call["endReason"], f.call["joined"] = "ended", reason, joined }
	}
	for _, tc := range []struct {
		name, state string
		do          func(f *liveOrbit)
		tool, args  string
		want        string // parts, by |
		not         string
		isErr       bool
	}{
		{"picked up and spoke", "live", func(f *liveOrbit) { f.takes = []map[string]any{nil, words("", "use Google", "and keep email")} }, "live_call", liveArgs,
			`The call is open, by voice (call_id "c1")|- (spoken, Pixel) use Google|- (typed, Pixel) and keep email|act on it|doesn't approve any permission prompt`, "", false},
		{"picked up, silent", "live", nil, "live_call", liveArgs, `by voice (call_id "c1")`, "user said", false},
		{"text", "text", func(f *liveOrbit) { f.call["why"] = "silent" }, "live_call", liveArgs, `open as a text chat (call_id "c1"), because their phone is on Silent|write normally`, "", false},
		{"an invitation", "ringing", func(f *liveOrbit) { f.call["quiet"], f.call["why"] = true, "dnd" }, "live_call", liveArgs,
			`hasn't joined yet (call_id "c1")|Do Not Disturb|call_listen`, "", false},
		{"missed", "ended", ended("missed", false), "live_call", liveArgs, "Nobody picked up", "c1", false},
		{"declined", "ended", ended("user", false), "live_call", liveArgs, "declined|Don't call again right away", "", false},
		{"an old app", "text", func(f *liveOrbit) { f.call["limited"] = true; f.takes = []map[string]any{words("", "yes")} }, "live_call", liveArgs, "can't show a live call|yes", "", false},
		{"may not ring", "", func(f *liveOrbit) {
			f.openSt, f.open = 200, `{"call":null,"message":{"id":"m7","kind":"question","state":"open","notCalled":"Call limit reached."}}`
		}, "live_call", liveArgs, `call limit reached|ordinary question|get_answer (id "m7")`, "", false},
		{"quiet", "", func(f *liveOrbit) {
			f.openSt, f.open = 200, `{"call":null,"message":{"id":"m7","kind":"question","state":"open","quiet":true}}`
		}, "live_call", liveArgs, `Not called.|get_answer (id "m7")`, "", false},
		{"one open already", "", func(f *liveOrbit) { f.openSt, f.open = 409, `{"error":"Another live call is open (Codex)."}` }, "live_call", liveArgs, "Not called. Another live call is open (Codex).", "", false},
		{"switched off", "", func(f *liveOrbit) {
			f.openSt, f.open = 403, `{"error":"The user switched off live calls (Settings → AI agents).","setting":"agents.liveCalls"}`
		}, "live_call", liveArgs, "switched off live calls", "", true},
		{"an older Orbit", "", func(f *liveOrbit) { f.openSt, f.open = 404, `{"error":"not found"}` }, "live_call", liveArgs, "too old|call_me", "", true},
		{"no opening", "live", nil, "live_call", `{"topic":"x","opening":" ","reason":"y"}`, "required", "", true},
		{"say", "live", nil, "call_say", `{"call_id":"c1","text":"Done."}`, "Said. The call is open, by voice", "said nothing", false},
		{"say and wait", "live", func(f *liveOrbit) { f.takes = []map[string]any{nil, nil, words("", "go on")} }, "call_say", `{"call_id":"c1","text":"Shall I?","wait":5}`, "Said.|(spoken, Pixel) go on", "", false},
		{"say, nothing comes", "live", nil, "call_say", `{"call_id":"c1","text":"Shall I?","wait":1}`, "Said. The user said nothing yet.", "", false},
		{"say too late", "ended", func(f *liveOrbit) {
			ended("user", true)(f)
			f.sayEnd, f.takes = true, []map[string]any{words("user", "push it, bye")}
		}, "call_say", `{"call_id":"c1","text":"Hello?","wait":60}`, "Not said: the call has ended.|the user hung up|push it, bye|act on it", "answer in the call", false},
		{"unknown call", "live", nil, "call_say", `{"call_id":"zz","text":"Hello?"}`, "No such live call", "", true},
		{"listen", "live", func(f *liveOrbit) { f.takes = []map[string]any{nil, words("", "blue")} }, "call_listen", `{"call_id":"c1"}`, "(spoken, Pixel) blue", "said nothing", false},
		{"listen, nothing", "live", nil, "call_listen", `{"call_id":"c1","wait":1}`, "The user said nothing yet.", "", false},
		{"listen, hung up", "ended", func(f *liveOrbit) { ended("user", true)(f); f.takes = []map[string]any{words("user")} }, "call_listen", `{"call_id":"c1"}`, "The call has ended: the user hung up.", "call_say", false},
		{"end", "live", func(f *liveOrbit) { f.takes = []map[string]any{words("agent", "one more thing")} }, "call_end", `{"call_id":"c1","closing":"Bye."}`, "you hung up|one more thing|act on it", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, o := newLiveOrbit(t, tc.state)
			if tc.do != nil {
				tc.do(f)
			}
			text, isErr := toolText(t, session(t, o, initLine, callLine(1, tc.tool, tc.args))["1"])
			for _, want := range strings.Split(tc.want, "|") {
				if !strings.Contains(text, want) {
					t.Errorf("no %q in %q", want, text)
				}
			}
			if isErr != tc.isErr || tc.not != "" && strings.Contains(text, tc.not) {
				t.Errorf("error %v: %q", isErr, text)
			}
			if len(f.takes) != 0 {
				t.Errorf("not taken: %v", f.takes)
			}
		})
	}
}

// What the open request says: who calls, and never the priority of a call_me.
func TestLiveCallOpenRequest(t *testing.T) {
	f, o := newLiveOrbit(t, "live")
	session(t, o, initLine, callLine(1, "live_call", liveArgs))
	in := f.bodies["POST live"][0]
	if in["topic"] != "Login page" || in["agent"] != "Claude Code" || in["session"] == nil || in["sayId"] == nil || in["kind"] != nil || in["priority"] != nil {
		t.Fatalf("%v", in)
	}
}

// Words are told only once Orbit has the acknowledgement; refused ones come again, and a lost answer is asked for again.
func TestLiveCallAckFirst(t *testing.T) {
	f, o := newLiveOrbit(t, "live")
	f.takes = []map[string]any{words("", "too late"), words("", "in time")}
	f.ackSt = []int{409, 503, 200}
	text, _ := toolText(t, session(t, o, initLine, callLine(1, "call_listen", `{"call_id":"c1","wait":5}`))["1"])
	if strings.Contains(text, "too late") || !strings.Contains(text, "in time") || f.count("POST live/ack") != 3 {
		t.Fatalf("%q %v", text, f.log)
	}
}

// An answer that got lost: the line goes out again under the same id, so the user reads it once.
func TestLiveCallSayRetry(t *testing.T) {
	old := mcpReqTimeout
	mcpReqTimeout = 200 * time.Millisecond
	t.Cleanup(func() { mcpReqTimeout = old })
	f, o := newLiveOrbit(t, "live")
	f.slow = 1
	text, isErr := toolText(t, session(t, o, initLine, callLine(1, "call_say", `{"call_id":"c1","text":"Done."}`))["1"])
	says := f.bodies["POST live/c1/say"]
	if isErr || !strings.HasPrefix(text, "Said.") || len(says) != 2 || says[0]["sayId"] == nil || says[0]["sayId"] != says[1]["sayId"] {
		t.Fatalf("%q %v", text, says)
	}
}

// A tool call the agent cancelled: words acknowledged already come with the next answer, others go back.
func TestLiveCallCancelled(t *testing.T) {
	f, o := newLiveOrbit(t, "live")
	s := newMCPServer(o, io.Discard)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := s.liveDone(ctx, "state", "the words"); !strings.Contains(got, "the words") {
		t.Fatal(got)
	}
	got, err := s.callListen(context.Background(), json.RawMessage(`{"call_id":"c1","wait":200}`))
	if err != nil || strings.Count(got, "the words") != 1 || strings.Contains(got, "nothing yet") {
		t.Fatalf("%q %v", got, err)
	}
	if got, _ = s.callListen(context.Background(), json.RawMessage(`{"call_id":"c1","wait":0}`)); strings.Contains(got, "the words") {
		t.Fatalf("twice: %q", got)
	}
	if w, heard := s.liveHear(ctx, &liveWords{Lease: "l1", Call: "c1"}); w != "" || heard || f.count("POST live/ack") != 0 {
		t.Fatal("acknowledged for nobody")
	}
}

// The hook of a tool hands the words over with the presence note: acknowledged first. Not through a subagent, a
// refused lease or an event that can't tell the agent.
func TestLiveCallHook(t *testing.T) {
	parse := func(s string) hookPost {
		h, err := parseClaudeHook([]byte(s))
		ev, ok := claudeEvent(h)
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", s, ok, err)
		}
		return ev
	}
	const tool = `{"hook_event_name":"PostToolUse","session_id":"s","tool_name":"Bash","cwd":"/p","tool_input":{"command":"ls"}`
	f, o := newLiveOrbit(t, "live")
	f.takes = []map[string]any{words("", "make it blue")}
	out := string(deliverHook(context.Background(), o, parse(tool+`}`), nil))
	if !strings.Contains(out, "the user left the PC.") || !strings.Contains(out, "make it blue") || !strings.Contains(out, `"hookEventName":"PostToolUse"`) ||
		strings.Join(f.log, "|") != "POST hook|POST live/ack" {
		t.Fatalf("%s %v", out, f.log)
	}
	f.takes, f.ackSt = []map[string]any{words("", "gone back")}, []int{409}
	if out = string(deliverHook(context.Background(), o, parse(tool+`}`), nil)); strings.Contains(out, "gone back") || !strings.Contains(out, "left the PC") {
		t.Fatal(out)
	}
	f.takes = []map[string]any{words("", "not for you")}
	for _, ev := range []string{tool + `,"agent_id":"sub1"}`, `{"hook_event_name":"UserPromptSubmit","session_id":"s","cwd":"/p","prompt":"hi"}`} {
		if out = string(deliverHook(context.Background(), o, parse(ev), nil)); strings.Contains(out, "not for you") || len(f.takes) != 1 {
			t.Fatalf("%s: %s", ev, out)
		}
	}
}

// The wake hook: waits while the call is open, acknowledges, and returns what wakes the agent.
func TestLiveCallWakeHook(t *testing.T) {
	f, o := newLiveOrbit(t, "live")
	open := map[string]any{"state": "open", "live": true}
	f.takes = []map[string]any{open, words("", "lost"), open, words("", "and push")}
	f.ackSt = []int{409}
	got := hookWakeLive(context.Background(), o, 4242, "s 1", true)
	if !strings.HasPrefix(got, liveHead+"c1: the user said:") || !strings.Contains(got, "and push") || strings.Contains(got, "lost") {
		t.Fatalf("%q", got)
	}
	if q := f.query; len(q) != 4 || !strings.Contains(q[0], "live=only&session=s+1&waiter=") || !strings.HasSuffix(q[0], "&first=1") || strings.Contains(q[1], "first") {
		t.Fatalf("%v", q)
	}
	if line, id, woke := talkPrompt(wokenPrompt(got)); line != "the live call goes on" || id != "" || !woke { // its words stay out of the session's view
		t.Fatalf("%q %q %v", line, id, woke)
	}
	if _, _, woke := talkPrompt("what is an Orbithread live call c1?"); woke {
		t.Fatal("the user's own prompt")
	}
	f.takes = []map[string]any{words("user")}
	if got = hookWakeLive(context.Background(), o, 4242, "s", false); !strings.Contains(got, "the user hung up") || !strings.Contains(f.query[4], "live=1") {
		t.Fatalf("%q", got)
	}
	if got = hookWakeLive(context.Background(), o, 4242, "s", false); got != "" {
		t.Fatalf("nothing: %q", got)
	}
}
