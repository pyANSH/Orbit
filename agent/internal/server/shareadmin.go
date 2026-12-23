// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/screenhelper"
)

// The shared mouse on UAC prompts and admin windows. A Windows PC's unelevated Orbit can't put input on the secure
// desktop (UAC prompts, the sign-in screen), and Windows drops what it sends to a window run as administrator. The
// admin screen helper (screen_admin.go, PROTOCOL 48.4) runs as SYSTEM and reaches both, but only for a connection
// that proved the admin password. So when the mouse of another PC is here and the input needs the helper, this PC
// asks the helper for a challenge and sends it over the mouse link ("adminask"). The other PC answers it ("adminproof")
// with the key it keeps for this PC (config.ShareMouse.Admin), made once from the password the person typed there
// ("adminset"). This PC never holds the password or the key. The authorised connection is kept while the link lasts.
//
// Lines, both ways over the link:
//
//	adminset   {n}                  sharing PC: the person typed this PC's admin password; ask me now (n > 0)
//	adminask   {n, salt, it, nonce} this PC: prove the password (n: the adminset it answers, else 0)
//	adminproof {n, proof}           sharing PC: the proof (none: it has no key for this PC)
//	adminres   {n, ok, why, left}   this PC: how it went (why: wrong | locked | nokey | off | helper | timeout)

// shareHelloAdmin: "hello" and "enter" v from this version on: the admin lines above are understood.
const shareHelloAdmin = 6

const (
	shareAdminWait  = 20 * time.Second // an adminask waits this long for its proof (the first derives the key)
	shareAdminRetry = 30 * time.Second // after a failure other than a missing key, ask again no sooner
	shareAdminSetup = 45 * time.Second // the setup's request waits this long for adminres
)

// shareNeedsAdmin: tests say.
var shareNeedsAdmin = platform.ShareNeedsAdmin

// shareAdminIn is an incoming session's admin helper connection.
type shareAdminIn struct {
	mu      sync.Mutex
	c       *screenhelper.Client // authorised; nil: none yet
	busy    bool                 // an unlock is under way
	proof   chan []byte          // the open adminask's answer
	n       int                  // the open adminask's n
	noKey   bool                 // that PC has no (right) key: never asked again until it sets one
	failAt  time.Time
	waiting bool // input was held back for the unlock: on failure the mouse goes home
}

// adminCan: the helper is set up here with a password, and that PC's Orbit answers admin lines.
func (in *shareInSession) adminCan() bool {
	s := in.s
	if !s.adminReady() || !s.adminHelper().HasPassword() {
		return false
	}
	in.mu.Lock()
	v := in.backV
	in.mu.Unlock()
	return v >= shareHelloAdmin
}

// adminConn is the authorised helper connection, if there is one that works.
func (in *shareInSession) adminConn() *screenhelper.Client {
	a := &in.adm
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.c != nil && a.c.Broken() {
		a.c.Close()
		a.c = nil
		logf("sharemouse: the admin helper's connection for %s's mouse broke", in.p.Name)
	}
	return a.c
}

// adminStart unlocks the helper in the background: true when it is unlocked or being unlocked. setup (an adminset,
// n > 0) always asks; otherwise a missing key or a recent failure says no.
func (in *shareInSession) adminStart(n int, setup bool) bool {
	if !setup && !in.adminCan() {
		return false
	}
	a := &in.adm
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.busy:
		return true
	case !setup && a.c != nil && !a.c.Broken():
		return true
	case !setup && (a.noKey || !a.failAt.IsZero() && in.s.now().Sub(a.failAt) < shareAdminRetry):
		return false
	}
	a.busy = true
	go in.adminUnlock(n)
	return true
}

