// SPDX-License-Identifier: GPL-3.0-or-later

package orbitsaver

// Link keeps Orbit power saver and the system's battery saver together: turning either on turns the other on
// (whichever was first). Turning one off turns off the other only when the link turned that one on: Orbit power saver
// that is on WhySystem, the system's saver the link switched on in this process. It reacts to changes only (an edge
// between two readings), and what it switches it counts as already seen, so its own switch never comes back to it.
type Link struct {
	started   bool
	orbit     bool // as last seen, or as the link set it
	sys       bool
	sysByLink bool // the link turned the system's saver on
}

// Act is what Step asks for on one side.
type Act int

const (
	Keep Act = iota
	TurnOn
	TurnOff
)

// Step takes a reading: Orbit power saver (orbitByLink: it is on WhySystem) and the system's saver. The first reading
// only remembers, except Orbit power saver on WhySystem with the system's saver off (it went off while Orbit was not
// running): that turns Orbit's off too.
func (l *Link) Step(orbit, orbitByLink, sys bool) (orbitAct, sysAct Act) {
	if !l.started {
		l.started, l.orbit, l.sys = true, orbit, sys
		if orbit && orbitByLink && !sys {
			l.orbit = false
			return TurnOff, Keep
		}
		return Keep, Keep
	}
	orbitRose, orbitFell := orbit && !l.orbit, !orbit && l.orbit
	sysRose, sysFell := sys && !l.sys, !sys && l.sys
	l.orbit, l.sys = orbit, sys
	if !sys {
		l.sysByLink = false
	}
	switch {
	case orbitRose && !sys && !sysFell:
		l.sys, l.sysByLink = true, true
		return Keep, TurnOn
	case sysRose && !orbit && !orbitFell:
		l.orbit = true
		return TurnOn, Keep
	case orbitFell && sys && l.sysByLink:
		l.sys, l.sysByLink = false, false
		return Keep, TurnOff
	case sysFell && orbit && orbitByLink:
		l.orbit = false
		return TurnOff, Keep
	}
	return Keep, Keep
}

// Failed undoes what Step counted as done on the system's side when switching it didn't work: the next reading
// then sees the system's saver as it is, not as a change.
func (l *Link) Failed(sys bool) {
	l.sys = sys
	if !sys {
		l.sysByLink = false
	}
}
