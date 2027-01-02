// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Live calls (livecall.go): an agent and the user talk back and forth while it works.

const livePID = 4242

type liveEnv struct {
	*env
	t      *testing.T
	tok    string
	cards  func() []platform.IslandCard
	sub    *eventSub
	mu     sync.Mutex
	at     time.Time
	dead   map[int]bool // processes that don't run
	logged []string
}

// newLiveEnv has a phone with the live call screen ("pixel") and one with an older app ("old"), and a clock that only
// moves by pass. Nothing ticks by itself.
func newLiveEnv(t *testing.T) *liveEnv {
	h := &liveEnv{t: t, at: time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC), dead: map[int]bool{}}
	tick, every, poll, alive, wake, log := liveTickEvery, livePublishEvery, livePoll, livePIDAlive, agentWakePoll, logf
	liveTickEvery, livePublishEvery, livePoll, agentWakePoll = 0, time.Hour, 5*time.Millisecond, 5*time.Millisecond
	livePIDAlive = func(pid int) bool { h.mu.Lock(); defer h.mu.Unlock(); return !h.dead[pid] }
	logf = func(f string, a ...any) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.logged = append(h.logged, fmt.Sprintf(f, a...))
	}
	// this server's own list: islandCardsSet is shared with whatever an earlier test left running
	h.cards = func() (out []platform.IslandCard) {
		st := h.srv.cardState()
		st.mu.Lock()
		defer st.mu.Unlock()
		for _, e := range st.list {
			if strings.HasPrefix(e.card.ID, "agent:") {
				out = append(out, e.card)
			}
		}
		return out
	}
	h.env = vaultEnv(t, func(o *Options) {
		o.Now = h.now
		o.UserIdle = func() time.Duration { return time.Hour }
	})
	t.Cleanup(func() {
		h.srv.liveStop()
		h.srv.amsg.mu.Lock()
		h.srv.amsg.list = nil // a call that waits rings no later test
		h.srv.amsg.mu.Unlock()
		h.srv.bg.Wait()
		st := h.srv.cardState() // … and no card's timer shows the rest there
		st.push.Lock()
		st.mu.Lock()
		st.list = nil
		if st.timer != nil {
			st.timer.Stop()
		}
		st.mu.Unlock()
		st.push.Unlock()
		liveTickEvery, livePublishEvery, livePoll, livePIDAlive, agentWakePoll, logf = tick, every, poll, alive, wake, log
	})
	for _, id := range []string{"pixel", "old"} {
		ip, tok := h.phoneAuth(t, id)
		b, _ := json.Marshal(model.Report{ID: id, Name: id, Kind: "phone", LiveCalls: id == "pixel"})
		if w := h.req("POST", "/api/report", ip+":1", tok, string(b)); w.Code != 200 {
			t.Fatalf("report: %d %s", w.Code, w.Body)
		}
	}
	h.tok = connectAgent(t, h.env)
	h.sub = h.srv.events.subscribe(&auth.Peer{Local: true})
	return h
}

func (h *liveEnv) now() time.Time { h.mu.Lock(); defer h.mu.Unlock(); return h.at }

func (h *liveEnv) pass(d time.Duration) {
	h.mu.Lock()
	h.at = h.at.Add(d)
	h.mu.Unlock()
	h.srv.liveTick()
}

const liveOpening = "SECRETOPENING I start with the login page."

func liveBody(more string) string {
	return `{"topic":"Login page","opening":"` + liveOpening + `","reason":"Two choices to make","agent":"Claude Code","session":"mcp-1","pid":4242,"project":"/home/me/site"` + more + `}`
}

func (h *liveEnv) openRaw(body string) (int, liveAgentAnswer, string) {
	h.t.Helper()
	w := h.xreq("POST", "/api/x/v1/agent/live", h.tok, body)
	var a liveAgentAnswer
	json.Unmarshal(w.Body.Bytes(), &a)
	return w.Code, a, w.Body.String()
}

func (h *liveEnv) open() string {
	h.t.Helper()
	code, a, b := h.openRaw(liveBody(""))
	if code != 200 || a.Call == nil || a.Call.State != liveRinging {
		h.t.Fatalf("open: %d %s", code, b)
	}
	return a.Call.ID
}

// as sends a request as a phone ("" = this PC's dashboard); the answer must have status code.
func (h *liveEnv) as(who, method, path, body string, code int) *httptest.ResponseRecorder {
	h.t.Helper()
	var w *httptest.ResponseRecorder
	if who == "" {
		w = h.req(method, path, local, testKey, body)
	} else {
		w = h.asPhone(h.t, who, method, path, body)
	}
	if w.Code != code {
		h.t.Fatalf("%s %s as %q: %d (want %d) %s", method, path, who, w.Code, code, w.Body)
	}
	return w
}

func (h *liveEnv) view(id string) liveView {
	h.t.Helper()
	var v liveView
	json.Unmarshal(h.as("pixel", "GET", "/api/agent/live/"+id, "", 200).Body.Bytes(), &v)
	return v
}

func (h *liveEnv) join(id, who, mode string) {
	h.t.Helper()
	h.as(who, "POST", "/api/agent/live/"+id+"/join", `{"mode":"`+mode+`"}`, 200)
}

func (h *liveEnv) line(id, who, cid, text string) int {
	h.t.Helper()
	b, _ := json.Marshal(map[string]any{"cid": cid, "text": text, "spoken": true})
	var out struct{ Seq int }
	json.Unmarshal(h.as(who, "POST", "/api/agent/live/"+id+"/lines", string(b), 200).Body.Bytes(), &out)
	return out.Seq
}

func (h *liveEnv) agent(method, path, body string, code int) liveAgentAnswer {
	h.t.Helper()
	w := h.xreq(method, "/api/x/v1/agent/live"+path, h.tok, body)
	if w.Code != code {
		h.t.Fatalf("agent %s %s: %d (want %d) %s", method, path, w.Code, code, w.Body)
	}
	var a liveAgentAnswer
	json.Unmarshal(w.Body.Bytes(), &a)
	return a
}

func (h *liveEnv) ack(t *liveTake, code int) {
	h.t.Helper()
	if t == nil {
		h.t.Fatal("nothing to take")
	}
	h.agent("POST", "/ack", `{"lease":"`+t.Lease+`"}`, code)
}

func (h *liveEnv) hook(body string) hookAnswer {
	h.t.Helper()
	w := h.xreq("POST", "/api/x/v1/agent/hook", h.tok, body)
	var a hookAnswer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil {
		h.t.Fatalf("hook %s: %d %s", body, w.Code, w.Body)
	}
	return a
}

// toolDone is a PostToolUse hook that can hand words over.
func (h *liveEnv) toolDone(session string, pid int, project string) *liveTake {
	h.t.Helper()
	return h.hook(fmt.Sprintf(`{"event":"tool_done","agent":"Claude Code","session":%q,"pid":%d,"project":%q,"tool":"Bash","summary":"ls","live":true}`, session, pid, project)).Live
}

func said(t *liveTake) string {
	if t == nil {
		return ""
	}
	var out []string
	for _, l := range t.Lines {
		out = append(out, l.Text)
	}
	return strings.Join(out, "|")
}

func (h *liveEnv) msg(id string) *AgentMsg {
	h.srv.amsg.mu.Lock()
	defer h.srv.amsg.mu.Unlock()
	if m := h.srv.agentFind(id); m != nil {
		c := *m
		return &c
	}
	return nil
}

