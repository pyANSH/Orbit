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
	"runtime"
	"slices"
	"strings"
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
	shareBatch     = 128                    // lines written together at most (waiting ones, never a delay)
	shareDeskKeep  = 500 * time.Millisecond // the receiving side looks at its monitors again this often
	sharePing      = 250 * time.Millisecond // pings while the mouse is there
	sharePingIdle  = 10 * time.Second       // pings while the link waits for a visit
	shareWrite     = 2 * time.Second        // a write blocked this long: the link is gone
	shareRetryMin  = time.Second            // a link that broke is tried again this soon: pushes do nothing until it is back
	shareRetryMax  = time.Minute
	shareProbeGap  = time.Minute
	shareSizeEvery = 2 * time.Second
	shareMaxLine   = 256 << 10
)

// shareInSilence: the receiving side lets go when nothing was heard for this long while the mouse is here (the
// sharing PC pings every 250 ms). A variable for tests.
var shareInSilence = 3 * time.Second

// shareLinkTimes: between two Windows PCs (shareAroundID) a link never waits for good. The other PC says hello within
// hello, a link nothing was heard on for quiet (three idle pings and a bit) is closed and made again, and a PC that is
// online is tried again at least every retry. A link keeps the times it was made with; tests make shorter ones.
type shareLinkTimes struct{ hello, quiet, retry time.Duration }

var shareTimes = shareLinkTimes{hello: 8 * time.Second, quiet: 35 * time.Second, retry: 5 * time.Second}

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
	LW      int     `json:"lw,omitempty"` // hello, size: the desktop in the PC's own logical units (points)
	LH      int     `json:"lh,omitempty"`
	P       bool    `json:"p,omitempty"` // wheel: smooth scrolling, dx / dy in parts of a notch, injected as they come
	// hello, size: every display of the PC in its own desktop pixels, and how many of those make one of its own
	// units. spot (either way): where the other PC's desktop origin lies on the sender's desktop (dx, dy in the
	// sender's units), arranged by a person at ts (Unix milliseconds); off: taken out of the arrangement.
	DS   []shareDisp `json:"ds,omitempty"`
	DSc  float64     `json:"dsc,omitempty"`
	G    string      `json:"g,omitempty"` // ge: a trackpad gesture by what it means (sharemouse.G*), dx how much
	TS   int64       `json:"ts,omitempty"`
	MS   int64       `json:"ms,omitempty"` // pos: when the mouse moved, on the sender's own steady clock (from 1), shareglide.go
	Off  bool        `json:"off,omitempty"`
	Why  string      `json:"why,omitempty"`
	Text *string     `json:"text,omitempty"`
	// enter: the left button is held and drags files (sharedrag.go); leave: it comes home held on the files it drags
	// here; drag (back): with ok, the left button held here drags files, without, not any more.
	Drag bool `json:"drag,omitempty"`
	// The admin helper's password, proved by the sharing PC (shareadmin.go).
	Salt  []byte `json:"salt,omitempty"`
	It    int    `json:"it,omitempty"`
	Nonce []byte `json:"nonce,omitempty"`
	Proof []byte `json:"proof,omitempty"`
	Left  int    `json:"left,omitempty"`
}

func encodeLine(l shareLine) []byte {
	b, _ := json.Marshal(l)
	return append(b, '\n')
}

// ---- the sharing PC: one link per placed PC -----------------------------------------------------------------

type pcLink struct {
	s     *Server
	dev   model.Device
	peerV atomic.Int32 // the other PC's "hello" version (shareHelloDrag and up: it takes dragged files)

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	st      string // "" connecting | ready | ask | refused | update | offline
	times   shareLinkTimes
	online  bool           // the device list last had it online (seen)
	failed  string         // why the last attempt failed, as logged ("" = it connected)
	out     chan shareLine // lines to write (nil while not connected)
	clipFor map[int]func(text string, ok bool)
	clipN   int
	pingN   int

	host     string                           // where the last connection went (connect only)
	tile     atomic.Pointer[sharemouse.Size]  // the PC's tile here (the machine's positions are in it)
	desk     atomic.Pointer[sharemouse.Size]  // the PC's desktop in its own pixels (what "pos" is in)
	remap    atomic.Pointer[sharemouse.Remap] // its displays lie here as the person drew them: display by display (nil: as there)
	again    chan struct{}                    // the PC just came online: try now, not at the end of the pause
	heard    atomic.Int64                     // when the PC last said anything
	wake     chan struct{}                    // the mouse just went there: ping now, not at the end of an idle wait
	clipOut  sync.WaitGroup                   // the clipboard on its way there after the mouse (tests wait for it)
	entered  atomic.Bool
	broken   atomic.Bool
	zooms    atomic.Int64           // pinch steps sent this visit (the first is logged)
	wheels   atomic.Int64           // the same for scrolling
	refusal  atomic.Pointer[string] // why the device said no to this visit
	lastPong atomic.Int64
	made     time.Duration // shareClock when the link was made: positions are stamped from here
	rtt      shareRTT      // how long this visit's pings took
	adm      shareAdminOut // the admin password being set up for that PC (shareadmin.go)
}

