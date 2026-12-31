// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/orbitsaver"
	"orbit/internal/platform"
)

var logf = log.Printf

// goos is a variable so tests can pretend to be Windows.
var goos = runtime.GOOS

// Builtins in display order (PROTOCOL 4.1); "wake" is client-side and not listed (sent to this PC
// itself, it turns the screen on).
var Builtins = []string{model.ActShutdown, model.ActRestart, model.ActSleep, model.ActHibernate, model.ActLock,
	model.ActLogoff, model.ActScreenOff, model.ActCancel, model.ActMute, model.ActVolumeDown, model.ActVolumeUp,
	model.ActPlayPause, model.ActNext, model.ActPrevious, model.ActPauseMedia, model.ActRing, model.ActRingStop,
	model.ActKeepAwake, model.ActAllowSleep, model.ActVolumeSet, model.ActMuteOn, model.ActMuteOff,
	model.ActOrbitSaverOn, model.ActOrbitSaverOff, model.ActSaverOn, model.ActSaverOff, model.ActGamingOn, model.ActGamingOff, model.ActCodingOn, model.ActCodingOff}

// deferred actions take the session, power or display away: answer first, act 300 ms later.
var deferred = map[string]bool{model.ActShutdown: true, model.ActRestart: true, model.ActSleep: true,
	model.ActHibernate: true, model.ActLogoff: true, model.ActLock: true, model.ActScreenOff: true}

const actDelay = 300 * time.Millisecond

// macBuiltins are the built-ins platform.Do and the server run on a Mac (actions_darwin.go): no hibernate (macOS
// decides when to hibernate itself: pmset hibernatemode belongs to the system, and there is no "hibernate now").
// Orbit power saver (both ids) is Orbit's own: every Mac has it.
var macBuiltins = map[string]bool{model.ActShutdown: true, model.ActRestart: true, model.ActSleep: true,
	model.ActLock: true, model.ActLogoff: true, model.ActScreenOff: true, model.ActCancel: true, model.ActMute: true,
	model.ActVolumeDown: true, model.ActVolumeUp: true, model.ActPlayPause: true, model.ActNext: true,
	model.ActPrevious: true, model.ActPauseMedia: true, model.ActRing: true, model.ActRingStop: true,
	model.ActKeepAwake: true, model.ActAllowSleep: true, model.ActVolumeSet: true, model.ActMuteOn: true,
	model.ActMuteOff: true, model.ActGamingOn: true, model.ActGamingOff: true, model.ActCodingOn: true, model.ActCodingOff: true,
	model.ActSaverOn: true, model.ActSaverOff: true, model.ActOrbitSaverOn: true, model.ActOrbitSaverOff: true}

// macSkip are the Mac built-ins a Mac may lack (none now: power saver was Low Power Mode, which only Coding mode
// switches since Orbit power saver took its place).
var macSkip = map[string]func() bool{}

// linuxSkip are the built-ins a Linux machine may lack: hibernate (logind says whether it can). Everything else runs
// through logind, the desktop and the sound server (actions_linux.go).
var linuxSkip = map[string]func() bool{
	model.ActHibernate: platform.HibernateAvailable,
}

