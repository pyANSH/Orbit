// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

import (
	"fmt"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Timings of the state machine (PROTOCOL 51.3).
var (
	// Crossing. Where the real mouse's movement is known (raw input), the mouse goes over the moment the hand pushed
	// PushMin counts outward at a stretch: no wait, as between two screens of one PC. A pointer resting on a
	// screen's last pixel (a scroll bar lives there) pushes nothing and stays. Where it isn't known, PushTime at
	// the stretch decides alone.
	PushTime   = 80 * time.Millisecond   // without raw input: the pointer stays at a stretch this long, then crosses
	PushGap    = 100 * time.Millisecond  // pushing that pauses this long starts again
	PushMin    = 6                       // raw counts outward the push needs (when raw input is known)
	Cooldown   = 300 * time.Millisecond  // after coming back, no crossing for this long
	KnockAgain = 3 * time.Second         // a device that asks its person is asked again at most this often
	HookSilent = 500 * time.Millisecond  // the system saw input this much newer than any the hooks saw: they are gone
	SleepJump  = 3 * time.Second         // a watchdog tick this late: the PC slept
	DeadDevice = 1500 * time.Millisecond // the device didn't answer for this long
	// Just after arriving, the side the mouse came through doesn't lead back until the pointer went ArriveIn pixels
	// in or ArriveGuard passed: a finger lifting off a trackpad, or the hand slowing a mouse, moves a pixel or two
	// backwards and would otherwise send the mouse straight home.
	ArriveIn    = 8
	ArriveGuard = 500 * time.Millisecond
	// DragLetGo: letting go of files dragged over there within this many pixels of the side that leads back
	// brings them home (DragBacker).
	DragLetGo = 3
)

// Return reasons, as logged (never a key or text).
const (
	ByEdge     = "pushed back"
	ByLetGo    = "let go of the files it dragged at the side"
	ByChord    = "Ctrl+Alt+Esc"
	ByTimeout  = "the device stopped answering"
	ByLink     = "the link broke"
	ByLocked   = "this PC locked or showed the secure desktop"
	BySleep    = "this PC slept"
	ByOff      = "the feature was turned off"
	ByUnplaced = "the device was taken out of the arrangement"
	ByPaused   = "Orbithread was turned off"
	ByQuit     = "Orbithread quit"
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

// FineWheeler is a Sink that takes smooth scrolling (a trackpad, a high-resolution wheel) as it comes, in the
// source's own unit, instead of whole notches. A Sink without it gets Wheel.
type FineWheeler interface {
	WheelFine(dx, dy float64)
}

// Gesturer is a Sink that takes trackpad gestures (the G* names; v: how much, for GZoom). A Sink without it gets
// none.
type Gesturer interface {
	Gesture(g string, v float64)
}

// DragTaker is a Sink the mouse can go to while it drags files: EnterDrag is Enter for a crossing with the left
// button held and files under the pointer. The device gets the files and holds them under the mouse there until the
// button comes up. A Sink without it is not crossed to with a button held.
type DragTaker interface {
	EnterDrag(pos FPoint) bool
}

// DragBacker is a Sink whose files can come back with the mouse: once the device said the left button held there
// drags files (Machine.AwayDrag), pushing through the side that leads back brings the mouse home with the button
// still held, and LeaveDrag is Leave for it: the device ends its own drag and sends the files after the mouse.
type DragBacker interface {
	LeaveDrag(held []Key)
}

// Resumer is a Sink told when the mouse stays on it after all: it was going on to a phone at that PC's screen and
// the phone didn't take it.
type Resumer interface{ Resume() }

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
	Drag    bool // … and it is the left one, dragging files (a DragTaker takes them along)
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
	awayDrag bool    // the device says the left button held there drags files (AwayDrag)
	inward   float64 // the furthest the pointer went in from the side it arrived through (tile pixels)
	lastMove [2]int  // the newest movement there, and the biggest single one of this visit: for the log, so a
	bigMove  [2]int  // jump that wasn't the hand's shows
	moves    int
	hopOut   int       // pushed this far out at the stretch of a phone at that PC's screen (counts)
	hopLast  time.Time // … and when last
	hopFrom  time.Time // no going on before this (the mouse just came from one)
	hopRearm bool      // the pointer must leave that side first (the phone didn't take it)

	// why a push did nothing, said once in a while
	saidWhy string
	saidAt  time.Time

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
		same := func(t Target) bool { return t.Link.ID == m.on.Link.ID && t.Sink == m.on.Sink }
		// a PC on the plane has a link for every stretch that leads to it: the one the mouse went through, if it is
		// still there
		i := slices.IndexFunc(ts, func(t Target) bool {
			return same(t) && t.Link.On == m.on.Link.On && t.Link.Screen.Index == m.on.Link.Screen.Index && t.Link.Edge == m.on.Link.Edge
		})
		if i < 0 {
			i = slices.IndexFunc(ts, same)
		}
		if i < 0 {
			m.back(ByUnplaced, nil, false)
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

// Rearm: something other than the person's hand left the pointer where it is (another PC's mouse was here and went
// home through this edge). It must leave the edge before it can cross, and not within the cool-down: a pointer
// resting where it was left is not a push.
func (m *Machine) Rearm() {
	m.mu.Lock()
	defer m.unlock()
	if m.phase == Away {
		return
	}
	m.phase, m.push = Home, nil
	m.rearm, m.cooldown = true, m.clock.Now().Add(Cooldown)
}

// say logs why a push at a side did nothing, at most every 2 s for one reason.
func (m *Machine) say(why string) {
	now := m.clock.Now()
	if why == m.saidWhy && now.Sub(m.saidAt) < 2*time.Second {
		return
	}
	m.saidWhy, m.saidAt = why, now
	m.log("sharemouse: a push at the side did nothing: %s", why)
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
		if m.targets[i].Link.On == "" && m.targets[i].Link.Hit(s.Pos) {
			hit = &m.targets[i]
			break
		}
	}
	atEdge := slices.ContainsFunc(m.targets, func(t Target) bool { return t.Link.On == "" && t.Link.AtEdge(s.Pos) })
	if !atEdge {
		m.rearm = false
	}
	drag := false // dragged files cross with the button held, to a device that takes them
	if hit != nil && s.Buttons && s.Drag {
		_, drag = hit.Sink.(DragTaker)
	}
	held := s.Buttons && !drag
	if hit == nil || held || m.blocked != "" || m.rearm || now.Before(m.cooldown) {
		if hit != nil && s.Raw && outward(hit.Link.Edge, s.RawDX, s.RawDY) >= PushMin {
			switch {
			case held:
				m.say("a mouse button is held")
			case m.blocked != "":
				m.say("the mouse stays here now (" + m.blocked + ")")
			case m.rearm:
				m.say("the pointer has to leave the side once before it can cross again")
			}
		}
		m.phase, m.push = Home, nil
		return
	}
	out := outward(hit.Link.Edge, s.RawDX, s.RawDY)
	if m.phase != Pushing || m.push.Link.ID != hit.Link.ID {
		m.phase, m.push, m.pushSince, m.pushOut, m.rawSeen = Pushing, hit, now, 0, s.Raw
		if s.Raw { // with raw input the push starts at the first movement outward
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
	switch {
	case m.pushSince.IsZero():
		return
	case m.rawSeen: // the hand's own movement says it: enough of it outward, and still going
		if m.pushOut < PushMin || out <= 0 {
			return
		}
	case now.Sub(m.pushSince) < PushTime:
		return
	}
	m.cross(hit, s.Pos, now, drag)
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

// cross moves the mouse to t, entering at the point matching p. drag: the left button is held and drags files, which
// t's Sink (a DragTaker) takes along.
func (m *Machine) cross(t *Target, p Point, now time.Time, drag bool) {
	m.phase, m.push = Home, nil
	if t.State != "ready" {
		if t.Knock != nil && now.Sub(m.knocked[t.Link.ID]) >= KnockAgain {
			m.knocked[t.Link.ID] = now
			t.Knock()
		}
		m.say(fmt.Sprintf("%s is %q, not ready", t.Link.ID, t.State))
		m.rearm = true
		return
	}
	park, err := m.park()
	if err != nil {
		m.say(fmt.Sprintf("no place to leave the pointer: %v", err))
		m.rearm = true
		return
	}
	pos := t.Link.Enter(p)
	entered := false
	if dt, ok := t.Sink.(DragTaker); drag && ok {
		entered = dt.EnterDrag(pos)
	} else {
		drag = false
		entered = t.Sink.Enter(pos)
	}
	if !entered {
		m.say(fmt.Sprintf("the link to %s didn't take the mouse", t.Link.ID))
		m.rearm = true
		return
	}
	began := time.Now() // the real time taking the mouse costs (the clock may be a test's)
	if err := m.src.Capture(park); err != nil {
		m.log("sharemouse: couldn't take the mouse: %v", err)
		t.Sink.Leave(nil, 0)
		m.rearm = true
		return
	}
	tc := *t
	m.phase, m.on, m.pos, m.buttons, m.held, m.since, m.lastTick = Away, &tc, pos, 0, nil, now, now
	m.arrived()
	holding := ""
	if drag { // the button that drags is still held: it comes up over there
		m.buttons, holding = 1, ", holding files"
	}
	t.Sink.Move(pos, m.buttons)
	var pushed time.Duration // zero for a jump by keys
	if !m.pushSince.IsZero() && !now.Before(m.pushSince) {
		pushed = now.Sub(m.pushSince).Round(time.Millisecond)
	}
	m.pushSince = time.Time{}
	m.log("sharemouse: the mouse went to %s%s (at the side for %s, taken in %s; from (%d, %d) here through the %s side, to (%.0f, %.0f) there)",
		t.Link.ID, holding, pushed, time.Since(began).Round(time.Millisecond), p.X, p.Y, t.Link.Edge, pos.X, pos.Y)
}

// arrived starts a visit's readings.
func (m *Machine) arrived() {
	m.inward, m.lastMove, m.bigMove, m.moves, m.awayDrag = 0, [2]int{}, [2]int{}, 0, false
	m.hopOut, m.hopLast, m.hopFrom, m.hopRearm = 0, time.Time{}, time.Time{}, false
}

// Input takes captured events while the mouse is away (in order); overflow = some were lost.
func (m *Machine) Input(evs []Event, overflow bool) {
	m.mu.Lock()
	defer m.unlock()
	if m.on == nil {
		return
	}
	if overflow {
		m.back(ByOverflow, nil, false)
		return
	}
	for _, e := range evs {
		if m.on == nil {
			return
		}
		sink, l := m.on.Sink, m.on.Link
		switch e.Kind {
		case EvChord:
			m.back(ByChord, nil, false)
			return
		case EvMove:
			pos := FPoint{m.pos.X + float64(e.DX), m.pos.Y + float64(e.DY)}
			m.lastMove, m.moves = [2]int{e.DX, e.DY}, m.moves+1
			if e.DX*e.DX+e.DY*e.DY > m.bigMove[0]*m.bigMove[0]+m.bigMove[1]*m.bigMove[1] {
				m.bigMove = m.lastMove
			}
			l, out, over := m.outAt(pos)
			settled := m.inward >= float64(ArriveIn) || m.clock.Now().Sub(m.since) >= ArriveGuard
			_, backer := sink.(DragBacker)
			drag := m.buttons == 1 && m.awayDrag && backer // files held there come home with the button
			if out && (m.buttons == 0 || drag) && settled {
				at := l.Back(pos, over)
				if l.Side && l.On != "" {
					if !m.hopBack(l.On, at) { // it stays on the phone, and isn't asked with every move
						m.hopFrom = m.clock.Now().Add(Cooldown)
						m.pos = l.Hold(pos)
						sink.Move(m.pos, m.buttons)
					}
					continue
				}
				if l.On == "" {
					m.back(ByEdge, &at, drag)
					return
				}
				if !m.hopBack(l.On, at) { // the PC it came from is gone: home
					at = l.Home(pos)
					m.back(ByEdge, &at, false)
					return
				}
				continue
			}
			if !out && l.World != nil && m.hop(pos, e.DX, e.DY) {
				continue
			}
			pos = l.Keep(pos)
			if m.buttons != 0 || out { // dragging, or just arrived: the facing side holds too
				pos = l.Hold(pos)
			}
			m.pos = pos
			m.inward = max(m.inward, l.In(pos))
			sink.Move(pos, m.buttons)
		case EvButton:
			if e.B != 1 && e.B != 2 && e.B != 4 {
				continue
			}
			if e.Up {
				if e.B == 1 && m.awayDrag && m.buttons&1 != 0 {
					// Let go of files dragged up to the side that leads back: a trackpad's finger lifts at its edge.
					// They come home rather than drop at the screen's edge there.
					if _, backer := sink.(DragBacker); backer {
						in := l.In(m.pos)
						if in <= float64(DragLetGo) {
							at := l.Back(m.pos, 0)
							m.back(ByLetGo, &at, true)
							return
						}
						m.log("sharemouse: the left button came up on %s %.0f px from the side: the files it dragged stay there", l.ID, in)
					}
				}
				m.buttons &^= e.B
				if e.B == 1 {
					m.awayDrag = false // let go over there: whatever it dragged was dropped there
				}
			} else {
				m.buttons |= e.B
			}
			sink.Move(m.pos, m.buttons)
		case EvWheel:
			if e.WX == 0 && e.WY == 0 {
				continue
			}
			if fw, ok := sink.(FineWheeler); ok && e.Fine {
				fw.WheelFine(e.WX, e.WY)
			} else {
				sink.Wheel(e.WX, e.WY)
			}
		case EvGesture:
			if g, ok := sink.(Gesturer); ok && e.G != "" {
				g.Gesture(e.G, e.WX)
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

// outAt is the link the mouse leaves its device by at pos, and by how many pixels it is out (out false: it is not, and
// the link is the one it came by). A phone may have more sides that lead somewhere than the one it was put down with.
func (m *Machine) outAt(pos FPoint) (l Link, out bool, over int) {
	l = m.on.Link
	if l.World != nil {
		out, over = l.Out(pos)
		return l, out, over
	}
	if !l.Side {
		if out, over = l.Out(pos); out {
			return l, out, over
		}
	}
	for _, side := range []bool{false, true} { // the side it was put down with first
		for _, t := range m.targets {
			o := t.Link
			if o.ID != l.ID || o.Side != side || !o.leads(pos) {
				continue
			}
			if side && o.On != "" && (m.buttons != 0 || m.clock.Now().Before(m.hopFrom) || !m.canHopBack(o.On)) {
				continue
			}
			if out, over = o.Out(pos); out {
				return o, out, over
			}
		}
	}
	return l, false, 0
}

// canHopBack reports whether the PC id could take the mouse from a phone beside it.
func (m *Machine) canHopBack(id string) bool {
	return slices.ContainsFunc(m.targets, func(t Target) bool { return t.Link.ID == id && t.Link.World != nil && t.State == "ready" })
}

// hopAt is the phone at a side of the PC the mouse is on that pos has gone out through, from m.pos on that display,
// and that point on this PC's desktop.
func (m *Machine) hopAt(pos FPoint) (*Target, Point) {
	w := m.on.Link.World
	if w == nil {
		return nil, Point{}
	}
	from := Point{int(m.pos.X) + w.Origin.X, int(m.pos.Y) + w.Origin.Y}
	for i := range m.targets {
		l := m.targets[i].Link
		if l.On != m.on.Link.ID {
			continue
		}
		s := l.Screen
		if from.X < s.X || from.X >= s.X+s.W || from.Y < s.Y || from.Y >= s.Y+s.H {
			continue
		}
		x, y := pos.X+float64(w.Origin.X), pos.Y+float64(w.Origin.Y)
		var over bool
		g := Point{int(math.Floor(x)), int(math.Floor(y))} // … on the display's last pixel line
		switch l.Edge {
		case Left:
			over, g.X = x < float64(s.X), s.X
		case Right:
			over, g.X = x > float64(s.X+s.W-1), s.X+s.W-1
		case Top:
			over, g.Y = y < float64(s.Y), s.Y
		default:
			over, g.Y = y > float64(s.Y+s.H-1), s.Y+s.H-1
		}
		if over && l.Hit(g) {
			return &m.targets[i], g
		}
	}
	return nil, Point{}
}

// hop takes the mouse on from the PC it is on to a phone at one of that PC's screens, once the hand pushed PushMin
// counts out through the phone's stretch with no button held. true: it went; otherwise it stays and the caller holds
// it at the side.
func (m *Machine) hop(pos FPoint, dx, dy int) bool {
	w := m.on.Link.World
	if w.in(pos) {
		m.hopOut, m.hopRearm = 0, false
		return false
	}
	t, g := m.hopAt(pos)
	now := m.clock.Now()
	if t == nil || m.buttons != 0 || m.hopRearm || now.Before(m.hopFrom) {
		m.hopOut = 0
		return false
	}
	if now.Sub(m.hopLast) > PushGap {
		m.hopOut = 0
	}
	if out := outward(t.Link.Edge, dx, dy); out > 0 {
		m.hopOut, m.hopLast = m.hopOut+out, now
	}
	if m.hopOut < PushMin {
		return false
	}
	m.hopOut = 0
	if t.State != "ready" {
		m.hopRearm = true
		m.say(fmt.Sprintf("%s is %q, not ready", t.Link.ID, t.State))
		return false
	}
	at := t.Link.Enter(g)
	if !t.Sink.Enter(at) {
		m.hopRearm = true
		m.say(fmt.Sprintf("the link to %s didn't take the mouse", t.Link.ID))
		if r, ok := m.on.Sink.(Resumer); ok {
			r.Resume()
		}
		return false
	}
	m.goOn(t, at, now)
	return true
}

// hopBack takes the mouse from a phone to the PC id whose screen the phone lies at, at p on this PC's desktop; false:
// that PC can't take it now.
func (m *Machine) hopBack(id string, p Point) bool {
	now := m.clock.Now()
	for i := range m.targets {
		t := &m.targets[i]
		w := t.Link.World
		if t.Link.ID != id || w == nil || t.State != "ready" {
			continue
		}
		at := w.hold(FPoint{float64(p.X - w.Origin.X), float64(p.Y - w.Origin.Y)})
		if !t.Sink.Enter(at) {
			return false
		}
		m.goOn(t, at, now)
		m.hopFrom = now.Add(Cooldown)
		return true
	}
	return false
}

// goOn moves the mouse from the device it is on to t, which took it at pos: the hooks stay in, and what was held
// there is released there.
func (m *Machine) goOn(t *Target, pos FPoint, now time.Time) {
	old, held, buttons := m.on, m.held, m.buttons
	tc := *t
	m.on, m.pos, m.held, m.buttons, m.since = &tc, pos, nil, 0, now
	m.arrived()
	m.inward = tc.Link.In(pos) // (back on a PC far from this one's screens: its side towards them isn't the one just crossed)
	old.Sink.Leave(held, buttons)
	t.Sink.Move(pos, 0)
	m.log("sharemouse: the mouse went on from %s to %s (through the %s side, to (%.0f, %.0f) there)", old.Link.ID, t.Link.ID, t.Link.Edge, pos.X, pos.Y)
}

// NearNext is the phones at the screens of the PC the mouse is on whose stretch is within d pixels of it: the mouse
// may go on there next.
func (m *Machine) NearNext(d int) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.on == nil || m.on.Link.World == nil {
		return nil
	}
	w := m.on.Link.World
	p := Point{int(m.pos.X) + w.Origin.X, int(m.pos.Y) + w.Origin.Y}
	var out []string
	for _, t := range m.targets {
		if t.Link.On == m.on.Link.ID && t.Link.Near(p, d) {
			out = append(out, t.Link.ID)
		}
	}
	return out
}

// Return brings the mouse back now, for why (no-op when it is home).
func (m *Machine) Return(why string) {
	m.mu.Lock()
	defer m.unlock()
	if m.on != nil {
		m.back(why, nil, false)
	}
}

// AwayDrag says whether the left button held on device id drags files there (ok), so pushing through the side
// that leads back brings them along (DragBacker). No-op unless the mouse is on id.
func (m *Machine) AwayDrag(id string, ok bool) {
	m.mu.Lock()
	defer m.unlock()
	if m.on != nil && m.on.Link.ID == id {
		m.awayDrag = ok
	}
}

// back: every key and button still held on the device is released there, the hooks come out and the pointer
// appears at at (nil: the point matching where it was over there). drag: the left button comes home held, with the
// files it drags there (DragBacker).
func (m *Machine) back(why string, at *Point, drag bool) {
	t := m.on
	p := t.Link.Home(m.pos)
	if at != nil {
		p = *at
	}
	held, buttons := m.held, m.buttons
	now := m.clock.Now()
	stayed, inward := now.Sub(m.since).Round(time.Millisecond), int(m.inward)
	m.phase, m.on, m.held, m.buttons, m.push = Home, nil, nil, 0, nil
	m.cooldown, m.rearm = now.Add(Cooldown), at == nil
	holding := ""
	if db, ok := t.Sink.(DragBacker); drag && ok {
		db.LeaveDrag(held)
		holding = ", holding files"
	} else {
		t.Sink.Leave(held, buttons)
	}
	m.src.Release(p)
	m.log("sharemouse: the mouse came back from %s%s: %s (after %s, %d px in; it was at (%.0f, %.0f) there, last move (%d, %d), biggest (%d, %d) of %d, now at (%d, %d) here)",
		t.Link.ID, holding, why, stayed, inward, m.pos.X, m.pos.Y, m.lastMove[0], m.lastMove[1], m.bigMove[0], m.bigMove[1], m.moves, p.X, p.Y)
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
		m.back(why, nil, false)
		return
	}
	if ok, why := m.on.Sink.Alive(now); !ok {
		m.back(why, nil, false)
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
