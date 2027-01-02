// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary is the guard too, so that a real process is started. It has no taskbar to put back: exit is enough.
func TestMain(m *testing.M) {
	if strings.HasPrefix(filepath.Base(os.Args[0]), guardCopy) {
		os.Exit(runGuard(newFake(os.TempDir(), 0), os.Stdin, os.Stdout))
	}
	hideLooks = nil // TestTaskbarLooks has them; the others change the fake without its lock
	os.Exit(m.Run())
}

// guardOf posts a guard on f that runs here, and says when it ended.
func guardOf(f *fakeExplorer) (guardPost, *io.PipeWriter, chan int) {
	in, to := io.Pipe()
	ended := make(chan int, 1)
	return func(state uint32) (func(bool), error) {
		marker := filepath.Join(f.dir, taskbarMarker)
		out, ready := io.Pipe()
		go func() { ended <- runGuard(f, in, ready) }()
		io.WriteString(to, itoa(state)+" "+marker+"\n")
		b := make([]byte, 16)
		if n, err := out.Read(b); err != nil || strings.TrimSpace(string(b[:n])) != guardReady {
			return nil, errors.New("not ready")
		}
		return func(restored bool) {
			if restored {
				io.WriteString(to, guardDone+"\n")
			}
			to.Close()
		}, nil
	}, to, ended
}

func itoa(n uint32) string { return string(rune('0' + n)) }

// Windows removes the package: the process dies, the marker goes with the data, nothing starts again.
func TestGuardAfterUninstall(t *testing.T) {
	for _, st := range []uint32{0, 1, 3} {
		dir := t.TempDir()
		f := newFake(dir, st)
		post, died, ended := guardOf(f)
		if _, err := startTaskbar(f, dir, post); err != nil {
			t.Fatal(err)
		}
		f.check(t, "hidden", st|absAutoHide, false)
		if err := os.Remove(filepath.Join(dir, taskbarMarker)); err != nil {
			t.Fatal(err)
		}
		died.Close()
		if c := <-ended; c != 0 {
			t.Errorf("the guard ended with %d", c)
		}
		f.check(t, "after the uninstall", st, true)
	}
}

func TestGuardLetGo(t *testing.T) {
	dir := t.TempDir()
	f := newFake(dir, 0)
	post, _, ended := guardOf(f)
	tb, err := startTaskbar(f, dir, post)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, taskbarMarker)) // the data went first: Restore doesn't need it
	tb.Restore()
	f.check(t, "restored", 0, true)
	f.mu.Lock()
	f.st = 1 // the user hides it now: a guard that still acts would undo that
	f.mu.Unlock()
	if c := <-ended; c != 0 {
		t.Errorf("the guard ended with %d", c)
	}
	f.check(t, "the user's own change", 1, true)
}

// Explorer was gone when the shell gave the taskbar back: the guard goes on trying.
func TestGuardTakesOver(t *testing.T) {
	defer func(d time.Duration) { restoreWait = d }(restoreWait)
	restoreWait = 60 * time.Millisecond
	dir := t.TempDir()
	f := newFake(dir, 0)
	post, _, ended := guardOf(f)
	tb, err := startTaskbar(f, dir, post)
	if err != nil {
		t.Fatal(err)
	}
	dead := func(on bool) { f.mu.Lock(); f.dead = on; f.mu.Unlock() }
	dead(true)
	tb.Restore()
	dead(false)
	if c := <-ended; c != 0 {
		t.Errorf("the guard ended with %d", c)
	}
	f.check(t, "Explorer is back", 0, true)
}

func TestNoGuardNoHiding(t *testing.T) {
	dir := t.TempDir()
	f := newFake(dir, 0)
	broken := errors.New("blocked")
	if _, err := startTaskbar(f, dir, func(uint32) (func(bool), error) { return nil, broken }); !errors.Is(err, broken) {
		t.Errorf("%v", err)
	}
	f.check(t, "it stays", 0, true)
	if hasMarker(dir) || f.again != nil {
		t.Error("something was started")
	}
	// The watch fails after the guard was posted: the guard goes too.
	f.watchErr = errors.New("no thread")
	post, _, ended := guardOf(f)
	if _, err := startTaskbar(f, dir, post); !errors.Is(err, f.watchErr) {
		t.Errorf("%v", err)
	}
	if c := <-ended; c != 0 {
		t.Errorf("the guard ended with %d", c)
	}
}

func TestGuardInput(t *testing.T) {
	for _, c := range []struct {
		in   string
		code int
	}{{"", 0}, {"1", 0}, {"what\n", 2}, {"0\ndone\n", 0}} {
		f := newFake(t.TempDir(), 1)
		f.vis = map[uintptr]bool{}
		if got := runGuard(f, strings.NewReader(c.in), io.Discard); got != c.code {
			t.Errorf("%q: %d", c.in, got)
		}
		f.check(t, c.in, 1, false)
	}
	defer func(d time.Duration) { guardTries = d }(guardTries)
	guardTries = 0
	f := newFake(t.TempDir(), 0)
	f.dead = true
	if got := runGuard(f, strings.NewReader("0\n"), io.Discard); got != 1 {
		t.Errorf("no Explorer: %d", got)
	}
}

func TestGuardProcess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stale := filepath.Join(dir, guardCopy+"old.exe")
	os.WriteFile(stale, nil, 0o600)
	for _, restored := range []bool{true, false} {
		free, err := startGuard(exe, dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		free(restored)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(left) != 1 || left[0] == stale {
		t.Errorf("one copy: %v", left)
	}
	for end := time.Now().Add(5 * time.Second); os.Remove(left[0]) != nil; time.Sleep(20 * time.Millisecond) { // it still runs
		if time.Now().After(end) {
			t.Fatal("the guard doesn't end")
		}
	}
	if _, err := startGuard(filepath.Join(dir, "none.exe"), dir, 0); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a package without it: %v", err)
	}
}

// Orbithread crashed: the marker is still there. Once the guard has put the taskbar back it is wrong, and what the user
// sets then stays through the next start.
func TestGuardAfterCrash(t *testing.T) {
	dir := t.TempDir()
	f := newFake(dir, 0)
	post, died, ended := guardOf(f)
	if _, err := startTaskbar(f, dir, post); err != nil {
		t.Fatal(err)
	}
	died.Close()
	if c := <-ended; c != 0 {
		t.Errorf("the guard ended with %d", c)
	}
	f.check(t, "after the crash", 0, true)
	if hasMarker(dir) {
		t.Error("the marker is still there")
	}
	f.setState(1) // the user turns auto-hide on
	if err := recoverTaskbar(f, dir); err != nil {
		t.Error(err)
	}
	f.check(t, "the next start", 1, true)
}

// A shell that started again while the guard was at work has a marker of its own.
func TestGuardLeavesNewMarker(t *testing.T) {
	dir := t.TempDir()
	f := newFake(dir, 0)
	if err := writeMarker(dir, marker{0}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, taskbarMarker)
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	in, to := io.Pipe()
	out, ready := io.Pipe()
	ended := make(chan int, 1)
	go func() { ended <- runGuard(f, in, ready) }()
	io.WriteString(to, "0 "+path+"\n")
	out.Read(make([]byte, 16))
	if err := writeMarker(dir, marker{1}); err != nil {
		t.Fatal(err)
	}
	to.Close()
	if c := <-ended; c != 0 {
		t.Errorf("the guard ended with %d", c)
	}
	if m, err := readMarker(dir); err != nil || m.State != 1 {
		t.Errorf("the new marker: %+v, %v", m, err)
	}
}
