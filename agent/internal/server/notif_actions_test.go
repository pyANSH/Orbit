// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"orbit/internal/model"
	"orbit/internal/platform"
)

// PROTOCOL 47: a phone's notification buttons in the feed, pressed from the dashboard and from a toast's reply box.
func TestNotificationActions(t *testing.T) {
	e := newEnv(t, nil)
	e.phone(t, "android-1")
	e.rename("android-1", "Pixel")
	self := e.srv.cfg.ID()
	acts := []model.NotifAction{
		{Index: 0, Title: "Reply", Reply: true, Hint: "reply"},
		{Index: 1, Title: "Mark as read‮", Hint: "mark_read"},
		{Index: 1, Title: "Twice"},               // an index once
		{Index: 2, Title: "  ", Hint: "reply"},   // no label
		{Index: 3, Title: "Odd", Hint: "launch"}, // unknown hint dropped
		{Index: 99, Title: "Junk"},
	}
	e.msg(t, model.Msg{ID: "n1", Type: model.MsgNotification, From: "android-1", To: "*",
		Body: body(model.NotificationBody{Key: "k1", Pkg: "org.chat", App: "Chat", Title: "Ann", Text: "dinner?", Category: "msg", Actions: acts})}, nil)
	var feed struct{ Items []model.FeedItem }
	json.Unmarshal(e.req("GET", "/api/notifications", tsPeer, testKey, "").Body.Bytes(), &feed)
	if len(feed.Items) != 1 {
		t.Fatalf("feed %+v", feed)
	}
	it := feed.Items[0]
	want := []model.NotifAction{{Index: 0, Title: "Reply", Reply: true, Hint: "reply"}, {Index: 1, Title: "Mark as read", Hint: "mark_read"},
		{Index: 3, Title: "Odd"}}
	if g, _ := json.Marshal(it.Actions); string(g) != string(must(json.Marshal(want))) {
		t.Fatalf("actions %s", g)
	}
	// the toast gets a reply box naming the item and the button only
	n := e.desk.notes[len(e.desk.notes)-1]
	if n.Reply == nil || n.Reply.Args != "orbit:notif:reply:"+it.ID+":0" || strings.Contains(n.Reply.Args, "dinner") {
		t.Fatalf("toast reply %+v", n.Reply)
	}

	path := "/api/notifications/" + it.ID + "/action"
	// local only; bad requests never reach the phone
	if w := e.req("POST", path, tsPeer, testKey, `{"index":0,"text":"hi"}`); w.Code != 403 {
		t.Fatalf("from the tailnet: %d", w.Code)
	}
	for _, c := range []struct {
		body string
		code int
	}{{`{"text":"hi"}`, 400}, {`{"index":0,"text":"  "}`, 400}, {`{"index":5}`, 404},
		{`{"index":0,"text":"` + strings.Repeat("x", maxReplyText+1) + `"}`, 400}} {
		if w := e.req("POST", path, local, testKey, c.body); w.Code != c.code {
			t.Fatalf("%.40s: %d %s", c.body, w.Code, w.Body)
		}
	}
	if w := e.req("POST", "/api/notifications/nope/action", local, testKey, `{"index":0}`); w.Code != 404 {
		t.Fatalf("unknown item: %d", w.Code)
	}
	e.srv.bg.Wait()
	if got := e.inbox(t, "android-1"); len(got) != 0 {
		t.Fatalf("sent anyway: %+v", got)
	}

	// press: the phone gets the request with origin local; its answer ends the wait
	press := func(body string) (chan *httptest.ResponseRecorder, model.Msg) {
		t.Helper()
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- e.req("POST", path, local, testKey, body) }()
		for range 200 {
			e.srv.bg.Wait()
			if got := e.inbox(t, "android-1"); len(got) == 1 {
				return done, got[0]
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("no request reached the phone")
		return nil, model.Msg{}
	}
	answer := func(req model.Msg, ok bool, msg string) {
		var b model.NotificationActionBody
		json.Unmarshal(req.Body, &b)
		e.msg(t, model.Msg{ID: "r" + b.RequestID, Type: model.MsgNotificationActionResult, From: "android-1", To: self,
			Body: body(model.NotificationActionResultBody{RequestID: b.RequestID, Key: b.Key, OK: ok, Error: msg})}, nil)
	}
	done, req := press(`{"index":0,"text":"  on my way "}`)
	var b model.NotificationActionBody
	json.Unmarshal(req.Body, &b)
	if req.Type != model.MsgNotificationAction || req.Origin != model.OriginLocal || req.To != "android-1" ||
		b.Key != "k1" || b.Index != 0 || b.Title != "Reply" || b.Text != "on my way" || b.RequestID == "" {
		t.Fatalf("request %+v %+v", req, b)
	}
	answer(req, true, "")
	if w := <-done; w.Code != 200 {
		t.Fatalf("pressed: %d %s", w.Code, w.Body)
	}

	// a button without a text box carries no text; the phone's refusal comes back as the error
	done, req = press(`{"index":1,"text":"ignored"}`)
	b = model.NotificationActionBody{}
	json.Unmarshal(req.Body, &b)
	if b.Text != "" || b.Index != 1 {
		t.Fatalf("mark read %+v", b)
	}
	answer(req, false, "Replies from PCs are off on this phone‮")
	if w := <-done; w.Code != 409 || !strings.Contains(w.Body.String(), "Replies from PCs are off on this phone\"") {
		t.Fatalf("refused: %d %s", w.Code, w.Body)
	}

	// no answer in time: 202 pending; a late failure shows as a toast
	notifActionWait = 50 * time.Millisecond
	t.Cleanup(func() { notifActionWait = 15 * time.Second })
	done, req = press(`{"index":0,"text":"late"}`)
	if w := <-done; w.Code != 202 || !strings.Contains(w.Body.String(), `"pending":true`) {
		t.Fatalf("pending: %d %s", w.Code, w.Body)
	}
	// the same reply again while the phone hasn't answered: pending, not sent twice (also from a toast)
	if w := e.req("POST", path, local, testKey, `{"index":0,"text":"late"}`); w.Code != 202 {
		t.Fatalf("retry: %d %s", w.Code, w.Body)
	}
	e.srv.ToastReply("orbit:notif:reply:"+it.ID+":0", "late")
	e.srv.bg.Wait()
	if got := e.inbox(t, "android-1"); len(got) != 0 {
		t.Fatalf("sent twice: %+v", got)
	}
	toasts := len(e.desk.notes)
	answer(req, false, "That notification is gone")
	if len(e.desk.notes) != toasts+1 || e.desk.notes[toasts].Title != "Not sent" || e.desk.notes[toasts].Device != "Pixel" {
		t.Fatalf("late failure: %v", e.desk.titles())
	}

	// answered: the same reply may go again
	notifActionWait = 15 * time.Second // this one is answered: 50 ms is too short on a busy machine
	done, req = press(`{"index":0,"text":"late"}`)
	answer(req, true, "")
	if w := <-done; w.Code != 200 {
		t.Fatalf("after the answer: %d %s", w.Code, w.Body)
	}
	toasts = len(e.desk.notes) - 1 // the checks below count from the late failure's toast

	// a result from someone else than a paired phone, or for another PC, is ignored
	e.msg(t, model.Msg{ID: "r-x", Type: model.MsgNotificationActionResult, From: "android-1", To: "pc-other",
		Body: body(model.NotificationActionResultBody{RequestID: "abc", OK: false})}, nil)
	if len(e.desk.notes) != toasts+1 {
		t.Fatalf("someone else's result: %v", e.desk.titles())
	}

	// toast reply: the typed text, origin local; junk arguments and an empty box send nothing
	e.srv.ToastReply("orbit:notif:reply:"+it.ID+":0", " see you ")
	e.srv.ToastReply("orbit:notif:reply:"+it.ID+":1", "not a reply button")
	e.srv.ToastReply("orbit:notif:reply:"+it.ID+":x", "hi")
	e.srv.ToastReply("orbit:notif:reply:nope:0", "hi")
	e.srv.ToastReply("orbit:notif:reply:"+it.ID+":0", "   ")
	e.srv.bg.Wait()
	got := e.inbox(t, "android-1")
	if len(got) != 1 || got[0].Origin != model.OriginLocal || !strings.Contains(string(got[0].Body), `"text":"see you"`) {
		t.Fatalf("toast reply: %+v", got)
	}
	if last := e.desk.notes[len(e.desk.notes)-1]; last.Title != "Not sent" || last.Text != "Type a reply first" {
		t.Fatalf("empty toast reply: %+v", last)
	}
}

// Buttons stay within bounds and never appear for an AI agent's notification; feedNote offers a reply box only
// for an item with a text-taking button.
func TestFeedActionsBounds(t *testing.T) {
	var many []model.NotifAction
	for i := range 10 {
		many = append(many, model.NotifAction{Index: i, Title: "B"})
	}
	if got := feedActions("android-1", many); len(got) != maxNotifActions {
		t.Fatalf("cap: %d", len(got))
	}
	if got := feedActions("x:orbit-mcp", many); got != nil {
		t.Fatalf("AI agent: %+v", got)
	}
	if got := feedActions("android-1", []model.NotifAction{{Index: 0, Title: strings.Repeat("é", 100)}}); len([]rune(got[0].Title)) > maxActionTitle {
		t.Fatalf("long title %q", got[0].Title)
	}
	it := model.FeedItem{ID: "f1", App: "Chat", Actions: []model.NotifAction{{Index: 0, Title: "Like"}, {Index: 2, Title: "Answer", Reply: true},
		{Index: 3, Title: "Reply", Reply: true, Hint: "reply"}}}
	if n := feedNote("Pixel", it); n.Reply == nil || n.Reply.Args != platform.ToastPrefix+"notif:reply:f1:3" {
		t.Fatalf("reply box %+v", n.Reply)
	}
	it.Actions = it.Actions[:1]
	if n := feedNote("Pixel", it); n.Reply != nil {
		t.Fatalf("no reply button, still a box: %+v", n.Reply)
	}
}
