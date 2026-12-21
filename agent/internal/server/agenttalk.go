// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"orbit/internal/auth"
	"orbit/internal/claudecode"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Writing to an agent's session (docs/PROTOCOL.md 62). The user's text reaches Claude Code in one of two ways:
//   - the session is open: its own hook (`Orbit hook --talk`, an asyncRewake hook on SessionStart and Stop) waits
//     here in the background, takes the text and hands it to Claude Code, which reads it at once. Claude Code's next
//     UserPromptSubmit carries the text's id back: only then is it "delivered".
//   - the session has ended (its SessionEnd came): Orbit runs `claude -p --resume <id>` in the session's folder.
//
// Never both: a second process on an open session would write into the same conversation, and Claude Code doesn't
// refuse that. So a session counts as open until every start has had its end; in doubt the text waits.
//
// Who may write: this PC's dashboard, and a paired device whose agent_prompt permission the user set (auth/perms.go;
// off for every device and every trust level). Agents, their hooks and agent machines have no route to it. What the
// agent then does is asked about as always (hookAsk): Orbit passes no flag that skips a question. Texts, code changes
// and output are kept in memory only and never logged.

const (
	talkMaxText   = 8000             // characters of one prompt
	talkMaxQueue  = 5                // prompts waiting for one session
	talkMaxKept   = 20               // prompts kept per session
	talkMaxEnded  = 10               // ended sessions kept to be continued
	talkEndedFor  = 12 * time.Hour   // … this long
	talkWaitMax   = 12 * time.Hour   // a prompt nobody took in this long has failed
	talkSentMax   = 30 * time.Minute // handed over to a busy session: it must say so within this
	talkRunMax    = 2 * time.Hour    // a run Orbit started may take this long
	talkMaxRuns   = 3                // … and this many at once
	talkPollRate  = 600              // the hooks' polls a minute
	talkBodyLimit = 6*talkMaxText + 4096
)

var (
	talkPoll     = 400 * time.Millisecond // how often a waiting hook's request looks again
	talkGone     = 12 * time.Second       // a session whose hook hasn't asked for this long isn't listening
	talkConfirm  = 60 * time.Second       // handed over to a session at rest: it must take it within this
	talkClaude   = claudecode.Locate      // (tests replace these)
	talkWSLProbe = claudecode.ProbeWSL
	talkResume   = func(o claudecode.ResumeOptions) (talkProc, error) { return claudecode.Resume(o) }
	talkOS       = runtime.GOOS
)

type talkProc interface {
	Wait() (last string, err error)
	Kill()
}

// The states of a prompt.
const (
	talkWaiting   = "waiting"   // here, nobody took it yet
	talkSent      = "sent"      // handed over (or the run is starting); the session hasn't said it has it
	talkDelivered = "delivered" // the session said so
	talkFailed    = "failed"    // Reason says why
	talkCancelled = "cancelled"
)

// AgentPrompt is one prompt the user sent to a session.
type AgentPrompt struct {
	ID      string    `json:"id"`
	Session string    `json:"session"`
	Text    string    `json:"text"`
	By      string    `json:"by"` // the device it came from
	State   string    `json:"state"`
	How     string    `json:"how"`               // live (handed to the open session) | resume (Orbit continues the ended one)
	Reason  string    `json:"reason,omitempty"`  // failed: why
	Running bool      `json:"running,omitempty"` // resume: Claude Code is at work on it
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	byID    string    // the paired device's id ("" = this PC)
	token   string    // … and its token's hash then: re-paired since = another device
}

// talkSession is what Orbit knows about a session beyond the live list. Folder and distribution never leave this PC.
type talkSession struct {
	id       string // the agent's own session id
	agent    string
	cwd      string
	distro   string // the WSL distribution it runs in, as its hook said
	talks    bool   // its hooks can wait for a prompt (--talk)
	headless bool   // started by a program for one task (claude -p): never listens
	prompted bool   // it had a prompt: there is something to continue
	started  bool   // its start was seen
	opens    int    // terminals it is open in
	implied  bool   // … known from its prompt only: its start (an async hook too) is still to come
	ended    time.Time
	last     AgentSession // the ended session as it was, with its steps
	ours     bool         // its last prompt came through Orbit
	hidden   bool         // the user took it off the list
	waiter   string       // the hook that waits (a newer one replaces it)
	inflight int
	polled   time.Time
	run      talkProc // the run Orbit started
	runID    string   // … for this prompt ("" = none)
	prompts  []*AgentPrompt
	items    []AgentItem // agenttalk_content.go
}

type agentTalkState struct {
	mu   sync.Mutex // may be taken while s.amsg.live.mu is held, never the other way round
	sess map[string]*talkSession
	stop bool // Orbit is going away: nothing starts any more
}

var talkStates sync.Map // *Server → *agentTalkState

