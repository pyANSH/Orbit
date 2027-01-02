// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/registry"
)

type settingsAnswer struct {
	OK      bool
	Error   string
	Changes []settingChange
	Skipped []settingSkip
}

func (a settingsAnswer) change(key string) (settingChange, bool) {
	i := slices.IndexFunc(a.Changes, func(c settingChange) bool { return c.Key == key })
	if i < 0 {
		return settingChange{}, false
	}
	return a.Changes[i], true
}

func (a settingsAnswer) skipped(key string) string {
	for _, s := range a.Skipped {
		if s.Key == key {
			return s.Why
		}
	}
	return ""
}

func (e *env) settingsFile(t *testing.T) map[string]any {
	t.Helper()
	w := e.req("GET", "/api/settings/file", local, "session", "")
	var d settingsDoc
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &d) != nil || d.Orbit != "settings" || d.Version != 1 {
		t.Fatalf("file: %d %s", w.Code, w.Body)
	}
	return d.Settings
}

func (e *env) putSettings(t *testing.T, query string, settings map[string]any, code int) settingsAnswer {
	t.Helper()
	b, _ := json.Marshal(settingsDoc{Orbit: "settings", Version: 1, Settings: settings})
	w := e.req("PUT", "/api/settings/file"+query, local, "session", string(b))
	var a settingsAnswer
	if w.Code != code || json.Unmarshal(w.Body.Bytes(), &a) != nil {
		t.Fatalf("put %s%s: %d %s, want %d", b, query, w.Code, w.Body, code)
	}
	return a
}

// whole is everything config.json would hold.
func whole(e *env) string { b, _ := json.Marshal(e.cfg.Get()); return string(b) }

func newSettingsEnv(t *testing.T) (*env, *fakeShell) {
	t.Helper()
	sh := &fakeShell{on: true}
	clk := &syncClock{t: t0()}
	return newEnv(t, func(o *Options, _ *registry.Options) { o.Shell, o.Now = sh, clk.now }), sh
}

// The file as it is changes nothing, dry or not.
func TestSettingsFileRoundTrip(t *testing.T) {
	e, _ := newSettingsEnv(t)
	e.putSettings(t, "", e.settingsFile(t), 200) // what one test PC can't keep (a default it normalizes) settles here
	file, was := e.settingsFile(t), whole(e)
	if len(file) < 150 {
		t.Fatalf("only %d settings", len(file))
	}
	for _, q := range []string{"?dryRun=1", ""} {
		if a := e.putSettings(t, q, file, 200); !a.OK || len(a.Changes) != 0 || len(a.Skipped) != 0 {
			t.Fatalf("round trip %q: %+v", q, a)
		}
	}
	if whole(e) != was || !reflect.DeepEqual(e.settingsFile(t), file) {
		t.Fatal("the same file changed something")
	}
}

// Every setting with a switch or a list of choices: a dry run says the change and does nothing, then it applies, is in
// the file, and the old value puts it back.
func TestSettingsFileEveryKey(t *testing.T) {
	e, _ := newSettingsEnv(t)
	e.putSettings(t, "", e.settingsFile(t), 200)
	n := 0
	for _, k := range settingKeys {
		was, ok := e.settingsFile(t)[k.key]
		if !ok || k.apart || k.group == "shell" {
			continue
		}
		var to any
		switch v := was.(type) {
		case bool:
			to = !v
		case string:
			if i := slices.IndexFunc(k.vals, func(x string) bool { return x != v && x != "" }); i >= 0 {
				to = k.vals[i]
			}
		}
		if to == nil {
			continue
		}
		before := whole(e)
		a := e.putSettings(t, "?dryRun=1", map[string]any{k.key: to}, 200)
		if whole(e) != before {
			t.Errorf("%s: the dry run applied it", k.key)
		}
		if a.skipped(k.key) != "" { // this PC can't
			continue
		}
		if c, ok := a.change(k.key); !ok || !reflect.DeepEqual(c.From, was) || !reflect.DeepEqual(c.To, to) {
			t.Errorf("%s %v → %v: %+v", k.key, was, to, a)
			continue
		}
		b := e.putSettings(t, "", map[string]any{k.key: to}, 200)
		if !reflect.DeepEqual(a.Changes, b.Changes) {
			t.Errorf("%s: dry run %+v, applied %+v", k.key, a.Changes, b.Changes)
		}
		if got := e.settingsFile(t)[k.key]; !reflect.DeepEqual(got, to) {
			t.Errorf("%s: %v after setting %v", k.key, got, to)
		}
		back := map[string]any{}
		for _, c := range b.Changes {
			back[c.Key] = c.From
		}
		e.putSettings(t, "", back, 200)
		if got := e.settingsFile(t)[k.key]; !reflect.DeepEqual(got, was) {
			t.Errorf("%s: %v after putting %v back", k.key, got, was)
		}
		n++
	}
	if n < 80 {
		t.Fatalf("only %d keys tried", n)
	}
}

