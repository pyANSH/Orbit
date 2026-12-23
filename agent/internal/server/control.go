// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
)

// Phone control through the Orbit app (PROTOCOL 52): no adb. The phone opens one long stream to this PC and its
// Accessibility service ("Control from your PC") carries out what comes down it: the shared mouse's pointer, clicks,
// wheel and keys (sharemouse_app.go), and Phone screen's touches and keys (mirror_app.go). The phone's answers come
// up as small POSTs, and its screen, when Phone screen asks for it, as one long upload.
//
//	GET  /api/control/stream               the phone, as itself: NDJSON lines down, flushed one by one
//	POST /api/control/reply                the phone, as itself: one small JSON answer
//	POST /api/control/screen?session=<id>  the phone, as itself: its framed screen capture (adb/framed.go)
//
// All three take exactly the gate of the phone's GET /api/inbox: an authenticated paired phone, never this PC's
// dashboard, never another PC. A session id lets only the phone it was made for in. Lines, keys, text, clipboards
// and frames are never logged or written anywhere.

const (
	ctrlPing      = 500 * time.Millisecond // while the mouse is on the phone or its screen is open
	ctrlPingIdle  = 2 * time.Second        // otherwise (the phone drops a stream with no line for 5 s)
	ctrlMoveGap   = 8 * time.Millisecond   // at most one pointer line this often (moves in between are merged)
	ctrlQueueMax  = 4096                   // lines waiting for the phone; more = it isn't taking them (the stream ends)
	ctrlWakeAgain = 3 * time.Second        // a "control" message is queued again at most this often
	ctrlScreenTTL = 60 * time.Second       // a screen session unused this long expires
	ctrlClipWait  = 2 * time.Second
	ctrlMaxText   = 4096  // characters of one "text" line
	ctrlMaxClip   = 16384 // characters of one "clip" line
	// ctrlStale: a stream whose phone answered no ping for this long (idle pings go every 2 s) may be dead on the
	// phone's side: the next visit wakes the phone again, which replaces it.
	ctrlStale = 5 * time.Second
)

// ctrlWrite: a write to the phone blocked this long: the stream is dead.
var ctrlWrite = 1500 * time.Millisecond

// ctrlIdleNs: a stream nobody used this long (ns) is closed; atomic so tests can shorten it.
var ctrlIdleNs atomic.Int64

func init() { ctrlIdleNs.Store(int64(5 * time.Minute)) }

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		// The gate of GET /api/inbox (server.go): dev(""), then the handler lets only a paired phone through.
		s.mux.Handle("GET /api/control/stream", s.dev("", s.controlStream))
		s.mux.Handle("POST /api/control/reply", s.dev("", s.controlReply))
		s.mux.Handle("POST /api/control/screen", s.dev("", s.controlScreen))
		s.cfg.Watch(s.controlConfig)
	})
}

// controlConfig ends the control stream of a phone that was unpaired or re-paired (its old token is void), like the
// events, screen and phone-link streams.
func (s *Server) controlConfig(old, new config.Config) {
	for _, od := range old.Devices {
		if nd, ok := new.Device(od.ID); !ok || nd.TokenHash != od.TokenHash {
			if c := s.ctrl().conn(od.ID); c != nil {
				s.ctrl().endPhone(od.ID)
				logf("control: %s's stream ended (unpaired)", od.Name)
			}
		}
	}
}

// ---- the hub: one stream per phone ---------------------------------------------------------------------------

type ctrlHub struct {
	mu      sync.Mutex
	conns   map[string]*ctrlConn            // phone id → its open stream
	opened  map[string]chan struct{}        // phone id → closed when a stream for it opens
	woke    map[string]time.Time            // phone id → when "control {open}" was last queued
	screens map[string]*ctrlScreen          // session id → a screen session waiting for (or holding) its upload
	errs    map[string]map[chan string]bool // phone id → who listens to its "error" / "busy" replies
	pcSig   string                          // the last "phonecontrol" state published (phonecontrol.go)
}

func (s *Server) ctrl() *ctrlHub {
	h := &s.ext().ctrl
	h.mu.Lock()
	if h.conns == nil {
		h.conns, h.opened, h.woke = map[string]*ctrlConn{}, map[string]chan struct{}{}, map[string]time.Time{}
		h.screens, h.errs = map[string]*ctrlScreen{}, map[string]map[chan string]bool{}
	}
	h.mu.Unlock()
	return h
}

