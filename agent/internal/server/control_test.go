// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/adb"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/sharemouse"
)

// phoneSrv is a real HTTP server in front of the agent's whole handler (gate included); every request comes from
// ip, as from that phone's tailnet address.
func phoneSrv(t *testing.T, e *env, ip string) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = ip + ":40000"
		e.srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

// fakePhone is the Orbit app's side of the control stream: it reads the lines, answers pings when pong is on and
// posts replies, all over HTTP.
type fakePhone struct {
	url, tok string
	cancel   context.CancelFunc
	lines    chan map[string]any
	pong     atomic.Bool
	done     chan struct{}
	mu       sync.Mutex
	raw      []string
}

func openPhone(t *testing.T, url, tok string, pong bool) *fakePhone {
	t.Helper()
	p, code := tryPhone(url, tok, pong)
	if code != 200 {
		t.Fatalf("stream: %d", code)
	}
	t.Cleanup(p.close)
	if l := p.next(t, "hello"); l["v"] != 1.0 {
		t.Fatalf("hello %v", l)
	}
	return p
}

func tryPhone(url, tok string, pong bool) (*fakePhone, int) {
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", url+"/api/control/stream", nil)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		return nil, 0
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		cancel()
		return nil, resp.StatusCode
	}
	p := &fakePhone{url: url, tok: tok, cancel: cancel, lines: make(chan map[string]any, 8192), done: make(chan struct{})}
	p.pong.Store(pong)
	go func() {
		defer close(p.done)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 4096), 1<<20)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) != nil {
				continue
			}
			p.mu.Lock()
			p.raw = append(p.raw, sc.Text())
			p.mu.Unlock()
			if m["t"] == "ping" && p.pong.Load() {
				go p.reply(map[string]any{"t": "pong", "n": m["n"]})
				continue
			}
			p.lines <- m
		}
	}()
	return p, 200
}

func (p *fakePhone) close() {
	p.cancel()
	<-p.done
}

