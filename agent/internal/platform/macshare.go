// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"image"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/sharemouse"
)

// The pure parts of a Mac sharing its own mouse and keyboard (PROTOCOL 51.3a, sharemouse_darwin.go), untagged so
// the tests run on every system: macOS key codes and modifier flags into the Windows virtual keys + scan codes
// every device takes (sharemouse.Key), Command as Ctrl for copy and paste on the other systems, pointer deltas
// into pixels, the one pixel desktop the Mac's displays are laid out on, and what the person must allow first.

// ---- keys --------------------------------------------------------------------------------------------------

// macVK is one macOS key (kVK_* in HIToolbox/Events.h) as a Windows virtual key with its set-1 scan code.
type macVK struct {
	VK   uint16
	Scan uint16
	Ext  bool
}

// macShareKeys maps macOS virtual key codes to Windows virtual keys by key position (a US layout's letters: the
// device's own layout makes the characters, as for a USB keyboard plugged into it). Command is the Windows key,
// Option is Alt, Help (where Insert sits on Apple's extended keyboard) is Insert, F13–F20 are F13–F20, the
// contextual-menu key is Menu. Not here, so swallowed and never sent while the mouse is away: Fn / Globe, keypad
// Clear, the JIS keys (Eisu, Kana, Yen, _ and keypad comma).
var macShareKeys = map[uint16]macVK{
	// letters
	0x00: {'A', 0x1E, false}, 0x0B: {'B', 0x30, false}, 0x08: {'C', 0x2E, false}, 0x02: {'D', 0x20, false},
	0x0E: {'E', 0x12, false}, 0x03: {'F', 0x21, false}, 0x05: {'G', 0x22, false}, 0x04: {'H', 0x23, false},
	0x22: {'I', 0x17, false}, 0x26: {'J', 0x24, false}, 0x28: {'K', 0x25, false}, 0x25: {'L', 0x26, false},
	0x2E: {'M', 0x32, false}, 0x2D: {'N', 0x31, false}, 0x1F: {'O', 0x18, false}, 0x23: {'P', 0x19, false},
	0x0C: {'Q', 0x10, false}, 0x0F: {'R', 0x13, false}, 0x01: {'S', 0x1F, false}, 0x11: {'T', 0x14, false},
	0x20: {'U', 0x16, false}, 0x09: {'V', 0x2F, false}, 0x0D: {'W', 0x11, false}, 0x07: {'X', 0x2D, false},
	0x10: {'Y', 0x15, false}, 0x06: {'Z', 0x2C, false},
	// digits
	0x1D: {'0', 0x0B, false}, 0x12: {'1', 0x02, false}, 0x13: {'2', 0x03, false}, 0x14: {'3', 0x04, false},
	0x15: {'4', 0x05, false}, 0x17: {'5', 0x06, false}, 0x16: {'6', 0x07, false}, 0x1A: {'7', 0x08, false},
	0x1C: {'8', 0x09, false}, 0x19: {'9', 0x0A, false},
	// punctuation (US positions)
	0x1B: {0xBD, 0x0C, false}, // -_
	0x18: {0xBB, 0x0D, false}, // =+
	0x21: {0xDB, 0x1A, false}, // [{
	0x1E: {0xDD, 0x1B, false}, // ]}
	0x29: {0xBA, 0x27, false}, // ;:
	0x27: {0xDE, 0x28, false}, // '"
	0x32: {0xC0, 0x29, false}, // `~
	0x2A: {0xDC, 0x2B, false}, // \|
	0x2B: {0xBC, 0x33, false}, // ,<
	0x2F: {0xBE, 0x34, false}, // .>
	0x2C: {0xBF, 0x35, false}, // /?
	0x0A: {0xE2, 0x56, false}, // § on ISO keyboards: the extra key next to the left Shift
	// editing and whitespace
	0x24: {0x0D, 0x1C, false}, // Return → Enter
	0x30: {0x09, 0x0F, false}, // Tab
	0x31: {0x20, 0x39, false}, // Space
	0x33: {0x08, 0x0E, false}, // Delete → Backspace
	0x75: {0x2E, 0x53, true},  // Forward Delete → Delete
	0x35: {0x1B, 0x01, false}, // Esc
	0x72: {0x2D, 0x52, true},  // Help → Insert
	0x73: {0x24, 0x47, true},  // Home
	0x77: {0x23, 0x4F, true},  // End
	0x74: {0x21, 0x49, true},  // Page Up
	0x79: {0x22, 0x51, true},  // Page Down
	0x7B: {0x25, 0x4B, true},  // ←
	0x7C: {0x27, 0x4D, true},  // →
	0x7E: {0x26, 0x48, true},  // ↑
	0x7D: {0x28, 0x50, true},  // ↓
	0x6E: {0x5D, 0x5D, true},  // contextual menu → Menu
	// modifiers
	0x38: {0xA0, 0x2A, false}, // Shift → Left Shift
	0x3C: {0xA1, 0x36, false}, // Right Shift
	0x3B: {0xA2, 0x1D, false}, // Control → Left Ctrl
	0x3E: {0xA3, 0x1D, true},  // Right Control
	0x3A: {0xA4, 0x38, false}, // Option → Left Alt
	0x3D: {0xA5, 0x38, true},  // Right Option → Right Alt
	0x37: {0x5B, 0x5B, true},  // Command → Left Windows
	0x36: {0x5C, 0x5C, true},  // Right Command → Right Windows
	0x39: {0x14, 0x3A, false}, // Caps Lock
	// function keys
	0x7A: {0x70, 0x3B, false}, 0x78: {0x71, 0x3C, false}, 0x63: {0x72, 0x3D, false}, 0x76: {0x73, 0x3E, false},
	0x60: {0x74, 0x3F, false}, 0x61: {0x75, 0x40, false}, 0x62: {0x76, 0x41, false}, 0x64: {0x77, 0x42, false},
	0x65: {0x78, 0x43, false}, 0x6D: {0x79, 0x44, false}, 0x67: {0x7A, 0x57, false}, 0x6F: {0x7B, 0x58, false},
	0x69: {0x7C, 0x64, false}, 0x6B: {0x7D, 0x65, false}, 0x71: {0x7E, 0x66, false}, 0x6A: {0x7F, 0x67, false},
	0x40: {0x80, 0x68, false}, 0x4F: {0x81, 0x69, false}, 0x50: {0x82, 0x6A, false}, 0x5A: {0x83, 0x6B, false},
	// keypad
	0x52: {0x60, 0x52, false}, 0x53: {0x61, 0x4F, false}, 0x54: {0x62, 0x50, false}, 0x55: {0x63, 0x51, false},
	0x56: {0x64, 0x4B, false}, 0x57: {0x65, 0x4C, false}, 0x58: {0x66, 0x4D, false}, 0x59: {0x67, 0x47, false},
	0x5B: {0x68, 0x48, false}, 0x5C: {0x69, 0x49, false},
	0x41: {0x6E, 0x53, false}, // keypad .
	0x43: {0x6A, 0x37, false}, // keypad *
	0x45: {0x6B, 0x4E, false}, // keypad +
	0x4E: {0x6D, 0x4A, false}, // keypad -
	0x4B: {0x6F, 0x35, true},  // keypad /
	0x4C: {0x0D, 0x1C, true},  // keypad Enter
	0x51: {0xBB, 0x0D, false}, // keypad = (Windows has none: the = key)
	// volume keys of keyboards that send them as key codes (Apple's own send system-defined events: not here)
	0x48: {0xAF, 0x30, true}, // Volume Up
	0x49: {0xAE, 0x2E, true}, // Volume Down
	0x4A: {0xAD, 0x20, true}, // Mute
}

