// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/platform"
)

// The local dashboard session (PROTOCOL 19.4): the window opens at /#launch=<one-time token>, the page trades
// it for an HttpOnly SameSite=Strict cookie, and only a process of the same Windows user may do so.

const (
	sessionCookie = "orbit_session"
	sessionTTL    = 12 * time.Hour
	launchTTL     = 60 * time.Second
	demoLaunchTTL = 24 * time.Hour
	idleRelock    = 5 * time.Minute
	maxLaunches   = 16
	maxSessions   = 32
)

type session struct {
	exp, used time.Time
	unlocked  bool // app lock satisfied (always true while the lock is off)
	// launcher: the quick launcher's session (PROTOCOL 23.4). At most one exists; it follows the Orbit window's
	// unlock (mainUnlockedLocked) and its expiry slides with use (a warm launcher page never goes stale).
	launcher bool
	// control: the control screen's session (PROTOCOL 55, controlscreen.go): like the launcher's — one at most, it follows
	// the Orbit window's unlock and its expiry slides — since that page stays open for days.
	control bool
	// desk: the desktop clock's page on this display (control is set too, PROTOCOL 58.6): one control session per
	// display, so the desktop clock's pages and the control screen never replace each other's.
	desk string
	// held: the control screen was locked because the PC went idle (controlIdle): it stays locked, not following the
	// Orbit window's unlock, until the PIN is given on it.
	held bool
}

// follows: a session that takes the Orbit window's unlock over and whose expiry slides (launcher, control screen).
func (ss *session) follows() bool { return ss.launcher || ss.control }

type sessionState int

const (
	sessionNone sessionState = iota
	sessionOK
	sessionLocked
)

// launch is a pending launch token. unlocked: it opens an unlocked session even with the app lock on (a pop-out
// window asked for by an unlocked Orbit window, window.go appPopout).
type launch struct {
	exp      time.Time
	unlocked bool
	launcher bool   // opens the quick launcher's session (LauncherURL)
	control  bool   // opens the control screen's session (ControlURL, PROTOCOL 55)
	desk     string // … for the desktop clock's page on this display (DeskClockURL, PROTOCOL 58.6)
}

// LaunchURL is the dashboard URL with a fresh one-time launch token in the fragment (never sent to servers,
// never in logs). Demo tokens last 24 h and may be reused, so the printed URL keeps working.
func (s *Server) LaunchURL() string { return s.launchURL(false) }

func (s *Server) launchURL(unlocked bool) string { return s.newLaunch(launch{unlocked: unlocked}) }

func (s *Server) newLaunch(l launch) string {
	tok := auth.NewToken()
	ttl := launchTTL
	if s.opt.Demo {
		ttl = demoLaunchTTL
	}
	now := s.opt.Now()
	s.authMu.Lock()
	if s.launches == nil {
		s.launches = map[string]launch{}
	}
	for h, l := range s.launches {
		if now.After(l.exp) || len(s.launches) >= maxLaunches {
			delete(s.launches, h)
		}
	}
	l.exp = now.Add(ttl)
	s.launches[auth.HashToken(tok)] = l
	s.authMu.Unlock()
	return fmt.Sprintf("http://127.0.0.1:%d/#launch=%s", s.opt.Port, tok)
}

// useLaunch redeems a launch token; unlocked (and launcher) as issued.
func (s *Server) useLaunch(tok string) (l launch, ok bool) {
	if tok == "" {
		return launch{}, false
	}
	h := auth.HashToken(tok)
	now := s.opt.Now()
	s.authMu.Lock()
	defer s.authMu.Unlock()
	l, ok = s.launches[h]
	if !ok || now.After(l.exp) {
		delete(s.launches, h)
		return launch{}, false
	}
	if !s.opt.Demo {
		delete(s.launches, h)
	}
	return l, true
}

// sameOrigin: a browser request from another origin (Origin header present and not this dashboard) is refused.
// Browsers omit Origin on GETs (img, script, navigation), so Sec-Fetch-Site is checked too: a page on any other
// 127.0.0.1 port (a local dev server, a bridged port) is "same-site" and would otherwise get the SameSite=Strict
// cookie on such requests.
func (s *Server) sameOrigin(r *http.Request) bool {
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	port := fmt.Sprint(s.opt.Port)
	return o == "http://127.0.0.1:"+port || strings.EqualFold(o, "http://localhost:"+port)
}

