// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Home network and Bluetooth transports (PROTOCOL 20). Both serve the same Handler; the connection's transport
// travels in the request context, and the gate then checks the device token without Tailscale WhoIs.

const (
	viaLAN = "lan"
	viaBT  = "bt"

	// BTService is the RFCOMM service UUID ("Orbit-BT-HTTPv01").
	BTService = "4f726269-742d-4254-2d48-545450763031"

	altEvery    = 10 * time.Second
	discoverMax = 512

	maxLANConns  = 64               // open home network connections at once
	maxLANPerIP  = 6                // of those, from one source address
	maxBTConns   = 8                // open Bluetooth connections at once
	maxBTPerPeer = 4                // of those, from one Bluetooth address
	maxBTUnauth  = 3                // of those, not yet authenticated (bonded but unpaired devices can't fill them)
	btRead       = time.Minute      // per request: ~100 kB/s carries a 2 MB Msg in 20 s; streams and
	btWrite      = 90 * time.Second // long polls lift these themselves (longTransfer, screen, mic, inbox ≤ 25 s)
	btIdle       = 2 * time.Minute  // an idle link closes; phones holding a warm link ping well within this

	// legacyEthernet is what trusted lists held for "any wired network" before wired networks were trusted by
	// their profile name (PROTOCOL 20.1).
	legacyEthernet = "Ethernet"
)

// unauthIdle: an idle home network connection that never authenticated is closed after this; unauthLife: one that
// hasn't authenticated this long after it was opened is closed whatever it is doing (vars for tests).
var unauthIdle, unauthLife = 15 * time.Second, 15 * time.Second

type viaKey struct{}

// viaOf is the transport a request came over: "" (loopback / Tailscale), viaLAN or viaBT.
func viaOf(r *http.Request) string { v, _ := r.Context().Value(viaKey{}).(string); return v }

// lanSource: home network requests must come from a private, non-Tailscale address.
func lanSource(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	return (ip.IsPrivate() || ip.IsLinkLocalUnicast()) && !IsTailscale(ip)
}

// TrustedNetwork reports whether a network name (Wi-Fi SSID, or the network profile name of a wired network) is
// on the list. Names compare case-sensitively, like SSIDs.
func TrustedNetwork(networks []string, current string) bool {
	return current != "" && !platform.GenericNetworkName(current) && slices.Contains(networks, current)
}

// TrustedLAN reports whether n's network is on the list: by its name, or on macOS / Linux by its gateway
// identity whatever label the entry carries (the SSID comes and goes with macOS location access). An entry
// without a gateway identity (en0, wlan0: what versions before 4.9 stored there) matches no network.
func TrustedLAN(networks []string, n platform.LANNet) bool {
	if TrustedNetwork(networks, n.Name) {
		return true
	}
	return n.Key != "" && slices.ContainsFunc(networks, func(e string) bool { return platform.NetworkKey(e) == n.Key })
}

// legacyNetworks are the trusted entries that name no network on macOS / Linux: interface names (en0, wlan0)
// stored before networks were identified by their gateway. They match nothing; the dashboard asks the user to
// trust the home network again and drops them then (PROTOCOL 20.1).
func legacyNetworks(networks []string) []string {
	if !platform.GatewayNetworks {
		return nil
	}
	var out []string
	for _, n := range networks {
		if platform.NetworkKey(n) == "" {
			out = append(out, n)
		}
	}
	return out
}