// macShareKey is a macOS key code as the key every device takes; ok false = not sent.
func macShareKey(code uint16) (sharemouse.Key, bool) {
	k, ok := macShareKeys[code]
	return sharemouse.Key{VK: k.VK, Scan: k.Scan, Ext: k.Ext}, ok
}

// CGEventFlags: the device-independent ones are in screenmac.go (macFlagShift … macFlagCommand); these are the
// device-dependent bits (NX_DEVICE*KEYMASK in IOKit's IOLLEvent.h) that tell the left key from the right one.
const (
	macFlagCapsLock uint64 = 0x10000
	macFlagFn       uint64 = 0x800000
	macDevLCtrl     uint64 = 0x01
	macDevLShift    uint64 = 0x02
	macDevRShift    uint64 = 0x04
	macDevLCmd      uint64 = 0x08
	macDevRCmd      uint64 = 0x10
	macDevLAlt      uint64 = 0x20
	macDevRAlt      uint64 = 0x40
	macDevRCtrl     uint64 = 0x2000
)

// macModifierBits: for each modifier key code, its own device-dependent bit, both sides' bits and the
// device-independent flag.
var macModifierBits = map[uint16]struct{ own, side, any uint64 }{
	0x3B: {macDevLCtrl, macDevLCtrl | macDevRCtrl, macFlagControl},
	0x3E: {macDevRCtrl, macDevLCtrl | macDevRCtrl, macFlagControl},
	0x38: {macDevLShift, macDevLShift | macDevRShift, macFlagShift},
	0x3C: {macDevRShift, macDevLShift | macDevRShift, macFlagShift},
	0x3A: {macDevLAlt, macDevLAlt | macDevRAlt, macFlagOption},
	0x3D: {macDevRAlt, macDevLAlt | macDevRAlt, macFlagOption},
	0x37: {macDevLCmd, macDevLCmd | macDevRCmd, macFlagCommand},
	0x36: {macDevRCmd, macDevLCmd | macDevRCmd, macFlagCommand},
	0x3F: {0, 0, macFlagFn},
}

