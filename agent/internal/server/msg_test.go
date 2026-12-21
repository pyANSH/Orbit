// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/tailscale"
)

type fakeDesktop struct {
	mu        sync.Mutex
	notes     []platform.Note
	clip      string
	clipErr   error
	sensitive bool // ClipboardSnapshot reports a private clip
	sets      int  // SetClipboard calls
	opened    []string
}

func (d *fakeDesktop) Notify(n platform.Note) {
	d.mu.Lock()
	d.notes = append(d.notes, n)
	d.mu.Unlock()
}
func (d *fakeDesktop) Clipboard() (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.clip, d.clipErr
}
func (d *fakeDesktop) SetClipboard(text string) error {
	d.mu.Lock()
	d.clip = text
	d.sets++
	d.mu.Unlock()
	return nil
}
func (d *fakeDesktop) WatchClipboard(func()) (func(), error) { return func() {}, nil }
func (d *fakeDesktop) ClipboardSnapshot() (string, bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sensitive {
		return "", true, nil
	}
	return d.clip, false, d.clipErr
}
func (d *fakeDesktop) OpenURL(url string) error {
	d.mu.Lock()
	d.opened = append(d.opened, url)
	d.mu.Unlock()
	return nil
}
func (d *fakeDesktop) titles() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, n := range d.notes {
		if n.Device != "" { // as the toast shows it: the authenticated device name first
			out = append(out, n.Device+": "+n.Title)
			continue
		}
		out = append(out, n.Title)
	}
	return out
}

// reqH is env.req with extra headers.
func (e *env) reqH(method, target, remote, body string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:47800"+target, strings.NewReader(body))
	r.RemoteAddr = remote
	r.Header.Set("Authorization", "Bearer "+testKey)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	return w
}

// msg posts a message and waits for local handling and forwarding to finish.
func (e *env) msg(t *testing.T, m model.Msg, hdr map[string]string) {
	t.Helper()
	body, _ := json.Marshal(m)
	if w := e.reqH("POST", "/api/msg", tsPeer, string(body), hdr); w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("msg %s: %d %s", m.ID, w.Code, w.Body)
	}
	e.srv.bg.Wait()
}

// phone pairs a phone (first time) and posts its report from its own address with its own token.
func (e *env) phone(t *testing.T, id string, acc ...model.Accessory) {
	t.Helper()
	ip, tok := e.phoneAuth(t, id)
	body, _ := json.Marshal(model.Report{ID: id, Name: "Phone " + id, Kind: "phone", Accessories: acc})
	if w := e.req("POST", "/api/report", ip+":1", tok, string(body)); w.Code != 200 {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}
}

// phoneAuth pairs phone id on its own tailnet address once and returns the address and token.
func (e *env) phoneAuth(t *testing.T, id string) (ip, tok string) {
	t.Helper()
	if p, ok := e.phones[id]; ok {
		return p[0], p[1]
	}
	if e.phones == nil {
		e.phones = map[string][2]string{}
	}
	ip = "100.64.9." + strconv.Itoa(len(e.phones)+1)
	tok = e.pair(t, id, "phone", ip)
	e.phones[id] = [2]string{ip, tok}
	return ip, tok
}

// asPhone sends a request as phone id (paired on first use).
func (e *env) asPhone(t *testing.T, id, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	ip, tok := e.phoneAuth(t, id)
	return e.req(method, target, ip+":1", tok, body)
}

// inbox takes a phone's inbox without waiting (as that phone: it is its own inbox).
func (e *env) inbox(t *testing.T, id string) []model.Msg {
	t.Helper()
	w := e.asPhone(t, id, "GET", "/api/inbox", "")
	var res struct{ Msgs []model.Msg }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Msgs == nil {
		t.Fatalf("inbox %s: %d %s", id, w.Code, w.Body)
	}
	return res.Msgs
}

func msgIDs(ms []model.Msg) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

func body(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

// localMsg posts a message from this PC's dashboard session and waits for handling and forwarding.
func (e *env) localMsg(t *testing.T, m model.Msg) {
	t.Helper()
	b, _ := json.Marshal(m)
	if w := e.req("POST", "/api/msg", local, "session", string(b)); w.Code != 200 {
		t.Fatalf("local msg %s: %d %s", m.ID, w.Code, w.Body)
	}
	e.srv.bg.Wait()
}

// rename sets a paired device's name.
func (e *env) rename(id, name string) {
	e.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == id {
				c.Devices[i].Name = name
			}
		}
		return nil
	})
}

func TestMsgDedupeAndLocalHandling(t *testing.T) {
	e := newEnv(t, nil)
	e.phoneAuth(t, "android-1")
	e.rename("android-1", "Pixel")
	n := model.Msg{ID: "a1", Type: "notification", From: "android-1", FromName: "Fake name", To: "self1",
		Body: body(model.NotificationBody{Key: "k1", App: "WhatsApp", Title: "Ann", Text: "hi", Category: "msg"})}
	e.msg(t, n, nil)
	e.msg(t, n, nil) // duplicate: answered, ignored
	// the toast names the device as paired here, not what the message claims
	if got := e.desk.titles(); !slices.Equal(got, []string{"Pixel: WhatsApp"}) || e.desk.notes[0].Text != "Ann\nhi" {
		t.Fatalf("toasts %v", got)
	}
	w := e.req("GET", "/api/notifications", tsPeer, testKey, "")
	var feed struct{ Items []model.FeedItem }
	json.Unmarshal(w.Body.Bytes(), &feed)
	if len(feed.Items) != 1 || feed.Items[0].Key != "k1" || feed.Items[0].From != "android-1" || len(feed.Items[0].ID) != 16 {
		t.Fatalf("feed %s", w.Body)
	}
	// an update of the same key replaces it; notify off still feeds but doesn't toast
	e.cfg.Update(func(c *config.Config) error { c.Notify = false; return nil })
	n.ID, n.Body = "a2", body(model.NotificationBody{Key: "k1", App: "WhatsApp", Title: "Ann", Text: "hi again"})
	e.msg(t, n, nil)
	json.Unmarshal(e.req("GET", "/api/notifications", tsPeer, testKey, "").Body.Bytes(), &feed)
	if len(feed.Items) != 1 || feed.Items[0].Text != "hi again" || len(e.desk.titles()) != 1 {
		t.Fatalf("update: %+v %v", feed.Items, e.desk.titles())
	}
	e.msg(t, model.Msg{ID: "a3", Type: "notification_removed", From: "android-1", To: "*", Body: body(model.NotificationBody{Key: "k1"})}, nil)
	json.Unmarshal(e.req("GET", "/api/notifications", tsPeer, testKey, "").Body.Bytes(), &feed)
	if len(feed.Items) != 0 {
		t.Fatalf("removed: %+v", feed.Items)
	}

	// our own broadcast never echoes back; nobody else may claim to be us
	e.localMsg(t, model.Msg{ID: "b1", Type: "alert", To: "*", Body: body(model.AlertBody{Title: "echo"})})
	if w := e.req("POST", "/api/msg", tsPeer, testKey, `{"id":"b0","type":"alert","from":"self1","to":"*"}`); w.Code != 400 {
		t.Fatalf("spoofed from: %d", w.Code)
	}
	// clipboard, url share and alert act locally
	e.msg(t, model.Msg{ID: "b2", Type: "clipboard", From: "android-1", To: "*", Body: body(model.ClipboardBody{Text: "secret"})}, nil)
	e.msg(t, model.Msg{ID: "b3", Type: "share", From: "android-1", To: "self1",
		Body: body(model.ShareBody{Kind: "url", URL: "https://example.com/x"})}, nil)
	e.msg(t, model.Msg{ID: "b4", Type: "share", From: "android-1", To: "self1", Body: body(model.ShareBody{Kind: "url", URL: "javascript:alert(1)"})}, nil)
	e.msg(t, model.Msg{ID: "b5", Type: "alert", From: "android-1", To: "self1", Body: body(model.AlertBody{Title: "Buds left behind?"})}, nil)
	if e.desk.clip != "secret" || len(e.desk.opened) != 0 {
		t.Fatalf("clip %q opened %v (links never open by themselves)", e.desk.clip, e.desk.opened)
	}
	got := e.desk.titles()
	if len(got) != 4 || got[0] != "Pixel: WhatsApp" || !strings.Contains(got[1], "Pixel") || got[2] != "Pixel: Link" ||
		got[3] != "Pixel: Buds left behind?" {
		t.Fatalf("toasts %v", got)
	}

	for _, bad := range []string{`{}`, `{"id":"x","type":"ring","from":"a"}`, `not json`} {
		if w := e.req("POST", "/api/msg", tsPeer, testKey, bad); w.Code != 400 {
			t.Errorf("%s → %d", bad, w.Code)
		}
	}
	big := `{"id":"c1","type":"clipboard","from":"a","to":"self1","body":{"text":"` + strings.Repeat("x", 1<<20) + `"}}`
	if w := e.req("POST", "/api/msg", tsPeer, testKey, big); w.Code != 200 {
		t.Errorf("1 MB clipboard msg: %d", w.Code)
	}
	e.srv.bg.Wait()
}

