// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/screenhelper"
)

// Admin mode for screen sharing (PROTOCOL 48.4): control sessions see and control this screen through Orbit's
// elevated screen helper (Windows: a SYSTEM task set up once after the user's UAC consent), so elevated windows
// and UAC prompts on the secure desktop work from a phone. Off by default; only control sessions use it; the
// one-time setup and the admin password are only ever set on this PC. Each session that turns admin mode on proves
// the admin password to the helper itself (a challenge relayed by this server, answered by the viewing device), and
// then uses that one authorised connection until it ends or turns admin mode off. When the helper is unavailable or
// stops, sessions fall back to the normal capture and input (logged).

// AdminHelper is the elevated screen helper; tests replace it.
type AdminHelper interface {
	Supported() bool
	Installed() bool
	Install() error   // the one-time setup (Windows' UAC prompt on this PC), then the password; blocks until answered
	Uninstall() error // through a UAC prompt too
	HasPassword() bool
	SetPassword() error // sets or changes the admin password (UAC prompt, then the elevated prompt on this PC)
	Dial() (io.ReadWriteCloser, error)
}

type platformAdmin struct{}

func (platformAdmin) Supported() bool    { return platform.ScreenAdminSupported() }
func (platformAdmin) Installed() bool    { return platform.ScreenAdminInstalled() }
func (platformAdmin) Install() error     { return platform.InstallScreenAdmin() }
func (platformAdmin) Uninstall() error   { return platform.UninstallScreenAdmin() }
func (platformAdmin) HasPassword() bool  { return platform.ScreenAdminHasPassword() }
func (platformAdmin) SetPassword() error { return platform.SetScreenAdminPassword() }

// Dial connects to the running helper, or starts it (the task) and waits for it.
func (platformAdmin) Dial() (io.ReadWriteCloser, error) {
	if c, err := platform.DialScreenAdmin(200 * time.Millisecond); err == nil {
		return c, nil
	}
	if err := platform.StartScreenAdmin(); err != nil {
		return nil, err
	}
	return platform.DialScreenAdmin(10 * time.Second)
}

type noAdmin struct{}

func (noAdmin) Supported() bool                   { return false }
func (noAdmin) Installed() bool                   { return false }
func (noAdmin) Install() error                    { return platform.ErrScreenAdminUnsupported }
func (noAdmin) Uninstall() error                  { return platform.ErrScreenAdminUnsupported }
func (noAdmin) HasPassword() bool                 { return false }
func (noAdmin) SetPassword() error                { return platform.ErrScreenAdminUnsupported }
func (noAdmin) Dial() (io.ReadWriteCloser, error) { return nil, platform.ErrScreenAdminUnsupported }

const (
	adminInstallWait  = 60 * time.Second // PUT waits this long for the UAC prompt to be answered
	adminWarnEvery    = 30 * time.Second
	adminChallengeTTL = 2 * time.Minute // a challenge's helper connection is kept this long for the proof
)

// adminLeaseCheck: how often an authorised connection checks its session still exists and is in admin mode.
var adminLeaseCheck = 2 * time.Second

// adminOpenWarnEvery: how often a helper without an admin password is pointed out again (after once at start-up).
const adminOpenWarnEvery = 24 * time.Hour

// adminLeftOpen: the helper is set up but no admin password is set. Orbit 5.1.0 set the helper up without one, and
// that copy (pipe version 1) serves any program running as the user that gets at Orbit.exe's path; this Orbit can't
// remove or replace it without Windows' permission prompt, so it asks the owner to.
func (s *Server) adminLeftOpen() bool {
	h := s.adminHelper()
	return h.Supported() && h.Installed() && !h.HasPassword()
}

// warnAdminOpen raises a security notification on this PC while adminLeftOpen; true when it did.
func (s *Server) warnAdminOpen() bool {
	if !s.adminLeftOpen() {
		return false
	}
	logf("screen: admin mode's helper is set up without a password")
	s.notify(platform.Note{Security: true, Title: "Admin mode has no password",
		Text: "Admin mode set up by an older Orbithread is still open to programs on this PC. Set a password or remove admin mode in Orbithread's Settings."})
	return true
}

