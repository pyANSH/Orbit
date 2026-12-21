// SPDX-License-Identifier: GPL-3.0-or-later

package claudecode

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Continuing a session that has ended with one more prompt (PROTOCOL 62.4): `claude -p --resume <id>` in the
// session's own folder, the prompt on standard input. The user's own Claude Code with the user's own settings: Orbit
// adds no permission mode and no flag that skips a permission prompt, so what Claude Code would ask about still
// reaches the user (its PermissionRequest hook) or is refused. The caller makes sure the session isn't open anywhere.

// group is a started process with everything it starts: end kills them all and lets go of the group (once; later
// calls do nothing).
type group interface{ end() }

// ResumeOptions is one prompt for an ended session.
type ResumeOptions struct {
	Exe     string // Claude Code (Locate; in WSL its Linux path)
	Dir     string // the session's folder (in WSL a Linux path)
	Session string // ValidSession
	Prompt  string
	Mark    string // what RunEnv is set to for Claude Code and its hooks: letters and digits
	WSL     *WSL   // nil: on this computer
}

// RunEnv tells `Orbit hook` that a session's events come from a run Orbit started, and for which prompt.
const RunEnv = "ORBIT_TALK_RUN"

// resumeArgs are all the arguments Claude Code gets.
func resumeArgs(session string) []string { return []string{"-p", "--resume", session} }

// resumePID is the line the WSL shell prints first: its process id, which exec keeps for Claude Code.
const resumePID = "orbit-pid "

const wslResumeLine = `echo "` + resumePID + `$$"; ` + WSLShellLine

// Resumed is one such run.
type Resumed struct {
	cmd  *exec.Cmd
	grp  group
	wsl  *WSL
	out  runOutput
	once sync.Once
	done chan struct{}
	err  error
}

// Resume starts it. Wait waits for its end; Kill ends it with everything it started.
func Resume(o ResumeOptions) (*Resumed, error) {
	if !ValidSession(o.Session) {
		return nil, errors.New("not a Claude Code session id")
	}
	if strings.TrimSpace(o.Prompt) == "" {
		return nil, errors.New("nothing to send")
	}
	for _, r := range o.Mark {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return nil, errors.New("not a run's mark")
		}
	}
	var cmd *exec.Cmd
	if o.WSL != nil {
		args, err := o.WSL.command(o.Exe, o.Dir, resumeArgs(o.Session))
		if err != nil {
			return nil, err
		}
		if i := slices.Index(args, WSLShellLine); i >= 0 {
			args[i] = wslResumeLine
		}
		cmd = exec.Command(o.WSL.Exe, args...)
	} else {
		if st, err := os.Stat(o.Dir); !filepath.IsAbs(o.Dir) || err != nil || !st.IsDir() {
			return nil, errors.New("the session's folder isn't there any more")
		}
		cmd = exec.Command(o.Exe, resumeArgs(o.Session)...)
		cmd.Dir = o.Dir
	}
	cmd.Env = resumeEnv(os.Environ(), o.Mark, o.WSL != nil)
	cmd.Stdin = strings.NewReader(o.Prompt)
	r := &Resumed{cmd: cmd, wsl: o.WSL, done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = &r.out, &r.out
	g, err := start(cmd)
	if err != nil {
		return nil, err
	}
	r.grp = g
	go func() {
		r.err = cmd.Wait()
		g.end() // whatever it left running
		close(r.done)
	}()
	return r, nil
}

// resumeEnv is Orbit's environment without what a Claude Code that started Orbit left in it, with the run's mark.
func resumeEnv(env []string, mark string, wsl bool) []string {
	var out []string
	wslenv := ""
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		switch up := strings.ToUpper(k); {
		case up == "WSLENV" && wsl:
			wslenv = v
			continue
		case up == "CLAUDECODE", up == "CLAUDE_CODE_ENTRYPOINT", up == "CLAUDE_CODE_SESSION_ID", up == RunEnv, up == "T3CODE_THREAD_ID":
			continue
		}
		out = append(out, e)
	}
	out = append(out, RunEnv+"="+mark)
	if wsl { // wsl.exe takes only what WSLENV names across
		out = append(out, "WSLENV="+strings.TrimPrefix(wslenv+":"+RunEnv, ":"))
	}
	return out
}

// Wait waits for the run's end: nil when Claude Code finished, else an error with the last line it wrote ("" when it
// wrote none).
func (r *Resumed) Wait() (last string, err error) {
	<-r.done
	return r.out.last(), r.err
}

// Kill ends the run and everything it started, and returns once it is gone (a few seconds at most).
func (r *Resumed) Kill() {
	r.once.Do(func() {
		if r.wsl != nil { // ending wsl.exe may leave the Linux process running: that one is ended first
			if pid := r.out.pid(); pid > 1 {
				var a []string
				if r.wsl.Distro != "" {
					a = append(a, "-d", r.wsl.Distro)
				}
				k := exec.Command(r.wsl.Exe, append(a, "--exec", "/bin/sh", "-c", `kill -TERM "$0"`, strconv.Itoa(pid))...)
				if g, err := start(k); err == nil {
					stop := time.AfterFunc(5*time.Second, g.end)
					k.Wait()
					stop.Stop()
					g.end()
				}
				select {
				case <-r.done:
				case <-time.After(5 * time.Second):
				}
			}
		}
		r.grp.end()
	})
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
	}
}

// runOutput keeps the first bytes (the WSL shell's process id) and the last ones of what a run wrote.
type runOutput struct {
	mu   sync.Mutex
	head []byte
	tail []byte
}

func (t *runOutput) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n := 4096 - len(t.head); n > 0 {
		t.head = append(t.head, p[:min(n, len(p))]...)
	}
	if t.tail = append(t.tail, p...); len(t.tail) > 4096 {
		t.tail = bytes.Clone(t.tail[len(t.tail)-4096:])
	}
	return len(p), nil
}

func (t *runOutput) pid() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	for l := range strings.Lines(string(t.head)) {
		if v, ok := strings.CutPrefix(l, resumePID); ok && strings.HasSuffix(l, "\n") {
			n, _ := strconv.Atoi(strings.TrimSpace(v))
			return n
		}
	}
	return 0
}

func (t *runOutput) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(t.tail)), "\n")
	l := strings.TrimSpace(lines[len(lines)-1])
	if strings.HasPrefix(l, resumePID) {
		return ""
	}
	return l
}

// Locate is Claude Code on this computer: Find, and on Linux the PATH and its installers' folders.
func Locate() (string, error) {
	p, err := Find()
	if !errors.Is(err, ErrUnsupported) || runtime.GOOS == "windows" {
		return p, err
	}
	var cands []string
	if p, err := exec.LookPath("claude"); err == nil {
		cands = append(cands, p)
	}
	home, _ := os.UserHomeDir()
	for _, p := range append(cands, macCandidates(home)...) {
		if st, err := os.Stat(p); filepath.IsAbs(p) && err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	return "", ErrNotFound
}
