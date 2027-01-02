// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
)

// hotkeyVK is the hotkey's letter. A variable for the tests alone: they take another key, so that a running Orbithread, which has
// this one, can't be in their way.
var hotkeyVK uintptr = 'H'

// Supported says why the shell can't run on this PC, nil when it can.
func Supported() error {
	if v := windows.RtlGetVersion(); v.MajorVersion < 10 || v.BuildNumber < 18362 {
		return errors.New("the glass shell needs Windows 10 version 1903 or later")
	}
	return nil
}

// Shell is the running glass shell. Its methods may be called from any goroutine.
type Shell struct {
	opt   Options
	done  chan struct{}
	alive atomic.Bool

	todo   atomic.Pointer[task] // for the UI thread, the last first
	mu     sync.Mutex
	ctl    uintptr
	report core.Report

	telling sync.Mutex
	state   atomic.Pointer[core.State]
	kick    chan struct{} // the host's state changed

	writing sync.Mutex // the record's file
	seen    atomic.Pointer[surroundings]

	// The rest belongs to the UI thread.
	pace     pace
	counts   atomic.Pointer[countsAs] // nil: not known yet
	countsOf atomic.Int32             // which screens that is about
	set      core.Settings
	env      screenEnv
	k        *compositor
	i        *ink
	surfaces map[string]*surface
	handed   int                 // clicks that were handed on to another window of ours, for the tests
	parked   map[string]*surface // made and out of sight: they open without being made again
	look     core.Look           // whether this PC draws the blur in time
	flat     bool                // the glass in use was made without the blur
	looks    int                 // how often the surroundings were looked at
	readEnv  func(trayGone bool) screenEnv
	readGeo  func() geometry
	tearing  func()                         // for the tests: everything is about to be taken down
	heard    func(hwnd uintptr, msg uint32) // for the tests: a message has come, whatever becomes of it
	astray   bool                           // the main screen is another one than all is made for: nothing shows until that is done
	// A rebuild takes the compositor apart, and runs the waiting messages for that: none of them may draw then.
	rebuilding bool
	making     time.Duration // a rebuild goes on in turns, until then at most: nothing shows yet; 0: none does
	held       []heldKey     // what was typed meanwhile, the first first
	fronts     int           // how often another window came to the front
	edges      []*edge
	desk       desk
	full       bool // a full-screen app is in front
	visit      bool // called over such an app: hidden again after that
	results    []core.Result
	resultsOf  string

	hover, press spot
	dragging     bool
	level        map[string]heldLevel // a slider the user moved, until the PC says the same
	scroll       map[string]map[string]float64
	shined       spot
	pointer      core.Point
	inside       bool          // the pointer is over the shell
	on           string        // the surface it was on last
	offAt        time.Duration // when it left the shell last
	edge         *edge         // a hot edge it waits at
	dwell        dwelling      // the wait at the style's own, or at its notch
	middleAt     spot          // where the middle button went down
	sawClick     bool          // a button was down during that wait
	came         came          // where the resting pointer opened the hub

	// What came up under the pointer. family is the node that was pointed at, with all in it, had the buttons it had then, and
	// young when each of the others came.
	family  spot
	had     map[string]bool
	young   map[string]time.Duration
	within  bool            // hover is being brought up to date
	pressAt time.Duration   // when the button went down
	pressed map[string]bool // the buttons in the pressed node then
	clicked box4            // where the node is whose click is being done
	eat     uintptr         // the window that takes the rest of a double click

	calledAt   time.Duration // when the style came in from its notch
	calledFrom core.Point    // where the pointer was that called it at the edge or the notch
	unstirred  bool          // that hasn't moved on the style yet
	wasIn      bool
	wasOpen    []string // the panels, at the last update

	numbers  numbers
	pictures *previews // nil until there is the first one
	peek     peeker
	peekBar  box4       // where the Windows taskbar shows
	turning  sync.Mutex // who shows or hides that: one after another, and each does what is wanted by then
	peekOn   atomic.Bool
	// returning counts the peeks that are ending: until the user's window is in front again the shell must not take the keyboard, or
	// it would remember the taskbar as the one to give it back to.
	returning int
	trayOn    atomic.Bool                      // the user has the Windows taskbar shown, though the shell hides it (core.Taskbar.ShowWindows)
	trayErr   error                            // it didn't come back when it was given back; applySettings' alone
	turn      func(t *core.Taskbar, peek bool) // fields for the tests, these six
	show      func(t *core.Taskbar, on bool) error
	restore   func(t *core.Taskbar) error
	recover   func(dir string) error
	again     func(k *core.Keys)
	trayHas   func(t *core.Taskbar, x, y int32) bool
	seeing    sight // what the host was told of pages
	pages     teller
	leaving   []func() // actions that wait until the panels are gone from the screen

	covered  bool  // a window is where the style stands (core.RestClear), by the rule in cover
	cover    cover // UI thread, as all of this
	stand    core.Rect
	covering [2]uintptr // the hooks that tell when that may change
	byKey    bool       // brought in by a key: the pointer hasn't been on it yet
	resting  bool       // timerRest runs
	inMenu   bool

	toWarm []string  // what is made ahead: panels, "" for the style itself
	warmed time.Time // when all of it was, last
	// What the panels show has changed since their making began.
	outdated bool

	keyboard  bool     // the shell has the keyboard
	byKeys    bool     // a key is being answered: what opens now was opened by it
	noKeys    bool     // Windows refused it the keyboard, twice: not asked again before something else is opened or clicked
	before    uintptr  // the window that had it
	after     []func() // actions that wait until it is given back
	high      uint16   // first half of a character beyond 16 bits
	barOn     bool     // registered with Explorer, which tells about full-screen apps then
	explorer  uint32   // "TaskbarCreated"
	hook      uintptr
	noHotkey  string // why the shortcut doesn't work
	tray      *core.Taskbar
	trayGone  bool // the Windows taskbar is hidden: its place is ours
	keys      *core.Keys
	levels    chan core.Action
	closing   bool
	stale     bool // build everything again, though the screen is the same
	lost      bool // the graphics device is gone: draw nothing until then
	failed    error
	measuring int
	minute    time.Time // when the tick timer goes off
	alarms    alarms
}

// spot is a node on the screen.
type spot struct{ surface, key string }

type heldLevel struct {
	v     float64
	until time.Time
}

type surface struct {
	core.Surface
	st      *stage
	hwnd    uintptr
	input   uintptr
	target  unsafe.Pointer
	places  []place
	gone    time.Duration // sinking: when it can go; 0: it is here
	faded   time.Duration // sinking: from then on nothing of it is seen, though it still moves; 0: it sinks by moving away
	born    time.Duration
	calm    time.Duration    // something in it moves until then
	thumbs  map[string]thumb // the live previews that show
	ahead   map[string]thumb // those that are only made, while it moves
	blocked []box4           // where input takes the pointer
	rested  bool             // style D's bead came up under the pointer, as when the hub closes, or somebody clicked at the notch: it has to leave first
	fresh   bool             // restack shows its windows
	shape   []box4           // what its region was made of, also while it is hidden
	lingers time.Duration    // sunk: until then its input window stays, behind what came in its place
	aside   bool             // its input window has stepped aside for the pointer
	spare   shaped           // with its strip while input is without, and the other way round (see spareAhead)
}

type edge struct {
	core.Edge
	hwnd uintptr
	r    box4
	// The pointer rested here when the edge was made, as after the hotkey with the pointer in a corner. Nobody touched the
	// edge then: it waits until the pointer has left it once.
	rested bool
	aside  bool // stepped aside for the pointer
}

// Timers of the UI thread, all one shot.
const (
	timerTick = iota + 1
	timerSweep
	timerDwell
	timerLeave
	timerRebuild
	timerFull
	timerThumbs
	timerFly
	timerRest    // the style goes back to its notch
	timerInk     // what wasn't drawn in time
	timerWarm    // make panels ahead
	timerCover   // is a window where the style stands?
	timerKeys    // take the keyboard
	timerAside   // has the pointer left the notch, or the edge?
	timerLevel   // a slider goes by what the PC says again
	timerNumbers // is Win still held?
	timerPoint   // the pointer has rested on a button that needs no click
	timerPeek    // does the Windows taskbar stay?
	timerSay
	timerGone   // the panels have left the screen
	timerEat    // no second click any more
	timerStrip  // the style has stood for a moment
	timerClicks // is a mouse button down during the wait at an edge?
	timerMake   // the next turn of a rebuild
	timerFront  // is the shell's window in front, now that it took the keyboard?
	timerTap    // the window below has had the tap on the handle
	timers
)

