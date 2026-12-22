// SPDX-License-Identifier: GPL-3.0-or-later

package sharemouse

// Keys mode (SHAREX-CONTRACT 2): on a system that doesn't let Orbit see the pointer reach a screen edge (Linux under
// Wayland), the person sends the mouse to a device with Ctrl+Alt+arrow. Jump is that press: it goes to the device
// placed on that side of the screen the pointer is on, else of the primary screen, and enters at the middle of the
// device's side that faces this PC. Coming back is the same as everywhere (the facing side, Ctrl+Alt+Esc, …).

// Jump moves the mouse to the device placed on side of the screen p is on (known false, p on no screen or no device
// on that side there: of the primary screen). Among several devices on that side, the one whose stretch holds p
// (else the nearest to it; p unknown: the nearest to the middle of the edge). It reports whether the mouse went.
// It doesn't go while away, blocked, in the cool-down after coming back, or when side isn't one of the four.
func (m *Machine) Jump(side Edge, p Point, known bool) bool {
	m.mu.Lock()
	defer m.unlock()
	if m.phase == Away || !ValidEdge(side) || m.blocked != "" {
		return false
	}
	now := m.clock.Now()
	if now.Before(m.cooldown) {
		return false
	}
	t := m.jumpTarget(side, p, known)
	if t == nil {
		return false
	}
	m.cross(t, t.Link.middle(), now, false)
	return m.phase == Away
}

// jumpTarget picks the target for Jump (nil: none on that side).
func (m *Machine) jumpTarget(side Edge, p Point, known bool) *Target {
	onScreen := -1 // Index of the screen p is on
	if known {
		for _, t := range m.targets {
			if s := t.Link.Screen; t.Link.On == "" && p.X >= s.X && p.X < s.X+s.W && p.Y >= s.Y && p.Y < s.Y+s.H {
				onScreen = s.Index
				break
			}
		}
	}
	pick := func(match func(Screen) bool, at func(Link) int) *Target {
		var best *Target
		bestD := 0
		for i := range m.targets {
			l := m.targets[i].Link
			if l.On != "" || l.Edge != side || !match(l.Screen) {
				continue
			}
			a := at(l)
			d := 0
			switch {
			case a < l.Span.From:
				d = l.Span.From - a
			case a >= l.Span.To:
				d = a - l.Span.To + 1
			}
			if best == nil || d < bestD {
				best, bestD = &m.targets[i], d
			}
		}
		return best
	}
	if onScreen >= 0 {
		if t := pick(func(s Screen) bool { return s.Index == onScreen }, func(l Link) int { return l.along(p) }); t != nil {
			return t
		}
	}
	// The primary screen: the links carry their screen, and the primary one says so (none of the placed screens
	// being primary, the arrangement put the device on a screen the person chose: any screen will do then).
	mid := func(l Link) int { return edgeStart(l.Screen, l.Edge) + EdgeLen(l.Screen, l.Edge)/2 }
	if t := pick(func(s Screen) bool { return s.Primary }, mid); t != nil {
		return t
	}
	if !hasPrimary(m.targets) {
		return pick(func(Screen) bool { return true }, mid)
	}
	return nil
}

func hasPrimary(ts []Target) bool {
	for _, t := range ts {
		if t.Link.Screen.Primary {
			return true
		}
	}
	return false
}

// middle is the point of the link's stretch, on the screen's outermost pixel line, whose Enter is the middle of
// the device's facing side.
func (l Link) middle() Point {
	a := (l.Span.From + l.Span.To) / 2
	s := l.Screen
	switch l.Edge {
	case Left:
		return Point{s.X, a}
	case Right:
		return Point{s.X + s.W - 1, a}
	case Top:
		return Point{a, s.Y}
	}
	return Point{a, s.Y + s.H - 1}
}
