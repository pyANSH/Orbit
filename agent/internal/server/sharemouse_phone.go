// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/adb"
	"orbit/internal/model"
	"orbit/internal/sharemouse"
)

// An Android phone as the device (PROTOCOL 51.4, contract section 3): everything rides on what Phone screen uses,
// the PC's adb link (Wireless debugging). The session starts its own injector (a Phone screen stream may run at the
// same time) and talks to the Orbit app's pointer socket through `adb forward`, which draws the pointer. It opens
// the first time the pointer comes near the phone's stretch, stays open between visits, and closes when the
// feature goes off, the phone is unplaced or adb drops.

const (
	phoneRetry      = 10 * time.Second        // after a failed open, the next try waits this long
	phoneCapsWait   = 3 * time.Second         // the injector's answer to "caps"
	phoneGreet      = 2 * time.Second         // the pointer socket's "orbit-pointer 1"
	phoneFirstM     = 3500 * time.Millisecond // the app's answer to the first "m" (it waits up to 3 s itself)
	phoneBeat       = 300 * time.Millisecond  // "caps" as a heartbeat while the mouse is there
	phoneRewake     = 2 * time.Second         // hidden this long: wake the app and reconnect on the next arrival
	phoneClipWait   = 2 * time.Second
	androidCapsLock = 115
)

// phoneWrite: a write into the injector blocked this long: the phone is gone.
var phoneWrite = sharemouse.DeadDevice

// phoneOpen opens a session; a variable so tests can replace the whole adb side.
var phoneOpen = func(ctx context.Context, l *phoneLink) (*phoneSess, string, error) { return l.open(ctx) }

type phoneLink struct {
	s   *Server
	dev model.Device

	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	st       string // "" not tried | ready | setup | update
	opening  bool
	failedAt time.Time
	sess     *phoneSess

	tile    atomic.Pointer[sharemouse.Size]
	entered atomic.Bool
}

func newPhoneLink(s *Server, dev model.Device) *phoneLink {
	ctx, cancel := context.WithCancel(context.Background())
	return &phoneLink{s: s, dev: dev, ctx: ctx, cancel: cancel}
}

func (l *phoneLink) state() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.st
}

func (l *phoneLink) setState(v string) {
	if l.ctx.Err() != nil {
		return // closed (the way changed, unplaced): an attempt that ends now must leave nothing behind
	}
	l.mu.Lock()
	changed := l.st != v
	l.st = v
	l.mu.Unlock()
	if changed {
		l.s.shareSetLinkState(l, l.dev.ID, v)
	}
}

func (l *phoneLink) setTile(t sharemouse.Size) { l.tile.Store(&t) }

func (l *phoneLink) session() *phoneSess {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sess
}

func (l *phoneLink) close() {
	l.cancel()
	l.mu.Lock()
	ps := l.sess
	l.sess = nil
	l.mu.Unlock()
	if ps != nil {
		ps.close()
	}
}

// warm opens the session ahead of a visit (the pointer came near the phone's stretch).
func (l *phoneLink) warm() {
	l.mu.Lock()
	if l.sess != nil && !l.sess.broken.Load() || l.opening || l.ctx.Err() != nil || l.s.now().Sub(l.failedAt) < phoneRetry {
		l.mu.Unlock()
		return
	}
	old := l.sess
	l.sess, l.opening = nil, true
	l.mu.Unlock()
	if old != nil {
		old.close()
	}
	open := phoneOpen
	go func() {
		ps, state, err := open(l.ctx, l)
		l.mu.Lock()
		l.opening = false
		if err != nil {
			l.failedAt = l.s.now()
		} else if l.ctx.Err() != nil {
			ps.close()
			ps = nil
		} else {
			l.sess = ps
		}
		l.mu.Unlock()
		if err != nil {
			if l.ctx.Err() == nil {
				logf("sharemouse: %s: %v", l.dev.Name, err)
			}
			l.setState(state)
			return
		}
		logf("sharemouse: linked to %s", l.dev.Name)
		l.setState("ready")
	}()
}

// ---- one open session ----------------------------------------------------------------------------------------

