// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/voice"
)

// A meeting's Claude session (PROTOCOL 49.8). While a meeting is listened to and asking Claude is on, one Claude
// Code conversation lasts the whole meeting: every question asked in it ("Answer that" from the hotkey, the island or
// the API, "Orbit, ask Claude …", Quick search's Ask Claude) goes to it, so it knows what was asked and answered. It
// starts with Orbit's meeting skill as its system prompt (meet_skill.go) and gets Orbit's meeting tools (meet_tools.go,
// through `Orbit meeting-mcp`) and the MCP servers the user allowed (meet_mcpservers.go). Its first turn, silent, has
// it read up on the meeting; while the talk goes on, a silent turn at most every meetRefreshEvery brings it the new
// lines. A question never waits behind a silent turn: it interrupts it (claudecode.Proc.Turn). Silent turns' replies
// are never shown, read aloud or logged.
//
// It never ends for being idle. It ends with the meeting, and when asking Claude is turned off or its folder, model,
// vault or allowed servers change (claudeEnd): the next question then starts a new one, without the silent first turn.
// Its files (the skill, the MCP servers' file with the meeting tools' token: <data dir>/claude/meeting-<id>/) are
// deleted when it ends, and any a crash left when the next one starts; the token is only valid while it lives.

// Times of a session (variables for tests).
var (
	meetRefreshEvery = 5 * time.Minute  // a silent turn at most this often …
	meetRefreshCheck = 30 * time.Second // … looked for this often
	meetPrepOn       = true             // a new session's silent first turn
)

// meetRefreshLines is how many new lines make a silent turn worth it.
const meetRefreshLines = 8

// The turns Orbit writes (on stdin). Each question carries the lines new since the session's last turn.
const (
	meetPrepAsk = `The meeting has just started%s. Before I ask anything, get ready: use your tools to look in my Orbithread ` +
		`Notes and my earlier meetings (and the other tools you have) for what is likely to come up in this meeting, ` +
		`such as the people, projects and topics, and the last meeting like it, and keep what you find in mind. ` +
		`Don't summarise it. Reply with only: ready`
	meetRefreshAsk = `This is not a question. If a person, project, number or topic came up in these lines that you ` +
		`haven't looked up yet and that I may be asked about, look it up now with your tools and keep it in mind. ` +
		`Reply with only: ready`
	meetAnswerAsk = `Answer that: give me what I can say now in reply to the latest question or request put to me.`
	meetNewLines  = `New lines of the transcript since your last turn:`
	meetNoLines   = `Nothing new was said since your last turn.`
	meetInstrNew  = `My own instructions for meetings changed. From now on:`
	meetInstrGone = `I removed my own instructions for meetings.`
)

// meetSess is a meeting's Claude session. It is the conversation its questions go to (claudeConv): Ask takes turns
// one at a time.
type meetSess struct {
	v     *voiceState
	run   *meetRun
	conv  claudeConv
	token string // the meeting tools' token (meet_tools.go)
	dir   string // its files

	turn sync.Mutex // one turn at a time

	// the meeting's context (meet_context.go): the one the session has, where its files are copied for Claude ("" it
	// can't open them), and that path as Claude Code sees it
	ctxMu   sync.Mutex
	ctxKey  string
	ctxDir  string
	ctxPath func(string) (string, error)
	ctxT    *time.Timer // a change is read soon

	mu       sync.Mutex
	instr    string             // the owner's instructions the session has (a change goes with the next question)
	silent   context.CancelFunc // the silent turn running (nil: none)
	silentOn chan struct{}      // closed when it's over
	last     time.Time          // a turn last ended
	stop     chan struct{}      // closed when the session ends
	ended    bool
}

// turner is a conversation whose turn can be given up while it goes on (claudecode.Proc.Turn).
type turner interface {
	Turn(ctx context.Context, question string, on func(claudecode.Line)) (claudecode.ResultInfo, error)
}

// keepConv is a conversation whose Ask, cancelled, interrupts the turn instead of ending the process.
type keepConv struct {
	claudeConv
	t turner
}

func (k keepConv) Ask(ctx context.Context, q string, on func(claudecode.Line)) (claudecode.ResultInfo, error) {
	return k.t.Turn(ctx, q, on)
}

