// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ownWindow is the shell's own, which has the keyboard while one of its panels is open.
const ownWindow = 5

// fakeExplorer is a taskbar on two monitors. It writes down whether the marker existed at every change.
type fakeExplorer struct {
	mu            sync.Mutex
	dir           string
	st            uint32
	dead          bool // no taskbar: Explorer is gone
	vis           map[uintptr]bool
	unmarked      int // changes made while there was no marker
	watchErr      error
	again, ending func()
	stopped       bool

	active  uintptr // the window in front
	refuses bool    // activate does nothing
	class   string  // at
	shells  bool
}

func newFake(dir string, st uint32) *fakeExplorer {
	return &fakeExplorer{dir: dir, st: st, vis: map[uintptr]bool{1: true, 2: true}}
}

func (f *fakeExplorer) touch() {
	if _, err := os.Stat(filepath.Join(f.dir, taskbarMarker)); err != nil {
		f.unmarked++
	}
}

func (f *fakeExplorer) state() (uint32, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st, !f.dead
}

func (f *fakeExplorer) setState(s uint32) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.touch()
	if !f.dead {
		f.st = s
	}
}

func (f *fakeExplorer) bars() []uintptr {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dead {
		return nil
	}
	return []uintptr{1, 2}
}

func (f *fakeExplorer) show(h uintptr, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.touch()
	f.vis[h] = on
}

func (f *fakeExplorer) visible(h uintptr) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.vis[h]
}

func (f *fakeExplorer) at(x, y int32) (string, bool) { return f.class, f.shells }

func (f *fakeExplorer) front() uintptr {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *fakeExplorer) own(h uintptr) bool { return h == ownWindow }

func (f *fakeExplorer) activate(h uintptr) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.refuses {
		f.active = h
	}
}

func (f *fakeExplorer) watch(again, ending func()) (func(), error) {
	f.again, f.ending = again, ending
	return func() { f.stopped = true }, f.watchErr
}

func (f *fakeExplorer) check(t *testing.T, what string, st uint32, visible bool) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.st != st || f.vis[1] != visible || f.vis[2] != visible {
		t.Errorf("%s: state %d, visible %v; want %d, %v", what, f.st, f.vis, st, visible)
	}
}

func hasMarker(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, taskbarMarker))
	return err == nil
}

func TestTaskbarRoundTrip(t *testing.T) {
	for _, st := range []uint32{0, 1, 2, 3} { // with and without the user's own auto-hide
		dir := filepath.Join(t.TempDir(), "new")
		f := newFake(dir, st)
		tb, err := startTaskbar(f, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		f.check(t, "hidden", st|absAutoHide, false)
		if m, err := readMarker(dir); err != nil || m.State != st {
			t.Errorf("marker %+v, %v", m, err)
		}
		tb.Restore()
		tb.Restore()
		f.check(t, "restored", st, true)
		if hasMarker(dir) || !f.stopped || f.unmarked != 0 {
			t.Errorf("marker %v, stopped %v, %d changes without a marker", hasMarker(dir), f.stopped, f.unmarked)
		}
		f.again()
		f.check(t, "a late event", st, true)
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("left %v", left)
		}
	}
}

