// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"orbit/internal/codingmode"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Coding mode's other ways in (PROTOCOL 53): the agents' processes (hooks and Orbit mcp send their parent's pid;
// on Windows the loopback connection says who really called), the MCP tools' routes (/api/x/v1/coding/*: status,
// pause, resume, hogs, kill), the CPU settings with admin rights (one card, then UAC), the tray items, the island
// shortcut and `Orbit.exe coding …` over the named pipe.

const (
	codingKillWait   = 10 * time.Minute // how long the user has to answer "<agent> wants to end node.exe"
	codingKillKeep   = time.Hour        // a finished kill request stays readable this long
	codingKillRate   = 20               // kill_process calls a minute
	codingKillAnswer = "Kill"
	codingKillNo     = "Don't kill"
)

// errCodingOff: the feature is off (or this OS has none).
var errCodingOff = errors.New("Coding mode is off in Settings → Features")

// codingPeerPID is the process at the other end of a loopback request (Windows; elsewhere an error). Tests replace it.
var codingPeerPID = func(r *http.Request) (int, error) {
	la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return 0, errors.New("no connection")
	}
	server, err := netip.ParseAddrPort(la.String())
	if err != nil {
		return 0, err
	}
	client, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return 0, err
	}
	return platform.LoopbackPeerPID(client, server)
}

// codingProcs is this session's process list by pid (nil when this PC can't list them).
func (s *Server) codingProcs() map[int]codingmode.Proc {
	p := s.coding().eng.Procs
	if p.List == nil {
		return nil
	}
	list, err := p.List()
	if err != nil {
		return nil
	}
	out := make(map[int]codingmode.Proc, len(list))
	for _, x := range list {
		out[x.PID] = x
	}
	return out
}

// codingCallerParent is the parent of the process that made this loopback request (verified: from the connection,
// not from anything the request says): the agent that started `Orbit mcp` or `Orbit hook`.
func (s *Server) codingCallerParent(r *http.Request, procs map[int]codingmode.Proc) (int, bool) {
	if !onThisPC(r) || procs == nil {
		return 0, false
	}
	peer, err := codingPeerPID(r)
	if err != nil || peer <= 0 {
		return 0, false
	}
	p, ok := procs[peer]
	if !ok || p.PPID <= 0 {
		return 0, false
	}
	return p.PPID, true
}

// codingRemote: the request came from an agent machine (PROTOCOL 46): its pids mean nothing here.
func codingRemote(r *http.Request) bool {
	_, ok := r.Context().Value(remoteAgentKey{}).(config.RemoteAgent)
	return ok
}

// hookAgentPID is the agent's pid a hook event or Orbit mcp's session reports, kept on the session for the orphan
// rule: the verified parent where Windows tells it, else what the caller sent. 0 while Coding mode is off, and for
// agent machines.
func (s *Server) hookAgentPID(r *http.Request, sent int) int {
	if codingRemote(r) || !onThisPC(r) || !s.featureOn("coding") {
		return 0
	}
	if pid, ok := s.codingCallerParent(r, s.codingProcs()); ok {
		return pid
	}
	return max(sent, 0)
}

// codingAgentPIDs are the live agent sessions' processes (not finished; stale ones are pruned): the orphan rule.
func (s *Server) codingAgentPIDs() []int {
	l := &s.amsg.live
	l.mu.Lock()
	defer l.mu.Unlock()
	s.hookPruneLocked(s.now())
	var out []int
	for _, x := range l.sessions {
		if x.PID > 0 && x.State != "done" && !slices.Contains(out, x.PID) {
			out = append(out, x.PID)
		}
	}
	return out
}

// ---- admin rights for the CPU settings ----------------------------------------------------------------------

