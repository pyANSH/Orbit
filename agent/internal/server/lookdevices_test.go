// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/registry"
	"orbit/internal/tailscale"
)

const (
	podsID   = "acc:bt:AABBCCDDEEFF"
	podsPath = "/api/look/device/acc%3Abt%3AAABBCCDDEEFF"
)

// podsEnv is a PC with a pair of headphones and a mouse; now is its clock.
func podsEnv(t *testing.T, now *time.Time, mod func(*Options, *registry.Options)) *env {
	e := newEnv(t, func(o *Options, r *registry.Options) {
		o.Now, r.Now = func() time.Time { return *now }, func() time.Time { return *now }
		r.Accessories = func(context.Context) []model.Accessory {
			return []model.Accessory{{ID: "bt:AABBCCDDEEFF", Name: "Quiet Pair", Kind: "headphones", Connected: true},
				{ID: "bt:112233445566", Name: "Desk Mouse", Kind: "mouse"}}
		}
		if mod != nil {
			mod(o, r)
		}
	})
	e.reg.RefreshAccessories(t.Context())
	return e
}

func (e *env) lookFiles() int {
	des, _ := os.ReadDir(e.srv.lookDir())
	return len(des)
}

func lookPNG(c color.NRGBA) string { return pngOf(flatImage(40, 20, c, true)) }

var (
	red   = color.NRGBA{200, 30, 30, 255}
	green = color.NRGBA{30, 200, 30, 255}
	blue  = color.NRGBA{30, 30, 200, 255}
)

