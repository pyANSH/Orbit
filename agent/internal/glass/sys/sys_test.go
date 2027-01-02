// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"orbit/internal/glass/core"
)

// fakePC is a computer that only remembers what was done to it.
type fakePC struct {
	mu       sync.Mutex
	to       told
	started  int
	stopped  int
	wins     []win
	front    uintptr
	pinned   []pin
	toasts   []note
	status   string
	mute     bool // reading the notifications fails
	wifi, bt radio
	dnd      bool
	vol      core.Level
	mic      bool
	light    core.Level
	names    int // times app was asked
	did      []string
	fail     error
	slow     time.Duration // how long a write takes
	unread   bool          // nobody answers Windows' question
	listing  time.Duration // how long Windows takes to list the notifications
	lists    int
	refuse   time.Duration // how long Windows takes to remove a notification
	seeing   time.Duration // and to list the networks
	saving   bool
	share    hotspot
	radioed  int // times the radios were asked
	around   wifiSeen
	paired   []core.BTDevice
	deaf     error // reading the devices and the outputs fails
	sounds   []core.Output
	icons    []trayIcon
	noIcons  string
	following,
	scans, wifis, looks, trays int // what a page asked for
}

func (p *fakePC) do(f string, a ...any) error {
	time.Sleep(p.slow)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.did = append(p.did, fmt.Sprintf(f, a...))
	return p.fail
}

func (p *fakePC) done() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := strings.Join(p.did, "; ")
	p.did = nil
	return s
}

func (p *fakePC) set(f func()) { p.mu.Lock(); f(); p.mu.Unlock() }

func (p *fakePC) start(t told) error { p.to = t; p.started++; return nil }
func (p *fakePC) stop()              { p.stopped++ }
func (p *fakePC) windows() ([]win, uintptr) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.wins, p.front
}
func (p *fakePC) pins() []pin { return p.pinned }
func (p *fakePC) app(id, exe string) (string, *core.Image) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.names++
	return "name of " + id, &core.Image{Key: id}
}
func (p *fakePC) notices() ([]note, string, error) {
	p.mu.Lock()
	p.lists++
	was, took := append([]note(nil), p.toasts...), p.listing
	p.mu.Unlock()
	time.Sleep(took)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.status != "allowed" {
		return nil, p.status, nil
	}
	if p.mute {
		return nil, p.status, errRefusedTest
	}
	return was, p.status, nil
}
func (p *fakePC) noticeStatus() string { return p.status }
func (p *fakePC) askNotices(halt <-chan struct{}) (string, error) {
	if p.unread {
		<-halt
		return "unknown", ErrStopped
	}
	p.set(func() { p.status = "allowed" })
	return "allowed", nil
}
func (p *fakePC) radios() (radio, radio, []string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.radioed++
	return p.wifi, p.bt, nil, false
}
func (p *fakePC) focus() (bool, bool) { p.mu.Lock(); defer p.mu.Unlock(); return p.dnd, true }
func (p *fakePC) audio() (core.Level, bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.vol, p.mic, true
}
func (p *fakePC) bright(bool) core.Level { p.mu.Lock(); defer p.mu.Unlock(); return p.light }
func (p *fakePC) net() core.Net          { return core.Net{Kind: "ethernet"} }
func (p *fakePC) battery() *core.Battery { return nil }
func (p *fakePC) recent() []recentFile {
	return []recentFile{{link: "l1", target: `C:\a\b.txt`, at: time.Unix(1000, 0)}}
}
func (p *fakePC) index() []entry { return index("Zed", "Zoom") }

