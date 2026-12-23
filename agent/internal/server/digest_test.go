// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"strings"
	"testing"
	"time"

	"orbit/internal/config"
	"orbit/internal/vault"
)

func TestDailyDigest(t *testing.T) {
	now := time.Date(2026, 12, 18, 7, 30, 0, 0, time.UTC)
	e := vaultEnv(t, func(o *Options) { o.Now = func() time.Time { return now } })
	v, err := e.srv.vaultOpen()
	if err != nil {
		t.Fatal(err)
	}
	put := func(p, content string) {
		t.Helper()
		if _, err := v.Write(p, content, vault.IfNew); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	// Orbit's own report (agentSaveReport's format), a cloud routine's file, a clean routine run, and one from two days ago
	put("Agents/Reports/2026-12-17 2210 Billing refactor.md", "---\nagent: Claude Code\nstatus: warn\ncreated: 2026-12-17T22:10\n---\n\n# Billing refactor\n\nTwo tests still fail in invoices.\n")
	put("Agents/Reports/2026-12-18 0600 Inbox triage.md", "---\nagent: Claude routine\nroutine: Inbox triage\nstatus: success\nneeds_you: true\ncreated: 2026-12-18T06:00\n---\n# Inbox triage\n\n- 3 invoices to approve before noon.\n")
	put("Agents/Reports/2026-12-18 0500 Dependency check.md", "---\nroutine: Dependency check\nstatus: success\ncreated: 2026-12-18T05:00:00Z\n---\n# Dependency check\n\nAll packages are up to date.\n")
	put("Agents/Reports/2026-12-16 0900 Old.md", "---\nstatus: failed\ncreated: 2026-12-16T09:00\n---\n# Old\n\nOld news.\n")

	if e.srv.digestIfDue() {
		t.Fatal("sent before 08:00")
	}
	now = now.Add(time.Hour) // 08:30
	if !e.srv.digestIfDue() {
		t.Fatal("not sent at 08:30")
	}
	n, err := v.Read("Agents/Digests/2026-12-18.md")
	if err != nil {
		t.Fatal(err)
	}
	if n.Title != "Daily digest: 3 reports, 2 need you" {
		t.Fatalf("title %q", n.Title)
	}
	for _, want := range []string{"## Needs you", "Inbox triage]] · Claude routine: 3 invoices to approve before noon.", "Billing refactor]] · Claude Code: Two tests still fail",
		"## Done", "Dependency check]] · Dependency check: All packages are up to date."} {
		if !strings.Contains(n.Content, want) {
			t.Errorf("missing %q in\n%s", want, n.Content)
		}
	}
	if strings.Contains(n.Content, "Old news") {
		t.Error("a report from two days ago is in today's digest")
	}
	if strings.Index(n.Content, "Inbox triage") > strings.Index(n.Content, "Billing refactor") {
		t.Error("newest report not first")
	}

	// in the agent inbox, once
	e.srv.amsg.mu.Lock()
	var got []AgentMsg
	for _, m := range e.srv.agentLocked().list {
		if m.Agent == "Orbithread" {
			got = append(got, *m)
		}
	}
	e.srv.amsg.mu.Unlock()
	if len(got) != 1 || got[0].Kind != "report" || got[0].Note != "Agents/Digests/2026-12-18.md" || !strings.HasPrefix(got[0].Title, "Daily digest") {
		t.Fatalf("inbox %+v", got)
	}

	if e.srv.digestIfDue() {
		t.Fatal("sent twice the same day")
	}
	e.srv.digestDay.Store("") // a restart, or a second PC on the same vault: the note says it went out
	e.srv.digestTried.Store(time.Time{})
	if e.srv.digestIfDue() {
		t.Fatal("sent again though today's note exists")
	}
}

func TestDigestSettings(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	at := func(s string) (time.Time, bool) {
		return digestAt(config.Config{Vault: config.Vault{DigestAt: s}}, now)
	}
	if got, ok := at(""); !ok || got.Hour() != 8 || got.Minute() != 0 {
		t.Errorf("default %v %v", got, ok)
	}
	if got, ok := at("21:15"); !ok || got.Hour() != 21 || got.Minute() != 15 {
		t.Errorf("21:15 %v %v", got, ok)
	}
	if _, ok := at("off"); ok {
		t.Error("off is on")
	}
	if got, ok := at("soon"); !ok || got.Hour() != 8 {
		t.Errorf("a bad time falls back to 08:00: %v %v", got, ok)
	}
}

func TestDigestQuietDay(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	e := vaultEnv(t, func(o *Options) { o.Now = func() time.Time { return now } })
	if e.srv.digestIfDue() {
		t.Fatal("a day without reports sent a digest")
	}
	v, _ := e.srv.vaultOpen()
	if _, err := v.Read("Agents/Digests/2026-12-18.md"); err == nil {
		t.Fatal("a day without reports wrote a digest note")
	}
	// a routine's report syncs in from Drive later that morning: the next look sends it
	if _, err := v.Write("Agents/Reports/late.md", "---\nstatus: success\ncreated: 2026-12-18T08:50\n---\n# Late\n\nDone.\n", vault.IfNew); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Minute)
	if e.srv.digestIfDue() {
		t.Fatal("looked again before digestRetry")
	}
	now = now.Add(digestRetry)
	if !e.srv.digestIfDue() {
		t.Fatal("a report that came in late wasn't sent")
	}
}

func TestDigestNeeds(t *testing.T) {
	for _, c := range []struct {
		props map[string]any
		want  bool
	}{
		{map[string]any{"status": "success"}, false},
		{map[string]any{"status": "info"}, false},
		{map[string]any{"status": "error"}, true},
		{map[string]any{"status": "partial"}, true},
		{map[string]any{"status": "failed", "needs_you": false}, false}, // the routine says outright it doesn't
		{map[string]any{"needs_you": "yes"}, true},
	} {
		if got := digestNeeds(c.props); got != c.want {
			t.Errorf("%v: %v", c.props, got)
		}
	}
}
