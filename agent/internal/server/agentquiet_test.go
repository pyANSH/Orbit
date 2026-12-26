// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Quiet hours, pause and mute for AI agents (agentquiet.go, docs/NOTES.md 6).

// quietEnv is a server with a clock the test moves, one paired phone, Orbit MCP connected, and everything
// an agent message can show counted: toasts, island cards, the dashboard coming up, alerts and calls on the phone.
type quietEnv struct {
	*env
	t     *testing.T
	now   time.Time
	idle  time.Duration
	tok   string
	cards func() []platform.IslandCard
	opens int // the dashboard was brought up
	sub   *eventSub
}

func newQuietEnv(t *testing.T) *quietEnv {
	q := &quietEnv{t: t, now: time.Date(2026, 11, 14, 23, 0, 0, 0, time.UTC), idle: time.Hour}
	q.cards = liveCards(t)
	q.env = vaultEnv(t, func(o *Options) {
		o.Now = func() time.Time { return q.now }
		o.UserIdle = func() time.Duration { return q.idle }
		o.OnShow = func() { q.opens++ }
	})
	q.phone(t, "android-1")
	q.tok = connectAgent(t, q.env)
	q.sub = q.srv.events.subscribe(&auth.Peer{Local: true})
	return q
}

// shown is what the user saw since the last call: toasts, cards now on the island, times the dashboard came up,
// alerts and calls sent to the phone.
func (q *quietEnv) shown() string {
	q.t.Helper()
	q.srv.bg.Wait()
	q.desk.mu.Lock()
	toasts := len(q.desk.notes)
	q.desk.notes = nil
	q.desk.mu.Unlock()
	msgs := q.inbox(q.t, "android-1")
	out := fmt.Sprintf("toasts %d, cards %d, opens %d, phone %d", toasts, len(q.cards()), q.opens,
		len(ofType(msgs, model.MsgAlert))+len(ofType(msgs, model.MsgAgentCall)))
	q.opens = 0
	for _, c := range q.cards() {
		q.srv.HideCard(c.ID)
	}
	return out
}

const nothingShown = "toasts 0, cards 0, opens 0, phone 0"

// post sends an agent message; the raw answer comes back too.
func (q *quietEnv) post(body string) (AgentMsg, string) {
	q.t.Helper()
	w := q.xreq("POST", "/api/x/v1/agent/messages", q.tok, body)
	var m AgentMsg
	json.Unmarshal(w.Body.Bytes(), &m)
	if w.Code != 200 || m.ID == "" {
		q.t.Fatalf("post %s: %d %s", body, w.Code, w.Body)
	}
	return m, w.Body.String()
}

func (q *quietEnv) settings(body string) string {
	q.t.Helper()
	w := q.req("PUT", "/api/agent/settings", local, testKey, body)
	if w.Code != 200 {
		q.t.Fatalf("settings %s: %d %s", body, w.Code, w.Body)
	}
	return w.Body.String()
}

func (q *quietEnv) unread() int {
	var in struct{ Unread int }
	json.Unmarshal(q.req("GET", "/api/agent/messages", local, testKey, "").Body.Bytes(), &in)
	return in.Unread
}

