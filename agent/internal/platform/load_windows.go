// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
)

// systemTimes is the time all processors spent busy, and in all.
func systemTimes() (busy, all uint64) {
	var idle, kernel, user windows.Filetime
	if r, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user))); r == 0 {
		return 0, 0
	}
	n := func(f windows.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
	all = n(kernel) + n(user) // kernel time has the idle time in it
	return all - n(idle), all
}

type memoryStatusEx struct {
	length, load                                                              uint32
	totalPhys, availPhys, totalPage, availPage, totalVirt, availVirt, availEx uint64
}

func loadNow() Load {
	b0, a0 := systemTimes()
	time.Sleep(loadLook)
	b1, a1 := systemTimes()
	l := Load{CPU: cpuShare(b0, a0, b1, a1)}
	m := memoryStatusEx{length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r != 0 {
		l.Free, l.All = int64(m.availPhys), int64(m.totalPhys)
	}
	return l
}
