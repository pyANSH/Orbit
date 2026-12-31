// SPDX-License-Identifier: GPL-3.0-or-later

package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/render"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/sys"
)

type calls struct {
	mu sync.Mutex
	l  []string
}

func (l *calls) add(s string) { l.mu.Lock(); l.l = append(l.l, s); l.mu.Unlock() }
func (l *calls) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.l
	l.l = nil
	return out
}

type fakeShell struct {
	*calls
	opt  render.Options
	mu   sync.Mutex
	rep  core.Report
	done chan struct{}
	once sync.Once
}

func (f *fakeShell) Set(s core.Settings)   { f.add("set " + string(s.Style)) }
func (f *fakeShell) Close()                { f.add("close"); f.end("") }
func (f *fakeShell) Done() <-chan struct{} { return f.done }
func (f *fakeShell) Stats() core.Report    { f.mu.Lock(); defer f.mu.Unlock(); return f.rep }
func (f *fakeShell) end(why string) {
	f.mu.Lock()
	if why != "" {
		f.rep.Error = why
	}
	f.mu.Unlock()
	f.once.Do(func() { close(f.done) })
}

type fakeSys struct {
	*calls
	mu      sync.Mutex
	status  string // NoticeStatus
	err     error  // AskNotices'
	answer  string // AskNotices
	changed func()
	act     func(core.Action) (bool, error) // nil: only app and clearNotices are Windows'
}

func (f *fakeSys) Start(changed func()) {
	f.add("sys on")
	f.mu.Lock()
	f.changed = changed
	f.mu.Unlock()
}
func (f *fakeSys) Ready(time.Duration) bool { f.add("ready"); return true }
func (f *fakeSys) Stop()                    { f.add("sys off") }
func (f *fakeSys) Fill(st *core.State) {
	st.Apps = []core.App{{ID: "files"}}
	st.Switches = append(st.Switches, sysRadios...)
	for _, id := range sysSwitches[2:] {
		st.Switches = append(st.Switches, core.Switch{ID: id})
	}
	st.Notices = append(st.Notices, core.Notice{ID: "win:1", Source: "windows", Title: "Ann", Text: "a secret"})
	st.Wifi, st.Bluetooth = sysWifi, []core.BTDevice{{ID: "b", Name: "Ann's buds"}}
	st.BluetoothTold = core.Told{OK: true}
	st.Outputs, st.OutputsTold = sysOutputs, core.Told{OK: true}
	st.Net = core.Net{Kind: "wifi", Name: "Ann's home", Bars: 3}
	st.Tray, st.TrayWhy = sysTray, "some are missing"
}

// What Windows has while a page is open. It is shared by all states, as the real one's is.
var (
	sysSwitches = []string{"wifi", "bluetooth", "focus", "airplane", "night", "energy", "hotspot", "project", "cast", "accessibility", "shot", "mic", "lock"}
	sysWifi     = core.WifiList{OK: true, Nets: []core.WifiNet{{ID: "n", Name: "Ann's home"}}}
	sysRadios   = []core.Switch{{ID: "wifi", On: true, Line: "Ann's home"}, {ID: "bluetooth", On: true, Line: "Ann's buds, Ann's mouse"}}
	sysOutputs  = []core.Output{{ID: "o1", Name: "Ann's buds", Icon: "headphones", Default: true}, {ID: "o2", Name: "Speakers of Ann"}}
	sysTray     = []core.TrayItem{{ID: "t", Name: "Chat: Ann"}}
)

func (f *fakeSys) Act(a core.Action) (bool, error) {
	f.add("sys " + a.Kind + " " + a.ID)
	if f.act != nil {
		return f.act(a)
	}
	return a.Kind == "app" || a.Kind == "clearNotices", nil
}
func (f *fakeSys) Search(string) []core.Result { return []core.Result{{ID: "app"}} }
func (f *fakeSys) NoticeStatus() string        { f.mu.Lock(); defer f.mu.Unlock(); return f.status }
func (f *fakeSys) AskNotices() (string, error) {
	f.add("ask")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = f.answer
	return f.answer, f.err
}

