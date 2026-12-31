// SPDX-License-Identifier: GPL-3.0-or-later

// Package run is the glass shell as the agent switches it: one call starts it, changes its style or ends it. It joins
// what Windows shows (sys) with what the agent knows (its Host), the layouts (scene) and the renderer.
package run

import (
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/render"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/sys"
	"orbit/internal/platform"
)

// Status is how the shell is doing.
type Status struct {
	Supported   bool
	Running     bool
	Style       core.Style // the running one; Off without
	Error       string     // why it doesn't run, or what of it doesn't work
	Notices     string     // Windows' notifications: allowed, denied, unknown or sys.Unavailable
	Hotkey      string     // hides the shell and brings it back
	HotkeyError string     // why that key doesn't work
}

// Shell is what the runner needs of render.Shell.
type Shell interface {
	Set(core.Settings)
	Close()
	Done() <-chan struct{}
	Stats() core.Report
}

// system is what it needs of sys.Sys.
type system interface {
	Start(changed func())
	Ready(most time.Duration) bool
	Stop()
	Fill(*core.State)
	Act(core.Action) (bool, error)
	Search(string) []core.Result
	AskNotices() (string, error)
	NoticeStatus() string
}

const (
	allowed     = "allowed"
	unknown     = "unknown"
	noticesPage = "ms-settings:privacy-notifications"
	// noticesAge: whether Windows lets us read notifications is asked again after this long, away from the shell: the
	// answer waits for a listing that is under way.
	noticesAge = 55 * time.Second
	// readyIn: the shell shows itself when Windows has said what is in it, at the latest after this. Until then Windows' own taskbar is there.
	readyIn = 2 * time.Second
)

// Runner runs one shell. The zero value is ready; the agent uses the package's own through Apply, Stop and GetStatus.
type Runner struct {
	// Alone shows only what the Host says: nothing of Windows is read or changed (cmd/orbit-shell's demo).
	Alone bool
	// Scene lays it out; nil is scene.Build (cmd/orbit-shell looks on through it).
	Scene core.Scene
	// OnReport (may be nil) hears the renderer's reports, and OnChange that the Status may be another. Both are called
	// on goroutines of their own.
	OnReport func(core.Report)
	OnChange func()

	// Tests replace these; nil is the real thing.
	open      func(render.Options) (Shell, error)
	newSystem func() (system, error)
	supported func() error
	openPage  func(string) error

	life sync.Mutex // one Apply or Stop at a time
	mu   sync.Mutex // the fields below
	cur  *session
	set  core.Settings
	err  string // why it ended or didn't start
	rep  core.Report
}

// session is one opened shell with what feeds it.
type session struct {
	shell Shell
	host  *joined
	of    core.Host
}

// Supported says why there can't be a shell on this PC, nil when there can.
func (r *Runner) Supported() error {
	if r.supported != nil {
		return r.supported()
	}
	return render.Supported()
}

func (r *Runner) openShell(o render.Options) (Shell, error) {
	if r.open != nil {
		return r.open(o)
	}
	s, err := render.Open(o)
	if err != nil {
		return nil, err // not a nil *Shell in the interface
	}
	return s, nil
}