// TestSharedLinks: a link is never opened by itself; the toast's Open button opens it; private hosts are refused
// (PROTOCOL 19.6).
func TestSharedLinks(t *testing.T) {
	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	share := func(id, u string) {
		b, _ := json.Marshal(model.Msg{ID: id, Type: "share", To: "self1", Body: body(model.ShareBody{Kind: "url", URL: u})})
		if w := e.req("POST", "/api/msg", "100.64.5.5:1", tok, string(b)); w.Code != 200 {
			t.Fatalf("share %s: %d %s", u, w.Code, w.Body)
		}
		e.srv.bg.Wait()
	}
	for i, u := range []string{"http://127.0.0.1:47800/api/config", "http://localhost/", "http://192.168.1.1/admin",
		"http://10.0.0.1/", "http://[fe80::1]/", "http://169.254.169.254/latest", "http://2130706433/", "http://0x7f.1/",
		"http://100.64.1.2:47800/", "http://router.local/", "http://printer/", "ftp://example.com/"} {
		share("p"+strconv.Itoa(i), u)
	}
	if n := len(e.desk.notes); n != 0 {
		t.Fatalf("private links toasted: %v", e.desk.titles())
	}
	share("ok", "https://example.com/page?a=1")
	if len(e.desk.notes) != 1 || len(e.desk.opened) != 0 {
		t.Fatalf("toast %v opened %v", e.desk.titles(), e.desk.opened)
	}
	note := e.desk.notes[0]
	if note.URL != "" || len(note.Buttons) != 1 || note.Buttons[0].Label != "Open" || note.Device != "Dev android-1" {
		t.Fatalf("note %+v", note)
	}
	e.srv.ToastAction(platform.ToastPrefix + "link:nope")
	if len(e.desk.opened) != 0 {
		t.Fatal("unknown link id opened something")
	}
	e.srv.ToastAction(note.Buttons[0].Args)
	if !slices.Equal(e.desk.opened, []string{"https://example.com/page?a=1"}) {
		t.Fatalf("opened %v", e.desk.opened)
	}
}

// TestRelayCantImpersonatePC: a paired PC with perm relay can't post as another PC (whose trust a phone would apply)
// and a relayed message is never origin "local" — a phone would send SMS / place calls without asking.
func TestRelayCantImpersonatePC(t *testing.T) {
	e := newEnv(t, nil)
	e.pair(t, "pc-2", "pc", "100.64.7.7")
	e.phone(t, "android-2")
	post := func(m model.Msg) int {
		b, _ := json.Marshal(m)
		w := e.req("POST", "/api/msg", tsPeer, testKey, string(b))
		e.srv.bg.Wait()
		return w.Code
	}
	if c := post(model.Msg{ID: "i1", Type: "sms_send", From: "pc-2", FromName: "Office", To: "android-2", Origin: "local",
		Body: json.RawMessage(`{"address":"+1","body":"hi"}`)}); c != 403 {
		t.Fatalf("relay as a paired PC: %d", c)
	}
	if got := e.inbox(t, "android-2"); len(got) != 0 {
		t.Fatalf("delivered %+v", got)
	}
	// an id this PC doesn't know as a PC (a phone of the other PC) is relayed, but as "remote" with relayedBy set
	if c := post(model.Msg{ID: "i2", Type: "sms_send", From: "pc-unknown", To: "android-2", Origin: "local",
		Body: json.RawMessage(`{"address":"+1","body":"hi"}`)}); c != 200 {
		t.Fatalf("relay: %d", c)
	}
	got := e.inbox(t, "android-2")
	if len(got) != 1 || got[0].Origin != "remote" || got[0].RelayedBy != "peer1" || got[0].From != "pc-unknown" {
		t.Fatalf("relayed %+v", got)
	}
}

// TestMsgFromStamping: from/fromName/origin are set by the agent from the authenticated peer (PROTOCOL 19.3).
func TestMsgFromStamping(t *testing.T) {
	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	e.phone(t, "android-2")
	post := func(remote, key string, m model.Msg, hdr map[string]string) int {
		b, _ := json.Marshal(m)
		r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/msg", strings.NewReader(string(b)))
		r.RemoteAddr = remote
		r.Header.Set("Authorization", "Bearer "+key)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		e.srv.bg.Wait()
		return w.Code
	}
	// a phone can't pretend to be another device, or local
	if c := post("100.64.5.5:1", tok, model.Msg{ID: "s1", Type: "alert", From: "android-9", FromName: "Bank", To: "android-2",
		Origin: "local", Time: t0()}, map[string]string{hopHeader: "1"}); c != 200 {
		t.Fatalf("phone msg: %d", c)
	}
	got := e.inbox(t, "android-2")
	if len(got) != 1 || got[0].From != "android-1" || got[0].FromName != "Dev android-1" || got[0].Origin != "remote" {
		t.Fatalf("stamped %+v", got)
	}
	if d := time.Since(got[0].Time); d > 6*time.Minute || d < -6*time.Minute {
		t.Fatalf("time not clamped: %v", got[0].Time)
	}
	// a paired PC sends as itself (keeping its origin) …
	post(tsPeer, testKey, model.Msg{ID: "s2", Type: "alert", To: "android-2", Origin: "local"}, nil)
	got = e.inbox(t, "android-2")
	if len(got) != 1 || got[0].From != "peer1" || got[0].FromName != "Peer PC" || got[0].Origin != "local" {
		t.Fatalf("pc msg %+v", got)
	}
	// … or relays another device's message with perm relay
	post(tsPeer, testKey, model.Msg{ID: "s3", Type: "alert", From: "android-1", FromName: "Pixel", To: "android-2"}, nil)
	got = e.inbox(t, "android-2")
	if len(got) != 1 || got[0].From != "android-1" || got[0].Origin != "remote" || got[0].RelayedBy != "peer1" {
		t.Fatalf("relayed %+v", got)
	}
	// a message posted by its sender never claims to be relayed
	post(tsPeer, testKey, model.Msg{ID: "s3b", Type: "alert", To: "android-2", RelayedBy: "android-1"}, nil)
	if got = e.inbox(t, "android-2"); len(got) != 1 || got[0].RelayedBy != "" {
		t.Fatalf("relayedBy kept %+v", got)
	}
	e.setPerm("peer1", auth.PermRelay, auth.Deny)
	if c := post(tsPeer, testKey, model.Msg{ID: "s4", Type: "alert", From: "android-1", To: "android-2"}, nil); c != 403 {
		t.Fatalf("relay without perm: %d", c)
	}
	// the dashboard session posts as this PC, origin local
	e.localMsg(t, model.Msg{ID: "s5", Type: "alert", From: "android-1", To: "android-2", Origin: "remote"})
	got = e.inbox(t, "android-2")
	if len(got) != 1 || got[0].From != "self1" || got[0].FromName != "Desk" || got[0].Origin != "local" {
		t.Fatalf("local %+v", got)
	}
	// telephony from the dashboard is local, from a PC remote
	e.telPhone(t, "android-2", "")
	if w := e.req("POST", "/api/sms/android-2", local, "session", `{"address":"+1","body":"hi"}`); w.Code != 200 {
		t.Fatalf("sms: %d %s", w.Code, w.Body)
	}
	e.srv.bg.Wait()
	if got = e.inbox(t, "android-2"); len(got) != 1 || got[0].Type != "sms_send" || got[0].Origin != "local" {
		t.Fatalf("sms_send %+v", got)
	}
	if w := e.req("POST", "/api/sms/android-2", tsPeer, testKey, `{"address":"+1","body":"hi"}`); w.Code != 200 {
		t.Fatalf("sms from pc: %d %s", w.Code, w.Body)
	}
	e.srv.bg.Wait()
	if got = e.inbox(t, "android-2"); len(got) != 1 || got[0].Origin != "remote" {
		t.Fatalf("sms_send from a pc %+v", got)
	}
	// phones can't use another phone's telephony through the PC
	if w := e.req("POST", "/api/sms/android-2", "100.64.5.5:1", tok, `{"address":"+1","body":"hi"}`); w.Code != 403 {
		t.Fatalf("sms from a phone: %d", w.Code)
	}
	// per-type permissions
	e.setPerm("android-1", auth.PermRing, auth.Deny)
	if c := post("100.64.5.5:1", tok, model.Msg{ID: "s6", Type: "ring", To: "self1"}, nil); c != 403 {
		t.Fatalf("ring without perm: %d", c)
	}
	e.setPerm("android-1", auth.PermTelephony, auth.Deny)
	if c := post("100.64.5.5:1", tok, model.Msg{ID: "s7", Type: "sms_sync", To: "*"}, nil); c != 403 {
		t.Fatalf("sms_sync without perm: %d", c)
	}
}