func (s *Server) talk() *agentTalkState {
	if v, ok := talkStates.Load(s); ok {
		return v.(*agentTalkState)
	}
	v, _ := talkStates.LoadOrStore(s, &agentTalkState{sess: map[string]*talkSession{}})
	return v.(*agentTalkState)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		// Reading is devQuiet: an open page asks again and again, which must never bring up a question on this PC.
		s.mux.Handle("GET /api/agent/sessions/{id...}", s.devQuiet(auth.PermNotify, s.talkGet))
		s.mux.Handle("POST /api/agent/prompts", s.dev("", s.talkPost)) // its permission is checked inside: the prompt names the session
		s.mux.Handle("DELETE /api/agent/prompts/{id}", s.dev("", s.talkCancel))
		s.mux.Handle("GET /api/x/v1/agent/talk", s.linkAuth(s.linkAgentTalk))
		s.mux.Handle("POST /api/x/v1/agent/hook/content", s.linkAuth(s.linkAgentContent))
		s.cfg.Watch(s.talkConfig)
	})
}

// ---- the hooks' side ------------------------------------------------------------------------------------------

// talkEvent notes a hook event of session key before the live list has it. It may turn in into what it means: the
// end of a turn Orbit's text began (Claude Code marks every stop after an asyncRewake as "a stop hook is active").
// steps are what an ended session that starts again did before.
func (s *Server) talkEvent(key, agent string, in *hookEvent) (steps []AgentStep) {
	if hookExt(key) != linkID || in.Source != "hook" {
		return nil
	}
	now := s.now()
	l := &s.amsg.live
	l.mu.Lock()
	var was AgentSession
	live := map[string]bool{}
	for k, x := range l.sessions {
		live[k] = true
		if k == key {
			was = *x
		}
	}
	l.mu.Unlock()
	t := s.talk()
	var kill talkProc
	changed := false
	t.mu.Lock()
	t.pruneLocked(live, key, now)
	x := t.sess[key]
	if x == nil {
		x = &talkSession{}
		t.sess[key] = x
	}
	x.id, x.agent, x.hidden = in.Session, cmp.Or(x.agent, agent), false
	x.cwd = cmp.Or(x.cwd, in.Project) // where it started: that is where Claude Code finds it again
	x.distro = cmp.Or(in.Distro, x.distro)
	x.talks = x.talks || in.Talks
	ourRun := in.Run != "" && in.Run == x.runID
	if !ourRun {
		x.headless = in.Headless
	}
	switch in.Event {
	case "start":
		steps = x.last.Steps
		if ourRun {
			break
		}
		if x.runID != "" { // opened at the PC while Orbit's run is on it: that one goes, the user's stays
			kill = x.run
			if p := x.prompt(x.runID); p != nil {
				p.fail("The session was opened at the PC, so Orbithread stopped its own run.", now)
			}
			x.runID, x.run, changed = "", nil, true
		}
		switch in.Kind {
		case "clear", "compact", "relisten":
			x.opens = max(x.opens, 1)
		default:
			if x.ended.IsZero() && x.opens > 0 && !x.implied && (x.listening() || was.ID != "" && !was.resting) {
				x.opens++ // the same session in a second terminal
			} else {
				x.opens = 1
			}
		}
		x.started, x.implied = true, false
		x.ended, x.last = time.Time{}, AgentSession{}
	case "prompt":
		x.prompted, x.ours = true, in.TalkID != "" || in.Woke || ourRun
		if !ourRun && x.opens == 0 {
			x.opens, x.implied, x.ended = 1, true, time.Time{}
		}
		if p := x.prompt(cmp.Or(in.TalkID, in.Run)); p != nil && (in.TalkID != "" || ourRun) {
			if p.State == talkSent || p.State == talkFailed {
				p.State, p.Reason, p.Updated, changed = talkDelivered, "", now, true
			}
			in.Text = strings.Join(strings.Fields(p.Text), " ")
		}
	case "working":
		if in.StopActive && x.ours {
			in.Event = "stop"
		}
	case "end":
		if ourRun {
			break // talkRunEnded: once the process is gone
		}
		if x.runID != "" { // the end of the terminal's that opened it meanwhile is not the run's
			break
		}
		if x.opens--; x.opens > 0 {
			break
		}
		changed = x.endLocked(was, now)
		x.failOpen("The session was closed before it took this. Send it again to continue the session in the background.", now)
	}
	t.mu.Unlock()
	if kill != nil {
		go kill.Kill()
	}
	if changed {
		s.talkChanged(key)
	}
	return steps
}

// stillOpen: a session that said "end" stays listed (another terminal has it, or Orbit's run goes on).
func (s *Server) talkStillOpen(key string) bool {
	t := s.talk()
	t.mu.Lock()
	defer t.mu.Unlock()
	x := t.sess[key]
	return x != nil && (x.opens > 0 || x.runID != "")
}

