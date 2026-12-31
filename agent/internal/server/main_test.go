// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"os"
	"testing"
	"time"

	"orbit/internal/platform"
)

// TestMain keeps the clipboard history in memory: on Windows and macOS the default is the real file in the
// user's data folder, so native test runs read (and rewrote) the developer's own history. Tests that want a
// file stub clipStorage themselves.
func TestMain(m *testing.M) {
	clipStorage = func(*Server) (string, clipVault) { return "", nil }
	deckClaudeFile = func() string { return "" }
	// nor read the developer's own wallpaper, or their computer's model (look_test.go has its own)
	lookMachine = func() platform.Machine { return platform.Machine{Finish: "graphite"} }
	lookWallpaper = func() ([]string, bool) { return nil, true }
	hookPollGone = time.Hour // tests that ask permission don't poll all the time; TestAgentHookAbandoned lowers it
	code := 1
	func() {
		// nor the notes: a server without a vault folder of its own would write to the developer's real vault
		if os.Getenv("ORBIT_WORK_ROLE") == "" { // (those processes have a home of their own: work_real_test.go)
			dir, err := os.MkdirTemp("", "orbit-test-vault")
			if err != nil {
				panic(err)
			}
			defer os.RemoveAll(dir)
			defaultVaultDir = func() string { return dir }
		}
		code = m.Run()
	}()
	os.Exit(code)
}