// msgPerm: what each message type needs from its sender. Types without a stricter rule take "notify", and so
// does a type this agent doesn't know yet.
func TestMsgPerm(t *testing.T) {
	for typ, want := range map[string]string{
		model.MsgRing: auth.PermRing, model.MsgMediaControl: auth.PermMedia,
		model.MsgClipboard: auth.PermClipboard, model.MsgPhoneShot: auth.PermFiles,
		model.MsgSMS: auth.PermTelephony, model.MsgCall: auth.PermTelephony, model.MsgContactsSync: auth.PermTelephony,
		model.MsgNotification: auth.PermNotify, model.MsgAlert: auth.PermNotify, model.MsgAgentCall: auth.PermNotify,
		model.MsgAgentMorning: auth.PermNotify, model.MsgAgentMorningEnd: auth.PermNotify,
		model.MsgAgentCallEnd: auth.PermNotify, MsgPresenceProbe: auth.PermNotify, model.MsgPCShot: auth.PermNotify,
		model.MsgHomeState: auth.PermNotify, model.MsgAccessoryState: auth.PermNotify, model.MsgLeftBehindAlert: auth.PermNotify,
		model.MsgCalendarSync: auth.PermNotify, "something_newer": auth.PermNotify,
	} {
		if got := msgPerm(model.Msg{Type: typ}); got != want {
			t.Errorf("%s needs %q, want %q", typ, got, want)
		}
	}
	for kind, want := range map[string]string{"file": auth.PermFiles, "text": auth.PermClipboard, "url": auth.PermNotify} {
		if got := msgPerm(model.Msg{Type: model.MsgShare, Body: body(map[string]string{"kind": kind})}); got != want {
			t.Errorf("share %s needs %q, want %q", kind, got, want)
		}
	}
}

func TestClampTime(t *testing.T) {
	now := t0()
	for in, want := range map[time.Time]time.Time{
		{}: now, now.Add(-time.Hour): now.Add(-5 * time.Minute), now.Add(time.Hour): now.Add(5 * time.Minute),
		now.Add(-time.Minute): now.Add(-time.Minute),
	} {
		if got := clampTime(in, now); !got.Equal(want) {
			t.Errorf("clampTime(%v) = %v", in, got)
		}
	}
}

func TestSeenSetEvicts(t *testing.T) {
	var s seenSet
	if !s.first("x", t0()) || s.first("x", t0().Add(time.Minute)) {
		t.Fatal("dedupe within 10 min")
	}
	if !s.first("x", t0().Add(11*time.Minute)) {
		t.Fatal("seen again after 10 min must pass")
	}
	for i := range seenMax {
		s.first(strconv.Itoa(i), t0().Add(12*time.Minute))
	}
	if !s.first("x", t0().Add(12*time.Minute)) || len(s.at) > seenMax {
		t.Fatalf("LRU must forget the oldest (%d entries)", len(s.at))
	}
}

func t0() time.Time { return time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC) }

