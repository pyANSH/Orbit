// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Shared mouse and keyboard on Linux (PROTOCOL 51.7, SHAREX-CONTRACT). Thin on purpose: every decision is in
// internal/sharemouse, the pure helpers in linshare.go and linsharex11.go.
//
//   - X11 session: "edge". The edge watcher polls the pointer over Orbit's own X connection (QueryPointer: one round
//     trip, no process) and, near a stretch that leads to a device, reads the mice's raw movement from evdev.
//   - Wayland (or no X display Orbit can read): "keys". No program may see the global pointer there, so the person
//     moves the mouse with Ctrl+Alt+arrow, read from the keyboards' evdev devices.
//   - Either way, while the mouse is away the keyboards, mice and touchpads are taken with EVIOCGRAB
//     (linshare_evdev_linux.go): raw relative motion, wheels, buttons and keys go through the HookFilter; the
//     desktop gets nothing until they are let go. On X11 the pointer waits parked and hidden (XFIXES).
//
// Reading /dev/input needs the udev rule ShareNeeds gives ("linux-input").

import (
	"errors"
	"fmt"
	"image"
	"os"
	"sync"
	"time"

	"orbit/internal/sharemouse"
)

// lxBlockedNeeds: something in ShareNeeds isn't done yet.
const lxBlockedNeeds = "needs"

var lxWSL = sync.OnceValue(func() bool {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return err == nil && lxIsWSL(string(b))
})

// Smooth scrolling between PCs (PROTOCOL 51.5, "wheel" with "p"). ShareFineNotch is how many wheel notches one unit
// of this system's own smooth scrolling is (what its capture puts in a fine EvWheel); FineWheelPerNotch is how many
// of SendInputEvents' "wheel" units make a notch here (0: it only takes whole notches).
// ShareTuckPointer: nothing here (a corner of a Mac's screen is a hot corner; see sharemouse_windows.go).
func ShareTuckPointer() {}

const (
	ShareFineNotch    = 1.0
	FineWheelPerNotch = 0
)

// ShareMouseSupported: a Linux desktop session (not WSL).
func ShareMouseSupported() bool { return lxSupported(sessionKind(), lxWSL()) }

// ShareHow is edge on X11, keys elsewhere.
func ShareHow() string { return lxHow(sessionKind()) }

var lxNeedCache struct {
	sync.Mutex
	at   time.Time
	list []ShareNeed
}

// ShareNeeds lists what the person must do first (cached two seconds: the dashboard asks on every refetch and the
// edge watcher near an edge). It opens nothing: access(2) on the device nodes, the X connection's last error.
func ShareNeeds() []ShareNeed {
	if !ShareMouseSupported() {
		return []ShareNeed{}
	}
	lxNeedCache.Lock()
	defer lxNeedCache.Unlock()
	if lxNeedCache.list != nil && time.Since(lxNeedCache.at) < 2*time.Second {
		return append([]ShareNeed{}, lxNeedCache.list...)
	}
	x11 := sessionKind() == SessionX11
	st := lxNeedState{Input: lxInputAccess(), X11: x11}
	if x11 {
		st.X11Err = lxXErr()
		st.NoXrandr = !have("xrandr") && !have("xdpyinfo")
	}
	lxNeedCache.list, lxNeedCache.at = lxNeeds(st), time.Now()
	return append([]ShareNeed{}, lxNeedCache.list...)
}

// ShareFix: every Linux need is a command to run; there's no settings page to open.
func ShareFix(id string) error {
	switch id {
	case NeedLinuxInput, NeedLinuxX11:
		return errors.New("Run the command shown in a terminal: Linux has no settings page for this.")
	case NeedLinuxPortal:
		return errors.New("This version doesn't use the input capture portal.")
	}
	return fmt.Errorf("unknown need %q", id)
}

// SharePointer is where the pointer is and whether a button is held (X11 only; elsewhere ok is false).
func SharePointer() (image.Point, bool, bool) {
	if sessionKind() != SessionX11 {
		return image.Point{}, false, false
	}
	var p xwPointer
	if lxXDo(func(x *xwConn) (err error) { p, err = x.Pointer(); return }) != nil || !p.Same {
		return image.Point{}, false, false
	}
	return image.Pt(p.X, p.Y), p.Mask&(xwButton1Mask|xwButton2Mask|xwButton3Mask) != 0, true
}

// SetPointer puts the pointer at p (X11; Wayland lets no program move it).
func SetPointer(p image.Point) {
	if sessionKind() == SessionX11 {
		lxXDo(func(x *xwConn) error { return x.Warp(p.X, p.Y) })
	}
}

// NewShareRaw reads the mice's movement while armed. It never fails here: the devices are opened on Arm, so a udev
// rule installed later works without restarting Orbit.
func NewShareRaw() (ShareRaw, error) {
	if sessionKind() != SessionX11 {
		return nil, ErrUnsupported // keys mode has no edge to push against
	}
	return newLxRaw(), nil
}

// ShareModifiers: Ctrl and Alt as the capture's filter starts. Always up: a keyboard is only taken once nothing on
// it is held, so the filter never sees a modifier's release without its press.
func ShareModifiers() (ctrl, alt bool) { return false, false }

