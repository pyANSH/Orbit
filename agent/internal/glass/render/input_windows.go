// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"errors"
	"log"
	"math"
	"slices"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
)

// windowProc is every window of the shell.
func windowProc(hwnd uintptr, msg uint32, wp, lp uintptr) (r uintptr) {
	s := current.Load()
	if s != nil && s.heard != nil {
		s.heard(hwnd, msg)
	}
	if s != nil && s.rebuilding {
		if hwnd == s.ctl && s.putOff(msg, wp, lp) {
			return 1
		}
	} else if s != nil && s.ctl != 0 && s.k != nil && !s.closing {
		took := false
		was := s.beginTurn(hwnd, msg, wp)
		defer s.endTurn(was)
		s.guard(func() { r, took = s.message(hwnd, msg, wp, lp) })
		if took {
			return r
		}
	}
	r, _, _ = procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func (s *Shell) message(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	if hwnd == s.ctl {
		return s.control(msg, wp, lp)
	}
	if msg == wmMouseActivate {
		return 3, true // MA_NOACTIVATE
	}
	switch msg {
	case wmMouseMove, wmLButtonDown, wmLButtonUp, wmRButtonDown, wmRButtonUp, wmMButtonDown, wmMButtonUp, wmXButtonDown, wmXButtonUp,
		wmMouseWheel, wmMouseHWheel, wmMouseLeave, wmCaptureChanged:
	default:
		return 0, false
	}
	if hwnd == s.eat {
		if msg == wmMouseMove {
			s.watchLeave(hwnd)
		} else if msg == wmMouseLeave {
			s.stopEating()
		}
		return 0, true
	}
	for _, e := range s.edges {
		if e.hwnd == hwnd {
			s.atEdge(e, msg, wp)
			return 0, true
		}
	}
	f := s.surfaceOf(hwnd)
	if f == nil { // it was sent before the surface sank, or got another window
		if !s.wasInput(hwnd) { // nothing of a surface's: what it got is nobody else's
			return 0, false
		}
		if f, lp = s.heir(hwnd, msg, lp); f == nil {
			return 0, true
		}
	}
	if f.hovers() {
		s.atNotch(f, msg, wp, lp)
	} else {
		s.mouse(f, msg, wp, lp)
	}
	return 0, true
}

// surfaceOf is the surface on the screen that an input window belongs to, nil: none any more.
func (s *Shell) surfaceOf(hwnd uintptr) *surface {
	for _, f := range s.surfaces {
		if f.input == hwnd && f.gone == 0 {
			return f
		}
	}
	return nil
}

// wasInput says whether a window took the pointer for a surface that has sunk, or for one that has another window for it now.
func (s *Shell) wasInput(hwnd uintptr) bool {
	for _, f := range s.surfaces {
		if f.input == hwnd || f.spare.input == hwnd {
			return hwnd != 0
		}
	}
	return false
}

// heir is the surface that a message for the window of a sunk one is for now, the one under the pointer, and its lp there. nil: nobody's. That
// the pointer left a sunk one says nothing.
func (s *Shell) heir(sunk uintptr, msg uint32, lp uintptr) (*surface, uintptr) {
	if msg == wmMouseLeave || msg == wmCaptureChanged {
		return nil, 0
	}
	f := s.surfaceUnder(s.at(sunk, msg, lp))
	if f == nil && msg == wmLButtonUp { // mouse() won't hear of it, and the hidden window would keep the pointer
		procReleaseCapture.Call()
	}
	if f != nil && msg != wmMouseWheel && msg != wmMouseHWheel { // theirs are of the screen
		lp = uintptr(carried(uint32(lp), windowRect(sunk), windowRect(f.input)))
	}
	return f, lp
}

func (s *Shell) control(msg uint32, wp, lp uintptr) (uintptr, bool) {
	if (s.blind() || len(s.held) > 0) && s.hold(msg, wp, lp) { // while some wait, the next ones queue up behind them
		return 0, true
	}
	return s.answer(msg, wp, lp)
}

// answer does what a message of the control window asks for.
func (s *Shell) answer(msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case wmDo:
		for _, f := range s.waiting() { // each guarded: one that fails doesn't take the others with it, someone may wait for them
			s.guard(f)
		}
	case wmKey:
		s.answerKey(func() { s.key(core.KeyMsg(wp), uint8(lp)) })
	case wmHotkey:
		s.answerKey(s.flip)
	case wmAppBar:
		if wp == abnFull {
			s.timer(timerFull, 150*time.Millisecond) // Explorer's word is only a hint
		}
	case wmTimer: // only while Windows runs the loop, for its menu
		s.ring()
	case wmActivate:
		if wp&0xFFFF == 0 && s.keyboard { // a click elsewhere
			s.lostKeyboard()
			s.clickedElsewhere()
		}
		return 0, true
	case wmChar:
		s.char(uint16(wp))
	case wmKeyDown, wmSysKeyDown:
		return 0, s.keyDown(wp)
	case wmSysCommand:
		return 0, wp&0xFFF0 == 0xF100 // SC_KEYMENU: no menu, no beep
	case wmDisplayChange, wmDpiChanged, wmSettingChange:
		if !s.strayed() {
			s.timer(timerRebuild, 300*time.Millisecond) // they come in heaps
		}
		return 0, false
	case wmPowerBroadcast:
		if wp == 0x12 || wp == 0x7 { // awake again
			s.stale = true
			s.timer(timerRebuild, 500*time.Millisecond)
			s.hookAgain()
		}
		return 1, true
	case wmSessionChange:
		if wp == 8 { // unlocked
			s.hookAgain()
		}
	default:
		if msg == s.explorer && msg != 0 { // Explorer started again and knows nothing of us
			go func() { // it waits for an Explorer that has just begun
				on := registerBar(s.ctl)
				s.do(func() { s.barOn = on })
			}()
			s.restack()
			return 0, true
		}
		return 0, false
	}
	return 0, true
}

