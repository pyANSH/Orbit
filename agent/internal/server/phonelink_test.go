// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
)

const phoneIP = "100.64.1.9"

// fakeStream is an audio.Player / audio.Stream that records what is written.
type fakeStream struct {
	mu    sync.Mutex
	got   []byte
	done  chan struct{}
	once  sync.Once
	onPCM func([]byte)
}

func newFakeStream() *fakeStream            { return &fakeStream{done: make(chan struct{})} }
func (f *fakeStream) Stop()                 { f.once.Do(func() { close(f.done) }) }
func (f *fakeStream) Done() <-chan struct{} { return f.done }
func (f *fakeStream) Write(b []byte)        { f.mu.Lock(); f.got = append(f.got, b...); f.mu.Unlock() }
func (f *fakeStream) bytes() []byte         { f.mu.Lock(); defer f.mu.Unlock(); return bytes.Clone(f.got) }

// linkEnv is an agent with a paired phone "ph1" (reporting, so it has an inbox), a cable, loopback and speakers.
type linkEnv struct {
	*env
	tok      string
	player   *fakeStream // the last mic / speakers player
	loop     *fakeStream // the last loopback capture
	playerMu sync.Mutex
}

func newLinkEnv(t *testing.T) *linkEnv {
	t.Helper()
	e := &linkEnv{env: newEnv(t, nil)}
	e.tok = e.pair(t, "ph1", "phone", phoneIP)
	e.reg.AddReport(model.Report{ID: "ph1", Name: "Dev ph1", Kind: "phone"})
	oldVM, oldPB, oldR, oldL, oldLOK, oldOut := audioVirtualMic, audioPlayback, linkRender, linkLoopback, linkLoopbackOK, linkHasOutput
	oldPC := linkPCLoopback
	oldWait := readerWait
	readerWait = 20 * time.Millisecond // the recorder has no read deadlines
	audioVirtualMic = func() (string, string) { return "cable-id", "CABLE Input" }
	newPlayer := func() (audio.Player, error) {
		p := newFakeStream()
		e.playerMu.Lock()
		e.player = p
		e.playerMu.Unlock()
		return p, nil
	}
	audioPlayback = func(id string) (audio.Player, error) {
		if id != "cable-id" {
			return nil, fmt.Errorf("wrong endpoint %q", id)
		}
		return newPlayer()
	}
	linkRender = func(id string, rate, ch int) (audio.Player, error) {
		if id != "" || rate != 48000 || ch != 2 {
			return nil, fmt.Errorf("wrong render %q %d %d", id, rate, ch)
		}
		return newPlayer()
	}
	linkLoopback = func(on func([]byte)) (audio.Stream, error) {
		f := newFakeStream()
		f.onPCM = on
		e.playerMu.Lock()
		e.loop = f
		e.playerMu.Unlock()
		return f, nil
	}
	linkPCLoopback = linkLoopback
	linkLoopbackOK = func() bool { return true }
	linkHasOutput = func() bool { return true }
	oldCable := audioCableMic
	audioCableMic = func(string) func() { return func() {} }
	t.Cleanup(func() {
		linkPCLoopback = oldPC
		audioCableMic = oldCable
		e.srv.StopPhoneLinks()
		audioVirtualMic, audioPlayback, linkRender, linkLoopback, linkLoopbackOK, linkHasOutput = oldVM, oldPB, oldR, oldL, oldLOK, oldOut
		readerWait = oldWait
		e.srv.StopPhoneLinks()
	})
	return e
}

func (e *linkEnv) lastPlayer() *fakeStream {
	e.playerMu.Lock()
	defer e.playerMu.Unlock()
	return e.player
}
func (e *linkEnv) lastLoop() *fakeStream { e.playerMu.Lock(); defer e.playerMu.Unlock(); return e.loop }

// phone sends a request as the paired phone.
func (e *linkEnv) phone(method, target, body string) *httptest.ResponseRecorder {
	return e.req(method, target, phoneIP+":50000", e.tok, body)
}

