// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
)

// A question with options takes a typed answer too, unless the agent says allowText false (the call screen's
// "Type an answer").
func TestAgentTypedAnswerDefault(t *testing.T) {
	e := vaultEnv(t, nil)
	tok := connectAgent(t, e)
	w := e.xreq("POST", "/api/x/v1/agent/messages", tok, `{"kind":"question","title":"Pick one","options":["A","B"]}`)
	var m AgentMsg
	json.Unmarshal(w.Body.Bytes(), &m)
	if w.Code != 200 || !m.AllowText {
		t.Fatalf("question: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/agent/messages/"+m.ID+"/answer", local, testKey, `{"answer":"Neither, wait for me"}`); w.Code != 200 {
		t.Fatalf("typed answer: %d %s", w.Code, w.Body)
	}
}

func TestAgentMessages(t *testing.T) {
	e := vaultEnv(t, nil)
	tok := connectAgent(t, e)
	post := func(body string) (int, AgentMsg) {
		w := e.xreq("POST", "/api/x/v1/agent/messages", tok, body)
		var m AgentMsg
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	// a report lands in the vault
	code, rep := post(`{"kind":"report","agent":"Claude Code","title":"Billing refactor","body":"All **312** tests pass.","level":"success"}`)
	if code != 200 || rep.Note == "" || !strings.HasPrefix(rep.Note, "Agents/Reports/") {
		t.Fatalf("report: %d %+v", code, rep)
	}
	if w := e.req("GET", "/api/vault/note?path="+url.QueryEscape(rep.Note), local, testKey, ""); !strings.Contains(w.Body.String(), "agent-report") {
		t.Fatalf("report note: %s", w.Body)
	}
	// no calling out of the blue
	if code, _ := post(`{"kind":"alert","title":"Prod is down","urgent":true}`); code != 400 {
		t.Fatalf("direct urgent: %d", code)
	}
	// a question: the agent waits, the user answers on the dashboard
	code, q := post(`{"kind":"question","title":"Deploy now?","options":["Yes","No"],"allowText":false,"timeout":60}`)
	if code != 200 || q.State != "open" || q.AllowText {
		t.Fatalf("question: %d %+v", code, q)
	}
	done := make(chan AgentMsg)
	go func() {
		w := e.xreq("GET", "/api/x/v1/agent/messages/"+q.ID+"?wait=5", tok, "")
		var m AgentMsg
		json.Unmarshal(w.Body.Bytes(), &m)
		done <- m
	}()
	time.Sleep(50 * time.Millisecond)
	if w := e.req("POST", "/api/agent/messages/"+q.ID+"/answer", local, testKey, `{"answer":"Maybe"}`); w.Code != 409 {
		t.Fatalf("not an option: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/agent/messages/"+q.ID+"/answer", local, testKey, `{"answer":"Yes"}`); w.Code != 200 {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	select {
	case m := <-done:
		if m.State != "answered" || m.Answer != "Yes" {
			t.Fatalf("waited: %+v", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the long poll didn't wake")
	}
	if w := e.req("POST", "/api/agent/messages/"+q.ID+"/answer", local, testKey, `{"answer":"No"}`); w.Code != 409 {
		t.Fatalf("answered twice: %d", w.Code)
	}
	// the inbox lists them, newest first; a phone with notify can answer too
	w := e.req("GET", "/api/agent/messages", local, testKey, "")
	var inbox struct {
		Messages []AgentMsg
		Unread   int
	}
	json.Unmarshal(w.Body.Bytes(), &inbox)
	if len(inbox.Messages) != 2 || inbox.Messages[0].ID != q.ID || inbox.Unread != 1 {
		t.Fatalf("inbox: %s", w.Body)
	}
	_, q2 := post(`{"kind":"question","title":"Name?"}`)
	ptok := e.pair(t, "ph1", "phone", "100.64.1.9")
	if w := e.req("POST", "/api/agent/messages/"+q2.ID+"/answer", "100.64.1.9:5000", ptok, `{"answer":"Orbithread"}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"answeredBy":"Dev ph1"`) {
		t.Fatalf("phone answer: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/agent/messages/read", local, testKey, `{}`); w.Code != 200 {
		t.Fatal(w.Code)
	}
	// it survives a restart (kept on disk)
	e.srv.amsg = agentMsgs{}
	if w := e.req("GET", "/api/agent/messages", local, testKey, ""); !strings.Contains(w.Body.String(), `"unread":0`) || !strings.Contains(w.Body.String(), "Billing refactor") {
		t.Fatalf("reloaded: %s", w.Body)
	}
}

func TestAgentCallEscalation(t *testing.T) {
	idle := time.Hour
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	e := vaultEnv(t, func(o *Options) {
		o.UserIdle = func() time.Duration { return idle }
		o.Now = func() time.Time { return now }
	})
	tok := connectAgent(t, e)
	post := func() AgentMsg {
		w := e.xreq("POST", "/api/x/v1/agent/messages", tok, `{"kind":"question","title":"Roll back prod?","options":["Yes","No"],"timeout":3600}`)
		var q AgentMsg
		json.Unmarshal(w.Body.Bytes(), &q)
		return q
	}
	q := post()
	call := func(id, body string) (int, string) {
		w := e.xreq("POST", "/api/x/v1/agent/messages/"+id+"/call", tok, body)
		return w.Code, w.Body.String()
	}
	// a call is a priority call by default, right away
	if code, b := call(q.ID, `{"reason":"prod down"}`); code != 200 || !strings.Contains(b, `"call":"priority"`) || !strings.Contains(b, `"rings":1`) ||
		!strings.Contains(b, `"callReason":"prod down"`) {
		t.Fatalf("call right away: %d %s", code, b)
	}
	now = now.Add(3 * time.Minute)
	if code, b := call(q.ID, `{}`); code != 409 || !strings.Contains(b, "Too soon") || !strings.Contains(b, "Next ring possible at 10:10 (in 7 min).") ||
		!strings.Contains(b, "wait for the answer with get_answer") { // alarm mode off: once more, 10 minutes after the first ring
		t.Fatalf("called again: %d %s", code, b)
	}
	// priority false asks for a normal call; the user's "priority calls" switch off makes every call normal
	q2 := post()
	if code, b := call(q2.ID, `{"priority":false}`); code != 200 || !strings.Contains(b, `"call":"call"`) {
		t.Fatalf("normal call: %d %s", code, b)
	}
	// two calls in 10 minutes at most
	q3 := post()
	if code, b := call(q3.ID, `{}`); code != 409 || !strings.Contains(b, "Call limit reached: Orbithread allows 2 calls in 10 minutes") ||
		!strings.Contains(b, "Next call possible at 10:10 (in 7 min).") || !strings.Contains(b, `"nextCallAt":"2026-11-14T10:10:00Z"`) {
		t.Fatalf("third call in 10 min: %d %s", code, b)
	}
	now = now.Add(10 * time.Minute)
	e.cfg.Update(func(c *config.Config) error { c.AgentCalls.PriorityOff = true; return nil })
	if code, b := call(q3.ID, `{"priority":true}`); code != 200 || !strings.Contains(b, `"call":"call"`) {
		t.Fatalf("priority off: %d %s", code, b)
	}
	e.cfg.Update(func(c *config.Config) error { c.AgentCalls.PriorityOff = false; return nil })
	// four an hour
	q4 := post()
	if code, b := call(q4.ID, `{}`); code != 200 {
		t.Fatalf("fourth call: %d %s", code, b)
	}
	now = now.Add(11 * time.Minute)
	q5 := post()
	if code, b := call(q5.ID, `{}`); code != 409 || !strings.Contains(b, "4 calls an hour") || !strings.Contains(b, "Next call possible at 11:00 (in 36 min).") {
		t.Fatalf("fifth call in an hour: %d %s", code, b)
	}
	// a message posted another way (an older Orbit's extension, or before owners were recorded) isn't the agents'
	e.srv.amsg.mu.Lock()
	e.srv.agentFind(q.ID).Ext = ""
	e.srv.amsg.mu.Unlock()
	if w := e.xreq("GET", "/api/x/v1/agent/messages/"+q.ID, tok, ""); w.Code != 404 {
		t.Fatalf("read a message without an owner: %d", w.Code)
	}
	if code, _ := call(q.ID, `{}`); code != 404 {
		t.Fatalf("called about a message without an owner: %d", code)
	}
	if w := e.xreq("GET", "/api/x/v1/agent/messages/"+q2.ID, tok, ""); w.Code != 200 || !strings.Contains(w.Body.String(), q2.ID) {
		t.Fatalf("the owner's read: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/agent/messages", local, testKey, ""); w.Code != 200 || !strings.Contains(w.Body.String(), q.ID) {
		t.Fatalf("dashboard list: %d %s", w.Code, w.Body)
	}
	if w := e.req("PUT", "/api/agent/settings", local, testKey, `{"calls":false}`); !strings.Contains(w.Body.String(), `"calls":false`) {
		t.Fatalf("settings: %s", w.Body)
	}
	if code, b := call(q5.ID, `{}`); code != 409 || !strings.Contains(b, "switched off calls") {
		t.Fatalf("calls off: %d %s", code, b)
	}
}

func TestAgentCallDirectAndBypass(t *testing.T) {
	idle := time.Hour
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	e := vaultEnv(t, func(o *Options) {
		o.UserIdle = func() time.Duration { return idle }
		o.Now = func() time.Time { return now }
	})
	tok := connectAgent(t, e)
	// a direct call: the question rings right away, as a priority call
	w := e.xreq("POST", "/api/x/v1/agent/messages", tok, `{"kind":"question","title":"Deploy?","options":["Yes","No"],"call":true,"reason":"blocked"}`)
	var q AgentMsg
	json.Unmarshal(w.Body.Bytes(), &q)
	if w.Code != 200 || q.Call != "priority" || q.Rings != 1 || q.Alarm || q.CallReason != "blocked" {
		t.Fatalf("direct call: %d %s", w.Code, w.Body)
	}
	if w := e.xreq("POST", "/api/x/v1/agent/messages", tok, `{"kind":"alert","title":"x","call":true}`); w.Code != 400 {
		t.Fatalf("alert as call: %d", w.Code)
	}
	// alarm mode: the call may ring again every 2 minutes while the user is away
	if w := e.req("PUT", "/api/agent/settings", local, testKey, `{"bypass":true}`); !strings.Contains(w.Body.String(), `"bypass":true`) {
		t.Fatalf("settings: %s", w.Body)
	}
	call := func(body string) (int, AgentMsg, string) {
		w := e.xreq("POST", "/api/x/v1/agent/messages/"+q.ID+"/call", tok, body)
		var m AgentMsg
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m, w.Body.String()
	}
	if code, _, b := call(`{}`); code != 409 || !strings.Contains(b, "Too soon") {
		t.Fatalf("again at once: %d %s", code, b)
	}
	ring := func(i int) {
		t.Helper()
		code, m, b := call(`{}`)
		if code != 200 || m.Rings != i || !m.Alarm || m.Call != "priority" {
			t.Fatalf("ring %d: %d %s", i, code, b)
		}
	}
	for i := 2; i <= 4; i++ {
		now = now.Add(2 * time.Minute)
		ring(i)
	}
	now = now.Add(2 * time.Minute)
	idle = 30 * time.Second
	if code, _, b := call(`{}`); code != 409 || !strings.Contains(b, "at the computer") {
		t.Fatalf("user active: %d %s", code, b)
	}
	idle = time.Hour
	ring(5)
	now = now.Add(2 * time.Minute)
	if code, _, b := call(`{}`); code != 409 || !strings.Contains(b, "rang 5 times, the most Orbithread allows") {
		t.Fatalf("a sixth ring: %d %s", code, b)
	}
	// answered: no more calls
	e.req("POST", "/api/agent/messages/"+q.ID+"/answer", local, testKey, `{"answer":"Yes"}`)
	now = now.Add(5 * time.Minute)
	if code, _, _ := call(`{}`); code != 409 {
		t.Fatalf("after answer: %d", code)
	}
}

// An agent's request to run a tool needs "approve" (asked on this PC when ask-first); a plain question needs only
// notify, and this PC's own dashboard is never asked (PROTOCOL 19.5).
func TestAgentAnswerToolNeedsApprove(t *testing.T) {
	e := newEnv(t, nil)
	ptok := e.pair(t, "ph1", "phone", "100.64.1.9")
	add := func(id, tool string) {
		e.srv.amsg.mu.Lock()
		e.srv.agentLocked()
		e.srv.amsg.list = append(e.srv.amsg.list, &AgentMsg{ID: id, Kind: "question", Agent: "Claude Code", Title: "Allow Bash: rm -rf build?",
			Options: []string{"Allow once", "Deny"}, State: "open", Tool: tool, Created: e.srv.now()})
		e.srv.amsg.mu.Unlock()
	}
	answer := func(id, ip, tok string) *httptest.ResponseRecorder {
		return e.req("POST", "/api/agent/messages/"+id+"/answer", ip, tok, `{"answer":"Allow once"}`)
	}
	add("perm1", "Bash")
	add("plain", "")
	e.setPerm("ph1", auth.PermApprove, auth.Deny)
	if w := answer("perm1", "100.64.1.9:5000", ptok); w.Code != 403 || errorOf(t, w) != "Dev ph1 isn't allowed approving what AI agents ask to run on this PC" {
		t.Fatalf("approve denied: %d %s", w.Code, w.Body)
	}
	if w := answer("plain", "100.64.1.9:5000", ptok); w.Code != 200 {
		t.Fatalf("plain question with notify: %d %s", w.Code, w.Body)
	}
	e.setPerm("ph1", auth.PermApprove, auth.Ask)
	asked := stubConsent(t, false)
	if w := answer("perm1", "100.64.1.9:5000", ptok); w.Code != 403 || *asked != 1 {
		t.Fatalf("ask, refused on this PC: %d, asked %d", w.Code, *asked)
	}
	asked = stubConsent(t, true)
	if w := answer("perm1", "100.64.1.9:5000", ptok); w.Code != 200 || *asked != 1 || !strings.Contains(w.Body.String(), `"answer":"Allow once"`) {
		t.Fatalf("ask, allowed on this PC: %d %s, asked %d", w.Code, w.Body, *asked)
	}
	add("perm2", "Bash")
	if w := answer("perm2", local, testKey); w.Code != 200 || *asked != 1 {
		t.Fatalf("this PC's dashboard: %d %s, asked %d", w.Code, w.Body, *asked)
	}
}
