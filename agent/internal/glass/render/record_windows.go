// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

// locked says that the user sees another desktop than the shell's: the lock screen, or a prompt for an administrator. For tests.
var locked = platform.ScreenLocked

// How the running shell keeps the record of its own speed (core.Recorder). Every message of the UI thread is a turn whose
// time is booked on phases. What the user did is seen in update, by what opens and closes, not where he did it. The frames
// are counted by a goroutine that lives only while something moves.

var (
	procGetMessageTime = user32.NewProc("GetMessageTime")
	procInSendMessage  = user32.NewProc("InSendMessage")
	procGetTickCount   = kernel32.NewProc("GetTickCount")
	procThreadCycles   = kernel32.NewProc("QueryThreadCycleTime")
)

const (
	perfFile     = "glass-perf.json"
	actForgotten = 3 * time.Second // an interaction that never comes to rest is given up then
)

// pace is the UI thread's side of the record.
type pace struct {
	core.Work
	rec    *core.Recorder
	turn   uint32 // the message of this turn, and its wparam: words only when something was slow
	wp     uintptr
	ctl    bool
	from   time.Duration // when this turn began
	cycles uint64

	// Whose doing what is shown next is.
	input  time.Duration // when the input happened, 0: nobody's
	queue  time.Duration // how long it waited for this thread
	by     string
	wait   time.Duration // the part of it that was a wait on purpose
	at     time.Duration // when the pointer came to the edge, the notch or the bead
	was    shown         // as the last update left it
	act    *watched
	thumbs bool // previews are still to come

	early   time.Duration // the first input whose answer had to wait for a rebuild, 0: none
	earlyBy string
}

// shown is what an interaction changes.
type shown struct {
	style  core.Style
	in     bool
	hidden bool
	small  bool
	form   core.Form // how much of the style is seen
	open   []string
}

// watched is an interaction under way. it belongs to the UI thread, the rest is the frame counter's too.
type watched struct {
	it    core.Interaction
	from  time.Duration
	drawn time.Duration
	busy  bool

	told  atomic.Int64 // when the compositor had it all
	rests atomic.Int64 // when nothing moves any more
	more  atomic.Bool  // something is still to be drawn
	over  atomic.Bool  // something else came
}

func (p *pace) init(now time.Time) {
	p.Now, p.rec = clock, core.NewRecorder(now)
}

func cyclesOfThread() (n uint64) {
	procThreadCycles.Call(uintptr(windows.CurrentThread()), uintptr(unsafe.Pointer(&n)))
	return n
}

// beginTurn starts a message.
func (s *Shell) beginTurn(hwnd uintptr, msg uint32, wp uintptr) core.Phase {
	p := &s.pace
	was := p.Begin()
	if p.Outer() {
		p.turn, p.wp, p.ctl, p.from = msg, wp, hwnd == s.ctl, clock()
		p.cycles = cyclesOfThread()
		p.input, p.queue, p.by, p.wait = 0, 0, "", 0
		switch msg {
		case wmMouseMove, wmMouseLeave, wmMouseWheel:
			p.by = "pointer"
		case wmLButtonDown, wmLButtonUp, wmRButtonUp, wmMButtonUp:
			p.by = "click"
		case wmHotkey, wmKey, wmKeyDown, wmSysKeyDown, wmChar:
			p.by = "key"
		}
		if p.by != "" {
			p.queue = messageAge()
			p.input = p.from - p.queue
		}
	}
	return was
}

// messageAge is how long the message that is being handled waited in this thread's queue.
func messageAge() time.Duration {
	if direct, _, _ := procInSendMessage.Call(); direct != 0 { // the sender waits for the answer, and the time is that of the last one in the queue
		return 0
	}
	now, _, _ := procGetTickCount.Call()
	sent, _, _ := procGetMessageTime.Call()
	d := time.Duration(int32(uint32(now)-uint32(sent))) * time.Millisecond
	if d < 16*time.Millisecond || d >= 10*time.Second { // it counts in steps of that
		return 0
	}
	return d
}

