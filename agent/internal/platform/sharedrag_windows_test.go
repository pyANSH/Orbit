// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The files' window comes up with the shell's data object behind it, and gives up when no button is pressed on it.
// (The drag itself needs a pressed mouse button: not something a test does to the machine it runs on.)
func TestShareDragArmsAndGivesUp(t *testing.T) {
	if !ShareDragSupported() {
		t.Skip("this Windows has no SHDoDragDrop")
	}
	dir := t.TempDir()
	file, folder := filepath.Join(dir, "a file.txt"), filepath.Join(dir, "folder")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := ShareDragBegin([]string{file, folder})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ShareDragBegin([]string{file}); err == nil {
		t.Error("a second drag began while the first waits")
	}
	select {
	case <-d.Armed:
	case <-d.Done:
		t.Fatalf("never armed: %v", d.Err)
	case <-time.After(5 * time.Second):
		t.Fatal("never armed")
	}
	select {
	case <-d.Done:
	case <-time.After(shareDragArm*time.Millisecond + 3*time.Second):
		t.Fatal("still waiting for a button")
	}
	if d.Dropped || d.Err == nil {
		t.Fatalf("with no button: dropped %v, %v", d.Dropped, d.Err)
	}
	if d2, err := ShareDragBegin([]string{filepath.Join(dir, "gone.txt")}); err != nil {
		t.Fatalf("the next drag couldn't begin: %v", err)
	} else {
		<-d2.Done
		if d2.Err == nil {
			t.Error("a drag of a file that isn't there armed")
		}
	}
}
