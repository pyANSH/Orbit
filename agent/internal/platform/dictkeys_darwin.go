// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"

	"orbit/internal/cocoa"
)

// Dictation's shortcuts and typing on a Mac (dictkeys.go; the presets and the key state are dictkeysmac.go).
//
// While Dictation is on with a shortcut picked (and only then), WatchDictKeys runs a listen-only CGEventTap (session
// tap, appended at the tail: it sees keys after every other tap and can't change, delay or swallow any) for key
// presses, releases and modifier changes, on a locked OS thread with its own CFRunLoop. Its callback only updates
// which keys are down and runs dictkeys.go's watches on that (no I/O, no waiting: events are queued and handed on by
// one goroutine). Key codes and modifier states only: no character is read, nothing is logged or stored. Orbit's own
// typed text (the source PID is Orbit's) is never looked at.
//
// The tap needs Accessibility (System Settings → Privacy & Security → Accessibility, the permission Lock and screen
// control already ask for: osperms_darwin.go lists it): without it WatchDictKeys asks once (macOS's prompt) and says
// so in errs (ErrDictAccess), and keeps trying every dictTapRetry, so the shortcuts work as soon as macOS lets the
// tap in. When macOS turns the tap off (a slow callback, or the permission taken back) it's turned on again, and
// every key counts as up.
//
// TypeText posts the text as Unicode keyboard events at the HID tap (CGEventKeyboardSetUnicodeString, screen
// control's "text": SendInputEvents), a line break as Return: the app in front gets it as typed. Needs Accessibility
// too (macOS drops posted events silently without it, so it fails with ErrDictAccess instead).

var DictKeys = macDictKeys

const (
	tapListenOnly = 1                                                      // kCGEventTapOptionListenOnly
	tailAppend    = 1                                                      // kCGTailAppendEventTap
	dictTapMask   = 1<<macEvKeyDown | 1<<macEvKeyUp | 1<<macEvFlagsChanged // the keyboard's events
	dictTapRetry  = 2 * time.Second
	// kCGEventFlagMask{Shift,Control,Alternate,Command}: ModifiersDown's keys (Fn isn't one: letters typed with it are
	// still letters)
	dictModMask = 0x20000 | 0x40000 | 0x80000 | 0x100000
)

var dtap struct {
	once sync.Once
	err  error

	tapCreate  func(tap, place, options uint32, mask uint64, callback, info uintptr) uintptr
	tapEnable  func(tap uintptr, on bool)
	getInt     func(ev uintptr, field uint32) int64
	getFlags   func(ev uintptr) uint64
	flagsState func(state int32) uint64
	rlSource   func(alloc, port uintptr, order int64) uintptr
	rlCurrent  func() uintptr
	rlAdd      func(rl, src, mode uintptr)
	rlRemove   func(rl, src, mode uintptr)
	rlRunIn    func(mode uintptr, seconds float64, returnAfterSource bool) int32
	portInval  func(port uintptr)
	release    func(obj uintptr)

	listenPreflight func() bool // CGPreflightListenEventAccess (macOS 10.15+; nil before)
	listenRequest   func() bool // CGRequestListenEventAccess
	listenAsked     atomic.Bool

	modeCommon uintptr
	modeDef    uintptr
}

