// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"testing"
	"time"
)

// board plays keys the way Windows reports them: the modifiers as they were before each key.
type board struct {
	d    KeyDecider
	down map[uint16]bool
	now  uint32
}

func (b *board) key(vk uint16, up bool) KeyVerdict {
	if b.down == nil {
		b.down = map[uint16]bool{}
	}
	b.now += 20
	v := b.d.Decide(KeyEvent{VK: vk, Up: up, Time: b.now,
		Ctrl:  b.down[vkLCtrl] || b.down[vkRCtrl],
		Alt:   b.down[vkLAlt] || b.down[vkRAlt],
		Shift: b.down[vkLShift] || b.down[vkRShift],
		Win:   b.down[vkLWin] || b.down[vkRWin]})
	b.down[vk] = !up
	return v
}

func (b *board) press(vk uint16) KeyVerdict   { return b.key(vk, false) }
func (b *board) release(vk uint16) KeyVerdict { return b.key(vk, true) }

var (
	pass    = KeyVerdict{}
	winDown = KeyVerdict{Msg: KeyWinDown} // a lone Win: it passes, and the shell is told
	winOver = KeyVerdict{Msg: KeyWinOver}
	gone    = KeyVerdict{Swallow: true}
)

func taken(m KeyMsg, arg uint8) KeyVerdict {
	return KeyVerdict{Swallow: true, Nothing: true, Msg: m, Arg: arg}
}

func want(t *testing.T, what string, got, w KeyVerdict) {
	t.Helper()
	if got != w {
		t.Errorf("%s: %+v, want %+v", what, got, w)
	}
}

func TestLoneWin(t *testing.T) {
	for _, vk := range []uint16{vkLWin, vkRWin} {
		b := &board{}
		want(t, "down", b.press(vk), winDown)
		for range 40 { // held: it repeats
			want(t, "repeat", b.press(vk), pass)
		}
		want(t, "up", b.release(vk), KeyVerdict{Nothing: true, Msg: KeyToggle})
		want(t, "down again", b.press(vk), winDown)
		want(t, "up again", b.release(vk), KeyVerdict{Nothing: true, Msg: KeyToggle})
	}
}

func TestWinCombinationsPass(t *testing.T) {
	for _, altTab := range []bool{false, true} {
		b := &board{d: KeyDecider{AltTab: altTab}}
		for name, keys := range map[string][]uint16{
			"Win+E": {vkLWin, 'E'}, "Win+Shift+S": {vkLWin, vkLShift, 'S'}, "Shift, then Win": {vkLShift, vkLWin},
			"Ctrl+Win": {vkLCtrl, vkLWin}, "Win+Alt+Tab": {vkLWin, vkLAlt, vkTab},
			"both Win keys": {vkLWin, vkRWin}, "Win+Left": {vkLWin, vkLeft},
		} {
			// The shell hears that Win is held only when it was pressed alone, and at the second key that it is over.
			first, second := winDown, winOver
			if keys[0] != vkLWin {
				first, second = pass, pass
			}
			for i, k := range keys {
				want(t, name+" down", b.press(k), append([]KeyVerdict{first, second}, pass, pass)[i])
			}
			for i := len(keys) - 1; i >= 0; i-- {
				want(t, name+" up", b.release(keys[i]), pass)
			}
			for _, k := range keys { // the other order
				b.press(k)
			}
			for _, k := range keys {
				want(t, name+" up first", b.release(k), pass)
			}
			b.press(vkLWin)
			if v := b.release(vkLWin); v.Msg != KeyToggle {
				t.Errorf("after %s a lone tap gives %+v", name, v)
			}
		}
	}
}

