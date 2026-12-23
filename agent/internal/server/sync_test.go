// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/voice"
)

// syncClock is a settable Options.Now.
type syncClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *syncClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *syncClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newSyncEnv(t *testing.T, media, dnd bool) (*env, *syncClock) {
	t.Helper()
	clk := &syncClock{t: t0()}
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = clk.now })
	e.cfg.Update(func(c *config.Config) error { c.Sync = config.Sync{Media: media, DND: dnd}; return nil })
	return e, clk
}

func ofType(ms []model.Msg, typ string) []model.Msg {
	return slices.DeleteFunc(slices.Clone(ms), func(m model.Msg) bool { return m.Type != typ })
}

func playing(app string) *model.Media {
	return &model.Media{App: app, Title: "Song", State: model.MediaPlaying}
}

// TestSyncPlayStart: only local, user-initiated play-starts on this PC send media_sync — not the first reading,
// not pauses, not a play-start Orbit caused (remote control, call resume, a media_sync it applied), not while a
// call is in progress, not with the switch off.
func TestSyncPlayStart(t *testing.T) {
	e, clk := newSyncEnv(t, true, false)
	e.phone(t, "android-1")
	paused := &model.Media{App: "Spotify", State: model.MediaPaused}

	if e.srv.observeMedia(playing("Spotify")) != nil {
		t.Fatal("the first reading is a baseline")
	}
	if e.srv.observeMedia(paused) != nil {
		t.Fatal("a pause never syncs")
	}
	clk.add(time.Second)
	b := e.srv.observeMedia(playing("Spotify"))
	if b == nil || b.Device != "self1" || b.App != "Spotify" || !b.At.Equal(clk.now()) {
		t.Fatalf("play-start: %+v", b)
	}
	e.srv.bg.Wait()
	in := ofType(e.inbox(t, "android-1"), model.MsgMediaSync)
	var got model.MediaSyncBody
	if len(in) != 1 || in[0].To != "*" || json.Unmarshal(in[0].Body, &got) != nil || got.Device != "self1" {
		t.Fatalf("inbox %+v", in)
	}
	if e.srv.observeMedia(playing("Spotify")) != nil {
		t.Fatal("still playing is not a new start")
	}

	// Orbit-issued: a media command within 5 s explains the play-start
	e.srv.observeMedia(paused)
	e.srv.markOrbitMedia()
	clk.add(4 * time.Second)
	if e.srv.observeMedia(playing("Spotify")) != nil {
		t.Fatal("a play-start Orbithread caused was sent")
	}
	e.srv.observeMedia(paused)
	clk.add(2 * time.Second) // 6 s after the command: the user's own
	if e.srv.observeMedia(playing("Spotify")) == nil {
		t.Fatal("user play-start after the window not sent")
	}

	// appliedFromSync
	e.srv.observeMedia(paused)
	e.srv.sync.mu.Lock()
	e.srv.sync.appliedMedia = clk.now()
	e.srv.sync.mu.Unlock()
	if e.srv.observeMedia(playing("Spotify")) != nil {
		t.Fatal("echo of a sync-applied change")
	}

	// switch off
	clk.add(time.Minute)
	e.srv.observeMedia(paused)
	e.cfg.Update(func(c *config.Config) error { c.Sync.Media = false; return nil })
	if e.srv.observeMedia(playing("Spotify")) != nil {
		t.Fatal("sent with sync off")
	}
	e.srv.bg.Wait()
}