// codingAdminAsk: Windows refused the CPU boost or maximum without admin rights. Once while the mode is on (and
// while profile.elevate is "ask"), a card asks; Allow once shows UAC and writes them, No remembers "never".
func (s *Server) codingAdminAsk(cfg codingmode.Config) {
	cs := s.coding()
	if !cs.eng.NeedsAdmin() || cfg.Profile.Elevate != codingmode.ElevateAsk || codingmode.ElevateProcessorSettings == nil {
		return
	}
	cs.mu.Lock()
	asked := cs.adminAsked
	cs.adminAsked = true
	cs.mu.Unlock()
	if asked {
		return
	}
	s.ShowCard(platform.IslandCard{ID: codingAdminCard, Kind: "alert", Accent: "warn", Icon: "leaf", Title: "Coding mode",
		Text: "Windows needs admin rights to cap the CPU on this PC. Allow once?", Sticky: true, Until: time.Now().Add(30 * time.Minute),
		Buttons: []platform.IslandButton{{ID: "allow", Label: "Allow once", Primary: true}, {ID: "never", Label: "No"}}},
		func(b string) {
			switch b {
			case "allow":
				go s.codingElevate()
			case "never":
				s.cfg.Update(func(c *config.Config) error { c.CodingMode.Profile.Elevate = codingmode.ElevateNever; return nil })
				s.codingLog("admin", "No admin rights for the CPU settings: they are skipped from now on (Settings → Coding mode)", nil, nil)
			}
		})
}

// codingElevate writes the CPU settings through UAC (the user allowed it on the card).
func (s *Server) codingElevate() {
	s.HideCard(codingAdminCard)
	steps, err := s.coding().eng.Elevate(s.cfg.Get().CodingMode)
	switch {
	case errors.Is(err, platform.ErrCodingAdminDeclined):
		s.codingLog("admin", "The admin rights prompt was declined: the CPU settings stay as they were", steps, nil)
	case err != nil:
		s.codingLog("admin", "Couldn't change the CPU settings with admin rights: "+err.Error(), steps, nil)
	default:
		s.codingLog("admin", "CPU settings changed with admin rights", steps, nil)
	}
	s.devicesChanged() // Status.codingMode.needsAdmin
}

// codingAdminDone: the mode ended; the next time it comes on may ask again.
func (s *Server) codingAdminDone() {
	cs := s.coding()
	cs.mu.Lock()
	cs.adminAsked = false
	cs.mu.Unlock()
	s.HideCard(codingAdminCard)
}

// ---- tray, island shortcut, CLI ----------------------------------------------------------------------------

// OnCodingTray tells f whether the tray's "Coding mode" items show (the feature is on) and whether the mode is on,
// whenever that changes.
func (s *Server) OnCodingTray(f func(shown, on bool)) {
	cs := s.coding()
	cs.mu.Lock()
	cs.tray, cs.traySent = f, false
	cs.mu.Unlock()
}

func (s *Server) codingTray(shown, on bool) {
	cs := s.coding()
	cs.mu.Lock()
	f, have := cs.tray, [2]bool{shown, shown && on}
	if f == nil || cs.traySent && cs.trayHave == have {
		cs.mu.Unlock()
		return
	}
	cs.trayHave, cs.traySent = have, true
	cs.mu.Unlock()
	f(have[0], have[1])
}

// codingAvailable: Coding mode can be switched here (the feature is on, on Windows or a Mac).
func (s *Server) codingAvailable() error {
	if !s.featureOn("coding") || goos == "linux" {
		return errCodingOff
	}
	return nil
}

// ToggleCoding turns Coding mode off when it is on, else on with no end (tray, island shortcut).
func (s *Server) ToggleCoding() error {
	if err := s.codingAvailable(); err != nil {
		return err
	}
	return s.setCodingManual(!s.coding().eng.Running(), 0, "")
}

// CodingFor turns Coding mode on for minutes (the tray's "Coding mode for 2 hours").
func (s *Server) CodingFor(minutes int) error {
	if err := s.codingAvailable(); err != nil {
		return err
	}
	return s.setCodingManual(true, minutes, "")
}

