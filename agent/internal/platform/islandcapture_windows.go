// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "golang.org/x/sys/windows"

// IslandInCapture: the islands may be seen in screen shares: the owner wants them there (island.inShare), or this
// Windows can't leave a window out of captures (WDA_EXCLUDEFROMCAPTURE needs Windows 10 2004, build 19041).
func IslandInCapture(inShare bool) bool {
	return inShare || windows.RtlGetVersion().BuildNumber < 19041
}