func loadDictTap() error {
	dtap.once.Do(func() {
		need := func(f any, fw, name string) {
			if !cocoa.Func(f, fw, name) && dtap.err == nil {
				dtap.err = fmt.Errorf("dictation: %s is missing on this macOS", name)
			}
		}
		const g, cf = "CoreGraphics", "CoreFoundation"
		need(&dtap.tapCreate, g, "CGEventTapCreate")
		need(&dtap.tapEnable, g, "CGEventTapEnable")
		need(&dtap.getInt, g, "CGEventGetIntegerValueField")
		need(&dtap.getFlags, g, "CGEventGetFlags")
		need(&dtap.flagsState, g, "CGEventSourceFlagsState")
		need(&dtap.rlSource, cf, "CFMachPortCreateRunLoopSource")
		need(&dtap.rlCurrent, cf, "CFRunLoopGetCurrent")
		need(&dtap.rlAdd, cf, "CFRunLoopAddSource")
		need(&dtap.rlRemove, cf, "CFRunLoopRemoveSource")
		need(&dtap.rlRunIn, cf, "CFRunLoopRunInMode")
		need(&dtap.portInval, cf, "CFMachPortInvalidate")
		need(&dtap.release, cf, "CFRelease")
		if !cocoa.Func(&dtap.listenPreflight, g, "CGPreflightListenEventAccess") ||
			!cocoa.Func(&dtap.listenRequest, g, "CGRequestListenEventAccess") {
			dtap.listenPreflight, dtap.listenRequest = nil, nil
		}
		dtap.modeCommon = uintptr(cocoa.StringConst(cf, "kCFRunLoopCommonModes"))
		dtap.modeDef = uintptr(cocoa.StringConst(cf, "kCFRunLoopDefaultMode"))
		if dtap.err == nil && (dtap.modeCommon == 0 || dtap.modeDef == 0) {
			dtap.err = errors.New("dictation: the run loop modes are missing on this macOS")
		}
	})
	return dtap.err
}

// axAllowed reports whether macOS lets Orbit use Accessibility (true when this macOS can't say); not allowed, it
// asks once per run (the prompt Lock and screen control use).
func axAllowed() bool {
	loadLockFns()
	if lockFns.axTrusted == nil || lockFns.axTrusted() {
		return true
	}
	axMu.Lock()
	askAccessibility()
	axMu.Unlock()
	return false
}

// dictMacRun is one WatchDictKeys. st belongs to the tap thread.
type dictMacRun struct {
	d    *dictWatcher
	st   macDictState
	pid  int64
	quit atomic.Bool
	port atomic.Uintptr
}

// dictMacCur is the watch the tap's callback serves (one at a time: the server stops one before the next).
var dictMacCur atomic.Pointer[dictMacRun]

var dictTapCallback = sync.OnceValue(func() uintptr { return purego.NewCallback(dictTapEvent) })

// dictTapEvent is the tap's callback (CGEventTapCallBack), on the tap thread. A listen-only tap's answer is ignored;
// it returns the event as it came. Never blocks, never panics out.
func dictTapEvent(proxy, typ, ev, info uintptr) (ret uintptr) {
	ret = ev
	defer func() { recover() }()
	r := dictMacCur.Load()
	if r == nil {
		return
	}
	t := uint32(typ)
	if t == evTapDisabledByTimeout || t == evTapDisabledByUser {
		r.st.clear() // releases were missed: every key is up (a shortcut down now ends)
		r.d.pollAll(r.st.pressed)
		if p := r.port.Load(); p != 0 && !r.quit.Load() {
			dtap.tapEnable(p, true)
		}
		return
	}
	if ev == 0 || dtap.getInt(ev, fieldSourcePID) == r.pid { // Orbit's own typing
		return
	}
	r.st.event(int(t), uint16(dtap.getInt(ev, fieldKeycode)), dtap.getFlags(ev))
	r.d.pollAll(r.st.pressed)
	return
}

// ModifiersDown reports whether Shift, Control, Option or Command is physically down: letters typed then would be
// shortcuts in the app in front.
func ModifiersDown() bool {
	if loadDictTap() != nil {
		return false
	}
	return dtap.flagsState(hidSystemState)&dictModMask != 0
}

