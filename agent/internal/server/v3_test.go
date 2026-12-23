// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

// sseEvent is one parsed Server-Sent Event; comment lines arrive as type ":".
type sseEvent struct {
	typ  string
	data string
}

// readSSE parses the stream into ch until it ends.
func readSSE(body *bufio.Reader, ch chan<- sseEvent) {
	defer close(ch)
	var ev sseEvent
	for {
		line, err := body.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, ":"):
			ch <- sseEvent{typ: ":", data: strings.TrimSpace(line[1:])}
		case strings.HasPrefix(line, "event: "):
			ev.typ = line[len("event: "):]
		case strings.HasPrefix(line, "data: "):
			ev.data = line[len("data: "):]
		case line == "" && ev.typ != "":
			ch <- ev
			ev = sseEvent{}
		}
	}
}

// next waits for the next event of type typ (others are skipped).
func next(t *testing.T, ch <-chan sseEvent, typ string) sseEvent {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("stream ended waiting for %q", typ)
			}
			if ev.typ == typ {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %q event", typ)
		}
	}
}

// openEvents opens GET /api/events on srv as the dashboard session (loopback, cookie).
func openEvents(t *testing.T, e *env, srv *httptest.Server) <-chan sseEvent {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
	req.Host = "127.0.0.1:47800"
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: e.session()})
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("events: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	ch := make(chan sseEvent, 256)
	go readSSE(bufio.NewReader(resp.Body), ch)
	return ch
}

func fastEvents(t *testing.T) {
	ka, every := eventKeepAlive, devicesEvery
	eventKeepAlive, devicesEvery = 50*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { eventKeepAlive, devicesEvery = ka, every })
}

// The stream (docs/V3-API.md 1): hello first, then published events, keep-alive comments, and it outlives the
// server's WriteTimeout and ReadTimeout.
func TestEventStream(t *testing.T) {
	fastEvents(t)
	e := newEnv(t, nil)
	srv := httptest.NewUnstartedServer(e.srv.Handler())
	srv.Config.WriteTimeout, srv.Config.ReadTimeout = 150*time.Millisecond, 150*time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close) // after the stream's own cleanups (LIFO)

	ch := openEvents(t, e, srv)
	var hello struct {
		Devices []model.Device `json:"devices"`
		Config  configEvent    `json:"config"`
		Now     time.Time      `json:"now"`
	}
	if err := json.Unmarshal([]byte(next(t, ch, "hello").data), &hello); err != nil {
		t.Fatal(err)
	}
	if _, ok := find(hello.Devices, "self1"); !ok || !hello.Config.Labs.Screen || !hello.Config.Modules.Calls || hello.Now.IsZero() {
		t.Fatalf("hello %+v", hello)
	}
	if next(t, ch, ":").data != "keep-alive" {
		t.Fatal("keep-alive")
	}
	time.Sleep(400 * time.Millisecond) // well past both timeouts
	e.srv.events.Publish("test", map[string]int{"n": 1})
	if ev := next(t, ch, "test"); ev.data != `{"n":1}` {
		t.Fatalf("published %q", ev.data)
	}
	if e.srv.events.Subscribers() != 1 {
		t.Fatalf("subscribers %d", e.srv.events.Subscribers())
	}
}

// The home network transport wraps the writer (refusalWriter) and speaks TLS: the stream must still flush and
// ignore the WriteTimeout there.
func TestEventStreamWrappedTLS(t *testing.T) {
	fastEvents(t)
	e := newEnv(t, nil)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(auth.WithPeer(r.Context(), &auth.Peer{DeviceID: "ph", Name: "Phone", Kind: "phone", Perms: allAllow()}))
		e.srv.getEvents(&refusalWriter{ResponseWriter: w, m: &connMark{}}, r)
	})
	srv := httptest.NewUnstartedServer(h)
	srv.Config.WriteTimeout, srv.Config.ReadTimeout = 150*time.Millisecond, 150*time.Millisecond
	srv.StartTLS()
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
	resp, err := srv.Client().Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("%v %v", resp, err)
	}
	defer resp.Body.Close()
	ch := make(chan sseEvent, 64)
	go readSSE(bufio.NewReader(resp.Body), ch)
	var hello map[string]json.RawMessage
	json.Unmarshal([]byte(next(t, ch, "hello").data), &hello)
	if strings.Contains(string(hello["devices"]), `"trust"`) {
		t.Error("a phone's hello shows trust levels")
	}
	time.Sleep(400 * time.Millisecond)
	e.srv.events.Publish("test", 1)
	next(t, ch, "test")
}

