// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// The Bluetooth link (PROTOCOL 20.2) on Linux, through BlueZ (org.bluez on the system bus): Orbit exports an
// org.bluez.Profile1 object and registers it with ProfileManager1.RegisterProfile for the service UUID, role server,
// on a fixed RFCOMM channel (rfcommChannel; the phone finds it by UUID through SDP, which BlueZ publishes), with
// RequireAuthentication (bonded, encrypted links only) and no per-connection authorisation prompt. Every link the
// phone opens arrives as NewConnection with the connected RFCOMM socket's file descriptor; a device that isn't
// paired is refused at once ("bluetooth: refused a link from an unpaired device"), like on the Mac. The socket is
// used as the net.Conn directly (non-blocking, so deadlines work); Close shuts it down first, so the phone sees the
// end even if it stopped reading.
//
// The profile lives on a system bus connection of its own: closing the listener unregisters it, and if Orbit dies
// BlueZ drops the profile with the connection. Radio: the first Adapter1 (hci0 normally) — Powered, Address.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// BTAddr is a Bluetooth device address as net.Addr ("AA:BB:CC:DD:EE:FF").
type BTAddr string

func (a BTAddr) Network() string { return "bluetooth" }
func (a BTAddr) String() string  { return string(a) }

const (
	bluezDest      = "org.bluez"
	bluezProfile   = "org.bluez.Profile1"
	rfcommProfile  = dbus.ObjectPath("/dev/orbit/rfcomm")
	rfcommChannel  = uint16(23)
	rfcommBacklog  = 8
	bluezAdapterIf = "org.bluez.Adapter1"
)

var errRFCOMMClosed = errors.New("bluetooth: listener closed")

type bzListener struct {
	conn  *dbus.Conn
	local BTAddr
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

// bzProfile is the exported org.bluez.Profile1.
type bzProfile struct{ l *bzListener }

func (p bzProfile) Release() *dbus.Error {
	log.Printf("bluetooth: BlueZ released the Orbithread profile")
	p.l.shut()
	return nil
}

func (p bzProfile) RequestDisconnection(dev dbus.ObjectPath) *dbus.Error { return nil }

func (p bzProfile) NewConnection(dev dbus.ObjectPath, fd dbus.UnixFD, props map[string]dbus.Variant) *dbus.Error {
	addr := bluezPathAddr(dev)
	if v, err := dbusProp(p.l.conn, bluezDest, dev, "org.bluez.Device1", "Paired"); err != nil || !vBool(v) {
		unix.Close(int(fd))
		log.Printf("bluetooth: refused a link from an unpaired device %s", addr)
		return dbus.NewError("org.bluez.Error.Rejected", []any{"not paired"})
	}
	c, err := newBTConn(int(fd), p.l.local, BTAddr(addr))
	if err != nil {
		unix.Close(int(fd))
		return dbus.NewError("org.bluez.Error.Failed", []any{err.Error()})
	}
	select {
	case p.l.conns <- c:
		return nil
	case <-p.l.done:
	case <-time.After(5 * time.Second): // the server stopped accepting
	}
	c.Close()
	return dbus.NewError("org.bluez.Error.Rejected", []any{"busy"})
}

// bluezPathAddr turns /org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF into "AA:BB:CC:DD:EE:FF".
func bluezPathAddr(p dbus.ObjectPath) string {
	s := string(p)
	i := strings.LastIndex(s, "/dev_")
	if i < 0 {
		return ""
	}
	return strings.ToUpper(strings.ReplaceAll(s[i+5:], "_", ":"))
}

// ListenRFCOMM registers the RFCOMM service uuid named name with BlueZ.
func ListenRFCOMM(uuid, name string) (net.Listener, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, fmt.Errorf("bluetooth: no system bus: %w", err)
	}
	if !dbusHasOwner(conn, bluezDest) {
		conn.Close()
		return nil, errors.New("bluetooth: BlueZ (bluetoothd) isn't running")
	}
	l := &bzListener{conn: conn, local: BTAddr(BluetoothRadioAddr()), conns: make(chan net.Conn, rfcommBacklog),
		done: make(chan struct{})}
	if err := conn.Export(bzProfile{l}, rfcommProfile, bluezProfile); err != nil {
		conn.Close()
		return nil, err
	}
	opts := map[string]dbus.Variant{
		"Name":                  dbus.MakeVariant(name),
		"Role":                  dbus.MakeVariant("server"),
		"Channel":               dbus.MakeVariant(rfcommChannel),
		"RequireAuthentication": dbus.MakeVariant(true),
		"RequireAuthorization":  dbus.MakeVariant(false),
		"AutoConnect":           dbus.MakeVariant(false),
	}
	if err := dbusCall(conn, bluezDest, "/org/bluez", "org.bluez.ProfileManager1.RegisterProfile", nil,
		rfcommProfile, strings.ToLower(uuid), opts); err != nil {
		conn.Close()
		return nil, fmt.Errorf("bluetooth: RegisterProfile: %w", err)
	}
	return l, nil
}

