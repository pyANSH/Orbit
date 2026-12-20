// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// islandPut is "island" in PUT /api/config (docs/SYNC.md 1). Absent members stay as they are;
// "snoozeUntil": null un-snoozes, "pos": null resets the position (primary monitor, top-centre).
type islandPut struct {
	Media          *bool           `json:"media"`
	ThisPC         *bool           `json:"thisPc"`
	SnoozeUntil    json.RawMessage `json:"snoozeUntil"`
	SnoozedDevices *[]string       `json:"snoozedDevices"`
	Pos            json.RawMessage `json:"pos"`
	HideAfter      *int            `json:"hideAfter"`
	CallHideAfter  *int            `json:"callHideAfter"`
	Bar            *bool           `json:"bar"`
	Reveal         *bool           `json:"reveal"`
	PopUp          *bool           `json:"popUp"`
	Shortcuts      *bool           `json:"shortcuts"`
	Opening        *string         `json:"opening"`        // the Mac Island's opening style (config.Openings)
	Side           *string         `json:"side"`           // where on the top edge the Mac Island sits (config.Sides)
	Width          *string         `json:"width"`          // how wide the open island is (config.Widths)
	InShare        *bool           `json:"inShare"`        // both islands show in screen shares and recordings
	Meetings       *bool           `json:"meetings"`       // PROTOCOL 25.1
	MeetingLead    *int            `json:"meetingLead"`    // PROTOCOL 25.1: 1–15 minutes
	TimerPill      *bool           `json:"timerPill"`      // the timer pill (docs/SYNC.md 2d)
	Layout         *string         `json:"layout"`         // the Windows island's look before 5.0 (config.Layouts)
	Design         *string         `json:"design"`         // one of 5.0's first twenty looks (config.Designs, docs/SYNC.md 2f)
	Rest           *string         `json:"rest"`           // the look's choices (docs/SYNC.md 2f): config.Rests
	Player         *string         `json:"player"`         // config.Players
	ShortcutStyle  *string         `json:"shortcutStyle"`  // config.ShortcutStyles
	Background     *string         `json:"background"`     // config.Backgrounds
	Outline        *string         `json:"outline"`        // config.Outlines
	Corners        *string         `json:"corners"`        // config.CornerStyles
	Accent         *string         `json:"accent"`         // "#rrggbb" or "" (Same as Orbit)
	ShowTime       *bool           `json:"showTime"`       // the tucked-away bar shows the time
	ShowDate       *bool           `json:"showDate"`       // with showTime, the date before the time
	BatteryRing    *bool           `json:"batteryRing"`    // the battery ring (docs/SYNC.md 2e)
	BatteryRingAt  *string         `json:"batteryRingAt"`  // where it shows: island | taskbar (config.RingPlaces)
	FloatShortcuts *bool           `json:"floatShortcuts"` // the shortcuts in their own pill beside the island
	FloatStatus    *bool           `json:"floatStatus"`    // what is on in its own pill right of the island
	ListenButtons  *bool           `json:"listenButtons"`  // Listen / Record on the island (with a meeting's Pause, Stop)
	AnswerStay     *string         `json:"answerStay"`     // how long Claude's answers stay (config.AnswerStays)

	snooze, clearSnooze bool
	until               time.Time
	pos                 *config.IslandPos
	posSet              bool
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// check parses and validates; it returns the 400 message ("" = fine). nil = no "island" in the request.
func (p *islandPut) check() string {
	if p == nil {
		return ""
	}
	switch {
	case p.SnoozeUntil == nil:
	case isNull(p.SnoozeUntil):
		p.clearSnooze = true
	default:
		if json.Unmarshal(p.SnoozeUntil, &p.until) != nil || p.until.IsZero() {
			return "island.snoozeUntil must be an RFC 3339 time or null"
		}
		p.snooze = true
	}
	if p.SnoozedDevices != nil {
		ids := *p.SnoozedDevices
		if len(ids) > config.MaxSnoozedDevices {
			return "island.snoozedDevices: at most 64 devices"
		}
		for i, id := range ids {
			if ids[i] = strings.TrimSpace(id); !validID(ids[i]) {
				return "island.snoozedDevices: invalid device id"
			}
		}
	}
	switch {
	case p.Pos == nil:
	case isNull(p.Pos):
		p.posSet = true
	default:
		var pos config.IslandPos
		if json.Unmarshal(p.Pos, &pos) != nil || !config.ValidIslandPos(pos) {
			return "island.pos needs a monitor name (≤ 64 bytes) and x, y between 0 and 1"
		}
		p.pos, p.posSet = &pos, true
	}
	if p.HideAfter != nil && !config.ValidHideAfter(*p.HideAfter, config.MinHideAfter) {
		return "island.hideAfter must be 0 or 3..60 seconds"
	}
	if p.CallHideAfter != nil && !config.ValidHideAfter(*p.CallHideAfter, config.MinCallHideAfter) {
		return "island.callHideAfter must be 0 or 5..60 seconds"
	}
	if p.Opening != nil && !config.ValidOpening(*p.Opening) {
		return "island.opening must be one of " + strings.Join(config.Openings, ", ")
	}
	if p.Side != nil && !config.ValidSide(*p.Side) {
		return "island.side must be one of " + strings.Join(config.Sides, ", ")
	}
	if p.Width != nil && !config.ValidWidth(*p.Width) {
		return "island.width must be one of " + strings.Join(config.Widths, ", ")
	}
	if p.Layout != nil && !config.ValidLayout(*p.Layout) {
		return "island.layout must be one of " + strings.Join(config.Layouts, ", ")
	}
	if p.Design != nil && !config.ValidDesign(*p.Design) {
		return "island.design must be one of " + strings.Join(config.Designs, ", ")
	}
	for _, c := range []struct {
		name string
		v    *string
		vals []string
	}{{"rest", p.Rest, config.Rests}, {"player", p.Player, config.Players}, {"shortcutStyle", p.ShortcutStyle, config.ShortcutStyles},
		{"background", p.Background, config.Backgrounds}, {"outline", p.Outline, config.Outlines}, {"corners", p.Corners, config.CornerStyles}} {
		if c.v != nil && !slices.Contains(c.vals, *c.v) {
			return "island." + c.name + " must be one of " + strings.Join(c.vals, ", ")
		}
	}
	if p.Accent != nil && !config.ValidAccent(*p.Accent) {
		return "island.accent must be \"#rrggbb\" or \"\""
	}
	if p.BatteryRingAt != nil && !config.ValidRingPlace(*p.BatteryRingAt) {
		return "island.batteryRingAt must be one of " + strings.Join(config.RingPlaces, ", ")
	}
	if p.AnswerStay != nil && !slices.Contains(config.AnswerStays, *p.AnswerStay) {
		return "island.answerStay must be one of " + strings.Join(config.AnswerStays, ", ")
	}
	if p.MeetingLead != nil && (*p.MeetingLead < 1 || *p.MeetingLead > config.MaxMeetingLead) {
		return "island.meetingLead must be 1..15 minutes"
	}
	return ""
}

// apply writes the checked request into the config.
func (p *islandPut) apply(c *config.Island) {
	if p == nil {
		return
	}
	if p.Media != nil {
		c.SetShown(*p.Media)
	}
	bar := c.Bar
	setBool(&c.ThisPC, p.ThisPC)
	setBool(&c.Bar, p.Bar)
	setBool(&c.PopUp, p.PopUp)
	setBool(&c.Shortcuts, p.Shortcuts)
	setBool(&c.InShare, p.InShare)
	if p.Width != nil {
		c.Width = *p.Width
	}
	if p.HideAfter != nil {
		c.HideAfter = *p.HideAfter
	}
	if p.CallHideAfter != nil {
		c.CallHideAfter = *p.CallHideAfter
	}
	if p.Opening != nil {
		c.Opening = *p.Opening
	}
	if p.Side != nil {
		c.Side = *p.Side
	}
	if p.Meetings != nil {
		on := *p.Meetings
		c.Meetings = &on
	}
	if p.TimerPill != nil {
		on := *p.TimerPill
		c.TimerPill = &on
	}
	switch { // the look's choices; an old design or layout alone (an older dashboard) is the look it stands for
	case p.Rest != nil || p.Player != nil || p.ShortcutStyle != nil || p.Background != nil || p.Outline != nil ||
		p.Corners != nil || p.Accent != nil:
		l := c.Look()
		set := func(dst *string, v *string) {
			if v != nil {
				*dst = *v
			}
		}
		set(&l.Rest, p.Rest)
		set(&l.Player, p.Player)
		set(&l.Background, p.Background)
		set(&l.Outline, p.Outline)
		set(&l.Corners, p.Corners)
		if p.ShortcutStyle != nil {
			l.Tiles = *p.ShortcutStyle == platform.ShortcutTiles
		}
		if p.Accent != nil {
			c.Accent = *p.Accent
			l.Accent = c.Look().Accent
		}
		c.SetLook(l)
	case p.Design != nil || p.Layout != nil:
		id := p.Layout
		if p.Design != nil {
			id = p.Design
		}
		if l, ok := platform.IslandLookOfDesign(*id); ok {
			bar := c.Bar // an older dashboard's design never hid the bar
			c.SetLook(l)
			c.Bar = bar
		}
		c.Design, c.Layout = *id, platform.LegacyLayoutOf(c.Look())
	}
	if c.Bar != bar { // hidden at rest there is nothing at the edge to open; showing again, there is
		c.Reveal = c.Bar
	}
	setBool(&c.Reveal, p.Reveal)
	setBool(&c.ShowTime, p.ShowTime)
	setBool(&c.ShowDate, p.ShowDate)
	if p.BatteryRing != nil {
		on := *p.BatteryRing
		c.BatteryRing = &on
	}
	if p.BatteryRingAt != nil {
		c.BatteryRingAt = *p.BatteryRingAt
	}
	if p.FloatShortcuts != nil {
		on := *p.FloatShortcuts
		c.FloatShortcuts = &on
	}
	if p.FloatStatus != nil {
		on := *p.FloatStatus
		c.FloatStatus = &on
	}
	if p.ListenButtons != nil {
		on := *p.ListenButtons
		c.ListenButtons = &on
	}
	if p.AnswerStay != nil {
		c.AnswerStay = *p.AnswerStay
	}
	if p.MeetingLead != nil {
		c.MeetingLead = *p.MeetingLead
	}
	switch {
	case p.clearSnooze:
		c.SnoozeUntil = nil
	case p.snooze:
		u := p.until.UTC()
		c.SnoozeUntil = &u
	}
	if p.SnoozedDevices != nil {
		c.SnoozedDevices = append([]string{}, *p.SnoozedDevices...)
	}
	if p.posSet {
		c.Pos = p.pos
	}
}

// dndPut is "dnd" in PUT /api/config (PROTOCOL 25.3): Do Not Disturb's exceptions. Absent members stay as they are.
type dndPut struct {
	AllowApps     *[]string `json:"allowApps"`
	Calls         *string   `json:"calls"`
	RepeatCallers *bool     `json:"repeatCallers"`
}

// check validates; it returns the 400 message ("" = fine).
func (p *dndPut) check() string {
	if p == nil {
		return ""
	}
	if p.Calls != nil && !slices.Contains([]string{config.CallsAll, config.CallsStarred, config.CallsNone}, *p.Calls) {
		return `dnd.calls must be "all", "starred" or "none"`
	}
	if p.AllowApps != nil {
		apps := *p.AllowApps
		if len(apps) > config.MaxDNDApps {
			return "dnd.allowApps: at most 64 apps"
		}
		for i, a := range apps {
			if apps[i] = strings.TrimSpace(a); !config.ValidDNDApp(apps[i]) {
				return "dnd.allowApps: invalid app package"
			}
		}
	}
	return ""
}

func (p *dndPut) apply(c *config.DNDExceptions) {
	if p == nil {
		return
	}
	if p.AllowApps != nil {
		var apps []string
		for _, a := range *p.AllowApps {
			if !slices.Contains(apps, a) {
				apps = append(apps, a)
			}
		}
		c.AllowApps = apps
	}
	if p.Calls != nil {
		c.Calls = *p.Calls
	}
	if p.RepeatCallers != nil {
		on := *p.RepeatCallers
		c.RepeatCallers = &on
	}
}
