// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

// PC ↔ PC over the home network (PROTOCOL 20.1b), with real TLS sockets on loopback: each test PC's home network
// listener is the one syncLAN builds; srcListener makes its connections look like they come from a home network
// address, and lanDial maps the home network addresses to the loopback ports.

// srcListener reports every accepted connection as coming from *src.
type srcListener struct {
	net.Listener
	src *atomic.Pointer[string]
}

func (l srcListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return srcConn{Conn: c, src: *l.src.Load()}, nil
}

type srcConn struct {
	net.Conn
	src string
}

func (c srcConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.ParseIP(c.src), Port: 50000} }

// lanPC is a test PC on the home network "Home" at ip.
type lanPC struct {
	*env
	ip   string
	addr string                 // its home network listener on loopback
	src  atomic.Pointer[string] // the address its listener sees connections come from
}

func newLanPC(t *testing.T, id, name, prefix string) *lanPC {
	t.Helper()
	p := &lanPC{ip: strings.Split(prefix, "/")[0]}
	none := "192.168.1.99"
	p.src.Store(&none)
	p.env = newEnv(t, func(o *Options, _ *registry.Options) {
		o.LANNets = func() []platform.LANNet { return []platform.LANNet{lanNet("Home", "wifi", prefix)} }
		o.LANFirewall = func(int) error { return nil }
		o.Listen = func(string, string) (net.Listener, error) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			p.addr = ln.Addr().String()
			return srcListener{Listener: ln, src: &p.src}, nil
		}
		o.ListenRFCOMM = func(string, string) (net.Listener, error) { return nil, errors.New("no Bluetooth adapter") }
	})
	p.cfg.Update(func(c *config.Config) error {
		c.ID, c.Name, c.Devices = id, name, nil
		c.LAN = config.LAN{Enabled: true, Port: 17801, Networks: []string{"Home"}}
		return nil
	})
	p.srv.syncAlt()
	if p.addr == "" || p.srv.alt.pin == "" {
		t.Fatal("home network listener didn't start")
	}
	t.Cleanup(func() { p.srv.stopAlt(context.Background()) })
	return p
}

func (p *lanPC) from(ip string) { p.src.Store(&ip) }

func (p *lanPC) answer() lanAnswer {
	return lanAnswer{ID: p.cfg.ID(), Pin: p.srv.alt.pin, Port: 17801, Addr: netip.MustParseAddr(p.ip)}
}

// dialMap makes lanDial reach the test PCs' listeners at their home network addresses.
func dialMap(t *testing.T, m map[string]string) {
	old := lanDial
	lanDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if to, ok := m[addr]; ok {
			return (&net.Dialer{}).DialContext(ctx, network, to)
		}
		return nil, errors.New("unreachable: " + addr)
	}
	t.Cleanup(func() { lanDial = old })
}

func selfCert(t *testing.T) tls.Certificate {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "attacker"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
}

// lanGet is a request from an attacker's own TLS client to addr (any server key accepted), with cert (nil = none).
func lanGet(t *testing.T, addr string, cert *tls.Certificate, tok, path string) int {
	t.Helper()
	cfg := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}
	if cert != nil {
		cfg.Certificates = []tls.Certificate{*cert}
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 5 * time.Second}
	req, _ := http.NewRequest("GET", "https://"+addr+path, nil)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func pairCodes(t *testing.T, p *lanPC) (code, lan string) {
	t.Helper()
	w := p.req("POST", "/api/pair/code", local, "session", "")
	var c struct{ Code, LanCode string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &c) != nil || len(c.Code) != 8 || len(c.LanCode) != 19 {
		t.Fatalf("code: %d %s", w.Code, w.Body)
	}
	return c.Code, c.LanCode
}

