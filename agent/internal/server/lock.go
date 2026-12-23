// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Dashboard app lock (PROTOCOL 15, 19.4). A locked dashboard session may only unlock: with the PIN (≥ 6 digits;
// wrong PINs back off exponentially, persisted across restarts) or with Windows Hello. In Hello mode the PIN
// is accepted only while Hello is unavailable, and a Hello prompt needs a fresh nonce issued to the same
// window session (POST /api/app/hello), so nothing but the Orbit window can raise it.

const (
	pinPrefix    = "pbkdf2-sha256-v2" // PINs of ≥ 6 digits
	legacyPrefix = "pbkdf2-sha256"    // PINs set before PROTOCOL 19 (4–8 digits)
	minPIN       = 6
	maxPIN       = 16
	legacyPIN    = 4 // PINs set before PROTOCOL 19 still unlock once, then must be replaced
	freeTries    = 3 // wrong PINs before the backoff starts
	firstBackoff = 30 * time.Second
	maxBackoff   = time.Hour
	helloTimeout = 4 * time.Minute
	nonceTTL     = 60 * time.Second
	lockFile     = "lock.json"
)

// pinIter is the PBKDF2 work factor (OWASP 2023 for SHA-256); tests lower it.
var pinIter = 600_000

func digits(p string) bool {
	for i := 0; i < len(p); i++ {
		if p[i] < '0' || p[i] > '9' {
			return false
		}
	}
	return p != ""
}

// validPIN: what a new PIN must be (6–16 digits).
func validPIN(p string) bool { return len(p) >= minPIN && len(p) <= maxPIN && digits(p) }

// pinShaped: what is worth checking against the stored hash (also the 4–5 digit PINs of older versions).
func pinShaped(p string) bool { return len(p) >= legacyPIN && len(p) <= maxPIN && digits(p) }

var b64 = base64.RawStdEncoding

// hashPIN returns "pbkdf2-sha256-v2$<iter>$<salt>$<hash>" (unpadded base64).
func hashPIN(pin string, iter int) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := pbkdf2.Key(sha256.New, pin, salt, iter, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s$%d$%s$%s", pinPrefix, iter, b64.EncodeToString(salt), b64.EncodeToString(dk)), nil
}

// legacyHash: the stored PIN predates the 6-digit minimum (its length is unknown until it is typed).
func legacyHash(stored string) bool { return strings.HasPrefix(stored, legacyPrefix+"$") }

// verifyPIN checks pin against a hashPIN (or legacy) string in constant time.
func verifyPIN(pin, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || (parts[0] != pinPrefix && parts[0] != legacyPrefix) {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		return false
	}
	salt, err1 := b64.DecodeString(parts[2])
	want, err2 := b64.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(want) < 16 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pin, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// backoff is the wait after the n-th wrong PIN in a row: none for the first 3, then 30 s doubling up to 1 h.
func backoff(n int) time.Duration {
	if n < freeTries {
		return 0
	}
	d := firstBackoff
	for i := freeTries; i < n && d < maxBackoff; i++ {
		d *= 2
	}
	return min(d, maxBackoff)
}

// lockState is persisted in lock.json next to config.json.
type lockState struct {
	Fails   int       `json:"fails"`
	Until   time.Time `json:"until"`
	WeakPIN bool      `json:"weakPin,omitempty"` // the stored PIN is shorter than 6 digits: must be replaced
}

type helloNonce struct {
	hash string
	exp  time.Time
}

// lockGuard counts wrong PINs. mu also serialises attempts, so parallel requests can't try more PINs than the
// backoff allows.
type lockGuard struct {
	mu     sync.Mutex
	path   string // lock.json; "" = memory only
	loaded bool
	st     lockState
	nonces map[string]helloNonce // dashboard session cookie hash → Hello nonce
	hello  sync.Mutex            // one Windows Hello prompt at a time
}

// load reads the persisted state once. Caller holds mu.
func (g *lockGuard) load(path string) {
	if g.loaded {
		return
	}
	g.loaded, g.path = true, path
	if path == "" {
		return
	}
	if data, err := os.ReadFile(path); err == nil {
		var st lockState
		if json.Unmarshal(data, &st) == nil && st.Fails >= 0 {
			g.st = st
		}
	}
}

// save persists the state. Caller holds mu.
func (g *lockGuard) save() {
	if g.path == "" {
		return
	}
	data, _ := json.Marshal(g.st)
	tmp := g.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		err = os.Rename(tmp, g.path)
		if err != nil {
			os.Remove(tmp)
			logf("app lock: couldn't save the attempt counter: %v", err)
		}
	}
}

// wait is how long PIN attempts are refused from now.
func (g *lockGuard) wait(now time.Time) time.Duration { return max(g.st.Until.Sub(now), 0) }

