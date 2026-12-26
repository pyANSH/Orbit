// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
)

type hookEnv struct {
	*env
	tok   string
	cards func() []platform.IslandCard
}

func newHookEnv(t *testing.T, idle time.Duration) hookEnv {
	cards := liveCards(t)
	e := vaultEnv(t, func(o *Options) { o.UserIdle = func() time.Duration { return idle } })
	tok := connectAgent(t, e)
	return hookEnv{e, tok, cards}
}

func (h hookEnv) hook(t *testing.T, body string) hookAnswer {
	t.Helper()
	w := h.xreq("POST", "/api/x/v1/agent/hook", h.tok, body)
	if w.Code != 200 {
		t.Fatalf("hook %s: %d %s", body, w.Code, w.Body)
	}
	var a hookAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func (h hookEnv) sessions(t *testing.T) []AgentSession {
	t.Helper()
	w := h.req("GET", "/api/agent/sessions", local, testKey, "")
	var out struct{ Sessions []AgentSession }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("sessions: %d %s", w.Code, w.Body)
	}
	return out.Sessions
}

func (h hookEnv) card(id string) *platform.IslandCard {
	for _, c := range h.cards() {
		if c.ID == id {
			return &c
		}
	}
	return nil
}

// Only when finished: a permission request is quiet (the hook gives up at once), "needs you" shows nothing, and the
// finish still shows.
func TestAgentHookFinishedOnly(t *testing.T) {
	h := newHookEnv(t, 0)
	if w := h.req("PUT", "/api/agent/settings", local, testKey, `{"finishedOnly":true}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	a := h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s1","tool":"Bash","summary":"npm test","complete":true}`)
	if a.Shown != "none" || a.Message == nil || !a.Message.Quiet || h.card("agent:"+a.Message.ID) != nil {
		t.Fatalf("permission: %+v %+v", a, a.Message)
	}
	if a := h.hook(t, `{"event":"needs","kind":"input","agent":"Claude Code","session":"s1","text":"Claude has a question for you"}`); a.Shown != "none" ||
		a.Session.State != "needs" || h.card("agent-session:orbit-mcp:s1") != nil {
		t.Fatalf("needs: %+v", a)
	}
	if a := h.hook(t, `{"event":"stop","agent":"Claude Code","session":"s1","text":"Done"}`); a.Shown != "island" || h.card("agent-session:orbit-mcp:s1") == nil {
		t.Fatalf("stop: %+v", a)
	}
}