func (r *Runner) system() (system, error) {
	if r.newSystem != nil {
		return r.newSystem()
	}
	s, err := sys.New()
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Apply makes the shell be as set says: it starts, changes in place or, with the style Off, ends. The same settings
// again do nothing, unless the shell has ended by itself: then it starts again.
func (r *Runner) Apply(set core.Settings, h core.Host) error {
	r.life.Lock()
	defer r.life.Unlock()
	if set.Style == "" || set.Style == core.Off {
		r.close("")
		return nil
	}
	if !core.ValidStyle(string(set.Style)) {
		return errors.New("glass: no style " + string(set.Style))
	}
	if err := r.Supported(); err != nil {
		r.close(err.Error())
		return err
	}
	r.mu.Lock()
	cur, was := r.cur, r.set
	r.mu.Unlock()
	if cur != nil && !ended(cur.shell) && cur.of == h {
		if was != set {
			cur.shell.Set(set)
			r.mu.Lock()
			r.set, r.rep = set, cur.shell.Stats()
			r.mu.Unlock()
			r.changed()
		}
		return nil
	}
	r.close("")
	return r.start(set, h)
}

func (r *Runner) start(set core.Settings, h core.Host) error {
	j := &joined{of: h, page: r.openPage}
	if j.page == nil {
		j.page = platform.OpenPath
	}
	if !r.Alone {
		s, err := r.system()
		if err != nil {
			r.fail(err)
			return err
		}
		j.sys = s
		s.Start(j.changed)
		s.Ready(readyIn)
	}
	r.mu.Lock()
	r.rep = core.Report{}
	r.mu.Unlock()
	draw := r.Scene
	if draw == nil {
		draw = scene.Build
	}
	sh, err := r.openShell(render.Options{Settings: set, Scene: draw, Host: j, OnReport: r.report})
	if err != nil {
		j.end()
		r.fail(err)
		return err
	}
	ses := &session{sh, j, h}
	r.mu.Lock()
	r.cur, r.set, r.err, r.rep = ses, set, "", sh.Stats()
	r.mu.Unlock()
	j.askOnce()
	go r.watch(ses)
	r.changed()
	return nil
}

func ended(s Shell) bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}

// watch cleans up after a shell that closed by itself.
func (r *Runner) watch(ses *session) {
	<-ses.shell.Done()
	r.life.Lock()
	defer r.life.Unlock()
	r.mu.Lock()
	mine := r.cur == ses
	r.mu.Unlock()
	if mine {
		why := ses.shell.Stats().Error
		if why == "" {
			why = "the shell closed"
		}
		r.close(why)
	}
}

func (r *Runner) fail(err error) {
	r.mu.Lock()
	r.err = err.Error()
	r.mu.Unlock()
	log.Printf("glass: the shell doesn't start: %v", err)
	r.changed()
}

// close ends the running shell, if there is one, and keeps why. r.life is held. When it returns no hook, window or reader is
// left, and the taskbar is back; if Explorer didn't take it, the Status says so until the next start.
func (r *Runner) close(why string) {
	r.mu.Lock()
	cur, same := r.cur, r.cur == nil && r.err == why
	r.cur, r.set, r.err = nil, core.Settings{}, why
	r.mu.Unlock()
	if cur != nil {
		cur.shell.Close()
		cur.host.end()
		// Only this one: another reason in Tray is why the taskbar was never hidden, which no longer matters.
		if strings.Contains(cur.shell.Stats().Tray, core.ErrNotBack.Error()) {
			back := strings.TrimPrefix(core.ErrNotBack.Error(), "glass: ")
			if why != "" {
				back = why + "; " + back
			}
			r.mu.Lock()
			r.err = back
			r.mu.Unlock()
		}
	}
	if !same {
		r.changed()
	}
}

// Stop ends the shell and puts the taskbar back.
func (r *Runner) Stop() {
	r.life.Lock()
	defer r.life.Unlock()
	r.close("")
}

func (r *Runner) report(rep core.Report) {
	r.mu.Lock()
	r.rep = rep
	r.mu.Unlock()
	if r.OnReport != nil {
		r.OnReport(rep)
	}
	r.changed()
}

func (r *Runner) changed() {
	if r.OnChange != nil {
		go r.OnChange()
	}
}

// Running is the open shell; nil without.
func (r *Runner) Running() Shell {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur == nil || ended(r.cur.shell) {
		return nil
	}
	return r.cur.shell
}

// Perf is the running shell's record of its own speed; false without one.
func (r *Runner) Perf() (core.PerfReport, bool) {
	if s, ok := r.Running().(interface{ Perf() core.PerfReport }); ok {
		return s.Perf(), true
	}
	return core.PerfReport{}, false
}

