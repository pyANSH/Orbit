// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"orbit/internal/claudecode"
)

// The Ask Claude chat (PROTOCOL 49.14): the running conversation's record (its Claude Code session id, where it runs,
// its questions and answers as Orbit saw them), the conversations that ended, and the routes the chat sheet uses to
// ask, stop, start afresh, continue an old conversation and open one in a terminal.
//
// A conversation outlives its process: the process ends after claudeIdle without a question (it frees memory), and
// the next question starts Claude Code again with --resume <id>, so it goes on where it was. It ends (and goes to the
// past list) when "New conversation" is chosen, when another one is continued, when asking Claude is turned off or
// its folder, model, place or servers change, when Orbit stops, and when its process ended more than claudeStale
// before the next question. A meeting's session (meet_session.go) has a record of its own while the meeting lasts.
//
//	GET  /api/voice/claude/chat           (local) → chatView
//	POST /api/voice/claude/chat           (local) {q} → {ok, turn}
//	POST /api/voice/claude/chat/stop      (local) → {ok}
//	POST /api/voice/claude/chat/new       (local) → {ok}
//	POST /api/voice/claude/chat/continue  (local) {session} → {ok}
//	POST /api/voice/claude/chat/terminal  (local) {session} → {ok}

const (
	chatTurnsMax = 100  // turns kept of the running conversation
	chatPastMax  = 20   // conversations in the past list
	chatTitleMax = 80   // runes of a title
	chatAskMax   = 2000 // runes of a typed question
	chatFileName = "conversations.json"
)

// claudeStale: a conversation whose process ended this long before the next question isn't continued by it (a
// question asked hours later is a new subject); the next one starts afresh. A variable for tests.
var claudeStale = 2 * time.Hour

// Opening a terminal (variables for tests): look a program up ("" = not there), start one (voice_claude_term_*.go).
var (
	claudeTermFind = func(name string) string {
		p, err := exec.LookPath(name)
		if err != nil {
			return ""
		}
		return p
	}
	claudeTermRun = claudeTermStart
)

// The turns' states.
const (
	turnAsking  = "asking"
	turnDone    = "done"
	turnStopped = "stopped"
	turnError   = "error"
)

// chatTurn is one question and its answer as Orbit saw it (in memory only).
type chatTurn struct {
	ID     int    `json:"id"`
	Q      string `json:"q"`
	A      string `json:"a"`
	State  string `json:"state"`
	Status string `json:"status"` // what Claude does now ("Searching the web…"), while asking
	Error  string `json:"error"`
	At     int64  `json:"at"` // ms
	Voice  bool   `json:"voice"`
}

// claudeChat is a conversation's record.
type claudeChat struct {
	session  string      // Claude Code's id ("" until it said it)
	place    claudePlace // where it runs (Dir "" until its process started)
	noWeb    bool        // started without the web (it carried a meeting's words): it never gets it
	meeting  bool        // a meeting's (or one continued from a meeting's)
	title    string
	last     time.Time // its last question
	turns    []chatTurn
	owner    *meetSess // a meeting's: its session
	away     bool      // its last answers came from another device (work_claude.go): Claude Code here doesn't know them
	resuming bool      // its process was started with --resume and hasn't answered yet
}

// chatPast is a conversation that ended, as the file keeps it: never an answer, never a meeting's words.
type chatPast struct {
	Session string `json:"session"`
	Title   string `json:"title"`
	At      int64  `json:"at"` // its last question, ms
	Meeting bool   `json:"meeting,omitempty"`
	Where   string `json:"where"` // pc | wsl
	Distro  string `json:"distro,omitempty"`
	Dir     string `json:"dir"`
	NoWeb   bool   `json:"noWeb,omitempty"`
}

// chatFileData is the file: the list, and the conversations going on when it was written (they are past ones for
// the next Orbit).
type chatFileData struct {
	Past    []chatPast `json:"past"`
	Running []chatPast `json:"running,omitempty"`
}

func placeWhere(p claudePlace) string {
	if p.WSL {
		return "wsl"
	}
	return "pc"
}

func (e chatPast) place() claudePlace {
	return claudePlace{WSL: e.Where == "wsl", Distro: e.Distro, Dir: e.Dir}
}

