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
	"testing"
	"time"
)

// PROTOCOL 64: the job tools name a saved command and say how it went in words an agent can't take for a reason to
// run it twice.
func TestMCPJobTools(t *testing.T) {
	var starts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(st int, v any) { w.WriteHeader(st); json.NewEncoder(w).Encode(v) }
		b, _ := io.ReadAll(r.Body)
		switch r.Method + " " + r.URL.Path {
		case "GET /api/x/v1/jobs":
			write(200, map[string]any{"devices": []map[string]any{
				{"id": "pcA", "name": "Desk", "ready": true, "cores": 24, "cpu": 0.1, "memFree": 16 << 30, "asks": true,
					"commands": []map[string]any{{"id": "c1234567", "name": "Tests", "project": "app", "pull": true, "limit": 900}}},
				{"id": "pcC", "name": "Old", "why": "off or away", "commands": []any{}}}})
		case "POST /api/x/v1/jobs":
			starts = append(starts, string(b))
			if strings.Contains(string(b), "nope") {
				write(409, map[string]string{"error": "not started. Desk: it has no command “nope” for agents"})
				return
			}
			if strings.Contains(string(b), "gone") {
				write(200, map[string]any{"device": "Desk", "state": "unknown", "why": "the connection to Desk failed while it was started"})
				return
			}
			write(200, map[string]any{"id": "0123456789abcdef.pcA", "device": "Desk", "name": "Tests", "state": "running", "ms": 2000, "output": "go test\n"})
		case "GET /api/x/v1/jobs/run":
			if r.URL.Query().Get("id") != "0123456789abcdef.pcA" {
				write(404, map[string]string{"error": "no such job"})
				return
			}
			if r.URL.Query().Get("wait") == "50" {
				write(200, map[string]any{"id": "0123456789abcdef.pcA", "device": "Desk", "state": "lost", "why": "it isn't answering"})
				return
			}
			write(200, map[string]any{"id": "0123456789abcdef.pcA", "device": "Desk", "name": "Tests", "state": "failed", "exit": 1, "ms": 61000,
				"output": strings.Repeat("ok line\n", 5000) + "FAIL: TestX"})
		case "POST /api/x/v1/jobs/stop":
			write(200, map[string]any{"id": "0123456789abcdef.pcA", "device": "Desk", "name": "Tests", "state": "stopped", "exit": -1, "ms": 3000})
		}
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"`+srv.URL+`","version":"5.2.0","pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
	o := newMCPOrbit(dir)
	o.poll, o.wait = 10*time.Millisecond, 2*time.Second
	saveToken(t, o, "orbx_ok")
	id := `"id":"0123456789abcdef.pcA"`
	got := session(t, o, initLine,
		callLine(1, "pc_jobs", `{}`),
		callLine(2, "pc_job_run", `{"command":"Tests"}`),
		callLine(3, "pc_job_run", `{"command":"nope","device":"Desk"}`),
		callLine(4, "pc_job_run", `{"command":"gone"}`),
		callLine(5, "pc_job_run", `{}`),
		callLine(6, "pc_job_check", `{`+id+`,"wait":0}`),
		callLine(7, "pc_job_check", `{`+id+`,"wait":500}`),
		callLine(8, "pc_job_check", `{`+id+`,"stop":true}`),
		callLine(9, "pc_job_check", `{"id":"x"}`))
	text := func(n string) string {
		b, _ := json.Marshal(got[n]["result"])
		var r struct{ Content []struct{ Text string } }
		json.Unmarshal(b, &r)
		if len(r.Content) == 0 {
			return ""
		}
		return r.Content[0].Text
	}
	for n, want := range map[string][]string{
		"1": {"Desk: 24 cores, processor 10% busy, 16 GB", "asked there before each run", "Tests (c1234567) in app, at most 15m0s, gets the newest code", "Old: not available, off or away"},
		"2": {"Tests runs on Desk", "0123456789abcdef.pcA", "go test"},
		"3": {"Not started. Desk: it has no command"},
		"4": {"Not known", "not started again", "Tell the user"},
		"5": {"command is required"},
		"6": {"failed on Desk after 1m1s (exit 1)", "The last part", "FAIL: TestX"},
		"7": {"Lost the connection to Desk", "may still be running", "not started again"},
		"8": {"was stopped on Desk"},
		"9": {"No such job"},
	} {
		for _, w := range want {
			if !strings.Contains(text(n), w) {
				t.Errorf("%s: no %q in %.400q", n, w, text(n))
			}
		}
	}
	if len(text("6")) > jobShow+500 {
		t.Errorf("a long output wasn't cut: %d", len(text("6")))
	}
	if len(starts) != 3 {
		t.Errorf("starts: %q", starts)
	}
}
