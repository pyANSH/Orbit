// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/audio"
	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

func (e *env) telPhone(t *testing.T, id, btName string) {
	t.Helper()
	b, _ := json.Marshal(model.Report{ID: id, Name: "Phone " + id, Kind: "phone", BtName: btName, Telephony: true})
	if w := e.asPhone(t, id, "POST", "/api/report", string(b)); w.Code != 200 {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}
}

var callSeq int

func (e *env) callMsg(t *testing.T, state string, at time.Time) {
	t.Helper()
	callSeq++
	e.msg(t, model.Msg{ID: fmt.Sprintf("c%d", callSeq), Type: model.MsgCall, From: "android-1", To: "*", Time: at,
		Body: body(model.CallBody{CallID: "cid1", State: state, Number: "+15550100", Name: "Ann", Incoming: true, Time: at})}, nil)
}

func (e *env) calls(t *testing.T) []model.CallInfo {
	t.Helper()
	w := e.req("GET", "/api/calls", local, testKey, "")
	var r struct{ Calls []model.CallInfo }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &r) != nil || r.Calls == nil {
		t.Fatalf("calls: %d %s", w.Code, w.Body)
	}
	return r.Calls
}

func callActions(t *testing.T, ms []model.Msg) []string {
	var out []string
	for _, m := range ms {
		if m.Type != model.MsgCallAction {
			continue
		}
		var b model.CallActionBody
		json.Unmarshal(m.Body, &b)
		out = append(out, strings.Join(strings.Fields(b.Action+" "+b.CallID+" "+b.Number), " "))
	}
	return out
}

