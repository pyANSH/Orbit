// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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

// The link's counters as macOS prints them, and what they mean: nothing going over it is idle, whatever ifconfig's
// "status: active" says; a transfer isn't; one reading alone says nothing.
func TestAWDLMeter(t *testing.T) {
	const head = "Name       Mtu   Network       Address            Ipkts Ierrs     Ibytes    Opkts Oerrs     Obytes  Coll\n"
	for out, want := range map[string]int64{
		head + "awdl0      1500  <Link#13>   02:00:00:00:00:01    30933     0   12516251     8384     0    2204676     0\n": 14720927,
		head + "awdl0      1500  <Link#13>                        30933     0   12516251     8384     0    2204676     0\n": 14720927,
		head: -1, "": -1,
	} {
		if n, ok := awdlBytes(out); ok != (want >= 0) || ok && n != want {
			t.Errorf("%q: %d %v", out, n, ok)
		}
	}
	at := time.Unix(1000, 0)
	var m awdlMeter
	for i, c := range []struct {
		sec   int
		bytes int64
		idle  bool
	}{
		{0, 14720927, false}, // nothing to compare with
		{2, 14720927, true},
		{4, 14722000, true},   // devices finding each other
		{6, 24722000, false},  // an AirDrop
		{8, 24722000, true},   // over
		{60, 24722000, false}, // the last reading is too old
		{62, 24722000, true},
	} {
		if got := m.idle(c.bytes, at.Add(time.Duration(c.sec)*time.Second)); got != c.idle {
			t.Errorf("%d: idle %v", i, got)
		}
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
