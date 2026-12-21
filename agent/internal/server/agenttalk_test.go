// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/claudecode"
	"orbit/internal/config"
)

const (
	talkSID   = "0b6c2f3e-1a2b-4c3d-8e9f-0123456789ab"
	talkKey   = linkID + ":" + talkSID
	talkPhone = "100.64.5.5:4000"
)

// fakeRun is a `claude -p --resume` that ends when told to.
type fakeRun struct {
	o      claudecode.ResumeOptions
	end    chan error
	killed chan struct{}
	once   sync.Once
}

func (f *fakeRun) Wait() (string, error) {
	select {
	case err := <-f.end:
		return "", err
	case <-f.killed:
		return "", errors.New("killed")
	}
}
func (f *fakeRun) Kill() { f.once.Do(func() { close(f.killed) }) }

type talkEnv struct {
	hookEnv
	phone string // the paired phone's token
	runs  chan *fakeRun
}

func newTalkEnv(t *testing.T) *talkEnv {
	h := &talkEnv{runs: make(chan *fakeRun, 10)}
	poll, confirm, exe, resume, os := talkPoll, talkConfirm, talkClaude, talkResume, talkOS
	talkPoll, talkOS = 5*time.Millisecond, "linux"
	talkClaude = func() (string, error) { return "/bin/claude", nil }
	talkResume = func(o claudecode.ResumeOptions) (talkProc, error) {
		r := &fakeRun{o: o, end: make(chan error, 1), killed: make(chan struct{})}
		h.runs <- r
		return r, nil
	}
	h.hookEnv = newHookEnv(t, 0)
	t.Cleanup(func() {
		h.srv.talkStop()
		time.Sleep(20 * time.Millisecond)
		talkPoll, talkConfirm, talkClaude, talkResume, talkOS = poll, confirm, exe, resume, os
	})
	h.phone = h.pair(t, "android-1", "phone", "100.64.5.5")
	h.prefs(func(a *config.AgentPrefs) { a.Talk = true })
	return h
}

func (h *talkEnv) prefs(f func(a *config.AgentPrefs)) {
	h.cfg.Update(func(c *config.Config) error { f(&c.Agents); return nil })
}

// ev posts one hook event of the session; more is extra JSON.
func (h *talkEnv) ev(t *testing.T, event, more string) hookAnswer {
	t.Helper()
	return h.hook(t, `{"event":"`+event+`","agent":"Claude Code","session":"`+talkSID+`","project":"/home/me/site"`+more+`}`)
}

func (h *talkEnv) poll(t *testing.T, waiter, more string) talkAnswer {
	t.Helper()
	w := h.xreq("GET", "/api/x/v1/agent/talk?session="+talkSID+"&waiter="+waiter+more, h.tok, "")
	var a talkAnswer
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &a) != nil {
		t.Fatalf("poll: %d %s", w.Code, w.Body)
	}
	return a
}

func (h *talkEnv) send(t *testing.T, text string, resume bool) AgentPrompt {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"session": talkKey, "text": text, "resume": resume})
	w := h.req("POST", "/api/agent/prompts", talkPhone, h.phone, string(b))
	var p AgentPrompt
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil {
		t.Fatalf("send: %d %s", w.Code, w.Body)
	}
	return p
}

func (h *talkEnv) view(t *testing.T) agentSessionView {
	t.Helper()
	w := h.req("GET", "/api/agent/sessions/"+talkKey, talkPhone, h.phone, "")
	var v agentSessionView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
		t.Fatalf("view: %d %s", w.Code, w.Body)
	}
	return v
}

func (h *talkEnv) last(t *testing.T) AgentPrompt {
	t.Helper()
	v := h.view(t)
	if len(v.Prompts) == 0 {
		t.Fatal("no prompts")
	}
	return v.Prompts[len(v.Prompts)-1]
}

