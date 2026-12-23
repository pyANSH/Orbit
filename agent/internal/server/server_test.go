// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/tailscale"
)

// testKey is the token of the paired test PC at tsPeer (every permission allowed). Loopback requests made with
// it carry the dashboard session cookie instead.
const testKey = "test-token-of-the-paired-peer-pc-0123456789"

// testLogin owns every tailnet address in tests unless env.ids says otherwise.
const testLogin = "me@example.com"

type fakeExec struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeExec) Do(a string, d int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("%s/%d", a, d))
	return f.err
}

func (f *fakeExec) Run(p string, args []string) error {
	return f.Do("run:"+p+" "+strings.Join(args, " "), 0)
}

func (f *fakeExec) got() []string { f.mu.Lock(); defer f.mu.Unlock(); return slices.Clone(f.calls) }

// clock collects scheduled callbacks so tests decide when "later" happens.
type clock struct {
	mu         sync.Mutex
	waits      []time.Duration
	fns        []func()
	stopped    []bool
	onSchedule func()
}

func (c *clock) After(d time.Duration, f func()) func() bool {
	if c.onSchedule != nil {
		c.onSchedule()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i := len(c.fns)
	c.waits, c.fns, c.stopped = append(c.waits, d), append(c.fns, f), append(c.stopped, false)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := c.stopped[i]
		c.stopped[i] = true
		return !was
	}
}

func (c *clock) fire() {
	c.mu.Lock()
	var run []func()
	for i, f := range c.fns {
		if !c.stopped[i] {
			c.stopped[i] = true
			run = append(run, f)
		}
	}
	c.mu.Unlock()
	for _, f := range run {
		f()
	}
}

type env struct {
	desk     *fakeDesktop
	srv      *Server
	cfg      *config.Store
	reg      *registry.Registry
	exec     *fakeExec
	clock    *clock
	sleeps   int
	woken    []string
	cookie   string
	idMu     sync.Mutex
	ids      map[string]*auth.Identity // WhoIs answers by IP; default: node-<ip>, owned by testLogin
	whoisN   int
	sameUser bool
	phones   map[string][2]string // phone id → tailnet IP, token (env.phone)
}

// testNode is the WhoIs StableID the fake gives ip.
func testNode(ip string) string { return "node-" + ip }

// allAllow is every permission allowed.
func allAllow() map[string]auth.Decision {
	m := map[string]auth.Decision{}
	for _, p := range auth.AllPerms {
		m[p] = auth.Allow
	}
	return m
}

func newEnv(t *testing.T, mod func(*Options, *registry.Options)) *env {
	t.Helper()
	e := &env{exec: &fakeExec{}, clock: &clock{}, desk: &fakeDesktop{}, sameUser: true, ids: map[string]*auth.Identity{}}
	// Platforms with a consent dialog (Windows, macOS, Linux) install it in init; tests never show one: "ask" = no.
	oldConsent := auth.Consent
	auth.Consent = func(string, string, string) (bool, bool) { return false, false }
	t.Cleanup(func() { auth.Consent = oldConsent })
	e.cfg = config.Memory(config.Config{ID: "self1", Name: "Desk", Notify: true, Labs: config.Labs{Screen: true},
		Commands: []config.Command{{ID: "steam", Label: "Open Steam", Run: "steam.exe", Args: []string{"-silent"}}},
		Manual: []config.Manual{{ID: "m:1", Name: "Old PC", Host: "192.168.1.50", MAC: "AA:BB:CC:DD:EE:FF", Broadcast: "192.168.1.255"},
			{ID: "m:2", Name: "Printer", Host: "192.168.1.9"}},
		Devices: []config.Device{{ID: "peer1", Name: "Peer PC", Kind: "pc", NodeID: testNode("100.64.1.2"),
			TokenHash: auth.HashToken(testKey), Perms: allAllow(), Host: "100.64.1.2"}}})
	ropt := registry.Options{Config: e.cfg, Port: 47800, Version: "1.2.3",
		Tailscale:   func(context.Context) (*tailscale.Status, error) { return nil, tailscale.ErrNotFound },
		Accessories: func(context.Context) []model.Accessory { return nil },
		Probe:       func(context.Context, string) bool { return false },
		Network:     func() model.Network { return model.Network{} }, // never the test machine's own Tailscale
		Actions:     func() []string { return SupportedActions(e.cfg.Get(), false, false) }}
	opt := Options{Config: e.cfg, Version: "1.2.3", Port: 47800, Exec: e.exec, After: e.clock.After, Desktop: e.desk,
		FilesDir: t.TempDir(), DownloadsDir: t.TempDir(), PowerSaver: &fakeSaver{},
		BTRadio: func() platform.BTRadio { return platform.BTRadio{Present: true, On: true, Addr: "AA:BB:CC:DD:EE:00"} },
		Sleep:   func(time.Duration) { e.sleeps++ },
		BLERSSI: func(context.Context, time.Duration) (map[string][]int, error) { return nil, platform.ErrUnsupported },
		WOL: func(mac, b string) ([]string, error) {
			e.woken = append(e.woken, mac+"@"+b)
			return []string{"255.255.255.255"}, nil
		},
		WhoIs: func(_ context.Context, ip netip.Addr) (*auth.Identity, error) {
			e.idMu.Lock()
			defer e.idMu.Unlock()
			e.whoisN++
			if id, ok := e.ids[ip.String()]; ok {
				if id == nil {
					return nil, errors.New("no such node")
				}
				return id, nil
			}
			return &auth.Identity{NodeID: testNode(ip.String()), Name: "n" + ip.String(), Login: testLogin, UserID: 1}, nil
		},
		Owner:    func(context.Context) (auth.Owner, error) { return auth.Owner{Login: testLogin, UserID: 1}, nil },
		SameUser: func(_, _ netip.AddrPort) (bool, error) { return e.sameUser, nil },
	}
	if mod != nil {
		mod(&opt, &ropt)
	}
	e.reg = registry.New(ropt)
	opt.Registry = e.reg
	e.srv = New(opt)
	// a call's pause/resume runs in the background: it ends with its test, never later against the next test's mediaNow
	t.Cleanup(func() { waitFor(t, "call media", e.srv.calls.media.idle) })
	// a delete's background prune of .trash ends before the notes folder is removed
	t.Cleanup(func() {
		e.srv.vlt.mu.Lock()
		v := e.srv.vlt.v
		e.srv.vlt.mu.Unlock()
		if v != nil {
			v.WaitPrune()
		}
	})
	return e
}