// SupportedActions lists what this machine can run: every built-in on Windows (hibernate only when available),
// macBuiltins on a Mac (macSkip), the built-ins a Linux machine supports (linuxSkip), none elsewhere unless demo/dry-run,
// "screen" on Windows, Macs and Linux when screen control is on (config "screen" and labs.screen, docs/V3-API.md 5),
// plus custom:<id> per configured command.
func SupportedActions(cfg config.Config, demo, dryRun bool) []string {
	out := []string{}
	switch {
	case goos == "windows" || demo || dryRun:
		for _, a := range Builtins {
			if a == model.ActHibernate && goos == "windows" && !demo && !platform.HibernateAvailable() {
				continue
			}
			out = append(out, a)
		}
	case goos == "darwin":
		for _, a := range Builtins {
			if ok := macSkip[a]; macBuiltins[a] && (ok == nil || ok()) {
				out = append(out, a)
			}
		}
	case goos == "linux":
		for _, a := range Builtins {
			if a == model.ActCodingOn || a == model.ActCodingOff { // Coding mode: Windows and Macs
				continue
			}
			if ok := linuxSkip[a]; ok == nil || ok() {
				out = append(out, a)
			}
		}
	}
	if cfg.Screen && cfg.Labs.Screen && (goos == "windows" || goos == "darwin" || goos == "linux" || demo) {
		out = append(out, model.ActScreen) // client-side: opens the viewer (PROTOCOL 15)
	}
	if !cfg.CodingOn { // the feature "coding" is off until turned on (PROTOCOL 53)
		out = slices.DeleteFunc(out, func(a string) bool { return a == model.ActCodingOn || a == model.ActCodingOff })
	}
	for _, c := range cfg.Commands {
		out = append(out, model.CustomPrefix+c.ID)
	}
	return out
}

type apiError struct {
	code int
	msg  string
}

func execError(err error) *apiError {
	if errors.Is(err, platform.ErrUnsupported) {
		return &apiError{http.StatusNotImplemented, "not supported on this machine"}
	}
	return &apiError{http.StatusInternalServerError, err.Error()}
}

// check validates an action against what this machine supports. Custom commands come from config only.
func (s *Server) check(req model.ActionRequest) (*config.Command, *apiError) {
	if req.DelaySec < 0 || req.DelaySec > 3600 {
		return nil, &apiError{http.StatusBadRequest, "delaySec must be between 0 and 3600"}
	}
	cfg := s.cfg.Get()
	if id, ok := strings.CutPrefix(req.Action, model.CustomPrefix); ok {
		if cmd, found := cfg.Command(id); found && id != "" {
			return &cmd, nil
		}
		return nil, &apiError{http.StatusBadRequest, "unknown action"}
	}
	if req.Action == model.ActWake { // this PC runs, so waking it means its screen (runLocal)
		return nil, nil
	}
	if !slices.Contains(Builtins, req.Action) {
		return nil, &apiError{http.StatusBadRequest, "unknown action"}
	}
	if req.Action == model.ActVolumeSet && (req.Value == nil || *req.Value < 0 || *req.Value > 100) {
		return nil, &apiError{http.StatusBadRequest, "value must be between 0 and 100"}
	}
	if req.Action == model.ActCodingOn || req.Action == model.ActCodingOff { // minutes, or until "HH:MM", or neither
		// until "auto": end the hand choice, the schedule decides again (PROTOCOL 53)
		if req.Until == codingUntilAuto && req.Value != nil {
			return nil, &apiError{http.StatusBadRequest, errCodingTime.Error()}
		}
		if v := req.Value; v != nil && (*v < 1 || *v > codingMaxMinutes || req.Until != "") {
			return nil, &apiError{http.StatusBadRequest, errCodingTime.Error()}
		}
		if _, ok := nextClock(time.Now(), req.Until); req.Until != "" && req.Until != codingUntilAuto && !ok {
			return nil, &apiError{http.StatusBadRequest, errCodingTime.Error()}
		}
	}
	if !slices.Contains(SupportedActions(cfg, s.opt.Demo, s.opt.DryRun), req.Action) {
		return nil, &apiError{http.StatusNotImplemented, "not supported on this machine"}
	}
	return nil, nil
}

