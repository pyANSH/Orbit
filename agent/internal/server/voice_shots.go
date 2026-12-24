// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// Screenshots of a recorded meeting (PROTOCOL 49.9), of its window by default (config voice.meeting.shots; the whole
// screen it is on, or none, when Settings says so). The meeting's window, from the Alt+Tab list (meetWindow):
//   - one titled like the call of the call app whose call started the meeting (for one started by hand, of any call
//     app): "Zoom Meeting", Teams' "Meeting with Alex | Microsoft Teams" or "Call with …" (the new Teams, ms-teams,
//     and the classic one, Teams), Meet or Teams in a browser; else a browser's page of a call app ("… | Microsoft
//     Teams - Google Chrome"). Never a toolbar (Teams' "Sharing control bar"). With several, the island asks once
//     which (None: no screenshots). While it is minimised, its app's window in front stands in (Teams' compact
//     view or main window; never another page of a browser);
//   - else, for a call's meeting, that app's window in front (the one used last) that isn't minimised: a browser
//     whose Meet tab isn't the one showing, a call app whose call window has another title;
//   - else, for a meeting started by hand, the window in front (at the first look, soon after recording starts) when it
//     is a call app's or a browser's, else the island asks which of the two windows in front it is (or None).
//
// With none yet, Orbit looks again each time. The first look is recShotFirst after recording starts, then every recShotEvery the
// window is drawn on its own (platform.CaptureWindow: never other windows or the screen, never while it's minimised)
// or the whole screen is grabbed (platform.CaptureScreen), and kept as a JPEG in shots/ when it differs noticeably
// from the last one kept, at most recShotsMax per meeting. Why none is being taken is logged once per reason
// ("voice: screenshots: …", never a window's title) and shown in Settings.

const (
	recShotsMax = 240
	recShotWide = 1920 // a wider window's picture is halved until it fits
	recShotJPEG = 80
	// recShotDiff is how different (the mean difference of the 64×36 grey thumbnails, 0..1) a picture must be from
	// the last one kept: a moving pointer or a blinking caret stays below it, a new slide or page goes above (tested
	// in TestRecShotDiff).
	recShotDiff = 0.02
)

// The screenshots' parts that tests replace.
var (
	recShotEvery  = 10 * time.Second
	recShotFirst  = 2 * time.Second
	recWindows    = platform.ListWindows
	recWindowProc = platform.WindowProcess
	recCapture    = platform.CaptureWindow
	recScreen     = platform.CaptureScreen
	recLocked     = platform.ScreenLocked
)

// callBrowsers are the call apps that are browsers: only a window titled like a call counts.
var callBrowsers = []string{"Chrome", "Edge", "Firefox", "Brave", "Arc", "Opera", "Vivaldi"}

// callTitle is a browser window's title that may be a call's (Google Meet, Teams or Zoom on the web, Webex, Jitsi…).
var callTitle = regexp.MustCompile(`(?i)\b(meet|meeting|teams|zoom|webex|jitsi|whereby|huddle|call|discord|slack)\b`)

// callWindow is a title that looks like the call itself rather than the app ("Zoom Meeting", not "Zoom Workplace";
// Teams' "Meeting with Alex | Microsoft Teams" or "Call with Alex", not "Chat | Microsoft Teams" or "Calls").
var callWindow = regexp.MustCompile(`(?i)\b(meeting|meet|call|huddle)\b`)

// callToolbar is a title of a call app's small window that isn't the meeting: the toolbar while sharing the screen
// (Teams' "Sharing control bar", Zoom's), a notification.
var callToolbar = regexp.MustCompile(`(?i)\b(sharing control bar|control bar|toolbar|notification)\b`)

// callScore is how much a window of call app app looks like the meeting: 2 titled like the call, 1 a browser's
// titled like a call app's page ("Chat | Microsoft Teams - Google Chrome"), 0 not at all, -1 never (a toolbar).
func callScore(app, title string) int {
	switch {
	case callToolbar.MatchString(title):
		return -1
	case callWindow.MatchString(title):
		return 2
	case slices.Contains(callBrowsers, app) && callTitle.MatchString(title):
		return 1
	}
	return 0
}

// Whether the meeting's window is known.
const (
	winLook   = iota // look for it (again)
	winAsking        // the island asks which
	winKnown
	winNone // the owner said none, or answered nothing: no screenshots
)