// setID makes the fake WhoIs answer id for ip (nil = whois fails) and drops the cached answer.
func (e *env) setID(ip string, id *auth.Identity) {
	e.idMu.Lock()
	e.ids[ip] = id
	e.idMu.Unlock()
	e.srv.gate.Forget(netip.MustParseAddr(ip))
}

// pair adds a paired device directly (every permission allowed) and returns its token.
func (e *env) pair(t *testing.T, id, kind, ip string) string {
	t.Helper()
	tok := "tok-" + id + "-0123456789abcdefghijklmnopqrstuv"
	_, err := e.cfg.Update(func(c *config.Config) error {
		c.Devices = append(c.Devices, config.Device{ID: id, Name: "Dev " + id, Kind: kind, NodeID: testNode(ip),
			TokenHash: auth.HashToken(tok), Perms: allAllow(), Host: ip})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// pairAgent records a mutual pairing with an agent at ip: out is the token this PC sends it.
func (e *env) pairAgent(t *testing.T, id, ip string, port int, out string) {
	t.Helper()
	enc, err := e.srv.protect(out)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.cfg.Update(func(c *config.Config) error {
		c.Devices = append(c.Devices, config.Device{ID: id, Name: "Agent " + id, Kind: "pc", NodeID: testNode(ip),
			TokenHash: auth.HashToken("in-" + out), OutToken: enc, Perms: allAllow(), Host: ip, Port: port})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// setPerm changes one permission of a paired device.
func (e *env) setPerm(id, perm string, d auth.Decision) { e.srv.setPerm(id, perm, d) }

// session opens a dashboard session (launch token → cookie) once per env.
func (e *env) session() string {
	if e.cookie != "" {
		return e.cookie
	}
	u := e.srv.LaunchURL()
	_, tok, _ := strings.Cut(u, "#launch=")
	r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/app/session", strings.NewReader(`{"launch":"`+tok+`"}`))
	r.RemoteAddr = local
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			e.cookie = c.Value
		}
	}
	if w.Code != 200 || e.cookie == "" {
		panic(fmt.Sprintf("session: %d %s", w.Code, w.Body))
	}
	return e.cookie
}

// req sends a request through the full handler. key: a device token, or — from loopback — "use the session".
func (e *env) req(method, target, remote, key, body string) *httptest.ResponseRecorder {
	if !strings.HasPrefix(target, "http") {
		target = "http://127.0.0.1:47800" + target
	}
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr = remote
	if key != "" {
		if ap, err := netip.ParseAddrPort(remote); err == nil && ap.Addr().IsLoopback() {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: e.session()})
		} else {
			r.Header.Set("Authorization", "Bearer "+key)
		}
	}
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	return w
}

const local, tsPeer = "127.0.0.1:50000", "100.64.1.2:50000"

func errorOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct{ Error string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("non-JSON error body %q", w.Body.String())
	}
	return body.Error
}

func TestIsTailscale(t *testing.T) {
	cases := map[string]bool{"100.64.0.1": true, "100.127.255.254": true, "100.128.0.1": false, "100.63.255.255": false,
		"192.168.1.5": false, "10.1.2.3": false, "127.0.0.1": false, "::ffff:100.64.1.2": true, "fd7a:115c:a1e0::5": true,
		"fd7a:115c:a1e1::5": false, "fe80::1%eth0": false}
	for ip, want := range cases {
		if got := IsTailscale(netip.MustParseAddr(ip)); got != want {
			t.Errorf("IsTailscale(%s) = %v", ip, got)
		}
	}
}

func TestSourceFilter(t *testing.T) {
	e := newEnv(t, nil)
	for _, remote := range []string{"100.128.0.1:1", "192.168.1.5:1", "10.0.0.2:1", "8.8.8.8:1", "[fe80::1]:1"} {
		if w := e.req("GET", "/health", remote, "", ""); w.Code != 403 || errorOf(t, w) != "forbidden" {
			t.Fatalf("%s: %d %s", remote, w.Code, w.Body)
		}
	}
	if w := e.req("GET", "/health", "[::ffff:100.64.1.2]:1", "", ""); w.Code != 200 || w.Body.String() != "ok" {
		t.Fatalf("mapped tailnet addr: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/health", "[::1]:1", "", ""); w.Code != 200 {
		t.Fatalf("::1: %d", w.Code)
	}
	r := httptest.NewRequest("GET", "/health", nil)
	r.RemoteAddr = "8.8.8.8:1"
	r.Header.Set("X-Forwarded-For", "127.0.0.1")
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("X-Forwarded-For must not be trusted")
	}
}

// TestWhoIsGate: every non-loopback request — even ping and / — needs a node of the same login, untagged unless
// trusted, not shared in (PROTOCOL 19.1).
func TestWhoIsGate(t *testing.T) {
	e := newEnv(t, nil)
	const ip = "100.64.7.7"
	cases := []struct {
		name string
		id   *auth.Identity
		ok   bool
	}{
		{"same login", &auth.Identity{NodeID: "n1", Login: testLogin, UserID: 1}, true},
		{"login case", &auth.Identity{NodeID: "n1", Login: "ME@example.com", UserID: 1}, true},
		{"other login", &auth.Identity{NodeID: "n1", Login: "eve@example.com", UserID: 2}, false},
		{"same login, other user id", &auth.Identity{NodeID: "n1", Login: testLogin, UserID: 9}, false},
		{"tagged", &auth.Identity{NodeID: "n1", Tags: []string{"tag:server"}}, false},
		{"shared in", &auth.Identity{NodeID: "n1", Login: testLogin, UserID: 1, Shared: true}, false},
		{"whois fails", nil, false},
	}
	for _, c := range cases {
		e.setID(ip, c.id)
		for _, path := range []string{"/api/ping", "/health", "/", "/api/pair"} {
			method := "GET"
			if path == "/api/pair" {
				method = "POST"
			}
			if w := e.req(method, path, ip+":1", "", "{}"); (w.Code != 403 || errorOf(t, w) != "forbidden") == !c.ok {
				t.Errorf("%s %s: %d %s", c.name, path, w.Code, w.Body)
			}
		}
	}
	// trusted tags let tagged nodes in (they still need a token for the API)
	e.cfg.Update(func(c *config.Config) error { c.TrustTags = []string{"tag:server"}; return nil })
	e.setID(ip, &auth.Identity{NodeID: "n1", Tags: []string{"tag:server"}})
	if w := e.req("GET", "/api/ping", ip+":1", "", ""); w.Code != 200 {
		t.Errorf("trusted tag: %d", w.Code)
	}
	e.setID(ip, &auth.Identity{NodeID: "n1", Tags: []string{"tag:server", "tag:other"}})
	if w := e.req("GET", "/api/ping", ip+":1", "", ""); w.Code != 403 {
		t.Errorf("partly trusted tags: %d", w.Code)
	}
	// answers are cached per IP
	e.setID(ip, &auth.Identity{NodeID: "n1", Login: testLogin, UserID: 1})
	n := e.whoisN
	for range 5 {
		e.req("GET", "/api/ping", ip+":1", "", "")
	}
	if e.whoisN != n+1 {
		t.Errorf("whois ran %d times for 5 requests", e.whoisN-n)
	}
	// demo mode serves loopback only
	d := newEnv(t, func(o *Options, _ *registry.Options) { o.Demo = true })
	if w := d.req("GET", "/api/ping", tsPeer, "", ""); w.Code != 403 {
		t.Errorf("demo from tailnet: %d", w.Code)
	}
}

// TestLocalAddr: a connection that arrived on an address the agent doesn't listen on is refused.
func TestLocalAddr(t *testing.T) {
	e := newEnv(t, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	e.srv.lns = &listenerSet{lns: map[netip.Addr]net.Listener{netip.MustParseAddr("100.64.0.9"): ln}}
	try := func(localAddr string) int {
		r := httptest.NewRequest("GET", "http://127.0.0.1:47800/health", nil)
		r.RemoteAddr = tsPeer
		la, _ := net.ResolveTCPAddr("tcp", localAddr)
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, la))
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		return w.Code
	}
	if c := try("100.64.0.9:47800"); c != 200 {
		t.Errorf("bound tailscale address: %d", c)
	}
	if c := try("192.168.1.20:47800"); c != 403 {
		t.Errorf("LAN address: %d", c)
	}
	if c := try("100.64.0.10:47800"); c != 403 {
		t.Errorf("unbound tailscale address: %d", c)
	}
}

