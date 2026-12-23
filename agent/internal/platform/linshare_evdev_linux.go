// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// The keyboards, mice and touchpads under /dev/input (evdev), for shared mouse and keyboard (PROTOCOL 51.7):
//
//   - lxCapture holds them while the mouse is on another device: each one is taken with EVIOCGRAB (from then on its
//     events reach Orbit only, not the desktop) as soon as nothing on it is held, so the desktop never misses a
//     key or button going up. Its events go through the HookFilter like a Windows hook's, without blocking.
//     Letting go is EVIOCGRAB 0 and close, from whatever goroutine stops the capture; the kernel also lets go by
//     itself when the file closes or Orbit ends.
//   - lxRaw reads the mice's movement (without taking them) while the edge watcher is armed near an edge.
//   - lxJumper reads the keyboards (without taking them) for Ctrl+Alt+arrow in keys mode.
//
// Only the event's type, code and value are looked at, in memory; no key, text or position is logged or kept.
// The files are opened non-blocking so the Go poller waits on them and Close ends a pending Read.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"orbit/internal/sharemouse"
)

// lxInputDir is where the event devices are (tests never touch it: nothing here runs in tests).
const lxInputDir = "/dev/input"

type lxDev struct {
	path                 string
	f                    *os.File
	caps                 lxCaps
	keyboard, mouse, pad bool
	resX, resY           float64
	hiV, hiH             bool
}

// ioctl on f's descriptor without making it blocking (os.File.Fd would).
func lxIoctl(f *os.File, req, arg uintptr) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var errno syscall.Errno
	if err := rc.Control(func(fd uintptr) {
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, fd, req, arg)
	}); err != nil {
		return err
	}
	if errno != 0 {
		return errno
	}
	return nil
}

func lxIoctlBuf(f *os.File, req uintptr, buf []byte) error {
	return lxIoctl(f, req, uintptr(unsafe.Pointer(&buf[0])))
}

// lxOpen opens one event device and reads what it is.
func lxOpen(path string) (*lxDev, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	d := &lxDev{path: path, f: os.NewFile(uintptr(fd), path)}
	bits := func(req uintptr, n int) []byte {
		b := make([]byte, n)
		if lxIoctlBuf(d.f, req, b) != nil {
			return nil
		}
		return b
	}
	name := make([]byte, 256)
	if lxIoctlBuf(d.f, lxEVIOCGNAME(uintptr(len(name))), name) == nil {
		if i := slices.Index(name, 0); i >= 0 {
			name = name[:i]
		}
		d.caps.Name = string(name)
	}
	d.caps.Ev = bits(lxEVIOCGBIT(0, 4), 4)
	d.caps.Key = bits(lxEVIOCGBIT(lxEvKey, lxKeyMax/8+1), lxKeyMax/8+1)
	d.caps.Rel = bits(lxEVIOCGBIT(lxEvRel, 2), 2)
	d.caps.Abs = bits(lxEVIOCGBIT(lxEvAbs, 8), 8)
	d.caps.P = bits(lxEVIOCGPROP(4), 4)
	d.keyboard, d.mouse, d.pad = lxKind(d.caps)
	d.hiV, d.hiH = lxHas(d.caps.Rel, lxRelWheelHiRes), lxHas(d.caps.Rel, lxRelHWheelHi)
	if d.pad {
		d.resX, d.resY = d.absRes(lxAbsX), d.absRes(lxAbsY)
	}
	return d, nil
}

// absRes is a touchpad axis's units per millimetre (struct input_absinfo: value, minimum, maximum, fuzz, flat,
// resolution, each an __s32).
func (d *lxDev) absRes(axis uintptr) float64 {
	var info [6]int32
	if lxIoctl(d.f, lxEVIOCGABS(axis), uintptr(unsafe.Pointer(&info[0]))) != nil {
		return 10
	}
	return lxPadRes(info[5], info[1], info[2])
}

func (d *lxDev) pointer() *lxPointer {
	p := newLxPointer(d.resX, d.resY)
	p.hiV, p.hiH = d.hiV, d.hiH
	return p
}

// keys reads which keys and buttons are held now (EVIOCGKEY).
func (d *lxDev) keys() ([]byte, error) {
	b := make([]byte, lxKeyMax/8+1)
	return b, lxIoctlBuf(d.f, lxEVIOCGKEY(uintptr(len(b))), b)
}

