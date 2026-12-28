// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/pushrelay"
)

// fakeRelay checks each push's signature against the pair key, the way orbit-relay does, and records it.
type fakeRelay struct {
	t      *testing.T
	pub    ed25519.PublicKey
	srv    *httptest.Server
	mu     sync.Mutex
	pushes []pushrelay.PushRequest
	status []int // one-shot answers, then 200
	got    chan struct{}
}

func newFakeRelay(t *testing.T, pub ed25519.PublicKey) *fakeRelay {
	f := &fakeRelay{t: t, pub: pub, got: make(chan struct{}, 16)}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/push" || r.Method != "POST" {
			w.WriteHeader(404)
			return
		}
		if _, err := pushrelay.Verify(r, f.pub, body, time.Now()); err != nil {
			t.Errorf("relay: %v", err)
			w.WriteHeader(401)
			return
		}
		var p pushrelay.PushRequest
		json.Unmarshal(body, &p)
		f.mu.Lock()
		code := 200
		if len(f.status) > 0 {
			code, f.status = f.status[0], f.status[1:]
		}
		if code == 200 {
			f.pushes = append(f.pushes, p)
		}
		f.mu.Unlock()
		w.WriteHeader(code)
		if code == 200 {
			w.Write([]byte(`{"sent":"alert"}`))
			f.got <- struct{}{}
		} else {
			w.Write([]byte(`{"error":"no"}`))
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRelay) wait(t *testing.T) pushrelay.PushRequest {
	t.Helper()
	select {
	case <-f.got:
	case <-time.After(3 * time.Second):
		t.Fatal("no push reached the relay")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pushes[len(f.pushes)-1]
}

func (f *fakeRelay) none(t *testing.T) {
	t.Helper()
	select {
	case <-f.got:
		t.Fatal("an unexpected push")
	case <-time.After(150 * time.Millisecond):
	}
}

func TestIOSPush(t *testing.T) {
	oldRetry, oldHTTP := pushRetry, pushLocalHTTP
	pushRetry, pushLocalHTTP = []time.Duration{time.Millisecond, time.Millisecond}, true
	t.Cleanup(func() { pushRetry, pushLocalHTTP = oldRetry, oldHTTP })
	idle := time.Hour
	e := vaultEnv(t, func(o *Options) { o.UserIdle = func() time.Duration { return idle } })
	tok := connectAgent(t, e)
	const phoneIP = "100.64.1.9:5000"
	ptok := e.pair(t, "iph", "phone", "100.64.1.9")

	pair, _ := pushrelay.NewPairKey()
	box, _ := pushrelay.NewBoxKey()
	relay := newFakeRelay(t, pair.Public().(ed25519.PublicKey))
	b64 := base64.RawURLEncoding.EncodeToString
	reg := `{"relay":"` + relay.srv.URL + `","key":"` + b64(pair.Seed()) + `","box":"` + b64(box.PublicKey().Bytes()) + `"}`

	// only a paired phone registers, with an https relay (or one on this machine) and real keys
	if w := e.req("PUT", "/api/push", "100.64.1.2:5000", testKey, reg); w.Code != 403 {
		t.Fatalf("a PC registered: %d", w.Code)
	}
	// Labs switch off (the default): refused, and nothing is kept
	if w := e.req("PUT", "/api/push", phoneIP, ptok, reg); w.Code != 409 || e.cfg.Get().Devices[1].Push != nil {
		t.Fatalf("registered while off: %d %s", w.Code, w.Body)
	}
	if w := e.req("PUT", "/api/config", local, testKey, `{"labs":{"iosPush":true}}`); w.Code != 200 || !e.cfg.Get().Labs.IOSPush {
		t.Fatalf("labs: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{
		`{"relay":"http://relay.example","key":"` + b64(pair.Seed()) + `","box":"` + b64(box.PublicKey().Bytes()) + `"}`,
		`{"relay":"https://relay.example","key":"c2hvcnQ","box":"` + b64(box.PublicKey().Bytes()) + `"}`,
		`{"relay":"https://relay.example","key":"` + b64(pair.Seed()) + `","box":"` + b64(make([]byte, 31)) + `"}`,
	} {
		if w := e.req("PUT", "/api/push", phoneIP, ptok, bad); w.Code != 400 {
			t.Fatalf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	// a phone that may not get agent messages ("notify" denied) can't register either
	e.cfg.Update(func(c *config.Config) error { c.Devices[1].Perms["notify"] = auth.Deny; return nil })
	if w := e.req("PUT", "/api/push", phoneIP, ptok, reg); w.Code != 403 {
		t.Fatalf("notify denied: %d %s", w.Code, w.Body)
	}
	e.cfg.Update(func(c *config.Config) error { c.Devices[1].Perms["notify"] = auth.Allow; return nil })
	// plain http to this machine only behind the developer switch
	pushLocalHTTP = false
	if w := e.req("PUT", "/api/push", phoneIP, ptok, reg); w.Code != 400 {
		t.Fatalf("http relay without the switch: %d", w.Code)
	}
	pushLocalHTTP = true
	w := e.req("PUT", "/api/push", phoneIP, ptok, reg)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"to":"`+pushrelay.ToOfSeed(pair.Seed())+`"`) ||
		!strings.Contains(w.Body.String(), `"on":true`) {
		t.Fatalf("register: %d %s", w.Code, w.Body)
	}
	// the signing key never leaves config.json
	if w := e.req("GET", "/api/config", local, testKey, ""); !strings.Contains(w.Body.String(), `"to":"`) ||
		strings.Contains(w.Body.String(), b64(pair.Seed())) || strings.Contains(w.Body.String(), `"key":"`+e.cfg.Get().Devices[1].Push.Key) {
		t.Fatalf("config shows the key: %s", w.Body)
	}
	// an Android phone with a stray target is never pushed to
	e.cfg.Update(func(c *config.Config) error {
		p := *c.Devices[1].Push
		c.Devices = append(c.Devices, config.Device{ID: "andr", Name: "Pixel", Kind: "phone", OS: "android", Push: &p})
		return nil
	})

	ask := func(body string) AgentMsg {
		t.Helper()
		w := e.xreq("POST", "/api/x/v1/agent/messages", tok, body)
		var m AgentMsg
		json.Unmarshal(w.Body.Bytes(), &m)
		if w.Code != 200 {
			t.Fatalf("post: %d %s", w.Code, w.Body)
		}
		return m
	}
	// switched off again: nothing is pushed
	e.req("PUT", "/api/config", local, testKey, `{"labs":{"iosPush":false}}`)
	ask(`{"kind":"question","title":"Deploy now?","options":["Yes","No"]}`)
	relay.none(t)
	e.req("PUT", "/api/config", local, testKey, `{"labs":{"iosPush":true}}`)
	// at the PC: the island is enough, no push
	idle = 10 * time.Second
	ask(`{"kind":"question","title":"Deploy now?","options":["Yes","No"]}`)
	relay.none(t)
	// away: the question is sealed to the phone, and only the phone can read it
	idle = time.Hour
	q := ask(`{"kind":"question","agent":"Claude Code","title":"Roll back prod?","body":"The deploy broke checkout.","options":["Yes","No"],"timeout":600}`)
	p := relay.wait(t)
	to := pushrelay.ToOfSeed(pair.Seed())
	if p.Kind != "alert" || p.Collapse != pushrelay.CollapseID(pair.Seed(), q.ID) || p.Collapse == q.ID || p.TTL < 590 ||
		p.TTL > 600 || strings.Contains(p.Box, "Roll") {
		t.Fatalf("push: %+v", p)
	}
	if _, err := pushrelay.Open(box, "alert", "another pair", p.Box); err == nil {
		t.Fatal("the box isn't bound to its pair")
	}
	pt, err := pushrelay.Open(box, "alert", to, p.Box)
	if err != nil {
		t.Fatal(err)
	}
	var m pushrelay.Message
	json.Unmarshal(pt, &m)
	if m.Form || m.Kind != "question" || m.ID != q.ID || m.PC != "self1" || m.PCName != "Desk" || m.Agent != "Claude Code" ||
		m.Title != "Roll back prod?" || m.Body != "The deploy broke checkout." || len(m.Options) != 2 || m.Expires != q.Expires.Unix() {
		t.Fatalf("message: %+v", m)
	}
	relay.none(t) // one push: the Android phone got none

	// A form keeps its first question for older apps. New apps open the whole form instead.
	form := ask(`{"kind":"question","title":"Release plan","questions":[
        {"question":"Ship today?","options":["Yes","No"]},{"question":"Which region?"}]}`)
	for _, kind := range []string{"question", "call"} {
		if kind == "call" {
			e.srv.agentPush(kind, form)
		}
		p := relay.wait(t)
		plain, err := pushrelay.Open(box, p.Kind, to, p.Box)
		var got pushrelay.Message
		if err != nil || json.Unmarshal(plain, &got) != nil || !got.Form || got.ID != form.ID || got.Kind != kind || len(got.Options) != 2 || !got.AllowText {
			t.Fatalf("form %s: %+v, %v", kind, got, err)
		}
	}

	// a call: one "call" push (not a question push too), even at the PC
	idle = 10 * time.Second
	c := ask(`{"kind":"question","title":"Prod is down, roll back?","options":["Yes","No"],"call":true,"reason":"checkout fails"}`)
	p = relay.wait(t)
	pt, err = pushrelay.Open(box, "call", to, p.Box)
	json.Unmarshal(pt, &m)
	if err != nil || p.Kind != "call" || m.Kind != "call" || m.ID != c.ID || m.Reason != "checkout fails" || m.Ring != 1 || !m.Priority ||
		len(pt) != 512 {
		t.Fatalf("call push: %+v %+v %v", p, m, err)
	}
	relay.none(t)

	// the relay has trouble: tried again
	idle = time.Hour
	relay.mu.Lock()
	relay.status = []int{503}
	relay.mu.Unlock()
	ask(`{"kind":"question","title":"Retry?"}`)
	relay.wait(t)
	if w := e.req("GET", "/api/push", local, testKey, ""); !strings.Contains(w.Body.String(), `"ok":true`) || !strings.Contains(w.Body.String(), `"on":true`) {
		t.Fatalf("status: %s", w.Body)
	}

	// pushes pile up (a slow relay): beyond 8 in flight they are dropped, nothing waits
	ps := e.srv.pushInit()
	for range pushMaxSending {
		ps.slots <- struct{}{}
	}
	ask(`{"kind":"question","title":"Crowded?"}`)
	relay.none(t)
	if w := e.req("GET", "/api/push", local, testKey, ""); !strings.Contains(w.Body.String(), "too many pushes in flight") {
		t.Fatalf("status: %s", w.Body)
	}
	for range pushMaxSending {
		<-ps.slots
	}

	// the relay says the phone is gone: the target is dropped, nothing more is sent
	relay.mu.Lock()
	relay.status = []int{410}
	relay.mu.Unlock()
	ask(`{"kind":"question","title":"Anyone?"}`)
	deadline := time.Now().Add(3 * time.Second)
	for e.cfg.Get().Devices[1].Push != nil {
		if time.Now().After(deadline) {
			t.Fatal("the target wasn't dropped")
		}
		time.Sleep(10 * time.Millisecond)
	}
	ask(`{"kind":"question","title":"Still there?"}`)
	relay.none(t)

	// the phone registers again, then unregisters
	if w := e.req("PUT", "/api/push", phoneIP, ptok, reg); w.Code != 200 || !strings.Contains(w.Body.String(), `"on":true`) {
		t.Fatalf("again: %d %s", w.Code, w.Body)
	}
	if w := e.req("DELETE", "/api/push", phoneIP, ptok, ""); w.Code != 200 || e.cfg.Get().Devices[1].Push != nil {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
}
