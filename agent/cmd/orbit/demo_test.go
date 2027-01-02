// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"testing"

	"orbit/internal/platform"
)

// The demo never uses the real folders, and leaves nothing behind.
func TestDemoFolders(t *testing.T) {
	real := platform.DocumentsDir()
	done, err := demoFolders()
	if err != nil {
		t.Fatal(err)
	}
	docs := platform.DocumentsDir()
	if docs == real {
		t.Fatalf("the demo uses the real documents folder %s", real)
	}
	done()
	if _, err := os.Stat(docs); !os.IsNotExist(err) {
		t.Errorf("the demo's folder is still there: %v", err)
	}
	if got := platform.DocumentsDir(); got != real {
		t.Errorf("after the demo the documents folder is %s, want %s", got, real)
	}
}