// conn is the phone's open stream, or nil.
func (h *ctrlHub) conn(id string) *ctrlConn {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.conns[id]; c != nil && !c.ended() {
		return c
	}
	return nil
}

// put makes c the phone's stream; the one it replaces ends.
func (h *ctrlHub) put(c *ctrlConn) {
	h.mu.Lock()
	old := h.conns[c.id]
	h.conns[c.id] = c
	if ch := h.opened[c.id]; ch != nil {
		close(ch)
		delete(h.opened, c.id)
	}
	h.mu.Unlock()
	if old != nil {
		old.end()
	}
}

// drop forgets c if it is still the phone's stream.
func (h *ctrlHub) drop(c *ctrlConn) {
	h.mu.Lock()
	if h.conns[c.id] == c {
		delete(h.conns, c.id)
	}
	h.mu.Unlock()
}

// endPhone ends the phone's stream (the way to control it changed, or it was unpaired).
func (h *ctrlHub) endPhone(id string) {
	h.mu.Lock()
	c := h.conns[id]
	delete(h.conns, id)
	h.mu.Unlock()
	if c != nil {
		c.end()
	}
}

// waitOpen is closed when a stream for the phone opens (at once when one is open).
func (h *ctrlHub) waitOpen(id string) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.conns[id]; c != nil && !c.ended() {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	ch := h.opened[id]
	if ch == nil {
		ch = make(chan struct{})
		h.opened[id] = ch
	}
	return ch
}

// listen gets the phone's "error" and "busy" sentences until stop.
func (h *ctrlHub) listen(id string) (<-chan string, func()) {
	ch := make(chan string, 8)
	h.mu.Lock()
	if h.errs[id] == nil {
		h.errs[id] = map[chan string]bool{}
	}
	h.errs[id][ch] = true
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.errs[id], ch)
		if len(h.errs[id]) == 0 {
			delete(h.errs, id)
		}
		h.mu.Unlock()
	}
}

func (h *ctrlHub) tell(id, why string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.errs[id] {
		select {
		case ch <- why:
		default:
		}
	}
}

// forgetPhone drops what this PC remembers about the phone's control: its stream ends and the next wake goes out at
// once (the way to control it changed).
func (h *ctrlHub) forgetPhone(id string) {
	h.endPhone(id)
	h.mu.Lock()
	delete(h.woke, id)
	h.mu.Unlock()
}

// wake queues "control" for the phone in its inbox here (never forwarded to another PC). force: even when one was
// queued less than ctrlWakeAgain ago (a screen request carries its own session).
func (s *Server) ctrlWake(id string, body model.ControlBody, force bool) {
	h := s.ctrl()
	now := s.now()
	h.mu.Lock()
	if !force && now.Sub(h.woke[id]) < ctrlWakeAgain {
		h.mu.Unlock()
		return
	}
	h.woke[id] = now
	h.mu.Unlock()
	b, _ := json.Marshal(body)
	cfg := s.cfg.Get()
	s.inbox.pushFor(id, model.Msg{ID: config.RandomHex(8), Type: model.MsgControl, From: cfg.ID, FromName: cfg.Name, To: id,
		Time: now.UTC(), Body: b, Origin: model.OriginLocal}, now, ctrlScreenTTL)
}

// ---- screen sessions ------------------------------------------------------------------------------------------

// ctrlScreen is one Phone screen viewer waiting for the phone's upload: single use, bound to one phone, expires
// after ctrlScreenTTL unused.
type ctrlScreen struct {
	id    string
	phone string
	exp   time.Time
	ctx   context.Context // the viewer's: the upload ends with it
	ch    chan *mirrorRec // the upload, handed over once
	used  bool
}

func (h *ctrlHub) newScreen(ctx context.Context, phone string, now time.Time) *ctrlScreen {
	sc := &ctrlScreen{id: config.RandomHex(16), phone: phone, exp: now.Add(ctrlScreenTTL), ctx: ctx, ch: make(chan *mirrorRec, 1)}
	h.mu.Lock()
	for id, o := range h.screens { // expired ones go
		if !o.used && now.After(o.exp) {
			delete(h.screens, id)
		}
	}
	h.screens[sc.id] = sc
	h.mu.Unlock()
	return sc
}

