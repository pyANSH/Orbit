// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"errors"
	"fmt"
	"image"
	"log"
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"

	"orbit/internal/cocoa"
	"orbit/internal/sharemouse"
)

// Shared mouse and keyboard on a Mac (PROTOCOL 51.3a). Thin like the Windows build: every decision is in
// internal/sharemouse; the key translation, pointer deltas and the pixel desktop are pure (macshare.go).
//
// Coordinates: every point this file hands out or takes (SharePointer, SetPointer, the park point) is in the pixel
// desktop of Monitors() (macPixelOrigins): each display's own pixels, laid out so displays that touch in macOS's
// arrangement touch there too. Quartz works in global points; shareLayout converts at the border, in this file
// only.
//
// While the mouse is on this Mac nothing is installed: the server polls SharePointer (the location of a fresh
// CGEvent, CGEventSourceButtonState) and ShareBlocked. While the pointer is near a side that leads to a device, a
// listen-only event tap reads the real mouse's movement (shareraw_darwin.go), so only a hand that keeps pushing
// outward sends the mouse over; where macOS doesn't give that tap, the time at the side decides alone.
//
// While the mouse is away, ShareCapture runs a CGEventTap (session tap, inserted at the head, an active filter, not
// listen-only) on a locked OS thread with its own CFRunLoop. Its callback only calls the HookFilter (no I/O, no
// waiting: Queue.Push) and returns NULL to swallow the event. Movement is the events' delta fields (points, after
// macOS's own pointer speed and acceleration, so the feel is the Mac's) times the pixels per point of the display
// the mouse left from. The pointer is parked, disconnected from the mouse
// (CGAssociateMouseAndMouseCursorPosition(false)) and hidden (CGDisplayHideCursor); it is shown and reconnected on
// every way out, failures included (macCursorHome).

var ms struct {
	once sync.Once
	err  error

	tapCreate   func(tap, place, options uint32, mask uint64, callback, info uintptr) uintptr
	tapEnable   func(tap uintptr, on bool)
	getInt      func(ev uintptr, field uint32) int64
	getDouble   func(ev uintptr, field uint32) float64
	getFlags    func(ev uintptr) uint64
	associate   func(connected int32) int32
	hideCursor  func(display uint32) int32
	showCursor  func(display uint32) int32
	warp        func(p macPoint) int32
	buttonState func(state int32, button uint32) bool
	flagsState  func(state int32) uint64
	session     func() uintptr // CGSessionCopyCurrentDictionary

	// Hiding the pointer while another app is in front needs the window server's "SetsCursorInBackground" property
	// of this process's connection (private; what Synergy, Barrier and TwinDesk set). nil where macOS lacks it.
	cgsConn    func() int32
	cgsSetProp func(cid, target int32, key, value uintptr) int32
	cfString   func(alloc uintptr, s string, encoding uint32) uintptr

	// After a warp macOS drops the real mouse's movement for a quarter of a second (the "local events suppression
	// interval"), which the hand feels as a pointer that sticks where it landed. nil where macOS lacks it.
	suppress func(seconds float64) int32 // CGSetLocalEventsSuppressionInterval

	listenPreflight func() bool // CGPreflightListenEventAccess (macOS 10.15+; nil before: no such permission)
	listenRequest   func() bool // CGRequestListenEventAccess
	secureInput     func() bool // IsSecureEventInputEnabled (Carbon)

	rlSource   func(alloc, port uintptr, order int64) uintptr
	rlCurrent  func() uintptr
	rlAdd      func(rl, src, mode uintptr)
	rlRemove   func(rl, src, mode uintptr)
	rlRunIn    func(mode uintptr, seconds float64, returnAfterSource bool) int32
	portInval  func(port uintptr)
	modeCommon uintptr
	modeDef    uintptr
}