func TestLANCheck(t *testing.T) {
	pin := strings.Repeat("a", pinLen)
	c := lanCheck("ABCDEFGH", pin)
	if len(c) != lanCheckLen || strings.Trim(c, auth.CodeAlphabet) != "" || c != lanCheck("ABCDEFGH", pin) {
		t.Fatalf("check %q", c)
	}
	if c == lanCheck("ABCDEFGJ", pin) || c == lanCheck("ABCDEFGH", strings.Repeat("b", pinLen)) {
		t.Fatal("the check must depend on the code and the pin")
	}
	if got := lanCode("ABCDEFGH", pin); got != "ABCD-EFGH-"+c[:4]+"-"+c[4:] {
		t.Fatal(got)
	}
	if got := broadcastOf(netip.MustParsePrefix("192.168.77.10/24")); got.String() != "192.168.77.255" {
		t.Fatal(got)
	}
}

// Two PCs with no Tailscale pair over the home network with the 16-character code and then reach each other with
// both ends pinned. A spoofed discovery answer is never sent the code.
func TestPCPairAndTalkOverLAN(t *testing.T) {
	a := newLanPC(t, "pcA", "Desk", "192.168.1.20/24")
	b := newLanPC(t, "pcB", "Laptop", "192.168.1.30/24")
	// the attacker answers discovery as Desk (its id and pin are public) from its own address, with its own key
	evil := selfCert(t)
	var evilHits atomic.Int32
	ln, err := tls.Listen("tcp4", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{evil}, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { evilHits.Add(1) }))
	t.Cleanup(func() { ln.Close() })
	dialMap(t, map[string]string{"192.168.1.20:17801": a.addr, "192.168.1.30:17801": b.addr, "192.168.1.66:17801": ln.Addr().String()})

	code, lan := pairCodes(t, a)
	if !strings.HasPrefix(lan, code[:4]+"-"+code[4:]+"-") {
		t.Fatalf("lan code %q for %q", lan, code)
	}
	spoof := lanAnswer{ID: "pcA", Pin: a.srv.alt.pin, Port: 17801, Addr: netip.MustParseAddr("192.168.1.66")}
	own := lanAnswer{ID: "pcA", Pin: CertPin(evil.Certificate[0]), Port: 17801, Addr: netip.MustParseAddr("192.168.1.66")}
	pairAgent := func() int {
		return b.req("POST", "/api/pair/agent", local, "session", `{"code":"`+strings.ToLower(lan)+`"}`).Code
	}
	// its own key: the check doesn't match, nobody is contacted
	b.srv.lp.ask = func(context.Context, time.Duration) []lanAnswer { return []lanAnswer{own} }
	if c := pairAgent(); c != 404 || evilHits.Load() != 0 {
		t.Fatalf("own key: %d, %d requests reached it", c, evilHits.Load())
	}
	// Desk's pin from its address: the TLS pin check fails before anything is sent
	b.srv.lp.ask = func(context.Context, time.Duration) []lanAnswer { return []lanAnswer{spoof} }
	if c := pairAgent(); c != 502 || evilHits.Load() != 0 {
		t.Fatalf("spoofed answer: %d, %d requests reached it", c, evilHits.Load())
	}
	// two different keys both matching can't happen by chance: refused
	if c := b.req("POST", "/api/pair/agent", local, "session", `{"code":"`+code+`"}`).Code; c != 400 {
		t.Fatalf("8-character code without an id: %d", c)
	}
	// the real answer (and the attacker's own-key one beside it)
	a.from(b.ip)
	b.srv.lp.ask = func(context.Context, time.Duration) []lanAnswer { return []lanAnswer{own, a.answer()} }
	if w := b.req("POST", "/api/pair/agent", local, "session", `{"code":"`+lan+`"}`); w.Code != 200 {
		t.Fatalf("pair: %d %s", w.Code, w.Body)
	}
	da, _ := b.cfg.Get().Device("pcA")
	db, _ := a.cfg.Get().Device("pcB")
	if da.Pin != a.srv.alt.pin || da.OutToken == "" || da.NodeID != "" || db.Pin != b.srv.alt.pin || db.Kind != "pc" || db.NodeID != "" {
		t.Fatalf("records: B has %+v, A has %+v", da, db)
	}
	// replayed code: single use
	a.from("192.168.1.66")
	if w := a.viaReq(viaLAN, "POST", "/api/pair", "192.168.1.66:1", "", pairBody(code, "android-evil", "phone")); w.Code != 401 {
		t.Fatalf("replayed code: %d", w.Code)
	}

	// B → A: status through the agent transport
	get := func(p *lanPC, url string) (int, error) {
		req, _ := http.NewRequest("GET", url, nil)
		resp, err := p.srv.opt.Client.Do(req)
		if err != nil {
			return 0, err
		}
		defer resp.Body.Close()
		var st model.Status
		if resp.StatusCode == 200 && (json.NewDecoder(resp.Body).Decode(&st) != nil || st.ID == "") {
			return 0, errors.New("bad status")
		}
		return resp.StatusCode, nil
	}
	a.from(b.ip)
	if c, err := get(b, "http://192.168.1.20:17801/api/status"); c != 200 {
		t.Fatalf("B → A: %d %v", c, err)
	}
	// A → B: A finds B by discovery (its pin), then reaches it
	a.srv.lp.ask = func(context.Context, time.Duration) []lanAnswer { return []lanAnswer{b.answer()} }
	if found := a.srv.lanAgents(context.Background()); len(found) != 1 || found[0].ID != "pcB" || found[0].Host != b.ip {
		t.Fatalf("A found %+v", found)
	}
	b.from(a.ip)
	if c, err := get(a, "http://192.168.1.30:17801/api/status"); c != 200 {
		t.Fatalf("A → B: %d %v", c, err)
	}
	// a spoofed discovery answer with B's id but another pin is ignored
	a.srv.lp.ask = func(context.Context, time.Duration) []lanAnswer {
		return []lanAnswer{{ID: "pcB", Pin: CertPin(evil.Certificate[0]), Port: 17801, Addr: netip.MustParseAddr("192.168.1.66")}}
	}
	if found := a.srv.lanAgents(context.Background()); len(found) != 0 {
		t.Fatalf("spoofed pin accepted: %+v", found)
	}
	if _, err := get(a, "http://192.168.1.66:17801/api/status"); !errors.Is(err, errNotPaired) || evilHits.Load() != 0 {
		t.Fatalf("token sent to an unknown address: %v, hits %d", err, evilHits.Load())
	}

	// B's token on A's listener: only with B's certificate, from the trusted subnet
	tokB := stolenToken(t, b, "pcA")
	bCert := b.srv.alt.cert
	for _, c := range []struct {
		name, src string
		cert      *tls.Certificate
		want      int
	}{
		{"B's certificate", b.ip, bCert, 200},
		{"no certificate", b.ip, nil, 401},
		{"another key", b.ip, &evil, 401},
		{"untrusted subnet", "10.9.9.9", bCert, 401},
		{"public source", "8.8.8.8", bCert, -1},
	} {
		a.from(c.src)
		if c.want < 0 {
			if _, err := tryGet(a.addr, c.cert, tokB, "/api/status"); err == nil {
				t.Errorf("%s: answered", c.name)
			}
			continue
		}
		if got := lanGet(t, a.addr, c.cert, tokB, "/api/status"); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	// wrong pin: B's record of A says another key; nothing is sent
	a.from(b.ip)
	b.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			c.Devices[i].Pin = CertPin(evil.Certificate[0])
		}
		return nil
	})
	if _, err := get(b, "http://192.168.1.20:17801/api/status"); err == nil || !strings.Contains(err.Error(), errPinMismatch.Error()) {
		t.Fatalf("wrong pin: %v", err)
	}
}