// runLocal validates and runs (or schedules) an action on this machine. A non-nil then must be called
// after the response has been written: that is the "respond first, act after" rule.
func (s *Server) runLocal(req model.ActionRequest) (res model.ActionResult, then func(), aerr *apiError) {
	cmd, aerr := s.check(req)
	if aerr != nil {
		return res, nil, aerr
	}
	label := ""
	if cmd != nil {
		label = cmd.Label
		if label == "" {
			label = cmd.ID
		}
	}
	delay := 0
	if model.Delayable[req.Action] {
		delay = req.DelaySec
	}
	res = model.ActionResult{OK: true, Action: req.Action, Message: actionMessage(req, s.cfg.Name(), label, delay)}
	switch {
	case isSaverAction(req.Action): // Orbit power saver (PROTOCOL 18), Orbit's own: demo and dry-run too
		msg, err := s.setOrbitSaver(saverActionOn(req.Action), orbitsaver.WhyHand)
		if err != nil {
			return res, nil, &apiError{http.StatusInternalServerError, err.Error()}
		}
		res.Message = msg
		return res, nil, nil
	case req.Action == model.ActGamingOn || req.Action == model.ActGamingOff: // only Orbit's own setting: demo and dry-run too
		if err := s.setGaming(req.Action == model.ActGamingOn); err != nil {
			return res, nil, &apiError{http.StatusInternalServerError, err.Error()}
		}
		return res, nil, nil
	case s.opt.Demo:
		s.demoApply(req, delay)
		return res, nil, nil
	case req.Action == model.ActCodingOn || req.Action == model.ActCodingOff: // PROTOCOL 53
		if req.Until == codingUntilAuto {
			if err := s.codingBackToAuto(); err != nil {
				return res, nil, &apiError{http.StatusInternalServerError, err.Error()}
			}
			return res, nil, nil
		}
		minutes := 0
		if req.Value != nil {
			minutes = *req.Value
		}
		if err := s.setCodingManual(req.Action == model.ActCodingOn, minutes, req.Until); err != nil {
			return res, nil, &apiError{http.StatusBadRequest, err.Error()}
		}
		return res, nil, nil
	case s.opt.DryRun:
		logf("dry-run: %s (delay %ds)", req.Action, delay)
		res.Message = "dry-run: " + req.Action
		return res, nil, nil
	case req.Action == model.ActWake:
		if err := wakeDisplay(); err != nil {
			return res, nil, execError(err)
		}
		logf("wake: this PC's screen turned on")
		res.Message = "The screen is on on " + s.cfg.Name()
		return res, nil, nil
	case cmd != nil:
		if err := s.opt.Exec.Run(cmd.Run, cmd.Args); err != nil {
			return res, nil, &apiError{http.StatusInternalServerError, "couldn't start " + label + ": " + err.Error()}
		}
		logf("action %s", req.Action)
		return res, nil, nil
	case req.Action == model.ActCancel:
		stopped := s.cancelPending()
		prev, timerStopped := s.clearTimer()
		if err := s.opt.Exec.Do(model.ActCancel, 0); err != nil && !stopped && !timerStopped {
			return res, nil, execError(err)
		}
		if prev != "" {
			res.Message = fmt.Sprintf("Cancelled %s on %s", nouns[prev], s.cfg.Name())
		}
		logf("action cancel")
		return res, nil, nil
	case req.Action == model.ActKeepAwake || req.Action == model.ActAllowSleep:
		if err := s.setKeepAwake(req.Action == model.ActKeepAwake); err != nil {
			return res, nil, execError(err)
		}
		return res, nil, nil
	case req.Action == model.ActVolumeSet || req.Action == model.ActMuteOn || req.Action == model.ActMuteOff:
		if err := s.applyVolume(req); err != nil {
			return res, nil, execError(err)
		}
		return res, nil, nil
	case delay > 0:
		logf("action %s in %ds", req.Action, delay)
		return res, s.delayed(req.Action, delay), nil
	case deferred[req.Action]:
		logf("action %s", req.Action)
		return res, func() {
			s.schedule(actDelay, func() {
				if err := s.opt.Exec.Do(req.Action, 0); err != nil {
					logf("action %s: %v", req.Action, err)
					s.actionFailedLater(req, err)
				}
			})
		}, nil
	default:
		if mediaKeyAction(req.Action) {
			s.markOrbitMedia() // sync.go: not a user play-start on this PC
		}
		if err := s.opt.Exec.Do(req.Action, 0); err != nil {
			return res, nil, execError(err)
		}
		return res, nil, nil
	}
}

