// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// The AI agent connection (docs/PROTOCOL.md 40): Orbit's own MCP server (`Orbit mcp`, which Claude Code, Codex and
// other agents on this computer start) uses this Orbit through /api/x/v1. Loopback only, never from a web page, and
// with one token: the first call asks to connect, the user allows it once (island card, or Settings → AI
// agents), and Revoke there takes it back.

const (
	linkID          = "orbit-mcp" // AgentMsg.Ext of its messages; its notifications are from "x:orbit-mcp"
	linkName        = config.OwnAgentName
	linkTokenPrefix = "orbx_"
	linkRequestTTL  = 5 * time.Minute
	linkMaxRequests = 4 // answered requests waiting for their poll (the pending one is always the newest)
	linkMaxCards    = 3 // island cards at once (the oldest goes)
	linkRateNotify  = 10
	linkRateIsland  = 30
	linkRateConnect = 10 // connect requests a minute
	linkCard        = "xc:connect"
)

var linkCardRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// linkRequest is a request to connect.
type linkRequest struct {
	id      string
	poll    string // SHA-256 of the poll secret
	at, exp time.Time
	state   string // pending | allowed | denied
	token   string // allowed: the new token, handed out once
}

type linkState struct {
	mu      sync.Mutex
	reqs    []*linkRequest
	connect []time.Time // connect requests in the last minute
	rate    map[string][]time.Time
	cards   []linkCardRef
	pubT    *time.Timer
}

type linkCardRef struct {
	ext   string // whose card: linkID, or an agent machine's id (PROTOCOL 46)
	name  string
	until time.Time
}

var linkOf sync.Map // *Server → *linkState

func (s *Server) link() *linkState {
	v, _ := linkOf.LoadOrStore(s, &linkState{})
	return v.(*linkState)
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		m := s.mux
		// asking to connect has no token yet: with AI agents turned off (PROTOCOL 48.5) nothing asks on this PC
		m.HandleFunc("POST /api/x/v1/connect", s.agentsOn(s.linkConnect))
		m.HandleFunc("GET /api/x/v1/connect/{request}", s.agentsOn(s.linkPoll))
		m.HandleFunc("GET /api/x/v1/agent/config", s.linkAgentConfig)
		m.Handle("GET /api/x/v1/me", s.linkAuth(s.linkMe))
		m.Handle("POST /api/x/v1/notify", s.linkAuth(s.linkNotify))
		m.Handle("PUT /api/x/v1/island/{card}", s.linkAuth(s.linkPutCard))
		m.Handle("DELETE /api/x/v1/island/{card}", s.linkAuth(s.linkDeleteCard))
		m.Handle("GET /api/agentlink", s.localOnly(s.getAgentLink))
		m.Handle("POST /api/agentlink/pending/{request}", s.localOnly(s.postAgentLinkPending))
		m.Handle("DELETE /api/agentlink", s.localOnly(s.deleteAgentLink))
		s.cfg.Watch(func(old, new config.Config) {
			if (old.AgentLink == nil) != (new.AgentLink == nil) || old.AgentLink != nil && *old.AgentLink != *new.AgentLink {
				s.linkChanged()
			}
		})
	})
	snapshotParts = append(snapshotParts, func(s *Server, r *http.Request, snap map[string]any) {
		if p := peerOf(r); p != nil && p.Local {
			snap["agentLink"] = s.linkView()
		}
	})
}

// ---- dashboard ----------------------------------------------------------------------------------------------

type linkView struct {
	Connected bool       `json:"connected"`
	AddedAt   *time.Time `json:"addedAt,omitempty"`
	Pending   *linkPend  `json:"pending,omitempty"` // a request waiting for Allow / Deny
	Command   string     `json:"command,omitempty"` // how to add Orbit's MCP server to Claude Code on this computer
}

// mcpAddCommand is the line Settings → AI agents shows: this program as Claude Code can start it (the packaged
// app through its execution alias, see meetSelf), quoted when the path needs it. "" when it can't be found.
func mcpAddCommand() string {
	exe, err := meetSelf()
	if err != nil || exe == "" {
		return ""
	}
	if strings.ContainsAny(exe, " \t\"'$&()") {
		exe = `"` + exe + `"`
	}
	return "claude mcp add --scope user orbit -- " + exe + " mcp"
}

type linkPend struct {
	Request string    `json:"request"`
	At      time.Time `json:"at"`
}

