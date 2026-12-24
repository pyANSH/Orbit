// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// fakeShareHost is this PC's mouse and keyboard in tests: nothing is hooked, moved or pressed for real.
type fakeShareHost struct {
	mu       sync.Mutex
	pos      sharemouse.Point
	buttons  bool
	blocked  string
	captures int
	released []sharemouse.Point
	filter   *sharemouse.HookFilter
	caps     bool
	stopped  int
	how      string
	needs    []platform.ShareNeed
	fixed    []string
	fixErr   error
	arrange  func(at map[int]sharemouse.Point) error // nil: this PC's screens can't be moved
	mons     []platform.Monitor                      // nil: the two default ones
}

func (h *fakeShareHost) Supported() bool { return true }
func (h *fakeShareHost) Monitors() ([]platform.Monitor, error) {
	h.mu.Lock()
	mons := h.mons
	h.mu.Unlock()
	if mons != nil {
		return mons, nil
	}
	return []platform.Monitor{{Index: 0, Width: 2560, Height: 1440, Primary: true}, {Index: 1, X: 2560, Y: 180, Width: 1920, Height: 1080}}, nil
}
func (h *fakeShareHost) Pointer() (sharemouse.Point, bool, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pos, h.buttons, true
}
func (h *fakeShareHost) Raw() platform.ShareRaw { return nil }
func (h *fakeShareHost) Blocked() string        { h.mu.Lock(); defer h.mu.Unlock(); return h.blocked }
func (h *fakeShareHost) Capture(f *sharemouse.HookFilter, p sharemouse.Point) (func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.captures++
	h.filter = f
	return func() { h.mu.Lock(); h.stopped++; h.mu.Unlock() }, nil
}
func (h *fakeShareHost) SetPointer(p sharemouse.Point) {
	h.mu.Lock()
	h.released = append(h.released, p)
	h.pos = p
	h.mu.Unlock()
}
func (h *fakeShareHost) Health() sharemouse.Health { return sharemouse.Health{} }
func (h *fakeShareHost) Modifiers() (bool, bool)   { return false, false }
func (h *fakeShareHost) CapsLock() bool            { h.mu.Lock(); defer h.mu.Unlock(); return h.caps }
func (h *fakeShareHost) How() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.how == "" {
		return platform.ShareHowEdge
	}
	return h.how
}
func (h *fakeShareHost) Needs() []platform.ShareNeed {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.needs)
}
func (h *fakeShareHost) CanArrange() bool { return h.arrange != nil }
func (h *fakeShareHost) Arrange(at map[int]sharemouse.Point) error {
	h.mu.Lock()
	f := h.arrange
	h.mu.Unlock()
	return f(at)
}
func (h *fakeShareHost) Fix(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.fixed = append(h.fixed, id)
	return h.fixErr
}
func (h *fakeShareHost) setNeeds(n ...platform.ShareNeed) { h.mu.Lock(); h.needs = n; h.mu.Unlock() }

// inNow is the incoming session now.
func inNow(s *Server) *shareInSession {
	st := s.smState()
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.in
}

func useShareHost(t *testing.T, h *fakeShareHost, devs func() []model.Device) {
	t.Helper()
	oldH, oldS := newShareHost, shareSnapshot
	newShareHost = func(*Server) shareHost { return h }
	if devs != nil {
		shareSnapshot = func(*Server) []model.Device { return devs() }
	}
	t.Cleanup(func() { newShareHost, shareSnapshot = oldH, oldS })
}