func TestLiveCallTalk(t *testing.T) {
	h := newLiveEnv(t)
	takeEvents(h.sub, "livecall")
	code, a, raw := h.openRaw(liveBody(`,"options":["Google","Email"]`))
	if code != 200 || a.Call == nil || a.Call.State != liveRinging || a.Call.Mode != "voice" || a.Call.Joined || a.Message != nil {
		t.Fatalf("open: %d %s", code, raw)
	}
	id := a.Call.ID
	// both phones ring as for call_me, never as a priority call; the new app also learns what it is
	for _, p := range []string{"pixel", "old"} {
		calls := ofType(h.inbox(t, p), model.MsgAgentCall)
		if len(calls) != 1 {
			t.Fatalf("%s: %d calls", p, len(calls))
		}
		var b struct {
			ID, Title, Body string
			Priority, Alarm bool
			Options         []string
			Live            struct {
				ID, Topic string
				Quiet     *bool
			}
		}
		json.Unmarshal(calls[0].Body, &b)
		if b.Priority || b.Alarm || b.Live.ID != id || b.Live.Topic != "Login page" || b.Live.Quiet == nil || *b.Live.Quiet || len(b.Options) != 2 ||
			b.Title+b.Body != liveOpening {
			t.Fatalf("%s: agent_call %s", p, calls[0].Body)
		}
	}
	v := h.view(id)
	if v.State != liveRinging || v.First != 1 || v.Last != 1 || v.Lines[0].From != "agent" || v.Lines[0].Text != liveOpening || len(v.Lines[0].Options) != 2 || v.Device != "Desk" || v.Project != "site" {
		t.Fatalf("view: %+v", v)
	}
	h.srv.bg.Wait()
	var card *platform.IslandCard
	for _, c := range h.cards() {
		if c.ID == "agent:"+v.Msg {
			card = &c
		}
	}
	if card == nil || !strings.Contains(card.Title, "wants to talk") || card.Text != "Login page" || card.Buttons[0].ID != "open" {
		t.Fatalf("card: %+v", card)
	}
	h.join(id, "pixel", "voice")
	if v = h.view(id); v.State != liveVoice || v.VoiceBy != "pixel" || v.Joined.IsZero() {
		t.Fatalf("joined: %+v", v)
	}
	if m := h.msg(v.Msg); m.State != "answered" || len(h.cards()) != 0 {
		t.Fatalf("still rings here: %+v %v", m, h.cards())
	}
	for _, p := range []string{"pixel", "old"} {
		if ends := ofType(h.inbox(t, p), model.MsgAgentCallEnd); len(ends) != 1 || !strings.Contains(string(ends[0].Body), `"answered"`) {
			t.Fatalf("%s keeps ringing: %v", p, ends)
		}
	}
	// both ways, in order
	h.line(id, "pixel", "c1", "use Google first")
	h.agent("POST", "/"+id+"/say", `{"sayId":"s1","text":"Good, Google it is.","options":["Go on"]}`, 200)
	h.line(id, "", "c1", "typed at the desk") // the same cid from another device is another line
	v = h.view(id)
	var lines []string
	for i, l := range v.Lines {
		if l.Seq != i+1 {
			t.Fatalf("seq: %+v", v.Lines)
		}
		lines = append(lines, l.From+":"+l.Text)
	}
	if got := strings.Join(lines[1:], "|"); got != "user:use Google first|agent:Good, Google it is.|user:typed at the desk" {
		t.Fatal(got)
	}
	if v.Lines[1].Heard || v.State != liveVoice {
		t.Fatalf("%+v", v)
	}
	a = h.agent("GET", "/"+id, "", 200)
	if said(a.Take) != "use Google first|typed at the desk" || a.Take.Lines[0].By != "Dev pixel" || !a.Take.Lines[0].Spoken {
		t.Fatalf("take: %+v", a.Take)
	}
	h.ack(a.Take, 200)
	h.ack(a.Take, 200) // the answer got lost: again
	if v = h.view(id); !v.Lines[1].Heard || !v.Lines[3].Heard {
		t.Fatalf("not heard: %+v", v.Lines)
	}
	if a = h.agent("GET", "/"+id, "", 200); a.Take != nil {
		t.Fatalf("told twice: %+v", a.Take)
	}
	// the dashboard takes the voice from nobody; another phone does
	h.join(id, "", "voice")
	if v = h.view(id); v.VoiceBy != "pixel" {
		t.Fatalf("the dashboard holds the voice: %+v", v)
	}
	h.as("old", "POST", "/api/agent/live/"+id+"/mode", `{"mode":"text"}`, 409)
	h.join(id, "old", "voice")
	if v = h.view(id); v.VoiceBy != "old" || v.State != liveVoice {
		t.Fatalf("taken over: %+v", v)
	}
	h.as("old", "POST", "/api/agent/live/"+id+"/mode", `{"mode":"text","why":"dnd"}`, 200)
	if a = h.agent("GET", "/"+id, "", 200); a.Call.State != liveText || a.Call.Mode != "text" || a.Call.Why != "dnd" {
		t.Fatalf("text: %+v", a.Call)
	}
	h.as("pixel", "POST", "/api/agent/live/"+id+"/mode", `{"mode":"voice"}`, 200)
	if v = h.view(id); v.VoiceBy != "pixel" || v.State != liveVoice {
		t.Fatalf("voice again: %+v", v)
	}
	// "do X, bye": the words and the end still reach the agent, once
	h.line(id, "pixel", "c2", "and push it, bye")
	h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200)
	h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200)
	h.as("pixel", "POST", "/api/agent/live/"+id+"/lines", `{"cid":"c3","text":"more"}`, 409)
	h.as("pixel", "POST", "/api/agent/live/"+id+"/join", `{"mode":"text"}`, 409)
	h.agent("POST", "/"+id+"/say", `{"sayId":"s2","text":"Hello?"}`, 409)
	h.pass(20 * time.Minute)
	a = h.agent("GET", "/"+id, "", 200)
	if said(a.Take) != "and push it, bye" || a.Take.Ended != liveByUser || a.Call.State != liveEnded || a.Call.EndReason != liveByUser {
		t.Fatalf("after the end: %+v %+v", a.Call, a.Take)
	}
	h.ack(a.Take, 200)
	if a = h.agent("GET", "/"+id, "", 200); a.Take != nil {
		t.Fatalf("the end twice: %+v", a.Take)
	}
	// events: only the newest lines, rev never goes back
	rev := 0
	evs := takeEvents(h.sub, "livecall")
	for _, e := range evs {
		v := e.Data.(liveView)
		if v.ID != id || v.Rev < rev {
			t.Fatalf("event: %+v", v)
		}
		rev = v.Rev
	}
	if len(evs) < 8 {
		t.Fatalf("%d events", len(evs))
	}
}