// phoneReq builds a request from the phone with a streaming body.
func (e *linkEnv) phoneReq(method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, "http://100.64.0.1:47800"+target, body)
	r.RemoteAddr = phoneIP + ":50000"
	r.Header.Set("Authorization", "Bearer "+e.tok)
	return r
}

// grant asks for a stream of kind (optionally with a ticket) and returns its id.
func (e *linkEnv) grant(t *testing.T, kind, ticket string, low bool) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"kind": kind, "ticket": ticket, "low": low})
	w := e.phone("POST", "/api/phone/link", string(body))
	if w.Code != 200 {
		t.Fatalf("grant %s: %d %s", kind, w.Code, w.Body)
	}
	var out struct {
		Stream string
		Kind   string
		Rate   int
		Mic    string
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	return out.Stream
}

// mediaLinks takes the media_link messages queued for the phone.
func (e *linkEnv) mediaLinks(t *testing.T) []model.MediaLinkBody {
	t.Helper()
	var out []model.MediaLinkBody
	msgs, _ := e.srv.inbox.take("ph1", time.Now())
	for _, m := range msgs {
		if m.Type != model.MsgMediaLink {
			continue
		}
		if m.Origin != model.OriginLocal || m.From != "self1" {
			t.Fatalf("media_link from %s origin %s", m.From, m.Origin)
		}
		var b model.MediaLinkBody
		json.Unmarshal(m.Body, &b)
		out = append(out, b)
	}
	return out
}

// Who may use which route: phones only for the phone side, this PC's session only for the dashboard side.
func TestPhoneLinkAuth(t *testing.T) {
	e := newLinkEnv(t)
	e.pair(t, "w1", "watch", "100.64.1.10")
	watchTok := "tok-w1-0123456789abcdefghijklmnopqrstuv"
	for _, c := range []struct {
		name, method, path, remote, key, body string
		want                                  int
	}{
		{"phone info", "GET", "/api/phone/link", phoneIP + ":1", e.tok, "", 200},
		{"PC info", "GET", "/api/phone/link", tsPeer, testKey, "", 403},
		{"session info", "GET", "/api/phone/link", local, "session", "", 403},
		{"no token", "GET", "/api/phone/link", phoneIP + ":1", "", "", 401},
		{"watch", "POST", "/api/phone/link", "100.64.1.10:1", watchTok, `{"kind":"mic"}`, 403},
		{"PC link", "POST", "/api/phone/link", tsPeer, testKey, `{"kind":"mic"}`, 403},
		{"session link", "POST", "/api/phone/link", local, "session", `{"kind":"mic"}`, 403},
		{"unknown kind", "POST", "/api/phone/link", phoneIP + ":1", e.tok, `{"kind":"webcam"}`, 400},
		{"camera without ticket", "POST", "/api/phone/link", phoneIP + ":1", e.tok, `{"kind":"camera"}`, 403},
		{"bad ticket", "POST", "/api/phone/link", phoneIP + ":1", e.tok, `{"kind":"mic","ticket":"nope"}`, 403},
		{"mic", "POST", "/api/phone/link", phoneIP + ":1", e.tok, `{"kind":"mic"}`, 200},
		{"stream without grant", "POST", "/api/phone/link/mic?stream=x", phoneIP + ":1", e.tok, "", 403},
		{"PC stream", "GET", "/api/phone/link/listen?stream=x", tsPeer, testKey, "", 403},
		{"PC stop", "DELETE", "/api/phone/link/mic", tsPeer, testKey, "", 403},
		{"phone stop", "DELETE", "/api/phone/link/mic", phoneIP + ":1", e.tok, "", 200},
		{"phone stop unknown", "DELETE", "/api/phone/link/x", phoneIP + ":1", e.tok, "", 400},
		{"PC screenshot", "POST", "/api/phone/screenshot", tsPeer, testKey, "x", 403},
		// the dashboard side is this PC's only
		{"phone dashboard view", "GET", "/api/devices/ph1/link", phoneIP + ":1", e.tok, "", 403},
		{"phone dashboard start", "POST", "/api/devices/ph1/link", phoneIP + ":1", e.tok, `{"kind":"mic","op":"start"}`, 403},
		{"PC dashboard start", "POST", "/api/devices/ph1/link", tsPeer, testKey, `{"kind":"mic","op":"start"}`, 403},
		{"phone dashboard stop", "DELETE", "/api/devices/ph1/link/mic", phoneIP + ":1", e.tok, "", 403},
		{"phone camera view", "GET", "/api/devices/ph1/camera", phoneIP + ":1", e.tok, "", 403},
		{"phone shot settings", "GET", "/api/phone/screenshots", phoneIP + ":1", e.tok, "", 403},
		{"phone shot settings put", "PUT", "/api/phone/screenshots", phoneIP + ":1", e.tok, `{"on":false}`, 403},
		{"session view", "GET", "/api/devices/ph1/link", local, "session", "", 200},
		{"session view of a PC", "GET", "/api/devices/peer1/link", local, "session", "", 404},
		{"session start PC", "POST", "/api/devices/peer1/link", local, "session", `{"kind":"mic","op":"start"}`, 404},
		{"session camera none", "GET", "/api/devices/ph1/camera", local, "session", "", 404},
		{"session bad op", "POST", "/api/devices/ph1/link", local, "session", `{"kind":"mic","op":"go"}`, 400},
		{"session torch idle", "POST", "/api/devices/ph1/link", local, "session", `{"kind":"camera","op":"torch","on":true}`, 409},
		{"session switch mic", "POST", "/api/devices/ph1/link", local, "session", `{"kind":"mic","op":"switch"}`, 400},
	} {
		if w := e.req(c.method, c.path, c.remote, c.key, c.body); w.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, w.Code, w.Body, c.want)
		}
	}
	// a phone may not post media_link itself; a PC may (it reaches the phone through this PC's inbox)
	if w := e.phone("POST", "/api/msg", `{"id":"m1","type":"media_link","to":"ph1","body":{"kind":"mic","op":"start"}}`); w.Code != 403 {
		t.Fatalf("phone media_link: %d", w.Code)
	}
	if w := e.req("POST", "/api/msg", tsPeer, testKey, `{"id":"m2","type":"media_link","to":"ph1","body":{"kind":"mic","op":"stop"}}`); w.Code != 200 {
		t.Fatalf("PC media_link: %d %s", w.Code, w.Body)
	}
}