func TestShareMouseAPI(t *testing.T) {
	h := &fakeShareHost{}
	useShareHost(t, h, func() []model.Device {
		return []model.Device{
			{ID: "self1", Name: "Desk", Kind: "pc", Source: "self", Agent: true, Online: true},
			{ID: "ph1", Name: "Pixel 9", Kind: "phone", OS: "android", Source: "report", Online: true},
			{ID: "peer1", Name: "Peer PC", Kind: "pc", OS: "macos", Source: "agent", Agent: true, Online: true},
			{ID: "ip1", Name: "iPhone", Kind: "phone", OS: "ios", Source: "report", Online: true},
			{ID: "bt:1", Name: "Buds", Kind: "earbuds", Source: "accessory", ParentID: "ph1"},
			{ID: "stranger", Name: "Not paired", Kind: "pc", Source: "agent", Agent: true, Online: true},
		}
	})
	e := newEnv(t, nil)
	e.srv.smState()
	e.pair(t, "ph1", "phone", "100.64.1.9")
	e.pair(t, "ip1", "phone", "100.64.1.10")
	get := func() smView {
		w := e.req("GET", "/api/sharemouse", local, "s", "")
		if w.Code != 200 {
			t.Fatalf("GET %d %s", w.Code, w.Body)
		}
		var v smView
		json.Unmarshal(w.Body.Bytes(), &v)
		return v
	}
	v := get()
	if !v.Can || v.On || !v.Clipboard || !v.Accept || v.Back != shareBackName() || len(v.Screens) != 2 || v.Now != "" {
		t.Fatalf("view %+v", v)
	}
	ids := []string{}
	for _, d := range v.Devices {
		ids = append(ids, d.ID+":"+d.Kind+":"+d.State+":"+strconv.Itoa(d.Tile.W)+"x"+strconv.Itoa(d.Tile.H))
	}
	// Never this PC, an iPhone, an accessory or a device that isn't paired. No adb here, so the phone is controlled
	// through the Orbit app (PROTOCOL 52.2), and its report says nothing about control: its app needs an update.
	if !slices.Equal(ids, []string{"ph1:phone:update:432x960", "peer1:pc:ready:1920x1080"}) {
		t.Fatalf("devices %v", ids)
	}
	if v.Devices[0].Via != "app" || v.Devices[0].Why != "" || v.Devices[1].Via != "" {
		t.Fatalf("via %+v", v.Devices)
	}
	put := func(body string) (int, map[string]any) {
		w := e.req("PUT", "/api/sharemouse", local, "s", body)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m
	}
	// Clamped, stored, and the answer is the GET body.
	code, m := put(`{"places":[{"id":"ph1","screen":0,"edge":"left","at":2000}]}`)
	if code != 200 {
		t.Fatalf("put %d %v", code, m)
	}
	v = get()
	if p := v.Devices[0].Place; p == nil || p.At != 480 || p.Edge != "left" || p.Screen != 0 {
		t.Fatalf("place %+v", v.Devices[0].Place)
	}
	if v.Devices[1].Place != nil {
		t.Fatal("peer placed")
	}
	for body, want := range map[string]string{
		`{"places":[{"id":"peer1","screen":0,"edge":"right","at":0}]}`:                                             "inner",
		`{"places":[{"id":"ph1","screen":0,"edge":"top","at":0},{"id":"peer1","screen":0,"edge":"top","at":100}]}`: "overlap",
		`{"places":[{"id":"ip1","screen":0,"edge":"top","at":0}]}`:                                                 "unknown",
		`{"places":[{"id":"ph1","screen":9,"edge":"top","at":0}]}`:                                                 "bad",
		`{"places":[{"id":"ph1","screen":0,"edge":"up","at":0}]}`:                                                  "bad",
		`{"places":`: "bad",
	} {
		code, m := put(body)
		if code != 400 || m["code"] != want || m["error"] == "" {
			t.Errorf("%s: %d %v, want %s", body, code, m, want)
		}
	}
	// A refused arrangement changes nothing.
	if p := get().Devices[0].Place; p == nil || p.At != 480 {
		t.Fatal("a refusal changed the arrangement")
	}
	if code, _ := put(`{"clipboard":false,"accept":false}`); code != 200 {
		t.Fatal(code)
	}
	if sm := e.cfg.Get().ShareMouse; sm.Clipboard || sm.Accept || len(sm.Places) != 1 {
		t.Fatalf("saved %+v", sm)
	}
	// "places":[] unplaces everything.
	put(`{"places":[]}`)
	if len(e.cfg.Get().ShareMouse.Places) != 0 {
		t.Fatal("not unplaced")
	}
	// Only the dashboard on this PC.
	if w := e.req("GET", "/api/sharemouse", "100.64.1.2:5000", testKey, ""); w.Code != 403 {
		t.Fatalf("a paired PC read the arrangement: %d", w.Code)
	}
	// The feature switch is the Features one.
	if w := e.req("PUT", "/api/features", local, "s", `{"id":"sharemouse","on":true}`); w.Code != 200 || !e.cfg.Get().ShareMouse.On {
		t.Fatalf("features: %d", w.Code)
	}
}

