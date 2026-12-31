// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// deskPC is one of the user's computers in a desksRig: its idle time is set by the test, and its network can go.
type deskPC struct {
	*lanPC
	idle atomic.Int64 // time.Duration
	gone atomic.Bool  // nothing connects to it
	mute atomic.Bool  // it connects, and nothing arrives
	asks atomic.Int32 // connections to it
}

func (d *deskPC) set(idle time.Duration) { d.idle.Store(int64(idle)) }

// toasts are the texts of the notifications the computer showed.
func (d *deskPC) toasts() []string {
	d.desk.mu.Lock()
	defer d.desk.mu.Unlock()
	out := []string{}
	for _, n := range d.desk.notes {
		if !n.Security {
			out = append(out, n.Title)
		}
	}
	return out
}

// desksRig is the computer agents run on (self, a PC "Desk"), the user's laptop "Z" and another PC "Tower", all paired
// over one home network (real sockets, both ends pinned), and a phone.
type desksRig struct {
	t                *testing.T
	self, lap, tower *deskPC
	tok              string // the agents' token on self
}

func newDesksRig(t *testing.T) *desksRig {
	t.Helper()
	pc := func(id, name, kind, ip string) *deskPC {
		d := &deskPC{lanPC: newLanPC(t, id, name, ip+"/24")}
		d.srv.opt.UserIdle, d.srv.opt.IdleKnown = func() time.Duration { return time.Duration(d.idle.Load()) }, nil
		d.srv.opt.VaultDir = t.TempDir()
		d.cfg.Update(func(c *config.Config) error { c.Kind = kind; return nil })
		return d
	}
	r := &desksRig{t: t, self: pc("pcS", "Desk", "pc", "192.168.1.10"), lap: pc("lapZ", "Z", "laptop", "192.168.1.20"),
		tower: pc("pcT", "Tower", "pc", "192.168.1.30")}
	at := map[string]*deskPC{"192.168.1.10:17801": r.self, "192.168.1.20:17801": r.lap, "192.168.1.30:17801": r.tower}
	old := lanDial
	lanDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		d := at[addr]
		if d == nil || d.gone.Load() {
			return nil, errors.New("unreachable: " + addr)
		}
		d.asks.Add(1)
		c, err := (&net.Dialer{}).DialContext(ctx, network, d.addr)
		if err != nil {
			return nil, err
		}
		return workConn{c, &d.mute}, nil
	}
	t.Cleanup(func() { lanDial = old })
	r.self.srv.lp.ask = func(context.Context, time.Duration) []lanAnswer {
		return []lanAnswer{r.lap.answer(), r.tower.answer()}
	}
	for _, d := range []*deskPC{r.lap, r.tower} {
		d.from(r.self.ip)
		d.srv.lp.ask = func(context.Context, time.Duration) []lanAnswer { return []lanAnswer{r.self.answer()} }
		_, lan := pairCodes(t, d.lanPC)
		if w := r.self.req("POST", "/api/pair/agent", local, "session", `{"code":"`+lan+`"}`); w.Code != 200 {
			t.Fatalf("pair %s: %d %s", d.cfg.Name(), w.Code, w.Body)
		}
	}
	for _, id := range []string{"lapZ", "pcT"} {
		waitFor(t, id+" seen", func() bool { // on a busy machine one look can time out
			r.self.reg.RefreshNow(context.Background())
			d, ok := r.self.reg.Device(id)
			return ok && d.Online && d.Host != ""
		})
	}
	r.self.phone(t, "android-1")
	r.tok = linkTokenPrefix + auth.NewToken()
	r.self.cfg.Update(func(c *config.Config) error {
		c.AgentLink = &config.AgentLink{Token: auth.HashToken(r.tok)}
		return nil
	})
	return r
}

// at sets how long each computer has been idle, and forgets what was asked and shown before.
func (r *desksRig) at(self, lap, tower time.Duration) {
	r.self.set(self)
	r.lap.set(lap)
	r.tower.set(tower)
	r.fresh()
	for _, d := range []*deskPC{r.self, r.lap, r.tower} {
		d.srv.bg.Wait()
		d.desk.mu.Lock()
		d.desk.notes = nil
		d.desk.mu.Unlock()
	}
	r.self.inbox(r.t, "android-1")
}

// hangUp closes the connections self keeps open.
func (r *desksRig) hangUp() {
	lp := &r.self.srv.lp
	lp.mu.Lock()
	defer lp.mu.Unlock()
	for _, t := range lp.tr {
		t.CloseIdleConnections()
	}
}

// fresh forgets the others' answers.
func (r *desksRig) fresh() {
	st := r.self.srv.computers()
	st.mu.Lock()
	st.at = time.Time{}
	st.mu.Unlock()
	l := &r.self.srv.amsg.live
	l.mu.Lock()
	l.presAt = time.Time{}
	l.mu.Unlock()
}

func (r *desksRig) agent(method, path, body string) string {
	r.t.Helper()
	w := r.self.xreq(method, path, r.tok, body)
	if w.Code != 200 {
		r.t.Fatalf("%s %s %s: %d %s", method, path, body, w.Code, w.Body)
	}
	return w.Body.String()
}