func TestAuth(t *testing.T) {
	e := newEnv(t, nil)
	for _, k := range []string{"", "WRONG-KEY", testKey + "x"} {
		if w := e.req("GET", "/api/status", tsPeer, k, ""); w.Code != 401 || errorOf(t, w) != "unauthorized" {
			t.Errorf("token %q: %d", k, w.Code)
		}
	}
	if e.sleeps != 3 {
		t.Errorf("failure delay applied %d times, want 3", e.sleeps)
	}
	if w := e.req("GET", "/api/status", tsPeer, testKey, ""); w.Code != 200 {
		t.Errorf("token rejected: %d", w.Code)
	}
	if w := e.req("GET", "/api/ping", tsPeer, "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"app":"orbit"`) {
		t.Errorf("ping must be open: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/nope", tsPeer, "", ""); w.Code != 401 {
		t.Errorf("unknown api route without token: %d", w.Code)
	}
	if w := e.req("GET", "/api/nope", tsPeer, testKey, ""); w.Code != 404 || errorOf(t, w) != "not found" {
		t.Errorf("unknown api route: %d", w.Code)
	}
	// the right token from another node: records are pinned to their node
	if w := e.req("GET", "/api/status", "100.64.1.3:1", testKey, ""); w.Code != 401 {
		t.Errorf("token from another node: %d", w.Code)
	}
	// the same IP now belongs to another node
	e.setID("100.64.1.2", &auth.Identity{NodeID: "someone-else", Login: testLogin, UserID: 1})
	if w := e.req("GET", "/api/status", tsPeer, testKey, ""); w.Code != 401 {
		t.Errorf("token after the node changed: %d", w.Code)
	}
	e.setID("100.64.1.2", nil)
	if w := e.req("GET", "/api/status", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("whois failing: %d", w.Code)
	}
	// a device token means nothing on loopback (only the session does)
	r := httptest.NewRequest("GET", "http://127.0.0.1:47800/api/status", nil)
	r.RemoteAddr = local
	r.Header.Set("Authorization", "Bearer "+testKey)
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Errorf("token over loopback: %d", w.Code)
	}
}

// TestAuthRateLimit: 10 failed token checks per IP and minute, then 429 and one toast.
func TestAuthRateLimit(t *testing.T) {
	now := t0()
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = func() time.Time { return now } })
	for i := range 10 {
		if w := e.req("GET", "/api/status", tsPeer, "bad", ""); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	if w := e.req("GET", "/api/status", tsPeer, testKey, ""); w.Code != 429 {
		t.Fatalf("after 10 failures even the right token waits: %d", w.Code)
	}
	if n := e.desk.titles(); len(n) != 1 || !strings.Contains(n[0], "blocked") {
		t.Fatalf("toasts %q", n)
	}
	if w := e.req("GET", "/api/status", "100.64.1.3:1", "bad", ""); w.Code != 401 {
		t.Fatalf("other IPs are counted apart: %d", w.Code)
	}
	now = now.Add(61 * time.Second)
	if w := e.req("GET", "/api/status", tsPeer, testKey, ""); w.Code != 200 {
		t.Fatalf("a minute later: %d", w.Code)
	}
}