var (
	current  atomic.Pointer[Shell] // a window procedure can't carry a pointer; one shell runs at a time
	openLock sync.Mutex
)

// Open starts the shell and returns when it is on the screen.
func Open(o Options) (*Shell, error) {
	if err := Supported(); err != nil {
		return nil, err
	}
	if o.Scene == nil || o.Host == nil {
		return nil, errors.New("glass: no scene or host")
	}
	openLock.Lock()
	defer openLock.Unlock()
	if old := current.Load(); old != nil {
		return nil, errors.New("glass: the shell is open already")
	}
	s := &Shell{opt: o, set: o.Settings, done: make(chan struct{}), kick: make(chan struct{}, 1), readEnv: readEnv, readGeo: mainScreenNow, levels: make(chan core.Action, 1),
		surfaces: map[string]*surface{}, parked: map[string]*surface{}, level: map[string]heldLevel{}, scroll: map[string]map[string]float64{}}
	s.pages.act = o.Host.Act
	s.turn, s.trayHas, s.show = (*core.Taskbar).Peek, (*core.Taskbar).Has, (*core.Taskbar).ShowWindows
	s.restore, s.recover, s.again = (*core.Taskbar).Restore, core.RecoverTaskbar, (*core.Keys).Again
	s.pace.init(time.Now())
	if h, ok := o.Host.(interface{ Record(*core.Recorder) }); ok { // it says how long its parts take
		h.Record(s.pace.rec)
	}
	st := o.Host.State()
	s.state.Store(&st)
	ready := make(chan error, 1)
	go s.run(ready)
	if err := <-ready; err != nil {
		<-s.done
		return nil, err
	}
	s.kick <- struct{}{} // what changed before anyone watched
	go s.follow()
	go s.slide()
	// The taskbar goes when the shell is there to replace it.
	s.applySettings(o.Settings)
	return s, nil
}

// Done is closed when the shell has ended, by Close or by itself (Stats().Error says why then).
func (s *Shell) Done() <-chan struct{} { return s.done }

// Close takes the shell off the screen, puts the taskbar back and returns when both are done.
func (s *Shell) Close() {
	s.do(func() { s.closing = true; procPostQuitMessage.Call(0) })
	<-s.done
}

// Set changes the settings of the running shell. The style Off closes it.
func (s *Shell) Set(set core.Settings) {
	if set.Style == core.Off || set.Style == "" {
		s.Close()
		return
	}
	s.applySettings(set)
}

// Toggle opens or closes a panel, as a click on its capsule does; a hidden shell comes back for it.
func (s *Shell) Toggle(panel string) { s.do(func() { s.toggle(panel) }) }

// Hide sinks the shell off the screen, or brings it back.
func (s *Shell) Hide(on bool) { s.do(func() { s.hide(on) }) }

// Stats is the shell's report, with today's memory.
func (s *Shell) Stats() core.Report {
	s.mu.Lock()
	r := s.report
	s.mu.Unlock()
	r.PrivateBytes = privateBytes()
	return r
}

// task is work that waits for the UI thread.
type task struct {
	f    func()
	next *task
}

// do runs f on the UI thread, soon. There is no lock in it: on battery Windows may take the processor from a thread of this program for
// 40 ms, and if that one held a lock, the UI thread would stand still for as long.
func (s *Shell) do(f func()) {
	if !s.alive.Load() {
		return
	}
	t := &task{f: f}
	for {
		t.next = s.todo.Load()
		if s.todo.CompareAndSwap(t.next, t) {
			break
		}
	}
	if t.next == nil {
		procPostMessageW.Call(s.ctl, wmDo, 0, 0)
	}
}

// waiting takes what do has left, the first first.
func (s *Shell) waiting() (out []func()) {
	for t := s.todo.Swap(nil); t != nil; t = t.next {
		out = append(out, t.f)
	}
	slices.Reverse(out)
	return out
}

// wait runs f on the UI thread and returns after it; false: the shell has ended.
func (s *Shell) wait(f func()) bool {
	ran := make(chan struct{})
	s.do(func() { defer close(ran); f() })
	select {
	case <-ran:
		return true
	case <-s.done:
		return false
	}
}

func (s *Shell) tell(change func(*core.Report)) {
	s.mu.Lock()
	was := s.report
	change(&s.report)
	r := s.report
	s.mu.Unlock()
	if s.opt.OnReport != nil && r != was {
		go func() {
			s.telling.Lock() // the last call has the latest
			defer s.telling.Unlock()
			s.opt.OnReport(s.Stats())
		}()
	}
}

// ---- the thread ----------------------------------------------------------------------------------------

func (s *Shell) run(ready chan<- error) {
	runtime.LockOSThread() // never unlocked: the thread, with all that was made on it, ends with the goroutine
	// Whatever ends the thread, a panic or a Goexit too, the taskbar comes back, the next Open finds the place free, and whoever waits for the
	// end hears of it, last.
	defer close(s.done)
	defer current.CompareAndSwap(s, nil)
	runs := false
	untilOver(func() error {
		if err := s.start(); err != nil {
			return err
		}
		runs = true
		ready <- nil
		s.loop()
		return nil
	}, func(err error) {
		s.stop(err)
		if !runs {
			ready <- err
		}
	})
}

func (s *Shell) start() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = asError(r)
		}
	}()
	procSetThreadDpiContext.Call(^uintptr(3)) // per monitor, version 2
	throttleOnce()
	fullSpeed()
	hr, _, _ := procRoInitialize.Call(0) // single-threaded
	must("RoInitialize", hr)
	if err := registerClass(); err != nil {
		return err
	}
	current.Store(s)
	s.trayGone = s.set.HideTaskbar
	s.env = readEnv(s.trayGone)
	h := newWindow(wsExToolWindow|wsExNoRedirection, box4{s.env.mon.l, s.env.mon.t, s.env.mon.l + 1, s.env.mon.t + 1})
	s.mu.Lock()
	s.ctl = h
	s.alive.Store(true)
	s.mu.Unlock()
	procSessionNotify.Call(h, 0) // of this session alone
	m, _, _ := procRegisterWindowMsgW.Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	s.explorer = uint32(m)
	s.look = core.ReadLook(s.set.Dir, s.env.key())
	s.look.Retry(time.Now())
	s.flat = s.light()
	s.k = newCompositor(s.env.still, clock)
	if s.i, err = newInk(s.k, true); err != nil {
		return err
	}
	s.i.work = &s.pace.Work
	s.takeHotkey()
	s.hook, _, _ = procSetWinEventHook.Call(eventForeground, eventForeground, 0, foregroundProc(), 0, 0, 0)
	s.appBar()
	s.full = fullScreenApp(s.env.mon)
	s.watchCover()
	s.ready()
	s.update()
	s.warmAll(warmAfter)
	s.tell(func(r *core.Report) { r.Style, r.Hotkey = s.set.Style, s.noHotkey })
	return nil
}

// takeHotkey registers the shortcut, or notes why it can't. Another program may have it only for now, so it is tried again.
func (s *Shell) takeHotkey() {
	const ctrlAltShiftNoRepeat = 0x2 | 0x1 | 0x4 | 0x4000
	s.noHotkey = ""
	if r, _, e := procRegisterHotKey.Call(s.ctl, 1, ctrlAltShiftNoRepeat, hotkeyVK); r == 0 {
		s.noHotkey = fmt.Sprintf("%s doesn't work: %v", HotkeyName, e)
		if errors.Is(e, windows.ERROR_HOTKEY_ALREADY_REGISTERED) {
			s.noHotkey = HotkeyName + " belongs to another app"
		}
	}
}

// stop undoes everything, whatever ended the thread.
func (s *Shell) stop(err error) {
	if err == nil {
		err = s.failed
	}
	s.closing = true // no message draws any more
	s.mu.Lock()
	s.alive.Store(false)
	s.todo.Store(nil)
	tray, keys := s.tray, s.keys
	s.tray, s.keys = nil, nil
	s.mu.Unlock()
	safely("keys", keys.Stop) // first: this thread reads no message any more, and Start would stay shut for nothing
	s.pages.tell(s.seeing.pageTells(sight{}))
	s.pages.wait(time.Second)
	safely("taskbar", func() {
		if err := s.restore(tray); err != nil { // the report stays readable after the shell
			s.tell(func(r *core.Report) { r.Tray = err.Error() })
		} else if tray != nil {
			s.back()
		}
	})
	safely("record", func() { s.keepRecord(true) })
	safely("windows", func() {
		s.giveBack()
		s.uncover()
		s.freeScene()
		if s.pictures != nil {
			s.pictures.close()
		}
		if s.hook != 0 {
			procUnhookWinEvent.Call(s.hook)
		}
		if s.barOn {
			core.AppBar(abmRemove, &core.AppBarData{HWND: s.ctl})
		}
		if s.ctl != 0 {
			procUnregisterHotKey.Call(s.ctl, 1)
			procSessionForget.Call(s.ctl)
			destroyWindow(s.ctl)
		}
	})
	safely("compositor", func() {
		if s.i != nil {
			s.i.close()
		}
		if s.k != nil {
			s.k.close()
		}
		procRoUninitialize.Call()
		giveBackHeap()
	})
	current.CompareAndSwap(s, nil)
	if err != nil {
		log.Printf("glass: the shell closed: %v", err)
		s.tell(func(r *core.Report) { r.Error = err.Error() })
	}
}

