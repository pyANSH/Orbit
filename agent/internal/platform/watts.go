// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"regexp"
	"strconv"
)

// ErrNoWatts: this computer doesn't report what it draws (a desktop, or a Windows laptop on its charger).
var ErrNoWatts = errors.New("this computer doesn’t report its power")

var systemLoadRe = regexp.MustCompile(`"SystemLoad"=(\d+)`)

// parseSystemLoad reads the whole Mac's draw from `ioreg -rn AppleSmartBattery` (milliwatts).
func parseSystemLoad(out string) (float64, error) {
	m := systemLoadRe.FindStringSubmatch(out)
	if m == nil {
		return 0, ErrNoWatts
	}
	mw, err := strconv.ParseFloat(m[1], 64)
	if err != nil || mw <= 0 || mw > 1e6 {
		return 0, ErrNoWatts
	}
	return mw / 1000, nil
}