func (p *fakePC) saver() (bool, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.saving, "ms-settings:powersleep"
}
func (p *fakePC) hotspot() hotspot { p.mu.Lock(); defer p.mu.Unlock(); return p.share }
func (p *fakePC) watchWifi(on bool) {
	p.set(func() {
		if p.following = 0; on {
			p.following = 1
		}
	})
}
func (p *fakePC) scanWifi() { p.set(func() { p.scans++ }) }
func (p *fakePC) networks() wifiSeen {
	time.Sleep(p.seeing)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wifis++
	return p.around
}
func (p *fakePC) devices() ([]core.BTDevice, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.looks++
	if p.deaf != nil {
		return nil, p.deaf
	}
	return p.paired, nil
}
func (p *fakePC) outputs() ([]core.Output, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.looks++
	if p.deaf != nil {
		return nil, p.deaf
	}
	return p.sounds, nil
}
func (p *fakePC) tray() ([]trayIcon, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trays++
	return p.icons, p.noIcons
}
func (p *fakePC) setHotspot(on bool) error {
	p.set(func() { p.share.on = on })
	return p.do("hotspot %v", on)
}
func (p *fakePC) joinWifi(n wnet) error       { return p.do("join %s", n.profile) }
func (p *fakePC) leaveWifi(card string) error { return p.do("leave %s", card) }
func (p *fakePC) setOutput(id string) error   { return p.do("output %s", id) }
func (p *fakePC) clickTray(id string, menu bool) error {
	return p.do("tray %s menu %v", id, menu)
}
func (p *fakePC) project() error { return p.do("project") }

func (p *fakePC) launch(s string) error       { return p.do("launch %s", s) }
func (p *fakePC) launchApp(s string) error    { return p.do("app %s", s) }
func (p *fakePC) activate(h uintptr) error    { return p.do("activate %d", h) }
func (p *fakePC) minimize(h uintptr) error    { return p.do("minimize %d", h) }
func (p *fakePC) closeWindow(h uintptr) error { return p.do("close %d", h) }
func (p *fakePC) setRadio(id string, on bool) error {
	p.set(func() {
		if p.fail == nil && id == "bluetooth" {
			p.bt.on = on
		} else if p.fail == nil {
			p.wifi.on = on
		}
	})
	return p.do("radio %s %v", id, on)
}
func (p *fakePC) setFocus(on bool) error       { p.set(func() { p.dnd = on }); return p.do("focus %v", on) }
func (p *fakePC) muteMic(on bool) error        { p.set(func() { p.mic = on }); return p.do("mic %v", on) }
func (p *fakePC) setVolume(v float64) error    { return p.do("volume %.2f", v) }
func (p *fakePC) setBright(v float64) error    { return p.do("bright %.2f", v) }
func (p *fakePC) lock() error                  { return p.do("lock") }
func (p *fakePC) removeNotice(id uint32) error { time.Sleep(p.refuse); return p.do("remove %d", id) }
func (p *fakePC) clearNotices() error          { time.Sleep(p.refuse); return p.do("clear") }

func newFake() *fakePC {
	return &fakePC{status: "allowed", vol: core.Level{Value: 0.5, OK: true}, bt: radio{present: true},
		pinned: []pin{{id: "Files", name: "Files", link: "files.lnk"}, {id: "Edit", name: "Edit", link: "edit.lnk"}},
		wins:   []win{{h: 1, id: "Edit", title: "one"}, {h: 2, id: "Edit", title: "two"}, {h: 3, id: "Term", title: "sh"}}, front: 1,
		toasts: []note{{id: 7, app: "Term", texts: []string{"T", "x"}}, {id: 8, app: "Orbit", texts: []string{"ours"}}, {id: 9, app: "Gone", texts: []string{"G"}}}}
}

// bubble runs f with a started Sys in a bubble where time is made up: nothing waits, and a goroutine that Stop leaves
// behind fails the test.
func bubble(t *testing.T, p *fakePC, f func(s *Sys, changed *atomic.Int32)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := newSys(p, "Orbit")
		var n atomic.Int32
		s.Start(func() { n.Add(1) })
		time.Sleep(3 * time.Second)
		f(s, &n)
		s.Stop()
		s.Stop()
		if p.started != p.stopped {
			t.Errorf("started %d, stopped %d times", p.started, p.stopped)
		}
	})
}

