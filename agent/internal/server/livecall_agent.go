// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// The agent's side of a live call (livecall.go): Orbit mcp opens it, says lines and ends it; the user's lines go to
// whichever consumer asks first: a tool, the agent's PostToolUse hook in the middle of its work, or the wake hook of
// its last Stop. A hook belongs to the call when the same process started it and the Orbit mcp that opened the call; when
// that can't be seen (a shell in between), when it is the only hook session of the same agent in the same folder. In
// doubt the words wait for a tool: another session never gets them.

const (
	liveRateSay  = 60  // lines and ends of agents a minute
	liveRatePoll = 600 // reads and acknowledgements a minute
)

// liveWakeAfter: words this old wake an agent even when its session seems to be at work (its hooks are async, and a
// "working" may arrive after the "stop").
var liveWakeAfter = 15 * time.Second

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/x/v1/agent/live", s.linkAuth(s.liveHere(s.linkLiveOpen)))
		s.mux.Handle("GET /api/x/v1/agent/live/{id}", s.linkAuth(s.liveHere(s.linkLiveGet)))
		s.mux.Handle("POST /api/x/v1/agent/live/{id}/say", s.linkAuth(s.liveHere(s.linkLiveSay)))
		s.mux.Handle("POST /api/x/v1/agent/live/{id}/end", s.linkAuth(s.liveHere(s.linkLiveEnd)))
		s.mux.Handle("POST /api/x/v1/agent/live/ack", s.linkAuth(s.liveHere(s.linkLiveAck)))
		s.cfg.Watch(s.liveConfig)
	})
}

// liveHere lets only this PC's agents through: words reach an agent through its own hooks, which another machine's
// agents have elsewhere.
func (s *Server) liveHere(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.callerOf(r).ext != linkID {
			writeErr(w, http.StatusForbidden, "live calls work only for agents on the PC Orbithread runs on: use ask or call_me")
			return
		}
		h(w, r)
	}
}

// liveTool: tool, as a hook names it ("orbit/call_say"; other agents write "MCP:call_say", "mcp_orbit_call_say"), is
// one of the live call's own. Its input is the call's words.
func liveTool(tool string) bool {
	for _, n := range []string{"live_call", "call_say", "call_listen", "call_end"} {
		if before, ok := strings.CutSuffix(tool, n); ok && (before == "" || strings.ContainsRune("/:._- ", rune(before[len(before)-1]))) {
			return true
		}
	}
	return false
}

// liveAgentView is the call as the agent sees it.
type liveAgentView struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Mode      string `json:"mode"` // voice | text
	EndReason string `json:"endReason,omitempty"`
	Joined    bool   `json:"joined"`
	Limited   bool   `json:"limited"`
	Quiet     bool   `json:"quiet"`
	Why       string `json:"why,omitempty"` // text: why (silent | dnd | phone | user | quiet)
}

func (c *liveCall) agentView() *liveAgentView {
	v := &liveAgentView{ID: c.id, State: c.state, Mode: "text", EndReason: c.endReason, Joined: !c.joined.IsZero(), Limited: c.limited, Quiet: c.quiet, Why: c.why}
	if c.state == liveVoice || c.state == liveRinging && !c.quiet {
		v.Mode, v.Why = "voice", ""
	}
	return v
}

type liveAgentAnswer struct {
	Call    *liveAgentView `json:"call"`
	Take    *liveTake      `json:"take,omitempty"`
	Message *agentPostView `json:"message,omitempty"` // it may not ring: an ordinary question went out instead
}