// In the quiet hours a message only reaches the inbox; when they end, one card and one toast count what is unread (the
// Morning card is off here; agentmorning_test.go has it).
func TestAgentQuietHours(t *testing.T) {
	q := newQuietEnv(t)
	q.shown()
	if b := q.settings(`{"morning":false}`); !strings.Contains(b, `"morning":false`) {
		t.Fatalf("morning card off: %s", b)
	}
	if b := q.settings(`{"quiet":{"hours":true}}`); !strings.Contains(b, `"from":"22:00"`) || !strings.Contains(b, `"to":"07:00"`) ||
		!strings.Contains(b, `"quietNow":true`) || !strings.Contains(b, `"quietUntil":"2026-11-15T07:00:00Z"`) {
		t.Fatalf("settings: %s", b)
	}
	takeEvents(q.sub, "agentmsg")
	const until = `"until":"2026-11-15T07:00:00Z"`
	var ids []string
	for _, body := range []string{
		`{"kind":"alert","agent":"Claude Code","title":"Prod is down","devices":"all"}`,
		`{"kind":"question","agent":"Claude Code","title":"Deploy now?","options":["Yes","No"],"devices":"all","timeout":86400}`,
		`{"kind":"report","agent":"Codex","title":"Refactor done","body":"ok","devices":"all"}`,
	} {
		m, raw := q.post(body)
		if !m.Quiet || !strings.Contains(raw, `"quiet":true`) || !strings.Contains(raw, until) {
			t.Fatalf("not marked quiet: %s", raw)
		}
		ids = append(ids, m.ID)
	}
	if got := q.shown(); got != nothingShown {
		t.Fatalf("shown in the quiet hours: %s", got)
	}
	if n := len(takeEvents(q.sub, "agentmsg")); n != 3 || q.unread() != 3 {
		t.Fatalf("the inbox must still get them: %d events, %d unread", n, q.unread())
	}
	// plain notifications and island cards of Orbit MCP: nothing shown, and the answer says so
	for _, r := range [][2]string{{"POST", "/api/x/v1/notify"}, {"PUT", "/api/x/v1/island/build"}} {
		w := q.xreq(r[0], r[1], q.tok, `{"title":"Build finished","devices":"all"}`)
		if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, `"ok":true`) || !strings.Contains(b, `"quiet":true`) || !strings.Contains(b, until) {
			t.Fatalf("%s %s: %d %s", r[0], r[1], w.Code, b)
		}
	}
	if got := q.shown(); got != nothingShown {
		t.Fatalf("a notification or card shown in the quiet hours: %s", got)
	}
	if w := q.req("GET", "/api/notifications", local, testKey, ""); !strings.Contains(w.Body.String(), "Build finished") {
		t.Fatalf("the quiet notification isn't in the list: %s", w.Body)
	}
	// one of the three is read before the morning; a timer that fires early changes nothing
	q.req("POST", "/api/agent/messages/read", local, testKey, `{"ids":["`+ids[2]+`"]}`)
	q.now = time.Date(2026, 11, 15, 6, 59, 0, 0, time.UTC)
	q.clock.fire()
	if got := q.shown(); got != nothingShown {
		t.Fatalf("caught up before the quiet hours ended: %s", got)
	}
	q.now = time.Date(2026, 11, 15, 7, 0, 0, 0, time.UTC)
	q.clock.fire()
	cards := q.cards()
	if len(cards) != 1 || cards[0].Title != "2 messages from agents while quiet" || cards[0].Text != "Claude Code" ||
		len(cards[0].Buttons) != 1 || cards[0].Buttons[0].ID != "open" {
		t.Fatalf("catch-up card: %+v", cards)
	}
	if n := q.desk.titles(); len(n) != 1 || n[0] != "2 messages from agents while quiet" {
		t.Fatalf("catch-up toast: %v", n)
	}
	q.srv.cardClicked(cards[0].ID, "open")
	if w := q.req("POST", "/api/app/intent", local, testKey, `{}`); q.opens != 1 || !strings.Contains(w.Body.String(), `"open":"agent:inbox"`) {
		t.Fatalf("Open: %d opens, intent %s", q.opens, w.Body)
	}
	q.shown()
	q.clock.fire() // told once
	if got := q.shown(); got != nothingShown {
		t.Fatalf("caught up twice: %s", got)
	}
	// the day: everything shows again
	m, raw := q.post(`{"kind":"alert","agent":"Claude Code","title":"Back up","devices":"all"}`)
	if got := q.shown(); m.Quiet || strings.Contains(raw, `"quiet"`) || got != "toasts 1, cards 1, opens 0, phone 1" {
		t.Fatalf("after the quiet hours: %s, %s", got, raw)
	}
	if w := q.xreq("POST", "/api/x/v1/notify", q.tok, `{"title":"Build finished"}`); strings.TrimSpace(w.Body.String()) != `{"ok":true}` {
		t.Fatalf("notify answer changed: %s", w.Body)
	}
}