func TestLocalOnly(t *testing.T) {
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.OnShow = func() {} })
	routes := [][2]string{{"GET", "/api/config"}, {"PUT", "/api/config"}, {"PATCH", "/api/devices/self1"},
		{"POST", "/api/devices/manual"}, {"DELETE", "/api/devices/manual/m:1"}, {"POST", "/api/pair/code"},
		{"DELETE", "/api/pair/code"}, {"GET", "/api/pair/agents"}, {"POST", "/api/pair/agent"}, {"GET", "/api/paired"},
		{"PATCH", "/api/paired/peer1"}, {"DELETE", "/api/paired/peer1"}, {"PUT", "/api/scenes"},
		{"PUT", "/api/audio/default"}, {"POST", "/api/clipboard"}, {"POST", "/api/app/open"},
		{"GET", "/api/bluetooth"}, {"DELETE", "/api/notifications"}, {"GET", "/api/screen/shares"},
		{"DELETE", "/api/screen/shares"}}
	for _, rt := range routes {
		if w := e.req(rt[0], rt[1], tsPeer, testKey, "{}"); w.Code != 403 {
			t.Errorf("%s %s from a paired device: %d", rt[0], rt[1], w.Code)
		}
		if w := e.req(rt[0], rt[1], local, "", "{}"); w.Code != 401 {
			t.Errorf("%s %s without a session: %d (auth must run first)", rt[0], rt[1], w.Code)
		}
	}
	w := e.req("GET", "/api/config", local, testKey, "")
	var c config.Config
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || c.ID != "self1" {
		t.Fatalf("local config: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), auth.HashToken(testKey)) || len(c.Devices) != 1 || c.Devices[0].TokenHash != "" {
		t.Fatalf("config leaks token hashes: %s", w.Body)
	}
	// the old HTTP show/quit and v1 pairing are gone (named pipe, PROTOCOL 19)
	for _, p := range []string{"/api/app/show", "/api/app/quit"} {
		if w := e.req("POST", p, local, testKey, ""); w.Code == 200 {
			t.Errorf("%s still answers: %d", p, w.Code)
		}
	}
	if w := e.req("GET", "/api/pair", local, testKey, ""); w.Code == 200 {
		t.Errorf("GET /api/pair still answers")
	}
}

// TestSession: launch token → HttpOnly SameSite=Strict cookie; single use, 60 s, same Windows user, dashboard
// host and origin only (PROTOCOL 19.4).
func TestSession(t *testing.T) {
	now := t0()
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = func() time.Time { return now } })
	post := func(target, remote, origin, launch string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", target, strings.NewReader(`{"launch":"`+launch+`"}`))
		r.RemoteAddr = remote
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		return w
	}
	get := func(target, remote, origin string, ck *http.Cookie) int {
		r := httptest.NewRequest("GET", target, nil)
		r.RemoteAddr = remote
		r.AddCookie(ck)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		return w.Code
	}
	launch := func() string { _, tok, _ := strings.Cut(e.srv.LaunchURL(), "#launch="); return tok }
	const dash, paired = "http://127.0.0.1:47800/api/app/session", "http://127.0.0.1:47800/api/paired"

	tok := launch()
	w := post(dash, local, "http://127.0.0.1:47800", tok)
	if w.Code != 200 {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	var ck *http.Cookie
	for _, c := range w.Result().Cookies() {
		ck = c
	}
	if ck == nil || ck.Name != sessionCookie || !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/" {
		t.Fatalf("cookie %+v", ck)
	}
	if w := post(dash, local, "", tok); w.Code != 401 {
		t.Errorf("launch token reused: %d", w.Code)
	}
	if c := get(paired, local, "", ck); c != 200 {
		t.Fatalf("with the cookie: %d", c)
	}
	if c := get("http://evil.example:47800/api/paired", local, "", ck); c == 200 {
		t.Errorf("cookie accepted for another host")
	}
	if c := get(paired, local, "http://evil.example", ck); c == 200 {
		t.Errorf("cookie accepted from another origin")
	}
	if c := get(paired, tsPeer, "", ck); c == 200 {
		t.Errorf("cookie accepted from the tailnet")
	}
	tok = launch()
	now = now.Add(61 * time.Second)
	if w := post(dash, local, "", tok); w.Code != 401 {
		t.Errorf("expired launch token: %d", w.Code)
	}
	e.sameUser = false
	if w := post(dash, local, "", launch()); w.Code != 403 {
		t.Errorf("another Windows user: %d", w.Code)
	}
	e.sameUser = true
	if w := post(dash, local, "http://evil.example", launch()); w.Code != 403 {
		t.Errorf("cross-origin: %d", w.Code)
	}
	if w := post("http://evil.example:47800/api/app/session", local, "", launch()); w.Code != 403 {
		t.Errorf("DNS rebinding: %d", w.Code)
	}
	if w := post(dash, tsPeer, "", launch()); w.Code == 200 {
		t.Errorf("from the tailnet: %d", w.Code)
	}
	now = now.Add(13 * time.Hour)
	if c := get(paired, local, "", ck); c != 401 {
		t.Errorf("expired session: %d", c)
	}
}

