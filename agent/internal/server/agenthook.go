// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Agent hooks and live sessions (docs/PROTOCOL.md 42): `Orbit hook` runs from an agent's own hooks (Claude Code's
// SessionStart, UserPromptSubmit, PermissionRequest, Notification, Stop, SessionEnd; the hooks of Codex, Gemini CLI,
// Cursor, Copilot CLI and opencode, 42.5) and posts each event here. Orbit keeps a live list of the sessions it has seen (the Agent inbox's "Running now"), shows a short
// status when one finishes or needs the user (the island when they're at this PC, their devices when away), and
// turns a permission request into a question with Allow / Deny that the hook waits on. Quiet hours, a pause, gaming
// mode and muting work exactly as for agent messages (agentquiet.go): a hushed status is shown nowhere and a hushed
// permission question goes to the inbox only, so the hook falls back to the agent's own prompt at once. Each session
// keeps its last steps (what the user asked, the tools that ran: one line each), in memory, listed and never shown.

const (
	hookRate        = 120              // hook events a minute
	hookMaxSessions = 40               // sessions kept
	hookDoneFor     = 2 * time.Hour    // a finished (or idle) session stays listed this long
	hookStaleAfter  = 6 * time.Hour    // a session nobody updated for this long is dropped (its terminal was closed)
	hookWaitHere    = 90 * time.Second // a permission question while the user is at this PC
	hookWaitAway    = 10 * time.Minute // … and while they're away
	hookWaitMin     = 15 * time.Second
	hookAskedFor    = 10 * time.Minute // Claude's own "needs your permission" notification after we asked: not again
	hookPresenceFor = 30 * time.Second // one presence answer serves the hook events this long
	hookStatusTTL   = 10 * time.Second // a status card on the island
	hookMaxAsks     = 8                // permission questions open at once (one per session); more: the terminal asks
	hookMaxDetail   = 12 << 10         // bytes of a tool's input shown with a permission request
	hookMaxSteps    = 20               // steps kept per session (memory only)
	hookStepText    = 120              // characters of one step's line
	hookStepBytes   = 4 << 10          // bytes of a session's steps at most (the oldest go first)
	hookStopTwice   = 30 * time.Second // a second "finished" of the same session this soon (Codex's notify and Stop hook): not shown again
	hookPlanMax     = 200              // plan items counted at most (a longer plan is scaled to this)

	// The answers of a permission question (the hook maps them to its decision; cmd/orbit/hook.go).
	PermAllow    = "Allow once"
	PermDeny     = "Deny"
	PermSession  = "Allow for this session"
	PermTerminal = "Ask in terminal"
)

// AgentSession is one agent session Orbit has heard of through hooks or MCP.
type AgentSession struct {
	ID       string          `json:"id"`               // orbit-mcp:<the agent's session id>
	Agent    string          `json:"agent"`            // "Claude Code", "Codex"…
	Project  string          `json:"project"`          // the folder's name (never the full path)
	Branch   string          `json:"branch,omitempty"` // its git branch, as the hook read it
	App      string          `json:"app,omitempty"`    // the app the agent runs in ("T3 Code")
	State    string          `json:"state"`            // idle | working | needs | done
	Detail   string          `json:"detail,omitempty"` // what it needs, or its last words (one line)
	Source   string          `json:"source"`           // hook | mcp
	Started  time.Time       `json:"started"`
	Updated  time.Time       `json:"updated"`
	Since    time.Time       `json:"since"`              // when State became what it is
	Progress *AgentProgress  `json:"progress,omitempty"` // the agent's own plan, as its last plan tool wrote it
	Steps    []AgentStep     `json:"steps,omitempty"`    // what it did lately, oldest first (hookMaxSteps, hookStepBytes)
	PID      int             `json:"-"`                  // the agent's process on this PC (Coding mode; never sent anywhere)
	asked    time.Time       // the last permission question
	told     string          // what this session was last told of the user: "" (nothing yet) | desk | away (hookPresenceNote)
	once     map[string]bool // tools the user answered "Allow once" for in this session (hookAsk offers the session first)
	alive    time.Time       // its hook waited for the user's text (agenttalk.go): it is open, however long it rests
	resting  bool            // its turn is over: it waits for the user's next prompt
	sentPID  int             // the process that started its last hook, as the hook said (livecall_agent.go matches by it)
	steady   bool            // … the same for two hooks in a row: the agent itself, not a shell in between
	open     *AgentOpen      // the app's chat to go back to (agentopen.go), as the last event that had one said
}

// AgentProgress is how far a session's plan is: Done of Total items finished (Total 1 to hookPlanMax). Only what
// the hook read from the agent's plan tool (TodoWrite, update_plan; hookEvent done / total), never guessed.
type AgentProgress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// planOf is the progress a tool_done event tells, nil for none or nonsense.
func planOf(done, total int) *AgentProgress {
	if total <= 0 || done < 0 || done > total {
		return nil
	}
	if total > hookPlanMax {
		done, total = done*hookPlanMax/total, hookPlanMax
	}
	return &AgentProgress{Done: done, Total: total}
}

