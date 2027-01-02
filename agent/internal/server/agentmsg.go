// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/vault"
)

// Agent messages (docs/NOTES.md 6): what AI agents ask of and tell the user, beyond a notification.
//   - alert: a full-page message on this PC (the dashboard opens over everything) and a notification everywhere.
//   - question: the same, with answer buttons and/or a text box; the agent waits for the answer from any device.
//   - report: a completion report (Markdown), also saved as a note in Agents/Reports/ so it reaches every PC.
// The Agent inbox (dashboard, paired devices) lists them all to reopen. Kept in <DataDir>/agent-messages.json.
// In the user's quiet hours, during a pause and for a muted agent a message goes to the inbox only (agentquiet.go).

const (
	agentMaxKept     = 300
	agentKeep        = 30 * 24 * time.Hour // then a message deletes itself; an open question never does
	agentMaxBody     = 64 << 10            // reports
	agentMaxText     = 4 << 10             // alerts and questions
	agentMaxOptions  = 6
	agentDefaultWait = 10 * time.Minute
	agentMaxWait     = 24 * time.Hour
	agentPollMax     = 25 * time.Second // a long poll answers within the server's 30 s write timeout
	agentAwayAfter   = 2 * time.Minute  // the user counts as away from this PC after this long without input
	agentRecallEvery = 2 * time.Minute  // alarm mode: an unanswered call may ring again this often (agentcalls.go)
)

// AgentMsg is one message from an agent.
type AgentMsg struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // alert | question | report
	Agent      string    `json:"agent"`
	Title      string    `json:"title"`
	Body       string    `json:"body,omitempty"`  // Markdown
	Level      string    `json:"level,omitempty"` // info | success | warn | error
	Options    []string  `json:"options,omitempty"`
	AllowText  bool      `json:"allowText,omitempty"`
	Urgent     bool      `json:"urgent,omitempty"`     // a call is on: the phones ring until it's answered or dismissed
	Call       string    `json:"call,omitempty"`       // "" | call | priority (an escalated question)
	CallReason string    `json:"callReason,omitempty"` // why the agent called
	CalledAt   time.Time `json:"calledAt,omitzero"`    // the first call
	RangAt     time.Time `json:"rangAt,omitzero"`      // the latest ring
	Rings      int       `json:"rings,omitempty"`      // how many times it rang (a phone rings again for a higher count)
	Alarm      bool      `json:"alarm,omitempty"`      // bypass on and a priority call: an alarm (through Silent / DND / Focus)
	News       bool      `json:"news,omitempty"`       // a call with news, nothing to answer but OK: a normal call (agentcalls.go)
	Ext        string    `json:"ext,omitempty"`        // "orbit-mcp": posted by Orbit's MCP server (only then may an agent read or escalate it)
	State      string    `json:"state"`                // open | answered | dismissed | expired (questions); done (others)
	Answer     string    `json:"answer,omitempty"`
	AnsweredBy string    `json:"answeredBy,omitempty"`
	AnsweredAt time.Time `json:"answeredAt,omitzero"`
	Expires    time.Time `json:"expires,omitzero"`
	Note       string    `json:"note,omitempty"` // reports: the vault note
	Device     string    `json:"device"`         // the PC the agent runs on
	Created    time.Time `json:"created"`
	Read       bool      `json:"read"`
	Quiet      bool      `json:"quiet,omitempty"`    // it came in quiet time or from a muted agent: inbox only, shown nowhere
	Until      time.Time `json:"until,omitzero"`     // quiet: when that quiet time ends (none for a muted agent)
	Reason     string    `json:"reason,omitempty"`   // quiet: why (quiet, paused, gaming, game), so the agent hears the true reason
	Off        bool      `json:"off,omitempty"`      // quiet because Orbit is off until turned on (PROTOCOL 48.2)
	QuietCall  time.Time `json:"quietCall,omitzero"` // a call the quiet time refused
	Session    string    `json:"session,omitempty"`  // the agent session it came from, as AgentSession.ID (agenthook.go; MCP: PROTOCOL 42.4)
	Tool       string    `json:"tool,omitempty"`     // a permission request: the tool it asks for (only these have one)
	Review     bool      `json:"review,omitempty"`   // … whose input the title doesn't show whole: Allow only after reading the body
	Queued     bool      `json:"queued,omitempty"`   // a call waiting for another agent's call to end before it rings (agentbatch.go)
	Repeat     bool      `json:"repeat,omitempty"`   // a permission request for a tool allowed once already this session: "Allow for this session" is first
	// The context card (the call screen, the island): where the agent works and what it wants to run. Project is the
	// folder's name only, never its path; Branch its git branch; App where the agent runs ("T3 Code"); Summary one
	// line of what it is about; Command the command or file it asks for.
	Project string `json:"project,omitempty"`
	Branch  string `json:"branch,omitempty"`
	App     string `json:"app,omitempty"`
	Summary string `json:"summary,omitempty"`
	Command string `json:"command,omitempty"`
	// Fallback: what the agent does if nobody answers before the question expires (shown on the call). On expiry
	// get_answer tells it to go ahead with it; a permission question's hook denies with it.
	Fallback string `json:"fallback,omitempty"`
	// Open: the app's chat to go back to ("Open in T3 Code", agentopen.go): ids only, the link is built here
	Open *AgentOpen `json:"open,omitempty"`
	// Live: this question is the opening of a live call with this id (livecall.go). Neither it nor its answer is ever
	// written to disk; the answer is the user's first line.
	Live string `json:"live,omitempty"`
	// A form (agentform.go, PROTOCOL 67): its questions, and once answered one answer per question ("" = not
	// answered: the answer came from an app without forms). Details is the agent's own text; Body, Options and
	// AllowText are the first question's, for apps without forms.
	Questions []AgentQuestion `json:"questions,omitempty"`
	Answers   []string        `json:"answers,omitempty"`
	Details   string          `json:"details,omitempty"`
	pid       int             // questions from this PC's Orbit mcp: the agent's process (its parent), to wake it (agentwake.go)
	delivered bool            // the agent read the answer (get_answer, or a wake)
	askedCall bool            // a call was asked for (the escalation ladder: urgent), even if it didn't ring
	topic     string          // a live call's topic: what its card says instead of the opening
	unsaved   bool            // never written to disk (a permission request whose input is a line of a live call)
}

type agentMsgs struct {
	mu     sync.Mutex
	loaded bool
	list   []*AgentMsg // oldest first
	wake   map[string]chan struct{}
	// the calls' budget (agentcalls.go): the rings that count, the last day, all agents together; the last news call
	calls      []time.Time
	news       time.Time
	callsDirty bool // … changed since they were saved
	// this quiet time (agentquiet.go): the messages it hushed, and the one timer for its end
	hushed    []string
	quietStop func() bool
	morning   morningState // the Morning card after the quiet hours (agentmorning.go)
	live      agentLive    // agent sessions seen through hooks and MCP (agenthook.go)
}

