// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"log"
	"math"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
)

// What happens before anyone asks for it, so that a panel moves at once: panels are made ahead, one small step at a time
// while nothing else happens, and stay for the next opening.

var (
	// "" is the style itself, as it comes in from its notch. What the pointer can reach first is made first: the style, then
	// the panels that the screen's edges open, then those behind a click or a key.
	aheadOf = map[core.Style][]string{
		core.Float: {"", core.PanelLauncher, core.PanelStatus},
		core.Bar:   {"", core.PanelIsland, core.PanelLauncher, core.PanelActions},
		core.Rail:  {"", core.PanelSide, core.PanelLauncher},
		core.Hub:   {core.PanelHub},
	}
	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")
)

// drawnOnly marks a parked surface without a window: it has the parts of a panel that is on the screen in another form already (style B's
// island, see branch_windows.go).
const drawnOnly = "/drawn"

func (s *Shell) warmAll(d time.Duration) {
	s.outdated = false
	s.toWarm = aheadOf[s.set.Style]
	s.timer(timerWarm, d)
}

// ready makes the panels before anything of the style is on the screen: a notch that is there has to answer at once.
func (s *Shell) ready() {
	if s.full {
		return
	}
	s.getReady()
	for end := clock() + readyIn; s.warmed.IsZero() && clock() < end; {
		s.warm()
	}
}

func (s *Shell) getReady() {
	s.outdated, s.warmed = false, time.Time{}
	s.toWarm = aheadOf[s.set.Style]
}

// warm makes one more surface, or draws a little of what one shows.
func (s *Shell) warm() {
	if s.closing || s.lost || s.astray || s.full { // a rebuild and the end of the full screen start it again
		return
	}
	if s.moves() { // never then
		s.timer(timerWarm, warmAfter)
		return
	}
	s.i.until = clock() + inkAhead
	for _, f := range s.parked {
		if !f.st.inkLate() {
			s.timer(timerWarm, warmStep)
			return
		}
	}
	if len(s.toWarm) == 0 {
		first := s.warmed.IsZero()
		s.warmed = time.Now()
		if s.outdated { // something came while they were made
			s.warmAll(newsAfter)
			return
		}
		if first { // what is on the way in doesn't wait for the rest
			s.timer(timerWarm, warmStep)
			return
		}
		for _, all := range []map[string]*surface{s.parked, s.surfaces} {
			for _, f := range all {
				if f.gone == 0 && s.spareAhead(f) { // one at a time
					s.timer(timerWarm, warmStep)
					return
				}
			}
		}
		return
	}
	panel := s.toWarm[0]
	s.i.until = 1 // the letters come in the steps after this one
	ui := core.UI{Called: true, Ahead: true}
	if panel != "" {
		ui.Open = []string{panel}
	}
	more := false
	for _, want := range s.opt.Scene(s.set, s.env.screen(), s.now(), ui).Surfaces {
		if want.Root == nil {
			continue
		}
		opened := want.ID == panel && panel == core.PanelIsland // the bar's pill and this panel are one surface
		live := s.surfaces[want.ID] != nil
		if opened {
			want.ID += drawnOnly
		} else if live {
			continue
		}
		if old := s.parked[want.ID]; old != nil {
			if len(old.st.lent) > 0 { // it is on the screen
				continue
			}
			s.freshen(old, want)
			if old.input != 0 {
				s.cutAhead(old)
			}
			continue
		}
		if more { // one at a time
			s.timer(timerWarm, warmStep)
			return
		}
		more = true
		if opened {
			f := &surface{Surface: want}
			s.stageOf(f, want.Root)
			f.input = newInputWindow()
			s.cutAhead(f)
			s.parked[want.ID] = f
		} else {
			f := s.makeSurface(want)
			s.cutAhead(f)
			s.parked[want.ID] = f
		}
	}
	s.toWarm = s.toWarm[1:]
	s.timer(timerWarm, warmStep)
}

// moves says whether something of the shell moves or is about to: work that nobody waits for gives way. An opening isn't over before the
// keyboard has come, which holds the thread for longest.
func (s *Shell) moves() bool {
	if len(s.surfaces) == 0 { // in the middle of a rebuild there is nothing
		return false
	}
	now := clock()
	if s.dragging || s.alarms.at[timerKeys] != 0 {
		return true
	}
	for _, f := range s.surfaces {
		if f.gone != 0 || f.rests() > now || f.st.moves(now) {
			return true
		}
	}
	return false
}

