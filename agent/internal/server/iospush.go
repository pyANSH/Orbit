// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/pushrelay"
)

// iPhone push, a preview (docs/PROTOCOL.md 44, docs/spikes/IOS-PUSH.md). iOS suspends Orbit's iPhone app, so it
// can't poll its inbox like an Android phone. A paired iPhone gives this PC a relay address and a per-pair key
// (PUT /api/push); with Settings → Labs → iPhone push on, an AI agent's question (while the user is away from this
// PC) and every call are sealed to the phone's key and sent through the relay. Android phones are not affected:
// they keep their inbox, and only a device that registered a push target is pushed to.

var (
	pushRetry  = []time.Duration{3 * time.Second, 15 * time.Second} // waits between attempts while the relay is down
	pushClient = &pushrelay.Client{}
	// pushLocalHTTP lets a phone register a plain-http relay on this machine (a relay under development):
	// ORBIT_DEV_PUSH_HTTP=1. Off, only https:// relays are accepted.
	pushLocalHTTP = os.Getenv("ORBIT_DEV_PUSH_HTTP") == "1"
)

const (
	pushMaxSending = 8                // pushes in flight at once; more are dropped (they wait in the inboxes)
	pushMaxTTL     = 24 * time.Hour   // the relay's limit too
	pushTimeout    = 20 * time.Second // one attempt
)

// iosPush keeps the pushes in flight and the last outcome per phone (GET /api/push).
type iosPush struct {
	extra  auth.Limiter
	mu     sync.Mutex
	last   map[string]pushOutcome
	ctx    context.Context // cancelled by Shutdown: waits and requests end
	cancel context.CancelFunc
	slots  chan struct{}
}

// pushInit makes the context and the slots on first use.
func (s *Server) pushInit() *iosPush {
	p := &s.ipush
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx == nil {
		p.ctx, p.cancel = context.WithCancel(context.Background())
		p.slots = make(chan struct{}, pushMaxSending)
		p.extra.Window = time.Minute
	}
	return p
}

// stopPush ends the pushes in flight (Shutdown).
func (s *Server) stopPush() {
	if p := s.pushInit(); p.cancel != nil {
		p.cancel()
	}
}

type pushOutcome struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	OK    bool      `json:"ok"`
	Error string    `json:"error,omitempty"`
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		// the permission a phone needs to get agent messages at all (GET /api/agent/messages)
		s.mux.Handle("PUT /api/push", s.dev(auth.PermNotify, s.putPush))
		s.mux.Handle("DELETE /api/push", s.dev(auth.PermNotify, s.deletePush))
		s.mux.Handle("GET /api/push", s.localOnly(s.getPush))
	})
}

