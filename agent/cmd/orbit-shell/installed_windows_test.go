// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

// The whole product: the installed Orbithread, with the user's own apps and data in the shell. Off unless
// ORBIT_INSTALLED_TEST names the exe that has to be the installed one, because it quits the running Orbithread, turns every style on
// and leaves it running with the shell off. It moves the real pointer. Of config.json it reads and writes glassShell alone, and it keeps no
// picture and no text of what the shell shows.

var (
	procCursorSet = user32.NewProc("SetCursorPos")
	procThreadPid = user32.NewProc("GetWindowThreadProcessId")
	procDpiOf     = windows.NewLazySystemDLL("shcore.dll").NewProc("GetDpiForMonitor")
	procTimes     = kernel32.NewProc("GetProcessTimes")
	procMemory    = windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
)

type product struct {
	t      *testing.T
	exe    string
	config string
	marker string
	kept   string // where the user's style is while the test has another one set
	was    string // that style

	keptOnce string       // where older tests had that note
	doing    atomic.Value // what is waited for (string), for guard
	until    time.Time    // no further step begins after it
	hung     atomic.Bool  // Orbithread didn't quit when it was asked: nobody waits for that again
	by       ways
}

// ways are what a test does with Orbithread itself, so that putting back can be tested without one.
type ways struct {
	quit, end func() error // end is for one that doesn't quit
	start     func() (uint32, error)
}

func theProduct(t *testing.T, want string) *product {
	dir := platform.DataDir()
	p := &product{t: t, exe: platform.InstalledExe(), config: filepath.Join(dir, "config.json"), marker: filepath.Join(dir, "glass-taskbar.json"),
		kept: keptPath(), keptOnce: filepath.Join(filepath.Dir(want), "glass-style-before.json")}
	p.by = ways{quitAgents, func() error { return endAgents(p.exe) }, p.tryStart}
	return p
}

// endFor is what a test needs at most to leave all as it was: quit (65 s), or the end of one that doesn't (15 s), the user's style, a start.
const endFor = 90 * time.Second

// guard gives the test limit in all. Its last endFor are for putting things back: step ends the test before that. If it is stuck all the same,
// in a call into Windows for example, this says where, puts the user's style back itself and ends the program, before -test.timeout or the
// check's own limit ends it and nothing is put back.
func (p *product) guard(limit time.Duration) (done func()) {
	p.until = time.Now().Add(limit - endFor)
	t := time.AfterFunc(limit, func() {
		buf := make([]byte, 1<<20)
		doing, _ := p.doing.Load().(string)
		fmt.Printf("--- FAIL: stuck: not over after %v. The last thing it waited for: %s\n%s\n", limit, doing, buf[:runtime.Stack(buf, true)])
		_, err := p.allBack()
		now, _ := p.styleNow()
		fmt.Printf("the user's style is put back: %v (%v)\n", now == p.was, err)
		os.Exit(1)
	})
	return func() { t.Stop() }
}

// allBack leaves the PC as it was, whatever fails on the way: Orbithread quits, or is ended when it doesn't, the user's style is in the file
// again, and Orbithread runs. It ends no test, for each step has to come.
func (p *product) allBack() (pid uint32, err error) {
	var errs []error
	if p.hung.Load() {
		err = errors.New("Orbithread didn't quit when it was asked before")
	} else {
		err = p.tryQuit()
	}
	ended := true
	if err != nil {
		errs = append(errs, err)
		if err = p.by.end(); err != nil {
			errs, ended = append(errs, err), false
		}
	}
	if k, err := readNote(p.kept); p.was == "" && err == nil { // stuck before the test knew it
		p.was = *k.Was
	}
	if _, err := os.Stat(p.kept); p.was == "" && errors.Is(err, fs.ErrNotExist) {
		// nothing was changed
	} else if ended {
		errs = append(errs, p.putBack())
	} else { // that one may still write its own over it: the note stays for the next test
		errs = append(errs, p.trySetStyle(p.was))
	}
	if pid, err = p.by.start(); err != nil {
		errs = append(errs, err)
	}
	return pid, errors.Join(errs...)
}

// leave is allBack for the end of a test, however that ends.
func (p *product) leave() uint32 {
	p.t.Helper()
	pid, err := p.allBack()
	if err != nil {
		p.t.Errorf("putting all back: %v", err)
	}
	return pid
}