func newPCLink(parent context.Context, s *Server, dev model.Device) *pcLink {
	ctx, cancel := context.WithCancel(parent)
	l := &pcLink{s: s, dev: dev, ctx: ctx, cancel: cancel, clipFor: map[int]func(string, bool){},
		wake: make(chan struct{}, 1), again: make(chan struct{}, 1), online: dev.Online, times: shareTimes, made: shareClock()}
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
		case <-l.again:
			wait = shareRetryMin
			continue
		case <-time.After(wait):
		}
		wait = min(wait*2, shareRetryMax)
		if l.isOnline() && l.s.shareAroundID(l.dev.ID) {
			wait = min(wait, l.times.retry)
		}
	}
}

// seen takes whether the device list has the PC online now: one that just came back is tried at once.
func (l *pcLink) seen(online bool) {
	l.mu.Lock()
	back := online && !l.online
	l.online = online
	l.mu.Unlock()
	if back && l.s.shareAroundID(l.dev.ID) {
		select {
		case l.again <- struct{}{}:
		default:
		}
	}
}

func (l *pcLink) isOnline() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.online
}

// failedWith logs why an attempt failed, once per reason until the link stands again.
func (l *pcLink) failedWith(why string) {
	l.mu.Lock()
	changed := l.failed != why
	l.failed = why
	l.mu.Unlock()
	if changed && why != "" && l.ctx.Err() == nil {
		logf("sharemouse: couldn't link to %s: %s", l.dev.Name, why)
	}
}

// dialShare opens POST /api/sharemouse/in to dev: the response (status 200: the session runs) and the writer of
// the request body. state is what a refusal means for the dashboard ("" when it was accepted), why what happened, for
// the log.
func dialShare(ctx context.Context, s *Server, dev model.Device) (_ *http.Response, _ *io.PipeWriter, state, why string) {
	pr, pw := io.Pipe()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, agentURL(dev, "/api/sharemouse/in", nil), pr)
	if err != nil {
		pw.Close()
		return nil, nil, "offline", err.Error()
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
		why := fmt.Sprintf("no answer within %v", proxyRequest)
		if err == nil {
			resp.Body.Close()
		} else if stopped {
			why = err.Error()
		}
		pw.Close()
		return nil, nil, "offline", why
	}
	if resp.StatusCode == http.StatusOK {
		return resp, pw, "", ""
	}
	defer resp.Body.Close()
	pw.Close()
	why = "it answered " + resp.Status
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return nil, nil, "update", why // an Orbit from before PROTOCOL 51
	case http.StatusForbidden, http.StatusUnauthorized:
		return nil, nil, "refused", why
	}
	return nil, nil, "offline", why
}

