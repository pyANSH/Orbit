// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode"

	"orbit/internal/config"
	"orbit/internal/model"
)

// What an AI agent reads of a notification's text: numbers, e-mail addresses and links taken out, the rest as it was.
func TestScrubText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// stays readable
		{"2 new messages", "2 new messages"},
		{"Meeting at 10:30 tomorrow, room 204", "Meeting at 10:30 tomorrow, room 204"},
		{"Train leaves at 10.30 from platform 3", "Train leaves at 10.30 from platform 3"},
		{"See you on 12 Dec 2026 🎉", "See you on 12 Dec 2026 🎉"},
		{"Due Dec 12, 2026", "Due Dec 12, 2026"},
		{"Ab dem 12. Dezember 2026 geöffnet", "Ab dem 12. Dezember 2026 geöffnet"},
		{"Rappel : RDV le 12/12/2026 à 14h30", "Rappel : RDV le 12/12/2026 à 14h30"},
		{"Release 2026-12-12 is out", "Release 2026-12-12 is out"},
		{"India won 3-2, next game 10-20 min late", "India won 3-2, next game 10-20 min late"},
		{"Orbithread v2.14.0 is ready", "Orbithread v2.14.0 is ready"},
		{"₹450 paid to Zomato", "₹450 paid to Zomato"},
		{"Lieferung heute zwischen 10:00-14:00 Uhr", "Lieferung heute zwischen 10:00-14:00 Uhr"},
		{"Priya: are we still on for lunch?", "Priya: are we still on for lunch?"},
		{"राहुल: कल 5 बजे मिलते हैं", "राहुल: कल 5 बजे मिलते हैं"},
		{"1, 2, 3, 4 and go", "1, 2, 3, 4 and go"},
		{"iPhone 15 and COVID-19", "iPhone 15 and COVID-19"},
		{"iPhone15 and COVID-19", "[number] and COVID-19"}, // 5 to 10 letters and digits in one word: maybe a code
		// phone numbers
		{"Call me on +91 98765 43210", "Call me on [number]"},
		{"Ravi (98450 12345) is 2 km away", "Ravi [number] is 2 km away"},
		{"Office: (022) 2345-6789.", "Office: [number]."},
		{"Missed call from +1 415-555-0123", "Missed call from [number]"},
		{"tél. 01 23 45 67 89", "tél. [number]"},
		{"Ruf an: 030/1234567", "Ruf an: [number]"},
		{"+44 (0)20 7946 0958 called", "[number] called"},
		// cards, accounts, amounts, orders, tracking
		{"Your card ending 4821 was charged ₹1,250.00", "Your card ending [number] was charged ₹[number]"},
		{"Avl bal: INR 1,23,456.78", "Avl bal: INR [number]"},
		{"A/c XX1234 debited", "A/c [number] debited"},
		{"Order #402-1234567-8901234 has shipped", "Order #[number] has shipped"},
		{"Track: 1Z999AA10123456784", "Track: [number]"},
		{"Ihr Paket 00340434161094015902 kommt heute", "Ihr Paket [number] kommt heute"},
		{"Sort code 12-34-56", "Sort code [number]"},
		{"Text STOP to 56161", "Text STOP to [number]"},
		{"Reserved for 2026 guests", "Reserved for [number] guests"},
		// e-mail addresses and links
		{"Write to priya.sharma@example.com today", "Write to [email] today"},
		{"Pay here: https://bank.example/pay?id=12345&t=abc", "Pay here: https://bank.example/…"},
		{"Log in at HTTPS://user:pw@Bank.Example:8443/login.", "Log in at https://bank.example/…."},
		{"Visit www.example.com.", "Visit www.example.com."},
		{"See amzn.in/d/3xY9k2Q for details", "See amzn.in/… for details"},
		{"http://192.168.1.10/", "http://192.168.1.10"},
		{"Docs (https://docs.example.org/a/b)", "Docs (https://docs.example.org/…)"},
	} {
		if got := scrubText(c.in); got != c.want {
			t.Errorf("%q\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestCleanNotif(t *testing.T) {
	at := time.Date(2026, 12, 12, 9, 30, 0, 0, time.FixedZone("IST", 19800))
	for _, c := range []struct {
		in   model.FeedItem
		want agentNotif
	}{
		{ // a one-time code: the app and the sender stay
			model.FeedItem{App: "Messages", Title: "HDFCBK", Text: "482913 is your OTP for txn of Rs 1,500.00 at Amazon. Do not share."},
			agentNotif{App: "Messages", Title: "HDFCBK", Text: otpHidden},
		},
		{
			model.FeedItem{App: "Google", Title: "Tu código de verificación", Text: "Tu código es 734 912"},
			agentNotif{App: "Google", Title: "Tu código de verificación", Text: otpHidden},
		},
		{
			model.FeedItem{App: "Messages", Title: "AX-PAYTM", Text: "आपका OTP 4829 है"},
			agentNotif{App: "Messages", Title: "AX-PAYTM", Text: otpHidden},
		},
		{ // a sender that is a phone number; a name stays
			model.FeedItem{App: "WhatsApp", Title: "+44 7700 900123", Text: "Hi, is this still available?"},
			agentNotif{App: "WhatsApp", Title: "[number]", Text: "Hi, is this still available?"},
		},
		{
			model.FeedItem{App: "WhatsApp", Title: "Mom", Text: "Call me when you land"},
			agentNotif{App: "WhatsApp", Title: "Mom", Text: "Call me when you land"},
		},
		{
			model.FeedItem{App: "Gmail", Title: "priya@example.com", Text: "Re: invoice 2026-0412 https://mail.example/x"},
			agentNotif{App: "Gmail", Title: "[email]", Text: "Re: invoice [number] https://mail.example/…"},
		},
	} {
		c.in.Time, c.in.FromName = at, "Pixel 8"
		c.in.ID, c.in.Key, c.in.Pkg, c.in.From = "abc", "0|com.x|1|null|10101", "com.x", "android-1"
		c.in.Actions = []model.NotifAction{{Index: 0, Title: "Reply", Reply: true}}
		c.want.Time, c.want.Device = at.UTC(), "Pixel 8"
		if got := cleanNotif(c.in); got != c.want {
			t.Errorf("%+v\n got %+v\nwant %+v", c.in, got, c.want)
		}
	}
	// long texts are cut; a missing device name is "phone"
	got := cleanNotif(model.FeedItem{Title: strings.Repeat("a", 300), Text: strings.Repeat("word ", 300)})
	if len([]rune(got.Title)) != agentNotifTitle+1 || len([]rune(got.Text)) != agentNotifText+1 || !strings.HasSuffix(got.Text, "…") || got.Device != "phone" {
		t.Errorf("cut: %d %d %q", len([]rune(got.Title)), len([]rune(got.Text)), got.Device)
	}
	// nothing but these five members leaves
	b, _ := json.Marshal(cleanNotif(model.FeedItem{ID: "id1", Key: "k", Pkg: "com.secret", App: "A", Actions: []model.NotifAction{{Title: "x"}}}))
	var m map[string]any
	json.Unmarshal(b, &m)
	if len(m) != 5 || m["app"] != "A" || strings.Contains(string(b), "com.secret") || strings.Contains(string(b), "id1") {
		t.Errorf("members: %s", b)
	}
}

// ---- the route ----------------------------------------------------------------------------------------------------

func notifsFeed(t *testing.T, e *env) {
	t.Helper()
	base := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	add := func(min int, from, pkg, app, title, text string) {
		e.srv.addFeed(model.Msg{From: from, FromName: "Pixel", Time: base.Add(time.Duration(min) * time.Minute)},
			model.NotificationBody{Key: from + title, Pkg: pkg, App: app, Title: title, Text: text})
	}
	add(0, "android-1", "com.whatsapp", "WhatsApp", "Priya", "Lunch at 1?")
	add(1, "android-1", "com.google.android.apps.messaging", "Messages", "VM-HDFCBK", "Your OTP is 482913")
	add(2, "x:orbit-mcp", "", "Claude Code", "Build done", "312 tests passed")
	add(3, "android-1", "com.whatsapp", "WhatsApp", "+91 98765 43210", "Call me back")
	add(4, "android-1", "in.swiggy.android", "Swiggy", "On the way", "Ravi is 2 km away")
}

func setNotifs(t *testing.T, e *env, f func(c *config.Config)) {
	t.Helper()
	if _, err := e.cfg.Update(func(c *config.Config) error { f(c); return nil }); err != nil {
		t.Fatal(err)
	}
}

type notifsAnswer struct {
	Notifications []agentNotif `json:"notifications"`
	Private       bool         `json:"private"`
	Error         string       `json:"error"`
	Setting       string       `json:"setting"`
}

func notifsGet(t *testing.T, e *env, tok, q string) (int, notifsAnswer) {
	t.Helper()
	w := e.xreq("GET", "/api/x/v1/notifications"+q, tok, "")
	var a notifsAnswer
	json.Unmarshal(w.Body.Bytes(), &a)
	return w.Code, a
}

func TestAgentNotifications(t *testing.T) {
	e := newEnv(t, nil)
	setNotifs(t, e, func(c *config.Config) { c.Modules.Notifications = true })
	notifsFeed(t, e)
	if st, _ := notifsGet(t, e, "", ""); st != 401 {
		t.Fatalf("no token: %d", st)
	}
	tok := connectAgent(t, e)
	// off by default: a reason the MCP can explain
	if st, a := notifsGet(t, e, tok, ""); st != 403 || a.Setting != "agents.readNotifications" || len(a.Notifications) != 0 {
		t.Fatalf("off by default: %d %+v", st, a)
	}
	// the dashboard turns it on
	if w := e.req("PUT", "/api/agent/settings", local, testKey, `{"readNotifications":true}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"readNotifications":true`) {
		t.Fatalf("turn on: %d %s", w.Code, w.Body)
	}
	if !e.cfg.Get().Agents.ReadNotifications {
		t.Fatal("not stored")
	}
	st, a := notifsGet(t, e, tok, "")
	if st != 200 || a.Private || len(a.Notifications) != 4 {
		t.Fatalf("on: %d %+v", st, a)
	}
	n := a.Notifications // newest first, the agent's own left out, cleaned
	if n[0].App != "Swiggy" || n[1].Title != "[number]" || n[1].Text != "Call me back" || n[2].Text != otpHidden || n[3].Title != "Priya" ||
		n[0].Device != "Pixel" || !n[0].Time.Equal(time.Date(2026, 12, 12, 9, 4, 0, 0, time.UTC)) {
		t.Fatalf("items %+v", n)
	}
	w := e.xreq("GET", "/api/x/v1/notifications", tok, "")
	for _, leak := range []string{"482913", "98765", "com.whatsapp", "x:orbit-mcp", "Build done", `"key"`, `"id"`, "android-1"} {
		if strings.Contains(w.Body.String(), leak) {
			t.Errorf("%q in %s", leak, w.Body)
		}
	}
	// limit, since, app
	if _, a := notifsGet(t, e, tok, "?limit=2"); len(a.Notifications) != 2 || a.Notifications[0].App != "Swiggy" {
		t.Errorf("limit: %+v", a)
	}
	if _, a := notifsGet(t, e, tok, "?since="+url.QueryEscape("2026-12-12T09:01:00Z")); len(a.Notifications) != 2 {
		t.Errorf("since: %+v", a)
	}
	if _, a := notifsGet(t, e, tok, "?since="+url.QueryEscape("2026-12-12T14:33:00+05:30")); len(a.Notifications) != 1 || a.Notifications[0].App != "Swiggy" {
		t.Errorf("since with an offset: %+v", a)
	}
	if _, a := notifsGet(t, e, tok, "?app=whatsapp"); len(a.Notifications) != 2 || a.Notifications[0].App != "WhatsApp" {
		t.Errorf("app by name: %+v", a)
	}
	if _, a := notifsGet(t, e, tok, "?app=COM.GOOGLE.ANDROID.APPS.MESSAGING"); len(a.Notifications) != 1 || a.Notifications[0].App != "Messages" {
		t.Errorf("app by package: %+v", a)
	}
	if _, a := notifsGet(t, e, tok, "?app=claude"); len(a.Notifications) != 0 {
		t.Errorf("an agent's own: %+v", a)
	}
	for _, q := range []string{"?limit=0", "?limit=51", "?limit=x", "?since=yesterday", "?app=" + strings.Repeat("a", 101)} {
		if st, _ := notifsGet(t, e, tok, q); st != 400 {
			t.Errorf("%s: %d", q, st)
		}
	}
	// never from a web page
	if w := e.xreq("GET", "/api/x/v1/notifications", tok, "", "Origin", "https://evil.example"); w.Code != 403 {
		t.Errorf("from a web page: %d", w.Code)
	}
	// privacy mode: nothing, and says why
	setNotifs(t, e, func(c *config.Config) { c.Privacy.On = true })
	if st, a := notifsGet(t, e, tok, ""); st != 200 || !a.Private || a.Notifications == nil || len(a.Notifications) != 0 {
		t.Errorf("privacy mode: %d %+v", st, a)
	}
	if w := e.xreq("GET", "/api/x/v1/notifications", tok, ""); !strings.Contains(w.Body.String(), `"notifications":[]`) {
		t.Errorf("privacy mode body: %s", w.Body)
	}
	setNotifs(t, e, func(c *config.Config) { c.Privacy.On = false })
	// Phone notifications off: the module's refusal
	setNotifs(t, e, func(c *config.Config) { c.Modules.Notifications = false })
	if st, a := notifsGet(t, e, tok, ""); st != 403 || a.Error != "module off" {
		t.Errorf("notifications off: %d %+v", st, a)
	}
	setNotifs(t, e, func(c *config.Config) { c.Modules.Notifications = true })
	// AI agents off
	setNotifs(t, e, func(c *config.Config) { c.FeaturesOff = append(c.FeaturesOff, "agents") })
	if st, a := notifsGet(t, e, tok, ""); st != 403 || a.Error != "module off" {
		t.Errorf("agents off: %d %+v", st, a)
	}
}

// Too many reads in a minute are refused, like the other agent calls.
func TestAgentNotificationsRate(t *testing.T) {
	e := newEnv(t, nil)
	setNotifs(t, e, func(c *config.Config) { c.Modules.Notifications = true; c.Agents.ReadNotifications = true })
	tok := connectAgent(t, e)
	for i := range linkRateNotifs {
		if st, _ := notifsGet(t, e, tok, ""); st != 200 {
			t.Fatalf("read %d: %d", i, st)
		}
	}
	if w := e.xreq("GET", "/api/x/v1/notifications", tok, ""); w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("over the limit: %d", w.Code)
	}
}

// An agent machine (PROTOCOL 46) never reads the phone's notifications, even with the setting on.
func TestAgentNotificationsNotForAgentMachines(t *testing.T) {
	e, _ := raEnv(t)
	setNotifs(t, e, func(c *config.Config) { c.Modules.Notifications = true; c.Agents.ReadNotifications = true })
	notifsFeed(t, e)
	tok, _ := raPaired(t, e, true, true)
	w := e.req("GET", "/api/x/v1/notifications", raRemote, tok, "")
	if w.Code != 403 || strings.Contains(w.Body.String(), "Priya") {
		t.Fatalf("agent machine: %d %s", w.Code, w.Body)
	}
}

// The setting is off by default and shows in the agents' settings.
func TestAgentNotificationsSetting(t *testing.T) {
	e := newEnv(t, nil)
	if e.cfg.Get().Agents.ReadNotifications {
		t.Fatal("on by default")
	}
	if w := e.req("GET", "/api/agent/settings", local, testKey, ""); !strings.Contains(w.Body.String(), `"readNotifications":false`) {
		t.Fatalf("settings: %s", w.Body)
	}
	b, _ := json.Marshal(config.AgentPrefs{ReadNotifications: true})
	if !strings.Contains(string(b), `"readNotifications":true`) {
		t.Fatalf("config: %s", b)
	}
}

// The 5.1.0 audit's inputs (ai-agents finding 3): codes in other scripts, letter-and-digit codes, codes split across
// title and text or by unusual separators, links without a scheme, otpauth: links, unusual e-mail addresses and
// spelled-out numbers. None of the secrets may reach an agent.
func TestCleanNotifAudit(t *testing.T) {
	for _, c := range []struct{ title, text, wantTitle, wantText string }{
		{"Bank", "رمز التحقق: ٤٨٢٩١٧", "Bank", otpHidden},
		{"SBI", "आपका OTP ४८२९१७ है", "SBI", otpHidden},
		{"Alert", "आपका सत्यापन कोड 48 29 17 है", "Alert", otpHidden},
		{"Steam", "Your Steam Guard code is F4JK9", "Steam", otpHidden},
		{"X", "Your X confirmation code is 6vt4bxa2", "X", otpHidden},
		{"Code: 482", "917", "Code: [number]", otpHidden},
		{"Your code is 482913", "Don't share it", "Your code is [number]", otpHidden},
		{"Alert", "Your code is 482 · 917", "Alert", otpHidden},
		{"Alert", "Your code is 482. 917", "Alert", otpHidden},
		{"Alert", "PIN 12-34", "Alert", otpHidden},
		{"Gmail", "Reset: example.com?token=AbCdEfGhIjKlMn", "Gmail", "Reset: example.com/…"},
		{"Gmail", "Mail jöhn@exämple.de or bob@localhost", "Gmail", "Mail [email] or [email]"},
		{"Card", "Card ending 4111-11 used, ref 11-11-11", "Card", "Card ending [number] used, ref [number]"},
		{"Pay", "Paid $999 to Bob, 1 2 3 4 5", "Pay", "Paid $999 to Bob, [number]"},
		{"Auth", "otpauth://totp/X?secret=JBSWYDPEHPKPXPQZ", "Auth", "[link]"},
		{"Auth", "Scan otpauth:totp/X?secret=JBSWYDPEHPKPXPQZ now", "Auth", "Scan [link] now"},
		{"Alert", "Code １２３４５６", "Alert", otpHidden},
		{"Alert", "Code 12_34_56", "Alert", otpHidden},
		{"Alert", "ＯＴＰ: ４８２９", "Alert", otpHidden},
		{"Bank", "تم خصم ٤٥٠٠٠ من حسابك", "Bank", "تم خصم [number] من حسابك"},
		// the 5.1.1 review's inputs: a keyword anywhere hides the whole text, whatever the code looks like or where it is
		{"Steam", "Your Steam Guard code is RKQVP", "Steam", otpHidden},
		{"Shop", "Your verification request was received. Please use this when asked: F4JK9", "Shop", otpHidden},
		{"X", "Use 6vt4bxa2 to log in", "X", otpHidden},
		{"Bank", "Ваш код: K4Z9QX", "Bank", otpHidden},
		{"LINE", "認証コード K4Z9QX", "LINE", otpHidden},
		{"WeChat", "您的验证码是 K4Z9QX", "WeChat", otpHidden},
		{"Kakao", "인증번호 K4Z9QX", "Kakao", otpHidden},
		{"App", "Sign in with K4Z9QX", "App", otpHidden},
		{"Steam Guard code: RKQVP", "Use it now", "Steam Guard code: [number]", otpHidden},
		{"GitHub", "Code review requested on PR 12", "GitHub", otpHidden}, // "code": hidden too, to be safe
		{"Calendar", "Your code session is on the 10th at 5pm", "Calendar", otpHidden},
		// a word of 5 to 10 letters and digits mixed is hidden even with no keyword
		{"X", "Use 6vt4bxa2 to continue", "X", "Use [number] to continue"},
		{"Priya", "My plate is K4Z9QX", "Priya", "My plate is [number]"},
		// still readable: no keyword and nothing like a code
		{"Priya", "Lunch at 1?", "Priya", "Lunch at 1?"},
		{"Priya", "See you at 14h30, 10th floor", "Priya", "See you at 14h30, 10th floor"},
		{"News", "Release 2026-12-12 and 12-12-2026, see 12/12/26", "News", "Release 2026-12-12 and 12-12-2026, see 12/12/26"},
	} {
		got := cleanNotif(model.FeedItem{App: "Messages", Title: c.title, Text: c.text})
		if got.Title != c.wantTitle || got.Text != c.wantText {
			t.Errorf("%q | %q\n got %q | %q\nwant %q | %q", c.title, c.text, got.Title, got.Text, c.wantTitle, c.wantText)
		}
	}
}

// Digits of every script fold to ASCII: each range of Unicode's decimal digits is whole tens, zero first.
func TestFoldText(t *testing.T) {
	if got := foldText("٤٨٢ ४८२ ４８２ ০১২ 𝟜𝟠𝟚 ＡＢ abc"); got != "482 482 482 012 482 AB abc" {
		t.Errorf("foldText: %q", got)
	}
	n := 0
	for _, g := range unicode.Nd.R16 {
		if g.Stride != 1 || (g.Hi-g.Lo+1)%10 != 0 {
			t.Errorf("range %U-%U stride %d", g.Lo, g.Hi, g.Stride)
		}
		n++
	}
	for _, g := range unicode.Nd.R32 {
		if g.Stride != 1 || (g.Hi-g.Lo+1)%10 != 0 {
			t.Errorf("range %U-%U stride %d", g.Lo, g.Hi, g.Stride)
		}
		n++
	}
	if n < 10 {
		t.Errorf("only %d ranges", n)
	}
}

// Authenticators, password managers and banking apps are left out whole.
func TestAgentNotifsSecretApps(t *testing.T) {
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	feed := []model.FeedItem{
		{Pkg: "com.google.android.apps.authenticator2", App: "Authenticator", Text: "Sign in?", Time: at},
		{Pkg: "com.x8bit.bitwarden", App: "Bitwarden", Text: "Login request", Time: at},
		{Pkg: "com.csam.icici.bank.imobile", App: "iMobile", Text: "Balance updated", Time: at},
		{Pkg: "com.phonepe.app", App: "PhonePe", Text: "Paid Bob", Time: at},
		{Pkg: "com.example.wallet", App: "My Bank", Text: "Hi", Time: at},
		{Pkg: "com.whatsapp", App: "WhatsApp", Title: "Priya", Text: "Lunch?", Time: at},
	}
	got := agentNotifs(feed, time.Time{}, "", 50)
	if len(got) != 1 || got[0].App != "WhatsApp" {
		t.Fatalf("got %+v", got)
	}
}
