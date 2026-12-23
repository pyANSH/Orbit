// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"runtime"
	"slices"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
)

// What two paired Windows PCs may do on each other (PROTOCOL 65). Each PC keeps its own table and is the only one that
// changes it: the other reads its row, and may ask. The question shows on the PC that is asked, its person answers, and
// the answer is stored there. A Mac, Linux or a phone on either side has none of this.
//
//	GET  /api/peer/perms              (a paired Windows PC) → {name, perms}: what the caller may do here
//	POST /api/peer/perms/ask {perm}   (a paired Windows PC) → {decision}: asks this PC's person
//	GET  /api/devices/{id}/perms      (local) → peerPermsView: what this PC may do on that one
//	POST /api/devices/{id}/perms/ask  (local) {perm} → {decision}: has that PC ask its person

const (
	peerPermsPath  = "/api/peer/perms"
	peerAsksMost   = 8 // questions a PC may ask for in peerAsksWindow
	peerAsksWindow = 10 * time.Minute
	peerPermsWait  = 6 * time.Second
	// peerAskDetail is under the question (consent_windows.go words the question itself: the PC and the permission)
	peerAskDetail = "It asks for this permission. Allow: this PC asks you each time. Allow with “Always allow this device” ticked: you aren't asked again."
)

// peerGOOS is this computer's system (tests replace it).
var peerGOOS = runtime.GOOS

// peerOSNow is the system device id says it runs ("" = not heard; tests replace it).
var peerOSNow = func(s *Server, id string) string {
	if s.reg == nil {
		return ""
	}
	d, _ := s.reg.Device(id)
	return d.OS
}

// permTo says what each permission lets another PC do, after "… doesn't allow … to".
var permTo = map[string]string{
	auth.PermPower:         "lock, sleep or shut it down",
	auth.PermMedia:         "control its music and volume",
	auth.PermRing:          "make it ring",
	auth.PermWake:          "wake other devices through it",
	auth.PermNotify:        "show notifications on it",
	auth.PermClipboard:     "use its clipboard",
	auth.PermFiles:         "use its files",
	auth.PermTelephony:     "share calls and texts with it",
	auth.PermLocation:      "see where it is",
	auth.PermScenes:        "run shortcuts on it",
	auth.PermRelay:         "reach other devices through it",
	auth.PermScreenView:    "see its screen",
	auth.PermScreenControl: "control its screen",
	auth.PermCommands:      "run commands on it",
	auth.PermMic:           "be its camera or microphone",
	auth.PermListen:        "play its sound",
	auth.PermApprove:       "answer what AI agents on it ask",
	auth.PermHome:          "use its smart devices and cameras",
	auth.PermRunSaved:      "run its saved commands",
	auth.PermWork:          "use it for heavy work",
	auth.PermJobs:          "start commands on it for AI agents",
	auth.PermPrompt:        "write to AI agents on it",
}

type peerAsking struct {
	limit auth.Limiter
	mu    sync.Mutex
	open  map[string]bool // devices with a question on the screen now
}

var peerAskings sync.Map // *Server → *peerAsking

func (s *Server) peerAsks() *peerAsking {
	v, _ := peerAskings.LoadOrStore(s, &peerAsking{limit: auth.Limiter{Window: peerAsksWindow}, open: map[string]bool{}})
	return v.(*peerAsking)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET "+peerPermsPath, s.dev("", s.peerPerms))
		s.mux.Handle("POST "+peerPermsPath+"/ask", s.dev("", s.peerPermsAsk))
		s.mux.Handle("GET /api/devices/{id}/perms", s.localOnly(s.devicePerms))
		s.mux.Handle("POST /api/devices/{id}/perms/ask", s.localOnly(s.devicePermsAsk))
	})
}

// winPeer: this computer and paired PC id both run Windows.
func (s *Server) winPeer(id string) bool {
	if peerGOOS != "windows" || s.opt.Demo {
		return false
	}
	d, ok := s.cfg.Get().Device(id)
	if !ok || !d.Agent() {
		return false
	}
	return cmp.Or(peerOSNow(s, id), d.OS) == "windows" // a PC paired from this side is stored without its system
}

// ---- refusals ----------------------------------------------------------------------------------------------------------

