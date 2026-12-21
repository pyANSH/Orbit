// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows || linux

package tray

import "fyne.io/systray"

// "Orbit power saver" (a check item, PROTOCOL 18) on the Windows and Linux trays (fyne systray).
var (
	saverItem *systray.MenuItem
	saverOn   bool // last SetSaver
)

// addSaver adds the item when h has a handler (nil: none) and returns its click channel (nil: never fires).
func addSaver(h Handler) <-chan struct{} {
	if h.OnSaver == nil {
		return nil
	}
	it := systray.AddMenuItemCheckbox("Orbithread power saver", "Orbithread itself uses as little power as it can", false)
	mu.Lock()
	saverItem = it
	applySaverLocked()
	mu.Unlock()
	return it.ClickedCh
}

// SetSaver checks "Orbit power saver" while it is on; may be called before or after the icon exists.
func SetSaver(on bool) {
	mu.Lock()
	defer mu.Unlock()
	saverOn = on
	if ready {
		applySaverLocked()
	}
}

func applySaverLocked() {
	if saverItem == nil || saverItem.Checked() == saverOn {
		return
	}
	if saverOn {
		saverItem.Check()
	} else {
		saverItem.Uncheck()
	}
}
