// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/pushrelay"
)

// What this PC sends one iPhone (a link, a text, a file, find my phone) is pushed to it too; broadcasts, rings for
// headphones, folder files and messages from other devices are not.
func TestIOSPushMessages(t *testing.T) {
	oldHTTP := pushLocalHTTP
	pushLocalHTTP = true
	t.Cleanup(func() { pushLocalHTTP = oldHTTP })
	e := vaultEnv(t, nil)
	ptok := e.pair(t, "iph", "phone", "100.64.1.9")
	pair, _ := pushrelay.NewPairKey()
	box, _ := pushrelay.NewBoxKey()
	relay := newFakeRelay(t, pair.Public().(ed25519.PublicKey))
	b64 := base64.RawURLEncoding.EncodeToString
	reg := `{"relay":"` + relay.srv.URL + `","key":"` + b64(pair.Seed()) + `","box":"` + b64(box.PublicKey().Bytes()) + `"}`
	link := func() {
		e.srv.send(e.srv.newMsg(model.MsgShare, "iph", model.ShareBody{Kind: "url", URL: "https://example.com/a"}))
	}

	// Labs switch off: no target, nothing pushed
	link()
	relay.none(t)
	if w := e.req("PUT", "/api/config", local, testKey, `{"labs":{"iosPush":true}}`); w.Code != 200 {
		t.Fatalf("labs: %d", w.Code)
	}
	if w := e.req("PUT", "/api/push", "100.64.1.9:5000", ptok, reg); w.Code != 200 {
		t.Fatalf("register: %d %s", w.Code, w.Body)
	}
	to := pushrelay.ToOfSeed(pair.Seed())
	open := func() pushrelay.Message {
		t.Helper()
		p := relay.wait(t)
		if p.Kind != "alert" || p.TTL != int(pushMsgTTL/time.Second) {
			t.Fatalf("push: %+v", p)
		}
		pt, err := pushrelay.Open(box, "alert", to, p.Box)
		if err != nil {
			t.Fatal(err)
		}
		var m pushrelay.Message
		json.Unmarshal(pt, &m)
		if m.V != 1 || m.PC != "self1" || m.PCName != "Desk" || m.Expires <= m.Sent {
			t.Fatalf("message: %+v", m)
		}
		return m
	}
	link()
	if m := open(); m.Kind != "link" || m.Body != "https://example.com/a" {
		t.Fatalf("link: %+v", m)
	}
	e.srv.send(e.srv.newMsg(model.MsgShare, "iph", model.ShareBody{Kind: "text", Text: "milk, eggs"}))
	if m := open(); m.Kind != "text" || m.Body != "milk, eggs" {
		t.Fatalf("text: %+v", m)
	}
	e.srv.send(e.srv.newMsg(model.MsgShare, "iph", model.ShareBody{Kind: "file", Name: "a.pdf", Size: 3, FileID: "f1"}))
	if m := open(); m.Kind != "file" || m.Body != "a.pdf" {
		t.Fatalf("file: %+v", m)
	}
	e.srv.send(e.srv.newMsg(model.MsgRing, "iph", model.RingBody{}))
	if m := open(); m.Kind != "ring" {
		t.Fatalf("ring: %+v", m)
	}
	for _, m := range []model.Msg{
		e.srv.newMsg(model.MsgShare, model.MsgToAll, model.ShareBody{Kind: "url", URL: "https://example.com"}),
		e.srv.newMsg(model.MsgRing, "iph", model.RingBody{Target: "buds"}),
		e.srv.newMsg(model.MsgShare, "iph", model.ShareBody{Kind: "file", Name: "b.txt", Folder: "docs", Rel: "docs/b.txt"}),
		e.srv.newMsg(model.MsgClipboard, "iph", model.ClipboardBody{Text: "x"}),
	} {
		e.srv.send(m)
	}
	other := e.srv.newMsg(model.MsgShare, "iph", model.ShareBody{Kind: "url", URL: "https://example.com"})
	other.From = "someone"
	e.srv.deliver(other, true)
	relay.none(t)
}