// The PC-side permission per kind: allow, ask (prompt here) or deny; mic/listen ask by default.
func TestPhoneLinkPermissions(t *testing.T) {
	if d := auth.DefaultPerms("phone"); d[auth.PermMic] != auth.Ask || d[auth.PermListen] != auth.Ask {
		t.Fatalf("defaults %v", d)
	}
	if lvl := auth.TrustOf(auth.FillPerms(map[string]auth.Decision{auth.PermMic: auth.Allow}, "phone"), "phone"); lvl != auth.TrustFull {
		t.Fatalf("Always allow left the level: %s", lvl)
	}
	e := newLinkEnv(t)
	var mu sync.Mutex
	var asked []string
	answer := false
	old := auth.Consent
	auth.Consent = func(peer, perm, detail string) (bool, bool) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, perm)
		return answer, answer
	}
	t.Cleanup(func() { auth.Consent = old })
	for _, c := range []struct {
		kind, perm string
		d          auth.Decision
		answer     bool
		want       int
		ask        bool
	}{
		{"mic", auth.PermMic, auth.Allow, false, 200, false},
		{"mic", auth.PermMic, auth.Deny, true, 403, false},
		{"mic", auth.PermMic, auth.Ask, false, 403, true},
		{"mic", auth.PermMic, auth.Ask, true, 200, true}, // "Always allow" → allow
		{"listen", auth.PermListen, auth.Ask, false, 403, true},
		{"listen", auth.PermListen, auth.Deny, false, 403, false},
		{"speakers", auth.PermMedia, auth.Deny, false, 403, false},
		{"speakers", auth.PermMedia, auth.Allow, false, 200, false},
	} {
		e.setPerm("ph1", c.perm, c.d)
		mu.Lock()
		asked, answer = nil, c.answer
		mu.Unlock()
		w := e.phone("POST", "/api/phone/link", `{"kind":"`+c.kind+`"}`)
		mu.Lock()
		gotAsk := len(asked) > 0
		mu.Unlock()
		if w.Code != c.want || gotAsk != c.ask {
			t.Errorf("%s %s: %d asked=%v, want %d asked=%v (%s)", c.kind, c.d, w.Code, gotAsk, c.want, c.ask, w.Body)
		}
	}
	if d, _ := e.cfg.Get().Device("ph1"); d.Perms[auth.PermMic] != auth.Allow {
		t.Fatalf("Always allow not kept: %v", d.Perms[auth.PermMic])
	}
	// what this PC can't do: 409 with what to do
	audioVirtualMic = func() (string, string) { return "", "" }
	linkLoopbackOK = func() bool { return false }
	e.setPerm("ph1", auth.PermListen, auth.Allow)
	if w := e.phone("POST", "/api/phone/link", `{"kind":"mic"}`); w.Code != 409 || !strings.Contains(errorOf(t, w), "VB-CABLE") {
		t.Fatalf("no cable: %d %s", w.Code, w.Body)
	}
	if w := e.phone("POST", "/api/phone/link", `{"kind":"listen"}`); w.Code != 409 {
		t.Fatalf("no loopback: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/devices/ph1/link", local, "session", `{"kind":"mic","op":"start"}`); w.Code != 409 {
		t.Fatalf("start without cable: %d", w.Code)
	}
	var info struct {
		Cable    string
		Loopback bool
		Perms    map[string]string
	}
	json.Unmarshal(e.phone("GET", "/api/phone/link", "").Body.Bytes(), &info)
	if info.Cable != "" || info.Loopback || info.Perms["mic"] != "allow" || info.Perms["media"] != "allow" {
		t.Fatalf("info %+v", info)
	}
}