func loadShare() error {
	ms.once.Do(func() {
		if err := loadCG(); err != nil {
			ms.err = err
			return
		}
		need := func(f any, fw, name string) {
			if !cocoa.Func(f, fw, name) && ms.err == nil {
				ms.err = fmt.Errorf("shared mouse: %s is missing on this macOS", name)
			}
		}
		const g, cf = "CoreGraphics", "CoreFoundation"
		need(&ms.tapCreate, g, "CGEventTapCreate")
		need(&ms.tapEnable, g, "CGEventTapEnable")
		need(&ms.getInt, g, "CGEventGetIntegerValueField")
		need(&ms.getDouble, g, "CGEventGetDoubleValueField")
		need(&ms.getFlags, g, "CGEventGetFlags")
		need(&ms.associate, g, "CGAssociateMouseAndMouseCursorPosition")
		need(&ms.hideCursor, g, "CGDisplayHideCursor")
		need(&ms.showCursor, g, "CGDisplayShowCursor")
		need(&ms.warp, g, "CGWarpMouseCursorPosition")
		need(&ms.buttonState, g, "CGEventSourceButtonState")
		need(&ms.flagsState, g, "CGEventSourceFlagsState")
		need(&ms.rlSource, cf, "CFMachPortCreateRunLoopSource")
		need(&ms.rlCurrent, cf, "CFRunLoopGetCurrent")
		need(&ms.rlAdd, cf, "CFRunLoopAddSource")
		need(&ms.rlRemove, cf, "CFRunLoopRemoveSource")
		need(&ms.rlRunIn, cf, "CFRunLoopRunInMode")
		need(&ms.portInval, cf, "CFMachPortInvalidate")
		if !cocoa.Func(&ms.suppress, g, "CGSetLocalEventsSuppressionInterval") {
			ms.suppress = nil
		}
		if !cocoa.Func(&ms.session, g, "CGSessionCopyCurrentDictionary") {
			ms.session = nil
		}
		if !cocoa.Func(&ms.listenPreflight, g, "CGPreflightListenEventAccess") ||
			!cocoa.Func(&ms.listenRequest, g, "CGRequestListenEventAccess") {
			ms.listenPreflight, ms.listenRequest = nil, nil
		}
		if !cocoa.Func(&ms.cgsConn, g, "_CGSDefaultConnection") && !cocoa.Func(&ms.cgsConn, g, "CGSMainConnectionID") {
			ms.cgsConn = nil
		}
		if !cocoa.Func(&ms.cgsSetProp, g, "CGSSetConnectionProperty") {
			ms.cgsSetProp = nil
		}
		if !cocoa.Func(&ms.cfString, cf, "CFStringCreateWithCString") {
			ms.cfString = nil
		}
		if !cocoa.Func(&ms.secureInput, "Carbon", "IsSecureEventInputEnabled") {
			ms.secureInput = nil
		}
		ms.modeCommon = uintptr(cocoa.StringConst(cf, "kCFRunLoopCommonModes"))
		ms.modeDef = uintptr(cocoa.StringConst(cf, "kCFRunLoopDefaultMode"))
		if ms.err == nil && (ms.modeCommon == 0 || ms.modeDef == 0) {
			ms.err = errors.New("shared mouse: the run loop modes are missing on this macOS")
		}
	})
	return ms.err
}

// CGEventSourceStateID, tap places and options, event types and fields (CGEventTypes.h).
const (
	hidSystemState         = 1
	sessionTap, headInsert = 1, 0
	tapDefault             = 0
	evScrollWheel          = 22
	evTapDisabledByTimeout = 0xFFFFFFFE
	evTapDisabledByUser    = 0xFFFFFFFF
	fieldAutorepeat        = 8
	fieldKeycode           = 9
	fieldScroll1           = 11
	fieldScroll2           = 12
	fieldSourcePID         = 41
	fieldScrollContinuous  = 88
	fieldScrollFixed1      = 93
	fieldScrollFixed2      = 94
	fieldScrollPhase       = 99
	fieldScrollMomentum    = 123
	// Gesture events (types 29 and 30) carry what the trackpad did in fields macOS doesn't name: the kind of
	// gesture (8 a pinch, 22 a two-finger double tap, 23 one of the Dock's swipes), its phase (1 began, 2 changed,
	// 4 ended, 8 cancelled), a pinch's step of magnification, and a Dock swipe's motion and progress.
	fieldGestureKind            = 110
	fieldGestureZoom            = 113
	fieldGestureMotion          = 123
	fieldGestureProgress        = 124
	fieldGesturePhase           = 132
	gestureZoom                 = 8
	gestureSmartZoom            = 22
	gestureDockSwipe            = 23
	runLoopFinished             = 1
	macTapMask           uint64 = ^uint64(0) // kCGEventMaskForAllEvents: every kind of input says the tap still works
)

// Gesture and touch event types (NSEventType*: rotate, begin / end gesture, gesture, magnify, swipe, smart
// magnify, quick look, pressure): swallowed while away so a trackpad swipe doesn't switch Spaces here meanwhile.
var macGestureTypes = map[uint32]bool{18: true, 19: true, 20: true, 29: true, 30: true, 31: true, 32: true, 33: true, 34: true}

