// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"strings"
	"testing"
	"time"

	"orbit/internal/model"
	"orbit/internal/registry"
)

// PROTOCOL 33: every phone notification lands in Notifications; only important ones also pop up.
func TestPopupsImportantOnly(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	n := 0
	note := func(pkg, cat, text string) int {
		n++
		before := len(e.desk.notes)
		id := "n" + strings.Repeat("x", n)
		e.asPhoneMsg(t, "android-1", id, model.MsgNotification, model.NotificationBody{Key: id, Pkg: pkg, App: pkg, Title: "t", Text: text, Category: cat})
		return len(e.desk.notes) - before
	}
	// default: important only
	if note("com.shop", "promo", "50% off") != 0 || note("com.news", "", "headline") != 0 {
		t.Fatal("unimportant notifications popped up")
	}
	if note("com.whatsapp", "msg", "hi") != 1 || note("com.clock", "alarm", "7:00") != 1 || note("com.bank", "", "Your code is 482913") != 1 {
		t.Fatal("important notifications stayed quiet")
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"popups":{"apps":["com.news"]}}`); w.Code != 200 {
		t.Fatalf("put %d %s", w.Code, w.Body)
	}
	if note("com.news", "", "headline") != 1 {
		t.Fatal("an always-pop-up app stayed quiet")
	}
	e.req("PUT", "/api/config", local, "session", `{"popups":{"mode":"none"}}`)
	if note("com.whatsapp", "msg", "hi") != 0 {
		t.Fatal("none still popped up")
	}
	e.req("PUT", "/api/config", local, "session", `{"popups":{"mode":"all"}}`)
	if note("com.shop", "promo", "sale") != 1 {
		t.Fatal("all stayed quiet")
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"popups":{"mode":"loud"}}`); w.Code != 400 {
		t.Fatalf("bad mode %d", w.Code)
	}
	// everything is still in Orbit's Notifications
	if w := e.req("GET", "/api/notifications", local, "session", ""); strings.Count(w.Body.String(), `"key"`) != n {
		t.Fatalf("feed %s", w.Body)
	}
}

// popups.quiet (Do Not Disturb, dnd.go): in the quiet hours and during a pause a phone notification or SMS stays in
// Notifications; a one-time code (toast and island card) and a call still show.
func TestPopupsQuiet(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	cards := liveCards(t)
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = func() time.Time { return now } })
	e.phone(t, "android-1")
	n := 0
	popped := func(typ string, body any) int {
		n++
		before := len(e.desk.notes)
		e.asPhoneMsg(t, "android-1", "q"+strings.Repeat("x", n), typ, body)
		return len(e.desk.notes) - before
	}
	note := func(cat, text string) int {
		return popped(model.MsgNotification, model.NotificationBody{Key: "k" + strings.Repeat("x", n), Pkg: "com.app", App: "App", Title: "t", Text: text, Category: cat})
	}
	sms := func(text string) int {
		return popped(model.MsgSMS, model.SMSBody{Address: "+15550100", ThreadID: "t1", Body: text, Inbound: true, Time: now.Add(time.Duration(n) * time.Second)})
	}
	if note("msg", "hi") != 1 || sms("hello") != 1 {
		t.Fatal("pops up outside the quiet hours")
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"popups":{"quiet":{"hours":true,"from":"09:00","to":"17:00"}}}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"quiet":{"hours":true,"from":"09:00","to":"17:00"}`) {
		t.Fatalf("put %d %s", w.Code, w.Body)
	}
	if note("msg", "hi") != 0 || note("alarm", "7:00") != 0 || note("missed_call", "Mum") != 0 || sms("hello again") != 0 {
		t.Fatal("popped up in the quiet hours")
	}
	if len(cards()) != 0 {
		t.Fatalf("cards in the quiet hours: %+v", cards())
	}
	if note("", "Your code is 482913") != 1 || len(cards()) != 1 || cards()[0].Kind != "otp" {
		t.Fatalf("a code must still show: cards %+v", cards())
	}
	if sms("123456 is your verification code") != 1 || note("call", "Mum is calling") != 1 {
		t.Fatal("an SMS code or a call stayed quiet")
	}
	// the mode still decides: "none" keeps even a code in Orbit
	e.req("PUT", "/api/config", local, "session", `{"popups":{"mode":"none"}}`)
	if note("", "Your code is 482913") != 0 {
		t.Fatal("none popped up")
	}
	e.req("PUT", "/api/config", local, "session", `{"popups":{"mode":"all"}}`)
	if note("promo", "sale") != 0 {
		t.Fatal("all popped up in the quiet hours")
	}
	// after the hours, then a pause, then Resume; the mode and apps stay as they are
	now = time.Date(2026, 11, 14, 17, 0, 0, 0, time.UTC)
	if note("promo", "sale") != 1 {
		t.Fatal("quiet after the hours ended")
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"popups":{"quiet":{"until":"2026-11-14T18:00:00Z"}}}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"mode":"all"`) || !strings.Contains(w.Body.String(), `"until":"2026-11-14T18:00:00Z"`) {
		t.Fatalf("pause %d %s", w.Code, w.Body)
	}
	if note("msg", "hi") != 0 {
		t.Fatal("popped up during a pause")
	}
	e.req("PUT", "/api/config", local, "session", `{"popups":{"quiet":{}}}`)
	if note("msg", "hi") != 1 {
		t.Fatal("quiet after Resume")
	}
	for _, bad := range []string{`{"hours":true,"from":"25:00"}`, `{"hours":true,"from":"09:00","to":"09:00"}`, `{"until":"2026-12-14T18:00:00Z"}`} {
		if w := e.req("PUT", "/api/config", local, "session", `{"popups":{"quiet":`+bad+`}}`); w.Code != 400 || !strings.Contains(w.Body.String(), "popups.quiet") {
			t.Fatalf("%s: %d %s", bad, w.Code, w.Body)
		}
	}
	// everything is still in Orbit's Notifications
	if w := e.req("GET", "/api/notifications", local, "session", ""); strings.Count(w.Body.String(), `"key"`) < 10 {
		t.Fatalf("feed %s", w.Body)
	}
}

