// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/subtle"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Request authentication and permissions (PROTOCOL 19.1, 19.3, 19.5).

const (
	failDelay    = 250 * time.Millisecond
	maxFails     = 10 // failed token checks per IP and minute; then 429 and a toast
	refusedEvery = 10 * time.Minute
)

type identityKey struct{}

func withIdentity(ctx context.Context, id *auth.Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// identityOf is the WhoIs identity the gate attached (nil for loopback).
func identityOf(r *http.Request) *auth.Identity {
	id, _ := r.Context().Value(identityKey{}).(*auth.Identity)
	return id
}

// peerOf is the authenticated peer (set by dev/devSoft/localOnly).
func peerOf(r *http.Request) *auth.Peer { return auth.FromContext(r.Context()) }

// logRefused logs a refused address at most every 10 min.
func (s *Server) logRefused(ip netip.Addr, err error) {
	now := s.opt.Now()
	s.authMu.Lock()
	if s.refused == nil || len(s.refused) > 1024 {
		s.refused = map[netip.Addr]time.Time{}
	}
	last, seen := s.refused[ip]
	first := !seen || now.Sub(last) > refusedEvery
	if first {
		s.refused[ip] = now
	}
	s.authMu.Unlock()
	if first {
		logf("refused %s: %v", ip, err)
	}
}

// admit is the registry's discovery filter: only nodes the gate accepts are pinged.
func (s *Server) admit(ctx context.Context, host string) bool {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	_, err = s.gate.Check(ctx, ip)
	return err == nil
}

func bearer(r *http.Request) string {
	scheme, tok, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(tok)
}

// deviceByToken finds the paired device whose token hash matches (constant time per record).
func deviceByToken(c config.Config, tok string) (config.Device, bool) {
	if tok == "" {
		return config.Device{}, false
	}
	h := []byte(auth.HashToken(tok))
	var found config.Device
	ok := false
	for _, d := range c.Devices {
		if subtle.ConstantTimeCompare(h, []byte(d.TokenHash)) == 1 && d.TokenHash != "" {
			found, ok = d, true
		}
	}
	return found, ok
}

func peerFor(d config.Device) *auth.Peer {
	perms := make(map[string]auth.Decision, len(d.Perms))
	for k, v := range d.Perms {
		perms[k] = v
	}
	return &auth.Peer{DeviceID: d.ID, Name: d.Name, Kind: d.Kind, Perms: perms}
}

func (s *Server) localPeer() *auth.Peer {
	c := s.cfg.Get()
	return &auth.Peer{DeviceID: c.ID, Name: c.Name, Kind: c.Kind, Local: true}
}

// authenticate resolves the caller or writes the error. Loopback callers need the dashboard session cookie;
// everyone else a device token whose record is pinned to the WhoIs node of the remote address.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request, allowLocked bool) (*auth.Peer, bool) {
	ip, _ := remoteIP(r)
	if viaOf(r) == "" && ip.IsLoopback() {
		switch s.checkSession(r) {
		case sessionOK:
			return s.localPeer(), true
		case sessionLocked:
			if allowLocked {
				return s.localPeer(), true
			}
			writeErr(w, http.StatusLocked, "locked")
			return nil, false
		}
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	// Tailscale: the token's record must be pinned to the WhoIs node. Home network / Bluetooth: no WhoIs, so the
	// token alone (PROTOCOL 20.1, 20.2); failures are counted per source address.
	via, id := viaOf(r), identityOf(r)
	if id == nil && via == "" {
		forbid(w)
		return nil, false
	}
	key, who := ip.String(), ""
	if id != nil {
		who = id.Name
	}
	if via == viaBT {
		key, who = "bt "+r.RemoteAddr, "Bluetooth device "+r.RemoteAddr
	}
	now := s.opt.Now()
	if s.fails.Count(key, now) >= maxFails {
		writeErr(w, http.StatusTooManyRequests, "too many failed attempts — try again in a minute")
		return nil, false
	}
	d, found := deviceByToken(s.cfg.Get(), bearer(r))
	// PCs talk to each other over Tailscale, or over the home network with both ends pinned (PROTOCOL 20.1b): there
	// a PC token counts only on a connection whose client certificate is the one pinned for that PC, from a trusted
	// adapter's subnet. Never over Bluetooth.
	if !found || (via == "" && d.NodeID != "" && d.NodeID != id.NodeID) || (via == viaBT && d.Agent()) ||
		(via == viaLAN && d.Agent() && !s.pcOnLAN(r, d, ip)) {
		s.opt.Sleep(failDelay)
		if n := s.fails.Add(key, now); n == maxFails {
			logf("auth: %d failed attempts from %s (%s)", n, who, key)
			s.notify(platform.Note{Security: true, Title: "Orbithread blocked " + nonEmpty(who, key),
				Text: "It tried to connect with a wrong or revoked pairing 10 times in a minute."})
		}
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	if via == "" && d.NodeID == "" { // paired on the home network: its first Tailscale request pins the node
		d.NodeID = id.NodeID
		s.pinNode(d.ID, id.NodeID)
	}
	if via == "" {
		s.touch(d, ip)
	} else {
		s.markSeen(d.ID)
		markAuthed(r)
	}
	if via == viaBT {
		s.learnBT(d, r.RemoteAddr)
		s.authMu.Lock()
		if s.btSeenAt == nil {
			s.btSeenAt = map[string]time.Time{}
		}
		s.btSeenAt[d.ID] = s.opt.Now().UTC()
		s.authMu.Unlock()
	}
	p := peerFor(d)
	// PCs keep their table, as over Tailscale (PROTOCOL 20.1a)
	if c := s.cfg.Get(); via == viaLAN && !d.Agent() && c.LAN.Full && s.onConfirmedHome(r, c) {
		homeFull(p)
	}
	return p, true
}

// homeFull: "Everything on the home network" (lan.full, PROTOCOL 20.8) — a paired phone on a confirmed home network
// gets every permission its table asks for as allow. An explicit deny stays (the user chose it; relay is denied for
// phones, where it means nothing). PCs never get it (authenticate).
func homeFull(p *auth.Peer) {
	for _, perm := range auth.AllPerms {
		if d, ok := p.Perms[perm]; perm != auth.PermRelay && (!ok || d == auth.Ask) {
			p.Perms[perm] = auth.Allow
		}
	}
}

// pinNode stores the Tailscale node of a device that was paired without one.
func (s *Server) pinNode(id, node string) {
	s.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == id && c.Devices[i].NodeID == "" {
				c.Devices[i].NodeID = node
			}
		}
		return nil
	})
	logf("pairing: %s now pinned to its Tailscale node", id)
}

