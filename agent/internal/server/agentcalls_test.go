// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
)

// How often agents may call (agentcalls.go, docs/NOTES.md 6): the paces, the news lane, the second ring, alarm
// mode's cap, the budget across a restart and across callers, and what a call that doesn't ring still delivers.

// callPost posts an agent message as Orbit MCP and returns the answer as the MCP server reads it.
func (q *quietEnv) callPost(body string) agentPostView {
	q.t.Helper()
	w := q.xreq("POST", "/api/x/v1/agent/messages", q.tok, body)
	var v agentPostView
	json.Unmarshal(w.Body.Bytes(), &v)
	if w.Code != 200 || v.ID == "" {
		q.t.Fatalf("post %s: %d %s", body, w.Code, w.Body)
	}
	return v
}

// ring asks for another ring of the question id; the status and the raw answer.
func (q *quietEnv) ring(id, body string) (int, string) {
	q.t.Helper()
	w := q.xreq("POST", "/api/x/v1/agent/messages/"+id+"/call", q.tok, body)
	return w.Code, w.Body.String()
}

func (q *quietEnv) budget() []time.Time {
	q.srv.amsg.mu.Lock()
	defer q.srv.amsg.mu.Unlock()
	q.srv.agentLocked()
	return slices.Clone(q.srv.amsg.calls)
}

// Each pace, tried every 5 minutes for a day and two hours: never more than its burst, hour and day allow, the day
// cap is reached, and every refusal names the very time the next call rings.
func TestAgentCallPaces(t *testing.T) {
	for _, tc := range []struct {
		pace                      string
		burst                     time.Duration
		burstMax, hourMax, dayMax int
		limit                     string // a burst over the limit is refused with this
	}{
		{"rarely", 15 * time.Minute, 1, 2, 6, "Orbithread allows 1 call in 15 minutes from all agents together"},
		{"normal", 10 * time.Minute, 2, 4, 15, "Orbithread allows 2 calls in 10 minutes from all agents together"},
		{"often", 10 * time.Minute, 3, 8, 30, "Orbithread allows 3 calls in 10 minutes from all agents together"},
	} {
		t.Run(tc.pace, func(t *testing.T) {
			q := newQuietEnv(t)
			q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
			if s := q.settings(`{"pace":"` + tc.pace + `"}`); !strings.Contains(s, `"pace":"`+tc.pace+`"`) {
				t.Fatalf("settings: %s", s)
			}
			// a burst: one more than it allows at once
			b := newQuietEnv(t)
			b.now = q.now
			b.settings(`{"pace":"` + tc.pace + `"}`)
			for i := range tc.burstMax {
				if v := b.callPost(`{"kind":"question","title":"Now?","call":true}`); v.Call == "" {
					t.Fatalf("burst call %d: %+v", i, v)
				}
			}
			if v := b.callPost(`{"kind":"question","title":"Now?","call":true}`); v.Call != "" || v.NotCalled != "Call limit reached: "+tc.limit+"." ||
				!v.NextCallAt.Equal(b.now.Add(tc.burst)) {
				t.Fatalf("over the burst: %+v", v)
			}
			start := q.now
			var rang []time.Time
			reasons := map[string]bool{}
			var waiting time.Time // the time the last refusal named
			first := true
			for q.now.Before(start.Add(26 * time.Hour)) {
				v := q.callPost(`{"kind":"question","title":"Deploy?","options":["Yes","No"],"call":true,"timeout":60,"devices":"all"}`)
				if v.Call != "" {
					if !waiting.IsZero() && !q.now.Equal(waiting) {
						t.Fatalf("rang at %s, the refusal said %s", q.now.Format("15:04"), waiting.Format("15:04"))
					}
					rang, waiting = append(rang, q.now), time.Time{}
				} else {
					if v.NotCalled == "" || v.NextCallAt.IsZero() || !strings.HasPrefix(v.NextCall, "Next call possible at "+v.NextCallAt.Format("15:04")) ||
						!strings.Contains(v.NextCall, " (in ") || v.State != "open" || v.Kind != "question" {
						t.Fatalf("refused at %s: %+v", q.now.Format("15:04"), v)
					}
					if first && !strings.HasPrefix(v.NotCalled, "Call limit reached: Orbithread allows ") {
						t.Fatalf("first refusal: %q", v.NotCalled)
					}
					first = false
					reasons[v.NotCalled] = true
					if !waiting.IsZero() && !waiting.Equal(v.NextCallAt) {
						t.Fatalf("at %s the next call moved from %s to %s", q.now.Format("15:04"), waiting.Format("15:04"), v.NextCallAt.Format("15:04"))
					}
					waiting = v.NextCallAt
				}
				q.now = q.now.Add(5 * time.Minute)
			}
			within := func(at time.Time, span time.Duration) int {
				n := 0
				for _, r := range rang {
					if !r.After(at) && at.Sub(r) < span {
						n++
					}
				}
				return n
			}
			day := 0
			for _, r := range rang {
				if within(r, tc.burst) > tc.burstMax || within(r, time.Hour) > tc.hourMax || within(r, 24*time.Hour) > tc.dayMax {
					t.Fatalf("too many calls by %s: %v", r.Format("15:04"), rang)
				}
				if r.Sub(start) < 24*time.Hour {
					day++
				}
			}
			if day != tc.dayMax {
				t.Fatalf("%d calls in the first day, want %d", day, tc.dayMax)
			}
			if !reasons[fmt.Sprintf("Call limit reached: Orbithread allows %d calls a day from all agents together.", tc.dayMax)] ||
				!reasons[fmt.Sprintf("Call limit reached: Orbithread allows %d calls an hour from all agents together.", tc.hourMax)] {
				t.Fatalf("reasons: %v", reasons)
			}
		})
	}
}

