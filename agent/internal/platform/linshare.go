// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// Shared mouse and keyboard on Linux (SHAREX-CONTRACT, PROTOCOL 51.7): the pure part, compiled and tested on every
// system. sharemouse_linux.go and linshare_*_linux.go do the system calls.
//
//   - lxKey: a Linux evdev key code → the Windows virtual key + set-1 scan code a Windows low-level hook would have
//     reported for the same physical key (what travels, sharemouse.Key).
//   - lxParse: the kernel's struct input_event records read from /dev/input/event*.
//   - lxPointer: one pointing device's events → sharemouse.Event (moves per SYN_REPORT frame, buttons, wheels; a
//     touchpad's one-finger motion, two-finger scroll, taps and clickpad clicks).
//   - lxKeyboard: one keyboard's key state, for "grab only when nothing is held" and the jump keys.
//   - lxNeeds / lxHow / lxSupported: what the dashboard is told.

import (
	"encoding/binary"
	"math"
	"strings"
	"time"

	"orbit/internal/sharemouse"
)

// evdev event types and codes (linux/input-event-codes.h). Prefixed lx: the linux build has its own short names.
const (
	lxEvSyn = 0x00
	lxEvKey = 0x01
	lxEvRel = 0x02
	lxEvAbs = 0x03
	lxEvMsc = 0x04
	lxEvLed = 0x11

	lxSynReport  = 0
	lxSynDropped = 3

	lxRelX          = 0x00
	lxRelY          = 0x01
	lxRelHWheel     = 0x06
	lxRelWheel      = 0x08
	lxRelWheelHiRes = 0x0b
	lxRelHWheelHi   = 0x0c

	lxAbsX = 0x00
	lxAbsY = 0x01

	lxBtnLeft      = 0x110
	lxBtnRight     = 0x111
	lxBtnMiddle    = 0x112
	lxBtnToolPen   = 0x140
	lxBtnToolFin   = 0x145
	lxBtnToolQuint = 0x148
	lxBtnTouch     = 0x14a
	lxBtnToolDbl   = 0x14d
	lxBtnToolTrip  = 0x14e
	lxBtnToolQuad  = 0x14f

	lxKeyMax  = 0x2ff
	lxPropDir = 0x01 // INPUT_PROP_DIRECT: a touchscreen or a tablet drawn on directly
	lxLedCaps = 0x01 // LED_CAPSL

	lxKeyLeftCtrl  = 29
	lxKeyLeftShift = 42
	lxKeyRightSh   = 54
	lxKeyLeftAlt   = 56
	lxKeyRightCtrl = 97
	lxKeyRightAlt  = 100
	lxKeyUp        = 103
	lxKeyLeft      = 105
	lxKeyRight     = 106
	lxKeyDown      = 108
	lxKeyLeftMeta  = 125
	lxKeyRightMeta = 126
)

