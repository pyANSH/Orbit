// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"orbit/internal/platform"
)

// `Orbit statusline` is Claude Code's statusLine command (docs/PROTOCOL.md 60.2): Claude Code hands it a JSON object
// on stdin after each answer, with rate_limits for subscribers. It prints "5h 62% · week 81%" for Claude Code to show
// and sends those numbers, and nothing else of the object, to the Orbit running here. Without Orbit it only prints.
// Nothing to show, broken input, no Orbit: always exit 0, and soon, for Claude Code waits for it.
//
// `Orbit statusline install [--write]` sets it in ~/.claude/settings.json; uninstall takes it out. A status line the
// user already has is never replaced.

const (
	statusReadWait = 2 * time.Second        // for Claude Code's JSON
	statusSendWait = 700 * time.Millisecond // for Orbit
)

// statusWindow is one window as Claude Code tells it; either may be absent.
type statusWindow struct {
	Used   *float64 `json:"used_percentage"`
	Resets float64  `json:"resets_at"` // epoch seconds
}

// statusPost is what Orbit gets.
type statusPost struct {
	Windows map[string]statusSent `json:"windows"`
}

type statusSent struct {
	Used     float64 `json:"used"`
	ResetsAt int64   `json:"resetsAt"`
}

func runStatusline(args []string) (code int) {
	defer func() { // never in Claude Code's way
		if r := recover(); r != nil {
			code = 0
		}
	}()
	platform.AttachConsole()
	log.SetOutput(os.Stderr)
	log.SetFlags(0)
	log.SetPrefix("orbit statusline: ")
	if len(args) > 0 && (args[0] == "install" || args[0] == "uninstall") {
		return runStatuslineInstall(args[0], args[1:], os.Stdout)
	}
	in := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(os.Stdin, hookMaxInput))
		in <- b
	}()
	var b []byte
	select {
	case b = <-in:
	case <-time.After(statusReadWait): // started by hand, or something else is wrong
		return 0
	}
	line, post := statusline(b, time.Now())
	if line != "" {
		fmt.Println(line)
	}
	if len(post.Windows) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), statusSendWait)
		defer cancel()
		sendStatus(ctx, newMCPOrbit(platform.ConfigDir()), post)
	}
	return 0
}

// sendStatus tells Orbit, when this machine's agents are already connected to it: a status line never asks for that.
func sendStatus(ctx context.Context, o *mcpOrbit, post statusPost) {
	if tok := o.loadToken(); tok != "" {
		_, _, _ = o.do(ctx, http.MethodPost, "/api/x/v1/agent/limits", tok, post)
	}
}

// statusline reads Claude Code's JSON: the line to show ("" without limits) and what Orbit gets.
func statusline(b []byte, now time.Time) (string, statusPost) {
	var in struct {
		Limits map[string]json.RawMessage `json:"rate_limits"`
	}
	out := statusPost{Windows: map[string]statusSent{}}
	if json.Unmarshal(b, &in) != nil {
		return "", out
	}
	var parts []string
	for _, x := range [][2]string{{"five_hour", "5h"}, {"seven_day", "week"}} {
		var w statusWindow
		if raw, ok := in.Limits[x[0]]; !ok || json.Unmarshal(raw, &w) != nil || w.Used == nil {
			continue
		}
		used := min(max(*w.Used, 0), 100)
		if w.Resets > 0 && w.Resets < 1e11 {
			if int64(w.Resets) <= now.Unix() { // that window is over
				continue
			}
			out.Windows[x[0]] = statusSent{Used: used, ResetsAt: int64(w.Resets)}
		}
		parts = append(parts, fmt.Sprintf("%s %d%%", x[1], int(math.Round(used))))
	}
	return strings.Join(parts, " · "), out
}

// ---- install ----------------------------------------------------------------------------------------------------

// orbitStatusRe recognises Orbit's own status line command, like orbitHookRe.
var orbitStatusRe = regexp.MustCompile(`(?i)^\s*(?:"(?:[^"]*[\\/])?orbit(?:\.exe)?"|'(?:[^']*[\\/])?orbit(?:\.exe)?'|(?:[^\s"']*[\\/])?orbit(?:\.exe)?)\s+statusline\s*$`)

var errForeignStatus = errors.New("there is another status line already, and Orbithread doesn't replace it: take it out yourself first if you want Orbithread's")

