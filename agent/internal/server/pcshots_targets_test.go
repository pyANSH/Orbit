// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// PROTOCOL 31.4: screenshots from other devices, Copy first; the switch of this PC's own in config.json.

func TestPCShotsMigratePhone(t *testing.T) {
	c := config.Memory(config.Config{ID: "self1", PCShots: config.PCShots{On: true, Phone: "ph1"}}).Get()
	if c.PCShots.Phone != "" || strings.Join(c.PCShots.Targets, ",") != "ph1" || !c.PCShots.On {
		t.Fatalf("migrated %+v", c.PCShots)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"id":"self1","pcShots":{"on":true,"phone":"ph1","targets":["pc1","pc1"," "]}}`), 0o600)
	st, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Get().PCShots; got.Phone != "" || strings.Join(got.Targets, ",") != "pc1" { // a list already there wins
		t.Fatalf("loaded %+v", got)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), `"phone"`) {
		t.Fatalf("phone kept: %s", raw)
	}
}

// On is the default; what was turned off by hand stays off.
func TestPCShotsDefault(t *testing.T) {
	for raw, on := range map[string]bool{
		`{"id":"self1"}`:                                         true, // before 4.0
		`{"id":"self1","pcShots":{}}`:                            true, // never turned on: the old default wasn't stored
		`{"id":"self1","pcShots":{"on":true,"targets":["pc1"]}}`: true,
		`{"id":"self1","pcShots":{"targets":["pc1"]}}`:           false, // devices picked, switched off
		`{"id":"self1","pcShots":{"on":false}}`:                  false,
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		os.WriteFile(path, []byte(raw), 0o600)
		c, err := config.Read(path)
		if err != nil || c.PCShots.On != on {
			t.Errorf("read %s: on %v, %v", raw, c.PCShots.On, err)
		}
		st, _, err := config.Load(path)
		if err != nil || st.Get().PCShots.On != on {
			t.Fatalf("%s: on %v, %v", raw, st.Get().PCShots.On, err)
		}
		st.Update(func(c *config.Config) error { c.PCShots.On = false; c.WatchDownloads = false; return nil })
		if st, _, _ = config.Load(path); st.Get().PCShots.On || st.Get().WatchDownloads {
			t.Errorf("%s: turned off, on after a restart", raw)
		}
	}
}

// POST /api/shots/in: paired PCs only, perm files (ask prompts), signature sniff, 25 MB, the §29.3 settings.
func TestShotsIn(t *testing.T) {
	e := newShotEnv(t)
	in := func(remote, key string, body []byte, length int64) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://100.64.0.1:47800/api/shots/in", bytes.NewReader(body))
		r.RemoteAddr = remote
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set(nameHeader, url.QueryEscape("Screenshot 2026-11-05 013210.png"))
		r.Header.Set("X-Orbit-From-Kind", "pc")
		if length != 0 {
			r.ContentLength = length
		}
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		return w
	}
	pngData := testPNG(t)
	w := in(tsPeer, testKey, pngData, 0)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"saved":"Screenshot 2026-11-05 013210.png"`) {
		t.Fatalf("from a PC: %d %s", w.Code, w.Body)
	}
	if b, err := os.ReadFile(filepath.Join(e.pics, "Orbit Screenshots", "Screenshot 2026-11-05 013210.png")); err != nil || !bytes.Equal(b, pngData) {
		t.Fatalf("saved: %v", err)
	}
	cards := e.srv.Cards()
	if len(cards) != 1 || cards[0].Title != "Screenshot from Peer PC" || cards[0].Icon != "monitor" || cards[0].Buttons[0].ID != "copy" ||
		!cards[0].Buttons[0].Primary || cards[0].Buttons[1].ID != "open" || cards[0].Buttons[2].ID != "show" {
		t.Fatalf("card %+v", cards)
	}
	// Copy puts it on the clipboard (privately: the real function marks it so)
	e.mu.Lock()
	before := len(e.clips)
	e.mu.Unlock()
	e.srv.cardClicked(cards[0].ID, "copy")
	e.mu.Lock()
	if len(e.clips) != before+1 || !bytes.Equal(e.clips[len(e.clips)-1], pngData) {
		t.Fatalf("copy: %d clips", len(e.clips))
	}
	e.mu.Unlock()
	// a phone, and this PC itself, use their own routes
	r := e.phoneReq("POST", "/api/shots/in", bytes.NewReader(pngData))
	pw := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(pw, r)
	if pw.Code != 403 {
		t.Fatalf("phone: %d", pw.Code)
	}
	if w := e.req("POST", "/api/shots/in", local, "session", string(pngData)); w.Code != 403 {
		t.Fatalf("local: %d", w.Code)
	}
	if w := in(tsPeer, "wrong-token-0123456789abcdefghijklmnop", pngData, 0); w.Code != 401 {
		t.Fatalf("bad token: %d", w.Code)
	}
	// not an image, too large
	if w := in(tsPeer, testKey, []byte("GIF89a not this"), 0); w.Code != 415 {
		t.Fatalf("gif: %d", w.Code)
	}
	if w := in(tsPeer, testKey, pngData, maxShot+1); w.Code != 413 {
		t.Fatalf("26 MB: %d", w.Code)
	}
	// a real screenshot is far over the 64 KB API body cap: the route gets the 25 MB one (like /api/phone/screenshot)
	big := append(append([]byte{}, pngData...), make([]byte, 2<<20)...)
	if w := in(tsPeer, testKey, big, 0); w.Code != 200 {
		t.Fatalf("2 MB: %d %s", w.Code, w.Body)
	}
	// permission: deny, then ask (refused, allowed)
	oldC := auth.Consent
	allow, asked := false, 0
	auth.Consent = func(peer, perm, detail string) (bool, bool) { asked++; return allow, false }
	t.Cleanup(func() { auth.Consent = oldC })
	e.setPerm("peer1", auth.PermFiles, auth.Deny)
	if w := in(tsPeer, testKey, pngData, 0); w.Code != 403 || asked != 0 {
		t.Fatalf("deny: %d asked %d", w.Code, asked)
	}
	e.setPerm("peer1", auth.PermFiles, auth.Ask)
	if w := in(tsPeer, testKey, pngData, 0); w.Code != 403 || asked != 1 {
		t.Fatalf("ask, refused: %d asked %d", w.Code, asked)
	}
	allow = true
	if w := in(tsPeer, testKey, pngData, 0); w.Code != 200 || asked != 2 {
		t.Fatalf("ask, allowed: %d asked %d", w.Code, asked)
	}
	// off on this PC: 409 (the sender shows "Off on <PC>")
	e.cfg.Update(func(c *config.Config) error { c.Screenshots.Off = true; return nil })
	if w := in(tsPeer, testKey, pngData, 0); w.Code != 409 {
		t.Fatalf("off: %d", w.Code)
	}
}