func (d *lxDev) grab(on bool) error {
	v := uintptr(0)
	if on {
		v = 1
	}
	return lxIoctl(d.f, lxEVIOCGRAB, v)
}

// lxPaths lists the event devices.
func lxPaths() []string {
	ents, err := os.ReadDir(lxInputDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "event") {
			out = append(out, filepath.Join(lxInputDir, e.Name()))
		}
	}
	return out
}

// lxInputAccess reports whether any event device may be read by this user (access(2) only: nothing is opened).
func lxInputAccess() bool {
	for _, p := range lxPaths() {
		if unix.Access(p, unix.R_OK) == nil {
			return true
		}
	}
	return false
}

// lxOpenAll opens the devices that want (keyboard, mouse, pad) accepts, skipping paths already held.
func lxOpenAll(want func(d *lxDev) bool, skip map[string]bool) (out []*lxDev, denied bool) {
	for _, p := range lxPaths() {
		if skip[p] {
			continue
		}
		d, err := lxOpen(p)
		if err != nil {
			if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
				denied = true
			}
			continue
		}
		if !want(d) {
			d.f.Close()
			continue
		}
		out = append(out, d)
	}
	return out, denied
}

// ---- capture while away ---------------------------------------------------------------------------------------

var lxCapState struct {
	mu   sync.Mutex  // one capture at a time
	lost atomic.Bool // the capture lost every pointing device it held (the watchdog brings the mouse back)
}

type lxCapDev struct {
	d       *lxDev
	grabbed atomic.Bool
	kb      lxKeyboard
	ptr     *lxPointer
}

type lxCapture struct {
	f       *sharemouse.HookFilter
	stopped atomic.Bool
	wg      sync.WaitGroup
	mu      sync.Mutex
	devs    map[string]*lxCapDev
}

var errNoPointerDevice = errors.New("no mouse or touchpad Orbithread may read (the udev rule for input devices isn't installed)")

// lxStartCapture takes the keyboards, mice and touchpads for f (each as soon as nothing on it is held). stop lets
// them all go at once without waiting for the readers.
func lxStartCapture(f *sharemouse.HookFilter) (stop func(), err error) {
	if !lxCapState.mu.TryLock() {
		return nil, errors.New("already capturing")
	}
	lxCapState.lost.Store(false)
	c := &lxCapture{f: f, devs: map[string]*lxCapDev{}}
	devs, denied := lxOpenAll(func(d *lxDev) bool { return d.keyboard || d.mouse || d.pad }, nil)
	if !slices.ContainsFunc(devs, func(d *lxDev) bool { return d.mouse || d.pad }) {
		for _, d := range devs {
			d.f.Close()
		}
		lxCapState.mu.Unlock()
		if denied || len(devs) == 0 {
			return nil, errNoPointerDevice
		}
		return nil, errors.New("no mouse or touchpad found")
	}
	for _, d := range devs {
		c.add(d)
	}
	c.wg.Add(1)
	go c.hotplug()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			f.SetPass(true)
			c.stopped.Store(true)
			c.mu.Lock()
			for _, cd := range c.devs {
				if cd.grabbed.Swap(false) {
					cd.d.grab(false)
				}
				cd.d.f.Close() // ends its Read; closing also lets go of a grab
			}
			c.mu.Unlock()
			go func() { // the next capture waits until these readers are out
				done := make(chan struct{})
				go func() { c.wg.Wait(); close(done) }()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
				}
				lxCapState.mu.Unlock()
			}()
		})
	}
	return stop, nil
}

func (c *lxCapture) add(d *lxDev) {
	cd := &lxCapDev{d: d, ptr: d.pointer()}
	c.mu.Lock()
	if c.stopped.Load() {
		c.mu.Unlock()
		d.f.Close()
		return
	}
	c.devs[d.path] = cd
	c.wg.Add(1)
	c.mu.Unlock()
	go c.read(cd)
}

// tryGrab takes cd when nothing on it is held; a key that went down in the instant before the grab makes it let
// go again at once (its release must reach the desktop).
func (c *lxCapture) tryGrab(cd *lxCapDev) {
	if c.stopped.Load() || !cd.kb.idle() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped.Load() {
		return
	}
	if cd.d.grab(true) != nil {
		return
	}
	if b, err := cd.d.keys(); err != nil || lxAny(b) {
		cd.d.grab(false)
		if err == nil {
			cd.kb.load(b)
		}
		return
	}
	cd.ptr = cd.d.pointer()
	cd.grabbed.Store(true)
}