// Smooth scrolling between PCs (PROTOCOL 51.5, "wheel" with "p"). ShareFineNotch is how many wheel notches one unit
// of this system's own smooth scrolling is (what its capture puts in a fine EvWheel); FineWheelPerNotch is how many
// of SendInputEvents' "wheel" units make a notch here (0: it only takes whole notches).
// A Mac reports a trackpad's scrolling in lines of 10 points; 40 points to a notch, both ways.
// ShareTuckPointer: nothing here (a corner of a Mac's screen is a hot corner; see sharemouse_windows.go).
func ShareTuckPointer() {}

const (
	ShareFineNotch    = 0.25
	FineWheelPerNotch = 40
)

func ShareMouseSupported() bool { return true }

// ShareHow: a Mac crosses at a screen edge like Windows.
func ShareHow() string { return ShareHowEdge }

// ShareJumps is for systems without edges (ShareHowKeys): not a Mac.
func ShareJumps(func(side string)) (stop func(), err error) { return nil, ErrUnsupported }

// ---- the pixel desktop ---------------------------------------------------------------------------------------

var shareLay struct {
	sync.Mutex
	l  macLayout
	at time.Time
}

// shareLayout is the displays as the pixel desktop (re-read at most every second: the edge watcher polls often).
func shareLayout() (macLayout, bool) {
	shareLay.Lock()
	defer shareLay.Unlock()
	if time.Since(shareLay.at) < time.Second && len(shareLay.l.ds) > 0 {
		return shareLay.l, true
	}
	ds, err := displays()
	if err != nil {
		return macLayout{}, false
	}
	shareLay.l, shareLay.at = layoutOf(ds), time.Now()
	return shareLay.l, true
}

// ---- home: the edge watcher's readings -----------------------------------------------------------------------

// SharePointer is where the pointer is (the pixel desktop) and whether a mouse button is held.
func SharePointer() (image.Point, bool, bool) {
	if loadShare() != nil {
		return image.Point{}, false, false
	}
	p, ok := pointerLocation()
	if !ok {
		return image.Point{}, false, false
	}
	l, ok := shareLayout()
	if !ok {
		return image.Point{}, false, false
	}
	px, ok := l.toPixels(p)
	held := ms.buttonState(hidSystemState, 0) || ms.buttonState(hidSystemState, 1) || ms.buttonState(hidSystemState, 2)
	return px, held, ok
}

// ShareModifiers: Control, Option held now (Control+Option+Esc is Ctrl+Alt+Esc).
func ShareModifiers() (ctrl, alt bool) {
	if loadShare() != nil {
		return false, false
	}
	f := ms.flagsState(hidSystemState)
	return f&macFlagControl != 0, f&macFlagOption != 0
}

// ShareCapsLock reports whether Caps Lock is on here.
func ShareCapsLock() bool {
	return loadShare() == nil && ms.flagsState(hidSystemState)&macFlagCapsLock != 0
}

// macLocked: the screen is locked, the login window or another user's session is in front, or the screen saver
// runs (it takes the keyboard and asks for the password when it ends).
func macLocked() bool {
	locked := false
	cocoa.Pool(func() {
		if ms.session != nil {
			if d := ms.session(); d != 0 {
				dict := ID(d)
				if v := cocoa.Send(dict, "objectForKey:", cocoa.String("CGSSessionScreenIsLocked")); v != 0 && cocoa.Get[bool](v, "boolValue") {
					locked = true
				}
				if v := cocoa.Send(dict, "objectForKey:", cocoa.String("kCGSSessionOnConsoleKey")); v != 0 && !cocoa.Get[bool](v, "boolValue") {
					locked = true
				}
				cg.cfRelease(d)
			}
		}
		if locked {
			return
		}
		cocoa.Load("AppKit")
		if ws := cocoa.Send(cocoa.Class("NSWorkspace"), "sharedWorkspace"); ws != 0 {
			if app := cocoa.Send(ws, "frontmostApplication"); app != 0 {
				switch cocoa.GoString(cocoa.Send(app, "bundleIdentifier")) {
				case "com.apple.ScreenSaver.Engine", "com.apple.loginwindow":
					locked = true
				}
			}
		}
	})
	return locked
}