func (s *Server) schedule(d time.Duration, f func()) {
	s.mu.Lock()
	s.seq++
	id := s.seq
	s.mu.Unlock()
	stop := s.opt.After(d, func() {
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
		f()
	})
	s.mu.Lock()
	s.pending[id] = stop
	s.mu.Unlock()
}

func (s *Server) cancelPending() (stopped bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, stop := range s.pending {
		stopped = stop() || stopped
		delete(s.pending, id)
	}
	return stopped
}

// respond writes the action result or error. The caller runs then afterwards (respond first, act after).
func (s *Server) respond(w http.ResponseWriter, res model.ActionResult, aerr *apiError) {
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	writeJSON(w, http.StatusOK, res)
	flush(w)
}

// actionPerm is the permission an action on this PC needs (PROTOCOL 19.5). Saved commands (custom:<id>) start
// programs, so they need "Run saved commands" (commands), with or without their output.
func actionPerm(action string) string {
	if strings.HasPrefix(action, model.CustomPrefix) {
		return auth.PermCommands
	}
	switch action {
	case model.ActMute, model.ActVolumeDown, model.ActVolumeUp, model.ActPlayPause, model.ActNext, model.ActPrevious,
		model.ActPauseMedia, model.ActVolumeSet, model.ActMuteOn, model.ActMuteOff:
		return auth.PermMedia
	case model.ActRing, model.ActRingStop:
		return auth.PermRing
	case model.ActWake:
		return auth.PermWake
	case model.ActScreen:
		return auth.PermScreenView
	}
	return auth.PermPower
}

func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	var req model.ActionRequest
	if !decode(w, r, &req) {
		return
	}
	if !validActionID(w, req) || !s.actionFeatureOK(w, req.Action) || !s.permit(w, r, actionPerm(req.Action), req.Action) {
		return
	}
	w, done := s.trackAction(w, s.cfg.ID(), req)
	res, then, aerr := s.runLocal(req)
	s.respond(w, res, aerr)
	done()
	if then != nil {
		then()
	}
}

func (s *Server) deviceAction(w http.ResponseWriter, r *http.Request) {
	var req model.ActionRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Action == model.ActWake { // a wake that goes nowhere must say where it stopped
		logf("wake: asked for %s", r.PathValue("id"))
	}
	if !validActionID(w, req) || !s.actionFeatureOK(w, req.Action) || !s.permit(w, r, s.routePerm(r.PathValue("id"), req.Action), req.Action) {
		if req.Action == model.ActWake {
			logf("wake: refused for %s before anything was sent", r.PathValue("id"))
		}
		return
	}
	w, done := s.trackAction(w, r.PathValue("id"), req)
	then := s.routeAction(w, r.Context(), r.PathValue("id"), req)
	done()
	if then != nil {
		then()
	}
}

// routePerm is what routing an action to device id needs: the action's own permission on this PC, wake for a
// magic packet, ring for phones and accessories, relay for anything this agent forwards to another agent.
func (s *Server) routePerm(id, action string) string {
	dev, found := s.reg.Device(id)
	switch {
	case !found || dev.Source == "self":
		return actionPerm(action)
	case action == model.ActWake && dev.Wake != nil:
		return auth.PermWake
	case (action == model.ActRing || action == model.ActRingStop) && (dev.Source == "report" || dev.Source == "accessory"):
		return auth.PermRing
	case dev.Agent:
		return auth.PermRelay
	}
	return actionPerm(action)
}

