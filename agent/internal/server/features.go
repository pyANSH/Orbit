// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"orbit/internal/config"
	"orbit/internal/model"
)

// Features (PROTOCOL 48.5): one switch per thing Orbit can do, listed for every device in the dashboard's
// lib/shared/features.json. This table maps each id this PC has to its switch: a feature that already had a master
// switch reads and writes that setting (modules.calls, labs.screen, voice.enabled, …); the others are on unless
// their id is in config.featuresOff. A feature that is off stops at its routes (403 {"error":"module off"}, like the
// modules, docs/V3-API.md 5) and at its messages (accepted and dropped); the dashboard hides it (lib/features.ts).
// Each device has its own switches: they are never synced.

// feature is one row of the table. get / set use the existing switch; nil = a new switch (config.featuresOff).
// shell: the switch lives in the shell's settings (the quick launcher), not in config. paths are route prefixes and
// msgs message types refused while off; for the features that had a switch these stay as they were.
type feature struct {
	id    string
	get   func(c config.Config) bool
	set   func(c *config.Config, on bool)
	shell bool
	paths []string
	msgs  []string
}

var features = []feature{
	{id: "calls", get: func(c config.Config) bool { return c.Modules.Calls }, set: func(c *config.Config, on bool) { c.Modules.Calls = on }},
	{id: "notifications", get: func(c config.Config) bool { return c.Modules.Notifications }, set: func(c *config.Config, on bool) { c.Modules.Notifications = on },
		paths: []string{"/api/x/v1/notifications"}}, // the dashboard's /api/notifications has its own gate (requireModule)
	{id: "remote", get: func(c config.Config) bool { return c.Modules.Remote }, set: func(c *config.Config, on bool) { c.Modules.Remote = on }},
	{id: "screen", get: func(c config.Config) bool { return c.Labs.Screen }, set: func(c *config.Config, on bool) { c.Labs.Screen = on }},
	{id: "phone-screen", paths: []string{"/api/devices/*/mirror", "/api/devices/*/adb"}},
	{id: "clipboard", get: func(c config.Config) bool { return c.ClipboardSync }, set: func(c *config.Config, on bool) { c.ClipboardSync = on }},
	{id: "clip-history", get: func(c config.Config) bool { return !c.ClipHistoryOff }, set: func(c *config.Config, on bool) { c.ClipHistoryOff = !on }},
	{id: "screenshots", get: func(c config.Config) bool { return !c.Screenshots.Off }, set: func(c *config.Config, on bool) { c.Screenshots.Off = !on }},
	{id: "pc-shots", get: pcShotsOn, set: func(c *config.Config, on bool) { c.PCShots.On = on }},
	{id: "files", paths: []string{"/api/files", "/api/uploads", "/api/transfers"}, msgs: []string{msgShareFile}},
	{id: "find", msgs: []string{model.MsgRing, model.MsgRingStop}},
	{id: "island", get: func(c config.Config) bool { return c.Island.Media }, set: func(c *config.Config, on bool) { c.Island.SetShown(on) }},
	{id: "alerts", paths: []string{"/api/left-behind"}, msgs: []string{model.MsgLeftBehindAlert}},
	{id: "sync", paths: []string{"/api/devices/*/dnd"}, msgs: []string{model.MsgMediaSync, model.MsgDNDSync, model.MsgDNDSet}},
	{id: "automation", paths: []string{"/api/rules"}, msgs: []string{model.MsgHomeState, model.MsgAccessoryState, model.MsgRulesHere}},
	{id: "calendar", paths: []string{"/api/calendar", "/api/meeting-wake"}, msgs: []string{model.MsgCalendarSync}},
	{id: "notes", paths: []string{"/api/vault", "/api/x/v1/vault"}},
	{id: "voice", get: func(c config.Config) bool { return c.Voice.Enabled }, set: func(c *config.Config, on bool) { c.Voice.Enabled = on }},
	{id: "dictation", get: func(c config.Config) bool { return c.Voice.Dictation.On }, set: func(c *config.Config, on bool) { c.Voice.Dictation.On = on }},
	{id: "meetings", paths: []string{"/api/voice/meeting", "/api/meeting", "/api/x/v1/meeting"}},
	{id: "claude", get: func(c config.Config) bool { return c.Voice.Claude.Enabled }, set: func(c *config.Config, on bool) { c.Voice.Claude.Enabled = on }},
	{id: "agents", paths: []string{"/api/x/v1/agent/", "/api/x/v1/connect", "/api/x/v1/presence", "/api/x/v1/usage", "/api/agent/", "/api/agentlink", "/api/agents/remote", "/api/presence"}},
	{id: "quick-search", shell: true},
	{id: "downloads", get: func(c config.Config) bool { return c.WatchDownloads }, set: func(c *config.Config, on bool) { c.WatchDownloads = on }},
	// PROTOCOL 51. No paths: POST /api/sharemouse/in (another PC's mouse coming here) is gated by its own Accept switch
	// and the screen-control permission, never by this PC's own sharing switch.
	{id: "sharemouse", get: func(c config.Config) bool { return c.ShareMouse.On }, set: func(c *config.Config, on bool) { c.ShareMouse.On = on }},
	// PROTOCOL 53: off until turned on (it changes power settings and may close programs)
	{id: "coding", get: func(c config.Config) bool { return c.CodingOn }, set: func(c *config.Config, on bool) { c.CodingOn = on },
		paths: []string{"/api/coding", "/api/x/v1/coding"}},
	// PROTOCOL 54: off until turned on (it talks to cameras and smart devices on the home network)
	{id: "home", get: func(c config.Config) bool { return c.HomeOn }, set: func(c *config.Config, on bool) { c.HomeOn = on },
		paths: []string{"/api/home"}},
	// PROTOCOL 58 (Windows): the music screen, off until turned on; its switch is the music screen's own (PUT /api/music)
	{id: "music", get: func(c config.Config) bool { return c.Music.Enabled }, set: func(c *config.Config, on bool) { c.Music.Enabled = on && musicSupported() }},
	// PROTOCOL 57: off until turned on, and the first time only after the person read what it means (savedOn). Its
	// path is the phones' one: this PC's own dashboard edits and tests commands while it is off.
	{id: "commands", get: func(c config.Config) bool { return c.RunCommands.On },
		set:   func(c *config.Config, on bool) { c.RunCommands.On = on && c.RunCommands.Warned },
		paths: []string{runDevicePath}},
}

