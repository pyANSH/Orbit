// SPDX-License-Identifier: GPL-3.0-or-later

package compat

// Windows ↔ Linux: to Windows, names are made fit for Windows and a link file becomes a .url; to Linux, files go
// as they are.
//
// The clipboard (text and images) goes across, and with the shared mouse its text and the copied files.
func init() {
	registerBoth(
		Profile{
			Pair:      Pair{Windows, Linux},
			Clipboard: Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
		},
		Profile{
			Pair:      Pair{Linux, Windows},
			Clipboard: Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
			Files:     Files{WindowsNames: true, LinkExt: ".url"},
		},
	)
}