// migrateEthernet replaces the legacy "Ethernet" entry (any wired network) with the wired networks the PC is on
// now, so the first wired network seen after the upgrade stays trusted and no other one is. It returns the list
// to use and whether it changed. A list without the entry, or no named wired network right now, is left alone.
func migrateEthernet(networks []string, nets []platform.LANNet) ([]string, bool) {
	if !slices.Contains(networks, legacyEthernet) {
		return networks, false
	}
	var wired []string
	for _, n := range nets {
		// never onto a GUID-keyed or generic name: those may stand for any network without a gateway (fail closed:
		// the entry is kept and matches nothing, the user can still trust the network explicitly)
		// nor onto a gateway-named network (macOS / Linux): "Ethernet" never named one there
		if n.Type == "ethernet" && n.Name != "" && n.Key == "" && !platform.GUIDNetworkName(n.Name) && !platform.GenericNetworkName(n.Name) {
			if n.Name == legacyEthernet { // a profile really named so: the entry already means it
				return networks, false
			}
			wired = append(wired, n.Name)
		}
	}
	if len(wired) == 0 {
		return networks, false
	}
	out := slices.DeleteFunc(slices.Clone(networks), func(n string) bool { return n == legacyEthernet })
	for _, w := range wired {
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out, true
}

// alt is the state of the two extra transports.
type alt struct {
	mu       sync.Mutex
	closed   bool // stopAlt ran (quit): nothing starts again
	lan      *http.Server
	lanIPs   []netip.Addr
	lanNets  []netip.Prefix // the trusted adapters' subnets (discovery answers only them)
	lanPort  int
	lanErr   string
	udp      []net.PacketConn
	bt       *http.Server
	btAddr   string // this PC's radio address (last known, also while the listener is off)
	btErr    string
	btState  string // btOn, btOff, … ("" = not checked yet)
	btLogged string // last state message logged
	radio    platform.BTRadio
	radioSet bool // radio holds an answer (a query that failed keeps it)
	cert     *tls.Certificate
	pin      string
	fwPort   int    // firewall rules already ensured for this port
	fwTried  int    // port of the last firewall attempt (0 = try again)
	fwErr    string // why it failed
	prompt   bool   // lanAuto waits for the user's OK before the firewall prompt (setLANPrompt)
	kick     chan struct{}
	lastAns  map[netip.Addr]time.Time // discovery answers per source
	legacy   atomic.Bool              // the pre-4.9 interface-name entries were logged once
}

// followAlt keeps both transports in step with config and the current network until ctx ends.
func (s *Server) followAlt(ctx context.Context) {
	for {
		s.syncAlt()
		select {
		case <-ctx.Done(): // Shutdown cancelled it and stops the transports itself (waiting for their handlers)
			return
		case <-s.alt.kick:
		case <-time.After(altEvery):
		}
	}
}

// kickAlt re-checks the transports now (config changed).
func (s *Server) kickAlt() {
	if s.alt.kick == nil {
		return
	}
	s.alt.mu.Lock()
	s.alt.fwTried = 0
	s.alt.mu.Unlock()
	select {
	case s.alt.kick <- struct{}{}:
	default:
	}
}

// stopAlt (quit) stops both transports for good: no new connections, and like the main listener it waits until
// their in-flight handlers return (bounded by ctx; then whatever is left is closed).
func (s *Server) stopAlt(ctx context.Context) {
	s.alt.mu.Lock()
	s.alt.closed = true
	srvs := []*http.Server{s.alt.lan, s.alt.bt}
	s.alt.lan, s.alt.bt = nil, nil // serveBT sees it was closed on purpose
	s.stopLAN()                    // discovery
	s.alt.mu.Unlock()
	var wg sync.WaitGroup
	for _, srv := range srvs {
		if srv != nil {
			wg.Go(func() {
				if srv.Shutdown(ctx) != nil {
					srv.Close()
				}
			})
		}
	}
	wg.Wait()
}

// stopLAN closes the LAN server, its open connections and discovery. Callers hold alt.mu.
func (s *Server) stopLAN() {
	if s.alt.lan != nil {
		s.alt.lan.Close()
		s.alt.lan = nil
		logf("home network: stopped")
	}
	for _, pc := range s.alt.udp {
		pc.Close()
	}
	s.alt.udp, s.alt.lanIPs, s.alt.lanNets = nil, nil, nil
}

func (s *Server) syncAlt() {
	c := s.cfg.Get()
	s.syncLAN(c)
	s.syncBT(c)
}

// syncLAN serves TLS on the addresses of the adapters whose network is trusted, and only there: another adapter
// on an untrusted network at the same time (Wi-Fi and a cable) gets neither the listener nor discovery.
func (s *Server) syncLAN(c config.Config) {
	var ips []netip.Addr
	var subnets []netip.Prefix
	var on []string // the networks this PC is on, for the log
	reason := ""
	if s.lanOn(c) {
		began := time.Now()
		nets := s.opt.LANNets()
		if d := time.Since(began); d > 2*time.Second {
			logf("home network: the system took %s to say which networks this PC is on", d.Round(time.Millisecond))
		}
		for _, n := range nets {
			on = append(on, fmt.Sprintf("%q (%s)", n.Name, n.Type))
		}
		if !c.LAN.AnyNetwork {
			if _, changed := migrateEthernet(c.LAN.Networks, nets); changed {
				// Recomputed from the config inside Update: a "Trust this network" edit made since the snapshot
				// above isn't lost.
				var list []string
				nc, err := s.cfg.Update(func(c *config.Config) error {
					list, _ = migrateEthernet(c.LAN.Networks, nets)
					for _, n := range list { // nobody confirmed these by name: no full access there (onConfirmedHome)
						if !slices.Contains(c.LAN.Networks, n) {
							c.LAN.Carried = append(c.LAN.Carried, n)
						}
					}
					c.LAN.Networks = list
					return nil
				})
				if err == nil {
					c = nc
					logf("home network: \"Ethernet\" in the trusted list now means %q", list)
				}
			}
		}
		if old := legacyNetworks(c.LAN.Networks); len(old) > 0 && !c.LAN.AnyNetwork && !s.alt.legacy.Swap(true) {
			logf("home network: trusted %q name an adapter, not a network: trust the home network again in Settings → Connections", old)
		}
		for _, n := range nets {
			if !c.LAN.AnyNetwork && !TrustedLAN(c.LAN.Networks, n) {
				continue
			}
			for _, p := range n.Addrs {
				ips = append(ips, p.Addr())
				subnets = append(subnets, p.Masked())
			}
		}
		slices.SortFunc(ips, func(a, b netip.Addr) int { return a.Compare(b) })
		ips = slices.Compact(ips)
		switch {
		case len(nets) == 0:
			reason = "no home network connection"
		case len(ips) == 0:
			reason = "not on a trusted network"
		}
	}
	s.alt.mu.Lock()
	defer s.alt.mu.Unlock()
	prompt := false
	defer func() { s.setLANPrompt(prompt) }() // before the unlock above
	if s.alt.closed {
		return
	}
	if s.alt.lan != nil && slices.Equal(ips, s.alt.lanIPs) && c.LAN.Port == s.alt.lanPort {
		s.alt.lanNets = subnets
		return
	}
	s.stopLAN()
	if reason != "" && reason != s.alt.lanErr { // said once per reason, with what this PC is on
		logf("home network: not serving: %s; connected to %v, trusted %q", reason, on, c.LAN.Networks)
	}
	s.alt.lanErr = reason
	if len(ips) == 0 {
		return
	}
	if s.alt.fwPort != c.LAN.Port && !c.LAN.Enabled && !c.LAN.Allowed {
		// Turned on by lanAuto or full, the defaults: never raise the firewall's UAC prompt unasked. The dashboard asks first
		// ("lanPrompt" in the config event, docs/V3-API.md 5) and POST /api/connections/lan/allow says yes.
		s.alt.lanErr, prompt = lanAskFirst, true
		return
	}
	if s.alt.fwPort != c.LAN.Port {
		// One UAC prompt per attempt: a declined prompt is retried only after a settings change (kickAlt), and
		// alt.mu isn't held while Windows waits for the user.
		if s.alt.fwTried == c.LAN.Port {
			s.alt.lanErr = s.alt.fwErr
			return
		}
		s.alt.fwTried = c.LAN.Port
		s.alt.mu.Unlock()
		err := s.opt.LANFirewall(c.LAN.Port)
		s.alt.mu.Lock()
		if s.alt.closed { // quit while Windows asked
			return
		}
		if err != nil {
			s.alt.fwErr = "firewall: " + err.Error()
			s.alt.lanErr = s.alt.fwErr
			logf("home network: firewall: %v", err)
			return
		}
		s.alt.fwPort = c.LAN.Port
	}
	cert, err := s.tlsCert()
	if err != nil {
		s.alt.lanErr = "key: " + err.Error()
		logf("home network: %v", err)
		return
	}
	guard := &idleGuard{}
	srv := &http.Server{Handler: refusalClose(s.Handler()), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10,
		ConnContext: guard.connContext(viaLAN), ConnState: guard.connState, ErrorLog: quietLog(),
		// Client certificates are asked for, never required: phones send none; a PC sends its own certificate, which
		// the gate compares with the pin stored for that PC (PROTOCOL 20.1b). TLS 1.3 proves the key behind it.
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{*cert}, NextProtos: []string{"http/1.1"},
			ClientAuth: tls.RequestClientCert}}
	// One connection limit for all addresses: the cap is per PC, not per adapter.
	limit := newConnLimit(maxLANConns, maxLANPerIP, lanPeer)
	var bound []netip.Addr
	for _, ip := range ips {
		ln, err := s.opt.Listen("tcp4", net.JoinHostPort(ip.String(), strconv.Itoa(c.LAN.Port)))
		if err != nil {
			logf("home network: %s: %v", ip, err)
			continue
		}
		bound = append(bound, ip)
		go s.serveLAN(srv, ip, tls.NewListener(limit.listener(ln), srv.TLSConfig))
	}
	if len(bound) == 0 {
		s.alt.lanErr = "port " + strconv.Itoa(c.LAN.Port) + " is busy"
		return
	}
	s.alt.lan, s.alt.lanIPs, s.alt.lanNets, s.alt.lanPort, s.alt.lanErr = srv, ips, subnets, c.LAN.Port, ""
	for _, addr := range discoveryAddrs(bound) {
		pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: addr.AsSlice(), Port: c.LAN.Port})
		if err != nil {
			logf("home network: discovery on %s: %v", addr, err)
			continue
		}
		s.alt.udp = append(s.alt.udp, pc)
		go s.discovery(pc, c.LAN.Port)
	}
	logf("home network: serving TLS on %v port %d", bound, c.LAN.Port)
}