// shotState is the screenshots of one recording (meetRec.shots; meetRec.mu).
type shotState struct {
	win   int
	id    uint64 // the window (winKnown)
	kept  []recShot
	thumb []float32 // the last kept one's thumbnail
	why   string    // why none is being taken now ("" = they are): logged when it changes, shown in Settings
	// what the island says is pictured, and Change (voice_shots_pick.go)
	pick   *shotPick // picked for this recording (nil: as in Settings)
	byHand bool      // the window was picked: whatever it shows is pictured
	titled bool      // it was titled like the call while pictured: a browser's other tab isn't it
	label  string    // the name of the window or screen
	prev   string    // its preview (a data URI) …
	prevOf []float32 // … and that picture's thumbnail
}

// shotNote says why no screenshot is being taken (logged once per reason; "" = they are again). m.mu not held.
func (m *meetRec) shotNote(why string) {
	m.mu.Lock()
	same := m.shots.why == why
	m.shots.why = why
	m.mu.Unlock()
	if !same && why != "" {
		logf("voice: screenshots: %s", why)
	}
}

// recShot is a screenshot kept: its file in the meeting's folder ("shots/0001.jpg") and when (the meeting's clock).
type recShot struct {
	name string
	at   int
}

// files are the screenshots kept.
func (s *shotState) files() []recShot { return slices.Clone(s.kept) }

// startShots starts taking screenshots of r's window (m.mu not held).
func (m *meetRec) startShots(v *voiceState, r *meetRun) {
	ctx, cancel := context.WithCancel(r.ctx)
	m.mu.Lock()
	m.stopShot = cancel
	m.shotKick = make(chan struct{}, 1)
	kick := m.shotKick
	m.mu.Unlock()
	first, every := recShotFirst, recShotEvery
	if r.lean { // Orbit power saver: fewer screenshots (orbitsaver.go)
		every *= saverShotFactor
	}
	m.shotDone.Add(1)
	go func() {
		defer m.shotDone.Done()
		wait := time.NewTimer(first) // soon after recording starts: the window in front then is the one meant
		defer wait.Stop()
		select {
		case <-ctx.Done():
			return
		case <-wait.C:
		case <-kick:
		}
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			m.shot(ctx, v, r)
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-kick:
			}
		}
	}()
}

// stopShots ends the screenshots and waits for one being taken.
func (m *meetRec) stopShots() {
	m.mu.Lock()
	stop := m.stopShot
	m.stopShot = nil
	m.mu.Unlock()
	if stop != nil {
		stop()
	}
	m.shotDone.Wait()
}

