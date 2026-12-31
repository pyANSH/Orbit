// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

func TestShellLauncherPut(t *testing.T) {
	defer func(k []platform.LauncherKey) { platform.LauncherKeys = k }(platform.LauncherKeys)
	platform.LauncherKeys = []platform.LauncherKey{{ID: "alt+space", Name: "Alt+Space"}, {ID: "ctrl+alt+space", Name: "Ctrl+Alt+Space"}}
	sh := &fakeShell{on: true}
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Shell = sh })
	get := func(body string) shellJSON {
		t.Helper()
		var out shellJSON
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		return out
	}
	w := e.req("GET", "/api/app/shell", local, testKey, "")
	if st := get(w.Body.String()); !st.Launcher.Supported || !st.Launcher.On || st.Launcher.Key != "" || len(st.Launcher.Keys) != 2 ||
		st.Launcher.Keys[0].ID != "alt+space" || st.Launcher.Keys[0].Name != "Alt+Space" {
		t.Fatalf("get: %s", w.Body)
	}
	for _, c := range []struct {
		body             string
		code             int
		hotkey, launcher bool // still on afterwards
		key              string
		calls            int // SetLauncher calls so far
	}{
		{`{}`, 400, true, true, "", 0},
		{`{"launcherKey":"win+k"}`, 400, true, true, "", 0},
		{`{"launcherKey":"alt+space","hotkeyOn":false}`, 200, false, true, "alt+space", 1},
		{`{"launcherOn":false}`, 200, false, false, "alt+space", 2},
		{`{"hotkeyOn":true}`, 200, true, false, "alt+space", 2}, // the launcher left alone
		{`{"launcherOn":true,"launcherKey":""}`, 200, true, true, "", 3},
		{`{"launcherOn":"yes"}`, 400, true, true, "", 3},
	} {
		w := e.req("PUT", "/api/app/shell", local, testKey, c.body)
		if w.Code != c.code || sh.on != c.hotkey || sh.lOff == c.launcher || sh.lKey != c.key || sh.launches != c.calls {
			t.Fatalf("%s: %d %s (%+v)", c.body, w.Code, w.Body, sh)
		}
		if c.code == 200 {
			if st := get(w.Body.String()); !st.Supported || st.Launcher.On != c.launcher || st.Launcher.Key != c.key || len(st.Launcher.Keys) != 2 {
				t.Fatalf("%s: answer %s", c.body, w.Body)
			}
		}
	}

	platform.LauncherKeys = nil // Linux: no launcher, still a well-formed answer
	if w := e.req("GET", "/api/app/shell", local, testKey, ""); !strings.Contains(w.Body.String(), `"launcher":{"supported":false,"on":true,"key":"","name":"","keys":[]}`) {
		t.Fatalf("no launcher: %s", w.Body)
	}
	e = newEnv(t, nil)
	if w := e.req("GET", "/api/app/shell", local, testKey, ""); !strings.Contains(w.Body.String(), `"supported":false`) ||
		!strings.Contains(w.Body.String(), `"launcher":{"supported":false`) {
		t.Fatalf("no shell: %s", w.Body)
	}
}

// fakeLauncher replaces the launcher window's platform calls for a test and counts them.
type fakeLauncher struct {
	hidden, freed, opened int
	sizes                 []int
	holds                 []bool
	urls                  []string
	noWindow              bool // OpenLauncher reports no launcher (no WebView2)
}

func newFakeLauncher(t *testing.T) *fakeLauncher {
	f := &fakeLauncher{}
	h, sz, hd, fr, op := hideLauncher, sizeLauncher, holdLauncher, freeLauncher, openLauncher
	t.Cleanup(func() { hideLauncher, sizeLauncher, holdLauncher, freeLauncher, openLauncher = h, sz, hd, fr, op })
	hideLauncher = func() { f.hidden++ }
	sizeLauncher = func(h int) { f.sizes = append(f.sizes, h) }
	holdLauncher = func(on bool) { f.holds = append(f.holds, on) }
	freeLauncher = func() { f.freed++ }
	openLauncher = func(launch func() string) bool {
		if f.noWindow {
			return false
		}
		f.opened++
		f.urls = append(f.urls, launch())
		return true
	}
	return f
}