// endLocked keeps an ended session so it can be continued; false: nothing to continue.
func (x *talkSession) endLocked(was AgentSession, now time.Time) bool {
	x.opens, x.waiter = 0, ""
	x.ended = now
	if was.ID != "" {
		x.last = was
	}
	return true
}

func (x *talkSession) prompt(id string) *AgentPrompt {
	for _, p := range x.prompts {
		if p.ID == id && id != "" {
			return p
		}
	}
	return nil
}

func (p *AgentPrompt) open() bool { return p.State == talkWaiting || p.State == talkSent }

func (p *AgentPrompt) fail(why string, now time.Time) {
	p.State, p.Reason, p.Running, p.Updated = talkFailed, why, false, now
}

// failOpen fails every prompt the session hasn't confirmed.
func (x *talkSession) failOpen(why string, now time.Time) (any bool) {
	for _, p := range x.prompts {
		if p.open() {
			p.fail(why, now)
			any = true
		}
	}
	return any
}

func (x *talkSession) listening() bool {
	return x.waiter != "" && (x.inflight > 0 || time.Since(x.polled) < talkGone)
}

// resumable: the ended session can be continued with claude --resume.
func (x *talkSession) resumable() bool {
	return !x.ended.IsZero() && x.talks && !x.headless && x.agent == talkAgent && claudecode.ValidSession(x.id) &&
		x.cwd != "" && (x.prompted || !x.started)
}

// talkAgent is the one agent Orbit can write to (62.1 says why not the others).
const talkAgent = "Claude Code"

// pruneLocked forgets what belongs to sessions that are gone. live are the listed ones, key the one just heard from.
func (t *agentTalkState) pruneLocked(live map[string]bool, key string, now time.Time) {
	type old struct {
		key string
		at  time.Time
	}
	var ended []old
	for k, x := range t.sess {
		switch {
		case k == key || live[k] || x.runID != "" || x.listening():
		case x.hidden && now.Sub(x.polled) < talkEndedFor && x.waiter != "":
		case x.resumable() && now.Sub(x.ended) < talkEndedFor:
			ended = append(ended, old{k, x.ended})
		default:
			delete(t.sess, k)
		}
	}
	slices.SortFunc(ended, func(a, b old) int { return b.at.Compare(a.at) })
	for _, o := range ended[min(len(ended), talkMaxEnded):] {
		delete(t.sess, o.key)
	}
}

// talkAnswer is GET /api/x/v1/agent/talk's answer. State: message (ID, Text, By: hand it over) | open (nothing yet:
// ask again) | unknown (Orbit doesn't know the session, it was restarted: send its start again) | none (stop waiting).
type talkAnswer struct {
	State string `json:"state"`
	ID    string `json:"id,omitempty"`
	Text  string `json:"text,omitempty"`
	By    string `json:"by,omitempty"`
}

// linkAgentTalk: GET /api/x/v1/agent/talk?session=<id>&waiter=<random>&wait=<s ≤ 25>: a session's hook waits for what
// the user writes to it.
func (s *Server) linkAgentTalk(w http.ResponseWriter, r *http.Request) {
	none := func() { writeJSON(w, http.StatusOK, talkAnswer{State: "none"}) }
	sid, waiter := platform.CleanDisplay(r.URL.Query().Get("session"), 100), platform.CleanDisplay(r.URL.Query().Get("waiter"), 40)
	if s.callerOf(r).ext != linkID || !onThisPC(r) || sid == "" || waiter == "" {
		none()
		return
	}
	if !s.linkRate(w, r, "talk", talkPollRate) {
		return
	}
	key, first := linkID+":"+sid, r.URL.Query().Get("first") == "1"
	deadline := time.Now().Add(min(max(time.Duration(qint(r, "wait", 0))*time.Second, 0), agentPollMax))
	t := s.talk()
	t.mu.Lock()
	x := t.sess[key]
	switch {
	case !s.cfg.Get().Agents.Talk || t.stop:
		t.mu.Unlock()
		none()
		return
	case x == nil:
		t.mu.Unlock()
		writeJSON(w, http.StatusOK, talkAnswer{State: "unknown"})
		return
	case !x.ended.IsZero(), x.waiter != waiter && !first && x.waiter != "":
		t.mu.Unlock()
		none()
		return
	}
	news := !x.listening()
	x.waiter, x.talks = waiter, true
	x.inflight++
	t.mu.Unlock()
	if news {
		s.talkChanged(key)
	}
	defer func() {
		t.mu.Lock()
		x.inflight--
		x.polled = time.Now()
		t.mu.Unlock()
	}()
	s.hookAlive(key)
	for {
		on := s.cfg.Get().Agents.Talk
		paused := s.paused()
		t.mu.Lock()
		if !on || t.stop || x.waiter != waiter || !x.ended.IsZero() || t.sess[key] != x {
			t.mu.Unlock()
			none()
			return
		}
		var give *AgentPrompt
		dropped := false
		if r.Context().Err() == nil && x.runID == "" && !slices.ContainsFunc(x.prompts, func(p *AgentPrompt) bool { return p.State == talkSent }) {
			for _, p := range x.prompts {
				if p.State != talkWaiting || paused && p.byID != "" {
					continue
				}
				if why := s.talkRevoked(p); why != "" { // the permission as it is now, not as it was
					p.fail(why, s.now())
					dropped = true
					continue
				}
				p.State, p.How, p.Updated = talkSent, "live", s.now()
				give = p
				break
			}
		}
		if give != nil {
			x.waiter = "" // this hook ends with it; the next Stop's hook listens again
			a := talkAnswer{State: "message", ID: give.ID, Text: give.Text, By: give.By}
			t.mu.Unlock()
			s.talkChanged(key)
			s.talkWatch(key, a.ID)
			writeJSON(w, http.StatusOK, a)
			return
		}
		t.mu.Unlock()
		if dropped {
			s.talkChanged(key)
		}
		if !time.Now().Before(deadline) {
			writeJSON(w, http.StatusOK, talkAnswer{State: "open"})
			return
		}
		select {
		case <-time.After(talkPoll):
		case <-r.Context().Done():
			return
		}
	}
}

