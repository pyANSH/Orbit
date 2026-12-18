// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"runtime"
	"strconv"
	"testing"
)

// A Quit holds until the PC starts again, or Orbit is started on purpose.
func TestQuitSinceBoot(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("no keep-running job here")
	}
	dir := t.TempDir() // the data folder follows these (never the real one)
	t.Setenv("HOME", dir)
	t.Setenv("LOCALAPPDATA", dir)
	ClearQuit()
	if QuitSinceBoot() {
		t.Fatal("quit with no mark")
	}
	MarkQuit()
	if !QuitSinceBoot() {
		t.Fatal("a Quit since this start isn't remembered")
	}
	b, _ := bootTime()
	os.WriteFile(quitMark(), []byte(strconv.FormatInt(b.Unix()-86400, 10)), 0o600) // quit before the PC restarted
	if QuitSinceBoot() {
		t.Fatal("a Quit from before the restart still holds")
	}
	MarkQuit()
	ClearQuit()
	if QuitSinceBoot() {
		t.Fatal("started on purpose, but the Quit still holds")
	}
}