func TestLauncherRoute(t *testing.T) {
	f := newFakeLauncher(t)
	shown := 0
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.OnShow = func() { shown++ } })
	if w := e.req("POST", "/api/app/launcher", tsPeer, testKey, `{"op":"hide"}`); w.Code != 403 || f.hidden != 0 {
		t.Fatalf("from the tailnet: %d", w.Code)
	}
	for _, c := range []struct {
		body string
		code int
	}{
		{`{"op":"hide"}`, 200}, {`{"op":"size","h":120}`, 200}, {`{"op":"hold","on":true}`, 200}, {`{"op":"hold","on":false}`, 200},
		{`{"op":"open"}`, 200}, {`{"op":"orbit"}`, 200}, {`{"op":"reset"}`, 200}, {`{"op":"reset","open":true}`, 200},
		{`{}`, 400}, {`{"op":"show"}`, 400}, {`{"op":"unlock"}`, 400}, {`{"op":"size"}`, 400}, {`{"op":"size","h":0}`, 400},
		{`{"op":"size","h":-5}`, 400}, {`{"op":"size","h":99999}`, 400}, {`{"op":"size","h":"1"}`, 400}, {`nope`, 400},
		{`{"op":"hold"}`, 400}, {`{"op":"hold","on":"yes"}`, 400}, {`{"op":"hold","on":null}`, 400},
		{`{"op":"reset","open":"yes"}`, 400},
	} {
		if w := e.req("POST", "/api/app/launcher", local, testKey, c.body); w.Code != c.code {
			t.Fatalf("%s: %d %s", c.body, w.Code, w.Body)
		}
	}
	if f.hidden != 3 || len(f.sizes) != 1 || f.sizes[0] != 120 || len(f.holds) != 2 || !f.holds[0] || f.holds[1] ||
		f.freed != 2 || f.opened != 1 || shown != 2 {
		t.Fatalf("%+v shown %d", f, shown)
	}
	if !strings.HasSuffix(f.urls[0], "&launcher=1") { // reset+open loads a fresh launcher launch URL
		t.Fatalf("reset opened %q", f.urls[0])
	}
	f.noWindow = true // no launcher window here: reset+open falls back to the Orbit window's palette, like the hotkey
	if w := e.req("POST", "/api/app/launcher", local, testKey, `{"op":"reset","open":true}`); w.Code != 200 || f.freed != 3 || shown != 3 {
		t.Fatalf("reset without a launcher: %d %+v shown %d", w.Code, f, shown)
	}
}

func TestLauncherURL(t *testing.T) {
	e := newEnv(t, nil)
	u := e.srv.LauncherURL()
	if !strings.Contains(u, "/#launch=") || !strings.HasSuffix(u, "&launcher=1") || u == e.srv.LauncherURL() {
		t.Fatalf("launcher url %q", u)
	}
}

func TestLauncherIntents(t *testing.T) {
	for v, ok := range map[string]bool{
		"palette": true, "sheet:timer": true, "sheet:device:peer1": true, "sheet:device:bt:aa:bb": true,
		"sheet:" + strings.Repeat("a", 24): true, "sheet:a:" + strings.Repeat("x", 64): true,
		"Palette": false, "palette:x": false, "sheet:": false, "sheet:Timer": false, "sheet:t1": false,
		"sheet:" + strings.Repeat("a", 25): false, "sheet:a:": false, "sheet:a:b c": false, "sheet:a:<x>": false,
		"sheet:a:" + strings.Repeat("x", 65): false, "sheet::x": false, "sheet:a b": false,
	} {
		if validIntent(v) != ok {
			t.Errorf("validIntent(%q) = %v", v, !ok)
		}
	}
	shown := 0
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.OnShow = func() { shown++ } })
	for _, c := range []struct { // in order: the last valid one is the intent left
		body string
		code int
	}{{`{"intent":"palette"}`, 200}, {`{"intent":"sheet:timer:25"}`, 200}, {`{"intent":"sheet:Timer"}`, 400}, {`{"intent":"sheet:"}`, 400}} {
		if w := e.req("POST", "/api/app/open", local, testKey, c.body); w.Code != c.code {
			t.Fatalf("open %s: %d %s", c.body, w.Code, w.Body)
		}
	}
	if shown != 2 {
		t.Fatalf("shown %d", shown)
	}
	if w := e.req("POST", "/api/app/intent", local, testKey, "{}"); !strings.Contains(w.Body.String(), `"open":"sheet:timer:25"`) {
		t.Fatalf("intent %s", w.Body)
	}
}

