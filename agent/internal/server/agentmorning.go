// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// The Morning card (docs/PROTOCOL.md 63): once a day, when the user is first back at this PC or a phone after the
// agents' quiet hours, one card says what agents finished in them, what failed and what waits for an answer. Every
// line opens its item. It takes the place of the count card (agentQuietEnd) at the end of quiet hours; after a pause
// or gaming mode the count card stays. Nothing happened: no card. It is built here from the Agent inbox and the agent
// sessions; nothing is asked of an AI and nothing leaves the user's devices.
//
// The inbox is on disk, the sessions are not, so what sessions came to in the quiet hours is noted in
// agent-morning.json next to it, with the hours the card covers and whether it was shown: a restart neither loses the
// card nor shows it twice.

const (
	morningTickEvery = time.Minute
	morningBack      = time.Minute     // input this recent: the user is at this PC
	morningPhone     = 2 * time.Minute // a poll with the screen on this recent: the phone is in use
	morningShown     = 2 * time.Minute // how long the island keeps the card
	morningWaits     = 2 * time.Hour   // … on a PC that can't tell whether anyone is there
	morningKeep      = 7 * 24 * time.Hour
	morningLines     = 20 // lines kept on a card
	morningOnPhone   = 6  // … and sent to a phone
	morningID        = "morning"
	morningCardID    = "agent:" + morningID
)

// The kinds of a line, in the order they show.
const (
	morningWaiting  = "waiting"  // an open question
	morningFailed   = "failed"   // an error or a warning, a session that stopped with an error
	morningMissed   = "missed"   // a question nobody answered in time
	morningFinished = "finished" // a report, good news, a session that finished
)

var morningOrder = []string{morningWaiting, morningFailed, morningMissed, morningFinished}

// morningLine is one line of the card. ID is its message; a session's line has Session instead.
type morningLine struct {
	Kind    string     `json:"kind"`
	ID      string     `json:"id,omitempty"`
	Session string     `json:"session,omitempty"`
	Agent   string     `json:"agent"`
	Title   string     `json:"title"`
	Project string     `json:"project,omitempty"`
	At      time.Time  `json:"at"`
	Open    *AgentOpen `json:"open,omitempty"` // a session's chat, when its app can be opened
}

// morningCard is today's card.
type morningCard struct {
	Title  string        `json:"title"`
	Lines  []morningLine `json:"lines"`
	At     time.Time     `json:"at"`
	PC     bool          `json:"pc,omitempty"`     // it was shown here
	Phones []string      `json:"phones,omitempty"` // it was sent to these
	Told   []string      `json:"told,omitempty"`   // … and still shows on these
	Seen   bool          `json:"seen,omitempty"`   // seen somewhere: it isn't shown on another device any more
	Closed bool          `json:"closed,omitempty"` // put away: the inbox doesn't list it either
}

// morningFile is what agent-morning.json holds.
type morningFile struct {
	Start    time.Time     `json:"start,omitzero"` // the latest quiet hours began
	From     time.Time     `json:"from,omitzero"`  // the card tells from here: Start, or earlier hours nobody came back after
	To       time.Time     `json:"to,omitzero"`    // they end (or ended)
	Done     bool          `json:"done,omitempty"` // told, or there was nothing to tell
	Day      string        `json:"day,omitempty"`  // the local day of the last card
	Sessions []morningLine `json:"sessions,omitempty"`
	Card     *morningCard  `json:"card,omitempty"`
}

type morningState struct {
	mu     sync.Mutex // taken before amsg.mu and live.mu, never while one of them is held
	loaded bool
	f      morningFile
	saved  string
}

func (s *Server) morningPath() string {
	return filepath.Join(filepath.Dir(s.agentPath()), "agent-morning.json")
}

