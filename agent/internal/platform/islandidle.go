// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"sync"
	"time"
)

// The island's idle text: what the open island says while nothing plays (instead of "Nothing playing"). The agent
// builds it from what it already knows — the next meeting, a phone's battery, devices online (server/island_idle.go)
// — and hands it over with SetIslandIdle every few seconds; without it (or with an empty title) the island shows the
// date. Both islands (Windows and the Mac) draw it the same way: Title on the first line, Sub under it.

// IslandIdle is the open island's text while nothing plays.
type IslandIdle struct {
	Title string // "Standup in 25 min", "Wed 18 Nov"
	Sub   string // "Wed 18 Nov · Pixel 8 82%"
}

// idleFallbackSub is the second line when the agent has nothing to add.
const idleFallbackSub = "Nothing playing"

var islandIdle struct {
	sync.Mutex
	v IslandIdle
}

// SetIslandIdle gives the islands their idle text. Cheap when nothing changed (the agent calls it every few seconds).
func SetIslandIdle(v IslandIdle) {
	islandIdle.Lock()
	same := islandIdle.v == v
	islandIdle.v = v
	islandIdle.Unlock()
	if !same {
		islandPrefsChanged()
	}
}

// currentIslandIdle is the idle text to draw at now: the agent's, else the date and "Nothing playing".
func currentIslandIdle(now time.Time) IslandIdle {
	islandIdle.Lock()
	v := islandIdle.v
	islandIdle.Unlock()
	if islandPlain() {
		return IslandIdle{}
	}
	return idleOrDate(v, now)
}

// idleOrDate fills in what v leaves out: the date as the title, "Nothing playing" as the line under it.
func idleOrDate(v IslandIdle, now time.Time) IslandIdle {
	v.Title, v.Sub = CleanDisplay(v.Title, 60), CleanDisplay(v.Sub, 80)
	if v.Title == "" {
		v.Title = IdleDate(now)
	}
	if v.Sub == "" {
		v.Sub = idleFallbackSub
	}
	return v
}

// IdleDate is the short date the idle island shows: "Wed 18 Nov".
func IdleDate(now time.Time) string { return now.Local().Format("Mon 2 Jan") }
