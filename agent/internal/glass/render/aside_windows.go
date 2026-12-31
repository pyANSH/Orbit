// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"slices"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
)

// The hot edges, the notch and style D's bead are there to be pointed at and nothing more: clicks and the wheel belong to the window
// under them, a maximised browser's tabs for one. So their window steps aside as soon as it has noticed the pointer, and
// comes back when that has left. Nobody says when it does, so it is looked for, only for as long as it is there.

const (
	wmRButtonDown = 0x0204
	wmMButtonDown = 0x0207
	wmMButtonUp   = 0x0208
	wmXButtonDown = 0x020B
	wmXButtonUp   = 0x020C
	wmMouseHWheel = 0x020E

	asideFor = 50 * time.Millisecond // between two looks whether the pointer has left
)

var (
	procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
)

// hovers says that a surface is only there to be pointed at.
func (f *surface) hovers() bool { return f.Root != nil && f.Root.Call }

// stepAside takes an input window out of the pointer's way. A click that came while this thread was busy waits in its queue
// already and would be lost with the window: it is passed on. true: there was one.
func (s *Shell) stepAside(h uintptr, aside *bool) (clicked bool) {
	s.timer(timerAside, asideFor)
	if *aside {
		return false
	}
	*aside = true
	var waiting []winMsg
	for m := (winMsg{}); ; {
		const removeInput = 1 | 0x407<<16 // PM_REMOVE, PM_QS_INPUT
		if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), h, wmLButtonDown, wmMouseHWheel, removeInput); r == 0 {
			break
		}
		waiting = append(waiting, m)
	}
	procShowWindow.Call(h, 0)
	for _, m := range waiting {
		if presses(m.message) {
			passOn(m.message, m.wparam)
			clicked = true
		}
	}
	return clicked
}

func (s *Shell) isAside(h uintptr) bool {
	for _, f := range s.surfaces {
		if f.input == h {
			return f.aside
		}
	}
	return slices.ContainsFunc(s.edges, func(e *edge) bool { return e.hwnd == h && e.aside })
}

// lookAside brings back what the pointer has left.
func (s *Shell) lookAside() {
	in, on, still, waits := s.under(s.cursor()), "", false, false
	for _, e := range s.edges {
		if e.aside && in(e.r) {
			still = true
		} else if e.aside {
			e.aside = false
			procShowWindow.Call(e.hwnd, 4)
			s.leftEdge(e)
		} else if e.rested && in(e.r) {
			waits = true
		} else { // it may have left before the edge's window was there to be told
			e.rested = false
		}
	}
	for _, f := range s.surfaces {
		if f.aside && !f.hovers() { // it let the wheel through
			f.aside = false
			procShowWindow.Call(f.input, 4)
			continue
		}
		if (f.aside || f.rested) && slices.ContainsFunc(f.blocked, in) {
			on, still = f.ID, true
			if f.rested && f.aside && !buttons(0x8000) { // after a click that went through: the next one may call the hub
				f.aside = false
				procShowWindow.Call(f.input, 4)
			}
			continue
		}
		if f.aside {
			procShowWindow.Call(f.input, 4)
		}
		if f.aside || f.rested {
			f.aside, f.rested = false, false
			s.leftNotch(f)
		}
	}
	if waits {
		s.timer(timerAside, asideFor)
	}
	if !still {
		return
	}
	if !s.inside { // from one of them to the other
		s.inside, s.on = true, on
		s.restSoon()
	}
	s.timer(timerAside, asideFor)
}

// atNotch is the pointer on the notch: the style comes at once. A finger has no other way to call it than a tap. Style D's
// bead waits a moment as the edge below it does: the hub covers the screen, and the way to the edge leads over the bead.
func (s *Shell) atNotch(f *surface, msg uint32, wp, lp uintptr) {
	switch msg {
	case wmMouseMove:
		s.pointer = s.at(f.input, msg, lp)
		if !f.rested { // the next click on it calls the hub again, and only this window can tell
			s.stepAside(f.input, &f.aside)
		}
		s.inside, s.on = true, f.ID
		s.move(f)
		s.restSoon()
		if wp&0x13 == 0 && !f.rested { // nothing is being dragged past it
			s.called(f, false)
		}
	case wmMouseLeave:
		s.leftNotch(f)
	default:
		if !presses(msg) {
			return
		}
		s.stepAside(f.input, &f.aside)
		passOn(msg, wp)
		if msg == wmLButtonDown {
			s.inside, s.on, f.rested = true, f.ID, false
			s.called(f, true)
		}
	}
}

