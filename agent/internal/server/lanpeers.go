// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
)

// PC ↔ PC over the home network (PROTOCOL 20.1b). Both ends are pinned: each PC record carries the other PC's
// certificate pin, checked when this PC connects to it (server certificate) and when it connects here (client
// certificate, gate.go pcOnLAN). Pins come from home network pairing (the connection itself) or from a status
// polled over Tailscale, never from a home network answer alone.

const (
	lanCheckLen   = 8                       // characters of pin check after the code typed on another PC
	lanAskWait    = 1200 * time.Millisecond // how long a discovery question waits for answers
	lanMaxAnswers = 16                      // answers kept per question (a flood of spoofed ones can't grow memory)
	lanPeerTTL    = 3 * time.Minute         // a discovery answer stays usable this long (rounds run every 30 s)
	pinLen        = 43                      // base64url SHA-256 without padding
)

var errPinMismatch = errors.New("that PC's key doesn't match the one it was paired with")

// lanDial opens the TCP connection of a home network request to another PC (a var for tests).
var lanDial = (&net.Dialer{Timeout: 3 * time.Second}).DialContext

// lanPeers are the paired PCs discovery found on the home network, by address, and one HTTPS transport per pin.
type lanPeers struct {
	mu  sync.Mutex
	at  map[netip.Addr]lanFound
	tr  map[string]*http.Transport
	ask func(ctx context.Context, wait time.Duration) []lanAnswer // lanQuery unless a test replaces it
}

// lanAsk is a discovery question (lanQuery).
func (s *Server) lanAsk(ctx context.Context, wait time.Duration) []lanAnswer {
	if s.lp.ask != nil {
		return s.lp.ask(ctx, wait)
	}
	return s.lanQuery(ctx, wait)
}

type lanFound struct {
	id   string
	port int
	at   time.Time
}

// lanCheck is the pin check shown after the pairing code for another PC: 8 Crockford base32 characters (40 bits) of
// SHA-256("orbit-pc-pair" ‖ code ‖ pin). It depends on the code, so no key can be ground in advance to match it,
// and it is never sent: the PC typing it compares it with each answer's pin itself.
func lanCheck(code, pin string) string {
	sum := sha256.Sum256([]byte("orbit-pc-pair\x00" + code + "\x00" + pin))
	v := uint64(sum[0])<<32 | uint64(sum[1])<<24 | uint64(sum[2])<<16 | uint64(sum[3])<<8 | uint64(sum[4])
	out := make([]byte, lanCheckLen)
	for i := lanCheckLen - 1; i >= 0; i-- {
		out[i] = auth.CodeAlphabet[v&31]
		v >>= 5
	}
	return string(out)
}

// lanCode is how the pairing dialog shows the code for another PC: ABCD-EFGH-JKMN-PQRS.
func lanCode(code, pin string) string {
	c := lanCheck(code, pin)
	return code[:4] + "-" + code[4:] + "-" + c[:4] + "-" + c[4:]
}

// tlsPeerPin is the pin of the client certificate a home network connection presented ("" = none).
func tlsPeerPin(r *http.Request) string {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return ""
	}
	return CertPin(r.TLS.PeerCertificates[0].Raw)
}

// pcOnLAN: a PC's token over the home network counts only on a connection that presented the certificate pinned for
// that PC, from a trusted adapter's subnet (PROTOCOL 20.1b).
func (s *Server) pcOnLAN(r *http.Request, d config.Device, ip netip.Addr) bool {
	pin := tlsPeerPin(r)
	return d.Pin != "" && pin != "" && subtle.ConstantTimeCompare([]byte(pin), []byte(d.Pin)) == 1 && s.inTrustedSubnet(ip)
}