// linkLiveOpen: POST /api/x/v1/agent/live {topic, opening, options?, reason, agent, session, pid, project, branch, app,
// open, sayId?} → {call}. It rings like a normal call and counts against the same budget. In quiet hours it is an
// invitation without a ring, for the phones that know live calls. When it may not even do that (calls off, the budget,
// a pause, gaming mode, a muted agent, Orbit off), the opening goes out as an ordinary question, as call_me's would:
// {call: null, message}.
func (s *Server) linkLiveOpen(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Topic   string     `json:"topic"`
		Opening string     `json:"opening"`
		Options []string   `json:"options"`
		Reason  string     `json:"reason"`
		Agent   string     `json:"agent"`
		Session string     `json:"session"`
		PID     int        `json:"pid"`
		Project string     `json:"project"`
		Branch  string     `json:"branch"`
		App     string     `json:"app"`
		Open    *AgentOpen `json:"open"`
		SayID   string     `json:"sayId"` // the same id again: the same call (its answer got lost)
	}
	if !decode(w, r, &in) {
		return
	}
	if s.cfg.Get().AgentCalls.LiveOff {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "The user switched off live calls (Settings → AI agents). Use ask, or call_me when it can't wait.",
			"setting": "agents.liveCalls"})
		return
	}
	opening, options, err := liveAgentLine(in.Opening, in.Options)
	if err == nil && opening == "" {
		err = liveErr{400, "opening is required: the first thing you say"}
	}
	if err != nil {
		liveRefuse(w, err)
		return
	}
	caller := s.callerOf(r)
	agent := cmpOrStr(cleanText(in.Agent, 60), caller.name)
	l := &s.lcall
	if in.SayID != "" {
		l.mu.Lock()
		for _, c := range l.calls {
			if c.openID == in.SayID {
				v := c.agentView()
				l.mu.Unlock()
				writeJSON(w, http.StatusOK, liveAgentAnswer{Call: v})
				return
			}
		}
		l.mu.Unlock()
	}
	if !s.linkRate(w, r, "notify", linkRateNotify) {
		return
	}
	now := s.now()
	cfg := s.cfg.Get()
	m := &AgentMsg{ID: config.RandomHex(8), Kind: "question", Agent: agent, Device: cfg.Name, Created: now, State: "open",
		Expires: now.Add(30 * time.Minute), Options: options, AllowText: true, Ext: caller.ext, askedCall: true, topic: platform.CleanDisplay(in.Topic, 100),
		Project: projectName(in.Project), Branch: platform.CleanDisplay(in.Branch, 80), App: platform.CleanDisplay(in.App, 40), Open: agentOpenOf(in.Open, agent)}
	m.Title, m.Body = splitTitle(opening, "")
	if m.topic == "" {
		m.topic = m.Title
	}
	if sid := platform.CleanDisplay(in.Session, 100); sid != "" {
		m.Session = caller.ext + ":" + sid
	}
	hushed, _, why, until := s.agentHushWhy(agent, caller.name, s.opt.Now())
	m.Quiet, m.Until, m.Off = hushed, until.UTC(), why == hushOff
	if hushed && !until.IsZero() {
		m.Reason = why
	}
	paused := s.paused()
	reason := cleanText(in.Reason, 200)

	refuse := func(msg string) {
		s.amsg.mu.Unlock()
		writeErr(w, http.StatusConflict, msg)
	}
	s.amsg.mu.Lock()
	a := s.agentLocked()
	if other := s.agentRingingLocked("", now); other != nil && other.Live == "" || s.agentWaitingLocked() > 0 {
		refuse("An agent's call is ringing already. Try again in a few minutes, or use ask.")
		return
	}
	l.mu.Lock()
	l.prune(now)
	if c := l.current(); c != nil || l.stop {
		msg := "Orbithread is stopping."
		switch {
		case c != nil && c.pid > 0 && c.pid == in.PID:
			msg = "You have a live call open already (call_id " + c.id + "): go on in it with call_say."
		case c != nil:
			msg = "Another live call is open (" + c.agent + "). There is one at a time: use ask, or try again later."
		}
		l.mu.Unlock()
		refuse(msg)
		return
	}
	l.mu.Unlock()
	view := agentPostView{}
	err = s.agentCallCheck(m, false, now)
	invite := false
	if _, quiet := errors.AsType[callQuiet](err); quiet && why == hushQuiet { // quiet hours: text only, and it counts
		m.QuietCall = time.Time{}
		err = s.agentBudgetLocked(agentPaceOf(cfg.AgentCalls.Pace), now)
		invite = err == nil
	}
	if err == nil && paused {
		err, invite = callRefusal{why: "Orbithread is paused on the user's PC."}, false
	}
	if err != nil { // an ordinary question, as call_me gives
		if _, quiet := errors.AsType[callQuiet](err); !quiet {
			view.NotCalled = err.Error()
			if ref, ok := errors.AsType[callRefusal](err); ok {
				view.NotCalled, view.NextCall, view.NextCallAt = ref.why, ref.when, ref.next
			}
		}
		m.pid = max(in.PID, 0)
		a.list = agentTrim(append(a.list, m))
		s.agentSaveLocked()
		out := *m
		s.amsg.mu.Unlock()
		view.DND = s.agentAnnounce(&out, true)
		logf("agents: %s's live call didn't ring (%s): %s", out.Agent, out.ID, cmp.Or(view.NotCalled, why))
		view.AgentMsg = out
		writeJSON(w, http.StatusOK, liveAgentAnswer{Message: &view})
		return
	}
	c := &liveCall{id: config.RandomHex(8), agent: agent, topic: m.topic, reason: reason, device: cfg.Name, project: m.Project,
		branch: m.Branch, app: m.App, state: liveRinging, quiet: invite, started: now, active: now, openID: in.SayID, said: map[string]int{}, sent: map[string]int{},
		msg: m.ID, pid: max(in.PID, 0), mcpKey: m.Session}
	c.watch = c.pid > 0 && livePIDAlive(c.pid)
	m.Live = c.id
	if invite {
		s.agentNoteRingLocked(m, false, now)
		m.Call, m.CallReason, c.why = "call", reason, "quiet"
		c.expires = now.Add(liveInviteFor)
	} else {
		s.agentMarkCallLocked(m, false, reason, now)
		c.expires = now.Add(liveRingFor)
	}
	m.Expires = c.expires
	c.add(liveLine{From: "agent", Text: opening, Options: options}, now)
	a.list = agentTrim(append(a.list, m))
	s.agentSaveLocked() // the budget
	l.mu.Lock()
	l.calls = append(l.calls, c)
	l.signal()
	v := c.agentView()
	l.mu.Unlock()
	out := *m
	s.amsg.mu.Unlock()
	logf("agents: %s opened live call %s (%s, quiet %v)", agent, c.id, out.ID, invite)
	if invite {
		s.agentAnnounce(&out, false) // the inbox only
		body := s.agentCallBody(out)
		body["live"] = map[string]any{"id": out.Live, "topic": out.topic, "quiet": true}
		for _, d := range s.phones() {
			if d.LiveCalls {
				s.sendFor(s.newMsg(model.MsgAgentCall, d.ID, body), liveInviteFor)
			}
		}
	} else {
		s.agentRing(out)
	}
	s.liveRefresh()
	s.livePublish(c.id)
	s.liveLoop()
	writeJSON(w, http.StatusOK, liveAgentAnswer{Call: v})
}

