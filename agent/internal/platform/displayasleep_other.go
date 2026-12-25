// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package platform

// DisplayAsleep is only known on a Mac, where a sleeping display can't be shared.
func DisplayAsleep() bool { return false }
