// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"strconv"
	"strings"
	"time"
)

// Load is how busy this computer is and the memory it has left, for choosing where heavy work runs (PROTOCOL 61).
type Load struct {
	CPU  float64 // how much of the processor is in use, 0..1 (-1: not known)
	Free int64   // bytes of memory a program could still get (0: not known)
	All  int64   // … of all of it
}

// loadLook is how long the processor is watched for LoadNow, where the system counts time and not a load.
const loadLook = 250 * time.Millisecond

// LoadNow measures it (it takes up to loadLook).
func LoadNow() Load {
	l := loadNow()
	if l.CPU > 1 {
		l.CPU = 1
	}
	return l
}

// cpuShare is the part of the time between two readings of (busy, all) that was busy.
func cpuShare(busy0, all0, busy1, all1 uint64) float64 {
	if all1 <= all0 || busy1 < busy0 {
		return -1
	}
	return float64(busy1-busy0) / float64(all1-all0)
}

// parseProcStat reads the first line of Linux' /proc/stat: the time all processors spent busy, and in all.
func parseProcStat(s string) (busy, all uint64) {
	line, _, _ := strings.Cut(s, "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0
	}
	for i, x := range f[1:] {
		if i >= 8 { // guest time is in user time already
			break
		}
		n, _ := strconv.ParseUint(x, 10, 64)
		all += n
		if i != 3 && i != 4 { // idle, waiting for a disk
			busy += n
		}
	}
	return busy, all
}

// parseMeminfo reads Linux' /proc/meminfo: the memory available and all of it, in bytes.
func parseMeminfo(s string) (free, all int64) {
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemAvailable:":
			free = n << 10
		case "MemTotal:":
			all = n << 10
		}
	}
	return free, all
}