// A subscriber that doesn't read loses its oldest events; publishers never wait for it.
func TestEventSlowConsumer(t *testing.T) {
	var h eventHub
	sub := h.subscribe(nil)
	done := make(chan struct{})
	go func() {
		for i := range 10 * eventBuffer {
			h.Publish("n", i)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on a full subscriber")
	}
	if len(sub.ch) != eventBuffer {
		t.Fatalf("buffered %d", len(sub.ch))
	}
	first := <-sub.ch
	for len(sub.ch) > 1 {
		<-sub.ch
	}
	if last := <-sub.ch; first.Data.(int) != 9*eventBuffer || last.Data.(int) != 10*eventBuffer-1 {
		t.Fatalf("kept %v … %v, want the newest", first.Data, last.Data)
	}
	h.unsubscribe(sub)
	h.Publish("n", 0) // nobody listening: fine
	var nilHub *eventHub
	nilHub.Publish("n", 0)
}

// Local-only and per-permission events.
func TestEventFilters(t *testing.T) {
	var h eventHub
	local := h.subscribe(&auth.Peer{Local: true})
	phone := h.subscribe(&auth.Peer{DeviceID: "ph", Perms: map[string]auth.Decision{auth.PermNotify: auth.Allow}})
	pc := h.subscribe(&auth.Peer{DeviceID: "pc", Perms: map[string]auth.Decision{auth.PermNotify: auth.Ask}})
	h.PublishLocal("level", 0.5)
	h.PublishPerm("notify", auth.PermNotify, "n")
	if len(local.ch) != 2 || len(phone.ch) != 1 || len(pc.ch) != 0 {
		t.Fatalf("local %d phone %d pc %d", len(local.ch), len(phone.ch), len(pc.ch))
	}
}

func listen(t *testing.T, e *env, p *auth.Peer) *eventSub {
	sub := e.srv.events.subscribe(p)
	t.Cleanup(func() { e.srv.events.unsubscribe(sub) })
	return sub
}

// waitEvent waits for an event of type typ on sub.
func waitEvent(t *testing.T, sub *eventSub, typ string) Event {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-sub.ch:
			if ev.Type == typ {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %q event", typ)
		}
	}
}

func noEvent(t *testing.T, sub *eventSub, typ string, wait time.Duration) {
	t.Helper()
	deadline := time.After(wait)
	for {
		select {
		case ev := <-sub.ch:
			if ev.Type == typ {
				t.Fatalf("unexpected %q event: %+v", typ, ev.Data)
			}
		case <-deadline:
			return
		}
	}
}

