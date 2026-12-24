// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/sharemouse"
)

func TestMacShareKeyTable(t *testing.T) {
	cases := []struct {
		name string
		code uint16
		want macVK
	}{
		// letters by position on a US layout
		{"A", 0x00, macVK{'A', 0x1E, false}}, {"S", 0x01, macVK{'S', 0x1F, false}}, {"Q", 0x0C, macVK{'Q', 0x10, false}},
		{"W", 0x0D, macVK{'W', 0x11, false}}, {"Z", 0x06, macVK{'Z', 0x2C, false}}, {"M", 0x2E, macVK{'M', 0x32, false}},
		{"C", 0x08, macVK{'C', 0x2E, false}}, {"V", 0x09, macVK{'V', 0x2F, false}}, {"X", 0x07, macVK{'X', 0x2D, false}},
		// digits
		{"1", 0x12, macVK{'1', 0x02, false}}, {"5", 0x17, macVK{'5', 0x06, false}}, {"0", 0x1D, macVK{'0', 0x0B, false}},
		// punctuation
		{"-", 0x1B, macVK{0xBD, 0x0C, false}}, {"=", 0x18, macVK{0xBB, 0x0D, false}}, {"[", 0x21, macVK{0xDB, 0x1A, false}},
		{"]", 0x1E, macVK{0xDD, 0x1B, false}}, {";", 0x29, macVK{0xBA, 0x27, false}}, {"'", 0x27, macVK{0xDE, 0x28, false}},
		{"`", 0x32, macVK{0xC0, 0x29, false}}, {"\\", 0x2A, macVK{0xDC, 0x2B, false}}, {",", 0x2B, macVK{0xBC, 0x33, false}},
		{".", 0x2F, macVK{0xBE, 0x34, false}}, {"/", 0x2C, macVK{0xBF, 0x35, false}}, {"ISO §", 0x0A, macVK{0xE2, 0x56, false}},
		// modifiers, left and right
		{"Shift", 0x38, macVK{0xA0, 0x2A, false}}, {"Right Shift", 0x3C, macVK{0xA1, 0x36, false}},
		{"Control", 0x3B, macVK{0xA2, 0x1D, false}}, {"Right Control", 0x3E, macVK{0xA3, 0x1D, true}},
		{"Option", 0x3A, macVK{0xA4, 0x38, false}}, {"Right Option", 0x3D, macVK{0xA5, 0x38, true}},
		{"Command", 0x37, macVK{0x5B, 0x5B, true}}, {"Right Command", 0x36, macVK{0x5C, 0x5C, true}},
		{"Caps Lock", 0x39, macVK{0x14, 0x3A, false}},
		// arrows and editing
		{"←", 0x7B, macVK{0x25, 0x4B, true}}, {"→", 0x7C, macVK{0x27, 0x4D, true}}, {"↑", 0x7E, macVK{0x26, 0x48, true}},
		{"↓", 0x7D, macVK{0x28, 0x50, true}}, {"Home", 0x73, macVK{0x24, 0x47, true}}, {"End", 0x77, macVK{0x23, 0x4F, true}},
		{"Page Up", 0x74, macVK{0x21, 0x49, true}}, {"Page Down", 0x79, macVK{0x22, 0x51, true}},
		{"Delete", 0x33, macVK{0x08, 0x0E, false}}, {"Forward Delete", 0x75, macVK{0x2E, 0x53, true}},
		{"Help", 0x72, macVK{0x2D, 0x52, true}},
		// function keys
		{"F1", 0x7A, macVK{0x70, 0x3B, false}}, {"F2", 0x78, macVK{0x71, 0x3C, false}}, {"F3", 0x63, macVK{0x72, 0x3D, false}},
		{"F4", 0x76, macVK{0x73, 0x3E, false}}, {"F5", 0x60, macVK{0x74, 0x3F, false}}, {"F6", 0x61, macVK{0x75, 0x40, false}},
		{"F7", 0x62, macVK{0x76, 0x41, false}}, {"F8", 0x64, macVK{0x77, 0x42, false}}, {"F9", 0x65, macVK{0x78, 0x43, false}},
		{"F10", 0x6D, macVK{0x79, 0x44, false}}, {"F11", 0x67, macVK{0x7A, 0x57, false}}, {"F12", 0x6F, macVK{0x7B, 0x58, false}},
		{"F13", 0x69, macVK{0x7C, 0x64, false}}, {"F19", 0x50, macVK{0x82, 0x6A, false}},
		// the rest
		{"Return", 0x24, macVK{0x0D, 0x1C, false}}, {"keypad Enter", 0x4C, macVK{0x0D, 0x1C, true}},
		{"Esc", 0x35, macVK{0x1B, 0x01, false}}, {"Tab", 0x30, macVK{0x09, 0x0F, false}}, {"Space", 0x31, macVK{0x20, 0x39, false}},
		{"keypad 7", 0x59, macVK{0x67, 0x47, false}}, {"keypad /", 0x4B, macVK{0x6F, 0x35, true}},
	}
	for _, c := range cases {
		k, ok := macShareKey(c.code)
		if !ok || k != (sharemouse.Key{VK: c.want.VK, Scan: c.want.Scan, Ext: c.want.Ext}) {
			t.Errorf("%s (%#x): %+v %v, want %+v", c.name, c.code, k, ok, c.want)
		}
	}
	for _, code := range []uint16{0x3F, 0x47, 0x66, 0x68, 0x5D, 0x5E, 0x5F} { // Fn, Clear, Eisu, Kana, Yen, _, JIS ,
		if _, ok := macShareKey(code); ok {
			t.Errorf("%#x is sent", code)
		}
	}
	// every key is a distinct key over there, apart from keypad = (the = key: Windows has no keypad =)
	seen := map[macVK]uint16{}
	for code, k := range macShareKeys {
		k.Scan = 0
		if prev, dup := seen[k]; dup && code != 0x51 && prev != 0x51 {
			t.Errorf("mac %#x and %#x both send VK %#x ext %v", code, prev, k.VK, k.Ext)
		}
		seen[k] = code
	}
}

