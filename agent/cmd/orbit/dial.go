// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"orbit/internal/platform"
)

// tel: links (docs/V3-API.md 4, docs/REDESIGN.md 6.5). Windows runs `Orbit.exe dial "<tel-uri>"` when the user
// picked Orbit for tel: links (platform.RegisterTelHandler offers it in Default apps; it never takes the default).
// runDial hands the number to the running instance over the per-user named pipe ("dial <number>", the way
// --task reaches it), starting Orbit in the tray first when it isn't running. The running instance opens the
// call island with the number and a Call button: a link never places a call without that click.
//
// Wiring (main.go): `case "dial": return runDial(rest[1:])` in run's command switch, and at the top of the
// servePipe handler: `if resp, ok := dialPipe(cmd); ok { return resp }`.

const (
	maxDialNumber = 64
	dialStartWait = 20 * time.Second // a cold start until the pipe answers
)

// runDial: Orbit.exe dial <tel-uri>. 0 = handed over, 1 = Orbit didn't answer, 2 = not a phone link.
func runDial(args []string) int {
	if len(args) != 1 {
		platform.AttachConsole()
		fmt.Fprintln(os.Stderr, "usage: Orbit.exe dial <tel:number>")
		return 2
	}
	number, err := parseTel(args[0])
	if err != nil {
		platform.AttachConsole()
		fmt.Fprintln(os.Stderr, "dial:", err)
		return 2
	}
	cmd := "dial " + number
	resp, err := platform.PipeCall(cmd, 2*time.Second)
	if err == nil {
		return dialResp(resp)
	}
	if runtime.GOOS != "windows" || errors.Is(err, platform.ErrUnsupported) {
		platform.AttachConsole()
		fmt.Fprintln(os.Stderr, "dial: Orbithread isn't running")
		return 1
	}
	// Not running (or still starting): start it in the tray, then hand the number over once it listens.
	exe, err := os.Executable()
	if err == nil {
		err = exec.Command(exe, "--background").Start()
	}
	if err != nil {
		platform.Alert("Orbithread", "Couldn't start Orbithread to place the call: "+err.Error())
		return 1
	}
	for deadline := time.Now().Add(dialStartWait); time.Now().Before(deadline); {
		time.Sleep(500 * time.Millisecond)
		if resp, err := platform.PipeCall(cmd, 2*time.Second); err == nil {
			return dialResp(resp)
		}
	}
	platform.Alert("Orbithread", "Orbithread didn't start in time to place the call. Try the link again.")
	return 1
}

func dialResp(resp string) int {
	if resp == "ok" {
		return 0
	}
	log.Printf("dial: %s", resp)
	return 1
}

// dialPipe handles "dial <number>" on the named pipe in the running instance: it opens the call island with the
// number (asynchronously: the window may take a moment). handled is false for every other command.
func dialPipe(cmd string) (resp string, handled bool) {
	number, ok := strings.CutPrefix(cmd, "dial ")
	if !ok {
		return "", false
	}
	if !validDialNumber(number) {
		return "bad number", true
	}
	go func() {
		if err := platform.ShowDial(number); err != nil { // never the number in the log (PROTOCOL 19.6)
			log.Printf("dial: %v", err)
			if !errors.Is(err, platform.ErrUnsupported) {
				platform.Notify(platform.Note{Title: "Couldn't call " + number, Text: err.Error()})
			}
		}
	}()
	return "ok", true
}

// parseTel extracts the number from a tel: (RFC 3966) or callto: link: percent-decoded, parameters dropped
// except an extension (dialled after a pause), visual separators kept.
func parseTel(uri string) (string, error) {
	scheme, rest, ok := strings.Cut(strings.TrimSpace(uri), ":")
	if !ok || !strings.EqualFold(scheme, "tel") && !strings.EqualFold(scheme, "callto") {
		return "", errors.New("not a tel: link")
	}
	rest = strings.TrimPrefix(rest, "//")
	rest, _, _ = strings.Cut(rest, "?")
	num, params, _ := strings.Cut(rest, ";")
	num, err := url.PathUnescape(num)
	if err != nil {
		return "", errors.New("not a phone number")
	}
	num = strings.TrimSpace(num)
	for _, p := range strings.Split(params, ";") {
		if ext, isExt := strings.CutPrefix(strings.ToLower(p), "ext="); isExt && ext != "" {
			if e, err := url.PathUnescape(ext); err == nil {
				num += "," + strings.TrimSpace(e)
			}
		}
	}
	if !validDialNumber(num) {
		return "", errors.New("not a phone number")
	}
	return num, nil
}

// validDialNumber: digits and dialling characters only (the agent checks the same before it dials).
func validDialNumber(n string) bool {
	if n == "" || len(n) > maxDialNumber {
		return false
	}
	digits := 0
	for _, r := range n {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case strings.ContainsRune("+*#,; -().", r):
		default:
			return false
		}
	}
	return digits > 0 || strings.ContainsAny(n, "*#")
}