// watchAdminOpen warns at start-up and then once a day (warnAdminOpen).
func (s *Server) watchAdminOpen(ctx context.Context) {
	s.warnAdminOpen()
	t := time.NewTicker(adminOpenWarnEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.warnAdminOpen()
		}
	}
}

type adminState struct {
	mu         sync.Mutex
	installing bool
	lastErr    string
	warned     time.Time
	pending    map[string]*adminPending        // session hash → the helper connection awaiting its proof
	leases     map[string]*screenhelper.Client // session hash → its authorised helper connection
}

// adminPending is a challenge sent to a viewer: its helper connection, until the proof comes or it expires.
type adminPending struct {
	c     *screenhelper.Client
	timer *time.Timer
}

var adminStates sync.Map // *Server → *adminState

func (s *Server) admin() *adminState {
	v, _ := adminStates.LoadOrStore(s, &adminState{})
	return v.(*adminState)
}

func (s *Server) adminHelper() AdminHelper {
	if s.opt.Demo || s.opt.Admin == nil {
		return noAdmin{}
	}
	return s.opt.Admin
}

// adminReady: admin mode is on and the helper is set up (control sessions may turn it on, with the password).
func (s *Server) adminReady() bool {
	return s.cfg.Get().ScreenAdmin && s.adminHelper().Installed()
}

// screenFor is the screen of a session not known by its hash: always the normal one, since admin mode needs the
// session's own authorised helper connection (screenForSession).
func (s *Server) screenFor(admin bool) Screen { return s.screenForSession(admin, "") }

// screenForSession is the screen a session (by its hash) uses: the helper's in admin mode, else the normal one.
func (s *Server) screenForSession(admin bool, hash string) Screen {
	if admin && !s.opt.Demo {
		return &adminScreen{s: s, hash: hash}
	}
	return s.opt.Screen
}

// lease is the session's authorised helper connection (nil: none, or it broke).
func (s *Server) lease(hash string) *screenhelper.Client {
	st := s.admin()
	st.mu.Lock()
	defer st.mu.Unlock()
	c := st.leases[hash]
	if c == nil || c.Broken() {
		return nil
	}
	return c
}

// setLease makes c the session's authorised connection (closing one it had) and watches it: it closes once the
// session ends or leaves admin mode.
func (s *Server) setLease(hash string, c *screenhelper.Client) {
	st := s.admin()
	st.mu.Lock()
	if st.leases == nil {
		st.leases = map[string]*screenhelper.Client{}
	}
	old := st.leases[hash]
	st.leases[hash] = c
	st.mu.Unlock()
	if old != nil {
		old.Close()
	}
	go s.watchLease(hash, c, adminLeaseCheck)
}

func (s *Server) watchLease(hash string, c *screenhelper.Client, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for range t.C {
		st := s.admin()
		st.mu.Lock()
		cur := st.leases[hash] == c
		st.mu.Unlock()
		if !cur {
			return
		}
		s.screenMu.Lock()
		ss, ok := s.ext().screen.byHash[hash]
		alive := ok && ss.admin
		s.screenMu.Unlock()
		if !alive || c.Broken() {
			s.endLease(hash, c)
			return
		}
	}
}

// endLease closes the session's authorised connection (c: only if it is still that one; nil: whichever) and a
// challenge it had open.
func (s *Server) endLease(hash string, c *screenhelper.Client) {
	st := s.admin()
	st.mu.Lock()
	cur := st.leases[hash]
	if cur != nil && (c == nil || cur == c) {
		delete(st.leases, hash)
	} else {
		cur = nil
	}
	p := st.pending[hash]
	delete(st.pending, hash)
	st.mu.Unlock()
	if cur != nil {
		cur.Close()
	}
	if p != nil {
		p.timer.Stop()
		p.c.Close()
	}
}