// CodingCommand runs `Orbit.exe coding on [--for …|--until HH:MM] | off | status | dry-run` in the running Orbit
// and returns what to print.
func (s *Server) CodingCommand(verb string, minutes int, until string) (string, error) {
	if err := s.codingAvailable(); err != nil {
		return "", err
	}
	cs := s.coding()
	switch verb {
	case "on", "off":
		if err := s.setCodingManual(verb == "on", minutes, until); err != nil {
			return "", err
		}
		return s.codingStatusText(cs.eng.LastSteps()), nil
	case "status":
		return s.codingStatusText(cs.eng.LastSteps()), nil
	case "dry-run":
		var b strings.Builder
		b.WriteString("Turning Coding mode on would make these changes (nothing was changed):\n")
		writeSteps(&b, cs.eng.Plan(s.cfg.Get().CodingMode))
		return b.String(), nil
	}
	return "", errors.New("unknown command")
}

func (s *Server) codingStatusText(steps []codingmode.Step) string {
	cs := s.coding()
	st := s.codingStatus()
	cs.mu.Lock()
	reason := cs.dec.Reason
	cs.mu.Unlock()
	var b strings.Builder
	now := s.opt.Now()
	line := "Coding mode: off"
	if st.On {
		line = "Coding mode: on (" + cmpOrStr(st.Source, "manual")
		if t, err := time.Parse(time.RFC3339, st.Until); err == nil {
			line += ", until " + untilText(t, now)
		}
		line += ")"
	}
	b.WriteString(line + "\n")
	if reason != "" {
		b.WriteString("Why: " + reason + "\n")
	}
	b.WriteString("Schedule: " + st.Schedule + "\n")
	if t, err := time.Parse(time.RFC3339, st.PausedUntil); err == nil {
		b.WriteString("Paused by " + cmpOrStr(st.PausedBy, "an agent") + " until " + untilText(t, now) + "\n")
	}
	if st.NeedsAdmin {
		b.WriteString("Windows needs admin rights for the CPU settings on this PC\n")
	}
	if len(steps) > 0 {
		b.WriteString("Last changes:\n")
		writeSteps(&b, steps)
	}
	return b.String()
}

func writeSteps(b *strings.Builder, steps []codingmode.Step) {
	for _, st := range steps {
		line := fmt.Sprintf("  %-8s %s", st.Status, st.Name)
		if st.Detail != "" {
			line += ": " + st.Detail
		}
		if st.Message != "" {
			line += " (" + st.Message + ")"
		}
		b.WriteString(line + "\n")
	}
}

// ---- the MCP tools' routes ------------------------------------------------------------------------------

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/x/v1/coding", s.linkAuth(s.linkCodingGet))
		s.mux.Handle("POST /api/x/v1/coding/pause", s.linkAuth(s.linkCodingPause))
		s.mux.Handle("POST /api/x/v1/coding/resume", s.linkAuth(s.linkCodingResume))
		s.mux.Handle("GET /api/x/v1/coding/hogs", s.linkAuth(s.linkCodingHogs))
		s.mux.Handle("POST /api/x/v1/coding/kill", s.linkAuth(s.linkCodingKill))
		s.mux.Handle("GET /api/x/v1/coding/kill/{id}", s.linkAuth(s.linkCodingKillGet))
	})
}

// linkCodingView is what the coding_mode tool reads.
func (s *Server) linkCodingView() map[string]any {
	cs := s.coding()
	cs.mu.Lock()
	reason := cs.dec.Reason
	cs.mu.Unlock()
	return map[string]any{"status": s.codingStatus(), "reason": reason, "pauses": s.cfg.Get().CodingMode.Agents.HeavyRunPrompt}
}

// linkCodingGet: GET /api/x/v1/coding → {status, reason, pauses}.
func (s *Server) linkCodingGet(w http.ResponseWriter, r *http.Request) {
	if goos == "linux" {
		writeErr(w, http.StatusForbidden, "module off")
		return
	}
	writeJSON(w, http.StatusOK, s.linkCodingView())
}