// shot finds the meeting's window if it isn't known yet, then takes a screenshot of it (or of its screen), kept when
// it's new enough.
func (m *meetRec) shot(ctx context.Context, v *voiceState, r *meetRun) {
	set := v.s.cfg.Get().Voice.Meeting.ShotsMode()
	m.mu.Lock()
	mode, pick := m.shotMode(set), m.shots.pick
	win, id, n, dir := m.shots.win, m.shots.id, len(m.shots.kept), m.dir
	m.mu.Unlock()
	if ctx.Err() != nil || n >= recShotsMax || !m.recording() {
		return
	}
	switch {
	case mode == config.MeetShotsOff:
		m.shotNote("off in Settings")
		return
	case mode == recPickOff:
		m.shotNote("none for this recording (picked on the island)")
		return
	case mode == config.MeetShotsWindow && win == winAsking:
		m.shotNote("waiting for the island's answer: which window is the meeting")
		return
	case mode == config.MeetShotsWindow && win == winNone:
		m.shotNote("no meeting window (None was picked)")
		return
	}
	if win == winLook && mode != recPickMon {
		found, cands, why := meetWindow(r.call)
		switch {
		case found != 0:
			m.mu.Lock()
			m.shots.win, m.shots.id = winKnown, found
			m.mu.Unlock()
			id = found
		case mode == config.MeetShotsScreen: // its screen isn't known: the main one, and look again next time
		case len(cands) > 0:
			m.mu.Lock()
			m.shots.win = winAsking
			m.mu.Unlock()
			v.recAskWindow(r, cands)
			m.shotNote("waiting for the island's answer: which window is the meeting")
			return
		default:
			m.shotNote("no meeting window found (" + why + ")")
			return // look again next time
		}
	}
	var img *image.RGBA
	var err error
	note, label := "", ""
	switch mode {
	case config.MeetShotsScreen, recPickMon:
		if recLocked() { // the lock screen isn't the meeting
			m.shotNote("the screen is locked")
			return
		}
		if mode == recPickMon {
			m.mu.Lock()
			label = m.shots.label
			m.mu.Unlock()
			if img, err = shotMonitor(pick.mon); errors.Is(err, errShotScreen) {
				m.shotNote(err.Error())
				return
			}
			break
		}
		img, err = recScreen(id)
	default:
		label = winTitle(id)
		at := m.shotTab(r.call, id, label)
		if at == 0 {
			m.shotNote("the call's browser shows another tab")
			return
		}
		if at != id {
			id, label = at, winTitle(at)
			m.mu.Lock()
			if m.shots.pick == pick {
				m.shots.id = id
			}
			m.mu.Unlock()
		}
		img, err = recCapture(id)
	}
	switch {
	case errors.Is(err, platform.ErrWindowMinimized) && mode == config.MeetShotsWindow:
		// its app's window in front stands in until it's back (Teams' compact meeting view, its main window)
		if s, app := standInWindow(id); s != 0 {
			if img, err = recCapture(s); err == nil {
				note = "the meeting window is minimised: another " + app + " window instead"
				break
			}
		}
		m.shotNote("the meeting window is minimised")
		return
	case errors.Is(err, platform.ErrWindowMinimized):
		m.shotNote("the meeting window is minimised")
		return
	case err != nil: // gone (the call's window closed and another may open): look for it again
		m.mu.Lock()
		if m.shots.id == id && !m.shots.byHand {
			m.shots.win, m.shots.id = winLook, 0
		}
		m.mu.Unlock()
		m.shotNote("couldn't capture it: " + err.Error())
		return
	}
	m.shotNote(note) // "" unless a window stands in
	at := r.pos()
	thumb := shotThumb(img)
	m.mu.Lock()
	last, stale := m.shots.thumb, m.shots.pick != pick
	m.mu.Unlock()
	if stale { // something else was picked meanwhile
		return
	}
	if m.shotShown(label, img, thumb) {
		v.controls()
	}
	if last != nil && shotDiff(last, thumb) < recShotDiff {
		return
	}
	name := filepath.ToSlash(filepath.Join(recShotsDir, fmt.Sprintf("%04d.jpg", n+1)))
	if err := saveShot(filepath.Join(dir, filepath.FromSlash(name)), img); err != nil {
		logf("voice: couldn't save a screenshot of the meeting: %v", err)
		return
	}
	m.mu.Lock()
	if m.state == recOn {
		m.shots.kept, m.shots.thumb = append(m.shots.kept, recShot{name, at}), thumb
	}
	m.mu.Unlock()
}

// meetWindow is the meeting's window for a call in app call ("": one started by hand), as the comment at the top
// says: found, else the candidates to ask about (front to back), else why there is none (never a window's title).
// Titled windows that aren't minimised go first.
func meetWindow(call string) (found uint64, cands []platform.WindowInfo, why string) {
	list, err := recWindows()
	if err != nil {
		return 0, nil, "couldn't list the windows: " + err.Error()
	}
	appOf := func(w platform.WindowInfo) string {
		_, exe := recWindowProc(w.ID)
		return callApp(exe)
	}
	var titled, open []platform.WindowInfo // the best titled (any, then those not minimised); the app's not minimised
	best, mine := 0, 0
	for _, w := range list {
		a := appOf(w)
		if a == "" || call != "" && a != call {
			continue
		}
		mine++
		sc := callScore(a, w.Title)
		if sc < 0 {
			continue
		}
		if !w.Minimized {
			open = append(open, w)
		}
		switch {
		case sc == 0 || sc < best:
		case sc > best:
			best, titled = sc, []platform.WindowInfo{w}
		default:
			titled = append(titled, w)
		}
	}
	shown := slices.DeleteFunc(slices.Clone(titled), func(w platform.WindowInfo) bool { return w.Minimized })
	switch {
	case len(shown) == 1:
		return shown[0].ID, nil, ""
	case len(shown) > 1:
		return 0, shown, ""
	case len(titled) > 0:
		return titled[0].ID, nil, "" // minimised: its app's window in front stands in meanwhile (standInWindow)
	case call != "" && len(open) > 0: // the call's app, the window used last
		return open[0].ID, nil, ""
	case call != "" && mine > 0:
		return 0, nil, "only minimised " + call + " windows"
	case call != "":
		return 0, nil, "no " + call + " window open"
	case len(list) > 0 && !list[0].Minimized && appOf(list[0]) != "": // by hand, over a call app or a browser
		return list[0].ID, nil, ""
	}
	for _, w := range list { // by hand, nothing like a call: ask which of the two in front
		if !w.Minimized && len(cands) < 2 {
			cands = append(cands, w)
		}
	}
	if len(cands) == 1 {
		return 0, cands, "" // asked all the same: one window isn't a meeting by itself
	}
	return 0, cands, "no window open"
}