func (s *Server) agentPath() string {
	if s.opt.FilesDir != "" {
		return filepath.Join(filepath.Dir(s.opt.FilesDir), "agent-messages.json")
	}
	return filepath.Join(platform.DataDir(), "agent-messages.json")
}

// agentLocked loads the list once and expires questions past their time; s.amsg.mu is held.
func (s *Server) agentLocked() *agentMsgs {
	a := &s.amsg
	if !a.loaded {
		a.loaded = true
		if b, err := os.ReadFile(s.agentPath()); err == nil {
			_ = json.Unmarshal(b, &a.list)
		}
		a.wake = map[string]chan struct{}{}
		s.agentCallsLoadLocked()
		if slices.ContainsFunc(a.list, func(m *AgentMsg) bool { return m.Queued && m.State == "open" }) {
			s.callsWaiting.Store(true)
			go s.agentRingNext() // calls left waiting when Orbit stopped (agentbatch.go)
		}
	}
	now := s.now()
	for _, m := range a.list {
		if m.Kind == "question" && m.State == "open" && !m.Expires.IsZero() && now.After(m.Expires) {
			m.State = "expired"
			s.agentWakeLocked(m.ID)
			go s.agentStopRing(m)
			go s.askClosed(m.ID)
		}
	}
	if n := len(a.list); n > 0 {
		a.list = slices.DeleteFunc(a.list, func(m *AgentMsg) bool {
			return m.State != "open" && now.Sub(m.Created) > agentKeep && now.Sub(m.AnsweredAt) > agentKeep
		})
		if len(a.list) != n {
			s.agentSaveLocked()
		}
	}
	return a
}

func (s *Server) agentSaveLocked() {
	keep := s.amsg.list
	if slices.ContainsFunc(keep, func(m *AgentMsg) bool { return m.Live != "" || m.unsaved }) { // in memory only
		keep = slices.DeleteFunc(slices.Clone(keep), func(m *AgentMsg) bool { return m.Live != "" || m.unsaved })
	}
	b, _ := json.Marshal(keep)
	if err := config.WriteAtomic(s.agentPath(), b); err != nil {
		logf("agents: can't save messages: %v", err)
	}
	s.agentCallsSaveLocked()
}

// agentStopRing ends a call on the phones once its question is answered, dismissed or expired.
func (s *Server) agentStopRing(m *AgentMsg) {
	if m == nil || m.Call == "" || s.opt.Demo {
		return
	}
	if !m.Queued { // a waiting call never rang
		for _, d := range s.phones() {
			s.send(s.newMsg(model.MsgAgentCallEnd, d.ID, map[string]string{"id": m.ID, "state": m.State, "pc": s.cfg.ID()}))
		}
	}
	if m.State != "open" && s.callsWaiting.Load() { // the call is over: the next agent's call, if one waits
		s.agentRingNext()
	}
}

func (s *Server) agentWakeLocked(id string) {
	if ch := s.amsg.wake[id]; ch != nil {
		close(ch)
		delete(s.amsg.wake, id)
	}
}

func (s *Server) agentFind(id string) *AgentMsg {
	for _, m := range s.amsg.list {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// agentStillOpen: question id waits for an answer.
func (s *Server) agentStillOpen(id string) bool {
	s.amsg.mu.Lock()
	defer s.amsg.mu.Unlock()
	m := s.agentFind(id)
	return m != nil && m.State == "open"
}

func cleanText(s string, n int) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "")
	if len(s) > n {
		s = s[:n]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "…"
	}
	return s
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/x/v1/agent/messages", s.linkAuth(s.linkAgentPost)) // Orbit's MCP server (agentlink.go)
		s.mux.Handle("GET /api/x/v1/agent/messages/{id}", s.linkAuth(s.linkAgentGet))
		s.mux.Handle("POST /api/x/v1/agent/messages/{id}/call", s.linkAuth(s.linkAgentCall))
		s.mux.Handle("GET /api/x/v1/agent/wake", s.linkAuth(s.linkAgentWake)) // agentwake.go
		s.mux.Handle("GET /api/agent/settings", s.localOnly(s.agentGetSettings))
		s.mux.Handle("PUT /api/agent/settings", s.localOnly(s.agentPutSettings))
		s.mux.Handle("GET /api/agent/messages", s.dev(auth.PermNotify, s.agentList))
		s.mux.Handle("POST /api/agent/messages/{id}/answer", s.dev(auth.PermNotify, s.agentAnswer))
		s.mux.Handle("POST /api/agent/messages/{id}/dismiss", s.dev(auth.PermNotify, s.agentDismiss))
		s.mux.Handle("POST /api/agent/messages/read", s.dev(auth.PermNotify, s.agentRead))
		s.mux.Handle("DELETE /api/agent/messages", s.dev(auth.PermNotify, s.agentDeleteAll))
		s.mux.Handle("DELETE /api/agent/messages/{id}", s.dev(auth.PermNotify, s.agentDelete))
	})
}