// exchangeLaunch trades a launch URL for a session cookie (as the page does) and reports whether it came up locked.
func exchangeLaunch(t *testing.T, e *env, u string) (locked bool, cookie string) {
	t.Helper()
	_, tok, _ := strings.Cut(u, "#launch=")
	tok, _, _ = strings.Cut(tok, "&")
	r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/app/session", strings.NewReader(`{"launch":"`+tok+`"}`))
	r.RemoteAddr = local
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	var out struct{ Locked bool }
	json.Unmarshal(w.Body.Bytes(), &out)
	for _, c := range w.Result().Cookies() {
		cookie = c.Value
	}
	if w.Code != 200 || cookie == "" {
		t.Fatalf("session: %d %s", w.Code, w.Body)
	}
	return out.Locked, cookie
}

// withCookie sends a request on this PC with a given session cookie.
func withCookie(e *env, ck, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:47800"+path, strings.NewReader(body))
	r.RemoteAddr = local
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: ck})
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	return w
}

// unlockAs marks the session of cookie ck unlocked, as a correct PIN / Windows Hello does (lock.go).
func unlockAs(e *env, ck string) {
	r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/app/unlock", nil)
	r.Header.Set("Cookie", sessionCookie+"="+ck)
	e.srv.SessionUnlock(r)
}

