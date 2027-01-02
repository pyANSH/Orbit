// SPDX-License-Identifier: GPL-3.0-or-later

package codingmode

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"
)

// SampleEvery is how often the watchdog samples the processes.
const SampleEvery = 60 * time.Second

// Ladder stages of one hog.
const (
	StageAsked     = "asked"     // a card asks: Throttle · Kill · Ignore · Always ignore
	StageConfirm   = "confirm"   // Kill was tapped once: Confirm kill · Cancel
	StageThrottled = "throttled" // in efficiency mode (auto: waiting throttleFirstMinutes to see if that's enough)
	StageWarning   = "warning"   // auto: the countdown card runs until Ends
	StageClosing   = "closing"   // being closed (politely, then forced after the grace time)
	StageKilled    = "killed"
	StageFailed    = "failed"
	StageResolved  = "resolved" // back under the limits after the throttle
	StageKept      = "kept"
	StageIgnored   = "ignored"
)

// Inputs to the ladder (card buttons, phone answers, dashboard and API).
const (
	InThrottle     = "throttle"
	InKill         = "kill"
	InKillTree     = "killtree"
	InKillNow      = "killnow" // the countdown card's Kill now
	InKeep         = "keep"
	InAlwaysKeep   = "alwayskeep"
	InIgnore       = "ignore"
	InAlwaysIgnore = "alwaysignore"
	InCancel       = "cancel" // the confirm card's Cancel
	InRestart      = "restart"
)

// Effect kinds the server carries out.
const (
	EffAsk          = "ask"           // show the question card (and phones)
	EffConfirm      = "confirm"       // show "Kill x? · Confirm kill · Cancel"
	EffWarn         = "warn"          // show the countdown card (Ends)
	EffThrottle     = "throttle"      // efficiency mode for it
	EffKill         = "kill"          // close it (Tree: its tree, forced); report with Done
	EffHide         = "hide"          // take its cards away
	EffResolved     = "resolved"      // back under the limits: log
	EffAddIgnore    = "add-ignore"    // add its name to watchdog.ignoreList
	EffAddNeverKill = "add-neverkill" // add its name to autoKill.neverKill
	EffReport       = "report"        // killed (or failed): card, log, note
	EffRestart      = "restart"       // run its saved command line again
)

// Hog is one process as the watchdog sees it.
type Hog struct {
	PID         int       `json:"pid"`
	Created     int64     `json:"createTime"`
	Name        string    `json:"name"`
	CPU         float64   `json:"cpu"` // % of the whole processor over the last sample
	GPU         float64   `json:"gpu"`
	MinutesOver int       `json:"minutesOver"` // over a limit for this long without a break
	Watts       float64   `json:"watts"`       // ≈ CPU% × cpuFullLoadWatts
	ParentPID   int       `json:"parentPid"`
	ParentName  string    `json:"parentName,omitempty"`
	Orphaned    string    `json:"orphaned"` // yes | no | unknown
	Protected   bool      `json:"protected"`
	NeverKill   string    `json:"neverKill,omitempty"` // why it is never killed by the watchdog
	Hard        bool      `json:"hard,omitempty"`      // … nor by hand
	Hog         bool      `json:"hog"`                 // over the limits for sustainedMinutes
	Stage       string    `json:"stage,omitempty"`
	Auto        bool      `json:"auto,omitempty"` // the ladder runs by itself (auto mode)
	Ends        time.Time `json:"ends,omitzero"`  // warning: the countdown's end
	Throttled   bool      `json:"throttled,omitempty"`
	Result      string    `json:"result,omitempty"`     // killed / failed: what happened
	CanRestart  bool      `json:"canRestart,omitempty"` // its command line was read before it was killed
}

// Effect is one thing the server must do for a hog.
type Effect struct {
	Kind string
	Hog  Hog
	Auto bool   // the watchdog decided it (not a tap)
	Tree bool   // kill: the process and everything it started, forced
	Note string // why (an ask after the kill limit, a cancelled countdown)
}