func (l *bzListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, errRFCOMMClosed
	}
}

func (l *bzListener) shut() { l.once.Do(func() { close(l.done) }) }

func (l *bzListener) Close() error {
	l.shut()
	_ = dbusCall(l.conn, bluezDest, "/org/bluez", "org.bluez.ProfileManager1.UnregisterProfile", nil, rfcommProfile)
	l.conn.Close()
	for {
		select {
		case c := <-l.conns:
			c.Close()
		default:
			return nil
		}
	}
}

func (l *bzListener) Addr() net.Addr { return l.local }

// btConn is a connected RFCOMM socket as a net.Conn.
type btConn struct {
	*os.File
	local, remote BTAddr
}

func newBTConn(fd int, local, remote BTAddr) (*btConn, error) {
	if err := unix.SetNonblock(fd, true); err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "rfcomm:"+string(remote))
	if f == nil {
		return nil, errors.New("bluetooth: bad socket")
	}
	return &btConn{File: f, local: local, remote: remote}, nil
}

func (c *btConn) Close() error {
	if rc, err := c.File.SyscallConn(); err == nil {
		rc.Control(func(fd uintptr) { unix.Shutdown(int(fd), unix.SHUT_RDWR) })
	}
	return c.File.Close()
}

func (c *btConn) LocalAddr() net.Addr  { return c.local }
func (c *btConn) RemoteAddr() net.Addr { return c.remote }

// bluezAdapter is the first adapter (sorted path: hci0 before hci1) with its properties; "" when none.
func bluezAdapter() (dbus.ObjectPath, map[string]dbus.Variant) {
	conn, err := systemBus()
	if err != nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbusWait)
	defer cancel()
	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	call := conn.Object(bluezDest, "/").CallWithContext(ctx, "org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0)
	if call.Err != nil || call.Store(&objs) != nil {
		return "", nil
	}
	var paths []dbus.ObjectPath
	for p, ifaces := range objs {
		if _, ok := ifaces[bluezAdapterIf]; ok {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return "", nil
	}
	sort.Slice(paths, func(i, j int) bool { return paths[i] < paths[j] })
	return paths[0], objs[paths[0]][bluezAdapterIf]
}

// BluetoothRadioAddr is the adapter's address ("" without one).
func BluetoothRadioAddr() string {
	_, props := bluezAdapter()
	return strings.ToUpper(vString(props["Address"]))
}

// BluetoothRadio is the adapter: present, powered, its address.
func BluetoothRadio() BTRadio {
	p, props := bluezAdapter()
	if p == "" {
		return BTRadio{}
	}
	return BTRadio{Present: true, On: vBool(props["Powered"]), Addr: strings.ToUpper(vString(props["Address"]))}
}

// BondedPhones lists the phones paired with this PC, for diagnostics.
func BondedPhones(ctx context.Context) ([]BTDevice, error) {
	devs, err := bluezDevices(ctx)
	if err != nil {
		return nil, err
	}
	var out []BTDevice
	for _, d := range devs {
		if d.kind == "phone" {
			out = append(out, BTDevice{ID: d.id, Name: d.name, Connected: d.connected})
		}
	}
	return out, nil
}