// putPush: PUT /api/push {relay, key, box} from a paired phone with "notify" → {to, on}. key is the pair's Ed25519
// seed and box the phone's X25519 public key, both base64url (32 bytes). While this PC's Labs switch is off it
// answers 409 and keeps nothing.
func (s *Server) putPush(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if p.Local || auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only paired phones register for push")
		return
	}
	var in struct {
		Relay string   `json:"relay"`
		Key   string   `json:"key"`
		Box   string   `json:"box"`
		Kinds []string `json:"kinds"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !s.cfg.Get().Labs.IOSPush {
		writeErr(w, http.StatusConflict, "iPhone push is off on this PC (Settings → Labs)")
		return
	}
	relay, err := pushrelay.CheckRelay(in.Relay, pushLocalHTTP)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	seed, err := base64.RawURLEncoding.DecodeString(in.Key)
	if err != nil || len(seed) != ed25519.SeedSize {
		writeErr(w, http.StatusBadRequest, "key must be a base64url Ed25519 seed (32 bytes)")
		return
	}
	box, err := base64.RawURLEncoding.DecodeString(in.Box)
	if err == nil {
		_, err = ecdh.X25519().NewPublicKey(box)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, "box must be a base64url X25519 public key (32 bytes)")
		return
	}
	enc, err := platform.ProtectSecret(seed)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "can't protect the key")
		return
	}
	t := &config.PushTarget{Relay: relay, To: pushrelay.ToOfSeed(seed), Key: base64.StdEncoding.EncodeToString(enc),
		Box: in.Box, Updated: s.now().UTC()}
	for _, k := range []string{"alert", "left_behind", "notification"} {
		if slices.Contains(in.Kinds, k) {
			t.Kinds = append(t.Kinds, k)
		}
	}
	cfg, err := s.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if c.Devices[i].ID == p.DeviceID {
				c.Devices[i].Push = t
				return nil
			}
		}
		return errNotPaired
	})
	if err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	logf("push: %s registered for iPhone push (%s…)", p.Name, t.To[:6])
	writeJSON(w, http.StatusOK, map[string]any{"to": t.To, "on": cfg.Labs.IOSPush, "extraKinds": true})
}

// deletePush: DELETE /api/push from a paired phone: no more pushes to it.
func (s *Server) deletePush(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	if p.Local {
		writeErr(w, http.StatusForbidden, "only paired phones")
		return
	}
	s.dropPush(p.DeviceID, "")
	ok(w)
}

// dropPush forgets a phone's push target (only the one with that relay address, unless to is "").
func (s *Server) dropPush(id, to string) {
	_, _ = s.cfg.Update(func(c *config.Config) error {
		for i := range c.Devices {
			if d := &c.Devices[i]; d.ID == id && d.Push != nil && (to == "" || d.Push.To == to) {
				d.Push = nil
			}
		}
		return nil
	})
}

// getPush: GET /api/push (this PC) → {on, phones: [{id, name, relay, to, last?}]}.
func (s *Server) getPush(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get()
	type phone struct {
		ID    string       `json:"id"`
		Name  string       `json:"name"`
		Relay string       `json:"relay"`
		To    string       `json:"to"`
		Last  *pushOutcome `json:"last,omitempty"`
	}
	out := []phone{}
	s.ipush.mu.Lock()
	for _, d := range cfg.Devices {
		if d.Push != nil {
			ph := phone{ID: d.ID, Name: d.Name, Relay: d.Push.Relay, To: d.Push.To}
			if o, ok := s.ipush.last[d.ID]; ok {
				ph.Last = &o
			}
			out = append(out, ph)
		}
	}
	s.ipush.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"on": cfg.Labs.IOSPush, "phones": out})
}

// agentPush sends m to every iPhone with a push target: kind "question" (an alert) or "call" (a PushKit call where
// the phone registered one, else a time-sensitive alert). It returns at once; delivery runs in the background.
func (s *Server) agentPush(kind string, m AgentMsg) {
	targets := s.pushTargets()
	if len(targets) == 0 {
		return
	}
	cfg, now := s.cfg.Get(), s.now()
	msg := pushrelay.Message{V: 1, Kind: kind, ID: m.ID, PC: cfg.ID, PCName: cfg.Name, Agent: m.Agent, Title: m.Title,
		Body: m.Body, Form: len(m.Questions) > 0, Options: m.Options, AllowText: m.AllowText, Reason: m.CallReason, Priority: m.Call == "priority",
		Sent: now.Unix()}
	ttl := 0
	if !m.Expires.IsZero() {
		msg.Expires = m.Expires.Unix()
		ttl = int(min(max(m.Expires.Sub(now), time.Minute), pushMaxTTL) / time.Second)
	}
	if kind == "call" {
		msg.Ring = max(m.Rings, 1)
	}
	pt, err := msg.Marshal()
	if err != nil {
		logf("push: %v", err)
		return
	}
	relayKind := pushrelay.KindAlert
	if kind == "call" {
		relayKind = pushrelay.KindCall
	}
	s.pushTo(targets, kind, relayKind, pt, m.ID, ttl)
}

// pushTo seals the plaintext pt to each target's box key and sends it through its relay in the background. kind is
// what GET /api/push records; collapse is the message id a later push of the same message replaces (44.5).
func (s *Server) pushTo(targets []config.Device, kind, relayKind string, pt []byte, collapse string, ttl int) {
	ps := s.pushInit()
	for _, d := range targets {
		key, ok := s.pushKey(d.Push)
		if !ok {
			s.pushOutcome(d.ID, kind, "the stored key can't be read: pair the iPhone again")
			continue
		}
		pub, _ := base64.RawURLEncoding.DecodeString(d.Push.Box)
		box, err := pushrelay.Seal(pub, relayKind, d.Push.To, pt)
		if err != nil {
			s.pushOutcome(d.ID, kind, err.Error())
			continue
		}
		req := pushrelay.PushRequest{Kind: relayKind, Box: box, Collapse: pushrelay.CollapseID(key.Seed(), collapse), TTL: ttl}
		select {
		case ps.slots <- struct{}{}:
		default: // the relay is slow or down and pushes pile up: drop this one, the inboxes have it
			logf("push: %d pushes in flight, dropped one to %s", pushMaxSending, d.ID)
			s.pushOutcome(d.ID, kind, "too many pushes in flight")
			continue
		}
		id, relay, to := d.ID, d.Push.Relay, d.Push.To
		if !s.goBG(func() { defer func() { <-ps.slots }(); s.pushSend(ps.ctx, id, relay, to, key, kind, req) }) {
			<-ps.slots
		}
	}
}

// pushSend posts one push, trying again while the relay or the network has trouble. When the relay says the
// phone is gone (the app was removed, or it unregistered), the target is forgotten until the phone registers
// again. A push that never gets through changes nothing else: the message waits in the Agent inbox and the
// phone's inbox, and the app shows it when it next opens.
//
// Only what can't deliver twice is tried again (pushrelay.Retryable): the relay answered 429 or 5xx, or the
// connection never opened. A timeout after the request went out is final.
func (s *Server) pushSend(stop context.Context, id, relay, to string, key ed25519.PrivateKey, kind string, req pushrelay.PushRequest) {
	var err error
	for i := 0; ; i++ {
		ctx, cancel := context.WithTimeout(stop, pushTimeout)
		_, err = pushClient.Push(ctx, relay, key, req)
		cancel()
		if err == nil || !pushrelay.Retryable(err) || i >= len(pushRetry) || stop.Err() != nil {
			break
		}
		if re, ok := err.(*pushrelay.Error); ok && re.RetryAfter > time.Minute {
			break // rate limited for a while: this push is stale by then
		}
		select {
		case <-time.After(pushRetry[i]):
		case <-stop.Done():
		}
	}
	switch {
	case err == nil:
		s.pushOutcome(id, kind, "")
	case pushrelay.Gone(err):
		logf("push: the relay no longer knows %s (%v); stopped pushing to it", id, err)
		s.dropPush(id, to)
		s.pushOutcome(id, kind, "the iPhone is no longer registered: open Orbithread on it")
	default:
		logf("push to %s failed: %v", id, err)
		s.pushOutcome(id, kind, err.Error())
	}
}

func (s *Server) pushOutcome(id, kind, errText string) {
	s.ipush.mu.Lock()
	defer s.ipush.mu.Unlock()
	if s.ipush.last == nil {
		s.ipush.last = map[string]pushOutcome{}
	}
	s.ipush.last[id] = pushOutcome{At: s.now().UTC(), Kind: kind, OK: errText == "", Error: errText}
}

// pushKey unprotects a target's signing key.
func (s *Server) pushKey(t *config.PushTarget) (ed25519.PrivateKey, bool) {
	raw, err := base64.StdEncoding.DecodeString(t.Key)
	if err != nil {
		return nil, false
	}
	seed, err := platform.UnprotectSecret(raw)
	if err != nil || len(seed) != ed25519.SeedSize || pushrelay.ToOfSeed(seed) != t.To {
		return nil, false
	}
	return ed25519.NewKeyFromSeed(seed), true
}