// refusal is the 403 of a permission between two Windows PCs: the PC and the permission it is about, so the other
// one's window can offer to ask for it.
type refusal struct {
	Error string    `json:"error"`
	Perm  string    `json:"perm,omitempty"`
	PC    *refuseBy `json:"pc,omitempty"`
}

type refuseBy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// denyText is why p may not use perm here. The other PC shows it, so it names both.
func (s *Server) denyText(p *auth.Peer, perm string) string {
	if p.Local || !s.winPeer(p.DeviceID) || permTo[perm] == "" {
		return permMessage(p, perm)
	}
	if p.Can(perm) == auth.Ask { // it was asked here, and not allowed in time
		return "Nobody at " + s.cfg.Name() + " allowed " + p.Name + " to " + permTo[perm]
	}
	return s.cfg.Name() + " doesn't allow " + p.Name + " to " + permTo[perm]
}

// deny writes the 403 for perm.
func (s *Server) deny(w http.ResponseWriter, p *auth.Peer, perm string) {
	s.denyWith(w, p, perm, s.denyText(p, perm))
}

// denyQuiet is deny for what never asks: "ask" isn't enough for it.
func (s *Server) denyQuiet(w http.ResponseWriter, p *auth.Peer, perm string) {
	text := s.denyText(p, perm)
	if s.winPeer(p.DeviceID) && p.Can(perm) == auth.Ask && permTo[perm] != "" {
		text = s.cfg.Name() + " only asks when " + p.Name + " wants to " + permTo[perm] + ", and this needs Allow"
	}
	s.denyWith(w, p, perm, text)
}

func (s *Server) denyWith(w http.ResponseWriter, p *auth.Peer, perm, text string) {
	if p.Local || !s.winPeer(p.DeviceID) {
		writeErr(w, http.StatusForbidden, text)
		return
	}
	writeJSON(w, http.StatusForbidden, refusal{Error: text, Perm: perm, PC: &refuseBy{s.cfg.ID(), s.cfg.Name()}})
}

// refusalOf reads another PC's 403 (false: it isn't about a permission, or that PC doesn't say).
func refusalOf(code int, body []byte) (refusal, bool) {
	var r refusal
	if code != http.StatusForbidden || json.Unmarshal(body, &r) != nil || r.Error == "" || r.PC == nil || !auth.KnownPerm(r.Perm) {
		return refusal{}, false
	}
	r.Error, r.PC.Name = cleanLabel(r.Error, 200), cleanLabel(r.PC.Name, 64)
	return r, true
}

// ---- waiting for the question ------------------------------------------------------------------------------------------

// tellAsking tells another Windows PC that this one's person is being asked (102), so it waits for the answer.
func (s *Server) tellAsking(w http.ResponseWriter, r *http.Request, p *auth.Peer, perm string) {
	if p.Local || p.Can(perm) != auth.Ask || r.Context().Value(http.ServerContextKey) == nil || !s.winPeer(p.DeviceID) {
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(consentWait + 5*time.Second))
	w.WriteHeader(http.StatusProcessing)
}

// askWait is the context of a request to PC id that ends after d, or, once that PC says its person is being asked,
// after consentWait. w is the answer that waits for it (nil: none).
func (s *Server) askWait(ctx context.Context, w http.ResponseWriter, id string, d time.Duration) (context.Context, context.CancelFunc) {
	if !s.winPeer(id) {
		return context.WithTimeout(ctx, d)
	}
	ctx, cancel := context.WithCancel(ctx)
	t := time.AfterFunc(d, cancel)
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{Got1xxResponse: func(code int, _ textproto.MIMEHeader) error {
		if code == http.StatusProcessing && t.Stop() {
			t.Reset(consentWait)
			if w != nil {
				http.NewResponseController(w).SetWriteDeadline(time.Now().Add(consentWait + 5*time.Second))
			}
		}
		return nil
	}})
	return ctx, func() { t.Stop(); cancel() }
}

// ---- the PC that is asked ----------------------------------------------------------------------------------------------