// meetSessBegin starts r's session with its silent first turn, when asking Claude is on (from meetBeginRec: never
// waits).
func (v *voiceState) meetSessBegin(r *meetRun) {
	if !v.claudeOn() {
		return
	}
	prep := meetPrepOn
	v.claude.answers.Add(1)
	go func() {
		defer v.claude.answers.Done()
		s, fresh, err := v.meetSessGet(r)
		if err != nil {
			logf("voice: meeting: couldn't start Claude: %v", err)
			return
		}
		if fresh && prep {
			s.silentTurn(meetPrepTurn(r))
		}
	}()
}

// meetSessEnd ends the meeting's session (the meeting stopped; asking Claude was turned off or changed).
func (v *voiceState) meetSessEnd() {
	c := &v.claude
	c.mu.Lock()
	s, run := c.meet, c.run
	c.chatSync()
	if c.meetChat != nil { // its record goes to the past list (voice_claude_chat.go)
		c.chatEnd(c.meetChat)
		c.meetChat = nil
	}
	c.meet = nil
	c.mu.Unlock()
	defer v.chatSave()
	if s == nil {
		return
	}
	if run != nil && run.meeting { // its answer stops with it
		v.claudeStop()
	}
	s.Close()
}

// meetSessFor is r's session for a question: the running one (its silent turn interrupted, so the question goes
// next), else a new one.
func (v *voiceState) meetSessFor(r *meetRun) (claudeConv, error) {
	s, _, err := v.meetSessGet(r)
	if err != nil {
		return nil, err
	}
	s.interruptSilent()
	return s, nil
}

// meetSessGet is r's session: the running one, else a new one (fresh).
func (v *voiceState) meetSessGet(r *meetRun) (s *meetSess, fresh bool, err error) {
	c := &v.claude
	c.startMu.Lock()
	defer c.startMu.Unlock()
	c.mu.Lock()
	s = c.meet
	c.mu.Unlock()
	if s != nil && s.run == r && s.Alive() {
		return s, false, nil
	}
	if v.meetNow() != r {
		return nil, false, errors.New("the meeting ended")
	}
	if s, err = v.meetSessStart(r); err != nil {
		return nil, false, err
	}
	place := v.claudePlaceNow()
	c.mu.Lock()
	old := c.meet
	c.meet = s
	c.chatMeet(s, place) // the meeting's record (voice_claude_chat.go)
	c.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if v.meetNow() != r { // it stopped meanwhile (meetSessEnd ran before this one was there)
		v.meetSessEnd()
		return nil, false, errors.New("the meeting ended")
	}
	c.answers.Add(1)
	go func() {
		defer c.answers.Done()
		s.refreshLoop(meetRefreshEvery, meetRefreshCheck)
	}()
	return s, true, nil
}