func TestDeviceLook(t *testing.T) {
	now := t0()
	e := podsEnv(t, &now, nil)
	e.reg.AddReport(model.Report{ID: "phone1", Name: "Pocket", Kind: "phone"})
	if d, _ := e.reg.Device(podsID); d.Look != nil {
		t.Fatalf("a look nobody chose: %+v", d.Look)
	}
	if !e.srv.look().Devices {
		t.Error("this PC doesn't say it keeps looks of devices")
	}
	if l := lookAnswer(t, e.req("PUT", podsPath, tsPeer, testKey, `{"form":"airPodsMax"}`)); l != (model.Look{Form: "airPodsMax", At: model.LookTime(now)}) {
		t.Errorf("form: %+v", l)
	}
	l := lookAnswer(t, e.req("PUT", podsPath+"/picture", local, "session", lookPNG(red)))
	if l.Form != "airPodsMax" || l.Picture == "" || l.At != model.LookTime(now.Add(time.Millisecond)) { // later, though the clock stood still
		t.Errorf("picture: %+v", l)
	}
	w := e.req("GET", podsPath+"/picture", tsPeer, testKey, "")
	if w.Code != 200 || w.Header().Get("ETag") != `"`+l.Picture+`"` || w.Header().Get("Content-Type") != "image/png" {
		t.Errorf("read: %d %v", w.Code, w.Header())
	}
	if w := e.ifNone(podsPath+"/picture", `"`+l.Picture+`"`); w.Code != 304 {
		t.Errorf("same id: %d", w.Code)
	}
	if d, _ := e.reg.Device(podsID); d.Look == nil || *d.Look != l || e.reg.SelfStatus().Looks[podsID] != l {
		t.Errorf("not in the list or the status: %+v", d.Look)
	}
	now = now.Add(time.Hour)
	lookAnswer(t, e.req("PUT", podsPath, tsPeer, testKey, `{"form":""}`))
	if l := lookAnswer(t, e.req("DELETE", podsPath+"/picture", tsPeer, testKey, "")); l.Form != "" || l.Picture != "" || l.At < model.LookTime(now) {
		t.Errorf("set back: %+v", l)
	}
	if w := e.req("GET", podsPath+"/picture", tsPeer, testKey, ""); w.Code != 404 || e.lookFiles() != 0 {
		t.Errorf("still there: %d", w.Code)
	}

	for _, c := range []struct {
		method, path, body string
		code               int
	}{
		{"PUT", podsPath, `{"form":"laptop"}`, 400},
		{"PUT", podsPath, `{}`, 400},
		{"PUT", "/api/look/device/phone1", `{"form":"phone"}`, 400},
		{"PUT", "/api/look/device/phone1/picture", lookPNG(red), 200},
		{"PUT", "/api/look/device/self1", `{"form":"mouse"}`, 400},
		{"PUT", "/api/look/device/self1/picture", lookPNG(red), 400},
		{"PUT", "/api/look/device/nobody", `{"form":""}`, 404},
		{"DELETE", "/api/look/device/nobody/picture", "", 404},
		{"PUT", podsPath + "/picture", strings.Repeat("x", lookPictureMax+1), 413},
		{"PUT", podsPath + "/picture", "<svg/>", 400},
	} {
		if w := e.req(c.method, c.path, tsPeer, testKey, c.body); w.Code != c.code {
			t.Errorf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	e.setPerm("peer1", auth.PermFiles, auth.Deny)
	if w := e.req("PUT", podsPath, tsPeer, testKey, `{"form":"mouse"}`); w.Code != 403 {
		t.Errorf("without files: %d", w.Code)
	}
}

// A picture stays as long as anything names it: this PC's own look or a device's.
func TestLookPicturesKept(t *testing.T) {
	now := t0()
	e := podsEnv(t, &now, nil)
	put := func(path string, c color.NRGBA) {
		t.Helper()
		lookAnswer(t, e.req("PUT", path+"/picture", tsPeer, testKey, lookPNG(c)))
	}
	files := func(want int) {
		t.Helper()
		if n := e.lookFiles(); n != want {
			t.Errorf("%d pictures, want %d", n, want)
		}
	}
	const mouse = "/api/look/device/acc:bt:112233445566"
	put("/api/look", red)
	put(podsPath, red) // the same one
	put(mouse, green)
	files(2)
	e.req("DELETE", "/api/look/picture", tsPeer, testKey, "")
	files(2)
	if w := e.req("GET", podsPath+"/picture", tsPeer, testKey, ""); w.Code != 200 {
		t.Errorf("the device's picture went with the PC's: %d", w.Code)
	}
	put(podsPath, blue)
	files(2)
	e.req("DELETE", mouse+"/picture", tsPeer, testKey, "")
	files(1)
}

// lookPeer makes b poll h as its paired PC "pcA" at 100.64.0.3, which sees b come from 100.64.0.2.
func lookPeer(t *testing.T, now *time.Time, h http.Handler) *env {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "100.64.0.2:5555"
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}}}
	t.Cleanup(client.CloseIdleConnections)
	b := newEnv(t, func(o *Options, r *registry.Options) {
		o.Now, r.Now = func() time.Time { return *now }, func() time.Time { return *now }
		o.Client, r.Client = client, client
		r.Tailscale = func(context.Context) (*tailscale.Status, error) {
			return &tailscale.Status{SelfLogin: testLogin, Self: tailscale.Node{UserID: 1, IPs: []string{"100.64.0.2"}},
				Peers: []tailscale.Node{{ID: "a", HostName: "a", IPs: []string{"100.64.0.3"}, IPv4: "100.64.0.3", Online: true, UserID: 1}}}, nil
		}
	})
	b.pairAgent(t, "pcA", "100.64.0.3", 47800, testKey)
	return b
}

// pollLooks polls the paired PC once and waits for what it takes from it.
func (e *env) pollLooks(t *testing.T) {
	t.Helper()
	e.reg.RefreshNow(t.Context())
	p := &e.srv.lookSt().peers
	waitFor(t, "the looks taken", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.taking) == 0 })
}

