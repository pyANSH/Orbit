// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin

package platform

// IslandInCapture: there is no island on Linux, so nothing of it can be in a screen share.
func IslandInCapture(inShare bool) bool { return false }