// macModifierDown says whether the modifier key code went down (true) or up in a flags-changed event carrying
// flags; held is whether it was down before. Keyboards that don't set the left/right bits (some third-party and
// virtual ones) only say "some Control is down": then the key toggles.
func macModifierDown(code uint16, flags uint64, held bool) bool {
	b, ok := macModifierBits[code]
	if !ok || flags&b.any == 0 {
		return false
	}
	if b.side != 0 && flags&b.side != 0 {
		return flags&b.own != 0
	}
	return !held
}

// macKeyOut is one thing to hand to the hook filter: a key going down or up, or (G) a named action the device does
// its own way. Real: it is the answer for the event macOS gave (whether that event is swallowed follows the filter's
// answer for it); the others were added (the Ctrl sent for Command).
type macKeyOut struct {
	K    sharemouse.Key
	Up   bool
	Real bool
	G    string
}

// macKeys turns one capture's macOS key events into sharemouse keys. Used on the tap thread only.
type macKeys struct {
	held     [128]bool  // modifier key codes down (for keyboards without left/right bits)
	remap    macRemap   // the Mac's shortcuts as the other system's (macremap.go), when the mouse is not on a Mac
	startTap uint16     // Option key waiting for its matching release
	target   *shareKeys // the device currently receiving input
	buttons  uint32     // mouse buttons held during capture
}

// reset forgets every key (the capture lets everything through now).
func (s *macKeys) reset() { *s = macKeys{remap: macRemap{windows: s.remap.windows}} }

// A hop to a phone and back keeps the same capture. The previous device released its
// modifiers on departure. Clear them in the filter too, then translate the next chord
// from the physical keys still down using the new target's mapping.
func (s *macKeys) setTarget(target *shareKeys) []macKeyOut {
	if s.target == target {
		return nil
	}
	s.startTap = 0
	s.target = target
	s.remap.windows = target != nil && target.windows
	s.remap.as = [pCount]uint8{}
	return s.remap.apply(nil)
}

// Event types (CGEventTypes.h).
const (
	macEvKeyDown      = 10
	macEvKeyUp        = 11
	macEvFlagsChanged = 12
)