func TestInboxDeliveryAndLongPoll(t *testing.T) {
	var mu sync.Mutex
	now := t0()
	e := newEnv(t, func(o *Options, r *registry.Options) {
		clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
		o.Now, r.Now = clock, clock
	})
	e.phone(t, "android-1")
	e.phone(t, "android-2")

	e.msg(t, model.Msg{ID: "m1", Type: "alert", From: "android-1", To: "*", Body: body(model.AlertBody{Title: "x"})}, nil)
	if got := msgIDs(e.inbox(t, "android-2")); !slices.Equal(got, []string{"m1"}) {
		t.Fatalf("android-2 inbox %v", got)
	}
	if got := e.inbox(t, "android-1"); len(got) != 0 {
		t.Fatalf("sender got its own broadcast: %v", got)
	}
	if got := e.inbox(t, "android-2"); len(got) != 0 {
		t.Fatalf("messages must be removed once returned: %v", got)
	}
	e.localMsg(t, model.Msg{ID: "m2", Type: "share", To: "android-1", Body: body(model.ShareBody{Kind: "text", Text: "t"})})
	if got := e.inbox(t, "android-1"); len(got) != 1 || got[0].To != "android-1" || string(got[0].Body) != `{"kind":"text","text":"t"}` {
		t.Fatalf("direct: %+v", got)
	}

	// ring expires after 2 min, the rest after 10
	e.localMsg(t, model.Msg{ID: "m3", Type: "ring", To: "android-1"})
	e.localMsg(t, model.Msg{ID: "m4", Type: "alert", To: "android-1"})
	mu.Lock()
	now = now.Add(3 * time.Minute)
	mu.Unlock()
	if got := msgIDs(e.inbox(t, "android-1")); !slices.Equal(got, []string{"m4"}) {
		t.Fatalf("after 3 min %v", got)
	}

	// long poll: returns as soon as a message arrives
	done := make(chan []model.Msg)
	go func() {
		w := e.asPhone(t, "android-1", "GET", "/api/inbox?wait=20", "")
		var res struct{ Msgs []model.Msg }
		json.Unmarshal(w.Body.Bytes(), &res)
		done <- res.Msgs
	}()
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	e.msg(t, model.Msg{ID: "m5", Type: "ring", From: "lap1", To: "android-1"}, nil)
	select {
	case got := <-done:
		if !slices.Equal(msgIDs(got), []string{"m5"}) || time.Since(start) > 2*time.Second {
			t.Fatalf("long poll got %v", msgIDs(got))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("long poll did not wake up")
	}
	// an empty long poll ends after `wait` seconds (capped at 25)
	start = time.Now()
	if got := e.asPhone(t, "android-1", "GET", "/api/inbox?wait=1", ""); !strings.Contains(got.Body.String(), `"msgs":[]`) ||
		time.Since(start) < 900*time.Millisecond {
		t.Fatalf("empty poll: %s after %v", got.Body, time.Since(start))
	}

	// at most 200 per phone, oldest dropped
	var b inboxes
	for i := range 205 {
		b.push("p", model.Msg{ID: strconv.Itoa(i)}, t0())
	}
	if got, _ := b.take("p", t0()); len(got) != 200 || got[0].ID != "5" {
		t.Fatalf("cap: %d first %s", len(got), got[0].ID)
	}
}

// A broadcast reaches only the phones that hold the message's permission on this PC: one phone's SMS is not for a
// phone with "telephony" denied, a notification not for one with "notify" denied. A message addressed to a phone
// still arrives.
func TestBroadcastNeedsRecipientPermission(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	e.phone(t, "android-2")
	e.phone(t, "android-3")
	e.setPerm("android-2", auth.PermTelephony, auth.Deny)
	e.setPerm("android-3", auth.PermNotify, auth.Ask)
	post := func(m model.Msg) {
		t.Helper()
		b, _ := json.Marshal(m)
		if w := e.asPhone(t, "android-1", "POST", "/api/msg", string(b)); w.Code != 200 {
			t.Fatalf("msg %s: %d %s", m.ID, w.Code, w.Body)
		}
		e.srv.bg.Wait()
	}
	post(model.Msg{ID: "b1", Type: model.MsgSMS, To: "*", Body: body(map[string]string{"from": "+431", "text": "code 123456"})})
	post(model.Msg{ID: "b2", Type: "alert", To: "*", Body: body(model.AlertBody{Title: "x"})})
	if got := msgIDs(e.inbox(t, "android-2")); !slices.Equal(got, []string{"b2"}) {
		t.Errorf("telephony denied: inbox %v, want only the alert", got)
	}
	if got := msgIDs(e.inbox(t, "android-3")); !slices.Equal(got, []string{"b1"}) {
		t.Errorf("notify not allowed: inbox %v, want only the SMS", got)
	}
	post(model.Msg{ID: "b3", Type: "alert", To: "android-3", Body: body(model.AlertBody{Title: "x"})})
	if got := msgIDs(e.inbox(t, "android-3")); !slices.Equal(got, []string{"b3"}) {
		t.Errorf("addressed message: inbox %v", got)
	}
	// This PC's own broadcast (an agent's question, a timer) still reaches every paired phone.
	e.localMsg(t, model.Msg{ID: "b4", Type: "alert", To: "*", Body: body(model.AlertBody{Title: "from the PC"})})
	e.srv.bg.Wait()
	if got := msgIDs(e.inbox(t, "android-3")); !slices.Equal(got, []string{"b4"}) {
		t.Errorf("the PC's own broadcast: inbox %v, want b4", got)
	}
}

// TestInboxOwnership: GET /api/inbox is the caller's own inbox; PCs and the dashboard have none; unpaired phones
// get nothing queued (PROTOCOL 19.3).
func TestInboxOwnership(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	e.phone(t, "android-2")
	e.localMsg(t, model.Msg{ID: "o1", Type: "alert", To: "android-1"})
	if got := e.asPhone(t, "android-2", "GET", "/api/inbox?device=android-1", ""); !strings.Contains(got.Body.String(), `"msgs":[]`) {
		t.Fatalf("android-2 read android-1's inbox: %s", got.Body)
	}
	if got := msgIDs(e.inbox(t, "android-1")); !slices.Equal(got, []string{"o1"}) {
		t.Fatalf("own inbox %v", got)
	}
	if w := e.req("GET", "/api/inbox?device=android-1", tsPeer, testKey, ""); w.Code != 403 {
		t.Fatalf("a PC's inbox: %d", w.Code)
	}
	if w := e.req("GET", "/api/inbox", local, "session", ""); w.Code != 403 {
		t.Fatalf("the dashboard's inbox: %d", w.Code)
	}
	// unpaired: the record goes, so do its inbox, report and caches
	e.localMsg(t, model.Msg{ID: "o2", Type: "alert", To: "android-1"})
	if w := e.req("DELETE", "/api/paired/android-1", local, "session", ""); w.Code != 200 {
		t.Fatalf("unpair: %d", w.Code)
	}
	if _, ok := e.reg.Device("android-1"); ok {
		t.Fatal("unpaired phone still listed")
	}
	e.localMsg(t, model.Msg{ID: "o3", Type: "alert", To: "*"})
	e.srv.inbox.mu.Lock()
	_, has := e.srv.inbox.m["android-1"]
	e.srv.inbox.mu.Unlock()
	if has {
		t.Fatal("inbox kept for an unpaired phone")
	}
	ip, tok := e.phoneAuth(t, "android-1") // the old token
	if w := e.req("GET", "/api/inbox", ip+":1", tok, ""); w.Code != 401 {
		t.Fatalf("revoked token: %d", w.Code)
	}
}

// TestInboxCaps: 8 MB per phone, 64 MB over all phones (PROTOCOL 19.6).
func TestInboxCaps(t *testing.T) {
	var b inboxes
	big := json.RawMessage(`"` + strings.Repeat("x", 1<<20) + `"`)
	for i := range 20 {
		b.push("p1", model.Msg{ID: strconv.Itoa(i), Body: big}, t0())
	}
	if b.m["p1"].bytes > inboxBytes || b.total != b.m["p1"].bytes {
		t.Fatalf("per phone: %d bytes, total %d", b.m["p1"].bytes, b.total)
	}
	for p := range 12 {
		for i := range 8 {
			b.push("q"+strconv.Itoa(p), model.Msg{ID: strconv.Itoa(i), Body: big}, t0())
		}
	}
	sum := 0
	for _, in := range b.m {
		sum += in.bytes
	}
	if b.total > inboxTotal || sum != b.total {
		t.Fatalf("total %d (sum %d), cap %d", b.total, sum, inboxTotal)
	}
	if got, _ := b.take("q11", t0()); len(got) == 0 {
		t.Fatal("the newest phone lost everything")
	}
	b.drop("q0")
	sum = 0
	for _, in := range b.m {
		sum += in.bytes
	}
	if sum != b.total {
		t.Fatalf("after drop: total %d, sum %d", b.total, sum)
	}
}

// fakeAgent is another Orbit agent at 127.0.0.1: it answers ping/status and records what it is sent.
type fakeAgent struct {
	mu    sync.Mutex
	msgs  []model.Msg
	hops  []string
	ttls  []string // X-Orbit-TTL
	auths []string
	files map[string]string
	port  int
	// PROTOCOL 43: cut[id] = bytes after which the next GET of id drops the connection; sha[id] = its X-Orbit-SHA256
	// header; ranges = the Range headers asked for
	cut    map[string]int
	sha    map[string]string
	ranges []string
	hold   chan struct{} // non-nil: a GET sends half of the file, then waits for it to close
}

func newFakeAgent(t *testing.T) *fakeAgent {
	a := &fakeAgent{files: map[string]string{}, cut: map[string]int{}, sha: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.auths = append(a.auths, r.URL.Path+" "+r.Header.Get("Authorization"))
		a.mu.Unlock()
		switch {
		case r.URL.Path == "/api/ping":
			json.NewEncoder(w).Encode(model.Ping{App: "orbit", ID: "lap1", Name: "Laptop"})
		case r.URL.Path == "/api/status":
			json.NewEncoder(w).Encode(model.Status{ID: "lap1", Name: "Laptop", Actions: []string{"ring", "ring_stop"},
				Accessories: []model.Accessory{{ID: "bt:LL", Name: "Laptop buds", Kind: "earbuds", Connected: true, Ring: true}}})
		case r.URL.Path == "/api/msg":
			var m model.Msg
			json.NewDecoder(r.Body).Decode(&m)
			a.mu.Lock()
			a.msgs, a.hops = append(a.msgs, m), append(a.hops, r.Header.Get("X-Orbit-Hop"))
			a.ttls = append(a.ttls, r.Header.Get("X-Orbit-TTL"))
			a.mu.Unlock()
			w.Write([]byte(`{"ok":true}`))
		case strings.HasPrefix(r.URL.Path, "/api/files/"):
			id, shaReq := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/files/"), "/sha256")
			a.mu.Lock()
			data, ok := a.files[id]
			cut, sum := a.cut[id], a.sha[id]
			delete(a.cut, id)
			if !shaReq {
				a.ranges = append(a.ranges, r.Header.Get("Range"))
			}
			a.mu.Unlock()
			if !ok || r.Header.Get("Authorization") != "Bearer "+testKey || shaReq && sum == "" {
				w.WriteHeader(404)
				return
			}
			if shaReq {
				json.NewEncoder(w).Encode(map[string]string{"sha256": sum})
				return
			}
			a.mu.Lock()
			hold := a.hold
			a.mu.Unlock()
			if hold != nil { // half the file, then a stall
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
				w.Write([]byte(data[:len(data)/2]))
				w.(http.Flusher).Flush()
				select {
				case <-hold:
				case <-r.Context().Done():
				}
				return
			}
			if cut > 0 { // promise everything, send cut bytes, hang up
				conn, buf, _ := w.(http.Hijacker).Hijack()
				fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(data), data[:cut])
				buf.Flush()
				conn.Close()
				return
			}
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader(data))
		}
	}))
	t.Cleanup(srv.Close)
	_, ps, _ := net.SplitHostPort(srv.Listener.Addr().String())
	a.port, _ = strconv.Atoi(ps)
	return a
}