// News (reach_me with a message only, while the user is away) rings as a normal call, at most once every 30
// minutes, outside the questions' budget; more news in that time arrives as an alert on every device.
func TestAgentNewsCalls(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	q.shown()
	news := `{"kind":"question","title":"The build finished","options":["OK"],"call":true,"news":true,"priority":true,"devices":"all"}`
	v := q.callPost(news)
	if v.Call != "call" || !v.News || v.Alarm || v.NotCalled != "" {
		t.Fatalf("news: %+v", v)
	}
	calls := ofType(q.inbox(t, "android-1"), model.MsgAgentCall)
	if len(calls) != 1 || !strings.Contains(string(calls[0].Body), `"priority":false`) || !strings.Contains(string(calls[0].Body), `"news":true`) {
		t.Fatalf("the phone's call: %+v", calls)
	}
	if b := q.budget(); len(b) != 0 {
		t.Fatalf("news used the budget: %v", b)
	}
	// two questions still ring: the news didn't take a place
	for i := range 2 {
		if v := q.callPost(`{"kind":"question","title":"Deploy?","call":true,"devices":"all"}`); v.Call != "priority" {
			t.Fatalf("question %d after news: %+v", i, v)
		}
	}
	// more news within 30 minutes: an alert, and the answer says when news may ring again
	q.now = q.now.Add(12 * time.Minute)
	q.shown()
	v = q.callPost(news)
	if v.Call != "" || v.Kind != "alert" || v.State != "done" || len(v.Options) != 0 || v.News ||
		v.NotCalled != "News rings at most once every 30 minutes." || v.NextCall != "Next news call possible at 10:30 (in 18 min)." {
		t.Fatalf("news too soon: %+v", v)
	}
	if got := q.shown(); got != "toasts 1, cards 1, opens 0, phone 1" { // the alert here and on the phone, no call
		t.Fatalf("news as an alert: %s", got)
	}
	if calls := ofType(q.inbox(t, "android-1"), model.MsgAgentCall); len(calls) != 0 {
		t.Fatalf("rang anyway: %+v", calls)
	}
	q.now = q.now.Add(18 * time.Minute)
	if v := q.callPost(news); v.Call != "call" {
		t.Fatalf("news after 30 minutes: %+v", v)
	}
	// news is never priority, also when the agent asks, and alarm mode doesn't make it an alarm
	q.settings(`{"bypass":true}`)
	q.now = q.now.Add(31 * time.Minute)
	if v = q.callPost(news); v.Call != "call" || v.Alarm {
		t.Fatalf("news in alarm mode: %+v", v)
	}
	if code, b := q.ring(v.ID, `{}`); code != 409 || !strings.Contains(b, "News rings once.") {
		t.Fatalf("news again: %d %s", code, b)
	}
	// news needs to be a call
	if w := q.xreq("POST", "/api/x/v1/agent/messages", q.tok, `{"kind":"question","title":"x","news":true}`); w.Code != 400 {
		t.Fatalf("news without call: %d", w.Code)
	}
}