func safely(what string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("glass: closing the %s: %v", what, asError(r))
		}
	}()
	f()
}

// guard runs f on the UI thread. A lost graphics device is made again; anything else that fails ends the shell,
// which puts the taskbar back.
func (s *Shell) guard(f func()) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		err := asError(r)
		var h hresult
		if errors.As(err, &h) && h.lost() && !s.closing {
			log.Printf("glass: the graphics device is gone, making a new one: %v", err)
			s.timer(timerRebuild, 200*time.Millisecond)
			s.stale, s.lost = true, true
			return
		}
		if s.failed == nil {
			s.failed = err
		}
		s.closing = true
		procPostQuitMessage.Call(1)
	}()
	f()
}

// follow keeps the state fresh, away from the UI thread: at most 30 times a second.
func (s *Shell) follow() {
	stop := s.opt.Host.Watch(func() {
		s.pace.rec.Tick(core.TickChanged, time.Now())
		select {
		case s.kick <- struct{}{}:
		default:
		}
	})
	defer stop()
	for {
		select {
		case <-s.done:
			return
		case <-s.kick:
		}
		from := clock()
		st := s.opt.Host.State()
		took := clock() - from
		s.pace.rec.Call(core.CallState, took)
		s.pace.rec.Work(took, time.Now())
		old := s.state.Swap(&st)
		// Most of what the PC and the agent report changes nothing that the shell has: a device's signal, a window that was
		// looked at again. The clock and the times that count from now have the tick of the minute.
		differs := !same(old, &st)
		if differs {
			s.do(s.update)
		} else {
			s.pace.rec.Tick(core.TickIdle, st.Now)
		}
		news := differs && fills(old, &st)
		s.do(func() {
			if news { // or the next panel would open with letters missing
				s.news()
			}
			if !s.warmed.IsZero() && time.Since(s.warmed) > warmAgain {
				s.warmed = time.Time{} // until it is done again
				s.warmAll(time.Second)
			}
		})
		select {
		case <-s.done:
			return
		case <-time.After(33 * time.Millisecond):
		}
	}
}

// news has the panels made ahead again, at once or when the making that is under way ends.
func (s *Shell) news() {
	if s.alarms.at[timerWarm] == 0 {
		s.warmAll(newsAfter)
	} else {
		s.outdated = true
	}
}

// same says whether two states show the same, whenever they were taken.
func same(a, b *core.State) bool {
	x := *a
	x.Now = b.Now
	return reflect.DeepEqual(&x, b)
}

// fills says whether a panel that is made ahead has other things in it now than before. A window's title or which one is in front
// is too little for that.
func fills(a, b *core.State) bool {
	apps := func(x, y core.App) bool {
		return x.ID == y.ID && x.Name == y.Name && x.Icon == y.Icon && x.Badge == y.Badge
	}
	song := func(m *core.Media) (s [3]string) { // not how far it is
		if m != nil {
			if s[0], s[1] = m.Title, m.Artist; m.Art != nil {
				s[2] = m.Art.Key
			}
		}
		return s
	}
	return !slices.EqualFunc(a.Apps, b.Apps, apps) || !reflect.DeepEqual(a.Notices, b.Notices) || !reflect.DeepEqual(a.Recent, b.Recent) ||
		!reflect.DeepEqual(a.Switches, b.Switches) || !reflect.DeepEqual(a.Devices, b.Devices) || (a.Media == nil) != (b.Media == nil) || song(a.Media) != song(b.Media)
}

// slide sends a slider's values, only the latest when the PC is slower than the finger.
func (s *Shell) slide() {
	for {
		select {
		case <-s.done:
			return
		case a := <-s.levels:
			if err := s.opt.Host.Act(a); err != nil {
				s.refused(a.Kind, err)
			}
		}
	}
}

// ---- settings ------------------------------------------------------------------------------------------

// applySettings starts and stops the takeovers off the UI thread: Explorer may take its time.
func (s *Shell) applySettings(set core.Settings) {
	openTakeover.Lock()
	defer openTakeover.Unlock()
	var hadStyle core.Style
	if !s.wait(func() {
		hadStyle = s.set.Style
		s.endPeek()
		if hadStyle != set.Style {
			s.desk.closeAll()
			s.desk.UI.Called = false
			s.scroll = map[string]map[string]float64{}
		}
		s.set = set
		s.watchCover()
		if s.light() != s.flat {
			s.stale = true
			s.rebuild(s.env)
			return
		}
		s.update()
		if hadStyle != set.Style {
			s.freeParked()
			s.warmAll(warmAfter)
		}
	}) {
		return
	}
	s.mu.Lock()
	tray, keys, ctl := s.tray, s.keys, s.ctl
	s.mu.Unlock()

	if keys != nil && (!set.TakeKeys || hadStyle != set.Style) { // before the taskbar, for which Explorer may take its time
		keys.Stop()
		keys = nil
	}
	trayErr, asItWas := "", false
	switch {
	case !set.HideTaskbar && (tray != nil || s.trayErr != nil):
		had := s.trayErr
		if tray != nil {
			s.trayErr = s.restore(tray)
		} else { // it didn't come back last time
			s.trayErr = s.recover(set.Dir)
		}
		if tray = nil; s.trayErr != nil {
			trayErr = s.trayErr.Error()
			if had == nil {
				s.do(func() { s.say(saidNotBack) })
			}
		}
		s.trayOn.Store(false)
	case set.HideTaskbar && tray == nil:
		s.trayOn.Store(false) // before there is one that can be shown
		t, err := core.StartTaskbar(set)
		if err != nil {
			log.Print(err)
			trayErr = err.Error()
		} else {
			s.trayErr = nil
		}
		tray = t
	default:
		asItWas = tray != nil
	}
	keyErr := ""
	if set.TakeKeys && keys == nil {
		k, err := core.StartKeys(ctl, wmKey, set.Style == core.Hub)
		if err != nil {
			log.Print(err)
			keyErr = err.Error()
		}
		keys = k
	}
	s.mu.Lock()
	alive := s.alive.Load()
	if alive {
		s.tray, s.keys = tray, keys
	}
	s.mu.Unlock()
	if !alive { // it ended meanwhile, without knowing these
		keys.Stop()
		if err := s.restore(tray); err != nil {
			s.tell(func(r *core.Report) { r.Tray = err.Error() })
		}
		return
	}
	s.do(func() { keys.Pause(s.full); s.trayIs(s.trayShows()) })
	s.tell(func(r *core.Report) {
		if r.Style, r.Keys = set.Style, keyErr; !asItWas {
			r.Tray = trayErr
		}
	})
}

// saidNotBack is what the user reads then. The report has core.ErrNotBack's own words, by which run knows it.
const saidNotBack = "Windows did not take its taskbar back. Turn the shell off and on, or restart Explorer."

// notBack tells that the Windows taskbar doesn't come though it was asked for.
func (s *Shell) notBack(err error) {
	s.tell(func(r *core.Report) { r.Tray = err.Error() })
	s.say(saidNotBack)
}

// back forgets that: Explorer has done since what it was asked for. Anything else the report says of the taskbar stays.
func (s *Shell) back() {
	s.tell(func(r *core.Report) {
		if strings.Contains(r.Tray, core.ErrNotBack.Error()) {
			r.Tray = ""
		}
	})
}

// trayShows says whether the Windows taskbar is on the screen for good, not for a look: nobody hides it, or the user has it shown.
func (s *Shell) trayShows() bool {
	tray, _ := s.takeovers()
	return tray == nil || s.trayOn.Load()
}

// trayIs takes note of the Windows taskbar coming or going: the shell makes room for it.
func (s *Shell) trayIs(there bool) {
	if s.trayGone == !there {
		return
	}
	s.trayGone = !there
	s.timer(timerRebuild, 250*time.Millisecond) // when Explorer has done it
}