func (a *fakeAgent) got() (ids, hops []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return msgIDs(a.msgs), slices.Clone(a.hops)
}

// withAgent puts the fake agent on the tailnet; pairAgent (token testKey) makes this PC paired with it.
func withAgent(a *fakeAgent) func(*Options, *registry.Options) {
	return func(_ *Options, r *registry.Options) {
		r.AgentPort = a.port
		r.Tailscale = func(context.Context) (*tailscale.Status, error) {
			return &tailscale.Status{Peers: []tailscale.Node{{ID: "lap", HostName: "laptop", IPs: []string{"127.0.0.1"}, IPv4: "127.0.0.1", Online: true}}}, nil
		}
	}
}

func TestMsgForwarding(t *testing.T) {
	a := newFakeAgent(t)
	e := newEnv(t, withAgent(a))
	e.reg.RefreshNow(context.Background())
	e.localMsg(t, model.Msg{ID: "f0", Type: "alert", To: "*"})
	if ids, _ := a.got(); len(ids) != 0 {
		t.Fatalf("forwarded to an unpaired agent: %v", ids)
	}
	e.pairAgent(t, "lap1", "127.0.0.1", a.port, testKey)
	e.reg.RefreshNow(context.Background())
	if d, ok := e.reg.Device("lap1"); !ok || !d.Online {
		t.Fatalf("agent not discovered: %+v", d)
	}
	e.phone(t, "android-1")

	e.msg(t, model.Msg{ID: "f1", Type: "alert", From: "android-1", To: "*"}, nil)                               // → forwarded
	e.msg(t, model.Msg{ID: "f2", Type: "alert", From: "android-2", To: "*"}, map[string]string{hopHeader: "1"}) // came forwarded: stop
	e.msg(t, model.Msg{ID: "f3", Type: "alert", From: "android-1", To: "self1"}, nil)                           // for us only
	if w := e.req("POST", "/api/msg", tsPeer, testKey, `{"id":"f4x","type":"alert","from":"lap1","to":"*"}`); w.Code != 403 {
		t.Fatalf("peer1 relaying as the laptop: %d", w.Code) // a PC never speaks as another PC
	}
	e.srv.deliver(model.Msg{ID: "f4", Type: "alert", From: "lap1", To: "*"}, false) // never back to the sender
	e.srv.bg.Wait()
	e.localMsg(t, model.Msg{ID: "f5", Type: "share", To: "android-1"}) // phone may poll the laptop
	e.msg(t, model.Msg{ID: "f6", Type: "alert", From: "android-1", To: "lap1", Body: body(model.AlertBody{Title: "for the laptop"})}, nil)
	ids, hops := a.got()
	if !slices.Equal(ids, []string{"f1", "f5", "f6"}) || slices.ContainsFunc(hops, func(h string) bool { return h != "1" }) {
		t.Fatalf("forwarded %v hops %v", ids, hops)
	}
	a.mu.Lock()
	for _, au := range a.auths {
		if !strings.HasPrefix(au, "/api/ping ") && !strings.HasSuffix(au, " Bearer "+testKey) {
			t.Errorf("request without the agent's token: %q", au)
		}
	}
	a.mu.Unlock()
	if got := e.desk.titles(); slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "for the laptop") }) {
		t.Fatalf("message for another agent handled here: %v", got)
	}
	if got := msgIDs(e.inbox(t, "android-1")); !slices.Equal(got, []string{"f2", "f4", "f5"}) {
		t.Fatalf("phone inbox %v", got)
	}

	// accessory of another agent: re-targeted to it with body.target, forwarded only there
	if w := e.req("POST", "/api/devices/acc:bt:LL/action", tsPeer, testKey, `{"action":"ring"}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), "Ringing Laptop buds") {
		t.Fatalf("ring laptop buds: %d %s", w.Code, w.Body)
	}
	e.srv.bg.Wait()
	a.mu.Lock()
	last := a.msgs[len(a.msgs)-1]
	a.mu.Unlock()
	if last.Type != "ring" || last.To != "lap1" || last.From != "self1" || last.FromName != "Desk" || string(last.Body) != `{"target":"acc:bt:LL"}` {
		t.Fatalf("re-targeted msg %+v %s", last, last.Body)
	}
}

// A message sent for less than its type's time (the Mac Island's presses) carries that time to the agents it is
// forwarded to; one forwarded with X-Orbit-TTL waits that long in a phone's inbox there, never longer than its type's.
func TestForwardedTTL(t *testing.T) {
	a := newFakeAgent(t)
	var mu sync.Mutex
	now := t0()
	e := newEnv(t, func(o *Options, r *registry.Options) {
		withAgent(a)(o, r)
		clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
		o.Now, r.Now = clock, clock
	})
	e.pairAgent(t, "lap1", "127.0.0.1", a.port, testKey)
	e.reg.RefreshNow(context.Background())
	e.phone(t, "android-1")

	e.srv.sendFor(model.Msg{ID: "t1", Type: "alert", From: "self1", To: "*"}, 10*time.Second)
	e.srv.send(model.Msg{ID: "t2", Type: "alert", From: "self1", To: "*"})
	e.srv.bg.Wait()
	// The two forwards run at the same time, so they can arrive in either order.
	a.mu.Lock()
	ttls := map[string]string{}
	for i, m := range a.msgs {
		ttls[m.ID] = a.ttls[i]
	}
	n := len(a.msgs)
	a.mu.Unlock()
	if n != 2 || !maps.Equal(ttls, map[string]string{"t1": "10", "t2": ""}) {
		t.Fatalf("forwarded %d with X-Orbit-TTL %q", n, ttls)
	}
	e.inbox(t, "android-1") // t1 and t2 are this agent's own copies

	hop := func(ttl string) map[string]string { return map[string]string{hopHeader: "1", ttlHeader: ttl} }
	e.msg(t, model.Msg{ID: "h1", Type: "alert", From: "android-2", To: "*"}, hop("10"))
	e.msg(t, model.Msg{ID: "h2", Type: "alert", From: "android-2", To: "*"}, hop(""))
	e.msg(t, model.Msg{ID: "h3", Type: "alert", From: "android-2", To: "*"}, hop("100000"))                      // longer than an alert's
	e.msg(t, model.Msg{ID: "h4", Type: "alert", From: "android-2", To: "*"}, map[string]string{ttlHeader: "10"}) // not forwarded
	mu.Lock()
	now = now.Add(11 * time.Second)
	mu.Unlock()
	if got := msgIDs(e.inbox(t, "android-1")); !slices.Equal(got, []string{"h2", "h3", "h4"}) {
		t.Fatalf("after 11 s %v", got)
	}
}

func TestRingRouting(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	ringer := &fakeRinger{}
	connected := true
	e := newEnv(t, func(o *Options, r *registry.Options) {
		o.Ringer = ringer
		r.Accessories = func(context.Context) []model.Accessory {
			return []model.Accessory{{ID: "bt:BB", Name: "XM5", Kind: "headphones", Connected: connected, Container: "{xm5}"},
				{ID: "bt:MM", Name: "Mouse", Kind: "mouse", Connected: true}}
		}
		r.Renders = func() []audio.Render { return []audio.Render{{ID: "{0.0.0}.{xm5}", Container: "{xm5}"}} }
	})
	e.reg.RefreshAccessories(context.Background())
	e.phone(t, "android-1", model.Accessory{ID: "bt:EE", Name: "Buds", Kind: "earbuds", Connected: true})

	// phone: a ring message in its inbox; its earbuds: the same, re-targeted to the phone
	for _, c := range []struct{ dev, action, target string }{{"android-1", "ring", ""}, {"acc:bt:EE", "ring", "acc:bt:EE"},
		{"acc:bt:EE", "ring_stop", "acc:bt:EE"}} {
		w := e.req("POST", "/api/devices/"+c.dev+"/action", tsPeer, testKey, `{"action":"`+c.action+`"}`)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"action":"`+c.action+`"`) {
			t.Fatalf("%s %s: %d %s", c.action, c.dev, w.Code, w.Body)
		}
		e.srv.bg.Wait()
		got := e.inbox(t, "android-1")
		var b model.RingBody
		if len(got) != 1 || json.Unmarshal(got[0].Body, &b) != nil || got[0].Type != c.action || got[0].To != "android-1" ||
			got[0].From != "self1" || b.Target != c.target || len(got[0].ID) != 16 {
			t.Fatalf("%s %s → %+v", c.action, c.dev, got)
		}
	}
	// our own headphones ring on their own output (not this PC's speakers); a mouse can't ring
	if w := e.req("POST", "/api/devices/acc:bt:BB/action", tsPeer, testKey, `{"action":"ring"}`); w.Code != 200 {
		t.Fatalf("ring own headphones: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/devices/acc:bt:BB/action", tsPeer, testKey, `{"action":"ring_stop"}`); w.Code != 200 {
		t.Fatalf("stop own headphones: %d %s", w.Code, w.Body)
	}
	// a ring message another agent re-targeted to us
	e.srv.handle(model.Msg{ID: "m1", Type: "ring", From: "peer1", To: "self1", Body: json.RawMessage(`{"target":"acc:bt:BB"}`)})
	e.srv.bg.Wait()
	if got := ringer.got(); !slices.Equal(got, []string{"ring bt:BB", "stop bt:BB", "ring bt:BB"}) {
		t.Fatalf("ringer %v", got)
	}
	ringer.err = errors.New("XM5 isn't connected to this PC as a speaker")
	if w := e.req("POST", "/api/devices/acc:bt:BB/action", tsPeer, testKey, `{"action":"ring"}`); w.Code != 409 ||
		!strings.Contains(w.Body.String(), "as a speaker") {
		t.Fatalf("ring failing: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/devices/acc:bt:MM/action", tsPeer, testKey, `{"action":"ring"}`); w.Code != 400 {
		t.Fatalf("ring mouse: %d", w.Code)
	}
	// disconnected: no ring offered any more
	connected = false
	e.reg.RefreshAccessories(context.Background())
	if w := e.req("POST", "/api/devices/acc:bt:BB/action", tsPeer, testKey, `{"action":"ring"}`); w.Code != 400 {
		t.Fatalf("ring disconnected headphones: %d", w.Code)
	}
	if w := e.req("POST", "/api/devices/android-1/action", tsPeer, testKey, `{"action":"sleep"}`); w.Code != 400 {
		t.Fatalf("sleep phone: %d", w.Code)
	}
	for _, a := range []string{"pause_media", "ring_stop"} {
		if w := e.req("POST", "/api/action", tsPeer, testKey, `{"action":"`+a+`"}`); w.Code != 200 {
			t.Fatalf("%s: %d %s", a, w.Code, w.Body)
		}
	}
	if got := e.exec.got(); !slices.Equal(got, []string{"pause_media/0", "ring_stop/0"}) {
		t.Fatalf("exec %v", got)
	}

	// tray: ring every phone
	if n := e.srv.RingPhones(); n != 1 {
		t.Fatalf("RingPhones = %d", n)
	}
	e.srv.bg.Wait()
	if got := e.inbox(t, "android-1"); len(got) != 1 || got[0].Type != "ring" {
		t.Fatalf("tray ring: %+v", got)
	}
}

func TestFiles(t *testing.T) {
	a := newFakeAgent(t)
	var mu sync.Mutex
	now := time.Now()
	e := newEnv(t, func(o *Options, r *registry.Options) {
		withAgent(a)(o, r)
		o.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	})
	e.pairAgent(t, "lap1", "127.0.0.1", a.port, testKey)
	e.phoneAuth(t, "android-1")
	e.rename("android-1", "Pixel")
	e.reg.RefreshNow(context.Background())

	w := e.reqH("POST", "/api/files", tsPeer, "hello world", map[string]string{nameHeader: "..%2F..%2Fmy+photo%C3%A9.jpg"})
	var fi model.FileInfo
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &fi) != nil || !validFileID(fi.FileID) || fi.Name != "my photoé.jpg" || fi.Size != 11 {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	w = e.req("GET", "/api/files/"+fi.FileID, tsPeer, testKey, "")
	if w.Code != 200 || w.Body.String() != "hello world" ||
		w.Header().Get("Content-Disposition") != "attachment; filename*=UTF-8''my%20photo%C3%A9.jpg" {
		t.Fatalf("download: %d %q %v", w.Code, w.Body, w.Header())
	}
	if w := e.req("GET", "/api/files/0123456789abcdef", tsPeer, testKey, ""); w.Code != 404 {
		t.Fatalf("unknown file: %d", w.Code)
	}
	if w := e.req("GET", "/api/files/"+fi.FileID, tsPeer, "", ""); w.Code != 401 {
		t.Fatalf("download without key: %d", w.Code)
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/files", strings.NewReader("x"))
	r.RemoteAddr, r.ContentLength = tsPeer, maxFile+1
	r.Header.Set("Authorization", "Bearer "+testKey)
	big := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(big, r)
	if big.Code != 413 {
		t.Fatalf("oversized upload: %d", big.Code)
	}

	// share to us via ourselves → copied into Downloads (twice → unique names); via the laptop → downloaded
	share := func(id string, b model.ShareBody) {
		e.msg(t, model.Msg{ID: id, Type: "share", From: "android-1", FromName: "Pixel", To: "self1", Body: body(b)}, nil)
	}
	share("s1", model.ShareBody{Kind: "file", Name: fi.Name, FileID: fi.FileID, Via: "self1"})
	share("s2", model.ShareBody{Kind: "file", Name: fi.Name, FileID: fi.FileID, Via: "self1"})
	a.files["00000000000000aa"] = "from the laptop"
	share("s3", model.ShareBody{Kind: "file", Name: "CON.txt", FileID: "00000000000000aa", Via: "lap1"})
	share("s4", model.ShareBody{Kind: "file", Name: "gone.txt", FileID: "00000000000000bb", Via: "lap1"})
	dl := e.srv.opt.DownloadsDir
	for name, want := range map[string]string{"my photoé.jpg": "hello world", "my photoé (1).jpg": "hello world", "_CON.txt": "from the laptop"} {
		if data, err := os.ReadFile(filepath.Join(dl, name)); err != nil || string(data) != want {
			t.Errorf("%s: %q %v", name, data, err)
		}
	}
	if entries, _ := os.ReadDir(dl); len(entries) != 3 {
		t.Errorf("downloads hold %d files, want 3 (failed download must leave nothing)", len(entries))
	}
	if got := e.desk.titles(); !slices.Equal(got, []string{"Pixel: File", "Pixel: File", "Pixel: File", "Pixel: Couldn't receive a file"}) ||
		e.desk.notes[0].Path != dl {
		t.Fatalf("toasts %v", got)
	}

	// files expire after 24 h (PROTOCOL 43: long enough to resume)
	mu.Lock()
	now = now.Add(24*time.Hour + time.Minute)
	mu.Unlock()
	e.srv.cleanFiles()
	if w := e.req("GET", "/api/files/"+fi.FileID, tsPeer, testKey, ""); w.Code != 404 {
		t.Fatalf("expired file: %d", w.Code)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"photo.jpg": "photo.jpg", `C:\Users\x\evil.exe`: "evil.exe", "../../etc/passwd": "passwd", "a<b>c:d|e?.txt": "abcde.txt",
		"nul": "_nul", "Com1.log": "_Com1.log", " . ": "file", "": "file", "tab\there": "tabhere", "trailing. ": "trailing",
		strings.Repeat("é", 100) + ".pdf": strings.Repeat("é", 73) + ".pdf",
	} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := rfc5987("a b'(ü).txt"); got != "a%20b%27%28%C3%BC%29.txt" {
		t.Errorf("rfc5987 = %s", got)
	}
}

func TestNotificationsClipboardOpen(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	for _, rt := range [][2]string{{"DELETE", "/api/notifications"}, {"DELETE", "/api/notifications/x"}, {"POST", "/api/clipboard"},
		{"POST", "/api/app/open"}} {
		if w := e.req(rt[0], rt[1], tsPeer, testKey, "{}"); w.Code != 403 {
			t.Errorf("%s %s from tailnet: %d", rt[0], rt[1], w.Code)
		}
	}
	e.msg(t, model.Msg{ID: "n1", Type: "notification", From: "android-1", To: "*", Body: body(model.NotificationBody{Key: "k1", Title: "a"})}, nil)
	e.msg(t, model.Msg{ID: "n2", Type: "notification", From: "android-1", To: "*", Body: body(model.NotificationBody{Key: "k2", Title: "b"})}, nil)
	var feed struct{ Items []model.FeedItem }
	json.Unmarshal(e.req("GET", "/api/notifications", tsPeer, testKey, "").Body.Bytes(), &feed)
	if len(feed.Items) != 2 || feed.Items[0].Key != "k2" {
		t.Fatalf("feed must be newest first: %+v", feed.Items)
	}
	if w := e.req("DELETE", "/api/notifications/"+feed.Items[1].ID, local, testKey, ""); w.Code != 200 {
		t.Fatalf("delete one: %d %s", w.Code, w.Body)
	}
	e.srv.bg.Wait()
	got := e.inbox(t, "android-1")
	if len(got) != 1 || got[0].Type != "notification_dismiss" || string(got[0].Body) != `{"key":"k1"}` || got[0].To != "android-1" {
		t.Fatalf("dismiss: %+v", got)
	}
	if w := e.req("DELETE", "/api/notifications/"+feed.Items[1].ID, local, testKey, ""); w.Code != 404 {
		t.Fatalf("delete twice: %d", w.Code)
	}
	if w := e.req("DELETE", "/api/notifications", local, testKey, ""); w.Code != 200 {
		t.Fatalf("clear: %d", w.Code)
	}
	if w := e.req("GET", "/api/notifications", tsPeer, testKey, ""); !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("after clear: %s", w.Body)
	}

	// clipboard → phone
	if w := e.req("POST", "/api/clipboard", local, testKey, `{"to":"android-1"}`); w.Code != 400 {
		t.Fatalf("empty clipboard: %d", w.Code)
	}
	e.desk.clip = "copied text"
	if w := e.req("POST", "/api/clipboard", local, testKey, `{"to":"android-1"}`); w.Code != 200 {
		t.Fatalf("clipboard: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/clipboard", local, testKey, `{"to":"nope"}`); w.Code != 404 {
		t.Fatalf("clipboard to unknown: %d", w.Code)
	}
	e.desk.clipErr = errors.New("busy")
	if w := e.req("POST", "/api/clipboard", local, testKey, `{}`); w.Code != 500 {
		t.Fatalf("clipboard error: %d", w.Code)
	}
	e.srv.bg.Wait()
	got = e.inbox(t, "android-1")
	if len(got) != 1 || got[0].Type != "clipboard" || string(got[0].Body) != `{"text":"copied text"}` || got[0].FromName != "Desk" {
		t.Fatalf("clipboard msg: %+v", got)
	}

	for u, code := range map[string]int{"https://maps.google.com/?q=1,2": 200, "http://x.y": 200, "javascript:alert(1)": 400,
		"file:///C:/Windows": 400, "https://": 400, "ms-settings:privacy": 400} {
		if w := e.req("POST", "/api/app/open", local, testKey, `{"url":"`+u+`"}`); w.Code != code {
			t.Errorf("open %s: %d, want %d", u, w.Code, code)
		}
	}
	if !slices.Equal(e.desk.opened, []string{"https://maps.google.com/?q=1,2", "http://x.y"}) &&
		!slices.Equal(e.desk.opened, []string{"http://x.y", "https://maps.google.com/?q=1,2"}) {
		t.Errorf("opened %v", e.desk.opened)
	}

	// config additions
	w := e.req("PUT", "/api/config", local, testKey, `{"notify":false,"location":false}`)
	var c config.Config
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || c.Notify || c.Location {
		t.Fatalf("put config: %d %s", w.Code, w.Body)
	}
}

type fakeRinger struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeRinger) Ring(a model.Accessory) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, "ring "+a.ID)
	return nil
}

