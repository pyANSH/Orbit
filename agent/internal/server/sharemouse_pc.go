// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// Another PC as the device (PROTOCOL 51.5): one long full-duplex POST /api/sharemouse/in, a JSON object per line
// each way, over the same PC-to-PC client and transport as the screen's input pipe (home network TLS first,
// Tailscale otherwise). The sharing PC sends absolute positions in the other PC's desktop pixels, buttons, wheel,
// keys (virtual key + scan code), a clipboard and pings; the other PC answers pings, says its desktop size at the
// start and when it changes, gives its clipboard when asked, and says "cant" when it can't take input. Each
// message is written as it comes (no batching).

const (
	sharePing      = 250 * time.Millisecond // pings while the mouse is there
	sharePingIdle  = 10 * time.Second       // pings while the link waits for a visit
	shareWrite     = 2 * time.Second        // a write blocked this long: the link is gone
	shareRetryMin  = 5 * time.Second
	shareRetryMax  = time.Minute
	shareProbeGap  = time.Minute
	shareSizeEvery = 2 * time.Second
	shareMaxLine   = 256 << 10
)

// shareInSilence: the receiving side lets go when nothing was heard for this long while the mouse is here (the
// sharing PC pings every 250 ms). A variable for tests.
var shareInSilence = 3 * time.Second

// shareLine is one message, either way.
type shareLine struct {
	T       string  `json:"t"`
	V       int     `json:"v,omitempty"`
	X       int     `json:"x,omitempty"`
	Y       int     `json:"y,omitempty"`
	B       int     `json:"b,omitempty"`
	DX      float64 `json:"dx,omitempty"`
	DY      float64 `json:"dy,omitempty"`
	VK      int     `json:"vk,omitempty"`
	SC      int     `json:"sc,omitempty"`
	Ext     bool    `json:"ext,omitempty"`
	Up      bool    `json:"up,omitempty"`
	N       int     `json:"n,omitempty"`
	W       int     `json:"w,omitempty"`
	H       int     `json:"h,omitempty"`
	OK      bool    `json:"ok,omitempty"`
	Consent string  `json:"consent,omitempty"`
	Why     string  `json:"why,omitempty"`
	Text    *string `json:"text,omitempty"`
}

func encodeLine(l shareLine) []byte {
	b, _ := json.Marshal(l)
	return append(b, '\n')
}

// ---- the sharing PC: one link per placed PC -----------------------------------------------------------------

type pcLink struct {
	s   *Server
	dev model.Device

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	st      string      // "" connecting | ready | ask | refused | update | offline
	out     chan []byte // lines to write (nil while not connected)
	clipFor map[int]func(text string, ok bool)
	clipN   int
	pingN   int

	tile     atomic.Pointer[sharemouse.Size]
	entered  atomic.Bool
	broken   atomic.Bool
	refusal  atomic.Pointer[string] // why the device said no to this visit
	lastPong atomic.Int64
}

func newPCLink(parent context.Context, s *Server, dev model.Device) *pcLink {
	ctx, cancel := context.WithCancel(parent)
	l := &pcLink{s: s, dev: dev, ctx: ctx, cancel: cancel, clipFor: map[int]func(string, bool){}}
	go l.run()
	return l
}

func (l *pcLink) state() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.st
}

func (l *pcLink) setState(v string) {
	l.mu.Lock()
	changed := l.st != v
	l.st = v
	l.mu.Unlock()
	if changed && v != "" && l.ctx.Err() == nil {
		l.s.shareSetLinkState(l, l.dev.ID, v)
	}
}

func (l *pcLink) setTile(t sharemouse.Size) { l.tile.Store(&t) }

func (l *pcLink) close() { l.cancel() }

// run keeps the link connected while it is wanted, retrying with a growing pause.
func (l *pcLink) run() {
	wait := shareRetryMin
	for l.ctx.Err() == nil {
		up := l.connect(l.ctx)
		if l.ctx.Err() != nil {
			return
		}
		if up {
			wait = shareRetryMin
		}
		select {
		case <-l.ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, shareRetryMax)
	}
}