// step notes what comes next, and ends the test when its time is up.
func (p *product) step(what string) {
	p.t.Helper()
	p.doing.Store(what)
	if !p.until.IsZero() && time.Now().After(p.until) {
		p.t.Fatalf("the time of this test is up before: %s", what)
	}
}

// tellRecord logs what the shell's record has since a moment, once Orbithread has quit: kinds and times.
func (p *product) tellRecord(from time.Time) {
	if r, err := readRecord(); err != nil {
		p.t.Logf("no record: %v", err)
	} else {
		p.t.Log(lately(r, from))
	}
}

// keepStyle notes the user's style before the test sets others, and first puts right what the last test left.
func (p *product) keepStyle() {
	p.t.Helper()
	if was, ok := p.left(); ok {
		p.t.Logf("a test before this one ended without putting the style back: it is %q again", was)
		p.was = was
		if _, err := p.allBack(); err != nil {
			p.t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
	}
	p.was = p.style()
	if err := p.note(p.was); err != nil {
		p.t.Fatal(err)
	}
}

// giveBack sets the user's style again, and forgets it when that is done.
func (p *product) giveBack() {
	p.t.Helper()
	if err := p.putBack(); err != nil {
		p.t.Error(err)
	}
}

// agents are the running Orbithreads that aren't an `mcp` bridge: those have the installed exe's name too.
func (p *product) agents() []uint32 {
	p.t.Helper()
	pids, err := agentsNow()
	if err != nil {
		p.t.Fatal(err)
	}
	return pids
}

func agentsNow() (pids []uint32, err error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	e := windows.ProcessEntry32{}
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), "Orbit.exe") && !strings.HasSuffix(strings.TrimSpace(commandLine(e.ProcessID)), " mcp") {
			pids = append(pids, e.ProcessID)
		}
	}
	return pids, nil
}

func commandLine(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var buf [4096]uint64 // aligned, or Windows refuses it
	var n uint32
	if err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&buf[0]), uint32(unsafe.Sizeof(buf)), &n); err != nil {
		return ""
	}
	return (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0])).String()
}

func (p *product) quit() {
	p.t.Helper()
	if err := p.tryQuit(); err != nil {
		p.t.Fatal(err)
	}
}

func (p *product) tryQuit() error {
	err := p.by.quit()
	p.hung.Store(err != nil)
	return err
}

// endAgents ends the installed Orbithreads that don't quit. The next start puts the taskbar back, by its marker.
func endAgents(exe string) error {
	pids, err := agentsNow()
	if err != nil {
		return err
	}
	for _, pid := range pids {
		err = errors.Join(err, endProcess(pid, exe))
	}
	if err == nil && !within(5*time.Second, func() bool { l, err := agentsNow(); return err == nil && len(l) == 0 }) {
		err = errors.New("Orbithread was ended, and one runs again")
	}
	return err
}

// endProcess ends a process that runs exe, and no other, within 10 s.
func endProcess(pid uint32, exe string) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) { // it is gone
		return nil
	} else if err != nil {
		return fmt.Errorf("process %d: %w", pid, err)
	}
	defer windows.CloseHandle(h)
	var buf [windows.MAX_LONG_PATH]uint16
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return fmt.Errorf("process %d: %w", pid, err)
	}
	if !strings.EqualFold(windows.UTF16ToString(buf[:n]), exe) || commandLine(pid) == "" { // or an mcp bridge, for all we know
		return fmt.Errorf("process %d isn't the installed Orbithread, and stays", pid)
	}
	if err := windows.TerminateProcess(h, 1); err != nil {
		return fmt.Errorf("process %d: %w", pid, err)
	}
	if r, err := windows.WaitForSingleObject(h, 10_000); r != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("process %d doesn't end: %v", pid, err)
	}
	return nil
}