type phoneSess struct {
	l      *phoneLink
	ctx    context.Context
	cancel context.CancelFunc
	client adb.Client
	serial string

	in       chan string // lines for the injector
	broken   atomic.Bool
	why      atomic.Pointer[string]
	lastPong atomic.Int64
	caps     chan string // answers to "caps"
	clips    chan string // answers to "clip …"
	clipMu   sync.Mutex  // one clipboard question at a time

	capsOn   bool // the phone's Caps Lock as Orbit set it (it starts off)
	x, y     float64
	buttons  uint8
	hiddenAt time.Time
	sized    int // the pointer size this connection was told (the goroutine that writes the pointer only)

	// the pointer: the newest wish, written by its own goroutine
	pmu     sync.Mutex
	port    int
	conn    net.Conn
	answers chan string
	want    struct {
		x, y    float64
		visible bool
		rewake  bool
	}
	kick chan struct{}
}

func (ps *phoneSess) fail(why string) {
	if ps.broken.CompareAndSwap(false, true) {
		ps.why.Store(&why)
	}
}

// open runs contract section 3c, steps 1 and 2: wake the app, allow its overlay, start the injector and ask "caps",
// forward the pointer socket, read its greeting and try the first "m". The state says why it failed.
func (l *phoneLink) open(parent context.Context) (*phoneSess, string, error) {
	s := l.s
	ctx, cancel := context.WithCancel(parent)
	c, serial, why := s.adbConnected(ctx, l.dev)
	if why != "" {
		cancel()
		return nil, "setup", errors.New(why)
	}
	apk, err := c.PackagePath(ctx, serial)
	if err != nil {
		cancel()
		return nil, "setup", err
	}
	if err := c.WakePointer(ctx, serial, adb.Package); err != nil {
		cancel()
		return nil, "update", fmt.Errorf("the Orbithread app on the phone has no pointer yet: %w", err)
	}
	if err := c.AllowOverlay(ctx, serial, adb.Package); err != nil {
		logf("sharemouse: %s: appops: %v", l.dev.Name, err) // the first "m" says whether it matters
	}
	ps := &phoneSess{l: l, ctx: ctx, cancel: cancel, client: c, serial: serial, in: make(chan string, 512),
		caps: make(chan string, 4), clips: make(chan string, 4), answers: make(chan string, 4), kick: make(chan struct{}, 1)}
	cmd, err := c.Injector(ctx, serial, apk, 0)
	if err != nil {
		cancel()
		return nil, "setup", err
	}
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	if err := errors.Join(err1, err2); err != nil {
		cancel()
		return nil, "setup", err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, "setup", err
	}
	go func() { // the injector ends: the session is broken (adb dropped, or it was closed)
		ps.read(stdout)
		cmd.Wait()
		ps.fail(sharemouse.ByLink)
	}()
	go ps.writer(stdin)
	ps.line("caps")
	select {
	case a := <-ps.caps:
		if f := strings.Fields(a); !containsAll(f, "pointer", "keys") {
			ps.close()
			return nil, "update", errors.New("the Orbithread app on the phone is too old for the shared mouse")
		}
	case <-time.After(phoneCapsWait):
		ps.close()
		return nil, "update", errors.New("the phone's injector didn't answer caps")
	}
	if err := ps.connectPointer(false); err != nil {
		ps.close()
		return nil, "update", err
	}
	// The first "m" says whether the app can draw ("error" while Orbit is off there, or without the overlay).
	if why, ok := ps.firstM(0.5, 0.5); !ok {
		ps.close()
		return nil, "setup", errors.New("the phone can't show the pointer: " + why)
	}
	ps.writePointer("h")
	ps.hiddenAt = l.s.now()
	go ps.pointerLoop()
	go ps.heartbeat()
	return ps, "ready", nil
}

func containsAll(f []string, words ...string) bool {
	for _, w := range words {
		found := false
		for _, x := range f {
			found = found || x == w
		}
		if !found {
			return false
		}
	}
	return true
}