// Status is how the shell is doing now.
func (r *Runner) Status() Status {
	r.mu.Lock()
	cur, set, why, rep := r.cur, r.set, r.err, r.rep
	r.mu.Unlock()
	st := Status{Supported: r.Supported() == nil, Style: core.Off, Error: why, Notices: unknown, Hotkey: render.HotkeyName}
	if cur != nil && !ended(cur.shell) {
		st.Running, st.Style, st.HotkeyError = true, set.Style, rep.Hotkey
		var more []string
		for _, s := range []string{rep.Tray, rep.Keys} {
			if s != "" {
				more = append(more, strings.TrimPrefix(s, "glass: "))
			}
		}
		st.Error = strings.Join(more, "; ")
		if cur.host.sys != nil {
			st.Notices = cur.host.access()
		}
	} else if st.Supported && !r.Alone {
		if s, err := r.system(); err == nil {
			st.Notices = s.NoticeStatus()
		}
	}
	return st
}

// AskNotices asks Windows for its notifications. When it says no, only the user can change that: its settings page opens.
func (r *Runner) AskNotices() (string, error) {
	r.mu.Lock()
	cur := r.cur
	r.mu.Unlock()
	if cur != nil && cur.host.sys != nil {
		return cur.host.ask()
	}
	if err := r.Supported(); err != nil {
		return unknown, err
	}
	s, err := r.system()
	if err != nil {
		return unknown, err
	}
	page := r.openPage
	if page == nil {
		page = platform.OpenPath
	}
	return askOrOpen(s, page)
}

func askOrOpen(s system, page func(string) error) (string, error) {
	st, err := s.AskNotices()
	if st == sys.Unavailable || errors.Is(err, sys.ErrStopped) { // no page of Windows' helps there, or nobody waits for one now
		return st, err
	}
	if st != allowed {
		return st, errors.Join(err, page(noticesPage))
	}
	return st, err
}

// ---- the PC and the agent as one Host --------------------------------------------------------------------

type joined struct {
	of   core.Host
	sys  system // nil: Runner.Alone
	page func(string) error

	rec atomic.Pointer[core.Recorder] // the shell's record of its speed; nil before it runs

	mu    sync.Mutex
	tell  func() // the shell's; nil until it watches and after it ended
	over  bool
	may   string // allowed, denied, unknown; "" not asked yet
	mayAt time.Time
	busy  bool
}

func (j *joined) changed() {
	j.mu.Lock()
	tell := j.tell
	j.mu.Unlock()
	if tell != nil {
		tell()
	}
}

// end stops following Windows. Nothing reaches the shell afterwards.
func (j *joined) end() {
	j.mu.Lock()
	j.tell, j.over = nil, true
	j.mu.Unlock()
	if j.sys != nil {
		j.sys.Stop()
	}
}

func (j *joined) Watch(changed func()) func() {
	j.mu.Lock()
	if !j.over {
		j.tell = changed
	}
	j.mu.Unlock()
	stop := j.of.Watch(changed)
	return func() {
		j.mu.Lock()
		j.tell = nil
		j.mu.Unlock()
		stop()
	}
}

// Record gives the shell's record of its speed.
func (j *joined) Record(r *core.Recorder) { j.rec.Store(r) }

func (j *joined) took(c core.Call, from time.Time) {
	if r := j.rec.Load(); r != nil {
		r.Call(c, time.Since(from))
	}
}

func (j *joined) State() core.State {
	from := time.Now()
	st := j.of.State()
	j.took(core.CallAgent, from)
	if st.Now.IsZero() {
		st.Now = time.Now()
	}
	if j.sys == nil {
		return st
	}
	from = time.Now()
	j.sys.Fill(&st)
	j.took(core.CallWindows, from)
	if st.Private { // the host left its own out already; Windows' count and texts are nobody else's business either
		hide(&st)
	}
	say := func(id, line string) { // a new slice: Fill's may be shared
		st.Switches = append(append([]core.Switch{}, st.Switches...), core.Switch{ID: id, Label: "Notifications", Missing: true, Line: line})
	}
	switch j.access() {
	case "denied":
		say(scene.AccessSwitch, "Windows doesn't let Orbithread show them. Allow it in Windows settings")
	case sys.Unavailable:
		say(scene.NoNoticesSwitch, "Windows' own aren't available in the Microsoft Store version")
	}
	return st
}

