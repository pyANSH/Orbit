// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Wake me before meetings (docs/PROTOCOL.md 39). For each meeting from the phones' calendars (one with a link, marked
// busy, or a work meeting):
//
//   - nudge (default 30 min before): "<title> at 10:00 — ready?" with I'm ready / Skip, on this PC (toast, island)
//     and on the phones (an alert they answer from the agent inbox);
//   - call (default 15 min before): unless confirmed, or when this PC has had no input for awayAfter, a call to every
//     paired phone (full screen; through Silent / DND / Focus with priority) and the full page here;
//   - last call (default 2 min before): when this PC is still idle.
//
// Work meetings (a Teams / Zoom / Webex / Meet link or a work word in the title or place) skip the nudge and go
// straight to the call with workCall. Skip, the meeting card's Join or × stop everything for that meeting. Only the
// PC that took notifications (PROTOCOL 26.4) calls, so two PCs never ring the phones twice. Calls reuse the agent
// call machinery (docs/NOTES.md 6) under the agent name "Meetings".

const (
	wakeAgent  = "Meetings"
	wakeReady  = "I'm ready"
	wakeSkip   = "Skip"
	wakeAllDay = 20 * time.Hour // longer events are days, not meetings
)

type wakeStep int

const (
	wakeNone wakeStep = iota
	wakeNudge
	wakeCall
	wakeLast
)

// wakeMeeting is what was done for one meeting (meetingKey).
type wakeMeeting struct {
	done wakeStep
	ids  []string // its questions
}

type wakeState struct {
	mu   sync.Mutex
	m    map[string]*wakeMeeting
	stop func() bool
}

var wakeStates sync.Map // *Server → *wakeState

func (s *Server) wakeSt() *wakeState {
	v, _ := wakeStates.LoadOrStore(s, &wakeState{m: map[string]*wakeMeeting{}})
	return v.(*wakeState)
}

// wakeIsMeeting: e is a meeting to wake the user for (not an all-day event or a plain reminder).
func wakeIsMeeting(e model.CalendarEvent, w config.MeetingWake) bool {
	return e.End.Sub(e.Start) < wakeAllDay && (e.URL != "" || e.Busy || wakeIsWork(e, w))
}

// wakeIsWork: a work meeting (a work meeting service's link, or a work word in its title or place).
func wakeIsWork(e model.CalendarEvent, w config.MeetingWake) bool {
	switch meetingService(e.URL) {
	case "Microsoft Teams", "Zoom", "Webex", "Google Meet":
		return true
	}
	t := strings.ToLower(e.Title + "\n" + e.Location)
	return slices.ContainsFunc(w.WorkWords, func(x string) bool { return x != "" && strings.Contains(t, x) })
}

// wakeAway: this PC has had no keyboard / mouse input for w.AwayAfter (false when that can't be told).
func (s *Server) wakeAway(w config.MeetingWake) bool {
	if s.opt.UserIdle == nil {
		return false
	}
	return s.opt.UserIdle() >= time.Duration(w.AwayAfter)*time.Minute
}

// wakeAnswers: the meeting's questions say ready (or it was joined / dismissed on the island) or skip.
func (s *Server) wakeAnswers(k string, ids []string) (ready, skip bool) {
	if r := s.p25(); true {
		r.mu.Lock()
		ready = r.reminded[k] == "gone" // Join or × on the meeting card
		r.mu.Unlock()
	}
	s.amsg.mu.Lock()
	s.agentLocked()
	for _, id := range ids {
		if m := s.agentFind(id); m != nil && m.State == "answered" {
			ready = ready || m.Answer == wakeReady
			skip = skip || m.Answer == wakeSkip
		} else if m != nil && m.State == "dismissed" {
			skip = true
		}
	}
	s.amsg.mu.Unlock()
	return ready, skip
}