func TestTaskbarStaysHidden(t *testing.T) {
	dir := t.TempDir()
	f := newFake(dir, 0)
	tb, err := startTaskbar(f, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.vis[2] = true // Explorer shows it
	f.again()
	f.check(t, "shown by Explorer", 1, false)
	f.st, f.vis = 0, map[uintptr]bool{1: true, 2: true} // a new Explorer
	f.again()
	f.check(t, "Explorer restarted", 1, false)

	tb.ShowWindows(true)
	f.check(t, "the user wants to see it", 0, true)
	if !tb.Shown() || !hasMarker(dir) {
		t.Error("shown for now, still guarded")
	}
	f.again()
	f.check(t, "and it stays", 0, true)
	tb.ShowWindows(false)
	f.check(t, "hidden again", 1, false)
	f.ending() // Windows shuts down
	f.check(t, "at sign-out", 0, true)
	if hasMarker(dir) {
		t.Error("marker left at sign-out")
	}
}

// Explorer does a hide late, or shows the taskbar once more and no event tells: it is noticed and hidden, and only while it has to be.
func TestTaskbarLooks(t *testing.T) {
	defer func(w []time.Duration) { hideLooks = w }(hideLooks)
	hideLooks = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	shows := func(f *fakeExplorer) { f.mu.Lock(); f.vis[1], f.vis[2] = true, true; f.mu.Unlock() }
	hidden := func(f *fakeExplorer) bool { return !f.visible(1) && !f.visible(2) }
	soon := func(f *fakeExplorer, what string) {
		t.Helper()
		for end := time.Now().Add(2 * time.Second); !hidden(f); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: the taskbar stays on the screen", what)
			}
		}
	}
	stays := func(f *fakeExplorer, what string) {
		t.Helper()
		if time.Sleep(150 * time.Millisecond); hidden(f) {
			t.Errorf("%s: hidden", what)
		}
	}

	f, tb, _ := peeking(t)
	shows(f)
	soon(f, "after the start")
	tb.Peek(true)
	stays(f, "a peek")
	tb.Peek(false)
	shows(f)
	soon(f, "after a peek")
	if err := tb.ShowWindows(true); err != nil {
		t.Fatal(err)
	}
	stays(f, "the user wants to see it")
	tb.Keep()
	stays(f, "the user wants to see it, a minute later")
	tb.ShowWindows(false)
	shows(f)
	soon(f, "hidden by the user")

	time.Sleep(150 * time.Millisecond) // the last look is over: the minute is what notices
	shows(f)
	stays(f, "no look runs for ever")
	tb.Keep()
	soon(f, "a minute later")
	tb.Restore()
	stays(f, "given back")
	tb.Keep()
	stays(f, "given back, a minute later")

	(*Taskbar)(nil).Keep()
	(&Taskbar{}).Keep()
}

func TestOneAtATime(t *testing.T) {
	var o oneAtATime
	var did []string
	o.do(func() {
		o.do(func() { did = append(did, "second") }) // while the first still waits for Explorer
		o.do(func() { did = append(did, "third") })
		did = append(did, "first")
	})
	o.do(func() { did = append(did, "fourth") })
	if !slices.Equal(did, []string{"first", "second", "third", "fourth"}) {
		t.Error(did)
	}
}

