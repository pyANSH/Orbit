// SPDX-License-Identifier: GPL-3.0-or-later

package main

// Agent message tools of `Orbit mcp` (docs/NOTES.md 6): an alert, a question the user answers from any
// device, a completion report, and "call me" (the phones ring, a priority call unless asked otherwise). They use
// /api/x/v1/agent/messages.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// askWait is how long one ask / call_me / get_answer call waits before handing the agent an id to check later:
// under the tool timeouts clients use (Claude Code's is long; others' are a few minutes).
var askWait = 4 * time.Minute

func init() {
	mcpTools = append(mcpTools, mcpAgentTools...)
	for k, v := range map[string]noteTool{"alert": (*mcpServer).agentAlert, "ask": (*mcpServer).agentAsk,
		"get_answer": (*mcpServer).agentGetAnswer, "report": (*mcpServer).agentReport, "call_me": (*mcpServer).agentCallMe} {
		mcpNoteHandlers[k] = v
	}
}

var levelSchema = map[string]any{"type": "string", "enum": []string{"info", "success", "warn", "error"}, "default": "info"}

var mcpAgentTools = []map[string]any{
	{"name": "alert", "description": "Show the user an important message: an island card and notification on this computer when they're using it (the full page opens " +
		"over everything only if the user turned that on), or a notification on the computer they're using instead, plus their phones. For things they must see now; prefer notify for routine news. " +
		"During Do Not Disturb on this computer it is kept quietly in the agent inbox here, and the answer says so.",
		"inputSchema": schema(map[string]any{"title": str("Headline: a few words, under 60 characters, one line (it is shown in bold). Put everything else in message."), "message": str("Details, Markdown: what happened and what the user should do."), "level": levelSchema,
			"devices": map[string]any{"type": "string", "enum": []string{"all", "here"}, "default": "all"}}, "title")},
	{"name": "ask", "description": "Ask the user a question and wait for the answer. It shows as an urgent island card and notification on this computer when they're using it (no window), as a " +
		"notification on the computer they're using otherwise, and on their phones; they can answer from any of them. Give options for quick answers; free text is " +
		"allowed too unless allow_text is false. Use when you're blocked on a decision only the user can make; for news, " +
		"notify. If it can't wait and nobody answers, ring them with call_me (question_id). " + formText,
		"inputSchema": schema(map[string]any{"question": str("The question itself, one short line under 80 characters (it is the bold title on the card and the call screen), e.g. \"Deploy billing to production now?\". Never put context here."), "details": str("Everything else, Markdown: the context, what each answer will do, what you recommend. Shown under the question."),
			"options":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 6, "description": "Answer buttons."},
			"allow_text":      map[string]any{"type": "boolean", "description": "A typed answer next to the options (default true; false: only the options)."},
			"timeout_minutes": map[string]any{"type": "integer", "minimum": 1, "maximum": 1440, "default": 30},
			"questions":       questionsSchema,
			"fallback":        fallbackSchema}, "question")},
	{"name": "get_answer", "description": "Check (and wait up to 4 minutes) for the answer to a question asked earlier with ask or call_me.",
		"inputSchema": schema(map[string]any{"id": str("The question's id.")}, "id")},
	{"name": "report", "description": "Send the user a completion report when you finish a substantial task: what was done, results, " +
		"what's left. Saved in their Orbithread notes (Agents/Reports/) and shown in Orbithread's agent inbox, with a notification.",
		"inputSchema": schema(map[string]any{"title": str("A few words, under 60 characters, e.g. \"Refactor of the billing module\"."),
			"summary": str("The report, Markdown: done, results (tests, numbers), open issues, next steps."),
			"status":  map[string]any{"type": "string", "enum": []string{"success", "partial", "failed"}, "default": "success"}}, "title", "summary")},
	{"name": "call_me", "description": callMeText,
		"inputSchema": schema(map[string]any{
			"question_id": str("Ring about this earlier question (from ask, call_me or get_answer). Leave out to call with a new question."),
			"question":    str("A new question to call with (when there's no question_id): one short line under 80 characters, shown in bold on the call screen."),
			"details":     str("Context for a new question, Markdown: what happened, what each answer does. Shown under the question."),
			"options":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 6, "description": "Answer buttons for a new question."},
			"reason":      str("Why it can't wait, one line under 100 characters (shown on the call screen)."),
			"fallback":    fallbackSchema,
			"priority": map[string]any{"type": "boolean", "default": true,
				"description": "Ring through Silent / DND / Focus (the default): only when waiting costs something real (production down, data loss, money). false: a normal call that Silent keeps quiet."}}, "reason")},
}

