// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"encoding/binary"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/sharemouse"
)

// The key table: what a Windows low-level hook reports for the same physical key.
func TestLxKeyTable(t *testing.T) {
	want := []struct {
		code uint16
		name string
		k    sharemouse.Key
	}{
		{16, "Q (by position)", sharemouse.Key{VK: 'Q', Scan: 16}},
		{30, "A", sharemouse.Key{VK: 'A', Scan: 30}},
		{44, "Z", sharemouse.Key{VK: 'Z', Scan: 44}},
		{50, "M", sharemouse.Key{VK: 'M', Scan: 50}},
		{2, "1", sharemouse.Key{VK: '1', Scan: 2}},
		{11, "0", sharemouse.Key{VK: '0', Scan: 11}},
		{12, "-", sharemouse.Key{VK: 0xBD, Scan: 12}},
		{13, "=", sharemouse.Key{VK: 0xBB, Scan: 13}},
		{26, "[", sharemouse.Key{VK: 0xDB, Scan: 26}},
		{27, "]", sharemouse.Key{VK: 0xDD, Scan: 27}},
		{39, ";", sharemouse.Key{VK: 0xBA, Scan: 39}},
		{40, "'", sharemouse.Key{VK: 0xDE, Scan: 40}},
		{41, "`", sharemouse.Key{VK: 0xC0, Scan: 41}},
		{43, `\`, sharemouse.Key{VK: 0xDC, Scan: 43}},
		{51, ",", sharemouse.Key{VK: 0xBC, Scan: 51}},
		{52, ".", sharemouse.Key{VK: 0xBE, Scan: 52}},
		{53, "/", sharemouse.Key{VK: 0xBF, Scan: 53}},
		{86, "ISO extra key", sharemouse.Key{VK: 0xE2, Scan: 86}},
		{42, "Left Shift", sharemouse.Key{VK: 0xA0, Scan: 42}},
		{54, "Right Shift", sharemouse.Key{VK: 0xA1, Scan: 54}},
		{29, "Left Ctrl", sharemouse.Key{VK: sharemouse.VKLControl, Scan: 29}},
		{97, "Right Ctrl", sharemouse.Key{VK: sharemouse.VKRControl, Scan: 0x1D, Ext: true}},
		{56, "Left Alt", sharemouse.Key{VK: sharemouse.VKLMenu, Scan: 56}},
		{100, "Right Alt", sharemouse.Key{VK: sharemouse.VKRMenu, Scan: 0x38, Ext: true}},
		{125, "Left Super = Left Windows", sharemouse.Key{VK: 0x5B, Scan: 0x5B, Ext: true}},
		{126, "Right Super = Right Windows", sharemouse.Key{VK: 0x5C, Scan: 0x5C, Ext: true}},
		{127, "Menu", sharemouse.Key{VK: 0x5D, Scan: 0x5D, Ext: true}},
		{103, "Up", sharemouse.Key{VK: 0x26, Scan: 0x48, Ext: true}},
		{105, "Left", sharemouse.Key{VK: 0x25, Scan: 0x4B, Ext: true}},
		{106, "Right", sharemouse.Key{VK: 0x27, Scan: 0x4D, Ext: true}},
		{108, "Down", sharemouse.Key{VK: 0x28, Scan: 0x50, Ext: true}},
		{102, "Home", sharemouse.Key{VK: 0x24, Scan: 0x47, Ext: true}},
		{107, "End", sharemouse.Key{VK: 0x23, Scan: 0x4F, Ext: true}},
		{104, "Page Up", sharemouse.Key{VK: 0x21, Scan: 0x49, Ext: true}},
		{109, "Page Down", sharemouse.Key{VK: 0x22, Scan: 0x51, Ext: true}},
		{110, "Insert", sharemouse.Key{VK: 0x2D, Scan: 0x52, Ext: true}},
		{111, "Delete", sharemouse.Key{VK: 0x2E, Scan: 0x53, Ext: true}},
		{14, "Backspace", sharemouse.Key{VK: 0x08, Scan: 14}},
		{28, "Enter", sharemouse.Key{VK: 0x0D, Scan: 28}},
		{96, "Numpad Enter", sharemouse.Key{VK: 0x0D, Scan: 0x1C, Ext: true}},
		{1, "Esc", sharemouse.Key{VK: sharemouse.VKEscape, Scan: 1}},
		{15, "Tab", sharemouse.Key{VK: 0x09, Scan: 15}},
		{57, "Space", sharemouse.Key{VK: 0x20, Scan: 57}},
		{58, "Caps Lock", sharemouse.Key{VK: 0x14, Scan: 58}},
		{59, "F1", sharemouse.Key{VK: 0x70, Scan: 59}},
		{68, "F10", sharemouse.Key{VK: 0x79, Scan: 68}},
		{87, "F11", sharemouse.Key{VK: 0x7A, Scan: 87}},
		{88, "F12", sharemouse.Key{VK: 0x7B, Scan: 88}},
		{69, "Num Lock", sharemouse.Key{VK: 0x90, Scan: 0x45, Ext: true}},
		{119, "Pause", sharemouse.Key{VK: 0x13, Scan: 0x45}},
		{99, "Print Screen", sharemouse.Key{VK: 0x2C, Scan: 0x37, Ext: true}},
		{71, "Numpad 7", sharemouse.Key{VK: 0x67, Scan: 71}},
		{98, "Numpad /", sharemouse.Key{VK: 0x6F, Scan: 0x35, Ext: true}},
	}
	for _, w := range want {
		k, ok := lxKey(w.code)
		if !ok || k != w.k {
			t.Errorf("%s (%d): %+v %v, want %+v", w.name, w.code, k, ok, w.k)
		}
	}
	if _, ok := lxKey(0x110); ok {
		t.Error("BTN_LEFT is a key")
	}
	// Every key comes back to the same evdev code through the receiving side's table (a Linux PC that gets these
	// keys from another Linux PC presses the same key), and the main block's scan code is the evdev code.
	for c, k := range lxKeyTable {
		back, ok := evdevKeyScan(Key{VK: k.VK, Ext: k.Ext}, k.Scan)
		if !ok || back != c {
			t.Errorf("evdev %d → %+v → evdev %d %v", c, k, back, ok)
		}
		if c <= 88 && k.Scan != c {
			t.Errorf("evdev %d: scan %#x", c, k.Scan)
		}
		if k.VK == 0 || k.VK > 255 {
			t.Errorf("evdev %d: vk %#x", c, k.VK)
		}
	}
	// And a phone gets a key for the common ones.
	for _, c := range []uint16{1, 14, 15, 28, 29, 42, 56, 57, 58, 103, 105, 125} {
		k, _ := lxKey(c)
		if sharemouse.AndroidKey(k) == 0 {
			t.Errorf("evdev %d: no Android key", c)
		}
	}
}

func rec(size int, typ, code uint16, value int32) []byte {
	b := make([]byte, size)
	binary.NativeEndian.PutUint16(b[size-8:], typ)
	binary.NativeEndian.PutUint16(b[size-6:], code)
	binary.NativeEndian.PutUint32(b[size-4:], uint32(value))
	return b
}

func TestLxParse(t *testing.T) {
	if lxEventSize != 24 && lxEventSize != 16 {
		t.Fatalf("event size %d", lxEventSize)
	}
	for _, size := range []int{24, 16} {
		var buf []byte
		buf = append(buf, rec(size, lxEvRel, lxRelX, -3)...)
		buf = append(buf, rec(size, lxEvKey, lxBtnLeft, 1)...)
		buf = append(buf, rec(size, lxEvSyn, lxSynReport, 0)...)
		buf = append(buf, 1, 2, 3) // a partial record
		got := lxParse(buf, size, nil)
		want := []lxEvent{{lxEvRel, lxRelX, -3}, {lxEvKey, lxBtnLeft, 1}, {lxEvSyn, lxSynReport, 0}}
		if !slices.Equal(got, want) {
			t.Fatalf("size %d: %+v", size, got)
		}
	}
}

func feedAll(p *lxPointer, now time.Time, evs ...lxEvent) []sharemouse.Event {
	var out []sharemouse.Event
	for _, e := range evs {
		out = p.feed(e, now, out)
	}
	return out
}

var syn = lxEvent{lxEvSyn, lxSynReport, 0}

func TestLxPointerMouse(t *testing.T) {
	p := newLxPointer(0, 0)
	now := time.Now()
	got := feedAll(p, now,
		lxEvent{lxEvRel, lxRelX, 3}, lxEvent{lxEvRel, lxRelY, -2}, lxEvent{lxEvRel, lxRelX, 4},
		lxEvent{lxEvKey, lxBtnLeft, 1}, lxEvent{lxEvRel, lxRelWheel, 1}, syn,
		lxEvent{lxEvKey, lxBtnLeft, 2},                                                                     // autorepeat: nothing
		lxEvent{lxEvKey, lxBtnRight, 1}, lxEvent{lxEvKey, lxBtnMiddle, 0}, lxEvent{lxEvKey, 0x113, 1}, syn, // side button: nothing
		lxEvent{lxEvRel, lxRelHWheel, -1}, syn,
	)
	want := []sharemouse.Event{
		{Kind: sharemouse.EvMove, DX: 7, DY: -2},
		{Kind: sharemouse.EvButton, B: 1},
		{Kind: sharemouse.EvWheel, WY: 1},
		{Kind: sharemouse.EvButton, B: 2},
		{Kind: sharemouse.EvButton, B: 4, Up: true},
		{Kind: sharemouse.EvWheel, WX: -1},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
	// Hi-res wheel: the low-res duplicates are ignored once hi-res was seen; quarter notches add up.
	got = feedAll(p, now, lxEvent{lxEvRel, lxRelWheelHiRes, 30}, syn, lxEvent{lxEvRel, lxRelWheelHiRes, 90},
		lxEvent{lxEvRel, lxRelWheel, 1}, syn)
	if len(got) != 2 || got[0].WY != 0.25 || got[1].WY != 0.75 {
		t.Fatalf("hi-res %+v", got)
	}
	// SYN_DROPPED: the frame in progress and everything up to the next report are dropped.
	got = feedAll(p, now, lxEvent{lxEvRel, lxRelX, 50}, lxEvent{lxEvSyn, lxSynDropped, 0}, lxEvent{lxEvRel, lxRelX, 9}, syn,
		lxEvent{lxEvRel, lxRelX, 1}, syn)
	if len(got) != 1 || got[0] != (sharemouse.Event{Kind: sharemouse.EvMove, DX: 1}) {
		t.Fatalf("dropped %+v", got)
	}
}

func TestLxPointerTouchpad(t *testing.T) {
	p := newLxPointer(10, 10) // 10 units per mm
	t0 := time.Now()
	touch := func(fingers int, down bool) []lxEvent {
		tool := map[int]uint16{1: lxBtnToolFin, 2: lxBtnToolDbl, 3: lxBtnToolTrip}[fingers]
		v := int32(0)
		if down {
			v = 1
		}
		return []lxEvent{{lxEvKey, lxBtnTouch, v}, {lxEvKey, tool, v}}
	}
	at := func(x, y int32) []lxEvent { return []lxEvent{{lxEvAbs, lxAbsX, x}, {lxEvAbs, lxAbsY, y}, syn} }
	var evs []lxEvent
	evs = append(evs, touch(1, true)...)
	evs = append(evs, at(100, 100)...) // first position: no move
	evs = append(evs, at(110, 105)...) // 1 mm right, 0.5 mm down
	evs = append(evs, at(130, 105)...) // 2 mm right
	got := feedAll(p, t0, evs...)
	px := 0
	py := 0
	for _, e := range got {
		if e.Kind != sharemouse.EvMove {
			t.Fatalf("not a move: %+v", e)
		}
		px += e.DX
		py += e.DY
	}
	if px != int(3*lxPadPxPerMM) || py != int(0.5*lxPadPxPerMM) {
		t.Fatalf("moved %d, %d", px, py)
	}
	// Lifted after moving: no tap.
	evs = append(touch(1, false), syn)
	if got := feedAll(p, t0.Add(time.Second), evs...); len(got) != 0 {
		t.Fatalf("lift %+v", got)
	}

	// Two fingers: a scroll, natural (moving down pulls the content down: wheel up).
	p = newLxPointer(10, 10)
	evs = append(touch(2, true), at(200, 200)...)
	evs = append(evs, at(200, 250)...) // 5 mm down
	evs = append(evs, at(150, 250)...) // 5 mm left
	got = feedAll(p, t0, evs...)
	var wx, wy float64
	for _, e := range got {
		if e.Kind != sharemouse.EvWheel {
			t.Fatalf("not a wheel: %+v", e)
		}
		wx += e.WX
		wy += e.WY
	}
	if wy != 50.0/10/lxPadMMNotch || wx != 50.0/10/lxPadMMNotch {
		t.Fatalf("scroll %v, %v", wx, wy)
	}

	// Taps: one finger = left click, two = right click; a long touch isn't one.
	tap := func(fingers int, hold time.Duration) []sharemouse.Event {
		p := newLxPointer(10, 10)
		evs := append(touch(fingers, true), at(300, 300)...)
		out := feedAll(p, t0, evs...)
		return append(out, feedAll(p, t0.Add(hold), append(touch(fingers, false), syn)...)...)
	}
	if got := tap(1, 100*time.Millisecond); !slices.Equal(got, []sharemouse.Event{{Kind: sharemouse.EvButton, B: 1}, {Kind: sharemouse.EvButton, B: 1, Up: true}}) {
		t.Fatalf("tap %+v", got)
	}
	if got := tap(2, 100*time.Millisecond); !slices.Equal(got, []sharemouse.Event{{Kind: sharemouse.EvButton, B: 2}, {Kind: sharemouse.EvButton, B: 2, Up: true}}) {
		t.Fatalf("two-finger tap %+v", got)
	}
	if got := tap(1, 400*time.Millisecond); len(got) != 0 {
		t.Fatalf("long touch %+v", got)
	}

	// A clickpad click with two fingers is the right button, down and up alike; no tap on top of it.
	p = newLxPointer(10, 10)
	evs = append(touch(2, true), at(300, 300)...)
	evs = append(evs, lxEvent{lxEvKey, lxBtnLeft, 1}, syn, lxEvent{lxEvKey, lxBtnLeft, 0}, syn)
	evs = append(evs, touch(2, false)...)
	evs = append(evs, syn)
	if got := feedAll(p, t0, evs...); !slices.Equal(got, []sharemouse.Event{{Kind: sharemouse.EvButton, B: 2}, {Kind: sharemouse.EvButton, B: 2, Up: true}}) {
		t.Fatalf("clickpad %+v", got)
	}
}

func TestLxKeyboardJump(t *testing.T) {
	key := func(c uint16, v int32) lxEvent { return lxEvent{lxEvKey, c, v} }
	var k lxKeyboard
	seq := func(evs ...lxEvent) []string {
		var out []string
		for _, e := range evs {
			if s := k.jump(e); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	if got := seq(key(lxKeyLeftCtrl, 1), key(lxKeyLeftAlt, 1), key(lxKeyRight, 1), key(lxKeyRight, 2), key(lxKeyRight, 0)); !slices.Equal(got, []string{"right"}) {
		t.Fatalf("ctrl+alt+right %v", got)
	}
	if got := seq(key(lxKeyLeft, 1), key(lxKeyLeft, 0), key(lxKeyUp, 1), key(lxKeyUp, 0), key(lxKeyDown, 1), key(lxKeyDown, 0)); !slices.Equal(got, []string{"left", "top", "bottom"}) {
		t.Fatalf("held ctrl+alt, three arrows %v", got)
	}
	seq(key(lxKeyLeftCtrl, 0), key(lxKeyLeftAlt, 0))
	if !k.idle() {
		t.Fatal("not idle")
	}
	// Alt first, the right-hand ones: the same.
	if got := seq(key(lxKeyRightAlt, 1), key(lxKeyRightCtrl, 1), key(lxKeyLeft, 1)); !slices.Equal(got, []string{"left"}) {
		t.Fatalf("right-hand %v", got)
	}
	// With Shift or Super: the desktop's own shortcuts, not a jump.
	if got := seq(key(lxKeyLeft, 0), key(lxKeyLeftShift, 1), key(lxKeyLeft, 1)); len(got) != 0 {
		t.Fatalf("with shift %v", got)
	}
	if got := seq(key(lxKeyLeftShift, 0), key(lxKeyLeft, 0), key(lxKeyLeftMeta, 1), key(lxKeyUp, 1)); len(got) != 0 {
		t.Fatalf("with super %v", got)
	}
	// Ctrl alone, Alt alone, a letter: nothing.
	k = lxKeyboard{}
	if got := seq(key(lxKeyLeftCtrl, 1), key(lxKeyRight, 1), key(lxKeyRight, 0), key(30, 1)); len(got) != 0 {
		t.Fatalf("ctrl only %v", got)
	}
	// load: a state read from the device.
	bits := make([]byte, lxKeyMax/8+1)
	bits[lxKeyLeftAlt/8] |= 1 << (lxKeyLeftAlt % 8)
	k.load(bits)
	if k.idle() || !k.has(lxKeyLeftAlt) || k.has(lxKeyLeftCtrl) {
		t.Fatal("load")
	}
}

func setBits(n ...int) []byte {
	b := make([]byte, lxKeyMax/8+1)
	for _, i := range n {
		b[i/8] |= 1 << (i % 8)
	}
	return b
}

func TestLxKind(t *testing.T) {
	ev := func(types ...int) []byte { return setBits(types...)[:4] }
	cases := []struct {
		name          string
		c             lxCaps
		kb, mouse, tp bool
	}{
		{"keyboard", lxCaps{Name: "AT Translated Set 2 keyboard", Ev: ev(lxEvKey), Key: setBits(1, 28, 30, 44, 57)}, true, false, false},
		{"power button", lxCaps{Name: "Power Button", Ev: ev(lxEvKey), Key: setBits(116)}, false, false, false},
		{"mouse", lxCaps{Name: "Logitech USB Receiver", Ev: ev(lxEvKey, lxEvRel), Key: setBits(lxBtnLeft, lxBtnRight), Rel: setBits(lxRelX, lxRelY, lxRelWheel)}, false, true, false},
		{"touchpad", lxCaps{Name: "SYNA2393:00 Touchpad", Ev: ev(lxEvKey, lxEvAbs), Key: setBits(lxBtnLeft, lxBtnToolFin, lxBtnTouch), Abs: setBits(lxAbsX, lxAbsY)}, false, false, true},
		{"touchscreen", lxCaps{Name: "ELAN Touchscreen", Ev: ev(lxEvKey, lxEvAbs), Key: setBits(lxBtnToolFin, lxBtnTouch), Abs: setBits(lxAbsX, lxAbsY), P: setBits(lxPropDir)}, false, false, false},
		{"tablet", lxCaps{Name: "Wacom", Ev: ev(lxEvKey, lxEvAbs), Key: setBits(lxBtnToolPen, lxBtnToolFin, lxBtnTouch), Abs: setBits(lxAbsX, lxAbsY)}, false, false, false},
		{"Orbithread's own virtual keyboard", lxCaps{Name: "Orbit remote keyboard", Ev: ev(lxEvKey), Key: setBits(1, 28, 30, 44, 57)}, false, false, false},
		{"keyboard with a pointing stick", lxCaps{Name: "ThinkPad Keyboard", Ev: ev(lxEvKey, lxEvRel), Key: setBits(28, 30, 44, 57, lxBtnLeft), Rel: setBits(lxRelX, lxRelY)}, true, true, false},
	}
	for _, c := range cases {
		kb, m, tp := lxKind(c.c)
		if kb != c.kb || m != c.mouse || tp != c.tp {
			t.Errorf("%s: %v %v %v", c.name, kb, m, tp)
		}
	}
	if lxPadRes(0, 0, 3000) != 30 || lxPadRes(12, 0, 3000) != 12 {
		t.Error("pad resolution")
	}
}

func TestLxNeedsHowSupported(t *testing.T) {
	if got := lxNeeds(lxNeedState{Input: true}); got == nil || len(got) != 0 {
		t.Fatalf("ready: %+v", got)
	}
	got := lxNeeds(lxNeedState{})
	if len(got) != 1 || got[0].ID != NeedLinuxInput || got[0].Action != "copy" {
		t.Fatalf("input: %+v", got)
	}
	cmd := got[0].Command
	for _, want := range []string{`TAG+="uaccess"`, "ID_INPUT_KEYBOARD", "ID_INPUT_MOUSE", "ID_INPUT_TOUCHPAD",
		"/etc/udev/rules.d/70-orbit-input.rules", "udevadm control --reload", "udevadm trigger"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command lacks %q: %s", want, cmd)
		}
	}
	if strings.Contains(cmd, "usermod") || strings.Contains(cmd, "GROUP") || strings.Contains(cmd, "\n") {
		t.Errorf("command: %s", cmd)
	}
	if !strings.Contains(got[0].Text, "read the keyboard") {
		t.Errorf("text doesn't say what it allows: %s", got[0].Text)
	}
	got = lxNeeds(lxNeedState{Input: true, X11: true, X11Err: "the display refused Orbithread: Authorization required"})
	if len(got) != 1 || got[0].ID != NeedLinuxX11 || got[0].Command != lxXhostCommand || !strings.Contains(got[0].Text, "Authorization required") {
		t.Fatalf("x11: %+v", got)
	}
	got = lxNeeds(lxNeedState{Input: true, X11: true, NoXrandr: true, X11Err: "x"})
	if len(got) != 1 || got[0].Command != lxXrandrCommand {
		t.Fatalf("xrandr: %+v", got)
	}
	if got := lxNeeds(lxNeedState{Input: true, X11Err: "x"}); len(got) != 0 {
		t.Fatalf("x11 error outside X11: %+v", got)
	}
	for _, n := range lxNeeds(lxNeedState{X11: true, NoXrandr: true}) {
		if n.ID == "" || n.Text == "" || n.Command == "" {
			t.Errorf("incomplete %+v", n)
		}
	}
	envs := []struct {
		env  map[string]string
		how  string
		can  bool
		kind string
	}{
		{map[string]string{"XDG_SESSION_TYPE": "x11", "DISPLAY": ":0"}, ShareHowEdge, true, SessionX11},
		{map[string]string{"DISPLAY": ":1"}, ShareHowEdge, true, SessionX11},
		{map[string]string{"XDG_SESSION_TYPE": "wayland", "WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, ShareHowKeys, true, SessionWayland},
		{map[string]string{"WAYLAND_DISPLAY": "wayland-0", "DISPLAY": ":0"}, ShareHowKeys, true, SessionWayland},
		{map[string]string{}, ShareHowKeys, false, SessionNone},
	}
	for _, e := range envs {
		kind := sessionKindFrom(func(k string) string { return e.env[k] })
		if kind != e.kind || lxHow(kind) != e.how || lxSupported(kind, false) != e.can {
			t.Errorf("%v: %q %q %v", e.env, kind, lxHow(kind), lxSupported(kind, false))
		}
		if lxSupported(kind, true) {
			t.Errorf("%v: supported under WSL", e.env)
		}
	}
	if !lxIsWSL("6.18.58.1-microsoft-standard-WSL2\n") || lxIsWSL("6.8.0-49-generic") {
		t.Error("wsl")
	}
}

func TestLxIoctlNumbers(t *testing.T) {
	cases := []struct {
		name      string
		got, want uintptr
	}{
		{"EVIOCGRAB", lxEVIOCGRAB, 0x40044590},
		{"EVIOCGNAME(256)", lxEVIOCGNAME(256), 0x81004506},
		{"EVIOCGBIT(0, 4)", lxEVIOCGBIT(0, 4), 0x80044520},
		{"EVIOCGBIT(EV_KEY, 96)", lxEVIOCGBIT(lxEvKey, 96), 0x80604521},
		{"EVIOCGKEY(96)", lxEVIOCGKEY(96), 0x80604518},
		{"EVIOCGLED(8)", lxEVIOCGLED(8), 0x80084519},
		{"EVIOCGPROP(4)", lxEVIOCGPROP(4), 0x80044509},
		{"EVIOCGABS(ABS_Y)", lxEVIOCGABS(1), 0x80184541},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %#x, want %#x", c.name, c.got, c.want)
		}
	}
}
