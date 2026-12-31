// SPDX-License-Identifier: GPL-3.0-or-later

package core

// The key takeover: a lone tap of the Windows key opens the shell's launcher or hub instead of Start; Win+A, Win+N and
// Win+Tab open the shell's panels instead of Windows'; Win+1 to 0 go to the apps of the shell's dock; and in style D
// Alt+Tab moves through the hub. Every other key and combination passes untouched. KeyDecider only decides;
// keys_windows.go hooks, injects and posts.

// The virtual keys the decision needs.
const (
	vkTab    = 0x09
	vkShift  = 0x10
	vkCtrl   = 0x11
	vkAlt    = 0x12
	vkEsc    = 0x1B
	vkLeft   = 0x25
	vkUp     = 0x26
	vkRight  = 0x27
	vkDown   = 0x28
	vk0      = 0x30 // the row above the letters, not the number pad
	vk9      = 0x39
	vkA      = 0x41
	vkN      = 0x4E
	vkLWin   = 0x5B
	vkRWin   = 0x5C
	vkLShift = 0xA0
	vkRShift = 0xA1
	vkLCtrl  = 0xA2
	vkRCtrl  = 0xA3
	vkLAlt   = 0xA4
	vkRAlt   = 0xA5

	// vkNothing is a key no app and no keyboard uses. Windows opens Start, or an app its menu bar, only when Win or
	// Alt was the only key pressed: this one pressed in between keeps both shut.
	vkNothing = 0xE8
)

// ownMark is in the extra information of the keys that this takeover sends. AutoHotkey and Orbithread's dictation send vkNothing too,
// after a combination of their own: only ours leaves a lone Win a lone one.
const ownMark = 0x4F524254

// staleMs is when a key that was pressed can't be a held one any more: its key-up was lost (the lock screen and UAC prompts take
// it). A held key repeats within a second, and with Windows' Filter Keys within two.
const staleMs = 2500

// KeyEvent is one key as the hook sees it. The modifiers are the real state before this key, asked from Windows, so
// a lost key-up can't leave one stuck here.
type KeyEvent struct {
	VK                    uint16
	Up, Injected          bool
	Own                   bool // injected by this takeover
	Ctrl, Alt, Shift, Win bool
	Time                  uint32 // ms, wraps
}

// KeyMsg is what the shell is told.
type KeyMsg uint8

const (
	KeyNone     KeyMsg = iota
	KeyToggle          // open or close the launcher or hub; the numbers go
	KeyNext            // Alt+Tab: next window
	KeyPrev            // the one before
	KeySwitch          // Alt let go: go to the selected window
	KeyCancel          // Esc: stay
	KeyActions         // Win+A; the numbers go
	KeyNotices         // Win+N; the numbers go
	KeyOverview        // Win+Tab; the numbers go
	KeyApp             // Win+number: Arg is the app's place in DockApps, from 1. The numbers stay, more may follow
	KeyAppNew          // Shift+Win+number: another one of it
	KeyWinDown         // Win was pressed alone: held for a while it shows the numbers
	KeyWinOver         // Win was let go after a combination, or any other key came: the numbers go
	KeyHook            // no key: Arg is 0 when Windows refuses to install the hook again, 1 when it is there after that
)

// KeyPanel is the panel a key opens or closes in a style, "" for a key that has none.
func KeyPanel(s Style, m KeyMsg) string {
	switch m {
	case KeyActions:
		return PanelActions
	case KeyOverview:
		return PanelHub
	case KeyNotices:
		switch s {
		case Bar:
			return PanelIsland
		case Rail:
			return PanelSide
		}
		return PanelNews
	}
	return ""
}

// KeyVerdict is what to do with a key. Nothing before it means: press and let go of vkNothing first. Arg is 1 to 10 for
// KeyApp and KeyAppNew, else 0.
type KeyVerdict struct {
	Swallow bool
	Nothing bool
	Msg     KeyMsg
	Arg     uint8
}

// KeyDecider is the takeover's state machine. The zero value takes what every style takes.
type KeyDecider struct {
	AltTab bool // style D

	last   uint16 // the key pressed last (0: let go since): only that one repeats
	lastAt uint32

	win     uint8 // the Win keys that are down: 1 the left, 2 the right
	lone    bool  // nothing else was pressed since
	numbers bool  // the shell was told KeyWinDown, and not yet that it is over

	// The keys whose press was swallowed, so that their repeats and their release are too, whatever is held by then.
	taken   uint16 // with Win: bit 0 to 9 the numbers, then A, N and Tab
	arrows  uint8  // while choosing a window: left, up, right, down
	tabDown bool   // likewise
	escDown bool

	switching bool // Alt is held and Tab was pressed: the hub is choosing a window
	menu      bool // a key was swallowed while Alt is held: Alt's release must not open a menu bar

	owe    KeyMsg // a second message of one key: it goes out with the next key that has none, at the latest its release
	oweArg uint8
}

