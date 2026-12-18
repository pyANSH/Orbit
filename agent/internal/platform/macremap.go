// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "orbit/internal/sharemouse"

// A Mac's shortcuts on a PC that isn't a Mac (PROTOCOL 51.3a). The person's hands know the Mac's keys: Command+C,
// Command+← for the start of the line, Option+← for a word, Command+Tab for the next app, Command+Shift+4 for a
// picture of part of the screen. Sent key for key, half of those do something else on Windows (Windows key + ←
// snaps the window, Alt + ← goes a page back). So while the mouse is on such a PC, each shortcut goes over as what
// does the same thing there.
//
// How: the Mac's modifier keys stand for the other system's. Shift is Shift and Control is Ctrl, at once (a game
// holds them). Command and Option wait for the key or the click they are held for, because what they stand for
// depends on it: Command is Ctrl for nearly everything, Alt for Command+Tab, the Windows key for the screenshot
// keys, nothing for Command+← (Home alone). Pressed and let go alone they send nothing: no Start menu, no menu bar
// lighting up. The right Command key is the Windows key itself, for the shortcuts of Windows that have no Mac
// twin (right Command+V: the clipboard's history).

// The other system's modifiers a Mac modifier can stand for.
const (
	wShift uint8 = 1 << iota
	wCtrl
	wAlt
	wWin
	wKinds = 4
)

// The Mac's modifiers (the right Command key is not one of them: it is the Windows key).
const (
	pShift = iota
	pCtrl
	pOpt
	pCmd
	pCount
)

// macRemapDefault is what each Mac modifier stands for when no rule says otherwise.
var macRemapDefault = [pCount]uint8{pShift: wShift, pCtrl: wCtrl, pOpt: wAlt, pCmd: wCtrl}

// macRule is one shortcut: the Mac modifiers held (exactly these of Command, Option, Control), the key, and what
// goes over.
type macRule struct {
	cmd, opt, ctrl bool
	shift          int8   // 0: with or without Shift, which stays Shift; 1: Shift must be held; -1: must not be
	vk             uint16 // the key, as the Windows virtual key it is by position
	mods           uint8  // the modifiers held over there instead
	key            uint16 // the key pressed over there (0 with act)
	act            string // or a named action the device does its own way (sharemouse.G…)
	win            bool   // only on a Windows PC
}

const (
	mkBack, mkTab, mkEsc, mkSpace              = 0x08, 0x09, 0x1B, 0x20
	mkPgUp, mkPgDn, mkEnd, mkHome              = 0x21, 0x22, 0x23, 0x24
	mkLeft, mkUp, mkRight, mkDown              = 0x25, 0x26, 0x27, 0x28
	mkPrtSc, mkDel, mkF4, mkF11                = 0x2C, 0x2E, 0x73, 0x7A
	mkPeriod, mkLBracket, mkRBracket           = 0xBE, 0xDB, 0xDD
	mkLShift, mkRShift, mkLCtrl, mkRCtrl       = 0xA0, 0xA1, 0xA2, 0xA3
	mkLAlt, mkRAlt, mkLWin, mkRWin             = 0xA4, 0xA5, 0x5B, 0x5C
	macCodeRCmd, macCodeCaps, macCodeLCmd      = 0x36, 0x39, 0x37
	macCodeLShift, macCodeRShift               = 0x38, 0x3C
	macCodeLCtrl, macCodeRCtrl                 = 0x3B, 0x3E
	macCodeLOpt, macCodeROpt                   = 0x3A, 0x3D
	shiftEither, shiftHeld, shiftNot      int8 = 0, 1, -1
)

