// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// Privacy mode and pausing Orbit (PROTOCOL 48).
//
// Privacy mode keeps personal content off this PC's screen and out of the event stream: phone notifications don't
// pop up, one-time codes stay off the island, and mirrored notifications aren't sent to the
// dashboard or other subscribers (they still land in the feed, so nothing is lost). It's on while the user turns it
// on by hand, and by itself while this screen is shared — in a meeting app or browser (platform.ScreenShareApp) or
// with a paired device through Orbit — unless privacy.autoOff.
//
// A pause turns Orbit off for a while: nothing pops up or rings, no message goes out or comes in, and paired
// devices can't reach or control this PC (503 with "paused"). The dashboard on this PC keeps working, to resume.
// "Turn Orbit off" is the same pause with no end (config.privacy.off): it lasts over a restart until the user turns
// Orbit on, and also lets the microphone go (voice.go manage) and keeps the island empty (island_status.go).

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/privacy", s.localOnly(s.getPrivacy))
		s.mux.Handle("PUT /api/privacy", s.localOnly(s.putPrivacy))
		s.mux.Handle("PUT /api/pause", s.localOnly(s.putPause))
		s.mux.Handle("DELETE /api/pause", s.localOnly(s.deletePause))
	})
}

// Swapped by tests.
var (
	shareDetect = platform.ScreenShareApp // the app sharing this screen now ("" = none)
	privacyTick = 3 * time.Second
	// how often while a meeting is on: a share then is likely, and the island must turn plain soon
	privacyMeetTick = time.Second
	islandPlainSet  = platform.SetIslandPlain
	islandCaptured  = platform.IslandInCapture
)

type privacyState struct {
	mu          sync.Mutex
	siteSharing bool        // includes shares with automatic privacy mode turned off
	sharing     string      // the app sharing this screen at the last look ("" = none)
	last        privacyView // the view published last
	latch       *meetRun    // a browser shared this screen during this meeting: the island stays plain until it ends
}

var privacyOf sync.Map // *Server → *privacyState

func (s *Server) priv() *privacyState {
	v, _ := privacyOf.LoadOrStore(s, &privacyState{})
	return v.(*privacyState)
}

type privacyView struct {
	On          bool       `json:"on"`          // privacy mode is on now
	Manual      bool       `json:"manual"`      // turned on by hand
	Auto        bool       `json:"auto"`        // turns on by itself while this screen is shared
	Sharing     bool       `json:"sharing"`     // this screen is shared now
	SharingWith string     `json:"sharingWith"` // with what ("Zoom", "a phone through Orbit"), "" when unknown or not shared
	Paused      bool       `json:"paused"`
	PausedUntil *time.Time `json:"pausedUntil"` // nil while off (no end)
	Off         bool       `json:"off"`         // off until turned on (paused is true too)
}

// sharingWith: what this screen is shared with now — a paired device's screen session, else the app the last look
// found; "" = not shared.
func (s *Server) sharingWith() string {
	s.screenMu.Lock()
	name := ""
	for _, ss := range s.ext().screen.byHash {
		if !ss.local && ss.streaming {
			name = ss.name
			break
		}
	}
	s.screenMu.Unlock()
	if name != "" {
		return name + " through Orbithread"
	}
	st := s.priv()
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.sharing
}

func (s *Server) privacyView() privacyView {
	p := s.cfg.Get().Privacy
	with := s.sharingWith()
	v := privacyView{Manual: p.On, Auto: !p.AutoOff, Sharing: with != "", SharingWith: with}
	v.On = v.Manual || v.Auto && v.Sharing
	switch {
	case p.Off:
		v.Paused, v.Off = true, true
	case p.Paused(s.opt.Now()):
		v.Paused, v.PausedUntil = true, p.PausedUntil
	}
	return v
}

// privacyOn: privacy mode is on now.
func (s *Server) privacyOn() bool { return s.privacyView().On }

// paused: Orbit is paused now, for a while or until turned on.
func (s *Server) paused() bool { return s.cfg.Get().Privacy.Paused(s.opt.Now()) }

// isOff: Orbit is off until turned on (a pause with no end).
func (s *Server) isOff() bool { return s.cfg.Get().Privacy.Off }

// pausedWord is what refusals say while paused: "Orbit is off" or "Orbit is paused".
func (s *Server) pausedWord() string {
	if s.isOff() {
		return "Orbithread is off"
	}
	return "Orbithread is paused"
}

