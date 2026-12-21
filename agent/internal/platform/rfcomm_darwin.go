// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"orbit/internal/cocoa"
)

// Bluetooth RFCOMM server on the Mac (PROTOCOL 20.2), the same service as Windows' (rfcomm_windows.go): an SDP
// record under the service UUID published with IOBluetooth, and an RFCOMM channel only devices paired with this
// Mac may open (the phone opens it as a secure socket: authenticated and encrypted). Each accepted channel is
// bridged to a net.Pipe, so the HTTP server gets deadlines and clean cancellation; the server's limits and
// handshake are the same code as Windows'. IOBluetooth is used on the main thread only: its callbacks (a channel
// opened, data, a write done, closed) arrive on the main run loop, which the app runs.

// BTAddr is a Bluetooth device address as net.Addr ("AA:BB:CC:DD:EE:FF").
type BTAddr string

func (a BTAddr) Network() string { return "bluetooth" }
func (a BTAddr) String() string  { return string(a) }

const (
	btPreferredChannel = 10      // the RFCOMM channel asked for; macOS may give another (read back after publishing)
	btDirIncoming      = 1       // kIOBluetoothUserNotificationChannelDirectionIncoming
	btInboxMax         = 4 << 20 // bytes received but not yet read by the HTTP side, at most
	btWritesInFlight   = 4       // writeAsync calls waiting for their completion, at most
	btAcceptQueue      = 8       // opened channels waiting for Accept
)

var (
	btListeners cocoa.Ivar[*rfListener] // the open-notification observer → its listener
	btLinks     cocoa.Ivar[*rfLink]     // a channel's delegate → its link
)

// btClasses defines the observer and the delegate classes once.
var btClasses = sync.OnceFunc(func() {
	cocoa.Define("OrbitRFCOMMObserver", "NSObject", nil,
		cocoa.Method{Sel: "rfcommOpened:channel:", Fn: func(self cocoa.ID, _ cocoa.SEL, note, channel cocoa.ID) {
			defer cocoa.Recover("bluetooth")
			if l := btListeners.Get(self); l != nil {
				l.opened(channel)
			}
		}})
	cocoa.Define("OrbitRFCOMMDelegate", "NSObject", nil,
		cocoa.Method{Sel: "rfcommChannelData:data:length:", Fn: func(self cocoa.ID, _ cocoa.SEL, channel cocoa.ID, data, n uintptr) {
			defer cocoa.Recover("bluetooth")
			if l := btLinks.Get(self); l != nil && data != 0 && n > 0 {
				if !l.in.push(append([]byte(nil), unsafe.Slice((*byte)(cocoa.Ptr(data)), n)...)) {
					log.Printf("bluetooth: link from %s: too much unread data, closing", l.remote)
					l.end()
				}
			}
		}},
		cocoa.Method{Sel: "rfcommChannelWriteComplete:refcon:status:", Fn: func(self cocoa.ID, _ cocoa.SEL, channel cocoa.ID, refcon, status uintptr) {
			defer cocoa.Recover("bluetooth")
			if l := btLinks.Get(self); l != nil {
				l.written(refcon, int32(status))
			}
		}},
		cocoa.Method{Sel: "rfcommChannelClosed:", Fn: func(self cocoa.ID, _ cocoa.SEL, channel cocoa.ID) {
			defer cocoa.Recover("bluetooth")
			if l := btLinks.Get(self); l != nil {
				l.closedByPeer()
			}
		}})
})

type rfListener struct {
	record   cocoa.ID // the published IOBluetoothSDPServiceRecord (retained)
	note     cocoa.ID // the IOBluetoothUserNotification (retained)
	observer cocoa.ID
	local    BTAddr
	conns    chan net.Conn
	done     chan struct{}
	once     sync.Once
}

// ListenRFCOMM publishes the RFCOMM service uuid ("xxxxxxxx-xxxx-…") as name and waits for phones to open it. It
// fails without Bluetooth (no controller, or IOBluetooth missing).
func ListenRFCOMM(uuid, name string) (net.Listener, error) {
	svc, err := sdpUUID128(uuid)
	if err != nil {
		return nil, err
	}
	if !appRunning() {
		return nil, errors.New("bluetooth: needs the Orbithread app's event loop (not --headless)")
	}
	local := BTAddr(BluetoothRadioAddr())
	type result struct {
		l   *rfListener
		err error
	}
	got := make(chan result, 1)
	var abandoned atomic.Bool
	// On the main thread, without waiting for it forever: the caller holds the server's transport lock, which the
	// main thread may be waiting for. A publish that comes after the wait gave up is taken back at once.
	cocoa.Async(func() {
		l, err := btPublish(svc, name, local)
		if l != nil && abandoned.Load() {
			l.release()
			l, err = nil, errors.New("bluetooth: gave up")
		}
		got <- result{l, err}
	})
	select {
	case r := <-got:
		return r.l, r.err
	case <-time.After(btPublishWait):
		abandoned.Store(true)
		return nil, errors.New("bluetooth: the app didn't answer in time")
	}
}

