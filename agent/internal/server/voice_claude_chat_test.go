// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
)

// chatSupported: voice (so asking Claude) works here, as on Windows.
func chatSupported(t *testing.T) {
	old := voiceSupported
	t.Cleanup(func() { voiceSupported = old })
	voiceSupported = func() bool { return true }
}

func newChatEnv(t *testing.T) *claudeEnv {
	ce := newClaudeEnv(t)
	chatSupported(t)
	return ce
}

// chat is GET /api/voice/claude/chat.
func (ce *claudeEnv) chat(t *testing.T) chatView {
	t.Helper()
	w := ce.req("GET", "/api/voice/claude/chat", local, testKey, "")
	if w.Code != 200 {
		t.Fatalf("chat: %d %s", w.Code, w.Body)
	}
	var cv chatView
	if err := json.Unmarshal(w.Body.Bytes(), &cv); err != nil {
		t.Fatal(err)
	}
	return cv
}

// post is a POST to the chat's routes: its status and error.
func (ce *claudeEnv) post(path, body string) (int, string) {
	w := ce.req("POST", "/api/voice/claude/chat"+path, local, testKey, body)
	var out struct {
		Error string `json:"error"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out.Error
}

// lastTurn is the chat's newest turn.
func (ce *claudeEnv) lastTurn(t *testing.T) chatTurn {
	t.Helper()
	cv := ce.chat(t)
	if len(cv.Turns) == 0 {
		t.Fatal("no turn")
	}
	return cv.Turns[len(cv.Turns)-1]
}

// answered waits until no answer is being written.
func (ce *claudeEnv) answered(t *testing.T) {
	t.Helper()
	claudeWait(t, "the answer", func() bool {
		if ce.v.claudeBusy() {
			return false
		}
		cv := ce.v.chatView()
		return len(cv.Turns) == 0 || cv.Turns[len(cv.Turns)-1].State != turnAsking
	})
	if !ce.v.meetOn() { // a meeting's session keeps a goroutine of its own
		ce.v.claude.answers.Wait()
	}
}

func fakeID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// A typed question: its turn shows at once, the answer grows as it streams, what Claude does shows in status, and
// the turn ends done with the whole answer and the conversation's id. It's never read aloud and opens no follow-up
// window; a spoken one is read aloud and marked voice; Quick search's is read aloud as before.
func TestClaudeChatTurns(t *testing.T) {
	ce := newChatEnv(t)
	ce.say = func(string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		return []claudecode.Line{{Kind: claudecode.Message}, {Kind: claudecode.Text, Text: "Let me look."},
				{Kind: claudecode.Tool, Tool: "WebSearch"}, {Kind: claudecode.Message},
				{Kind: claudecode.Text, Text: "Sunny. "}, {Kind: claudecode.Text, Text: "Warm too."}},
			claudecode.ResultInfo{Text: "Sunny. Warm too.", Subtype: "success"}, nil
	}
	ce.step = make(chan struct{})
	cv := ce.chat(t)
	if !cv.On || cv.Busy || cv.Meeting || cv.Session != "" || cv.Where != "pc" || cv.Dir != ce.cfg.Get().Voice.Claude.Dir ||
		!cv.Web || cv.Resume != "" || len(cv.Turns) != 0 || len(cv.Past) != 0 {
		t.Fatalf("empty chat %+v", cv)
	}
	w := ce.req("POST", "/api/voice/claude/chat", local, testKey, `{"q":"  weather\nin Paris?  "}`)
	var out struct {
		OK   bool `json:"ok"`
		Turn int  `json:"turn"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if w.Code != 200 || !out.OK || out.Turn == 0 {
		t.Fatalf("ask: %d %s", w.Code, w.Body)
	}
	tr := ce.lastTurn(t)
	if tr.ID != out.Turn || tr.Q != "weather\nin Paris?" || tr.State != turnAsking || tr.A != "" || tr.Voice || tr.At == 0 {
		t.Fatalf("asking %+v", tr)
	}
	claudeWait(t, "Claude asked", func() bool { f := ce.conv(0); return f != nil && len(f.questions()) == 1 })
	step := func(want func(chatTurn) bool) {
		t.Helper()
		ce.step <- struct{}{}
		claudeWait(t, "a step", func() bool { return want(ce.lastTurn(t)) })
	}
	step(func(tr chatTurn) bool { return tr.A == "" })
	step(func(tr chatTurn) bool { return tr.A == "Let me look." })
	step(func(tr chatTurn) bool { return tr.Status == "Searching the web…" })
	step(func(tr chatTurn) bool { return tr.A == "" && tr.Status == "Searching the web…" }) // the preamble goes
	step(func(tr chatTurn) bool { return tr.A == "Sunny." && tr.Status == "" })
	step(func(tr chatTurn) bool { return tr.A == "Sunny. Warm too." && tr.State == turnAsking })
	if !ce.chat(t).Busy {
		t.Fatal("not busy while answering")
	}
	ce.step <- struct{}{}
	ce.answered(t)
	cv = ce.chat(t)
	if tr := cv.Turns[0]; tr.State != turnDone || tr.A != "Sunny. Warm too." || tr.Status != "" || tr.Error != "" {
		t.Fatalf("done %+v", tr)
	}
	if cv.Session != fakeID(0) || cv.Busy || cv.Resume != "claude --resume "+fakeID(0)+" --fork-session" && goos != "windows" {
		t.Fatalf("after %+v", cv)
	}
	if !strings.HasSuffix(cv.Resume, "; claude --resume "+fakeID(0)+" --fork-session") {
		t.Fatalf("resume %q", cv.Resume)
	}
	if said := ce.speech.spoken(); len(said) != 0 {
		t.Fatalf("a typed question was read aloud: %q", said)
	}
	if ce.v.claudeFollowing() {
		t.Fatal("a typed question opened the follow-up window")
	}
	if c, ok := ce.card(claudeCardID); !ok || c.Text != "Sunny. Warm too." {
		t.Fatalf("card %+v", c)
	}

	// spoken: read aloud, marked voice, the same conversation
	close(ce.step)
	f := ce.conv(0)
	f.mu.Lock()
	f.say = answers("Four.")
	f.mu.Unlock()
	ce.v.claudeAsk("two plus two?")
	ce.answered(t)
	tr = ce.lastTurn(t)
	if !tr.Voice || tr.State != turnDone || tr.A != "Four." || len(ce.speech.spoken()) == 0 {
		t.Fatalf("spoken %+v said %q", tr, ce.speech.spoken())
	}
	// Quick search: read aloud as before, not voice
	n := len(ce.speech.spoken())
	if w := ce.req("POST", "/api/intent/ask", local, testKey, `{"text":"and three?"}`); w.Code != 200 {
		t.Fatalf("quick search %d", w.Code)
	}
	ce.answered(t)
	tr = ce.lastTurn(t)
	if tr.Voice || tr.Q != "and three?" || len(ce.speech.spoken()) == n {
		t.Fatalf("quick search %+v", tr)
	}
	if cv := ce.chat(t); len(cv.Turns) != 3 || cv.Session != fakeID(0) || len(ce.convs) != 1 {
		t.Fatalf("one conversation: %+v, %d processes", cv, len(ce.convs))
	}
}

// Stopping, an error, and a question asked while another is answered.
func TestClaudeChatStopError(t *testing.T) {
	ce := newChatEnv(t)
	ce.step = make(chan struct{})
	ce.say = answers("A long answer.")
	ce.post("", `{"q":"first?"}`)
	claudeWait(t, "Claude asked", func() bool { f := ce.conv(0); return f != nil && len(f.questions()) == 1 })
	ce.step <- struct{}{}
	ce.step <- struct{}{}
	claudeWait(t, "some text", func() bool { return ce.lastTurn(t).A != "" })
	if code, _ := ce.post("/stop", ""); code != 200 {
		t.Fatalf("stop %d", code)
	}
	ce.answered(t)
	if tr := ce.lastTurn(t); tr.State != turnStopped || tr.A != "A long" {
		t.Fatalf("stopped %+v", tr)
	}
	if code, _ := ce.post("/stop", ""); code != 200 { // nothing going on: still fine
		t.Fatalf("stop again %d", code)
	}

	// an error
	ce.answerWith(nil, func(string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		return nil, claudecode.ResultInfo{IsError: true, Text: "Not signed in", Duration: 300}, nil
	})
	ce.post("", `{"q":"second?"}`)
	ce.answered(t)
	if tr := ce.lastTurn(t); tr.State != turnError || tr.Error != "Claude: Not signed in" || tr.Q != "second?" {
		t.Fatalf("error %+v", tr)
	}

	// two in a row: the first is stopped by the second, both are there, in order
	step := make(chan struct{})
	ce.answerWith(step, answers("Yes."))
	ce.post("", `{"q":"third?"}`)
	claudeWait(t, "asked", func() bool { return slices.Contains(ce.lastConvQuestions(), "third?") })
	ce.post("", `{"q":"fourth?"}`)
	close(step)
	ce.answered(t)
	cv := ce.chat(t)
	if len(cv.Turns) != 4 || cv.Turns[2].Q != "third?" || cv.Turns[2].State != turnStopped ||
		cv.Turns[3].Q != "fourth?" || cv.Turns[3].State != turnDone || cv.Turns[3].A != "Yes." || cv.Turns[3].ID <= cv.Turns[2].ID {
		t.Fatalf("turns %+v", cv.Turns)
	}
}

// answerWith makes every process, running or new, answer with say, waiting for step between lines (nil: not).
func (ce *claudeEnv) answerWith(step chan struct{}, say func(string) ([]claudecode.Line, claudecode.ResultInfo, error)) {
	ce.mu.Lock()
	defer ce.mu.Unlock()
	ce.say, ce.step = say, step
	for _, f := range ce.convs {
		f.mu.Lock()
		f.say, f.step = say, step
		f.mu.Unlock()
	}
}

// lastConvQuestions are the newest process's questions.
func (ce *claudeEnv) lastConvQuestions() []string {
	ce.mu.Lock()
	n := len(ce.convs)
	ce.mu.Unlock()
	if n == 0 {
		return nil
	}
	return ce.conv(n - 1).questions()
}

// The past list: newest first, at most 20, kept in a file (0600, never an answer), read back by the next Orbit
// (with the conversation that was going on); a broken file is ignored.
func TestClaudeChatPast(t *testing.T) {
	ce := newChatEnv(t)
	ce.say = answers("The secret answer.")
	for i := range chatPastMax + 2 {
		ce.post("", fmt.Sprintf(`{"q":"question %d %s"}`, i, strings.Repeat("x", 100)))
		ce.answered(t)
		if code, _ := ce.post("/new", ""); code != 200 {
			t.Fatalf("new %d", code)
		}
	}
	cv := ce.chat(t)
	if len(cv.Past) != chatPastMax || cv.Session != "" || len(cv.Turns) != 0 {
		t.Fatalf("past %d, %+v", len(cv.Past), cv)
	}
	p := cv.Past[0]
	if p.Session != fakeID(chatPastMax+1) || !strings.HasPrefix(p.Title, fmt.Sprintf("question %d x", chatPastMax+1)) ||
		len([]rune(p.Title)) != chatTitleMax || p.Meeting || p.Where != "pc" || p.Dir != ce.cfg.Get().Voice.Claude.Dir ||
		!strings.Contains(p.Resume, "--resume "+p.Session) || p.At == 0 || cv.Past[19].Session != fakeID(2) {
		t.Fatalf("past[0] %+v, past[19] %+v", p, cv.Past[19])
	}
	for i := 1; i < len(cv.Past); i++ {
		if cv.Past[i].At > cv.Past[i-1].At {
			t.Fatal("not newest first")
		}
	}
	file := filepath.Join(claudeDir(), chatFileName)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if strings.Contains(string(b), "secret") {
		t.Fatalf("an answer in the file: %s", b)
	}

	// one going on, then Orbit restarts: it's the newest past one
	ce.post("", `{"q":"still going"}`)
	ce.answered(t)
	running := ce.chat(t).Session
	restart := func() {
		c := &ce.v.claude
		c.mu.Lock()
		c.chat, c.conv, c.past, c.pastRead = nil, nil, nil, false
		c.mu.Unlock()
	}
	restart()
	cv = ce.chat(t)
	if cv.Session != "" || len(cv.Past) != chatPastMax || cv.Past[0].Session != running || cv.Past[0].Title != "still going" ||
		cv.Past[1].Session != fakeID(chatPastMax+1) {
		t.Fatalf("after a restart %+v", cv.Past[:2])
	}
	// a broken file is ignored
	os.WriteFile(file, []byte(`{"past":[{"session":`), 0o600)
	restart()
	if cv := ce.chat(t); len(cv.Past) != 0 {
		t.Fatalf("broken file: %+v", cv.Past)
	}
	// entries that aren't right are left out
	os.WriteFile(file, []byte(`{"past":[{"session":"not-an-id","title":"a","where":"pc","dir":"/x"},`+
		`{"session":"`+fakeID(7)+`","title":"b","where":"moon","dir":"/x"},`+
		`{"session":"`+fakeID(8)+`","title":"c","where":"wsl","dir":"C:\\x"},`+
		`{"session":"`+fakeID(9)+`","title":"d","where":"wsl","distro":"Ubuntu","dir":"/home/a","at":5}]}`), 0o600)
	restart()
	if cv := ce.chat(t); len(cv.Past) != 1 || cv.Past[0].Session != fakeID(9) || cv.Past[0].Where != "wsl" ||
		cv.Past[0].Resume != "cd '/home/a' && claude --resume "+fakeID(9)+" --fork-session" {
		t.Fatalf("checked entries: %+v", cv.Past)
	}
}

// Continuing a past conversation: the next question starts Claude Code with --resume in its folder; a meeting's
// comes back without the web and the meeting's tools; refusals.
func TestClaudeChatContinue(t *testing.T) {
	ce := newChatEnv(t)
	other := t.TempDir()
	c := &ce.v.claude
	c.mu.Lock()
	c.pastRead = true
	c.past = []chatPast{
		{Session: fakeID(50), Title: "plain one", At: 3, Where: "pc", Dir: other},
		{Session: fakeID(51), Title: "Meeting 8 Dec 10:00", At: 2, Meeting: true, Where: "pc", Dir: other, NoWeb: true},
		{Session: fakeID(52), Title: "in WSL", At: 1, Where: "wsl", Dir: "/home/a"},
		{Session: fakeID(53), Title: "gone", At: 0, Where: "pc", Dir: filepath.Join(other, "gone")},
	}
	c.mu.Unlock()
	for _, tc := range []struct {
		body string
		code int
		err  string
	}{
		{`{"session":"` + fakeID(99) + `"}`, 404, chatErrUnknown},
		{`{"session":"nope"}`, 404, chatErrUnknown},
		{`{"session":"` + fakeID(52) + `"}`, 409, "This conversation ran in WSL. Choose WSL in Settings to continue it here."},
		{`{"session":"` + fakeID(53) + `"}`, 409, chatErrGone},
	} {
		if code, err := ce.post("/continue", tc.body); code != tc.code || err != tc.err {
			t.Errorf("%s: %d %q", tc.body, code, err)
		}
	}
	// a running conversation goes to the past list when another is continued
	ce.post("", `{"q":"now"}`)
	ce.answered(t)
	if code, err := ce.post("/continue", `{"session":"`+fakeID(50)+`"}`); code != 200 {
		t.Fatalf("continue %d %s", code, err)
	}
	cv := ce.chat(t)
	if cv.Session != fakeID(50) || cv.Dir != other || !cv.Web || len(cv.Turns) != 0 || cv.Past[0].Session != fakeID(0) ||
		slices.ContainsFunc(cv.Past, func(p chatPastView) bool { return p.Session == fakeID(50) }) {
		t.Fatalf("continued %+v", cv)
	}
	if ce.conv(0).Alive() {
		t.Fatal("the old process stayed")
	}
	ce.post("", `{"q":"and then?"}`)
	ce.answered(t)
	o := ce.opts[1]
	if o.Resume != fakeID(50) || o.Dir != other || o.NoWeb || len(o.MCPServers) != 0 {
		t.Fatalf("resumed with %+v", o)
	}
	if cv := ce.chat(t); cv.Session != fakeID(50) || len(cv.Turns) != 1 || cv.Turns[0].State != turnDone || cv.Turns[0].A != "Four." {
		t.Fatalf("after %+v", cv)
	}
	// a meeting's: no web, no meeting tools, never gets the web; its questions are logged without words
	if code, _ := ce.post("/continue", `{"session":"`+fakeID(51)+`"}`); code != 200 {
		t.Fatal(code)
	}
	if cv := ce.chat(t); cv.Web || cv.Session != fakeID(51) || !strings.Contains(cv.Resume, "--disallowedTools WebSearch,WebFetch") {
		t.Fatalf("meeting's %+v", cv)
	}
	logs := captureLogs(t)
	ce.post("", `{"q":"what did they decide?"}`)
	ce.answered(t)
	o = ce.opts[2]
	if o.Resume != fakeID(51) || !o.NoWeb || o.MCPConfig != "" || len(o.MCPServers) != 0 {
		t.Fatalf("meeting's resumed with %+v", o)
	}
	if l := logs(); strings.Contains(l, "what did they decide") || !strings.Contains(l, "asked Claude in a meeting") {
		t.Fatalf("logged %q", l)
	}
	// continuing the running one changes nothing; off: refused
	if code, _ := ce.post("/continue", `{"session":"`+fakeID(51)+`"}`); code != 200 || len(ce.convs) != 3 {
		t.Fatal("continuing the running one")
	}
	ce.cfg.Update(func(c *config.Config) error { c.Voice.Claude.Enabled = false; return nil })
	if code, err := ce.post("/continue", `{"session":"`+fakeID(50)+`"}`); code != 409 || err != chatErrOff {
		t.Fatalf("off: %d %q", code, err)
	}
}

// The idle end: the process ends, the conversation stays, and the next question continues it with --resume; one
// whose process ended more than claudeStale ago isn't continued: a new one starts. A conversation that can't be
// continued ends, and the next question starts a new one.
func TestClaudeChatIdle(t *testing.T) {
	ce := newChatEnv(t)
	oldStale := claudeStale
	t.Cleanup(func() { claudeStale = oldStale })
	claudeIdle = 30 * time.Millisecond
	ce.v.claudeAsk("first?")
	ce.answered(t)
	claudeWait(t, "the idle end", func() bool { return !ce.conv(0).Alive() })
	cv := ce.chat(t)
	if cv.Session != fakeID(0) || len(cv.Turns) != 1 {
		t.Fatalf("after the idle end %+v", cv)
	}
	ce.v.claudeAsk("second?")
	ce.answered(t)
	if o := ce.opts[1]; o.Resume != fakeID(0) {
		t.Fatalf("not continued: %+v", o)
	}
	if cv := ce.chat(t); cv.Session != fakeID(0) || len(cv.Turns) != 2 || len(cv.Past) != 0 {
		t.Fatalf("continued %+v", cv)
	}
	// stale
	claudeWait(t, "the idle end", func() bool { return !ce.conv(1).Alive() })
	claudeStale = time.Hour
	ce.v.claude.mu.Lock()
	ce.v.claude.chat.last = time.Now().Add(-2 * time.Hour)
	ce.v.claude.mu.Unlock()
	ce.v.claudeAsk("third?")
	ce.answered(t)
	if o := ce.opts[2]; o.Resume != "" {
		t.Fatalf("a stale one continued: %+v", o)
	}
	cv = ce.chat(t)
	if cv.Session != fakeID(2) || len(cv.Turns) != 1 || len(cv.Past) != 1 || cv.Past[0].Session != fakeID(0) {
		t.Fatalf("after a stale one %+v", cv)
	}

	// can't be continued
	if code, _ := ce.post("/continue", `{"session":"`+fakeID(0)+`"}`); code != 200 {
		t.Fatal(code)
	}
	ce.mu.Lock()
	ce.say = func(string) ([]claudecode.Line, claudecode.ResultInfo, error) {
		return nil, claudecode.ResultInfo{}, errors.New("Claude Code stopped: No conversation found with session ID: x")
	}
	ce.mu.Unlock()
	ce.post("", `{"q":"go on?"}`)
	ce.answered(t)
	cv = ce.chat(t)
	if cv.Session != "" || len(cv.Turns) != 1 || cv.Turns[0].State != turnError ||
		cv.Turns[0].Error != "Couldn't continue the conversation. Ask again to start a new one." || cv.Past[0].Session != fakeID(0) {
		t.Fatalf("after a failed resume %+v", cv)
	}
	ce.mu.Lock()
	ce.say = answers("Fresh.")
	ce.mu.Unlock()
	ce.post("", `{"q":"again?"}`)
	ce.answered(t)
	if o := ce.lastOpts(); o.Resume != "" {
		t.Fatalf("resumed again: %+v", o)
	}
	if cv := ce.chat(t); cv.Session == "" || cv.Session == fakeID(0) || len(cv.Turns) != 2 || cv.Turns[1].A != "Fresh." {
		t.Fatalf("fresh %+v", cv)
	}
}

func (ce *claudeEnv) lastOpts() claudecode.Options {
	ce.mu.Lock()
	defer ce.mu.Unlock()
	return ce.opts[len(ce.opts)-1]
}

// Every route is this PC's only, and each refuses what it can't do.
func TestClaudeChatRefusals(t *testing.T) {
	ce := newChatEnv(t)
	for _, r := range [][2]string{{"GET", ""}, {"POST", ""}, {"POST", "/stop"}, {"POST", "/new"}, {"POST", "/continue"}, {"POST", "/terminal"}} {
		if w := ce.req(r[0], "/api/voice/claude/chat"+r[1], tsPeer, testKey, `{}`); w.Code != 403 {
			t.Errorf("%s %s from a peer: %d", r[0], r[1], w.Code)
		}
	}
	for _, tc := range []struct {
		body string
		code int
		err  string
	}{
		{`{"q":"   "}`, 400, "Type a question first."},
		{`{"q":"` + strings.Repeat("é", chatAskMax+1) + `"}`, 400, "That’s too long to ask."},
		{`{"q":`, 400, ""},
	} {
		if code, err := ce.post("", tc.body); code != tc.code || tc.err != "" && err != tc.err {
			t.Errorf("%.20s: %d %q", tc.body, code, err)
		}
	}
	if code, _ := ce.post("", `{"q":"`+strings.Repeat("é", chatAskMax)+`"}`); code != 200 {
		t.Errorf("2000 characters: %d", code)
	}
	ce.answered(t)
	// Claude Code not found
	ce.mu.Lock()
	ce.findErr = claudecode.ErrNotFound
	ce.mu.Unlock()
	ce.v.claude.mu.Lock()
	ce.v.claude.foundAt = time.Time{}
	ce.v.claude.mu.Unlock()
	if code, err := ce.post("", `{"q":"hi"}`); code != 409 || err != chatErrMissing {
		t.Errorf("not found: %d %q", code, err)
	}
	// off
	ce.cfg.Update(func(c *config.Config) error { c.Voice.Claude.Enabled = false; return nil })
	if code, err := ce.post("", `{"q":"hi"}`); code != 409 || err != chatErrOff {
		t.Errorf("off: %d %q", code, err)
	}
	if cv := ce.chat(t); cv.On {
		t.Error("on while off")
	}
	// the terminal: Windows only, a known conversation
	if code, err := ce.post("/terminal", `{"session":"`+fakeID(99)+`"}`); code != 404 || err != chatErrUnknown {
		t.Errorf("terminal, unknown: %d %q", code, err)
	}
	goos = "darwin"
	if code, err := ce.post("/terminal", `{"session":"`+fakeID(0)+`"}`); code != 409 || err != chatErrTerm {
		t.Errorf("terminal on a Mac: %d %q", code, err)
	}
}

// The terminal opens with a fixed argument list (a fake here: never a real window).
func TestClaudeChatTerminal(t *testing.T) {
	ce := newChatEnv(t)
	oldRun, oldFind := claudeTermRun, claudeTermFind
	t.Cleanup(func() { claudeTermRun, claudeTermFind = oldRun, oldFind })
	var ran [][]string
	claudeTermRun = func(name string, args []string, dir string) error {
		ran = append(ran, append([]string{dir, name}, args...))
		return nil
	}
	claudeTermFind = func(name string) string {
		if name == "wt.exe" {
			return `C:\wt.exe`
		}
		return ""
	}
	ce.post("", `{"q":"hi"}`)
	ce.answered(t)
	dir := ce.cfg.Get().Voice.Claude.Dir
	if code, err := ce.post("/terminal", `{"session":"`+fakeID(0)+`"}`); code != 200 {
		t.Fatalf("terminal %d %q", code, err)
	}
	if len(ran) != 1 || !slices.Equal(ran[0], []string{dir, `C:\wt.exe`, "new-tab", "-d", dir, "--", `C:\claude.exe`, "--resume", fakeID(0), "--fork-session"}) {
		t.Fatalf("ran %q", ran)
	}
	claudeTermRun = func(string, []string, string) error { return errors.New("no") }
	if code, err := ce.post("/terminal", `{"session":"`+fakeID(0)+`"}`); code != 500 || err != "Couldn’t open a terminal." {
		t.Fatalf("failed: %d %q", code, err)
	}
}

// claudeTermCmd for both places, with and without Windows Terminal.
func TestClaudeTermCmd(t *testing.T) {
	id := fakeID(1)
	pc := claudePlace{Dir: `C:\Users\A\My stuff`}
	cmd := func(p claudePlace, noWeb bool, wt string) []string {
		t.Helper()
		name, args, dir, err := claudeTermCmd(p, id, noWeb, `C:\claude.exe`, wt, `C:\Windows\System32\wsl.exe`)
		if err != nil {
			t.Fatal(err)
		}
		return append([]string{dir, name}, args...)
	}
	for _, tc := range []struct {
		p     claudePlace
		noWeb bool
		wt    string
		want  []string
	}{
		{pc, false, `C:\wt.exe`, []string{pc.Dir, `C:\wt.exe`, "new-tab", "-d", pc.Dir, "--", `C:\claude.exe`, "--resume", id, "--fork-session"}},
		{pc, false, "", []string{pc.Dir, `C:\claude.exe`, "--resume", id, "--fork-session"}},
		{claudePlace{Dir: `C:\a;b`}, false, `C:\wt.exe`, []string{`C:\a;b`, `C:\claude.exe`, "--resume", id, "--fork-session"}},
		{pc, true, "", []string{pc.Dir, `C:\claude.exe`, "--resume", id, "--fork-session", "--strict-mcp-config", "--disallowedTools", "WebSearch,WebFetch"}},
		{claudePlace{WSL: true, Distro: "Ubuntu-20.04", Dir: "/home/a/my code"}, false, `C:\wt.exe`, []string{"", `C:\wt.exe`, "new-tab", "--",
			`C:\Windows\System32\wsl.exe`, "-d", "Ubuntu-20.04", "--cd", "/home/a/my code", "--exec", "bash", "-lic", "exec claude --resume " + id + " --fork-session"}},
		{claudePlace{WSL: true, Dir: "/home/a"}, true, "", []string{"", `C:\Windows\System32\wsl.exe`, "--cd", "/home/a", "--exec", "bash", "-lic",
			"exec claude --resume " + id + " --fork-session --strict-mcp-config --disallowedTools WebSearch,WebFetch"}},
	} {
		if got := cmd(tc.p, tc.noWeb, tc.wt); !slices.Equal(got, tc.want) {
			t.Errorf("%+v:\n got %q\nwant %q", tc.p, got, tc.want)
		}
	}
	for _, bad := range []struct {
		p  claudePlace
		id string
	}{
		{pc, "x; rm -rf /"},
		{claudePlace{WSL: true, Distro: "a b", Dir: "/x"}, id},
		{claudePlace{WSL: true, Dir: "x"}, id},
		{claudePlace{WSL: true, Dir: "/x\ny"}, id},
		{claudePlace{}, id},
	} {
		if _, _, _, err := claudeTermCmd(bad.p, bad.id, false, `C:\claude.exe`, "", `wsl.exe`); err == nil {
			t.Errorf("took %+v %q", bad.p, bad.id)
		}
	}
}

// The line to paste: PowerShell's on Windows, a POSIX shell's on a Mac and in WSL; quotes in the folder are safe.
func TestClaudeResumeLine(t *testing.T) {
	old := goos
	t.Cleanup(func() { goos = old })
	id := fakeID(1)
	goos = "windows"
	if l := claudeResume(claudePlace{Dir: `C:\Users\O'Neil’s`}, id, false); l != `cd 'C:\Users\O''Neil’’s'; claude --resume `+id+" --fork-session" {
		t.Errorf("windows %q", l)
	}
	if l := claudeResume(claudePlace{WSL: true, Dir: "/home/o'n"}, id, true); l != `cd '/home/o'\''n' && claude --resume `+id+
		" --fork-session --strict-mcp-config --disallowedTools WebSearch,WebFetch" {
		t.Errorf("wsl %q", l)
	}
	goos = "darwin"
	if l := claudeResume(claudePlace{Dir: "/Users/a"}, id, false); l != "cd '/Users/a' && claude --resume "+id+" --fork-session" {
		t.Errorf("mac %q", l)
	}
	if claudeResume(claudePlace{Dir: "/x"}, "", false) != "" || claudeResume(claudePlace{Dir: "/x"}, "nope", false) != "" {
		t.Error("a line without an id")
	}
}

// The answer card: Reply opens the chat in the Orbit window, and the card stays.
func TestClaudeCardReply(t *testing.T) {
	ce := newChatEnv(t)
	ce.v.claudeAsk("hi?")
	ce.answered(t)
	c, ok := ce.card(claudeCardID)
	if !ok || len(c.Buttons) != 3 || c.Buttons[0].ID != "reply" || c.Buttons[0].Label != "Reply" || c.Buttons[1].ID != "copy" || c.Buttons[2].ID != "close" {
		t.Fatalf("card %+v", c)
	}
	ce.v.claudeButton("reply")
	ce.srv.intent.mu.Lock()
	open := ce.srv.intent.open
	ce.srv.intent.mu.Unlock()
	if open != "sheet:claude" || !validIntent(open) {
		t.Fatalf("intent %q", open)
	}
	if _, ok := ce.card(claudeCardID); !ok {
		t.Fatal("the card went")
	}
}

// captureLogs keeps what is logged from now on: all of it so far, as one string.
func captureLogs(t *testing.T) func() string {
	var mu sync.Mutex
	var b strings.Builder
	old := logf
	logf = func(format string, a ...any) {
		mu.Lock()
		fmt.Fprintf(&b, format+"\n", a...)
		mu.Unlock()
	}
	t.Cleanup(func() { logf = old })
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return b.String()
	}
}