// ShareCapsLock reports whether Caps Lock is on (the X pointer state, else a keyboard's light).
func ShareCapsLock() bool {
	if sessionKind() == SessionX11 {
		var p xwPointer
		if lxXDo(func(x *xwConn) (err error) { p, err = x.Pointer(); return }) == nil {
			return p.Mask&xwLockMask != 0
		}
	}
	return lxCapsLockLED()
}

// ---- locked, screen saver ----------------------------------------------------------------------------------------

var lxLock struct {
	sync.Mutex
	locked bool
	at     time.Time
	busy   bool
}

// lxLocked is logind's LockedHint for this session, or the desktop's screen saver being on. Read on its own
// goroutine at most once a second; the answer may be up to a second old (D-Bus never blocks the edge watcher or the
// watchdog).
func lxLocked() bool {
	lxLock.Lock()
	defer lxLock.Unlock()
	if !lxLock.busy && time.Since(lxLock.at) > time.Second {
		lxLock.busy = true
		go func() {
			locked := false
			if v, err := sessionProp("LockedHint"); err == nil && vBool(v) {
				locked = true
			}
			if !locked {
				if conn, err := sessionBus(); err == nil && dbusHasOwner(conn, "org.freedesktop.ScreenSaver") {
					var on bool
					if dbusCall(conn, "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver",
						"org.freedesktop.ScreenSaver.GetActive", []any{&on}) == nil && on {
						locked = true
					}
				}
			}
			lxLock.Lock()
			lxLock.locked, lxLock.at, lxLock.busy = locked, time.Now(), false
			lxLock.Unlock()
		}()
	}
	return lxLock.locked
}

// ShareBlocked says why the mouse may not leave now: a need not done yet, or the session locked. A full-screen
// game holding the pointer isn't knowable on Wayland and isn't looked for on X11 (gaming mode is switched by hand).
func ShareBlocked() string {
	switch {
	case len(ShareNeeds()) > 0:
		return lxBlockedNeeds
	case lxLocked():
		return BlockedLocked
	}
	return ""
}

// ShareHealth is what the watchdog reads while the mouse is away. lastInput is "now" once the capture lost every
// pointing device it held (unplugged): input the hooks don't see, so the mouse comes back.
func ShareHealth() (locked, admin bool, lastInput time.Time) {
	if lxCapState.lost.Load() {
		lastInput = time.Now()
	}
	return lxLocked(), false, lastInput
}

// ---- capture ---------------------------------------------------------------------------------------------------

// ShareCapture takes the keyboards, mice and touchpads (each once nothing on it is held) and routes their events
// through f; on X11 the pointer waits at park, hidden. The desktop's idle timer is held off meanwhile (it sees no
// input, and the screen locking would bring the mouse back). stop lets everything go at once, from any goroutine.
func ShareCapture(f *sharemouse.HookFilter, park image.Point) (func(), error) {
	stopIn, err := lxStartCapture(f)
	if err != nil {
		return nil, err
	}
	x11 := sessionKind() == SessionX11
	if x11 {
		go func() { SetPointer(park); lxXCursor(true) }()
	}
	inhibit := lxInhibitIdle()
	var once sync.Once
	return func() {
		once.Do(func() {
			stopIn()
			inhibit()
			if x11 {
				go lxXCursor(false)
			}
		})
	}, nil
}

// lxInhibitIdle asks the desktop not to blank or lock for idleness (GNOME's session manager, else the freedesktop
// screen saver), on its own goroutine; the returned func lets go (also of a request still on its way).
func lxInhibitIdle() func() {
	var mu sync.Mutex
	done := false
	var release func()
	go func() {
		conn, err := sessionBus()
		if err != nil {
			return
		}
		const inhibitIdle = 8
		var c uint32
		var rel func()
		switch {
		case dbusHasOwner(conn, "org.gnome.SessionManager") &&
			dbusCall(conn, "org.gnome.SessionManager", "/org/gnome/SessionManager", "org.gnome.SessionManager.Inhibit",
				[]any{&c}, "orbit", uint32(0), "Your mouse and keyboard are on another device", uint32(inhibitIdle)) == nil:
			rel = func() {
				dbusCall(conn, "org.gnome.SessionManager", "/org/gnome/SessionManager", "org.gnome.SessionManager.Uninhibit", nil, c)
			}
		case dbusHasOwner(conn, "org.freedesktop.ScreenSaver") &&
			dbusCall(conn, "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver.Inhibit",
				[]any{&c}, "Orbithread", "Your mouse and keyboard are on another device") == nil:
			rel = func() {
				dbusCall(conn, "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver.UnInhibit", nil, c)
			}
		default:
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if done {
			go rel()
			return
		}
		release = rel
	}()
	return func() {
		mu.Lock()
		defer mu.Unlock()
		done = true
		if release != nil {
			go release()
			release = nil
		}
	}
}

// ShareJumps watches the keyboards for Ctrl+Alt+arrow (keys mode). Keyboards that can't be read yet are looked for
// again every two seconds, so it never fails for that.
func ShareJumps(onSide func(side string)) (stop func(), err error) {
	if !ShareMouseSupported() {
		return nil, ErrUnsupported
	}
	return lxStartJumper(onSide), nil
}

// CanArrangeMonitors, ArrangeMonitors: moving this PC's own displays from Orbit is a Mac's for now.
func CanArrangeMonitors() bool { return false }

// ArrangeMonitors: see CanArrangeMonitors.
func ArrangeMonitors(map[int]image.Point) error { return ErrUnsupported }
