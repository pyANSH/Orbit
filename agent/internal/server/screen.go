// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"image"
	"image/jpeg"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Screen control (PROTOCOL 15, 19.6): sessions granted per paired device, the MJPEG stream of one monitor,
// remote input, the "Screen shared with …" banner, and the proxy that lets a dashboard view another PC.

const (
	maxViewers   = 2
	maxEvents    = 200
	maxText      = 4096
	keepFrame    = 3 * time.Second // an unchanged screen is re-sent this often (phones reconnect after 120 s without one)
	frameWrite   = 10 * time.Second
	proxyConnect = 5 * time.Second
	proxyRequest = 10 * time.Second
	boundary     = "frame"
)

// Screen captures and injects input on this machine; tests replace it.
type Screen interface {
	Monitors() ([]platform.Monitor, error)
	Open(m platform.Monitor, scale float64) (platform.Grabber, error)
	Input(m platform.Monitor, evs []platform.InputEvent) error
}

type platformScreen struct{}

func (platformScreen) Monitors() ([]platform.Monitor, error) { return platform.Monitors() }
func (platformScreen) Open(m platform.Monitor, scale float64) (platform.Grabber, error) {
	return platform.OpenScreen(m, scale)
}
func (platformScreen) Input(m platform.Monitor, evs []platform.InputEvent) error {
	return platform.SendInputEvents(m, evs)
}

// ShareInput is Input for the shared mouse: it always goes out (platform.ShareInputEvents).
func (platformScreen) ShareInput(m platform.Monitor, evs []platform.InputEvent) error {
	return platform.ShareInputEvents(m, evs)
}

// shareInputter is a Screen with its own way in for the shared mouse; one without it (tests) takes Input.
type shareInputter interface {
	ShareInput(m platform.Monitor, evs []platform.InputEvent) error
}

var errScreenOff = &apiError{http.StatusForbidden, "screen control is turned off on this PC"}

func (s *Server) screenOn() *apiError {
	if !s.cfg.Get().Screen {
		return errScreenOff
	}
	return nil
}

// displayAsleep is the operating system's part; tests replace it.
var displayAsleep = platform.DisplayAsleep

const (
	displayWait = 5 * time.Second        // how long a display that was asleep gets to come on
	displayLook = 100 * time.Millisecond // how often it is looked at meanwhile
)

// wakeForViewer turns a sleeping display on for a viewer that may see it: a Mac has nothing to show or to list
// while its display sleeps. It doesn't unlock anything: a locked PC shows its lock screen.
func (s *Server) wakeForViewer(p *auth.Peer) {
	if s.opt.Demo || p == nil || p.Can(auth.PermScreenView) == auth.Deny || !displayAsleep() {
		return
	}
	if err := wakeDisplay(); err != nil {
		logf("screen: the display is off and couldn't be turned on for a viewer: %v", err)
		return
	}
	for end := time.Now().Add(displayWait); displayAsleep(); time.Sleep(displayLook) {
		if time.Now().After(end) {
			logf("screen: the display is still off %v after it was turned on for a viewer", displayWait)
			return
		}
	}
	logf("screen: the display was off, turned on for a viewer")
}

func (s *Server) monitor(i int) (platform.Monitor, *apiError) {
	mons, err := s.opt.Screen.Monitors()
	if err != nil {
		logf("screen: can't be shared: %v", err)
		return platform.Monitor{}, execError(err)
	}
	if i < 0 || i >= len(mons) {
		return platform.Monitor{}, &apiError{http.StatusBadRequest, "no such monitor"}
	}
	return mons[i], nil
}

type monitorJSON struct {
	Index   int  `json:"index"`
	Width   int  `json:"width"`
	Height  int  `json:"height"`
	Primary bool `json:"primary"`
}

func (s *Server) screenInfo(w http.ResponseWriter, r *http.Request) {
	out := struct {
		Enabled  bool          `json:"enabled"`
		Monitors []monitorJSON `json:"monitors"`
		Mic      string        `json:"mic"` // virtual mic a viewer's microphone plays into; "" = none installed
		Video    []string      `json:"video,omitempty"`
		Windows  bool          `json:"windows,omitempty"`
		Pipe     bool          `json:"pipe"`
		Wheel    int           `json:"wheel,omitempty"` // smooth scrolling: "wheel" units to a notch; absent = whole notches only
		Admin    bool          `json:"admin"`           // admin mode is on here: control sessions may turn it on with the admin password (PROTOCOL 48.4)
	}{Monitors: []monitorJSON{}, Pipe: true, Wheel: platform.FineWheelPerNotch}
	if s.screenOn() == nil {
		s.wakeForViewer(peerOf(r))
		mons, err := s.opt.Screen.Monitors()
		if err != nil {
			logf("screen: can't be shared: %v", err)
			e := execError(err)
			writeErr(w, e.code, e.msg)
			return
		}
		out.Enabled = true
		out.Admin = s.adminReady()
		_, out.Mic = s.virtualMic()
		if _, ok := s.videoScreen(); ok {
			out.Video, out.Windows = []string{"h264"}, true
		}
		for _, m := range mons {
			out.Monitors = append(out.Monitors, monitorJSON{m.Index, m.Width, m.Height, m.Primary})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// queryNum reads a numeric query parameter (default def when absent) clamped to lo..hi.
func queryNum(q url.Values, name string, def, lo, hi float64) (float64, error) {
	v := strings.TrimSpace(q.Get(name))
	if v == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%s must be a number", name)
	}
	return min(max(f, lo), hi), nil
}

// The session routes, unless the routes table in server.go already lists them.
func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.handleMissing("POST /api/screen/session", "/api/screen/session", s.devSoft(auth.PermScreenView, s.screenSession))
		s.handleMissing("POST /api/devices/{id}/screen/session", "/api/devices/x/screen/session",
			s.localOnly(s.screenProxy("session", s.screenSession)))
		s.mux.Handle("POST /api/screen/release", s.devSoft(auth.PermScreenView, s.screenRelease))
		s.mux.Handle("POST /api/devices/{id}/screen/release", s.localOnly(s.screenProxy("release", s.screenRelease)))
		s.cfg.Watch(s.screenConfig)
	})
}

