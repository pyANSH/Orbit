// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "golang.org/x/sys/unix"

// IslandInCapture: the islands may be seen in screen shares: the owner wants them there (island.inShare), or this
// macOS doesn't keep them out: from 15 on, ScreenCaptureKit (what meeting apps share with) doesn't honour a window's
// sharingType.
func IslandInCapture(inShare bool) bool {
	if inShare {
		return true
	}
	v, err := unix.Sysctl("kern.osproductversion")
	return err != nil || macMajor(v) >= 15
}
