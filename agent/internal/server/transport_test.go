// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

// viaReq is env.req for a connection that arrived over the home network or Bluetooth.
func (e *env) viaReq(via, method, target, remote, key, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://192.168.1.20:17801"+target, strings.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), viaKey{}, via))
	if via == viaLAN { // as http.Server sets it
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(&net.TCPAddr{IP: net.IPv4(192, 168, 1, 20), Port: 17801})))
	}
	r.RemoteAddr = remote
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	e.srv.Handler().ServeHTTP(w, r)
	return w
}

const lanPhone, btPhone = "192.168.1.5:40000", "AA:BB:CC:DD:EE:01"

// A phone's warm-link ping carries its token (PROTOCOL 20.2): it authenticates the connection; a wrong token is
// refused; a tokenless ping (older phones) is answered but leaves the connection unauthenticated.
func TestPingAuthenticatesLink(t *testing.T) {
	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	ping := func(key string) (int, bool) {
		m := &connMark{}
		r := httptest.NewRequest("GET", "https://192.168.1.20:17801/api/ping", nil)
		r = r.WithContext(context.WithValue(context.WithValue(r.Context(), viaKey{}, viaBT), markKey{}, m))
		r.RemoteAddr = btPhone
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		w := httptest.NewRecorder()
		e.srv.Handler().ServeHTTP(w, r)
		return w.Code, m.authed.Load()
	}
	if c, authed := ping(tok); c != 200 || !authed {
		t.Fatalf("authenticated ping: %d authed=%v", c, authed)
	}
	if c, authed := ping(""); c != 200 || authed {
		t.Fatalf("tokenless ping: %d authed=%v", c, authed)
	}
	if c, authed := ping("wrong-token-0123456789abcdefghijklmnop"); c != 401 || authed {
		t.Fatalf("wrong token: %d authed=%v", c, authed)
	}
}

// Anyone on the home network can ping: without a token the answer says only that Orbit runs here (app, proto, id),
// never the PC's name, OS or version (PROTOCOL 20.1). A paired phone's token, or a Tailscale peer that passed the
// WhoIs gate, gets the full answer.
func TestLANPingMinimal(t *testing.T) {
	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	decode := func(w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var m map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &m) != nil {
			t.Fatalf("ping: %d %s", w.Code, w.Body)
		}
		return m
	}
	for _, c := range []struct{ via, remote string }{{viaLAN, lanPhone}, {viaBT, btPhone}} {
		m := decode(e.viaReq(c.via, "GET", "/api/ping", c.remote, "", ""))
		if len(m) != 3 || m["app"] != "orbit" || m["proto"] == nil || m["id"] != e.cfg.ID() {
			t.Errorf("%s tokenless ping: %v", c.via, m)
		}
		m = decode(e.viaReq(c.via, "GET", "/api/ping", c.remote, tok, ""))
		if m["name"] == nil || m["os"] == nil || m["version"] == nil {
			t.Errorf("%s ping with token: %v", c.via, m)
		}
	}
	if m := decode(e.req("GET", "/api/ping", tsPeer, "", "")); m["name"] == nil || m["os"] == nil {
		t.Errorf("Tailscale ping: %v", m)
	}
}

func TestAltTransportAuth(t *testing.T) {
	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	for _, c := range []struct {
		via, remote, path, key string
		want                   int
	}{
		{viaLAN, lanPhone, "/api/status", tok, 200},
		{viaBT, btPhone, "/api/status", tok, 200},
		{viaLAN, lanPhone, "/api/status", "wrong-token-0123456789abcdefghijklmnop", 401},
		{viaBT, btPhone, "/api/status", "", 401},
		{viaLAN, "8.8.8.8:1", "/api/status", tok, 403},    // public source
		{viaLAN, "100.64.5.5:1", "/api/status", tok, 403}, // Tailscale address on the LAN listener
		{viaLAN, "127.0.0.1:1", "/api/status", tok, 403},  // loopback never counts as local there
		{viaLAN, lanPhone, "/api/config", tok, 403},       // dashboard-only routes
		{viaBT, btPhone, "/api/config", tok, 403},         //
		{viaLAN, lanPhone, "/api/status", testKey, 401},   // a PC token without its pinned certificate
		{viaBT, btPhone, "/api/connections", tok, 403},    // local only
		{viaLAN, lanPhone, "/api/ping", "", 200},          // open
	} {
		if w := e.viaReq(c.via, "GET", c.path, c.remote, c.key, ""); w.Code != c.want {
			t.Errorf("%s %s %s: %d, want %d (%s)", c.via, c.remote, c.path, w.Code, c.want, w.Body)
		}
	}
	// failures are limited per Bluetooth address too
	for range maxFails {
		e.viaReq(viaBT, "GET", "/api/status", "AA:BB:CC:DD:EE:09", "bad-token-0123456789abcdefghijklmnopq", "")
	}
	if w := e.viaReq(viaBT, "GET", "/api/status", "AA:BB:CC:DD:EE:09", tok, ""); w.Code != 429 {
		t.Fatalf("rate limit: %d", w.Code)
	}
	if w := e.viaReq(viaBT, "GET", "/api/status", btPhone, tok, ""); w.Code != 200 {
		t.Fatalf("other address limited too: %d", w.Code)
	}
	// a LAN request never moves the device's Tailscale host
	if d, _ := e.cfg.Get().Device("android-1"); d.Host != "100.64.5.5" {
		t.Fatalf("host %q", d.Host)
	}
}

