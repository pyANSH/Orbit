// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Screen view and control on Wayland through xdg-desktop-portal (screen_linux.go).
//
// One portal session per process, shared by capture and input, on its own D-Bus connection (the portal ends the
// session when that connection closes, so nothing outlives Orbit):
//
//	RemoteDesktop.CreateSession → RemoteDesktop.SelectDevices (keyboard|pointer, persist_mode 2, restore_token)
//	→ ScreenCast.SelectSources on the same session (monitors, multiple, cursor embedded) → RemoteDesktop.Start
//	(the consent dialog; streams + restore_token) → ScreenCast.OpenPipeWireRemote per capture (a PipeWire fd).
//
// The restore token (single use: every Start returns the next one) is kept in DataDir()/screen-portal.json, so the
// dialog shows once. RemoteDesktop persistence needs interface version 2 (xdg-desktop-portal 1.17+; Ubuntu 22.04
// has version 1): there, when /dev/uinput is writable, the session is ScreenCast only (persisted since ScreenCast
// version 4) and input goes through uinput; without uinput it stays a RemoteDesktop session and the dialog shows
// for every new session. Without RemoteDesktop at all the session is ScreenCast only and input needs uinput.
//
// Requests are asynchronous: the reply is a Request object path, the answer its Response signal. Orbit subscribes
// to the path it expects (…/request/<sender>/<handle_token>) before calling, then waits up to portalConsentWait
// (the user may have to click the dialog). The session closes after portalIdle without a grab or input and no open
// grabber, and reopens on demand (silently with the restore token). When the user stops sharing from the desktop
// (the portal closes the session), the token is dropped and no session reopens for portalStopGap.
//
// Future work: the portal's ConnectToEIS (libei) is the newer input path, but it needs the C library; Orbit uses
// the Notify* methods, which every RemoteDesktop version has.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	portalDest    = "org.freedesktop.portal.Desktop"
	portalObj     = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	ifaceRemote   = "org.freedesktop.portal.RemoteDesktop"
	ifaceCast     = "org.freedesktop.portal.ScreenCast"
	ifaceRequest  = "org.freedesktop.portal.Request"
	ifaceSession  = "org.freedesktop.portal.Session"
	portalIdle    = 2 * time.Minute
	portalRetry   = 20 * time.Second // after a failed or cancelled open, fail fast this long (no dialog storm)
	portalStopGap = time.Minute      // after the user stopped sharing on the PC, refuse to reopen this long
	portalJanitor = 15 * time.Second
)

// portalConsentWait is how long a portal request may wait for its answer (the user clicking the dialog).
var portalConsentWait = 2 * time.Minute

// portalTokenPath is the restore token file (tests point it elsewhere).
var portalTokenPath = func() string { return filepath.Join(DataDir(), "screen-portal.json") }

var errNeedGst = errors.New("screen capture on Wayland needs GStreamer with PipeWire: sudo apt install " +
	"gstreamer1.0-tools gstreamer1.0-pipewire gstreamer1.0-plugins-base gstreamer1.0-plugins-good")

var errNoScreenCast = errors.New("this Wayland desktop has no screen sharing portal (org.freedesktop.portal.ScreenCast): " +
	"install xdg-desktop-portal with your desktop's backend (xdg-desktop-portal-gnome on GNOME, " +
	"xdg-desktop-portal-kde on KDE Plasma)")

var errPortalClosed = errors.New("the screen sharing session was ended on this PC")

// portalSession is one open portal session.
type portalSession struct {
	conn    *dbus.Conn
	handle  dbus.ObjectPath
	remote  bool   // a RemoteDesktop session: input goes through the portal
	devices uint32 // granted devices (portalDevice*); 0 = not reported
	streams []portalStream
	mons    []Monitor // streams[i] is mons[i]
	sig     chan *dbus.Signal
	gone    chan struct{}
	once    sync.Once
	byUs    atomic.Bool // close was called (a Closed signal after it isn't the user stopping)
}

func (s *portalSession) ended() bool {
	select {
	case <-s.gone:
		return true
	default:
		return false
	}
}

func (s *portalSession) markGone() { s.once.Do(func() { close(s.gone) }) }