func (h *talkEnv) until(t *testing.T, what string, f func() bool) {
	t.Helper()
	for range 400 {
		if f() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never: %s: %+v", what, h.view(t))
}

func (h *talkEnv) run(t *testing.T) *fakeRun {
	t.Helper()
	select {
	case r := <-h.runs:
		return r
	case <-time.After(3 * time.Second):
		t.Fatal("no run started")
		return nil
	}
}

func (h *talkEnv) noRun(t *testing.T) {
	t.Helper()
	select {
	case r := <-h.runs:
		t.Fatalf("a second process on the session: %+v", r.o)
	case <-time.After(60 * time.Millisecond):
	}
}

// Who may write: this PC, and a paired device that was given agent_prompt. Everybody else is refused, and nothing
// waits for the session afterwards.
func TestTalkWhoMay(t *testing.T) {
	h := newTalkEnv(t)
	h.ev(t, "start", `,"talks":true`)
	body := `{"session":"` + talkKey + `","text":"hi"}`
	post := func(remote, key string) int { return h.req("POST", "/api/agent/prompts", remote, key, body).Code }

	for _, d := range []auth.Decision{auth.Deny, ""} {
		h.setPerm("android-1", auth.PermPrompt, d)
		if c := post(talkPhone, h.phone); c != 403 {
			t.Fatalf("a phone with %q: %d", d, c)
		}
	}
	for _, level := range auth.TrustLevels { // no trust level turns it on, "ask" neither
		h.cfg.Update(func(c *config.Config) error { c.Devices[0].Perms = auth.TrustPerms(level, "phone"); return nil })
		if c := post(talkPhone, h.phone); c != 403 {
			t.Fatalf("trust %s: %d", level, c)
		}
		if v := h.srv.talkMay(&auth.Peer{DeviceID: "android-1"}); v != auth.Deny {
			t.Fatalf("trust %s: %s", level, v)
		}
	}
	h.setPerm("android-1", auth.PermPrompt, auth.Ask) // the test's consent says no
	if c := post(talkPhone, h.phone); c != 403 {
		t.Fatalf("asked and refused: %d", c)
	}
	pc := h.pair(t, "desk", "pc", "100.64.5.6")
	h.setPerm("desk", auth.PermPrompt, auth.Deny)
	if c := post("100.64.5.6:4000", pc); c != 403 {
		t.Fatalf("another PC: %d", c)
	}
	if c := post(talkPhone, "nonsense"); c != 401 && c != 403 {
		t.Fatalf("no pairing: %d", c)
	}
	if c := post("100.64.9.9:4000", h.phone); c != 401 && c != 403 {
		t.Fatalf("the phone's token from another machine: %d", c)
	}
	// an agent's token opens none of the person's routes
	for _, c := range [][2]string{{"POST", "/api/agent/prompts"}, {"DELETE", "/api/agent/prompts/0011223344556677"}, {"GET", "/api/agent/sessions/" + talkKey}} {
		if w := h.xreq(c[0], c[1], h.tok, body); w.Code != 401 && w.Code != 403 {
			t.Fatalf("agent token %s %s: %d %s", c[0], c[1], w.Code, w.Body)
		}
	}
	if v := h.view(t); len(v.Prompts) != 0 || !v.Talk.Ask {
		t.Fatalf("something got through: %+v", v)
	}
	h.setPerm("android-1", auth.PermPrompt, auth.Allow)
	if c := post(talkPhone, h.phone); c != 200 {
		t.Fatalf("allowed: %d", c)
	}
	if w := h.req("POST", "/api/agent/prompts", local, testKey, body); w.Code != 200 {
		t.Fatalf("this PC: %d %s", w.Code, w.Body)
	}
	// off: nobody, this PC neither
	h.prefs(func(a *config.AgentPrefs) { a.Talk = false })
	if c := post(talkPhone, h.phone); c != 409 {
		t.Fatalf("turned off: %d", c)
	}
	for _, p := range h.view(t).Prompts {
		if p.State != talkFailed {
			t.Fatalf("still waiting after it was turned off: %+v", p)
		}
	}
}

// An agent machine (paired for its agents only) can't write, whatever its table says.
func TestTalkAgentMachine(t *testing.T) {
	h := newTalkEnv(t)
	h.cfg.Update(func(c *config.Config) error {
		c.Devices = append(c.Devices, config.Device{ID: "ra-1", Name: "box", Kind: "agent", Perms: allAllow()})
		return nil
	})
	d, _ := h.cfg.Get().Device("ra-1")
	if !d.Agent() {
		t.Skip("not how an agent machine is stored")
	}
	if got := h.srv.talkMay(&auth.Peer{DeviceID: "ra-1"}); got != auth.Deny {
		t.Fatal(got)
	}
}

func TestTalkLive(t *testing.T) {
	h := newTalkEnv(t)
	h.ev(t, "start", `,"talks":true,"kind":"startup"`)
	if v := h.view(t); !v.Talk.Can || v.Talk.Code != "quiet" {
		t.Fatalf("nobody listens yet: %+v", v.Talk)
	}
	if a := h.poll(t, "w1", "&first=1"); a.State != "open" {
		t.Fatalf("%+v", a)
	}
	if v := h.view(t); !v.Talk.Can || v.Talk.Code != "" || v.Talk.How != "live" {
		t.Fatalf("listening: %+v", v.Talk)
	}
	p := h.send(t, "  run the tests\x1b[31m ", false)
	if p.State != talkWaiting || p.Text != "run the tests" || p.By != "Dev android-1" {
		t.Fatalf("%+v", p)
	}
	h.noRun(t) // the session is open: never a second process
	a := h.poll(t, "w1", "")
	if a.State != "message" || a.ID != p.ID || a.Text != p.Text || a.By != p.By {
		t.Fatalf("%+v", a)
	}
	if got := h.last(t); got.State != talkSent {
		t.Fatalf("handed over isn't delivered: %+v", got)
	}
	if w := h.req("DELETE", "/api/agent/prompts/"+p.ID, talkPhone, h.phone, ""); w.Code != 409 {
		t.Fatalf("taken back too late: %d", w.Code)
	}
	h.ev(t, "prompt", `,"talkId":"`+p.ID+`"`)
	if got := h.last(t); got.State != talkDelivered {
		t.Fatalf("%+v", got)
	}
	if v := h.view(t); v.Session.State != "working" || !strings.Contains(v.Session.Steps[len(v.Session.Steps)-1].Text, "run the tests") {
		t.Fatalf("its step: %+v", v.Session)
	}
	// the stop of a turn Orbit began is a stop, though Claude Code marks it; anybody else's isn't
	if a := h.ev(t, "working", `,"stopActive":true,"text":"All pass."`); a.Session.State != "done" || a.Session.Detail != "All pass." {
		t.Fatalf("%+v", a.Session)
	}
	h.ev(t, "prompt", `,"text":"typed at the PC"`)
	if a := h.ev(t, "working", `,"stopActive":true,"text":"not yet"`); a.Session.State != "working" {
		t.Fatalf("%+v", a.Session)
	}

	// a newer hook replaces the one that waits; the old one ends
	h.poll(t, "w2", "&first=1")
	h.poll(t, "w3", "&first=1")
	if a := h.poll(t, "w2", ""); a.State != "none" {
		t.Fatalf("two hooks wait: %+v", a)
	}
	// a waiting one can be taken back
	q := h.send(t, "never mind", false)
	if w := h.req("DELETE", "/api/agent/prompts/"+q.ID, talkPhone, h.phone, ""); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if a := h.poll(t, "w3", ""); a.State != "open" || h.last(t).State != talkCancelled {
		t.Fatalf("%+v", a)
	}
	// permission taken away while it waits
	h.send(t, "delete everything", false)
	h.setPerm("android-1", auth.PermPrompt, auth.Deny)
	if a := h.poll(t, "w3", ""); a.State != "open" || h.last(t).State != talkFailed {
		t.Fatalf("a device without permission: %+v %+v", a, h.last(t))
	}
	h.setPerm("android-1", auth.PermPrompt, auth.Allow)
	// unpaired while it waits
	h.send(t, "again", false)
	h.cfg.Update(func(c *config.Config) error { c.Devices = nil; return nil })
	if a := h.poll(t, "w3", ""); a.State != "open" {
		t.Fatalf("an unpaired device: %+v", a)
	}
}

// Orbit restarted: the hook is told, says the session again and goes on.
func TestTalkUnknown(t *testing.T) {
	h := newTalkEnv(t)
	if a := h.poll(t, "w1", "&first=1"); a.State != "unknown" {
		t.Fatalf("%+v", a)
	}
	h.ev(t, "start", `,"talks":true,"kind":"relisten","silent":true`)
	if a := h.poll(t, "w1", "&first=1"); a.State != "open" {
		t.Fatalf("%+v", a)
	}
	h.prefs(func(a *config.AgentPrefs) { a.Talk = false })
	if a := h.poll(t, "w1", ""); a.State != "none" {
		t.Fatalf("off: %+v", a)
	}
}

// A session at rest that never says it has the text: failed, and said so.
func TestTalkUnconfirmed(t *testing.T) {
	h := newTalkEnv(t)
	talkConfirm = 30 * time.Millisecond
	h.ev(t, "start", `,"talks":true`)
	p := h.send(t, "hello", false)
	h.poll(t, "w1", "&first=1")
	h.until(t, "failed", func() bool { return h.last(t).State == talkFailed && h.last(t).Reason != "" })
	h.ev(t, "prompt", `,"talkId":"`+p.ID+`"`) // it says so after all
	if got := h.last(t); got.State != talkDelivered || got.Reason != "" {
		t.Fatalf("%+v", got)
	}
}

func TestTalkResume(t *testing.T) {
	h := newTalkEnv(t)
	h.ev(t, "start", `,"talks":true`)
	h.ev(t, "prompt", `,"text":"build it"`)
	h.ev(t, "stop", `,"text":"Built."`)
	h.ev(t, "end", "")
	if l := h.sessions(t); len(l) != 0 {
		t.Fatalf("ended sessions aren't live: %+v", l)
	}
	if w := h.req("GET", "/api/agent/sessions", talkPhone, h.phone, ""); !strings.Contains(w.Body.String(), `"ended":[{"id":"`+talkKey) || strings.Contains(w.Body.String(), "build it") {
		t.Fatalf("ended: %s", w.Body)
	}
	v := h.view(t)
	if !v.Ended || !v.Talk.Can || v.Talk.How != "resume" || len(v.Session.Steps) == 0 {
		t.Fatalf("%+v", v)
	}
	// the sender must know that it starts a run
	if w := h.req("POST", "/api/agent/prompts", talkPhone, h.phone, `{"session":"`+talkKey+`","text":"x"}`); w.Code != 409 {
		t.Fatalf("%d", w.Code)
	}
	h.noRun(t)
	p := h.send(t, "now test it", true)
	r := h.run(t)
	if r.o.Session != talkSID || r.o.Dir != "/home/me/site" || r.o.Prompt != "now test it" || r.o.Mark != p.ID || r.o.WSL != nil {
		t.Fatalf("%+v", r.o)
	}
	if got := h.last(t); got.State != talkSent || !got.Running {
		t.Fatalf("%+v", got)
	}
	q := h.send(t, "and ship it", true) // one run at a time
	h.noRun(t)
	mark := `,"headless":true,"run":"` + p.ID + `"`
	h.ev(t, "start", mark)
	h.ev(t, "prompt", mark)
	if v := h.view(t); v.Prompts[0].State != talkDelivered || !v.Prompts[0].Running || v.Prompts[1].State != talkWaiting || v.Session.State != "working" || v.Ended {
		t.Fatalf("%+v", v)
	}
	h.ev(t, "stop", mark)
	h.ev(t, "end", mark)
	h.noRun(t) // its process is still there
	r.end <- nil
	r2 := h.run(t)
	if r2.o.Mark != q.ID {
		t.Fatalf("%+v", r2.o)
	}
	if v := h.view(t); v.Prompts[0].Running || v.Prompts[0].State != talkDelivered {
		t.Fatalf("%+v", v.Prompts)
	}
	// the person opens the session at the PC meanwhile: Orbit's run goes, theirs stays
	h.ev(t, "start", `,"talks":true,"kind":"resume"`)
	select {
	case <-r2.killed:
	case <-time.After(2 * time.Second):
		t.Fatal("two processes on one session")
	}
	if v := h.view(t); v.Ended || v.Prompts[1].State != talkFailed || v.Talk.How != "live" {
		t.Fatalf("%+v", v)
	}
	h.send(t, "hi", false)
	h.noRun(t)
}

// Paused, Orbit starts nothing a device wrote before the pause; what this PC wrote runs. The end of the pause starts it.
func TestTalkResumePaused(t *testing.T) {
	h := newTalkEnv(t)
	h.ev(t, "start", `,"talks":true`)
	h.ev(t, "prompt", `,"text":"build it"`)
	h.ev(t, "stop", "")
	h.ev(t, "end", "")
	h.send(t, "first", true)
	r := h.run(t)
	fromPhone := h.send(t, "second", true)
	w := h.req("POST", "/api/agent/prompts", local, testKey, `{"session":"`+talkKey+`","text":"third","resume":true}`)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	pause := func(on bool) {
		h.cfg.Update(func(c *config.Config) error { c.Privacy.Off = on; return nil })
		h.srv.publishPrivacy()
	}
	pause(true)
	r.end <- nil
	r = h.run(t)
	if r.o.Prompt != "third" {
		t.Fatalf("started while paused: %+v", r.o)
	}
	r.end <- nil
	h.noRun(t)
	pause(false)
	if r = h.run(t); r.o.Mark != fromPhone.ID || r.o.Prompt != "second" {
		t.Fatalf("%+v", r.o)
	}
	r.end <- nil
}

func TestTalkResumeFails(t *testing.T) {
	h := newTalkEnv(t)
	end := func() { h.ev(t, "start", `,"talks":true`); h.ev(t, "prompt", ""); h.ev(t, "end", "") }
	end()
	h.send(t, "go", true)
	h.run(t).end <- nil // it ended and its hooks said nothing
	h.until(t, "failed", func() bool { p := h.last(t); return p.State == talkFailed && !p.Running })
	p := h.send(t, "go", true)
	r := h.run(t)
	if w := h.req("DELETE", "/api/agent/prompts/"+p.ID, talkPhone, h.phone, ""); w.Code != 200 {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	<-r.killed
	h.until(t, "stopped", func() bool { p := h.last(t); return p.Reason == "Stopped." && !p.Running })
	// turned off while it runs
	h.send(t, "go", true)
	r = h.run(t)
	h.prefs(func(a *config.AgentPrefs) { a.Talk = false })
	select {
	case <-r.killed:
	case <-time.After(2 * time.Second):
		t.Fatal("the run went on")
	}
}

// Sessions that take no messages say why.
func TestTalkCannot(t *testing.T) {
	h := newTalkEnv(t)
	code := func(key string) string {
		w := h.req("GET", "/api/agent/sessions/"+key, talkPhone, h.phone, "")
		var v agentSessionView
		json.Unmarshal(w.Body.Bytes(), &v)
		if v.Talk.Can || v.Talk.Text == "" {
			t.Fatalf("%s: %+v", key, v.Talk)
		}
		return v.Talk.Code
	}
	h.hook(t, `{"event":"prompt","agent":"Codex","session":"c1","project":"/p"}`)
	if c := code(linkID + ":c1"); c != "agent" {
		t.Fatal(c)
	}
	h.ev(t, "prompt", "")
	if c := code(talkKey); c != "hooks" {
		t.Fatal(c)
	}
	h.ev(t, "start", `,"talks":true,"headless":true`)
	if c := code(talkKey); c != "headless" {
		t.Fatal(c)
	}
	if w := h.req("GET", "/api/agent/sessions/nope", talkPhone, h.phone, ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

// Code changes and output: only when turned on, cleaned, bounded, and gone when it is turned off.
func TestTalkContent(t *testing.T) {
	h := newTalkEnv(t)
	put := func(item string) int {
		return h.xreq("POST", "/api/x/v1/agent/hook/content", h.tok, `{"session":"`+talkSID+`","item":`+item+`}`).Code
	}
	if a := h.ev(t, "tool_done", `,"tool":"Bash"`); a.Content {
		t.Fatal("asked for content while it is off")
	}
	if c := put(`{"kind":"output","text":"x"}`); c != 403 {
		t.Fatalf("off: %d", c)
	}
	h.prefs(func(a *config.AgentPrefs) { a.Content = true })
	if a := h.ev(t, "tool_done", `,"tool":"Bash"`); !a.Content {
		t.Fatal("not asked for")
	}
	big, _ := json.Marshal(strings.Repeat("line\n", 10000))
	for _, i := range []string{
		`{"kind":"diff","title":"a.go","text":"@@ -1 +1 @@\n-a\n+password = \"hunter2hunter2\"","added":1,"removed":1}`,
		`{"kind":"diff","title":".env","text":"+KEY=1"}`,
		`{"kind":"output","title":"make","text":` + string(big) + `}`,
	} {
		if c := put(i); c != 200 {
			t.Fatalf("%s: %d", i[:40], c)
		}
	}
	if c := put(`{"kind":"other","text":"x"}`); c != 400 {
		t.Fatal(c)
	}
	v := h.view(t)
	if !v.Content || len(v.Items) != 3 || strings.Contains(v.Items[0].Text, "hunter2") || !strings.Contains(v.Items[0].Text, "-a") ||
		v.Items[1].Hidden != "secret" || v.Items[1].Text != "" || len(v.Items[2].Text) > itemMaxOutput+100 || v.Items[2].Cut == 0 {
		t.Fatalf("%+v", v.Items)
	}
	// reading needs the notify permission, and never brings up a question
	h.setPerm("android-1", auth.PermNotify, auth.Deny)
	if w := h.req("GET", "/api/agent/sessions/"+talkKey, talkPhone, h.phone, ""); w.Code != 403 {
		t.Fatalf("no permission to read: %d", w.Code)
	}
	h.setPerm("android-1", auth.PermNotify, auth.Allow)
	for range itemsMax + 5 {
		put(`{"kind":"output","text":"x"}`)
	}
	if n := len(h.view(t).Items); n != itemsMax {
		t.Fatalf("kept %d", n)
	}
	h.prefs(func(a *config.AgentPrefs) { a.Content = false })
	h.prefs(func(a *config.AgentPrefs) { a.Content = true })
	if n := len(h.view(t).Items); n != 0 {
		t.Fatalf("%d kept after it was turned off", n)
	}
}

func TestCleanItem(t *testing.T) {
	for _, c := range []struct{ kind, title, cmd, text, hidden, gone string }{
		{"output", "ls", "ls", "key sk-" + strings.Repeat("a1", 20), "", "a1a1"},
		{"output", "x", "x", "-----BEGIN RSA PRIVATE KEY-----\nMIIE\n-----END RSA PRIVATE KEY-----", "", "MIIE"},
		{"output", "x", "x", "Authorization: Bearer abcdefghijkl", "", "abcdefghijkl"},
		{"output", "x", "x", "postgres://u:pa55word@db/x", "", "pa55word"},
		{"output", "x", "x", `{"api_key": "zzzz9999"}`, "", "zzzz9999"},
		{"output", "cat .env", "cat .env", "A=1", "secret", "A=1"},
		{"output", "make ⏎ +1 more line", "make\nprintenv", "HOME=/x", "secret", "HOME"},
		{"diff", "deploy/id_rsa", "", "+x", "secret", "+x"},
		{"diff", "/home/me/.ssh/config", "", "+x", "secret", "+x"},
		{"diff", ".env.example", "", "+KEY=", "", ""},
		{"diff", "src/token.go", "", "+func Token() string", "", ""},
	} {
		it := CleanItem(AgentItem{Kind: c.kind, Title: c.title, Text: c.text}, c.cmd)
		if it.Hidden != c.hidden || c.gone != "" && strings.Contains(it.Text, c.gone) || c.gone == "" && it.Text != c.text {
			t.Errorf("%+v: %+v", c, it)
		}
	}
}

// Setting a device's trust never turns on writing to AI agents, not even when the same request names it (an older or
// careless dashboard sends its whole table with the level); it takes a request of its own, and a level turns it off.
func TestTrustNeverTurnsOnTalk(t *testing.T) {
	e := newEnv(t, nil)
	e.pair(t, "ph1", "phone", "100.64.1.9")
	patch := func(body string, want auth.Decision) {
		t.Helper()
		if w := e.req("PATCH", "/api/paired/ph1", local, "session", body); w.Code != 200 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
		if d, _ := e.cfg.Get().Device("ph1"); d.Perms[auth.PermPrompt] != want {
			t.Errorf("%s: %q, want %q", body, d.Perms[auth.PermPrompt], want)
		}
	}
	for _, lv := range []string{"ask", "control", "full"} {
		patch(`{"trust":"`+lv+`"}`, auth.Deny)
		patch(`{"trust":"`+lv+`","perms":{"agent_prompt":"ask"}}`, auth.Deny)
		patch(`{"trust":"`+lv+`","perms":{"agent_prompt":"allow"}}`, auth.Deny)
	}
	patch(`{"perms":{"agent_prompt":"allow"}}`, auth.Allow)
	patch(`{"trust":"ask"}`, auth.Deny)
}
