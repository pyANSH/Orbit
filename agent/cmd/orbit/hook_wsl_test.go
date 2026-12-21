// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWithWSLEnv(t *testing.T) {
	exe := "/mnt/c/Users/Sam/AppData/Local/Programs/Orbit/Orbit.exe"
	for in, want := range map[string]string{
		exe + " hook": wslEnvPrefix + exe + " hook",
		`"/mnt/c/Program Files/Orbit/Orbit.exe" hook`: wslEnvPrefix + `"/mnt/c/Program Files/Orbit/Orbit.exe" hook`,
		wslEnvPrefix + exe + " hook":                  wslEnvPrefix + exe + " hook",
		"/usr/bin/orbit hook":                         "/usr/bin/orbit hook",
		`C:\Orbit\Orbit.exe hook`:                     `C:\Orbit\Orbit.exe hook`,
	} {
		got := withWSLEnv(in)
		if got != want {
			t.Errorf("%s: %s", in, got)
		}
		if !orbitHookRe.MatchString(got) {
			t.Errorf("%s: not recognised as Orbithread's", got)
		}
	}
	if !orbitHookRe.MatchString(`WSLENV='X' /mnt/c/o/Orbit.exe hook`) || orbitHookRe.MatchString(`WSLENV=x say orbit hook`) {
		t.Error("orbitHookRe with a WSLENV prefix")
	}
	// The prefix keeps T3 Code's WSLENV in a shell.
	if !strings.Contains(wslEnvPrefix, "${WSLENV:+$WSLENV:}") {
		t.Error(wslEnvPrefix)
	}
}

func TestMergeWSLMCPEnv(t *testing.T) {
	exe := "/mnt/c/Users/Sam/AppData/Local/Programs/Orbit/Orbit.exe"
	src := `{"numStartups": 3, "mcpServers": {"orbit": {"command":"` + exe + `","args":["mcp"],"env":{}}, "other": {"command":"/mnt/c/x/tool.exe","args":["mcp"]}},
"projects": {"/home/a/p": {"mcpServers": {"o": {"command":"` + exe + `","args":["mcp"],"env":{"WSLENV":"FOO"}}, "lin": {"command":"/usr/bin/orbit","args":["mcp"]}}}}}`
	out, n, err := mergeWSLMCPEnv([]byte(src))
	if err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	s := string(out)
	for _, want := range []string{`"WSLENV": "${WSLENV:-}:T3CODE_THREAD_ID:HOME/p:WSL_DISTRO_NAME"`, `"WSLENV": "FOO:T3CODE_THREAD_ID:HOME/p:WSL_DISTRO_NAME"`, `"numStartups": 3`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	if strings.Count(s, `"WSLENV":`) != 2 {
		t.Errorf("other servers changed: %s", s)
	}
	if _, n, _ := mergeWSLMCPEnv(out); n != 0 {
		t.Error("not idempotent")
	}
	if _, _, err := mergeWSLMCPEnv([]byte("[")); err == nil {
		t.Error("bad JSON accepted")
	}

	dir := t.TempDir()
	settings := filepath.Join(dir, ".claude", "settings.json")
	path := claudeJSONFor(settings)
	if path != filepath.Join(dir, ".claude.json") {
		t.Fatal(path)
	}
	if m, err := wslMCPEnv(path, time.Now()); m != "" || err != nil {
		t.Fatal("missing file", m, err)
	}
	os.WriteFile(path, []byte(src), 0o600)
	if m, err := wslMCPEnv(path, time.Now()); err != nil || !strings.Contains(m, "WSLENV") {
		t.Fatal(m, err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "T3CODE_THREAD_ID") {
		t.Error(string(b))
	}
	if m, err := wslMCPEnv(path, time.Now()); m != "" || err != nil {
		t.Error("second run", m, err)
	}
}

func TestHookOpenWSLHome(t *testing.T) {
	for _, home := range []string{`\\wsl.localhost\Ubuntu-20.04\home\ansh`, `\\wsl$\Ubuntu\home\ansh`} {
		var asked []string
		env := map[string]string{"T3CODE_THREAD_ID": "th-1", "HOME": home, "WSL_DISTRO_NAME": "Ubuntu", "USERPROFILE": `C:\Users\Sam`}
		o := hookOpen(func(k string) string { return env[k] }, func(p string) ([]byte, error) {
			asked = append(asked, p)
			if strings.HasPrefix(p, home) {
				return []byte("env-1\n"), nil
			}
			return nil, os.ErrNotExist
		})
		if o == nil || o.Env != "env-1" || o.Thread != "th-1" || len(asked) != 1 {
			t.Errorf("%s: %+v %v", home, o, asked)
		}
	}
}
