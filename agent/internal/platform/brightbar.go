// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "time"

// The brightness bar: what a change of ScreenBrightStep looks like. A small dark pill near the bottom of the screen
// that changed, with a sun, a bar filled to the screen's level and the level in percent. It shows for a moment
// after the last press, never takes the focus and lets clicks through. ShowBright(res) shows it for res.
//
// macOS draws its own for the built-in screen's keys; no system draws one for another monitor, or for a screen
// changed from another PC's keyboard.

const (
	// Sizes in points (a Mac) or 96-DPI pixels (Windows).
	brightBarW      = 264
	brightBarH      = 44
	brightBarUp     = 56 // above the screen's bottom (its work area's: the Dock, the taskbar)
	brightBarPad    = 16 // the sides
	brightBarSunX   = 26 // the sun's centre
	brightBarSun    = 20 // the sun's size
	brightBarTrack0 = 46 // the bar: from here …
	brightBarTrack1 = 62 // … to this far before the right side
	brightBarThick  = 6

	brightBarBG    = 0x18181b
	brightBarFG    = 0xfafafa
	brightBarTrack = 0x52525b

	// brightBarShown: how long the bar stays after the last change.
	brightBarShown = 1500 * time.Millisecond
)

// brightBarPercent is level (0..1) as the bar writes it.
func brightBarPercent(level float64) int { return int(min(max(level, 0), 1)*100 + 0.5) }