// A monitor unplugged: the place moves to the primary screen, same edge, without being rewritten.
func TestShareMousePlaceOnAGoneScreen(t *testing.T) {
	h := &fakeShareHost{}
	useShareHost(t, h, func() []model.Device {
		return []model.Device{{ID: "ph1", Name: "Pixel 9", Kind: "phone", OS: "android", Source: "report", Online: true}}
	})
	e := newEnv(t, nil)
	e.srv.smState()
	e.pair(t, "ph1", "phone", "100.64.1.9")
	e.cfg.Update(func(c *config.Config) error {
		c.ShareMouse.Places = []config.SharePlace{{ID: "ph1", Screen: 5, Edge: "bottom", At: 100}}
		return nil
	})
	v := e.srv.smView()
	if p := v.Devices[0].Place; p == nil || p.Screen != 0 || p.Edge != "bottom" || p.At != 100 {
		t.Fatalf("place %+v", v.Devices[0].Place)
	}
	if e.cfg.Get().ShareMouse.Places[0].Screen != 5 {
		t.Fatal("rewritten")
	}
}

func TestShareInGate(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	e := newEnv(t, nil)
	e.srv.smState()
	phoneTok := e.pair(t, "ph1", "phone", "100.64.1.9")
	post := func(remote, key string) (int, string) {
		w := e.req("POST", "/api/sharemouse/in", remote, key, "")
		return w.Code, w.Body.String()
	}
	// The dashboard on this PC, a phone, a caller without credentials: never.
	if c, _ := post(local, "s"); c != 403 {
		t.Errorf("local session: %d", c)
	}
	if c, _ := post("100.64.1.9:5000", phoneTok); c != 403 {
		t.Errorf("a phone: %d", c)
	}
	if c, _ := post("100.64.1.2:5000", ""); c != 401 && c != 403 {
		t.Errorf("no token: %d", c)
	}
	// Screen control denied: the gate refuses (exactly soft(PermScreenControl)).
	e.setPerm("peer1", auth.PermScreenControl, auth.Deny)
	if c, b := post("100.64.1.2:5000", testKey); c != 403 || !strings.Contains(b, "controlling the screen") {
		t.Errorf("denied: %d %s", c, b)
	}
	// Allowed, but Accept is off.
	e.setPerm("peer1", auth.PermScreenControl, auth.Allow)
	e.cfg.Update(func(c *config.Config) error { c.ShareMouse.Accept = false; return nil })
	if c, b := post("100.64.1.2:5000", testKey); c != 403 || !strings.Contains(b, `"code":"refused"`) {
		t.Errorf("accept off: %d %s", c, b)
	}
	// Neither this PC's screen switch nor its own sharing switch closes the route.
	e.cfg.Update(func(c *config.Config) error {
		c.ShareMouse.Accept, c.Screen, c.Labs.Screen, c.ShareMouse.On = true, false, false, false
		return nil
	})
	if c, _ := post("100.64.1.2:5000", testKey); c == 403 || c == 404 {
		t.Errorf("accept on, screen off: %d", c)
	}
}

// inServer serves POST /api/sharemouse/in as the router would for peer id of f (full duplex needs a real server).
func inServer(t *testing.T, f *feat, id string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, _ := f.cfg.Get().Device(id)
		f.srv.shareIn(w, r.WithContext(auth.WithPeer(r.Context(), peerFor(d))))
	}))
	t.Cleanup(ts.Close)
	return ts
}

type inClient struct {
	pw   *io.PipeWriter
	br   *bufio.Reader
	resp *http.Response
}

func dialIn(t *testing.T, url string) *inClient {
	t.Helper()
	pr, pw := io.Pipe()
	resp, err := http.Post(url, ndjsonType, pr)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("dial: %v %v", resp, err)
	}
	t.Cleanup(func() { pw.Close(); resp.Body.Close() })
	return &inClient{pw: pw, br: bufio.NewReader(resp.Body), resp: resp}
}

func (c *inClient) send(t *testing.T, m shareLine) {
	t.Helper()
	if _, err := c.pw.Write(encodeLine(m)); err != nil {
		t.Fatal(err)
	}
}

func (c *inClient) next(t *testing.T) shareLine {
	t.Helper()
	m, ok := readShareLine(c.br)
	if !ok {
		t.Fatal("no line")
	}
	return m
}

