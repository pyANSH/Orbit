// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"orbit/internal/adb"
	"orbit/internal/model"
)

// Phone apps in their own window (PROTOCOL 24): GET …/mirror/stream?win=<id>&app=<pkg>&w=&h=&dpi= makes a display of
// its own on the phone (not shown on the phone's screen), starts the app there and streams only that display, with
// the records of the phone's screen. Each window is its own capture (dev.orbit.app.mirror.AppWindow) and injector
// (started with the display's id once the capture reports it), next to the phone's screen and to each other; ?win= on
// input, key and launch aims at it, POST …/mirror/window resizes it or changes its density. When its stream ends the
// capture ends, the display goes and the app on it is closed with it.

// Swapped by tests.
var (
	mirrorWindowStart = 15 * time.Second // an app window's display must be there this soon
	mirrorWindowStop  = 3 * time.Second  // how long a window's clean-up (pkill) may take when its stream ends
)

const (
	mirrorWindowMax = 4 // app windows per phone at once
	winMinSide      = 240
	winMaxSide      = 4096
	winMinDPI       = 72
	winMaxDPI       = 640
)

var (
	errTooManyWindows = errors.New("close a phone app window first")
	errOldWindowApp   = "the Orbithread app on the phone is too old for this — update it"
)

// winState is an app window's app, display and size (mirror.ws, under mirror.winMu).
type winState struct {
	pkg                  string
	display              int // the display's id on the phone (0 = not made yet)
	w, h, dpi            int // in use now (fitted within the largest side; the phone's capture may step down)
	reqW, reqH, reqDPI   int // as the viewer last asked for them
	maxSide              int
	launched, launchFail bool
}

func (m *mirror) window() winState {
	m.winMu.Lock()
	defer m.winMu.Unlock()
	return m.ws
}

func (m *mirror) setWindow(f func(*winState)) {
	m.winMu.Lock()
	f(&m.ws)
	m.winMu.Unlock()
}

// adbWindow is one open app window in GET …/adb.
type adbWindow struct {
	Win     string `json:"win"`
	Pkg     string `json:"pkg"`
	Display int    `json:"display"`
	W       int    `json:"w"`
	H       int    `json:"h"`
	DPI     int    `json:"dpi"`
}

func (s *Server) windowsOf(dev string) []*mirror {
	ms := &s.ext().mirror
	ms.mu.Lock()
	defer ms.mu.Unlock()
	out := make([]*mirror, 0, len(ms.wins[dev]))
	for _, m := range ms.wins[dev] {
		out = append(out, m)
	}
	return out
}

func (s *Server) windowOf(dev, win string) *mirror {
	ms := &s.ext().mirror
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.wins[dev][win]
}

// windowList: the phone's open app windows, by id.
func (s *Server) windowList(dev string) []adbWindow {
	out := []adbWindow{}
	for _, m := range s.windowsOf(dev) {
		ws := m.window()
		out = append(out, adbWindow{Win: m.win, Pkg: ws.pkg, Display: ws.display, W: ws.w, H: ws.h, DPI: ws.dpi})
	}
	slices.SortFunc(out, func(a, b adbWindow) int { return strings.Compare(a.Win, b.Win) })
	return out
}

// anyStream: the phone's screen stream, else one of its app windows; nil when none is open.
func (s *Server) anyStream(dev string) *mirror {
	if m := s.mirrorOf(dev); m != nil {
		return m
	}
	if l := s.windowsOf(dev); len(l) > 0 {
		return l[0]
	}
	return nil
}

// mirrorTarget: the stream ?win= names (an app window), else the phone's screen; else the reply is written.
func (s *Server) mirrorTarget(w http.ResponseWriter, r *http.Request) (*mirror, bool) {
	dev, win := r.PathValue("id"), r.URL.Query().Get("win")
	if win == "" {
		if m := s.mirrorOf(dev); m != nil {
			return m, true
		}
		writeErr(w, http.StatusConflict, "the phone's screen isn't open")
		return nil, false
	}
	if !adb.ValidWin(win) {
		writeErr(w, http.StatusBadRequest, "a window id is 4–32 letters, digits, - or _")
		return nil, false
	}
	if m := s.windowOf(dev, win); m != nil {
		return m, true
	}
	writeErr(w, http.StatusConflict, "that phone app window isn't open")
	return nil, false
}