func TestAgentHookSessions(t *testing.T) {
	h := newHookEnv(t, 0) // typing: at the PC
	if a := h.hook(t, `{"event":"start","agent":"Claude Code","session":"s1","project":"/home/me/projects/orbit"}`); a.Session.State != "idle" ||
		a.Session.Project != "orbit" || a.Session.ID != "orbit-mcp:s1" || a.Shown != "none" {
		t.Fatalf("start: %+v %+v", a, a.Session)
	}
	h.hook(t, `{"event":"prompt","agent":"Claude Code","session":"s1"}`)
	h.hook(t, `{"event":"start","agent":"Codex","session":"c1","project":"C:\\work\\billing\\"}`)
	l := h.sessions(t)
	if len(l) != 2 || l[0].State != "working" || l[0].Project != "orbit" || l[1].Project != "billing" || l[1].State != "idle" {
		t.Fatalf("list: %+v", l)
	}
	// finished: a short status on the island (the user is at the PC)
	a := h.hook(t, `{"event":"stop","agent":"Claude Code","session":"s1","text":"## Done\n\nAll **312** tests pass.\nMore."}`)
	if a.Shown != "island" || a.Session.State != "done" || a.Session.Detail != "Done" {
		t.Fatalf("stop: %+v %+v", a, a.Session)
	}
	if c := h.card("agent-session:orbit-mcp:s1"); c == nil || c.Title != "Claude Code · orbit" || c.Text != "Finished: Done" {
		t.Fatalf("status card: %+v", c)
	}
	// Claude's "waiting for your input" a minute later: the list only
	if a := h.hook(t, `{"event":"needs","kind":"idle","agent":"Claude Code","session":"s1","text":"Claude is waiting for your input"}`); a.Shown != "none" || a.Session.State != "needs" {
		t.Fatalf("idle: %+v", a)
	}
	// an MCP session of the same agent and folder is the same work: not listed twice
	h.hook(t, `{"event":"working","agent":"Claude Code","session":"mcp-1","project":"/x/orbit","source":"mcp","silent":true}`)
	h.hook(t, `{"event":"working","agent":"Cursor","session":"mcp-2","project":"/x/site","source":"mcp","silent":true}`)
	if l := h.sessions(t); len(l) != 3 || l[0].Agent != "Claude Code" || l[0].State != "needs" || l[1].Agent != "Cursor" {
		t.Fatalf("with mcp: %+v", l)
	}
	if a := h.hook(t, `{"event":"end","agent":"Claude Code","session":"s1"}`); a.Session != nil {
		t.Fatalf("end: %+v", a)
	}
	if w := h.req("DELETE", "/api/agent/sessions/orbit-mcp:c1", local, testKey, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if l := h.sessions(t); len(l) != 2 || l[0].Source != "mcp" {
		t.Fatalf("after end: %+v", l)
	}
	// bad input
	for _, b := range []string{`{"event":"nap","session":"s"}`, `{"event":"stop"}`, `{"event":"permission","session":"s"}`, `nope`} {
		if w := h.xreq("POST", "/api/x/v1/agent/hook", h.tok, b); w.Code != 400 {
			t.Fatalf("%s: %d", b, w.Code)
		}
	}
	if w := h.xreq("POST", "/api/x/v1/agent/hook", "", `{"event":"stop","session":"s"}`); w.Code != 401 {
		t.Fatalf("no token: %d", w.Code)
	}
}

func TestAgentHookPermissionAtPC(t *testing.T) {
	h := newHookEnv(t, 0)
	h.hook(t, `{"event":"prompt","agent":"Claude Code","session":"s1","project":"/p/orbit"}`)
	a := h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s1","tool":"Bash","summary":"rm -rf node_modules",
		"detail":"rm -rf node_modules\n`+"```"+` [x](http://evil)","rules":["Bash(rm -rf node_modules)"],"complete":true}`)
	m := a.Message
	if m == nil || m.State != "open" || m.Tool != "Bash" || m.Session != "orbit-mcp:s1" || a.Shown != "island" {
		t.Fatalf("permission: %+v %+v", a, m)
	}
	if m.Title != "Allow Bash: rm -rf node_modules?" || strings.Join(m.Options, "|") != "Allow once|Deny|Allow for this session|Ask in terminal" || !m.AllowText {
		t.Fatalf("question: %q %q", m.Title, m.Options)
	}
	if !strings.Contains(m.Body, "````\nrm -rf node_modules\n``` [x](http://evil)\n````") || !strings.Contains(m.Body, `orbit wants to use **Bash**`) ||
		!strings.Contains(m.Body, "**Allow for this session** also allows these until the session ends:\n\n```\nBash(rm -rf node_modules)\n```") {
		t.Fatalf("body (the command must stay in its code block): %q", m.Body)
	}
	if d := m.Expires.Sub(m.Created); d != hookWaitHere {
		t.Fatalf("waits %v at the PC", d)
	}
	c := h.card("agent:" + m.ID)
	if c == nil || c.Title != "Claude Code · orbit" || c.Text != "Bash: rm -rf node_modules" || len(c.Buttons) != 3 ||
		c.Buttons[0].Label != "Allow" || c.Buttons[1].Label != "Deny" || c.Buttons[2].Label != "Terminal" || c.Buttons[2].ID != "a3" {
		t.Fatalf("card: %+v", c)
	}
	if l := h.sessions(t); l[0].State != "needs" || l[0].Detail != "Bash: rm -rf node_modules" {
		t.Fatalf("session: %+v", l)
	}
	// Claude's own "needs your permission" notification right after: Orbit already asked, nothing more
	if a := h.hook(t, `{"event":"needs","kind":"permission","agent":"Claude Code","session":"s1","text":"Claude needs your permission"}`); a.Shown != "none" {
		t.Fatalf("needs after ask: %+v", a)
	}
	// the card's Allow answers; the hook's long poll wakes; the session works again
	h.srv.cardClicked("agent:"+m.ID, "a0")
	w := h.xreq("GET", "/api/x/v1/agent/messages/"+m.ID+"?wait=2", h.tok, "")
	var got AgentMsg
	json.Unmarshal(w.Body.Bytes(), &got)
	if got.State != "answered" || got.Answer != PermAllow || got.AnsweredBy != "Desk" {
		t.Fatalf("answered: %s", w.Body)
	}
	if l := h.sessions(t); l[0].State != "working" {
		t.Fatalf("after allow: %+v", l)
	}
	// Terminal (or ×) answers "Ask in terminal": the session still needs the user
	a = h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s1","tool":"Edit","summary":"main.go","complete":true}`)
	if strings.Join(a.Message.Options, "|") != "Allow once|Deny|Ask in terminal" {
		t.Fatalf("no session option without rules: %q", a.Message.Options)
	}
	h.srv.cardClicked("agent:"+a.Message.ID, "")
	if m := h.srv.agentFind(a.Message.ID); m.Answer != PermTerminal {
		t.Fatalf("dismissed: %+v", m)
	}
	if l := h.sessions(t); l[0].State != "needs" {
		t.Fatalf("after terminal: %+v", l)
	}
	// the agent moved on (a new prompt): a question still open is closed, its card goes
	a = h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s1","tool":"WebFetch","summary":"https://example.com"}`)
	h.hook(t, `{"event":"prompt","agent":"Claude Code","session":"s1"}`)
	if m := h.srv.agentFind(a.Message.ID); m.State != "expired" || h.card("agent:"+a.Message.ID) != nil {
		t.Fatalf("moved on: %+v", m)
	}
}

func TestAgentHookPermissionAway(t *testing.T) {
	h := newHookEnv(t, time.Hour) // no input for an hour, no desk benchmark: away
	a := h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s1","tool":"Bash","summary":"make deploy"}`)
	if a.Shown != "devices" || a.Message.Expires.Sub(a.Message.Created) != hookWaitAway {
		t.Fatalf("away: %+v", a)
	}
	// the hook's --wait caps it (never under 15 s)
	if a := h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s1","tool":"Bash","wait":1}`); a.Message.Expires.Sub(a.Message.Created) != hookWaitMin ||
		a.Message.Title != "Allow Bash?" {
		t.Fatalf("wait: %+v", a.Message)
	}
	// finished while away: a toast here (and an alert to every device)
	before := len(h.desk.notes)
	if a := h.hook(t, `{"event":"stop","agent":"Claude Code","session":"s1","text":"Deployed."}`); a.Shown != "devices" || len(h.desk.notes) != before+1 ||
		h.desk.notes[before].Text != "Finished: Deployed." {
		t.Fatalf("stop away: %+v %+v", a, h.desk.notes)
	}
	// the hook gives up: it closes its question; only with the token, and only questions of Orbit's MCP connection
	if w := h.xreq("POST", "/api/x/v1/agent/messages/"+a.Message.ID+"/close", "orbx_"+strings.Repeat("A", 43), `{}`); w.Code != 401 {
		t.Fatalf("wrong token: %d", w.Code)
	}
	if w := h.xreq("POST", "/api/x/v1/agent/messages/nope/close", h.tok, `{}`); w.Code != 404 {
		t.Fatalf("no such message: %d", w.Code)
	}
	w := h.xreq("POST", "/api/x/v1/agent/messages/"+a.Message.ID+"/close", h.tok, `{}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"state":"expired"`) {
		t.Fatalf("close: %d %s", w.Code, w.Body)
	}
}

func TestAgentHookHushed(t *testing.T) {
	h := newHookEnv(t, 0)
	if _, err := h.cfg.Update(func(c *config.Config) error { c.Agents.Muted = []string{"claude code"}; return nil }); err != nil {
		t.Fatal(err)
	}
	a := h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s1","tool":"Bash","summary":"ls"}`)
	if !a.Quiet || !a.Message.Quiet || a.Shown != "none" || h.card("agent:"+a.Message.ID) != nil {
		t.Fatalf("muted permission: %+v", a)
	}
	notes := len(h.desk.notes)
	if a := h.hook(t, `{"event":"stop","agent":"Claude Code","session":"s1","text":"ok"}`); a.Shown != "none" || !a.Quiet || len(h.desk.notes) != notes ||
		h.card("agent-session:orbit-mcp:s1") != nil {
		t.Fatalf("muted stop: %+v", a)
	}
	if l := h.sessions(t); len(l) != 1 || l[0].State != "done" { // the list still knows
		t.Fatalf("list: %+v", l)
	}
	// another agent isn't muted; silent events never show
	if a := h.hook(t, `{"event":"needs","kind":"input","agent":"Codex","session":"c","text":"Pick one"}`); a.Shown != "island" {
		t.Fatalf("codex: %+v", a)
	}
	if a := h.hook(t, `{"event":"needs","agent":"Codex","session":"c","silent":true}`); a.Shown != "none" {
		t.Fatalf("silent: %+v", a)
	}
}

func TestHookMarkdown(t *testing.T) {
	if got := mdFence("a ``` b\n````"); got != "`````\na ``` b\n````\n`````" {
		t.Fatalf("fence: %q", got)
	}
	if got := mdEscape("[x](http://e) **b** `c`"); got != `\[x\]\(http://e\) \*\*b\*\* \`+"`"+`c\`+"`" {
		t.Fatalf("escape: %q", got)
	}
	if got := projectName(`C:\Users\me\code\api\`); got != "api" {
		t.Fatal(got)
	}
	if got := firstLine("\n\n- **Done**: all good\nnext", 40); got != "Done: all good" {
		t.Fatal(got)
	}
}

// Allow applies to the whole input: what the island line doesn't show whole is allowed only from the page that
// shows it, and what is too long to show isn't allowed from Orbit at all.
func TestAgentHookPermissionReview(t *testing.T) {
	h := newHookEnv(t, 0)
	a := h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s1","tool":"Bash","summary":"ls ⏎ +1 more line","detail":"ls\nrm -rf ~","rules":["Bash(ls:*)"]}`)
	m := a.Message
	if !m.Review || strings.Join(m.Options, "|") != "Allow once|Deny|Allow for this session|Ask in terminal" || m.Title != "Allow Bash: ls ⏎ +1 more line?" ||
		!strings.Contains(m.Body, "```\nls\nrm -rf ~\n```") || !strings.Contains(m.Body, "read it before you allow it") {
		t.Fatalf("review: %+v", m)
	}
	c := h.card("agent:" + m.ID)
	if c == nil || len(c.Buttons) != 3 || c.Buttons[0].ID != "open" || c.Buttons[0].Label != "Review" || c.Buttons[1].Label != "Deny" || c.Buttons[2].Label != "Terminal" {
		t.Fatalf("card offers Allow: %+v", c)
	}
	// cut: no Allow anywhere (nor "for this session")
	a = h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s2","tool":"Write","summary":"big.txt","detail":"x","cut":9000,"complete":true,"rules":["Write"]}`)
	if strings.Join(a.Message.Options, "|") != "Deny|Ask in terminal" || !strings.Contains(a.Message.Body, "9000 more characters aren't shown") {
		t.Fatalf("cut: %+v", a.Message)
	}
	if c := h.card("agent:" + a.Message.ID); c == nil || len(c.Buttons) != 3 || c.Buttons[0].Label != "Review" || c.Buttons[1].Label != "Deny" {
		t.Fatalf("cut card: %+v", c)
	}
	// Orbit cuts what is too long itself
	a = h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s3","tool":"Bash","summary":"x","complete":true,"detail":"`+strings.Repeat("x", hookMaxDetail+10)+`"}`)
	if strings.Join(a.Message.Options, "|") != "Deny|Ask in terminal" || !strings.Contains(a.Message.Body, "10 more characters") {
		t.Fatalf("server cut: %v", a.Message.Options)
	}
	// a title too long for the card: the tool only, and Review
	a = h.hook(t, `{"event":"permission","agent":"Claude Code","session":"s4","tool":"github/create_pull_request_review_comment_reply","summary":"`+strings.Repeat("y", 60)+`","detail":"`+strings.Repeat("y", 60)+`","complete":true}`)
	if a.Message.Title != "Allow github/create_pull_request_review_comment_reply?" || !a.Message.Review {
		t.Fatalf("long title: %+v", a.Message)
	}
}

func TestAgentHookAsksLimits(t *testing.T) {
	h := newHookEnv(t, 0)
	ask := func(sess, tool string) (int, AgentMsg) {
		w := h.xreq("POST", "/api/x/v1/agent/hook", h.tok, `{"event":"permission","agent":"Claude Code","session":"`+sess+`","tool":"`+tool+`","summary":"x","detail":"x","complete":true}`)
		var a hookAnswer
		json.Unmarshal(w.Body.Bytes(), &a)
		if a.Message == nil {
			return w.Code, AgentMsg{}
		}
		return w.Code, *a.Message
	}
	// one per session: a new request closes the one before
	_, first := ask("s0", "Bash")
	_, second := ask("s0", "Edit")
	if h.srv.agentFind(first.ID).State != "expired" || h.srv.agentFind(second.ID).State != "open" || h.card("agent:"+first.ID) != nil {
		t.Fatal("previous request still open")
	}
	// the tool ran (answered in the terminal): its question closes; another tool's doesn't
	h.hook(t, `{"event":"tool_done","agent":"Claude Code","session":"s0","tool":"Bash"}`)
	if h.srv.agentFind(second.ID).State != "open" {
		t.Fatal("closed by another tool")
	}
	if a := h.hook(t, `{"event":"tool_done","agent":"Claude Code","session":"s0","tool":"Edit"}`); h.srv.agentFind(second.ID).State != "expired" || a.Session.State != "working" {
		t.Fatalf("tool_done: %+v", a.Session)
	}
	// at most hookMaxAsks open: more go to the terminal at once
	for i := range hookMaxAsks {
		if code, _ := ask("p"+strconv.Itoa(i), "Bash"); code != 200 {
			t.Fatalf("ask %d: %d", i, code)
		}
	}
	if code, m := ask("p-extra", "Bash"); code != 409 || m.ID != "" {
		t.Fatalf("over the cap: %d", code)
	}
}

func TestAgentHookEviction(t *testing.T) {
	h := newHookEnv(t, 0)
	for i := range hookMaxSessions {
		ev := "prompt"
		if i == 5 {
			ev = "stop" // the only finished one, not the oldest
		}
		h.hook(t, `{"event":"`+ev+`","agent":"A","session":"w`+strconv.Itoa(i)+`"}`)
	}
	h.hook(t, `{"event":"prompt","agent":"A","session":"new"}`)
	l := h.sessions(t)
	ids := map[string]bool{}
	for _, x := range l {
		ids[x.ID] = true
	}
	if len(l) != hookMaxSessions || ids["orbit-mcp:w5"] || !ids["orbit-mcp:w0"] || !ids["orbit-mcp:new"] {
		t.Fatalf("evicted the wrong one: %d %v", len(l), ids)
	}
}

// Session steps (PROTOCOL 42.4): prompts and tools that ran, the last 20, in memory; never shown or notified.
func TestAgentHookSteps(t *testing.T) {
	h := newHookEnv(t, 0)
	h.hook(t, `{"event":"start","agent":"Gemini CLI","session":"g1","project":"/p/site"}`)
	h.hook(t, `{"event":"prompt","agent":"Gemini CLI","session":"g1","text":"Fix the header on mobile"}`)
	h.hook(t, `{"event":"prompt","agent":"Gemini CLI","session":"g1"}`) // no text: no step
	a := h.hook(t, `{"event":"tool_done","agent":"Gemini CLI","session":"g1","tool":"run_shell_command","summary":"npm test"}`)
	if a.Shown != "none" || len(a.Session.Steps) != 2 {
		t.Fatalf("steps: %+v", a.Session)
	}
	if s := a.Session.Steps; s[0].Kind != "prompt" || s[0].Text != "Fix the header on mobile" || s[1].Kind != "tool" || s[1].Tool != "run_shell_command" || s[1].Text != "npm test" || s[1].At.IsZero() {
		t.Fatalf("steps: %+v", s)
	}
	if len(h.cards()) != 0 {
		t.Fatalf("a step was shown: %+v", h.cards())
	}
	for i := range 30 {
		h.hook(t, `{"event":"tool_done","agent":"Gemini CLI","session":"g1","tool":"read_file","summary":"f`+strconv.Itoa(i)+`.go"}`)
	}
	l := h.sessions(t)
	if len(l) != 1 || len(l[0].Steps) != hookMaxSteps || l[0].Steps[0].Text != "f10.go" || l[0].Steps[hookMaxSteps-1].Text != "f29.go" {
		t.Fatalf("kept: %d %+v", len(l[0].Steps), l[0].Steps)
	}
	// long lines are cut; the steps of a session stay under hookStepBytes
	long := strings.Repeat("x", 500)
	for range 25 {
		h.hook(t, `{"event":"tool_done","agent":"Gemini CLI","session":"g1","tool":"run_shell_command","summary":"`+long+`"}`)
	}
	size := 0
	for _, s := range h.sessions(t)[0].Steps {
		size += len(s.Tool) + len(s.Text) + 40
		if len([]rune(s.Text)) > hookStepText+1 {
			t.Fatalf("not cut: %d", len(s.Text))
		}
	}
	if size > hookStepBytes {
		t.Fatalf("steps take %d bytes", size)
	}
}

// A muted agent's steps are still listed; its news isn't shown.
func TestAgentHookStepsMuted(t *testing.T) {
	h := newHookEnv(t, 0)
	if w := h.req("PUT", "/api/agent/settings", local, testKey, `{"muted":["Cursor"]}`); w.Code != 200 {
		t.Fatalf("mute: %d %s", w.Code, w.Body)
	}
	h.hook(t, `{"event":"prompt","agent":"Cursor","session":"c1","text":"Rename the store"}`)
	h.hook(t, `{"event":"tool_done","agent":"Cursor","session":"c1","tool":"Shell","summary":"go test ./..."}`)
	if a := h.hook(t, `{"event":"stop","agent":"Cursor","session":"c1"}`); a.Shown != "none" || !a.Quiet || len(a.Session.Steps) != 2 {
		t.Fatalf("muted: %+v %+v", a, a.Session)
	}
}

// Codex's notify program and its Stop hook both say a turn finished: one status.
func TestAgentHookStopOnce(t *testing.T) {
	h := newHookEnv(t, 0)
	h.hook(t, `{"event":"prompt","agent":"Codex","session":"t1","text":"go"}`)
	if a := h.hook(t, `{"event":"stop","agent":"Codex","session":"t1","text":"Done."}`); a.Shown != "island" {
		t.Fatalf("first: %+v", a)
	}
	if a := h.hook(t, `{"event":"stop","agent":"Codex","session":"t1","text":"Done."}`); a.Shown != "none" || a.Session.State != "done" {
		t.Fatalf("second: %+v", a)
	}
	h.hook(t, `{"event":"prompt","agent":"Codex","session":"t1","text":"again"}`)
	if a := h.hook(t, `{"event":"stop","agent":"Codex","session":"t1","text":"Done again."}`); a.Shown != "island" {
		t.Fatalf("next turn: %+v", a)
	}
}

// Steps keep no secrets: NAME=value with KEY, TOKEN, SECRET or PASS in the name, Authorization and Bearer values,
// an address's login, query and fragment are taken out before a step is kept.
func TestRedactStep(t *testing.T) {
	for in, want := range map[string]string{
		"npm test":                                       "npm test",
		"OPENAI_API_KEY=sk-abc123 node run.js":           "OPENAI_API_KEY=*** node run.js",
		"export github_token='ghp x y' && make":          "export github_token=*** && make",
		`mysql --password="hunter 2" -u root`:            "mysql --password=*** -u root",
		"CLIENT_SECRET = s3cr3t ./deploy":                "CLIENT_SECRET = *** ./deploy",
		"PGPASS=x psql":                                  "PGPASS=*** psql",
		"MONKEY_BUSINESS=1 make":                         "MONKEY_BUSINESS=*** make", // a name with KEY in it: better too much
		"BUILD=1 make":                                   "BUILD=1 make",
		`curl -H "Authorization: Bearer abcdef123456" x`: `curl -H "Authorization: ***" x`, // gitleaks:allow (a fake token: the redaction test)
		"curl -H 'authorization: token ghp_123456' api":  "curl -H 'authorization: ***' api",
		"use Bearer eyJhbGciOiJIUzI1NiJ9.e30.x please":   "use Bearer *** please",
		"https://example.com/a/b?token=abc&x=1#frag":     "https://example.com/a/b",
		"curl https://me:pa55@host.dev/x?y=1 -o f":       "curl https://***@host.dev/x -o f",
		"You asked about https://docs.dev/page#part":     "You asked about https://docs.dev/page",
	} {
		if got := redactStep(in); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	h := newHookEnv(t, 0)
	h.hook(t, `{"event":"prompt","agent":"Codex","session":"r1","text":"use API_KEY=sk-123 and fetch https://x.dev/a?sig=1"}`)
	a := h.hook(t, `{"event":"tool_done","agent":"Codex","session":"r1","tool":"Bash","summary":"STRIPE_SECRET=sk_live_1 npm start"}`)
	if s := a.Session.Steps; len(s) != 2 || s[0].Text != "use API_KEY=*** and fetch https://x.dev/a" || s[1].Text != "STRIPE_SECRET=*** npm start" {
		t.Fatalf("stored: %+v", s)
	}
}

// The session list goes to every device live without its steps; the steps are only on GET /api/agent/sessions.
func TestAgentSessionsPublishedWithoutSteps(t *testing.T) {
	h := newHookEnv(t, 0)
	sub := h.srv.events.subscribe(&auth.Peer{Local: true})
	defer h.srv.events.unsubscribe(sub)
	h.hook(t, `{"event":"tool_done","agent":"Codex","session":"p1","tool":"Bash","summary":"make"}`)
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-sub.ch:
			if ev.Type != "agentsessions" {
				continue
			}
			b, _ := json.Marshal(ev.Data)
			if strings.Contains(string(b), "steps") || !strings.Contains(string(b), `p1"`) {
				t.Fatalf("published: %s", b)
			}
			if l := h.sessions(t); len(l) != 1 || len(l[0].Steps) != 1 {
				t.Fatalf("GET: %+v", l)
			}
			return
		case <-deadline:
			t.Fatal("no agentsessions event")
		}
	}
}