// Through the router: a link lives for as long as the mouse is shared, so the 64 KB a request's body may have
// (about 2,200 movements, 20 seconds of them) must not end it.
func TestShareInOutlivesTheBodyLimit(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	e := newEnv(t, nil)
	e.srv.smState()
	e.setPerm("peer1", auth.PermScreenControl, auth.Allow)
	h := e.srv.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr, r.Host = tsPeer, "127.0.0.1:47800"
		r.Header.Set("Authorization", "Bearer "+testKey)
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	c := dialIn(t, ts.URL+"/api/sharemouse/in")
	const n = 3 * maxBody / 20 // a ping's line is about 20 bytes
	go func() {
		for i := 1; i <= n; i++ {
			if _, err := c.pw.Write(encodeLine(shareLine{T: "ping", N: i})); err != nil {
				return
			}
		}
	}()
	for last := 0; last < n; {
		m, err := readShareLineErr(c.br)
		if err != nil {
			t.Fatalf("the link ended after %d of %d messages: %v", last, n, err)
		}
		if m.T == "pong" {
			last = m.N
		}
	}
}

func newShareFeat(t *testing.T, fs *fakeScreen) *feat {
	f := newFeat(t, func(o *Options) { o.Screen = fs; o.Now = time.Now })
	f.srv.smState() // takes the fake host and device list now, on the test's goroutine
	f.srv.setPerm("lap1", auth.PermScreenControl, auth.Allow)
	return f
}

func (f *fakeScreen) all() [][]platform.InputEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.inputs)
}

func kinds(evs [][]platform.InputEvent) []string {
	var out []string
	for _, b := range evs {
		for _, e := range b {
			k := e.Kind
			switch e.Kind {
			case "down", "up":
				k += ":" + e.Button
			case "vk":
				k += ":" + strconv.Itoa(int(e.Keys[0].VK))
				if e.Up {
					k += ":up"
				}
			}
			out = append(out, k)
		}
	}
	return out
}

func TestShareInSession(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	fs := &fakeScreen{}
	f := newShareFeat(t, fs)
	ts := inServer(t, f, "lap1")
	c := dialIn(t, ts.URL)
	hello := c.next(t)
	// fakeScreen: 64×48 at 0,0 and 32×32 at 64,0 → a 96×48 desktop.
	if hello.T != "hello" || hello.Consent != "ok" || hello.W != 96 || hello.H != 48 {
		t.Fatalf("hello %+v", hello)
	}
	c.send(t, shareLine{T: "pos", X: 5, Y: 5}) // before "enter": ignored
	c.send(t, shareLine{T: "ping", N: 7})
	if m := c.next(t); m.T != "pong" || m.N != 7 {
		t.Fatalf("pong %+v", m)
	}
	c.send(t, shareLine{T: "enter"})
	if m := c.next(t); m.T != "in" {
		t.Fatalf("enter %+v", m)
	}
	if inNow(f.srv) == nil {
		t.Fatal("not the incoming session")
	}
	c.send(t, shareLine{T: "pos", X: 70, Y: 10, B: 1}) // on the second monitor, left button down
	c.send(t, shareLine{T: "key", VK: 0x41, SC: 0x1E})
	c.send(t, shareLine{T: "wheel", DY: 0.5})
	c.send(t, shareLine{T: "wheel", DY: 0.5})
	c.send(t, shareLine{T: "key", VK: 0x10, SC: 0x2A})
	c.send(t, shareLine{T: "key", VK: 0x10, SC: 0x2A, Up: true})
	c.send(t, shareLine{T: "key", VK: 0x51, SC: 0x10, Up: true}) // never down here: dropped
	c.send(t, shareLine{T: "ping", N: 8})
	c.next(t)
	waitUntil(t, func() bool { return len(fs.all()) >= 5 })
	got := kinds(fs.all())
	want := []string{"move", "down:left", "vk:65", "scroll", "vk:16", "vk:16:up"}
	if !slices.Equal(got, want) {
		t.Fatalf("injected %v, want %v", got, want)
	}
	fs.mu.Lock()
	if fs.mons[0] != 1 || fs.inputs[0][0].X < 0.18 || fs.inputs[0][0].X > 0.21 {
		t.Errorf("move on %d at %v", fs.mons[0], fs.inputs[0][0])
	}
	fs.mu.Unlock()
	// The sharing PC vanishes mid-press: A and the left button are let go here.
	c.pw.Close()
	waitUntil(t, func() bool { return len(fs.all()) >= 6 })
	got = kinds(fs.all())
	if !slices.Equal(got[len(got)-2:], []string{"vk:65:up", "up:left"}) {
		t.Fatalf("release %v", got)
	}
	waitUntil(t, func() bool { return inNow(f.srv) == nil })
}

