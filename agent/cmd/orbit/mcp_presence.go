// SPDX-License-Identifier: GPL-3.0-or-later

package main

// Presence tools of `Orbit mcp` (docs/PRESENCE.md): is the user at one of their computers, record the desk benchmark, and
// reach_me, which picks the channel for the agent: on the screen of the computer they're at, a phone call when away.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

func init() {
	mcpTools = append(mcpTools, mcpPresenceTools...)
	for k, v := range map[string]noteTool{"presence": (*mcpServer).presenceTool, "calibrate_presence": (*mcpServer).calibrateTool,
		"reach_me": (*mcpServer).reachMe} {
		mcpNoteHandlers[k] = v
	}
}

var mcpPresenceTools = []map[string]any{
	{"name": "presence", "description": "Is the user at a computer right now, and at which one: this one or another of theirs (a laptop, " +
		"another PC)? Typing or using the mouse settles it; when all of them are idle Orbithread asks their phone (Wi-Fi signal against the benchmark taken next to the PC, Bluetooth reach, " +
		"home Wi-Fi). Takes up to 10 s while idle. reach_me already uses it.",
		"inputSchema": schema(map[string]any{})},
	{"name": "calibrate_presence", "description": "Record the desk benchmark: Orbithread's island asks the user to put their phone " +
		"next to the PC and measures its Wi-Fi signal and Bluetooth reach for ~20 s. Run it when the user asks, or when presence " +
		"says there's no benchmark and the user is at the PC.",
		"inputSchema": schema(map[string]any{})},
	{"name": "reach_me", "description": "Reach the user the right way, through Orbithread: if they're at a computer, a question shows " +
		"as an urgent island card and notification there (a notification when it's another computer than this one) and on their phones, no window; a message goes the same way. If they're away from their " +
		"computers, their phone rings: a question as a call (like call_me), a message alone as news, a normal call that Silent keeps quiet, " +
		"at most one every 30 minutes (more news arrives as a notification). Use it instead of only writing in the terminal whenever you " +
		"need the user's input, a decision or approval, or to tell them a substantial task finished or failed. With a question it " +
		"waits for the answer like ask. Orbithread limits calls; when nothing rings it still delivers the message or question as a " +
		"notification and the answer says when a call is possible again: that's not an error, wait with get_answer. In the user's " +
		"quiet hours, during a pause, in gaming mode or when they muted you, Orbithread only keeps the message and the answer says so: don't try another tool to get through. " + formText,
		"inputSchema": schema(map[string]any{
			"message":   str("What happened or what you need, one or two short sentences. Required without question. When the user is away it becomes the call's title, so lead with the point."),
			"question":  str("A question that needs an answer (optional): one short line under 80 characters, shown in bold. With it, reach_me waits for the answer."),
			"details":   str("Context for the question, Markdown: everything that doesn't fit the short question."),
			"options":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 6, "description": "Answer buttons."},
			"reason":    str("Why it needs the user now, one line under 100 characters (shown on the call screen when they're away)."),
			"title":     str("Optional heading; defaults to the agent's name."),
			"questions": questionsSchema,
		})},
}

type presenceAnswer struct {
	AtPC       bool   `json:"atPC"`
	Confident  bool   `json:"confident"`
	Reason     string `json:"reason"`
	IdleSec    int    `json:"idleSec"`
	Calibrated bool   `json:"calibrated"`
	// the computer in use, this one or another (an older Orbithread doesn't tell)
	ActiveComputer *struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
		Here bool   `json:"here"`
	} `json:"activeComputer"`
}

// elsewhere: the user is at another of their computers.
func (p presenceAnswer) elsewhere() bool {
	return p.AtPC && p.ActiveComputer != nil && !p.ActiveComputer.Here
}

// at is the computer the user is at, in words.
func (p presenceAnswer) at() string {
	kind := "PC"
	if a := p.ActiveComputer; a != nil && (a.Kind == "laptop" || a.Kind == "server") {
		kind = a.Kind
	}
	if p.elsewhere() {
		return "their " + kind + " “" + clip(p.ActiveComputer.Name, 60) + "”"
	}
	return "the " + kind
}

func (s *mcpServer) presenceNow(ctx context.Context, tool string) (presenceAnswer, error) {
	var p presenceAnswer
	st, b, err := s.orbit.call(ctx, tool, http.MethodGet, "/api/x/v1/presence?wait=12", nil) // wait: the request timeout covers the phone probe
	switch {
	case err != nil:
		return p, err
	case st == http.StatusNotFound:
		return p, errors.New("This Orbithread is too old to tell whether the user is at the PC. Update Orbithread.")
	case st != http.StatusOK:
		return p, refusal(st, b)
	}
	return p, json.Unmarshal(b, &p)
}

