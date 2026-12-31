// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "testing"

func TestParseSystemLoad(t *testing.T) {
	if w, err := parseSystemLoad(`"PowerTelemetryData" = {"SystemPowerIn"=35211,"SystemLoad"=35036,"BatteryPower"=0}`); err != nil || w != 35.036 {
		t.Errorf("got %v %v", w, err)
	}
	for _, out := range []string{"", `"SystemLoad"=0`} {
		if _, err := parseSystemLoad(out); err != ErrNoWatts {
			t.Errorf("%q: %v", out, err)
		}
	}
}