func (s *Shell) clickedElsewhere() {
	if !s.desk.switching && !s.peek.on { // it is the Windows taskbar that came, for the panel's button
		s.desk.closeAll()
	}
	s.update()
}

func (s *Shell) onTimer(id int) {
	switch id {
	case timerTick:
		s.minute = time.Time{}
		if s.noHotkey != "" {
			s.takeHotkey()
			s.tell(func(r *core.Report) { r.Hotkey = s.noHotkey })
		}
		select {
		case s.kick <- struct{}{}: // the clock's minute; follow asks the host too
		default:
		}
		s.update()
		s.warmAll(warmAfter)
		s.retry()
		if tray, _ := s.takeovers(); tray != nil {
			go tray.Keep() // Explorer may have shown it, and no event told
		}
	case timerLevel:
		if s.dragging { // it is held anyway, and the end of the drag looks again
			s.timer(timerLevel, holdLevelFor)
			return
		}
		s.update()
	case timerRest:
		s.rest()
	case timerInk:
		s.ink()
	case timerWarm:
		s.warm()
	case timerKeys:
		s.takeKeyboard()
	case timerCover:
		s.checkCover()
	case timerSweep:
		s.sweep()
	case timerThumbs:
		s.showThumbs()
	case timerFull:
		s.lookFront()
	case timerRebuild:
		s.lookAround()
	case timerDwell:
		s.dwelt()
	case timerTap:
		s.tapped()
	case timerAside:
		s.lookAside()
		s.settleInputs()
	case timerLeave:
		s.left()
	case timerFly:
		if n := s.node(s.hover); n != nil && n.Fly != "" && mayFly(s.set.Style, s.desk.Open) {
			s.pace.waited()
			s.desk.open(core.PanelFly, true)
			s.desk.FlyApp = n.Fly
			s.update()
		}
	case timerNumbers:
		s.lookNumbers()
	case timerPoint:
		if n := s.node(s.hover); n != nil && n.Peek {
			s.startPeek(s.pointedBox(), false)
		}
	case timerPeek:
		s.lookPeek()
	case timerSay:
		s.desk.Say = ""
		s.update()
	case timerGone:
		for _, do := range s.leaving {
			go do()
		}
		s.leaving = nil
	case timerEat:
		s.stopEating()
	case timerMake:
		s.makeMore()
	case timerFront:
		s.lookKeyboard()
	case timerClicks:
		s.lookClicks()
	case timerStrip:
		for _, f := range s.surfaces {
			if f.gone == 0 {
				s.locate(f)
			}
		}
		s.settleInputs()
	}
}

// ---- the pointer ---------------------------------------------------------------------------------------

func (s *Shell) cursor() core.Point {
	return s.logical(cursorPos())
}

// logical is a screen pixel's middle in logical px.
func (s *Shell) logical(x, y int32) core.Point {
	return middleOf(x, y, s.env.scale(), s.env.area)
}

// at is where a mouse message happened; wheel messages have screen coordinates, the others the window's.
func (s *Shell) at(hwnd uintptr, msg uint32, lp uintptr) core.Point {
	p := struct{ x, y int32 }{int32(int16(lp)), int32(int16(lp >> 16))}
	if msg != wmMouseWheel && msg != wmMouseHWheel { // theirs are of the screen
		procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&p)))
	}
	return s.logical(p.x, p.y)
}

type trackMouse struct {
	size, flags uint32
	hwnd        uintptr
	hover       uint32
}

func (s *Shell) watchLeave(h uintptr) {
	t := trackMouse{flags: 2, hwnd: h} // TME_LEAVE
	t.size = uint32(unsafe.Sizeof(t))
	procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&t)))
}

