// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"orbit/internal/model"
)

func TestMCPDeviceLook(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	l := model.Look{Form: "laptop", Finish: "graphite", Model: "XPS 13 9310", Maker: "Dell Inc.", Wallpaper: "w1"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/x/v1/look") {
			calls = append(calls, r.Method+" "+r.URL.Path+" "+string(b))
		}
		switch r.Method + " " + r.URL.Path {
		case "PUT /api/x/v1/look/picture":
			l.Picture = "p1"
		case "DELETE /api/x/v1/look/picture":
			l.Picture = ""
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(l)
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "endpoint.json"), []byte(`{"url":"`+srv.URL+`","version":"5.2.0","pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
	o := newMCPOrbit(home)
	saveToken(t, o, "orbx_ok")
	dir := t.TempDir()
	pic := filepath.Join(dir, "front.png")
	os.WriteFile(pic, []byte("PIXELS"), 0o600)
	os.WriteFile(filepath.Join(dir, ".hidden.png"), []byte("SECRET"), 0o600)
	arg := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }
	got := session(t, o, initLine,
		callLine(1, "device_look", `{}`),
		callLine(2, "set_device_look", `{}`),
		callLine(3, "set_device_look", arg(map[string]any{"picture_path": filepath.Join(dir, ".hidden.png")})),
		callLine(4, "set_device_look", arg(map[string]any{"picture_path": pic, "remove_picture": true})),
		callLine(5, "set_device_look", arg(map[string]any{"picture_path": filepath.Join(dir, "none.png"), "form": "mini"})))
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, "Dell Inc. XPS 13 9310. Form: laptop") || !strings.Contains(text, "a drawing with its wallpaper") {
		t.Errorf("device_look: %q", text)
	}
	for _, id := range []string{"2", "3", "4", "5"} {
		if text, isErr := toolText(t, got[id]); !isErr {
			t.Errorf("call %s went through: %q", id, text)
		}
	}
	mu.Lock()
	if len(calls) != 0 {
		t.Errorf("a refused call changed something: %q", calls)
	}
	mu.Unlock()
	got = session(t, o, initLine, callLine(1, "set_device_look", arg(map[string]any{"picture_path": pic, "form": "auto"})))
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, "its own picture") {
		t.Errorf("set: %q", text)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(calls, "|") != `PUT /api/x/v1/look {"form":""}|PUT /api/x/v1/look/picture PIXELS` {
		t.Errorf("calls: %q", calls)
	}
}

// device takes a name or an id, and says which names are close when it can't tell.
func TestMCPLookOfDevice(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/x/v1/look") {
			calls = append(calls, r.Method+" "+r.URL.EscapedPath()+" "+string(b))
		}
		if r.URL.Path == "/api/x/v1/look/devices" {
			io.WriteString(w, `{"devices":[{"id":"pc1","name":"Desk","kind":"pc","pc":true,"self":true},{"id":"pc2","name":"Laptop","kind":"laptop","pc":true},
				{"id":"acc:bt:1","name":"AirPods Max","kind":"headphones"},{"id":"acc:bt:2","name":"AirPods Pro","kind":"earbuds"},
				{"id":"acc:bt:3","name":"Mouse","kind":"mouse"},{"id":"acc:bt:4","name":"Mouse","kind":"mouse"},{"id":"ph","name":"Pocket","kind":"phone"}]}`)
			return
		}
		io.WriteString(w, `{"form":"laptop","picture":"p1","at":"2026-01-01T00:00:00.000Z"}`)
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "endpoint.json"), []byte(`{"url":"`+srv.URL+`","version":"5.2.0","pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
	o := newMCPOrbit(home)
	saveToken(t, o, "orbx_ok")
	pic := filepath.Join(t.TempDir(), "top.png")
	os.WriteFile(pic, []byte("PIXELS"), 0o600)
	file, _ := json.Marshal(pic)
	got := session(t, o, initLine,
		callLine(1, "device_look", `{"device":"airpods-max"}`),
		callLine(2, "device_look", `{"device":"airpods"}`),
		callLine(3, "device_look", `{"device":"AirPods Ultra"}`),
		callLine(4, "device_look", `{"device":"mouse"}`),
		callLine(5, "device_look", `{"device":"Laptop"}`),
		callLine(6, "device_look", `{"device":"desk"}`),
		callLine(7, "set_device_look", `{"device":"max","form":"laptop"}`),
		callLine(8, "set_device_look", `{"device":"Pocket","form":"phone"}`))
	for id, want := range map[string][]string{"1": {"AirPods Max (headphones, id acc:bt:1)", "drawing that fits"},
		"2": {"more than one", "acc:bt:1", "acc:bt:2"}, "3": {"Close names", "AirPods Max", "AirPods Pro"}, "4": {"2 devices", "acc:bt:3", "acc:bt:4"},
		"5": {"another PC"}, "6": {"This PC"}, "7": {"form must be", "airPodsMax"}, "8": {"Set a picture"}} {
		text, isErr := toolText(t, got[id])
		if isErr == (id == "1" || id == "6") {
			t.Errorf("call %s: error %v, %q", id, isErr, text)
		}
		for _, w := range want {
			if !strings.Contains(text, w) {
				t.Errorf("call %s: %q has no %q", id, text, w)
			}
		}
	}
	got = session(t, o, initLine, callLine(1, "set_device_look", `{"device":"acc:bt:1","form":"airPodsMax","picture_path":`+string(file)+`}`))
	if text, isErr := toolText(t, got["1"]); isErr || !strings.Contains(text, "AirPods Max") || !strings.Contains(text, "its own picture") {
		t.Errorf("set: %q", text)
	}
	for _, c := range []struct {
		args string
		bad  bool
	}{{`{"device":"Pocket","wallpaper_path":` + string(file) + `}`, false}, {`{"device":"ph","remove_wallpaper":true}`, false}, {`{"device":"acc:bt:1","remove_wallpaper":true}`, true}} {
		got = session(t, o, initLine, callLine(1, "set_device_look", c.args)) // one at a time: a session's calls run together
		if text, bad := toolText(t, got["1"]); bad != c.bad {
			t.Errorf("wallpaper %s: %s", c.args, text)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(calls, "|") != `PUT /api/x/v1/look/device/acc:bt:1 {"form":"airPodsMax"}|PUT /api/x/v1/look/device/acc:bt:1/picture PIXELS|PUT /api/x/v1/look/device/ph/wallpaper PIXELS|DELETE /api/x/v1/look/device/ph/wallpaper ` {
		t.Errorf("calls: %q", calls)
	}
}