// Env is the world a watchdog tick sees.
type Env struct {
	Now         time.Time
	Cfg         Config
	Mode        Decision // Coding mode now (auto-kill: on via the auto schedule)
	Away        bool     // the user isn't at the PC (Presence)
	Guard       Guard
	Agents      []int              // live agent sessions' pids (the orphan rule)
	ParentAlive func(pid int) bool // a pid outside the sampled list still runs (may be nil)
	Throttled   func(pid int, created int64) bool
}

type pkey struct {
	pid     int
	created int64
}

type track struct {
	proc     Proc
	prevCPU  time.Duration
	prevAt   time.Time
	cpu, gpu float64
	cpuSince time.Time // over the CPU limit since (zero: under)
	gpuSince time.Time
}

type ladder struct {
	stage   string
	auto    bool
	at      time.Time // stage entered
	ends    time.Time // warning: countdown end
	result  string
	cmdline string // read before the kill, for Restart
	cwd     string
	proc    Proc
	hog     Hog // as last seen
}

// Watchdog tracks every process's CPU and GPU between samples, and the ladder of each hog. Safe for concurrent use.
type Watchdog struct {
	NumCPU int

	mu      sync.Mutex
	tracks  map[pkey]*track
	ladders map[pkey]*ladder
	kills   []time.Time // automatic kills in the last hour
	procs   map[int]Proc
}

// NewWatchdog is a watchdog for a machine with ncpu logical processors.
func NewWatchdog(ncpu int) *Watchdog {
	return &Watchdog{NumCPU: max(ncpu, 1), tracks: map[pkey]*track{}, ladders: map[pkey]*ladder{}, procs: map[int]Proc{}}
}

// Sample takes a new reading: CPU % from each process's processor time since the last sample over the wall time and
// the processors, GPU % as given (pid → %). Each limit has its own streak, which ends as soon as a sample is under it.
func (w *Watchdog) Sample(now time.Time, procs []Proc, gpu map[int]float64, cfg Config) {
	w.mu.Lock()
	defer w.mu.Unlock()
	seen := map[pkey]bool{}
	w.procs = make(map[int]Proc, len(procs))
	for _, p := range procs {
		w.procs[p.PID] = p
		k := pkey{p.PID, p.Created}
		seen[k] = true
		t := w.tracks[k]
		if t == nil {
			t = &track{}
			w.tracks[k] = t
		}
		t.proc = p
		t.cpu = 0
		since := now
		if !t.prevAt.IsZero() && now.After(t.prevAt) {
			wall := now.Sub(t.prevAt)
			t.cpu = min(max(float64(p.CPU-t.prevCPU)/float64(wall)/float64(w.NumCPU)*100, 0), 100)
			since = t.prevAt // over during the whole interval
		}
		t.gpu = gpu[p.PID]
		over := func(v float64, limit int, s *time.Time) {
			if v >= float64(limit) && !t.prevAt.IsZero() {
				if s.IsZero() {
					*s = since
				}
			} else {
				*s = time.Time{}
			}
		}
		over(t.cpu, cfg.Watchdog.CPUPercent, &t.cpuSince)
		over(t.gpu, cfg.Watchdog.GPUPercent, &t.gpuSince)
		t.prevCPU, t.prevAt = p.CPU, now
	}
	for k := range w.tracks {
		if !seen[k] {
			delete(w.tracks, k)
		}
	}
}

func (t *track) minutesOver(now time.Time) int {
	m := 0
	for _, s := range []time.Time{t.cpuSince, t.gpuSince} {
		if !s.IsZero() {
			m = max(m, int(now.Sub(s)/time.Minute))
		}
	}
	return m
}

func (t *track) over() bool { return !t.cpuSince.IsZero() || !t.gpuSince.IsZero() }

