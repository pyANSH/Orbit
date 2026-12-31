// SPDX-License-Identifier: GPL-3.0-or-later

package core

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The guard is a second, tiny program (cmd/orbit-guard) that puts the taskbar back when the process that hid it is gone
// without having done so. The next start does that from the marker, but when Windows removes the Microsoft Store
// package there is none: Windows ends the package's processes and deletes its data, the marker too.
//
// Windows takes every program that lies in the package's folder for a part of it and ends it with the rest, however it
// was started. So the guard runs from a copy in the data folder: that one isn't the package's, and lives on. All it
// knows comes through its input: first the taskbar's state and the marker's path, then "done" once the taskbar is back. An input that ends
// without that word means that the shell is dead; the guard restores the taskbar, removes the marker of the change it has
// just undone, and ends.

const (
	// GuardName is the guard's file name next to Orbit.exe in the package.
	GuardName = "OrbitGuard.exe"

	guardReady = "ready"
	guardDone  = "done"
	guardCopy  = "glass-guard-" // and part of its hash: a new version never meets the old one still running
)

// How long the guard tries (Explorer may be restarting, and nobody tries after it), and how long its start may take.
var (
	guardTries = time.Minute
	guardStart = 10 * time.Second
)

// guardPost posts a guard that knows the taskbar's state. The marker is there already. free lets the guard go; restored
// false leaves the taskbar to it.
type guardPost func(state uint32) (free func(restored bool), err error)

// Guard is the guard's whole work. It returns the process' exit code.
func Guard(in io.Reader, out io.Writer) int { return runGuard(systemExplorer(), in, out) }

func runGuard(ex explorer, in io.Reader, out io.Writer) int {
	r := bufio.NewReader(in)
	line, err := r.ReadString('\n')
	if err != nil { // the shell ended before it hid anything
		return 0
	}
	num, path, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
	state, err := strconv.ParseUint(num, 10, 32)
	if err != nil || ex == nil {
		return 2
	}
	mine := changedAt(path)
	if _, err := fmt.Fprintln(out, guardReady); err != nil {
		return 2
	}
	if line, _ := r.ReadString('\n'); strings.TrimSpace(line) == guardDone {
		return 0
	}
	if !putBackWithin(ex, uint32(state), guardTries) {
		return 1
	}
	// Left there, the next start would take the taskbar for hidden and undo what the user set meanwhile. One that was
	// written since belongs to a shell that runs again.
	if at := changedAt(path); !at.IsZero() && at.Equal(mine) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 1
		}
	}
	return 0
}

// changedAt is when a file was written; zero: there is none.
func changedAt(path string) time.Time {
	if path == "" {
		return time.Time{}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// placeGuard copies the guard out of the package into dir, unless it is there, and removes older ones.
func placeGuard(exe, dir string) (string, error) {
	prog, err := os.ReadFile(exe)
	if err != nil {
		return "", err
	}
	sum := fnv.New64a() // only a name; crypto would bring the guard 32 MB of its own
	sum.Write(prog)
	path := filepath.Join(dir, fmt.Sprintf("%s%x.exe", guardCopy, sum.Sum64()))
	old, _ := filepath.Glob(filepath.Join(dir, guardCopy+"*"))
	for _, p := range old {
		if p != path {
			os.Remove(p) // one that still runs stays until the next time
		}
	}
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, prog) {
		return path, nil
	}
	f, err := os.CreateTemp(dir, guardCopy+"*.tmp")
	if err != nil {
		return "", err
	}
	_, err = f.Write(prog)
	err = errors.Join(err, f.Chmod(0o700), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return path, nil
}

func startGuard(exe, dir string, state uint32) (free func(restored bool), err error) {
	path, err := placeGuard(exe, dir)
	if err != nil {
		return nil, err
	}
	cmd := guardCommand(path)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	said := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(out).ReadString('\n')
		said <- strings.TrimSpace(line)
		cmd.Wait()
	}()
	fmt.Fprintln(in, state, realPath(filepath.Join(dir, taskbarMarker)))
	select {
	case s := <-said:
		if s == guardReady {
			return func(restored bool) {
				if restored {
					fmt.Fprintln(in, guardDone)
				}
				in.Close()
			}, nil
		}
	case <-time.After(guardStart):
	}
	cmd.Process.Kill()
	in.Close()
	return nil, errors.New("the guard didn't start")
}