// Tickets: single use, 2 min, bound to kind and phone. Streams: single use, 30 s, bound to the phone.
func TestLinkTicketAndStreamLifetimes(t *testing.T) {
	h := &linkHub{tickets: map[string]linkTicket{}, grants: map[string]linkGrant{}, active: map[string]*activeLink{},
		errs: map[string]string{}, cams: map[string]*camRelay{}}
	t0 := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name         string
		phone, kind  string
		at           time.Duration
		want, second bool
	}{
		{"fresh", "p1", "mic", time.Second, true, false},
		{"other phone", "p2", "mic", time.Second, false, false}, // burnt for p1 too
		{"other kind", "p1", "listen", time.Second, false, false},
		{"just in time", "p1", "mic", ticketTTL - time.Millisecond, true, false},
		{"expired", "p1", "mic", ticketTTL, false, false},
	} {
		tok := h.mintTicket("p1", "mic", t0)
		if !h.waiting("p1", "mic", t0.Add(c.at)) == (c.at < ticketTTL) {
			t.Errorf("%s: waiting wrong", c.name)
		}
		if got := h.useTicket(tok, c.phone, c.kind, t0.Add(c.at)); got != c.want {
			t.Errorf("%s: first use %v", c.name, got)
		}
		if got := h.useTicket(tok, "p1", "mic", t0.Add(c.at)); got != c.second {
			t.Errorf("%s: second use %v", c.name, got)
		}
	}
	// a new ticket replaces the old one for the same phone and kind
	a := h.mintTicket("p1", "mic", t0)
	b := h.mintTicket("p1", "mic", t0)
	if h.useTicket(a, "p1", "mic", t0) || !h.useTicket(b, "p1", "mic", t0) {
		t.Fatal("old ticket still valid")
	}
	for _, c := range []struct {
		name        string
		phone, kind string
		at          time.Duration
		want        bool
	}{
		{"fresh", "p1", "mic", time.Second, true},
		{"other phone", "p2", "mic", time.Second, false},
		{"other kind", "p1", "speakers", time.Second, false},
		{"expired", "p1", "mic", streamTTL, false},
	} {
		id := h.grant("p1", "mic", false, false, false, t0)
		_, got := h.useGrant(id, c.phone, c.kind, t0.Add(c.at))
		if got != c.want {
			t.Errorf("stream %s: %v", c.name, got)
		}
		if _, again := h.useGrant(id, "p1", "mic", t0.Add(c.at)); again && c.want {
			t.Errorf("stream %s: used twice", c.name)
		}
	}
	old := h.grant("p1", "mic", false, false, false, t0)
	cur := h.grant("p1", "mic", true, false, false, t0)
	if _, ok := h.useGrant(old, "p1", "mic", t0); ok {
		t.Fatal("replaced stream id still valid")
	}
	if g, ok := h.useGrant(cur, "p1", "mic", t0); !ok || !g.low {
		t.Fatal("current stream id refused")
	}
	if _, ok := h.useGrant("", "p1", "mic", t0); ok {
		t.Fatal("empty id accepted")
	}
}