// routeAction routes per PROTOCOL 4.1: wake locally, self locally, agents by forwarding. A non-nil then must
// be called once the answer is out (self power actions).
func (s *Server) routeAction(w http.ResponseWriter, ctx context.Context, id string, req model.ActionRequest) (then func()) {
	dev, found := s.reg.Device(id)
	switch {
	case !found:
		writeErr(w, http.StatusNotFound, "unknown device")
	case req.Action == model.ActWake && dev.Wake != nil && dev.Source != "self":
		s.wake(w, dev.Wake.MAC, dev.Wake.Broadcast, dev.Name, dev.ID)
	case dev.Off: // Orbit was turned off there (PROTOCOL 11.1): nothing is kept to run later
		writeErr(w, http.StatusConflict, "Orbithread is off on "+dev.Name+".")
	case dev.Source == "self":
		res, then, aerr := s.runLocal(req)
		s.respond(w, res, aerr)
		if aerr == nil {
			return then
		}
	case (req.Action == model.ActRing || req.Action == model.ActRingStop) && (dev.Source == "report" || dev.Source == "accessory"):
		// Phones and accessories ring through a message (inbox / parent agent), PROTOCOL 10.
		if why := s.iPhoneRingError(dev, req.Action == model.ActRingStop); why != "" {
			if req.Action == model.ActRingStop {
				// Cancel any queued foreground ring even when the alert itself is already on the phone.
				s.send(s.newMsg(req.Action, dev.ID, model.RingBody{}))
			}
			writeErr(w, http.StatusConflict, why)
			return nil
		}
		if !slices.Contains(dev.Actions, req.Action) && (req.Action == model.ActRing || dev.ParentID != s.cfg.ID()) {
			writeErr(w, http.StatusBadRequest, "device cannot run this action")
			return nil
		}
		if dev.Source == "accessory" && dev.ParentID == s.cfg.ID() { // ours: ring it here and say if it worked
			if err := s.ringAccessory(dev.ID, req.Action == model.ActRing); err != nil {
				writeErr(w, http.StatusConflict, err.Error())
				return nil
			}
		} else if !s.opt.Demo {
			s.sendPhoneRing(dev, req)
		}
		message := Message(req.Action, dev.Name, "", 0)
		var canStop *bool
		if dev.IOS != nil && !s.opt.Demo {
			message = "Asked iPhone to ring."
			if req.Action == model.ActRing {
				canStop = &dev.IOS.Foreground
			}
			if req.Action == model.ActRingStop {
				message = "Asked iPhone to stop ringing."
			} else if !dev.IOS.Foreground {
				message = "Requested a ring alert. Open Orbithread on iPhone to stop it."
			}
		}
		writeJSON(w, http.StatusOK, model.ActionResult{OK: true, Action: req.Action, Message: message, CanStop: canStop})
	case dev.Agent && s.opt.Demo:
		if !slices.Contains(dev.Actions, req.Action) {
			writeErr(w, http.StatusBadRequest, "device cannot run this action")
			return nil
		}
		label := ""
		for _, c := range dev.CustomActions {
			if model.CustomPrefix+c.ID == req.Action {
				label = c.Label
			}
		}
		delay := 0
		if model.Delayable[req.Action] {
			delay = req.DelaySec
		}
		writeJSON(w, http.StatusOK, model.ActionResult{OK: true, Action: req.Action, Message: actionMessage(req, dev.Name, label, delay)})
	case dev.Agent:
		s.forward(w, ctx, dev, req)
	default:
		writeErr(w, http.StatusBadRequest, "device cannot run this action")
	}
	return nil
}

// forward relays an action to a paired agent (the client adds our token for it; 5 s, longer while
// a Windows PC says it is asking its person) and passes its answer through.
func (s *Server) forward(w http.ResponseWriter, ctx context.Context, dev model.Device, req model.ActionRequest) {
	port := dev.Port
	if port == 0 {
		port = model.DefaultPort
	}
	if dev.Host == "" {
		writeErr(w, http.StatusBadGateway, dev.Name+" has no address")
		return
	}
	ctx, cancel := s.askWait(ctx, w, dev.ID, 5*time.Second)
	defer cancel()
	body, _ := json.Marshal(req)
	url := "http://" + net.JoinHostPort(dev.Host, strconv.Itoa(port)) + "/api/action"
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := s.opt.Client.Do(hreq)
	if errors.Is(err, errNotPaired) {
		writeErr(w, http.StatusBadGateway, "Pair this PC with "+dev.Name+" first")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Couldn't reach "+dev.Name)
		return
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		writeErr(w, http.StatusBadGateway, dev.Name+" no longer accepts this PC — pair them again")
	case err != nil || !json.Valid(data):
		writeErr(w, http.StatusBadGateway, "Unexpected reply from "+dev.Name)
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		w.Write(data)
	}
}