// The pop-out window (window.go appPopout) shares the Orbit window's cookie jar: its launch token opens an unlocked
// session (the caller's is), so the app lock asks neither there nor, after its cookie replaced the Orbit window's,
// back in the Orbit window. A launch from the tray still comes up locked.
func TestPopoutLaunchKeepsUnlock(t *testing.T) {
	var opened []string
	oldOpen := openPopout
	openPopout = func(u string) bool { opened = append(opened, u); return true }
	t.Cleanup(func() { openPopout = oldOpen })
	e := newEnv(t, nil)
	e.cfg.Update(func(c *config.Config) error { c.Lock = config.Lock{Mode: config.LockPIN, PinHash: "x"}; return nil })
	exchange := func(u string) (bool, string) {
		_, tok, _ := strings.Cut(u, "#launch=")
		tok, _, _ = strings.Cut(tok, "&")
		r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/app/session", strings.NewReader(`{"launch":"`+tok+`"}`))
		r.RemoteAddr = local
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		var out struct{ Locked bool }
		json.Unmarshal(w.Body.Bytes(), &out)
		ck := ""
		for _, c := range w.Result().Cookies() {
			ck = c.Value
		}
		if w.Code != 200 || ck == "" {
			t.Fatalf("session: %d %s", w.Code, w.Body)
		}
		return out.Locked, ck
	}
	get := func(ck string) int {
		r := httptest.NewRequest("GET", "http://127.0.0.1:47800/api/paired", nil)
		r.RemoteAddr = local
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: ck})
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		return w.Code
	}

	locked, ck := exchange(e.srv.LaunchURL()) // the Orbit window, from the tray: the PIN first
	if !locked || get(ck) != 423 {
		t.Fatalf("tray launch with the lock on: locked %v", locked)
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/app/unlock", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: ck})
	e.srv.SessionUnlock(r)
	e.cookie = ck
	if w := e.req("POST", "/api/app/popout", local, "session", `{"kind":"screen","device":"lap1"}`); w.Code != 200 || len(opened) != 1 {
		t.Fatalf("popout: %d %s", w.Code, w.Body)
	}
	locked, ck2 := exchange(opened[0])
	if locked || get(ck2) != 200 {
		t.Fatalf("pop-out launch: locked %v", locked)
	}
	if get(ck) != 200 {
		t.Fatal("the Orbithread window's own session locked")
	}
}

func TestBootInjection(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "darwin" // the dashboard words itself for the host OS
	e := newEnv(t, nil)
	want := base64.StdEncoding.EncodeToString([]byte(`{"id":"self1","port":47800,"version":"1.2.3","os":"darwin"}`))
	cases := []struct {
		target, remote string
		code           int
		inject         bool
	}{
		{"http://127.0.0.1:47800/", local, 200, true},
		{"http://localhost:47800/", "[::1]:1", 200, true},
		{"http://evil.example:47800/", local, 200, false}, // DNS rebinding
		{"http://127.0.0.1:47801/", local, 200, false},
		{"http://127.0.0.1:47800/", tsPeer, 403, false}, // no dashboard for other devices (PROTOCOL 19.4)
	}
	for _, c := range cases {
		w := e.req("GET", c.target, c.remote, "", "")
		body := w.Body.String()
		if w.Code != c.code || strings.Contains(body, "__ORBIT_BOOT__") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s from %s: %d %q %v", c.target, c.remote, w.Code, body, w.Header())
		}
		if strings.Contains(body, want) != c.inject {
			t.Errorf("%s from %s: injected=%v, want %v", c.target, c.remote, !c.inject, c.inject)
		}
	}
	// the raw file must never be served with the placeholder (FileServer redirects it to /)
	if w := e.req("GET", "/index.html", local, "", ""); w.Code != http.StatusMovedPermanently || strings.Contains(w.Body.String(), "__ORBIT_BOOT__") {
		t.Errorf("/index.html: %d %q", w.Code, w.Body)
	}
	if w := e.req("GET", "/app.js", tsPeer, "", ""); w.Code != 403 {
		t.Errorf("static files from the tailnet: %d", w.Code)
	}
}

// Setup finished in one window or browser is remembered by the PC: every later page load (any window, any browser
// profile) gets "onboarded" in its boot JSON and skips the first-run pages.
func TestOnboardedRememberedByThePC(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "darwin"
	e := newEnv(t, nil)
	boot := func(onboarded bool) string {
		j := `{"id":"self1","port":47800,"version":"1.2.3","os":"darwin"}`
		if onboarded {
			j = `{"id":"self1","port":47800,"version":"1.2.3","os":"darwin","onboarded":true}`
		}
		return base64.StdEncoding.EncodeToString([]byte(j))
	}
	if w := e.req("GET", "/", local, "", ""); !strings.Contains(w.Body.String(), boot(false)) {
		t.Fatalf("fresh PC: %s", w.Body)
	}
	if w := e.req("PUT", "/api/config", local, testKey, `{"onboarded":true}`); w.Code != 200 || !e.cfg.Get().Onboarded {
		t.Fatalf("PUT onboarded: %d %s", w.Code, w.Body)
	}
	if w := e.req("PUT", "/api/config", local, testKey, `{"name":"Desk"}`); w.Code != 200 || !e.cfg.Get().Onboarded {
		t.Fatal("another setting cleared onboarded")
	}
	if w := e.req("GET", "/", local, "", ""); !strings.Contains(w.Body.String(), boot(true)) {
		t.Fatalf("after setup: %s", w.Body)
	}
	if w := e.req("PUT", "/api/config", tsPeer, testKey, `{"onboarded":false}`); w.Code == 200 || !e.cfg.Get().Onboarded {
		t.Fatalf("a paired device changed onboarded: %d", w.Code)
	}
}

