// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Drop to send (Windows: islanddrop_windows.go). While a file is dragged anywhere on the screen, the island opens a
// row of the user's other devices — the paired phones and PCs "Send to" lists (server.SendTargets) — as small
// circles; dropping the file onto one sends it there (MediaIslandHost.SendFiles), and the agent shows how it went
// as an island card. The device list comes from the agent (SetIslandDevices); the layout and hit-testing here are
// plain geometry in logical px so they are tested on every OS.

// IslandDevice is a device the island can send a dropped file to.
type IslandDevice struct {
	ID, Name, Kind string // Kind: model.Device.Kind (phone, laptop, desktop, tablet …)
	Online         bool
	Sound          string // Mac Shelf: "" if unavailable, "off" or the requested PC sound state
}

var islandDevices struct {
	sync.Mutex
	list []IslandDevice
}

// SetIslandDevices gives the island the devices a dropped file can go to, in order (online first). Cheap; the agent
// calls it every few seconds.
func SetIslandDevices(list []IslandDevice) {
	islandDevices.Lock()
	changed := !slices.Equal(islandDevices.list, list)
	if changed {
		islandDevices.list = slices.Clone(list)
	}
	islandDevices.Unlock()
	if changed && runtime.GOOS == "darwin" {
		islandCardsChanged() // the open Shelf may be showing targets even without a player
	}
}

// allIslandDevices is the Shelf's paged list of eligible send targets.
func allIslandDevices() []IslandDevice {
	islandDevices.Lock()
	defer islandDevices.Unlock()
	return slices.Clone(islandDevices.list)
}

// currentIslandDevices are the drop targets that fit in the Windows panel.
func currentIslandDevices() []IslandDevice {
	list := allIslandDevices()
	n := min(len(list), dropMax)
	return list[:n:n]
}

// The drop panel's geometry (logical px).
const (
	dropMax     = 8    // circles at most (the rest are left out)
	dropCircle  = 56   // a device circle's diameter
	dropGap     = 20   // between two circles
	dropPadX    = 22   // the panel's sides
	dropTitleH  = 72   // the header (badge, title, file) above the circles
	dropNameH   = 36   // a device's name (and "Offline") under its circle
	dropPadB    = 10   // under the names
	dropMinW    = 340  // the panel is at least this wide
	dropHitSlop = 8    // the mouse may be this far outside a circle and still drop on it
	dropCatchH  = 44   // the invisible strip at the island's edge that catches a drag the shell didn't announce
	dropRad     = 28   // the panel's corner radius
	dropBadge   = 32   // the header's round upload badge
	dropGrow    = 0.12 // a hovered circle grows by this much
)

// dropSlot is one circle: its centre and radius (logical px, in the panel).
type dropSlot struct{ X, Y, R int32 }

// dropLayout is the panel for n devices: its size and the circles' places, centred in one row (logical px). The
// panel is at least minW wide; with no devices it is just wide enough for the title and a hint.
func dropLayout(n int, minW int32) (w, h int32, slots []dropSlot) {
	n = min(max(n, 0), dropMax)
	row := int32(n)*dropCircle + int32(max(n-1, 0))*dropGap
	w = max(minW, row+2*dropPadX, dropMinW)
	h = dropTitleH + dropCircle + dropNameH + dropPadB
	x := (w-row)/2 + dropCircle/2
	cy := int32(dropTitleH + dropCircle/2)
	for i := range n {
		slots = append(slots, dropSlot{X: x + int32(i)*(dropCircle+dropGap), Y: cy, R: dropCircle / 2})
	}
	return w, h, slots
}

// dropHit is the circle at (x, y) (logical px in the panel; a little slop around each), -1 = none. Circles never
// overlap (dropGap > 2·dropHitSlop), so the first hit is the nearest one.
func dropHit(slots []dropSlot, x, y int32) int {
	for i, s := range slots {
		if math.Hypot(float64(x-s.X), float64(y-s.Y)) <= float64(s.R+dropHitSlop) {
			return i
		}
	}
	return -1
}

// dropScale is a logical-px slot at dpi (the circles' centres and radius in device px).
func dropScale(s dropSlot, dpi uint32) dropSlot {
	return dropSlot{X: pxAt(s.X, dpi), Y: pxAt(s.Y, dpi), R: pxAt(s.R, dpi)}
}

// deviceIcon is the dashboard icon name for a device kind (islandGlyph / islandSymbols draw it).
func deviceIcon(kind string) string {
	switch strings.ToLower(kind) {
	case "phone", "android", "iphone":
		return "phone"
	case "tablet", "ipad":
		return "tablet"
	case "laptop":
		return "laptop"
	case "watch":
		return "watch"
	case "server":
		return "server"
	}
	return "pc"
}

// deviceInitial is the first letter or digit of name, upper-cased ("?" for none): what a circle shows when the
// icon font has no glyph.
func deviceInitial(name string) string {
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return "?"
}

// shortDeviceName is name for the label under a circle: as it is when it has at most n runes, else its first
// word when that fits, else cut with "…". "Alex's Pixel 8 Pro" → "Alex's…", "Desktop-7HK2" → "Desktop-7H…" (n 11).
func shortDeviceName(name string, n int) string {
	name = CleanDisplay(name, 64)
	if utf8.RuneCountInString(name) <= n {
		return name
	}
	if f := strings.Fields(name); len(f) > 1 && utf8.RuneCountInString(f[0]) < n {
		return f[0] + "…"
	}
	r := []rune(name)
	return strings.TrimRight(string(r[:n-1]), " ") + "…"
}

// dropTitle is the header's bold line: what a drop does now. hover: the device under the mouse (nil = none).
func dropTitle(hover *IslandDevice, devices int, sentTo string) string {
	switch {
	case sentTo != "":
		return "Sending to " + CleanDisplay(sentTo, 40) + "…"
	case devices == 0:
		return "No devices to send to"
	case hover != nil:
		return "Send to " + CleanDisplay(hover.Name, 40)
	}
	return "Drop to send"
}

// dropSubtitle is the header's second line: the file(s) being dragged — first name (files: how many, 0 = not known
// yet) — and what to do.
func dropSubtitle(first string, files int, hover *IslandDevice, devices int) string {
	what := CleanDisplay(first, 48)
	switch {
	case files > 1 && what != "":
		what += " + " + strconv.Itoa(files-1) + " more"
	case files > 1:
		what = strconv.Itoa(files) + " files"
	}
	switch {
	case devices == 0:
		return "Pair a phone or PC with Orbithread to send it files"
	case hover != nil && !hover.Online:
		return "Offline now: it may arrive later"
	case hover != nil:
		if what == "" {
			return "Release to send"
		}
		return "Release to send " + what
	case what != "":
		return what + " · pick a device"
	}
	return "Pick a device below"
}