// Decide takes the next key. It allocates nothing and touches nothing but d.
func (d *KeyDecider) Decide(e KeyEvent) KeyVerdict {
	if e.Injected {
		// Typed by a program. It passes, but Win with it is a combination, not a lone tap.
		var v KeyVerdict
		if !e.Up && !(e.Own && e.VK == vkNothing) {
			d.lone = false
			d.over(&v)
		}
		return v
	}
	repeat := d.note(e)
	v := d.decide(e, repeat)
	if v.Msg == KeyNone && d.owe != KeyNone {
		v.Msg, v.Arg, d.owe, d.oweArg = d.owe, d.oweArg, KeyNone, 0
	}
	return v
}

// Through is what to do with a key while the takeover pauses: all pass but the rest of a key whose press was swallowed
// before. Nothing else is remembered.
func (d *KeyDecider) Through(e KeyEvent) KeyVerdict {
	var v KeyVerdict
	d.over(&v)
	d.Reset()
	if e.Injected {
		return v
	}
	repeat := d.note(e)
	if d.held(e, repeat) {
		v.Swallow = true
	}
	return v
}

// Reset forgets every key but those half swallowed, for when the takeover pauses.
func (d *KeyDecider) Reset() {
	*d = KeyDecider{AltTab: d.AltTab, last: d.last, lastAt: d.lastAt, taken: d.taken, arrows: d.arrows, tabDown: d.tabDown, escDown: d.escDown}
}

// Half says whether a key may still be down whose press was swallowed: the rest of it must not reach Windows.
func (d *KeyDecider) Half() bool {
	return d.taken != 0 || d.arrows != 0 || d.tabDown || d.escDown
}

// Missed forgets that a key's press was swallowed: Windows has seen it all the same, so it must see the release too.
func (d *KeyDecider) Missed(vk uint16) {
	d.taken &^= winKey(vk)
	d.arrows &^= arrowKey(vk)
	if vk == vkTab {
		d.tabDown = false
	} else if vk == vkEsc {
		d.escDown = false
	}
}

// MissedAll does that for every key, for when nobody called the hook for a while. Win may still be held.
func (d *KeyDecider) MissedAll() {
	d.taken, d.arrows, d.tabDown, d.escDown = 0, 0, false, false
}

// hookWatch notices that Windows has dropped the hook. It does that without a word when an answer took too long.
type hookWatch struct {
	calls  uint64 // of the hook, at the last look
	input  uint32 // when Windows had the last input, then
	called bool   // the hook was called since it was installed: one that never was isn't too slow either
}

// gone is one look, some seconds after the last. The input may have been the pointer's alone: then a hook that works is installed again,
// which costs nothing, and only once until the next key.
func (w *hookWatch) gone(calls uint64, input uint32) (gone bool) {
	if calls != w.calls {
		w.called = true
	} else if w.called && input != w.input {
		w.called, gone = false, true
	}
	w.calls, w.input = calls, input
	return gone
}

// WinDown says whether a Win key is down as far as the keys tell: only then does KeyEvent.Win matter.
func (d *KeyDecider) WinDown() bool { return d.win != 0 }

// note says whether e is a held key's repeat, and remembers it for the next one.
func (d *KeyDecider) note(e KeyEvent) (repeat bool) {
	if e.Up {
		if d.last == e.VK {
			d.last = 0
		}
		return false
	}
	repeat = d.last == e.VK && e.Time-d.lastAt <= staleMs
	d.last, d.lastAt = e.VK, e.Time
	return repeat
}

// say puts a message in v, after the one that is there already.
func (d *KeyDecider) say(v *KeyVerdict, m KeyMsg, arg uint8) {
	if v.Msg == KeyNone {
		v.Msg, v.Arg = m, arg
	} else {
		d.owe, d.oweArg = m, arg
	}
}

// over tells the shell that the numbers go, if it may have them.
func (d *KeyDecider) over(v *KeyVerdict) {
	if d.numbers {
		d.numbers = false
		d.say(v, KeyWinOver, 0)
	}
}

// winKey is a key's bit in KeyDecider.taken; 0: it is none that is taken with Win.
func winKey(vk uint16) uint16 {
	switch {
	case vk >= vk0 && vk <= vk9:
		return 1 << (vk - vk0)
	case vk == vkA:
		return 1 << 10
	case vk == vkN:
		return 1 << 11
	case vk == vkTab:
		return 1 << 12
	}
	return 0
}

func arrowKey(vk uint16) uint8 {
	if vk >= vkLeft && vk <= vkDown {
		return 1 << (vk - vkLeft)
	}
	return 0
}

// held says whether e is the rest of a key whose press was swallowed: a repeat or its release. A new press of such a key
// means that its release was lost, and it is forgotten.
func (d *KeyDecider) held(e KeyEvent, repeat bool) bool {
	w, a := winKey(e.VK), arrowKey(e.VK)
	was := d.taken&w != 0 || d.arrows&a != 0 || e.VK == vkTab && d.tabDown || e.VK == vkEsc && d.escDown
	if was && repeat {
		return true
	}
	d.Missed(e.VK)
	return was && e.Up
}

