// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// mxLookAccent is the accent in look l on the Mac's dark or light island: the user's own colour made readable on it
// (legibleAccent), else fallback (the art's or the system's).
func mxLookAccent(l IslandLook, dark bool, fallback uint32) uint32 {
	if l.Accent == 0 {
		return fallback
	}
	body := uint32(0xF2F2F7)
	if dark {
		body = 0x1C1C1E
	}
	return legibleAccent(l.Accent, body, dark)
}