// The dashboard starts a link: a ticket goes to the phone in a media_link (2 min), and it stands in for the
// permission once — even "deny", because the user at this PC asked.
func TestDashboardStartsLink(t *testing.T) {
	e := newLinkEnv(t)
	e.setPerm("ph1", auth.PermMic, auth.Deny)
	if w := e.req("POST", "/api/devices/ph1/link", local, "session", `{"kind":"mic","op":"start"}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"waiting":true`) {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	msgs := e.mediaLinks(t)
	if len(msgs) != 1 || msgs[0].Kind != "mic" || msgs[0].Op != "start" || msgs[0].Ticket == "" {
		t.Fatalf("msgs %+v", msgs)
	}
	var st struct {
		Links map[string]struct{ On, Waiting bool }
	}
	json.Unmarshal(e.req("GET", "/api/devices/ph1/link", local, "session", "").Body.Bytes(), &st)
	if !st.Links["mic"].Waiting || st.Links["mic"].On || st.Links["listen"].Waiting {
		t.Fatalf("status %+v", st)
	}
	stream := e.grant(t, "mic", msgs[0].Ticket, false)
	if w := e.phone("POST", "/api/phone/link", `{"kind":"mic","ticket":"`+msgs[0].Ticket+`"}`); w.Code != 403 {
		t.Fatalf("ticket used twice: %d", w.Code)
	}
	// the mic stream: whole samples into the cable, then {"ok":true}
	w := e.phone("POST", "/api/phone/link/mic?stream="+stream, "\x01\x02\x03\x04\x05")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("mic stream: %d %s", w.Code, w.Body)
	}
	if got := e.lastPlayer().bytes(); !bytes.Equal(got, []byte{1, 2, 3, 4}) {
		t.Fatalf("played %v", got)
	}
	if w := e.phone("POST", "/api/phone/link/mic?stream="+stream, "\x01\x02"); w.Code != 403 {
		t.Fatalf("stream used twice: %d", w.Code)
	}
	// a ticket for the camera, the only way to open it; switch / torch while it runs
	e.req("POST", "/api/devices/ph1/link", local, "session", `{"kind":"camera","op":"start","facing":"front"}`)
	msgs = e.mediaLinks(t)
	if len(msgs) != 1 || msgs[0].Kind != "camera" || msgs[0].Facing != "front" {
		t.Fatalf("camera msgs %+v", msgs)
	}
	if w := e.req("POST", "/api/devices/ph1/link", local, "session", `{"kind":"camera","op":"start","facing":"up"}`); w.Code != 400 {
		t.Fatalf("bad facing: %d", w.Code)
	}
	// the phone refuses: DELETE → the dashboard shows it
	e.phone("DELETE", "/api/phone/link/camera", "")
	json.Unmarshal(e.req("GET", "/api/devices/ph1/link", local, "session", "").Body.Bytes(), &st)
	var raw map[string]map[string]map[string]any
	json.Unmarshal(e.req("GET", "/api/devices/ph1/link", local, "session", "").Body.Bytes(), &raw)
	if raw["links"]["camera"]["waiting"] != false || raw["links"]["camera"]["error"] == nil {
		t.Fatalf("refused camera: %v", raw["links"]["camera"])
	}
	// stop from the dashboard queues media_link stop
	if w := e.req("DELETE", "/api/devices/ph1/link/listen", local, "session", ""); w.Code != 200 {
		t.Fatalf("stop: %d", w.Code)
	}
	if msgs = e.mediaLinks(t); len(msgs) != 1 || msgs[0].Op != "stop" || msgs[0].Kind != "listen" {
		t.Fatalf("stop msgs %+v", msgs)
	}
	// media_link expires from the inbox like ring
	m := e.srv.newMsg(model.MsgMediaLink, "ph1", model.MediaLinkBody{Kind: "mic", Op: "stop"})
	e.srv.inbox.push("ph1", m, time.Now().Add(-ringTTL-time.Second))
	if got, _ := e.srv.inbox.take("ph1", time.Now()); len(got) != 0 {
		t.Fatalf("expired media_link delivered: %v", got)
	}
}