// btSeen is when a device last made an authenticated request over Bluetooth (since start).
func (s *Server) btSeen(id string) (time.Time, bool) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	t, ok := s.btSeenAt[id]
	return t, ok
}

func (s *Server) markSeen(id string) {
	s.authMu.Lock()
	if s.seenAt == nil {
		s.seenAt = map[string]time.Time{}
	}
	s.seenAt[id] = s.opt.Now().UTC()
	s.authMu.Unlock()
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// touch remembers when a device was last seen, and its address when it moved.
func (s *Server) touch(d config.Device, ip netip.Addr) {
	s.markSeen(d.ID)
	if host := ip.String(); d.Host != host {
		s.cfg.Update(func(c *config.Config) error {
			for i := range c.Devices {
				if c.Devices[i].ID == d.ID {
					c.Devices[i].Host = host
				}
			}
			return nil
		})
	}
}

// learnBT remembers the Bluetooth address a paired phone's authenticated RFCOMM request came from: it is the
// phone's own address (the link is bonded and encrypted, PROTOCOL 20.2): it keeps the phone out of the
// accessory lists (registry/merge.go) and shows in the Bluetooth diagnostics.
func (s *Server) learnBT(d config.Device, addr string) {
	addr = strings.ToUpper(strings.TrimSpace(addr))
	if len(addr) != 17 || d.BtAddr == addr {
		return
	}
	s.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == d.ID {
				c.Devices[i].BtAddr = addr
			}
		}
		return nil
	})
	logf("bluetooth: %s is %s", d.Name, addr)
}

