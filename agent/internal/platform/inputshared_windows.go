// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// ShareInputEvents injects the shared mouse and keyboard of another of the person's own PCs. Unlike
// SendInputEvents it never asks pointerWatch: that check guesses at a game's anti-cheat from moves that seem not to
// land, and a guess must not throw the person's own mouse back to the other PC while a full-screen overlay (the
// snipping tool, Search, a video) is in front. The input always goes out.
func ShareInputEvents(m Monitor, evs []InputEvent) error {
	pointer.Lock()
	defer pointer.Unlock()
	return sendInputs(m, evs)
}

// shareAdminSeen caches ShareNeedsAdmin for a moment: it is asked for every event the other PC sends.
var shareAdminSeen struct {
	sync.Mutex
	at   time.Time
	need bool
}

// ShareNeedsAdmin reports whether input from this (unelevated) process can't reach what takes it now: a UAC prompt
// or the sign-in screen (the secure desktop: SendInput fails), or a window run as administrator in front (Windows
// drops the input without saying so). The admin helper's input reaches both.
func ShareNeedsAdmin() bool {
	c := &shareAdminSeen
	c.Lock()
	defer c.Unlock()
	if now := time.Now(); now.Sub(c.at) >= 100*time.Millisecond {
		c.at, c.need = now, shareNeedsAdminNow()
	}
	return c.need
}

func shareNeedsAdminNow() bool {
	if !normalDesktop() {
		return true
	}
	if windows.GetCurrentProcessToken().IsElevated() {
		return false
	}
	fg := windows.GetForegroundWindow()
	if fg == 0 {
		return false
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(fg, &pid); err != nil || pid == uint32(os.Getpid()) {
		return false
	}
	return procElevated(pid)
}