// macSecureInput: a password field (or Terminal's Secure Keyboard Entry) has the keyboard: macOS then keeps keys
// from every event tap, so the keyboard can't follow the mouse. Reported as "admin", the Windows build's reason
// for the same situation (a window the hooks don't see).
func macSecureInput() bool { return ms.secureInput != nil && ms.secureInput() }

var blockedCache struct {
	sync.Mutex
	why string
	at  time.Time
}

// ShareBlocked says why the mouse may not leave this Mac now (asked every 10 ms near an edge: kept 200 ms).
func ShareBlocked() string {
	if loadShare() != nil {
		return BlockedPermission
	}
	blockedCache.Lock()
	defer blockedCache.Unlock()
	if time.Since(blockedCache.at) < 200*time.Millisecond {
		return blockedCache.why
	}
	why := ""
	switch {
	case len(ShareNeeds()) > 0:
		why = BlockedPermission
	case macLocked():
		why = BlockedLocked
	case macSecureInput():
		why = BlockedAdmin
	}
	blockedCache.why, blockedCache.at = why, time.Now()
	return why
}

// ShareHealth is what the watchdog reads while the mouse is away. lastInput is when macOS last saw input from any
// device (zero when it can't tell: the "hooks" check then stays quiet).
func ShareHealth() (locked, admin bool, lastInput time.Time) {
	if loadShare() != nil {
		return false, false, time.Time{}
	}
	idle := UserIdle()
	if idleFn.f != nil {
		lastInput = time.Now().Add(-idle)
	}
	return macLocked(), macSecureInput(), lastInput
}

// ---- permissions ----------------------------------------------------------------------------------------------

var imAsked atomic.Bool // Input Monitoring was requested in this run

// ShareNeeds: Accessibility and Input Monitoring, while either is off. Checking never shows a prompt.
func ShareNeeds() []ShareNeed {
	loadLockFns()
	_ = loadShare()
	ax := lockFns.axTrusted == nil || lockFns.axTrusted()
	im := ms.listenPreflight == nil || ms.listenPreflight()
	return macShareNeeds(ax, im, lockFns.asked, imAsked.Load())
}

// ShareFix opens the System Settings page for one need. The first time, it also asks macOS for the permission
// (its prompt puts this build of Orbit in the page's list, like OpenOSPerm).
func ShareFix(id string) error {
	switch id {
	case NeedMacAccessibility:
		return OpenOSPerm("accessibility")
	case NeedMacInputMonitoring:
		if loadShare() == nil && ms.listenPreflight != nil && !ms.listenPreflight() && !imAsked.Swap(true) {
			ms.listenRequest()
		}
		return OpenBrowser(paneInputMonitoring)
	}
	return fmt.Errorf("unknown permission %q", id)
}

// ---- the cursor ------------------------------------------------------------------------------------------------

var macCursor struct {
	sync.Mutex
	hidden    bool // CGDisplayHideCursor called once (macOS counts: shown again exactly once)
	decoupled bool // the pointer doesn't follow the mouse
}

// macCursorBackground lets this process hide the pointer while another app is in front, once. Without it
// CGDisplayHideCursor only counts while Orbit's own window is the front one: the pointer stays on the screen, in
// plain sight, the whole time the mouse is on another PC.
var macCursorBackground = sync.OnceValue(func() bool {
	if ms.cgsConn == nil || ms.cgsSetProp == nil || ms.cfString == nil {
		return false
	}
	yes := uintptr(cocoa.StringConst("CoreFoundation", "kCFBooleanTrue"))
	key := ms.cfString(0, "SetsCursorInBackground", 0x08000100) // kCFStringEncodingUTF8
	if yes == 0 || key == 0 {
		return false
	}
	defer cg.cfRelease(key)
	cid := ms.cgsConn()
	return ms.cgsSetProp(cid, cid, key, yes) == 0
})

// macCursorAway parks the pointer at park, disconnects it from the mouse and hides it.
func macCursorAway(park macPoint) {
	macCursor.Lock()
	defer macCursor.Unlock()
	ms.warp(park)
	if ms.associate(0) == 0 {
		macCursor.decoupled = true
	}
	if !macCursorBackground() {
		macCursorNoHide.Do(func() {
			go log.Printf("sharemouse: this macOS doesn't let Orbithread hide the pointer while another app is in front")
		})
	}
	if !macCursor.hidden && ms.hideCursor(cg.mainID()) == 0 {
		macCursor.hidden = true
	}
}

var macCursorNoHide sync.Once