// meetSessStart starts Claude Code for r: the skill, Orbit's meeting tools and the allowed servers, no web.
func (v *voiceState) meetSessStart(r *meetRun) (*meetSess, error) {
	o, err := v.claudeOptionsFor(v.s.cfg.Get().Voice.MeetModel()) // meetings' own model (PROTOCOL 49.20)
	if err != nil {
		return nil, err
	}
	s := &meetSess{v: v, run: r, stop: make(chan struct{})}
	if s.token, err = meetToken(); err != nil {
		return nil, err
	}
	id, err := meetToken()
	if err != nil {
		return nil, err
	}
	s.dir = filepath.Join(claudeDir(), "meeting-"+id[:12]) // its own: an older session may still be ending
	v.claude.mu.Lock()
	live := ""
	if v.claude.meet != nil {
		live = v.claude.meet.dir
	}
	v.claude.mu.Unlock()
	if old, _ := filepath.Glob(filepath.Join(claudeDir(), "meeting-*")); len(old) > 0 { // what a crash left
		for _, d := range old {
			if d != live {
				os.RemoveAll(d)
			}
		}
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	fail := func(err error) (*meetSess, error) {
		os.RemoveAll(s.dir)
		return nil, err
	}
	c := v.s.cfg.Get().Voice
	s.instr = strings.TrimSpace(c.Meeting.Instructions)
	servers, defs := v.claudeMCPAllowed(o.Dir)
	folder := "" // the vault as files, where Claude Code can reach it; else the notes tools only
	if v.notesWayOf(o) == notesFiles {
		folder, _ = o.Path(v.notesDir())
	}
	o.Prompt = filepath.Join(s.dir, "skill.md")
	if err := os.WriteFile(o.Prompt, []byte(meetSkill(s.instr, v.notesDir() != "", folder, servers)), 0o600); err != nil {
		return fail(err)
	}
	cfg, err := v.meetMCPConfig(s.token, defs, o.WSL)
	if err != nil {
		return fail(err)
	}
	o.MCPConfig = filepath.Join(s.dir, "mcp.json")
	if err := os.WriteFile(o.MCPConfig, cfg, 0o600); err != nil {
		return fail(err)
	}
	o.MCPServers = append([]string{claudecode.MeetingServer}, servers...)
	if d := filepath.Join(s.dir, "context"); os.Mkdir(d, 0o700) == nil { // the files of the context, now or later
		if _, err := o.Path(d); err == nil {
			o.AddDirs = append(slices.Clone(o.AddDirs), d)
			s.ctxDir, s.ctxPath = d, o.Path
		}
	}
	o.NoWeb = true // the meeting's words are other people's: no web, so they can't have Claude send files out
	conv, err := claudeStart(o)
	if err != nil {
		return fail(errors.New("couldn't start Claude Code: " + err.Error()))
	}
	if t, ok := conv.(turner); ok {
		conv = keepConv{conv, t}
	}
	s.conv = conv
	logf("voice: meeting: Claude's session started (%d allowed MCP servers)", len(servers))
	return s, nil
}

// meetToken is a new random token for the meeting tools.
func meetToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Ask asks a question in the session (after any silent turn, which meetSessFor interrupted).
func (s *meetSess) Ask(ctx context.Context, q string, on func(claudecode.Line)) (claudecode.ResultInfo, error) {
	s.interruptSilent()
	s.turn.Lock()
	defer s.turn.Unlock()
	defer s.turned()
	return s.conv.Ask(ctx, q, on)
}

// SessionID is Claude Code's id for the session ("" until it said it).
func (s *meetSess) SessionID() string { return s.conv.SessionID() }

func (s *meetSess) Alive() bool {
	s.mu.Lock()
	ended := s.ended
	s.mu.Unlock()
	return !ended && s.conv.Alive()
}

// Close ends the session: its silent turn, its process and its files.
func (s *meetSess) Close() {
	s.mu.Lock()
	first := !s.ended
	s.ended = true
	cancel := s.silent
	s.mu.Unlock()
	if !first {
		return
	}
	close(s.stop)
	s.ctxMu.Lock()
	if s.ctxT != nil {
		s.ctxT.Stop()
	}
	s.ctxMu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.conv.Close()
	os.RemoveAll(s.dir)
	logf("voice: meeting: Claude's session ended")
}

// tokenOK reports whether tok is this session's meeting-tools token.
func (s *meetSess) tokenOK(tok string) bool { return s.Alive() && tokenEqual(tok, s.token) }

// turned notes that a turn ended.
func (s *meetSess) turned() {
	s.mu.Lock()
	s.last = time.Now()
	s.mu.Unlock()
}

// interruptSilent stops the silent turn, if one runs, and waits until it's over.
func (s *meetSess) interruptSilent() {
	s.mu.Lock()
	cancel, on := s.silent, s.silentOn
	s.mu.Unlock()
	if cancel == nil {
		return
	}
	t0 := time.Now()
	cancel()
	<-on
	logf("voice: meeting: a question interrupted Claude's silent turn (%s)", time.Since(t0).Round(10*time.Millisecond))
}

// silentTurn sends a silent turn made by text (nothing when a question is being answered or another turn runs). Its
// reply is dropped. text is made once the turn is sure to go: it may take the new lines.
func (s *meetSess) silentTurn(text func(conv claudeConv) string) {
	if s.v.claudeBusy() || !s.turn.TryLock() {
		return
	}
	defer s.turn.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	on := make(chan struct{})
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.silent, s.silentOn = cancel, on
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.silent, s.silentOn = nil, nil
		s.mu.Unlock()
		close(on)
	}()
	defer s.turned()
	r := s.run
	r.mu.Lock()
	sent, seq := r.sent, r.sentSeq
	r.mu.Unlock()
	had := s.contextHad()
	t0 := time.Now()
	_, err := claudeCount{s.conv, useMeetingAhead}.Ask(ctx, text(s), nil)
	switch {
	case ctx.Err() != nil: // a question took over (or the session ended): it says so, and takes the lines again
		s.contextBack(had)
		r.mu.Lock()
		if r.sent == claudeConv(s) {
			r.sent, r.sentSeq = sent, seq
		}
		r.mu.Unlock()
	case err != nil:
		s.contextBack(had)
		logf("voice: meeting: Claude's silent turn failed: %v", err)
	default:
		logf("voice: meeting: Claude read up (%s)", time.Since(t0).Round(100*time.Millisecond))
	}
}