// callMeText is call_me's description; the ladder agents follow: notify for news, ask when blocked, call when blocked
// and it can't wait, priority only when waiting costs something real.
const callMeText = "Call the user: their phones show a full-screen incoming call with your question, and this computer " +
	"shows an urgent island card; they answer it like ask. Only when you're blocked and it can't wait: notify for news, " +
	"ask when it can wait. Call with a new question (question, options…), or ring about one you asked earlier " +
	"(question_id) that went unanswered. It rings as a priority call (through Silent / Do Not Disturb / Focus): keep " +
	"that for when waiting costs something real, else set priority false. Orbithread limits calls for all agents together " +
	"(a few an hour and a day, as the user chose; a question rings at most twice, the second time 10 minutes after the " +
	"first; more often only in the user's alarm mode). When a call doesn't ring, the question still reaches the user as " +
	"a notification and the answer says when the next call is possible: that's not an error, don't retry earlier or try " +
	"another tool, wait with get_answer. In quiet hours, a pause or gaming mode only a priority call rings, if the user " +
	"lets it. Waits for the answer like ask. To talk back and forth while you work, use live_call instead."

type agentMsg struct {
	ID, Kind, Title, State, Answer, AnsweredBy, Note, Call, Fallback string
	Expires                                                          time.Time
	Questions                                                        []struct{ Question string } // a form (PROTOCOL 67)
	Answers                                                          []string                    // … one answer per question
	quietAnswer                                                                                  // on the answer to a post: Orbit kept it quiet (inbox only), or Do Not Disturb did on that PC (DND)
	// on the answer to a post: the call didn't ring: why, and when the next one may ("Next call possible at 14:32
	// (in 7 min).")
	NotCalled, NextCall string
	Queued              bool // on the answer to a call: another agent's call is ringing; this one rings right after it
}

// notCalled is the answer when a call didn't ring but the message went out: "Not called: <why> Sent as a
// notification instead. <next>"; what to do next follows it.
func (m agentMsg) notCalled() string {
	return strings.TrimSpace("Not called: " + lowerFirst(m.NotCalled) + " Sent as a notification instead. " + m.NextCall)
}