// hogLocked is t as a Hog.
func (w *Watchdog) hogLocked(t *track, env Env) Hog {
	p := t.proc
	h := Hog{PID: p.PID, Created: p.Created, Name: p.Name, CPU: round1(t.cpu), GPU: round1(t.gpu), MinutesOver: t.minutesOver(env.Now),
		ParentPID: p.PPID, Protected: Protected(p, env.Cfg)}
	h.Watts = round1(t.cpu / 100 * env.Cfg.Watchdog.CPUFullLoadWatts)
	if par, ok := w.procs[p.PPID]; ok && p.PPID != 0 {
		h.ParentName = par.Name
	}
	h.Orphaned = Orphaned(p, w.procs, env.Agents, env.ParentAlive)
	reason, soft := NeverKill(p, env.Cfg, env.Guard)
	h.NeverKill, h.Hard = reason, reason != "" && !soft
	h.Hog = t.over() && h.MinutesOver >= env.Cfg.Watchdog.SustainedMinutes
	if env.Throttled != nil {
		h.Throttled = env.Throttled(p.PID, p.Created)
	}
	if l := w.ladders[pkey{p.PID, p.Created}]; l != nil {
		l.hog = h
		w.withLadder(&h, l)
	}
	return h
}

func (w *Watchdog) withLadder(h *Hog, l *ladder) {
	h.Stage, h.Auto, h.Ends, h.Result = l.stage, l.auto, l.ends, l.result
	h.CanRestart = l.cmdline != "" && l.stage == StageKilled
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

// Hogs lists the processes worth showing: the hogs and those with a ladder first, then the busiest, at most n.
func (w *Watchdog) Hogs(env Env, n int) []Hog {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []Hog
	shown := map[pkey]bool{}
	for k, t := range w.tracks {
		h := w.hogLocked(t, env)
		if h.Hog || w.ladders[k] != nil || h.CPU >= 0.1 || h.GPU >= 0.5 { // the list always names what is busiest, even on a quiet computer
			out = append(out, h)
			shown[k] = true
		}
	}
	for k, l := range w.ladders { // ended processes still show how their ladder ended (killed, failed)
		if !shown[k] {
			h := l.hog
			w.withLadder(&h, l)
			out = append(out, h)
		}
	}
	rank := func(h Hog) int {
		if h.Hog || h.Stage != "" {
			return 0
		}
		return 1
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := rank(out[i]), rank(out[j]); a != b {
			return a < b
		}
		return max(out[i].CPU, out[i].GPU) > max(out[j].CPU, out[j].GPU)
	})
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}

// mayAutoKill says whether the ladder may run by itself for h; limits (kills per hour, one a minute) are checked
// separately when the kill is due.
func mayAutoKill(env Env, h Hog) bool {
	k := env.Cfg.Watchdog.AutoKill
	switch {
	case !k.Enabled:
		return false
	case k.OnlyInAutoMode && !(env.Mode.On && env.Mode.Source == ByAuto):
		return false
	case k.OnlyWhenAway && !env.Away:
		return false
	case h.NeverKill != "":
		return false
	case h.Protected && !(k.KillOrphansOfProtected && h.Orphaned == OrphanYes):
		return false
	}
	return true
}

// killLimitLocked: another automatic kill now would break maxKillsPerHour or "never two in the same minute".
func (w *Watchdog) killLimitLocked(env Env) string {
	w.kills = slices.DeleteFunc(w.kills, func(t time.Time) bool { return env.Now.Sub(t) >= time.Hour })
	switch {
	case len(w.kills) >= env.Cfg.Watchdog.AutoKill.MaxKillsPerHour:
		return fmt.Sprintf("%d kills in the last hour already", len(w.kills))
	case len(w.kills) > 0 && env.Now.Sub(w.kills[len(w.kills)-1]) < time.Minute:
		return "another process was killed less than a minute ago"
	}
	return ""
}