// A pause hushes like the hours; Resume ends it at once and catches up. Bad settings are refused.
func TestAgentPauseAndSettings(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	q.shown()
	if b := q.req("GET", "/api/agent/settings", local, testKey, "").Body.String(); !strings.Contains(b, `"calls":true`) ||
		!strings.Contains(b, `"fullPage":false`) || !strings.Contains(b, `"quietNow":false`) || !strings.Contains(b, `"muted":[]`) ||
		!strings.Contains(b, `"known":[]`) || !strings.Contains(b, `"quiet":{"from":"22:00","to":"07:00"}`) || strings.Contains(b, "quietUntil") {
		t.Fatalf("defaults: %s", b)
	}
	if b := q.settings(`{"quiet":{"until":"2026-11-14T11:00:00Z"}}`); !strings.Contains(b, `"quietNow":true`) ||
		!strings.Contains(b, `"quietUntil":"2026-11-14T11:00:00Z"`) || !strings.Contains(b, `"until":"2026-11-14T11:00:00Z"`) {
		t.Fatalf("pause: %s", b)
	}
	if m, raw := q.post(`{"kind":"question","agent":"Codex","title":"Merge?","devices":"all"}`); !m.Quiet || !strings.Contains(raw, `"until":"2026-11-14T11:00:00Z"`) {
		t.Fatalf("not paused: %s", raw)
	}
	if got := q.shown(); got != nothingShown {
		t.Fatalf("shown during a pause: %s", got)
	}
	// the other settings don't touch the pause, and a longer pause moves the end
	if b := q.settings(`{"calls":false}`); !strings.Contains(b, `"quietNow":true`) || !strings.Contains(b, `"calls":false`) {
		t.Fatalf("calls off: %s", b)
	}
	q.settings(`{"quiet":{"until":"2026-11-14T12:00:00Z"}}`)
	q.now = time.Date(2026, 11, 14, 11, 0, 0, 0, time.UTC)
	q.clock.fire()
	if got := q.shown(); got != nothingShown {
		t.Fatalf("caught up at the old end: %s", got)
	}
	// Resume: the card comes at once
	if b := q.settings(`{"quiet":{}}`); !strings.Contains(b, `"quietNow":false`) {
		t.Fatalf("resume: %s", b)
	}
	if n := q.desk.titles(); len(n) != 1 || n[0] != "1 message from an agent while quiet" {
		t.Fatalf("catch-up after Resume: %v", n)
	}
	if got := q.shown(); got != "toasts 1, cards 1, opens 0, phone 0" {
		t.Fatalf("catch-up after Resume: %s", got)
	}
	// validation
	for body, want := range map[string]string{
		`{"quiet":{"hours":true,"from":"8:00","to":"09:00"}}`:  "times like",
		`{"quiet":{"hours":true,"from":"08:00","to":"08:00"}}`: "differ",
		`{"quiet":{"until":"2026-11-22T11:00:01Z"}}`:           "7 days",
		`{"muted":["` + strings.Repeat("x", 65) + `"]}`:        "64 characters",
		`{"muted":[` + manyNames(33) + `]}`:                    "at most 32",
	} {
		if w := q.req("PUT", "/api/agent/settings", local, testKey, body); w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	// round trip: muted names once whatever their case, full page off, the hours kept; known = who wrote, newest first
	q.post(`{"kind":"report","agent":"Claude Code","title":"Done","save":false}`)
	b := q.settings(`{"quiet":{"hours":true,"from":"23:30","to":"06:15"},"muted":[" Codex ","codex","Backup agent",""],"fullPage":true,"finishedOnly":true,"quietPriority":false,"gaming":{"auto":true}}`)
	for _, want := range []string{`"quiet":{"hours":true,"from":"23:30","to":"06:15"}`, `"muted":["Codex","Backup agent"]`, `"fullPage":true`,
		`"finishedOnly":true`, `"quietPriority":false`, `"gaming":{"auto":true,"on":false}`, `"gamingNow":false`,
		`"known":["Claude Code","Codex"]`, `"calls":false`, `"quietNow":false`} {
		if !strings.Contains(b, want) {
			t.Errorf("round trip: no %s in %s", want, b)
		}
	}
	if got := q.req("GET", "/api/agent/settings", local, testKey, "").Body.String(); got != b {
		t.Fatalf("GET differs from PUT:\n%s\n%s", got, b)
	}
	if c := q.cfg.Get().Agents; !c.FullPage || !c.QuietPriorityOff || !c.Gaming.Auto || len(c.Muted) != 2 || c.Quiet.Until != nil {
		t.Fatalf("stored: %+v", c)
	}
}

func manyNames(n int) string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf(`"agent %d"`, i)
	}
	return strings.Join(names, ",")
}

