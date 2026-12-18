// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"orbit/internal/model"
)

// Action lifecycle (docs/V3-API.md 2): POST /api/action and POST /api/devices/{id}/action take an optional
// client-made "actionId" and publish "action" events: pending once the action is accepted (permission granted),
// then done or failed with what the route answered — for relayed actions that is the target agent's answer. The
// HTTP responses don't change. A delayed action's done carries undoUntil (until then "cancel" stops it).

// validActionID writes 400 for a malformed actionId.
func validActionID(w http.ResponseWriter, req model.ActionRequest) bool {
	if model.ValidActionID(req.ActionID) {
		return true
	}
	writeErr(w, http.StatusBadRequest, "actionId must be at most 64 letters, digits, _ or -")
	return false
}

// trackAction publishes "pending" for req on device and returns the writer the route must answer through, and
// the func that publishes the outcome once it has (and schedules a device list check: volume, timers and
// media change with actions).
func (s *Server) trackAction(w http.ResponseWriter, device string, req model.ActionRequest) (http.ResponseWriter, func()) {
	s.publishAction(model.ActionEvent{ActionID: req.ActionID, Device: device, Action: req.Action, State: model.ActionPending})
	rec := &actionRecorder{ResponseWriter: w}
	return rec, func() {
		s.publishAction(s.actionOutcome(rec, device, req))
		s.devicesChanged()
	}
}

// actionOutcome turns the recorded answer into done (2xx, its message) or failed (its error).
func (s *Server) actionOutcome(rec *actionRecorder, device string, req model.ActionRequest) model.ActionEvent {
	ev := model.ActionEvent{ActionID: req.ActionID, Device: device, Action: req.Action, State: model.ActionDone}
	var body struct{ Message, Error string }
	_ = json.Unmarshal(rec.buf.Bytes(), &body)
	code := rec.code
	if code == 0 {
		code = http.StatusOK
	}
	if code < 200 || code > 299 {
		ev.State, ev.Error = model.ActionFailed, nonEmpty(body.Error, http.StatusText(code))
		logf("action %s for %s failed (%d): %s", req.Action, device, code, ev.Error) // the page may show nothing
		return ev
	}
	ev.Message = body.Message
	if model.Delayable[req.Action] && req.DelaySec > 0 && req.Action != model.ActWake {
		t := s.now().Add(time.Duration(req.DelaySec) * time.Second)
		ev.UndoUntil = &t
	}
	return ev
}

// actionFailedLater reports an action that was answered "done" but failed when it ran (deferred actions run
// 300 ms after the answer).
func (s *Server) actionFailedLater(req model.ActionRequest, err error) {
	s.publishAction(model.ActionEvent{ActionID: req.ActionID, Device: s.cfg.ID(), Action: req.Action,
		State: model.ActionFailed, Error: err.Error()})
}

func (s *Server) publishAction(ev model.ActionEvent) { s.events.Publish("action", ev) }

// actionRecorder passes an action route's answer through and keeps its status and the start of its body.
type actionRecorder struct {
	http.ResponseWriter
	code int
	buf  bytes.Buffer
}

func (w *actionRecorder) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *actionRecorder) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	if room := maxBody - w.buf.Len(); room > 0 {
		w.buf.Write(b[:min(len(b), room)])
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach Flush (respond flushes before acting).
func (w *actionRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }
