// SPDX-License-Identifier: GPL-3.0-or-later

package compat

// Windows ↔ Windows: two Orbit PCs of one system. The shared mouse, screen sharing and files work as between any
// two PCs (by role); file names are already Windows' own on both sides, and a Windows peer gets them made fit for
// Windows anyway (a no-op for names that came from Windows).
//
// The clipboard (text and images) goes across, and with the shared mouse its text and the copied files.
func init() {
	register(Profile{
		Pair:       Pair{Windows, Windows},
		ShareMouse: ShareMouse{Around: true},
		Clipboard:  Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
		Files:      Files{WindowsNames: true, LinkExt: ".url"},
	})
}
