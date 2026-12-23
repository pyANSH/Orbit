// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

var pt0 = time.Date(2026, 11, 1, 22, 0, 0, 0, time.UTC)

type fakeVolume struct {
	level int
	muted bool
	err   error
	reads int
}

func (f *fakeVolume) Volume() (int, bool, error) { f.reads++; return f.level, f.muted, f.err }
func (f *fakeVolume) SetVolume(l int) error      { f.level = l; return f.err }
func (f *fakeVolume) SetMute(on bool) error      { f.muted = on; return f.err }

func powerEnv(t *testing.T, now *time.Time, vol *fakeVolume, awake *[]bool) *env {
	return newEnv(t, func(o *Options, r *registry.Options) {
		o.Now = func() time.Time { return *now }
		r.Now = o.Now
		o.Volume = vol
		o.KeepAwake = func(on bool) error { *awake = append(*awake, on); return nil }
	})
}

func TestActionRequestValue(t *testing.T) {
	var req model.ActionRequest
	if err := json.Unmarshal([]byte(`{"action":"volume_set","value":0}`), &req); err != nil || req.Value == nil || *req.Value != 0 {
		t.Fatalf("value 0 must survive: %+v %v", req, err)
	}
	b, _ := json.Marshal(model.ActionRequest{Action: "sleep", DelaySec: 60})
	if string(b) != `{"action":"sleep","delaySec":60}` {
		t.Fatalf("marshal %s", b)
	}
	for _, a := range []string{"keep_awake_on", "keep_awake_off", "volume_set", "mute_on", "mute_off"} {
		if !slices.Contains(SupportedActions(config.Config{}, true, false), a) {
			t.Errorf("%s not listed", a)
		}
	}
}

func TestPendingTimers(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	now := pt0
	var awake []bool
	e := powerEnv(t, &now, &fakeVolume{}, &awake)
	post := func(body string) string {
		t.Helper()
		w := e.req("POST", "/api/action", tsPeer, testKey, body)
		if w.Code != 200 {
			t.Fatalf("%s → %d %s", body, w.Code, w.Body)
		}
		var res model.ActionResult
		json.Unmarshal(w.Body.Bytes(), &res)
		return res.Message
	}
	pending := func() *model.Pending { return e.reg.SelfStatus().Pending }

	// a sleep timer runs on an agent timer and shows up in Status and on the device row
	if msg := post(`{"action":"sleep","delaySec":900}`); msg != "Desk will sleep in 15 min" {
		t.Fatalf("message %q", msg)
	}
	if p := pending(); p == nil || p.Action != "sleep" || !p.At.Equal(pt0.Add(15*time.Minute)) {
		t.Fatalf("pending %+v", p)
	}
	if d, _ := e.reg.Device("self1"); d.Pending == nil || d.Pending.Action != "sleep" {
		t.Fatalf("device row pending %+v", d.Pending)
	}
	if len(e.exec.got()) != 0 || !slices.Contains(e.clock.waits, 15*time.Minute) {
		t.Fatalf("calls %v waits %v", e.exec.got(), e.clock.waits)
	}

	// a new timer replaces it; only the newest fires
	post(`{"action":"lock","delaySec":60}`)
	if p := pending(); p == nil || p.Action != "lock" {
		t.Fatalf("replaced pending %+v", p)
	}
	e.clock.fire()
	if got := e.exec.got(); !slices.Equal(got, []string{"lock/0"}) {
		t.Fatalf("after firing %v", got)
	}
	if p := pending(); p != nil {
		t.Fatalf("pending after firing %+v", p)
	}

	// cancel stops an agent timer even when shutdown.exe /a has nothing to abort
	post(`{"action":"logoff","delaySec":30}`)
	e.exec.err = errors.New("no shutdown or restart is pending")
	if msg := post(`{"action":"cancel"}`); msg != "Cancelled sign-out on Desk" {
		t.Fatalf("cancel message %q", msg)
	}
	e.exec.err = nil
	e.clock.fire()
	if got := e.exec.got(); !slices.Equal(got, []string{"lock/0", "cancel/0"}) || pending() != nil {
		t.Fatalf("after cancel %v %+v", got, pending())
	}

	// shutdown.exe timers are listed too, and a sleep timer replacing one aborts it first
	post(`{"action":"shutdown","delaySec":600}`)
	e.clock.fire()
	if p := pending(); p == nil || p.Action != "shutdown" || !p.At.Equal(pt0.Add(10*time.Minute)) {
		t.Fatalf("shutdown pending %+v", p)
	}
	post(`{"action":"sleep","delaySec":60}`)
	if got := e.exec.got(); !slices.Equal(got[2:], []string{"shutdown/600", "cancel/0"}) {
		t.Fatalf("replacing a shutdown %v", got)
	}

	// pending disappears once due even if nothing cleared it (e.g. aborted elsewhere)
	now = pt0.Add(2 * time.Minute)
	if p := pending(); p != nil {
		t.Fatalf("stale pending %+v", p)
	}

	// delays are ignored for actions that aren't delayable
	post(`{"action":"screen_off","delaySec":60}`)
	e.clock.fire()
	if got := e.exec.got(); !slices.Contains(got, "screen_off/0") {
		t.Fatalf("screen_off %v", got)
	}
}