// TestSyncMediaReceive: a media_sync pauses this PC's playing media when it started earlier; an older one, our
// own device id, a duplicate and the switch off do nothing. Receiving cancels a call's resume.
func TestSyncMediaReceive(t *testing.T) {
	e, clk := newSyncEnv(t, true, false)
	f := &fakeMedia{info: &platform.MediaInfo{App: "Spotify", Title: "Song", State: model.MediaPlaying}}
	useFakeMedia(t, f)
	e.phoneAuth(t, "android-1")
	e.srv.observeMedia(nil)
	clk.add(time.Second)
	e.srv.observeMedia(playing("Spotify")) // this PC started at t0+1s
	start := clk.now()
	send := func(id string, at time.Time, dev string) {
		e.msg(t, model.Msg{ID: id, Type: model.MsgMediaSync, From: "android-1", To: "*",
			Body: body(model.MediaSyncBody{Device: dev, App: "YouTube", At: at})}, nil)
	}
	clk.add(10 * time.Second)
	send("m1", start.Add(-time.Second), "android-1") // started before us: ignored
	send("m2", clk.now(), "self1")                   // claims to be us: ignored
	if len(f.actions) != 0 {
		t.Fatalf("paused for an older / own message: %v", f.actions)
	}
	e.srv.calls.media.do(func() { e.srv.calls.media.paused = "Spotify!" })
	send("m3", clk.now(), "android-1")
	send("m3", clk.now(), "android-1") // the same message over the phone link: deduped
	if !slices.Equal(f.actions, []string{"pause@0s"}) {
		t.Fatalf("actions %v", f.actions)
	}
	for !e.srv.calls.media.idle() {
		time.Sleep(time.Millisecond)
	}
	if e.srv.calls.media.paused != "" {
		t.Fatal("a call would resume media another device took over")
	}
	// the pause it made is appliedFromSync, and a play-start right after is Orbit's
	f.info.State = model.MediaPaused
	e.srv.observeMedia(&model.Media{State: model.MediaPaused})
	if e.srv.observeMedia(playing("Spotify")) != nil {
		t.Fatal("echo after applying")
	}
	// a future `at` is clamped to now + 2 s
	if at := syncAt(clk.now().Add(time.Hour), clk.now(), clk.now()); !at.Equal(clk.now().Add(syncSkew)) {
		t.Fatalf("clamp %v", at)
	}
	// switch off: nothing
	f.info.State = model.MediaPlaying
	e.srv.staleMedia()
	e.cfg.Update(func(c *config.Config) error { c.Sync.Media = false; return nil })
	clk.add(time.Minute)
	send("m4", clk.now(), "android-1")
	if len(f.actions) != 1 {
		t.Fatalf("paused with sync off: %v", f.actions)
	}
}

// TestSyncPerms: the sync messages need the media permission, so "control" trust devices take part.
func TestSyncPerms(t *testing.T) {
	for _, typ := range []string{model.MsgMediaSync, model.MsgDNDSync, model.MsgSyncSettings, model.MsgDNDSet} {
		if p := msgPerm(model.Msg{Type: typ}); p != auth.PermMedia {
			t.Errorf("%s needs %s", typ, p)
		}
		if auth.TrustPerms("control", "phone")[auth.PermMedia] != auth.Allow {
			t.Fatal("control trust lacks media")
		}
	}
	e, _ := newSyncEnv(t, true, true)
	ip, tok := e.phoneAuth(t, "android-1")
	e.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == "android-1" {
				c.Devices[i].Perms[auth.PermMedia] = auth.Deny
			}
		}
		return nil
	})
	m := `{"id":"p1","type":"sync_settings","to":"*","body":{"media":false,"dnd":false,"at":"2026-11-01T10:00:00Z"}}`
	if w := e.req("POST", "/api/msg", ip+":1", tok, m); w.Code != 403 {
		t.Fatalf("denied media perm: %d", w.Code)
	}
	if c := e.cfg.Get(); !c.Sync.Media {
		t.Fatal("settings changed without permission")
	}
}

