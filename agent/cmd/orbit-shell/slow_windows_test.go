// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

// The installed Orbithread with the user's own apps, windows and notifications, on a weak laptop: Windows' efficiency mode, a scale
// of 125 % and a quarter of the time (slowDown). It is judged by the record the shell keeps of itself (glass-perf.json), as the user's own
// complaint would be. With ORBIT_SLOW_PLAIN set it runs as fast as this PC is. Off unless ORBIT_INSTALLED_TEST names the exe (installed-slow.sh). It starts the user's Orbithread again and
// again, and shows its panels over the screen. The pointer waits in the middle meanwhile: on the shell it would hold what the test wants to
// see go. At the end all is as it was.

const (
	slowFirst     = 80.0 // ms, 95th percentile
	slowRest      = 500.0
	slowStall     = 50.0
	slowStallKeys = 120.0 // the turn that gives the keyboard back, see where it is judged
	slowIdle      = 0.3   // % of one core for the shell's own threads, by its record
	// The whole process with the shell against without it: a coarse guard for work the record doesn't see (the readers of
	// windows and notifications). The agent's own use moves by 1 to 2 % of a core between two 125 s windows on this PC
	// (3.1 to 4.8 % measured without the shell), so a finer limit here fails by chance.
	slowIdleProcess = 2.5
	slowOpens       = 30
	perfRecord      = "glass-perf.json"
)

