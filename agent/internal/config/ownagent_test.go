// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"testing"
)

// A mute and a ladder set for "Orbit MCP" (its name up to 5.1) hold for "Orbithread MCP" after the update.
func TestOwnAgentRenamed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"id":"0123456789abcdef","name":"Desk","port":17800,
		"agents":{"muted":["Codex","orbit mcp"],"ladder":{"Orbit MCP":{"urgent":"notify"}}}}`), 0o600)
	s, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	a := s.Get().Agents
	if !a.IsMuted(OwnAgentName) || !a.IsMuted("Codex") || a.IsMuted(oldOwnAgentName) {
		t.Errorf("muted %q", a.Muted)
	}
	if len(a.Ladder) != 1 || a.Ladder[OwnAgentName].Urgent != LadderNotify {
		t.Errorf("ladder %v", a.Ladder)
	}
}