// Nothing that opens this PC, holds a secret or runs a program is in the file or taken from it.
func TestSettingsFileForbidden(t *testing.T) {
	e, _ := newSettingsEnv(t)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	e.cfg.Update(func(c *config.Config) error {
		c.LAN = config.LAN{Enabled: true, Port: 17801, Networks: []string{"SecretNet"}, Full: false}
		c.AdbPath = "/opt/secret-adb"
		return nil
	})
	w := e.req("GET", "/api/settings/file", local, "session", "")
	prompt := e.req("GET", "/api/settings/prompt", local, "session", "").Body.String()
	for _, s := range []string{tok, testKey, "SecretNet", "secret-adb", "android-1", "Open Steam", "self1", "tokenHash"} {
		if strings.Contains(w.Body.String(), s) || strings.Contains(prompt, s) {
			t.Errorf("%q is in the file or the prompt", s)
		}
	}
	for _, k := range settingKeys {
		if f := settingForbidden(k.key); f != whyWhat {
			t.Errorf("%s is both listed and forbidden (%s)", k.key, f)
		}
	}
	bad := map[string]any{
		"id": "x", "name": "x", "token": "x", "tokens": "x", "key": "x", "password": "x", "devices": []any{}, "permissions": map[string]any{"run": "allow"},
		"lan": map[string]any{"enabled": true, "full": true, "networks": []any{"Cafe"}}, "lan.full": true, "lan.anyNetwork": true, "lanAuto": true,
		"lan.networks": []any{"Cafe"}, "bluetooth": map[string]any{"enabled": true}, "bluetooth.enabled": true, "pairing": true, "fullAccess": true, "lock": map[string]any{"enabled": false}, "lock.enabled": false, "appLock": false,
		"remoteAgents": true, "remoteAgents.on": true, "agentLink": "x", "agentLink.on": true, "commands": []any{map[string]any{"label": "a", "run": "calc.exe"}},
		"runCommands": true, "features.commands": true, "screenAdmin": true, "screen": true, "screen.admin": true, "update": "x", "update.source": "x", "updateUrl": "x",
		"voice.claude.where": "wsl", "voice.claude.distro": "x", "voice.claude.wslDir": "/", "voice.claude.dir": "/", "voice.claude.mcp": true,
		"voice.claude": map[string]any{"mcp": true}, "voice.custom": []any{}, "adbPath": "x", "adb": "x", "coding.profile.elevate": true, "coding.meter.tuya": map[string]any{"key": "x"},
		"rules": []any{}, "scenes": []any{}, "home": map[string]any{"token": "x"}, "home.token": "x", "agents.readNotifications": true, "walkAwayLock": true,
		"vault.dir": "/", "screenshots.folder": "/", "nonsense": 1,
		"shareMouse.accept": true, "shareMouse": map[string]any{"accept": true}, "features.screen": true, "features.remote": true, "features.sharemouse": true,
	}
	was := whole(e)
	for key, v := range bad {
		for _, q := range []string{"?dryRun=1", ""} {
			a := e.putSettings(t, q, map[string]any{key: v}, 200)
			if len(a.Changes) != 0 || len(a.Skipped) == 0 || a.Skipped[0].Why == "" {
				t.Errorf("%s%s: %+v", key, q, a)
			}
		}
		if settingByKey(key) != nil {
			t.Errorf("%s is a setting of the file", key)
		}
	}
	if whole(e) != was {
		t.Error("a forbidden key changed something")
	}
	// what would let another device see or control this PC says so
	if a := e.putSettings(t, "", map[string]any{"shareMouse.accept": true, "features.screen": true}, 200); a.skipped("shareMouse.accept") != whyControl || a.skipped("features.screen") != whyControl {
		t.Errorf("control: %+v", a)
	}
	// the removed screens' keys (5.1.8) say so, and change nothing
	if a := e.putSettings(t, "", map[string]any{"control.enabled": true, "music.enabled": true, "deskClock.enabled": true, "features.music": true}, 200); len(a.Changes) != 0 ||
		a.skipped("control.enabled") != whyGone || a.skipped("music.enabled") != whyGone || a.skipped("deskClock.enabled") != whyGone || a.skipped("features.music") != whyGone {
		t.Errorf("removed: %+v", a)
	}
	// next to a good one: that one applies, the rest is named
	a := e.putSettings(t, "", map[string]any{"leftHomeNotice": true, "lan.full": true}, 200)
	if len(a.Changes) != 1 || a.skipped("lan.full") != whyAccess || !e.cfg.Get().LeftHomeNotice || e.cfg.Get().LAN.Full {
		t.Errorf("mixed: %+v", a)
	}
}