// inTrustedSubnet: the home network transport runs and ip is a private address in one of its trusted adapters'
// subnets.
func (s *Server) inTrustedSubnet(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if !lanSource(ip) {
		return false
	}
	s.alt.mu.Lock()
	defer s.alt.mu.Unlock()
	return s.alt.lan != nil && slices.ContainsFunc(s.alt.lanNets, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// lanAnswer is one answer to a discovery question.
type lanAnswer struct {
	ID, Pin string
	Port    int
	Addr    netip.Addr
}

// lanQuery asks the home network for Orbit PCs: a {"orbit":"discover"} broadcast from each trusted adapter of this
// PC, only while the home network transport runs (so never on an untrusted or unidentified network). It returns the
// well-formed answers that came from a trusted adapter's subnet within wait, this PC's own left out. Anyone on the
// network can answer anything here: callers keep an answer only for a pin they already hold or the user typed.
func (s *Server) lanQuery(ctx context.Context, wait time.Duration) []lanAnswer {
	s.alt.mu.Lock()
	on, ips, nets, port := s.alt.lan != nil, slices.Clone(s.alt.lanIPs), slices.Clone(s.alt.lanNets), s.alt.lanPort
	s.alt.mu.Unlock()
	if !on || s.opt.Demo {
		return nil
	}
	deadline := time.Now().Add(wait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	self := s.cfg.ID()
	q, _ := json.Marshal(map[string]any{"orbit": "discover", "v": 1})
	var (
		mu  sync.Mutex
		out []lanAnswer
		wg  sync.WaitGroup
	)
	for _, ip := range ips {
		if !ip.Is4() {
			continue
		}
		pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip.AsSlice()})
		if err != nil {
			logf("home network: discovery from %s: %v", ip, err)
			continue
		}
		pc.SetDeadline(deadline)
		dsts := []netip.Addr{netip.AddrFrom4([4]byte{255, 255, 255, 255})}
		for _, p := range nets {
			if p.Contains(ip) {
				dsts = append(dsts, broadcastOf(p))
			}
		}
		for _, d := range dsts {
			pc.WriteToUDP(q, &net.UDPAddr{IP: d.AsSlice(), Port: port})
		}
		wg.Go(func() {
			defer pc.Close()
			buf := make([]byte, 512)
			for {
				n, from, err := pc.ReadFromUDP(buf)
				if err != nil {
					return
				}
				src, _ := netip.AddrFromSlice(from.IP)
				src = src.Unmap()
				if !lanSource(src) || !slices.ContainsFunc(nets, func(p netip.Prefix) bool { return p.Contains(src) }) {
					continue
				}
				var a struct {
					Orbit string `json:"orbit"`
					ID    string `json:"id"`
					Port  int    `json:"port"`
					Pin   string `json:"pin"`
				}
				if json.Unmarshal(buf[:n], &a) != nil || a.Orbit != "here" || !validDeviceID(a.ID) || a.ID == self ||
					len(a.Pin) != pinLen || a.Port <= 0 || a.Port > 65535 {
					continue
				}
				ans := lanAnswer{ID: a.ID, Pin: a.Pin, Port: a.Port, Addr: src}
				mu.Lock()
				if len(out) < lanMaxAnswers && !slices.Contains(out, ans) {
					out = append(out, ans)
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return out
}

// broadcastOf is the directed broadcast address of an IPv4 subnet.
func broadcastOf(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As4()
	for i := p.Bits(); i < 32; i++ {
		a[i/8] |= 0x80 >> (i % 8)
	}
	return netip.AddrFrom4(a)
}

// lanAgents is the registry's home network discovery (every round, 30 s): the paired PCs whose answer carried the
// pin stored for them. Another device answering with a PC's id and pin from its own address gets nothing: the TLS
// connection to it fails on the pin before any token is sent.
func (s *Server) lanAgents(ctx context.Context) []registry.LANAgent {
	want := map[string]config.Device{}
	for _, d := range s.cfg.Get().Devices {
		if d.Agent() && d.Pin != "" && d.OutToken != "" {
			want[d.ID] = d
		}
	}
	if len(want) == 0 {
		return nil
	}
	ans := s.lanAsk(ctx, lanAskWait)
	now := s.opt.Now()
	var out []registry.LANAgent
	s.lp.mu.Lock()
	defer s.lp.mu.Unlock()
	if s.lp.at == nil {
		s.lp.at = map[netip.Addr]lanFound{}
	}
	for addr, p := range s.lp.at {
		if now.Sub(p.at) > lanPeerTTL {
			delete(s.lp.at, addr)
		}
	}
	for _, a := range ans {
		d, ok := want[a.ID]
		if !ok || subtle.ConstantTimeCompare([]byte(a.Pin), []byte(d.Pin)) != 1 || len(s.lp.at) >= 4*lanMaxAnswers {
			continue
		}
		s.lp.at[a.Addr] = lanFound{id: a.ID, port: a.Port, at: now}
		out = append(out, registry.LANAgent{ID: d.ID, Name: d.Name, Kind: d.Kind, Host: a.Addr.String(), Port: a.Port})
	}
	return out
}

// lanPeerAt is the paired PC discovery found at host, while host is in a trusted adapter's subnet.
func (s *Server) lanPeerAt(host string) (config.Device, int, bool) {
	ip, err := netip.ParseAddr(host)
	if err != nil || !s.inTrustedSubnet(ip) {
		return config.Device{}, 0, false
	}
	s.lp.mu.Lock()
	p, ok := s.lp.at[ip.Unmap().WithZone("")]
	s.lp.mu.Unlock()
	if !ok || s.opt.Now().Sub(p.at) > lanPeerTTL {
		return config.Device{}, 0, false
	}
	d, ok := s.cfg.Get().Device(p.id)
	if !ok || !d.Agent() || d.Pin == "" || d.OutToken == "" {
		return config.Device{}, 0, false
	}
	return d, p.port, true
}

// lanRoundTrip sends req to the paired PC that discovery found at its host: HTTPS to that PC's pinned certificate,
// this PC's certificate as client certificate, and the token only on that connection (the transport sends nothing
// before the handshake, which fails on any other key). handled false: host isn't such a PC (the Tailscale path
// decides; it never sends a token to a home network address).
func (s *Server) lanRoundTrip(req *http.Request) (resp *http.Response, handled bool, err error) {
	d, port, ok := s.lanPeerAt(req.URL.Hostname())
	if !ok {
		return nil, false, nil
	}
	tok, ok := s.unprotect(d.OutToken)
	if !ok {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, true, errNotPaired
	}
	r2 := req.Clone(req.Context())
	r2.URL.Scheme, r2.URL.Host, r2.Host = "https", net.JoinHostPort(req.URL.Hostname(), strconv.Itoa(port)), ""
	r2.Header.Set("Authorization", "Bearer "+tok)
	resp, err = s.lanTransport(d.Pin).RoundTrip(r2)
	return resp, true, err
}

// lanTransport is the HTTPS transport to the PC with that pin (one per pin, so kept-alive connections are reused).
func (s *Server) lanTransport(pin string) *http.Transport {
	s.lp.mu.Lock()
	defer s.lp.mu.Unlock()
	if t := s.lp.tr[pin]; t != nil {
		return t
	}
	if s.lp.tr == nil || len(s.lp.tr) >= config.MaxDevices {
		for _, t := range s.lp.tr {
			t.CloseIdleConnections()
		}
		s.lp.tr = map[string]*http.Transport{}
	}
	t := &http.Transport{Proxy: nil, DialContext: lanDial,
		TLSClientConfig: s.lanClientTLS(pin), TLSHandshakeTimeout: 5 * time.Second, MaxIdleConnsPerHost: 2,
		// at most 4 connections to a PC at a time, under its limit of 6 per address (connLimit): requests wait for
		// a free connection instead of opening more. Two can be streams that stay open (the shared mouse's link,
		// that PC's sound played here), which leaves two for everything else.
		MaxConnsPerHost: 4, IdleConnTimeout: 90 * time.Second}
	s.lp.tr[pin] = t
	return t
}

// lanClientTLS: TLS 1.3 only; the server must hold the key of pin (no CA or host name: the pin is the check, as for
// phones, PROTOCOL 20.1); this PC answers a certificate request with its own home network certificate.
func (s *Server) lanClientTLS(pin string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"},
		InsecureSkipVerify: true, // replaced by VerifyConnection below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || subtle.ConstantTimeCompare([]byte(CertPin(cs.PeerCertificates[0].Raw)), []byte(pin)) != 1 {
				return errPinMismatch
			}
			return nil
		},
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			s.alt.mu.Lock()
			defer s.alt.mu.Unlock()
			if s.alt.cert != nil {
				return s.alt.cert, nil
			}
			return &tls.Certificate{}, nil // none yet: the other PC then refuses our token
		}}
}

// learnPin stores the home network pin a paired PC reported in a status polled over Tailscale. That answer came from
// the node the PC was paired on (the token went only there), so the two PCs can then also reach each other over the
// home network (PROTOCOL 20.1b). A pin is never learnt or changed from a home network answer.
func (s *Server) learnPin(ctx context.Context, host string, st model.Status) {
	if st.Connect == nil || st.Connect.LAN == nil || len(st.Connect.LAN.Pin) != pinLen {
		return
	}
	pin := st.Connect.LAN.Pin
	d, ok := s.cfg.Get().Device(st.ID)
	if !ok || !d.Agent() || d.NodeID == "" || d.Pin == pin {
		return
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !IsTailscale(ip) {
		return
	}
	idn, err := s.gate.Lookup(ctx, ip)
	if err != nil || idn == nil || idn.NodeID != d.NodeID {
		return
	}
	s.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == d.ID && c.Devices[i].NodeID == idn.NodeID {
				c.Devices[i].Pin = pin
			}
		}
		return nil
	})
	logf("pairing: %s can also be reached over the home network", d.Name)
}