// event translates one keyboard event (typ keyDown, keyUp or flagsChanged; code its key code; flags its
// CGEventFlags). remap: the mouse is not on a Mac, so the Mac's shortcuts go over as that system's (macremap.go);
// to another Mac every key goes as it is. known false: a key that is never sent (it is swallowed while away).
func (s *macKeys) event(typ int, code uint16, flags uint64, remap bool) (out []macKeyOut, known bool) {
	// Only an uninterrupted press and release can open Start. Even a key we swallow (Fn, for
	// example) cancels it. Check flags too, as a modifier can be held before capture starts.
	tap := s.startTap
	s.startTap = 0
	const modifiers = macFlagCommand | macFlagControl | macFlagOption | macFlagShift | macFlagFn
	up, seen := typ == macEvKeyUp, false
	if typ == macEvFlagsChanged {
		if code == macCodeCaps { // Caps Lock: macOS says only that it toggled; the device gets a press
			k, _ := macShareKey(code)
			return []macKeyOut{{K: k, Real: true}, {K: k, Up: true}}, true
		}
		if code < uint16(len(s.held)) {
			seen = s.held[code]
			down := macModifierDown(code, flags, seen)
			if remap && s.remap.windows && (code == macCodeLOpt || code == macCodeROpt) &&
				down && flags&modifiers == macFlagOption && s.held == [128]bool{} &&
				len(s.remap.keys) == 0 && s.buttons == 0 {
				s.startTap = code
			}
			s.held[code] = down
			up = !down
		}
	}
	k, ok := macShareKey(code)
	if !ok {
		return nil, false
	}
	switch {
	case !remap:
		return []macKeyOut{{K: k, Up: up, Real: true}}, true
	case typ == macEvFlagsChanged:
		out = s.remap.modifier(code, !up, seen)
		if tap != 0 && tap == code && up && seen && flags&modifiers == 0 && len(out) == 0 {
			k = macWinKeys[mkLWin]
			if code == macCodeROpt {
				k = macWinKeys[mkRWin]
			}
			return []macKeyOut{{K: k}, {K: k, Up: true, Real: true}}, true
		}
		return out, true
	}
	return s.remap.key(code, k, up), true
}

// A click or scroll cancels a standalone tap. Only a button press sends modifiers.
func (s *macKeys) pointer(kind sharemouse.Kind, number uint32, up bool) []macKeyOut {
	s.startTap = 0
	if kind != sharemouse.EvButton {
		return nil
	}
	if up {
		s.buttons &^= 1 << number
		return nil
	}
	s.buttons |= 1 << number
	return s.remap.click()
}

// macFeedKeys hands translated keys to the hook filter in order; the answer (true = swallow the event macOS gave)
// is the filter's answer for the real one.
func macFeedKeys(f *sharemouse.HookFilter, outs []macKeyOut, now time.Time) bool {
	swallow := false
	for _, o := range outs {
		var r bool
		if o.G != "" {
			r = f.Mouse(sharemouse.Event{Kind: sharemouse.EvGesture, G: o.G}, false, now)
		} else {
			r = f.Key(o.K, o.Up, false, now)
		}
		if o.Real {
			swallow = r
		}
	}
	return swallow
}

// shareTarget is how the mouse's keys go to the device it is on now (nil until said, or when not known).
var shareTarget atomic.Pointer[shareKeys]

type shareKeys struct{ ctrlForCmd, windows bool }

// ShareTargetKeys tells a Mac's capture how its keys go to the device the mouse is on now (the pair's
// compat.ShareMouse, server/peer_pc.go): ctrlForCmd enables shortcut translation to a non-Mac target.
// Windows uses its own Option and Control mapping and screenshot shortcuts. Other systems
// ignore it.
func ShareTargetKeys(ctrlForCmd, windows bool) {
	shareTarget.Store(&shareKeys{ctrlForCmd: ctrlForCmd, windows: windows})
}

// ShareTargetUnknown forgets the device: Command becomes Ctrl, as for most of the owner's devices.
func ShareTargetUnknown() { shareTarget.Store(nil) }

// shareTargetWindows: the mouse is on a Windows PC.
func shareTargetWindows() bool {
	k := shareTarget.Load()
	return k != nil && k.windows
}

// shareCtrlForCmd: the Mac's shortcuts go as the other system's (the device isn't a Mac, or isn't known).
func shareCtrlForCmd() bool {
	k := shareTarget.Load()
	return k == nil || k.ctrlForCmd
}

