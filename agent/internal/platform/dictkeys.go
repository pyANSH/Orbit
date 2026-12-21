// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"slices"
	"sync"
)

// Dictation's shortcuts (PROTOCOL 49.18): "hold to dictate" needs the moment the keys go down and the moment they
// come up, and a shortcut may be modifier keys alone (Ctrl+Win), which RegisterHotKey can't take. So, while
// Dictation is on with a shortcut picked (and only then), WatchDictKeys watches each picked shortcut's own keys:
//
//   - a shortcut with an ordinary key (Ctrl+Space) is registered with RegisterHotKey like Orbit's other shortcuts:
//     Windows tells Orbit when it's pressed (and gives that press to no other app; a shortcut another app holds
//     fails to register, and Settings says so). From the press until one of its keys is up, the keys' state is read
//     every dictPoll (GetAsyncKeyState) for the release.
//   - a shortcut of modifier keys alone (Ctrl+Win) is read every dictPoll: its own keys' state only. It counts as
//     pressed when exactly its keys are down: only then are the other keys' states read, to tell "exactly" (Win+Ctrl
//     with D, or Shift, also down is a Windows shortcut, not dictation). Nothing is registered, so nothing is taken
//     away from other apps, and Orbit can't tell whether another app (Wispr Flow) watches the same keys.
//   - while a shortcut is down, another key going down is reported once (DictOther): Win+Ctrl+D pressed in one go
//     starts nothing that types.
//
// No key is swallowed, queued, logged or stored; Orbit sees key states, never what is typed. A shortcut with Win in
// it gets one key nobody uses (0xE8, "unassigned") sent while it's down, as AutoHotkey does, so letting go of Win
// doesn't open the Start menu.
//
//	DictKeys []DictKey                                    // this OS's presets (nil: none here)
//	WatchDictKeys(keys map[string]string, on func(role string, ev DictEvent)) (stop func(), errs map[string]error)
//	TypeText(text string) error                           // types text into the window in front (dicttype_windows.go,
//	                                                      // dictkeys_linux.go)
//	ModifiersDown() bool                                  // Shift, Ctrl, Alt or Win is physically down

// DictEvent is what happened to a watched shortcut.
type DictEvent int

const (
	DictDown  DictEvent = iota + 1 // exactly its keys went down (or RegisterHotKey reported the press)
	DictUp                         // one of its keys came up
	DictOther                      // another key went down while it was down (once per press)
)

// ErrTypeIsland: the island is in front, and Orbit never types into it. ErrTypeAdmin: the window in front runs as
// administrator and Orbit doesn't, so Windows drops what Orbit types there. ErrDictAccess: macOS hasn't allowed Orbit
// Accessibility, which reading the shortcut's keys and typing both need (a Mac).
var (
	ErrTypeIsland = errors.New("the island is in front")
	ErrTypeAdmin  = errors.New("the window in front runs as administrator")
	ErrDictAccess = errors.New("macOS hasn't allowed Orbithread Accessibility")
)

// DictKey is a Dictation shortcut preset.
type DictKey struct {
	ID   string     `json:"id"`   // "ctrl+win": what config stores and the dashboard sends
	Name string     `json:"name"` // "Ctrl+Win": shown in Settings
	mods [][]uint16 // each modifier, as the virtual keys that count for it (either Win key is Win)
	own  []uint16   // every virtual key that is part of the shortcut (left and right ones too)
	key  uint16     // its ordinary key (0: modifier keys alone)
	hk   uint32     // RegisterHotKey's MOD_* for key
}

// Modifiers is true for a shortcut of modifier keys alone.
func (k DictKey) Modifiers() bool { return k.key == 0 }

// DictKeyByID finds a preset of this OS.
func DictKeyByID(id string) (DictKey, bool) {
	for _, k := range DictKeys {
		if k.ID == id {
			return k, true
		}
	}
	return DictKey{}, false
}

// DictKeysClash reports whether two presets can't both be picked: the same, or one's keys all part of the other's
// (Ctrl+Win and Ctrl+Shift+Win: pressing the second would start the first too).
func DictKeysClash(a, b string) bool {
	ka, oka := DictKeyByID(a)
	kb, okb := DictKeyByID(b)
	if !oka || !okb {
		return false
	}
	in := func(x, y DictKey) bool {
		for _, vk := range x.own {
			if !slices.Contains(y.own, vk) {
				return false
			}
		}
		return true
	}
	return in(ka, kb) || in(kb, ka)
}

