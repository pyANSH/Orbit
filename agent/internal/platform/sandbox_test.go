// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSandbox(t *testing.T) {
	dir := t.TempDir()
	UseSandbox(dir)
	t.Cleanup(func() { UseSandbox("") })
	for name, f := range map[string]func() string{"config": ConfigDir, "data": DataDir, "downloads": DownloadsDir, "documents": DocumentsDir} {
		got := f()
		if got != filepath.Join(dir, name) {
			t.Errorf("%s folder is %s, not inside the sandbox", name, got)
		}
		if st, err := os.Stat(got); err != nil || !st.IsDir() {
			t.Errorf("%s folder wasn't made: %v", name, err)
		}
	}
}