// meetWake runs the steps that are due and wakes up for the next one.
func (s *Server) meetWake() {
	if s.opt.Demo {
		return
	}
	cfg := s.cfg.Get()
	w := cfg.Wake()
	now := s.now()
	st := s.wakeSt()
	st.mu.Lock()
	if st.stop != nil {
		st.stop()
		st.stop = nil
	}
	var next time.Time
	at := func(t time.Time) {
		if t.After(now) && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	type due struct {
		e    model.CalendarEvent
		k    string
		step wakeStep
		work bool
		ids  []string
	}
	var todo []due
	live := map[string]bool{}
	for _, e := range s.calEvents(now) {
		k := meetingKey(e)
		live[k] = true
		if w.Off || !wakeIsMeeting(e, w) || !now.Before(e.Start) {
			continue
		}
		work := w.WorkCall && wakeIsWork(e, w)
		mt := st.m[k]
		if mt == nil {
			mt = &wakeMeeting{}
			st.m[k] = mt
		}
		lead := func(min int) time.Time { return e.Start.Add(-time.Duration(min) * time.Minute) }
		step := wakeNone
		for _, c := range []struct {
			s   wakeStep
			min int
		}{{wakeNudge, w.Nudge}, {wakeCall, w.Call}, {wakeLast, w.Last}} {
			if c.min <= 0 || c.s <= mt.done || c.s == wakeNudge && work {
				continue
			}
			if !now.Before(lead(c.min)) {
				step = c.s // the latest one due (Orbit started late: no nudge after the call's time)
			} else {
				at(lead(c.min))
			}
		}
		if step != wakeNone {
			mt.done = step
			todo = append(todo, due{e, k, step, work, slices.Clone(mt.ids)})
		}
	}
	for k := range st.m {
		if !live[k] {
			delete(st.m, k)
		}
	}
	if !next.IsZero() {
		st.stop = s.opt.After(next.Sub(now)+20*time.Millisecond, s.meetWake)
	}
	st.mu.Unlock()
	if s.notifsElsewhere() { // another PC does it (it took notifications)
		return
	}
	for _, d := range todo {
		ready, skip := s.wakeAnswers(d.k, d.ids)
		away := s.wakeAway(w)
		var id string
		switch {
		case skip:
		case d.step == wakeNudge && !ready:
			id = s.wakeNudge(d.e, now)
		case d.step == wakeCall && (!ready || away):
			id = s.wakeCallNow(d.e, now, w, d.work, away)
		case d.step == wakeLast && away:
			id = s.wakeCallNow(d.e, now, w, d.work, away)
		}
		if id != "" {
			st.mu.Lock()
			if mt := st.m[d.k]; mt != nil {
				mt.ids = append(mt.ids, id)
			}
			st.mu.Unlock()
		}
	}
}

// wakeTitle: "Standup at 10:00 (in 15 min)".
func wakeTitle(e model.CalendarEvent, now time.Time) string {
	left := max(int(e.Start.Sub(now).Round(time.Minute).Minutes()), 1)
	return fmt.Sprintf("%s at %s (in %d min)", cleanText(cmpOrStr(e.Title, "Meeting"), 80), e.Start.Local().Format("15:04"), left)
}

func wakeBody(e model.CalendarEvent) string {
	var parts []string
	if svc := meetingService(e.URL); svc != "" {
		parts = append(parts, svc)
	}
	if e.Location != "" {
		parts = append(parts, cleanText(e.Location, 120))
	}
	parts = append(parts, e.Start.Local().Format("15:04")+" – "+e.End.Local().Format("15:04"))
	return strings.Join(parts, " · ")
}

// wakeAdd stores a new question from "Meetings" and returns it.
func (s *Server) wakeAdd(e model.CalendarEvent, now time.Time) *AgentMsg {
	m := &AgentMsg{ID: config.RandomHex(8), Kind: "question", Agent: wakeAgent, Title: wakeTitle(e, now), Body: wakeBody(e),
		Level: "info", Options: []string{wakeReady, wakeSkip}, Device: s.cfg.Get().Name, Created: now, State: "open",
		Expires: e.Start.Add(10 * time.Minute)}
	s.amsg.mu.Lock()
	a := s.agentLocked()
	a.list = agentTrim(append(a.list, m))
	s.agentSaveLocked()
	s.amsg.mu.Unlock()
	return m
}

// wakeNudge asks "ready?" here (toast, island) and on the phones (an alert answered from their agent inbox).
func (s *Server) wakeNudge(e model.CalendarEvent, now time.Time) string {
	m := s.wakeAdd(e, now)
	out := *m
	logf("meeting wake: nudge %s", out.ID) // never titles
	s.events.PublishPerm("agentmsg", auth.PermNotify, out)
	s.notify(platform.Note{Device: wakeAgent, Title: out.Title, Text: out.Body, Args: platform.ToastPrefix + "agent:" + out.ID})
	s.ShowCard(platform.IslandCard{ID: "agent:" + out.ID, Kind: "meeting", Icon: "calendar", Title: out.Title, Text: "Ready for it?",
		Sticky: true, Until: e.Start, Buttons: []platform.IslandButton{{ID: "ready", Label: wakeReady, Primary: true},
			{ID: "skip", Label: wakeSkip}}}, func(b string) {
		switch b {
		case "ready":
			_, _ = s.agentSetAnswer(out.ID, wakeReady, s.cfg.Get().Name)
		case "skip":
			_, _ = s.agentSetAnswer(out.ID, wakeSkip, s.cfg.Get().Name)
		}
	})
	// the agent inbox's title for it (Android AgentMsgs.alertTitle): the phone's notification gets Answer
	s.send(s.newMsg(model.MsgAlert, model.MsgToAll, model.AlertBody{Title: agentAlertTitle(wakeAgent, "asks: "+out.Title),
		Text: out.Body + "\nAnswer I'm ready, or Orbithread calls you.", DeviceID: s.cfg.ID()}))
	return out.ID
}

// wakeCallNow rings the phones (and opens the full page here) for e.
func (s *Server) wakeCallNow(e model.CalendarEvent, now time.Time, w config.MeetingWake, work, away bool) string {
	m := s.wakeAdd(e, now)
	reason := "You haven't confirmed you're ready"
	switch {
	case away:
		reason = "You're away from " + s.cfg.Get().Name
	case work:
		reason = "Work meeting"
	}
	s.amsg.mu.Lock()
	m.Call, m.CallReason, m.CalledAt, m.RangAt, m.Urgent, m.Level = "call", reason, now, now, true, "warn"
	m.Rings++
	if w.Priority {
		m.Call, m.Level = "priority", "error"
	}
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	logf("meeting wake: %s %s", out.Call, out.ID)
	s.agentRing(out)
	return out.ID
}

// ---- settings: GET / PUT /api/meeting-wake --------------------------------------------------------------------

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/meeting-wake", s.localOnly(s.wakeGet))
		s.mux.Handle("PUT /api/meeting-wake", s.localOnly(s.wakePut))
	})
}

func (s *Server) wakeGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cfg.Get().Wake())
}

func (s *Server) wakePut(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	in := st.Get().Wake()
	if !decode(w, r, &in) {
		return
	}
	if msg := in.Check(); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	c, err := st.Update(func(c *config.Config) error {
		v := in
		c.MeetingWake = &v
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	s.meetWake()
	writeJSON(w, http.StatusOK, c.Wake())
}
