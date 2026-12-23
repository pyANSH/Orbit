// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/platform"
)

// Agents on other machines (PROTOCOL 46). `orbit mcp --remote <pc>` and `orbit hook --remote <pc>` run on a server,
// cloud VM, second laptop or Raspberry Pi of the same tailnet, without an Orbit app there, and reach the user
// through this PC. A request is served when both hold:
//   - the Tailscale gate accepted the address (Handler: the owner's own untagged node, or a trusted tag, never a
//     node shared in), like any device's request;
//   - its bearer is the agent token of a machine paired here, from the very Tailscale node it was paired from.
// The token is agent-only: it opens the agent routes of /api/x/v1 (raRoute, the same routes Orbit's MCP connection on
// this PC uses, agentlink.go) and nothing else. Every device route
// takes device tokens only (authenticate), and the dashboard routes the local session only, so it is refused there.
// What the agent may do on top of messages is per machine: ring the phones (call_me), and Orbit Notes.

const (
	raTokenPrefix = "orba_"
	raCodeTTL     = 10 * time.Minute
	raSeenSave    = 10 * time.Minute // LastUsed is written to config at most this often (the list shows the live value)
)

// raState is the pending pairing code and when each machine was last used (since start).
type raState struct {
	mu   sync.Mutex
	code *raCode
	seen map[string]time.Time
}

// raCode is the one active "Add an agent on another machine" code; it carries the switches chosen with it.
type raCode struct {
	code        string
	exp         time.Time
	ring, notes bool
	tries       int            // wrong codes, all sources
	by          map[string]int // wrong codes per source address
}

// raRoutes are the /api/x/v1 routes an agent on another machine may use (besides the vault, raRoute). Not: connect,
// the agent config (kept for older `Orbit mcp` builds on this PC), the desk benchmark.
var raRoutes = map[string]bool{
	"GET /api/x/v1/me":                         true,
	"POST /api/x/v1/notify":                    true,
	"PUT /api/x/v1/island/{card}":              true,
	"DELETE /api/x/v1/island/{card}":           true,
	"POST /api/x/v1/agent/messages":            true,
	"GET /api/x/v1/agent/messages/{id}":        true,
	"POST /api/x/v1/agent/messages/{id}/call":  true,
	"POST /api/x/v1/agent/messages/{id}/close": true,
	"POST /api/x/v1/agent/hook":                true,
	"GET /api/x/v1/presence":                   true,
}

// raRoute reports whether the mux pattern a request matched is open to agents on other machines. The vault routes
// still need the machine's Notes switch (their own permission check).
func raRoute(pattern string) bool {
	return raRoutes[pattern] || raVault(pattern)
}

// raVault: the pattern is one of the vault routes (Orbit Notes).
func raVault(pattern string) bool {
	_, path, _ := strings.Cut(pattern, " ")
	return path == "/api/x/v1/vault" || strings.HasPrefix(path, "/api/x/v1/vault/")
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		m, local := s.mux, s.localOnly
		m.Handle("GET /api/agents/remote", local(s.raList))
		m.Handle("POST /api/agents/remote/code", local(s.raPostCode))
		m.Handle("DELETE /api/agents/remote/code", local(s.raDeleteCode))
		m.Handle("PATCH /api/agents/remote/{id}", local(s.raPatch))
		m.Handle("DELETE /api/agents/remote/{id}", local(s.raDelete))
		m.HandleFunc("POST /api/x/v1/remote/pair", s.raPair)
	})
}

// ---- requests from an agent machine -----------------------------------------------------------------------

// raByToken finds the paired machine holding tok (every record compared, in constant time per record).
func raByToken(c config.Config, tok string) (config.RemoteAgent, bool) {
	rest, ok := strings.CutPrefix(tok, raTokenPrefix)
	if !ok || len(rest) != 43 || !validToken(rest) {
		return config.RemoteAgent{}, false
	}
	h := []byte(auth.HashToken(tok))
	var found config.RemoteAgent
	ok = false
	for _, a := range c.RemoteAgents {
		if subtle.ConstantTimeCompare(h, []byte(a.TokenHash)) == 1 {
			found, ok = a, true
		}
	}
	return found, ok
}

