// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"orbit/internal/model"
	"orbit/internal/vault"
)

func TestChecklistFromAgent(t *testing.T) {
	now := time.Date(2026, 12, 12, 13, 40, 0, 0, time.UTC)
	opens := 0
	e := vaultEnv(t, func(o *Options) {
		o.Now = func() time.Time { return now }
		o.OnShow = func() { opens++ }
	})
	e.phone(t, "android-1")
	tok := connectAgent(t, e)
	if f := pathFeature("/api/x/v1/vault/checklist"); f != "notes" {
		t.Fatalf("the route belongs to %q, not Orbithread Notes", f)
	}
	for _, bad := range []string{`{"items":["a"]}`, `{"title":"T","items":[]}`, `{"title":"T","items":[" "]}`, `{"title":"T","items":[3]}`,
		`{"title":"T","items":["a"],"keepDays":0}`, `{"title":"T","items":["a"],"keepDays":31}`, `{"title":"T","items":["a"` + strings.Repeat(`,"a"`, 50) + `]}`} {
		if w := e.xreq("POST", "/api/x/v1/vault/checklist", tok, bad); w.Code != 400 {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	if w := e.xreq("POST", "/api/x/v1/vault/checklist", "", `{"title":"T","items":["a"]}`); w.Code != 401 {
		t.Fatalf("without a token: %d", w.Code)
	}
	w := e.xreq("POST", "/api/x/v1/vault/checklist", tok, `{"title":"Deploy v2","agent":"Claude Code","intro":"Before Friday.",
		"items":["Back up the database",{"text":"Run the migration","note":"Takes 5 minutes."}]}`)
	var out struct {
		Path  string
		Steps int
		Keep  int
		Made  string
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Path != "Checklists/Deploy v2.md" || out.Steps != 2 || out.Keep != 7 || out.Made != "2026-12-12T13:40:00Z" {
		t.Fatalf("make: %d %s", w.Code, w.Body)
	}
	v, _ := e.srv.vaultOpen()
	n, err := v.Read(out.Path)
	want := "---\ntype: checklist\nmade: 2026-12-12T13:40:00Z\nby: Claude Code\nkeep: 7\n---\nBefore Friday.\n\n- [ ] Back up the database\n- [ ] Run the migration\n  Takes 5 minutes.\n"
	if err != nil || n.Content != want {
		t.Fatalf("note: %v\n%s", err, n.Content)
	}
	// the notification: a toast here that opens it, an alert on the phone that carries its path, an entry in the list
	e.srv.bg.Wait()
	e.desk.mu.Lock()
	toasts := e.desk.notes
	e.desk.mu.Unlock()
	if len(toasts) != 1 || toasts[0].Title != "Checklist from Claude Code: Deploy v2" || toasts[0].Text != "2 steps" {
		t.Fatalf("toasts %+v", toasts)
	}
	e.srv.ToastAction(toasts[0].Args)
	if opens != 1 || e.srv.intent.open != "note:Checklists/Deploy v2.md" {
		t.Errorf("toast click: %d opens, intent %q", opens, e.srv.intent.open)
	}
	alerts := ofType(e.inbox(t, "android-1"), model.MsgAlert)
	var a model.AlertBody
	if len(alerts) != 1 || json.Unmarshal(alerts[0].Body, &a) != nil || a.Note != out.Path || a.Title != "Checklist from Claude Code: Deploy v2" ||
		a.DeviceID != "self1" || a.Kind != model.AlertApp {
		t.Fatalf("phone alert %+v", a)
	}
	if w := e.req("GET", "/api/notifications", local, testKey, ""); !strings.Contains(w.Body.String(), "Checklist from Claude Code") {
		t.Errorf("feed: %s", w.Body)
	}
	// the same title again: a free name; an asked keep wins over the setting
	w = e.xreq("POST", "/api/x/v1/vault/checklist", tok, `{"title":"Deploy v2","items":["a"],"keepDays":1}`)
	if !strings.Contains(w.Body.String(), `"path":"Checklists/Deploy v2 2.md"`) || !strings.Contains(w.Body.String(), `"keep":1`) {
		t.Fatalf("second: %s", w.Body)
	}
	// the setting
	if w := e.req("GET", "/api/vault/settings", local, testKey, ""); !strings.Contains(w.Body.String(), `"checklistDays":7`) {
		t.Errorf("settings: %s", w.Body)
	}
	if w := e.req("PUT", "/api/vault/settings", local, testKey, `{"checklistDays":5}`); w.Code != 400 {
		t.Errorf("5 days: %d", w.Code)
	}
	if w := e.req("PUT", "/api/vault/settings", local, testKey, `{"checklistDays":0}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"checklistDays":0`) {
		t.Fatalf("until deleted: %d %s", w.Code, w.Body)
	}
	w = e.xreq("POST", "/api/x/v1/vault/checklist", tok, `{"title":"Kept","items":["a"]}`)
	if !strings.Contains(w.Body.String(), `"keep":0`) {
		t.Fatalf("kept: %s", w.Body)
	}
	// the list shows them with their progress; once expired they go to the trash when the list loads
	tree := e.req("GET", "/api/vault/tree", local, testKey, "").Body.String()
	if !strings.Contains(tree, `"path":"Checklists/Deploy v2.md","kind":"note"`) || !strings.Contains(tree, `"checklist":{"made":`) || !strings.Contains(tree, `"done":0,"steps":2`) {
		t.Fatalf("tree: %s", tree)
	}
	listed := func() string { // the handler itself: the dashboard's session doesn't outlive days of a test clock
		w := httptest.NewRecorder()
		e.srv.vaultTree(w, httptest.NewRequest("GET", "/api/vault/tree", nil))
		return w.Body.String()
	}
	live := e.req("GET", "/api/vault/checklists", local, testKey, "").Body.String()
	if !strings.HasPrefix(live, `{"checklists":[{"path":"Checklists/`) || strings.Count(live, `"path"`) != 3 || strings.Contains(live, "Welcome") {
		t.Errorf("checklists: %s", live)
	}
	if w := e.xreq("GET", "/api/x/v1/vault/checklists", tok, ""); w.Code != 200 || strings.Count(w.Body.String(), `"path"`) != 3 {
		t.Errorf("checklists for agents: %d %s", w.Code, w.Body)
	}
	now = now.Add(2 * 24 * time.Hour)
	tree = listed()
	if strings.Contains(tree, "Deploy v2 2.md") || !strings.Contains(tree, "Deploy v2.md") || !strings.Contains(tree, "Kept.md") {
		t.Fatalf("after 2 days: %s", tree)
	}
	now = now.Add(6 * 24 * time.Hour)
	e.srv.sweepChecklists(true)
	tree = listed()
	if strings.Contains(tree, "Deploy v2.md") || !strings.Contains(tree, "Kept.md") {
		t.Fatalf("after 8 days: %s", tree)
	}
}

func TestChecklistQuietAndDND(t *testing.T) {
	q := newQuietEnv(t)
	q.settings(`{"quiet":{"hours":true}}`) // 22:00 to 07:00; the clock says 23:00
	w := q.xreq("POST", "/api/x/v1/vault/checklist", q.tok, `{"title":"Night","items":["a"]}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"quiet":true`) {
		t.Fatalf("quiet: %d %s", w.Code, w.Body)
	}
	if got := q.shown(); got != nothingShown {
		t.Errorf("quiet hours showed: %s", got)
	}
}

func TestLiveChecklists(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	ms := func(h int) int64 { return now.Add(time.Duration(h) * time.Hour).UnixMilli() }
	es := []vault.Entry{
		{Path: "a.md", Kind: "note", Checklist: &vault.ChecklistInfo{Made: ms(-30), Expires: ms(-1)}}, // expired
		{Path: "b.md", Kind: "note", Checklist: &vault.ChecklistInfo{Made: ms(-5), Expires: ms(100)}},
		{Path: "c.md", Kind: "note"},
		{Path: "d.md", Kind: "note", Checklist: &vault.ChecklistInfo{Made: ms(-1)}}, // kept until deleted
		{Path: "e.md", Kind: "note", Checklist: &vault.ChecklistInfo{}},             // made unknown: oldest
	}
	var got []string
	for _, e := range liveChecklists(es, now) {
		got = append(got, e.Path)
	}
	if strings.Join(got, ",") != "d.md,b.md,e.md" {
		t.Errorf("live %v", got)
	}
}