var openTakeover sync.Mutex

// takeovers gives what applySettings started. For the UI thread.
func (s *Shell) takeovers() (*core.Taskbar, *core.Keys) {
	s.lock()
	defer s.mu.Unlock()
	return s.tray, s.keys
}

// ---- the picture ---------------------------------------------------------------------------------------

func (s *Shell) freeScene() {
	for _, f := range s.surfaces {
		s.freeSurface(f)
	}
	s.surfaces = map[string]*surface{}
	s.freeParked()
	for _, e := range s.edges {
		destroyWindow(e.hwnd)
	}
	destroyWindow(s.eat)
	s.edges, s.edge, s.eat = nil, nil, 0
	s.hover, s.press, s.shined, s.dragging, s.inside = spot{}, spot{}, spot{}, false, false
}

// lookAround reads the screen and Windows' settings again and makes everything again when they are others. Reading them can take
// a second: while a display wakes up or is plugged in Windows answers nobody, and Explorer is asked too. So another thread does it.
// One that began earlier may end later: only the latest counts.
func (s *Shell) lookAround() {
	s.looks++
	s.newScreens()
	look, gone, readEnv := s.looks, s.trayGone, s.readEnv
	elsewhere(func() {
		env := readEnv(gone)
		s.do(func() {
			switch {
			case look != s.looks || gone != s.trayGone: // another one is on its way
				return
			case s.stale && !s.lost && env == s.env && s.moves() && s.allStand(): // the PC is awake, and somebody was faster: not under his hands
				s.timer(timerRebuild, warmAfter)
			case env != s.env || s.stale || !s.allStand():
				s.remakeSoon(env)
				s.checkFull()
			case s.astray: // it came back as it was
				s.comeBack()
			case s.light() == s.flat:
			case s.inUse():
				s.timer(timerRebuild, time.Second)
			case s.moves():
				s.timer(timerRebuild, warmAfter)
			default:
				s.remakeSoon(env)
			}
		})
	})
}

// elsewhere runs f on another thread that has the pixels of the UI thread, for what may have to wait for Windows or another program.
func elsewhere(f func()) {
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		old, _, _ := procSetThreadDpiContext.Call(^uintptr(3))
		defer procSetThreadDpiContext.Call(old)
		f()
	}()
}

// strayed notices that the main screen is no longer the one that all is made for. Nothing of the shell shows then until
// lookAround has settled it: a bar as wide as the last screen is half a bar on this one. What is asked for meanwhile stays asked for.
func (s *Shell) strayed() bool {
	if s.k == nil || s.rebuilding || s.readGeo() == s.env.geometry() {
		return s.astray
	}
	if !s.astray {
		s.astray = true
		in := s.pace.Enter(core.PhaseWindows)
		for _, f := range s.surfaces {
			s.dropThumbs(f)
			procShowWindow.Call(f.input, 0)
			procShowWindow.Call(f.hwnd, 0)
		}
		for _, e := range s.edges {
			procShowWindow.Call(e.hwnd, 0)
		}
		s.pace.Enter(in)
	}
	s.timerBy(timerRebuild, strayFor)
	return true
}

// comeBack shows again what strayed hid: the screen is the one it was.
func (s *Shell) comeBack() {
	s.astray = false
	s.restack()
	for _, e := range s.edges {
		if !e.aside {
			procShowWindow.Call(e.hwnd, 4)
		}
	}
	s.checkFull()
	s.update()
	s.warmAll(warmAfter)
	s.shownAgain()
	s.runHeld()
}

// shownAgain looks for the pointer after a time in which nothing showed. Whatever it did then no window has told, and what it held open would
// stay for good.
func (s *Shell) shownAgain() {
	if s.blind() || s.dragging || s.press != (spot{}) {
		return
	}
	if s.inside && !s.over(s.cursor()) {
		s.isOff()
	}
	if s.desk.Called || len(s.desk.hover) > 0 {
		s.timer(timerLeave, leaveAfter)
	}
	s.resting = false // its time begins anew too: what is left of it may be over before anyone has seen the style
	s.restSoon()
}

// ---- keys that come while nothing shows ----------------------------------------------------------------

// After a wake the glass is made again, in many turns, or the main screen is another one for a moment. What is typed then is for what will
// show: Enter for the chosen app, Alt+Tab for the windows in the hub. So it waits for that, all of it in its order.

// heldKey is a message of the control window that waits.
type heldKey struct {
	msg    uint32
	wp, lp uintptr
	at     time.Duration // when it was pressed
	by     string
}

// maxHeld is more than anyone types in the time that takes.
const maxHeld = 256

// blind says that nothing of the shell shows for the moment, whatever is open: keys find nothing to work on.
func (s *Shell) blind() bool { return s.making != 0 || s.rebuilding || s.lost || s.astray }

// hold keeps a message for later; false: it isn't one of those that can wait.
func (s *Shell) hold(msg uint32, wp, lp uintptr) bool {
	by := "key"
	switch msg {
	case wmKey, wmHotkey, wmChar, wmKeyDown, wmKeyUp, wmSysKeyDown, wmSysKeyUp:
	case wmActivate:
		if wp&0xFFFF != 0 || !s.keyboard {
			return true
		}
		s.lostKeyboard() // at once: a panel that is asked for after this click takes it again
		by = ""
	default:
		return false
	}
	if len(s.held) < maxHeld {
		s.held = append(s.held, heldKey{msg, wp, lp, clock() - messageAge(), by})
	}
	// Who presses Win types on at once. The panel comes later, but what is typed is for it, not for the program in front.
	if s.wantsKeyboard() != s.keyboard {
		if s.rebuilding {
			s.timer(timerKeys, 0)
		} else {
			s.takeKeyboard()
		}
	}
	return true
}

// soon is what will be open, and whether a full-screen app will hide it, once all that waits is answered: as far as the keyboard goes.
func (s *Shell) soon() (desk, bool) {
	d, full, n := s.desk, s.full, s.numbers
	d.hover = maps.Clone(d.hover)
	toggle := func(panel string) {
		if d.toggle(panel); d.IsOpen(panel) {
			full = false
		}
	}
	for _, m := range s.held {
		switch m.msg {
		case wmActivate:
			if !d.switching {
				d.closeAll()
			}
		case wmHotkey:
			if hub, away := s.flips(&d); !d.Hidden && !full && !away {
				d.closeAll()
				d.Hidden, d.Called = true, false
			} else {
				if d.Hidden, d.Called, full = false, true, false; hub {
					d.open(core.PanelHub, false)
				}
			}
		case wmChar:
			if slices.ContainsFunc(d.Open, takesText) {
				d.typed(rune(m.wp))
			}
		case wmKeyDown:
			if m.wp != 0x1B {
				break
			}
			if d.Query != "" {
				d.Query = ""
			} else {
				d.closeAll()
			}
		case wmKey:
			switch k := core.KeyMsg(m.wp); k {
			case core.KeyWinDown:
				n.down()
			case core.KeyWinOver:
				n.over()
			case core.KeyToggle:
				if n.tap() {
					toggle(s.winPanel())
				}
			case core.KeyActions, core.KeyNotices, core.KeyOverview:
				n.over()
				toggle(core.KeyPanel(s.set.Style, k))
			case core.KeyNext, core.KeyPrev:
				d.open(core.PanelHub, false)
				d.switching = true
			case core.KeySwitch, core.KeyCancel:
				if d.switching {
					d.closeAll()
				}
			}
		}
	}
	return d, full
}

// runHeld answers what was held, once something shows. What makes the shell blind again on the way leaves the rest for the next time.
func (s *Shell) runHeld() {
	rest := s.held
	s.held = nil
	for len(rest) > 0 && !s.closing && !s.blind() {
		m := rest[0]
		rest = rest[1:]
		if s.pace.On() && m.by != "" { // it counts from when it was pressed
			s.pace.input, s.pace.queue, s.pace.by, s.pace.wait = m.at, max(0, s.pace.from-m.at), m.by, 0
		}
		s.guard(func() {
			if m.msg == wmActivate {
				s.clickedElsewhere()
			} else {
				s.answer(m.msg, m.wp, m.lp)
			}
		})
	}
	if s.held = append(rest, s.held...); !s.closing {
		s.grabKeyboard() // it was taken for what would come: it goes back when nothing did
	}
}

// stands says whether a surface is where its frame wants it. Windows moves windows itself when a screen goes, and not back.
func (s *Shell) stands(f *surface) bool {
	is := placed{window: windowRect(f.hwnd), scale: f.st.scale}
	is.x, is.y = f.st.top.pos.goal()
	is.w, is.h = f.st.top.size.goal()
	return is == placeOf(f.R, s.env.mon, s.env.area, s.env.scale()) && s.takesThere(f)
}