func (p *fakePhone) reply(v any) int {
	b, _ := json.Marshal(v)
	req, _ := http.NewRequest("POST", p.url+"/api/control/reply", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+p.tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode
}

// next waits for the next line of type typ, skipping pings; other lines in between are returned in skipped order
// via all().
func (p *fakePhone) next(t *testing.T, typ string) map[string]any {
	t.Helper()
	tm := time.After(5 * time.Second)
	for {
		select {
		case m := <-p.lines:
			if m["t"] == typ {
				return m
			}
		case <-tm:
			t.Fatalf("no %q line", typ)
		}
	}
}

// drain returns the lines that arrived within d (pings left out).
func (p *fakePhone) drain(d time.Duration) []map[string]any {
	var out []map[string]any
	tm := time.After(d)
	for {
		select {
		case m := <-p.lines:
			if m["t"] != "ping" {
				out = append(out, m)
			}
		case <-tm:
			return out
		}
	}
}

// postReport sends phone id's report (Android, with control when c isn't nil) from its own address.
func postReport(t *testing.T, e *env, id string, c *model.Control, off bool) {
	t.Helper()
	ip, tok := e.phoneAuth(t, id)
	body, _ := json.Marshal(model.Report{ID: id, Name: "Phone " + id, Kind: "phone", OS: "android", Control: c, Off: off})
	if w := e.req("POST", "/api/report", ip+":1", tok, string(body)); w.Code != 200 {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}
}

// Only the paired phone itself opens its stream, answers on it or uploads its screen: never this PC's dashboard,
// another PC, a device without a token, or over Bluetooth; a screen session lets only its own phone in, once.
func TestControlGate(t *testing.T) {
	e := newEnv(t, nil)
	ip, tok := e.phoneAuth(t, "ph1")
	_, tok2 := e.phoneAuth(t, "ph2")
	url := phoneSrv(t, e, ip)
	for _, path := range []string{"/api/control/stream", "/api/control/reply", "/api/control/screen?session=x"} {
		method := "POST"
		if strings.HasSuffix(path, "stream") {
			method = "GET"
		}
		if w := e.req(method, path, local, "s", "{}"); w.Code != 403 {
			t.Errorf("%s from the dashboard: %d", path, w.Code)
		}
		if w := e.req(method, path, tsPeer, testKey, "{}"); w.Code != 403 {
			t.Errorf("%s from another PC: %d", path, w.Code)
		}
		if w := e.req(method, path, ip+":1", "", "{}"); w.Code != 401 {
			t.Errorf("%s without a token: %d", path, w.Code)
		}
		if w := e.req(method, path, ip+":1", "tok-wrong-0123456789abcdefghijklmnopqrstuv", "{}"); w.Code != 401 {
			t.Errorf("%s with a wrong token: %d", path, w.Code)
		}
		// over Bluetooth (the transport marks the request): refused like screen control of this PC
		r := httptest.NewRequest(method, "http://127.0.0.1:47800"+path, strings.NewReader("{}"))
		r.RemoteAddr = ip + ":1"
		r.Header.Set("Authorization", "Bearer "+tok)
		r = r.WithContext(context.WithValue(r.Context(), viaKey{}, viaBT))
		rec := httptest.NewRecorder()
		e.srv.dev("", map[string]http.HandlerFunc{"GET": e.srv.controlStream, "POST": e.srv.controlReply}[method]).ServeHTTP(rec, r)
		if rec.Code != 403 && rec.Code != 401 {
			t.Errorf("%s over Bluetooth: %d", path, rec.Code)
		}
	}
	// No stream yet: a reply has nowhere to go.
	p0 := &fakePhone{url: url, tok: tok}
	if c := p0.reply(map[string]any{"t": "pong", "n": 1}); c != 409 {
		t.Fatalf("reply without a stream: %d", c)
	}
	p := openPhone(t, url, tok, false)
	if c := p.reply(map[string]any{"t": "pong", "n": 1}); c != 200 {
		t.Fatalf("reply: %d", c)
	}
	// A session made for ph1: ph2 can't use it (and it stays valid for ph1), an unknown one is refused; once used, it
	// is gone.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc := e.srv.ctrl().newScreen(ctx, "ph1", e.srv.now())
	ip2, _ := e.phoneAuth(t, "ph2")
	if w := e.req("POST", "/api/control/screen?session="+sc.id, ip2+":1", tok2, ""); w.Code != 404 {
		t.Fatalf("another phone's upload: %d", w.Code)
	}
	if w := e.req("POST", "/api/control/screen?session=nope", ip+":1", tok, ""); w.Code != 404 {
		t.Fatalf("unknown session: %d", w.Code)
	}
	if w := e.req("POST", "/api/control/screen?session="+sc.id, ip+":1", tok, adb.FramedMagic); w.Code != 200 {
		t.Fatalf("own upload: %d %s", w.Code, w.Body)
	}
	if got := <-sc.ch; got == nil {
		t.Fatal("upload not handed over")
	}
	if w := e.req("POST", "/api/control/screen?session="+sc.id, ip+":1", tok, ""); w.Code != 404 {
		t.Fatalf("a used session again: %d", w.Code)
	}
	// Expired after 60 s unused.
	sc2 := e.srv.ctrl().newScreen(ctx, "ph1", e.srv.now().Add(-2*ctrlScreenTTL))
	if w := e.req("POST", "/api/control/screen?session="+sc2.id, ip+":1", tok, ""); w.Code != 404 {
		t.Fatalf("expired session: %d", w.Code)
	}
	// A paused Orbit takes nothing from other devices (PROTOCOL 48), this stream included.
	e.cfg.Update(func(c *config.Config) error { c.Privacy.Off = true; return nil })
	if _, code := tryPhone(url, tok, false); code == 200 {
		t.Fatal("a paused PC opened a control stream")
	}
}

// An open stream nobody uses still gets a ping every 2 s (the phone drops a silent stream after 5 s), and is closed
// after the idle time.
func TestControlIdle(t *testing.T) {
	e := newEnv(t, nil)
	ip, tok := e.phoneAuth(t, "ph1")
	p := openPhone(t, phoneSrv(t, e, ip), tok, false)
	start := time.Now()
	p.next(t, "ping")
	p.next(t, "ping")
	if el := time.Since(start); el < 1500*time.Millisecond || el > 4500*time.Millisecond {
		t.Fatalf("two idle pings in %v", el)
	}
	old := ctrlIdleNs.Load()
	ctrlIdleNs.Store(int64(100 * time.Millisecond))
	t.Cleanup(func() { ctrlIdleNs.Store(old) })
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("an idle stream stayed open")
	}
}