// startUpload runs a streaming upload in the background; the pipe writer feeds it.
func (e *linkEnv) startUpload(path string) (*io.PipeWriter, chan *httptest.ResponseRecorder) {
	pr, pw := io.Pipe()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, e.phoneReq("POST", path, pr))
		done <- w
	}()
	return pw, done
}

func (e *linkEnv) running(kind string) bool {
	_, on := e.srv.plink().running("ph1", kind)
	return on
}

// A running upload ends at once when this PC stops it, when the phone's permission narrows and when it's unpaired.
func TestUploadStops(t *testing.T) {
	e := newLinkEnv(t)
	for _, c := range []struct {
		name string
		stop func()
		kind string
	}{
		{"dashboard stop", func() { e.req("DELETE", "/api/devices/ph1/link/mic", local, "session", "") }, "mic"},
		{"phone stop", func() { e.phone("DELETE", "/api/phone/link/speakers", "") }, "speakers"},
		{"permission narrowed", func() { e.setPerm("ph1", auth.PermMic, auth.Ask) }, "mic"},
		{"media denied", func() { e.setPerm("ph1", auth.PermMedia, auth.Deny) }, "speakers"},
		{"quit", func() { e.srv.StopPhoneLinks() }, "mic"},
	} {
		perm, _ := linkPerm(c.kind)
		e.setPerm("ph1", perm, auth.Allow)
		pw, done := e.startUpload("/api/phone/link/" + c.kind + "?stream=" + e.grant(t, c.kind, "", false))
		pw.Write([]byte{1, 2, 3, 4, 5, 6, 7, 8})
		waitUntil(t, func() bool { return e.running(c.kind) && len(e.lastPlayer().bytes()) == 8 })
		c.stop()
		select {
		case w := <-done:
			if w.Code != 200 {
				t.Errorf("%s: %d", c.name, w.Code)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: upload still running", c.name)
		}
		pw.Close()
		if e.running(c.kind) {
			t.Errorf("%s: still registered", c.name)
		}
	}
	// unpairing ends everything and forgets grants
	pw, done := e.startUpload("/api/phone/link/mic?stream=" + e.grant(t, "mic", "", false))
	defer pw.Close()
	pw.Write([]byte{1, 2})
	waitUntil(t, func() bool { return e.running("mic") })
	pending := e.grant(t, "listen", "", false)
	if w := e.req("DELETE", "/api/paired/ph1", local, "session", ""); w.Code != 200 {
		t.Fatalf("unpair: %d", w.Code)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("upload survived unpairing")
	}
	if _, ok := e.srv.plink().useGrant(pending, "ph1", "listen", time.Now()); ok {
		t.Fatal("grant survived unpairing")
	}
}

// syncRec is a ResponseWriter that can be read while the handler writes.
type syncRec struct {
	mu   sync.Mutex
	hdr  http.Header
	code int
	buf  bytes.Buffer
}

func (s *syncRec) Header() http.Header { return s.hdr }
func (s *syncRec) WriteHeader(c int) {
	s.mu.Lock()
	if s.code == 0 {
		s.code = c
	}
	s.mu.Unlock()
}
func (s *syncRec) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.code == 0 {
		s.code = 200
	}
	return s.buf.Write(b)
}
func (s *syncRec) Flush() {}
func (s *syncRec) bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Clone(s.buf.Bytes())
}