func (s *Shell) mouse(f *surface, msg uint32, wp, lp uintptr) {
	switch msg {
	case wmMouseMove, wmLButtonDown, wmLButtonUp, wmRButtonUp, wmMButtonDown, wmMButtonUp, wmMouseWheel, wmMouseHWheel:
		s.pointer = s.at(f.input, msg, lp)
		s.stirred(s.pointer)
		if s.under(s.pointer)(s.stripOf(f)) {
			if msg == wmMouseWheel || msg == wmMouseHWheel {
				s.wheelBelow(f, msg, wp)
				return
			}
			s.pointer = inward(styleEdge(s.set.Style), f.places, f.R, s.pointer)
		}
	}
	switch msg {
	case wmMouseMove:
		if s.came.still {
			s.came.moved(s.under(s.pointer)(s.came.r))
		}
		s.watchLeave(f.input)
		if f.Small && wp&0x13 == 0 && s.press == (spot{}) { // nothing is being dragged past it, and no click is under way
			s.inside, s.on = true, f.ID
			s.grow()
			return
		}
		s.inside, s.on = true, f.ID
		s.move(f)
		s.restSoon()
	case wmMouseLeave:
		s.isOff()
		s.middleAt = spot{} // let go elsewhere it is no click, and nobody tells
		s.setHover(spot{})
		s.timer(timerLeave, leaveAfter)
		s.restSoon()
	case wmLButtonDown:
		if !s.inside || s.on != f.ID { // a finger, or a click that came before any move: the pointer is on this one now
			s.watchLeave(f.input)
			s.inside, s.on = true, f.ID
		}
		s.noKeys = false // after a click Windows lets the shell take the keyboard
		s.move(f)
		s.press, s.pressAt = s.hover, clock()
		s.pressed = buttonsIn(f.places, s.press.key)
		for k := range s.pressed {
			if s.isYoung(k) {
				delete(s.pressed, k)
			}
		}
		if n := s.node(s.press); n != nil {
			procSetCapture.Call(f.input)
			if n.Drag != "" {
				s.dragging = true
				s.drag()
			} else {
				f.st.touch(s.press.key, true, true)
				s.update() // UI.Press
			}
		}
	case wmLButtonUp:
		at, dragging := s.press, s.dragging
		s.press, s.dragging = spot{}, false
		procReleaseCapture.Call()
		f.st.touch(at.key, true, false)
		if dragging {
			s.update()
			return
		}
		i := hit(f.places, s.pointer)
		if at.surface == f.ID && released(f.places, i, at.key, s.pressed) {
			p := *s.place(at)
			if f.ID == core.PanelSide { // used, so it stays when the pointer goes
				delete(s.desk.hover, f.ID)
			}
			s.update()
			if f.Small && !s.desk.In() { // a click faster than any move, or a finger
				s.desk.At = s.pointer
			}
			s.clicked = s.phys(p.r)
			s.click(p)
			s.clicked = box4{}
			if f.gone != 0 {
				s.eatSecond()
			}
		} else if j := front(f.places, s.pointer, func(n *core.Node) bool { return n.Mat != core.None }); i < 0 && j >= 0 && f.places[j].Node.Mat == core.Veil && !s.meantBelow() {
			s.desk.closeAll()
			s.update()
			s.eatSecond()
		}
	case wmCaptureChanged:
		if s.press != (spot{}) && lp != f.input {
			f.st.touch(s.press.key, s.press == s.hover, false)
			s.press, s.dragging = spot{}, false
		}
	case wmRButtonUp:
		s.menu(f)
	case wmMButtonDown:
		s.middleAt = s.pointedAt(f)
	case wmMButtonUp:
		at := s.middleAt
		if s.middleAt = (spot{}); at == s.pointedAt(f) {
			if a := middleClick(s.node(at)); a != nil {
				s.act(*a)
			}
		}
	case wmMouseWheel:
		s.wheel(f, float64(int16(wp>>16))/120)
	}
}

// move follows the pointer over a surface.
func (s *Shell) move(f *surface) {
	if s.dragging {
		s.drag()
		return
	}
	if s.press == (spot{}) {
		s.setHover(s.pointedAt(f))
	}
	// Light where the pointer is, on the glass under it.
	lit := spot{}
	i := front(f.places, s.pointer, func(n *core.Node) bool { g, _ := glassOf(n); return g.sheen })
	if i >= 0 {
		lit = spot{f.ID, f.places[i].Key}
	}
	if s.shined != lit {
		if old := s.surfaces[s.shined.surface]; old != nil {
			old.st.shine(s.shined.key, 0, 0, false)
		}
		s.shined = lit
	}
	if i >= 0 {
		r := f.places[i].r
		f.st.shine(lit.key, (s.pointer.X-r.X)*s.env.scale(), (s.pointer.Y-r.Y)*s.env.scale(), true)
	}
}

// stirred notices the first move on the style after the pointer called it from the edge. Until then nothing opens for what happens to be there:
// the pointer called the style, not that. p is where a mouse message happened.
func (s *Shell) stirred(p core.Point) {
	if !s.unstirred || math.Hypot(p.X-s.calledFrom.X, p.Y-s.calledFrom.Y) < stirNear {
		return
	}
	s.unstirred = false
	switch n := s.node(s.hover); {
	case n == nil:
	case n.Fly != "":
		s.pace.arrived()
		s.timer(timerFly, flyAfter)
	case n.Peek:
		s.timer(timerPoint, flyAfter)
	}
}

const stirNear = 3 // logical px: a hand trembles

// pointedAt is the node under the pointer. A button that has only just come up there isn't it yet.
func (s *Shell) pointedAt(f *surface) spot {
	if i := meant(f.places, hit(f.places, s.pointer), s.isYoung); i >= 0 {
		return spot{f.ID, f.places[i].Key}
	}
	return spot{}
}

func (s *Shell) isYoung(key string) bool {
	at, ok := s.young[key]
	return ok && clock()-at < youngFor
}

// rehover finds what is under a pointer that stands still, after an update may have put something else there. Windows says nothing then.
func (s *Shell) rehover() {
	if f := s.surfaces[s.family.surface]; f != nil {
		for k := range buttonsIn(f.places, s.family.key) {
			if _, known := s.young[k]; !known && !s.had[k] {
				s.young[k] = clock()
			}
		}
	}
	f := s.surfaces[s.on]
	if s.within || !s.inside || f == nil || f.gone != 0 || f.Small || f.hovers() || s.press != (spot{}) || s.dragging || s.inMenu {
		return
	}
	s.within = true
	defer func() { s.within = false }()
	s.setHover(s.pointedAt(f))
}

