// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package server

import "time"

var shareClockFrom = time.Now()

// shareClock is a steady clock for the shared mouse's positions (Windows needs one of its own, shareglide_windows.go).
func shareClock() time.Duration { return time.Since(shareClockFrom) }