// takesThere says the same of the window that takes the pointer.
func (s *Shell) takesThere(f *surface) bool {
	return len(f.shape) == 0 || windowRect(f.input) == bounds(f.shape)
}

func (s *Shell) allStand() bool {
	for _, f := range s.surfaces {
		if f.gone == 0 && !s.stands(f) {
			return false
		}
	}
	return !slices.ContainsFunc(s.edges, func(e *edge) bool { return windowRect(e.hwnd) != e.r })
}

// putOff keeps a message of the control window that comes during a rebuild for after it; false: it is nobody's.
func (s *Shell) putOff(msg uint32, wp, lp uintptr) bool {
	if s.hold(msg, wp, lp) {
		return true
	}
	switch msg {
	case wmDo: // what it is about stays in todo, and rebuild asks for it again
	case wmAppBar, wmDisplayChange, wmDpiChanged, wmSettingChange, wmPowerBroadcast, wmSessionChange:
		s.do(func() { s.control(msg, wp, lp) })
	default:
		return false
	}
	return true
}

// rebuild makes everything again for another screen, theme or graphics device, in one turn.
func (s *Shell) rebuild(env screenEnv) {
	defer s.pace.Enter(s.pace.Enter(core.PhaseRebuild))
	if s.tearDown(env) {
		s.ready()
		s.made()
		if len(s.held) > 0 { // in a turn of their own
			s.timer(timerMake, 0)
		}
	}
}

// remakeSoon does the same in many short turns, as when the PC wakes up: in one it takes 60 ms and more, and a key pressed then would wait
// for all of it. Nothing shows until the panels are made, as with ready; what is asked for meanwhile comes then.
func (s *Shell) remakeSoon(env screenEnv) {
	defer s.pace.Enter(s.pace.Enter(core.PhaseRebuild))
	if s.tearDown(env) {
		s.getReady()
		s.making = clock() + readyIn
		s.timer(timerMake, 0)
	}
}

// makeMore is one of those turns.
func (s *Shell) makeMore() {
	if s.lost { // another rebuild is on its way
		return
	}
	if s.making == 0 { // done otherwise
		s.runHeld()
		return
	}
	if !s.full && !s.astray && s.warmed.IsZero() && clock() < s.making {
		s.warm()
		s.timer(timerMake, 0)
		return
	}
	s.made()
	s.runHeld()
}

// made shows what a rebuild has made.
func (s *Shell) made() {
	s.making = 0
	s.pace.takeUp()
	s.update()
	s.warmAll(warmAfter)
	s.shownAgain()
}

// tearDown takes everything down and begins again with nothing; false: there is no screen right now.
func (s *Shell) tearDown(env screenEnv) bool {
	if env.mon.r <= env.mon.l || env.mon.b <= env.mon.t {
		s.timer(timerRebuild, time.Second)
		return false
	}
	if s.tearing != nil {
		s.tearing()
	}
	s.making = 0
	s.stale, s.lost, s.astray, s.rebuilding = false, false, false, true
	done := func() {
		if s.rebuilding = false; s.todo.Load() != nil {
			procPostMessageW.Call(s.ctl, wmDo, 0, 0)
		}
	}
	defer func() {
		if s.rebuilding {
			done()
		}
	}()
	s.endPeek()
	s.freeScene()
	s.i.close()
	s.k.close()
	s.env = env
	s.desk.At, s.came, s.stand = core.Point{}, came{}, core.Rect{} // places on the last screen
	if s.look.Screen != env.key() {
		s.look = core.ReadLook(s.set.Dir, env.key())
		s.look.Retry(time.Now())
	}
	s.flat = s.light()
	s.k = newCompositor(env.still, clock)
	var err error
	if s.i, err = newInk(s.k, true); err != nil {
		panic(err)
	}
	s.i.work = &s.pace.Work
	done()
	return true
}

// now is the state with what the shell knows better than the host.
func (s *Shell) now() core.State {
	st := *s.state.Load()
	st.Now = time.Now()
	st.FullScreen, st.Covered = s.full, s.covered
	st.ReduceMotion = st.ReduceMotion || s.env.still
	st.Results = s.results
	hold := func(name string, l *core.Level) {
		h, ok := s.level[name]
		if !ok {
			return
		}
		if !(s.dragging && s.dragged() == name) && (time.Now().After(h.until) || math.Abs(l.Value-h.v) < 0.01 && *l == l.Moved(l.Value)) {
			delete(s.level, name)
			return
		}
		*l = l.Moved(h.v)
	}
	hold("bright", &st.Bright)
	hold("volume", &st.Volume)
	return st
}

func (s *Shell) dragged() string {
	if n := s.node(s.press); n != nil {
		return n.Drag
	}
	return ""
}

func (s *Shell) node(at spot) *core.Node {
	if p := s.place(at); p != nil {
		return p.Node
	}
	return nil
}

func (s *Shell) place(at spot) *place {
	f := s.surfaces[at.surface]
	if f == nil || at.key == "" {
		return nil
	}
	for i := range f.places {
		if f.places[i].Key == at.key {
			return &f.places[i]
		}
	}
	return nil
}

// update asks the scene for the frame of this moment and puts the difference on the screen.
func (s *Shell) update() {
	if s.making != 0 {
		s.pace.putOff()
		s.grabKeyboard()
		return
	}
	if s.closing || s.k == nil {
		return
	}
	if s.blind() {
		s.grabKeyboard()
		return
	}
	s.endVisit()
	s.notice()
	from := clock()
	defer func() { s.pace.rec.Call(core.CallUpdate, clock()-from) }()
	st := s.now()
	s.k.still = st.ReduceMotion
	in := s.desk.In()
	if !in {
		s.desk.At = core.Point{} // small again: the next growth is another one
		s.unstirred = false
	} else if !s.wasIn {
		s.calledAt = clock()
		s.timer(timerStrip, stoodFor)
	}
	s.wasIn = in
	s.restEdges()
	ui := s.desk.UI
	ui.Hidden = ui.Hidden || s.full
	ui.Pointer = s.pointer
	ui.Hover, ui.Press = s.hover.key, s.press.key
	edits := s.i.edits
	s.i.until = clock() + inkFor // a movement doesn't wait for letters
	was := s.pace.Enter(core.PhaseScene)
	f := s.opt.Scene(s.set, s.env.screen(), st, ui)
	s.pace.Enter(core.PhaseDiff)
	defer s.pace.Enter(was)
	s.stand = f.Place
	if s.peek.on {
		f = clearOf(f, s.logicalBox(s.peekBar))
	}
	if ui.Hidden {
		f.Surfaces = nil
		if s.full {
			f.HotEdges = nil
		}
	}
	playing := st.Media != nil && st.Media.Playing
	here := map[string]bool{}
	added := false
	for _, want := range f.Surfaces {
		if want.Root == nil || here[want.ID] {
			continue
		}
		here[want.ID] = true
		old := s.surfaces[want.ID]
		if old == nil {
			s.surfaces[want.ID] = s.openSurface(want, playing)
			added = true
			continue
		}
		added = added || old.gone != 0 // it comes back: restack shows its windows
		s.changeSurface(old, want, playing)
	}
	for id, old := range s.surfaces {
		if !here[id] && old.gone == 0 {
			s.sink(old)
		}
	}
	for id, f := range s.surfaces { // a lifted node may have been told to go home
		if at := s.hover; at.surface == id && f.gone == 0 {
			f.st.touch(at.key, true, s.press == at)
		}
	}
	// Style B's tabs stand on the edge itself: they lie over the strip there, or its two rows would take the pointer from them.
	if made := s.showEdges(f.HotEdges); added || made && in {
		s.restack()
	}
	s.settleInputs()
	s.sweepSoon()
	s.thumbsSoon()
	s.inkSoon()
	s.grabKeyboard()
	s.restSoon()
	s.rehover()
	if see := sightOf(s.desk.UI, ui.Hidden); see != s.seeing {
		s.pages.tell(s.seeing.pageTells(see))
		s.seeing = see
	}

	glass, device := "glass", "hardware"
	if s.env.opaque {
		glass = "opaque"
	} else if s.flat {
		glass = "light"
	} else if s.k.plain {
		glass = "plain"
	}
	if s.i.software {
		device = "software"
	}
	if old := s.seen.Load(); old == nil || *old != (surroundings{s.env, s.set, s.look, glass, device}) {
		if old == nil || old.glass != glass || old.set.Style != s.set.Style {
			s.pace.rec.NewEra(glass == "light" || glass == "opaque")
		}
		s.seen.Store(&surroundings{s.env, s.set, s.look, glass, device})
		s.tell(func(r *core.Report) { r.Glass, r.Device = glass, device })
	}
	s.pace.rec.Tick(core.TickUpdate, st.Now)
	if s.i.edits == edits {
		s.pace.rec.Tick(core.TickSame, st.Now)
	}

	next := st.Now.Truncate(time.Minute).Add(time.Minute)
	if f.Next.After(st.Now) && f.Next.Before(next) {
		next = f.Next
	}
	if !next.Equal(s.minute) {
		s.minute = next
		s.timer(timerTick, time.Until(next)+5*time.Millisecond)
	}
}

