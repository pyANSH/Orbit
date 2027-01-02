// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

// Command orbit-shell runs the real glass shell (docs/SHELL.md) with made-up content, to look at it, to check what it
// does to Windows and to measure it. It is for development and never packaged. It reads neither the user's Orbithread
// settings nor anything of theirs, and keeps the taskbar's restore marker in the -data folder.
//
//	orbit-shell -style float                    shows it until Ctrl+C
//	orbit-shell -check styles|taskbar|idle|frames
//	orbit-shell -check styles -rest clear       the same with another way to rest, here with a window of its own in the style's place
//	orbit-shell -check frames -slow             the same as on a PC a quarter as fast
//	orbit-shell -check uninstall -guard OrbitGuard.exe
//	orbit-shell -shot DIR                       pictures of every style, at rest, open, and its other panels
//	orbit-shell -tour DIR                       a film of every style, as JPEG frames
//
// The work is done by a second process of the same program. The first one only watches: however the other ends, also
// killed or stuck, the first puts the Windows taskbar back.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/render"
	"orbit/internal/glass/run"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
)

var (
	check = flag.String("check", "", "styles, taskbar, uninstall, idle or frames")
	shot  = flag.String("shot", "", "save pictures of every style in this folder")
	style = flag.String("style", "float", "the style to show, or to check alone")
	only  = flag.Bool("only", false, "check or picture -style alone")
	data  = flag.String("data", "", "where the taskbar's restore marker is kept (default: a new temporary folder)")
	guard = flag.String("guard", "", "cmd/orbit-guard's exe, for -check uninstall")
	slow  = flag.Bool("slow", false, "slow the shell down to a quarter, for -check frames and idle")
	rest  = flag.String("rest", "notch", "what a style shows at rest: notch, small, always, none or clear")
	child = flag.String("child", "", "what the watched process does (for the program itself)")
)

func main() {
	flag.Parse()
	if flag.NArg() > 0 || !core.ValidStyle(*style) || !core.ValidRest(*rest) {
		flag.Usage()
		os.Exit(2)
	}
	if *data == "" {
		d, err := os.MkdirTemp("", "orbit-shell-")
		if err != nil {
			fail(err)
		}
		*data = d
	}
	dir, err := filepath.Abs(*data)
	if err != nil {
		fail(err)
	}
	*data = dir
	if *child != "" {
		os.Exit(work())
	}
	os.Exit(watch())
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "orbit-shell:", err)
	os.Exit(1)
}

// say prints one JSON line.
func say(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		fail(err)
	}
	fmt.Println(string(b))
}

func styles() []core.Style {
	if *only {
		return []core.Style{core.Style(*style)}
	}
	return core.Styles()[1:]
}

// ---- the watching process --------------------------------------------------------------------------------

func watch() (code int) {
	perMonitor()
	if err := core.RecoverTaskbar(*data); err != nil { // of a run before this one
		fail(err)
	}
	if err := putStateBack(); err != nil {
		fail(err)
	}
	before := look()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM) // SIGTERM: the console window is closed
	defer func() {
		if err := core.RecoverTaskbar(*data); err != nil {
			fmt.Fprintln(os.Stderr, "orbit-shell: the taskbar:", err)
			code = 1
		}
		if after := settle(before); !after.whole(before) {
			fmt.Fprintf(os.Stderr, "orbit-shell: the taskbar isn't as it was: %+v, was %+v\n", after, before)
			code = 1
		}
	}()
	switch {
	case *check == "taskbar":
		time.AfterFunc(taskbarLimit, func() { stop <- os.Interrupt })
		return checkTaskbar(before, stop)
	case *check == "uninstall":
		return checkUninstall(before, stop)
	case *check == "styles" || *check == "idle" || *check == "frames":
		for _, s := range styles() { // each in a process of its own: its memory is its own
			if c := runChild(*check, s, 3*time.Minute, stop); c != 0 {
				code = 1
				if c == interrupted {
					return 1
				}
			}
		}
		return code
	case *check != "":
		fmt.Fprintln(os.Stderr, "orbit-shell: -check is styles, taskbar, uninstall, idle or frames")
		return 2
	case *shot != "":
		for _, s := range styles() {
			if runChild("shot", s, 90*time.Second, stop) != 0 {
				return 1
			}
		}
		return 0
	case *tour != "":
		for _, s := range styles() {
			if runChild("tour", s, 60*time.Second, stop) != 0 {
				return 1
			}
		}
		return 0
	}
	return runChild("show", core.Style(*style), 24*time.Hour, stop)
}