func (f *fakeRinger) Stop(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "stop "+id)
}

func (f *fakeRinger) got() []string { f.mu.Lock(); defer f.mu.Unlock(); return slices.Clone(f.calls) }

// A phone's fallback phone_action is forwarded under "control" trust (ring allowed, notify denied).
func TestPhoneActionPerm(t *testing.T) {
	if got := msgPerm(model.Msg{Type: model.MsgPhoneAction}); got != auth.PermRing {
		t.Fatalf("msgPerm(phone_action) = %q, want %q", got, auth.PermRing)
	}
}

// TestAck: a paired phone's ack for this PC (PROTOCOL 50) publishes the "ack" event; one for another device, from an
// unpaired sender or a PC, or for something else than a ring or a clipboard publishes nothing and is never relayed.
// Each is accepted, so the phone's outbox doesn't retry it.
func TestAck(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	e.phone(t, "android-2")
	pcTok := e.pair(t, "pc-2", "pc", "100.64.7.7")
	self := e.srv.cfg.ID()
	sub := e.srv.events.subscribe(&auth.Peer{Local: true})
	defer e.srv.events.unsubscribe(sub)
	ack := func(id, to, of, ackID string) string {
		b, _ := json.Marshal(model.Msg{ID: id, Type: model.MsgAck, To: to, Body: body(model.AckBody{Of: of, ID: ackID})})
		return string(b)
	}
	post := func(w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
			t.Fatalf("ack: %d %s", w.Code, w.Body)
		}
		e.srv.bg.Wait()
	}

	before := e.srv.now().UnixMilli()
	post(e.asPhone(t, "android-1", "POST", "/api/msg", ack("a1", self, "ring", "1a2b3c4d5e6f7081")))
	post(e.asPhone(t, "android-1", "POST", "/api/msg", ack("a2", self, "clipboard", "")))
	evs := takeEvents(sub, "ack")
	if len(evs) != 2 {
		t.Fatalf("events %+v", evs)
	}
	got, _ := evs[0].Data.(ackEvent)
	if got.Device != "android-1" || got.Of != "ring" || got.ID != "1a2b3c4d5e6f7081" || got.At < before || got.At > e.srv.now().UnixMilli() {
		t.Fatalf("ring ack %+v", evs[0].Data)
	}
	if j := string(must(json.Marshal(evs[1].Data))); j != fmt.Sprintf(`{"device":"android-1","of":"clipboard","at":%d}`, evs[1].Data.(ackEvent).At) {
		t.Fatalf("clipboard ack %s", j)
	}

	// another PC's, another phone's or everyone's: not handled here, not queued, not forwarded
	post(e.asPhone(t, "android-1", "POST", "/api/msg", ack("b1", "pc-other", "ring", "")))
	post(e.asPhone(t, "android-1", "POST", "/api/msg", ack("b2", "android-2", "ring", "")))
	post(e.asPhone(t, "android-1", "POST", "/api/msg", ack("b3", model.MsgToAll, "ring", "")))
	// an unpaired sender (relayed), a paired PC, an unknown "of", a junk id
	e.msg(t, model.Msg{ID: "b4", Type: model.MsgAck, From: "android-9", To: self, Body: body(model.AckBody{Of: "ring"})}, nil)
	post(e.req("POST", "/api/msg", "100.64.7.7:1", pcTok, ack("b5", self, "ring", "")))
	post(e.asPhone(t, "android-1", "POST", "/api/msg", ack("b6", self, "share", "")))
	post(e.asPhone(t, "android-1", "POST", "/api/msg", ack("b7", self, "", "")))
	post(e.asPhone(t, "android-1", "POST", "/api/msg", ack("b8", self, "ring", "bad id")))
	// a paired PC relaying one in a paired phone's name: only the phone itself vouches that it rang
	relayed, _ := json.Marshal(model.Msg{ID: "b9", Type: model.MsgAck, From: "android-1", To: self, Body: body(model.AckBody{Of: "ring"})})
	post(e.req("POST", "/api/msg", "100.64.7.7:1", pcTok, string(relayed)))
	// a body bigger than an ack needs
	big, _ := json.Marshal(model.Msg{ID: "b10", Type: model.MsgAck, To: self, Body: body(map[string]string{"of": "ring", "pad": strings.Repeat("x", maxAckBody)})})
	post(e.asPhone(t, "android-1", "POST", "/api/msg", string(big)))
	if evs := takeEvents(sub, "ack"); len(evs) != 0 {
		t.Fatalf("published %+v", evs)
	}
	if got := e.inbox(t, "android-2"); len(got) != 0 {
		t.Fatalf("relayed to a phone: %+v", got)
	}
}

