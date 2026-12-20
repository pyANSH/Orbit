// SPDX-License-Identifier: GPL-3.0-or-later

package compat

// Windows ↔ Mac: files and folders become the other system's own (crossfs.go). To Windows, characters Windows
// forbids become full-width twins and a .webloc becomes a .url; to the Mac a .url becomes a .webloc (and the Mac
// turns the twins back into characters, whoever sent them: crossNameHere). The Mac's shared mouse sends Command
// shortcuts as Ctrl ones and its screenshot and desktop keys as Windows' (ShareMouse.CtrlForCommand,
// WindowsShortcuts); Windows' capture sends keys as they are and the Mac maps them (platform/macshare.go macKeyExtra).
//
// The clipboard (text and images) goes across, and with the shared mouse its text and the copied files.
func init() {
	registerBoth(
		Profile{
			Pair:      Pair{Windows, Mac},
			Clipboard: Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
			Files:     Files{LinkExt: ".webloc"},
		},
		Profile{
			Pair:       Pair{Mac, Windows},
			Clipboard:  Clipboard{Text: true, Images: true, ImageMax: 8 << 20, Mouse: true, MouseFiles: true},
			ShareMouse: ShareMouse{CtrlForCommand: true, WindowsShortcuts: true},
			Files:      Files{WindowsNames: true, LinkExt: ".url"},
		},
	)
}