// "devices" goes out when something changed, coalesced, only when the list differs; trust only to the local
// session.
func TestDevicesEvents(t *testing.T) {
	fastEvents(t)
	e := newEnv(t, nil)
	e.pair(t, "ph1", "phone", "100.64.1.9")
	dash := listen(t, e, &auth.Peer{Local: true})
	remote := listen(t, e, &auth.Peer{DeviceID: "peer1", Kind: "pc", Perms: allAllow()})

	e.reg.AddReport(model.Report{ID: "ph1", Name: "S24", Kind: "phone", Battery: &model.Battery{Level: 50}})
	devs := waitEvent(t, dash, "devices").Data.(devicesEvent).Devices
	ph, ok := find(devs, "ph1")
	if !ok || ph.Battery.Level != 50 || ph.Trust != auth.TrustCustom || ph.Primary != "ring" {
		t.Fatalf("local devices: %+v", ph)
	}
	if ph, _ := find(waitEvent(t, remote, "devices").Data.(devicesEvent).Devices, "ph1"); ph.Trust != "" {
		t.Fatalf("a paired PC sees trust %q", ph.Trust)
	}
	// the same state again: nothing
	e.reg.AddReport(model.Report{ID: "ph1", Name: "S24", Kind: "phone", Battery: &model.Battery{Level: 50}})
	noEvent(t, dash, "devices", 100*time.Millisecond)
	// several changes in one window: one event with the last state
	for lvl := 60; lvl <= 64; lvl++ {
		e.reg.AddReport(model.Report{ID: "ph1", Name: "S24", Kind: "phone", Battery: &model.Battery{Level: lvl}})
	}
	ph, _ = find(waitEvent(t, dash, "devices").Data.(devicesEvent).Devices, "ph1")
	if ph.Battery.Level != 64 {
		t.Fatalf("coalesced level %d", ph.Battery.Level)
	}
	noEvent(t, dash, "devices", 100*time.Millisecond)

	// a config edit (rename) shows up too, and trust follows PATCH /api/paired
	e.req("PATCH", "/api/devices/ph1", local, "session", `{"name":"Pocket"}`)
	if ph, _ := find(waitEvent(t, dash, "devices").Data.(devicesEvent).Devices, "ph1"); ph.Name != "Pocket" {
		t.Fatalf("rename: %+v", ph)
	}
	if w := e.req("PATCH", "/api/paired/ph1", local, "session", `{"trust":"control"}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"trust":"control"`) {
		t.Fatalf("patch trust: %d %s", w.Code, w.Body)
	}
	if ph, _ := find(waitEvent(t, dash, "devices").Data.(devicesEvent).Devices, "ph1"); ph.Trust != auth.TrustControl {
		t.Fatalf("trust after patch: %q", ph.Trust)
	}
}

