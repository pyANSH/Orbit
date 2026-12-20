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
	"orbit/internal/registry"
	"orbit/internal/voice"
)

// docs/PROTOCOL.md 25.3: Do Not Disturb on this PC and its exceptions (dnd.go).

func TestDNDPolicy(t *testing.T) {
	now := t0()
	p := policyOf(config.DNDExceptions{AllowApps: []string{"com.Slack"}})
	if p.calls != config.CallsAll || !p.repeat || !p.allowsCall("+1 555 0100", false, nil, now) {
		t.Fatalf("every call by default %+v", p)
	}
	p = policyOf(config.DNDExceptions{AllowApps: []string{"com.Slack"}, Calls: config.CallsStarred})
	if p.calls != config.CallsStarred || !p.repeat || !p.allowsApp("com.Slack") || p.allowsApp("com.whatsapp") || p.allowsApp("") {
		t.Fatalf("defaults %+v", p)
	}
	if !p.allowsCall("+1 555 0100", true, nil, now) || p.allowsCall("+1 555 0100", false, nil, now) {
		t.Fatal("starred")
	}
	before := []ringSeen{{digits: "15550100", at: now.Add(-2 * time.Minute)}}
	if !p.allowsCall("555-0100", false, before, now) {
		t.Fatal("a repeat caller within 3 min")
	}
	if p.allowsCall("555-0100", false, []ringSeen{{digits: "15550100", at: now.Add(-4 * time.Minute)}}, now) {
		t.Fatal("a repeat caller after 3 min")
	}
	if p.allowsCall("555-0199", false, before, now) || p.allowsCall("", false, before, now) {
		t.Fatal("another number")
	}
	p.repeat = false
	if p.allowsCall("555-0100", false, before, now) {
		t.Fatal("repeat callers off")
	}
	p.calls = config.CallsAll
	if !p.allowsCall("555-0199", false, nil, now) {
		t.Fatal("all calls")
	}
	p.calls, p.repeat = config.CallsNone, true
	if p.allowsCall("555-0199", true, nil, now) || !p.allowsCall("555-0100", false, before, now) {
		t.Fatal("no calls (repeat callers still get through)")
	}
}

// dndOn: the quiet hours, a pause, and Do Not Disturb sync (another device's, or this PC's own) turn it on; with sync
// off, neither device's Do Not Disturb counts.
func TestDNDOn(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 11, 14, h, m, 0, 0, time.UTC) }
	until := at(13, 0)
	hours := config.Quiet{Hours: true, From: "22:00", To: "07:00"}
	for _, c := range []struct {
		name   string
		cfg    config.Config
		now    time.Time
		synced bool
		want   bool
	}{
		{"nothing", config.Config{}, at(12, 0), false, false},
		{"quiet hours", config.Config{Popups: config.Popups{Quiet: hours}}, at(23, 0), false, true},
		{"after the quiet hours", config.Config{Popups: config.Popups{Quiet: hours}}, at(7, 0), false, false},
		{"a pause", config.Config{Popups: config.Popups{Quiet: config.Quiet{Until: &until}}}, at(12, 0), false, true},
		{"a pause that ended", config.Config{Popups: config.Popups{Quiet: config.Quiet{Until: &until}}}, at(13, 0), false, false},
		{"synced", config.Config{Sync: config.Sync{DND: true}}, at(12, 0), true, true},
		{"sync off", config.Config{}, at(12, 0), true, false},
	} {
		e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = func() time.Time { return c.now } })
		e.cfg.Update(func(cc *config.Config) error { cc.Popups, cc.Sync = c.cfg.Popups, c.cfg.Sync; return nil })
		if c.synced {
			e.srv.sync.follow = &dndFollow{device: "android-1"}
		}
		if got := e.srv.dndOn(); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}

	e, _ := newSyncEnv(t, false, true)
	if e.srv.dndOn() {
		t.Fatal("on with nothing quiet")
	}
	e.srv.sync.mu.Lock()
	e.srv.sync.dndKnown, e.srv.sync.dnd = true, true // this PC's own Do Not Disturb
	e.srv.sync.mu.Unlock()
	if !e.srv.dndOn() {
		t.Fatal("this PC's Do Not Disturb with sync on")
	}
	e.cfg.Update(func(c *config.Config) error { c.Sync.DND = false; return nil })
	if e.srv.dndOn() {
		t.Fatal("this PC's Do Not Disturb with sync off")
	}
	e.cfg.Update(func(c *config.Config) error { c.Sync.DND = true; return nil })
	e.srv.sync.mu.Lock()
	e.srv.sync.dnd, e.srv.sync.follow = false, &dndFollow{device: "android-1", name: "Pixel"}
	e.srv.sync.mu.Unlock()
	if !e.srv.dndOn() {
		t.Fatal("following another device's Do Not Disturb")
	}
}

