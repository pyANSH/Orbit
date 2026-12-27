// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Input that never waits for a round trip, window sharing and the keyboard grab (PROTOCOL 20.6). The viewing PC
// keeps one streamed POST per session open to the viewed PC (the input pipe) and answers the dashboard at once.

const (
	maxWindows = 64
	pipeWrite  = 5 * time.Second // a pipe write blocked this long: the path is gone
	ndjsonType = "application/x-ndjson"
)

// keyGrabSet installs the low-level keyboard hook; tests replace it.
var keyGrabSet = platform.SetKeyGrab

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.handleMissing("GET /api/screen/windows", "/api/screen/windows", s.devSoft(auth.PermScreenView, s.screenWindows))
		s.handleMissing("GET /api/devices/{id}/screen/windows", "/api/devices/x/screen/windows",
			s.localOnly(s.screenProxy("windows", s.screenWindows)))
		s.mux.Handle("POST /api/app/keys", s.localOnly(s.appKeys))
	})
}

// remoteInput is the viewing side's state: pipes to other PCs, what they can do, the keyboard grab.
type remoteInput struct {
	mu    sync.Mutex
	pipes map[string]*inputPipe // device ID + "\x00" + session token
	caps  map[string]bool       // device ID → its agent has the input pipe (from its screen info)
	grab  *keyGrab
}

func (s *Server) remote() *remoteInput {
	ri := &s.ext().remote
	ri.mu.Lock()
	if ri.pipes == nil {
		ri.pipes, ri.caps = map[string]*inputPipe{}, map[string]bool{}
	}
	ri.mu.Unlock()
	return ri
}

// ---- control events ----------------------------------------------------------------------------------------

// isControl: events for the video stream rather than the keyboard and mouse (allowed in view-only sessions).
func isControl(t string) bool {
	switch t {
	case "ack", "idr", "rate", "target", "fit":
		return true
	}
	return false
}

// applyControl hands control events to the session's running video stream (none: they are dropped).
func applyControl(vc *videoCtl, evs []rawEvent, now time.Time) error {
	for i, e := range evs {
		bad := func(msg string) error { return fmt.Errorf("event %d: %s", i+1, msg) }
		switch e.T {
		case "ack":
			if vc != nil {
				vc.ack(e.MS, now)
			}
			continue
		case "target":
			if e.Area != "" && e.Area != "full" && e.Area != "work" {
				return bad(`area must be "full" or "work"`)
			}
			t := videoTarget{work: e.Area == "work"}
			if e.Monitor != nil {
				t.monitor = *e.Monitor
			}
			if e.Window != "" {
				id, ok := platform.ParseWindowID(e.Window)
				if !ok {
					return bad("window must be a window id")
				}
				t.window = id
			}
			if vc != nil {
				vc.mu.Lock()
				vc.target = &t
				vc.mu.Unlock()
			}
			continue
		case "fit":
			if e.W < 16 || e.H < 16 || e.W > 16384 || e.H > 16384 {
				return bad("fit needs w and h between 16 and 16384")
			}
		case "rate":
			if !finite(e.Scale) {
				return bad("scale must be a number")
			}
		}
		if vc == nil {
			continue
		}
		vc.mu.Lock()
		switch e.T {
		case "idr":
			vc.idr = true
		case "fit":
			vc.fit = [2]int{e.W, e.H}
		case "rate":
			r := videoRate{fps: min(max(cmp.Or(e.FPS, 60), 5), 60), kbps: min(max(cmp.Or(e.Kbps, 8000), minKbps), maxKbpsLimit),
				auto: e.Auto == nil || *e.Auto, scale: 1}
			if e.Scale > 0 {
				r.scale = min(max(e.Scale, 0.25), 1)
			}
			vc.rate = &r
		}
		vc.mu.Unlock()
	}
	return nil
}

// ---- applying input (the viewed PC) ------------------------------------------------------------------------

// sessionFor finds tok's session for p; p == nil (this agent's own key grab) skips the device check. Caller holds
// screenMu.
func (s *Server) sessionFor(p *auth.Peer, tok string) (*screenSess, *apiError) {
	if tok == "" {
		return nil, errNoSession
	}
	ss, ok := s.ext().screen.byHash[auth.HashToken(tok)]
	if !ok || p != nil && (ss.device != p.DeviceID || ss.local != p.Local) {
		return nil, errNoSession
	}
	return ss, nil
}

