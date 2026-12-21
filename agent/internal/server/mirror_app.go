// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"orbit/internal/adb"
	"orbit/internal/model"
)

// Phone screen through the Orbit app (PROTOCOL 52.5), for a phone this PC controls that way: no adb. The viewer's
// stream asks the phone ("control {screen}" in its inbox), the phone asks Android to capture its screen (the person
// taps Start on the phone) and uploads Orbit's framed capture to POST /api/control/screen (control.go), which feeds
// the same record pipeline the adb capture does; the viewer can't tell the difference. Touches and keys go down the
// phone's control stream. No phone sound on this path; app windows stay with Wireless debugging.

var (
	appScreenWait = ctrlScreenTTL          // the phone's upload must start this soon (the person taps Start)
	appInputLook  = 250 * time.Millisecond // how often the viewer's input state follows the control stream
)

// Sentences the viewer shows (as "error" info records; fatal ones end the stream with Reconnect).
const (
	appScreenRefused  = "The phone didn’t allow it: tap Start on the phone."
	appScreenNoStart  = "The phone didn’t start sharing its screen. Open it again and tap Start on the phone."
	appScreenEnded    = "The phone stopped sharing its screen."
	appScreenLost     = "Lost the connection to the phone."
	appInputWaiting   = "Waiting for the phone to connect for control"
	appNoWindows      = "Phone apps in their own windows need Wireless debugging. Choose Wireless debugging for this phone to use them."
	appNoSound        = "No phone sound through the Orbithread app. Choose Wireless debugging for this phone to hear it here."
	appControlOff     = "Turn on Control from your PC on the phone (Orbithread → Control from your PC) to see and control it here."
	appControlUpdate  = "Update Orbithread on the phone to see and control it without Wireless debugging."
	appControlOffline = "The phone isn’t connected right now."
)

// appControlWhy: why the phone can't be shown through the app now ("" = it can).
func appControlWhy(d model.Device) string {
	switch appStatus(d) {
	case "offline":
		return appControlOffline
	case "update":
		return appControlUpdate
	case "off":
		return appControlOff
	}
	return ""
}

// appMirrorStream is mirrorStream for a phone controlled through the Orbit app.
func (s *Server) appMirrorStream(w http.ResponseWriter, r *http.Request, d model.Device) {
	q := r.URL.Query()
	if q.Has("win") || q.Has("app") {
		writeErr(w, http.StatusConflict, appNoWindows)
		return
	}
	if why := appControlWhy(d); why != "" {
		writeErr(w, http.StatusConflict, why)
		return
	}
	m := s.startMirror(r.Context(), d.ID, "")
	defer s.endMirror(m)
	h := s.ctrl()
	sc := h.newScreen(m.ctx, d.ID, s.now())
	defer h.dropScreen(sc.id)
	errs, unlisten := h.listen(d.ID)
	defer unlisten()
	m.setInput(&ctrlInput{s: s, id: d.ID}, "")
	go s.appInputFollow(m)
	maxSide := min(intParam(q.Get("max"), mirrorDefaultMax, 320, 4096), mirrorCaptureMax)
	kbps := intParam(q.Get("kbps"), mirrorDefaultKbps, 500, 40000)
	s.ctrlWake(d.ID, model.ControlBody{Open: true}, true)
	s.ctrlWake(d.ID, model.ControlBody{Screen: &model.ControlScreen{Session: sc.id, Max: maxSide, Kbps: kbps}}, true)
	logf("mirror: %s asked through the Orbithread app", nameOrID(d))
	defer func() { // the capture stops on the phone
		if c := h.conn(d.ID); c != nil {
			c.sendJSON(map[string]string{"t": "screenstop"})
		}
	}()
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Time{}) // the answer waits for the person to tap Start on the phone
	// Nothing is answered until the phone's video arrives: a refusal before it is a plain 409 with a sentence.
	rec, why := appScreenFirst(m.ctx, sc, errs)
	if rec == nil {
		if why != "" && m.ctx.Err() == nil {
			logf("mirror: %s: %s", nameOrID(d), why)
			writeErr(w, http.StatusConflict, why)
		}
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", videoType)
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	rc.Flush()
	link := "tailscale"
	if d.Via == "lan" {
		link = "wifi"
	}
	run := &mirrorRun{m: m, w: w, rc: rc, kbps: kbps, maxSide: maxSide, fps: intParam(q.Get("fps"), mirrorDefaultFPS, 10, 120),
		why: appInputWaiting, link: link, pending: rec}
	logf("mirror: %s started through the Orbithread app", nameOrID(d))
	defer logf("mirror: %s ended", nameOrID(d))
	run.runApp(m.ctx, errs)
}

