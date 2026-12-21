// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/sharemouse"
)

var (
	needAX   = platform.ShareNeed{ID: "mac-accessibility", Text: "Allow Orbithread in Accessibility.", Action: "open"}
	needCopy = platform.ShareNeed{ID: "linux-input", Text: "Run this once.", Action: "copy", Command: "sudo true"}
)

// GET says how the mouse leaves and what must be allowed first (always an array); POST /api/sharemouse/fix opens the
// page of an "open" need of this PC only, for the dashboard on this PC only.
func TestShareMouseNeedsAPI(t *testing.T) {
	h := &fakeShareHost{}
	useShareHost(t, h, func() []model.Device { return nil })
	e := newEnv(t, nil)
	e.srv.smState()
	get := func() (smView, map[string]any) {
		w := e.req("GET", "/api/sharemouse", local, "s", "")
		var v smView
		var raw map[string]any
		json.Unmarshal(w.Body.Bytes(), &v)
		json.Unmarshal(w.Body.Bytes(), &raw)
		return v, raw
	}
	v, raw := get()
	if v.How != "edge" || v.Back != shareBackName() {
		t.Fatalf("view %+v", v)
	}
	if n, ok := raw["needs"].([]any); !ok || len(n) != 0 {
		t.Fatalf("needs not an empty array: %v", raw["needs"])
	}
	// What the system says now shows at once on GET (the page refetches on focus: back from System Settings).
	h.mu.Lock()
	h.how = platform.ShareHowKeys
	h.mu.Unlock()
	h.setNeeds(needAX, needCopy)
	v, raw = get()
	if v.How != "keys" || len(v.Needs) != 2 || v.Needs[0] != needAX || v.Needs[1] != needCopy {
		t.Fatalf("view %+v", v)
	}
	if n := raw["needs"].([]any)[1].(map[string]any); n["command"] != "sudo true" || n["action"] != "copy" {
		t.Fatalf("json %v", n)
	}
	fix := func(peer, body string) (int, string) {
		w := e.req("POST", "/api/sharemouse/fix", peer, "s", body)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		msg, _ := m["error"].(string)
		return w.Code, msg
	}
	for _, body := range []string{`{"id":"mac-input-monitoring"}`, `{"id":"linux-input"}`, `{"id":""}`, `{`} {
		if code, msg := fix(local, body); code != 400 || msg == "" {
			t.Errorf("%s: %d %q", body, code, msg)
		}
	}
	if w := e.req("POST", "/api/sharemouse/fix", tsPeer, testKey, `{"id":"mac-accessibility"}`); w.Code != 403 {
		t.Fatalf("a paired device opened a settings page: %d", w.Code)
	}
	if code, msg := fix(local, `{"id":"mac-accessibility"}`); code != 200 {
		t.Fatalf("fix %d %s", code, msg)
	}
	h.mu.Lock()
	h.fixErr = context.Canceled
	h.mu.Unlock()
	if code, msg := fix(local, `{"id":"mac-accessibility"}`); code != 400 || !strings.Contains(msg, "settings") {
		t.Fatalf("fix error %d %s", code, msg)
	}
	h.mu.Lock()
	fixed := strings.Join(h.fixed, ",")
	h.mu.Unlock()
	if fixed != "mac-accessibility,mac-accessibility" {
		t.Fatalf("fixed %s", fixed)
	}
	// On a Mac the back key is written as its keyboard says it.
	old := shareGOOS
	shareGOOS = "darwin"
	t.Cleanup(func() { shareGOOS = old })
	if v, _ = get(); v.Back != "Control+Option+Esc" {
		t.Fatalf("back %q", v.Back)
	}
}