// close ends the session and its connection (which also stops the watcher: closing the connection closes sig).
func (s *portalSession) close() {
	s.byUs.Store(true)
	if s.handle != "" && !s.ended() {
		_ = dbusCall(s.conn, portalDest, s.handle, ifaceSession+".Close", nil)
	}
	s.markGone()
	s.conn.Close()
}

var portal struct {
	sync.Mutex
	s       *portalSession
	users   int // open grabbers
	used    time.Time
	failErr error
	failAt  time.Time
	failFor time.Duration
	janitor bool
}

var portalOpenMu sync.Mutex // one open at a time; others wait for its result

// portalCurrent is the open session (nil when none), marked as used. It never opens one, so it never shows the
// dialog.
func portalCurrent() *portalSession {
	portal.Lock()
	defer portal.Unlock()
	if portal.s == nil || portal.s.ended() {
		return nil
	}
	portal.used = time.Now()
	return portal.s
}

// portalEnsure returns the open session, opening one when there is none (which may show the consent dialog and
// wait for it).
func portalEnsure() (*portalSession, error) {
	if s := portalCurrent(); s != nil {
		return s, nil
	}
	portalOpenMu.Lock()
	defer portalOpenMu.Unlock()
	if s := portalCurrent(); s != nil {
		return s, nil
	}
	portal.Lock()
	if portal.failErr != nil && time.Since(portal.failAt) < portal.failFor {
		err := portal.failErr
		portal.Unlock()
		return nil, err
	}
	portal.Unlock()
	s, err := openPortalSession()
	portal.Lock()
	defer portal.Unlock()
	if err != nil {
		portal.failErr, portal.failAt, portal.failFor = err, time.Now(), portalRetry
		return nil, err
	}
	old := portal.s
	portal.s, portal.used, portal.failErr = s, time.Now(), nil
	if old != nil {
		go old.close()
	}
	if !portal.janitor {
		portal.janitor = true
		go portalJanitorLoop()
	}
	return s, nil
}

// portalJanitorLoop closes the session once it has been idle for portalIdle with no grabber open, then exits.
func portalJanitorLoop() {
	t := time.NewTicker(portalJanitor)
	defer t.Stop()
	for range t.C {
		portal.Lock()
		s := portal.s
		if s != nil && !s.ended() && (portal.users > 0 || time.Since(portal.used) < portalIdle) {
			portal.Unlock()
			continue
		}
		portal.s, portal.janitor = nil, false
		portal.Unlock()
		if s != nil {
			s.close()
		}
		return
	}
}

func portalAcquire() {
	portal.Lock()
	portal.users++
	portal.used = time.Now()
	portal.Unlock()
}

func portalRelease() {
	portal.Lock()
	portal.users = max(portal.users-1, 0)
	portal.used = time.Now()
	portal.Unlock()
}

// portalVersion reads an interface's version property; 0 when the portal lacks the interface.
func portalVersion(conn *dbus.Conn, iface string) uint32 {
	return portalU32(conn, iface, "version")
}

func portalU32(conn *dbus.Conn, iface, prop string) uint32 {
	v, err := dbusProp(conn, portalDest, portalObj, iface, prop)
	if err != nil {
		return 0
	}
	return uint32(vInt64(v))
}

