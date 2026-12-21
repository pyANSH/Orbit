// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Dictation's shortcuts and typing on Linux (dictkeys.go), the same on Wayland and X11:
//
//   - the keys are read from the kernel's keyboards (evdev, /dev/input/event*): each keyboard's key state
//     (EVIOCGKEY) after each of its key events, so Orbit sees a key go down and up whichever window has the focus and
//     whatever the compositor, without grabbing anything. Opening the keyboards takes read access to them: Orbit's
//     optional udev rule (61-orbit-dictation-keys.rules, for the user at the seat) or the "input" group. Orbit's own
//     virtual keyboards (uinput) are not watched.
//   - the presets are modifier keys alone, which reach the app in front as they do everywhere: a Linux desktop has no
//     RegisterHotKey that would take Ctrl+Space away from the app (and from the input method switch that often holds
//     it), so that preset is Windows only. With Super in it, Orbit sends one unused key (KEY_UNKNOWN) through uinput
//     while it is down, when it may, as Windows does with 0xE8, so letting go of Super doesn't open the overview.
//   - TypeText types with xdotool on X11 (any character, the keyboard layout looked up), else with wtype on a Wayland
//     compositor that has the virtual-keyboard protocol (Sway, Hyprland, other wlroots ones), else through Orbit's
//     uinput keyboard (sharemouse's, uinput_linux.go), which has a US layout's keys only.
//
// No key is swallowed, queued, logged or stored; Orbit sees key states, never what is typed.
var DictKeys = []DictKey{
	{ID: "ctrl+win", Name: "Ctrl+Super", mods: [][]uint16{{vkControl}, {vkLWin, vkRWin}},
		own: []uint16{vkControl, vkLControl, vkRControl, vkLWin, vkRWin}},
	{ID: "ctrl+shift+win", Name: "Ctrl+Shift+Super", mods: [][]uint16{{vkControl}, {vkShift}, {vkLWin, vkRWin}},
		own: []uint16{vkControl, vkLControl, vkRControl, vkShift, vkLShift, vkRShift, vkLWin, vkRWin}},
}

// The Windows virtual keys the presets are written in (dictkeys.go's DictKey), and the evdev keys behind each.
const (
	vkShift, vkControl, vkMenu = 0x10, 0x11, 0x12
	vkLWin, vkRWin             = 0x5B, 0x5C
	vkLShift, vkRShift         = 0xA0, 0xA1
	vkLControl, vkRControl     = 0xA2, 0xA3
	vkLMenu, vkRMenu           = 0xA4, 0xA5

	evKeyUnknown = 240 // KEY_UNKNOWN: no layout gives it a symbol; sent while Super is down
	evKeyMax     = 0x2ff
	evKeyBytes   = evKeyMax/8 + 1
	evdevRescan  = 5 * time.Second
)

var vkEvdevKeys = map[uint16][]uint16{
	vkControl: {evKeyLeftCtrl, evKeyRightCtrl}, vkLControl: {evKeyLeftCtrl}, vkRControl: {evKeyRightCtrl},
	vkShift: {evKeyLeftShift, evKeyRightShift}, vkLShift: {evKeyLeftShift}, vkRShift: {evKeyRightShift},
	vkMenu: {evKeyLeftAlt, evKeyRightAlt}, vkLMenu: {evKeyLeftAlt}, vkRMenu: {evKeyRightAlt},
	vkLWin: {evKeyLeftMeta}, vkRWin: {evKeyRightMeta}, 0x20: {evKeySpace},
}

// ioctls of linux/input.h: EVIOCGNAME(256), EVIOCGBIT(EV_KEY, evKeyBytes), EVIOCGKEY(evKeyBytes).
const (
	eviocgName   = 0x80000000 | 256<<16 | 'E'<<8 | 0x06
	eviocgBitKey = 0x80000000 | evKeyBytes<<16 | 'E'<<8 | (0x20 + evKey)
	eviocgKey    = 0x80000000 | evKeyBytes<<16 | 'E'<<8 | 0x18
)

var errNoEvdev = errors.New("dictation shortcuts need read access to the keyboards (/dev/input/event*): install " +
	"Orbithread's udev rule (sudo cp /usr/share/orbit/61-orbit-dictation-keys.rules /etc/udev/rules.d/ && sudo udevadm " +
	"control --reload && sudo udevadm trigger --subsystem-match=input) or add yourself to the input group, then log out and in")

type keyState [evKeyBytes]byte

func (s *keyState) down(code uint16) bool { return code <= evKeyMax && s[code/8]&(1<<(code%8)) != 0 }

func ioctlBuf(fd int, req uint, buf []byte) error {
	_, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(req), uintptr(unsafe.Pointer(&buf[0])))
	if e != 0 {
		return e
	}
	return nil
}