// lxKeyTable maps evdev key codes to {VK, scan, extended}. Codes 1–88 are the PC/AT set-1 scan codes themselves;
// the rest are the E0-prefixed keys (extended) a Windows hook reports with LLKHF_EXTENDED. Letters and digits go by
// position (US names), as a USB keyboard does: the receiving system's layout makes the characters.
var lxKeyTable = map[uint16]sharemouse.Key{
	1: {VK: 0x1B, Scan: 0x01}, // Esc
	// digits 1…0
	2: {VK: '1', Scan: 2}, 3: {VK: '2', Scan: 3}, 4: {VK: '3', Scan: 4}, 5: {VK: '4', Scan: 5}, 6: {VK: '5', Scan: 6},
	7: {VK: '6', Scan: 7}, 8: {VK: '7', Scan: 8}, 9: {VK: '8', Scan: 9}, 10: {VK: '9', Scan: 10}, 11: {VK: '0', Scan: 11},
	12: {VK: 0xBD, Scan: 12}, // -_
	13: {VK: 0xBB, Scan: 13}, // =+
	14: {VK: 0x08, Scan: 14}, // Backspace
	15: {VK: 0x09, Scan: 15}, // Tab
	16: {VK: 'Q', Scan: 16}, 17: {VK: 'W', Scan: 17}, 18: {VK: 'E', Scan: 18}, 19: {VK: 'R', Scan: 19},
	20: {VK: 'T', Scan: 20}, 21: {VK: 'Y', Scan: 21}, 22: {VK: 'U', Scan: 22}, 23: {VK: 'I', Scan: 23},
	24: {VK: 'O', Scan: 24}, 25: {VK: 'P', Scan: 25},
	26: {VK: 0xDB, Scan: 26}, // [{
	27: {VK: 0xDD, Scan: 27}, // ]}
	28: {VK: 0x0D, Scan: 28}, // Enter
	29: {VK: 0xA2, Scan: 29}, // Left Ctrl
	30: {VK: 'A', Scan: 30}, 31: {VK: 'S', Scan: 31}, 32: {VK: 'D', Scan: 32}, 33: {VK: 'F', Scan: 33},
	34: {VK: 'G', Scan: 34}, 35: {VK: 'H', Scan: 35}, 36: {VK: 'J', Scan: 36}, 37: {VK: 'K', Scan: 37},
	38: {VK: 'L', Scan: 38},
	39: {VK: 0xBA, Scan: 39}, // ;:
	40: {VK: 0xDE, Scan: 40}, // '"
	41: {VK: 0xC0, Scan: 41}, // `~
	42: {VK: 0xA0, Scan: 42}, // Left Shift
	43: {VK: 0xDC, Scan: 43}, // \|
	44: {VK: 'Z', Scan: 44}, 45: {VK: 'X', Scan: 45}, 46: {VK: 'C', Scan: 46}, 47: {VK: 'V', Scan: 47},
	48: {VK: 'B', Scan: 48}, 49: {VK: 'N', Scan: 49}, 50: {VK: 'M', Scan: 50},
	51: {VK: 0xBC, Scan: 51}, // ,<
	52: {VK: 0xBE, Scan: 52}, // .>
	53: {VK: 0xBF, Scan: 53}, // /?
	54: {VK: 0xA1, Scan: 54}, // Right Shift
	55: {VK: 0x6A, Scan: 55}, // Numpad *
	56: {VK: 0xA4, Scan: 56}, // Left Alt
	57: {VK: 0x20, Scan: 57}, // Space
	58: {VK: 0x14, Scan: 58}, // Caps Lock
	// F1–F10
	59: {VK: 0x70, Scan: 59}, 60: {VK: 0x71, Scan: 60}, 61: {VK: 0x72, Scan: 61}, 62: {VK: 0x73, Scan: 62},
	63: {VK: 0x74, Scan: 63}, 64: {VK: 0x75, Scan: 64}, 65: {VK: 0x76, Scan: 65}, 66: {VK: 0x77, Scan: 66},
	67: {VK: 0x78, Scan: 67}, 68: {VK: 0x79, Scan: 68},
	69: {VK: 0x90, Scan: 0x45, Ext: true}, // Num Lock (Windows reports it extended; Pause has the bare 0x45)
	70: {VK: 0x91, Scan: 70},              // Scroll Lock
	// numpad (as with Num Lock on)
	71: {VK: 0x67, Scan: 71}, 72: {VK: 0x68, Scan: 72}, 73: {VK: 0x69, Scan: 73}, 74: {VK: 0x6D, Scan: 74},
	75: {VK: 0x64, Scan: 75}, 76: {VK: 0x65, Scan: 76}, 77: {VK: 0x66, Scan: 77}, 78: {VK: 0x6B, Scan: 78},
	79: {VK: 0x61, Scan: 79}, 80: {VK: 0x62, Scan: 80}, 81: {VK: 0x63, Scan: 81}, 82: {VK: 0x60, Scan: 82},
	83: {VK: 0x6E, Scan: 83},
	86: {VK: 0xE2, Scan: 86}, // the extra key of ISO keyboards
	87: {VK: 0x7A, Scan: 87}, // F11
	88: {VK: 0x7B, Scan: 88}, // F12
	// E0 keys
	96:  {VK: 0x0D, Scan: 0x1C, Ext: true}, // Numpad Enter
	97:  {VK: 0xA3, Scan: 0x1D, Ext: true}, // Right Ctrl
	98:  {VK: 0x6F, Scan: 0x35, Ext: true}, // Numpad /
	99:  {VK: 0x2C, Scan: 0x37, Ext: true}, // Print Screen (SysRq)
	100: {VK: 0xA5, Scan: 0x38, Ext: true}, // Right Alt (AltGr)
	102: {VK: 0x24, Scan: 0x47, Ext: true}, // Home
	103: {VK: 0x26, Scan: 0x48, Ext: true}, // Up
	104: {VK: 0x21, Scan: 0x49, Ext: true}, // Page Up
	105: {VK: 0x25, Scan: 0x4B, Ext: true}, // Left
	106: {VK: 0x27, Scan: 0x4D, Ext: true}, // Right
	107: {VK: 0x23, Scan: 0x4F, Ext: true}, // End
	108: {VK: 0x28, Scan: 0x50, Ext: true}, // Down
	109: {VK: 0x22, Scan: 0x51, Ext: true}, // Page Down
	110: {VK: 0x2D, Scan: 0x52, Ext: true}, // Insert
	111: {VK: 0x2E, Scan: 0x53, Ext: true}, // Delete
	113: {VK: 0xAD, Scan: 0x20, Ext: true}, // Mute
	114: {VK: 0xAE, Scan: 0x2E, Ext: true}, // Volume Down
	115: {VK: 0xAF, Scan: 0x30, Ext: true}, // Volume Up
	119: {VK: 0x13, Scan: 0x45},            // Pause
	121: {VK: 0x6C, Scan: 0x7E},            // Numpad , (VK_SEPARATOR)
	125: {VK: 0x5B, Scan: 0x5B, Ext: true}, // Left Super → Left Windows
	126: {VK: 0x5C, Scan: 0x5C, Ext: true}, // Right Super → Right Windows
	127: {VK: 0x5D, Scan: 0x5D, Ext: true}, // Menu (Compose)
	128: {VK: 0xA9, Scan: 0x68, Ext: true}, // Browser Stop
	142: {VK: 0x5F, Scan: 0x5F, Ext: true}, // Sleep
	155: {VK: 0xB4, Scan: 0x6C, Ext: true}, // Mail
	156: {VK: 0xAB, Scan: 0x66, Ext: true}, // Bookmarks → Browser Favorites
	158: {VK: 0xA6, Scan: 0x6A, Ext: true}, // Back
	159: {VK: 0xA7, Scan: 0x69, Ext: true}, // Forward
	163: {VK: 0xB0, Scan: 0x19, Ext: true}, // Next track
	164: {VK: 0xB3, Scan: 0x22, Ext: true}, // Play/Pause
	165: {VK: 0xB1, Scan: 0x10, Ext: true}, // Previous track
	166: {VK: 0xB2, Scan: 0x24, Ext: true}, // Stop
	172: {VK: 0xAC, Scan: 0x32, Ext: true}, // Home page → Browser Home
	173: {VK: 0xA8, Scan: 0x67, Ext: true}, // Refresh
	217: {VK: 0xAA, Scan: 0x65, Ext: true}, // Search
	// F13–F24
	183: {VK: 0x7C, Scan: 0x64}, 184: {VK: 0x7D, Scan: 0x65}, 185: {VK: 0x7E, Scan: 0x66}, 186: {VK: 0x7F, Scan: 0x67},
	187: {VK: 0x80, Scan: 0x68}, 188: {VK: 0x81, Scan: 0x69}, 189: {VK: 0x82, Scan: 0x6A}, 190: {VK: 0x83, Scan: 0x6B},
	191: {VK: 0x84, Scan: 0x6C}, 192: {VK: 0x85, Scan: 0x6D}, 193: {VK: 0x86, Scan: 0x6E}, 194: {VK: 0x87, Scan: 0x76},
}

