// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// What the island shows while nothing plays (platform/islandidle.go), and drop to send (platform/islanddrop.go).
//
// Idle: a glanceable line from what the agent already knows, short enough for the island:
//
//	Standup in 25 min            the next event (phones' calendars, PROTOCOL 25) within the hour,
//	Wed 18 Nov · Pixel 8 82%      "Standup at 15:30" later today, "Standup now" while it runs
//
//	Wed 18 Nov                    no event: the date, then a phone's battery or how many devices are online
//	Pixel 8 82% · 3 devices online
//
// The island falls back to the date and "Nothing playing" by itself.

var (
	islandIdleSet      = platform.SetIslandIdle
	islandDevicesSet   = platform.SetIslandDevices
	islandBatteriesSet = platform.SetIslandBatteries
	trayBatteriesSet   = platform.SetTrayBatteries // the ring in the taskbar (island.batteryRingAt "taskbar")
)

const (
	idleEventAhead = 12 * time.Hour // an event further out (or tomorrow) is not shown
	idleLongEvent  = 12 * time.Hour // longer events (all day, trips) are not "now"
	idleTitleMax   = 28             // runes of an event's title
)

// islandIdle is the idle text at now from the phones' calendars and the devices.
func islandIdle(now time.Time, evs []model.CalendarEvent, devs []model.Device) platform.IslandIdle {
	date := platform.IdleDate(now)
	var out platform.IslandIdle
	if t := idleEvent(now, evs); t != "" {
		out.Title = t
	}
	var sub []string
	if out.Title != "" {
		sub = append(sub, date)
	} else {
		out.Title = date
	}
	if b := idleBattery(devs); b != "" {
		sub = append(sub, b)
	}
	if len(sub) < 2 {
		if n := idleOnline(devs); n > 0 {
			sub = append(sub, fmt.Sprintf("%d %s online", n, plural(n, "device", "devices")))
		}
	}
	out.Sub = strings.Join(sub, " · ")
	return out
}

// idleEvent is the event line: the one running now, else the next today within idleEventAhead; "" = none.
func idleEvent(now time.Time, evs []model.CalendarEvent) string {
	loc := now.Local()
	for _, e := range evs { // earliest first (calEvents)
		title := platform.CleanDisplay(e.Title, idleTitleMax)
		if title == "" || e.End.Sub(e.Start) >= idleLongEvent || !e.End.After(now) {
			continue
		}
		if !now.Before(e.Start) {
			return title + " now"
		}
		ahead := e.Start.Sub(now)
		if ahead > idleEventAhead {
			return ""
		}
		if mins := int((ahead + time.Minute - 1) / time.Minute); mins < 60 {
			return fmt.Sprintf("%s in %d min", title, mins)
		}
		if st := e.Start.Local(); st.YearDay() == loc.YearDay() && st.Year() == loc.Year() {
			return title + " at " + st.Format("15:04")
		}
		return ""
	}
	return ""
}

// idleBattery is the first online phone's battery: "Pixel 8 82%" (", charging" while it charges); "" = none.
func idleBattery(devs []model.Device) string {
	for _, d := range devs {
		if d.Kind != "phone" || !d.Online || d.Battery == nil || d.Source == "self" || d.Hidden {
			continue
		}
		name := platform.CleanDisplay(d.Name, 16)
		if name == "" {
			name = "Phone"
		}
		s := fmt.Sprintf("%s %d%%", name, min(max(d.Battery.Level, 0), 100))
		if d.Battery.Charging {
			s += ", charging"
		}
		return s
	}
	return ""
}

