// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

import "syscall"

// PIDAlive: a process with this id is running.
func PIDAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM // EPERM: it exists, we just may not signal it
}