func (s *Shell) setHover(at spot) {
	if at == (spot{}) && s.shined != (spot{}) && !s.inside {
		if old := s.surfaces[s.shined.surface]; old != nil {
			old.st.shine(s.shined.key, 0, 0, false)
		}
		s.shined = spot{}
	}
	if at == s.hover {
		return
	}
	if old := s.surfaces[s.hover.surface]; old != nil {
		old.st.touch(s.hover.key, false, false)
	}
	s.hover = at
	if f := s.surfaces[at.surface]; f != nil {
		if at.surface != s.family.surface || !isBelow(f.places, at.key, s.family.key) {
			s.family, s.had, s.young = at, buttonsIn(f.places, at.key), map[string]time.Duration{}
		}
		f.st.touch(at.key, true, false)
	} else {
		s.family, s.had, s.young = spot{}, nil, map[string]time.Duration{}
	}
	if n := s.node(at); n != nil && n.Peek && !s.unstirred {
		s.timer(timerPoint, flyAfter)
	} else {
		s.stopTimer(timerPoint)
	}
	if n := s.node(at); n != nil && n.Fly != "" {
		wait := flyAfter
		s.pace.arrived()
		if s.desk.IsOpen(core.PanelFly) { // it is open: it follows at once
			wait = time.Millisecond
		}
		if !s.unstirred {
			s.timer(timerFly, wait)
		}
	} else {
		s.stopTimer(timerFly)
		if s.desk.IsOpen(core.PanelFly) {
			s.timer(timerLeave, leaveAfter)
		}
	}
	s.update()
}

// left closes what only the pointer held open, when it is gone.
func (s *Shell) left() {
	if s.astray || s.making != 0 { // nothing shows. shownAgain looks once more
		return
	}
	at := s.cursor()
	if h := s.windowUnder(at); h != 0 && !s.inside { // no window has told of it: it came up under a pointer that stands still
		s.isOn(h)
	}
	if !s.over(at) {
		s.inside = false
		if !s.leaves(at) {
			s.timer(timerLeave, stillFor)
			return
		}
		s.desk.leave()
		if s.mayRest() && !s.byKey { // both at once
			s.desk.Called = false
		}
		s.update()
		return
	}
	for _, p := range []string{core.PanelDock, core.PanelSide} {
		if s.desk.hover[p] && !s.holds(p, at) { // on something else of the shell
			s.desk.close(p)
			s.update()
		}
	}
	n := s.node(s.hover)
	if s.desk.hover[core.PanelFly] && (n == nil || n.Fly == "") {
		if f := s.surfaces[core.PanelFly]; f != nil && f.R.Contains(at) {
			return
		}
		s.desk.close(core.PanelFly)
		s.update()
	}
}

// stillFor is between two looks at a pointer that is between two parts of the style: no message comes from there.
const stillFor = 100 * time.Millisecond

// isOn notes that the pointer is on a window of the shell that has said nothing of it, and has Windows say when it leaves.
func (s *Shell) isOn(h uintptr) {
	s.inside, s.on = true, ""
	for _, f := range s.surfaces {
		if f.input == h && f.gone == 0 {
			s.on = f.ID
		}
	}
	if !s.isAside(h) {
		s.watchLeave(h) // says so at once when another window is over it
	}
}

// isOff notes that the pointer has left the shell.
func (s *Shell) isOff() { s.inside, s.offAt = false, clock() }

func (s *Shell) leaves(at core.Point) bool {
	return !s.callsIn() || !s.desk.Called || leaves(styleEdge(s.set.Style), s.stand, at, clock()-s.offAt)
}

// over says whether a point is on the shell. The pointer may leave one of its windows for the next, and the two
// messages come in any order.
func (s *Shell) over(p core.Point) bool { return s.windowUnder(p) != 0 }

// windowUnder is the shell's window that has a point, 0 without one: the one in front, and one that has stepped aside only
// where there is no other.
func (s *Shell) windowUnder(p core.Point) uintptr {
	if f := s.surfaceUnder(p); f != nil {
		return f.input
	}
	in := s.under(p)
	for _, e := range s.edges {
		if in(e.r) {
			return e.hwnd
		}
	}
	return 0
}

// surfaceUnder is the front-most surface that takes the pointer at p.
func (s *Shell) surfaceUnder(p core.Point) *surface {
	var all []*surface
	var layers []layer
	for _, f := range s.surfaces {
		all = append(all, f)
		layers = append(layers, layer{takes: f.blocked, order: f.Order, born: f.born, sunk: f.gone != 0, aside: f.aside})
	}
	x, y := pixelAt(p, s.env.scale(), s.env.area)
	if i := frontmost(layers, x, y); i >= 0 {
		return all[i]
	}
	return nil
}

// under gives the test whether a box of the screen has the point.
func (s *Shell) under(p core.Point) func(box4) bool {
	x, y := pixelAt(p, s.env.scale(), s.env.area)
	return func(r box4) bool { return r.has(x, y) }
}

// holds says whether the pointer there keeps a panel open that it opened: it is on the panel, on a preview over it, or
// still at the panel's edge.
func (s *Shell) holds(panel string, p core.Point) bool {
	in := s.under(p)
	if panel == core.PanelDock && s.surfaces[panel] == nil { // style B's apps are in its left tab
		panel = "bar"
	}
	for _, id := range []string{panel, core.PanelFly} {
		if f := s.surfaces[id]; f != nil && f.gone == 0 && slices.ContainsFunc(f.blocked, in) {
			return true
		}
	}
	return slices.ContainsFunc(s.edges, func(e *edge) bool { return e.Panel == panel && in(e.r) })
}

func (s *Shell) click(p place) {
	n := p.Node
	if n.Toggle != "" {
		s.toggle(n.Toggle)
	}
	if n.Click != nil {
		s.act(*n.Click)
	}
}