func (c *lxCapture) read(cd *lxCapDev) {
	defer c.wg.Done()
	if b, err := cd.d.keys(); err == nil {
		cd.kb.load(b)
	}
	c.tryGrab(cd)
	buf := make([]byte, lxEventSize*64)
	var evs []lxEvent
	var out []sharemouse.Event
	for {
		n, err := cd.d.f.Read(buf)
		if err != nil {
			if !c.stopped.Load() {
				c.gone(cd)
			}
			return
		}
		now := time.Now()
		evs = lxParse(buf[:n], lxEventSize, evs[:0])
		for _, e := range evs {
			if e.Type == lxEvSyn && e.Code == lxSynDropped { // the kernel dropped events: read the state again
				if b, err := cd.d.keys(); err == nil {
					cd.kb.load(b)
				}
			}
			if !cd.grabbed.Load() {
				if e.Type == lxEvKey {
					cd.kb.set(e.Code, e.Value != 0)
				}
				if e.Type == lxEvSyn && e.Code == lxSynReport {
					c.tryGrab(cd)
				}
				continue
			}
			if e.Type == lxEvKey {
				cd.kb.set(e.Code, e.Value != 0)
			}
			if cd.d.keyboard && e.Type == lxEvKey && (e.Code < 0x100 || e.Code >= 0x160) {
				if k, ok := lxKey(e.Code); ok {
					c.f.Key(k, e.Value == 0, false, now) // 2 = autorepeat: another down, as Windows' hook sees it
				}
				continue
			}
			if cd.d.mouse || cd.d.pad {
				out = cd.ptr.feed(e, now, out[:0])
				for _, ev := range out {
					c.f.Mouse(ev, false, now)
				}
			}
		}
	}
}

// gone: a device went away (unplugged). When no pointing device is left, the watchdog brings the mouse back.
func (c *lxCapture) gone(cd *lxCapDev) {
	c.mu.Lock()
	delete(c.devs, cd.d.path)
	cd.d.f.Close()
	left := false
	for _, o := range c.devs {
		if o.d.mouse || o.d.pad {
			left = true
		}
	}
	c.mu.Unlock()
	if !left {
		lxCapState.lost.Store(true)
	}
}

// hotplug takes a keyboard or mouse plugged in while the mouse is away (once a second).
func (c *lxCapture) hotplug() {
	defer c.wg.Done()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for range t.C {
		if c.stopped.Load() {
			return
		}
		c.mu.Lock()
		held := map[string]bool{}
		for p := range c.devs {
			held[p] = true
		}
		c.mu.Unlock()
		devs, _ := lxOpenAll(func(d *lxDev) bool { return d.keyboard || d.mouse || d.pad }, held)
		for _, d := range devs {
			c.add(d)
			if d.mouse || d.pad {
				lxCapState.lost.Store(false)
			}
		}
	}
}

// ---- raw movement while home, near an edge ---------------------------------------------------------------------

// lxRaw reads the mice and touchpads (not taken: the desktop moves the pointer as usual) while armed. Opening them
// happens on its own goroutine, so arming never delays the edge watcher.
type lxRaw struct {
	mu     sync.Mutex
	armed  atomic.Bool
	gen    int
	files  []*os.File
	dx, dy atomic.Int64
	works  atomic.Bool
	closed bool
}

func newLxRaw() *lxRaw { return &lxRaw{} }

func (r *lxRaw) Arm(on bool) {
	if r.armed.Swap(on) == on {
		return
	}
	r.dx.Store(0)
	r.dy.Store(0)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gen++
	for _, f := range r.files {
		f.Close()
	}
	r.files = nil
	if !on || r.closed {
		return
	}
	gen := r.gen
	go func() {
		devs, _ := lxOpenAll(func(d *lxDev) bool { return d.mouse || d.pad }, nil)
		r.mu.Lock()
		defer r.mu.Unlock()
		if gen != r.gen {
			for _, d := range devs {
				d.f.Close()
			}
			return
		}
		for _, d := range devs {
			r.files = append(r.files, d.f)
			go r.read(d)
		}
	}()
}

