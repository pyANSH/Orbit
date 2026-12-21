// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import "testing"

// Writing to an AI agent (agent_prompt) is only ever turned on by itself: no default, trust level or older table does.
func TestPromptPermOnlyByItself(t *testing.T) {
	for _, kind := range []string{"phone", "tablet", "pc", "laptop"} {
		if d := DefaultPerms(kind)[PermPrompt]; d != Deny {
			t.Errorf("%s default: %s", kind, d)
		}
		for _, l := range TrustLevels {
			perms := TrustPerms(l, kind)
			if perms[PermPrompt] != Deny {
				t.Errorf("%s %s: %s", kind, l, perms[PermPrompt])
			}
			delete(perms, PermPrompt) // a table from before it existed
			if d := FillPerms(perms, kind)[PermPrompt]; d != Deny {
				t.Errorf("%s %s filled: %s", kind, l, d)
			}
			for _, d := range []Decision{Allow, Ask, Deny} { // given on its own, it leaves the level as it is
				perms[PermPrompt] = d
				if got := TrustOf(perms, kind); got != l {
					t.Errorf("%s %s with %s: %s", kind, l, d, got)
				}
				if got := FillPerms(perms, kind)[PermPrompt]; got != d {
					t.Errorf("%s %s: %s became %s", kind, l, d, got)
				}
			}
		}
	}
}