// The choice per phone: the default, the statuses, PUT, the event, and what /api/sharemouse shows.
func TestPhoneControlAPI(t *testing.T) {
	useShareHost(t, &fakeShareHost{}, nil)
	e := newEnv(t, nil)
	postReport(t, e, "ph1", &model.Control{V: 1, On: true, Keys: "full"}, false)
	postReport(t, e, "ph2", nil, false)
	postReport(t, e, "ph3", &model.Control{V: 1, On: false, Keys: "text"}, false)
	ipI, tokI := e.phoneAuth(t, "ip1")
	ib, _ := json.Marshal(model.Report{ID: "ip1", Name: "iPhone", Kind: "phone", OS: "ios"})
	e.req("POST", "/api/report", ipI+":1", tokI, string(ib))
	e.cfg.Update(func(c *config.Config) error { c.Adb = map[string]string{"ph3": "192.168.1.40:5555"}; return nil })
	get := func() map[string]phoneControlJSON {
		w := e.req("GET", "/api/phonecontrol", local, "s", "")
		if w.Code != 200 {
			t.Fatalf("GET %d %s", w.Code, w.Body)
		}
		var v phoneControlView
		json.Unmarshal(w.Body.Bytes(), &v)
		out := map[string]phoneControlJSON{}
		for _, p := range v.Phones {
			out[p.ID] = p
		}
		return out
	}
	v := get()
	if _, ok := v["ip1"]; ok || len(v) != 3 {
		t.Fatalf("phones %v", v)
	}
	// No adb on this test machine: "setup" for adb everywhere (ph3 has an endpoint but no adb binary).
	if p := v["ph1"]; p.Via != "app" || !p.Default || p.App != "ready" || p.Adb != "setup" || p.Name != "Phone ph1" {
		t.Fatalf("ph1 %+v", p)
	}
	if p := v["ph2"]; p.Via != "app" || p.App != "update" {
		t.Fatalf("ph2 %+v", p)
	}
	if p := v["ph3"]; p.Via != "adb" || !p.Default || p.App != "off" {
		t.Fatalf("ph3 (an endpoint here: adb by default) %+v", p)
	}
	put := func(body string) (int, string) {
		w := e.req("PUT", "/api/phonecontrol", local, "s", body)
		return w.Code, w.Body.String()
	}
	for _, b := range []string{`{"id":"ph1","via":"usb"}`, `{"id":"ip1","via":"app"}`, `{"id":"nope","via":"app"}`, `{`} {
		if code, body := put(b); code != 400 || !strings.Contains(body, `"error"`) {
			t.Errorf("%s: %d %s", b, code, body)
		}
	}
	sub := e.srv.events.subscribe(localPeer)
	defer e.srv.events.unsubscribe(sub)
	if code, body := put(`{"id":"ph1","via":"adb"}`); code != 200 || !strings.Contains(body, `"via":"adb","default":false`) {
		t.Fatalf("put: %d %s", code, body)
	}
	if e.cfg.Get().PhoneVia["ph1"] != "adb" {
		t.Fatal("not stored")
	}
	if !gotEvent(sub, "phonecontrol") {
		t.Fatal("no phonecontrol event")
	}
	// Only the dashboard on this PC.
	if w := e.req("GET", "/api/phonecontrol", tsPeer, testKey, ""); w.Code != 403 {
		t.Fatalf("a paired PC read it: %d", w.Code)
	}
	ip1, tok1 := e.phoneAuth(t, "ph1")
	if w := e.req("PUT", "/api/phonecontrol", ip1+":1", tok1, `{"id":"ph1","via":"app"}`); w.Code != 403 {
		t.Fatalf("a phone changed it: %d", w.Code)
	}
	// Control from your PC turned off: a fresh report says so.
	postReport(t, e, "ph1", &model.Control{V: 1, On: false, Keys: "full"}, false)
	if p := get()["ph1"]; p.App != "off" {
		t.Fatalf("after the report %+v", p)
	}
	// Orbit turned off on the phone: offline, never "on".
	postReport(t, e, "ph1", &model.Control{V: 1, On: true, Keys: "full"}, true)
	if p := get()["ph1"]; p.App != "offline" {
		t.Fatalf("Orbithread off %+v", p)
	}
}

// gotEvent waits a little for an event of type typ.
func gotEvent(sub *eventSub, typ string) bool {
	tm := time.After(3 * time.Second)
	for {
		select {
		case ev := <-sub.ch:
			if ev.Type == typ {
				return true
			}
		case <-tm:
			return false
		}
	}
}

// ---- the shared mouse through the Orbit app ------------------------------------------------------------------

type appRig struct {
	e    *env
	h    *fakeShareHost
	url  string
	tok  string
	st   *shareState
	dev  atomic.Pointer[model.Device]
	stop func()
}