// lxKey is the Windows key for evdev key code c; false = a key that isn't sent (it is still held back while away).
func lxKey(c uint16) (sharemouse.Key, bool) {
	k, ok := lxKeyTable[c]
	return k, ok
}

// lxEvent is one struct input_event without its time.
type lxEvent struct {
	Type  uint16
	Code  uint16
	Value int32
}

// lxEventSize is sizeof(struct input_event) for a process of this word size: a struct timeval (two longs) then
// __u16 type, __u16 code, __s32 value. 24 on amd64 and arm64.
const lxEventSize = 2*(32<<(^uint(0)>>63))/8 + 8

// lxParse decodes whole records of size bytes from buf (native byte order; a partial tail is ignored).
func lxParse(buf []byte, size int, out []lxEvent) []lxEvent {
	for len(buf) >= size {
		r := buf[size-8 : size]
		out = append(out, lxEvent{binary.NativeEndian.Uint16(r[0:]), binary.NativeEndian.Uint16(r[2:]), int32(binary.NativeEndian.Uint32(r[4:]))})
		buf = buf[size:]
	}
	return out
}

// lxHas reports whether bit n is set in an EVIOCGBIT / EVIOCGKEY answer (an array of longs; byte n/8 on the
// little-endian systems Orbit is built for).
func lxHas(bits []byte, n int) bool { return n >= 0 && n/8 < len(bits) && bits[n/8]&(1<<(n%8)) != 0 }

