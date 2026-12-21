// SPDX-License-Identifier: GPL-3.0-or-later

package runcmd

import (
	"errors"
	"io"
	"strings"
	"testing"

	"orbit/internal/config"
)

type fixedProc struct {
	code int
	wait chan struct{} // nil: ends at once
}

func (p *fixedProc) Wait() int {
	if p.wait != nil {
		<-p.wait
	}
	return p.code
}

func (p *fixedProc) Kill() {
	if p.wait != nil {
		close(p.wait)
	}
}

// The newest code first (SavedCommand.Pull): the command runs only once the pull worked.
func TestPullFirst(t *testing.T) {
	for name, c := range map[string]struct {
		pull, cmd int
		started   string
		code      int
		says      string
	}{
		"worked":             {0, 0, "git pull --ff-only|make", 0, "$ git pull --ff-only"},
		"the command failed": {0, 2, "git pull --ff-only|make", 2, "$ git pull --ff-only"},
		"the pull failed":    {1, 0, "git pull --ff-only", 1, "couldn't be fetched, so the command didn't run"},
	} {
		var started []string
		out := &Output{}
		p, err := pullFirst(func(sc config.SavedCommand, _ io.Writer) (Proc, error) {
			started = append(started, sc.Text)
			if sc.Dir != "/work/app" || sc.Pull {
				t.Errorf("%s: started with %+v", name, sc)
			}
			if sc.Text == PullText {
				return &fixedProc{code: c.pull}, nil
			}
			return &fixedProc{code: c.cmd}, nil
		})(config.SavedCommand{Text: "make", Dir: "/work/app", Pull: true}, out)
		if err != nil {
			t.Fatal(err)
		}
		code := p.Wait()
		text, _ := out.Text()
		if code != c.code || strings.Join(started, "|") != c.started || !strings.Contains(text, c.says) {
			t.Errorf("%s: %d %v %q", name, code, started, text)
		}
	}
	if _, err := pullFirst(func(config.SavedCommand, io.Writer) (Proc, error) { return nil, errors.New("no shell") })(config.SavedCommand{Text: "make"}, &Output{}); err == nil {
		t.Error("a pull that can't start gave no error")
	}
}

// Stopped while the code is fetched: the command never starts, whatever the pull ends with.
func TestPullFirstStopped(t *testing.T) {
	for _, code := range []int{0, -1} {
		n, out := 0, &Output{}
		p, _ := pullFirst(func(config.SavedCommand, io.Writer) (Proc, error) {
			n++
			return &fixedProc{code: code, wait: make(chan struct{})}, nil
		})(config.SavedCommand{Text: "make"}, out)
		p.Kill()
		if got := p.Wait(); got == 0 || n != 1 {
			t.Errorf("pull ended with %d: %d, %d started", code, got, n)
		}
		if text, _ := out.Text(); strings.Contains(text, "fetched") {
			t.Errorf("a stopped one reads as a failed fetch: %q", text)
		}
	}
}

// A long output of a command for agents keeps its start and its end.
func TestOutputTail(t *testing.T) {
	o := &Output{Tail: true}
	io.WriteString(o, "first line\n")
	for i := 0; i < 5000; i++ {
		io.WriteString(o, strings.Repeat("m", 60)+"\n")
	}
	io.WriteString(o, "error: what went wrong\n")
	text, cut := o.Text()
	if !cut || !strings.HasPrefix(text, "first line\n") || !strings.HasSuffix(text, "error: what went wrong\n") || strings.Count(text, TailMark) != 1 {
		t.Errorf("cut %v, %d bytes, ends %q", cut, len(text), text[len(text)-60:])
	}
	if len(text) > MaxOutput+TailOutput+len(TailMark)+2 {
		t.Errorf("%d bytes", len(text))
	}
	short := &Output{Tail: true}
	io.WriteString(short, "all of it\n")
	if text, cut := short.Text(); cut || text != "all of it\n" {
		t.Errorf("a short one: %v %q", cut, text)
	}
}