// macCursorHome shows the pointer and reconnects it to the mouse; safe to call any number of times, from any
// thread.
func macCursorHome() {
	macCursor.Lock()
	defer macCursor.Unlock()
	if macCursor.hidden {
		ms.showCursor(cg.mainID())
		macCursor.hidden = false
	}
	if macCursor.decoupled {
		ms.associate(1)
		macCursor.decoupled = false
	}
}

// SetPointer puts the pointer at p (the pixel desktop). Reconnecting right after the warp (when no capture runs)
// also ends the short freeze macOS puts on the mouse after a warp.
func SetPointer(p image.Point) {
	if loadShare() != nil {
		return
	}
	l, ok := shareLayout()
	if !ok {
		return
	}
	pt, ok := l.toPoints(p)
	if !ok {
		return
	}
	if ms.suppress != nil {
		ms.suppress(0) // the hand is in the middle of a movement: the pointer follows it from the first event on
	}
	ms.warp(pt)
	if s := macShare.cur.Load(); s == nil || s.quit.Load() {
		macCursorHome()
		ms.associate(1)
		go macHomeWatch(pt)
	}
}

// macHomeWatch says when a pointer put at at was slow to move again. A hand in the middle of a swipe is followed
// within about 15 ms; a longer wait is a hand that paused, or macOS holding the pointer still after the warp.
func macHomeWatch(at macPoint) {
	const (
		slow = 150 * time.Millisecond
		look = 1500 * time.Millisecond
	)
	start := time.Now()
	for time.Since(start) < look {
		time.Sleep(4 * time.Millisecond)
		p, ok := pointerLocation()
		if !ok {
			return
		}
		if math.Abs(p.X-at.X) >= 1 || math.Abs(p.Y-at.Y) >= 1 {
			if el := time.Since(start); el >= slow {
				log.Printf("sharemouse: back home the pointer first moved after %d ms (a hand still moving is followed in about 15 ms)", el.Milliseconds())
			}
			return
		}
	}
}

// ---- the capture ----------------------------------------------------------------------------------------------

// macSession is one capture. keys, deltas, lastWarp and disabledAt belong to the tap thread.
type macSession struct {
	f          *sharemouse.HookFilter
	park       macPoint
	pid        int64
	ctrlForCmd bool
	quit       atomic.Bool
	port       atomic.Uintptr
	hid        atomic.Uintptr // the keyboard's own tap, where input enters the system (0: macOS didn't give one)

	keys       macKeys
	deltas     macDeltas
	warp       macWarp // the pointer's own jumps, taken out of the movement
	dockMotion int64   // the Dock swipe under way: sideways, up and down, or a pinch (0: none)
	lastWarp   time.Time
	disabledAt time.Time
	strayed    atomic.Int32 // times the parked pointer moved anyway and was put back
}

var macShare struct {
	mu  sync.Mutex // one capture at a time
	cur atomic.Pointer[macSession]
}

// macTapHID is the keyboard tap's user info (the session tap's is 0): the callback is told which one asks.
const (
	macTapHID  uintptr = 1
	macKeyMask uint64  = 1<<macEvKeyDown | 1<<macEvKeyUp | 1<<macEvFlagsChanged
)

var macNoHIDTap sync.Once

var macTapCallback = sync.OnceValue(func() uintptr { return purego.NewCallback(macTapEvent) })

