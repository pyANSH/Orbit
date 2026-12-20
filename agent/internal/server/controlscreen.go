// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// The control screen (PROTOCOL 55): the dashboard's control page (#control=1, components/control/) full screen on a
// display the user picks in Settings → General → Control screen, usually a small second monitor, so Home's
// shortcuts, Listen and Record, what's playing, the home's lights and plugs, Coding mode, Do Not Disturb, Lock PC,
// the phones and the latest notifications are one tap away. Windows only for now (platform.OpenControl).
//
//	GET  /api/app/control (local) → controlView
//	PUT  /api/app/control (local) {enabled?, onTop?, monitor?, label?, layout?} → controlView: enabled opens it at Orbit's start
//	     (and now); onTop false puts it behind every window, see-through (PROTOCOL 60.5), true in front again, at
//	     once; a new monitor moves it there when it's open; layout (PROTOCOL 55.2) is a whole layout to keep
//	     (400 with what's wrong, and nothing saved, when it isn't valid) or null for the default one again. The open
//	     screen reads it on its next poll.
//	POST /api/app/control (local) {op, monitor?, label?, id?} → {"ok":true,…}
//	     op "open": opens it (on monitor, saved, when given); "shortcut": runs Home's shortcut id as the island does
//	     (RunHomeShortcut: a screen or an app opens in the Orbit window); "dictate": starts a hands-free dictation
//	     into the app in front, or stops the one being spoken ({"dictating"}); "try" {level: done | turn | caution |
//	     urgent}: the open screen plays that alert once (controlView's try: the level and a count that goes up).
//	     controlView also has the agents' sessions and quiet (controlagents.go) and film (something is full screen).
//	GET  /api/app/control/window → {"off"}: go dark (the PC idle; not while something is full screen, app lock off).
//	POST /api/app/control/window {op, desk?} → {"ok":true}: "close" closes it; "reset" loads the page again at a fresh
//	     launch URL (its session is gone). With desk (the desktop clock's page on that display, PROTOCOL 58.6):
//	     "close" turns the desktop clock off, "reset" loads that display's page again. These two also work for a
//	     control page whose session is gone or locked (launcherGate: this PC, the dashboard origin, this OS user):
//	     they only close or reload this PC's own windows.
//
// The page's session follows the Orbit window's unlock and its expiry slides, like the quick launcher's (session.go).

// The control screen window, as variables so tests can fake it.
var (
	openControl      = platform.OpenControl
	closeControl     = platform.CloseControl
	resetControl     = platform.ResetControl
	controlOnTop     = platform.SetControlOnTop
	controlShown     = platform.ControlShown
	controlDisplays  = platform.ControlDisplays
	controlSupported = platform.ControlSupported
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/app/control", s.localOnly(s.getControl))
		s.mux.Handle("PUT /api/app/control", s.localOnly(s.putControl))
		s.mux.Handle("POST /api/app/control", s.localOnly(s.postControl))
		s.mux.Handle("POST /api/app/control/window", s.launcherGate(s.postControlWindow))
		s.mux.Handle("GET /api/app/control/window", s.launcherGate(s.getControlWindow))
	})
}

// ControlURL is a fresh launch URL for the control page: a control screen session with &control=1 in the fragment.
func (s *Server) ControlURL() string { return s.newLaunch(launch{control: true}) + "&control=1" }

// controlView is GET /api/app/control.
type controlView struct {
	Supported bool                      `json:"supported"`        // this PC can show it (Windows with WebView2)
	Open      bool                      `json:"open"`             // it's open now (hidden while its display is away)
	Enabled   bool                      `json:"enabled"`          // opens at Orbit's start
	OnTop     bool                      `json:"onTop"`            // in front of every window; false: behind them all, see-through
	Monitor   string                    `json:"monitor"`          // the display picked ("" none)
	Label     string                    `json:"label"`            // … as it was described when picked
	Present   bool                      `json:"present"`          // … is connected now
	Displays  []platform.ControlDisplay `json:"displays"`         // the displays now, primary first
	Dictating bool                      `json:"dictating"`        // a dictation is being spoken (Listen)
	Layout    *config.ControlLayout     `json:"layout,omitempty"` // the screen's layout (PROTOCOL 55.2); absent: the default one
	Film      bool                      `json:"film"`             // something is full screen on this PC (film mode "auto")
	Agents    controlAgents             `json:"agents"`           // the agents' sessions and quiet (controlagents.go)
	Try       *controlTryView           `json:"try,omitempty"`    // the latest alert tried from Settings
}