// hookAlive: session key's hook is waiting, so the session is open: it stays listed however long it rests.
func (s *Server) hookAlive(key string) {
	l := &s.amsg.live
	l.mu.Lock()
	if ss := l.sessions[key]; ss != nil {
		ss.alive = s.now()
	}
	l.mu.Unlock()
}

// talkWatch fails a prompt that was handed over when the session doesn't confirm it: soon when it is at rest (it would
// have started at once), later when it is busy (it reads it between two steps).
func (s *Server) talkWatch(key, id string) {
	time.AfterFunc(talkConfirm, func() {
		l := &s.amsg.live
		l.mu.Lock()
		busy := l.sessions[key] != nil && !l.sessions[key].resting
		l.mu.Unlock()
		t := s.talk()
		t.mu.Lock()
		x := t.sess[key]
		var p *AgentPrompt
		if x != nil {
			p = x.prompt(id)
		}
		now := s.now()
		again, failed := false, false
		if p != nil && p.State == talkSent && !t.stop {
			if busy && now.Sub(p.Updated) < talkSentMax {
				again = true
			} else {
				p.fail("The session was handed this and never said it has it. Look at the PC before you send it again.", now)
				failed = true
			}
		}
		t.mu.Unlock()
		if again {
			s.talkWatch(key, id)
		}
		if failed {
			s.talkChanged(key)
		}
	})
}

// talkRevoked: why a waiting prompt may no longer go to the session ("" = it may).
func (s *Server) talkRevoked(p *AgentPrompt) string {
	if s.now().Sub(p.Created) > talkWaitMax {
		return "The session never took it."
	}
	if p.byID == "" {
		return ""
	}
	d, found := s.cfg.Get().Device(p.byID)
	if saved := d.Perms[auth.PermPrompt]; !found || d.TokenHash != p.token || saved != auth.Allow && saved != auth.Ask {
		return p.By + " may no longer write to AI agents on this PC."
	}
	return ""
}

// talkConfig: what a change of settings ends. Turned off: every waiting prompt and every run. A device unpaired or
// denied: its own. Content turned off: everything kept of it.
func (s *Server) talkConfig(old, new config.Config) {
	if _, ok := talkStates.Load(s); !ok {
		return
	}
	t := s.talk()
	off := old.Agents.Talk && !new.Agents.Talk
	noContent := old.Agents.Content && !new.Agents.Content
	if !off && !noContent && len(old.Devices) == 0 {
		return
	}
	now := s.now()
	var kill []talkProc
	var changed []string
	t.mu.Lock()
	for k, x := range t.sess {
		any := false
		if noContent && len(x.items) > 0 {
			x.items, any = nil, true
		}
		for _, p := range x.prompts {
			why := ""
			if off {
				why = "Writing to sessions was turned off."
			} else if p.byID != "" {
				why = s.talkRevoked(p)
			}
			if why == "" || !p.open() && !p.Running {
				continue
			}
			if p.ID == x.runID {
				kill = append(kill, x.run)
			}
			p.fail(why, now)
			any = true
		}
		if any {
			changed = append(changed, k)
		}
	}
	t.mu.Unlock()
	for _, p := range kill {
		if p != nil {
			go p.Kill()
		}
	}
	for _, k := range changed {
		s.talkChanged(k)
	}
}