// popups.inOrbitOnly: a phone's notifications stay in Orbit's Notifications (no toast, no island card) except the
// allowed apps, texts (SMS and the text apps' notifications), calls and one-time codes.
func TestPopupsInOrbitOnly(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	cards := liveCards(t)
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = func() time.Time { return now } })
	e.phone(t, "android-1")
	n := 0
	popped := func(typ string, body any) int {
		n++
		before := len(e.desk.notes)
		e.asPhoneMsg(t, "android-1", "o"+strings.Repeat("x", n), typ, body)
		return len(e.desk.notes) - before
	}
	note := func(pkg, cat, text string) int {
		return popped(model.MsgNotification, model.NotificationBody{Key: "k" + strings.Repeat("x", n), Pkg: pkg, App: pkg, Title: "t", Text: text, Category: cat})
	}
	sms := func(text string) int {
		return popped(model.MsgSMS, model.SMSBody{Address: "+15550100", ThreadID: "t1", Body: text, Inbound: true, Time: now.Add(time.Duration(n) * time.Second)})
	}
	// default: Pop up (the mode decides)
	if w := e.req("GET", "/api/config", local, "session", ""); strings.Contains(w.Body.String(), "inOrbitOnly") {
		t.Fatalf("on by default: %s", w.Body)
	}
	if note("com.whatsapp", "msg", "hi") != 1 || note("com.shop", "", "Sale today") != 0 {
		t.Fatalf("default: cards %+v", cards())
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"popups":{"inOrbitOnly":true,"mode":"all"}}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"inOrbitOnly":true`) {
		t.Fatalf("put %d %s", w.Code, w.Body)
	}
	if w := e.req("GET", "/api/config", local, "session", ""); !strings.Contains(w.Body.String(), `"inOrbitOnly":true`) {
		t.Fatalf("round trip %s", w.Body)
	}
	// hushed whatever the mode: no toast, no card
	if note("com.whatsapp", "msg", "hi") != 0 || note("com.shop", "promo", "sale") != 0 || note("com.clock", "alarm", "7:00") != 0 {
		t.Fatal("In Orbithread only popped up")
	}
	if len(cards()) != 0 {
		t.Fatalf("an island card in In Orbithread only: %+v", cards())
	}
	// always: texts, calls, codes
	if sms("hello") != 1 || note("com.google.android.apps.messaging", "msg", "Mum: hi") != 1 || note("com.dialer", "call", "Mum is calling") != 1 ||
		note("com.bank", "", "Your code is 482913") != 1 {
		t.Fatal("a text, a call or a code stayed quiet")
	}
	// an allowed app pops up
	if w := e.req("PUT", "/api/config", local, "session", `{"popups":{"apps":["com.whatsapp"]}}`); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"inOrbitOnly":true`) {
		t.Fatalf("apps put %d %s", w.Code, w.Body)
	}
	if note("com.whatsapp", "msg", "hi") != 1 || note("com.shop", "promo", "sale") != 0 {
		t.Fatal("the allowlist")
	}
	// back to Pop up: the mode applies again
	e.req("PUT", "/api/config", local, "session", `{"popups":{"inOrbitOnly":false}}`)
	if note("com.shop", "promo", "sale") != 1 {
		t.Fatal("Pop up didn't come back")
	}
	if w := e.req("PUT", "/api/config", local, "session", `{"popups":{"inOrbitOnly":"yes"}}`); w.Code != 400 {
		t.Fatalf("bad inOrbitOnly %d", w.Code)
	}
	// everything is still in Orbit's Notifications
	if w := e.req("GET", "/api/notifications", local, "session", ""); strings.Count(w.Body.String(), `"key"`) < 10 {
		t.Fatalf("feed %s", w.Body)
	}
}