// AgentStep is one thing a session did: a tool that ran, or what the user asked. Only the one line the hook sent
// (a command's first line, a file, a pattern; the prompt's first words): file contents and tool output are never in a
// step (agenttalk_content.go keeps those apart, once the user turned them on).
type AgentStep struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`           // tool | prompt
	Tool string    `json:"tool,omitempty"` // tool: its name ("Bash", "github/create_issue")
	Text string    `json:"text,omitempty"` // tool: its one line; prompt: what the user asked, cut short
}

// publishSessions sends the list to the dashboard and paired devices, without the steps: a session's own
// page has them (GET /api/agent/sessions/{id}, agenttalk.go).
func (s *Server) publishSessions(list []AgentSession) {
	pub := slices.Clone(list)
	for i := range pub {
		pub[i].Steps = nil
	}
	s.events.PublishPerm("agentsessions", auth.PermNotify, pub)
	s.liveNudge()       // what the agent of the live call does now (livecall_agent.go)
	s.morningNote(list) // what finished in the quiet hours, for the Morning card (agentmorning.go)
}

var (
	// NAME=value where the name says it's a secret (an api key, --password=…, a token in quotes)
	stepSecretRe = regexp.MustCompile(`(?i)([A-Za-z0-9_.-]*(?:KEY|TOKEN|SECRET|PASS)[A-Za-z0-9_.-]*\s*=\s*)("[^"]*"?|'[^']*'?|[^\s"']+)`)
	// Authorization: <its value>, and a bare "Bearer <token>" / "Basic <token>"
	stepAuthRe   = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*)(?:(?:bearer|basic|token|digest)\s+)?[^\s"',;]+`)
	stepBearerRe = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{6,}`)
	// an address's user:password@, query and fragment
	stepURLUserRe  = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^\s/@"'<>]+@`)
	stepURLQueryRe = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s?#"'<>]*)[?#][^\s"'<>]*`)
)

// redactStep takes what looks like a secret out of a step's line before it is kept: values of NAME=value where the
// name has KEY, TOKEN, SECRET or PASS in it, Authorization and Bearer values, an address's login, query and fragment.
func redactStep(s string) string {
	s = stepAuthRe.ReplaceAllString(s, "${1}***")
	s = stepBearerRe.ReplaceAllString(s, "${1} ***")
	s = stepSecretRe.ReplaceAllString(s, "${1}***")
	s = stepURLUserRe.ReplaceAllString(s, "${1}***@")
	return stepURLQueryRe.ReplaceAllString(s, "${1}")
}

// addStep appends a step to the session (a new slice: lists already published keep theirs), keeping the last
// hookMaxSteps within hookStepBytes.
func (ss *AgentSession) addStep(st AgentStep) {
	if st.Kind == "prompt" && st.Text == "" {
		return
	}
	st.Text = redactStep(st.Text)
	steps := append(slices.Clone(ss.Steps), st)
	if len(steps) > hookMaxSteps {
		steps = steps[len(steps)-hookMaxSteps:]
	}
	size := 0
	for _, x := range steps {
		size += len(x.Tool) + len(x.Text) + 40
	}
	for size > hookStepBytes && len(steps) > 1 {
		size -= len(steps[0].Tool) + len(steps[0].Text) + 40
		steps = steps[1:]
	}
	ss.Steps = steps
}

type agentLive struct {
	mu       sync.Mutex
	sessions map[string]*AgentSession
	polls    map[string]*askPoll // open permission questions, by message id: is their hook still waiting?
	presAt   time.Time           // the cached presence answer (hookPresence)
	pres     Presence
	seenMu   sync.Mutex          // guards seen alone (agentHush may run under the other locks)
	seen     map[string][]string // agent machine name → the agent names that came through it (agentSeen)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/x/v1/agent/hook", s.linkAuth(s.linkAgentHook)) // Orbit's MCP connection (agentlink.go)
		s.mux.Handle("POST /api/x/v1/agent/messages/{id}/close", s.linkAuth(s.linkAgentClose))
		s.mux.Handle("GET /api/agent/sessions", s.dev(auth.PermNotify, s.agentSessionsGet))
		s.mux.Handle("DELETE /api/agent/sessions/{id...}", s.dev(auth.PermNotify, s.agentSessionDelete))
	})
}

// hookEvent is the body of POST /api/x/v1/agent/hook.
type hookEvent struct {
	Event   string `json:"event"`   // start | prompt | working | tool_done | permission | needs | stop | end
	Agent   string `json:"agent"`   // the agent's name ("Claude Code"); muting goes by it
	Session string `json:"session"` // the agent's session id (opaque)
	Project string `json:"project"` // its working folder; only the last element is kept
	Source  string `json:"source"`  // hook (default) | mcp
	Kind    string `json:"kind"`    // needs: permission | idle | input | "" (anything else)
	Text    string `json:"text"`    // needs: the agent's notification; stop: its last message; prompt: what the user asked
	Silent  bool   `json:"silent"`  // needs / stop: update the list only, show nothing
	// permission
	Tool     string   `json:"tool"`     // the tool's name ("Bash", "github/create_issue"); tool_done: the tool that ran
	Summary  string   `json:"summary"`  // one line: the command, the file (line breaks and cuts marked); tool_done: the step's line
	Detail   string   `json:"detail"`   // the input, plain text (shown as a code block)
	Note     string   `json:"note"`     // the agent's description of the call
	Complete bool     `json:"complete"` // summary is the whole input: Allow may be offered on the island
	Cut      int      `json:"cut"`      // characters of the input left out of detail: Allow isn't offered at all
	Rules    []string `json:"rules"`    // what "Allow for this session" adds ("Bash(npm run:*)"); none: not offered
	Wait     int      `json:"wait"`     // seconds the question may stay open at most (0 = Orbit decides)
	PID      int      `json:"pid"`      // the agent's process (the hook's or Orbit mcp's parent): Coding mode only
	Done     int      `json:"done"`     // tool_done: of the agent's plan (its plan tool ran), the items finished…
	Total    int      `json:"total"`    // … of this many (0: not a plan tool; the progress stays)
	Branch   string   `json:"branch"`   // the git branch of the working folder (the hook reads it): the context card
	App      string   `json:"app"`      // the app the agent runs in ("T3 Code"); "" = a terminal or unknown
	// Tell: the caller hands hookAnswer.Presence to the agent at once (Orbit mcp appends it to a tool's answer), so a
	// "working" event may carry the presence note too; tool_done always may.
	Tell bool `json:"tell"`
	// Open: the app's chat to go back to ("Open in T3 Code", agentopen.go): ids only, the link is built here
	Open *AgentOpen `json:"open"`
	// Writing to a session (agenttalk.go, PROTOCOL 62)
	Talks      bool   `json:"talks"`      // start / stop: this hook can wait for the user's text
	Headless   bool   `json:"headless"`   // a program runs the agent for one task (claude -p)
	Distro     string `json:"distro"`     // the WSL distribution the agent runs in
	Run        string `json:"run"`        // the prompt whose run Orbit started this agent for
	TalkID     string `json:"talkId"`     // prompt: it is this text of the user's, handed over by the hook
	Woke       bool   `json:"woke"`       // prompt: Orbit woke the session with a late answer (agentwake.go)
	StopActive bool   `json:"stopActive"` // working: a stop that Claude Code marks as following a stop hook
	// Live: this hook hands the words of a live call to the agent at once (only synchronous context hooks)
	Live bool `json:"live"`
}