func state(s *Sys) core.State {
	var st core.State
	s.Fill(&st)
	return st
}

func act(t *testing.T, s *Sys, kind, id, arg string, v float64) error {
	t.Helper()
	ok, err := s.Act(core.Action{Kind: kind, ID: id, Arg: arg, Value: v})
	if !ok {
		t.Errorf("%s %s wasn't handled", kind, id)
	}
	return err
}

func TestFill(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		st := core.State{Notices: []core.Notice{{ID: "o"}}, Switches: []core.Switch{{ID: "coding"}}, Cards: []core.Card{{ID: "c"}}}
		s.Fill(&st)
		if ids(st.Apps) != "Files Edit Term" || st.Apps[2].Name != "name of Term" || st.Apps[1].Icon.Key != "Edit" || st.Active != 1 || len(st.Windows) != 3 {
			t.Errorf("apps %+v windows %+v", st.Apps, st.Windows)
		}
		if len(st.Notices) != 3 || len(st.Switches) != 14 || st.Switches[3].ID != "coding" || len(st.Cards) != 1 {
			t.Errorf("notices %d switches %d", len(st.Notices), len(st.Switches))
		}
		if !st.Volume.OK || st.Bright.OK || st.Net.Kind != "ethernet" || len(st.Recent) != 1 || st.Quiet {
			t.Errorf("%+v", st)
		}
		if p.names != 4 { // Files, Edit, Term, Gone: each once, though the notifications name Term as well
			t.Errorf("asked for %d apps", p.names)
		}
		if r := s.Search("z"); len(r) != 2 || r[0].ID != "id:Zed" {
			t.Errorf("%+v", r)
		}
	})
}

// Whoever waits for the first reading gets all of it, but waits no longer than it was told to.
func TestReady(t *testing.T) {
	for _, c := range []struct {
		listing, after time.Duration
		ready          bool
		notices        int
	}{{700 * time.Millisecond, 700 * time.Millisecond, true, 2}, {time.Minute, 2 * time.Second, false, 0}} {
		p := newFake()
		p.listing = c.listing
		synctest.Test(t, func(t *testing.T) {
			s := newSys(p, "Orbit")
			if s.Ready(time.Second) {
				t.Error("ready before it was started")
			}
			s.Start(nil)
			p.to.changed(partWindows) // a window comes to the front before the pins are read
			from := time.Now()
			ready := s.Ready(2 * time.Second)
			st := state(s)
			if took := time.Since(from); ready != c.ready || took != c.after || ids(st.Apps) != "Files Edit Term" || len(st.Notices) != c.notices || st.Net.Kind == "" {
				t.Errorf("listing takes %v: ready %v after %v, apps %q, %d notifications", c.listing, ready, took, ids(st.Apps), len(st.Notices))
			}
			s.Stop()
			if s.Ready(time.Second) {
				t.Error("ready after its end")
			}
		})
	}
}

func TestWindowsByLastUse(t *testing.T) {
	p := newFake()
	pip := win{h: 9, id: "Pip", title: "on top", topmost: true}
	p.wins = append([]win{pip}, p.wins...)
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		order := func() (out []uintptr) {
			for _, w := range state(s).Windows {
				out = append(out, w.HWND)
			}
			return out
		}
		if got := order(); !slices.Equal(got, []uintptr{1, 2, 3, 9}) {
			t.Errorf("at the start: %v", got)
		}
		p.set(func() { p.wins, p.front = []win{pip, p.wins[3], p.wins[1], p.wins[2]}, 3 })
		p.to.changed(partWindows)
		time.Sleep(time.Second)
		if got := order(); !slices.Equal(got, []uintptr{3, 1, 2, 9}) {
			t.Errorf("after a switch: %v", got)
		}
	})
}