// read takes the injector's lines: answers to caps and clip, the screen size.
func (ps *phoneSess) read(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 4096), 256<<10)
	for sc.Scan() {
		t := strings.TrimSpace(sc.Text())
		verb, _, _ := strings.Cut(t, " ")
		switch {
		case verb == "caps" || t == "error unknown command: caps":
			ps.lastPong.Store(ps.l.s.now().UnixNano())
			select {
			case ps.caps <- t:
			default:
			}
		case verb == "clip" || strings.HasPrefix(t, "error unknown command: clip"):
			select {
			case ps.clips <- t:
			default:
			}
		case verb == "size":
			if e, ok := parseInjectorLine(t); ok {
				ps.l.s.shareSetSize(ps.l.dev.ID, sharemouse.Size{W: e.w, H: e.h})
			}
		}
	}
}

// writer writes the injector's lines in order; one that can't get through in phoneWrite breaks the session.
func (ps *phoneSess) writer(w io.WriteCloser) {
	defer w.Close() // the injector lets go of every key and button when its stdin closes
	for {
		select {
		case <-ps.ctx.Done():
			return
		case l := <-ps.in:
			t := time.AfterFunc(phoneWrite, func() { ps.fail(sharemouse.ByTimeout); w.Close() })
			_, err := io.WriteString(w, l+"\n")
			t.Stop()
			if err != nil {
				ps.fail(sharemouse.ByLink)
				return
			}
		}
	}
}

func (ps *phoneSess) line(l string) {
	select {
	case ps.in <- l:
	default:
		ps.fail(sharemouse.ByLink)
	}
}

func (ps *phoneSess) heartbeat() {
	t := time.NewTicker(phoneBeat)
	defer t.Stop()
	for {
		select {
		case <-ps.ctx.Done():
			return
		case <-t.C:
		}
		if ps.l.entered.Load() {
			ps.line("caps")
		}
	}
}

func (ps *phoneSess) close() {
	ps.cancel()
	ps.pmu.Lock()
	conn, port := ps.conn, ps.port
	ps.conn, ps.port = nil, 0
	ps.pmu.Unlock()
	if conn != nil {
		conn.Close() // the pointer hides
	}
	if port != 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ps.client.RemoveForward(ctx, ps.serial, port)
	}
}

// ---- the pointer socket --------------------------------------------------------------------------------------

// dialPointer connects to the forwarded port and reads the greeting.
var dialPointer = func(port int) (net.Conn, *bufio.Reader, error) {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), phoneGreet)
	if err != nil {
		return nil, nil, err
	}
	conn.SetReadDeadline(time.Now().Add(phoneGreet))
	br := bufio.NewReader(conn)
	l, err := br.ReadString('\n')
	if err != nil || strings.TrimSpace(l) != "orbit-pointer 1" {
		conn.Close()
		return nil, nil, errors.New("the phone's pointer didn't answer")
	}
	conn.SetReadDeadline(time.Time{})
	return conn, br, nil
}

// connectPointer (re)connects the pointer socket: through the existing forward first, then (or when fresh) through
// a new one. A frozen app (its "Run in background" off) accepts nothing useful: rewake sends PointerWake first.
func (ps *phoneSess) connectPointer(rewake bool) error {
	if rewake {
		ctx, cancel := context.WithTimeout(ps.ctx, 5*time.Second)
		err := ps.client.WakePointer(ctx, ps.serial, adb.Package)
		cancel()
		if err != nil {
			return err
		}
	}
	ps.sized = 0 // a new connection starts with the phone's own size
	ps.pmu.Lock()
	old, port := ps.conn, ps.port
	ps.conn = nil
	ps.pmu.Unlock()
	if old != nil {
		old.Close()
	}
	try := func(port int) bool {
		if port == 0 {
			return false
		}
		conn, br, err := dialPointer(port)
		if err != nil {
			return false
		}
		ans := make(chan string, 4)
		go func() {
			for {
				l, err := br.ReadString('\n')
				if l = strings.TrimSpace(l); l != "" {
					select {
					case ans <- l:
					default:
					}
				}
				if err != nil {
					return
				}
			}
		}()
		ps.pmu.Lock()
		ps.conn, ps.answers = conn, ans
		ps.pmu.Unlock()
		return true
	}
	if try(port) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ps.ctx, 10*time.Second)
	defer cancel()
	if port != 0 {
		ps.client.RemoveForward(ctx, ps.serial, port)
	}
	np, err := ps.client.ForwardPointer(ctx, ps.serial)
	if err != nil {
		return err
	}
	ps.pmu.Lock()
	ps.port = np
	ps.pmu.Unlock()
	if !try(np) {
		return errors.New("the phone's pointer isn't there")
	}
	return nil
}