// went checks where the message titled title was shown: on which computers, and that the phone has it (or not).
func (r *desksRig) went(what, title string, phone bool, on ...*deskPC) {
	r.t.Helper()
	r.self.srv.bg.Wait() // the forward
	for _, d := range []*deskPC{r.self, r.lap, r.tower} {
		has := func() bool {
			return slices.ContainsFunc(d.toasts(), func(s string) bool { return strings.Contains(s, title) })
		}
		if slices.Contains(on, d) {
			waitFor(r.t, what+": on "+d.cfg.Name(), has)
		} else {
			d.srv.bg.Wait()
			if has() {
				r.t.Errorf("%s: shown on %s too: %q", what, d.cfg.Name(), d.toasts())
			}
		}
	}
	n := 0
	for _, m := range ofType(r.self.inbox(r.t, "android-1"), model.MsgAlert) {
		if strings.Contains(string(m.Body), title) {
			n++
		}
	}
	if n != map[bool]int{true: 1}[phone] {
		r.t.Errorf("%s: the phone has %d alerts", what, n)
	}
}

// An agent's messages for all devices show on the computer with the most recent input, a laptop as well as a PC, and
// on the phones; nowhere else. "here" stays here.
func TestAgentMessagesToLastUsed(t *testing.T) {
	r := newDesksRig(t)
	if d, _ := r.self.cfg.Get().Device("lapZ"); d.Kind != "laptop" || !d.Agent() {
		t.Fatalf("paired as %q", d.Kind)
	}
	r.at(3*time.Hour, 30*time.Second, 2*time.Hour)
	post := func(kind string) string {
		return `{"kind":"` + kind + `","title":"News ` + kind + `","devices":"all"}`
	}
	r.agent("POST", "/api/x/v1/notify", `{"title":"News notify","devices":"all"}`)
	r.went("notify", "News notify", true, r.lap)
	for _, kind := range []string{"alert", "report", "question"} {
		r.agent("POST", "/api/x/v1/agent/messages", post(kind))
		r.went(kind, "News "+kind, true, r.lap)
	}
	if c := r.self.srv.Cards(); len(c) != 0 {
		t.Errorf("cards on the computer nobody is at: %+v", c)
	}
	r.at(3*time.Hour, 30*time.Second, 2*time.Hour)
	r.agent("POST", "/api/x/v1/notify", `{"title":"Kept here","devices":"here"}`)
	r.went("here", "Kept here", false, r.self)
	r.agent("POST", "/api/x/v1/agent/messages", `{"kind":"alert","title":"Alert here","devices":"here"}`)
	r.went("alert here", "Alert here", false, r.self)

	r.at(2*time.Hour, time.Hour, time.Minute)
	r.agent("POST", "/api/x/v1/notify", `{"title":"For the tower","devices":"all"}`)
	r.went("the PC in use", "For the tower", true, r.tower)

	r.at(5*time.Second, 30*time.Second, 2*time.Hour)
	r.agent("POST", "/api/x/v1/notify", `{"title":"For me","devices":"all"}`)
	r.went("in use here", "For me", true, r.self)
}

// Nobody is at a computer: the phones only. Without a phone, or another computer, here too.
func TestAgentMessagesNobodyAtComputer(t *testing.T) {
	r := newDesksRig(t)
	r.at(presenceIdleOnly, time.Hour, 2*time.Hour)
	r.agent("POST", "/api/x/v1/notify", `{"title":"Phones notify","devices":"all"}`)
	r.went("notify", "Phones notify", true)
	r.agent("POST", "/api/x/v1/agent/messages", `{"kind":"question","title":"Phones ask?","options":["Yes"],"devices":"all"}`)
	r.went("ask", "Phones ask?", true)
	r.agent("POST", "/api/x/v1/agent/hook", `{"event":"stop","agent":"Claude Code","session":"s1","text":"All done"}`)
	r.went("the hook", "Claude Code", true)

	// none of the others answers: the same
	r.lap.gone.Store(true)
	r.tower.gone.Store(true)
	r.hangUp()
	r.at(time.Hour, 0, 0)
	r.agent("POST", "/api/x/v1/notify", `{"title":"Alone","devices":"all"}`)
	r.went("none answers", "Alone", true)

	all := r.self.cfg.Get().Devices
	for title, gone := range map[string]func(config.Device) bool{
		"No phone":      func(d config.Device) bool { return !d.Agent() },
		"Only this one": config.Device.Agent,
	} {
		r.self.cfg.Update(func(c *config.Config) error { c.Devices = slices.DeleteFunc(slices.Clone(all), gone); return nil })
		r.fresh()
		r.agent("POST", "/api/x/v1/notify", `{"title":"`+title+`","devices":"all"}`)
		if n := r.self.toasts(); !slices.ContainsFunc(n, func(s string) bool { return strings.Contains(s, title) }) {
			t.Errorf("%s: it wasn't shown here: %q", title, n)
		}
	}
}

