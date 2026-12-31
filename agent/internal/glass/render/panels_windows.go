// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"math"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
)

// What the shell does with Windows for the rules in rules.go and geometry.go.

var (
	procFindWindowExW   = user32.NewProc("FindWindowExW")
	procDoubleClickTime = user32.NewProc("GetDoubleClickTime")
)

// ---- Win is held ---------------------------------------------------------------------------------------

// WinHeld asks Windows whether a Win key is down now. A variable for the tests and cmd/orbit-shell, which press no key.
var WinHeld = func() bool {
	for _, vk := range []uintptr{0x5B, 0x5C} {
		if r, _, _ := procGetAsyncKeyState.Call(vk); r&0x8000 != 0 {
			return true
		}
	}
	return false
}

func (s *Shell) lookNumbers() {
	if s.numbers.look(WinHeld(), !s.full && !s.desk.Hidden && !fullScreenApp(s.env.mon)) {
		s.timer(timerNumbers, numbersLook)
	}
	s.showNumbers()
}

func (s *Shell) endNumbers() {
	s.numbers.over()
	s.stopTimer(timerNumbers)
	s.showNumbers()
}

func (s *Shell) showNumbers() {
	if s.desk.Numbers == s.numbers.on {
		return
	}
	if s.desk.Numbers = s.numbers.on; !s.desk.Numbers && s.inside && s.hasNotch() { // the pointer is on it already: that keeps it
		s.desk.Called = true
	}
	s.update()
}

// ---- a look at the Windows taskbar ----------------------------------------------------------------------

// startPeek shows the Windows taskbar for as long as the pointer is at from, or on the taskbar. asked: someone clicked for it.
func (s *Shell) startPeek(from box4, asked bool) {
	tray, _ := s.takeovers()
	if tray == nil || !s.trayGone {
		if asked {
			s.say("The Windows taskbar is on the screen already")
		}
		return
	}
	if s.peek.on || s.full {
		return
	}
	s.peek.begin(from, clock())
	if s.peekBar = barStrip(s.env.mon, taskbarBox()); s.peekBar.empty() {
		s.peekBar = s.env.mon
		s.peekBar.t = s.env.mon.b - int32(s.px(48))
	}
	s.giveBack() // before the taskbar takes it: the window in front then is the one that gets it back after the peek
	s.turnTray(tray)
	s.update() // what lies over the taskbar goes
	s.timer(timerPeek, peekLook)
}

// lookPeek asks off this thread what the pointer is on: that looks at another program.
func (s *Shell) lookPeek() {
	if !s.peek.on {
		return
	}
	tray, _ := s.takeovers()
	x, y := cursorPos()
	go func() {
		has := s.trayHas(tray, x, y)
		s.do(func() {
			if !s.peek.on {
				return
			}
			if s.peek.look(x, y, s.peekBar, has, clock()) {
				s.timer(timerPeek, peekLook)
				return
			}
			s.endPeek()
		})
	}()
}

func (s *Shell) endPeek() {
	if s.peek == (peeker{}) {
		return
	}
	s.peek = peeker{}
	s.stopTimer(timerPeek)
	tray, _ := s.takeovers()
	s.turnTray(tray)
	if !s.over(s.cursor()) { // the panel with the button: nobody is there any more
		s.desk.closeAll()
	}
	s.update()
}

// turnTray shows or hides the taskbar off this thread, for Explorer may take its time. What counts is what is wanted when
// it is this one's turn.
func (s *Shell) turnTray(tray *core.Taskbar) {
	s.peekOn.Store(s.peek.on)
	ends := !s.peek.on
	if ends {
		s.returning++
	}
	go func() {
		s.turning.Lock()
		s.turn(tray, s.peekOn.Load())
		s.turning.Unlock()
		if ends {
			s.do(func() { s.returning--; s.grabKeyboard() })
		}
	}()
}