// macTapEvent is the event tap's callback (CGEventTapCallBack), on the tap thread: the HookFilter decides, NULL
// swallows. It never blocks and never panics out (any trouble lets the event through).
func macTapEvent(proxy, typ, ev, info uintptr) (ret uintptr) {
	ret = ev
	defer func() {
		if recover() != nil {
			ret = ev
		}
	}()
	s := macShare.cur.Load()
	if s == nil || ev == 0 {
		return ev
	}
	t := uint32(typ)
	if t == evTapDisabledByTimeout || t == evTapDisabledByUser {
		s.tapDisabled(info == macTapHID)
		return ev
	}
	isKey := t == macEvKeyDown || t == macEvKeyUp || t == macEvFlagsChanged
	if isKey && info != macTapHID && s.hid.Load() != 0 {
		return ev // the keyboard tap saw this one first and let it through
	}
	f := s.f
	if f.Passing() {
		s.keys.reset()
		return ev
	}
	now := time.Now()
	injected := s.pid != 0 && ms.getInt(ev, fieldSourcePID) == s.pid                               // Orbit's own posted events (Lock, typing)
	touch := func() bool { return f.Mouse(sharemouse.Event{Kind: sharemouse.EvMove}, false, now) } // "seen"; true = away
	swallow := false
	if !injected && s.ctrlForCmd {
		if target := shareTarget.Load(); target != s.keys.target {
			macFeedKeys(f, s.keys.setTarget(target), now)
		}
		switch t {
		case evLeftDown, evRightDown, evOtherDown, evLeftUp, evRightUp, evOtherUp:
			up := t == evLeftUp || t == evRightUp || t == evOtherUp
			macFeedKeys(f, s.keys.pointer(sharemouse.EvButton, uint32(ms.getInt(ev, fieldButtonNumber)), up), now)
		case evScrollWheel:
			s.keys.pointer(sharemouse.EvWheel, 0, false)
		case evLeftDrag, evRightDrag, evOtherDrag:
			s.keys.startTap = 0
		}
	}
	switch t {
	case evMoved, evLeftDrag, evRightDrag, evOtherDrag:
		ex, ey := ms.getDouble(ev, fieldDeltaX), ms.getDouble(ev, fieldDeltaY)
		if !injected {
			if tx, ty := s.warp.take(ex, ey, now); tx != ex || ty != ey {
				go log.Printf("sharemouse: the pointer's own jump (%.0f, %.0f points) was taken out of the movement", ex-tx, ey-ty)
				ex, ey = tx, ty
			}
		}
		dx, dy := s.deltas.add(ex, ey)
		swallow = f.Mouse(sharemouse.Event{Kind: sharemouse.EvMove, DX: dx, DY: dy}, injected, now)
		if swallow && !injected {
			s.keepParked(ev, now)
		}
	case evLeftDown, evLeftUp:
		swallow = f.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 1, Up: t == evLeftUp}, injected, now)
	case evRightDown, evRightUp:
		swallow = f.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 2, Up: t == evRightUp}, injected, now)
	case evOtherDown, evOtherUp:
		if ms.getInt(ev, fieldButtonNumber) == 2 {
			swallow = f.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 4, Up: t == evOtherUp}, injected, now)
		} else {
			swallow = touch() // back / forward buttons: not sent, not let through
		}
	case evScrollWheel:
		var wx, wy float64
		fine := ms.getInt(ev, fieldScrollContinuous) != 0
		if fine { // trackpads, Magic Mouse: fractions of a line
			wy, wx = ms.getDouble(ev, fieldScrollFixed1), -ms.getDouble(ev, fieldScrollFixed2)
			fine = macScrollGesture(ms.getInt(ev, fieldScrollPhase), ms.getInt(ev, fieldScrollMomentum))
		} else {
			wy, wx = float64(ms.getInt(ev, fieldScroll1)), -float64(ms.getInt(ev, fieldScroll2))
		}
		if wx == 0 && wy == 0 {
			swallow = touch()
		} else {
			// Quartz: axis 1 > 0 = up, axis 2 > 0 = left; the queue takes Windows' signs (up, right > 0).
			swallow = f.Mouse(sharemouse.Event{Kind: sharemouse.EvWheel, WX: wx, WY: wy, Fine: fine}, injected, now)
		}
	case macEvKeyDown, macEvKeyUp, macEvFlagsChanged:
		if injected {
			touch()
			return ev
		}
		code := uint16(ms.getInt(ev, fieldKeycode))
		outs, known := s.keys.event(int(t), code, ms.getFlags(ev), s.ctrlForCmd)
		if _, _, isMod := macModifierKind(code); isMod && t != macEvFlagsChanged {
			// A modifier that comes as a plain key press was posted by a program, not typed. It goes over as the
			// key it is by position (Command: the Windows key), and one left down there turns every letter into a
			// shortcut, so each is said with where it came from.
			flags, pid, n, hid := ms.getFlags(ev), ms.getInt(ev, fieldSourcePID), len(outs), info == macTapHID
			go log.Printf("sharemouse: key code %#x (event type %d, flags %#x, from pid %d, keyboard tap %v) sent %d key event(s) over", code, t, flags, pid, hid, n)
		}
		if !known || len(outs) == 0 {
			swallow = touch() // a key that isn't sent (Fn, JIS keys), or Command waiting for the next key
			break
		}
		swallow = macFeedKeys(f, outs, now)
	default:
		if !injected && macGestureTypes[t] {
			s.keys.startTap = 0
		}
		if g, v, ok := s.gesture(t, ev); ok && !injected {
			f.Mouse(sharemouse.Event{Kind: sharemouse.EvGesture, G: g, WX: v}, false, now)
		}
		swallow = touch() && macGestureTypes[t]
	}
	if swallow {
		return 0
	}
	return ev
}

