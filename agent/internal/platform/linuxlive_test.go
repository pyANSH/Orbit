// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Live checks of the Linux desktop integration against real D-Bus daemons, gsettings/dconf, an X server (Xvfb) and
// xclip, with small stand-ins for the services a container doesn't have (GeoClue, fprintd, BlueZ, the portal's
// Settings, Plasma's notification server). They run only with ORBIT_LINUX_LIVE=1, inside a session such as
// packaging/linux/live-test.sh sets up (dbus-run-session, a second dbus-daemon as the system bus, Xvfb).

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
	"golang.org/x/sys/unix"
)

func live(t *testing.T) {
	t.Helper()
	if os.Getenv("ORBIT_LINUX_LIVE") != "1" {
		t.Skip("set ORBIT_LINUX_LIVE=1 (packaging/linux/live-test.sh)")
	}
}

// serve owns name on conn and exports v at path as iface.
func serve(t *testing.T, conn *dbus.Conn, name string, path dbus.ObjectPath, iface string, v any) {
	t.Helper()
	if err := conn.Export(v, path, iface); err != nil {
		t.Fatal(err)
	}
	if name != "" {
		if r, err := conn.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
			t.Fatalf("own %s: %v %v", name, r, err)
		}
	}
}

func TestLiveDNDGnome(t *testing.T) {
	live(t)
	t.Setenv("XDG_CURRENT_DESKTOP", "ubuntu:GNOME")
	dndLinux.backend, dndLinux.at = "", time.Time{}
	if err := SetDND(true); err != nil {
		t.Fatal(err)
	}
	if out, _ := exec.Command("gsettings", "get", "org.gnome.desktop.notifications", "show-banners").Output(); strings.TrimSpace(string(out)) != "false" {
		t.Fatalf("show-banners %q", out)
	}
	if on, ok := DNDState(); !on || !ok || !DNDSettable() {
		t.Fatalf("state %v %v settable %v", on, ok, DNDSettable())
	}
	exec.Command("gsettings", "set", "org.gnome.desktop.notifications", "show-banners", "true").Run() // the top bar's switch
	time.Sleep(dndCache + 100*time.Millisecond)
	if on, ok := DNDState(); on || !ok {
		t.Fatalf("after the desktop turned it off: %v %v", on, ok)
	}
}

type fakeNotes struct{ cookies map[uint32]bool }

func (f *fakeNotes) Inhibit(app, reason string, hints map[string]dbus.Variant) (uint32, *dbus.Error) {
	f.cookies[7] = true
	return 7, nil
}
func (f *fakeNotes) UnInhibit(c uint32) *dbus.Error { delete(f.cookies, c); return nil }

func TestLiveDNDKDE(t *testing.T) {
	live(t)
	t.Setenv("XDG_CURRENT_DESKTOP", "KDE")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	f := &fakeNotes{cookies: map[uint32]bool{}}
	const path = "/org/freedesktop/Notifications"
	props, err := prop.Export(srv, path, prop.Map{"org.freedesktop.Notifications": {
		"Inhibited": {Value: false, Emit: prop.EmitFalse}}})
	if err != nil {
		t.Fatal(err)
	}
	serve(t, srv, "org.freedesktop.Notifications", path, "org.freedesktop.Notifications", f)
	dndLinux.backend, dndLinux.at, dndLinux.hasCk = "", time.Time{}, false
	if on, ok := DNDState(); on || !ok {
		t.Fatalf("initial %v %v", on, ok)
	}
	if err := SetDND(true); err != nil || !f.cookies[7] {
		t.Fatalf("inhibit: %v %v", err, f.cookies)
	}
	if on, _ := DNDState(); !on {
		t.Fatal("not on after Inhibit")
	}
	if err := SetDND(false); err != nil || len(f.cookies) != 0 {
		t.Fatalf("uninhibit: %v %v", err, f.cookies)
	}
	props.SetMust("org.freedesktop.Notifications", "Inhibited", true) // another app inhibits
	dndLinux.at = time.Time{}
	if on, _ := DNDState(); !on {
		t.Fatal("Inhibited property not read")
	}
	props.SetMust("org.freedesktop.Notifications", "Inhibited", false)
	os.WriteFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "plasmanotifyrc"),
		[]byte("[DoNotDisturb]\nUntil="+time.Now().Add(time.Hour).Format("2006,1,2,15,4,5")+"\n"), 0o600)
	dndLinux.at = time.Time{}
	if on, _ := DNDState(); !on {
		t.Fatal("Plasma's own DND not read")
	}
	if err := SetDND(false); !errors.Is(err, errKDEUserDND) {
		t.Fatalf("off with Plasma's own DND: %v", err)
	}
}