// light says that the glass should have no blur: the user wants it so, or this PC has no time for it now.
func (s *Shell) light() bool { return s.set.Light || s.look.Light }

func (s *Shell) px(v float64) float64 { return math.Round(v * s.env.scale()) }

// makeSurface builds a surface, out of sight.
func (s *Shell) makeSurface(want core.Surface) *surface {
	f := &surface{Surface: want, thumbs: map[string]thumb{}}
	in := s.pace.Enter(core.PhaseWindows)
	f.hwnd = newGlassWindow(s.env.mon)
	f.input = newInputWindow()
	t := newObj("CreateDesktopWindowTarget", s.k.desktop, 3, f.hwnd, 0)
	f.target = mustQuery(t, &iidTarget)
	release(t)
	s.pace.Enter(in)
	s.stageOf(f, want.Root)
	must("SetRoot", call(f.target, 7, uintptr(f.st.top.v)))
	return f
}

func (s *Shell) stageOf(f *surface, root *core.Node) {
	f.st = newStage(s.k, s.i, &s.pace.Work, s.env.scale(), look{opaque: s.env.opaque, light: s.flat})
	f.st.top.setSize(s.px(f.R.W), s.px(f.R.H))
	f.st.apply(root, true)
}

// freshen brings a surface that is out of sight up to date, without any movement.
func (s *Shell) freshen(f *surface, want core.Surface) {
	jump := s.k.jump
	s.k.jump = true
	defer func() { s.k.jump = jump }()
	f.Surface = want
	f.st.top.setSize(s.px(want.R.W), s.px(want.R.H))
	s.host(f)
	f.st.apply(want.Root, false)
	f.st.sweep(math.MaxInt64)
}

func (s *Shell) openSurface(want core.Surface, playing bool) *surface {
	// It moves first. A picture that isn't ready comes right after, a frame or two later: one alone can take 40 ms on a slow PC.
	until := s.i.until
	s.i.until = 1
	defer func() { s.i.until = until }()
	f := s.parked[want.ID]
	delete(s.parked, want.ID)
	if f != nil && (windowRect(f.hwnd) != glassBox(s.env.mon) || f.st.scale != s.env.scale()) { // Windows has moved it, or it is of another screen
		s.freeSurface(f)
		f = nil
	}
	if f != nil {
		if !s.takesThere(f) {
			f.shape = nil
		}
		s.freshen(f, want)
	} else {
		f = s.makeSurface(want)
	}
	f.gone, f.born, f.calm, f.fresh = 0, clock(), 0, true
	f.st.setPlaying(playing)
	top := f.st.top
	s.locate(f)

	x, y := s.origin(want.R)
	from := comesFrom(want)
	switch {
	case s.k.still:
		top.setOffset(x, y)
		top.setZoom(1)
		top.setOpacity(core.FadeHead)
		f.calm = clock() + top.fadeTo(1, core.FadeStill)
	case from == want.R:
		top.setOffset(x, y)
		top.setZoom(1)
		top.setOpacity(core.FadeHead)
		f.calm = clock() + top.fadeTo(1, core.FadeOpen)
	case !from.Empty():
		s.aim(f)
		top.setOffset(x, y)
		top.setZoom(s.seed(want))
		top.setOpacity(core.FadeHead)
		top.zoomTo(1, core.FeelOpen)
		top.fadeTo(1, core.FadeOpen)
	default:
		dx, dy := slidesFrom(want.R, s.env.screen())
		top.setZoom(1)
		top.setOpacity(core.FadeHead)
		top.setOffset(x+s.px(dx), y+s.px(dy))
		top.moveTo(x, y, core.FeelOpen)
		top.fadeTo(1, core.FadeOpen)
	}
	return f
}

// rests is when a surface and all in it stand still: nothing of it is a pixel off its place any more.
func (f *surface) rests() time.Duration { return f.within(1) }

// nearly is when a surface is as good as in its place.
func (f *surface) nearly() time.Duration { return f.within(nearPx) }

// within is from when on nothing of a surface is more than px pixels off its place.
func (f *surface) within(px float64) time.Duration {
	top := f.st.top
	w, h := top.size.goal()
	at := max(f.calm, top.zoom.rests(px/reach(top.cx, top.cy, w, h)), top.pos.rests(px))
	if f.gone != 0 && f.faded != 0 { // Windows draws no more pictures of what is clear, and none is missing
		return min(at, f.faded)
	}
	return at
}

// origin is where a surface starts in its window, which covers the whole monitor.
func (s *Shell) origin(r core.Rect) (x, y float64) {
	return s.px(r.X) + float64(s.env.area.l-s.env.mon.l), s.px(r.Y) + float64(s.env.area.t-s.env.mon.t)
}

// aim lets the surface grow around what holds still, else around the middle of what it comes out of.
func (s *Shell) aim(f *surface) {
	at := growsAround(f.Surface)
	f.st.top.setCenter(s.px(at.X), s.px(at.Y))
}

// seed is the size a surface starts with, as a part of its own: about that of what it comes out of.
func (s *Shell) seed(w core.Surface) float64 {
	from := comesFrom(w)
	return math.Max(0.3, math.Min(0.85, math.Max(from.W/math.Max(1, w.R.W), from.H/math.Max(1, w.R.H))))
}

// away is how far a surface has to go to be off the screen, over the nearest edge, and past px further.
func (s *Shell) away(r core.Rect, past float64) (dx, dy float64) {
	x, y, way := overEdge(r, s.env.screen())
	return x * s.px(way+past), y * s.px(way+past)
}

func (s *Shell) changeSurface(f *surface, want core.Surface, playing bool) {
	top := f.st.top
	back := f.gone != 0
	moved := f.R != want.R || back
	// The island and its pill are one surface: it closes by getting smaller, and that has no bounce.
	feel, parts := core.FeelOpen, core.FeelMove
	if !back && want.R.W*want.R.H < f.R.W*f.R.H {
		feel, parts = core.FeelClose, core.FeelClose
	}
	f.Surface = want
	if back {
		f.gone = 0
		f.born, f.fresh = clock(), true
	}
	f.st.setPlaying(playing)
	f.st.feel = parts
	s.host(f)
	f.st.apply(want.Root, false)
	f.st.feel = core.FeelMove
	if moved {
		top.sizeTo(s.px(want.R.W), s.px(want.R.H), feel)
		x, y := s.origin(want.R)
		top.moveTo(x, y, feel)
		f.calm = max(f.calm, top.size.rests(0.5))
	}
	if back {
		top.zoomTo(1, core.FeelOpen)
		f.calm = max(f.calm, clock()+top.fadeTo(1, core.FadeOpen))
	}
	s.locate(f)
	s.loosen(f)
}

// loosen takes away the previews whose place changed: Windows draws them, so they can't move along. They come again when
// all stands.
func (s *Shell) loosen(f *surface) {
	var ids []uint64
	for k, t := range f.thumbs {
		if p := s.place(spot{f.ID, k}); p == nil || s.inWindow(p.r) != t.at {
			ids = append(ids, t.id)
			delete(f.thumbs, k)
			f.calm = max(f.calm, clock()+core.FeelMove.Spring(0, 1000).Settle(1))
		}
	}
	if len(ids) > 0 {
		defer s.pace.Enter(s.pace.Enter(core.PhaseThumbs))
		s.picturesOf().drop(ids...)
	}
}

// inWindow is a place on the screen in the px of the windows that draw.
func (s *Shell) inWindow(r core.Rect) box4 {
	b, m := s.phys(r), s.env.mon
	return box4{b.l - m.l, b.t - m.t, b.r - m.l, b.b - m.t}
}