// postSession: POST /api/app/session {"launch"} → Set-Cookie orbit_session, {"ok","locked","lock"}.
func (s *Server) postSession(w http.ResponseWriter, r *http.Request) {
	if !s.dashboardHost(r) || !s.sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "only available in the Orbithread window on this PC")
		return
	}
	var in struct {
		Launch string `json:"launch"`
	}
	if !decode(w, r, &in) {
		return
	}
	l, ok := s.useLaunch(strings.TrimSpace(in.Launch))
	if !ok {
		s.opt.Sleep(failDelay)
		writeErr(w, http.StatusUnauthorized, "this window has expired — open Orbithread again from the tray")
		return
	}
	if ok, err := s.sameUser(r); !ok {
		logf("session refused: loopback peer is not this Windows user (%v)", err)
		writeErr(w, http.StatusForbidden, "only the Windows user running Orbithread can open the dashboard")
		return
	}
	tok := auth.NewToken()
	now := s.opt.Now()
	cfg := s.cfg.Get()
	locked := cfg.Locked() && !l.unlocked
	s.authMu.Lock()
	if s.sessions == nil {
		s.sessions = map[string]*session{}
	}
	if l.launcher || l.control { // one launcher (control screen) window, one session: a reloaded page replaces the last one
		for h, ss := range s.sessions {
			if ss.launcher && l.launcher || ss.control && l.control && ss.desk == l.desk {
				delete(s.sessions, h)
			}
		}
		locked = locked && !s.mainUnlockedLocked(now)
	}
	s.pruneSessionsLocked(now)
	s.sessions[auth.HashToken(tok)] = &session{exp: now.Add(sessionTTL), used: now, unlocked: !locked, launcher: l.launcher, control: l.control, desk: l.desk}
	s.authMu.Unlock()
	maxAge := int(sessionTTL.Seconds())
	if l.launcher || l.control {
		maxAge = 0 // a browser-session cookie: its server expiry slides (checkSession), the web view's life bounds it
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: tok, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "locked": locked, "lock": cfg.Lock.Mode})
}

// pruneSessionsLocked drops expired sessions and, at maxSessions, the least recently used ones (never an arbitrary
// one: the open Orbit window's session is in use and so the last to go). Caller holds authMu.
func (s *Server) pruneSessionsLocked(now time.Time) {
	for h, ss := range s.sessions {
		if now.After(ss.exp) {
			delete(s.sessions, h)
		}
	}
	for len(s.sessions) >= maxSessions {
		var oldest string
		var at time.Time
		for h, ss := range s.sessions {
			if oldest == "" || ss.used.Before(at) {
				oldest, at = h, ss.used
			}
		}
		delete(s.sessions, oldest)
	}
}

// mainUnlockedLocked: an Orbit window (or pop-out) session is unlocked and was used within idleRelock — the app lock
// is satisfied at this PC right now, so the quick launcher (opened by a hotkey on this PC's keyboard) may follow it.
// Caller holds authMu.
func (s *Server) mainUnlockedLocked(now time.Time) bool {
	for _, ss := range s.sessions {
		if !ss.follows() && ss.unlocked && !now.After(ss.exp) && now.Sub(ss.used) <= idleRelock {
			return true
		}
	}
	return false
}

// sameUser checks that the loopback peer process runs as this OS user. When the platform can't tell
// (platform.ErrUnsupported) it accepts: its caller also holds a launch token. (An agent's connect request uses
// peerIsUser: nothing else stands behind it.)
func (s *Server) sameUser(r *http.Request) (bool, error) {
	ok, err := s.peerIsUser(r)
	if err == platform.ErrUnsupported {
		return true, nil
	}
	return ok, err
}

// peerIsUser is the check itself, failing closed: "can't tell" (platform.ErrUnsupported) is a no. For a route
// with nothing else behind it (launcherGate without a session).
func (s *Server) peerIsUser(r *http.Request) (bool, error) {
	client, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false, err
	}
	var server netip.AddrPort
	if la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		server, _ = netip.ParseAddrPort(la.String())
	}
	ok, err := s.opt.SameUser(client, server)
	return ok && err == nil, err
}

// checkSession validates the cookie of a loopback request to the dashboard host. With the app lock on, a
// session idle for 5 min locks again; the quick launcher's then takes the Orbit window's unlock over, if it has one.
func (s *Server) checkSession(r *http.Request) sessionState {
	if !s.dashboardHost(r) || !s.sameOrigin(r) {
		return sessionNone
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return sessionNone
	}
	h := auth.HashToken(c.Value)
	now := s.opt.Now()
	locked := s.cfg.Get().Locked()
	s.authMu.Lock()
	defer s.authMu.Unlock()
	ss, ok := s.sessions[h]
	switch {
	case !ok:
		return sessionNone
	case now.After(ss.exp):
		delete(s.sessions, h)
		return sessionNone
	}
	if !locked {
		ss.unlocked = true
	} else if now.Sub(ss.used) > idleRelock {
		ss.unlocked = false
	}
	if ss.follows() { // PROTOCOL 23.4 (and 55): unlocked while the Orbit window is; relocks with it (LockSessions, idle)
		if locked && !ss.unlocked && !ss.held && s.mainUnlockedLocked(now) {
			ss.unlocked = true
		}
		ss.exp = now.Add(sessionTTL)
	}
	ss.used = now
	if !ss.unlocked {
		return sessionLocked
	}
	return sessionOK
}

// SessionUnlock marks the request's session unlocked (the app lock's PIN or Windows Hello succeeded).
func (s *Server) SessionUnlock(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	ss, ok := s.sessions[auth.HashToken(c.Value)]
	if ok {
		ss.unlocked, ss.held, ss.used = true, false, s.opt.Now()
	}
	return ok
}

// LockSessions locks every dashboard session (relock after idle/hidden, lock from the tray). No-op without
// the app lock.
func (s *Server) LockSessions() {
	if !s.cfg.Get().Locked() {
		return
	}
	s.authMu.Lock()
	for _, ss := range s.sessions {
		ss.unlocked = false
	}
	s.authMu.Unlock()
}

// relock: POST /api/app/relock — the page went idle or hidden.
func (s *Server) relock(w http.ResponseWriter, r *http.Request) {
	s.LockSessions()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "locked": s.cfg.Get().Locked()})
}
