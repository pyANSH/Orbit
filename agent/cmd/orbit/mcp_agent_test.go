// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// serveAgent is /api/x/v1/agent/messages for the fake Orbit; f.mu is held.
func (f *fakeOrbit) serveAgent(w http.ResponseWriter, r *http.Request, write func(int, any)) {
	if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/call") {
		if strings.Contains(r.URL.Path, "/early/") {
			write(409, map[string]string{"error": "Too early: give the user time to answer."})
			return
		}
		json.NewDecoder(r.Body).Decode(&f.callBody)
		write(200, map[string]any{"id": "m1", "kind": "question", "state": "open", "call": "priority"})
		return
	}
	if r.Method == "POST" {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.agentMsgs = append(f.agentMsgs, in)
		out := map[string]any{"id": "m1", "kind": in["kind"], "state": "open"}
		if q, ok := in["questions"].([]any); ok {
			f.form, out["questions"] = q, q
		}
		if in["call"] == true && len(f.quiet) == 0 {
			out["call"] = "priority"
			if in["priority"] == false {
				out["call"] = "call"
			}
		}
		if in["kind"] == "report" {
			out["note"], out["state"] = "Agents/Reports/x.md", "done"
		}
		if in["call"] == true && f.notCalled != nil { // Orbit's limits: delivered without the call
			delete(out, "call")
			if in["news"] == true {
				out["kind"], out["state"] = "alert", "done"
			}
			for k, v := range f.notCalled {
				out[k] = v
			}
		}
		if in["kind"] == "alert" && f.dnd {
			out["dnd"] = true
		}
		write(200, f.withQuiet(out))
		return
	}
	if f.answers2 != nil {
		write(200, map[string]any{"id": "m1", "kind": "question", "state": "answered", "questions": f.form, "answers": f.answers2, "answeredBy": "Pixel"})
		return
	}
	if f.answer2 == "" {
		write(200, map[string]any{"id": "m1", "kind": "question", "state": "open", "expires": "2026-11-14T10:00:00Z"})
		return
	}
	write(200, map[string]any{"id": "m1", "kind": "question", "state": "answered", "answer": f.answer2, "answeredBy": "Pixel"})
}

