// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin

package platform

import "time"

func bootTime() (time.Time, bool) { return time.Time{}, false }

// RefreshKeepAlive: the service manager (systemd) keeps Orbit running here.
func RefreshKeepAlive() error { return nil }
