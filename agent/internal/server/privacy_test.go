// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

func decodePrivacy(t *testing.T, body string) privacyView {
	t.Helper()
	var v privacyView
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("view %q: %v", body, err)
	}
	return v
}

func TestPrivacyMode(t *testing.T) {
	e := newEnv(t, nil)
	w := e.req("GET", "/api/privacy", local, testKey, "")
	if v := decodePrivacy(t, w.Body.String()); w.Code != 200 || v.On || !v.Auto || v.Paused {
		t.Fatalf("default: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/privacy", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("privacy from another device: %d", w.Code)
	}
	w = e.req("PUT", "/api/privacy", local, testKey, `{"on":true}`)
	if v := decodePrivacy(t, w.Body.String()); !v.On || !v.Manual {
		t.Fatalf("on: %s", w.Body)
	}
	if !e.srv.privacyOn() {
		t.Error("privacyOn")
	}
	if err := e.srv.TogglePrivacy(); err != nil || e.srv.privacyOn() {
		t.Errorf("toggle off: %v %v", err, e.srv.privacyOn())
	}
}

func TestPrivacyWhileSharing(t *testing.T) {
	old := shareDetect
	t.Cleanup(func() { shareDetect = old })
	shareDetect = func() string { return "Zoom" }
	e := newEnv(t, nil)
	st := e.srv.priv()
	st.mu.Lock()
	st.sharing = shareDetect()
	st.mu.Unlock()
	v := e.srv.privacyView()
	if !v.On || v.Manual || v.SharingWith != "Zoom" {
		t.Fatalf("sharing: %+v", v)
	}
	// a card with a code stays off the island, other cards still show
	e.srv.ShowCard(platform.IslandCard{ID: "otp-1", Kind: "otp", Title: "123456"}, nil)
	e.srv.ShowCard(platform.IslandCard{ID: "i-1", Kind: "info", Title: "hi"}, nil)
	if cs := e.srv.Cards(); len(cs) != 1 || cs[0].ID != "i-1" {
		t.Errorf("cards: %+v", cs)
	}
	w := e.req("PUT", "/api/privacy", local, testKey, `{"on":false}`)
	if v := decodePrivacy(t, w.Body.String()); v.On || v.Auto {
		t.Errorf("switched off while sharing: %s", w.Body)
	}
}

func TestPause(t *testing.T) {
	e := newEnv(t, nil)
	if w := e.req("PUT", "/api/pause", local, testKey, `{"hours":30}`); w.Code != 400 {
		t.Errorf("30 hours: %d", w.Code)
	}
	w := e.req("PUT", "/api/pause", local, testKey, `{"hours":6}`)
	v := decodePrivacy(t, w.Body.String())
	if w.Code != 200 || !v.Paused || v.PausedUntil == nil || v.PausedUntil.Sub(e.srv.opt.Now()) < 5*time.Hour {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}
	w = e.req("GET", "/api/status", tsPeer, testKey, "")
	if w.Code != 503 || !strings.Contains(w.Body.String(), `"paused":true`) || !strings.Contains(errorOf(t, w), "paused") {
		t.Errorf("a paired device while paused: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/privacy", local, testKey, ""); w.Code != 200 {
		t.Errorf("this PC's dashboard while paused: %d", w.Code)
	}
	e.srv.ShowCard(platform.IslandCard{ID: "i-1", Kind: "info", Title: "hi"}, nil)
	if len(e.srv.Cards()) != 0 {
		t.Error("a card while paused")
	}
	if w := e.req("DELETE", "/api/pause", local, testKey, ""); w.Code != 200 || decodePrivacy(t, w.Body.String()).Paused {
		t.Errorf("resume: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/status", tsPeer, testKey, ""); w.Code != 200 {
		t.Errorf("after resume: %d", w.Code)
	}
}

// "Turn Orbit off" (PROTOCOL 48.2): a pause with no end that lasts over a restart.
func TestTurnOrbitOff(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	w := e.req("PUT", "/api/pause", local, testKey, `{"off":true}`)
	v := decodePrivacy(t, w.Body.String())
	if w.Code != 200 || !v.Paused || !v.Off || v.PausedUntil != nil {
		t.Fatalf("off: %d %s", w.Code, w.Body)
	}
	if c := e.cfg.Get().Privacy; !c.Off || c.PausedUntil != nil {
		t.Fatalf("config %+v", c)
	}
	// a paired device gets the pause's 503, worded for off: no "until"
	w = e.req("GET", "/api/status", tsPeer, testKey, "")
	if w.Code != 503 || errorOf(t, w) != "Orbithread is off on Desk." || !strings.Contains(w.Body.String(), `"off":true`) ||
		strings.Contains(w.Body.String(), "until") || w.Header().Get("Retry-After") == "" {
		t.Errorf("a paired device while off: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/msg", tsPeer, testKey, `{"id":"o1","type":"ring","from":"peer1","to":"self1"}`); w.Code != 503 {
		t.Errorf("a message while off: %d", w.Code)
	}
	// nothing is sent: a message from this PC to a phone never reaches its inbox (checked after turning on)
	e.localMsg(t, model.Msg{ID: "c1", Type: model.MsgRing, To: "android-1"})
	// nothing shows; the dashboard here keeps working; refusals say off
	e.srv.ShowCard(platform.IslandCard{ID: "i-1", Kind: "info", Title: "hi"}, nil)
	if len(e.srv.Cards()) != 0 {
		t.Error("a card while off")
	}
	if w := e.req("GET", "/api/privacy", local, testKey, ""); w.Code != 200 {
		t.Errorf("dashboard while off: %d", w.Code)
	}
	if _, err := e.srv.voiceRun("lock"); err == nil || err.Error() != "Orbithread is off" {
		t.Errorf("voice while off: %v", err)
	}
	// still off much later: no end
	now := e.srv.opt.Now
	e.srv.opt.Now = func() time.Time { return now().Add(30 * 24 * time.Hour) }
	if !e.srv.paused() || !e.srv.privacyView().Off {
		t.Error("off ended by itself")
	}
	e.srv.opt.Now = now
	// the config event tells the dashboards
	if ev := e.srv.configEvent(e.cfg.Get()); !ev.Paused || !ev.OrbitOff {
		t.Errorf("event %+v", ev)
	}
	// turning on brings it back; feature switches are untouched
	e.cfg.Update(func(c *config.Config) error { c.FeaturesOff = []string{"files"}; return nil })
	w = e.req("DELETE", "/api/pause", local, testKey, "")
	if v := decodePrivacy(t, w.Body.String()); w.Code != 200 || v.Paused || v.Off {
		t.Errorf("on: %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/status", tsPeer, testKey, ""); w.Code != 200 {
		t.Errorf("after turning on: %d", w.Code)
	}
	if got := e.cfg.Get().FeaturesOff; !slices.Equal(got, []string{"files"}) {
		t.Errorf("feature switches changed: %v", got)
	}
	e.localMsg(t, model.Msg{ID: "c2", Type: model.MsgRing, To: "android-1"})
	if got := msgIDs(e.inbox(t, "android-1")); !slices.Equal(got, []string{"c2"}) {
		t.Errorf("the phone's inbox after turning on: %v (c1 was sent while off)", got)
	}
}

// The timed pause works as before, and picking one while off replaces off.
func TestTimedPauseUnchangedByOff(t *testing.T) {
	e := newEnv(t, nil)
	e.req("PUT", "/api/pause", local, testKey, `{"off":true}`)
	w := e.req("PUT", "/api/pause", local, testKey, `{"hours":1}`)
	v := decodePrivacy(t, w.Body.String())
	if w.Code != 200 || !v.Paused || v.Off || v.PausedUntil == nil {
		t.Fatalf("pause while off: %d %s", w.Code, w.Body)
	}
	w = e.req("GET", "/api/status", tsPeer, testKey, "")
	if w.Code != 503 || !strings.Contains(errorOf(t, w), "paused on Desk until") || !strings.Contains(w.Body.String(), `"until"`) ||
		strings.Contains(w.Body.String(), `"off"`) {
		t.Errorf("timed pause refusal: %s", w.Body)
	}
	if _, err := e.srv.voiceRun("lock"); err == nil || err.Error() != "Orbithread is paused" {
		t.Errorf("voice while paused: %v", err)
	}
	e.srv.opt.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if e.srv.paused() {
		t.Error("the timed pause didn't end")
	}
}

// Off over a restart: written to config.json, read back off.
func TestOffSurvivesARestart(t *testing.T) {
	path := t.TempDir() + "/config.json"
	st, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Update(func(c *config.Config) error { c.Privacy.Off = true; return nil }); err != nil {
		t.Fatal(err)
	}
	again, _, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if p := again.Get().Privacy; !p.Off || !p.Paused(time.Now().Add(365*24*time.Hour)) {
		t.Errorf("after a restart: %+v", p)
	}
}

// Turning off during a meeting asks first; the answer names it.
func TestTurnOffAsksDuringAMeeting(t *testing.T) {
	e := newEnv(t, nil)
	v := e.srv.voice()
	v.meet.mu.Lock()
	v.meet.run = &meetRun{rec: &meetRec{state: recOn}}
	v.meet.mu.Unlock()
	w := e.req("PUT", "/api/pause", local, testKey, `{"off":true}`)
	if w.Code != 409 || errorOf(t, w) != "A meeting is being recorded. Stop it and turn Orbithread off?" || !strings.Contains(w.Body.String(), `"meeting":"record"`) {
		t.Errorf("during a recording: %d %s", w.Code, w.Body)
	}
	if e.cfg.Get().Privacy.Off {
		t.Error("turned off without asking")
	}
	v.meet.mu.Lock()
	v.meet.run = &meetRun{}
	v.meet.mu.Unlock()
	if w := e.req("PUT", "/api/pause", local, testKey, `{"off":true}`); w.Code != 409 || !strings.Contains(w.Body.String(), `"meeting":"listen"`) {
		t.Errorf("during a meeting: %d %s", w.Code, w.Body)
	}
	v.meet.mu.Lock()
	v.meet.run = nil
	v.meet.mu.Unlock()
}

// A phone that turns Orbit off says so once (PROTOCOL 11.1): Off at once, offline and not an error, nothing kept to
// ring it, until a report without "off".
func TestPhoneTurnedOff(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "android-7")
	ip, tok := e.phoneAuth(t, "android-7")
	dev := func() model.Device {
		t.Helper()
		d, ok := e.srv.reg.Device("android-7")
		if !ok {
			t.Fatal("no phone")
		}
		return d
	}
	if d := dev(); !d.Online || d.Off {
		t.Fatalf("on: %+v", d)
	}
	bye := `{"id":"android-7","name":"Phone android-7","kind":"phone","os":"android","version":"5.0","time":"2026-01-01T00:00:00Z","network":{"type":"unknown"},"off":true}`
	if w := e.req("POST", "/api/report", ip+":1", tok, bye); w.Code != 200 {
		t.Fatalf("goodbye: %d %s", w.Code, w.Body)
	}
	if d := dev(); d.Online || !d.Off || d.Battery != nil || len(d.Actions) != 0 {
		t.Fatalf("off: %+v", d)
	}
	if w := e.req("GET", "/api/devices", local, testKey, ""); !strings.Contains(w.Body.String(), `"off":true`) {
		t.Fatalf("the device list doesn't say off: %s", w.Body)
	}
	if w := e.req("POST", "/api/devices/android-7/action", local, testKey, `{"action":"ring"}`); w.Code != 409 || !strings.Contains(w.Body.String(), "Orbithread is off on Phone android-7") {
		t.Fatalf("ring an off phone: %d %s", w.Code, w.Body)
	}
	e.srv.send(e.srv.newMsg(model.MsgRing, "android-7", model.RingBody{}))
	e.srv.send(e.srv.newMsg(model.MsgAgentCall, model.MsgToAll, map[string]string{"id": "q1"}))
	e.srv.send(e.srv.newMsg(model.MsgAlert, model.MsgToAll, map[string]string{"text": "kept"}))
	e.srv.bg.Wait()
	// back on: an ordinary report, then the inbox catches up, without the rings
	body, _ := json.Marshal(model.Report{ID: "android-7", Name: "Phone android-7", Kind: "phone"})
	if w := e.req("POST", "/api/report", ip+":1", tok, string(body)); w.Code != 200 {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}
	if d := dev(); !d.Online || d.Off {
		t.Fatalf("on again: %+v", d)
	}
	var types []string
	for _, m := range e.inbox(t, "android-7") {
		types = append(types, m.Type)
	}
	if !slices.Equal(types, []string{model.MsgAlert}) {
		t.Fatalf("kept for the phone while it was off: %v", types)
	}
}
