// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Timings of the state machine (PROTOCOL 51.3).
var (
	PushTime   = 150 * time.Millisecond  // the pointer stays pushed against a stretch this long before it crosses
	PushGap    = 100 * time.Millisecond  // pushing that pauses this long starts the 150 ms again
	PushMin    = 8                       // raw counts outward the push needs (when raw input is known)
	Cooldown   = 300 * time.Millisecond  // after coming back, no crossing for this long
	KnockAgain = 3 * time.Second         // a device that asks its person is asked again at most this often
	HookSilent = 500 * time.Millisecond  // the system saw input this much newer than any the hooks saw: they are gone
	SleepJump  = 3 * time.Second         // a watchdog tick this late: the PC slept
	DeadDevice = 1500 * time.Millisecond // the device didn't answer for this long
)

// Return reasons, as logged (never a key or text).
const (
	ByEdge     = "pushed back"
	ByChord    = "Ctrl+Alt+Esc"
	ByTimeout  = "the device stopped answering"
	ByLink     = "the link broke"
	ByLocked   = "this PC locked or showed the secure desktop"
	BySleep    = "this PC slept"
	ByOff      = "the feature was turned off"
	ByUnplaced = "the device was taken out of the arrangement"
	ByPaused   = "Orbit was turned off"
	ByQuit     = "Orbit quit"
	ByHooks    = "the hooks stopped delivering"
	ByAdmin    = "a program run as administrator came to the front"
	ByOverflow = "input piled up"
	ByDevice   = "the device can't take input now"
	ByIncoming = "another PC's mouse arrived"
)

// Phase is where the mouse is.
type Phase int

const (
	Home    Phase = iota // on this PC
	Pushing              // on this PC, pushed against a stretch that leads to a device
	Away                 // on a device
)

func (p Phase) String() string { return [...]string{"home", "pushing", "away"}[p] }

// Clock gives the time (tests: a fake).
type Clock interface{ Now() time.Time }

// Source is this PC's pointer and keyboard: Capture installs the hooks and parks the pointer, Release takes them
// out and puts the pointer at a point. Release must not wait on the hook thread.
type Source interface {
	Capture(park Point) error
	Release(at Point)
}

// Sink is one device. Every method returns at once (the link writes on its own goroutine).
type Sink interface {
	// Enter: the mouse arrives at pos (tile pixels); false = it can't come now (the device said no, isn't linked).
	Enter(pos FPoint) bool
	Move(pos FPoint, buttons uint8)
	Wheel(dx, dy float64)
	Key(k Key, up bool)
	// Leave: the mouse went back; release keys and buttons still held there, hide the pointer.
	Leave(held []Key, buttons uint8)
	// Alive: the device answered within DeadDevice and the link holds; why says what failed.
	Alive(now time.Time) (ok bool, why string)
}

// Target is one placed device the mouse can go to.
type Target struct {
	Link  Link
	Sink  Sink
	State string // ready | ask (the others never get here)
	// Knock makes a device that asks its person ask now (nil = none needed).
	Knock func()
}

// Sample is what the edge watcher reads while the mouse is home.
type Sample struct {
	Pos     Point
	Buttons bool // a mouse button is held
	Raw     bool // RawDX / RawDY are known (raw input)
	RawDX   int  // the real mouse's movement since the last sample, counts
	RawDY   int
}

// Health is what the watchdog reads while the mouse is away.
type Health struct {
	HookSeen  time.Time // a hook procedure last ran
	LastInput time.Time // the system last saw input (GetLastInputInfo)
	Locked    bool      // locked, or the secure desktop
	Admin     bool      // an elevated window is in front
}

// Machine moves the mouse between this PC and the devices. All methods are safe for concurrent use; none waits on
// a device or the hook thread.
type Machine struct {
	clock Clock
	src   Source
	park  func() (Point, error)
	log   func(format string, args ...any)

	mu      sync.Mutex
	where   atomic.Pointer[whereNow] // read by Where without the lock (Source and Sink calls run under it)
	changed func()                   // called after the lock is let go when Where's answer changed
	phase   Phase
	targets []Target
	blocked string // "" = may cross; else why not

	// pushing
	push      *Target
	pushSince time.Time
	pushLast  time.Time // last outward raw motion
	pushOut   int
	rawSeen   bool
	knocked   map[string]time.Time

	// away
	on       *Target
	pos      FPoint
	buttons  uint8
	held     []Key
	since    time.Time
	lastTick time.Time

	// home
	cooldown time.Time
	rearm    bool // the pointer must leave the edge before it can cross again
}

// New makes a machine at home. park says where the local pointer waits while the mouse is away.
func New(clock Clock, src Source, park func() (Point, error), logf func(string, ...any)) *Machine {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Machine{clock: clock, src: src, park: park, log: logf, knocked: map[string]time.Time{}}
}