// lxAny reports whether any bit is set.
func lxAny(bits []byte) bool {
	for _, b := range bits {
		if b != 0 {
			return true
		}
	}
	return false
}

// lxCaps is what a device says it can send (EVIOCGBIT for the types, keys, relative and absolute axes; EVIOCGPROP).
type lxCaps struct {
	Name                 string
	Ev, Key, Rel, Abs, P []byte
}

// lxKind sorts a device: a keyboard (it has letter keys), a mouse (relative X/Y and a left button: mice,
// trackballs, trackpoints) or a touchpad (absolute X/Y with finger tools, not a touchscreen or a tablet). Orbit's
// own virtual devices (uinput_linux.go, "Orbit remote …") are none of them: they carry another PC's input here.
func lxKind(c lxCaps) (keyboard, mouse, pad bool) {
	if strings.HasPrefix(c.Name, "Orbit ") {
		return false, false, false
	}
	if lxHas(c.Ev, lxEvKey) {
		keyboard = lxHas(c.Key, 30) && lxHas(c.Key, 44) && lxHas(c.Key, 57) && lxHas(c.Key, 28) // A, Z, Space, Enter
	}
	if lxHas(c.Ev, lxEvRel) && lxHas(c.Ev, lxEvKey) {
		mouse = lxHas(c.Rel, lxRelX) && lxHas(c.Rel, lxRelY) && lxHas(c.Key, lxBtnLeft)
	}
	if lxHas(c.Ev, lxEvAbs) && lxHas(c.Ev, lxEvKey) {
		pad = lxHas(c.Abs, lxAbsX) && lxHas(c.Abs, lxAbsY) && lxHas(c.Key, lxBtnToolFin) && lxHas(c.Key, lxBtnTouch) &&
			!lxHas(c.Key, lxBtnToolPen) && !lxHas(c.P, lxPropDir)
	}
	return keyboard, mouse, pad
}

// Touchpad feel: pixels per millimetre of finger travel, millimetres of two-finger travel per wheel notch, and what
// counts as a tap. Natural scrolling (the content follows the fingers), as GNOME and KDE default to on touchpads.
const (
	lxPadPxPerMM  = 12.0
	lxPadMMNotch  = 5.0
	lxTapTime     = 180 * time.Millisecond
	lxTapMoveMM   = 2.0
	lxPadFallback = 100.0 // millimetres across, for a touchpad that doesn't say its resolution
)

// lxPointer turns one pointing device's events into captured events. Not safe for concurrent use: one per device,
// fed from its reader goroutine.
type lxPointer struct {
	resX, resY float64 // touchpad units per millimetre (0: not a touchpad)

	// a frame being collected (until SYN_REPORT)
	dx, dy  int
	wv, wh  float64 // notches
	buttons []sharemouse.Event
	hiV     bool // the device sends hi-res wheel events: its low-res ones are duplicates
	hiH     bool
	drop    bool // SYN_DROPPED: skip until the next SYN_REPORT

	// touchpad
	fingers    int
	touching   bool
	x, y       int
	prevX      int
	prevY      int
	prev       bool // prevX/prevY are valid
	fracX      float64
	fracY      float64
	touchAt    time.Time
	touchMax   int
	moved      float64 // mm since the touch began
	clicked    bool    // a physical click happened during this touch
	padButton  uint8   // the button a clickpad press was turned into
	lastFinger int
}

// newLxPointer makes the decoder; resX/resY are a touchpad's units per millimetre (0 for a mouse).
func newLxPointer(resX, resY float64) *lxPointer { return &lxPointer{resX: resX, resY: resY} }

// lxPadRes is a touchpad axis's units per millimetre: its resolution, else its range over lxPadFallback mm.
func lxPadRes(resolution, minV, maxV int32) float64 {
	if resolution > 0 {
		return float64(resolution)
	}
	if maxV > minV {
		return float64(maxV-minV) / lxPadFallback
	}
	return 10
}

func (p *lxPointer) fingerCount() int {
	return p.fingers
}

