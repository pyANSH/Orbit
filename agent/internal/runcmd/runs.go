// SPDX-License-Identifier: GPL-3.0-or-later

package runcmd

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"time"

	"orbit/internal/config"
)

// A run's state.
const (
	Running  = "running"
	Done     = "done"    // ended with exit code 0
	Failed   = "failed"  // ended with another exit code, or couldn't start
	TimedOut = "timeout" // its time limit ended it
	Stopped  = "stopped" // someone stopped it
)

const (
	// KeepRuns is how many runs of each command are remembered (in memory only; gone when Orbit quits).
	KeepRuns = 5
	// MaxRunning is how many saved commands run at once on this PC, all commands together.
	MaxRunning = 4
)

var (
	// ErrBusy: the command is running already and doesn't allow several runs.
	ErrBusy = errors.New("that command is still running")
	// ErrFull: MaxRunning commands are running.
	ErrFull = errors.New("too many commands are running")
)

// Run is one run of a saved command, as it is now.
type Run struct {
	ID        string    `json:"id"`
	Command   string    `json:"command"` // the saved command's id
	Name      string    `json:"name"`
	State     string    `json:"state"`
	Exit      int       `json:"exit"` // meaningful once it ended (-1: ended without an exit code)
	StartedAt time.Time `json:"startedAt"`
	Ms        int64     `json:"ms"` // how long it ran, or has run so far
	By        string    `json:"by"` // who started it: a device's name, or this PC's
	Output    string    `json:"output"`
	Cut       bool      `json:"cut,omitempty"`
	Error     string    `json:"error,omitempty"` // why it couldn't start

	// ByID is the paired device that started it ("" = this PC). Never sent.
	ByID string `json:"-"`
}

// Proc is a started command with everything it started.
type Proc interface {
	// Wait blocks until it ended and gives its exit code (-1 when it has none: killed, or it never said).
	Wait() int
	// Kill ends it and everything it started that is still running. Safe to call more than once and after it ended
	// (then it does nothing: what a command left running when it ended by itself stays, as after a terminal).
	Kill()
}

// Manager starts saved commands and keeps their last runs.
type Manager struct {
	// Start starts c with its output going to out. Nil = Start (the real thing).
	Start func(c config.SavedCommand, out io.Writer) (Proc, error)
	// Now and After are the clock (time.Now and time.AfterFunc when nil).
	Now   func() time.Time
	After func(d time.Duration, f func()) (stop func() bool)
	// OnEnd is told when a run ended (never with its output).
	OnEnd func(r Run)

	mu      sync.Mutex
	runs    map[string]*run   // by run id
	byCmd   map[string][]*run // by command id, oldest first
	running int
}

type run struct {
	Run
	out     Output
	proc    Proc
	why     string // set before Kill: TimedOut or Stopped
	stopTmr func() bool
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) view(r *run) Run {
	v := r.Run
	v.Output, v.Cut = r.out.Text()
	if v.State == Running {
		v.Ms = m.now().Sub(v.StartedAt).Milliseconds()
	}
	return v
}

func newRunID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Run starts c for by (byID: the paired device, "" for this PC) and returns at once. ErrBusy and ErrFull start
// nothing. A command that couldn't start is a run that failed, with the reason in Error.
func (m *Manager) Run(c config.SavedCommand, by, byID string) (Run, error) {
	start := m.Start
	if start == nil {
		start = Start
	}
	if c.Pull {
		start = pullFirst(start)
	}
	m.mu.Lock()
	if m.runs == nil {
		m.runs, m.byCmd = map[string]*run{}, map[string][]*run{}
	}
	if !c.Several {
		for _, r := range m.byCmd[c.ID] {
			if r.State == Running {
				m.mu.Unlock()
				return Run{}, ErrBusy
			}
		}
	}
	if m.running >= MaxRunning {
		m.mu.Unlock()
		return Run{}, ErrFull
	}
	r := &run{Run: Run{ID: newRunID(), Command: c.ID, Name: c.Name, State: Running, StartedAt: m.now().UTC(), By: by, ByID: byID}}
	r.out.Tail = c.Agents
	m.runs[r.ID] = r
	m.byCmd[c.ID] = append(m.byCmd[c.ID], r)
	m.trim(c.ID)
	m.running++ // counted before it starts: two starts at once can't both take the last place
	m.mu.Unlock()

	proc, err := start(c, &r.out)
	m.mu.Lock()
	if err != nil {
		r.State, r.Exit, r.Error = Failed, -1, err.Error()
		m.running--
		v := m.view(r)
		m.mu.Unlock()
		m.ended(v)
		return v, nil
	}
	r.proc = proc
	after := m.After
	if after == nil {
		after = func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }
	}
	r.stopTmr = after(time.Duration(c.Timeout())*time.Second, func() { m.kill(r.ID, TimedOut, nil) })
	if r.why != "" { // stopped (Forget, StopAll) while it was starting
		go proc.Kill()
	}
	v := m.view(r)
	m.mu.Unlock()

	go func() {
		code := proc.Wait()
		m.mu.Lock()
		r.stopTmr()
		switch {
		case r.why != "":
			r.State = r.why
		case code == 0:
			r.State = Done
		default:
			r.State = Failed
		}
		r.Exit = code
		r.Ms = m.now().Sub(r.StartedAt).Milliseconds()
		m.running--
		v := m.view(r)
		m.mu.Unlock()
		m.ended(v)
	}()
	return v, nil
}

