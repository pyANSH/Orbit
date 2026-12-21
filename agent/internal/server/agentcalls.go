// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"orbit/internal/config"
)

// How often AI agents may call (docs/NOTES.md 6, "Calls"). One budget for every agent together, this PC's and the
// agent machines' (the person's patience is one thing), in three rolling windows that depend on the pace the user
// chose (Settings → AI agents → How often agents may call). A question rings at most twice (a second ring 10 minutes
// or more after the first, still unanswered, the user away), 5 times in alarm mode. News (a message with nothing to
// answer) rings as a normal call at most once every 30 minutes and doesn't use the question budget. The times are
// kept next to the inbox (agent-calls.json), so a restart doesn't reset the budget.

const (
	agentNewsEvery  = 30 * time.Minute // news rings at most this often
	agentRingAgain  = 10 * time.Minute // without alarm mode a question may ring once more after this
	agentRingsMax   = 2                // … so at most this many rings per question
	agentAlarmRings = 5                // in alarm mode, at most this many rings per question
	agentCallDay    = 24 * time.Hour   // the day of the day cap is a rolling one
)

// agentPace is one "How often agents may call" choice: at most burstMax calls in burst, hourMax an hour, dayMax a day.
type agentPace struct {
	burst                     time.Duration
	burstMax, hourMax, dayMax int
}

// agentPaceOf is the pace config.AgentCalls.Pace names (anything else: normal).
func agentPaceOf(p string) agentPace {
	switch p {
	case config.PaceRarely:
		return agentPace{burst: 15 * time.Minute, burstMax: 1, hourMax: 2, dayMax: 6}
	case config.PaceOften:
		return agentPace{burst: 10 * time.Minute, burstMax: 3, hourMax: 8, dayMax: 30}
	}
	return agentPace{burst: 10 * time.Minute, burstMax: 2, hourMax: 4, dayMax: 15}
}

// paceName is the pace as the settings API says it: "rarely", "normal" or "often".
func paceName(p string) string {
	if p == config.PaceRarely || p == config.PaceOften {
		return p
	}
	return "normal"
}

// callRefusal refuses a call: why, in a sentence or two; when the next call is possible (next, and in words: when).
type callRefusal struct {
	why, when string
	next      time.Time
}

func (c callRefusal) Error() string {
	if c.when == "" {
		return c.why
	}
	return c.why + " " + c.when
}

// callQuiet refuses a call because the agent is hushed (quiet time, or muted): the question stays in the inbox.
type callQuiet struct{ msg string }

func (c callQuiet) Error() string { return c.msg }

// nextCallText is when the next call is possible, in the user's local time: "14:32 (in 7 min)". now is this PC's
// local time (s.opt.Now()).
func nextCallText(next, now time.Time) string {
	return untilText(next, now) + " (" + inText(next.Sub(now)) + ")"
}

// inText is a wait in words: "in 7 min", "in 2 h", "in 2 h 5 min" (at least a minute, rounded up).
func inText(d time.Duration) string {
	mins := max(1, int(math.Ceil(d.Minutes())))
	switch {
	case mins < 60:
		return fmt.Sprintf("in %d min", mins)
	case mins%60 == 0:
		return fmt.Sprintf("in %d h", mins/60)
	}
	return fmt.Sprintf("in %d h %d min", mins/60, mins%60)
}

// refusalAt is a refusal that says when the next call is possible: "Next call possible at 14:32 (in 7 min).".
func (s *Server) refusalAt(why string, next time.Time, what string) callRefusal {
	return callRefusal{why: why + ".", when: "Next " + what + " possible at " + nextCallText(next, s.opt.Now()) + ".", next: next}
}

// agentBudgetLocked: may one more call that counts ring at now? The refusal names the limit and the next time one
// may. s.amsg.mu is held.
func (s *Server) agentBudgetLocked(p agentPace, now time.Time) error {
	a := &s.amsg
	a.calls = slices.DeleteFunc(a.calls, func(t time.Time) bool { return now.Sub(t) >= agentCallDay || t.After(now) })
	var why string
	var next time.Time
	for _, w := range []struct {
		span time.Duration
		max  int
		name string
	}{
		{p.burst, p.burstMax, fmt.Sprintf("%s in %d minutes", calls(p.burstMax), int(p.burst.Minutes()))},
		{time.Hour, p.hourMax, calls(p.hourMax) + " an hour"},
		{agentCallDay, p.dayMax, calls(p.dayMax) + " a day"},
	} {
		var in []time.Time // oldest first: a.calls is in the order they rang
		for _, t := range a.calls {
			if now.Sub(t) < w.span {
				in = append(in, t)
			}
		}
		if len(in) < w.max {
			continue
		}
		if at := in[len(in)-w.max].Add(w.span); at.After(next) { // the one that has to drop out of the window first
			why, next = "Call limit reached: Orbithread allows "+w.name+" from all agents together", at
		}
	}
	if why == "" {
		return nil
	}
	return s.refusalAt(why, next, "call")
}