func TestChangedOnlyWhenItDiffers(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, n *atomic.Int32) {
		time.Sleep(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute + time.Second)))
		n.Store(0)
		for i := range parts {
			p.to.changed(i)
		}
		time.Sleep(20 * time.Second)
		if n.Load() != 0 {
			t.Errorf("told %d times of nothing", n.Load())
		}
		p.set(func() { p.wins = append([]win(nil), p.wins[1:]...); p.front = 2 })
		for range 50 {
			p.to.changed(partWindows)
		}
		time.Sleep(time.Second)
		if n.Load() != 1 || len(state(s).Windows) != 2 {
			t.Errorf("told %d times, %d windows", n.Load(), len(state(s).Windows))
		}
		n.Store(0)
		time.Sleep(10 * time.Minute)
		if n.Load() != 10 {
			t.Errorf("the clock told %d times in ten minutes", n.Load())
		}
	})
}

func TestFlash(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		p.to.flash(3)
		p.to.flash(99) // no window of ours
		time.Sleep(time.Second)
		if a := state(s).Apps[2]; a.Badge != 0 || !a.Flash {
			t.Errorf("badge %d, flash %v", a.Badge, a.Flash)
		}
		p.set(func() { p.front = 3 })
		p.to.changed(partWindows)
		time.Sleep(time.Second)
		p.set(func() { p.front = 1 })
		p.to.changed(partWindows)
		time.Sleep(time.Second)
		if a := state(s).Apps[2]; a.Badge != 0 || a.Flash {
			t.Errorf("badge %d, flash %v after it was looked at", a.Badge, a.Flash)
		}
		// One of two windows asks: the app has been seen when either comes to the front, but not while it was there already.
		p.to.flash(2)
		time.Sleep(time.Second)
		if !state(s).Apps[1].Flash {
			t.Error("the other window of the app in front asks, and nothing shows it")
		}
		for _, h := range []uintptr{3, 1, 3} {
			p.set(func() { p.front = h })
			p.to.changed(partWindows)
			time.Sleep(time.Second)
		}
		if state(s).Apps[1].Flash {
			t.Error("the app came to the front and still asks")
		}
	})
}

func TestActApps(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		for _, c := range []struct{ kind, id, arg, did, err string }{
			{"app", "Edit", "", "activate 2", ""},         // two windows, one of them in front: the one not used for longer
			{"app", "Edit", "new", "launch edit.lnk", ""}, //
			{"app", "Term", "", "activate 3", ""},
			{"app", "Files", "", "launch files.lnk", ""},
			{"app", `C:\evil.exe`, "", "", "gone"}, // only what the shell shows
			{"window", "2", "", "activate 2", ""},
			{"window", "0x3", "", "activate 3", ""},
			{"window", "77", "", "", "closed"},
			{"window", "x", "", "", "no window"},
			{"closeWindow", "2", "", "close 2", ""},
			{"result", "id:Zed", "", "app id:Zed", ""},
			{"recent", "recent:l1", "", "launch l1", ""},
			{"recent", "recent:C:\\other", "", "", "no longer"},
			{"calendar", "", "", "launch ms-actioncenter:", ""},
		} {
			err := act(t, s, c.kind, c.id, c.arg, 0)
			if got := p.done(); got != c.did || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s %s: did %q, %v", c.kind, c.id, got, err)
			}
		}
		p.fail = errRefusedTest
		if err := act(t, s, "window", "2", "", 0); err != errRefusedTest {
			t.Errorf("a window that refuses: %v", err)
		}
		p.fail = nil
		p.done()
		for _, a := range []core.Action{{Kind: "media", ID: "next"}, {Kind: "card", ID: "c"}, {Kind: "switch", ID: "coding"}, {Kind: "switch", ID: "zzz"},
			{Kind: "notice", ID: "orbit-1"}, {Kind: "noticeButton", ID: "q"}, {Kind: "result", ID: "host:1"}, {Kind: "ask"}, {Kind: ""}} {
			if ok, err := s.Act(a); ok || err != nil {
				t.Errorf("%+v is the host's: %v %v", a, ok, err)
			}
		}
		if d := p.done(); d != "" {
			t.Error(d)
		}
	})
}

