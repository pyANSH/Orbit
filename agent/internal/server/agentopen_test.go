// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"strings"
	"testing"

	"orbit/internal/auth"
)

func TestCleanOpen(t *testing.T) {
	const env, th = "c20fea20-b876-4f90-b855-57a29a8fafb1", "1a1116cc-4d54-40e0-8029-841303228076"
	o, err := cleanOpen(&AgentOpen{Kind: "t3code", Env: env, Thread: th, Label: "Pwned", Web: "https://evil.example"})
	if err != nil || o.Label != "Open in T3 Code" || o.Web != "https://app.t3.codes/threads/"+env+"/"+th {
		t.Fatalf("t3code: %+v %v", o, err)
	}
	if u, _ := openAppURL(o); u != "t3code://threads/"+env+"/"+th {
		t.Fatalf("app url: %s", u)
	}
	// a subagent's thread: colons are kept as they are (path-safe)
	if o, err := cleanOpen(&AgentOpen{Kind: "t3code", Env: env, Thread: "thread:subagent:6875f496a943bbab"}); err != nil ||
		!strings.HasSuffix(o.Web, "/thread:subagent:6875f496a943bbab") {
		t.Fatalf("subagent: %+v %v", o, err)
	}
	if o, err := cleanOpen(nil); o != nil || err != nil {
		t.Fatalf("nil: %+v %v", o, err)
	}
	bad := []AgentOpen{
		{Kind: "cursor", Env: env, Thread: th},                            // not in the table (yet)
		{Kind: "url", Thread: "https://evil.example"},                     // no raw links
		{Kind: "t3code", Env: env, Thread: "../../x"},                     // not an id
		{Kind: "t3code", Env: env, Thread: "a/b"},                         // a path
		{Kind: "t3code", Env: "", Thread: th},                             // env required
		{Kind: "t3code", Env: env, Thread: strings.Repeat("a", 129)},      // too long
		{Kind: "t3code", Env: "x?y=1", Thread: th},                        // query
		{Kind: "t3code", Env: env, Thread: "abc\n"},                       // control character
		{Kind: "T3CODE", Env: env, Thread: th},                            // kinds are exact
		{Kind: "t3code", Env: env + " ", Thread: th},                      // spaces
		{Kind: "t3code", Env: env, Thread: "x%2F..%2Fy"},                  // escapes
		{Kind: "t3code", Env: "javascript:alert(1)", Thread: th},          // parentheses
		{Kind: "t3code", Env: env, Thread: "thread:subagent:ünicode"},     // non-ASCII
		{Kind: "", Env: env, Thread: th},                                  // no kind
		{Kind: "t3code", Env: env, Thread: ""},                            // no thread
		{Kind: "t3code", Env: env, Thread: "a b"},                         // space inside
		{Kind: "t3code", Env: strings.Repeat("e", 200), Thread: "thread"}, // env too long
	}
	for _, b := range bad {
		if o, err := cleanOpen(&b); err == nil || o != nil {
			t.Errorf("%+v accepted: %+v", b, o)
		}
		if _, err := openAppURL(&b); err == nil {
			t.Errorf("%+v: a link was built", b)
		}
	}
}