// hookAnswer is what the endpoint answers.
type hookAnswer struct {
	Session *AgentSession `json:"session,omitempty"` // nil after "end"
	Shown   string        `json:"shown"`             // island | devices | none
	Quiet   bool          `json:"quiet,omitempty"`
	Until   time.Time     `json:"until,omitzero"`
	Message *AgentMsg     `json:"message,omitempty"` // permission: the question to wait on
	// Presence: the user left this PC or came back since the session was last told (tool_done only).
	// The hook hands it to the agent as context (Claude Code: additionalContext), so an agent can save its
	// questions for one call while the user is away. Text for the agent, "" = nothing new.
	Presence string    `json:"presence,omitempty"`
	Live     *liveTake `json:"live,omitempty"`    // the user's words in the live call: acknowledged first, then told (livecall_agent.go)
	Content  bool      `json:"content,omitempty"` // the hook should send the change, output or reply (POST …/hook/content)
}

// linkAgentHook: POST /api/x/v1/agent/hook (hookEvent) → hookAnswer.
func (s *Server) linkAgentHook(w http.ResponseWriter, r *http.Request) {
	var in hookEvent
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	switch in.Event {
	case "start", "prompt", "working", "tool_done", "permission", "needs", "stop", "end":
	default:
		writeErr(w, http.StatusBadRequest, "event must be start, prompt, working, tool_done, permission, needs, stop or end")
		return
	}
	sid := platform.CleanDisplay(in.Session, 100)
	if sid == "" {
		writeErr(w, http.StatusBadRequest, "session is required")
		return
	}
	if in.Event == "permission" && platform.CleanDisplay(in.Tool, 80) == "" {
		writeErr(w, http.StatusBadRequest, "tool is required")
		return
	}
	if in.Source != "mcp" {
		in.Source = "hook"
	}
	if !s.linkRate(w, r, "hook", hookRate) {
		return
	}
	caller := s.callerOf(r) // this PC's MCP connection, or an agent machine (PROTOCOL 46)
	agent := cmpOrStr(platform.CleanDisplay(in.Agent, 60), caller.name)
	key := caller.ext + ":" + sid
	now := s.now()
	switch in.Event {
	case "needs", "working":
	case "tool_done": // that tool ran or failed: its question was answered in the terminal
		s.hookCloseAsks(key, platform.CleanDisplay(in.Tool, 80))
	default: // the agent moved on, or asks again: a question still open was answered in its terminal (one per session)
		s.hookCloseAsks(key, "")
	}
	if liveTool(in.Tool) && in.Event == "tool_done" { // the words of a call stay in the call
		in.Summary = ""
	}
	steps := s.talkEvent(key, agent, &in) // agenttalk.go; it may turn a "working" into the "stop" it is
	if in.Event == "end" {
		if !s.talkStillOpen(key) {
			s.liveSessionEnd(key, in.Source)
			s.hookForget(key)
		}
		writeJSON(w, http.StatusOK, hookAnswer{Shown: "none"})
		return
	}
	pid := s.hookAgentPID(r, in.PID)                                     // coding_agents.go
	var idle time.Duration                                               // prompt and tool_done: how long the computer in use has had no input (presence for the agent)
	told := ""                                                           // … and what the session is told now, "" = nothing new
	tells := in.Event == "tool_done" || in.Event == "working" && in.Tell // the answer reaches the agent at once
	if tells {                                                           // (a synchronous PostToolUse, or Orbit mcp's answer)
		if idle = s.userIdle(); idle >= agentAwayAfter { // maybe at another of their computers: that isn't away
			if a, _ := s.lastUsedWithin(r.Context(), hookPresenceFor); a != nil && !a.Here {
				idle = time.Duration(a.IdleSec) * time.Second
			}
		}
	}
	sess, prev := s.hookTouch(key, agent, projectName(in.Project), in.Source, now, func(ss *AgentSession) {
		if b := platform.CleanDisplay(in.Branch, 80); b != "" {
			ss.Branch = b
		}
		if a := platform.CleanDisplay(in.App, 40); a != "" {
			ss.App = a
		}
		if o := agentOpenOf(in.Open, agent); o != nil {
			ss.open = o
		}
		if pid > 0 {
			ss.PID = pid
		}
		if in.PID > 0 && caller.ext == linkID && onThisPC(r) {
			ss.sentPID, ss.steady = in.PID, ss.sentPID == in.PID
		}
		switch in.Event {
		case "start":
			if in.Kind == "compact" && ss.State == "working" { // it compacts its conversation in the middle of a turn
				break
			}
			ss.State, ss.Detail, ss.Progress = "idle", "", nil
			if len(ss.Steps) == 0 {
				ss.Steps = steps
			}
		case "prompt", "working", "tool_done":
			ss.State, ss.Detail = "working", ""
			if tells && !s.cfg.Get().Agents.PresencePushOff { // once per change; the first news worth telling is "away"
				if st := map[bool]string{true: "away", false: "desk"}[idle >= agentAwayAfter]; st != ss.told && (ss.told != "" || st == "away") {
					ss.told, told = st, st
				}
			}
			switch in.Event {
			case "prompt": // a new task: the last one's plan is done with
				ss.addStep(AgentStep{At: now, Kind: "prompt", Text: platform.CleanDisplay(in.Text, hookStepText)})
				ss.Progress = nil
			case "tool_done":
				ss.addStep(AgentStep{At: now, Kind: "tool", Tool: platform.CleanDisplay(cmpOrStr(in.Tool, "a tool"), 80), Text: platform.CleanDisplay(in.Summary, hookStepText)})
				if p := planOf(in.Done, in.Total); p != nil {
					ss.Progress = p
				}
			}
		case "permission":
			ss.State, ss.Detail, ss.asked = "needs", platform.CleanDisplay(in.Tool+": "+in.Summary, 100), now
		case "needs":
			ss.State, ss.Detail = "needs", platform.CleanDisplay(in.Text, 100)
		case "stop":
			ss.State, ss.Detail = "done", firstLine(in.Text, 100)
		}
		ss.resting = ss.State == "idle" || ss.State == "done" || in.Event == "needs" && in.Kind == "idle"
	})
	out := hookAnswer{Content: caller.ext == linkID && in.Source == "hook" && s.cfg.Get().Agents.Content, Session: &sess, Shown: "none", Presence: hookPresenceNote(told, s.opt.Now().Add(-idle))}
	// muted by the name the session started with too: a session can't get around muting by changing its name
	hushed, _, until := s.agentHush(sess.Agent, caller.name, s.opt.Now())
	if !hushed && agent != sess.Agent {
		hushed, _, until = s.agentHush(agent, caller.name, s.opt.Now())
	}
	out.Quiet, out.Until = hushed, until.UTC()
	finishedOnly := s.cfg.Get().Agents.FinishedOnly
	switch {
	case in.Event == "permission": // finished only: kept in the inbox like a muted agent's, and the agent asks in its own app at once
		m, err := s.hookAsk(r.Context(), key, sess, in, hushed || finishedOnly, until)
		if err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		out.Message = &m
		if !m.Quiet {
			out.Shown = map[bool]string{true: "devices", false: "island"}[m.Expires.Sub(m.Created) > hookWaitHere]
		}
	case in.Silent || hushed || finishedOnly && in.Event == "needs":
	case in.Event == "needs" && (in.Kind == "idle" || in.Kind == "permission" && now.Sub(prev.asked) < hookAskedFor):
		// idle: Claude finished a while ago and the "finished" status already went out; permission: Orbit asked already
	case in.Event == "needs":
		out.Shown = s.hookStatus(r.Context(), sess, "Needs you", cmpOrStr(sess.Detail, "Waiting for your answer"), "warn")
	case in.Event == "stop" && prev.State == "done" && now.Sub(prev.Updated) < hookStopTwice && sess.Detail == prev.Detail &&
		!strings.HasPrefix(sess.Detail, "Stopped"):
		// the same finish told twice (Codex's notify program and its Stop hook): shown once; an error or abort always shows
	case in.Event == "stop":
		out.Shown = s.hookStatus(r.Context(), sess, "Finished", sess.Detail, "live")
	}
	if take := s.liveHook(key, in.Source, in.Live && in.Source == "hook" && caller.ext == linkID && onThisPC(r) && r.Context().Err() == nil); take != nil {
		out.Live = take // last of all: the lease runs from here
	}
	writeJSON(w, http.StatusOK, out)
}

