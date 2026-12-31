// SPDX-License-Identifier: GPL-3.0-or-later

package compat

// Windows ↔ iPhone: the iPhone app can't be controlled from a PC (no adb, no input from outside), so there is no
// phone tile for the shared mouse and no Phone screen. While the app is closed it is reached through its push
// relay (Settings → Labs, PROTOCOL 44): AI agents' questions and calls. Files to a phone keep their names.
//
// The app takes clips while open. Images need the iPhone's explicit clipImages report (PROTOCOL 41).
// No shared mouse goes there, so nothing goes with it.
func init() {
	register(Profile{
		Pair:      Pair{Windows, IOS},
		Clipboard: Clipboard{Text: true, Images: true, ImageMax: 8 << 20},
		Push:      Push{Relay: true},
	})
}