func (r *claudeChat) pastEntry() chatPast {
	return chatPast{Session: r.session, Title: r.title, At: r.last.UnixMilli(), Meeting: r.meeting,
		Where: placeWhere(r.place), Distro: r.place.Distro, Dir: r.place.Dir, NoWeb: r.noWeb}
}

// chatTitle is a question as a title: one line, at most chatTitleMax runes.
func chatTitle(q string) string {
	return voiceClipN(strings.TrimSpace(mdSpaces.ReplaceAllString(q, " ")), chatTitleMax)
}

// newMeetChat is a meeting's record: its title is the time, never what was said.
func newMeetChat() *claudeChat {
	return &claudeChat{meeting: true, noWeb: true, title: "Meeting " + time.Now().Format("2 Jan 15:04")}
}

// ---- the records (c.mu held) --------------------------------------------------------------------------------------

// chatRec is the record a question goes to, made when there's none: the meeting's, or the plain conversation's.
func (c *claudeState) chatRec(meeting bool) *claudeChat {
	if meeting {
		if c.meetChat == nil {
			c.meetChat = newMeetChat()
		}
		return c.meetChat
	}
	c.chatStale()
	if c.chat == nil {
		c.chat = &claudeChat{}
	}
	return c.chat
}

// chatStale moves the plain conversation to the past list when its process ended more than claudeStale after its
// last question. true: it did.
func (c *claudeState) chatStale() bool {
	r := c.chat
	if r == nil || c.conv != nil && c.conv.Alive() || r.last.IsZero() || time.Since(r.last) <= claudeStale {
		return false
	}
	c.chatEnd(r)
	c.chat = nil
	return true
}

// chatSync takes the session ids the processes said into their records.
func (c *claudeState) chatSync() {
	if c.chat != nil && c.conv != nil {
		if id := c.conv.SessionID(); claudecode.ValidSession(id) {
			c.chat.session = id
		}
	}
	if c.meetChat != nil && c.meet != nil && c.meetChat.owner == c.meet {
		if id := c.meet.SessionID(); claudecode.ValidSession(id) {
			c.meetChat.session = id
		}
	}
}

// chatEnd puts r on the past list (one without an id has nothing to continue).
func (c *claudeState) chatEnd(r *claudeChat) {
	c.pastLoad()
	if r.session == "" {
		return
	}
	c.pastDrop(r.session)
	c.past = slices.Insert(c.past, 0, r.pastEntry())
	if len(c.past) > chatPastMax {
		c.past = c.past[:chatPastMax]
	}
}

// pastDrop takes id off the past list.
func (c *claudeState) pastDrop(id string) {
	c.past = slices.DeleteFunc(c.past, func(e chatPast) bool { return e.Session == id })
}

// pastLoad reads the file once: its list, and the conversations that were going on then (ended now). A broken file
// is ignored.
func (c *claudeState) pastLoad() {
	if c.pastRead {
		return
	}
	c.pastRead = true
	b, err := os.ReadFile(filepath.Join(claudeDir(), chatFileName))
	if err != nil {
		return
	}
	var f chatFileData
	if err := json.Unmarshal(b, &f); err != nil {
		logf("voice: the list of Claude conversations couldn't be read: %v", err)
		return
	}
	all := append(f.Running, f.Past...)
	slices.SortStableFunc(all, func(a, b chatPast) int { return int(min(max(b.At-a.At, -1), 1)) })
	for _, e := range all {
		if chatPastOK(e) && !slices.ContainsFunc(c.past, func(p chatPast) bool { return p.Session == e.Session }) {
			e.Title = chatTitle(e.Title)
			c.past = append(c.past, e)
		}
	}
	if len(c.past) > chatPastMax {
		c.past = c.past[:chatPastMax]
	}
}

var wslDistroRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// chatPastOK: an entry of the file that can be shown and continued.
func chatPastOK(e chatPast) bool {
	switch {
	case !claudecode.ValidSession(e.Session), e.Where != "pc" && e.Where != "wsl", e.Dir == "", len(e.Dir) > 1024,
		strings.ContainsFunc(e.Dir, unicode.IsControl), e.Distro != "" && !wslDistroRe.MatchString(e.Distro),
		e.Where == "wsl" && !strings.HasPrefix(e.Dir, "/"):
		return false
	}
	return true
}

