// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strconv"

	"orbit/internal/platform"
)

// Layouts are how the Windows island can look (island.layout, docs/SYNC.md 2a): minimal (the default), compact,
// classic. The island defines them (platform.IslandLayouts); "" means DefaultLayout.
var Layouts = platform.IslandLayouts

const DefaultLayout = platform.DefaultIslandLayout

// ValidLayout: name is one of Layouts.
func ValidLayout(name string) bool { return slices.Contains(Layouts, name) }

// LayoutName is the island's layout ("" or unknown = DefaultLayout).
func (i Island) LayoutName() string {
	if ValidLayout(i.Layout) {
		return i.Layout
	}
	return DefaultLayout
}

// Designs are the twenty looks of 5.0's first builds (island.design, docs/SYNC.md 2f), the first three the layouts'
// names. 5.0 reads a stored one as the nearest choices (platform.IslandLookOfDesign) and keeps writing the nearest
// one for an older Orbit.
var Designs = platform.LegacyIslandDesigns()

// ValidDesign: id is one of Designs.
func ValidDesign(id string) bool { return slices.Contains(Designs, id) }

// DesignName is the island's design: island.design when it is one, else the layout it had before designs (Windows:
// a stored compact or classic layout), else the platform's default before 5.0 (the notch on the Mac, minimal
// elsewhere). The Mac never used island.layout, so a stored one doesn't count there.
func (i Island) DesignName() string { return i.designOn(islandOS, defaultDesignOn(islandOS)) }

// islandOS is the OS whose island this config draws. A variable for tests.
var islandOS = runtime.GOOS

// defaultDesignOn is the design an Orbit before the choices drew on goos without one stored.
func defaultDesignOn(goos string) string {
	if goos == "darwin" {
		return "notch"
	}
	return platform.LayoutMinimal
}

// The look's choices (docs/SYNC.md 2f): the values island.rest, .player, .shortcutStyle, .background, .outline and
// .corners take. The island defines them (platform.Island*). island.rest "hidden" is island.bar off.
var (
	Rests          = platform.IslandRests
	Players        = platform.IslandPlayers
	ShortcutStyles = platform.IslandShortcutStyles
	Backgrounds    = platform.IslandBackgrounds
	Outlines       = platform.IslandOutlines
	CornerStyles   = platform.IslandCornerStyles
)

// ValidAccent: "" (Same as Orbit) or a colour "#rrggbb".
func ValidAccent(s string) bool {
	if s == "" {
		return true
	}
	_, ok := parseAccent(s)
	return ok
}