// When a live call rings, when it is a quiet invitation, and when only a question goes out.
func TestLiveCallQuietRules(t *testing.T) {
	quiet := func(c *config.Config) { c.Agents.Quiet = config.Quiet{Hours: true, From: "11:00", To: "13:00"} }
	for _, tc := range []struct {
		name string
		mod  func(c *config.Config)
		want string // ring | invite | question
		why  string // notCalled contains
		kept bool   // the question is in the inbox only
	}{
		{"nothing set", func(c *config.Config) {}, "ring", "", false},
		{"alarm mode", func(c *config.Config) { c.AgentCalls.Bypass = true }, "ring", "", false},
		{"quiet hours", quiet, "invite", "", false},
		{"quiet hours, budget used up", func(c *config.Config) { quiet(c); c.AgentCalls.Pace = "spent" }, "question", "Call limit reached", true},
		{"quiet hours, calls off", func(c *config.Config) { quiet(c); c.AgentCalls.Off = true }, "question", "switched off calls", true},
		{"paused agents", func(c *config.Config) {
			u := time.Date(2026, 11, 14, 14, 0, 0, 0, time.UTC)
			c.Agents.Quiet.Until = &u
		}, "question", "", true},
		{"gaming mode", func(c *config.Config) {
			u := time.Date(2026, 11, 14, 14, 0, 0, 0, time.UTC)
			c.Agents.Gaming.Until = &u
		}, "question", "", true},
		{"muted", func(c *config.Config) { c.Agents.Muted = []string{"Claude Code"} }, "question", "", true},
		{"calls off", func(c *config.Config) { c.AgentCalls.Off = true }, "question", "switched off calls", false},
		{"ladder", func(c *config.Config) { c.Agents.Ladder = map[string]config.Ladder{"": {Urgent: config.LadderNotify}} }, "question", "How far agents go", false},
		{"budget used up", func(c *config.Config) { c.AgentCalls.Pace = "spent" }, "question", "Call limit reached", false},
		{"Orbit off", func(c *config.Config) { c.Privacy.Off = true }, "question", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLiveEnv(t)
			h.cfg.Update(func(c *config.Config) error { tc.mod(c); return nil })
			if h.cfg.Get().AgentCalls.Pace == "spent" {
				h.srv.amsg.mu.Lock()
				h.srv.agentLocked()
				h.srv.amsg.calls = []time.Time{h.at.Add(-2 * time.Minute), h.at.Add(-time.Minute)}
				h.srv.amsg.mu.Unlock()
			}
			budget := func() int { h.srv.amsg.mu.Lock(); defer h.srv.amsg.mu.Unlock(); return len(h.srv.amsg.calls) }
			before := budget()
			h.srv.bg.Wait()
			h.desk.mu.Lock()
			h.desk.notes = nil
			h.desk.mu.Unlock()
			code, a, raw := h.openRaw(liveBody(""))
			if code != 200 {
				t.Fatal(code, raw)
			}
			h.srv.bg.Wait()
			h.desk.mu.Lock()
			toasts := len(h.desk.notes)
			h.desk.mu.Unlock()
			shown := toasts + len(h.cards())
			if tc.want == "question" {
				if a.Call != nil || a.Message == nil || a.Message.State != "open" || a.Message.Live != "" || a.Message.Quiet != tc.kept || !strings.Contains(a.Message.NotCalled, tc.why) ||
					tc.why == "" && a.Message.NotCalled != "" || budget() != before {
					t.Fatalf("question: %s", raw)
				}
				if kept := shown == 0; kept != tc.kept {
					t.Fatalf("shown %d", shown)
				}
				if h.srv.cfg.Get().Privacy.Off {
					return
				}
				if n := len(ofType(h.inbox(t, "pixel"), model.MsgAgentCall)); n != 0 {
					t.Fatal("it rang")
				}
				return
			}
			if a.Call == nil || a.Message != nil || budget() != before+1 {
				t.Fatalf("%s (budget %d)", raw, budget())
			}
			invite := tc.want == "invite"
			calls := ofType(h.inbox(t, "pixel"), model.MsgAgentCall)
			if len(calls) != 1 || strings.Contains(string(calls[0].Body), `"quiet":true`) != invite || strings.Contains(string(calls[0].Body), `"priority":true`) ||
				strings.Contains(string(calls[0].Body), `"alarm":true`) {
				t.Fatalf("new app: %+v", calls)
			}
			if n := len(ofType(h.inbox(t, "old"), model.MsgAgentCall)); (n == 0) != invite {
				t.Fatalf("old app: %d calls", n)
			}
			if a.Call.Quiet != invite || (a.Call.Mode == "text") != invite || (shown == 0) != invite {
				t.Fatalf("%+v, shown %d", a.Call, shown)
			}
			if !invite {
				return
			}
			h.pass(29 * time.Minute)
			if v := h.view(a.Call.ID); v.State != liveRinging || !v.Quiet {
				t.Fatalf("an invitation stays open: %+v", v)
			}
			h.join(a.Call.ID, "pixel", "text")
			if v := h.view(a.Call.ID); v.State != liveText {
				t.Fatalf("%+v", v)
			}
		})
	}
}

// In the PC's quiet hours nobody gets the voice, by joining or by switching to it; after they end it works again.
func TestLiveCallQuietHoursTextOnly(t *testing.T) {
	quiet := func(h *liveEnv) { // the clock stands at 12:00
		h.cfg.Update(func(c *config.Config) error {
			c.Agents.Quiet = config.Quiet{Hours: true, From: "11:00", To: "13:00"}
			return nil
		})
	}
	text := func(h *liveEnv, id, when string) {
		h.t.Helper()
		v := h.view(id)
		if v.State != liveText || v.VoiceBy != "" || v.VoiceName != "" || !v.Quiet || !v.QuietHours {
			h.t.Fatalf("%s: %+v", when, v)
		}
		if a := h.agent("GET", "/"+id, "", 200); a.Call.Mode != "text" || a.Call.Why != "quiet" {
			h.t.Fatalf("%s, the agent: %+v", when, a.Call)
		}
	}

	t.Run("invitation", func(t *testing.T) {
		h := newLiveEnv(t)
		quiet(h)
		id := h.open()
		if v := h.view(id); !v.QuietHours {
			t.Fatalf("%+v", v)
		}
		var v liveView
		json.Unmarshal(h.as("pixel", "POST", "/api/agent/live/"+id+"/join", `{"mode":"voice"}`, 200).Body.Bytes(), &v)
		if v.State != liveText || v.VoiceBy != "" || !v.QuietHours {
			t.Fatalf("the answer to the join: %+v", v)
		}
		text(h, id, "join")
		h.as("pixel", "POST", "/api/agent/live/"+id+"/mode", `{"mode":"voice"}`, 200)
		text(h, id, "mode")
		h.cfg.Update(func(c *config.Config) error { c.Agents.Quiet.To = "12:05"; return nil })
		h.pass(6 * time.Minute)
		if v = h.view(id); v.QuietHours {
			t.Fatalf("they ended: %+v", v)
		}
		h.as("pixel", "POST", "/api/agent/live/"+id+"/mode", `{"mode":"voice"}`, 200)
		if v = h.view(id); v.State != liveVoice || v.VoiceBy != "pixel" {
			t.Fatalf("voice after them: %+v", v)
		}
		if a := h.agent("GET", "/"+id, "", 200); a.Call.Mode != "voice" || a.Call.Why != "" {
			t.Fatalf("%+v", a.Call)
		}
	})

	t.Run("they begin while it rings", func(t *testing.T) {
		h := newLiveEnv(t)
		id := h.open()
		quiet(h)
		h.join(id, "pixel", "voice")
		text(h, id, "join")
	})

	t.Run("they begin during the call", func(t *testing.T) {
		h := newLiveEnv(t)
		id := h.open()
		h.join(id, "pixel", "voice")
		rev := h.view(id).Rev
		quiet(h)
		h.srv.liveTick()
		text(h, id, "the phone with the voice")
		h.join(id, "old", "voice") // another phone can't take the voice either
		text(h, id, "take over")
		if v := h.view(id); v.Rev <= rev {
			t.Fatalf("nobody is told: rev %d", v.Rev)
		}
	})
}