// linkAgentPost: POST /api/x/v1/agent/messages {kind, title, body?, level?, options?, allowText?, timeout?,
// devices?, save?, call?, priority?, reason?, news?} → the message (agentPostView). A call that may not ring (calls
// off, the budget, the news lane: agentcalls.go) still delivers the message as it would go without the call, a
// question as a question and news as an alert, and the answer says why (notCalled) and when the next call may
// (nextCall); in quiet time or for a muted agent it waits in the inbox (quiet).
func (s *Server) linkAgentPost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind      string     `json:"kind"`
		Agent     string     `json:"agent"`
		Title     string     `json:"title"`
		Body      string     `json:"body"`
		Level     string     `json:"level"`
		Options   []string   `json:"options"`
		AllowText *bool      `json:"allowText"`
		Timeout   int        `json:"timeout"` // seconds, questions
		Devices   string     `json:"devices"`
		Save      *bool      `json:"save"`     // reports: also a note (default true)
		Urgent    bool       `json:"urgent"`   // same as call
		Call      bool       `json:"call"`     // questions: ring the phones right away
		Priority  *bool      `json:"priority"` // with call: through Silent / Do Not Disturb (default true)
		Reason    string     `json:"reason"`   // why it calls
		News      bool       `json:"news"`     // with call: news, nothing to answer but OK (reach_me while the user is away)
		Session   string     `json:"session"`  // the posting session's id (Orbit mcp's "mcp-…"), as in its hook events
		Fallback  string     `json:"fallback"` // questions: what the agent does if nobody answers in time
		Project   string     `json:"project"`  // questions: the agent's folder (only its name is kept), its git branch, its app
		Branch    string     `json:"branch"`
		App       string     `json:"app"`
		PID       int        `json:"pid"`  // questions from this PC: the agent's process (Orbit mcp's parent), to wake it
		Open      *AgentOpen `json:"open"` // any kind: the app's chat to go back to (agentopen.go), ids only

		Questions []agentQuestionIn `json:"questions"` // questions: a form of several (agentform.go)
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2*agentMaxBody)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	in.Title, in.Body = splitTitle(in.Title, in.Body) // a short title; what doesn't fit leads the body
	caller := s.callerOf(r)                           // this PC's MCP connection, or an agent machine (PROTOCOL 46)
	m := &AgentMsg{ID: config.RandomHex(8), Kind: in.Kind, Agent: cleanText(in.Agent, 60), Title: cleanText(in.Title, 4*agentTitleMax),
		Level: in.Level, Device: caller.device, Created: s.now(), State: "done"}
	if m.Agent == "" {
		m.Agent = caller.name
	}
	switch m.Level {
	case "", "info", "success", "warn", "error":
	default:
		writeErr(w, http.StatusBadRequest, "level must be info, success, warn or error")
		return
	}
	switch in.Kind {
	case "alert":
		m.Body = cleanText(in.Body, agentMaxText)
	case "report":
		m.Body = cleanText(in.Body, agentMaxBody)
	case "question":
		m.Body = cleanText(in.Body, agentMaxText)
		m.Options = cleanOptions(in.Options)
		// A typed answer is on unless the agent turns it off (allowText false with options): the call screen and the
		// island always offer "Type an answer" next to the buttons.
		m.AllowText = len(m.Options) == 0 || in.AllowText == nil || *in.AllowText
		form, err := agentFormOf(in.Questions)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if m.Questions = form; form != nil {
			agentFormFallback(m, s.cfg.Get().Name)
		}
		wait := agentDefaultWait
		if in.Timeout > 0 {
			wait = min(time.Duration(in.Timeout)*time.Second, agentMaxWait)
		}
		m.State, m.Expires = "open", m.Created.Add(wait)
		m.Project, m.Branch, m.App = projectName(in.Project), platform.CleanDisplay(in.Branch, 80), platform.CleanDisplay(in.App, 40)
		m.Fallback = platform.CleanDisplay(in.Fallback, 140)
		if in.PID > 0 && onThisPC(r) && caller.ext == linkID {
			m.pid = in.PID
		}
	default:
		writeErr(w, http.StatusBadRequest, `kind must be "alert", "question" or "report"`)
		return
	}
	m.Open = agentOpenOf(in.Open, m.Agent)
	if m.Title == "" {
		writeErr(w, http.StatusBadRequest, "title is required")
		return
	}
	if in.Devices != "" && in.Devices != "here" && in.Devices != "all" {
		writeErr(w, http.StatusBadRequest, `devices must be "here" or "all"`)
		return
	}
	call := in.Call || in.Urgent
	if call && m.Kind != "question" {
		writeErr(w, http.StatusBadRequest, "only a question can be a call")
		return
	}
	if in.News && m.Questions != nil {
		writeErr(w, http.StatusBadRequest, "news has no questions")
		return
	}
	if in.News && !call {
		writeErr(w, http.StatusBadRequest, "news is sent as a call")
		return
	}
	if call && caller.noRing(w) {
		return
	}
	if !s.linkRate(w, r, "notify", linkRateNotify) { // before a call takes its place in the budget
		return
	}
	m.Ext, m.News, m.askedCall = caller.ext, in.News, call
	if sid := platform.CleanDisplay(in.Session, 100); sid != "" { // the same key as the session's (linkAgentHook)
		m.Session = caller.ext + ":" + sid
	}
	hushed, _, until := s.agentHush(m.Agent, caller.name, s.opt.Now())
	m.Quiet, m.Until, m.Off = hushed, until.UTC(), hushed && s.isOff()
	if hushed && !until.IsZero() {
		m.Reason = s.quietReason()
	}
	priority := s.agentPriority(in.Priority) && !in.News // news is never a priority call
	if m.Kind == "report" && (in.Save == nil || *in.Save) {
		m.Note = s.agentSaveReport(m)
	}
	view := agentPostView{}
	s.amsg.mu.Lock()
	a := s.agentLocked()
	queued := false
	if call {
		err := s.agentCallCheck(m, priority, m.Created)
		if err == nil && !hushed && s.agentRingingLocked(m.ID, m.Created) != nil { // one ring at a time: it waits its turn
			s.agentQueueLocked(m, priority, in.Reason, m.Created)
			call, queued = false, true
		} else if err == nil {
			s.agentMarkCallLocked(m, priority, in.Reason, m.Created)
		} else {
			call = false // delivered without the call: the answer says why
			if _, quiet := errors.AsType[callQuiet](err); !quiet {
				view.NotCalled = err.Error()
				if ref, ok := errors.AsType[callRefusal](err); ok {
					view.NotCalled, view.NextCall, view.NextCallAt = ref.why, ref.when, ref.next
				}
			}
			if m.News { // news that doesn't ring is an alert, like a notification
				m.Kind, m.Options, m.AllowText, m.State, m.Expires, m.QuietCall, m.News = "alert", nil, false, "done", time.Time{}, time.Time{}, false
			}
		}
	}
	a.list = agentTrim(append(a.list, m))
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	if call && hushed { // a priority call through the quiet time: the ring alone, nothing else shows
		s.agentRing(out)
	} else {
		view.DND = s.agentAnnounce(&out, in.Devices == "all" && !queued) // a waiting call reaches the phones when it rings
		if call {
			s.agentRing(out)
		}
	}
	if queued {
		logf("agents: %s's call waits for the one ringing (%s)", out.Agent, out.ID)
	} else if call {
		logf("agents: %s called directly (%s, %s)", out.Agent, out.ID, out.Call)
	} else if view.NotCalled != "" {
		logf("agents: %s's call didn't ring (%s): %s", out.Agent, out.ID, view.NotCalled)
	}
	view.AgentMsg = out
	writeJSON(w, http.StatusOK, view)
}

// agentPostView is the answer to a post: the message, and what happened to a call that didn't ring or to what
// Do Not Disturb kept quiet here.
type agentPostView struct {
	AgentMsg
	NotCalled  string    `json:"notCalled,omitempty"` // the call didn't ring: why (the message went out without it)
	NextCall   string    `json:"nextCall,omitempty"`  // … and when one may, in words: "Next call possible at 14:32 (in 7 min)."
	NextCallAt time.Time `json:"nextCallAt,omitzero"` // … the same as a time
	DND        bool      `json:"dnd,omitempty"`       // Do Not Disturb is on here: nothing popped up on this PC
}