// dialShare opens POST /api/sharemouse/in to dev: the response (status 200: the session runs) and the writer of
// the request body. state is what a refusal means for the dashboard ("" when it was accepted).
func dialShare(ctx context.Context, s *Server, dev model.Device) (*http.Response, *io.PipeWriter, string) {
	pr, pw := io.Pipe()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, agentURL(dev, "/api/sharemouse/in", nil), pr)
	if err != nil {
		pw.Close()
		return nil, nil, "offline"
	}
	req.Header.Set("Content-Type", ndjsonType)
	rctx, cancel := context.WithCancel(ctx)
	req = req.WithContext(rctx)
	timer := time.AfterFunc(proxyRequest, cancel) // until the response headers arrive
	resp, err := s.opt.Client.Do(req)
	stopped := timer.Stop()
	if err != nil || !stopped || resp.StatusCode != http.StatusOK {
		cancel()
	} else {
		context.AfterFunc(ctx, cancel)
	}
	if err != nil || !stopped {
		if err == nil {
			resp.Body.Close()
		}
		pw.Close()
		return nil, nil, "offline"
	}
	if resp.StatusCode == http.StatusOK {
		return resp, pw, ""
	}
	defer resp.Body.Close()
	pw.Close()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return nil, nil, "update" // an Orbit from before PROTOCOL 51
	case http.StatusForbidden, http.StatusUnauthorized:
		return nil, nil, "refused"
	}
	return nil, nil, "offline"
}

// connect runs one connection until it ends; true = it got as far as the hello.
func (l *pcLink) connect(ctx context.Context) bool {
	resp, pw, refused := dialShare(ctx, l.s, l.dev)
	if resp == nil {
		l.setState(refused)
		return false
	}
	defer resp.Body.Close()
	defer pw.Close()
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	hello, ok := readShareLine(br)
	if !ok || hello.T != "hello" {
		l.setState("update")
		return false
	}
	if hello.W >= 16 && hello.H >= 16 {
		l.s.shareSetSize(l.dev.ID, sharemouse.Size{W: hello.W, H: hello.H})
	}
	out := make(chan []byte, 512)
	l.mu.Lock()
	l.out = out
	l.mu.Unlock()
	l.broken.Store(false)
	l.lastPong.Store(l.s.now().UnixNano())
	if hello.Consent == "ok" {
		l.setState("ready")
	} else {
		l.setState("ask")
	}
	logf("sharemouse: linked to %s", l.dev.Name)
	wctx, wcancel := context.WithCancel(ctx)
	defer wcancel()
	go l.writer(wctx, pw, out)
	go l.pinger(wctx)
	for {
		m, ok := readShareLine(br)
		if !ok {
			break
		}
		l.handle(m)
	}
	l.broken.Store(true)
	l.mu.Lock()
	l.out = nil
	for n, f := range l.clipFor {
		delete(l.clipFor, n)
		go f("", false)
	}
	l.mu.Unlock()
	if ctx.Err() == nil {
		logf("sharemouse: the link to %s ended", l.dev.Name)
		l.setState("offline")
	}
	return true
}

func readShareLine(br *bufio.Reader) (shareLine, bool) {
	for {
		b, err := readLine(br, shareMaxLine)
		if len(bytes.TrimSpace(b)) > 0 {
			var m shareLine
			if json.Unmarshal(b, &m) != nil {
				return shareLine{}, false
			}
			return m, true
		}
		if err != nil {
			return shareLine{}, false
		}
	}
}