// The clipboard writes of received screenshots are private ones (not in clipboard history or sync).
func TestShotCopyPrivate(t *testing.T) {
	if reflect.ValueOf(shotClipboard).Pointer() != reflect.ValueOf(platform.SetClipboardImagePrivate).Pointer() {
		t.Fatal("received screenshots go on the clipboard as normal clips")
	}
}

// phone_shot: a phone's screenshot to another phone through this PC (PROTOCOL 31.4).
func TestPhoneShotRelay(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "ph1")
	e.phone(t, "ph2")
	post := func(from, to, typ string) int {
		m, _ := json.Marshal(model.Msg{ID: fmt.Sprint("m", time.Now().UnixNano()), Type: typ, To: to, From: "spoofed", RelayedBy: "x",
			Body: body(map[string]any{"name": "Screenshot.png", "size": 10, "sha256": "ab", "mime": "image/png"})})
		if from == "pc" {
			return e.req("POST", "/api/msg", tsPeer, testKey, string(m)).Code
		}
		return e.asPhone(t, from, "POST", "/api/msg", string(m)).Code
	}
	if code := post("ph1", "ph2", model.MsgPhoneShot); code != 200 {
		t.Fatalf("ph1 → ph2: %d", code)
	}
	e.srv.bg.Wait()
	var got *model.Msg
	for _, m := range e.inbox(t, "ph2") {
		if m.Type == model.MsgPhoneShot {
			got = &m
		}
	}
	if got == nil || got.From != "ph1" || got.Origin != model.OriginRemote || got.RelayedBy != "" {
		t.Fatalf("ph2 got %+v", got)
	}
	for _, c := range []struct{ from, to string }{{"ph1", "*"}, {"ph1", "ph1"}, {"ph1", "peer1"}, {"ph1", "self1"}} {
		if code := post(c.from, c.to, model.MsgPhoneShot); code != 400 {
			t.Errorf("%s → %s: %d", c.from, c.to, code)
		}
	}
	if code := post("pc", "ph2", model.MsgPhoneShot); code != 403 {
		t.Errorf("from a PC: %d", code)
	}
	e.setPerm("ph1", auth.PermFiles, auth.Deny)
	if code := post("ph1", "ph2", model.MsgPhoneShot); code != 403 {
		t.Errorf("files denied: %d", code)
	}
	if code := post("ph2", "ph1", model.MsgMediaLink); code != 403 {
		t.Errorf("media_link from a phone: %d", code)
	}
}