// labRoute answers 404 for the routes of an experiment that is off (screen view/control while labs.screen is off,
// docs/V3-API.md 5), and 403 for those of a feature turned off in Settings → Features (PROTOCOL 48.5,
// featureRoute). It runs after authentication, so only paired devices learn what is switched off.
func (s *Server) labRoute(w http.ResponseWriter, r *http.Request) bool {
	if screenPath(r.URL.Path) && !s.labOn("screen") {
		writeErr(w, http.StatusNotFound, "not found")
		return false
	}
	return s.featureRoute(w, r)
}

// dev requires an authenticated peer that may use perm ("" = any paired device); "ask" prompts on this PC.
func (s *Server) dev(perm string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.authenticate(w, r, false)
		if !ok || !s.labRoute(w, r) {
			return
		}
		if !p.Local && s.paused() { // PROTOCOL 48: a paused Orbit takes nothing from other devices
			s.refusePaused(w)
			return
		}
		r = r.WithContext(auth.WithPeer(r.Context(), p))
		if perm != "" && !s.permit(w, r, perm, "") {
			return
		}
		h(w, r)
	})
}

// devSoft is dev without the prompt: "deny" is refused here, "ask" is left to the handler.
func (s *Server) devSoft(perm string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.authenticate(w, r, false)
		if !ok || !s.labRoute(w, r) {
			return
		}
		if !p.Local && s.paused() { // PROTOCOL 48: a paused Orbit takes nothing from other devices
			s.refusePaused(w)
			return
		}
		if p.Can(perm) == auth.Deny {
			s.deny(w, p, perm)
			return
		}
		h(w, r.WithContext(auth.WithPeer(r.Context(), p)))
	})
}

// devQuiet is dev for reads a device makes on its own (a phone's Home screen refreshing): only "allow" passes;
// "ask" is refused without showing the user a question, so a background read never brings one up.
func (s *Server) devQuiet(perm string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := s.authenticate(w, r, false)
		if !ok || !s.labRoute(w, r) {
			return
		}
		if !p.Local && s.paused() { // PROTOCOL 48: a paused Orbit takes nothing from other devices
			s.refusePaused(w)
			return
		}
		if p.Can(perm) != auth.Allow {
			s.denyQuiet(w, p, perm)
			return
		}
		h(w, r.WithContext(auth.WithPeer(r.Context(), p)))
	})
}

// localOnly requires the dashboard session on this PC.
func (s *Server) localOnly(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !onThisPC(r) {
			writeErr(w, http.StatusForbidden, "only available on this PC")
			return
		}
		p, ok := s.authenticate(w, r, false)
		if !ok || !s.labRoute(w, r) {
			return
		}
		h(w, r.WithContext(auth.WithPeer(r.Context(), p)))
	})
}

// sessionAny is localOnly that also lets a locked session in (unlock, relock).
func (s *Server) sessionAny(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !onThisPC(r) {
			writeErr(w, http.StatusForbidden, "only available on this PC")
			return
		}
		p, ok := s.authenticate(w, r, true)
		if !ok {
			return
		}
		h(w, r.WithContext(auth.WithPeer(r.Context(), p)))
	})
}