func TestIOSPushOptIn(t *testing.T) {
	old := pushLocalHTTP
	pushLocalHTTP = true
	t.Cleanup(func() { pushLocalHTTP = old })
	e := vaultEnv(t, nil)
	tok := e.pair(t, "iph", "phone", "100.64.1.9")
	e.phone(t, "android")
	e.reg.AddReport(model.Report{ID: "iph", OS: "ios", Kind: "phone"})
	e.cfg.Update(func(c *config.Config) error {
		c.Labs.IOSPush = true
		c.Modules.Notifications = true
		return nil
	})
	pair, _ := pushrelay.NewPairKey()
	box, _ := pushrelay.NewBoxKey()
	relay := newFakeRelay(t, pair.Public().(ed25519.PublicKey))
	b64 := base64.RawURLEncoding.EncodeToString
	register := func(kinds ...string) {
		b, _ := json.Marshal(map[string]any{"relay": relay.srv.URL, "key": b64(pair.Seed()), "box": b64(box.PublicKey().Bytes()), "kinds": kinds})
		if w := e.req("PUT", "/api/push", "100.64.1.9:5000", tok, string(b)); w.Code != 200 {
			t.Fatalf("register: %d", w.Code)
		}
	}
	check := func(m model.Msg, kind string) {
		t.Helper()
		e.srv.msgPush(m)
		p := relay.wait(t)
		if p.Kind != "alert" || p.TTL != int(inboxTTL/time.Second) {
			t.Fatalf("bad envelope: %+v", p)
		}
		raw, err := pushrelay.Open(box, p.Kind, pushrelay.ToOfSeed(pair.Seed()), p.Box)
		var got pushrelay.Message
		if err != nil || json.Unmarshal(raw, &got) != nil || got.Kind != kind || got.ID != m.ID || got.PC != e.cfg.ID() || got.Title != "" || got.Body != "" || got.PCName != "" {
			t.Fatalf("unexpected private notice: %+v (%v)", got, err)
		}
	}
	alert := func() model.Msg {
		return e.srv.newMsg(model.MsgAlert, "*", model.AlertBody{Title: "private", Text: "secret"})
	}
	note := e.srv.newMsg(model.MsgAlert, "iph", model.AlertBody{Title: "private", Kind: model.AlertApp, App: "name"})
	lb := e.srv.newMsg(model.MsgLeftBehindAlert, "*", model.LeftBehindAlertBody{ID: "buds", On: true, Item: "Headphones", Place: "private"})
	lb.From = "android"
	register()
	e.srv.msgPush(alert())
	e.srv.msgPush(note)
	e.srv.msgPush(lb)
	relay.none(t)
	register("alert")
	e.srv.msgPush(note)
	e.srv.msgPush(lb)
	relay.none(t)
	for range 3 {
		check(alert(), "alert")
	}
	register("alert", "notification", "left_behind")
	e.srv.msgPush(alert())
	e.srv.msgPush(e.srv.newMsg(model.MsgLeftBehindAlert, "*", model.LeftBehindAlertBody{ID: "buds", On: false}))
	mirror := e.srv.newMsg(model.MsgNotification, "*", model.NotificationBody{Key: "key"})
	mirror.From = "android"
	e.srv.msgPush(mirror)
	relay.none(t)
	check(note, "notification")
	check(lb, "left_behind")
	check(e.srv.newMsg(model.MsgNotification, "*", model.NotificationBody{Key: "key", Text: "secret"}), "notification")
	e.reg.AddReport(model.Report{ID: "iph", OS: "ios", Kind: "phone", Off: true})
	e.srv.msgPush(note)
	relay.none(t)
	register()
	e.reg.AddReport(model.Report{ID: "iph", OS: "ios", Kind: "phone"})
	e.srv.msgPush(note)
	relay.none(t)
}

func TestIPhoneBackgroundRing(t *testing.T) {
	oldHTTP := pushLocalHTTP
	pushLocalHTTP = true
	t.Cleanup(func() { pushLocalHTTP = oldHTTP })
	e := newLinkEnv(t)
	pair, _ := pushrelay.NewPairKey()
	box, _ := pushrelay.NewBoxKey()
	relay := newFakeRelay(t, pair.Public().(ed25519.PublicKey))
	b64 := base64.RawURLEncoding.EncodeToString
	reg := `{"relay":"` + relay.srv.URL + `","key":"` + b64(pair.Seed()) + `","box":"` + b64(box.PublicKey().Bytes()) + `"}`
	e.req("PUT", "/api/config", local, "session", `{"labs":{"iosPush":true}}`)
	if w := e.phone("PUT", "/api/push", reg); w.Code != 200 {
		t.Fatalf("register: %d", w.Code)
	}
	report := model.Report{ID: "ph1", OS: "ios", Kind: "phone", IOS: &model.IOSStatus{Find: true, Notifications: "denied", Push: "on"}}
	e.reg.AddReport(report)
	ring := func() (int, string) {
		w := e.req("POST", "/api/devices/ph1/action", local, "session", `{"action":"ring"}`)
		return w.Code, w.Body.String()
	}
	if code, body := ring(); code != 409 || !strings.Contains(body, "Allow notifications") {
		t.Fatalf("denial: %d %s", code, body)
	}
	report.IOS = &model.IOSStatus{Find: true, Notifications: "allowed", Push: "on"}
	e.reg.AddReport(report)
	if code, body := ring(); code != 200 || !strings.Contains(body, `"canStop":false`) {
		t.Fatalf("alert: %d %s", code, body)
	}
	relay.wait(t)
	if w := e.phone("GET", "/api/inbox", ""); !strings.Contains(w.Body.String(), `"msgs":[]`) {
		t.Fatal("reopening triggered a second ring")
	}
	if code, body := ring(); code != 200 || !strings.Contains(body, `"canStop":true`) {
		t.Fatalf("foreground: %d %s", code, body)
	}
	relay.none(t)
}
