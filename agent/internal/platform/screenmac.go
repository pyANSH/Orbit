// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"image"
	"math"
	"time"
)

// Pure parts of macOS screen control (PROTOCOL 15, screen_darwin.go), untagged so Linux tests cover them: the
// Windows virtual-key → macOS key code table, move/rel coordinate mapping into Quartz's global points, and the
// pointer drawn into frames (Quartz display capture leaves the cursor out).

// macRect is CGRect; macPoint is CGPoint (Quartz global coordinates: points, origin top-left of the main display).
type macRect struct{ X, Y, W, H float64 }
type macPoint struct{ X, Y float64 }

func (r macRect) contains(x, y float64) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

// CGEventFlags for the modifier keys.
const (
	macFlagShift   uint64 = 0x20000
	macFlagControl uint64 = 0x40000
	macFlagOption  uint64 = 0x80000
	macFlagCommand uint64 = 0x100000
)

// macKeyCodes maps the Windows virtual keys ParseKeys produces to macOS virtual key codes (kVK_* in
// HIToolbox/Events.h, ANSI positions). Win/Meta/Cmd is Command, Alt is Option; Insert is Help and Print Screen F13,
// as on Apple's extended keyboards. Menu and F21–F24 have no Mac key and are skipped.
var macKeyCodes = map[uint16]uint16{
	// letters A–Z
	'A': 0x00, 'S': 0x01, 'D': 0x02, 'F': 0x03, 'H': 0x04, 'G': 0x05, 'Z': 0x06, 'X': 0x07, 'C': 0x08, 'V': 0x09,
	'B': 0x0B, 'Q': 0x0C, 'W': 0x0D, 'E': 0x0E, 'R': 0x0F, 'Y': 0x10, 'T': 0x11, 'O': 0x1F, 'U': 0x20, 'I': 0x22,
	'P': 0x23, 'L': 0x25, 'J': 0x26, 'K': 0x28, 'N': 0x2D, 'M': 0x2E,
	// digits 0–9
	'0': 0x1D, '1': 0x12, '2': 0x13, '3': 0x14, '4': 0x15, '5': 0x17, '6': 0x16, '7': 0x1A, '8': 0x1C, '9': 0x19,
	// named keys
	0x0D: 0x24, 0x08: 0x33, 0x1B: 0x35, 0x09: 0x30, 0x20: 0x31, 0x2E: 0x75, 0x2D: 0x72, 0x24: 0x73, 0x23: 0x77,
	0x21: 0x74, 0x22: 0x79, 0x26: 0x7E, 0x28: 0x7D, 0x25: 0x7B, 0x27: 0x7C, 0x14: 0x39, 0x2C: 0x69,
	// modifiers (left ones)
	0x5B: 0x37, 0x11: 0x3B, 0x12: 0x3A, 0x10: 0x38,
	// OEM punctuation (US positions)
	0xBC: 0x2B, 0xBE: 0x2F, 0xBD: 0x1B, 0xBB: 0x18, 0xC0: 0x32, 0xBF: 0x2C, 0xDC: 0x2A, 0xDB: 0x21, 0xDD: 0x1E,
	0xBA: 0x29, 0xDE: 0x27,
	// F1–F20
	0x70: 0x7A, 0x71: 0x78, 0x72: 0x63, 0x73: 0x76, 0x74: 0x60, 0x75: 0x61, 0x76: 0x62, 0x77: 0x64, 0x78: 0x65,
	0x79: 0x6D, 0x7A: 0x67, 0x7B: 0x6F, 0x7C: 0x69, 0x7D: 0x6B, 0x7E: 0x71, 0x7F: 0x6A, 0x80: 0x40, 0x81: 0x4F,
	0x82: 0x50, 0x83: 0x5A,
}

var macModFlags = map[uint16]uint64{0x5B: macFlagCommand, 0x11: macFlagControl, 0x12: macFlagOption, 0x10: macFlagShift}

// macMediaKeys: volume and media keys are system-defined events on a Mac (NX_KEYTYPE_* in IOKit's ev_keymap.h),
// not key codes.
var macMediaKeys = map[uint16]int{0xAF: 0, 0xAE: 1, 0xAD: 7, 0xB3: 16, 0xB0: 17, 0xB1: 18}

// macKey maps a Windows virtual key: its key code and, for a modifier, its event flag. ok is false for keys a Mac
// doesn't have.
func macKey(k Key) (code uint16, flag uint64, ok bool) {
	code, ok = macKeyCodes[k.VK]
	return code, macModFlags[k.VK], ok
}

// macMovePoint maps a move (x, y in 0..1 of a display of pixW×pixH pixels at bounds b) to global points, through
// the pixel grid like the Windows build (x = 1 is the last pixel, not past it).
func macMovePoint(b macRect, pixW, pixH int, x, y float64) macPoint {
	pixW, pixH = max(pixW, 1), max(pixH, 1)
	px, py := math.Round(x*float64(pixW-1)), math.Round(y*float64(pixH-1))
	return macPoint{b.X + px*b.W/float64(pixW), b.Y + py*b.H/float64(pixH)}
}

