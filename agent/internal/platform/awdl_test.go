// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The rule allows two exact commands and nothing else, for a user name sudoers takes as it is.
func TestAWDLRule(t *testing.T) {
	rule := awdlRule("jo.doe")
	if want := "jo.doe ALL=(root) NOPASSWD: /sbin/ifconfig awdl0 down, /sbin/ifconfig awdl0 up\n"; !strings.HasSuffix(rule, "\n"+want) || strings.Count(rule, "\n") != 2 {
		t.Fatalf("%q", rule)
	}
	// ALL is everyone, and a name in capitals an alias.
	for _, u := range []string{"", "ALL", "ADMINS", "jo doe", "jo,ALL", "%admin", "#0", "jo\nALL", "jo'"} {
		if got := awdlRule(u); got != "" {
			t.Errorf("%q: %q", u, got)
		}
	}
}

func TestAWDLInUse(t *testing.T) {
	if awdlInUse("awdl0: flags=8943<UP>\n\tstatus: inactive\n") || !awdlInUse("awdl0: flags=8943<UP>\n\tstatus: active\n") {
		t.Fatal("status")
	}
}

// The installer, in a folder of its own: a rule visudo takes is put in place, readable by its owner only; one it
// doesn't leaves nothing behind.
func TestAWDLInstall(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS's own tools")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "orbit-wifi-501")
	run := func(rule string) error {
		return exec.Command("/bin/sh", "-c", strings.ReplaceAll(awdlInstallShell(rule, path), "/etc/sudoers.d", dir)).Run()
	}
	if err := run("this isn't a rule\n"); err == nil {
		t.Fatal("a broken rule went in")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if err := run(awdlRule("jo.doe")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	st, err := os.Stat(path)
	if err != nil || string(b) != awdlRule("jo.doe") || st.Mode().Perm() != 0o440 {
		t.Fatalf("%q %v %v", b, st, err)
	}
}
