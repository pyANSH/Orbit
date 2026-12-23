// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
)

// The meeting's notes from the real Claude Code (PROTOCOL 49.9), run by hand on Linux, where Claude Code runs as in
// WSL: ORBIT_CLAUDE_NOTES=<folder> with 0001.jpg… in it, and `claude` signed in on the PATH. It costs a little of the
// user's Claude usage (the cheapest model, Haiku), so it never runs otherwise. WSL is played by this Linux: the
// vault is a folder WSL has no path for (as G:\ is), so Claude reads the copy Orbit makes in its data folder
// (C:\Orbit\claude, "mounted" at a temporary folder), with the same arguments as on Windows (claudecode.Args:
// read-only tools, no web, no MCP server). The note, its screenshots and what Claude did are kept in
// <folder>/out.
func TestNotesRealClaude(t *testing.T) {
	src := os.Getenv("ORBIT_CLAUDE_NOTES")
	if src == "" {
		t.Skip("set ORBIT_CLAUDE_NOTES to a folder of screenshots to run the real Claude Code")
	}
	exe, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("no claude on the PATH")
	}
	re := newRecEnv(t)
	f := useFakeWSL(t)
	winClaudeDir(t) // Orbit's data folder is C:\Orbit\claude (relative to a temporary working folder)
	mnt, home := t.TempDir(), t.TempDir()
	cwd, _ := os.Getwd()
	os.MkdirAll(filepath.Join(mnt, "Orbit", "claude"), 0o700)
	if err := os.Symlink(filepath.Join(mnt, "Orbit", "claude"), filepath.Join(cwd, `C:\Orbit\claude`)); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.info.Home, f.info.Claude, f.info.Mounts = home, exe, []claudecode.Mount{{Win: "C:", Dir: mnt}}
	f.mu.Unlock()
	setWhere(re.claudeEnv, config.ClaudeWhereWSL, "", "")
	re.cfg.Update(func(c *config.Config) error { c.Voice.Claude.Model = "haiku"; return nil })

	var mu sync.Mutex
	var did []string // what Claude did: its tools, its arguments
	claudeStart = func(o claudecode.Options) (claudeConv, error) {
		a, err := claudecode.Args(o)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		did = append(did, "claude "+strings.Join(a, " "))
		mu.Unlock()
		return startReal(o.Exe, o.Dir, a, func(l claudecode.Line) {
			if l.Kind == claudecode.Tool {
				mu.Lock()
				did = append(did, "tool: "+l.Tool)
				mu.Unlock()
			}
		})
	}

	// the meeting: 20 lines about three things, a screenshot of each, the folder of a meeting whose notes failed
	vt, err := re.srv.vaultOpen()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 9, 11, 5, 0, 0, time.Local)
	dir := filepath.Join(vt.Root(), recMeetings, "2026-12-09 11-05 Teams call")
	os.MkdirAll(filepath.Join(dir, recShotsDir), 0o700)
	mark, _ := json.Marshal(map[string]any{"start": start.Format(time.RFC3339), "call": "Teams"})
	os.WriteFile(filepath.Join(dir, recMarker), mark, 0o600)
	os.Chtimes(filepath.Join(dir, recMarker), start, start)
	lines := []string{
		"00:02 Them: Hi everyone, thanks for joining. Three things today: pricing, the roadmap and hiring.",
		"00:10 Me: Sounds good. Priya, do you want to start with pricing?",
		"00:15 Them: Sure. I'm sharing the pricing slide now, you should see three plans.",
		"00:31 Them: The idea is to keep Basic cheap and push teams to the per-user plan.",
		"00:48 Me: I like that. Do we keep a free trial?",
		"00:55 Them: Yes, fourteen days, no card needed.",
		"01:12 Me: Okay, let's go with the prices on the slide then. That's decided.",
		"01:20 Them: Great. Next, the roadmap. Switching to the roadmap slide.",
		"01:35 Them: One thing a month for the first quarter, as you see there.",
		"01:52 Me: The iPhone app in February feels tight. Can Sam confirm?",
		"02:05 Them: Sam isn't here today, I'll ask him and come back by Friday.",
		"02:20 Me: Thanks. Let's keep the order but treat February as a target.",
		"02:41 Them: Last one, hiring. Here's the hiring slide.",
		"02:58 Them: We need the people on the slide, and the start date matters for the roadmap.",
		"03:10 Me: Who writes the job posts?",
		"03:14 Them: I can do the engineering ones this week.",
		"03:22 Me: And I'll write the designer one by Wednesday.",
		"03:40 Them: Do we use a recruiter?",
		"03:46 Me: Not sure yet, let's decide next week.",
		"03:58 Them: Okay, that's all from me. Bye!",
	}
	var tr strings.Builder
	tr.WriteString("---\nmeeting: 2026-12-09T11:05\ntags:\n  - meeting\n---\n\n# Transcript: Teams call, 9 December 2026 11:05\n\n")
	for _, l := range lines {
		at, rest, _ := strings.Cut(l, " ")
		who, text, _ := strings.Cut(rest, ": ")
		fmt.Fprintf(&tr, "**[%s] %s:** %s\n\n", at, who, text)
	}
	os.WriteFile(filepath.Join(dir, recTranscript), []byte(tr.String()), 0o600)
	for i, at := range []int{16, 81, 162} {
		b, err := os.ReadFile(filepath.Join(src, fmt.Sprintf("%04d.jpg", i+1)))
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, recShotsDir, fmt.Sprintf("%04d.jpg", i+1))
		os.WriteFile(p, b, 0o600)
		os.Chtimes(p, start.Add(time.Duration(at)*time.Second), start.Add(time.Duration(at)*time.Second))
	}

	if w := re.req("POST", "/api/voice/meeting/notes", local, testKey, `{"id":"2026-12-09 11-05 Teams call"}`); w.Code != 202 {
		t.Fatalf("write %d %s", w.Code, w.Body)
	}
	re.v.meet.notes.Wait()
	c, _ := re.card(notesCardID)
	t.Logf("card: %s / %s", c.Title, c.Text)
	mu.Lock()
	t.Logf("Claude's tools: %q", did[1:])
	mu.Unlock()
	out := filepath.Join(src, "out")
	os.RemoveAll(out)
	os.MkdirAll(out, 0o700)
	mu.Lock()
	os.WriteFile(filepath.Join(out, "claude-did.txt"), []byte(strings.Join(did, "\n")+"\n"), 0o600)
	mu.Unlock()
	list, _ := os.ReadDir(filepath.Join(vt.Root(), recMeetings))
	for _, e := range list {
		p := filepath.Join(vt.Root(), recMeetings, e.Name())
		switch {
		case strings.HasSuffix(e.Name(), ".md"):
			b, _ := os.ReadFile(p)
			os.WriteFile(filepath.Join(out, "real-note.md"), b, 0o600)
			t.Logf("%s:\n%s", e.Name(), b)
		case e.IsDir():
			os.MkdirAll(filepath.Join(out, e.Name(), recShotsDir), 0o700)
			shots, _ := os.ReadDir(filepath.Join(p, recShotsDir))
			for _, s := range shots {
				b, _ := os.ReadFile(filepath.Join(p, recShotsDir, s.Name()))
				os.WriteFile(filepath.Join(out, e.Name(), recShotsDir, s.Name()), b, 0o600)
			}
		}
	}
	if copies, _ := os.ReadDir(filepath.Join(mnt, "Orbit", "claude", notesCopyDir)); len(copies) != 0 {
		t.Errorf("copies left: %d", len(copies))
	}
	if c.Title != "Meeting notes saved" {
		t.Fatalf("no notes: %s", c.Text)
	}
}