func (ps *phoneSess) writePointer(l string) error {
	ps.pmu.Lock()
	conn := ps.conn
	ps.pmu.Unlock()
	if conn == nil {
		return errors.New("no pointer")
	}
	conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err := io.WriteString(conn, l+"\n")
	return err
}

// writeSize tells the app how big to draw the pointer, when that changed ("s N", before the "m" it holds for).
func (ps *phoneSess) writeSize() {
	if n := int(ps.l.s.smState().ptr.now.Load()); n != ps.sized && ps.writePointer("s "+strconv.Itoa(n)) == nil {
		ps.sized = n
	}
}

// resize draws the pointer again in the size that holds now.
func (ps *phoneSess) resize() {
	select {
	case ps.kick <- struct{}{}:
	default:
	}
}

// firstM sends the connection's first "m" and reads the app's answer: ok, or why it can't draw.
func (ps *phoneSess) firstM(x, y float64) (string, bool) {
	ps.writeSize()
	if err := ps.writePointer("m " + unit(x) + " " + unit(y)); err != nil {
		return err.Error(), false
	}
	ps.pmu.Lock()
	ans := ps.answers
	ps.pmu.Unlock()
	select {
	case a := <-ans:
		if a == "ok" {
			return "", true
		}
		return strings.TrimSpace(strings.TrimPrefix(a, "error")), false
	case <-time.After(phoneFirstM):
		return "no answer", false
	}
}

// pointerLoop draws the newest wish (coalesced: a slow socket never holds up input). On an arrival after a while
// hidden it wakes the app and reconnects first; a dead socket gets one more try, then the visit ends.
func (ps *phoneSess) pointerLoop() {
	for {
		select {
		case <-ps.ctx.Done():
			return
		case <-ps.kick:
		}
		ps.pmu.Lock()
		w := ps.want
		ps.want.rewake = false
		ps.pmu.Unlock()
		if w.rewake {
			if err := ps.connectPointer(true); err != nil {
				ps.fail(sharemouse.ByDevice)
				ps.l.setState("update")
				continue
			}
			if why, ok := ps.firstM(w.x, w.y); !ok {
				logf("sharemouse: %s can't show the pointer: %s", ps.l.dev.Name, why)
				ps.fail(sharemouse.ByDevice)
				ps.l.setState("setup")
				continue
			}
			continue
		}
		l := "h"
		if w.visible {
			ps.writeSize()
			l = "m " + unit(w.x) + " " + unit(w.y)
		}
		if err := ps.writePointer(l); err != nil && w.visible {
			if err := ps.connectPointer(true); err != nil {
				ps.fail(sharemouse.ByDevice)
				continue
			}
			if _, ok := ps.firstM(w.x, w.y); !ok {
				ps.fail(sharemouse.ByDevice)
				ps.l.setState("setup")
			}
		}
	}
}

func (ps *phoneSess) point(x, y float64, visible, rewake bool) {
	ps.pmu.Lock()
	ps.want.x, ps.want.y, ps.want.visible = x, y, visible
	ps.want.rewake = ps.want.rewake || rewake
	ps.pmu.Unlock()
	select {
	case ps.kick <- struct{}{}:
	default:
	}
}

// ---- the machine's sink ----------------------------------------------------------------------------------------

func (l *phoneLink) norm(pos sharemouse.FPoint) (float64, float64) {
	t := sharemouse.PhoneTile(sharemouse.Size{})
	if p := l.tile.Load(); p != nil {
		t = *p
	}
	return min(max(pos.X/float64(t.W), 0), 1), min(max(pos.Y/float64(t.H), 0), 1)
}