// adminUnlock asks the helper for a challenge, has that PC prove the password, and keeps the connection.
func (in *shareInSession) adminUnlock(n int) {
	a := &in.adm
	ok, why, left := false, "", 0
	defer func() {
		a.mu.Lock()
		a.busy, a.proof = false, nil
		waited := a.waiting
		a.waiting = false
		if !ok {
			a.failAt = in.s.now()
			if why == "nokey" || why == "wrong" {
				a.noKey = true
			}
		}
		a.mu.Unlock()
		in.write(shareLine{T: "adminres", N: n, OK: ok, Why: why, Left: left})
		if !ok && waited && in.entered.Load() && shareNeedsAdmin() {
			in.cantNow("locked") // the input it held back can't go anywhere: the mouse goes home
		}
	}()
	if !in.s.adminReady() || !in.s.adminHelper().HasPassword() {
		why = "off"
		logf("sharemouse: %s's mouse can't use the admin helper: Admin mode isn't set up with a password here", in.p.Name)
		return
	}
	c, err := in.s.dialAdmin()
	if err != nil {
		why = "helper"
		logf("sharemouse: the admin helper for %s's mouse: %v", in.p.Name, err)
		return
	}
	ch, err := c.Challenge()
	if err != nil {
		c.Close()
		why = adminWhy(err, &left)
		logf("sharemouse: the admin helper's challenge for %s's mouse: %v", in.p.Name, err)
		return
	}
	pc := make(chan []byte, 1)
	a.mu.Lock()
	a.proof, a.n = pc, n
	a.mu.Unlock()
	in.write(shareLine{T: "adminask", N: n, Salt: ch.Salt, It: ch.Iter, Nonce: ch.Nonce})
	var proof []byte
	select {
	case proof = <-pc:
	case <-time.After(shareAdminWait):
		c.Close()
		why = "timeout"
		logf("sharemouse: %s didn't answer the admin helper's challenge", in.p.Name)
		return
	case <-in.ctx.Done():
		c.Close()
		why = "timeout"
		return
	}
	if len(proof) == 0 {
		c.Close()
		why = "nokey"
		logf("sharemouse: %s has no admin password for this PC: its mouse can't work on UAC prompts here", in.p.Name)
		return
	}
	if err := c.Auth(proof); err != nil {
		c.Close()
		why = adminWhy(err, &left)
		logf("sharemouse: the admin password %s has for this PC: %v", in.p.Name, err)
		return
	}
	ok = true
	a.mu.Lock()
	old := a.c
	a.c, a.noKey, a.failAt = c, false, time.Time{}
	a.mu.Unlock()
	if old != nil {
		old.Close()
	}
	logf("sharemouse: %s's mouse works on UAC prompts and admin windows here (the admin helper took its password)", in.p.Name)
}

// adminWhy names a challenge's or auth's failure for adminres.
func adminWhy(err error, left *int) string {
	var we *screenhelper.WrongPasswordError
	var le *screenhelper.LockedError
	switch {
	case errors.As(err, &we):
		*left = we.TriesLeft
		return "wrong"
	case errors.As(err, &le):
		*left = int(le.Wait / time.Second)
		return "locked"
	case errors.Is(err, screenhelper.ErrNoPassword):
		return "off"
	}
	return "helper"
}

// adminProofHeard takes that PC's answer to the open adminask.
func (in *shareInSession) adminProofHeard(m shareLine) {
	a := &in.adm
	a.mu.Lock()
	pc := a.proof
	if pc == nil || a.n != m.N {
		a.mu.Unlock()
		return
	}
	a.proof = nil
	a.mu.Unlock()
	pc <- m.Proof
}

// adminEnd closes the session's helper connection.
func (in *shareInSession) adminEnd() {
	a := &in.adm
	a.mu.Lock()
	c := a.c
	a.c = nil
	a.mu.Unlock()
	if c != nil {
		c.Close()
	}
}