// liveAgentLine checks a line of the agent's and its options.
func liveAgentLine(text string, options []string) (string, []string, error) {
	text = liveClean(text)
	if n := utf8.RuneCountInString(text); n > liveMaxAgentLine {
		return "", nil, liveErr{400, fmt.Sprintf("keep it short: a line has at most %d characters, this one has %d", liveMaxAgentLine, n)}
	}
	if len(options) > agentMaxOptions {
		return "", nil, liveErr{400, fmt.Sprintf("at most %d options", agentMaxOptions)}
	}
	return text, cleanOptions(options), nil
}

func liveRefuse(w http.ResponseWriter, err error) {
	if e, ok := errors.AsType[liveErr](err); ok {
		writeErr(w, e.code, e.msg)
		return
	}
	writeErr(w, http.StatusInternalServerError, err.Error())
}

// linkLiveSay: POST /api/x/v1/agent/live/{id}/say {sayId, text, options?} → {call}.
func (s *Server) linkLiveSay(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SayID   string   `json:"sayId"`
		Text    string   `json:"text"`
		Options []string `json:"options"`
	}
	if !decode(w, r, &in) || !s.linkRate(w, r, "live", liveRateSay) {
		return
	}
	v, err := s.liveAgentSay(r.PathValue("id"), in.SayID, in.Text, in.Options)
	if err != nil {
		liveRefuse(w, err)
		return
	}
	writeJSON(w, http.StatusOK, liveAgentAnswer{Call: v})
}