// gesture is what a trackpad gesture event means for the device the mouse is on (ok false: nothing to send: not
// a gesture, one still under way, or one that didn't go far enough).
func (s *macSession) gesture(t uint32, ev uintptr) (g string, v float64, ok bool) {
	if t != 29 && t != 30 {
		return "", 0, false
	}
	switch ms.getInt(ev, fieldGestureKind) {
	case gestureDockSwipe:
		phase := ms.getInt(ev, fieldGesturePhase)
		if phase == 1 || s.dockMotion == 0 {
			s.dockMotion = ms.getInt(ev, fieldGestureMotion)
		}
		if phase != 4 && phase != 8 {
			return "", 0, false
		}
		motion := s.dockMotion
		s.dockMotion = 0
		if phase == 8 {
			return "", 0, false
		}
		g = macDockMeaning(motion, ms.getDouble(ev, fieldGestureProgress))
		return g, 0, g != ""
	case gestureZoom:
		v = ms.getDouble(ev, fieldGestureZoom)
		return sharemouse.GZoom, v, v != 0 && !math.IsNaN(v) && math.Abs(v) < 4
	case gestureSmartZoom:
		return sharemouse.GSmartZoom, 0, ms.getInt(ev, fieldGesturePhase)&^1 == 0 // once: as it begins
	}
	return "", 0, false
}

// keepParked puts the pointer back on the park point when it moved anyway (CGAssociate… didn't hold: the warp then
// keeps it away from screen edges, the Dock and hot corners), at most every 30 ms.
func (s *macSession) keepParked(ev uintptr, now time.Time) {
	near := func(p macPoint) bool { return math.Abs(p.X-s.park.X) < 8 && math.Abs(p.Y-s.park.Y) < 8 }
	if near(cg.evLocation(ev)) || now.Sub(s.lastWarp) < 30*time.Millisecond {
		return
	}
	// The event says where the pointer was when it was made: one made before the pointer was parked still says the
	// old place. Only where the pointer is now counts, and only a jump that really happens comes out of the movement.
	p, ok := pointerLocation()
	if !ok || near(p) {
		return
	}
	s.lastWarp = now
	s.warp.jumped(s.park.X-p.X, s.park.Y-p.Y, now)
	ms.warp(s.park)
	ms.associate(0) // the disconnection lapsed (another app came to the front): once more
	if s.strayed.Add(1) == 1 {
		go log.Printf("sharemouse: the parked pointer moved %.0f points away and was put back", math.Hypot(p.X-s.park.X, p.Y-s.park.Y))
	}
}

// tapDisabled: macOS turned the tap off (a slow callback, or user input it reserves). The first time it is turned
// back on; a second time within 10 s the mouse comes back (as with Ctrl+Alt+Esc) and everything passes until then.
func (s *macSession) tapDisabled(hid bool) {
	s.keys.startTap = 0
	now := time.Now()
	if !s.disabledAt.IsZero() && now.Sub(s.disabledAt) < 10*time.Second {
		s.f.SetPass(true)
		s.f.Q.Push(sharemouse.Event{Kind: sharemouse.EvChord})
		return
	}
	s.disabledAt = now
	p := s.port.Load()
	if hid {
		p = s.hid.Load()
	}
	if p != 0 {
		ms.tapEnable(p, true)
	}
}