func (s *Shell) act(a core.Action) {
	switch a.Kind {
	case "hideShell": // never the hotkey's toggle: a toast or the dock can be clicked while the style itself is at rest
		s.appear(flipped(false, false, false, fullScreenApp(s.env.mon)))
		return
	case "showTaskbar":
		s.endPeek()
		s.desk.closeAll()
		s.update()
		if tray, _ := s.takeovers(); tray != nil {
			show := !s.trayOn.Load() // not Taskbar.Shown: that waits while Explorer is asked something
			s.trayOn.Store(show)
			go func() {
				s.turning.Lock()
				defer s.turning.Unlock()
				if err := s.show(tray, s.trayOn.Load()); err != nil {
					s.do(func() { s.notBack(err) })
				} else {
					s.do(func() {
						if now, _ := s.takeovers(); now == tray { // else it was given back meanwhile, and how that went stands there
							s.back()
						}
					})
				}
			}()
			s.trayIs(s.trayShows())
		}
		return
	case "peekTaskbar":
		s.startPeek(s.pointedBox(), true)
		return
	case "page":
		for id, f := range s.surfaces { // another list in the same place: from its top
			if s.scroll[id][pageList] != 0 {
				s.wind(f, pageList, 0)
			}
		}
		s.desk.Page = a.ID // update tells the host
		s.update()
		return
	case "month":
		if s.desk.Month += int(a.Value); a.Value == 0 {
			s.desk.Month = 0
		}
		s.update()
		return
	case "calendar":
		s.desk.Calendar, s.desk.Month = !s.desk.Calendar, 0
		s.update()
		return
	}
	from, by := s.pace.input, s.pace.by
	if from == 0 {
		from = clock()
	}
	under := s.pointedBox()
	do := func() {
		began := clock()
		err := s.opt.Host.Act(a)
		s.acted(a, from, began, clock(), by)
		if errors.Is(err, core.ErrTaskbar) {
			s.do(func() { s.startPeek(under, true) })
		} else if err != nil {
			s.refused(a.Kind, err)
		}
	}
	if a.Kind == "switch" && a.ID == "shot" { // nothing of the shell belongs into the picture
		s.desk.closeAll()
		s.desk.Called, s.byKey = false, false
		s.update()
		s.whenGone(do)
		return
	}
	if closes(a) {
		s.stopTimer(timerFly)
		if fly := s.desk.IsOpen(core.PanelFly); fly || s.desk.held() {
			if s.desk.close(core.PanelFly); s.desk.held() {
				s.desk.closeAll()
			}
			s.update()
		}
	}
	if !s.keyboard || s.wantsKeyboard() {
		go do()
		return
	}
	// The keyboard goes back first: an action may hide the window that gets it.
	s.after = append(s.after, do)
	if s.alarms.at[timerKeys] == 0 {
		s.timer(timerKeys, keysAfter)
	}
}

const pageList = "page/all" // the list of a page, in every panel

// refused shows and logs an action that failed. From any goroutine.
func (s *Shell) refused(kind string, err error) {
	log.Printf("glass: %s: %s", kind, errClass(err)) // its words may name something of the user's
	s.do(func() { s.say(sentence(err)) })
}

func (s *Shell) say(what string) {
	s.desk.Say = what
	s.timer(timerSay, sayFor)
	s.update()
}

// whenGone runs do when no panel is on the screen any more: two frames after the last has faded.
func (s *Shell) whenGone(do func()) {
	wait := time.Duration(0)
	for _, f := range s.surfaces {
		if f.gone != 0 {
			wait = max(wait, f.gone-clock())
		}
	}
	s.leaving = append(s.leaving, do)
	s.timer(timerGone, wait+34*time.Millisecond)
}

// actNow starts the actions that waited for the keyboard to be given back.
func (s *Shell) actNow() {
	for _, do := range s.after {
		go do()
	}
	s.after = nil
}

// lock takes s.mu on the UI thread, and books the wait for it.
func (s *Shell) lock() {
	if s.mu.TryLock() {
		return
	}
	defer s.pace.Enter(s.pace.Enter(core.PhaseLock))
	s.mu.Lock()
}

func (s *Shell) toggle(panel string) {
	s.came = came{}
	s.strayed() // then it opens when that is settled
	s.desk.toggle(panel)
	if s.full && s.desk.IsOpen(panel) { // asked for by name: over a full-screen app too
		s.full, s.visit = false, true
	}
	s.tell(func(r *core.Report) { r.Hidden = s.full || s.desk.Hidden })
	s.update()
}

func (s *Shell) hide(on bool) {
	if on {
		s.putAway()
	}
	s.desk.Hidden = on
	s.tell(func(r *core.Report) { r.Hidden = on || s.full })
	s.update()
}

// flips says of the hotkey whether it is for the hub, and whether what it brings is away.
func (s *Shell) flips(d *desk) (hub, away bool) {
	// Style D has nothing at rest to go back to when its bead is hidden too: then the hotkey is for the hub.
	hub = !s.hasNotch() && s.set.Rest.Form(false, false) == core.FormNone
	return hub, s.hasNotch() && s.set.Rest.Form(d.In(), s.covered) != core.FormFull || hub && !d.IsOpen(core.PanelHub)
}

// flip is the hotkey.
func (s *Shell) flip() {
	hub, away := s.flips(&s.desk)
	mon := s.env.mon
	if s.strayed() { // it comes when that is settled
		mon = s.readGeo().mon
	}
	front := fullScreenApp(mon)
	if hidden, full := flipped(s.desk.Hidden, s.full, away, front); hidden || full {
		s.appear(hidden, full)
		return
	}
	s.desk.Called, s.byKey, s.visit = true, true, front
	if hub {
		s.desk.open(core.PanelHub, false)
	}
	s.appear(false, false)
}