// screenConfig ends the screen sessions of a device that was unpaired or whose screen_view (or, for a control
// session, screen_control) was narrowed — allow → ask/deny, ask → deny — like phone links (29.6). An open stream or
// input pipe was authenticated once, when it started; without this it would outlive the device's revocation.
func (s *Server) screenConfig(old, new config.Config) {
	type cut struct{ view, control bool }
	cuts := map[string]cut{}
	for _, od := range old.Devices {
		nd, ok := new.Device(od.ID)
		narrowed := func(perm string) bool {
			return !ok || od.Perms[perm] != nd.Perms[perm] && nd.Perms[perm] != auth.Allow
		}
		if c := (cut{narrowed(auth.PermScreenView), narrowed(auth.PermScreenControl)}); c.view || c.control {
			cuts[od.ID] = c
		}
	}
	if len(cuts) == 0 {
		return
	}
	st := &s.ext().screen
	n := 0
	s.screenMu.Lock()
	for h, ss := range st.byHash {
		if c, ok := cuts[ss.device]; ok && !ss.local && (c.view || ss.control && c.control) {
			s.dropSession(st, h)
			n++
		}
	}
	s.screenMu.Unlock()
	if n > 0 {
		logf("screen: %d session(s) ended (device unpaired or its permission changed)", n)
		s.updateBanner()
	}
}

// handleMissing registers pattern (probed with path) unless the mux already routes it there.
func (s *Server) handleMissing(pattern, path string, h http.Handler) {
	method, _, _ := strings.Cut(pattern, " ")
	if req, err := http.NewRequest(method, "http://127.0.0.1"+path, nil); err == nil {
		if _, have := s.mux.Handler(req); have == pattern {
			return
		}
	}
	s.mux.Handle(pattern, h)
}

// ---- sessions (PROTOCOL 19.6) --------------------------------------------------------------------------

// A screen session is granted by POST /api/screen/session after the permission check (and the consent prompt
// for "ask"). It is bound to the peer's device, carries one stream, and ends with that stream, after 60 s
// without one, when the same device starts another session, or when the user clicks Stop on the banner.
// A stream handed over (POST /api/screen/release, or a new stream with takeover=1: the viewer moved to another
// window) ends without ending the session.

const (
	screenIdle        = 60 * time.Second
	maxScreenSessions = 4
	consentWait       = 45 * time.Second // the consent prompt answers within 30 s
	handOverWait      = 5 * time.Second  // a handed-over stream lets go of the capture within this
)

type screenSess struct {
	hash      string
	device    string
	name      string
	local     bool
	monitor   int
	control   bool
	streaming bool
	stop      context.CancelFunc // ends the stream
	done      chan struct{}      // closed when the running stream's handler is done (the capture let go)
	keep      bool               // the running stream ends without ending the session (handed over)
	idle      func() bool        // pending idle expiry
	held      []platform.Key     // keys held down by keydown events (released when the session ends)
	buttons   []string           // mouse buttons held down by down events (released when the session ends)
	mic       context.CancelFunc // ends the remote mic stream into this PC (mic.go)
	micGen    int
	input     atomic.Int64       // UnixNano of the last remote input (wakes an idle tile stream)
	video     *videoCtl          // the running video stream's controls (nil = none)
	area      image.Rectangle    // what the video shows, desktop px (input x/y map onto it); empty = the monitor
	window    uint64             // the shared window (0 = none)
	restore   func()             // puts a fitted window back
	fitted    uint64             // the window restore is for
	pipe      context.CancelFunc // ends the input pipe (screen_pipe.go)
	pipeGen   int
	admin     bool // admin mode (PROTOCOL 48.4): capture and input through the elevated screen helper
}

type screenState struct {
	byHash map[string]*screenSess // guarded by Server.screenMu
}

// Banner hooks; tests replace them.
var (
	showBanner = platform.ShowShareBanner
	hideBanner = platform.HideShareBanner
)