// stolenToken is the token p holds for the PC with id (what malware on p could copy).
func stolenToken(t *testing.T, p *lanPC, id string) string {
	t.Helper()
	d, _ := p.cfg.Get().Device(id)
	tok, ok := p.srv.unprotect(d.OutToken)
	if !ok {
		t.Fatal("no token")
	}
	return tok
}

func tryGet(addr string, cert *tls.Certificate, tok, path string) (int, error) {
	cfg := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}
	if cert != nil {
		cfg.Certificates = []tls.Certificate{*cert}
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 3 * time.Second}
	req, _ := http.NewRequest("GET", "https://"+addr+path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

// A paired phone over the home network can't use PC-only routes; a PC token without its pinned certificate opens
// nothing there; a PC record with no pin (paired over Tailscale before it had one) is refused on the home network.
func TestLANPCOnlyAndPins(t *testing.T) {
	e := newEnv(t, nil)
	tok := e.pair(t, "android-1", "phone", "100.64.5.5")
	if w := e.viaReq(viaLAN, "GET", "/api/vault/sync/manifest", lanPhone, tok, ""); w.Code != 403 && w.Code != 404 {
		t.Fatalf("phone on a PC-only route: %d %s", w.Code, w.Body)
	}
	if w := e.viaReq(viaLAN, "GET", "/api/status", lanPhone, testKey, ""); w.Code != 401 {
		t.Fatalf("PC token without a pin: %d", w.Code)
	}
	if w := e.viaReq(viaBT, "GET", "/api/status", btPhone, testKey, ""); w.Code != 401 {
		t.Fatalf("PC token over Bluetooth: %d", w.Code)
	}
}

// A pin is learnt from a status that came over Tailscale from the node the PC was paired on, never otherwise.
func TestLearnPin(t *testing.T) {
	e := newEnv(t, nil)
	pin := strings.Repeat("p", pinLen)
	st := model.Status{ID: "peer1", Connect: &model.Connect{LAN: &model.ConnectLAN{On: true, Pin: pin}}}
	pinOf := func() string { d, _ := e.cfg.Get().Device("peer1"); return d.Pin }
	e.srv.learnPin(context.Background(), "192.168.1.5", st) // not Tailscale
	e.srv.learnPin(context.Background(), "100.64.9.9", st)  // another node
	if pinOf() != "" {
		t.Fatal("pin learnt from the wrong place")
	}
	e.srv.learnPin(context.Background(), "100.64.1.2", st)
	if pinOf() != pin {
		t.Fatal("pin not learnt over Tailscale")
	}
}

// Setup asks "Is this your home network?" when there is no Tailscale, and only the click trusts it, only while the
// PC is still on that network (docs/ONBOARDING.md, PROTOCOL 20.1).
func TestSetupAsksHomeNetwork(t *testing.T) {
	home := "gw 3c:84:6a:12:34:56 · 192.168.1.0/24"
	cur := home
	var mu sync.Mutex
	e := newEnv(t, func(o *Options, _ *registry.Options) {
		o.TailscaleIPs = func() []netip.Addr { return nil }
		o.LANNets = func() []platform.LANNet {
			mu.Lock()
			defer mu.Unlock()
			return []platform.LANNet{lanNet(cur, "wifi", "192.168.1.20/24")}
		}
		o.LANFirewall = func(int) error { return nil }
		o.Listen = func(string, string) (net.Listener, error) { return net.Listen("tcp4", "127.0.0.1:0") }
	})
	defer e.srv.stopAlt(context.Background())
	e.cfg.Update(func(c *config.Config) error { c.LANAuto = true; return nil }) // the default (5.1)
	e.srv.syncAlt()
	if lanInfo(e) != nil || len(e.cfg.Get().LAN.Networks) != 0 {
		t.Fatal("a network was trusted without asking")
	}
	c := checksOf(t, e.req("GET", "/api/setup", local, "session", ""))["lan"]
	if c.Fix == nil || c.Fix.ID != "lan.trust."+netTag(home) || c.No == nil || c.No.ID != "lan.nothome."+netTag(home) ||
		c.Network != "this network" || !strings.Contains(c.Detail, "Is “this network” your home network?") || c.Optional {
		t.Fatalf("no question: %+v", c)
	}
	// the PC moved to another network before the click: nothing is trusted
	mu.Lock()
	cur = "gw 02:00:5e:00:00:09 · 10.0.0.0/24"
	mu.Unlock()
	if w := e.req("POST", "/api/setup/fix/"+c.Fix.ID, local, "session", "{}"); w.Code == 200 && strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("trusted a network it's no longer on: %s", w.Body)
	}
	if n := e.cfg.Get().LAN.Networks; len(n) != 0 {
		t.Fatalf("trusted %v", n)
	}
	// a device can't answer it
	if w := e.req("POST", "/api/setup/fix/"+c.Fix.ID, tsPeer, testKey, "{}"); w.Code != 403 {
		t.Fatalf("from a device: %d", w.Code)
	}
	mu.Lock()
	cur = home
	mu.Unlock()
	if w := e.req("POST", "/api/setup/fix/"+c.Fix.ID, local, "session", "{}"); !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("yes: %d %s", w.Code, w.Body)
	}
	if l := e.cfg.Get().LAN; !slices.Equal(l.Networks, []string{home}) || !l.Enabled {
		t.Fatalf("lan %+v", l)
	}
	e.srv.syncAlt()
	if lanInfo(e) == nil {
		t.Fatal("listener not up on the trusted network")
	}
	if c := checksOf(t, e.req("GET", "/api/setup", local, "session", ""))["lan"]; c.State != stOK {
		t.Fatalf("after yes: %+v", c)
	}
}