// hookPresenceNote is what an agent is told when the user leaves this PC (since: their last input) or comes back.
func hookPresenceNote(told string, since time.Time) string {
	switch told {
	case "away":
		return "Orbithread: the user stepped away from their PC at " + since.Format("15:04") + " (no keyboard or mouse input since). " +
			"Questions now reach their phone. Group anything that can wait into one question, keep going on work that " +
			"doesn't need them, and choose safe defaults where you can. Orbithread will say when they're back."
	case "desk":
		return "Orbithread: the user is back at their PC. Questions show on its screen again."
	}
	return ""
}

// hookAllowedOnce: the user allowed tool once already in session key.
func (s *Server) hookAllowedOnce(key, tool string) bool {
	l := &s.amsg.live
	l.mu.Lock()
	defer l.mu.Unlock()
	ss := l.sessions[key]
	return ss != nil && ss.once[tool]
}

// projectName is the last element of a folder path, Windows or POSIX ("" for none).
func projectName(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), `\`, "/"), "/")
	if p == "" {
		return ""
	}
	return platform.CleanDisplay(path.Base(p), 60)
}

// firstLine: the first line of text that says something, without Markdown's heading, list and emphasis marks, cut to n.
func firstLine(text string, n int) string {
	for l := range strings.SplitSeq(text, "\n") {
		l = strings.TrimLeft(strings.TrimSpace(l), "#> ")
		for _, mark := range []string{"- ", "* ", "+ "} {
			l = strings.TrimPrefix(l, mark)
		}
		l = strings.NewReplacer("**", "", "__", "", "`", "").Replace(l)
		if l = platform.CleanDisplay(l, n); l != "" {
			return l
		}
	}
	return ""
}

