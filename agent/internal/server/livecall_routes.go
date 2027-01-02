// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"strings"
	"time"

	"orbit/internal/auth"
)

// The user's side of a live call (livecall.go): the phones and the dashboard read it, join it, write to it and hang up.
// It needs the same permission as answering a question (notify). None of these routes answers a question with a Tool:
// what an agent may run is allowed by a tap on its own page only.

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		// Reading is devQuiet: an open call asks again and again, which must never bring up a question on this PC.
		s.mux.Handle("GET /api/agent/live", s.devQuiet(auth.PermNotify, s.liveCurrent))
		s.mux.Handle("GET /api/agent/live/{id}", s.devQuiet(auth.PermNotify, s.liveGet))
		s.mux.Handle("POST /api/agent/live/{id}/join", s.dev(auth.PermNotify, s.livePostJoin))
		s.mux.Handle("POST /api/agent/live/{id}/mode", s.dev(auth.PermNotify, s.livePostMode))
		s.mux.Handle("POST /api/agent/live/{id}/lines", s.dev(auth.PermNotify, s.livePostLine))
		s.mux.Handle("POST /api/agent/live/{id}/end", s.dev(auth.PermNotify, s.livePostEnd))
		s.mux.Handle("POST /api/agent/live/{id}/speech", s.dev(auth.PermNotify, s.liveSpeech))
	})
}

func livePeerOf(r *http.Request) livePeer {
	p := peerOf(r)
	return livePeer{id: p.DeviceID, name: peerName(r), local: p.Local}
}

// liveCurrent: GET /api/agent/live → {call}: the open call, else the latest that ended in the last 10 minutes, or null.
func (s *Server) liveCurrent(w http.ResponseWriter, r *http.Request) {
	speech := s.agentSpeechReady()
	now := s.now()
	var out struct {
		Call *liveView `json:"call"`
	}
	l := &s.lcall
	l.mu.Lock()
	if n := len(l.calls); n > 0 {
		if c := l.calls[n-1]; c.open() || now.Sub(c.ended) < liveViewFor {
			v := c.view(0, speech)
			out.Call = &v
		}
	}
	l.mu.Unlock()
	if out.Call != nil {
		out.Call.QuietHours = s.liveQuietHours()
	}
	writeJSON(w, http.StatusOK, out)
}

// liveShow answers with the call as it is now; 404 when it isn't known any more.
func (s *Server) liveShow(w http.ResponseWriter, id string) {
	speech := s.agentSpeechReady()
	now := s.now()
	l := &s.lcall
	l.mu.Lock()
	c := l.find(id)
	if c == nil || !c.open() && now.Sub(c.ended) >= liveViewFor {
		l.mu.Unlock()
		liveRefuse(w, errLiveGone)
		return
	}
	v := c.view(0, speech)
	l.mu.Unlock()
	v.QuietHours = s.liveQuietHours()
	writeJSON(w, http.StatusOK, v)
}

// liveGet: GET /api/agent/live/{id}?rev=N&wait=0..25 → the call, as soon as its rev is higher than N.
func (s *Server) liveGet(w http.ResponseWriter, r *http.Request) {
	id, rev := r.PathValue("id"), qint(r, "rev", 0)
	wait := min(max(time.Duration(qint(r, "wait", 0))*time.Second, 0), agentPollMax)
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	l := &s.lcall
	for wait > 0 {
		l.mu.Lock()
		c := l.find(id)
		if c == nil || c.rev > rev || l.stop {
			l.mu.Unlock()
			break
		}
		changed := l.wait()
		l.mu.Unlock()
		select {
		case <-changed:
		case <-deadline.C:
			wait = 0
		case <-r.Context().Done():
			return
		}
	}
	s.liveShow(w, id)
}

// liveModeIn reads {mode, why?}; false = answered.
func liveModeIn(w http.ResponseWriter, r *http.Request) (voice bool, why string, okay bool) {
	var in struct {
		Mode string `json:"mode"`
		Why  string `json:"why"`
	}
	if !decode(w, r, &in) {
		return false, "", false
	}
	if in.Mode != "voice" && in.Mode != "text" {
		writeErr(w, http.StatusBadRequest, `mode must be "voice" or "text"`)
		return false, "", false
	}
	switch in.Why {
	case "", "silent", "dnd", "phone", "user":
	default:
		writeErr(w, http.StatusBadRequest, `why must be "silent", "dnd", "phone" or "user"`)
		return false, "", false
	}
	return in.Mode == "voice", in.Why, true
}

// livePostJoin: POST /api/agent/live/{id}/join {mode: voice|text} → the call. The first join stops the ring everywhere;
// voice takes the voice over from another device. The dashboard always joins as text.
func (s *Server) livePostJoin(w http.ResponseWriter, r *http.Request) {
	voice, _, okay := liveModeIn(w, r)
	if !okay {
		return
	}
	if err := s.liveJoin(r.PathValue("id"), livePeerOf(r), voice); err != nil {
		liveRefuse(w, err)
		return
	}
	s.liveShow(w, r.PathValue("id"))
}

// livePostMode: POST /api/agent/live/{id}/mode {mode, why?} → the call.
func (s *Server) livePostMode(w http.ResponseWriter, r *http.Request) {
	voice, why, okay := liveModeIn(w, r)
	if !okay {
		return
	}
	if err := s.liveMode(r.PathValue("id"), livePeerOf(r), voice, why); err != nil {
		liveRefuse(w, err)
		return
	}
	s.liveShow(w, r.PathValue("id"))
}

// livePostLine: POST /api/agent/live/{id}/lines {cid, text, spoken?, interrupted?} → {ok, seq}.
func (s *Server) livePostLine(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CID         string `json:"cid"`
		Text        string `json:"text"`
		Spoken      bool   `json:"spoken"`
		Interrupted bool   `json:"interrupted"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.CID = strings.TrimSpace(in.CID); in.CID == "" || len(in.CID) > liveMaxID {
		writeErr(w, http.StatusBadRequest, "cid is a random id of at most 64 characters, the same when the line is sent again")
		return
	}
	seq, err := s.liveSay(r.PathValue("id"), livePeerOf(r), liveSaid{cid: in.CID, text: in.Text, spoken: in.Spoken, interrupted: in.Interrupted})
	if err != nil {
		liveRefuse(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": seq})
}

// livePostEnd: POST /api/agent/live/{id}/end → the call: the user hangs up, or declines while it rings.
func (s *Server) livePostEnd(w http.ResponseWriter, r *http.Request) {
	s.liveEnd(r.PathValue("id"), liveByUser, peerName(r))
	s.liveShow(w, r.PathValue("id"))
}

// liveSpeech: POST /api/agent/live/{id}/speech, the sound of something the user said, as agentSpeech takes it → {text}.
// It never adds a line: the phone shows the words and sends them.
func (s *Server) liveSpeech(w http.ResponseWriter, r *http.Request) {
	l := &s.lcall
	l.mu.Lock()
	c := l.find(r.PathValue("id"))
	open := c != nil && c.open()
	l.mu.Unlock()
	if !open {
		writeErr(w, http.StatusNotFound, liveMissing(c).Error())
		return
	}
	s.speechWrite(w, r, nil)
}