func (s *mcpServer) presenceTool(ctx context.Context, _ json.RawMessage) (string, error) {
	p, err := s.presenceNow(ctx, "presence")
	if err != nil {
		return "", err
	}
	where := "away from the PC"
	if p.AtPC {
		where = "at " + p.at()
	}
	sure := ""
	if !p.Confident {
		sure = " (not sure)"
	}
	out := fmt.Sprintf("The user is %s%s. %s", where, sure, p.Reason)
	if !p.Calibrated {
		out += " No desk benchmark yet: calibrate_presence records it (the user puts their phone next to the PC for 20 s)."
	}
	return out, nil
}

func (s *mcpServer) calibrateTool(ctx context.Context, _ json.RawMessage) (string, error) {
	st, b, err := s.orbit.call(ctx, "calibrate_presence", http.MethodPost, "/api/x/v1/presence/calibrate?wait=50", map[string]any{})
	switch {
	case err != nil:
		return "", err
	case st == http.StatusNotFound:
		return "", errors.New("This Orbithread is too old for the desk benchmark. Update Orbithread.")
	case st == http.StatusConflict:
		return "", errors.New("Not recorded: " + apiError(b))
	case st != http.StatusOK:
		return "", refusal(st, b)
	}
	return "Desk benchmark saved: " + strings.TrimSpace(string(b)), nil
}

func (s *mcpServer) reachMe(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Message, Question, Details, Reason, Title string
		Options                                   []string
		Questions                                 []formQ
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	a.Message, a.Question = strings.TrimSpace(a.Message), strings.TrimSpace(a.Question)
	if len(a.Questions) > 0 && a.Question == "" {
		return "", errors.New("question (the form's title) is required with questions")
	}
	if a.Message == "" && a.Question == "" {
		return "", errors.New("message or question is required")
	}
	form, err := formBody(a.Questions)
	if err != nil {
		return "", err
	}
	p, err := s.presenceNow(ctx, "reach_me")
	if err != nil { // can't tell: a notification everywhere still reaches them
		if a.Question == "" {
			text, _, err := s.orbit.notify(ctx, s.title(""), s.title(a.Title), clip(a.Message, 300), "all")
			return text, err
		}
		p.AtPC = true
	}
	why := strings.TrimRight(p.Reason, ".")
	// Quiet hours, a pause or a muted agent: Orbit keeps the message and says so. That answer is passed on as it
	// is, never worked around through another channel.
	if p.AtPC {
		if a.Question != "" {
			body, _ := json.Marshal(map[string]any{"question": a.Question, "details": joinNonEmpty(a.Message, a.Details), "options": a.Options,
				"questions": a.Questions})
			ans, shown, err := s.ask(ctx, body)
			if err == nil && !shown {
				return ans, nil
			}
			return fmt.Sprintf("User is at %s (%s): asked on screen. %s", p.at(), why, ans), err
		}
		if !p.elsewhere() { // the island is this computer's
			_, _, _ = s.orbit.island(ctx, s.title(""), s.title(a.Title), clip(a.Message, 160), 12)
		}
		res, quiet, err := s.orbit.notify(ctx, s.title(""), s.title(a.Title), clip(a.Message, 300), "all")
		if err != nil {
			return "", err
		}
		if quiet {
			return res, nil
		}
		if p.elsewhere() {
			return fmt.Sprintf("User is at %s (%s): notified there. %s", p.at(), why, res), nil
		}
		if strings.HasPrefix(res, dndHere) {
			return fmt.Sprintf("User is at %s (%s): shown on the island. %s", p.at(), why, res), nil
		}
		return fmt.Sprintf("User is at %s (%s): shown on the island and notified. %s", p.at(), why, res), nil
	}
	q, opts := a.Question, a.Options
	news := q == ""
	if news { // news while away: a normal call carries it, one tap to acknowledge (Orbit's news lane)
		q, opts = clip(a.Message, 300), []string{"OK"}
	}
	reason := a.Reason
	if reason == "" {
		reason = "You're away from your PC"
	}
	details := a.Details
	if a.Question != "" {
		details = joinNonEmpty(a.Message, a.Details)
	}
	ans, called, err := s.call(ctx, callArgs{Question: q, Details: details, Options: opts, Reason: reason, form: form}, news)
	if err != nil {
		return "", err
	}
	if !called {
		return fmt.Sprintf("User is away from the PC (%s). %s", why, ans), nil
	}
	return fmt.Sprintf("User is away from the PC (%s): called their phone. %s", why, ans), nil
}

func joinNonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}