// The newer entry wins on both PCs, with its picture, and an unchanged one is neither fetched nor saved again.
func TestLooksBetweenPCs(t *testing.T) {
	now := t0()
	a := podsEnv(t, &now, nil)
	a.cfg.Update(func(c *config.Config) error {
		c.ID = "pcA"
		c.Devices = append(c.Devices, config.Device{ID: "pcB", Name: "B", Kind: "pc", NodeID: testNode("100.64.0.2"),
			TokenHash: auth.HashToken(testKey), Perms: allAllow(), Host: "100.64.0.2"})
		return nil
	})
	fetched := 0
	var mu sync.Mutex
	b := lookPeer(t, &now, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/picture") {
			mu.Lock()
			fetched++
			mu.Unlock()
		}
		a.srv.Handler().ServeHTTP(w, r)
	}))
	lookAnswer(t, a.req("PUT", podsPath, local, "session", `{"form":"headphones"}`))
	first := lookAnswer(t, a.req("PUT", podsPath+"/picture", local, "session", lookPNG(red)))
	b.pollLooks(t)
	if l := b.cfg.Get().Looks[podsID].Look(); l != first { // no loss in a PNG: the same picture, so the same id
		t.Fatalf("taken: %+v, want %+v", l, first)
	}
	if d, ok := b.reg.Device(podsID); !ok || d.Look == nil || d.Look.Picture != first.Picture {
		t.Errorf("in B's list: %+v", d.Look)
	}
	if w := b.req("GET", podsPath+"/picture", tsPeer, testKey, ""); w.Code != 200 {
		t.Errorf("B's copy: %d", w.Code)
	}
	saves := 0
	b.cfg.Watch(func(_, _ config.Config) { saves++ })
	b.pollLooks(t)
	b.pollLooks(t)
	if mu.Lock(); fetched != 1 || saves != 0 {
		t.Errorf("unchanged, but %d fetches and %d saves", fetched, saves)
	}
	mu.Unlock()

	// changed on B: A's older one doesn't come back
	now = now.Add(time.Minute)
	mine := lookAnswer(t, b.req("DELETE", podsPath+"/picture", local, "session", ""))
	b.pollLooks(t)
	if l := b.cfg.Get().Looks[podsID].Look(); l != mine || b.lookFiles() != 0 {
		t.Errorf("the older one came back: %+v", l)
	}
	// and set back on A later: B follows
	now = now.Add(time.Minute)
	lookAnswer(t, a.req("DELETE", podsPath+"/picture", local, "session", ""))
	back := lookAnswer(t, a.req("PUT", podsPath, local, "session", `{"form":""}`))
	b.pollLooks(t)
	if l := b.cfg.Get().Looks[podsID].Look(); l != back {
		t.Errorf("set back: %+v, want %+v", l, back)
	}
	// a PC that may not touch files here changes nothing
	b.setPerm("pcA", auth.PermFiles, auth.Deny)
	now = now.Add(time.Minute)
	a.req("PUT", podsPath, local, "session", `{"form":"speaker"}`)
	b.pollLooks(t)
	if l := b.cfg.Get().Looks[podsID].Look(); l != back {
		t.Errorf("taken from a PC without files: %+v", l)
	}
}