func TestActionValidation(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	e := newEnv(t, nil)
	post := func(body string) *httptest.ResponseRecorder {
		return e.req("POST", "/api/action", tsPeer, testKey, body)
	}

	for body, code := range map[string]int{
		`{"action":"fly"}`:                      400,
		`{"action":"wake"}`:                     400,
		`{"action":"custom:nope"}`:              400,
		`{"action":"custom:"}`:                  400,
		`{"action":"shutdown","delaySec":-1}`:   400,
		`{"action":"shutdown","delaySec":3601}`: 400,
		`{"action":"hibernate"}`:                501, // stub platform: hibernation unavailable
		`not json`:                              400,
	} {
		if w := post(body); w.Code != code {
			t.Errorf("%s → %d %s, want %d", body, w.Code, w.Body, code)
		}
	}
	if calls := e.exec.got(); len(calls) != 0 {
		t.Fatalf("rejected actions executed: %v", calls)
	}

	w := post(`{"action":"custom:steam"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Started Open Steam on Desk") {
		t.Fatalf("custom: %d %s", w.Code, w.Body)
	}
	if got := e.exec.got(); !slices.Equal(got, []string{"run:steam.exe -silent/0"}) {
		t.Fatalf("custom ran %v", got)
	}

	e.exec.err = platform.ErrUnsupported
	if w := post(`{"action":"mute"}`); w.Code != 501 {
		t.Errorf("ErrUnsupported → %d", w.Code)
	}
	e.exec.err = errors.New("boom")
	if w := post(`{"action":"volume_up"}`); w.Code != 500 || errorOf(t, w) != "boom" {
		t.Errorf("failure → %d %s", w.Code, w.Body)
	}

	goos = "freebsd"
	if w := post(`{"action":"sleep"}`); w.Code != 501 {
		t.Errorf("unsupported-OS sleep → %d", w.Code)
	}
}

func TestRespondThenAct(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	e := newEnv(t, nil)

	r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/action", strings.NewReader(`{"action":"sleep"}`))
	r.RemoteAddr = tsPeer
	r.Header.Set("Authorization", "Bearer "+testKey)
	w := httptest.NewRecorder()
	e.clock.onSchedule = func() {
		if w.Code != 200 || !strings.Contains(w.Body.String(), "Desk is going to sleep") {
			t.Errorf("scheduled before the response was written: %d %q", w.Code, w.Body)
		}
	}
	e.srv.Handler().ServeHTTP(w, r)
	if len(e.exec.got()) != 0 {
		t.Fatal("acted before the delay")
	}
	if len(e.clock.waits) != 1 || e.clock.waits[0] != 300*time.Millisecond {
		t.Fatalf("waits %v", e.clock.waits)
	}
	e.clock.fire()
	if got := e.exec.got(); !slices.Equal(got, []string{"sleep/0"}) {
		t.Fatalf("after delay: %v", got)
	}
	e.clock.onSchedule = nil

	// shutdown.exe gets delaySec for shutdown/restart (300 ms later)
	w = e.req("POST", "/api/action", tsPeer, testKey, `{"action":"shutdown","delaySec":120}`)
	if !strings.Contains(w.Body.String(), "Desk will shut down in 2 min") {
		t.Errorf("message %s", w.Body)
	}
	e.clock.fire()
	if w := e.req("POST", "/api/action", tsPeer, testKey, `{"action":"cancel"}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), "Cancelled shutdown on Desk") {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	// cancel inside the 300 ms window stops a pending lock; shutdown /a failing then doesn't matter
	e.req("POST", "/api/action", tsPeer, testKey, `{"action":"lock"}`)
	e.exec.err = errors.New("no shutdown in progress")
	if w := e.req("POST", "/api/action", tsPeer, testKey, `{"action":"cancel"}`); w.Code != 200 {
		t.Fatalf("cancel with pending: %d %s", w.Code, w.Body)
	}
	e.clock.fire()
	if got := e.exec.got(); !slices.Equal(got, []string{"sleep/0", "shutdown/120", "cancel/0", "cancel/0"}) {
		t.Fatalf("calls %v", got)
	}
	if w := e.req("POST", "/api/action", tsPeer, testKey, `{"action":"cancel"}`); w.Code != 500 {
		t.Fatalf("cancel with nothing pending and an error: %d", w.Code)
	}
}

func TestDryRunAndDemo(t *testing.T) {
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.DryRun = true })
	w := e.req("POST", "/api/action", tsPeer, testKey, `{"action":"shutdown"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"message":"dry-run: shutdown"`) || len(e.clock.fns) != 0 {
		t.Fatalf("dry-run: %d %s", w.Code, w.Body)
	}

	d := newEnv(t, func(o *Options, r *registry.Options) {
		o.Demo, r.Demo = true, true
		r.Config = config.Memory(registry.DemoConfig())
		o.Config = r.Config
		r.Actions = func() []string { return SupportedActions(r.Config.Get(), true, false) }
	})
	w = d.req("POST", "/api/devices/5e6f7a8b9c0d1e2f/action", local, "session", `{"action":"sleep"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Laptop is going to sleep") {
		t.Fatalf("demo forward: %d %s", w.Code, w.Body)
	}
	w = d.req("POST", "/api/devices/m:0a1b2c3d/action", local, "session", `{"action":"wake"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Wake signal sent to Old PC") || len(d.woken) != 0 {
		t.Fatalf("demo wake: %d %s", w.Code, w.Body)
	}
	w = d.req("POST", "/api/pair/code", local, "session", "")
	var p struct{ URI, QR, Code string }
	json.Unmarshal(w.Body.Bytes(), &p)
	if w.Code != 200 || p.URI != "orbit://pair?v=3&id=a1b2c3d4e5f60718&name=Desk%20PC&host=100.64.100.16&port=47800&code="+p.Code ||
		len(p.Code) != 8 || !strings.HasPrefix(p.QR, "data:image/png;base64,iVBOR") {
		t.Fatalf("pair code: %d %s / %.40s", w.Code, p.URI, p.QR)
	}
}

// fakeRemote is another agent: it records the Authorization header of every request.
func fakeRemote(t *testing.T, h func(w http.ResponseWriter, r *http.Request)) (port int, auths func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	_, ps, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ = strconv.Atoi(ps)
	return port, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(got) }
}

