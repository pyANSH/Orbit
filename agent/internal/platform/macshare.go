// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"image"
	"math"
	"strings"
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

// macCtrlShortcuts are the keys that, pressed with Command while the mouse is on a Windows or Linux PC or a phone,
// go there with Ctrl instead of the Windows key: Command+C, V, X, A, Z (copy, paste, cut, select all, undo) and
// every other letter, digit and punctuation shortcut, because that is what a person used to a Mac means there (and
// Windows key + a letter would do system things there instead: lock, the desktop, search, …). Command with
// anything else (Tab, Space, the arrows, …) and Command alone stay the Windows key.
var macCtrlShortcuts = func() map[uint16]bool {
	m := map[uint16]bool{0xBD: true, 0xBB: true, 0xDB: true, 0xDD: true, 0xBA: true, 0xDE: true, 0xC0: true,
		0xDC: true, 0xBC: true, 0xBE: true, 0xBF: true, 0x0D: true}
	for c := 'A'; c <= 'Z'; c++ {
		m[uint16(c)] = true
	}
	for c := '0'; c <= '9'; c++ {
		m[uint16(c)] = true
	}
	return m
}()

// Keys the Command translation sends in place of Command.
var (
	macKeyLCtrl = sharemouse.Key{VK: 0xA2, Scan: 0x1D}
	macKeyRCtrl = sharemouse.Key{VK: 0xA3, Scan: 0x1D, Ext: true}
)

// macKeyOut is one key event to hand to the hook filter. Real: it is the translation of the event macOS gave
// (whether that event is swallowed follows the filter's answer for it); otherwise it was added (Ctrl for Command).
type macKeyOut struct {
	K    sharemouse.Key
	Up   bool
	Real bool
}

// What a Command press turned into so far.
const (
	cmdNone    = iota // no Command went down while away
	cmdPending        // down, nothing else yet: not sent
	cmdCtrl           // sent as Ctrl (a shortcut key came)
	cmdWin            // sent as the Windows key
)

// macKeys turns one capture's macOS key events into sharemouse keys. Used on the tap thread only.
type macKeys struct {
	held   [128]bool // modifier key codes down (for keyboards without left/right bits)
	cmd    int       // cmdNone … cmdWin
	cmdKey sharemouse.Key
	ctrl   sharemouse.Key // the Ctrl sent for Command
}

// Event types (CGEventTypes.h).
const (
	macEvKeyDown      = 10
	macEvKeyUp        = 11
	macEvFlagsChanged = 12
)

// event translates one keyboard event (typ keyDown, keyUp or flagsChanged; code its key code; flags its
// CGEventFlags). ctrlForCmd: Command is sent as Ctrl with macCtrlShortcuts (the mouse is not on a Mac). known
// false: a key that is never sent (it is swallowed while away).
func (s *macKeys) event(typ int, code uint16, flags uint64, ctrlForCmd bool) (out []macKeyOut, known bool) {
	up := typ == macEvKeyUp
	if typ == macEvFlagsChanged {
		if code == 0x39 { // Caps Lock: macOS says only that it toggled; the device gets a press
			k, _ := macShareKey(code)
			return []macKeyOut{{K: k, Real: true}, {K: k, Up: true}}, true
		}
		if code < uint16(len(s.held)) {
			down := macModifierDown(code, flags, s.held[code])
			s.held[code] = down
			up = !down
		}
	}
	k, ok := macShareKey(code)
	if !ok {
		return nil, false
	}
	isCmd := k.VK == 0x5B || k.VK == 0x5C
	if !ctrlForCmd {
		return []macKeyOut{{K: k, Up: up, Real: true}}, true
	}
	switch {
	case isCmd && !up:
		if s.cmd == cmdNone {
			s.cmd, s.cmdKey = cmdPending, k
			return nil, true // waits for the next key to decide what Command is
		}
		return nil, true // auto-repeat, or the other Command key: already decided
	case isCmd && up:
		mode := s.cmd
		s.cmd = cmdNone
		switch mode {
		case cmdPending: // Command alone: the Windows key, pressed and let go
			return []macKeyOut{{K: s.cmdKey}, {K: s.cmdKey, Up: true, Real: true}}, true
		case cmdCtrl:
			return []macKeyOut{{K: s.ctrl, Up: true, Real: true}}, true
		case cmdWin:
			return []macKeyOut{{K: s.cmdKey, Up: true, Real: true}}, true
		}
		return []macKeyOut{{K: k, Up: true, Real: true}}, true // held before the mouse left: comes up here
	case s.cmd == cmdPending && !up:
		if macCtrlShortcuts[k.VK] {
			s.cmd, s.ctrl = cmdCtrl, macKeyLCtrl
			if s.cmdKey.VK == 0x5C {
				s.ctrl = macKeyRCtrl
			}
			return []macKeyOut{{K: s.ctrl}, {K: k, Real: true}}, true
		}
		s.cmd = cmdWin
		return []macKeyOut{{K: s.cmdKey}, {K: k, Real: true}}, true
	}
	return []macKeyOut{{K: k, Up: up, Real: true}}, true
}

// macFeedKeys hands translated keys to the hook filter in order; the answer (true = swallow the event macOS gave)
// is the filter's answer for the real one.
func macFeedKeys(f *sharemouse.HookFilter, outs []macKeyOut, now time.Time) bool {
	swallow := false
	for _, o := range outs {
		if r := f.Key(o.K, o.Up, false, now); o.Real {
			swallow = r
		}
	}
	return swallow
}

// shareTarget is the kind of device the mouse is on now ("" until said).
var shareTarget atomic.Value

// ShareTargetOS tells a Mac's capture what the mouse is on now: "mac" (also "macos", "darwin", "ios"),
// "windows", "linux", "android", or "" when unknown. On a Mac, Command stays Command for another Mac and becomes
// Ctrl for the macCtrlShortcuts everywhere else (unknown included: most of the owner's devices are those). Other
// systems ignore it.
func ShareTargetOS(os string) { shareTarget.Store(strings.ToLower(strings.TrimSpace(os))) }

// shareCtrlForCmd: Command goes as Ctrl for shortcuts (the device isn't a Mac).
func shareCtrlForCmd() bool {
	os, _ := shareTarget.Load().(string)
	switch os {
	case "mac", "macos", "darwin", "osx", "ios", "ipados":
		return false
	}
	return true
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
	reopen := " If it's on already, quit and reopen Orbit."
	if !accessibility {
		t := "Allow Orbit to control this Mac: System Settings → Privacy & Security → Accessibility, turn on Orbit."
		if askedAX {
			t += reopen
		}
		out = append(out, ShareNeed{ID: NeedMacAccessibility, Text: t, Action: "open"})
	}
	if !inputMonitoring {
		t := "Allow Orbit to read the keyboard and mouse: System Settings → Privacy & Security → Input Monitoring, turn on Orbit."
		if askedIM {
			t += reopen
		}
		out = append(out, ShareNeed{ID: NeedMacInputMonitoring, Text: t, Action: "open"})
	}
	return out
}