// inkSoon draws what an update had no time for.
func (s *Shell) inkSoon() {
	for _, f := range s.surfaces {
		if len(f.st.late) > 0 {
			s.timer(timerInk, time.Millisecond)
			return
		}
	}
}

func (s *Shell) ink() {
	s.i.until = clock() + inkFor
	for _, f := range s.surfaces {
		if !f.st.inkLate() {
			break
		}
	}
	s.inkSoon()
}

// ---- back to the notch ---------------------------------------------------------------------------------

func (s *Shell) hasNotch() bool { return s.set.Style != core.Hub }

// callIn brings the style in from its notch.
func (s *Shell) callIn(byKey bool) {
	if s.desk.Called && !s.desk.Hidden {
		return
	}
	s.desk.Hidden, s.desk.Called, s.byKey = false, true, byKey
	s.calledFrom, s.unstirred = s.cursor(), !byKey
	s.tell(func(r *core.Report) { r.Hidden = s.full })
	s.update()
}

// grow makes the small form whole, around the pointer on it.
func (s *Shell) grow() {
	s.desk.At = s.pointer
	s.callIn(false)
	s.unstirred = false // here it was on something of the style
}

// mayRest: nobody uses the style now. Style D has no notch to go back to, but goes from over a full-screen app too.
func (s *Shell) mayRest() bool {
	return s.desk.Called && (s.hasNotch() || s.visit) && len(s.desk.Open) == 0 && !s.inside && !s.dragging && s.press == (spot{}) && !s.inMenu
}

// restSoon sends the style back a moment after it was used last.
func (s *Shell) restSoon() {
	may := s.mayRest()
	switch {
	case s.inside:
		s.byKey = false
	case may && !s.resting:
		wait := leaveAfter
		if s.byKey {
			wait = keyStays
		}
		s.timer(timerRest, wait)
	}
	if !may && s.resting {
		s.stopTimer(timerRest)
	}
	s.resting = may
}

func (s *Shell) rest() {
	s.resting = false
	if s.astray || s.making != 0 || !s.mayRest() {
		return
	}
	if h := s.windowUnder(s.cursor()); h != 0 { // it came up under a pointer that stands still
		s.isOn(h)
		s.restSoon()
		return
	}
	if !s.leaves(s.cursor()) { // on its way from one part to another, where no message comes from
		s.resting = true
		s.timer(timerRest, stillFor)
		return
	}
	s.desk.Called, s.byKey = false, false
	s.update()
}

// ---- is a window where the style stands? ----------------------------------------------------------------

const (
	eventMoveSizeEnd = 0x000B
	eventMinimizeEnd = 0x0017
	eventDestroy     = 0x8001
	eventHide        = 0x8003
	eventLocation    = 0x800B
)

// watchCover follows the windows only while the setting asks for it.
func (s *Shell) watchCover() {
	want := s.set.Rest == core.RestClear && s.hasNotch()
	if !want {
		s.uncover()
		s.covered, s.cover = false, cover{}
		return
	}
	if s.covering[0] == 0 {
		s.covering[0], _, _ = procSetWinEventHook.Call(eventMoveSizeEnd, eventMinimizeEnd, 0, coverProc(), 0, 0, 0)
		s.coverFront()
	}
	s.timer(timerCover, time.Millisecond)
}

// coverFront listens to the window in front alone: every window's moves, and every caret's, would be too much.
func (s *Shell) coverFront() {
	if s.covering[0] == 0 {
		return
	}
	if s.covering[1] != 0 {
		procUnhookWinEvent.Call(s.covering[1])
		s.covering[1] = 0
	}
	if tid, _ := windows.GetWindowThreadProcessId(windows.GetForegroundWindow(), nil); tid != 0 {
		s.covering[1], _, _ = procSetWinEventHook.Call(eventDestroy, eventLocation, 0, coverProc(), 0, uintptr(tid), 0)
	}
	s.timer(timerCover, coverAfter)
}

func (s *Shell) uncover() {
	for i, h := range s.covering {
		if h != 0 {
			procUnhookWinEvent.Call(h)
		}
		s.covering[i] = 0
	}
}

