// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Windows' taskbar is hidden, never closed: Explorer keeps running, so its shortcuts keep working. Hiding the
// window alone would leave its strip of the screen reserved, so the taskbar is first set to hide itself (which
// Explorer remembers across restarts), then its windows are hidden. What it was set to before is in a marker file
// from before the first change until after the last one is undone: whatever ends the process, the next start can
// put it back, and never takes our own auto-hide for the user's.

// taskbarMarker is the marker's file name in Settings.Dir.
const taskbarMarker = "glass-taskbar.json"

// The states of ABM_GETSTATE and ABM_SETSTATE.
const absAutoHide = 1

// restoreWait is how long Restore waits for Explorer to take the state back (it may be restarting). A var so tests
// don't wait it out.
var restoreWait = 3 * time.Second

// ErrNotBack is what Restore and ShowWindows return when Explorer didn't show the taskbar again as it was. Its text stands in
// Report.Tray, by which run knows it.
var ErrNotBack = errors.New("glass: Explorer didn't take the taskbar back; the next start tries again")

// explorer is the part of Windows the guard touches; tests fake it.
type explorer interface {
	state() (state uint32, ok bool) // ok false: there is no taskbar now
	setState(state uint32)
	bars() []uintptr // the taskbar's windows, one per monitor
	show(h uintptr, on bool)
	visible(h uintptr) bool
	// watch calls again whenever Explorer showed a taskbar or restarted, on one goroutine, until stop; stop
	// returns when no call is running any more. ending is called when Windows shuts down or signs out.
	watch(again, ending func()) (stop func(), err error)
	// at says what the pointer would hit there: a window's class, and whether it is Explorer's or of the programs that draw
	// the taskbar's flyouts.
	at(x, y int32) (class string, shells bool)
	front() uintptr // the active window
	// own says whether h is a window of the glass shell itself (not one of Orbithread's others: those are the user's).
	own(h uintptr) bool
	// activate makes h the active window, if Windows lets this process.
	activate(h uintptr)
}

type marker struct {
	State uint32 `json:"state"` // before the shell changed it
}

// Taskbar is the hidden Windows taskbar. Its methods may be called from any goroutine.
type Taskbar struct {
	ex   explorer
	dir  string
	orig uint32
	stop func()
	free func(restored bool) // lets the guard go (guard.go); nil: there is none

	mu      sync.Mutex
	shown   bool          // ShowWindows(true): the user wants to see it for now
	peek    bool          // Peek(true): it shows while the pointer is on it
	last    uintptr       // the window that was active before the peek
	done    bool          // Restore was called
	round   int           // which row of looks counts (lookOn)
	back    chan struct{} // closed when backErr says how the restore went; made by the first Restore
	backErr error
}

// StartTaskbar hides the Windows taskbar on every monitor and keeps it hidden until Restore. render.Open does this
// when Settings.HideTaskbar is set.
func StartTaskbar(s Settings) (*Taskbar, error) {
	var post guardPost
	if s.Guard != "" {
		post = func(state uint32) (func(bool), error) { return startGuard(s.Guard, s.Dir, state) }
	}
	return startTaskbar(systemExplorer(), s.Dir, post)
}

// RecoverTaskbar puts the taskbar back after a shell that ended without doing it. It works from the marker alone;
// without one it does nothing. The agent calls it at every start, before it opens a shell.
func RecoverTaskbar(dir string) error { return recoverTaskbar(systemExplorer(), dir) }

func startTaskbar(ex explorer, dir string, post guardPost) (*Taskbar, error) {
	if ex == nil {
		return nil, ErrUnsupported
	}
	if dir == "" {
		return nil, errors.New("glass: no folder for the taskbar's marker")
	}
	t := &Taskbar{ex: ex, dir: dir}
	m, err := readMarker(dir)
	switch {
	case err == nil: // the last shell never put it back: today's state is ours, the marker has the user's
		t.orig = m.State
	default:
		st, ok := ex.state()
		if !ok {
			return nil, errors.New("glass: Windows shows no taskbar")
		}
		t.orig = st
		if err := writeMarker(dir, marker{st}); err != nil {
			return nil, fmt.Errorf("glass: the taskbar stays, its state can't be saved: %w", err)
		}
	}
	if post != nil { // before anything is hidden: without its guard the taskbar stays
		if t.free, err = post(t.orig); err != nil {
			return nil, errors.Join(fmt.Errorf("glass: the taskbar stays, nothing would bring it back after an uninstall: %w", err), restoreTaskbar(ex, dir, t.orig))
		}
	}
	stop, err := ex.watch(t.hideAgain, func() { t.Restore() }) // Restore logs it, and whoever calls it later hears it
	if err != nil {
		back := restoreTaskbar(ex, dir, t.orig)
		t.letGo(back == nil)
		return nil, errors.Join(err, back)
	}
	t.stop = stop
	t.hideAgain()
	return t, nil
}