// realClaude is the real Claude Code, started as claudecode.Start would (the arguments, the folder, the question on
// stdin), without what's Windows' and macOS' own (the job object, the process group).
type realClaude struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Scanner
	err  strings.Builder
	tool func(claudecode.Line)
}

func startReal(exe, dir string, args []string, tool func(claudecode.Line)) (*realClaude, error) {
	r := &realClaude{cmd: exec.Command(exe, args...), tool: tool}
	r.cmd.Dir = dir
	r.cmd.Stderr = &r.err
	var err error
	if r.in, err = r.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := r.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	r.out = bufio.NewScanner(out)
	r.out.Buffer(make([]byte, 1<<20), 64<<20)
	return r, r.cmd.Start()
}

func (r *realClaude) Ask(ctx context.Context, q string, on func(claudecode.Line)) (claudecode.ResultInfo, error) {
	stop := context.AfterFunc(ctx, func() { r.cmd.Process.Kill() })
	defer stop()
	if _, err := r.in.Write(claudecode.UserLine(q)); err != nil {
		return claudecode.ResultInfo{}, err
	}
	for r.out.Scan() {
		l, err := claudecode.Parse(r.out.Bytes())
		if err != nil {
			continue
		}
		r.tool(l)
		if on != nil {
			on(l)
		}
		if l.Kind == claudecode.Result {
			return l.Result, nil
		}
	}
	return claudecode.ResultInfo{}, errors.New("Claude Code ended: " + r.err.String())
}

func (r *realClaude) Alive() bool       { return true }
func (r *realClaude) SessionID() string { return "" }
func (r *realClaude) Close() {
	r.in.Close()
	done := make(chan struct{})
	go func() { r.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		r.cmd.Process.Kill()
		<-done
	}
}
