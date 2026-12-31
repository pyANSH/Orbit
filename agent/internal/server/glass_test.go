// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/glass/core"
	"orbit/internal/glass/run"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// fakeGlass is the shell and Windows' taskbar as the server sees them.
type fakeGlass struct {
	mu    sync.Mutex
	calls []string // recover, apply <style>, stop
	set   core.Settings
	host  core.Host
	st    run.Status
	err   error // Apply's
	asks  int
	tell  func()
	hold  time.Duration   // how long Apply takes
	perf  core.PerfReport // At "": it doesn't run
}

func (f *fakeGlass) log(s string) { f.mu.Lock(); f.calls = append(f.calls, s); f.mu.Unlock() }
func (f *fakeGlass) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

func newFakeGlass(t *testing.T) *fakeGlass {
	t.Helper()
	f := &fakeGlass{st: run.Status{Supported: true, Notices: "allowed", Hotkey: "Ctrl+Alt+Shift+H"}}
	oldApply, oldStop, oldStatus, oldAsk, oldSup, oldChange, oldRec, oldDir, oldGuard, oldOS, oldPerf := glassApply, glassStop, glassStatus, glassAsk, glassSupported, glassOnChange, glassRecover, glassDir, glassGuard, goos, glassPerf
	t.Cleanup(func() {
		glassApply, glassStop, glassStatus, glassAsk, glassSupported, glassOnChange, glassRecover, glassDir, glassGuard, goos, glassPerf = oldApply, oldStop, oldStatus, oldAsk, oldSup, oldChange, oldRec, oldDir, oldGuard, oldOS, oldPerf
	})
	dir := t.TempDir()
	goos = "windows"
	glassDir = func() string { return dir }
	glassGuard = func() string { return "guard.exe" } // as in the Store package
	glassSupported = func() error { return nil }
	glassOnChange = func(tell func()) { f.tell = tell }
	glassRecover = func(d string) error {
		if d != dir {
			t.Errorf("the taskbar's marker is looked for in %q", d)
		}
		f.log("recover")
		return nil
	}
	glassApply = func(s core.Settings, h core.Host) error {
		time.Sleep(f.hold)
		f.log("apply " + string(s.Style))
		f.mu.Lock()
		defer f.mu.Unlock()
		f.set, f.host = s, h
		f.st.Running, f.st.Style = s.Style != core.Off && f.err == nil, s.Style
		return f.err
	}
	glassStop = func() {
		f.log("stop")
		f.mu.Lock()
		f.st.Running, f.st.Style = false, core.Off
		f.mu.Unlock()
	}
	glassStatus = func() run.Status { f.mu.Lock(); defer f.mu.Unlock(); return f.st }
	glassPerf = func() (core.PerfReport, bool) { f.mu.Lock(); defer f.mu.Unlock(); return f.perf, f.perf.At != "" }
	glassAsk = func() (string, error) { f.mu.Lock(); f.asks++; f.mu.Unlock(); return "denied", nil }
	return f
}

func (f *fakeGlass) want(t *testing.T, what string, calls ...string) {
	t.Helper()
	if got := f.take(); !slices.Equal(got, calls) {
		t.Errorf("%s: %q, want %q", what, got, calls)
	}
}