func (s *Server) controlView() controlView {
	c := s.cfg.Get().ControlScreen
	ds := controlDisplays()
	if ds == nil {
		ds = []platform.ControlDisplay{}
	}
	v := controlView{Supported: controlSupported(), Open: controlShown(), Enabled: c.Enabled, OnTop: !c.Behind, Monitor: c.Monitor, Label: c.Label, Displays: ds, Layout: c.Layout,
		Film: s.gameRunning(), Agents: s.controlAgents(), Try: s.controlTried()}
	v.Present = c.Monitor != "" && slices.ContainsFunc(ds, func(d platform.ControlDisplay) bool { return d.ID == c.Monitor })
	if voiceSupported() {
		v.Dictating = s.voice().dict.spoken() != nil
	}
	return v
}

func (s *Server) getControl(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.controlView())
}

// StartControlScreen opens the control screen when it's set to open at Orbit's start (cmd/orbit, after Start).
func (s *Server) StartControlScreen() {
	controlOnTop(!s.cfg.Get().ControlScreen.Behind)
	if c := s.cfg.Get().ControlScreen; c.Enabled && c.Monitor != "" {
		openControl(c.Monitor, s.ControlURL)
	}
}

var errNoDisplay = errors.New("Pick a display for the control screen first")

// saveControlMonitor keeps monitor (and its label) as the control screen's display.
func (s *Server) saveControlMonitor(monitor, label string) error {
	monitor, label = strings.TrimSpace(monitor), strings.TrimSpace(label)
	if monitor == "" || !config.ValidControlMonitor(monitor) || !config.ValidControlMonitor(label) {
		return errors.New("bad display")
	}
	_, err := s.cfg.Update(func(c *config.Config) error {
		c.ControlScreen.Monitor, c.ControlScreen.Label = monitor, label
		return nil
	})
	return err
}

