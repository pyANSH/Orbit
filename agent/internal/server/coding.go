// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/codingmode"
	"orbit/internal/config"
	"orbit/internal/model"
	"orbit/internal/orbitsaver"
	"orbit/internal/platform"
)

// Coding mode (feature "coding", PROTOCOL 53): a low-power profile for a PC that runs AI agents while nobody is at
// it (internal/codingmode does the work). Here: the loop that decides when it is on (codingStep, every codingTick and
// on every settings change), the watchdog's cards on the island and questions on the phones, the routes, the run log
// (coding-log.jsonl) and the Status. Nothing runs while the feature is off; turning it off ends the mode (restored).
//
// The agents' side (their pids, the MCP tools, the CPU settings with admin rights, the tray, the CLI): coding_agents.go.

// codingTick is how often the loop runs: the decision, the ladder's countdowns and the Mac's screen timer. The
// slower parts keep their own pace inside it (typing every 15 s, efficiency every 30 s, the watchdog every 60 s).
var codingTick = 5 * time.Second

const (
	codingReapplyEvery = 30 * time.Second
	codingAgent        = "Orbithread watchdog" // the agent name of the watchdog's questions on the phones
	codingCardPrefix   = "coding:hog:"
	codingPauseCard    = "coding:pause"
	codingAdminCard    = "coding:admin"
	codingLogKeep      = 500
	codingHogsShown    = 15
	codingTestFor      = 5 * time.Minute
	codingMaxMinutes   = 24 * 60
)

// codingQ is a watchdog question on the phones: its hog and what it asks.
type codingQ struct {
	pid  int
	kind string // ask | confirm | warn
	tree bool
}

type codingSrv struct {
	once  sync.Once
	eng   *codingmode.Engine
	wd    *codingmode.Watchdog
	typed codingmode.Typed
	step  sync.Mutex // one codingStep at a time

	mu          sync.Mutex
	sched       codingmode.Scheduler
	dec         codingmode.Decision
	recovered   bool
	lastSample  time.Time
	lastReapply time.Time
	lastTyped   time.Time
	away        bool
	autoAt      time.Time // Status.autoAt last told to devices
	awaySince   time.Time // cs.away became true then (zero while at the PC)
	idleShown   bool      // Status.idleSince was told to devices
	idle        time.Duration
	wasActive   bool
	slept       bool
	asks        map[string]codingQ // phone question id → its hog
	hogQ        map[int]string     // hog pid → its open question
	logN        int                // lines in the log file (-1: not counted yet)
	logMu       sync.Mutex
	kills       map[string]*codingKill // an agent's kill_process that asked the user, by question id (coding_agents.go)
	adminAsked  bool                   // the admin rights card was shown since the mode came on
	tray        func(shown, on bool)   // the tray's "Coding mode" items (OnCodingTray)
	trayHave    [2]bool
	traySent    bool
}

var codingOf sync.Map // *Server → *codingSrv

func (s *Server) coding() *codingSrv {
	v, _ := codingOf.LoadOrStore(s, &codingSrv{asks: map[string]codingQ{}, hogQ: map[int]string{}, logN: -1})
	cs := v.(*codingSrv)
	cs.once.Do(func() {
		cs.eng = s.opt.Coding
		if cs.eng == nil {
			cs.eng = codingmode.New(s.opt.PowerSaver, nil)
			cs.eng.Path = s.codingFile(platform.ConfigDir(), "coding-state.json")
			if s.opt.Demo {
				cs.eng.Path = ""
			}
		}
		if cs.eng.KeepAwake == nil {
			cs.eng.KeepAwake = func() bool { s.pw.mu.Lock(); defer s.pw.mu.Unlock(); return s.pw.awake }
		}
		cs.wd = codingmode.NewWatchdog(runtime.NumCPU())
	})
	return cs
}

// codingFile is name in dir, or next to the files folder in tests (like agent-messages.json).
func (s *Server) codingFile(dir, name string) string {
	if s.opt.FilesDir != "" {
		return filepath.Join(filepath.Dir(s.opt.FilesDir), name)
	}
	return filepath.Join(dir, name)
}

// watchCoding runs codingStep until ctx ends (Server.Start, not in demo), and ends the mode when Orbit stops.
func (s *Server) watchCoding(ctx context.Context) {
	poke := make(chan struct{}, 1)
	s.cfg.Watch(func(o, n config.Config) {
		if o.CodingOn != n.CodingOn || !reflect.DeepEqual(o.CodingMode, n.CodingMode) {
			voicePoke(poke)
		}
	})
	t := time.NewTicker(codingTick)
	defer t.Stop()
	for {
		s.codingStep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-poke:
		}
	}
}

// codingEnd restores everything when Orbit quits (the manual choice and pause stay: the next start applies the mode
// again if it should still be on).
func (s *Server) codingEnd() {
	cs := s.coding()
	if steps := cs.eng.Exit(); steps != nil {
		s.codingLog("exit", "Orbithread is quitting: settings restored", steps, nil)
	}
	s.HideCard(codingAdminCard)
}

// codingStep decides whether Coding mode is on and makes it so, then runs the watchdog and night sleep.
func (s *Server) codingStep(ctx context.Context) {
	cs := s.coding()
	cs.step.Lock()
	defer cs.step.Unlock()
	cfg, d, idle, ok := s.codingDecideLocked()
	if !ok {
		return
	}
	now := s.opt.Now()
	s.codingWatch(ctx, now, cfg, d, idle)

	// night sleep: once per idle stretch
	agent := s.codingAgentRunning(cfg)
	cs.mu.Lock()
	sleep := codingmode.ShouldSleep(cfg, idle, agent) && !cs.slept
	if sleep {
		cs.slept = true
	} else if idle < time.Duration(cfg.NightSleep.AfterIdleMinutes)*time.Minute {
		cs.slept = false
	}
	cs.mu.Unlock()
	if sleep {
		s.codingLog("sleep", "Night sleep: nobody at the PC and no agent running", nil, nil)
		if err := s.opt.Exec.Do(model.ActSleep, 0); err != nil {
			logf("coding mode: night sleep: %v", err)
		}
	}
}