// takeScreen hands the session to its phone's upload, once; nil for an unknown, used or expired session, or one made
// for another phone (which stays valid for its own).
func (h *ctrlHub) takeScreen(id, phone string, now time.Time) *ctrlScreen {
	h.mu.Lock()
	defer h.mu.Unlock()
	sc := h.screens[id]
	switch {
	case sc == nil || sc.phone != phone:
		return nil
	case sc.used || now.After(sc.exp) || sc.ctx.Err() != nil:
		delete(h.screens, id)
		return nil
	}
	sc.used = true
	return sc
}

func (h *ctrlHub) dropScreen(id string) {
	h.mu.Lock()
	delete(h.screens, id)
	h.mu.Unlock()
}

// ---- one stream ---------------------------------------------------------------------------------------------

type ctrlLine struct {
	b   []byte
	p   bool  // a pointer line: merged with the next one when its buttons are the same
	btn uint8 // its buttons
}

type ctrlConn struct {
	id   string
	kick chan struct{}
	done chan struct{}
	once sync.Once

	mu    sync.Mutex
	q     []ctrlLine
	lastP time.Time // the last pointer line written

	lastPong atomic.Int64 // UnixNano
	lastUse  atomic.Int64 // UnixNano: when it was last wanted
	mouse    atomic.Int32 // the shared mouse is on the phone (0 or 1)
	screens  atomic.Int32 // Phone screen viewers using it
	pingN    atomic.Int64
	size     atomic.Int32             // the pointer size this stream was told (0: the phone's own)
	busy     atomic.Pointer[ctrlBusy] // the phone said it can't be controlled now
	clips    chan ctrlReply
}

func newCtrlConn(id string, now time.Time) *ctrlConn {
	c := &ctrlConn{id: id, kick: make(chan struct{}, 1), done: make(chan struct{}), clips: make(chan ctrlReply, 4)}
	c.lastPong.Store(now.UnixNano())
	c.lastUse.Store(time.Now().UnixNano())
	return c
}

func (c *ctrlConn) end() { c.once.Do(func() { close(c.done) }) }

func (c *ctrlConn) ended() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *ctrlConn) wanted() bool { return c.mouse.Load() > 0 || c.screens.Load() > 0 }

// ctrlBusy is the phone's "busy" answer. It is a moment, never a state: it holds for at most ctrlBusyFor, and the
// phone's next good answer (a pong to a ping sent after it) clears it at once. The phone's report says the rest.
type ctrlBusy struct {
	why  string
	at   time.Time
	ping int64 // the last ping sent when the busy came: a pong to a later one clears it
}

const ctrlBusyFor = 5 * time.Second

func (c *ctrlConn) busyWhy() string {
	if p := c.busy.Load(); p != nil && time.Since(p.at) < ctrlBusyFor {
		return p.why
	}
	return ""
}

// ping asks the phone for an answer now.
func (c *ctrlConn) ping() { c.sendJSON(map[string]any{"t": "ping", "n": c.pingN.Add(1)}) }

// fresh: the phone answered a ping within ctrlStale (a stream just opened counts as answered).
func (c *ctrlConn) fresh(now time.Time) bool {
	return now.Sub(time.Unix(0, c.lastPong.Load())) < ctrlStale
}

func (c *ctrlConn) poke() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// send queues one line; a phone that takes none of ctrlQueueMax lines is gone.
func (c *ctrlConn) send(b []byte) {
	c.mu.Lock()
	over := len(c.q) >= ctrlQueueMax
	if !over {
		c.q = append(c.q, ctrlLine{b: b})
	}
	c.mu.Unlock()
	if over {
		c.end()
		return
	}
	c.poke()
}

// sendJSON queues v as one line.
func (c *ctrlConn) sendJSON(v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return
	}
	c.send(bytes.TrimRight(buf.Bytes(), "\n"))
}

// pointerSize tells the phone how big to draw the pointer (0: its own size), once per change.
func (c *ctrlConn) pointerSize(n int) {
	if c.size.Swap(int32(n)) != int32(n) {
		c.sendJSON(map[string]any{"t": "ps", "n": n})
	}
}

