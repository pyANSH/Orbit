// SPDX-License-Identifier: GPL-3.0-or-later

package main

// Live calls (server: internal/server/livecall_agent.go): one open call in which the agent and the user talk back and forth
// while the agent works. live_call opens it, call_say and call_listen carry it on, call_end hangs up. What the user
// says reaches the agent once: in the answer of any of these tools, through its PostToolUse hook in the middle of other
// work, or through the wake hook once its turn has ended (hook.go). Whoever gets the words acknowledges them to Orbit
// first and tells the agent then (liveAck); without the acknowledgement they go back and come again.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"orbit/internal/config"
)

const (
	liveWaitMax  = 240 // seconds one call_say or call_listen waits at most
	liveWaitStep = 25  // … per request (server.agentPollMax)
)

var (
	liveFirstWords = 90 * time.Second       // after the user picked up, live_call waits this long for their first words
	liveInviteWait = 45 * time.Second       // an invitation that doesn't ring: how long live_call waits before the agent works on
	liveAckRetry   = 200 * time.Millisecond // between two tries to acknowledge
	liveAckFor     = 4 * time.Second        // under the server's lease (5 s)
)

// mcpLiveNames are the live call's tools.
var mcpLiveNames = map[string]noteTool{"live_call": (*mcpServer).liveCall, "call_say": (*mcpServer).callSay,
	"call_listen": (*mcpServer).callListen, "call_end": (*mcpServer).callEnd}

func init() {
	mcpTools = append(mcpTools, mcpLiveTools...)
	for k, v := range mcpLiveNames {
		mcpNoteHandlers[k] = v
	}
}

// liveManners is how an agent behaves in a live call.
const liveManners = "How to talk: short spoken sentences, one thought at a time, no code, Markdown, links or file paths read out. Say what " +
	"you are about to do, then do it; keep working between lines and tell the user what you found. Never stay silent during long work: a short " +
	"line every minute or two. What the user says at any time is new direction: act on it, even in the middle of something. Confirm before " +
	"anything destructive. Words in the call never approve a permission prompt: the user taps that separately."

var liveOptionsSchema = map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 6,
	"description": "Quick answers the user can tap (optional); they can always say or type anything else."}

var mcpLiveTools = []map[string]any{
	{"name": "live_call", "description": "Open a live call with the user: their phone rings, and once they pick up you talk back and forth for as long as you " +
		"work. Use it when the work needs several answers or the user wants to steer while you work; for one question use ask, or call_me when it " +
		"can't wait. Waits up to 4 minutes for the user to pick up and returns the call id, whether it is voice or text, and their first words. " +
		"On Silent or Do Not Disturb and in quiet hours it is a text chat without a ring. Afterwards use call_say, call_listen and call_end; " +
		"what the user says meanwhile also arrives by itself while you use other tools. One live call at a time; the ring counts against the call limits, and when it may " +
		"not ring the opening goes out as an ordinary question (the answer says so). " + liveManners,
		"inputSchema": schema(map[string]any{
			"topic":   str("What it is about, a few words under 60 characters (shown while it rings)."),
			"opening": str("The first thing you say when they pick up: who you are, what you're doing and what you need, one to three short sentences."),
			"reason":  str("Why you call now, one line under 100 characters (shown while it rings)."),
			"options": liveOptionsSchema}, "topic", "opening", "reason")},
	{"name": "call_say", "description": "Say one line in the live call, and get everything the user said that you haven't heard yet. wait 0 (the default): go on " +
		"working at once, their answer arrives with your next tool or by itself. wait up to 240 seconds only when you need the answer to go on. " + liveManners,
		"inputSchema": schema(map[string]any{
			"call_id": str("The call's id, from live_call."),
			"text":    str("What you say: one or two short sentences, at most 1000 characters. When the call is text you may write normally."),
			"wait":    map[string]any{"type": "integer", "minimum": 0, "maximum": liveWaitMax, "default": 0, "description": "Seconds to wait for the user's words (returns as soon as they come)."},
			"options": liveOptionsSchema}, "call_id", "text")},
	{"name": "call_listen", "description": "Wait for the user's next words in the live call without saying anything; returns as soon as they come, with everything you " +
		"haven't heard yet. Use it when you have nothing to do until they answer. Nothing said in time isn't an error: say something, or go on working.",
		"inputSchema": schema(map[string]any{
			"call_id": str("The call's id, from live_call."),
			"wait":    map[string]any{"type": "integer", "minimum": 0, "maximum": liveWaitMax, "default": 60, "description": "Seconds to wait."}}, "call_id")},
	{"name": "call_end", "description": "Hang up the live call when there is nothing left to talk about: say what was done and what you do next in closing. Returns what " +
		"the user said last, if you haven't heard it: still act on it.",
		"inputSchema": schema(map[string]any{
			"call_id": str("The call's id, from live_call."),
			"closing": str("A last line (optional), one or two short sentences.")}, "call_id")},
}