// macKeyExtra is the macOS key code (and modifier flag) for the Windows virtual keys a Mac receiving another PC's
// keyboard gets but macKeyCodes (screenmac.go) leaves out: left / right modifiers, as the Windows low-level hook
// reports them, the right Windows key, the keypad, the ISO key and Menu. ext: the key's extended bit (keypad
// Enter is Enter with it).
func macKeyExtra(vk uint16, ext bool) (code uint16, flag uint64, ok bool) {
	if vk == 0x0D && ext {
		return 0x4C, 0, true
	}
	switch vk {
	case 0xA0:
		return 0x38, macFlagShift, true
	case 0xA1:
		return 0x3C, macFlagShift, true
	case 0xA2:
		return 0x3B, macFlagControl, true
	case 0xA3:
		return 0x3E, macFlagControl, true
	case 0xA4:
		return 0x3A, macFlagOption, true
	case 0xA5:
		return 0x3D, macFlagOption, true
	case 0x5C:
		return 0x36, macFlagCommand, true
	}
	code, ok = macKeyExtraCodes[vk]
	return code, 0, ok
}

var macKeyExtraCodes = map[uint16]uint16{
	0x60: 0x52, 0x61: 0x53, 0x62: 0x54, 0x63: 0x55, 0x64: 0x56, 0x65: 0x57, 0x66: 0x58, 0x67: 0x59, 0x68: 0x5B,
	0x69: 0x5C, 0x6E: 0x41, 0x6A: 0x43, 0x6B: 0x45, 0x6D: 0x4E, 0x6F: 0x4B, 0xE2: 0x0A, 0x5D: 0x6E,
}

// ---- movement --------------------------------------------------------------------------------------------

// macScrollGesture: smooth scrolling comes from fingers on a trackpad or a Magic Mouse, which always say where in the
// gesture they are, or in its momentum after it. Mouse software (Logi Options+ with an MX Master) marks a wheel's
// steps as smooth too, but without either: a line of those is a whole notch, as a wheel's is.
func macScrollGesture(phase, momentum int64) bool { return phase != 0 || momentum != 0 }

// macDeltas turns the pointer deltas of macOS mouse events (points, after macOS's own pointer speed and
// acceleration) into whole pixels of the pixel desktop at scale (pixels per point of the display the mouse left
// from), carrying the fractions so slow movement on a scaled display isn't lost.
type macDeltas struct {
	scale  float64
	fx, fy float64
}

func (d *macDeltas) add(dx, dy float64) (int, int) {
	s := d.scale
	if !(s > 0) || math.IsInf(s, 0) {
		s = 1
	}
	d.fx += dx * s
	d.fy += dy * s
	ix, iy := math.Trunc(d.fx), math.Trunc(d.fy)
	d.fx -= ix
	d.fy -= iy
	return int(ix), int(iy)
}

// macWarp takes the pointer's own jump out of the movement macOS reports. Parking the pointer
// (CGWarpMouseCursorPosition) makes no event, but the next mouse event's delta holds the jump as well as the hand's
// movement: unhandled, the mouse arriving on the other PC flies as far as the pointer was parked away, to the far
// corner of that screen or straight back home. The jump is taken out of the first event that carries it: one whose
// delta is nearer to the jump than to nothing. An event already on its way when the pointer jumped doesn't carry it
// and is left alone, and after a few events or a moment the jump is forgotten.
type macWarp struct {
	mu     sync.Mutex
	dx, dy float64 // the jump still to come out, points
	left   int     // events it may still come with
	until  time.Time
}

const (
	macWarpEvents = 6
	macWarpWait   = 500 * time.Millisecond
)

// jumped notes that the pointer was just moved by (dx, dy) points.
func (w *macWarp) jumped(dx, dy float64, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.left > 0 && now.Before(w.until) { // one before it hasn't come out yet: both will come together
		dx, dy = dx+w.dx, dy+w.dy
	}
	w.dx, w.dy, w.left, w.until = dx, dy, macWarpEvents, now.Add(macWarpWait)
}

// take is an event's delta without the jump.
func (w *macWarp) take(dx, dy float64, now time.Time) (float64, float64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.left <= 0 {
		return dx, dy
	}
	w.left--
	if now.After(w.until) {
		w.left = 0
		return dx, dy
	}
	if jump := math.Hypot(w.dx, w.dy); jump >= 4 && math.Hypot(dx-w.dx, dy-w.dy) < jump/2 {
		dx, dy = dx-w.dx, dy-w.dy
		w.left = 0
	}
	return dx, dy
}

