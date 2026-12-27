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
