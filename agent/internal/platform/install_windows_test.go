// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && !store

package platform

import "testing"

func TestSafeToDelete(t *testing.T) {
	for dir, want := range map[string]bool{
		`C:\Users\you\AppData\Local\Programs\Orbit`: true,
		`C:\Users\you\AppData\Roaming\Orbit`:        true,
		`C:\Users\you\AppData\Local\Orbit\`:         true,
		`C:\Orbit`:                                  false,
		`Programs\Orbit`:                            false,
		`Orbithread`:                                   false,
		`C:\Users\you\AppData\Local`:                false,
	} {
		if got := safeToDelete(dir); got != want {
			t.Errorf("safeToDelete(%s) = %v", dir, got)
		}
	}
}