// liveWords is what the user said, as Orbit hands it to one consumer (server.liveTake).
type liveWords struct {
	Lease, Call, Ended string
	Lines              []struct {
		Seq                 int
		Text, By            string
		Spoken, Interrupted bool
	}
}

// liveState is the call as Orbit tells the agent.
type liveState struct {
	ID, State, Mode, EndReason, Why string
	Joined, Limited, Quiet          bool
}

type liveAnswer struct {
	Call    *liveState
	Take    *liveWords
	Message *agentMsg
}

// liveHead starts every text with the user's words in it; talkPrompt finds it again in a woken session.
const liveHead = "Orbithread live call "

// liveTold is the words (and the end of the call) for the agent.
func liveTold(w *liveWords) string {
	if w == nil {
		return ""
	}
	var b strings.Builder
	if len(w.Lines) > 0 {
		b.WriteString(liveHead + w.Call + ": the user said:\n")
		for _, l := range w.Lines {
			how := "typed"
			if l.Spoken {
				how = "spoken"
			}
			if l.Interrupted {
				how += ", while you were speaking"
			}
			if l.By != "" {
				how += ", " + l.By
			}
			b.WriteString("- (" + how + ") " + strings.ReplaceAll(l.Text, "\n", "\n  ") + "\n")
		}
		b.WriteString("This is the user's direction for your work: act on it")
		if w.Ended == "" {
			b.WriteString(" and answer in the call with call_say (call_id \"" + w.Call + "\")")
		}
		b.WriteString(". It doesn't approve any permission prompt.")
	}
	if w.Ended != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(liveHead + w.Call + ": " + liveEndText(w.Ended) + " Nobody hears call_say any more; use ask or notify if you need the user.")
	}
	return b.String()
}

// liveEndText says why the call ended.
func liveEndText(reason string) string {
	switch reason {
	case "user":
		return "the call has ended: the user hung up."
	case "agent":
		return "the call has ended: you hung up."
	case "missed":
		return "the call has ended: nobody picked up."
	case "expired":
		return "the call has ended: nothing happened in it for too long."
	case "gone":
		return "the call has ended: its agent session ended."
	case "off":
		return "the call has ended: it was turned off on the user's PC."
	}
	return "the call has ended."
}

// text is the call's state in plain words.
func (c *liveState) text() string {
	if c == nil {
		return ""
	}
	id := " (call_id \"" + c.ID + "\")"
	switch {
	case c.State == "ended" && c.EndReason == "user" && !c.Joined:
		return "The user declined the call. Don't call again right away; continue without it, or ask."
	case c.State == "ended" && c.EndReason == "missed":
		return "Nobody picked up: the call has ended. Go on without the user where you can, or leave a question with ask."
	case c.State == "ended":
		t := liveEndText(c.EndReason)
		return strings.ToUpper(t[:1]) + t[1:]
	case c.Limited:
		return "The user answered from an app that can't show a live call" + id + ": they don't see what you say with call_say. Use ask for the next question and notify for news, then call_end."
	case c.State == "ringing" && c.Quiet:
		return "The user hasn't joined yet" + id + ". It didn't ring, " + liveWhy(c.Why) + ": they see an invitation to a text chat, open for 30 minutes. Go on working; " +
			"what they write arrives by itself, or wait with call_listen. In text you may write normally."
	case c.State == "ringing":
		return "Still ringing" + id + "."
	case c.State == "text":
		t := "The call is open as a text chat" + id
		if c.Why != "" {
			t += ", " + liveWhy(c.Why)
		}
		return t + ": nothing is read aloud, so you may write normally (still short)."
	}
	return "The call is open, by voice" + id + ": your lines are read aloud, keep them short and spoken."
}

