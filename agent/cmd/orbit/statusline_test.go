// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

func TestStatuslineLine(t *testing.T) {
	now := time.Unix(1797300000, 0)
	for _, c := range []struct{ in, line, post string }{
		{`{"session_id":"s","transcript_path":"/secret","rate_limits":{"five_hour":{"used_percentage":61.6,"resets_at":1797307800},"seven_day":{"used_percentage":81,"resets_at":1797700000}}}`,
			"5h 62% · week 81%", `{"windows":{"five_hour":{"used":61.6,"resetsAt":1797307800},"seven_day":{"used":81,"resetsAt":1797700000}}}`},
		{`{"rate_limits":{"seven_day":{"used_percentage":0,"resets_at":1797700000}}}`, "week 0%", `{"windows":{"seven_day":{"used":0,"resetsAt":1797700000}}}`},
		{`{"rate_limits":{"five_hour":{"used_percentage":7}}}`, "5h 7%", `{"windows":{}}`}, // no reset: nothing Orbit could use
		{`{"rate_limits":{"five_hour":{"used_percentage":90,"resets_at":1797299999}}}`, "", `{"windows":{}}`},
		{`{"rate_limits":{"five_hour":"x","seven_day":null}}`, "", `{"windows":{}}`},
		{`{"rate_limits":null}`, "", `{"windows":{}}`}, {`{}`, "", `{"windows":{}}`}, {`broken`, "", `{"windows":{}}`}, {``, "", `{"windows":{}}`},
	} {
		line, post := statusline([]byte(c.in), now)
		b, _ := json.Marshal(post)
		if line != c.line || string(b) != c.post {
			t.Errorf("%s\n got %q %s\nwant %q %s", c.in, line, b, c.line, c.post)
		}
	}
}

func TestStatuslineMerge(t *testing.T) {
	const cmd = "/opt/orbit statusline"
	src := `{
  "model": "opus",
  "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "a && b <x>"}]}]},
  "permissions": {"allow": ["Bash(ls:*)"]},
  "big": 12345678901234567890
}
`
	path := filepath.Join(t.TempDir(), "settings.json")
	read := func() string { b, _ := os.ReadFile(path); return string(b) }
	if msg, err := writeStatusline(path, cmd, true, time.Now()); err != nil || !strings.Contains(msg, "Nothing") {
		t.Fatalf("uninstall without a file: %q %v", msg, err)
	}
	os.WriteFile(path, []byte(src), 0o600)
	if _, err := writeStatusline(path, cmd, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	set := read()
	last := -1
	for _, k := range []string{`"model": "opus"`, `"a && b <x>"`, `"Bash(ls:*)"`, `12345678901234567890`, `"statusLine"`, `"command": "` + cmd + `"`} {
		i := strings.Index(set, k)
		if i <= last {
			t.Fatalf("%s is gone or moved:\n%s", k, set)
		}
		last = i
	}
	if msg, err := writeStatusline(path, cmd, false, time.Now()); err != nil || !strings.Contains(msg, "already") || read() != set {
		t.Fatalf("twice: %q %v", msg, err)
	}
	if _, err := writeStatusline(path, `"C:\Program Files\Orbit\Orbit.exe" statusline`, false, time.Now()); err != nil || strings.Contains(read(), cmd) {
		t.Fatalf("Orbithread moved: %v\n%s", err, read()) // its own line is updated
	}
	if _, err := writeStatusline(path, cmd, true, time.Now()); err != nil || strings.Contains(read(), "statusLine") {
		t.Fatalf("uninstall: %v\n%s", err, read())
	}
	var a, b any
	if json.Unmarshal([]byte(src), &a) != nil || json.Unmarshal([]byte(read()), &b) != nil {
		t.Fatal("not JSON")
	}
	if x, y := mustJSON(a), mustJSON(b); x != y {
		t.Fatalf("uninstall left\n%s\nwant\n%s", y, x)
	}

	// another status line: refused by install, left by uninstall
	for _, foreign := range []string{
		`{"statusLine":{"type":"command","command":"~/.claude/line.sh"}}`,
		`{"statusLine":{"type":"command","command":"/opt/orbit statusline | tee log"}}`,
		`{"statusLine":{"type":"command","command":"/opt/notorbit statusline"}}`,
		`{"statusLine":"something"}`,
	} {
		os.WriteFile(path, []byte(foreign), 0o600)
		if _, err := writeStatusline(path, cmd, false, time.Now()); !errors.Is(err, errForeignStatus) || read() != foreign {
			t.Errorf("%s: %v, now %s", foreign, err, read())
		}
		if _, err := writeStatusline(path, cmd, true, time.Now()); err != nil || read() != foreign {
			t.Errorf("uninstall %s: %v, now %s", foreign, err, read())
		}
	}
	for _, bad := range []string{`{"a":`, `[1]`} {
		os.WriteFile(path, []byte(bad), 0o600)
		if _, err := writeStatusline(path, cmd, false, time.Now()); err == nil || read() != bad {
			t.Errorf("%s: %v, now %s", bad, err, read())
		}
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestStatuslineCLI(t *testing.T) {
	old := underWSL
	t.Cleanup(func() { underWSL = old })
	underWSL = func() string { return "" }
	path := filepath.Join(t.TempDir(), "s.json")
	var out bytes.Buffer
	if code := runStatuslineInstall("install", []string{"--exe", "/opt/orbit", "--settings", path}, &out); code != 0 || !strings.Contains(out.String(), `"command": "/opt/orbit statusline"`) {
		t.Fatalf("print: %d %s", code, out.String())
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("written without --write")
	}
	if code := runStatuslineInstall("install", []string{"--write", "--exe", "/opt/orbit", "--settings", path}, io.Discard); code != 0 {
		t.Fatalf("install: %d", code)
	}
	if code := runStatuslineInstall("uninstall", []string{"--write", "--settings", path}, io.Discard); code != 0 {
		t.Fatalf("uninstall: %d", code)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "statusLine") {
		t.Fatalf("left: %s", b)
	}
	os.WriteFile(path, []byte(`{"statusLine":{"type":"command","command":"mine"}}`), 0o600)
	if code := runStatuslineInstall("install", []string{"--write", "--exe", "/opt/orbit", "--settings", path}, io.Discard); code != 1 {
		t.Fatalf("a foreign status line: %d", code)
	}
	underWSL = func() string { return "linux" }
	t.Setenv("HOME", t.TempDir())
	if code := runStatuslineInstall("install", []string{"--write", "--exe", "/opt/orbit"}, io.Discard); code != 2 {
		t.Fatalf("WSL without --settings: %d", code)
	}
}

// Only the numbers go to Orbit, with the connection the agent already has; without one nothing is asked for.
func TestStatuslineSend(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+string(b))
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "endpoint.json"), []byte(`{"url":"`+srv.URL+`","version":"5.2.0","pid":`+strconv.Itoa(os.Getpid())+`}`), 0o600)
	o := newMCPOrbit(dir)
	_, post := statusline([]byte(`{"cwd":"/secret","rate_limits":{"seven_day":{"used_percentage":81,"resets_at":1797700000}}}`), time.Unix(1797300000, 0))
	sendStatus(context.Background(), o, post)
	if len(got) != 0 {
		t.Fatalf("without a connection: %q", got)
	}
	saveToken(t, o, "orbx_test")
	sendStatus(context.Background(), o, post)
	if len(got) != 1 || got[0] != `POST /api/x/v1/agent/limits Bearer orbx_test {"windows":{"seven_day":{"used":81,"resetsAt":1797700000}}}` {
		t.Fatalf("sent %q", got)
	}
}
