// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/audio"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Calls (PROTOCOL 14, docs/V3-API.md 4). A phone reports its call state with "call" Msgs; this agent keeps one
// entry per phone and relays call_action (answer, decline, hang up, dial). The call's audio always stays on the
// phone (call_state.go has the v3 states, the event stream and media; call_island.go the native call island).

// The audio package, as variables so tests can fake it.
var (
	audioGroups     = audio.Groups
	audioSetDefault = audio.SetDefault
)

const (
	ringingMax = 3 * time.Minute  // a ringing call without news is dropped
	dialWait   = 45 * time.Second // a call dialled from here that the phone never reports is dropped
	hangupWait = 15 * time.Second // a call hung up from here that the phone says nothing more about is dropped
	maxNumber  = 64
)

type callEntry struct {
	info      model.CallInfo
	at        time.Time // phone time of the last state applied: Msgs are handled concurrently, older ones lose
	confirmed bool      // the phone reported this call (not only answered/dialled from here)
	toasted   bool
	answered  bool // the answer went out from here (state "answering" until the phone reports offhook)
}

// callBook: op serialises all call work (state changes, actions) and is taken before mu, which guards the map
// and entries. Entry fields are only written with both held.
type callBook struct {
	op     sync.Mutex
	mu     sync.Mutex
	m      map[string]*callEntry
	closed bool // StopCalls ran (quit): no call action goes out any more (under op)

	pubMu sync.Mutex               // orders publishCalls
	pub   map[string]publishedCall // what the event stream was told last (under pubMu)
	media callMedia                // media paused for the calls (call_state.go)
}

// apply records a phone's call state. It returns the live entry (nil when the call ended or the state was stale
// or unknown), the entry that ended on idle, and whether to toast the incoming call.
func (c *callBook) apply(phoneID, phoneName string, b model.CallBody) (cur, ended *callEntry, toast bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*callEntry{}
	}
	e := c.m[phoneID]
	if e != nil && e.confirmed && b.Time.Before(e.at) {
		return nil, nil, false
	}
	switch b.State {
	case model.CallIdle:
		delete(c.m, phoneID)
		return nil, e, false
	case model.CallRinging, model.CallOffhook:
	default:
		return nil, nil, false
	}
	if e == nil {
		e = &callEntry{info: model.CallInfo{PhoneID: phoneID}}
		c.m[phoneID] = e
	}
	if e.info.State != b.State || !e.confirmed {
		e.info.Since = b.Time
	}
	e.info.PhoneName, e.info.State, e.info.Incoming = phoneName, b.State, b.Incoming
	e.info.CallID = cmp.Or(b.CallID, e.info.CallID)
	e.info.Number = cmp.Or(b.Number, e.info.Number)
	e.info.Name = cmp.Or(b.Name, e.info.Name)
	e.at, e.confirmed = b.Time, true
	if toast = b.State == model.CallRinging && b.Incoming && !e.toasted; toast {
		e.toasted = true
	}
	return e, nil, toast
}

// set changes an entry under mu.
func (c *callBook) set(f func()) {
	c.mu.Lock()
	f()
	c.mu.Unlock()
}

func (c *callBook) put(phoneID string, e *callEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*callEntry{}
	}
	c.m[phoneID] = e
}

func (c *callBook) get(phoneID string) *callEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[phoneID]
}

// list returns the calls, oldest first, and the ringing ones nobody heard of for too long.
func (c *callBook) list(now time.Time) (calls []model.CallInfo, stale []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	calls = []model.CallInfo{}
	for id, e := range c.m {
		if e.info.State == model.CallRinging && e.confirmed && now.Sub(e.at) > ringingMax {
			stale = append(stale, id)
			continue
		}
		calls = append(calls, e.info)
	}
	slices.SortFunc(calls, func(a, b model.CallInfo) int { return a.Since.Compare(b.Since) })
	return calls, stale
}

// ---- messages ------------------------------------------------------------------------------------------

func (s *Server) onCall(m model.Msg) {
	var b model.CallBody
	if json.Unmarshal(m.Body, &b) != nil || b.State == "" {
		return
	}
	if b.Time.IsZero() {
		b.Time = m.Time
	}
	if !s.moduleOn("calls") {
		return
	}
	name := s.phoneName(m.From, m.FromName)
	s.calls.op.Lock()
	defer s.calls.op.Unlock()
	if s.calls.closed {
		return
	}
	e, ended, toast := s.calls.apply(m.From, name, b)
	if e == nil && ended == nil && b.State != model.CallIdle {
		logf("call: %s: ignored %s (stale or unknown)", name, b.State)
		return
	}
	logf("call: %s: %s", name, b.State) // never the number or contact (PROTOCOL 19.6)
	defer s.callsChanged()
	if toast && !s.dndHoldsCall(m.From, b) { // during Do Not Disturb only the excepted calls pop up here (PROTOCOL 25.3)
		s.callToast(e.info)
	} else if !toast {
		s.dndHoldsCall(m.From, b) // a held call stays held until it ends
	}
}