// evdevKeyboard opens path when it is a keyboard (it has letters, Space and Ctrl) that isn't one of Orbit's own.
func evdevKeyboard(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	var bits keyState
	name := make([]byte, 256)
	if ioctlBuf(fd, eviocgBitKey, bits[:]) != nil || !bits.down(30) || !bits.down(evKeySpace) ||
		!bits.down(evKeyLeftCtrl) {
		unix.Close(fd)
		return nil, nil // a mouse, a power button, a lid switch
	}
	ioctlBuf(fd, eviocgName, name)
	if strings.HasPrefix(string(name), "Orbit ") { // uinput_linux.go's devices
		unix.Close(fd)
		return nil, nil
	}
	return os.NewFile(uintptr(fd), path), nil
}

// evdevKeyboards opens the keyboards not in skip; denied is set when one couldn't be opened for want of access.
func evdevKeyboards(skip func(string) bool) (map[string]*os.File, bool) {
	paths, _ := filepath.Glob("/dev/input/event*")
	out := map[string]*os.File{}
	denied := false
	for _, p := range paths {
		if skip != nil && skip(p) {
			continue
		}
		f, err := evdevKeyboard(p)
		switch {
		case errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM):
			denied = true
		case f != nil:
			out[p] = f
		}
	}
	return out, denied
}

// readState is the keyboard's key state now.
func readState(f *os.File) (keyState, error) {
	var s keyState
	rc, err := f.SyscallConn()
	if err != nil {
		return s, err
	}
	var ierr error
	if err := rc.Control(func(fd uintptr) { ierr = ioctlBuf(int(fd), eviocgKey, s[:]) }); err != nil {
		return s, err
	}
	return s, ierr
}

// evdevWatch holds the open keyboards and their key states.
type evdevWatch struct {
	mu     sync.Mutex
	devs   map[string]*os.File
	states map[string]keyState
	poke   chan struct{}
	quit   chan struct{}
	wg     sync.WaitGroup
}

// add starts reading keyboard f (path p): its state after each batch of events (SYN_REPORT), then a poke.
func (w *evdevWatch) add(p string, f *os.File) {
	st, _ := readState(f)
	w.mu.Lock()
	w.devs[p], w.states[p] = f, st
	w.mu.Unlock()
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		buf := make([]byte, 64*inputEventSize)
		for {
			if _, err := f.Read(buf); err != nil { // unplugged, or closed by stop
				w.mu.Lock()
				delete(w.devs, p)
				delete(w.states, p)
				w.mu.Unlock()
				f.Close()
				w.wake()
				return
			}
			st, err := readState(f)
			if err != nil {
				continue
			}
			w.mu.Lock()
			w.states[p] = st
			w.mu.Unlock()
			w.wake()
		}
	}()
}

func (w *evdevWatch) wake() {
	select {
	case w.poke <- struct{}{}:
	default:
	}
}

// snapshot is every keyboard's state ORed together.
func (w *evdevWatch) snapshot() keyState {
	w.mu.Lock()
	defer w.mu.Unlock()
	var all keyState
	for _, s := range w.states {
		for i := range all {
			all[i] |= s[i]
		}
	}
	return all
}

// rescan opens keyboards plugged in since.
func (w *evdevWatch) rescan() {
	devs, _ := evdevKeyboards(func(p string) bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		_, ok := w.devs[p]
		return ok
	})
	for p, f := range devs {
		w.add(p, f)
	}
}

// vkPressed is a virtual key's state in st.
func vkPressed(st keyState, vk uint16) bool {
	return slices.ContainsFunc(vkEvdevKeys[vk], st.down)
}

// evdevOthers reports whether a keyboard key other than own's is down (KEY_UNKNOWN, Orbit's own mask key, aside).
func evdevOthers(st keyState, own []uint16) bool {
	var mine []uint16
	for _, vk := range own {
		mine = append(mine, vkEvdevKeys[vk]...)
	}
	for c := uint16(1); c < 0x100; c++ {
		if c != evKeyUnknown && st.down(c) && !slices.Contains(mine, c) {
			return true
		}
	}
	return false
}

// ModifiersDown reports whether Shift, Ctrl, Alt or Super is physically down on a keyboard Orbit may read (false
// when it may read none).
func ModifiersDown() bool {
	devs, _ := evdevKeyboards(nil)
	down := false
	for _, f := range devs {
		if st, err := readState(f); err == nil {
			down = down || slices.ContainsFunc([]uint16{vkShift, vkControl, vkMenu, vkLWin, vkRWin},
				func(vk uint16) bool { return vkPressed(st, vk) })
		}
		f.Close()
	}
	return down
}

