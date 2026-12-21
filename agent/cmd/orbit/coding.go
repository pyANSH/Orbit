// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"orbit/internal/codingmode"
	"orbit/internal/config"
	"orbit/internal/platform"
)

// Coding mode from a terminal (PROTOCOL 53): `Orbit.exe coding on [--for 2h|--until 09:00] | off | status | dry-run`
// asks the running Orbit over the per-user named pipe ("coding <verb> [minutes|until]"). The pipe answers one short
// line, so the text to print goes through a file in the data folder: "ok <name>" (read, printed, deleted) or
// "err <message>". And `Orbit.exe coding-admin …`, the elevated helper for the CPU settings (codingmode.RunAdmin).
//
// Wiring (main.go): "coding" and "coding-admin" in run, `if resp, ok := codingPipe(cmd); ok { return resp }` in
// servePipe's handler.

const codingUsage = `usage: Orbit.exe coding on [--for 2h|--until 09:00] | off | status | dry-run
  on        turn Coding mode on (no end, for a time, or until a time of day)
  off       turn it off (in the auto schedule: until the schedule's next turn)
  status    on or off, why, until when, and the last changes
  dry-run   every change turning it on would make; changes nothing`

const codingOutDir = "coding-cli" // in the data folder: the answers' text

var reHHMM = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// codingLine is the pipe line for the command line args (after "coding").
func codingLine(args []string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("say on, off, status or dry-run")
	}
	verb := args[0]
	fs := flag.NewFlagSet("coding "+verb, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	forDur := fs.String("for", "", "how long: 30m, 2h, 1h30m or minutes")
	until := fs.String("until", "", "until this time of day, HH:MM")
	if err := fs.Parse(args[1:]); err != nil {
		return "", err
	}
	if fs.NArg() > 0 {
		return "", fmt.Errorf("unexpected %q", fs.Arg(0))
	}
	switch verb {
	case "off", "status", "dry-run":
		if *forDur != "" || *until != "" {
			return "", errors.New("--for and --until go with on")
		}
		return "coding " + verb, nil
	case "on":
	default:
		return "", fmt.Errorf("unknown %q", verb)
	}
	switch {
	case *forDur != "" && *until != "":
		return "", errors.New("give --for or --until, not both")
	case *forDur != "":
		min, err := codingMinutes(*forDur)
		if err != nil {
			return "", err
		}
		return "coding on " + strconv.Itoa(min), nil
	case *until != "":
		if !reHHMM.MatchString(*until) {
			return "", errors.New("--until is a time like 09:00")
		}
		return "coding on until " + *until, nil
	}
	return "coding on", nil
}

// codingMinutes reads --for: a Go duration (2h, 90m, 1h30m) or plain minutes; 1 min to 24 h.
func codingMinutes(s string) (int, error) {
	d, err := time.ParseDuration(s)
	if err != nil {
		n, nerr := strconv.Atoi(s)
		if nerr != nil {
			return 0, errors.New("--for is a length like 30m, 2h or 1h30m")
		}
		d = time.Duration(n) * time.Minute
	}
	m := int(d / time.Minute)
	if d%time.Minute != 0 || m < 1 || m > 24*60 {
		return 0, errors.New("--for is whole minutes, 1m to 24h")
	}
	return m, nil
}

// runCoding is `Orbit.exe coding …`: 0 done, 1 Orbit didn't do it, 2 a bad command line.
func runCoding(args []string) int {
	platform.AttachConsole()
	line, err := codingLine(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "coding:", err)
		fmt.Fprintln(os.Stderr, codingUsage)
		return 2
	}
	resp, err := platform.PipeCall(line, 20*time.Second) // turning it on runs every step first
	switch {
	case errors.Is(err, platform.ErrNotRunning), errors.Is(err, platform.ErrUnsupported):
		fmt.Fprintln(os.Stderr, "coding: Orbithread isn't running. Start it, then try again.")
		return 1
	case err != nil:
		fmt.Fprintln(os.Stderr, "coding:", err)
		return 1
	}
	if msg, isErr := strings.CutPrefix(resp, "err "); isErr {
		fmt.Fprintln(os.Stderr, "coding:", msg)
		return 1
	}
	name, ok := strings.CutPrefix(resp, "ok ")
	if !ok || !codingOutName(name) {
		fmt.Fprintln(os.Stderr, "coding: Orbithread is too old for this (update it)")
		return 1
	}
	path := filepath.Join(platform.DataDir(), codingOutDir, name+".txt")
	b, err := os.ReadFile(path)
	os.Remove(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "coding:", err)
		return 1
	}
	os.Stdout.Write(b)
	return 0
}

// codingPipe answers "coding …" in the running Orbit; handled is false for other lines.
func codingPipe(cmd string) (resp string, handled bool) {
	rest, ok := strings.CutPrefix(cmd, "coding ")
	if !ok {
		return "", false
	}
	srv := jobSrv.Load()
	if srv == nil {
		return "err Orbithread is still starting", true
	}
	f := strings.Fields(rest)
	if len(f) == 0 {
		return "err bad command", true
	}
	minutes, until := 0, ""
	switch {
	case f[0] != "on" && len(f) == 1:
	case f[0] == "on" && len(f) == 1:
	case f[0] == "on" && len(f) == 2:
		n, err := strconv.Atoi(f[1])
		if err != nil || n < 1 || n > 24*60 {
			return "err bad minutes", true
		}
		minutes = n
	case f[0] == "on" && len(f) == 3 && f[1] == "until" && reHHMM.MatchString(f[2]):
		until = f[2]
	default:
		return "err bad command", true
	}
	text, err := srv.CodingCommand(f[0], minutes, until)
	if err != nil {
		return "err " + jobCut(err.Error(), 200), true
	}
	dir := filepath.Join(platform.DataDir(), codingOutDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "err " + jobCut(err.Error(), 200), true
	}
	name := config.RandomHex(8)
	if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(text), 0o600); err != nil {
		return "err " + jobCut(err.Error(), 200), true
	}
	return "ok " + name, true
}

// runCodingAdmin is `Orbit.exe coding-admin <scheme> <setting> <ac> <dc> […]`, started elevated by Orbit itself
// (platform.RunCodingAdmin) after the user allowed it: the CPU boost and maximum on a plan that refuses them
// without admin rights. Fixed arguments only (codingmode.ParseAdminArgs).
func runCodingAdmin(args []string) int {
	if runtime.GOOS != "windows" {
		fmt.Fprintln(os.Stderr, "coding-admin: Windows only")
		return 2
	}
	if err := codingmode.RunAdmin(args); err != nil {
		log.Printf("coding-admin: %v", err)
		return 1
	}
	return 0
}

// setCodingAdmin lets Coding mode use the helper (Windows).
func setCodingAdmin() {
	if runtime.GOOS != "windows" {
		return
	}
	codingmode.ElevateProcessorSettings = func(scheme string, values []codingmode.Saved) error {
		return platform.RunCodingAdmin(codingmode.AdminArgs(scheme, values))
	}
}

// codingOutName: an answer file's name as codingPipe makes them (16 hex digits), nothing that walks elsewhere.
func codingOutName(s string) bool {
	return len(s) == 16 && !strings.ContainsFunc(s, func(r rune) bool { return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') })
}