// What a Mac receiving these keys (screen_darwin.go's press) makes of them: the same key again.
func TestMacShareKeysRoundTrip(t *testing.T) {
	for code, k := range macShareKeys {
		switch code {
		case 0x48, 0x49, 0x4A: // volume keys: system-defined events on a Mac (macMediaKeys)
			if _, ok := macMediaKeys[k.VK]; !ok {
				t.Errorf("%#x: VK %#x isn't a media key", code, k.VK)
			}
			continue
		case 0x51: // keypad = goes as =
			continue
		}
		got, flag, ok := macKey(Key{VK: k.VK, Ext: k.Ext})
		if !ok || k.VK == 0x0D && k.Ext {
			got, flag, ok = macKeyExtra(k.VK, k.Ext)
		}
		if !ok || got != code {
			t.Errorf("mac %#x → VK %#x ext %v → mac %#x %v", code, k.VK, k.Ext, got, ok)
		}
		if b, mod := macModifierBits[code]; mod && flag != b.any {
			t.Errorf("mac %#x: flag %#x, want %#x", code, flag, b.any)
		}
	}
}

func TestMacModifierDown(t *testing.T) {
	ctl := macFlagControl
	cases := []struct {
		name  string
		code  uint16
		flags uint64
		held  bool
		want  bool
	}{
		{"left ctrl down", 0x3B, ctl | macDevLCtrl, false, true},
		{"left ctrl up", 0x3B, 0, true, false},
		{"right ctrl down, left held", 0x3E, ctl | macDevLCtrl | macDevRCtrl, false, true},
		{"left ctrl up, right held", 0x3B, ctl | macDevRCtrl, true, false},
		{"right cmd down", 0x36, macFlagCommand | macDevRCmd, false, true},
		{"left shift down while right shift held", 0x38, macFlagShift | macDevLShift | macDevRShift, false, true},
		{"right option up", 0x3D, 0, true, false},
		{"no left/right bits: down", 0x3A, macFlagOption, false, true},
		{"no left/right bits: up while the other is held", 0x3A, macFlagOption, true, false},
		{"not a modifier", 0x00, ctl, false, false},
	}
	for _, c := range cases {
		if got := macModifierDown(c.code, c.flags, c.held); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func key(code uint16) sharemouse.Key { k, _ := macShareKey(code); return k }

// show writes what went over as text: "+A2" a key down (its virtual key), "-A2" up, "!deleteBack" an action; "*"
// marks the answer for the event macOS gave.
func show(outs []macKeyOut) string {
	var b strings.Builder
	for i, o := range outs {
		if i > 0 {
			b.WriteByte(' ')
		}
		switch {
		case o.G != "":
			b.WriteString("!" + o.G)
		case o.Up:
			fmt.Fprintf(&b, "-%02X", o.K.VK)
		default:
			fmt.Fprintf(&b, "+%02X", o.K.VK)
		}
		if o.Real {
			b.WriteByte('*')
		}
	}
	return b.String()
}

// The Mac's key codes and flags the shortcut tests press.
const (
	kCmd, kRCmd, kOpt, kShift, kCtl                  = 0x37, 0x36, 0x3A, 0x38, 0x3B
	kROpt, kE, kI                                    = 0x3D, 0x0E, 0x22
	kC, kV, kQ, kTab, kSpace, kBack, kLeft, kEsc, k4 = 0x08, 0x09, 0x0C, 0x30, 0x31, 0x33, 0x7B, 0x35, 0x15
	fCmd                                             = macFlagCommand | macDevLCmd
	fOpt                                             = macFlagOption | macDevLAlt
	fShift                                           = macFlagShift | macDevLShift
	fCtl                                             = macFlagControl | macDevLCtrl
)

type keyStep struct {
	typ   int
	code  uint16
	flags uint64
	want  string
}

func runKeys(t *testing.T, name string, s *macKeys, remap bool, steps []keyStep) {
	t.Helper()
	for i, st := range steps {
		got, known := s.event(st.typ, st.code, st.flags, remap)
		if !known || show(got) != st.want {
			t.Errorf("%s, step %d: %q (known %v), want %q", name, i, show(got), known, st.want)
		}
	}
}

func TestMacShortcutsOnWindows(t *testing.T) {
	down, up, fl := macEvKeyDown, macEvKeyUp, macEvFlagsChanged
	win := func() *macKeys { return &macKeys{remap: macRemap{windows: true}} }
	runKeys(t, "Command+C, V: Ctrl", win(), true, []keyStep{
		{fl, kCmd, fCmd, ""}, // waits for the key it is held for
		{down, kC, fCmd, "+A2 +43*"},
		{up, kC, fCmd, "-43*"},
		{down, kV, fCmd, "+56*"},
		{down, kV, fCmd, "+56*"}, // the key repeats
		{up, kV, fCmd, "-56*"},
		{fl, kCmd, 0, "-A2*"},
	})
	runKeys(t, "Option alone taps the matching Windows key on release, Command stays silent", win(), true, []keyStep{
		{fl, kOpt, fOpt, ""}, {fl, kOpt, 0, "+5B -5B*"},
		{fl, kROpt, macFlagOption | macDevRAlt, ""}, {fl, kROpt, 0, "+5C -5C*"},
		{fl, kCmd, fCmd, ""}, {fl, kCmd, 0, ""},
		{fl, kRCmd, macFlagCommand | macDevRCmd, ""}, {fl, kRCmd, 0, ""},
	})
	runKeys(t, "Option never opens Start when another modifier overlaps", win(), true, []keyStep{
		{fl, kCmd, fCmd, ""}, {fl, kOpt, fCmd | fOpt, ""}, {fl, kOpt, fCmd, ""}, {fl, kCmd, 0, ""},
		{fl, kOpt, fOpt, ""}, {fl, kCmd, fCmd | fOpt, ""}, {fl, kCmd, fOpt, ""}, {fl, kOpt, 0, ""},
		{fl, kOpt, fOpt, ""}, {fl, kROpt, fOpt | macDevRAlt, ""},
		{fl, kOpt, macFlagOption | macDevRAlt, ""}, {fl, kROpt, 0, ""},
	})
	runKeys(t, "Option while a letter is down", win(), true, []keyStep{
		{down, kE, 0, "+45*"}, {fl, kOpt, fOpt, ""}, {fl, kOpt, 0, ""}, {up, kE, 0, "-45*"},
	})
	runKeys(t, "Shift goes at once; Control alone sends nothing", win(), true, []keyStep{
		{fl, kShift, fShift, "+A0*"}, {fl, kShift, 0, "-A0*"}, {fl, kCtl, fCtl, ""}, {fl, kCtl, 0, ""},
	})
	runKeys(t, "Option sends Windows+I and Windows+Tab, including repeats and an early release", win(), true, []keyStep{
		{fl, kOpt, fOpt, ""},
		{down, kI, fOpt, "+5B +49*"}, {down, kI, fOpt, "+49*"}, {up, kI, fOpt, "-49*"},
		{down, kTab, fOpt, "+09*"}, {fl, kOpt, 0, "-5B*"}, {up, kTab, 0, "-09*"},
	})
	runKeys(t, "Control sends Alt+I, Alt+Tab and Alt+Left", win(), true, []keyStep{
		{fl, kCtl, fCtl, ""},
		{down, kI, fCtl, "+A4 +49*"}, {up, kI, fCtl, "-49*"},
		{down, kTab, fCtl, "+09*"}, {up, kTab, fCtl, "-09*"},
		{down, kLeft, fCtl, "+25*"}, {up, kLeft, fCtl, "-25*"},
		{fl, kCtl, 0, "-A4*"},
	})
	runKeys(t, "Control+Option+Esc stays Ctrl+Alt+Esc after switching apps", win(), true, []keyStep{
		{fl, kCtl, fCtl, ""},
		{down, kTab, fCtl, "+A4 +09*"},
		{up, kTab, fCtl, "-09*"},
		{fl, kOpt, fCtl | fOpt, ""},
		{down, kEsc, fCtl | fOpt, "+A2 +1B*"},
		{up, kEsc, fCtl | fOpt, "-1B*"},
		{fl, kOpt, fCtl, "-A2 -A4*"},
		{fl, kCtl, 0, ""},
	})
	const rightCtrl, rightOpt = macFlagControl | macDevRCtrl, macFlagOption | macDevRAlt
	runKeys(t, "right Control and Option send Alt and right Win, never AltGr", win(), true, []keyStep{
		{fl, macCodeRCtrl, rightCtrl, ""}, {fl, kROpt, rightCtrl | rightOpt, ""},
		{down, kE, rightCtrl | rightOpt, "+A4 +5C +45*"}, {up, kE, rightCtrl | rightOpt, "-45*"},
		{fl, macCodeRCtrl, rightOpt, "-A4*"}, {fl, kROpt, 0, "-5C*"},
	})
	runKeys(t, "Option+I changes to Command+Option+I and back", win(), true, []keyStep{
		{fl, kOpt, fOpt, ""}, {down, kI, fOpt, "+5B +49*"}, {up, kI, fOpt, "-49*"},
		{fl, kCmd, fOpt | fCmd, ""}, {down, kI, fOpt | fCmd, "-5B +A0 +A2 +49*"},
		{up, kI, fOpt | fCmd, "-49*"}, {fl, kCmd, fOpt, "-A0 -A2*"},
		{down, kI, fOpt, "+5B +49*"}, {up, kI, fOpt, "-49*"}, {fl, kOpt, 0, "-5B*"},
	})
	runKeys(t, "Command+Tab: Alt+Tab, held while Command is", win(), true, []keyStep{
		{fl, kCmd, fCmd, ""},
		{down, kTab, fCmd, "+A4 +09*"},
		{up, kTab, fCmd, "-09*"},
		{fl, kShift, fCmd | fShift, "+A0*"}, // back through the apps: Alt stays down
		{down, kTab, fCmd | fShift, "+09*"},
		{up, kTab, fCmd | fShift, "-09*"},
		{fl, kShift, fCmd, "-A0*"},
		{down, kC, fCmd, "-A4 +A2 +43*"}, // another shortcut with Command still held: Ctrl again
		{up, kC, fCmd, "-43*"},
		{fl, kCmd, 0, "-A2*"},
	})
	runKeys(t, "Command+←: Home; with Shift it selects", win(), true, []keyStep{
		{fl, kCmd, fCmd, ""},
		{down, kLeft, fCmd, "+24*"},
		{up, kLeft, fCmd, "-24*"},
		{fl, kShift, fCmd | fShift, "+A0*"},
		{down, kLeft, fCmd | fShift, "+24*"},
		{up, kLeft, fCmd | fShift, "-24*"},
		{fl, kCmd, fShift, ""},
		{fl, kShift, 0, "-A0*"},
	})
	runKeys(t, "Option+Left and Option+Delete keep the Windows key", win(), true, []keyStep{
		{fl, kOpt, fOpt, ""}, {down, kLeft, fOpt, "+5B +25*"}, {up, kLeft, fOpt, "-25*"},
		{down, kBack, fOpt, "+08*"}, {up, kBack, fOpt, "-08*"}, {fl, kOpt, 0, "-5B*"},
	})
	runKeys(t, "Option+← and Option+Delete still act on words on non-Windows peers", &macKeys{}, true, []keyStep{
		{fl, kOpt, fOpt, ""},
		{down, kLeft, fOpt, "+A2 +25*"},
		{up, kLeft, fOpt, "-25*"},
		{down, kBack, fOpt, "+08*"},
		{up, kBack, fOpt, "-08*"},
		{fl, kOpt, 0, "-A2*"},
	})
	runKeys(t, "Command+Shift+4: the snipping overlay, once however long it is held", win(), true, []keyStep{
		{fl, kCmd, fCmd, ""},
		{fl, kShift, fCmd | fShift, "+A0*"},
		{down, k4, fCmd | fShift, "-A0 !screenClip*"},
		{down, k4, fCmd | fShift, ""}, // the key repeats
		{up, k4, fCmd | fShift, ""},
		{fl, kShift, fCmd, ""},
		{fl, kCmd, 0, ""},
	})
	runKeys(t, "Command+Space: the launcher; Command+Q: Alt+F4", win(), true, []keyStep{
		{fl, kCmd, fCmd, ""},
		{down, kSpace, fCmd, "+A4 +20*"},
		{up, kSpace, fCmd, "-20*"},
		{down, kQ, fCmd, "+73*"},
		{up, kQ, fCmd, "-73*"},
		{fl, kCmd, 0, "-A4*"},
	})
	runKeys(t, "Command+Delete: an action the PC does its own way", win(), true, []keyStep{
		{fl, kCmd, fCmd, ""},
		{down, kBack, fCmd, "!deleteBack*"},
		{up, kBack, fCmd, ""},
		{fl, kCmd, 0, ""},
	})
	runKeys(t, "Delete alone: the PC says whether it is Delete or Backspace", win(), true, []keyStep{
		{down, kBack, 0, "!delete*"},
		{down, kBack, 0, "!delete*"}, // the key repeats
		{up, kBack, 0, ""},
	})
	runKeys(t, "Shift+Delete stays Backspace", win(), true, []keyStep{
		{fl, kShift, fShift, "+A0*"},
		{down, kBack, fShift, "+08*"},
		{up, kBack, fShift, "-08*"},
		{fl, kShift, 0, "-A0*"},
	})
	runKeys(t, "Delete alone on a PC that isn't Windows: the key itself", &macKeys{}, true, []keyStep{
		{down, kBack, 0, "+08*"},
		{up, kBack, 0, "-08*"},
	})
	runKeys(t, "Command+Option+Esc: Task Manager", win(), true, []keyStep{
		{fl, kCmd, fCmd, ""},
		{fl, kOpt, fCmd | fOpt, ""},
		{down, kEsc, fCmd | fOpt, "+A0 +A2 +1B*"},
		{up, kEsc, fCmd | fOpt, "-1B*"},
		{fl, kOpt, fCmd, ""},
		{fl, kCmd, 0, "-A0 -A2*"},
	})
	runKeys(t, "the right Command key is Command: Ctrl", win(), true, []keyStep{
		{fl, kRCmd, macFlagCommand | macDevRCmd, ""},
		{down, kV, macFlagCommand | macDevRCmd, "+A2 +56*"},
		{up, kV, macFlagCommand | macDevRCmd, "-56*"},
		{fl, kRCmd, 0, "-A2*"},
	})
	runKeys(t, "keys held before the mouse left come up on the Mac", win(), true, []keyStep{
		{fl, kCmd, 0, "-5B*"}, {up, kC, 0, "-43*"},
	})
	runKeys(t, "Caps Lock toggles: a press over there", win(), true, []keyStep{
		{fl, 0x39, macFlagCapsLock, "+14* -14"}, {fl, 0x39, 0, "+14* -14"},
	})

	// A click with Command held is a click with Ctrl.
	s := win()
	runKeys(t, "Command held", s, true, []keyStep{{fl, kCmd, fCmd, ""}})
	if got := show(s.pointer(sharemouse.EvButton, 0, false)); got != "+A2" {
		t.Errorf("Command+click: %q", got)
	}
	s.pointer(sharemouse.EvButton, 0, true)
	if got := show(s.pointer(sharemouse.EvButton, 1, false)); got != "" {
		t.Errorf("a second click: %q", got)
	}
	runKeys(t, "Command let go", s, true, []keyStep{{fl, kCmd, 0, "-A2*"}})
	runKeys(t, "Option pressed during a right drag", s, true, []keyStep{
		{fl, kOpt, fOpt, ""}, {fl, kOpt, 0, ""},
	})
	s.pointer(sharemouse.EvButton, 1, true)
	runKeys(t, "Option after the drag", s, true, []keyStep{{fl, kOpt, fOpt, ""}, {fl, kOpt, 0, "+5B -5B*"}})
	for _, c := range []struct {
		code           uint16
		flags          uint64
		press, release string
	}{{kOpt, fOpt, "+5B", "-5B*"}, {kCtl, fCtl, "+A4", "-A4*"}} {
		s.event(fl, c.code, c.flags, true)
		if got := show(s.pointer(sharemouse.EvButton, 0, false)); got != c.press {
			t.Errorf("modified click sent %q, want %q", got, c.press)
		}
		s.pointer(sharemouse.EvButton, 0, true)
		runKeys(t, "after a click", s, true, []keyStep{{fl, c.code, 0, c.release}})
		s.event(fl, c.code, c.flags, true)
		if got := show(s.pointer(sharemouse.EvWheel, 0, false)); got != "" {
			t.Errorf("scroll sent %q", got)
		}
		runKeys(t, "after a scroll", s, true, []keyStep{{fl, c.code, 0, ""}})
	}

	s.event(fl, kOpt, fOpt, true)
	s.event(fl, 0x3F, fOpt|macFlagFn, true)
	s.event(fl, 0x3F, fOpt, true)
	runKeys(t, "Fn cancels the tap", s, true, []keyStep{{fl, kOpt, 0, ""}})
	s.event(fl, kOpt, fOpt, true)
	s.reset()
	runKeys(t, "capture ended during the tap", s, true, []keyStep{{fl, kOpt, 0, "-A4*"}})

	pc := &shareKeys{ctrlForCmd: true, windows: true}
	phone := &shareKeys{ctrlForCmd: true}
	s.setTarget(pc)
	s.event(fl, kOpt, fOpt, true)
	s.setTarget(phone)
	runKeys(t, "pointer crossed to a phone during a tap", s, true, []keyStep{
		{fl, kOpt, 0, ""}, {fl, kOpt, fOpt, ""}, {fl, kOpt, 0, ""},
		{fl, kOpt, fOpt, ""}, {down, kTab, fOpt, "+A4 +09*"}, {up, kTab, fOpt, "-09*"},
	})
	if got := show(s.setTarget(pc)); got != "-A4" {
		t.Errorf("leaving the phone released %q, want Alt up", got)
	}
	runKeys(t, "back on Windows", s, true, []keyStep{
		{down, kTab, fOpt, "+5B +09*"}, {up, kTab, fOpt, "-09*"}, {fl, kOpt, 0, "-5B*"},
	})

	// Not a Windows PC: its own shortcuts aren't sent, the ones every system shares are.
	other := &macKeys{}
	runKeys(t, "on Linux or a phone", other, true, []keyStep{
		{fl, kCmd, fCmd, ""}, {fl, kCmd, 0, ""},
		{fl, kCtl, fCtl, ""}, {down, kE, fCtl, "+5B +45*"}, {up, kE, fCtl, "-45*"},
		{down, kTab, fCtl, "-5B +A2 +09*"}, {up, kTab, fCtl, "-09*"}, {fl, kCtl, 0, "-A2*"},
		{fl, kCmd, fCmd, ""},
		{fl, kShift, fCmd | fShift, "+A0*"},
		{down, k4, fCmd | fShift, "+A2 +34*"},
		{up, k4, fCmd | fShift, "-34*"},
		{fl, kShift, fCmd, "-A0*"},
		{down, kTab, fCmd, "-A2 +A4 +09*"},
		{up, kTab, fCmd, "-09*"},
		{fl, kCmd, 0, "-A4*"},
	})

	// Another Mac takes every key as it is.
	runKeys(t, "to another Mac", &macKeys{}, false, []keyStep{
		{fl, kOpt, fOpt, "+A4*"}, {fl, kOpt, 0, "-A4*"},
		{fl, kCtl, fCtl, "+A2*"}, {fl, kCtl, 0, "-A2*"},
		{fl, kCmd, fCmd, "+5B*"},
		{down, kC, fCmd, "+43*"},
		{fl, kRCmd, fCmd | macDevRCmd, "+5C*"},
		{fl, kCmd, macFlagCommand | macDevRCmd, "-5B*"},
	})

	var none macKeys
	if out, known := none.event(fl, 0x3F, macFlagFn, true); known || out != nil {
		t.Errorf("Fn: %+v %v", out, known)
	}
	for i, m := range macRules { // every key a rule presses exists
		if m.act == "" && macWinKeys[m.key].VK == 0 || m.act != "" && m.key != 0 {
			t.Errorf("rule %d (%+v): no key to press", i, m)
		}
	}
}

// A thumbnail and its close button both need a normal left click before Alt comes up.
func TestMacSwitcherClick(t *testing.T) {
	now := time.Unix(100, 0)
	f := &sharemouse.HookFilter{Q: sharemouse.NewQueue()}
	f.Reset(false, false, now)
	s := macKeys{remap: macRemap{windows: true}}
	send := func(typ int, code uint16, flags uint64) {
		out, known := s.event(typ, code, flags, true)
		if !known || len(out) != 0 && !macFeedKeys(f, out, now) {
			t.Fatalf("key %x fell through to the Mac", code)
		}
	}
	send(macEvFlagsChanged, kCmd, fCmd)
	send(macEvKeyDown, kTab, fCmd)
	send(macEvKeyUp, kTab, fCmd)
	for _, up := range []bool{false, true} {
		mods := s.pointer(sharemouse.EvButton, 0, up)
		if len(mods) != 0 {
			t.Errorf("the click changed modifiers before the hook filter: %s", show(mods))
		}
		macFeedKeys(f, mods, now)
		if !f.Mouse(sharemouse.Event{Kind: sharemouse.EvButton, B: 1, Up: up}, false, now) {
			t.Fatal("click fell through to the Mac")
		}
	}
	send(macEvFlagsChanged, kCmd, 0)
	want := []sharemouse.Event{
		{Kind: sharemouse.EvKey, K: key(kOpt)},
		{Kind: sharemouse.EvKey, K: key(kTab)},
		{Kind: sharemouse.EvKey, K: key(kTab), Up: true},
		{Kind: sharemouse.EvButton, B: 1},
		{Kind: sharemouse.EvButton, B: 1, Up: true},
		{Kind: sharemouse.EvKey, K: key(kOpt), Up: true},
	}
	got, over := f.Q.Take(nil, now)
	if over || !slices.Equal(got, want) {
		t.Fatalf("expected Alt held through the click, queued %+v", got)
	}
	send(macEvFlagsChanged, kCtl, fCtl)
	send(macEvFlagsChanged, kOpt, fCtl|fOpt)
	send(macEvKeyDown, kEsc, fCtl|fOpt)
	if f.ChordAt().IsZero() {
		t.Fatal("Control+Option+Esc stopped working after the switcher click")
	}
}

func TestMacSwitcherClickModifiers(t *testing.T) {
	const down, up, fl = macEvKeyDown, macEvKeyUp, macEvFlagsChanged
	click := func(s *macKeys, want string) {
		t.Helper()
		if got := show(s.pointer(sharemouse.EvButton, 0, false)); got != want {
			t.Errorf("left down sent %q, want %q", got, want)
		}
		if got := show(s.pointer(sharemouse.EvButton, 0, true)); got != "" {
			t.Errorf("left up sent %q", got)
		}
	}
	for _, c := range []struct {
		code           uint16
		flag           uint64
		press, release string
	}{
		{kCmd, fCmd, "+A4 +09*", "-A4*"},
		{kCtl, fCtl, "+A4 +09*", "-A4*"},
		{kOpt, fOpt, "+5B +09*", "-5B*"},
	} {
		s := &macKeys{remap: macRemap{windows: true}}
		runKeys(t, "switch backwards", s, true, []keyStep{
			{fl, c.code, c.flag, ""}, {fl, kShift, c.flag | fShift, "+A0*"},
			{down, kTab, c.flag | fShift, c.press}, {up, kTab, c.flag | fShift, "-09*"},
			{fl, kShift, c.flag, "-A0*"},
		})
		click(s, "") // close one thumbnail
		click(s, "") // close another
		runKeys(t, "Tab again, repeat, release", s, true, []keyStep{
			{down, kTab, c.flag, "+09*"}, {down, kTab, c.flag, "+09*"}, {up, kTab, c.flag, "-09*"},
			{fl, c.code, 0, c.release},
		})
	}

	s := &macKeys{}
	s.setTarget(&shareKeys{windows: true})
	tab := []keyStep{{fl, kCmd, fCmd, ""}, {down, kTab, fCmd, "+A4 +09*"}, {up, kTab, fCmd, "-09*"}}
	runKeys(t, "Command+Tab", s, true, tab)
	click(s, "")
	runKeys(t, "a new Command shortcut takes over", s, true, []keyStep{
		{down, kQ, fCmd, "+73*"}, {up, kQ, fCmd, "-73*"},
	})
	click(s, "-A4 +A2") // Command+Q also uses Alt, but a click after it is a normal Command+click
	runKeys(t, "release and press Command again", s, true, []keyStep{{fl, kCmd, 0, "-A2*"}, {fl, kCmd, fCmd, ""}})
	click(s, "+A2")
	runKeys(t, "release Command", s, true, []keyStep{{fl, kCmd, 0, "-A2*"}})

	runKeys(t, "Command+Tab before changing device", s, true, tab)
	if got := show(s.setTarget(&shareKeys{ctrlForCmd: true})); got != "-A4" {
		t.Errorf("leaving Windows sent %q, want Alt up", got)
	}
	click(s, "+A2")
	runKeys(t, "release on new device", s, true, []keyStep{{fl, kCmd, 0, "-A2*"}})
}

// The whole key path of the event tap: macOS events through macKeys and the real HookFilter into the queue.
func TestMacKeysThroughTheFilter(t *testing.T) {
	q := sharemouse.NewQueue()
	f := &sharemouse.HookFilter{Q: q}
	now := time.Unix(100, 0)
	f.Reset(false, false, now)
	s := macKeys{remap: macRemap{windows: true}}
	feed := func(typ int, code uint16, flags uint64) bool {
		outs, known := s.event(typ, code, flags, true)
		if !known || len(outs) == 0 {
			return true
		}
		return macFeedKeys(f, outs, now)
	}
	cmdOn := macFlagCommand | macDevLCmd
	ctlOpt := macFlagControl | macDevLCtrl | macFlagOption | macDevLAlt
	steps := []struct {
		typ     int
		code    uint16
		flags   uint64
		swallow bool
	}{
		{macEvFlagsChanged, kOpt, macFlagOption, true}, // keyboard without left/right bits
		{macEvFlagsChanged, kOpt, 0, true},
		{macEvFlagsChanged, kOpt, 0, false}, // unmatched release stays local
		{macEvFlagsChanged, 0x37, cmdOn, true},
		{macEvKeyDown, 0x08, cmdOn, true},
		{macEvKeyUp, 0x08, cmdOn, true},
		{macEvFlagsChanged, 0x37, 0, true},
		{macEvKeyUp, 0x00, 0, false}, // A held before the mouse left: comes up here
		{macEvFlagsChanged, 0x3B, macFlagControl | macDevLCtrl, true},
		{macEvFlagsChanged, 0x3A, ctlOpt, true},
		{macEvKeyDown, 0x35, ctlOpt, true}, // Control+Option+Esc
		{macEvKeyUp, 0x35, ctlOpt, true},
	}
	for i, st := range steps {
		if got := feed(st.typ, st.code, st.flags); got != st.swallow {
			t.Errorf("step %d: swallow %v", i, got)
		}
	}
	evs, over := q.Take(nil, now)
	if over {
		t.Fatal("overflow")
	}
	want := []sharemouse.Event{
		{Kind: sharemouse.EvKey, K: sharemouse.Key{VK: 0x5B, Scan: 0x5B, Ext: true}},
		{Kind: sharemouse.EvKey, K: sharemouse.Key{VK: 0x5B, Scan: 0x5B, Ext: true}, Up: true},
		{Kind: sharemouse.EvKey, K: key(0x3B)},
		{Kind: sharemouse.EvKey, K: key(0x08)},
		{Kind: sharemouse.EvKey, K: key(0x08), Up: true},
		{Kind: sharemouse.EvKey, K: key(0x3B), Up: true},
		{Kind: sharemouse.EvKey, K: key(0x3B)},
		{Kind: sharemouse.EvKey, K: key(0x3A)},
		{Kind: sharemouse.EvChord},
	}
	if len(evs) != len(want) {
		t.Fatalf("queued %+v, want %+v", evs, want)
	}
	for i := range evs {
		if evs[i] != want[i] {
			t.Errorf("event %d: %+v, want %+v", i, evs[i], want[i])
		}
	}
	if f.ChordAt().IsZero() {
		t.Error("the chord isn't pending")
	}
}

func TestShareTargetKeys(t *testing.T) {
	defer ShareTargetUnknown()
	ShareTargetUnknown()
	if !shareCtrlForCmd() || shareTargetWindows() {
		t.Error("unknown: Command should go as Ctrl, and not as Windows'")
	}
	for _, c := range []struct{ ctrl, win bool }{{true, true}, {true, false}, {false, false}} {
		ShareTargetKeys(c.ctrl, c.win)
		if shareCtrlForCmd() != c.ctrl || shareTargetWindows() != c.win {
			t.Errorf("%+v: ctrl for Command %v, Windows %v", c, shareCtrlForCmd(), shareTargetWindows())
		}
	}
}

// The phases as macOS sends them: a trackpad's fingers and their momentum are smooth scrolling, a wheel that mouse
// software marks as smooth isn't.
func TestMacScrollGesture(t *testing.T) {
	for _, c := range []struct {
		phase, momentum int64
		want            bool
	}{{1, 0, true}, {2, 0, true}, {4, 0, true}, {0, 1, true}, {0, 2, true}, {0, 3, true}, {128, 0, true}, {0, 0, false}} {
		if got := macScrollGesture(c.phase, c.momentum); got != c.want {
			t.Errorf("phase %d, momentum %d: %v", c.phase, c.momentum, got)
		}
	}
}

func TestMacDeltas(t *testing.T) {
	d := macDeltas{scale: 2}
	if x, y := d.add(1, 0.5); x != 2 || y != 1 {
		t.Errorf("Retina: %d,%d", x, y)
	}
	d = macDeltas{scale: 1.5}
	sx := 0
	for range 3 {
		x, _ := d.add(1, 0)
		sx += x
	}
	if sx != 4 || math.Abs(d.fx-0.5) > 1e-9 {
		t.Errorf("1.5: %d (carry %v)", sx, d.fx)
	}
	if x, _ := d.add(-1, 0); x != -1 { // 0.5 − 1.5 = −1
		t.Errorf("back: %d", x)
	}
	d = macDeltas{}
	if x, y := d.add(3, -2); x != 3 || y != -2 {
		t.Errorf("no scale: %d,%d", x, y)
	}
	slow := macDeltas{scale: 1}
	n := 0
	for range 10 {
		x, _ := slow.add(0.25, 0)
		n += x
	}
	if n != 2 {
		t.Errorf("slow movement lost: %d", n)
	}
}

func mrect(x, y, w, h int) macRect {
	return macRect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}
}

func TestMacPixelOrigins(t *testing.T) {
	retina := macDisp{B: mrect(0, 0, 1512, 982), PixW: 3024, PixH: 1964}
	cases := []struct {
		name string
		ds   []macDisp
		want []image.Point
	}{
		{"one Retina display", []macDisp{retina}, []image.Point{{0, 0}}},
		{"a 1x display right of a Retina one, 100 points higher", []macDisp{retina,
			{B: mrect(1512, -100, 1920, 1080), PixW: 1920, PixH: 1080}}, []image.Point{{0, 0}, {3024, -200}}},
		{"left", []macDisp{retina, {B: mrect(-1920, 0, 1920, 1080), PixW: 1920, PixH: 1080}},
			[]image.Point{{0, 0}, {-1920, 0}}},
		{"above, 200 points right", []macDisp{retina, {B: mrect(200, -1080, 1920, 1080), PixW: 1920, PixH: 1080}},
			[]image.Point{{0, 0}, {400, -1080}}},
		{"below", []macDisp{retina, {B: mrect(0, 982, 1920, 1080), PixW: 3840, PixH: 2160}},
			[]image.Point{{0, 0}, {0, 1964}}},
		{"all 1x: the points", []macDisp{{B: mrect(0, 0, 1920, 1080), PixW: 1920, PixH: 1080},
			{B: mrect(1920, 300, 1280, 1024), PixW: 1280, PixH: 1024}, {B: mrect(-1440, -900, 1440, 900), PixW: 1440, PixH: 900},
			{B: mrect(-1440, 0, 1440, 900), PixW: 1440, PixH: 900}},
			[]image.Point{{0, 0}, {1920, 300}, {-1440, -900}, {-1440, 0}}},
		{"a chain: the third against the second", []macDisp{retina,
			{B: mrect(1512, 0, 1920, 1080), PixW: 1920, PixH: 1080}, {B: mrect(3432, 0, 1000, 1000), PixW: 2000, PixH: 2000}},
			[]image.Point{{0, 0}, {3024, 0}, {4944, 0}}},
		// main 1x, B 2x on its right, C 1x below main, D 1x right of C (and below B): placed against C it would
		// overlap B, so every origin is the point origin × 2
		{"a mixed grid falls back to one scale", []macDisp{{B: mrect(0, 0, 100, 100), PixW: 100, PixH: 100},
			{B: mrect(0, 100, 100, 100), PixW: 100, PixH: 100}, {B: mrect(100, 0, 100, 100), PixW: 200, PixH: 200},
			{B: mrect(100, 100, 100, 100), PixW: 100, PixH: 100}},
			[]image.Point{{0, 0}, {0, 200}, {200, 0}, {200, 200}}},
	}
	for _, c := range cases {
		got := macPixelOrigins(c.ds)
		for i := range c.want {
			if got[i] != c.want[i] {
				t.Errorf("%s: %v, want %v", c.name, got, c.want)
				break
			}
		}
		for i := range c.ds {
			for j := i + 1; j < len(c.ds); j++ {
				ri := image.Rect(got[i].X, got[i].Y, got[i].X+c.ds[i].PixW, got[i].Y+c.ds[i].PixH)
				rj := image.Rect(got[j].X, got[j].Y, got[j].X+c.ds[j].PixW, got[j].Y+c.ds[j].PixH)
				if ri.Overlaps(rj) {
					t.Errorf("%s: %d and %d overlap", c.name, i, j)
				}
			}
		}
	}
	if len(macPixelOrigins(nil)) != 0 {
		t.Error("no displays")
	}
}

func TestMacLayoutConversions(t *testing.T) {
	l := newMacLayout([]macDisp{{B: mrect(0, 0, 1512, 982), PixW: 3024, PixH: 1964},
		{B: mrect(1512, -100, 1920, 1080), PixW: 1920, PixH: 1080}})
	for _, c := range []struct {
		pt   macPoint
		want image.Point
	}{
		{macPoint{0, 0}, image.Pt(0, 0)},
		{macPoint{100.25, 50}, image.Pt(200, 100)},
		{macPoint{1511.9, 981.9}, image.Pt(3023, 1963)},
		{macPoint{1512, -100}, image.Pt(3024, -200)},
		{macPoint{1600, 0}, image.Pt(3024+88, -200+100)},
		{macPoint{5000, 0}, image.Pt(3024+1919, -200+100)}, // off every display: clamped onto the nearest
	} {
		if got, ok := l.toPixels(c.pt); !ok || got != c.want {
			t.Errorf("%v → %v %v, want %v", c.pt, got, ok, c.want)
		}
	}
	for _, px := range []image.Point{{0, 0}, {201, 99}, {3023, 1963}, {3024, -200}, {4943, 879}, {3500, 500}} {
		pt, ok := l.toPoints(px)
		if !ok {
			t.Fatalf("%v: no point", px)
		}
		if back, _ := l.toPixels(pt); back != px {
			t.Errorf("%v → %v → %v", px, pt, back)
		}
	}
	if s := l.scaleAt(macPoint{10, 10}); s != 2 {
		t.Errorf("Retina scale %v", s)
	}
	if s := l.scaleAt(macPoint{2000, 10}); s != 1 {
		t.Errorf("1x scale %v", s)
	}
	// the park point of the server (in from the main display's bottom-right) is on the Retina display
	park, _ := sharemouse.Park([]sharemouse.Screen{{Index: 0, W: 3024, H: 1964, Primary: true}})
	if pt, _ := l.toPoints(image.Pt(park.X, park.Y)); !l.ds[0].B.contains(pt.X, pt.Y) {
		t.Errorf("park %v → %v", park, pt)
	}
}

func TestMacShareNeeds(t *testing.T) {
	if n := macShareNeeds(true, true, false, false); n == nil || len(n) != 0 {
		t.Errorf("all allowed: %#v (want an empty array)", n)
	}
	n := macShareNeeds(false, false, false, false)
	if len(n) != 2 || n[0].ID != NeedMacAccessibility || n[1].ID != NeedMacInputMonitoring {
		t.Fatalf("%+v", n)
	}
	for _, x := range n {
		if x.Action != "open" || x.Command != "" || !strings.Contains(x.Text, "System Settings → Privacy & Security") ||
			strings.Contains(x.Text, "reopen") {
			t.Errorf("%+v", x)
		}
	}
	if !strings.Contains(n[0].Text, "Accessibility") || !strings.Contains(n[1].Text, "Input Monitoring") {
		t.Errorf("%+v", n)
	}
	n = macShareNeeds(true, false, false, true)
	if len(n) != 1 || n[0].ID != NeedMacInputMonitoring || !strings.Contains(n[0].Text, "quit and reopen Orbithread") {
		t.Errorf("asked: %+v", n)
	}
}

// Parking the pointer shows up in the next movement macOS reports: it comes out of that event, and only that one.
func TestMacWarpTakesTheJumpOut(t *testing.T) {
	now := time.Now()
	var w macWarp
	// Parked 578 points left and 1400 down of where the mouse left; the hand moved 6 right meanwhile.
	w.jumped(-578, 1400, now)
	if dx, dy := w.take(-572, 1401, now.Add(8*time.Millisecond)); dx != 6 || dy != 1 {
		t.Fatalf("the jump stayed in: %v %v", dx, dy)
	}
	if dx, dy := w.take(-5, 3, now.Add(16*time.Millisecond)); dx != -5 || dy != 3 {
		t.Fatalf("taken out twice: %v %v", dx, dy)
	}
	// An event that was on its way before the jump doesn't carry it; the next one does.
	w.jumped(300, -200, now)
	if dx, dy := w.take(4, 2, now.Add(time.Millisecond)); dx != 4 || dy != 2 {
		t.Fatalf("an event without the jump was changed: %v %v", dx, dy)
	}
	if dx, dy := w.take(303, -199, now.Add(9*time.Millisecond)); dx != 3 || dy != 1 {
		t.Fatalf("the jump stayed in the second event: %v %v", dx, dy)
	}
	// A jump that never shows is forgotten: a big movement of the hand later is the hand's.
	w.jumped(-400, 400, now)
	if dx, dy := w.take(-390, 395, now.Add(time.Second)); dx != -390 || dy != 395 {
		t.Fatalf("an old jump was taken out: %v %v", dx, dy)
	}
	// Two jumps before any movement come out together.
	w.jumped(100, 0, now)
	w.jumped(50, 20, now.Add(time.Millisecond))
	if dx, dy := w.take(152, 20, now.Add(5*time.Millisecond)); dx != 2 || dy != 0 {
		t.Fatalf("two jumps: %v %v", dx, dy)
	}
}

// The points that give a pixel desktop: back to where macPixelOrigins started, and a display dragged elsewhere.
func TestMacPointOrigins(t *testing.T) {
	// A MacBook (1470 × 956 points, 2 pixels each) with a monitor (1920 × 1080 points, 2 pixels each) above it.
	ds := []macDisp{{B: macRect{0, 0, 1470, 956}, PixW: 2940, PixH: 1912}, {B: macRect{0, -1080, 1920, 1080}, PixW: 3840, PixH: 2160}}
	px := macPixelOrigins(ds)
	if px[1] != image.Pt(0, -2160) {
		t.Fatalf("pixel origins %v", px)
	}
	if got := macPointOrigins(ds, px); got[0] != (macPoint{}) || got[1] != (macPoint{0, -1080}) {
		t.Fatalf("back to points: %v", got)
	}
	// The monitor dragged 2370 pixels left: the MacBook's middle is under its right side.
	if got := macPointOrigins(ds, []image.Point{{}, {-2370, -2160}}); got[1] != (macPoint{-1185, -1080}) {
		t.Fatalf("dragged left: %v", got)
	}
	// The MacBook "dragged" right instead: the same arrangement, the main display still at 0, 0.
	got := macPointOrigins(ds, []image.Point{{2370, 0}, {0, -2160}})
	if got[0] != (macPoint{}) || got[1] != (macPoint{-1185, -1080}) {
		t.Fatalf("the main display dragged: %v", got)
	}
	// Beside it instead of above, a different scale: along the side in the placed display's scale.
	mix := []macDisp{{B: macRect{0, 0, 1470, 956}, PixW: 2940, PixH: 1912}, {B: macRect{1470, 0, 1920, 1080}, PixW: 1920, PixH: 1080}}
	if got := macPointOrigins(mix, []image.Point{{}, {2940, 400}}); got[1] != (macPoint{1470, 200}) {
		t.Fatalf("mixed scales: %v", got)
	}
}

func TestMacDockMeaning(t *testing.T) {
	for _, c := range []struct {
		motion int64
		p      float64
		want   string
	}{
		{1, -0.6, sharemouse.GSpaceLeft}, {1, 0.6, sharemouse.GSpaceRight}, {2, -1, sharemouse.GOverview}, {2, 1, sharemouse.GAppWindows},
		{3, -1, sharemouse.GLauncher}, {4, 1, sharemouse.GDesktop}, {1, 0.05, ""}, {9, 1, ""},
	} {
		if got := macDockMeaning(c.motion, c.p); got != c.want {
			t.Errorf("motion %d progress %v: %q, want %q", c.motion, c.p, got, c.want)
		}
	}
}