// agentSaveReport writes a report into the vault (Agents/Reports/<date> <title>.md); "" when it can't.
func (s *Server) agentSaveReport(m *AgentMsg) string {
	v, err := s.vaultOpen()
	if err != nil {
		return ""
	}
	p, err := v.FreeName("Agents/Reports/" + m.Created.Format("2006-01-02 1504") + " " + vault.SafeName(m.Title) + ".md")
	if err != nil {
		return ""
	}
	content := vault.SetProps("", map[string]any{"agent": m.Agent, "device": m.Device, "status": cmpOrStr(m.Level, "info"),
		"created": m.Created.Format("2006-01-02T15:04"), "tags": []any{"agent-report"}})
	content += "\n# " + m.Title + "\n\n" + m.Body + "\n"
	if _, err := v.Write(p, content, vault.IfNew); err != nil {
		logf("agents: report not saved: %v", err)
		return ""
	}
	return p
}

func cmpOrStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// agentAnnounce shows a new message: the dashboard (full page for alerts; questions stay on an urgent island card and
// toast so they don't jump over the user's work), a toast, an island card
// with the first answers, and with all, an alert on every paired phone. With all, the toast and card show here only
// when this is the computer in use; when another computer is, the alert goes to it instead, and when none is, to the
// phones only (computers.go); what the other computer didn't take shows here after all. A hushed message (m.Quiet) only reaches
// the inbox: the event updates the list and its unread badge, and nothing else is shown anywhere. During Do Not
// Disturb an alert or a report pops up nowhere here (a question still does): true = that kept it quiet here.
func (s *Server) agentAnnounce(m *AgentMsg, all bool) (dnd bool) {
	s.events.PublishPerm("agentmsg", auth.PermNotify, m)
	if m.Quiet {
		if !m.Until.IsZero() { // quiet time (a muted agent never counts): one card when it ends
			s.agentKeptQuiet(m.ID, m.Until)
		}
		return false
	}
	verb := map[string]string{"alert": "", "question": "asks: ", "report": "report: "}[m.Kind]
	text := cleanText(strings.Join(strings.Fields(m.Body), " "), 200)
	dnd = s.dndOn() && m.Kind != "question"                       // a question still pops up during Do Not Disturb
	islandOnly := s.agentStep(m.Agent, urgencyOf(m)) < stepNotify // the ladder: the island card, no notification anywhere
	if islandOnly {
		all = false
	}
	route := agentRoute{here: true}
	if all {
		route = s.agentRouteNow()
	}
	toast := func() {
		if dnd || islandOnly {
			return
		}
		title := verb + m.Title
		if m.Kind == "question" {
			title = "Urgent · " + title
		}
		s.notify(platform.Note{Device: m.Agent, Title: title, Text: text, Args: platform.ToastPrefix + "agent:" + m.ID, Buttons: agentOpenButtons(m)})
	}
	card := func() {
		if m.Kind == "report" || dnd {
			return
		}
		s.agentCard(m)
		if m.Kind == "alert" && s.cfg.Get().Agents.FullPage { // off (default): the card (with Open) and the toast are enough
			s.agentOpen(m.ID)
		}
	}
	if route.here {
		toast()
	}
	// iPhones can't poll while suspended: a question reaches them by push when the user is away from this PC (a
	// call pushes in agentRing). Off unless Labs → iPhone push is on (iospush.go).
	if m.Kind == "question" && m.Call == "" && !islandOnly && s.userIdle() >= agentAwayAfter {
		s.agentPush("question", *m)
	}
	if route.here {
		card()
	}
	if all {
		s.sendToComputer(s.newMsg(model.MsgAlert, model.MsgToAll, model.AlertBody{Title: agentAlertTitle(m.Agent, verb+m.Title), Text: text,
			DeviceID: s.cfg.ID(), Open: m.Open}), route, s.askFor(m), func() {
			if m.Kind != "question" || s.agentStillOpen(m.ID) { // answered on a phone meanwhile
				toast()
				card()
			}
		})
	}
	return dnd
}

// agentCard shows m on the island: an alert for 30 s; a question (or a call) as an urgent sticky card until it
// expires, with its first answers and Open. No window comes up: the page opens from Open or the toast.
func (s *Server) agentCard(m *AgentMsg) {
	if m.Live != "" {
		s.liveCard(m)
		return
	}
	verb := map[string]string{"alert": "", "question": "asks: ", "report": "report: "}[m.Kind]
	card := platform.IslandCard{ID: "agent:" + m.ID, Kind: "info", Icon: "sparkles", Title: m.Agent, Text: verb + m.Title,
		Sticky: m.Kind == "question", Until: time.Now().Add(30 * time.Second)}
	if m.Tool != "" { // a permission request: Allow / Deny / Terminal right on the card (the page has the rest)
		s.agentPermCard(m, card)
		return
	}
	if m.Kind == "question" {
		card.Kind, card.Accent, card.Title = "alert", "warn", "Urgent · "+m.Agent
		if m.Call != "" {
			card.Title = "Calling your phones · " + m.Agent
			if m.Call == "priority" {
				card.Accent = "danger"
			}
		}
		if w := msgWhere(m); w != "" { // the context card: folder · branch · app
			card.Title += " · " + w
		}
		card.Until = time.Now().Add(m.Expires.Sub(s.now())) // on the island's clock
		if m.Questions != nil {
			// A form needs every answer and a typed one may be wanted: the island has no room for that, so its
			// card says how many questions and Answer opens the whole form on the page.
			card.Text = fmt.Sprintf("asks %d questions: %s", len(m.Questions), m.Title)
			if len(m.Questions) == 1 {
				card.Text = "asks: " + m.Questions[0].Question
			}
		}
		for i, o := range m.Options {
			if m.Questions != nil {
				break
			}
			if i == 4 { // the island wraps them in rows; more are on the full page (Open)
				break
			}
			card.Buttons = append(card.Buttons, platform.IslandButton{ID: "a" + fmt.Sprint(i), Label: o})
		}
	}
	if m.Open != nil && len(card.Buttons) <= 1 { // the island shows 3 buttons: Open in T3 Code only where it fits
		card.Buttons = append(card.Buttons, platform.IslandButton{ID: "app", Label: m.Open.Label})
	}
	open := platform.IslandButton{ID: "open", Label: "Open", Primary: true}
	if m.Questions != nil {
		open.Label = "Answer"
	}
	card.Buttons = append(card.Buttons, open)
	id, opts := m.ID, slices.Clone(m.Options)
	s.ShowCard(card, func(b string) {
		switch b {
		case "open":
			s.agentOpen(id)
			return
		case "app":
			if _, err := s.agentOpenMsg(id); err != nil {
				logf("agents: open from the island: %v", err)
			}
			return
		}
		var i int
		if _, err := fmt.Sscanf(b, "a%d", &i); err == nil && i < len(opts) {
			_, _ = s.agentSetAnswer(id, opts[i], s.cfg.Get().Name)
		}
	})
}