// ShareCapture installs the event tap on its own locked thread with its own run loop, routes every event through f,
// parks the pointer at park (the pixel desktop), disconnects it from the mouse and hides it. stop shows and
// reconnects the pointer at once, makes f let everything through and ends the tap thread without waiting for it (it
// looks every 100 ms; a stuck one can't keep the person stuck: f passes, and macOS turns off a tap that stops
// answering).
func ShareCapture(f *sharemouse.HookFilter, park image.Point) (func(), error) {
	if err := loadShare(); err != nil {
		return nil, err
	}
	if n := ShareNeeds(); len(n) > 0 {
		return nil, errors.New(n[0].Text)
	}
	l, ok := shareLayout()
	if !ok {
		return nil, errors.New("no display found")
	}
	parkPt, ok := l.toPoints(park)
	if !ok {
		return nil, errors.New("no display found")
	}
	from, _ := pointerLocation()
	if !macShare.mu.TryLock() {
		return nil, errors.New("already capturing")
	}
	s := &macSession{f: f, park: parkPt, pid: int64(os.Getpid()), ctrlForCmd: shareCtrlForCmd(),
		deltas: macDeltas{scale: l.scaleAt(from)}}
	s.keys.setTarget(shareTarget.Load())
	if s.keys.remap.windows { // the mouse can cross while dragging files
		for button := uint32(0); button < 3; button++ {
			if ms.buttonState(hidSystemState, button) {
				s.keys.buttons |= 1 << button
			}
		}
	}
	macShare.cur.Store(s)
	cb := macTapCallback()
	errc := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with the tap and its run loop
		defer close(done)
		port := ms.tapCreate(sessionTap, headInsert, tapDefault, macTapMask, cb, 0)
		if port == 0 {
			errc <- errors.New("macOS refused the input tap: turn Orbithread on in System Settings → Privacy & Security → " +
				"Accessibility and Input Monitoring")
			return
		}
		src := ms.rlSource(0, port, 0)
		if src == 0 {
			ms.portInval(port)
			cg.cfRelease(port)
			errc <- errors.New("couldn't attach the input tap")
			return
		}
		rl := ms.rlCurrent()
		ms.rlAdd(rl, src, ms.modeCommon)
		ms.tapEnable(port, true)
		s.port.Store(port)
		// The keyboard a second time, where input enters the system. macOS acts on its own shortcuts (Command+Tab,
		// Command+Space, the screenshot keys, Mission Control's) before the session tap above is asked: taken
		// there, they would open on this Mac while the mouse is on another PC. Taken here they go over instead. On
		// the same thread and run loop, so the keys' state has one user. Without it the session tap takes the keys,
		// as before.
		var hid, hidSrc uintptr
		if hid = ms.tapCreate(hidTap, headInsert, tapDefault, macKeyMask, cb, macTapHID); hid != 0 {
			if hidSrc = ms.rlSource(0, hid, 0); hidSrc != 0 {
				ms.rlAdd(rl, hidSrc, ms.modeCommon)
				ms.tapEnable(hid, true)
				s.hid.Store(hid)
			} else {
				ms.portInval(hid)
				cg.cfRelease(hid)
				hid = 0
			}
		}
		if hid == 0 {
			macNoHIDTap.Do(func() {
				go log.Printf("sharemouse: macOS gave no keyboard tap: its own shortcuts (Command+Tab, the screenshot keys) stay on this Mac")
			})
		}
		errc <- nil
		for !s.quit.Load() {
			if ms.rlRunIn(ms.modeDef, 0.1, false) == runLoopFinished && !s.quit.Load() {
				// the tap's port went away under us (macOS took the permission back): give the mouse back
				f.SetPass(true)
				f.Q.Push(sharemouse.Event{Kind: sharemouse.EvChord})
				break
			}
		}
		s.port.Store(0)
		s.hid.Store(0)
		if hid != 0 {
			ms.tapEnable(hid, false)
			ms.rlRemove(rl, hidSrc, ms.modeCommon)
			ms.portInval(hid)
			cg.cfRelease(hidSrc)
			cg.cfRelease(hid)
		}
		ms.tapEnable(port, false)
		ms.rlRemove(rl, src, ms.modeCommon)
		ms.portInval(port)
		cg.cfRelease(src)
		cg.cfRelease(port)
	}()
	var err error
	select {
	case err = <-errc:
	case <-time.After(2 * time.Second):
		err = errors.New("the input tap didn't start")
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			f.SetPass(true)
			s.quit.Store(true)
			macCursorHome()
			if n := s.strayed.Load(); n > 1 {
				go log.Printf("sharemouse: the parked pointer was put back %d times in all", n)
			}
			go func() { // the next capture waits for this tap to be out
				select {
				case <-done:
				case <-time.After(5 * time.Second): // a stuck thread: f passes, macOS disables a tap that hangs
				}
				macShare.cur.CompareAndSwap(s, nil)
				macShare.mu.Unlock()
			}()
		})
	}
	if err != nil {
		stop()
		return nil, err
	}
	// the jump to the park point comes with the next movement macOS reports: not the hand's (macWarp)
	if at, ok := pointerLocation(); ok {
		s.warp.jumped(parkPt.X-at.X, parkPt.Y-at.Y, time.Now())
	}
	macCursorAway(parkPt)
	return stop, nil
}