// serveLAN serves the home network on one address. When the listener dies under it (Windows aborts every socket
// when its network stack resets) while it is still the one in use, the transport is stopped and bound again, as a
// Tailscale listener is (listen.go): a phone at home must never need Orbit restarted to get back in.
func (s *Server) serveLAN(srv *http.Server, ip netip.Addr, ln net.Listener) {
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return
	}
	s.alt.mu.Lock()
	current := s.alt.lan == srv && !s.alt.closed
	if current {
		s.stopLAN()
	}
	s.alt.mu.Unlock()
	if current {
		logf("home network: stopped on %s (%v), binding again", ip, err)
		s.kickAlt()
	}
}

// lanAskFirst is the transport's error while lanAuto waits for the user to allow it through the firewall.
const lanAskFirst = "waiting for you to allow Orbithread on this network"

// setLANPrompt records whether the dashboard should ask "Allow Orbit on your home network?" and tells it (a
// "config" event) when that changes. Callers hold alt.mu.
func (s *Server) setLANPrompt(on bool) {
	if s.alt.prompt == on {
		return
	}
	s.alt.prompt = on
	go func() { s.events.Publish("config", s.configEvent(s.cfg.Get())) }() // configEvent takes alt.mu
}

// lanPrompt: lanAuto wants the home network transport and only the firewall's OK is missing.
func (s *Server) lanPrompt() bool {
	s.alt.mu.Lock()
	defer s.alt.mu.Unlock()
	return s.alt.prompt
}