// connect runs one connection until it ends; true = it got as far as the hello.
func (l *pcLink) connect(ctx context.Context) bool {
	// Where the PC is now: its address changes when the way to it does (Tailscale gone, the home network found
	// it), and a link made earlier would keep calling the old one for as long as it is placed.
	dev := l.dev
	if l.s.reg != nil {
		if cur, ok := l.s.reg.Device(dev.ID); ok && cur.Host != "" {
			if cur.Host != l.host {
				if l.host != "" {
					logf("sharemouse: %s is at %s now (it was at %s)", cur.Name, cur.Host, l.host)
				}
				l.host = cur.Host
			}
			dev = cur
		}
	}
	lctx, drop := context.WithCancel(ctx) // this connection alone
	defer drop()
	resp, pw, refused, failed := dialShare(lctx, l.s, dev)
	if resp == nil {
		l.failedWith(failed)
		l.setState(refused)
		return false
	}
	defer resp.Body.Close()
	defer pw.Close()
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	watched := l.s.shareAroundID(l.dev.ID)
	late := time.AfterFunc(l.times.hello, func() {
		if watched {
			drop()
		}
	})
	hello, ok := readShareLine(br)
	if !late.Stop() && watched {
		l.failedWith(fmt.Sprintf("it took the link but said nothing for %v", l.times.hello))
		l.setState("offline")
		return false
	}
	if !ok || hello.T != "hello" {
		l.failedWith("it didn't say hello")
		l.setState("update")
		return false
	}
	l.peerV.Store(int32(hello.V))
	if hello.W >= 16 && hello.H >= 16 {
		l.desk.Store(&sharemouse.Size{W: hello.W, H: hello.H})
		l.s.shareSetSize(l.dev.ID, sharemouse.Size{W: hello.W, H: hello.H}, sharemouse.Size{W: hello.LW, H: hello.LH})
		l.s.shareSetDesk(l.dev.ID, hello)
	}
	out := make(chan shareLine, 512)
	l.mu.Lock()
	l.out = out
	l.mu.Unlock()
	if m, ok := l.s.shareSpotLine(l.dev.ID); ok { // where that PC lies here, as a person arranged it
		l.send(m)
	}
	if m, ok := l.s.sharePointerLine(); ok && watched { // the pointer's size, as a person chose it here
		l.send(m)
	}
	l.broken.Store(false)
	l.lastPong.Store(l.s.now().UnixNano())
	l.heard.Store(time.Now().UnixNano())
	l.failedWith("")
	if hello.Consent == "ok" {
		l.setState("ready")
	} else {
		l.setState("ask")
	}
	logf("sharemouse: linked to %s", l.dev.Name)
	l.s.shareWokeTell(l) // this PC woke it a moment ago: its screen comes on (sharewoke.go)
	go l.writer(lctx, pw, out)
	go l.pinger(lctx)
	var quiet atomic.Bool
	if watched {
		go l.watchQuiet(lctx, func() { quiet.Store(true); drop() })
	}
	var why error
	bye := ""
	for {
		m, err := readShareLineErr(br)
		if err != nil {
			why = err
			break
		}
		l.heard.Store(time.Now().UnixNano())
		if m.T == "bye" { // why it ends the link, just before it does
			bye = m.Why
			continue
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
	l.sayRTT()
	if ctx.Err() == nil {
		switch {
		case quiet.Load():
			logf("sharemouse: the link to %s ended (nothing heard for %v)", l.dev.Name, l.times.quiet)
		case bye != "":
			logf("sharemouse: the link to %s ended (%s says: %s)", l.dev.Name, l.dev.Name, bye)
		default:
			logf("sharemouse: the link to %s ended (reading: %v)", l.dev.Name, why)
		}
		l.setState("offline")
	}
	return true
}

func readShareLine(br *bufio.Reader) (shareLine, bool) {
	m, err := readShareLineErr(br)
	return m, err == nil
}

// readShareLineErr is readShareLine with why there is no next line, for the log.
func readShareLineErr(br *bufio.Reader) (shareLine, error) {
	for {
		b, err := readLine(br, shareMaxLine)
		if len(bytes.TrimSpace(b)) > 0 {
			var m shareLine
			if jerr := json.Unmarshal(b, &m); jerr != nil {
				if err != nil { // the connection ended in the middle of a line
					return shareLine{}, fmt.Errorf("%w, %d bytes into a line", err, len(b))
				}
				return shareLine{}, fmt.Errorf("a line that isn't a message: %w", jerr)
			}
			return m, nil
		}
		if err != nil {
			return shareLine{}, err
		}
	}
}

func (l *pcLink) handle(m shareLine) {
	switch m.T {
	case "pong":
		l.lastPong.Store(l.s.now().UnixNano())
		l.rtt.pong(m.N, shareClock())
	case "size":
		if m.W >= 16 && m.H >= 16 && m.W <= 65536 && m.H <= 65536 {
			l.desk.Store(&sharemouse.Size{W: m.W, H: m.H})
			l.s.shareSetSize(l.dev.ID, sharemouse.Size{W: m.W, H: m.H}, sharemouse.Size{W: m.LW, H: m.LH})
			l.s.shareSetDesk(l.dev.ID, m)
		}
	case "spot":
		l.s.shareSpotHeard(l.dev.ID, l.dev.Name, m)
	case "ptr":
		l.s.sharePointerHeard(l.dev.ID, m)
	case "consent":
		if m.OK {
			l.setState("ready")
			if m, ok := l.s.sharePointerLine(); ok && l.s.shareAroundID(l.dev.ID) { // it takes one only from a PC it allows
				l.send(m)
			}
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
	case "drag":
		l.s.shareAwayDrag(l.dev, m.OK)
	case "adminask": // (deriving a key takes a moment: never on the reading goroutine)
		go l.adminAsked(m)
	case "adminres":
		l.adminResult(m)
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

// mergeLine adds m to the lines about to be written together. A position replaces the one just before it when the
// buttons are the same (only the newest matters), and smooth scrolling adds up: a busy link never falls behind the
// hand. Everything else keeps its place, so keys and clicks land where the pointer was.
func mergeLine(batch []shareLine, m shareLine) []shareLine {
	if n := len(batch); n > 0 {
		switch last := &batch[n-1]; {
		case m.T == "pos" && last.T == "pos" && last.B == m.B:
			*last = m
			return batch
		case m.T == "wheel" && last.T == "wheel" && last.P && m.P:
			last.DX, last.DY = last.DX+m.DX, last.DY+m.DY
			return batch
		}
	}
	return append(batch, m)
}

// writer writes the lines in order, the ones already waiting in one write; one that can't get through in shareWrite
// breaks the link.
func (l *pcLink) writer(ctx context.Context, pw *io.PipeWriter, out chan shareLine) {
	var batch []shareLine
	var b []byte
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-out:
			batch = append(batch[:0], m)
		more:
			for len(batch) < shareBatch {
				select {
				case m := <-out:
					batch = mergeLine(batch, m)
				default:
					break more
				}
			}
			b = b[:0]
			for _, m := range batch {
				b = append(b, encodeLine(m)...)
			}
			t := time.AfterFunc(shareWrite, func() { pw.CloseWithError(errors.New("stalled")) })
			_, err := pw.Write(b)
			t.Stop()
			if err != nil {
				if ctx.Err() == nil {
					logf("sharemouse: writing to %s failed: %v (%d line(s), %d bytes)", l.dev.Name, err, len(batch), len(b))
				}
				l.broken.Store(true)
				return
			}
		}
	}
}

// watchQuiet calls drop when nothing was heard for its quiet time: a connection whose other end is gone (it changed
// networks, it slept) otherwise stands for minutes and takes nothing.
func (l *pcLink) watchQuiet(ctx context.Context, drop func()) {
	t := time.NewTicker(l.times.quiet / 7)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if time.Since(time.Unix(0, l.heard.Load())) > l.times.quiet {
				drop()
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
		case <-l.wake: // the mouse just went there: the first answer is due within DeadDevice
		}
		l.mu.Lock()
		l.pingN++
		n := l.pingN
		l.mu.Unlock()
		l.rtt.ping(n, shareClock())
		l.send(shareLine{T: "ping", N: n})
	}
}

const (
	shareRTTFew  = 8                     // fewer answers than this say nothing about a link
	shareRTTSlow = 50 * time.Millisecond // an answer that took this long: the pointer was seen to stop
)

// shareRTT is how long the pings of one visit took to be answered, for the log.
type shareRTT struct {
	mu   sync.Mutex
	sent map[int]time.Duration // pings not answered yet (nil: the mouse isn't there)
	took []time.Duration
}

func (r *shareRTT) start() {
	r.mu.Lock()
	r.sent, r.took = map[int]time.Duration{}, nil
	r.mu.Unlock()
}

func (r *shareRTT) ping(n int, now time.Duration) {
	r.mu.Lock()
	if r.sent != nil {
		r.sent[n] = now
	}
	r.mu.Unlock()
}

func (r *shareRTT) pong(n int, now time.Duration) {
	r.mu.Lock()
	if at, ok := r.sent[n]; ok {
		delete(r.sent, n)
		r.took = append(r.took, now-at)
	}
	r.mu.Unlock()
}

// end ends the visit's measuring and says how it went ("": too few answers, or no visit).
func (r *shareRTT) end() string {
	r.mu.Lock()
	took := r.took
	r.sent, r.took = nil, nil
	r.mu.Unlock()
	if len(took) < shareRTTFew {
		return ""
	}
	slices.Sort(took)
	slow := 0
	for _, d := range took {
		if d > shareRTTSlow {
			slow++
		}
	}
	ms := func(d time.Duration) int64 { return d.Round(time.Millisecond).Milliseconds() }
	return fmt.Sprintf("%d ms typical, %d ms at worst, %d of %d answers took over %d ms",
		ms(took[len(took)/2]), ms(took[len(took)-1]), slow, len(took), ms(shareRTTSlow))
}

// sayRTT writes how the link did to the log, once a visit.
func (l *pcLink) sayRTT() {
	if how := l.rtt.end(); how != "" {
		logf("sharemouse: the link to %s while the mouse was there: %s", l.dev.Name, how)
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
	case out <- m:
	default:
		if !l.broken.Swap(true) {
			logf("sharemouse: %d lines wait to be written to %s: the link is taken as broken", len(out), l.dev.Name)
		}
	}
}

// knock: the mouse was pushed towards a PC that asks its person first; ask now (the mouse stays here).
// connected: the link stands now.
func (l *pcLink) connected() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.out != nil
}

func (l *pcLink) knock() { l.send(shareLine{T: "knock"}) }

func (l *pcLink) Enter(pos sharemouse.FPoint) bool {
	if !l.enter(false) {
		return false
	}
	l.clipOut.Go(func() {
		if l.s.shareFilesOut(l.dev) { // copied files go as files; their names aren't the clipboard
			return
		}
		if text, ok := l.s.shareClipOut(l.dev); ok {
			l.send(shareLine{T: "clip", Text: &text})
		}
	})
	return true
}

// EnterDrag is Enter with the left button held on files (sharemouse.DragTaker): the other PC is told so, the drag
// ends here, and the files go after the mouse (sharedrag.go).
func (l *pcLink) EnterDrag(pos sharemouse.FPoint) bool {
	paths := l.s.shareDragPaths()
	if len(paths) == 0 || l.peerV.Load() < shareHelloDrag || !l.enter(true) {
		return false
	}
	go l.s.shareDragOut(l.dev, paths)
	return true
}

// enter tells the other PC the mouse arrives; drag: holding files with the left button.
func (l *pcLink) enter(drag bool) bool {
	l.mu.Lock()
	ready := l.st == "ready" && l.out != nil
	l.mu.Unlock()
	if !ready || l.broken.Load() {
		return false
	}
	l.refusal.Store(nil)
	l.zooms.Store(0)
	l.wheels.Store(0)
	l.lastPong.Store(l.s.now().UnixNano())
	l.rtt.start()
	l.entered.Store(true)
	l.send(shareLine{T: "enter", Drag: drag, V: shareHelloVol})
	select {
	case l.wake <- struct{}{}:
	default:
	}
	return true
}

// Move sends pos (the machine's, in the PC's tile here) as a point of the PC's desktop in its own pixels.
func (l *pcLink) Move(pos sharemouse.FPoint, buttons uint8) {
	at := (shareClock() - l.made).Milliseconds() + 1
	if r := l.remap.Load(); r != nil {
		p := r.To(pos)
		l.send(shareLine{T: "pos", X: p.X, Y: p.Y, B: int(buttons), MS: at})
		return
	}
	x, y := pos.X, pos.Y
	if t, d := l.tile.Load(), l.desk.Load(); t != nil && d != nil && t.W > 0 && t.H > 0 && *t != *d {
		x = min(max(x*float64(d.W)/float64(t.W), 0), float64(d.W-1))
		y = min(max(y*float64(d.H)/float64(t.H), 0), float64(d.H-1))
	}
	l.send(shareLine{T: "pos", X: int(math.Round(x)), Y: int(math.Round(y)), B: int(buttons), MS: at})
}

func (l *pcLink) Wheel(dx, dy float64) {
	l.scrolled(false)
	l.send(shareLine{T: "wheel", DX: dx, DY: dy})
}

// scrolled writes the first scrolling of a visit to the log (what a "scrolling doesn't work" needs to be told from).
func (l *pcLink) scrolled(fine bool) {
	if l.wheels.Add(1) == 1 {
		logf("sharemouse: scrolling is being sent to %s (smooth: %v)", l.dev.Name, fine)
	}
}

// WheelFine sends smooth scrolling (a trackpad, a high-resolution wheel) in parts of a notch; the other PC injects
// it as it comes instead of saving it up into whole notches.
func (l *pcLink) WheelFine(dx, dy float64) {
	l.scrolled(true)
	l.send(shareLine{T: "wheel", DX: dx * platform.ShareFineNotch, DY: dy * platform.ShareFineNotch, P: true})
}

// Gesture sends a trackpad gesture by what it means; the other PC does its own thing for it.
func (l *pcLink) Gesture(g string, v float64) {
	switch {
	case g == sharemouse.GDelete: // a key like any other: never a line per keystroke
	case g != sharemouse.GZoom:
		logf("sharemouse: %q sent to %s", g, l.dev.Name)
	case l.zooms.Add(1) == 1:
		logf("sharemouse: a pinch is being sent to %s", l.dev.Name)
	}
	l.send(shareLine{T: "ge", G: g, DX: v})
}

func (l *pcLink) Key(k sharemouse.Key, up bool) {
	l.send(shareLine{T: "key", VK: int(k.VK), SC: int(k.Scan), Ext: k.Ext, Up: up})
}

func (l *pcLink) Leave(held []sharemouse.Key, buttons uint8) {
	for i := len(held) - 1; i >= 0; i-- {
		l.Key(held[i], true)
	}
	l.send(shareLine{T: "leave"})
	l.entered.Store(false)
	l.sayRTT()
	if !l.s.shareClipOn(l.dev, false) && !l.s.shareClipOn(l.dev, true) {
		return
	}
	l.mu.Lock()
	l.clipN++
	n := l.clipN
	l.clipFor[n] = func(text string, ok bool) {
		if ok {
			l.s.shareClipIn(text, l.dev)
		}
	}
	l.mu.Unlock()
	l.send(shareLine{T: "clipget", N: n})
}

// giveClip hands over text that came after the mouse did.
func (l *pcLink) giveClip(text string) { l.send(shareLine{T: "clip", Text: &text}) }

// LeaveDrag is Leave with the left button coming home held on files it drags there (sharemouse.DragBacker): that
// PC ends its drag and sends the files, which are held under the mouse here when they arrive (sharedrag.go).
func (l *pcLink) LeaveDrag(held []sharemouse.Key) {
	for i := len(held) - 1; i >= 0; i-- {
		l.Key(held[i], true)
	}
	l.s.shareDragBackWait(l.dev.ID)
	l.send(shareLine{T: "leave", Drag: true})
	l.entered.Store(false)
	l.sayRTT()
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
		resp, pw, refused, _ := dialShare(pctx, s, dev)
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
			s.shareSetSize(dev.ID, sharemouse.Size{W: hello.W, H: hello.H}, sharemouse.Size{W: hello.LW, H: hello.LH})
			s.shareSetDesk(dev.ID, hello)
		}
	}()
}