// linkView is GET /api/agentlink and the dashboard's "agentlink" event.
func (s *Server) linkView() linkView {
	v := linkView{Command: mcpAddCommand()}
	if l := s.cfg.Get().AgentLink; l != nil {
		v.Connected = true
		t := l.AddedAt.UTC()
		v.AddedAt = &t
	}
	x := s.link()
	x.mu.Lock()
	x.pruneLocked(s.now())
	if rq := x.pendingLocked(); rq != nil {
		v.Pending = &linkPend{Request: rq.id, At: rq.at}
	}
	x.mu.Unlock()
	return v
}

// linkChanged sends the dashboard the new state, at most every 250 ms.
func (s *Server) linkChanged() {
	x := s.link()
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.pubT != nil {
		return
	}
	x.pubT = time.AfterFunc(250*time.Millisecond, func() {
		x.mu.Lock()
		x.pubT = nil
		x.mu.Unlock()
		s.events.PublishLocal("agentlink", s.linkView())
	})
}

func (s *Server) getAgentLink(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.linkView())
}

// postAgentLinkPending: POST /api/agentlink/pending/{request} {allow} → {"ok"} (404 gone).
func (s *Server) postAgentLinkPending(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Allow bool `json:"allow"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.linkAnswer(r.PathValue("request"), in.Allow); err != nil {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	ok(w)
}

// deleteAgentLink: DELETE /api/agentlink → {"ok"}: Revoke. The token stops working; the next agent call asks again.
func (s *Server) deleteAgentLink(w http.ResponseWriter, r *http.Request) {
	if _, err := s.cfg.Update(func(c *config.Config) error { c.AgentLink = nil; return nil }); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	logf("agents: Orbithread MCP revoked")
	s.linkClearCards(linkID)
	ok(w)
}

var errLinkGone = errors.New("that request is gone")

// linkAnswer allows or denies the pending request id.
func (s *Server) linkAnswer(id string, allow bool) error {
	x := s.link()
	x.mu.Lock()
	x.pruneLocked(s.now())
	rq := x.pendingLocked()
	if rq == nil || rq.id != id {
		x.mu.Unlock()
		return errLinkGone
	}
	rq.state = "answering"
	x.mu.Unlock()
	s.HideCard(linkCard)
	defer s.linkChanged()
	if !allow {
		x.mu.Lock()
		rq.state = "denied"
		x.mu.Unlock()
		logf("agents: Orbithread MCP connect denied")
		return nil
	}
	tok := linkTokenPrefix + auth.NewToken()
	if _, err := s.cfg.Update(func(c *config.Config) error {
		c.AgentLink = &config.AgentLink{Token: auth.HashToken(tok), AddedAt: s.now().UTC()}
		return nil
	}); err != nil {
		x.mu.Lock()
		rq.state = "denied"
		x.mu.Unlock()
		return err
	}
	x.mu.Lock()
	rq.state, rq.token = "allowed", tok
	x.mu.Unlock()
	logf("agents: Orbithread MCP connected")
	return nil
}

// ---- guard and token ------------------------------------------------------------------------------------------

// linkGuard: loopback over the plain listener only, and never a browser (an Origin header, or a cross-site fetch).
func linkGuard(w http.ResponseWriter, r *http.Request) bool {
	if !onThisPC(r) {
		forbid(w)
		return false
	}
	if fromBrowser(r) {
		writeErr(w, http.StatusForbidden, "this API can't be used from a web page")
		return false
	}
	return true
}

// fromBrowser: the request comes from a web page (an Origin header, or a cross-site fetch).
func fromBrowser(r *http.Request) bool {
	sfs := r.Header.Get("Sec-Fetch-Site")
	return r.Header.Get("Origin") != "" || sfs != "" && sfs != "none"
}

// linkOK: tok is the token the user allowed (compared in constant time).
func (s *Server) linkOK(tok string) bool {
	rest, has := strings.CutPrefix(tok, linkTokenPrefix)
	l := s.cfg.Get().AgentLink
	if !has || len(rest) != 43 || !validToken(rest) || l == nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(auth.HashToken(tok)), []byte(l.Token)) == 1
}

// linkAuth lets a request with the allowed token through; a wrong one gets 401 after the failure delay. A request
// from another machine can only be an agent on a paired agent machine (raAuth, PROTOCOL 46).
func (s *Server) linkAuth(h http.HandlerFunc) http.Handler {
	// AI agents turned off here (PROTOCOL 48.5), and what the route belongs to (Orbit Notes): after the token, so only
	// an agent that may call learns it
	off := func(w http.ResponseWriter, r *http.Request) bool {
		if !s.featureOn("agents") {
			writeErr(w, http.StatusForbidden, "module off")
			return true
		}
		return !s.featureRoute(w, r)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !onThisPC(r) {
			if a, ok := s.raAuth(w, r); ok && !off(w, r) {
				h(w, r.WithContext(context.WithValue(r.Context(), remoteAgentKey{}, a)))
			}
			return
		}
		if !linkGuard(w, r) {
			return
		}
		if !s.linkOK(bearer(r)) {
			s.opt.Sleep(failDelay)
			if n := s.fails.Add("x:loopback", s.opt.Now()); n == maxFails {
				logf("agents: %d requests with a wrong token in a minute", n)
			}
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if off(w, r) {
			return
		}
		h(w, r)
	})
}

// agentsOn refuses a route while AI agents are turned off in Settings → Features (PROTOCOL 48.5).
func (s *Server) agentsOn(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.featureOn("agents") {
			writeErr(w, http.StatusForbidden, "module off")
			return
		}
		h(w, r)
	}
}

// linkRate counts a call of kind against limit per minute; false = 429 written.
func (s *Server) linkRate(w http.ResponseWriter, r *http.Request, kind string, limit int) bool {
	// each caller has its own budget: an agent machine can't use up this PC's (PROTOCOL 46)
	return s.rateKey(w, kind+":"+s.callerOf(r).ext, limit)
}

// rateKey counts a call under key against limit per minute; false = 429 written.
func (s *Server) rateKey(w http.ResponseWriter, kind string, limit int) bool {
	now := s.opt.Now()
	x := s.link()
	x.mu.Lock()
	if x.rate == nil {
		x.rate = map[string][]time.Time{}
	}
	hits := slices.DeleteFunc(x.rate[kind], func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	okay := len(hits) < limit
	wait := time.Duration(0)
	if okay {
		hits = append(hits, now)
	} else {
		wait = time.Minute - now.Sub(hits[0])
	}
	x.rate[kind] = hits
	x.mu.Unlock()
	if !okay {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
		writeErr(w, http.StatusTooManyRequests, "too many requests — at most "+strconv.Itoa(limit)+" a minute")
	}
	return okay
}

// ---- connect ------------------------------------------------------------------------------------------------

// pruneLocked drops expired requests. Caller holds x.mu.
func (x *linkState) pruneLocked(now time.Time) {
	x.reqs = slices.DeleteFunc(x.reqs, func(rq *linkRequest) bool { return !now.Before(rq.exp) })
}

// pendingLocked is the request waiting for an answer, if any. Caller holds x.mu.
func (x *linkState) pendingLocked() *linkRequest {
	for _, rq := range x.reqs {
		if rq.state == "pending" {
			return rq
		}
	}
	return nil
}

// linkConnect: POST /api/x/v1/connect (X-Orbit-Extension: 1, any body) → 202 {request, poll, expiresIn}. Only a
// process of the user running Orbit may ask; a new request replaces the one still pending. The body is ignored.
func (s *Server) linkConnect(w http.ResponseWriter, r *http.Request) {
	if !linkGuard(w, r) {
		return
	}
	if r.Header.Get("X-Orbit-Extension") != "1" {
		writeErr(w, http.StatusForbidden, "missing X-Orbit-Extension: 1")
		return
	}
	// Failing closed: when the platform can't tell whose program asks (a Mac whose process scan ran out of time),
	// the request is refused, not shown: the card would offer another user's program the agent tools.
	if same, err := s.peerIsUser(r); !same {
		logf("agents: connect refused: the caller isn't this OS user (%v)", err)
		msg := "only programs of the user running Orbithread can connect"
		if errors.Is(err, platform.ErrUnsupported) {
			msg += "; Orbithread couldn't check this one, try again"
		}
		writeErr(w, http.StatusForbidden, msg)
		return
	}
	now := s.now()
	poll := auth.NewToken()
	rq := &linkRequest{id: config.RandomHex(8), poll: auth.HashToken(poll), at: now, exp: now.Add(linkRequestTTL), state: "pending"}
	x := s.link()
	x.mu.Lock()
	x.connect = slices.DeleteFunc(x.connect, func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	if len(x.connect) >= linkRateConnect {
		x.mu.Unlock()
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, "too many connect requests — try again in a minute")
		return
	}
	x.connect = append(x.connect, now)
	x.pruneLocked(now)
	x.reqs = slices.DeleteFunc(x.reqs, func(o *linkRequest) bool { return o.state == "pending" })
	x.reqs = append(x.reqs, rq)
	for len(x.reqs) > linkMaxRequests { // answered ones nobody collected
		x.reqs = x.reqs[1:]
	}
	x.mu.Unlock()
	logf("agents: Orbithread MCP asks to connect")
	s.ShowCard(platform.IslandCard{ID: linkCard, Kind: "info", Icon: "sparkles", Title: linkName,
		Text: "AI agents want to use Orbithread", Sticky: true, Until: time.Now().Add(linkRequestTTL),
		Buttons: []platform.IslandButton{{ID: "allow", Label: "Allow", Primary: true}, {ID: "deny", Label: "Deny"}}},
		func(button string) {
			switch button {
			case "allow", "deny":
				if err := s.linkAnswer(rq.id, button == "allow"); err != nil {
					logf("agents: connect answer: %v", err)
				}
			}
		})
	s.linkChanged()
	time.AfterFunc(linkRequestTTL+time.Second, s.linkChanged) // the dashboard drops it when it expires
	writeJSON(w, http.StatusAccepted, map[string]any{"request": rq.id, "poll": poll, "expiresIn": int(linkRequestTTL.Seconds())})
}

// linkPoll: GET /api/x/v1/connect/{request} (Bearer <poll>) → 202 pending, 200 allowed + token (once), 403 denied,
// 404 unknown, expired or already collected.
func (s *Server) linkPoll(w http.ResponseWriter, r *http.Request) {
	if !linkGuard(w, r) {
		return
	}
	id := r.PathValue("request")
	h := auth.HashToken(bearer(r))
	x := s.link()
	x.mu.Lock()
	x.pruneLocked(s.now())
	i := slices.IndexFunc(x.reqs, func(rq *linkRequest) bool { return rq.id == id })
	var rq linkRequest
	found := i >= 0 && subtle.ConstantTimeCompare([]byte(x.reqs[i].poll), []byte(h)) == 1
	if found {
		rq = *x.reqs[i]
		if rq.state == "allowed" {
			x.reqs = slices.Delete(x.reqs, i, i+1)
		}
	}
	x.mu.Unlock()
	switch {
	case !found:
		if i >= 0 {
			s.opt.Sleep(failDelay)
		}
		writeErr(w, http.StatusNotFound, "unknown or expired request")
	case rq.state == "allowed":
		writeJSON(w, http.StatusOK, map[string]string{"state": "allowed", "id": linkID, "token": rq.token})
	case rq.state == "denied":
		writeJSON(w, http.StatusForbidden, map[string]string{"state": "denied"})
	default:
		writeJSON(w, http.StatusAccepted, map[string]string{"state": "pending"})
	}
}

// ---- the agents' API ----------------------------------------------------------------------------------------

// questionsMode is AgentPrefs.Questions as the API says it: "auto" or "orbit".
func questionsMode(c config.Config) string {
	if c.Agents.Questions == config.QuestionsOrbit {
		return config.QuestionsOrbit
	}
	return "auto"
}

// linkAgentConfig: GET /api/x/v1/agent/config → {questions: "auto"|"orbit"}. No token: `Orbit mcp` reads it
// before the user allowed anything (its tools/list depends on it), and it says nothing private.
func (s *Server) linkAgentConfig(w http.ResponseWriter, r *http.Request) {
	if !linkGuard(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"questions": questionsMode(s.cfg.Get())})
}

// linkMe: GET /api/x/v1/me → {id, name, questions, orbit: {version, device, name}}.
func (s *Server) linkMe(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get()
	writeJSON(w, http.StatusOK, map[string]any{"id": linkID, "name": linkName, "questions": questionsMode(cfg),
		"orbit": map[string]string{"version": s.opt.Version, "device": cfg.ID, "name": cfg.Name}})
}

var linkNotifRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// linkNotify: POST /api/x/v1/notify {title, body?, id?, devices?, agent?} → a system notification and an entry in
// the list; devices "all" also sends an Orbit alert to every paired phone and to the computer in use, and the
// notification shows here only when this is that computer (computers.go). In the agents' quiet time, or
// when the agent is muted, only the entry in the list: the answer says "quiet" (agentquiet.go).
func (s *Server) linkNotify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Agent   string     `json:"agent"` // the agent, as its messages name it (for muting)
		Title   string     `json:"title"`
		Body    string     `json:"body"`
		ID      string     `json:"id"`
		Devices string     `json:"devices"`
		Open    *AgentOpen `json:"open"` // the agent's chat to go back to (PROTOCOL 42.6), ids only
	}
	if !decode(w, r, &in) {
		return
	}
	title, body := platform.CleanDisplay(in.Title, 80), platform.CleanDisplay(in.Body, 300)
	switch {
	case title == "":
		writeErr(w, http.StatusBadRequest, "title is required")
		return
	case in.ID != "" && !linkNotifRe.MatchString(in.ID):
		writeErr(w, http.StatusBadRequest, "id must be 1–64 characters of A–Z, a–z, 0–9, _ . : -")
		return
	case in.Devices != "" && in.Devices != "here" && in.Devices != "all":
		writeErr(w, http.StatusBadRequest, `devices must be "here" or "all"`)
		return
	}
	if !s.linkRate(w, r, "notify", linkRateNotify) {
		return
	}
	caller := s.callerOf(r)
	nid := in.ID
	if nid == "" {
		nid = config.RandomHex(6)
	}
	agent := cleanText(in.Agent, 60)
	name := cmpOrStr(agent, caller.name)
	open := agentOpenOf(in.Open, name)
	it := s.addFeed(model.Msg{From: "x:" + caller.ext, FromName: name, Time: s.now()},
		model.NotificationBody{Key: nid, App: name, Title: title, Text: body})
	s.events.PublishLocal("notify", it)
	hushed, _, until := s.agentHush(agent, caller.name, s.opt.Now())
	dnd := s.dndOn()
	route := agentRoute{here: true}
	if in.Devices == "all" && !hushed {
		route = s.agentRouteNow()
	}
	show := func() {
		if !dnd { // quiet during Do Not Disturb (dnd.go)
			s.notify(platform.Note{Device: name, Title: title, Text: body, Args: platform.ToastPrefix + "x:" + caller.ext + ":" + nid,
				Buttons: openRefButtons(open)})
		}
	}
	if !hushed && route.here {
		show()
	}
	if in.Devices == "all" && !hushed { // phones and the computer in use show it as "<this PC>: <agent>: <title>"
		s.sendToComputer(s.newMsg(model.MsgAlert, model.MsgToAll, model.AlertBody{Title: agentAlertTitle(name, title), Text: body,
			DeviceID: s.cfg.ID(), Kind: model.AlertApp, App: name, Open: open}), route, nil, show) // an app-like notification: "In Orbit only" applies (PROTOCOL 33)
	}
	s.okQuiet(w, hushed, until, dnd)
}

// agentAlertTitle names the agent in front of title, like the toast here, unless title already starts with it.
func agentAlertTitle(name, title string) string {
	if name == "" || len(title) >= len(name) && strings.EqualFold(title[:len(name)], name) {
		return title
	}
	return name + ": " + title
}

// linkToast handles "orbit:x:…" toast clicks (an agent's notification): the notification centre opens. false = not
// ours.
func (s *Server) linkToast(rest string) bool {
	if _, isX := strings.CutPrefix(rest, "x:"); !isX {
		return false
	}
	s.want(IntentNotifs)
	if s.opt.OnShow != nil {
		s.opt.OnShow()
	}
	return true
}

// linkPutCard: PUT /api/x/v1/island/{card} {title, text?, icon?, accent?, ttl?, agent?}. Hushed like linkNotify: no
// card, and the answer says "quiet".
func (s *Server) linkPutCard(w http.ResponseWriter, r *http.Request) {
	card := r.PathValue("card")
	var in struct {
		Agent  string `json:"agent"`
		Title  string `json:"title"`
		Text   string `json:"text"`
		Icon   string `json:"icon"`
		Accent string `json:"accent"`
		TTL    *int   `json:"ttl"`
	}
	if !linkCardRe.MatchString(card) {
		writeErr(w, http.StatusBadRequest, "card must be 1–40 characters of A–Z, a–z, 0–9, _ -")
		return
	}
	if !decode(w, r, &in) {
		return
	}
	title := platform.CleanDisplay(in.Title, 60)
	ttl := 600
	if in.TTL != nil {
		ttl = *in.TTL
	}
	switch {
	case title == "":
		writeErr(w, http.StatusBadRequest, "title is required")
		return
	case in.Accent != "" && in.Accent != "live" && in.Accent != "warn" && in.Accent != "bad":
		writeErr(w, http.StatusBadRequest, `accent must be "", "live", "warn" or "bad"`)
		return
	case ttl < 5 || ttl > 86400:
		writeErr(w, http.StatusBadRequest, "ttl must be 5–86400 seconds")
		return
	}
	if !s.linkRate(w, r, "island", linkRateIsland) {
		return
	}
	ext := s.callerOf(r).ext // each caller's cards are its own: "x:<ext>:<card>"
	if hushed, _, until := s.agentHush(cleanText(in.Agent, 60), s.callerOf(r).name, s.opt.Now()); hushed {
		s.okQuiet(w, true, until)
		return
	}
	icon := "sparkles"
	if iconNameRe.MatchString(in.Icon) {
		icon = in.Icon
	}
	until := time.Now().Add(time.Duration(ttl) * time.Second) // the island's clock
	c := platform.IslandCard{ID: linkCardID(ext, card), Kind: "info", Icon: icon, Title: title,
		Text: platform.CleanDisplay(in.Text, 120), Accent: in.Accent, Until: until}
	x := s.link()
	var drop []string
	x.mu.Lock()
	now := time.Now()
	x.cards = slices.DeleteFunc(x.cards, func(o linkCardRef) bool { return o.ext == ext && o.name == card || !now.Before(o.until) })
	x.cards = append(x.cards, linkCardRef{ext: ext, name: card, until: until})
	for mine := cardsOf(x.cards, ext); len(mine) > linkMaxCards; mine = mine[1:] { // the caller's oldest goes
		drop = append(drop, mine[0].name)
		x.cards = slices.DeleteFunc(x.cards, func(o linkCardRef) bool { return o.ext == ext && o.name == mine[0].name })
	}
	x.mu.Unlock()
	for _, d := range drop {
		s.HideCard(linkCardID(ext, d))
	}
	s.ShowCard(c, func(string) {
		x.mu.Lock()
		x.cards = slices.DeleteFunc(x.cards, func(o linkCardRef) bool { return o.ext == ext && o.name == card })
		x.mu.Unlock()
	})
	ok(w)
}

var iconNameRe = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

func linkCardID(ext, card string) string { return "x:" + ext + ":" + card }

// cardsOf is ext's cards, oldest first.
func cardsOf(cards []linkCardRef, ext string) []linkCardRef {
	var out []linkCardRef
	for _, c := range cards {
		if c.ext == ext {
			out = append(out, c)
		}
	}
	return out
}

// linkDeleteCard: DELETE /api/x/v1/island/{card}.
func (s *Server) linkDeleteCard(w http.ResponseWriter, r *http.Request) {
	card := r.PathValue("card")
	if !linkCardRe.MatchString(card) {
		writeErr(w, http.StatusBadRequest, "card must be 1–40 characters of A–Z, a–z, 0–9, _ -")
		return
	}
	ext := s.callerOf(r).ext
	x := s.link()
	x.mu.Lock()
	x.cards = slices.DeleteFunc(x.cards, func(o linkCardRef) bool { return o.ext == ext && o.name == card })
	x.mu.Unlock()
	s.HideCard(linkCardID(ext, card))
	ok(w)
}

// linkClearCards hides one caller's island cards (Revoke: linkID; a removed agent machine: its id).
func (s *Server) linkClearCards(ext string) {
	x := s.link()
	x.mu.Lock()
	cards := cardsOf(x.cards, ext)
	x.cards = slices.DeleteFunc(x.cards, func(o linkCardRef) bool { return o.ext == ext })
	x.mu.Unlock()
	for _, c := range cards {
		s.HideCard(linkCardID(ext, c.name))
	}
}

// ---- endpoint.json --------------------------------------------------------------------------------------------

// linkStart runs at Server.Start: <ConfigDir>/endpoint.json {url, version, pid} tells `Orbit mcp` where Orbit listens.
func (s *Server) linkStart() {
	if s.opt.Demo || testing.Testing() {
		return
	}
	b, _ := json.Marshal(map[string]any{"url": "http://127.0.0.1:" + strconv.Itoa(s.opt.Port), "version": s.opt.Version,
		"pid": os.Getpid()})
	if err := config.WriteAtomic(filepath.Join(platform.ConfigDir(), "endpoint.json"), append(b, '\n')); err != nil {
		logf("agents: endpoint.json: %v", err)
	}
}

// linkStop runs at Shutdown. endpoint.json says "Orbit listens here": once it doesn't, a client must not send its
// token to that port.
func (s *Server) linkStop() {
	if !s.opt.Demo && !testing.Testing() {
		os.Remove(filepath.Join(platform.ConfigDir(), "endpoint.json"))
	}
}