func (l *pcLink) handle(m shareLine) {
	switch m.T {
	case "pong":
		l.lastPong.Store(l.s.now().UnixNano())
	case "size":
		if m.W >= 16 && m.H >= 16 && m.W <= 65536 && m.H <= 65536 {
			l.s.shareSetSize(l.dev.ID, sharemouse.Size{W: m.W, H: m.H})
		}
	case "consent":
		if m.OK {
			l.setState("ready")
		} else {
			l.setState("refused")
		}
	case "no", "cant":
		why := cmp.Or(m.Why, "no")
		l.refusal.Store(&why)
		if m.Why == "refused" {
			l.setState("refused")
		}
		if m.Why == "ask" {
			l.setState("ask")
		}
	case "clip":
		l.mu.Lock()
		f := l.clipFor[m.N]
		delete(l.clipFor, m.N)
		l.mu.Unlock()
		if f != nil {
			if m.Text != nil {
				go f(*m.Text, true)
			} else {
				go f("", false)
			}
		}
	}
}

// writer writes the lines in order; one that can't get through in shareWrite breaks the link.
func (l *pcLink) writer(ctx context.Context, pw *io.PipeWriter, out chan []byte) {
	for {
		select {
		case <-ctx.Done():
			return
		case b := <-out:
			t := time.AfterFunc(shareWrite, func() { pw.CloseWithError(errors.New("stalled")) })
			_, err := pw.Write(b)
			t.Stop()
			if err != nil {
				l.broken.Store(true)
				return
			}
		}
	}
}