// codingDecide runs the decision part of codingStep alone (a route changed the hand choice or the pause: no
// watchdog sample, no phone probe).
func (s *Server) codingDecide() {
	cs := s.coding()
	cs.step.Lock()
	defer cs.step.Unlock()
	s.codingDecideLocked()
}

// codingDecideLocked decides and applies; ok is false while the feature is off. cs.step is held.
func (s *Server) codingDecideLocked() (cfg codingmode.Config, d codingmode.Decision, idle time.Duration, ok bool) {
	cs := s.coding()
	now := s.opt.Now()
	c := s.cfg.Get()
	if !c.CodingOn {
		if cs.eng.Running() {
			s.codingLog("exit", "Coding mode was turned off in Features: settings restored", cs.eng.Exit(), nil)
		}
		s.codingHideAll()
		s.codingAdminDone()
		cs.mu.Lock()
		cs.dec, cs.recovered = codingmode.Decision{}, false
		cs.sched.Reset()
		cs.mu.Unlock()
		s.codingTray(false, false)
		return cfg, d, 0, false
	}
	cfg = c.CodingMode
	idle = s.userIdle()
	st := cs.eng.State()

	// the end of a hand choice or a pause
	if st.Manual != nil && !st.Manual.Until.IsZero() && !now.Before(st.Manual.Until) {
		cs.eng.SetManual(nil)
		if st.Manual.Source == codingmode.ByTest {
			s.codingLog("test", "The 5-minute test ended", nil, nil)
		}
		st.Manual = nil
	}
	if st.Pause != nil && !now.Before(st.Pause.Until) {
		cs.eng.SetPause(nil)
		s.HideCard(codingPauseCard)
		s.codingLog("pause", "The pause ended", nil, nil)
		st.Pause = nil
	}

	cs.mu.Lock()
	d = cs.sched.Next(now, cfg, idle, st.Manual, st.Pause)
	prev, first := cs.dec, !cs.recovered
	cs.dec, cs.recovered = d, true
	reapply := now.Sub(cs.lastReapply) >= codingReapplyEvery
	if reapply {
		cs.lastReapply = now
	}
	cs.mu.Unlock()

	running := cs.eng.Running()
	switch {
	case first && running: // Orbit restarted while the mode was on (or crashed): keep it or restore
		steps := cs.eng.Recover(d.On, cfg)
		if d.On {
			s.codingLog("recover", "Still on after a restart: "+d.Reason, steps, nil)
			cs.eng.Enter(cfg, d)
			s.codingAdminAsk(cfg)
		} else {
			s.codingLog("recover", "Restored after a restart", steps, nil)
		}
	case d.On && !running:
		steps, err := cs.eng.Enter(cfg, d)
		text := "On: " + d.Reason
		if err != nil {
			text = "Couldn't turn on: " + err.Error()
		}
		s.codingLog("enter", text, steps, nil)
		s.codingAdminAsk(cfg)
	case !d.On && running:
		s.codingLog("exit", "Off: "+d.Reason, cs.eng.Exit(), nil)
		s.codingAdminDone()
	case d.On && (d.Source != prev.Source || !d.Until.Equal(prev.Until)):
		cs.eng.Enter(cfg, d) // already on: who decided and until when
	case d.On && reapply:
		cs.eng.Reapply(cfg) // newly started helpers of the listed apps: not worth a log line each 30 s
	}
	if s.ScreenSessions() == 0 { // somebody watches this screen from another device: it stays on
		cs.eng.ScreenTick(cfg, idle)
	}
	cs.mu.Lock()
	cs.idle = idle
	idleShow := idle >= time.Minute
	idleMoved := idleShow != cs.idleShown
	cs.idleShown = idleShow
	at := s.codingAutoAtLocked(now, cfg, st, d.On)
	moved := !at.Equal(cs.autoAt) && (at.IsZero() != cs.autoAt.IsZero() || absDur(at.Sub(cs.autoAt)) > 20*time.Second)
	if moved || at.IsZero() != cs.autoAt.IsZero() {
		cs.autoAt = at
	}
	cs.mu.Unlock()
	if d.On != prev.On || d.Source != prev.Source || moved || idleMoved {
		s.devicesChanged() // Status.codingMode
	}
	s.codingTray(true, cs.eng.Running())
	return cfg, d, idle, true
}

// codingWatch: typing (every 15 s), the watchdog's sample (every 60 s), the ladder (every tick).
func (s *Server) codingWatch(ctx context.Context, now time.Time, cfg codingmode.Config, d codingmode.Decision, idle time.Duration) {
	cs := s.coding()
	procs := cs.eng.Procs
	cs.mu.Lock()
	typing := now.Sub(cs.lastTyped) >= codingmode.TypedEvery
	if typing {
		cs.lastTyped = now
	}
	sample := cfg.Watchdog.Enabled && now.Sub(cs.lastSample) >= orbitsaver.Interval(orbitsaver.ScanHogs, codingmode.SampleEvery, s.saverOn())
	if sample {
		cs.lastSample = now
	}
	active := idle < time.Minute
	returned := active && !cs.wasActive
	cs.wasActive = active
	cs.mu.Unlock()
	if typing && procs.Foreground != nil {
		cs.typed.Note(now, idle, procs.Foreground())
	}
	if !cfg.Watchdog.Enabled || procs.List == nil {
		return
	}
	if sample {
		if list, err := procs.List(); err == nil {
			var gpu map[int]float64
			if procs.GPU != nil {
				gpu, _ = procs.GPU()
			}
			cs.wd.Sample(now, list, gpu, cfg)
		}
		away := idle >= agentAwayAfter && !s.presenceHere(ctx).AtPC // the phone probe only once input stopped; this computer only
		cs.mu.Lock()
		changed := away != cs.away
		cs.setAwayLocked(away, now, idle)
		cs.mu.Unlock()
		if changed {
			s.devicesChanged() // Status.codingMode.awaySince
		}
	}
	if active {
		cs.mu.Lock()
		changed := cs.away
		cs.setAwayLocked(false, now, idle)
		cs.mu.Unlock()
		if changed {
			s.devicesChanged()
		}
	}
	env := s.codingEnv(now, cfg, d)
	var eff []codingmode.Effect
	if returned {
		eff = append(eff, cs.wd.UserReturned(env)...)
		if !d.On {
			if n := cs.eng.RestoreWatchdogThrottles(); n > 0 {
				s.codingLog("restore", fmt.Sprintf("You're back: %d throttled program(s) at full speed again", n), nil, nil)
			}
		}
	}
	eff = append(eff, cs.wd.Tick(env)...)
	s.codingApply(eff, cfg)
}