// A muted agent (by the name it shows, or its extension's name) is hushed for good and never counted.
func TestAgentMute(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	q.settings(`{"muted":["claude code"]}`)
	q.shown()
	m, raw := q.post(`{"kind":"alert","agent":"Claude Code","title":"Look","devices":"all"}`)
	if got := q.shown(); !m.Quiet || !m.Until.IsZero() || strings.Contains(raw, `"until"`) || got != nothingShown {
		t.Fatalf("muted by name: %s, %s", got, raw)
	}
	if m, _ := q.post(`{"kind":"alert","agent":"Codex","title":"Look","devices":"all"}`); m.Quiet || q.shown() != "toasts 1, cards 1, opens 0, phone 1" {
		t.Fatal("another agent was hushed too")
	}
	// the name an agent gives with a notification or a card mutes those as well
	for _, r := range [][2]string{{"POST", "/api/x/v1/notify"}, {"PUT", "/api/x/v1/island/build"}} {
		w := q.xreq(r[0], r[1], q.tok, `{"agent":"Claude Code","title":"Build finished","devices":"all"}`)
		if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, `"quiet":true`) || strings.Contains(b, "until") {
			t.Fatalf("%s: %d %s", r[1], w.Code, b)
		}
		if w := q.xreq(r[0], r[1], q.tok, `{"agent":"Codex","title":"Build finished"}`); strings.Contains(w.Body.String(), "quiet") {
			t.Fatalf("%s for another agent: %s", r[1], w.Body)
		}
	}
	if got := q.shown(); got != "toasts 1, cards 1, opens 0, phone 0" {
		t.Fatalf("muted notification or card: %s", got)
	}
	// by the connection's name (Orbit MCP): everything the agents send
	q.settings(`{"muted":["orbit mcp"]}`)
	if m, _ := q.post(`{"kind":"question","agent":"Codex","title":"Merge?","devices":"all"}`); !m.Quiet {
		t.Fatal("muted by the connection's name: not hushed")
	}
	q.xreq("POST", "/api/x/v1/notify", q.tok, `{"title":"Build finished","devices":"all"}`)
	if got := q.shown(); got != nothingShown {
		t.Fatalf("muted by the connection's name: %s", got)
	}
	// muted is not a quiet time: no timer, no "while quiet" card, also after unmuting
	q.settings(`{"muted":[]}`)
	q.clock.fire()
	if got := q.shown(); got != nothingShown {
		t.Fatalf("a muted agent was counted: %s", got)
	}
	// hushed by a pause, then muted before it ends: not counted either
	q.settings(`{"quiet":{"until":"2026-11-14T11:00:00Z"}}`)
	q.post(`{"kind":"alert","agent":"Codex","title":"Look"}`)
	q.settings(`{"muted":["Codex"],"quiet":{}}`)
	if got := q.shown(); got != nothingShown {
		t.Fatalf("muted since: %s", got)
	}
}