// startWindow makes m the stream of app window win; one already open with that id ends first (the newest viewer
// wins). More than mirrorWindowMax windows of one phone: errTooManyWindows.
func (s *Server) startWindow(parent context.Context, dev, serial, win string) (*mirror, error) {
	ctx, cancel := context.WithCancel(parent)
	m := &mirror{dev: dev, serial: serial, ctx: ctx, cancel: cancel, done: make(chan struct{}), events: make(chan injEvent, 32), inWhy: "starting",
		replies: make(chan string, 256), win: win}
	ms := &s.ext().mirror
	ms.mu.Lock()
	if ms.wins == nil {
		ms.wins = map[string]map[string]*mirror{}
	}
	wins := ms.wins[dev]
	old := wins[win]
	if old == nil && len(wins) >= mirrorWindowMax {
		ms.mu.Unlock()
		cancel()
		return nil, errTooManyWindows
	}
	if wins == nil {
		wins = map[string]*mirror{}
		ms.wins[dev] = wins
	}
	wins[win] = m
	ms.mu.Unlock()
	if old != nil {
		old.cancel()
		select {
		case <-old.done:
		case <-time.After(mirrorTakeover):
		}
	}
	return m, nil
}

// windowSize checks a size the viewer asked for and fits it within maxSide (both even, the density shrinking with
// it, so the app's layout stays the same with fewer pixels).
func windowSize(w, h, dpi, maxSide int) (fw, fh, fdpi int, ok bool) {
	if w%2 != 0 || h%2 != 0 || w < winMinSide || h < winMinSide || w > winMaxSide || h > winMaxSide || dpi < winMinDPI || dpi > winMaxDPI {
		return 0, 0, 0, false
	}
	fw, fh = fitWithin(w, h, maxSide)
	fdpi = max(winMinDPI, int(int64(dpi)*int64(max(fw, fh))/int64(max(w, h))))
	return fw, fh, fdpi, true
}

const badWindowSize = "w and h are even numbers from 240 to 4096, dpi a number from 72 to 640"

// windowStream: GET …/mirror/stream?win=&app=&w=&h=&dpi=[&kbps=&fps=&max=] — one app in a window of its own.
func (s *Server) windowStream(w http.ResponseWriter, r *http.Request, d model.Device) {
	q := r.URL.Query()
	win, app := q.Get("win"), q.Get("app")
	if !adb.ValidWin(win) {
		writeErr(w, http.StatusBadRequest, "a window id is 4–32 letters, digits, - or _")
		return
	}
	if !adb.ValidPackage(app) {
		writeErr(w, http.StatusBadRequest, "not an app's package name")
		return
	}
	side := min(intParam(q.Get("max"), mirrorDefaultMax, 320, 4096), mirrorCaptureMax)
	ww, e1 := strconv.Atoi(q.Get("w"))
	wh, e2 := strconv.Atoi(q.Get("h"))
	dpi, e3 := strconv.Atoi(q.Get("dpi"))
	fw, fh, fdpi, valid := windowSize(ww, wh, dpi, side)
	if e1 != nil || e2 != nil || e3 != nil || !valid {
		writeErr(w, http.StatusBadRequest, badWindowSize)
		return
	}
	c, serial, why := s.adbConnected(r.Context(), d)
	if why != "" {
		writeErr(w, http.StatusConflict, why)
		return
	}
	if home := s.adbHome(r.Context(), d, c, serial); home != "" {
		serial = home
	}
	apk, err := c.PackagePath(r.Context(), serial)
	if err != nil {
		msg := "adb: " + err.Error()
		if errors.Is(err, adb.ErrNotInstalled) {
			msg = "Install Orbithread on the phone to open its apps in their own window."
		}
		writeErr(w, http.StatusConflict, msg)
		return
	}
	m, err := s.startWindow(r.Context(), d.ID, serial, win)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	defer s.endMirror(m)
	m.apk = apk
	m.ws = winState{pkg: app, w: fw, h: fh, dpi: fdpi, reqW: ww, reqH: wh, reqDPI: dpi, maxSide: side}
	m.cleanup = func() { // a capture that outlived its stream (a dropped link) would keep the display and the app
		ctx, cancel := context.WithTimeout(context.Background(), mirrorWindowStop)
		c.StopWindow(ctx, serial, win)
		cancel()
	}
	run := &mirrorRun{m: m, c: c, w: w, rc: http.NewResponseController(w), kbps: intParam(q.Get("kbps"), mirrorDefaultKbps, 500, 40000),
		maxSide: side, fps: intParam(q.Get("fps"), mirrorDefaultFPS, 10, 120), why: "starting", link: linkKind(serial)}
	start := time.Now()
	if code, msg := run.openWindow(m.ctx); code != 0 {
		writeErr(w, code, msg)
		return
	}
	rc := run.rc
	rc.SetReadDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", videoType)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	rc.Flush()
	logf("mirror: %s: an app window opened (%d ms)", nameOrID(d), time.Since(start).Milliseconds())
	defer logf("mirror: %s: an app window closed", nameOrID(d))
	run.runWindow(m.ctx)
}

