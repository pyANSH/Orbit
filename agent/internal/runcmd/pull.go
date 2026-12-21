// SPDX-License-Identifier: GPL-3.0-or-later

package runcmd

import (
	"fmt"
	"io"
	"sync"

	"orbit/internal/config"
)

// PullText is what gets the newest code into a command's folder (SavedCommand.Pull): the project's own git remote,
// with the person's own git and its sign-in. Never a merge and never a change of what is there: when the folder has
// changes of its own in the way, git refuses and the command doesn't run.
const PullText = "git pull --ff-only"

type startFunc = func(c config.SavedCommand, out io.Writer) (Proc, error)

// pullFirst starts PullText in the command's shell and folder, and the command itself once that worked: one run, with
// one output, one time limit and one Stop.
func pullFirst(start startFunc) startFunc {
	return func(c config.SavedCommand, out io.Writer) (Proc, error) {
		pull := c
		pull.Text, pull.Pull = PullText, false
		fmt.Fprintf(out, "$ %s\n", PullText)
		p, err := start(pull, out)
		if err != nil {
			return nil, err
		}
		c.Pull = false
		return &chain{now: p, next: func() (Proc, error) { return start(c, out) }, out: out}, nil
	}
}

type chain struct {
	mu     sync.Mutex
	now    Proc
	killed bool
	next   func() (Proc, error)
	out    io.Writer
}

func (c *chain) Wait() int {
	if code := c.now.Wait(); code != 0 { // only Wait changes now
		c.mu.Lock()
		killed := c.killed
		c.mu.Unlock()
		if killed { // stopped or out of time, not a failed fetch
			return code
		}
		fmt.Fprintf(c.out, "\nOrbithread: the newest code couldn't be fetched, so the command didn't run.\n")
		return code
	}
	c.mu.Lock()
	if c.killed {
		c.mu.Unlock()
		return -1
	}
	p, err := c.next()
	if err != nil {
		c.mu.Unlock()
		fmt.Fprintf(c.out, "\nOrbithread: the command couldn't start: %v\n", err)
		return -1
	}
	c.now = p
	c.mu.Unlock()
	return p.Wait()
}

func (c *chain) Kill() {
	c.mu.Lock()
	c.killed = true
	p := c.now
	c.mu.Unlock()
	p.Kill()
}