// chatTurnOf is r's turn (nil: its conversation ended meanwhile).
func (c *claudeState) chatTurnOf(r *claudeRun) *chatTurn {
	rec := c.chat
	if r.meeting {
		rec = c.meetChat
	}
	if rec == nil {
		return nil
	}
	for i := len(rec.turns) - 1; i >= 0; i-- {
		if rec.turns[i].ID == r.id {
			return &rec.turns[i]
		}
	}
	return nil
}

// chatAdd adds r's turn to its conversation, asking. A plain question in a conversation that carried a meeting's
// words is logged without them.
func (c *claudeState) chatAdd(r *claudeRun) {
	rec := c.chatRec(r.meeting)
	now := time.Now()
	if rec.title == "" {
		rec.title = chatTitle(r.q)
	}
	rec.last = now
	r.meetWords = rec.meeting
	rec.turns = append(rec.turns, chatTurn{ID: r.id, Q: r.q, State: turnAsking, At: now.UnixMilli(), Voice: r.voice})
	if n := len(rec.turns); n > chatTurnsMax {
		rec.turns = slices.Delete(rec.turns, 0, n-chatTurnsMax)
	}
}

// chatMeet makes s the meeting record's session (a new one: the record of an earlier session of this meeting ends,
// and a question waiting for it moves over).
func (c *claudeState) chatMeet(s *meetSess, p claudePlace) {
	if r := c.meetChat; r != nil && r.owner != nil && r.owner != s {
		if id := r.owner.SessionID(); claudecode.ValidSession(id) {
			r.session = id
		}
		c.chatEnd(r)
		n := newMeetChat()
		for _, t := range r.turns {
			if t.State == turnAsking {
				n.turns = append(n.turns, t)
			}
		}
		c.meetChat = n
	}
	if c.meetChat == nil {
		c.meetChat = newMeetChat()
	}
	c.meetChat.owner, c.meetChat.place = s, p
}

// ---- the answer's turn --------------------------------------------------------------------------------------------

// chatText is r's answer so far and what Claude does now.
func (v *voiceState) chatText(r *claudeRun, text, status string) {
	c := &v.claude
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := c.chatTurnOf(r); t != nil && t.State == turnAsking {
		t.A, t.Status = strings.TrimSpace(text), status
	}
}

// chatFinish ends r's turn: state, the whole answer ("": what came so far) and the error.
func (v *voiceState) chatFinish(r *claudeRun, state, answer, why string) {
	c := &v.claude
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.chatTurnOf(r)
	if t == nil || t.State != turnAsking {
		return
	}
	t.State, t.Status, t.Error = state, "", why
	if answer != "" {
		t.A = strings.TrimSpace(answer)
	}
	if state == turnDone && !r.meeting && c.chat != nil {
		c.chat.resuming = false
	}
}

// chatResumeFailed: conv was started with --resume for the plain conversation and Claude Code couldn't load it (the
// conversation is gone, or isn't in that folder: "No conversation found with session ID: …" on standard error, and
// an error result before any work, 0 ms, no text). It ends, and a new one takes its place (with that question, so the
// chat shows it failed): the next question starts it. true: so.
func (v *voiceState) chatResumeFailed(conv claudeConv, res claudecode.ResultInfo, why error) bool {
	if !strings.Contains(why.Error(), "No conversation found") && !(res.IsError && res.Duration == 0 && res.Text == "") {
		return false
	}
	c := &v.claude
	c.mu.Lock()
	rec := c.chat
	if rec == nil || !rec.resuming || c.conv != conv {
		c.mu.Unlock()
		return false
	}
	c.chatEnd(rec)
	n := &claudeChat{} // a new one, with the question that failed
	for _, t := range rec.turns {
		if t.State == turnAsking {
			n.turns = append(n.turns, t)
			n.title, n.last = chatTitle(t.Q), time.UnixMilli(t.At)
		}
	}
	c.chat, c.conv = n, nil
	c.mu.Unlock()
	conv.Close()
	if rec.meeting {
		logf("voice: Claude Code couldn't continue a conversation")
	} else {
		logf("voice: Claude Code couldn't continue a conversation: %v", why)
	}
	return true
}

