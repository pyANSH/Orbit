// SPDX-License-Identifier: GPL-3.0-or-later

package compat

// Mac ↔ Mac: two Orbit PCs of one system. Files keep their names and a .webloc stays one; the shared mouse sends
// Command as Command (ShareMouse.CtrlForCommand off: the peer is a Mac).
//
// The clipboard (text and images) goes across, and with the shared mouse its text and the copied files.
func init() {
	register(Profile{
		Pair:      Pair{Mac, Mac},
		Clipboard: Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
		Files:     Files{LinkExt: ".webloc"},
	})
}
