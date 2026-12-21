// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// The quick launcher's global hotkey on Linux (launcher_linux.go).
//
// X11: a connection of its own to the display (linshare_x11_linux.go's dial: DISPLAY, MIT-MAGIC-COOKIE-1),
// GetKeyboardMapping for the preset's keycode, then GrabKey on the root window for the modifiers plus every Caps /
// Num Lock combination. A GetInputFocus round trip collects the grabs' errors: BadAccess = another client (the window
// manager, another launcher) has the key → ErrHotkeyTaken, and Orbit's other grabs are undone. Then a goroutine reads
// KeyPress events; closing the connection releases the grab and ends it.
//
// Wayland: no client may grab keys, so the hotkey goes through the xdg-desktop-portal GlobalShortcuts interface
// (KDE Plasma 6, GNOME 48+, Hyprland): CreateSession → BindShortcuts with the preset as preferred_trigger (the desktop
// shows its own dialog the first time and the user may pick another key; the name returned is the trigger it
// describes) → the Activated signal. The portal ends the session when Orbit's connection closes. A cancelled dialog
// fails every preset for portalKeyGap, so automatic mode doesn't open the dialog once per preset.

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	ifaceShortcuts = "org.freedesktop.portal.GlobalShortcuts"
	launcherID     = "quick-search"
	hotkeyDebounce = 300 * time.Millisecond // auto-repeat presses of a held key count once
	portalKeyGap   = 30 * time.Second
)

var linHotkey struct {
	sync.Mutex
	stop    func()
	failErr error
	failAt  time.Time
}

func SetLauncherHotkey(id string, onPress func()) (string, error) {
	linHotkey.Lock()
	defer linHotkey.Unlock()
	if linHotkey.stop != nil {
		linHotkey.stop()
		linHotkey.stop = nil
	}
	if id == "" {
		return "", nil
	}
	k, ok := LauncherKeyByID(id)
	if !ok {
		return "", ErrUnsupported
	}
	importSessionEnv()
	press := debounced(onPress)
	switch sessionKind() {
	case SessionX11:
		stop, err := x11Hotkey(k, press)
		if err != nil {
			return "", err
		}
		linHotkey.stop = stop
		return k.Name, nil
	case SessionWayland:
		if linHotkey.failErr != nil && time.Since(linHotkey.failAt) < portalKeyGap {
			return "", linHotkey.failErr
		}
		stop, name, err := portalHotkey(k, press)
		if err != nil {
			linHotkey.failErr, linHotkey.failAt = err, time.Now()
			return "", err
		}
		linHotkey.failErr = nil
		linHotkey.stop = stop
		if name == "" {
			name = k.Name
		}
		return name, nil
	}
	return "", ErrUnsupported
}

// debounced runs f on a new goroutine per press, at most once per hotkeyDebounce.
func debounced(f func()) func() {
	var mu sync.Mutex
	var last time.Time
	return func() {
		mu.Lock()
		now := time.Now()
		if now.Sub(last) < hotkeyDebounce {
			last = now
			mu.Unlock()
			return
		}
		last = now
		mu.Unlock()
		if f != nil {
			go f()
		}
	}
}

// ---- X11 --------------------------------------------------------------------------------------------------------

func x11Hotkey(k LauncherKey, press func()) (stop func(), err error) {
	x, err := lxXDial()
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			x.Close()
		}
	}()
	first, last := x.keys[0], x.keys[1]
	if first == 0 || last < first {
		return nil, errors.New("X11: no keycode range")
	}
	reply, err := x.call(xwGetKeyboardMapping(first, last-first+1))
	if err != nil {
		return nil, err
	}
	code := xwKeycodeFor(reply, first, k.code)
	if code == 0 {
		return nil, fmt.Errorf("X11: no key for %s on this keymap", k.Name)
	}
	grabs := map[uint16]bool{}
	for _, lock := range xkLockVariants {
		seq, err := x.send(xwGrabKey(x.root, uint16(k.mods)|lock, code))
		if err != nil {
			return nil, err
		}
		grabs[seq] = true
	}
	taken, err := x11GrabErrors(x, grabs)
	if err != nil {
		return nil, err
	}
	if taken {
		for _, lock := range xkLockVariants {
			x.send(xwUngrabKey(x.root, uint16(k.mods)|lock, code))
		}
		return nil, ErrHotkeyTaken
	}
	x.c.SetReadDeadline(time.Time{})
	go x11HotkeyLoop(x, press)
	ok = true
	return func() { x.Close() }, nil
}