// appScreenFirst waits for the phone's upload: nil and the sentence for the viewer when the phone refused or didn't
// start in time (nil and "" when the viewer left).
func appScreenFirst(ctx context.Context, sc *ctrlScreen, errs <-chan string) (*mirrorRec, string) {
	limit := time.NewTimer(appScreenWait)
	defer limit.Stop()
	select {
	case <-ctx.Done():
		return nil, ""
	case rec := <-sc.ch:
		return rec, ""
	case why := <-errs:
		logf("mirror: the phone refused: %s", why)
		return nil, appScreenRefused
	case <-limit.C:
		return nil, appScreenNoStart
	}
}

// runApp records the phone's upload (r.pending) until either side ends. The viewer's "input" follows the control
// stream (appInputFollow).
func (r *mirrorRun) runApp(ctx context.Context, errs <-chan string) {
	now := time.Now()
	r.t0, r.wrote, r.secAt, r.secAbs = now, now, now, -1
	r.rate = newMirrorRate(r.kbps, now)
	r.opts = adb.RecordOpts{Framed: true, MaxSide: r.maxSide, Kbps: r.kbps, FPS: r.fps, APK: "orbit-app"}
	go func() { // the phone's sentences while it records (nothing focused to type into, …) reach the viewer
		for {
			select {
			case <-ctx.Done():
				return
			case why := <-errs:
				r.m.emit(injEvent{kind: "error", msg: why})
			}
		}
	}()
	end, _, _ := r.record(ctx)
	switch end {
	case recGone:
	case recStalled:
		r.fatal(appScreenLost, "no data")
	default:
		r.fatal(appScreenEnded, "")
	}
}

// appInputFollow tells the viewer whether input reaches the phone (its control stream is open), and keeps that
// stream wanted while the viewer is open.
func (s *Server) appInputFollow(m *mirror) {
	h := s.ctrl()
	var cur *ctrlConn
	defer func() {
		if cur != nil {
			cur.screens.Add(-1)
			cur.use(s.now())
		}
	}()
	t := time.NewTicker(appInputLook)
	defer t.Stop()
	first := true
	for {
		c := h.conn(m.dev)
		if c != cur || first {
			if cur != nil {
				cur.screens.Add(-1)
			}
			if c != nil {
				c.screens.Add(1)
				c.use(s.now())
				m.emit(injEvent{kind: "ready"})
			} else {
				m.emit(injEvent{kind: "gone", msg: appInputWaiting})
			}
			cur, first = c, false
		}
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ctrlInput is the viewer's input for a phone controlled through the Orbit app: the injector lines mirrorInput
// makes (PROTOCOL 24) become control stream lines (PROTOCOL 52.4). Lines with nothing to do there (rotate, the
// capture's own settings) are dropped; with no stream open, input is dropped and the phone asked to connect.
type ctrlInput struct {
	s  *Server
	id string
}

// Viewer keys that are Android key presses on the control stream (the others are "key" lines).
var ctrlViewerKeys = map[string]int{"enter": 66, "del": 67, "tab": 61, "esc": 111, "left": 21, "right": 22, "up": 19, "down": 20,
	"menu": 82}

// ctrlViewerNamed: viewer keys the phone does itself by name.
var ctrlViewerNamed = map[string]bool{"back": true, "home": true, "recents": true, "notifications": true, "power": true,
	"volume_up": true, "volume_down": true}

func (in *ctrlInput) Close() error { return nil }

func (in *ctrlInput) Write(b []byte) (int, error) {
	c := in.s.ctrl().conn(in.id)
	if c == nil {
		in.s.ctrlWake(in.id, model.ControlBody{Open: true}, false)
		return len(b), nil
	}
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		ctrlViewerLine(c, l)
	}
	return len(b), nil
}

func ctrlViewerLine(c *ctrlConn, l string) {
	verb, rest, _ := strings.Cut(l, " ")
	f := strings.Fields(rest)
	num := func(i int) string {
		if i >= len(f) {
			return "0"
		}
		v, err := strconv.ParseFloat(f[i], 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) { // NaN and Inf aren't JSON
			return "0"
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	switch verb {
	case "down", "move", "up":
		c.send([]byte(`{"t":"touch","a":"` + verb + `","x":` + num(0) + `,"y":` + num(1) + `}`))
	case "scroll": // the viewer's wheel at a point: the phone scrolls there (x, y added to "w")
		c.send([]byte(`{"t":"w","dx":` + num(2) + `,"dy":` + num(3) + `,"x":` + num(0) + `,"y":` + num(1) + `}`))
	case "key":
		if ctrlViewerNamed[rest] {
			c.send([]byte(`{"t":"key","k":"` + rest + `"}`))
		} else if code := ctrlViewerKeys[rest]; code != 0 {
			c.send([]byte(`{"t":"k","c":` + strconv.Itoa(code) + `,"up":false}`))
			c.send([]byte(`{"t":"k","c":` + strconv.Itoa(code) + `,"up":true}`))
		}
	case "text":
		var text string
		if json.Unmarshal([]byte(rest), &text) == nil && text != "" {
			if r := []rune(text); len(r) > ctrlMaxText {
				text = string(r[:ctrlMaxText])
			}
			c.sendJSON(map[string]string{"t": "text", "s": text})
		}
	}
}