// Calls lists the current calls for the call popup, oldest first.
func (s *Server) Calls() []model.CallInfo {
	calls, _ := s.calls.list(s.now())
	for i, c := range calls {
		if c.Name == "" && c.Number != "" {
			calls[i].Name = s.cts.name(c.PhoneID, c.Number)
		}
	}
	return calls
}

// CallAction runs a call popup / island button (the user at this PC): answer (on the phone), decline or hangup.
// Like toast buttons, only for paired phones with the call action.
func (s *Server) CallAction(phoneID, act string) error {
	d, ok := s.callPhone(phoneID)
	if !ok || !slices.Contains([]string{model.CallAnswer, model.CallDecline, model.CallHangup}, act) {
		logf("call popup: ignored %s", act)
		return errors.New("unknown phone or call action")
	}
	return s.localCall(d, act, "")
}

// DialFrom places a call to number on a phone from this PC's call island (the user clicked Call), like
// POST /api/calls/{phoneId}/dial: the call starts on the phone.
func (s *Server) DialFrom(phoneID, number string) error {
	d, ok := s.callPhone(phoneID)
	if !ok {
		return errors.New("unknown phone")
	}
	return s.localCall(d, model.CallDial, number)
}

func (s *Server) localCall(d model.Device, act, number string) error {
	if !s.moduleOn("calls") {
		return errors.New("Calls are turned off in Orbithread's settings")
	}
	do := s.doCall
	if s.opt.Demo {
		do = s.demoCall
	}
	if _, aerr := do(d, act, number, model.OriginLocal); aerr != nil {
		return errors.New(aerr.msg)
	}
	return nil
}

// callPhone finds a paired phone that may take call actions.
func (s *Server) callPhone(id string) (model.Device, bool) {
	d, found := s.reg.Device(id)
	return d, found && d.Source == "report" && s.pairedPhone(d.ID) && slices.Contains(d.Actions, model.ActCall)
}

// phoneName is the device name the dashboard shows, else the sender's name.
func (s *Server) phoneName(id, fallback string) string {
	if d, ok := s.reg.Device(id); ok {
		return d.Name
	}
	return cmp.Or(fallback, id)
}

// callToast toasts an incoming call unless the native call island shows it (s.calls.op held).
func (s *Server) callToast(c model.CallInfo) {
	if s.islandUp() {
		return
	}
	n := platform.Note{Title: cmp.Or(c.Name, c.Number, "Unknown caller"), Text: "Incoming call on " + c.PhoneName, Long: true,
		Args: platform.ToastPrefix + "show"}
	arg := func(act string) string { return platform.ToastPrefix + "call:" + act + ":" + c.PhoneID }
	n.Buttons = append(n.Buttons, platform.NoteButton{Label: "Answer on phone", Args: arg("answer_phone")},
		platform.NoteButton{Label: "Decline", Args: arg("decline")})
	s.notify(n)
}

func (s *Server) callFailed(title string, err error) {
	logf("call: %s: %v", title, err)
	s.notify(platform.Note{Title: title, Text: err.Error()})
}

// ---- actions -------------------------------------------------------------------------------------------