func TestAltTabPerStyle(t *testing.T) {
	b := &board{} // every style but D
	for _, k := range []uint16{vkLAlt, vkTab} {
		want(t, "not in style D", b.press(k), pass)
	}
	want(t, "tab up", b.release(vkTab), pass)
	want(t, "alt up", b.release(vkLAlt), pass)

	b = &board{d: KeyDecider{AltTab: true}}
	want(t, "alt", b.press(vkLAlt), pass)
	want(t, "tab", b.press(vkTab), KeyVerdict{Swallow: true, Msg: KeyNext})
	want(t, "tab repeats", b.press(vkTab), KeyVerdict{Swallow: true, Msg: KeyNext})
	want(t, "tab up", b.release(vkTab), KeyVerdict{Swallow: true})
	want(t, "shift", b.press(vkLShift), pass)
	want(t, "shift+tab", b.press(vkTab), KeyVerdict{Swallow: true, Msg: KeyPrev})
	want(t, "shift+tab up", b.release(vkTab), KeyVerdict{Swallow: true})
	want(t, "shift up", b.release(vkLShift), pass)
	want(t, "right", b.press(vkRight), KeyVerdict{Swallow: true, Msg: KeyNext})
	want(t, "right up", b.release(vkRight), KeyVerdict{Swallow: true})
	want(t, "alt up", b.release(vkLAlt), KeyVerdict{Nothing: true, Msg: KeySwitch})
	want(t, "plain tab", b.press(vkTab), pass)
	want(t, "plain tab up", b.release(vkTab), pass)
	want(t, "plain right", b.press(vkRight), pass)

	b = &board{d: KeyDecider{AltTab: true}}
	b.press(vkLAlt)
	b.press(vkTab)
	b.release(vkTab)
	want(t, "esc", b.press(vkEsc), KeyVerdict{Swallow: true, Msg: KeyCancel})
	want(t, "esc up", b.release(vkEsc), KeyVerdict{Swallow: true})
	want(t, "alt up after esc", b.release(vkLAlt), KeyVerdict{Nothing: true})
	want(t, "esc alone", b.press(vkEsc), pass)
	want(t, "esc alone up", b.release(vkEsc), pass)
	b.press(vkLAlt)
	want(t, "a lone Alt still opens menus", b.release(vkLAlt), pass)
	b.press(vkLAlt)
	want(t, "Alt+Esc is Windows'", b.press(vkEsc), pass)
}

func TestAltGrPasses(t *testing.T) {
	b := &board{d: KeyDecider{AltTab: true}}
	for _, k := range []uint16{vkLCtrl, vkRAlt, 'Q', vkTab} { // AltGr is a Ctrl and the right Alt
		want(t, "AltGr down", b.press(k), pass)
	}
	for _, k := range []uint16{vkTab, 'Q', vkLCtrl, vkRAlt} {
		want(t, "AltGr up", b.release(k), pass)
	}
}

func TestInjectedPasses(t *testing.T) {
	d := KeyDecider{AltTab: true}
	for _, k := range []uint16{vkLWin, vkLAlt, vkTab, vkEsc} {
		for _, up := range []bool{false, true} {
			want(t, "injected", d.Decide(KeyEvent{VK: k, Up: up, Injected: true, Alt: true}), pass)
		}
	}
	b := &board{}
	b.press(vkLWin)
	b.d.Decide(KeyEvent{VK: vkNothing, Injected: true, Own: true}) // ours: still a lone tap
	want(t, "up", b.release(vkLWin), KeyVerdict{Nothing: true, Msg: KeyToggle})
	b.press(vkLWin)
	b.d.Decide(KeyEvent{VK: 'E', Injected: true})
	want(t, "with a typed E", b.release(vkLWin), pass)
}

// AutoHotkey sends the same key after each of its Win combinations, whose letter nobody else sees: that is no lone tap. Ours after
// Win+1 doesn't end the numbers.
func TestNothingOfOthers(t *testing.T) {
	nothing := func(b *board, own bool) (down, up KeyVerdict) {
		return b.d.Decide(KeyEvent{VK: vkNothing, Injected: true, Own: own}), b.d.Decide(KeyEvent{VK: vkNothing, Up: true, Injected: true, Own: own})
	}
	b := &board{}
	b.press(vkLWin)
	down, up := nothing(b, false)
	want(t, "another program's", down, winOver)
	want(t, "another program's, up", up, pass)
	want(t, "Win up", b.release(vkLWin), pass)

	b.press(vkLWin)
	want(t, "Win+1", b.press('1'), taken(KeyApp, 1))
	down, up = nothing(b, true)
	want(t, "ours", down, pass)
	want(t, "ours, up", up, pass)
	b.release('1')
	want(t, "the numbers stayed until now", b.release(vkLWin), winOver)
}