func (p *product) record() core.PerfReport {
	p.t.Helper()
	r, err := readRecord()
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

func readRecord() (r core.PerfReport, err error) {
	b, err := os.ReadFile(filepath.Join(platform.DataDir(), perfRecord))
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	return r, err
}

// stands is how long an opening took without the wait at the edge until all of it stood. One that never did took at least as long as it
// was watched: done is false.
func stands(i core.ActJSON) (ms float64, done bool) {
	if i.Rest > 0 && i.Whole > 0 {
		return max(i.Rest, i.Whole) - i.Wait, true
	}
	return max(i.Rest, i.Cut) - i.Wait, false
}

func TestStands(t *testing.T) {
	for _, c := range []struct {
		i    core.ActJSON
		ms   float64
		done bool
	}{
		{core.ActJSON{Wait: 60, Rest: 320, Whole: 330}, 270, true},
		{core.ActJSON{First: 20, Cut: 900}, 900, false},            // closed while it still moved
		{core.ActJSON{First: 20, Rest: 250, Cut: 900}, 900, false}, // it stood, and its letters never came
		{core.ActJSON{First: 20}, 0, false},
	} {
		if ms, done := stands(c.i); ms != c.ms || done != c.done {
			t.Errorf("%+v: %v, %v", c.i, ms, done)
		}
	}
}

// startSlow starts it as on that laptop, but for the slowing itself (whileSlow).
func (p *product) startSlow() uint32 {
	p.t.Helper()
	c := exec.Command(p.exe, "--background")
	if !plainSpeed() {
		c.Env = append(os.Environ(), "ORBIT_GLASS_SLOW="+slowAs)
	}
	c.SysProcAttr = &windows.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
	if err := c.Start(); err != nil {
		p.t.Fatal(err)
	}
	pid := uint32(c.Process.Pid)
	c.Process.Release()
	if p.style() == "off" {
		time.Sleep(5 * time.Second)
		if !plainSpeed() { // with a style on the shell does it
			if err := throttle(pid); err != nil {
				p.t.Fatal(err)
			}
		}
	} else if !within(25*time.Second, func() bool { return len(parts(pid)) == 1 }) {
		p.t.Fatalf("at rest it shows %v", parts(pid))
	}
	return pid
}

const slowAs = "background,scale=1.25"

func plainSpeed() bool { return os.Getenv("ORBIT_SLOW_PLAIN") != "" }

// throttling is what Windows is told of a process's speed (PROCESS_POWER_THROTTLING_STATE).
type throttling struct{ version, control, state uint32 }

// throttle has Windows run another process as the shell does its own with ORBIT_GLASS_SLOW=background (render/throttle_windows.go). That is
// only read when the shell starts: without this, Orbithread without the shell was measured at full speed and with it in the efficiency mode,
// where all that Orbithread does takes more of a core.
func throttle(pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	const speed, timers = 1, 4
	s := throttling{1, speed | timers, speed | timers}
	if err := windows.SetPriorityClass(h, windows.IDLE_PRIORITY_CLASS); err != nil {
		return err
	}
	if r, _, err := procSetProcess.Call(uintptr(h), powerThrottling, uintptr(unsafe.Pointer(&s)), unsafe.Sizeof(s)); r == 0 {
		return err
	}
	return nil
}

func throttles(h windows.Handle) (state uint32, err error) {
	s := throttling{version: 1, control: 5}
	if r, _, err := procGetProcess.Call(uintptr(h), powerThrottling, uintptr(unsafe.Pointer(&s)), unsafe.Sizeof(s)); r == 0 {
		return 0, err
	}
	return s.state, nil
}

const powerThrottling = 4

var (
	procSetProcess  = kernel32.NewProc("SetProcessInformation")
	procGetProcess  = kernel32.NewProc("GetProcessInformation")
	procSystemTimes = kernel32.NewProc("GetSystemTimes")
)

// load is the processor time that this PC, this test and Orbithread have taken so far.
type load struct {
	at          time.Time
	idle, all   time.Duration // of all processors
	test, orbit time.Duration
}

func loadNow(pid uint32) (l load) {
	var idle, kernel, user windows.Filetime // kernel has idle in it
	procSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	of := func(f windows.Filetime) time.Duration {
		return time.Duration(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) * 100
	}
	l = load{at: time.Now(), idle: of(idle), all: of(kernel) + of(user)}
	l.test, _ = cpuOf(windows.GetCurrentProcessId())
	l.orbit, _ = cpuOf(pid)
	return l
}

func (l load) till(n load) string {
	took := float64(max(1, n.at.Sub(l.at)))
	return fmt.Sprintf("the whole PC was %.0f %% busy, this test took %.0f %% of a core, Orbithread %.0f %%",
		100*(1-float64(n.idle-l.idle)/float64(max(1, n.all-l.all))), 100*float64(n.test-l.test)/took, 100*float64(n.orbit-l.orbit)/took)
}

// resting watches what the whole process takes while every second another window comes to the front. It is asked of Windows, so it has the
// threads that read the windows and the notifications too.
type resting struct {
	pid        uint32
	from       time.Time
	was        load
	mu         sync.Mutex
	seen       []cpuAt
	stop       chan struct{}
	gone, over <-chan struct{}
}

func watchRest(pid uint32) *resting {
	r := &resting{pid: pid, stop: make(chan struct{}), was: loadNow(pid)}
	over := make(chan struct{})
	r.gone, r.over, r.from = fronts(r.stop), over, time.Now()
	go func() {
		defer close(over)
		for t := time.NewTicker(250 * time.Millisecond); ; {
			cpu, _ := cpuOf(pid)
			r.mu.Lock()
			r.seen = append(r.seen, cpuAt{time.Now(), cpu})
			r.mu.Unlock()
			select {
			case <-r.stop:
				t.Stop()
				return
			case <-t.C:
			}
		}
	}()
	return r
}

// measure is the k-th measurement (% of one core), and when it was. They overlap: each begins restApart after the one before.
func (r *resting) measure(k int) (percent float64, from, to time.Time, err error) {
	begin := r.from.Add(time.Duration(k) * restApart)
	time.Sleep(time.Until(begin.Add(restFor + time.Second)))
	r.mu.Lock()
	defer r.mu.Unlock()
	return cpuBetween(r.seen, begin, begin.Add(restFor))
}

// end stops it, and says how even the work was: a few bursts are something Orbithread does by itself, an even load comes with the windows.
func (r *resting) end() (string, error) {
	close(r.stop)
	for _, c := range []<-chan struct{}{r.gone, r.over} {
		select {
		case <-c:
		case <-time.After(10 * time.Second):
			return "", errors.New("the windows that come to the front don't stop: a call into Windows hangs")
		}
	}
	var spans []float64
	for at := r.from; ; at = at.Add(5 * time.Second) {
		p, _, _, err := cpuBetween(r.seen, at, at.Add(5*time.Second))
		if err != nil {
			break
		}
		spans = append(spans, p)
	}
	how := r.was.till(loadNow(r.pid))
	if len(spans) > 0 {
		slices.Sort(spans)
		how += fmt.Sprintf("; in spans of 5 s Orbithread took %.1f %% at least, %.1f %% half of the time, %.1f %% at most", spans[0], spans[len(spans)/2], spans[len(spans)-1])
	}
	return how, nil
}

// tap is a click on the shell that leaves the pointer alone.
func tap(pid uint32, x, y int32) bool {
	for _, w := range shellOf(pid) {
		if w.shown && !w.draws && x >= w.r.l && x < w.r.r && y >= w.r.t && y < w.r.b {
			at := uintptr(uint32(uint16(x-w.r.l)) | uint32(uint16(y-w.r.t))<<16)
			procPostMessage.Call(w.h, 0x201, 1, at)
			procPostMessage.Call(w.h, 0x202, 0, at)
			return true
		}
	}
	return false
}

// winKey is what the keyboard hook tells the shell when Win was pressed alone.
func winKey(pid uint32) {
	for _, w := range shellOf(pid) {
		if w.r.r-w.r.l == 1 && w.r.b-w.r.t == 1 {
			procPostMessage.Call(w.h, 0x8002, uintptr(core.KeyToggle), 0)
		}
	}
}

// tabsOf leaves out style B's notch: its place takes the pointer also while the tabs are in, in front of the island, until the pointer comes there.
func tabsOf(l []rect) []rect {
	if len(l) < 2 {
		return l
	}
	return slices.DeleteFunc(slices.Clone(l), func(r rect) bool { return r.b-r.t <= 20 && r.r-r.l > r.b-r.t })
}

// slowParts says whether a style has come in with its parts, and where a click opens its status panel.
func slowParts(s string, l []rect, mon rect) (x, y int32, in bool) {
	if s == "bar" {
		l = tabsOf(l)
	}
	if len(l) == 0 {
		return 0, 0, false
	}
	last := l[len(l)-1]
	y = (last.t + last.b) / 2
	if s == "bar" { // three tabs, the right one with the status: it begins 42 logical px from its left end, after the other programs' arrow
		if len(l) != 3 || l[0].t != mon.t || last.t != mon.t || last.b-last.t < 38 {
			return 0, 0, false
		}
		return last.l + 72*(last.b-last.t)/40, y, true
	}
	return last.l + 60, y, l[0].r-l[0].l > 150
}

// slowAtRest says whether only a style's notch shows.
func slowAtRest(s string, l []rect, mon rect) bool {
	if len(l) != 1 {
		return false
	}
	n := l[0]
	return s == "rail" || n.r-n.l <= 160 && (s != "bar" || n.t == mon.t && n.b-n.t <= 20)
}

func TestSlowParts(t *testing.T) {
	mon := rect{0, 0, 1920, 1080}
	tabs := []rect{{0, 0, 530, 50}, {785, 0, 1135, 50}, {1600, 0, 1920, 50}} // at 125 %
	notch := []rect{{885, 0, 1035, 10}}
	if x, y, in := slowParts("bar", tabs, mon); !in || x != 1690 || y != 25 {
		t.Errorf("the status is at %d, %d, %v", x, y, in)
	}
	if _, _, in := slowParts("bar", []rect{tabs[0], tabs[1], notch[0], tabs[2]}, mon); !in {
		t.Error("the notch's place hides that they are in")
	}
	// Two of the tabs, one that isn't flush, or the notch: not in yet.
	for _, l := range [][]rect{nil, notch, tabs[:2], {tabs[0], tabs[1], notch[0]}, {{0, 1, 530, 51}, tabs[1], tabs[2]}} {
		if _, _, in := slowParts("bar", l, mon); in {
			t.Errorf("%v has come in", l)
		}
	}
	if !slowAtRest("bar", notch, mon) || slowAtRest("bar", tabs, mon) || slowAtRest("bar", tabs[1:2], mon) || slowAtRest("bar", []rect{{885, 2, 1035, 12}}, mon) || slowAtRest("bar", nil, mon) {
		t.Error("B at rest")
	}
	if !slowAtRest("float", []rect{{885, 1070, 1035, 1080}}, mon) || slowAtRest("float", []rect{{700, 980, 1200, 1080}}, mon) {
		t.Error("A at rest")
	}
}

func TestInstalledSlow(t *testing.T) {
	begun := time.Now()
	want := os.Getenv("ORBIT_INSTALLED_TEST")
	if want == "" {
		t.Skip("ORBIT_INSTALLED_TEST isn't set")
	}
	perMonitor()
	if !visible() {
		t.Fatal("the screen is locked or off: nothing can be seen")
	}
	p := theProduct(t, want)
	if hashOf(t, p.exe) != hashOf(t, want) {
		t.Fatal("the installed Orbithread isn't this build")
	}
	styles := []string{"float", "bar", "rail", "hub"}
	if s := os.Getenv("ORBIT_SLOW_STYLE"); s != "" {
		styles = strings.Fields(s)
	}
	if len(styles) > 2 {
		t.Fatalf("%d styles don't fit into the time of one run: installed-slow.sh does two at a time", len(styles))
	}
	limit := slowWhole
	if d, ok := t.Deadline(); ok {
		limit = min(limit, time.Until(d)-slowEnd)
	}
	defer p.guard(limit)()
	plan := &slowPlan{now: time.Now, end: begun.Add(limit - slowEnd), left: len(styles)}
	p.keepStyle()
	var pointer struct{ x, y int32 }
	procCursorPos.Call(uintptr(unsafe.Pointer(&pointer)))
	screen, _ := primary()
	procCursorSet.Call(uintptr((screen.l+screen.r)/2+137), uintptr(screen.t+(screen.b-screen.t)/3))
	defer func() {
		p.t = t
		procCursorSet.Call(uintptr(pointer.x), uintptr(pointer.y))
		p.leave()
		if !within(20*time.Second, func() bool { return len(p.agents()) == 1 }) {
			t.Error("Orbithread doesn't run at the end")
		}
	}()
	// measure takes the k-th measurement of a process at rest and gives the lowest so far.
	var watch *resting
	var with float64
	var from, to time.Time
	measure := func(t *testing.T, pid uint32, k int) float64 {
		if k == 0 {
			watch = watchRest(pid)
		}
		w, f, u, err := watch.measure(k)
		if err != nil {
			t.Fatalf("at rest: %v", err)
		}
		if k == 0 || w < with {
			with, from, to = w, f, u
		}
		return with
	}
	stopRest := func(t *testing.T) {
		if watch == nil {
			return
		}
		how, err := watch.end()
		if watch = nil; err != nil {
			t.Error(err)
			return
		}
		t.Logf("at rest %s", how)
	}
	p.quit()
	p.setStyle("off")
	p.step("Orbithread without the shell")
	if err := whileSlow(!plainSpeed(), p.startSlow, p.quit, func(pid uint32) {
		time.Sleep(20 * time.Second) // its own start, slowed
		defer stopRest(t)
		measure(t, pid, 0)
	}); err != nil {
		t.Fatal(err)
	}
	without := with
	t.Logf("Orbithread without the shell takes %.2f %% of a core", without)
	for _, s := range styles {
		t.Run(s, func(t *testing.T) {
			p.t = t
			defer func() { p.t = t }()
			p.quit()
			p.setStyle(s)
			p.doing.Store("style " + s)
			mon, _ := primary()
			since, judged := time.Now(), false
			defer func() {
				if !judged { // what the record has of a style that failed: without it nobody can say why
					p.tellRecord(since)
				}
			}()
			why, rests := plan.next(), 0
			if why != "" {
				t.Fatal(why)
			}
			wait := func(what string, d time.Duration, ok func() bool) bool {
				p.doing.Store(s + ": " + what)
				return plan.wait(what, d, func(d time.Duration) bool { return within(d, ok) })
			}
			// However the style ends, Orbithread quits first and the slowing ends after that: it ends a process that still runs.
			err := whileSlow(!plainSpeed(), p.startSlow, p.quit, func(pid uint32) {
				defer stopRest(t)
				rests, why = plan.run(slowSteps{
					begin: func() { time.Sleep(8 * time.Second) }, // its own start, slowed
					round: func(i int) {
						if i%2 == 1 && (s == "float" || s == "bar") {
							hotkeyOf(pid) // the style comes in, then a click on its status part
							if !wait("the style to come in with the shortcut", 3*time.Second, func() bool { _, _, in := slowParts(s, parts(pid), mon); return in }) {
								t.Fatalf("the shortcut doesn't bring it in: %v", parts(pid))
							}
							time.Sleep(700 * time.Millisecond)
							l := parts(pid)
							x, y, in := slowParts(s, l, mon)
							if !in {
								t.Fatalf("it came with the shortcut, and 0.7 s later it shows %v", l)
							}
							if !tap(pid, x, y) {
								t.Fatalf("nothing to click at %d, %d of %v", x, y, mon)
							}
							time.Sleep(900 * time.Millisecond)
							tap(pid, x, y)
						} else {
							winKey(pid)
							time.Sleep(900 * time.Millisecond)
							winKey(pid)
						}
						time.Sleep(900 * time.Millisecond)
						if s != "hub" && !wait("the style to go back to its notch", 5*time.Second, func() bool { return slowAtRest(s, parts(pid), mon) }) {
							t.Fatalf("round %d: unused for 5 s it still shows %v", i, parts(pid)) // the next shortcut would hide it
						}
					},
					// While the windows change: every second another one is in front. The agent's own work moves by more than the limit between two
					// measurements by chance (measured here: 3.1 to 4.8 % of a core without the shell). Work the shell really adds is in every one, so
					// the lowest of three decides.
					rest: func(k int) bool {
						p.doing.Store(fmt.Sprintf("%s: measurement %d at rest", s, k+1))
						return measure(t, pid, k)-without > slowIdleProcess
					},
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			if why != "" {
				t.Fatal(why)
			}
			judged = true
			t.Logf("%d of at most %d measurements at rest", rests, restMost)

			r := p.record()
			if !plainSpeed() && (r.Around.Throttled != "background scale=1.25" || r.Around.Scale != 125) || r.Around.Style != s {
				t.Fatalf("not the slow one: %+v", r.Around)
			}
			var firsts, stood []time.Duration
			never := 0
			for _, i := range r.Interactions {
				if i.Kind != "open" {
					continue
				}
				firsts = append(firsts, time.Duration((i.First-i.Wait)*1e6))
				took, done := stands(i)
				if !done { // each had 900 ms
					never++
				}
				stood = append(stood, time.Duration(took*1e6))
			}
			ms := func(d time.Duration) float64 { return float64(d) / 1e6 }
			first, rest := ms(core.Percentile(firsts, 95)), ms(core.Percentile(stood, 95))
			idle, own := with-without, 0.0 // the process, and the shell's thread and the state's by its own record: the worst whole minute
			for _, m := range r.Minutes {
				at, err := time.ParseInLocation("2006-01-02 15:04", from.Format("2006-01-02 ")+m.At, time.Local)
				if err == nil && !at.Before(from) && !at.Add(time.Minute).After(to) {
					own = max(own, m.Work/600)
				}
			}
			t.Logf("%s: %d openings, first frame %.0f ms, stands %.0f ms, longest stall %.0f ms, %.1f %% of the frames missing, at rest %.2f %% of a core (its own threads %.2f %%); glass %s (%s)", s, len(firsts), first, rest, r.All.StallMax, r.Missed, idle, own, r.Around.Glass, r.Around.GlassWhy)
			for _, k := range r.Kinds {
				t.Logf("  %+v", k)
			}
			for name, c := range r.Calls { // what reading for the shell took: work of the process that isn't its own threads'
				t.Logf("  call %s %+v", name, c)
			}
			for _, x := range r.Stalls[:min(len(r.Stalls), 6)] {
				t.Logf("  stall %+v", x)
			}
			for _, k := range r.Kinds { // slowed down there are no frames to spare: the openings' budgets hold for these too
				missed, gap := core.MaxCloseMissed, 2.1*1000/max(r.Around.Hz, 1)
				if !plainSpeed() {
					missed, gap = core.MaxMissed, startGap(r.Around.Hz)
				}
				if strings.HasPrefix(k.Kind, "close ") && (k.Missed > missed || k.GapP95 > gap || k.FirstP95 > slowFirst) {
					t.Errorf("%s: %.1f %% of the frames missing (at most %.0f), longest pause %.1f ms (at most %.1f), first frame %.0f ms", k.Kind, k.Missed, missed, k.GapP95, gap, k.FirstP95)
				}
			}
			if len(firsts) < slowOpens {
				t.Errorf("only %d openings are in the record", len(firsts))
			}
			if never > 0 {
				t.Errorf("%d openings never stood in 900 ms", never)
			}
			if first > slowFirst {
				t.Errorf("the first frame comes after %.0f ms, at most %.0f", first, slowFirst)
			}
			if rest > slowRest {
				t.Errorf("a panel stands after %.0f ms, at most %.0f", rest, slowRest)
			}
			// Giving the keyboard back is one call into Windows that waits for the window before to answer. It comes after the
			// panel has begun to go, and the compositor moves the panel, so no frame waits for it (closings miss none). Slowed to a
			// quarter it took up to 68 ms here, so it has a limit of its own; every other turn keeps the 50 ms.
			busy, keys := 0.0, 0.0
			for _, x := range r.Stalls {
				if x.Turn == "timer keyboard" {
					keys = max(keys, x.Took)
				} else {
					busy = max(busy, x.Took)
				}
			}
			if busy > slowStall {
				t.Errorf("the shell's thread was busy for %.0f ms in one go, at most %.0f", busy, slowStall)
			}
			if keys > slowStallKeys {
				t.Errorf("giving the keyboard back held the shell's thread for %.0f ms, at most %.0f", keys, slowStallKeys)
			}
			if own > slowIdle {
				t.Errorf("at rest the shell's own threads take %.2f %% of a core, at most %.1f", own, slowIdle)
			}
			if idle > slowIdleProcess {
				t.Errorf("at rest Orbithread takes %.2f %% of a core more with the shell than without, at most %.1f", idle, slowIdleProcess)
			}
		})
	}
}

// fronts brings two small windows of this test to the front in turns, each time with another title, until stop is closed. gone is closed when they
// are away again.
func fronts(stop <-chan struct{}) (gone <-chan struct{}) {
	over := make(chan struct{})
	go func() {
		defer close(over)
		runtime.LockOSThread()
		procThreadDpi.Call(perMonitorV2)
		registerBack()
		var hs [2]uintptr
		for i := range hs {
			hs[i], _, _ = procCreateWindow.Call(0, uintptr(unsafe.Pointer(wide(backClass))), uintptr(unsafe.Pointer(wide("orbit-shell"))), 0x00CF0000, uintptr(100+i*60), uintptr(100+i*60), 320, 200, 0, 0, 0, 0)
			procShow.Call(hs[i], 8) // without coming to the front
			defer procDestroy.Call(hs[i])
		}
		for i := 0; ; i++ {
			h := hs[i%2]
			procSetText.Call(h, uintptr(unsafe.Pointer(wide(fmt.Sprintf("orbit-shell %d", i)))))
			toFront(h)
			for next := time.Now().Add(time.Second); time.Now().Before(next); time.Sleep(10 * time.Millisecond) {
				select {
				case <-stop:
					return
				default:
				}
				var m message
				for {
					if r, _, _ := procPeek.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
						break
					}
					procDispatch.Call(uintptr(unsafe.Pointer(&m)))
				}
			}
		}
	}()
	return over
}

var procSetText = user32.NewProc("SetWindowTextW")