// talkStop ends the runs Orbit started (Shutdown).
func (s *Server) talkStop() {
	v, ok := talkStates.Load(s)
	if !ok {
		return
	}
	t := v.(*agentTalkState)
	var wg sync.WaitGroup
	t.mu.Lock()
	t.stop = true
	for _, x := range t.sess {
		if x.run != nil {
			wg.Go(x.run.Kill)
		}
	}
	t.mu.Unlock()
	wg.Wait()
}

// talkChanged tells the dashboard and the devices that a session's page has news (its id only).
func (s *Server) talkChanged(key string) {
	s.events.PublishPerm("agenttalk", auth.PermNotify, map[string]string{"session": key})
}

// ---- the user's side ------------------------------------------------------------------------------------------

// talkPeer is the device that writes and its saved decision (not one the home network raised); 403 otherwise.
func (s *Server) talkPeer(w http.ResponseWriter, r *http.Request) (*auth.Peer, auth.Decision, bool) {
	p := peerOf(r)
	if p.Local {
		return p, auth.Allow, true
	}
	if d := s.talkMay(p); d == auth.Allow || d == auth.Ask {
		return p, d, true
	}
	writeErr(w, http.StatusForbidden, permMessage(p, auth.PermPrompt))
	return nil, auth.Deny, false
}

func (s *Server) talkMay(p *auth.Peer) auth.Decision {
	if p.Local {
		return auth.Allow
	}
	d, found := s.cfg.Get().Device(p.DeviceID)
	if !found || d.Agent() {
		return auth.Deny
	}
	return cmp.Or(d.Perms[auth.PermPrompt], auth.Deny)
}

// AgentTalk says whether the user can write to a session from where they look, and if not why.
type AgentTalk struct {
	Can  bool   `json:"can"`
	How  string `json:"how,omitempty"`  // live | resume
	Code string `json:"code,omitempty"` // can't: off | agent | machine | hooks | headless | permission | ended; can: "" | quiet (the session isn't listening now)
	Text string `json:"text,omitempty"` // the same for people
	Ask  bool   `json:"ask,omitempty"`  // this PC asks at its screen first
}

// talkCan: t.mu is not held.
func (s *Server) talkCan(key string, ss AgentSession, d auth.Decision) AgentTalk {
	pc := s.cfg.Name()
	no := func(code, text string) AgentTalk { return AgentTalk{Code: code, Text: text} }
	switch {
	case hookExt(key) != linkID:
		return no("machine", "Orbithread can write only to sessions on the PC it runs on.")
	case ss.Agent != talkAgent:
		return no("agent", ss.Agent+" has no way for another program to hand a message to its session, so you can only follow it here.")
	case !s.cfg.Get().Agents.Talk:
		return no("off", "Writing to sessions is off on "+pc+". Turn it on there in Settings, AI agents.")
	case d != auth.Allow && d != auth.Ask:
		return no("permission", "This device may not write to AI agents on "+pc+". Allow it there in Settings, Permissions.")
	}
	t := s.talk()
	t.mu.Lock()
	defer t.mu.Unlock()
	x := t.sess[key]
	switch {
	case x == nil || !x.talks:
		return no("hooks", "Claude Code's hooks on "+pc+" are from an older Orbithread, or the session started before this one did. Set the hooks up again and start a new session.")
	case x.headless:
		return no("headless", "A program started this session for one task: it takes no messages.")
	case x.runID != "":
		return AgentTalk{Can: true, How: "resume", Ask: d == auth.Ask, Text: "It is working on your last message. The next one waits its turn."}
	case !x.ended.IsZero() && !x.resumable():
		return no("ended", "This session has ended and can't be continued from here.")
	case !x.ended.IsZero():
		return AgentTalk{Can: true, How: "resume", Ask: d == auth.Ask,
			Text: "This session has ended. Your message continues it in the background on " + pc + ". What it wants to run is still asked about, and refused when nobody answers."}
	case !x.listening():
		return AgentTalk{Can: true, How: "live", Code: "quiet", Ask: d == auth.Ask,
			Text: "This session isn't listening right now. A message waits until its next reply at the PC."}
	}
	return AgentTalk{Can: true, How: "live", Ask: d == auth.Ask,
		Text: "Claude Code marks a message from here as not typed by you. Claude may refuse it, or ask you to confirm at the PC."}
}

// talkEnded lists the ended sessions that can be continued, newest first, without their steps.
func (s *Server) talkEnded() []AgentSession {
	out := []AgentSession{}
	if !s.cfg.Get().Agents.Talk {
		return out
	}
	now := s.now()
	t := s.talk()
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, x := range t.sess {
		if x.resumable() && x.runID == "" && !x.hidden && now.Sub(x.ended) < talkEndedFor {
			out = append(out, x.endedView(k, false))
		}
	}
	slices.SortFunc(out, func(a, b AgentSession) int { return b.Updated.Compare(a.Updated) })
	return out[:min(len(out), talkMaxEnded)]
}