// While Do Not Disturb is on only its exceptions get through: the allowed apps' notifications (texts as "sms"), a
// one-time code, the calls the policy lets through and repeat callers. Everything stays in Orbit's Notifications.
func TestDNDExceptions(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = func() time.Time { return now } })
	e.phone(t, "android-1")
	n := 0
	popped := func(typ string, body any) int {
		n++
		before := len(e.desk.titles())
		e.asPhoneMsg(t, "android-1", "d"+strings.Repeat("x", n), typ, body)
		return len(e.desk.titles()) - before
	}
	note := func(pkg, cat, text string) int {
		return popped(model.MsgNotification, model.NotificationBody{Key: "k" + strings.Repeat("x", n), Pkg: pkg, App: pkg, Title: "t", Text: text, Category: cat})
	}
	sms := func(text string) int {
		return popped(model.MsgSMS, model.SMSBody{Address: "+15550100", ThreadID: "t1", Body: text, Inbound: true, Time: now.Add(time.Duration(n) * time.Second)})
	}
	for _, bad := range []string{`{"dnd":{"calls":"nobody"}}`, `{"dnd":{"allowApps":["bad pkg"]}}`} {
		if w := e.req("PUT", "/api/config", local, "session", bad); w.Code != 400 || !strings.Contains(w.Body.String(), "dnd.") {
			t.Fatalf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"dnd":{"allowApps":["com.Slack","com.Slack"],"calls":"starred"}}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"dnd":{"allowApps":["com.Slack"],"calls":"starred"}`) {
		t.Fatalf("put dnd %d %s", w.Code, w.Body)
	}
	if note("com.whatsapp", "msg", "hi") != 1 || sms("hello") != 1 {
		t.Fatal("quiet while Do Not Disturb is off")
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"popups":{"quiet":{"until":"2026-11-14T13:00:00Z"}}}`); w.Code != 200 || !e.srv.dndOn() {
		t.Fatalf("pause %d %s", w.Code, w.Body)
	}
	if note("com.whatsapp", "msg", "hi") != 0 || sms("hello again") != 0 {
		t.Fatal("not an exception, popped up")
	}
	if note("com.Slack", "msg", "Deploy") != 1 || note("com.bank", "", "Your code is 482913") != 1 {
		t.Fatal("an exception or a code stayed quiet")
	}
	e.req("PUT", "/api/config", local, "session", `{"dnd":{"allowApps":["sms"]}}`)
	if sms("from the dentist") != 1 {
		t.Fatal("texts as an exception stayed quiet")
	}
	w := e.req("GET", "/api/dnd/apps", local, "session", "")
	if !strings.Contains(w.Body.String(), `"pkg":"com.whatsapp","app":"com.whatsapp"`) || !strings.Contains(w.Body.String(), `"pkg":"sms","app":"Text messages"`) {
		t.Fatalf("apps %s", w.Body)
	}
	if w := e.req("GET", "/api/dnd/apps", tsPeer, "", ""); w.Code < 400 {
		t.Fatalf("apps from another device: %d", w.Code)
	}

	// calls: an unknown caller is held off this PC; calling again within 3 min gets through; starred always
	ring := model.CallBody{CallID: "c1", State: model.CallRinging, Number: "+1 555 0100", Incoming: true}
	if !e.srv.dndHoldsCall("android-1", ring) || !e.srv.dndHidesCall("android-1") {
		t.Fatal("an unknown caller rang through")
	}
	e.srv.dndHoldsCall("android-1", model.CallBody{CallID: "c1", State: model.CallIdle})
	ring.CallID = "c2"
	if e.srv.dndHoldsCall("android-1", ring) || e.srv.dndHidesCall("android-1") {
		t.Fatal("a repeat caller was held")
	}
	e.srv.dndHoldsCall("android-1", model.CallBody{CallID: "c2", State: model.CallIdle})
	if e.srv.dndHoldsCall("android-1", model.CallBody{CallID: "c3", State: model.CallRinging, Number: "999", Incoming: true, Starred: true}) {
		t.Fatal("a starred caller was held")
	}

	// Resume: everything pops up again, and no call is held
	e.req("PUT", "/api/config", local, "session", `{"popups":{"quiet":{}}}`)
	if note("com.whatsapp", "msg", "back") != 1 {
		t.Fatal("quiet after Resume")
	}
	if e.srv.dndHoldsCall("android-1", model.CallBody{CallID: "c4", State: model.CallRinging, Number: "777", Incoming: true}) {
		t.Fatal("a call held outside Do Not Disturb")
	}
}