// windowOpts: the recorder's options for the window as it is now.
func (r *mirrorRun) windowOpts() adb.RecordOpts {
	ws := r.m.window()
	return adb.RecordOpts{Kbps: r.rate.kbps, W: ws.w, H: ws.h, APK: r.m.apk, Framed: true, MaxSide: ws.maxSide, FPS: r.fps,
		Fixed: mirrorFixedRate, Win: r.m.win, DPI: ws.dpi, App: ws.pkg}
}

// openWindow starts the window's capture and waits until its display is there, before the stream's first byte:
// 0 when it is (record carries on with it), else the reply's status and message.
func (r *mirrorRun) openWindow(ctx context.Context) (int, string) {
	r.rate = newMirrorRate(r.kbps, time.Now())
	r.opts = r.windowOpts()
	rec, err := r.startRecorder(ctx)
	if err != nil {
		return http.StatusBadGateway, "couldn’t open a phone app window: " + err.Error()
	}
	t := time.NewTimer(mirrorWindowStart)
	defer t.Stop()
	var raw []byte
	for {
		select {
		case p, ok := <-rec.pieces:
			if !ok {
				rec.stop()
				return windowRefusal(string(raw) + rec.stderr.String())
			}
			if p.pkt == nil {
				if len(raw) < 2048 {
					raw = append(raw, p.raw[:min(len(p.raw), 2048-len(raw))]...)
				}
				continue
			}
			rec.early = append(rec.early, p)
			if p.pkt.Type == adb.PktInfo && strings.Contains(string(p.pkt.Data), `"display":`) {
				r.pending = rec
				return 0, ""
			}
		case <-t.C:
			rec.stop()
			return http.StatusBadGateway, "the phone didn’t open the app window in time — unlock it and try again"
		case <-ctx.Done():
			rec.stop()
			return http.StatusConflict, "the app window was closed"
		}
	}
}

// windowRefusal: what the window's capture said when it stopped before its display was there.
func windowRefusal(out string) (int, string) {
	switch {
	case adb.CaptureMissing(out):
		return http.StatusConflict, errOldWindowApp
	case strings.Contains(out, "need Android"):
		return http.StatusConflict, "Phone app windows need Android 11 or newer on the phone."
	case adb.Lost(out):
		return http.StatusConflict, "not connected — check Wireless debugging on the phone"
	}
	if l := firstText(out); l != "" {
		logf("mirror: an app window didn't open: %s", l)
		return http.StatusBadGateway, "couldn’t open a phone app window: " + strings.TrimPrefix(l, "app window stopped: ")
	}
	return http.StatusBadGateway, "couldn’t open a phone app window"
}

// runWindow streams the window until the viewer goes: its capture again when it stopped (a new display, the app
// opened on it again), the connection made again when it dropped.
func (r *mirrorRun) runWindow(ctx context.Context) {
	now := time.Now()
	r.t0, r.wrote, r.secAt, r.secAbs = now, now, now, -1
	fails, lost := 0, 0
	for ctx.Err() == nil {
		if r.pending == nil {
			r.opts = r.windowOpts()
		}
		end, frames, out := r.record(ctx)
		switch {
		case end == recGone:
			return
		case end == recStalled:
			if lost++; lost > mirrorLostTries {
				r.fatal("Lost the connection to the phone. Check that it’s on Wi-Fi and Wireless debugging is still on, then reconnect.", "no data")
				return
			}
			logf("mirror: the phone stopped sending an app window, reconnecting")
			r.info(map[string]any{"error": "Reconnecting to the phone…"})
			if !r.reconnect(ctx, true) {
				return
			}
			continue
		case end == recRestart || frames > 0:
			fails, lost = 0, 0
			continue
		case adb.Lost(out):
			if lost++; lost > mirrorLostTries {
				r.fatal("Lost the connection to the phone. Check that Wireless debugging is still on, then reconnect.", out)
				return
			}
			r.info(map[string]any{"error": "Reconnecting to the phone…"})
			if !r.reconnect(ctx, false) {
				return
			}
			continue
		case adb.CaptureMissing(out):
			r.fatal("Update Orbithread on the phone to open its apps in their own window.", out)
			return
		}
		if fails++; fails >= 3 {
			r.fatal("The phone app window stopped. Unlock the phone, then open it again.", out)
			return
		}
		if !r.wait(ctx, mirrorRetryWait) {
			return
		}
	}
}

