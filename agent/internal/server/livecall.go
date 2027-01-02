// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Live calls: one open call between an AI agent and the user that lasts while the agent works. The agent opens it
// (livecall_agent.go: Orbit mcp's live_call), a phone rings like for call_me, and from then on both sides say lines
// whenever they like. This file has the call itself; livecall_routes.go what the phones and the dashboard use.
//
// The user's lines wait here until the agent takes them, and each reaches it exactly once: a take leases the lines to
// one consumer (a tool, the PostToolUse hook, the wake hook), which acknowledges the lease before it shows them to
// the agent. A lease nobody acknowledged within liveLeaseFor gives the lines back. While one is out, nobody gets newer
// lines: they stay in order.
//
// A live call never rings as a priority call or an alarm, and nothing said in it answers a permission request: these
// routes never touch a question with a Tool. The words are kept in memory only: the opening is an AgentMsg with Live
// set, which agentSaveLocked leaves out, and the log has ids, states and counts.
//
// Locks: liveCalls.mu is a leaf. It may be taken while s.amsg.mu is held (linkLiveOpen), and while it is held no other
// lock is taken: not s.amsg.mu, s.amsg.live.mu or the talk state's, and nothing is published, sent or logged.

// The states of a live call.
const (
	liveRinging = "ringing"
	liveVoice   = "live" // a phone holds the voice
	liveText    = "text"
	liveEnded   = "ended"
)

// Why a live call ended.
const (
	liveByUser  = "user"    // hung up, or declined
	liveByAgent = "agent"   // call_end
	liveMissed  = "missed"  // nobody joined
	liveExpired = "expired" // nothing happened in it for liveIdleFor, or it took liveMaxFor
	liveGone    = "gone"    // the agent's session ended, or its process is gone
	liveOff     = "off"     // Orbit, AI agents or live calls were turned off
)

const (
	liveRingFor      = 210 * time.Second // then it is missed (live_call waits 4 minutes: it still hears that)
	liveInviteFor    = 30 * time.Minute  // an invitation that doesn't ring stays open this long
	liveIdleFor      = 30 * time.Minute  // without a line, a tool call or a hook event of the agent
	liveMaxFor       = 4 * time.Hour
	liveViewFor      = 10 * time.Minute // an ended call can still be read this long
	liveWordsFor     = 30 * time.Minute // … and what the agent hasn't heard yet can be taken this long
	liveLeaseFor     = 5 * time.Second
	liveMaxAgentLine = 1000 // characters
	liveMaxUserLine  = 4000
	liveMaxUntaken   = 50
	liveMaxLines     = 500
	liveEventLines   = 30 // lines in an event; a client that missed some asks for the call
	liveMaxID        = 64 // characters of a client's line id
)

var (
	liveTickEvery    = 2 * time.Second        // the agent's process, the time limits (0: never by itself, tests)
	livePublishEvery = 500 * time.Millisecond // what the agent does is told at most this often
	livePoll         = time.Second            // a waiting request looks again (leases that ran out)
	livePIDAlive     = platform.PIDAlive      // (tests replace it)
)

// liveCalls is the one open live call, and those that ended a while ago.
type liveCalls struct {
	mu      sync.Mutex
	calls   []*liveCall   // oldest first; at most one hasn't ended
	changed chan struct{} // closed at every change
	loop    bool          // liveLoop runs
	stop    bool          // Orbit is going away
	done    chan struct{}
	nudged  bool // liveRefresh is due
	nudgeAt time.Time
}

// liveLine is one thing said in a call.
type liveLine struct {
	Seq         int       `json:"seq"`
	From        string    `json:"from"` // agent | user
	Text        string    `json:"text"`
	Options     []string  `json:"options,omitempty"`
	By          string    `json:"by,omitempty"` // the device it came from
	Spoken      bool      `json:"spoken,omitempty"`
	Interrupted bool      `json:"interrupted,omitempty"` // said while the agent's voice was speaking
	Heard       bool      `json:"heard,omitempty"`       // a user line: the agent has it
	At          time.Time `json:"at"`
}

type liveLease struct {
	lines []*liveLine
	ended bool // it told the agent that the call ended
	until time.Time
	acked bool
}

type liveDoing struct {
	State string `json:"state"` // working | needs | idle | done
	Tool  string `json:"tool,omitempty"`
	Text  string `json:"text,omitempty"`
}