// needsFront: events that act on whatever is in front where the pointer is — a shared window must be there.
func needsFront(evs []platform.InputEvent) bool {
	return slices.ContainsFunc(evs, func(e platform.InputEvent) bool {
		switch e.Kind {
		case "down", "click", "scroll", "wheel", "text", "key", "keydown", "paste":
			return true
		case "vk":
			return !e.Up
		}
		return false
	})
}

// toMonitor maps move events from 0..1 of area (desktop px) to 0..1 of m.
func toMonitor(evs []platform.InputEvent, area image.Rectangle, m platform.Monitor) {
	if area.Empty() || area == monRect(m) {
		return
	}
	for i, e := range evs {
		if e.Kind != "move" {
			continue
		}
		px := float64(area.Min.X) + e.X*float64(max(area.Dx()-1, 0))
		py := float64(area.Min.Y) + e.Y*float64(max(area.Dy()-1, 0))
		evs[i].X = min(max((px-float64(m.X))/float64(max(m.Width-1, 1)), 0), 1)
		evs[i].Y = min(max((py-float64(m.Y))/float64(max(m.Height-1, 1)), 0), 1)
	}
}

// applyInput runs one batch of a session's events: control events go to its video stream, the rest is injected
// (control sessions with an open stream only), onto the shared window when there is one.
func (s *Server) applyInput(p *auth.Peer, tok string, raw []rawEvent) *apiError {
	var ctl, in []rawEvent
	for _, e := range raw {
		if isControl(e.T) {
			ctl = append(ctl, e)
		} else {
			in = append(in, e)
		}
	}
	if len(ctl) > maxEvents {
		return &apiError{http.StatusBadRequest, fmt.Sprintf("at most %d events per request", maxEvents)}
	}
	s.screenMu.Lock()
	ss, aerr := s.sessionFor(p, tok)
	var vc *videoCtl
	var monitor int
	var area image.Rectangle
	var window uint64
	var admin bool
	var hash string
	switch {
	case aerr != nil:
	case len(in) == 0:
		vc = ss.video
	case !ss.control:
		aerr = &apiError{http.StatusForbidden, "this screen session is view-only"}
	case !ss.streaming:
		aerr = &apiError{http.StatusConflict, "open the screen stream before sending input"}
	default:
		vc, monitor, area, window, admin, hash = ss.video, ss.monitor, ss.area, ss.window, ss.admin, ss.hash
		ss.input.Store(time.Now().UnixNano()) // the tile stream leaves its idle rate
	}
	s.screenMu.Unlock()
	if aerr != nil {
		return aerr
	}
	if err := applyControl(vc, ctl, time.Now()); err != nil {
		return &apiError{http.StatusBadRequest, err.Error()}
	}
	evs, err := parseEvents(in)
	if err != nil {
		return &apiError{http.StatusBadRequest, err.Error()}
	}
	if len(evs) == 0 {
		return nil
	}
	if s.opt.Demo || s.opt.DryRun {
		logf("dry-run: %d input events", len(evs))
		return nil
	}
	m, aerr := s.monitor(monitor)
	if aerr != nil {
		return aerr
	}
	toMonitor(evs, area, m)
	if vs, ok := s.videoScreen(); ok && window != 0 && needsFront(evs) && !vs.IsFrontWindow(window) {
		vs.FocusWindow(window)
	}
	done, err := s.inject(s.screenForSession(admin, hash), m, evs)
	s.notePressed(p, tok, admin, hash, evs[:done]) // also when a later event failed: what went down before it is down
	if err != nil {
		switch {
		case vc == nil:
		case errors.Is(err, platform.ErrInputBlocked):
			vc.blocked.Store(time.Now().UnixNano())
		case errors.Is(err, platform.ErrPointerHeld):
			vc.held.Store(time.Now().UnixNano())
		}
		return execError(err)
	}
	return nil
}

// notePressed remembers what evs left pressed, for the session's end to let go of.
func (s *Server) notePressed(p *auth.Peer, tok string, admin bool, hash string, evs []platform.InputEvent) {
	s.screenMu.Lock()
	var stray []platform.InputEvent
	if ss, aerr := s.sessionFor(p, tok); aerr == nil {
		ss.held, ss.buttons = heldAfter(ss.held, evs), buttonsAfter(ss.buttons, evs)
	} else { // the session ended meanwhile: nothing else would let go of what this batch pressed
		stray = releases(heldAfter(nil, evs), buttonsAfter(nil, evs))
	}
	s.screenMu.Unlock()
	if len(stray) > 0 {
		s.screenForSession(admin, hash).Input(platform.Monitor{}, stray)
	}
}