// appear hides the shell, because the user wants it (hidden) or for the full-screen app in front (full), or shows it.
func (s *Shell) appear(hidden, full bool) {
	s.desk.Hidden, s.full = hidden, full
	gone := hidden || full
	if gone {
		s.visit = false
		s.putAway()
	}
	s.tell(func(r *core.Report) { r.Hidden = gone })
	s.update()
}

// putAway closes what is open, for the shell is going. A pointer that rests at an edge hasn't touched it: it has to leave
// first.
func (s *Shell) putAway() {
	s.endPeek()
	s.endNumbers()
	s.stopTimer(timerTap)
	s.desk.closeAll()
	s.desk.Called, s.byKey = false, false
	under := s.under(s.cursor())
	for _, e := range s.edges {
		e.rested = e.rested || under(e.r)
	}
	s.timer(timerAside, asideFor)
}

// drag puts the slider under the pointer.
func (s *Shell) drag() {
	p := s.place(s.press)
	if p == nil || p.Node.Drag == "" || p.r.W <= 0 {
		return
	}
	s.setLevel(p.Node.Drag, (s.pointer.X-p.r.X)/p.r.W)
}

func (s *Shell) setLevel(name string, v float64) {
	v = clamp01(v)
	s.level[name] = heldLevel{v, time.Now().Add(holdLevelFor)}
	// What the PC says by then counts again, though it may say nothing new: it took the value it can, and has told so already.
	s.timer(timerLevel, holdLevelFor+time.Millisecond)
	a := core.Action{Kind: name, Value: v}
	select {
	case <-s.levels: // an older one nobody took yet
	default:
	}
	select {
	case s.levels <- a:
	default:
	}
	s.update()
}

func (s *Shell) wheel(f *surface, notches float64) {
	if i := front(f.places, s.pointer, func(n *core.Node) bool { return n.Drag != "" || n.Scroll }); i >= 0 {
		p := f.places[i]
		if p.Node.Drag != "" {
			st := s.now()
			l := st.Volume
			if p.Node.Drag == "bright" {
				l = st.Bright
			}
			if v, ok := turned(l, notches); ok {
				s.setLevel(p.Node.Drag, v)
			}
			return
		}
		if s.wind(f, p.Key, math.Max(0, math.Min(scrollEnd(p.Node), s.scroll[f.ID][p.Key]-notches*64))) {
			s.move(f)
		}
		return
	}
	if turnsVolume(f.ID, f.places, s.pointer) {
		if v, ok := turned(s.now().Volume, notches); ok {
			s.desk.Say = volumeLine(v) // setLevel shows it: one frame for both
			s.timer(timerSay, sayFor)
			s.setLevel("volume", v)
		}
	}
}

// wind scrolls a list to y.
func (s *Shell) wind(f *surface, list string, y float64) bool {
	m := s.scroll[f.ID]
	if m == nil {
		m = map[string]float64{}
		s.scroll[f.ID] = m
	}
	if y == m[list] {
		return false
	}
	m[list] = y
	f.st.scrollTo(list, y)
	s.locate(f)
	s.dropThumbs(f)
	s.thumbsSoon()
	return true
}

// showPicked brings the keyboard's selection into sight.
func (s *Shell) showPicked() {
	for _, f := range s.surfaces {
		if f.gone != 0 {
			continue
		}
		for _, p := range f.places {
			if p.Node.Pick == s.desk.Sel+1 {
				if list, y, move := reveal(f.places, p.Key, s.scroll[f.ID]); move {
					s.wind(f, list, y)
				}
				return
			}
		}
	}
}

// atEdge waits a moment at a hot edge: passing it opens nothing, nor does a click there.
func (s *Shell) atEdge(e *edge, msg uint32, wp uintptr) {
	switch msg {
	case wmMouseMove:
		if s.edge != e && !e.rested && wp&0x13 == 0 {
			s.watchClicks()
		}
		if clicked, _ := s.stepAside(e.hwnd, &e.aside); clicked {
			s.edge, e.rested = nil, true
		}
		if wp&0x13 != 0 { // a button is down: something is being dragged
			return
		}
		s.inside, s.on = true, ""
		if s.edge != e && !e.rested {
			s.pace.arrived()
			s.edge = e
			if e.Panel == "" {
				s.dwellAt(s.spotAt(s.cursor()))
				s.lookRested()
			} else {
				s.timer(timerDwell, waitAt(s.set.Style, e.Panel, false, s.passes(e.Edge.Edge, e.r)))
			}
		}
		s.restSoon()
	case wmMouseLeave:
		s.leftEdge(e)
	case wmLButtonUp:
		if e.rested { // the end of a click, whose start was passed on
			return
		}
		// What was dragged here is let go.
		s.stepAside(e.hwnd, &e.aside)
		s.inside, s.on, s.edge = true, "", e
		s.edgeHeld()
	default:
		if !presses(msg) {
			return
		}
		s.stepAside(e.hwnd, &e.aside)
		s.stopTimer(timerDwell)
		s.edge, e.rested = nil, true
		passOn(msg, wp)
	}
}

// notchAt is the notch under a point.
func (s *Shell) notchAt(p core.Point) *surface {
	for _, f := range s.surfaces {
		if i := hit(f.places, p); f.gone == 0 && i >= 0 && f.places[i].Node.Call {
			return f
		}
	}
	return nil
}

