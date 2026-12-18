// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Orbit keeps running (PROTOCOL 5.3): with "Start with Windows" / "Open at login" on, a per-user job of the
// system's own starts "Orbit --keepalive" every minute (Windows: a scheduled task; a Mac: a launch agent). That
// start does nothing while Orbit runs, and nothing after the person chose Quit Orbit, until the PC starts again
// or they open Orbit themselves. So Orbit comes back after a crash, an update or a kill, and only the person turns
// it off: Quit, or Orbit's own off switch and pause (which keep it running, doing nothing).

// quitMark is the file that says the person quit Orbit, holding the PC's start time then (Unix seconds).
func quitMark() string { return filepath.Join(DataDir(), "quit-by-person") }

// MarkQuit notes that the person quit Orbit: --keepalive doesn't start it again until the PC restarts.
func MarkQuit() {
	b, ok := bootTime()
	if !ok {
		return
	}
	os.WriteFile(quitMark(), []byte(strconv.FormatInt(b.Unix(), 10)), 0o600)
}

// ClearQuit forgets a Quit: Orbit was started on purpose.
func ClearQuit() { os.Remove(quitMark()) }

// QuitSinceBoot: the person quit Orbit since this PC started.
func QuitSinceBoot() bool {
	raw, err := os.ReadFile(quitMark())
	if err != nil {
		return false
	}
	at, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	b, ok := bootTime()
	if err != nil || !ok {
		return false
	}
	d := b.Unix() - at
	return d > -120 && d < 120 // the start time read twice differs by the clock's drift
}

// bootTimeFrom is the PC's start time given how long it has been up.
func bootTimeFrom(up time.Duration) time.Time { return time.Now().Add(-up).Truncate(time.Second) }