// liveAgentSay adds a line of the agent's, once per sayID.
func (s *Server) liveAgentSay(id, sayID, text string, options []string) (*liveAgentView, error) {
	text, options, err := liveAgentLine(text, options)
	if err != nil {
		return nil, err
	}
	if text == "" {
		return nil, liveErr{400, "text is required"}
	}
	now := s.now()
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	if c != nil && sayID != "" && c.said[sayID] > 0 {
		v := c.agentView()
		l.mu.Unlock()
		return v, nil
	}
	if c == nil || !c.open() {
		l.mu.Unlock()
		return nil, liveMissing(c)
	}
	seq := c.add(liveLine{From: "agent", Text: text, Options: options}, now).Seq
	if sayID != "" {
		c.said[sayID] = seq
	}
	v := c.agentView()
	l.signal()
	l.mu.Unlock()
	s.livePublish(id)
	return v, nil
}

// linkLiveGet: GET /api/x/v1/agent/live/{id}?wait=0..25&until=joined|words → {call, take?}: at once when the user said
// something or the call ended, with until=joined also when somebody joined or a phone shows it without ringing.
func (s *Server) linkLiveGet(w http.ResponseWriter, r *http.Request) {
	if !s.linkRate(w, r, "livepoll", liveRatePoll) {
		return
	}
	id, joined := r.PathValue("id"), r.URL.Query().Get("until") == "joined"
	wait := time.NewTimer(min(max(time.Duration(qint(r, "wait", 0))*time.Second, 0), agentPollMax))
	defer wait.Stop()
	over := qint(r, "wait", 0) <= 0
	l := &s.lcall
	for {
		now := s.now()
		l.mu.Lock()
		l.prune(now)
		c := l.find(id)
		if c == nil || r.Context().Err() != nil {
			l.mu.Unlock()
			liveRefuse(w, errLiveGone)
			return
		}
		c.active = now
		out := liveAgentAnswer{Take: c.take(now)}
		if out.Take != nil || !c.open() && !c.owes() || joined && (!c.joined.IsZero() || c.quiet) || over {
			out.Call = c.agentView()
			l.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		changed := l.wait()
		l.mu.Unlock()
		select {
		case <-changed:
		case <-time.After(livePoll):
		case <-wait.C:
			over = true
		case <-r.Context().Done():
			return
		}
	}
}

// linkLiveEnd: POST /api/x/v1/agent/live/{id}/end {sayId, text?} → {call, take?}: a last line, and the agent hangs up.
func (s *Server) linkLiveEnd(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SayID string `json:"sayId"`
		Text  string `json:"text"`
	}
	if !decode(w, r, &in) || !s.linkRate(w, r, "live", liveRateSay) {
		return
	}
	id := r.PathValue("id")
	if liveClean(in.Text) != "" {
		if _, err := s.liveAgentSay(id, in.SayID, in.Text, nil); err != nil && err != error(errLiveEnded) {
			liveRefuse(w, err)
			return
		}
	}
	s.liveEnd(id, liveByAgent, "")
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	if c == nil {
		l.mu.Unlock()
		liveRefuse(w, errLiveGone)
		return
	}
	out := liveAgentAnswer{Call: c.agentView(), Take: c.take(s.now())}
	l.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// linkLiveAck: POST /api/x/v1/agent/live/ack {lease}.
func (s *Server) linkLiveAck(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Lease string `json:"lease"`
	}
	if !decode(w, r, &in) || !s.linkRate(w, r, "livepoll", liveRatePoll) {
		return
	}
	if !s.liveAck(in.Lease) {
		writeErr(w, http.StatusConflict, "that took too long: the words went back and come again")
		return
	}
	ok(w)
}

// ---- which session the call belongs to ----------------------------------------------------------------------------

// liveWho is what of a call finds its agent's session.
type liveWho struct {
	id, agent, project, mcpKey, hookKey string
	pid                                 int
	watch                               bool
}