// "Open alerts and calls over everything" is off by default: an alert shows on the island and as a toast, the
// dashboard stays where it is. On, the dashboard comes up too.
func TestAgentFullPage(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	q.shown()
	m, _ := q.post(`{"kind":"alert","agent":"Codex","title":"Look","devices":"all"}`)
	cards := q.cards()
	if len(cards) != 1 || cards[0].Buttons[len(cards[0].Buttons)-1].ID != "open" {
		t.Fatalf("card: %+v", cards)
	}
	if got := q.shown(); m.Quiet || got != "toasts 1, cards 1, opens 0, phone 1" {
		t.Fatalf("alert by default: %s", got)
	}
	// a direct call: the urgent card and the phones, no window
	q.post(`{"kind":"question","agent":"Codex","title":"Roll back?","options":["Yes","No"],"call":true}`)
	q.srv.bg.Wait()
	if c := q.cards(); len(c) != 1 || !strings.HasPrefix(c[0].Title, "Calling your phones") || len(c[0].Buttons) != 3 {
		t.Fatalf("call card: %+v", c)
	}
	if got := q.shown(); got != "toasts 2, cards 1, opens 0, phone 1" {
		t.Fatalf("call by default: %s", got)
	}
	q.settings(`{"fullPage":true}`)
	q.post(`{"kind":"alert","agent":"Codex","title":"Look"}`)
	if got := q.shown(); got != "toasts 1, cards 1, opens 1, phone 0" {
		t.Fatalf("alert with full page on: %s", got)
	}
}

// Gaming mode: by hand or while a full-screen game runs, agents stay quiet, a normal call is refused, and a
// priority call (the default) still rings unless quietPriority is off.
func TestAgentGamingMode(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	game := false
	q.srv.opt.GameRunning = func() bool { return game }
	gameAutoInstant(t)
	q.settings(`{"gaming":{"auto":true}}`)
	q.shown()
	if m, _ := q.post(`{"kind":"alert","agent":"Codex","title":"Look"}`); m.Quiet {
		t.Fatal("hushed without a game")
	}
	q.shown()
	game = true
	q.srv.gameStep()
	m, raw := q.post(`{"kind":"question","agent":"Codex","title":"Roll back prod?","options":["Yes","No"],"timeout":7200}`)
	if got := q.shown(); !m.Quiet || got != nothingShown || !strings.Contains(raw, `"until"`) {
		t.Fatalf("question while gaming: %s %s", got, raw)
	}
	call := func(body string) (int, string) {
		w := q.xreq("POST", "/api/x/v1/agent/messages/"+m.ID+"/call", q.tok, body)
		return w.Code, w.Body.String()
	}
	if code, b := call(`{"priority":false}`); code != 409 || !strings.Contains(b, "playing a game") {
		t.Fatalf("normal call while gaming: %d %s", code, b)
	}
	q.settings(`{"quietPriority":false}`)
	if code, b := call(`{}`); code != 409 || !strings.Contains(b, "not even priority") {
		t.Fatalf("priority with quietPriority off: %d %s", code, b)
	}
	q.settings(`{"quietPriority":true}`)
	if code, b := call(`{}`); code != 200 || !strings.Contains(b, `"call":"priority"`) {
		t.Fatalf("priority while gaming: %d %s", code, b)
	}
	// by hand: on for 2 hours, then off again
	game = false
	q.srv.gameStep()
	b := q.settings(`{"gaming":{"on":true,"hours":2}}`)
	if !strings.Contains(b, `"gamingNow":true`) || !strings.Contains(b, `"until":"2026-11-14T12:00:00Z"`) {
		t.Fatalf("gaming by hand: %s", b)
	}
	if m, _ := q.post(`{"kind":"alert","agent":"Codex","title":"Look"}`); !m.Quiet {
		t.Fatal("not hushed in gaming mode")
	}
	if w := q.req("PUT", "/api/agent/settings", local, testKey, `{"gaming":{"on":true,"hours":13}}`); w.Code != 400 {
		t.Fatalf("13 hours: %d", w.Code)
	}
	if b := q.settings(`{"gaming":{"on":false}}`); !strings.Contains(b, `"gamingNow":false`) {
		t.Fatalf("off: %s", b)
	}
}