const interrupted = 130

// proc is a watched process. It ends when its input does, so it doesn't outlive this one.
type proc struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	lines chan string // what it says, when asked for
	done  chan struct{}
}

func startChild(what string, s core.Style, listen bool) (*proc, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	args := []string{"-child", what, "-style", string(s), "-data", *data, "-rest", *rest}
	if *slow {
		args = append(args, "-slow")
	}
	if *shot != "" {
		args = append(args, "-shot", *shot)
	}
	if *tour != "" {
		args = append(args, "-tour", *tour)
	}
	p := &proc{cmd: exec.Command(exe, args...), lines: make(chan string, 16), done: make(chan struct{})}
	p.cmd.Stderr = os.Stderr
	if p.in, err = p.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	var out io.ReadCloser
	if listen {
		if out, err = p.cmd.StdoutPipe(); err != nil {
			return nil, err
		}
	} else {
		p.cmd.Stdout = os.Stdout
	}
	if err := p.cmd.Start(); err != nil {
		return nil, err
	}
	if *slow {
		if _, err := slowDown(p.cmd.Process.Pid, p.done); err != nil {
			p.cmd.Process.Kill()
			p.cmd.Wait()
			return nil, err
		}
	}
	go func() {
		if out != nil {
			for sc := bufio.NewScanner(out); sc.Scan(); {
				p.lines <- strings.TrimSpace(sc.Text())
			}
			close(p.lines)
		}
		p.cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// end asks the process to end and kills it when it doesn't.
func (p *proc) end() int {
	p.in.Close()
	select {
	case <-p.done:
	case <-time.After(10 * time.Second):
		fmt.Fprintln(os.Stderr, "orbit-shell: it hangs, killed")
		p.cmd.Process.Kill()
		<-p.done
		return 1
	}
	return p.cmd.ProcessState.ExitCode()
}

func runChild(what string, s core.Style, limit time.Duration, stop <-chan os.Signal) int {
	p, err := startChild(what, s, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "orbit-shell:", err)
		return 1
	}
	select {
	case <-p.done:
		return p.cmd.ProcessState.ExitCode()
	case <-stop:
		p.end()
		return interrupted
	case <-time.After(limit):
		fmt.Fprintf(os.Stderr, "orbit-shell: %s %s took over %v\n", what, s, limit)
		p.end()
		return 1
	}
}

// ---- the taskbar ------------------------------------------------------------------------------------------

const taskbarLimit = 4 * time.Minute

type taskbarResult struct {
	Check    string        `json:"check"`
	OK       bool          `json:"ok"`
	Monitors int           `json:"monitors"`
	Taskbars int           `json:"taskbars"`
	State    uint32        `json:"state"` // ABM_GETSTATE before the check: 1 hides itself
	Explorer uint32        `json:"explorerPid"`
	Passes   []taskbarPass `json:"passes,omitempty"`
	steps
}

// steps are what a check found as it should be, and what not.
type steps struct {
	Steps  []string `json:"steps,omitempty"`
	Failed []string `json:"failed,omitempty"`
}

// taskbarPass is the whole check for one setting of the taskbar: the PC's own, and always shown.
type taskbarPass struct {
	Taskbar string `json:"taskbar"`
	State   uint32 `json:"state"`
	Strip   int32  `json:"strip"` // px of the screen the taskbar keeps from maximised windows before the shell comes
	steps
}

func (r *steps) step(before bars, stop <-chan os.Signal, name string, ok func(bars) bool) bool {
	bad := func(format string, a ...any) bool {
		r.Failed = append(r.Failed, fmt.Sprintf(format, a...))
		return false
	}
	var now bars
	for range 60 { // Explorer does it in its own time
		if now = look(); now.pid != before.pid {
			return bad("%s: explorer.exe is another process, %d instead of %d", name, now.pid, before.pid)
		}
		if ok(now) {
			r.Steps = append(r.Steps, name)
			return true
		}
		select {
		case <-stop:
			return bad("stopped")
		case <-time.After(50 * time.Millisecond):
		}
	}
	return bad("%s: %+v", name, now)
}

// stateFile has what the taskbar was set to while the check has it set otherwise, and the folder with the shell's own marker.
// Its place is the same for every run: when this one is killed with its shell, the next one puts both back.
func stateFile() string { return filepath.Join(os.TempDir(), "orbit-shell-taskbar-state") }

// putStateBack undoes what a check changed; without the file there is nothing to undo.
func putStateBack() error {
	b, err := os.ReadFile(stateFile())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	was, dir, _ := strings.Cut(string(b), " ")
	state, err := strconv.ParseUint(was, 10, 32)
	if err != nil {
		return fmt.Errorf("%s: %w", stateFile(), err)
	}
	if err := core.RecoverTaskbar(dir); err != nil {
		return err
	}
	for range 60 {
		if look().state == uint32(state) {
			return os.Remove(stateFile())
		}
		setTaskbar(uint32(state))
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("Windows doesn't take the taskbar's own setting back")
}

// checkTaskbar runs the check twice: with the taskbar as this PC has it, and always shown.
func checkTaskbar(before bars, stop <-chan os.Signal) (code int) {
	r := taskbarResult{Check: "taskbar", Monitors: monitors(), Taskbars: len(before.shown), State: before.state, Explorer: before.pid}
	bad := func(format string, a ...any) int {
		r.Failed = append(r.Failed, fmt.Sprintf(format, a...))
		return 1
	}
	defer func() {
		if err := putStateBack(); err != nil {
			code = bad("%v", err)
		} else if after := settle(before); !after.whole(before) {
			code = bad("after the check it is %+v, was %+v", after, before)
		}
		r.OK = code == 0
		say(r)
	}()
	if len(before.shown) == 0 || before.pid == 0 {
		return bad("Windows has no taskbar now")
	}
	for i, on := range before.shown {
		if !on {
			return bad("taskbar %d is hidden already: something else hides it", i+1)
		}
	}
	pass := func(name string, now bars) int {
		mon, _ := primary()
		p := taskbarPass{Taskbar: name, State: now.state, Strip: mon.b - mon.t - (now.work.b - now.work.t) + mon.r - mon.l - (now.work.r - now.work.l)}
		c := p.run(now, stop)
		r.Passes = append(r.Passes, p)
		if len(p.Failed) > 0 {
			return bad("%s: %s", name, strings.Join(p.Failed, "; "))
		}
		return c
	}
	if c := pass("as this PC has it", before); c != 0 {
		return c
	}
	if err := os.WriteFile(stateFile(), fmt.Appendf(nil, "%d %s", before.state, *data), 0o600); err != nil {
		return bad("%v", err)
	}
	setTaskbar(before.state &^ absAutoHide)
	var now bars
	mon, _ := primary()
	for range 60 { // its strip is reserved when Explorer has done it
		if now = look(); now.state&absAutoHide == 0 && now.work != mon {
			break
		}
		select {
		case <-stop:
			return bad("stopped")
		case <-time.After(50 * time.Millisecond):
		}
	}
	if now.state&absAutoHide != 0 || now.work == mon {
		return bad("Windows doesn't keep the taskbar shown: %+v", now)
	}
	return pass("always shown", now)
}

// run is one pass; before is how the taskbar has to be again after every way the shell ends.
func (r *taskbarPass) run(before bars, stop <-chan os.Signal) int {
	bad := func(format string, a ...any) int {
		r.Failed = append(r.Failed, fmt.Sprintf(format, a...))
		return 1
	}
	step := func(name string, ok func(bars) bool) bool { return r.step(before, stop, name, ok) }
	hidden := func(b bars) bool { // and its strip is the windows' too: a maximised one reaches all four edges
		mon, _ := primary()
		return b.hidden() && len(b.shown) == len(before.shown) && b.work == mon && maximised().covers(mon)
	}
	asBefore := func(b bars) bool { return b.whole(before) }
	tell := func(p *proc, cmd, want string) bool {
		if cmd != "" {
			fmt.Fprintln(p.in, cmd)
		}
		select {
		case l := <-p.lines:
			if l == want {
				return true
			}
			bad("the shell said %q, not %q", l, want)
		case <-stop:
			bad("stopped")
		case <-time.After(20 * time.Second):
			bad("the shell didn't say %q", want)
		}
		return false
	}

	p, err := startChild("hold", core.Float, true)
	if err != nil {
		return bad("%v", err)
	}
	ok := tell(p, "", "float") && step("float: hidden on every monitor, a maximised window has the whole screen", hidden) &&
		tell(p, "bar", "bar") && step("bar: the same", hidden) &&
		tell(p, "rail", "rail") && step("rail: the same", hidden) &&
		tell(p, "off", "off") && step("off: as before", asBefore) &&
		tell(p, "hub", "hub") && step("hub, on again: the same", hidden)
	if c := p.end(); c != 0 {
		return bad("the shell ended with %d", c)
	}
	if !ok || !step("quit: as before", asBefore) {
		return 1
	}

	if p, err = startChild("hold", core.Float, true); err != nil {
		return bad("%v", err)
	}
	if !tell(p, "", "float") || !step("on: hidden", hidden) {
		p.end()
		return 1
	}
	p.cmd.Process.Kill() // TerminateProcess
	<-p.done
	// Nothing of ours runs now, and Windows may show the taskbar by itself. What has to be there is the marker, for the next start to put it all back.
	if !step("killed: the setting is left, with the marker", func(b bars) bool { return b.state&absAutoHide != 0 && hasMarker() }) {
		return 1
	}
	if p, err = startChild("start", core.Off, true); err != nil { // what the agent does first at every start
		return bad("%v", err)
	}
	ok = tell(p, "", "started")
	if c := p.end(); c != 0 {
		return bad("the next start ended with %d", c)
	}
	if !ok || !step("the next start: as before", asBefore) {
		return 1
	}
	if hasMarker() {
		return bad("the marker is still there")
	}
	return 0
}

func hasMarker() bool {
	m, _ := filepath.Glob(filepath.Join(*data, "glass-taskbar.json"))
	return len(m) == 1
}

// ---- the working process ----------------------------------------------------------------------------------

func work() int {
	perMonitor()
	if strings.HasPrefix(*child, "packaged") {
		return workPackaged()
	}
	eof := make(chan struct{})
	cmds := make(chan string)
	go func() { // the watching process is gone when our input ends
		for sc := bufio.NewScanner(os.Stdin); sc.Scan(); {
			cmds <- strings.TrimSpace(sc.Text())
		}
		close(eof)
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	if *child == "start" {
		if err := core.RecoverTaskbar(*data); err != nil {
			fail(err)
		}
		fmt.Println("started")
		<-eof
		return 0
	}

	w := &worker{seen: &onlooker{ever: map[string]bool{}}}
	w.Alone, w.Scene = true, w.seen.scene
	defer w.Stop()
	quit := make(chan struct{})
	go func() {
		select {
		case <-stop:
		case <-eof:
		}
		close(quit)
	}()
	s := core.Style(*style)
	switch *child {
	case "show", "hold":
		if err := w.open(s, true); err != nil {
			fmt.Fprintln(os.Stderr, "orbit-shell:", err)
			return 1
		}
		if *child == "hold" {
			fmt.Println(s)
		} else {
			fmt.Printf("%s. %s hides it and brings it back, Ctrl+C ends it.\n", s, render.HotkeyName)
		}
		for {
			select {
			case <-quit:
				return 0
			case c := <-cmds:
				if err := w.open(core.Style(c), true); err != nil {
					fmt.Fprintln(os.Stderr, "orbit-shell:", err)
					return 1
				}
				fmt.Println(c)
			}
		}
	}
	jobs := map[string]func(core.Style) error{"styles": w.styles, "idle": w.idle, "frames": w.frames, "shot": w.shoot, "tour": w.tour}
	job := jobs[*child]
	if job == nil {
		return 2
	}
	done := make(chan error, 1)
	go func() { done <- job(s) }()
	select {
	case err := <-done:
		if err != nil {
			fmt.Fprintf(os.Stderr, "orbit-shell: %s %s: %v\n", *child, s, err)
			return 1
		}
		return 0
	case <-quit:
		return 1
	}
}

type worker struct {
	run.Runner
	seen *onlooker
	host demoHost
}

func (w *worker) open(s core.Style, hideTaskbar bool) error {
	if w.host.start.IsZero() {
		w.host.start = time.Now()
	}
	if err := w.Apply(core.Settings{Style: s, Rest: core.Rest(*rest), HideTaskbar: hideTaskbar, Dir: *data, Guard: *guard}, &w.host); err != nil {
		return err
	}
	if r := w.shell(); r != nil && r.Stats().Error != "" {
		return errors.New(r.Stats().Error)
	}
	if st := w.Status(); s != core.Off && st.Error != "" {
		return errors.New(st.Error)
	}
	return nil
}

func (w *worker) shell() *render.Shell {
	s, _ := w.Running().(*render.Shell)
	return s
}

// demoHost has the mockups' content and does nothing with a click.
type demoHost struct {
	start   time.Time
	heavy   bool        // as much content as a PC in use has: speed is measured with it
	silent  atomic.Bool // nothing plays: no music bars move
	changed atomic.Pointer[func()]

	mu    sync.Mutex
	pages map[string]int // how often it was told that a page came, or went
}

// told is how often the shell said that a page came into sight (1) or left it (0).
func (h *demoHost) told(page string, on float64) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pages[fmt.Sprint(page, on)]
}

// play starts or stops the music.
func (h *demoHost) play(on bool) {
	h.silent.Store(!on)
	if f := h.changed.Load(); f != nil {
		(*f)()
	}
}

func (h *demoHost) State() core.State {
	content := demo.State
	if h.heavy {
		content = demo.Heavy
	}
	st := content(h.start) // as of the start: notifications get older as they do
	st.Now = time.Now()
	if h.silent.Load() {
		m := *st.Media
		m.Playing = false
		st.Media = &m
	}
	return st
}
func (h *demoHost) Watch(f func()) func() { h.changed.Store(&f); return func() {} }
func (h *demoHost) Act(a core.Action) error {
	if a.Kind == "page" {
		h.mu.Lock()
		if h.pages == nil {
			h.pages = map[string]int{}
		}
		h.pages[fmt.Sprint(a.ID, a.Value)]++
		h.mu.Unlock()
	}
	if *child == "show" {
		fmt.Println(a.Kind, a.ID, a.Arg)
	}
	return nil
}
func (h *demoHost) Search(q string) []core.Result {
	return []core.Result{{ID: "files", Icon: "expand", Title: "Files", Line: "App"}, {ID: "photos", Icon: "expand", Title: "Photos", Line: "App"}}
}

// onlooker keeps what the renderer drew last on the screen, not what it made ahead.
type onlooker struct {
	mu     sync.Mutex
	screen core.Screen
	ui     core.UI
	frame  core.Frame
	fly    string          // the app whose name and windows show when the panel for them is opened without the pointer
	ever   map[string]bool // panels that were open since it was asked last
}

func (o *onlooker) scene(set core.Settings, sc core.Screen, st core.State, ui core.UI) core.Frame {
	if ui.Ahead {
		return scene.Build(set, sc, st, ui)
	}
	o.mu.Lock()
	if ui.FlyApp == "" {
		ui.FlyApp = o.fly
	}
	o.mu.Unlock()
	f := scene.Build(set, sc, st, ui)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.screen, o.ui, o.frame = sc, ui, f
	for _, p := range ui.Open {
		o.ever[p] = true
	}
	return f
}

func (o *onlooker) pointAt(app string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.fly = app
}

func (o *onlooker) now() (core.Screen, core.UI, core.Frame) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.screen, o.ui, o.frame
}

// wasOpen says whether a panel was open since it was asked last.
func (o *onlooker) wasOpen(panel string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	was := o.ever[panel]
	delete(o.ever, panel)
	return was
}