// liveWhos are the calls an agent may still hear something of, oldest first.
func (s *Server) liveWhos() []liveWho {
	l := &s.lcall
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.calls) == 0 {
		return nil
	}
	l.prune(s.now())
	var out []liveWho
	for _, c := range l.calls {
		if c.open() || c.owes() {
			out = append(out, liveWho{c.id, c.agent, c.project, c.mcpKey, c.hookKey, c.pid, c.watch})
		}
	}
	return out
}

// liveSession is the hook session of the agent that opened q's call; "" when that isn't certain enough.
func (s *Server) liveSession(q liveWho) string {
	live := &s.amsg.live
	live.mu.Lock()
	defer live.mu.Unlock()
	if x := live.sessions[q.hookKey]; x != nil {
		return q.hookKey
	}
	var same, alike []*AgentSession // started by the same process; the same agent in the same folder
	for k, x := range live.sessions {
		if x.Source != "hook" || hookExt(k) != linkID {
			continue
		}
		isAlike := strings.EqualFold(x.Agent, q.agent) && x.Project == q.project
		if isAlike {
			alike = append(alike, x)
		}
		if q.pid > 0 && x.sentPID == q.pid {
			same = append(same, x)
		}
	}
	if len(same) > 1 { // one process runs several sessions
		same = slices.DeleteFunc(same, func(x *AgentSession) bool { return !slices.Contains(alike, x) })
		if len(same) != 1 {
			return ""
		}
	}
	if len(same) == 1 {
		return same[0].ID
	}
	if len(alike) != 1 {
		return ""
	}
	// The one that looks alike starts its hooks itself and runs beside the process that opened the call: another agent.
	if x := alike[0]; x.steady && q.watch && livePIDAlive(x.sentPID) && livePIDAlive(q.pid) {
		return ""
	}
	return alike[0].ID
}

// liveBind remembers a session found by its process and its folder: it stays the call's. (By the process alone isn't enough
// for that: it may run several sessions, and the right one hasn't had a hook event yet.)
func (s *Server) liveBind(q liveWho, key string) {
	if key == "" || key == q.hookKey || q.pid <= 0 {
		return
	}
	live := &s.amsg.live
	live.mu.Lock()
	x := live.sessions[key]
	sure := x != nil && x.sentPID == q.pid && strings.EqualFold(x.Agent, q.agent) && x.Project == q.project
	live.mu.Unlock()
	if !sure {
		return
	}
	l := &s.lcall
	l.mu.Lock()
	if c := l.find(q.id); c != nil {
		c.hookKey = key
	}
	l.mu.Unlock()
}

// liveHook: session key had a hook event, so its call isn't idle. With take, what it should tell the agent.
func (s *Server) liveHook(key, source string, take bool) *liveTake {
	var out *liveTake
	for _, q := range s.liveWhos() {
		if source == "mcp" {
			if key != q.mcpKey {
				continue
			}
		} else if s.liveSession(q) != key {
			continue
		} else {
			s.liveBind(q, key)
		}
		now := s.now()
		l := &s.lcall
		l.mu.Lock()
		if c := l.find(q.id); c != nil {
			c.active = now
			if take && out == nil {
				out = c.take(now)
			}
		}
		l.mu.Unlock()
	}
	return out
}

// liveSessionEnd: session key said it ended: so does its call.
func (s *Server) liveSessionEnd(key, source string) {
	for _, q := range s.liveWhos() {
		if source == "mcp" && key == q.mcpKey || source != "mcp" && s.liveSession(q) == key {
			s.liveEnd(q.id, liveGone, "")
		}
	}
}

