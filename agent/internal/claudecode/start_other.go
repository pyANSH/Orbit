// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin

package claudecode

import (
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// start starts cmd in a process group of its own, so that it and everything it starts end together.
func start(cmd *exec.Cmd) (group, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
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