// quitAgents takes 65 s at most.
func quitAgents() error {
	gone := func() bool { l, err := agentsNow(); return err == nil && len(l) == 0 }
	if gone() {
		return nil
	}
	// A start that isn't done yet doesn't listen to it.
	within(10*time.Second, func() bool { _, err := platform.PipeCall("status", time.Second); return err == nil || gone() })
	if _, err := platform.PipeCall("quit", 10*time.Second); err != nil && !within(3*time.Second, gone) { // it may be ending already
		return fmt.Errorf("quit: %w", err)
	}
	// 45 s: Orbithread's stop waits for its Home part, and that waits out a request to a camera that doesn't answer (seen here: 20 s
	// after a start, with 'can't reach the camera' in the log). The shell and the taskbar are put back before that.
	if !within(45*time.Second, gone) {
		return errors.New("Orbithread doesn't quit")
	}
	return nil
}

var glassStyle = regexp.MustCompile(`("glassShell":\s*\{\s*"style":\s*")([a-z]*)(")`)

func (p *product) style() string {
	p.t.Helper()
	s, err := p.styleNow()
	if err != nil {
		p.t.Fatal(err)
	}
	return s
}

func (p *product) styleNow() (string, error) {
	b, err := os.ReadFile(p.config)
	if err != nil {
		return "", err
	}
	m := glassStyle.FindSubmatch(b)
	if m == nil {
		return "", errors.New("config.json has no glassShell.style")
	}
	return string(m[2]), nil
}

func (p *product) setStyle(s string) {
	p.t.Helper()
	if err := p.trySetStyle(s); err != nil {
		p.t.Fatal(err)
	}
}

func (p *product) trySetStyle(s string) error {
	b, err := os.ReadFile(p.config)
	if err != nil {
		return err
	}
	was, err := p.styleNow()
	if err != nil {
		return err
	}
	now := glassStyle.ReplaceAll(b, []byte("${1}"+s+"${3}"))
	if !json.Valid(now) || len(now)-len(b) != len(s)-len(was) {
		return errors.New("config.json would be broken")
	}
	if err := p.note(s); err != nil { // before anything of the user's changes
		return err
	}
	tmp := p.config + ".glass-test"
	if err := os.WriteFile(tmp, now, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.config)
}

func writeSynced(path string, b []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return errors.Join(err, f.Sync(), f.Close())
}

func (p *product) start() uint32 {
	p.t.Helper()
	pid, err := p.tryStart()
	if err != nil {
		p.t.Fatal(err)
	}
	return pid
}

func (p *product) tryStart() (uint32, error) {
	c := exec.Command(p.exe, "--background")
	c.SysProcAttr = &windows.SysProcAttr{CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB | windows.DETACHED_PROCESS}
	if err := c.Start(); err != nil {
		c = exec.Command(p.exe, "--background")
		if err := c.Start(); err != nil {
			return 0, err
		}
	}
	pid := uint32(c.Process.Pid)
	c.Process.Release()
	return pid, nil
}

// shellOf lists a process's glass windows.
func shellOf(pid uint32) (out []ownWindow) {
	for h := uintptr(0); ; {
		if h, _, _ = procFindWindowEx.Call(0, h, uintptr(unsafe.Pointer(wide(glassClass))), 0); h == 0 {
			return out
		}
		var its uint32
		procThreadPid.Call(h, uintptr(unsafe.Pointer(&its)))
		if pid != 0 && its != pid {
			continue
		}
		w := ownWindow{h: h}
		procWindowRect.Call(h, uintptr(unsafe.Pointer(&w.r)))
		on, _, _ := procIsVisible.Call(h)
		ex, _, _ := procWindowLong.Call(h, extendedStyle)
		w.shown, w.draws = on != 0, ex&layeredStyle != 0
		out = append(out, w)
	}
}

// parts are the rectangles that take the pointer: the notch at rest, the capsules, the bar or the rail when they are in. The
// windows that draw are as large as the screen each and say nothing. The screen's edges, 2 px thin, aren't among them.
func parts(pid uint32) (out []rect) {
	for _, w := range shellOf(pid) {
		if thin := int32(3); w.shown && !w.draws && w.r.r-w.r.l >= thin && w.r.b-w.r.t >= thin {
			out = append(out, w.r)
		}
	}
	slices.SortFunc(out, func(a, b rect) int { return int(a.l - b.l) })
	return out
}

// shows says whether anything of it is on the screen.
func shows(pid uint32) bool {
	return slices.ContainsFunc(shellOf(pid), func(w ownWindow) bool { return w.shown && w.draws })
}