// Tick moves every ladder on (every few seconds; after Sample) and starts new ones for new hogs: in auto mode
// (mayAutoKill) a hog is throttled, then warned about, then closed; otherwise one card asks. A hog the user isn't
// away from (watchdog.onlyWhenAway) gets nothing yet; Windows', services' and Orbit's processes never do.
func (w *Watchdog) Tick(env Env) []Effect {
	w.mu.Lock()
	defer w.mu.Unlock()
	var eff []Effect
	wd := env.Cfg.Watchdog
	k := wd.AutoKill
	for key, t := range w.tracks {
		h := w.hogLocked(t, env)
		l := w.ladders[key]
		if l == nil {
			if !wd.Enabled || !h.Hog || h.Hard || (wd.OnlyWhenAway && !env.Away) || MatchAny(wd.IgnoreList, h.Name) {
				continue
			}
			l = &ladder{at: env.Now, proc: t.proc, hog: h}
			w.ladders[key] = l
			if mayAutoKill(env, h) {
				l.stage, l.auto = StageThrottled, true
				w.withLadder(&h, l)
				eff = append(eff, Effect{Kind: EffThrottle, Hog: h, Auto: true})
			} else {
				l.stage = StageAsked
				w.withLadder(&h, l)
				eff = append(eff, Effect{Kind: EffAsk, Hog: h})
			}
			continue
		}
		l.proc = t.proc
		switch l.stage {
		case StageThrottled:
			if !l.auto {
				continue
			}
			if !t.over() {
				l.stage, l.at = StageResolved, env.Now
				w.withLadder(&h, l)
				eff = append(eff, Effect{Kind: EffResolved, Hog: h, Auto: true})
				continue
			}
			if env.Now.Sub(l.at) < time.Duration(k.ThrottleFirstMinutes)*time.Minute {
				continue
			}
			if !mayAutoKill(env, h) {
				l.stage, l.auto, l.at = StageAsked, false, env.Now
				w.withLadder(&h, l)
				eff = append(eff, Effect{Kind: EffAsk, Hog: h, Note: "Throttling didn't help"})
				continue
			}
			if why := w.killLimitLocked(env); why != "" {
				l.stage, l.auto, l.at = StageAsked, false, env.Now
				w.withLadder(&h, l)
				eff = append(eff, Effect{Kind: EffAsk, Hog: h, Note: "Not killed by itself: " + why})
				continue
			}
			l.stage, l.at, l.ends = StageWarning, env.Now, env.Now.Add(time.Duration(k.WarningSeconds)*time.Second)
			w.withLadder(&h, l)
			eff = append(eff, Effect{Kind: EffWarn, Hog: h, Auto: true})
		case StageWarning:
			switch {
			case !t.over():
				l.stage, l.at, l.ends = StageResolved, env.Now, time.Time{}
				w.withLadder(&h, l)
				eff = append(eff, Effect{Kind: EffHide, Hog: h}, Effect{Kind: EffResolved, Hog: h, Auto: true})
			case !mayAutoKill(env, h): // the user came back (onlyWhenAway), the mode changed, it came to the front…
				l.stage, l.auto, l.at, l.ends = StageAsked, false, env.Now, time.Time{}
				w.withLadder(&h, l)
				eff = append(eff, Effect{Kind: EffAsk, Hog: h, Note: "Countdown cancelled"})
			case !env.Now.Before(l.ends):
				if why := w.killLimitLocked(env); why != "" {
					l.stage, l.auto, l.at, l.ends = StageAsked, false, env.Now, time.Time{}
					w.withLadder(&h, l)
					eff = append(eff, Effect{Kind: EffAsk, Hog: h, Note: "Not killed by itself: " + why})
					continue
				}
				w.kills = append(w.kills, env.Now)
				l.stage, l.at, l.ends = StageClosing, env.Now, time.Time{}
				w.withLadder(&h, l)
				eff = append(eff, Effect{Kind: EffKill, Hog: h, Auto: true})
			}
		}
	}
	// ladders whose process ended by itself: their cards go
	for key, l := range w.ladders {
		if _, ok := w.tracks[key]; ok {
			continue
		}
		switch l.stage {
		case StageAsked, StageConfirm, StageWarning, StageThrottled:
			h := l.hog
			delete(w.ladders, key)
			eff = append(eff, Effect{Kind: EffHide, Hog: h})
		case StageResolved, StageKept, StageIgnored:
			delete(w.ladders, key)
		case StageKilled, StageFailed:
			if env.Now.Sub(l.at) > time.Hour { // the report (and Restart) stays an hour
				delete(w.ladders, key)
			}
		}
	}
	return eff
}