func (l *pcLink) pinger(ctx context.Context) {
	for {
		d := sharePingIdle
		if l.entered.Load() {
			d = sharePing
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
		l.mu.Lock()
		l.pingN++
		n := l.pingN
		l.mu.Unlock()
		l.send(shareLine{T: "ping", N: n})
	}
}

// send queues one line; a full queue breaks the link (the watchdog brings the mouse back).
func (l *pcLink) send(m shareLine) {
	l.mu.Lock()
	out := l.out
	l.mu.Unlock()
	if out == nil {
		return
	}
	select {
	case out <- encodeLine(m):
	default:
		l.broken.Store(true)
	}
}

// knock: the mouse was pushed towards a PC that asks its person first; ask now (the mouse stays here).
func (l *pcLink) knock() { l.send(shareLine{T: "knock"}) }

func (l *pcLink) Enter(pos sharemouse.FPoint) bool {
	l.mu.Lock()
	ready := l.st == "ready" && l.out != nil
	l.mu.Unlock()
	if !ready || l.broken.Load() {
		return false
	}
	l.refusal.Store(nil)
	l.lastPong.Store(l.s.now().UnixNano())
	l.entered.Store(true)
	l.send(shareLine{T: "enter"})
	go func() {
		if text, ok := l.s.shareClipOut(); ok {
			l.send(shareLine{T: "clip", Text: &text})
		}
	}()
	return true
}

func (l *pcLink) Move(pos sharemouse.FPoint, buttons uint8) {
	l.send(shareLine{T: "pos", X: int(math.Round(pos.X)), Y: int(math.Round(pos.Y)), B: int(buttons)})
}

func (l *pcLink) Wheel(dx, dy float64) { l.send(shareLine{T: "wheel", DX: dx, DY: dy}) }

func (l *pcLink) Key(k sharemouse.Key, up bool) {
	l.send(shareLine{T: "key", VK: int(k.VK), SC: int(k.Scan), Ext: k.Ext, Up: up})
}

func (l *pcLink) Leave(held []sharemouse.Key, buttons uint8) {
	for i := len(held) - 1; i >= 0; i-- {
		l.Key(held[i], true)
	}
	l.send(shareLine{T: "leave"})
	l.entered.Store(false)
	if !l.s.cfg.Get().ShareMouse.Clipboard {
		return
	}
	l.mu.Lock()
	l.clipN++
	n := l.clipN
	l.clipFor[n] = func(text string, ok bool) {
		if ok {
			l.s.shareClipIn(text, l.dev.ID, l.dev.Name)
		}
	}
	l.mu.Unlock()
	l.send(shareLine{T: "clipget", N: n})
}

func (l *pcLink) Alive(now time.Time) (bool, string) {
	switch {
	case l.broken.Load():
		return false, sharemouse.ByLink
	case l.refusal.Load() != nil:
		return false, sharemouse.ByDevice
	case l.entered.Load() && now.Sub(time.Unix(0, l.lastPong.Load())) > sharemouse.DeadDevice:
		return false, sharemouse.ByTimeout
	}
	return true, ""
}

// ---- probes of PCs that aren't placed -----------------------------------------------------------------------

var shareProbes struct {
	sync.Mutex
	at map[string]time.Time
}

// probePC connects to dev once (at most every shareProbeGap), reads the hello and hangs up: the state for the
// dashboard (ready, ask, refused, update, offline) and its desktop size.
func probePC(ctx context.Context, s *Server, dev model.Device) {
	shareProbes.Lock()
	if shareProbes.at == nil {
		shareProbes.at = map[string]time.Time{}
	}
	key := fmt.Sprintf("%p\x00%s", s, dev.ID)
	if t, ok := shareProbes.at[key]; ok && s.now().Sub(t) < shareProbeGap {
		shareProbes.Unlock()
		return
	}
	shareProbes.at[key] = s.now()
	shareProbes.Unlock()
	go func() {
		pctx, cancel := context.WithTimeout(ctx, 2*proxyRequest)
		defer cancel()
		resp, pw, refused := dialShare(pctx, s, dev)
		if resp == nil {
			s.shareSetState(dev.ID, refused)
			return
		}
		defer resp.Body.Close()
		defer pw.Close()
		hello, ok := readShareLine(bufio.NewReader(resp.Body))
		switch {
		case !ok || hello.T != "hello":
			s.shareSetState(dev.ID, "update")
		case hello.Consent == "ok":
			s.shareSetState(dev.ID, "ready")
		default:
			s.shareSetState(dev.ID, "ask")
		}
		if ok && hello.W >= 16 && hello.H >= 16 {
			s.shareSetSize(dev.ID, sharemouse.Size{W: hello.W, H: hello.H})
		}
	}()
}

// ---- the receiving PC: POST /api/sharemouse/in --------------------------------------------------------------

// shareInSession is one PC's link into this one.
type shareInSession struct {
	s      *Server
	p      *auth.Peer
	cancel context.CancelFunc

	wmu sync.Mutex // one line at a time
	w   io.Writer
	rc  *http.ResponseController

	granted  atomic.Bool // screen control allowed for this session (allow, or the person said yes)
	asking   atomic.Bool
	entered  atomic.Bool
	cantSent atomic.Bool

	mu        sync.Mutex // the input state below
	buttons   uint8
	held      []platform.Key
	scans     map[uint16]uint16
	wheelX    float64
	wheelY    float64
	lastHeard time.Time
}

func (in *shareInSession) write(m shareLine) {
	in.wmu.Lock()
	defer in.wmu.Unlock()
	in.rc.SetWriteDeadline(time.Now().Add(shareWrite))
	in.w.Write(encodeLine(m))
	in.rc.Flush()
	in.rc.SetWriteDeadline(time.Time{})
}

// desktop is this PC's virtual desktop: its bounding box and its monitors.
func (s *Server) desktop() (image0 sharemouse.Point, size sharemouse.Size, mons []platform.Monitor) {
	mons, err := s.opt.Screen.Monitors()
	if err != nil || len(mons) == 0 {
		return sharemouse.Point{}, sharemouse.Size{}, nil
	}
	x0, y0, x1, y1 := math.MaxInt, math.MaxInt, math.MinInt, math.MinInt
	for _, m := range mons {
		x0, y0 = min(x0, m.X), min(y0, m.Y)
		x1, y1 = max(x1, m.X+m.Width), max(y1, m.Y+m.Height)
	}
	return sharemouse.Point{X: x0, Y: y0}, sharemouse.Size{W: x1 - x0, H: y1 - y0}, mons
}

// monitorAt is the monitor holding desktop point (x, y), else the nearest one, and the point as 0..1 of it.
func monitorAt(mons []platform.Monitor, x, y int) (platform.Monitor, float64, float64) {
	best, bestD := mons[0], math.MaxFloat64
	for _, m := range mons {
		cx := min(max(x, m.X), m.X+m.Width-1)
		cy := min(max(y, m.Y), m.Y+m.Height-1)
		d := math.Hypot(float64(cx-x), float64(cy-y))
		if d < bestD {
			best, bestD = m, d
		}
	}
	cx := min(max(x, best.X), best.X+best.Width-1)
	cy := min(max(y, best.Y), best.Y+best.Height-1)
	return best, (float64(cx-best.X) + 0.5) / float64(best.Width), (float64(cy-best.Y) + 0.5) / float64(best.Height)
}

var shareButtons = []struct {
	bit  uint8
	name string
}{{1, "left"}, {2, "right"}, {4, "middle"}}

// shareIn: POST /api/sharemouse/in — another of the owner's PCs brings its mouse and keyboard here.
func (s *Server) shareIn(w http.ResponseWriter, r *http.Request) {
	p := peerOf(r)
	cfg := s.cfg.Get()
	d, paired := cfg.Device(cmp.Or(p, &auth.Peer{}).DeviceID)
	switch {
	case p == nil || p.Local || !paired:
		writeErr(w, http.StatusForbidden, "only another of your PCs can bring its mouse here")
		return
	case !auth.IsPC(d.Kind):
		writeErr(w, http.StatusForbidden, "only another of your PCs can bring its mouse here")
		return
	case !cfg.ShareMouse.Accept:
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "this PC doesn't take other PCs' mouse and keyboard", "code": "refused"})
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Time{})
	if err := rc.EnableFullDuplex(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	in := &shareInSession{s: s, p: p, cancel: cancel, w: w, rc: rc, scans: map[uint16]uint16{}, lastHeard: s.now()}
	in.granted.Store(p.Can(auth.PermScreenControl) == auth.Allow)
	st := s.smState()
	st.mu.Lock()
	old := st.ins[p.DeviceID]
	st.ins[p.DeviceID] = in
	st.mu.Unlock()
	if old != nil {
		old.cancel()
	}
	defer s.shareInEnd(in)
	w.Header().Set("Content-Type", ndjsonType)
	w.WriteHeader(http.StatusOK)
	_, size, _ := s.desktop()
	consent := "ask"
	if in.granted.Load() {
		consent = "ok"
	}
	in.write(shareLine{T: "hello", V: 1, W: size.W, H: size.H, Consent: consent})
	lines := make(chan shareLine, 256)
	go func() {
		defer close(lines)
		br := bufio.NewReaderSize(r.Body, 64<<10)
		for {
			m, ok := readShareLine(br)
			if !ok {
				return
			}
			select {
			case lines <- m:
			case <-ctx.Done():
				return
			}
		}
	}()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	lastSize, sizeAt := size, s.now()
	for {
		select {
		case <-ctx.Done():
			return
		case m, ok := <-lines:
			if !ok {
				return
			}
			in.mu.Lock()
			in.lastHeard = s.now()
			in.mu.Unlock()
			if !in.handle(m) {
				return
			}
		case <-tick.C:
			now := s.now()
			in.mu.Lock()
			silent := now.Sub(in.lastHeard) > shareInSilence
			in.mu.Unlock()
			if silent && in.entered.Load() {
				logf("sharemouse: %s's mouse went quiet: let go", p.Name)
				in.leave()
			}
			if !s.cfg.Get().ShareMouse.Accept || s.paused() {
				return // the deferred end releases everything
			}
			if dv, ok := s.cfg.Get().Device(p.DeviceID); !ok || peerFor(dv).Can(auth.PermScreenControl) == auth.Deny {
				return
			}
			if now.Sub(sizeAt) >= shareSizeEvery {
				sizeAt = now
				if _, sz, _ := s.desktop(); sz != lastSize && sz.W > 0 {
					lastSize = sz
					in.write(shareLine{T: "size", W: sz.W, H: sz.H})
				}
			}
		}
	}
}

