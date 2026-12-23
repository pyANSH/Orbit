// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/registry"
	"orbit/internal/server"
	"orbit/internal/tailscale"
)

// Agents on other machines (PROTOCOL 46), end to end: the real Orbit server behind an httptest listener that makes
// every request look like it came over Tailscale from the agent machine (100.64.7.7, the owner's node), unless the
// test marks it as the dashboard on the PC. Nothing here touches the real Tailscale.

const testAgentIP = "100.64.7.7"

type fakePC struct {
	srv    *server.Server
	cfg    *config.Store
	url    string // host:port for --remote
	cookie string
	ip     string // where requests come from (WhoIs: testAgentIP is the agent machine, others another node)
}

func newRemotePC(t *testing.T) *fakePC {
	t.Helper()
	pc := &fakePC{ip: testAgentIP}
	pc.cfg = config.Memory(config.Config{ID: "pc1", Name: "Desk", Notify: true})
	reg := registry.New(registry.Options{Config: pc.cfg, Port: model.DefaultPort, Version: "test",
		Tailscale:   func(context.Context) (*tailscale.Status, error) { return nil, tailscale.ErrNotFound },
		Accessories: func(context.Context) []model.Accessory { return nil },
		Probe:       func(context.Context, string) bool { return false },
		Network:     func() model.Network { return model.Network{TailscaleIP: "100.100.1.1"} },
		Actions:     func() []string { return nil }})
	pc.srv = server.New(server.Options{Config: pc.cfg, Registry: reg, Version: "test", Port: model.DefaultPort,
		FilesDir: t.TempDir(), DownloadsDir: t.TempDir(), Sleep: func(time.Duration) {},
		WhoIs: func(_ context.Context, ip netip.Addr) (*auth.Identity, error) {
			node := "node-agent"
			if ip.String() != testAgentIP {
				node = "node-" + ip.String()
			}
			return &auth.Identity{NodeID: node, Name: "buildbox", Login: "me@example.com", UserID: 1}, nil
		},
		Owner:    func(context.Context) (auth.Owner, error) { return auth.Owner{Login: "me@example.com", UserID: 1}, nil },
		SameUser: func(_, _ netip.AddrPort) (bool, error) { return true, nil },
	})
	h := pc.srv.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test-Dashboard") == "" {
			r.RemoteAddr = pc.ip + ":41000" // over Tailscale from the agent machine
		} else {
			r.Host = "127.0.0.1:" + itoa(model.DefaultPort)
		}
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, nil)) // no listener check
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	pc.url = strings.TrimPrefix(ts.URL, "http://")
	return pc
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// dash calls the dashboard API of the PC (the local session).
func (pc *fakePC) dash(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	if pc.cookie == "" {
		_, tok, _ := strings.Cut(pc.srv.LaunchURL(), "#launch=")
		st, _, cookies := pc.raw(t, "POST", "/api/app/session", `{"launch":"`+tok+`"}`, "")
		for _, c := range cookies {
			if c.Name == "orbit_session" {
				pc.cookie = c.Value
			}
		}
		if st != 200 || pc.cookie == "" {
			t.Fatalf("session: %d", st)
		}
	}
	st, b, _ := pc.raw(t, method, path, body, pc.cookie)
	var out map[string]any
	json.Unmarshal(b, &out)
	return st, out
}

func (pc *fakePC) raw(t *testing.T, method, path, body, cookie string) (int, []byte, []*http.Cookie) {
	t.Helper()
	req, _ := http.NewRequest(method, "http://"+pc.url+path, strings.NewReader(body))
	req.Header.Set("X-Test-Dashboard", "1")
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "orbit_session", Value: cookie})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, []byte(b.String()), resp.Cookies()
}