// The phone is on Silent or Do Not Disturb: the call becomes a text invitation and the agent is told.
func TestLiveCallSilentPhone(t *testing.T) {
	h := newLiveEnv(t)
	id := h.open()
	h.as("pixel", "POST", "/api/agent/live/"+id+"/mode", `{"mode":"voice"}`, 409)
	h.as("pixel", "POST", "/api/agent/live/"+id+"/mode", `{"mode":"loud"}`, 400)
	h.as("pixel", "POST", "/api/agent/live/"+id+"/mode", `{"mode":"text","why":"dnd"}`, 200)
	a := h.agent("GET", "/"+id+"?until=joined&wait=5", "", 200)
	if a.Call.State != liveRinging || a.Call.Mode != "text" || !a.Call.Quiet || a.Call.Why != "dnd" || a.Call.Joined {
		t.Fatalf("%+v", a.Call)
	}
	h.pass(10 * time.Minute) // longer than a ring
	if v := h.view(id); v.State != liveRinging {
		t.Fatalf("%+v", v)
	}
	h.line(id, "pixel", "c1", "I'm in a meeting, go on") // writing is joining
	if v := h.view(id); v.State != liveText || v.VoiceBy != "" {
		t.Fatalf("%+v", v)
	}
}

func TestLiveCallOneAtATime(t *testing.T) {
	batch := agentBatchFor
	agentBatchFor = 90 * time.Second
	t.Cleanup(func() { agentBatchFor = batch })
	h := newLiveEnv(t)
	id := h.open()
	code, _, b := h.openRaw(liveBody(""))
	if code != 409 || !strings.Contains(b, id) {
		t.Fatalf("its own again: %d %s", code, b)
	}
	other := strings.Replace(liveBody(""), "4242", "777", 1)
	if code, _, b = h.openRaw(other); code != 409 || strings.Contains(b, id) || !strings.Contains(b, "one at a time") {
		t.Fatalf("another agent's: %d %s", code, b)
	}
	// an ordinary call waits while it rings, and a live call isn't opened on top of a ringing one
	w := h.xreq("POST", "/api/x/v1/agent/messages", h.tok, `{"kind":"question","title":"Deploy?","call":true}`)
	if !strings.Contains(w.Body.String(), `"queued":true`) {
		t.Fatalf("call_me during the ring: %s", w.Body)
	}
	h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200)
	if code, _, b = h.openRaw(liveBody("")); code != 409 || !strings.Contains(b, "ringing") {
		t.Fatalf("while another call rings: %d %s", code, b)
	}
}

func TestLiveCallSetting(t *testing.T) {
	h := newLiveEnv(t)
	if b := h.as("", "GET", "/api/agent/settings", "", 200).Body.String(); !strings.Contains(b, `"live":true`) {
		t.Fatal(b)
	}
	if b := h.as("", "PUT", "/api/agent/settings", `{"live":false}`, 200).Body.String(); !strings.Contains(b, `"live":false`) || !h.cfg.Get().AgentCalls.LiveOff {
		t.Fatal(b)
	}
	if code, _, b := h.openRaw(liveBody("")); code != 403 || !strings.Contains(b, `"setting":"agents.liveCalls"`) {
		t.Fatal(code, b)
	}
}

// Every way a call ends, and what it says.
func TestLiveCallEnds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		join   bool
		do     func(h *liveEnv, id string)
		reason string // "" = it goes on
		msg    string // the question's state
	}{
		{"hung up", true, func(h *liveEnv, id string) { h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200) }, liveByUser, "answered"},
		{"declined", false, func(h *liveEnv, id string) { h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200) }, liveByUser, "dismissed"},
		{"dismissed by an old app", false, func(h *liveEnv, id string) {
			h.as("old", "POST", "/api/agent/messages/"+h.view(id).Msg+"/dismiss", `{}`, 200)
		}, liveByUser, "dismissed"},
		{"deleted while it rings", false, func(h *liveEnv, id string) {
			h.as("", "DELETE", "/api/agent/messages/"+h.view(id).Msg, "", 200)
		}, liveByUser, ""},
		{"deleted from the inbox during the call", true, func(h *liveEnv, id string) {
			h.as("", "DELETE", "/api/agent/messages/"+h.view(id).Msg, "", 200)
		}, "", ""},
		{"the agent hangs up", true, func(h *liveEnv, id string) {
			h.agent("POST", "/"+id+"/end", `{"sayId":"e","text":"All done."}`, 200)
			if a := h.agent("POST", "/"+id+"/end", `{"sayId":"e","text":"All done."}`, 200); a.Call.State != liveEnded || a.Take != nil {
				h.t.Fatalf("again: %+v", a)
			}
			if v := h.view(id); v.Lines[len(v.Lines)-1].Text != "All done." || v.Last != 2 {
				h.t.Fatalf("closing line: %+v", v.Lines)
			}
		}, liveByAgent, "answered"},
		{"nobody picks up", false, func(h *liveEnv, _ string) { h.pass(liveRingFor) }, liveMissed, "expired"},
		{"still rings", false, func(h *liveEnv, _ string) { h.pass(liveRingFor - time.Second) }, "", "open"},
		{"idle", true, func(h *liveEnv, _ string) { h.pass(liveIdleFor) }, liveExpired, "answered"},
		{"hooks keep it", true, func(h *liveEnv, _ string) {
			for range 4 {
				h.pass(liveIdleFor - time.Second)
				h.toolDone("s1", livePID, "/home/me/site")
			}
		}, "", "answered"},
		{"too long", true, func(h *liveEnv, id string) {
			for range 9 {
				h.pass(29 * time.Minute)
				h.agent("GET", "/"+id, "", 200)
			}
		}, liveExpired, "answered"},
		{"the process died", true, func(h *liveEnv, _ string) { h.mu.Lock(); h.dead[livePID] = true; h.mu.Unlock(); h.pass(0) }, liveGone, "answered"},
		{"Orbit mcp ended", true, func(h *liveEnv, _ string) {
			h.hook(`{"event":"end","agent":"Claude Code","session":"mcp-1","source":"mcp"}`)
		}, liveGone, "answered"},
		{"another Orbit mcp ended", true, func(h *liveEnv, _ string) {
			h.hook(`{"event":"end","agent":"Claude Code","session":"mcp-2","source":"mcp"}`)
		}, "", "answered"},
		{"the session ended", true, func(h *liveEnv, _ string) {
			h.toolDone("s1", livePID, "/home/me/site")
			h.hook(`{"event":"end","agent":"Claude Code","session":"s1","pid":4242}`)
		}, liveGone, "answered"},
		{"another session ended", true, func(h *liveEnv, _ string) {
			h.toolDone("s1", livePID, "/home/me/site")
			h.toolDone("s2", 99, "/home/me/api")
			h.hook(`{"event":"end","agent":"Claude Code","session":"s2","pid":99}`)
		}, "", "answered"},
		{"live calls off", true, func(h *liveEnv, _ string) {
			h.cfg.Update(func(c *config.Config) error { c.AgentCalls.LiveOff = true; return nil })
			h.pass(0)
		}, liveOff, "answered"},
		{"agents off", true, func(h *liveEnv, id string) {
			h.cfg.Update(func(c *config.Config) error { c.FeaturesOff = []string{"agents"}; return nil })
			h.pass(0)
			h.cfg.Update(func(c *config.Config) error { c.FeaturesOff = nil; return nil })
		}, liveOff, "answered"},
		{"Orbit off", true, func(h *liveEnv, _ string) {
			h.cfg.Update(func(c *config.Config) error { c.Privacy.Off = true; return nil })
			h.pass(0)
			h.cfg.Update(func(c *config.Config) error { c.Privacy.Off = false; return nil })
		}, liveOff, "answered"},
		{"Orbit quits", true, func(h *liveEnv, _ string) { h.srv.Shutdown(context.Background()) }, liveOff, "answered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLiveEnv(t)
			id := h.open()
			msg := h.view(id).Msg
			if tc.join {
				h.join(id, "pixel", "voice")
			}
			tc.do(h, id)
			h.srv.lcall.mu.Lock()
			c := h.srv.lcall.find(id)
			state, reason := c.state, c.endReason
			h.srv.lcall.mu.Unlock()
			if (state == liveEnded) != (tc.reason != "") || reason != tc.reason {
				t.Fatalf("%s (%s), want %q", state, reason, tc.reason)
			}
			if m := h.msg(msg); m == nil && tc.msg != "" || m != nil && m.State != tc.msg {
				t.Fatalf("question: %+v, want %q", m, tc.msg)
			}
			if tc.reason != "" && !tc.join {
				if ends := ofType(h.inbox(t, "old"), model.MsgAgentCallEnd); len(ends) != 1 {
					t.Fatalf("the phone still rings: %v", ends)
				}
			}
		})
	}
}