type livePending struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// liveCall is one live call. All of it is guarded by liveCalls.mu.
type liveCall struct {
	id, agent, topic, reason, device, project, branch, app string

	state, endReason       string
	quiet                  bool   // invited without ringing
	why                    string // … or switched to text: why (silent | dnd | phone | user | quiet)
	limited                bool   // answered from an app that shows no further lines
	voiceBy, voiceName     string
	started, joined, ended time.Time
	expires                time.Time // nobody joined until then: missed
	active                 time.Time // the last line, tool call or hook event
	rev, seq               int
	lines                  []*liveLine
	doing                  *liveDoing
	pending                *livePending

	openID string         // the agent's id of the request that opened it
	said   map[string]int // the agent's line ids
	sent   map[string]int // the clients' line ids, as device + id
	leases map[string]*liveLease
	told   bool   // the agent knows that it ended
	msg    string // the AgentMsg with the opening

	pid     int    // the agent's process (0: not known)
	watch   bool   // it ran when the call was opened: once it doesn't, the agent is gone
	mcpKey  string // the session of the Orbit mcp that opened it
	hookKey string // the agent's session as its hooks tell it, once it is certain
	waker   string // the wake hook that waits for words (a newer one takes its place)
}

// liveView is the call as the phones and the dashboard see it.
type liveView struct {
	ID        string `json:"id"`
	Agent     string `json:"agent"`
	Topic     string `json:"topic"`
	Reason    string `json:"reason,omitempty"`
	Device    string `json:"device"`
	Project   string `json:"project,omitempty"`
	Branch    string `json:"branch,omitempty"`
	App       string `json:"app,omitempty"`
	State     string `json:"state"`
	EndReason string `json:"endReason,omitempty"`
	Quiet     bool   `json:"quiet"`
	// QuietHours: the PC is in its quiet hours now, so no phone gets the voice (set where the view is sent).
	QuietHours bool         `json:"quietHours"`
	VoiceBy    string       `json:"voiceBy,omitempty"`
	VoiceName  string       `json:"voiceName,omitempty"`
	Started    time.Time    `json:"started"`
	Joined     time.Time    `json:"joined,omitzero"`
	Ended      time.Time    `json:"ended,omitzero"`
	Rev        int          `json:"rev"`
	First      int          `json:"first"` // the first line included (0: none)
	Last       int          `json:"last"`  // the newest line
	Lines      []liveLine   `json:"lines"`
	Doing      *liveDoing   `json:"doing,omitempty"`
	Pending    *livePending `json:"pending,omitempty"`
	Speech     bool         `json:"speech"`
	Msg        string       `json:"msg"`
}

// liveErr refuses something, with the HTTP status for it.
type liveErr struct {
	code int
	msg  string
}

func (e liveErr) Error() string { return e.msg }

var (
	errLiveGone  = liveErr{404, "no such live call"}
	errLiveEnded = liveErr{409, "the call has ended"}
)

func (c *liveCall) open() bool { return c.state != liveEnded }

// view is c with its newest n lines (0: all).
func (c *liveCall) view(n int, speech bool) liveView {
	v := liveView{ID: c.id, Agent: c.agent, Topic: c.topic, Reason: c.reason, Device: c.device, Project: c.project, Branch: c.branch,
		App: c.app, State: c.state, EndReason: c.endReason, Quiet: c.quiet, VoiceBy: c.voiceBy, VoiceName: c.voiceName, Started: c.started,
		Joined: c.joined, Ended: c.ended, Rev: c.rev, Last: c.seq, Doing: c.doing, Pending: c.pending, Speech: speech, Msg: c.msg}
	lines := c.lines
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	v.Lines = make([]liveLine, len(lines))
	for i, l := range lines {
		v.Lines[i] = *l
	}
	if len(lines) > 0 {
		v.First = lines[0].Seq
	}
	return v
}

// find is the call with this id; l.mu is held.
func (l *liveCalls) find(id string) *liveCall {
	for _, c := range l.calls {
		if c.id == id {
			return c
		}
	}
	return nil
}

// current is the open call (nil: none); l.mu is held.
func (l *liveCalls) current() *liveCall {
	if n := len(l.calls); n > 0 && l.calls[n-1].open() {
		return l.calls[n-1]
	}
	return nil
}

// signal wakes the requests that wait for a change; l.mu is held.
func (l *liveCalls) signal() {
	if l.changed != nil {
		close(l.changed)
	}
	l.changed = make(chan struct{})
}

// wait is the channel the next change closes; l.mu is held.
func (l *liveCalls) wait() <-chan struct{} {
	if l.changed == nil {
		l.changed = make(chan struct{})
	}
	return l.changed
}