// hookTouch creates or updates a session and publishes the list; it returns the session after and before.
func (s *Server) hookTouch(key, agent, project, source string, now time.Time, f func(*AgentSession)) (AgentSession, AgentSession) {
	l := &s.amsg.live
	l.mu.Lock()
	if l.sessions == nil {
		l.sessions = map[string]*AgentSession{}
	}
	s.hookPruneLocked(now)
	ss := l.sessions[key]
	if ss == nil {
		ss = &AgentSession{ID: key, Started: now, Source: source}
		l.sessions[key] = ss
	}
	prev := *ss
	if ss.Agent == "" { // a session keeps the name it started with (muting goes by it)
		ss.Agent = agent
	}
	ss.Updated = now
	if project != "" {
		ss.Project = project
	}
	if source == "hook" {
		ss.Source = "hook"
	}
	f(ss)
	if ss.State != prev.State || ss.Since.IsZero() {
		ss.Since = now
	}
	out := *ss
	for len(l.sessions) > hookMaxSessions { // the oldest finished or idle one goes; only then the oldest at work
		var oldest *AgentSession
		rest := func(x *AgentSession) bool { return x.State == "done" || x.State == "idle" }
		for _, x := range l.sessions {
			if x.ID != key && (oldest == nil || rest(x) && !rest(oldest) || rest(x) == rest(oldest) && x.Updated.Before(oldest.Updated)) {
				oldest = x
			}
		}
		delete(l.sessions, oldest.ID)
	}
	list := s.hookListLocked()
	l.mu.Unlock()
	s.publishSessions(list)
	return out, prev
}

// hookPruneLocked drops sessions that finished a while ago or went silent; s.amsg.live.mu is held.
func (s *Server) hookPruneLocked(now time.Time) {
	for k, x := range s.amsg.live.sessions {
		age := now.Sub(x.Updated)
		if x.alive.After(x.Updated) {
			age = now.Sub(x.alive)
		}
		if age > hookStaleAfter || (x.State == "done" || x.State == "idle") && age > hookDoneFor {
			delete(s.amsg.live.sessions, k)
		}
	}
}

// hookListLocked is the list as shown: needs first, then working, then the rest; newest first within. A session
// seen only through MCP is left out when a hook session of the same agent and folder is there (the same work).
func (s *Server) hookListLocked() []AgentSession {
	out := make([]AgentSession, 0, len(s.amsg.live.sessions))
	for _, x := range s.amsg.live.sessions {
		out = append(out, *x)
	}
	out = slices.DeleteFunc(out, func(x AgentSession) bool {
		return x.Source == "mcp" && slices.ContainsFunc(out, func(y AgentSession) bool {
			return y.Source == "hook" && strings.EqualFold(y.Agent, x.Agent) && y.Project == x.Project
		})
	})
	rank := map[string]int{"needs": 0, "working": 1, "idle": 2, "done": 3}
	slices.SortFunc(out, func(a, b AgentSession) int {
		if d := rank[a.State] - rank[b.State]; d != 0 {
			return d
		}
		return b.Updated.Compare(a.Updated)
	})
	return out
}

func (s *Server) hookForget(key string) {
	l := &s.amsg.live
	l.mu.Lock()
	_, had := l.sessions[key]
	delete(l.sessions, key)
	list := s.hookListLocked()
	l.mu.Unlock()
	if had {
		s.publishSessions(list)
	}
}

// hookAnswered moves a session on once its permission question has an answer (any device). Other questions with a
// session (an agent's own, through MCP) don't: that agent says itself when it works again.
func (s *Server) hookAnswered(m AgentMsg) {
	if m.Session == "" || m.Tool == "" || m.Answer == PermTerminal {
		return
	}
	l := &s.amsg.live
	l.mu.Lock()
	ss := l.sessions[m.Session]
	if ss != nil && m.Answer == PermAllow && ss.State != "needs" { // remembered even when the session moved on
		if ss.once == nil {
			ss.once = map[string]bool{}
		}
		ss.once[m.Tool] = true
	}
	if ss == nil || ss.State != "needs" {
		l.mu.Unlock()
		return
	}
	now := s.now()
	ss.State, ss.Detail, ss.Updated, ss.Since = "working", "", now, now
	if m.Answer == PermAllow { // asked again for the same tool, "Allow for this session" leads (hookAsk)
		if ss.once == nil {
			ss.once = map[string]bool{}
		}
		ss.once[m.Tool] = true
	}
	list := s.hookListLocked()
	l.mu.Unlock()
	s.publishSessions(list)
}

func (s *Server) agentSessionsGet(w http.ResponseWriter, r *http.Request) {
	l := &s.amsg.live
	l.mu.Lock()
	s.hookPruneLocked(s.now())
	list := s.hookListLocked()
	l.mu.Unlock()
	if p := peerOf(r); p == nil || !p.Local { // the steps (prompts, commands) come with one session (talkGet), as in publishSessions
		list = slices.Clone(list)
		for i := range list {
			list[i].Steps = nil
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list, "ended": s.talkEnded()})
}

