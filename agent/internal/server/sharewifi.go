// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
)

// A Mac asks the person first (platform.SteadyWiFiAllow, macOS's administrator prompt). Variables for the tests.
var (
	shareWiFiAsks  = platform.SteadyWiFiAsks
	shareWiFiAllow = platform.SteadyWiFiAllow
)

const shareWiFiPrompt = 3*time.Minute + 15*time.Second // the prompt waits three minutes for the password

// shareWiFi keeps this PC's Wi-Fi from pausing while its mouse is away or another PC's is here. It belongs to the
// manager's goroutine (watchShareMouse).
type shareWiFi struct {
	set    func(on bool) error
	every  time.Duration // asked for again this often while a mouse is shared
	keep   time.Duration // given back this long after the last one, so a mouse going back and forth doesn't switch it each time
	on     bool
	asked  time.Time // when it was last asked for
	wanted time.Time // when a mouse was last shared
	failed string    // the last refusal, as logged
}

func (w *shareWiFi) tick(may, shared bool, now time.Time) {
	if !may {
		w.end()
		return
	}
	if shared {
		w.wanted = now
	}
	switch {
	case shared && (!w.on || now.Sub(w.asked) >= w.every):
		w.on, w.asked = true, now
		w.say(w.set(true))
	case w.on && now.Sub(w.wanted) >= w.keep:
		w.end()
	}
}

func (w *shareWiFi) end() {
	if w.on {
		w.on = false
		w.say(w.set(false))
	}
}

func (w *shareWiFi) say(err error) {
	why := ""
	if err != nil {
		why = err.Error()
	}
	if why != "" && why != w.failed {
		logf("sharemouse: this PC's Wi-Fi may pause now and then: %s", why)
	}
	w.failed = why
}

// shareWiFiSet asks the system; nothing where the shared mouse isn't the real one (a demo, tests).
func (s *Server) shareWiFiSet(on bool) error {
	if _, real := s.smState().host.(platformShareHost); !real || s.opt.Demo {
		return nil
	}
	return platform.SteadyWiFi(on)
}

// shareWiFiMay: nobody has to be asked here, or the person said yes.
func (s *Server) shareWiFiMay() bool { return !shareWiFiAsks || s.cfg.Get().ShareMouse.WiFi }

// shareWiFiPost: POST /api/sharemouse/wifi {"on"} → the GET body. On asks for the Mac's administrator password the
// first time, so the answer can take minutes; nothing is saved when the person says no.
func (s *Server) shareWiFiPost(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On bool `json:"on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "on is true or false")
		return
	}
	if !shareWiFiAsks || s.opt.Demo {
		writeErr(w, http.StatusBadRequest, "this PC has no such setting")
		return
	}
	if in.On {
		rc := http.NewResponseController(w)
		rc.SetReadDeadline(time.Time{})
		rc.SetWriteDeadline(time.Now().Add(shareWiFiPrompt))
		if err := shareWiFiAllow(); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if _, err := s.cfg.Update(func(c *config.Config) error { c.ShareMouse.WiFi = in.On; return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	s.shareKick()
	s.sharePublish()
	writeJSON(w, http.StatusOK, s.smView())
}

// shareBusy: this PC's mouse is on another device, or another PC's mouse is here.
func (s *Server) shareBusy() bool {
	st := s.smState()
	st.mu.Lock()
	in := st.in != nil
	st.mu.Unlock()
	return in || s.shareAway()
}