// lowerFirst puts a sentence after a colon: "Call limit…" → "call limit…".
func lowerFirst(s string) string {
	if s == "" || s[0] < 'A' || s[0] > 'Z' {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// inInbox is where a quiet agent message waits (quietAnswer.line).
const inInbox = "stored in the inbox"

func (s *mcpServer) agentPost(ctx context.Context, tool string, body map[string]any) (agentMsg, error) {
	body["agent"] = s.title("")
	s.withSession(body)
	s.withContext(body)
	st, b, err := s.orbit.call(ctx, tool, http.MethodPost, "/api/x/v1/agent/messages", body)
	var m agentMsg
	switch {
	case err != nil:
		return m, err
	case st == http.StatusNotFound:
		return m, errors.New("This Orbithread is too old for agent messages. Update Orbithread, then try again.")
	case st != http.StatusOK:
		return m, refusal(st, b)
	}
	return m, json.Unmarshal(b, &m)
}

// waitAnswer polls the question until it's answered, closed, or askWait passes.
func (s *mcpServer) waitAnswer(ctx context.Context, tool, id string) (string, error) {
	until := time.Now().Add(askWait)
	for {
		st, b, err := s.orbit.call(ctx, tool, http.MethodGet, "/api/x/v1/agent/messages/"+url.PathEscape(id)+"?wait=25", nil)
		if err != nil {
			return "", err
		}
		if st == http.StatusNotFound {
			return "", errors.New("The user deleted the question.")
		}
		if st != http.StatusOK {
			return "", refusal(st, b)
		}
		var m agentMsg
		if err := json.Unmarshal(b, &m); err != nil {
			return "", err
		}
		switch m.State {
		case "answered":
			by := ""
			if m.AnsweredBy != "" {
				by = " (on " + m.AnsweredBy + ")"
			}
			if len(m.Questions) > 0 {
				return fmt.Sprintf("The user answered the form%s:\n%s", by, formAnswers(m)), nil
			}
			return fmt.Sprintf("The user answered%s: %s", by, m.Answer), nil
		case "dismissed":
			return "The user dismissed the question without answering. Don't ask again right away; continue without it or stop.", nil
		case "expired":
			return expiredText(m), nil
		}
		if time.Now().After(until) {
			return fmt.Sprintf("No answer yet (the question stays open until %s). Call get_answer with id %q to keep waiting. "+
				"Only if it's important and you can't continue without the user, ring them with call_me (question_id %q).",
				m.Expires.Local().Format("15:04"), m.ID, m.ID), nil
		}
	}
}

func (s *mcpServer) agentAlert(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct{ Title, Message, Level, Devices string }
	if err := args(raw, &a); err != nil {
		return "", err
	}
	devices := cmpOr(a.Devices, "all")
	m, err := s.agentPost(ctx, "alert", map[string]any{"kind": "alert", "title": a.Title, "body": a.Message, "level": a.Level, "devices": devices})
	if err != nil {
		return "", err
	}
	if m.Quiet {
		return fmt.Sprintf("%s (id %s)", m.line(inInbox), m.ID), nil
	}
	if m.DND {
		if devices == "all" {
			return fmt.Sprintf("Do Not Disturb is on: kept quietly in Orbithread's agent inbox on this computer, and sent to the user's other devices (id %s).", m.ID), nil
		}
		return fmt.Sprintf("Kept in Orbithread's agent inbox: Do Not Disturb is on (id %s).", m.ID), nil
	}
	if devices == "all" {
		return fmt.Sprintf("Sent to the user's phones and the computer they're using (id %s).", m.ID), nil
	}
	return fmt.Sprintf("Shown on this computer (island card and notification) (id %s).", m.ID), nil
}

func (s *mcpServer) agentAsk(ctx context.Context, raw json.RawMessage) (string, error) {
	text, _, err := s.ask(ctx, raw)
	return text, err
}

// ask is the ask tool; shown false: Orbit kept the question quiet, so the answer says that at once instead of
// waiting for someone who isn't looking.
func (s *mcpServer) ask(ctx context.Context, raw json.RawMessage) (text string, shown bool, err error) {
	var a struct {
		Question       string   `json:"question"`
		Details        string   `json:"details"`
		Options        []string `json:"options"`
		AllowText      *bool    `json:"allow_text"`
		TimeoutMinutes int      `json:"timeout_minutes"`
		Fallback       string   `json:"fallback"`
		Questions      []formQ  `json:"questions"`
	}
	if err := args(raw, &a); err != nil {
		return "", false, err
	}
	if strings.TrimSpace(a.Question) == "" {
		return "", false, errors.New("question is required")
	}
	form, err := formBody(a.Questions)
	if err != nil {
		return "", false, err
	}
	body := map[string]any{"kind": "question", "title": a.Question, "body": a.Details, "options": a.Options, "devices": "all",
		"timeout": max(a.TimeoutMinutes, 0) * 60}
	if a.TimeoutMinutes == 0 {
		body["timeout"] = 30 * 60
	}
	if a.AllowText != nil {
		body["allowText"] = *a.AllowText
	}
	if f := strings.TrimSpace(a.Fallback); f != "" {
		body["fallback"] = f
	}
	if form != nil {
		body["questions"] = form
	}
	m, err := s.agentPost(ctx, "ask", body)
	if err != nil {
		return "", false, err
	}
	if form != nil && len(m.Questions) == 0 { // an older Orbit dropped them: the user sees only the title
		return fmt.Sprintf("This Orbithread is too old for question forms: the user only sees %q (id %s). Ask the questions one at a "+
			"time, or update Orbithread.", a.Question, m.ID), true, nil
	}
	if m.Quiet {
		return fmt.Sprintf("%s Call get_answer with id %q to wait for the answer, or go on without it.", m.line(inInbox), m.ID), false, nil
	}
	text, err = s.waitAnswer(ctx, "ask", m.ID)
	return text, true, err
}

func (s *mcpServer) agentGetAnswer(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct{ ID string }
	if err := args(raw, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.ID) == "" {
		return "", errors.New("id is required")
	}
	return s.waitAnswer(ctx, "get_answer", strings.TrimSpace(a.ID))
}

func (s *mcpServer) agentReport(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct{ Title, Summary, Status string }
	if err := args(raw, &a); err != nil {
		return "", err
	}
	level := map[string]string{"": "success", "success": "success", "partial": "warn", "failed": "error"}[a.Status]
	if level == "" {
		return "", errors.New(`status must be "success", "partial" or "failed"`)
	}
	m, err := s.agentPost(ctx, "report", map[string]any{"kind": "report", "title": a.Title, "body": a.Summary, "level": level, "devices": "all"})
	if err != nil {
		return "", err
	}
	quiet := ""
	if m.Quiet {
		quiet = " " + m.line(inInbox)
	}
	if m.Note != "" {
		return fmt.Sprintf("Report delivered and saved as %s in the user's Orbithread notes.%s", m.Note, quiet), nil
	}
	return "Report delivered to Orbithread's agent inbox." + quiet, nil
}

func (s *mcpServer) agentCallMe(ctx context.Context, raw json.RawMessage) (string, error) {
	text, _, err := s.callMe(ctx, raw)
	return text, err
}

// callArgs are call_me's arguments.
type callArgs struct {
	QuestionID string           `json:"question_id"`
	Question   string           `json:"question"`
	Details    string           `json:"details"`
	Options    []string         `json:"options"`
	Reason     string           `json:"reason"`
	Priority   *bool            `json:"priority"`
	Fallback   string           `json:"fallback"` // a new question: what the agent does when nobody answers
	form       []map[string]any // reach_me's form (PROTOCOL 67): the phone shows it, or its first question
}

// callMe is the call_me tool; called false: the phones didn't ring (Orbit's limits, the quiet hours, a muted agent)
// and the text says why.
func (s *mcpServer) callMe(ctx context.Context, raw json.RawMessage) (text string, called bool, err error) {
	var a callArgs
	if err := args(raw, &a); err != nil {
		return "", false, err
	}
	return s.call(ctx, a, false)
}

// call rings the phones with a new question or about an earlier one. news: reach_me's message while the user is
// away, a question with the one answer OK that Orbit rings as a normal call in its own lane (agentcalls.go); when it
// doesn't ring Orbit sends it as an alert, so there is nothing to wait for.
func (s *mcpServer) call(ctx context.Context, a callArgs, news bool) (text string, called bool, err error) {
	id := strings.TrimSpace(a.QuestionID)
	var st int
	var b []byte
	var posted agentMsg                          // a new question, as Orbit stored it (or the question a call rang about)
	priority := a.Priority == nil || *a.Priority // a priority call unless the agent asks for a normal one
	switch {
	case id == "" && strings.TrimSpace(a.Question) == "":
		return "", false, errors.New("Give question (a new question to call with) or question_id (an earlier unanswered question).")
	case id == "":
		body := map[string]any{"kind": "question", "agent": s.title(""), "title": a.Question, "body": a.Details, "options": a.Options,
			"devices": "all", "timeout": 30 * 60, "call": true, "priority": priority && !news, "reason": a.Reason}
		if news {
			body["news"] = true
		}
		if f := strings.TrimSpace(a.Fallback); f != "" && !news {
			body["fallback"] = f
		}
		if a.form != nil && !news {
			body["questions"] = a.form
		}
		s.withSession(body)
		s.withContext(body)
		st, b, err = s.orbit.call(ctx, "call_me", http.MethodPost, "/api/x/v1/agent/messages", body)
		if err == nil && st == http.StatusOK {
			if err = json.Unmarshal(b, &posted); err == nil {
				id = posted.ID
			}
		}
	default:
		st, b, err = s.orbit.call(ctx, "call_me", http.MethodPost, "/api/x/v1/agent/messages/"+url.PathEscape(id)+"/call",
			map[string]any{"priority": priority, "reason": a.Reason})
		if err == nil && st == http.StatusOK {
			_ = json.Unmarshal(b, &posted)
		}
	}
	switch {
	case err != nil:
		return "", false, err
	case st == http.StatusConflict: // Orbit's rules: the question stays as it was, the answer says when to try again
		return "Not called. " + apiError(b), false, nil
	case st == http.StatusNotFound:
		return "", false, errors.New("No such question (or this Orbithread is too old for calls).")
	case st == http.StatusBadRequest && strings.Contains(apiError(b), "agents can't call directly"):
		return "", false, errors.New("This Orbithread is too old to call with a new question: ask first, then call_me with its question_id.")
	case st != http.StatusOK:
		return "", false, refusal(st, b)
	case posted.Quiet && news: // kept in the inbox as an alert: nothing to wait for
		return "Not called. " + posted.line(inInbox), false, nil
	case posted.Quiet: // the question is stored, nothing rang
		return fmt.Sprintf("Not called. %s Call get_answer with id %q to wait for the answer, or go on without it.", posted.line(inInbox), id), false, nil
	case posted.NotCalled != "" && news:
		return posted.notCalled(), false, nil
	case posted.NotCalled != "": // it went out as a question
		return fmt.Sprintf("%s Wait for the answer with get_answer (id %q).", posted.notCalled(), id), false, nil
	}
	if news { // nothing to answer: no need to wait for OK
		return fmt.Sprintf("News: a normal call, Silent and Do Not Disturb keep it quiet (id %s). Nothing to wait for.", id), true, nil
	}
	kind := "Calling the user's phones (a normal call: Silent and Do Not Disturb keep it quiet)"
	if posted.Call == "priority" {
		kind = "Priority call: the user's phones ring through Silent and Do Not Disturb"
	}
	if posted.Queued { // batching: one ring at a time
		kind = "Another agent's call is ringing now: yours rings right after it"
	}
	ans, err := s.waitAnswer(ctx, "call_me", id)
	if err != nil {
		return "", false, err
	}
	return fmt.Sprintf("%s (question id %s). %s", kind, id, ans), true, nil
}

// withContext adds, to any message, the app's chat to go back to ("Open in T3 Code", hookOpen), and to a question its
// context card: the folder's name (never its path), its git branch and the app the agent runs in; on this PC also the
// agent's process, so its Stop hook can wake it with a late answer (agentwake.go).
func (s *mcpServer) withContext(body map[string]any) {
	if o := hookOpen(os.Getenv, readSmall); o != nil {
		body["open"] = o
	}
	if body["kind"] != "question" {
		return
	}
	if s.orbit.remote == nil {
		body["pid"] = os.Getppid()
	}
	if wd, err := os.Getwd(); err == nil {
		body["project"], body["branch"] = filepath.Base(wd), gitBranch(wd)
	}
	if app := hookApp(os.Getenv); app != "" {
		body["app"] = app
	}
}

// fallbackSchema is ask's and call_me's fallback: what the agent does when nobody answers in time.
var fallbackSchema = str("What you will do if nobody answers before the question expires, one line under 140 characters, e.g. " +
	"\"skip the migration and keep testing\". Shown on the call; on expiry get_answer tells you to go ahead with it.")

// expiredText is get_answer's answer for a question nobody answered.
func expiredText(m agentMsg) string {
	if m.Fallback != "" {
		return "No answer before the question expired; go ahead with your fallback: " + m.Fallback
	}
	return "Nobody answered before the question expired."
}

// formText tells agents to gather their open questions into one form.
const formText = "Several open questions? Ask them all in ONE ask with questions (a form: each question with its own " +
	"buttons, answered and sent together) instead of one ask after another; question is then the form's title."

// questionsSchema is ask's and reach_me's questions: a form.
var questionsSchema = map[string]any{"type": "array", "maxItems": 8, "description": "Several questions in one form (optional): " +
	"the user answers each and sends them together; the answer lists each question with its answer. question is then the " +
	"form's title and details its introduction. Apps that can't show forms answer only the first question (the others come " +
	"back \"(not answered)\"), so put the most important one first.",
	"items": schema(map[string]any{"question": str("One short line under 80 characters."), "details": str("Context for this question, Markdown (optional)."),
		"options":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 6, "description": "Answer buttons."},
		"allow_text": map[string]any{"type": "boolean", "description": "A typed answer next to the options (default true; false: only the options)."}}, "question")}

// formQ is one question of a form, as an agent gives it.
type formQ struct {
	Question  string   `json:"question"`
	Details   string   `json:"details"`
	Options   []string `json:"options"`
	AllowText *bool    `json:"allow_text"`
}

// formBody is a form's questions as Orbit takes them (PROTOCOL 67); nil for none.
func formBody(qs []formQ) ([]map[string]any, error) {
	if len(qs) > 8 {
		return nil, errors.New("at most 8 questions in one form: ask the rest once these are answered")
	}
	var out []map[string]any
	for i, q := range qs {
		if strings.TrimSpace(q.Question) == "" {
			return nil, fmt.Errorf("questions[%d].question is required", i)
		}
		m := map[string]any{"question": q.Question, "details": q.Details, "options": q.Options}
		if q.AllowText != nil {
			m["allowText"] = *q.AllowText
		}
		out = append(out, m)
	}
	return out, nil
}

// formAnswers is a form's answers for the agent, a line each: "1. Deploy billing now? → Ship it".
func formAnswers(m agentMsg) string {
	var b strings.Builder
	for i, q := range m.Questions {
		a := "(not answered: the user answered from an app that shows only the first question)"
		if i < len(m.Answers) && m.Answers[i] != "" {
			a = m.Answers[i]
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d. %s → %s", i+1, q.Question, a)
	}
	return b.String()
}