// TestLauncherSessionLock: with the app lock on, the launcher follows the Orbit window's unlock, relocks with it,
// can hand off while locked, and never unlocks anything else.
func TestLauncherSessionLock(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	shown := 0
	f := newFakeLauncher(t)
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.Now = func() time.Time { return now }
		o.OnShow = func() { shown++ }
	})
	e.cfg.Update(func(c *config.Config) error { c.Lock = config.Lock{Mode: config.LockPIN, PinHash: "x"}; return nil })
	code := func(ck, method, path, body string) int { return withCookie(e, ck, method, path, body).Code }

	// The Orbit window is locked, so a fresh launcher starts locked too: it can hide / size / hold its window for
	// Hello / hand off / reset, nothing else.
	_, dash := exchangeLaunch(t, e, e.srv.LaunchURL())
	locked, lnch := exchangeLaunch(t, e, e.srv.LauncherURL())
	if !locked || code(lnch, "GET", "/api/paired", "") != 423 || code(lnch, "POST", "/api/app/open", `{"intent":"palette"}`) != 423 {
		t.Fatal("the launcher must start locked while the Orbithread window is")
	}
	for _, body := range []string{`{"op":"hide"}`, `{"op":"size","h":90}`, `{"op":"open"}`, `{"op":"orbit"}`,
		`{"op":"hold","on":true}`, `{"op":"hold","on":false}`, `{"op":"reset"}`} {
		if c := code(lnch, "POST", "/api/app/launcher", body); c != 200 {
			t.Fatalf("locked launcher %s: %d", body, c)
		}
	}
	if shown != 2 || f.hidden != 3 || len(f.holds) != 2 || f.freed != 1 {
		t.Fatalf("shown %d %+v", shown, f)
	}
	unlockAs(e, dash)
	if w := withCookie(e, dash, "POST", "/api/app/intent", "{}"); !strings.Contains(w.Body.String(), `"open":"palette"`) {
		t.Fatalf("hand-off intent %d %s", w.Code, w.Body)
	}
	e.srv.LockSessions()

	// Unlocking the launcher itself (PIN) unlocks only the launcher.
	unlockAs(e, lnch)
	if code(lnch, "GET", "/api/paired", "") != 200 || code(dash, "GET", "/api/paired", "") != 423 {
		t.Fatal("the launcher's own unlock must stay its own")
	}

	// Unlocking the Orbit window carries over to the launcher (on its next request, after its own idle relock)...
	now = now.Add(6 * time.Minute)
	if code(lnch, "GET", "/api/paired", "") != 423 {
		t.Fatal("an idle launcher relocks")
	}
	unlockAs(e, dash)
	if code(lnch, "GET", "/api/paired", "") != 200 {
		t.Fatal("the launcher must follow the Orbithread window's unlock")
	}
	locked, l2 := exchangeLaunch(t, e, e.srv.LauncherURL())
	if locked || code(l2, "GET", "/api/paired", "") != 200 {
		t.Fatal("a fresh launcher must start unlocked while the Orbithread window is")
	}
	if code(lnch, "GET", "/api/paired", "") != 401 {
		t.Fatal("a reloaded launcher replaces its last session")
	}
	lnch = l2
	// ... but not once the Orbit window has been idle, nor after a relock.
	now = now.Add(6 * time.Minute)
	if code(lnch, "GET", "/api/paired", "") != 423 {
		t.Fatal("the launcher must relock when the Orbithread window is idle")
	}
	unlockAs(e, dash)
	if code(lnch, "GET", "/api/paired", "") != 200 {
		t.Fatal("unlocked again")
	}
	e.srv.LockSessions()
	if code(lnch, "GET", "/api/paired", "") != 423 || code(dash, "GET", "/api/paired", "") != 423 {
		t.Fatal("LockSessions locks the launcher too")
	}
	if locked, _ := exchangeLaunch(t, e, e.srv.LauncherURL()); !locked {
		t.Fatal("a fresh launcher after a relock starts locked")
	}

}

// TestLauncherWithoutSession: a launcher page whose session is gone can still hide its window, hand off or ask for a
// fresh page (from the dashboard origin, as this OS user), so Esc never silently fails and a dead page recovers.
func TestLauncherWithoutSession(t *testing.T) {
	f := newFakeLauncher(t)
	e := newEnv(t, nil)
	if c := withCookie(e, "gone", "POST", "/api/app/launcher", `{"op":"hide"}`).Code; c != 200 || f.hidden != 1 {
		t.Fatalf("no session: %d", c)
	}
	if c := withCookie(e, "gone", "POST", "/api/app/launcher", `{"op":"reset","open":true}`).Code; c != 200 || f.freed != 1 || f.opened != 1 {
		t.Fatalf("no session, reset: %d %+v", c, f)
	}
	if c := withCookie(e, "gone", "POST", "/api/app/launcher", `{"op":"bogus"}`).Code; c != 400 {
		t.Fatalf("no session, bad op: %d", c)
	}
	for _, body := range []string{`{"op":"hide"}`, `{"op":"reset"}`} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:47800/api/app/launcher", strings.NewReader(body))
		r.RemoteAddr = local
		r.Header.Set("Origin", "http://127.0.0.1:3000")
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("other origin %s: %d", body, w.Code)
		}
	}
	e.sameUser = false
	for _, body := range []string{`{"op":"hide"}`, `{"op":"reset","open":true}`} {
		if c := withCookie(e, "gone", "POST", "/api/app/launcher", body).Code; c != 403 {
			t.Fatalf("another OS user %s: %d", body, c)
		}
	}
	if f.hidden != 1 || f.freed != 1 || f.opened != 1 {
		t.Fatalf("refused requests reached the window: %+v", f)
	}
}