// agentOpen brings the dashboard up on the message (full page).
func (s *Server) agentOpen(id string) {
	if s.opt.Demo {
		return
	}
	s.want("agent:" + id)
	if s.opt.OnShow != nil {
		s.opt.OnShow()
	}
}

// agentToast handles "orbit:agent:<id>" toast clicks; false = not ours.
func (s *Server) agentToast(rest string) bool {
	id, ok := strings.CutPrefix(rest, "agent:")
	if ok {
		s.agentOpen(id)
	}
	return ok
}

var errAgentGone = errors.New("no such message")

// agentSetAnswer answers an open question (a form: its first question, as an app without forms does).
func (s *Server) agentSetAnswer(id, answer, by string) (AgentMsg, error) {
	return s.agentSetAnswers(id, answer, nil, by)
}

// agentSetAnswers answers an open question: a form with answers, one per question, or (nil) with answer alone.
func (s *Server) agentSetAnswers(id, answer string, answers []string, by string) (AgentMsg, error) {
	s.amsg.mu.Lock()
	s.agentLocked()
	m := s.agentFind(id)
	switch {
	case m == nil:
		s.amsg.mu.Unlock()
		return AgentMsg{}, errAgentGone
	case m.Kind != "question":
		s.amsg.mu.Unlock()
		return AgentMsg{}, errors.New("only questions take an answer")
	case m.State != "open":
		s.amsg.mu.Unlock()
		return AgentMsg{}, fmt.Errorf("this question is %s", m.State)
	}
	answer = cleanText(answer, agentMaxText)
	switch {
	case m.Questions != nil:
		if err := agentFormAnswers(m, answers, answer); err != nil {
			s.amsg.mu.Unlock()
			return AgentMsg{}, err
		}
		answer = m.Answer
	case answers != nil:
		s.amsg.mu.Unlock()
		return AgentMsg{}, errors.New("this question isn't a form: send one answer")
	case answer == "" || !m.AllowText && !slices.Contains(m.Options, answer):
		s.amsg.mu.Unlock()
		return AgentMsg{}, errors.New("choose one of the answers")
	}
	m.State, m.Answer, m.AnsweredBy, m.AnsweredAt, m.Read = "answered", answer, by, s.now(), true
	s.agentWakeLocked(id)
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	s.closeCard(id)
	s.agentStopRing(&out)
	s.events.PublishPerm("agentmsg", auth.PermNotify, out)
	s.hookAnswered(out)
	s.codingAnswered(out) // the watchdog's questions (coding.go)
	s.liveNudge()
	if out.Live != "" {
		s.liveAnswer(out)
	}
	logf("agents: %s answered by %s", id, by)
	return out, nil
}

// linkAgentGet: GET /api/x/v1/agent/messages/{id}?wait=<s> → the message; waits (≤ 25 s) while a question is open.
// Only messages Orbit's MCP server posted: one posted another way (by an extension of an older Orbit, or before
// owners were recorded) gets the same 404 as an id that doesn't exist, and is for the dashboard and paired devices.
func (s *Server) linkAgentGet(w http.ResponseWriter, r *http.Request) {
	ext := s.callerOf(r).ext
	id := r.PathValue("id")
	wait := time.Duration(qint(r, "wait", 0)) * time.Second
	wait = min(max(wait, 0), agentPollMax)
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	gctx, stop := context.WithCancel(r.Context())
	defer stop()
	var gone <-chan struct{} // the agent machine was removed meanwhile (PROTOCOL 46); nil for this PC's MCP connection
	if wait > 0 {
		gone = s.raGone(gctx, ext)
	}
	tracked := false // a permission question's hook polls: it is still there (agenthook.go)
	defer func() {
		if tracked {
			s.hookPollEnd(id)
		}
	}()
	for {
		s.amsg.mu.Lock()
		a := s.agentLocked()
		m := s.agentFind(id)
		if m == nil || m.Ext != ext || m.Live != "" { // an agent machine sees only its own messages (PROTOCOL 46); a live call has its own routes
			s.amsg.mu.Unlock()
			writeErr(w, http.StatusNotFound, "no such message")
			return
		}
		if m.State != "open" || wait == 0 {
			if m.State == "answered" {
				m.delivered = true // the agent has it: an idle agent isn't woken with it again (agentwake.go)
			}
			out := *m
			s.amsg.mu.Unlock()
			writeJSON(w, http.StatusOK, out)
			return
		}
		ch := a.wake[id]
		if ch == nil {
			ch = make(chan struct{})
			a.wake[id] = ch
		}
		s.amsg.mu.Unlock()
		if !tracked {
			tracked = s.hookPollStart(id)
		}
		select {
		case <-ch:
		case <-deadline.C:
			wait = 0
		case <-r.Context().Done():
			return
		case <-gone:
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
	}
}

// ---- inbox (dashboard and paired devices) --------------------------------------------------------------------

// agentMsgView is a message as the inbox lists it: speech tells a phone it may send a spoken answer to an open
// question for this PC to write down (agent_speech.go). Never stored.
type agentMsgView struct {
	AgentMsg
	Speech bool `json:"speech,omitempty"`
}

func (s *Server) agentList(w http.ResponseWriter, r *http.Request) {
	speech := s.agentSpeechReady()
	s.amsg.mu.Lock()
	a := s.agentLocked()
	out := make([]agentMsgView, 0, len(a.list))
	unread := 0
	for i := len(a.list) - 1; i >= 0; i-- {
		m := a.list[i]
		// a form is answered on its page, question by question: one spoken answer can't fill it
		out = append(out, agentMsgView{AgentMsg: *m, Speech: speech && m.Kind == "question" && m.State == "open" && m.Questions == nil})
		if !m.Read {
			unread++
		}
	}
	s.amsg.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"messages": out, "unread": unread})
}

func peerName(r *http.Request) string {
	if p := auth.FromContext(r.Context()); p != nil {
		return p.Name
	}
	return ""
}