// The ended call can be read for 10 minutes, then nothing of it is left once the agent has heard everything.
func TestLiveCallForgotten(t *testing.T) {
	h := newLiveEnv(t)
	id := h.open()
	h.join(id, "pixel", "text")
	h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200)
	current := func() string { return strings.TrimSpace(h.as("", "GET", "/api/agent/live", "", 200).Body.String()) }
	h.pass(liveViewFor - time.Second)
	if !strings.Contains(current(), id) {
		t.Fatal("gone too soon")
	}
	h.pass(time.Second)
	if got := current(); got != `{"call":null}` {
		t.Fatal(got)
	}
	h.as("pixel", "GET", "/api/agent/live/"+id, "", 404)
	h.pass(liveWordsFor)
	h.agent("GET", "/"+id, "", 404)
	if n := len(h.srv.lcall.calls); n != 0 {
		t.Fatalf("%d calls kept", n)
	}
}

func TestLiveCallLimits(t *testing.T) {
	h := newLiveEnv(t)
	long := strings.Repeat("ä", liveMaxAgentLine+1)
	if code, _, b := h.openRaw(`{"topic":"x","opening":"` + long + `"}`); code != 400 || !strings.Contains(b, "keep it short") {
		t.Fatal(code, b)
	}
	if code, _, _ := h.openRaw(`{"topic":"x","opening":" "}`); code != 400 {
		t.Fatal(code)
	}
	id := h.open()
	h.agent("POST", "/"+id+"/say", `{"sayId":"a","text":"`+long+`"}`, 400)
	h.agent("POST", "/"+id+"/say", `{"sayId":"a","text":"`+long[2:]+`"}`, 200)
	h.agent("POST", "/"+id+"/say", `{"sayId":"b","text":"x","options":["1","2","3","4","5","6","7"]}`, 400)
	h.agent("POST", "/nope/say", `{"sayId":"b","text":"x"}`, 404)
	h.agent("POST", "/ack", `{"lease":"nope"}`, 409)
	lines := "/api/agent/live/" + id + "/lines"
	h.as("pixel", "POST", lines, `{"cid":"a","text":" \n "}`, 400)
	h.as("pixel", "POST", lines, `{"text":"no cid"}`, 400)
	h.as("pixel", "POST", lines, `{"cid":"`+strings.Repeat("c", 65)+`","text":"x"}`, 400)
	h.as("pixel", "POST", lines, `{"cid":"a","text":"`+strings.Repeat("ä", liveMaxUserLine+1)+`"}`, 400)
	h.as("pixel", "POST", lines, `{"cid":"a","text":"`+strings.Repeat("ä", liveMaxUserLine)+`"}`, 200)
	for i := range liveMaxUntaken - 1 {
		h.line(id, "pixel", fmt.Sprint("l", i), fmt.Sprint("line ", i))
	}
	h.as("pixel", "POST", lines, `{"cid":"z","text":"one too many"}`, 429)
	a := h.agent("GET", "/"+id, "", 200)
	if len(a.Take.Lines) != liveMaxUntaken {
		t.Fatal(len(a.Take.Lines))
	}
	h.ack(a.Take, 200)
	h.line(id, "pixel", "z", "fits now")
	// the transcript stays bounded; what the agent hasn't heard is never dropped
	for i := range liveMaxLines + 20 {
		if _, err := h.srv.liveAgentSay(id, fmt.Sprint("x", i), "and on", nil); err != nil {
			t.Fatal(err)
		}
	}
	v := h.view(id)
	if len(v.Lines) != liveMaxLines || v.Lines[0].Text != "fits now" || v.First != v.Lines[0].Seq {
		t.Fatalf("%d lines, first %q", len(v.Lines), v.Lines[0].Text)
	}
	takeEvents(h.sub, "livecall")
	h.line(id, "pixel", "last", "the last one")
	if e := takeEvents(h.sub, "livecall"); len(e) != 1 || len(e[0].Data.(liveView).Lines) != liveEventLines || e[0].Data.(liveView).Last != v.Last+1 {
		t.Fatalf("event: %d", len(e))
	}
}

// A request sent again because its answer got lost changes nothing.
func TestLiveCallRepeats(t *testing.T) {
	h := newLiveEnv(t)
	_, a, _ := h.openRaw(liveBody(`,"sayId":"o1"`))
	id := a.Call.ID
	if _, b, raw := h.openRaw(liveBody(`,"sayId":"o1"`)); b.Call == nil || b.Call.ID != id {
		t.Fatal(raw)
	}
	for range 3 {
		h.agent("POST", "/"+id+"/say", `{"sayId":"s1","text":"Once."}`, 200)
		if seq := h.line(id, "pixel", "c1", "once"); seq != 3 {
			t.Fatalf("seq %d", seq)
		}
	}
	h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200)
	if seq := h.line(id, "pixel", "c1", "once"); seq != 3 { // its first answer got lost and the call ended meanwhile
		t.Fatalf("seq %d", seq)
	}
	h.agent("POST", "/"+id+"/say", `{"sayId":"s1","text":"Once."}`, 200)
	if v := h.view(id); v.Last != 3 || len(v.Lines) != 3 {
		t.Fatalf("%+v", v.Lines)
	}
}

