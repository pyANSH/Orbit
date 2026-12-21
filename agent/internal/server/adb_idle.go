// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"cmp"
	"context"
	"os/exec"
	"sync"
	"time"

	"orbit/internal/adb"
)

// Orbit's own adb server (adb.ServerPort) holds the phone's connection and answers any program on this PC, other
// users' too: it runs only while Orbit uses it. Every adb command Orbit runs counts while its context lives (a
// stream's capture and injector for as long as the stream, a quick command for a moment); adbIdleWait after the
// last one ends, `adb kill-server` stops Orbit's server (never adb's shared one on 5037), and StopAdb stops it when
// Orbit quits. The next use starts it again and reconnects the phone from its remembered address (adbConnected).
// The phone's screen through the Orbit app (PROTOCOL 52.5) runs no adb, so it is unaffected.

const adbIdleWait = 2 * time.Minute

type adbUse struct {
	mu    sync.Mutex
	n     int      // adb commands whose context is live
	gen   uint64   // bumps on every command: a timer armed before it does nothing
	path  string   // the adb binary that last ran
	port  int      //
	exec  adb.Exec // and how it ran (adbExec then)
	timer *time.Timer
	wait  time.Duration // tests: instead of adbIdleWait
}

// adbCounted wraps adbExec so each command counts while its context lives.
func (s *Server) adbCounted(port int) adb.Exec {
	run := adbExec
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		u := &s.ext().adb
		u.mu.Lock()
		u.n++
		u.gen++
		u.path, u.port, u.exec = name, port, run
		if u.timer != nil {
			u.timer.Stop()
			u.timer = nil
		}
		u.mu.Unlock()
		context.AfterFunc(ctx, s.adbDone)
		return run(ctx, name, args...)
	}
}

// adbDone: one command's context ended; the last one arms the idle stop.
func (s *Server) adbDone() {
	u := &s.ext().adb
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.n--; u.n > 0 {
		return
	}
	gen, wait := u.gen, cmp.Or(u.wait, adbIdleWait)
	u.timer = time.AfterFunc(wait, func() { s.adbIdleStop(gen) })
}

// adbIdleStop stops Orbit's adb server if nothing ran since the timer was armed. The lock is held while adb stops,
// so a command starting meanwhile waits and then starts a fresh server.
func (s *Server) adbIdleStop(gen uint64) {
	u := &s.ext().adb
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.n > 0 || u.gen != gen || u.path == "" {
		return
	}
	u.timer = nil
	s.adbKill(u)
}

// StopAdb stops Orbit's own adb server now (Orbit quits), whatever still uses it.
func (s *Server) StopAdb() {
	u := &s.ext().adb
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	if u.path != "" {
		s.adbKill(u)
	}
}

// adbKill runs `adb kill-server` on Orbit's port (KillServer refuses adb's shared 5037); u.mu is held.
func (s *Server) adbKill(u *adbUse) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := (adb.Client{Path: u.path, Exec: u.exec, Port: u.port}).KillServer(ctx); err == nil {
		logf("mirror: Orbithread's adb server stopped")
	}
	u.path = ""
}