// Whatever a PC sends, its good entries come through, the bad ones don't, and a bad picture isn't fetched each time.
func TestLooksBadPeer(t *testing.T) {
	now := t0()
	at := model.LookTime(now)
	good := lookPNG(green)
	pictures := map[string]string{"acc:good": good, "acc:notimage": "<html>", "acc:huge": strings.Repeat("x", lookPictureMax+1), "acc:other": good}
	looks := map[string]any{
		"acc:form": map[string]any{"form": "mouse", "at": at},
		"acc:a":    map[string]any{"form": "laptop", "at": at}, "acc:b": map[string]any{"form": "mouse", "at": "yesterday"},
		"acc:c": map[string]any{"form": 7, "at": at}, "acc:d": "x", "acc:e\n": map[string]any{"form": "mouse", "at": at},
		"phone1": map[string]any{"form": "phone", "at": at}, strings.Repeat("a", 500): map[string]any{"at": at},
		"self1":     map[string]any{"at": at}, // B itself
		"pcA":       map[string]any{"at": at},
		"acc:..":    map[string]any{"picture": "../../config.json", "at": at},
		"acc:other": map[string]any{"picture": "an older id", "at": at},
		"acc:later": map[string]any{"form": "tag", "at": "2099-01-01T00:00:00Z"},
	}
	for _, id := range []string{"acc:good", "acc:notimage", "acc:huge", "acc:gone"} {
		looks[id] = map[string]any{"picture": "p1", "at": at}
	}
	var mu sync.Mutex
	asked := map[string]int{}
	b := lookPeer(t, &now, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch id, ok := strings.CutPrefix(r.URL.Path, "/api/look/device/"); {
		case ok:
			id = strings.TrimSuffix(id, "/picture")
			mu.Lock()
			asked[id]++
			mu.Unlock()
			if pictures[id] == "" {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("ETag", `"p1"`)
			io.WriteString(w, pictures[id])
		case r.URL.Path == "/api/ping":
			json.NewEncoder(w).Encode(model.Ping{App: model.App, Proto: model.ProtoVersion, ID: "pcA", Name: "A", Kind: "pc"})
		default:
			json.NewEncoder(w).Encode(map[string]any{"id": "pcA", "name": "A", "kind": "pc", "looks": looks})
		}
	}))
	b.pollLooks(t)
	b.pollLooks(t)
	c := b.cfg.Get()
	if len(c.Looks) != 3 || c.Looks["acc:form"].Form != "mouse" || c.Looks["acc:later"].At != at || c.Looks["acc:good"].Picture == "" || b.lookFiles() != 1 {
		t.Fatalf("kept: %+v, %d pictures", c.Looks, b.lookFiles())
	}
	if d, ok := b.reg.Device("pcA"); !ok || !d.Online {
		t.Error("the PC itself is gone from the list")
	}
	mu.Lock()
	n := len(asked)
	for id, times := range asked {
		if times != 1 {
			t.Errorf("%s asked for %d times", id, times)
		}
	}
	mu.Unlock()
	now = now.Add(lookRetry + time.Second)
	b.pollLooks(t)
	mu.Lock()
	defer mu.Unlock()
	if asked["acc:gone"] != 2 || asked["acc:good"] != 1 || len(asked) != n {
		t.Errorf("after the wait: %v", asked)
	}
}

func TestTakenLook(t *testing.T) {
	now := t0()
	at := func(d time.Duration) string { return model.LookTime(now.Add(d)) }
	c := config.Config{ID: "self", Looks: map[string]config.DeviceLook{"acc:x": {Form: "mouse", At: at(0)}}}
	take := func(id string, d time.Duration) (config.DeviceLook, bool) {
		return takenLook(c, id, model.Look{Form: "tag", At: at(d)}, now)
	}
	if _, ok := take("acc:x", 0); ok {
		t.Error("the same time isn't newer")
	}
	if l, ok := take("acc:x", time.Second); !ok || l.At != at(time.Second) {
		t.Errorf("newer: %+v %v", l, ok)
	}
	// a clock a day ahead: taken once, as of now, and a later change here stays
	l, ok := take("acc:x", 24*time.Hour)
	if !ok || l.At != at(time.Millisecond) || l.Future != at(24*time.Hour) {
		t.Fatalf("ahead: %+v %v", l, ok)
	}
	c.Looks["acc:x"] = l.Changed(now.Add(time.Second))
	for _, later := range []time.Duration{time.Minute, 24 * time.Hour} {
		if _, ok := takenLook(c, "acc:x", model.Look{At: at(24 * time.Hour)}, now.Add(later)); ok {
			t.Errorf("the same entry again after %v", later)
		}
	}
	// a full store takes only what is newer than its oldest
	for i := range model.MaxLooks {
		c.SetLook(fmt.Sprintf("acc:%03d", i), config.DeviceLook{At: at(time.Duration(i+1) * time.Millisecond)})
	}
	if len(c.Looks) != model.MaxLooks {
		t.Fatalf("%d entries", len(c.Looks))
	}
	if _, ok := take("acc:new", 0); ok {
		t.Error("one older than all is taken, and would go at once")
	}
	if _, ok := take("acc:new", time.Second); !ok {
		t.Error("a newer one isn't taken")
	}
}