func TestAgentPairAndRemoteMCPEndToEnd(t *testing.T) {
	pc := newRemotePC(t)
	dir := t.TempDir()
	st, code := pc.dash(t, "POST", "/api/agents/remote/code", `{"ring":false,"notes":false}`)
	if st != 200 || code["display"] == nil {
		t.Fatalf("code: %d %v", st, code)
	}
	var out, errOut strings.Builder
	if n := agentPair([]string{pc.url, code["display"].(string)}, dir, &out, &errOut); n != 0 {
		t.Fatalf("agent-pair: %d %s", n, errOut.String())
	}
	if !strings.Contains(out.String(), "Paired with Desk as buildbox") || !strings.Contains(out.String(), "orbit mcp --remote "+pc.url) {
		t.Fatalf("agent-pair said %q", out.String())
	}
	fi, err := os.Stat(filepath.Join(dir, remoteFile))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode %v", fi.Mode().Perm())
	}
	// the code worked once
	out.Reset()
	errOut.Reset()
	if n := agentPair([]string{pc.url, code["display"].(string)}, t.TempDir(), &out, &errOut); n == 0 || !strings.Contains(errOut.String(), "wrong or expired code") {
		t.Fatalf("second use: %d %q", n, errOut.String())
	}

	// orbit mcp --remote: notify reaches the PC
	o := newMCPOrbit(dir)
	if err := o.useRemote(pc.url); err != nil {
		t.Fatal(err)
	}
	got := session(t, o, initLine, callLine(1, "notify", `{"message":"Build finished","devices":"all"}`))
	if res := got["1"]["result"].(map[string]any); res["isError"] == true {
		t.Fatalf("notify: %v", res)
	}
	if instr := got["0"]["result"].(map[string]any)["instructions"].(string); !strings.Contains(instr, "Orbithread runs on the user's PC Desk") {
		t.Fatalf("instructions: %s", instr)
	}
	// ringing is off for this machine: call_me is refused with a clear reason
	got = session(t, o, initLine, callLine(2, "call_me", `{"question":"Deploy now?","options":["Yes","No"]}`))
	if txt := rtext(got["2"]); !strings.Contains(txt, "may not ring") {
		t.Fatalf("call_me with ringing off: %s", txt)
	}
	// notes are off too
	got = session(t, o, initLine, callLine(3, "notes_search", `{"query":"x"}`))
	if txt := rtext(got["3"]); !strings.Contains(txt, "notes not granted") {
		t.Fatalf("notes with notes off: %s", txt)
	}

	// another node holding the stolen file gets nowhere
	pc.ip = "100.64.9.9"
	got = session(t, o, initLine, callLine(4, "notify", `{"message":"x"}`))
	if txt := rtext(got["4"]); !strings.Contains(txt, "doesn't accept this machine") {
		t.Fatalf("token from another node: %s", txt)
	}
	pc.ip = testAgentIP

	// revoke on the PC: the next call says so and never asks the PC to connect
	_, list := pc.dash(t, "GET", "/api/agents/remote", "")
	agents := list["agents"].([]any)
	if len(agents) != 1 || agents[0].(map[string]any)["lastUsed"] == nil {
		t.Fatalf("list %v", list)
	}
	id := agents[0].(map[string]any)["id"].(string)
	if st, _ := pc.dash(t, "DELETE", "/api/agents/remote/"+id, ""); st != 200 {
		t.Fatalf("revoke: %d", st)
	}
	o = newMCPOrbit(dir)
	o.useRemote(pc.url)
	got = session(t, o, initLine, callLine(5, "notify", `{"message":"x"}`))
	if txt := rtext(got["5"]); !strings.Contains(txt, "doesn't accept this machine") {
		t.Fatalf("after revoke: %s", txt)
	}

	// --list, --forget
	out.Reset()
	agentPair([]string{"--list"}, dir, &out, &errOut)
	if !strings.Contains(out.String(), strings.ToLower(pc.url)) {
		t.Fatalf("list: %q", out.String())
	}
	if n := agentPair([]string{"--forget", pc.url}, dir, &out, &errOut); n != 0 {
		t.Fatalf("forget: %d", n)
	}
	if err := newMCPOrbit(dir).useRemote(pc.url); err == nil || !strings.Contains(err.Error(), "isn't paired") {
		t.Fatalf("after forget: %v", err)
	}
}

func rtext(m map[string]any) string {
	res, _ := m["result"].(map[string]any)
	c, _ := res["content"].([]any)
	if len(c) == 0 {
		b, _ := json.Marshal(m)
		return string(b)
	}
	s, _ := c[0].(map[string]any)["text"].(string)
	return s
}

