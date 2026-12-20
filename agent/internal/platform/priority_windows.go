// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "golang.org/x/sys/windows"

// SetAbovePriority puts this process above normal priority (or back to normal), so another program's heavy work
// (a build, an emulator) can't starve the shared mouse, the sound and the microphone carried for another PC.
func SetAbovePriority(on bool) error {
	class := uint32(windows.NORMAL_PRIORITY_CLASS)
	if on {
		class = windows.ABOVE_NORMAL_PRIORITY_CLASS
	}
	return windows.SetPriorityClass(windows.CurrentProcess(), class)
}
