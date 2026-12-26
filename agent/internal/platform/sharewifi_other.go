// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin

package platform

import "time"

const (
	SteadyWiFiAsks  = false
	SteadyWiFiEvery = time.Minute
	SteadyWiFiKeep  = time.Minute
)

func SteadyWiFiAllow() error { return nil }

// SteadyWiFi: Linux has nothing an app may ask for (see sharewifi_windows.go and sharewifi_darwin.go).
func SteadyWiFi(bool) error { return nil }
