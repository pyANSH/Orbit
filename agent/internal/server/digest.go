// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"orbit/internal/config"
	"orbit/internal/vault"
)

// Daily digest (docs/NOTES.md 6.1). Once a day, at Vault.DigestAt (default 08:00, local time), Orbit reads the
// reports that reached Agents/Reports/ in the last 24 hours and sends one summary: "4 reports, 2 need you".
//
// Reports come from two places, and the digest treats them the same:
//   - Orbit's own `report` tool (agentSaveReport), from agents running on the user's PCs;
//   - routines that run in the cloud (Claude, ChatGPT and the like) and write a Markdown file into the same folder
//     through a synced folder, such as Google Drive mirrored into the vault. They can't reach Orbit directly, and
//     don't need to: a file in Agents/Reports/ is enough (docs/ROUTINES.md has the format and a prompt).
//
// The digest is a note, Agents/Digests/<date>.md, written only if it isn't there yet. With several PCs syncing one
// vault, the first PC to write it sends it and the others see the note and stay quiet. A day without reports sends
// nothing (Orbit looks again every 15 minutes that day, for reports that sync in late). Nothing runs while Orbit
// Notes is off.

const (
	digestFolder  = "Agents/Reports/"
	digestOut     = "Agents/Digests/"
	digestDefault = "08:00"
	digestWindow  = 24 * time.Hour
	digestTick    = time.Minute
	digestRetry   = 15 * time.Minute // a digest time without reports looks again this often that day
	digestMaxList = 20               // reports listed by name; the rest are counted
)

// digestItem is one report as the digest shows it.
type digestItem struct {
	Path     string
	Title    string
	Agent    string
	Summary  string
	NeedsYou bool
	At       time.Time
}

// digestAt is today's send time in the local zone; ok false = the digest is off.
func digestAt(c config.Config, now time.Time) (time.Time, bool) {
	at := strings.TrimSpace(c.Vault.DigestAt)
	if at == "off" {
		return time.Time{}, false
	}
	if at == "" {
		at = digestDefault
	}
	t, err := time.Parse("15:04", at)
	if err != nil {
		t, _ = time.Parse("15:04", digestDefault)
	}
	y, m, d := now.Date()
	return time.Date(y, m, d, t.Hour(), t.Minute(), 0, 0, now.Location()), true
}

// watchDigest checks every minute whether today's digest is due.
func (s *Server) watchDigest(ctx context.Context) {
	t := time.NewTicker(digestTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.digestIfDue()
		}
	}
}

// digestIfDue sends today's digest once its time has come; true = sent now.
func (s *Server) digestIfDue() bool {
	now := s.opt.Now()
	day := now.Format("2006-01-02")
	if s.digestDay.Load() == day || !s.featureOn("notes") {
		return false
	}
	at, on := digestAt(s.cfg.Get(), now)
	if !on || now.Before(at) {
		return false
	}
	v, err := s.vaultOpen()
	if err != nil {
		return false
	}
	if last, _ := s.digestTried.Load().(time.Time); now.Sub(last) < digestRetry && !last.After(now) {
		return false
	}
	s.digestTried.Store(now)
	out := digestOut + day + ".md"
	if _, err := v.Read(out); err == nil { // another PC sent it, or it went out before a restart
		s.digestDay.Store(day)
		return false
	}
	items := digestCollect(v, now.Add(-digestWindow), now)
	if len(items) == 0 { // nothing yet: a report may still sync in from Drive; looked at again in digestRetry
		return false
	}
	s.digestDay.Store(day)
	title, body := digestText(items)
	content := vault.SetProps("", map[string]any{"type": "digest", "reports": len(items), "needs_you": digestNeedsCount(items),
		"created": now.Format("2006-01-02T15:04"), "tags": []any{"agent-digest"}}) + "\n# " + title + "\n\n" + body
	if _, err := v.Write(out, content, vault.IfNew); err != nil {
		logf("digest: not saved: %v", err)
		return false
	}
	s.digestSend(title, body, out)
	logf("digest: %s", title)
	return true
}