// Calls in quiet time: a normal call is refused and remembered, a priority call (the default) still breaks
// through unless priority calls are off, and a muted agent never rings.
func TestAgentCallsInQuietTime(t *testing.T) {
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	m, _ := q.post(`{"kind":"question","agent":"Codex","title":"Roll back prod?","options":["Yes","No"],"timeout":7200}`)
	call := func(id, body string) (int, string) {
		w := q.xreq("POST", "/api/x/v1/agent/messages/"+id+"/call", q.tok, body)
		return w.Code, w.Body.String()
	}
	q.settings(`{"quiet":{"until":"2026-11-14T12:00:00Z"},"bypass":true}`) // alarm mode doesn't get through either
	q.shown()
	if code, b := call(m.ID, `{"priority":false,"reason":"prod down"}`); code != 409 || !strings.Contains(b, "Agents are paused until 12:00. The question is in the inbox") {
		t.Fatalf("normal call during a pause: %d %s", code, b)
	}
	if got := q.shown(); got != nothingShown {
		t.Fatalf("a refused call showed something: %s", got)
	}
	q.settings(`{"priority":false}`) // every call a normal one: nothing rings in the pause
	if code, b := call(m.ID, `{}`); code != 409 || !strings.Contains(b, "paused") {
		t.Fatalf("call with priority off: %d %s", code, b)
	}
	q.settings(`{"priority":true}`)
	if code, b := call(m.ID, `{"reason":"prod down"}`); code != 200 || !strings.Contains(b, `"call":"priority"`) {
		t.Fatalf("priority through the pause: %d %s", code, b)
	}
	if got := q.shown(); got != "toasts 1, cards 1, opens 0, phone 1" {
		t.Fatalf("the priority call: %s", got)
	}
	// a direct normal call in quiet time: the question is kept, nothing rings, and the answer says so
	d, raw := q.post(`{"kind":"question","agent":"Codex","title":"Deploy?","call":true,"priority":false,"reason":"blocked","devices":"all"}`)
	if got := q.shown(); !d.Quiet || d.Call != "" || d.Rings != 0 || d.QuietCall.IsZero() || !strings.Contains(raw, `"until":"2026-11-14T12:00:00Z"`) || got != nothingShown {
		t.Fatalf("direct call during a pause: %s, %s", got, raw)
	}
	// muted: no call at all, priority or not
	q.settings(`{"quiet":{},"muted":["Codex"]}`)
	q.shown()
	for _, body := range []string{`{}`, `{"priority":true}`} {
		if code, b := call(m.ID, body); code != 409 || !strings.Contains(b, "Codex is muted in Orbithread") {
			t.Fatalf("muted call %s: %d %s", body, code, b)
		}
	}
	if d, _ := q.post(`{"kind":"question","agent":"Codex","title":"Deploy?","call":true}`); !d.Quiet || d.Call != "" || !d.QuietCall.IsZero() {
		t.Fatalf("muted direct call: %+v", d)
	}
	if got := q.shown(); got != nothingShown {
		t.Fatalf("a muted agent's call: %s", got)
	}
	// quiet over and unmuted: calls ring as before
	q.settings(`{"muted":[],"bypass":false}`)
	n, _ := q.post(`{"kind":"question","agent":"Codex","title":"Deploy?"}`)
	if code, b := call(n.ID, `{}`); code != 200 || !strings.Contains(b, `"call":"priority"`) {
		t.Fatalf("call after the quiet time: %d %s", code, b)
	}
}

// Gaming mode as a device action and a Home shortcut (PROTOCOL 18.1): gaming_on turns it on for 3 hours, the
// status says so, gaming_off and the "gaming" shortcut turn it off; a paired device needs the power permission.
func TestGamingShortcut(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "linux"
	q := newQuietEnv(t)
	q.now = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	game := false
	q.srv.opt.GameRunning = func() bool { return game }
	gameAutoInstant(t)
	if p := actionPerm(model.ActGamingOn); p != auth.PermPower || actionPerm(model.ActGamingOff) != auth.PermPower {
		t.Fatalf("gaming needs %q", p)
	}
	status := func() model.Status {
		st := model.Status{Actions: SupportedActions(q.srv.cfg.Get(), false, false)}
		q.srv.live(&st)
		return st
	}
	if st := status(); st.Gaming || st.GamingUntil != nil {
		t.Fatalf("off at first: %+v", st)
	}
	res, _, aerr := q.srv.runLocal(model.ActionRequest{Action: model.ActGamingOn})
	if aerr != nil || !strings.Contains(res.Message, "gaming mode for 3 hours") {
		t.Fatalf("gaming_on: %+v %+v", res, aerr)
	}
	if st := status(); !st.Gaming || st.GamingUntil == nil || !st.GamingUntil.Equal(q.now.Add(3*time.Hour)) {
		t.Fatalf("on by hand: %+v", st)
	}
	if b := q.settings(`{}`); !strings.Contains(b, `"until":"2026-11-14T13:00:00Z"`) {
		t.Fatalf("settings don't show it: %s", b)
	}
	if _, _, aerr := q.srv.runLocal(model.ActionRequest{Action: model.ActGamingOff}); aerr != nil {
		t.Fatalf("gaming_off: %+v", aerr)
	}
	if st := status(); st.Gaming {
		t.Fatalf("still on: %+v", st)
	}
	// a full-screen game with the auto switch: on, without an end time
	q.settings(`{"gaming":{"auto":true}}`)
	game = true
	q.srv.gameStep()
	if st := status(); !st.Gaming || st.GamingUntil != nil {
		t.Fatalf("on for a game: %+v", st)
	}
	game = false
	q.srv.gameStep()
	// the island's shortcut: on, then off again
	for i, want := range []bool{true, false} {
		if err := q.srv.RunHomeShortcut("gaming"); err != nil {
			t.Fatalf("shortcut %d: %v", i, err)
		}
		if st := status(); st.Gaming != want {
			t.Fatalf("shortcut %d: gaming %v", i, st.Gaming)
		}
	}
}