// peekWait is how long Peek waits for Explorer to show the taskbar, before it makes it slide in.
const peekWait = 300 * time.Millisecond

// hideAgain hides whatever Explorer shows. During a peek it only keeps the taskbar hiding by itself: a new Explorer
// must not take its strip from the windows.
func (t *Taskbar) hideAgain() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done || t.shown {
		return
	}
	t.hide()
	t.lookOn()
}

func (t *Taskbar) hide() {
	if st, ok := t.ex.state(); ok && st&absAutoHide == 0 {
		t.ex.setState(t.orig | absAutoHide)
	}
	if t.peek {
		return
	}
	for _, h := range t.ex.bars() {
		if t.ex.visible(h) {
			t.ex.show(h, false)
		}
	}
}

// hideLooks are the times between the looks that follow each hide. Explorer does what it is told later, while it slides the taskbar much later,
// and it may show the taskbar once more without an event that tells. Nothing runs after the last look.
var hideLooks = []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, 1600 * time.Millisecond}

// lookOn begins the looks anew; those that were under way end. With the lock held.
func (t *Taskbar) lookOn() {
	t.round++
	t.lookIn(hideLooks, t.round)
}

func (t *Taskbar) lookIn(waits []time.Duration, round int) {
	if len(waits) == 0 {
		return
	}
	time.AfterFunc(waits[0], func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.done || t.shown || t.peek || t.round != round {
			return
		}
		t.hide()
		t.lookIn(waits[1:], round)
	})
}

// Keep hides the taskbar if it shows though it shouldn't, whatever the reason: the shell calls it every minute. Explorer may take its time: not on
// the thread that draws.
func (t *Taskbar) Keep() {
	if t != nil && t.ex != nil {
		t.hideAgain()
	}
}

// oneAtATime is for the thread that hears of Explorer. While that waits for Explorer's answer Windows may call it with the next event, and the
// lock it holds then would never come free: such an event is answered after the one before. Its thread only.
type oneAtATime struct {
	busy  bool
	later []func() // what came meanwhile
}

func (o *oneAtATime) do(f func()) {
	if o.busy {
		o.later = append(o.later, f)
		return
	}
	o.busy = true
	defer func() { o.busy = false }()
	for f(); len(o.later) > 0; {
		f, o.later = o.later[0], o.later[1:]
		f()
	}
}

// ShowWindows shows the Windows taskbar as it was set (on), or hides it again, while the shell stays. on waits until it is
// seen to be there, up to restoreWait: not on the thread that draws. ErrNotBack when it isn't by then; nil also when it was
// hidden again or restored meanwhile.
func (t *Taskbar) ShowWindows(on bool) error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return nil
	}
	t.shown = on
	t.mu.Unlock()
	if !on {
		t.hideAgain()
		return nil
	}
	put := func() (wanted bool) { // the lock is held for one try only: Peek and Shown wait for it
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.done || !t.shown {
			return false
		}
		putBack(t.ex, t.orig)
		return true
	}
	for end := time.Now().Add(restoreWait); ; {
		if !put() {
			return nil
		}
		if time.Sleep(settle); isBack(t.ex, t.orig) {
			return nil
		}
		if !time.Now().Before(end) {
			break
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done || !t.shown { // that is why it isn't there
		return nil
	}
	return ErrNotBack
}

// Peek shows the taskbar's windows for a moment (on), and hides them again unless ShowWindows shows them. The taskbar stays
// set to hide by itself, so no window moves and the marker stays right; such a taskbar is 2 px high until it slides in,
// which it does when it becomes the active window. on takes up to peekWait: not on the thread that draws.
func (t *Taskbar) Peek(on bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.done || t.peek == on {
		t.mu.Unlock()
		return
	}
	t.peek = on
	bars := t.ex.bars()
	if !on {
		defer t.mu.Unlock()
		if before := t.last; before != 0 && slices.Contains(bars, t.ex.front()) { // nobody took it from the taskbar
			t.ex.activate(before)
		}
		t.last = 0
		if !t.shown {
			for _, h := range bars { // also one that is not visible yet: Explorer may just be showing it
				t.ex.show(h, false)
			}
			t.lookOn()
		}
		return
	}
	for _, h := range bars {
		t.ex.show(h, true)
	}
	t.mu.Unlock()
	if len(bars) == 0 {
		return
	}
	// The shell's button was clicked, so its hidden window may still have the keyboard, or Windows is just changing over (0): the
	// window to go back to is the one that comes to the front then.
	users := func(h uintptr) bool { return h != 0 && !t.ex.own(h) }
	for end := time.Now().Add(peekWait); (!t.ex.visible(bars[0]) || !users(t.ex.front())) && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done || !t.peek || !t.ex.visible(bars[0]) {
		return
	}
	if f := t.ex.front(); users(f) && !slices.Contains(bars, f) {
		t.last = f
	}
	t.ex.activate(bars[0])
}

// Has says whether the point (physical pixels) is on a taskbar, or on a flyout or menu of Explorer's that belongs to one.
func (t *Taskbar) Has(x, y int32) bool {
	if t == nil {
		return false
	}
	class, shells := t.ex.at(x, y)
	return shells && taskbarClass(class)
}

// taskbarClass: Explorer has the desktop and its folder windows too, so only what comes out of the taskbar counts.
func taskbarClass(class string) bool {
	switch class {
	case "Shell_TrayWnd", "Shell_SecondaryTrayWnd", // the bars
		"NotifyIconOverflowWindow", "TopLevelWindowForOverflowXamlIsland", // the hidden icons, Windows 10 and 11
		"TaskListThumbnailWnd", "XamlExplorerHostIslandWindow", // the previews of an app's windows
		"#32768", "Xaml_WindowedPopupClass", "tooltips_class32", // menus and tips
		"ControlCenterWindow", "Windows.UI.Core.CoreWindow": // quick settings, notifications, Start
		return true
	}
	return false
}

// Shown says whether ShowWindows brought the taskbar back.
func (t *Taskbar) Shown() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.shown
}

