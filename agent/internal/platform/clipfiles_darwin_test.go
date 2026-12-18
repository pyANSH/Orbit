// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"orbit/internal/cocoa"
)

// A pasteboard of its own (never the person's clipboard): files written as a Finder Copy read back as their paths.
func TestPasteboardFiles(t *testing.T) {
	dir := t.TempDir()
	want := []string{filepath.Join(dir, "a file.txt"), filepath.Join(dir, "folder")}
	if err := os.WriteFile(want[0], []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(want[1], 0o700); err != nil {
		t.Fatal(err)
	}
	var got, empty []string
	var err error
	cocoa.Pool(func() {
		cocoa.Load("AppKit")
		pb := cocoa.Send(cocoa.Class("NSPasteboard"), "pasteboardWithUniqueName")
		if pb == 0 {
			t.Skip("no pasteboard here")
		}
		defer cocoa.Send(pb, "releaseGlobally")
		empty = pasteboardFiles(pb)
		if err = setPasteboardFiles(pb, want); err == nil {
			got = pasteboardFiles(pb)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Errorf("an empty pasteboard gave %q", empty)
	}
	for i := range got { // /var is a link to /private/var
		got[i], _ = filepath.EvalSymlinks(got[i])
	}
	for i := range want {
		want[i], _ = filepath.EvalSymlinks(want[i])
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if DragSeq() < 0 {
		t.Error("no drag pasteboard")
	}
}