func TestKeepAwakeAndVolume(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	now := pt0
	var awake []bool
	vol := &fakeVolume{level: 30}
	e := powerEnv(t, &now, vol, &awake)
	post := func(body string) int { return e.req("POST", "/api/action", tsPeer, testKey, body).Code }

	if c := post(`{"action":"keep_awake_on"}`); c != 200 || !e.reg.SelfStatus().KeepAwake {
		t.Fatalf("keep awake on: %d", c)
	}
	if d, _ := e.reg.Device("self1"); !d.KeepAwake {
		t.Fatal("device row keepAwake")
	}
	post(`{"action":"keep_awake_off"}`)
	if e.reg.SelfStatus().KeepAwake || !slices.Equal(awake, []bool{true, false}) {
		t.Fatalf("keep awake off: %v", awake)
	}

	for body, code := range map[string]int{
		`{"action":"volume_set"}`:              400,
		`{"action":"volume_set","value":-1}`:   400,
		`{"action":"volume_set","value":101}`:  400,
		`{"action":"volume_set","value":"50"}`: 400,
	} {
		if c := post(body); c != code {
			t.Errorf("%s → %d, want %d", body, c, code)
		}
	}
	w := e.req("POST", "/api/action", tsPeer, testKey, `{"action":"volume_set","value":55}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Volume on Desk set to 55%") || vol.level != 55 {
		t.Fatalf("volume_set: %d %s level %d", w.Code, w.Body, vol.level)
	}
	post(`{"action":"mute_on"}`)
	if v := e.reg.SelfStatus().Volume; v == nil || *v != (model.Volume{Level: 55, Muted: true}) {
		t.Fatalf("status volume %+v", v)
	}
	if d, _ := e.reg.Device("self1"); d.Volume == nil || !d.Volume.Muted {
		t.Fatalf("device volume %+v", d.Volume)
	}
	reads := vol.reads
	e.reg.SelfStatus()
	if vol.reads != reads {
		t.Fatal("volume not cached")
	}
	post(`{"action":"mute_off"}`)
	if v := e.reg.SelfStatus().Volume; v == nil || v.Muted {
		t.Fatalf("unmute %+v", v)
	}
	vol.err = platform.ErrUnsupported
	if c := post(`{"action":"mute_on"}`); c != 501 {
		t.Fatalf("unsupported mute → %d", c)
	}
	if v := e.reg.SelfStatus().Volume; v != nil {
		t.Fatalf("unreadable volume shown %+v", v)
	}

	goos = "freebsd" // not a volume-capable machine: no volume in Status
	if v := e.reg.SelfStatus().Volume; v != nil {
		t.Fatalf("linux volume %+v", v)
	}
}

func TestChargeWatch(t *testing.T) {
	var c chargeWatch
	plugged := func(l int) *model.Battery { return &model.Battery{Level: l, Plugged: true, Charging: l < 100} }
	steps := []struct {
		b     *model.Battery
		limit int
		want  bool
	}{
		{plugged(70), 80, false},
		{plugged(80), 80, true},  // reached
		{plugged(81), 80, false}, // once per session
		{&model.Battery{Level: 81}, 80, false},
		{plugged(85), 80, true}, // plugged in again: new session
		{plugged(90), 0, false}, // off
		{nil, 80, false},        // no battery
	}
	for i, s := range steps {
		if got := c.step(s.b, s.limit); got != s.want {
			t.Errorf("step %d: %v, want %v", i, got, s.want)
		}
	}

	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.Battery = func() *model.Battery { return plugged(80) }
	})
	e.cfg.Update(func(c *config.Config) error { c.ChargeLimit = 80; return nil })
	e.srv.checkCharge()
	e.srv.checkCharge()
	e.desk.mu.Lock()
	n := slices.Clone(e.desk.notes)
	e.desk.mu.Unlock()
	if len(n) != 1 || n[0].Title != "Unplug — 80%" {
		t.Fatalf("toasts %+v", n)
	}
}

func TestWalkAway(t *testing.T) {
	cfg := config.WalkAway{Enabled: true, BtName: "Pixel 8", GraceSec: 60}
	on := []platform.BTDevice{{Name: "pixel 8", Connected: true}, {Name: "Buds", Connected: true}}
	off := []platform.BTDevice{{Name: "Pixel 8"}, {Name: "Buds", Connected: true}}
	at := func(s int) time.Time { return pt0.Add(time.Duration(s) * time.Second) }
	var w walkAway
	steps := []struct {
		devs []platform.BTDevice
		sec  int
		want bool
	}{
		{off, 0, false},   // never seen connected since start: never locks
		{off, 600, false}, //
		{on, 610, false},  // armed
		{off, 620, false}, // gone 10 s
		{on, 630, false},  // back: grace restarts
		{off, 680, false}, // gone 50 s
		{off, 690, true},  // 60 s → lock
		{off, 900, false}, // only once
		{nil, 910, false}, // still gone
		{on, 920, false},  // re-armed
		{off, 990, true},
	}
	for i, s := range steps {
		if got := w.step(cfg, s.devs, at(s.sec)); got != s.want {
			t.Fatalf("step %d (t=%d): %v, want %v", i, s.sec, got, s.want)
		}
	}
	// switching device or disabling resets the state
	w.step(cfg, on, at(1000))
	other := cfg
	other.BtName = "Galaxy S24"
	if w.step(other, nil, at(2000)) || w.armed {
		t.Fatal("new device inherited the armed state")
	}
	w.step(cfg, on, at(3000))
	disabled := cfg
	disabled.Enabled = false
	if w.step(disabled, nil, at(4000)) || w.armed {
		t.Fatal("disabled still armed")
	}

	// the loop locks through the executor and skips polls that failed
	now := pt0
	var bt []platform.BTDevice
	var btErr error
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.Now = func() time.Time { return now }
		o.Bluetooth = func(context.Context) ([]platform.BTDevice, error) { return bt, btErr }
	})
	e.cfg.Update(func(c *config.Config) error { c.WalkAwayLock = cfg; return nil })
	bt = on
	e.srv.checkWalkAway(context.Background())
	bt, btErr, now = nil, errors.New("powershell"), pt0.Add(5*time.Minute)
	e.srv.checkWalkAway(context.Background())
	if len(e.exec.got()) != 0 {
		t.Fatal("locked on a failed poll")
	}
	bt, btErr = off, nil
	e.srv.checkWalkAway(context.Background())
	if got := e.exec.got(); !slices.Equal(got, []string{"lock/0"}) {
		t.Fatalf("walk-away calls %v", got)
	}
}

func TestWalkAwayDistance(t *testing.T) {
	cfg := config.WalkAway{Enabled: true, BtName: "Pixel 8", GraceSec: 60, MinRSSI: -70}
	near := []platform.BTDevice{{ID: "bt:A0B1C2D3E4F5", Name: "Pixel 8", Connected: true}}
	var heard map[string][]int
	var bleErr error
	now := pt0
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.Now = func() time.Time { return now }
		o.Bluetooth = func(context.Context) ([]platform.BTDevice, error) { return near, nil }
		o.BLERSSI = func(context.Context, time.Duration) (map[string][]int, error) { return heard, bleErr }
	})
	e.cfg.Update(func(c *config.Config) error { c.WalkAwayLock = cfg; return nil })
	got := func(m map[string][]int, err error) bool {
		heard, bleErr = m, err
		return e.srv.walkAwayDistance(context.Background(), cfg, near)[0].Connected
	}
	if !got(map[string][]int{"A0B1C2D3E4F5": {-60, -62, -90}}, nil) {
		t.Fatal("near (median -62) counted as gone")
	}
	if got(map[string][]int{"A0B1C2D3E4F5": {-80, -82, -60}}, nil) {
		t.Fatal("far (median -80) counted as present")
	}
	if !got(map[string][]int{"FFFFFFFFFFFF": {-90}}, nil) || !got(nil, platform.ErrUnsupported) {
		t.Fatal("not heard / no radio must leave the connection to decide")
	}
	off := cfg
	off.MinRSSI = 0
	heard, bleErr = map[string][]int{"A0B1C2D3E4F5": {-100}}, nil
	if !e.srv.walkAwayDistance(context.Background(), off, near)[0].Connected {
		t.Fatal("minRssi 0 must not use distance")
	}

	// connected but far for the grace period locks
	heard = map[string][]int{"A0B1C2D3E4F5": {-60}}
	e.srv.checkWalkAway(context.Background())
	heard, now = map[string][]int{"A0B1C2D3E4F5": {-85}}, pt0.Add(2*time.Minute)
	e.srv.checkWalkAway(context.Background())
	if got := e.exec.got(); !slices.Equal(got, []string{"lock/0"}) {
		t.Fatalf("walk-away calls %v", got)
	}
	if c := e.req("PUT", "/api/config", local, testKey, `{"walkAwayLock":{"enabled":true,"btName":"Pixel 8","minRssi":-20}}`).Code; c != 400 {
		t.Fatalf("minRssi -20 → %d", c)
	}
}

func TestConfigChargeAndWalkAway(t *testing.T) {
	e := newEnv(t, nil)
	put := func(body string) int { return e.req("PUT", "/api/config", local, testKey, body).Code }
	for body, code := range map[string]int{
		`{"chargeLimit":49}`:  400,
		`{"chargeLimit":101}`: 400,
		`{"chargeLimit":0}`:   200,
		`{"chargeLimit":80}`:  200,
		`{"walkAwayLock":{"enabled":true,"btName":"","graceSec":60}}`:         400,
		`{"walkAwayLock":{"enabled":true,"btName":"Pixel 8","graceSec":5}}`:   400,
		`{"walkAwayLock":{"enabled":true,"btName":" Pixel 8 ","graceSec":0}}`: 200,
	} {
		if c := put(body); c != code {
			t.Errorf("%s → %d, want %d", body, c, code)
		}
	}
	c := e.cfg.Get()
	if c.WalkAwayLock != (config.WalkAway{Enabled: true, BtName: "Pixel 8", GraceSec: 60}) {
		t.Fatalf("walk-away saved %+v", c.WalkAwayLock)
	}
	if put(`{"chargeLimit":80}`) != 200 || e.cfg.Get().ChargeLimit != 80 {
		t.Fatal("charge limit not saved")
	}
}

type fakeSaver struct {
	on     bool
	failed []string
	err    error
	calls  []bool
}

func (f *fakeSaver) Active() bool { return f.on }
func (f *fakeSaver) On() ([]string, error) {
	f.calls = append(f.calls, true)
	if f.err == nil {
		f.on = true
	}
	return f.failed, f.err
}
func (f *fakeSaver) Off() ([]string, error) {
	f.calls = append(f.calls, false)
	if f.err == nil {
		f.on = false
	}
	return f.failed, f.err
}

// The old power saver ids (PROTOCOL 18) switch Orbit power saver now, never the system's power plan (only Coding mode
// does that): phones and PCs from before keep working, and powerSaver mirrors orbitSaver for them.
func TestPowerSaverActionIsOrbitSaver(t *testing.T) {
	defer func(g string) { goos = g }(goos)
	goos = "windows"
	ps := &fakeSaver{}
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.PowerSaver = ps })
	w := e.req("POST", "/api/action", tsPeer, testKey, `{"action":"power_saver_on"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Orbithread power saver on for Desk") {
		t.Fatalf("on: %d %s", w.Code, w.Body)
	}
	if st := e.reg.SelfStatus(); !st.PowerSaver || !st.OrbitSaver || st.OrbitSaverWhy != "hand" {
		t.Fatalf("status %+v", st)
	}
	if d, _ := e.reg.Device("self1"); !d.PowerSaver || !d.OrbitSaver ||
		!slices.Contains(d.Actions, "power_saver_off") || !slices.Contains(d.Actions, "orbit_saver_off") {
		t.Fatalf("device row: %+v", d)
	}
	w = e.req("POST", "/api/action", tsPeer, testKey, `{"action":"orbit_saver_off"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"Orbithread power saver off for Desk"`) || e.reg.SelfStatus().PowerSaver {
		t.Fatalf("off: %d %s", w.Code, w.Body)
	}
	if len(ps.calls) != 0 {
		t.Fatalf("the system's power saver was switched: %v", ps.calls)
	}
}