func runStatuslineInstall(verb string, args []string, out io.Writer) int {
	fs := flag.NewFlagSet("statusline "+verb, flag.ContinueOnError)
	write := fs.Bool("write", false, "change Claude Code's settings file (default: only print)")
	exe := fs.String("exe", "", "the Orbithread program as Claude Code runs it (default: this one; from WSL: /mnt/c/…/Orbit.exe)")
	settings := fs.String("settings", "", "the settings file (default: ~/.claude/settings.json)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if w := underWSL(); w != "" && *settings == "" {
		fmt.Fprintln(os.Stderr, statusWSLMessage(verb))
		if *write {
			return 2
		}
	}
	path := settingsPath(*settings)
	command := shellProg(cmpOr(strings.TrimSpace(*exe), hookExe())) + " statusline"
	if !*write {
		if verb == "uninstall" {
			fmt.Fprintln(out, "Run again with --write to take Orbithread's status line out of", path)
			return 0
		}
		b, _, _ := mergeStatusline(nil, command, false)
		fmt.Fprintf(out, "// Merge into %s (or run this again with --write to do it for you):\n%s", path, b)
		return 0
	}
	msg, err := writeStatusline(path, command, verb == "uninstall", time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "Orbithread statusline:", err)
		return 1
	}
	fmt.Fprintln(out, msg)
	return 0
}

// statusWSLMessage: under WSL there are two Claude Codes, so the file has to be named (wslMessage).
func statusWSLMessage(verb string) string {
	exe := "/mnt/c/Users/<you>/AppData/Local/Programs/Orbit/Orbit.exe"
	return "This runs under WSL, where Claude Code inside WSL and Claude Code on Windows each have a settings file. Say which with " +
		"--settings, nothing is written without it. For Claude Code in WSL:\n  " + exe + " statusline " + verb + " --write --exe " + exe +
		" --settings \"$(wslpath -w ~/.claude/settings.json)\"\n" +
		"For Claude Code on Windows (in PowerShell): Orbit.exe statusline " + verb + " --write --settings \"$env:USERPROFILE\\.claude\\settings.json\""
}

// writeStatusline sets Orbit's status line in a Claude Code settings file (or takes it out), a copy kept first.
func writeStatusline(path, command string, remove bool, now time.Time) (string, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil { // a file linked from a dotfiles repo stays a link
		path = real
	}
	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if !exists && remove {
		return "Nothing to take out: " + path + " doesn't exist.", nil
	}
	next, changed, err := mergeStatusline(old, command, remove)
	if err != nil {
		return "", fmt.Errorf("%s: %w (nothing was changed)", path, err)
	}
	if !changed {
		if remove {
			return "Orbithread's status line isn't in " + path + "; nothing changed.", nil
		}
		return "Orbithread's status line is already in " + path + "; nothing changed.", nil
	}
	backup, err := replaceFile(path, old, exists, next, now)
	if err != nil {
		return "", err
	}
	msg := "Set Orbithread's status line in " + path + "."
	if remove {
		msg = "Took Orbithread's status line out of " + path + "."
	}
	if backup != "" {
		msg += " The previous file is kept as " + backup + "."
	}
	if !remove {
		msg += " Claude Code shows it after its next answer; Orbithread gets the numbers once Claude Code is connected to it (its hooks or MCP server)."
	}
	return msg, nil
}

// mergeStatusline is src with Orbit's status line set or taken out; everything else stays as it is, in its order.
func mergeStatusline(src []byte, command string, remove bool) ([]byte, bool, error) {
	root := &jsonObj{}
	if len(bytes.TrimSpace(src)) > 0 {
		v, err := parseOrdered(src)
		if err != nil {
			return nil, false, fmt.Errorf("not valid JSON: %v", err)
		}
		var ok bool
		if root, ok = v.(*jsonObj); !ok {
			return nil, false, errors.New("not a JSON object")
		}
	}
	cur, has := root.vals["statusLine"]
	line, _ := cur.(*jsonObj)
	own := false
	if line != nil {
		s, _ := line.vals["command"].(string)
		own = orbitStatusRe.MatchString(s)
	}
	switch {
	case remove && !own:
		return src, false, nil
	case remove:
		root.del("statusLine")
	case has && cur != nil && !own:
		return nil, false, errForeignStatus
	case own && line.vals["command"] == command && line.vals["type"] == "command":
		return src, false, nil
	default:
		if !own {
			line = &jsonObj{}
		}
		line.set("type", "command")
		line.set("command", command)
		root.set("statusLine", line)
	}
	var b bytes.Buffer
	writeJSONValue(&b, root, "")
	b.WriteByte('\n')
	return b.Bytes(), true, nil
}