// winCaller is the calling Windows PC's record; it writes the refusal.
func (s *Server) winCaller(w http.ResponseWriter, r *http.Request) (config.Device, bool) {
	p := peerOf(r)
	d, ok := s.cfg.Get().Device(p.DeviceID)
	if p.Local || !ok || !s.winPeer(d.ID) {
		writeErr(w, http.StatusNotFound, "not found")
		return d, false
	}
	return d, true
}

func (s *Server) peerPerms(w http.ResponseWriter, r *http.Request) {
	d, ok := s.winCaller(w, r)
	if !ok {
		return
	}
	p, perms := peerFor(d), map[string]auth.Decision{}
	for _, perm := range auth.AllPerms {
		perms[perm] = p.Can(perm)
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": s.cfg.Name(), "perms": perms})
}

// peerPermsAsk asks this PC's person whether the calling PC may use a permission. Allow with "Always allow" stores
// allow; Allow alone stores ask, so the person is asked each time; anything else stores nothing.
func (s *Server) peerPermsAsk(w http.ResponseWriter, r *http.Request) {
	d, ok := s.winCaller(w, r)
	if !ok {
		return
	}
	var in struct {
		Perm string `json:"perm"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !auth.KnownPerm(in.Perm) {
		writeErr(w, http.StatusBadRequest, "unknown permission")
		return
	}
	if in.Perm == auth.PermRunSaved {
		writeErr(w, http.StatusBadRequest, "only phones can run saved commands")
		return
	}
	if peerFor(d).Can(in.Perm) == auth.Allow {
		writeJSON(w, http.StatusOK, map[string]any{"decision": auth.Allow})
		return
	}
	a := s.peerAsks()
	a.mu.Lock()
	switch {
	case a.open[d.ID]:
		a.mu.Unlock()
		writeErr(w, http.StatusTooManyRequests, s.cfg.Name()+" is already asking. Answer it there first.")
		return
	case !a.limit.Allow(d.ID, peerAsksMost, s.opt.Now()):
		a.mu.Unlock()
		writeErr(w, http.StatusTooManyRequests, s.cfg.Name()+" was asked too often. Try again in a few minutes, or change it there.")
		return
	}
	a.open[d.ID] = true
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.open, d.ID)
		a.mu.Unlock()
	}()
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(consentWait + 5*time.Second))
	asker := peerFor(d)
	asker.Perms = map[string]auth.Decision{in.Perm: auth.Ask} // a permission that is denied may be asked for here
	allow, always := s.consent(asker, in.Perm, peerAskDetail)
	if !allow {
		writeErr(w, http.StatusForbidden, "It wasn't allowed on "+s.cfg.Name()+".")
		return
	}
	got := auth.Deny
	_, err := s.cfg.Update(func(c *config.Config) error {
		i := slices.IndexFunc(c.Devices, func(x config.Device) bool { return x.ID == d.ID && x.TokenHash == d.TokenHash })
		if i < 0 {
			return errNotFound // unpaired, or paired anew, while the question was open
		}
		c.Devices[i].Perms = auth.FillPerms(c.Devices[i].Perms, c.Devices[i].Kind)
		switch cur := c.Devices[i].Perms[in.Perm]; {
		case always:
			c.Devices[i].Perms[in.Perm] = auth.Allow
		case cur == auth.Deny:
			c.Devices[i].Perms[in.Perm] = auth.Ask
		}
		got = c.Devices[i].Perms[in.Perm]
		return nil
	})
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save settings: "+err.Error())
		return
	}
	logf("permissions: %s asked for %s: %s", d.Name, in.Perm, got)
	writeJSON(w, http.StatusOK, map[string]any{"decision": got})
}

// ---- the PC that asks --------------------------------------------------------------------------------------------------

// peerPermsView is what this PC may do on another one. State: "ok", "older" (that PC's Orbithread has no such list),
// "unpaired" (only that PC may use this one), "away" (Error says why).
type peerPermsView struct {
	State string                   `json:"state"`
	Name  string                   `json:"name"`
	Perms map[string]auth.Decision `json:"perms,omitempty"`
	Error string                   `json:"error,omitempty"`
}

func (s *Server) devicePerms(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, _ := s.cfg.Get().Device(id)
	if !s.winPeer(id) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	v := peerPermsView{Name: d.Name}
	code, body, err := s.peerPermsDo(r.Context(), d, http.MethodGet, peerPermsPath, nil, peerPermsWait)
	var in struct {
		Perms map[string]auth.Decision `json:"perms"`
	}
	switch {
	case errors.Is(err, errNotPaired) || code == http.StatusUnauthorized:
		v.State = "unpaired"
	case err != nil:
		v.State, v.Error = "away", err.Error()
	case code == http.StatusNotFound || code == http.StatusMethodNotAllowed:
		v.State = "older"
	case code != http.StatusOK:
		v.State, v.Error = "away", peerSaid(body, d.Name+" didn't answer")
	case json.Unmarshal(body, &in) != nil || in.Perms == nil:
		v.State, v.Error = "away", "Unexpected reply from "+d.Name
	default:
		v.State, v.Perms = "ok", map[string]auth.Decision{}
		for _, perm := range auth.AllPerms {
			if got := in.Perms[perm]; got.Valid() {
				v.Perms[perm] = got
			}
		}
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) devicePermsAsk(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, _ := s.cfg.Get().Device(id)
	if !s.winPeer(id) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	var in struct {
		Perm string `json:"perm"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !auth.KnownPerm(in.Perm) {
		writeErr(w, http.StatusBadRequest, "unknown permission")
		return
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(consentWait + 5*time.Second))
	code, body, err := s.peerPermsDo(r.Context(), d, http.MethodPost, peerPermsPath+"/ask", map[string]string{"perm": in.Perm}, consentWait)
	var out struct {
		Decision auth.Decision `json:"decision"`
	}
	switch {
	case errors.Is(err, errNotPaired) || code == http.StatusUnauthorized:
		writeErr(w, http.StatusBadGateway, d.Name+" no longer accepts this PC. Pair them again.")
	case err != nil:
		writeErr(w, http.StatusBadGateway, err.Error())
	case code == http.StatusNotFound || code == http.StatusMethodNotAllowed:
		writeErr(w, http.StatusNotImplemented, "Update Orbithread on "+d.Name+" to ask from here")
	case code != http.StatusOK:
		writeErr(w, code, peerSaid(body, d.Name+" didn't answer"))
	case json.Unmarshal(body, &out) != nil || !out.Decision.Valid():
		writeErr(w, http.StatusBadGateway, "Unexpected reply from "+d.Name)
	default:
		if out.Decision != auth.Deny {
			s.peerPermGiven(id, in.Perm)
		}
		writeJSON(w, http.StatusOK, map[string]any{"decision": out.Decision})
	}
}

// peerPermsDo sends a request to PC d as this one.
func (s *Server) peerPermsDo(ctx context.Context, d config.Device, method, path string, in any, wait time.Duration) (int, []byte, error) {
	dev, ok := s.reg.Device(d.ID)
	if d.OutToken == "" {
		return 0, nil, errNotPaired
	}
	if !ok || !dev.Online || dev.Host == "" {
		return 0, nil, errors.New(d.Name + " is off or away")
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var rd io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, agentURL(dev, path, nil), rd)
	if err != nil {
		return 0, nil, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.opt.Client.Do(req)
	if errors.Is(err, errNotPaired) {
		return 0, nil, errNotPaired
	}
	if err != nil {
		return 0, nil, errors.New("Couldn't reach " + d.Name)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return 0, nil, errors.New("Couldn't reach " + d.Name)
	}
	return resp.StatusCode, body, nil
}

// peerSaid is the error another PC answered with.
func peerSaid(body []byte, or string) string {
	var e struct {
		Error string `json:"error"`
	}
	json.Unmarshal(body, &e)
	return nonEmpty(cleanLabel(e.Error, 200), or)
}

// peerPermGiven: PC id now lets this one use perm. What was refused a moment ago is tried again at once.
func (s *Server) peerPermGiven(id, perm string) {
	switch perm {
	case auth.PermWork:
		a := s.workAsks()
		a.mu.Lock()
		if p := a.peers[id]; p != nil {
			p.down = time.Time{}
		}
		a.mu.Unlock()
		if !s.opt.Demo {
			go s.workLookAt(context.Background(), id)
		}
	case auth.PermListen:
		s.pcSoundAgain(id)
	case auth.PermFiles:
		s.vaultKick(id)
	}
}