// Listening: PCM on a steady 10 ms clock, silence when nothing plays, "low" = 24 kHz mono from the 48 kHz capture.
func TestListenStream(t *testing.T) {
	e := newLinkEnv(t)
	for _, low := range []bool{false, true} {
		stream := e.grant(t, "listen", "", low)
		rec := &syncRec{hdr: http.Header{}}
		done := make(chan struct{})
		go func() {
			e.srv.Handler().ServeHTTP(rec, e.phoneReq("GET", "/api/phone/link/listen?stream="+stream, nil))
			close(done)
		}()
		waitUntil(t, func() bool { return e.running("listen") && len(rec.bytes()) > 0 })
		want, packet := "audio/L16; rate=48000; channels=2", 1920
		if low {
			want, packet = "audio/L16; rate=24000; channels=1", 480
		}
		if ct := rec.Header().Get("Content-Type"); ct != want {
			t.Fatalf("content type %q", ct)
		}
		// 10 ms of a loud 48 kHz stereo tone
		var tone []byte
		for range 480 {
			tone = binary.LittleEndian.AppendUint16(tone, uint16(20000))
			tone = binary.LittleEndian.AppendUint16(tone, uint16(20000))
		}
		e.lastLoop().onPCM(tone)
		waitUntil(t, func() bool { return bytes.Contains(rec.bytes(), []byte{0x20, 0x4e, 0x20, 0x4e}) })
		e.phone("DELETE", "/api/phone/link/listen", "")
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("listen still running")
		}
		if n := len(rec.bytes()); n%packet != 0 {
			t.Fatalf("low=%v: %d bytes is not whole packets", low, n)
		}
	}
}

func TestPCMPacer(t *testing.T) {
	q := &pcmPacer{packet: 4}
	if got := q.take(2); !bytes.Equal(got, make([]byte, 8)) {
		t.Fatalf("idle = %v, want silence", got)
	}
	q.push([]byte{1, 1, 1, 1, 2, 2})
	if got := q.take(2); !bytes.Equal(got, []byte{1, 1, 1, 1, 2, 2, 0, 0}) {
		t.Fatalf("partial = %v", got)
	}
	// more than 200 ms piles up: only the newest listenKeep packets stay
	for i := range listenMaxQueue + 5 {
		q.push([]byte{byte(i), byte(i), byte(i), byte(i)})
	}
	if q.drops == 0 || len(q.buf) > listenMaxQueue*4 {
		t.Fatalf("queued %d bytes, drops %d", len(q.buf), q.drops)
	}
	for i := range 3 * listenMaxQueue {
		q.push([]byte{byte(i), 0, 0, 0})
		if len(q.buf) > listenMaxQueue*4 {
			t.Fatal("over 200 ms queued")
		}
	}
	q.trim(1)
	if len(q.buf) != 4 {
		t.Fatalf("trim kept %d", len(q.buf))
	}
}

// The island offers "Play on <phone>" for this PC's media and "Play on this PC" for a phone's.
func TestIslandHandoff(t *testing.T) {
	e := newLinkEnv(t)
	now := time.Now()
	devs := []model.Device{{ID: "self1", Name: "Desk", Source: "self", Online: true},
		{ID: "ph1", Name: "Dev ph1", Kind: "phone", Source: "report", Online: true, LastSeen: &now},
		{ID: "ph9", Name: "Stranger", Kind: "phone", Source: "report", Online: true, LastSeen: &now}} // not paired
	if k, p := e.srv.handoffTarget("self1", devs); k != "listen" || p.ID != "ph1" {
		t.Fatalf("self → %s %s", k, p.ID)
	}
	if k, p := e.srv.handoffTarget("ph1", devs); k != "speakers" || p.ID != "ph1" {
		t.Fatalf("phone → %s %s", k, p.ID)
	}
	if k, _ := e.srv.handoffTarget("ph9", devs); k != "" {
		t.Fatalf("unpaired phone → %s", k)
	}
	devs[1].Online = false
	if k, _ := e.srv.handoffTarget("self1", devs); k != "" {
		t.Fatalf("offline phone → %s", k)
	}
	e.srv.islandHandoff("ph1") // the registry has ph1 online (it reported)
	if msgs := e.mediaLinks(t); len(msgs) != 1 || msgs[0].Kind != "speakers" || msgs[0].Ticket == "" {
		t.Fatalf("handoff msgs %+v", msgs)
	}
}