// dictWatch is one shortcut's state while watched. Not safe for concurrent use (WatchDictKeys holds its lock).
type dictWatch struct {
	k     DictKey
	armed bool // one of its keys was seen up since the last press (or since watching started)
	down  bool // pressed and not let go yet
	other bool // … and another key joined (reported)
}

// press is RegisterHotKey's press of a shortcut with an ordinary key.
func (w *dictWatch) press() []DictEvent {
	if w.down {
		return nil
	}
	w.down, w.other = true, false
	return []DictEvent{DictDown}
}

// all: every key of the shortcut is down now.
func (w *dictWatch) all(pressed func(uint16) bool) bool {
	for _, m := range w.k.mods {
		if !slices.ContainsFunc(m, pressed) {
			return false
		}
	}
	return w.k.key == 0 || pressed(w.k.key)
}

// polling: whether its keys must be read now (a shortcut of modifiers alone always; one with an ordinary key only
// between the press and the release).
func (w *dictWatch) polling() bool { return w.k.key == 0 || w.down }

// poll reads the keys once (pressed: a key's state now; others: any key not in own is down) and says what happened.
func (w *dictWatch) poll(pressed func(uint16) bool, others func(own []uint16) bool) []DictEvent {
	all := w.all(pressed)
	switch {
	case w.down && !all:
		w.down, w.armed = false, true
		return []DictEvent{DictUp}
	case w.down:
		if !w.other && others(w.k.own) {
			w.other = true
			return []DictEvent{DictOther}
		}
	case !all:
		w.armed = true
	case w.k.key == 0 && w.armed: // exactly its keys, or a Windows shortcut being pressed
		w.armed = false
		if !others(w.k.own) {
			w.down, w.other = true, false
			return []DictEvent{DictDown}
		}
	}
	return nil
}

// dictOthers reports whether a key other than own is down: the keyboard's keys (not the mouse's), without the
// ones no key on a keyboard sends (0xE7 is typed text, 0xE8 the key Orbit sends itself, 0xE5 an input method's).
func dictOthers(pressed func(uint16) bool, own []uint16) bool {
	for vk := uint16(0x08); vk <= 0xFE; vk++ {
		switch vk {
		case 0xE5, 0xE7, 0xE8:
			continue
		}
		if !slices.Contains(own, vk) && pressed(vk) {
			return true
		}
	}
	return false
}

// dictWatcher runs the watches; poll and press may come from different threads.
type dictWatcher struct {
	mu      sync.Mutex
	watches map[string]*dictWatch // by role (set before watching starts, never changed)
	out     chan dictOut
	poke    chan struct{} // a press: start reading the keys
	// others, when set, tells whether a key not in own is down (Linux reads evdev key codes, not virtual keys; a
	// Mac's tap knows); nil = dictOthers over pollAll's pressed virtual keys
	others func(own []uint16) bool
}

type dictOut struct {
	role string
	ev   DictEvent
}

// emit queues events in order for the one goroutine that hands them on (never blocking a key thread: a full queue
// drops them).
func (d *dictWatcher) emit(role string, evs []DictEvent) {
	for _, e := range evs {
		select {
		case d.out <- dictOut{role, e}:
		default:
		}
	}
}

// polling: some watch needs its keys read now.
func (d *dictWatcher) polling() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, w := range d.watches {
		if w.polling() {
			return true
		}
	}
	return false
}

// pollAll reads every watch that needs it; downs are the roles that went down now.
func (d *dictWatcher) pollAll(pressed func(uint16) bool) (downs []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	others := d.others
	if others == nil {
		others = func(own []uint16) bool { return dictOthers(pressed, own) }
	}
	for role, w := range d.watches {
		if !w.polling() {
			continue
		}
		evs := w.poll(pressed, others)
		if slices.Contains(evs, DictDown) {
			downs = append(downs, role)
		}
		d.emit(role, evs)
	}
	return downs
}

// pressed is RegisterHotKey's press of role's shortcut.
func (d *dictWatcher) pressed(role string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if w := d.watches[role]; w != nil {
		d.emit(role, w.press())
	}
}