// Another hook kept Win from Windows, or made Ctrl of it: Windows never says that it is down, and its tap isn't one.
func TestWinNeverSeen(t *testing.T) {
	d := KeyDecider{}
	want(t, "down", d.Decide(KeyEvent{VK: vkLWin, Time: 10}), winDown)
	want(t, "up", d.Decide(KeyEvent{VK: vkLWin, Up: true, Time: 60}), winOver)
	want(t, "down", d.Decide(KeyEvent{VK: vkLWin, Time: 100}), winDown)
	want(t, "with A", d.Decide(KeyEvent{VK: vkA, Time: 120}), winOver)
	want(t, "up", d.Decide(KeyEvent{VK: vkLWin, Up: true, Time: 160}), pass)
}

// Windows' Filter Keys let a held key repeat after two seconds only. It is still the same press.
func TestFilterKeysRepeat(t *testing.T) {
	for _, vk := range []uint16{vkA, '1'} {
		b := &board{}
		b.press(vkLWin)
		b.press(vk)
		for range 3 {
			b.now += 2000
			want(t, "a slow repeat", b.press(vk), gone)
		}
		want(t, "its release", b.release(vk), gone)
	}
}

// Windows didn't wait for the answer, or didn't ask: it has seen the press, and has to see the rest.
func TestMissedPress(t *testing.T) {
	styles(t, func(t *testing.T, altTab bool) {
		for _, all := range []bool{false, true} {
			for _, vk := range []uint16{vkA, '1', vkTab} {
				b := &board{d: KeyDecider{AltTab: altTab}}
				b.press(vkLWin)
				if b.press(vk); !b.d.Half() {
					t.Fatal("nothing is half swallowed")
				}
				if all {
					b.d.MissedAll()
				} else {
					b.d.Missed('9')
					if !b.d.Half() {
						t.Error("another key's is forgotten")
					}
					b.d.Missed(vk)
				}
				if b.d.Half() {
					t.Error("still half swallowed")
				}
				first := pass
				if vk == '1' { // it goes to the app now, and so do the numbers
					first = winOver
				}
				want(t, "a repeat", b.press(vk), first)
				want(t, "the release", b.release(vk), pass)
				if !b.d.WinDown() {
					t.Error("Win is still held")
				}
				b.press('2')
				want(t, "the next is a new one", b.release('2'), gone)
			}
		}
	})
	b := &board{d: KeyDecider{AltTab: true}}
	b.press(vkLAlt)
	for _, vk := range []uint16{vkTab, vkRight, vkEsc} {
		if b.press(vk); !b.d.Half() {
			t.Fatalf("key %#x isn't taken", vk)
		}
		b.d.Missed(vk)
		want(t, "the release", b.release(vk), pass)
	}
}

func TestHookWatch(t *testing.T) {
	var w hookWatch
	for i, look := range []struct {
		calls uint64
		input uint32
		gone  bool
	}{
		{0, 100, false}, {0, 200, false}, // never called: only the pointer moves
		{5, 300, false}, {5, 300, false}, // keys, then nobody is there
		{9, 400, false}, {9, 500, true}, // input, and the hook hears none of it
		{9, 600, false}, {9, 700, false}, // once: it is a new one
		{10, 800, false}, {10, 800, false}, {10, 5, true}, // the clock has wrapped
	} {
		if got := w.gone(look.calls, look.input); got != look.gone {
			t.Errorf("look %d: gone %v", i, got)
		}
	}
}

func TestLostKeyUp(t *testing.T) {
	b := &board{d: KeyDecider{AltTab: true}}
	b.press(vkLWin) // Win+L: the lock screen takes both key-ups
	b.press('L')
	b.down = nil
	b.now += 60_000
	want(t, "first tap after", b.press(vkLWin), winDown)
	want(t, "first tap after, up", b.release(vkLWin), KeyVerdict{Nothing: true, Msg: KeyToggle})

	b.press(vkLAlt)
	b.press(vkTab)
	b.down = nil // a UAC prompt took Alt's
	want(t, "the next key ends the choosing", b.press('A'), KeyVerdict{Msg: KeyCancel})
	want(t, "tab types again", b.press(vkTab), pass)

	b = &board{now: ^uint32(0) - 30} // the clock wraps while Win is held
	b.press(vkLWin)
	b.press(vkLWin)
	want(t, "over the wrap", b.release(vkLWin), KeyVerdict{Nothing: true, Msg: KeyToggle})
}