// ---- the receiving PC: POST /api/sharemouse/in --------------------------------------------------------------

// shareInSession is one PC's link into this one.
type shareInSession struct {
	replaced atomic.Bool // a newer link from the same PC took this one's place
	s        *Server
	p        *auth.Peer
	ctx      context.Context
	cancel   context.CancelFunc
	adm      shareAdminIn // the admin helper, for UAC prompts and admin windows (shareadmin.go)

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
	fineX     float64 // smooth scrolling not injected yet, in platform.FineWheelPerNotch-ths of a notch
	fineY     float64
	zoom      float64 // a pinch not turned into notches of Ctrl + the wheel yet
	lastHeard time.Time
	drag      shareDragIn  // files that PC's mouse brought along (sharedrag.go)
	out       shareDragOut // files dragged here that may go back with that PC's mouse (sharedrag.go)
	backV     int          // the "enter" version: shareHelloDragBack and up takes dragged files back

	imu sync.Mutex // injecting pointer input: a drag's own presses and that PC's positions never interleave

	glide shareGlide // positions that came late (shareIn's loop only)

	dmu      sync.Mutex // this PC's desktop as last looked at (every position needs it: not asked for each one)
	deskAt   time.Time
	deskO    sharemouse.Point
	deskMons []platform.Monitor
}

