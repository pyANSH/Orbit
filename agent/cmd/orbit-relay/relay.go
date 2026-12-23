// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/pushrelay"
)

// The relay (PROTOCOL 44.2): phones store their APNs tokens under per-pair addresses, PCs post sealed payloads to
// those addresses, and the relay hands them to APNs. It never sees what a push says nor which PC sent it.

const (
	maxBody         = 8 << 10
	maxPerToken     = 8 // pair addresses one APNs token keeps (one per paired PC); a new one pushes out the least used
	replayKeep      = 2 * pushrelay.SignSkew
	replayMax       = 200_000 // remembered signatures (beyond: 503 until older ones expire)
	bucketMax       = 200_000 // rate-limit buckets
	sweepStep       = 32      // map entries looked at per request when forgetting old ones
	saveDelay       = time.Second
	defaultAlertTTL = 30 * time.Minute
	maxTTL          = 24 * time.Hour
)

// Device is one stored pair address.
type Device struct {
	Key           string    `json:"key"` // base64url Ed25519 public key
	Env           string    `json:"env"`
	Token         string    `json:"token"`
	VoIPToken     string    `json:"voipToken,omitempty"`
	ActivityToken string    `json:"activityToken,omitempty"`
	Updated       time.Time `json:"updated"`
	Used          time.Time `json:"used,omitzero"` // the last push (what "least used" goes by)
}

func (d *Device) lastUse() time.Time {
	if d.Used.After(d.Updated) {
		return d.Used
	}
	return d.Updated
}

// Limits are the relay's abuse limits (token buckets: a burst, then one more every Every).
type Limits struct {
	PushBurst, CallBurst, TokenBurst, RegisterBurst, NewPairBurst, IPBurst int
	PushEvery, CallEvery, TokenEvery, RegisterEvery, NewPairEvery, IPEvery time.Duration
	MaxDevices                                                             int
}

// DefaultLimits: per pair 20 pushes then 1 a minute, 3 calls then 1 every 10 minutes; per phone (APNs token, over
// all its pairs) 40 then 1 every 30 s, and 4 new pairs then 1 every 15 minutes; per client address 10
// registrations then 1 every 2 minutes, and 120 signed requests then 4 a second (checked before the signature).
var DefaultLimits = Limits{PushBurst: 20, PushEvery: time.Minute, CallBurst: 3, CallEvery: 10 * time.Minute,
	TokenBurst: 40, TokenEvery: 30 * time.Second, RegisterBurst: 10, RegisterEvery: 2 * time.Minute,
	NewPairBurst: 4, NewPairEvery: 15 * time.Minute, IPBurst: 120, IPEvery: 250 * time.Millisecond, MaxDevices: 100_000}

// Relay is the HTTP handler.
type Relay struct {
	Topic  string // the app's bundle id
	Sender Sender
	Path   string // the JSON file the registrations live in ("" = memory only)
	Limits Limits
	Now    func() time.Time

	mu      sync.Mutex
	started time.Time                  // requests signed before this are refused (the replay cache is memory only)
	devices map[string]*Device         // by pair address
	byToken map[string]map[string]bool // APNs token → its pair addresses
	replay  map[[32]byte]time.Time     // signature hash → until
	buckets map[string]*bucket
	saving  bool       // a save is scheduled
	closed  bool       // Close: no more scheduled saves
	writeMu sync.Mutex // one file write at a time, in order
}

type bucket struct {
	tokens float64
	at     time.Time
	full   time.Time // when it is full again (then it is the same as no bucket)
}

func (rl *Relay) now() time.Time {
	if rl.Now != nil {
		return rl.Now()
	}
	return time.Now()
}

// Load reads the stored registrations.
func (rl *Relay) Load() error {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.initLocked()
	if rl.Path == "" {
		return nil
	}
	b, err := os.ReadFile(rl.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &rl.devices); err != nil {
		return err
	}
	if rl.devices == nil {
		rl.devices = map[string]*Device{}
	}
	for to, d := range rl.devices {
		rl.indexLocked(to, d.Token, true)
	}
	return nil
}

func (rl *Relay) initLocked() {
	if rl.devices == nil {
		rl.devices, rl.byToken = map[string]*Device{}, map[string]map[string]bool{}
		rl.replay, rl.buckets = map[[32]byte]time.Time{}, map[string]*bucket{}
		rl.started = rl.now()
	}
}

