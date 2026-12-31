// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "unsafe"

var procPowerInformation = powrprof.NewProc("CallNtPowerInformation")

// systemBatteryState is SYSTEM_BATTERY_STATE.
type systemBatteryState struct {
	ACOnLine, BatteryPresent, Charging, Discharging bool
	Spare                                           [4]byte
	MaxCapacity, RemainingCapacity                  uint32
	Rate                                            int32 // mW, negative while discharging
	EstimatedTime, DefaultAlert1, DefaultAlert2     uint32
}

// SystemWatts is what the laptop draws from its battery. On the charger Windows doesn't say.
func SystemWatts() (float64, error) {
	const batteryState = 5
	var b systemBatteryState
	r, _, _ := procPowerInformation.Call(batteryState, 0, 0, uintptr(unsafe.Pointer(&b)), unsafe.Sizeof(b))
	if r != 0 || !b.Discharging || b.Rate >= 0 || b.Rate < -1e6 {
		return 0, ErrNoWatts
	}
	return float64(-b.Rate) / 1000, nil
}