func (x *talkSession) endedView(key string, steps bool) AgentSession {
	v := x.last
	v.ID, v.Agent, v.State, v.Source = key, x.agent, "ended", "hook"
	v.Project = cmp.Or(v.Project, projectName(x.cwd))
	v.Updated, v.Since = x.ended, x.ended
	if v.Started.IsZero() {
		v.Started = x.ended
	}
	if !steps {
		v.Steps = nil
	}
	return v
}

// agentSessionView is GET /api/agent/sessions/{id}: one session with everything there is to see of it.
type agentSessionView struct {
	Session AgentSession  `json:"session"` // with its steps
	Ended   bool          `json:"ended"`
	Content bool          `json:"content"` // code changes, output and replies are kept (Settings, AI agents)
	Items   []AgentItem   `json:"items"`   // … these, oldest first
	Prompts []AgentPrompt `json:"prompts"` // what the user wrote to it, oldest first
	Talk    AgentTalk     `json:"talk"`
}

// talkGet: GET /api/agent/sessions/{id…}.
func (s *Server) talkGet(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("id")
	v, ok := s.talkView(key)
	if !ok {
		writeErr(w, http.StatusNotFound, "that session isn't there any more")
		return
	}
	v.Talk = s.talkCan(key, v.Session, s.talkMay(peerOf(r)))
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) talkView(key string) (agentSessionView, bool) {
	v := agentSessionView{Content: s.cfg.Get().Agents.Content, Items: []AgentItem{}, Prompts: []AgentPrompt{}}
	l := &s.amsg.live
	l.mu.Lock()
	s.hookPruneLocked(s.now())
	found := false
	if ss := l.sessions[key]; ss != nil {
		v.Session, found = *ss, true
	}
	l.mu.Unlock()
	t := s.talk()
	t.mu.Lock()
	defer t.mu.Unlock()
	x := t.sess[key]
	if x == nil {
		return v, found
	}
	if !found {
		if !x.resumable() && x.runID == "" || x.hidden {
			return v, false
		}
		v.Session = x.endedView(key, true)
	}
	v.Ended = !x.ended.IsZero() && x.runID == ""
	if v.Content {
		v.Items = append(v.Items, x.items...)
	}
	for _, p := range x.prompts {
		v.Prompts = append(v.Prompts, *p)
	}
	return v, true
}