func TestShareInAskBusyAndSilence(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	old := shareInSilence
	shareInSilence = 200 * time.Millisecond
	t.Cleanup(func() { shareInSilence = old })
	fs := &fakeScreen{}
	f := newShareFeat(t, fs)
	f.srv.setPerm("lap1", auth.PermScreenControl, auth.Ask)
	oldC := auth.Consent
	answer := false
	auth.Consent = func(string, string, string) (bool, bool) { return answer, false }
	t.Cleanup(func() { auth.Consent = oldC })
	ts := inServer(t, f, "lap1")
	c := dialIn(t, ts.URL)
	if h := c.next(t); h.Consent != "ask" {
		t.Fatalf("hello %+v", h)
	}
	c.send(t, shareLine{T: "enter"})
	if m := c.next(t); m.T != "no" || m.Why != "ask" {
		t.Fatalf("enter before asking: %+v", m)
	}
	c.send(t, shareLine{T: "knock"})
	if m := c.next(t); m.T != "consent" || m.OK {
		t.Fatalf("said no: %+v", m)
	}
	answer = true
	c.send(t, shareLine{T: "knock"})
	if m := c.next(t); m.T != "consent" || !m.OK {
		t.Fatalf("said yes: %+v", m)
	}
	c.send(t, shareLine{T: "enter"})
	if m := c.next(t); m.T != "in" {
		t.Fatalf("enter %+v", m)
	}
	// A second PC's mouse is refused while this one is here.
	f.cfg.Update(func(c *config.Config) error {
		c.Devices = append(c.Devices, config.Device{ID: "pc2", Name: "Other", Kind: "pc", NodeID: "n9", Perms: allAllow()})
		return nil
	})
	c2 := dialIn(t, inServer(t, f, "pc2").URL)
	c2.next(t)
	c2.send(t, shareLine{T: "enter"})
	if m := c2.next(t); m.T != "no" || m.Why != "busy" {
		t.Fatalf("second PC: %+v", m)
	}
	// The first PC goes quiet with a key down: let go after the silence.
	c.send(t, shareLine{T: "key", VK: 0x11, SC: 0x1D})
	waitUntil(t, func() bool { return len(fs.all()) >= 2 })
	got := kinds(fs.all())
	if got[len(got)-1] != "vk:17:up" {
		t.Fatalf("not released: %v", got)
	}
	waitUntil(t, func() bool { return inNow(f.srv) == nil })
}

// Two agents end to end: the sharing PC's link and the receiving PC's route, over real HTTP.
func TestSharePCLinkEndToEnd(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	fsB := &fakeScreen{}
	b := newShareFeat(t, fsB)
	ts := inServer(t, b, "lap1")
	host, port, _ := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	p, _ := strconv.Atoi(port)
	a := newShareFeat(t, &fakeScreen{})
	a.srv.opt.Client = http.DefaultClient
	a.desk.snap = "copied on A"
	b.desk.snap = "copied on B"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := newPCLink(ctx, a.srv, model.Device{ID: "pcB", Name: "B", Host: host, Port: p})
	defer l.close()
	waitUntil(t, func() bool { return l.state() == "ready" })
	if sz := a.srv.smState().sizes["pcB"]; sz != (sharemouse.Size{W: 96, H: 48}) {
		t.Fatalf("size %v", sz)
	}
	if !l.Enter(sharemouse.FPoint{X: 0, Y: 20}) {
		t.Fatal("enter")
	}
	l.Move(sharemouse.FPoint{X: 10, Y: 20}, 1)
	l.Key(sharemouse.Key{VK: 0x41, Scan: 0x1E}, false)
	l.Leave([]sharemouse.Key{{VK: 0x41, Scan: 0x1E}}, 1)
	waitUntil(t, func() bool {
		got := kinds(fsB.all())
		return len(got) >= 5 && got[len(got)-1] == "up:left"
	})
	got := kinds(fsB.all())
	if !slices.Equal(got, []string{"move", "down:left", "vk:65", "vk:65:up", "up:left"}) {
		t.Fatalf("B got %v", got)
	}
	// Copy and paste followed the mouse both ways.
	waitUntil(t, func() bool { b.desk.mu.Lock(); defer b.desk.mu.Unlock(); return b.desk.clip == "copied on A" })
	waitUntil(t, func() bool { a.desk.mu.Lock(); defer a.desk.mu.Unlock(); return a.desk.clip == "copied on B" })
	if ok, why := l.Alive(time.Now()); !ok {
		t.Fatalf("alive: %s", why)
	}
	// B goes away: the link is broken (the machine brings the mouse back).
	ts.CloseClientConnections()
	ts.Close()
	waitUntil(t, func() bool { ok, _ := l.Alive(time.Now()); return !ok })
}