func TestDeviceLookAgent(t *testing.T) {
	now := t0()
	e := podsEnv(t, &now, nil)
	tok := linkTokenPrefix + strings.Repeat("a", 43)
	e.cfg.Update(func(c *config.Config) error { c.AgentLink = &config.AgentLink{Token: auth.HashToken(tok)}; return nil })
	path := strings.Replace(podsPath, "/api/", "/api/x/v1/", 1)
	if l := lookAnswer(t, e.xreq("PUT", path+"/picture", tok, lookPNG(red), "X-Orbit-Extension", "1")); l.Picture == "" {
		t.Errorf("picture: %+v", l)
	}
	var list struct{ Devices []lookDeviceView }
	w := e.xreq("GET", "/api/x/v1/look/devices", tok, "", "X-Orbit-Extension", "1")
	json.Unmarshal(w.Body.Bytes(), &list)
	found := false
	for _, d := range list.Devices {
		found = found || d.ID == podsID && d.Name == "Quiet Pair" && d.Look != nil && !d.PC
	}
	if !found || !list.Devices[0].Self || !list.Devices[0].PC {
		t.Errorf("list: %s", w.Body)
	}
	for _, p := range []string{"GET /api/x/v1/look/devices", "PUT /api/x/v1/look/device/{id}/picture"} {
		if raRoute(p) {
			t.Errorf("%s is open to agents on other machines", p)
		}
	}
}

func TestPhoneWallpaper(t *testing.T) {
	now := t0()
	a := podsEnv(t, &now, nil)
	a.reg.AddReport(model.Report{ID: "phone1", Name: "Phone", Kind: "phone"})
	const path = "/api/look/device/phone1"
	for _, p := range []string{podsPath, "/api/look/device/self1"} {
		for _, method := range []string{"PUT", "GET", "DELETE"} {
			if w := a.req(method, p+"/wallpaper", local, "session", lookPNG(red)); w.Code != 400 {
				t.Errorf("%s %s: %d", method, p, w.Code)
			}
		}
	}
	first := lookAnswer(t, a.req("PUT", path+"/picture", local, "session", lookPNG(red)))
	l := lookAnswer(t, a.req("PUT", path+"/wallpaper", tsPeer, testKey, lookPNG(green)))
	if l.Wallpaper == "" || l.Picture != first.Picture || l.WallpaperAt != l.At || l.At <= first.At {
		t.Fatalf("wallpaper: %+v", l)
	}
	w := a.req("GET", path+"/wallpaper", tsPeer, testKey, "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || a.ifNone(path+"/wallpaper", w.Header().Get("ETag")).Code != 304 {
		t.Errorf("GET: %d %v", w.Code, w.Header())
	}
	if w := a.req("PUT", path+"/wallpaper", local, "session", "bad"); w.Code != 400 {
		t.Errorf("bad picture: %d", w.Code)
	}
	a.cfg.Update(func(c *config.Config) error {
		c.ID = "pcA"
		c.Devices = append(c.Devices, config.Device{ID: "pcB", Name: "B", Kind: "pc", NodeID: testNode("100.64.0.2"), TokenHash: auth.HashToken(testKey), Perms: allAllow(), Host: "100.64.0.2"})
		return nil
	})
	b := lookPeer(t, &now, a.srv.Handler())
	b.pollLooks(t)
	if got := b.cfg.Get().Looks["phone1"]; got.Wallpaper == "" || got.Picture == "" || got.WallpaperAt != l.WallpaperAt {
		t.Fatalf("copy: %+v", got)
	}
	removed := lookAnswer(t, a.req("DELETE", path+"/wallpaper", local, "session", ""))
	b.pollLooks(t)
	if removed.WallpaperAt <= l.WallpaperAt || b.cfg.Get().Looks["phone1"].Wallpaper != "" || a.lookFiles() != 1 || b.lookFiles() != 1 {
		t.Error("removing a wallpaper must leave just the picture on both PCs")
	}
}

