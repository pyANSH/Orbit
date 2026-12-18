// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"image"
	"strconv"
	"strings"
)

// Screen control and clipboard sync types shared by every build (PROTOCOL 15). Implemented in
// screen_windows.go / clipwatch_windows.go; the stub returns ErrUnsupported.
//
//	Monitors() ([]Monitor, error)                    // primary first, physical pixels of the virtual desktop
//	OpenScreen(m Monitor, scale float64) (Grabber, error) // caller keeps the goroutine on one OS thread
//	SendInputEvents(m Monitor, evs []InputEvent) error    // one SendInput call; move coordinates are 0..1 of m
//	WatchClipboard(onChange func()) (stop func(), err error) // onChange runs on its own goroutine
//	ClipboardSnapshot() (text string, sensitive bool, err error)
//	HelloAvailable() bool                            // Windows Hello (or another consent verifier) is set up
//	VerifyUser(message string) (bool, error)          // Hello prompt in front of the dashboard; ErrUnsupported if n/a

// Monitor is one display; X/Y/Width/Height are physical pixels of the virtual desktop (the process is
// per-monitor DPI aware through its manifest).
type Monitor struct {
	Index         int
	X, Y          int
	Width, Height int
	Primary       bool
	// Scale is how many of the monitor's pixels make one of the system's own units (a point on a Mac, 96 dpi on
	// Windows): 2 on a Retina display, 1.5 at 150 %. 0 = not known (taken as 1).
	Scale float64
}

// LogicalScale is m.Scale, 1 when it isn't known.
func (m Monitor) LogicalScale() float64 {
	if m.Scale >= 0.25 && m.Scale <= 16 {
		return m.Scale
	}
	return 1
}

// Grabber captures one monitor, scaled. Grab returns an RGBA frame whose buffer is reused by the next Grab.
type Grabber interface {
	Grab() (*image.RGBA, error)
	Close()
}

// Frame is a captured frame as the grabber holds it: 4 bytes per pixel, rows Stride bytes apart, in B G R x
// order when BGRA (a Windows DIB) else R G B A. Pix is reused by the next grab.
type Frame struct {
	Pix    []byte
	Stride int
	W, H   int
	BGRA   bool
}

// RawGrabber is a Grabber that hands out its capture buffer without converting it, so a stream can compare
// frames and convert only the regions that changed.
type RawGrabber interface {
	GrabRaw() (Frame, error)
}

// InputEvent is one validated remote input event (POST /api/screen/input).
type InputEvent struct {
	Kind   string  // move | rel | down | up | click | scroll | wheel | text | key | keydown | keyup | vk
	X, Y   float64 // move: 0..1 of the monitor
	DX, DY int     // rel: pixels; scroll and wheel: Windows signs (dy > 0 = wheel up, dx > 0 = right), see WheelKinds
	Button string  // left | right | middle
	Count  int     // click: 1 or 2
	Text   string  // text: typed as Unicode
	Keys   []Key   // key: pressed in order, released in reverse; keydown: pressed in order; keyup: released in reverse
	Scan   uint16  // vk: the key's scan code (Keys holds its one virtual key)
	Up     bool    // vk: released
}

// WheelKinds: "scroll" counts whole wheel notches; "wheel" counts 1/FineWheelPerNotch of a notch (smooth scrolling,
// only where FineWheelPerNotch > 0).
const WheelKinds = "scroll | wheel"

// CursorHider is a Grabber that can leave the pointer out of its frames (a controlling viewer shows its own).
type CursorHider interface {
	HideCursor(hide bool)
}

// Key is a Windows virtual-key code; Ext marks keys that need KEYEVENTF_EXTENDEDKEY.
type Key struct {
	VK  uint16
	Ext bool
}

var namedKeys = map[string]Key{
	"enter": {0x0D, false}, "return": {0x0D, false}, "backspace": {0x08, false}, "esc": {0x1B, false},
	"escape": {0x1B, false}, "tab": {0x09, false}, "space": {0x20, false}, "delete": {0x2E, true}, "del": {0x2E, true},
	"insert": {0x2D, true}, "ins": {0x2D, true}, "home": {0x24, true}, "end": {0x23, true}, "pageup": {0x21, true},
	"pgup": {0x21, true}, "pagedown": {0x22, true}, "pgdn": {0x22, true}, "up": {0x26, true}, "down": {0x28, true},
	"left": {0x25, true}, "right": {0x27, true}, "win": {0x5B, true}, "meta": {0x5B, true}, "super": {0x5B, true},
	"cmd": {0x5B, true}, "ctrl": {0x11, false}, "control": {0x11, false}, "alt": {0x12, false}, "shift": {0x10, false},
	"capslock": {0x14, false}, "printscreen": {0x2C, true}, "prtsc": {0x2C, true}, "menu": {0x5D, true},
	"apps": {0x5D, true}, "volumeup": {0xAF, true}, "volumedown": {0xAE, true}, "mute": {0xAD, true},
	"playpause": {0xB3, true}, "next": {0xB0, true}, "previous": {0xB1, true}, "prev": {0xB1, true},
	// The OEM keys below are layout independent (",", ".", "-", "=" on every layout).
	"comma": {0xBC, false}, ",": {0xBC, false}, "period": {0xBE, false}, ".": {0xBE, false},
	"minus": {0xBD, false}, "-": {0xBD, false}, "plus": {0xBB, false}, "equal": {0xBB, false}, "=": {0xBB, false},
	// US-layout OEM keys, for editor shortcuts (Ctrl+/, Ctrl+`, Ctrl+[, …).
	"backquote": {0xC0, false}, "`": {0xC0, false}, "slash": {0xBF, false}, "/": {0xBF, false},
	"backslash": {0xDC, false}, "\\": {0xDC, false}, "bracketleft": {0xDB, false}, "[": {0xDB, false},
	"bracketright": {0xDD, false}, "]": {0xDD, false}, "semicolon": {0xBA, false}, ";": {0xBA, false},
	"quote": {0xDE, false}, "'": {0xDE, false},
}

// ParseKeys turns "enter", "ctrl+c", "alt+tab", "ctrl+shift+esc", "f5" or "win+d" into virtual keys.
func ParseKeys(s string) ([]Key, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	parts := strings.Split(s, "+")
	if s == "" || len(parts) > 5 {
		return nil, fmt.Errorf("unknown key %q", s)
	}
	out := make([]Key, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		k, ok := namedKeys[p]
		switch {
		case ok:
		case len(p) == 1 && p[0] >= 'a' && p[0] <= 'z':
			k = Key{VK: uint16(p[0] - 'a' + 'A')}
		case len(p) == 1 && p[0] >= '0' && p[0] <= '9':
			k = Key{VK: uint16(p[0])}
		case len(p) >= 2 && p[0] == 'f':
			n, err := strconv.Atoi(p[1:])
			if err != nil || n < 1 || n > 24 {
				return nil, fmt.Errorf("unknown key %q", s)
			}
			k = Key{VK: uint16(0x70 + n - 1)}
		default:
			return nil, fmt.Errorf("unknown key %q", s)
		}
		out = append(out, k)
	}
	return out, nil
}