func (s *Shell) endTurn(was core.Phase) {
	p := &s.pace
	if !p.End(was) {
		return
	}
	spent := p.Spent()
	took := spent.Total()
	w := p.act
	p.rec.Work(took, time.Now())
	if took > core.StallOver {
		st := core.Stall{At: time.Now(), Turn: p.words(), Took: took, Spent: spent, Busy: w != nil}
		st.CPU = time.Duration(float64(cyclesOfThread()-p.cycles) / cyclesPerNano())
		var gc debug.GCStats
		debug.ReadGCStats(&gc)
		st.GC = time.Since(gc.LastGC) < took
		p.rec.Stall(st)
	}
	if w == nil {
		return
	}
	w.it.Stall = max(w.it.Stall, took)
	for i, d := range spent {
		w.it.Spent[i] += d
	}
	now := clock()
	busy := p.thumbs
	rests := time.Duration(0)
	for _, f := range s.surfaces {
		busy = busy || f.gone == 0 && len(f.st.late) > 0
		rests = max(rests, f.rests())
	}
	if w.busy && !busy {
		w.drawn = now
	}
	w.busy = busy
	w.rests.Store(int64(rests))
	w.more.Store(busy)
	if w.told.Load() == 0 {
		w.told.Store(int64(now))
		go s.countFrames(w)
	}
}

// words names a turn.
func (p *pace) words() string {
	if p.ctl {
		switch p.turn {
		case wmTimer:
			if p.wp < uintptr(len(timerNames)) {
				return "timer " + timerNames[p.wp]
			}
		case wmDo:
			return "state"
		case wmKey, wmHotkey, wmKeyDown, wmSysKeyDown, wmChar:
			return "key"
		case wmActivate:
			return "activation"
		case wmFront:
			return "window in front"
		}
		return fmt.Sprintf("message %04x", p.turn)
	}
	switch p.turn {
	case wmMouseMove, wmMouseLeave:
		return "pointer"
	case wmMouseWheel:
		return "wheel"
	case wmLButtonDown, wmLButtonUp, wmRButtonUp, wmMButtonUp:
		return "click"
	}
	return fmt.Sprintf("message %04x of a window", p.turn)
}

var timerNames = [...]string{"", "tick", "sweep", "dwell", "leave", "rebuild", "full", "previews", "fly", "rest", "ink", "ahead", "cover", "keyboard", "aside", "level", "numbers", "point", "peek", "say", "gone", "swallow", "strip", "clicks", "make", "front", "tap"}

// arrived notes that the pointer came to a place that calls the shell.
func (p *pace) arrived() { p.at = p.input }

// putOff keeps this turn's input: what it asks for shows when the rebuild is done, and takeUp says then since when it was waited for.
func (p *pace) putOff() {
	if p.early == 0 {
		p.early, p.earlyBy = p.input, p.by
	}
}

func (p *pace) takeUp() {
	if p.early != 0 {
		p.input, p.queue, p.by = p.early, p.from-p.early, p.earlyBy
	}
	p.early = 0
}

// waited says that this turn is the end of a wait on purpose: the input was the pointer's arrival.
func (p *pace) waited() {
	if p.at != 0 {
		p.input, p.queue, p.by, p.wait = p.at, 0, "pointer", p.from-p.at
	}
}

// notice finds out what an update brings, by what it was before.
func (s *Shell) notice() {
	p := &s.pace
	now := shown{style: s.set.Style, in: s.desk.In(), hidden: s.desk.Hidden || s.full, small: s.set.Rest == core.RestSmall, open: s.desk.Open}
	if s.set.Style == core.Bar { // its dock is a part of the style, no panel: only the coming in is seen
		now.open = slices.DeleteFunc(slices.Clone(now.open), func(p string) bool { return p == core.PanelDock })
	}
	switch {
	case now.hidden:
		now.form = core.FormNone
	case s.hasNotch():
		now.form = s.set.Rest.Form(now.in, s.covered)
	default: // style D's bead is there or not, whoever calls
		now.form = s.set.Rest.Form(false, false)
	}
	was := p.was
	other := was.form != now.form // else there is nothing to see of the style's coming and going, and no frame to wait for
	kind, what := "", ""
	switch {
	case was.style == "": // the start
	case was.style != now.style:
		if !other && now.form == core.FormNone {
			break
		}
		kind, what = "style", string(now.style)
	default:
		for _, panel := range now.open {
			if !slices.Contains(was.open, panel) {
				kind, what = "open", panel
			}
		}
		if kind == "" && other && now.in && !now.hidden && (!was.in || was.hidden) {
			if kind = "in"; now.small {
				kind = "grow"
			}
		}
		if kind == "" {
			for _, panel := range was.open {
				if !slices.Contains(now.open, panel) {
					kind, what = "close", panel
				}
			}
		}
		if kind == "" && other && (was.in && !now.in || now.hidden && !was.hidden) {
			kind = "out"
		}
	}
	now.open = append(was.open[:0], now.open...)
	p.was = now
	if kind != "" {
		s.watch(kind, what)
	}
}