// "location" is enforced wherever the device list or this PC's status goes out: a device without it gets no
// position of a phone, of this laptop or of an accessory (PROTOCOL 19.5).
func TestLocationNeedsPermission(t *testing.T) {
	fastEvents(t)
	fix := &model.Location{Lat: 48.2, Lon: 16.37, Source: "gps", Time: time.Now()}
	e := newEnv(t, func(_ *Options, r *registry.Options) {
		r.Location = func(context.Context) (*model.Location, error) { return fix, nil }
	})
	e.cfg.Update(func(c *config.Config) error { c.Kind, c.Location = "laptop", true; return nil })
	e.reg.RefreshLocation(context.Background())
	e.pair(t, "ph1", "phone", "100.64.1.9")
	report := func(lvl int) {
		e.reg.AddReport(model.Report{ID: "ph1", Name: "S24", Kind: "phone", Battery: &model.Battery{Level: lvl}, Location: fix})
	}
	report(50)
	located := func(devs []model.Device) bool {
		ph, ok := find(devs, "ph1")
		if !ok {
			t.Fatal("no phone in the list")
		}
		return ph.Location != nil
	}
	snapFor := func(p *auth.Peer) []model.Device {
		snap := map[string]any{}
		r := httptest.NewRequest("GET", "/", nil)
		r = r.WithContext(auth.WithPeer(r.Context(), p))
		for _, f := range snapshotParts {
			f(e.srv, r, snap)
		}
		return snap["devices"].([]model.Device)
	}
	denied := allAllow()
	denied[auth.PermLocation] = auth.Deny
	status := func(remote, key string) model.Status {
		var st model.Status
		if w := e.req("GET", "/api/status", remote, key, ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil {
			t.Fatalf("status: %d %s", w.Code, w.Body)
		}
		return st
	}

	// allowed (the default) and the local session: positions are there
	if !located(devicesOf(t, e.req("GET", "/api/devices", tsPeer, testKey, ""))) || status(tsPeer, testKey).Location == nil {
		t.Fatal("a device with location allowed sees no position")
	}
	if !located(snapFor(&auth.Peer{DeviceID: "peer1", Kind: "pc", Perms: allAllow()})) {
		t.Fatal("hello snapshot without a position for an allowed device")
	}
	// "ask" is not a yes here: nothing prompts for a list
	for _, d := range []auth.Decision{auth.Deny, auth.Ask} {
		e.setPerm("peer1", auth.PermLocation, d)
		if located(devicesOf(t, e.req("GET", "/api/devices", tsPeer, testKey, ""))) {
			t.Errorf("location=%s: GET /api/devices shows the phone's position", d)
		}
		if status(tsPeer, testKey).Location != nil {
			t.Errorf("location=%s: GET /api/status shows this PC's position", d)
		}
	}
	if located(snapFor(&auth.Peer{DeviceID: "peer1", Kind: "pc", Perms: denied})) {
		t.Error("hello snapshot shows a position to a device without location")
	}
	if !located(devicesOf(t, e.req("GET", "/api/devices", local, "session", ""))) || status(local, "session").Location == nil {
		t.Error("the dashboard lost positions")
	}

	// the live "devices" event is cut per subscriber
	dash := listen(t, e, &auth.Peer{Local: true})
	allowed := listen(t, e, &auth.Peer{DeviceID: "pc2", Kind: "pc", Perms: allAllow()})
	blind := listen(t, e, &auth.Peer{DeviceID: "peer1", Kind: "pc", Perms: denied})
	report(60)
	if !located(waitEvent(t, dash, "devices").Data.(devicesEvent).Devices) ||
		!located(waitEvent(t, allowed, "devices").Data.(devicesEvent).Devices) {
		t.Error("devices event without a position for the dashboard or an allowed device")
	}
	if located(waitEvent(t, blind, "devices").Data.(devicesEvent).Devices) {
		t.Error("devices event shows a position to a device without location")
	}
}

// Fields that move on their own don't count as changes; a seek does.
func TestDevicesFingerprint(t *testing.T) {
	t0 := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	dev := func(at time.Time, pos int64, latency int) []model.Device {
		return []model.Device{{ID: "a", UpdatedAt: at, LastSeen: &at, Network: &model.Network{LatencyMs: latency},
			Media: &model.Media{State: model.MediaPlaying, At: at, PositionMs: pos}}}
	}
	a := devicesFingerprint(dev(t0, 10_000, 5))
	if b := devicesFingerprint(dev(t0.Add(3*time.Second), 13_000, 40)); string(a) != string(b) {
		t.Fatal("playing on / polling changed the fingerprint")
	}
	if b := devicesFingerprint(dev(t0, 60_000, 5)); string(a) == string(b) {
		t.Fatal("a seek didn't")
	}
}

// Action lifecycle (docs/V3-API.md 2).
func TestActionEvents(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	e := newEnv(t, nil)
	sub := listen(t, e, &auth.Peer{Local: true})
	action := func() model.ActionEvent { return waitEvent(t, sub, "action").Data.(model.ActionEvent) }

	w := e.req("POST", "/api/action", tsPeer, testKey, `{"action":"mute","actionId":"a-1"}`)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if ev := action(); ev.State != model.ActionPending || ev.ActionID != "a-1" || ev.Device != "self1" || ev.Action != "mute" {
		t.Fatalf("pending %+v", ev)
	}
	if ev := action(); ev.State != model.ActionDone || ev.Message != "Toggled mute on Desk" || ev.UndoUntil != nil {
		t.Fatalf("done %+v", ev)
	}

	// delayed shutdown: done says until when cancel undoes it
	before := time.Now()
	e.req("POST", "/api/devices/self1/action", local, "session", `{"action":"shutdown","delaySec":10,"actionId":"b"}`)
	action()
	if ev := action(); ev.State != model.ActionDone || ev.UndoUntil == nil || ev.UndoUntil.Before(before.Add(9*time.Second)) {
		t.Fatalf("delayed %+v", ev)
	}

	// refused by the route: failed with its error
	e.req("POST", "/api/devices/nope/action", local, "session", `{"action":"sleep","actionId":"c"}`)
	action()
	if ev := action(); ev.State != model.ActionFailed || ev.Error != "unknown device" || ev.Device != "nope" {
		t.Fatalf("failed %+v", ev)
	}

	// answered, then failed when it ran (deferred 300 ms)
	e.clock.fire()
	e.exec.err = errors.New("access denied")
	e.req("POST", "/api/action", local, "session", `{"action":"lock","actionId":"d"}`)
	action()
	if ev := action(); ev.State != model.ActionDone {
		t.Fatalf("lock answered %+v", ev)
	}
	e.clock.fire()
	if ev := action(); ev.State != model.ActionFailed || ev.ActionID != "d" || ev.Error != "access denied" {
		t.Fatalf("lock failed later %+v", ev)
	}

	// without an id: still published; a malformed id is refused before anything runs
	e.exec.err = nil
	e.req("POST", "/api/action", local, "session", `{"action":"mute"}`)
	if ev := action(); ev.ActionID != "" || ev.State != model.ActionPending {
		t.Fatalf("no id %+v", ev)
	}
	n := len(e.exec.got())
	for _, id := range []string{"has space", "ü", strings.Repeat("x", 65), "a/b"} {
		body, _ := json.Marshal(model.ActionRequest{Action: "mute", ActionID: id})
		if w := e.req("POST", "/api/action", local, "session", string(body)); w.Code != 400 {
			t.Errorf("actionId %q: %d", id, w.Code)
		}
	}
	if len(e.exec.got()) != n {
		t.Fatalf("ran with a bad id: %v", e.exec.got()[n:])
	}
	// a permission refusal answers 403 and publishes nothing
	e.setPerm("peer1", auth.PermPower, auth.Deny)
	for len(sub.ch) > 0 {
		<-sub.ch
	}
	if w := e.req("POST", "/api/action", tsPeer, testKey, `{"action":"lock","actionId":"e"}`); w.Code != 403 {
		t.Fatalf("denied %d", w.Code)
	}
	noEvent(t, sub, "action", 50*time.Millisecond)
}

// Relayed actions report the target agent's answer.
func TestActionEventsRelayed(t *testing.T) {
	const out = "out-token-for-lap1-0123456789abcdefghijkl"
	var gotID string
	port, _ := fakeRemote(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ping":
			json.NewEncoder(w).Encode(model.Ping{App: "orbit", ID: "lap1", Name: "Laptop"})
		case "/api/status":
			json.NewEncoder(w).Encode(model.Status{ID: "lap1", Name: "Laptop", Actions: []string{"sleep", "lock"}})
		case "/api/action":
			var req model.ActionRequest
			json.NewDecoder(r.Body).Decode(&req)
			gotID = req.ActionID
			if req.Action == "lock" {
				json.NewEncoder(w).Encode(model.ActionResult{OK: true, Action: "lock", Message: "Laptop is locked"})
				return
			}
			w.WriteHeader(501)
			w.Write([]byte(`{"error":"not supported on this machine"}`))
		}
	})
	e := newEnv(t, onTailnet(port))
	e.pairAgent(t, "lap1", "127.0.0.1", port, out)
	e.reg.RefreshNow(context.Background())
	sub := listen(t, e, &auth.Peer{Local: true})
	action := func() model.ActionEvent { return waitEvent(t, sub, "action").Data.(model.ActionEvent) }

	e.req("POST", "/api/devices/lap1/action", local, "session", `{"action":"lock","actionId":"r1"}`)
	action()
	if ev := action(); ev.State != model.ActionDone || ev.Message != "Laptop is locked" || ev.Device != "lap1" || gotID != "r1" {
		t.Fatalf("relayed done %+v (remote got id %q)", ev, gotID)
	}
	e.req("POST", "/api/devices/lap1/action", local, "session", `{"action":"sleep","actionId":"r2"}`)
	action()
	if ev := action(); ev.State != model.ActionFailed || ev.Error != "not supported on this machine" {
		t.Fatalf("relayed failed %+v", ev)
	}
}