// doCall runs answer/decline/hangup/dial for a phone: each is a call_action to the phone, which keeps the audio.
func (s *Server) doCall(d model.Device, act, number, origin string) (string, *apiError) {
	waitStart := time.Now()
	s.calls.op.Lock()
	defer s.calls.op.Unlock()
	if w := time.Since(waitStart); w >= time.Second { // the action sat behind other call work
		logf("call: %s: %s waited %v to run", d.Name, act, w.Round(100*time.Millisecond))
	}
	if s.calls.closed {
		return "", &apiError{http.StatusServiceUnavailable, "Orbithread is quitting"}
	}
	defer s.callsChanged()
	e := s.calls.get(d.ID)
	callID := ""
	if e != nil {
		callID = e.info.CallID
	}
	logf("call: %s: %s", d.Name, act)
	action := func(a, number string) {
		s.send(withOrigin(s.newMsg(model.MsgCallAction, d.ID, model.CallActionBody{CallID: callID, Action: a, Number: number}), origin))
	}
	switch act {
	case model.CallDecline, model.CallHangup:
		action(act, "")
		// The phone's idle can get lost (a failed send, the phone dropping off the network), and an offhook call
		// never goes stale: without news after the hang-up, the call ends here too.
		if e != nil {
			at := e.at
			s.opt.After(hangupWait, func() {
				s.calls.op.Lock()
				defer s.calls.op.Unlock()
				if s.dropUnchanged(d.ID, e, at) {
					logf("call: %s: no news %v after %s, dropped the call", d.Name, hangupWait, act)
				}
			})
		}
		return map[string]string{model.CallDecline: "Declining the call on ", model.CallHangup: "Hanging up on "}[act] + d.Name, nil
	case model.CallAnswer:
		// Only a call the phone reported (or one dialled from here): a late toast / popup click after the call
		// ended answers nothing.
		if e == nil {
			return "", &apiError{http.StatusConflict, "No call on " + d.Name + " any more"}
		}
		action(model.CallAnswer, "")
		s.calls.set(func() { e.answered = true })
		return "Answering on " + d.Name, nil
	case model.CallDial:
		number = strings.TrimSpace(number)
		if !validNumber(number) {
			return "", &apiError{http.StatusBadRequest, "enter a phone number"}
		}
		if e != nil {
			return "", &apiError{http.StatusConflict, d.Name + " is already in a call"}
		}
		e = &callEntry{info: model.CallInfo{PhoneID: d.ID, PhoneName: d.Name, State: model.CallOffhook, Number: number, Since: s.now()}}
		s.calls.put(d.ID, e)
		action(model.CallDial, number)
		s.opt.After(dialWait, func() {
			s.calls.op.Lock()
			defer s.calls.op.Unlock()
			if s.dropUnconfirmed(d.ID, e) {
				s.callFailed("No call from "+d.Name, errors.New("the phone didn't report the call it was asked to place"))
			}
		})
		return "Calling " + number + " on " + d.Name, nil // the number goes to the caller, never to the log
	}
	return "", &apiError{http.StatusNotFound, "unknown call action"}
}

// dropUnconfirmed removes an entry the phone never reported (s.calls.op held).
func (s *Server) dropUnconfirmed(phoneID string, e *callEntry) bool {
	return s.dropIf(phoneID, e, func() bool { return !e.confirmed })
}

// dropUnchanged removes an entry the phone reported nothing newer about since at (s.calls.op held).
func (s *Server) dropUnchanged(phoneID string, e *callEntry, at time.Time) bool {
	return s.dropIf(phoneID, e, func() bool { return e.at.Equal(at) })
}

// dropIf removes e when it is still phoneID's entry and cond holds (s.calls.op held; cond runs under mu).
func (s *Server) dropIf(phoneID string, e *callEntry, cond func() bool) bool {
	drop := false
	s.calls.set(func() {
		if drop = s.calls.m[phoneID] == e && cond(); drop {
			delete(s.calls.m, phoneID)
		}
	})
	if drop {
		s.callsChanged()
	}
	return drop
}

func validNumber(n string) bool {
	if n == "" || len(n) > maxNumber {
		return false
	}
	digits := 0
	for _, r := range n {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case strings.ContainsRune("+*#,; -().", r):
		default:
			return false
		}
	}
	return digits > 0 || strings.ContainsAny(n, "*#")
}

// StopCalls forgets every call and refuses further call actions (quit).
func (s *Server) StopCalls() {
	s.calls.op.Lock()
	defer s.calls.op.Unlock()
	s.calls.set(func() { s.calls.m, s.calls.closed = nil, true })
}

// ToastAction handles "orbit:…" toast activations: "orbit:show", "orbit:link:<id>", "orbit:call:<answer_phone|decline>:<phoneId>".
func (s *Server) ToastAction(args string) {
	rest, _ := strings.CutPrefix(args, platform.ToastPrefix)
	if rest == "show" {
		if s.opt.OnShow != nil {
			s.opt.OnShow()
		}
		return
	}
	if id, isLink := strings.CutPrefix(rest, "link:"); isLink {
		s.openLink(id)
		return
	}
	if s.feedToast(rest) || s.linkToast(rest) || s.agentToast(rest) || s.agentOpenToast(rest) || s.agentAppToast(rest) || s.checklistToast(rest) { // linkToast: "orbit:x:…", an agent's notification (agentlink.go); checklistToast: checklists.go
		return
	}
	rest, ok := strings.CutPrefix(rest, "call:")
	act, id, _ := strings.Cut(rest, ":")
	switch act {
	case "answer_phone":
		act = model.CallAnswer
	case model.CallDecline:
	default:
		ok = false
	}
	d, found := s.callPhone(id)
	if !ok || !found {
		logf("toast: ignored %q", args)
		return
	}
	logf("call: %s: %s from a toast", d.Name, act)
	if _, aerr := s.doCall(d, act, "", model.OriginLocal); aerr != nil { // a toast click: the user is here
		s.callFailed("Couldn't answer the call", errors.New(aerr.msg))
	}
}