func TestReset(t *testing.T) {
	b := &board{d: KeyDecider{AltTab: true}}
	b.press(vkLWin)
	b.d.Reset()
	want(t, "up after a pause", b.release(vkLWin), pass)
	if !b.d.AltTab {
		t.Error("Reset lost the style")
	}
}

// styles runs a test for style D's decider and the others'.
func styles(t *testing.T, f func(t *testing.T, altTab bool)) {
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprint("AltTab ", on), func(t *testing.T) { f(t, on) })
	}
}

func TestWinPanels(t *testing.T) {
	styles(t, func(t *testing.T, altTab bool) {
		for vk, m := range map[uint16]KeyMsg{vkA: KeyActions, vkN: KeyNotices, vkTab: KeyOverview} {
			for _, win := range []uint16{vkLWin, vkRWin} {
				b := &board{d: KeyDecider{AltTab: altTab}}
				for range 2 {
					want(t, "Win", b.press(win), winDown)
					want(t, "the key", b.press(vk), taken(m, 0))
					want(t, "a repeat", b.press(vk), gone)
					want(t, "its release", b.release(vk), gone)
					want(t, "again while Win is held", b.press(vk), taken(m, 0))
					want(t, "its release", b.release(vk), gone)
					want(t, "Win up", b.release(win), pass)
					want(t, "the key alone", b.press(vk), pass)
					want(t, "the key alone, up", b.release(vk), pass)
				}
				// Win first: the key goes on repeating, and types nothing.
				b.press(win)
				b.press(vk)
				want(t, "Win up first", b.release(win), pass)
				want(t, "a repeat after it", b.press(vk), gone)
				want(t, "the release after it", b.release(vk), gone)
				want(t, "the key alone", b.press(vk), pass)
				b.release(vk)

				for _, mod := range []uint16{vkLShift, vkLCtrl, vkLAlt} { // Windows'
					b.press(win)
					want(t, "a modifier", b.press(mod), winOver)
					want(t, "with a modifier", b.press(vk), pass)
					b.release(mod)
					want(t, "it repeats without the modifier", b.press(vk), pass)
					want(t, "and goes up", b.release(vk), pass)
					want(t, "Win up", b.release(win), pass)
				}
			}
		}
	})
}

func TestWinNumbers(t *testing.T) {
	styles(t, func(t *testing.T, altTab bool) {
		b := &board{d: KeyDecider{AltTab: altTab}}
		want(t, "Win", b.press(vkLWin), winDown)
		for i, vk := range []uint16{'1', '2', '3', '4', '5', '6', '7', '8', '9', '0'} {
			want(t, "number", b.press(vk), taken(KeyApp, uint8(i+1)))
			want(t, "it repeats", b.press(vk), gone)
			want(t, "it goes up", b.release(vk), gone)
			b.now += 5000 // Win doesn't repeat any more, and is held all the same
		}
		want(t, "the end of the numbers", b.release(vkLWin), winOver)
		want(t, "a number alone", b.press('1'), pass)
		b.release('1')

		b.press(vkRWin)
		want(t, "Shift", b.press(vkLShift), winOver)
		want(t, "another one", b.press('0'), taken(KeyAppNew, 10))
		want(t, "another one, up", b.release('0'), gone)
		b.release(vkLShift)
		want(t, "after Shift", b.press('3'), taken(KeyApp, 3))
		b.release('3')
		want(t, "over already", b.release(vkRWin), pass)

		// Two at once, let go in either order.
		b.press(vkLWin)
		b.press('1')
		want(t, "the second", b.press('2'), taken(KeyApp, 2))
		want(t, "the first up", b.release('1'), gone)
		want(t, "Win up", b.release(vkLWin), winOver)
		want(t, "the second up", b.release('2'), gone)

		b.press(vkLWin)
		b.press('1')
		b.release('1')
		want(t, "another key ends it", b.press('E'), winOver)
		want(t, "a number after that", b.press('2'), taken(KeyApp, 2))
		b.release('2')
		b.release('E')
		want(t, "once", b.release(vkLWin), pass)
		for vk := uint16(0x60); vk <= 0x69; vk++ {
			b.press(vkLWin)
			want(t, "the number pad", b.press(vk), winOver)
			want(t, "the number pad, up", b.release(vk), pass)
			b.release(vkLWin)
		}
	})
}