// chatSave writes the past list and the conversations going on to the file (0600; ids, titles, times, places).
func (v *voiceState) chatSave() {
	c := &v.claude
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	c.pastLoad()
	c.chatSync()
	f := chatFileData{Past: slices.Clone(c.past)}
	for _, r := range []*claudeChat{c.chat, c.meetChat} {
		if r != nil && r.session != "" && r.place.Dir != "" {
			f.Running = append(f.Running, r.pastEntry())
		}
	}
	c.mu.Unlock()
	dir := claudeDir()
	file := filepath.Join(dir, chatFileName)
	if len(f.Past) == 0 && len(f.Running) == 0 {
		if _, err := os.Stat(file); err != nil { // nothing to keep, and nothing kept
			return
		}
		f.Past = []chatPast{}
	}
	b, _ := json.Marshal(f)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp := filepath.Join(dir, chatFileName+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		logf("voice: couldn't keep the list of Claude conversations: %v", err)
		return
	}
	if err := os.Rename(tmp, file); err != nil {
		os.Remove(tmp)
		logf("voice: couldn't keep the list of Claude conversations: %v", err)
	}
}

// claudeOptionsAt is claudeOptions for a conversation that ran in folder dir on this computer ("" or the chosen one:
// as is).
func (v *voiceState) claudeOptionsAt(dir string) (claudecode.Options, error) {
	o, err := v.claudeOptions()
	if err != nil || dir == "" || dir == o.Dir {
		return o, err
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return o, errors.New("This conversation’s folder isn’t there any more")
	}
	o.Dir, o.AddDirs, o.NoFetch = dir, nil, claudeHoldsHome(dir)
	v.notesGive(&o)
	return o, nil
}

// claudeEndPlain ends the plain conversation: its record goes to the past list and next (nil: none) takes its place;
// its process ends.
func (v *voiceState) claudeEndPlain(next *claudeChat) {
	c := &v.claude
	c.mu.Lock()
	c.pastLoad()
	c.chatSync()
	if c.chat != nil {
		c.chatEnd(c.chat)
	}
	if next != nil {
		c.pastDrop(next.session)
	}
	c.chat = next
	conv := c.conv
	c.conv = nil
	if c.idle != nil {
		c.idle.Stop()
		c.idle = nil
	}
	c.mu.Unlock()
	if conv != nil {
		conv.Close()
	}
	v.chatSave()
}

// ---- asking ------------------------------------------------------------------------------------------------------

// claudeType asks a typed question: from Quick search (chat false: as a spoken one, read aloud) or the chat (never
// read aloud, no follow-up window). Its turn's id; 0: it wasn't asked (asking is off, or voice is being trained).
func (v *voiceState) claudeType(q string, chat bool) int {
	r := v.meetQuestion(q)
	if chat {
		r.silent = true
	}
	return v.claudeStart(r)
}

// ---- the API ------------------------------------------------------------------------------------------------------

type chatView struct {
	On      bool           `json:"on"`
	Busy    bool           `json:"busy"`
	Meeting bool           `json:"meeting"`
	Session string         `json:"session"`
	Where   string         `json:"where"`
	Distro  string         `json:"distro,omitempty"`
	Dir     string         `json:"dir"`
	Web     bool           `json:"web"`
	Resume  string         `json:"resume"`
	MCP     []string       `json:"mcp"` // the MCP servers the plain conversation may use (PROTOCOL 49.17), by name
	Turns   []chatTurn     `json:"turns"`
	Past    []chatPastView `json:"past"`
}

type chatPastView struct {
	Session string `json:"session"`
	Title   string `json:"title"`
	At      int64  `json:"at"`
	Meeting bool   `json:"meeting"`
	Where   string `json:"where"`
	Distro  string `json:"distro,omitempty"`
	Dir     string `json:"dir"`
	Resume  string `json:"resume"`
}