// An app without the live call screen answers the opening like any question: that is the first line.
func TestLiveCallOldPhone(t *testing.T) {
	h := newLiveEnv(t)
	id := h.open()
	msg := h.view(id).Msg
	h.as("old", "POST", "/api/agent/messages/"+msg+"/answer", `{"answer":"take Google"}`, 200)
	a := h.agent("GET", "/"+id+"?until=joined&wait=5", "", 200)
	if said(a.Take) != "take Google" || a.Call.State != liveText || !a.Call.Limited || !a.Call.Joined {
		t.Fatalf("%+v %+v", a.Call, a.Take)
	}
	h.ack(a.Take, 200)
	h.as("pixel", "POST", "/api/agent/messages/"+msg+"/answer", `{"answer":"no"}`, 409)
	// the wake hook's other half, get_answer and call_me know nothing of it: the line came once
	if w := h.wake("?pid=4242"); w.State != "none" {
		t.Fatalf("%+v", w)
	}
	if w := h.xreq("GET", "/api/x/v1/agent/messages/"+msg, h.tok, ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	// somebody with the screen joins: no limit any more
	h.join(id, "pixel", "voice")
	if a = h.agent("GET", "/"+id, "", 200); a.Call.Limited || a.Call.State != liveVoice {
		t.Fatalf("%+v", a.Call)
	}
	// the same answer from the new app isn't limited
	h2 := newLiveEnv(t)
	id = h2.open()
	h2.as("pixel", "POST", "/api/agent/messages/"+h2.view(id).Msg+"/answer", `{"answer":"yes"}`, 200)
	if a = h2.agent("GET", "/"+id, "", 200); a.Call.Limited || said(a.Take) != "yes" {
		t.Fatalf("%+v", a)
	}
}

func (h *liveEnv) wake(q string) agentWakeAnswer {
	h.t.Helper()
	w := h.xreq("GET", "/api/x/v1/agent/wake"+q, h.tok, "")
	var a agentWakeAnswer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil {
		h.t.Fatalf("wake: %d %s", w.Code, w.Body)
	}
	return a
}

// Who may: the notify permission, as for answering a question. Agent machines may not at all.
func TestLiveCallPermissions(t *testing.T) {
	h := newLiveEnv(t)
	id := h.open()
	h.pair(t, "nosy", "phone", "100.64.7.7")
	h.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == "nosy" {
				c.Devices[i].Perms[auth.PermNotify] = auth.Deny
			}
		}
		return nil
	})
	sub := h.srv.events.subscribe(&auth.Peer{DeviceID: "nosy", Perms: map[string]auth.Decision{auth.PermNotify: auth.Deny}})
	tok := "tok-nosy-0123456789abcdefghijklmnopqrstuv"
	for _, r := range [][2]string{{"GET", ""}, {"GET", "/" + id}, {"POST", "/" + id + "/join"}, {"POST", "/" + id + "/mode"}, {"POST", "/" + id + "/lines"},
		{"POST", "/" + id + "/end"}, {"POST", "/" + id + "/speech"}} {
		body := `{"mode":"text","cid":"c","text":"run it"}`
		if w := h.req(r[0], "/api/agent/live"+r[1], "100.64.7.7:1", tok, body); w.Code != 403 {
			t.Errorf("%s %s without notify: %d %s", r[0], r[1], w.Code, w.Body)
		}
		if w := h.req(r[0], "/api/agent/live"+r[1], "100.64.7.8:1", "", body); w.Code != 401 {
			t.Errorf("%s %s unpaired: %d", r[0], r[1], w.Code)
		}
		if w := h.xreq(r[0], "/api/agent/live"+r[1], h.tok, body); w.Code == 200 {
			t.Errorf("%s %s with the agents' token: %d", r[0], r[1], w.Code)
		}
	}
	if v := h.view(id); v.State != liveRinging || v.Last != 1 {
		t.Fatalf("somebody got in: %+v", v)
	}
	h.line(id, "pixel", "c", "hi")
	if e := takeEvents(sub, "livecall"); len(e) != 0 {
		t.Fatal("events without notify")
	}
	// an agent on another machine
	r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/x/v1/agent/live", strings.NewReader(liveBody("")))
	r = r.WithContext(context.WithValue(r.Context(), remoteAgentKey{}, config.RemoteAgent{ID: "ra1", Name: "Server", Ring: true}))
	w := httptest.NewRecorder()
	h.srv.liveHere(h.srv.linkLiveOpen)(w, r)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "only for agents on the PC") {
		t.Fatal(w.Code, w.Body)
	}
	h.cfg.Update(func(c *config.Config) error { c.FeaturesOff = []string{"agents"}; return nil })
	h.as("pixel", "GET", "/api/agent/live", "", 403)
}

// Nothing said in a call answers a permission request; the call only shows that one waits for a tap.
func TestLiveCallNeverApproves(t *testing.T) {
	h := newLiveEnv(t)
	id := h.open()
	h.join(id, "pixel", "voice")
	a := h.hook(`{"event":"permission","agent":"Claude Code","session":"s1","pid":4242,"project":"/home/me/site","tool":"Bash","summary":"rm -rf build","complete":true}`)
	if a.Message == nil || a.Message.State != "open" {
		t.Fatalf("%+v", a)
	}
	h.srv.liveRefresh()
	v := h.view(id)
	if v.Pending == nil || v.Pending.ID != a.Message.ID || v.Doing == nil || v.Doing.State != "needs" {
		t.Fatalf("pending: %+v %+v", v.Pending, v.Doing)
	}
	for i, text := range []string{"yes", "Allow once", "allow it", "Allow for this session"} {
		h.line(id, "pixel", fmt.Sprint("c", i), text)
	}
	h.ack(h.toolDoneless(id), 200)
	if m := h.msg(a.Message.ID); m.State != "open" || m.Answer != "" {
		t.Fatalf("words approved it: %+v", m)
	}
	h.as("pixel", "POST", "/api/agent/messages/"+a.Message.ID+"/answer", `{"answer":"Allow once"}`, 200) // the tap does
	h.srv.liveRefresh()
	if v = h.view(id); v.Pending != nil || v.Doing.State != "working" {
		t.Fatalf("after the tap: %+v %+v", v.Pending, v.Doing)
	}
	h.toolDone("s1", livePID, "/home/me/site")
	h.srv.liveRefresh()
	if v = h.view(id); v.Doing.Tool != "Bash" || v.Doing.Text != "ls" {
		t.Fatalf("doing: %+v", v.Doing)
	}
}

// toolDoneless takes the words as a tool does.
func (h *liveEnv) toolDoneless(id string) *liveTake {
	h.t.Helper()
	return h.agent("GET", "/"+id, "", 200).Take
}