// called is the pointer on the notch or the bead. Where another screen begins behind the notch the pointer may only be passing, so it has to
// stay a moment; tap: that was a click.
func (s *Shell) called(f *surface, tap bool) {
	s.pace.arrived()
	// Also after a click on the bead: the hub would catch what is passed on. And not dwellPassing at the notch: who points at those few px
	// means them, or is through them sooner.
	if s.hasNotch() {
		if tap || len(f.blocked) == 0 || !s.passes(styleEdge(s.set.Style), f.blocked[0]) {
			s.callIn(false)
			return
		}
	}
	s.edge = nil // it came from there
	s.watchClicks()
	s.timer(timerDwell, dwellAtBead)
}

// passes says whether another screen begins behind an edge, at r of it.
func (s *Shell) passes(edge string, r box4) bool {
	for _, p := range beyond(edge, r, s.env.mon) {
		if monitorAt(p[0], p[1]) {
			return true
		}
	}
	return false
}

// atCallingNotch says whether the pointer is on the notch of a style that hasn't come in.
func (s *Shell) atCallingNotch() bool {
	in := s.under(s.cursor())
	for _, f := range s.surfaces {
		if f.gone == 0 && f.hovers() && s.hasNotch() && !s.desk.Called && slices.ContainsFunc(f.blocked, in) {
			return true
		}
	}
	return false
}

// atBead says whether the pointer is on style D's bead, and didn't just stay there.
func (s *Shell) atBead() bool {
	in := s.under(s.cursor())
	for _, f := range s.surfaces {
		if f.gone == 0 && f.hovers() && !f.rested && !s.hasNotch() && slices.ContainsFunc(f.blocked, in) {
			return true
		}
	}
	return false
}

func (s *Shell) leftNotch(f *surface) {
	if s.on == f.ID {
		s.isOff()
	}
	if s.hover.surface == f.ID {
		s.setHover(spot{})
	}
	s.timer(timerLeave, leaveAfter)
	s.restSoon()
}

func (s *Shell) leftEdge(e *edge) {
	e.rested = false
	if s.edge == e {
		s.edge = nil
		s.stopTimer(timerDwell)
	}
	if s.on == "" {
		s.isOff()
	}
	s.timer(timerLeave, leaveAfter)
	s.restSoon()
}

// dwelt is the end of the moment at a hot edge or the bead. Who clicked meanwhile at the edge meant the window there; the
// bead can be seen, and a click on it calls the hub too.
func (s *Shell) dwelt() {
	s.pace.waited()
	if s.atBead() {
		if s.pressedNow() { // not in the middle of a click or a drag, nor right after one: a second or the wheel may follow for the window below
			s.timer(timerDwell, dwellAtBead)
			return
		}
		if n := s.windowUnder(s.cursor()); n != 0 {
			s.openUnder(core.PanelHub, s.boxOf(n))
		}
		return
	}
	e := s.edge
	if e == nil || !s.under(s.cursor())(e.r) {
		if s.atCallingNotch() {
			if s.pressedNow() {
				s.timer(timerDwell, dwellPassing)
				return
			}
			s.callIn(false)
		}
		return
	}
	if s.pressedNow() {
		s.edge, e.rested = nil, true
		return
	}
	s.edgeHeld()
}

// came is where the hub opened because the pointer rested there. It covers the screen, that place too: a click there was
// meant for the bead or the edge, not for the veil that took its place.
type came struct {
	r     box4
	at    time.Duration
	still bool // the pointer hasn't left it
}

const (
	cameFor  = 500 * time.Millisecond // a hand trembles: for so long after the opening leaving it doesn't count
	cameNear = 8                      // logical px around it
)

// openUnder opens a panel for a pointer that rests in a box.
func (s *Shell) openUnder(panel string, r box4) {
	d := int32(s.px(cameNear))
	s.came = came{box4{r.l - d, r.t - d, r.r + d, r.b + d}, clock(), true}
	s.desk.open(panel, false)
	s.update()
}