func (s *Server) putControl(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		Enabled *bool           `json:"enabled"`
		OnTop   *bool           `json:"onTop"`
		Monitor *string         `json:"monitor"`
		Label   string          `json:"label"`
		Layout  json.RawMessage `json:"layout"` // absent: unchanged; null: the default one
	}
	if !decode(w, r, &in) {
		return
	}
	// the layout is checked first, so a bad one changes nothing
	var layout *config.ControlLayout
	reset := string(in.Layout) == "null"
	if len(in.Layout) > 0 && !reset {
		l, err := config.ParseControlLayout(in.Layout)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		layout = l
	}
	if in.Monitor != nil {
		if err := s.saveControlMonitor(*in.Monitor, in.Label); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if in.Enabled != nil {
		if *in.Enabled && st.Get().ControlScreen.Monitor == "" {
			writeErr(w, http.StatusBadRequest, errNoDisplay.Error())
			return
		}
		if _, err := st.Update(func(c *config.Config) error { c.ControlScreen.Enabled = *in.Enabled; return nil }); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if in.OnTop != nil {
		if _, err := st.Update(func(c *config.Config) error { c.ControlScreen.Behind = !*in.OnTop; return nil }); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if layout != nil || reset {
		if _, err := st.Update(func(c *config.Config) error { c.ControlScreen.Layout = layout; return nil }); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if trial(r) {
		ok(w)
		return
	}
	c := s.cfg.Get().ControlScreen
	if in.OnTop != nil {
		controlOnTop(!c.Behind)
	}
	switch {
	case in.Enabled != nil && *in.Enabled && !controlShown(): // "Open at startup" turned on: open it now too
		openControl(c.Monitor, s.ControlURL)
	case in.Monitor != nil && controlShown(): // another display: it moves there
		openControl(c.Monitor, s.ControlURL)
	}
	writeJSON(w, http.StatusOK, s.controlView())
}

func (s *Server) postControlWindow(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op   string `json:"op"`
		Desk string `json:"desk"` // the desktop clock's page on this display (PROTOCOL 58.6), not the control screen
	}
	if !decode(w, r, &in) {
		return
	}
	if !config.ValidControlMonitor(in.Desk) {
		writeErr(w, http.StatusBadRequest, "bad desk")
		return
	}
	logf("control: the page asks to %s it (desk %q)", in.Op, in.Desk)
	switch {
	case in.Op == "close" && in.Desk != "":
		s.closeDeskClock()
	case in.Op == "close":
		closeControl()
	case in.Op == "reset" && in.Desk != "":
		deskReset(in.Desk)
	case in.Op == "reset":
		resetControl()
	default:
		writeErr(w, http.StatusBadRequest, `op must be "close" or "reset"`)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) postControl(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op      string  `json:"op"`
		Monitor *string `json:"monitor"`
		Label   string  `json:"label"`
		ID      string  `json:"id"`
		Level   string  `json:"level"`
	}
	if !decode(w, r, &in) {
		return
	}
	switch in.Op {
	case "try":
		if !slices.Contains(controlLevels, in.Level) {
			writeErr(w, http.StatusBadRequest, `level must be "done", "turn", "caution" or "urgent"`)
			return
		}
		s.tryAlert(in.Level)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "open":
		if in.Monitor != nil {
			if err := s.saveControlMonitor(*in.Monitor, in.Label); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		mon := s.cfg.Get().ControlScreen.Monitor
		if mon == "" {
			writeErr(w, http.StatusBadRequest, errNoDisplay.Error())
			return
		}
		if !openControl(mon, s.ControlURL) {
			writeErr(w, http.StatusNotImplemented, "The control screen needs Windows with Microsoft Edge WebView2")
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "shortcut":
		if err := s.RunHomeShortcut(in.ID); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "dictate":
		on, err := s.controlDictate()
		if err != nil {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "dictating": on})
	default:
		writeErr(w, http.StatusBadRequest, `op must be "open", "shortcut", "dictate" or "try"`)
	}
}

// controlDictate is the control screen's Listen: a hands-free dictation (as the toggle shortcut's first press) into
// the app that has the keyboard — the control screen never takes it — or, while one is spoken, its stop (the words
// are typed). It reports whether one is being spoken now.
func (s *Server) controlDictate() (bool, error) {
	if !voiceSupported() {
		return false, errors.New("Dictation isn’t available on this PC")
	}
	v := s.voice()
	if r := v.dict.spoken(); r != nil {
		r.finish(true)
		return false, nil
	}
	if why := v.dictWhyNot(); why != "" {
		return false, errors.New(why)
	}
	v.dictStart(dictToggle, dictClock())
	return v.dict.spoken() != nil, nil
}

// controlIdleOff is how long the PC goes without input before the control screen turns off (dark) and, with the
// app lock on, locks: the same wait as the Orbit window's idle relock.
const controlIdleOff = idleRelock

// getControlWindow is GET /api/app/control/window → {"off":bool}: off while the PC has had no input for
// controlIdleOff. Like its POST, it needs no session (a locked page still goes dark). Going off locks the control
// screen's session when the app lock is on; a tap on the screen is input, so it wakes, and the PIN unlocks it.
// While something is full screen here (a film, a game: no input for long is normal) it stays on, unless the app
// lock is on: then going off and locking come first.
func (s *Server) getControlWindow(w http.ResponseWriter, r *http.Request) {
	off := s.opt.UserIdle() >= controlIdleOff && (s.cfg.Get().Locked() || !s.gameRunning())
	if off {
		s.holdControlSessions()
	}
	writeJSON(w, http.StatusOK, map[string]any{"off": off})
}

// holdControlSessions locks the control screen's session until its PIN (no-op without the app lock).
func (s *Server) holdControlSessions() {
	if !s.cfg.Get().Locked() {
		return
	}
	s.authMu.Lock()
	defer s.authMu.Unlock()
	for _, ss := range s.sessions {
		if ss.control {
			ss.unlocked, ss.held = false, true
		}
	}
}