// A computer that doesn't answer is waited for computersWait at most and left out; the others still count.
func TestLastUsedSkipsSilent(t *testing.T) {
	r := newDesksRig(t)
	r.at(time.Hour, time.Second, 4*time.Minute)
	if a := r.self.srv.lastUsedComputer(t.Context()); a == nil || a.ID != "lapZ" || a.Kind != "laptop" || a.Name != "Z" || a.Here || a.IdleSec > 2 {
		t.Fatalf("the laptop: %+v", a)
	}
	r.lap.mute.Store(true)
	r.fresh()
	start := time.Now()
	a := r.self.srv.lastUsedComputer(t.Context())
	if d := time.Since(start); d > computersWait+time.Second {
		t.Errorf("waited %v for a computer that doesn't answer", d)
	}
	if a == nil || a.ID != "pcT" {
		t.Fatalf("the one that answers: %+v", a)
	}
	// the answers serve for a moment
	n := r.tower.asks.Load()
	r.tower.set(time.Hour)
	for range 5 {
		if a := r.self.srv.lastUsedComputer(t.Context()); a == nil || a.ID != "pcT" {
			t.Fatalf("cached: %+v", a)
		}
	}
	if r.tower.asks.Load() != n {
		t.Error("asked again within a moment")
	}
	// a caller that left tells nothing about the others
	r.lap.mute.Store(false)
	r.fresh()
	r.tower.set(4 * time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r.self.srv.lastUsedComputer(ctx)
	if a := r.self.srv.lastUsedComputer(t.Context()); a == nil || a.Here {
		t.Errorf("after a caller that left: %+v", a)
	}
}

// The computer in use answered, and then doesn't take the message: it shows here after all.
func TestAgentMessageLostShowsHere(t *testing.T) {
	r := newDesksRig(t)
	for _, c := range []struct {
		what, path, body string
		card             bool
	}{
		{"notify", "/api/x/v1/notify", `{"title":"Lost news","devices":"all"}`, false},
		{"hook", "/api/x/v1/agent/hook", `{"event":"stop","agent":"Lost news","session":"s1","text":"done"}`, false},
		{"question", "/api/x/v1/agent/messages", `{"kind":"question","title":"Lost news?","options":["Yes"],"devices":"all"}`, true},
	} {
		r.lap.gone.Store(false)
		r.self.reg.RefreshNow(context.Background())
		r.at(time.Hour, time.Second, time.Hour)
		if p := r.self.srv.hookPresence(t.Context()); !p.Elsewhere() {
			t.Fatalf("%s: %+v", c.what, p)
		}
		r.lap.gone.Store(true)
		r.hangUp()
		r.agent("POST", c.path, c.body)
		r.went(c.what, "Lost news", true, r.self)
		if got := len(r.self.srv.Cards()) > 0; got != c.card {
			t.Errorf("%s: a card here %v", c.what, got)
		}
	}
	// refused there (unpaired on that side): likewise
	r.lap.gone.Store(false)
	r.self.reg.RefreshNow(context.Background())
	r.at(time.Hour, time.Second, time.Hour)
	r.self.srv.lastUsedComputer(t.Context())
	r.lap.cfg.Update(func(c *config.Config) error { c.Devices = nil; return nil })
	r.agent("POST", "/api/x/v1/notify", `{"title":"Refused news","devices":"all"}`)
	r.went("refused", "Refused news", true, r.self)
}

// A question that went to the laptop is still answered from any device.
func TestAskAnsweredWhileAtLaptop(t *testing.T) {
	r := newDesksRig(t)
	r.at(time.Hour, time.Second, time.Hour)
	var q struct{ ID string }
	json.Unmarshal([]byte(r.agent("POST", "/api/x/v1/agent/messages", `{"kind":"question","title":"Deploy?","options":["Ship it","Wait"],"devices":"all"}`)), &q)
	r.went("ask", "Deploy?", true, r.lap)
	if w := r.self.asPhone(t, "android-1", "POST", "/api/agent/messages/"+q.ID+"/answer", `{"answer":"Ship it"}`); w.Code != 200 {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	if got := r.agent("GET", "/api/x/v1/agent/messages/"+q.ID, ""); !strings.Contains(got, `"answer":"Ship it"`) || !strings.Contains(got, `"state":"answered"`) {
		t.Fatalf("the agent reads %s", got)
	}
}

// Presence: at a computer when any of them had recent input, and which one.
func TestPresenceAcrossComputers(t *testing.T) {
	r := newDesksRig(t)
	look := func() Presence {
		t.Helper()
		var p, both Presence
		json.Unmarshal([]byte(r.agent("GET", "/api/x/v1/presence", "")), &p)
		var out struct{ Presence Presence }
		w := r.self.req("GET", "/api/presence", local, "session", "")
		json.Unmarshal(w.Body.Bytes(), &out)
		if both = out.Presence; both.AtPC != p.AtPC || (both.ActiveComputer == nil) != (p.ActiveComputer == nil) {
			t.Fatalf("the dashboard and the agents differ: %+v %+v", both, p)
		}
		return p
	}
	r.at(time.Hour, 20*time.Second, 2*time.Hour)
	p := look()
	if a := p.ActiveComputer; !p.AtPC || !p.Confident || p.AtThisPC() || a == nil || a.ID != "lapZ" || a.Name != "Z" || a.Kind != "laptop" || a.Here ||
		a.IdleSec < 20 || a.IdleSec > 25 || !strings.Contains(p.Reason, `laptop "Z"`) || p.IdleSec != 3600 {
		t.Fatalf("at the laptop: %+v %+v", p, p.ActiveComputer)
	}
	r.at(5*time.Second, 20*time.Second, 2*time.Hour)
	if p := look(); !p.AtThisPC() || p.ActiveComputer == nil || !p.ActiveComputer.Here || p.ActiveComputer.ID != "pcS" || !strings.Contains(p.Reason, "Using this PC") {
		t.Fatalf("here: %+v", p)
	}
	r.at(time.Hour, time.Hour, 2*time.Hour)
	if p := look(); p.AtPC || p.ActiveComputer != nil {
		t.Fatalf("at none: %+v", p)
	}
	// agents running on a laptop hear about a laptop
	r.self.cfg.Update(func(c *config.Config) error { c.Kind = "laptop"; return nil })
	r.at(5*time.Second, time.Hour, time.Hour)
	if p := look(); !strings.Contains(p.Reason, "Using this laptop") || p.ActiveComputer.Kind != "laptop" {
		t.Fatalf("on a laptop: %+v", p)
	}
}

// Agents' hooks: while the user is at the laptop, a permission question goes to it and the phones and stays open as
// long as away, a finished session is news there, and the agent isn't told that the user left.
func TestHooksWhileAtLaptop(t *testing.T) {
	r := newDesksRig(t)
	r.at(time.Hour, time.Second, time.Hour)
	hook := func(body string) hookAnswer {
		t.Helper()
		var a hookAnswer
		if err := json.Unmarshal([]byte(r.agent("POST", "/api/x/v1/agent/hook", body)), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := hook(`{"event":"permission","agent":"Claude Code","session":"s1","tool":"Bash","summary":"npm test","complete":true}`)
	if a.Message == nil || a.Message.Expires.Sub(a.Message.Created) != hookWaitAway {
		t.Fatalf("the question: %+v", a.Message)
	}
	r.went("permission", "npm test", true, r.lap)
	if a := hook(`{"event":"tool_done","agent":"Claude Code","session":"s1","tool":"Bash"}`); a.Presence != "" {
		t.Errorf("told %q while the user is at the laptop", a.Presence)
	}
	if a := hook(`{"event":"stop","agent":"Claude Code","session":"s1","text":"All green"}`); a.Shown != "devices" {
		t.Errorf("shown %q", a.Shown)
	}
	r.went("finished", "Claude Code", true, r.lap)
	r.at(time.Hour, time.Hour, time.Hour)
	if a := hook(`{"event":"tool_done","agent":"Claude Code","session":"s1","tool":"Bash"}`); !strings.Contains(a.Presence, "stepped away") {
		t.Errorf("away from all: %q", a.Presence)
	}
}

// Who may ask how long this computer has been idle: a paired computer with its token, over the home network or
// Tailscale. Phones, unpaired devices, wrong tokens, this computer and Bluetooth may not.
func TestIdleOnlyForPairedComputers(t *testing.T) {
	r := newDesksRig(t)
	r.lap.set(42 * time.Second)
	var a idleAnswer
	if err := r.self.srv.workDo(t.Context(), http.MethodGet, "lapZ", idlePath, "", nil, computersAnswer, &a); err != nil || a != (idleAnswer{42, "laptop", "Z"}) {
		t.Fatalf("a paired computer: %+v %v", a, err)
	}
	e := newEnv(t, nil)
	e.srv.opt.UserIdle = func() time.Duration { return time.Minute }
	const ts, phone = "100.64.1.21:50000", "100.64.1.9:50000"
	tok := e.pair(t, "srv1", "server", "100.64.1.21")
	ptok := e.pair(t, "ph1", "phone", "100.64.1.9")
	if w := e.req("GET", idlePath, ts, tok, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"idleSec":60`) || !strings.Contains(w.Body.String(), `"name":"Desk"`) {
		t.Fatalf("over Tailscale: %d %s", w.Code, w.Body)
	}
	for what, code := range map[string]int{
		"a phone":                 e.req("GET", idlePath, phone, ptok, "").Code,
		"no token":                e.req("GET", idlePath, ts, "", "").Code,
		"a wrong token":           e.req("GET", idlePath, ts, "wrong-token", "").Code,
		"unpaired":                e.req("GET", idlePath, "100.64.1.77:50000", "wrong-token", "").Code,
		"another node's token":    e.req("GET", idlePath, "100.64.1.78:50000", tok, "").Code,
		"the internet":            e.req("GET", idlePath, "8.8.8.8:1", tok, "").Code,
		"this computer":           e.req("GET", idlePath, local, testKey, "").Code,
		"Bluetooth":               e.viaReq(viaBT, "GET", idlePath, btPhone, tok, "").Code,
		"the agents' token":       e.xreq("GET", idlePath, connectAgent(t, e), "").Code,
		"a phone, home network":   e.viaReq(viaLAN, "GET", idlePath, lanPhone, ptok, "").Code,
		"no token, home network":  e.viaReq(viaLAN, "GET", idlePath, lanPhone, "", "").Code,
		"wrong one, home network": e.viaReq(viaLAN, "GET", idlePath, lanPhone, "wrong-token", "").Code,
	} {
		if code != 401 && code != 403 {
			t.Errorf("%s: %d", what, code)
		}
	}
	for range computersRate {
		e.req("GET", idlePath, ts, tok, "")
	}
	if w := e.req("GET", idlePath, ts, tok, ""); w.Code != 429 {
		t.Errorf("no limit: %d", w.Code)
	}
}

// A server without a desktop can't tell when it was used: it never counts as the computer in use while another is,
// neither when it is asked nor for its own agents.
func TestIdleUnknown(t *testing.T) {
	r := newDesksRig(t)
	unknown := func() bool { return false }
	r.at(time.Hour, 0, time.Minute)
	r.lap.srv.opt.IdleKnown = unknown // "0 s" there means nothing
	if a := r.self.srv.lastUsedComputer(t.Context()); a == nil || a.ID != "pcT" {
		t.Fatalf("asked: %+v", a)
	}
	r.self.srv.opt.IdleKnown = unknown
	r.at(0, 0, time.Minute)
	if a := r.self.srv.lastUsedComputer(t.Context()); a == nil || a.ID != "pcT" {
		t.Fatalf("its own agents: %+v", a)
	}
	r.at(0, 0, time.Hour)
	if a := r.self.srv.lastUsedComputer(t.Context()); a == nil || !a.Here {
		t.Fatalf("no other in use: %+v", a)
	}
}

// Every kind of heavy work goes where the Processing device says, unless it has its own choice.
func TestProcessingDevice(t *testing.T) {
	w := newWorkRig(t)
	w.help.cfg.Update(func(c *config.Config) error { c.Kind = "laptop"; return nil })
	put := func(body string, code int, want string) workView {
		t.Helper()
		r := w.lap.req("PUT", "/api/work/local", local, "session", body)
		var v workView
		if r.Code != code || !strings.Contains(r.Body.String(), want) || code == 200 && json.Unmarshal(r.Body.Bytes(), &v) != nil {
			t.Fatalf("%s: %d %s", body, r.Code, r.Body)
		}
		return v
	}
	put(`{"device":"nobody"}`, 400, "not one of your paired computers")
	put(`{"device":"pcA"}`, 400, "isn't allowed")
	put(`{"where":{"jobs":"nobody"}}`, 400, "not one of your paired computers")
	put(`{"where":{"cooking":"auto"}}`, 400, "unknown kind")
	if d := w.lap.cfg.Get().Voice.Work; d.Device != "" || d.Away() {
		t.Fatalf("a refused choice was kept: %+v", d)
	}
	w.help.setPerm("pcB", auth.PermWork, auth.Allow)
	v := put(`{"device":"pcA"}`, 200, `"device":"pcA"`)
	if len(v.Kinds) != 5 || len(v.Devices) != 1 || v.Devices[0].ID != "pcA" {
		t.Fatalf("%+v", v)
	}
	for _, k := range v.Kinds {
		if k.Where != "" || k.Effective != "pcA" {
			t.Errorf("%+v", k)
		}
		if ids := w.lap.srv.workCan(k.ID); !slices.Equal(ids, []string{"pcA"}) {
			t.Errorf("%s goes to %v", k.ID, ids)
		}
	}
	v = put(`{"where":{"dictation":"here","meetings":"auto"}}`, 200, `"effective":"auto"`)
	for _, k := range v.Kinds {
		if want := map[string]string{"dictation": "", "meetings": "auto"}; k.ID == "dictation" || k.ID == "meetings" {
			if k.Effective != want[k.ID] {
				t.Errorf("%+v", k)
			}
		} else if k.Effective != "pcA" {
			t.Errorf("%+v", k)
		}
	}
	if ids := w.lap.srv.workCan(config.WorkDictation); len(ids) != 0 {
		t.Errorf("kept here, and goes to %v", ids)
	}
	put(`{"where":{"dictation":"","meetings":""},"device":"here"}`, 200, `"device":""`)
	for _, k := range config.WorkKinds {
		if ids := w.lap.srv.workCan(k); len(ids) != 0 {
			t.Errorf("this computer: %s goes to %v", k, ids)
		}
	}
	if r := w.lap.req("GET", "/api/work/local", local, "session", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"device":""`) {
		t.Errorf("GET: %d %s", r.Code, r.Body)
	}
}

// Dictation follows the Processing device, with no choice of its own.
func TestProcessingDeviceDictation(t *testing.T) {
	w := newWorkRig(t)
	w.help.setPerm("pcB", auth.PermWork, auth.Allow)
	if r := w.lap.req("PUT", "/api/work/local", local, "session", `{"device":"pcA"}`); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
	w.hold(1, 1)
	dictWait(t, "read on the helper", func() bool { return w.last(config.WorkDictation).Device == "pcA" })
}

// Agents' jobs without a device go to the Processing device that has the command, else to the strongest that has it.
func TestJobsProcessingDevice(t *testing.T) {
	j := newJobsRig(t)
	j.help.setPerm("pcB", auth.PermJobs, auth.Allow)
	set := func(f func(*config.VoiceWork)) {
		j.lap.cfg.Update(func(c *config.Config) error { c.Voice.Work = config.VoiceWork{}; f(&c.Voice.Work); return nil })
	}
	const tests = `{"command":"Tests","wait":10}`
	set(func(*config.VoiceWork) {})
	if v := j.run(tests); v.Device != "Desk" {
		t.Fatalf("the strongest: %+v", v)
	}
	// Automatic leaves it out, and the person chose it: it is used
	set(func(w *config.VoiceWork) { w.Out = []string{"pcA"} })
	j.refused(tests, "left out of Automatic")
	set(func(w *config.VoiceWork) { w.Out, w.Device = []string{"pcA"}, "pcA" })
	if v := j.run(tests); v.Device != "Desk" {
		t.Fatalf("the Processing device: %+v", v)
	}
	// the jobs' own choice wins; one that is away leaves it to the strongest
	set(func(w *config.VoiceWork) { w.Device, w.Jobs = "pcA", "here" })
	j.refused(tests, "keeps agents' jobs on Laptop")
	if v := j.run(`{"command":"Tests","device":"Desk","wait":10}`); v.Device != "Desk" {
		t.Fatalf("named: %+v", v)
	}
	j.lap.pairAgent(t, "pcC", "100.64.1.61", 17800, "out-pcC-0123456789abcdefghijklmnopqrstuv")
	set(func(w *config.VoiceWork) { w.Jobs = "pcC" })
	if v := j.run(tests); v.Device != "Desk" {
		t.Fatalf("the chosen one is off: %+v", v)
	}
}

// Of two computers with the command, the Processing device runs it, not the first in Automatic's order.
func TestJobsProcessingDeviceFirst(t *testing.T) {
	r := newDesksRig(t)
	for _, d := range []*deskPC{r.lap, r.tower} {
		d.setPerm("pcS", auth.PermJobs, auth.Allow)
		d.cfg.Update(func(c *config.Config) error {
			c.RunCommands = config.RunCommands{On: true, Warned: true, List: []config.SavedCommand{{ID: "ctests00", Name: "Tests",
				Text: "echo ok", Shell: config.ShellSh, Dir: t.TempDir(), Agents: true}}}
			return nil
		})
		t.Cleanup(func() { waitFor(t, "the jobs' end", func() bool { return d.srv.runs().Running() == 0 }) })
	}
	for _, c := range []struct{ order, pick, want string }{{"pcT", "", "Tower"}, {"lapZ", "", "Z"}, {"pcT", "lapZ", "Z"}, {"lapZ", "pcT", "Tower"}} {
		r.self.cfg.Update(func(cfg *config.Config) error {
			cfg.Voice.Work = config.VoiceWork{Device: c.pick, Order: []string{c.order}}
			return nil
		})
		if got := r.agent("POST", "/api/x/v1/jobs", `{"command":"Tests","wait":10}`); !strings.Contains(got, `"device":"`+c.want+`"`) {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

// A recording from a phone is read where phone recordings are, not where this computer's meetings are.
func TestPhoneMeetingProcessingDevice(t *testing.T) {
	for _, c := range []struct {
		what, via string
		work      config.VoiceWork
	}{
		{"its own choice", "via-whisper-large", config.VoiceWork{PhoneMeetings: "pcA"}},
		{"the Processing device", "via-whisper-large", config.VoiceWork{Device: "pcA", Meetings: "here"}},
		{"kept here", "via-whisper-turbo", config.VoiceWork{Device: "pcA", PhoneMeetings: "here"}},
	} {
		t.Run(c.what, func(t *testing.T) {
			stubDisk(t, 100<<30, new([]string))
			w, data := newWorkMeet(t)
			oldPoll, oldFF := catchPoll, importFFmpeg
			t.Cleanup(func() { catchPoll, importFFmpeg = oldPoll, oldFF })
			catchPoll, importFFmpeg = 10*time.Millisecond, func() []string { return nil }
			w.help.setPerm("pcB", auth.PermWork, auth.Allow)
			w.lap.cfg.Update(func(cfg *config.Config) error { cfg.Voice.Work = c.work; return nil })
			w.lap.srv.workLookAt(t.Context(), "pcA")
			tok := w.lap.pair(t, "phone1", "phone", "100.64.1.7")
			up := phoneUpload(t, w.lap.env, phoneAddr, tok, "rec.wav", testSpeechWav())
			r := w.lap.req("POST", "/api/meeting/phone", phoneAddr, tok, fmt.Sprintf(`{"client":"0b7c1d1e-5d0e-4a4e-9a51-2f1f2b3c4d5e","title":"Walk",`+
				`"kind":"meeting","started":%d,"duration":80000,"audio":%q,"device":"Pixel"}`, time.Now().UnixMilli(), up))
			if r.Code != 202 {
				t.Fatalf("post: %d %s", r.Code, r.Body)
			}
			var tr string
			meetWait(t, "the transcript", func() bool { tr = w.transcript(data); return strings.Contains(tr, "second part") })
			if n := strings.Count(tr, " via-"); n == 0 || strings.Count(tr, c.via) != n {
				t.Errorf("not read %s:\n%s\n%s", c.via, tr, w.logged())
			}
			w.lap.srv.voice().meet.notes.Wait()
		})
	}
}

// A computer that answers but can't tell (an older Orbithread answers 404; a desktop whose idle time can't be read says
// -1) still gets agents' messages while none is known to be in use, and only then.
func TestAgentMessagesToUnsureComputers(t *testing.T) {
	for _, old := range []bool{true, false} {
		r := newDesksRig(t)
		if old { // the laptop runs a version without the route
			h := r.lap.srv.mux.ServeMux
			r.lap.srv.mux.ServeMux = http.NewServeMux()
			r.lap.srv.mux.ServeMux.HandleFunc("/", func(w http.ResponseWriter, q *http.Request) {
				if q.URL.Path == idlePath {
					http.NotFound(w, q)
					return
				}
				h.ServeHTTP(w, q)
			})
		} else {
			r.lap.srv.opt.IdleKnown = func() bool { return false }
		}
		send := func(title string) {
			t.Helper()
			r.fresh()
			r.agent("POST", "/api/x/v1/notify", `{"title":"`+title+`","devices":"all"}`)
		}
		// nobody else is in use
		r.at(3*time.Hour, 0, time.Hour)
		send("Unsure news")
		r.went("none known", "Unsure news", true, r.lap)
		r.at(3*time.Hour, 0, time.Hour)
		r.agent("POST", "/api/x/v1/agent/messages", `{"kind":"question","title":"Unsure ask?","options":["Yes"],"devices":"all"}`)
		r.went("ask", "Unsure ask?", true, r.lap)
		r.at(3*time.Hour, 0, time.Hour)
		r.agent("POST", "/api/x/v1/agent/hook", `{"event":"stop","agent":"Unsure hook","session":"s1","text":"done"}`)
		r.went("hook", "Unsure hook", true, r.lap)
		// a computer known to be in use takes it alone
		r.at(3*time.Hour, 0, time.Second)
		send("Tower news")
		r.went("tower in use", "Tower news", true, r.tower)
		r.at(time.Second, 0, time.Hour)
		send("Desk news")
		r.went("here in use", "Desk news", true, r.self)
		// this one can't tell either: it shows here and there
		r.self.srv.opt.IdleKnown = func() bool { return false }
		r.at(0, 0, time.Hour)
		send("Both news")
		r.went("both unsure", "Both news", true, r.self, r.lap)
		r.self.srv.opt.IdleKnown = nil
		// gone meanwhile: never lost
		r.at(3*time.Hour, 0, time.Hour)
		r.self.srv.lastUsedComputer(t.Context())
		r.lap.gone.Store(true)
		r.hangUp()
		r.agent("POST", "/api/x/v1/notify", `{"title":"Gone news","devices":"all"}`)
		r.went("gone", "Gone news", true, r.self)
	}
}

// askCard is the card of question id on the computer in use, sent there by self.
func (r *desksRig) askCard(d *deskPC, id string) *platform.IslandCard {
	for _, c := range d.srv.Cards() {
		if c.ID == "ask:pcS:"+id {
			return &c
		}
	}
	return nil
}

func (r *desksRig) ask(body string) string {
	r.t.Helper()
	var q struct{ ID string }
	json.Unmarshal([]byte(r.agent("POST", "/api/x/v1/agent/messages", body)), &q)
	r.self.srv.bg.Wait()
	return q.ID
}

// A question on the laptop in use is answered there: a press brings the answer to the computer that asked. Answered
// elsewhere, its card goes. The phone's alert says nothing about it.
func TestAskAnsweredOnLaptop(t *testing.T) {
	r := newDesksRig(t)
	r.at(time.Hour, time.Second, time.Hour)
	card := func(id string) func() bool { return func() bool { return r.askCard(r.lap, id) != nil } }
	gone := func(id string) func() bool { return func() bool { return r.askCard(r.lap, id) == nil } }

	id := r.ask(`{"kind":"question","title":"Deploy?","options":["Ship it","Wait"],"devices":"all"}`)
	waitFor(t, "the card", card(id))
	c := r.askCard(r.lap, id)
	if !c.Sticky || len(c.Buttons) != 2 || c.Buttons[1].Label != "Wait" || !strings.Contains(c.Text, "Deploy?") || !strings.Contains(c.Title, "Desk") {
		t.Fatalf("card: %+v", c)
	}
	for _, m := range ofType(r.self.inbox(t, "android-1"), model.MsgAlert) {
		if strings.Contains(string(m.Body), `"ask"`) {
			t.Errorf("the phone got %s", m.Body)
		}
	}
	r.lap.srv.cardClicked(c.ID, "a1")
	r.lap.srv.bg.Wait()
	if got := r.agent("GET", "/api/x/v1/agent/messages/"+id, ""); !strings.Contains(got, `"answer":"Wait"`) || !strings.Contains(got, `"answeredBy":"Z"`) {
		t.Fatalf("the agent reads %s", got)
	}
	waitFor(t, "the card gone", gone(id))

	id = r.ask(`{"kind":"question","title":"Second?","options":["Yes","No"],"devices":"all"}`)
	waitFor(t, "the second card", card(id))
	if w := r.self.asPhone(t, "android-1", "POST", "/api/agent/messages/"+id+"/answer", `{"answer":"Yes"}`); w.Code != 200 {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	waitFor(t, "answered on the phone: the laptop's card gone", gone(id))

	// a form: one question after another, sent together
	id = r.ask(`{"kind":"question","title":"Two things","questions":[{"question":"Which base?","options":["main","release"]},{"question":"Tests?","options":["All","Fast"]}],"devices":"all"}`)
	waitFor(t, "the form's card", card(id))
	r.lap.srv.cardClicked("ask:pcS:"+id, "a0")
	if c := r.askCard(r.lap, id); c == nil || !strings.HasPrefix(c.Text, "2 of 2: Tests?") {
		t.Fatalf("the form's second question: %+v", c)
	}
	r.lap.srv.cardClicked("ask:pcS:"+id, "a1")
	r.lap.srv.bg.Wait()
	if got := r.agent("GET", "/api/x/v1/agent/messages/"+id, ""); !strings.Contains(got, `"answers":["main","Fast"]`) {
		t.Fatalf("the form: %s", got)
	}

	// typed answers aren't possible there: the card says where
	id = r.ask(`{"kind":"question","title":"What name?","devices":"all"}`)
	waitFor(t, "the typed question's card", card(id))
	if c := r.askCard(r.lap, id); len(c.Buttons) != 0 || !strings.Contains(c.Text, "Answer on your phone or on Desk") {
		t.Fatalf("typed: %+v", c)
	}
}

// Only a paired computer's alert makes a card that answers, and a tool's permission request never carries answers.
func TestAskCardOnlyFromComputers(t *testing.T) {
	r := newDesksRig(t)
	ask := &model.AlertAsk{ID: "q1", Agent: "Claude", Until: time.Now().Add(time.Hour).UnixMilli(), Questions: []model.AlertQuestion{{Question: "Go?", Options: []string{"Yes"}}}}
	for _, from := range []string{"android-1", "stranger"} {
		r.self.srv.onAlertAsk(model.Msg{From: from}, ask, "x")
	}
	r.self.srv.onAlertAsk(model.Msg{From: "lapZ", RelayedBy: "pcT"}, ask, "x")
	old := *ask
	old.Until = time.Now().Add(-time.Hour).UnixMilli()
	r.self.srv.onAlertAsk(model.Msg{From: "lapZ"}, &old, "x")
	if c := r.self.srv.Cards(); len(c) != 0 {
		t.Errorf("cards: %+v", c)
	}
	if a := r.self.srv.askFor(&AgentMsg{ID: "t", Kind: "question", Tool: "Bash", Options: []string{"Allow"}}); a != nil {
		t.Errorf("a permission request goes out with %+v", a)
	}
}

// No input for 15 minutes, but the phone lies at this desk: presence says so, and the message shows here.
func TestDeskPhoneMeansHere(t *testing.T) {
	r := newDesksRig(t)
	r.at(15*time.Minute, time.Hour, time.Hour)
	s := r.self.srv
	r.agent("POST", "/api/x/v1/notify", `{"title":"Before","devices":"all"}`)
	r.went("nobody known here", "Before", true)
	p, unlock := s.presenceLocked()
	p.desk = map[string]*deskPrint{"android-1": {Mean: -45, SD: 1, N: 20, At: s.now()}}
	p.inbox = map[string]phoneReading{"android-1": {At: s.now(), Wifi: true, Dbm: -45}}
	unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the phone isn't probed: its last reading counts
	if got := s.presence(ctx); !got.AtPC || got.ActiveComputer == nil || !got.ActiveComputer.Here {
		t.Fatalf("presence: %+v", got)
	}
	r.agent("POST", "/api/x/v1/notify", `{"title":"After","devices":"all"}`)
	r.went("at the desk", "After", true, r.self)
	p, unlock = s.presenceLocked()
	p.inbox = map[string]phoneReading{"android-1": {At: s.now()}}
	unlock()
	if got := s.presence(ctx); got.AtPC || got.ActiveComputer != nil {
		t.Fatalf("the phone left: %+v", got)
	}
	r.agent("POST", "/api/x/v1/notify", `{"title":"Gone","devices":"all"}`)
	r.went("left", "Gone", true)
}
