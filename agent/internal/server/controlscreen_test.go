// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

// fakeControl stands in for the control screen window (platform.OpenControl …).
type fakeControl struct {
	open    bool
	monitor string
	url     string
	opens   int
	resets  int
	behind  bool
}

func withFakeControl(t *testing.T) *fakeControl {
	t.Helper()
	f := &fakeControl{}
	o, c, r, sh, d, su, vs, ot := openControl, closeControl, resetControl, controlShown, controlDisplays, controlSupported, voiceSupported, controlOnTop
	t.Cleanup(func() {
		openControl, closeControl, resetControl, controlShown, controlDisplays, controlSupported, voiceSupported, controlOnTop = o, c, r, sh, d, su, vs, ot
	})
	openControl = func(m string, launch func() string) bool {
		f.open, f.monitor, f.url = true, m, launch()
		f.opens++
		return true
	}
	controlOnTop = func(top bool) { f.behind = !top }
	closeControl = func() { f.open = false }
	resetControl = func() { f.resets++ }
	controlShown = func() bool { return f.open }
	controlDisplays = func() []platform.ControlDisplay {
		return []platform.ControlDisplay{{ID: `\\.\DISPLAY1`, W: 2560, H: 1440, Primary: true}, {ID: `\\.\DISPLAY2`, X: 2560, W: 1024, H: 600}}
	}
	controlSupported = func() bool { return true }
	voiceSupported = func() bool { return false }
	return f
}

func TestControlScreenRoutes(t *testing.T) {
	f := withFakeControl(t)
	e := newEnv(t, func(*Options, *registry.Options) {})
	view := func(body string) controlView {
		t.Helper()
		var v controlView
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		return v
	}
	if v := view(e.req("GET", "/api/app/control", local, testKey, "").Body.String()); !v.Supported || v.Open || v.Monitor != "" || len(v.Displays) != 2 {
		t.Fatalf("get: %+v", v)
	}
	// "Open at startup" without a display: refused
	if w := e.req("PUT", "/api/app/control", local, testKey, `{"enabled":true}`); w.Code != 400 {
		t.Fatalf("enable without display: %d %s", w.Code, w.Body)
	}
	if w := e.req("POST", "/api/app/control", local, testKey, `{"op":"open"}`); w.Code != 400 || f.open {
		t.Fatalf("open without display: %d %s", w.Code, w.Body)
	}
	// open on a display: saved, opened at a control launch URL
	w := e.req("POST", "/api/app/control", local, testKey, `{"op":"open","monitor":"\\\\.\\DISPLAY2","label":"1024 × 600"}`)
	if w.Code != 200 || !f.open || f.monitor != `\\.\DISPLAY2` || !strings.HasSuffix(f.url, "&control=1") {
		t.Fatalf("open: %d %s %+v", w.Code, w.Body, f)
	}
	if c := e.cfg.Get().ControlScreen; c.Monitor != `\\.\DISPLAY2` || c.Label != "1024 × 600" || c.Enabled {
		t.Fatalf("saved: %+v", c)
	}
	if v := view(e.req("GET", "/api/app/control", local, testKey, "").Body.String()); !v.Open || !v.Present {
		t.Fatalf("get open: %+v", v)
	}
	// another display while open: it moves there
	if w := e.req("PUT", "/api/app/control", local, testKey, `{"monitor":"\\\\.\\DISPLAY1"}`); w.Code != 200 || f.monitor != `\\.\DISPLAY1` || f.opens != 2 {
		t.Fatalf("move: %d %s %+v", w.Code, w.Body, f)
	}
	if w := e.req("PUT", "/api/app/control", local, testKey, `{"monitor":"a\nb"}`); w.Code != 400 {
		t.Fatalf("bad monitor: %d", w.Code)
	}
	if w := e.req("PUT", "/api/app/control", local, testKey, `{"enabled":true}`); w.Code != 200 || !e.cfg.Get().ControlScreen.Enabled || f.opens != 2 {
		t.Fatalf("enable while open: %d %s %+v", w.Code, w.Body, f)
	}
	for _, op := range []string{"close", "reset"} {
		if w := e.req("POST", "/api/app/control/window", local, testKey, `{"op":"`+op+`"}`); w.Code != 200 {
			t.Fatalf("%s: %d", op, w.Code)
		}
	}
	if f.open || f.resets != 1 {
		t.Fatalf("close/reset: %+v", f)
	}
	if w := e.req("POST", "/api/app/control", local, testKey, `{"op":"explode"}`); w.Code != 400 {
		t.Fatalf("bad op: %d", w.Code)
	}
	if w := e.req("POST", "/api/app/control", local, testKey, `{"op":"shortcut","id":"nope:"}`); w.Code != 400 {
		t.Fatalf("bad shortcut: %d", w.Code)
	}
	if w := e.req("POST", "/api/app/control", local, testKey, `{"op":"dictate"}`); w.Code != 409 {
		t.Fatalf("dictate without voice: %d %s", w.Code, w.Body)
	}
	// from another machine: never
	if w := e.req("POST", "/api/app/control/window", "100.64.0.9:5000", testKey, `{"op":"close"}`); w.Code != 403 {
		t.Fatalf("remote close: %d", w.Code)
	}

	// at start: opens only when enabled with a display
	f.open = false
	e.srv.StartControlScreen()
	if !f.open || f.monitor != `\\.\DISPLAY1` {
		t.Fatalf("start: %+v", f)
	}
}