// macDockMeaning is what a finished system swipe of the trackpad meant (the Dock's swipes: three or four fingers
// sideways, up, down, or pinched): motion 1 sideways, 2 up and down, 3 and 4 a pinch; progress how far it went and
// which way. "" when it didn't go far enough to mean anything.
func macDockMeaning(motion int64, progress float64) string {
	if math.Abs(progress) <= 0.1 {
		return ""
	}
	switch motion {
	case 1:
		if progress < 0 {
			return sharemouse.GSpaceLeft
		}
		return sharemouse.GSpaceRight
	case 2:
		if progress < 0 {
			return sharemouse.GOverview
		}
		return sharemouse.GAppWindows
	case 3, 4:
		if progress < 0 {
			return sharemouse.GLauncher
		}
		return sharemouse.GDesktop
	}
	return ""
}

// macPointOrigins is the other way round from macPixelOrigins: the displays' origins in global points (the main
// display ds[0] at 0, 0) that give the pixel desktop px. A display that touches one already placed goes against the
// same side of it, as far along as its pixels say in that display's scale; one that touches nothing (macOS will
// pull it in) goes where its pixels are in the main display's scale.
func macPointOrigins(ds []macDisp, px []image.Point) []macPoint {
	out := make([]macPoint, len(ds))
	if len(ds) == 0 || len(px) != len(ds) {
		return out
	}
	rect := func(i int) macRect {
		return macRect{float64(px[i].X), float64(px[i].Y), float64(ds[i].PixW), float64(ds[i].PixH)}
	}
	touch := func(a, b macRect) (string, float64) { // b on which side of a, and how much of it they share
		const eps = 2.5
		ov := func(a0, a1, b0, b1 float64) float64 { return min(a1, b1) - max(a0, b0) }
		side, n := "", 0.0
		switch {
		case math.Abs(b.X-(a.X+a.W)) < eps:
			side, n = "right", ov(a.Y, a.Y+a.H, b.Y, b.Y+b.H)
		case math.Abs(b.X+b.W-a.X) < eps:
			side, n = "left", ov(a.Y, a.Y+a.H, b.Y, b.Y+b.H)
		case math.Abs(b.Y-(a.Y+a.H)) < eps:
			side, n = "bottom", ov(a.X, a.X+a.W, b.X, b.X+b.W)
		case math.Abs(b.Y+b.H-a.Y) < eps:
			side, n = "top", ov(a.X, a.X+a.W, b.X, b.X+b.W)
		}
		if n <= 0 {
			return "", 0
		}
		return side, n
	}
	placed := make([]bool, len(ds))
	placed[0] = true
	for progress := true; progress; {
		progress = false
		for i := range ds {
			if placed[i] {
				continue
			}
			best, bestSide, bestOv := -1, "", 0.0
			for j := range ds {
				if !placed[j] {
					continue
				}
				if side, ov := touch(rect(j), rect(i)); side != "" && ov > bestOv {
					best, bestSide, bestOv = j, side, ov
				}
			}
			if best < 0 {
				continue
			}
			p, q, o := ds[best], ds[i], out[best]
			alongY := o.Y + float64(px[i].Y-px[best].Y)/p.scaleY()
			alongX := o.X + float64(px[i].X-px[best].X)/p.scaleX()
			switch bestSide {
			case "right":
				out[i] = macPoint{o.X + p.B.W, alongY}
			case "left":
				out[i] = macPoint{o.X - q.B.W, alongY}
			case "bottom":
				out[i] = macPoint{alongX, o.Y + p.B.H}
			case "top":
				out[i] = macPoint{alongX, o.Y - q.B.H}
			}
			placed[i], progress = true, true
		}
	}
	for i := range ds {
		if !placed[i] {
			out[i] = macPoint{float64(px[i].X-px[0].X) / ds[0].scaleX(), float64(px[i].Y-px[0].Y) / ds[0].scaleY()}
		}
	}
	return out
}

// ---- the pixel desktop -----------------------------------------------------------------------------------

// macDisp is one display as layout needs it: its bounds in global points and its size in pixels.
type macDisp struct {
	B          macRect
	PixW, PixH int
}

func (d macDisp) scaleX() float64 { return float64(d.PixW) / max(d.B.W, 1) }
func (d macDisp) scaleY() float64 { return float64(d.PixH) / max(d.B.H, 1) }