// raAuth authenticates a /api/x/v1 request that didn't come from this PC: Tailscale only (the gate attached the
// WhoIs identity), an agent token pinned to that node, a route agents may use, Notes switched on for the vault. It
// writes the refusal itself.
func (s *Server) raAuth(w http.ResponseWriter, r *http.Request) (config.RemoteAgent, bool) {
	id, ip := identityOf(r), netip.Addr{}
	if a, ok := remoteIP(r); ok {
		ip = a
	}
	if viaOf(r) != "" || id == nil || s.opt.Demo { // the home network, Bluetooth: phones and PCs only
		forbid(w)
		return config.RemoteAgent{}, false
	}
	if fromBrowser(r) {
		writeErr(w, http.StatusForbidden, "this API can't be used from a web page")
		return config.RemoteAgent{}, false
	}
	key, now := "ra "+ip.String(), s.opt.Now()
	if s.fails.Count(key, now) >= maxFails {
		writeErr(w, http.StatusTooManyRequests, "too many failed attempts — try again in a minute")
		return config.RemoteAgent{}, false
	}
	a, found := raByToken(s.cfg.Get(), bearer(r))
	if !found || a.NodeID != id.NodeID {
		s.opt.Sleep(failDelay)
		if n := s.fails.Add(key, now); n == maxFails {
			logf("agents: %d requests with a wrong agent token from %s (%s) in a minute", n, id.Name, ip)
			s.notify(platform.Note{Security: true, Title: "Orbithread blocked " + nonEmpty(id.Name, ip.String()),
				Text: "It tried to reach Orbithread with a wrong or removed agent token 10 times in a minute."})
		}
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return config.RemoteAgent{}, false
	}
	switch {
	case !raRoute(r.Pattern):
		writeErr(w, http.StatusForbidden, "not available to agents on other machines")
		return config.RemoteAgent{}, false
	case raVault(r.Pattern) && !a.Notes:
		writeErr(w, http.StatusForbidden, "notes not granted: switch on Notes for "+a.Name+" in Orbithread (Settings → AI agents → Agents on other machines)")
		return config.RemoteAgent{}, false
	}
	s.raTouch(a, ip)
	return a, true
}

// raTouch remembers when a machine was last used, and its address when it moved.
func (s *Server) raTouch(a config.RemoteAgent, ip netip.Addr) {
	now := s.opt.Now().UTC()
	s.ra.mu.Lock()
	if s.ra.seen == nil {
		s.ra.seen = map[string]time.Time{}
	}
	if _, still := s.cfg.Get().RemoteAgent(a.ID); still { // removed meanwhile (raDelete): never brought back
		s.ra.seen[a.ID] = now
	}
	s.ra.mu.Unlock()
	host := ip.String()
	if now.Sub(a.LastUsed) < raSeenSave && a.Host == host {
		return
	}
	s.cfg.Update(func(c *config.Config) error {
		for i := range c.RemoteAgents {
			if c.RemoteAgents[i].ID == a.ID {
				c.RemoteAgents[i].LastUsed, c.RemoteAgents[i].Host = now, host
			}
		}
		return nil
	})
}

// agentCaller is who called the agent API: Orbit's MCP connection on this PC (agentlink.go), or an agent machine.
type agentCaller struct {
	ext    string // AgentMsg.Ext: linkID, or the machine's id
	name   string // what muting and the toasts name: linkName, or the machine's name
	device string // the machine the agent runs on
	ring   bool   // may ring the phones
}

type remoteAgentKey struct{}

// callerOf is the request's caller (linkAuth attached the agent machine, if it was one).
func (s *Server) callerOf(r *http.Request) agentCaller {
	if a, ok := r.Context().Value(remoteAgentKey{}).(config.RemoteAgent); ok {
		return agentCaller{ext: a.ID, name: a.Name, device: a.Name, ring: a.Ring}
	}
	return agentCaller{ext: linkID, name: linkName, device: s.cfg.Get().Name, ring: true}
}