func (s *Server) codingEnv(now time.Time, cfg codingmode.Config, d codingmode.Decision) codingmode.Env {
	cs := s.coding()
	p := cs.eng.Procs
	cs.mu.Lock()
	away := cs.away
	cs.mu.Unlock()
	env := codingmode.Env{Now: now, Cfg: cfg, Mode: d, Away: away, Agents: s.codingAgentPIDs(),
		Guard:     codingmode.Guard{Self: os.Getpid(), Typed: func(pid int) bool { return cs.typed.Recent(pid, now) }},
		Throttled: cs.eng.Throttled}
	if p.Foreground != nil {
		env.Guard.Foreground = p.Foreground()
	}
	if p.Alive != nil {
		env.ParentAlive = func(pid int) bool { return p.Alive(pid, 0) }
	}
	return env
}

// codingAgentRunning: a process named like agents.processNames runs, or an agent session is working or waiting.
func (s *Server) codingAgentRunning(cfg codingmode.Config) bool {
	l := &s.amsg.live
	l.mu.Lock()
	for _, x := range l.sessions {
		if x.State == "working" || x.State == "needs" {
			l.mu.Unlock()
			return true
		}
	}
	l.mu.Unlock()
	if p := s.coding().eng.Procs; p.List != nil {
		if list, err := p.List(); err == nil {
			return slices.ContainsFunc(list, func(x codingmode.Proc) bool { return codingmode.MatchAny(cfg.Agents.ProcessNames, x.Name) })
		}
	}
	return false
}

// ---- the watchdog's effects: cards, questions, throttles, kills ------------------------------------------------

func hogText(h codingmode.Hog) string {
	var parts []string
	if h.CPU >= 1 {
		parts = append(parts, fmt.Sprintf("%.0f%% CPU", h.CPU))
	}
	if h.GPU >= 1 {
		parts = append(parts, fmt.Sprintf("%.0f%% GPU", h.GPU))
	}
	t := strings.Join(parts, " and ")
	if t == "" {
		t = "Busy"
	}
	if h.MinutesOver > 0 {
		t += fmt.Sprintf(" for %d min", h.MinutesOver)
	}
	if h.Watts >= 1 {
		t += fmt.Sprintf(", about %.0f W", h.Watts)
	}
	return t
}

func hogProc(h codingmode.Hog) codingmode.Proc {
	return codingmode.Proc{PID: h.PID, Created: h.Created, Name: h.Name, PPID: h.ParentPID, Owner: codingmode.OwnerSelf}
}

// codingApply carries the effects out, in order.
func (s *Server) codingApply(eff []codingmode.Effect, cfg codingmode.Config) {
	cs := s.coding()
	for _, e := range eff {
		h := e.Hog
		switch e.Kind {
		case codingmode.EffThrottle:
			if h.Hard {
				continue
			}
			err := cs.eng.Throttle(hogProc(h), cfg, !e.Auto || h.Orphaned == codingmode.OrphanYes)
			text := "Efficiency mode for " + h.Name + " (" + hogText(h) + ")"
			if err != nil {
				text = "Couldn't throttle " + h.Name + ": " + err.Error()
			}
			s.codingLog("throttle", text, nil, &h)
		case codingmode.EffAsk:
			title := h.Name + " is using a lot of power"
			text := hogText(h)
			if e.Note != "" {
				text = e.Note + ". " + text
			}
			s.codingHogCard(cfg, h, "ask", title, text, false)
		case codingmode.EffConfirm:
			s.codingHogCard(cfg, h, "confirm", "Kill "+h.Name+"?", hogText(h), e.Tree)
		case codingmode.EffWarn:
			s.codingHogCard(cfg, h, "warn", "Killing "+h.Name, hogText(h), false)
			s.codingLog("warn", "Countdown before closing "+h.Name+": "+hogText(h), nil, &h)
		case codingmode.EffHide:
			s.codingHideHog(h.PID)
		case codingmode.EffResolved:
			s.codingLog("resolved", h.Name+" is back under the limits after efficiency mode", nil, &h)
		case codingmode.EffAddIgnore, codingmode.EffAddNeverKill:
			s.cfg.Update(func(c *config.Config) error {
				l := &c.CodingMode.Watchdog.IgnoreList
				if e.Kind == codingmode.EffAddNeverKill {
					l = &c.CodingMode.Watchdog.AutoKill.NeverKill
				}
				if !codingmode.MatchAny(*l, h.Name) {
					*l = append(*l, h.Name)
				}
				return nil
			})
		case codingmode.EffKill:
			s.codingHideHog(h.PID)
			go s.codingKill(h, e.Tree, e.Auto, time.Duration(cfg.Watchdog.AutoKill.GraceSeconds)*time.Second)
		case codingmode.EffReport:
			s.codingReport(cfg, h, e.Auto)
		case codingmode.EffRestart:
			cmdline, cwd := cs.wd.Command(h.PID, h.Created)
			err := codingmode.ErrUnsupported
			if p := cs.eng.Procs; p.Start != nil {
				err = p.Start(cmdline, cwd)
			}
			text := "Started " + h.Name + " again"
			if err != nil {
				text = "Couldn't start " + h.Name + " again: " + err.Error()
			}
			s.codingLog("restart", text, nil, &h)
			s.HideCard(codingCardPrefix + strconv.Itoa(h.PID))
		}
	}
}