func within(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

func hashOf(t *testing.T, path string) string {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// cpuOf is the process's CPU time so far, and its private memory.
func cpuOf(pid uint32) (time.Duration, uint64) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, 0
	}
	defer windows.CloseHandle(h)
	var a, b, k, u windows.Filetime
	procTimes.Call(uintptr(h), uintptr(unsafe.Pointer(&a)), uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u)))
	of := func(f windows.Filetime) time.Duration {
		return time.Duration(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) * 100
	}
	m := struct {
		size, faults uint32
		v            [9]uintptr
	}{}
	m.size = uint32(unsafe.Sizeof(m))
	procMemory.Call(uintptr(h), uintptr(unsafe.Pointer(&m)), uintptr(m.size))
	return of(k) + of(u), uint64(m.v[8])
}

func TestInstalled(t *testing.T) {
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
	defer p.guard(560 * time.Second)() // its check has 700 s, with the build
	if p.keepStyle(); p.was != "off" {
		t.Fatalf("the style is %q before the test, not off", p.was)
	}
	mon, _ := primary()
	h, _, _ := procMonitorFrom.Call(0, 1)
	var dpi, dy uint32
	procDpiOf.Call(h, 0, uintptr(unsafe.Pointer(&dpi)), uintptr(unsafe.Pointer(&dy)))
	scale := float64(dpi) / 96
	before := look()
	var pointer struct{ x, y int32 }
	procCursorPos.Call(uintptr(unsafe.Pointer(&pointer)))
	point := func(x, y int32) { procCursorSet.Call(uintptr(x), uintptr(y)) }
	away := func() { point((mon.l+mon.r)/2+137, mon.t+(mon.b-mon.t)/3) }

	defer func() { // however it ends: off, running, and the taskbar as it was
		point(pointer.x, pointer.y)
		pid := p.leave()
		time.Sleep(5 * time.Second)
		if a := p.agents(); len(a) != 1 {
			t.Errorf("%d Orbithreads run at the end", len(a))
		} else if w := shellOf(a[0]); len(w) != 0 {
			t.Errorf("off, and %d windows of the shell exist (started as %d)", len(w), pid)
		}
		if p.style() != "off" {
			t.Errorf("left with the style %q", p.style())
		}
		if now := settle(before); !now.whole(before) {
			t.Errorf("the taskbar is %+v, was %+v", now, before)
		}
		if _, err := os.Stat(p.marker); err == nil {
			t.Error("the taskbar's marker is still there")
		}
	}()

	if a := p.agents(); len(a) != 1 || len(shellOf(a[0])) != 0 {
		t.Fatalf("off: Orbithreads %v, or one has windows of the shell", a)
	}

	for _, s := range []string{"float", "bar", "rail", "hub"} {
		t.Run(s, func(t *testing.T) {
			p.t = t
			defer func() { p.t = t }()
			p.step("style " + s)
			away()
			p.quit()
			p.setStyle(s)
			_, end := backdrop(wallpaper(int(mon.r-mon.l), int(mon.b-mon.t)), false) // the user's windows are in no measurement
			defer end()
			from := time.Now()
			pid := p.start()
			defer func() { // what the record has of a style that failed: without it nobody can say why
				if t.Failed() {
					if err := p.tryQuit(); err != nil {
						t.Error(err)
					}
					p.tellRecord(from)
				}
			}()
			if !within(25*time.Second, func() bool { return len(parts(pid)) == 1 }) {
				t.Fatalf("at rest it shows %v", parts(pid))
			}
			time.Sleep(4 * time.Second)
			rest := parts(pid)
			if len(rest) != 1 {
				t.Fatalf("at rest it shows %v", rest)
			}
			n := rest[0]
			t.Logf("at rest: %v of %v at %.0f %%", n, mon, scale*100)
			edge := map[string]bool{"float": n.b > mon.b-20, "bar": n.t == mon.t && n.b < mon.t+20, "rail": n.l < mon.l+20, "hub": n.b > mon.b-30}[s]
			if !edge {
				t.Errorf("it isn't at its edge: %v", n)
			}
			b := look()
			if !b.hidden() || b.pid != before.pid || b.work != mon {
				t.Errorf("the taskbar, Explorer or the work area: %+v, was %+v", b, before)
			}
			if m := maximised(); !m.covers(mon) {
				t.Errorf("a maximised window is %v on a screen of %v", m, mon)
			}
			if _, err := os.Stat(p.marker); err != nil {
				t.Errorf("no marker of the taskbar: %v", err)
			}

			// The pointer on it: comes in, and stands still in time, with what this PC really has in it.
			x, y := (n.l+n.r)/2, (n.t+n.b)/2
			in := func() bool { l := parts(pid); return len(l) > 1 || len(l) == 1 && l[0] != n }
			px := func(v float64) int32 { return int32(v*scale + .5) }
			point(x, y)
			if !within(3*time.Second, in) {
				t.Fatal("the pointer doesn't bring it in")
			}
			time.Sleep(900 * time.Millisecond)
			whole := parts(pid)
			t.Logf("in: %v", whole)
			// As the mockups have it (A: three pieces 24 px off the bottom, B: three tabs 40 high from the first row on, C: a rail 64 wide, D: the hub 880 x 590).
			// Each also has the rows between it and the edge, and a corner that is near.
			var big rect
			size := func(r rect, w, h float64) bool {
				return (w == 0 || r.r-r.l == px(w)) && (h == 0 || r.b-r.t == px(h))
			}
			switch s {
			case "float":
				if len(whole) != 3 || !size(whole[0], 274, 76) || !size(whole[1], 0, 82) || !size(whole[2], 0, 76) || whole[0].l != mon.l || whole[2].r != mon.r {
					t.Fatalf("not the search capsule, the dock and the status capsule: %v", whole)
				}
				big = whole[1]
			case "bar":
				if why := notTabs(whole, mon, scale); why != "" {
					t.Fatalf("%s: %v", why, whole)
				}
				big = rect{whole[0].l, whole[0].t, whole[len(whole)-1].r, whole[0].b} // all three count
			case "rail":
				if len(whole) != 1 || !size(whole[0], 76, 0) || whole[0].l != mon.l {
					t.Fatalf("not the rail: %v", whole)
				}
				big = whole[0]
			case "hub":
				w, h := px(880), px(590)
				big = rect{(mon.l + mon.r - w) / 2, (mon.t + mon.b - h) / 2, (mon.l + mon.r + w) / 2, (mon.t + mon.b + h) / 2}
			}
			if b := look(); b.work != mon {
				t.Errorf("in, the work area is %v", b.work)
			}
			leave := func() bool {
				away()
				if s == "hub" { // it goes on a click, not by itself: the hotkey hides it, and brings the bead back
					hotkeyOf(pid)
					within(2*time.Second, func() bool { return !shows(pid) })
					hotkeyOf(pid)
				}
				return within(4*time.Second, func() bool { l := parts(pid); return len(l) == 1 && l[0] == n })
			}
			if !leave() {
				t.Fatalf("it doesn't go back: %v", parts(pid))
			}
			at := core.Rect{X: float64(big.l-mon.l) / scale, Y: float64(big.t-mon.t) / scale, W: float64(big.r-big.l) / scale, H: float64(big.b-big.t) / scale}
			var firsts, rests []time.Duration
			for i := range 7 {
				p.step(fmt.Sprintf("%s, opening %d", s, i+1))
				time.Sleep(900 * time.Millisecond)
				was := shellOf(pid)
				first, stands, err := see(at, mon, scale, func() { point(x, y) })
				if err != nil {
					t.Fatalf("%v: it has %v now, made again meanwhile: %v", err, parts(pid), madeAgain(was, shellOf(pid)))
				}
				firsts, rests = append(firsts, first), append(rests, stands)
				if !leave() {
					t.Fatalf("it doesn't go back: %v", parts(pid))
				}
			}
			t.Logf("%s: from the pointer to the first frame %v, until it stands still %v", s, firsts, rests)
			// "quick, little bouncy, 0.5 s or under": from the pointer's arrival, with the wait at the bead and, in the hub, the
			// windows' previews.
			slices.Sort(rests)
			// Of the first frame each one counts. What the pointer waits on purpose before the style comes is the design's: at style D's bead,
			// which one passes on the way to the edge, and at a notch with another screen behind it.
			wait := time.Duration(0)
			if s == "hub" || s == "bar" && screenAt(x, n.t-1) || s == "float" && screenAt(x, n.b) || s == "rail" && screenAt(n.l-1, y) {
				wait = waitAtNotch
			}
			if limit := wait + core.MaxFirstFrame; slices.Max(firsts) > limit {
				t.Errorf("%s: the first frame comes up to %v after the pointer, at most %v: %v of waiting on purpose and %v", s, slices.Max(firsts), limit, wait, core.MaxFirstFrame)
			}
			if limit := core.MaxHub; rests[len(rests)/2] > limit {
				t.Errorf("it stands still after %v: over %v", rests, limit)
			}

			// A full-screen app: gone, and back after it.
			front, over := backdrop(nil, true)
			if !inFront(front) {
				over()
				t.Error("Windows didn't let the full-screen window come to the front")
			} else {
				if !within(3*time.Second, func() bool { return !shows(pid) }) {
					t.Errorf("over a full-screen window it shows %v", parts(pid))
				}
				over()
				if !within(4*time.Second, func() bool { return len(parts(pid)) == 1 }) {
					t.Errorf("after the full-screen window it shows %v", parts(pid))
				}
			}

			// What the whole of Orbithread costs with this style at rest; the shell's own budget is -check idle's.
			away()
			time.Sleep(3 * time.Second)
			c0, _ := cpuOf(pid)
			time.Sleep(10 * time.Second)
			c1, mem := cpuOf(pid)
			t.Logf("%s: all of Orbithread at rest %.2f %% of one core, %.0f MB", s, float64(c1-c0)/float64(10*time.Second)*100, megabytes(mem))

			// Quit: the taskbar is back, the choice is kept, and the next start has it again.
			p.quit()
			if left := shellOf(0); len(left) != 0 {
				t.Errorf("%d windows are left after it quit", len(left))
			}
			if now := settle(before); !now.whole(before) {
				t.Errorf("after it quit the taskbar is %+v, was %+v", now, before)
			}
			if _, err := os.Stat(p.marker); err == nil {
				t.Error("the marker is still there after it quit")
			}
			if p.style() != s {
				t.Errorf("the style is %q after it quit", p.style())
			}
			pid = p.start()
			if !within(25*time.Second, func() bool { return len(parts(pid)) == 1 && look().hidden() }) {
				t.Errorf("the next start doesn't have it: %v", parts(pid))
			}
		})
	}
	p.t = t
}

