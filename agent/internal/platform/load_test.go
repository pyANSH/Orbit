// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"math"
	"runtime"
	"testing"
)

func TestLoadParse(t *testing.T) {
	b0, a0 := parseProcStat("cpu  100 0 50 800 50 0 0 0 7 0\ncpu0 1 2 3")
	if b0 != 150 || a0 != 1000 {
		t.Fatalf("%d of %d", b0, a0)
	}
	b1, a1 := parseProcStat("cpu  150 0 75 850 75 0 0 0 7 0\n")
	if got := cpuShare(b0, a0, b1, a1); math.Abs(got-0.5) > 1e-9 {
		t.Fatalf("share %v", got)
	}
	if cpuShare(b1, a1, b1, a1) != -1 || cpuShare(b1, a1, b0, a0) != -1 {
		t.Fatal("no time went by: not known")
	}
	if b, a := parseProcStat("nothing"); b != 0 || a != 0 {
		t.Fatal(b, a)
	}
	if free, all := parseMeminfo("MemTotal:  2048 kB\nMemFree: 1 kB\nMemAvailable:   1024 kB\n"); free != 1<<20 || all != 2<<20 {
		t.Fatal(free, all)
	}
}

func TestLoadNow(t *testing.T) {
	switch runtime.GOOS {
	case "linux", "windows", "darwin":
	default:
		t.Skip("not here")
	}
	if l := LoadNow(); l.CPU < 0 || l.CPU > 1 || l.Free <= 0 || l.All < l.Free {
		t.Fatalf("%+v", l)
	}
}
