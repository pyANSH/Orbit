// SPDX-License-Identifier: GPL-3.0-or-later

package compat

// Linux ↔ Android: the fullest pair. The Android app reports calls, texts and notifications, and this PC controls the
// phone (through the app, or Wireless debugging with adb), so the shared mouse can go onto it as a phone tile.
// The phone is never pushed to through a relay: the app keeps its own connection. Files to a phone keep their
// names (crossfs.go only renames for a PC).
//
// On Linux the shared mouse needs the input udev rule first (sharemouse_needs.go); that is this PC's alone, not the pair's.
//
// The clipboard (text and images) goes to the phone, whose app keeps its connection; with the shared mouse on the
// phone its text goes along too, copied files don't.
func init() {
	register(Profile{
		Pair:         Pair{Linux, Android},
		Clipboard:    Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true},
		ShareMouse:   ShareMouse{PhoneTarget: true},
		PhoneControl: true,
	})
}
