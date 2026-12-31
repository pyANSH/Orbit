// SPDX-License-Identifier: GPL-3.0-or-later

// Package render puts the glass shell on the screen. Windows' compositor does the drawing: the shell only tells it
// what changed, so an animation costs this process nothing while it runs and nothing at all happens at rest.
package render

import "orbit/internal/glass/core"

// Options is what Open needs. Scene is scene.Build; OnReport (may be nil) gets the report whenever it changed, on a
// goroutine of its own.
type Options struct {
	Settings core.Settings
	Scene    core.Scene
	Host     core.Host
	OnReport func(core.Report)
}

// HotkeyName is the key that hides the shell and brings it back.
const HotkeyName = "Ctrl+Alt+Shift+H"
