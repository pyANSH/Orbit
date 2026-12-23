// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
)

// The Morning card (agentmorning.go, docs/PROTOCOL.md 63): one card a day when the user is back after the quiet hours,
// here or on the phone in use, gone everywhere once seen, and kept over a restart.

// newMorningEnv: the night of 14 November begins; nobody has touched the PC for an hour.
func newMorningEnv(t *testing.T) *quietEnv {
	q := newQuietEnv(t)
	q.settings(`{"quiet":{"hours":true}}`)
	q.shown()
	return q
}

// at moves the clock and runs the minute check with the last input idle ago.
func (q *quietEnv) at(day, hour, min int, idle time.Duration) {
	q.t.Helper()
	q.now, q.idle = time.Date(2026, 11, day, hour, min, 0, 0, time.UTC), idle
	q.clock.fire()
	q.srv.morningTick()
	q.srv.bg.Wait()
}

// poll is phone id asking for its inbox with its screen on or off.
func (q *quietEnv) poll(id string, screen bool) []model.Msg {
	q.t.Helper()
	w := q.asPhone(q.t, id, "GET", fmt.Sprintf("/api/inbox?screen=%d", map[bool]int{true: 1}[screen]), "")
	var res struct{ Msgs []model.Msg }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil {
		q.t.Fatalf("poll %s: %d %s", id, w.Code, w.Body)
	}
	return res.Msgs
}

func (q *quietEnv) hookPost(body string) {
	q.t.Helper()
	if w := q.xreq("POST", "/api/x/v1/agent/hook", q.tok, body); w.Code != 200 {
		q.t.Fatalf("hook %s: %d %s", body, w.Code, w.Body)
	}
}

func (q *quietEnv) morning() (title string, lines []morningLine) {
	q.t.Helper()
	var out struct {
		Title string
		Lines []morningLine
	}
	if w := q.req("GET", "/api/agent/morning", local, testKey, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		q.t.Fatalf("morning: %d %s", w.Code, w.Body)
	}
	return out.Title, out.Lines
}

// A night across midnight: what finished, failed, waits and went unanswered, on one card when the user is back at the
// PC; its buttons open the items, and it doesn't come twice.
func TestMorningCardAtPC(t *testing.T) {
	q := newMorningEnv(t)
	report, _ := q.post(`{"kind":"report","agent":"Codex","title":"Refactor done","body":"ok","level":"success"}`)
	q.post(`{"kind":"question","agent":"Codex","title":"Which port?","options":["1","2"],"timeout":600}`)
	read, _ := q.post(`{"kind":"report","agent":"Codex","title":"Read at night","body":"ok"}`)
	q.req("POST", "/api/agent/messages/read", local, testKey, `{"ids":["`+read.ID+`"]}`)
	q.now = time.Date(2026, 11, 15, 2, 0, 0, 0, time.UTC) // the next day
	q.post(`{"kind":"alert","agent":"Claude Code","title":"Build broke","level":"error"}`)
	ask, _ := q.post(`{"kind":"question","agent":"Claude Code","title":"Deploy now?","options":["Yes","No"],"timeout":86400}`)
	q.hookPost(`{"event":"stop","agent":"Claude Code","session":"s1","project":"/x/api","text":"Fixed the login test."}`)
	q.hookPost(`{"event":"end","agent":"Claude Code","session":"s1"}`) // a headless run ends at once
	q.hookPost(`{"event":"stop","agent":"Claude Code","session":"s2","text":"Half way"}`)
	q.hookPost(`{"event":"working","agent":"Claude Code","session":"s2"}`) // at work again: not finished
	q.hookPost(`{"event":"stop","agent":"Gemini CLI","session":"s3","text":"Stopped: rate limit"}`)
	for _, m := range []int{0, 59} { // in the hours, also with the user at the PC, and after them with nobody there
		q.at(15, 6, m, time.Second)
	}
	q.at(15, 7, 0, 30*time.Second) // that input was still in the quiet hours
	q.at(15, 7, 30, time.Hour)
	if got := q.shown(); got != nothingShown {
		t.Fatalf("before the user is back: %s", got)
	}
	q.at(15, 8, 0, 5*time.Second)
	cards := q.cards()
	const title = "Overnight: 1 waits for you, 2 failed, 1 not answered in time, 2 finished"
	if len(cards) != 1 || cards[0].Title != title || len(cards[0].Buttons) != 4 || cards[0].Buttons[0].Label != "Deploy now?" || cards[0].Buttons[3].ID != "open" {
		t.Fatalf("card: %+v", cards)
	}
	if n := q.desk.titles(); len(n) != 1 || n[0] != title {
		t.Fatalf("toast: %v", n)
	}
	got, lines := q.morning()
	var say []string
	for _, l := range lines {
		say = append(say, l.Kind+" "+l.Title)
	}
	if want := "waiting Deploy now?|failed Build broke|failed Stopped: rate limit|missed Which port?|finished Fixed the login test.|finished Refactor done"; got != title ||
		len(lines) != 6 || !sameSet(strings.Split(want, "|"), say) || say[0] != "waiting Deploy now?" || lines[5].ID != report.ID {
		t.Fatalf("lines: %q %q", got, say)
	}
	q.srv.cardClicked(cards[0].ID, "l0")
	if w := q.req("POST", "/api/app/intent", local, testKey, `{}`); q.opens != 1 || !strings.Contains(w.Body.String(), `"open":"agent:`+ask.ID+`"`) {
		t.Fatalf("a line's button: %d opens, %s", q.opens, w.Body)
	}
	q.shown()
	q.poll("android-1", true) // the phone is picked up after it: nothing there
	q.at(15, 8, 1, time.Second)
	if got := q.shown(); got != nothingShown || len(ofType(q.poll("android-1", true), model.MsgAgentMorning)) != 0 {
		t.Fatalf("shown twice: %s", got)
	}
	// put away: the inbox doesn't list it either
	if w := q.req("POST", "/api/agent/morning/seen", local, testKey, `{"close":true}`); w.Code != 200 {
		t.Fatalf("close: %d %s", w.Code, w.Body)
	}
	if _, lines := q.morning(); len(lines) != 0 {
		t.Fatalf("after closing: %+v", lines)
	}
}