// Without alarm mode a question may ring once more, 10 minutes or more after its first ring, while the user is away;
// that ring counts. Alarm mode: every 2 minutes, 5 rings at most.
func TestAgentSecondRing(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	m, _ := q.post(`{"kind":"question","title":"Roll back?","options":["Yes","No"],"timeout":3600}`)
	if code, b := q.ring(m.ID, `{}`); code != 200 || !strings.Contains(b, `"rings":1`) {
		t.Fatalf("first ring: %d %s", code, b)
	}
	q.now = q.now.Add(4 * time.Minute)
	if code, b := q.ring(m.ID, `{}`); code != 409 || !strings.Contains(b, "Too soon: a question may ring once more, 10 minutes after its first ring. Next ring possible at 10:10 (in 6 min).") {
		t.Fatalf("too soon: %d %s", code, b)
	}
	q.now = q.now.Add(6 * time.Minute)
	q.idle = 30 * time.Second
	if code, b := q.ring(m.ID, `{}`); code != 409 || !strings.Contains(b, "at the computer") {
		t.Fatalf("user at the PC: %d %s", code, b)
	}
	q.idle = time.Hour
	if code, b := q.ring(m.ID, `{}`); code != 200 || !strings.Contains(b, `"rings":2`) || strings.Contains(b, `"alarm":true`) {
		t.Fatalf("second ring: %d %s", code, b)
	}
	if b := q.budget(); len(b) != 2 {
		t.Fatalf("the second ring didn't count: %v", b)
	}
	q.now = q.now.Add(30 * time.Minute)
	if code, b := q.ring(m.ID, `{}`); code != 409 || !strings.Contains(b, "rang twice already") {
		t.Fatalf("third ring: %d %s", code, b)
	}
	// alarm mode: re-rings every 2 minutes outside the budget, at most 5 rings
	q.settings(`{"bypass":true}`)
	a, _ := q.post(`{"kind":"question","title":"Prod down?","timeout":3600}`)
	for i := 1; i <= 5; i++ {
		if code, b := q.ring(a.ID, `{}`); code != 200 || !strings.Contains(b, fmt.Sprintf(`"rings":%d`, i)) || !strings.Contains(b, `"alarm":true`) {
			t.Fatalf("alarm ring %d: %d %s", i, code, b)
		}
		if i == 1 {
			if code, b := q.ring(a.ID, `{}`); code != 409 || !strings.Contains(b, "Next ring possible at 10:42 (in 2 min).") {
				t.Fatalf("alarm too soon: %d %s", code, b)
			}
		}
		q.now = q.now.Add(2 * time.Minute)
	}
	if code, b := q.ring(a.ID, `{}`); code != 409 || !strings.Contains(b, "rang 5 times") {
		t.Fatalf("sixth alarm ring: %d %s", code, b)
	}
	if b := q.budget(); len(b) != 3 { // the two above and this question's first ring
		t.Fatalf("alarm re-rings counted: %v", b)
	}
}