// openPortalSession runs the portal handshake (portal_linux.go header).
func openPortalSession() (*portalSession, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("screen sharing needs the desktop's D-Bus session bus: %w", err)
	}
	s := &portalSession{conn: conn, sig: make(chan *dbus.Signal, 16), gone: make(chan struct{})}
	ok := false
	defer func() {
		if !ok {
			s.close()
		}
	}()
	scVer := portalVersion(conn, ifaceCast)
	if scVer == 0 {
		return nil, errNoScreenCast
	}
	rdVer := portalVersion(conn, ifaceRemote)
	devTypes := uint32(portalDeviceKeyboard|portalDevicePointer) & portalU32(conn, ifaceRemote, "AvailableDeviceTypes")
	s.remote = rdVer > 0 && devTypes != 0 && (rdVer >= 2 || !uinputWritable())
	kind, iface := "screencast", ifaceCast
	if s.remote {
		kind, iface = "remote", ifaceRemote
	}
	persist := (s.remote && rdVer >= 2) || (!s.remote && scVer >= 4)
	tokPath := portalTokenPath()
	saved := loadPortalToken(tokPath)
	conn.Signal(s.sig)

	sessTok := newPortalToken()
	res, err := s.request(iface+".CreateSession", map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant(sessTok)})
	if err != nil {
		return nil, err
	}
	s.handle = dbus.ObjectPath(portalSessionPath(conn.Names()[0], sessTok))
	if h := vString(res["session_handle"]); h != "" {
		s.handle = dbus.ObjectPath(h)
	} else if h, isPath := res["session_handle"].Value().(dbus.ObjectPath); isPath && h != "" {
		s.handle = h
	}
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(ifaceSession), dbus.WithMatchMember("Closed"),
		dbus.WithMatchObjectPath(s.handle)); err != nil {
		return nil, fmt.Errorf("screen sharing portal: %w", err)
	}
	withToken := func(opts map[string]dbus.Variant) {
		if persist {
			opts["persist_mode"] = dbus.MakeVariant(uint32(portalPersistAlways))
			if saved.Kind == kind && saved.Token != "" {
				opts["restore_token"] = dbus.MakeVariant(saved.Token)
			}
		}
	}
	if s.remote {
		opts := map[string]dbus.Variant{"types": dbus.MakeVariant(devTypes)}
		withToken(opts)
		if _, err := s.request(ifaceRemote+".SelectDevices", s.handle, opts); err != nil {
			return nil, err
		}
	}
	src := map[string]dbus.Variant{"types": dbus.MakeVariant(uint32(portalSourceMonitor)), "multiple": dbus.MakeVariant(true)}
	if scVer >= 2 {
		if mode := portalCursorMode(portalU32(conn, ifaceCast, "AvailableCursorModes")); mode != 0 {
			src["cursor_mode"] = dbus.MakeVariant(mode)
		}
	}
	if !s.remote {
		withToken(src) // a RemoteDesktop session persists through SelectDevices only
	}
	if _, err := s.request(ifaceCast+".SelectSources", s.handle, src); err != nil {
		return nil, err
	}
	res, err = s.request(iface+".Start", s.handle, "", map[string]dbus.Variant{})
	if err != nil {
		return nil, err
	}
	if persist {
		// The token sent is spent either way; keep the new one (none: persistence was refused).
		_ = savePortalToken(tokPath, portalToken{Kind: kind, Token: vString(res["restore_token"])})
	}
	if v, has := res["devices"]; has {
		s.devices = uint32(vInt64(v))
	}
	s.streams = decodePortalStreams(res["streams"])
	if len(s.streams) == 0 {
		return nil, errors.New("no screen was chosen in the screen sharing dialog")
	}
	s.mons = orderPortalStreams(s.streams)
	go s.watch()
	ok = true
	return s, nil
}

// watch marks the session gone when the portal closes it or the connection drops. The portal closing it means the
// user stopped sharing on the PC: the restore token is dropped (the next session asks again) and no session is
// opened for portalStopGap, so a viewer still connected can't bring the sharing straight back.
func (s *portalSession) watch() {
	for sg := range s.sig {
		if sg.Name == ifaceSession+".Closed" && sg.Path == s.handle && !s.byUs.Load() {
			// The gap and the dropped token come first: once the session reads as gone, portalEnsure may run.
			portal.Lock()
			if portal.s == s {
				portal.failErr, portal.failAt, portal.failFor = errPortalClosed, time.Now(), portalStopGap
			}
			portal.Unlock()
			_ = savePortalToken(portalTokenPath(), portalToken{})
			s.markGone()
		}
	}
	s.markGone()
}

