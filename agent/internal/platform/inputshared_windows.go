// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// ShareInputEvents injects the shared mouse and keyboard of another of the person's own PCs. Unlike
// SendInputEvents it never asks pointerWatch: that check guesses at a game's anti-cheat from moves that seem not to
// land, and a guess must not throw the person's own mouse back to the other PC while a full-screen overlay (the
// snipping tool, Search, a video) is in front. The input always goes out.
func ShareInputEvents(m Monitor, evs []InputEvent) error {
	pointer.Lock()
	defer pointer.Unlock()
	return sendInputs(m, evs)
}