func (r *lxRaw) read(d *lxDev) {
	p := d.pointer()
	buf := make([]byte, lxEventSize*64)
	var evs []lxEvent
	var out []sharemouse.Event
	for {
		n, err := d.f.Read(buf)
		if err != nil {
			return
		}
		now := time.Now()
		for _, e := range lxParse(buf[:n], lxEventSize, evs[:0]) {
			out = p.feed(e, now, out[:0])
			for _, ev := range out {
				if ev.Kind == sharemouse.EvMove && r.armed.Load() {
					r.dx.Add(int64(ev.DX))
					r.dy.Add(int64(ev.DY))
					r.works.Store(true)
				}
			}
		}
	}
}

func (r *lxRaw) Take() (int, int, bool) {
	if !r.armed.Load() {
		return 0, 0, false
	}
	return int(r.dx.Swap(0)), int(r.dy.Swap(0)), r.works.Load()
}

func (r *lxRaw) Close() {
	r.Arm(false)
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
}

// ---- the jump keys (keys mode) -----------------------------------------------------------------------------------

// lxJumper reads the keyboards (not taken) and calls onSide for Ctrl+Alt+arrow. It looks for keyboards again every
// two seconds (plugged in later, or the udev rule installed after it started). While the mouse is away the
// capture holds the keyboards, so nothing reaches it then.
type lxJumper struct {
	onSide  func(string)
	mu      sync.Mutex
	files   map[string]*os.File
	stopped atomic.Bool
	quit    chan struct{}
}

func lxStartJumper(onSide func(string)) func() {
	j := &lxJumper{onSide: onSide, files: map[string]*os.File{}, quit: make(chan struct{})}
	go j.loop()
	var once sync.Once
	return func() {
		once.Do(func() {
			j.stopped.Store(true)
			close(j.quit)
			j.mu.Lock()
			for _, f := range j.files {
				f.Close()
			}
			j.files = map[string]*os.File{}
			j.mu.Unlock()
		})
	}
}

func (j *lxJumper) loop() {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		j.mu.Lock()
		held := map[string]bool{}
		for p := range j.files {
			held[p] = true
		}
		j.mu.Unlock()
		devs, _ := lxOpenAll(func(d *lxDev) bool { return d.keyboard }, held)
		j.mu.Lock()
		for _, d := range devs {
			if j.stopped.Load() {
				d.f.Close()
				continue
			}
			j.files[d.path] = d.f
			go j.read(d)
		}
		j.mu.Unlock()
		select {
		case <-j.quit:
			return
		case <-t.C:
		}
	}
}

func (j *lxJumper) read(d *lxDev) {
	defer func() {
		j.mu.Lock()
		if j.files[d.path] == d.f {
			delete(j.files, d.path)
		}
		j.mu.Unlock()
		d.f.Close()
	}()
	var kb lxKeyboard
	if b, err := d.keys(); err == nil {
		kb.load(b)
	}
	buf := make([]byte, lxEventSize*64)
	var evs []lxEvent
	for {
		n, err := d.f.Read(buf)
		if err != nil {
			return
		}
		for _, e := range lxParse(buf[:n], lxEventSize, evs[:0]) {
			if e.Type == lxEvSyn && e.Code == lxSynDropped {
				if b, err := d.keys(); err == nil {
					kb.load(b)
				}
				continue
			}
			if e.Type == lxEvKey && e.Value == 1 && (e.Code == lxKeyLeft || e.Code == lxKeyRight || e.Code == lxKeyUp || e.Code == lxKeyDown) {
				// What is held comes from the kernel at this moment: while the mouse was away the capture held this
				// keyboard and this reader saw nothing (Ctrl+Alt may have gone down then, or up).
				if b, err := d.keys(); err == nil {
					kb.load(b)
					kb.set(e.Code, false)
				}
			}
			if side := kb.jump(e); side != "" && !j.stopped.Load() {
				go j.onSide(side)
			}
		}
	}
}

// lxCapsLockLED reads Caps Lock's light from the first keyboard that answers.
func lxCapsLockLED() bool {
	devs, _ := lxOpenAll(func(d *lxDev) bool { return d.keyboard }, nil)
	on := false
	for _, d := range devs {
		if !on {
			b := make([]byte, 8)
			if lxIoctlBuf(d.f, lxEVIOCGLED(uintptr(len(b))), b) == nil && lxHas(b, lxLedCaps) {
				on = true
			}
		}
		d.f.Close()
	}
	return on
}