// codingKill closes a hog (reading its command line first, for Restart) and reports.
func (s *Server) codingKill(h codingmode.Hog, tree, auto bool, grace time.Duration) {
	cs := s.coding()
	if p := cs.eng.Procs; p.CommandLine != nil {
		cmdline, cwd := p.CommandLine(h.PID, h.Created)
		cs.wd.SetCommand(h.PID, h.Created, cmdline, cwd)
	}
	ctx, cancel := context.WithTimeout(context.Background(), grace+10*time.Second)
	defer cancel()
	how, err := cs.eng.Kill(ctx, hogProc(h), tree, grace)
	eff := cs.wd.Done(h.PID, h.Created, s.opt.Now(), err, how)
	eff.Auto = auto
	s.codingApply([]codingmode.Effect{eff}, s.cfg.Get().CodingMode)
}

// codingReport tells the user a kill happened (or failed): a card with Restart it, the phones, the log, a note.
func (s *Server) codingReport(cfg codingmode.Config, h codingmode.Hog, auto bool) {
	title, text := "Killed "+h.Name, hogText(h)+"."
	if h.Watts >= 1 {
		text = fmt.Sprintf("%s. Saved about %.0f W.", strings.SplitN(hogText(h), ", about", 2)[0], h.Watts)
	}
	if h.Stage == codingmode.StageFailed {
		title, text = "Couldn't kill "+h.Name, h.Result
	}
	card := platform.IslandCard{ID: codingCardPrefix + strconv.Itoa(h.PID), Kind: "info", Icon: "leaf", Title: title, Text: text,
		Until: time.Now().Add(10 * time.Minute)}
	if h.CanRestart {
		card.Buttons = []platform.IslandButton{{ID: codingmode.InRestart, Label: "Restart it"}}
	}
	if slices.Contains(cfg.Watchdog.Notify, "island") {
		s.ShowCard(card, s.codingCardButton(h.PID))
	}
	if slices.Contains(cfg.Watchdog.Notify, "phones") && !s.opt.Demo {
		s.send(s.newMsg(model.MsgAlert, model.MsgToAll, model.AlertBody{Title: title, Text: text, DeviceID: s.cfg.ID()}))
	}
	by := "by hand"
	if auto {
		by = "by the watchdog"
	}
	s.codingLog("kill", fmt.Sprintf("%s (%s): %s", title, by, h.Result), nil, &h)
	if h.Stage == codingmode.StageKilled {
		body := fmt.Sprintf("Orbithread's watchdog ended **%s** (pid %d) %s.\n\n- Load: %s\n- How: %s\n- Parent: %s (pid %d)\n- Orphaned: %s\n",
			h.Name, h.PID, by, hogText(h), h.Result, cmpOrStr(h.ParentName, "unknown"), h.ParentPID, h.Orphaned)
		s.agentSaveReport(&AgentMsg{Agent: codingAgent, Title: title, Body: body, Level: "warn", Device: s.cfg.ID(), Created: s.now()})
	}
}

// codingHogCard shows a hog's card on the island (watchdog.notify island) and asks the phones (phones).
func (s *Server) codingHogCard(cfg codingmode.Config, h codingmode.Hog, kind, title, text string, tree bool) {
	cs := s.coding()
	card := platform.IslandCard{ID: codingCardPrefix + strconv.Itoa(h.PID), Kind: "alert", Accent: "warn", Icon: "leaf", Title: title,
		Text: text, Sticky: true, Until: time.Now().Add(time.Hour)}
	var options []string
	wait := 30 * time.Minute
	switch kind {
	case "ask":
		card.Buttons = []platform.IslandButton{{ID: codingmode.InThrottle, Label: "Throttle"}, {ID: codingmode.InKill, Label: "Kill"},
			{ID: codingmode.InIgnore, Label: "Ignore"}}
		options = []string{"Throttle", "Kill", "Ignore", "Always ignore"}
	case "confirm":
		kill := codingmode.InKill
		if tree {
			kill = codingmode.InKillTree
		}
		card.Accent = "bad"
		card.Buttons = []platform.IslandButton{{ID: "confirm:" + kill, Label: "Confirm kill", Primary: true}, {ID: codingmode.InCancel, Label: "Cancel"}}
		options = []string{"Kill", "Cancel"}
		wait = 10 * time.Minute
	case "warn":
		card.Accent = "bad"
		card.Ends = h.Ends
		card.Until = h.Ends.Add(time.Minute)
		card.Buttons = []platform.IslandButton{{ID: codingmode.InKillNow, Label: "Kill now"}, {ID: codingmode.InKeep, Label: "Keep", Primary: true},
			{ID: codingmode.InAlwaysKeep, Label: "Always keep"}}
		options = []string{"Kill now", "Keep", "Always keep"}
		if d := time.Until(h.Ends); d > 0 {
			wait = d
		}
	}
	if slices.Contains(cfg.Watchdog.Notify, "island") {
		s.ShowCard(card, s.codingCardButton(h.PID))
	}
	if !slices.Contains(cfg.Watchdog.Notify, "phones") || s.opt.Demo {
		return
	}
	s.codingCloseQuestion(h.PID) // the hog's earlier question is replaced
	id := s.codingPost(title, text, options, wait)
	cs.mu.Lock()
	cs.asks[id] = codingQ{pid: h.PID, kind: kind, tree: tree}
	cs.hogQ[h.PID] = id
	cs.mu.Unlock()
}

// codingCardButton routes a hog card's button into the ladder.
func (s *Server) codingCardButton(pid int) func(string) {
	return func(b string) {
		if b == "" { // dismissed: the ladder stays where it is
			return
		}
		in, confirmed := b, false
		if x, ok := strings.CutPrefix(b, "confirm:"); ok {
			in, confirmed = x, true
		}
		s.codingCloseQuestion(pid)
		s.codingInput(pid, in, confirmed)
	}
}

// codingInput feeds a tap into the ladder and carries out what follows.
func (s *Server) codingInput(pid int, in string, confirmed bool) ([]codingmode.Effect, error) {
	cs := s.coding()
	cfg := s.cfg.Get().CodingMode
	cs.mu.Lock()
	d := cs.dec
	cs.mu.Unlock()
	eff, err := cs.wd.Input(pid, in, confirmed, s.codingEnv(s.opt.Now(), cfg, d))
	if err != nil {
		logf("coding mode: %s %d: %v", in, pid, err)
		return nil, err
	}
	s.codingApply(eff, cfg)
	return eff, nil
}