// macClamp keeps p on a display: unchanged when one contains it, else the nearest point of the nearest display
// (a relative move past a screen edge stops at the edge, as with a real mouse).
func macClamp(displays []macRect, p macPoint) macPoint {
	best, dist := p, math.Inf(1)
	for _, r := range displays {
		if r.contains(p.X, p.Y) {
			return p
		}
		q := macPoint{min(max(p.X, r.X), r.X+r.W-1), min(max(p.Y, r.Y), r.Y+r.H-1)}
		if d := math.Hypot(q.X-p.X, q.Y-p.Y); d < dist {
			best, dist = q, d
		}
	}
	return best
}

// macArrow is the classic arrow pointer (X outline, . fill), tip at 0,0; 19 points tall like the Mac pointer.
var macArrow = [...]string{
	"X",
	"XX",
	"X.X",
	"X..X",
	"X...X",
	"X....X",
	"X.....X",
	"X......X",
	"X.......X",
	"X........X",
	"X.........X",
	"X......XXXXX",
	"X...X..X",
	"X..XX..X",
	"X.X  X..X",
	"XX   X..X",
	"X     X..X",
	"      X..X",
	"       XX",
}

// macDrawArrow paints the pointer into a BGRA frame with its tip at x, y, h pixels tall (nearest-neighbour scaled);
// the parts outside the frame are clipped.
func macDrawArrow(f Frame, x, y, h int) {
	if h <= 0 || !f.BGRA {
		return
	}
	rows := len(macArrow)
	w := (12*h + rows - 1) / rows
	for dy := range h {
		py := y + dy
		if py < 0 || py >= f.H {
			continue
		}
		row := macArrow[dy*rows/h]
		for dx := range w {
			px := x + dx
			sx := dx * rows / h
			if px < 0 || px >= f.W || sx >= len(row) || row[sx] == ' ' {
				continue
			}
			c := byte(0)
			if row[sx] == '.' {
				c = 0xFF
			}
			i := py*f.Stride + px*4
			if i+3 < len(f.Pix) {
				f.Pix[i], f.Pix[i+1], f.Pix[i+2], f.Pix[i+3] = c, c, c, 0xFF
			}
		}
	}
}

// frameToRGBA converts a BGRA frame (rows Stride apart) into dst, allocating dst when its size differs.
func frameToRGBA(dst []byte, f Frame) []byte {
	if len(dst) != f.W*f.H*4 {
		dst = make([]byte, f.W*f.H*4)
	}
	for y := range f.H {
		src, d := f.Pix[y*f.Stride:y*f.Stride+f.W*4], dst[y*f.W*4:(y+1)*f.W*4]
		for i := 0; i+3 < len(src); i += 4 {
			d[i], d[i+1], d[i+2], d[i+3] = src[i+2], src[i+1], src[i], 0xFF
		}
	}
	return dst
}

// macRectPixels maps a rectangle in global points (a window's frame) to the pixel desktop of layout l, at the scale
// of the display holding its centre (a window across two displays takes the one it is mostly on); empty when l has
// no display.
func macRectPixels(l macLayout, r macRect) image.Rectangle {
	i := l.display(macPoint{X: r.X + r.W/2, Y: r.Y + r.H/2})
	if i < 0 {
		return image.Rectangle{}
	}
	d, o := l.ds[i], l.o[i]
	px := func(v, origin, scale float64, base int) int { return base + int(math.Round((v-origin)*scale)) }
	return image.Rect(px(r.X, d.B.X, d.scaleX(), o.X), px(r.Y, d.B.Y, d.scaleY(), o.Y),
		px(r.X+r.W, d.B.X, d.scaleX(), o.X), px(r.Y+r.H, d.B.Y, d.scaleY(), o.Y))
}

// macClicks counts presses that belong together. macOS doesn't count posted clicks itself: an app sees a double click
// only when the second press says so (kCGMouseEventClickState), so two taps on a phone would stay two single clicks.
type macClicks struct {
	n   int // the last press's click state: 1, 2 (double click), 3 …
	btn int
	at  time.Time
	p   macPoint
}

const (
	macClickGap  = 500 * time.Millisecond // macOS's default double-click time
	macClickNear = 5                      // points the pointer may have moved between the presses
)

// down notes a press of btn at p: one more of the same series, or the first of a new one.
func (c *macClicks) down(btn int, p macPoint, now time.Time) {
	near := math.Abs(p.X-c.p.X) <= macClickNear && math.Abs(p.Y-c.p.Y) <= macClickNear
	if c.n > 0 && btn == c.btn && near && now.Sub(c.at) <= macClickGap {
		c.n++
	} else {
		c.n = 1
	}
	c.btn, c.at, c.p = btn, now, p
}