// Of several windows an app that isn't in front shows the one used last. The next clicks go through the others, also when
// they come before Windows' list was read again.
func TestClickGoesThroughWindows(t *testing.T) {
	for _, settle := range []time.Duration{0, time.Second} {
		p := newFake()
		p.wins = []win{{h: 1, id: "Edit", title: "one"}, {h: 2, id: "Edit", title: "two"}, {h: 4, id: "Edit", title: "three"}, {h: 3, id: "Term", title: "sh"}}
		bubble(t, p, func(s *Sys, _ *atomic.Int32) {
			front := func(h uintptr) {
				p.set(func() { p.front = h })
				p.to.changed(partWindows)
				time.Sleep(settle)
			}
			for _, h := range []uintptr{1, 4, 2, 3} { // used in this order
				p.set(func() { p.front = h })
				p.to.changed(partWindows)
				time.Sleep(time.Second)
			}
			click := func(id, arg string, want uintptr) {
				t.Helper()
				if err := act(t, s, "app", id, arg, 0); err != nil {
					t.Error(err)
				}
				if got := p.done(); got != fmt.Sprint("activate ", want) {
					t.Errorf("settled %v, %s %q: %s, want window %d", settle, id, arg, got, want)
				}
				front(want)
			}
			click("Edit", "", 2) // the last used
			click("Edit", "", 1) // it is in front: on through the others
			click("Edit", "", 4)
			click("Edit", "", 2)
			click("Edit", "", 1)
			click("Term", "", 3)
			click("Edit", "", 1) // back to where one was
		})
	}
}

// One window comes to the front, and goes away when it is there.
func TestClickOnOneWindow(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		for _, want := range []string{"activate 3", "minimize 3", "activate 3"} {
			if err := act(t, s, "app", "Term", "", 0); err != nil {
				t.Error(err)
			}
			if got := p.done(); got != want {
				t.Errorf("%s, want %s", got, want)
			}
		}
	})
}

var errRefusedTest = errors.New("refused")

func TestActNotices(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		for _, c := range []struct{ kind, id, arg, did string }{
			{"notice", "win:7", "", "activate 3; remove 7"}, // its app is open
			{"notice", "win:9", "", "app Gone; remove 9"},   // it isn't
			{"noticeButton", "win:7", "dismiss", "remove 7"},
			{"clearNotices", "", "", "clear"},
		} {
			if err := act(t, s, c.kind, c.id, c.arg, 0); err != nil {
				t.Error(err)
			}
			if got := p.done(); got != c.did {
				t.Errorf("%s %s: %s", c.kind, c.id, got)
			}
		}
		if act(t, s, "notice", "win:55", "", 0) == nil || act(t, s, "notice", "win:x", "", 0) == nil || p.done() != "" {
			t.Error("a notification that is gone is an error")
		}
		p.set(func() { p.toasts = nil })
		p.to.changed(partNotices)
		time.Sleep(5 * time.Second)
		if n := state(s).Notices; len(n) != 0 {
			t.Errorf("%d left", len(n))
		}
	})
}

// Windows takes seconds for a long list. What is put away goes at once, and a list from before that doesn't bring it back.
func TestNoticeGoesAtOnce(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		p.set(func() { p.listing = 3 * time.Second })
		p.to.changed(partNotices)
		time.Sleep(time.Second) // it is listing, with all of them
		if err := act(t, s, "noticeButton", "win:7", "dismiss", 0); err != nil {
			t.Fatal(err)
		}
		p.set(func() { p.toasts = slices.DeleteFunc(p.toasts, func(n note) bool { return n.id == 7 }) })
		for range 200 {
			if n := state(s).Notices; len(n) != 1 || n[0].ID == "win:7" {
				t.Fatalf("it is still there, or again: %d", len(n))
			}
			time.Sleep(100 * time.Millisecond)
		}
		// The same number for a new one, later.
		p.set(func() { p.toasts = append(p.toasts, note{id: 7, app: "New", texts: []string{"again"}, at: time.Now()}) })
		p.to.changed(partNotices)
		time.Sleep(10 * time.Second)
		if n := state(s).Notices; len(n) != 2 {
			t.Errorf("%d notifications", len(n))
		}
		if err := act(t, s, "clearNotices", "", "", 0); err != nil || len(state(s).Notices) != 0 {
			t.Errorf("%v, %d after clearing", err, len(state(s).Notices))
		}
	})
}