// talkPost: POST /api/agent/prompts {"session","text","resume"} → the prompt (AgentPrompt), waiting. resume must be
// true to continue a session that has ended: the sender knows that a run in the background starts.
func (s *Server) talkPost(w http.ResponseWriter, r *http.Request) {
	p, perm, allowed := s.talkPeer(w, r)
	if !allowed {
		return
	}
	var in struct {
		Session string `json:"session"`
		Text    string `json:"text"`
		Resume  bool   `json:"resume"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, talkBodyLimit)
	if !decode(w, r, &in) {
		return
	}
	text := strings.TrimSpace(cleanOutput(in.Text))
	if text == "" {
		writeErr(w, http.StatusBadRequest, "write something first")
		return
	}
	if n := utf8.RuneCountInString(text); n > talkMaxText {
		writeErr(w, http.StatusBadRequest, "that is too long: "+strconv.Itoa(n)+" of at most "+strconv.Itoa(talkMaxText)+" characters")
		return
	}
	if s.opt.Demo || s.opt.DryRun {
		writeErr(w, http.StatusConflict, "nothing is sent in the demo")
		return
	}
	v, found := s.talkView(in.Session)
	can := s.talkCan(in.Session, v.Session, perm)
	check := func() bool {
		switch {
		case !found:
			writeErr(w, http.StatusNotFound, "that session isn't there any more")
		case !can.Can:
			writeErr(w, http.StatusConflict, can.Text)
		case can.How == "resume" && !in.Resume:
			writeErr(w, http.StatusConflict, "This session has ended meanwhile. Send it again to continue the session in the background.")
		default:
			return true
		}
		return false
	}
	if !check() {
		return
	}
	if perm == auth.Ask {
		asker := *p
		asker.Perms = map[string]auth.Decision{auth.PermPrompt: auth.Ask}
		where := v.Session.Project
		if where != "" {
			where = " in " + where
		}
		if !s.allowed(&asker, auth.PermPrompt, "To "+v.Session.Agent+where+": "+talkPreview(text)) {
			writeErr(w, http.StatusForbidden, "It wasn't allowed on "+s.cfg.Name()+".")
			return
		}
		// all of it may have changed while this PC was asking
		if p, perm, allowed = s.talkPeer(w, r); !allowed {
			return
		}
		if s.paused() {
			s.refusePaused(w)
			return
		}
		v, found = s.talkView(in.Session)
		if can = s.talkCan(in.Session, v.Session, perm); !check() {
			return
		}
	}
	now := s.now()
	np := &AgentPrompt{ID: config.RandomHex(8), Session: in.Session, Text: text, By: cmp.Or(cleanLabel(p.Name, 48), "a device"),
		State: talkWaiting, How: can.How, Created: now, Updated: now}
	if p.Local {
		np.By = s.cfg.Name()
	} else {
		d, _ := s.cfg.Get().Device(p.DeviceID)
		np.byID, np.token = d.ID, d.TokenHash
	}
	t := s.talk()
	t.mu.Lock()
	x := t.sess[in.Session]
	open := 0
	if x != nil {
		for _, q := range x.prompts {
			if q.State == talkWaiting {
				open++
			}
		}
	}
	if x == nil || t.stop || open >= talkMaxQueue {
		t.mu.Unlock()
		writeErr(w, http.StatusConflict, "Several messages are waiting for this session already.")
		return
	}
	x.prompts = append(x.prompts, np)
	for len(x.prompts) > talkMaxKept {
		i := slices.IndexFunc(x.prompts, func(q *AgentPrompt) bool { return !q.open() && !q.Running })
		if i < 0 {
			break
		}
		x.prompts = slices.Delete(x.prompts, i, i+1)
	}
	out := *np
	t.mu.Unlock()
	logf("agents: a message from %s for a %s session (%d characters)", out.By, v.Session.Agent, utf8.RuneCountInString(text))
	s.talkChanged(in.Session)
	s.talkRunNext(in.Session)
	writeJSON(w, http.StatusOK, out)
}

// talkPreview is a prompt on this PC's question: whole when it fits, else marked as cut.
func talkPreview(text string) string {
	t := strings.Join(strings.Fields(text), " ")
	if r := []rune(t); len(r) > 120 {
		return "“" + string(r[:120]) + "…” (+" + strconv.Itoa(len(r)-120) + " characters)"
	}
	return "“" + t + "”"
}

// talkCancel: DELETE /api/agent/prompts/{id}: take back a prompt nobody took yet, or stop the run it started. The
// device that sent it may, this PC, and a device that is allowed (not ask) to write.
func (s *Server) talkCancel(w http.ResponseWriter, r *http.Request) {
	p, perm, allowed := s.talkPeer(w, r)
	if !allowed {
		return
	}
	id := r.PathValue("id")
	now := s.now()
	t := s.talk()
	var run talkProc
	key, code, msg := "", http.StatusNotFound, "that message isn't there any more"
	t.mu.Lock()
	for k, x := range t.sess {
		q := x.prompt(id)
		if q == nil || !p.Local && q.byID != p.DeviceID && perm != auth.Allow {
			continue
		}
		switch {
		case q.State == talkWaiting:
			q.State, q.Updated, key = talkCancelled, now, k
		case x.runID == id:
			q.fail("Stopped.", now)
			run, key = x.run, k
		default:
			code, msg = http.StatusConflict, "The session has it already: it can't be taken back."
		}
	}
	t.mu.Unlock()
	if key == "" {
		writeErr(w, code, msg)
		return
	}
	if run != nil {
		run.Kill()
	}
	s.talkChanged(key)
	ok(w)
}

// talkForget: the user took a session off the list. What was kept of it goes; a run goes on and brings it back.
func (s *Server) talkForget(key string) {
	t := s.talk()
	t.mu.Lock()
	x := t.sess[key]
	if x != nil && x.runID == "" {
		if x.ended.IsZero() {
			x.failOpen("The session was taken off the list.", s.now())
			x.items, x.hidden = nil, true
		} else {
			delete(t.sess, key)
		}
	}
	t.mu.Unlock()
	if x != nil {
		s.talkChanged(key)
	}
}

// ---- continuing an ended session ------------------------------------------------------------------------------

// talkRunNext starts the next waiting prompt of an ended session, if there is one and nothing holds it back.
func (s *Server) talkRunNext(key string) {
	if !s.cfg.Get().Agents.Talk {
		return
	}
	now, paused := s.now(), s.paused()
	t := s.talk()
	t.mu.Lock()
	x := t.sess[key]
	running := 0
	for _, y := range t.sess {
		if y.runID != "" {
			running++
		}
	}
	if x == nil || t.stop || x.runID != "" || x.opens > 0 || !x.resumable() || running >= talkMaxRuns {
		t.mu.Unlock()
		return
	}
	var p *AgentPrompt
	for _, q := range x.prompts {
		if q.State != talkWaiting || paused && q.byID != "" { // paused: nothing from other devices (PROTOCOL 48)
			continue
		}
		if why := s.talkRevoked(q); why != "" {
			q.fail(why, now)
			continue
		}
		p = q
		break
	}
	if p == nil {
		t.mu.Unlock()
		return
	}
	p.State, p.How, p.Running, p.Updated = talkSent, "resume", true, now
	x.runID = p.ID // from here on the session is taken: a start without this mark ends the run
	o := claudecode.ResumeOptions{Dir: x.cwd, Session: x.id, Prompt: p.Text, Mark: p.ID}
	distro := x.distro
	t.mu.Unlock()
	s.talkChanged(key)
	go s.talkRun(key, p.ID, distro, o)
}

// talkRun runs one prompt of an ended session to its end.
func (s *Server) talkRun(key, id, distro string, o claudecode.ResumeOptions) {
	fail := func(why string) { s.talkRunEnded(key, id, why) }
	if talkOS == "windows" && claudecode.LinuxPath(o.Dir) { // a session in WSL
		exe, err := claudecode.WSLExe()
		if err != nil || !claudecode.ValidDistro(distro) {
			fail("Orbithread doesn't know which WSL distribution the session ran in.")
			return
		}
		info, err := talkWSLProbe(distro)
		if err != nil || info.Claude == "" {
			fail("Claude Code wasn't found in WSL (" + distro + ").")
			return
		}
		o.Exe, o.WSL = info.Claude, &claudecode.WSL{Exe: exe, Distro: distro, Shell: info.Shell}
	} else {
		exe, err := talkClaude()
		if err != nil {
			fail("Claude Code wasn't found on this PC.")
			return
		}
		o.Exe = exe
	}
	t := s.talk()
	t.mu.Lock()
	x := t.sess[key]
	if x == nil || x.runID != id || t.stop || x.prompt(id) == nil || !x.prompt(id).open() { // opened, stopped or turned off meanwhile
		t.mu.Unlock()
		fail("")
		return
	}
	run, err := talkResume(o) // under the lock: whoever ends this run finds it
	if err == nil {
		x.run = run
	}
	t.mu.Unlock()
	if err != nil {
		fail("Claude Code couldn't start: " + redactText(platform.CleanDisplay(err.Error(), 200)))
		return
	}
	logf("agents: continuing an ended %s session in the background", talkAgent)
	late := time.AfterFunc(talkRunMax, func() {
		t.mu.Lock()
		if p := x.prompt(id); p != nil && x.runID == id {
			p.fail("Stopped: it took longer than two hours.", s.now())
		}
		t.mu.Unlock()
		run.Kill()
	})
	last, err := run.Wait()
	late.Stop()
	logf("agents: the background run ended (%s)", map[bool]string{true: "finished", false: "with an error"}[err == nil])
	switch {
	case err != nil && last != "":
		fail("Claude Code stopped with an error: " + redactText(platform.CleanDisplay(last, 200)))
	case err != nil:
		fail("Claude Code stopped with an error.")
	default:
		fail("")
	}
}

// talkRunEnded: the run for prompt id is over. why: what went wrong ("" = nothing).
func (s *Server) talkRunEnded(key, id, why string) {
	l := &s.amsg.live
	l.mu.Lock()
	var was AgentSession
	if ss := l.sessions[key]; ss != nil {
		was = *ss
	}
	l.mu.Unlock()
	now := s.now()
	t := s.talk()
	t.mu.Lock()
	x, mine := t.sess[key], false
	if x != nil {
		if p := x.prompt(id); p != nil {
			p.Running, p.Updated = false, now
			switch {
			case p.State == talkFailed || p.State == talkCancelled: // it was stopped: its reason stands
			case why != "":
				p.fail(why, now)
			case p.State == talkSent:
				p.fail("Claude Code ended without saying it took this. Its hooks may be off for this folder.", now)
			}
		}
		if x.runID == id {
			mine = true
			x.run, x.runID = nil, ""
			x.endLocked(was, now)
		}
	}
	t.mu.Unlock()
	if mine {
		s.hookForget(key)
	}
	s.talkChanged(key)
	s.talkRunNext(key)
	if mine { // a place is free: another session's prompt may have waited for it
		s.talkRunWaiting()
	}
}

// talkRunWaiting starts what waits for an ended session: a place is free, or a pause is over (publishPrivacy).
func (s *Server) talkRunWaiting() {
	v, ok := talkStates.Load(s)
	if !ok {
		return
	}
	t := v.(*agentTalkState)
	t.mu.Lock()
	var keys []string
	for k, x := range t.sess {
		if x.runID == "" && !x.ended.IsZero() && slices.ContainsFunc(x.prompts, func(p *AgentPrompt) bool { return p.State == talkWaiting }) {
			keys = append(keys, k)
		}
	}
	t.mu.Unlock()
	for _, k := range keys {
		s.talkRunNext(k)
	}
}