// The control page's session follows the Orbit window's unlock (like the quick launcher's) and a locked one can
// still close and reload its window, nothing else.
func TestControlScreenSession(t *testing.T) {
	withFakeControl(t)
	e := newEnv(t, func(*Options, *registry.Options) {})
	e.cfg.Update(func(c *config.Config) error { c.Lock = config.Lock{Mode: config.LockPIN, PinHash: "x"}; return nil })
	_, dash := exchangeLaunch(t, e, e.srv.LaunchURL())
	locked, ctl := exchangeLaunch(t, e, e.srv.ControlURL())
	if !locked {
		t.Fatal("the control screen must start locked while the Orbithread window is")
	}
	for _, c := range []struct {
		body, path string
		code       int
	}{{`{"op":"close"}`, "/window", 200}, {`{"op":"reset"}`, "/window", 200}, {`{"op":"open"}`, "", 423}, {`{"op":"shortcut","id":"find"}`, "", 423}} {
		if w := withCookie(e, ctl, "POST", "/api/app/control"+c.path, c.body); w.Code != c.code {
			t.Fatalf("locked %s: %d %s", c.body, w.Code, w.Body)
		}
	}
	unlockAs(e, dash)
	if locked, _ := exchangeLaunch(t, e, e.srv.ControlURL()); locked {
		t.Fatal("a control screen opened while the Orbithread window is unlocked starts unlocked")
	}
}

// The PC idle for controlIdleOff: the control screen is told to go dark, and with the app lock on its session locks
// and stays locked even while the Orbit window is unlocked, until its own PIN.
func TestControlScreenIdleOff(t *testing.T) {
	withFakeControl(t)
	idle := time.Duration(0)
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.UserIdle = func() time.Duration { return idle } })
	e.cfg.Update(func(c *config.Config) error { c.Lock = config.Lock{Mode: config.LockPIN, PinHash: "x"}; return nil })
	_, dash := exchangeLaunch(t, e, e.srv.LaunchURL())
	unlockAs(e, dash)
	_, ctl := exchangeLaunch(t, e, e.srv.ControlURL())
	off := func() bool {
		t.Helper()
		w := withCookie(e, ctl, "GET", "/api/app/control/window", "")
		var v struct{ Off bool }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("window: %d %s", w.Code, w.Body)
		}
		return v.Off
	}
	shortcut := func() int {
		return withCookie(e, ctl, "POST", "/api/app/control", `{"op":"shortcut","id":"find"}`).Code
	}
	if off() || shortcut() == 423 {
		t.Fatal("in use: on and unlocked")
	}
	idle = controlIdleOff
	if !off() {
		t.Fatal("idle: off")
	}
	idle = 0
	if off() || shortcut() != 423 {
		t.Fatal("woken: on, but locked until the PIN even though the Orbithread window is unlocked")
	}
}