// GET /api/notifications: a phone sees only what it mirrored itself; a paired PC and this PC's dashboard see every
// phone's notifications.
func TestNotificationsOnlyOwnForPhones(t *testing.T) {
	e := newEnv(t, nil)
	e.phoneAuth(t, "android-1")
	e.phoneAuth(t, "android-2")
	for i, from := range []string{"android-1", "android-2"} {
		e.msg(t, model.Msg{ID: fmt.Sprintf("n%d", i), Type: "notification", From: from, To: "self1",
			Body: body(model.NotificationBody{Key: "k" + from, App: "Chat", Title: "From " + from, Text: "code 123456"})}, nil)
	}
	froms := func(w *httptest.ResponseRecorder) []string {
		t.Helper()
		var feed struct{ Items []model.FeedItem }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &feed) != nil || feed.Items == nil {
			t.Fatalf("feed: %d %s", w.Code, w.Body)
		}
		var out []string
		for _, it := range feed.Items {
			out = append(out, it.From)
		}
		slices.Sort(out)
		return out
	}
	if got := froms(e.asPhone(t, "android-2", "GET", "/api/notifications", "")); !slices.Equal(got, []string{"android-2"}) {
		t.Fatalf("phone 2 sees %v", got)
	}
	both := []string{"android-1", "android-2"}
	if got := froms(e.req("GET", "/api/notifications", tsPeer, testKey, "")); !slices.Equal(got, both) {
		t.Fatalf("paired PC sees %v", got)
	}
	if got := froms(e.req("GET", "/api/notifications", local, testKey, "")); !slices.Equal(got, both) {
		t.Fatalf("dashboard sees %v", got)
	}
	e.phoneAuth(t, "android-3")
	if w := e.asPhone(t, "android-3", "GET", "/api/notifications", ""); !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("a phone that mirrored nothing: %s", w.Body)
	}
}