// fail records a wrong PIN and returns the wait before the next attempt.
func (g *lockGuard) fail(now time.Time) time.Duration {
	g.st.Fails++
	d := backoff(g.st.Fails)
	g.st.Until = now.Add(d)
	g.save()
	return d
}

// succeed clears the counter and records whether the PIN that matched is too short.
func (g *lockGuard) succeed(weak bool) {
	g.st.Fails, g.st.Until, g.st.WeakPIN = 0, time.Time{}, weak
	g.save()
}

// lockedGuard returns the loaded guard, locked; call the returned func to unlock.
func (s *Server) lockedGuard() (*lockGuard, func()) {
	g := &s.guard
	g.mu.Lock()
	path := ""
	if p := s.cfg.Path(); p != "" {
		path = filepath.Join(filepath.Dir(p), lockFile)
	}
	g.load(path)
	return g, g.mu.Unlock
}

func waitText(d time.Duration) string {
	if d >= 2*time.Minute {
		return fmt.Sprintf("%d min", int((d+time.Minute-1)/time.Minute))
	}
	return fmt.Sprintf("%d s", int((d+time.Second-1)/time.Second))
}

// dashboardRequest: the Orbit window on this PC (loopback, Host 127.0.0.1/localhost:<port>, same-origin JSON).
// Requiring application/json makes a cross-site form post impossible without a CORS preflight, which fails.
func (s *Server) dashboardRequest(r *http.Request) bool {
	if !s.dashboardHost(r) {
		return false
	}
	port := ":" + strconv.Itoa(s.opt.Port)
	if o := r.Header.Get("Origin"); o != "" && o != "http://127.0.0.1"+port && !strings.EqualFold(o, "http://localhost"+port) {
		return false
	}
	if p := peerOf(r); p != nil && !p.Local {
		return false
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return ct == "application/json"
}

// sessionHash identifies the request's dashboard session ("" without the cookie).
func sessionHash(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return ""
	}
	return auth.HashToken(c.Value)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.handleMissing("POST /api/app/hello", "/api/app/hello", s.sessionAny(s.helloChallenge))
	})
}