// refreshLoop sends a silent turn with the new lines at most every, when there are enough of them; it looks every
// check.
func (s *meetSess) refreshLoop(every, check time.Duration) {
	t := time.NewTicker(check)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
		}
		s.mu.Lock()
		due := time.Since(s.last) >= every
		s.mu.Unlock()
		if due && s.run.newLines(s) >= meetRefreshLines {
			s.silentTurn(func(conv claudeConv) string { return s.run.prompt(conv, meetRefreshAsk, "") })
		}
	}
}

// meetPrepTurn is the silent first turn: what is known about the meeting, and the ask to read up on it.
func meetPrepTurn(r *meetRun) func(claudeConv) string {
	return func(conv claudeConv) string {
		about := ""
		if r.call != "" {
			about = " (a " + r.call + " call)"
		}
		if s, ok := conv.(*meetSess); ok {
			if c := s.context(); c != "" { // the owner said what it is about: no search
				return c + fmt.Sprintf(meetCtxPrep, about)
			}
		}
		return fmt.Sprintf(meetPrepAsk, about)
	}
}

// newLines is how many lines were added since conv last had the transcript.
func (r *meetRun) newLines(conv claudeConv) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	after := 0
	if conv == r.sent {
		after = r.sentSeq
	}
	n := 0
	for _, l := range r.t.Lines() {
		if l.Seq > after {
			n++
		}
	}
	return n
}

// prompt is a turn for conv: a change of the owner's instructions, the transcript's lines conv hasn't had (at most
// voice.Transcript.Excerpt's), then ask (an instruction of Orbit's) or the owner's question q.
func (r *meetRun) prompt(conv claudeConv, ask, q string) string {
	r.mu.Lock()
	after := 0
	if conv == r.sent {
		after = r.sentSeq
	}
	text, last := r.t.Excerpt(r.pos(), after)
	r.sent, r.sentSeq = conv, last
	r.mu.Unlock()
	var b strings.Builder
	if s, ok := conv.(*meetSess); ok {
		in := strings.TrimSpace(r.v.s.cfg.Get().Voice.Meeting.Instructions)
		s.mu.Lock()
		changed := in != s.instr
		s.instr = in
		s.mu.Unlock()
		switch {
		case changed && in == "":
			b.WriteString(meetInstrGone + "\n\n")
		case changed:
			b.WriteString(meetInstrNew + "\n" + in + "\n\n")
		}
		b.WriteString(s.context())
	}
	switch {
	case text != "":
		b.WriteString(meetNewLines + "\n\n" + text + "\n\n")
	case q == "" && ask != meetRefreshAsk && ask != meetCtxAsk:
		b.WriteString(meetNoLines + "\n\n")
	}
	if q != "" {
		if text != "" {
			b.WriteString("My question: ")
		}
		b.WriteString(q)
	} else {
		b.WriteString(ask)
	}
	return b.String()
}

// meetLinesText is the transcript's lines as the meeting tools give them: "#seq [mm:ss] Who: text".
func meetLinesText(lines []voice.Line) string {
	var b strings.Builder
	for _, l := range lines {
		s := l.From / voice.Rate
		fmt.Fprintf(&b, "#%d [%02d:%02d] %s: %s\n", l.Seq, s/60, s%60, l.Who, l.Text)
	}
	return b.String()
}
