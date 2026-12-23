// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// openRoutes answer without a device token or the dashboard session; each checks its callers itself (the WhoIs gate
// still runs first for every non-loopback caller).
var openRoutes = map[string]bool{
	"GET /health":                     true, // "ok"
	"GET /api/ping":                   true, // this PC's name to the owner's own nodes, less on the home network (api.go)
	"POST /api/pair":                  true, // a one-time code (pair.go)
	"POST /api/app/session":           true, // a launch token, this OS user (session.go)
	"POST /api/x/v1/connect":          true, // loopback, this OS user, never a web page (agentlink.go)
	"GET /api/x/v1/connect/{request}": true, // the poll secret
	"GET /api/x/v1/agent/config":      true, // loopback, never a web page; says nothing private
	"POST /api/x/v1/remote/pair":      true, // Tailscale only, a one-time code (remoteagents.go)
	"POST /api/app/launcher":          true, // this OS user without a session (launcher.go)
	"GET /{$}":                        true, // the dashboard page: this PC only, boot JSON for the dashboard host only
	"GET /":                           true, // the dashboard's files: this PC only
	"GET /api/demo/ring":              true, // demo builds only
	"POST /api/demo/ring":             true,
}

var routeParam = regexp.MustCompile(`\{[^}]*\}`)

// Every route that isn't open refuses a caller with no credentials: the owner's own unpaired node on Tailscale, the
// dashboard address on loopback without the session, and a web page. A route added without a gate (dev, devSoft,
// localOnly, sessionAny, linkAuth, vaultDev / vaultPC) fails here.
func TestEveryRouteNeedsAuth(t *testing.T) {
	e := newEnv(t, nil)
	const unpaired = "100.64.1.77:50000" // the owner's own node (the fake WhoIs vouches for it), never paired
	for _, pat := range e.srv.mux.patterns {
		if openRoutes[pat] {
			continue
		}
		method, path, _ := strings.Cut(pat, " ")
		path = routeParam.ReplaceAllString(path, "x")
		for _, c := range []struct {
			who, remote string
			hdr         map[string]string
		}{
			{"an unpaired tailnet node", unpaired, nil},
			{"loopback without the session", local, nil},
			{"a web page", local, map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}},
		} {
			r := httptest.NewRequest(method, "http://127.0.0.1:47800"+path, strings.NewReader("{}"))
			r.RemoteAddr = c.remote
			for k, v := range c.hdr {
				r.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			e.srv.Handler().ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden && w.Code != http.StatusTooManyRequests {
				t.Errorf("%s from %s: %d %s", pat, c.who, w.Code, strings.TrimSpace(w.Body.String()))
			}
		}
	}
	if n := len(e.srv.mux.patterns); n < 200 {
		t.Fatalf("only %d routes registered", n)
	}
}

// The same over the home network listener: every route that isn't open refuses a device on the Wi-Fi with no
// token, and a PC's token that came without the certificate pinned for that PC (PROTOCOL 20.1b).
func TestEveryRouteNeedsAuthOnLAN(t *testing.T) {
	e := newEnv(t, nil)
	for _, pat := range e.srv.mux.patterns {
		if openRoutes[pat] {
			continue
		}
		method, path, _ := strings.Cut(pat, " ")
		path = routeParam.ReplaceAllString(path, "x")
		for _, c := range []struct{ who, remote, key string }{
			{"a device on the Wi-Fi", "192.168.1.66:50000", ""},
			{"a PC token without its certificate", "192.168.1.67:50000", testKey},
		} {
			r := httptest.NewRequest(method, "https://192.168.1.20:17801"+path, strings.NewReader("{}"))
			r = r.WithContext(context.WithValue(r.Context(), viaKey{}, viaLAN))
			r.RemoteAddr = c.remote
			if c.key != "" {
				r.Header.Set("Authorization", "Bearer "+c.key)
			}
			w := httptest.NewRecorder()
			e.srv.Handler().ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden && w.Code != http.StatusTooManyRequests {
				t.Errorf("%s from %s: %d %s", pat, c.who, w.Code, strings.TrimSpace(w.Body.String()))
			}
		}
	}
}