func TestOtherWinKeysPass(t *testing.T) {
	styles(t, func(t *testing.T, altTab bool) {
		for _, mods := range [][]uint16{nil, {vkLShift}, {vkRShift}, {vkLCtrl}, {vkLAlt}, {vkRAlt}, {vkLCtrl, vkLShift}, {vkLCtrl, vkLAlt}} {
			for vk := uint16(1); vk <= 254; vk++ {
				shifted := len(mods) == 1 && (mods[0] == vkLShift || mods[0] == vkRShift)
				if vk == vkLWin || winKey(vk) != 0 && (mods == nil || shifted && vk >= vk0 && vk <= vk9) {
					continue
				}
				b := &board{d: KeyDecider{AltTab: altTab}}
				want(t, "Win", b.press(vkLWin), winDown)
				var got []KeyVerdict
				for _, k := range mods {
					got = append(got, b.press(k))
				}
				got = append(got, b.press(vk), b.press(vk), b.release(vk))
				for _, k := range mods {
					got = append(got, b.release(k))
				}
				got = append(got, b.release(vkLWin))
				overs := 0
				for _, v := range got {
					if v == winOver {
						overs++
					} else if v != pass {
						t.Fatalf("key %#x with %#x: %+v", vk, mods, got)
					}
				}
				if overs != 1 || got[0] != winOver {
					t.Fatalf("key %#x with %#x: told %d times that it is over: %+v", vk, mods, overs, got)
				}
			}
		}
	})
}