type fakeHost struct {
	*calls
	private atomic.Bool
}

func (h *fakeHost) State() core.State {
	return core.State{Private: h.private.Load(), Switches: []core.Switch{{ID: "coding"}}}
}
func (h *fakeHost) Watch(func()) func()         { return func() {} }
func (h *fakeHost) Act(a core.Action) error     { h.add("host " + a.Kind + " " + a.ID); return nil }
func (h *fakeHost) Search(string) []core.Result { return []core.Result{{ID: "orbit"}} }

type rig struct {
	*Runner
	*calls
	sys   *fakeSys
	host  *fakeHost
	shell *fakeShell
	fail  error
	pages []string
}

func newRig(status string) *rig {
	l := &calls{}
	g := &rig{calls: l, sys: &fakeSys{calls: l, status: status, answer: "allowed"}, host: &fakeHost{calls: l}}
	g.Runner = &Runner{
		supported: func() error { return nil },
		newSystem: func() (system, error) { return g.sys, nil },
		openPage:  func(p string) error { g.pages = append(g.pages, p); return nil },
		open: func(o render.Options) (Shell, error) {
			l.add("open " + string(o.Settings.Style))
			if g.fail != nil {
				return nil, g.fail
			}
			g.shell = &fakeShell{calls: l, opt: o, done: make(chan struct{})}
			return g.shell, nil
		},
	}
	return g
}