// liveWake is what the wake hook of agent process pid gets of its live call: state live with the words, open while the
// call is open, or none. changed wakes the request that waits. The words wait for the hooks and tools of an agent
// at work, except when none of them comes for them.
func (s *Server) liveWake(pid int, session, waiter string, first bool) (agentWakeAnswer, <-chan struct{}) {
	none := agentWakeAnswer{State: "none"}
	l := &s.lcall
	l.mu.Lock()
	changed := l.wait()
	l.mu.Unlock()
	for _, q := range s.liveWhos() {
		key := s.liveSession(q)
		switch {
		case session != "" && key != "":
			if key != linkID+":"+session {
				continue
			}
			s.liveBind(q, key)
		case q.pid != pid || !s.liveOnly(pid):
			continue
		}
		live := &s.amsg.live
		live.mu.Lock()
		x := live.sessions[key]
		busy := x != nil && !x.resting
		live.mu.Unlock()
		now := s.now()
		l.mu.Lock()
		c := l.find(q.id)
		if c == nil {
			l.mu.Unlock()
			continue
		}
		if first || c.waker == "" {
			c.waker = waiter
		}
		if c.waker != waiter {
			l.mu.Unlock()
			continue
		}
		since := c.ended
		if words := c.untaken(); len(words) > 0 {
			since = words[0].At
		}
		var t *liveTake
		if !busy || now.Sub(since) >= liveWakeAfter {
			t = c.take(now)
		}
		if t != nil {
			c.waker = ""
		}
		more := c.open() || c.owes()
		l.mu.Unlock()
		if t != nil {
			return agentWakeAnswer{State: "live", Take: t}, changed
		}
		if more {
			return agentWakeAnswer{State: "open", Live: true}, changed
		}
	}
	return none, changed
}

// liveOnly: at most one hook session runs in process pid.
func (s *Server) liveOnly(pid int) bool {
	live := &s.amsg.live
	live.mu.Lock()
	defer live.mu.Unlock()
	n := 0
	for _, x := range live.sessions {
		if x.Source == "hook" && x.sentPID == pid {
			n++
		}
	}
	return n <= 1
}

// ---- what the agent does now --------------------------------------------------------------------------------------

// liveNudge looks at the agent's session again soon: at most every livePublishEvery.
func (s *Server) liveNudge() {
	l := &s.lcall
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.nudged || l.stop || l.current() == nil {
		return
	}
	l.nudged = true
	time.AfterFunc(max(0, livePublishEvery-time.Since(l.nudgeAt)), func() {
		l.mu.Lock()
		l.nudged, l.nudgeAt = false, time.Now()
		l.mu.Unlock()
		s.liveRefresh()
	})
}

// liveRefresh puts what the agent's session does now, and its open permission request, on the open call.
func (s *Server) liveRefresh() {
	var q liveWho
	l := &s.lcall
	l.mu.Lock()
	if c := l.current(); c != nil {
		q = liveWho{c.id, c.agent, c.project, c.mcpKey, c.hookKey, c.pid, c.watch}
	}
	l.mu.Unlock()
	if q.id == "" {
		return
	}
	key := s.liveSession(q)
	s.liveBind(q, key)
	var doing *liveDoing
	live := &s.amsg.live
	live.mu.Lock()
	x := live.sessions[key]
	if x == nil {
		x = live.sessions[q.mcpKey]
	}
	if x != nil {
		doing = &liveDoing{State: x.State}
		switch x.State {
		case "working":
			if n := len(x.Steps); n > 0 && x.Steps[n-1].Kind == "tool" && !liveTool(x.Steps[n-1].Tool) {
				doing.Tool, doing.Text = x.Steps[n-1].Tool, x.Steps[n-1].Text
			}
		case "needs":
			doing.Text = redactStep(x.Detail)
			if tool, _, _ := strings.Cut(x.Detail, ": "); liveTool(tool) {
				doing.Text = ""
			}
		}
	}
	live.mu.Unlock()
	var pending *livePending
	if key != "" {
		s.amsg.mu.Lock()
		for _, m := range s.amsg.list {
			if m.Tool != "" && m.State == "open" && !m.Quiet && m.Session == key {
				pending = &livePending{ID: m.ID, Title: m.Title}
			}
		}
		s.amsg.mu.Unlock()
	}
	l.mu.Lock()
	c := l.find(q.id)
	same := func() bool {
		return (c.doing == nil) == (doing == nil) && (doing == nil || *c.doing == *doing) &&
			(c.pending == nil) == (pending == nil) && (pending == nil || *c.pending == *pending)
	}
	if c == nil || !c.open() || same() {
		l.mu.Unlock()
		return
	}
	c.doing, c.pending = doing, pending
	c.rev++
	l.signal()
	l.mu.Unlock()
	s.livePublish(q.id)
}