// The "notify" event follows GET /api/notifications: with two phones listening, only the phone a notification came
// from gets it; a paired PC and this PC's dashboard get every phone's; nobody without "notify" allowed gets any.
func TestNotifyEventOnlyOwnForPhones(t *testing.T) {
	e := newEnv(t, nil)
	e.phoneAuth(t, "android-1")
	e.phoneAuth(t, "android-2")
	allow := map[string]auth.Decision{auth.PermNotify: auth.Allow}
	phone1 := listen(t, e, &auth.Peer{DeviceID: "android-1", Kind: "phone", Perms: allow})
	phone2 := listen(t, e, &auth.Peer{DeviceID: "android-2", Kind: "phone", Perms: allow})
	pc := listen(t, e, &auth.Peer{DeviceID: "pc-2", Kind: "pc", Perms: allow})
	pcAsk := listen(t, e, &auth.Peer{DeviceID: "pc-3", Kind: "pc", Perms: map[string]auth.Decision{auth.PermNotify: auth.Ask}})
	dash := listen(t, e, &auth.Peer{Local: true})
	e.msg(t, model.Msg{ID: "n1", Type: "notification", From: "android-1", To: "self1",
		Body: body(model.NotificationBody{Key: "k1", App: "Chat", Title: "Bank", Text: "code 123456"})}, nil)
	e.srv.bg.Wait()
	for name, sub := range map[string]*eventSub{"phone 1": phone1, "paired PC": pc, "dashboard": dash} {
		if ev := waitEvent(t, sub, "notify"); ev.Data.(model.FeedItem).From != "android-1" {
			t.Fatalf("%s: %+v", name, ev)
		}
	}
	for name, sub := range map[string]*eventSub{"phone 2": phone2, "PC without notify": pcAsk} {
		for len(sub.ch) > 0 {
			if ev := <-sub.ch; ev.Type == "notify" {
				t.Fatalf("%s got another phone's notification: %+v", name, ev)
			}
		}
	}
}