func (rl *Relay) indexLocked(to, token string, add bool) {
	set := rl.byToken[token]
	if add {
		if set == nil {
			set = map[string]bool{}
			rl.byToken[token] = set
		}
		set[to] = true
		return
	}
	delete(set, to)
	if len(set) == 0 {
		delete(rl.byToken, token)
	}
}

func (rl *Relay) deleteLocked(to string) {
	if d := rl.devices[to]; d != nil {
		rl.indexLocked(to, d.Token, false)
		delete(rl.devices, to)
	}
}

// saveLocked schedules a save: at most one a second, written outside the request's lock.
func (rl *Relay) saveLocked() {
	if rl.Path == "" || rl.saving || rl.closed {
		return
	}
	rl.saving = true
	time.AfterFunc(saveDelay, func() { _ = rl.Flush() })
}

// Close writes what is pending and stops scheduled saves.
func (rl *Relay) Close() error {
	rl.mu.Lock()
	rl.closed = true
	rl.mu.Unlock()
	return rl.Flush()
}

// Flush writes the registrations now, atomically, readable by this user only (they hold device tokens).
func (rl *Relay) Flush() error {
	if rl.Path == "" {
		return nil
	}
	rl.writeMu.Lock()
	defer rl.writeMu.Unlock()
	rl.mu.Lock()
	b, err := json.Marshal(rl.devices)
	rl.saving = false
	rl.mu.Unlock()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(rl.Path), ".orbit-relay-*")
	if err == nil {
		_, err = tmp.Write(b)
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Chmod(tmp.Name(), 0o600)
		}
		if err == nil {
			err = os.Rename(tmp.Name(), rl.Path)
		}
		if err != nil {
			os.Remove(tmp.Name())
		}
	}
	if err != nil {
		log.Printf("can't save registrations: %v", err)
	}
	return err
}

// allowLocked takes one from the bucket named key; false (and the wait) when it's empty, or when the relay keeps
// too many buckets already.
func (rl *Relay) allowLocked(key string, burst int, every time.Duration, now time.Time) (bool, time.Duration) {
	b := rl.buckets[key]
	if b == nil {
		if len(rl.buckets) >= bucketMax {
			return false, time.Minute
		}
		b = &bucket{tokens: float64(burst), at: now}
		rl.buckets[key] = b
	}
	b.tokens = min(float64(burst), b.tokens+float64(now.Sub(b.at))/float64(every))
	b.at = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) * float64(every))
	}
	b.tokens--
	b.full = now.Add(time.Duration((float64(burst) - b.tokens) * float64(every)))
	return true, 0
}

// sweepLocked forgets a few expired signatures and refilled buckets per request (Go's map order is random, so
// every entry comes up over time) instead of walking the whole maps under the lock.
func (rl *Relay) sweepLocked(now time.Time) {
	n := 0
	for k, t := range rl.replay {
		if now.After(t) {
			delete(rl.replay, k)
		}
		if n++; n >= sweepStep {
			break
		}
	}
	n = 0
	for k, b := range rl.buckets {
		if !now.Before(b.full) {
			delete(rl.buckets, k)
		}
		if n++; n >= sweepStep {
			break
		}
	}
}

func sigKey(sig []byte) [32]byte { return sha256.Sum256(sig) }

// seenLocked reports whether a signature was used already (a replayed request).
func (rl *Relay) seenLocked(sig []byte, now time.Time) bool {
	t, ok := rl.replay[sigKey(sig)]
	return ok && now.Before(t)
}

// rememberLocked records an accepted request's signature; false when the cache is full.
func (rl *Relay) rememberLocked(sig []byte, now time.Time) bool {
	if len(rl.replay) >= replayMax {
		return false
	}
	rl.replay[sigKey(sig)] = now.Add(replayKeep)
	return true
}