// codingAnswered routes a phone's answer to a watchdog question (agentSetAnswer).
func (s *Server) codingAnswered(m AgentMsg) {
	if s.codingKillAnswered(m) { // an agent's kill_process (coding_agents.go)
		return
	}
	cs := s.coding()
	cs.mu.Lock()
	q, ok := cs.asks[m.ID]
	delete(cs.asks, m.ID)
	if ok && cs.hogQ[q.pid] == m.ID {
		delete(cs.hogQ, q.pid)
	}
	cs.mu.Unlock()
	if !ok {
		return
	}
	in, confirmed := "", false
	switch q.kind + ":" + m.Answer {
	case "ask:Throttle":
		in = codingmode.InThrottle
	case "ask:Kill":
		in = codingmode.InKill // asks again: "Kill x? Kill / Cancel"
	case "ask:Ignore":
		in = codingmode.InIgnore
	case "ask:Always ignore":
		in = codingmode.InAlwaysIgnore
	case "confirm:Kill":
		in, confirmed = codingmode.InKill, true
		if q.tree {
			in = codingmode.InKillTree
		}
	case "confirm:Cancel":
		in = codingmode.InCancel
	case "warn:Kill now":
		in = codingmode.InKillNow
	case "warn:Keep":
		in = codingmode.InKeep
	case "warn:Always keep":
		in = codingmode.InAlwaysKeep
	default:
		return
	}
	s.codingInput(q.pid, in, confirmed)
}

// codingQuestion: id is one of the watchdog's questions (answering it acts on a process: "commands").
func (s *Server) codingQuestion(id string) bool {
	cs := s.coding()
	cs.mu.Lock()
	defer cs.mu.Unlock()
	_, ok := cs.asks[id]
	_, kill := cs.kills[id]
	return ok || kill
}

// codingPost puts a watchdog question in the agent inbox: the phones show it (and an iPhone gets a push when the user
// is away), like an agent's. The island has the hog's own card, so no agent card or toast.
func (s *Server) codingPost(title, body string, options []string, wait time.Duration) string {
	m := &AgentMsg{ID: config.RandomHex(8), Kind: "question", Agent: codingAgent, Title: cleanText(title, 4*agentTitleMax),
		Body: cleanText(body, agentMaxText), Level: "warn", Options: options, Device: s.cfg.ID(), Created: s.now(), State: "open"}
	m.Expires = m.Created.Add(wait)
	s.amsg.mu.Lock()
	a := s.agentLocked()
	a.list = agentTrim(append(a.list, m))
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	s.events.PublishPerm("agentmsg", auth.PermNotify, &out)
	if s.userIdle() >= agentAwayAfter {
		s.agentPush("question", out)
	}
	return out.ID
}

// codingCloseQuestion takes the hog's open phone question away (answered on the island or replaced).
func (s *Server) codingCloseQuestion(pid int) {
	cs := s.coding()
	cs.mu.Lock()
	id, ok := cs.hogQ[pid]
	delete(cs.hogQ, pid)
	delete(cs.asks, id)
	cs.mu.Unlock()
	if !ok {
		return
	}
	s.amsg.mu.Lock()
	s.agentLocked()
	m := s.agentFind(id)
	if m == nil || m.State != "open" {
		s.amsg.mu.Unlock()
		return
	}
	m.State, m.AnsweredBy, m.AnsweredAt, m.Read = "dismissed", s.cfg.Name(), s.now(), true
	s.agentWakeLocked(id)
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	s.events.PublishPerm("agentmsg", auth.PermNotify, out)
}

func (s *Server) codingHideHog(pid int) {
	s.HideCard(codingCardPrefix + strconv.Itoa(pid))
	s.codingCloseQuestion(pid)
}

// codingHideAll takes every Coding mode card away (the feature was turned off).
func (s *Server) codingHideAll() {
	for _, c := range s.Cards() {
		if strings.HasPrefix(c.ID, codingCardPrefix) || c.ID == codingPauseCard || c.ID == codingAdminCard {
			s.HideCard(c.ID)
		}
	}
	cs := s.coding()
	cs.mu.Lock()
	pids := make([]int, 0, len(cs.hogQ))
	for pid := range cs.hogQ {
		pids = append(pids, pid)
	}
	cs.mu.Unlock()
	for _, pid := range pids {
		s.codingCloseQuestion(pid)
	}
}

// ---- manual choice and pause ----------------------------------------------------------------------------------

// nextClock is the next time it is hh:mm here (today if still ahead, else tomorrow).
func nextClock(now time.Time, hhmm string) (time.Time, bool) {
	t, err := time.Parse("15:04", hhmm)
	if err != nil || len(hhmm) != 5 {
		return time.Time{}, false
	}
	y, m, d := now.Date()
	at := time.Date(y, m, d, t.Hour(), t.Minute(), 0, 0, now.Location())
	if !at.After(now) {
		at = time.Date(y, m, d+1, t.Hour(), t.Minute(), 0, 0, now.Location())
	}
	return at, true
}

var errCodingTime = errors.New(`give minutes (1–1440) or until "HH:MM"`)