// endLeases closes every authorised connection and open challenge (admin mode turned off or removed).
func (s *Server) endLeases() {
	st := s.admin()
	st.mu.Lock()
	leases, pending := st.leases, st.pending
	st.leases, st.pending = nil, nil
	st.mu.Unlock()
	for _, c := range leases {
		c.Close()
	}
	for _, p := range pending {
		p.timer.Stop()
		p.c.Close()
	}
}

// keepChallenge keeps c (a challenge was sent on it) for the session's proof, for adminChallengeTTL.
func (s *Server) keepChallenge(hash string, c *screenhelper.Client) {
	st := s.admin()
	p := &adminPending{c: c}
	st.mu.Lock()
	if st.pending == nil {
		st.pending = map[string]*adminPending{}
	}
	old := st.pending[hash]
	st.pending[hash] = p
	p.timer = time.AfterFunc(adminChallengeTTL, func() {
		st.mu.Lock()
		if st.pending[hash] == p {
			delete(st.pending, hash)
		}
		st.mu.Unlock()
		c.Close()
	})
	st.mu.Unlock()
	if old != nil {
		old.timer.Stop()
		old.c.Close()
	}
}

// takeChallenge is the session's open challenge connection (nil: none or expired), no longer kept.
func (s *Server) takeChallenge(hash string) *screenhelper.Client {
	st := s.admin()
	st.mu.Lock()
	p := st.pending[hash]
	delete(st.pending, hash)
	st.mu.Unlock()
	if p == nil || !p.timer.Stop() {
		return nil
	}
	return p.c
}

// adminFallback logs (now and then) that admin mode fell back to the normal screen.
func (s *Server) adminFallback(err error) {
	st := s.admin()
	st.mu.Lock()
	st.lastErr = err.Error()
	warn := time.Since(st.warned) > adminWarnEvery
	if warn {
		st.warned = time.Now()
	}
	st.mu.Unlock()
	if warn {
		logf("screen: admin helper unavailable (%v): back to normal screen sharing", err)
	}
}

func (s *Server) dialAdmin() (*screenhelper.Client, error) {
	rw, err := s.adminHelper().Dial()
	if err != nil {
		return nil, err
	}
	return screenhelper.NewClient(rw)
}

// errNoLease: the session has no authorised helper connection (it never proved the password, or the helper went).
var errNoLease = errors.New("this session has no authorised connection to the admin screen helper")

// adminScreen proxies a session's capture and input to the helper over its authorised connection; anything it can't
// do goes to the normal screen.
type adminScreen struct {
	s    *Server
	hash string // the session
}

func (a *adminScreen) Monitors() ([]platform.Monitor, error) { return a.s.opt.Screen.Monitors() }

func (a *adminScreen) Open(m platform.Monitor, scale float64) (platform.Grabber, error) {
	c := a.s.lease(a.hash)
	err := errNoLease
	if c != nil {
		if err = c.Open(m, scale); err == nil {
			return &adminGrabber{a: a, c: c, m: m, scale: scale}, nil
		}
	}
	a.s.adminFallback(err)
	return a.s.opt.Screen.Open(m, scale)
}

func (a *adminScreen) Input(m platform.Monitor, evs []platform.InputEvent) error {
	c := a.s.lease(a.hash)
	if c == nil {
		a.s.adminFallback(errNoLease)
		return a.s.opt.Screen.Input(m, evs)
	}
	err := c.Input(m, evs)
	if errors.Is(err, screenhelper.ErrGone) {
		a.s.adminFallback(err)
		return a.s.opt.Screen.Input(m, evs)
	}
	return err
}

// adminGrabber captures through the session's helper connection (shared with its input: closing the grabber leaves
// it open); when the helper goes away it carries on with the normal capture.
type adminGrabber struct {
	a     *adminScreen
	c     *screenhelper.Client
	m     platform.Monitor
	scale float64
	local platform.Grabber // the fallback, once the helper is gone
	hide  bool
}