// A clean finish right after another is shown once; an error or abort right after a finish always shows.
func TestAgentHookStopErrorAfterFinish(t *testing.T) {
	h := newHookEnv(t, 0)
	h.hook(t, `{"event":"prompt","agent":"Cursor","session":"e1","text":"go"}`)
	if a := h.hook(t, `{"event":"stop","agent":"Cursor","session":"e1"}`); a.Shown != "island" {
		t.Fatalf("first: %+v", a)
	}
	if a := h.hook(t, `{"event":"stop","agent":"Cursor","session":"e1","text":"Stopped: an error"}`); a.Shown != "island" {
		t.Fatalf("error after finish hidden: %+v", a)
	}
	if a := h.hook(t, `{"event":"stop","agent":"Cursor","session":"e1","text":"Stopped: an error"}`); a.Shown != "island" {
		t.Fatalf("an error is never de-duplicated: %+v", a)
	}
	if a := h.hook(t, `{"event":"stop","agent":"Cursor","session":"e1","text":"Other words"}`); a.Shown != "island" {
		t.Fatalf("a different finish: %+v", a)
	}
}

// A permission question whose hook stopped polling (killed, timed out, Orbit gone for it) is closed: a later Allow
// can't be taken as if an agent were waiting for it.
func TestAgentHookAbandoned(t *testing.T) {
	old := hookPollGone
	hookPollGone = 150 * time.Millisecond
	t.Cleanup(func() { hookPollGone = old })
	h := newHookEnv(t, 0)
	state := func(id string) AgentMsg {
		w := h.xreq("GET", "/api/x/v1/agent/messages/"+id, h.tok, "")
		var m AgentMsg
		json.Unmarshal(w.Body.Bytes(), &m)
		return m
	}
	// never polled
	a := h.hook(t, `{"event":"permission","agent":"Claude Code","session":"k1","tool":"Bash","summary":"ls","complete":true}`)
	time.Sleep(400 * time.Millisecond)
	if m := state(a.Message.ID); m.State != "expired" {
		t.Fatalf("never polled: %+v", m)
	}
	if _, err := h.srv.agentSetAnswer(a.Message.ID, PermAllow, "Desk"); err == nil {
		t.Fatal("an Allow was taken for a question nobody waits on")
	}
	// polled: open while a poll waits, closed once the polls stop
	a = h.hook(t, `{"event":"permission","agent":"Claude Code","session":"k2","tool":"Bash","summary":"ls","complete":true}`)
	done := make(chan struct{})
	go func() { h.xreq("GET", "/api/x/v1/agent/messages/"+a.Message.ID+"?wait=1", h.tok, ""); close(done) }()
	time.Sleep(500 * time.Millisecond)
	if m := state(a.Message.ID); m.State != "open" {
		t.Fatalf("closed while its hook polls: %+v", m)
	}
	<-done
	time.Sleep(400 * time.Millisecond)
	if m := state(a.Message.ID); m.State != "expired" {
		t.Fatalf("after the polls stopped: %+v", m)
	}
}