var permNames = map[string]string{auth.PermPower: "power controls", auth.PermMedia: "media and volume",
	auth.PermRing: "ringing", auth.PermWake: "wake-on-LAN", auth.PermNotify: "notifications",
	auth.PermClipboard: "the clipboard", auth.PermFiles: "files", auth.PermTelephony: "calls and messages",
	auth.PermLocation: "location", auth.PermScenes: "scenes", auth.PermRelay: "relaying",
	auth.PermScreenView: "viewing the screen", auth.PermScreenControl: "controlling the screen",
	auth.PermCommands: "running saved commands",              // PROTOCOL 28
	auth.PermMic:      "using its microphone or camera here", // PROTOCOL 29
	auth.PermListen:   "listening to this PC",
	auth.PermApprove:  "approving what AI agents ask to run", // PROTOCOL 19.5
	auth.PermHome:     "Home (smart devices and cameras)",    // PROTOCOL 54
	auth.PermRunSaved: "running saved commands",              // PROTOCOL 57
	auth.PermWork:     "using this PC for its heavy work",    // PROTOCOL 61
	auth.PermJobs:     "running its agents' jobs here",       // PROTOCOL 64
	auth.PermPrompt:   "writing to AI agents' sessions"}      // PROTOCOL 62

func permMessage(p *auth.Peer, perm string) string {
	return p.Name + " isn't allowed " + nonEmpty(permNames[perm], perm) + " on this PC"
}

// permit checks perm for the request's peer, asking the user at this PC for "ask" (one dialog per device,
// permission and detail at a time). It writes 403 when refused.
func (s *Server) permit(w http.ResponseWriter, r *http.Request, perm, detail string) bool {
	p := peerOf(r)
	s.tellAsking(w, r, p, perm)
	if s.allowed(p, perm, detail) {
		return true
	}
	s.deny(w, p, perm)
	return false
}

type consentCall struct {
	done          chan struct{}
	allow, always bool
}

// maxConsentsPerDevice is how many consent dialogs one device may have waiting (shown or queued) at a time.
const maxConsentsPerDevice = 3

func (s *Server) allowed(p *auth.Peer, perm, detail string) bool {
	switch p.Can(perm) {
	case auth.Allow:
		return true
	case auth.Ask:
	default:
		return false
	}
	allow, always := s.consent(p, perm, detail)
	if allow && always {
		s.setPerm(p.DeviceID, perm, auth.Allow)
	}
	return allow
}

// consent asks the person at this PC whether p may use perm, whatever is stored. always: they ticked "Always allow".
func (s *Server) consent(p *auth.Peer, perm, detail string) (allow, always bool) {
	if s.opt.Demo {
		return false, false
	}
	// The detail is part of the key: a waiter may only ride on a dialog that showed the user the same thing.
	// A request with another detail (a different command, action or port) gets its own dialog.
	key := p.DeviceID + "\x00" + perm + "\x00" + detail
	s.authMu.Lock()
	if c, ok := s.consents[key]; ok {
		s.authMu.Unlock()
		<-c.done
		return c.allow, c.always
	}
	if s.consents == nil {
		s.consents = map[string]*consentCall{}
	}
	// A device gets a few questions in line, not as many as it can name details for: dialogs show one at a time,
	// and a long line of them would keep this PC asking (and every other device waiting) for minutes.
	pending := 0
	for k := range s.consents {
		if strings.HasPrefix(k, p.DeviceID+"\x00") {
			pending++
		}
	}
	if pending >= maxConsentsPerDevice {
		s.authMu.Unlock()
		logf("consent: %s %s refused: %d questions from it are waiting already", p.Name, perm, pending)
		return false, false
	}
	c := &consentCall{done: make(chan struct{})}
	s.consents[key] = c
	s.authMu.Unlock()

	allow, always = auth.Consent(p.Name, perm, detail)
	logf("consent: %s %s → %v", p.Name, perm, allow)
	c.allow, c.always = allow, always
	s.authMu.Lock()
	delete(s.consents, key)
	s.authMu.Unlock()
	close(c.done)
	return allow, always
}

func (s *Server) setPerm(id, perm string, d auth.Decision) {
	s.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == id {
				c.Devices[i].Perms[perm] = d
			}
		}
		return nil
	})
}