// chatView is the conversation the chat shows (the meeting's while one is on) and the past list.
func (v *voiceState) chatView() chatView {
	p := v.claudePlaceNow()
	meeting := v.meetOn()
	on := v.claudeOn()
	c := &v.claude
	c.mu.Lock()
	c.pastLoad()
	c.chatSync()
	rec, stale := c.meetChat, false
	if !meeting {
		stale = c.chatStale()
		rec = c.chat
	}
	cv := chatView{On: on, Busy: c.run != nil, Meeting: meeting, Web: !meeting, MCP: []string{}, Turns: []chatTurn{},
		Past: []chatPastView{}}
	if rec != nil {
		cv.Session, cv.Web = rec.session, !rec.noWeb
		cv.Turns = append(cv.Turns, rec.turns...)
		if rec.place.Dir != "" {
			p = rec.place
		}
		cv.Resume = claudeResume(p, rec.session, rec.noWeb)
	}
	cv.Where, cv.Distro, cv.Dir = placeWhere(p), p.Distro, p.Dir
	for _, e := range c.past {
		cv.Past = append(cv.Past, chatPastView{Session: e.Session, Title: e.Title, At: e.At, Meeting: e.Meeting,
			Where: e.Where, Distro: e.Distro, Dir: e.Dir, Resume: claudeResume(e.place(), e.Session, e.NoWeb || e.Meeting)})
	}
	c.mu.Unlock()
	if cv.Web { // the running conversation's, or the next one's: it restarts with these (claudeConvNow)
		if names, _ := v.claudeAskServers(p.Dir); len(names) > 0 {
			cv.MCP = names
		}
	}
	if stale {
		v.chatSave()
	}
	return cv
}

// chatFind is conversation id: the running one (or the meeting's), else a past one.
func (v *voiceState) chatFind(id string) (chatPast, bool) {
	c := &v.claude
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pastLoad()
	c.chatSync()
	for _, r := range []*claudeChat{c.chat, c.meetChat} {
		if r != nil && r.session == id && r.place.Dir != "" {
			return r.pastEntry(), true
		}
	}
	i := slices.IndexFunc(c.past, func(e chatPast) bool { return e.Session == id })
	if i < 0 {
		return chatPast{}, false
	}
	return c.past[i], true
}

// The answers people read.
const (
	chatErrMeeting = "Not while a meeting is on: questions go to the meeting’s conversation until it ends."
	chatErrUnknown = "That conversation isn’t in the list any more."
	chatErrOff     = "Ask Claude is off."
	chatErrMissing = "Claude Code isn’t installed on this PC."
	chatErrGone    = "This conversation’s folder isn’t there any more."
	chatErrTerm    = "Opening a terminal works on Windows only for now. Copy the line instead."
)

// chatPlaceCheck is why conversation e can't be continued where Claude Code runs now (p), "" when it can.
func chatPlaceCheck(e chatPast, p claudePlace) string {
	switch {
	case e.Where == "wsl" && !p.WSL:
		return "This conversation ran in WSL. Choose WSL in Settings to continue it here."
	case e.Where != "wsl" && p.WSL:
		return "This conversation ran on this PC. Choose “On this PC” in Settings to continue it here."
	case p.WSL && e.Distro != p.Distro:
		name := e.Distro
		if name == "" {
			name = "the default distribution"
		}
		return "This conversation ran in " + name + " in WSL. Choose it in Settings to continue it here."
	case p.WSL && e.Dir != p.Dir:
		return "This conversation ran in " + e.Dir + " in WSL. Choose that folder in Settings to continue it here."
	case !p.WSL:
		if st, err := os.Stat(e.Dir); err != nil || !st.IsDir() {
			return chatErrGone
		}
	}
	return ""
}

// chatContinue makes past conversation id the running one: the next question starts Claude Code with --resume in
// the place and folder it ran in (a meeting's without the web and without the meeting's tools). An HTTP status and
// why.
func (v *voiceState) chatContinue(id string) (int, string) {
	p := v.claudePlaceNow()
	c := &v.claude
	c.startMu.Lock()
	defer c.startMu.Unlock()
	c.mu.Lock()
	c.pastLoad()
	c.chatSync()
	if c.chat != nil && c.chat.session == id {
		c.mu.Unlock()
		return http.StatusOK, ""
	}
	i := slices.IndexFunc(c.past, func(e chatPast) bool { return e.Session == id })
	var e chatPast
	if i >= 0 {
		e = c.past[i]
	}
	c.mu.Unlock()
	if i < 0 {
		return http.StatusNotFound, chatErrUnknown
	}
	if why := chatPlaceCheck(e, p); why != "" {
		return http.StatusConflict, why
	}
	v.claudeStop()
	v.claudeEndPlain(&claudeChat{session: e.Session, place: e.place(), noWeb: e.NoWeb || e.Meeting, meeting: e.Meeting,
		title: e.Title, last: time.Now()})
	return http.StatusOK, ""
}