// notTabs says why parts aren't style B's three tabs, "" when they are: 40 high, from the screen's first row on, the island over the place of the
// notch, and what is between them is the windows'.
func notTabs(l []rect, mon rect, scale float64) string {
	px := func(v float64) int32 { return int32(v*scale + .5) }
	l = tabsOf(l)
	if len(l) != 3 || l[0].l != mon.l || l[2].r != mon.r { // the corners beside them are theirs too
		return "not three tabs from corner to corner"
	}
	for i, r := range l {
		if r.t != mon.t || r.b-r.t != px(40) || i > 0 && r.l-l[i-1].r < px(24) {
			return fmt.Sprintf("tab %d isn't as it should be", i+1)
		}
	}
	if x := (mon.l + mon.r) / 2; x < l[1].l || x >= l[1].r {
		return "the island isn't where the notch was"
	}
	return ""
}

const waitAtNotch = 45 * time.Millisecond // render's dwellAtBead

// screenAt says whether a screen shows that point.
func screenAt(x, y int32) bool {
	h, _, _ := procMonitorFrom.Call(uintptr(uint32(x))|uintptr(uint32(y))<<32, 0)
	return h != 0
}

func hotkeyOf(pid uint32) {
	for _, w := range shellOf(pid) {
		if w.r.r-w.r.l == 1 && w.r.b-w.r.t == 1 {
			procPostMessage.Call(w.h, wmHotkey, 1, 0)
		}
	}
}

// TestSameExe says whether the installed Orbithread is ORBIT_INSTALLED_TEST (installed.sh asks it).
func TestSameExe(t *testing.T) {
	want := os.Getenv("ORBIT_INSTALLED_TEST")
	if want == "" {
		t.Skip("ORBIT_INSTALLED_TEST isn't set")
	}
	if hashOf(t, platform.InstalledExe()) != hashOf(t, want) {
		t.Fatal("another build is installed")
	}
}