// request calls a portal method whose last argument is its options (handle_token is added) and waits for the
// Response of its Request object.
func (s *portalSession) request(method string, args ...any) (map[string]dbus.Variant, error) {
	tok := newPortalToken()
	args[len(args)-1].(map[string]dbus.Variant)["handle_token"] = dbus.MakeVariant(tok)
	want := dbus.ObjectPath(portalRequestPath(s.conn.Names()[0], tok))
	match := func(p dbus.ObjectPath) []dbus.MatchOption {
		return []dbus.MatchOption{dbus.WithMatchInterface(ifaceRequest), dbus.WithMatchMember("Response"),
			dbus.WithMatchObjectPath(p)}
	}
	if err := s.conn.AddMatchSignal(match(want)...); err != nil {
		return nil, fmt.Errorf("screen sharing portal: %w", err)
	}
	defer s.conn.RemoveMatchSignal(match(want)...)
	var got dbus.ObjectPath
	if err := dbusCall(s.conn, portalDest, portalObj, method, []any{&got}, args...); err != nil {
		return nil, fmt.Errorf("screen sharing portal (%s): %w", method, err)
	}
	if got != want && got != "" { // portals before 0.9 pick their own path
		if err := s.conn.AddMatchSignal(match(got)...); err == nil {
			defer s.conn.RemoveMatchSignal(match(got)...)
		}
	}
	timer := time.NewTimer(portalConsentWait)
	defer timer.Stop()
	for {
		select {
		case sg, open := <-s.sig:
			if !open {
				return nil, errors.New("lost the D-Bus connection to the screen sharing portal")
			}
			if sg.Name == ifaceSession+".Closed" && s.handle != "" && sg.Path == s.handle {
				return nil, errPortalClosed
			}
			if sg.Name != ifaceRequest+".Response" || (sg.Path != want && sg.Path != got) || len(sg.Body) < 2 {
				continue
			}
			code, _ := sg.Body[0].(uint32)
			res, _ := sg.Body[1].(map[string]dbus.Variant)
			return res, portalResponseErr(code)
		case <-timer.C:
			if got != "" {
				_ = dbusCall(s.conn, portalDest, got, ifaceRequest+".Close", nil) // dismiss the dialog
			}
			return nil, fmt.Errorf("nobody answered the screen sharing dialog on this PC within %v", portalConsentWait)
		}
	}
}

// decodePortalStreams reads Start's streams, a(ua{sv}): node id and properties (position (ii), size (ii)).
func decodePortalStreams(v dbus.Variant) []portalStream {
	var raw []struct {
		Node  uint32
		Props map[string]dbus.Variant
	}
	if v.Value() == nil || dbus.Store([]any{v.Value()}, &raw) != nil {
		return nil
	}
	out := make([]portalStream, 0, len(raw))
	for _, r := range raw {
		s := portalStream{Node: r.Node}
		if x, y, ok := portalPair(r.Props["position"]); ok {
			s.X, s.Y, s.HasPos = x, y, true
		}
		if w, h, ok := portalPair(r.Props["size"]); ok {
			s.W, s.H = w, h
		}
		if s.W > 0 && s.H > 0 {
			out = append(out, s)
		}
	}
	return out
}

// portalPair reads an (ii) property.
func portalPair(v dbus.Variant) (a, b int, ok bool) {
	var p struct{ A, B int32 }
	if v.Value() == nil || dbus.Store([]any{v.Value()}, &p) != nil {
		return 0, 0, false
	}
	return int(p.A), int(p.B), true
}

// pipewireFD opens the session's PipeWire remote (a new fd each time, owned by the caller).
func (s *portalSession) pipewireFD() (*os.File, error) {
	var fd dbus.UnixFD
	if err := dbusCall(s.conn, portalDest, portalObj, ifaceCast+".OpenPipeWireRemote", []any{&fd}, s.handle,
		map[string]dbus.Variant{}); err != nil {
		return nil, fmt.Errorf("screen sharing portal (OpenPipeWireRemote): %w", err)
	}
	if fd < 0 {
		return nil, errors.New("the screen sharing portal sent no PipeWire connection")
	}
	return os.NewFile(uintptr(fd), "pipewire"), nil
}

// ---- Monitors / OpenScreen / SendInputEvents -------------------------------------------------------------

func portalMonitors() ([]Monitor, error) {
	s, err := portalEnsure()
	if err != nil {
		return nil, err
	}
	return append([]Monitor(nil), s.mons...), nil
}

func portalOpen(m Monitor, w, h int) (Grabber, error) {
	s, err := portalEnsure()
	if err != nil {
		return nil, err
	}
	if sameMonitor(s.mons, m) < 0 {
		return nil, errors.New("that display is gone")
	}
	if !onPath("gst-launch-1.0") || !gstElement("pipewiresrc") {
		return nil, errNeedGst
	}
	// Restarts attach to the session that is open then (never open one: that could show the dialog).
	launch := func(bool) (*exec.Cmd, io.ReadCloser, *capTail, error) {
		cur := portalCurrent()
		if cur == nil {
			return nil, nil, nil, errPortalClosed
		}
		i := sameMonitor(cur.mons, m)
		if i < 0 {
			return nil, nil, nil, errors.New("that display is gone")
		}
		f, err := cur.pipewireFD()
		if err != nil {
			return nil, nil, nil, err
		}
		return startCapture("gst-launch-1.0", gstPipewireArgs(cur.streams[i].Node, w, h, 3, 4), []*os.File{f}, 4)
	}
	portalAcquire()
	return newProcGrabber(w, h, launch, portalRelease, false) // Close releases, also on error
}