func (g *adminGrabber) fallback(err error) error {
	g.a.s.adminFallback(err)
	g.c.Close()
	lg, oerr := g.a.s.opt.Screen.Open(g.m, g.scale)
	if oerr != nil {
		return oerr
	}
	if h, ok := lg.(platform.CursorHider); ok {
		h.HideCursor(g.hide)
	}
	g.local = lg
	return nil
}

func (g *adminGrabber) GrabRaw() (platform.Frame, error) {
	if g.local == nil {
		f, err := g.c.GrabRaw()
		if err == nil || !errors.Is(err, screenhelper.ErrGone) && !errors.Is(err, screenhelper.ErrProtocol) {
			return f, err
		}
		if err := g.fallback(err); err != nil {
			return platform.Frame{}, err
		}
	}
	if rg, ok := g.local.(platform.RawGrabber); ok {
		return rg.GrabRaw()
	}
	img, err := g.local.Grab()
	if err != nil {
		return platform.Frame{}, err
	}
	return platform.Frame{Pix: img.Pix, Stride: img.Stride, W: img.Rect.Dx(), H: img.Rect.Dy()}, nil
}

func (g *adminGrabber) Grab() (*image.RGBA, error) {
	if g.local == nil {
		img, err := g.c.Grab()
		if err == nil || !errors.Is(err, screenhelper.ErrGone) && !errors.Is(err, screenhelper.ErrProtocol) {
			return img, err
		}
		if err := g.fallback(err); err != nil {
			return nil, err
		}
	}
	return g.local.Grab()
}

func (g *adminGrabber) HideCursor(hide bool) {
	g.hide = hide
	if g.local != nil {
		if h, ok := g.local.(platform.CursorHider); ok {
			h.HideCursor(hide)
		}
		return
	}
	g.c.HideCursor(hide)
}

// Reopen captures another monitor layout through the same screen (recheck in tiles.go).
func (g *adminGrabber) Reopen(m platform.Monitor, scale float64) (platform.Grabber, error) {
	ng, err := g.a.Open(m, scale)
	if err == nil {
		if h, ok := ng.(platform.CursorHider); ok && g.hide {
			h.HideCursor(true)
		}
	}
	return ng, err
}

func (g *adminGrabber) Close() {
	if g.local != nil {
		g.local.Close()
	}
}

var (
	_ platform.RawGrabber  = (*adminGrabber)(nil)
	_ platform.CursorHider = (*adminGrabber)(nil)
)

// reopener is a Grabber that re-opens itself through the screen it came from.
type reopener interface {
	Reopen(m platform.Monitor, scale float64) (platform.Grabber, error)
}

// ---- API ---------------------------------------------------------------------------------------------------

type adminView struct {
	Supported bool   `json:"supported"`
	Installed bool   `json:"installed"`
	On        bool   `json:"on"`
	Password  bool   `json:"password"` // an admin password is set (without one, the helper refuses every session)
	Error     string `json:"error,omitempty"`
}

func (s *Server) adminView(errMsg string) adminView {
	h := s.adminHelper()
	v := adminView{Supported: h.Supported()}
	if v.Supported {
		v.Installed = h.Installed()
		v.On = v.Installed && s.cfg.Get().ScreenAdmin
		v.Password = v.Installed && h.HasPassword()
	}
	v.Error = errMsg
	return v
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/screen/admin", s.localOnly(s.screenAdminGet))
		s.mux.Handle("PUT /api/screen/admin", s.localOnly(s.screenAdminPut))
		s.mux.Handle("DELETE /api/screen/admin", s.localOnly(s.screenAdminDelete))
		s.mux.Handle("POST /api/screen/admin/password", s.localOnly(s.screenAdminPassword))
		s.mux.Handle("POST /api/screen/admin/session", s.devSoft(auth.PermScreenControl, s.screenAdminSession))
		s.cfg.Watch(s.adminConfig)
	})
}