// sink sends a surface back to where it came from. Its window goes when it has arrived.
func (s *Shell) sink(f *surface) {
	s.dropThumbs(f) // before anything moves: a preview is never without its panel
	top := f.st.top
	f.blocked, f.aside, f.lingers = nil, false, 0
	if f.Small && s.desk.In() { // it grows: a click on it that waits already, or is on its way, is for the same button of the whole one
		s.handOn(f.input, takeClicks(f.input), windowRect(f.input))
		f.lingers = clock() + lingerFor
	}
	var d time.Duration
	f.faded = 0
	from := comesFrom(f.Surface)
	switch {
	case s.k.still:
		d = top.fadeTo(0, core.FadeStill)
		f.faded = clock() + d
	case from == f.R:
		d = top.fadeTo(0, core.FadeClose)
		f.faded = clock() + d
	case !from.Empty():
		s.aim(f)
		top.zoomTo(s.seed(f.Surface), core.FeelClose)
		d = top.fadeTo(0, core.FadeClose)
		f.faded = clock() + d
	default:
		dx, dy := s.away(f.R, 30) // its shadow too
		x, y := s.origin(f.R)
		top.moveTo(x+dx, y+dy, core.FeelClose)
		d = max(top.pos.x.Settle(1), top.pos.y.Settle(1))
	}
	f.gone = clock() + d + 40*time.Millisecond
	f.st.setPlaying(false)
	if s.hover.surface == f.ID {
		f.st.touch(s.hover.key, false, false)
		s.hover = spot{}
	}
	if s.inside && s.on == f.ID { // its window goes, and nobody would say that the pointer left it
		s.isOff()
		s.timer(timerLeave, leaveAfter)
	}
	if s.press.surface == f.ID {
		s.press, s.dragging = spot{}, false
	}
	if s.shined.surface == f.ID {
		f.st.shine(s.shined.key, 0, 0, false)
		s.shined = spot{}
	}
}

// settleInputs makes the input windows what the surfaces are by now, whatever happened to them on the way here: what stands takes the
// pointer, what sank doesn't. It comes after restack: what sinks gives up the pointer only when what comes in its place has it, for a click
// between the two would find the program below, and be lost.
func (s *Shell) settleInputs() {
	defer s.pace.Enter(s.pace.Enter(core.PhaseWindows))
	lost := false
	for id, f := range s.surfaces {
		lingers := f.gone != 0 && f.lingers > clock()
		if lingers {
			s.timerBy(timerAside, f.lingers-clock())
		}
		there := slices.Equal(f.shape, f.blocked) && s.takesThere(f)
		switch settle(takesPointer(f.blocked, f.gone != 0, f.aside), windows.IsWindowVisible(windows.HWND(f.input)), there, lingers) {
		case inputHides:
			procShowWindow.Call(f.input, 0)
		case inputMoves:
			log.Printf("glass: %s took the pointer in another place than its own", id)
			f.shape = f.blocked
			cutWindow(f.input, f.shape)
			lost = true
		case inputShows:
			log.Printf("glass: %s stood without taking the pointer", id)
			lost = true
		}
	}
	if lost {
		s.restack()
	}
}

// park keeps a surface that has sunk for the next time.
func (s *Shell) park(f *surface) {
	defer s.pace.Enter(s.pace.Enter(core.PhaseWindows))
	procShowWindow.Call(f.hwnd, 0)
	procShowWindow.Call(f.input, 0)
	jump := s.k.jump
	s.k.jump = true
	for list := range s.scroll[f.ID] {
		f.st.scrollTo(list, 0)
	}
	s.k.jump = jump
	f.gone = 0
	s.cutAhead(f) // without its strip: that is for a style that stands
	s.parked[f.ID] = f
}

func (s *Shell) freeParked() {
	for id, f := range s.parked {
		s.freeSurface(f)
		delete(s.parked, id)
	}
}

func (s *Shell) freeSurface(f *surface) {
	s.dropThumbs(f)
	f.st.free()
	if f.target != nil {
		call(f.target, 7, 0)
		if c, err := query(f.target, &iidClosable); err == nil {
			call(c, 6)
			release(c)
		}
		release(f.target)
	}
	destroyWindow(f.input)
	destroyWindow(f.spare.input)
	destroyWindow(f.hwnd)
}

// sweep puts away what has sunk and frees what has faded.
func (s *Shell) sweep() {
	now := clock()
	for id, f := range s.surfaces {
		if f.gone != 0 && f.gone <= now {
			s.park(f)
			delete(s.surfaces, id)
			delete(s.scroll, id)
		}
	}
	s.sweepSoon()
}

func (s *Shell) sweepSoon() {
	now, next := clock(), time.Duration(0)
	sooner := func(t time.Duration) {
		if t != 0 && (next == 0 || t < next) {
			next = t
		}
	}
	for _, f := range s.surfaces {
		sooner(f.gone)
		sooner(f.st.sweep(now))
	}
	if next != 0 {
		s.timer(timerSweep, next-now+time.Millisecond)
	}
	for _, f := range s.parked {
		if f.st.came && len(f.st.lent) == 0 { // as they were on the screen: up to date again for the next time
			f.st.came = false
			s.news()
		}
	}
}

// restack shows the surfaces over each other by their order, and what takes the pointer over all of them.
func (s *Shell) restack() {
	defer s.pace.Enter(s.pace.Enter(core.PhaseWindows))
	list := make([]*surface, 0, len(s.surfaces))
	for _, f := range s.surfaces {
		list = append(list, f)
	}
	slices.SortFunc(list, func(a, b *surface) int {
		if a.Order != b.Order {
			return a.Order - b.Order
		}
		return int(a.born - b.born)
	})
	slices.Reverse(list)
	hs := make([]uintptr, 0, 2*len(list))
	for _, f := range list {
		f.fresh = false
		if takesPointer(f.blocked, f.gone != 0, f.aside) {
			hs = append(hs, f.input)
		}
	}
	for _, f := range list {
		hs = append(hs, f.hwnd)
	}
	stackWindows(hs)
}

func (s *Shell) phys(r core.Rect) box4 {
	k, m := s.env.scale(), s.env.area
	return box4{m.l + int32(math.Floor(r.X*k)), m.t + int32(math.Floor(r.Y*k)), m.l + int32(math.Ceil((r.X+r.W)*k)), m.t + int32(math.Ceil((r.Y+r.H)*k))}
}

// locate works out where a surface's nodes are and gives its input window that shape.
func (s *Shell) locate(f *surface) {
	for _, it := range f.st.items { // a list may have become shorter
		if y := s.scroll[f.ID][it.Key]; y > 0 && it.Node.Scroll && y > scrollEnd(it.Node) {
			s.scroll[f.ID][it.Key] = scrollEnd(it.Node)
			f.st.scrollTo(it.Key, scrollEnd(it.Node))
		}
	}
	f.places = layout(f.Surface, f.st.items, s.scroll[f.ID])
	rs := s.solid(f)
	if b := s.stripOf(f); !b.empty() {
		rs = append(rs, b)
	}
	if !slices.Equal(rs, f.blocked) {
		if len(f.blocked) == 0 && f.hovers() && !s.hasNotch() {
			if f.rested = slices.ContainsFunc(rs, s.under(s.cursor())); f.rested {
				s.timer(timerAside, asideFor)
			}
		}
		f.blocked = rs
		defer s.pace.Enter(s.pace.Enter(core.PhaseShape))
		if len(rs) > 0 && slices.Equal(rs, f.shape) { // it was only hidden
			if !f.fresh {
				procShowWindow.Call(f.input, 4)
			}
			return
		}
		f.aside = false
		if f.gone == 0 && len(rs) > 0 && s.swapInput(f, rs) {
			return
		}
		if f.shape = rs; f.fresh && len(rs) > 0 {
			cutWindow(f.input, rs)
		} else {
			clicks, at := takeClicks(f.input), windowRect(f.input)
			shapeWindow(f.input, rs)
			s.handOn(f.input, clicks, at)
		}
		if f.spare.input != 0 && s.alarms.at[timerWarm] == 0 { // the part has another size now, as when the clock gets wider: so has its spare
			s.timer(timerWarm, warmAfter)
		}
	}
}

// solid is where a surface takes the pointer, in px of the screen.
func (s *Shell) solid(f *surface) (rs []box4) {
	m := s.env.area
	for _, r := range solid(f.places) {
		b := s.phys(r)
		b = box4{max(b.l, m.l), max(b.t, m.t), min(b.r, m.r), min(b.b, m.b)}
		if b.l < b.r && b.t < b.b {
			rs = append(rs, b)
		}
	}
	return rs
}