// noRing refuses a call from an agent machine whose "May ring my phone" is off; true = refused (403 written).
func (c agentCaller) noRing(w http.ResponseWriter) bool {
	if c.ring {
		return false
	}
	writeErr(w, http.StatusForbidden, "permission \"call\" not granted: "+c.name+" may not ring the phones (Settings → AI agents → Agents on other machines)")
	return true
}

// agentExtName is the name muting knows the caller ext by: "Orbit MCP", or the agent machine's name. "" for none.
func (s *Server) agentExtName(ext string) string {
	if ext == linkID {
		return linkName
	}
	if a, ok := s.cfg.Get().RemoteAgent(ext); ok {
		return a.Name
	}
	return ""
}

// agentExt: ext is a caller of the agent API (Orbit MCP here, or an agent machine's id).
func agentExt(ext string) bool { return ext == linkID || config.ValidRemoteAgentID(ext) }

// raMaxAsks caps the permission questions one agent machine may have open at once (hookMaxAsks caps them all).
const raMaxAsks = 3

// raGone fires when the agent machine ext is removed while a request of it waits (a long poll); never for this PC's
// own MCP connection. It checks every raGoneEvery until ctx ends.
func (s *Server) raGone(ctx context.Context, ext string) <-chan struct{} {
	if !config.ValidRemoteAgentID(ext) {
		return nil
	}
	gone := make(chan struct{})
	go func() {
		t := time.NewTicker(raGoneEvery)
		defer t.Stop()
		for {
			if _, ok := s.cfg.Get().RemoteAgent(ext); !ok {
				close(gone)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return gone
}

// raGoneEvery is how often a waiting request of an agent machine checks that the machine is still paired.
var raGoneEvery = time.Second

// ---- pairing ----------------------------------------------------------------------------------------------

var errTooManyAgents = errors.New("too many agent machines: remove one first")

// raPair: POST /api/x/v1/remote/pair {code, name} from the agent machine (`orbit agent-pair`), over Tailscale →
// {token, id, name, pc, ring, notes}. The token is shown once; config keeps its hash and the WhoIs node.
func (s *Server) raPair(w http.ResponseWriter, r *http.Request) {
	ip, _ := remoteIP(r)
	id := identityOf(r)
	switch {
	case viaOf(r) != "":
		writeErr(w, http.StatusForbidden, "agent machines pair over Tailscale")
		return
	case ip.IsLoopback() || id == nil || s.opt.Demo:
		writeErr(w, http.StatusForbidden, "pair from the agent's machine")
		return
	case fromBrowser(r):
		writeErr(w, http.StatusForbidden, "this API can't be used from a web page")
		return
	}
	now := s.opt.Now()
	if !s.pairHits.Allow("ra "+ip.String(), pairPerMin, now) {
		writeErr(w, http.StatusTooManyRequests, "too many pairing attempts — try again in a minute")
		return
	}
	var in struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	c, ok := s.raUseCode(in.Code, ip.String())
	if !ok {
		writeErr(w, http.StatusForbidden, "wrong or expired code — show a new one in Orbithread on the PC")
		return
	}
	name := cmpOrStr(platform.CleanDisplay(strings.TrimSuffix(id.Name, "."), 64), platform.CleanDisplay(in.Name, 64))
	tok := raTokenPrefix + auth.NewToken()
	a := config.RemoteAgent{ID: "ra-" + config.RandomHex(6), Name: cmpOrStr(name, "Agent machine"), NodeID: id.NodeID,
		TokenHash: auth.HashToken(tok), Ring: c.ring, Notes: c.notes, AddedAt: now.UTC(), LastUsed: now.UTC(),
		Host: ip.String()}
	_, err := s.cfg.Update(func(cfg *config.Config) error {
		// The same machine pairing again gets a new token: the old one stops working.
		cfg.RemoteAgents = slices.DeleteFunc(cfg.RemoteAgents, func(o config.RemoteAgent) bool { return o.NodeID == a.NodeID })
		if len(cfg.RemoteAgents) >= config.MaxRemoteAgents {
			return errTooManyAgents
		}
		cfg.RemoteAgents = append(cfg.RemoteAgents, a)
		return nil
	})
	if errors.Is(err, errTooManyAgents) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, "couldn't save: "+err.Error())
		return
	}
	logf("agents: %s paired as an agent machine (%s, %s)", a.Name, a.ID, ip)
	s.notify(platform.Note{Title: "Agent machine paired", Text: a.Name + " can reach you through Orbithread now. " +
		"Remove it in Settings → AI agents → Agents on other machines."})
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "id": a.ID, "name": a.Name, "pc": s.cfg.Get().Name,
		"ring": a.Ring, "notes": a.Notes})
}

