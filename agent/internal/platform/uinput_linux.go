// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Remote input through /dev/uinput (pure Go ioctls): the fallback when the desktop's portal has no RemoteDesktop
// (or its consent can't be kept) and when xdotool is missing on X11. Three virtual devices, created on first use
// and destroyed after uinputIdle without input:
//
//   - a pointer with absolute ABS_X/ABS_Y 0..65535 (the compositor maps it onto the whole desktop, so a move is
//     placed through the bounding box of all monitors), the three buttons and both wheels;
//   - a relative mouse (REL_X/REL_Y) for trackpad-style moves;
//   - a keyboard with every evdev key. Text goes through US-layout keys only: uinput can't send Unicode.
//
// Opening /dev/uinput needs write access, which Orbit's udev rule grants the logged-in user (uaccess).

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	uinputPath   = "/dev/uinput"
	uinputIdle   = 2 * time.Minute
	uiDevCreate  = 0x5501     // _IO('U', 1)
	uiDevDestroy = 0x5502     // _IO('U', 2)
	uiSetEvBit   = 0x40045564 // _IOW('U', 100, int)
	uiSetKeyBit  = 0x40045565 // _IOW('U', 101, int)
	uiSetRelBit  = 0x40045566 // _IOW('U', 102, int)
	uiSetAbsBit  = 0x40045567 // _IOW('U', 103, int)

	evSyn, evKey, evRel, evAbs = 0, 1, 2, 3
	synReport                  = 0
	relX, relY, relHWheel      = 0, 1, 6
	relWheel                   = 8
	absX, absY                 = 0, 1
	busVirtual                 = 0x06
)

var errNoUinput = errors.New("remote control needs write access to /dev/uinput: install Orbithread's udev rule " +
	"(sudo cp /usr/share/orbit/60-orbit-uinput.rules /etc/udev/rules.d/ — it holds KERNEL==\"uinput\", " +
	"SUBSYSTEM==\"misc\", TAG+=\"uaccess\", OPTIONS+=\"static_node=uinput\" — then sudo udevadm control --reload && " +
	"sudo udevadm trigger, or log out and in)")

// uinputWritable reports whether this user may create virtual input devices.
func uinputWritable() bool { return unix.Access(uinputPath, unix.W_OK) == nil }

type uinputDev struct{ fd int }

var uin struct {
	sync.Mutex
	ptr, rel, kbd *uinputDev
	used          time.Time
	janitor       bool
}

// newUinputDev creates a virtual device: bits maps an ioctl (UI_SET_*BIT) to the codes to enable; abs gives the
// absolute axes' maximum.
func newUinputDev(name string, bits map[uint][]int, abs bool) (*uinputDev, error) {
	fd, err := unix.Open(uinputPath, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) || errors.Is(err, unix.ENOENT) {
			return nil, errNoUinput
		}
		return nil, fmt.Errorf("open %s: %w", uinputPath, err)
	}
	fail := func(what string, err error) (*uinputDev, error) {
		unix.Close(fd)
		return nil, fmt.Errorf("uinput %s: %w", what, err)
	}
	for _, req := range []uint{uiSetEvBit, uiSetKeyBit, uiSetRelBit, uiSetAbsBit} {
		for _, c := range bits[req] {
			if err := unix.IoctlSetInt(fd, req, c); err != nil {
				return fail("setup", err)
			}
		}
	}
	// struct uinput_user_dev: name[80], input_id {bustype, vendor, product, version u16}, ff_effects_max u32,
	// absmax/absmin/absfuzz/absflat [64]s32.
	const absCnt = 64
	dev := make([]byte, 80+8+4+4*absCnt*4)
	copy(dev[:79], name)
	ne := binary.NativeEndian
	ne.PutUint16(dev[80:], busVirtual)
	ne.PutUint16(dev[82:], 0x1209) // pid.codes test vendor
	ne.PutUint16(dev[84:], 0x0b17)
	ne.PutUint16(dev[86:], 1)
	if abs {
		for _, a := range []int{absX, absY} {
			ne.PutUint32(dev[92+4*a:], 65535) // absmax
		}
	}
	if _, err := unix.Write(fd, dev); err != nil {
		return fail("device", err)
	}
	if err := unix.IoctlSetInt(fd, uiDevCreate, 0); err != nil {
		return fail("create", err)
	}
	time.Sleep(200 * time.Millisecond) // the compositor (libinput) adds the device asynchronously
	return &uinputDev{fd: fd}, nil
}

func (d *uinputDev) close() {
	_ = unix.IoctlSetInt(d.fd, uiDevDestroy, 0)
	unix.Close(d.fd)
}

var inputEventSize = int(unsafe.Sizeof(unix.Timeval{})) + 8 // struct input_event

// emit writes events (type, code, value) followed by SYN_REPORT; the kernel stamps the time.
func (d *uinputDev) emit(evs ...[3]int32) error {
	buf := make([]byte, 0, (len(evs)+1)*inputEventSize)
	ne := binary.NativeEndian
	add := func(t, c uint16, v int32) {
		e := make([]byte, inputEventSize)
		o := inputEventSize - 8
		ne.PutUint16(e[o:], t)
		ne.PutUint16(e[o+2:], c)
		ne.PutUint32(e[o+4:], uint32(v))
		buf = append(buf, e...)
	}
	for _, e := range evs {
		add(uint16(e[0]), uint16(e[1]), e[2])
	}
	add(evSyn, synReport, 0)
	for len(buf) > 0 {
		n, err := unix.Write(d.fd, buf)
		if err == unix.EAGAIN || err == unix.EINTR {
			time.Sleep(time.Millisecond)
			continue
		}
		if err != nil {
			return fmt.Errorf("uinput: %w", err)
		}
		buf = buf[n:]
	}
	return nil
}

