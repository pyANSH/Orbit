// SPDX-License-Identifier: GPL-3.0-or-later

package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// UsageWindow is one of the account's limits, as `/usage` tells it.
type UsageWindow struct {
	ID, Label string // "5h", "week", or a word of its own for one model's week
	Used      float64
	Resets    time.Time
}

// UsageProfiles are Claude Code's folders here, one for each account somebody signed in to: those with a name
// (~/.claude-work, with a .claude.json of its own), then CLAUDE_CONFIG_DIR, then the usual one ("").
func UsageProfiles(home string) []string {
	var out []string
	named, _ := filepath.Glob(filepath.Join(home, ".claude-*", ".claude.json"))
	for _, f := range named[:min(len(named), 4)] {
		out = append(out, filepath.Dir(f))
	}
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" && !slices.Contains(out, filepath.Clean(d)) {
		out = append(out, d)
	}
	return append(out, "")
}

// usageEnv is this process's environment for the Claude Code of dir. Nothing of a Claude Code session Orbithread itself was started
// from (CLAUDECODE, CLAUDE_CODE_…) goes along.
func usageEnv(dir string) []string {
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "CLAUDE") })
	if dir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+dir)
	}
	return env
}

// Usage asks Claude Code what is gone of the plan of the account in dir ("" = its usual folder). `/usage` is one of its
// own commands: no model answers it and it costs nothing. None: it isn't signed in with a subscription.
func Usage(ctx context.Context, exe, dir string, now time.Time) ([]UsageWindow, error) {
	cmd := exec.Command(exe, "-p", "/usage", "--output-format", "json", "--safe-mode", "--no-session-persistence")
	cmd.Dir = os.TempDir()
	cmd.Env = usageEnv(dir)
	var out bytes.Buffer
	cmd.Stdout = &out
	g, err := start(cmd)
	if err != nil {
		return nil, err
	}
	defer g.end()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		g.end()
		<-done
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	var v struct {
		Result string `json:"result"`
		Error  bool   `json:"is_error"`
	}
	if json.Unmarshal(out.Bytes(), &v) != nil || v.Error {
		return nil, errors.New("Claude Code didn't tell its usage")
	}
	return parseUsage(v.Result, now), nil
}

// "Current session: 10% used · 4h 33m of 5h · resets Dec 29 at 10:40am (Asia/Calcutta)"
var usageLine = regexp.MustCompile(`(?m)^Current (session|week)(?: \(([^)\n]+)\))?: (\d+(?:\.\d+)?)% used.*? resets (.+?)(?: \(([^)\n]+)\))?\r?$`)

var notWord = regexp.MustCompile(`[^a-z0-9]+`)

func parseUsage(s string, now time.Time) (out []UsageWindow) {
	for _, m := range usageLine.FindAllStringSubmatch(s, -1) {
		used, err := strconv.ParseFloat(m[3], 64)
		at, ok := usageReset(m[4], m[5], now)
		if err != nil || !ok {
			continue
		}
		w := UsageWindow{ID: "5h", Label: "5 hours", Used: used, Resets: at}
		if m[1] == "week" {
			w.ID, w.Label = "week", "Week"
			if m[2] != "" && m[2] != "all models" { // one model's own limit: news only once it is used
				if used == 0 {
					continue
				}
				w.ID, w.Label = strings.Trim(notWord.ReplaceAllString(strings.ToLower(m[2]), "-"), "-"), m[2]+" week"
			}
		}
		if !slices.ContainsFunc(out, func(o UsageWindow) bool { return o.ID == w.ID }) {
			out = append(out, w)
		}
	}
	return out
}

// usageReset reads "Dec 29 at 10:40am", "Jan 1, 2027 at 6pm" or "6pm": the year or the day only when it isn't this one.
func usageReset(s, zone string, now time.Time) (time.Time, bool) {
	loc, err := time.LoadLocation(zone)
	if zone == "" || err != nil {
		loc = time.Local
	}
	now = now.In(loc)
	for _, clock := range []string{"3:04pm", "3pm"} {
		if t, err := time.ParseInLocation("Jan 2, 2006 at "+clock, s, loc); err == nil {
			return t, true
		}
		if t, err := time.ParseInLocation("2006 Jan 2 at "+clock, strconv.Itoa(now.Year())+" "+s, loc); err == nil {
			if t.Before(now.AddDate(0, -6, 0)) { // January, told in December
				t = t.AddDate(1, 0, 0)
			}
			return t, true
		}
		if t, err := time.ParseInLocation("2006-01-02 "+clock, now.Format("2006-01-02 ")+s, loc); err == nil {
			if t.Before(now) {
				t = t.AddDate(0, 0, 1)
			}
			return t, true
		}
	}
	return time.Time{}, false
}