// raUseCode consumes the active code if typed matches it; wrong guesses count like the device pairing code's
// (useCode): codeTries per source address, codeTriesAll in total burn it.
func (s *Server) raUseCode(typed, src string) (raCode, bool) {
	typed = auth.NormalizeCode(typed)
	now := s.opt.Now()
	s.ra.mu.Lock()
	defer s.ra.mu.Unlock()
	c := s.ra.code
	if c == nil || now.After(c.exp) {
		s.ra.code = nil
		return raCode{}, false
	}
	if c.by[src] >= codeTries {
		return raCode{}, false
	}
	if len(typed) == auth.CodeLen && subtle.ConstantTimeCompare([]byte(typed), []byte(c.code)) == 1 {
		s.ra.code = nil // single use
		return *c, true
	}
	c.by[src]++
	if c.tries++; c.tries >= codeTriesAll {
		s.ra.code = nil
	}
	return raCode{}, false
}

// ---- the dashboard (this PC only) -------------------------------------------------------------------------

type raView struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Host     string     `json:"host,omitempty"`
	Ring     bool       `json:"ring"`
	Notes    bool       `json:"notes"`
	AddedAt  time.Time  `json:"addedAt"`
	LastUsed *time.Time `json:"lastUsed,omitempty"`
}

type raCodeView struct {
	Code      string    `json:"code"`
	Display   string    `json:"display"`
	Command   string    `json:"command"`
	ExpiresAt time.Time `json:"expiresAt"`
	Ring      bool      `json:"ring"`
	Notes     bool      `json:"notes"`
}

// raPCHost is how an agent machine names this PC: its MagicDNS name, else its Tailscale address, with the port when
// it isn't the default one. "" while Tailscale isn't connected.
func (s *Server) raPCHost() string {
	if s.reg == nil {
		return ""
	}
	ip, dns := s.reg.TailscaleSelf()
	host := cmpOrStr(strings.TrimSuffix(dns, "."), ip)
	if host != "" && s.opt.Port != 0 && s.opt.Port != model.DefaultPort {
		host += ":" + strconv.Itoa(s.opt.Port)
	}
	return host
}

func (s *Server) raCodeView(c *raCode, host string) *raCodeView {
	if c == nil || s.opt.Now().After(c.exp) {
		return nil
	}
	d := c.code[:4] + "-" + c.code[4:]
	return &raCodeView{Code: c.code, Display: d, Command: "orbit agent-pair " + host + " " + d, ExpiresAt: c.exp.UTC(),
		Ring: c.ring, Notes: c.notes}
}

// raList: GET /api/agents/remote → {agents, code (the pending one, or null), host, max}.
func (s *Server) raList(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get()
	host := s.raPCHost()
	s.ra.mu.Lock()
	code := s.raCodeView(s.ra.code, host)
	seen := make(map[string]time.Time, len(s.ra.seen))
	for k, v := range s.ra.seen {
		seen[k] = v
	}
	s.ra.mu.Unlock()
	out := make([]raView, 0, len(cfg.RemoteAgents))
	for _, a := range cfg.RemoteAgents {
		v := raView{ID: a.ID, Name: a.Name, Host: a.Host, Ring: a.Ring, Notes: a.Notes, AddedAt: a.AddedAt}
		last := a.LastUsed
		if t, ok := seen[a.ID]; ok && t.After(last) {
			last = t
		}
		if !last.IsZero() {
			v.LastUsed = &last
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": out, "code": code, "host": host, "max": config.MaxRemoteAgents})
}

// raPostCode: POST /api/agents/remote/code {ring, notes} → a one-time code (10 minutes) and the command to type on
// the agent machine. A new code replaces the previous one.
func (s *Server) raPostCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Ring  bool `json:"ring"`
		Notes bool `json:"notes"`
	}
	if !decode(w, r, &in) {
		return
	}
	host := s.raPCHost()
	if host == "" {
		writeErr(w, http.StatusServiceUnavailable, "Needs Tailscale: agent machines reach this PC through Tailscale. Turn on Away from home in Settings → Connections.")
		return
	}
	if len(s.cfg.Get().RemoteAgents) >= config.MaxRemoteAgents {
		writeErr(w, http.StatusConflict, errTooManyAgents.Error())
		return
	}
	c := &raCode{code: auth.NewCode(), exp: s.opt.Now().Add(raCodeTTL), ring: in.Ring, notes: in.Notes, by: map[string]int{}}
	s.ra.mu.Lock()
	s.ra.code = c
	s.ra.mu.Unlock()
	writeJSON(w, http.StatusOK, s.raCodeView(c, host))
}

