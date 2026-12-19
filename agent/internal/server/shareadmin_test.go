// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// adminPair is a Windows PC (pc, with the admin helper set up) and the Mac whose mouse is there (mac), their link
// carried in memory: what the PC writes goes to the Mac's link, what the Mac's link sends goes to the PC's session.
type adminPair struct {
	pc, mac *feat
	admin   *fakeAdmin
	helper  *fakeScreen // what the admin helper injected
	normal  *fakeScreen // what the PC's own Orbit injected
	l       *pcLink
	in      *shareInSession
	mu      sync.Mutex
	toMac   []shareLine
}

// lineWriter is the PC's response body: each line goes to the Mac's link.
type lineWriter struct {
	httptest.ResponseRecorder
	p *adminPair
}

func (w *lineWriter) Write(b []byte) (int, error) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var m shareLine
		if json.Unmarshal(sc.Bytes(), &m) == nil {
			w.p.mu.Lock()
			w.p.toMac = append(w.p.toMac, m)
			w.p.mu.Unlock()
			w.p.l.handle(m)
		}
	}
	return len(b), nil
}

func (p *adminPair) heard(t string) []shareLine {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []shareLine
	for _, m := range p.toMac {
		if m.T == t {
			out = append(out, m)
		}
	}
	return out
}

func newAdminPair(t *testing.T, password bool) *adminPair {
	t.Helper()
	old := shareNeedsAdmin
	shareNeedsAdmin = func() bool { return true } // a UAC prompt is in front
	t.Cleanup(func() { shareNeedsAdmin = old })
	p := &adminPair{helper: &fakeScreen{}, normal: &fakeScreen{err: platform.ErrInputBlocked}}
	p.admin = &fakeAdmin{installed: true, screen: p.helper}
	if password {
		withPassword(t, p.admin)
	}
	p.pc = newFeat(t, func(o *Options) { o.Admin = p.admin; o.Screen = p.normal })
	p.pc.cfg.Update(func(c *config.Config) error { c.ScreenAdmin = true; return nil })
	p.mac = newFeat(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	p.l = &pcLink{s: p.mac.srv, dev: model.Device{ID: "pc1", Name: "SATA"}, ctx: ctx, cancel: cancel, st: "ready",
		out: make(chan shareLine, 64), wake: make(chan struct{}, 1)}
	p.l.peerV.Store(shareHelloAdmin)
	p.newSession(t)
	go func() { // the Mac's lines reach the PC
		for {
			select {
			case m := <-p.l.out:
				p.in.handle(m)
			case <-ctx.Done():
				return
			}
		}
	}()
	return p
}

// newSession is a new link from the Mac, its mouse already here.
func (p *adminPair) newSession(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w := &lineWriter{p: p}
	in := &shareInSession{s: p.pc.srv, p: &auth.Peer{DeviceID: "mac1", Name: "MacBook"}, ctx: ctx, cancel: cancel,
		w: w, rc: http.NewResponseController(w), scans: map[uint16]uint16{}, backV: shareHelloAdmin}
	in.entered.Store(true)
	p.in = in
}

func adminWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited for %s", what)
}

func (p *adminPair) click() {
	m := platform.Monitor{Width: 64, Height: 48, Primary: true}
	p.in.inject(&m, []platform.InputEvent{{Kind: "down", Button: "left"}})
}

// No key on the Mac: the click waits for the unlock, then the mouse goes home ("cant"), and the PC doesn't ask again.
func TestShareAdminWithoutKey(t *testing.T) {
	p := newAdminPair(t, true)
	p.click()
	adminWait(t, "adminres", func() bool { return len(p.heard("adminres")) == 1 })
	if r := p.heard("adminres")[0]; r.OK || r.Why != "nokey" {
		t.Fatalf("adminres %+v", r)
	}
	adminWait(t, "cant", func() bool { return len(p.heard("cant")) == 1 })
	if len(p.helper.inputs) != 0 {
		t.Fatalf("the helper injected %v", p.helper.inputs)
	}
	if p.in.adminStart(0, false) {
		t.Fatal("asked again without a key")
	}
}

// The person types the password on the Mac: the PC's helper checks it, the Mac keeps the key, and the next visit's
// input on a UAC prompt goes through the helper.
func TestShareAdminSetThenUse(t *testing.T) {
	p := newAdminPair(t, true)
	if res, err := p.l.adminSet("not the password"); err != nil || res.OK || res.Why != "wrong" {
		t.Fatalf("wrong password: %+v, %v", res, err)
	}
	if _, kept := p.mac.cfg.Get().ShareMouse.Admin["pc1"]; kept {
		t.Fatal("kept a wrong password's key")
	}
	res, err := p.l.adminSet(vecPassword)
	if err != nil || !res.OK {
		t.Fatalf("right password: %+v, %v", res, err)
	}
	k, kept := p.mac.cfg.Get().ShareMouse.Admin["pc1"]
	if !kept || k.Iter != vecIter || len(k.Key) != 32 {
		t.Fatalf("kept %+v", k)
	}

	p.newSession(t) // a new link: its connection unlocks with the kept key
	p.click()
	if len(p.heard("cant")) != 0 {
		t.Fatal("the mouse went home while the helper unlocked")
	}
	adminWait(t, "the unlock", func() bool { return p.in.adminConn() != nil })
	p.click()
	p.helper.mu.Lock()
	n := len(p.helper.inputs)
	p.helper.mu.Unlock()
	if n != 1 {
		t.Fatalf("the helper injected %d batches", n)
	}
	if len(p.normal.inputs) != 0 {
		t.Fatalf("the normal way injected %v", p.normal.inputs)
	}
	p.in.adminEnd() // what shareInEnd does for it (the rest of shareInEnd moves the real pointer)
	if p.in.adminConn() != nil {
		t.Fatal("the helper connection outlived the session")
	}
}

// A key that the helper refuses (the password was set again on the PC with the same salt) is dropped on the Mac.
func TestShareAdminWrongKeptKeyIsForgotten(t *testing.T) {
	p := newAdminPair(t, true)
	// a key made with the PC's salt and iterations, but not from its password: the Mac answers, wrongly
	rec, _ := p.admin.gate.Store.Record()
	p.mac.cfg.Update(func(c *config.Config) error {
		c.ShareMouse.Admin = map[string]config.ShareAdminKey{"pc1": {Salt: rec.Salt, Iter: rec.Iter, Key: make([]byte, 32)}}
		return nil
	})
	p.click()
	adminWait(t, "adminres", func() bool { return len(p.heard("adminres")) == 1 })
	if r := p.heard("adminres")[0]; r.Why != "wrong" {
		t.Fatalf("adminres %+v", r)
	}
	adminWait(t, "the key forgotten", func() bool { _, ok := p.mac.cfg.Get().ShareMouse.Admin["pc1"]; return !ok })
}

// Admin mode isn't set up with a password on the PC: nothing waits, the mouse goes home at once as before.
func TestShareAdminOffKeepsOldWay(t *testing.T) {
	p := newAdminPair(t, false)
	p.click()
	if len(p.heard("cant")) != 1 || len(p.heard("adminask")) != 0 {
		t.Fatalf("lines %+v", p.toMac)
	}
}