// macRules, first match wins.
var macRules = []macRule{
	// Moving and deleting in text.
	{cmd: true, vk: mkLeft, key: mkHome},                               // start of the line
	{cmd: true, vk: mkRight, key: mkEnd},                               // end of the line
	{cmd: true, vk: mkUp, mods: wCtrl, key: mkHome},                    // start of the document
	{cmd: true, vk: mkDown, mods: wCtrl, key: mkEnd},                   // end of the document
	{opt: true, vk: mkLeft, mods: wCtrl, key: mkLeft},                  // a word left
	{opt: true, vk: mkRight, mods: wCtrl, key: mkRight},                // a word right
	{opt: true, vk: mkUp, mods: wCtrl, key: mkUp},                      // a paragraph up
	{opt: true, vk: mkDown, mods: wCtrl, key: mkDown},                  // a paragraph down
	{opt: true, shift: shiftNot, vk: mkBack, mods: wCtrl, key: mkBack}, // delete the word before
	{opt: true, shift: shiftNot, vk: mkDel, mods: wCtrl, key: mkDel},   // delete the word after
	{cmd: true, shift: shiftNot, vk: mkBack, act: sharemouse.GDeleteBack},
	// A Mac's Delete key is Backspace by position, and Backspace on a file in Explorer goes a folder back. The
	// Windows PC decides by what has the keyboard: Delete on a list of files, Backspace everywhere else.
	{shift: shiftNot, vk: mkBack, act: sharemouse.GDelete, win: true},

	// Apps, windows and tabs.
	{cmd: true, vk: mkTab, mods: wAlt, key: mkTab},                                              // the next app
	{cmd: true, shift: shiftNot, vk: 'Q', mods: wAlt, key: mkF4},                                // quit
	{cmd: true, shift: shiftNot, vk: mkSpace, mods: wAlt, key: mkSpace, win: true},              // the launcher (Raycast)
	{cmd: true, shift: shiftNot, vk: 'M', mods: wWin, key: mkDown, win: true},                   // minimise
	{cmd: true, shift: shiftNot, vk: 'H', mods: wWin, key: mkDown, win: true},                   // hide
	{cmd: true, ctrl: true, shift: shiftNot, vk: 'F', key: mkF11},                               // full screen
	{cmd: true, opt: true, shift: shiftNot, vk: mkEsc, mods: wCtrl | wShift, key: mkEsc},        // Force Quit: Task Manager
	{cmd: true, opt: true, vk: mkLeft, mods: wCtrl, key: mkPgUp},                                // the tab to the left
	{cmd: true, opt: true, vk: mkRight, mods: wCtrl, key: mkPgDn},                               // the tab to the right
	{cmd: true, shift: shiftHeld, vk: mkLBracket, mods: wCtrl, key: mkPgUp},                     // the tab to the left
	{cmd: true, shift: shiftHeld, vk: mkRBracket, mods: wCtrl, key: mkPgDn},                     // the tab to the right
	{cmd: true, shift: shiftNot, vk: mkLBracket, mods: wAlt, key: mkLeft},                       // back
	{cmd: true, shift: shiftNot, vk: mkRBracket, mods: wAlt, key: mkRight},                      // forward
	{cmd: true, opt: true, shift: shiftNot, vk: 'I', mods: wCtrl | wShift, key: 'I'},            // the browser's tools
	{cmd: true, opt: true, shift: shiftNot, vk: 'J', mods: wCtrl | wShift, key: 'J'},            // its console
	{cmd: true, opt: true, shift: shiftNot, vk: 'C', mods: wCtrl | wShift, key: 'C'},            // pick an element
	{cmd: true, opt: true, shift: shiftNot, vk: 'U', mods: wCtrl, key: 'U'},                     // the page's source
	{cmd: true, opt: true, shift: shiftHeld, vk: 'V', mods: wCtrl | wShift, key: 'V'},           // paste as plain text
	{cmd: true, ctrl: true, shift: shiftNot, vk: mkSpace, mods: wWin, key: mkPeriod, win: true}, // emoji

	// Pictures of the screen.
	{cmd: true, shift: shiftHeld, vk: '3', mods: wWin, key: mkPrtSc, win: true},                  // the whole screen, to a file
	{cmd: true, shift: shiftHeld, vk: '4', mods: wWin | wShift, key: 'S', win: true},             // a part: pick it
	{cmd: true, shift: shiftHeld, vk: '5', mods: wWin | wShift, key: 'S', win: true},             // the screenshot tools
	{cmd: true, ctrl: true, shift: shiftHeld, vk: '3', key: mkPrtSc, win: true},                  // the whole screen, to the clipboard
	{cmd: true, ctrl: true, shift: shiftHeld, vk: '4', mods: wWin | wShift, key: 'S', win: true}, // a part, to the clipboard

	// Desktops.
	{ctrl: true, shift: shiftNot, vk: mkLeft, mods: wCtrl | wWin, key: mkLeft, win: true},   // the desktop to the left
	{ctrl: true, shift: shiftNot, vk: mkRight, mods: wCtrl | wWin, key: mkRight, win: true}, // the desktop to the right
	{ctrl: true, shift: shiftNot, vk: mkUp, mods: wWin, key: mkTab, win: true},              // every window
}

