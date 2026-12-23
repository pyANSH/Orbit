// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"encoding/binary"
	"runtime"

	"golang.org/x/sys/unix"
)

// loadNow: macOS keeps a load average (the last minute's) and how much memory is free in percent.
func loadNow() Load {
	l := Load{CPU: -1}
	if b, err := unix.SysctlRaw("vm.loadavg"); err == nil && len(b) >= 24 { // three 32-bit averages, padding, their scale
		if scale := binary.LittleEndian.Uint64(b[16:24]); scale > 0 {
			l.CPU = float64(binary.LittleEndian.Uint32(b[:4])) / float64(scale) / float64(runtime.NumCPU())
		}
	}
	if n, err := unix.SysctlUint64("hw.memsize"); err == nil {
		l.All = int64(n)
		if pct, err := unix.SysctlUint32("kern.memorystatus_level"); err == nil {
			l.Free = l.All / 100 * int64(min(pct, 100))
		}
	}
	return l
}