// Config (docs/V3-API.md 5): labs, modules and lanAuto through PUT /api/config, the "config" event, and what
// they switch off.
func TestLabsAndModules(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	e := newEnv(t, nil)
	sub := listen(t, e, &auth.Peer{DeviceID: "peer1", Kind: "pc", Perms: allAllow()})
	put := func(body string) config.Config {
		t.Helper()
		w := e.req("PUT", "/api/config", local, "session", body)
		var c config.Config
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil {
			t.Fatalf("put %s: %d %s", body, w.Code, w.Body)
		}
		return c
	}

	c := put(`{"labs":{"screen":false},"modules":{"calls":false}}`)
	if c.Labs.Screen || c.Modules.Calls || !c.Modules.Notifications || !c.Modules.Remote {
		t.Fatalf("after put: %+v %+v", c.Labs, c.Modules)
	}
	if ev := waitEvent(t, sub, "config").Data.(configEvent); ev.Labs.Screen || ev.Modules.Calls || !ev.Modules.Remote {
		t.Fatalf("config event %+v", ev)
	}
	// screen: 404 everywhere (after authentication), no action, no cap
	for _, path := range []string{"/api/screen/info", "/api/devices/x/screen/info", "/api/screen/shares"} {
		if w := e.req("GET", path, local, "session", ""); w.Code != 404 {
			t.Errorf("%s with labs.screen off: %d", path, w.Code)
		}
	}
	if w := e.req("GET", "/api/screen/info", tsPeer, testKey, ""); w.Code != 404 {
		t.Errorf("paired PC with labs.screen off: %d", w.Code)
	}
	if w := e.req("POST", "/api/screen/session", tsPeer, testKey, `{}`); w.Code != 404 {
		t.Errorf("session: %d", w.Code)
	}
	if w := e.req("GET", "/api/screen/info", tsPeer, "", ""); w.Code != 401 {
		t.Errorf("unauthenticated: %d (auth first)", w.Code)
	}
	if slices.Contains(SupportedActions(e.cfg.Get(), false, false), model.ActScreen) {
		t.Error("screen action listed")
	}
	// modules: 403 "module off"
	for _, path := range []string{"/api/calls", "/api/contacts/ph1"} {
		if w := e.req("GET", path, tsPeer, testKey, ""); w.Code != 403 || errorOf(t, w) != "module off" {
			t.Errorf("%s with calls off: %d %s", path, w.Code, w.Body)
		}
	}
	if w := e.req("GET", "/api/sms/ph1", tsPeer, testKey, ""); w.Code == 403 && errorOf(t, w) == "module off" {
		t.Error("sms needs only one of calls / notifications")
	}
	put(`{"modules":{"notifications":false}}`)
	for _, path := range []string{"/api/notifications", "/api/sms/ph1"} {
		if w := e.req("GET", path, tsPeer, testKey, ""); w.Code != 403 || errorOf(t, w) != "module off" {
			t.Errorf("%s with notifications off: %d %s", path, w.Code, w.Body)
		}
	}
	// a phone's notification is dropped (accepted) while the module is off
	e.pair(t, "ph1", "phone", "100.64.1.9")
	e.srv.handle(model.Msg{ID: "m1", Type: model.MsgNotification, From: "ph1", Body: json.RawMessage(`{"key":"k","title":"t"}`)})
	if len(e.srv.feed) != 0 {
		t.Fatal("notification kept with the module off")
	}
	put(`{"modules":{"notifications":true}}`)
	notify := listen(t, e, &auth.Peer{DeviceID: "peer1", Kind: "pc", Perms: allAllow()})
	e.srv.handle(model.Msg{ID: "m2", Type: model.MsgNotification, From: "ph1", Body: json.RawMessage(`{"key":"k","title":"t"}`)})
	if it := waitEvent(t, notify, "notify").Data.(model.FeedItem); it.Key != "k" || it.From != "ph1" {
		t.Fatalf("notify %+v", it)
	}
	// labs back on: routes and the action come back
	put(`{"labs":{"screen":true},"screen":true}`)
	if w := e.req("GET", "/api/screen/info", tsPeer, testKey, ""); w.Code == 404 {
		t.Error("screen still 404")
	}
	if !slices.Contains(SupportedActions(e.cfg.Get(), false, false), model.ActScreen) {
		t.Error("screen action missing")
	}
	if c := put(`{"lanAuto":false}`); c.LANAuto || c.Modules.Calls || !c.Labs.Screen {
		t.Fatalf("lanAuto put changed others: %+v", c)
	}
}