// Alarm mode with "Ring through Silent" off repeats the call, but it rings as a normal call, never as an alarm.
func TestAgentAlarmFollowsPriorityOff(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	q.settings(`{"bypass":true,"priority":false}`)
	v := q.callPost(`{"kind":"question","title":"Deploy?","call":true}`)
	if v.Call != "call" || v.Alarm {
		t.Fatalf("alarm with priority off: %+v", v)
	}
	calls := ofType(q.inbox(t, "android-1"), model.MsgAgentCall)
	if len(calls) != 1 || !strings.Contains(string(calls[0].Body), `"alarm":false`) || !strings.Contains(string(calls[0].Body), `"priority":false`) {
		t.Fatalf("phone: %+v", calls)
	}
	q.now = q.now.Add(2 * time.Minute)
	if code, b := q.ring(v.ID, `{}`); code != 200 || !strings.Contains(b, `"rings":2`) || strings.Contains(b, `"alarm":true`) {
		t.Fatalf("repeated: %d %s", code, b)
	}
	// priority on again: alarm mode is an alarm
	q.settings(`{"priority":true}`)
	if v := q.callPost(`{"kind":"question","title":"Deploy?","call":true}`); v.Call != "priority" || !v.Alarm {
		t.Fatalf("alarm with priority on: %+v", v)
	}
}

// A call tells the phone whether its answer lets something run: a phone never sends such an answer by voice alone.
func TestAgentCallTellsApproval(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	v := q.callPost(`{"kind":"question","title":"Deploy?","options":["Yes","No"],"call":true}`)
	calls := ofType(q.inbox(t, "android-1"), model.MsgAgentCall)
	if len(calls) != 1 || !strings.Contains(string(calls[0].Body), `"approve":false`) {
		t.Fatalf("a question: %+v", calls)
	}
	q.srv.amsg.mu.Lock()
	m := *q.srv.agentFind(v.ID)
	q.srv.amsg.mu.Unlock()
	m.Tool = "Bash"
	q.srv.agentRing(m)
	calls = ofType(q.inbox(t, "android-1"), model.MsgAgentCall)
	if len(calls) != 1 || !strings.Contains(string(calls[0].Body), `"approve":true`) {
		t.Fatalf("a tool prompt: %+v", calls)
	}
}

// The call times are kept with the inbox: a restart doesn't reset the budget; without the file (an older Orbit)
// there are no calls yet.
func TestAgentCallTimesSurviveRestart(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	for range 2 {
		if v := q.callPost(`{"kind":"question","title":"Deploy?","call":true}`); v.Call == "" {
			t.Fatalf("call: %+v", v)
		}
	}
	q.srv.amsg = agentMsgs{} // a restart
	if v := q.callPost(`{"kind":"question","title":"Deploy?","call":true}`); v.Call != "" || !strings.Contains(v.NotCalled, "Call limit") {
		t.Fatalf("after a restart: %+v", v)
	}
	if err := os.Remove(q.srv.agentCallsPath()); err != nil {
		t.Fatal(err)
	}
	q.srv.amsg = agentMsgs{}
	if v := q.callPost(`{"kind":"question","title":"Deploy?","call":true}`); v.Call == "" {
		t.Fatalf("without the file: %+v", v)
	}
	if w := q.req("GET", "/api/agent/messages", local, testKey, ""); !strings.Contains(w.Body.String(), "Deploy?") {
		t.Fatalf("the inbox: %s", w.Body)
	}
}

