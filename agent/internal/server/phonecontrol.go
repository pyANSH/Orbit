// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"net/http"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/sharemouse"
)

// How this PC controls each Android phone (PROTOCOL 52.2): through the Orbit app on the phone ("Control from your
// PC", no adb) or Wireless debugging (adb). One choice per phone, used by Phone screen and the shared mouse.
//
//	GET /api/phonecontrol, PUT /api/phonecontrol   the dashboard on this PC only

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/phonecontrol", s.localOnly(s.getPhoneControl))
		s.mux.Handle("PUT /api/phonecontrol", s.localOnly(s.putPhoneControl))
	})
}

type phoneControlJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Via     string `json:"via"`
	Default bool   `json:"default"`
	App     string `json:"app"`
	Adb     string `json:"adb"`
}

type phoneControlView struct {
	Phones []phoneControlJSON `json:"phones"`
}

func (s *Server) phoneControlView() phoneControlView {
	cfg := s.cfg.Get()
	v := phoneControlView{Phones: []phoneControlJSON{}}
	for _, d := range s.controlPhones() {
		via, def := phoneVia(cfg, d.ID)
		j := phoneControlJSON{ID: d.ID, Name: d.Name, Via: via, Default: def, App: appStatus(d), Adb: s.adbStatusOf(cfg, d)}
		if s.opt.Demo && j.Adb == "setup" && (cfg.Adb[d.ID] != "" || cfg.PhoneVia[d.ID] == config.PhoneViaAdb) { // demo has no adb
			j.Adb = map[bool]string{true: "ready", false: "offline"}[d.Online]
		}
		v.Phones = append(v.Phones, j)
	}
	return v
}

func (s *Server) getPhoneControl(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.phoneControlView())
}

// putPhoneControl: PUT /api/phonecontrol {"id", "via": "app" | "adb"} → the GET body, or 400 {"error"}. A change
// ends the phone's Phone screen and shared mouse session; the next one uses the new way.
func (s *Server) putPhoneControl(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID  string `json:"id"`
		Via string `json:"via"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That choice couldn't be read."})
		return
	}
	if in.Via != config.PhoneViaApp && in.Via != config.PhoneViaAdb {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Choose the Orbithread app or Wireless debugging."})
		return
	}
	found := false
	for _, d := range s.controlPhones() {
		found = found || d.ID == in.ID
	}
	if !found {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That isn't one of your Android phones."})
		return
	}
	old, _ := phoneVia(s.cfg.Get(), in.ID)
	if _, err := s.cfg.Update(func(c *config.Config) error {
		if c.PhoneVia == nil {
			c.PhoneVia = map[string]string{}
		}
		c.PhoneVia[in.ID] = in.Via
		return nil
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	if old != in.Via {
		s.phoneControlSwitched(in.ID)
	}
	s.phoneControlPublish()
	writeJSON(w, http.StatusOK, s.phoneControlView())
}

// phoneControlSwitched ends what runs on the phone the old way and leaves nothing of it behind: its Phone screen, the
// shared mouse there, its link (a closed link never writes a state again: shareSetLinkState), the state its last
// attempt left, its control stream and the wake throttle. Switched to the Orbit app, the phone is woken at once, so
// its stream is open by the first push.
func (s *Server) phoneControlSwitched(id string) {
	app := s.viaApp(id)
	logf("control: %s is now controlled %s", s.devName(id), map[bool]string{true: "through the Orbithread app", false: "over Wireless debugging"}[app])
	go s.stopMirror(id)
	st := s.smState()
	if _, on := st.m.Where(); on == id {
		st.m.Return(sharemouse.ByDevice)
	}
	st.mu.Lock()
	l := st.links[id]
	delete(st.links, id)
	delete(st.states, id)
	st.mu.Unlock()
	if l != nil {
		l.close()
	}
	s.ctrl().forgetPhone(id)
	if app {
		if d, ok := s.reg.Device(id); ok && d.Online && !d.Off {
			s.ctrlWake(id, model.ControlBody{Open: true}, true)
		}
	}
	s.shareKick()
	s.sharePublish()
}

// phoneControlPublish sends the "phonecontrol" event (no payload) when the GET body changed since the last one.
func (s *Server) phoneControlPublish() {
	if s.reg == nil {
		return
	}
	b, _ := json.Marshal(s.phoneControlView())
	h := s.ctrl()
	h.mu.Lock()
	changed := h.pcSig != string(b)
	h.pcSig = string(b)
	h.mu.Unlock()
	if changed {
		s.events.PublishLocal("phonecontrol", nil)
	}
}