// prune forgets the calls that ended long ago; l.mu is held.
func (l *liveCalls) prune(now time.Time) {
	l.calls = slices.DeleteFunc(l.calls, func(c *liveCall) bool { return !c.open() && now.Sub(c.ended) >= liveWordsFor })
	for _, c := range l.calls {
		if !c.open() && now.Sub(c.ended) >= liveViewFor { // only what the agent hasn't heard is still needed
			c.lines = slices.DeleteFunc(c.lines, func(x *liveLine) bool { return x.From == "agent" || x.Heard })
		}
	}
}

// add appends a line, and drops the oldest ones the agent has heard (or said) beyond liveMaxLines.
func (c *liveCall) add(l liveLine, now time.Time) *liveLine {
	c.seq++
	c.rev++
	l.Seq, l.At = c.seq, now
	c.active = now
	p := &l
	c.lines = append(c.lines, p)
	for len(c.lines) > liveMaxLines {
		i := slices.IndexFunc(c.lines[:len(c.lines)-1], func(x *liveLine) bool { return x.From == "agent" || x.Heard })
		if i < 0 {
			break
		}
		c.lines = slices.Delete(c.lines, i, i+1)
	}
	return p
}

// untaken are the user's lines the agent hasn't heard.
func (c *liveCall) untaken() []*liveLine {
	var out []*liveLine
	for _, l := range c.lines {
		if l.From == "user" && !l.Heard {
			out = append(out, l)
		}
	}
	return out
}

// owes: the agent has something to hear: words, or that the call ended.
func (c *liveCall) owes() bool { return !c.open() && !c.told || len(c.untaken()) > 0 }

// liveTake is what one consumer gets to tell the agent, once it acknowledged the lease.
type liveTake struct {
	Lease string         `json:"lease"`
	Call  string         `json:"call"`
	Lines []liveTakeLine `json:"lines"`
	Ended string         `json:"ended,omitempty"`
}

type liveTakeLine struct {
	Seq         int       `json:"seq"`
	Text        string    `json:"text"`
	By          string    `json:"by,omitempty"`
	Spoken      bool      `json:"spoken,omitempty"`
	Interrupted bool      `json:"interrupted,omitempty"`
	At          time.Time `json:"at"`
}

// take leases what the agent hasn't heard to one consumer; nil: nothing, or another consumer has it.
func (c *liveCall) take(now time.Time) *liveTake {
	for id, l := range c.leases {
		if !l.acked && !now.Before(l.until) {
			delete(c.leases, id) // its consumer never said it has them: they are free again
		} else if !l.acked {
			return nil
		}
	}
	if !c.owes() {
		return nil
	}
	l := &liveLease{lines: c.untaken(), ended: !c.open() && !c.told, until: now.Add(liveLeaseFor)}
	t := &liveTake{Lease: config.RandomHex(16), Call: c.id, Lines: []liveTakeLine{}}
	for _, x := range l.lines {
		t.Lines = append(t.Lines, liveTakeLine{Seq: x.Seq, Text: x.Text, By: x.By, Spoken: x.Spoken, Interrupted: x.Interrupted, At: x.At})
	}
	if l.ended {
		t.Ended = c.endReason
	}
	if c.leases == nil {
		c.leases = map[string]*liveLease{}
	}
	c.leases[t.Lease] = l
	return t
}

// liveAck: the consumer of a lease has it and tells the agent now. False: it ran out, the lines went back.
func (s *Server) liveAck(lease string) bool {
	now := s.now()
	l := &s.lcall
	l.mu.Lock()
	for _, c := range l.calls {
		x := c.leases[lease]
		if x == nil {
			continue
		}
		if x.acked || !now.Before(x.until) {
			l.mu.Unlock()
			return x.acked
		}
		x.acked, x.until = true, time.Time{}
		for _, line := range x.lines {
			line.Heard = true
		}
		c.told = c.told || x.ended
		c.active = now
		if len(x.lines) > 0 {
			c.rev++
		}
		x.lines = nil
		l.signal()
		id := c.id
		l.mu.Unlock()
		s.livePublish(id)
		return true
	}
	l.mu.Unlock()
	return false
}

// livePublish sends the call to the dashboard and the devices that may see it, with its newest lines.
func (s *Server) livePublish(id string) {
	speech := s.agentSpeechReady()
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	if c == nil {
		l.mu.Unlock()
		return
	}
	v := c.view(liveEventLines, speech)
	l.mu.Unlock()
	v.QuietHours = s.liveQuietHours()
	s.events.PublishPerm("livecall", auth.PermNotify, v)
}