func onTailnet(port int) func(*Options, *registry.Options) {
	return func(_ *Options, r *registry.Options) {
		r.AgentPort = port
		r.Tailscale = func(context.Context) (*tailscale.Status, error) {
			return &tailscale.Status{SelfLogin: testLogin, Self: tailscale.Node{UserID: 1, IPs: []string{"100.64.0.1"}},
				Peers: []tailscale.Node{{ID: "lap", HostName: "laptop", IPs: []string{"127.0.0.1"}, IPv4: "127.0.0.1",
					Online: true, UserID: 1}}}, nil
		}
	}
}

func TestDeviceActionRouting(t *testing.T) {
	const out = "out-token-for-lap1-0123456789abcdefghijkl"
	var gotBody string
	port, auths := fakeRemote(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ping":
			json.NewEncoder(w).Encode(model.Ping{App: "orbit", ID: "lap1", Name: "Laptop"})
		case "/api/status":
			json.NewEncoder(w).Encode(model.Status{ID: "lap1", Name: "Laptop", Actions: []string{"sleep", "lock"}})
		case "/api/action":
			var req model.ActionRequest
			json.NewDecoder(r.Body).Decode(&req)
			gotBody = req.Action
			if req.Action == "lock" {
				w.WriteHeader(401)
				w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			w.WriteHeader(501)
			w.Write([]byte(`{"error":"not supported on this machine"}`))
		}
	})
	e := newEnv(t, onTailnet(port))
	e.pairAgent(t, "lap1", "127.0.0.1", port, out)
	e.reg.RefreshNow(context.Background())
	if d, ok := e.reg.Device("lap1"); !ok || !d.Online {
		t.Fatalf("agent not discovered: %+v", d)
	}

	w := e.req("POST", "/api/devices/lap1/action", local, "session", `{"action":"sleep"}`)
	if w.Code != 501 || errorOf(t, w) != "not supported on this machine" || gotBody != "sleep" {
		t.Fatalf("forward: %d %s", w.Code, w.Body)
	}
	for _, a := range auths() {
		if !strings.HasSuffix(a, " Bearer "+out) && !strings.HasPrefix(a, "/api/ping ") {
			t.Errorf("request without the agent's token: %q", a)
		}
	}
	if w := e.req("POST", "/api/devices/lap1/action", local, "session", `{"action":"lock"}`); w.Code != 502 ||
		!strings.Contains(errorOf(t, w), "pair them again") {
		t.Fatalf("remote 401: %d %s", w.Code, w.Body)
	}
	// relaying to another agent needs perm relay
	e.setPerm("peer1", auth.PermRelay, auth.Deny)
	if w := e.req("POST", "/api/devices/lap1/action", tsPeer, testKey, `{"action":"sleep"}`); w.Code != 403 {
		t.Fatalf("relay denied: %d", w.Code)
	}
	// the agent's address moved to another node: no token goes out
	e.setID("127.0.0.1", &auth.Identity{NodeID: "intruder", Login: testLogin, UserID: 1})
	n := len(auths())
	if w := e.req("POST", "/api/devices/lap1/action", local, "session", `{"action":"sleep"}`); w.Code != 502 ||
		!strings.Contains(errorOf(t, w), "Pair this PC") || len(auths()) != n {
		t.Fatalf("forward to a changed node: %d %s %v", w.Code, w.Body, auths()[n:])
	}

	w = e.req("POST", "/api/devices/m:1/action", tsPeer, testKey, `{"action":"wake"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"message":"Wake signal sent"`) ||
		!slices.Equal(e.woken, []string{"AA:BB:CC:DD:EE:FF@192.168.1.255"}) {
		t.Fatalf("wake manual: %d %s %v", w.Code, w.Body, e.woken)
	}
	if w := e.req("POST", "/api/devices/m:2/action", tsPeer, testKey, `{"action":"wake"}`); w.Code != 400 {
		t.Fatalf("wake without MAC: %d", w.Code)
	}
	if w := e.req("POST", "/api/devices/nope/action", tsPeer, testKey, `{"action":"sleep"}`); w.Code != 404 {
		t.Fatalf("unknown device: %d", w.Code)
	}
	if w := e.req("POST", "/api/devices/self1/action", tsPeer, testKey, `{"action":"sleep"}`); w.Code != 501 {
		t.Fatalf("self on an OS without built-ins: %d", w.Code) // same path as /api/action
	}
}

// TestUnpairedAgent: a discovered agent without a pairing is pinged (WhoIs passed) but never polled or sent a token.
func TestUnpairedAgent(t *testing.T) {
	port, auths := fakeRemote(t, func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(model.Ping{App: "orbit", ID: "lap1", Name: "Laptop", Kind: "laptop"})
	})
	e := newEnv(t, onTailnet(port))
	e.reg.RefreshNow(context.Background())
	for _, a := range auths() {
		if a != "/api/ping " {
			t.Fatalf("unpaired agent got %q", a)
		}
	}
	w := e.req("GET", "/api/pair/agents", local, "session", "")
	var got struct{ Agents []registry.Found }
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.Agents) != 1 || got.Agents[0].ID != "lap1" {
		t.Fatalf("pair/agents: %s", w.Body)
	}
	// a node of another user is never even pinged
	f := newEnv(t, onTailnet(port))
	f.setID("127.0.0.1", &auth.Identity{NodeID: "x", Login: "eve@example.com", UserID: 2})
	n := len(auths())
	f.reg.RefreshNow(context.Background())
	if len(auths()) != n {
		t.Fatalf("foreign node pinged: %v", auths()[n:])
	}
}