func (g *rig) want(t *testing.T, what string, want ...string) {
	t.Helper()
	if got := g.take(); !slices.Equal(got, want) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

func TestApply(t *testing.T) {
	g := newRig("allowed")
	float := core.Settings{Style: core.Float, HideTaskbar: true, Dir: "d"}
	bar := float
	bar.Style = core.Bar
	apply := func(s core.Settings) {
		t.Helper()
		if err := g.Apply(s, g.host); err != nil {
			t.Fatal(err)
		}
	}
	apply(core.Settings{Style: core.Off})
	g.want(t, "off when it is off")
	apply(float)
	g.want(t, "on", "sys on", "ready", "open float")
	if st := g.Status(); !st.Running || st.Style != core.Float || st.Hotkey == "" {
		t.Errorf("status %+v", st)
	}
	apply(float)
	g.want(t, "the same again")
	apply(bar)
	g.want(t, "another style, in place", "set bar")
	if st := g.Status(); st.Style != core.Bar {
		t.Errorf("status %+v", st)
	}
	apply(core.Settings{Style: core.Off})
	g.want(t, "off", "close", "sys off")
	if st := g.Status(); st.Running || st.Style != core.Off || st.Error != "" {
		t.Errorf("status %+v", st)
	}
	apply(float)
	g.take()
	g.Stop()
	g.Stop()
	g.want(t, "Stop, twice", "close", "sys off")
	if err := g.Apply(core.Settings{Style: "neon"}, g.host); err == nil {
		t.Error("an unknown style was taken")
	}
	g.want(t, "an unknown style")
}

func TestNotSupported(t *testing.T) {
	g := newRig("allowed")
	g.supported = func() error { return errors.New("too old") }
	if err := g.Apply(core.Settings{Style: core.Float}, g.host); err == nil || g.Status().Supported || g.Status().Error != "too old" {
		t.Errorf("%v, %+v", err, g.Status())
	}
	g.want(t, "nothing was started")
}

func TestOpenFails(t *testing.T) {
	g := newRig("allowed")
	g.fail = errors.New("no compositor")
	if err := g.Apply(core.Settings{Style: core.Float}, g.host); err == nil {
		t.Fatal("no error")
	}
	g.want(t, "a failed start leaves nothing", "sys on", "ready", "open float", "sys off")
	if st := g.Status(); st.Running || st.Error != "no compositor" {
		t.Errorf("status %+v", st)
	}
	g.fail = nil
	if err := g.Apply(core.Settings{Style: core.Float}, g.host); err != nil || !g.Status().Running || g.Status().Error != "" {
		t.Errorf("%v, %+v", err, g.Status())
	}
}

func TestShellEndsByItself(t *testing.T) {
	g := newRig("allowed")
	changed := make(chan struct{}, 100)
	g.OnChange = func() { changed <- struct{}{} }
	set := core.Settings{Style: core.Hub}
	if err := g.Apply(set, g.host); err != nil {
		t.Fatal(err)
	}
	g.take()
	g.shell.end("the scene broke")
	eventually(t, "the reason", func() bool { return g.Status().Error == "the scene broke" })
	if g.Status().Running || g.Running() != nil {
		t.Error("still running")
	}
	eventually(t, "Windows isn't followed any more", func() bool { return slices.Contains(g.take(), "sys off") })
	// OnChange runs on a goroutine of its own, so it may come a moment after the status.
	eventually(t, "somebody is told", func() bool { return len(changed) > 0 })
	if err := g.Apply(set, g.host); err != nil || !g.Status().Running {
		t.Errorf("the same settings don't start it again: %v", err)
	}
}

func TestReport(t *testing.T) {
	g := newRig("allowed")
	if err := g.Apply(core.Settings{Style: core.Float, TakeKeys: true}, g.host); err != nil {
		t.Fatal(err)
	}
	g.shell.opt.OnReport(core.Report{Hotkey: "it belongs to another app", Tray: "glass: Windows shows no taskbar", Keys: "no hook"})
	st := g.Status()
	if !st.Running || st.HotkeyError != "it belongs to another app" || st.Error != "Windows shows no taskbar; no hook" {
		t.Errorf("%+v", st)
	}
}

// A taskbar that didn't come back is still said when the shell is off, until a shell starts again. Why it could not be hidden isn't.
func TestTaskbarNotBack(t *testing.T) {
	g := newRig("allowed")
	on := core.Settings{Style: core.Float}
	start := func(tray string) {
		t.Helper()
		if err := g.Apply(on, g.host); err != nil {
			t.Fatal(err)
		}
		if st := g.Status(); !st.Running || st.Error != "" {
			t.Errorf("a new start: %+v", st)
		}
		g.shell.mu.Lock()
		g.shell.rep.Tray = tray
		g.shell.mu.Unlock()
	}
	const back = "Explorer didn't take the taskbar back; the next start tries again"
	start(core.ErrNotBack.Error())
	if err := g.Apply(core.Settings{Style: core.Off}, g.host); err != nil {
		t.Fatal(err)
	}
	if st := g.Status(); st.Running || st.Error != back {
		t.Errorf("off: %+v", st)
	}
	start(core.ErrNotBack.Error())
	g.shell.end("the scene broke")
	eventually(t, "both reasons", func() bool { return g.Status().Error == "the scene broke; "+back })
	start("glass: Windows shows no taskbar")
	g.Stop()
	if st := g.Status(); st.Error != "" {
		t.Errorf("it was never hidden: %+v", st)
	}
}

type measured struct {
	*fakeShell
	r core.PerfReport
}

func (m measured) Perf() core.PerfReport { return m.r }

// The record of the shell's speed: only of one that runs, and it hears how long both parts of the state take.
func TestPerf(t *testing.T) {
	g := newRig("allowed")
	if _, ok := g.Perf(); ok {
		t.Error("a record without a shell")
	}
	open := g.open
	g.open = func(o render.Options) (Shell, error) {
		sh, err := open(o)
		return measured{sh.(*fakeShell), core.PerfReport{Openings: 7}}, err
	}
	if err := g.Apply(core.Settings{Style: core.Float}, g.host); err != nil {
		t.Fatal(err)
	}
	if r, ok := g.Perf(); !ok || r.Openings != 7 {
		t.Errorf("%v %+v", ok, r)
	}
	h := g.shell.opt.Host
	h.State() // without a record there is nowhere to note it
	rec := core.NewRecorder(time.Now())
	h.(interface{ Record(*core.Recorder) }).Record(rec)
	h.State()
	if c := rec.Report(time.Now()).Calls; c["stateAgent"].Count != 1 || c["stateWindows"].Count != 1 {
		t.Errorf("%+v", c)
	}
	g.Stop()
	if _, ok := g.Perf(); ok {
		t.Error("the record of a shell that is off")
	}
}

func TestJoinedHost(t *testing.T) {
	g := newRig("denied")
	g.sys.answer = "denied"
	if err := g.Apply(core.Settings{Style: core.Float}, g.host); err != nil {
		t.Fatal(err)
	}
	h := g.shell.opt.Host
	var tells atomic.Int32
	stop := h.Watch(func() { tells.Add(1) })
	has := func(id string) bool {
		return slices.ContainsFunc(h.State().Switches, func(s core.Switch) bool { return s.ID == id && (id != scene.AccessSwitch || s.Missing) })
	}
	eventually(t, "the refusal is said", func() bool { return has(scene.AccessSwitch) })
	if st := h.State(); len(st.Apps) != 1 || !has("coding") || !has("wifi") || st.Now.IsZero() {
		t.Errorf("state %+v", st)
	}
	if slices.Contains(g.take(), "ask") {
		t.Error("asked again though Windows had said no")
	}
	if g.Status().Notices != "denied" {
		t.Errorf("status %+v", g.Status())
	}
	act := func(kind, id string) {
		t.Helper()
		if err := h.Act(core.Action{Kind: kind, ID: id}); err != nil {
			t.Error(err)
		}
	}
	act("app", "files")
	g.want(t, "Windows' own", "sys app files")
	act("card", "c")
	g.want(t, "the agent's", "sys card c", "host card c")
	act("clearNotices", "")
	g.want(t, "both clear", "sys clearNotices ", "host clearNotices ")
	act("switch", scene.AccessSwitch)
	if g.want(t, "access", "ask"); len(g.pages) != 1 || !strings.Contains(g.pages[0], "privacy-notifications") {
		t.Errorf("pages %q", g.pages)
	}
	if rs := h.Search("x"); len(rs) != 2 || rs[0].ID != "app" {
		t.Errorf("results %+v", rs)
	}
	g.sys.changed()
	stop()
	n := tells.Load()
	if n == 0 {
		t.Error("a change of Windows didn't reach the shell")
	}
	g.sys.changed()
	if tells.Load() != n {
		t.Error("told after it stopped watching")
	}
}

// Windows is asked for the notifications once, when it was never asked, and no page opens by itself.
func TestAsksOnce(t *testing.T) {
	g := newRig("unknown")
	if err := g.Apply(core.Settings{Style: core.Float}, g.host); err != nil {
		t.Fatal(err)
	}
	eventually(t, "allowed", func() bool { return g.Status().Notices == "allowed" })
	if n := len(g.pages); n != 0 {
		t.Errorf("%d pages opened", n)
	}
	asked := 0
	for _, c := range g.take() {
		if c == "ask" {
			asked++
		}
	}
	if asked != 1 {
		t.Errorf("asked %d times", asked)
	}
}

func TestAlone(t *testing.T) {
	g := newRig("denied")
	g.Alone = true
	if err := g.Apply(core.Settings{Style: core.Rail}, g.host); err != nil {
		t.Fatal(err)
	}
	h := g.shell.opt.Host
	if st := h.State(); len(st.Apps) != 0 || len(st.Switches) != 1 {
		t.Errorf("state %+v", st)
	}
	h.Act(core.Action{Kind: "app", ID: "files"})
	g.Stop()
	g.want(t, "Windows is left alone", "open rail", "host app files", "close")
}

// While others may see the screen Windows' notifications stay away as Orbithread's own do, their number too.
func TestPrivate(t *testing.T) {
	g := newRig("allowed")
	if err := g.Apply(core.Settings{Style: core.Rail}, g.host); err != nil {
		t.Fatal(err)
	}
	h := g.shell.opt.Host
	if n := h.State().Notices; len(n) != 1 {
		t.Fatalf("%+v", n)
	}
	g.host.private.Store(true)
	if n := h.State().Notices; len(n) != 0 {
		t.Errorf("in privacy mode: %+v", n)
	}
	// A page that is open names nobody either, and what is shared is left alone.
	if s := fmt.Sprintf("%+v", h.State()); strings.Contains(s, "Ann") {
		t.Error("a name is in the state")
	}
	if st := h.State(); len(st.Tray) != 1 || st.Tray[0].ID != "t" || st.TrayWhy == "" || st.Wifi.Why == "" || !st.Wifi.OK {
		t.Errorf("the pages: %+v %+v", st.Tray, st.Wifi)
	}
	if st := h.State(); st.Bluetooth != nil || st.BluetoothTold.Why == "" || st.Net.Kind != "wifi" || st.Net.Bars != 3 ||
		len(st.Outputs) != 2 || st.Outputs[0].Name == st.Outputs[1].Name || st.Outputs[0].Name == "" || !st.Outputs[0].Default || st.Outputs[1].ID != "o2" {
		t.Errorf("without their names: %+v %+v %+v", st.BluetoothTold, st.Net, st.Outputs)
	}
	for _, page := range []string{core.PageWifi, core.PageBluetooth, core.PageSound} { // and as it is drawn
		st := h.State()
		f := scene.Build(core.Settings{Style: core.Float}, core.Screen{W: 1536, H: 864, Scale: 1.25}, st, core.UI{Open: []string{core.PanelActions}, Page: page})
		b, err := json.Marshal(f)
		if err != nil || !strings.Contains(string(b), "page/head") {
			t.Fatalf("no page %s: %v", page, err)
		}
		if strings.Contains(string(b), "Ann") {
			t.Errorf("a name on the page %s", page)
		}
	}
	for line, want := range map[string]string{"On": "On", "Off": "Off", "No Wi-Fi in this PC": "No Wi-Fi in this PC", "Opens Windows settings": "Opens Windows settings", "Ann": "Connected"} {
		s := core.Switch{Line: line, On: line == "On" || line == "Ann"}
		if got := nameless(&s); got != want {
			t.Errorf("%q becomes %q", line, got)
		}
	}
	g.host.private.Store(false)
	if st := h.State(); len(st.Bluetooth) != 1 || len(st.Wifi.Nets) != 1 || st.Wifi.Why != "" || st.Tray[0].Name == "" || st.Outputs[0].Name != "Ann's buds" ||
		st.BluetoothTold.Why != "" || !strings.Contains(fmt.Sprintf("%+v", st.Switches), "Ann's home") {
		t.Errorf("the pages after it: %+v", st)
	}
	if n := h.State().Notices; len(n) != 1 {
		t.Errorf("after it: %+v", n)
	}
}

// The Microsoft Store version can't have Windows' notifications: it says so, asks nothing and opens no page.
func TestNoNoticesInStore(t *testing.T) {
	g := newRig(sys.Unavailable)
	g.sys.answer = sys.Unavailable
	if err := g.Apply(core.Settings{Style: core.Rail}, g.host); err != nil {
		t.Fatal(err)
	}
	h := g.shell.opt.Host
	eventually(t, "it is said", func() bool {
		return slices.ContainsFunc(h.State().Switches, func(s core.Switch) bool { return s.ID == scene.NoNoticesSwitch && strings.Contains(s.Line, "Store") })
	})
	if slices.ContainsFunc(h.State().Switches, func(s core.Switch) bool { return s.ID == scene.AccessSwitch }) {
		t.Error("it offers to allow them")
	}
	if slices.Contains(g.take(), "ask") {
		t.Error("Windows was asked")
	}
	if st, err := g.AskNotices(); st != sys.Unavailable || err != nil || len(g.pages) != 0 {
		t.Errorf("%s, %v, pages %q", st, err, g.pages)
	}
	if st := g.Status().Notices; st != sys.Unavailable {
		t.Errorf("status %s", st)
	}
}

// The shell went off while the question was open: Windows' page doesn't come up after it.
func TestAskStopped(t *testing.T) {
	g := newRig("unknown")
	g.sys.answer, g.sys.err = "unknown", sys.ErrStopped
	if _, err := g.AskNotices(); !errors.Is(err, sys.ErrStopped) || len(g.pages) != 0 {
		t.Errorf("%v, pages %q", err, g.pages)
	}
}

// Every switch comes through, whatever Windows says about the notifications and whatever is hidden: none may push another out.
func TestAllSwitchesComeThrough(t *testing.T) {
	want := append([]string{"coding"}, sysSwitches...)
	for status, more := range map[string][]string{"allowed": nil, "unknown": nil, "denied": {scene.AccessSwitch}, sys.Unavailable: {scene.NoNoticesSwitch}} {
		g := newRig(status)
		g.sys.answer = status
		if err := g.Apply(core.Settings{Style: core.Float}, g.host); err != nil {
			t.Fatal(err)
		}
		h := g.shell.opt.Host
		eventually(t, "Windows' answer", func() bool { return g.Status().Notices == status })
		for _, private := range []bool{false, true} {
			g.host.private.Store(private)
			for range 3 { // one state must not change the next
				var ids []string
				for _, s := range h.State().Switches {
					ids = append(ids, s.ID)
				}
				if !slices.Equal(ids, append(slices.Clone(want), more...)) {
					t.Fatalf("%s, private %v: %v", status, private, ids)
				}
			}
		}
		g.Stop()
	}
}

// The pages' and the tray's clicks are Windows' part, with its error as it is; what nobody takes ends at the agent.
func TestNewActions(t *testing.T) {
	g := newRig("allowed")
	var got []core.Action
	g.sys.act = func(a core.Action) (bool, error) {
		got = append(got, a)
		if a.Kind == "tray" {
			return true, core.ErrTaskbar
		}
		return a.Kind != "nonsense", nil
	}
	if err := g.Apply(core.Settings{Style: core.Float}, g.host); err != nil {
		t.Fatal(err)
	}
	h := g.shell.opt.Host
	g.take()
	all := []core.Action{{Kind: "page", ID: core.PageWifi, Value: 1}, {Kind: "page", ID: core.PageTray}, {Kind: "wifi", ID: "n", Arg: "connect"}, {Kind: "wifiMore"},
		{Kind: "btDevice", ID: "b"}, {Kind: "btMore"}, {Kind: "output", ID: "o"}, {Kind: "soundMore"}, {Kind: "app", ID: "a", Arg: "show"}, {Kind: "app", ID: "a", Arg: "close"}}
	for _, a := range all {
		if err := h.Act(a); err != nil {
			t.Errorf("%+v: %v", a, err)
		}
	}
	if !slices.Equal(got, all) {
		t.Errorf("Windows' part got %+v", got)
	}
	for _, c := range g.take() {
		if strings.HasPrefix(c, "host") {
			t.Errorf("the agent got %q", c)
		}
	}
	if err := h.Act(core.Action{Kind: "tray", ID: "t", Arg: "menu"}); !errors.Is(err, core.ErrTaskbar) {
		t.Errorf("the taskbar is needed: %v", err)
	}
	g.take()
	h.Act(core.Action{Kind: "nonsense", ID: "x"})
	g.want(t, "nobody's", "sys nonsense x", "host nonsense x")
}