// UserReturned cancels every countdown: each one becomes a normal question card.
func (w *Watchdog) UserReturned(env Env) []Effect {
	w.mu.Lock()
	defer w.mu.Unlock()
	var eff []Effect
	for _, l := range w.ladders {
		if l.stage != StageWarning {
			continue
		}
		l.stage, l.auto, l.at, l.ends = StageAsked, false, env.Now, time.Time{}
		h := l.hog
		w.withLadder(&h, l)
		eff = append(eff, Effect{Kind: EffAsk, Hog: h, Note: "Countdown cancelled: you're back"})
	}
	return eff
}

var (
	// ErrNoHog: no such process is tracked.
	ErrNoHog = errors.New("no such process")
)

// Find is the tracked process pid (the newest if the id was reused), as a Hog.
func (w *Watchdog) Find(pid int, env Env) (Hog, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	k, ok := w.keyLocked(pid)
	if !ok {
		return Hog{}, false
	}
	if t := w.tracks[k]; t != nil {
		return w.hogLocked(t, env), true
	}
	h := w.ladders[k].hog
	w.withLadder(&h, w.ladders[k])
	return h, true
}

func (w *Watchdog) keyLocked(pid int) (pkey, bool) {
	var best pkey
	found := false
	for k := range w.tracks {
		if k.pid == pid && (!found || k.created > best.created) {
			best, found = k, true
		}
	}
	if !found {
		for k := range w.ladders {
			if k.pid == pid && (!found || k.created > best.created) {
				best, found = k, true
			}
		}
	}
	return best, found
}

// Input is a tap (card, phone, dashboard) on hog pid. A kill (or kill tree) not confirmed yet only asks for the
// confirmation (EffConfirm: the second tap); a hard never-kill reason refuses a kill outright.
func (w *Watchdog) Input(pid int, in string, confirmed bool, env Env) ([]Effect, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	k, ok := w.keyLocked(pid)
	if !ok {
		return nil, ErrNoHog
	}
	l := w.ladders[k]
	var h Hog
	if t := w.tracks[k]; t != nil {
		h = w.hogLocked(t, env)
	} else {
		h = l.hog
	}
	if l == nil {
		l = &ladder{at: env.Now, proc: w.tracks[k].proc, hog: h}
		w.ladders[k] = l
	}
	set := func(stage string) {
		l.stage, l.auto, l.at, l.ends = stage, false, env.Now, time.Time{}
		w.withLadder(&h, l)
	}
	gone := w.tracks[k] == nil
	switch in {
	case InThrottle:
		if gone {
			return nil, ErrGone
		}
		set(StageThrottled)
		return []Effect{{Kind: EffHide, Hog: h}, {Kind: EffThrottle, Hog: h}}, nil
	case InKill, InKillTree, InKillNow:
		if gone {
			return nil, ErrGone
		}
		if h.Hard {
			return nil, fmt.Errorf("%s is never killed: %s", h.Name, h.NeverKill)
		}
		if in != InKillNow && !confirmed {
			set(StageConfirm)
			return []Effect{{Kind: EffConfirm, Hog: h, Tree: in == InKillTree}}, nil
		}
		set(StageClosing)
		return []Effect{{Kind: EffHide, Hog: h}, {Kind: EffKill, Hog: h, Tree: in == InKillTree}}, nil
	case InKeep, InCancel:
		set(StageKept)
		return []Effect{{Kind: EffHide, Hog: h}}, nil
	case InAlwaysKeep:
		set(StageKept)
		return []Effect{{Kind: EffHide, Hog: h}, {Kind: EffAddNeverKill, Hog: h}}, nil
	case InIgnore:
		set(StageIgnored)
		return []Effect{{Kind: EffHide, Hog: h}}, nil
	case InAlwaysIgnore:
		set(StageIgnored)
		return []Effect{{Kind: EffHide, Hog: h}, {Kind: EffAddIgnore, Hog: h}}, nil
	case InRestart:
		if l.stage != StageKilled || l.cmdline == "" {
			return nil, errors.New("its command line wasn't saved")
		}
		w.withLadder(&h, l)
		return []Effect{{Kind: EffRestart, Hog: h}}, nil
	}
	return nil, fmt.Errorf("unknown action %q", in)
}