// inputPipe: POST /api/screen/input?session=…&pipe=1 — one {"events"} per line, applied as each arrives, until EOF,
// a malformed line or the session's end.
func (s *Server) inputPipe(w http.ResponseWriter, r *http.Request) {
	p, tok := peerOf(r), r.URL.Query().Get("session")
	if p == nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.screenMu.Lock()
	ss, aerr := s.sessionFor(p, tok)
	var gen int
	if aerr == nil {
		if ss.pipe != nil {
			ss.pipe()
		}
		ss.pipeGen++
		ss.pipe, gen = cancel, ss.pipeGen
	}
	s.screenMu.Unlock()
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	defer func() {
		s.screenMu.Lock()
		if ss.pipeGen == gen {
			ss.pipe = nil
		}
		s.screenMu.Unlock()
	}()
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Time{})
	if err := rc.EnableFullDuplex(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "pipe": true})
	rc.Flush()
	lines := make(chan []byte, 64)
	go func() {
		defer close(lines)
		br := bufio.NewReaderSize(r.Body, 64<<10)
		for {
			line, err := readLine(br, maxMsg)
			if len(bytes.TrimSpace(line)) > 0 {
				select {
				case lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	quiet := false
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-lines:
			if !ok {
				return
			}
			var in struct {
				Events []rawEvent `json:"events"`
			}
			if err := json.Unmarshal(line, &in); err != nil {
				logf("screen: input pipe: bad line")
				return
			}
			if aerr := s.applyInput(p, tok, in.Events); aerr != nil {
				if aerr == errNoSession {
					return
				}
				if !quiet { // a viewer that keeps sending what this session refuses isn't logged per line
					logf("screen: input pipe: %s", aerr.msg)
					quiet = true
				}
			}
		}
	}
}

// readLine reads one line of at most limit bytes (an over-long line is an error).
func readLine(br *bufio.Reader, limit int) ([]byte, error) {
	var out []byte
	for {
		b, err := br.ReadSlice('\n')
		if len(out)+len(b) > limit {
			return nil, errors.New("line too long")
		}
		out = append(out, b...)
		if err != bufio.ErrBufferFull {
			return out, err
		}
	}
}

// ---- windows -----------------------------------------------------------------------------------------------

type windowJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	App   string `json:"app"`
	Icon  string `json:"icon"`
	W     int    `json:"w"`
	H     int    `json:"h"`
	Min   bool   `json:"min"`
}

// screenWindows: GET /api/screen/windows?session=… — the windows one session may share instead of the screen.
func (s *Server) screenWindows(w http.ResponseWriter, r *http.Request) {
	if aerr := s.screenOn(); aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	s.screenMu.Lock()
	_, aerr := s.sessionOf(r)
	s.screenMu.Unlock()
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	vs, ok := s.videoScreen()
	if !ok {
		writeErr(w, http.StatusConflict, "sharing one window needs Orbithread on Windows or a Mac")
		return
	}
	list, err := vs.Windows()
	if err != nil {
		e := execError(err)
		writeErr(w, e.code, e.msg)
		return
	}
	out := make([]windowJSON, 0, min(len(list), maxWindows))
	for _, wi := range list[:min(len(list), maxWindows)] {
		j := windowJSON{ID: platform.WindowID(wi.ID), Title: wi.Title, App: wi.App, W: wi.Rect.Dx(), H: wi.Rect.Dy(), Min: wi.Minimized}
		if len(wi.Icon) > 0 {
			j.Icon = "data:image/png;base64," + base64.StdEncoding.EncodeToString(wi.Icon)
		}
		out = append(out, j)
	}
	out = uniqueIDs(out, func(j windowJSON) string { return j.ID })
	writeJSON(w, http.StatusOK, map[string]any{"windows": out})
}

// ---- the viewing PC: pipes ---------------------------------------------------------------------------------

// inputPipe is one open pipe to another PC's session.
type inputPipe struct {
	mu     sync.Mutex // one line at a time
	pw     *io.PipeWriter
	done   chan struct{} // closed when it ended
	cancel context.CancelFunc
}