// A direct call that may not ring still delivers its question (or its news) as it would go without the call, and
// the answer says why; calls switched off too. A call the 10-a-minute message limit refuses takes no place.
func TestAgentRefusedCallDelivers(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	q.callPost(`{"kind":"question","title":"One?","call":true}`)
	q.callPost(`{"kind":"question","title":"Two?","call":true}`)
	q.shown()
	v := q.callPost(`{"kind":"question","title":"Three?","options":["Yes","No"],"call":true,"devices":"all"}`)
	if v.Call != "" || v.State != "open" || v.Kind != "question" || v.Quiet || v.Rings != 0 ||
		v.NotCalled != "Call limit reached: Orbithread allows 2 calls in 10 minutes from all agents together." || v.NextCall != "Next call possible at 10:10 (in 10 min)." {
		t.Fatalf("refused: %+v", v)
	}
	if got := q.shown(); got != "toasts 1, cards 1, opens 0, phone 1" { // asked as a question: here and on the phone
		t.Fatalf("delivered: %s", got)
	}
	q.settings(`{"calls":false}`)
	v = q.callPost(`{"kind":"question","title":"Four?","call":true,"devices":"all"}`)
	if v.Call != "" || v.State != "open" || !strings.Contains(v.NotCalled, "switched off calls") || v.NextCall != "" || !v.NextCallAt.IsZero() {
		t.Fatalf("calls off: %+v", v)
	}
	if code, b := q.ring(v.ID, `{}`); code != 409 || !strings.Contains(b, "switched off calls from AI agents (Settings → AI agents)") {
		t.Fatalf("calls off, ring: %d %s", code, b)
	}
	q.settings(`{"calls":true}`)

	// the message limit refuses first: no place used
	q.now = q.now.Add(time.Hour)
	for range linkRateNotify {
		q.xreq("POST", "/api/x/v1/notify", q.tok, `{"title":"x"}`)
	}
	if w := q.xreq("POST", "/api/x/v1/agent/messages", q.tok, `{"kind":"question","title":"Five?","call":true}`); w.Code != 429 {
		t.Fatalf("over the message limit: %d %s", w.Code, w.Body)
	}
	if b := q.budget(); len(b) != 2 {
		t.Fatalf("the refused post took a place: %v", b)
	}
	q.now = q.now.Add(time.Minute)
	for i := range 2 {
		if v := q.callPost(`{"kind":"question","title":"Six?","call":true}`); v.Call == "" {
			t.Fatalf("call %d after the limit: %+v", i, v)
		}
	}
}

// A priority call that rings in the quiet time isn't hushed: not flagged quiet, not counted when the quiet time ends.
func TestAgentPriorityCallInQuietTimeNotHushed(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	q.settings(`{"quiet":{"until":"2026-11-14T12:00:00Z"}}`)
	q.shown()
	kept, _ := q.post(`{"kind":"question","title":"Roll back?","timeout":7200}`)
	if !kept.Quiet {
		t.Fatalf("not hushed: %+v", kept)
	}
	if code, b := q.ring(kept.ID, `{}`); code != 200 || strings.Contains(b, `"quiet":true`) {
		t.Fatalf("priority through the pause: %d %s", code, b)
	}
	v := q.callPost(`{"kind":"question","title":"Deploy?","call":true}`)
	if v.Call != "priority" || v.Quiet || !v.Until.IsZero() {
		t.Fatalf("direct priority call in the pause: %+v", v)
	}
	if got := q.shown(); got != "toasts 2, cards 2, opens 0, phone 2" { // the two rings alone
		t.Fatalf("the rings: %s", got)
	}
	q.srv.amsg.mu.Lock()
	hushed := slices.Clone(q.srv.amsg.hushed)
	q.srv.amsg.mu.Unlock()
	if len(hushed) != 0 {
		t.Fatalf("counted as kept quiet: %v", hushed)
	}
	q.now = q.now.Add(3 * time.Hour)
	q.srv.agentQuietEnd()
	if got := q.shown(); got != nothingShown {
		t.Fatalf("a summary of rings that rang: %s", got)
	}
}