// feed takes one event; at SYN_REPORT it returns the frame's events in order: the move, then buttons, then the
// wheel.
func (p *lxPointer) feed(e lxEvent, now time.Time, out []sharemouse.Event) []sharemouse.Event {
	switch e.Type {
	case lxEvSyn:
		switch e.Code {
		case lxSynDropped:
			p.drop = true
			p.dx, p.dy, p.wv, p.wh, p.buttons, p.prev = 0, 0, 0, 0, p.buttons[:0], false
		case lxSynReport:
			if p.drop {
				p.drop = false
				p.dx, p.dy, p.wv, p.wh, p.buttons, p.prev = 0, 0, 0, 0, p.buttons[:0], false
				return out
			}
			return p.frame(now, out)
		}
	case lxEvRel:
		switch e.Code {
		case lxRelX:
			p.dx += int(e.Value)
		case lxRelY:
			p.dy += int(e.Value)
		case lxRelWheelHiRes:
			p.hiV = true
			p.wv += float64(e.Value) / 120
		case lxRelHWheelHi:
			p.hiH = true
			p.wh += float64(e.Value) / 120
		case lxRelWheel:
			if !p.hiV {
				p.wv += float64(e.Value)
			}
		case lxRelHWheel:
			if !p.hiH {
				p.wh += float64(e.Value)
			}
		}
	case lxEvAbs:
		switch e.Code {
		case lxAbsX:
			p.x = int(e.Value)
		case lxAbsY:
			p.y = int(e.Value)
		}
	case lxEvKey:
		if e.Value == 2 {
			return out // autorepeat of a button
		}
		down := e.Value == 1
		switch e.Code {
		case lxBtnLeft, lxBtnRight, lxBtnMiddle:
			b := map[uint16]uint8{lxBtnLeft: 1, lxBtnRight: 2, lxBtnMiddle: 4}[e.Code]
			if p.resX > 0 && e.Code == lxBtnLeft { // a clickpad: two fingers make it the right button, three the middle
				if down {
					p.clicked = true
					switch {
					case p.fingers == 2:
						b = 2
					case p.fingers >= 3:
						b = 4
					}
					p.padButton = b
				} else if p.padButton != 0 {
					b = p.padButton
					p.padButton = 0
				}
			}
			p.buttons = append(p.buttons, sharemouse.Event{Kind: sharemouse.EvButton, B: b, Up: !down})
		case lxBtnTouch:
			if down && !p.touching {
				p.touching, p.touchAt, p.touchMax, p.moved, p.clicked, p.prev = true, now, max(p.fingers, 1), 0, false, false
			} else if !down && p.touching {
				p.touching, p.prev = false, false
				if !p.clicked && p.moved < lxTapMoveMM && now.Sub(p.touchAt) < lxTapTime {
					b := uint8(1)
					switch {
					case p.touchMax == 2:
						b = 2
					case p.touchMax >= 3:
						b = 4
					}
					p.buttons = append(p.buttons, sharemouse.Event{Kind: sharemouse.EvButton, B: b},
						sharemouse.Event{Kind: sharemouse.EvButton, B: b, Up: true})
				}
			}
		case lxBtnToolFin, lxBtnToolDbl, lxBtnToolTrip, lxBtnToolQuad, lxBtnToolQuint:
			n := map[uint16]int{lxBtnToolFin: 1, lxBtnToolDbl: 2, lxBtnToolTrip: 3, lxBtnToolQuad: 4, lxBtnToolQuint: 5}[e.Code]
			if down {
				p.fingers = n
			} else if p.fingers == n {
				p.fingers = 0
			}
		}
	}
	return out
}

func (p *lxPointer) frame(now time.Time, out []sharemouse.Event) []sharemouse.Event {
	if p.resX > 0 {
		p.padFrame()
	}
	if p.dx != 0 || p.dy != 0 {
		out = append(out, sharemouse.Event{Kind: sharemouse.EvMove, DX: p.dx, DY: p.dy})
	}
	out = append(out, p.buttons...)
	if p.wv != 0 || p.wh != 0 {
		out = append(out, sharemouse.Event{Kind: sharemouse.EvWheel, WX: p.wh, WY: p.wv})
	}
	p.dx, p.dy, p.wv, p.wh, p.buttons = 0, 0, 0, 0, p.buttons[:0]
	return out
}