// Restore shows the taskbar and puts its state back. It is safe to call twice and on a nil Taskbar. When Explorer
// isn't there to take it, the marker stays, the next start does it, and the error is ErrNotBack. Every further call gives the
// first one's result, and waits for it.
func (t *Taskbar) Restore() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		<-t.back
		return t.backErr
	}
	t.done, t.back = true, make(chan struct{})
	t.mu.Unlock()
	err := restoreTaskbar(t.ex, t.dir, t.orig) // not from the marker: an uninstall may have taken that already
	if err != nil {
		log.Print(err)
	}
	if errors.Is(err, ErrNotBack) { // else only the marker couldn't be removed: the taskbar is there
		t.backErr = err
	}
	close(t.back) // before stop, which waits for the watch's thread: that may be in a Restore of its own
	t.letGo(err == nil)
	if t.stop != nil {
		t.stop()
	}
	return t.backErr
}

func (t *Taskbar) letGo(restored bool) {
	if t.free != nil {
		t.free(restored)
	}
}

func recoverTaskbar(ex explorer, dir string) error {
	m, err := readMarker(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if ex == nil {
		return ErrUnsupported
	}
	if err != nil { // it can't be read, but it is there: the taskbar is hidden. A visible one is the safe guess.
		m = marker{}
	}
	return restoreTaskbar(ex, dir, m.State)
}

// restoreTaskbar puts the taskbar back to state and removes the marker once it is seen to be back.
func restoreTaskbar(ex explorer, dir string, state uint32) error {
	if !putBackWithin(ex, state, restoreWait) {
		return ErrNotBack
	}
	if err := os.Remove(filepath.Join(dir, taskbarMarker)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// settle is between putting the taskbar back and the look whether it is there: Explorer does what it is told a little later.
const settle = 50 * time.Millisecond

func putBackWithin(ex explorer, state uint32, d time.Duration) bool {
	for end := time.Now().Add(d); ; {
		putBack(ex, state)
		if time.Sleep(settle); isBack(ex, state) {
			return true
		}
		if !time.Now().Before(end) {
			return false
		}
	}
}

// putBack shows every taskbar and sets the state. It shows also what is visible: Explorer may still have a hide of ours to do, and does
// one after the other.
func putBack(ex explorer, state uint32) {
	for _, h := range ex.bars() {
		ex.show(h, true)
	}
	if st, ok := ex.state(); ok && st&absAutoHide != state&absAutoHide {
		ex.setState(state)
	}
}

// isBack says whether every taskbar is visible and Explorer has the state.
func isBack(ex explorer, state uint32) bool {
	bars := ex.bars()
	st, ok := ex.state()
	if !ok || len(bars) == 0 || st&absAutoHide != state&absAutoHide {
		return false
	}
	for _, h := range bars {
		if !ex.visible(h) {
			return false
		}
	}
	return true
}

func readMarker(dir string) (m marker, err error) {
	b, err := os.ReadFile(filepath.Join(dir, taskbarMarker))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}

// writeMarker writes the marker whole or not at all, and to the disk before it returns.
func writeMarker(dir string, m marker) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, taskbarMarker+".*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	err = errors.Join(err, f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, taskbarMarker))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// release lets the next one take owner and then says that this one is done. The other way round, who waits for done may
// find owner still taken.
func release(owner *sync.Mutex, done chan struct{}) {
	owner.Unlock()
	close(done)
}