// digestCollect reads the reports made in [from, to), newest first.
func digestCollect(v *vault.Vault, from, to time.Time) []digestItem {
	var out []digestItem
	for _, e := range v.List() {
		if e.Kind != "note" || !strings.HasPrefix(e.Path, digestFolder) {
			continue
		}
		n, err := v.Read(e.Path)
		if err != nil {
			continue
		}
		at := digestTime(n.Props["created"], to.Location())
		if at.IsZero() {
			at = time.UnixMilli(n.Mtime).In(to.Location())
		}
		if at.Before(from) || !at.Before(to) {
			continue
		}
		_, body := vault.SplitProps(n.Content)
		out = append(out, digestItem{Path: e.Path, Title: cleanText(n.Title, 80), Agent: cleanText(propStr(n.Props, "agent", "routine"), 40),
			Summary: digestSummary(body), NeedsYou: digestNeeds(n.Props), At: at})
	}
	slices.SortFunc(out, func(a, b digestItem) int { return b.At.Compare(a.At) })
	return out
}

// digestNeeds: the report asks for the user. needs_you: true says so outright; otherwise a report that didn't
// finish cleanly does (Orbit's levels warn and error, a routine's partial and failed).
func digestNeeds(p map[string]any) bool {
	switch v := p["needs_you"].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
	}
	switch strings.ToLower(propStr(p, "status")) {
	case "warn", "error", "partial", "failed", "blocked":
		return true
	}
	return false
}

func digestNeedsCount(items []digestItem) int {
	n := 0
	for _, it := range items {
		if it.NeedsYou {
			n++
		}
	}
	return n
}

// digestTime reads a report's created prop: "2006-01-02T15:04" (local), RFC 3339, or a date.
func digestTime(v any, loc *time.Location) time.Time {
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(loc)
	}
	for _, f := range []string{"2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, s, loc); err == nil {
			return t
		}
	}
	return time.Time{}
}

// digestSummary is the report's first line of prose: no heading, list marker or blank line.
func digestSummary(body string) string {
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || l == "---" {
			continue
		}
		l = strings.TrimLeft(l, "-*> ")
		if l != "" {
			return cleanText(l, 140)
		}
	}
	return ""
}

func propStr(p map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := p[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// digestText is the digest's title and Markdown body: what needs the user first, then what's done.
func digestText(items []digestItem) (title, body string) {
	need := digestNeedsCount(items)
	title = fmt.Sprintf("Daily digest: %d %s", len(items), plural(len(items), "report", "reports"))
	if need > 0 {
		title += fmt.Sprintf(", %d %s you", need, plural(need, "needs", "need"))
	}
	var b strings.Builder
	section := func(head string, want bool) {
		var rows []digestItem
		for _, it := range items {
			if it.NeedsYou == want {
				rows = append(rows, it)
			}
		}
		if len(rows) == 0 {
			return
		}
		b.WriteString("## " + head + "\n\n")
		for i, it := range rows {
			if i == digestMaxList {
				fmt.Fprintf(&b, "- and %d more in %s\n", len(rows)-i, strings.TrimSuffix(digestFolder, "/"))
				break
			}
			line := "- [[" + strings.TrimSuffix(it.Path, path.Ext(it.Path)) + "|" + nonEmpty(it.Title, path.Base(it.Path)) + "]]"
			if it.Agent != "" {
				line += " · " + it.Agent
			}
			if it.Summary != "" {
				line += ": " + it.Summary
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}
	section("Needs you", true)
	section("Done", false)
	return title, b.String()
}

// digestSend puts the digest in the agent inbox and tells every device, the way a report from an agent is
// (agentAnnounce): quiet hours, a pause and gaming mode keep it in the inbox.
func (s *Server) digestSend(title, body, note string) {
	now := s.now()
	m := &AgentMsg{ID: config.RandomHex(8), Kind: "report", Agent: "Orbithread", Title: cleanText(title, 4*agentTitleMax),
		Body: cleanText(body, agentMaxBody), Level: "info", Note: note, Device: s.cfg.Get().Name, Created: now, State: "done"}
	hushed, _, until := s.agentHush(m.Agent, m.Agent, s.opt.Now())
	m.Quiet, m.Until, m.Off = hushed, until.UTC(), hushed && s.isOff()
	if hushed && !until.IsZero() {
		m.Reason = s.quietReason()
	}
	s.amsg.mu.Lock()
	a := s.agentLocked()
	a.list = agentTrim(append(a.list, m))
	s.agentSaveLocked()
	out := *m
	s.amsg.mu.Unlock()
	s.agentAnnounce(&out, true)
}

// digestAtView: the digest time for the settings page: "HH:MM" (default 08:00) or "off".
func digestAtView(c config.Config) string {
	at := strings.TrimSpace(c.Vault.DigestAt)
	if at == "off" {
		return at
	}
	if _, err := time.Parse("15:04", at); err != nil {
		return digestDefault
	}
	return at
}