// A config change that keeps the permission (or widens it) leaves links alone.
func TestLinkConfigWatchKeepsWidened(t *testing.T) {
	e := newLinkEnv(t)
	e.setPerm("ph1", auth.PermMic, auth.Ask)
	pw, done := e.startUpload("/api/phone/link/mic?stream=" + e.grant(t, "mic", e.srv.plink().mintTicket("ph1", "mic", time.Now()), false))
	defer pw.Close()
	pw.Write([]byte{1, 2})
	waitUntil(t, func() bool { return e.running("mic") })
	e.setPerm("ph1", auth.PermMic, auth.Allow)
	e.cfg.Update(func(c *config.Config) error { c.Name = "Desk 2"; return nil })
	select {
	case <-done:
		t.Fatal("widening ended the link")
	case <-time.After(50 * time.Millisecond):
	}
	if !e.running("mic") {
		t.Fatal("link gone")
	}
	pw.Close()
	<-done
}

// Mute while listening: the PC's speakers are muted for the stream (only when they weren't) and restored when it
// ends; the phone can give the sound back mid-stream.
func TestListenMute(t *testing.T) {
	old := listenMuteMarker
	listenMuteMarker = func() string { return "" }
	t.Cleanup(func() { listenMuteMarker = old })
	e := newLinkEnv(t)
	vol := &fakeVolume{level: 50}
	e.srv.opt.Volume = vol
	listen := func(mute bool) (*syncRec, chan struct{}) {
		body, _ := json.Marshal(map[string]any{"kind": "listen", "mute": mute})
		w := e.phone("POST", "/api/phone/link", string(body))
		var out struct{ Stream string }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		rec := &syncRec{hdr: http.Header{}}
		done := make(chan struct{})
		go func() {
			e.srv.Handler().ServeHTTP(rec, e.phoneReq("GET", "/api/phone/link/listen?stream="+out.Stream, nil))
			close(done)
		}()
		waitUntil(t, func() bool { return e.running("listen") && len(rec.bytes()) > 0 })
		return rec, done
	}
	stop := func(done chan struct{}) {
		e.phone("DELETE", "/api/phone/link/listen", "")
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("listen still running")
		}
	}
	rec, done := listen(true)
	if !vol.muted || rec.Header().Get("X-Orbit-Muted") != "1" {
		t.Fatalf("muted=%v header=%q", vol.muted, rec.Header().Get("X-Orbit-Muted"))
	}
	if w := e.phone("POST", "/api/phone/link/listen/mute", `{"on":false}`); w.Code != 200 || vol.muted {
		t.Fatalf("unmute mid-stream: %d muted=%v", w.Code, vol.muted)
	}
	if w := e.phone("POST", "/api/phone/link/listen/mute", `{"on":true}`); w.Code != 200 || !vol.muted {
		t.Fatalf("mute mid-stream: %d muted=%v", w.Code, vol.muted)
	}
	stop(done)
	if vol.muted {
		t.Fatal("speakers still muted after the stream ended")
	}
	// already muted by the user: left muted afterwards
	vol.muted = true
	_, done = listen(true)
	stop(done)
	if !vol.muted {
		t.Fatal("unmuted speakers Orbithread didn't mute")
	}
	// no mute asked: untouched
	vol.muted = false
	_, done = listen(false)
	if vol.muted {
		t.Fatal("muted without being asked")
	}
	stop(done)
	if w := e.phone("POST", "/api/phone/link/listen/mute", `{"on":true}`); w.Code != http.StatusConflict {
		t.Fatalf("mute while not listening: %d", w.Code)
	}
}