// chatNew ends the plain conversation (to the past list): the next question starts a new one.
func (v *voiceState) chatNew() {
	c := &v.claude
	c.startMu.Lock()
	defer c.startMu.Unlock()
	v.claudeStop()
	v.claudeEndPlain(nil)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/voice/claude/chat", s.localOnly(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, s.voice().chatView())
		}))
		s.mux.Handle("POST /api/voice/claude/chat", s.localOnly(s.postClaudeChat))
		s.mux.Handle("POST /api/voice/claude/chat/stop", s.localOnly(func(w http.ResponseWriter, r *http.Request) {
			s.voice().claudeStop()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}))
		s.mux.Handle("POST /api/voice/claude/chat/new", s.localOnly(func(w http.ResponseWriter, r *http.Request) {
			if s.voice().meetOn() {
				writeErr(w, http.StatusConflict, chatErrMeeting)
				return
			}
			s.voice().chatNew()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}))
		s.mux.Handle("POST /api/voice/claude/chat/continue", s.localOnly(s.postClaudeChatContinue))
		s.mux.Handle("POST /api/voice/claude/chat/terminal", s.localOnly(s.postClaudeChatTerminal))
	})
}

// chatQuestion is a typed question as asked: control characters other than line breaks and tabs as spaces, trimmed.
func chatQuestion(q string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f) {
			return ' '
		}
		return r
	}, q))
}

func (s *Server) postClaudeChat(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Q string `json:"q"`
	}
	if !decode(w, r, &in) {
		return
	}
	q := chatQuestion(in.Q)
	v := s.voice()
	switch {
	case q == "":
		writeErr(w, http.StatusBadRequest, "Type a question first.")
		return
	case len([]rune(q)) > chatAskMax:
		writeErr(w, http.StatusBadRequest, "That’s too long to ask.")
		return
	case s.paused():
		writeErr(w, http.StatusConflict, s.pausedWord()+".")
		return
	case !s.claudeAsks():
		writeErr(w, http.StatusConflict, chatErrOff)
		return
	}
	if !v.claudeAny() {
		writeErr(w, http.StatusConflict, chatErrMissing)
		return
	}
	id := v.claudeType(q, true)
	if id == 0 {
		writeErr(w, http.StatusConflict, "Ask again once voice training is done.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "turn": id})
}

func (s *Server) postClaudeChatContinue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Session string `json:"session"`
	}
	if !decode(w, r, &in) {
		return
	}
	v := s.voice()
	switch {
	case !claudecode.ValidSession(in.Session):
		writeErr(w, http.StatusNotFound, chatErrUnknown)
		return
	case v.meetOn():
		writeErr(w, http.StatusConflict, chatErrMeeting)
		return
	case !v.claudeOn():
		writeErr(w, http.StatusConflict, chatErrOff)
		return
	}
	if code, why := v.chatContinue(in.Session); code != http.StatusOK {
		writeErr(w, code, why)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) postClaudeChatTerminal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Session string `json:"session"`
	}
	if !decode(w, r, &in) {
		return
	}
	if code, why := s.claudeTerminal(in.Session); code != http.StatusOK {
		writeErr(w, code, why)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// claudeTerminal opens a terminal with conversation id (the running one, the meeting's or a past one): an HTTP status
// and why not (the route's, and the Ask Claude shortcut's, PROTOCOL 49.16).
func (s *Server) claudeTerminal(id string) (int, string) {
	if goos != "windows" {
		return http.StatusConflict, chatErrTerm
	}
	v := s.voice()
	e, ok := v.chatFind(id)
	if !claudecode.ValidSession(id) || !ok {
		return http.StatusNotFound, chatErrUnknown
	}
	p := e.place()
	exe, wsl := "", ""
	if p.WSL {
		if wsl = claudeTermFind("wsl.exe"); wsl == "" {
			wsl = filepath.Join(nonEmpty(os.Getenv("SystemRoot"), `C:\Windows`), "System32", "wsl.exe")
		}
	} else {
		var err error
		if exe, err = claudeFind(); err != nil {
			return http.StatusConflict, chatErrMissing
		}
		if st, err := os.Stat(p.Dir); err != nil || !st.IsDir() {
			return http.StatusConflict, chatErrGone
		}
	}
	name, args, dir, err := claudeTermCmd(p, e.Session, e.NoWeb || e.Meeting, exe, claudeTermFind("wt.exe"), wsl)
	if err != nil {
		return http.StatusConflict, err.Error()
	}
	if !s.opt.Demo {
		if err := claudeTermRun(name, args, dir); err != nil {
			logf("voice: couldn't open a terminal for a Claude conversation: %v", err)
			return http.StatusInternalServerError, "Couldn’t open a terminal."
		}
	}
	logf("voice: opened a terminal with a Claude conversation")
	return http.StatusOK, ""
}

// ---- continuing elsewhere -----------------------------------------------------------------------------------------

// claudeResumeArgs are Claude Code's arguments that continue conversation id as a copy of its own (--fork-session:
// Orbit's process may still hold it). One that carried a meeting's words gets neither the web nor other MCP servers.
func claudeResumeArgs(id string, noWeb bool) []string {
	a := []string{"--resume", id, "--fork-session"}
	if noWeb {
		a = append(a, "--strict-mcp-config", "--disallowedTools", "WebSearch,WebFetch")
	}
	return a
}

// claudeResume is the line to paste in a terminal to continue conversation id there, in its folder ("" without an
// id): PowerShell's on Windows, a POSIX shell's on a Mac and in WSL.
func claudeResume(p claudePlace, id string, noWeb bool) string {
	if !claudecode.ValidSession(id) {
		return ""
	}
	cmd := "claude " + strings.Join(claudeResumeArgs(id, noWeb), " ")
	switch {
	case p.Dir == "":
		return cmd
	case goos == "windows" && !p.WSL:
		return "cd " + psQuote(p.Dir) + "; " + cmd
	}
	return "cd " + shQuote(p.Dir) + " && " + cmd
}

// shQuote is s in single quotes for a POSIX shell.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// psQuote is s in single quotes for PowerShell (which also ends them at the typographic single quotes: doubled too).
func psQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		if strings.ContainsRune("'‘’‚‛", r) {
			b.WriteRune(r)
		}
		b.WriteRune(r)
	}
	b.WriteByte('\'')
	return b.String()
}