func sameSet(a, b []string) bool {
	n := map[string]int{}
	for _, x := range a {
		n[x]++
	}
	for _, x := range b {
		n[x]--
	}
	for _, v := range n {
		if v != 0 {
			return false
		}
	}
	return true
}

// Two phones: the card goes quietly to the one in use, never to the other; opening a line there keeps it on that phone
// until all is read, and the PC doesn't show it any more.
func TestMorningCardOnPhone(t *testing.T) {
	q := newMorningEnv(t)
	q.phone(t, "android-2")
	a, _ := q.post(`{"kind":"report","agent":"Codex","title":"Refactor done","body":"ok"}`)
	b, _ := q.post(`{"kind":"report","agent":"Codex","title":"Docs done","body":"ok"}`)
	q.now = time.Date(2026, 11, 15, 6, 59, 0, 0, time.UTC)
	q.poll("android-1", true) // before the end of the hours: doesn't count
	q.at(15, 7, 0, 8*time.Hour)
	q.now = time.Date(2026, 11, 15, 7, 10, 0, 0, time.UTC)
	q.poll("android-2", false)
	q.at(15, 7, 10, 8*time.Hour)
	if n := len(q.poll("android-1", true)) + len(q.poll("android-2", false)); n != 0 {
		t.Fatalf("sent before the user was back: %d", n)
	}
	q.at(15, 7, 11, 8*time.Hour)
	got := ofType(q.poll("android-1", true), model.MsgAgentMorning)
	if len(got) != 1 || !strings.Contains(string(got[0].Body), `"title":"Overnight: 2 finished"`) || !strings.Contains(string(got[0].Body), a.ID) ||
		!strings.Contains(string(got[0].Body), `"until":"2026-11-15T22:00:00Z"`) {
		t.Fatalf("the phone in use: %+v", got)
	}
	q.poll("android-2", true)
	q.at(15, 7, 12, 8*time.Hour)
	if n := ofType(q.poll("android-2", true), model.MsgAgentMorning); len(n) != 0 || q.shown() != nothingShown {
		t.Fatalf("the other phone or the PC got it too: %+v", n)
	}
	q.asPhone(t, "android-1", "POST", "/api/agent/messages/read", `{"ids":["`+a.ID+`"]}`)
	q.srv.bg.Wait()
	if n := q.poll("android-1", true); len(n) != 0 {
		t.Fatalf("taken away with a line unread: %+v", n)
	}
	q.at(15, 8, 0, time.Second)
	if got := q.shown(); got != nothingShown {
		t.Fatalf("seen on the phone, shown here again: %s", got)
	}
	q.asPhone(t, "android-1", "POST", "/api/agent/messages/read", `{"ids":["`+b.ID+`"]}`)
	q.srv.bg.Wait()
	if n := ofType(q.poll("android-1", true), model.MsgAgentMorningEnd); len(n) != 1 {
		t.Fatalf("all read: the notification stays: %+v", n)
	}
}

// A card nobody looked at on the phone moves to the PC when the user sits down there; it leaves the phone.
func TestMorningCardMovesToPC(t *testing.T) {
	q := newMorningEnv(t)
	q.post(`{"kind":"report","agent":"Codex","title":"Refactor done","body":"ok"}`)
	q.now = time.Date(2026, 11, 15, 7, 10, 0, 0, time.UTC)
	q.poll("android-1", true)
	q.at(15, 7, 10, 8*time.Hour)
	if n := ofType(q.poll("android-1", false), model.MsgAgentMorning); len(n) != 1 {
		t.Fatalf("phone: %+v", n)
	}
	q.at(15, 9, 0, time.Second)
	if c := q.cards(); len(c) != 1 || c[0].Title != "Overnight: 1 finished" {
		t.Fatalf("PC: %+v", c)
	}
	if n := ofType(q.poll("android-1", true), model.MsgAgentMorningEnd); len(n) != 1 {
		t.Fatalf("the phone keeps it: %+v", n)
	}
}