// taskbarBox is the main taskbar's window, wherever it is now.
func taskbarBox() box4 {
	h, _, _ := procFindWindowExW.Call(0, 0, uintptr(unsafe.Pointer(wide("Shell_TrayWnd"))), 0)
	if h == 0 {
		return box4{}
	}
	return windowRect(h)
}

// pointedBox is what the pointer is on: the node, or a few px around it. In a click it is the node that was clicked, also when Windows said
// meanwhile that the pointer has left it.
func (s *Shell) pointedBox() box4 {
	if !s.clicked.empty() {
		return s.clicked
	}
	if p := s.place(s.hover); p != nil {
		return s.phys(p.r)
	}
	return s.nearTo(cursorPos())
}

// nearTo is a small box around a pixel: a hand trembles.
func (s *Shell) nearTo(x, y int32) box4 {
	d := int32(math.Ceil(s.px(8)))
	return box4{x - d, y - d, x + d + 1, y + d + 1}
}

func (s *Shell) logicalBox(b box4) core.Rect {
	k, a := s.env.scale(), s.env.area
	return core.Rect{X: float64(b.l-a.l) / k, Y: float64(b.t-a.t) / k, W: float64(b.r-b.l) / k, H: float64(b.b-b.t) / k}
}

// ---- a double click -------------------------------------------------------------------------------------

// eatSecond keeps the second half of a double click from the window below: the click before it closed the panel that was there. A small
// window of ours stands around the pointer for as long as that half can come. It is no part of the shell: nothing stays open for it.
func (s *Shell) eatSecond() {
	ms, _, _ := procDoubleClickTime.Call()
	left := time.Duration(ms)*time.Millisecond - (clock() - s.pressAt)
	if left <= 0 || s.over(s.pointer) { // or something of the shell is there now
		return
	}
	if s.eat == 0 {
		s.eat = newInputWindow()
	}
	cutWindow(s.eat, []box4{s.nearTo(pixelAt(s.pointer, s.env.scale(), s.env.area))})
	stackWindows([]uintptr{s.eat})
	s.timer(timerEat, left)
}

func (s *Shell) stopEating() {
	if s.eat != 0 {
		procShowWindow.Call(s.eat, 0)
	}
	s.stopTimer(timerEat)
}

// ---- between the style and its edge ---------------------------------------------------------------------

// callsIn says that the style isn't there until someone calls it: then what is between it and its edge is its own.
func (s *Shell) callsIn() bool {
	if !s.hasNotch() {
		return false
	}
	form := s.set.Rest.Form(false, s.covered)
	return form == core.FormNotch || form == core.FormNone
}

// stripOf is what a surface takes besides itself, empty for most.
func (s *Shell) stripOf(f *surface) box4 {
	if f.gone != 0 || !s.wasIn || clock()-s.calledAt < stoodFor {
		return box4{}
	}
	return s.ownStrip(f)
}

// ownStrip is that of a part of the style once it has stood for a moment.
func (s *Shell) ownStrip(f *surface) box4 {
	if !s.callsIn() || !ofStyle(f.Surface, s.stand) {
		return box4{}
	}
	return strip(styleEdge(s.set.Style), s.phys(f.R), s.env.area, int32(math.Ceil(cornerNear*s.env.scale())))
}

// wheelBelow lets the wheel through to the window below: nothing in the strip can be scrolled.
func (s *Shell) wheelBelow(f *surface, msg uint32, wp uintptr) {
	f.aside = true
	procShowWindow.Call(f.input, 0)
	s.timer(timerAside, asideFor)
	passOn(msg, wp)
}

// restEdges has the edges wait for a pointer that rests on them while their panel closes, however that closed: else it would open again.
func (s *Shell) restEdges() {
	for _, p := range s.wasOpen {
		if s.desk.IsOpen(p) {
			continue
		}
		under := s.under(s.cursor())
		for _, e := range s.edges {
			if e.Panel == p && under(e.r) {
				e.rested = true
				s.timer(timerAside, asideFor)
			}
		}
	}
	s.wasOpen = append(s.wasOpen[:0], s.desk.Open...)
}
