// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "time"

// SystemWatts is what the whole Mac draws right now, screen included.
func SystemWatts() (float64, error) {
	out, err := tool(3*time.Second, "/usr/sbin/ioreg", "-rn", "AppleSmartBattery")
	if err != nil {
		return 0, err
	}
	return parseSystemLoad(out)
}
