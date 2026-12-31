// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin && !windows

package platform

// SystemWatts: only a Mac or Windows laptop tells.
func SystemWatts() (float64, error) { return 0, ErrNoWatts }