// padFrame turns the touchpad's position change in this frame into a move (one finger) or a scroll (two).
func (p *lxPointer) padFrame() {
	f := p.fingerCount()
	if f != p.lastFinger {
		p.prev, p.lastFinger = false, f // the reported position jumps when fingers come and go
		p.touchMax = max(p.touchMax, f)
	}
	if !p.touching || f == 0 {
		p.prev = false
		return
	}
	if !p.prev {
		p.prevX, p.prevY, p.prev = p.x, p.y, true
		return
	}
	mmX := float64(p.x-p.prevX) / p.resX
	mmY := float64(p.y-p.prevY) / p.resY
	p.prevX, p.prevY = p.x, p.y
	p.moved += math.Hypot(mmX, mmY)
	switch {
	case f == 1:
		fx := mmX*lxPadPxPerMM + p.fracX
		fy := mmY*lxPadPxPerMM + p.fracY
		ix, iy := int(math.Trunc(fx)), int(math.Trunc(fy))
		p.fracX, p.fracY = fx-float64(ix), fy-float64(iy)
		p.dx += ix
		p.dy += iy
	case f == 2:
		// natural: fingers moving down pull the content down (wheel up, WY > 0); right pulls it right (WX < 0)
		p.wv += mmY / lxPadMMNotch
		p.wh -= mmX / lxPadMMNotch
	}
}

// lxKeyboard keeps one keyboard's held keys (the codes that went down and not up yet).
type lxKeyboard struct {
	held [lxKeyMax/8 + 1]byte
}

// set records code going down (true) or up.
func (k *lxKeyboard) set(code uint16, down bool) {
	if int(code) > lxKeyMax {
		return
	}
	if down {
		k.held[code/8] |= 1 << (code % 8)
	} else {
		k.held[code/8] &^= 1 << (code % 8)
	}
}

func (k *lxKeyboard) has(code uint16) bool { return lxHas(k.held[:], int(code)) }

// idle reports whether nothing is held.
func (k *lxKeyboard) idle() bool { return !lxAny(k.held[:]) }

// load replaces the state with an EVIOCGKEY answer.
func (k *lxKeyboard) load(bits []byte) {
	k.held = [lxKeyMax/8 + 1]byte{}
	copy(k.held[:], bits)
}

// jump: one key event on this keyboard while the mouse is home; the side when it is Ctrl+Alt+arrow (no Shift, no
// Super: those are the desktop's window shortcuts), "" otherwise. Only the arrow's first press counts, not its
// repeats. Nothing else about the key is kept or told.
func (k *lxKeyboard) jump(e lxEvent) string {
	if e.Type != lxEvKey {
		return ""
	}
	first := e.Value == 1 && !k.has(e.Code)
	k.set(e.Code, e.Value != 0)
	if !first {
		return ""
	}
	ctrl := k.has(lxKeyLeftCtrl) || k.has(lxKeyRightCtrl)
	alt := k.has(lxKeyLeftAlt) || k.has(lxKeyRightAlt)
	other := k.has(lxKeyLeftShift) || k.has(lxKeyRightSh) || k.has(lxKeyLeftMeta) || k.has(lxKeyRightMeta)
	if !ctrl || !alt || other {
		return ""
	}
	switch e.Code {
	case lxKeyLeft:
		return string(sharemouse.Left)
	case lxKeyRight:
		return string(sharemouse.Right)
	case lxKeyUp:
		return string(sharemouse.Top)
	case lxKeyDown:
		return string(sharemouse.Bottom)
	}
	return ""
}

// ---- what the dashboard is told ----------------------------------------------------------------------------------

// Need ids of the Linux build (SHAREX-CONTRACT 2).
const (
	NeedLinuxInput   = "linux-input"
	NeedLinuxX11     = "linux-x11"
	NeedLinuxPortal  = "linux-wayland-portal" // reserved: this build uses keys mode on Wayland, not the portal
	lxInputRulesFile = "/etc/udev/rules.d/70-orbit-input.rules"
)