// meantBelow says whether a click on the veil now was meant for what the hub came from.
func (s *Shell) meantBelow() bool {
	return s.came.still && s.under(s.pointer)(s.came.r)
}

// moved notices when the pointer leaves the place the hub came from.
func (c *came) moved(in bool) {
	if !in && clock()-c.at > cameFor {
		c.still = false
	}
}

// boxOf is the part of the screen where one of the hot edges, the notch or the bead takes the pointer.
func (s *Shell) boxOf(h uintptr) (r box4) {
	for _, f := range s.surfaces {
		if f.input == h && len(f.blocked) > 0 {
			return f.blocked[0]
		}
	}
	for _, e := range s.edges {
		if e.hwnd == h {
			return e.r
		}
	}
	return r
}

// clickEvery is between two looks at the mouse buttons while the pointer waits at an edge, the notch or the bead. Whether a button was down
// since the last look is told to one program only, whichever asks first, and a wallpaper that follows the mouse asks all the time. So the look
// has to catch the button down: a click lasts some 60 ms. A tap shorter than this can be missed.
const clickEvery = 10 * time.Millisecond

// watchClicks forgets the clicks so far and looks for the next ones as long as timerDwell runs.
func (s *Shell) watchClicks() {
	s.pressedNow()
	s.timer(timerClicks, clickEvery)
}

func (s *Shell) lookClicks() {
	if s.alarms.at[timerDwell] == 0 { // the wait is over
		return
	}
	s.sawClick = buttons(0x8001) || s.sawClick
	s.timer(timerClicks, clickEvery)
}

// pressedNow says whether a mouse button is down or was since the last call or watchClicks.
func (s *Shell) pressedNow() bool {
	was := s.sawClick
	s.sawClick = false
	return buttons(0x8001) || was
}

func buttons(state uintptr) (on bool) {
	for _, vk := range []uintptr{1, 2, 4, 5, 6} {
		r, _, _ := procGetAsyncKeyState.Call(vk)
		on = on || r&state != 0
	}
	return on
}

// presses says that a message is input for the window below. The end of a click isn't: once the window has stepped aside,
// Windows gives it to that window itself.
func presses(msg uint32) bool {
	switch msg {
	case wmLButtonDown, wmRButtonDown, wmMButtonDown, wmXButtonDown, wmMouseWheel, wmMouseHWheel:
		return true
	}
	return false
}

// passOn sends what a window got before it could step aside once more, now that it has: a tap, or a click faster than
// this thread.
func passOn(msg uint32, wp uintptr) {
	high := uint32(wp>>16) & 0xFFFF
	type button struct{ down, up uint32 }
	left, right := button{0x2, 0x4}, button{0x8, 0x10}
	if swapped, _, _ := procGetSystemMetrics.Call(23); swapped != 0 { // both calls below mean the real buttons
		left, right = right, left
	}
	var b button
	switch msg {
	case wmMouseWheel:
		sendMouse(0x800, uint32(int32(int16(high))))
		return
	case wmMouseHWheel:
		sendMouse(0x1000, uint32(int32(int16(high))))
		return
	case wmLButtonDown:
		b = left
	case wmRButtonDown:
		b = right
	case wmMButtonDown:
		b = button{0x20, 0x40}
	case wmXButtonDown:
		b = button{0x80, 0x100}
	default:
		return
	}
	if msg != wmXButtonDown {
		high = 0
	}
	// Always with its end, also while the button seems to be held. It may be let go in this very moment: that would reach Windows before
	// this press does, and the button would stay down for good. Only a drag that begins here isn't passed on.
	sendMouse(b.down, high)
	sendMouse(b.up, high)
}

func sendMouse(flags, data uint32) {
	in := struct {
		kind, _     uint32
		x, y        int32
		data, flags uint32
		time, _     uint32
		extra       uintptr
	}{data: data, flags: flags}
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

// ---- over a full-screen app ----------------------------------------------------------------------------

// endVisit hides the shell again when what was called over a full-screen app is no longer used: nothing else would, for
// the app was in front all the time.
func (s *Shell) endVisit() {
	if !s.visit || s.desk.Called || len(s.desk.Open) > 0 || s.keyboard {
		return
	}
	s.visit = false
	if !fullScreenApp(s.env.mon) {
		return
	}
	s.full = true
	s.putAway()
	s.tell(func(r *core.Report) { r.Hidden = true })
}