// morningLocked loads the file once; the caller unlocks. It is written when the caller changed it.
func (s *Server) morningLocked() (f *morningFile, unlock func()) {
	st := &s.amsg.morning
	st.mu.Lock()
	if !st.loaded {
		st.loaded = true
		if b, err := os.ReadFile(s.morningPath()); err == nil && json.Unmarshal(b, &st.f) == nil {
			st.saved = string(b)
		}
	}
	return &st.f, func() {
		defer st.mu.Unlock()
		b, _ := json.Marshal(st.f)
		if string(b) == st.saved || st.saved == "" && string(b) == "{}" {
			return
		}
		if err := config.WriteAtomic(s.morningPath(), b); err != nil {
			logf("agents: can't save the Morning card: %v", err)
			return
		}
		st.saved = string(b)
	}
}

func (s *Server) watchMorning(ctx context.Context) {
	t := time.NewTicker(morningTickEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.morningTick()
		}
	}
}

// morningRoll brings the hours up to date: new quiet hours begin, or their end moved. It answers whether now is in
// the quiet hours. Yesterday's card goes when new hours begin; what it never got to tell stays for the next one.
func (s *Server) morningRoll(f *morningFile, now time.Time) (inHours bool) {
	q := s.cfg.Get().Agents.Quiet
	start, end, in := q.Window(now)
	if !in {
		if now.Before(f.To) { // the hours were changed or switched off while they ran
			f.To = now
		}
		return false
	}
	if !start.Equal(f.Start) {
		untold := !f.Start.IsZero() && !f.Done && now.Sub(f.From) < morningKeep && f.Day != f.To.In(now.Location()).Format(time.DateOnly)
		if !untold {
			f.From, f.Sessions = start, nil
		}
		f.Start, f.Done = start, false
		if f.Card != nil {
			s.morningTakeBack(f.Card, "")
			f.Card = nil
		}
	}
	f.To = end
	return true
}

// morningOff: the setting is off (or this is the demo).
func (s *Server) morningOff() bool { return s.opt.Demo || s.cfg.Get().Agents.MorningOff }

// morningArm notes that the quiet hours run, so that they are told when they end.
func (s *Server) morningArm() {
	if s.morningOff() {
		return
	}
	f, unlock := s.morningLocked()
	defer unlock()
	s.morningRoll(f, s.opt.Now())
}

// morningOwed: the quiet hours are over and today's card is still to come.
func (s *Server) morningOwed(f *morningFile, now time.Time) bool {
	return !f.Start.IsZero() && !f.Done && !now.Before(f.To) && f.Day != now.Format(time.DateOnly)
}

// morningOwes is morningOwed for agentQuietEnd: the card tells the hushed messages, not the count.
func (s *Server) morningOwes(now time.Time) bool {
	if s.morningOff() {
		return false
	}
	f, unlock := s.morningLocked()
	defer unlock()
	return !s.morningRoll(f, now) && s.morningOwed(f, now)
}

// morningNote notes the sessions that finished, failed or need the user in the quiet hours (or since, while nobody was
// back). One that works again is no longer finished; one that is gone from the list stays noted.
func (s *Server) morningNote(list []AgentSession) {
	if s.morningOff() {
		return
	}
	f, unlock := s.morningLocked()
	defer unlock()
	now := s.opt.Now()
	if !s.morningRoll(f, now) && !s.morningOwed(f, now) {
		return
	}
	for _, x := range list {
		at := slices.IndexFunc(f.Sessions, func(l morningLine) bool { return l.Session == x.ID })
		kind := ""
		switch {
		case x.State == "working" && at >= 0:
			f.Sessions = slices.Delete(f.Sessions, at, at+1)
			continue
		case x.Since.Before(f.From):
			continue
		case x.State == "needs":
			kind = morningWaiting
		case x.State == "done" && strings.HasPrefix(x.Detail, "Stopped"): // how the hook says an error or an abort
			kind = morningFailed
		case x.State == "done":
			kind = morningFinished
		default:
			continue
		}
		l := morningLine{Kind: kind, Session: x.ID, Agent: x.Agent, Project: x.Project, At: x.Since, Open: x.open,
			Title: cmpOrStr(x.Detail, map[string]string{morningWaiting: "Needs you", morningFailed: "Stopped", morningFinished: "Finished"}[kind])}
		if at >= 0 {
			f.Sessions[at] = l
		} else {
			f.Sessions = append(f.Sessions, l)
		}
	}
	if n := len(f.Sessions); n > hookMaxSessions {
		f.Sessions = slices.Delete(f.Sessions, 0, n-hookMaxSessions)
	}
}