// cutAhead gives a parked surface's input window its shape, which costs as much as all the rest of an opening.
func (s *Shell) cutAhead(f *surface) {
	f.places = layout(f.Surface, f.st.items, nil)
	if rs := s.solid(f); len(rs) > 0 && !slices.Equal(rs, f.shape) {
		defer s.pace.Enter(s.pace.Enter(core.PhaseShape))
		if f.spare.has(rs) {
			f.trade(&f.spare)
			return
		}
		cutWindow(f.input, rs)
		f.shape = rs
	}
}

// ---- the screen's edges --------------------------------------------------------------------------------

// showEdges says whether it made new ones.
func (s *Shell) showEdges(want []core.Edge) bool {
	if len(want) == len(s.edges) {
		same := true
		for i, e := range want {
			same = same && e == s.edges[i].Edge
		}
		if same {
			return false
		}
	}
	defer s.pace.Enter(s.pace.Enter(core.PhaseShape))
	for _, e := range s.edges {
		destroyWindow(e.hwnd)
	}
	s.edges = nil
	if s.edge != nil { // the pointer is on it, and will never be reported as leaving it
		s.edge, s.inside = nil, false
		s.timer(timerLeave, 3*leaveAfter)
	}
	const thick = 2
	under, waits := s.under(s.cursor()), false
	for _, e := range want {
		r, m := s.phys(e.Span), s.env.area
		r = box4{max(r.l, m.l), max(r.t, m.t), min(r.r, m.r), min(r.b, m.b)}
		switch e.Edge {
		case "top":
			r.t, r.b = m.t, m.t+thick
		case "bottom":
			r.t, r.b = m.b-thick, m.b
		case "left":
			r.l, r.r = m.l, m.l+thick
		case "right":
			r.l, r.r = m.r-thick, m.r
		default:
			continue
		}
		if r.l >= r.r || r.t >= r.b {
			continue
		}
		h := newInputWindow()
		shapeWindow(h, []box4{r})
		s.edges = append(s.edges, &edge{Edge: e, hwnd: h, r: r, rested: under(r)})
		waits = waits || under(r)
	}
	if waits {
		s.timer(timerAside, asideFor)
	}
	return len(s.edges) > 0
}

const (
	abmNew       = 0
	abmRemove    = 1
	abnFull      = 2
	stoodFor     = 200 * time.Millisecond // from then on what is between a style and its edge is the style's
	strayFor     = 120 * time.Millisecond
	lingerFor    = 50 * time.Millisecond // a click that Windows has given to the small form already finds it
	keyStays     = 3 * time.Second       // a key brought the style in: time for the pointer to get there
	flyAfter     = 260 * time.Millisecond
	holdLevelFor = 1500 * time.Millisecond
	inkFor       = 10 * time.Millisecond // of drawing letters and pictures at a time
	inkAhead     = 2 * time.Millisecond  // the same ahead of time: one that takes long, 45 ms on a slow PC, then has a turn nearly to itself
	warmAfter    = 150 * time.Millisecond
	newsAfter    = 700 * time.Millisecond
	readyIn      = 400 * time.Millisecond // of making panels before the style shows, at most: a slow PC makes the rest after it
	warmStep     = 4 * time.Millisecond   // between two of its steps: what the user does comes first
	warmAgain    = 20 * time.Second       // what is made ahead is brought up to date at most this often
)

// appBar registers with Explorer, which says then when an app goes full screen. It reserves nothing: no style takes
// room from the windows.
func (s *Shell) appBar() { s.barOn = registerBar(s.ctl) }

func registerBar(ctl uintptr) bool {
	return core.AppBar(abmNew, &core.AppBarData{HWND: ctl, Callback: wmAppBar}) != 0
}

// lookFront is checkFull with the questions asked on another thread: when another window comes to the front Windows is busy with the two
// programs, and may keep whoever asks it something. The latest look counts.
func (s *Shell) lookFront() {
	s.fronts++
	n, readGeo := s.fronts, s.readGeo
	elsewhere(func() {
		geo := readGeo()
		on := fullScreenApp(geo.mon)
		s.do(func() {
			switch {
			case n != s.fronts:
			case s.k == nil || s.astray || geo != s.env.geometry():
				s.checkFull()
			default:
				s.frontIs(on)
			}
		})
	})
}

// checkFull hides the shell while a full-screen app is in front.
func (s *Shell) checkFull() {
	if s.strayed() { // the end of a game that had another resolution. lookAround comes back here
		return
	}
	in := s.pace.Enter(core.PhaseFront)
	on := fullScreenApp(s.env.mon)
	s.pace.Enter(in)
	s.frontIs(on)
}

func (s *Shell) frontIs(on bool) {
	_, keys := s.takeovers()
	keys.Pause(on) // also when the shell shows over the app and s.full is off: else nothing would end the pause
	if on == s.full {
		return
	}
	s.full, s.visit = on, false
	if on {
		s.endNumbers()
		s.putAway()
	} else {
		s.warmAll(warmAfter)
	}
	s.tell(func(r *core.Report) { r.Hidden = on || s.desk.Hidden })
	s.update()
}

var foregroundProc = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(_ uintptr, _ uint32, _ uintptr, _, _ int32, _, _ uint32) uintptr {
		if s := current.Load(); s != nil && s.ctl != 0 {
			was := s.beginTurn(s.ctl, wmFront, 0)
			defer s.endTurn(was)
			s.guard(func() {
				if s.rebuilding {
					s.timer(timerFull, 400*time.Millisecond)
					return
				}
				s.coverFront()
				s.lookFront()
				s.timer(timerFull, 400*time.Millisecond) // the window may still be growing
			})
		}
		return 0
	})
})

// ---- window previews -----------------------------------------------------------------------------------

// Windows draws the previews itself, over the glass: they can't grow with their panel. So a panel moves with the apps'
// icons, and a preview fades in over its icon when everything is in its place, but for nearPx. It goes before its panel does.

func (s *Shell) thumbsSoon() {
	next := time.Duration(math.MaxInt64)
	for _, f := range s.surfaces {
		if f.gone != 0 {
			continue
		}
		need := len(f.thumbs) > 0
		for _, p := range f.places {
			need = need || p.Node.Kind == core.Thumb && p.Node.HWND != 0
		}
		if need {
			next = min(next, f.nearly())
			if f.nearly() > clock() {
				s.makeAhead(f)
			}
		}
	}
	s.pace.thumbs = next != math.MaxInt64
	if next != math.MaxInt64 {
		s.timer(timerThumbs, next-clock())
	}
}

// showThumbs shows the previews of all that is in its place, but for nearPx. What Windows has to do for that is done by another thread (previews).
func (s *Shell) showThumbs() {
	defer s.pace.Enter(s.pace.Enter(core.PhaseThumbs))
	now, again := clock(), false
	for _, f := range s.surfaces {
		if f.gone != 0 {
			continue
		}
		if f.nearly() > now {
			if len(f.thumbs) > 0 {
				s.dropThumbs(f)
			}
			s.makeAhead(f)
			again = again || len(f.ahead) > 0
			continue
		}
		want := map[string]bool{}
		var ids []uint64
		for _, p := range f.places {
			n := p.Node
			if n.Kind != core.Thumb || n.HWND == 0 || overlap(p.r, p.seen) != p.r {
				continue
			}
			t, ok := f.thumbs[p.Key]
			if ok && t.hwnd != n.HWND {
				ids, ok = append(ids, t.id), false
			}
			if !ok {
				if t, ok = f.ahead[p.Key]; ok && t.hwnd == n.HWND {
					delete(f.ahead, p.Key)
				} else {
					t = thumb{id: s.picturesOf().add(f.hwnd, n.HWND, now), hwnd: n.HWND}
				}
			}
			t.at = s.inWindow(p.r)
			s.picturesOf().show(t.id, t.at, s.cornerless(n), s.k.still || s.k.jump)
			f.thumbs[p.Key] = t
			want[p.Key] = true
		}
		for k, t := range f.thumbs {
			if !want[k] {
				ids = append(ids, t.id)
				delete(f.thumbs, k)
			}
		}
		for _, t := range f.ahead { // for something that isn't there any more
			ids = append(ids, t.id)
		}
		clear(f.ahead)
		if len(ids) > 0 {
			s.picturesOf().drop(ids...)
		}
	}
	if again {
		s.timer(timerThumbs, thumbStep)
	}
	s.pace.thumbs = again || s.pictures != nil && s.pictures.busy()
}

// cornerless is how far a preview stays inside its tile (px): Windows can't round it, and its corners mustn't stick out of the
// tile's round ones.
func (s *Shell) cornerless(n *core.Node) int32 {
	return int32(math.Ceil(n.Radius * s.env.scale() * (1 - math.Sqrt2/2)))
}