// A sensitive clip never leaves; clipboard sync's last clip isn't sent again.
func TestShareClipRules(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	f := newShareFeat(t, &fakeScreen{})
	dev := model.Device{ID: "pc-b", Name: "B", Kind: "pc", OS: "windows"}
	f.desk.snap, f.desk.priv = "hunter2", true
	if _, ok := f.srv.shareClipOut(dev); ok {
		t.Fatal("a sensitive clip went over")
	}
	f.desk.priv = false
	f.srv.clip.remember(clipHash("hunter2")) // clipboard sync already sent it
	if _, ok := f.srv.shareClipOut(dev); ok {
		t.Fatal("sent twice")
	}
	f.desk.snap = "new text"
	if text, ok := f.srv.shareClipOut(dev); !ok || text != "new text" {
		t.Fatal("not sent")
	}
	f.cfg.Update(func(c *config.Config) error { c.ShareMouse.Clipboard = false; return nil })
	f.desk.snap = "newer"
	if _, ok := f.srv.shareClipOut(dev); ok {
		t.Fatal("sent with copy and paste off")
	}
}

// The phone link's lines: wake, Caps Lock matched, pointer and keys as Android takes them, all let go on leaving.
func TestSharePhoneLines(t *testing.T) {
	h := &fakeShareHost{caps: true}
	useShareHost(t, h, nil)
	f := newShareFeat(t, &fakeScreen{})
	f.cfg.Update(func(c *config.Config) error { c.ShareMouse.Clipboard = false; return nil })
	opened := make(chan struct{}, 1)
	oldOpen := phoneOpen
	phoneOpen = func(context.Context, *phoneLink) (*phoneSess, string, error) { // never adb in tests
		opened <- struct{}{}
		return nil, "setup", errors.New("no adb in tests")
	}
	t.Cleanup(func() { phoneOpen = oldOpen })
	l := newPhoneLink(f.srv, model.Device{ID: "ph1", Name: "Pixel"})
	defer l.close()
	l.setTile(sharemouse.Size{W: 432, H: 960})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ps := &phoneSess{l: l, ctx: ctx, cancel: cancel, in: make(chan string, 64), kick: make(chan struct{}, 1),
		caps: make(chan string, 4), clips: make(chan string, 4)}
	if l.Enter(sharemouse.FPoint{}) {
		t.Fatal("entered a phone without a session")
	}
	<-opened // it tried to open one
	waitUntil(t, func() bool { return l.state() == "setup" })
	l.mu.Lock()
	l.sess, l.st, l.opening = ps, "ready", false
	l.mu.Unlock()
	if !l.Enter(sharemouse.FPoint{X: 431, Y: 480}) {
		t.Fatal("enter")
	}
	l.Move(sharemouse.FPoint{X: 216, Y: 240}, 1)
	l.Key(sharemouse.Key{VK: 'A'}, false)
	l.Key(sharemouse.Key{VK: 0xFF}, false) // no Android key: nothing
	l.Wheel(0, 1)
	l.Leave([]sharemouse.Key{{VK: 'A'}}, 1)
	var lines []string
	for len(ps.in) > 0 {
		lines = append(lines, <-ps.in)
	}
	want := []string{"keydown 224", "keyup 224", "keydown 115", "keyup 115", "pointer 0.5000 0.2500 1", "keydown 29",
		"scroll 0.5000 0.2500 0.00 1.00", "keyup 29", "pointer 0.5000 0.2500 0"}
	if !slices.Equal(lines, want) {
		t.Fatalf("lines\n%q\nwant\n%q", lines, want)
	}
	if ps.want.visible {
		t.Fatal("the pointer still shows")
	}
	// Caps Lock already matches next time: not pressed again.
	l.Enter(sharemouse.FPoint{X: 431, Y: 480})
	if a, b := <-ps.in, <-ps.in; a != "keydown 224" || b != "keyup 224" || len(ps.in) != 0 {
		t.Fatalf("second arrival: %q %q, %d more", a, b, len(ps.in))
	}
	// No answer to the heartbeat for 1.5 s: dead.
	if ok, why := l.Alive(time.Now().Add(2 * time.Second)); ok || why != sharemouse.ByTimeout {
		t.Fatalf("alive %v %q", ok, why)
	}
	ps.fail(sharemouse.ByLink)
	if ok, why := l.Alive(time.Now()); ok || why != sharemouse.ByLink {
		t.Fatalf("broken %v %q", ok, why)
	}
}