// morningBuild is what the card says now: the unread messages of the quiet hours and since, and the sessions no
// message speaks for. Muted agents are left out.
func (s *Server) morningBuild(f *morningFile) []morningLine {
	p := s.cfg.Get().Agents
	var out []morningLine
	spoken := map[string]bool{}
	s.amsg.mu.Lock()
	for _, m := range s.agentLocked().list {
		// a pause that ran into the hours: what it kept quiet is told with them
		if m.Live != "" { // a live call: its words are never written down (agent-morning.json keeps the lines)
			continue
		}
		if m.Created.Before(f.From) && !(m.Quiet && !m.Until.Before(f.To)) {
			continue
		}
		if m.Session != "" {
			spoken[m.Session] = true
		}
		if m.Read || p.IsMuted(m.Agent) || p.IsMuted(s.agentExtName(m.Ext)) {
			continue
		}
		l := morningLine{ID: m.ID, Agent: m.Agent, Title: m.Title, Project: m.Project, At: m.Created}
		switch {
		case m.Kind == "question" && m.State == "open":
			l.Kind = morningWaiting
		case m.Kind == "question" && m.State == "expired":
			l.Kind = morningMissed
		case m.Kind == "question":
			continue
		case m.Level == "error" || m.Level == "warn" && m.Kind == "alert":
			l.Kind = morningFailed
		default:
			l.Kind = morningFinished
		}
		out = append(out, l)
	}
	s.amsg.mu.Unlock()
	for _, l := range f.Sessions {
		ext, _, _ := strings.Cut(l.Session, ":")
		if !spoken[l.Session] && !p.IsMuted(l.Agent) && !p.IsMuted(s.agentExtName(ext)) {
			out = append(out, l)
		}
	}
	slices.SortStableFunc(out, func(a, b morningLine) int {
		if d := slices.Index(morningOrder, a.Kind) - slices.Index(morningOrder, b.Kind); d != 0 {
			return d
		}
		return b.At.Compare(a.At)
	})
	return out
}

// morningTitle: "Overnight: 1 waits for you, 1 failed, 3 finished".
func morningTitle(lines []morningLine, from, to time.Time) string {
	n := map[string]int{}
	for _, l := range lines {
		n[l.Kind]++
	}
	var parts []string
	for _, k := range morningOrder {
		if n[k] == 0 {
			continue
		}
		word := map[string]string{morningWaiting: "wait for you", morningFailed: "failed", morningMissed: "not answered in time", morningFinished: "finished"}[k]
		if k == morningWaiting && n[k] == 1 {
			word = "waits for you"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n[k], word))
	}
	when := "In your quiet hours: "
	if from.In(to.Location()).Format(time.DateOnly) != to.Format(time.DateOnly) {
		when = "Overnight: "
	}
	return when + strings.Join(parts, ", ")
}