// A PC that never stops telling of changes isn't kept busy with listing all the time.
func TestListingRests(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		p.set(func() { p.listing, p.lists = 2*time.Second, 0 })
		for range 600 {
			p.to.changed(partNotices)
			time.Sleep(100 * time.Millisecond)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.lists < 10 || p.lists > 16 {
			t.Errorf("listed %d times in a minute", p.lists)
		}
	})
}

func TestNoticesDenied(t *testing.T) {
	p := newFake()
	p.status = "denied"
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		if len(state(s).Notices) != 0 || s.NoticeStatus() != "denied" {
			t.Error("denied means none")
		}
		if st, err := s.AskNotices(); st != "allowed" || err != nil {
			t.Error(st, err)
		}
		time.Sleep(5 * time.Second)
		if len(state(s).Notices) != 2 {
			t.Error("allowed now, but nothing was read")
		}
	})
}

func TestNoticesUnread(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		p.set(func() { p.mute, p.toasts = true, p.toasts[:1] })
		p.to.changed(partNotices)
		time.Sleep(3 * time.Second)
		if n := len(state(s).Notices); n != 2 {
			t.Errorf("%d notifications after a reading that failed", n)
		}
		p.set(func() { p.mute = false })
		time.Sleep(62 * time.Second) // tried again on the minute
		if n := len(state(s).Notices); n != 1 {
			t.Errorf("%d notifications", n)
		}
	})
}

func TestActSwitches(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		on := func(id string) bool {
			for _, w := range state(s).Switches {
				if w.ID == id {
					return w.On && !w.Busy
				}
			}
			return false
		}
		for _, c := range []struct {
			id  string
			v   float64
			did string
			on  bool
		}{
			{"bluetooth", 1, "radio bluetooth true", true},
			{"bluetooth", 0, "radio bluetooth false", false},
			{"focus", 1, "focus true", true},
			{"mic", 1, "mic true", true},
			{"lock", 1, "lock", false},
			{"shot", 1, "launch ms-screenclip:", false},
			{"airplane", 1, "launch ms-settings:network-airplanemode", false},
			{"night", 1, "launch ms-settings:nightlight", false},
			{"cast", 1, "launch ms-settings-connectabledevices:devicediscovery", false},
		} {
			if err := act(t, s, "switch", c.id, "", c.v); err != nil {
				t.Errorf("%s: %v", c.id, err)
			}
			if got := p.done(); got != c.did || on(c.id) != c.on {
				t.Errorf("%s: %q, on %v", c.id, got, on(c.id))
			}
		}
		if !state(s).Quiet {
			t.Error("focus keeps the shell quiet")
		}
		if err := act(t, s, "switch", "wifi", "", 1); err == nil || p.done() != "" {
			t.Error("a radio this PC hasn't got")
		}
		p.fail = errRefusedTest
		if err := act(t, s, "switch", "bluetooth", "", 1); err != errRefusedTest || on("bluetooth") {
			t.Errorf("%v", err)
		}
	})
}

func TestBusySwitch(t *testing.T) {
	p := newFake()
	p.slow = time.Second
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		go s.Act(core.Action{Kind: "switch", ID: "focus", Value: 1})
		time.Sleep(500 * time.Millisecond)
		if w := state(s).Switches[2]; w.ID != "focus" || !w.Busy {
			t.Errorf("%+v", w)
		}
		_ = act(t, s, "switch", "focus", "", 0) // an impatient second click
		time.Sleep(time.Second)
		if d := p.done(); d != "focus true" || state(s).Switches[2].Busy {
			t.Error(d)
		}
	})
}