// macTouch is how much of their edges a and b share when b sits on a's side side ("" = they don't touch).
func macTouch(a, b macRect) (side string, overlap float64) {
	const eps = 0.5
	ov := func(a0, a1, b0, b1 float64) float64 { return min(a1, b1) - max(a0, b0) }
	switch {
	case math.Abs(b.X-(a.X+a.W)) < eps:
		side, overlap = "right", ov(a.Y, a.Y+a.H, b.Y, b.Y+b.H)
	case math.Abs(b.X+b.W-a.X) < eps:
		side, overlap = "left", ov(a.Y, a.Y+a.H, b.Y, b.Y+b.H)
	case math.Abs(b.Y-(a.Y+a.H)) < eps:
		side, overlap = "bottom", ov(a.X, a.X+a.W, b.X, b.X+b.W)
	case math.Abs(b.Y+b.H-a.Y) < eps:
		side, overlap = "top", ov(a.X, a.X+a.W, b.X, b.X+b.W)
	}
	if overlap <= 0 {
		return "", 0
	}
	return side, overlap
}

// macPixelOrigins lays the displays (ds[0] the main one) out as one desktop in pixels, the space Monitors() and
// everything of Shared mouse and keyboard use on a Mac. macOS arranges displays in points, and a Retina display has
// two (or a fractional number of) pixels per point, so the points can't simply be used with pixel sizes. The main
// display is at 0,0; each other display is put against a display already placed that it touches in points, on the
// same side, offset along that edge by its point offset in the placed display's pixels: displays that touch still
// touch, at the matching spot. When that would make two overlap (a grid of mixed scales), all origins are the point
// origins times the largest scale instead: then nothing overlaps, at worst displays don't quite touch.
func macPixelOrigins(ds []macDisp) []image.Point {
	out := make([]image.Point, len(ds))
	if len(ds) == 0 {
		return out
	}
	placed := make([]bool, len(ds))
	placed[0] = true
	for progress := true; progress; {
		progress = false
		for i := range ds {
			if placed[i] {
				continue
			}
			best, bestSide, bestOv := -1, "", 0.0
			for j := range ds {
				if !placed[j] {
					continue
				}
				if side, ov := macTouch(ds[j].B, ds[i].B); side != "" && ov > bestOv {
					best, bestSide, bestOv = j, side, ov
				}
			}
			if best < 0 {
				continue
			}
			p, q := ds[best], ds[i]
			o := out[best]
			alongY := o.Y + int(math.Round((q.B.Y-p.B.Y)*p.scaleY()))
			alongX := o.X + int(math.Round((q.B.X-p.B.X)*p.scaleX()))
			switch bestSide {
			case "right":
				out[i] = image.Pt(o.X+p.PixW, alongY)
			case "left":
				out[i] = image.Pt(o.X-q.PixW, alongY)
			case "bottom":
				out[i] = image.Pt(alongX, o.Y+p.PixH)
			case "top":
				out[i] = image.Pt(alongX, o.Y-q.PixH)
			}
			placed[i], progress = true, true
		}
	}
	ok := true
	for i := range ds {
		if !placed[i] {
			ok = false
		}
	}
	rect := func(i int) image.Rectangle {
		return image.Rect(out[i].X, out[i].Y, out[i].X+ds[i].PixW, out[i].Y+ds[i].PixH)
	}
	for i := 0; ok && i < len(ds); i++ {
		for j := i + 1; j < len(ds); j++ {
			if rect(i).Overlaps(rect(j)) {
				ok = false
				break
			}
		}
	}
	if !ok {
		s := 1.0
		for _, d := range ds {
			s = max(s, d.scaleX(), d.scaleY())
		}
		o0 := ds[0].B
		for i, d := range ds {
			out[i] = image.Pt(int(math.Round((d.B.X-o0.X)*s)), int(math.Round((d.B.Y-o0.Y)*s)))
		}
	}
	return out
}

// macLayout is the displays and their pixel origins: the conversions between global points and the pixel desktop.
type macLayout struct {
	ds []macDisp
	o  []image.Point
}

func newMacLayout(ds []macDisp) macLayout { return macLayout{ds: ds, o: macPixelOrigins(ds)} }