// morningTick shows the card once the quiet hours are over and the user is back: here when there is input on this PC,
// else on the phone in use. A card a phone has and nobody looked at shows here when the user comes to the PC (and
// leaves the phone); once seen it shows nowhere else.
func (s *Server) morningTick() {
	if s.opt.Demo {
		return
	}
	now := s.opt.Now()
	f, unlock := s.morningLocked()
	if s.cfg.Get().Agents.MorningOff {
		if f.Card != nil {
			s.morningTakeBack(f.Card, "")
		}
		*f = morningFile{Day: f.Day}
		unlock()
		return
	}
	if s.morningRoll(f, now) || s.paused() {
		unlock()
		return
	}
	owed := s.morningOwed(f, now)
	if !owed && (f.Card == nil || f.Card.Seen) {
		unlock()
		return
	}
	if hushed, _, _ := s.agentHush("", "", now); hushed { // a pause or a game still runs: after it
		unlock()
		return
	}
	idle := s.userIdle()
	unsure := s.opt.UserIdle == nil || idle == 0 // no idle time on this system: the card just waits here
	here := !unsure && idle < morningBack && !now.Add(-idle).Before(f.To)
	c := f.Card
	if c == nil {
		c = &morningCard{}
	}
	var phones []string
	if !here && len(c.Phones) == 0 {
		phones = s.morningPhones(f.To, now)
	}
	pc := (here || unsure) && !c.PC
	if !pc && len(phones) == 0 {
		unlock()
		return
	}
	lines := s.morningBuild(f)
	if len(lines) == 0 { // nothing happened, or it was all read
		f.Done, f.Day, f.Sessions = true, now.Format(time.DateOnly), nil
		s.morningTakeBack(c, "")
		if f.Card != nil {
			c.Seen = true
		}
		unlock()
		return
	}
	c.Title = morningTitle(lines, f.From.In(now.Location()), f.To.In(now.Location()))
	c.Lines, c.At = lines[:min(len(lines), morningLines)], now.UTC()
	f.Card, f.Done, f.Day = c, true, now.Format(time.DateOnly)
	if pc {
		c.PC = true
		if here { // in front of the user: seen
			c.Seen = true
			s.morningTakeBack(c, "")
		}
	}
	if len(phones) > 0 {
		c.Phones, c.Told = phones, slices.Clone(phones)
	}
	shown := *c
	unlock()
	if pc {
		s.morningShow(shown, here)
	}
	next := s.cfg.Get().Agents.Quiet.NextStart(now) // a phone drops it then
	for _, id := range phones {
		s.send(s.newMsg(model.MsgAgentMorning, id, map[string]any{"pc": s.cfg.ID(), "pcName": s.cfg.Name(), "title": shown.Title,
			"lines": shown.Lines[:min(len(shown.Lines), morningOnPhone)], "total": len(lines), "until": next.UTC()}))
	}
	logf("agents: Morning card, %d lines (here %v, phones %d)", len(lines), pc, len(phones))
}

// morningPhones are the phones in use right now: their screen was on at a poll after the quiet hours. An app that
// doesn't say (an iPhone's, an older one) gets no card.
func (s *Server) morningPhones(since, now time.Time) []string {
	p, unlock := s.presenceLocked()
	defer unlock()
	var out []string
	for _, d := range s.phones() {
		if r, ok := p.inbox[d.ID]; ok && r.Screen && !r.At.Before(since) && now.Sub(r.At) < morningPhone {
			out = append(out, d.ID)
		}
	}
	return out
}

// morningTakeBack removes c from the phones that still show it, but keep. The morning lock is held.
func (s *Server) morningTakeBack(c *morningCard, keep string) {
	var left []string
	for _, id := range c.Told {
		if id == keep {
			left = append(left, id)
			continue
		}
		s.send(s.newMsg(model.MsgAgentMorningEnd, id, map[string]string{"pc": s.cfg.ID()}))
	}
	c.Told = left
}