// The "focus" Home shortcut (also in configs from before 5.1) and the focus / Do Not Disturb voice commands pause
// Do Not Disturb for an hour, or end the pause.
func TestDNDShortcutAndVoice(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = func() time.Time { return now } })
	if !validShortcutID("focus") || shortcutFeature("focus") != "" {
		t.Fatal("focus shortcut")
	}
	if err := e.srv.RunHomeShortcut("focus"); err != nil || !e.srv.dndPaused() || !e.srv.dndOn() {
		t.Fatalf("shortcut on: %v", err)
	}
	if u := e.cfg.Get().Popups.Quiet.Until; u == nil || !u.Equal(now.Add(time.Hour)) {
		t.Fatalf("paused until %v", u)
	}
	if err := e.srv.RunHomeShortcut("focus"); err != nil || e.srv.dndPaused() {
		t.Fatalf("shortcut off: %v", err)
	}
	if msg, err := e.srv.voiceRun(voice.DNDOff); err != nil || msg != "Do Not Disturb is off" {
		t.Fatalf("voice off while off: %q %v", msg, err)
	}
	if msg, err := e.srv.voiceRun(voice.DNDOn); err != nil || msg != "Do Not Disturb for an hour" || !e.srv.dndPaused() {
		t.Fatalf("voice on: %q %v", msg, err)
	}
	if msg, err := e.srv.voiceRun(voice.DNDOff); err != nil || msg != "Do Not Disturb off" || e.srv.dndPaused() {
		t.Fatalf("voice off: %q %v", msg, err)
	}
	if c, ok := voice.Find(voice.DNDOn); !ok || c.Intent != "focus_on" || !slices.Contains(c.Phrases, "focus") {
		t.Fatalf("the voice command keeps its id and phrase: %+v", c)
	}
	// leave shortcuts are gone: not valid, and a stored one doesn't reach the island
	if validShortcutID("leave") || validShortcutID("leave:30") {
		t.Fatal("leave shortcuts are still valid")
	}
	got := islandShortcuts([]config.HomeShortcut{{ID: "leave"}, {ID: "focus"}, {ID: "leave:30"}}, func(string) bool { return true })
	if len(got) != 1 || got[0].ID != "focus" {
		t.Fatalf("island shortcuts %+v", got)
	}
}

// "timer" and "focus" messages from phones and PCs older than 5.1 are accepted and dropped: no error for the sender,
// not handled, not relayed into another phone's inbox.
func TestRetiredMsgs(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	e.phone(t, "android-2")
	for _, typ := range []string{"timer", "focus"} {
		raw, _ := json.Marshal(map[string]any{"on": true, "id": "t1", "minutes": 25, "state": "running"})
		m, _ := json.Marshal(model.Msg{ID: "old-" + typ, Type: typ, To: "*", Body: raw})
		if w := e.asPhone(t, "android-1", "POST", "/api/msg", string(m)); w.Code != 200 {
			t.Fatalf("%s: %d %s", typ, w.Code, w.Body)
		}
	}
	e.srv.bg.Wait()
	in := e.inbox(t, "android-2")
	if len(ofType(in, "timer")) != 0 || len(ofType(in, "focus")) != 0 {
		t.Fatalf("relayed: %+v", in)
	}
	if len(e.desk.titles()) != 0 {
		t.Fatalf("shown: %v", e.desk.titles())
	}
}