// postLANAllow: POST /api/connections/lan/allow (local) — the user clicked "Allow" on the dashboard's prompt:
// remember it and bring the transport up now (Windows shows its UAC prompt for the firewall rule).
func (s *Server) postLANAllow(w http.ResponseWriter, r *http.Request) {
	if _, err := s.cfg.Update(func(c *config.Config) error { c.LAN.Allowed = true; return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	s.kickAlt()
	ok(w)
}

// lanOn: the home network transport should run — switched on, or "lanAuto" (the default), with or without
// Tailscale (PROTOCOL 20.1, 5.1 "home first"). It serves only on the networks the user confirmed as home (syncLAN),
// with the same pinned key and TLS 1.3 either way; "lanAuto": false is the Home network switch turned off.
func (s *Server) lanOn(c config.Config) bool {
	return c.LAN.Enabled || c.LAN.Full || c.LANAuto
}

// hasTailscale is THE rule for "Away from home" on this PC (PROTOCOL 20.9): this PC has a Tailscale address (the
// listener's, else the adapter's). Without it, devices not at home, the left-behind alerts and agent machines say
// "Needs Tailscale"; everything else runs over the home network.
func (s *Server) hasTailscale() bool {
	if len(s.tailscaleIPs()) > 0 {
		return true
	}
	if s.opt.TailscaleIPs != nil || s.reg == nil {
		return false
	}
	ip, _ := s.reg.TailscaleSelf()
	return ip != ""
}

// discoveryAddrs are the addresses discovery binds: on Windows each trusted adapter's own address (Windows hands
// a socket bound to an interface address the broadcasts arriving on that interface); elsewhere the wildcard,
// since Linux doesn't (development builds). Answers go to trusted subnets only either way.
func discoveryAddrs(bound []netip.Addr) []netip.Addr {
	if runtime.GOOS == "windows" {
		return bound
	}
	return []netip.Addr{netip.IPv4Unspecified()}
}

// Bluetooth transport states (PROTOCOL 20.3 connect.bt.state).
const (
	btOn       = "on"        // the RFCOMM listener runs
	btOff      = "off"       // turned off in Orbit
	btRadioOff = "radio_off" // on in Orbit, but the PC's radio is switched off
	btNoRadio  = "no_radio"  // no Bluetooth adapter
	btError    = "error"     // the listener couldn't start (retried every altEvery)
)

// syncBT keeps the RFCOMM listener in step with the setting and the radio: it starts when the radio is (or
// comes back) on, stops when it goes off or Orbit's switch does, and restarts when the radio's address changes
// (another adapter). Each change of state is logged once.
func (s *Server) syncBT(c config.Config) {
	var radio platform.BTRadio
	if !s.opt.Demo {
		radio = s.opt.BTRadio() // outside alt.mu: WinRT may take a few ms
	}
	s.alt.mu.Lock()
	defer s.alt.mu.Unlock()
	if s.alt.closed {
		return
	}
	// unknown: the query failed before any answer, and no address was found either
	unknown := radio.Err != "" && !radio.Present && !s.alt.radioSet
	if radio.Err != "" && s.alt.radioSet {
		// Windows' on/off query failed (it times out now and then) and the address lookup may have missed too:
		// keep the last answer, so one bad query neither stops live links nor calls a switched-off radio missing.
		prev := s.alt.radio
		radio.Present, radio.On = prev.Present, prev.On
		if radio.Addr == "" {
			radio.Addr = prev.Addr
		}
	}
	s.alt.radio, s.alt.radioSet = radio, s.alt.radioSet || !unknown
	state, reason := btOn, ""
	switch {
	case s.opt.Demo || !c.Bluetooth.Enabled:
		state = btOff
	case unknown:
		state, reason = btError, "couldn't read this PC's Bluetooth radio ("+radio.Err+"); retrying"
	case !radio.Present:
		state, reason = btNoRadio, "no Bluetooth adapter on this PC"
	case !radio.On:
		state, reason = btRadioOff, btRadioOffReason()
	}
	moved := s.alt.bt != nil && radio.Addr != "" && s.alt.btAddr != "" && radio.Addr != s.alt.btAddr
	if s.alt.bt != nil && (state != btOn || moved) {
		s.alt.bt.Close()
		s.alt.bt = nil
		switch {
		case moved:
			logf("bluetooth: the radio's address changed (%s → %s), listening again", s.alt.btAddr, radio.Addr)
		case reason != "":
			logf("bluetooth: stopped: %s", reason)
		default:
			logf("bluetooth: stopped")
		}
		s.alt.btLogged = ""
	}
	if radio.Addr != "" {
		s.alt.btAddr = radio.Addr
	}
	if state != btOn {
		s.alt.btState, s.alt.btErr = state, reason
		if state == btOff {
			s.btLog("bluetooth: off (dashboard Settings → Connections)")
		} else {
			s.btLog("bluetooth: not serving RFCOMM: " + reason)
		}
		return
	}
	if s.alt.bt != nil {
		return
	}
	ln, err := s.opt.ListenRFCOMM(BTService, "Orbit")
	if err != nil {
		s.alt.btState, s.alt.btErr = btError, err.Error()
		s.btLog(fmt.Sprintf("bluetooth: can't serve RFCOMM: %v (retrying every %v)", err, altEvery))
		return
	}
	addr := radio.Addr
	if a := ln.Addr(); addr == "" && a != nil && a.String() != "" && a.String() != "00:00:00:00:00:00" {
		addr = a.String()
	}
	if addr == "" {
		addr = s.opt.BTAddr()
	}
	// Read/write timeouts run per request (an idle phone keeps its RFCOMM link until IdleTimeout: reconnecting
	// costs seconds); long transfers, streams and long polls lift them like on the other listeners. Links that never
	// authenticated are closed like on the home network, and only maxBTUnauth of them are open at once (a phone's
	// warm-link ping carries its token, PROTOCOL 20.2).
	guard := &idleGuard{maxUnauth: maxBTUnauth}
	srv := &http.Server{Handler: refusalClose(s.Handler()), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: btRead,
		WriteTimeout: btWrite, IdleTimeout: btIdle, MaxHeaderBytes: 16 << 10, ConnContext: guard.connContext(viaBT),
		ConnState: func(c net.Conn, st http.ConnState) {
			s.btLinks.connState(c, st)
			guard.connState(c, st)
		}, ErrorLog: quietLog()}
	go s.serveBT(srv, newConnLimit(maxBTConns, maxBTPerPeer, btPeer).listener(ln))
	s.alt.bt, s.alt.btAddr, s.alt.btErr, s.alt.btState = srv, addr, "", btOn
	s.alt.btLogged = ""
	logf("bluetooth: serving RFCOMM (addr %s)", nonEmpty(addr, "unknown"))
}

// btLog logs a Bluetooth state message once, until the state changes (alt.mu held).
func (s *Server) btLog(msg string) {
	if msg != s.alt.btLogged {
		s.alt.btLogged = msg
		logf("%s", msg)
	}
}

// serveBT runs the Bluetooth server. Accept errors on Windows are never "temporary", so any of them ends Serve:
// then the server is forgotten and the next sync (≤ altEvery later, which is also the back-off) listens again.
func (s *Server) serveBT(srv *http.Server, ln net.Listener) {
	err := srv.Serve(ln)
	s.alt.mu.Lock()
	defer s.alt.mu.Unlock()
	if s.alt.bt != srv { // closed on purpose (turned off, quit)
		return
	}
	srv.Close()
	s.alt.bt, s.alt.btErr, s.alt.btState, s.alt.btLogged = nil, "the Bluetooth listener stopped; retrying", btError, ""
	logf("bluetooth: listener stopped: %v (listening again within %v)", err, altEvery)
}

// connLimit admits connections before any handshake: peer names the source (ok false = refuse it, e.g. a
// non-private address on the home network), and at most max are open at once, perPeer of them from one source
// (a misbehaving device can't exhaust the agent or crowd out the others).
type connLimit struct {
	max, perPeer int
	peer         func(net.Addr) (string, bool)
	mu           sync.Mutex
	n            int
	by           map[string]int
}

func newConnLimit(max, perPeer int, peer func(net.Addr) (string, bool)) *connLimit {
	return &connLimit{max: max, perPeer: perPeer, peer: peer, by: map[string]int{}}
}

// take reserves a slot for a connection from addr; release gives it back.
func (l *connLimit) take(addr net.Addr) (release func(), ok bool) {
	key, ok := l.peer(addr)
	if !ok {
		return nil, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n >= l.max || l.by[key] >= l.perPeer {
		return nil, false
	}
	l.n++
	l.by[key]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.n--
		if l.by[key]--; l.by[key] <= 0 {
			delete(l.by, key)
		}
	}, true
}

func (l *connLimit) listener(ln net.Listener) net.Listener { return &limitListener{Listener: ln, l: l} }

type limitListener struct {
	net.Listener
	l *connLimit
}

func (ll *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := ll.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if release, ok := ll.l.take(c.RemoteAddr()); ok {
			return &slotConn{Conn: c, release: release}, nil
		}
		c.Close()
	}
}

// lanPeer: home network connections only from private, non-Tailscale addresses; limited per IP.
func lanPeer(a net.Addr) (string, bool) {
	ap, err := netip.ParseAddrPort(a.String())
	if err != nil || !lanSource(ap.Addr()) {
		return "", false
	}
	return ap.Addr().Unmap().WithZone("").String(), true
}

// btPeer: Bluetooth connections are limited per device address.
func btPeer(a net.Addr) (string, bool) { return a.String(), true }

// idleGuard closes home network / Bluetooth connections that never carried an authenticated request: unauthIdle
// after they go idle, and unauthLife after they were opened even if they keep sending requests, so an unpaired
// device can't park keep-alive connections in the slots (IdleTimeout, 2 min, is for paired devices keeping their
// link warm). maxUnauth > 0 also caps how many not-yet-authenticated connections are open at once (newer ones are
// closed at once), keeping the other slots for paired devices. ConnContext and ConnState see the same conn value.
type idleGuard struct {
	marks     sync.Map // net.Conn → *connMark
	maxUnauth int64
	unauth    atomic.Int64
}

type connMark struct {
	authed  atomic.Bool
	gen     atomic.Int64 // bumped on every state change: a pending close only fires if the conn stayed idle
	life    *time.Timer  // unauthLife cap; set on StateNew, stopped on close (ConnState calls are serialised)
	g       *idleGuard
	counted atomic.Bool // holds one of g's unauthenticated slots
}

// uncount gives the unauthenticated slot back (once: on authentication or close, whichever comes first).
func (m *connMark) uncount() {
	if m.g != nil && m.counted.CompareAndSwap(true, false) {
		m.g.unauth.Add(-1)
	}
}

type markKey struct{}

func (g *idleGuard) connContext(via string) func(ctx context.Context, c net.Conn) context.Context {
	return func(ctx context.Context, c net.Conn) context.Context {
		m := &connMark{g: g}
		g.marks.Store(c, m)
		return context.WithValue(context.WithValue(ctx, viaKey{}, via), markKey{}, m)
	}
}

func (g *idleGuard) connState(c net.Conn, st http.ConnState) {
	v, ok := g.marks.Load(c)
	if !ok {
		return
	}
	m := v.(*connMark)
	gen := m.gen.Add(1)
	switch st {
	case http.StateNew:
		if g.maxUnauth > 0 {
			if g.unauth.Add(1) > g.maxUnauth {
				g.unauth.Add(-1)
				c.Close()
				return
			}
			m.counted.Store(true)
		}
		m.life = time.AfterFunc(unauthLife, func() {
			if !m.authed.Load() {
				c.Close()
			}
		})
	case http.StateClosed, http.StateHijacked:
		g.marks.Delete(c)
		m.uncount()
		if m.life != nil {
			m.life.Stop()
		}
	case http.StateIdle:
		if !m.authed.Load() {
			time.AfterFunc(unauthIdle, func() {
				if m.gen.Load() == gen {
					c.Close()
				}
			})
		}
	}
}

// markAuthed records that the request's connection carried a valid device token.
func markAuthed(r *http.Request) {
	if m, ok := r.Context().Value(markKey{}).(*connMark); ok && m.authed.CompareAndSwap(false, true) {
		m.uncount()
	}
}

// refusalClose answers non-2xx responses on a home network / Bluetooth connection that never authenticated with
// "Connection: close", so probing requests can't keep a connection slot alive between them.
func refusalClose(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m, ok := r.Context().Value(markKey{}).(*connMark); ok && viaOf(r) != "" {
			w = &refusalWriter{ResponseWriter: w, m: m}
		}
		h.ServeHTTP(w, r)
	})
}