type fakeSettings struct{}

func (fakeSettings) ReadOne(ns, key string) (dbus.Variant, *dbus.Error) {
	if ns == "org.freedesktop.appearance" && key == "accent-color" {
		return dbus.MakeVariant(struct{ R, G, B float64 }{0.207, 0.517, 0.894}), nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.portal.Error.NotFound", nil)
}

func TestLiveAccent(t *testing.T) {
	live(t)
	srv, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	serve(t, srv, portalDest, portalObj, ifaceSettings, fakeSettings{})
	if c, ok := SystemAccent(); !ok || c != 0x3584e4 {
		t.Fatalf("%06x %v", c, ok)
	}
}

func TestLiveX11Hotkey(t *testing.T) {
	live(t)
	if os.Getenv("DISPLAY") == "" || !have("xdotool") {
		t.Skip("needs Xvfb and xdotool")
	}
	t.Setenv("XDG_SESSION_TYPE", "x11")
	pressed := make(chan struct{}, 4)
	name, err := SetLauncherHotkey("ctrl+alt+space", func() { pressed <- struct{}{} })
	if err != nil || name != "Ctrl+Alt+Space" {
		t.Fatalf("%q %v", name, err)
	}
	for _, numlock := range []bool{false, true} {
		if numlock {
			exec.Command("xdotool", "key", "Num_Lock").Run()
		}
		if out, err := exec.Command("xdotool", "key", "ctrl+alt+space").CombinedOutput(); err != nil {
			t.Fatalf("xdotool: %v %s", err, out)
		}
		select {
		case <-pressed:
		case <-time.After(3 * time.Second):
			t.Fatalf("no press (num lock %v)", numlock)
		}
		time.Sleep(hotkeyDebounce)
	}
	exec.Command("xdotool", "key", "Num_Lock").Run()
	// Another client has Super+Shift+K: Orbit's grab must report it taken.
	x, err := lxXDial()
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	k, _ := LauncherKeyByID("super+shift+k")
	r, _ := x.call(xwGetKeyboardMapping(x.keys[0], x.keys[1]-x.keys[0]+1))
	code := xwKeycodeFor(r, x.keys[0], k.code)
	x.send(xwGrabKey(x.root, uint16(k.mods), code))
	x.call(xwGetInputFocus())
	if _, err := SetLauncherHotkey("super+shift+k", func() {}); !errors.Is(err, ErrHotkeyTaken) {
		t.Fatalf("taken: %v", err)
	}
	if _, err := SetLauncherHotkey("", nil); err != nil {
		t.Fatal(err)
	}
}

func TestLiveClipboardFiles(t *testing.T) {
	live(t)
	if os.Getenv("DISPLAY") == "" || !have("xclip") {
		t.Skip("needs Xvfb and xclip")
	}
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a b.txt"), filepath.Join(dir, "ü.png")
	os.WriteFile(a, []byte("a"), 0o600)
	os.WriteFile(b, []byte("b"), 0o600)
	if err := SetClipboardFiles([]string{a, b}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	got, err := ClipboardFiles()
	if err != nil || len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("%q %v", got, err)
	}
	out, _ := exec.Command("xclip", "-selection", "clipboard", "-o", "-t", "text/uri-list").Output()
	if !strings.HasPrefix(string(out), "file://"+dir+"/a%20b.txt\r\n") {
		t.Fatalf("uri-list %q", out)
	}
	clipSet("xclip", "", []byte("plain")) // SetClipboardText refuses under tests
	time.Sleep(300 * time.Millisecond)
	if got, _ := ClipboardFiles(); len(got) != 0 {
		t.Fatalf("text clip read as files: %q", got)
	}
}

// ---- system bus stand-ins -------------------------------------------------------------------------------------------

func systemConn(t *testing.T) *dbus.Conn {
	t.Helper()
	if os.Getenv("DBUS_SYSTEM_BUS_ADDRESS") == "" {
		t.Skip("needs a test system bus (DBUS_SYSTEM_BUS_ADDRESS)")
	}
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type fakeGeoManager struct{}

func (fakeGeoManager) GetClient() (dbus.ObjectPath, *dbus.Error) {
	return "/org/freedesktop/GeoClue2/Client/1", nil
}

type fakeGeoClient struct {
	conn    *dbus.Conn
	props   *prop.Properties
	started chan string
}

func (c *fakeGeoClient) Start() *dbus.Error {
	id, _ := c.props.Get("org.freedesktop.GeoClue2.Client", "DesktopId")
	c.started <- id.Value().(string)
	go func() {
		time.Sleep(200 * time.Millisecond)
		c.conn.Emit("/org/freedesktop/GeoClue2/Client/1", "org.freedesktop.GeoClue2.Client.LocationUpdated",
			dbus.ObjectPath("/"), dbus.ObjectPath("/org/freedesktop/GeoClue2/Client/1/Location/1"))
	}()
	return nil
}
func (c *fakeGeoClient) Stop() *dbus.Error { return nil }

func TestLiveGeoClue(t *testing.T) {
	live(t)
	srv := systemConn(t)
	defer srv.Close()
	cl := &fakeGeoClient{conn: srv, started: make(chan string, 1)}
	var err error
	cl.props, err = prop.Export(srv, "/org/freedesktop/GeoClue2/Client/1", prop.Map{"org.freedesktop.GeoClue2.Client": {
		"DesktopId":              {Value: "", Writable: true, Emit: prop.EmitFalse},
		"RequestedAccuracyLevel": {Value: uint32(0), Writable: true, Emit: prop.EmitFalse},
		"Location":               {Value: dbus.ObjectPath("/"), Emit: prop.EmitFalse},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prop.Export(srv, "/org/freedesktop/GeoClue2/Client/1/Location/1", prop.Map{"org.freedesktop.GeoClue2.Location": {
		"Latitude":  {Value: 52.52, Emit: prop.EmitFalse},
		"Longitude": {Value: 13.405, Emit: prop.EmitFalse},
		"Accuracy":  {Value: 35.4, Emit: prop.EmitFalse},
		"Timestamp": {Value: struct{ Sec, Usec uint64 }{1765000000, 500000}, Emit: prop.EmitFalse},
	}}); err != nil {
		t.Fatal(err)
	}
	srv.Export(cl, "/org/freedesktop/GeoClue2/Client/1", "org.freedesktop.GeoClue2.Client")
	serve(t, srv, geoclueDest, "/org/freedesktop/GeoClue2/Manager", "org.freedesktop.GeoClue2.Manager", fakeGeoManager{})
	loc, err := Location(context.Background())
	if err != nil || loc == nil {
		t.Fatalf("%v %v", loc, err)
	}
	if loc.Lat != 52.52 || loc.Lon != 13.405 || loc.AccuracyM != 35 || loc.Time.Unix() != 1765000000 || loc.Source != "geoclue" {
		t.Fatalf("%+v", loc)
	}
	if id := <-cl.started; id != "orbit" {
		t.Fatalf("DesktopId %q", id)
	}
}

type fakeFprint struct {
	conn    *dbus.Conn
	claimed bool
	tries   int
	matchAt int
}

func (f *fakeFprint) GetDefaultDevice() (dbus.ObjectPath, *dbus.Error) {
	return "/net/reactivated/Fprint/Device/0", nil
}
func (f *fakeFprint) ListEnrolledFingers(user string) ([]string, *dbus.Error) {
	return []string{"right-index-finger"}, nil
}
func (f *fakeFprint) Claim(user string) *dbus.Error { f.claimed = true; return nil }
func (f *fakeFprint) Release() *dbus.Error          { f.claimed = false; return nil }
func (f *fakeFprint) VerifyStop() *dbus.Error       { return nil }
func (f *fakeFprint) VerifyStart(finger string) *dbus.Error {
	f.tries++
	result := "verify-no-match"
	if f.tries == f.matchAt {
		result = "verify-match"
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		f.conn.Emit("/net/reactivated/Fprint/Device/0", fprintDevIface+".VerifyStatus", "verify-retry-scan", false)
		f.conn.Emit("/net/reactivated/Fprint/Device/0", fprintDevIface+".VerifyStatus", result, true)
	}()
	return nil
}

func TestLiveFprint(t *testing.T) {
	live(t)
	srv := systemConn(t)
	defer srv.Close()
	f := &fakeFprint{conn: srv, matchAt: 2}
	srv.Export(f, "/net/reactivated/Fprint/Device/0", fprintDevIface)
	serve(t, srv, fprintDest, "/net/reactivated/Fprint/Manager", "net.reactivated.Fprint.Manager", f)
	helloCache.at = time.Time{}
	if !HelloAvailable() {
		t.Fatal("finger enrolled but not available")
	}
	if ok, err := VerifyUser("Unlock Orbithread"); !ok || err != nil || f.tries != 2 || f.claimed {
		t.Fatalf("second scan matches: %v %v tries %d claimed %v", ok, err, f.tries, f.claimed)
	}
	f.tries, f.matchAt = 0, 99
	if ok, err := VerifyUser("Unlock Orbithread"); ok || err != nil || f.tries != fprintMaxTries {
		t.Fatalf("never matches: %v %v tries %d", ok, err, f.tries)
	}
}

type fakeBluez struct {
	reg chan [2]any // sender, profile path
}

func (b *fakeBluez) RegisterProfile(sender dbus.Sender, path dbus.ObjectPath, uuid string, opts map[string]dbus.Variant) *dbus.Error {
	if uuid != "4f726269-742d-4254-2d48-545450763031" || !vBool(opts["RequireAuthentication"]) ||
		opts["Channel"].Value() != rfcommChannel || vString(opts["Role"]) != "server" {
		return dbus.NewError("org.bluez.Error.InvalidArguments", nil)
	}
	b.reg <- [2]any{string(sender), path}
	return nil
}
func (b *fakeBluez) UnregisterProfile(path dbus.ObjectPath) *dbus.Error { return nil }

type fakeObjects struct{}

func (fakeObjects) GetManagedObjects() (map[dbus.ObjectPath]map[string]map[string]dbus.Variant, *dbus.Error) {
	return map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		"/org/bluez/hci0": {"org.bluez.Adapter1": {"Address": dbus.MakeVariant("00:11:22:33:44:55"), "Powered": dbus.MakeVariant(true)}},
		"/org/bluez/hci0/dev_AA_BB_CC_DD_EE_01": {"org.bluez.Device1": {"Address": dbus.MakeVariant("AA:BB:CC:DD:EE:01"),
			"Paired": dbus.MakeVariant(true), "Name": dbus.MakeVariant("Pixel"), "Icon": dbus.MakeVariant("phone")}},
	}, nil
}

func TestLiveBluezRFCOMM(t *testing.T) {
	live(t)
	srv := systemConn(t)
	defer srv.Close()
	b := &fakeBluez{reg: make(chan [2]any, 1)}
	srv.Export(fakeObjects{}, "/", "org.freedesktop.DBus.ObjectManager")
	for _, d := range []struct {
		path   dbus.ObjectPath
		paired bool
	}{{"/org/bluez/hci0/dev_AA_BB_CC_DD_EE_01", true}, {"/org/bluez/hci0/dev_AA_BB_CC_DD_EE_02", false}} {
		if _, err := prop.Export(srv, d.path, prop.Map{"org.bluez.Device1": {"Paired": {Value: d.paired, Emit: prop.EmitFalse}}}); err != nil {
			t.Fatal(err)
		}
	}
	serve(t, srv, bluezDest, "/org/bluez", "org.bluez.ProfileManager1", b)

	if r := BluetoothRadio(); !r.Present || !r.On || r.Addr != "00:11:22:33:44:55" {
		t.Fatalf("radio %+v", r)
	}
	if ph, err := BondedPhones(context.Background()); err != nil || len(ph) != 1 || ph[0].Name != "Pixel" {
		t.Fatalf("phones %+v %v", ph, err)
	}
	ln, err := ListenRFCOMM("4F726269-742D-4254-2D48-545450763031", "Orbit")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	reg := <-b.reg
	connect := func(dev dbus.ObjectPath) (int, error) {
		fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		call := srv.Object(reg[0].(string), reg[1].(dbus.ObjectPath)).Call(bluezProfile+".NewConnection", 0, dev,
			dbus.UnixFD(fds[1]), map[string]dbus.Variant{})
		unix.Close(fds[1])
		return fds[0], call.Err
	}
	if fd, err := connect("/org/bluez/hci0/dev_AA_BB_CC_DD_EE_02"); err == nil {
		t.Fatal("unpaired device accepted")
	} else {
		unix.Close(fd)
	}
	peer, err := connect("/org/bluez/hci0/dev_AA_BB_CC_DD_EE_01")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if c.RemoteAddr().String() != "AA:BB:CC:DD:EE:01" || ln.Addr().String() != "00:11:22:33:44:55" {
		t.Fatalf("addrs %v %v", c.RemoteAddr(), ln.Addr())
	}
	unix.Write(peer, []byte("GET /api/ping HTTP/1.1\r\n"))
	buf := make([]byte, 64)
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := c.Read(buf)
	if err != nil || !strings.HasPrefix(string(buf[:n]), "GET /api/ping") {
		t.Fatalf("read %q %v", buf[:n], err)
	}
	c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, err := c.Read(buf); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
	}
	c.Write([]byte("HTTP/1.1 200 OK\r\n"))
	c.Close()
	got, _ := io.ReadAll(os.NewFile(uintptr(peer), "peer"))
	if string(got) != "HTTP/1.1 200 OK\r\n" {
		t.Fatalf("peer got %q", got)
	}
	ln.Close()
	if _, err := ln.Accept(); err == nil {
		t.Fatal("accept after close")
	}
}
