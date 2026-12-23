// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"orbit/internal/platform"
	"orbit/internal/server"
)

// Watch a long job (docs/PROTOCOL.md 28.3): `Orbit.exe notify [--title T] <text>` and `Orbit.exe done -- <command…>`
// hand a short line to the running Orbit over the per-user named pipe, which tells your phones (and, for done,
// shows a job card on this PC's island). The pipe reads one line of at most 128 bytes, so the text is cut to fit.
//
// Wiring (main.go): `case "notify", "done":` in run's command switch before flags are parsed, `jobSrv.Store(srv)`
// in newServer, and `if resp, ok := jobPipe(cmd); ok { return resp }` at the top of servePipe's handler.

const maxPipeLine = 120 // the pipe server reads 128 bytes

const fieldSep = "\x1f" // between title and text: never typed, kept by TrimSpace

var jobSrv atomic.Pointer[server.Server]

// runJobCommand runs `notify` or `done` (args after the command name). 0 = done; done passes the command's exit code on.
func runJobCommand(cmd string, args []string) int {
	platform.AttachConsole()
	if cmd == "notify" {
		return runNotify(args)
	}
	return runDone(args)
}

func runNotify(args []string) int {
	fs := flag.NewFlagSet("notify", flag.ContinueOnError)
	title := fs.String("title", "", "notification title (default: this PC's name)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if text == "" {
		fmt.Fprintln(os.Stderr, "usage: Orbit.exe notify [--title T] <text>")
		return 2
	}
	return pipeJob(notifyLine(*title, text))
}

func runDone(args []string) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: Orbit.exe done -- <command> [args…]")
		return 2
	}
	c := exec.Command(args[0], args[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	start := time.Now()
	err := c.Run()
	took := time.Since(start)
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		fmt.Fprintln(os.Stderr, "done:", err)
		code = 127
	}
	if pipeJob(doneLine(jobName(args), code, took)) != 0 {
		fmt.Fprintln(os.Stderr, "done: Orbithread isn't running, so nobody was told")
	}
	return code
}

func pipeJob(line string) int {
	resp, err := platform.PipeCall(line, 3*time.Second)
	if err != nil || resp != "ok" {
		fmt.Fprintln(os.Stderr, "Orbithread isn't running (or is too old for this)")
		return 1
	}
	return 0
}

// jobName: the program's base name and its first arguments, e.g. "npm run build".
func jobName(args []string) string {
	name := args[0]
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".exe"), ".EXE")
	return strings.Join(append([]string{name}, args[1:]...), " ")
}

// jobCut returns s cut to at most n bytes on a rune boundary, without control characters.
func jobCut(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func notifyLine(title, text string) string {
	head := "notify " + jobCut(strings.TrimSpace(title), 40) + fieldSep
	return head + jobCut(text, maxPipeLine-len(head))
}

func doneLine(name string, code int, took time.Duration) string {
	head := fmt.Sprintf("jobdone %d %d ", code, int64(took/time.Millisecond))
	return head + jobCut(name, maxPipeLine-len(head))
}

// jobPipe handles "notify …" and "jobdone …" on the pipe in the running instance; handled is false otherwise.
func jobPipe(cmd string) (resp string, handled bool) {
	verb, rest, _ := strings.Cut(cmd, " ")
	if verb != "notify" && verb != "jobdone" {
		return "", false
	}
	srv := jobSrv.Load()
	if srv == nil {
		return "not ready", true
	}
	if verb == "notify" {
		title, text, _ := strings.Cut(rest, fieldSep)
		if strings.TrimSpace(text) == "" {
			return "empty", true
		}
		go srv.NotifyPhones(strings.TrimSpace(title), strings.TrimSpace(text))
		return "ok", true
	}
	f := strings.SplitN(rest, " ", 3)
	if len(f) < 2 {
		return "bad", true
	}
	code, err1 := strconv.Atoi(f[0])
	ms, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil || ms < 0 {
		return "bad", true
	}
	name := ""
	if len(f) == 3 {
		name = f[2]
	}
	go srv.JobDone(name, code, time.Duration(ms)*time.Millisecond)
	return "ok", true
}