// Without a session the same-user check is all that stands between another OS user and this user's launcher: a
// platform that can't make it refuses instead of waving the request through. A live session isn't asked.
func TestLauncherWithoutSessionFailsClosed(t *testing.T) {
	f := newFakeLauncher(t)
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.SameUser = func(_, _ netip.AddrPort) (bool, error) { return false, platform.ErrUnsupported }
	})
	for _, body := range []string{`{"op":"hide"}`, `{"op":"reset","open":true}`} {
		if c := withCookie(e, "gone", "POST", "/api/app/launcher", body).Code; c != 403 {
			t.Fatalf("no session, user unknown, %s: %d", body, c)
		}
	}
	if f.hidden != 0 || f.freed != 0 || f.opened != 0 {
		t.Fatalf("refused requests reached the window: %+v", f)
	}
	if c := e.req("POST", "/api/app/launcher", local, "session", `{"op":"hide"}`).Code; c != 200 || f.hidden != 1 {
		t.Fatalf("with a session: %d %+v", c, f)
	}
}

// TestLauncherSessionChurn: launcher reloads keep one session, the cap evicts the least recently used session (never
// a window in use), and a warm launcher's session slides past sessionTTL.
func TestLauncherSessionChurn(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = func() time.Time { return now } })
	_, dash := exchangeLaunch(t, e, e.srv.LaunchURL())
	var lnch string
	for i := 0; i < 40; i++ {
		now = now.Add(11 * time.Minute)
		_, lnch = exchangeLaunch(t, e, e.srv.LauncherURL())
		if withCookie(e, dash, "GET", "/api/paired", "").Code != 200 {
			t.Fatalf("launcher load %d evicted the Orbithread window", i)
		}
	}
	n := 0
	for _, ss := range e.srv.sessions {
		if ss.launcher {
			n++
		}
	}
	if n != 1 || len(e.srv.sessions) != 2 {
		t.Fatalf("%d launcher sessions of %d", n, len(e.srv.sessions))
	}
	for i := 0; i < 2*maxSessions; i++ { // pop-outs and flyouts come and go; the Orbit window keeps being used
		now = now.Add(time.Second)
		exchangeLaunch(t, e, e.srv.LaunchURL())
		if withCookie(e, dash, "GET", "/api/paired", "").Code != 200 || withCookie(e, lnch, "GET", "/api/paired", "").Code != 200 {
			t.Fatalf("session %d evicted a window in use", i)
		}
	}
	if len(e.srv.sessions) > maxSessions {
		t.Fatalf("%d sessions", len(e.srv.sessions))
	}
	for i := 0; i < 80; i++ { // 13 h of use every 10 min
		now = now.Add(10 * time.Minute)
		if withCookie(e, lnch, "GET", "/api/paired", "").Code != 200 {
			t.Fatalf("a warm launcher's session expired after %s", time.Duration(i+1)*10*time.Minute)
		}
	}
}

func TestHeldText(t *testing.T) {
	var h heldText
	h.put("  what is new?\n")
	if a, b := h.take(), h.take(); a != "what is new?" || b != "" {
		t.Errorf("%q, then %q", a, b)
	}
	h.put(strings.Repeat("é", 300))
	if n := len([]rune(h.take())); n != launcherTextMax {
		t.Errorf("%d characters", n)
	}
	h.put("old")
	h.until = time.Now().Add(-time.Second)
	if s := h.take(); s != "" {
		t.Errorf("a later opening starts with %q", s)
	}
}

// Locked, the launcher's field takes the PIN: the text isn't given out.
func TestHeldTextLocked(t *testing.T) {
	e := newEnv(t, nil)
	e.cfg.Update(func(c *config.Config) error { c.Lock = config.Lock{Mode: config.LockPIN, PinHash: "x"}; return nil })
	e.srv.launcherText.put("hello")
	_, lnch := exchangeLaunch(t, e, e.srv.LauncherURL())
	e.srv.LockSessions()
	if w := withCookie(e, lnch, "POST", "/api/voice/key/now", `{"op":"shown"}`); w.Code != 200 || strings.Contains(w.Body.String(), "hello") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if s := e.srv.launcherText.take(); s != "hello" {
		t.Errorf("it is gone: %q", s)
	}
}
