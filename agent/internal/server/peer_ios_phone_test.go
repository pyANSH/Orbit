// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"orbit/internal/auth"
	"orbit/internal/model"
)

func TestIPhoneDesktopActions(t *testing.T) {
	e := newLinkEnv(t)
	report := func(camera string) {
		t.Helper()
		w := e.phone("POST", "/api/report", `{"id":"ph1","kind":"phone","os":"ios","ios":{"find":true,"cameraEnabled":true,"notifications":"denied","camera":"`+camera+`","push":"unavailable"}}`)
		if w.Code != 200 {
			t.Fatalf("report: %d", w.Code)
		}
	}
	post := func(path, body string, code int, want string) {
		t.Helper()
		w := e.req("POST", "/api/devices/ph1/"+path, local, "session", body)
		if w.Code != code || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	const ring = `{"action":"ring"}`
	const camera = `{"kind":"camera","op":"start"}`
	report("ask")
	post("action", ring, 409, openIPhone)
	post("link", camera, 409, openIPhone)
	post("link", `{"kind":"mic","op":"start"}`, 409, "Start the microphone")
	post("link", `{"kind":"listen","op":"start"}`, 409, "Start listening")
	post("link", `{"kind":"speakers","op":"start"}`, 409, "audio link")
	if w := e.phone("GET", "/api/inbox?wait=0", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"msgs":[]`) {
		t.Fatalf("unexpected inbox: %d", w.Code)
	}
	post("action", ring, 200, `"canStop":true`)
	post("action", `{"action":"ring_stop"}`, 200, "stop ringing")
	post("link", camera, 200, `"waiting":true`)
	if w := e.phone("GET", "/api/inbox", ""); !strings.Contains(w.Body.String(), "media_link") || !strings.Contains(w.Body.String(), "ring_stop") {
		t.Fatal("missing inbox requests")
	}
	if w := e.phone("DELETE", "/api/phone/link/camera?reason=permission", ""); w.Code != 200 {
		t.Fatalf("decline: %d", w.Code)
	}
	if w := e.req("GET", "/api/devices/ph1/link", local, "session", ""); !strings.Contains(w.Body.String(), "Allow camera access") {
		t.Fatal("missing refusal reason")
	}
	report("denied")
	post("link", camera, 409, "Allow camera access")
	if w := e.phone("GET", "/api/devices", ""); strings.Contains(w.Body.String(), "cameraEnabled") {
		t.Fatal("shared local permissions with remote client")
	}
}

func TestIPhoneFileQueue(t *testing.T) {
	e := newLinkEnv(t)
	e.reg.AddReport(model.Report{ID: "ph1", Name: "Phone", Kind: "phone", OS: "ios", IOS: &model.IOSStatus{Push: "unavailable"}})
	path := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(path, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	e.setPerm("ph1", auth.PermFiles, auth.Deny)
	if _, _, _, err := e.srv.SendPaths("ph1", []string{path}); err == nil || err.Error() != allowIPhoneFiles {
		t.Fatalf("expected Files denial: %v", err)
	}
	e.setPerm("ph1", auth.PermFiles, auth.Allow)
	if _, n, queued, err := e.srv.SendPaths("ph1", []string{path}); err != nil || n != 1 || !queued {
		t.Fatalf("expected queue: %d %v %v", n, queued, err)
	}
	if w := e.phone("GET", "/api/inbox", ""); w.Code != 200 || !e.srv.online("ph1") {
		t.Fatal("inbox read did not resume transfers")
	}
	e.srv.runQueue()
	e.srv.bg.Wait()
	if w := e.phone("GET", "/api/inbox", ""); !strings.Contains(w.Body.String(), "sample.txt") {
		t.Fatal("queued file never reached inbox")
	}
}

func TestIPhoneClosesAfterPolling(t *testing.T) {
	e := newLinkEnv(t)
	e.reg.AddReport(model.Report{ID: "ph1", Kind: "phone", OS: "ios", IOS: &model.IOSStatus{Find: true, CameraEnabled: true, Push: "unavailable"}})
	e.phone("GET", "/api/inbox", "")
	sub := listen(t, e.env, &auth.Peer{Local: true})
	post := func(path, body string) {
		t.Helper()
		if w := e.req("POST", "/api/devices/ph1/"+path, local, "session", body); w.Code != 200 {
			t.Fatalf("request refused: %d", w.Code)
		}
	}
	post("action", `{"action":"ring","actionId":"ring-1"}`)
	post("link", `{"op":"start","kind":"camera"}`)
	if e.srv.inbox.count("ph1", e.srv.now()) != 2 {
		t.Fatal("requests missing")
	}
	e.clock.fire()
	for _, state := range []string{model.ActionPending, model.ActionDone, model.ActionFailed} {
		ev := waitEvent(t, sub, "action").Data.(model.ActionEvent)
		if ev.State != state || ev.Device != "ph1" || state == model.ActionFailed && ev.Error != openIPhone {
			t.Fatalf("unexpected action: %+v", ev)
		}
	}
	if w := e.req("GET", "/api/devices/ph1/link", local, "session", ""); !strings.Contains(w.Body.String(), openIPhone) {
		t.Fatal("camera kept waiting")
	}
	if w := e.phone("GET", "/api/inbox", ""); !strings.Contains(w.Body.String(), `"msgs":[]`) {
		t.Fatal("stale requests on reopening")
	}
	post("link", `{"op":"start","kind":"camera"}`)
	e.phone("GET", "/api/inbox", "")
	e.clock.fire()
	if !e.srv.plink().waiting("ph1", "camera", e.srv.now()) {
		t.Fatal("expired a prompt already on screen")
	}
}
