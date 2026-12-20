// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"errors"
	"net/http"
	"net/url"
	"slices"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// The desktop clock (PROTOCOL 58.6, Windows, off by default): the control screen's page (PROTOCOL 55) on the desktop
// itself, behind every window and above the wallpaper, for a PC without a spare screen: one WebView2 window per
// display it's on (platform.ShowDeskClock), each with a control screen session of its own (DeskClockURL). The
// page's clock, desk clock and music mode are the control screen's, set in Settings → Control screen.
//
//	GET  /api/app/deskclock (local) → deskClockView
//	PUT  /api/app/deskclock (local) {enabled?, monitor?, place?, size?} → deskClockView
//
// The page's "close" and "reset" (POST /api/app/control/window {op, desk}) turn it off, or load one display's page
// again at a fresh launch URL.

// The desktop clock's windows, as variables so tests can fake them.
var (
	deskShow    = platform.ShowDeskClock
	deskHide    = platform.HideDeskClock
	deskReset   = platform.ResetDeskClock
	deskShown   = platform.DeskClockShown
	deskStatus  = platform.DeskClockStatus
	deskSupport = platform.DeskClockSupported
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/app/deskclock", s.localOnly(s.getDeskClock))
		s.mux.Handle("PUT /api/app/deskclock", s.localOnly(s.putDeskClock))
	})
}

// DeskClockURL is a fresh launch URL for the desktop clock's page on display key: a control screen session of its
// own (one per display: a reloaded page replaces only its own), with &control=1&desk=<key> in the fragment.
func (s *Server) DeskClockURL(key string) string {
	return s.newLaunch(launch{control: true, desk: key}) + "&control=1&desk=" + url.QueryEscape(key)
}

// syncDeskClock shows the desktop clock as the settings have it, or takes it away (StartMusic: at Orbit's start and
// whenever the settings change).
func (s *Server) syncDeskClock() {
	d := s.cfg.Get().DeskClock
	if d.Enabled && deskSupport() {
		deskShow(platform.DeskClockOptions{Monitor: d.Monitor, Place: d.PlaceOr(), Size: d.SizeOr()}, s.DeskClockURL)
	} else {
		deskHide()
	}
	s.musicPublish() // the control page's music roles follow whether it shows anywhere
}

// closeDeskClock is the page's close: it turns the desktop clock off.
func (s *Server) closeDeskClock() {
	s.cfg.Update(func(c *config.Config) error { c.DeskClock.Enabled = false; return nil })
	s.StartMusic()
}

type deskClockView struct {
	Supported bool                      `json:"supported"`
	Enabled   bool                      `json:"enabled"`
	Monitor   string                    `json:"monitor"`
	Place     string                    `json:"place"`
	Size      string                    `json:"size"`
	Displays  []platform.ControlDisplay `json:"displays"`
	Status    platform.DeskClockStat    `json:"status"`
}

func (s *Server) deskClockView() deskClockView {
	d := s.cfg.Get().DeskClock
	ds := controlDisplays()
	if ds == nil {
		ds = []platform.ControlDisplay{}
	}
	st := deskStatus()
	if st.Monitors == nil {
		st.Monitors = []string{}
	}
	return deskClockView{Supported: deskSupport(), Enabled: d.Enabled, Monitor: d.Monitor, Place: d.PlaceOr(),
		Size: d.SizeOr(), Displays: ds, Status: st}
}

func (s *Server) getDeskClock(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.deskClockView())
}

func (s *Server) putDeskClock(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	var in struct {
		Enabled *bool   `json:"enabled"`
		Monitor *string `json:"monitor"`
		Place   *string `json:"place"`
		Size    *string `json:"size"`
	}
	if !decode(w, r, &in) {
		return
	}
	_, err := st.Update(func(c *config.Config) error {
		d := &c.DeskClock
		if in.Enabled != nil {
			if *in.Enabled && !deskSupport() {
				return errors.New("The desktop clock needs Windows with Microsoft Edge WebView2")
			}
			d.Enabled = *in.Enabled
		}
		if in.Monitor != nil {
			if !config.ValidControlMonitor(*in.Monitor) {
				return errors.New("monitor: a display's name, \"all\" or \"\"")
			}
			d.Monitor = *in.Monitor
		}
		if in.Place != nil {
			if !slices.Contains(config.DeskPlaces, *in.Place) {
				return errors.New("place: full, top-left, top-right, bottom-left or bottom-right")
			}
			d.Place = *in.Place
		}
		if in.Size != nil {
			if !slices.Contains(config.DeskSizes, *in.Size) {
				return errors.New("size: small, medium or large")
			}
			d.Size = *in.Size
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	s.StartMusic() // shows, moves or hides it (syncDeskClock), and the music's roles follow
	writeJSON(w, http.StatusOK, s.deskClockView())
}