// send injects evs on m: through the admin helper when that is what reaches the input now, else as always.
// held: the input was held back while the helper unlocks (nothing went out, and nothing is wrong).
// unlock: false never starts an unlock (the mouse is leaving).
func (in *shareInSession) send(m platform.Monitor, evs []platform.InputEvent, unlock bool) (held bool, err error) {
	if shareNeedsAdmin() {
		if c := in.adminConn(); c != nil {
			err := c.ShareInput(m, evs)
			if errors.Is(err, platform.ErrInputBlocked) { // Windows switching desktops (a prompt opening or closing)
				time.Sleep(60 * time.Millisecond)
				err = c.ShareInput(m, evs)
			}
			if err != nil && !errors.Is(err, screenhelper.ErrGone) {
				logf("sharemouse: the admin helper refused %s's input: %v", in.p.Name, err)
			}
			if !errors.Is(err, screenhelper.ErrGone) {
				return false, err
			}
			in.adminConn() // forget it; once more the usual way (it may work, the prompt may have gone)
		} else if unlock && in.adminStart(0, false) {
			in.adm.mu.Lock()
			in.adm.waiting = true
			in.adm.mu.Unlock()
			return true, nil
		}
	}
	return false, in.s.shareInput(m, evs)
}

// ---- the sharing PC ------------------------------------------------------------------------------------------

// shareAdminOut is a link's admin password setup under way.
type shareAdminOut struct {
	mu   sync.Mutex
	n    int
	pw   string
	key  config.ShareAdminKey // made from pw for the adminask that answered it
	done chan shareLine       // adminres for n
}

// adminAsked answers the other PC's adminask: with the password being set up (its n), else with the key kept for
// that PC. No key, or one made with another salt (the password was set again there): no proof.
func (l *pcLink) adminAsked(m shareLine) {
	reply := shareLine{T: "adminproof", N: m.N}
	defer func() { l.send(reply) }()
	if m.It < 1 || m.It > 10_000_000 || len(m.Salt) < 16 || len(m.Salt) > 64 || len(m.Nonce) < 16 || len(m.Nonce) > 64 {
		logf("sharemouse: %s asked for an admin proof that makes no sense", l.dev.Name)
		return
	}
	a := &l.adm
	a.mu.Lock()
	pw := ""
	if m.N > 0 && m.N == a.n {
		pw = a.pw
	}
	a.mu.Unlock()
	var key []byte
	if pw != "" {
		k, err := screenhelper.DeriveKey(pw, m.Salt, m.It)
		if err != nil {
			logf("sharemouse: the admin password for %s: %v", l.dev.Name, err)
			return
		}
		key = k
		a.mu.Lock()
		if a.n == m.N {
			a.key = config.ShareAdminKey{Salt: bytes.Clone(m.Salt), Iter: m.It, Key: k}
		}
		a.mu.Unlock()
	} else if k, ok := l.s.cfg.Get().ShareMouse.Admin[l.dev.ID]; ok && bytes.Equal(k.Salt, m.Salt) && k.Iter == m.It {
		key = k.Key
	} else if ok {
		logf("sharemouse: the admin password kept for %s is out of date (it was set again there)", l.dev.Name)
	}
	if key != nil {
		reply.Proof = screenhelper.Proof(key, m.Nonce)
	}
}