// newAppRig: this PC with a fake mouse, phone ph1 placed on the left of the big screen at 240 and controlled
// through the Orbit app (no adb endpoint), and the shared mouse on.
func newAppRig(t *testing.T) *appRig {
	t.Helper()
	oldPush := sharemouse.PushTime
	sharemouse.PushTime = 30 * time.Millisecond
	t.Cleanup(func() { sharemouse.PushTime = oldPush })
	rg := &appRig{h: &fakeShareHost{}}
	rg.dev.Store(&model.Device{ID: "ph1", Name: "Pixel 9", Kind: "phone", OS: "android", Source: "report", Online: true,
		Control: &model.Control{V: 1, On: true, Keys: "full"}})
	useShareHost(t, rg.h, func() []model.Device { return []model.Device{*rg.dev.Load()} })
	rg.e = newEnv(t, nil)
	ip, tok := rg.e.phoneAuth(t, "ph1")
	rg.url, rg.tok = phoneSrv(t, rg.e, ip), tok
	postReport(t, rg.e, "ph1", &model.Control{V: 1, On: true, Keys: "full"}, false) // the registry knows it too (PUT /api/phonecontrol)
	rg.e.desk.clip = "from the PC"
	rg.e.cfg.Update(func(c *config.Config) error {
		c.ShareMouse = config.ShareMouse{On: true, Clipboard: true, Accept: true,
			Places: []config.SharePlace{{ID: "ph1", Screen: 0, Edge: "left", At: 240}}}
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { rg.e.srv.watchShareMouse(ctx); close(done) }()
	rg.stop = func() { cancel(); <-done }
	t.Cleanup(rg.stop)
	rg.st = rg.e.srv.smState()
	waitUntil(t, func() bool {
		rg.e.srv.shareKick()
		rg.st.mu.Lock()
		defer rg.st.mu.Unlock()
		_, ok := rg.st.links["ph1"].(*appLink)
		return ok && rg.st.running
	})
	return rg
}

func (rg *appRig) at(p sharemouse.Point) {
	rg.h.mu.Lock()
	rg.h.pos = p
	rg.h.mu.Unlock()
}

func (rg *appRig) where() (sharemouse.Phase, string) { return rg.st.m.Where() }

// cross pushes the pointer against the phone's stretch until the mouse is on it.
func (rg *appRig) cross(t *testing.T) {
	t.Helper()
	rg.at(sharemouse.Point{X: 300, Y: 600})
	time.Sleep(200 * time.Millisecond) // off the edge (the watcher looks every 100 ms while away): the next push counts
	rg.at(sharemouse.Point{X: 0, Y: 700})
	waitUntil(t, func() bool { ph, id := rg.where(); return ph == sharemouse.Away && id == "ph1" })
}

// leave brings the mouse back with Ctrl+Alt+Esc.
func (rg *appRig) leave(t *testing.T) {
	t.Helper()
	now := time.Now()
	f := rg.h.filter
	for _, k := range []sharemouse.Key{{VK: sharemouse.VKLControl, Scan: 0x1D}, {VK: sharemouse.VKLMenu, Scan: 0x38}, {VK: sharemouse.VKEscape, Scan: 0x01}} {
		f.Key(k, false, false, now)
	}
	rg.back(t)
	for _, k := range []sharemouse.Key{{VK: sharemouse.VKEscape, Scan: 0x01}, {VK: sharemouse.VKLMenu, Scan: 0x38}, {VK: sharemouse.VKLControl, Scan: 0x1D}} {
		f.Key(k, true, false, now)
	}
}

func (rg *appRig) back(t *testing.T) {
	t.Helper()
	waitUntil(t, func() bool { ph, _ := rg.where(); return ph == sharemouse.Home })
}

func TestShareAppPhone(t *testing.T) {
	rg := newAppRig(t)
	e := rg.e
	// The pointer near the stretch asks the phone to open its stream (a "control" message in its inbox); until it
	// is open, the push doesn't cross and nothing is an error.
	rg.at(sharemouse.Point{X: 0, Y: 700})
	var msgs []model.Msg
	waitUntil(t, func() bool {
		msgs = append(msgs, e.inbox(t, "ph1")...)
		return slices.ContainsFunc(msgs, func(m model.Msg) bool { return m.Type == model.MsgControl })
	})
	i := slices.IndexFunc(msgs, func(m model.Msg) bool { return m.Type == model.MsgControl })
	var body model.ControlBody
	if json.Unmarshal(msgs[i].Body, &body) != nil || !body.Open || body.Screen != nil || msgs[i].To != "ph1" {
		t.Fatalf("control message %+v %s", msgs[i], msgs[i].Body)
	}
	if ph, _ := rg.where(); ph == sharemouse.Away {
		t.Fatal("crossed with no stream")
	}
	if st := rg.e.srv.smView().Devices[0]; st.State != "ready" || st.Via != "app" {
		t.Fatalf("state %+v", st)
	}
	p := openPhone(t, rg.url, rg.tok, true)
	rg.cross(t)
	// Arrival: the PC's clipboard goes over; the pointer is drawn at the arrival point.
	var clip, first map[string]any
	for tm := time.Now().Add(3 * time.Second); (clip == nil || first == nil) && time.Now().Before(tm); {
		for _, m := range p.drain(20 * time.Millisecond) {
			if m["t"] == "clip" && clip == nil {
				clip = m
			}
			if m["t"] == "p" && first == nil {
				first = m
			}
		}
	}
	if clip == nil || clip["s"] != "from the PC" {
		t.Fatalf("clip %v", clip)
	}
	if first == nil || first["b"] != 0.0 || first["x"].(float64) < 0.99 {
		t.Fatalf("arrival %v", first)
	}
	// Moves, then a drag: left down, moving held, left up, in order, no click lost.
	now := time.Now()
	f := rg.h.filter
	for range 20 {
		f.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DX: -5, DY: 1}, false, now)
	}
	f.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 1}, false, now)
	f.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DX: -10, DY: 10}, false, now)
	f.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 1, Up: true}, false, now)
	f.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 2}, false, now)
	f.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 2, Up: true}, false, now)
	f.Mouse(sharemouse.Event{Kind: sharemouse.EvWheel, WY: 1}, false, now)
	f.Key(sharemouse.Key{VK: 'A', Scan: 0x1E}, false, false, now)
	f.Key(sharemouse.Key{VK: 'A', Scan: 0x1E}, true, false, now)
	var seq []string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !slices.Contains(seq, "k:29:true") {
		for _, m := range p.drain(50 * time.Millisecond) {
			switch m["t"] {
			case "p":
				s := fmt.Sprintf("p%v", m["b"])
				if len(seq) == 0 || seq[len(seq)-1] != s {
					seq = append(seq, s)
				}
			case "w":
				seq = append(seq, fmt.Sprintf("w%v", m["dy"]))
			case "k":
				seq = append(seq, fmt.Sprintf("k:%v:%v", m["c"], m["up"]))
			}
		}
	}
	want := []string{"p0", "p1", "p0", "p2", "p0", "w1", "k:29:false", "k:29:true"}
	if !slices.Equal(seq, want) {
		t.Fatalf("lines %v, want %v", seq, want)
	}
	// Moves are merged: far fewer pointer lines than moves (20 moves, at most one line per 8 ms).
	p.mu.Lock()
	n := 0
	for _, l := range p.raw {
		if strings.Contains(l, `"t":"p"`) {
			n++
		}
	}
	p.mu.Unlock()
	if n > 15 {
		t.Errorf("%d pointer lines for 20 moves and 4 button changes", n)
	}
	// Leaving by Ctrl+Alt+Esc: keys held there are let go, the pointer hides, the phone's clipboard comes back.
	f.Key(sharemouse.Key{VK: 0xA0, Scan: 0x2A}, false, false, now) // Left Shift, held while leaving
	f.Key(sharemouse.Key{VK: sharemouse.VKLControl, Scan: 0x1D}, false, false, now)
	f.Key(sharemouse.Key{VK: sharemouse.VKLMenu, Scan: 0x38}, false, false, now)
	f.Key(sharemouse.Key{VK: sharemouse.VKEscape, Scan: 0x01}, false, false, now)
	rg.back(t)
	sawUp, sawH := false, false
	for _, m := range p.drain(300 * time.Millisecond) {
		if m["t"] == "k" && m["c"] == 59.0 && m["up"] == true {
			sawUp = true
		}
		if m["t"] == "h" {
			sawH = true
		}
		if m["t"] == "clipget" {
			p.reply(map[string]any{"t": "clip", "s": "from the phone"})
		}
	}
	if !sawUp || !sawH {
		t.Fatalf("leaving: shift up %v, hidden %v", sawUp, sawH)
	}
	waitUntil(t, func() bool { e.desk.mu.Lock(); defer e.desk.mu.Unlock(); return e.desk.clip == "from the phone" })

	// The phone stops answering pings: after 1.5 s the mouse comes back by itself.
	rg.cross(t)
	p.pong.Store(false)
	start := time.Now()
	rg.back(t)
	if el := time.Since(start); el < time.Second || el > 3*time.Second {
		t.Fatalf("came back after %v", el)
	}
	p.pong.Store(true)

	// A newer stream replaces the older: the old one ends, the mouse carries on with the new one.
	time.Sleep(sharemouse.Cooldown)
	rg.cross(t)
	p2 := openPhone(t, rg.url, rg.tok, true)
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the old stream didn't end")
	}
	f.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DX: -5, DY: 0}, false, time.Now())
	if l := p2.next(t, "p"); l == nil {
		t.Fatal("no pointer on the new stream")
	}
	time.Sleep(200 * time.Millisecond)
	if ph, _ := rg.where(); ph != sharemouse.Away {
		t.Fatal("the mouse came back when the stream was replaced")
	}

	// The phone says it can't be controlled now (busy): the mouse comes back.
	if c := p2.reply(map[string]any{"t": "busy", "why": "Orbithread is turned off on the phone"}); c != 200 {
		t.Fatalf("busy: %d", c)
	}
	rg.back(t)
	// A busy is a moment, not a state: the dashboard keeps saying what the report says (on), and the next push asks
	// the phone again; its good answer clears the busy and the push after that crosses.
	if st := rg.e.srv.smView().Devices[0]; st.State != "ready" || st.Why != "" {
		t.Fatalf("after busy %+v", st)
	}
	time.Sleep(sharemouse.Cooldown)
	rg.cross(t)
	rg.leave(t)

	// Orbit turned off on the phone (its report): offline, never a target; nothing crosses.
	d := *rg.dev.Load()
	d.Online, d.Off = false, true
	rg.dev.Store(&d)
	time.Sleep(ctrlBusyFor)
	rg.e.srv.shareKick()
	waitUntil(t, func() bool { return rg.e.srv.smView().Devices[0].State == "offline" })
	rg.at(sharemouse.Point{X: 300, Y: 600})
	time.Sleep(60 * time.Millisecond)
	rg.at(sharemouse.Point{X: 0, Y: 700})
	time.Sleep(300 * time.Millisecond)
	if ph, _ := rg.where(); ph == sharemouse.Away {
		t.Fatal("crossed to a phone where Orbithread is off")
	}
	// Control from your PC off (report on: false): "setup" because of the app.
	d2 := *rg.dev.Load()
	d2.Online, d2.Off, d2.Control = true, false, &model.Control{V: 1, On: false, Keys: "full"}
	rg.dev.Store(&d2)
	if st := rg.e.srv.smView().Devices[0]; st.State != "setup" || st.Why != "app" {
		t.Fatalf("control off %+v", st)
	}
	// Switching to Wireless debugging ends the stream and the app link.
	if w := e.req("PUT", "/api/phonecontrol", local, "s", `{"id":"ph1","via":"adb"}`); w.Code != 200 {
		t.Fatalf("switch: %d %s", w.Code, w.Body)
	}
	select {
	case <-p2.done:
	case <-time.After(3 * time.Second):
		t.Fatal("switching didn't end the stream")
	}
	if st := rg.e.srv.smView().Devices[0]; st.Via != "adb" || st.State != "setup" || st.Why != "adb" {
		t.Fatalf("after the switch %+v", st)
	}
}