// raDeleteCode: DELETE /api/agents/remote/code — the user closed it.
func (s *Server) raDeleteCode(w http.ResponseWriter, r *http.Request) {
	s.ra.mu.Lock()
	s.ra.code = nil
	s.ra.mu.Unlock()
	ok(w)
}

// raPatch: PATCH /api/agents/remote/{id} {ring?, notes?, name?} → the machine.
func (s *Server) raPatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Ring  *bool   `json:"ring"`
		Notes *bool   `json:"notes"`
		Name  *string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Name != nil && platform.CleanDisplay(*in.Name, 64) == "" {
		writeErr(w, http.StatusBadRequest, "name must be 1–64 characters")
		return
	}
	var out config.RemoteAgent
	found := false
	_, err := s.cfg.Update(func(c *config.Config) error {
		for i := range c.RemoteAgents {
			a := &c.RemoteAgents[i]
			if a.ID != id {
				continue
			}
			setBool(&a.Ring, in.Ring)
			setBool(&a.Notes, in.Notes)
			if in.Name != nil {
				a.Name = platform.CleanDisplay(*in.Name, 64)
			}
			out, found = *a, true
		}
		return nil
	})
	switch {
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "couldn't save: "+err.Error())
	case !found:
		writeErr(w, http.StatusNotFound, "no such agent machine")
	default:
		writeJSON(w, http.StatusOK, raView{ID: out.ID, Name: out.Name, Host: out.Host, Ring: out.Ring, Notes: out.Notes,
			AddedAt: out.AddedAt})
	}
}

// raDelete: DELETE /api/agents/remote/{id} — revoke: its token stops working at once.
func (s *Server) raDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var gone config.RemoteAgent
	_, err := s.cfg.Update(func(c *config.Config) error {
		c.RemoteAgents = slices.DeleteFunc(c.RemoteAgents, func(a config.RemoteAgent) bool {
			if a.ID == id {
				gone = a
				return true
			}
			return false
		})
		return nil
	})
	switch {
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "couldn't save: "+err.Error())
		return
	case gone.ID == "":
		writeErr(w, http.StatusNotFound, "no such agent machine")
		return
	}
	s.ra.mu.Lock()
	delete(s.ra.seen, id)
	s.ra.mu.Unlock()
	// What it left open ends now: its questions expire (a waiting hook gets no decision, its agent asks in the
	// terminal), its island cards go.
	var open []string
	s.amsg.mu.Lock()
	for _, m := range s.agentLocked().list {
		if m.Ext == id && m.State == "open" {
			open = append(open, m.ID)
		}
	}
	s.amsg.mu.Unlock()
	for _, mid := range open {
		s.agentClose(mid, id)
	}
	s.linkClearCards(id)
	logf("agents: %s removed (%s)", gone.Name, gone.ID)
	ok(w)
}

// hookExt is the caller ext a hook session key ("<ext>:<session>") belongs to.
func hookExt(key string) string { ext, _, _ := strings.Cut(key, ":"); return ext }

// hookDevice is the machine a hook session runs on: this PC, or the agent machine.
func (s *Server) hookDevice(key string) string {
	if a, ok := s.cfg.Get().RemoteAgent(hookExt(key)); ok {
		return a.Name
	}
	return s.cfg.Get().Name
}
