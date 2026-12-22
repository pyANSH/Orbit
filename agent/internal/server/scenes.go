// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Scenes (PROTOCOL 16): each agent keeps its own list in config; GET /api/scenes merges every online agent's.

const (
	maxScenes     = 50
	maxSceneSteps = 20
	scenesTimeout = 3 * time.Second
)

type scenesBody struct {
	Scenes []model.Scene `json:"scenes"`
}

// getScenes: ?local=1 is this agent's own list (what other agents fetch); otherwise the merged list.
func (s *Server) getScenes(w http.ResponseWriter, r *http.Request) {
	if truthy(r.URL.Query().Get("local")) {
		writeJSON(w, http.StatusOK, scenesBody{Scenes: s.cfg.Get().Scenes})
		return
	}
	writeJSON(w, http.StatusOK, scenesBody{Scenes: s.Scenes(r.Context())})
}

// Scenes is this agent's scenes merged with those of every online paired agent (dedupe by id, newest wins).
// Another agent can't replace one of ours: our ids are taken first (PROTOCOL 19.3).
func (s *Server) Scenes(ctx context.Context) []model.Scene {
	own := s.cfg.Get().Scenes
	mine := map[string]bool{}
	for _, sc := range own {
		mine[sc.ID] = true
	}
	lists := [][]model.Scene{own}
	for _, l := range s.remoteScenes(ctx) {
		lists = append(lists, slices.DeleteFunc(l, func(sc model.Scene) bool { return mine[sc.ID] }))
	}
	return mergeScenes(lists...)
}

// mergeScenes keeps the first position of every id and the copy with the newest UpdatedAt (earlier list on ties).
func mergeScenes(lists ...[]model.Scene) []model.Scene {
	out := []model.Scene{}
	at := map[string]int{}
	for _, list := range lists {
		for _, sc := range list {
			if sc.ID == "" {
				continue
			}
			i, seen := at[sc.ID]
			switch {
			case !seen:
				at[sc.ID] = len(out)
				out = append(out, sc)
			case sc.UpdatedAt.After(out[i].UpdatedAt):
				out[i] = sc
			}
		}
	}
	return out
}

// remoteScenes asks every online agent for its own scenes in parallel; agents that fail are skipped.
func (s *Server) remoteScenes(ctx context.Context) [][]model.Scene {
	if s.opt.Demo || s.reg == nil {
		return nil
	}
	var agents []model.Device
	for _, d := range s.reg.Snapshot(true) {
		if d.Source == "agent" && d.Online && d.Host != "" && s.pairedAgent(d.ID) {
			agents = append(agents, d)
		}
	}
	out := make([][]model.Scene, len(agents))
	ctx, cancel := context.WithTimeout(ctx, scenesTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for i, d := range agents {
		wg.Go(func() { out[i] = s.fetchScenes(ctx, d) })
	}
	wg.Wait()
	return out
}

func (s *Server) fetchScenes(ctx context.Context, d model.Device) []model.Scene {
	port := d.Port
	if port == 0 {
		port = model.DefaultPort
	}
	url := "http://" + net.JoinHostPort(d.Host, strconv.Itoa(port)) + "/api/scenes?local=1"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	resp, err := s.opt.Client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var body scenesBody
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body) != nil {
		return nil // older agents have no scenes
	}
	now := s.opt.Now().UTC()
	out := body.Scenes[:0]
	for i, sc := range body.Scenes {
		if i == maxScenes || sc.ID == "" || len(sc.ID) > 64 || len(sc.Steps) > maxSceneSteps {
			continue
		}
		// Another PC's list is input, not config: a scene with a step this agent wouldn't let its own user save
		// is dropped whole, never run in part.
		if slices.ContainsFunc(sc.Steps, func(st model.SceneStep) bool { return !knownAction(st.Action) }) {
			continue
		}
		if sc.UpdatedAt.After(now) { // a clock ahead (or a lie) must not win every merge
			sc.UpdatedAt = now
		}
		sc.Name = platform.CleanDisplay(sc.Name, 64)
		out = append(out, sc)
	}
	return out
}