// publishPrivacy tells the dashboard when the view changed (and logs the changes that matter).
func (s *Server) publishPrivacy() {
	v := s.privacyView()
	st := s.priv()
	st.mu.Lock()
	old := st.last
	changed := v.On != old.On || v.Manual != old.Manual || v.Auto != old.Auto || v.SharingWith != old.SharingWith ||
		v.Paused != old.Paused || v.Off != old.Off || !timeEq(v.PausedUntil, old.PausedUntil)
	st.last = v
	st.mu.Unlock()
	if !changed {
		return
	}
	if goos == "darwin" && (v.Paused || v.On || v.Sharing) {
		s.stopIslandSites()
	}
	if v.On != old.On {
		why := "turned on"
		if !v.Manual && v.Sharing {
			why = "this screen is shared with " + v.SharingWith
		}
		if v.On {
			logf("privacy mode on (%s)", why)
		} else {
			logf("privacy mode off")
		}
	}
	switch {
	case v.Off && !old.Off:
		logf("Orbithread turned off until turned on")
	case v.Paused && v.PausedUntil != nil && (!old.Paused || old.Off || !timeEq(v.PausedUntil, old.PausedUntil)):
		logf("Orbithread paused until %s", v.PausedUntil.Local().Format("15:04"))
	case !v.Paused && old.Paused:
		logf("Orbithread resumed")
		s.talkRunWaiting() // what devices wrote to ended sessions before the pause (agenttalk.go)
	}
	s.events.PublishLocal("privacy", v)
	if v.Off != old.Off && s.opt.OnOff != nil { // the tray's "Turn Orbit off" / "Turn Orbit on"
		s.opt.OnOff(v.Off)
	}
}