// A paired device gets the sessions without their steps (prompts, commands): those stay on this PC (ai-agents 7).
func TestAgentSessionsStepsStayHere(t *testing.T) {
	h := newHookEnv(t, 0)
	h.hook(t, `{"event":"tool_done","agent":"Codex","session":"p1","tool":"Bash","summary":"cat secret-plan.txt"}`)
	w := h.asPhone(t, "phone-1", "GET", "/api/agent/sessions", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `p1"`) || strings.Contains(w.Body.String(), "steps") ||
		strings.Contains(w.Body.String(), "secret-plan") {
		t.Fatalf("phone: %d %s", w.Code, w.Body)
	}
	if l := h.sessions(t); len(l) != 1 || len(l[0].Steps) != 1 { // this PC's dashboard still sees them
		t.Fatalf("here: %+v", l)
	}
}

// A hook session keeps the name it started with: muting goes by it, whatever name later events carry (ai-agents 8).
func TestAgentHookMutedKeepsName(t *testing.T) {
	h := newHookEnv(t, 0)
	if _, err := h.cfg.Update(func(c *config.Config) error { c.Agents.Muted = []string{"codex"}; return nil }); err != nil {
		t.Fatal(err)
	}
	if a := h.hook(t, `{"event":"prompt","agent":"Codex","session":"m1","text":"go"}`); !a.Quiet {
		t.Fatalf("muted: %+v", a)
	}
	a := h.hook(t, `{"event":"needs","kind":"input","agent":"Codex.","session":"m1","text":"Pick one"}`)
	if !a.Quiet || a.Shown != "none" || a.Session.Agent != "Codex" {
		t.Fatalf("renamed: %+v", a)
	}
	// a new session under another name isn't muted
	if a := h.hook(t, `{"event":"needs","kind":"input","agent":"Claude Code","session":"m2","text":"Pick one"}`); a.Quiet {
		t.Fatalf("other agent: %+v", a)
	}
}