// The whole sharing side with a fake mouse and a real second agent: the pointer pushed against the stretch that leads
// to the other PC crosses, captured events reach it, Ctrl+Alt+Esc brings the mouse back and lets go of what it held.
func TestShareMouseCrossAndBack(t *testing.T) {
	fsB := &fakeScreen{}
	h := &fakeShareHost{}
	var bURL atomic.Pointer[string]
	bURL.Store(new(string))
	useShareHost(t, h, func() []model.Device {
		host, port, _ := net.SplitHostPort(strings.TrimPrefix(*bURL.Load(), "http://"))
		p, _ := strconv.Atoi(port)
		return []model.Device{{ID: "lap1", Name: "Laptop", Kind: "laptop", OS: "windows", Source: "agent", Agent: true, Online: true, Host: host, Port: p}}
	})
	b := newShareFeat(t, fsB)
	u := inServer(t, b, "lap1").URL
	bURL.Store(&u)
	a := newShareFeat(t, &fakeScreen{})
	a.srv.opt.Client = http.DefaultClient
	a.cfg.Update(func(c *config.Config) error {
		c.ShareMouse.On, c.ShareMouse.Clipboard = true, false
		c.ShareMouse.Places = []config.SharePlace{{ID: "lap1", Screen: 0, Edge: "top", At: 200}} // B's tile: 96×48
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.srv.watchShareMouse(ctx)
	st := a.srv.smState()
	waitUntil(t, func() bool {
		a.srv.shareKick()
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.running && len(st.current) == 1 && st.current[0].Tile == (sharemouse.Size{W: 96, H: 48})
	})
	waitUntil(t, func() bool { l, _ := st.links["lap1"].(*pcLink); return l != nil && l.state() == "ready" })
	// Pushed against the top edge at x 220 (inside the stretch 200..296): crosses after 150 ms (no raw input here).
	h.mu.Lock()
	h.pos = sharemouse.Point{X: 220, Y: 0}
	h.mu.Unlock()
	waitUntil(t, func() bool { ph, id := st.m.Where(); return ph == sharemouse.Away && id == "lap1" })
	if h.captures != 1 {
		t.Fatalf("captures %d", h.captures)
	}
	// Captured events go through the hook filter, as on Windows.
	now := time.Now()
	h.filter.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DX: 3, DY: -5}, false, now) // up, into B
	h.filter.Key(sharemouse.Key{VK: sharemouse.VKLControl, Scan: 0x1D}, false, false, now)
	h.filter.Key(sharemouse.Key{VK: sharemouse.VKLMenu, Scan: 0x38}, false, false, now)
	// The arrival's move and this one may come as one (mergeLine): wait for the keys, not for a number of events.
	reached := func(want ...string) func() bool {
		return func() bool {
			got := kinds(fsB.all())
			return !slices.ContainsFunc(want, func(k string) bool { return !slices.Contains(got, k) })
		}
	}
	waitUntil(t, reached("vk:162", "vk:164"))
	h.filter.Key(sharemouse.Key{VK: sharemouse.VKEscape, Scan: 0x01}, false, false, now)
	waitUntil(t, func() bool { ph, _ := st.m.Where(); return ph == sharemouse.Home })
	waitUntil(t, reached("vk:164:up", "vk:162:up"))
	got := kinds(fsB.all())
	for _, k := range got {
		if k == "vk:27" {
			t.Fatal("Esc of the chord reached the other PC")
		}
	}
	if !slices.Contains(got, "vk:164:up") || !slices.Contains(got, "vk:162:up") {
		t.Fatalf("Ctrl and Alt not let go on B: %v", got)
	}
	h.mu.Lock()
	stopped, back := h.stopped, h.released[len(h.released)-1]
	h.mu.Unlock()
	if stopped != 1 || back.Y < 1 || back.Y > 3 || back.X < 210 || back.X > 240 {
		t.Fatalf("hooks out %d, pointer back at %v", stopped, back)
	}
	// Turning the feature off closes the link.
	a.cfg.Update(func(c *config.Config) error { c.ShareMouse.On = false; return nil })
	a.srv.shareKick()
	waitUntil(t, func() bool { st.mu.Lock(); defer st.mu.Unlock(); return len(st.links) == 0 && !st.running })
}