// What was said is in memory only: not in any file, not in the log.
func TestLiveCallNothingKept(t *testing.T) {
	h := newLiveEnv(t)
	data := filepath.Dir(h.srv.agentPath())
	id := h.open()
	h.join(id, "pixel", "voice")
	h.line(id, "pixel", "c1", "SECRETLINE one")
	h.agent("POST", "/"+id+"/say", `{"sayId":"s","text":"SECRETSAY"}`, 200)
	h.hook(`{"event":"tool_done","agent":"Claude Code","session":"s1","pid":4242,"project":"/home/me/site","tool":"orbit/call_say","summary":"{\"text\":\"SECRETSAY\"}"}`)
	// the agent's own app asks before it may use call_say: that question has the line in it
	p := h.hook(`{"event":"permission","agent":"Claude Code","session":"s1","pid":4242,"project":"/home/me/site","tool":"orbit/call_say","summary":"{SECRETSAY}","detail":"SECRETSAY"}`)
	if !strings.Contains(p.Message.Body, "SECRETSAY") {
		t.Fatal("the user must see what they allow")
	}
	h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200)
	h.as("", "POST", "/api/agent/messages/read", `{}`, 200)
	h2 := strings.Replace(liveBody(""), "4242", "4243", 1)
	h.openRaw(h2)
	h.srv.lcall.mu.Lock()
	second := h.srv.lcall.current()
	h.srv.lcall.mu.Unlock()
	if second != nil {
		h.as("old", "POST", "/api/agent/messages/"+second.msg+"/answer", `{"answer":"SECRETANSWER"}`, 200)
	}
	h.xreq("POST", "/api/x/v1/agent/messages", h.tok, `{"kind":"alert","title":"An ordinary one"}`) // saves the list
	if b, err := os.ReadFile(h.srv.agentPath()); err != nil || !strings.Contains(string(b), "An ordinary one") {
		t.Fatalf("the others are kept: %v %s", err, b)
	}
	filepath.WalkDir(data, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "SECRET") {
				t.Errorf("%s has words of the call", p)
			}
		}
		return nil
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := strings.Join(h.logged, "\n"); strings.Contains(s, "SECRET") || !strings.Contains(s, "live call "+id+" ended (user)") {
		t.Errorf("log:\n%s", s)
	}
}

// Which hook gets the words: the one of the same process, else the only one that looks alike, else none.
func TestLiveCallHookMatch(t *testing.T) {
	type ev struct {
		session string
		pid     int
		project string
	}
	for _, tc := range []struct {
		name   string
		before []ev
		hook   ev
		gets   bool
	}{
		{"same process", nil, ev{"s1", livePID, "/home/me/site"}, true},
		{"same process, moved to another folder", nil, ev{"s1", livePID, "/home/me/other"}, true},
		{"a shell in between, the only one", []ev{{"s1", 71, "/home/me/site"}}, ev{"s1", 72, "/home/me/site"}, true},
		{"no pid, the only one", nil, ev{"s1", 0, "/home/me/site"}, true},
		{"two alike", []ev{{"s2", 71, "/home/me/site"}}, ev{"s1", 72, "/home/me/site"}, false},
		{"another folder", nil, ev{"s1", 72, "/home/me/api"}, false},
		{"another agent beside it", []ev{{"s1", 72, "/home/me/site"}}, ev{"s1", 72, "/home/me/site"}, false},
		{"the same process is known, an alike one asks", []ev{{"s2", livePID, "/home/me/site"}}, ev{"s1", 72, "/home/me/site"}, false},
		{"one process with two sessions", []ev{{"s2", livePID, "/home/me/site"}}, ev{"s1", livePID, "/home/me/site"}, false},
		{"one process with two sessions in two folders", []ev{{"s2", livePID, "/home/me/api"}}, ev{"s1", livePID, "/home/me/site"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newLiveEnv(t)
			for _, e := range tc.before {
				h.hook(fmt.Sprintf(`{"event":"working","agent":"Claude Code","session":%q,"pid":%d,"project":%q}`, e.session, e.pid, e.project))
			}
			id := h.open()
			h.line(id, "pixel", "c1", "blue, not red")
			if got := h.toolDone(tc.hook.session, tc.hook.pid, tc.hook.project); (said(got) == "blue, not red") != tc.gets {
				t.Fatalf("got %+v", got)
			} else if tc.gets {
				h.ack(got, 200)
			}
			if got := h.toolDoneless(id); (got == nil) != tc.gets { // a tool always does
				t.Fatalf("the tool: %+v", got)
			}
		})
	}
	h := newLiveEnv(t)
	id := h.open()
	h.line(id, "pixel", "c1", "hello")
	if a := h.hook(`{"event":"tool_done","agent":"Claude Code","session":"s1","pid":4242,"project":"/home/me/site","tool":"Bash"}`); a.Live != nil {
		t.Fatal("a hook that can't tell the agent got the words")
	}
}

// The wake hook: words wake an agent at rest, wait for the hooks of one at work, and only the newest waiter has them.
func TestLiveCallWake(t *testing.T) {
	h := newLiveEnv(t)
	const q = "?pid=4242&live=1&session=s1&waiter="
	if a := h.wake(q + "w1&first=1"); a.State != "none" {
		t.Fatalf("no call: %+v", a)
	}
	id := h.open()
	h.join(id, "pixel", "voice")
	ev := func(event string) {
		h.hook(`{"event":"` + event + `","agent":"Claude Code","session":"s1","pid":4242,"project":"/home/me/site","silent":true}`)
	}
	ev("prompt")
	if a := h.wake(q + "w1&first=1"); a.State != "open" || !a.Live {
		t.Fatalf("%+v", a)
	}
	h.line(id, "pixel", "c1", "make it blue")
	if a := h.wake(q + "w1"); a.State != "open" {
		t.Fatalf("at work, its hooks tell it: %+v", a)
	}
	ev("stop")
	if a := h.wake(q + "w2&first=1"); a.State != "live" || said(a.Take) != "make it blue" {
		t.Fatalf("at rest: %+v", a)
	} else if b := h.wake(q + "w1"); b.State == "live" {
		t.Fatalf("twice: %+v", b)
	} else {
		h.ack(a.Take, 200)
	}
	// another session's hook, another process
	h.line(id, "pixel", "c2", "and bigger")
	for _, q := range []string{"?pid=99&live=1&session=s9&waiter=x&first=1", "?pid=4242&waiter=x", "?pid=99&live=only&waiter=x&first=1"} {
		if a := h.wake(q); a.State != "none" {
			t.Fatalf("%s: %+v", q, a)
		}
	}
	// a newer hook takes the older one's place; a question still wakes as ever
	ev("working")
	h.wake(q + "w3&first=1")
	h.xreq("POST", "/api/x/v1/agent/messages", h.tok, `{"kind":"question","title":"Push?","pid":4242}`)
	if a := h.wake(q + "w2"); a.State != "open" || a.Live {
		t.Fatalf("replaced: %+v", a)
	}
	ev("stop")
	if a := h.wake(q + "w2"); a.State == "live" {
		t.Fatalf("replaced: %+v", a)
	}
	if a := h.wake("?pid=4242&live=only&session=s1&waiter=w4&first=1"); a.State != "live" {
		t.Fatalf("%+v", a)
	}
	h.pass(liveLeaseFor) // nobody acknowledged
	ev("working")
	h.pass(liveWakeAfter) // and no hook comes for it
	if a := h.wake(q + "w5&first=1&wait=1"); a.State != "live" || said(a.Take) != "and bigger" {
		t.Fatalf("%+v", a)
	} else {
		h.ack(a.Take, 200)
	}
	h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200)
	ev("stop")
	if a := h.wake("?pid=4242&live=only&session=s1&waiter=w6&first=1"); a.State != "live" || a.Take.Ended != liveByUser || len(a.Take.Lines) != 0 {
		t.Fatalf("hung up: %+v", a)
	} else {
		h.ack(a.Take, 200)
	}
	if a := h.wake("?pid=4242&live=only&session=s1&waiter=w7&first=1"); a.State != "none" {
		t.Fatalf("over: %+v", a)
	}
}