type refusalWriter struct {
	http.ResponseWriter
	m     *connMark
	wrote bool
}

func (w *refusalWriter) WriteHeader(code int) {
	if !w.wrote && code >= 200 {
		w.wrote = true
		if code >= 300 && !w.m.authed.Load() {
			w.Header().Set("Connection", "close")
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *refusalWriter) Write(b []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach Flush, deadlines and Hijack.
func (w *refusalWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// slotConn gives its slot back when closed.
type slotConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *slotConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

// discovery answers {"orbit":"discover"} broadcasts from private addresses (PROTOCOL 20.1).
func (s *Server) discovery(pc net.PacketConn, port int) {
	buf := make([]byte, 512)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		ua, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		src, ok := netip.AddrFromSlice(ua.IP)
		if src = src.Unmap(); !ok || !lanSource(src) {
			continue
		}
		var q struct {
			Orbit string `json:"orbit"`
			V     int    `json:"v"`
		}
		if json.Unmarshal(buf[:n], &q) != nil || q.Orbit != "discover" {
			continue
		}
		now := s.opt.Now()
		s.alt.mu.Lock()
		trusted := slices.ContainsFunc(s.alt.lanNets, func(p netip.Prefix) bool { return p.Contains(src) })
		if s.alt.lastAns == nil || len(s.alt.lastAns) > discoverMax {
			s.alt.lastAns = map[netip.Addr]time.Time{}
		}
		recent := trusted && now.Sub(s.alt.lastAns[src]) < time.Second
		if trusted && !recent {
			s.alt.lastAns[src] = now
		}
		pin := s.alt.pin
		s.alt.mu.Unlock()
		if !trusted || recent || pin == "" { // only devices on a trusted adapter's subnet learn about us
			continue
		}
		out, _ := json.Marshal(map[string]any{"orbit": "here", "v": 1, "id": s.cfg.ID(), "port": port, "pin": pin})
		pc.WriteTo(out, from)
	}
}

// connectInfo is what /api/status tells paired devices about the extra transports (PROTOCOL 20.3).
func (s *Server) connectInfo() *model.Connect {
	s.alt.mu.Lock()
	defer s.alt.mu.Unlock()
	var c model.Connect
	if s.alt.lan != nil {
		ips := make([]string, len(s.alt.lanIPs))
		for i, ip := range s.alt.lanIPs {
			ips[i] = ip.String()
		}
		c.LAN = &model.ConnectLAN{On: true, Port: s.alt.lanPort, IPs: ips, Pin: s.alt.pin}
	}
	c.BT = s.btConnect()
	if c.LAN == nil && c.BT == nil {
		return nil
	}
	return &c
}

// btConnect is connect.bt (alt.mu held): on with the address while the listener runs; otherwise off with the
// reason, so phones can say "Bluetooth is off on <PC>" (the address only while Orbit's switch is on). nil while
// the PC has no radio and Bluetooth is off in Orbit, or before the first check.
func (s *Server) btConnect() *model.ConnectBT {
	switch {
	case s.alt.bt != nil:
		return &model.ConnectBT{On: true, Addr: s.alt.btAddr, State: btOn}
	case s.alt.btState == "" || s.alt.btState == btOff && !s.alt.radio.Present:
		return nil
	case s.alt.btState == btOff:
		return &model.ConnectBT{State: btOff}
	}
	return &model.ConnectBT{Addr: s.alt.btAddr, State: s.alt.btState}
}

// altState is the dashboard's view of the transports (GET /api/connections).
type altState struct {
	LAN struct {
		Active  bool     `json:"active"`
		IPs     []string `json:"ips,omitempty"`
		Port    int      `json:"port"`
		Pin     string   `json:"pin,omitempty"`
		Error   string   `json:"error,omitempty"`
		Network string   `json:"network"` // current network name ("" = unknown)
		Trusted bool     `json:"trusted"`
		Auto    bool     `json:"auto,omitempty"` // on because of "lanAuto" (the default), not "enabled"
		On      bool     `json:"on"`             // the Home network switch: enabled, full or lanAuto (5.1)
		// Ask: the current network is named, not confirmed and not answered "Not here" yet: the dashboard asks "Is
		// this your home network?" once (PROTOCOL 20.1, 5.1). AskTag is the answer's id (POST /api/setup/fix/
		// lan.trust.<tag> or lan.nothome.<tag>).
		Ask    bool   `json:"ask,omitempty"`
		AskTag string `json:"askTag,omitempty"`
		Wired  bool   `json:"wired,omitempty"`  // the current network is a cable, not Wi-Fi ("this network")
		Full   bool   `json:"full,omitempty"`   // "Everything on the home network" (lan.full)
		Prompt bool   `json:"prompt,omitempty"` // auto, waiting for "Allow" (POST /api/connections/lan/allow)
		Label  string `json:"label,omitempty"`  // how network reads when its name isn't fit to show (a GUID-keyed wired network)
		// Legacy: trusted entries from before 4.9 that name no network on macOS / Linux (en0, wlan0); "Trust this
		// network" replaces them (PROTOCOL 20.1).
		Legacy []string `json:"legacy,omitempty"`
		// Networks: the trusted home networks, in the user's order, with the one(s) this PC is on now.
		Networks []homeNet `json:"networks"`
	} `json:"lan"`
	BT struct {
		Active bool   `json:"active"`
		Addr   string `json:"addr,omitempty"`
		Error  string `json:"error,omitempty"`
	} `json:"bt"`
	Tailscale struct {
		Active bool   `json:"active"`
		IP     string `json:"ip,omitempty"`
	} `json:"tailscale"`
}

// homeNet is one trusted home network as Settings → Connections lists it.
type homeNet struct {
	Name    string `json:"name"`            // the entry itself (what matches a network)
	Label   string `json:"label,omitempty"` // the user's name for it
	Show    string `json:"show,omitempty"`  // how name reads when it isn't fit to show (a GUID-keyed wired network)
	Current bool   `json:"current"`         // one of this PC's adapters is on it now
	Legacy  bool   `json:"legacy,omitempty"`
}

func homeNets(l config.LAN, nets []platform.LANNet) []homeNet {
	out := []homeNet{}
	old := legacyNetworks(l.Networks)
	for _, e := range l.Networks {
		h := homeNet{Name: e, Label: l.Labels[e], Legacy: slices.Contains(old, e)}
		adapter := ""
		for _, n := range nets {
			if TrustedLAN([]string{e}, n) {
				h.Current, adapter = true, n.Adapter
				break
			}
		}
		if l := platform.NetworkLabel(e, adapter); l != e {
			h.Show = l
		}
		out = append(out, h)
	}
	return out
}

func (s *Server) getConnections(w http.ResponseWriter, r *http.Request) {
	c := s.cfg.Get()
	var st altState
	for _, n := range s.opt.LANNets() { // the preferred adapter's network (what "Trust this network" adds)
		if n.Name != "" {
			st.LAN.Network, st.LAN.Trusted = n.Name, TrustedLAN(c.LAN.Networks, n)
			if l := platform.NetworkLabel(n.Name, n.Adapter); l != n.Name {
				st.LAN.Label = l
			}
			break
		}
	}
	st.LAN.Legacy = legacyNetworks(c.LAN.Networks)
	st.LAN.Networks = homeNets(c.LAN, s.opt.LANNets())
	st.LAN.Port = c.LAN.Port
	st.LAN.Auto = !c.LAN.Enabled && c.LANAuto
	st.LAN.Full = c.LAN.Full
	st.LAN.On = s.lanOn(c)
	if q, ok := s.homeQuestion(c); ok {
		st.LAN.Ask, st.LAN.AskTag, st.LAN.Wired = true, netTag(q.Name), q.Type == "ethernet"
	}
	s.alt.mu.Lock()
	st.LAN.Active, st.LAN.Error, st.LAN.Pin, st.LAN.Prompt = s.alt.lan != nil, s.alt.lanErr, s.alt.pin, s.alt.prompt
	for _, ip := range s.alt.lanIPs {
		st.LAN.IPs = append(st.LAN.IPs, ip.String())
	}
	st.BT.Active, st.BT.Addr, st.BT.Error = s.alt.bt != nil, s.alt.btAddr, s.alt.btErr
	s.alt.mu.Unlock()
	if s.reg != nil {
		st.Tailscale.IP, _ = s.reg.TailscaleSelf()
	}
	st.Tailscale.Active = s.hasTailscale() // "Away from home" (PROTOCOL 20.9): the one rule
	if !st.Tailscale.Active {
		st.Tailscale.IP = ""
	}
	writeJSON(w, http.StatusOK, st)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/connections", s.localOnly(s.getConnections))
		s.mux.Handle("POST /api/connections/lan/allow", s.localOnly(s.postLANAllow))
	})
}

// ---- TLS key (PROTOCOL 20.1) ----------------------------------------------------------------------------

// CertPin is base64url (no padding) of SHA-256 over the certificate DER.
func CertPin(der []byte) string {
	sum := sha256.Sum256(der)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// tlsCert loads the home network key next to config.json, or makes one (ECDSA P-256, 20 years). The private
// key is stored DPAPI-protected. Callers hold alt.mu.
func (s *Server) tlsCert() (*tls.Certificate, error) {
	if s.alt.cert != nil {
		return s.alt.cert, nil
	}
	dir := ""
	if p := s.cfg.Path(); p != "" {
		dir = filepath.Dir(p)
	}
	crtPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	if dir != "" {
		if cert, err := loadCert(crtPath, keyPath); err == nil {
			s.alt.cert, s.alt.pin = cert, CertPin(cert.Certificate[0])
			return cert, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			logf("home network: stored key unusable (%v), making a new one", err)
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Orbit " + s.cfg.ID()},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(20, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	if dir != "" {
		kder, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, err
		}
		enc, err := platform.ProtectSecret(kder)
		if err != nil {
			return nil, fmt.Errorf("protect key: %w", err)
		}
		if err := config.WriteAtomic(keyPath, []byte(base64.StdEncoding.EncodeToString(enc))); err != nil {
			return nil, err
		}
		if err := config.WriteAtomic(crtPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
			return nil, err
		}
	}
	s.alt.cert, s.alt.pin = cert, CertPin(der)
	logf("home network: new key, pin %s…", s.alt.pin[:8])
	return cert, nil
}

func loadCert(crtPath, keyPath string) (*tls.Certificate, error) {
	crt, err := os.ReadFile(crtPath)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(crt)
	if blk == nil || blk.Type != "CERTIFICATE" {
		return nil, errors.New("bad certificate file")
	}
	x, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return nil, err
	}
	enc, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, err
	}
	kder, err := platform.UnprotectSecret(enc)
	if err != nil {
		return nil, err
	}
	k, err := x509.ParsePKCS8PrivateKey(kder)
	if err != nil {
		return nil, err
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok || !ek.PublicKey.Equal(x.PublicKey) {
		return nil, errors.New("key doesn't match certificate")
	}
	return &tls.Certificate{Certificate: [][]byte{blk.Bytes}, PrivateKey: ek, Leaf: x}, nil
}

// quietLog keeps TLS handshake noise from scanners and dropped Bluetooth links out of the log.
func quietLog() *log.Logger { return log.New(io.Discard, "", 0) }