// hide takes out of the state what others may not see while they may see the screen: Windows' notifications, and in the
// pages, the switches and the net the names of the networks and devices around here and of the other programs' icons. The
// sound outputs only lose their names: the sound can still be switched.
func hide(st *core.State) {
	const why = "Not shown while privacy mode is on"
	st.Notices = nil
	if st.Wifi.Nets != nil {
		st.Wifi.Nets, st.Wifi.Why = nil, why
	}
	if st.Bluetooth != nil {
		st.Bluetooth, st.BluetoothTold.Why = nil, why
	}
	if st.Net.Kind == "wifi" {
		st.Net.Name = ""
	}
	// Fill's slices may be shared.
	st.Switches = slices.Clone(st.Switches)
	for i := range st.Switches {
		if s := &st.Switches[i]; s.ID == "wifi" || s.ID == "bluetooth" {
			s.Line = nameless(s)
		}
	}
	st.Outputs = slices.Clone(st.Outputs)
	for i := range st.Outputs {
		st.Outputs[i].Name = "Output " + strconv.Itoa(i+1)
	}
	st.Tray = slices.Clone(st.Tray)
	for i := range st.Tray {
		st.Tray[i].Name = ""
	}
}

// nameless is a radio's line without what it is connected to. Only the line of one that is on can have that.
func nameless(s *core.Switch) string {
	if !s.On || s.Missing || s.Opens || s.Line == "On" || s.Line == "" {
		return s.Line
	}
	return "Connected"
}

// access is the last known answer. An old one is asked again on the side.
func (j *joined) access() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.busy && !j.over && time.Since(j.mayAt) > noticesAge {
		j.busy = true
		go func() { j.know(j.sys.NoticeStatus()) }()
	}
	if j.may == "" {
		return unknown
	}
	return j.may
}

func (j *joined) know(status string) {
	j.mu.Lock()
	diff := j.may != status
	j.may, j.mayAt, j.busy = status, time.Now(), false
	j.mu.Unlock()
	if diff {
		j.changed()
	}
}

// askOnce asks for the notifications when Windows was never asked: the user has just turned on what shows them.
func (j *joined) askOnce() {
	if j.sys == nil {
		return
	}
	j.mu.Lock()
	j.busy = true
	j.mu.Unlock()
	go func() {
		st := j.sys.NoticeStatus()
		if st == unknown {
			if s, err := j.sys.AskNotices(); errors.Is(err, sys.ErrStopped) {
				return
			} else if err != nil {
				log.Printf("glass: asking for the notifications: %v", err)
			} else {
				st = s
			}
		}
		j.know(st)
	}()
}

func (j *joined) ask() (string, error) {
	st, err := askOrOpen(j.sys, j.page)
	j.know(st)
	return st, err
}

func (j *joined) Act(a core.Action) error {
	if j.sys == nil {
		return j.of.Act(a)
	}
	if a.Kind == "switch" && a.ID == scene.AccessSwitch {
		_, err := j.ask()
		return err
	}
	handled, err := j.sys.Act(a)
	if a.Kind == "clearNotices" { // each its own
		return errors.Join(err, j.of.Act(a))
	}
	if handled {
		return err
	}
	return j.of.Act(a)
}

func (j *joined) Search(q string) []core.Result {
	out := j.of.Search(q)
	if j.sys != nil {
		out = append(append([]core.Result{}, j.sys.Search(q)...), out...)
	}
	return out
}

// ---- the agent's one shell -------------------------------------------------------------------------------

var agent Runner

// OnChange calls f (on a goroutine of its own) whenever GetStatus may be another. Set it before the first Apply.
func OnChange(f func()) { agent.OnChange = f }

func Apply(s core.Settings, h core.Host) error { return agent.Apply(s, h) }
func Stop()                                    { agent.Stop() }
func GetStatus() Status                        { return agent.Status() }
func Perf() (core.PerfReport, bool)            { return agent.Perf() }
func Supported() error                         { return agent.Supported() }
func AskNotices() (string, error)              { return agent.AskNotices() }