func TestTakenLookOlderPC(t *testing.T) {
	now := t0()
	at := func(n int) string { return model.LookTime(now.Add(time.Duration(n) * time.Second)) }
	c := config.Config{Looks: map[string]config.DeviceLook{"ph": {At: at(1), Wallpaper: "a1", WallpaperAt: at(1)}}}
	legacy := model.Look{Picture: "b1", At: at(3)}
	l, ok := takenLook(c, "ph", legacy, now)
	if !ok || l.Wallpaper != "a1" || l.Picture != "b1" {
		t.Fatalf("old peer wiped wallpaper: %+v", l)
	}
	c.SetLook("ph", l)
	newerWall := model.Look{At: at(2), Wallpaper: "a2", WallpaperAt: at(2)}
	l, ok = takenLook(c, "ph", newerWall, now)
	if !ok || l.At != at(3) || l.Picture != "b1" || l.Wallpaper != "a2" {
		t.Fatalf("lost update through old peer: %+v", l)
	}
	c.SetLook("ph", l)
	if _, ok := takenLook(c, "ph", legacy, now); ok {
		t.Error("took the same change again")
	}
}

func TestLookPCRelay(t *testing.T) {
	now := t0()
	var calls atomic.Int32
	b := lookPeer(t, &now, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/ping":
			json.NewEncoder(w).Encode(model.Ping{App: model.App, Proto: model.ProtoVersion, ID: "pcA", Name: "A", Kind: "pc"})
		case "/api/look/picture", "/api/look/wallpaper":
			calls.Add(1)
			w.Header().Set("ETag", `"pc1"`)
			io.WriteString(w, lookPNG(red))
		default:
			io.WriteString(w, `{"id":"pcA","name":"A","kind":"pc","look":{"picture":"pc1","wallpaper":"other","form":"mini"}}`)
		}
	}))
	b.pollLooks(t)
	const path = "/api/look/pc/pcA/picture?v=pc1"
	if w := b.req("GET", path, tsPeer, testKey, ""); w.Code != 403 {
		t.Fatalf("not local: %d", w.Code)
	}
	for _, p := range []string{path + "x", "/api/look/pc/pcA/wallpaper?v=pc1", "/api/look/pc/pcA/bad?v=pc1"} {
		if w := b.req("GET", p, local, "session", ""); w.Code != 404 {
			t.Errorf("unexpected image: %d", w.Code)
		}
	}
	for range 2 {
		if w := b.req("GET", path, local, "session", ""); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("relay: %d %v", w.Code, w.Header())
		}
	}
	if calls.Load() != 1 {
		t.Errorf("sent %d requests", calls.Load())
	}
	if w := b.req("GET", "/api/look/pc/pcA/wallpaper?v=other", local, "session", ""); w.Code != 502 {
		t.Errorf("accepted wrong ETag: %d", w.Code)
	}
	b.cfg.Update(func(c *config.Config) error { c.Privacy.Off = true; return nil })
	if w := b.req("GET", path, local, "session", ""); w.Code == 200 {
		t.Error("paused")
	}
	b.cfg.Update(func(c *config.Config) error { c.Privacy.Off = false; c.Devices = nil; return nil })
	if w := b.req("GET", path, local, "session", ""); w.Code == 200 {
		t.Error("unpaired")
	}
	if _, err := os.Stat(b.srv.pcImageFile("pcA", "picture", "pc1")); !os.IsNotExist(err) {
		t.Error("left a copy after unpairing")
	}
}