var errNoShell = errors.New("not supported on this machine")

// shareKind is a share message's kind ("file", "text", "url"; "" when it isn't one).
func shareKind(body json.RawMessage) string {
	var b struct {
		Kind string `json:"kind"`
	}
	json.Unmarshal(body, &b)
	return b.Kind
}

// msgShareFile stands for a share message carrying a file (a "share" of text or a link is the clipboard's).
const msgShareFile = "share:file"

func featureByID(id string) *feature {
	for i := range features {
		if features[i].id == id {
			return &features[i]
		}
	}
	return nil
}

// featureOn reports whether feature id is on here (unknown ids are on: they gate nothing).
func (s *Server) featureOn(id string) bool {
	f := featureByID(id)
	if f == nil {
		return true
	}
	return s.featureOnIn(f, s.cfg.Get())
}

func (s *Server) featureOnIn(f *feature, c config.Config) bool {
	switch {
	case f.shell:
		if s.opt.Shell == nil {
			return true
		}
		return s.opt.Shell.State().Launcher.On
	case f.get != nil:
		return f.get(c)
	}
	return !slices.Contains(c.FeaturesOff, f.id)
}

// offFeatures lists the features that are off in c, in the table's order (the config event's "offFeatures").
func (s *Server) offFeatures(c config.Config) []string {
	out := []string{}
	for i := range features {
		if !s.featureOnIn(&features[i], c) {
			out = append(out, features[i].id)
		}
	}
	return out
}

// onFeatures lists the features that are on in c, in the table's order (the config event's "onFeatures").
func (s *Server) onFeatures(c config.Config) []string {
	out := []string{}
	for i := range features {
		if s.featureOnIn(&features[i], c) {
			out = append(out, features[i].id)
		}
	}
	return out
}

// pathFeature: the feature whose routes path belongs to ("" none). "*" in a prefix matches one path segment.
func pathFeature(path string) string {
	for _, f := range features {
		for _, p := range f.paths {
			if pathUnder(path, p) {
				return f.id
			}
		}
	}
	return ""
}

func pathUnder(path, prefix string) bool {
	if !strings.Contains(prefix, "*") {
		return path == prefix || strings.HasPrefix(path, strings.TrimSuffix(prefix, "/")+"/") || strings.HasSuffix(prefix, "/") && strings.HasPrefix(path, prefix)
	}
	ps, xs := strings.Split(path, "/"), strings.Split(prefix, "/")
	if len(ps) < len(xs) {
		return false
	}
	for i, x := range xs {
		if x != "*" && x != ps[i] {
			return false
		}
	}
	return true
}