// screenAdminGet: GET /api/screen/admin → {"supported","installed","on","password","error"?}.
func (s *Server) screenAdminGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.adminView(""))
}

func (s *Server) setScreenAdmin(on bool) error {
	_, err := s.cfg.Update(func(c *config.Config) error { c.ScreenAdmin = on; return nil })
	return err
}

// screenAdminPut: PUT /api/screen/admin {"on"} → the view. Turning it on the first time sets the helper up, which
// shows Windows' UAC prompt on this PC, then asks for the admin password in an elevated window there, and answers once
// it was answered (at most about a minute: after that the setup still turns admin mode on when the prompt is
// accepted).
func (s *Server) screenAdminPut(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On *bool `json:"on"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.On == nil {
		writeErr(w, http.StatusBadRequest, `"on" is required`)
		return
	}
	h := s.adminHelper()
	if !*in.On {
		if err := s.setScreenAdmin(false); err != nil {
			writeJSON(w, http.StatusOK, s.adminView(err.Error()))
			return
		}
		logf("screen: admin mode off")
		writeJSON(w, http.StatusOK, s.adminView(""))
		return
	}
	if !h.Supported() {
		writeJSON(w, http.StatusOK, s.adminView(platform.ErrScreenAdminUnsupported.Error()))
		return
	}
	if !h.Installed() {
		st := s.admin()
		st.mu.Lock()
		busy := st.installing
		st.installing = true
		st.mu.Unlock()
		if busy {
			writeJSON(w, http.StatusOK, s.adminView("Windows' permission prompt is already open on this PC"))
			return
		}
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(adminInstallWait + 15*time.Second))
		done := make(chan error, 1)
		go func() {
			err := h.Install()
			st.mu.Lock()
			st.installing = false
			st.mu.Unlock()
			if err == nil {
				logf("screen: admin screen helper set up")
				err = s.setScreenAdmin(true)
			} else {
				logf("screen: admin screen helper not set up: %v", err)
			}
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				writeJSON(w, http.StatusOK, s.adminView(adminInstallError(err)))
				return
			}
		case <-time.After(adminInstallWait):
			writeJSON(w, http.StatusOK, s.adminView("Still waiting for Windows' permission prompt on this PC: answer it there"))
			return
		}
	} else if err := s.setScreenAdmin(true); err != nil {
		writeJSON(w, http.StatusOK, s.adminView(err.Error()))
		return
	}
	logf("screen: admin mode on")
	writeJSON(w, http.StatusOK, s.adminView(""))
}

// screenAdminPassword: POST /api/screen/admin/password → the view: sets or changes the admin password. Windows asks
// for permission on this PC, then an elevated window there asks for the password twice (never this page: programs
// running as the user can't read that window). It also sets the helper up again, so its copy is this Orbit's. The
// answer comes once that is done, or after about a minute ("still waiting").
func (s *Server) screenAdminPassword(w http.ResponseWriter, r *http.Request) {
	h := s.adminHelper()
	if !h.Supported() {
		writeJSON(w, http.StatusOK, s.adminView(platform.ErrScreenAdminUnsupported.Error()))
		return
	}
	st := s.admin()
	st.mu.Lock()
	busy := st.installing
	st.installing = true
	st.mu.Unlock()
	if busy {
		writeJSON(w, http.StatusOK, s.adminView("Windows' permission prompt is already open on this PC"))
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(adminInstallWait + 15*time.Second))
	s.endLeases() // the helper is set up again: its sessions end
	done := make(chan error, 1)
	go func() {
		err := h.SetPassword()
		st.mu.Lock()
		st.installing = false
		st.mu.Unlock()
		if err == nil {
			logf("screen: admin password set")
		} else {
			logf("screen: admin password not set: %v", err)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			writeJSON(w, http.StatusOK, s.adminView(adminInstallError(err)))
			return
		}
		writeJSON(w, http.StatusOK, s.adminView(""))
	case <-time.After(adminInstallWait):
		writeJSON(w, http.StatusOK, s.adminView("Still waiting on this PC: answer Windows' permission prompt, then type the password in the window that opens"))
	}
}

func adminInstallError(err error) string {
	switch {
	case errors.Is(err, platform.ErrScreenAdminDeclined):
		return "Windows didn't allow it: the permission prompt was declined"
	case errors.Is(err, platform.ErrScreenAdminUnsupported):
		return err.Error()
	case errors.Is(err, platform.ErrScreenAdminNoPassword):
		return "No new password was set"
	}
	return "Couldn't set up admin mode: " + err.Error()
}

// screenAdminDelete: DELETE /api/screen/admin → the view: turns admin mode off and removes the helper (Windows asks
// for permission once more).
func (s *Server) screenAdminDelete(w http.ResponseWriter, r *http.Request) {
	st := s.admin()
	st.mu.Lock()
	busy := st.installing
	st.mu.Unlock()
	if busy { // removing it under the password prompt would leave that prompt writing into nothing
		writeJSON(w, http.StatusOK, s.adminView("Finish or close the admin password window on this PC first"))
		return
	}
	if err := s.setScreenAdmin(false); err != nil {
		writeJSON(w, http.StatusOK, s.adminView(err.Error()))
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(adminInstallWait + 15*time.Second))
	s.endLeases()
	if err := s.adminHelper().Uninstall(); err != nil {
		msg := err.Error()
		if errors.Is(err, platform.ErrScreenAdminDeclined) {
			msg = "Windows didn't allow it: the permission prompt was declined"
		}
		writeJSON(w, http.StatusOK, s.adminView(msg))
		return
	}
	logf("screen: admin screen helper removed")
	writeJSON(w, http.StatusOK, s.adminView(""))
}

// screenAdminSession: POST /api/screen/admin/session?session=… {"on","proof"?} → {"admin"}: a control session switches
// admin mode for itself (only while admin mode is on, set up and has a password on this PC). Turning it on takes the
// admin password, which the helper checks itself: without a proof the answer is 401 with the helper's challenge
// {salt, iter, nonce} (its connection kept for this session for 2 minutes); the proof is
// HMAC-SHA256(PBKDF2(password, salt, iter), "orbit-admin-v1" || nonce). Right: the session uses that authorised
// connection until it ends or turns admin mode off. Wrong: 403 {"error","triesLeft"}; too many: 429. A running stream
// is handed over, so the viewer's next stream captures the other way; input switches at once.
func (s *Server) screenAdminSession(w http.ResponseWriter, r *http.Request) {
	if aerr := s.screenOn(); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	var in struct {
		On    bool   `json:"on"`
		Proof []byte `json:"proof"` // base64
	}
	if !decode(w, r, &in) {
		return
	}
	pc := s.cfg.Get().Name
	if in.On && !s.adminReady() {
		writeErr(w, http.StatusConflict, "Turn on Admin mode once in Orbithread on "+pc+" (Settings → Screen sharing)")
		return
	}
	if in.On && !s.adminHelper().HasPassword() {
		writeErr(w, http.StatusConflict, "Set an admin password in Orbithread on "+pc+" first (Settings → Screen sharing → Admin mode)")
		return
	}
	s.screenMu.Lock()
	ss, aerr := s.sessionOf(r)
	if aerr == nil && !ss.control {
		aerr = &apiError{http.StatusForbidden, "this screen session is view-only"}
	}
	var hash string
	already := false
	if aerr == nil {
		hash = ss.hash
		already = in.On && ss.admin && s.lease(hash) != nil
	}
	s.screenMu.Unlock()
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	if in.On && !already {
		c, ok := s.adminAuth(w, hash, in.Proof)
		if !ok {
			return
		}
		s.setLease(hash, c)
	}
	s.screenMu.Lock()
	ss, aerr = s.sessionOf(r)
	if aerr != nil { // it ended meanwhile
		s.screenMu.Unlock()
		s.endLease(hash, nil)
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	changed := ss.admin != in.On
	ss.admin = in.On
	name := ss.name
	if changed {
		s.handOver(ss) // unlocks while waiting
	}
	s.screenMu.Unlock()
	if !in.On {
		s.endLease(hash, nil)
	}
	if changed {
		if in.On {
			logf("screen: admin session started (%s)", name)
			s.notify(platform.Note{Security: true, Device: name, Title: "Can see and control this screen as administrator",
				Text: "Click Stop on the banner at the top of the screen to end it."})
		} else {
			logf("screen: admin mode off for a session (%s)", name)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"admin": in.On})
}

// adminAuth proves the admin password for a session: with no proof (or no challenge open any more) it asks the
// helper for a challenge and answers 401 with it; with one it sends the proof on the kept connection. → the
// authorised connection, or false when the answer was written.
func (s *Server) adminAuth(w http.ResponseWriter, hash string, proof []byte) (*screenhelper.Client, bool) {
	var c *screenhelper.Client
	expired := false
	if len(proof) > 0 {
		if c = s.takeChallenge(hash); c == nil {
			expired = true
		}
	}
	if c == nil {
		nc, err := s.dialAdmin()
		if err != nil {
			logf("screen: admin helper unavailable: %v", err)
			writeErr(w, http.StatusServiceUnavailable, "Couldn't start admin mode on "+s.cfg.Get().Name+": "+err.Error())
			return nil, false
		}
		ch, err := nc.Challenge()
		if err != nil {
			nc.Close()
			s.writeAdminAuthErr(w, err)
			return nil, false
		}
		s.keepChallenge(hash, nc)
		msg := "Admin password needed"
		if expired {
			msg = "That took too long. Enter the admin password again"
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": msg,
			"challenge": map[string]any{"salt": ch.Salt, "iter": ch.Iter, "nonce": ch.Nonce}})
		return nil, false
	}
	if err := c.Auth(proof); err != nil {
		c.Close() // one proof per challenge
		s.writeAdminAuthErr(w, err)
		return nil, false
	}
	return c, true
}

func (s *Server) writeAdminAuthErr(w http.ResponseWriter, err error) {
	var le *screenhelper.LockedError
	var we *screenhelper.WrongPasswordError
	switch {
	case errors.As(err, &we):
		logf("screen: wrong admin password for a session")
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "Wrong admin password", "triesLeft": we.TriesLeft})
	case errors.As(err, &le):
		logf("screen: admin password locked after too many wrong tries")
		writeErr(w, http.StatusTooManyRequests, fmt.Sprintf("Too many wrong tries. Try again in %d minutes", screenhelper.WaitMinutes(le.Wait)))
	case errors.Is(err, screenhelper.ErrNoPassword):
		writeErr(w, http.StatusConflict, "Set an admin password in Orbithread on "+s.cfg.Get().Name+" first (Settings → Screen sharing → Admin mode)")
	case errors.Is(err, screenhelper.ErrChallengeExpired):
		writeErr(w, http.StatusConflict, "That took too long. Turn on admin mode again")
	default:
		logf("screen: admin helper: %v", err)
		writeErr(w, http.StatusServiceUnavailable, "Couldn't start admin mode on "+s.cfg.Get().Name+": "+err.Error())
	}
}

// adminConfig: admin mode turned off ends it for every session (their streams are handed over).
func (s *Server) adminConfig(old, new config.Config) {
	if !old.ScreenAdmin || new.ScreenAdmin {
		return
	}
	s.screenMu.Lock()
	for _, ss := range s.ext().screen.byHash {
		if ss.admin {
			ss.admin = false
			if ss.streaming && ss.stop != nil {
				ss.keep = true
				ss.stop()
			}
		}
	}
	s.screenMu.Unlock()
	s.endLeases()
}