// setCodingManual turns Coding mode on or off by hand: for minutes, until hh:mm, or (neither) on with no end. Off
// with no time lasts until the next cheap window starts in auto mode (else 8 hours), so auto mode takes over again
// later; in the manual and off schedules nothing else would turn it on, so it simply ends.
func (s *Server) setCodingManual(on bool, minutes int, until string) error {
	now := s.opt.Now()
	var end time.Time
	switch {
	case minutes != 0 && until != "", minutes < 0, minutes > codingMaxMinutes:
		return errCodingTime
	case minutes > 0:
		end = now.Add(time.Duration(minutes) * time.Minute)
	case until != "":
		t, ok := nextClock(now, until)
		if !ok {
			return errCodingTime
		}
		end = t
	}
	c := s.cfg.Get()
	var m *codingmode.Manual
	switch {
	case on:
		m = &codingmode.Manual{On: true, Until: end.UTC()}
	case !end.IsZero():
		m = &codingmode.Manual{Until: end.UTC()}
	case c.CodingMode.Schedule.Mode == codingmode.ModeAuto:
		// Off "for now": until the schedule's next turn. Inside a cheap window that is its end (auto may then turn it
		// on again tonight); outside, the next window's start.
		ws := c.CodingMode.Schedule.CheapWindows
		if in, wend := codingmode.InWindow(now, ws); in {
			end = wend
		} else {
			end = codingmode.NextWindowStart(now, ws)
		}
		if end.IsZero() || end.Sub(now) > 8*time.Hour && c.CodingMode.Schedule.AutoOnWhen == codingmode.IdleOnly {
			end = now.Add(8 * time.Hour)
		}
		m = &codingmode.Manual{Until: end.UTC()}
	}
	cs := s.coding()
	if err := cs.eng.SetManual(m); err != nil {
		return err
	}
	cs.mu.Lock()
	cs.sched.Reset()
	cs.mu.Unlock()
	if m != nil && !m.On && m.Until.IsZero() {
		m = nil
	}
	what := "off"
	if on {
		what = "on"
	}
	if !end.IsZero() {
		what += " until " + untilText(end, now)
	}
	s.codingLog("manual", "Turned "+what+" by hand", nil, nil)
	s.codingDecide()
	return nil
}

// codingPause is an agent's heavy run (the MCP coding_mode tool, a later step): Coding mode is off for minutes
// (≤ 60), and the island says who and why.
func (s *Server) codingPause(minutes int, by, reason string) error {
	if minutes < 1 || minutes > int(codingmode.MaxPause/time.Minute) {
		return errors.New("a pause is 1 to 60 minutes")
	}
	by, reason = cleanText(by, 60), cleanText(reason, 120)
	until := s.opt.Now().Add(time.Duration(minutes) * time.Minute)
	if err := s.coding().eng.SetPause(&codingmode.Pause{Until: until.UTC(), By: by, Reason: reason}); err != nil {
		return err
	}
	text := fmt.Sprintf("%s paused Coding mode for %d min", cmpOrStr(by, "An agent"), minutes)
	if reason != "" {
		text += ": " + reason
	}
	s.ShowCard(platform.IslandCard{ID: codingPauseCard, Kind: "info", Icon: "leaf", Title: "Coding mode", Text: text,
		Until: time.Now().Add(time.Duration(minutes) * time.Minute)}, nil)
	s.codingLog("pause", text, nil, nil)
	s.codingDecide()
	return nil
}

// codingResume ends an agent's pause.
func (s *Server) codingResume() error {
	if err := s.coding().eng.SetPause(nil); err != nil {
		return err
	}
	s.HideCard(codingPauseCard)
	s.codingLog("pause", "The pause was ended", nil, nil)
	s.codingDecide()
	return nil
}

// codingStatus is Status.codingMode.
// codingAutoAtLocked is when auto mode would turn it on if nobody touches the PC (zero: it wouldn't by waiting, or a
// hand choice or a pause holds). cs.mu held.
func (s *Server) codingAutoAtLocked(now time.Time, cfg codingmode.Config, st codingmode.State, on bool) time.Time {
	if on || st.Manual != nil && (st.Manual.Until.IsZero() || now.Before(st.Manual.Until)) ||
		st.Pause != nil && now.Before(st.Pause.Until) {
		return time.Time{}
	}
	left, ok := s.coding().sched.AutoIn(now, cfg, s.coding().idle)
	if !ok {
		return time.Time{}
	}
	return now.Add(left).Truncate(time.Second)
}