// lanAuto (the Home network switch, default on): the home network transport runs with or without Tailscale
// (5.1 home first); it still serves only on confirmed networks (syncLAN).
func TestLANAuto(t *testing.T) {
	var ips []netip.Addr
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.TailscaleIPs = func() []netip.Addr { return ips } })
	c := e.cfg.Get()
	c.LANAuto = true
	if !e.srv.lanOn(c) {
		t.Error("no Tailscale + lanAuto: off")
	}
	ips = []netip.Addr{netip.MustParseAddr("100.64.0.1")}
	if !e.srv.lanOn(c) {
		t.Error("with Tailscale: home network off")
	}
	c.LAN.Enabled = true
	if !e.srv.lanOn(c) {
		t.Error("switched on: off")
	}
	c.LAN.Enabled, c.LANAuto, ips = false, false, nil
	if e.srv.lanOn(c) {
		t.Error("lanAuto off: on")
	}
}

// GET /api/paired shows trust; PATCH takes a level (and only a level).
func TestPairedTrust(t *testing.T) {
	e := newEnv(t, nil)
	e.pair(t, "ph1", "phone", "100.64.1.9")
	if w := e.req("PATCH", "/api/paired/ph1", local, "session", `{"trust":"ask"}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	d, _ := e.cfg.Get().Device("ph1")
	if !maps.Equal(d.Perms, auth.TrustPerms(auth.TrustAsk, "phone")) {
		t.Fatalf("perms %v", d.Perms)
	}
	// a level, then one permission on top: custom
	w := e.req("PATCH", "/api/paired/ph1", local, "session", `{"trust":"full","perms":{"files":"deny"}}`)
	if !strings.Contains(w.Body.String(), `"trust":"custom"`) {
		t.Fatalf("custom: %s", w.Body)
	}
	for _, bad := range []string{`{"trust":"custom"}`, `{"trust":"FULL"}`, `{"trust":""}`} {
		if w := e.req("PATCH", "/api/paired/ph1", local, "session", bad); w.Code != 400 {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	w = e.req("GET", "/api/paired", local, "session", "")
	var out struct {
		Devices []struct{ ID, Trust string }
		Trust   []string
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	// peer1 (the test PC) allows every permission: it reads as "everything"
	if len(out.Devices) != 2 || out.Devices[0].Trust != auth.TrustAll || out.Devices[1].Trust != auth.TrustCustom ||
		!slices.Equal(out.Trust, auth.TrustLevels) {
		t.Fatalf("paired %s", w.Body)
	}
	// devices: trust for the dashboard only
	e.reg.AddReport(model.Report{ID: "ph1", Name: "S24", Kind: "phone"})
	if d, _ := find(devicesOf(t, e.req("GET", "/api/devices", local, "session", "")), "ph1"); d.Trust != auth.TrustCustom {
		t.Errorf("local session trust %q", d.Trust)
	}
	if d, ok := find(devicesOf(t, e.req("GET", "/api/devices", tsPeer, testKey, "")), "ph1"); !ok || d.Trust != "" {
		t.Errorf("paired PC sees trust %q", d.Trust)
	}
}

func devicesOf(t *testing.T, w *httptest.ResponseRecorder) []model.Device {
	t.Helper()
	var r model.DevicesResponse
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil {
		t.Fatalf("devices: %d %s", w.Code, w.Body)
	}
	return r.Devices
}

// lanAuto never raises the firewall's UAC prompt by itself: the dashboard is asked first (lanPrompt), and only
// POST /api/connections/lan/allow brings the transport up.
func TestLANAutoAsksFirst(t *testing.T) {
	fw := 0
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.TailscaleIPs = func() []netip.Addr { return nil }
		o.LANNets = func() []platform.LANNet { return []platform.LANNet{lanNet("Home", "wifi", "192.168.1.20/24")} }
		o.LANFirewall = func(int) error { fw++; return nil }
		o.Listen = func(string, string) (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }
		o.ListenRFCOMM = func(string, string) (net.Listener, error) { return nil, errors.New("no Bluetooth adapter") }
	})
	defer e.srv.stopAlt(context.Background())
	sub := listen(t, e, &auth.Peer{Local: true})
	e.cfg.Update(func(c *config.Config) error {
		c.LANAuto, c.LAN = true, config.LAN{Port: 17801, Networks: []string{"Home"}}
		return nil
	})
	for range 3 {
		e.srv.syncAlt()
	}
	if fw != 0 || lanInfo(e) != nil || !e.srv.lanPrompt() {
		t.Fatalf("asked unprompted: fw=%d prompt=%v", fw, e.srv.lanPrompt())
	}
	for {
		if ev := waitEvent(t, sub, "config").Data.(configEvent); ev.LANPrompt {
			break
		}
	}
	w := e.req("GET", "/api/connections", local, "session", "")
	if !strings.Contains(w.Body.String(), `"prompt":true`) || !strings.Contains(w.Body.String(), `"auto":true`) {
		t.Fatalf("connections %s", w.Body)
	}
	if w := e.req("POST", "/api/connections/lan/allow", tsPeer, testKey, ""); w.Code != 403 {
		t.Fatalf("allow from another device: %d", w.Code)
	}
	if w := e.req("POST", "/api/connections/lan/allow", local, "session", ""); w.Code != 200 {
		t.Fatalf("allow: %d %s", w.Code, w.Body)
	}
	e.srv.syncAlt()
	if fw != 1 || lanInfo(e) == nil || e.srv.lanPrompt() {
		t.Fatalf("after allow: fw=%d prompt=%v", fw, e.srv.lanPrompt())
	}
	// a later PUT of "lan" keeps the user's OK
	e.req("PUT", "/api/config", local, "session", `{"lan":{"enabled":false,"port":17801,"networks":["Home"]}}`)
	if !e.cfg.Get().LAN.Allowed {
		t.Fatal("PUT lan dropped allowed")
	}
}

// The clipboard listener runs only while clipboard sync (or the clipboard history, PROTOCOL 27) is on.
func TestClipWatchFollowsSync(t *testing.T) {
	d := &watchDesk{fakeDesktop: &fakeDesktop{}}
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Desktop = d })
	e.cfg.Update(func(c *config.Config) error { c.ClipHistoryOff = true; return nil })
	e.srv.startClipWatch()
	if d.watching() {
		t.Fatal("watching with sync off")
	}
	e.cfg.Update(func(c *config.Config) error { c.ClipboardSync = true; return nil })
	if !d.watching() {
		t.Fatal("not watching with sync on")
	}
	e.cfg.Update(func(c *config.Config) error { c.ClipboardSync = false; return nil })
	if d.watching() || d.started != 1 {
		t.Fatalf("still watching after sync off (started %d)", d.started)
	}
	e.cfg.Update(func(c *config.Config) error { c.ClipboardSync = true; return nil })
	e.srv.stopClipWatch()
	if d.watching() || d.started != 2 {
		t.Fatalf("after shutdown: watching %v started %d", d.watching(), d.started)
	}
	// The history alone keeps it running (its setting is changed through PUT /api/clips/settings).
	e.cfg.Update(func(c *config.Config) error { c.ClipboardSync, c.ClipHistoryOff = false, false; return nil })
	e.srv.startClipWatch()
	if !d.watching() {
		t.Fatal("not watching with the history on")
	}
	e.srv.stopClipWatch()
}

type watchDesk struct {
	*fakeDesktop
	started, stopped int
}

func (d *watchDesk) WatchClipboard(func()) (func(), error) {
	d.started++
	return func() { d.stopped++ }, nil
}

func (d *watchDesk) watching() bool { return d.started > d.stopped }