// screenConsent checks screen_view (and screen_control) for p, prompting for "ask". Consenting to control
// includes seeing the screen, so a device set to ask for both gets one prompt. Returns the refused permission.
func (s *Server) screenConsent(p *auth.Peer, control bool) string {
	if p.Can(auth.PermScreenView) == auth.Deny {
		return auth.PermScreenView
	}
	asked := false
	if control {
		d := p.Can(auth.PermScreenControl)
		if !s.allowed(p, auth.PermScreenControl, "see and control this screen") {
			return auth.PermScreenControl
		}
		asked = d == auth.Ask
	}
	if p.Can(auth.PermScreenView) == auth.Allow || asked {
		return ""
	}
	if !s.allowed(p, auth.PermScreenView, "see this screen") {
		return auth.PermScreenView
	}
	return ""
}

// screenSession: POST /api/screen/session {"monitor","control"} → {"session","monitor","control"}.
func (s *Server) screenSession(w http.ResponseWriter, r *http.Request) {
	if aerr := s.screenOn(); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	p := peerOf(r)
	if p == nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var in struct {
		Monitor int  `json:"monitor"`
		Control bool `json:"control"`
	}
	if !decode(w, r, &in) {
		return
	}
	s.wakeForViewer(p)
	m, aerr := s.monitor(in.Monitor)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(consentWait))
	if perm := s.screenConsent(p, in.Control); perm != "" {
		s.deny(w, p, perm)
		return
	}
	tok, aerr := s.startScreenSession(p, m.Index, in.Control)
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	admin := false
	s.screenMu.Lock()
	if ss, ok := s.ext().screen.byHash[auth.HashToken(tok)]; ok {
		admin = ss.admin
	}
	s.screenMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"session": tok, "monitor": m.Index, "control": in.Control, "admin": admin})
}

// startScreenSession registers a session for p (replacing p's previous one) and returns its token.
func (s *Server) startScreenSession(p *auth.Peer, monitor int, control bool) (string, *apiError) {
	tok := auth.NewToken()
	// Sessions start in the normal way: admin mode takes the admin password, per session (screen_admin.go).
	ss := &screenSess{hash: auth.HashToken(tok), device: p.DeviceID, name: p.Name, local: p.Local, monitor: monitor, control: control}
	st := &s.ext().screen
	s.screenMu.Lock()
	if st.byHash == nil {
		st.byHash = map[string]*screenSess{}
	}
	for h, old := range st.byHash {
		if old.device == p.DeviceID && old.local == p.Local {
			s.dropSession(st, h)
		}
	}
	if len(st.byHash) >= maxScreenSessions {
		s.screenMu.Unlock()
		return "", &apiError{http.StatusTooManyRequests, "this screen is already shared with too many devices"}
	}
	st.byHash[ss.hash] = ss
	hash := ss.hash
	ss.idle = s.opt.After(screenIdle, func() { s.expireScreen(hash) })
	s.screenMu.Unlock()
	if !p.Local {
		what := "Can see this screen"
		if control {
			what = "Can see and control this screen"
		}
		logf("screen: session started (control %v)", control)
		s.notify(platform.Note{Security: true, Device: p.Name, Title: what, Text: "Click Stop on the banner at the top of the screen to end it."})
	}
	s.updateBanner()
	return tok, nil
}

// dropSession removes a session and ends its stream. Caller holds screenMu.
func (s *Server) dropSession(st *screenState, hash string) {
	ss, ok := st.byHash[hash]
	if !ok {
		return
	}
	delete(st.byHash, hash)
	if ss.idle != nil {
		ss.idle()
	}
	if ss.stop != nil {
		ss.stop()
	}
	if ss.mic != nil {
		ss.mic()
	}
	if ss.pipe != nil {
		ss.pipe()
	}
	if ss.restore != nil {
		go ss.restore()
	}
	// A viewer that vanished mid-shortcut or mid-drag must not leave Ctrl, Win or a mouse button stuck down.
	if ups := releases(ss.held, ss.buttons); len(ups) > 0 && !s.opt.Demo && !s.opt.DryRun {
		go s.screenForSession(ss.admin, ss.hash).Input(platform.Monitor{}, ups)
	}
}

// endScreenSession ends one session (its stream closed).
func (s *Server) endScreenSession(hash string) {
	s.screenMu.Lock()
	s.dropSession(&s.ext().screen, hash)
	s.screenMu.Unlock()
	s.updateBanner()
}

// expireScreen ends a session that has had no stream for 60 s.
func (s *Server) expireScreen(hash string) {
	st := &s.ext().screen
	s.screenMu.Lock()
	ss, ok := st.byHash[hash]
	expired := ok && !ss.streaming
	if expired {
		ss.idle = nil
		s.dropSession(st, hash)
	}
	s.screenMu.Unlock()
	if expired {
		s.updateBanner()
	}
}

// StopScreenSessions ends every screen session and stream (banner "Stop", tray).
func (s *Server) StopScreenSessions() {
	st := &s.ext().screen
	s.screenMu.Lock()
	n := len(st.byHash)
	for h := range st.byHash {
		s.dropSession(st, h)
	}
	s.screenMu.Unlock()
	if n > 0 {
		logf("screen: all sessions stopped")
	}
	s.updateBanner()
}

// ScreenSessions is the number of active screen sessions.
func (s *Server) ScreenSessions() int {
	s.screenMu.Lock()
	defer s.screenMu.Unlock()
	return len(s.ext().screen.byHash)
}