func (s *Shell) edgeHeld() {
	e := s.edge
	if e == nil {
		return
	}
	if s.desk.Hidden && (e.Panel != "" || !s.hasNotch()) {
		s.hide(false)
	}
	if e.Panel == "" {
		s.callIn(false)
	}
	if e.Panel == core.PanelHub && !s.desk.IsOpen(e.Panel) {
		x, y := cursorPos() // not the whole edge: a click further along it is one on the veil
		s.openUnder(e.Panel, box4{x, y, x + 1, y + 1})
	} else if e.Panel != "" && !s.desk.IsOpen(e.Panel) {
		s.desk.open(e.Panel, true) // nobody clicked: it goes with the pointer and leaves the keyboard where it is
		s.update()
	}
}

// ---- the keyboard --------------------------------------------------------------------------------------

// grabKeyboard takes the keyboard while a panel is open that someone opened on purpose, and gives it back. Both after the first frame:
// making a window the active one takes Windows longer than all that the frame needs.
func (s *Shell) grabKeyboard() {
	want := s.wantsKeyboard()
	s.noKeys = s.noKeys && want && !s.byKeys
	switch {
	case want == s.keyboard:
		s.stopTimer(timerKeys)
		s.actNow() // a panel is open again: the keyboard stays
	case want && s.noKeys:
	case want:
		s.timerBy(timerKeys, keysWait(s.byKeys, s.desk.Open))
	default:
		s.timerBy(timerKeys, keysAfter)
	}
}

// answerKey does what a key asks for. The frame goes to the compositor by a message that this thread gets after the turn, so a short wait for the
// keyboard is counted from the turn's end: that message is first.
func (s *Shell) answerKey(do func()) {
	s.byKeys = true
	defer func() { s.byKeys = false }()
	if do(); s.alarms.at[timerKeys] != 0 && s.wantsKeyboard() && keysWait(true, s.desk.Open) == keysSoon {
		s.timer(timerKeys, keysSoon)
	}
}

func (s *Shell) wantsKeyboard() bool {
	d, full := s.desk, s.full
	if len(s.held) > 0 {
		d, full = s.soon()
	}
	return d.held() && !d.switching && !s.peek.on && s.returning == 0 && !d.Hidden && !full && s.measuring == 0
}

func (s *Shell) takeKeyboard() {
	defer s.actNow()
	want := s.wantsKeyboard()
	if !want {
		s.giveBack()
	} else if !s.keyboard {
		s.before = uintptr(windows.GetForegroundWindow())
		s.keyboard = true
		defer s.pace.Enter(s.pace.Enter(core.PhaseKeyboard))
		if !toFront(s.ctl) {
			s.timer(timerFront, frontAgain)
		}
	}
}

// lookKeyboard is the second try, when Windows left another window in front at the first. Refused again, the shell doesn't believe that it has
// the keyboard: an action doesn't wait for it to be given back then.
func (s *Shell) lookKeyboard() {
	if !s.keyboard {
		return
	}
	defer s.pace.Enter(s.pace.Enter(core.PhaseKeyboard))
	if toFront(s.ctl) {
		return
	}
	s.lostKeyboard()
	s.before, s.noKeys = 0, true
	s.actNow()
}

// lostKeyboard: another window has it now.
func (s *Shell) lostKeyboard() {
	s.keyboard = false
	s.stopTimer(timerFront)
	procShowWindow.Call(s.ctl, 0)
}

func (s *Shell) giveBack() {
	defer s.actNow()
	if !s.keyboard {
		return
	}
	s.keyboard = false
	s.stopTimer(timerFront)
	defer s.pace.Enter(s.pace.Enter(core.PhaseKeyboard))
	if s.before != 0 && uintptr(windows.GetForegroundWindow()) == s.ctl {
		ok, _, _ := procIsWindow.Call(s.before)
		if small, _, _ := procIsIconic.Call(s.before); ok != 0 && small == 0 { // else Windows takes the next one, as ctl goes
			procSetForegroundWindow.Call(s.before)
		}
	}
	s.before = 0
	procShowWindow.Call(s.ctl, 0)
}

func (s *Shell) visiblePlaces() [][]place {
	var out [][]place
	for _, f := range s.surfaces {
		if f.gone == 0 {
			out = append(out, f.places)
		}
	}
	return out
}

func (s *Shell) typing() bool {
	for _, f := range s.surfaces {
		if f.gone == 0 && f.Focus {
			return true
		}
	}
	return false
}

func (s *Shell) char(c uint16) {
	r := rune(c)
	switch {
	case utf16.IsSurrogate(r) && c < 0xDC00:
		s.high = c
		return
	case utf16.IsSurrogate(r):
		r = utf16.DecodeRune(rune(s.high), r)
	}
	if r == '\r' || r == 0x1B || r == '\t' || !s.typing() {
		return
	}
	was := s.desk.Query
	if s.desk.typed(r); s.desk.Query != was {
		s.search()
		s.update()
	}
}

// search asks the host off this thread; answers to an older question are dropped.
func (s *Shell) search() {
	q := s.desk.Query
	s.resultsOf = q
	if q == "" {
		s.results = nil
		return
	}
	go func() {
		rs := s.opt.Host.Search(q)
		s.do(func() {
			if s.resultsOf == q {
				s.results = rs
				s.update()
			}
		})
	}()
}