// setAwayLocked notes whether the user is away and since when: the start of the input gap, which is when they left.
// cs.mu held.
func (cs *codingSrv) setAwayLocked(away bool, now time.Time, idle time.Duration) {
	switch {
	case away && !cs.away:
		cs.awaySince = now.Add(-idle).Truncate(time.Second)
	case !away:
		cs.awaySince = time.Time{}
	}
	cs.away = away
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func (s *Server) codingStatus() *model.CodingStatus {
	cs := s.coding()
	st := cs.eng.State()
	c := s.cfg.Get().CodingMode
	cs.mu.Lock()
	d := cs.dec
	cs.mu.Unlock()
	out := &model.CodingStatus{On: st.On, Source: st.Source, Schedule: c.Schedule.Mode, NeedsAdmin: cs.eng.NeedsAdmin()}
	if !st.On {
		out.Source = ""
		if d.Source == codingmode.ByPause {
			out.Source = codingmode.ByPause
		}
	}
	if st.On && !st.Until.IsZero() {
		out.Until = st.Until.UTC().Format(time.RFC3339)
	}
	if p := st.Pause; p != nil && s.opt.Now().Before(p.Until) {
		out.PausedUntil, out.PausedBy = p.Until.UTC().Format(time.RFC3339), p.By
	}
	if m := st.Manual; m != nil && m.Source != codingmode.ByTest && (m.Until.IsZero() || s.opt.Now().Before(m.Until)) {
		out.Hand = "off"
		if m.On {
			out.Hand = "on"
		}
		if !m.Until.IsZero() {
			out.HandUntil = m.Until.UTC().Format(time.RFC3339)
		}
	}
	cs.mu.Lock()
	now := s.opt.Now()
	if !cs.autoAt.IsZero() && cs.autoAt.After(now) {
		out.AutoAt = cs.autoAt.UTC().Format(time.RFC3339)
	}
	if cs.idle >= time.Minute {
		out.IdleSince = now.Add(-cs.idle).Truncate(time.Second).UTC().Format(time.RFC3339)
	}
	if cs.away && !cs.awaySince.IsZero() {
		out.AwaySince = cs.awaySince.UTC().Format(time.RFC3339)
	}
	cs.mu.Unlock()
	if c.Meter.Enabled && c.Meter.Source != codingmode.SourceNone {
		out.Currency = c.Meter.Currency
		if w, cost, ok := s.meterNow(c.Meter); ok { // a reading under 2 minutes old (coding_meter.go)
			out.Watts, out.CostToday = &w, &cost
		}
	}
	return out
}

// ---- the run log ------------------------------------------------------------------------------------------

// CodingLogEntry is one line of coding-log.jsonl.
type CodingLogEntry struct {
	Time  time.Time         `json:"time"`
	Kind  string            `json:"kind"` // enter | exit | recover | manual | test | pause | efficiency | throttle | warn | resolved | kill | restart | sleep
	Text  string            `json:"text"`
	Steps []codingmode.Step `json:"steps,omitempty"`
	Hog   *codingmode.Hog   `json:"hog,omitempty"`
}

func (s *Server) codingLogPath() string { return s.codingFile(platform.DataDir(), "coding-log.jsonl") }

// codingLog appends an entry (and logs it); the file keeps the last codingLogKeep entries.
func (s *Server) codingLog(kind, text string, steps []codingmode.Step, h *codingmode.Hog) {
	var failed []string
	for _, st := range steps {
		if st.Status == codingmode.StatusFailed {
			failed = append(failed, st.Name+": "+st.Message)
		}
	}
	if len(failed) > 0 {
		logf("coding mode: %s (failed: %s)", text, strings.Join(failed, "; "))
	} else {
		logf("coding mode: %s", text)
	}
	if s.opt.Demo {
		return
	}
	cs := s.coding()
	b, err := json.Marshal(CodingLogEntry{Time: s.now(), Kind: kind, Text: text, Steps: steps, Hog: h})
	if err != nil {
		return
	}
	cs.logMu.Lock()
	defer cs.logMu.Unlock()
	path := s.codingLogPath()
	if cs.logN < 0 {
		cs.logN = len(s.codingLogReadLocked(path))
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.Write(append(b, '\n'))
	f.Close()
	cs.logN++
	if cs.logN > codingLogKeep+100 { // trimmed now and then, not on every line
		lines := s.codingLogReadLocked(path)
		lines = lines[max(0, len(lines)-codingLogKeep):]
		out := make([]byte, 0, len(lines)*200)
		for _, l := range lines {
			out = append(append(out, l...), '\n')
		}
		if config.WriteAtomic(path, out) == nil {
			cs.logN = len(lines)
		}
	}
}

func (s *Server) codingLogReadLocked(path string) [][]byte {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out [][]byte
	for l := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			out = append(out, []byte(l))
		}
	}
	return out
}

// codingLogTail is the newest n entries, newest first.
func (s *Server) codingLogTail(n int) []CodingLogEntry {
	cs := s.coding()
	cs.logMu.Lock()
	lines := s.codingLogReadLocked(s.codingLogPath())
	cs.logMu.Unlock()
	out := []CodingLogEntry{}
	for i := len(lines) - 1; i >= 0 && len(out) < n; i-- {
		var e CodingLogEntry
		if json.Unmarshal(lines[i], &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

// ---- routes ---------------------------------------------------------------------------------------------

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("GET /api/coding", s.localOnly(s.codingGet))
		s.mux.Handle("PUT /api/coding", s.localOnly(s.codingPut))
		s.mux.Handle("POST /api/coding/mode", s.dev(auth.PermPower, s.codingMode))
		s.mux.Handle("POST /api/coding/test", s.localOnly(s.codingTest))
		s.mux.Handle("GET /api/coding/dryrun", s.localOnly(s.codingDryRun))
		s.mux.Handle("GET /api/coding/hogs", s.dev(auth.PermCommands, s.codingHogs))
		s.mux.Handle("POST /api/coding/hogs/{pid}/{action}", s.dev(auth.PermCommands, s.codingHogAction))
		s.mux.Handle("GET /api/coding/log", s.localOnly(s.codingLogGet))
		s.mux.Handle("POST /api/coding/meter/test", s.localOnly(s.codingMeterTest))
		s.mux.Handle("GET /api/coding/meter/history", s.localOnly(s.codingMeterHistory))
	})
}

// codingView is GET /api/coding.
type codingView struct {
	Config   codingmode.Config   `json:"config"`
	Problems []string            `json:"problems,omitempty"` // PUT: the values that were set back to their defaults
	Status   *model.CodingStatus `json:"status"`
	Reason   string              `json:"reason"` // why it is on or off now, in words
	Steps    []codingmode.Step   `json:"steps"`  // the last time it came on or went off
	Hogs     []codingmode.Hog    `json:"hogs"`
	Meter    meterView           `json:"meter"` // the power meter now (coding_meter.go)
	OS       string              `json:"os"`    // windows | darwin | linux: the dashboard marks "Windows only" parts
}

func (s *Server) codingViewNow(problems []string) codingView {
	cs := s.coding()
	cfg := s.cfg.Get().CodingMode
	cs.mu.Lock()
	d := cs.dec
	cs.mu.Unlock()
	steps := cs.eng.LastSteps()
	if steps == nil {
		steps = []codingmode.Step{}
	}
	mv := s.meterViewNow(cfg.Meter)
	cfg.Meter.Tuya.LocalKey = "" // never sent back: hasKey says one is saved, and a PUT with "" keeps it
	return codingView{Config: cfg, Problems: problems, Status: s.codingStatus(), Reason: d.Reason, Steps: steps,
		Hogs: s.codingHogList(cfg, d), Meter: mv, OS: goos}
}

func (s *Server) codingHogList(cfg codingmode.Config, d codingmode.Decision) []codingmode.Hog {
	hogs := s.coding().wd.Hogs(s.codingEnv(s.opt.Now(), cfg, d), codingHogsShown)
	if hogs == nil {
		hogs = []codingmode.Hog{}
	}
	return hogs
}

// codingGet: GET /api/coding (dashboard) → codingView.
func (s *Server) codingGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.codingViewNow(nil))
}

