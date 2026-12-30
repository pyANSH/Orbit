// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"time"
	"unsafe"
)

var (
	procGetLastInputInfo = user32.NewProc("GetLastInputInfo")
	procGetTickCount     = kernel32.NewProc("GetTickCount")
)

// UserIdle is the time since the last keyboard or mouse input in this session (0 if unknown).
func UserIdle() time.Duration {
	li := struct{ Size, Time uint32 }{Size: 8}
	if r, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&li))); r == 0 {
		return 0
	}
	now, _, _ := procGetTickCount.Call()
	return time.Duration(uint32(now)-li.Time) * time.Millisecond
}

// IdleKnown: UserIdle can tell here.
func IdleKnown() bool { return true }