func (m *Manager) ended(v Run) {
	if m.OnEnd != nil {
		v.Output = ""
		m.OnEnd(v)
	}
}

// trim forgets the oldest ended runs of a command past KeepRuns (mu held).
func (m *Manager) trim(cmd string) {
	list := m.byCmd[cmd]
	for i := 0; len(list) > KeepRuns && i < len(list); {
		if list[i].State == Running {
			i++
			continue
		}
		delete(m.runs, list[i].ID)
		list = append(list[:i:i], list[i+1:]...)
	}
	m.byCmd[cmd] = list
}

// kill ends a running run for the reason why; may says whether this caller is allowed to (nil = yes).
func (m *Manager) kill(id, why string, may func(Run) bool) bool {
	m.mu.Lock()
	r := m.runs[id]
	if r == nil || r.State != Running || may != nil && !may(r.Run) {
		m.mu.Unlock()
		return false
	}
	if r.why == "" {
		r.why = why
	}
	proc := r.proc
	m.mu.Unlock()
	if proc != nil {
		proc.Kill()
	}
	return true
}

// Stop ends the run id when it is running and may allows it; false when there was nothing to stop.
func (m *Manager) Stop(id string, may func(Run) bool) bool { return m.kill(id, Stopped, may) }

// StopWhere stops every running run that match picks (a command that was deleted, a device that was unpaired, the
// feature turned off).
func (m *Manager) StopWhere(match func(Run) bool) {
	m.mu.Lock()
	var ids []string
	for id, r := range m.runs {
		if r.State == Running && match(r.Run) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.kill(id, Stopped, nil)
	}
}

// Running is how many commands are running now.
func (m *Manager) Running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// Get is the run id as it is now.
func (m *Manager) Get(id string) (Run, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[id]
	if r == nil {
		return Run{}, false
	}
	return m.view(r), true
}

// Runs are the remembered runs of a command, newest first.
func (m *Manager) Runs(cmd string) []Run {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.byCmd[cmd]
	out := make([]Run, 0, len(list))
	for i := len(list) - 1; i >= 0; i-- {
		out = append(out, m.view(list[i]))
	}
	return out
}

// Last is a command's newest run, without its output (a list shows the state only).
func (m *Manager) Last(cmd string) (Run, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.byCmd[cmd]
	if len(list) == 0 {
		return Run{}, false
	}
	v := m.view(list[len(list)-1])
	v.Output = ""
	return v, true
}

// Forget stops a command's runs and drops what was kept of them (the command was deleted or changed).
func (m *Manager) Forget(cmd string) {
	m.StopWhere(func(r Run) bool { return r.Command == cmd })
	m.mu.Lock()
	for _, r := range m.byCmd[cmd] {
		if r.State != Running { // one still ending keeps its entry until it has; trim takes it later
			delete(m.runs, r.ID)
		}
	}
	list := m.byCmd[cmd][:0:0]
	for _, r := range m.byCmd[cmd] {
		if r.State == Running {
			list = append(list, r)
		}
	}
	if len(list) == 0 {
		delete(m.byCmd, cmd)
	} else {
		m.byCmd[cmd] = list
	}
	m.mu.Unlock()
}