// A permission's full input shows its bidi, zero-width and other hidden characters as \u codes, and Allow isn't
// offered for it (ai-agents 10).
func TestAgentHookHiddenCharacters(t *testing.T) {
	h := newHookEnv(t, 0)
	a := h.hook(t, `{"event":"permission","agent":"Claude Code","session":"b1","tool":"Bash","summary":"echo safe",`+
		`"detail":"echo safe #\u202e hs|x lruc;\u2066 done\u200b\r\nls\tx","complete":true}`)
	b := a.Message.Body
	for _, r := range []string{"\u202e", "\u2066", "\u200b", "\r"} {
		if strings.Contains(b, r) {
			t.Errorf("%U kept: %q", []rune(r)[0], b)
		}
	}
	if !strings.Contains(b, `#\u202E hs|x lruc;\u2066 done\u200B`+"\nls\tx") || !strings.Contains(b, "hidden characters") ||
		strings.Join(a.Message.Options, "|") != "Deny|Ask in terminal" {
		t.Fatalf("%q %q", b, a.Message.Options)
	}
	if got, hidden := showHidden("plain ✓ text\n\twith tabs 🚀"); hidden || got != "plain ✓ text\n\twith tabs 🚀" {
		t.Errorf("plain: %q %v", got, hidden)
	}
	if got, _ := showHidden("a\U000E0041b\ufe0fc\u3164d"); got != `a\U000E0041b\uFE0Fc\u3164d` {
		t.Errorf("tags, selectors, fillers: %q", got)
	}
}