func timeEq(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

// shareLook is the app sharing this screen now for privacy mode ("" with it off), and makes the island plain meanwhile
// where a share could show it (platform/islandplain.go), whatever privacy mode is set to. The bar a browser shows
// while it shares can be hidden, so during a meeting the island stays plain after a browser shared, until it ends.
func (s *Server) shareLook() string {
	c := s.cfg.Get()
	seen := islandCaptured(c.Island.InShare)
	app := ""
	sites := goos == "darwin" && len(c.IslandSites) != 0
	if seen || !c.Privacy.AutoOff || sites {
		app = shareDetect()
	}
	st, r := s.priv(), s.voice().meetNow()
	st.mu.Lock()
	switch {
	case st.latch != nil && st.latch != r:
		st.latch = nil
	case r != nil && (app == "your browser" || slices.Contains(callBrowsers, callApp(app))):
		st.latch = r
	}
	st.siteSharing = sites && (app != "" || st.latch != nil)
	plain := seen && (app != "" || st.latch != nil)
	st.mu.Unlock()
	islandPlainSet(plain)
	if sites && (app != "" || plain) {
		s.stopIslandSites()
	}
	if c.Privacy.AutoOff {
		return ""
	}
	return app
}

// watchPrivacy looks for screen sharing and the end of a pause every privacyTick.
func (s *Server) watchPrivacy(ctx context.Context) {
	t := time.NewTimer(privacyTick)
	defer t.Stop()
	defer islandPlainSet(false)
	for {
		app := s.shareLook()
		st := s.priv()
		st.mu.Lock()
		st.sharing = app
		st.mu.Unlock()
		s.publishPrivacy()
		wait := privacyTick
		if s.voice().meetOn() {
			wait = min(wait, privacyMeetTick)
		}
		t.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) getPrivacy(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.privacyView())
}

// putPrivacy: {"on":bool,"auto":bool}, either may be left out.
func (s *Server) putPrivacy(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		On   *bool `json:"on"`
		Auto *bool `json:"auto"`
	}
	if !decode(w, r, &in) {
		return
	}
	if _, err := st.Update(func(c *config.Config) error {
		if in.On != nil {
			c.Privacy.On = *in.On
			if !*in.On && in.Auto == nil && !c.Privacy.AutoOff && s.sharingWith() != "" {
				c.Privacy.AutoOff = true // off while sharing means off (the switch, like the shortcut)
			}
		}
		if in.Auto != nil {
			c.Privacy.AutoOff = !*in.Auto
		}
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	if in.Auto != nil && !*in.Auto { // forget what the last look found
		st := s.priv()
		st.mu.Lock()
		st.sharing = ""
		st.mu.Unlock()
	}
	s.publishPrivacy()
	writeJSON(w, http.StatusOK, s.privacyView())
}

// TogglePrivacy turns privacy mode on or off by hand (the Home and island shortcut). Turning it off while this
// screen is shared also turns off the automatic switch, so it stays off.
func (s *Server) TogglePrivacy() error {
	on := !s.privacyOn()
	_, err := s.cfg.Update(func(c *config.Config) error {
		c.Privacy.On = on
		if !on && !c.Privacy.AutoOff && s.sharingWith() != "" {
			c.Privacy.AutoOff = true // off while sharing means off: the user asked for it
		}
		return nil
	})
	s.publishPrivacy()
	return err
}

// putPause: {"hours":1–24} (or {"minutes":n}) pauses Orbit from now; {"off":true} turns it off until turned on
// (a meeting followed or recorded here answers 409 with "meeting" unless "stop":true: the dashboard asks first).
func (s *Server) putPause(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hours   float64 `json:"hours"`
		Minutes float64 `json:"minutes"`
		Off     bool    `json:"off"`
		Stop    bool    `json:"stop"` // stop a meeting being followed or recorded
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Off {
		if m := s.meetingNow(); m != "" && !in.Stop {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]any{"error": offMeetingAsk(m), "meeting": m})
			return
		}
		if err := s.TurnOff(); err != nil {
			writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.privacyView())
		return
	}
	d := time.Duration(in.Hours*float64(time.Hour)) + time.Duration(in.Minutes*float64(time.Minute))
	if d < time.Minute || d > config.MaxPause {
		writeErr(w, http.StatusBadRequest, "pause for 1 minute to 24 hours")
		return
	}
	until := s.opt.Now().Add(d).UTC().Truncate(time.Second)
	if _, err := s.cfg.Update(func(c *config.Config) error { c.Privacy.PausedUntil, c.Privacy.Off = &until, false; return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	s.publishPrivacy()
	writeJSON(w, http.StatusOK, s.privacyView())
}

func (s *Server) deletePause(w http.ResponseWriter, r *http.Request) {
	if err := s.TurnOn(); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.privacyView())
}

// TurnOff turns Orbit off until turned on (the tray, the dashboard): a meeting followed or recorded here stops
// with it (voice.go watches the pause). The feature switches stay as they are.
func (s *Server) TurnOff() error {
	_, err := s.cfg.Update(func(c *config.Config) error { c.Privacy.Off, c.Privacy.PausedUntil = true, nil; return nil })
	s.publishPrivacy()
	return err
}

// TurnOn ends "off" and any pause: everything comes back as it was and catches up as after being offline.
func (s *Server) TurnOn() error {
	_, err := s.cfg.Update(func(c *config.Config) error { c.Privacy.Off, c.Privacy.PausedUntil = false, nil; return nil })
	s.publishPrivacy()
	return err
}

// OnOrbitOff sets what runs when Orbit turns off or on (the tray's label) and runs it once now. Call it before Run.
func (s *Server) OnOrbitOff(f func(off bool)) {
	s.opt.OnOff = f
	f(s.isOff())
}

// TogglePower is the tray's "Turn Orbit off" / "Turn Orbit on". During a meeting it opens Settings → Privacy mode &
// pause instead, where the dashboard asks before stopping the meeting.
func (s *Server) TogglePower() {
	switch {
	case s.isOff():
		if err := s.TurnOn(); err != nil {
			logf("turn Orbithread on: %v", err)
		}
	case s.meetingNow() != "":
		s.Show(SheetIntent("settings", "pause"))
	default:
		if err := s.TurnOff(); err != nil {
			logf("turn Orbithread off: %v", err)
		}
	}
}

// meetingNow: "record" while a meeting is recorded here, "listen" while one is followed, "" otherwise.
func (s *Server) meetingNow() string {
	r := s.voice().meetNow()
	switch {
	case r == nil:
		return ""
	case r.rec.now() == recOn || r.rec.now() == recAsking:
		return "record"
	}
	return "listen"
}

// offMeetingAsk is the question the dashboard shows before turning Orbit off during a meeting.
func offMeetingAsk(m string) string {
	if m == "record" {
		return "A meeting is being recorded. Stop it and turn Orbithread off?"
	}
	return "Orbithread is following a meeting. Stop it and turn Orbithread off?"
}

// refusePaused answers a paired device while Orbit is paused: 503 with when it's back, or "off" with no end.
func (s *Server) refusePaused(w http.ResponseWriter) {
	c := s.cfg.Get()
	body := map[string]any{"paused": true}
	if c.Privacy.Off || c.Privacy.PausedUntil == nil {
		body["error"], body["off"] = "Orbithread is off on "+nonEmpty(c.Name, "this PC")+".", true
	} else {
		body["error"] = "Orbithread is paused on " + nonEmpty(c.Name, "this PC") + " until " + c.Privacy.PausedUntil.Local().Format("3:04 PM") + "."
		body["until"] = c.Privacy.PausedUntil
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", "300")
	w.WriteHeader(http.StatusServiceUnavailable)
	json.NewEncoder(w).Encode(body)
}