var phrases = map[string][2]string{ // [now, later]; %[1]s = device name, %[2]s = delay
	model.ActShutdown:      {"%[1]s is shutting down", "%[1]s will shut down in %[2]s"},
	model.ActRestart:       {"%[1]s is restarting", "%[1]s will restart in %[2]s"},
	model.ActSleep:         {"%[1]s is going to sleep", "%[1]s will sleep in %[2]s"},
	model.ActHibernate:     {"%[1]s is hibernating", "%[1]s will hibernate in %[2]s"},
	model.ActLock:          {"%[1]s is locked", "%[1]s will lock in %[2]s"},
	model.ActLogoff:        {"Signing out of %[1]s", "Signing out of %[1]s in %[2]s"},
	model.ActScreenOff:     {"Screen off on %[1]s"},
	model.ActCancel:        {"Cancelled shutdown on %[1]s"},
	model.ActMute:          {"Toggled mute on %[1]s"},
	model.ActVolumeDown:    {"Volume down on %[1]s"},
	model.ActVolumeUp:      {"Volume up on %[1]s"},
	model.ActPlayPause:     {"Play/pause on %[1]s"},
	model.ActNext:          {"Next track on %[1]s"},
	model.ActPrevious:      {"Previous track on %[1]s"},
	model.ActPauseMedia:    {"Paused media on %[1]s"},
	model.ActRing:          {"Ringing %[1]s"},
	model.ActRingStop:      {"Stopped ringing %[1]s"},
	model.ActWake:          {"Wake signal sent to %[1]s"},
	model.ActKeepAwake:     {"%[1]s will stay awake"},
	model.ActAllowSleep:    {"%[1]s may sleep again"},
	model.ActMuteOn:        {"Muted %[1]s"},
	model.ActMuteOff:       {"Unmuted %[1]s"},
	model.ActSaverOn:       {"Orbithread power saver on for %[1]s"},
	model.ActSaverOff:      {"Orbithread power saver off for %[1]s"},
	model.ActOrbitSaverOn:  {"Orbithread power saver on for %[1]s"},
	model.ActOrbitSaverOff: {"Orbithread power saver off for %[1]s"},
	model.ActGamingOn:      {"%[1]s is in gaming mode for 3 hours"},
	model.ActGamingOff:     {"Gaming mode off for %[1]s"},
	model.ActCodingOn:      {"Coding mode on for %[1]s"},
	model.ActCodingOff:     {"Coding mode off for %[1]s"},
}

// nouns name a pending action in "Cancelled … on Desk PC".
var nouns = map[string]string{model.ActShutdown: "shutdown", model.ActRestart: "restart", model.ActSleep: "sleep",
	model.ActHibernate: "hibernate", model.ActLock: "lock", model.ActLogoff: "sign-out"}

// actionMessage is Message plus the request's value (volume_set).
func actionMessage(req model.ActionRequest, name, label string, delaySec int) string {
	if req.Action == model.ActVolumeSet && req.Value != nil {
		return fmt.Sprintf("Volume on %s set to %d%%", name, *req.Value)
	}
	return Message(req.Action, name, label, delaySec)
}

// Message is the human result text, e.g. "Laptop is going to sleep", "Desk PC will shut down in 5 min".
func Message(action, name, label string, delaySec int) string {
	if strings.HasPrefix(action, model.CustomPrefix) {
		return fmt.Sprintf("Started %s on %s", label, name)
	}
	p, ok := phrases[action]
	if !ok {
		return action
	}
	if delaySec > 0 && p[1] != "" {
		return fmt.Sprintf(p[1], name, humanDelay(delaySec))
	}
	return fmt.Sprintf(p[0], name)
}

func humanDelay(s int) string {
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d min", (s+30)/60)
	}
	return fmt.Sprintf("%d h", s/3600)
}