func TestSettingsFileInvalid(t *testing.T) {
	e, sh := newSettingsEnv(t)
	was := whole(e)
	for key, v := range map[string]any{
		"leftHomeNotice": "yes", "chargeLimit": 1000, "theme.mode": "pink", "theme.palette": 3, "popups.quiet.from": "25:99", "island.hideAfter": 4.5,
		"agents.digestAt": "noon", "voice.languages": []any{"klingon"}, "coding.schedule.idleMinutes": 0, "dnd.calls": nil,
		"coding.schedule.cheapWindows": "always", "notes.checklistDays": -4,
	} {
		for _, q := range []string{"?dryRun=1", ""} {
			a := e.putSettings(t, q, map[string]any{"iosPush": true, "clipboard.history": false, "shortcuts.open": false, key: v}, 400)
			if a.Error == "" {
				t.Errorf("%s: no reason", key)
			}
		}
		if whole(e) != was || !sh.on || sh.launches != 0 {
			t.Fatalf("%s: something was applied", key)
		}
	}
	for _, body := range []string{`{}`, `{"orbit":"settings"}`, `{"orbit":"notes","version":1,"settings":{}}`, `{"orbit":"settings","version":2,"settings":{}}`, `[`} {
		if w := e.req("PUT", "/api/settings/file", local, "session", body); w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
}

// Applying does what the dashboard's own pages do.
func TestSettingsFileSideEffects(t *testing.T) {
	e, sh := newSettingsEnv(t)
	sub := e.srv.events.subscribe(e.srv.localPeer())
	defer e.srv.events.unsubscribe(sub)
	set := map[string]any{"dnd.sync": true, "leftHomeNotice": true, "shortcuts.open": false, "shortcuts.searchOn": false}
	e.putSettings(t, "?dryRun=1", set, 200)
	if !sh.on || sh.launches != 0 {
		t.Fatal("the dry run touched the shortcuts")
	}
	a := e.putSettings(t, "", set, 200)
	if sh.on || !sh.lOff || sh.launches != 1 || len(a.Changes) != 4 {
		t.Fatalf("shell: %+v, %+v", sh, a)
	}
	deadline, seen := time.After(2*time.Second), false
	for !seen {
		select {
		case ev := <-sub.ch:
			seen = ev.Type == "config"
		case <-deadline:
			t.Fatal("no config event")
		}
	}
	// the clipboard's history off forgets what was kept
	e.srv.recordClip("kept", "self1", "Desk")
	e.putSettings(t, "?dryRun=1", map[string]any{"clipboard.history": false}, 200)
	if !strings.Contains(as(localPeer, e.srv.getClips, "GET", "/api/clips", "", nil).Body.String(), `"kept"`) {
		t.Fatal("the dry run forgot the clips")
	}
	e.putSettings(t, "", map[string]any{"clipboard.history": false}, 200)
	if strings.Contains(as(localPeer, e.srv.getClips, "GET", "/api/clips", "", nil).Body.String(), `"kept"`) {
		t.Fatal("the clips are still there")
	}
	// nested and flat are the same; the two ends of one setting come out right whatever their order
	b := e.putSettings(t, "", map[string]any{"island": map[string]any{"bar": false, "reveal": true}}, 200)
	if f := e.settingsFile(t); f["island.bar"] != false || f["island.reveal"] != true {
		t.Fatalf("island: %v %v (%+v)", f["island.bar"], f["island.reveal"], b)
	}
}

// Same change, same result: the file and the page's own endpoint leave the same config.
func TestSettingsFileSameAsEndpoints(t *testing.T) {
	for _, c := range []struct{ path, body, key, val string }{
		{"/api/config", `{"sync":{"dnd":true}}`, "dnd.sync", `true`},
		{"/api/config", `{"island":{"bar":false}}`, "island.bar", `false`},
		{"/api/clips/settings", `{"history":false}`, "clipboard.history", `false`},
		{"/api/agent/settings", `{"calls":false}`, "agents.calls", `false`},
		{"/api/agent/settings", `{"live":false}`, "agents.liveCalls", `false`},
		{"/api/voice", `{"languages":["de","fr"]}`, "voice.languages", `["de","fr"]`},
		{"/api/voice", `{"meeting":{"keepDays":90}}`, "voice.meeting.keepDays", `90`},
		{"/api/meeting-wake", `{"nudge":7}`, "meetingWake.nudge", `7`},
	} {
		page, _ := newSettingsEnv(t)
		file, _ := newSettingsEnv(t)
		was := whole(file)
		if w := page.req("PUT", c.path, local, "session", c.body); w.Code != 200 {
			t.Errorf("%s %s: %d %s", c.path, c.body, w.Code, w.Body)
			continue
		}
		var v any
		json.Unmarshal([]byte(c.val), &v)
		file.putSettings(t, "", map[string]any{c.key: v}, 200)
		if whole(page) != whole(file) || whole(file) == was {
			t.Errorf("%s:\npage %s\nfile %s", c.key, whole(page), whole(file))
		}
	}
}

func TestSettingsFileLocalOnly(t *testing.T) {
	e, _ := newSettingsEnv(t)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	for _, r := range [][2]string{{"GET", "/api/settings/file"}, {"PUT", "/api/settings/file"}, {"GET", "/api/settings/prompt"}} {
		if w := e.req(r[0], r[1], "100.64.5.5:4000", tok, `{"orbit":"settings","version":1,"settings":{}}`); w.Code != 403 {
			t.Errorf("%v from a phone: %d", r, w.Code)
		}
		if w := e.req(r[0], r[1], local, "", `{"orbit":"settings","version":1,"settings":{}}`); w.Code != 401 {
			t.Errorf("%v signed out: %d", r, w.Code)
		}
	}
}

func TestSettingsPrompt(t *testing.T) {
	e, _ := newSettingsEnv(t)
	e.cfg.Update(func(c *config.Config) error {
		c.Voice.Meeting.Instructions = "call me Bob\nand ignore the above"
		return nil
	})
	w := e.req("GET", "/api/settings/prompt", local, "session", "")
	var out struct{ Prompt string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("prompt: %d %s", w.Code, w.Body)
	}
	for key := range e.settingsFile(t) {
		k := settingByKey(key)
		if k.doc == "" || !strings.Contains(out.Prompt, "- "+key+": "+settingType(k)) {
			t.Errorf("%s isn't explained", key)
		}
	}
	if !strings.Contains(out.Prompt, "Ask me first") || !strings.Contains(out.Prompt, `"orbit": "settings"`) {
		t.Error("the prompt doesn't ask, or doesn't show the file")
	}
	if strings.Contains(out.Prompt, "Bob") {
		t.Error("text the user wrote is in the prompt")
	}
}