// agentSessionDelete: DELETE /api/agent/sessions/{id} — take one off the list (it comes back with its next event).
func (s *Server) agentSessionDelete(w http.ResponseWriter, r *http.Request) {
	s.talkForget(r.PathValue("id"))
	s.hookForget(r.PathValue("id"))
	ok(w)
}

// hookPresence is presence (≤ 10 s while idle: the phone is asked), cached for a few events.
func (s *Server) hookPresence(ctx context.Context) Presence {
	l := &s.amsg.live
	l.mu.Lock()
	if !l.presAt.IsZero() && s.now().Sub(l.presAt) < hookPresenceFor && s.userIdle() >= presenceTyping {
		p := l.pres
		l.mu.Unlock()
		return p
	}
	l.mu.Unlock()
	p := s.presence(ctx)
	l.mu.Lock()
	l.pres, l.presAt = p, s.now()
	l.mu.Unlock()
	return p
}

// hookStatus shows a session's news: an island card when the user is at this PC, else an alert on the phones and on
// the computer in use (a toast there; here only when this one is it, computers.go). It returns where it went.
func (s *Server) hookStatus(ctx context.Context, ss AgentSession, verb, text, accent string) string {
	title := ss.Agent
	if ss.Project != "" {
		title += " · " + ss.Project
	}
	line := verb
	if text != "" {
		line += ": " + text
	}
	pres := s.hookPresence(ctx)
	if pres.AtThisPC() {
		card := platform.IslandCard{ID: "agent-session:" + ss.ID, Kind: "info", Icon: "sparkles", Title: title, Text: line,
			Accent: accent, Until: time.Now().Add(hookStatusTTL)}
		var on func(string)
		if o := ss.open; o != nil { // back to the agent's chat (agentopen.go)
			card.Buttons = []platform.IslandButton{{ID: "app", Label: o.Label, Primary: true}}
			on = func(b string) {
				if b != "app" {
					return
				}
				if _, err := s.openAgentApp(o); err != nil {
					logf("agents: open from the island: %v", err)
				}
			}
		}
		s.ShowCard(card, on)
		return "island"
	}
	route := s.routeFor(pres.ActiveComputer, pres.unsure)
	show := func() {
		if !s.dndOn() {
			s.notify(platform.Note{Device: ss.Agent, Title: title, Text: line, Args: platform.ToastPrefix + "agent:" + agentInbox,
				Buttons: openRefButtons(ss.open)})
		}
	}
	if route.here {
		show()
	}
	s.sendToComputer(s.newMsg(model.MsgAlert, model.MsgToAll, model.AlertBody{Title: agentAlertTitle(ss.Agent, title), Text: line,
		DeviceID: s.cfg.ID(), Kind: model.AlertApp, App: ss.Agent, Open: ss.open}), route, nil, show)
	return "devices"
}

// hookAsk turns a permission request into a question: Allow once / Deny (/ Allow for this session) / Ask in
// terminal. At this PC it stays here (island card, toast) for hookWaitHere; away it also goes to every device
// for hookWaitAway. Hushed, it is kept in the inbox only and the hook gives up at once. Allow applies to the whole
// input, so: an input the one line doesn't show whole (several lines, cut) is Review (Allow only on the page that
// shows all of it, never on the island), and one too long to show at all can't be allowed from Orbit. At most
// hookMaxAsks questions are open: more answer 409 and the agent asks in its terminal.
// showHidden makes the characters of a permission's full input that change how it reads without being seen visible
// as \uXXXX codes: bidi controls (U+202E turns the rest of a line around), zero-width and other format characters,
// variation selectors, fillers that show as blank, and control characters other than a line break or a tab.
// hidden reports whether there were any. The one-line summary is cleaned by platform.CleanDisplay.
func showHidden(s string) (out string, hidden bool) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Bidi_Control, r),
			unicode.Is(unicode.Variation_Selector, r), r == 0x115F, r == 0x1160, r == 0x3164, r == 0xFFA0, r == 0x2800:
			hidden = true
			if r > 0xFFFF {
				fmt.Fprintf(&b, "\\U%08X", r)
			} else {
				fmt.Fprintf(&b, "\\u%04X", r)
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String(), hidden
}