// liveQuietHours: this PC is in its daily quiet hours now: a live call is text only. A pause of the agents alone is
// not quiet hours.
func (s *Server) liveQuietHours() bool {
	_, _, in := s.cfg.Get().Agents.Quiet.Window(s.opt.Now())
	return in
}

// liveClean cleans a line: valid text without control characters (line breaks and tabs stay).
func liveClean(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s))
}

// ---- joining, lines, the end ------------------------------------------------------------------------------------

// livePeer is who acts on the user's side.
type livePeer struct {
	id, name string
	local    bool // this PC's dashboard: no microphone, text only
}

// join lets p into the call; first: nobody was in it. In the PC's quiet hours a phone that asks for the voice gets
// text, and nobody keeps the voice. l.mu is held, and the caller signals.
func (c *liveCall) join(p livePeer, voice, quietHours bool, now time.Time) (first bool) {
	first = c.joined.IsZero()
	was := [3]string{c.state, c.voiceBy, c.voiceName}
	wasQuiet, wasWhy := c.quiet, c.why
	if first {
		c.joined = now
		c.active = now
	}
	switch {
	case voice && !p.local && quietHours:
		c.state, c.voiceBy, c.voiceName = liveText, "", ""
		c.quiet, c.why = true, "quiet"
	case voice && !p.local:
		c.state, c.voiceBy, c.voiceName = liveVoice, p.id, p.name
	case first || c.voiceBy == p.id && !p.local: // the device with the voice goes on in text
		c.state, c.voiceBy, c.voiceName = liveText, "", ""
	}
	if first || c.limited || was != [3]string{c.state, c.voiceBy, c.voiceName} || wasQuiet != c.quiet || wasWhy != c.why {
		c.rev++
	}
	c.limited = false
	return first
}

// liveJoin: POST …/join.
func (s *Server) liveJoin(id string, p livePeer, voice bool) error {
	now := s.now()
	quietHours := s.liveQuietHours()
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	if c == nil || !c.open() {
		l.mu.Unlock()
		return liveMissing(c)
	}
	first := c.join(p, voice, quietHours, now)
	state, msg := c.state, c.msg
	l.signal()
	l.mu.Unlock()
	if first {
		logf("agents: live call %s joined (%s)", id, state)
		s.liveCloseMsg(msg, "answered", p.name)
	}
	s.livePublish(id)
	return nil
}

func liveMissing(c *liveCall) error {
	if c == nil {
		return errLiveGone
	}
	return errLiveEnded
}

// liveMode: POST …/mode. Before anyone joined, text means that this phone shows the call without ringing: it becomes a
// quiet invitation. Afterwards the device with the voice can go on in text, and anyone in the call can take the voice.
func (s *Server) liveMode(id string, p livePeer, voice bool, why string) error {
	now := s.now()
	quietHours := s.liveQuietHours()
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	if c == nil || !c.open() {
		l.mu.Unlock()
		return liveMissing(c)
	}
	invite, msg, until := false, c.msg, time.Time{}
	var err error
	switch {
	case c.joined.IsZero() && voice:
		err = liveErr{409, "join the call first"}
	case c.joined.IsZero():
		if invite = !c.quiet; invite {
			c.quiet, c.why = true, why
			c.expires = c.started.Add(liveInviteFor)
			until = c.expires
			c.rev++
		}
	case voice && p.local:
		err = liveErr{400, "the dashboard has no microphone"}
	case voice:
		c.why = ""
		c.join(p, true, quietHours, now) // in quiet hours: text, and why says so
	case c.state == liveText:
	case c.voiceBy != p.id || p.local:
		err = liveErr{409, "another device holds the voice"}
	default:
		c.join(p, false, quietHours, now)
		c.why = why
	}
	l.signal()
	state := c.state
	l.mu.Unlock()
	if err != nil {
		return err
	}
	if invite {
		s.amsg.mu.Lock()
		if m := s.agentFind(msg); m != nil && m.State == "open" {
			m.Expires = until
		}
		s.amsg.mu.Unlock()
		logf("agents: live call %s: a phone shows it without ringing (%s)", id, why)
	} else {
		logf("agents: live call %s is %s now", id, state)
	}
	s.livePublish(id)
	return nil
}

type liveSaid struct {
	cid, text           string
	spoken, interrupted bool
}

