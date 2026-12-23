// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin || linux

package claudecode

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Find is Claude Code on this Mac or Linux computer (there only for heavy work, PROTOCOL 61): on the PATH, else where its installers put it (macCandidates). An app opened from
// the Finder or at login has only the system's PATH, so the usual places are looked at too.
func Find() (string, error) {
	var cands []string
	if p, err := exec.LookPath("claude"); err == nil {
		cands = append(cands, p)
	}
	home, _ := os.UserHomeDir()
	cands = append(cands, macCandidates(home)...)
	for _, p := range cands {
		if !filepath.IsAbs(p) {
			continue
		}
		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
			continue
		}
		return p, nil
	}
	return "", ErrNotFound
}

// start starts cmd in a process group of its own, so that it and everything it starts end together (Close, Version's
// timeout). Its PATH also has Claude Code's own folder and Homebrew's (macPath): the npm install is a Node script
// that finds node there. Should Orbit itself go away first, Claude Code sees its standard input end and stops.
func start(cmd *exec.Cmd) (group, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = append(cmd.Environ(), "PATH="+macPath(cmd.Path, os.Getenv("PATH")))
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &pgroup{pid: cmd.Process.Pid}, nil
}

// pgroup is the process group a process leads.
type pgroup struct {
	once sync.Once
	pid  int
}

func (g *pgroup) end() {
	g.once.Do(func() { syscall.Kill(-g.pid, syscall.SIGKILL) })
}