func (s *Shell) keyDown(vk uintptr) bool {
	ps := picks(s.visiblePlaces(), false)
	switch vk {
	case 0x1B: // Esc
		if s.desk.Query != "" {
			s.desk.Query, s.desk.Sel, s.results, s.resultsOf = "", 0, nil, ""
		} else {
			s.desk.closeAll()
		}
	case 0x0D: // Enter
		for _, p := range ps {
			if p.Node.Pick == s.desk.Sel+1 {
				s.click(p)
				return true
			}
		}
		if s.desk.Query != "" {
			s.act(core.Action{Kind: "ask", Arg: s.desk.Query})
		}
	case 0x26:
		s.desk.row(ps, -1)
	case 0x28:
		s.desk.row(ps, 1)
	case 0x25:
		s.desk.step(ps, -1)
	case 0x27, 0x09:
		s.desk.step(ps, 1)
	default:
		return false
	}
	s.update()
	s.showPicked()
	return true
}

// hookAgain installs the keyboard hook again, if there is one: when the PC was asleep or locked Windows may have dropped it.
func (s *Shell) hookAgain() {
	_, keys := s.takeovers()
	s.again(keys)
}

// key is what the takeover's hook decided; arg is an app's place in the dock, from 1.
func (s *Shell) key(m core.KeyMsg, arg uint8) {
	windowsOnly := func() []place { return picks(s.visiblePlaces(), true) }
	switch m {
	case core.KeyHook:
		s.tell(func(r *core.Report) {
			if r.Keys = ""; arg == 0 {
				r.Keys = "glass: Windows refuses to install the keyboard hook again"
			}
		})
	case core.KeyWinDown:
		s.numbers.down()
		s.timer(timerNumbers, numbersAfter)
	case core.KeyWinOver:
		s.endNumbers()
	case core.KeyActions, core.KeyNotices, core.KeyOverview:
		s.endNumbers()
		s.toggle(core.KeyPanel(s.set.Style, m))
	case core.KeyApp, core.KeyAppNew:
		apps, how := core.DockApps(s.now()), ""
		if m == core.KeyAppNew {
			how = "new"
		}
		if arg > 0 && int(arg) <= len(apps) {
			s.act(core.Action{Kind: "app", ID: apps[arg-1].ID, Arg: how})
		}
	case core.KeyToggle:
		opens := s.numbers.tap()
		s.endNumbers()
		if !opens { // it was held to see the numbers
			return
		}
		s.toggle(s.winPanel())
	case core.KeyNext, core.KeyPrev:
		n := 1
		if m == core.KeyPrev {
			n = -1
		}
		if !s.desk.switching {
			s.desk.open(core.PanelHub, false)
			s.desk.switching = true
			s.update()
			s.desk.from(windowsOnly(), s.now().Active)
		}
		s.desk.step(windowsOnly(), n)
		s.update()
	case core.KeySwitch:
		if !s.desk.switching {
			return
		}
		for _, p := range windowsOnly() {
			if p.Node.Pick == s.desk.Sel+1 {
				s.desk.closeAll()
				s.update()
				s.act(*p.Node.Click)
				return
			}
		}
		s.desk.closeAll()
		s.update()
	case core.KeyCancel:
		if s.desk.switching {
			s.desk.closeAll()
			s.update()
		}
	}
}

// winPanel is what a lone Win opens.
func (s *Shell) winPanel() string {
	if s.set.Style == core.Hub {
		return core.PanelHub
	}
	return core.PanelLauncher
}

// ---- the menu ------------------------------------------------------------------------------------------

// menu is a right click on a surface.
func (s *Shell) menu(f *surface) {
	var n *core.Node
	if i := hit(f.places, s.pointer); i >= 0 {
		n = f.places[i].Node
	}
	items, do := s.menuItems(n)
	if do != nil {
		s.act(*do)
		return
	}
	if i := s.pick(items); i >= 0 {
		s.act(items[i].act)
	}
}

func (s *Shell) menuItems(n *core.Node) ([]menuItem, *core.Action) {
	tray, _ := s.takeovers()
	// trayGone and not Taskbar.Shown: that one can wait for Explorer.
	return menuFor(n, s.now().Apps, tray != nil, tray != nil && !s.trayGone)
}

// pick shows a menu at the pointer and says which entry was taken, -1 for none.
func (s *Shell) pick(items []menuItem) int {
	m, _, _ := procCreatePopupMenu.Call()
	if m == 0 {
		return -1
	}
	defer procDestroyMenu.Call(m)
	s.inMenu = true
	procSetTimer.Call(s.ctl, 1, 15, 0) // Windows' own loop knows nothing of ours
	defer procKillTimer.Call(s.ctl, 1)
	defer s.pace.Enter(s.pace.Enter(core.PhaseIdle))
	defer func() { s.inMenu = false; s.restSoon() }()
	for i, it := range items {
		flags := uintptr(0)
		if it.text == "" {
			flags = 0x800 // separator
		} else if it.checked {
			flags = 0x8
		}
		procAppendMenuW.Call(m, flags, uintptr(i+1), uintptr(unsafe.Pointer(wide(it.text))))
	}
	x, y := cursorPos()
	// The owner has to be in front, or the menu doesn't close at a click elsewhere.
	had, before := s.keyboard, uintptr(windows.GetForegroundWindow())
	takeForeground(s.ctl)
	picked, _, _ := procTrackPopupMenuEx.Call(m, 0x100|0x2, uintptr(x), uintptr(y), s.ctl, 0) // return the command
	if !had {
		if uintptr(windows.GetForegroundWindow()) == s.ctl && before != 0 {
			procSetForegroundWindow.Call(before)
		}
		procShowWindow.Call(s.ctl, 0)
	}
	return int(picked) - 1
}