// SetCommand saves the command line read before a kill (for Restart).
func (w *Watchdog) SetCommand(pid int, created int64, cmdline, cwd string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if l := w.ladders[pkey{pid, created}]; l != nil {
		l.cmdline, l.cwd = cmdline, cwd
	}
}

// Command is the saved command line of a killed process.
func (w *Watchdog) Command(pid int, created int64) (cmdline, cwd string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if l := w.ladders[pkey{pid, created}]; l != nil {
		return l.cmdline, l.cwd
	}
	return "", ""
}

// Done records how a kill went and returns the report.
func (w *Watchdog) Done(pid int, created int64, now time.Time, err error, how string) Effect {
	w.mu.Lock()
	defer w.mu.Unlock()
	l := w.ladders[pkey{pid, created}]
	if l == nil {
		l = &ladder{}
		w.ladders[pkey{pid, created}] = l
	}
	l.stage, l.at, l.result = StageKilled, now, how
	if err != nil {
		l.stage, l.result = StageFailed, err.Error()
	}
	h := l.hog
	w.withLadder(&h, l)
	return Effect{Kind: EffReport, Hog: h, Auto: l.auto}
}

// Kill ends one process: politely (its windows are asked to close, or taskkill without /F), then after grace by
// force if it still runs. tree: the process and everything it started, at once and forced. how says what it took.
func (e *Engine) Kill(ctx context.Context, p Proc, tree bool, grace time.Duration) (how string, err error) {
	if e.isOrbit(p) {
		return "", errors.New("Orbithread doesn't end itself")
	}
	if e.Procs.Close == nil || e.Procs.Alive == nil || e.Procs.Terminate == nil {
		return "", ErrUnsupported
	}
	if tree {
		if e.Procs.KillTree == nil {
			return "", ErrUnsupported
		}
		if err := e.Procs.KillTree(p.PID, p.Created); err != nil {
			return "", err
		}
		return "ended it and what it started", nil
	}
	how, err = e.Procs.Close(p.PID, p.Created)
	if errors.Is(err, ErrGone) {
		return "it had ended", nil
	}
	gone := func(d time.Duration) bool {
		deadline := time.Now().Add(d)
		for {
			if !e.Procs.Alive(p.PID, p.Created) {
				return true
			}
			if !time.Now().Before(deadline) {
				return false
			}
			select {
			case <-ctx.Done():
				return false
			case <-time.After(min(250*time.Millisecond, d)):
			}
		}
	}
	if err == nil && gone(grace) {
		return how, nil
	}
	if err := e.Procs.Terminate(p.PID, p.Created); err != nil && !errors.Is(err, ErrGone) {
		return "", err
	}
	if !gone(2 * time.Second) {
		return "", errors.New("it is still running")
	}
	if how == "" {
		return "forced it to end", nil
	}
	return how + ", then forced it to end", nil
}
