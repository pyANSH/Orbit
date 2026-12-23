// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// settleEnv is a routine's job for a test session, taken by an agent and ended partial.
func settleEnv(t *testing.T) (*recEnv, string, string, string) {
	t.Helper()
	re := newRecEnv(t)
	re.call("PUT", "/api/meeting/routines", `{"routines":[{"id":"fix","name":"Fix","on":true,"when":"test","project":"/home/u/shop"}]}`)
	dir := routineMeeting(t, re)
	d := recDone{dir: dir}
	d.kindOf(catchMark{Kind: "test"})
	re.srv.routinesAfterNotes(d, recFile{})
	tok := connectAgent(t, re.env)
	id := filepath.Base(dir) + ":fix"
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/take", tok, `{"by":"Claude Code"}`); w.Code != 200 {
		t.Fatalf("take: %d %s", w.Code, w.Body)
	}
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"partial","issues":[{"n":1,"state":"fixed"},{"n":2,"state":"needs-human"}]}`); w.Code != 200 {
		t.Fatalf("partial: %d %s", w.Code, w.Body)
	}
	return re, dir, id, tok
}

// A partial job isn't over for the agent: an update takes it back (working) and may end it done; taking it by its id
// works too; a done one stays done.
func TestJobPartialAgent(t *testing.T) {
	re, dir, id, tok := settleEnv(t)
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"working","issues":[{"n":2,"state":"fixed"}]}`); w.Code != 200 {
		t.Fatalf("working on a partial one: %d %s", w.Code, w.Body)
	}
	j := jobsIn(dir)[0]
	if j.State != jobTaken || j.DoneAt != nil || len(j.Issues) != 2 || j.Issues[1].State != "fixed" {
		t.Fatalf("after working %+v", j.routineJob)
	}
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"failed"}`); w.Code != 200 || jobsIn(dir)[0].State != jobFailed {
		t.Fatalf("failed: %d %s", w.Code, w.Body)
	}
	// failed: another agent takes it by its id
	w := re.xreq("POST", "/api/x/v1/meeting/jobs/take", tok, `{"id":"`+id+`","by":"second"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"brief"`) {
		t.Fatalf("re-take: %d %s", w.Code, w.Body)
	}
	if j := jobsIn(dir)[0]; j.State != jobTaken || j.TakenBy != "second" || j.DoneAt != nil || j.Issues[1].State != "fixed" {
		t.Fatalf("re-taken %+v", j.routineJob)
	}
	// with no id, a partial or failed job is never taken: only waiting ones (and stale ones)
	re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"partial"}`)
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/take", tok, `{}`); w.Code != 409 {
		t.Fatalf("partial taken with no id: %d %s", w.Code, w.Body)
	}
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"done"}`); w.Code != 200 || jobsIn(dir)[0].State != jobDone {
		t.Fatalf("done: %d %s", w.Code, w.Body)
	}
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"working"}`); w.Code != 409 {
		t.Fatalf("a done one updated: %d", w.Code)
	}
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/take", tok, `{"id":"`+id+`"}`); w.Code != 409 {
		t.Fatalf("a done one taken: %d", w.Code)
	}
}

// The user settles a partial or failed job: Dismiss keeps it as it is without "needs you" (until it changes), Send
// back makes it waiting with its issues as they were, Mark done ends it; nothing else may be settled.
func TestJobSettle(t *testing.T) {
	re, dir, id, tok := settleEnv(t)
	settle := func(do string) (int, string) { return re.call("POST", "/api/meeting/jobs/settle", `{"id":"`+id+`","do":"`+do+`"}`) }
	if code, _ := settle("nope"); code != 400 {
		t.Fatalf("bad do: %d", code)
	}
	if code, _ := re.call("POST", "/api/meeting/jobs/settle", `{"id":"nope:fix","do":"done"}`); code != 404 {
		t.Fatalf("no such job: %d", code)
	}
	if code, body := settle("dismiss"); code != 200 || !strings.Contains(body, `"dismissed":true`) || !strings.Contains(body, `"state":"partial"`) {
		t.Fatalf("dismiss: %d %s", code, body)
	}
	for _, m := range re.list(t, "").Meetings {
		if m.ID == filepath.Base(dir) && (m.Routine == nil || !m.Routine.Dismissed) {
			t.Fatalf("row's routine %+v", m.Routine)
		}
	}
	code, body := settle("again")
	var v meetJobView
	json.Unmarshal([]byte(body), &v)
	if code != 200 || v.State != jobWaiting || v.Dismissed || v.TakenBy != "" || v.Fixed != 1 || v.NeedsHuman != 1 {
		t.Fatalf("send back: %d %s", code, body)
	}
	if j := jobsIn(dir)[0]; j.TakenAt != nil || j.DoneAt != nil || len(j.Issues) != 2 {
		t.Fatalf("sent back %+v", j.routineJob)
	}
	if code, _ := settle("done"); code != 409 {
		t.Fatalf("a waiting one settled: %d", code)
	}
	// a scheduled agent picks it up again, and ends it partial; the user marks it done
	if w := re.xreq("POST", "/api/x/v1/meeting/jobs/take", tok, `{}`); w.Code != 200 {
		t.Fatalf("picked up again: %d %s", w.Code, w.Body)
	}
	re.xreq("POST", "/api/x/v1/meeting/jobs/update", tok, `{"id":"`+id+`","state":"partial"}`)
	if code, body := settle("done"); code != 200 || !strings.Contains(body, `"state":"done"`) {
		t.Fatalf("mark done: %d %s", code, body)
	}
	if j := jobsIn(dir)[0]; j.State != jobDone || j.DoneAt == nil || j.Dismissed {
		t.Fatalf("marked done %+v", j.routineJob)
	}
	for _, do := range []string{"done", "again", "dismiss"} {
		if code, _ := settle(do); code != 409 {
			t.Fatalf("%s on a done one: %d", do, code)
		}
	}
}