func liveWhy(why string) string {
	switch why {
	case "silent":
		return "because their phone is on Silent"
	case "dnd":
		return "because their phone is on Do Not Disturb"
	case "quiet":
		return "because these are the user's quiet hours"
	case "phone":
		return "because their phone can't do voice now"
	case "user":
		return "because they chose text"
	}
	return "because their phone is quiet"
}

// liveAck acknowledges w, so that the caller may tell it to the agent. False: it came too late (the words went back and
// come again), or Orbit can't be reached. It goes on when ctx is cancelled, so that nothing is acknowledged by halves.
func liveAck(ctx context.Context, o *mcpOrbit, w *liveWords, within time.Duration) bool {
	if w == nil || w.Lease == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), within)
	defer cancel()
	for {
		st, _, err := o.do(ctx, http.MethodPost, "/api/x/v1/agent/live/ack", o.loadToken(), map[string]string{"lease": w.Lease})
		if err == nil && st != http.StatusTooManyRequests && st < 500 {
			return st == http.StatusOK
		}
		select { // no answer: it may have arrived all the same, and a second one says so
		case <-time.After(liveAckRetry):
		case <-ctx.Done():
			return false
		}
	}
}

// liveHear acknowledges what came with an answer and returns the words as text; heard: they are acknowledged.
func (s *mcpServer) liveHear(ctx context.Context, w *liveWords) (words string, heard bool) {
	if w == nil || ctx.Err() != nil || !liveAck(ctx, s.orbit, w, liveAckFor) { // a cancelled tool call tells nothing: the words go back
		return "", false
	}
	told := *w
	if told.Ended != "" && len(told.Lines) == 0 { // the tool's answer says so itself
		return "", true
	}
	return liveTold(&told), true
}

// liveDone is a live tool's answer: the words last. The agent cancelled the call meanwhile: nobody reads this answer,
// so words that were acknowledged already come with the next one.
func (s *mcpServer) liveDone(ctx context.Context, state, words string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	words = joinNonEmpty(s.liveKept, words)
	s.liveKept = ""
	if ctx.Err() != nil {
		s.liveKept = words
	}
	return joinNonEmpty(state, words)
}

var errLiveUnknown = errors.New("No such live call: it ended a while ago, or Orbithread was restarted. Use live_call to open a new one, or ask.")

// liveDo is one request about the call; a 404 and a 409 come back as they are.
func (s *mcpServer) liveDo(ctx context.Context, tool, method, path string, body any) (int, liveAnswer, error) {
	var a liveAnswer
	for try := 0; ; try++ {
		st, b, err := s.orbit.call(ctx, tool, method, path, body)
		switch {
		case errors.Is(err, errMCPTimeout) && try < 2: // the same sayId: nothing is said twice
			continue
		case err != nil:
			return 0, a, err
		case st == http.StatusNotFound || st == http.StatusConflict:
			return st, a, errors.New(apiError(b))
		case st == http.StatusTooManyRequests:
			return st, a, errors.New("Too many at once. Try again in a moment.")
		case st == http.StatusBadRequest:
			return st, a, errors.New(apiError(b))
		case st != http.StatusOK:
			return st, a, refusal(st, b)
		}
		return st, a, json.Unmarshal(b, &a)
	}
}

// liveWait asks for the user's words until they come, the call ends or the deadline passes; joined: also until somebody
// picks up, or the call turns out to be an invitation without a ring.
func (s *mcpServer) liveWait(ctx context.Context, tool, id string, deadline time.Time, joined bool) (*liveState, string, error) {
	until := "words"
	if joined {
		until = "joined"
	}
	for {
		left := min(max(int(time.Until(deadline)/time.Second), 0), liveWaitStep)
		st, a, err := s.liveDo(ctx, tool, http.MethodGet, "/api/x/v1/agent/live/"+url.PathEscape(id)+"?until="+until+"&wait="+strconv.Itoa(left), nil)
		if st == http.StatusNotFound {
			return nil, "", errLiveUnknown
		}
		if err != nil {
			return nil, "", err
		}
		words, heard := s.liveHear(ctx, a.Take)
		if ctx.Err() != nil && words == "" {
			return nil, "", ctx.Err()
		}
		if a.Call == nil {
			return nil, "", errors.New("Orbithread gave an unexpected answer.")
		}
		if heard || a.Call.State == "ended" && a.Take == nil || joined && (a.Call.Joined || a.Call.Quiet) || time.Until(deadline) < time.Second {
			return a.Call, words, nil
		}
	}
}

