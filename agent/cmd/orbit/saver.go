// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"orbit/internal/platform"
)

// Orbit power saver from a terminal (PROTOCOL 18): `Orbit.exe saver on | off | toggle | status` asks the running Orbit
// over the per-user named pipe ("saver <verb>"); it answers "ok <state, lines joined by " · ">" or "err <message>".

const saverUsage = `usage: Orbit.exe saver on | off | toggle | status
  on        turn Orbithread power saver on (Orbithread itself uses as little as it can)
  off       turn it off: voice and meeting reading come back
  toggle    on when off, off when on
  status    say whether it is on`

// saverVerb checks the command line (after "saver").
func saverVerb(args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New("one verb")
	}
	switch args[0] {
	case "on", "off", "toggle", "status":
		return args[0], nil
	}
	return "", fmt.Errorf("unknown verb %q", args[0])
}

// runSaver is `Orbit.exe saver …`: 0 done, 1 Orbit didn't do it, 2 a bad command line.
func runSaver(args []string) int {
	platform.AttachConsole()
	verb, err := saverVerb(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "saver:", err)
		fmt.Fprintln(os.Stderr, saverUsage)
		return 2
	}
	resp, err := platform.PipeCall("saver "+verb, 10*time.Second)
	switch {
	case errors.Is(err, platform.ErrNotRunning), errors.Is(err, platform.ErrUnsupported):
		fmt.Fprintln(os.Stderr, "saver: Orbithread isn't running. Start it, then try again.")
		return 1
	case err != nil:
		fmt.Fprintln(os.Stderr, "saver:", err)
		return 1
	}
	if msg, isErr := strings.CutPrefix(resp, "err "); isErr {
		fmt.Fprintln(os.Stderr, "saver:", msg)
		return 1
	}
	text, ok := strings.CutPrefix(resp, "ok ")
	if !ok {
		fmt.Fprintln(os.Stderr, "saver: Orbithread is too old for this (update it)")
		return 1
	}
	fmt.Println(strings.ReplaceAll(text, " · ", "\n"))
	return 0
}

// saverPipe answers "saver …" in the running Orbit; handled is false for other lines.
func saverPipe(cmd string) (resp string, handled bool) {
	verb, ok := strings.CutPrefix(cmd, "saver ")
	if !ok {
		return "", false
	}
	srv := jobSrv.Load()
	if srv == nil {
		return "err Orbithread is still starting", true
	}
	if _, err := saverVerb([]string{verb}); err != nil {
		return "err bad command", true
	}
	text, err := srv.SaverCommand(verb)
	if err != nil {
		return "err " + jobCut(err.Error(), 200), true
	}
	return "ok " + jobCut(strings.Join(strings.Fields(strings.ReplaceAll(strings.TrimSpace(text), "\n", " · ")), " "), 400), true
}