// Merging in the stream's queue: moves with the same buttons collapse, a change of buttons keeps its order, at most
// one pointer line per 8 ms while only moves wait; keys never wait.
func TestCtrlConnMerge(t *testing.T) {
	c := newCtrlConn("x", time.Now())
	for i := range 50 {
		c.pointer(float64(i)/100, 0.5, 0)
	}
	c.pointer(0.6, 0.5, 1)
	c.pointer(0.7, 0.5, 1)
	c.pointer(0.8, 0.5, 0)
	now := time.Now()
	lines, wait := c.take(now)
	if wait != 0 || len(lines) != 3 || !strings.Contains(string(lines[0].b), `"x":0.4900`) || !strings.Contains(string(lines[1].b), `"x":0.7000`) {
		t.Fatalf("%d lines %v, wait %v", len(lines), lines, wait)
	}
	c.pointer(0.1, 0.1, 0)
	if lines, wait := c.take(now.Add(2 * time.Millisecond)); lines != nil || wait <= 0 || wait > ctrlMoveGap {
		t.Fatalf("a move within 8 ms: %v %v", lines, wait)
	}
	c.send([]byte(`{"t":"k","c":29,"up":false}`))
	if lines, wait := c.take(now.Add(3 * time.Millisecond)); len(lines) != 2 || wait != 0 {
		t.Fatalf("a key waited: %v %v", lines, wait)
	}
	for range ctrlQueueMax + 1 {
		c.send([]byte("{}"))
	}
	if !c.ended() {
		t.Fatal("a queue that never empties didn't end the stream")
	}
}