// helloChallenge: POST /api/app/hello → {"nonce"}, valid 60 s for one {"hello":true,"nonce"} unlock from the
// same dashboard session (route it like unlock: the local session, locked or not).
func (s *Server) helloChallenge(w http.ResponseWriter, r *http.Request) {
	if !s.dashboardRequest(r) {
		writeErr(w, http.StatusForbidden, "only available in the Orbithread window on this PC")
		return
	}
	sh := sessionHash(r)
	if sh == "" {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if s.cfg.Get().Lock.Mode != config.LockHello {
		writeErr(w, http.StatusBadRequest, "Windows Hello isn't turned on for Orbithread")
		return
	}
	nonce := auth.NewToken()
	now := s.opt.Now()
	g, unlock := s.lockedGuard()
	if g.nonces == nil {
		g.nonces = map[string]helloNonce{}
	}
	for k, n := range g.nonces {
		if now.After(n.exp) {
			delete(g.nonces, k)
		}
	}
	g.nonces[sh] = helloNonce{hash: auth.HashToken(nonce), exp: now.Add(nonceTTL)}
	unlock()
	writeJSON(w, http.StatusOK, map[string]string{"nonce": nonce})
}

// takeNonce consumes the Hello nonce of session sh.
func (s *Server) takeNonce(sh, nonce string) bool {
	g, unlock := s.lockedGuard()
	defer unlock()
	n, ok := g.nonces[sh]
	delete(g.nonces, sh)
	return ok && sh != "" && nonce != "" && !s.opt.Now().After(n.exp) &&
		subtle.ConstantTimeCompare([]byte(n.hash), []byte(auth.HashToken(nonce))) == 1
}

// unlock: POST /api/app/unlock {"pin"} | {"hello":true,"nonce"} → {"ok":true,"mustChangePin"?}; marks the
// dashboard session unlocked.
func (s *Server) unlock(w http.ResponseWriter, r *http.Request) {
	if !s.dashboardRequest(r) {
		writeErr(w, http.StatusForbidden, "only available in the Orbithread window on this PC")
		return
	}
	var in struct {
		PIN   string `json:"pin"`
		Hello bool   `json:"hello"`
		Nonce string `json:"nonce"`
	}
	if !decode(w, r, &in) {
		return
	}
	cfg := s.cfg.Get()
	if !cfg.Locked() {
		writeErr(w, http.StatusConflict, "Orbithread isn't locked")
		return
	}
	if in.Hello {
		s.unlockHello(w, r, cfg, in.Nonce)
		return
	}
	if cfg.Lock.Mode == config.LockHello && s.opt.HelloAvailable() {
		writeErr(w, http.StatusConflict, "use Windows Hello to unlock Orbithread")
		return
	}
	g, unlock := s.lockedGuard()
	defer unlock()
	now := s.opt.Now()
	if wait := g.wait(now); wait > 0 {
		writeErr(w, http.StatusTooManyRequests, "Too many wrong PINs — try again in "+waitText(wait))
		return
	}
	if !pinShaped(in.PIN) || !verifyPIN(in.PIN, cfg.Lock.PinHash) {
		if wait := g.fail(now); wait > 0 {
			logf("app lock: %d wrong PINs in a row, waiting %s", g.st.Fails, wait)
			writeErr(w, http.StatusTooManyRequests, "Wrong PIN — try again in "+waitText(wait))
			return
		}
		left := freeTries - g.st.Fails
		writeErr(w, http.StatusUnauthorized, fmt.Sprintf("Wrong PIN · %d %s left before a wait", left, map[bool]string{true: "try", false: "tries"}[left == 1]))
		return
	}
	weak := !validPIN(in.PIN)
	g.succeed(weak)
	s.SessionUnlock(r)
	logf("app lock: unlocked (PIN)")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mustChangePin": weak})
}

func (s *Server) unlockHello(w http.ResponseWriter, r *http.Request, cfg config.Config, nonce string) {
	if cfg.Lock.Mode != config.LockHello {
		writeErr(w, http.StatusBadRequest, "Windows Hello isn't turned on for Orbithread")
		return
	}
	if !s.takeNonce(sessionHash(r), nonce) {
		writeErr(w, http.StatusForbidden, "this Windows Hello request has expired — try again")
		return
	}
	if !s.guard.hello.TryLock() {
		writeErr(w, http.StatusConflict, "Windows Hello is already open")
		return
	}
	defer s.guard.hello.Unlock()
	rc := http.NewResponseController(w) // the prompt may stay open longer than the server timeouts
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Now().Add(helloTimeout + 10*time.Second))
	ok, err := s.opt.VerifyUser("Unlock Orbithread")
	switch {
	case errors.Is(err, platform.ErrUnsupported):
		writeErr(w, http.StatusConflict, "Windows Hello isn't available — use your PIN")
	case err != nil:
		writeErr(w, http.StatusInternalServerError, err.Error())
	case !ok:
		writeErr(w, http.StatusUnauthorized, "Windows Hello didn't confirm it's you")
	default:
		s.SessionUnlock(r)
		logf("app lock: unlocked (Windows Hello)")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

// putLock sets the lock: {"mode":"off"|"pin"|"hello","pin":"123456"}. A PIN (6–16 digits) is required the
// first time and whenever the stored one predates the 6-digit minimum (Windows Hello falls back to it).
func (s *Server) putLock(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode string  `json:"mode"`
		PIN  *string `json:"pin"`
	}
	if !decode(w, r, &in) {
		return
	}
	cur := s.cfg.Get().Lock
	g, unlock := s.lockedGuard()
	defer unlock()
	next := config.Lock{Mode: in.Mode}
	switch in.Mode {
	case config.LockOff:
	case config.LockPIN, config.LockHello:
		switch {
		case in.PIN != nil:
			if !validPIN(*in.PIN) {
				writeErr(w, http.StatusBadRequest, "the PIN must be 6–16 digits")
				return
			}
			h, err := hashPIN(*in.PIN, pinIter)
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			next.PinHash = h
		case cur.PinHash != "" && !g.st.WeakPIN && !legacyHash(cur.PinHash):
			next.PinHash = cur.PinHash
		case cur.PinHash != "":
			writeErr(w, http.StatusBadRequest, "choose a new PIN of at least 6 digits")
			return
		default:
			writeErr(w, http.StatusBadRequest, "choose a PIN (6–16 digits)")
			return
		}
		if in.Mode == config.LockHello && !s.opt.HelloAvailable() {
			writeErr(w, http.StatusConflict, "Windows Hello isn't set up on this PC (Settings → Accounts → Sign-in options)")
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, `mode must be "off", "pin" or "hello"`)
		return
	}
	if _, err := s.cfg.Update(func(c *config.Config) error { c.Lock = next; return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	g.succeed(false) // a kept PIN is never weak (see above)
	logf("app lock: %s", next.Mode)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mode": next.Mode})
}

// LockState reports the app lock for the boot JSON / status: mustChangePin when the stored PIN is too short.
func (s *Server) LockState() (mustChangePin bool) {
	g, unlock := s.lockedGuard()
	defer unlock()
	return g.st.WeakPIN && s.cfg.Get().Locked()
}