// TestNothingStuck types at random, with releases that get lost, pauses and keys of programs, and looks at it from the app
// in front, from Windows' Start and from the shell.
func TestNothingStuck(t *testing.T) {
	keys := []uint16{vkLWin, vkLWin, vkRWin, vkA, vkN, vkTab, '1', '2', '0', 'E', vkEsc, vkLeft, vkRight, vkLShift, vkLCtrl, vkLAlt, vkLAlt, 0x61}
	styles(t, func(t *testing.T, altTab bool) {
		combos, tapped := 0, 0
		for seed := range uint64(300) {
			r := rand.New(rand.NewPCG(seed, 7))
			b := &board{d: KeyDecider{AltTab: altTab}, down: map[uint16]bool{}}
			swallowed := map[uint16]bool{} // of the keys that are down
			var last uint16                // only this one can repeat
			var trail []string
			paused, numbers := false, false
			start, shut := false, false // Win's release would open Start now; it must not
			fail := func(what string) {
				t.Helper()
				t.Fatalf("seed %d: %s\n%v", seed, what, trail[max(0, len(trail)-25):])
			}
			told := func(v KeyVerdict) {
				switch v.Msg {
				case KeyWinDown:
					numbers = true
				case KeyWinOver:
					if !numbers {
						fail("over twice")
					}
					numbers = false
				case KeyToggle, KeyActions, KeyNotices, KeyOverview:
					numbers = false
				}
				if b.d.owe == KeyNone && numbers != b.d.numbers {
					fail("the shell and the decider differ about the numbers")
				}
			}
			play := func(vk uint16, up bool) KeyVerdict {
				b.now += 20
				e := KeyEvent{VK: vk, Up: up, Time: b.now, Ctrl: b.down[vkLCtrl], Alt: b.down[vkLAlt], Shift: b.down[vkLShift], Win: b.down[vkLWin] || b.down[vkRWin]}
				do := b.d.Decide
				if paused {
					do = b.d.Through
				}
				v := do(e)
				trail = append(trail, fmt.Sprintf("%#x up=%v paused=%v %+v", vk, up, paused, v))
				isWin := vk == vkLWin || vk == vkRWin
				switch {
				case !isWin:
				case v.Swallow:
					fail("Win was swallowed")
				case !up && !e.Win:
					start, shut = true, false
				}
				if v.Nothing || !up && !v.Swallow && !isWin || !up && isWin && e.Win && !b.down[vk] {
					start = false
				}
				if winKey(vk) != 0 && v.Nothing {
					combos++
					shut = true
				}
				if isWin && up {
					if v.Msg == KeyToggle {
						tapped++
						shut = true
					}
					if start && shut {
						fail("Start opens")
					}
					if start && !paused && b.d.lone {
						fail("a lone tap was missed")
					}
				}
				told(v)
				return v
			}
			for range 400 {
				vk := keys[r.IntN(len(keys))]
				if last != 0 && r.IntN(3) == 0 { // a key is mostly let go before the next one
					vk = last
				}
				switch {
				case r.IntN(40) == 0:
					paused = !paused
				case r.IntN(25) == 0:
					v := b.d.Decide(KeyEvent{VK: vk, Up: r.IntN(2) == 0, Injected: true, Time: b.now})
					trail = append(trail, fmt.Sprintf("%#x injected %+v", vk, v))
					if v.Swallow || v.Nothing {
						fail("a program's key was taken")
					}
					told(v)
					if vk != vkNothing {
						start = false
					}
				case !b.down[vk]:
					held := b.down[vkLWin] || b.down[vkRWin] || b.down[vkLAlt]
					v := play(vk, false)
					if v.Swallow && (!held || paused) {
						fail("taken without Win or Alt, or in a pause")
					}
					b.down[vk], swallowed[vk], last = true, v.Swallow, vk
				case vk == last && r.IntN(2) == 0:
					if v := play(vk, false); v.Swallow != swallowed[vk] {
						fail("a repeat doesn't go where its press went")
					}
				case r.IntN(12) == 0: // a UAC prompt takes the release, and time
					b.down[vk], last = false, 0
					b.now += 3000
					trail = append(trail, fmt.Sprintf("%#x lost", vk))
				default:
					if v := play(vk, true); v.Swallow != swallowed[vk] {
						fail("a release doesn't go where its press went")
					}
					if b.down[vk] = false; last == vk {
						last = 0
					}
				}
			}
			paused = false
			for _, vk := range keys {
				if b.down[vk] {
					if v := play(vk, true); v.Swallow != swallowed[vk] {
						fail("stuck at the end")
					}
					b.down[vk] = false
				}
			}
			for range 2 { // nothing is held: every key types, and nothing is left to say
				for _, vk := range []uint16{'E', vkA, '1', vkTab, vkEsc, vkLeft} {
					if v := play(vk, false); v.Swallow {
						fail("a key alone was taken")
					}
					if v := play(vk, true); v.Swallow {
						fail("a release alone was taken")
					}
				}
			}
			if numbers || b.d.owe != KeyNone {
				fail("the numbers stay")
			}
		}
		if combos < 1000 || tapped < 50 {
			t.Errorf("only %d combinations and %d lone taps were tried", combos, tapped)
		}
	})
}

// A key the shell took just before a full-screen app came goes nowhere to its end; all else passes, and nothing is taken.
func TestPauseBetweenPressAndRelease(t *testing.T) {
	d := KeyDecider{AltTab: true}
	ev := func(vk uint16, up, alt, win bool, at uint32) KeyEvent {
		return KeyEvent{VK: vk, Up: up, Alt: alt, Win: win, Time: at}
	}
	d.Decide(ev(vkLWin, false, false, false, 10))
	want(t, "Win+1", d.Decide(ev('1', false, false, true, 20)), taken(KeyApp, 1))
	want(t, "a repeat in the pause", d.Through(ev('1', false, false, false, 40)), KeyVerdict{Swallow: true, Msg: KeyWinOver})
	want(t, "Win up", d.Through(ev(vkLWin, true, false, false, 50)), pass)
	want(t, "the release", d.Through(ev('1', true, false, false, 60)), gone)
	want(t, "the next press", d.Through(ev('1', false, false, false, 80)), pass)
	want(t, "and its release after the pause", d.Decide(ev('1', true, false, false, 90)), pass)
	want(t, "Win+A in the pause", d.Through(ev(vkLWin, false, false, false, 100)), pass)
	want(t, "Win+A in the pause", d.Through(ev(vkA, false, false, true, 110)), pass)
	want(t, "it repeats after it", d.Decide(ev(vkA, false, false, true, 130)), pass)
	d.Decide(ev(vkA, true, false, true, 140))

	d = KeyDecider{AltTab: true}
	d.Decide(ev(vkLAlt, false, false, false, 10))
	d.Decide(ev(vkTab, false, true, false, 20))
	want(t, "Tab up in the pause", d.Through(ev(vkTab, true, true, false, 40)), gone)
}