// handle applies one message from the sharing PC; false ends the session.
func (in *shareInSession) handle(m shareLine) bool {
	s := in.s
	switch m.T {
	case "ping":
		in.write(shareLine{T: "pong", N: m.N})
	case "knock":
		if in.granted.Load() {
			in.write(shareLine{T: "consent", OK: true})
		} else if in.asking.CompareAndSwap(false, true) {
			go func() {
				defer in.asking.Store(false)
				ok := s.allowed(in.p, auth.PermScreenControl, "use its mouse and keyboard on this PC")
				in.granted.Store(ok)
				in.write(shareLine{T: "consent", OK: ok})
			}()
		}
	case "enter":
		switch why := in.mayEnter(); why {
		case "":
			in.cantSent.Store(false)
			in.write(shareLine{T: "in"})
			logf("sharemouse: %s's mouse arrived", in.p.Name)
			s.sharePublish()
		default:
			in.write(shareLine{T: "no", Why: why})
		}
	case "pos":
		if in.entered.Load() {
			in.inject(in.pos(m.X, m.Y, uint8(m.B&7)))
		}
	case "wheel":
		if in.entered.Load() && finite(m.DX) && finite(m.DY) {
			in.inject(nil, in.wheel(m.DX, m.DY))
		}
	case "key":
		if in.entered.Load() && m.VK >= 1 && m.VK <= 254 && m.SC >= 0 && m.SC <= 0x1FF {
			in.inject(nil, in.key(platform.Key{VK: uint16(m.VK), Ext: m.Ext}, uint16(m.SC), m.Up))
		}
	case "leave":
		in.leave()
	case "clip":
		if m.Text != nil && s.clipAllowed(in.p.DeviceID, false) {
			text := *m.Text
			if t := text; t != "" && len(t) <= maxClipboard {
				s.clip.bump()
				s.applyClip(t, "")
			}
		}
	case "clipget":
		reply := shareLine{T: "clip", N: m.N}
		if s.clipAllowed(in.p.DeviceID, false) && !s.opt.Demo {
			if text, sensitive, err := s.opt.Desktop.ClipboardSnapshot(); err == nil && !sensitive && text != "" && len(text) <= maxClipboard {
				reply.Text = &text
			}
		}
		in.write(reply)
	default:
		return true // newer messages are ignored
	}
	return true
}