// parseAccent reads "#rrggbb" (either case).
func parseAccent(s string) (uint32, bool) {
	if len(s) != 7 || s[0] != '#' {
		return 0, false
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	return uint32(v), err == nil
}

// AccentHex is colour c as island.accent stores it ("#rrggbb", lower case; 0 = "").
func AccentHex(c uint32) string {
	if c == 0 {
		return ""
	}
	return fmt.Sprintf("#%06x", c&0xFFFFFF)
}

// Look is the island's look as the islands draw it: the stored choices (fixLook keeps them all set), with
// island.bar off as the Hidden rest shape.
func (i Island) Look() platform.IslandLook {
	l, ok := platform.IslandLookOfDesign(i.DesignName())
	if !ok {
		l = platform.DefaultIslandLook
	}
	l.Accent = 0
	set := func(dst *string, v string, vals []string) {
		if slices.Contains(vals, v) {
			*dst = v
		}
	}
	set(&l.Rest, i.Rest, Rests)
	set(&l.Player, i.Player, Players)
	set(&l.Background, i.Background, Backgrounds)
	set(&l.Outline, i.Outline, Outlines)
	set(&l.Corners, i.Corners, CornerStyles)
	l.Tiles = i.ShortcutStyle == platform.ShortcutTiles
	if c, ok := parseAccent(i.Accent); ok {
		l.Accent = c
	}
	if !i.Bar || l.Rest == platform.RestHidden {
		l.Rest = platform.RestHidden
	}
	return l
}

// SetLook stores look l's choices (Hidden: island.bar off, the shape kept for when it comes back; any other shape
// turns the bar on), and the old design and layout nearest to it for an older Orbit.
func (i *Island) SetLook(l platform.IslandLook) {
	if l.Rest == platform.RestHidden {
		i.Bar = false
	} else {
		i.Rest, i.Bar = l.Rest, true
	}
	i.Player, i.Background, i.Outline, i.Corners = l.Player, l.Background, l.Outline, l.Corners
	i.ShortcutStyle = platform.ShortcutIcons
	if l.Tiles {
		i.ShortcutStyle = platform.ShortcutTiles
	}
	i.Accent = AccentHex(l.Accent)
	i.followLook()
}

// followLook sets island.design and island.layout to the old ones nearest to the stored choices, which an older
// Orbit reading the same config draws.
func (i *Island) followLook() {
	l := i.Look()
	l.Rest = i.Rest
	i.Design, i.Layout = platform.LegacyDesignOf(l), platform.LegacyLayoutOf(l)
}

// newLook is a new install's look (platform.DefaultLookOn), showing, and how it opens.
func (i *Island) newLook() {
	i.SetLook(platform.DefaultLookOn(islandOS))
	i.Opening = defaultOpeningOn(islandOS)
}

// defaultOpeningOn is the opening of a new install on goos: Snappy, on the Mac DefaultOpening.
func defaultOpeningOn(goos string) string {
	if goos == "darwin" {
		return DefaultOpening
	}
	return "snappy"
}

// migrateIslandLook gives an island whose look nobody chose the 5.2 one. A look was always stored, so "nobody chose"
// is a stored look that is one of the defaults Orbit had: 5.0's, or the one an island from before 5.0 moved to. Any
// other look stays, and one picked later (the settings file) is never touched: it runs on files from before 5.2 only.
func migrateIslandLook(raw map[string]json.RawMessage, i *Island) {
	if !before52(raw) || islandOS == "darwin" {
		return
	}
	l := i.Look()
	if slices.Contains(Rests, i.Rest) {
		l.Rest = i.Rest // the shape, also while the bar is off (4.9's default on Windows)
	}
	old, _ := platform.IslandLookOfDesign(defaultDesignOn(islandOS))
	fresh := i.Rest == "" && i.DesignName() == defaultDesignOn(islandOS)
	if !fresh && l != platform.DefaultIslandLook && l != old {
		return
	}
	opening := i.Opening
	i.newLook()
	if ValidOpening(opening) && opening != DefaultOpening {
		i.Opening = opening
	}
}

// SetShown shows the island or turns it off (island.media). Turned on again it starts over: back in its place, and
// opened from the screen's edge.
func (i *Island) SetShown(on bool) {
	if on && !i.Media {
		i.Pos, i.Side, i.Reveal = nil, DefaultSide, i.Bar
	}
	i.Media = on
}

// fixLook fills in the look's choices of a config written before them (no island.rest) from its design, so the
// island keeps its shape, layout and colours on update; on goos darwin it also stays hidden at rest on displays
// without a notch, as it was (island.bar off: the Mac Island had nothing there). Unknown values become the
// design's too. It reports whether anything changed.
func (i *Island) fixLook(goos string) (changed bool) {
	from, ok := platform.IslandLookOfDesign(i.designOn(goos, defaultDesignOn(goos)))
	if !ok {
		from = platform.DefaultIslandLook
	}
	fresh := i.Rest == ""
	if i.Rest == platform.RestHidden { // stored by hand: the bar off, the shape the design's
		i.Rest, i.Bar, changed = from.Rest, false, true
	}
	fill := func(dst *string, vals []string, v string) {
		if fresh || !slices.Contains(vals, *dst) {
			*dst, changed = v, true
		}
	}
	fill(&i.Rest, Rests, from.Rest)
	fill(&i.Player, Players, from.Player)
	fill(&i.Background, Backgrounds, from.Background)
	fill(&i.Outline, Outlines, from.Outline)
	fill(&i.Corners, CornerStyles, from.Corners)
	fill(&i.ShortcutStyle, ShortcutStyles, platform.ShortcutIcons)
	if fresh && i.Accent == "" {
		i.Accent = AccentHex(from.Accent)
	}
	if !ValidAccent(i.Accent) {
		i.Accent, changed = "", true
	}
	if a, ok := parseAccent(i.Accent); ok && AccentHex(a) != i.Accent {
		i.Accent, changed = AccentHex(a), true
	}
	if fresh && goos == "darwin" {
		i.Bar = false
	}
	return changed
}

// designOn is DesignName on the OS goos, whose default design is def.
func (i Island) designOn(goos, def string) string {
	switch {
	case ValidDesign(i.Design):
		return i.Design
	case goos != "darwin" && i.Layout != "" && ValidLayout(i.Layout):
		return i.Layout
	}
	return def
}

// BatteryRingOn: the battery ring shows, on the island or in the taskbar (the default; docs/SYNC.md 2e).
func (i Island) BatteryRingOn() bool { return i.BatteryRing == nil || *i.BatteryRing }

// Where the battery ring shows (island.batteryRingAt, docs/SYNC.md 2e). batteryRing false is RingOff wherever
// batteryRingAt points, so a dashboard that only knows the switch still turns it off and back on in its place.
const (
	RingIsland  = "island"  // at the island's right
	RingTaskbar = "taskbar" // Orbit's notification-area icon becomes the ring (Windows; the default)
	RingOff     = "off"
)

// RingPlaces are the values island.batteryRingAt takes.
var RingPlaces = []string{RingIsland, RingTaskbar}

// ValidRingPlace: name is one of RingPlaces.
func ValidRingPlace(name string) bool { return slices.Contains(RingPlaces, name) }

// BatteryRingPlace is where the ring shows now: RingIsland, RingTaskbar or RingOff.
func (i Island) BatteryRingPlace() string {
	switch {
	case !i.BatteryRingOn():
		return RingOff
	case i.BatteryRingAt == RingIsland:
		return RingIsland
	}
	return RingTaskbar // the default since 4.9 (migrateRingTaskbar)
}

// ListenButtonsOn: the island has its Listen / Record buttons (the default; independent of the shortcuts).
func (i Island) ListenButtonsOn() bool { return i.ListenButtons == nil || *i.ListenButtons }

// FloatShortcutsOn: the shortcuts float in their own pill beside the open island (the default).
func (i Island) FloatShortcutsOn() bool { return i.FloatShortcuts == nil || *i.FloatShortcuts }