// "Everything on the home network" (lan.full) turns "ask" into "allow" for phones only: a PC on the home network
// keeps its table, as over Tailscale (PROTOCOL 20.1a: PC tokens never get full), so saved commands still ask.
func TestLANFullNotForPCs(t *testing.T) {
	a := newLanPC(t, "pcA", "Desk", "192.168.1.20/24")
	cert := selfCert(t)
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	pcTok, phoneTok := auth.NewToken(), auth.NewToken()
	a.cfg.Update(func(c *config.Config) error {
		c.LAN.Full = true
		c.Devices = append(c.Devices,
			config.Device{ID: "pcB", Name: "Laptop", Kind: "pc", TokenHash: auth.HashToken(pcTok), Perms: auth.DefaultPerms("pc"),
				Pin: CertPin(cert.Certificate[0])},
			config.Device{ID: "android-1", Name: "Phone", Kind: "phone", TokenHash: auth.HashToken(phoneTok), Perms: auth.DefaultPerms("phone")})
		return nil
	})
	peer := func(tok string, pc bool) *auth.Peer {
		r := httptest.NewRequest("GET", "https://192.168.1.20:17801/api/status", nil)
		r = r.WithContext(context.WithValue(r.Context(), viaKey{}, viaLAN))
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, net.Addr(&net.TCPAddr{IP: net.IPv4(192, 168, 1, 20), Port: 17801})))
		r.RemoteAddr = "192.168.1.30:40000"
		r.Header.Set("Authorization", "Bearer "+tok)
		if pc {
			r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
		}
		p, ok := a.srv.authenticate(httptest.NewRecorder(), r, false)
		if !ok {
			t.Fatal("not authenticated")
		}
		return p
	}
	if d := peer(pcTok, true).Can(auth.PermCommands); d != auth.Ask {
		t.Fatalf("PC on the home network with lan.full: commands %q, want ask", d)
	}
	if d := peer(phoneTok, false).Can(auth.PermScreenView); d != auth.Allow {
		t.Fatalf("phone on the home network with lan.full: screen_view %q, want allow", d)
	}
}

// A wired network keyed on its GUID never shows the GUID in the home networks list.
func TestHomeNetsShow(t *testing.T) {
	guid := "Ethernet {45DFB452-CDC7-11EC-AE03-806E6F6E6963}"
	got := homeNets(config.LAN{Networks: []string{"Home", guid}, Labels: map[string]string{"Home": "Flat"}}, nil)
	if len(got) != 2 || got[0].Show != "" || got[0].Label != "Flat" || got[1].Show != "Ethernet" || got[1].Current {
		t.Fatalf("homeNets = %+v", got)
	}
}