// No device limit: 40 devices, PCs and phones mixed, placed around both screens; the mouse goes to every one of them
// and comes back.
func TestShareMouseFortyDevices(t *testing.T) {
	oldPush, oldCool := sharemouse.PushTime, sharemouse.Cooldown
	sharemouse.PushTime, sharemouse.Cooldown = 20*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { sharemouse.PushTime, sharemouse.Cooldown = oldPush, oldCool })
	h := &fakeShareHost{}
	const n = 40
	type target struct {
		id    string
		phone bool
		url   string // a PC: its agent
		at    int
		edge  string
	}
	var targets []target
	var devsMu sync.Mutex
	var devs []model.Device
	useShareHost(t, h, func() []model.Device { devsMu.Lock(); defer devsMu.Unlock(); return slices.Clone(devs) })
	e := newEnv(t, nil)
	e.srv.opt.Client = http.DefaultClient
	var places []config.SharePlace
	phones := map[string]*fakePhone{}
	for i := range n {
		tg := target{id: fmt.Sprintf("dev%02d", i), phone: i%2 == 0, at: (i % 20) * 120, edge: "top"}
		if i >= 20 {
			tg.edge = "bottom"
		}
		if tg.phone {
			ip, tok := e.phoneAuth(t, tg.id)
			phones[tg.id] = openPhone(t, phoneSrv(t, e, ip), tok, true)
			devsMu.Lock()
			devs = append(devs, model.Device{ID: tg.id, Name: "Phone " + tg.id, Kind: "phone", OS: "android", Source: "report",
				Online: true, Control: &model.Control{V: 1, On: true, Keys: "full"}})
			devsMu.Unlock()
			e.srv.shareSetSize(tg.id, sharemouse.Size{W: 250, H: 250}) // a 100×100 tile
		} else {
			e.srv.shareSetSize(tg.id, sharemouse.Size{W: 96, H: 48}) // the other PC's fake desktop: a 96×48 tile
			b := newShareFeat(t, &fakeScreen{})
			tg.url = inServer(t, b, "lap1").URL
			host, port := splitURL(tg.url)
			e.cfg.Update(func(c *config.Config) error {
				c.Devices = append(c.Devices, config.Device{ID: tg.id, Name: "PC " + tg.id, Kind: "pc", NodeID: "n-" + tg.id, OutToken: "x"})
				return nil
			})
			devsMu.Lock()
			devs = append(devs, model.Device{ID: tg.id, Name: "PC " + tg.id, Kind: "pc", OS: "windows", Source: "agent", Agent: true,
				Online: true, Host: host, Port: port})
			devsMu.Unlock()
		}
		targets = append(targets, tg)
		places = append(places, config.SharePlace{ID: tg.id, Screen: 0, Edge: tg.edge, At: tg.at})
	}
	body, _ := json.Marshal(map[string]any{"places": places})
	if w := e.req("PUT", "/api/sharemouse", local, "s", string(body)); w.Code != 200 {
		t.Fatalf("arrangement of %d: %d %s", n, w.Code, w.Body)
	}
	if got := len(e.cfg.Get().ShareMouse.Places); got != n {
		t.Fatalf("stored %d places", got)
	}
	e.cfg.Update(func(c *config.Config) error { c.ShareMouse.On, c.ShareMouse.Clipboard = true, false; return nil })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.srv.watchShareMouse(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	st := e.srv.smState()
	waitUntil(t, func() bool {
		e.srv.shareKick()
		v := e.srv.smView()
		ready := 0
		for _, d := range v.Devices {
			if d.State == "ready" && d.Place != nil {
				ready++
			}
		}
		return ready == n
	})
	for _, tg := range targets {
		v := e.srv.smView()
		var pl *sharePlaceJSON
		var tile shareSizeJSON
		for _, d := range v.Devices {
			if d.ID == tg.id {
				pl, tile = d.Place, d.Tile
			}
		}
		y := 0
		if tg.edge == "bottom" {
			y = 1439
		}
		h.mu.Lock()
		h.pos = sharemouse.Point{X: 1200, Y: 700}
		h.mu.Unlock()
		time.Sleep(200 * time.Millisecond) // the edge watcher sees the pointer off the edge (it looks every 100 ms while away)
		h.mu.Lock()
		h.pos = sharemouse.Point{X: pl.At + tile.W/2, Y: y}
		h.mu.Unlock()
		deadline := time.Now().Add(5 * time.Second)
		for {
			ph, id := st.m.Where()
			if ph == sharemouse.Away && id == tg.id {
				break
			}
			if time.Now().After(deadline) {
				for _, d := range e.srv.smView().Devices {
					if d.ID == tg.id {
						t.Logf("%+v %+v", d, *d.Place)
					}
				}
				t.Fatalf("the mouse didn't go to %s (on %q, %v)", tg.id, id, ph)
			}
			time.Sleep(5 * time.Millisecond)
		}
		if tg.phone {
			phones[tg.id].next(t, "p")
		}
		st.m.Return(sharemouse.ByChord)
		if ph, _ := st.m.Where(); ph != sharemouse.Home {
			t.Fatalf("not back from %s", tg.id)
		}
		if tg.phone {
			phones[tg.id].next(t, "h")
		}
	}
	// Every link is its own: forty at once, keyed by device.
	st.mu.Lock()
	links := len(st.links)
	st.mu.Unlock()
	if links != n {
		t.Fatalf("%d links", links)
	}
}