type whereNow struct {
	phase Phase
	id    string
}

// OnChange sets f to be called (outside the machine's lock) whenever Where's answer changes. Set it before use.
func (m *Machine) OnChange(f func()) {
	m.mu.Lock()
	m.changed = f
	m.mu.Unlock()
}

// Where says where the mouse is: the phase and, away, the device id. It never waits for the machine's lock, so a
// Source or Sink may call it (directly or through anything else) while the machine calls them.
func (m *Machine) Where() (Phase, string) {
	if w := m.where.Load(); w != nil {
		return w.phase, w.id
	}
	return Home, ""
}

// unlock lets go of the lock, after noting where the mouse is now; a change is told to the OnChange function.
func (m *Machine) unlock() {
	w := whereNow{phase: m.phase}
	if m.on != nil {
		w.id = m.on.Link.ID
	}
	old := m.where.Load()
	changed := old == nil && w != (whereNow{}) || old != nil && *old != w
	if changed {
		m.where.Store(&w)
	}
	f := m.changed
	m.mu.Unlock()
	if changed && f != nil {
		f()
	}
}

// SetTargets replaces the devices the mouse can go to. The mouse comes back when its device is no longer one.
func (m *Machine) SetTargets(ts []Target) {
	m.mu.Lock()
	defer m.unlock()
	m.targets = ts
	if m.push != nil {
		m.phase, m.push = Home, nil
	}
	if m.on != nil {
		i := slices.IndexFunc(ts, func(t Target) bool { return t.Link.ID == m.on.Link.ID && t.Sink == m.on.Sink })
		if i < 0 {
			m.back(ByUnplaced, nil)
			return
		}
		t := ts[i]
		m.on.Link, m.on.State = t.Link, t.State // a screen or tile changed: the stretch follows
	}
}

// SetBlocked says whether the mouse may cross now ("" = yes; else why not). It doesn't bring it back.
func (m *Machine) SetBlocked(why string) {
	m.mu.Lock()
	m.blocked = why
	if why != "" && m.phase == Pushing {
		m.phase, m.push = Home, nil
	}
	m.unlock()
}

// Poll takes one edge watcher sample while the mouse is home.
func (m *Machine) Poll(s Sample) {
	m.mu.Lock()
	defer m.unlock()
	if m.phase == Away {
		return
	}
	now := m.clock.Now()
	var hit *Target
	for i := range m.targets {
		if m.targets[i].Link.Hit(s.Pos) {
			hit = &m.targets[i]
			break
		}
	}
	atEdge := slices.ContainsFunc(m.targets, func(t Target) bool { return t.Link.AtEdge(s.Pos) })
	if !atEdge {
		m.rearm = false
	}
	if hit == nil || s.Buttons || m.blocked != "" || m.rearm || now.Before(m.cooldown) {
		m.phase, m.push = Home, nil
		return
	}
	out := outward(hit.Link.Edge, s.RawDX, s.RawDY)
	if m.phase != Pushing || m.push.Link.ID != hit.Link.ID {
		m.phase, m.push, m.pushSince, m.pushOut, m.rawSeen = Pushing, hit, now, 0, s.Raw
		if s.Raw { // with raw input the 150 ms start at the first push outward
			m.pushSince = time.Time{}
		}
	}
	if s.Raw {
		m.rawSeen = true
		switch {
		case out > 0:
			if m.pushSince.IsZero() {
				m.pushSince = now
			}
			m.pushOut += out
			m.pushLast = now
		case !m.pushSince.IsZero() && now.Sub(m.pushLast) > PushGap: // stopped pushing: start again
			m.pushSince, m.pushOut = time.Time{}, 0
		}
	}
	if m.pushSince.IsZero() || now.Sub(m.pushSince) < PushTime || m.rawSeen && (m.pushOut < PushMin || out <= 0) {
		return
	}
	m.cross(hit, s.Pos, now)
}

// outward is how far raw movement (dx, dy) pushes out through edge e.
func outward(e Edge, dx, dy int) int {
	switch e {
	case Right:
		return dx
	case Left:
		return -dx
	case Bottom:
		return dy
	}
	return -dy
}