// The needs changing sends the "sharemouse" event; the poll asks the system only while the feature is on or the
// dashboard is open.
func TestShareMouseNeedsEvent(t *testing.T) {
	h := &fakeShareHost{}
	useShareHost(t, h, func() []model.Device { return nil })
	e := newEnv(t, nil)
	e.srv.smState()
	sub := e.srv.events.subscribe(&auth.Peer{Local: true})
	defer e.srv.events.unsubscribe(sub)
	e.srv.shareNeedsRead()
	drain := func() (n int) {
		for {
			select {
			case ev := <-sub.ch:
				if ev.Type == "sharemouse" {
					n++
				}
			case <-time.After(150 * time.Millisecond):
				return
			}
		}
	}
	drain()
	h.setNeeds(needAX)
	e.srv.shareNeedsRead()
	if drain() != 1 {
		t.Fatal("no event when a need came")
	}
	e.srv.shareNeedsRead()
	if drain() != 0 {
		t.Fatal("an event without a change")
	}
	h.setNeeds()
	e.srv.shareNeedsRead()
	if drain() != 1 || e.srv.shareNeedsBlock() != "" {
		t.Fatal("no event when the need went")
	}
	// The dashboard closed and the feature off: the poll asks nothing.
	e.srv.events.unsubscribe(sub)
	h.setNeeds(needAX)
	nst := &e.srv.smState().needs
	nst.mu.Lock()
	nst.at = time.Time{}
	nst.mu.Unlock()
	e.srv.shareNeedsPoll()
	if e.srv.shareNeedsBlock() != "" {
		t.Fatal("polled with the feature off and no dashboard")
	}
	e.cfg.Update(func(c *config.Config) error { c.ShareMouse.On = true; return nil })
	e.srv.shareNeedsPoll()
	if e.srv.shareNeedsBlock() != shareByNeeds {
		t.Fatal("not polled with the feature on")
	}
}

// --demo shows what this kind of system needs; "Open settings" there takes the need away.
func TestShareMouseNeedsDemo(t *testing.T) {
	old := shareGOOS
	shareGOOS = "darwin"
	t.Cleanup(func() { shareGOOS = old })
	useShareHost(t, &fakeShareHost{}, func() []model.Device { return nil })
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Demo = true })
	v := e.srv.smView()
	if len(v.Needs) != 2 || v.Back != "Ctrl+Alt+Esc" { // the demo dashboard is worded as Windows
		t.Fatalf("demo %+v", v)
	}
	if w := e.req("POST", "/api/sharemouse/fix", local, "s", `{"id":"mac-accessibility"}`); w.Code != 200 {
		t.Fatalf("fix %d", w.Code)
	}
	if v = e.srv.smView(); len(v.Needs) != 1 || v.Needs[0].ID != "mac-input-monitoring" {
		t.Fatalf("after fix %+v", v.Needs)
	}
}

// The one guard: while something must still be allowed, the pointer pushed against the stretch that leads to another
// PC stays here (nothing is captured); once it's allowed, the same push crosses.
func TestShareMouseNeedsKeepTheMouseHome(t *testing.T) {
	h := &fakeShareHost{}
	h.setNeeds(needAX)
	var bURL atomic.Pointer[string]
	bURL.Store(new(string))
	useShareHost(t, h, func() []model.Device {
		host, port, _ := net.SplitHostPort(strings.TrimPrefix(*bURL.Load(), "http://"))
		p, _ := strconv.Atoi(port)
		return []model.Device{{ID: "lap1", Name: "Laptop", Kind: "laptop", OS: "windows", Source: "agent", Agent: true, Online: true, Host: host, Port: p}}
	})
	b := newShareFeat(t, &fakeScreen{})
	u := inServer(t, b, "lap1").URL
	bURL.Store(&u)
	a := newShareFeat(t, &fakeScreen{})
	a.srv.opt.Client = http.DefaultClient
	a.cfg.Update(func(c *config.Config) error {
		c.ShareMouse.On, c.ShareMouse.Clipboard = true, false
		c.ShareMouse.Places = []config.SharePlace{{ID: "lap1", Screen: 0, Edge: "top", At: 200}}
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
		return st.running && len(st.current) == 1
	})
	waitUntil(t, func() bool { l, _ := st.links["lap1"].(*pcLink); return l != nil && l.state() == "ready" })
	h.mu.Lock()
	h.pos = sharemouse.Point{X: 220, Y: 0}
	h.mu.Unlock()
	time.Sleep(600 * time.Millisecond) // four times the push it takes to cross
	if ph, _ := st.m.Where(); ph != sharemouse.Home || h.captures != 0 {
		t.Fatalf("crossed with a need left: %v, %d captures", ph, h.captures)
	}
	h.setNeeds()
	a.srv.shareNeedsRead() // as the 5 s poll or the page's GET would
	h.mu.Lock()
	h.pos = sharemouse.Point{X: 230, Y: 0}
	h.mu.Unlock()
	waitUntil(t, func() bool { ph, id := st.m.Where(); return ph == sharemouse.Away && id == "lap1" })
}

// shareBackName is the back key the view should name on this system (macOS words it Control+Option+Esc).
func shareBackName() string {
	if shareGOOS == "darwin" {
		return shareBackMac
	}
	return ShareBack
}