func splitURL(u string) (string, int) {
	hp := strings.TrimPrefix(u, "http://")
	i := strings.LastIndex(hp, ":")
	var port int
	fmt.Sscanf(hp[i+1:], "%d", &port)
	return hp[:i], port
}

// ---- Phone screen through the Orbit app ----------------------------------------------------------------------

// appUpload streams a framed capture (config, key frame, frames every 20 ms) as the phone's upload for session.
func appUpload(ctx context.Context, url, tok, session string) error {
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		pkt := func(typ byte, b []byte) bool {
			if _, err := pw.Write(adbHeader(typ, len(b), time.Now().UnixMicro())); err != nil {
				return false
			}
			_, err := pw.Write(b)
			return err == nil
		}
		pw.Write([]byte(adb.FramedMagic))
		pkt(adb.PktConfig, append(append([]byte{0, 0, 0, 1}, testSPS(720, 1600)...), 0, 0, 0, 1, 0x68, 0xce, 0x38, 0x80))
		pkt(adb.PktKey, []byte{0, 0, 0, 1, 0x65, 0x88, 0x84, 0x21})
		for i := 0; ctx.Err() == nil; i++ {
			time.Sleep(20 * time.Millisecond)
			if !pkt(adb.PktFrame, []byte{0, 0, 0, 1, 0x41, 0x9a, byte(i + 1)}) {
				return
			}
		}
	}()
	req, _ := http.NewRequestWithContext(ctx, "POST", url+"/api/control/screen?session="+session, pr)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("upload: %d", resp.StatusCode)
	}
	return nil
}