// updateBanner shows "Screen shared with …" while a remote device holds a session, else hides it.
func (s *Server) updateBanner() {
	if s.opt.Demo {
		return
	}
	s.screenMu.Lock()
	var names []string
	mic := false
	for _, ss := range s.ext().screen.byHash {
		if !ss.local && !slices.Contains(names, ss.name) {
			names = append(names, ss.name)
		}
		mic = mic || (!ss.local && ss.mic != nil)
	}
	s.screenMu.Unlock()
	listening := s.listeningNames()
	if len(names) == 0 && len(listening) == 0 {
		hideBanner()
		return
	}
	var parts []string
	if len(names) > 0 {
		slices.Sort(names)
		text := "Screen shared with " + strings.Join(names, ", ")
		if mic {
			text += " · their mic is on"
		}
		parts = append(parts, text)
	}
	switch len(listening) {
	case 0:
	case 1:
		parts = append(parts, listening[0]+" is listening to this PC's sound")
	default:
		parts = append(parts, strings.Join(listening, ", ")+" are listening to this PC's sound")
	}
	showBanner(strings.Join(parts, " · "), s.stopShared, s.showOrbit)
}

// stopShared is the banner's Stop: every screen session and every phone listening to this PC's sound.
func (s *Server) stopShared() {
	s.StopScreenSessions()
	h := s.plink()
	for _, phone := range h.listening() {
		h.stopLink(phone, model.LinkListen, "")
	}
	s.updateBanner()
}

// listening are the phones with a running listen link.
func (h *linkHub) listening() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var phones []string
	for k := range h.active {
		if phone, kind, _ := strings.Cut(k, "\x00"); kind == model.LinkListen {
			phones = append(phones, phone)
		}
	}
	return phones
}