// Remote control of a PC (screen view, input, screen clipboard / mic / capture) never runs over Bluetooth, whatever
// the token and labs switch say; the same routes over the home network reach their handlers.
func TestNoRemoteControlOverBluetooth(t *testing.T) {
	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/screen/info", ""},
		{"POST", "/api/screen/session", `{"monitor":0,"control":true}`},
		{"GET", "/api/screen/stream?fmt=mjpeg", ""},
		{"GET", "/api/screen/stream?fmt=h264", ""},
		{"POST", "/api/screen/input", `{"events":[{"t":"move","x":1,"y":1}]}`},
		{"POST", "/api/screen/input?pipe=1", ""},
		{"POST", "/api/screen/release", ""},
		{"GET", "/api/screen/windows", ""},
		{"POST", "/api/screen/shot", "{}"},
		{"POST", "/api/screen/mic", ""},
		{"GET", "/api/screen/clip", ""},
		{"POST", "/api/screen/clip/put", `{"text":"x"}`},
		{"GET", "/api/devices/pc-2/screen/info", ""},
	} {
		w := e.viaReq(viaBT, c.method, c.path, btPhone, tok, c.body)
		if w.Code != 403 || !strings.Contains(w.Body.String(), "not Bluetooth") {
			t.Errorf("BT %s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
		if w := e.viaReq(viaLAN, c.method, c.path, lanPhone, tok, c.body); strings.Contains(w.Body.String(), "not Bluetooth") {
			t.Errorf("LAN %s %s refused as Bluetooth: %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
	// the rest of the phone's API still answers over Bluetooth
	if w := e.viaReq(viaBT, "GET", "/api/status", btPhone, tok, ""); w.Code != 200 {
		t.Fatalf("status over BT: %d", w.Code)
	}
}

func TestPairOverLAN(t *testing.T) {
	now := t0()
	e := pairEnv(t, &now, nil)
	code := e.newCode(t)
	if w := e.viaReq(viaBT, "POST", "/api/pair", btPhone, "", pairBody(code, "android-9", "phone")); w.Code != 403 {
		t.Fatalf("pair over Bluetooth: %d", w.Code)
	}
	if w := e.viaReq(viaLAN, "POST", "/api/pair", lanPhone, "", pairBody(code, "pc-9", "pc")); w.Code != 403 {
		t.Fatalf("PC pairing over LAN: %d", w.Code)
	}
	w := e.viaReq(viaLAN, "POST", "/api/pair", lanPhone, "", pairBody(code, "android-9", "phone"))
	var pr pairResponse
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &pr) != nil {
		t.Fatalf("pair: %d %s", w.Code, w.Body)
	}
	if d, _ := e.cfg.Get().Device("android-9"); d.NodeID != "" || d.Host != "" {
		t.Fatalf("LAN pairing pinned %+v", d)
	}
	// the first Tailscale request pins the node; another node of the same owner is then refused
	if w := e.req("GET", "/api/status", "100.64.5.5:1", pr.Token, ""); w.Code != 200 {
		t.Fatalf("tailscale: %d", w.Code)
	}
	if d, _ := e.cfg.Get().Device("android-9"); d.NodeID != testNode("100.64.5.5") {
		t.Fatalf("node %q", d.NodeID)
	}
	if w := e.req("GET", "/api/status", "100.64.6.6:1", pr.Token, ""); w.Code != 401 {
		t.Fatalf("other node: %d", w.Code)
	}
	if w := e.viaReq(viaLAN, "GET", "/api/status", lanPhone, pr.Token, ""); w.Code != 200 {
		t.Fatalf("LAN after pin: %d", w.Code)
	}
}

func TestPairURIv3(t *testing.T) {
	conn := &model.Connect{LAN: &model.ConnectLAN{On: true, Port: 17801, IPs: []string{"192.168.1.20", "10.0.0.4"}, Pin: "abc_-"},
		BT: &model.ConnectBT{On: true, Addr: "AA:BB:CC:DD:EE:FF"}}
	got := PairURI("id1", "Desk PC", "", 17800, "ABCDEFGH", conn)
	want := "orbit://pair?v=3&id=id1&name=Desk%20PC&host=&port=17800&code=ABCDEFGH&lan=192.168.1.20%2C10.0.0.4&lport=17801&pin=abc_-&bt=AA%3ABB%3ACC%3ADD%3AEE%3AFF"
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	if got := PairURI("id1", "D", "100.64.0.1", 17800, "C", nil); got != "orbit://pair?v=3&id=id1&name=D&host=100.64.0.1&port=17800&code=C" {
		t.Fatal(got)
	}
}

func TestTrustedNetwork(t *testing.T) {
	if !TrustedNetwork([]string{"Home", "Network 2"}, "Home") || TrustedNetwork([]string{"Home"}, "home") || TrustedNetwork([]string{""}, "") {
		t.Fatal("TrustedNetwork")
	}
	wired := []platform.LANNet{{Name: "Home", Type: "wifi"}, {Name: "Network 2", Type: "ethernet"}}
	// the legacy entry ("any wired network") becomes the wired network the PC is on now
	if got, ok := migrateEthernet([]string{"Home", "Ethernet"}, wired); !ok || strings.Join(got, "|") != "Home|Network 2" {
		t.Fatalf("migrate: %q %v", got, ok)
	}
	for _, c := range []struct {
		list []string
		nets []platform.LANNet
	}{
		{[]string{"Home"}, wired},                                                       // nothing to migrate
		{[]string{"Ethernet"}, wired[:1]},                                               // no wired network right now: kept for later
		{[]string{"Ethernet"}, []platform.LANNet{{Type: "ethernet"}}},                   // not identified yet
		{[]string{"Ethernet"}, []platform.LANNet{{Name: "Ethernet", Type: "ethernet"}}}, // a profile really named so
	} {
		if got, ok := migrateEthernet(c.list, c.nets); ok || strings.Join(got, "|") != strings.Join(c.list, "|") {
			t.Errorf("migrate %q on %+v: %q %v", c.list, c.nets, got, ok)
		}
	}
}

// lanNets is a LANNets fake: one adapter per name, each with one address.
func lanNets(mu *sync.Mutex, nets *[]platform.LANNet) func() []platform.LANNet {
	return func() []platform.LANNet { mu.Lock(); defer mu.Unlock(); return slices.Clone(*nets) }
}

// lanInfo is connect.lan (nil while the home network transport is off).
func lanInfo(e *env) *model.ConnectLAN {
	if ci := e.srv.connectInfo(); ci != nil {
		return ci.LAN
	}
	return nil
}

func lanNet(name, typ, prefix string) platform.LANNet {
	return platform.LANNet{Name: name, Type: typ, Addrs: []netip.Prefix{netip.MustParsePrefix(prefix)}}
}

// TestLANLifecycle: the TLS listener follows the trusted network, the firewall is asked once per port, and the
// key (with its pin) survives restarts of the listener.
func TestLANLifecycle(t *testing.T) {
	var mu sync.Mutex
	nets, fw, listens := []platform.LANNet{lanNet("Home", "wifi", "192.168.1.20/24")}, 0, 0
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.LANNets = lanNets(&mu, &nets)
		o.LANFirewall = func(int) error { mu.Lock(); defer mu.Unlock(); fw++; return nil }
		o.Listen = func(string, string) (net.Listener, error) { listens++; return net.Listen("tcp4", "127.0.0.1:0") }
		o.ListenRFCOMM = func(string, string) (net.Listener, error) { return nil, errors.New("no Bluetooth adapter") }
	})
	defer e.srv.stopAlt(context.Background())
	e.srv.syncAlt()
	if ci := e.srv.connectInfo(); ci == nil || ci.LAN != nil || ci.BT == nil || ci.BT.On || ci.BT.State != btOff || ci.BT.Addr != "" || listens != 0 {
		t.Fatalf("LAN and Bluetooth off: %+v", ci)
	}
	e.cfg.Update(func(c *config.Config) error {
		c.LAN = config.LAN{Enabled: true, Port: 17801, Networks: []string{"Home"}}
		c.Bluetooth.Enabled = true
		return nil
	})
	e.srv.syncAlt()
	ci := e.srv.connectInfo()
	if ci == nil || ci.LAN == nil || ci.BT == nil || ci.BT.On || ci.BT.State != btError || ci.LAN.Port != 17801 || len(ci.LAN.Pin) != 43 || ci.LAN.IPs[0] != "192.168.1.20" {
		t.Fatalf("connect %+v", ci)
	}
	pin := ci.LAN.Pin
	if sum := sha256.Sum256(e.srv.alt.cert.Certificate[0]); base64.RawURLEncoding.EncodeToString(sum[:]) != pin {
		t.Fatal("pin")
	}
	if !strings.Contains(e.srv.alt.btErr, "Bluetooth") {
		t.Fatalf("bt error %q", e.srv.alt.btErr)
	}
	e.srv.syncAlt() // unchanged: nothing rebinds
	if listens != 1 {
		t.Fatalf("listens %d", listens)
	}
	mu.Lock()
	nets = []platform.LANNet{lanNet("Cafe", "wifi", "192.168.1.20/24")}
	mu.Unlock()
	e.srv.syncAlt()
	if lanInfo(e) != nil {
		t.Fatal("still serving on an untrusted network")
	}
	mu.Lock()
	nets = []platform.LANNet{lanNet("Home", "wifi", "192.168.1.20/24")}
	mu.Unlock()
	e.srv.syncAlt()
	if ci := e.srv.connectInfo(); ci == nil || ci.LAN.Pin != pin || fw != 1 {
		t.Fatalf("back home: %+v fw=%d", ci, fw)
	}
	// the dashboard view
	w := e.req("GET", "/api/connections", local, "session", "")
	var st altState
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil || !st.LAN.Active || !st.LAN.Trusted || st.LAN.Network != "Home" || st.LAN.Label != "" || st.BT.Active {
		t.Fatalf("connections: %d %s", w.Code, w.Body)
	}
	// status tells paired devices
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	w = e.viaReq(viaLAN, "GET", "/api/status", lanPhone, tok, "")
	var s model.Status
	if json.Unmarshal(w.Body.Bytes(), &s) != nil || s.Connect == nil || s.Connect.LAN.Pin != pin {
		t.Fatalf("status: %s", w.Body)
	}
}

// A wired network Windows keys on its GUID keeps that key for "Trust this network" but reads as its adapter.
func TestConnectionsLabelHidesGUID(t *testing.T) {
	guid := "Ethernet {45DFB452-CDC7-11EC-AE03-806E6F6E6963}"
	n := lanNet(guid, "ethernet", "192.168.1.20/24")
	n.Adapter = "Ethernet 2"
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.LANNets = func() []platform.LANNet { return []platform.LANNet{n} }
	})
	var st altState
	if w := e.req("GET", "/api/connections", local, "session", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil ||
		st.LAN.Network != guid || st.LAN.Label != "Ethernet 2" {
		t.Fatalf("connections: %s", w.Body)
	}
}