func (s *Server) agentAnswer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Answer  string   `json:"answer"`
		Answers []string `json:"answers"` // a form: one per question, in order (PROTOCOL 67)
	}
	if !decode(w, r, &in) {
		return
	}
	// An agent's request to run a tool (agenthook.go) is answered only by a device that may approve it: "approve",
	// asked on this PC when it is ask-first (PROTOCOL 19.5). A plain question needs no more than notify.
	s.amsg.mu.Lock()
	s.agentLocked()
	var tool, title, live string
	if m := s.agentFind(r.PathValue("id")); m != nil {
		tool, title, live = m.Tool, m.Title, m.Live
	}
	s.amsg.mu.Unlock()
	if p := peerOf(r); tool != "" && !p.Local && !s.permit(w, r, auth.PermApprove, cleanText(title, agentTitleMax)) {
		return
	}
	// the watchdog's questions throttle or kill programs: "commands", like its routes (coding.go)
	if p := peerOf(r); !p.Local && s.codingQuestion(r.PathValue("id")) && !s.permit(w, r, auth.PermCommands, cleanText(title, agentTitleMax)) {
		return
	}
	if live != "" {
		s.liveAnsweredBy(live, peerOf(r)) // before the answer: it wakes the agent
	}
	m, err := s.agentSetAnswers(r.PathValue("id"), in.Answer, in.Answers, peerName(r))
	switch {
	case errors.Is(err, errAgentGone):
		writeErr(w, http.StatusNotFound, err.Error())
	case err != nil:
		writeErr(w, http.StatusConflict, err.Error())
	default:
		s.morningSeen([]string{m.ID}, peerOf(r).DeviceID)
		writeJSON(w, http.StatusOK, m)
	}
}

func (s *Server) agentDismiss(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.amsg.mu.Lock()
	s.agentLocked()
	m := s.agentFind(id)
	if m == nil {
		s.amsg.mu.Unlock()
		writeErr(w, http.StatusNotFound, "no such message")
		return
	}
	if m.Kind == "question" && m.State == "open" {
		m.State, m.AnsweredBy, m.AnsweredAt = "dismissed", peerName(r), s.now()
		s.agentWakeLocked(id)
	}
	m.Read = true
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	s.closeCard(id)
	s.agentStopRing(&out)
	s.morningSeen([]string{id}, peerOf(r).DeviceID)
	s.events.PublishPerm("agentmsg", auth.PermNotify, out)
	if out.Live != "" {
		s.liveDecline(out.Live, peerName(r))
	}
	s.liveNudge()
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) agentRead(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"` // none = all
	}
	if !decode(w, r, &in) {
		return
	}
	var ring []*AgentMsg
	s.amsg.mu.Lock()
	for _, m := range s.agentLocked().list {
		if len(in.IDs) == 0 || slices.Contains(in.IDs, m.ID) {
			if m.Urgent && m.Kind == "alert" && !m.Read { // seen: the phones can stop ringing
				c := *m
				ring = append(ring, &c)
			}
			m.Read = true
		}
	}
	s.agentSaveLocked()
	s.amsg.mu.Unlock()
	if len(ring) > 0 {
		s.agentStopRing(ring[0])
	}
	s.morningSeen(in.IDs, peerOf(r).DeviceID)
	s.events.PublishPerm("agentmsg", auth.PermNotify, nil)
	ok(w)
}

// agentDeleteAll: DELETE /api/agent/messages empties the inbox except the questions still open → {ok, deleted}.
func (s *Server) agentDeleteAll(w http.ResponseWriter, r *http.Request) {
	s.amsg.mu.Lock()
	a := s.agentLocked()
	var gone []string
	a.list = slices.DeleteFunc(a.list, func(m *AgentMsg) bool {
		if m.State == "open" {
			return false
		}
		gone = append(gone, m.ID)
		return true
	})
	if len(gone) > 0 {
		s.agentSaveLocked()
	}
	s.amsg.mu.Unlock()
	for _, id := range gone {
		s.closeCard(id)
	}
	s.events.PublishPerm("agentmsg", auth.PermNotify, nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": len(gone)})
}

func (s *Server) agentDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.amsg.mu.Lock()
	a := s.agentLocked()
	n := len(a.list)
	live := ""
	if m := s.agentFind(id); m != nil {
		live = m.Live
	}
	a.list = slices.DeleteFunc(a.list, func(m *AgentMsg) bool { return m.ID == id })
	if len(a.list) != n {
		s.agentWakeLocked(id)
		s.agentSaveLocked()
	}
	s.amsg.mu.Unlock()
	s.closeCard(id)
	s.events.PublishPerm("agentmsg", auth.PermNotify, nil)
	if live != "" {
		s.liveDecline(live, peerName(r))
	}
	s.liveNudge()
	ok(w)
}

// ---- calls: an unanswered question escalated (docs/NOTES.md 6) ------------------------------------------------

// agentPriority is whether a call rings as a priority call (through Silent / Do Not Disturb / Focus): yes unless
// the agent asked for a normal one (priority false) or the user switched priority calls off.
func (s *Server) agentPriority(asked *bool) bool {
	return (asked == nil || *asked) && !s.cfg.Get().AgentCalls.PriorityOff
}

// agentCallCheck decides whether m may ring (again) now; s.amsg.mu is held. The rules (docs/NOTES.md 6, agentcalls.go):
//   - a question rings right away (a direct call) or later about it; a priority call by default. Its first ring, and
//     its second (10 minutes or more after the first, the user away), count against the budget of the pace the user
//     chose, all agents together; alarm mode (bypass) on: it may ring again every 2 minutes while the user is away,
//     5 rings at most;
//   - news (nothing to answer) rings as a normal call, at most once every 30 minutes, outside the budget;
//   - a muted agent never rings; in quiet hours, during a pause and in gaming mode a normal call doesn't ring, and
//     a priority call does unless the user said it mustn't (QuietPriorityOff).
func (s *Server) agentCallCheck(m *AgentMsg, priority bool, now time.Time) error {
	cfg := s.cfg.Get()
	c := cfg.AgentCalls
	idle := time.Duration(-1)
	if s.opt.UserIdle != nil {
		idle = s.opt.UserIdle()
	}
	hushed, why, until := s.agentHush(m.Agent, s.agentExtName(m.Ext), s.opt.Now())
	switch {
	case c.Off:
		return callRefusal{why: "The user switched off calls from AI agents (Settings → AI agents)."}
	case m.Kind != "question":
		return callRefusal{why: "Only a question can become a call: ask first."}
	case !agentExt(m.Ext):
		return callRefusal{why: "That question isn't yours."}
	case m.State != "open":
		return callRefusal{why: "That question is " + m.State + "."}
	case m.Call == "" && ladderFor(cfg.Agents, m.Agent, urgencyUrgent) < stepRing:
		m.askedCall = true
		return callRefusal{why: "The user's settings keep " + cmpOrStr(m.Agent, "this agent") + "'s urgent questions to " +
			ladderWords(ladderFor(cfg.Agents, m.Agent, urgencyUrgent)) + " (Settings → AI agents → How far agents go), so it doesn't ring. The question is open: wait with get_answer."}
	case hushed && s.isOff():
		return callQuiet{why + ", so nothing rings. The question is in the inbox."}
	case hushed && until.IsZero():
		return callQuiet{why + " (Settings → AI agents), so its calls don't ring. The question is in the inbox."}
	case hushed && priority && cfg.Agents.QuietPriorityOff:
		return callQuiet{why + ", and the user takes no calls then, not even priority ones. The question is in the inbox; they will see it then."}
	case hushed && !priority:
		if m.QuietCall.IsZero() {
			m.QuietCall = now
		}
		return callQuiet{why + ". The question is in the inbox; they will see it then."}
	case m.Call != "":
		return s.agentRingAgainLocked(m, c, idle, now)
	case m.News:
		return s.agentNewsLocked(now)
	}
	return s.agentBudgetLocked(agentPaceOf(c.Pace), now)
}