func (s *Shell) watch(kind, what string) {
	p := &s.pace
	if !p.On() { // called outside a turn (tests)
		return
	}
	if p.act != nil {
		p.act.over.Store(true)
		p.act = nil
	}
	from, by := p.input, p.by
	if from == 0 {
		from = p.from
	}
	if by == "" {
		if by = "agent"; p.turn == wmTimer {
			by = "timer"
		}
	}
	w := &watched{from: from, it: core.Interaction{At: time.Now().Add(from - clock()), Kind: kind, What: what, By: by, Wait: p.wait, Queue: p.queue, Era: p.rec.Era()}}
	if kind == "open" {
		w.it.Cold = s.parked[what] == nil && s.surfaces[what] == nil
	}
	p.act = w
}

// countFrames waits for the first frame that shows an interaction, counts the ones until it stands, and ends then.
func (s *Shell) countFrames(w *watched) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer s.do(func() {
		if s.pace.act == w {
			s.pace.act = nil
		}
	})
	told := time.Duration(w.told.Load())
	seen, whole := core.FrameWatch{Every: max(refreshPeriod(), time.Millisecond)}, false
	var from *screenFrames
	if e := s.seen.Load(); e != nil {
		if from = framesOf(e.env.mon); from != nil {
			seen.Every = from.every
		}
	}
	look := func(l frameLook) {
		whole = seen.Frame(l.began, l.last, l.at, l.drew, told, time.Duration(w.rests.Load())) && !w.more.Load()
	}
	off := dark{refresh: seen.Every}
	last := clock()
	for s.alive.Load() && !w.over.Load() && !whole && last-w.from <= actForgotten { // a shell that has closed is watched by nobody
		if hr, _, _ := procDwmFlush.Call(); int32(hr) < 0 {
			return
		}
		now := clock()
		if off.is(now - last) { // the display is off: nobody saw it
			return
		}
		if from == nil {
			look(frameLook{began: last, last: last, at: now, drew: 1})
		} else if !nextFrames(from, look) { // the screen is gone
			return
		}
		last = now
	}
	if locked() { // what was drawn is the lock screen
		return
	}
	if from == nil && !s.countsHere(seen.Every, whole, &w.over) {
		seen.Frames, seen.Missed, seen.Gap = 0, 0, 0
	}
	s.do(func() { s.finish(w, seen, whole, last) })
}

// nextFrames is a variable, so that tests can say what the screen got.
var nextFrames = (*screenFrames).next

// countsAs says whose time the compositor keeps, for the screens there are now.
type countsAs struct {
	other bool
	every time.Duration // the time between two of them at rest, 0: not measured, all screens are as fast
}

// countsHere says whether DwmFlush keeps the time of the shell's screen, where Windows has nothing better (framesOf). When another
// screen is slower, it is looked at once where nothing moves, after an opening that stands. Until then no opening is judged by its frames:
// a smooth one could seem to stutter.
func (s *Shell) countsHere(refresh time.Duration, stands bool, stop *atomic.Bool) bool {
	c := s.counts.Load()
	if c == nil {
		round := s.countsOf.Load()
		others := slowerScreens(refresh)
		if len(others) == 0 {
			c = &countsAs{}
		} else if stands {
			looks := framesAtRest(refresh, stop)
			if len(looks) < restLooks {
				return false
			}
			c = &countsAs{core.OtherScreen(looks, refresh, others), core.Percentile(looks, 50)}
			if c.other {
				log.Print("glass: Windows keeps another screen's time, so how smoothly the shell opens isn't judged")
			}
		} else {
			return false
		}
		if s.countsOf.Load() == round { // else the screens changed meanwhile
			s.counts.Store(c)
		}
	}
	return !c.other
}