func glassGet(t *testing.T, w interface{ Bytes() []byte }) (g glassJSON) {
	t.Helper()
	if err := json.Unmarshal(w.Bytes(), &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func (e *env) putGlass(t *testing.T, body string, code int) glassJSON {
	t.Helper()
	w := e.req("PUT", "/api/app/glass", local, testKey, body)
	if w.Code != code {
		t.Fatalf("PUT %s: %d %s, want %d", body, w.Code, w.Body, code)
	}
	return glassGet(t, w.Body)
}

func TestGlassEndpoint(t *testing.T) {
	f := newFakeGlass(t)
	e := newEnv(t, nil)
	stop := e.srv.StartGlass()
	defer stop()
	waitUntil(t, func() bool { e.srv.glass.mu.Lock(); defer e.srv.glass.mu.Unlock(); return e.srv.glass.started })

	w := e.req("GET", "/api/app/glass", local, testKey, "")
	if g := glassGet(t, w.Body); w.Code != 200 || g != (glassJSON{Supported: true, Style: "off", Rest: "notch", HideTaskbar: true, TakeKeys: true, Hotkey: "Ctrl+Alt+Shift+H", Notices: "allowed"}) {
		t.Fatalf("%d %+v", w.Code, g)
	}
	f.take()
	for _, body := range []string{`{"style":"neon"}`, `{"style":""}`, `{"style":"Float"}`, `{"style":"neon","takeKeys":false}`, `{}`, `{"style":4}`, `{"rest":"sometimes"}`, `{"style":"float","rest":""}`} {
		e.putGlass(t, body, 400)
	}
	if e.cfg.Get().GlassShell != (config.GlassShell{Style: "off", Rest: "notch", HideTaskbar: true, TakeKeys: true}) {
		t.Errorf("a refused change was kept: %+v", e.cfg.Get().GlassShell)
	}
	f.want(t, "refused")

	if g := e.putGlass(t, `{"on":true}`, 200); g.Style != "float" || !g.Running {
		t.Errorf("on without a style: %+v", g)
	}
	f.want(t, "on", "apply float")
	if f.set != (core.Settings{Style: core.Float, Rest: core.RestNotch, HideTaskbar: true, TakeKeys: true, Dir: glassDir(), Guard: "guard.exe"}) {
		t.Errorf("applied %+v", f.set)
	}
	if g := e.putGlass(t, `{"style":"rail","takeKeys":false,"hideTaskbar":false}`, 200); g.Style != "rail" || g.TakeKeys || g.HideTaskbar {
		t.Errorf("%+v", g)
	}
	if g := e.putGlass(t, `{"on":true}`, 200); g.Style != "rail" {
		t.Errorf("on while it is on: %+v", g)
	}
	time.Sleep(50 * time.Millisecond) // the config's watcher comes later, and finds it done
	f.want(t, "one Apply for one change", "apply rail")
	if g := e.putGlass(t, `{"rest":"always"}`, 200); g.Rest != "always" || g.Style != "rail" || f.set.Rest != core.RestAlways {
		t.Errorf("another rest: %+v, applied %+v", g, f.set)
	}
	time.Sleep(50 * time.Millisecond)
	f.want(t, "another rest", "apply rail")
	for _, r := range []string{"small", "none", "clear", "notch"} {
		if g := e.putGlass(t, `{"rest":"`+r+`"}`, 200); g.Rest != r || string(f.set.Rest) != r {
			t.Errorf("rest %s: %+v, applied %+v", r, g, f.set)
		}
		f.want(t, "rest "+r, "apply rail")
	}
	if g := e.putGlass(t, `{"on":false}`, 200); g.Style != "off" || g.Running {
		t.Errorf("off: %+v", g)
	}
	time.Sleep(50 * time.Millisecond)
	f.want(t, "off", "apply off")

	e.req("POST", "/api/app/glass/notices", local, testKey, "")
	if f.asks != 1 {
		t.Errorf("asked %d times", f.asks)
	}
}

func TestGlassLocalOnly(t *testing.T) {
	newFakeGlass(t)
	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	for _, r := range [][2]string{{"GET", "/api/app/glass"}, {"PUT", "/api/app/glass"}, {"GET", "/api/app/glass/perf"}, {"POST", "/api/app/glass/notices"}} {
		if w := e.req(r[0], r[1], "100.64.5.5:4000", tok, `{"style":"float","takeKeys":true}`); w.Code != 403 {
			t.Errorf("%v from a phone: %d", r, w.Code)
		}
		if w := e.req(r[0], r[1], local, "", `{"style":"float"}`); w.Code != 401 {
			t.Errorf("%v signed out: %d", r, w.Code)
		}
	}
	if e.cfg.Get().GlassShell.Style != "off" {
		t.Error("a phone turned it on")
	}
}

// The shell's record of its own speed: in full on its route, in short with the settings.
func TestGlassPerf(t *testing.T) {
	f := newFakeGlass(t)
	e := newEnv(t, nil)
	if w := e.req("GET", "/api/app/glass/perf", local, testKey, ""); w.Code != 404 || !strings.Contains(w.Body.String(), "isn't running") {
		t.Errorf("without a shell: %d %s", w.Code, w.Body)
	}
	if g := glassGet(t, e.req("GET", "/api/app/glass", local, testKey, "").Body); g.Speed != nil {
		t.Errorf("without a shell: %+v", g.Speed)
	}
	r := core.NewRecorder(time.Now())
	for range 3 {
		r.Interaction(core.Interaction{Kind: "open", What: "launcher", First: 20 * time.Millisecond, Rest: 700 * time.Millisecond, Frames: 30, Missed: 10, Spent: core.Spent{core.PhaseInk: 300 * time.Millisecond}})
	}
	p := r.Report(time.Now())
	p.Around.Glass, p.Around.GlassWhy = "tint", "chosen in the settings"
	f.mu.Lock()
	f.perf = p
	f.mu.Unlock()
	w := e.req("GET", "/api/app/glass/perf", local, testKey, "")
	var got core.PerfReport
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || len(got.Interactions) != 3 || got.Interactions[0].Phases["ink"] != 300 || got.Kinds[0].Kind != "open launcher" {
		t.Errorf("%d %v %+v", w.Code, err, got)
	}
	g := glassGet(t, e.req("GET", "/api/app/glass", local, testKey, "").Body)
	if g.Speed == nil || *g.Speed != (glassSpeed{Openings: 3, OpensIn: 700, Missed: 25, Slow: true, SlowMs: 700, Cause: p.Cause, Glass: "tint", GlassWhy: "chosen in the settings"}) || p.Cause == "" {
		t.Errorf("%+v", g.Speed)
	}
}

func TestGlassLight(t *testing.T) {
	f := newFakeGlass(t)
	e := newEnv(t, nil)
	defer e.srv.StartGlass()()
	waitUntil(t, func() bool { e.srv.glass.mu.Lock(); defer e.srv.glass.mu.Unlock(); return e.srv.glass.started })
	if g := e.putGlass(t, `{"style":"rail"}`, 200); g.Light {
		t.Error("on by default")
	}
	if g := e.putGlass(t, `{"light":true}`, 200); !g.Light || g.Style != "rail" || !e.cfg.Get().GlassShell.Light {
		t.Errorf("%+v", g)
	}
	f.mu.Lock()
	on := f.set.Light
	f.mu.Unlock()
	if !on {
		t.Error("the running shell doesn't hear of it")
	}
	e.putGlass(t, `{"light":"yes"}`, 400)
	if g := e.putGlass(t, `{"light":false}`, 200); g.Light {
		t.Errorf("%+v", g)
	}
}

func TestGlassUnsupported(t *testing.T) {
	for name, c := range map[string]struct {
		mod  func(o *Options)
		os   string
		err  error
		says string
	}{
		"a Mac":       {nil, "darwin", nil, "needs Windows"},
		"old Windows": {nil, "windows", errors.New("needs Windows 10 version 1903"), "1903"},
		"demo":        {func(o *Options) { o.Demo = true }, "windows", nil, "demo"},
		"dry run":     {func(o *Options) { o.DryRun = true }, "windows", nil, "dry run"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeGlass(t)
			glassSupported = func() error { return c.err }
			fe := newFeat(t, c.mod)
			goos = c.os
			fe.cfg.Update(func(x *config.Config) error { x.GlassShell.Style = "float"; return nil })
			stop := fe.srv.StartGlass()
			w := as(localPeer, fe.srv.getGlass, "GET", "/api/app/glass", "", nil)
			if g := glassGet(t, w.Body); g.Supported || !strings.Contains(g.Reason, c.says) || g.Running {
				t.Errorf("%+v", g)
			}
			if w := as(localPeer, fe.srv.putGlass, "PUT", "/api/app/glass", `{"style":"bar"}`, nil); w.Code != 501 || errText(w) == "" {
				t.Errorf("put: %d %s", w.Code, w.Body)
			}
			if w := as(localPeer, fe.srv.putGlass, "PUT", "/api/app/glass", `{"style":"neon"}`, nil); w.Code != 400 {
				t.Errorf("an unknown style: %d", w.Code)
			}
			if fe.cfg.Get().GlassShell.Style != "float" {
				t.Error("a refused change was kept")
			}
			stop()
			f.want(t, "nothing is touched")
		})
	}
}

// Every start puts back what a killed Orbithread left, before a shell opens and also when none does.
func TestGlassRecovers(t *testing.T) {
	for style, want := range map[string][]string{"off": {"recover", "stop"}, "hub": {"recover", "apply hub", "stop"}} {
		t.Run(style, func(t *testing.T) {
			f := newFakeGlass(t)
			fe := newFeat(t, nil)
			fe.cfg.Update(func(c *config.Config) error { c.GlassShell.Style = style; return nil })
			stop := fe.srv.StartGlass()
			waitUntil(t, func() bool { return (style == "off") || glassStatus().Running })
			time.Sleep(20 * time.Millisecond)
			stop()
			stop()
			f.want(t, "a run", want...)
			fe.cfg.Update(func(c *config.Config) error { c.GlassShell.Style = "bar"; return nil })
			fe.srv.applyGlass(true)
			time.Sleep(20 * time.Millisecond)
			f.want(t, "after quitting")
		})
	}
	f := newFakeGlass(t)
	RecoverGlass()
	f.want(t, "the start of the app", "recover")
	goos = "linux"
	RecoverGlass()
	f.want(t, "elsewhere")
}

// Quitting while the shell is still opening waits for it, and nothing opens afterwards.
func TestGlassStopWhileOpening(t *testing.T) {
	f := newFakeGlass(t)
	f.hold = 80 * time.Millisecond
	fe := newFeat(t, nil)
	fe.cfg.Update(func(c *config.Config) error { c.GlassShell.Style = "float"; return nil })
	stop := fe.srv.StartGlass()
	time.Sleep(20 * time.Millisecond)
	stop()
	if got := f.take(); len(got) == 0 || got[len(got)-1] != "stop" {
		t.Errorf("%q", got)
	}
	time.Sleep(100 * time.Millisecond)
	f.want(t, "after quitting")
}

func TestGlassApplyOnlyOnChange(t *testing.T) {
	f := newFakeGlass(t)
	fe := newFeat(t, nil)
	stop := fe.srv.StartGlass()
	defer stop()
	change := func(do func(c *config.Config)) {
		t.Helper()
		fe.cfg.Update(func(c *config.Config) error { do(c); return nil })
		time.Sleep(30 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	f.take()
	change(func(c *config.Config) { c.LeftHomeNotice = !c.LeftHomeNotice })
	change(func(c *config.Config) { c.GlassShell.TakeKeys, c.GlassShell.HideTaskbar = true, false }) // it is off
	f.want(t, "nothing to do")
	change(func(c *config.Config) { c.GlassShell.Style = "bar" })
	f.want(t, "the style", "apply bar")
	change(func(c *config.Config) { c.LeftHomeNotice = !c.LeftHomeNotice })
	f.want(t, "another setting")
	change(func(c *config.Config) { c.GlassShell.HideTaskbar = true })
	f.want(t, "the taskbar", "apply bar")

	// It closed by itself: other settings leave it closed, asking for it again opens it.
	f.mu.Lock()
	f.st.Running, f.st.Error = false, "the scene broke"
	f.mu.Unlock()
	fe.srv.applyGlass(false)
	f.want(t, "it broke")
	if w := as(localPeer, fe.srv.putGlass, "PUT", "/api/app/glass", `{"style":"bar"}`, nil); w.Code != 200 {
		t.Errorf("%d", w.Code)
	}
	f.want(t, "again", "apply bar")
}

// The island's own window stays away only while a bar runs that shows it; the call island is not in this at all.
func TestGlassSuppressesIslandOnlyInBar(t *testing.T) {
	f := newFakeGlass(t)
	var mu sync.Mutex
	var prefs platform.IslandPrefs
	oldShow, oldHost, oldStop, oldPrefs, oldChanged := mediaIslandShow, mediaIslandHost, mediaIslandStop, islandPrefsSet, mediaChangedSet
	t.Cleanup(func() {
		mediaIslandShow, mediaIslandHost, mediaIslandStop, islandPrefsSet, mediaChangedSet = oldShow, oldHost, oldStop, oldPrefs, oldChanged
	})
	mediaIslandShow = func(*platform.MediaIslandItem, *platform.IslandPos) {}
	mediaIslandHost = func(*platform.MediaIslandHost) {}
	mediaIslandStop = func() {}
	mediaChangedSet = func(func()) {}
	islandPrefsSet = func(p platform.IslandPrefs) { mu.Lock(); prefs = p; mu.Unlock() }
	on := func() bool { mu.Lock(); defer mu.Unlock(); return prefs.On }

	e := newEnv(t, nil)
	stopIsland := e.srv.StartMediaIsland()
	defer stopIsland()
	stop := e.srv.StartGlass()
	defer stop()
	waitUntil(t, on)
	mu.Lock()
	before := prefs
	mu.Unlock()
	for _, style := range []string{"bar", "float", "bar", "rail", "bar", "hub", "bar", "off"} {
		e.putGlass(t, `{"style":"`+style+`"}`, 200)
		start := time.Now()
		waitUntil(t, func() bool { return on() == (style != "bar") })
		if time.Since(start) > time.Second {
			t.Errorf("%s: the island followed only with its next round", style)
		}
		mu.Lock()
		if p := prefs; style != "bar" && p != before {
			t.Errorf("%s: the island isn't as before: %+v, was %+v", style, p, before)
		}
		mu.Unlock()
	}
	// A bar that broke has no island: the window is back.
	e.putGlass(t, `{"style":"bar"}`, 200)
	waitUntil(t, func() bool { return !on() })
	f.mu.Lock()
	f.st.Running = false
	f.mu.Unlock()
	f.tell()
	waitUntil(t, on)
}

func TestGlassSettingsFile(t *testing.T) {
	f := newFakeGlass(t)
	e, _ := newSettingsEnv(t)
	stop := e.srv.StartGlass()
	defer stop()
	time.Sleep(20 * time.Millisecond)
	f.take()
	file := e.settingsFile(t)
	if file["glassShell.style"] != "off" || file["glassShell.rest"] != "notch" || file["glassShell.hideTaskbar"] != true || file["glassShell.takeKeys"] != true || file["glassShell.light"] != false {
		t.Fatalf("%v %v %v", file["glassShell.style"], file["glassShell.hideTaskbar"], file["glassShell.takeKeys"])
	}
	// Turned off, a file doesn't turn it on again.
	e.putGlass(t, `{"takeKeys":false}`, 200)
	time.Sleep(20 * time.Millisecond)
	f.take()
	set := map[string]any{"glassShell": map[string]any{"style": "hub", "rest": "clear", "hideTaskbar": false, "light": true, "takeKeys": true}}
	for _, q := range []string{"?dryRun=1", ""} {
		a := e.putSettings(t, q, set, 200)
		if len(a.Changes) != 4 || !strings.Contains(a.skipped("glassShell.takeKeys"), "reads the keyboard") {
			t.Errorf("%q: %+v", q, a)
		}
		if q != "" {
			f.want(t, "a dry run")
		}
	}
	time.Sleep(30 * time.Millisecond)
	f.want(t, "applied", "apply hub")
	if g := e.cfg.Get().GlassShell; g != (config.GlassShell{Style: "hub", Rest: "clear", Light: true}) {
		t.Errorf("%+v", g)
	}
	e.putSettings(t, "", map[string]any{"glassShell.style": "neon"}, 400)
	e.putSettings(t, "", map[string]any{"glassShell.rest": "sometimes"}, 400)
	// On, a file keeps it on or turns it off.
	e.putGlass(t, `{"takeKeys":true}`, 200)
	if a := e.putSettings(t, "", map[string]any{"glassShell.takeKeys": true}, 200); len(a.Changes)+len(a.Skipped) != 0 {
		t.Errorf("%+v", a)
	}
	if a := e.putSettings(t, "", map[string]any{"glassShell.takeKeys": false}, 200); len(a.Changes) != 1 || e.cfg.Get().GlassShell.TakeKeys {
		t.Errorf("%+v", a)
	}
	goos = "linux"
	if _, has := e.settingsFile(t)["glassShell.style"]; has {
		t.Error("a PC without the shell has its setting")
	}
}

// ---- what the shell gets from the agent ------------------------------------------------------------------

func startHost(t *testing.T, fe *feat) (*glassHost, func() int) {
	t.Helper()
	h := &glassHost{s: fe.srv}
	var mu sync.Mutex
	n := 0
	stop := h.Watch(func() { mu.Lock(); n++; mu.Unlock() })
	t.Cleanup(stop)
	return h, func() int { mu.Lock(); defer mu.Unlock(); return n }
}

func TestGlassHostOffHasNothing(t *testing.T) {
	newFakeGlass(t)
	fe := newFeat(t, nil)
	h := &glassHost{s: fe.srv}
	stop := h.Watch(func() {})
	fe.srv.addFeed(model.Msg{From: "phone1", FromName: "Pixel"}, model.NotificationBody{Key: "k", App: "Chat", Title: "Ann", Text: "hi"})
	waitUntil(t, func() bool { return len(h.State().Notices) == 1 })
	if fe.srv.events.Subscribers() != 1 {
		t.Error("it doesn't listen")
	}
	stop()
	if fe.srv.events.Subscribers() != 0 || fe.srv.glass.live.Load() != nil || glassCards.Load() != nil || h.st.Notices != nil {
		t.Error("something is left after the shell closed")
	}
}

func TestGlassNotices(t *testing.T) {
	newFakeGlass(t)
	fe := newFeat(t, nil)
	h, told := startHost(t, fe)
	h.State()
	was := told()
	it := fe.srv.addFeed(model.Msg{From: "phone1", FromName: "Pixel", Time: time.Now()}, model.NotificationBody{Key: "k", App: "Bank", Title: "Code", Text: "Your code is 482913",
		Actions: []model.NotifAction{{Index: 0, Title: "Mark read"}, {Index: 1, Title: "Reply", Reply: true}}})
	if told() == was {
		t.Error("a new notification isn't told")
	}
	n := h.State().Notices
	if len(n) != 1 || n[0].ID != "feed:"+it.ID || n[0].App != "Bank" || n[0].Source != "orbit" {
		t.Fatalf("%+v", n)
	}
	var ids []string
	for _, b := range n[0].Buttons {
		ids = append(ids, b.ID)
	}
	if !slices.Equal(ids, []string{"code", "act0", "open", "dismiss"}) {
		t.Errorf("buttons %v", ids)
	}
	if err := h.Act(core.Action{Kind: "noticeButton", ID: n[0].ID, Arg: "act7"}); err == nil {
		t.Error("a button the phone never listed was pressed")
	}
	if err := h.Act(core.Action{Kind: "noticeButton", ID: n[0].ID, Arg: "act0"}); err != nil {
		t.Error(err)
	}
	if err := h.Act(core.Action{Kind: "noticeButton", ID: n[0].ID, Arg: "dismiss"}); err != nil || len(h.State().Notices) != 0 {
		t.Errorf("dismiss: %v, %d left", err, len(h.State().Notices))
	}
	if err := h.Act(core.Action{Kind: "notice", ID: "win:3"}); err == nil {
		t.Error("something that isn't Orbithread's was taken")
	}

	// Privacy mode and a pause: nothing of it.
	fe.srv.addFeed(model.Msg{From: "phone1"}, model.NotificationBody{Key: "k2", App: "Chat", Title: "Ann", Text: "secret"})
	fe.cfg.Update(func(c *config.Config) error { c.Privacy.On = true; return nil })
	h.poke()
	if st := h.State(); len(st.Notices) != 0 || !st.Quiet || !st.Private {
		t.Errorf("privacy mode: %+v", st.Notices)
	}
	fe.cfg.Update(func(c *config.Config) error { c.Privacy = config.Privacy{Off: true}; return nil })
	h.poke()
	if st := h.State(); len(st.Notices)+len(st.Devices) != 0 || st.Media != nil {
		t.Errorf("Orbithread is off: %+v", st)
	}
	// Privacy mode still counts while Orbithread is off: Windows' own notifications stay out of the shell too.
	fe.cfg.Update(func(c *config.Config) error { c.Privacy = config.Privacy{On: true, Off: true}; return nil })
	h.poke()
	if st := h.State(); !st.Private || !st.Quiet {
		t.Errorf("privacy mode while off: private %v, quiet %v", st.Private, st.Quiet)
	}
	fe.cfg.Update(func(c *config.Config) error { c.Privacy = config.Privacy{}; return nil })
	h.poke()
	if len(h.State().Notices) != 1 {
		t.Error("it isn't back")
	}
	if err := h.Act(core.Action{Kind: "clearNotices"}); err != nil || len(h.State().Notices) != 0 {
		t.Errorf("clear: %v", err)
	}
}

func TestGlassAgentQuestions(t *testing.T) {
	newFakeGlass(t)
	fe := newFeat(t, nil)
	h, _ := startHost(t, fe)
	now := fe.now
	add := func(m AgentMsg) {
		fe.srv.amsg.mu.Lock()
		fe.srv.agentLocked()
		m.Agent, m.Created, m.State = "Claude", now, cmp.Or(m.State, "open")
		m.Expires = now.Add(time.Hour)
		fe.srv.amsg.list = append(fe.srv.amsg.list, &m)
		fe.srv.amsg.mu.Unlock()
		h.poke()
	}
	add(AgentMsg{ID: "q1", Kind: "question", Title: "Which one?", Options: []string{"A", "B"}})
	add(AgentMsg{ID: "q2", Kind: "question", Title: "hushed", Quiet: true})
	add(AgentMsg{ID: "q3", Kind: "question", Title: "answered", State: "answered"})
	add(AgentMsg{ID: "p1", Kind: "question", Title: "Allow Bash?", Tool: "Bash", Review: true, Options: []string{PermAllow, PermDeny}})
	add(AgentMsg{ID: "r1", Kind: "report", Title: "Done", State: "done"})
	st := h.State()
	got := map[string]core.Notice{}
	for _, n := range st.Notices {
		got[n.ID] = n
	}
	if len(got) != 3 || len(got["agent:q1"].Buttons) != 3 || got["agent:q1"].Buttons[1].Label != "B" {
		t.Fatalf("%+v", st.Notices)
	}
	if b := got["agent:p1"].Buttons; len(b) != 1 || b[0].ID != "open" {
		t.Errorf("a permission nobody can read whole here has the buttons %+v", b)
	}
	if err := h.Act(core.Action{Kind: "noticeButton", ID: "agent:p1", Arg: "a0"}); err == nil {
		t.Error("a permission was given unread")
	}
	if err := h.Act(core.Action{Kind: "noticeButton", ID: "agent:q1", Arg: "a1"}); err != nil {
		t.Fatal(err)
	}
	fe.srv.amsg.mu.Lock()
	if m := fe.srv.agentFind("q1"); m.State != "answered" || m.Answer != "B" {
		t.Errorf("%+v", m)
	}
	fe.srv.amsg.mu.Unlock()
	if err := h.Act(core.Action{Kind: "noticeButton", ID: "agent:q1", Arg: "a9"}); err == nil {
		t.Error("an answer that isn't there was given")
	}
	h.State()
	if err := h.Act(core.Action{Kind: "clearNotices"}); err != nil {
		t.Error(err)
	}
	if n := h.State().Notices; len(n) != 1 || n[0].ID != "agent:p1" {
		t.Errorf("after clearing: %+v", n)
	}
}

func TestGlassCards(t *testing.T) {
	newFakeGlass(t)
	fe := newFeat(t, nil)
	h, told := startHost(t, fe)
	var clicks []string
	was := told()
	fe.srv.ShowCard(platform.IslandCard{ID: "ctl", Kind: "info", Icon: "mic", Title: "Voice", Quiet: true, Buttons: []platform.IslandButton{{ID: "pause", Label: "Pause"}}}, func(b string) { clicks = append(clicks, "ctl:"+b) })
	fe.srv.ShowCard(platform.IslandCard{ID: "job", Kind: "job", Icon: "sparkles", Title: "Build", Text: "running", Accent: "live"}, func(b string) { clicks = append(clicks, "job:"+b) })
	fe.srv.ShowCard(platform.IslandCard{ID: "otp", Kind: "otp", Title: "Code", Text: "1234", Secret: true, Buttons: []platform.IslandButton{{ID: "copy", Label: "Copy"}}}, func(b string) { clicks = append(clicks, "otp:"+b) })
	if told() == was {
		t.Error("cards aren't told")
	}
	if c := h.State().Cards; len(c) != 0 {
		t.Errorf("the island shows them itself: %+v", c)
	}
	fe.srv.setGlassBar(true)
	c := h.State().Cards
	if len(c) != 3 || c[0].ID != "otp" || !c[0].Secret || c[1].ID != "job" || !c[1].Live || c[1].Icon != "spark" || c[2].ID != "ctl" {
		t.Fatalf("%+v", c)
	}
	act := func(id, b string) {
		t.Helper()
		if err := h.Act(core.Action{Kind: "card", ID: id, Arg: b}); err != nil {
			t.Error(err)
		}
	}
	act("otp", "") // its text, not a button: nothing is answered or thrown away
	act("ctl", "")
	act("otp", "copy")
	act("job", "")
	act("ctl", "pause")
	if !slices.Equal(clicks, []string{"otp:copy", "job:", "ctl:pause"}) {
		t.Errorf("clicks %v", clicks)
	}
	h.poke()
	h.State()
	if err := h.Act(core.Action{Kind: "card", ID: "otp", Arg: "copy"}); err == nil {
		t.Error("a card that is gone was clicked")
	}
	fe.srv.HideCard("ctl")
}

func TestGlassMediaAndDevices(t *testing.T) {
	newFakeGlass(t)
	e := newEnv(t, nil)
	h := &glassHost{s: e.srv}
	px := image.NewRGBA(image.Rect(0, 0, 2, 1))
	px.Set(0, 0, color.RGBA{10, 20, 30, 255})
	var b bytes.Buffer
	png.Encode(&b, px)
	art := "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
	bat := &model.Battery{Level: 86}
	h.setDevices([]model.Device{
		{ID: "self1", Name: "Desk", Source: "self", Online: true},
		{ID: "off", Name: "Old", Source: "agent", Agent: true},
		{ID: "ph", Name: "Pixel", Kind: "phone", Source: "report", Online: true, Via: "lan", Battery: bat,
			Media: &model.Media{Title: "Slow Tide", Artist: "Lumen", State: "playing", Art: art, DurationMs: 1000}},
		{ID: "buds", Name: "Buds", Source: "accessory", Online: true},
	})
	// The island's switch and its snooze are the island's.
	e.cfg.Update(func(c *config.Config) error { c.Island.Media = false; return nil })
	h.poke()
	st := h.State()
	if len(st.Devices) != 2 || st.Devices[0] != (core.Device{ID: "ph", Name: "Pixel", Kind: "phone", Line: "Nearby", Online: true, Battery: 86}) || st.Devices[1].Battery != -1 {
		t.Errorf("devices %+v", st.Devices)
	}
	m := st.Media
	if m == nil || m.Title != "Slow Tide" || !m.Playing || m.Art == nil || m.Art.W != 2 || !bytes.Equal(m.Art.Pix[:4], []byte{30, 20, 10, 255}) {
		t.Fatalf("media %+v", m)
	}
	if h.poke(); h.State().Media.Art != m.Art {
		t.Error("the same picture was read twice")
	}
	if err := h.Act(core.Action{Kind: "media", ID: "bogus"}); err == nil {
		t.Error("an unknown button")
	}
	for _, uri := range []string{"", "data:image/png;base64,!!", "data:text/html;base64,AAAA", "data:image/png;base64,AAAA"} {
		if artImage(uri) != nil {
			t.Errorf("%q is a picture", uri)
		}
	}
}

func TestGlassActs(t *testing.T) {
	newFakeGlass(t)
	shown := 0
	fe := newFeat(t, func(o *Options) { o.OnShow = func() { shown++ } })
	h, _ := startHost(t, fe)
	old := openLauncher
	t.Cleanup(func() { openLauncher = old })
	opened := 0
	openLauncher = func(url func() string) bool { opened++; return opened == 1 }
	if err := h.Act(core.Action{Kind: "ask", Arg: "hello"}); err != nil || opened != 1 || shown != 0 {
		t.Errorf("ask: %v, %d %d", err, opened, shown)
	}
	// The page takes the text when it says it shows: once, and not while its field takes the PIN.
	now := func(op string) (n keyNow) {
		w := httptest.NewRecorder()
		fe.srv.postVoiceKeyNow(w, httptest.NewRequest("POST", "/api/voice/key/now", strings.NewReader(`{"op":"`+op+`"}`)))
		if err := json.Unmarshal(w.Body.Bytes(), &n); err != nil || w.Code != 200 {
			t.Fatalf("%s: %d %s", op, w.Code, w.Body)
		}
		return n
	}
	if n := now("hidden"); n.Query != "" {
		t.Errorf("hidden has it: %+v", n)
	}
	if a, b := now("shown"), now("shown"); a.Query != "hello" || b.Query != "" {
		t.Errorf("the typed text: %q, then %q", a.Query, b.Query)
	}
	h.Act(core.Action{Kind: "ask"})
	if shown != 1 || fe.srv.intent.open != IntentPalette {
		t.Errorf("without a launcher: %q", fe.srv.intent.open)
	}
	h.Act(core.Action{Kind: "settings"})
	if fe.srv.intent.open != "settings:glass" {
		t.Errorf("settings: %q", fe.srv.intent.open)
	}
	sw := h.State().Switches
	if len(sw) != 1 || sw[0].ID != "coding" || !sw[0].Missing || sw[0].Line == "" {
		t.Errorf("Coding mode while its feature is off: %+v", sw)
	}
	if err := h.Act(core.Action{Kind: "switch", ID: "coding", Value: 1}); err == nil {
		t.Error("it was switched on")
	}
	for _, a := range []core.Action{{Kind: "app", ID: "Ann's"}, {Kind: "switch", ID: "Ann's"}, {Kind: "notice", ID: "Ann's"}, {Kind: "wifi", ID: "Ann's", Arg: "connect"}, {Kind: "tray", ID: "Ann's"}, {Kind: "Ann's"}} {
		if err := h.Act(a); err == nil || strings.Contains(err.Error(), "Ann") {
			t.Errorf("%+v: %v", a, err) // the shell shows and logs it
		}
	}
}

// Coding mode is the agent's one switch: it is there in every state, also while Orbithread is off or in privacy mode.
func TestGlassCodingAlwaysThere(t *testing.T) {
	newFakeGlass(t)
	fe := newFeat(t, nil)
	h, _ := startHost(t, fe)
	for what, p := range map[string]config.Privacy{"on": {}, "off": {Off: true}, "privacy mode": {On: true}, "both": {On: true, Off: true}} {
		fe.cfg.Update(func(c *config.Config) error { c.Privacy = p; return nil })
		h.poke()
		if sw := h.State().Switches; len(sw) != 1 || sw[0].ID != "coding" || sw[0].Line == "" {
			t.Errorf("%s: %+v", what, sw)
		}
	}
}