// liveSay adds a line of the user's: once per cid and device. Nobody was in the call: p joins it as text.
func (s *Server) liveSay(id string, p livePeer, in liveSaid) (seq int, err error) {
	text := liveClean(in.text)
	switch n := utf8.RuneCountInString(text); {
	case n == 0:
		return 0, liveErr{400, "the line is empty"}
	case n > liveMaxUserLine:
		return 0, liveErr{400, fmt.Sprintf("a line has at most %d characters", liveMaxUserLine)}
	}
	now := s.now()
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	if c == nil {
		l.mu.Unlock()
		return 0, errLiveGone
	}
	key := p.id + "\n" + in.cid
	if seq := c.sent[key]; seq > 0 && in.cid != "" { // sent again: the answer got lost (also when the call ended since)
		l.mu.Unlock()
		return seq, nil
	}
	if !c.open() {
		l.mu.Unlock()
		return 0, errLiveEnded
	}
	if len(c.untaken()) >= liveMaxUntaken {
		l.mu.Unlock()
		return 0, liveErr{429, fmt.Sprintf("%d lines wait for the agent already: give it a moment", liveMaxUntaken)}
	}
	limited := c.limited
	first := c.joined.IsZero()
	if first {
		c.join(p, false, false, now)
		c.limited = limited
	}
	seq = c.add(liveLine{From: "user", Text: text, By: p.name, Spoken: in.spoken, Interrupted: in.interrupted}, now).Seq
	if in.cid != "" {
		c.sent[key] = seq
	}
	msg := c.msg
	l.signal()
	l.mu.Unlock()
	if first {
		logf("agents: live call %s joined (text)", id)
		s.liveCloseMsg(msg, "answered", p.name)
	}
	s.livePublish(id)
	return seq, nil
}

// liveEnd ends the call; false: there is no such open call.
func (s *Server) liveEnd(id, reason, by string) bool {
	now := s.now()
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	if c == nil || !c.open() {
		l.mu.Unlock()
		return false
	}
	c.state, c.endReason, c.ended = liveEnded, reason, now
	c.voiceBy, c.voiceName, c.doing, c.pending, c.waker = "", "", nil, nil, ""
	c.told = reason == liveByAgent
	c.rev++
	unanswered, msg, lines, left := c.joined.IsZero(), c.msg, c.seq, len(c.untaken())
	l.signal()
	l.mu.Unlock()
	logf("agents: live call %s ended (%s): %d lines, %d the agent hasn't heard yet", id, reason, lines, left)
	if unanswered {
		state := "expired"
		if reason == liveByUser {
			state = "dismissed"
		}
		s.liveCloseMsg(msg, state, by)
	}
	s.livePublish(id)
	return true
}

// liveCloseMsg closes the opening's question: the phones stop ringing, the card goes.
func (s *Server) liveCloseMsg(id, state, by string) {
	s.amsg.mu.Lock()
	s.agentLocked()
	out := AgentMsg{ID: id, Call: "call", State: state} // deleted from the inbox: the phones still ring
	m := s.agentFind(id)
	was := m == nil || m.State == "open"
	if m != nil {
		if was {
			m.State = state
			if state != "expired" {
				m.AnsweredBy, m.AnsweredAt, m.Read = by, s.now(), true
			}
			s.agentWakeLocked(id)
		}
		out = *m
	}
	s.amsg.mu.Unlock()
	s.closeCard(id)
	if was {
		s.agentStopRing(&out)
	}
	if m != nil {
		s.events.PublishPerm("agentmsg", auth.PermNotify, out)
	}
}

// liveAnsweredBy: p is about to answer the opening as an ordinary question. From an app without the live call screen
// that is all it shows of the call, which the agent should know.
func (s *Server) liveAnsweredBy(id string, p *auth.Peer) {
	if p == nil || p.Local {
		return
	}
	if d, ok := s.reg.Device(p.DeviceID); ok && d.LiveCalls {
		return
	}
	l := &s.lcall
	l.mu.Lock()
	if c := l.find(id); c != nil && c.joined.IsZero() {
		c.limited = true
	}
	l.mu.Unlock()
}

// liveAnswer: the opening was answered like an ordinary question: that is the user's first line.
func (s *Server) liveAnswer(m AgentMsg) {
	if _, err := s.liveSay(m.Live, livePeer{name: m.AnsweredBy}, liveSaid{text: m.Answer}); err != nil {
		logf("agents: live call %s: its answer came too late", m.Live)
	}
}

// liveDecline: the opening was dismissed or deleted while it rang.
func (s *Server) liveDecline(id, by string) {
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	ringing := c != nil && c.state == liveRinging
	l.mu.Unlock()
	if ringing {
		s.liveEnd(id, liveByUser, by)
	}
}

