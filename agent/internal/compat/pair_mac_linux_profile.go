// SPDX-License-Identifier: GPL-3.0-or-later

package compat

// Mac ↔ Linux: to the Mac, a .url becomes a .webloc; to Linux, files go as they are. The Mac's shared mouse sends
// Command shortcuts as Ctrl ones to Linux (ShareMouse.CtrlForCommand); Linux's capture sends keys as they are.
//
// The clipboard (text and images) goes across, and with the shared mouse its text and the copied files.
func init() {
	registerBoth(
		Profile{
			Pair:       Pair{Mac, Linux},
			Clipboard:  Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
			ShareMouse: ShareMouse{CtrlForCommand: true},
		},
		Profile{
			Pair:      Pair{Linux, Mac},
			Clipboard: Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
			Files:     Files{LinkExt: ".webloc"},
		},
	)
}