// A lease nobody acknowledged in time gives the lines back, and a late acknowledgement is refused.
func TestLiveCallLease(t *testing.T) {
	h := newLiveEnv(t)
	id := h.open()
	h.line(id, "pixel", "c1", "one")
	dead := h.toolDoneless(id)
	h.line(id, "pixel", "c2", "two")
	if got := h.toolDoneless(id); got != nil { // not before the first is settled: they stay in order
		t.Fatalf("%+v", got)
	}
	h.pass(liveLeaseFor)
	h.ack(dead, 409)
	got := h.toolDoneless(id)
	if said(got) != "one|two" {
		t.Fatalf("%+v", got)
	}
	h.ack(got, 200)
	h.ack(dead, 409)
}

// The long polls answer as soon as something happens.
func TestLiveCallLongPolls(t *testing.T) {
	h := newLiveEnv(t)
	id := h.open()
	start := time.Now()
	got := make(chan liveAgentAnswer, 1)
	go func() {
		w := h.xreq("GET", "/api/x/v1/agent/live/"+id+"?until=joined&wait=20", h.tok, "")
		var a liveAgentAnswer
		json.Unmarshal(w.Body.Bytes(), &a)
		got <- a
	}()
	h.join(id, "pixel", "voice")
	if a := <-got; !a.Call.Joined {
		t.Fatalf("%+v", a.Call)
	}
	rev := h.view(id).Rev
	ip, tok := h.phoneAuth(t, "pixel")
	seen := make(chan liveView, 1)
	go func() {
		w := h.req("GET", fmt.Sprintf("/api/agent/live/%s?rev=%d&wait=20", id, rev), ip+":1", tok, "")
		var v liveView
		json.Unmarshal(w.Body.Bytes(), &v)
		seen <- v
	}()
	h.agent("POST", "/"+id+"/say", `{"sayId":"s","text":"Still there?"}`, 200)
	if v := <-seen; v.Rev <= rev || v.Last != 2 {
		t.Fatalf("%+v", v)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %s", d)
	}
}

// Tools, hooks and wake hooks race for the words; some die before they acknowledge, some acknowledge twice. The agent
// hears every line exactly once, in order.
func TestLiveCallExactlyOnce(t *testing.T) {
	h := newLiveEnv(t)
	id := h.open()
	h.join(id, "pixel", "voice")
	h.hook(`{"event":"stop","agent":"Claude Code","session":"s1","pid":4242,"project":"/home/me/site","silent":true}`)
	const lines = 120
	var mu sync.Mutex
	heard := map[int]int{}
	var order []int
	n, died := 0, 0
	stop := make(chan struct{})
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:47800/api/x/v1/agent/"+path, strings.NewReader(body))
		r.RemoteAddr = local
		r.Header.Set("Authorization", "Bearer "+h.tok)
		w := httptest.NewRecorder()
		h.srv.Handler().ServeHTTP(w, r)
		return w
	}
	consume := func(w *httptest.ResponseRecorder) {
		var a struct{ Take, Live *liveTake }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &a) != nil {
			return
		}
		take := a.Take
		if take == nil {
			if take = a.Live; take == nil {
				return
			}
		}
		mu.Lock()
		n++
		dies, twice := n%3 == 0, n%4 == 0
		if dies {
			died++
		}
		mu.Unlock()
		if dies { // killed before it could say so: the clock passes the lease
			h.pass(liveLeaseFor)
			return
		}
		ack := call("POST", "live/ack", `{"lease":"`+take.Lease+`"}`)
		if twice { // the first answer got lost
			ack = call("POST", "live/ack", `{"lease":"`+take.Lease+`"}`)
		}
		if ack.Code != http.StatusOK {
			return
		}
		mu.Lock()
		for _, l := range take.Lines {
			heard[l.Seq]++
			order = append(order, l.Seq)
		}
		mu.Unlock()
	}
	var wg sync.WaitGroup
	for i := range 9 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				switch i % 3 {
				case 0:
					consume(call("GET", "live/"+id+"?until=words&wait=1", ""))
				case 1:
					consume(call("POST", "hook", `{"event":"stop","silent":true,"agent":"Claude Code","session":"s1","pid":4242,"project":"/home/me/site","live":true}`))
				case 2:
					consume(call("GET", fmt.Sprintf("wake?pid=4242&live=1&session=s1&waiter=w%d&first=1&wait=1", i), ""))
				}
				h.pass(70 * time.Millisecond) // the rate limits count by the same clock
			}
		})
	}
	sent := 0
	for i := range lines {
		for {
			if _, err := h.srv.liveSay(id, livePeer{id: "pixel", name: "Pixel"}, liveSaid{cid: fmt.Sprint(i), text: fmt.Sprint("line ", i)}); err == nil {
				sent++
				break
			}
			time.Sleep(time.Millisecond)
		}
		if i%10 == 0 { // the phone sends it again
			h.srv.liveSay(id, livePeer{id: "pixel", name: "Pixel"}, liveSaid{cid: fmt.Sprint(i), text: fmt.Sprint("line ", i)})
		}
	}
	h.srv.liveEnd(id, liveByUser, "Pixel") // hangs up right after the last word
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(heard) }
	for end := time.Now().Add(20 * time.Second); count() < lines && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	close(stop)
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if sent != lines || len(heard) != lines || died == 0 {
		t.Fatalf("%d of %d lines heard, %d consumers died", len(heard), lines, died)
	}
	for seq, k := range heard {
		if k != 1 {
			t.Errorf("line %d heard %d times", seq, k)
		}
	}
}

// The sound of a line: the same rules as a spoken answer, and nothing is said by it.
func TestLiveCallSpeech(t *testing.T) {
	h := newLiveEnv(t)
	id := h.open()
	path := "/api/agent/live/" + id + "/speech"
	h.as("pixel", "POST", path, "x", 503) // no speech model here
	h.as("pixel", "POST", "/api/agent/live/nope/speech", "x", 404)
	oldSup, oldLoad, oldDir := voiceSupported, voiceLoad, voiceDir
	t.Cleanup(func() { voiceSupported, voiceLoad, voiceDir = oldSup, oldLoad, oldDir })
	vdir := t.TempDir()
	voiceDir, voiceSupported = func() string { return vdir }, func() bool { return true }
	voiceLoad = func() (voiceEngine, error) { return &fakeVoiceEngine{texts: map[int]string{1: "the second one"}}, nil }
	fakeVoiceFiles(vdir)
	speak := func(pcm []byte) (int, string) {
		ip, tok := h.phoneAuth(t, "pixel")
		r := httptest.NewRequest("POST", "http://127.0.0.1:47800"+path, strings.NewReader(string(pcm)))
		r.RemoteAddr = ip + ":1"
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Content-Type", "audio/L16;rate=16000;channels=1")
		w := httptest.NewRecorder()
		h.srv.Handler().ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if !h.view(id).Speech {
		t.Fatal("speech not offered")
	}
	if code, b := speak(append(fakePCM(1, 1), fakePCM(0, 0.5)...)); code != 200 || b != `{"text":"The second one"}` {
		t.Fatal(code, b)
	}
	if code, _ := speak(make([]byte, agentSpeechMax)); code != 422 { // 60 s fit through the body limit
		t.Fatal(code)
	}
	if code, _ := speak(make([]byte, agentSpeechMax+2)); code != 413 {
		t.Fatal(code)
	}
	if v := h.view(id); v.Last != 1 || v.State != liveRinging {
		t.Fatalf("writing it down said it: %+v", v)
	}
	h.as("pixel", "POST", "/api/agent/live/"+id+"/end", `{}`, 200)
	if code, _ := speak(fakePCM(1, 1)); code != 404 {
		t.Fatal(code)
	}
}
