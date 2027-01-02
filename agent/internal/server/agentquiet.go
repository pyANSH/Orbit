// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// When agents stay quiet (docs/NOTES.md 6): the user's quiet hours, a pause, gaming mode, and muted agents. A hushed message is
// kept in the Agent inbox and shown nowhere: no toast, no island card, no full page, nothing on other devices.
// When the quiet time ends, one card says how many are waiting.

// agentInbox is the "message" a toast or card opens to show the inbox: the dashboard opens the inbox for an id it
// doesn't know (web/ui App.svelte).
const agentInbox = "inbox"

// agentHush: is an agent kept quiet right now? Muted (by the name it shows or the connection's, "Orbit MCP") has no end, so
// until is zero; otherwise it is the agents' quiet time and until is when that ends. why says it in a few words
// for the agent. now is this PC's local time (s.opt.Now()): the hours are wall-clock times.
func (s *Server) agentHush(agentName, extName string, now time.Time) (hushed bool, why string, until time.Time) {
	hushed, why, _, until = s.agentHushWhy(agentName, extName, now)
	return hushed, why, until
}

// Why agentHushWhy keeps an agent quiet: the reason an agent is told (okQuiet "reason").
const (
	hushOff    = "off"    // Orbit is off until the user turns it on
	hushMuted  = "muted"  // the agent (or its machine) is muted
	hushGaming = "gaming" // gaming mode, switched on until a time
	hushGame   = "game"   // a full-screen game is running (gaming mode's auto switch)
	hushPaused = "paused" // the user paused agents until a time
	hushQuiet  = "quiet"  // quiet hours
)

// agentHushWhy is agentHush with the reason as one of the hush* words ("" when not hushed). An agent machine on
// which a muted agent name was seen is muted as a whole: the name is the agent's own words, the machine is what
// Orbit knows, so a muted agent there can't get through under a new name. This PC's own connection is shared by
// every agent on it and isn't muted that way (a hook session keeps its first name instead, agenthook.go).
func (s *Server) agentHushWhy(agentName, extName string, now time.Time) (hushed bool, why, reason string, until time.Time) {
	c := s.cfg.Get()
	if c.Privacy.Off { // Orbit off until turned on (PROTOCOL 48.2): kept in the inbox, nothing shows anywhere
		return true, "Orbithread is off on " + nonEmpty(c.Name, "the user's PC") + " until the user turns it on", hushOff, time.Time{}
	}
	p := c.Agents
	for _, n := range []string{agentName, extName} {
		if p.IsMuted(n) {
			return true, n + " is muted in Orbithread", hushMuted, time.Time{}
		}
	}
	if n := s.agentSeen(agentName, extName, p); n != "" {
		return true, n + " on " + extName + " is muted in Orbithread", hushMuted, time.Time{}
	}
	if p.Gaming.On(now) {
		return true, "Gaming mode until " + untilText(*p.Gaming.Until, now), hushGaming, *p.Gaming.Until
	}
	if p.Gaming.Auto && s.gameAuto() {
		return true, "The user is playing a game (gaming mode)", hushGame, now.Add(gameRecheck) // looked at again then
	}
	if !p.Quiet.Active(now) {
		return false, "", "", time.Time{}
	}
	until = p.Quiet.Ends(now)
	what, reason := "Quiet hours", hushQuiet
	if p.Quiet.Paused(now) && until.Equal(*p.Quiet.Until) {
		what, reason = "Agents are paused", hushPaused
	}
	return true, what + " until " + untilText(until, now), reason, until
}

// agentSeenMax bounds the names remembered for one agent machine.
const agentSeenMax = 20

// agentSeen remembers that agentName came through the agent machine called extName, and returns a muted agent
// name seen on that machine ("" for none, and always for this PC's own connection or an unknown caller).
func (s *Server) agentSeen(agentName, extName string, p config.AgentPrefs) string {
	if extName == "" || extName == linkName || agentName == "" {
		return ""
	}
	if !slices.ContainsFunc(s.cfg.Get().RemoteAgents, func(a config.RemoteAgent) bool { return a.Name == extName }) {
		return ""
	}
	l := &s.amsg.live
	l.seenMu.Lock()
	defer l.seenMu.Unlock()
	if l.seen == nil {
		l.seen = map[string][]string{}
	}
	names := l.seen[extName]
	if !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, agentName) }) {
		names = append(names, agentName)
		if len(names) > agentSeenMax {
			names = names[len(names)-agentSeenMax:]
		}
		l.seen[extName] = names
	}
	for _, n := range names {
		if p.IsMuted(n) {
			return n
		}
	}
	return ""
}