// macWinKeys: a Windows virtual key as the key every device takes (its scan code, extended or not).
var macWinKeys = func() map[uint16]sharemouse.Key {
	m := map[uint16]sharemouse.Key{mkPrtSc: {VK: mkPrtSc, Scan: 0x37, Ext: true}}
	for _, k := range macShareKeys {
		if _, ok := m[k.VK]; !ok || !k.Ext && k.VK == 0x0D { // Enter: the main one, not the keypad's
			m[k.VK] = sharemouse.Key{VK: k.VK, Scan: k.Scan, Ext: k.Ext}
		}
	}
	return m
}()

// macModifierKind: a modifier's key code as one of the Mac's modifiers and its side.
func macModifierKind(code uint16) (kind int, right, ok bool) {
	switch code {
	case macCodeLShift:
		return pShift, false, true
	case macCodeRShift:
		return pShift, true, true
	case macCodeLCtrl:
		return pCtrl, false, true
	case macCodeRCtrl:
		return pCtrl, true, true
	case macCodeLOpt:
		return pOpt, false, true
	case macCodeROpt:
		return pOpt, true, true
	case macCodeLCmd:
		return pCmd, false, true
	}
	return 0, false, false
}

// macHeld is what went over for a key that is down.
type macHeld struct {
	key sharemouse.Key
	act string
}

// macRemap is the state of the translation during one stay on a PC that isn't a Mac. Used on the tap thread only.
type macRemap struct {
	windows bool
	left    [pCount]bool           // the modifier's left key is down
	right   [pCount]bool           // … its right key
	as      [pCount]uint8          // what each modifier that is down stands for now (0: nothing yet)
	sent    [wKinds]sharemouse.Key // the modifier keys down over there (VK 0: up)
	keys    map[uint16]macHeld     // the keys down, by Mac key code
}

func (r *macRemap) down(kind int) bool { return r.left[kind] || r.right[kind] }

// rule finds the shortcut for the key vk with the modifiers held now.
func (r *macRemap) rule(vk uint16) *macRule {
	for i := range macRules {
		m := &macRules[i]
		if m.vk != vk || m.cmd != r.down(pCmd) || m.opt != r.down(pOpt) || m.ctrl != r.down(pCtrl) || m.win && !r.windows {
			continue
		}
		if s := r.down(pShift); m.shift == shiftHeld && !s || m.shift == shiftNot && s {
			continue
		}
		return m
	}
	return nil
}

// plain: every modifier that is down stands for its usual key.
func (r *macRemap) plain() {
	for kind := range r.as {
		r.as[kind] = 0
		if r.down(kind) {
			r.as[kind] = macRemapDefault[kind]
		}
	}
}

// follow: the modifiers stand for what the rule m holds over there.
func (r *macRemap) follow(m *macRule) {
	r.as = [pCount]uint8{}
	mods := m.mods
	if r.down(pShift) && (m.shift == shiftEither || mods&wShift != 0) {
		r.as[pShift] = wShift // Shift stays Shift, or is the Shift of the shortcut over there
		mods &^= wShift
	}
	for _, kind := range [...]int{pCmd, pOpt, pCtrl} { // the first one held carries the rest
		if r.down(kind) {
			r.as[kind] = mods
			break
		}
	}
}