func TestRemoteDown(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	host := ln.Addr().String()
	ln.Close() // nothing listens there now
	saveRemote(dir, remoteStore{PCs: map[string]remotePCEntry{host: {URL: "http://" + host, Token: "orba_x", PC: "Desk"}}})
	o := newMCPOrbit(dir)
	if err := o.useRemote(host); err != nil {
		t.Fatal(err)
	}
	got := session(t, o, initLine, callLine(1, "notify", `{"message":"x"}`))
	if txt := rtext(got["1"]); !strings.Contains(txt, "Can't reach Orbithread on Desk over Tailscale") {
		t.Fatalf("down: %s", txt)
	}
}

func TestRemoteFlagsAndHosts(t *testing.T) {
	r, rest, err := parseRemoteFlag([]string{"--remote", "MyPC.", "x"})
	if err != nil || r != "MyPC." || len(rest) != 1 {
		t.Fatalf("%q %v %v", r, rest, err)
	}
	if r, _, _ := parseRemoteFlag([]string{"--remote=pc:4000"}); r != "pc:4000" {
		t.Fatal(r)
	}
	if _, _, err := parseRemoteFlag([]string{"--remote"}); err == nil {
		t.Fatal("no value")
	}
	for host, want := range map[string]string{"mypc": "http://mypc:" + itoa(model.DefaultPort), "MyPC.tail1.ts.net.": "http://mypc.tail1.ts.net:" + itoa(model.DefaultPort),
		"100.64.0.5:9000": "http://100.64.0.5:9000", "[fd7a:115c:a1e0::1]": "http://[fd7a:115c:a1e0::1]:" + itoa(model.DefaultPort)} {
		if got, err := remoteURL(host); err != nil || got != want {
			t.Errorf("%s: %q %v", host, got, err)
		}
	}
	for _, bad := range []string{"http://pc", "pc/x", "pc;rm -rf", "", "pc:0", "pc:99999"} {
		if _, err := remoteURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	var out strings.Builder
	if runHookInstall("install", []string{"claude", "--remote", "MyPC", "--exe", "/usr/bin/orbit"}, &out); !strings.Contains(out.String(), `/usr/bin/orbit hook --remote mypc`) {
		t.Fatalf("hook install: %s", out.String())
	}
	out.Reset()
	if runHookInstall("install", []string{"codex", "--notify", "--remote", "mypc", "--exe", "/usr/bin/orbit"}, &out); !strings.Contains(out.String(), `'hook', 'codex', '--remote', 'mypc']`) {
		t.Fatalf("codex install: %s", out.String())
	}
}

// The code and the token only ever go to a Tailscale address (security review).
func TestRemoteTailnetOnly(t *testing.T) {
	remoteAllowLoopback = false
	t.Cleanup(func() { remoteAllowLoopback = true })
	ctx := context.Background()
	if u, err := remoteResolve(ctx, "http://100.64.0.5:17800"); err != nil || u != "http://100.64.0.5:17800" {
		t.Fatalf("tailnet v4: %q %v", u, err)
	}
	if u, err := remoteResolve(ctx, "http://[fd7a:115c:a1e0::5]:17800"); err != nil || u != "http://[fd7a:115c:a1e0::5]:17800" {
		t.Fatalf("tailnet v6: %q %v", u, err)
	}
	for _, bad := range []string{"http://192.168.1.2:17800", "http://127.0.0.1:17800", "http://8.8.8.8:17800", "http://localhost:17800"} {
		if _, err := remoteResolve(ctx, bad); err == nil || !strings.Contains(err.Error(), "not a Tailscale address") {
			t.Errorf("%s: %v", bad, err)
		}
	}
	var out, errOut strings.Builder
	if n := agentPair([]string{"127.0.0.1:1", "ABCD-EFGH"}, t.TempDir(), &out, &errOut); n == 0 || !strings.Contains(errOut.String(), "not a Tailscale address") {
		t.Fatalf("agent-pair to loopback: %d %q", n, errOut.String())
	}
	dir := t.TempDir()
	saveRemote(dir, remoteStore{PCs: map[string]remotePCEntry{"pc": {URL: "http://192.168.1.2:17800", Token: "orba_x"}}})
	if err := newMCPOrbit(dir).useRemote("pc"); err == nil || !strings.Contains(err.Error(), "not a Tailscale address") {
		t.Fatalf("stored LAN address: %v", err)
	}
}