// noteCaps remembers from a proxied screen info whether that PC's agent has the input pipe.
func (s *Server) noteCaps(devID string, body []byte) {
	var in struct {
		Pipe bool `json:"pipe"`
	}
	if json.Unmarshal(body, &in) != nil {
		return
	}
	ri := s.remote()
	ri.mu.Lock()
	ri.caps[devID] = in.Pipe
	ri.mu.Unlock()
}

func (s *Server) hasPipe(devID string) bool {
	ri := s.remote()
	ri.mu.Lock()
	defer ri.mu.Unlock()
	return ri.caps[devID]
}

func pipeKey(devID, tok string) string { return devID + "\x00" + tok }

// proxyInput forwards a dashboard input POST into the session's pipe and answers at once (plain proxy to an agent
// without the pipe).
func (s *Server) proxyInput(w http.ResponseWriter, r *http.Request, dev model.Device) {
	tok := r.URL.Query().Get("session")
	if tok == "" || !s.hasPipe(dev.ID) {
		s.proxyScreen(w, r, dev, "input")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
		} else {
			writeErr(w, http.StatusBadRequest, "invalid JSON")
		}
		return
	}
	if err := s.sendInput(dev, tok, body); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	ok(w)
}

// sendInput sends one {"events"} body to dev's session: this PC's own sessions directly, others through the pipe
// (or a plain POST when that PC has none).
func (s *Server) sendInput(dev model.Device, tok string, body []byte) error {
	var line bytes.Buffer
	if err := json.Compact(&line, body); err != nil {
		return errors.New("invalid JSON")
	}
	if dev.Source == "self" {
		var in struct {
			Events []rawEvent `json:"events"`
		}
		json.Unmarshal(line.Bytes(), &in)
		if aerr := s.applyInput(nil, tok, in.Events); aerr != nil {
			return errors.New(aerr.msg)
		}
		return nil
	}
	if !s.hasPipe(dev.ID) {
		return s.postInput(dev, tok, line.Bytes())
	}
	line.WriteByte('\n')
	p, err := s.openPipe(dev, tok)
	if err != nil {
		return err
	}
	return p.send(line.Bytes())
}

// postInput is a plain POST /api/screen/input to dev.
func (s *Server) postInput(dev model.Device, tok string, body []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), proxyRequest)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, agentURL(dev, "/api/screen/input", url.Values{"session": {tok}}), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return errors.New("Couldn't reach " + dev.Name)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		return errors.New(cmp.Or(e.Error, dev.Name+" refused the input"))
	}
	return nil
}

func agentURL(dev model.Device, path string, q url.Values) string {
	u := url.URL{Scheme: "http", Host: net.JoinHostPort(dev.Host, strconv.Itoa(cmp.Or(dev.Port, model.DefaultPort))),
		Path: path, RawQuery: q.Encode()}
	return u.String()
}