// cross moves the mouse to t, entering at the point matching p.
func (m *Machine) cross(t *Target, p Point, now time.Time) {
	m.phase, m.push = Home, nil
	if t.State != "ready" {
		if t.Knock != nil && now.Sub(m.knocked[t.Link.ID]) >= KnockAgain {
			m.knocked[t.Link.ID] = now
			t.Knock()
		}
		m.rearm = true
		return
	}
	park, err := m.park()
	if err != nil {
		m.rearm = true
		return
	}
	pos := t.Link.Enter(p)
	if !t.Sink.Enter(pos) {
		m.rearm = true
		return
	}
	if err := m.src.Capture(park); err != nil {
		m.log("sharemouse: couldn't take the mouse: %v", err)
		t.Sink.Leave(nil, 0)
		m.rearm = true
		return
	}
	tc := *t
	m.phase, m.on, m.pos, m.buttons, m.held, m.since, m.lastTick = Away, &tc, pos, 0, nil, now, now
	t.Sink.Move(pos, 0)
	m.log("sharemouse: the mouse went to %s", t.Link.ID)
}

// Input takes captured events while the mouse is away (in order); overflow = some were lost.
func (m *Machine) Input(evs []Event, overflow bool) {
	m.mu.Lock()
	defer m.unlock()
	if m.on == nil {
		return
	}
	if overflow {
		m.back(ByOverflow, nil)
		return
	}
	for _, e := range evs {
		if m.on == nil {
			return
		}
		sink, l := m.on.Sink, m.on.Link
		switch e.Kind {
		case EvChord:
			m.back(ByChord, nil)
			return
		case EvMove:
			pos := FPoint{m.pos.X + float64(e.DX), m.pos.Y + float64(e.DY)}
			if out, over := l.Out(pos); out && m.buttons == 0 {
				at := l.Back(pos, over)
				m.back(ByEdge, &at)
				return
			}
			pos = l.Keep(pos)
			if m.buttons != 0 { // dragging: the facing side holds too
				pos = keepAll(l, pos)
			}
			m.pos = pos
			sink.Move(pos, m.buttons)
		case EvButton:
			if e.B != 1 && e.B != 2 && e.B != 4 {
				continue
			}
			if e.Up {
				m.buttons &^= e.B
			} else {
				m.buttons |= e.B
			}
			sink.Move(m.pos, m.buttons)
		case EvWheel:
			if e.WX != 0 || e.WY != 0 {
				sink.Wheel(e.WX, e.WY)
			}
		case EvKey:
			i := slices.Index(m.held, e.K)
			if e.Up {
				if i < 0 {
					continue
				}
				m.held = slices.Delete(m.held, i, i+1)
			} else if i < 0 {
				m.held = append(m.held, e.K)
			}
			sink.Key(e.K, e.Up)
		}
	}
}

func keepAll(l Link, pos FPoint) FPoint {
	return FPoint{min(max(pos.X, 0), float64(l.Tile.W-1)), min(max(pos.Y, 0), float64(l.Tile.H-1))}
}

// Return brings the mouse back now, for why (no-op when it is home).
func (m *Machine) Return(why string) {
	m.mu.Lock()
	defer m.unlock()
	if m.on != nil {
		m.back(why, nil)
	}
}

// back: every key and button still held on the device is released there, the hooks come out and the pointer
// appears at at (nil: the point matching where it was over there).
func (m *Machine) back(why string, at *Point) {
	t := m.on
	p := t.Link.Back(m.pos, 0)
	if at != nil {
		p = *at
	}
	held, buttons := m.held, m.buttons
	m.phase, m.on, m.held, m.buttons, m.push = Home, nil, nil, 0, nil
	m.cooldown, m.rearm = m.clock.Now().Add(Cooldown), at == nil
	t.Sink.Leave(held, buttons)
	m.src.Release(p)
	m.log("sharemouse: the mouse came back from %s: %s", t.Link.ID, why)
}

// Tick is the watchdog's look while the mouse is away (every 100 ms or so, from a goroutine that isn't the hook
// thread): it brings the mouse back when the device stopped answering or the link broke, the hooks stopped
// delivering, this PC locked, slept or put an elevated window in front.
func (m *Machine) Tick(h Health) {
	m.mu.Lock()
	defer m.unlock()
	if m.on == nil {
		return
	}
	now := m.clock.Now()
	last := m.lastTick
	m.lastTick = now
	if why := WatchReason(h, now, last, m.since); why != "" {
		m.back(why, nil)
		return
	}
	if ok, why := m.on.Sink.Alive(now); !ok {
		m.back(why, nil)
	}
}

// WatchReason is why the mouse must come back, from the watchdog's readings ("" = it may stay). last is the
// previous tick, since when the mouse went over.
func WatchReason(h Health, now, last, since time.Time) string {
	switch {
	case !last.IsZero() && now.Sub(last) > SleepJump:
		return BySleep
	case h.Locked:
		return ByLocked
	case h.Admin:
		return ByAdmin
	}
	seen := h.HookSeen
	if seen.Before(since) {
		seen = since
	}
	if h.LastInput.Sub(seen) > HookSilent && now.Sub(h.LastInput) < 5*time.Second {
		return ByHooks
	}
	return ""
}