// standInWindow is the window that stands in for the meeting's window id while it is minimised: its app's in front that
// isn't minimised (not a toolbar), with the app's name; 0 when there is none, and always for a browser.
func standInWindow(id uint64) (uint64, string) {
	_, exe := recWindowProc(id)
	app := callApp(exe)
	if app == "" || slices.Contains(callBrowsers, app) { // a browser's other windows are other pages, not the call
		return 0, ""
	}
	list, err := recWindows()
	if err != nil {
		return 0, ""
	}
	for _, w := range list {
		if w.ID == id || w.Minimized || callScore(app, w.Title) < 0 {
			continue
		}
		if _, e := recWindowProc(w.ID); callApp(e) == app {
			return w.ID, app
		}
	}
	return 0, ""
}

// recAskWindow asks once on the island which window is the meeting (two of the candidates, or None).
func (v *voiceState) recAskWindow(r *meetRun, cands []platform.WindowInfo) {
	c := platform.IslandCard{ID: recWinCardID, MeetingSince: r.start, Kind: "info", Icon: "video", Title: "Which window is the meeting?",
		Text: "For the meeting's screenshots", Sticky: true}
	ids := map[string]uint64{}
	for i, w := range cands[:min(2, len(cands))] {
		b := fmt.Sprintf("w%d", i)
		ids[b] = w.ID
		c.Buttons = append(c.Buttons, platform.IslandButton{ID: b, Label: voiceClipN(w.Title, 24)})
	}
	c.Buttons = append(c.Buttons, platform.IslandButton{ID: "none", Label: "None"})
	v.s.ShowCard(c, func(b string) {
		m := r.rec
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.shots.win != winAsking {
			return
		}
		if id, ok := ids[b]; ok {
			m.shots.win, m.shots.id = winKnown, id
		} else {
			m.shots.win = winNone // None, or the card closed: no screenshots
		}
	})
}

// shotThumb is a 64×36 grey thumbnail (0..1) of img, each cell the mean of its pixels.
func shotThumb(img *image.RGBA) []float32 {
	const tw, th = 64, 36
	out := make([]float32, tw*th)
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return out
	}
	var n [tw * th]int
	for y := 0; y < h; y += max(1, h/(th*4)) { // a sample of rows and columns is enough
		row := img.Pix[y*img.Stride:]
		cy := y * th / h
		for x := 0; x < w; x += max(1, w/(tw*4)) {
			p := row[x*4:]
			i := cy*tw + x*tw/w
			out[i] += (0.299*float32(p[0]) + 0.587*float32(p[1]) + 0.114*float32(p[2])) / 255
			n[i]++
		}
	}
	for i := range out {
		if n[i] > 0 {
			out[i] /= float32(n[i])
		}
	}
	return out
}

// shotDiff is the mean difference of two thumbnails (0..1).
func shotDiff(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 1
	}
	var d float64
	for i := range a {
		d += float64(max(a[i]-b[i], b[i]-a[i]))
	}
	return d / float64(len(a))
}

// saveShot writes img as a JPEG (halved until it is at most recShotWide wide).
func saveShot(path string, img *image.RGBA) error {
	for img.Bounds().Dx() > recShotWide {
		img = halve(img)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: recShotJPEG}); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// halve scales img to half its size, each pixel the mean of four.
func halve(img *image.RGBA) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx()/2, b.Dy()/2
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		r0, r1 := img.Pix[(2*y)*img.Stride:], img.Pix[(2*y+1)*img.Stride:]
		o := out.Pix[y*out.Stride:]
		for x := 0; x < w; x++ {
			for c := 0; c < 4; c++ {
				o[x*4+c] = uint8((int(r0[8*x+c]) + int(r0[8*x+4+c]) + int(r1[8*x+c]) + int(r1[8*x+4+c]) + 2) / 4)
			}
		}
	}
	return out
}