func TestDrag(t *testing.T) {
	p := newFake()
	p.slow = 50 * time.Millisecond
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		if err := act(t, s, "bright", "", "", 0.5); err == nil {
			t.Error("no brightness here")
		}
		var wg sync.WaitGroup
		for i := range 100 { // a second of dragging, one step per 10 ms
			wg.Go(func() { act(t, s, "volume", "", "", float64(i+1)/100) })
			p.set(func() { p.vol.Value = 0.1 }) // Windows still tells the past
			p.to.changed(partAudio)
			time.Sleep(10 * time.Millisecond)
			if v := state(s).Volume.Value; v != float64(i+1)/100 {
				t.Fatalf("step %d: the slider jumped to %v", i, v)
			}
		}
		wg.Wait()
		did := strings.Split(p.done(), "; ")
		if len(did) > 25 || did[len(did)-1] != "volume 1.00" {
			t.Errorf("%d writes, the last %s", len(did), did[len(did)-1])
		}
		p.set(func() { p.vol.Value = 0.8 }) // and then it is Windows' word again
		p.to.changed(partAudio)
		time.Sleep(2 * time.Second)
		if v := state(s).Volume.Value; v != 0.8 {
			t.Errorf("%v", v)
		}
		p.fail = errRefusedTest
		if err := act(t, s, "volume", "", "", 7); err != errRefusedTest || !strings.Contains(p.done(), "volume 1.00") {
			t.Errorf("%v", err)
		}
		time.Sleep(2 * time.Second)
		if v := state(s).Volume.Value; v != 0.8 {
			t.Errorf("after a write that failed: %v", v)
		}
	})
}

func TestStopped(t *testing.T) {
	p := newFake()
	bubble(t, p, func(s *Sys, n *atomic.Int32) {
		s.Start(nil) // already on
		for range 20 {
			s.Stop()
			n.Store(0)
			p.to.changed(partWindows) // Windows' last words
			p.to.flash(1)
			if len(state(s).Notices) != 0 || len(state(s).Apps) != 0 || s.Search("z") != nil {
				t.Fatal("something is kept")
			}
			if err := act(t, s, "app", "Edit", "", 0); err != ErrStopped {
				t.Fatal(err)
			}
			time.Sleep(time.Hour)
			if n.Load() != 0 {
				t.Fatal("told after Stop")
			}
			s.Start(func() { n.Add(1) })
			time.Sleep(time.Second)
			if len(state(s).Apps) != 3 {
				t.Fatal("not started again")
			}
		}
	})
}

// Windows' question may stay open for minutes. The shell can be switched off meanwhile, and who asked hears of it.
func TestStopWhileAsking(t *testing.T) {
	p := newFake()
	p.unread = true
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		got := make(chan error, 1)
		go func() { _, err := s.AskNotices(); got <- err }()
		time.Sleep(time.Second)
		at := time.Now()
		s.Stop()
		if err := <-got; err != ErrStopped || time.Since(at) > time.Second {
			t.Errorf("%v after %v", err, time.Since(at))
		}
	})
}

func TestMutedLevel(t *testing.T) {
	p := newFake()
	p.vol = core.Level{Value: 0.5, OK: true, Muted: true}
	bubble(t, p, func(s *Sys, _ *atomic.Int32) {
		if v := state(s).Volume; v != p.vol {
			t.Errorf("%+v", v)
		}
		if err := act(t, s, "volume", "", "", 0.54); err != nil {
			t.Error(err)
		}
		if v := state(s).Volume; v != (core.Level{Value: 0.54, OK: true}) {
			t.Errorf("after the wheel: %+v", v)
		}
	})
}