// WatchDictKeys watches the shortcuts keys names (role → a DictKeys id; "" or an unknown id: none) and tells on
// about each press, release and key joining, on one goroutine, in order. errs has the roles whose shortcut couldn't
// be set up (no access to the keyboards). stop ends it all; on isn't called after stop returns.
func WatchDictKeys(keys map[string]string, on func(role string, ev DictEvent)) (stop func(), errs map[string]error) {
	d := &dictWatcher{watches: map[string]*dictWatch{}, out: make(chan dictOut, 64), poke: make(chan struct{}, 1)}
	errs = map[string]error{}
	for role, id := range keys {
		if k, ok := DictKeyByID(id); ok {
			d.watches[role] = &dictWatch{k: k}
		} else if id != "" {
			errs[role] = ErrUnsupported // a Windows preset (Ctrl+Space)
		}
	}
	if len(d.watches) == 0 {
		return func() {}, errs
	}
	w := &evdevWatch{devs: map[string]*os.File{}, states: map[string]keyState{}, poke: d.poke,
		quit: make(chan struct{})}
	devs, denied := evdevKeyboards(nil)
	if len(devs) == 0 {
		err := errNoEvdev
		if !denied {
			err = errors.New("no keyboard found (/dev/input/event*)")
		}
		for role := range d.watches {
			errs[role] = err
		}
		return func() {}, errs
	}
	for p, f := range devs {
		w.add(p, f)
	}
	quit, done := make(chan struct{}), make(chan struct{})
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
		t := time.NewTicker(evdevRescan)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return
			case <-t.C:
				w.rescan()
				continue
			case <-d.poke:
			}
			st := w.snapshot()
			d.others = func(own []uint16) bool { return evdevOthers(st, own) }
			for _, role := range d.pollAll(func(vk uint16) bool { return vkPressed(st, vk) }) {
				if k := d.watches[role].k; slices.Contains(k.own, vkLWin) { // watches never change
					maskSuper()
				}
			}
		}
	}()
	return func() {
		close(quit)
		w.mu.Lock()
		for _, f := range w.devs {
			f.Close() // ends its reader
		}
		w.mu.Unlock()
		w.wg.Wait()
		<-done
	}, errs
}

// maskSuper sends KEY_UNKNOWN down and up through Orbit's uinput keyboard, when Orbit may: the desktop then takes
// Super as used with another key and doesn't open its overview when it's let go. No layout maps the key.
func maskSuper() {
	if !uinputWritable() {
		return
	}
	go func() {
		uin.Lock()
		defer uin.Unlock()
		uin.used = time.Now()
		if !uin.janitor {
			uin.janitor = true
			go uinputJanitor()
		}
		kbd, err := uinputKeyboard()
		if err == nil {
			if err = kbd.emit([3]int32{evKey, evKeyUnknown, 1}); err == nil {
				err = kbd.emit([3]int32{evKey, evKeyUnknown, 0})
			}
		}
		if err != nil {
			log.Printf("dictation: mask Super: %v", err)
		}
	}()
}

var errNoTyping = errors.New("typing needs xdotool on X11 (sudo apt install xdotool), wtype on a wlroots desktop, " +
	"or write access to /dev/uinput (sudo cp /usr/share/orbit/60-orbit-uinput.rules /etc/udev/rules.d/, then log out and in)")

// TypeText types text into the window that has the keyboard now, a line break as Enter: xdotool on X11, wtype on a
// Wayland compositor with the virtual-keyboard protocol, else Orbit's uinput keyboard (US layout keys only). The
// caller makes sure no modifier key is down.
func TypeText(text string) error {
	text = normalizeNewlines(text)
	if text == "" {
		return nil
	}
	timeout := inputTimeout + time.Duration(len(text))*15*time.Millisecond
	var tried []string
	if sessionKind() == SessionX11 && os.Getenv("DISPLAY") != "" && onPath("xdotool") {
		err := runTool(timeout, text, "xdotool", "type", "--clearmodifiers", "--delay", "4", "--file", "-")
		if err == nil {
			return nil
		}
		tried = append(tried, err.Error())
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" && onPath("wtype") {
		err := runTool(timeout, text, "wtype", "-")
		if err == nil {
			return nil
		}
		tried = append(tried, err.Error()) // GNOME and KDE have no virtual-keyboard protocol
	}
	if uinputWritable() {
		return uinputSend(Monitor{}, nil, []InputEvent{{Kind: "text", Text: text}})
	}
	if len(tried) > 0 {
		return fmt.Errorf("%w (%s)", errNoTyping, strings.Join(tried, "; "))
	}
	return errNoTyping
}