// listeningNames are the names of the phones that listen to this PC's sound now (PROTOCOL 29), sorted.
func (s *Server) listeningNames() []string {
	c := s.cfg.Get()
	var names []string
	for _, phone := range s.plink().listening() {
		name := phone
		if d, ok := c.Device(phone); ok && d.Name != "" {
			name = d.Name
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// listenStarted tells the user at this PC that a phone now listens to its sound, the way a screen session does:
// a security notification and the share banner with Stop (PROTOCOL 29).
func (s *Server) listenStarted(phone string) {
	name := phone
	if d, ok := s.cfg.Get().Device(phone); ok && d.Name != "" {
		name = d.Name
	}
	s.notify(platform.Note{Security: true, Device: name, Title: "Is listening to this PC's sound",
		Text: "Click Stop on the banner at the top of the screen to end it."})
	s.updateBanner()
}

// showOrbit brings the Orbit window up (the banner's "Open Orbit").
func (s *Server) showOrbit() {
	if s.opt.OnShow != nil {
		s.opt.OnShow()
	}
}

var errNoSession = &apiError{http.StatusForbidden, "no screen session — start one first"}

// sessionOf finds the request's ?session= for its peer. Caller holds screenMu.
func (s *Server) sessionOf(r *http.Request) (*screenSess, *apiError) {
	p := peerOf(r)
	tok := r.URL.Query().Get("session")
	if p == nil || tok == "" {
		return nil, errNoSession
	}
	ss, ok := s.ext().screen.byHash[auth.HashToken(tok)]
	if !ok || ss.device != p.DeviceID || ss.local != p.Local {
		return nil, errNoSession
	}
	return ss, nil
}

// addViewer reserves one of the stream slots.
func (s *Server) addViewer(delta int) bool {
	s.screenMu.Lock()
	if delta > 0 && s.viewers >= maxViewers {
		s.screenMu.Unlock()
		return false
	}
	s.viewers += delta
	n := s.viewers
	s.screenMu.Unlock()
	if s.opt.OnScreen != nil {
		s.opt.OnScreen(n)
	}
	return true
}

// Viewers is the number of open screen streams.
func (s *Server) Viewers() int { s.screenMu.Lock(); defer s.screenMu.Unlock(); return s.viewers }

// screenStream: GET /api/screen/stream?session=…[&fps&scale&q&fmt&cursor] — the session's one stream (its monitor):
// MJPEG, changed tiles with fmt=tiles (PROTOCOL 20.5), or H.264 with fmt=h264 (20.6).
func (s *Server) screenStream(w http.ResponseWriter, r *http.Request) {
	if aerr := s.screenOn(); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	q := r.URL.Query()
	format := q.Get("fmt")
	video := format == "h264"
	var vo videoOpts
	var fps, scale, qual float64
	var err error
	switch format {
	case "", "mjpeg", "tiles":
		var err2, err3, err4 error
		fps, err2 = queryNum(q, "fps", 10, 1, 20)
		scale, err3 = queryNum(q, "scale", 0.5, 0.2, 1)
		qual, err4 = queryNum(q, "q", 60, 30, 90)
		err = errors.Join(err2, err3, err4)
	case "h264":
		vo, err = parseVideoOpts(q)
		if _, ok := s.videoScreen(); err == nil && !ok {
			writeErr(w, http.StatusConflict, "this PC can't stream video")
			return
		}
	default:
		err = errors.New(`fmt must be "tiles", "mjpeg" or "h264"`)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.screenMu.Lock()
	ss, aerr := s.sessionOf(r)
	if aerr == nil && ss.streaming && q.Get("takeover") == "1" { // the viewer moved to another window: this replaces its stream
		s.handOver(ss)
		ss, aerr = s.sessionOf(r)
	}
	if aerr == nil && ss.streaming {
		aerr = &apiError{http.StatusConflict, "this session is already streaming"}
	}
	if aerr == nil && video && ss.admin { // the helper captures frames, not video (PROTOCOL 48.4)
		aerr = &apiError{http.StatusConflict, "admin mode streams the basic picture"}
	}
	admin := aerr == nil && ss.admin
	var monitor int
	var hash string
	var input *atomic.Int64
	var ctl *videoCtl
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	done := make(chan struct{})
	if aerr == nil {
		defer close(done) // last: after the capture and the viewer slot are let go
		ss.streaming, ss.stop, ss.done, ss.keep = true, cancel, done, false
		if ss.idle != nil {
			ss.idle()
			ss.idle = nil
		}
		monitor, hash, input = ss.monitor, ss.hash, &ss.input
		ss.area, ss.window, ss.video = image.Rectangle{}, 0, nil
		if video {
			ctl = newVideoCtl()
			ss.video = ctl
		}
	}
	s.screenMu.Unlock()
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	s.restoreOther(hash, vo.window)
	if video && vo.monitor >= 0 { // the monitor the viewer last picked (PROTOCOL 20.6)
		monitor = vo.monitor
	}
	s.wakeForViewer(peerOf(r))
	m, aerr := s.monitor(monitor)
	if aerr != nil {
		s.streamOver(hash, done)
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	if !s.addViewer(1) {
		s.streamOver(hash, done)
		writeErr(w, http.StatusTooManyRequests, "this screen is already shared twice")
		return
	}
	defer s.addViewer(-1)
	if video {
		s.streamVideo(ctx, w, hash, done, ctl, m, vo)
		return
	}
	defer s.streamOver(hash, done) // the session ends with its stream
	// GDI objects stay with the thread that made them.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	g, err := s.screenForSession(admin, hash).Open(m, scale)
	if err != nil {
		e := execError(err)
		writeErr(w, e.code, e.msg)
		return
	}
	defer func() { g.Close() }()
	if h, ok := g.(platform.CursorHider); ok && q.Get("cursor") == "0" {
		h.HideCursor(true)
	}
	logf("screen: stream started")
	defer logf("screen: stream ended")

	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{}) // the server's ReadTimeout would cancel the request context mid-stream
	h := w.Header()
	h.Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	if format == "tiles" {
		h.Set("Content-Type", tilesType)
	}
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	rc.Flush()
	if format == "tiles" {
		s.streamTiles(ctx, w, rc, &g, m, scale, int(fps), int(qual), input)
		return
	}
	s.streamFrames(ctx, w, rc, &g, m, scale, int(fps), int(qual))
}

// parseVideoOpts reads a video stream's query (PROTOCOL 20.6).
func parseVideoOpts(q url.Values) (videoOpts, error) {
	fps, e1 := queryNum(q, "fps", 60, 5, 60)
	kbps, e2 := queryNum(q, "kbps", 8000, minKbps, maxKbpsLimit)
	scale, e3 := queryNum(q, "scale", 1, 0.25, 1)
	fw, e4 := queryNum(q, "fitw", 0, 0, 16384)
	fh, e5 := queryNum(q, "fith", 0, 0, 16384)
	o := videoOpts{fps: int(fps), kbps: int(kbps), auto: q.Get("auto") != "0", scale: scale, work: q.Get("area") == "work",
		fitW: int(fw), fitH: int(fh)}
	mon, e7 := queryNum(q, "monitor", -1, -1, 64)
	o.monitor = int(mon)
	var e6 error
	if wid := q.Get("window"); wid != "" {
		var ok bool
		if o.window, ok = platform.ParseWindowID(wid); !ok {
			e6 = errors.New("window must be a window id")
		}
	}
	return o, errors.Join(e1, e2, e3, e4, e5, e6, e7)
}

// releaseStream: the session's stream (done) didn't start, or was handed over; the session stays (idle expiry
// armed again).
func (s *Server) releaseStream(hash string, done chan struct{}) {
	s.screenMu.Lock()
	if ss, ok := s.ext().screen.byHash[hash]; ok && ss.done == done {
		s.unclaim(ss)
	}
	s.screenMu.Unlock()
}

// unclaim: the session has no stream any more. Caller holds screenMu.
func (s *Server) unclaim(ss *screenSess) {
	hash := ss.hash
	ss.streaming, ss.stop, ss.video, ss.done, ss.keep = false, nil, nil, nil, false
	if ss.idle != nil {
		ss.idle()
	}
	ss.idle = s.opt.After(screenIdle, func() { s.expireScreen(hash) })
}

// streamOver: the session's stream (done) ended. The session ends with it unless the stream was handed over.
func (s *Server) streamOver(hash string, done chan struct{}) {
	st := &s.ext().screen
	s.screenMu.Lock()
	ss, ok := st.byHash[hash]
	if !ok || ss.done != done {
		s.screenMu.Unlock()
		return
	}
	if ss.keep {
		s.unclaim(ss)
		s.screenMu.Unlock()
		return
	}
	s.dropSession(st, hash)
	s.screenMu.Unlock()
	s.updateBanner()
}

// handOver ends ss's running stream without ending the session and waits (a while) until it let go of the capture.
// Caller holds screenMu; it is unlocked while waiting, so ss must be looked up again afterwards.
func (s *Server) handOver(ss *screenSess) {
	if !ss.streaming {
		return
	}
	ss.keep = true
	stop, done := ss.stop, ss.done
	s.screenMu.Unlock()
	if stop != nil {
		stop()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(handOverWait):
		}
	}
	s.screenMu.Lock()
}

// screenRelease: POST /api/screen/release?session=… → {"ok":true} — the viewer lets go of its stream but keeps the
// session (it moves to another window there, which streams on it next, PROTOCOL 20.6). Answers once the stream ended;
// the session then ends after 60 s without a stream, as usual.
func (s *Server) screenRelease(w http.ResponseWriter, r *http.Request) {
	s.screenMu.Lock()
	ss, aerr := s.sessionOf(r)
	if aerr == nil {
		s.handOver(ss)
	}
	s.screenMu.Unlock()
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// streamFrames writes JPEG parts until the client goes away, screen control is turned off, or a write fails.
// Unchanged frames are skipped before any conversion.
func (s *Server) streamFrames(ctx context.Context, w io.Writer, rc *http.ResponseController, g *platform.Grabber,
	m platform.Monitor, scale float64, fps, quality int) {
	tick := time.NewTicker(time.Second / time.Duration(fps))
	defer tick.Stop()
	seed := maphash.MakeSeed()
	var buf frameBuf
	var img *image.RGBA
	var last uint64
	var sent, checked time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if now := time.Now(); now.Sub(checked) >= time.Second {
			checked = now
			if _, ok := s.recheck(g, &m, scale); !ok {
				return
			}
		}
		f, err := grabFrame(*g)
		if err != nil {
			continue // locked or secure desktop: try again next tick
		}
		sum := maphash.Bytes(seed, f.Pix)
		if sum == last && time.Since(sent) < keepFrame {
			continue
		}
		if img == nil || img.Rect.Dx() != f.W || img.Rect.Dy() != f.H {
			img = image.NewRGBA(image.Rect(0, 0, f.W, f.H))
		}
		toRGBA(img, f)
		buf.b = buf.b[:0]
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
			logf("screen: jpeg: %v", err)
			return
		}
		rc.SetWriteDeadline(time.Now().Add(frameWrite))
		if _, err := fmt.Fprintf(w, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", boundary, len(buf.b)); err != nil {
			return
		}
		buf.b = append(buf.b, '\r', '\n')
		if !writeChunk(w, rc, buf.b) {
			return
		}
		last, sent = sum, time.Now()
	}
}

// toRGBA converts a whole raw frame into img (same size).
func toRGBA(img *image.RGBA, f platform.Frame) {
	if !f.BGRA && f.Stride == img.Stride {
		copy(img.Pix, f.Pix)
		return
	}
	for y := range f.H {
		src, dst := f.Pix[y*f.Stride:y*f.Stride+f.W*4], img.Pix[y*img.Stride:y*img.Stride+f.W*4]
		if !f.BGRA {
			copy(dst, src)
			continue
		}
		for i := 0; i+3 < len(src); i += 4 {
			s, d := src[i:i+4:i+4], dst[i:i+4:i+4]
			d[0], d[1], d[2], d[3] = s[2], s[1], s[0], 0xFF
		}
	}
}

// rawEvent is one input event as sent by a client (PROTOCOL 15).
type rawEvent struct {
	T  string   `json:"t"`
	X  *float64 `json:"x"`
	Y  *float64 `json:"y"`
	DX float64  `json:"dx"`
	DY float64  `json:"dy"`
	B  string   `json:"b"`
	N  int      `json:"n"`
	S  string   `json:"s"`
	K  string   `json:"k"`
	// PROTOCOL 20.6
	MS      uint32  `json:"ms"`
	FPS     int     `json:"fps"`
	Kbps    int     `json:"kbps"`
	Auto    *bool   `json:"auto"`
	Scale   float64 `json:"scale"`
	Monitor *int    `json:"monitor"`
	Window  string  `json:"window"`
	Area    string  `json:"area"`
	W       int     `json:"w"`
	H       int     `json:"h"`
	VK      int     `json:"vk"`
	SC      int     `json:"sc"`
	Ext     bool    `json:"ext"`
	Up      bool    `json:"up"`
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// parseEvents validates client events into platform input events.
func parseEvents(raw []rawEvent) ([]platform.InputEvent, error) {
	if len(raw) > maxEvents {
		return nil, fmt.Errorf("at most %d events per request", maxEvents)
	}
	out := make([]platform.InputEvent, 0, len(raw))
	for i, r := range raw {
		bad := func(msg string) error { return fmt.Errorf("event %d: %s", i+1, msg) }
		if !finite(r.DX) || !finite(r.DY) {
			return nil, bad("dx and dy must be numbers")
		}
		e := platform.InputEvent{Kind: r.T}
		switch r.T {
		case "move":
			if r.X == nil || r.Y == nil || !finite(*r.X) || !finite(*r.Y) {
				return nil, bad("move needs x and y between 0 and 1")
			}
			e.X, e.Y = min(max(*r.X, 0), 1), min(max(*r.Y, 0), 1)
		case "rel":
			if math.Abs(r.DX) > 10000 || math.Abs(r.DY) > 10000 {
				return nil, bad("dx and dy must be within ±10000")
			}
			e.DX, e.DY = int(math.Round(r.DX)), int(math.Round(r.DY))
		case "down", "up", "click":
			e.Button = cmp.Or(r.B, "left")
			if e.Button != "left" && e.Button != "right" && e.Button != "middle" {
				return nil, bad(`b must be "left", "right" or "middle"`)
			}
			if r.T == "click" {
				e.Count = min(max(r.N, 1), 2)
			}
		case "scroll":
			if math.Abs(r.DX) > 100 || math.Abs(r.DY) > 100 {
				return nil, bad("scroll at most 100 notches")
			}
			e.DX, e.DY = int(math.Round(r.DX)), int(math.Round(r.DY))
			if e.DX == 0 && e.DY == 0 {
				continue
			}
		case "wheel": // smooth scrolling, only where info lists it (PROTOCOL 15)
			if limit := 100 * float64(platform.FineWheelPerNotch); limit == 0 || math.Abs(r.DX) > limit || math.Abs(r.DY) > limit {
				return nil, bad("wheel isn't supported here, or is more than 100 notches")
			}
			e.DX, e.DY = int(math.Round(r.DX)), int(math.Round(r.DY))
			if e.DX == 0 && e.DY == 0 {
				continue
			}
		case "text":
			if r.S == "" || len(r.S) > maxText {
				return nil, bad(fmt.Sprintf("text must be 1–%d bytes", maxText))
			}
			e.Text = r.S
		case "key", "keydown", "keyup":
			keys, err := platform.ParseKeys(r.K)
			if err != nil {
				return nil, bad(err.Error())
			}
			e.Keys = keys
		case "vk":
			if r.VK < 1 || r.VK > 254 || r.SC < 0 || r.SC > 0x1FF {
				return nil, bad("vk must be 1–254 and sc 0–511")
			}
			e.Keys, e.Scan, e.Up = []platform.Key{{VK: uint16(r.VK), Ext: r.Ext}}, uint16(r.SC), r.Up
		case "paste":
			if r.S == "" || len(r.S) > maxClipboard {
				return nil, bad(fmt.Sprintf("paste must be 1–%d bytes", maxClipboard))
			}
			e.Text = r.S
		default:
			return nil, bad(fmt.Sprintf("unknown event type %q", r.T))
		}
		out = append(out, e)
	}
	return out, nil
}

// screenInput: POST /api/screen/input?session=… {"events"} — input only for a control session whose stream is
// open (onto its monitor, or its shared window); the video stream's control events for any session. pipe=1 streams.
func (s *Server) screenInput(w http.ResponseWriter, r *http.Request) {
	if aerr := s.screenOn(); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	// Settings → Features → Remote control (modules.remote) off: a phone's mouse and keyboard input is refused like
	// any switched-off feature; the video stream's control events (acks) still pass, so viewing goes on.
	p := peerOf(r)
	remoteOff := p != nil && !p.Local && !auth.IsPC(p.Kind) && !s.moduleOn("remote")
	if r.URL.Query().Get("pipe") == "1" {
		if remoteOff {
			writeErr(w, http.StatusForbidden, "module off")
			return
		}
		s.inputPipe(w, r)
		return
	}
	tok := r.URL.Query().Get("session")
	s.screenMu.Lock()
	_, aerr := s.sessionOf(r)
	s.screenMu.Unlock()
	if aerr != nil || p == nil {
		writeErr(w, errNoSession.code, errNoSession.msg)
		return
	}
	var in struct {
		Events []rawEvent `json:"events"`
	}
	if !decode(w, r, &in) {
		return
	}
	if remoteOff && slices.ContainsFunc(in.Events, func(e rawEvent) bool { return !isControl(e.T) }) {
		writeErr(w, http.StatusForbidden, "module off")
		return
	}
	if aerr := s.applyInput(p, tok, in.Events); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	ok(w)
}

// ctrlV pastes what a paste event put on the clipboard: Command-V on a Mac ("cmd" is Command there).
var ctrlV = pasteKeys(goos)

func pasteKeys(goos string) []platform.Key {
	combo := "ctrl+v"
	if goos == "darwin" {
		combo = "cmd+v"
	}
	keys, _ := platform.ParseKeys(combo)
	return keys
}

// inject sends evs in order; a paste event puts its text on this PC's clipboard (without syncing it back out)
// and presses Ctrl+V, so editors get the text in one piece instead of typed with auto-indent and auto-close.
// done = how many of evs were injected: all of them without an error.
func (s *Server) inject(scr Screen, m platform.Monitor, evs []platform.InputEvent) (done int, err error) {
	start := 0
	for i, e := range evs {
		if e.Kind != "paste" {
			continue
		}
		if i > start {
			if err := scr.Input(m, evs[start:i]); err != nil {
				return start, err
			}
		}
		start = i + 1
		s.clip.remember(clipHash(e.Text))
		if err := s.opt.Desktop.SetClipboard(e.Text); err != nil {
			return i, fmt.Errorf("couldn't set the clipboard: %w", err)
		}
		if err := scr.Input(m, []platform.InputEvent{{Kind: "key", Keys: ctrlV}}); err != nil {
			return i, err
		}
	}
	if start < len(evs) {
		if err := scr.Input(m, evs[start:]); err != nil {
			return start, err
		}
	}
	return len(evs), nil
}

// heldAfter is the set of keys still down after evs (keydown adds, keyup removes).
func heldAfter(held []platform.Key, evs []platform.InputEvent) []platform.Key {
	for _, e := range evs {
		for _, k := range e.Keys {
			switch {
			case e.Kind == "keydown", e.Kind == "vk" && !e.Up:
				if !slices.Contains(held, k) {
					held = append(held, k)
				}
			case e.Kind == "keyup", e.Kind == "vk":
				held = slices.DeleteFunc(held, func(h platform.Key) bool { return h.VK == k.VK })
			}
		}
	}
	return held
}

// buttonsAfter is the set of mouse buttons still down after evs.
func buttonsAfter(held []string, evs []platform.InputEvent) []string {
	for _, e := range evs {
		switch e.Kind {
		case "down":
			if !slices.Contains(held, e.Button) {
				held = append(held, e.Button)
			}
		case "up", "click": // a click ends with the button up
			held = slices.DeleteFunc(held, func(b string) bool { return b == e.Button })
		}
	}
	return held
}

// releases lets go of keys and mouse buttons.
func releases(keys []platform.Key, buttons []string) []platform.InputEvent {
	var ups []platform.InputEvent
	for _, b := range buttons {
		ups = append(ups, platform.InputEvent{Kind: "up", Button: b})
	}
	if len(keys) > 0 {
		ups = append(ups, platform.InputEvent{Kind: "keyup", Keys: keys})
	}
	return ups
}

// ---- proxy (dashboard → another agent) -----------------------------------------------------------------

// screenProxy serves /api/devices/{id}/screen/<op>: locally for this PC, else forwarded to that agent.
func (s *Server) screenProxy(op string, here http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dev, found := s.reg.Device(r.PathValue("id"))
		switch {
		case !found:
			writeErr(w, http.StatusNotFound, "unknown device")
		case dev.Source == "self", dev.Agent && s.opt.Demo: // demo: other PCs show this agent's fake screen
			if op == "stream" {
				defer s.endRemoteSession(dev.ID, r.URL.Query().Get("session"))
			}
			here(w, r)
		case !dev.Agent:
			writeErr(w, http.StatusBadRequest, "device cannot run this action")
		case dev.Host == "":
			writeErr(w, http.StatusBadGateway, dev.Name+" has no address")
		case op == "input":
			s.proxyInput(w, r, dev)
		default:
			s.proxyScreen(w, r, dev, op)
		}
	}
}

// proxiedType is the Content-Type relayed for a proxied screen op: the other PC's body is never served as anything that
// could render (HTML, SVG…). Only a live stream keeps its frame type (MJPEG multipart, tiles or video); the rest is JSON.
func proxiedType(stream bool, ct string) string {
	if mt, _, err := mime.ParseMediaType(ct); stream && err == nil && (strings.HasPrefix(mt, "multipart/") || mt == tilesType || mt == videoType) {
		return ct
	}
	if stream {
		return "application/octet-stream"
	}
	return "application/json; charset=utf-8"
}

// proxyScreen forwards as this PC (its pairing token). The stream is relayed chunk by chunk (no buffering) and ends when either
// side goes away: the browser closing cancels the upstream request.
func (s *Server) proxyScreen(w http.ResponseWriter, r *http.Request, dev model.Device, op string) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	limit := proxyRequest
	switch op {
	case "stream":
		limit = proxyConnect // until the response headers arrive
	case "session":
		limit = consentWait // the other PC may be showing its consent prompt
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(consentWait + 5*time.Second))
	}
	timer := time.AfterFunc(limit, cancel)
	defer timer.Stop()
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(dev.Host, strconv.Itoa(cmp.Or(dev.Port, model.DefaultPort))),
		Path: "/api/screen/" + op, RawQuery: r.URL.RawQuery}
	var body io.Reader
	if r.Method == http.MethodPost {
		body = r.Body
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	resp, err := s.opt.Client.Do(req) // the agent transport adds our token; the other PC names us from it
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Couldn't reach "+dev.Name)
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		writeErr(w, http.StatusBadGateway, "this PC isn't paired with "+dev.Name+" — pair them first")
		return
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		writeErr(w, http.StatusNotImplemented, "Update Orbithread on "+dev.Name+" to control its screen")
		return
	}
	stream := op == "stream" && resp.StatusCode == http.StatusOK
	if stream && !timer.Stop() {
		return // the connect limit hit just now
	}
	h := w.Header()
	h.Set("Content-Type", proxiedType(stream, resp.Header.Get("Content-Type")))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(resp.StatusCode)
	if !stream {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if op == "info" && resp.StatusCode == http.StatusOK {
			s.noteCaps(dev.ID, body)
		}
		w.Write(body)
		return
	}
	defer s.endRemoteSession(dev.ID, r.URL.Query().Get("session")) // its pipe and keyboard grab end with the stream
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.Flush()
	buf := make([]byte, 64<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			rc.SetWriteDeadline(time.Now().Add(frameWrite))
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if rc.Flush() != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