// In a meeting the chat shows the meeting's conversation: its questions (spoken, typed, "Answer that"), never its
// silent turns; the plain one is left alone; New and Continue wait for its end; then it's a past one titled with
// its time, and the file has none of its words.
func TestClaudeChatMeeting(t *testing.T) {
	se := newMeetSessEnv(t)
	chatSupported(t)
	ce := se.claudeEnv
	ce.post("", `{"q":"before the meeting"}`)
	ce.answered(t)
	plain := ce.chat(t).Session
	meetPrepOn = true
	if err := se.v.meetBegin("Zoom"); err != nil {
		t.Fatal(err)
	}
	meetWait(t, "the silent first turn", func() bool { f := se.conv(1); return f != nil && len(f.questions()) == 1 })
	cv := ce.chat(t)
	if !cv.Meeting || cv.Web || len(cv.Turns) != 0 || cv.Session != fakeID(1) {
		t.Fatalf("meeting's chat %+v", cv)
	}
	se.heard("Is the Kestrel budget final?")
	ce.post("", `{"q":"what is the Kestrel budget?"}`)
	ce.answered(t)
	se.v.claudeAsk("and who owns it?")
	ce.answered(t)
	if err := se.v.meetAnswer(); err != nil {
		t.Fatal(err)
	}
	ce.answered(t)
	cv = ce.chat(t)
	if len(cv.Turns) != 3 || cv.Turns[0].Q != "what is the Kestrel budget?" || cv.Turns[0].Voice || !cv.Turns[1].Voice ||
		cv.Turns[2].Q != meetAnswerQ || cv.Turns[0].State != turnDone || cv.Session != fakeID(1) {
		t.Fatalf("meeting's turns %+v", cv.Turns)
	}
	if len(ce.speech.spoken()) != 0 {
		t.Fatal("read aloud in a meeting")
	}
	if code, err := ce.post("/new", ""); code != 409 || err != chatErrMeeting {
		t.Fatalf("new in a meeting: %d %q", code, err)
	}
	if code, err := ce.post("/continue", `{"session":"`+plain+`"}`); code != 409 || err != chatErrMeeting {
		t.Fatalf("continue in a meeting: %d %q", code, err)
	}
	se.v.meetStop("")
	cv = ce.chat(t)
	if cv.Meeting || cv.Session != plain || len(cv.Turns) != 1 || cv.Turns[0].Q != "before the meeting" {
		t.Fatalf("after the meeting %+v", cv)
	}
	p := cv.Past[0]
	if p.Session != fakeID(1) || !p.Meeting || !strings.HasPrefix(p.Title, "Meeting ") || !strings.Contains(p.Resume, "--disallowedTools") {
		t.Fatalf("past %+v", cv.Past)
	}
	b, _ := os.ReadFile(filepath.Join(claudeDir(), chatFileName))
	if strings.Contains(string(b), "Kestrel") || strings.Contains(string(b), "owns") || !strings.Contains(string(b), fakeID(1)) {
		t.Fatalf("file %s", b)
	}
	// continued later: no web, no meeting tools
	if code, _ := ce.post("/continue", `{"session":"`+fakeID(1)+`"}`); code != 200 {
		t.Fatal(code)
	}
	ce.post("", `{"q":"remind me?"}`)
	ce.answered(t)
	if o := ce.lastOpts(); o.Resume != fakeID(1) || !o.NoWeb || len(o.MCPServers) != 0 || o.MCPConfig != "" {
		t.Fatalf("resumed with %+v", o)
	}
}
