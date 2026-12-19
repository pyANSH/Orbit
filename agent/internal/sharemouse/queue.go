// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import (
	"sync"
	"sync/atomic"
	"time"
)

// Kind is the kind of one captured input event.
type Kind uint8

const (
	EvMove    Kind = iota + 1 // DX, DY: physical pixels the real mouse moved (Windows' pointer speed applied)
	EvButton                  // B: 1 left, 2 right, 4 middle; Up
	EvWheel                   // WX, WY: notches (Windows signs: WY > 0 = wheel up, WX > 0 = right)
	EvKey                     // K, Up
	EvChord                   // Ctrl+Alt+Esc: back now
	EvGesture                 // G: a trackpad gesture by what it means (the G* names), WX: how much (GZoom)
)

// Trackpad gestures, by what they mean on the system they were made on. The device does its own thing for each
// (a Windows PC: Task View for GOverview, the next desktop for GSpaceRight, Ctrl + the wheel for GZoom, …).
const (
	GZoom       = "zoom"       // WX: the step of magnification (0.1 = a tenth bigger; negative = smaller)
	GSmartZoom  = "smartZoom"  // a two-finger double tap
	GOverview   = "overview"   // every window (Mission Control, Task View)
	GAppWindows = "appWindows" // this app's windows
	GDesktop    = "desktop"    // show the desktop
	GSpaceLeft  = "spaceLeft"  // the desktop to the left
	GSpaceRight = "spaceRight" // the desktop to the right
	GLauncher   = "launcher"   // the app launcher (Launchpad, Start)
	// Not from the trackpad: what a shortcut of the keyboard means, where the keys for it depend on what is in front
	// on the device (a Mac's Command+Delete: the file to the bin, or the line back to its start).
	GDeleteBack = "deleteBack"
	GDelete     = "delete"     // a Mac's Delete key alone: the picked file goes to the bin, in text it is Backspace
	GScreenClip = "screenClip" // a Mac's Command+Shift+4: pick a part of the screen to take a picture of
)

// Key is a Windows virtual key with its scan code (what SendInputEvents' "vk" takes).
type Key struct {
	VK   uint16
	Scan uint16
	Ext  bool
}

// Event is one captured input event, handed from the hook thread to Go.
type Event struct {
	Kind   Kind
	DX, DY int
	WX, WY float64
	B      uint8
	K      Key
	Up     bool
	Fine   bool   // EvWheel: smooth scrolling (a trackpad, a high-resolution wheel), not whole notches
	G      string // EvGesture
}

// QueueSize is how many events wait at most between the hooks and the state machine.
const QueueSize = 1024

// Queue carries events from the hook procedures to the state machine without ever making a hook wait: Push only
// takes a mutex that the consumer holds for a copy of the pending slice. Consecutive moves are merged into one
// (their sum), so a burst of mouse movement never fills it; when it is full anyway, a move is added to the
// pending carry and any other event sets the overflow flag (the machine then brings the mouse back: a key lost
// on the way could stay stuck on the device).
type Queue struct {
	mu       sync.Mutex
	evs      []Event
	carryX   int
	carryY   int
	overflow bool
	signal   chan struct{}
	drained  atomic.Int64 // UnixNano of the consumer's last Take
	pending  atomic.Int32 // events waiting
}

// NewQueue makes an empty queue.
func NewQueue() *Queue {
	return &Queue{evs: make([]Event, 0, QueueSize), signal: make(chan struct{}, 1)}
}

// Signal is ready when events are waiting.
func (q *Queue) Signal() <-chan struct{} { return q.signal }

// Push adds e; it never blocks on the consumer.
func (q *Queue) Push(e Event) {
	q.mu.Lock()
	n := len(q.evs)
	switch {
	case e.Kind == EvMove && n > 0 && q.evs[n-1].Kind == EvMove:
		q.evs[n-1].DX += e.DX + q.carryX
		q.evs[n-1].DY += e.DY + q.carryY
		q.carryX, q.carryY = 0, 0
	case e.Kind == EvGesture && e.G == GZoom && n > 0 && q.evs[n-1].Kind == EvGesture && q.evs[n-1].G == GZoom:
		q.evs[n-1].WX += e.WX // a pinch under way adds up, as movement does
	case n >= QueueSize && e.Kind == EvMove:
		q.carryX += e.DX
		q.carryY += e.DY
	case n >= QueueSize:
		q.overflow = true
	default:
		if e.Kind == EvMove {
			e.DX, e.DY = e.DX+q.carryX, e.DY+q.carryY
			q.carryX, q.carryY = 0, 0
		}
		q.evs = append(q.evs, e)
	}
	q.pending.Store(int32(len(q.evs)))
	q.mu.Unlock()
	select {
	case q.signal <- struct{}{}:
	default:
	}
}

// Take returns the waiting events (into buf) and whether the queue overflowed since the last Take.
func (q *Queue) Take(buf []Event, now time.Time) ([]Event, bool) {
	q.mu.Lock()
	buf = append(buf[:0], q.evs...)
	q.evs = q.evs[:0]
	if q.carryX != 0 || q.carryY != 0 {
		buf = append(buf, Event{Kind: EvMove, DX: q.carryX, DY: q.carryY})
		q.carryX, q.carryY = 0, 0
	}
	over := q.overflow
	q.overflow = false
	q.pending.Store(0)
	q.mu.Unlock()
	q.drained.Store(now.UnixNano())
	return buf, over
}

// Reset empties the queue (a new capture starts clean).
func (q *Queue) Reset(now time.Time) {
	q.mu.Lock()
	q.evs, q.carryX, q.carryY, q.overflow = q.evs[:0], 0, 0, false
	q.pending.Store(0)
	q.mu.Unlock()
	q.drained.Store(now.UnixNano())
}

// Stuck reports whether events have been waiting longer than d without the consumer taking them.
func (q *Queue) Stuck(now time.Time, d time.Duration) bool {
	return q.pending.Load() > 0 && now.Sub(time.Unix(0, q.drained.Load())) > d
}