// mayEnter: "" when the mouse may arrive now, else why not (ask | refused | busy).
func (in *shareInSession) mayEnter() string {
	s := in.s
	cfg := s.cfg.Get()
	dv, ok := cfg.Device(in.p.DeviceID)
	switch {
	case !ok || !cfg.ShareMouse.Accept || s.paused():
		return "refused"
	case peerFor(dv).Can(auth.PermScreenControl) == auth.Deny:
		return "refused"
	case !in.granted.Load():
		return "ask"
	}
	st := s.smState()
	st.mu.Lock()
	if st.in != nil && st.in != in || s.shareAway() {
		st.mu.Unlock()
		return "busy" // a second PC's mouse, or this PC's own mouse is away
	}
	st.in = in
	in.entered.Store(true)
	st.mu.Unlock()
	st.m.SetBlocked(sharemouse.ByIncoming) // this PC doesn't send its own mouse away meanwhile (never under st.mu)
	return ""
}

func (in *shareInSession) pos(x, y int, b uint8) (*platform.Monitor, []platform.InputEvent) {
	o, _, mons := in.s.desktop()
	if len(mons) == 0 {
		return nil, nil
	}
	m, fx, fy := monitorAt(mons, o.X+x, o.Y+y)
	in.mu.Lock()
	defer in.mu.Unlock()
	evs := []platform.InputEvent{{Kind: "move", X: fx, Y: fy}}
	for _, bt := range shareButtons {
		switch was, now := in.buttons&bt.bit != 0, b&bt.bit != 0; {
		case now && !was:
			evs = append(evs, platform.InputEvent{Kind: "down", Button: bt.name})
		case was && !now:
			evs = append(evs, platform.InputEvent{Kind: "up", Button: bt.name})
		}
	}
	in.buttons = b
	return &m, evs
}