// lxInputRuleCommand gives the logged-in seat user (uaccess, as Orbit's uinput rule does) read access to keyboards,
// mice and touchpads. 70 sorts before systemd's 73-seat-late.rules, which turns the tag into the user's access;
// ID_INPUT_* come from 60-input-id.rules. The trigger applies it at once, without logging out.
const lxInputRuleCommand = `printf '%s\n'` +
	` 'SUBSYSTEM=="input", KERNEL=="event*", ENV{ID_INPUT_KEYBOARD}=="1", TAG+="uaccess"'` +
	` 'SUBSYSTEM=="input", KERNEL=="event*", ENV{ID_INPUT_MOUSE}=="1", TAG+="uaccess"'` +
	` 'SUBSYSTEM=="input", KERNEL=="event*", ENV{ID_INPUT_TOUCHPAD}=="1", TAG+="uaccess"'` +
	` | sudo tee ` + lxInputRulesFile + ` >/dev/null` +
	` && sudo udevadm control --reload && sudo udevadm trigger --subsystem-match=input --action=change`

// lxXhostCommand lets this same user's programs reach the X display without the cookie file (until logout).
const lxXhostCommand = `xhost +SI:localuser:$(id -un)`

// lxXrandrCommand installs what lists the monitors on X11 (Debian and Ubuntu names, as elsewhere in Orbit).
const lxXrandrCommand = `sudo apt install x11-xserver-utils`

// lxNeedState is what ShareNeeds found.
type lxNeedState struct {
	Input    bool   // a keyboard or mouse device can be opened
	X11      bool   // the session is X11 (edge mode)
	X11Err   string // the last error reaching the X display ("" = fine or not tried yet)
	NoXrandr bool   // neither xrandr nor xdpyinfo is installed (monitors can't be listed on X11)
}

// lxNeeds lists what the person must do first (empty = ready).
func lxNeeds(s lxNeedState) []ShareNeed {
	out := []ShareNeed{}
	if !s.Input {
		out = append(out, ShareNeed{ID: NeedLinuxInput, Action: "copy", Command: lxInputRuleCommand,
			Text: "Orbithread needs to read and hold this PC's keyboard and mouse while they're used on another device. " +
				"Run this command once in a terminal (it asks for your password). It lets the programs you run read " +
				"the keyboard and mouse while you're signed in at this PC."})
	}
	if s.X11 && s.NoXrandr {
		out = append(out, ShareNeed{ID: NeedLinuxX11, Action: "copy", Command: lxXrandrCommand,
			Text: "Orbithread can't list this PC's screens: the xrandr tool is missing. Install it with this command."})
	} else if s.X11 && s.X11Err != "" {
		out = append(out, ShareNeed{ID: NeedLinuxX11, Action: "copy", Command: lxXhostCommand,
			Text: "Orbithread can't reach this desktop's display to see where the pointer is (" + s.X11Err + "). " +
				"Run this command in a terminal of this desktop; it lets your own programs reach the display until you sign out."})
	}
	return out
}

// lxHow: on X11 the pointer is seen reaching an edge; anywhere else (Wayland, or no display Orbit can read) the
// person moves it with Ctrl+Alt+arrow.
func lxHow(kind string) string {
	if kind == SessionX11 {
		return ShareHowEdge
	}
	return ShareHowKeys
}

// lxSupported: a graphical session on real Linux (not WSL: there the Windows side's Orbit shares the mouse).
func lxSupported(kind string, wsl bool) bool { return kind != SessionNone && !wsl }

// lxIsWSL reads /proc/sys/kernel/osrelease's text ("…-microsoft-standard-WSL2").
func lxIsWSL(osrelease string) bool {
	s := strings.ToLower(osrelease)
	return strings.Contains(s, "microsoft") || strings.Contains(s, "wsl")
}

// lxIOC builds an ioctl request number (asm-generic/ioctl.h): dir 1 write, 2 read.
func lxIOC(dir, typ, nr, size uintptr) uintptr { return dir<<30 | size<<16 | typ<<8 | nr }

// evdev ioctls.
var (
	lxEVIOCGRAB = lxIOC(1, 'E', 0x90, 4)
)

func lxEVIOCGNAME(n uintptr) uintptr    { return lxIOC(2, 'E', 0x06, n) }
func lxEVIOCGPROP(n uintptr) uintptr    { return lxIOC(2, 'E', 0x09, n) }
func lxEVIOCGKEY(n uintptr) uintptr     { return lxIOC(2, 'E', 0x18, n) }
func lxEVIOCGLED(n uintptr) uintptr     { return lxIOC(2, 'E', 0x19, n) }
func lxEVIOCGBIT(ev, n uintptr) uintptr { return lxIOC(2, 'E', 0x20+ev, n) }
func lxEVIOCGABS(axis uintptr) uintptr  { return lxIOC(2, 'E', 0x40+axis, 24) }
