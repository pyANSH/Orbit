// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"time"
)

func loadNow() Load {
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	b0, a0 := parseProcStat(read("/proc/stat"))
	time.Sleep(loadLook)
	b1, a1 := parseProcStat(read("/proc/stat"))
	l := Load{CPU: cpuShare(b0, a0, b1, a1)}
	l.Free, l.All = parseMeminfo(read("/proc/meminfo"))
	return l
}