func (s *Server) hookAsk(ctx context.Context, key string, ss AgentSession, in hookEvent, hushed bool, until time.Time) (AgentMsg, error) {
	tool := platform.CleanDisplay(in.Tool, 80)
	summary := platform.CleanDisplay(in.Summary, 140)
	title := "Allow " + tool + "?"
	if summary != "" {
		title = "Allow " + tool + ": " + summary + "?"
	}
	short := utf8.RuneCountInString(title) <= agentTitleMax // the island card shows the title: it must fit whole
	if !short {
		title = "Allow " + tool + "?"
	}
	detail := strings.TrimRight(strings.ToValidUTF8(in.Detail, ""), "\n ")
	cut := max(in.Cut, 0)
	if len(detail) > hookMaxDetail {
		cut += utf8.RuneCountInString(detail[hookMaxDetail:])
		detail = strings.ToValidUTF8(detail[:hookMaxDetail], "")
	}
	detail, hidden := showHidden(detail)
	review := !in.Complete || cut > 0 || !short
	var rules []string
	for _, r := range in.Rules {
		if r = platform.CleanDisplay(r, 200); r != "" && len(rules) < 10 {
			rules = append(rules, r)
		}
	}
	var body strings.Builder
	where := mdEscape(ss.Agent)
	if ss.Project != "" {
		where += " in " + mdEscape(ss.Project)
	}
	body.WriteString(where + " wants to use **" + mdEscape(tool) + "**")
	if n := platform.CleanDisplay(in.Note, 200); n != "" {
		body.WriteString(": " + mdEscape(n))
	}
	body.WriteString(".")
	if detail != "" {
		body.WriteString("\n\n" + mdFence(detail))
	}
	opts := []string{PermAllow, PermDeny}
	switch {
	case hidden:
		body.WriteString("\n\n**It has hidden characters, shown above as \\u codes.** They can make it read differently from what " +
			"runs. Allow isn't offered here: answer in the terminal.")
		opts = []string{PermDeny}
	case cut > 0:
		body.WriteString(fmt.Sprintf("\n\n**Cut: %d more characters aren't shown.** Allow isn't offered here: answer in the terminal to see all of it.", cut))
		opts = []string{PermDeny}
	case review:
		body.WriteString("\n\nAllow applies to all of the above, not just the line on the island: read it before you allow it.")
	}
	repeat := false
	if cut == 0 && len(rules) > 0 {
		if repeat = s.hookAllowedOnce(key, tool); repeat && !hidden { // the same tool again: offer the session first; never answered for them
			opts = append([]string{PermSession}, opts...)
		} else {
			opts = append(opts, PermSession)
		}
		body.WriteString("\n\n**Allow for this session** also allows these until the session ends:\n\n" + mdFence(strings.Join(rules, "\n")))
	}
	opts = append(opts, PermTerminal)
	body.WriteString("\n\nNo answer here: the agent asks in its terminal as usual.")

	s.amsg.mu.Lock()
	open, mine, ext := 0, 0, hookExt(key)
	for _, m := range s.agentLocked().list {
		if m.Tool != "" && m.State == "open" && !m.Quiet {
			open++
			if m.Ext == ext {
				mine++
			}
		}
	}
	s.amsg.mu.Unlock()
	if (open >= hookMaxAsks || ext != linkID && mine >= raMaxAsks) && !hushed { // an agent machine can't crowd out this PC's agents
		return AgentMsg{}, fmt.Errorf("%d permission requests are already waiting in Orbithread: this one is asked in the terminal", max(open, mine))
	}
	away, wait := false, hookWaitHere
	if !hushed {
		away = !s.hookPresence(ctx).AtThisPC() // at another computer: it reaches that one (agentAnnounce)
	}
	if away {
		wait = hookWaitAway
	}
	if in.Wait > 0 {
		wait = min(wait, max(time.Duration(in.Wait)*time.Second, hookWaitMin))
	}
	now := s.now()
	m := &AgentMsg{ID: config.RandomHex(8), Kind: "question", Agent: ss.Agent, Title: cleanText(title, 4*agentTitleMax),
		Body: body.String(), Level: "warn", Options: opts, State: "open", Created: now, Expires: now.Add(wait),
		Device: s.hookDevice(key), Ext: hookExt(key), Session: key, Tool: tool, Review: review, Quiet: hushed, Until: until.UTC(), Repeat: repeat,
		Project: ss.Project, Branch: ss.Branch, App: ss.App, Open: ss.open, Summary: platform.CleanDisplay(in.Note, 140), Command: summary,
		Fallback:  hookFallback(away),
		AllowText: true,           // a typed answer is a Deny that tells the agent what to do instead (permissionDecision)
		unsaved:   liveTool(tool)} // its input is a line of the live call
	m.Title, m.Body = splitTitle(m.Title, m.Body)
	s.amsg.mu.Lock()
	a := s.agentLocked()
	a.list = agentTrim(append(a.list, m))
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	if !hushed {
		s.hookWatchAsk(out.ID)
	}
	s.agentAnnounce(&out, away)
	s.liveNudge()
	return out, nil
}

// askPoll is a permission question's hook as Orbit sees it: its long polls (GET /api/x/v1/agent/messages/{id}).
type askPoll struct {
	inflight int       // polls waiting now
	last     time.Time // the last one ended (or the question was asked)
}

// hookPollGone: a permission question whose hook hasn't polled for this long (and isn't polling) has no hook any
// more (it was stopped, timed out or killed): Orbit closes it, so an Allow can't land where nobody listens.
var hookPollGone = 10 * time.Second

// hookWatchAsk starts watching a new permission question's hook.
func (s *Server) hookWatchAsk(id string) {
	l := &s.amsg.live
	l.mu.Lock()
	if l.polls == nil {
		l.polls = map[string]*askPoll{}
	}
	l.polls[id] = &askPoll{last: time.Now()}
	l.mu.Unlock()
	time.AfterFunc(hookPollGone, func() { s.hookPollCheck(id) })
}

// hookPollStart / hookPollEnd: a long poll on a watched question began / ended. False: not watched.
func (s *Server) hookPollStart(id string) bool {
	l := &s.amsg.live
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.polls[id]
	if p == nil {
		return false
	}
	p.inflight++
	return true
}

func (s *Server) hookPollEnd(id string) {
	l := &s.amsg.live
	l.mu.Lock()
	if p := l.polls[id]; p != nil {
		p.inflight--
		p.last = time.Now()
	}
	l.mu.Unlock()
	time.AfterFunc(hookPollGone, func() { s.hookPollCheck(id) })
}