func (in *shareInSession) wheel(dx, dy float64) []platform.InputEvent {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.wheelX += max(min(dx, 100), -100)
	in.wheelY += max(min(dy, 100), -100)
	nx, ny := int(in.wheelX), int(in.wheelY)
	if nx == 0 && ny == 0 {
		return nil
	}
	in.wheelX -= float64(nx)
	in.wheelY -= float64(ny)
	return []platform.InputEvent{{Kind: "scroll", DX: nx, DY: ny}}
}

func (in *shareInSession) key(k platform.Key, scan uint16, up bool) []platform.InputEvent {
	in.mu.Lock()
	defer in.mu.Unlock()
	i := slices.IndexFunc(in.held, func(h platform.Key) bool { return h.VK == k.VK })
	switch {
	case up && i < 0:
		return nil // never went down here
	case up:
		in.held = slices.Delete(in.held, i, i+1)
	case i < 0:
		in.held = append(in.held, k)
		in.scans[k.VK] = scan
	}
	return []platform.InputEvent{{Kind: "vk", Keys: []platform.Key{k}, Scan: scan, Up: up}}
}

// inject sends evs with SendInputEvents (the server's Screen) on monitor m (nil: the first; wheel and keys don't
// depend on it).
func (in *shareInSession) inject(m *platform.Monitor, evs []platform.InputEvent) {
	if len(evs) == 0 {
		return
	}
	if m == nil {
		_, _, mons := in.s.desktop()
		if len(mons) == 0 {
			return
		}
		m = &mons[0]
	}
	err := in.s.opt.Screen.Input(*m, evs)
	if err == nil {
		return
	}
	why := "error"
	switch {
	case errors.Is(err, platform.ErrInputBlocked):
		why = "locked"
	case errors.Is(err, platform.ErrPointerHeld):
		why = "game"
	}
	if in.cantSent.CompareAndSwap(false, true) {
		logf("sharemouse: %s's mouse can't work here now (%s)", in.p.Name, why)
		in.write(shareLine{T: "cant", Why: why})
	}
}

// leave releases every key and button the sharing PC still holds here.
func (in *shareInSession) leave() {
	if !in.entered.Swap(false) {
		return
	}
	in.mu.Lock()
	var evs []platform.InputEvent
	for i := len(in.held) - 1; i >= 0; i-- {
		k := in.held[i]
		evs = append(evs, platform.InputEvent{Kind: "vk", Keys: []platform.Key{k}, Scan: in.scans[k.VK], Up: true})
	}
	for _, bt := range shareButtons {
		if in.buttons&bt.bit != 0 {
			evs = append(evs, platform.InputEvent{Kind: "up", Button: bt.name})
		}
	}
	in.held, in.buttons, in.wheelX, in.wheelY = nil, 0, 0, 0
	in.mu.Unlock()
	if len(evs) > 0 {
		if _, _, mons := in.s.desktop(); len(mons) > 0 {
			in.s.opt.Screen.Input(mons[0], evs)
		}
	}
	st := in.s.smState()
	st.mu.Lock()
	if st.in == in {
		st.in = nil
	}
	st.mu.Unlock()
	st.m.SetBlocked("")
	logf("sharemouse: %s's mouse left", in.p.Name)
	in.s.shareKick()
	in.s.sharePublish()
}

// shareInEnd: the request ended for any reason: release everything it held.
func (s *Server) shareInEnd(in *shareInSession) {
	in.leave()
	st := s.smState()
	st.mu.Lock()
	if st.ins[in.p.DeviceID] == in {
		delete(st.ins, in.p.DeviceID)
	}
	st.mu.Unlock()
}

// shareInEndAll ends every incoming session (Accept was turned off).
func (s *Server) shareInEndAll() {
	st := s.smState()
	st.mu.Lock()
	var all []*shareInSession
	for _, in := range st.ins {
		all = append(all, in)
	}
	st.mu.Unlock()
	for _, in := range all {
		in.cancel()
		in.leave()
	}
}
