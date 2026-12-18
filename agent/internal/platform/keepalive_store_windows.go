// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && store

package platform

import "time"

func bootTime() (time.Time, bool) {
	ms, _, _ := procGetTickCount64.Call()
	return bootTimeFrom(time.Duration(ms) * time.Millisecond), true
}

// RefreshKeepAlive: the Store package's own startup task starts Orbit, and its Orbit.exe isn't at the path a
// scheduled task would run, so no keep-running task is made here.
func RefreshKeepAlive() error { return nil }