func calls(n int) string {
	if n == 1 {
		return "1 call"
	}
	return fmt.Sprintf("%d calls", n)
}

// agentNewsLocked: may news ring now? s.amsg.mu is held.
func (s *Server) agentNewsLocked(now time.Time) error {
	if last := s.amsg.news; !last.IsZero() && now.Sub(last) < agentNewsEvery && !last.After(now) {
		return s.refusalAt("News rings at most once every 30 minutes", last.Add(agentNewsEvery), "news call")
	}
	return nil
}

// agentRingAgainLocked: may the question m, which rang already, ring once more now? Alarm mode (bypass): every 2
// minutes, 5 rings at most; else once more, 10 minutes or more after the first ring (counted against the budget).
// Either way only while the user is away from this PC (idle < 0: can't tell). s.amsg.mu is held.
func (s *Server) agentRingAgainLocked(m *AgentMsg, c config.AgentCalls, idle time.Duration, now time.Time) error {
	switch {
	case m.News:
		return callRefusal{why: "News rings once."}
	case c.Bypass && m.Rings >= agentAlarmRings:
		return callRefusal{why: fmt.Sprintf("This question rang %d times, the most Orbithread allows.", agentAlarmRings)}
	case !c.Bypass && m.Rings >= agentRingsMax:
		return callRefusal{why: "This question rang twice already, the most Orbithread allows."}
	case c.Bypass && now.Sub(m.RangAt) < agentRecallEvery:
		return s.refusalAt("Too soon: in alarm mode a question rings again every 2 minutes", m.RangAt.Add(agentRecallEvery), "ring")
	case !c.Bypass && now.Sub(m.RangAt) < agentRingAgain:
		return s.refusalAt("Too soon: a question may ring once more, 10 minutes after its first ring", m.RangAt.Add(agentRingAgain), "ring")
	case idle >= 0 && idle < agentAwayAfter:
		return callRefusal{why: "The user is at the computer right now and the question is on their screen."}
	case c.Bypass:
		return nil // alarm mode: the spacing and the cap above are the limit
	}
	return s.agentBudgetLocked(agentPaceOf(c.Pace), now)
}

// agentNoteRingLocked records a ring of m in the budget (agentMarkCallLocked): news in its own lane; a question's
// first ring, and its second without alarm mode, against the budget. again: m rang before. s.amsg.mu is held.
func (s *Server) agentNoteRingLocked(m *AgentMsg, again bool, now time.Time) {
	a := &s.amsg
	switch {
	case m.News:
		a.news = now
	case again && s.cfg.Get().AgentCalls.Bypass:
		return
	default:
		a.calls = append(a.calls, now)
	}
	a.callsDirty = true
}

// ---- kept on disk ------------------------------------------------------------------------------------------------

// agentCallsFile is what agent-calls.json holds: the rings that count (the last day) and the last news call.
type agentCallsFile struct {
	Calls []time.Time `json:"calls,omitempty"`
	News  time.Time   `json:"news,omitzero"`
}

// agentCallsPath sits next to the inbox (agentPath); an older Orbit never had it, which reads as no calls yet.
func (s *Server) agentCallsPath() string {
	return filepath.Join(filepath.Dir(s.agentPath()), "agent-calls.json")
}

// agentCallsLoadLocked reads the call times once, with the inbox (agentLocked). s.amsg.mu is held.
func (s *Server) agentCallsLoadLocked() {
	a := &s.amsg
	a.calls, a.news = nil, time.Time{}
	b, err := os.ReadFile(s.agentCallsPath())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logf("agents: can't read the call times: %v", err)
		}
		return
	}
	var f agentCallsFile
	if json.Unmarshal(b, &f) == nil {
		slices.SortFunc(f.Calls, func(x, y time.Time) int { return x.Compare(y) })
		a.calls, a.news = f.Calls, f.News
	}
}

// agentCallsSaveLocked writes the call times when they changed (agentSaveLocked). s.amsg.mu is held.
func (s *Server) agentCallsSaveLocked() {
	a := &s.amsg
	if !a.callsDirty {
		return
	}
	now := s.now()
	a.calls = slices.DeleteFunc(a.calls, func(t time.Time) bool { return now.Sub(t) >= agentCallDay })
	b, _ := json.Marshal(agentCallsFile{Calls: a.calls, News: a.news})
	if err := config.WriteAtomic(s.agentCallsPath(), b); err != nil {
		logf("agents: can't save the call times: %v", err)
		return
	}
	a.callsDirty = false
}

// agentTrim drops the oldest messages beyond agentMaxKept, never a question that is still open (those expire within
// a day and a half, so the list can't grow for long).
func agentTrim(list []*AgentMsg) []*AgentMsg {
	extra := len(list) - agentMaxKept
	if extra <= 0 {
		return list
	}
	out := make([]*AgentMsg, 0, agentMaxKept)
	for _, m := range list {
		if extra > 0 && !(m.Kind == "question" && m.State == "open") {
			extra--
			continue
		}
		out = append(out, m)
	}
	return out
}
