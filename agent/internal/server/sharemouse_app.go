// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/model"
	"orbit/internal/sharemouse"
)

// An Android phone as the shared mouse's device through the Orbit app (PROTOCOL 52.4), no adb: the phone's control
// stream (control.go) carries the pointer, buttons, wheel and keys, and the phone's Accessibility service draws the
// pointer and acts. The stream opens the first time the pointer nears the phone's stretch ("control {open}" in the
// phone's inbox; until it is there the crossing simply doesn't happen) and stays open between visits.

// appLink is the Sink of one phone controlled through the Orbit app.
type appLink struct {
	s   *Server
	dev model.Device

	tile    atomic.Pointer[sharemouse.Size]
	closed  atomic.Bool
	entered atomic.Bool

	mu      sync.Mutex
	on      *ctrlConn // the stream the mouse is using while it is on the phone
	x, y    float64
	buttons uint8
}

func newAppLink(s *Server, dev model.Device) *appLink { return &appLink{s: s, dev: dev} }

func (l *appLink) setTile(t sharemouse.Size) { l.tile.Store(&t) }

// state is always "": the phone's report alone decides (deviceState). A "busy" from the phone is a moment, not a
// state: it brings the mouse back and refuses the next crossing until the phone answers a ping again (or for at most
// ctrlBusyFor), and it never turns into "setup" ("turn on Control from your PC") while the report says it is on.
func (l *appLink) state() string { return "" }

func (l *appLink) close() {
	l.closed.Store(true)
	l.mu.Lock()
	c := l.on
	l.on = nil
	l.mu.Unlock()
	if c != nil && l.entered.Swap(false) {
		c.sendJSON(map[string]string{"t": "h"})
		c.mouse.Store(0)
	}
}

// warm asks the phone to open its stream ahead of a visit (at most every few seconds): when there is none, or the
// one there is hasn't answered a ping for a while (the phone may have lost it, e.g. it changed networks: the new
// stream it opens replaces it).
func (l *appLink) warm() {
	if l.closed.Load() {
		return
	}
	if c := l.s.ctrl().conn(l.dev.ID); c != nil && c.fresh(l.s.now()) {
		return
	}
	l.s.ctrlWake(l.dev.ID, model.ControlBody{Open: true}, false)
}

func (l *appLink) norm(pos sharemouse.FPoint) (float64, float64) {
	t := sharemouse.PhoneTile(sharemouse.Size{})
	if p := l.tile.Load(); p != nil {
		t = *p
	}
	return min(max(pos.X/float64(t.W), 0), 1), min(max(pos.Y/float64(t.H), 0), 1)
}

// conn is the stream to use now. A stream that replaced the one the mouse arrived on takes over: the pointer is
// drawn again on it, at once.
func (l *appLink) conn() *ctrlConn {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur := l.s.ctrl().conn(l.dev.ID)
	if l.on == nil || cur == nil || cur == l.on || !l.entered.Load() {
		return l.on
	}
	l.on.mouse.Store(0)
	l.on = cur
	cur.mouse.Store(1)
	cur.lastPong.Store(l.s.now().UnixNano())
	cur.use(l.s.now())
	cur.pointerSize(int(l.s.smState().ptr.now.Load()))
	cur.pointer(l.x, l.y, l.buttons)
	return cur
}

func (l *appLink) Enter(pos sharemouse.FPoint) bool {
	c := l.s.ctrl().conn(l.dev.ID)
	if c == nil || l.closed.Load() {
		l.warm()
		return false
	}
	if c.busyWhy() != "" {
		c.ping() // asked again: a good answer clears the busy, and the next push crosses
		return false
	}
	now := l.s.now()
	if !c.fresh(now) { // it may be dead on the phone's side: if it is, the phone opens a new one (and this visit ends in 1.5 s)
		l.s.ctrlWake(l.dev.ID, model.ControlBody{Open: true}, false)
	}
	x, y := l.norm(pos)
	l.mu.Lock()
	l.on, l.x, l.y, l.buttons = c, x, y, 0
	l.mu.Unlock()
	c.lastPong.Store(now.UnixNano())
	c.use(now)
	c.mouse.Store(1)
	c.pointerSize(int(l.s.smState().ptr.now.Load()))
	l.entered.Store(true)
	c.ping() // the first answer comes at once, not in 500 ms
	go func() {
		if text, ok := l.s.shareClipOut(l.dev); ok {
			c.sendJSON(map[string]string{"t": "clip", "s": clampShareText(text)})
		}
	}()
	return true
}

func (l *appLink) Move(pos sharemouse.FPoint, buttons uint8) {
	c := l.conn()
	if c == nil {
		return
	}
	x, y := l.norm(pos)
	l.mu.Lock()
	l.x, l.y, l.buttons = x, y, buttons&7
	l.mu.Unlock()
	c.pointer(x, y, buttons)
}

func (l *appLink) Wheel(dx, dy float64) {
	if c := l.conn(); c != nil && (dx != 0 || dy != 0) {
		c.send([]byte(`{"t":"w","dx":` + notches(dx) + `,"dy":` + notches(dy) + `}`))
	}
}

func (l *appLink) Key(k sharemouse.Key, up bool) {
	c := l.conn()
	code := sharemouse.AndroidKey(k)
	if c == nil || code == 0 {
		return
	}
	c.send([]byte(`{"t":"k","c":` + strconv.Itoa(code) + `,"up":` + strconv.FormatBool(up) + `}`))
}

func (l *appLink) Leave(held []sharemouse.Key, buttons uint8) {
	c := l.conn()
	if !l.entered.Swap(false) || c == nil {
		return
	}
	for i := len(held) - 1; i >= 0; i-- {
		if code := sharemouse.AndroidKey(held[i]); code != 0 {
			c.send([]byte(`{"t":"k","c":` + strconv.Itoa(code) + `,"up":true}`))
		}
	}
	l.mu.Lock()
	x, y := l.x, l.y
	l.on, l.buttons = nil, 0
	l.mu.Unlock()
	if buttons != 0 {
		c.pointer(x, y, 0)
	}
	c.sendJSON(map[string]string{"t": "h"})
	c.mouse.Store(0)
	c.use(l.s.now())
	if !l.s.shareClipOn(l.dev, false) || c.ended() {
		return
	}
	go func() {
		if text, ok := c.clipGet(); ok {
			l.s.shareClipIn(text, l.dev)
		}
	}()
}

// giveClip hands over text that came after the mouse did.
func (l *appLink) giveClip(text string) {
	if c := l.conn(); c != nil {
		c.sendJSON(map[string]string{"t": "clip", "s": clampShareText(text)})
	}
}

func (l *appLink) Alive(now time.Time) (bool, string) {
	c := l.conn()
	switch {
	case c == nil || c.ended():
		return false, sharemouse.ByLink
	case c.busyWhy() != "":
		return false, sharemouse.ByDevice
	case l.entered.Load() && now.Sub(time.Unix(0, c.lastPong.Load())) > sharemouse.DeadDevice:
		return false, sharemouse.ByTimeout
	}
	return true, ""
}