func TestMCPAgentTools(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	f.answer2 = "Ship it"
	saveToken(t, o, "orbx_ok")
	got := session(t, o, initLine,
		callLine(1, "ask", `{"question":"Deploy?","options":["Ship it","Wait"]}`),
		callLine(2, "report", `{"title":"Done","summary":"All good","status":"partial"}`),
		callLine(3, "call_me", `{"reason":"Prod down"}`),
		callLine(4, "call_me", `{"question_id":"m1","reason":"Prod down","priority":true}`),
		callLine(5, "call_me", `{"question_id":"early","reason":"x"}`),
		callLine(6, "call_me", `{"question":"Deploy now?","options":["Yes","No"],"reason":"Release window closes"}`),
	)
	if text, isErr := toolText(t, got["1"]); isErr || text != "The user answered (on Pixel): Ship it" {
		t.Errorf("ask: %q", text)
	}
	if text, isErr := toolText(t, got["2"]); isErr || !strings.Contains(text, "Agents/Reports/x.md") {
		t.Errorf("report: %q", text)
	}
	if text, isErr := toolText(t, got["3"]); !isErr || !strings.Contains(text, "Give question") {
		t.Errorf("call_me without a question: %q", text)
	}
	if text, isErr := toolText(t, got["4"]); isErr || !strings.Contains(text, "Priority call") || !strings.Contains(text, "Ship it") {
		t.Errorf("call_me: %q", text)
	}
	if text, isErr := toolText(t, got["5"]); isErr || text != "Not called. Too early: give the user time to answer." {
		t.Errorf("refused call: %q", text)
	}
	if text, isErr := toolText(t, got["6"]); isErr || !strings.Contains(text, "Priority call") || !strings.Contains(text, "Ship it") {
		t.Errorf("direct call: %q", text)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	direct := false
	for _, m := range f.agentMsgs {
		direct = direct || m["call"] == true && m["priority"] == true && m["title"] == "Deploy now?"
	}
	if !direct {
		t.Errorf("no direct call posted: %v", f.agentMsgs)
	}
	kinds := map[any]map[string]any{}
	for _, m := range f.agentMsgs {
		kinds[m["kind"]] = m
	}
	if kinds["report"]["level"] != "warn" || kinds["question"]["agent"] != "Claude Code" || f.callBody["priority"] != true {
		t.Errorf("posted %v", f.agentMsgs)
	}
}

// A form: several questions in one ask; the answer lists each with its answer, one the user couldn't answer from an
// app without forms says so.
func TestMCPAskForm(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	f.answers2 = []string{"Ship it", ""}
	saveToken(t, o, "orbx_ok")
	got := session(t, o, initLine,
		callLine(1, "ask", `{"question":"Release plan","questions":[{"question":"Deploy?","options":["Ship it","Wait"],"allow_text":false},{"question":"Region?"}]}`),
		callLine(2, "ask", `{"question":"Plan","questions":[{"question":" "}]}`),
		callLine(3, "reach_me", `{"questions":[{"question":"Deploy?"}]}`),
	)
	text, isErr := toolText(t, got["1"])
	if isErr || !strings.HasPrefix(text, "The user answered the form (on Pixel):\n1. Deploy? → Ship it\n2. Region? → (not answered") {
		t.Errorf("ask: %q", text)
	}
	if text, isErr := toolText(t, got["2"]); !isErr || !strings.Contains(text, "questions[0].question") {
		t.Errorf("empty question: %q", text)
	}
	if text, isErr := toolText(t, got["3"]); !isErr || !strings.Contains(text, "form's title") {
		t.Errorf("reach_me without a title: %q", text)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	q, _ := f.form[0].(map[string]any)
	if len(f.form) != 2 || q["allowText"] != false || q["question"] != "Deploy?" {
		t.Errorf("posted form: %v", f.form)
	}
}

func TestMCPAskTimesOutWithID(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	saveToken(t, o, "orbx_ok")
	old := askWait
	askWait = 0
	t.Cleanup(func() { askWait = old })
	got := session(t, o, initLine, callLine(1, "ask", `{"question":"Name?"}`))
	if text, _ := toolText(t, got["1"]); !strings.Contains(text, `get_answer with id "m1"`) {
		t.Errorf("ask: %q", text)
	}
}

// A long poll (?wait=<s>) must outlive the plain-request timeout: ask died at 5 s on every question.
func TestMCPLongPollOutlivesRequestTimeout(t *testing.T) {
	old := mcpReqTimeout
	mcpReqTimeout = 100 * time.Millisecond
	defer func() { mcpReqTimeout = old }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"`+srv.URL+`"}`), 0o600)
	o := newMCPOrbit(dir)
	if st, _, err := o.do(context.Background(), "GET", "/x?wait=1", "", nil); err != nil || st != 200 {
		t.Fatalf("long poll: %d %v", st, err)
	}
	if _, _, err := o.do(context.Background(), "GET", "/x", "", nil); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Fatalf("plain request should time out, got %v", err)
	}
}

func TestMCPReachMe(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	f.answer2 = "Ship it"
	saveToken(t, o, "orbx_ok")
	yes, no := true, false
	f.atPC = &yes
	got := session(t, o, initLine,
		callLine(1, "reach_me", `{"message":"Build finished"}`),
		callLine(2, "reach_me", `{"question":"Deploy?","options":["Ship it","Wait"]}`),
		callLine(3, "presence", `{}`),
		callLine(4, "reach_me", `{}`),
	)
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, "at the PC") || !strings.Contains(text, "island") {
		t.Errorf("at pc, message: %q", text)
	}
	if text, isErr := toolText(t, got["2"]); isErr || !strings.Contains(text, "asked on screen") || !strings.Contains(text, "Ship it") {
		t.Errorf("at pc, question: %q", text)
	}
	if text, _ := toolText(t, got["3"]); !strings.Contains(text, "The user is at the PC.") {
		t.Errorf("presence: %q", text)
	}
	if _, isErr := toolText(t, got["4"]); !isErr {
		t.Error("reach_me without message or question")
	}
	f.mu.Lock()
	if len(f.cards) != 1 || len(f.notifies) != 1 {
		t.Errorf("at pc: cards %v notifies %v", f.cards, f.notifies)
	}
	for _, m := range f.agentMsgs {
		if m["call"] == true {
			t.Errorf("called while at the PC: %v", m)
		}
	}
	f.atPC, f.agentMsgs = &no, nil
	f.mu.Unlock()

	got = session(t, o, initLine,
		callLine(1, "reach_me", `{"message":"Build finished"}`),
		callLine(2, "reach_me", `{"question":"Deploy?","options":["Ship it","Wait"],"reason":"Release window"}`),
	)
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, "away from the PC") || !strings.Contains(text, "called their phone") {
		t.Errorf("away, message: %q", text)
	}
	if text, isErr := toolText(t, got["2"]); isErr || !strings.Contains(text, "called their phone") || !strings.Contains(text, "Ship it") {
		t.Errorf("away, question: %q", text)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	byTitle := map[any]map[string]any{}
	for _, m := range f.agentMsgs {
		byTitle[m["title"]] = m
	}
	if len(f.agentMsgs) != 2 || byTitle["Build finished"]["call"] != true || byTitle["Deploy?"]["call"] != true ||
		byTitle["Deploy?"]["reason"] != "Release window" || byTitle["Build finished"]["reason"] != "You're away from your PC" {
		t.Errorf("away calls: %v", f.agentMsgs)
	}
}

// In the user's quiet hours (or muted) Orbit keeps everything and shows nothing: every tool says so in a sentence,
// ask and call_me don't wait, and reach_me doesn't reach for another channel.
func TestMCPQuietHours(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	saveToken(t, o, "orbx_ok")
	until := time.Now().Add(3 * time.Hour).Truncate(time.Minute)
	f.quiet = map[string]any{"quiet": true, "until": until.UTC().Format(time.RFC3339)}
	yes, no := true, false
	f.atPC = &yes
	sentence := "Quiet hours until " + until.Local().Format("15:04") + ": stored in the inbox, the user will see it then."
	got := session(t, o, initLine,
		callLine(1, "ask", `{"question":"Deploy?","options":["Yes","No"]}`),
		callLine(2, "alert", `{"title":"Build broke"}`),
		callLine(3, "report", `{"title":"Done","summary":"All good"}`),
		callLine(4, "call_me", `{"question":"Deploy now?","reason":"Release window closes"}`),
		callLine(5, "notify", `{"message":"Build finished"}`),
		callLine(6, "island", `{"message":"Build finished"}`),
		callLine(7, "reach_me", `{"message":"Build finished"}`),
		callLine(8, "reach_me", `{"question":"Deploy?"}`),
	)
	for id, want := range map[string][]string{
		"1": {sentence, `get_answer with id "m1"`},
		"2": {sentence},
		"3": {sentence, "Agents/Reports/x.md"},
		"4": {"Not called. " + sentence, `get_answer with id "m1"`},
		"5": {"Quiet hours until", "kept in Orbithread's notifications"},
		"6": {"Quiet hours until", "the island card was not shown."},
		"7": {"Quiet hours until", "kept in Orbithread's notifications"},
		"8": {sentence},
	} {
		text, isErr := toolText(t, got[id])
		for _, w := range want {
			if isErr || !strings.Contains(text, w) {
				t.Errorf("tool %s: %q, want %q", id, text, w)
			}
		}
		for _, wrong := range []string{"Shown", "shown on the island", "asked on screen", "Calling", "called their phone", "The user answered"} {
			if strings.Contains(text, wrong) {
				t.Errorf("tool %s claims %q: %q", id, wrong, text)
			}
		}
	}
	f.mu.Lock()
	for _, n := range f.notifies {
		if n["agent"] != "Claude Code" {
			t.Errorf("notify without the agent's name: %v", n)
		}
	}
	if f.cards["mcp"]["agent"] != "Claude Code" {
		t.Errorf("island without the agent's name: %v", f.cards)
	}
	// away and quiet: the call is refused, and reach_me doesn't notify instead
	f.atPC, f.notifies, f.agentMsgs = &no, nil, nil
	f.quiet = map[string]any{"quiet": true} // muted: no end
	f.mu.Unlock()
	got = session(t, o, initLine, callLine(1, "reach_me", `{"message":"Build finished"}`))
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, "away from the PC") || !strings.Contains(text, "Not called. The user muted this agent in Orbithread") ||
		strings.Contains(text, "called their phone") {
		t.Errorf("away and muted: %q", text)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.notifies) != 0 || len(f.agentMsgs) != 1 {
		t.Errorf("reach_me went around the quiet time: notifies %v, messages %v", f.notifies, f.agentMsgs)
	}
}

// A call Orbit doesn't ring still went out: call_me and reach_me say so plainly, with the next time, and never as an
// error. News (reach_me's message while the user is away) is a normal call in its own lane and nothing to wait for.
func TestMCPCallNotRung(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	saveToken(t, o, "orbx_ok")
	no := false
	f.atPC = &no
	got := session(t, o, initLine, callLine(1, "reach_me", `{"message":"Build finished"}`))
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, "called their phone. News: a normal call") || !strings.Contains(text, "Nothing to wait for") {
		t.Errorf("news: %q", text)
	}
	f.mu.Lock()
	if len(f.agentMsgs) != 1 || f.agentMsgs[0]["news"] != true || f.agentMsgs[0]["priority"] != false || f.agentMsgs[0]["call"] != true {
		t.Errorf("news posted: %v", f.agentMsgs)
	}
	f.agentMsgs = nil
	f.notCalled = map[string]any{"notCalled": "Call limit reached: Orbithread allows 2 calls in 10 minutes from all agents together.",
		"nextCall": "Next call possible at 14:32 (in 7 min).", "nextCallAt": "2026-12-12T14:32:00Z"}
	f.mu.Unlock()
	got = session(t, o, initLine,
		callLine(1, "call_me", `{"question":"Deploy now?","reason":"Release window closes"}`),
		callLine(2, "reach_me", `{"question":"Deploy?"}`),
	)
	want := "Not called: call limit reached: Orbithread allows 2 calls in 10 minutes from all agents together. Sent as a notification instead. " +
		"Next call possible at 14:32 (in 7 min). Wait for the answer with get_answer (id \"m1\")."
	if text, isErr := toolText(t, got["1"]); isErr || text != want {
		t.Errorf("call_me refused:\n%q\nwant\n%q", text, want)
	}
	if text, isErr := toolText(t, got["2"]); isErr || !strings.Contains(text, "away from the PC") || !strings.Contains(text, want) {
		t.Errorf("reach_me refused: %q", text)
	}
	f.mu.Lock()
	f.notCalled = map[string]any{"notCalled": "News rings at most once every 30 minutes.", "nextCall": "Next news call possible at 14:32 (in 18 min)."}
	f.mu.Unlock()
	got = session(t, o, initLine, callLine(1, "reach_me", `{"message":"Build finished"}`))
	if text, isErr := toolText(t, got["1"]); isErr || !strings.HasSuffix(text, "Not called: news rings at most once every 30 minutes. Sent as a notification instead. Next news call possible at 14:32 (in 18 min).") ||
		strings.Contains(text, "get_answer") {
		t.Errorf("news refused: %q", text)
	}
}

// Do Not Disturb on the user's PC: notify and alert say the message was kept quietly, not that it was shown.
func TestMCPDoNotDisturb(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	f.dnd = true
	saveToken(t, o, "orbx_ok")
	yes := true
	f.atPC = &yes
	got := session(t, o, initLine,
		callLine(1, "notify", `{"message":"Build finished"}`),
		callLine(2, "notify", `{"message":"Build finished","devices":"here"}`),
		callLine(3, "alert", `{"title":"Prod is down"}`),
		callLine(4, "reach_me", `{"message":"Build finished"}`),
	)
	for id, want := range map[string]string{
		"1": "Do Not Disturb is on: kept quietly in Orbithread's Notifications on this computer, and sent to the user's other devices.",
		"2": "Kept in Orbithread's Notifications: Do Not Disturb is on.",
		"3": "Do Not Disturb is on: kept quietly in Orbithread's agent inbox on this computer, and sent to the user's other devices (id m1).",
	} {
		if text, isErr := toolText(t, got[id]); isErr || text != want {
			t.Errorf("tool %s: %q", id, text)
		}
	}
	if text, isErr := toolText(t, got["4"]); isErr || !strings.Contains(text, "Do Not Disturb is on: kept quietly") || strings.Contains(text, "notified") {
		t.Errorf("reach_me: %q", text)
	}
}

// At another of the user's computers: news is sent there, not put on this computer's island, and nothing rings.
func TestMCPReachMeAtLaptop(t *testing.T) {
	f, o := newFakeOrbit(t)
	f.tokens["orbx_ok"] = true
	f.answer2 = "Ship it"
	saveToken(t, o, "orbx_ok")
	yes := true
	f.atPC, f.active = &yes, map[string]any{"id": "lapZ", "name": "Z", "kind": "laptop", "idleSec": 4, "here": false}
	got := session(t, o, initLine,
		callLine(1, "presence", `{}`),
		callLine(2, "reach_me", `{"message":"Build finished"}`),
		callLine(3, "reach_me", `{"question":"Deploy?","options":["Ship it","Wait"]}`),
	)
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, "The user is at their laptop “Z”.") {
		t.Errorf("presence: %q", text)
	}
	if text, isErr := toolText(t, got["2"]); isErr || !strings.Contains(text, "at their laptop “Z”") || !strings.Contains(text, "notified there") {
		t.Errorf("message: %q", text)
	}
	if text, isErr := toolText(t, got["3"]); isErr || !strings.Contains(text, "at their laptop “Z”") || !strings.Contains(text, "Ship it") {
		t.Errorf("question: %q", text)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cards) != 0 || len(f.notifies) != 1 || f.notifies[0]["devices"] != "all" {
		t.Errorf("cards %v notifies %v", f.cards, f.notifies)
	}
	for _, m := range f.agentMsgs {
		if m["call"] == true {
			t.Errorf("called: %v", m)
		}
	}
}
