// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// A form: several questions in one message, answered together; the agent's long poll gets every answer.
func TestAgentForm(t *testing.T) {
	h := newHookEnv(t, 0)
	post := func(body string) (int, AgentMsg) {
		w := h.xreq("POST", "/api/x/v1/agent/messages", h.tok, body)
		var m AgentMsg
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	code, m := post(`{"kind":"question","title":"Release plan","body":"Two things before I ship.","timeout":600,"questions":[
		{"question":"Deploy billing now?","options":["Ship it","Wait"],"allowText":false},
		{"question":"Which region first?","details":"EU has less traffic.","options":["EU","US","US"]},
		{"question":"Anything to tell support?"}]}`)
	if code != 200 || len(m.Questions) != 3 || m.Details != "Two things before I ship." {
		t.Fatalf("post: %d %+v", code, m)
	}
	if q := m.Questions; q[0].AllowText || !q[1].AllowText || len(q[1].Options) != 2 || !q[2].AllowText || q[2].Options != nil {
		t.Fatalf("questions: %+v", q)
	}
	// apps without forms: the first question's buttons, and a body that says what they answer and where the rest is
	if !slices.Equal(m.Options, []string{"Ship it", "Wait"}) || m.AllowText || !strings.Contains(m.Body, "**1. Deploy billing now?**") ||
		!strings.Contains(m.Body, "3. Anything to tell support?") || !strings.Contains(m.Body, "open the form in Orbithread") {
		t.Fatalf("fallback: %+v", m)
	}
	// the island: no answer buttons (a form needs every answer), Answer opens the page
	c := h.card("agent:" + m.ID)
	if c == nil || c.Text != "asks 3 questions: Release plan" || len(c.Buttons) != 1 || c.Buttons[0].Label != "Answer" {
		t.Fatalf("card: %+v", c)
	}
	done := make(chan AgentMsg)
	go func() {
		w := h.xreq("GET", "/api/x/v1/agent/messages/"+m.ID+"?wait=5", h.tok, "")
		var got AgentMsg
		json.Unmarshal(w.Body.Bytes(), &got)
		done <- got
	}()
	time.Sleep(50 * time.Millisecond)
	for _, bad := range []string{`{"answers":["Ship it","EU"]}`, `{"answers":["Maybe","EU","No"]}`, `{"answers":["Ship it","EU",""]}`} {
		if w := h.req("POST", "/api/agent/messages/"+m.ID+"/answer", local, testKey, bad); w.Code != 409 {
			t.Fatalf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	if w := h.req("POST", "/api/agent/messages/"+m.ID+"/answer", local, testKey, `{"answers":["Ship it","Asia, actually","Nothing"]}`); w.Code != 200 {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	select {
	case got := <-done:
		want := "1. Deploy billing now?: Ship it\n2. Which region first?: Asia, actually\n3. Anything to tell support?: Nothing"
		if got.State != "answered" || !slices.Equal(got.Answers, []string{"Ship it", "Asia, actually", "Nothing"}) || got.Answer != want {
			t.Fatalf("waited: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the long poll didn't wake")
	}
	if h.card("agent:"+m.ID) != nil {
		t.Fatal("the card stayed")
	}
	// too many questions, an empty one, news with questions
	many := `{"kind":"question","title":"Lots","questions":[` + strings.Repeat(`{"question":"Q"},`, 8) + `{"question":"Q"}]}`
	for _, bad := range []string{many, `{"kind":"question","title":"Empty","questions":[{"question":"  "}]}`} {
		if code, _ := post(bad); code != 400 {
			t.Fatalf("%.40s: %d", bad, code)
		}
	}
}

// An app without forms answers with one answer: the first question's; the form closes, the rest not answered.
// A plain question takes no answers list.
func TestAgentFormOldApp(t *testing.T) {
	e := vaultEnv(t, nil)
	tok := connectAgent(t, e)
	w := e.xreq("POST", "/api/x/v1/agent/messages", tok, `{"kind":"question","title":"Plan","questions":[
		{"question":"Deploy?","options":["Yes","No"],"allowText":false},{"question":"Region?"}]}`)
	var m AgentMsg
	json.Unmarshal(w.Body.Bytes(), &m)
	if w := e.req("POST", "/api/agent/messages/"+m.ID+"/answer", local, testKey, `{"answer":"Typed"}`); w.Code != 409 {
		t.Fatalf("not one of question 1's answers: %d %s", w.Code, w.Body)
	}
	w = e.req("POST", "/api/agent/messages/"+m.ID+"/answer", local, testKey, `{"answer":"Yes"}`)
	json.Unmarshal(w.Body.Bytes(), &m)
	if w.Code != 200 || m.State != "answered" || !slices.Equal(m.Answers, []string{"Yes", ""}) || m.Answer != "1. Deploy?: Yes\n2. Region?: (not answered)" {
		t.Fatalf("old app: %d %s", w.Code, w.Body)
	}
	w = e.xreq("POST", "/api/x/v1/agent/messages", tok, `{"kind":"question","title":"Plain?"}`)
	json.Unmarshal(w.Body.Bytes(), &m)
	if w := e.req("POST", "/api/agent/messages/"+m.ID+"/answer", local, testKey, `{"answers":["x"]}`); w.Code != 409 {
		t.Fatalf("answers to a plain question: %d %s", w.Code, w.Body)
	}
}