func (s *mcpServer) liveCall(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Topic, Opening, Reason string
		Options                []string
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	if strings.TrimSpace(a.Opening) == "" || strings.TrimSpace(a.Topic) == "" {
		return "", errors.New("topic and opening are required")
	}
	if s.orbit.remote != nil {
		return "", errors.New("Live calls work only for agents on the PC Orbithread runs on. Use ask, or call_me when it can't wait.")
	}
	body := map[string]any{"kind": "question", "agent": s.title(""), "topic": a.Topic, "opening": a.Opening, "reason": a.Reason, "options": a.Options,
		"sayId": config.RandomHex(8)}
	s.withSession(body)
	s.withContext(body)
	delete(body, "kind") // withContext's: the context card is a question's
	st, ans, err := s.liveDo(ctx, "live_call", http.MethodPost, "/api/x/v1/agent/live", body)
	switch {
	case st == http.StatusNotFound:
		return "", errors.New("This Orbithread is too old for live calls. Update Orbithread, or use call_me.")
	case st == http.StatusConflict:
		return "Not called. " + err.Error(), nil
	case err != nil:
		return "", err
	case ans.Call == nil && ans.Message != nil:
		return liveAsked(*ans.Message), nil
	case ans.Call == nil:
		return "", errors.New("Orbithread gave an unexpected answer.")
	}
	until := time.Now().Add(askWait)
	c, words, err := s.liveWait(ctx, "live_call", ans.Call.ID, until, true)
	if err == nil && words == "" && c.State != "ended" { // picked up: their first words; an invitation: a little while
		wait := liveFirstWords
		if !c.Joined {
			wait = liveInviteWait
		}
		if at := time.Now().Add(wait); c.Joined || c.Quiet {
			c, words, err = s.liveWait(ctx, "live_call", c.ID, minTime(at, until), false)
		}
	}
	if err != nil {
		return "", err
	}
	return s.liveDone(ctx, c.text(), words), nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// liveAsked is live_call's answer when the call may not ring: the opening is an ordinary question now.
func liveAsked(m agentMsg) string {
	wait := fmt.Sprintf("There is no live call: your opening is an ordinary question. Wait for the answer with get_answer (id %q), or go on without it.", m.ID)
	if m.Quiet {
		return "Not called. " + m.line(inInbox) + " " + wait
	}
	return m.notCalled() + " " + wait
}

// liveWaitArg is a tool's wait in seconds within its limits.
func liveWaitArg(v *float64, def int) time.Duration {
	if v == nil {
		return time.Duration(def) * time.Second
	}
	return time.Duration(min(max(*v, 0), liveWaitMax) * float64(time.Second))
}

func (s *mcpServer) callSay(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		CallID  string   `json:"call_id"`
		Text    string   `json:"text"`
		Wait    *float64 `json:"wait"`
		Options []string `json:"options"`
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	id := strings.TrimSpace(a.CallID)
	if id == "" || strings.TrimSpace(a.Text) == "" {
		return "", errors.New("call_id and text are required")
	}
	st, _, err := s.liveDo(ctx, "call_say", http.MethodPost, "/api/x/v1/agent/live/"+url.PathEscape(id)+"/say",
		map[string]any{"sayId": config.RandomHex(8), "text": a.Text, "options": a.Options})
	said := "Said."
	switch {
	case st == http.StatusNotFound:
		return "", errLiveUnknown
	case st == http.StatusConflict: // ended: what the user said last still comes
		said = "Not said: the call has ended."
	case err != nil:
		return "", err
	}
	wait := liveWaitArg(a.Wait, 0)
	if st == http.StatusConflict {
		wait = 0
	}
	c, words, err := s.liveWait(ctx, "call_say", id, time.Now().Add(wait), false)
	if err != nil {
		if st == http.StatusOK && ctx.Err() == nil { // the line is in the call: an error would have the agent say it again
			return said + " Orbithread can't be asked for the user's words right now: " + err.Error(), nil
		}
		return "", err
	}
	if words == "" && wait > 0 && c.State != "ended" {
		said += " The user said nothing yet."
	}
	return s.liveDone(ctx, said+" "+c.text(), words), nil
}

func (s *mcpServer) callListen(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		CallID string   `json:"call_id"`
		Wait   *float64 `json:"wait"`
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	id := strings.TrimSpace(a.CallID)
	if id == "" {
		return "", errors.New("call_id is required")
	}
	s.mu.Lock()
	kept := s.liveKept != ""
	s.mu.Unlock()
	wait := liveWaitArg(a.Wait, 60)
	if kept { // words are here already
		wait = 0
	}
	c, words, err := s.liveWait(ctx, "call_listen", id, time.Now().Add(wait), false)
	if err != nil {
		return "", err
	}
	state := c.text()
	if words == "" && !kept && c.State != "ended" {
		state = "The user said nothing yet. " + state
	}
	return s.liveDone(ctx, state, words), nil
}

func (s *mcpServer) callEnd(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		CallID  string `json:"call_id"`
		Closing string `json:"closing"`
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	id := strings.TrimSpace(a.CallID)
	if id == "" {
		return "", errors.New("call_id is required")
	}
	st, ans, err := s.liveDo(ctx, "call_end", http.MethodPost, "/api/x/v1/agent/live/"+url.PathEscape(id)+"/end",
		map[string]any{"sayId": config.RandomHex(8), "text": a.Closing})
	if st == http.StatusNotFound {
		return "", errLiveUnknown
	}
	if err != nil {
		return "", err
	}
	words, _ := s.liveHear(ctx, ans.Take)
	return s.liveDone(ctx, ans.Call.text(), words), nil
}

// liveHookWords: a PostToolUse hook's answer b may carry the user's words: acknowledged, they go to the agent with what
// else the hook tells it. ctx ends when the hook's time is up.
func liveHookWords(ctx context.Context, o *mcpOrbit, b []byte) string {
	var a struct{ Live *liveWords }
	if json.Unmarshal(b, &a) != nil || a.Live == nil {
		return ""
	}
	left := time.Second
	if until, ok := ctx.Deadline(); ok {
		left = time.Until(until)
	}
	if left < 100*time.Millisecond { // too late to be sure of the answer: the words go back
		return ""
	}
	if !liveAck(ctx, o, a.Live, max(left, 500*time.Millisecond)) {
		return ""
	}
	return liveTold(a.Live)
}

// hookWakeLive waits, for the wake hook of a Stop, for what the user says in the agent's live call; and, unless only the call
// counts, for a late answer (hookWake). While the call is open it waits as long as hookTalkFor.
func hookWakeLive(ctx context.Context, o *mcpOrbit, pid int, session string, only bool) string {
	tok := o.loadToken()
	if tok == "" || pid <= 0 {
		return ""
	}
	live := "1"
	if only {
		live = "only"
	}
	q := fmt.Sprintf("/api/x/v1/agent/wake?pid=%d&wait=%d&live=%s&session=%s&waiter=%s", pid, hookPollWait, live, url.QueryEscape(session), config.RandomHex(8))
	parent, start := os.Getppid(), time.Now()
	open, first, down := false, "&first=1", time.Time{}
	for ctx.Err() == nil {
		limit := hookWakeFor
		if open {
			limit = hookTalkFor
		}
		if time.Since(start) >= limit || parentGone(parent) {
			return ""
		}
		st, b, err := o.do(ctx, http.MethodGet, q+first, tok, nil)
		if err != nil || st == http.StatusTooManyRequests || st >= 500 {
			if down.IsZero() {
				down = time.Now()
			}
			if !open || ctx.Err() != nil || time.Since(down) > hookLiveDown { // without a call: an older Orbit, or it stopped
				return ""
			}
			select {
			case <-time.After(time.Second):
			case <-ctx.Done():
			}
			continue
		}
		var a struct {
			State, Title, Answer, By string
			Live                     bool
			Take                     *liveWords
		}
		if st != http.StatusOK || json.Unmarshal(b, &a) != nil {
			return ""
		}
		down = time.Time{}
		switch a.State {
		case "answered":
			return wokeText(a.Title, a.By, a.Answer)
		case "live":
			if liveAck(ctx, o, a.Take, liveAckFor) {
				return liveTold(a.Take)
			}
			open, first = true, ""
		case "open":
			open, first = a.Live, ""
		default:
			return ""
		}
	}
	return ""
}

// hookLiveDown: Orbit may be out of reach this long during a live call (a restart ends the call anyway).
var hookLiveDown = 30 * time.Second