func (rl *Relay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rl.mu.Lock()
	rl.initLocked()
	rl.mu.Unlock()
	switch {
	case r.URL.Path == "/v1/health" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "topic": rl.Topic, "version": 1})
	case r.URL.Path == "/v1/devices" && r.Method == http.MethodPut:
		rl.register(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1/devices/") && r.Method == http.MethodDelete:
		rl.unregister(w, r, strings.TrimPrefix(r.URL.Path, "/v1/devices/"))
	case r.URL.Path == "/v1/push" && r.Method == http.MethodPost:
		rl.push(w, r)
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "body too large")
		return nil, false
	}
	return b, true
}

func validToken(s string, required bool) bool {
	if s == "" {
		return !required
	}
	_, err := hex.DecodeString(s)
	return err == nil && len(s) >= 32 && len(s) <= 400
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// gate runs the checks every signed request goes through before its signature is verified: the client address's
// bucket (so bad signatures cost the sender, not the relay) and the time (nothing signed before this relay
// started: its replay cache starts empty). The bucket key is "ip:" or "reg:" for registrations.
func (rl *Relay) gate(w http.ResponseWriter, r *http.Request, register bool) bool {
	now := rl.now()
	rl.mu.Lock()
	rl.sweepLocked(now)
	ok, wait := rl.allowLocked("ip:"+clientIP(r), rl.Limits.IPBurst, rl.Limits.IPEvery, now)
	if ok && register {
		ok, wait = rl.allowLocked("reg:"+clientIP(r), rl.Limits.RegisterBurst, rl.Limits.RegisterEvery, now)
	}
	started := rl.started
	rl.mu.Unlock()
	if !ok {
		tooMany(w, wait)
		return false
	}
	if at := pushrelay.SignedAt(r); at.Before(started.Truncate(time.Second)) {
		writeErr(w, http.StatusUnauthorized, "signed before the relay started: sign it again")
		return false
	}
	return true
}

// accept finishes the signature checks under the lock: not a replay, and remembered. false = answered.
func (rl *Relay) acceptLocked(w http.ResponseWriter, sig []byte, now time.Time) bool {
	if rl.seenLocked(sig, now) {
		writeErr(w, http.StatusUnauthorized, "replayed request")
		return false
	}
	if !rl.rememberLocked(sig, now) {
		w.Header().Set("Retry-After", "10")
		writeErr(w, http.StatusServiceUnavailable, "busy")
		return false
	}
	return true
}

// register: PUT /v1/devices {key, env, token, voipToken?, activityToken?}, signed with key → {to}.
func (rl *Relay) register(w http.ResponseWriter, r *http.Request) {
	if !rl.gate(w, r, true) {
		return
	}
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	var in pushrelay.Registration
	if err := json.Unmarshal(body, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	pub, err := base64.RawURLEncoding.DecodeString(in.Key)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		writeErr(w, http.StatusBadRequest, "key must be a base64url Ed25519 public key")
		return
	}
	if in.Env != "production" && in.Env != "sandbox" {
		writeErr(w, http.StatusBadRequest, `env must be "production" or "sandbox"`)
		return
	}
	if !validToken(in.Token, true) || !validToken(in.VoIPToken, false) || !validToken(in.ActivityToken, false) {
		writeErr(w, http.StatusBadRequest, "tokens must be hex")
		return
	}
	now := rl.now()
	sig, err := pushrelay.Verify(r, pub, body, now)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	to := pushrelay.To(pub)
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if rl.seenLocked(sig, now) {
		writeErr(w, http.StatusUnauthorized, "replayed request")
		return
	}
	old := rl.devices[to]
	if old == nil && len(rl.devices) >= rl.Limits.MaxDevices {
		writeErr(w, http.StatusServiceUnavailable, "relay is full")
		return
	}
	if old == nil || old.Token != in.Token { // a new pair for this phone
		if ok, wait := rl.allowLocked("newpair:"+in.Token, rl.Limits.NewPairBurst, rl.Limits.NewPairEvery, now); !ok {
			tooMany(w, wait)
			return
		}
	}
	if !rl.acceptLocked(w, sig, now) {
		return
	}
	if old != nil {
		rl.indexLocked(to, old.Token, false)
	}
	// A phone keeps at most maxPerToken pairs: the least used goes (the answer is the same either way, so a caller
	// learns nothing about the phone's other pairs).
	if set := rl.byToken[in.Token]; len(set) >= maxPerToken {
		var lru string
		for t := range set {
			if lru == "" || rl.devices[t].lastUse().Before(rl.devices[lru].lastUse()) {
				lru = t
			}
		}
		rl.deleteLocked(lru)
	}
	rl.devices[to] = &Device{Key: in.Key, Env: in.Env, Token: in.Token, VoIPToken: in.VoIPToken,
		ActivityToken: in.ActivityToken, Updated: now.UTC()}
	rl.indexLocked(to, in.Token, true)
	rl.saveLocked()
	writeJSON(w, http.StatusOK, map[string]string{"to": to})
}

// unregister: DELETE /v1/devices/{to}, signed with that pair's key.
func (rl *Relay) unregister(w http.ResponseWriter, r *http.Request, to string) {
	if !rl.gate(w, r, false) {
		return
	}
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	now := rl.now()
	rl.mu.Lock()
	defer rl.mu.Unlock()
	d := rl.devices[to]
	if d == nil {
		writeErr(w, http.StatusNotFound, "not registered")
		return
	}
	pub, _ := base64.RawURLEncoding.DecodeString(d.Key)
	sig, err := pushrelay.Verify(r, pub, body, now)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if !rl.acceptLocked(w, sig, now) {
		return
	}
	rl.deleteLocked(to)
	rl.saveLocked()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// push: POST /v1/push {to, kind, priority, ciphertext, collapse?, ttl?}, signed with the pair's key → {sent, id}.
func (rl *Relay) push(w http.ResponseWriter, r *http.Request) {
	if !rl.gate(w, r, false) {
		return
	}
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	var in pushrelay.PushRequest
	if err := json.Unmarshal(body, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if in.Kind != pushrelay.KindAlert && in.Kind != pushrelay.KindCall && in.Kind != pushrelay.KindUpdate {
		writeErr(w, http.StatusBadRequest, "kind must be alert, call or update")
		return
	}
	if in.Priority != "" && in.Priority != "high" && in.Priority != "normal" {
		writeErr(w, http.StatusBadRequest, "priority must be high or normal")
		return
	}
	if in.Box == "" || len(in.Box) > pushrelay.MaxBox() || len(in.Collapse) > 64 || in.TTL < 0 {
		writeErr(w, http.StatusBadRequest, "ciphertext missing or too long, or collapse over 64 bytes")
		return
	}
	if _, err := base64.RawURLEncoding.DecodeString(in.Box); err != nil {
		writeErr(w, http.StatusBadRequest, "ciphertext must be base64url")
		return
	}
	now := rl.now()
	rl.mu.Lock()
	d := rl.devices[in.To]
	if d == nil {
		rl.mu.Unlock()
		writeErr(w, http.StatusGone, "not registered")
		return
	}
	pub, _ := base64.RawURLEncoding.DecodeString(d.Key)
	sig, err := pushrelay.Verify(r, pub, body, now)
	if err != nil {
		rl.mu.Unlock()
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	if rl.seenLocked(sig, now) {
		rl.mu.Unlock()
		writeErr(w, http.StatusUnauthorized, "replayed request")
		return
	}
	burst, every := rl.Limits.PushBurst, rl.Limits.PushEvery
	if in.Kind == pushrelay.KindCall {
		burst, every = rl.Limits.CallBurst, rl.Limits.CallEvery
	}
	if ok, wait := rl.allowLocked(in.Kind+":"+in.To, burst, every, now); !ok {
		rl.mu.Unlock()
		tooMany(w, wait)
		return
	}
	if ok, wait := rl.allowLocked("token:"+d.Token, rl.Limits.TokenBurst, rl.Limits.TokenEvery, now); !ok {
		rl.mu.Unlock()
		tooMany(w, wait)
		return
	}
	if !rl.acceptLocked(w, sig, now) {
		rl.mu.Unlock()
		return
	}
	d.Used = now.UTC()
	dev := *d
	rl.mu.Unlock()

	for {
		n, err := rl.notification(dev, in, now)
		if err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		res, err := rl.Sender.Send(r.Context(), n)
		if err != nil {
			log.Printf("apns: %v", err)
			writeErr(w, http.StatusBadGateway, "APNs unreachable")
			return
		}
		switch {
		case res.Status == http.StatusOK:
			writeJSON(w, http.StatusOK, pushrelay.PushResult{Sent: n.PushType, ID: res.ID})
			return
		case res.Status == http.StatusGone || res.Reason == "BadDeviceToken" || res.Reason == "Unregistered" ||
			res.Reason == "ExpiredToken":
			// Only the rejected token goes. Without its alert token a pair is useless and is forgotten; a dead
			// PushKit token turns the call into an alert, tried right away.
			switch rl.dropToken(in.To, n.Token) {
			case "token":
				writeErr(w, http.StatusGone, "the phone is no longer registered ("+res.Reason+")")
				return
			case "voip":
				dev.VoIPToken = ""
				continue
			case "": // the phone registered a new token meanwhile
				writeErr(w, http.StatusServiceUnavailable, "the phone's token changed: try again")
				return
			default:
				writeErr(w, http.StatusConflict, "no Live Activity registered ("+res.Reason+")")
				return
			}
		case res.Status == http.StatusTooManyRequests:
			tooMany(w, time.Minute)
			return
		case res.Status >= 500:
			writeErr(w, http.StatusBadGateway, "APNs: "+res.Reason)
			return
		default:
			log.Printf("apns: %d %s for %s…", res.Status, res.Reason, short(in.To))
			writeErr(w, http.StatusUnprocessableEntity, "APNs refused the push: "+res.Reason)
			return
		}
	}
}

// dropToken clears the token APNs rejected from a pair and says which it was ("token" deletes the pair).
func (rl *Relay) dropToken(to, token string) string {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	d := rl.devices[to]
	which := ""
	switch {
	case d == nil:
		return "token"
	case token == d.Token:
		rl.deleteLocked(to)
		which = "token"
	case token == d.VoIPToken:
		d.VoIPToken, which = "", "voip"
	case token == d.ActivityToken:
		d.ActivityToken, which = "", "activity"
	}
	rl.saveLocked()
	return which
}

// notification builds the APNs request for a push. The relay adds only fixed placeholder text and the pair address
// ("t", the box's associated data); the Notification Service Extension replaces the text with the decrypted content.
func (rl *Relay) notification(d Device, in pushrelay.PushRequest, now time.Time) (Notification, error) {
	n := Notification{Token: d.Token, Topic: rl.Topic, PushType: "alert", Priority: 10, CollapseID: in.Collapse,
		Sandbox: d.Env == "sandbox"}
	if in.Priority == "normal" {
		n.Priority = 5
	}
	ttl := defaultAlertTTL
	if in.TTL > 0 {
		ttl = time.Duration(min(in.TTL, int(maxTTL/time.Second))) * time.Second
	}
	n.Expiration = now.Add(ttl).Unix()
	var payload any
	alert := func() any {
		aps := map[string]any{"alert": map[string]string{"title": "Orbithread", "body": "New message"}, "mutable-content": 1,
			"sound": "default"}
		if n.Priority == 10 {
			aps["interruption-level"] = "time-sensitive"
		}
		return map[string]any{"aps": aps, "o": in.Box, "t": in.To}
	}
	switch in.Kind {
	case pushrelay.KindAlert:
		payload = alert()
	case pushrelay.KindCall:
		if d.VoIPToken == "" { // no PushKit on this phone (yet): a time-sensitive alert instead
			n.Priority = 10
			payload = alert()
			break
		}
		// PushKit: delivered now or never, and the app must report it to CallKit as a call
		n.Token, n.Topic, n.PushType, n.Priority, n.Expiration = d.VoIPToken, rl.Topic+".voip", "voip", 10, 0
		payload = map[string]any{"o": in.Box, "t": in.To}
	case pushrelay.KindUpdate:
		if d.ActivityToken == "" {
			return Notification{}, errors.New("no Live Activity registered")
		}
		n.Token, n.Topic, n.PushType = d.ActivityToken, rl.Topic+".push-type.liveactivity", "liveactivity"
		payload = map[string]any{"aps": map[string]any{"timestamp": now.Unix(), "event": "update",
			"content-state": map[string]string{"o": in.Box, "t": in.To}}}
	}
	n.Payload, _ = json.Marshal(payload)
	return n, nil
}

func tooMany(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(wait.Seconds()+0.999))))
	writeErr(w, http.StatusTooManyRequests, "rate limited")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
