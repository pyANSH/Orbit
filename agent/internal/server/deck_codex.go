// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Codex writes the limits it was told into its own session files, <CODEX_HOME>/sessions/YYYY/MM/DD/*.jsonl, and moves
// them to <CODEX_HOME>/archived_sessions when a session is archived (some apps do that with each one that ends): the
// last "token_count" event's rate_limits. Only those numbers are taken; the rest of a line is never kept.

const (
	codexTail  = 1 << 20 // read from the end of a session file at most
	codexDays  = 14      // day folders looked at, newest first (a session is written in the folder of its first day)
	codexFiles = 6       // files tried, the last written first (a new session has no numbers yet)
)

// codexSessionsDir is where Codex keeps its sessions ("" unknown).
func codexSessionsDir() string {
	base := os.Getenv("CODEX_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".codex")
	}
	return filepath.Join(base, "sessions")
}

var codexDateDir = regexp.MustCompile(`^\d{2,4}$`)

// codexDayDirs are the newest day folders under dir.
func codexDayDirs(dir string) []string {
	level := []string{dir}
	for range 3 { // year, month, day
		var next []string
		for _, d := range level {
			es, _ := os.ReadDir(d) // sorted by name
			slices.Reverse(es)
			for _, e := range es {
				if e.IsDir() && codexDateDir.MatchString(e.Name()) {
					next = append(next, filepath.Join(d, e.Name()))
				}
			}
			if len(next) >= codexDays {
				break
			}
		}
		level = next[:min(len(next), codexDays)]
	}
	return level
}

// readCodexLimits is the newest rate_limits in the newest session files, nil for none.
func readCodexLimits(dir string) *deckLimits {
	if dir == "" {
		return nil
	}
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, d := range append(codexDayDirs(dir), filepath.Join(filepath.Dir(dir), "archived_sessions")) {
		es, _ := os.ReadDir(d)
		for _, e := range es {
			if filepath.Ext(e.Name()) != ".jsonl" || !e.Type().IsRegular() {
				continue
			}
			if st, err := e.Info(); err == nil {
				files = append(files, file{filepath.Join(d, e.Name()), st.ModTime()})
			}
		}
	}
	slices.SortFunc(files, func(a, b file) int { return b.mod.Compare(a.mod) })
	var newest *deckLimits // the last file written needn't have the newest numbers
	for _, f := range files[:min(len(files), codexFiles)] {
		if l := parseCodexLimits(readTail(f.path, codexTail)); l != nil && (newest == nil || l.At > newest.At) {
			newest = l
		}
	}
	return newest
}

// readTail is the last n bytes of a file (its first line is cut then).
func readTail(path string, n int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil
	} else if st.Size() > n {
		if _, err := f.Seek(-n, io.SeekEnd); err != nil {
			return nil
		}
	}
	b, _ := io.ReadAll(io.LimitReader(f, n))
	return b
}

type codexWindow struct {
	Used    *float64 `json:"used_percent"`
	Minutes int64    `json:"window_minutes"`
	Resets  int64    `json:"resets_at"`
}

// parseCodexLimits is the last line of b that tells the account's limits. Limits of one model alone (another limit_id)
// aren't it.
func parseCodexLimits(b []byte) *deckLimits {
	for len(b) > 0 {
		i := bytes.LastIndexByte(b, '\n')
		line := b[i+1:]
		b = b[:max(i, 0)]
		if !bytes.Contains(line, []byte(`"rate_limits"`)) {
			continue
		}
		var v struct {
			At      time.Time `json:"timestamp"`
			Payload struct {
				Type  string `json:"type"`
				Rates *struct {
					ID        string       `json:"limit_id"`
					Primary   *codexWindow `json:"primary"`
					Secondary *codexWindow `json:"secondary"`
				} `json:"rate_limits"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &v) != nil || v.Payload.Type != "token_count" || v.Payload.Rates == nil || v.At.IsZero() {
			continue
		}
		rl := v.Payload.Rates
		if rl.ID != "" && rl.ID != "codex" {
			continue
		}
		l := &deckLimits{Agent: "codex", Name: "Codex", At: v.At.Unix()}
		for _, x := range []struct {
			id string
			w  *codexWindow
		}{{"primary", rl.Primary}, {"secondary", rl.Secondary}} {
			if x.w == nil || x.w.Used == nil || x.w.Resets <= 0 {
				continue
			}
			if used, ok := percent(*x.w.Used); ok {
				l.Windows = append(l.Windows, deckWindow{ID: x.id, Label: windowLabel(x.w.Minutes), Used: used, ResetsAt: x.w.Resets})
			}
		}
		if len(l.Windows) > 0 {
			return l
		}
	}
	return nil
}

// windowLabel names a window by its length.
func windowLabel(minutes int64) string {
	const hour, day = 60, 24 * 60
	n := func(v int64, unit string) string {
		if v == 1 {
			return "1 " + unit
		}
		return strconv.FormatInt(v, 10) + " " + unit + "s"
	}
	switch {
	case minutes <= 0:
		return "Limit"
	case minutes == day:
		return "Day"
	case minutes == 7*day:
		return "Week"
	case minutes >= 28*day && minutes <= 31*day:
		return "Month"
	case minutes%day == 0:
		return n(minutes/day, "day")
	case minutes%hour == 0:
		return n(minutes/hour, "hour")
	}
	return n(minutes, "minute")
}