func (s *Shell) checkCover() {
	if s.covering[0] == 0 || s.stand.Empty() {
		return
	}
	if again := s.cover.look(coveredBy(s.phys(s.stand)), clock()); again != 0 {
		s.timer(timerCover, again)
	}
	if s.cover.on == s.covered {
		return
	}
	s.covered = s.cover.on
	// Called in before anything is drawn: it stands there already, so nothing moves.
	if s.covered && !s.desk.Hidden && !s.full && staysCalled(s.onStyle(s.cursor()), s.dragging || s.inMenu, s.desk.Open) {
		s.desk.Called = true
	}
	s.update()
}

// onStyle says whether a point is on a part of the style itself: its notch counts, a toast or the edge beside it doesn't.
func (s *Shell) onStyle(p core.Point) bool {
	h := s.windowUnder(p)
	for _, f := range s.surfaces {
		if h != 0 && f.input == h && f.gone == 0 {
			return f.hovers() || ofStyle(f.Surface, s.stand)
		}
	}
	return false
}

var coverProc = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(_ uintptr, event uint32, _ uintptr, object, _ int32, _, _ uint32) uintptr {
		if object != 0 || event > eventHide && event != eventLocation { // OBJID_WINDOW alone
			return 0
		}
		if s := current.Load(); s != nil && s.ctl != 0 {
			s.timer(timerCover, coverAfter) // they come in heaps
		}
		return 0
	})
})

// looking is what the enumeration of coveredBy works on; it runs on the UI thread alone.
var looking struct {
	place box4
	found bool
}

var lookProc = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(h, _ uintptr) uintptr {
		if !windows.IsWindowVisible(windows.HWND(h)) {
			return 1
		}
		if away, _, _ := procIsIconic.Call(h); away != 0 {
			return 1
		}
		var cloaked uint32
		procDwmGetWindowAttribute.Call(h, 14, uintptr(unsafe.Pointer(&cloaked)), 4)
		if cloaked != 0 { // on another desktop, or a sleeping app
			return 1
		}
		r := seenRect(h)
		var name [64]uint16
		n, _, _ := procGetClassNameW.Call(h, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
		i := -20 // GWL_EXSTYLE
		ex, _, _ := procGetWindowLongPtrW.Call(h, uintptr(i))
		if covers(r, looking.place, uint32(ex), windows.UTF16ToString(name[:n])) {
			looking.found = true
			return 0
		}
		return 1
	})
})

// seenRect is where a window of any program is seen, without the border around it that is only there to be dragged.
func seenRect(h uintptr) box4 {
	var frame box4
	const frameBounds = 9 // DWMWA_EXTENDED_FRAME_BOUNDS, always in real px, as all rects are for the shell's thread
	hr, _, _ := procDwmGetWindowAttribute.Call(h, frameBounds, uintptr(unsafe.Pointer(&frame)), unsafe.Sizeof(frame))
	return shows(windowRect(h), frame, int32(hr) >= 0)
}

// coveredBy says whether a window is over a part of the screen. A variable, so that tests can say so.
var coveredBy = func(place box4) bool {
	looking.place, looking.found = place, false
	windows.EnumWindows(lookProc(), nil)
	return looking.found
}

// ---- how fast this PC draws ----------------------------------------------------------------------------

// judge counts one opening with the blur, by the frames that the record saw of it.
func (s *Shell) judge(stutters bool) {
	if !s.look.Judge(stutters, time.Now()) {
		return
	}
	log.Printf("glass: %d of the last %d openings stuttered with the blur, glass without it for a while", s.look.Slow(), s.look.Seen)
	s.looked()
}

// retry goes back to the blur when it is time to try it again.
func (s *Shell) retry() {
	if s.look.Retry(time.Now()) {
		s.looked()
	}
}

// looked remembers what the look has become, and makes the glass so.
func (s *Shell) looked() {
	if err := s.look.Write(s.set.Dir); err != nil {
		log.Printf("glass: %v", err)
	}
	s.timer(timerRebuild, 10*time.Millisecond)
}

// inUse says that someone sees the style or a panel now: its glass doesn't change under them.
func (s *Shell) inUse() bool {
	return len(s.desk.Open) > 0 || s.dragging || s.inMenu || s.hasNotch() && s.desk.In()
}

func refreshPeriod() time.Duration {
	info, ok := timing()
	if !ok {
		return 0
	}
	return time.Duration(math.Round(float64(*(*uint64)(unsafe.Pointer(&info[12]))) * float64(time.Second) / float64(qpf())))
}