// agentMarkCallLocked records one ring of m; s.amsg.mu is held. A ring that gets through the quiet time is not
// hushed any more: it isn't counted among the messages the quiet time kept.
func (s *Server) agentMarkCallLocked(m *AgentMsg, priority bool, reason string, now time.Time) {
	c := s.cfg.Get().AgentCalls
	s.agentNoteRingLocked(m, m.Call != "", now)
	if m.CalledAt.IsZero() {
		m.CalledAt = now
	}
	if r := cleanText(reason, 200); r != "" {
		m.CallReason = r
	}
	m.RangAt, m.Urgent, m.Read, m.Queued = now, true, false, false
	m.Rings++
	if (priority || m.Call == "priority") && !c.PriorityOff && !m.News {
		m.Call, m.Level = "priority", "error"
	} else {
		m.Call, m.Level = "call", "warn"
	}
	m.Alarm = c.Bypass && m.Call == "priority" // alarm mode repeats any call, but only a priority one rings through Silent
	if m.Quiet {
		m.Quiet, m.Until, m.Off = false, time.Time{}, false
		s.amsg.hushed = slices.DeleteFunc(s.amsg.hushed, func(id string) bool { return id == m.ID })
	}
	if until := now.Add(30 * time.Minute); m.Expires.Before(until) { // a call stays answerable for a while
		m.Expires = until
	}
}