// hookPollCheck closes the question when its hook stopped polling; it forgets questions that are no longer open.
func (s *Server) hookPollCheck(id string) {
	s.amsg.mu.Lock()
	m := s.agentFind(id)
	open := m != nil && m.State == "open"
	s.amsg.mu.Unlock()
	l := &s.amsg.live
	l.mu.Lock()
	p := l.polls[id]
	gone := p != nil && p.inflight == 0 && time.Since(p.last) >= hookPollGone
	if p != nil && (!open || gone) {
		delete(l.polls, id)
	}
	l.mu.Unlock()
	if open && gone {
		s.agentClose(id, "") // the agent asks in its terminal (or did): shown as such, no answer taken
	}
}

// hookCloseAsks closes the session's open permission questions (it went on without them); tool "" = any tool.
func (s *Server) hookCloseAsks(key, tool string) {
	s.amsg.mu.Lock()
	var ids []string
	for _, m := range s.agentLocked().list {
		if m.Session == key && m.Tool != "" && m.State == "open" && (tool == "" || m.Tool == tool) {
			ids = append(ids, m.ID)
		}
	}
	s.amsg.mu.Unlock()
	for _, id := range ids {
		s.agentClose(id, "")
	}
}

// agentClose ends an open question nobody answered (its agent stopped waiting): expired, card gone, phones quiet.
// ext "" = any owner. False when there is no such open question of ext.
func (s *Server) agentClose(id, ext string) (AgentMsg, bool) {
	s.amsg.mu.Lock()
	s.agentLocked()
	m := s.agentFind(id)
	if m == nil || ext != "" && m.Ext != ext {
		s.amsg.mu.Unlock()
		return AgentMsg{}, false
	}
	if m.State != "open" {
		out := *m
		s.amsg.mu.Unlock()
		return out, true
	}
	m.State = "expired"
	if now := s.now(); m.Expires.After(now) {
		m.Expires = now
	}
	s.agentWakeLocked(id)
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	s.closeCard(id)
	s.agentStopRing(&out)
	s.events.PublishPerm("agentmsg", auth.PermNotify, out)
	s.liveNudge()
	return out, true
}

// linkAgentClose: POST /api/x/v1/agent/messages/{id}/close → the message (an open question is expired). Only one
// Orbit's MCP connection posted (404 otherwise, as for GET).
func (s *Server) linkAgentClose(w http.ResponseWriter, r *http.Request) {
	m, found := s.agentClose(r.PathValue("id"), s.callerOf(r).ext)
	if !found {
		writeErr(w, http.StatusNotFound, "no such message")
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// mdEscape makes text plain in Markdown (no links, emphasis or code from someone else's text).
func mdEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\`*_{}[]()<>#+-.!|~=", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// mdFence puts text in a code block whose fence is longer than any run of backticks in it, so nothing ends it early.
func mdFence(s string) string {
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	f := strings.Repeat("`", max(3, longest+1))
	return f + "\n" + s + "\n" + f
}

// agentPermCard shows a permission request on the island: the tool and its summary, with Allow, Deny and Terminal
// (the agent asks in its terminal at once). card is agentCard's start (id, icon, until).
func (s *Server) agentPermCard(m *AgentMsg, card platform.IslandCard) {
	card.Kind, card.Accent, card.Sticky = "alert", "warn", true
	card.Title = m.Agent + " · permission"
	if w := msgWhere(m); w != "" { // the context card: folder · branch (the command is the text)
		card.Title = m.Agent + " · " + w
	}
	card.Text = strings.TrimSuffix(strings.TrimPrefix(m.Title, "Allow "), "?")
	card.Until = time.Now().Add(m.Expires.Sub(s.now()))
	card.Ends = card.Until
	card.Buttons = nil
	buttons := []struct{ answer, label string }{{PermAllow, "Allow"}, {PermDeny, "Deny"}, {PermTerminal, "Terminal"}}
	lead := PermAllow
	if m.Repeat && !m.Review && slices.Contains(m.Options, PermSession) { // allowed once already: the session leads, Deny a tap away
		buttons = []struct{ answer, label string }{{PermSession, "Allow for session"}, {PermAllow, "Once"}, {PermDeny, "Deny"}}
		lead = PermSession
	}
	for _, b := range buttons {
		if b.answer == PermAllow && m.Review { // not all of it is on the card: Allow only on the page that shows it
			card.Buttons = append(card.Buttons, platform.IslandButton{ID: "open", Label: "Review", Primary: true})
			continue
		}
		if i := slices.Index(m.Options, b.answer); i >= 0 {
			card.Buttons = append(card.Buttons, platform.IslandButton{ID: "a" + strconv.Itoa(i), Label: b.label, Primary: b.answer == lead})
		}
	}
	id, opts := m.ID, slices.Clone(m.Options)
	s.ShowCard(card, func(b string) {
		switch b {
		case "": // dismissed (×): the agent asks in its terminal
			_, _ = s.agentSetAnswer(id, PermTerminal, s.cfg.Get().Name)
			return
		case "open":
			s.agentOpen(id)
			return
		}
		if i, err := strconv.Atoi(strings.TrimPrefix(b, "a")); err == nil && i >= 0 && i < len(opts) {
			_, _ = s.agentSetAnswer(id, opts[i], s.cfg.Get().Name)
		}
	})
}

// hookFallbackText is a permission question's safe default while the user is away: nobody answered in time, so the
// hook denies it with this and the agent carries on without it. At the PC there is none: the agent asks in its
// terminal, where the user is.
const hookFallbackText = "don't run it; carry on with what doesn't need it, and leave it for the user to decide"

func hookFallback(away bool) string {
	if away {
		return hookFallbackText
	}
	return ""
}