// codingPut: PUT /api/coding (dashboard) with the settings (a partial object changes those fields) or {"reset":true}
// for the defaults → codingView with the values that were set back to their defaults in problems.
func (s *Server) codingPut(w http.ResponseWriter, r *http.Request) {
	st := s.cfgFor(r)
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	var reset struct {
		Reset bool `json:"reset"`
	}
	json.Unmarshal(raw, &reset)
	var problems []string
	_, err := st.Update(func(c *config.Config) error {
		if reset.Reset {
			c.CodingMode = codingmode.Defaults()
			return nil
		}
		next := c.CodingMode.Clone()
		if err := json.Unmarshal(raw, &next); err != nil {
			return err
		}
		if next.Meter.Tuya.LocalKey == "" { // the dashboard never has the saved key: "" keeps it
			next.Meter.Tuya.LocalKey = c.CodingMode.Meter.Tuya.LocalKey
		}
		c.CodingMode, problems = codingmode.Validate(next)
		if trial(r) && len(problems) > 0 { // the settings file: refused, where the dashboard's page puts it right itself
			return errors.New(strings.Join(problems, "; "))
		}
		return nil
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, "couldn't save: "+err.Error())
		return
	}
	if trial(r) {
		ok(w)
		return
	}
	if reset.Reset {
		s.codingLog("settings", "Settings reset to the defaults", nil, nil)
	}
	writeJSON(w, http.StatusOK, s.codingViewNow(problems))
}

// codingMode: POST /api/coding/mode {"on":bool, "minutes"?:n, "until"?:"HH:MM"} ("power") → the status.
func (s *Server) codingMode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On      *bool  `json:"on"`
		Minutes int    `json:"minutes"`
		Until   string `json:"until"`
		Auto    bool   `json:"auto"` // end a hand choice: the schedule decides again
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Auto {
		if err := s.codingBackToAuto(); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": s.codingStatus(), "steps": s.coding().eng.LastSteps()})
		return
	}
	if in.On == nil {
		writeErr(w, http.StatusBadRequest, "on is required")
		return
	}
	if err := s.setCodingManual(*in.On, in.Minutes, in.Until); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": s.codingStatus(), "steps": s.coding().eng.LastSteps()})
}

// codingUntilAuto as a coding_on / coding_off action's until: back to the schedule (codingBackToAuto).
const codingUntilAuto = "auto"

// codingBackToAuto ends a hand choice (not a test or an agent's pause): the schedule decides again at once.
func (s *Server) codingBackToAuto() error {
	cs := s.coding()
	if m := cs.eng.State().Manual; m == nil || m.Source == codingmode.ByTest {
		return nil
	}
	if err := cs.eng.SetManual(nil); err != nil {
		return err
	}
	cs.mu.Lock()
	cs.sched.Reset()
	cs.mu.Unlock()
	s.codingLog("manual", "Back to the schedule", nil, nil)
	s.codingDecide()
	return nil
}

// codingTest: POST /api/coding/test (dashboard): on for 5 minutes, then everything comes back by itself →
// {"steps":[…], "until": RFC 3339}.
func (s *Server) codingTest(w http.ResponseWriter, r *http.Request) {
	cs := s.coding()
	until := s.opt.Now().Add(codingTestFor).UTC()
	if err := cs.eng.SetManual(&codingmode.Manual{On: true, Until: until, Source: codingmode.ByTest}); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	cs.mu.Lock()
	cs.sched.Reset()
	cs.mu.Unlock()
	s.codingLog("test", "Testing for 5 minutes", nil, nil)
	s.codingDecide()
	steps := cs.eng.LastSteps()
	if steps == nil {
		steps = []codingmode.Step{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"steps": steps, "until": until.Format(time.RFC3339), "on": cs.eng.Running()})
}

// codingDryRun: GET /api/coding/dryrun (dashboard) → {"steps":[…]}: every change turning it on would make.
func (s *Server) codingDryRun(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"steps": s.coding().eng.Plan(s.cfg.Get().CodingMode)})
}

// codingHogs: GET /api/coding/hogs ("commands") → {"hogs":[…]}.
func (s *Server) codingHogs(w http.ResponseWriter, r *http.Request) {
	cs := s.coding()
	cs.mu.Lock()
	d := cs.dec
	cs.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"hogs": s.codingHogList(s.cfg.Get().CodingMode, d)})
}

// codingHogAction: POST /api/coding/hogs/{pid}/{throttle|kill|killtree|killnow|ignore|alwaysignore|keep|alwayskeep|
// restart|cancel} ("commands"; kill, killtree and killnow need {"confirm":true}) → {"ok":true, "hog":…}.
func (s *Server) codingHogAction(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.Atoi(r.PathValue("pid"))
	if err != nil || pid <= 0 {
		writeErr(w, http.StatusBadRequest, "bad pid")
		return
	}
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	act := r.PathValue("action")
	switch act {
	case codingmode.InThrottle, codingmode.InIgnore, codingmode.InAlwaysIgnore, codingmode.InKeep, codingmode.InAlwaysKeep, codingmode.InRestart,
		codingmode.InCancel:
	case codingmode.InKill, codingmode.InKillTree, codingmode.InKillNow: // killnow: the countdown's kill, at once
		if !in.Confirm {
			writeErr(w, http.StatusBadRequest, `a kill needs "confirm":true`)
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, "unknown action")
		return
	}
	s.codingCloseQuestion(pid)
	if _, err := s.codingInput(pid, act, in.Confirm); err != nil {
		code := http.StatusConflict
		if errors.Is(err, codingmode.ErrNoHog) {
			code = http.StatusNotFound
		}
		writeErr(w, code, err.Error())
		return
	}
	cs := s.coding()
	cs.mu.Lock()
	d := cs.dec
	cs.mu.Unlock()
	h, _ := cs.wd.Find(pid, s.codingEnv(s.opt.Now(), s.cfg.Get().CodingMode, d))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hog": h})
}

// codingLogGet: GET /api/coding/log?n= (dashboard) → {"entries":[…]} newest first (n ≤ 500, default 100).
func (s *Server) codingLogGet(w http.ResponseWriter, r *http.Request) {
	n := min(max(qint(r, "n", 100), 1), codingLogKeep)
	writeJSON(w, http.StatusOK, map[string]any{"entries": s.codingLogTail(n)})
}