// Do Not Disturb on this PC: a notification or an alert pops up nowhere here and the answer says so ("dnd"); a
// question still does.
func TestAgentDoNotDisturbAnswers(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	until := q.now.Add(time.Hour)
	q.cfg.Update(func(c *config.Config) error { c.Popups.Quiet = config.Quiet{Until: &until}; return nil })
	q.shown()
	if w := q.xreq("POST", "/api/x/v1/notify", q.tok, `{"title":"Build done","devices":"all"}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"dnd":true`) {
		t.Fatalf("notify: %d %s", w.Code, w.Body)
	}
	if v := q.callPost(`{"kind":"alert","title":"Prod is down","devices":"all"}`); !v.DND {
		t.Fatalf("alert: %+v", v)
	}
	if got := q.shown(); got != "toasts 0, cards 0, opens 0, phone 2" { // the other devices still get both
		t.Fatalf("shown during Do Not Disturb: %s", got)
	}
	if v := q.callPost(`{"kind":"question","title":"Deploy?"}`); v.DND {
		t.Fatalf("question: %+v", v)
	}
	q.cfg.Update(func(c *config.Config) error { c.Popups.Quiet = config.Quiet{}; return nil })
	if w := q.xreq("POST", "/api/x/v1/notify", q.tok, `{"title":"Build done"}`); strings.Contains(w.Body.String(), "dnd") {
		t.Fatalf("notify without Do Not Disturb: %s", w.Body)
	}
}

// Trimming the inbox to 300 never drops a question that is still open.
func TestAgentTrimKeepsOpenQuestions(t *testing.T) {
	var list []*AgentMsg
	for i := range agentMaxKept + 5 {
		m := &AgentMsg{ID: fmt.Sprint(i), Kind: "alert", State: "done"}
		if i < 3 {
			m.Kind, m.State = "question", "open"
		}
		list = append(list, m)
	}
	out := agentTrim(list)
	if len(out) != agentMaxKept || out[0].ID != "0" || out[2].ID != "2" || out[3].ID != "8" {
		t.Fatalf("trimmed: %d, first %s %s %s", len(out), out[0].ID, out[2].ID, out[3].ID)
	}
	if got := agentTrim(list[:10]); len(got) != 10 {
		t.Fatalf("short list trimmed: %d", len(got))
	}
}

// One budget for every agent: this PC's and an agent machine's calls count together; a machine that may not ring
// is refused before anything else.
func TestAgentOneCallBudget(t *testing.T) {
	e, _ := raEnv(t)
	e.srv.opt.UserIdle = func() time.Duration { return time.Hour }
	loc := connectAgent(t, e)
	rtok := raAdd(t, e, true, false)
	for range 2 {
		if w := e.xreq("POST", "/api/x/v1/agent/messages", loc, `{"kind":"question","title":"Deploy?","call":true}`); !strings.Contains(w.Body.String(), `"rings":1`) {
			t.Fatalf("local call: %d %s", w.Code, w.Body)
		}
	}
	w := e.req("POST", "/api/x/v1/agent/messages", raRemote, rtok, `{"kind":"question","title":"Restart the box?","call":true}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Call limit reached") || strings.Contains(w.Body.String(), `"rings"`) {
		t.Fatalf("the machine's call: %d %s", w.Code, w.Body)
	}
	e.cfg.Update(func(c *config.Config) error { c.RemoteAgents[0].Ring = false; return nil })
	if w := e.req("POST", "/api/x/v1/agent/messages", raRemote, rtok, `{"kind":"question","title":"Restart the box?","call":true}`); w.Code != 403 ||
		!strings.Contains(w.Body.String(), "Settings → AI agents → Agents on other machines") {
		t.Fatalf("a machine without the permission: %d %s", w.Code, w.Body)
	}
}

func TestInText(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "in 1 min", 30 * time.Second: "in 1 min", 7 * time.Minute: "in 7 min",
		7*time.Minute + time.Second: "in 8 min", time.Hour: "in 1 h", 125 * time.Minute: "in 2 h 5 min"} {
		if got := inText(d); got != want {
			t.Errorf("%s: %q, want %q", d, got, want)
		}
	}
}