// claudeTermCmd is the program, its arguments and folder that open a terminal window continuing conversation id of
// place p: Windows Terminal (wt: its path, "" = none) with a new tab, else a console of its own. On Windows Claude
// Code (exe) starts directly in the folder; in WSL wsl.exe (its path) starts a login shell in the folder that runs
// it (so the user's PATH finds Claude Code). No shell ever reads anything but fixed words and the checked id; the
// folder goes as an argument of its own. Anything with a ";" (Windows Terminal's separator) opens in a console.
func claudeTermCmd(p claudePlace, id string, noWeb bool, exe, wt, wsl string) (string, []string, string, error) {
	if !claudecode.ValidSession(id) {
		return "", nil, "", errors.New("That isn’t a conversation’s id.")
	}
	rest := claudeResumeArgs(id, noWeb)
	var cmd []string
	dir := ""
	if p.WSL {
		switch {
		case wsl == "":
			return "", nil, "", errors.New("WSL isn’t installed on this PC.")
		case p.Distro != "" && !wslDistroRe.MatchString(p.Distro), !strings.HasPrefix(p.Dir, "/"),
			strings.ContainsFunc(p.Dir, unicode.IsControl):
			return "", nil, "", errors.New("This conversation’s place in WSL can’t be opened.")
		}
		cmd = []string{wsl}
		if p.Distro != "" {
			cmd = append(cmd, "-d", p.Distro)
		}
		cmd = append(cmd, "--cd", p.Dir, "--exec", "bash", "-lic", "exec claude "+strings.Join(rest, " "))
	} else {
		if exe == "" || p.Dir == "" || strings.ContainsFunc(p.Dir, unicode.IsControl) {
			return "", nil, "", errors.New(chatErrGone)
		}
		cmd, dir = append([]string{exe}, rest...), p.Dir
	}
	if wt != "" && !strings.Contains(strings.Join(cmd, " ")+p.Dir, ";") {
		a := []string{"new-tab"}
		if dir != "" {
			a = append(a, "-d", dir)
		}
		return wt, append(append(a, "--"), cmd...), dir, nil
	}
	return cmd[0], cmd[1:], dir, nil
}