// pointer queues "the mouse is at x, y with buttons b": a waiting pointer line with the same buttons is replaced
// (never a queue of moves); a change of buttons keeps its place in order, so no click is lost.
func (c *ctrlConn) pointer(x, y float64, b uint8) {
	line := []byte(`{"t":"p","x":` + unit(x) + `,"y":` + unit(y) + `,"b":` + strconv.Itoa(int(b&7)) + `}`)
	c.mu.Lock()
	over := false
	if n := len(c.q); n > 0 && c.q[n-1].p && c.q[n-1].btn == b&7 {
		c.q[n-1].b = line
	} else if over = n >= ctrlQueueMax; !over {
		c.q = append(c.q, ctrlLine{b: line, p: true, btn: b & 7})
	}
	c.mu.Unlock()
	if over {
		c.end()
		return
	}
	c.poke()
}

// take returns what waits, or (when only pointer lines wait and one went out less than ctrlMoveGap ago) nothing
// and how long to wait for more moves to merge.
func (c *ctrlConn) take(now time.Time) ([]ctrlLine, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.q) == 0 {
		return nil, 0
	}
	onlyP := true
	for _, l := range c.q {
		onlyP = onlyP && l.p
	}
	if onlyP {
		if wait := ctrlMoveGap - now.Sub(c.lastP); wait > 0 {
			return nil, wait
		}
	}
	out := c.q
	c.q = nil
	for _, l := range out {
		if l.p {
			c.lastP = now
			break
		}
	}
	return out, 0
}

// use notes that the stream was wanted now (the mouse arrived or left, a viewer opened); wall time, for the idle
// close.
func (c *ctrlConn) use(time.Time) { c.lastUse.Store(time.Now().UnixNano()) }

// ---- GET /api/control/stream -----------------------------------------------------------------------------------

// onlyPhone is the second half of GET /api/inbox's gate: a paired phone itself, never this PC's dashboard or
// another PC; and, like screen control of this PC, never over Bluetooth.
func onlyPhone(w http.ResponseWriter, r *http.Request) (*auth.Peer, bool) {
	p := peerOf(r)
	if p.Local || auth.IsPC(p.Kind) {
		writeErr(w, http.StatusForbidden, "only a paired phone controls itself through this")
		return nil, false
	}
	if viaOf(r) == viaBT {
		writeErr(w, http.StatusForbidden, "control of the phone needs Tailscale or the home network, not Bluetooth")
		return nil, false
	}
	return p, true
}

func (s *Server) controlStream(w http.ResponseWriter, r *http.Request) {
	p, allowed := onlyPhone(w, r)
	if !allowed {
		return
	}
	h := s.ctrl()
	c := newCtrlConn(p.DeviceID, s.now())
	h.put(c)
	defer func() {
		c.end()
		h.drop(c)
		s.sharePublish()
	}()
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	hd := w.Header()
	hd.Set("Content-Type", "application/x-ndjson")
	hd.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	write := func(lines []ctrlLine) bool {
		var buf bytes.Buffer
		for _, l := range lines {
			buf.Write(l.b)
			buf.WriteByte('\n')
		}
		rc.SetWriteDeadline(time.Now().Add(ctrlWrite))
		if _, err := w.Write(buf.Bytes()); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !write([]ctrlLine{{b: []byte(`{"t":"hello","v":1}`)}}) {
		return
	}
	logf("control: %s connected", s.devName(p.DeviceID))
	defer logf("control: %s disconnected", s.devName(p.DeviceID))
	go s.sharePublish()
	ping := time.NewTicker(ctrlPing)
	defer ping.Stop()
	var lastPing time.Time
	merge := time.NewTimer(time.Hour)
	defer merge.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-c.done:
			return
		case <-c.kick:
		case <-merge.C:
		case <-ping.C:
			now := s.now()
			wanted := c.wanted()
			if wanted {
				c.use(now)
			} else if time.Since(time.Unix(0, c.lastUse.Load())) > time.Duration(ctrlIdleNs.Load()) {
				return // nobody used it for 5 minutes
			}
			// Active: every 500 ms (the 1.5 s answer rule). Idle: every 2 s, so the phone (which drops a stream with
			// no line for 5 s) keeps it until the 5 minutes are up.
			if wanted || time.Since(lastPing) >= ctrlPingIdle {
				lastPing = time.Now()
				c.ping()
			}
		}
		for {
			lines, wait := c.take(time.Now())
			if wait > 0 {
				merge.Reset(wait)
				break
			}
			if len(lines) == 0 {
				break
			}
			if !write(lines) {
				return
			}
		}
	}
}