// A restart in the night keeps what a session came to; one after the card doesn't bring it back.
func TestMorningCardRestart(t *testing.T) {
	q := newMorningEnv(t)
	q.hookPost(`{"event":"stop","agent":"Claude Code","session":"s1","text":"Tests are green"}`)
	q.srv.amsg = agentMsgs{}
	q.at(15, 1, 0, time.Hour)
	q.srv.amsg = agentMsgs{}
	q.at(15, 8, 0, time.Second)
	if c := q.cards(); len(c) != 1 || c[0].Title != "Overnight: 1 finished" || c[0].Buttons[0].Label != "Tests are green" {
		t.Fatalf("after a restart: %+v", c)
	}
	q.shown()
	q.srv.amsg = agentMsgs{}
	q.at(15, 8, 5, time.Second)
	if got := q.shown(); got != nothingShown {
		t.Fatalf("again after a restart: %s", got)
	}
}

// Day by day: a quiet night brings no card, a day nobody was back is told with the next, and a second quiet time on
// the same day counts as before instead.
func TestMorningCardDays(t *testing.T) {
	q := newMorningEnv(t)
	q.at(14, 23, 30, time.Hour)
	q.at(15, 8, 0, time.Second)
	if got := q.shown(); got != nothingShown {
		t.Fatalf("nothing happened: %s", got)
	}
	q.at(15, 23, 0, time.Hour)
	q.post(`{"kind":"report","agent":"Codex","title":"Sunday","body":"ok"}`)
	q.at(16, 12, 0, 20*time.Hour) // away all Monday
	q.at(16, 23, 0, 30*time.Hour)
	q.post(`{"kind":"report","agent":"Codex","title":"Monday","body":"ok"}`)
	q.at(17, 8, 0, time.Second)
	if c := q.cards(); len(c) != 1 || c[0].Title != "Overnight: 2 finished" {
		t.Fatalf("both nights: %+v", c)
	}
	q.shown()
	q.now = time.Date(2026, 11, 17, 13, 0, 0, 0, time.UTC)
	q.cfg.Update(func(c *config.Config) error { // the test's own key has run out by now
		c.Agents.Quiet = config.Quiet{Hours: true, From: "13:00", To: "14:00"}
		return nil
	})
	q.post(`{"kind":"report","agent":"Codex","title":"Lunch","body":"ok"}`)
	q.at(17, 14, 1, time.Second)
	if c := q.cards(); len(c) != 1 || c[0].Title != "1 message from an agent while quiet" {
		t.Fatalf("a second time on one day: %+v", c)
	}
	q.shown()
	q.at(18, 13, 30, time.Hour)
	q.post(`{"kind":"report","agent":"Codex","title":"Lunch again","body":"ok"}`)
	q.at(18, 14, 1, time.Second)
	if c := q.cards(); len(c) != 1 || c[0].Title != "In your quiet hours: 1 finished" {
		t.Fatalf("the next day: %+v", c)
	}
}

// A pause that outlasts the hours holds the card back; a muted agent isn't on it; a system without an idle time shows
// it when the hours end, and a phone may still show it while nobody closed it.
func TestMorningCardWaitsAndMutes(t *testing.T) {
	q := newMorningEnv(t)
	q.post(`{"kind":"report","agent":"Codex","title":"Refactor done","body":"ok"}`)
	q.post(`{"kind":"report","agent":"Noisy","title":"Look","body":"ok"}`)
	q.settings(`{"muted":["noisy"],"quiet":{"hours":true,"until":"2026-11-15T09:00:00Z"}}`)
	q.at(15, 8, 0, time.Second)
	if got := q.shown(); got != nothingShown {
		t.Fatalf("during the pause: %s", got)
	}
	q.at(15, 9, 0, 0)
	if c := q.cards(); len(c) != 1 || c[0].Title != "Overnight: 1 finished" {
		t.Fatalf("after the pause: %+v", c)
	}
	q.poll("android-1", true)
	q.at(15, 9, 1, 0)
	if n := ofType(q.poll("android-1", true), model.MsgAgentMorning); len(n) != 1 {
		t.Fatalf("no idle time here: the phone in use shows it too: %+v", n)
	}
	q.asPhone(t, "android-1", "POST", "/api/agent/morning/seen", `{}`)
	if c := q.cards(); len(c) != 0 {
		t.Fatalf("seen on the phone, still here: %+v", c)
	}
}