func uinputPointer() (*uinputDev, error) {
	if uin.ptr == nil {
		d, err := newUinputDev("Orbit remote pointer", map[uint][]int{
			uiSetEvBit:  {evSyn, evKey, evAbs, evRel},
			uiSetKeyBit: {evBtnLeft, evBtnRight, evBtnMiddle},
			uiSetAbsBit: {absX, absY},
			uiSetRelBit: {relWheel, relHWheel},
		}, true)
		if err != nil {
			return nil, err
		}
		uin.ptr = d
	}
	return uin.ptr, nil
}

func uinputMouse() (*uinputDev, error) {
	if uin.rel == nil {
		d, err := newUinputDev("Orbit remote mouse", map[uint][]int{
			uiSetEvBit:  {evSyn, evKey, evRel},
			uiSetKeyBit: {evBtnLeft, evBtnRight, evBtnMiddle},
			uiSetRelBit: {relX, relY},
		}, false)
		if err != nil {
			return nil, err
		}
		uin.rel = d
	}
	return uin.rel, nil
}

func uinputKeyboard() (*uinputDev, error) {
	if uin.kbd == nil {
		keys := make([]int, 0, 248)
		for c := 1; c < 249; c++ {
			keys = append(keys, c)
		}
		d, err := newUinputDev("Orbit remote keyboard", map[uint][]int{
			uiSetEvBit:  {evSyn, evKey},
			uiSetKeyBit: keys,
		}, false)
		if err != nil {
			return nil, err
		}
		uin.kbd = d
	}
	return uin.kbd, nil
}

// uinputJanitor destroys the devices after uinputIdle without input. uin is locked by the caller of the start.
func uinputJanitor() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for range t.C {
		uin.Lock()
		if time.Since(uin.used) < uinputIdle {
			uin.Unlock()
			continue
		}
		for _, d := range []**uinputDev{&uin.ptr, &uin.rel, &uin.kbd} {
			if *d != nil {
				(*d).close()
				*d = nil
			}
		}
		uin.janitor = false
		uin.Unlock()
		return
	}
}

var uinputButtons = map[string]int32{"left": evBtnLeft, "right": evBtnRight, "middle": evBtnMiddle}

// uinputSend injects evs on m; mons (the whole desktop) places absolute moves (m alone when empty).
func uinputSend(m Monitor, mons []Monitor, evs []InputEvent) error {
	if len(mons) == 0 {
		mons = []Monitor{m}
	}
	// Check text first: nothing is typed when a character has no US key.
	for _, e := range evs {
		if e.Kind != "text" {
			continue
		}
		for _, r := range normalizeNewlines(e.Text) {
			if _, _, ok := usKey(r); !ok {
				return fmt.Errorf("can't type %q here: without a RemoteDesktop portal or xdotool, Orbithread types through "+
					"/dev/uinput, which only has the keys of a US keyboard layout", r)
			}
		}
	}
	uin.Lock()
	defer uin.Unlock()
	uin.used = time.Now()
	if !uin.janitor {
		uin.janitor = true
		go uinputJanitor()
	}
	bx, by, bw, bh := monitorBounds(mons)
	key := func(code uint16, down bool) error {
		d, err := uinputKeyboard()
		if err != nil {
			return err
		}
		v := int32(0)
		if down {
			v = 1
		}
		return d.emit([3]int32{evKey, int32(code), v})
	}
	press := func(k Key, scan uint16, down bool) error {
		if c, ok := evdevKeyScan(k, scan); ok {
			return key(c, down)
		}
		return nil // no Linux key: skipped, like the Mac build
	}
	button := func(name string, down bool) error {
		d, err := uinputPointer()
		if err != nil {
			return err
		}
		b, ok := uinputButtons[name]
		if !ok {
			b = evBtnLeft
		}
		v := int32(0)
		if down {
			v = 1
		}
		return d.emit([3]int32{evKey, b, v})
	}
	for _, e := range evs {
		var err error
		switch e.Kind {
		case "move":
			var d *uinputDev
			if d, err = uinputPointer(); err == nil {
				px, py := movePixel(m, e.X, e.Y)
				err = d.emit([3]int32{evAbs, absX, absAxis(px, bx, bw)}, [3]int32{evAbs, absY, absAxis(py, by, bh)})
			}
		case "rel":
			var d *uinputDev
			if d, err = uinputMouse(); err == nil && (e.DX != 0 || e.DY != 0) {
				err = d.emit([3]int32{evRel, relX, int32(e.DX)}, [3]int32{evRel, relY, int32(e.DY)})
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
			// Windows signs match evdev's: REL_WHEEL > 0 = up, REL_HWHEEL > 0 = right.
			var d *uinputDev
			if d, err = uinputPointer(); err == nil {
				var evs [][3]int32
				if e.DY != 0 {
					evs = append(evs, [3]int32{evRel, relWheel, int32(e.DY)})
				}
				if e.DX != 0 {
					evs = append(evs, [3]int32{evRel, relHWheel, int32(e.DX)})
				}
				if len(evs) > 0 {
					err = d.emit(evs...)
				}
			}
		case "text":
			for _, r := range normalizeNewlines(e.Text) {
				code, shift, _ := usKey(r)
				if shift {
					err = key(evKeyLeftShift, true)
				}
				if err == nil {
					err = key(code, true)
				}
				if err == nil {
					err = key(code, false)
				}
				if shift && err == nil {
					err = key(evKeyLeftShift, false)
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