func (l *phoneLink) Enter(pos sharemouse.FPoint) bool {
	ps := l.session()
	if ps == nil || ps.broken.Load() || l.state() != "ready" {
		l.warm()
		return false
	}
	now := l.s.now()
	ps.lastPong.Store(now.UnixNano())
	l.entered.Store(true)
	// The screen wakes; Caps Lock matches this PC's.
	ps.line("keydown " + strconv.Itoa(sharemouse.AndroidWakeUp))
	ps.line("keyup " + strconv.Itoa(sharemouse.AndroidWakeUp))
	if on := l.s.smState().host.CapsLock(); on != ps.capsOn {
		ps.line("keydown " + strconv.Itoa(androidCapsLock))
		ps.line("keyup " + strconv.Itoa(androidCapsLock))
		ps.capsOn = on
	}
	x, y := l.norm(pos)
	ps.x, ps.y, ps.buttons = x, y, 0
	// Every arrival wakes the app (contract note: a frozen app's socket goes quiet), reconnecting the pointer.
	ps.point(x, y, true, now.Sub(ps.hiddenAt) >= phoneRewake)
	go func() {
		if text, ok := l.s.shareClipOut(l.dev); ok {
			ps.clipSet(text)
		}
	}()
	return true
}

func (ps *phoneSess) clipSet(text string) {
	ps.clipMu.Lock()
	defer ps.clipMu.Unlock()
	b, _ := json.Marshal(clampShareText(text))
	ps.line("clip set " + string(b))
	select {
	case <-ps.clips:
	case <-time.After(phoneClipWait):
	}
}

// giveClip hands over text that came after the mouse did.
func (l *phoneLink) giveClip(text string) {
	if ps := l.session(); ps != nil && !ps.broken.Load() {
		go ps.clipSet(text)
	}
}

func (l *phoneLink) Move(pos sharemouse.FPoint, buttons uint8) {
	ps := l.session()
	if ps == nil {
		return
	}
	x, y := l.norm(pos)
	ps.x, ps.y, ps.buttons = x, y, buttons
	ps.line("pointer " + unit(x) + " " + unit(y) + " " + strconv.Itoa(int(buttons&7)))
	ps.point(x, y, true, false)
}

func (l *phoneLink) Wheel(dx, dy float64) {
	if ps := l.session(); ps != nil {
		ps.line("scroll " + unit(ps.x) + " " + unit(ps.y) + " " + notches(dx) + " " + notches(dy))
	}
}

func (l *phoneLink) Key(k sharemouse.Key, up bool) {
	ps := l.session()
	code := sharemouse.AndroidKey(k)
	if ps == nil || code == 0 {
		return
	}
	if code == androidCapsLock && !up {
		ps.capsOn = !ps.capsOn
	}
	verb := "keydown "
	if up {
		verb = "keyup "
	}
	ps.line(verb + strconv.Itoa(code))
}

func (l *phoneLink) Leave(held []sharemouse.Key, buttons uint8) {
	l.entered.Store(false)
	ps := l.session()
	if ps == nil {
		return
	}
	for i := len(held) - 1; i >= 0; i-- {
		if code := sharemouse.AndroidKey(held[i]); code != 0 {
			ps.line("keyup " + strconv.Itoa(code))
		}
	}
	if buttons != 0 {
		ps.line("pointer " + unit(ps.x) + " " + unit(ps.y) + " 0")
	}
	ps.point(ps.x, ps.y, false, false)
	ps.hiddenAt = l.s.now()
	if !l.s.shareClipOn(l.dev, false) || ps.broken.Load() {
		return
	}
	go func() {
		ps.clipMu.Lock()
		defer ps.clipMu.Unlock()
		for len(ps.clips) > 0 { // a late answer to an earlier question
			<-ps.clips
		}
		ps.line("clip get")
		select {
		case a := <-ps.clips:
			rest, ok := strings.CutPrefix(a, "clip ")
			if !ok || rest == "-" || rest == "ok" {
				return
			}
			var text string
			if json.Unmarshal([]byte(rest), &text) == nil {
				l.s.shareClipIn(text, l.dev)
			}
		case <-time.After(phoneClipWait):
		}
	}()
}

func (l *phoneLink) Alive(now time.Time) (bool, string) {
	ps := l.session()
	switch {
	case ps == nil:
		return false, sharemouse.ByLink
	case ps.broken.Load():
		why := sharemouse.ByLink
		if w := ps.why.Load(); w != nil {
			why = *w
		}
		return false, why
	case l.entered.Load() && now.Sub(time.Unix(0, ps.lastPong.Load())) > sharemouse.DeadDevice:
		return false, sharemouse.ByTimeout
	}
	return true, ""
}
