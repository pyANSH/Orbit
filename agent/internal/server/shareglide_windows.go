// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procQueryCounter     = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
	procQueryCounterFreq = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryPerformanceFrequency")
)

// shareCounter is the performance counter per second (fixed from boot on).
var shareCounter = func() int64 {
	var f int64
	procQueryCounterFreq.Call(uintptr(unsafe.Pointer(&f)))
	return max(f, 1)
}()

// shareClock is a steady clock for the shared mouse's positions. Go's own only moves with the system's tick on
// Windows, up to 15.6 ms at a time: as long as the lateness it is there to measure, and longer than a glide's step.
func shareClock() time.Duration {
	var n int64
	procQueryCounter.Call(uintptr(unsafe.Pointer(&n)))
	return time.Duration(n/shareCounter)*time.Second + time.Duration(n%shareCounter)*time.Second/time.Duration(shareCounter)
}