var portalInputMu sync.Mutex

func portalInput(m Monitor, evs []InputEvent) error {
	s, err := portalEnsure()
	if err != nil {
		return err
	}
	if !s.remote || s.devices&(portalDeviceKeyboard|portalDevicePointer) == 0 && s.devices != 0 {
		if !uinputWritable() {
			if s.remote {
				return fmt.Errorf("the screen sharing dialog didn't allow remote control; %w", errNoUinput)
			}
			return fmt.Errorf("this desktop's portal has no remote control (RemoteDesktop) Orbithread can keep; %w", errNoUinput)
		}
		return uinputSend(m, s.mons, evs)
	}
	i := sameMonitor(s.mons, m)
	if i < 0 {
		return errors.New("that display is gone")
	}
	st := s.streams[i]
	portalInputMu.Lock()
	defer portalInputMu.Unlock()
	notify := func(method string, args ...any) error {
		a := append([]any{s.handle, map[string]dbus.Variant{}}, args...)
		if err := dbusCall(s.conn, portalDest, portalObj, ifaceRemote+"."+method, nil, a...); err != nil {
			return fmt.Errorf("remote control (%s): %w", method, err)
		}
		return nil
	}
	state := func(down bool) uint32 {
		if down {
			return 1
		}
		return 0
	}
	button := func(name string, down bool) error {
		b, ok := uinputButtons[name]
		if !ok {
			b = evBtnLeft
		}
		return notify("NotifyPointerButton", b, state(down))
	}
	press := func(k Key, scan uint16, down bool) error {
		c, ok := evdevKeyScan(k, scan)
		if !ok {
			return nil // no Linux key: skipped, like the Mac build
		}
		return notify("NotifyKeyboardKeycode", int32(c), state(down))
	}
	for _, e := range evs {
		var err error
		switch e.Kind {
		case "move":
			// Stream-relative logical coordinates, through the pixel grid like the Windows build.
			px, py := movePixel(Monitor{Width: st.W, Height: st.H}, e.X, e.Y)
			err = notify("NotifyPointerMotionAbsolute", st.Node, float64(px), float64(py))
		case "rel":
			if e.DX != 0 || e.DY != 0 {
				err = notify("NotifyPointerMotion", float64(e.DX), float64(e.DY))
			}
		case "down", "up":
			err = button(e.Button, e.Kind == "down")
		case "click":
			for range min(max(e.Count, 1), 2) {
				if err = button(e.Button, true); err == nil {
					err = button(e.Button, false)
				}
				if err != nil {
					break
				}
			}
		case "scroll":
			// Windows signs: dy > 0 = wheel up; the portal's vertical axis grows downwards. dx > 0 = right on both.
			if e.DY != 0 {
				err = notify("NotifyPointerAxisDiscrete", uint32(0), int32(-e.DY))
			}
			if e.DX != 0 && err == nil {
				err = notify("NotifyPointerAxisDiscrete", uint32(1), int32(e.DX))
			}
		case "text":
			for _, r := range normalizeNewlines(e.Text) {
				ks := textKeysym(r)
				if ks == 0 {
					continue
				}
				if err = notify("NotifyKeyboardKeysym", int32(ks), uint32(1)); err == nil {
					err = notify("NotifyKeyboardKeysym", int32(ks), uint32(0))
				}
				if err != nil {
					break
				}
			}
		case "vk":
			if len(e.Keys) > 0 {
				err = press(e.Keys[0], e.Scan, !e.Up)
			}
		case "key", "keydown", "keyup":
			if e.Kind != "keyup" {
				for _, k := range e.Keys {
					if err = press(k, 0, true); err != nil {
						break
					}
				}
			}
			if e.Kind != "keydown" && err == nil {
				for i := len(e.Keys) - 1; i >= 0 && err == nil; i-- {
					err = press(e.Keys[i], 0, false)
				}
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}