// display is the display holding point p (global points), else the nearest one; -1 when there are none.
func (l macLayout) display(p macPoint) int {
	best, dist := -1, math.Inf(1)
	for i, d := range l.ds {
		if d.B.contains(p.X, p.Y) {
			return i
		}
		cx, cy := min(max(p.X, d.B.X), d.B.X+d.B.W), min(max(p.Y, d.B.Y), d.B.Y+d.B.H)
		if dd := math.Hypot(cx-p.X, cy-p.Y); dd < dist {
			best, dist = i, dd
		}
	}
	return best
}

// toPixels maps global points to the pixel desktop (clamped onto the nearest display).
func (l macLayout) toPixels(p macPoint) (image.Point, bool) {
	i := l.display(p)
	if i < 0 {
		return image.Point{}, false
	}
	d, o := l.ds[i], l.o[i]
	x := int(math.Floor((p.X - d.B.X) * d.scaleX()))
	y := int(math.Floor((p.Y - d.B.Y) * d.scaleY()))
	return image.Pt(o.X+min(max(x, 0), d.PixW-1), o.Y+min(max(y, 0), d.PixH-1)), true
}

// toPoints maps a pixel of the pixel desktop to global points (onto the nearest display when it is on none).
func (l macLayout) toPoints(q image.Point) (macPoint, bool) {
	best, dist := -1, math.MaxFloat64
	for i, d := range l.ds {
		r := image.Rect(l.o[i].X, l.o[i].Y, l.o[i].X+d.PixW, l.o[i].Y+d.PixH)
		if q.In(r) {
			best = i
			break
		}
		cx, cy := min(max(q.X, r.Min.X), r.Max.X-1), min(max(q.Y, r.Min.Y), r.Max.Y-1)
		if dd := math.Hypot(float64(cx-q.X), float64(cy-q.Y)); dd < dist {
			best, dist = i, dd
		}
	}
	if best < 0 {
		return macPoint{}, false
	}
	d, o := l.ds[best], l.o[best]
	px := min(max(q.X-o.X, 0), d.PixW-1)
	py := min(max(q.Y-o.Y, 0), d.PixH-1)
	return macPoint{d.B.X + (float64(px)+0.5)/d.scaleX(), d.B.Y + (float64(py)+0.5)/d.scaleY()}, true
}

// scaleAt is the pixels per point of the display holding p (1 when there is none).
func (l macLayout) scaleAt(p macPoint) float64 {
	if i := l.display(p); i >= 0 {
		return l.ds[i].scaleX()
	}
	return 1
}

// ---- what the person must allow ----------------------------------------------------------------------------

// BlockedPermission is ShareBlocked's reason while a ShareNeed is open (the person hasn't allowed it yet).
const BlockedPermission = "permission"

// Mac ShareNeed ids (SHAREX-CONTRACT 2) and the System Settings page of each.
const (
	NeedMacAccessibility   = "mac-accessibility"
	NeedMacInputMonitoring = "mac-input-monitoring"

	paneAccessibility   = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	paneInputMonitoring = "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent"
)

// macShareNeeds is what a Mac must allow before its mouse can leave: Accessibility (to keep its own input from
// itself while the mouse is away) and Input Monitoring (to read the keyboard and mouse). asked: Orbit asked macOS
// for it in this run already (macOS often applies a newly turned-on switch only after Orbit reopens).
func macShareNeeds(accessibility, inputMonitoring, askedAX, askedIM bool) []ShareNeed {
	out := []ShareNeed{}
	reopen := " If it's on already, quit and reopen Orbithread."
	if !accessibility {
		t := "Allow Orbithread to control this Mac: System Settings → Privacy & Security → Accessibility, turn on Orbithread."
		if askedAX {
			t += reopen
		}
		out = append(out, ShareNeed{ID: NeedMacAccessibility, Text: t, Action: "open"})
	}
	if !inputMonitoring {
		t := "Allow Orbithread to read the keyboard and mouse: System Settings → Privacy & Security → Input Monitoring, turn on Orbithread."
		if askedIM {
			t += reopen
		}
		out = append(out, ShareNeed{ID: NeedMacInputMonitoring, Text: t, Action: "open"})
	}
	return out
}