// idleOnline counts the user's other devices online (phones and PCs; not this PC, not accessories).
func idleOnline(devs []model.Device) int {
	n := 0
	for _, d := range devs {
		if d.Online && !d.Hidden && (d.Agent || d.Source == "report") && d.ParentID == "" {
			n++
		}
	}
	return n
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// islandBatteries are the battery ring's devices (platform/islandbattery.go), outer ring first: online phones,
// this PC (a laptop), other PCs, then accessories (earbuds, a watch) that report a level; hidden ones left out.
func islandBatteries(devs []model.Device) []platform.IslandBattery {
	rank := func(d model.Device) int {
		switch {
		case d.ParentID != "" || d.Source == "accessory":
			return 3
		case d.Kind == "phone":
			return 0
		case d.Source == "self":
			return 1
		}
		return 2
	}
	type bd struct {
		b    platform.IslandBattery
		rank int
	}
	var list []bd
	for _, d := range devs {
		if d.Battery == nil || d.Hidden || !d.Online && d.Source != "self" {
			continue
		}
		name := platform.CleanDisplay(d.Name, 16)
		kind := "pc"
		switch r := rank(d); {
		case r == 3:
			kind = "accessory"
		case r == 0:
			kind = "phone"
		}
		if d.Source == "self" {
			name = "This PC"
		}
		if name == "" {
			name = "Device"
		}
		list = append(list, bd{platform.IslandBattery{ID: d.ID, Name: name, Kind: kind, Level: min(max(d.Battery.Level, 0), 100),
			Charging: d.Battery.Charging}, rank(d)})
	}
	slices.SortStableFunc(list, func(a, b bd) int { return a.rank - b.rank })
	out := make([]platform.IslandBattery, 0, len(list))
	for _, x := range list {
		out = append(out, x.b)
	}
	return out
}

// The Mac Shelf also uses the drop targets for its Devices tab. Keep a
// requested route on even while the PC is offline or reconnecting.
func (s *Server) islandDevices(cfg config.Config) []platform.IslandDevice {
	ts := s.SendTargets()
	out := make([]platform.IslandDevice, 0, len(ts))
	for _, t := range ts {
		d := platform.IslandDevice{ID: t.ID, Name: t.Name, Kind: t.Kind, Online: t.Online}
		if goos == "darwin" && islandSoundPC(cfg, t.ID) {
			d.Sound = "off"
			if slices.Contains(cfg.ShareMouse.Sound, t.ID) {
				d.Sound = nonEmpty(s.pcSoundState(t.ID), soundWaiting)
			}
		}
		out = append(out, d)
	}
	return out
}

func islandSoundPC(cfg config.Config, id string) bool {
	d, ok := cfg.Device(id)
	return ok && id != cfg.ID && d.Agent() && d.OutToken != ""
}

// Apply the displayed choice to just this PC. Settings or another button
// may have changed the other routes since the Shelf drew the row.
func (s *Server) setIslandSound(id string, on bool) error {
	_, err := s.cfg.Update(func(c *config.Config) error {
		if !islandSoundPC(*c, id) {
			return errUnknownTarget
		}
		if on && c.Privacy.Paused(s.opt.Now()) {
			return fmt.Errorf("Orbithread is paused")
		}
		ids := c.ShareMouse.Sound
		if on && !slices.Contains(ids, id) {
			c.ShareMouse.Sound = append(ids, id)
		} else if !on {
			c.ShareMouse.Sound = slices.DeleteFunc(ids, func(other string) bool { return other == id })
		}
		return nil
	})
	if err == nil {
		s.sharePublish() // pcSoundConfig already woke the listener
	}
	return err
}

const dropCardPrefix = "drop:"

// The Shelf calls SendPaths directly, outside the dashboard's feature and privacy checks.
func (s *Server) shelfSendBlocked(cfg config.Config, now time.Time) string {
	switch {
	case cfg.Privacy.Paused(now):
		return "Orbithread is paused"
	case !s.featureOnIn(featureByID("files"), cfg):
		return "Files and sending is off in Settings"
	case platform.IslandPlain() || s.privacyOn():
		return "Sending is unavailable in privacy mode"
	}
	return ""
}

// islandDropFiles sends files dropped on a device's circle on the island (platform.MediaIslandHost.SendFiles) and
// shows how it went as a card: "Sending…" while they are copied, then "Sent to Pixel" or what went wrong.
func (s *Server) islandDropFiles(id string, paths []string) {
	t, targetErr := s.sendTarget(id)
	if goos == "darwin" {
		// A drop can outlive the pane that accepted it. Check again before showing any names or staging files.
		why := s.shelfSendBlocked(s.cfg.Get(), s.opt.Now())
		if why == "" && targetErr != nil {
			why = "That device is no longer available"
		}
		if why != "" {
			logf("island: files not sent: %s", why)
			s.ShowCard(platform.IslandCard{ID: dropCardPrefix + id, Kind: "job", Icon: "alert", Accent: "bad",
				Title: "Files not sent", Text: why, Until: time.Now().Add(8 * time.Second)}, nil)
			return
		}
	}
	name := id
	if targetErr == nil && t.Name != "" {
		name = t.Name
	}
	what := dropWhat(paths)
	cardID := dropCardPrefix + id
	s.ShowCard(platform.IslandCard{ID: cardID, Kind: "job", Icon: "send", Title: "Sending to " + name, Text: what,
		Accent: "live", Progress: 0.15}, nil)
	_, sent, queued, err := s.SendPaths(id, paths)
	c := dropResultCard(cardID, name, what, len(paths), sent, err, time.Now())
	if queued && err == nil {
		c.Icon, c.Title = "clock", "Waiting for "+name // the offline queue (PROTOCOL 43.4)
	}
	s.ShowCard(c, nil)
}

// dropWhat names what was dropped: "report.pdf", "report.pdf + 2 more".
func dropWhat(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	first := platform.CleanDisplay(filepath.Base(paths[0]), 40)
	if len(paths) == 1 {
		return first
	}
	return fmt.Sprintf("%s + %d more", first, len(paths)-1)
}

// dropResultCard is the card after a drop's send: sent, partly sent or failed; it goes away by itself.
func dropResultCard(id, name, what string, total, sent int, err error, now time.Time) platform.IslandCard {
	c := platform.IslandCard{ID: id, Kind: "job", Icon: "check", Title: "Sent to " + name, Text: what,
		Until: now.Add(5 * time.Second)}
	if err == nil {
		return c
	}
	c.Icon, c.Accent, c.Until = "alert", "bad", now.Add(8*time.Second)
	msg := platform.CleanDisplay(strings.SplitN(err.Error(), "\n", 2)[0], 80)
	if sent == 0 {
		c.Title, c.Text = "Couldn't send to "+name, msg
	} else {
		c.Title, c.Text = fmt.Sprintf("Sent %d of %d to %s", sent, total, name), msg
	}
	return c
}