// desk is this PC's desktop origin and monitors, looked at again every shareDeskKeep.
func (in *shareInSession) desk() (sharemouse.Point, []platform.Monitor) {
	now := time.Now()
	in.dmu.Lock()
	defer in.dmu.Unlock()
	if in.deskMons == nil || now.Sub(in.deskAt) >= shareDeskKeep {
		in.deskO, _, in.deskMons = in.s.desktop()
		in.deskAt = now
	}
	return in.deskO, in.deskMons
}

// logicalSize is the desktop mons (size pixels over all) in this PC's own logical units: points on a Mac, 96 dpi
// on Windows. With monitors of different scales the primary one's counts for all.
func logicalSize(mons []platform.Monitor, size sharemouse.Size) sharemouse.Size {
	scale := 1.0
	for i, m := range mons {
		if m.Primary || i == 0 {
			scale = m.LogicalScale()
		}
	}
	return sharemouse.Size{W: int(math.Round(float64(size.W) / scale)), H: int(math.Round(float64(size.H) / scale))}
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
	in := &shareInSession{s: s, p: p, ctx: ctx, cancel: cancel, w: w, rc: rc, scans: map[uint16]uint16{}, lastHeard: s.now()}
	in.granted.Store(p.Can(auth.PermScreenControl) == auth.Allow)
	st := s.smState()
	st.mu.Lock()
	old := st.ins[p.DeviceID]
	st.ins[p.DeviceID] = in
	st.mu.Unlock()
	if old != nil {
		old.replaced.Store(true)
		old.cancel()
	}
	defer s.shareInEnd(in)
	why := "" // why this ends, for the log
	defer func() {
		logf("sharemouse: %s's link here ended (%s)", p.Name, why)
		if s.shareAroundID(p.DeviceID) {
			in.write(shareLine{T: "bye", Why: why})
		}
	}()
	w.Header().Set("Content-Type", ndjsonType)
	w.WriteHeader(http.StatusOK)
	_, size, mons := s.desktop()
	consent := "ask"
	if in.granted.Load() {
		consent = "ok"
	}
	lg := logicalSize(mons, size)
	ds, dsc := deskSays(mons)
	in.write(shareLine{T: "hello", V: shareHelloVol, W: size.W, H: size.H, LW: lg.W, LH: lg.H, DS: ds, DSc: dsc, Consent: consent})
	if m, ok := s.shareSpotLine(p.DeviceID); ok { // where that PC lies here, as a person arranged it
		in.write(m)
	}
	if m, ok := s.sharePointerLine(); ok && s.shareAroundID(p.DeviceID) {
		in.write(m)
	}
	lines := make(chan shareLine, 256)
	var readErr error // set before lines is closed
	go func() {
		defer close(lines)
		br := bufio.NewReaderSize(r.Body, 64<<10)
		for {
			m, err := readShareLineErr(br)
			if err != nil {
				readErr = err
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
	lastSize, lastLg, lastDS, sizeAt := size, lg, ds, s.now()
	steps := time.NewTicker(shareGlideStep) // runs only during a glide
	defer steps.Stop()
	steps.Stop()
	gliding := false
	for {
		if gliding != in.glide.on {
			if gliding = in.glide.on; gliding {
				steps.Reset(shareGlideStep)
			} else {
				steps.Stop()
			}
		}
		select {
		case <-ctx.Done():
			why = fmt.Sprintf("the request was ended: %v", context.Cause(ctx))
			if in.replaced.Load() {
				why = "that PC opened a newer link, which took its place"
			}
			return
		case m, ok := <-lines:
			if !ok {
				why = fmt.Sprintf("reading: %v", readErr)
				return
			}
			in.mu.Lock()
			in.lastHeard = s.now()
			in.mu.Unlock()
			late := in.glide.lateness(m, shareClock())
			// Positions that piled up behind this one (a slow moment here, a burst from the network): only the newest
			// is worth moving the pointer to, as long as the buttons are the same. Anything else keeps its order. The
			// newest of a burst may well be on time: how late the ones it stands for were counts.
			for m.T == "pos" && !in.dragWaits() { // (where a waiting drag's button comes up is worth every position)
				var next shareLine
				select {
				case next, ok = <-lines:
				default:
					ok = false
				}
				if !ok {
					break
				}
				if next.T != "pos" || next.B != m.B {
					if !in.apply(m, late) {
						why = fmt.Sprintf("a %q message ended it", m.T)
						return
					}
					late = 0
				}
				m = next
				late = max(late, in.glide.lateness(m, shareClock()))
			}
			if !in.apply(m, late) {
				why = fmt.Sprintf("a %q message ended it", m.T)
				return
			}
		case <-steps.C:
			if in.glide.on {
				in.handle(in.glide.step(shareClock()))
			}
		case <-tick.C:
			now := s.now()
			in.mu.Lock()
			silent := now.Sub(in.lastHeard) > shareInSilence
			in.mu.Unlock()
			if silent && in.entered.Load() {
				logf("sharemouse: %s's mouse went quiet: let go", p.Name)
				in.glide.drop()
				in.leave(false)
			}
			if !s.cfg.Get().ShareMouse.Accept || s.paused() {
				why = "this PC takes no mouse now (turned off, or Orbithread is paused)"
				return // the deferred end releases everything
			}
			if dv, ok := s.cfg.Get().Device(p.DeviceID); !ok || peerFor(dv).Can(auth.PermScreenControl) == auth.Deny {
				why = "that PC may not control this one any more"
				return
			} else if !in.granted.Load() && s.shareAroundID(dv.ID) && peerFor(dv).Can(auth.PermScreenControl) == auth.Allow {
				// Allowed in this PC's settings while the link is open: that PC stops saying it will be asked.
				in.granted.Store(true)
				in.write(shareLine{T: "consent", OK: true})
			}
			if now.Sub(sizeAt) >= shareSizeEvery {
				sizeAt = now
				if _, sz, mons := s.desktop(); sz.W > 0 {
					ds, dsc := deskSays(mons)
					if l := logicalSize(mons, sz); sz != lastSize || l != lastLg || !slices.Equal(ds, lastDS) {
						lastSize, lastLg, lastDS = sz, l, ds
						in.write(shareLine{T: "size", W: sz.W, H: sz.H, LW: l.W, LH: l.H, DS: ds, DSc: dsc})
					}
				}
			}
		}
	}
}

// apply is handle for a message as it comes: a position that is late starts or carries on a glide (shareglide.go)
// instead, and anything else that acts first puts the pointer where the glide was going, so a click, a key or the
// mouse leaving finds it there. A ping acts on nothing.
func (in *shareInSession) apply(m shareLine, late time.Duration) bool {
	g := &in.glide
	if m.T == "ping" {
		return in.handle(m)
	}
	if m.T == "pos" && in.entered.Load() && !in.dragWaits() && g.take(m, late, shareClock()) {
		return true
	}
	if g.on {
		in.handle(g.finish())
	}
	switch m.T {
	case "pos":
		g.put(m)
	case "enter", "leave":
		g.drop()
	}
	return in.handle(m)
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
			in.dragArrive(m.Drag)
			in.mu.Lock()
			in.backV = m.V
			in.mu.Unlock()
			in.adminStart(0, false) // ready before a UAC prompt comes up (shareadmin.go): nothing when it can't be
			in.write(shareLine{T: "in"})
			if m.Drag {
				logf("sharemouse: %s's mouse arrived, holding files", in.p.Name)
			} else {
				logf("sharemouse: %s's mouse arrived", in.p.Name)
			}
			s.sharePublish()
		default:
			in.write(shareLine{T: "no", Why: why})
		}
	case "pos":
		if in.entered.Load() {
			in.imu.Lock()
			in.inject(in.pos(m.X, m.Y, uint8(m.B&7)))
			in.imu.Unlock()
			in.dragOutSee(m.X, m.Y, uint8(m.B&7))
		}
	case "wheel":
		if in.entered.Load() && finite(m.DX) && finite(m.DY) {
			in.inject(nil, in.wheel(m.DX, m.DY, m.P))
		}
	case "key":
		if in.entered.Load() && m.VK >= 1 && m.VK <= 254 && m.SC >= 0 && m.SC <= 0x1FF {
			in.inject(nil, in.key(platform.Key{VK: uint16(m.VK), Ext: m.Ext}, uint16(m.SC), m.Up))
		}
	case "ge":
		if in.entered.Load() && len(m.G) <= 32 {
			evs := in.gesture(runtime.GOOS, m.G, m.DX)
			if m.G != sharemouse.GZoom && m.G != sharemouse.GDelete { // never a line per keystroke
				logf("sharemouse: %s's %q (%d key(s) here)", in.p.Name, m.G, len(evs))
			}
			in.inject(nil, evs)
		}
	case "bright": // that PC's brightness keys, for the screen its mouse is on here (sharebright.go)
		if in.entered.Load() {
			s.brightQueue(m.N, in.p.Name)
		}
	case "adminset": // the person typed this PC's admin password there (shareadmin.go)
		if m.N > 0 && !in.adminStart(m.N, true) {
			in.write(shareLine{T: "adminres", N: m.N, Why: "helper"})
		}
	case "adminproof":
		in.adminProofHeard(m)
	case "ptr": // the pointer's size as a person chose it there (sharepointer.go)
		if in.granted.Load() {
			s.sharePointerHeard(in.p.DeviceID, m)
		}
	case "vol": // that PC's volume keys changed this PC's sound as it plays there (sharevolume.go)
		if in.entered.Load() && m.N >= 0 && m.N <= 100 {
			volumeShow(float64(m.N)/100, m.Off)
		}
	case "woke": // that PC sent the packet that woke this one (sharewoke.go)
		s.shareWokeHeard(in.p.Name)
	case "leave":
		in.leave(m.Drag)
	case "spot":
		s.shareSpotHeard(in.p.DeviceID, in.p.Name, m)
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
		// Nothing of this clipboard, text or files, goes to a PC not allowed it.
		if s.clipAllowed(in.p.DeviceID, false) && !s.opt.Demo {
			if dev, known := s.shareDevice(in.p.DeviceID); known && shareHasFiles() {
				go s.shareFilesOut(dev) // files copied here follow the mouse back (sharefiles.go)
			} else if text, sensitive, err := s.opt.Desktop.ClipboardSnapshot(); err == nil && !sensitive && text != "" && len(text) <= maxClipboard && s.clipPair(in.p.DeviceID).Mouse {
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
	o, mons := in.desk()
	if len(mons) == 0 {
		return nil, nil
	}
	m, fx, fy := monitorAt(mons, o.X+x, o.Y+y)
	in.mu.Lock()
	defer in.mu.Unlock()
	b = in.drag.button(o.X+x, o.Y+y, b, in.s.now())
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

// wheel turns wheel movement (notches, parts of one when fine) into input. Fine movement goes in as it comes where
// this system takes parts of a notch (platform.FineWheelPerNotch); otherwise it is saved up into whole notches.
func (in *shareInSession) wheel(dx, dy float64, fine bool) []platform.InputEvent {
	in.mu.Lock()
	defer in.mu.Unlock()
	if per := float64(platform.FineWheelPerNotch); fine && per > 0 {
		in.fineX += max(min(dx, 100), -100) * per
		in.fineY += max(min(dy, 100), -100) * per
		nx, ny := int(in.fineX), int(in.fineY)
		if nx == 0 && ny == 0 {
			return nil
		}
		in.fineX -= float64(nx)
		in.fineY -= float64(ny)
		return []platform.InputEvent{{Kind: "wheel", DX: nx, DY: ny}}
	}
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
	ev := platform.InputEvent{Kind: "vk", Keys: []platform.Key{k}, Scan: scan, Up: up}
	if up || shareModifierKey(k.VK) {
		return []platform.InputEvent{ev}
	}
	// A key that types or acts: the modifiers down here must be the ones that keyboard holds. One left down by
	// something else (a program that swallowed its release) would turn the key into a shortcut.
	stray, release := shareStrayModifiers(in.held)
	if len(stray) == 0 {
		return []platform.InputEvent{ev}
	}
	names := make([]string, len(stray))
	for i, k := range stray {
		names[i] = fmt.Sprintf("%#X", k.VK)
	}
	logf("sharemouse: %s was down here although %s doesn't hold it: let go before the key typed", strings.Join(names, ", "), in.p.Name)
	return append(release, ev)
}

// shareStrayModifiers: tests say.
var shareStrayModifiers = platform.ShareStrayModifiers

func shareWinKey(vk uint16) bool { return vk == 0x5B || vk == 0x5C }

func shareModifierKey(vk uint16) bool {
	return shareWinKey(vk) || vk >= 0xA0 && vk <= 0xA5 || vk >= 0x10 && vk <= 0x12
}

// inject sends evs with SendInputEvents (the server's Screen) on monitor m (nil: the first; wheel and keys don't
// depend on it).
func (in *shareInSession) inject(m *platform.Monitor, evs []platform.InputEvent) {
	if len(evs) == 0 {
		return
	}
	if m == nil {
		_, mons := in.desk()
		if len(mons) == 0 {
			return
		}
		m = &mons[0]
	}
	held, err := in.send(*m, evs, true)
	if err == nil || held {
		return
	}
	why := "error"
	if shareNeedsAdmin() {
		logf("sharemouse: input for %s's mouse failed with an admin prompt or window in front: %v", in.p.Name, err)
	}
	switch {
	case errors.Is(err, platform.ErrInputBlocked):
		why = "locked"
	case errors.Is(err, platform.ErrPointerHeld):
		why = "game"
	}
	in.cantNow(why)
}

// cantNow tells the sharing PC (once a visit) that its mouse can't work here, which takes it home.
func (in *shareInSession) cantNow(why string) {
	if in.cantSent.CompareAndSwap(false, true) {
		logf("sharemouse: %s's mouse can't work here now (%s)", in.p.Name, why)
		in.write(shareLine{T: "cant", Why: why})
	}
}

// shareInput injects the shared mouse's input. It never stops for a guessed game: the person's own mouse always
// works here, whatever is in front.
func (s *Server) shareInput(m platform.Monitor, evs []platform.InputEvent) error {
	if si, ok := s.opt.Screen.(shareInputter); ok {
		return si.ShareInput(m, evs)
	}
	return s.opt.Screen.Input(m, evs)
}

// leave releases every key and button the sharing PC still holds here. back: its left button went home held on
// files it drags here, which go after it.
func (in *shareInSession) leave(back bool) {
	if !in.entered.Swap(false) {
		return
	}
	in.mu.Lock()
	var evs []platform.InputEvent
	out := in.out
	in.out = shareDragOut{}
	goBack := back && len(out.paths) > 0
	if in.drag.on || goBack { // files still under the mouse: Esc ends the drag, so the button coming up drops them nowhere
		esc := platform.Key{VK: sharemouse.VKEscape}
		evs = append(evs, platform.InputEvent{Kind: "vk", Keys: []platform.Key{esc}}, platform.InputEvent{Kind: "vk", Keys: []platform.Key{esc}, Up: true})
	}
	in.drag = shareDragIn{}
	for i := len(in.held) - 1; i >= 0; i-- {
		k := in.held[i]
		evs = append(evs, platform.InputEvent{Kind: "vk", Keys: []platform.Key{k}, Scan: in.scans[k.VK], Up: true})
	}
	// Nothing of the keyboard that leaves stays down here: a modifier Windows still takes for held is let go too.
	if stray, release := shareStrayModifiers(nil); len(stray) > 0 {
		var names []string
		for _, k := range stray {
			if !slices.ContainsFunc(in.held, func(h platform.Key) bool { return h.VK == k.VK }) {
				names = append(names, fmt.Sprintf("%#X", k.VK))
				evs = append(evs, platform.InputEvent{Kind: "vk", Keys: []platform.Key{k}, Scan: release[slices.Index(stray, k)].Scan, Up: true})
			}
		}
		if len(names) > 0 {
			logf("sharemouse: %s was still down here as %s's mouse left: let go", strings.Join(names, ", "), in.p.Name)
		}
	}
	for _, bt := range shareButtons {
		if in.buttons&bt.bit != 0 {
			evs = append(evs, platform.InputEvent{Kind: "up", Button: bt.name})
		}
	}
	in.held, in.buttons, in.wheelX, in.wheelY, in.fineX, in.fineY, in.zoom = nil, 0, 0, 0, 0, 0, 0
	in.mu.Unlock()
	if len(evs) > 0 {
		if _, _, mons := in.s.desktop(); len(mons) > 0 {
			in.send(mons[0], evs, false) // (a UAC prompt in front: through the admin helper)
		}
	}
	if out.probe != nil {
		out.probe.Close()
	}
	if goBack {
		if dev, known := in.s.shareDevice(in.p.DeviceID); known {
			go in.s.shareDragOut(dev, out.paths)
		}
	} else if back {
		logf("sharemouse: %s's mouse went home holding files, but none are known here", in.p.Name)
	}
	st := in.s.smState()
	st.mu.Lock()
	if st.in == in {
		st.in = nil
	}
	st.mu.Unlock()
	st.m.SetBlocked("")
	st.m.Rearm()                // the pointer it left at the edge is not this PC pushing its own mouse away
	platform.ShareTuckPointer() // … and is put out of the way, so one pointer shows, on the PC the mouse is on
	logf("sharemouse: %s's mouse left", in.p.Name)
	in.s.shareKick()
	in.s.sharePublish()
}

// shareInEnd: the request ended for any reason: release everything it held.
func (s *Server) shareInEnd(in *shareInSession) {
	in.leave(false)
	in.adminEnd()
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
		in.leave(false)
	}
}
