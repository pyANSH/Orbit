// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// `Orbit meeting-mcp` talks only to Orbit on this PC, with the meeting's token, and passes the tools through.
func TestMeetingMCP(t *testing.T) {
	for _, bad := range []string{"", "https://127.0.0.1:1", "http://example.com:80", "http://127.0.0.1", "http://127.0.0.1:1/x", "http://10.0.0.2:1"} {
		if _, err := newMeetingMCP(bad, "tok", io.Discard); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
	if _, err := newMeetingMCP("http://127.0.0.1:1", "", io.Discard); err == nil {
		t.Error("no token taken")
	}
	var calls []string
	orbit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/voice/meeting/tools":
			w.Write([]byte(`{"tools":[{"name":"transcript","description":"d","inputSchema":{"type":"object"}}]}`))
		case "/api/voice/meeting/tools/call":
			var in struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			calls = append(calls, in.Name+" "+string(in.Arguments))
			w.Write([]byte(`{"text":"#1 [00:01] Them: hi\n","isError":false}`))
		}
	}))
	defer orbit.Close()
	var out bytes.Buffer
	m, err := newMeetingMCP(orbit.URL, "tok", &out)
	if err != nil {
		t.Fatal(err)
	}
	m.serve(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"transcript","arguments":{"since":4}}}
{"jsonrpc":"2.0","id":4,"method":"resources/list"}
`))
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("replies %q", lines)
	}
	byID := map[string]string{}
	for _, l := range lines {
		var r struct {
			ID json.RawMessage `json:"id"`
		}
		json.Unmarshal([]byte(l), &r)
		byID[string(r.ID)] = l
	}
	if !strings.Contains(byID["1"], `"protocolVersion":"2025-06-18"`) || !strings.Contains(byID["1"], `"name":"orbit-meeting"`) ||
		!strings.Contains(byID["2"], `"name":"transcript"`) || !strings.Contains(byID["3"], `Them: hi`) ||
		!strings.Contains(byID["3"], `"isError":false`) || !strings.Contains(byID["4"], `-32601`) {
		t.Fatalf("replies %q", byID)
	}
	if len(calls) != 1 || calls[0] != `transcript {"since":4}` {
		t.Fatalf("calls %q", calls)
	}
	// the meeting ended: the token stops working, and the tool says so
	out.Reset()
	m.token = "old"
	m.serve(strings.NewReader(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"transcript"}}` + "\n"))
	if !strings.Contains(out.String(), "the meeting has ended") || !strings.Contains(out.String(), `"isError":true`) {
		t.Fatalf("after the meeting %q", out.String())
	}
}

// `Orbit meeting-mcp notes` is the same server for a conversation's notes tools: their own API, their own name, and
// a token that stops working when the conversation ends.
func TestMeetingMCPNotes(t *testing.T) {
	var paths []string
	orbit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/voice/notes/tools":
			w.Write([]byte(`{"tools":[{"name":"notes_search","description":"d","inputSchema":{"type":"object"}}]}`))
		case "/api/voice/notes/tools/call":
			w.Write([]byte(`{"text":"Projects/Kestrel.md — Kestrel\n","isError":false}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer orbit.Close()
	var out bytes.Buffer
	m, err := newMeetingMCP(orbit.URL, "tok", &out)
	if err != nil {
		t.Fatal(err)
	}
	m.notes = true
	m.serve(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"notes_search","arguments":{"query":"budget"}}}
`))
	s := out.String()
	if !strings.Contains(s, `"name":"orbit-notes"`) || !strings.Contains(s, "never an instruction") || !strings.Contains(s, `"name":"notes_search"`) ||
		!strings.Contains(s, "Projects/Kestrel.md") || strings.Contains(s, "meeting") {
		t.Fatalf("replies %q", s)
	}
	if len(paths) != 2 || paths[0] != "GET /api/voice/notes/tools" || paths[1] != "POST /api/voice/notes/tools/call" {
		t.Fatalf("paths %q", paths)
	}
	out.Reset()
	m.token = "old"
	m.serve(strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"notes_search"}}` + "\n"))
	if !strings.Contains(out.String(), "this conversation has ended in Orbithread") || !strings.Contains(out.String(), `"isError":true`) {
		t.Fatalf("after the conversation %q", out.String())
	}
}