// Keys mode (SHAREX-CONTRACT 3): where the system has no edge to cross, Ctrl+Alt+arrow sends the mouse to the
// device on that side; the watcher starts the jump keys and lets them go when it stops.
func TestShareMouseJumpKeys(t *testing.T) {
	fsB := &fakeScreen{}
	h := &fakeShareHost{pos: sharemouse.Point{X: 1000, Y: 700}}
	var bURL atomic.Pointer[string]
	bURL.Store(new(string))
	useShareHost(t, h, func() []model.Device {
		host, port, _ := net.SplitHostPort(strings.TrimPrefix(*bURL.Load(), "http://"))
		p, _ := strconv.Atoi(port)
		return []model.Device{{ID: "lap1", Name: "Laptop", Kind: "laptop", OS: "linux", Source: "agent", Agent: true, Online: true, Host: host, Port: p}}
	})
	var jump atomic.Pointer[func(string)]
	var starts, stops atomic.Int32
	old := shareJumpKeys
	shareJumpKeys = func(_ shareHost, onSide func(string)) (func(), error) {
		starts.Add(1)
		jump.Store(&onSide)
		return func() { stops.Add(1) }, nil
	}
	t.Cleanup(func() { shareJumpKeys = old })
	b := newShareFeat(t, fsB)
	u := inServer(t, b, "lap1").URL
	bURL.Store(&u)
	a := newShareFeat(t, &fakeScreen{})
	a.srv.opt.Client = http.DefaultClient
	a.cfg.Update(func(c *config.Config) error {
		c.ShareMouse.On, c.ShareMouse.Clipboard = true, false
		c.ShareMouse.Places = []config.SharePlace{{ID: "lap1", Screen: 0, Edge: "left", At: 300}}
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go a.srv.watchShareMouse(ctx)
	st := a.srv.smState()
	waitUntil(t, func() bool { a.srv.shareKick(); return jump.Load() != nil })
	waitUntil(t, func() bool { l, _ := st.links["lap1"].(*pcLink); return l != nil && l.state() == "ready" })
	// A side with nothing there: stays home. Blocked (another PC's mouse is here, …): stays home.
	(*jump.Load())("right")
	if ph, _ := st.m.Where(); ph != sharemouse.Home || h.captures != 0 {
		t.Fatalf("right: %v, captures %d", ph, h.captures)
	}
	h.mu.Lock()
	h.blocked = "locked"
	h.mu.Unlock()
	(*jump.Load())("left")
	if ph, _ := st.m.Where(); ph != sharemouse.Home {
		t.Fatalf("went while locked: %v", ph)
	}
	h.mu.Lock()
	h.blocked = ""
	h.mu.Unlock()
	(*jump.Load())("left")
	waitUntil(t, func() bool { ph, id := st.m.Where(); return ph == sharemouse.Away && id == "lap1" })
	// It came in at the middle of B's right side (the one facing this PC), and goes back through it (once it has
	// settled there: sharemouse.ArriveGuard).
	time.Sleep(sharemouse.ArriveGuard + 50*time.Millisecond)
	now := time.Now()
	h.filter.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DX: 40}, false, now)
	waitUntil(t, func() bool { ph, _ := st.m.Where(); return ph == sharemouse.Home })
	h.mu.Lock()
	back := h.released[len(h.released)-1]
	h.mu.Unlock()
	if back.X < 1 || back.X > 60 || back.Y < 300 || back.Y > 400 {
		t.Fatalf("pointer back at %v", back)
	}
	// Turning the feature off stops the watcher, and with it the jump keys.
	a.cfg.Update(func(c *config.Config) error { c.ShareMouse.On = false; return nil })
	a.srv.shareKick()
	waitUntil(t, func() bool { return stops.Load() == starts.Load() && starts.Load() >= 1 })
}

// The receiving PC neither takes nor gives a clipboard when its clipboard permission for the sharing PC isn't allow.
func TestShareInClipNeedsThePermission(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	f := newShareFeat(t, &fakeScreen{})
	f.desk.snap = "secret here"
	f.srv.setPerm("lap1", auth.PermClipboard, auth.Ask) // ask: never prompts for this, so no
	c := dialIn(t, inServer(t, f, "lap1").URL)
	c.next(t)
	text := "from the other PC"
	c.send(t, shareLine{T: "clip", Text: &text})
	c.send(t, shareLine{T: "clipget", N: 3})
	if m := c.next(t); m.T != "clip" || m.N != 3 || m.Text != nil {
		t.Fatalf("gave %+v", m)
	}
	f.desk.mu.Lock()
	defer f.desk.mu.Unlock()
	if f.desk.clip != "" {
		t.Fatalf("took %q", f.desk.clip)
	}
}