// appRunning: the app's event loop runs (NSApp exists and runs), so main-thread work and IOBluetooth's callbacks
// happen. --headless has none.
func appRunning() bool {
	p := cocoa.Sym("AppKit", "NSApp")
	if p == 0 {
		return false
	}
	app := *(*cocoa.ID)(cocoa.Ptr(p))
	return app != 0 && cocoa.Get[bool](app, "isRunning")
}

// btPublishWait is how long ListenRFCOMM waits for the main thread.
const btPublishWait = 5 * time.Second

// btPublish publishes the service and registers for its channel's opens (main thread).
func btPublish(svc []byte, name string, local BTAddr) (l *rfListener, lerr error) {
	func() {
		if cocoa.Load("IOBluetooth") == 0 || cocoa.Class("IOBluetoothSDPServiceRecord") == 0 {
			lerr = errNoIOBluetooth
			return
		}
		btClasses()
		record := cocoa.Send(cocoa.Class("IOBluetoothSDPServiceRecord"), "publishedServiceRecordWithDictionary:", btServiceDict(svc, name))
		if record == 0 {
			lerr = errors.New("bluetooth: macOS refused the service record")
			return
		}
		cocoa.Retain(record)
		var ch uint8
		if st := cocoa.Get[int32](record, "getRFCOMMChannelID:", unsafe.Pointer(&ch)); st != 0 || ch == 0 {
			cocoa.Send(record, "removeServiceRecord")
			cocoa.Release(record)
			lerr = fmt.Errorf("bluetooth: no RFCOMM channel (IOReturn %#x)", uint32(st))
			return
		}
		l = &rfListener{record: record, local: local, conns: make(chan net.Conn, btAcceptQueue), done: make(chan struct{})}
		l.observer = cocoa.New("OrbitRFCOMMObserver")
		btListeners.Set(l.observer, l)
		l.note = cocoa.Send(cocoa.Class("IOBluetoothRFCOMMChannel"), "registerForChannelOpenNotifications:selector:withChannelID:direction:",
			l.observer, cocoa.Sel("rfcommOpened:channel:"), ch, int64(btDirIncoming))
		if l.note == 0 {
			l.release()
			l, lerr = nil, errors.New("bluetooth: can't watch for incoming links")
			return
		}
		cocoa.Retain(l.note)
		log.Printf("bluetooth: RFCOMM service on channel %d", ch)
	}()
	return l, lerr
}

// btServiceDict is the SDP record in IOBluetooth's dictionary form (attribute "id - name" keys; NSData of 2 or 16
// bytes is a UUID; a dictionary with DataElementType / Size / Value is a typed element): the service class (the
// UUID), RFCOMM over L2CAP on btPreferredChannel, the public browse group and the name. Autoreleased.
func btServiceDict(svc []byte, name string) cocoa.ID {
	num := func(v int64) cocoa.ID { return cocoa.Send(cocoa.Class("NSNumber"), "numberWithLongLong:", v) }
	channel := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObjects:forKeys:",
		cocoa.Array(num(1), num(1), num(btPreferredChannel)),
		cocoa.Array(cocoa.String("DataElementType"), cocoa.String("DataElementSize"), cocoa.String("DataElementValue")))
	l2cap, rfcomm, browse := cocoa.Data([]byte{0x01, 0x00}), cocoa.Data([]byte{0x00, 0x03}), cocoa.Data([]byte{0x10, 0x02})
	return cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObjects:forKeys:",
		cocoa.Array(
			cocoa.Array(cocoa.Data(svc)),
			cocoa.Array(cocoa.Array(l2cap), cocoa.Array(rfcomm, channel)),
			cocoa.Array(browse),
			cocoa.String(name)),
		cocoa.Array(
			cocoa.String("0001 - ServiceClassIDList"),
			cocoa.String("0004 - ProtocolDescriptorList"),
			cocoa.String("0005 - BrowseGroupList*"),
			cocoa.String("0100 - ServiceName*")))
}