// WatchDictKeys watches the shortcuts keys names (role → a DictKeys id; "" or an unknown id: none) and tells on
// about each press, release and key joining, on one goroutine, in order. errs has the roles whose shortcut can't
// work yet (ErrDictAccess: no Accessibility; it starts by itself once macOS allows it). stop ends it all; on isn't
// called after stop returns.
func WatchDictKeys(keys map[string]string, on func(role string, ev DictEvent)) (stop func(), errs map[string]error) {
	errs = map[string]error{}
	d := &dictWatcher{watches: map[string]*dictWatch{}, out: make(chan dictOut, 64), poke: make(chan struct{}, 1)}
	for role, id := range keys {
		if k, ok := DictKeyByID(id); ok {
			d.watches[role] = &dictWatch{k: k}
		}
	}
	if len(d.watches) == 0 {
		return func() {}, errs
	}
	if err := loadDictTap(); err != nil {
		for role := range d.watches {
			errs[role] = err
		}
		return func() {}, errs
	}
	if !axAllowed() {
		for role := range d.watches {
			errs[role] = ErrDictAccess
		}
	}
	r := &dictMacRun{d: d, pid: int64(os.Getpid())}
	d.others = r.st.others
	prev := dictMacCur.Swap(r)
	if prev != nil {
		prev.quit.Store(true)
	}
	quit, done, tapDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() { // hands the events on, in order
		defer close(done)
		for {
			select {
			case <-quit:
				return
			case o := <-d.out:
				on(o.role, o.ev)
			}
		}
	}()
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with the tap and its run loop
		defer close(tapDone)
		for !r.quit.Load() {
			if !r.runTap() {
				for i := 0; i < int(dictTapRetry/(100*time.Millisecond)) && !r.quit.Load(); i++ {
					time.Sleep(100 * time.Millisecond)
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.quit.Store(true)
			select { // the tap thread looks every 100 ms
			case <-tapDone:
			case <-time.After(2 * time.Second):
			}
			dictMacCur.CompareAndSwap(r, nil)
			close(quit)
			<-done
		})
	}, errs
}

// runTap installs the tap and runs its run loop until quit (true) or until it can't (false: no tap, or macOS took it
// away; the caller tries again later).
func (r *dictMacRun) runTap() bool {
	port := dtap.tapCreate(sessionTap, tailAppend, tapListenOnly, dictTapMask, dictTapCallback(), 0)
	if port == 0 {
		// Accessibility lets a tap in; on a macOS that wants Input Monitoring for it as well, ask for that once
		if dtap.listenPreflight != nil && axAllowed() && !dtap.listenPreflight() && !dtap.listenAsked.Swap(true) {
			dtap.listenRequest()
		}
		return false
	}
	defer dtap.release(port)
	defer dtap.portInval(port)
	src := dtap.rlSource(0, port, 0)
	if src == 0 {
		return false
	}
	defer dtap.release(src)
	rl := dtap.rlCurrent()
	dtap.rlAdd(rl, src, dtap.modeCommon)
	defer dtap.rlRemove(rl, src, dtap.modeCommon)
	r.st.clear()
	r.port.Store(port)
	defer r.port.Store(0)
	dtap.tapEnable(port, true)
	defer dtap.tapEnable(port, false)
	for !r.quit.Load() {
		if dtap.rlRunIn(dtap.modeDef, 0.1, false) == runLoopFinished && !r.quit.Load() {
			r.st.clear() // the tap's port went away (macOS took the permission back): a shortcut down now ends
			r.d.pollAll(r.st.pressed)
			return false
		}
	}
	return true
}

// TypeText types text into the app in front, as typed characters (Unicode keyboard events, as screen control's
// text), a line break as Return. Fails with ErrDictAccess without Accessibility (macOS would drop the events). The
// caller makes sure no modifier key is down.
func TypeText(text string) error {
	if text == "" {
		return nil
	}
	if !axAllowed() {
		return fmt.Errorf("%w: turn Orbithread on in System Settings → Privacy & Security → Accessibility", ErrDictAccess)
	}
	return SendInputEvents(Monitor{}, []InputEvent{{Kind: "text", Text: text}})
}