// TestSyncSettings: a user change in PUT /api/config stamps `at` and broadcasts sync_settings; a received one
// applies only when newer and is never re-broadcast.
func TestSyncSettings(t *testing.T) {
	e, clk := newSyncEnv(t, false, false)
	e.phone(t, "android-1")
	e.phone(t, "android-2")
	if w := e.req("PUT", "/api/config", local, "session", `{"sync":{"media":true}}`); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	e.srv.bg.Wait()
	c := e.cfg.Get()
	if !c.Sync.Media || c.Sync.DND || !c.Sync.At.Equal(clk.now()) {
		t.Fatalf("sync %+v", c.Sync)
	}
	in := ofType(e.inbox(t, "android-1"), model.MsgSyncSettings)
	var b model.SyncSettingsBody
	if len(in) != 1 || json.Unmarshal(in[0].Body, &b) != nil || !b.Media || b.DND || !b.At.Equal(clk.now()) {
		t.Fatalf("broadcast %+v", in)
	}
	e.inbox(t, "android-2")
	// the same values again: no broadcast
	e.req("PUT", "/api/config", local, "session", `{"sync":{"media":true}}`)
	e.srv.bg.Wait()
	if n := len(ofType(e.inbox(t, "android-1"), model.MsgSyncSettings)); n != 0 {
		t.Fatalf("unchanged flags broadcast %d", n)
	}

	settings := func(id string, media, dnd bool, at time.Time) {
		e.msg(t, model.Msg{ID: id, Type: model.MsgSyncSettings, From: "android-1", To: "*",
			Body: body(model.SyncSettingsBody{Media: media, DND: dnd, At: at})}, nil)
	}
	settings("s1", false, true, clk.now().Add(-time.Second)) // older than ours
	if c := e.cfg.Get(); !c.Sync.Media || c.Sync.DND {
		t.Fatalf("older settings applied: %+v", c.Sync)
	}
	clk.add(time.Minute)
	settings("s2", false, true, clk.now())
	if c := e.cfg.Get(); c.Sync.Media || !c.Sync.DND || !c.Sync.At.Equal(clk.now()) {
		t.Fatalf("newer settings not applied: %+v", c.Sync)
	}
	// relayed to the other phone as is, nothing new from this PC
	in = e.inbox(t, "android-2")
	if ids := msgIDs(ofType(in, model.MsgSyncSettings)); !slices.Equal(ids, []string{"s1", "s2"}) {
		t.Fatalf("relay %v", ids)
	}
	if n := len(ofType(e.inbox(t, "android-1"), model.MsgSyncSettings)); n != 0 {
		t.Fatalf("re-broadcast %d", n)
	}
	// Android's `at` carries milliseconds (RFC 3339 with fraction)
	clk.add(time.Minute)
	at := clk.now().Add(-123 * time.Millisecond)
	raw := `{"id":"s3","type":"sync_settings","to":"*","body":{"media":true,"dnd":false,"at":"` + at.Format(time.RFC3339Nano) + `"}}`
	if w := e.asPhone(t, "android-1", "POST", "/api/msg", raw); w.Code != 200 {
		t.Fatalf("phone settings: %d", w.Code)
	}
	e.srv.bg.Wait()
	if c := e.cfg.Get(); !c.Sync.Media || c.Sync.DND || !c.Sync.At.Equal(at) {
		t.Fatalf("millisecond at: %+v", c.Sync)
	}
}

// TestSyncDND: Windows can't switch DND → following another device keeps Orbit's toasts quiet; where it can,
// the change is applied and its echo suppressed; local changes are sent; older messages lose.
func TestSyncDND(t *testing.T) {
	settable, set := false, []bool{}
	oldR, oldS, oldOK := dndRead, dndSet, dndSettable
	t.Cleanup(func() { dndRead, dndSet, dndSettable = oldR, oldS, oldOK })
	dndRead = func() (bool, bool) { return false, true }
	dndSet = func(on bool) error { set = append(set, on); return nil }
	dndSettable = func() bool { return settable }

	e, clk := newSyncEnv(t, false, true)
	e.phone(t, "android-1")
	e.rename("android-1", "Pixel")
	e.srv.observeDND(false, true) // baseline
	dnd := func(id string, on bool, at time.Time) {
		e.msg(t, model.Msg{ID: id, Type: model.MsgDNDSync, From: "android-1", To: "*",
			Body: body(model.DNDSyncBody{On: on, Device: "android-1", At: at})}, nil)
	}
	dnd("d1", true, clk.now())
	if d := e.srv.dndStatus(); d.DND == nil || !*d.DND || d.DNDFollowing != "Pixel" || d.DNDSettable {
		t.Fatalf("following: %+v", d)
	}
	e.srv.notify(platform.Note{Title: "quiet"})
	if len(e.desk.titles()) != 0 || len(set) != 0 {
		t.Fatalf("toast during DND %v, set %v", e.desk.titles(), set)
	}
	dnd("d0", false, clk.now().Add(-time.Second)) // older: ignored
	if !e.srv.dndQuiet() {
		t.Fatal("older dnd_sync applied")
	}
	clk.add(time.Second)
	dnd("d2", false, clk.now())
	if e.srv.dndQuiet() {
		t.Fatal("still quiet after DND off")
	}
	e.srv.notify(platform.Note{Title: "loud"})
	if len(e.desk.titles()) != 1 {
		t.Fatal("toast after DND off")
	}

	// settable: applied, and the change it causes isn't sent back
	settable = true
	clk.add(time.Second)
	dnd("d3", true, clk.now())
	if !slices.Equal(set, []bool{true}) {
		t.Fatalf("set %v", set)
	}
	if e.srv.observeDND(true, true) != nil {
		t.Fatal("echo of an applied dnd_sync")
	}
	e.inbox(t, "android-1")
	clk.add(10 * time.Second)
	b := e.srv.observeDND(false, true) // the user switched it off here
	if b == nil || b.On || b.Device != "self1" {
		t.Fatalf("local change: %+v", b)
	}
	e.srv.bg.Wait()
	if n := len(ofType(e.inbox(t, "android-1"), model.MsgDNDSync)); n != 1 {
		t.Fatalf("dnd_sync sent %d", n)
	}
	dnd("d4", true, clk.now().Add(-5*time.Second)) // older than the local change
	if len(set) != 1 {
		t.Fatalf("older message switched DND: %v", set)
	}
	// sync off: nothing is sent or applied
	e.cfg.Update(func(c *config.Config) error { c.Sync.DND = false; return nil })
	clk.add(time.Minute)
	if e.srv.observeDND(true, true) != nil {
		t.Fatal("sent with sync off")
	}
	dnd("d5", false, clk.now())
	if len(set) != 1 {
		t.Fatal("applied with sync off")
	}
}