// putScenes replaces this agent's list: {"scenes":[…]} (a bare array works too).
func (s *Server) putScenes(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if !decode(w, r, &raw) {
		return
	}
	var in scenesBody
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '[' {
		if json.Unmarshal(t, &in.Scenes) != nil {
			writeErr(w, http.StatusBadRequest, "invalid JSON")
			return
		}
	} else if json.Unmarshal(raw, &in) != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	cfg, err := s.cfg.Update(func(c *config.Config) error {
		list, err := normalizeScenes(in.Scenes, c.Scenes, s.opt.Now().UTC())
		if err != nil {
			return err
		}
		c.Scenes = list
		return nil
	})
	var bad badScene
	switch {
	case errors.As(err, &bad):
		writeErr(w, http.StatusBadRequest, string(bad))
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	if s.opt.OnScenes != nil {
		go s.opt.OnScenes()
	}
	writeJSON(w, http.StatusOK, scenesBody{Scenes: cfg.Scenes})
}

type badScene string

func (b badScene) Error() string { return string(b) }

// normalizeScenes validates a new list. New ids are generated; UpdatedAt is now for new or changed scenes and
// kept for unchanged ones.
func normalizeScenes(in, old []model.Scene, now time.Time) ([]model.Scene, error) {
	if len(in) > maxScenes {
		return nil, badScene(fmt.Sprintf("at most %d scenes", maxScenes))
	}
	out := make([]model.Scene, 0, len(in))
	ids := map[string]bool{}
	for _, sc := range in {
		sc.ID, sc.Name, sc.Icon = strings.TrimSpace(sc.ID), strings.TrimSpace(sc.Name), strings.TrimSpace(sc.Icon)
		if sc.ID == "" {
			sc.ID = "s:" + config.RandomHex(4)
		}
		switch {
		case len(sc.ID) > 64:
			return nil, badScene("scene id is too long")
		case ids[sc.ID]:
			return nil, badScene("two scenes have the id " + sc.ID)
		case !validName(sc.Name):
			return nil, badScene("scene name must be 1–64 characters")
		case sc.Icon != "" && !slices.Contains(model.SceneIcons, sc.Icon):
			return nil, badScene("unknown scene icon " + strconv.Quote(sc.Icon))
		case len(sc.Steps) > maxSceneSteps:
			return nil, badScene(fmt.Sprintf("%s: at most %d steps", sc.Name, maxSceneSteps))
		}
		ids[sc.ID] = true
		steps := make([]model.SceneStep, 0, len(sc.Steps))
		for _, st := range sc.Steps {
			st.DeviceID, st.Action = strings.TrimSpace(st.DeviceID), strings.TrimSpace(st.Action)
			switch {
			case st.DeviceID == "" || len(st.DeviceID) > 128:
				return nil, badScene(sc.Name + ": every step needs a device")
			case !knownAction(st.Action):
				return nil, badScene(sc.Name + ": unknown action " + strconv.Quote(st.Action))
			case st.DelaySec < 0 || st.DelaySec > 3600:
				return nil, badScene(sc.Name + ": delaySec must be between 0 and 3600")
			}
			v, msg := stepValue(st.Action, st.Value)
			if msg != "" {
				return nil, badScene(sc.Name + ": " + msg)
			}
			st.Value = v
			if !model.Delayable[st.Action] {
				st.DelaySec = 0
			}
			steps = append(steps, st)
		}
		sc.Steps = steps
		sc.UpdatedAt = now
		if i := slices.IndexFunc(old, func(o model.Scene) bool { return o.ID == sc.ID }); i >= 0 && sameScene(old[i], sc) {
			sc.UpdatedAt = old[i].UpdatedAt
		}
		out = append(out, sc)
	}
	return out, nil
}

func sameScene(a, b model.Scene) bool {
	a.UpdatedAt, b.UpdatedAt = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

// stepValue is the value a scene step or rule action keeps: volume_set's level (0–100, required), coding_on and
// coding_off's minutes (1–1440; none = no end); any other action has none. msg says what is wrong ("" = fine).
func stepValue(action string, v *int) (*int, string) {
	switch action {
	case model.ActVolumeSet:
		if v == nil || *v < 0 || *v > 100 {
			return nil, "volume must be between 0 and 100"
		}
		return v, ""
	case model.ActCodingOn, model.ActCodingOff:
		if v != nil && (*v < 1 || *v > codingMaxMinutes) {
			return nil, "Coding mode minutes must be between 1 and 1440"
		}
		return v, ""
	}
	return nil, ""
}

// knownAction: an action a scene step may name (validated again by whoever runs it).
func knownAction(a string) bool {
	if id, ok := strings.CutPrefix(a, model.CustomPrefix); ok {
		return id != ""
	}
	return a == model.ActWake || slices.Contains(Builtins, a)
}

// ownScene looks an id up in this agent's own scenes only. Rules and shortcuts run with nobody looking, so they
// never take a scene from another PC's list: that PC could put any steps under an id they name (PROTOCOL 19.3).
func (s *Server) ownScene(id string) (model.Scene, bool) {
	own := s.cfg.Get().Scenes
	if i := slices.IndexFunc(own, func(sc model.Scene) bool { return sc.ID == id }); i >= 0 {
		return own[i], true
	}
	return model.Scene{}, false
}

// FindScene looks an id up in this agent's scenes, then in the merged list. Only for a run the user starts by
// hand (the dashboard, the tray menu), where they picked that scene from the list.
func (s *Server) FindScene(ctx context.Context, id string) (model.Scene, bool) {
	if sc, ok := s.ownScene(id); ok {
		return sc, true
	}
	all := s.Scenes(ctx)
	if i := slices.IndexFunc(all, func(sc model.Scene) bool { return sc.ID == id }); i >= 0 {
		return all[i], true
	}
	return model.Scene{}, false
}

// runScene: the dashboard may run any merged scene; paired devices only this agent's own scenes.
func (s *Server) runScene(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sc, ok := s.FindScene(r.Context(), id)
	if p := peerOf(r); ok && !p.Local {
		own := s.cfg.Get().Scenes
		i := slices.IndexFunc(own, func(o model.Scene) bool { return o.ID == id })
		ok = i >= 0
		if ok {
			sc = own[i]
		}
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "unknown scene")
		return
	}
	if p := peerOf(r); !p.Local {
		// "scenes" starts a scene; it doesn't give a device more than it may do step by step. Every step also
		// needs the permission the same action on that device needs on POST /api/devices/{id}/action (PROTOCOL
		// 19.5): relay for another PC, wake for a magic packet; asked with the scene's name.
		// Each permission is asked once per run: five lock steps are one question, not five.
		asked := map[string]bool{}
		for _, st := range sc.Steps {
			perm := s.routePerm(st.DeviceID, st.Action)
			if p.Kind == voicePeer().Kind { // voice commands (PROTOCOL 49) run this PC's shortcuts as before
				perm = actionPerm(st.Action)
			}
			if asked[perm] {
				continue
			}
			asked[perm] = true
			if !s.allowed(p, perm, sc.Name) {
				s.deny(w, p, perm)
				return
			}
		}
	}
	run, then := s.RunScene(r.Context(), sc)
	writeJSON(w, http.StatusOK, run)
	flush(w)
	then()
}

// RunScene runs the steps in order through the device-action routing, continuing after failures. then starts
// this machine's own power actions and must run after the answer is out (so a shut-down step for this PC
// doesn't cut off the steps for the others, or the response).
func (s *Server) RunScene(ctx context.Context, sc model.Scene) (model.SceneRun, func()) {
	run := model.SceneRun{OK: true, Name: sc.Name, Results: []model.StepResult{}}
	var thens []func()
	for _, st := range sc.Steps {
		res := model.StepResult{DeviceID: st.DeviceID, Action: st.Action}
		req := model.ActionRequest{Action: st.Action, DelaySec: st.DelaySec, Value: st.Value}
		if d, found := s.reg.Device(st.DeviceID); found && d.Agent && d.Source != "self" && !d.Online && st.Action != model.ActWake {
			res.Message = d.Name + " is offline"
		} else {
			rec := &recorder{}
			if then := s.routeAction(rec, ctx, st.DeviceID, req); then != nil {
				thens = append(thens, then)
			}
			res.OK, res.Message = rec.result()
		}
		run.OK = run.OK && res.OK
		run.Results = append(run.Results, res)
	}
	done := 0
	for _, r := range run.Results {
		if r.OK {
			done++
		}
	}
	switch {
	case len(sc.Steps) == 0:
		run.Message = sc.Name + " has no steps"
	case done == len(sc.Steps):
		run.Message = fmt.Sprintf("%s · done", sc.Name)
	default:
		run.Message = fmt.Sprintf("%s · %d of %d done", sc.Name, done, len(sc.Steps))
	}
	logf("scene %q: %s", sc.Name, run.Message)
	return run, func() {
		for _, f := range thens {
			f()
		}
	}
}

// recorder captures one routed action answer.
type recorder struct {
	code int
	h    http.Header
	buf  bytes.Buffer
}

func (r *recorder) Header() http.Header {
	if r.h == nil {
		r.h = http.Header{}
	}
	return r.h
}

func (r *recorder) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.buf.Write(b)
}

func (r *recorder) result() (ok bool, message string) {
	var body struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	json.Unmarshal(r.buf.Bytes(), &body)
	if r.code >= 200 && r.code < 300 {
		return true, body.Message
	}
	if body.Error == "" {
		body.Error = fmt.Sprintf("failed (HTTP %d)", r.code)
	}
	return false, body.Error
}
