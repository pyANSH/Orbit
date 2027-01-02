// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"orbit/internal/claudecode"
)

// Claude Code's limits, asked of Claude Code itself (claudecode.Usage), for each account signed in here. Its status line
// (linkAgentLimits) only runs in a terminal and doesn't say whose numbers it has, so it counts only without these.

const (
	deckClaudeEvery = 5 * time.Minute // while somebody looks: a run takes Claude Code a few seconds
	deckClaudeWait  = 8 * time.Second // how long the dashboard's first look waits for it
	deckClaudeMax   = 30 * time.Second
)

// deckClaudeUsage is every account's limits (tests replace it).
var deckClaudeUsage = func(now time.Time) []deckLimits {
	exe, err := claudecode.Find()
	home, herr := os.UserHomeDir()
	if err != nil || herr != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), deckClaudeMax)
	defer cancel()
	var out []deckLimits
	for _, dir := range claudecode.UsageProfiles(home) {
		ws, err := claudecode.Usage(ctx, exe, dir, now)
		if err != nil {
			logf("agents: Claude Code's limits: %v", withoutPath(err))
		}
		if l := claudeLimits(dir, ws, now); len(l.Windows) > 0 && !slices.ContainsFunc(out, func(o deckLimits) bool { return sameWindows(o.Windows, l.Windows) }) {
			out = append(out, l) // windows that end together: the same account in two folders
		}
	}
	if len(out) == 1 {
		out[0].Agent, out[0].Name = "claude", "Claude Code"
	}
	return out
}

func sameWindows(a, b []deckWindow) bool {
	return slices.EqualFunc(a, b, func(x, y deckWindow) bool { return x.ID == y.ID && x.ResetsAt == y.ResetsAt })
}

var deckNotWord = regexp.MustCompile(`[^a-z0-9]+`)

func claudeLimits(dir string, ws []claudecode.UsageWindow, now time.Time) deckLimits {
	l := deckLimits{Agent: "claude", Name: "Claude Code", At: now.Unix()}
	if p, ok := strings.CutPrefix(filepath.Base(dir), ".claude-"); ok {
		word := strings.Trim(deckNotWord.ReplaceAllString(strings.ToLower(p), "-"), "-")
		l.Agent, l.Name = "claude-"+word[:min(len(word), 9)], "Claude "+cleanLabel(p, 16)
	}
	for _, w := range ws {
		if used, ok := percent(w.Used); ok {
			l.Windows = append(l.Windows, deckWindow{ID: w.ID, Label: w.Label, Used: used, ResetsAt: w.Resets.Unix()})
		}
	}
	return l
}

// askClaude reads the limits in the background when they are old. The channel closes when a run ends; nil: none runs.
func (s *Server) askClaude() <-chan struct{} {
	d, now := s.deck(), s.opt.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.asking != nil {
		return d.asking
	}
	if !d.askedAt.IsZero() && now.Sub(d.askedAt) < deckClaudeEvery && !now.Before(d.askedAt) || s.opt.Demo {
		return nil
	}
	done := make(chan struct{})
	d.asking = done
	usage := deckClaudeUsage
	go func() {
		got := usage(now)
		d.mu.Lock()
		if len(got) > 0 { // else keep what is known until its windows are over
			d.accounts = got
		}
		d.asking, d.askedAt = nil, now
		d.mu.Unlock()
		close(done)
	}()
	return done
}