// apply presses and lets go of the modifier keys over there until they are what the Mac's modifiers stand for.
func (r *macRemap) apply(out []macKeyOut) []macKeyOut {
	var want uint8
	for kind := range r.as {
		if r.down(kind) {
			want |= r.as[kind]
		}
	}
	for i := range r.sent {
		if r.sent[i].VK != 0 && want&(1<<i) == 0 {
			out = append(out, macKeyOut{K: r.sent[i], Up: true})
			r.sent[i] = sharemouse.Key{}
		}
	}
	for i := range r.sent {
		if r.sent[i].VK == 0 && want&(1<<i) != 0 {
			r.sent[i] = r.modifierKey(uint8(1) << i)
			out = append(out, macKeyOut{K: r.sent[i]})
		}
	}
	return out
}

// modifierKey is the key pressed over there for one modifier: the same side as the Mac key it comes from where it
// is the same modifier (the right Shift is the right Shift), the left one otherwise.
func (r *macRemap) modifierKey(w uint8) sharemouse.Key {
	side := func(kind int, l, rt uint16) sharemouse.Key {
		if r.as[kind]&w != 0 && r.right[kind] && !r.left[kind] {
			return macWinKeys[rt]
		}
		return macWinKeys[l]
	}
	switch w {
	case wShift:
		return side(pShift, mkLShift, mkRShift)
	case wCtrl:
		return side(pCtrl, mkLCtrl, mkRCtrl)
	case wAlt:
		return side(pOpt, mkLAlt, mkRAlt)
	}
	return macWinKeys[mkLWin]
}

// lastReal marks the last thing sent as the answer for the event macOS gave (it is swallowed when that went over).
func lastReal(out []macKeyOut) []macKeyOut {
	if len(out) > 0 {
		out[len(out)-1].Real = true
	}
	return out
}

// modifier takes a modifier key going down or up. seen: it went down while the mouse was away (one held before
// the mouse left comes up on the Mac).
func (r *macRemap) modifier(code uint16, down, seen bool) []macKeyOut {
	k, _ := macShareKey(code)
	if code == macCodeRCmd { // the Windows key itself
		return []macKeyOut{{K: k, Up: !down, Real: true}}
	}
	kind, right, ok := macModifierKind(code)
	if !ok {
		return nil
	}
	if !down && !seen {
		return []macKeyOut{{K: k, Up: true, Real: true}}
	}
	if right {
		r.right[kind] = down
	} else {
		r.left[kind] = down
	}
	switch {
	case !r.down(kind):
		r.as[kind] = 0
	case down && (kind == pShift || kind == pCtrl):
		r.as[kind] = macRemapDefault[kind] // at once: held for a click, a game, the wheel
	}
	return lastReal(r.apply(nil))
}

// key takes any other key going down (a repeat too) or up. code is its Mac key code, k what it is by position.
func (r *macRemap) key(code uint16, k sharemouse.Key, up bool) []macKeyOut {
	held, isHeld := r.keys[code]
	switch {
	case up && !isHeld:
		return []macKeyOut{{K: k, Up: true, Real: true}} // held before the mouse left: comes up on the Mac
	case up:
		delete(r.keys, code)
		if held.act != "" {
			return nil
		}
		return []macKeyOut{{K: held.key, Up: true, Real: true}}
	case isHeld: // the key repeats
		if held.act != "" {
			return []macKeyOut{{G: held.act, Real: true}}
		}
		return []macKeyOut{{K: held.key, Real: true}}
	}
	if r.keys == nil {
		r.keys = map[uint16]macHeld{}
	}
	m := r.rule(k.VK)
	if m == nil {
		r.plain()
		r.keys[code] = macHeld{key: k}
		return lastReal(append(r.apply(nil), macKeyOut{K: k}))
	}
	r.follow(m)
	out := r.apply(nil)
	if m.act != "" {
		r.keys[code] = macHeld{act: m.act}
		return lastReal(append(out, macKeyOut{G: m.act}))
	}
	to := macWinKeys[m.key]
	r.keys[code] = macHeld{key: to}
	return lastReal(append(out, macKeyOut{K: to}))
}

// click: a mouse button is about to go down. Command and Option held for it become Ctrl and Alt now (Command+click
// opens a link in a new tab and picks several files, as Ctrl+click does there).
func (r *macRemap) click() []macKeyOut {
	r.plain()
	return r.apply(nil)
}