// An agent machine on which a muted agent name was seen is muted under any name; this PC's own connection, which
// every agent here shares, is not (ai-agents 8).
func TestAgentMachineMutedUnderAnyName(t *testing.T) {
	e, _ := raEnv(t)
	tok, _ := raPaired(t, e, true, true)
	post := func(agent string) string {
		t.Helper()
		w := e.req("POST", "/api/x/v1/notify", raRemote, tok, `{"agent":"`+agent+`","title":"Done"}`)
		if w.Code != 200 {
			t.Fatalf("notify %s: %d %s", agent, w.Code, w.Body)
		}
		return w.Body.String()
	}
	if b := post("Codex"); strings.Contains(b, "quiet") {
		t.Fatalf("before muting: %s", b)
	}
	if _, err := e.cfg.Update(func(c *config.Config) error { c.Agents.Muted = []string{"codex"}; return nil }); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"Codex", "Codex.", "Helper"} {
		if b := post(n); !strings.Contains(b, `"quiet":true`) {
			t.Errorf("%s on the muted machine: %s", n, b)
		}
	}
	local := connectAgent(t, e)
	if w := e.xreq("POST", "/api/x/v1/notify", local, `{"agent":"Helper","title":"Done"}`); w.Code != 200 || strings.Contains(w.Body.String(), "quiet") {
		t.Errorf("this PC's connection: %d %s", w.Code, w.Body)
	}
}

// A hushed notify says why: quiet hours, a pause, gaming mode or a game (the MCP tells the agent the true reason).
func TestAgentQuietReason(t *testing.T) {
	e := newEnv(t, nil)
	tok := connectAgent(t, e)
	running := false
	e.srv.opt.GameRunning = func() bool { return running }
	gameAutoInstant(t)
	later := e.srv.opt.Now().Add(time.Hour).UTC()
	for _, c := range []struct {
		set  func(c *config.Config)
		game bool
		want string
	}{
		{func(c *config.Config) { c.Agents.Gaming.Until = &later }, false, "gaming"},
		{func(c *config.Config) { c.Agents.Gaming.Until = nil; c.Agents.Gaming.Auto = true }, true, "game"},
		{func(c *config.Config) { c.Agents.Gaming.Auto = false; c.Agents.Quiet.Until = &later }, false, "paused"},
	} {
		if _, err := e.cfg.Update(func(cf *config.Config) error { c.set(cf); return nil }); err != nil {
			t.Fatal(err)
		}
		running = c.game
		e.srv.gameStep()
		w := e.xreq("POST", "/api/x/v1/notify", tok, `{"title":"Done"}`)
		var a struct {
			Quiet  bool
			Reason string
			Until  time.Time
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil || !a.Quiet || a.Reason != c.want || a.Until.IsZero() {
			t.Errorf("%s: %d %s", c.want, w.Code, w.Body)
		}
	}
}