// gameRecheck: how often a quiet time from a running game is looked at again.
const gameRecheck = time.Minute

// gamingNow: gaming mode is on right now (by hand, or a full-screen game while the auto switch is on: held long
// enough and no call or meeting on, gaming.go's gameAutoStep). It takes no lock (callers hold meet.mu).
func (s *Server) gamingNow(p config.AgentPrefs, now time.Time) bool {
	return p.Gaming.On(now) || p.Gaming.Auto && s.gameAuto()
}

// gamingHours is how long gaming mode lasts when it is switched on without a time: Settings' "Turn on for 3 hours",
// a Home shortcut, a phone's pin (PROTOCOL 18.1).
const gamingHours = 3

// setGaming switches gaming mode on by hand for gamingHours, or off. Off ends only the hand-set time: a full-screen
// game still turns it on while the auto switch is on.
func (s *Server) setGaming(on bool) error {
	var until *time.Time
	if on {
		u := s.opt.Now().Add(gamingHours * time.Hour).UTC()
		until = &u
	}
	if _, err := s.cfg.Update(func(c *config.Config) error { c.Agents.Gaming.Until = until; return nil }); err != nil {
		return err
	}
	s.agentQuietEnd() // the quiet time may have ended or moved
	return nil
}

// untilText is until as the user reads a clock: "07:00", with the weekday when it is more than a day away.
func untilText(until, now time.Time) string {
	until = until.In(now.Location())
	if until.Sub(now) < 24*time.Hour {
		return until.Format("15:04")
	}
	return until.Format("Mon 15:04")
}