// adminResult: how the other PC's helper took a proof. The setup's result is handed to its request (and its key kept
// when right); a kept key that turns out wrong is dropped.
func (l *pcLink) adminResult(m shareLine) {
	a := &l.adm
	a.mu.Lock()
	if m.N > 0 && m.N == a.n && a.done != nil {
		select {
		case a.done <- m:
		default:
		}
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	if !m.OK && m.Why == "wrong" {
		l.s.shareAdminForget(l.dev.ID)
		logf("sharemouse: %s's helper didn't take the admin password kept for it: forgotten", l.dev.Name)
	}
}

// adminSet has the other PC check pw with its helper, and keeps its key when right.
func (l *pcLink) adminSet(pw string) (shareLine, error) {
	if l.state() != "ready" {
		return shareLine{}, fmt.Errorf("%s isn't connected", l.dev.Name)
	}
	if l.peerV.Load() < shareHelloAdmin {
		return shareLine{}, fmt.Errorf("update Orbithread on %s first", l.dev.Name)
	}
	a := &l.adm
	a.mu.Lock()
	a.n++
	n, done := a.n, make(chan shareLine, 1)
	a.pw, a.key, a.done = pw, config.ShareAdminKey{}, done
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if a.n == n {
			a.pw, a.key, a.done = "", config.ShareAdminKey{}, nil
		}
		a.mu.Unlock()
	}()
	l.send(shareLine{T: "adminset", N: n})
	select {
	case res := <-done:
		if res.OK {
			a.mu.Lock()
			key := a.key
			a.mu.Unlock()
			if key.Key == nil {
				return res, errors.New("no key was made")
			}
			if _, err := l.s.cfg.Update(func(c *config.Config) error {
				if c.ShareMouse.Admin == nil {
					c.ShareMouse.Admin = map[string]config.ShareAdminKey{}
				}
				c.ShareMouse.Admin[l.dev.ID] = key
				return nil
			}); err != nil {
				return res, err
			}
			logf("sharemouse: the admin password for %s is kept (its key only)", l.dev.Name)
		}
		return res, nil
	case <-time.After(shareAdminSetup):
		return shareLine{}, fmt.Errorf("%s didn't answer", l.dev.Name)
	case <-l.ctx.Done():
		return shareLine{}, fmt.Errorf("the link to %s ended", l.dev.Name)
	}
}

func (s *Server) shareAdminForget(id string) {
	s.cfg.Update(func(c *config.Config) error {
		delete(c.ShareMouse.Admin, id)
		if len(c.ShareMouse.Admin) == 0 {
			c.ShareMouse.Admin = nil
		}
		return nil
	})
	s.sharePublish()
}

// shareAdminPost: POST /api/sharemouse/admin {"device","password"} → {"ok"} | 4xx {"error","why","left"}: the
// person typed another PC's admin password here; that PC's helper checks it, and its key is kept when right.
// DELETE /api/sharemouse/admin?device=… forgets it.
func (s *Server) shareAdminPost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Device   string `json:"device"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Password == "" {
		writeErr(w, http.StatusBadRequest, "Type the admin password")
		return
	}
	st := s.smState()
	st.mu.Lock()
	sink := st.links[in.Device]
	st.mu.Unlock()
	l, ok := sink.(*pcLink)
	if !ok {
		writeErr(w, http.StatusConflict, "That PC isn't connected for the shared mouse")
		return
	}
	res, err := l.adminSet(in.Password)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if res.OK {
		s.sharePublish()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	pc := l.dev.Name
	msg := map[string]string{
		"wrong":   fmt.Sprintf("Wrong admin password (%d tries left)", res.Left),
		"locked":  fmt.Sprintf("Too many wrong tries. Try again in %d minutes", screenhelper.WaitMinutes(time.Duration(res.Left)*time.Second)),
		"off":     "Turn on Admin mode with a password in Orbithread on " + pc + " first (Settings, Screens, Admin mode)",
		"helper":  "Orbithread on " + pc + " couldn't start its admin helper",
		"timeout": "That took too long. Try again",
	}[res.Why]
	writeJSON(w, http.StatusConflict, map[string]any{"error": cmp.Or(msg, "It didn't work ("+res.Why+")"), "why": res.Why, "left": res.Left})
}

func (s *Server) shareAdminDelete(w http.ResponseWriter, r *http.Request) {
	s.shareAdminForget(r.URL.Query().Get("device"))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// peerV is the "hello" version of the PC with that id as its open link last said (0: none).
func (st *shareState) peerV(id string) int {
	st.mu.Lock()
	l, _ := st.links[id].(*pcLink)
	st.mu.Unlock()
	if l == nil {
		return 0
	}
	return int(l.peerV.Load())
}