// devName is a device's name for the log, else its id.
func (s *Server) devName(id string) string {
	if d, ok := s.reg.Device(id); ok && d.Name != "" {
		return d.Name
	}
	return id
}

// ---- POST /api/control/reply --------------------------------------------------------------------------------

type ctrlReply struct {
	T    string `json:"t"`
	N    int64  `json:"n,omitempty"`
	S    string `json:"s,omitempty"`
	None bool   `json:"none,omitempty"`
	Why  string `json:"why,omitempty"`
}

func (s *Server) controlReply(w http.ResponseWriter, r *http.Request) {
	p, allowed := onlyPhone(w, r)
	if !allowed {
		return
	}
	var in ctrlReply
	if !decode(w, r, &in) {
		return
	}
	h := s.ctrl()
	c := h.conn(p.DeviceID)
	why := cleanTitle(in.Why)
	if len(why) > 300 {
		why = why[:300]
	}
	if c == nil {
		// a refusal before any stream opened (Stop a moment ago, Control from your PC not running): the log says
		// why the phone didn't come, and a Phone screen viewer waiting for it hears it
		if (in.T == "busy" || in.T == "error") && why != "" {
			logf("control: %s says no: %s", s.devName(p.DeviceID), why)
			h.tell(p.DeviceID, why)
		}
		writeErr(w, http.StatusConflict, "no control stream is open")
		return
	}
	switch in.T {
	case "pong":
		if in.N > 0 && in.N <= c.pingN.Load() {
			c.lastPong.Store(s.now().UnixNano())
			// a good answer to a ping sent after a busy: the phone can be controlled again
			if b := c.busy.Load(); b != nil && in.N > b.ping && c.busy.CompareAndSwap(b, nil) {
				logf("control: %s answers again", s.devName(p.DeviceID))
				go s.sharePublish()
			}
		}
	case "clip":
		if len([]rune(in.S)) > ctrlMaxClip {
			in.S = string([]rune(in.S)[:ctrlMaxClip])
		}
		select {
		case c.clips <- in:
		default:
		}
	case "error":
		if why == "" {
			why = "The phone couldn't do that."
		}
		logf("control: %s: %s", s.devName(p.DeviceID), why) // the phone's sentence, never a key or text
		h.tell(p.DeviceID, why)
	case "busy":
		if why == "" {
			why = "The phone can't be controlled right now."
		}
		c.busy.Store(&ctrlBusy{why: why, at: time.Now(), ping: c.pingN.Load()})
		logf("control: %s is busy: %s", s.devName(p.DeviceID), why) // the phone's sentence: why it said no
		h.tell(p.DeviceID, why)
		go s.sharePublish()
	}
	ok(w)
}

// clipGet asks the phone for its clipboard ("" and false: none, or no answer in time).
func (c *ctrlConn) clipGet() (string, bool) {
	for len(c.clips) > 0 { // a late answer to an earlier question
		<-c.clips
	}
	c.sendJSON(map[string]string{"t": "clipget"})
	select {
	case a := <-c.clips:
		return a.S, !a.None && a.S != ""
	case <-c.done:
	case <-time.After(ctrlClipWait):
	}
	return "", false
}

// ---- POST /api/control/screen?session= ---------------------------------------------------------------------------

// controlScreen takes the phone's screen capture for the Phone screen viewer that made the session and hands it to
// that viewer's record pipeline (mirror_app.go) until either side ends.
func (s *Server) controlScreen(w http.ResponseWriter, r *http.Request) {
	p, allowed := onlyPhone(w, r)
	if !allowed {
		return
	}
	sc := s.ctrl().takeScreen(r.URL.Query().Get("session"), p.DeviceID, s.now())
	if sc == nil {
		writeErr(w, http.StatusNotFound, "no such screen session")
		return
	}
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Time{})
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(sc.ctx, cancel) // the viewer left
	defer stop()
	unblock := context.AfterFunc(ctx, func() { rc.SetReadDeadline(time.Now()) }) // a read waiting on the phone returns
	defer unblock()
	rec := &mirrorRec{cancel: cancel, pieces: make(chan mirrorPiece, 16), stderr: &capBuf{}}
	select {
	case sc.ch <- rec:
	default:
		writeErr(w, http.StatusConflict, "that screen session is taken")
		return
	}
	readRecorder(ctx, r.Body, true, rec.pieces)
	if r.Context().Err() == nil {
		ok(w)
	}
}
