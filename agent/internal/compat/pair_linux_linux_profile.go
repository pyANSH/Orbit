// SPDX-License-Identifier: GPL-3.0-or-later

package compat

// Linux ↔ Linux: two Orbit PCs of one system. Files keep their names and link files go as they are (Linux has no
// web link file of its own).
//
// The clipboard (text and images) goes across, and with the shared mouse its text and the copied files.
func init() {
	register(Profile{
		Pair:      Pair{Linux, Linux},
		Clipboard: Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
	})
}