// newScreens says that the screens may be others now.
func (s *Shell) newScreens() { s.countsOf.Add(1); s.counts.Store(nil) }

const restLooks = 12

// slowerScreens is how often each screen that is slower than the shell's shows a frame. Variables, so that tests can say so.
var slowerScreens = func(refresh time.Duration) (out []time.Duration) {
	_, _, others := displays()
	for _, hz := range others {
		if hz <= 1 { // the driver's own choice, unknown
			continue
		}
		if every := time.Duration(float64(time.Second) / hz); every > refresh*5/4 {
			out = append(out, every)
		}
	}
	return out
}

// framesAtRest is how long each of a few frames takes now. Less than restLooks of them: something else came, or the display is off.
var framesAtRest = func(refresh time.Duration, stop *atomic.Bool) (out []time.Duration) {
	off := dark{refresh: refresh}
	procDwmFlush.Call()
	last := clock()
	for begin := last; len(out) < restLooks && !stop.Load() && last-begin < time.Second; {
		if hr, _, _ := procDwmFlush.Call(); int32(hr) < 0 {
			return nil
		}
		now := clock()
		if off.is(now - last) {
			return nil
		}
		out = append(out, now-last)
		last = now
	}
	return out
}

// finish puts an interaction into the record. whole: all of it stands and is drawn; else something else came first, or it was given up,
// at end.
func (s *Shell) finish(w *watched, seen core.FrameWatch, whole bool, end time.Duration) {
	it := w.it
	it.Frames, it.Missed, it.Gap, it.Every = seen.Frames, seen.Missed, seen.Gap, seen.Every
	if seen.First != 0 {
		it.First = seen.First - w.from
	}
	if seen.GapAt != 0 {
		it.GapAt = seen.GapAt - w.from
	}
	if seen.Stood != 0 {
		it.Rest = seen.Stood - w.from
	}
	if whole {
		it.Whole = max(seen.Stood, w.drawn) - w.from
	} else {
		it.Cut = end - w.from
	}
	if s.pictures != nil {
		it.Previews = s.pictures.since(w.from)
	}
	s.pace.rec.Interaction(it)
	s.keepRecord(false)
	if s.measuring == 0 && !s.k.still && !s.env.opaque && !s.flat && it.Era == s.pace.rec.Era() && it.ShowsPace() {
		s.judge(it.Stutters())
	}
}

// acted notes how long an action took.
func (s *Shell) acted(a core.Action, from, began, ended time.Duration, by string) {
	s.pace.rec.Call(core.CallAct, ended-began)
	s.pace.rec.Interaction(core.Interaction{At: time.Now().Add(from - ended), Kind: "act", What: a.Kind, By: by, Act: ended - began, Queue: began - from})
}

// Perf is the record so far.
func (s *Shell) Perf() core.PerfReport {
	r := s.pace.rec.Report(time.Now())
	r.Around = s.around()
	return r
}

// keepRecord writes the record into its file, at most once a minute and only when there is news, and says in the log that the
// shell is slow. last: it ends now.
func (s *Shell) keepRecord(last bool) {
	now := time.Now()
	dir := s.set.Dir
	if dir == "" || !s.pace.rec.Due(now, last) {
		return
	}
	write := func() {
		s.writing.Lock()
		defer s.writing.Unlock()
		if line := s.pace.rec.Complain(now); line != "" {
			log.Print("glass: " + line)
		}
		b, err := json.MarshalIndent(s.Perf(), "", " ")
		if err == nil {
			err = replaceFile(filepath.Join(dir, perfFile), b)
		}
		if err != nil {
			log.Printf("glass: the record of its speed: %v", err)
		}
	}
	if last {
		write()
	} else {
		go write()
	}
}

func replaceFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
