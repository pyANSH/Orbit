// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// What a recorded meeting's screenshots show, on the island (PROTOCOL 49.9). While one window or one chosen screen is
// pictured, the recording's controls say which, with a small preview, and Change picks another window, another screen,
// the whole screen the meeting is on, or none, for this recording only (until Settings' choice changes). With the
// whole screen there is nothing to say. Windows and Mac: elsewhere the system asks by itself what may be captured.

const (
	recPickCardID = "voice-record-shots"
	recPickFor    = 45 * time.Second
	recPickWins   = 3         // windows per page of the choice; More shows the next
	shotPrevWide  = 240       // the preview's width at most
	shotPrevMax   = 48 << 10  // … and its JPEG's size
	recPickOff    = "none"    // no pictures for this recording
	recPickMon    = "monitor" // one chosen screen
)

// Replaced by tests.
var (
	recPickable = func() bool { return runtime.GOOS == "windows" || runtime.GOOS == "darwin" }
	recMonitors = platform.Monitors
	recMonShot  = func(m platform.Monitor) (*image.RGBA, error) {
		g, err := platform.OpenScreen(m, 1)
		if err != nil {
			return nil, err
		}
		defer g.Close()
		return g.Grab()
	}
)

// shotPick is what was picked with Change (shotState.pick).
type shotPick struct {
	mode string // config.MeetShotsWindow, MeetShotsScreen, recPickMon or recPickOff
	base string // Settings' choice then: once that changes, it counts again
	mon  platform.Monitor
}

var errShotScreen = errors.New("that screen isn't connected")

// shotMode is what is pictured now: what was picked for this recording, else Settings' choice (m.mu held).
func (m *meetRec) shotMode(set string) string {
	if p := m.shots.pick; p != nil {
		if p.base == set {
			return p.mode
		}
		m.shots.pick, m.shots.label, m.shots.prev, m.shots.byHand = nil, "", "", false
		if m.shots.win != winAsking {
			m.shots.win, m.shots.id = winLook, 0
		}
	}
	return set
}

// shotMonitor pictures the chosen screen mon.
func shotMonitor(mon platform.Monitor) (*image.RGBA, error) {
	list, err := recMonitors()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(x platform.Monitor) bool {
		return x.X == mon.X && x.Y == mon.Y && x.Width == mon.Width && x.Height == mon.Height
	})
	if i < 0 {
		return nil, errShotScreen
	}
	return recMonShot(list[i])
}

// shotTab checks the pictured browser window id before it's drawn, now titled title: once another tab is in front it
// isn't the call any more. It returns the window the call's tab is in now, or 0: nowhere to be seen.
func (m *meetRec) shotTab(call string, id uint64, title string) uint64 {
	_, exe := recWindowProc(id)
	app := callApp(exe)
	m.mu.Lock()
	was, byHand := m.shots.titled, m.shots.byHand
	titled := callScore(app, title) > 0
	if !byHand && titled {
		m.shots.titled = true
	}
	m.mu.Unlock()
	if byHand || titled || !was || title == "" || !slices.Contains(callBrowsers, app) {
		return id
	}
	list, err := recWindows()
	if err != nil {
		return 0
	}
	for _, w := range list {
		_, exe := recWindowProc(w.ID)
		if a := callApp(exe); a == app && !w.Minimized && callScore(a, w.Title) > 0 {
			return w.ID
		}
	}
	return 0
}

// winTitle is window id's title now ("": not known).
func winTitle(id uint64) string {
	list, err := recWindows()
	if err != nil {
		return ""
	}
	for _, w := range list {
		if w.ID == id {
			return w.Title
		}
	}
	return ""
}