// x11GrabErrors sends GetInputFocus and reads up to its reply; true when a grab in seqs got BadAccess.
func x11GrabErrors(x *xwConn, seqs map[uint16]bool) (taken bool, err error) {
	seq, err := x.send(xwGetInputFocus())
	if err != nil {
		return false, err
	}
	x.c.SetReadDeadline(time.Now().Add(x.wait))
	for {
		var b [32]byte
		if _, err := io.ReadFull(x.c, b[:]); err != nil {
			return false, err
		}
		s := le.Uint16(b[2:])
		switch b[0] {
		case 0:
			if seqs[s] {
				if b[1] == xErrBadAccess {
					taken = true
				} else {
					return false, &xwError{Code: b[1], Major: b[10]}
				}
			}
		case 1:
			more := make([]byte, int(le.Uint32(b[4:]))*4)
			if _, err := io.ReadFull(x.c, more); err != nil {
				return false, err
			}
			if s == seq {
				return taken, nil
			}
		default:
			if b[0]&0x7f == 35 {
				if _, err := io.ReadFull(x.c, make([]byte, int(le.Uint32(b[4:]))*4)); err != nil {
					return false, err
				}
			}
		}
	}
}

// x11HotkeyLoop reads events until the connection closes; every KeyPress is the hotkey (the only key grabbed).
func x11HotkeyLoop(x *xwConn, press func()) {
	for {
		var b [32]byte
		if _, err := io.ReadFull(x.c, b[:]); err != nil {
			return
		}
		switch b[0] & 0x7f {
		case 2: // KeyPress
			press()
		case 35: // GenericEvent
			if _, err := io.ReadFull(x.c, make([]byte, int(le.Uint32(b[4:]))*4)); err != nil {
				return
			}
		case 1: // a reply (none expected)
			if _, err := io.ReadFull(x.c, make([]byte, int(le.Uint32(b[4:]))*4)); err != nil {
				return
			}
		}
	}
}

// ---- Wayland: the GlobalShortcuts portal --------------------------------------------------------------------------

func portalHotkey(k LauncherKey, press func()) (stop func(), name string, err error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, "", fmt.Errorf("global shortcut: %w", err)
	}
	s := &portalSession{conn: conn, sig: make(chan *dbus.Signal, 16), gone: make(chan struct{})}
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	if portalVersion(conn, ifaceShortcuts) == 0 {
		return nil, "", errors.New("this Wayland desktop has no global shortcuts portal (KDE Plasma 6 and GNOME 48+ have one)")
	}
	// xdg-desktop-portal 1.19+: name the app for host (unsandboxed) callers, so the desktop remembers the shortcut
	// under orbit.desktop. Older portals don't have it; they work it out from the systemd unit.
	_ = dbusCall(conn, portalDest, portalObj, "org.freedesktop.host.portal.Registry.Register", nil, "orbit",
		map[string]dbus.Variant{})
	conn.Signal(s.sig)
	sessTok := newPortalToken()
	res, err := s.request(ifaceShortcuts+".CreateSession", map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant(sessTok)})
	if err != nil {
		return nil, "", shortcutErr(err)
	}
	s.handle = dbus.ObjectPath(portalSessionPath(conn.Names()[0], sessTok))
	if h := vString(res["session_handle"]); h != "" {
		s.handle = dbus.ObjectPath(h)
	} else if h, isPath := res["session_handle"].Value().(dbus.ObjectPath); isPath && h != "" {
		s.handle = h
	}
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(ifaceShortcuts), dbus.WithMatchMember("Activated")); err != nil {
		return nil, "", fmt.Errorf("global shortcut: %w", err)
	}
	type shortcut struct {
		ID    string
		Props map[string]dbus.Variant
	}
	want := []shortcut{{launcherID, map[string]dbus.Variant{
		"description":       dbus.MakeVariant("Orbithread Quick search"),
		"preferred_trigger": dbus.MakeVariant(shortcutTrigger(k.ID)),
	}}}
	res, err = s.request(ifaceShortcuts+".BindShortcuts", s.handle, want, "", map[string]dbus.Variant{})
	if err != nil {
		return nil, "", shortcutErr(err)
	}
	var got []shortcut
	if v, has := res["shortcuts"]; has {
		_ = dbus.Store([]any{v.Value()}, &got)
	}
	for _, sc := range got {
		if sc.ID == launcherID {
			name = vString(sc.Props["trigger_description"])
		}
	}
	go func() {
		for sg := range s.sig {
			if sg.Name == ifaceShortcuts+".Activated" && len(sg.Body) >= 2 {
				if p, _ := sg.Body[0].(dbus.ObjectPath); p == s.handle {
					if id, _ := sg.Body[1].(string); id == launcherID {
						press()
					}
				}
			}
		}
	}()
	ok = true
	return func() {
		_ = dbusCall(conn, portalDest, s.handle, ifaceSession+".Close", nil)
		conn.Close()
	}, name, nil
}

// shortcutErr rewords the screen-sharing portal's messages (portalSession.request) for the shortcut.
func shortcutErr(err error) error {
	if errors.Is(err, errPortalCancelled) {
		return errors.New("the global shortcut was declined on this PC")
	}
	return fmt.Errorf("global shortcut: %w", err)
}