func TestTaskbarAfterCrash(t *testing.T) {
	for _, st := range []uint32{0, 1} {
		dir := t.TempDir()
		f := newFake(dir, st)
		if _, err := startTaskbar(f, dir, nil); err != nil { // and the process dies
			t.Fatal(err)
		}
		if err := recoverTaskbar(f, dir); err != nil {
			t.Fatal(err)
		}
		f.check(t, "recovered", st, true)
		if err := recoverTaskbar(f, dir); err != nil || hasMarker(dir) {
			t.Errorf("again: %v", err)
		}

		// Two crashes in a row, a new shell each time: the auto-hide it finds is ours, not the user's.
		startTaskbar(f, dir, nil)
		tb, err := startTaskbar(f, dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		tb.Restore()
		f.check(t, "after two crashes", st, true)
	}
}

func TestTaskbarWithoutExplorer(t *testing.T) {
	defer func(d time.Duration) { restoreWait = d }(restoreWait)
	restoreWait = 120 * time.Millisecond
	dir := t.TempDir()
	f := newFake(dir, 0)
	f.dead = true
	if _, err := startTaskbar(f, dir, nil); err == nil || hasMarker(dir) {
		t.Errorf("no taskbar to hide: %v, marker %v", err, hasMarker(dir))
	}
	f.dead = false
	tb, err := startTaskbar(f, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.dead = true // Explorer crashed: the one that comes next reads our auto-hide
	tb.Restore()
	if !hasMarker(dir) {
		t.Fatal("the marker went though nothing was put back")
	}
	f.dead = false
	if err := recoverTaskbar(f, dir); err != nil {
		t.Fatal(err)
	}
	f.check(t, "the next start", 0, true)
}

func TestTaskbarFailures(t *testing.T) {
	dir := t.TempDir()
	f := newFake(dir, 0)
	f.watchErr = errors.New("no thread")
	if _, err := startTaskbar(f, dir, nil); !errors.Is(err, f.watchErr) {
		t.Errorf("watch: %v", err)
	}
	f.check(t, "nothing guards it: it stays", 0, true)
	if hasMarker(dir) {
		t.Error("marker left")
	}

	// A marker that can't be read still says that the taskbar was hidden.
	f.st, f.vis = 1, map[uintptr]bool{}
	if err := os.WriteFile(filepath.Join(dir, taskbarMarker), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := recoverTaskbar(f, dir); err != nil {
		t.Error(err)
	}
	f.check(t, "broken marker", 0, true)

	// A folder that can't be made: the taskbar isn't touched.
	file := filepath.Join(dir, "file")
	os.WriteFile(file, nil, 0o600)
	if _, err := startTaskbar(f, filepath.Join(file, "x"), nil); err == nil {
		t.Error("no marker, but it was hidden")
	}
	f.check(t, "no marker", 0, true)
	if _, err := startTaskbar(f, "", nil); err == nil {
		t.Error("no folder")
	}
	if _, err := startTaskbar(nil, dir, nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("not Windows: %v", err)
	}
	if err := recoverTaskbar(nil, dir); err != nil {
		t.Errorf("not Windows, no marker: %v", err)
	}
	var none *Taskbar
	none.Restore()
	none.ShowWindows(true)
	if none.Shown() {
		t.Error("nil shown")
	}
}

// peeking is a hidden taskbar of a PC whose user keeps it shown (0), with the window 7 in front.
func peeking(t *testing.T) (*fakeExplorer, *Taskbar, string) {
	t.Helper()
	dir := t.TempDir()
	f := newFake(dir, 0)
	f.active = 7
	tb, err := startTaskbar(f, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	return f, tb, dir
}

func (f *fakeExplorer) inFront(t *testing.T, what string, h uintptr) {
	t.Helper()
	if f.front() != h {
		t.Errorf("%s: window %d is in front, want %d", what, f.front(), h)
	}
}

// The taskbar shows and slides in, and stays set to hide by itself all the time: else every window would make room.
func TestPeek(t *testing.T) {
	f, tb, dir := peeking(t)
	for range 2 {
		tb.Peek(true)
		tb.Peek(true)
		f.check(t, "a peek", 1, true)
		f.inFront(t, "a peek", 1)
		if tb.Shown() || !hasMarker(dir) {
			t.Error("a peek counts as Show Windows taskbar, or lost the marker")
		}
		f.again() // Explorer says that it showed it
		f.check(t, "it stays", 1, true)
		tb.Peek(false)
		tb.Peek(false)
		f.check(t, "after it", 1, false)
		f.inFront(t, "after it", 7)
	}

	tb.Peek(true)
	f.activate(9) // what the user opened from it
	tb.Peek(false)
	f.inFront(t, "something was opened", 9)

	f.refuses = true // Windows doesn't let us: it shows all the same
	tb.Peek(true)
	f.check(t, "not activated", 1, true)
	tb.Peek(false)
	f.check(t, "not activated, after it", 1, false)
	if f.unmarked != 0 {
		t.Errorf("%d changes without a marker", f.unmarked)
	}
	tb.Restore()
}

// The button for the peek is in a panel of the shell, whose hidden window has the keyboard then. It is never the one to go back to.
func TestPeekFromOwnPanel(t *testing.T) {
	f, tb, _ := peeking(t)
	defer tb.Restore()
	for _, during := range []uintptr{ownWindow, 0} { // 0: Windows is changing over
		f.activate(during)
		back := time.AfterFunc(40*time.Millisecond, func() { f.activate(7) }) // the shell gives the keyboard back
		tb.Peek(true)
		back.Stop()
		f.inFront(t, "a peek", 1)
		tb.Peek(false)
		f.inFront(t, "after it", 7)

		f.activate(during) // and it never does
		tb.Peek(true)
		f.check(t, "it shows all the same", 1, true)
		f.inFront(t, "a peek", 1)
		tb.Peek(false)
		if h := f.front(); h == ownWindow {
			t.Error("the shell's hidden window got the keyboard")
		}
	}
}

func TestPeekWhileShown(t *testing.T) {
	f, tb, _ := peeking(t)
	defer tb.Restore()
	tb.ShowWindows(true)
	tb.Peek(true)
	tb.Peek(false)
	f.check(t, "it was shown before", 0, true)
	tb.ShowWindows(false)
	f.check(t, "and hides with its own switch", 1, false)

	tb.Peek(true)
	tb.ShowWindows(true)
	tb.Peek(false)
	f.check(t, "shown during a peek", 0, true)
	tb.Peek(true)
	tb.ShowWindows(false)
	f.check(t, "the switch goes off during a peek", 1, true)
	tb.Peek(false)
	f.check(t, "and the peek ends", 1, false)
}

func TestPeekThenRestore(t *testing.T) {
	f, tb, dir := peeking(t)
	tb.Peek(true)
	tb.Restore()
	f.check(t, "restored", 0, true)
	tb.Peek(false)
	tb.Peek(true)
	f.check(t, "a late end", 0, true)
	if hasMarker(dir) || f.unmarked != 0 {
		t.Error("the marker")
	}

	// The process dies in the middle of a peek: the marker knows what it was.
	f, tb, dir = peeking(t)
	tb.Peek(true)
	if err := recoverTaskbar(f, dir); err != nil {
		t.Fatal(err)
	}
	f.check(t, "after a crash", 0, true)
	if hasMarker(dir) {
		t.Error("marker left")
	}
}

func TestPeekWhileExplorerRestarts(t *testing.T) {
	f, tb, _ := peeking(t)
	defer tb.Restore()
	tb.Peek(true)
	f.mu.Lock()
	f.dead = true
	f.mu.Unlock()
	tb.Peek(false) // there is nothing to hide
	tb.Peek(true)  // and nothing to show, without waiting for it
	f.mu.Lock()
	f.dead, f.st, f.vis = false, 0, map[uintptr]bool{1: true, 2: true}
	f.mu.Unlock()
	f.again()
	f.check(t, "the new one makes no room for itself", 1, true)
	tb.Peek(false)
	f.check(t, "and hides", 1, false)
}

// A peek that ends before Explorer has shown the taskbar leaves nothing in front and nothing shown.
func TestPeekEndsAtOnce(t *testing.T) {
	f, tb, _ := peeking(t)
	defer tb.Restore()
	for range 200 {
		done := make(chan struct{})
		go func() { tb.Peek(true); close(done) }()
		tb.Peek(false)
		<-done
		tb.Peek(false)
		f.check(t, "after both", 1, false)
		f.inFront(t, "after both", 7)
	}
}

func TestTaskbarHas(t *testing.T) {
	f, tb, _ := peeking(t)
	defer tb.Restore()
	for _, c := range []struct {
		class       string
		shells, has bool
	}{
		{"Shell_TrayWnd", true, true}, {"Shell_SecondaryTrayWnd", true, true}, {"TopLevelWindowForOverflowXamlIsland", true, true}, {"#32768", true, true},
		{"#32768", false, false}, // another app's menu
		{"Progman", true, false}, {"CabinetWClass", true, false}, {"Shell_TrayWnd", false, false}, {"", false, false},
	} {
		f.class, f.shells = c.class, c.shells
		if tb.Has(5, 5) != c.has {
			t.Errorf("%+v", c)
		}
	}
	var none *Taskbar
	none.Peek(true)
	if none.Has(0, 0) {
		t.Error("nil has a point")
	}
}

// lateExplorer shows and hides as the real one does: in order, and a little after it was told.
type lateExplorer struct {
	*fakeExplorer
	todo    chan func()
	waiting atomic.Int32
}

func newLate(t *testing.T, dir string) *lateExplorer {
	f := &lateExplorer{fakeExplorer: newFake(dir, 0), todo: make(chan func(), 1000)}
	f.active = 7
	go func() {
		for do := range f.todo {
			time.Sleep(4 * time.Millisecond)
			do()
			f.waiting.Add(-1)
		}
	}()
	t.Cleanup(func() { close(f.todo) })
	return f
}

func (f *lateExplorer) show(h uintptr, on bool) {
	f.mu.Lock()
	f.touch()
	f.mu.Unlock()
	f.waiting.Add(1)
	f.todo <- func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.vis[h] = on
	}
}

func (f *lateExplorer) idle(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(2 * time.Second); f.waiting.Load() > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("Explorer never gets done")
		}
	}
}

// Explorer still says "visible" while a hide is on its way to it. Putting the taskbar back right then has to win, and the marker may
// only go when the taskbar is really there.
func TestLateHide(t *testing.T) {
	for _, c := range []struct {
		what     string
		peek     bool
		back     func(*Taskbar)
		restores bool
	}{
		{"a peek, then restored", true, func(tb *Taskbar) { tb.Restore() }, true},
		{"a peek, then shown", true, func(tb *Taskbar) { tb.ShowWindows(true) }, false},
		{"started, then restored", false, func(tb *Taskbar) { tb.Restore() }, true},
	} {
		t.Run(c.what, func(t *testing.T) {
			dir := t.TempDir()
			f := newLate(t, dir)
			tb, err := startTaskbar(f, dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			if c.peek {
				f.idle(t)
				f.check(t, "hidden", 1, false)
				tb.Peek(true)
				f.idle(t)
				f.check(t, "a peek", 1, true)
				tb.Peek(false)
			}
			c.back(tb)
			if n := f.waiting.Load(); !hasMarker(dir) && n > 0 {
				t.Errorf("the marker is gone, and Explorer still has %d things to do", n)
			}
			f.idle(t)
			f.check(t, "in the end", 0, true)
			if hasMarker(dir) == c.restores || f.unmarked != 0 {
				t.Errorf("marker %v, %d changes without one", hasMarker(dir), f.unmarked)
			}
			tb.Restore()
		})
	}
}

// keepingExplorer has a taskbar, but doesn't show it when it is told to, until gives.
type keepingExplorer struct {
	*fakeExplorer
	gives atomic.Bool
	asked atomic.Int32
}

func (f *keepingExplorer) show(h uintptr, on bool) {
	if on {
		if f.asked.Add(1); !f.gives.Load() {
			return
		}
	}
	f.fakeExplorer.show(h, on)
}

// A taskbar that doesn't come back is told to whoever wants it back, and not only written to the log.
func TestRestoreFailureIsReported(t *testing.T) {
	defer func(d time.Duration) { restoreWait = d }(restoreWait)
	hidden := func(t *testing.T, post guardPost) (*keepingExplorer, *Taskbar, string) {
		t.Helper()
		dir := t.TempDir()
		f := &keepingExplorer{fakeExplorer: newFake(dir, 0)}
		tb, err := startTaskbar(f, dir, post)
		if err != nil {
			t.Fatal(err)
		}
		f.check(t, "hidden", 1, false)
		return f, tb, dir
	}
	soon := func() { restoreWait = 120 * time.Millisecond }

	t.Run("never", func(t *testing.T) {
		soon()
		freed := []bool{}
		f, tb, dir := hidden(t, func(uint32) (func(bool), error) { return func(ok bool) { freed = append(freed, ok) }, nil })
		if err := tb.Restore(); !errors.Is(err, ErrNotBack) {
			t.Errorf("no error: %v", err)
		}
		if !hasMarker(dir) || !f.stopped || !slices.Equal(freed, []bool{false}) {
			t.Errorf("marker %v, stopped %v, the guard heard %v", hasMarker(dir), f.stopped, freed)
		}
		f.gives.Store(true)
		n := f.asked.Load()
		if err := tb.Restore(); !errors.Is(err, ErrNotBack) || f.asked.Load() != n || len(freed) != 1 {
			t.Errorf("the second call: %v", err)
		}
		if err := recoverTaskbar(f, dir); err != nil || hasMarker(dir) {
			t.Errorf("the next start: %v", err)
		}
		f.check(t, "the next start", 0, true)
	})
	t.Run("late", func(t *testing.T) {
		restoreWait = 5 * time.Second
		f, tb, dir := hidden(t, nil)
		time.AfterFunc(150*time.Millisecond, func() { f.gives.Store(true) })
		for range 2 {
			if err := tb.Restore(); err != nil || hasMarker(dir) {
				t.Errorf("%v, marker %v", err, hasMarker(dir))
			}
		}
		f.check(t, "late", 0, true)
	})
	t.Run("two at once", func(t *testing.T) { // Windows signs out while the shell closes: both hear the same
		soon()
		f, tb, _ := hidden(t, nil)
		first := make(chan struct{})
		go func() { f.ending(); close(first) }()
		for end := time.Now().Add(5 * time.Second); f.asked.Load() == 0 && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		if err := tb.Restore(); !errors.Is(err, ErrNotBack) {
			t.Errorf("the one that came second: %v", err)
		}
		<-first
	})
	t.Run("only the marker stays", func(t *testing.T) {
		soon()
		f, tb, dir := hidden(t, nil)
		f.gives.Store(true)
		m := filepath.Join(dir, taskbarMarker) // a folder that isn't empty can't be removed
		if err := errors.Join(os.Remove(m), os.MkdirAll(filepath.Join(m, "x"), 0o700)); err != nil {
			t.Fatal(err)
		}
		if err := tb.Restore(); err != nil {
			t.Errorf("the taskbar is back: %v", err)
		}
		f.check(t, "restored", 0, true)
	})
	t.Run("ShowWindows", func(t *testing.T) {
		soon()
		f, tb, dir := hidden(t, nil)
		if err := tb.ShowWindows(true); !errors.Is(err, ErrNotBack) || !tb.Shown() || !hasMarker(dir) {
			t.Errorf("never: %v, shown %v, marker %v", err, tb.Shown(), hasMarker(dir))
		}
		restoreWait = 5 * time.Second
		time.AfterFunc(150*time.Millisecond, func() { f.gives.Store(true) })
		if err := tb.ShowWindows(true); err != nil {
			t.Errorf("late: %v", err)
		}
		f.check(t, "late", 0, true)
		if err := tb.ShowWindows(false); err != nil {
			t.Errorf("hidden again: %v", err)
		}
		f.check(t, "hidden again", 1, false)

		// Hidden again while it waits: that is no failure, it ends at once, and nothing shows the taskbar afterwards.
		f.gives.Store(false)
		n, got := f.asked.Load(), make(chan error, 1)
		go func() { got <- tb.ShowWindows(true) }()
		for end := time.Now().Add(5 * time.Second); f.asked.Load() == n && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		tb.ShowWindows(false)
		f.gives.Store(true)
		select {
		case err := <-got:
			if err != nil {
				t.Errorf("hidden meanwhile: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("it goes on waiting")
		}
		f.check(t, "hidden meanwhile", 1, false)
		if err := tb.Restore(); err != nil {
			t.Error(err)
		}
		if err := tb.ShowWindows(true); err != nil {
			t.Errorf("after the end: %v", err)
		}
	})
	var none *Taskbar
	if err := errors.Join(none.Restore(), none.ShowWindows(true)); err != nil {
		t.Errorf("nil: %v", err)
	}
}

// listens matches every name of the calls that hear all input: SetWindowsHook, SetWindowsHookEx and RegisterRawInputDevices,
// with and without A or W.
var listens = regexp.MustCompile(`(?i)(SetWindowsHook|RegisterRawInputDevices)\w*`)

// listeners gives "path: name" for each such call in the Go files below root, tests aside. The file but may install a hook with
// SetWindowsHookEx, and nothing else of it.
func listeners(root, but string) (found []string, err error) {
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		for _, name := range listens.FindAllString(string(b), -1) {
			if path != but || !strings.HasPrefix(name, "SetWindowsHookEx") {
				found = append(found, path+": "+name)
			}
		}
		return err
	})
	return found, err
}

// Nothing in the glass shell and its two programs listens to all input but the keyboard hook of the Win key, which has a switch of
// its own (TRANSPARENCY.md).
func TestOnlyTheKeyboardHook(t *testing.T) {
	// The scan finds what it looks for.
	dir := t.TempDir()
	own := filepath.Join(dir, "sub", "keys_windows.go")
	write := func(path, text string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	write(own, `NewProc("SetWindowsHookExW"); NewProc("UnhookWindowsHookEx")`)
	write(filepath.Join(dir, "a_test.go"), `NewProc("SetWindowsHookExW")`)
	write(filepath.Join(dir, "a.txt"), `SetWindowsHookExW`)
	write(filepath.Join(dir, "b.go"), `NewProc("SetWinEventHook"); NewProc("RegisterShellHookWindow")`)
	if found, err := listeners(dir, own); err != nil || len(found) != 0 {
		t.Errorf("found %q, %v where nothing is", found, err)
	}
	other := filepath.Join(dir, "sub", "deep", "keys_windows.go") // the name alone is no excuse
	for _, name := range []string{"SetWindowsHook", "SetWindowsHookA", "SetWindowsHookW", "SetWindowsHookEx", "SetWindowsHookExA", "SetWindowsHookExW",
		"RegisterRawInputDevices", "RegisterRawInputDevicesA", "RegisterRawInputDevicesW"} {
		write(other, "package x\n\nvar p = user32.NewProc(\""+name+"\")\n")
		if found, err := listeners(dir, own); err != nil || !slices.Equal(found, []string{other + ": " + name}) {
			t.Errorf("%s: found %q, %v", name, found, err)
		}
		if found, _ := listeners(filepath.Dir(other), other); (len(found) == 0) != strings.HasPrefix(name, "SetWindowsHookEx") {
			t.Errorf("%s in the file of the keyboard hook: found %q", name, found)
		}
	}
	if _, err := listeners(filepath.Join(dir, "gone"), own); err == nil {
		t.Error("a folder that is missing passes")
	}

	if _, err := os.Stat("keys_windows.go"); err != nil {
		t.Skip("the source isn't here")
	}
	cmd := filepath.Join("..", "..", "..", "cmd")
	for _, root := range []string{"..", filepath.Join(cmd, "orbit-shell"), filepath.Join(cmd, "orbit-guard")} {
		found, err := listeners(root, filepath.Join("..", "core", "keys_windows.go"))
		if err != nil {
			t.Error(err)
		}
		for _, f := range found {
			t.Errorf("it listens to all input: %s", f)
		}
	}
	// And the one that may is a hook for the keyboard.
	b, err := os.ReadFile("keys_windows.go")
	if n, kb := strings.Count(string(b), "procSetWindowsHookExW.Call("), strings.Count(string(b), "procSetWindowsHookExW.Call(whKeyboardLL,"); err != nil || n != 1 || kb != 1 {
		t.Errorf("%d hooks, %d of them for the keyboard, %v", n, kb, err)
	}
}