// shotShown keeps what the last picture was of (label "": the whole screen, nothing is said) and its preview; true
// when the controls must show it anew.
func (m *meetRec) shotShown(label string, img *image.RGBA, thumb []float32) bool {
	if !recPickable() {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := &m.shots
	if label == "" {
		changed := s.label != "" || s.prev != ""
		s.label, s.prev, s.prevOf = "", "", nil
		return changed
	}
	if s.label == label && s.prev != "" && shotDiff(s.prevOf, thumb) < recShotDiff {
		return false
	}
	s.label, s.prev, s.prevOf = label, shotPreview(img), thumb
	return true
}

// shotPreview is a small JPEG of img as a data URI ("" when it can't be made).
func shotPreview(img *image.RGBA) string {
	for img.Bounds().Dx() > shotPrevWide && img.Bounds().Dy() > 1 {
		img = halve(img)
	}
	var b bytes.Buffer
	if img.Bounds().Empty() || jpeg.Encode(&b, img, &jpeg.Options{Quality: 70}) != nil || b.Len() > shotPrevMax {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

// shotControls puts what is pictured on the recording's controls c, with Change.
func (v *voiceState) shotControls(r *meetRun, c *platform.IslandCard) {
	if !recPickable() {
		return
	}
	m, set := r.rec, v.s.cfg.Get().Voice.Meeting.ShotsMode()
	m.mu.Lock()
	mode, label, prev, picked := m.shotMode(set), m.shots.label, m.shots.prev, m.shots.pick != nil
	m.mu.Unlock()
	switch mode {
	case config.MeetShotsWindow, recPickMon:
		if label != "" {
			c.Text, c.Thumb = "Pictures of "+voiceClipN(label, 48), prev
		}
	case recPickOff:
		c.Text = "No pictures are taken"
	default: // the whole screen, or off in Settings: nothing to say; what was picked can still be changed
		if !picked {
			return
		}
	}
	c.Buttons = append(c.Buttons, platform.IslandButton{ID: "change", Label: "Change"})
}

// shotAsk asks what the pictures should show.
func (v *voiceState) shotAsk(r *meetRun) {
	mons, _ := recMonitors()
	c := platform.IslandCard{Title: "What should the pictures show?", Text: "For this recording only",
		Buttons: []platform.IslandButton{{ID: "window", Label: "Window"}}}
	if len(mons) > 1 {
		c.Buttons = append(c.Buttons, platform.IslandButton{ID: "screen", Label: "Screen"})
	}
	c.Buttons = append(c.Buttons, platform.IslandButton{ID: "whole", Label: "Whole screen"},
		platform.IslandButton{ID: "none", Label: "None"})
	v.shotCard(r, c, func(b string) {
		switch b {
		case "window":
			v.shotAskWindow(r, 0)
		case "screen":
			v.shotAskScreen(r, mons)
		case "whole":
			v.shotPicked(r, shotPick{mode: config.MeetShotsScreen}, 0, "")
		case "none":
			v.shotPicked(r, shotPick{mode: recPickOff}, 0, "")
		}
	})
}

// shotCard shows a step of the choice; closing it leaves things as they are.
func (v *voiceState) shotCard(r *meetRun, c platform.IslandCard, on func(string)) {
	c.ID, c.Kind, c.Icon, c.Sticky, c.Until = recPickCardID, "info", "video", true, time.Now().Add(recPickFor)
	c.MeetingSince = r.start
	v.s.ShowCard(c, func(b string) {
		if v.meetNow() == r && r.rec.now() == recOn {
			on(b)
		}
	})
}

// shotAskWindow asks which window, the ones in front first, recPickWins at a time from the from-th.
func (v *voiceState) shotAskWindow(r *meetRun, from int) {
	list, err := recWindows()
	list = slices.DeleteFunc(slices.Clone(list), func(w platform.WindowInfo) bool {
		pid, _ := recWindowProc(w.ID)
		return w.Minimized || strings.TrimSpace(w.Title) == "" || int(pid) == os.Getpid()
	})
	if err != nil || len(list) == 0 {
		v.meetCard("No window is open", "bad")
		return
	}
	if from >= len(list) {
		from = 0
	}
	page := list[from:min(from+recPickWins, len(list))]
	c := platform.IslandCard{Title: "Which window?", Text: "For the meeting's pictures"}
	for i, w := range page {
		c.Buttons = append(c.Buttons, platform.IslandButton{ID: fmt.Sprintf("w%d", i), Label: voiceClipN(w.Title, 24)})
	}
	if len(list) > recPickWins {
		c.Buttons = append(c.Buttons, platform.IslandButton{ID: "more", Label: "More"})
	}
	v.shotCard(r, c, func(b string) {
		if b == "more" {
			v.shotAskWindow(r, from+recPickWins)
			return
		}
		for i, w := range page {
			if b == fmt.Sprintf("w%d", i) {
				v.shotPicked(r, shotPick{mode: config.MeetShotsWindow}, w.ID, w.Title)
			}
		}
	})
}

// shotAskScreen asks which screen.
func (v *voiceState) shotAskScreen(r *meetRun, mons []platform.Monitor) {
	c := platform.IslandCard{Title: "Which screen?", Text: "For the meeting's pictures"}
	mons = mons[:min(4, len(mons))]
	name := func(i int) string {
		if mons[i].Primary {
			return fmt.Sprintf("Screen %d (main)", i+1)
		}
		return fmt.Sprintf("Screen %d", i+1)
	}
	for i := range mons {
		c.Buttons = append(c.Buttons, platform.IslandButton{ID: fmt.Sprintf("s%d", i), Label: name(i)})
	}
	v.shotCard(r, c, func(b string) {
		for i := range mons {
			if b == fmt.Sprintf("s%d", i) {
				v.shotPicked(r, shotPick{mode: recPickMon, mon: mons[i]}, 0, name(i))
			}
		}
	})
}

// shotPicked takes the choice p for this recording (window id, named label) and pictures it at once.
func (v *voiceState) shotPicked(r *meetRun, p shotPick, id uint64, label string) {
	p.base = v.s.cfg.Get().Voice.Meeting.ShotsMode()
	m := r.rec
	m.mu.Lock()
	s := &m.shots
	s.pick, s.label, s.prev, s.prevOf, s.why = &p, label, "", nil, ""
	s.byHand, s.titled = id != 0, false
	s.win, s.id = winLook, 0
	if id != 0 {
		s.win, s.id = winKnown, id
	}
	m.mu.Unlock()
	v.s.HideCard(recWinCardID)
	logf("voice: screenshots: %s picked for this recording", map[string]string{config.MeetShotsWindow: "a window",
		config.MeetShotsScreen: "the whole screen", recPickMon: "one screen", recPickOff: "none"}[p.mode])
	v.controls()
	voicePoke(m.shotKick)
}