func eq(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func TestCallDeviceActions(t *testing.T) {
	e := newEnv(t, nil)
	e.telPhone(t, "android-1", " pixel bt")
	e.phone(t, "android-2")
	d, _ := e.reg.Device("android-1")
	if !strings.Contains(strings.Join(d.Actions, ","), "call,sms") {
		t.Errorf("phone with telephony: %+v", d)
	}
	d2, _ := e.reg.Device("android-2")
	if strings.Contains(strings.Join(d2.Actions, ","), "call") {
		t.Errorf("phone without telephony: %+v", d2)
	}
}

// waitFor polls cond for up to 2 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// v3 is phone id's v3 call (State "" = no call).
func (e *env) v3(t *testing.T, id string) Call {
	t.Helper()
	for _, c := range e.srv.v3Calls() {
		if c.PhoneID == id {
			return c
		}
	}
	return Call{}
}

// takeEvents drains sub and returns the events of the given types.
func takeEvents(sub *eventSub, types ...string) []Event {
	var out []Event
	for {
		select {
		case ev := <-sub.ch:
			if slices.Contains(types, ev.Type) {
				out = append(out, ev)
			}
		default:
			return out
		}
	}
}

// callStates is the state of each "call" event.
func callStates(evs []Event) []string {
	var out []string
	for _, ev := range evs {
		if c, ok := ev.Data.(Call); ok && ev.Type == "call" {
			out = append(out, c.State)
		}
	}
	return out
}

func TestCallStateTransitions(t *testing.T) {
	e := newEnv(t, func(o *Options, _ *registry.Options) { o.Now = func() time.Time { return t0().Add(time.Minute) } }) // calls go stale after 3 min
	e.telPhone(t, "android-1", "Pixel BT")
	at := t0()
	e.callMsg(t, model.CallRinging, at)
	c := e.calls(t)
	if len(c) != 1 || c[0].State != "ringing" || c[0].Name != "Ann" || c[0].PhoneName != "Phone android-1" {
		t.Fatalf("ringing: %+v", c)
	}
	e.desk.mu.Lock()
	n := e.desk.notes[len(e.desk.notes)-1]
	e.desk.mu.Unlock()
	if n.Title != "Ann" || len(n.Buttons) != 2 || n.Buttons[0].Args != "orbit:call:answer_phone:android-1" ||
		n.Buttons[1].Args != "orbit:call:decline:android-1" {
		t.Errorf("call toast: %+v", n)
	}
	e.callMsg(t, model.CallOffhook, at.Add(2*time.Second))
	e.callMsg(t, model.CallRinging, at.Add(time.Second)) // handled late: older than offhook, ignored
	if c = e.calls(t); len(c) != 1 || c[0].State != "offhook" || !c[0].Since.Equal(at.Add(2*time.Second)) {
		t.Fatalf("offhook: %+v", c)
	}
	if strings.Contains(e.req("GET", "/api/calls", local, testKey, "").Body.String(), `"audio"`) {
		t.Error("calls still carry an audio route")
	}
	e.callMsg(t, model.CallIdle, at.Add(3*time.Second))
	if c = e.calls(t); len(c) != 0 {
		t.Errorf("after idle: %+v", c)
	}
	for _, path := range []string{"/api/calls/mute", "/api/calls/android-1/audio", "/api/calls/android-1/move"} {
		if w := e.req("POST", path, local, testKey, `{"audio":"pc","mute":true}`); w.Code != 404 && w.Code != 405 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

// TestAnswerDeclineHangup: every action is a call_action to the phone, which keeps the audio.
func TestAnswerDeclineHangup(t *testing.T) {
	e := newEnv(t, nil)
	e.telPhone(t, "android-1", "pixel bt")
	if w := e.req("POST", "/api/calls/android-1/answer", local, testKey, ""); w.Code != 409 {
		t.Errorf("answer without a call: %d", w.Code)
	}
	e.callMsg(t, model.CallRinging, t0())
	w := e.req("POST", "/api/calls/android-1/answer", local, testKey, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Answering on Phone android-1") {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
	eq(t, "sent", callActions(t, e.inbox(t, "android-1")), []string{"answer cid1"})
	if c := e.v3(t, "android-1"); c.State != stateAnswering {
		t.Errorf("answering: %+v", c)
	}
	e.callMsg(t, model.CallOffhook, t0().Add(time.Second))
	if c := e.v3(t, "android-1"); c.State != stateActive {
		t.Errorf("active: %+v", c)
	}
	e.req("POST", "/api/calls/android-1/hangup", local, testKey, "")
	eq(t, "hangup", callActions(t, e.inbox(t, "android-1")), []string{"hangup cid1"})
	e.callMsg(t, model.CallIdle, t0().Add(2*time.Second))

	e.callMsg(t, model.CallRinging, t0().Add(3*time.Second))
	e.req("POST", "/api/calls/android-1/decline", local, testKey, "")
	eq(t, "decline", callActions(t, e.inbox(t, "android-1")), []string{"decline cid1"})
	if w := e.req("POST", "/api/calls/android-1/boom", local, testKey, `{}`); w.Code != 404 {
		t.Errorf("bad action: %d", w.Code)
	}
}

func TestDialAndToastAndQuit(t *testing.T) {
	e := newEnv(t, nil)
	e.telPhone(t, "android-1", "Pixel 8")
	if w := e.req("POST", "/api/calls/android-1/dial", local, testKey, `{"number":"bad!"}`); w.Code != 400 {
		t.Errorf("bad number: %d", w.Code)
	}
	if w := e.req("POST", "/api/calls/android-1/dial", local, testKey, `{"number":"+1 555 0100"}`); w.Code != 200 {
		t.Fatalf("dial: %d %s", w.Code, w.Body)
	}
	eq(t, "sent", callActions(t, e.inbox(t, "android-1")), []string{"dial +1 555 0100"})
	if w := e.req("POST", "/api/calls/android-1/dial", local, testKey, `{"number":"123"}`); w.Code != 409 {
		t.Errorf("second dial: %d", w.Code)
	}
	e.clock.fire() // the phone never reported the call
	if e.srv.calls.get("android-1") != nil {
		t.Error("unreported dial left behind")
	}

	// toast buttons route into the same flow
	e.callMsg(t, model.CallRinging, t0())
	e.srv.ToastAction("orbit:call:answer_phone:android-1")
	eq(t, "toast answer", callActions(t, e.inbox(t, "android-1")), []string{"answer cid1"})
	e.srv.ToastAction("orbit:call:answer_pc:android-1")
	e.srv.ToastAction("orbit:call:decline:nobody")
	e.srv.ToastAction("orbit:call:explode:android-1")
	eq(t, "nothing sent", callActions(t, e.inbox(t, "android-1")), nil)
	// quitting forgets the calls and refuses actions
	e.srv.Shutdown(t.Context())
	if e.srv.calls.get("android-1") != nil {
		t.Error("call left after quit")
	}
	if _, aerr := e.srv.doCall(model.Device{ID: "android-1", Name: "P"}, model.CallHangup, "", model.OriginLocal); aerr == nil || aerr.code != 503 {
		t.Errorf("action after quit: %+v", aerr)
	}
}

func TestSMSCache(t *testing.T) {
	var c smsCache
	now := t0()
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	threads, _, ask := c.get("p", now)
	if len(threads) != 0 || !ask {
		t.Fatalf("empty cache: %v %v", threads, ask)
	}
	if _, _, ask = c.get("p", now.Add(time.Second)); ask {
		t.Error("asked again within 15 s")
	}
	c.replace("p", []model.SMSThread{
		{ThreadID: "1", Address: "+1 555", Messages: []model.SMSMessage{{Body: "old", Time: at(1)}, {Body: "new", Time: at(5), Inbound: true}}},
		{ThreadID: "2", Address: "+2", Name: "Bo", Messages: []model.SMSMessage{{Body: "hi", Time: at(9)}}},
	}, now)
	threads, synced, ask := c.get("p", now.Add(time.Minute))
	if ask || !synced.Equal(now) || len(threads) != 2 || threads[0].ThreadID != "2" || threads[1].Messages[0].Body != "new" {
		t.Fatalf("after sync: %+v ask=%v", threads, ask)
	}
	// a new message goes to the top of its thread (matched by address when the id is missing); repeats are dropped
	if !c.add("p", model.SMSBody{Address: "+1555", Body: "yo", Time: at(10), Inbound: true}) {
		t.Error("new message reported as repeat")
	}
	if c.add("p", model.SMSBody{ThreadID: "1", Body: "yo", Time: at(10).In(time.FixedZone("x", 3600)), Inbound: true}) {
		t.Error("repeat not detected")
	}
	c.add("p", model.SMSBody{ThreadID: "3", Address: "+3", Name: "Cy", Body: "first", Time: at(2)})
	threads, _, _ = c.get("p", now.Add(time.Minute))
	if len(threads) != 3 || threads[0].ThreadID != "1" || len(threads[0].Messages) != 3 || threads[0].Messages[0].Body != "yo" ||
		threads[2].Name != "Cy" {
		t.Fatalf("after add: %+v", threads)
	}
	// limits: 30 messages per thread, 40 threads; stale after 10 min
	for i := range 35 {
		c.add("p", model.SMSBody{ThreadID: "1", Body: fmt.Sprint(i), Time: at(20 + i)})
	}
	for i := range 45 {
		c.add("p", model.SMSBody{ThreadID: model.FlexID(fmt.Sprint(100 + i)), Body: "x", Time: at(100 + i)})
	}
	threads, _, ask = c.get("p", now.Add(11*time.Minute))
	if len(threads) != 40 || !ask {
		t.Errorf("limits: %d threads, ask=%v", len(threads), ask)
	}
	threads, _, _ = c.get("q", now)
	if len(threads) != 0 {
		t.Error("phones share a cache")
	}
	var f model.SMSBody
	if json.Unmarshal([]byte(`{"threadId":42,"address":"+1","body":"b","time":"2026-11-01T10:00:00Z"}`), &f) != nil || f.ThreadID != "42" {
		t.Errorf("numeric threadId: %+v", f)
	}
}

func TestSMSEndpointsAndMessages(t *testing.T) {
	e := newEnv(t, nil)
	e.telPhone(t, "android-1", "")
	e.phone(t, "android-2")
	w := e.req("GET", "/api/sms/android-1", local, testKey, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"threads":[]`) {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
	if ms := e.inbox(t, "android-1"); len(ms) != 1 || ms[0].Type != model.MsgSMSRequest {
		t.Errorf("sms_request: %+v", ms)
	}
	if w = e.req("GET", "/api/sms/android-2", local, testKey, ""); w.Code != 400 {
		t.Errorf("phone without telephony: %d", w.Code)
	}
	e.msg(t, model.Msg{ID: "s1", Type: model.MsgSMSSync, From: "android-1", To: "self1", Time: t0(),
		Body: json.RawMessage(`{"threads":[{"threadId":"7","address":"+1","messages":[{"body":"a","time":"2026-11-01T09:00:00Z","inbound":true}]}]}`)}, nil)
	e.msg(t, model.Msg{ID: "s2", Type: model.MsgSMS, From: "android-1", FromName: "P", To: "*", Time: t0(),
		Body: body(model.SMSBody{ThreadID: "7", Address: "+1", Name: "Ann", Body: "hello", Time: t0(), Inbound: true})}, nil)
	w = e.req("GET", "/api/sms/android-1", local, testKey, "")
	var r struct {
		Threads  []model.SMSThread
		SyncedAt *time.Time
	}
	if json.Unmarshal(w.Body.Bytes(), &r) != nil || r.SyncedAt == nil || len(r.Threads) != 1 || len(r.Threads[0].Messages) != 2 {
		t.Fatalf("after sync: %s", w.Body)
	}
	if ti := e.desk.titles(); len(ti) == 0 || ti[len(ti)-1] != "Phone android-1: Ann" {
		t.Errorf("sms toast: %q", ti)
	}
	e.inbox(t, "android-1")
	if w = e.req("POST", "/api/sms/android-1", local, testKey, `{"address":" +1 ","body":"yo"}`); w.Code != 200 {
		t.Fatalf("send: %d %s", w.Code, w.Body)
	}
	ms := e.inbox(t, "android-1")
	var sb model.SMSSendBody
	if len(ms) != 1 || ms[0].Type != model.MsgSMSSend || json.Unmarshal(ms[0].Body, &sb) != nil || sb.Address != "+1" || sb.Body != "yo" || sb.RequestID == "" {
		t.Errorf("sms_send: %+v", ms)
	}
	if w = e.req("POST", "/api/sms/android-1", local, testKey, `{"address":"+1","body":"  "}`); w.Code != 400 {
		t.Errorf("empty body: %d", w.Code)
	}
}

func TestAudioEndpoints(t *testing.T) {
	e := newEnv(t, nil)
	var set []string
	oldG, oldS := audioGroups, audioSetDefault
	audioGroups = func() ([]audio.Group, error) {
		return []audio.Group{{ID: "g1", Name: "Buds", Devices: []audio.Device{{ID: "d1", Name: "Speakers", Flow: "render"},
			{ID: "bad", Name: "Broken", Flow: "render"}, {ID: "m1", Name: "Mic", Flow: "capture"}}}}, nil
	}
	audioSetDefault = func(id string) error {
		set = append(set, id)
		if id == "bad" {
			return errors.New("nope")
		}
		return nil
	}
	t.Cleanup(func() { audioGroups, audioSetDefault = oldG, oldS })
	if w := e.req("GET", "/api/audio", local, testKey, ""); w.Code != 200 || strings.Contains(w.Body.String(), `"call"`) ||
		!strings.Contains(w.Body.String(), `"flow":"render"`) {
		t.Errorf("get: %d %s", w.Code, w.Body)
	}
	if w := e.req("PUT", "/api/audio/default", local, testKey, `{"id":"d1"}`); w.Code != 200 {
		t.Errorf("default: %d", w.Code)
	}
	if w := e.req("PUT", "/api/audio/default", local, testKey, `{"id":"bad"}`); w.Code != 500 || !strings.Contains(errorOf(t, w), "nope") {
		t.Errorf("default error: %d %s", w.Code, w.Body)
	}
	// only enumerated endpoints (PROTOCOL 19.6)
	if w := e.req("PUT", "/api/audio/default", local, testKey, `{"id":"{0.0.0.00000000}.{evil}"}`); w.Code != 400 {
		t.Errorf("unknown endpoint: %d", w.Code)
	}
	// audio writes are local-only, reading needs media
	if w := e.req("PUT", "/api/audio/default", tsPeer, testKey, `{"id":"d1"}`); w.Code != 403 {
		t.Errorf("remote audio write: %d", w.Code)
	}
	e.setPerm("peer1", auth.PermMedia, auth.Deny)
	if w := e.req("GET", "/api/audio", tsPeer, testKey, ""); w.Code != 403 {
		t.Errorf("audio without media: %d", w.Code)
	}
	eq(t, "set default", set, []string{"d1", "bad"})
}

// TestCallEvents: every transition is one "call" event (the stream never sees v2 states), the list only changes
// with "calls", and an ended call is published once.
func TestCallEvents(t *testing.T) {
	e := newEnv(t, nil)
	e.telPhone(t, "android-1", "pixel bt")
	sub := e.srv.events.subscribe(&auth.Peer{Local: true})
	defer e.srv.events.unsubscribe(sub)

	e.callMsg(t, model.CallRinging, t0())
	e.req("POST", "/api/calls/android-1/answer", local, testKey, "")
	e.callMsg(t, model.CallOffhook, t0().Add(time.Second))
	w := e.req("GET", "/api/calls?v=3", local, testKey, "")
	var r struct{ Calls []Call }
	if json.Unmarshal(w.Body.Bytes(), &r) != nil || len(r.Calls) != 1 || r.Calls[0].State != stateActive ||
		strings.Contains(w.Body.String(), `"audio"`) {
		t.Fatalf("active: %d %s", w.Code, w.Body)
	}
	e.callMsg(t, model.CallIdle, t0().Add(2*time.Second))
	evs := takeEvents(sub, "call", "calls")
	eq(t, "states", callStates(evs), []string{"ringing", "answering", "active", "ended"})
	var lists []int
	for _, ev := range evs {
		if ev.Type == "calls" {
			lists = append(lists, len(ev.Data.(map[string][]Call)["calls"]))
		}
	}
	if len(lists) != 2 || lists[0] != 1 || lists[1] != 0 {
		t.Errorf("calls events: %v", lists)
	}

	// the hello snapshot has the calls for the local session and paired PCs, never for phones
	e.callMsg(t, model.CallRinging, t0().Add(3*time.Second))
	snapFor := func(p *auth.Peer) map[string]any {
		snap := map[string]any{}
		r := httptest.NewRequest("GET", "/", nil)
		r = r.WithContext(auth.WithPeer(r.Context(), p))
		for _, f := range snapshotParts {
			f(e.srv, r, snap)
		}
		return snap
	}
	if cs, ok := snapFor(&auth.Peer{Local: true})["calls"].([]Call); !ok || len(cs) != 1 || cs[0].State != stateRinging {
		t.Errorf("local snapshot: %+v", cs)
	}
	if _, ok := snapFor(&auth.Peer{Kind: "phone", Perms: map[string]auth.Decision{auth.PermTelephony: auth.Allow}})["calls"]; ok {
		t.Error("a phone got the calls in its snapshot")
	}
}

// TestCallMedia: media playing on this PC pauses when a call starts (not while it rings) and resumes when it
// ends — only what Orbit paused, and only when that app is still the one paused.
func TestCallMedia(t *testing.T) {
	var mu sync.Mutex
	state, app := model.MediaPlaying, "Spotify"
	var did []string
	oldNow, oldDo := mediaNow, mediaDo
	mediaNow = func(string) (*platform.MediaInfo, error) {
		mu.Lock()
		defer mu.Unlock()
		return &platform.MediaInfo{AUMID: app, App: app, State: state}, nil
	}
	mediaDo = func(act string, _ time.Duration) error {
		mu.Lock()
		defer mu.Unlock()
		did = append(did, act)
		state = map[string]string{model.MediaPause: model.MediaPaused, model.MediaPlay: model.MediaPlaying}[act]
		return nil
	}
	t.Cleanup(func() { mediaNow, mediaDo = oldNow, oldDo })
	e := newEnv(t, nil)
	e.telPhone(t, "android-1", "pixel bt")
	settle := func() []string {
		t.Helper()
		waitFor(t, "media", e.srv.calls.media.idle)
		mu.Lock()
		defer mu.Unlock()
		out := did
		did = nil
		return out
	}
	set := func(st, a string) { mu.Lock(); state, app = st, a; mu.Unlock() }

	e.callMsg(t, model.CallRinging, t0())
	eq(t, "ringing", settle(), nil)
	e.req("POST", "/api/calls/android-1/answer", local, testKey, "")
	eq(t, "answered", settle(), []string{model.MediaPause})
	e.callMsg(t, model.CallOffhook, t0().Add(time.Second))
	e.callMsg(t, model.CallIdle, t0().Add(2*time.Second))
	eq(t, "ended", settle(), []string{model.MediaPlay})

	set(model.MediaPaused, "Spotify") // not playing: nothing paused, nothing resumed
	e.callMsg(t, model.CallOffhook, t0().Add(3*time.Second))
	e.callMsg(t, model.CallIdle, t0().Add(4*time.Second))
	eq(t, "not playing", settle(), nil)

	set(model.MediaPlaying, "Spotify") // something else paused meanwhile: not resumed
	e.callMsg(t, model.CallOffhook, t0().Add(5*time.Second))
	eq(t, "dialled on the phone", settle(), []string{model.MediaPause})
	set(model.MediaPaused, "Chrome")
	e.callMsg(t, model.CallIdle, t0().Add(6*time.Second))
	eq(t, "other app", settle(), nil)
}

// TestCallsModuleOff: with the calls module off the routes answer 403 and calls are not tracked.
func TestCallsModuleOff(t *testing.T) {
	e := newEnv(t, nil)
	e.telPhone(t, "android-1", "pixel bt")
	e.cfg.Update(func(c *config.Config) error { c.Modules.Calls = false; return nil })
	e.callMsg(t, model.CallRinging, t0())
	if e.srv.calls.get("android-1") != nil {
		t.Error("call tracked with the module off")
	}
	for _, r := range [][2]string{{"GET", "/api/calls"}, {"POST", "/api/calls/android-1/answer"}} {
		if w := e.req(r[0], r[1], local, testKey, `{}`); w.Code != 403 {
			t.Errorf("%s %s: %d", r[0], r[1], w.Code)
		}
	}
}

// TestCallIsland: in the Windows app the call island replaces the toast; it shows the v3 state, its buttons run
// the same flow as the dashboard (paired phones with the call action only), and a tel: link's Call button dials.
func TestCallIsland(t *testing.T) {
	var mu sync.Mutex
	var shown [][]platform.IslandCall
	var host *platform.IslandHost
	up := true
	oldShow, oldHost := islandShow, islandHost
	islandShow = func(c []platform.IslandCall) bool { mu.Lock(); defer mu.Unlock(); shown = append(shown, c); return up }
	islandHost = func(h *platform.IslandHost) { host = h }
	t.Cleanup(func() { // island refreshes still running take islandMu
		islandMu.Lock()
		islandShow, islandHost = oldShow, oldHost
		islandMu.Unlock()
	})
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.Now = func() time.Time { return t0().Add(time.Minute) }
		o.CallPopup = func() bool { t.Error("the v2 popup was asked"); return false }
	})
	t.Cleanup(islandWG.Wait) // before the fakes go
	e.telPhone(t, "android-1", "pixel bt")
	if host == nil {
		t.Fatal("no island host")
	}
	last := func() []platform.IslandCall { mu.Lock(); defer mu.Unlock(); return shown[len(shown)-1] }
	until := func(what string, ok func(c []platform.IslandCall) bool) {
		t.Helper()
		waitFor(t, what, func() bool { mu.Lock(); defer mu.Unlock(); return len(shown) > 0 && ok(shown[len(shown)-1]) })
	}
	one := func(state string) func(c []platform.IslandCall) bool {
		return func(c []platform.IslandCall) bool { return len(c) == 1 && c[0].State == state }
	}
	notes := func() int { e.desk.mu.Lock(); defer e.desk.mu.Unlock(); return len(e.desk.notes) }
	before := notes()
	e.callMsg(t, model.CallRinging, t0())
	until("ringing", one("ringing"))
	if c := last()[0]; c.Caller != "Ann" || c.Phone != "Phone android-1" || !c.Incoming || notes() != before {
		t.Fatalf("ringing: %+v, toasts %d", c, notes()-before)
	}
	if err := host.Act("android-1", platform.CallAnswerPhone, ""); err != nil {
		t.Fatalf("answer: %v", err)
	}
	eq(t, "sent", callActions(t, e.inbox(t, "android-1")), []string{"answer cid1"})
	until("answering", one("answering"))
	e.callMsg(t, model.CallOffhook, t0().Add(time.Second))
	until("active", one("active"))
	if err := host.Act("android-1", platform.CallHangup, ""); err != nil {
		t.Fatalf("hangup: %v", err)
	}
	eq(t, "sent", callActions(t, e.inbox(t, "android-1")), []string{"hangup cid1"})
	e.callMsg(t, model.CallIdle, t0().Add(2*time.Second))
	until("ended", func(c []platform.IslandCall) bool { return len(c) == 0 })

	// tel: links: the phones to call from, and the Call button dials
	if ph := host.Phones(); len(ph) != 1 || ph[0].ID != "android-1" {
		t.Fatalf("phones: %+v", ph)
	}
	if err := host.Act("android-1", platform.CallDialPhone, "+1 555 0100"); err != nil {
		t.Fatalf("dial: %v", err)
	}
	eq(t, "dialled", callActions(t, e.inbox(t, "android-1")), []string{"dial +1 555 0100"})
	e.clock.fire()
	for _, bad := range [][3]string{{"android-1", platform.CallDialPhone, "bad!"}, {"nobody", platform.CallAnswerPhone, ""},
		{"peer1", platform.CallDecline, ""}, {"android-1", "answer_pc", ""}, {"android-1", "explode", ""}} {
		if err := host.Act(bad[0], bad[1], bad[2]); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := e.srv.CallAction("android-1", "dial"); err == nil {
		t.Error("CallAction dial without a number")
	}

	// no island (it couldn't be created): the toast is the fallback
	mu.Lock()
	up = false
	mu.Unlock()
	before = notes()
	e.callMsg(t, model.CallRinging, t0().Add(5*time.Second))
	if notes() != before+1 {
		t.Errorf("fallback toast: %d", notes()-before)
	}
}

// TestHangupWithoutIdle: a call hung up from here that the phone says nothing more about (its idle got lost) ends
// after hangupWait; one the phone reports on stays.
func TestHangupWithoutIdle(t *testing.T) {
	e := newEnv(t, nil)
	e.telPhone(t, "android-1", "pixel bt")
	e.callMsg(t, model.CallOffhook, t0())
	e.req("POST", "/api/calls/android-1/hangup", local, testKey, "")
	e.clock.fire()
	if c := e.calls(t); len(c) != 0 {
		t.Errorf("call left after a hang-up without news: %+v", c)
	}

	e.callMsg(t, model.CallRinging, t0().Add(time.Minute))
	e.req("POST", "/api/calls/android-1/decline", local, testKey, "")
	e.callMsg(t, model.CallOffhook, t0().Add(time.Minute+time.Second)) // answered on the phone after all
	e.clock.fire()
	if c := e.calls(t); len(c) != 1 || c[0].State != model.CallOffhook {
		t.Errorf("reported call dropped: %+v", c)
	}
}