// ---- limits -----------------------------------------------------------------------------------------------------

// liveLoop looks after the calls while there are any.
func (s *Server) liveLoop() {
	l := &s.lcall
	l.mu.Lock()
	if l.loop || l.stop || liveTickEvery <= 0 {
		l.mu.Unlock()
		return
	}
	l.loop = true
	l.done = make(chan struct{})
	done, every := l.done, liveTickEvery
	l.mu.Unlock()
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
			}
			s.liveTick()
			l.mu.Lock()
			if len(l.calls) == 0 {
				l.loop = false
				l.mu.Unlock()
				return
			}
			l.mu.Unlock()
		}
	}()
}

// liveTick ends the open call when its time is up, its agent is gone or something it needs was turned off.
func (s *Server) liveTick() {
	now := s.now()
	l := &s.lcall
	l.mu.Lock()
	l.prune(now)
	c := l.current()
	if c == nil {
		l.mu.Unlock()
		return
	}
	id, pid, agent, voiceBy := c.id, c.pid, c.agent, c.voiceBy
	ringing, watch := c.joined.IsZero(), c.watch
	reason := ""
	switch {
	case ringing && !now.Before(c.expires):
		reason = liveMissed
	case !ringing && now.Sub(c.active) >= liveIdleFor, now.Sub(c.started) >= liveMaxFor:
		reason = liveExpired
	}
	l.mu.Unlock()
	cfg := s.cfg.Get()
	switch {
	case cfg.AgentCalls.LiveOff || cfg.AgentLink == nil || s.paused() || !s.featureOn("agents") || cfg.Agents.IsMuted(agent) || ringing && cfg.AgentCalls.Off:
		reason = liveOff
	case watch && !livePIDAlive(pid):
		reason = liveGone
	}
	if reason != "" {
		s.liveEnd(id, reason, "")
		return
	}
	if _, paired := cfg.Device(voiceBy); voiceBy != "" && !paired { // unpaired since: nobody holds the voice
		_ = s.liveMode(id, livePeer{id: voiceBy}, false, "phone")
	} else if voiceBy != "" && s.liveQuietHours() {
		s.liveHush(id, voiceBy, now)
	}
	s.liveRefresh()
}

// liveHush: this PC's quiet hours began while a phone holds the voice: the call goes on as text.
func (s *Server) liveHush(id, voiceBy string, now time.Time) {
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	if c == nil || !c.open() || c.voiceBy != voiceBy {
		l.mu.Unlock()
		return
	}
	c.join(livePeer{id: voiceBy}, true, true, now)
	l.signal()
	l.mu.Unlock()
	logf("agents: live call %s is text now (quiet hours)", id)
	s.livePublish(id)
}

// liveConfig: a setting changed that may end the call.
func (s *Server) liveConfig(_, _ config.Config) {
	l := &s.lcall
	l.mu.Lock()
	open := l.current() != nil
	l.mu.Unlock()
	if open {
		s.goBG(s.liveTick)
	}
}

// liveStop ends the open call, and the requests that wait on it (Shutdown).
func (s *Server) liveStop() {
	l := &s.lcall
	l.mu.Lock()
	l.stop = true
	if l.loop {
		l.loop = false
		close(l.done)
	}
	id := ""
	if c := l.current(); c != nil {
		id = c.id
	}
	l.signal()
	l.mu.Unlock()
	if id != "" {
		s.liveEnd(id, liveOff, "")
	}
}

// ---- on this PC's screen ------------------------------------------------------------------------------------------

// liveCard is a live call on the island: who wants to talk and about what. Open brings its page.
func (s *Server) liveCard(m *AgentMsg) {
	title := m.Agent + " wants to talk"
	if w := msgWhere(m); w != "" {
		title += " · " + w
	}
	id, call := m.ID, m.Live
	s.ShowCard(platform.IslandCard{ID: "agent:" + id, Kind: "alert", Accent: "warn", Icon: "sparkles", Title: title, Text: m.topic, Sticky: true,
		Until:   time.Now().Add(m.Expires.Sub(s.now())),
		Buttons: []platform.IslandButton{{ID: "open", Label: "Open", Primary: true}, {ID: "decline", Label: "Decline"}}},
		func(b string) {
			switch b {
			case "open":
				s.agentOpen(id)
			case "decline":
				s.liveDecline(call, s.cfg.Get().Name)
			}
		})
}