// linkAgentCall: POST /api/x/v1/agent/messages/{id}/call {priority?, reason?} → the question, now a call (or ringing
// again). priority defaults to true. Refused: 409 {error, nextCallAt?}; the question stays as it is.
func (s *Server) linkAgentCall(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Priority *bool  `json:"priority"`
		Reason   string `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	caller := s.callerOf(r)
	if caller.noRing(w) {
		return
	}
	priority := s.agentPriority(in.Priority)
	now := s.now()
	s.amsg.mu.Lock()
	s.agentLocked()
	m := s.agentFind(r.PathValue("id"))
	if m == nil || m.Ext != caller.ext || m.Live != "" { // a message posted another way doesn't exist here (linkAgentGet)
		s.amsg.mu.Unlock()
		writeErr(w, http.StatusNotFound, "no such message")
		return
	}
	if err := s.agentCallCheck(m, priority && !m.News, now); err != nil {
		if _, quiet := errors.AsType[callQuiet](err); quiet {
			s.agentSaveLocked() // the refused call is remembered (QuietCall)
		}
		open := m.Kind == "question" && m.State == "open"
		s.amsg.mu.Unlock()
		out := map[string]any{"error": err.Error()}
		if ref, ok := errors.AsType[callRefusal](err); ok {
			if open {
				out["error"] = err.Error() + " The question stays open: wait for the answer with get_answer."
			}
			if !ref.next.IsZero() {
				out["nextCallAt"] = ref.next
			}
		}
		writeJSON(w, http.StatusConflict, out)
		return
	}
	if m.Queued || m.Call == "" && s.agentRingingLocked(m.ID, now) != nil { // another agent's call is ringing: this one waits its turn
		s.agentQueueLocked(m, priority, in.Reason, now)
		s.agentSaveLocked()
		out := *m
		s.amsg.mu.Unlock()
		logf("agents: %s's call waits for the one ringing (%s)", out.Agent, out.ID)
		writeJSON(w, http.StatusOK, out)
		return
	}
	s.agentMarkCallLocked(m, priority, in.Reason, now)
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	logf("agents: %s rang %s (%s, ring %d)", out.Agent, out.ID, out.Call, out.Rings)
	s.agentRing(out)
	writeJSON(w, http.StatusOK, out)
}

// agentRing shows a call: an urgent island card and a toast on this PC (full page only with Agents.FullPage; a normal call stays quiet during Do Not Disturb here) and a
// full-screen incoming call on every paired phone (which keeps its own Silent / DND unless it's a priority call).
func (s *Server) agentRing(m AgentMsg) {
	s.events.PublishPerm("agentmsg", auth.PermNotify, m)
	quiet := false
	if s.dndOn() {
		quiet = m.Call != "priority" && !m.Alarm
	}
	if !quiet {
		title := "Calling: " + m.Title
		if m.Live != "" {
			title = "Wants to talk: " + m.topic
		}
		s.notify(platform.Note{Device: m.Agent, Title: title, Text: cmpOrStr(m.CallReason, "Needs your answer"),
			Args: platform.ToastPrefix + "agent:" + m.ID, Buttons: agentOpenButtons(&m)})
		s.agentCard(&m)
		if s.cfg.Get().Agents.FullPage { // off (default): the island card and the toast; Open brings the page
			s.agentOpen(m.ID)
		}
	}
	if s.opt.Demo {
		return
	}
	body := s.agentCallBody(m)
	ttl := 30 * time.Minute
	if m.Live != "" {
		body["live"] = map[string]any{"id": m.Live, "topic": m.topic, "quiet": false}
		ttl = liveRingFor
	}
	for _, d := range s.phones() {
		s.sendFor(s.newMsg(model.MsgAgentCall, d.ID, body), ttl)
	}
	s.agentPush("call", m) // iPhones with a push target (iospush.go); nothing while Labs → iPhone push is off
}

// agentCallBody is the agent_call message about m.
func (s *Server) agentCallBody(m AgentMsg) map[string]any {
	cfg := s.cfg.Get()
	return map[string]any{"id": m.ID, "pc": cfg.ID, "pcName": cfg.Name, "agent": m.Agent, "title": m.Title, "body": m.Body,
		"reason": m.CallReason, "options": m.Options, "allowText": m.AllowText, "priority": m.Call == "priority", "alarm": m.Alarm,
		"ring": max(m.Rings, 1), "expires": m.Expires, "speech": s.agentSpeechReady() && m.Questions == nil, "news": m.News,
		"waiting": s.agentWaiting(), // calls from other agents that ring after this one (agentbatch.go)
		"project": m.Project, "branch": m.Branch, "app": m.App, "summary": m.Summary, "command": m.Command, "fallback": m.Fallback,
		"approve":   m.Tool != "" || s.codingQuestion(m.ID), // the answer lets something run: a phone sends it only by a tap
		"questions": m.Questions}                            // a form (PROTOCOL 67): a phone that knows forms shows it; others the first question
}

func (s *Server) agentGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.agentSettings(s.cfg.Get()))
}

// agentPutSettings: PUT /api/agent/settings. Absent members stay as they are; "quiet" replaces the hours and the
// pause together (no "until" = not paused).
func (s *Server) agentPutSettings(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		Calls         *bool                     `json:"calls"`
		Priority      *bool                     `json:"priority"`
		Bypass        *bool                     `json:"bypass"`
		Live          *bool                     `json:"live"` // live calls (livecall.go)
		Pace          *string                   `json:"pace"` // rarely | normal | often
		Questions     *string                   `json:"questions"`
		Quiet         *config.Quiet             `json:"quiet"`
		Muted         *[]string                 `json:"muted"`
		FullPage      *bool                     `json:"fullPage"`
		FinishedOnly  *bool                     `json:"finishedOnly"` // hooks show only that an agent finished
		QuietPriority *bool                     `json:"quietPriority"`
		ReadNotifs    *bool                     `json:"readNotifications"`
		Ladder        *map[string]config.Ladder `json:"ladder"`       // replaces the whole ladder; {} = today's behaviour
		PresencePush  *bool                     `json:"presencePush"` // agents hear when the user leaves the PC
		Morning       *bool                     `json:"morning"`      // the Morning card after the quiet hours (PROTOCOL 63)
		Talk          *bool                     `json:"talk"`         // the user may write to a session (PROTOCOL 62)
		Content       *bool                     `json:"content"`      // sessions keep code changes, output and replies
		DigestAt      *string                   `json:"digestAt"`     // "HH:MM" or "off"
		Gaming        *struct {
			Auto  *bool   `json:"auto"`
			On    *bool   `json:"on"`    // false = off now; true = on for Hours (default 3)
			Hours float64 `json:"hours"` // with on
		} `json:"gaming"`
	}
	if !decode(w, r, &in) {
		return
	}
	now := s.opt.Now()
	if in.Quiet != nil {
		if msg := config.ValidQuiet(*in.Quiet, now); msg != "" {
			writeErr(w, http.StatusBadRequest, msg)
			return
		}
	}
	var gamingUntil *time.Time
	if g := in.Gaming; g != nil && g.On != nil && *g.On {
		d := time.Duration(g.Hours * float64(time.Hour))
		if d == 0 {
			d = gamingHours * time.Hour
		}
		if d < 0 || d > config.MaxGaming {
			writeErr(w, http.StatusBadRequest, "gaming mode lasts at most 12 hours")
			return
		}
		u := now.Add(d).UTC()
		gamingUntil = &u
	}
	if p := in.Pace; p != nil && *p != config.PaceRarely && *p != "normal" && *p != config.PaceOften {
		writeErr(w, http.StatusBadRequest, `pace must be "rarely", "normal" or "often"`)
		return
	}
	if q := in.Questions; q != nil && *q != "auto" && *q != config.QuestionsOrbit {
		writeErr(w, http.StatusBadRequest, `questions must be "auto" or "orbit"`)
		return
	}
	var ladder map[string]config.Ladder
	if in.Ladder != nil {
		var msg string
		if ladder, msg = cleanLadder(*in.Ladder); msg != "" {
			writeErr(w, http.StatusBadRequest, msg)
			return
		}
	}
	if d := in.DigestAt; d != nil {
		if *d = strings.TrimSpace(*d); *d != "off" {
			if _, err := time.Parse("15:04", *d); err != nil {
				writeErr(w, http.StatusBadRequest, `digestAt is a time like "08:00", or "off"`)
				return
			}
		}
	}
	var muted []string
	if in.Muted != nil {
		var msg string
		if muted, msg = cleanMuted(*in.Muted); msg != "" {
			writeErr(w, http.StatusBadRequest, msg)
			return
		}
	}
	c, err := st.Update(func(c *config.Config) error {
		if in.Calls != nil {
			c.AgentCalls.Off = !*in.Calls
		}
		if in.Priority != nil {
			c.AgentCalls.PriorityOff = !*in.Priority
		}
		if in.Bypass != nil {
			c.AgentCalls.Bypass = *in.Bypass
		}
		if in.Live != nil {
			c.AgentCalls.LiveOff = !*in.Live
		}
		if in.Pace != nil {
			c.AgentCalls.Pace = ""
			if *in.Pace != "normal" {
				c.AgentCalls.Pace = *in.Pace
			}
		}
		if in.Questions != nil {
			c.Agents.Questions = ""
			if *in.Questions == config.QuestionsOrbit {
				c.Agents.Questions = config.QuestionsOrbit
			}
		}
		if in.Quiet != nil {
			c.Agents.Quiet = in.Quiet.Normal(now)
		}
		if in.Muted != nil {
			c.Agents.Muted = muted
		}
		if in.FullPage != nil {
			c.Agents.FullPage = *in.FullPage
		}
		if in.FinishedOnly != nil {
			c.Agents.FinishedOnly = *in.FinishedOnly
		}
		if in.QuietPriority != nil {
			c.Agents.QuietPriorityOff = !*in.QuietPriority
		}
		if in.ReadNotifs != nil {
			c.Agents.ReadNotifications = *in.ReadNotifs
		}
		if in.Ladder != nil {
			c.Agents.Ladder = ladder
		}
		if in.Talk != nil {
			c.Agents.Talk = *in.Talk
		}
		if in.Content != nil {
			c.Agents.Content = *in.Content
		}
		if in.PresencePush != nil {
			c.Agents.PresencePushOff = !*in.PresencePush
		}
		if in.Morning != nil {
			c.Agents.MorningOff = !*in.Morning
		}
		if d := in.DigestAt; d != nil {
			c.Vault.DigestAt = *d
			if *d == digestDefault {
				c.Vault.DigestAt = ""
			}
		}
		if g := in.Gaming; g != nil {
			if g.Auto != nil {
				c.Agents.Gaming.Auto = *g.Auto
			}
			if g.On != nil {
				c.Agents.Gaming.Until = gamingUntil // nil when switched off
			}
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	s.agentQuietEnd() // the quiet time may have ended or moved
	s.morningTick()
	writeJSON(w, http.StatusOK, s.agentSettings(c))
}

// msgWhere: a question's context in one line, "api · feat/billing · T3 Code" ("" when it has none).
func msgWhere(m *AgentMsg) string {
	var parts []string
	for _, p := range []string{m.Project, m.Branch, m.App} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}