// One key can say two things: Alt's release was lost, and the key is the shell's too. The second comes with its release.
func TestTwoMessagesOfOneKey(t *testing.T) {
	b := &board{d: KeyDecider{AltTab: true}}
	b.press(vkLAlt)
	b.press(vkTab)
	b.release(vkTab)
	b.press(vkLWin)
	b.down[vkLAlt] = false
	want(t, "Win+A", b.press(vkA), KeyVerdict{Swallow: true, Nothing: true, Msg: KeyCancel})
	want(t, "its release", b.release(vkA), KeyVerdict{Swallow: true, Msg: KeyActions})
	want(t, "Win up", b.release(vkLWin), pass)

	b.press(vkLAlt)
	b.press(vkTab)
	b.down[vkLAlt], b.down[vkTab] = false, false
	want(t, "Win", b.press(vkLWin), KeyVerdict{Msg: KeyCancel})
	want(t, "Win repeats", b.press(vkLWin), winDown)
}

func TestKeyPanel(t *testing.T) {
	for _, s := range []Style{Float, Bar, Rail, Hub} {
		news := map[Style]string{Float: "news", Bar: "island", Rail: "side", Hub: "news"}[s]
		for m := KeyNone; m <= KeyWinOver; m++ {
			w := map[KeyMsg]string{KeyActions: "actions", KeyNotices: news, KeyOverview: "hub"}[m]
			if got := KeyPanel(s, m); got != w {
				t.Errorf("%s, message %d: %q, want %q", s, m, got, w)
			}
		}
	}
}

func TestDockApps(t *testing.T) {
	a := func(id string, pinned, running bool) App { return App{ID: id, Pinned: pinned, Running: running} }
	ids := func(l []App) (out []string) {
		for _, x := range l {
			out = append(out, x.ID)
		}
		return out
	}
	for what, c := range map[string]struct {
		in   []App
		want []string
	}{
		"nothing":             {nil, nil},
		"in order already":    {[]App{a("p1", true, false), a("p2", true, true), a("r1", false, true)}, []string{"p1", "p2", "r1"}},
		"others in between":   {[]App{a("x", false, false), a("p1", true, true), a("y", false, false), a("r1", false, true), a("z", false, false)}, []string{"p1", "r1"}},
		"a running one first": {[]App{a("r1", false, true), a("p1", true, false), a("r2", false, true), a("p2", true, false)}, []string{"p1", "p2", "r1", "r2"}},
		"only the launcher's": {[]App{a("x", false, false)}, nil},
	} {
		was := slices.Clone(c.in)
		if got := ids(DockApps(State{Apps: c.in})); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", what, got, c.want)
		}
		if !slices.Equal(ids(was), ids(c.in)) {
			t.Errorf("%s: the state was changed", what)
		}
	}
	st := State{Apps: []App{a("p", true, false), a("r", false, true)}}
	if n := testing.AllocsPerRun(100, func() { DockApps(st) }); n != 0 {
		t.Errorf("%v allocations for what is in order", n)
	}
}

func TestDecisionIsFast(t *testing.T) {
	d := KeyDecider{AltTab: true}
	keys := []uint16{vkLWin, vkA, '1', 'E', vkLAlt, vkTab, vkEsc, 'A', vkLShift, vkRight}
	i := 0
	step := func() {
		d.Decide(KeyEvent{VK: keys[i%len(keys)], Up: i/len(keys)%2 == 1, Alt: i%5 == 0, Win: i%3 != 0, Time: uint32(i)})
		i++
	}
	if a := testing.AllocsPerRun(1000, step); a != 0 {
		t.Errorf("%v allocations a key", a)
	}
	var ds []time.Duration
	for range 2000 {
		t0 := time.Now()
		for range 100 {
			step()
		}
		ds = append(ds, time.Since(t0)/100)
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	if p := Percentile(ds, 99); p >= MaxKeyDecision {
		t.Errorf("p99 %v", p)
	}
}