// TestSyncDNDEverywhere: with Do Not Disturb sync on, a pause by hand, the quiet hours beginning or ending and an "off"
// by hand reach every device; another device's "off" wins over this PC's pause and hours, and isn't sent back.
func TestSyncDNDEverywhere(t *testing.T) {
	oldR, oldS, oldOK := dndRead, dndSet, dndSettable
	t.Cleanup(func() { dndRead, dndSet, dndSettable = oldR, oldS, oldOK })
	var set []bool
	dndRead = func() (bool, bool) { return false, true }
	dndSet = func(on bool) error { set = append(set, on); return nil }
	dndSettable = func() bool { return true }

	e, clk := newSyncEnv(t, false, true)
	e.phone(t, "android-1")
	sent := func() (out []bool) {
		e.srv.bg.Wait()
		for _, m := range ofType(e.inbox(t, "android-1"), model.MsgDNDSync) {
			var b model.DNDSyncBody
			json.Unmarshal(m.Body, &b)
			out = append(out, b.On)
		}
		return out
	}
	e.srv.observeDND(false, true)
	e.srv.observeQuiet() // baselines
	if err := e.srv.ToggleDND(); err != nil || !e.srv.dndOn() {
		t.Fatalf("a pause by hand: %v", err)
	}
	if got := sent(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("a pause by hand sent %v", got)
	}
	clk.add(time.Minute)
	if err := e.srv.ToggleDND(); err != nil || e.srv.dndOn() {
		t.Fatalf("off by hand: %v", err)
	}
	e.srv.observeQuiet()
	if got := sent(); !slices.Equal(got, []bool{false}) {
		t.Fatalf("off by hand sent %v", got)
	}
	// the quiet hours begin (a routine) …
	from := clk.now().Add(time.Hour)
	e.cfg.Update(func(c *config.Config) error {
		c.Popups.Quiet = config.Quiet{Hours: true, From: from.Format("15:04"), To: from.Add(8 * time.Hour).Format("15:04")}
		return nil
	})
	if e.srv.observeQuiet() != nil {
		t.Fatal("sent before the hours")
	}
	clk.add(2 * time.Hour)
	if b := e.srv.observeQuiet(); b == nil || !b.On || !e.srv.dndOn() {
		t.Fatalf("the hours beginning: %+v", b)
	}
	sent()
	// … and a phone turns it off: that wins until the hours end, and isn't echoed
	clk.add(time.Minute)
	e.msg(t, model.Msg{ID: "x1", Type: model.MsgDNDSync, From: "android-1", To: "*",
		Body: body(model.DNDSyncBody{On: false, Device: "android-1", At: clk.now()})}, nil)
	if e.srv.dndOn() || e.srv.observeQuiet() != nil || len(sent()) != 0 {
		t.Fatal("another device's off lost to this PC's quiet hours, or was sent back")
	}
	clk.add(24 * time.Hour) // the next night they count again
	if !e.srv.dndOn() {
		t.Fatal("the next day's hours don't count")
	}
	// on this PC's own switch, off by hand turns that off too, and says so once
	e.cfg.Update(func(c *config.Config) error { c.Popups.Quiet = config.Quiet{}; return nil })
	e.srv.observeQuiet()
	e.srv.observeDND(true, true)
	sent()
	set = nil
	if msg, err := e.srv.voiceRun(voice.DNDOff); err != nil || msg != "Do Not Disturb off" || !slices.Equal(set, []bool{false}) {
		t.Fatalf("voice off: %q %v %v", msg, err, set)
	}
	if e.srv.observeDND(false, true) != nil || !slices.Equal(sent(), []bool{false}) {
		t.Fatal("off by hand: not said once")
	}
	// sync switched on while this PC is quiet: the others are told at once
	e.cfg.Update(func(c *config.Config) error { c.Sync.DND = false; return nil })
	e.srv.pauseDND(true)
	if got := sent(); len(got) != 0 {
		t.Fatalf("sent with sync off: %v", got)
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"sync":{"dnd":true}}`); w.Code != 200 {
		t.Fatalf("sync on: %d %s", w.Code, w.Body)
	}
	if got := sent(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("sync switched on while quiet sent %v", got)
	}
}

// TestSyncDNDSecurity: a "control" device (media but no notify) can't turn DND sync on — it would quiet this PC's
// toasts — nor switch this PC's DND on; security toasts show even while following another device's DND.
func TestSyncDNDSecurity(t *testing.T) {
	settable, set := true, []bool{}
	oldR, oldS, oldOK := dndRead, dndSet, dndSettable
	t.Cleanup(func() { dndRead, dndSet, dndSettable = oldR, oldS, oldOK })
	dndRead = func() (bool, bool) { return false, true }
	dndSet = func(on bool) error { set = append(set, on); return nil }
	dndSettable = func() bool { return settable }

	e, clk := newSyncEnv(t, false, false)
	e.phone(t, "android-1")
	e.setPerm("android-1", auth.PermNotify, auth.Deny) // "control" trust
	clk.add(time.Minute)
	e.msg(t, model.Msg{ID: "x1", Type: model.MsgSyncSettings, From: "android-1", To: "*",
		Body: body(model.SyncSettingsBody{Media: true, DND: true, At: clk.now()})}, nil)
	if c := e.cfg.Get().Sync; !c.Media || c.DND {
		t.Fatalf("control device turned DND sync on: %+v", c)
	}
	e.msg(t, model.Msg{ID: "x2", Type: model.MsgDNDSet, From: "android-1", To: "self1", Body: body(model.DNDSetBody{On: true})}, nil)
	if len(set) != 0 {
		t.Fatalf("control device switched DND on: %v", set)
	}
	e.setPerm("android-1", auth.PermNotify, auth.Allow) // "full"
	clk.add(time.Minute)
	e.msg(t, model.Msg{ID: "x3", Type: model.MsgSyncSettings, From: "android-1", To: "*",
		Body: body(model.SyncSettingsBody{Media: true, DND: true, At: clk.now()})}, nil)
	if c := e.cfg.Get().Sync; !c.DND {
		t.Fatalf("full device couldn't turn DND sync on: %+v", c)
	}

	// following another device's DND: ordinary toasts are quiet, security toasts show
	settable = false
	clk.add(time.Second)
	e.msg(t, model.Msg{ID: "x4", Type: model.MsgDNDSync, From: "android-1", To: "*",
		Body: body(model.DNDSyncBody{On: true, Device: "android-1", At: clk.now()})}, nil)
	if !e.srv.dndQuiet() {
		t.Fatal("not following")
	}
	e.srv.notify(platform.Note{Title: "quiet"})
	e.srv.notify(platform.Note{Title: "Orbithread blocked x", Security: true})
	if got := e.desk.titles(); !slices.Equal(got, []string{"Orbithread blocked x"}) {
		t.Fatalf("toasts %v", got)
	}
}

// TestDeviceDND: the dashboard switch — a phone with DND access gets dnd_set, this PC answers 409 when Windows
// can't switch it, and the self device lists caps "dnd" only when settable.
func TestDeviceDND(t *testing.T) {
	oldR, oldOK := dndRead, dndSettable
	t.Cleanup(func() { dndRead, dndSettable = oldR, oldOK })
	dndRead = func() (bool, bool) { return true, true }
	dndSettable = func() bool { return false }
	e, _ := newSyncEnv(t, false, false)
	ip, tok := e.phoneAuth(t, "android-1")
	// what Android sends: a bool (RFC 3339 times with milliseconds elsewhere)
	rep := `{"id":"android-1","name":"Pixel","kind":"phone","dnd":true,"time":"2026-11-01T10:00:00.123Z"}`
	if w := e.req("POST", "/api/report", ip+":1", tok, rep); w.Code != 200 {
		t.Fatalf("report %d", w.Code)
	}
	if dev, _ := e.reg.Device("android-1"); dev.DND == nil || !*dev.DND || slices.Contains(dev.Caps, model.CapDND) {
		t.Fatalf("phone dnd %+v caps %v", dev.DNDState, dev.Caps)
	}
	if b, _ := json.Marshal(e.reg.Snapshot(false)); !strings.Contains(string(b), `"dnd":true`) {
		t.Fatalf("device JSON %s", b)
	}
	if w := e.req("POST", "/api/devices/android-1/dnd", local, "session", `{"on":true}`); w.Code != 409 {
		t.Fatalf("no DND access: %d", w.Code)
	}
	rep = `{"id":"android-1","name":"Pixel","kind":"phone","dnd":false,"dndSettable":true}`
	if w := e.req("POST", "/api/report", ip+":1", tok, rep); w.Code != 200 {
		t.Fatalf("report %d", w.Code)
	}
	dev, _ := e.reg.Device("android-1")
	if dev.DND == nil || *dev.DND || !slices.Contains(dev.Caps, model.CapDND) {
		t.Fatalf("phone dnd %+v caps %v", dev.DNDState, dev.Caps)
	}
	if w := e.req("POST", "/api/devices/android-1/dnd", local, "session", `{"on":true}`); w.Code != 200 {
		t.Fatalf("phone dnd: %d %s", w.Code, w.Body)
	}
	e.srv.bg.Wait()
	in := ofType(e.inbox(t, "android-1"), model.MsgDNDSet)
	if len(in) != 1 || in[0].To != "android-1" || !strings.Contains(string(in[0].Body), `"on":true`) {
		t.Fatalf("dnd_set %+v", in)
	}
	if w := e.req("POST", "/api/devices/self1/dnd", local, "session", `{"on":true}`); w.Code != 409 {
		t.Fatalf("self: %d", w.Code)
	}
	if w := e.req("POST", "/api/devices/android-1/dnd", ip+":1", tok, `{"on":true}`); w.Code != 403 {
		t.Fatalf("not local: %d", w.Code)
	}
	if d := e.srv.dndStatus(); d.DND == nil || !*d.DND || d.DNDSettable {
		t.Fatalf("self dnd %+v", d)
	}
}

// TestIslandConfigAPI: island settings through PUT /api/config (null clears) and the config event.
func TestIslandConfigAPI(t *testing.T) {
	e, _ := newSyncEnv(t, false, false)
	if c := e.cfg.Get(); !c.Island.Media || !c.Island.ThisPC {
		t.Fatalf("defaults %+v", c.Island)
	}
	put := func(body string) int { return e.req("PUT", "/api/config", local, "session", body).Code }
	if put(`{"island":{"thisPc":false,"snoozeUntil":"2026-11-01T14:30:00+05:30","snoozedDevices":["android-1"," android-1 "],"pos":{"monitor":"\\\\.\\DISPLAY2","x":0.5,"y":0.02}}}`) != 200 {
		t.Fatal("put island")
	}
	c := e.cfg.Get().Island
	if !c.Media || c.ThisPC || c.SnoozeUntil == nil || c.SnoozeUntil.Hour() != 9 || !slices.Equal(c.SnoozedDevices, []string{"android-1"}) ||
		c.Pos == nil || c.Pos.Monitor != `\\.\DISPLAY2` || c.Pos.X != 0.5 {
		t.Fatalf("island %+v", c)
	}
	if put(`{"island":{"snoozeUntil":null,"pos":null}}`) != 200 {
		t.Fatal("clear")
	}
	if c := e.cfg.Get().Island; c.SnoozeUntil != nil || c.Pos != nil || len(c.SnoozedDevices) != 1 {
		t.Fatalf("cleared %+v", c)
	}
	for _, bad := range []string{`{"island":{"pos":{"monitor":"x","x":1.5,"y":0}}}`, `{"island":{"snoozeUntil":"soon"}}`,
		`{"island":{"snoozedDevices":["a b"]}}`, `{"island":{"hideAfter":2}}`, `{"island":{"hideAfter":61}}`,
		`{"island":{"callHideAfter":4}}`, `{"island":{"opening":"glow"}}`, `{"island":{"opening":"instant"}}`,
		`{"island":{"opening":""}}`,
		`{"island":{"opening":3}}`, `{"island":{"side":"top"}}`, `{"island":{"side":""}}`, `{"island":{"side":"Left"}}`,
		`{"island":{"side":1}}`} {
		if put(bad) != 400 {
			t.Errorf("%s accepted", bad)
		}
	}
	if r := e.req("PUT", "/api/config", local, "session", `{"island":{"side":"middle"}}`); r.Code != 400 ||
		!strings.Contains(r.Body.String(), "island.side must be one of center, left, right") {
		t.Fatalf("bad side: %d %s", r.Code, r.Body)
	}
	if put(`{"island":{"hideAfter":0,"callHideAfter":10,"bar":false,"popUp":false}}`) != 200 {
		t.Fatal("island prefs refused")
	}
	if c := e.cfg.Get().Island; c.HideAfter != 0 || c.CallHideAfter != 10 || c.Bar || c.Reveal || c.PopUp {
		t.Fatalf("island prefs %+v", c)
	}
	if put(`{"island":{"shortcuts":false}}`) != 200 || e.cfg.Get().Island.Shortcuts {
		t.Fatal("island.shortcuts refused")
	}
	opening := "snappy"
	if runtime.GOOS == "darwin" { // the Mac Island keeps its own (config.DefaultOpening)
		opening = config.DefaultOpening
	}
	if o := e.cfg.Get().Island.Opening; o != opening {
		t.Fatalf("island.opening defaults to %q, want %s", o, opening)
	}
	for _, o := range []string{"classic", "bouncy", "snappy", "swell"} {
		if put(`{"island":{"opening":"`+o+`"}}`) != 200 || e.cfg.Get().Island.Opening != o {
			t.Fatalf("island.opening %s refused", o)
		}
	}
	if s := e.cfg.Get().Island.Side; s != "center" {
		t.Fatalf("island.side defaults to %q, want center", s)
	}
	for _, side := range []string{"left", "right", "center"} {
		if put(`{"island":{"side":"`+side+`"}}`) != 200 || e.cfg.Get().Island.Side != side {
			t.Fatalf("island.side %s refused", side)
		}
	}
	for _, w := range []string{"wider", "wide", "normal"} {
		if put(`{"island":{"width":"`+w+`"}}`) != 200 || e.cfg.Get().Island.Width != w {
			t.Fatalf("island.width %s refused", w)
		}
	}
	if put(`{"island":{"width":"huge"}}`) != 400 {
		t.Fatal("island.width huge accepted")
	}
	if p := islandPrefs(e.cfg.Get().Island, time.Now()); p.Look.Player == "" || p.Batteries || !p.FloatSc || e.cfg.Get().Island.BatteryRingPlace() != config.RingTaskbar {
		t.Fatalf("island look defaults (the ring in the taskbar): %+v", p)
	}
	look := func() platform.IslandLook { return islandPrefs(e.cfg.Get().Island, time.Now()).Look }
	put(`{"island":{"bar":true}}`) // an old design keeps the bar as it is (off: Hidden at rest)
	// an older dashboard's layout or design (2f) puts on the look it stands for, and is written back for older Orbits
	for _, l := range []string{"classic", "compact", "minimal"} {
		want, _ := platform.IslandLookOfDesign(l)
		if put(`{"island":{"layout":"`+l+`"}}`) != 200 || e.cfg.Get().Island.Layout != l || look() != want {
			t.Fatalf("island.layout %s: %+v", l, look())
		}
	}
	if put(`{"island":{"layout":"tall"}}`) != 400 {
		t.Fatal("island.layout tall accepted")
	}
	for _, d := range config.Designs {
		want, _ := platform.IslandLookOfDesign(d)
		if put(`{"island":{"design":"`+d+`"}}`) != 200 || e.cfg.Get().Island.Design != d || look() != want ||
			e.cfg.Get().Island.Layout != platform.LegacyLayoutOf(want) {
			t.Fatalf("island.design %s: %+v", d, e.cfg.Get().Island)
		}
	}
	if put(`{"island":{"design":"dynamic"}}`) != 400 || put(`{"island":{"design":""}}`) != 400 {
		t.Fatal("island.design: an unknown design accepted")
	}
	// the look's choices: each on its own, checked; the nearest old design is written back with them
	if put(`{"island":{"rest":"pill","player":"wide","shortcutStyle":"tiles","background":"dark","outline":"glow","corners":"square","accent":"#22C55E"}}`) != 200 {
		t.Fatal("the look's choices refused")
	}
	want := platform.IslandLook{Rest: "pill", Player: "wide", Tiles: true, Background: "dark", Outline: "glow", Corners: "square", Accent: 0x22C55E}
	if isl := e.cfg.Get().Island; look() != want || isl.Accent != "#22c55e" || isl.Design != platform.LegacyDesignOf(want) || isl.Layout != platform.LegacyLayoutOf(want) {
		t.Fatalf("the look's choices: %+v, island %+v", look(), isl)
	}
	if put(`{"island":{"player":"cover"}}`) != 200 || look().Player != "cover" || look().Rest != "pill" {
		t.Fatalf("one choice changed the others: %+v", look())
	}
	for _, bad := range []string{`"rest":"blob"`, `"player":"tall"`, `"shortcutStyle":"list"`, `"background":"plaid"`, `"outline":"thick"`,
		`"corners":"round-ish"`, `"accent":"red"`, `"accent":"#12345"`} {
		if put(`{"island":{`+bad+`}}`) != 400 {
			t.Fatalf("island %s accepted", bad)
		}
	}
	if put(`{"island":{"accent":""}}`) != 200 || look().Accent != 0 || e.cfg.Get().Island.Accent != "" {
		t.Fatal("accent: Same as Orbithread refused")
	}
	if put(`{"island":{"rest":"hidden"}}`) != 200 || e.cfg.Get().Island.Bar || look().Rest != platform.RestHidden {
		t.Fatal("rest hidden: the bar is still on")
	}
	if put(`{"island":{"rest":"notch"}}`) != 200 || !e.cfg.Get().Island.Bar || look().Rest != platform.RestNotch {
		t.Fatal("rest notch: the bar is still off")
	}
	if put(`{"island":{"showTime":true}}`) != 200 || !islandPrefs(e.cfg.Get().Island, time.Now()).ShowTime {
		t.Fatal("island.showTime refused")
	}
	if put(`{"island":{"showTime":false}}`) != 200 || islandPrefs(e.cfg.Get().Island, time.Now()).ShowTime {
		t.Fatal("island.showTime stays on")
	}
	if put(`{"island":{"showDate":true}}`) != 200 || !islandPrefs(e.cfg.Get().Island, time.Now()).ShowDate {
		t.Fatal("island.showDate refused")
	}
	if put(`{"island":{"showDate":false}}`) != 200 || islandPrefs(e.cfg.Get().Island, time.Now()).ShowDate {
		t.Fatal("island.showDate stays on")
	}
	put(`{"island":{"design":"minimal"}}`)
	if put(`{"island":{"batteryRing":false,"floatShortcuts":false}}`) != 200 {
		t.Fatal("island.batteryRing / floatShortcuts refused")
	}
	if p := islandPrefs(e.cfg.Get().Island, time.Now()); p.Batteries || p.FloatSc {
		t.Fatalf("battery ring / floating shortcuts still on: %+v", p)
	}
	put(`{"island":{"batteryRing":true,"floatShortcuts":true}}`)
	// where the ring shows (island.batteryRingAt): the taskbar takes it off the island; "island" puts it back
	if put(`{"island":{"batteryRingAt":"taskbar"}}`) != 200 || e.cfg.Get().Island.BatteryRingPlace() != config.RingTaskbar {
		t.Fatal("island.batteryRingAt taskbar refused")
	}
	if p := islandPrefs(e.cfg.Get().Island, time.Now()); p.Batteries {
		t.Fatal("the ring in the taskbar is still drawn on the island")
	}
	if put(`{"island":{"batteryRingAt":"tray"}}`) != 400 || put(`{"island":{"batteryRingAt":"off"}}`) != 400 {
		t.Fatal("island.batteryRingAt: a bad place accepted")
	}
	if put(`{"island":{"batteryRingAt":"island"}}`) != 200 || e.cfg.Get().Island.BatteryRingAt != config.RingIsland || !islandPrefs(e.cfg.Get().Island, time.Now()).Batteries {
		t.Fatalf("island.batteryRingAt island: %q", e.cfg.Get().Island.BatteryRingAt)
	}
	if put(`{"island":{"inShare":true}}`) != 200 || !e.cfg.Get().Island.InShare || !islandPrefs(e.cfg.Get().Island, time.Now()).InShare {
		t.Fatal("island.inShare refused")
	}
	put(`{"island":{"inShare":false}}`)
	put(`{"island":{"hideAfter":10,"callHideAfter":0,"bar":true,"popUp":true,"shortcuts":true}}`)
	ev := e.srv.configEvent(e.cfg.Get())
	b, _ := json.Marshal(ev)
	if !strings.Contains(string(b), `"island":{"media":true,"thisPc":false,"snoozeUntil":null,"snoozedDevices":["android-1"],"pos":null,"hideAfter":10,"callHideAfter":0,"bar":true,"reveal":true,"popUp":true,"shortcuts":true,"opening":"swell","side":"center","width":"normal","inShare":false,"layout":"minimal","design":"minimal","batteryRing":true,"batteryRingAt":"island","floatShortcuts":true,"rest":"pill","player":"wide","shortcutStyle":"icons","background":"art","outline":"thin","corners":"round"}`) ||
		!strings.Contains(string(b), `"sync":{"media":false,"dnd":false}`) {
		t.Fatalf("config event %s", b)
	}
}