// okQuiet answers an agent's notify or island call: {"ok":true}, with "quiet" when nothing was shown and
// "until" when that quiet time has an end, and "reason" for it: "quiet", "paused", "gaming" or "game"
// (agentHushWhy); "off" while Orbit is off until turned on (PROTOCOL 48.2); "dnd" when Do Not Disturb kept it from
// popping up on this PC (it is in Orbit's Notifications).
func (s *Server) okQuiet(w http.ResponseWriter, hushed bool, until time.Time, dnd ...bool) {
	out := map[string]any{"ok": true}
	if len(dnd) > 0 && dnd[0] && !hushed {
		out["dnd"] = true
	}
	if hushed {
		out["quiet"] = true
		if !until.IsZero() {
			out["until"] = until.UTC()
			if reason := s.quietReason(); reason != "" {
				out["reason"] = reason
			}
		}
		if s.isOff() {
			out["off"] = true
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// quietReason is why agents are kept quiet right now, for an answer with "until": "quiet", "paused", "gaming" or
// "game" ("" when they aren't, or for a reason without an end).
func (s *Server) quietReason() string {
	switch _, _, reason, _ := s.agentHushWhy("", "", s.opt.Now()); reason {
	case hushQuiet, hushPaused, hushGaming, hushGame:
		return reason
	}
	return ""
}

// agentKeptQuiet remembers a message hushed by the quiet time and arms the one timer for its end.
func (s *Server) agentKeptQuiet(id string, until time.Time) {
	s.morningArm() // the quiet hours have something to tell when they end
	a := &s.amsg
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.hushed) < agentMaxKept {
		a.hushed = append(a.hushed, id)
	}
	if a.quietStop == nil {
		a.quietStop = s.opt.After(until.Sub(s.opt.Now()), s.agentQuietEnd)
	}
}

// agentQuietEnd runs when the quiet time may be over: its timer fired, or the settings changed. Still quiet: it
// waits for the new end. Over: one card and one toast for the hushed messages nobody read yet, unless the Morning card
// tells them (after the quiet hours, once a day: agentmorning.go).
func (s *Server) agentQuietEnd() {
	now := s.opt.Now()
	cfg := s.cfg.Get()
	morning := s.morningOwes(now)
	a := &s.amsg
	a.mu.Lock()
	if a.quietStop != nil {
		a.quietStop()
		a.quietStop = nil
	}
	if len(a.hushed) == 0 {
		a.mu.Unlock()
		return
	}
	if hushed, _, until := s.agentHush("", "", now); hushed && !until.IsZero() { // still quiet: wait for its end
		a.quietStop = s.opt.After(until.Sub(now), s.agentQuietEnd)
		a.mu.Unlock()
		return
	}
	if morning {
		a.hushed = nil
		a.mu.Unlock()
		return
	}
	s.agentLocked()
	n := 0
	var names []string
	for _, id := range a.hushed {
		m := s.agentFind(id)
		if m == nil || m.Read {
			continue
		}
		if cfg.Agents.IsMuted(m.Agent) || cfg.Agents.IsMuted(s.agentExtName(m.Ext)) { // muted since: never counted
			continue
		}
		n++
		if !slices.Contains(names, m.Agent) {
			names = append(names, m.Agent)
		}
	}
	a.hushed = nil
	a.mu.Unlock()
	if n == 0 {
		return
	}
	title := fmt.Sprintf("%d messages from agents while quiet", n)
	if n == 1 {
		title = "1 message from an agent while quiet"
	}
	if len(names) > 3 {
		names = append(names[:3], "…")
	}
	text := strings.Join(names, ", ")
	if !s.dndOn() {
		s.notify(platform.Note{Title: title, Text: text, Args: platform.ToastPrefix + "agent:" + agentInbox})
	}
	s.ShowCard(platform.IslandCard{ID: "agent:quiet", Kind: "info", Icon: "sparkles", Title: title, Text: text,
		Until:   time.Now().Add(30 * time.Second), // the island's clock
		Buttons: []platform.IslandButton{{ID: "open", Label: "Open", Primary: true}}},
		func(b string) {
			if b == "open" {
				s.agentOpen(agentInbox)
			}
		})
	logf("agents: quiet time over, %d unread", n)
}

// agentKnown lists the agents that messaged the user, most recent first: the names Settings offers to mute.
func (s *Server) agentKnown() []string {
	const max = 20
	names := []string{}
	s.amsg.mu.Lock()
	defer s.amsg.mu.Unlock()
	list := s.agentLocked().list
	for i := len(list) - 1; i >= 0 && len(names) < max; i-- {
		n := list[i].Agent
		if n != "" && !slices.ContainsFunc(names, func(k string) bool { return strings.EqualFold(k, n) }) {
			names = append(names, n)
		}
	}
	return names
}

// agentSettings is GET /api/agent/settings: the call rules, the quiet time, the muted agents and what is quiet now.
func (s *Server) agentSettings(c config.Config) map[string]any {
	now := s.opt.Now()
	p := c.Agents
	q := p.Quiet.Normal(now)
	q.From, q.To = cmp.Or(q.From, config.QuietFrom), cmp.Or(q.To, config.QuietTo) // the times the switch would use
	gaming := map[string]any{"auto": p.Gaming.Auto, "on": p.Gaming.On(now)}
	if p.Gaming.On(now) {
		gaming["until"] = p.Gaming.Until.UTC()
	}
	out := map[string]any{"calls": !c.AgentCalls.Off, "priority": !c.AgentCalls.PriorityOff, "bypass": c.AgentCalls.Bypass, "pace": paceName(c.AgentCalls.Pace), "live": !c.AgentCalls.LiveOff,
		"questions": questionsMode(c), "quiet": q, "muted": append([]string{}, p.Muted...),
		"fullPage": p.FullPage, "finishedOnly": p.FinishedOnly, "quietPriority": !p.QuietPriorityOff, "gaming": gaming, "gamingNow": s.gamingNow(p, now),
		"quietNow": q.Active(now), "known": s.agentKnown(), "readNotifications": p.ReadNotifications,
		"ladder": ladderView(p.Ladder), "presencePush": !p.PresencePushOff, "morning": !p.MorningOff, "digestAt": digestAtView(c),
		"talk": p.Talk, "content": p.Content}
	if q.Active(now) {
		out["quietUntil"] = q.Ends(now).UTC()
	}
	return out
}

// cleanMuted checks a list of muted agent names: trimmed, each once (whatever its case), within the limits. The
// second result is the 400 message ("" = fine).
func cleanMuted(in []string) ([]string, string) {
	var out []string
	for _, n := range in {
		n = strings.ToValidUTF8(strings.TrimSpace(n), "")
		switch {
		case n == "" || slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, n) }):
			continue
		case utf8.RuneCountInString(n) > config.MaxMutedNameLen:
			return nil, fmt.Sprintf("muted: a name has at most %d characters", config.MaxMutedNameLen)
		}
		out = append(out, n)
	}
	if len(out) > config.MaxMutedAgents {
		return nil, fmt.Sprintf("muted: at most %d agents", config.MaxMutedAgents)
	}
	return out, ""
}