// featureRoute answers 403 {"error":"module off"} for a route of a feature that is off; false = answered.
func (s *Server) featureRoute(w http.ResponseWriter, r *http.Request) bool {
	if id := pathFeature(r.URL.Path); id != "" && !s.featureOn(id) {
		writeErr(w, http.StatusForbidden, "module off")
		return false
	}
	return true
}

// msgFeatureOn: the feature a message belongs to is on (messages of one that is off are accepted and dropped).
func (s *Server) msgFeatureOn(m model.Msg) bool {
	typ := m.Type
	if typ == model.MsgShare && shareKind(m.Body) == "file" {
		typ = msgShareFile
	}
	for _, f := range features {
		if slices.Contains(f.msgs, typ) {
			return s.featureOn(f.id)
		}
	}
	return true
}

// actionFeatureOK refuses an action of a feature that is off (ring and stop ringing: Find my devices).
func (s *Server) actionFeatureOK(w http.ResponseWriter, action string) bool {
	if (action == model.ActRing || action == model.ActRingStop) && !s.featureOn("find") ||
		(action == model.ActCodingOn || action == model.ActCodingOff) && !s.featureOn("coding") {
		writeErr(w, http.StatusForbidden, "module off")
		return false
	}
	return true
}

// featureView is one feature in GET /api/features.
type featureView struct {
	ID string `json:"id"`
	On bool   `json:"on"`
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/features", s.localOnly(s.getFeatures))
		s.mux.Handle("PUT /api/features", s.localOnly(s.putFeature))
	})
}

func (s *Server) featureList() []featureView {
	c := s.cfg.Get()
	out := make([]featureView, 0, len(features))
	for i := range features {
		out = append(out, featureView{ID: features[i].id, On: s.featureOnIn(&features[i], c)})
	}
	return out
}

// getFeatures: GET /api/features (local dashboard) → {"features":[{"id","on"}]}, in the table's order.
func (s *Server) getFeatures(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"features": s.featureList()})
}

// putFeature: PUT /api/features {"id","on"} (local dashboard) turns one feature on or off here → the list. A
// feature with a switch of its own changes that setting, with what changing it there does; the others go in and out
// of config.featuresOff.
func (s *Server) putFeature(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
		On *bool  `json:"on"`
	}
	if !decode(w, r, &in) {
		return
	}
	f := featureByID(in.ID)
	switch {
	case f == nil:
		writeErr(w, http.StatusBadRequest, "unknown feature")
		return
	case in.On == nil:
		writeErr(w, http.StatusBadRequest, "on is required")
		return
	}
	if trial(r) {
		saveFeature(s.cfgFor(r), f, *in.On)
		ok(w)
		return
	}
	if err := s.setFeature(f, *in.On); err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	s.getFeatures(w, r)
}

// setFeature turns f on or off and runs what its own switch runs after a change.
func (s *Server) setFeature(f *feature, on bool) error {
	if f.shell {
		if s.opt.Shell == nil {
			return errNoShell
		}
		s.opt.Shell.SetLauncher(&on, nil)
		s.publishConfig() // the switch isn't in config: tell the dashboards
		return nil
	}
	if err := saveFeature(s.cfg, f, on); err != nil {
		return err
	}
	switch f.id { // what the setting's own route does after a change
	case "clip-history":
		if !on {
			s.forgetClips()
		}
		s.syncClipWatch()
	case "pc-shots":
		s.syncPCShots()
	case "sharemouse":
		s.shareKick()
	case "coding":
		s.devicesChanged() // its actions and Status.codingMode come or go
	case "home":
		s.homeSync() // Home starts or stops (home.go)
	case "music":
		s.StartMusic() // the music screen starts or stops watching (music.go)
	}
	return nil
}

// publishConfig sends the "config" event now (a feature switch that lives outside config changed).
func (s *Server) publishConfig() { s.events.Publish("config", s.configEvent(s.cfg.Get())) }

// saveFeature writes a feature's switch (not a shell one) into st.
func saveFeature(st *config.Store, f *feature, on bool) error {
	_, err := st.Update(func(c *config.Config) error {
		if f.set != nil {
			f.set(c, on)
			return nil
		}
		c.FeaturesOff = slices.DeleteFunc(c.FeaturesOff, func(x string) bool { return x == f.id })
		if !on {
			c.FeaturesOff = append(c.FeaturesOff, f.id)
		}
		if len(c.FeaturesOff) == 0 {
			c.FeaturesOff = nil
		}
		return nil
	})
	return err
}