func TestAppMirror(t *testing.T) {
	shortMirrorTimes(t)
	e := newEnv(t, nil)
	postReport(t, e, "android-1", &model.Control{V: 1, On: true, Keys: "full"}, false)
	ip, tok := e.phoneAuth(t, "android-1")
	url := phoneSrv(t, e, ip)
	p := openPhone(t, url, tok, true)
	// Sound and app windows stay with Wireless debugging.
	if w := e.req("GET", "/api/devices/android-1/mirror/audio", local, "s", ""); w.Code != 409 || !strings.Contains(w.Body.String(), "Wireless debugging") {
		t.Fatalf("audio: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/devices/android-1/mirror/stream?win=abcd&app=com.x.y", local, "s", ""); w.Code != 409 || !strings.Contains(w.Body.String(), "Wireless debugging") {
		t.Fatalf("window: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/devices/android-1/mirror/apps", local, "s", ""); w.Code != 409 {
		t.Fatalf("apps: %d %s", w.Code, w.Body)
	}
	// Nothing is answered until the phone's video arrives (a refusal before it is a 409).
	type opened struct {
		code int
		recs chan mrec
		stop func()
	}
	op := make(chan opened, 1)
	go func() { c, r, st := openMirror(t, e, "?kbps=4000&max=1920"); op <- opened{c, r, st} }()
	// The phone is asked: open, then the screen with a session (the longest side capped at Orbit capture's 1600).
	var scr *model.ControlScreen
	waitUntil(t, func() bool {
		for _, m := range e.inbox(t, "android-1") {
			var b model.ControlBody
			if m.Type == model.MsgControl && json.Unmarshal(m.Body, &b) == nil && b.Screen != nil {
				scr = b.Screen
			}
		}
		return scr != nil
	})
	if scr.Max != 1600 || scr.Kbps != 4000 || len(scr.Session) != 32 {
		t.Fatalf("screen %+v", scr)
	}
	select {
	case <-op:
		t.Fatal("answered before the phone's video")
	case <-time.After(200 * time.Millisecond):
	}
	uctx, ucancel := context.WithCancel(context.Background())
	defer ucancel()
	upErr := make(chan error, 1)
	go func() { upErr <- appUpload(uctx, url, tok, scr.Session) }()
	o := <-op
	recs, stop := o.recs, o.stop
	defer stop()
	if o.code != 200 {
		t.Fatalf("stream: %d", o.code)
	}
	var infos []map[string]any
	var c struct {
		Encoder string
		W, H    int
	}
	cfg := mirrorNext(t, recs, recConfig, &infos)
	if json.Unmarshal(cfg.body, &c) != nil || c.Encoder != "Orbithread capture" || c.W != 720 || c.H != 1600 {
		t.Fatalf("config %s", cfg.body)
	}
	if k := mirrorNext(t, recs, recFrame, &infos); k.flags&1 == 0 {
		t.Fatal("no key frame first")
	}
	mirrorNext(t, recs, recFrame, &infos)
	// Touch and keys are on once the control stream is open (the viewer waits for input: true).
	for !slices.ContainsFunc(infos, func(m map[string]any) bool { return m["input"] == true && m["fps"] == nil }) {
		mirrorNext(t, recs, recInfo, &infos)
	}
	// The session is single use.
	if w := e.req("POST", "/api/control/screen?session="+scr.Session, ip+":1", tok, adb.FramedMagic); w.Code != 404 {
		t.Fatalf("second upload: %d", w.Code)
	}
	// The viewer's input goes down the control stream.
	waitUntil(t, func() bool {
		w := e.req("POST", "/api/devices/android-1/mirror/input", local, "s",
			`{"events":[{"t":"down","x":0.5,"y":0.25},{"t":"up","x":0.5,"y":0.25},{"t":"key","k":"back"},{"t":"key","k":"enter"},{"t":"text","s":"hi \"there\""},{"t":"scroll","x":0.1,"y":0.2,"dy":-1}]}`)
		return w.Code == 200
	})
	got := []string{}
	for len(got) < 7 {
		m := p.drain(100 * time.Millisecond)
		for _, l := range m {
			b, _ := json.Marshal(l)
			got = append(got, string(b))
		}
		if len(m) == 0 {
			break
		}
	}
	want := []string{`{"a":"down","t":"touch","x":0.5,"y":0.25}`, `{"a":"up","t":"touch","x":0.5,"y":0.25}`, `{"k":"back","t":"key"}`,
		`{"c":66,"t":"k","up":false}`, `{"c":66,"t":"k","up":true}`, `{"s":"hi \"there\"","t":"text"}`, `{"dx":0,"dy":-1,"t":"w","x":0.1,"y":0.2}`}
	if !slices.Equal(got, want) {
		t.Fatalf("input lines\n%v\nwant\n%v", got, want)
	}
	// The viewer leaves: the phone is told to stop, the upload ends.
	stop()
	if l := p.next(t, "screenstop"); l == nil {
		t.Fatal("no screenstop")
	}
	select {
	case <-upErr:
	case <-time.After(5 * time.Second):
		t.Fatal("the upload didn't end with the viewer")
	}
}

// The phone refuses (Cancel on Android's prompt) or never starts: 409 with the sentence, no video.
func TestAppMirrorRefused(t *testing.T) {
	shortMirrorTimes(t)
	e := newEnv(t, nil)
	postReport(t, e, "android-1", &model.Control{V: 1, On: true, Keys: "text"}, false)
	ip, tok := e.phoneAuth(t, "android-1")
	p := openPhone(t, phoneSrv(t, e, ip), tok, true)
	res := make(chan *httptest.ResponseRecorder, 1)
	go func() { res <- e.req("GET", "/api/devices/android-1/mirror/stream", local, "s", "") }()
	waitUntil(t, func() bool { // asked for its screen
		for _, m := range e.inbox(t, "android-1") {
			var b model.ControlBody
			if m.Type == model.MsgControl && json.Unmarshal(m.Body, &b) == nil && b.Screen != nil {
				return true
			}
		}
		return false
	})
	if c := p.reply(map[string]any{"t": "error", "why": "the person tapped Cancel"}); c != 200 {
		t.Fatalf("reply %d", c)
	}
	select {
	case w := <-res:
		if w.Code != 409 || errorOf(t, w) != appScreenRefused {
			t.Fatalf("refused: %d %s", w.Code, w.Body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no answer after the refusal")
	}
	// No video in time: 409 with a sentence too.
	old := appScreenWait
	appScreenWait = 300 * time.Millisecond
	t.Cleanup(func() { appScreenWait = old })
	if w := e.req("GET", "/api/devices/android-1/mirror/stream", local, "s", ""); w.Code != 409 || errorOf(t, w) != appScreenNoStart {
		t.Fatalf("no start: %d %s", w.Code, w.Body)
	}
	// Control from your PC off: no stream at all, a sentence.
	postReport(t, e, "android-1", &model.Control{V: 1, On: false, Keys: "text"}, false)
	if w := e.req("GET", "/api/devices/android-1/mirror/stream", local, "s", ""); w.Code != 409 || !strings.Contains(w.Body.String(), "Control from your PC") {
		t.Fatalf("off: %d %s", w.Code, w.Body)
	}
}

// Unpairing a phone ends its open control stream at once, like its events and screen streams (perimeter-auth 2).
func TestControlStreamEndsOnUnpair(t *testing.T) {
	e := newEnv(t, nil)
	ip, tok := e.phoneAuth(t, "ph1")
	p := openPhone(t, phoneSrv(t, e, ip), tok, true)
	e.cfg.Update(func(c *config.Config) error {
		c.Devices = slices.DeleteFunc(c.Devices, func(d config.Device) bool { return d.ID == "ph1" })
		return nil
	})
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the stream of an unpaired phone stayed open")
	}
}