// The layout (PROTOCOL 55.2): PUT keeps a valid one, refuses a bad one (keeping what was there), null clears it, and
// a PUT without it leaves it alone.
func TestControlScreenLayout(t *testing.T) {
	withFakeControl(t)
	e := newEnv(t, func(*Options, *registry.Options) {})
	get := func() controlView {
		t.Helper()
		var v controlView
		if err := json.Unmarshal(e.req("GET", "/api/app/control", local, testKey, "").Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := get(); v.Layout != nil {
		t.Fatalf("a layout before one was saved: %+v", v.Layout)
	}
	good := `{"layout":{"name":"Desk","theme":"ember","colors":{"accent":"#ff0000"},"glow":false,` +
		`"columns":[{"width":30,"blocks":["clock","media"]},{"width":70,"blocks":["home","shortcuts"]}],` +
		`"idle":{"after":300},"takeover":{"calls":true,"agents":false,"notifications":true,"seconds":10},` +
		`"clock":{"seconds":true,"hour12":false},"_about":"a note"}}`
	w := e.req("PUT", "/api/app/control", local, testKey, good)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"theme":"ember"`) {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	l := get().Layout
	if l == nil || l.Name != "Desk" || l.Glow || len(l.Columns) != 2 || l.Columns[1].Blocks[0] != "home" || l.Idle.After != 300 ||
		l.Takeover.Agents || l.Takeover.Seconds != 10 || l.Clock.Hour12 == nil || *l.Clock.Hour12 || l.Colors["accent"] != "#ff0000" {
		t.Fatalf("read back: %+v", l)
	}
	for _, bad := range []struct{ body, want string }{
		{`{"layout":{"theme":"neon","columns":[{"width":30,"blocks":["clock"]}],"takeover":{"seconds":8}}}`, "theme:"},
		{`{"layout":{"version":2,"theme":"orbit","columns":[{"width":30,"blocks":["clock","clock"]}],"takeover":{"seconds":8}}}`, "columns[0].blocks[1]:"},
		{`{"layout":{"theme":"orbit","columns":[{"width":30,"blocks":["clock"]}],"takeover":{"seconds":99}}}`, "takeover.seconds:"},
		{`{"layout":"ember"}`, "layout:"},
		{`{"layout":{"theme":"orbit","columns":[{"width":30,"blocks":["clock"]}],"takeover":{"seconds":8}},"monitor":"a\nb"}`, ""},
	} {
		w := e.req("PUT", "/api/app/control", local, testKey, bad.body)
		var out struct{ Error string }
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != 400 || !strings.HasPrefix(out.Error, bad.want) {
			t.Errorf("%s: %d %s", bad.body, w.Code, w.Body)
		}
		if l := e.cfg.Get().ControlScreen.Layout; l == nil || l.Theme != "ember" {
			t.Fatalf("%s changed the layout: %+v", bad.body, l)
		}
	}
	// a PUT without a layout leaves it
	if w := e.req("PUT", "/api/app/control", local, testKey, `{"enabled":false}`); w.Code != 200 || get().Layout == nil {
		t.Fatalf("put without layout: %d %s", w.Code, w.Body)
	}
	// null: the default again
	if w := e.req("PUT", "/api/app/control", local, testKey, `{"layout":null}`); w.Code != 200 || strings.Contains(w.Body.String(), `"layout"`) {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	if e.cfg.Get().ControlScreen.Layout != nil {
		t.Fatal("cleared layout kept")
	}
}

// TestControlOnTop: in front by default, behind when asked, at once and at the next start.
func TestControlOnTop(t *testing.T) {
	f := withFakeControl(t)
	e := newEnv(t, func(*Options, *registry.Options) {})
	if b := e.req("GET", "/api/app/control", local, testKey, "").Body.String(); !strings.Contains(b, `"onTop":true`) {
		t.Fatalf("default: %s", b)
	}
	if w := e.req("PUT", "/api/app/control", local, testKey, `{"onTop":false}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"onTop":false`) || !f.behind {
		t.Fatalf("behind: %d %s %+v", w.Code, w.Body, f)
	}
	if w := e.req("PUT", "/api/app/control", local, testKey, `{"monitor":"\\\\.\\DISPLAY2"}`); w.Code != 200 || !e.cfg.Get().ControlScreen.Behind {
		t.Fatalf("another setting moved it: %d %s", w.Code, w.Body)
	}
	f.behind = false
	e.srv.StartControlScreen()
	if !f.behind {
		t.Error("not behind after a restart")
	}
	if w := e.req("PUT", "/api/app/control", local, testKey, `{"onTop":true}`); w.Code != 200 || f.behind || e.cfg.Get().ControlScreen.Behind {
		t.Fatalf("in front again: %d %s", w.Code, w.Body)
	}
}