// windowInfo handles an info packet of the window's capture: its display and size (input follows the display), the
// app's start, or the once-a-second readout. false when the viewer is gone.
func (r *mirrorRun) windowInfo(v map[string]any) bool {
	num := func(k string) int { f, _ := v[k].(float64); return int(f) }
	if app, ok := v["app"].(string); ok {
		r.m.setWindow(func(ws *winState) { ws.launched, ws.launchFail = v["launched"] == true, v["launched"] != true })
		if v["launched"] == true {
			return r.info(map[string]any{"app": app, "launched": true})
		}
		why, _ := v["error"].(string)
		if why = cleanLabel(why, 200); why == "" {
			why = "it has nothing to open"
		}
		logf("mirror: an app window couldn't open its app: %s", why)
		return r.info(map[string]any{"error": "couldn’t open the app: " + why})
	}
	if d := num("display"); d > 0 {
		r.m.setWindow(func(ws *winState) {
			ws.display = d
			if w, h := num("w"), num("h"); w > 0 && h > 0 { // the encoder's size is the display's (turned with the app)
				ws.w, ws.h = w, h
			}
			if dpi := num("dpi"); dpi > 0 {
				ws.dpi = dpi
			}
		})
		r.windowInput()
	}
	if _, enc := v["enc"]; enc {
		delete(v, "display")
		delete(v, "dpi")
		r.phone = v
	}
	return true
}

// windowInput keeps one injector running on the window's current display: started once the display is known, and
// again when the capture started over on a new display (the old injector ends when its display goes; it's told to
// stop at once).
func (r *mirrorRun) windowInput() {
	m := r.m
	want := m.window().display
	if want <= 0 || m.ctx.Err() != nil {
		return
	}
	if m.injActive.Load() == 0 {
		m.injDisplay.Store(int32(want))
		m.injActive.Add(1)
		m.wg.Add(1)
		go func() {
			defer m.injActive.Add(-1)
			m.runInjector(r.c)
		}()
		return
	}
	if int(m.injDisplay.Load()) != want {
		m.setInput(nil, "starting")
	}
}

// mirrorWindow: POST …/mirror/window?win= {"w","h","dpi"} — the app window's display resized and/or its density
// changed (zoom); any may be left out. A new config + key frame follows on its stream. → the values now in use.
func (s *Server) mirrorWindow(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("win") == "" {
		writeErr(w, http.StatusBadRequest, "which window? (?win=)")
		return
	}
	m, found := s.mirrorTarget(w, r)
	if !found {
		return
	}
	var in struct {
		W   *int `json:"w"`
		H   *int `json:"h"`
		DPI *int `json:"dpi"`
	}
	if !decode(w, r, &in) {
		return
	}
	ws := m.window()
	ww, wh, dpi := ws.reqW, ws.reqH, ws.reqDPI
	if in.W != nil {
		ww = *in.W
	}
	if in.H != nil {
		wh = *in.H
	}
	if in.DPI != nil {
		dpi = *in.DPI
	}
	fw, fh, fdpi, valid := windowSize(ww, wh, dpi, ws.maxSide)
	if !valid {
		writeErr(w, http.StatusBadRequest, badWindowSize)
		return
	}
	if err := m.send([]string{"capture size " + strconv.Itoa(fw) + " " + strconv.Itoa(fh) + " " + strconv.Itoa(fdpi)}); err != nil {
		code, msg := http.StatusBadGateway, err.Error()
		if errors.Is(err, errNoInput) {
			code, msg = http.StatusConflict, "the app window is still starting — try again in a moment"
		}
		writeErr(w, code, msg)
		return
	}
	m.setWindow(func(ws *winState) { ws.w, ws.h, ws.dpi, ws.reqW, ws.reqH, ws.reqDPI = fw, fh, fdpi, ww, wh, dpi })
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "w": fw, "h": fh, "dpi": fdpi})
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/devices/{id}/mirror/window", s.localOnly(s.mirrorWindow))
	})
}