// ---- endpoints -----------------------------------------------------------------------------------------

// getCalls: GET /api/calls → {"calls":[CallInfo]} (PROTOCOL 14); with ?v=3 → {"calls":[Call]} (docs/V3-API.md 4).
func (s *Server) getCalls(w http.ResponseWriter, r *http.Request) {
	if !s.pcOnly(w, r) || !s.callsModule(w) {
		return
	}
	calls, stale := s.calls.list(s.now())
	if len(stale) > 0 {
		s.goBG(func() {
			s.calls.op.Lock()
			defer s.calls.op.Unlock()
			for _, id := range stale {
				var e *callEntry
				s.calls.set(func() {
					if e = s.calls.m[id]; e != nil && e.info.State == model.CallRinging && s.now().Sub(e.at) > ringingMax {
						delete(s.calls.m, id)
					} else {
						e = nil
					}
				})
				if e != nil {
					logf("call: %s: dropped a ringing call without news", e.info.PhoneName)
					s.callsChanged()
				}
			}
		})
	}
	if r.URL.Query().Get("v") == "3" {
		writeJSON(w, http.StatusOK, map[string][]Call{"calls": s.v3Calls()})
		return
	}
	for i := range calls { // dialled from Orbit or a number the phone didn't name: the contacts cache knows it
		if calls[i].Name == "" && calls[i].Number != "" {
			calls[i].Name = s.cts.name(calls[i].PhoneID, calls[i].Number)
		}
	}
	writeJSON(w, http.StatusOK, map[string][]model.CallInfo{"calls": calls})
}

// callsModule answers 403 while the calls module is off (docs/V3-API.md 5).
func (s *Server) callsModule(w http.ResponseWriter) bool {
	if !s.moduleOn("calls") {
		writeErr(w, http.StatusForbidden, "module off")
		return false
	}
	return true
}

// postCall: POST /api/calls/{phoneId}/{answer|decline|hangup|dial}, dial with {"number"}.
func (s *Server) postCall(w http.ResponseWriter, r *http.Request) {
	var in struct{ Number string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	act := r.PathValue("action")
	if !slices.Contains([]string{model.CallAnswer, model.CallDecline, model.CallHangup, model.CallDial}, act) {
		writeErr(w, http.StatusNotFound, "unknown call action")
		return
	}
	if !s.callsModule(w) {
		return
	}
	d, ok := s.telephonyPhone(w, r, r.PathValue("phoneId"))
	if !ok {
		return
	}
	do := s.doCall
	if s.opt.Demo {
		do = s.demoCall
	}
	msg, aerr := do(d, act, in.Number, originOf(r))
	if aerr != nil {
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

// audioEndpoint reports whether id is an enumerated endpoint (of flow, unless "") — PROTOCOL 19.6.
func audioEndpoint(id, flow string) bool {
	groups, err := audioGroups()
	if err != nil {
		return false
	}
	for _, g := range groups {
		for _, d := range g.Devices {
			if d.ID == id && (flow == "" || d.Flow == flow) {
				return true
			}
		}
	}
	return false
}

func (s *Server) getAudio(w http.ResponseWriter, r *http.Request) {
	groups, err := audioGroups()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't list audio devices: "+err.Error())
		return
	}
	if groups == nil {
		groups = []audio.Group{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups})
}

func (s *Server) putAudioDefault(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.ID) == "" || len(in.ID) > 512 {
		writeErr(w, http.StatusBadRequest, "id is required")
		return
	}
	if !audioEndpoint(in.ID, "") {
		writeErr(w, http.StatusBadRequest, "unknown audio device")
		return
	}
	if err := audioSetDefault(in.ID); err != nil {
		logf("audio: set default %s: %v", in.ID, err)
		writeErr(w, http.StatusInternalServerError, "couldn't change the default device: "+err.Error())
		return
	}
	logf("audio: default is now %s", in.ID)
	ok(w)
}