// openPipe returns the session's open pipe to dev, opening it first.
func (s *Server) openPipe(dev model.Device, tok string) (*inputPipe, error) {
	ri := s.remote()
	key := pipeKey(dev.ID, tok)
	ri.mu.Lock()
	p := ri.pipes[key]
	ri.mu.Unlock()
	if p != nil {
		select {
		case <-p.done:
		default:
			return p, nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	q := url.Values{"session": {tok}, "pipe": {"1"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, agentURL(dev, "/api/screen/input", q), pr)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header.Set("Content-Type", ndjsonType)
	timer := time.AfterFunc(proxyRequest, cancel) // until the response headers arrive
	resp, err := s.opt.Client.Do(req)
	if err != nil || !timer.Stop() {
		if err == nil {
			resp.Body.Close()
		}
		cancel()
		pw.Close()
		return nil, errors.New("Couldn't reach " + dev.Name)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		resp.Body.Close()
		cancel()
		pw.Close()
		return nil, errors.New(cmp.Or(e.Error, dev.Name+" refused the input"))
	}
	p = &inputPipe{pw: pw, done: make(chan struct{}), cancel: cancel}
	go func() { // the other PC ends the pipe with the session
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		p.close()
		ri.mu.Lock()
		if ri.pipes[key] == p {
			delete(ri.pipes, key)
		}
		ri.mu.Unlock()
	}()
	ri.mu.Lock()
	if old := ri.pipes[key]; old != nil {
		old.close()
	}
	ri.pipes[key] = p
	ri.mu.Unlock()
	return p, nil
}

func (p *inputPipe) close() {
	p.cancel()
	p.pw.CloseWithError(errors.New("input pipe closed"))
	p.mu.Lock()
	select {
	case <-p.done:
	default:
		close(p.done)
	}
	p.mu.Unlock()
}

// send writes one line; a write that can't get through in pipeWrite ends the pipe.
func (p *inputPipe) send(line []byte) error {
	p.mu.Lock()
	select {
	case <-p.done:
		p.mu.Unlock()
		return errors.New("lost the connection — reconnect")
	default:
	}
	t := time.AfterFunc(pipeWrite, func() { p.pw.CloseWithError(errors.New("input pipe stalled")) })
	_, err := p.pw.Write(line)
	t.Stop()
	p.mu.Unlock()
	if err != nil {
		p.close()
		return errors.New("lost the connection — reconnect")
	}
	return nil
}

// endRemoteSession closes what this PC holds for a session it viewed: its pipe and the keyboard grab.
func (s *Server) endRemoteSession(devID, tok string) {
	ri := s.remote()
	ri.mu.Lock()
	p := ri.pipes[pipeKey(devID, tok)]
	delete(ri.pipes, pipeKey(devID, tok))
	g := ri.grab
	if g != nil && g.dev.ID == devID && g.tok == tok {
		ri.grab = nil
	} else {
		g = nil
	}
	ri.mu.Unlock()
	if p != nil {
		p.close()
	}
	if g != nil {
		keyGrabSet(nil, false)
		g.stop()
	}
}

// ---- keyboard grab -----------------------------------------------------------------------------------------

// keyGrab sends the keys the hook catches to one session, in order.
type keyGrab struct {
	dev  model.Device
	tok  string
	keys chan platform.KeyStroke
	once sync.Once
}

func (g *keyGrab) stop() { g.once.Do(func() { close(g.keys) }) }

// appKeys: POST /api/app/keys {"grab":true,"keys":"all"|"win","device","session"} | {"grab":false} (local dashboard).
func (s *Server) appKeys(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Grab    bool   `json:"grab"`
		Keys    string `json:"keys"` // all (default) | win: just the Windows key and its shortcuts
		Device  string `json:"device"`
		Session string `json:"session"`
	}
	if !decode(w, r, &in) {
		return
	}
	ri := s.remote()
	if !in.Grab {
		ri.mu.Lock()
		g := ri.grab
		ri.grab = nil
		ri.mu.Unlock()
		keyGrabSet(nil, false)
		if g != nil {
			g.stop()
		}
		ok(w)
		return
	}
	if in.Keys != "" && in.Keys != "all" && in.Keys != "win" {
		writeErr(w, http.StatusBadRequest, `keys must be "all" or "win"`)
		return
	}
	dev, found := s.reg.Device(in.Device)
	if !found || in.Session == "" || !dev.Agent && dev.Source != "self" {
		writeErr(w, http.StatusBadRequest, "unknown device or session")
		return
	}
	g := &keyGrab{dev: dev, tok: in.Session, keys: make(chan platform.KeyStroke, 512)}
	ri.mu.Lock()
	old := ri.grab
	ri.grab = g
	ri.mu.Unlock()
	if old != nil {
		old.stop()
	}
	go s.runGrab(g)
	keyGrabSet(func(k platform.KeyStroke) {
		defer func() { recover() }() // the grab just stopped (channel closed)
		select {
		case g.keys <- k:
		default: // 512 keys behind: drop rather than block the hook
		}
	}, in.Keys == "win")
	ok(w)
}

// runGrab sends caught keys as vk events, batching whatever piled up meanwhile.
func (s *Server) runGrab(g *keyGrab) {
	for k := range g.keys {
		evs := []map[string]any{vkEvent(k)}
		for more := true; more && len(evs) < maxEvents; {
			select {
			case k2, ok := <-g.keys:
				if !ok {
					more = false
					break
				}
				evs = append(evs, vkEvent(k2))
			default:
				more = false
			}
		}
		body, _ := json.Marshal(map[string]any{"events": evs})
		if err := s.sendInput(g.dev, g.tok, body); err != nil {
			logf("screen: keys: %v", err)
		}
	}
}

func vkEvent(k platform.KeyStroke) map[string]any {
	return map[string]any{"t": "vk", "vk": k.VK, "sc": k.Scan, "ext": k.Ext, "up": k.Up}
}