// morningShow puts the card on this PC: the island, and a notification unless Do Not Disturb is on. Its buttons open
// the first lines; Open shows them all on top of the Agent inbox.
func (s *Server) morningShow(c morningCard, here bool) {
	var names []string
	card := platform.IslandCard{ID: morningCardID, Kind: "info", Icon: "sparkles", Title: c.Title, Sticky: true,
		Until: time.Now().Add(morningShown)} // the island's clock
	if !here {
		card.Until = time.Now().Add(morningWaits)
	}
	for i, l := range c.Lines {
		if i < 3 {
			card.Buttons = append(card.Buttons, platform.IslandButton{ID: fmt.Sprintf("l%d", i), Label: clip(l.Title, 28)})
		}
		if n := l.Agent; !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	if len(names) > 3 {
		names = append(names[:3], "…")
	}
	card.Text = strings.Join(names, ", ")
	card.Buttons = append(card.Buttons, platform.IslandButton{ID: "open", Label: "Open", Primary: true})
	if !s.dndOn() {
		s.notify(platform.Note{Title: c.Title, Text: card.Text, Args: platform.ToastPrefix + morningCardID})
	}
	s.ShowCard(card, func(b string) {
		s.morningSeen(nil, "")
		var i int
		switch _, err := fmt.Sscanf(b, "l%d", &i); {
		case b == "open":
			s.agentOpen(morningID)
		case err == nil && i < len(c.Lines):
			s.morningOpen(c.Lines[i])
		}
	})
}

// morningOpen opens one line's item here: its message, or a session's chat in its app; without one, the inbox.
func (s *Server) morningOpen(l morningLine) {
	if l.ID != "" {
		s.agentOpen(l.ID)
		return
	}
	if l.Open != nil {
		if _, err := s.openAgentApp(l.Open); err == nil {
			return
		}
	}
	s.agentOpen(morningID)
}

// morningSeen: the user looked at the card on some device: messages ids were opened there (none = all, or the card
// itself). It leaves the other devices. by is the phone they used: its notification stays while a line is unread.
func (s *Server) morningSeen(ids []string, by string) {
	f, unlock := s.morningLocked()
	defer unlock()
	c := f.Card
	if c == nil || len(ids) > 0 && !slices.ContainsFunc(c.Lines, func(l morningLine) bool { return l.ID != "" && slices.Contains(ids, l.ID) }) {
		return
	}
	c.Seen = true
	if len(ids) == 0 || !s.morningUnread(c) {
		by = ""
	}
	s.morningTakeBack(c, by)
	s.HideCard(morningCardID)
}

// morningUnread: a message of c is still unread.
func (s *Server) morningUnread(c *morningCard) bool {
	s.amsg.mu.Lock()
	defer s.amsg.mu.Unlock()
	s.agentLocked()
	return slices.ContainsFunc(c.Lines, func(l morningLine) bool {
		m := s.agentFind(l.ID)
		return l.ID != "" && m != nil && !m.Read
	})
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/agent/morning", s.dev(auth.PermNotify, s.morningGet))
		s.mux.Handle("POST /api/agent/morning/seen", s.dev(auth.PermNotify, s.morningSeenPost))
	})
}

// morningGet: GET /api/agent/morning → {title, at, lines}, today's card for the top of the Agent inbox; no lines once
// it was put away or when there is none.
func (s *Server) morningGet(w http.ResponseWriter, _ *http.Request) {
	f, unlock := s.morningLocked()
	defer unlock()
	c := f.Card
	if c == nil || c.Closed || s.cfg.Get().Agents.MorningOff {
		writeJSON(w, http.StatusOK, map[string]any{"lines": []morningLine{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"title": c.Title, "at": c.At, "lines": c.Lines})
}

// morningSeenPost: POST /api/agent/morning/seen {ids?, close?}: the user opened or swiped the card away, or opened its
// messages ids; close puts it away in the Agent inbox too.
func (s *Server) morningSeenPost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs   []string `json:"ids"`
		Close bool     `json:"close"`
	}
	if !decode(w, r, &in) {
		return
	}
	s.morningSeen(in.IDs, peerOf(r).DeviceID)
	if in.Close {
		f, unlock := s.morningLocked()
		if f.Card != nil {
			f.Card.Closed = true
		}
		unlock()
	}
	ok(w)
}