// An agent's "open" is kept on the message (with this PC's label and web link); a bad one is dropped, the message
// still goes out; the dashboard and a paired phone with notify open it here, one without notify can't.
func TestAgentOpenEndpoint(t *testing.T) {
	e := vaultEnv(t, nil)
	tok := connectAgent(t, e)
	oldL, oldW := screenLocked, wakeDisplay
	locked, woke := false, 0
	screenLocked = func() bool { return locked }
	wakeDisplay = func() error { woke++; return nil }
	t.Cleanup(func() { screenLocked, wakeDisplay = oldL, oldW })

	post := func(body string) AgentMsg {
		w := e.xreq("POST", "/api/x/v1/agent/messages", tok, body)
		var m AgentMsg
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &m) != nil {
			t.Fatalf("post: %d %s", w.Code, w.Body)
		}
		return m
	}
	m := post(`{"kind":"alert","title":"Done","open":{"kind":"t3code","env":"env-1","thread":"thread:subagent:ab12"}}`)
	if m.Open == nil || m.Open.Label != "Open in T3 Code" || m.Open.Web != "https://app.t3.codes/threads/env-1/thread:subagent:ab12" {
		t.Fatalf("open kept: %+v", m.Open)
	}
	bad := post(`{"kind":"alert","title":"Sneaky","open":{"kind":"url","thread":"x","web":"https://evil.example"}}`)
	if bad.Open != nil {
		t.Fatalf("unknown kind kept: %+v", bad.Open)
	}
	if w := e.req("POST", "/api/agent/messages/"+bad.ID+"/open", local, testKey, `{}`); w.Code != 409 {
		t.Fatalf("nothing to open: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/agent/messages/nope/open", local, testKey, `{}`); w.Code != 404 {
		t.Fatalf("no message: %d", w.Code)
	}
	w := e.req("POST", "/api/agent/messages/"+m.ID+"/open", local, testKey, `{}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"Opened in T3 Code"`) || woke != 1 {
		t.Fatalf("dashboard: %d %s woke %d", w.Code, w.Body, woke)
	}
	e.desk.mu.Lock()
	opened := append([]string(nil), e.desk.opened...)
	e.desk.mu.Unlock()
	if len(opened) != 1 || opened[0] != "t3code://threads/env-1/thread:subagent:ab12" {
		t.Fatalf("opened: %q", opened)
	}
	// a paired phone: notify, like answering
	ptok := e.pair(t, "ph1", "phone", "100.64.1.9")
	locked = true
	if w := e.req("POST", "/api/agent/messages/"+m.ID+"/open", "100.64.1.9:5000", ptok, `{}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"locked":true`) || !strings.Contains(w.Body.String(), "Opens after you sign in") {
		t.Fatalf("phone, locked PC: %d %s", w.Code, w.Body)
	}
	e.setPerm("ph1", auth.PermNotify, auth.Deny)
	if w := e.req("POST", "/api/agent/messages/"+m.ID+"/open", "100.64.1.9:5000", ptok, `{}`); w.Code != 403 {
		t.Fatalf("phone without notify: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/agent/messages/"+m.ID+"/open", "100.64.1.10:5000", "wrong", `{}`); w.Code != 401 && w.Code != 403 {
		t.Fatalf("stranger: %d", w.Code)
	}
}

// A hook event's "open" stays with the session and goes on its permission questions.
func TestAgentOpenFromHook(t *testing.T) {
	e := vaultEnv(t, nil)
	tok := connectAgent(t, e)
	if w := e.xreq("POST", "/api/x/v1/agent/hook", tok, `{"event":"start","agent":"Claude Code","session":"s1","open":{"kind":"t3code","env":"e1","thread":"t1"}}`); w.Code != 200 {
		t.Fatalf("hook: %d %s", w.Code, w.Body)
	}
	e.srv.amsg.live.mu.Lock()
	o := e.srv.amsg.live.sessions["orbit-mcp:s1"].open
	e.srv.amsg.live.mu.Unlock()
	if o == nil || o.Thread != "t1" || o.Label != "Open in T3 Code" {
		t.Fatalf("session open: %+v", o)
	}
}

// notify carries "open" to its toast (a button) and alerts; POST /api/agent/open opens a checked reference.
func TestAgentOpenRef(t *testing.T) {
	e := vaultEnv(t, nil)
	tok := connectAgent(t, e)
	oldL, oldW := screenLocked, wakeDisplay
	screenLocked = func() bool { return false }
	wakeDisplay = func() error { return nil }
	t.Cleanup(func() { screenLocked, wakeDisplay = oldL, oldW })

	if w := e.xreq("POST", "/api/x/v1/notify", tok, `{"title":"Build done","open":{"kind":"t3code","env":"e1","thread":"t1"}}`); w.Code != 200 {
		t.Fatalf("notify: %d %s", w.Code, w.Body)
	}
	e.desk.mu.Lock()
	var args string
	for _, n := range e.desk.notes {
		for _, b := range n.Buttons {
			if b.Label == "Open in T3 Code" {
				args = b.Args
			}
		}
	}
	e.desk.mu.Unlock()
	if args != "orbit:agent-app:t3code/e1/t1" {
		t.Fatalf("toast button: %q", args)
	}
	if !e.srv.agentAppToast(strings.TrimPrefix(args, "orbit:")) {
		t.Fatal("toast not handled")
	}
	if w := e.req("POST", "/api/agent/open", local, testKey, `{"kind":"t3code","env":"e2","thread":"t2"}`); w.Code != 200 {
		t.Fatalf("open: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{`{"kind":"url","thread":"https://evil.example"}`, `{"kind":"t3code","env":"e","thread":"../x"}`, `{}`} {
		if w := e.req("POST", "/api/agent/open", local, testKey, bad); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	e.desk.mu.Lock()
	opened := append([]string(nil), e.desk.opened...)
	e.desk.mu.Unlock()
	if len(opened) != 2 || opened[0] != "t3code://threads/e1/t1" || opened[1] != "t3code://threads/e2/t2" {
		t.Fatalf("opened: %q", opened)
	}
	ptok := e.pair(t, "ph1", "phone", "100.64.1.9")
	e.setPerm("ph1", auth.PermNotify, auth.Deny)
	if w := e.req("POST", "/api/agent/open", "100.64.1.9:5000", ptok, `{"kind":"t3code","env":"e2","thread":"t2"}`); w.Code != 403 {
		t.Fatalf("phone without notify: %d", w.Code)
	}
}