// opened is a channel a device opened (main thread): bridged and queued for Accept when the device is paired with
// this Mac, closed otherwise (or when the queue is full or the listener closed).
func (l *rfListener) opened(channel cocoa.ID) {
	dev := cocoa.Send(channel, "getDevice")
	remote := ""
	if dev != 0 {
		remote = btColon(cocoa.GoString(cocoa.Send(dev, "addressString")))
	}
	select {
	case <-l.done:
		cocoa.Send(channel, "closeChannel")
		return
	default:
	}
	if dev == 0 || remote == "" || !cocoa.Get[bool](dev, "isPaired") {
		log.Printf("bluetooth: refused a link from an unpaired device %s", nonEmptyAddr(remote))
		cocoa.Send(channel, "closeChannel")
		return
	}
	link := newRFLink(channel, l.local, BTAddr(remote))
	select {
	case l.conns <- link.conn:
	default:
		log.Printf("bluetooth: too many links waiting, closing the one from %s", remote)
		link.end()
	}
}

func nonEmptyAddr(a string) string {
	if a == "" {
		return "(unknown)"
	}
	return a
}

func (l *rfListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close takes the service away; open links stay until the HTTP server closes them.
func (l *rfListener) Close() error {
	l.once.Do(func() {
		close(l.done)
		cocoa.Async(l.release)
	})
	return nil
}

// release unregisters and unpublishes (main thread).
func (l *rfListener) release() {
	if l.note != 0 {
		cocoa.Send(l.note, "unregister")
		cocoa.Release(l.note)
		l.note = 0
	}
	if l.record != 0 {
		cocoa.Send(l.record, "removeServiceRecord")
		cocoa.Release(l.record)
		l.record = 0
	}
	if l.observer != 0 {
		btListeners.Delete(l.observer)
		cocoa.Release(l.observer)
		l.observer = 0
	}
}

func (l *rfListener) Addr() net.Addr { return l.local }

// rfLink is one open channel bridged to a pipe: the radio's data goes through in (a goroutine writes it into the
// pipe), the HTTP side's bytes go out in writes of at most the channel's MTU, a few in flight.
type rfLink struct {
	channel  cocoa.ID // retained
	delegate cocoa.ID
	remote   BTAddr
	conn     net.Conn // the HTTP side
	pump     net.Conn // the bridge's side
	in       *btInbox
	mtu      int

	slots   chan struct{} // writes in flight
	mu      sync.Mutex
	refcon  uintptr
	pending map[uintptr][]byte // the bytes of each write in flight, kept until it completes
	closed  atomic.Bool
	gone    chan struct{} // closed by end
	endOnce sync.Once
}

// newRFLink sets the delegate (data queued by macOS since the channel opened arrives from here on) and starts the
// pumps. Main thread.
func newRFLink(channel cocoa.ID, local, remote BTAddr) *rfLink {
	a, b := net.Pipe()
	l := &rfLink{channel: cocoa.Retain(channel), remote: remote, pump: b, in: newBTInbox(btInboxMax),
		slots: make(chan struct{}, btWritesInFlight), pending: map[uintptr][]byte{}, gone: make(chan struct{})}
	l.conn = &rfConn{Conn: a, local: local, remote: remote, end: l.end}
	l.mtu = int(cocoa.Get[uint16](channel, "getMTU"))
	if l.mtu <= 0 {
		l.mtu = 127 // RFCOMM's default frame size
	}
	l.delegate = cocoa.New("OrbitRFCOMMDelegate")
	btLinks.Set(l.delegate, l)
	cocoa.Send(channel, "setDelegate:", l.delegate)
	log.Printf("bluetooth: link from %s opened", remote)
	go l.receive()
	go l.send()
	return l
}

// receive moves what the radio received into the pipe.
func (l *rfLink) receive() {
	for {
		p := l.in.pop()
		if p == nil {
			return
		}
		if _, err := l.pump.Write(p); err != nil {
			l.end()
			return
		}
	}
}

// send moves what the HTTP side wrote out over the radio; at the end of its stream (the HTTP side closed) the link
// ends once the last write is through.
func (l *rfLink) send() {
	buf := make([]byte, 8<<10)
	for {
		n, err := l.pump.Read(buf)
		for p := buf[:n]; len(p) > 0; {
			k := min(len(p), l.mtu)
			if !l.write(p[:k]) {
				l.end()
				return
			}
			p = p[k:]
		}
		if err != nil {
			l.drain()
			l.end()
			return
		}
	}
}

// write hands one chunk to writeAsync once a slot is free; false = the link is gone or the write failed.
func (l *rfLink) write(p []byte) bool {
	select {
	case l.slots <- struct{}{}:
	case <-l.gone:
		return false
	}
	chunk := append([]byte(nil), p...)
	l.mu.Lock()
	l.refcon++
	ref := l.refcon
	l.pending[ref] = chunk
	l.mu.Unlock()
	ok := false
	cocoa.Main(func() {
		if l.closed.Load() {
			return
		}
		st := cocoa.Get[int32](l.channel, "writeAsync:length:refcon:", unsafe.Pointer(&chunk[0]), uint16(len(chunk)), ref)
		ok = st == 0
	})
	if !ok {
		l.written(ref, -1)
	}
	return ok
}

// written is a write's completion (main thread, or write's failure): its slot and bytes are free.
func (l *rfLink) written(ref uintptr, status int32) {
	l.mu.Lock()
	_, had := l.pending[ref]
	delete(l.pending, ref)
	l.mu.Unlock()
	if had {
		select {
		case <-l.slots:
		default:
		}
	}
	if status != 0 && status != -1 {
		log.Printf("bluetooth: link to %s: write failed (IOReturn %#x)", l.remote, uint32(status))
		go l.end()
	}
}

// drain waits (briefly) for the writes in flight, so the response's last bytes leave before the channel closes.
func (l *rfLink) drain() {
	deadline := time.Now().Add(endLinger)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		n := len(l.pending)
		l.mu.Unlock()
		if n == 0 {
			return
		}
		select {
		case <-l.gone:
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// closedByPeer: the phone closed the channel (main thread).
func (l *rfLink) closedByPeer() {
	l.closed.Store(true)
	go l.end()
}

// end closes the link once: the pipe, the inbox and the channel (on the main thread).
func (l *rfLink) end() {
	l.endOnce.Do(func() {
		l.closed.Store(true)
		close(l.gone)
		l.in.close()
		l.pump.Close()
		cocoa.Async(func() {
			cocoa.Send(l.channel, "setDelegate:", cocoa.ID(0))
			cocoa.Send(l.channel, "closeChannel")
			cocoa.Release(l.channel)
			btLinks.Delete(l.delegate)
			cocoa.Release(l.delegate)
			l.mu.Lock()
			clear(l.pending)
			l.mu.Unlock()
		})
		log.Printf("bluetooth: link from %s closed", l.remote)
	})
}

// rfConn is the HTTP side of the pipe, with Bluetooth addresses. Closing it closes the pipe only: the send pump
// then delivers the response's last bytes and ends the link itself; endLinger later it ends anyway.
type rfConn struct {
	net.Conn
	local, remote net.Addr
	end           func()
}

const endLinger = 2 * time.Second

func (c *rfConn) Close() error {
	err := c.Conn.Close()
	time.AfterFunc(endLinger, c.end)
	return err
}

func (c *rfConn) LocalAddr() net.Addr  { return c.local }
func (c *rfConn) RemoteAddr() net.Addr { return c.remote }

// btController reads the default Bluetooth controller: present (macOS has one), on (powered on) and its address.
func btController() (present, on bool, addr string) {
	cocoa.Pool(func() {
		if cocoa.Load("IOBluetooth") == 0 || cocoa.Class("IOBluetoothHostController") == 0 {
			return
		}
		c := cocoa.Send(cocoa.Class("IOBluetoothHostController"), "defaultController")
		if c == 0 {
			return
		}
		present = true
		on = cocoa.Get[uint32](c, "powerState")&0xFF == 1 // kBluetoothHCIPowerStateON
		addr = btColon(cocoa.GoString(cocoa.Send(c, "addressAsString")))
	})
	return present, on, addr
}

// BluetoothRadioAddr is this Mac's Bluetooth address ("AA:BB:CC:DD:EE:FF"), or "" without a radio.
func BluetoothRadioAddr() string {
	_, _, addr := btController()
	return addr
}

// BluetoothRadio is this Mac's Bluetooth controller: present, switched on, its address.
func BluetoothRadio() BTRadio {
	present, on, addr := btController()
	return BTRadio{Present: present, On: on, Addr: addr}
}

// BondedPhones lists the phones paired with this Mac (major device class phone), for diagnostics.
func BondedPhones(ctx context.Context) ([]BTDevice, error) {
	paired, err := btScan(ctx)
	if err != nil {
		return nil, err
	}
	var out []BTDevice
	for _, p := range paired {
		if btPhoneClass(p.class) {
			out = append(out, BTDevice{ID: p.id, Name: p.name, Connected: p.connected})
		}
	}
	return out, nil
}