func TestReportAndWol(t *testing.T) {
	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	if w := e.req("POST", "/api/report", "100.64.5.5:1", tok, `{"id":"android-1","name":"Pixel","network":{"type":"wifi"}}`); w.Code != 200 {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}
	if d, ok := e.reg.Device("android-1"); !ok || d.Host != "100.64.5.5" || d.Network.TailscaleIP != "100.64.5.5" {
		t.Fatalf("tailscale ip not filled: %+v", d)
	}
	if w := e.req("POST", "/api/report", "100.64.5.5:1", tok, `{"name":"no id"}`); w.Code != 200 {
		t.Fatalf("report without id (it is the peer's): %d", w.Code)
	}
	if w := e.req("POST", "/api/report", "100.64.5.5:1", tok, `{"id":"android-2","name":"spoof"}`); w.Code != 400 {
		t.Fatalf("report about another phone: %d", w.Code)
	}
	if w := e.req("POST", "/api/report", tsPeer, testKey, `{"id":"peer1"}`); w.Code != 403 {
		t.Fatalf("PCs don't report: %d", w.Code)
	}
	if w := e.req("POST", "/api/report", "100.64.5.5:1", tok, `{"name":"`+strings.Repeat("a", 70<<10)+`"}`); w.Code != 413 {
		t.Fatalf("oversized body: %d", w.Code)
	}
	if w := e.req("POST", "/api/wol", tsPeer, testKey, `{"mac":"zz"}`); w.Code != 400 {
		t.Fatalf("bad mac: %d", w.Code)
	}
	w := e.req("POST", "/api/wol", tsPeer, testKey, `{"mac":"aa-bb-cc-dd-ee-01","broadcast":"10.0.0.255"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"sentTo":["255.255.255.255"]`) || e.woken[0] != "AA:BB:CC:DD:EE:01@10.0.0.255" {
		t.Fatalf("wol: %d %s", w.Code, w.Body)
	}
}

func TestConfigAndDevicesEditing(t *testing.T) {
	e := newEnv(t, nil)
	w := e.req("PUT", "/api/config", local, "session", `{"name":"  Study PC ","kind":"laptop","trustTags":["tag:b","tag:a","tag:a"]}`)
	var c config.Config
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || c.Name != "Study PC" || c.Kind != "laptop" ||
		!slices.Equal(c.TrustTags, []string{"tag:a", "tag:b"}) {
		t.Fatalf("put config: %d %s", w.Code, w.Body)
	}
	for _, bad := range []string{`{"kind":"phone"}`, `{"trustTags":["server"]}`, `{"name":""}`} {
		if w := e.req("PUT", "/api/config", local, "session", bad); w.Code != 400 {
			t.Errorf("%s → %d", bad, w.Code)
		}
	}

	w = e.req("POST", "/api/devices/manual", local, "session", `{"name":"NAS","host":"192.168.1.60","kind":"server","mac":"aa.bb.cc.dd.ee.02"}`)
	var d model.Device
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &d) != nil || !strings.HasPrefix(d.ID, "m:") || len(d.ID) != 10 ||
		d.Wake == nil || d.Wake.MAC != "AA:BB:CC:DD:EE:02" || !slices.Equal(d.Actions, []string{"wake"}) {
		t.Fatalf("add manual: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/devices/manual", local, "session", `{"name":"x","host":"a b"}`); w.Code != 400 {
		t.Errorf("bad host accepted: %d", w.Code)
	}

	w = e.req("PATCH", "/api/devices/"+d.ID, local, "session", `{"name":"Big NAS","hidden":true,"wake":{"mac":"AA:BB:CC:DD:EE:03"}}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"Big NAS"`) || !strings.Contains(w.Body.String(), `"hidden":true`) {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	if _, ok := find(e.reg.Snapshot(false), d.ID); ok {
		t.Fatal("hidden device listed without all=1")
	}
	w = e.req("GET", "/api/devices?all=1", local, "session", "")
	if !strings.Contains(w.Body.String(), `"self":"self1"`) || !strings.Contains(w.Body.String(), "Big NAS") {
		t.Fatalf("all=1: %s", w.Body)
	}
	if w := e.req("PATCH", "/api/devices/"+d.ID, local, "session", `{"name":null,"hidden":null,"wake":null}`); w.Code != 200 {
		t.Fatalf("clear: %d", w.Code)
	}
	if _, has := e.cfg.Get().Overrides[d.ID]; has {
		t.Fatal("cleared override still stored")
	}
	if w := e.req("PATCH", "/api/devices/"+d.ID, local, "session", `{"kind":"toaster"}`); w.Code != 400 {
		t.Errorf("bad kind: %d", w.Code)
	}
	if w := e.req("PATCH", "/api/devices/nope", local, "session", `{"name":"x"}`); w.Code != 404 {
		t.Errorf("unknown device: %d", w.Code)
	}

	if w := e.req("DELETE", "/api/devices/manual/"+d.ID, local, "session", ""); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := e.req("DELETE", "/api/devices/manual/"+d.ID, local, "session", ""); w.Code != 404 {
		t.Fatalf("delete twice: %d", w.Code)
	}
	if w := e.req("POST", "/api/pair/code", local, "session", ""); w.Code != 503 {
		t.Fatalf("pair without tailscale: %d", w.Code)
	}
}

func find(devs []model.Device, id string) (model.Device, bool) {
	for _, d := range devs {
		if d.ID == id {
			return d, true
		}
	}
	return model.Device{}, false
}

// DNS rebinding over Tailscale: a page that points its own domain at this PC's Tailscale address sends that domain
// as Host, and GET /api/ping refuses it; an IP address or this PC's MagicDNS name (whole or short) is answered.
func TestPingTailnetHost(t *testing.T) {
	e := newEnv(t, func(_ *Options, ro *registry.Options) {
		ro.Tailscale = func(context.Context) (*tailscale.Status, error) { return setupStatus("Running"), nil }
	})
	e.srv.reg.DiscoverNow(context.Background())
	for host, want := range map[string]int{
		"100.64.0.1:47800": 200, "[fd7a:115c:a1e0::1]:47800": 200, "desk.example.ts.net:47800": 200, "DESK.example.ts.net.": 200,
		"desk:47800": 200, "attacker.example:47800": 403, "desk.attacker.example": 403, "": 403,
	} {
		r := httptest.NewRequest("GET", "/api/ping", nil)
		r.Host, r.RemoteAddr = host, tsPeer
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("Host %q: %d %s, want %d", host, w.Code, w.Body, want)
		}
	}
}