// gwNet is a macOS / Linux adapter named after its gateway (platform/langw.go).
func gwNet(label, mac, prefix string) platform.LANNet {
	hw, _ := net.ParseMAC(mac)
	p := netip.MustParsePrefix(prefix)
	name := platform.GatewayNetworkName(label, hw, p)
	return platform.LANNet{Name: name, Key: platform.NetworkKey(name), Type: "wifi", Addrs: []netip.Prefix{p}}
}

// On macOS / Linux a network is trusted by its gateway identity: the SSID label may come and go, the same SSID on
// another router is another network, and an interface name stored before 4.9 (en0, wlan0) trusts nothing. The
// dashboard sees those old entries and "Trust this network" replaces them (PROTOCOL 20.1).
func TestGatewayNetworkTrust(t *testing.T) {
	home := gwNet("Home", "3c:84:6a:12:34:56", "192.168.1.20/24")
	if !TrustedLAN([]string{home.Name}, home) || !TrustedLAN([]string{home.Key}, gwNet("", "3c:84:6a:12:34:56", "192.168.1.20/24")) ||
		!TrustedLAN([]string{"gw 3c:84:6a:12:34:56 · 192.168.1.0/24"}, gwNet("Home 5G", "3c:84:6a:12:34:56", "192.168.1.7/24")) {
		t.Fatal("same gateway, any label")
	}
	for _, n := range []platform.LANNet{
		gwNet("Home", "de:ad:be:ef:00:01", "192.168.1.20/24"), // café / evil twin with the home SSID
		gwNet("Home", "3c:84:6a:12:34:56", "10.0.0.20/24"),    // same MAC, another subnet
	} {
		if TrustedLAN([]string{home.Name, "en0"}, n) {
			t.Errorf("trusted %q", n.Name)
		}
	}
	if TrustedLAN([]string{"wlan0"}, gwNet("wlan0", "3c:84:6a:12:34:56", "192.168.1.20/24")) {
		t.Error("an SSID equal to an old interface entry")
	}
	if !TrustedLAN([]string{"Home"}, platform.LANNet{Name: "Home"}) || TrustedLAN([]string{"Home · " + home.Key}, platform.LANNet{Name: "Home"}) {
		t.Error("Windows names: exact only")
	}
	if got := legacyNetworks([]string{"en0", home.Name, "wlan0"}); !slices.Equal(got, []string{"en0", "wlan0"}) {
		t.Errorf("legacy %q", got)
	}
	// migrateEthernet never moves "Ethernet" onto a gateway-named network
	if got, ok := migrateEthernet([]string{"Ethernet"}, []platform.LANNet{{Name: home.Name, Key: home.Key, Type: "ethernet"}}); ok {
		t.Errorf("migrated onto %q", got)
	}

	// upgrade: "en0" was trusted; the listener stays off until the user trusts the current network again
	var mu sync.Mutex
	nets := []platform.LANNet{home}
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.LANNets = lanNets(&mu, &nets)
		o.LANFirewall = func(int) error { return nil }
		o.Listen = func(string, string) (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }
	})
	defer e.srv.stopAlt(context.Background())
	e.cfg.Update(func(c *config.Config) error {
		c.LAN = config.LAN{Enabled: true, Port: 17801, Networks: []string{"en0"}}
		return nil
	})
	e.srv.syncAlt()
	if lanInfo(e) != nil || e.srv.alt.lanErr != "not on a trusted network" {
		t.Fatalf("serving on an interface-name entry: %q", e.srv.alt.lanErr)
	}
	conns := func() altState {
		t.Helper()
		var st altState
		if w := e.req("GET", "/api/connections", local, "session", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil {
			t.Fatalf("connections: %d %s", w.Code, w.Body)
		}
		return st
	}
	if st := conns(); st.LAN.Trusted || st.LAN.Network != home.Name || !slices.Equal(st.LAN.Legacy, []string{"en0"}) {
		t.Fatalf("before: %+v", st.LAN)
	}
	// what the dashboard's "Trust this network" sends: the old entries out, the current network in
	if w := e.req("PUT", "/api/config", local, "session", `{"lan":{"enabled":true,"port":17801,"networks":["`+home.Name+`"]}}`); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
	e.srv.syncAlt()
	if lanInfo(e) == nil {
		t.Fatal("not serving on the trusted network")
	}
	if st := conns(); !st.LAN.Trusted || st.LAN.Legacy != nil {
		t.Fatalf("after: %+v", st.LAN)
	}
	// later macOS hides the SSID (no location access): the same network, still trusted
	mu.Lock()
	nets = []platform.LANNet{gwNet("", "3c:84:6a:12:34:56", "192.168.1.20/24")}
	mu.Unlock()
	e.srv.syncAlt()
	if lanInfo(e) == nil {
		t.Fatal("label change dropped trust")
	}
	// the café with the same SSID: off
	mu.Lock()
	nets = []platform.LANNet{gwNet("Home", "de:ad:be:ef:00:01", "192.168.1.20/24")}
	mu.Unlock()
	e.srv.syncAlt()
	if lanInfo(e) != nil {
		t.Fatal("serving at the café")
	}
}

func TestLANFirewallDeclinedAsksOnce(t *testing.T) {
	fw := 0
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.LANNets = func() []platform.LANNet { return []platform.LANNet{lanNet("Home", "wifi", "192.168.1.20/24")} }
		o.LANFirewall = func(int) error { fw++; return errors.New("UAC declined") }
	})
	e.cfg.Update(func(c *config.Config) error {
		c.LAN = config.LAN{Enabled: true, Port: 17801, AnyNetwork: true}
		return nil
	})
	for range 3 {
		e.srv.syncAlt()
	}
	if fw != 1 || lanInfo(e) != nil || !strings.Contains(e.srv.alt.lanErr, "UAC") {
		t.Fatalf("fw=%d err=%q", fw, e.srv.alt.lanErr)
	}
}
