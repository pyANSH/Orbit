// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// inboxIDs reads the inbox's message ids, newest first.
func inboxIDs(t *testing.T, e *env) []string {
	t.Helper()
	var in struct{ Messages []AgentMsg }
	w := e.req("GET", "/api/agent/messages", local, "session", "")
	if err := json.Unmarshal(w.Body.Bytes(), &in); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	ids := []string{}
	for _, m := range in.Messages {
		ids = append(ids, m.ID)
	}
	return ids
}

// Delete all empties the inbox but for the questions still open, for the dashboard and a device with "notify".
func TestAgentDeleteAll(t *testing.T) {
	e := newEnv(t, nil)
	now := time.Now()
	fill := func() {
		e.srv.amsg.mu.Lock()
		e.srv.agentLocked()
		e.srv.amsg.list = []*AgentMsg{
			{ID: "alert", Kind: "alert", State: "done", Created: now}, {ID: "report", Kind: "report", State: "done", Created: now},
			{ID: "open", Kind: "question", State: "open", Created: now, Expires: now.Add(time.Hour)},
			{ID: "answered", Kind: "question", State: "answered", Created: now, AnsweredAt: now},
			{ID: "expired", Kind: "question", State: "expired", Created: now}, {ID: "dismissed", Kind: "question", State: "dismissed", Created: now},
		}
		e.srv.amsg.mu.Unlock()
	}
	fill()
	if w := e.req("DELETE", "/api/agent/messages", local, "session", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"deleted":5`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if l := inboxIDs(t, e); len(l) != 1 || l[0] != "open" {
		t.Fatalf("left %v", l)
	}
	if b, _ := os.ReadFile(e.srv.agentPath()); !strings.Contains(string(b), `"open"`) || strings.Contains(string(b), "report") {
		t.Fatalf("on disk: %s", b)
	}
	if w := e.req("DELETE", "/api/agent/messages", local, "", ""); w.Code == 200 {
		t.Fatal("deleted without signing in")
	}
}

// Messages delete themselves 30 days after they came (or were answered); an open question never does.
func TestAgentMessagesExpire(t *testing.T) {
	e := newEnv(t, nil)
	now := time.Now()
	old, young := now.Add(-31*24*time.Hour), now.Add(-29*24*time.Hour)
	list := []AgentMsg{
		{ID: "oldalert", Kind: "alert", State: "done", Created: old}, {ID: "oldreport", Kind: "report", State: "done", Created: old},
		{ID: "oldexpired", Kind: "question", State: "expired", Created: old}, {ID: "oldanswered", Kind: "question", State: "answered", Created: old, AnsweredAt: old},
		{ID: "oldopen", Kind: "question", State: "open", Created: old}, {ID: "late", Kind: "question", State: "answered", Created: old, AnsweredAt: young},
		{ID: "young", Kind: "report", State: "done", Created: young},
	}
	b, _ := json.Marshal(list)
	if err := os.WriteFile(e.srv.agentPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if l := strings.Join(inboxIDs(t, e), " "); l != "young late oldopen" {
		t.Fatalf("left %q", l)
	}
	if b, _ := os.ReadFile(e.srv.agentPath()); strings.Contains(string(b), "oldreport") {
		t.Fatal("still on disk")
	}
}