func (d *KeyDecider) decide(e KeyEvent, repeat bool) KeyVerdict {
	var v KeyVerdict
	isAlt := e.VK == vkAlt || e.VK == vkLAlt || e.VK == vkRAlt
	if d.switching && !e.Alt && !isAlt { // Alt's key-up was lost: nobody is choosing any more
		d.switching = false
		v.Msg = KeyCancel
	}
	if e.VK == vkLWin || e.VK == vkRWin {
		return d.decideWin(e, repeat, v)
	}
	if d.win != 0 && !e.Win { // Win's was
		d.win, d.lone = 0, false
		d.over(&v)
	}
	if d.held(e, repeat) {
		v.Swallow = true
		if repeat && d.switching && e.Alt { // held while choosing: on through the windows
			d.choose(e, &v)
		}
		return v
	}
	if !e.Up {
		d.lone = false
		// A key that repeats passed when it was pressed, with Ctrl say: so does the rest of it.
		if w := winKey(e.VK); w != 0 && d.win != 0 && !repeat && !e.Ctrl && !e.Alt && (!e.Shift || e.VK >= vk0 && e.VK <= vk9) {
			return d.take(e, w, v)
		}
		d.over(&v)
	}
	if !d.AltTab {
		return v
	}
	switch {
	case e.VK == vkTab && !e.Up:
		// Ctrl means AltGr, or Windows' own Ctrl+Alt+Tab; Win+Alt+Tab isn't ours either.
		if repeat || !e.Alt || e.Ctrl || d.win != 0 {
			break
		}
		d.switching, d.tabDown, d.menu, v.Swallow = true, true, true, true
		d.choose(e, &v)
	case e.VK == vkEsc && !e.Up && !repeat && d.switching:
		d.switching, d.escDown, v.Swallow = false, true, true
		d.say(&v, KeyCancel, 0)
	case arrowKey(e.VK) != 0 && !e.Up && !repeat && d.switching:
		d.arrows |= arrowKey(e.VK)
		v.Swallow = true
		d.choose(e, &v)
	case isAlt && e.Up:
		// The app in front saw Alt but not Tab: without the extra key it would open its menu bar.
		v.Nothing, d.menu = d.menu, false
		if d.switching {
			d.switching = false
			d.say(&v, KeySwitch, 0)
		}
	case isAlt && !e.Alt: // a new press
		d.menu = false
	}
	return v
}

// choose is Tab or an arrow while Alt holds the hub open.
func (d *KeyDecider) choose(e KeyEvent, v *KeyVerdict) {
	switch {
	case e.VK == vkTab && e.Shift || e.VK == vkLeft || e.VK == vkUp:
		d.say(v, KeyPrev, 0)
	case e.VK == vkTab || e.VK == vkRight || e.VK == vkDown:
		d.say(v, KeyNext, 0)
	}
}

// take swallows a key pressed with Win. Windows sees Win go down and up with nothing between, and would open Start: vkNothing
// goes in now, not at Win's release, which may never be seen.
func (d *KeyDecider) take(e KeyEvent, bit uint16, v KeyVerdict) KeyVerdict {
	d.taken |= bit
	v.Swallow, v.Nothing = true, true
	switch e.VK {
	case vkA:
		d.numbers = false
		d.say(&v, KeyActions, 0)
	case vkN:
		d.numbers = false
		d.say(&v, KeyNotices, 0)
	case vkTab:
		d.numbers = false
		d.say(&v, KeyOverview, 0)
	default:
		arg := uint8(e.VK - vk0)
		if arg == 0 {
			arg = 10
		}
		if e.Shift {
			d.say(&v, KeyAppNew, arg)
		} else {
			d.say(&v, KeyApp, arg)
		}
	}
	return v
}

func (d *KeyDecider) decideWin(e KeyEvent, repeat bool, v KeyVerdict) KeyVerdict {
	bit := uint8(1)
	if e.VK == vkRWin {
		bit = 2
	}
	switch {
	case repeat:
	case !e.Up:
		if d.win &^= bit; !e.Win { // pressed anew, so its last release was lost; or the other's was
			d.win = 0
		}
		d.lone = d.win == 0 && !e.Ctrl && !e.Alt && !e.Shift
		if d.win |= bit; !d.lone {
			d.over(&v)
		} else {
			d.numbers = false // of a Win whose release was lost: KeyWinDown starts anew
		}
	default:
		// e.Win: Windows saw it go down. Another hook may have kept it (the screen viewer's) or made another key of it (PowerToys).
		if d.win&bit != 0 && d.lone && e.Win {
			v.Nothing, v.Msg, d.numbers = true, KeyToggle, false
		}
		if d.win &^= bit; d.win == 0 {
			d.over(&v)
		}
		d.lone = false
	}
	if d.lone && !d.numbers && v.Msg == KeyNone { // else at its first repeat
		d.numbers, v.Msg = true, KeyWinDown
	}
	return v
}
