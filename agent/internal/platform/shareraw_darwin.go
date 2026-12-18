// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"
)

// The real mouse's movement while the pointer is near a side that leads to a device (ShareRaw). A pointer resting
// on the last pixel of a screen is not a push: a scroll bar lives there, and so does the corner of every full-screen
// window. macOS keeps sending the mouse's movement after the pointer stopped at the side of a screen (the delta
// fields of its events), so a listen-only event tap, turned on only while the pointer is near such a side, says
// whether the hand is still pushing outward. It swallows nothing and changes nothing; it needs the Input Monitoring
// permission the capture needs anyway. When macOS doesn't give the tap, Take says "not known" and the time at the
// side decides alone, as before.

const (
	// tapListenOnly (kCGEventTapOptionListenOnly) is dictkeys_darwin.go's.
	macRawMask  uint64 = 1<<evMoved | 1<<evLeftDrag | 1<<evRightDrag | 1<<evOtherDrag
	macRawRetry        = 5 * time.Second
)

type macRaw struct {
	armed atomic.Bool
	works atomic.Bool    // an event came through the tap (false again when macOS refuses or takes the tap away)
	port  atomic.Uintptr // the tap while its thread runs

	mu      sync.Mutex // x, y and the thread's start
	x, y    float64    // movement not taken yet, points
	running bool
	tried   time.Time
	pid     int64
}

var (
	macRawNow      atomic.Pointer[macRaw]
	macRawCallback = sync.OnceValue(func() uintptr { return purego.NewCallback(macRawEvent) })
)

// NewShareRaw makes the reader; its tap is made the first time it is armed.
func NewShareRaw() (ShareRaw, error) {
	if err := loadShare(); err != nil {
		return nil, err
	}
	r := &macRaw{pid: int64(os.Getpid())}
	macRawNow.Store(r)
	return r, nil
}

// macRawEvent is the listen-only tap's callback, on the tap's thread: it adds up movement and never blocks.
func macRawEvent(proxy, typ, ev, info uintptr) (ret uintptr) {
	ret = ev
	defer func() { recover() }()
	r := macRawNow.Load()
	if r == nil || ev == 0 {
		return ev
	}
	switch t := uint32(typ); t {
	case evTapDisabledByTimeout, evTapDisabledByUser:
		if p := r.port.Load(); p != 0 && r.armed.Load() {
			ms.tapEnable(p, true)
		}
	case evMoved, evLeftDrag, evRightDrag, evOtherDrag:
		if r.pid != 0 && ms.getInt(ev, fieldSourcePID) == r.pid {
			return ev // another PC's mouse, moved here by Orbit: not this PC's hand
		}
		dx, dy := ms.getDouble(ev, fieldDeltaX), ms.getDouble(ev, fieldDeltaY)
		r.mu.Lock()
		r.x, r.y = r.x+dx, r.y+dy
		r.mu.Unlock()
		r.works.Store(true)
	}
	return ev
}

func (r *macRaw) Arm(on bool) {
	if r.armed.Swap(on) == on {
		return
	}
	r.mu.Lock()
	r.x, r.y = 0, 0
	start := on && !r.running && time.Since(r.tried) >= macRawRetry
	if start {
		r.running, r.tried = true, time.Now()
	}
	r.mu.Unlock()
	if start {
		go r.loop()
		return
	}
	if p := r.port.Load(); p != 0 {
		ms.tapEnable(p, on)
	}
}

// loop is the tap's thread: it lives as long as the tap does (macOS taking the permission back ends it; the next
// arming makes a new one).
func (r *macRaw) loop() {
	runtime.LockOSThread() // never unlocked: the thread ends with the tap and its run loop
	end := func() {
		r.works.Store(false)
		r.mu.Lock()
		r.running = false
		r.mu.Unlock()
	}
	port := ms.tapCreate(sessionTap, headInsert, tapListenOnly, macRawMask, macRawCallback(), 0)
	if port == 0 {
		end()
		return
	}
	src := ms.rlSource(0, port, 0)
	if src == 0 {
		ms.portInval(port)
		cg.cfRelease(port)
		end()
		return
	}
	rl := ms.rlCurrent()
	ms.rlAdd(rl, src, ms.modeCommon)
	r.port.Store(port)
	ms.tapEnable(port, r.armed.Load()) // disarmed while the tap was being made: it waits turned off
	for ms.rlRunIn(ms.modeDef, 1, false) != runLoopFinished {
	}
	r.port.Store(0)
	ms.tapEnable(port, false)
	ms.rlRemove(rl, src, ms.modeCommon)
	ms.portInval(port)
	cg.cfRelease(src)
	cg.cfRelease(port)
	end()
}

// Take is the movement since the last Take, whole points (the rest is kept for the next one).
func (r *macRaw) Take() (int, int, bool) {
	if !r.armed.Load() {
		return 0, 0, false
	}
	r.mu.Lock()
	x, y := math.Trunc(r.x), math.Trunc(r.y)
	r.x, r.y = r.x-x, r.y-y
	r.mu.Unlock()
	return int(x), int(y), r.works.Load()
}

func (r *macRaw) Close() {
	r.Arm(false)
}