// linkCodingPause: POST /api/x/v1/coding/pause {minutes 1–60, reason, agent} → the view. Only while the user lets
// agents pause it (agents.heavyRunPrompt); 403 "pauses off" otherwise.
func (s *Server) linkCodingPause(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Minutes int    `json:"minutes"`
		Reason  string `json:"reason"`
		Agent   string `json:"agent"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !s.cfg.Get().CodingMode.Agents.HeavyRunPrompt {
		writeErr(w, http.StatusForbidden, "pauses off")
		return
	}
	if !s.linkRate(w, r, "coding", codingKillRate) {
		return
	}
	agent := cmpOrStr(cleanText(in.Agent, 60), s.callerOf(r).name)
	if err := s.codingPause(in.Minutes, agent, in.Reason); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.linkCodingView())
}

// linkCodingResume: POST /api/x/v1/coding/resume → the view (an agent's pause ends).
func (s *Server) linkCodingResume(w http.ResponseWriter, r *http.Request) {
	if st := s.coding().eng.State(); st.Pause != nil {
		if err := s.codingResume(); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, s.linkCodingView())
}

// linkCodingHogs: GET /api/x/v1/coding/hogs → {hogs} (the watchdog's list).
func (s *Server) linkCodingHogs(w http.ResponseWriter, r *http.Request) {
	cs := s.coding()
	cs.mu.Lock()
	d := cs.dec
	cs.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"hogs": s.codingHogList(s.cfg.Get().CodingMode, d), "watchdog": s.cfg.Get().CodingMode.Watchdog.Enabled})
}

// codingKill is an agent's kill_process request.
type codingKill struct {
	ID     string          `json:"id"`
	State  string          `json:"state"` // asked | killing | killed | failed | declined | expired | refused
	Result string          `json:"result,omitempty"`
	Asked  bool            `json:"asked"` // the user was asked
	Proc   codingmode.Proc `json:"-"`
	Name   string          `json:"name"`
	PID    int             `json:"pid"`
	ext    string          // the caller (only it may read the request)
	agent  string          // who asked
	reason string
	at     time.Time
	done   chan struct{}
}

func (k *codingKill) final() bool { return k.State != "asked" && k.State != "killing" }

// linkCodingKill: POST /api/x/v1/coding/kill {pid, reason, agent, agentPid} → codingKill. Orbit itself, Windows' own
// processes, services, other users' and security software are refused always. A process the calling agent started
// (verified through the loopback connection: Windows) is ended at once; anything else becomes a question to the
// user ("Kill" / "Don't kill"), and is ended only on Kill. Ending is polite first, by force after graceSeconds,
// only that process.
func (s *Server) linkCodingKill(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PID      int    `json:"pid"`
		Reason   string `json:"reason"`
		Agent    string `json:"agent"`
		AgentPID int    `json:"agentPid"`
	}
	if !decode(w, r, &in) {
		return
	}
	reason := cleanText(in.Reason, 300)
	switch {
	case in.PID <= 0:
		writeErr(w, http.StatusBadRequest, "pid is required")
		return
	case reason == "":
		writeErr(w, http.StatusBadRequest, "reason is required")
		return
	}
	if !s.linkRate(w, r, "coding", codingKillRate) {
		return
	}
	cs := s.coding()
	procs := s.codingProcs()
	if procs == nil {
		writeErr(w, http.StatusConflict, "ending processes works on Windows only")
		return
	}
	p, ok := procs[in.PID]
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("no process %d is running in this user's session", in.PID))
		return
	}
	caller := s.callerOf(r)
	agent := cmpOrStr(cleanText(in.Agent, 60), caller.name)
	cfg := s.cfg.Get().CodingMode
	now := s.opt.Now()
	g := codingmode.Guard{Self: os.Getpid(), Typed: func(pid int) bool { return cs.typed.Recent(pid, now) }}
	if f := cs.eng.Procs.Foreground; f != nil {
		g.Foreground = f()
	}
	k := &codingKill{ID: config.RandomHex(8), Proc: p, Name: p.Name, PID: p.PID, ext: caller.ext, agent: agent, reason: reason,
		at: now, done: make(chan struct{})}
	why, soft := codingmode.NeverKill(p, cfg, g)
	if why != "" && !soft {
		k.State, k.Result = "refused", p.Name+" is "+why+": no agent may end it"
		close(k.done)
		s.codingLog("kill", fmt.Sprintf("%s wanted to end %s (pid %d), refused: %s. Reason: %s", agent, p.Name, p.PID, why, reason), nil, nil)
		writeJSON(w, http.StatusOK, k)
		return
	}
	own := false
	if !codingRemote(r) {
		apid, verified := s.codingCallerParent(r, procs)
		// own tree without asking only when Windows vouched for the caller; a pid the client sent is never enough
		own = verified && codingmode.Descendant(p, apid, procs)
		if !verified && in.AgentPID > 0 {
			logf("coding mode: %s's pid can't be verified here: asking before ending %s", agent, p.Name)
		}
	}
	if own && why == "" {
		k.State = "killing"
		out := *k // k is shared once added
		s.codingKillAdd(k)
		go s.codingKillRun(k)
		writeJSON(w, http.StatusOK, &out)
		return
	}
	note := fmt.Sprintf("%s didn't start it, so Orbithread asks you first.", agent)
	if why != "" {
		note = fmt.Sprintf("It is %s, so Orbithread asks you first.", why)
	}
	body := fmt.Sprintf("%s\n\n%s Orbithread closes it politely, then ends it by force after %d s; only that process.", reason, note,
		cfg.Watchdog.AutoKill.GraceSeconds)
	m := &AgentMsg{ID: k.ID, Kind: "question", Agent: agent, Title: cleanText(fmt.Sprintf("%s wants to end %s (pid %d)", agent, p.Name, p.PID), 4*agentTitleMax),
		Body: cleanText(body, agentMaxText), Level: "warn", Options: []string{codingKillAnswer, codingKillNo}, Device: caller.device,
		Created: s.now(), State: "open", Ext: caller.ext}
	m.Expires = m.Created.Add(codingKillWait)
	hushed, _, until := s.agentHush(m.Agent, caller.name, now)
	m.Quiet, m.Until = hushed, until.UTC()
	if hushed && !until.IsZero() {
		m.Reason = s.quietReason()
	}
	k.State, k.Asked = "asked", true
	view := *k
	s.codingKillAdd(k) // before the question can be answered
	s.amsg.mu.Lock()
	a := s.agentLocked()
	a.list = agentTrim(append(a.list, m))
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	s.agentAnnounce(&out, true)
	s.codingLog("kill", fmt.Sprintf("%s asks to end %s (pid %d): %s", agent, p.Name, p.PID, reason), nil, nil)
	writeJSON(w, http.StatusOK, &view)
}

func (s *Server) codingKillAdd(k *codingKill) {
	cs := s.coding()
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.kills == nil {
		cs.kills = map[string]*codingKill{}
	}
	for id, x := range cs.kills {
		if x.final() && k.at.Sub(x.at) > codingKillKeep {
			delete(cs.kills, id)
		}
	}
	cs.kills[k.ID] = k
}

// codingKillAnswered acts on the user's answer to an agent's kill question; false: m isn't one.
func (s *Server) codingKillAnswered(m AgentMsg) bool {
	cs := s.coding()
	cs.mu.Lock()
	k, ok := cs.kills[m.ID]
	if !ok {
		cs.mu.Unlock()
		return false
	}
	if k.State != "asked" {
		cs.mu.Unlock()
		return true
	}
	kill := m.Answer == codingKillAnswer
	if kill {
		k.State = "killing"
	} else {
		k.State, k.Result = "declined", "The user said don't kill it"
		close(k.done)
	}
	cs.mu.Unlock()
	if kill {
		go s.codingKillRun(k)
	} else {
		s.codingLog("kill", fmt.Sprintf("Not ended: %s (pid %d): the user said no to %s", k.Name, k.PID, k.agent), nil, nil)
	}
	return true
}

// codingKillRun ends the process (polite, then forced after graceSeconds), logs it and writes a note.
func (s *Server) codingKillRun(k *codingKill) {
	cs := s.coding()
	cfg := s.cfg.Get().CodingMode
	grace := time.Duration(cfg.Watchdog.AutoKill.GraceSeconds) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), grace+10*time.Second)
	defer cancel()
	how, err := cs.eng.Kill(ctx, k.Proc, false, grace)
	cs.mu.Lock()
	if err != nil {
		k.State, k.Result = "failed", err.Error()
	} else {
		k.State, k.Result = "killed", how
	}
	state, result := k.State, k.Result
	close(k.done)
	cs.mu.Unlock()
	asked := "it started"
	if k.Asked {
		asked = "you allowed"
	}
	var text string
	if state == "killed" {
		text = fmt.Sprintf("%s ended %s (pid %d, %s): %s. Reason: %s", k.agent, k.Name, k.PID, asked, result, k.reason)
	} else {
		text = fmt.Sprintf("%s couldn't end %s (pid %d): %s. Reason: %s", k.agent, k.Name, k.PID, result, k.reason)
	}
	s.codingLog("kill", text, nil, nil)
	if state == "killed" {
		body := fmt.Sprintf("**%s** ended **%s** (pid %d) through Orbithread.\n\n- Reason: %s\n- Allowed: %s\n- How: %s\n",
			k.agent, k.Name, k.PID, k.reason, map[bool]string{true: "you said Kill", false: "the agent started it"}[k.Asked], result)
		s.agentSaveReport(&AgentMsg{Agent: k.agent, Title: "Ended " + k.Name, Body: body, Level: "warn", Device: s.cfg.ID(), Created: s.now()})
	}
}

// linkCodingKillGet: GET /api/x/v1/coding/kill/{id}?wait=<s> → codingKill; waits (≤ 25 s) while it is asked or
// running. Only the caller that made it can read it.
func (s *Server) linkCodingKillGet(w http.ResponseWriter, r *http.Request) {
	cs := s.coding()
	id, ext := r.PathValue("id"), s.callerOf(r).ext
	cs.mu.Lock()
	k := cs.kills[id]
	cs.mu.Unlock()
	if k == nil || k.ext != ext {
		writeErr(w, http.StatusNotFound, "no such request")
		return
	}
	wait := min(max(time.Duration(qint(r, "wait", 0))*time.Second, 0), agentPollMax)
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		s.codingKillExpire(k)
		cs.mu.Lock()
		out, final := *k, k.final()
		cs.mu.Unlock()
		if final || wait == 0 {
			writeJSON(w, http.StatusOK, &out)
			return
		}
		select {
		case <-k.done:
		case <-tick.C:
		case <-deadline.C:
			wait = 0
		case <-r.Context().Done():
			return
		}
	}
}

// codingKillExpire: an asked request whose question was dismissed, deleted or ran out ends without a kill.
func (s *Server) codingKillExpire(k *codingKill) {
	cs := s.coding()
	cs.mu.Lock()
	asked := k.State == "asked"
	cs.mu.Unlock()
	if !asked {
		return
	}
	s.amsg.mu.Lock()
	s.agentLocked()
	m := s.agentFind(k.ID)
	state := ""
	switch {
	case m == nil, m.State == "dismissed":
		state = "declined"
	case m.State == "expired", m.State == "open" && !s.now().Before(m.Expires):
		state = "expired"
	}
	s.amsg.mu.Unlock()
	if state == "" {
		return
	}
	cs.mu.Lock()
	if k.State == "asked" {
		k.State, k.Result = state, map[string]string{"declined": "The user dismissed the question", "expired": "Nobody answered in time"}[state]
		close(k.done)
	}
	cs.mu.Unlock()
}