// pairAgentLAN pairs with the PC on the home network whose dialog shows typed: its 8-character code plus the pin
// check (lanCheck). Only an answer whose pin matches the check is contacted, over TLS pinned to that pin and with
// this PC's certificate, so the code never reaches another key and the other PC pins this one from the connection.
func (s *Server) pairAgentLAN(w http.ResponseWriter, r *http.Request, typed string) {
	code := auth.NormalizeCode(typed)
	if len(code) != auth.CodeLen+lanCheckLen || strings.Trim(code, auth.CodeAlphabet) != "" {
		writeErr(w, http.StatusBadRequest, "type all 16 characters shown on the other PC, like ABCD-EFGH-JKMN-PQRS")
		return
	}
	one, check := code[:auth.CodeLen], code[auth.CodeLen:]
	s.alt.mu.Lock()
	on := s.alt.lan != nil
	s.alt.mu.Unlock()
	if !on {
		writeErr(w, http.StatusConflict, "this PC isn't on a trusted home network: trust it in Settings → Connections first")
		return
	}
	var match []lanAnswer
	for _, a := range s.lanAsk(r.Context(), lanAskWait) {
		if subtle.ConstantTimeCompare([]byte(lanCheck(one, a.Pin)), []byte(check)) == 1 {
			match = append(match, a)
		}
	}
	if len(match) == 0 {
		writeErr(w, http.StatusNotFound, "no PC on this network shows that code: check it, and that the other PC is on a trusted home network too")
		return
	}
	if slices.ContainsFunc(match, func(a lanAnswer) bool { return a.ID != match[0].ID || a.Pin != match[0].Pin }) {
		writeErr(w, http.StatusConflict, "more than one device answered for that code: make a new code and try again")
		return
	}
	cfg := s.cfg.Get()
	if s.idTaken(cfg, match[0].ID, "pc", nil) {
		writeErr(w, http.StatusConflict, "a PC paired over Tailscale already uses that id: remove it first")
		return
	}
	mine := auth.NewToken()
	body, _ := json.Marshal(pairRequest{Code: one, ID: cfg.ID, Name: cfg.Name, Kind: cfg.Kind, OS: runtime.GOOS, Token: mine,
		Port: s.opt.Port})
	client := &http.Client{Transport: s.lanTransport(match[0].Pin), CheckRedirect: noRedirects}
	var resp *http.Response
	var err error
	for _, a := range match { // one PC on two adapters answers twice
		ctx, cancel := context.WithTimeout(r.Context(), pairTimeout)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+net.JoinHostPort(a.Addr.String(), strconv.Itoa(a.Port))+"/api/pair",
			bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if resp, err = client.Do(req); err == nil {
			break
		}
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, "couldn't reach that PC over the home network")
		return
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		json.Unmarshal(data, &e)
		code := http.StatusBadGateway
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusForbidden {
			code = resp.StatusCode
		}
		writeErr(w, code, "the other PC: "+nonEmpty(platform.CleanDisplay(e.Error, 200), fmt.Sprintf("HTTP %d", resp.StatusCode)))
		return
	}
	var pr pairResponse
	if json.Unmarshal(data, &pr) != nil || pr.AgentID != match[0].ID || !validToken(pr.Token) || !validDeviceID(pr.AgentID) {
		writeErr(w, http.StatusBadGateway, "the other PC: "+errBadPairing.Error())
		return
	}
	enc, err := s.protect(pr.Token)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't store the pairing: "+err.Error())
		return
	}
	name := platform.CleanDisplay(pr.AgentName, maxDeviceLen)
	if !validName(name) {
		name = "PC"
	}
	kind := pr.AgentKind // a laptop is a computer like a PC for everything (auth.IsPC); an older agent says nothing
	if !auth.IsPC(kind) {
		kind = "pc"
	}
	dev := config.Device{ID: pr.AgentID, Name: name, Kind: kind, Pin: match[0].Pin, TokenHash: auth.HashToken(mine),
		OutToken: enc, Perms: auth.DefaultPerms(kind), PairedAt: s.opt.Now().UTC(), Port: model.DefaultPort}
	if err := s.storeDevice(dev); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	s.lp.mu.Lock()
	if s.lp.at == nil {
		s.lp.at = map[netip.Addr]lanFound{}
	}
	for _, a := range match {
		s.lp.at[a.Addr] = lanFound{id: a.ID, port: a.Port, at: s.opt.Now()}
	}
	s.lp.mu.Unlock()
	logf("paired with agent %s over the home network", dev.Name)
	if s.reg != nil {
		go s.reg.RefreshNow(context.Background())
	}
	writeJSON(w, http.StatusOK, s.view(dev))
}
