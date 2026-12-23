// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"strings"
	"testing"
)

func okCommand() SavedCommand {
	return SavedCommand{ID: "c0ffee01", Name: "Backup", Text: "echo hi", Shell: ShellSh}
}

// What a saved command may hold (PROTOCOL 57.1): lengths, the time limit's bounds, known shells only.
func TestSavedCommandValid(t *testing.T) {
	if err := okCommand().Valid(); err != nil {
		t.Fatalf("a plain command: %v", err)
	}
	bad := map[string]func(c *SavedCommand){
		"no id":                  func(c *SavedCommand) { c.ID = "" },
		"an id with a slash":     func(c *SavedCommand) { c.ID = "../x" },
		"an upper-case id":       func(c *SavedCommand) { c.ID = "ABCDEF" },
		"no name":                func(c *SavedCommand) { c.Name = "  " },
		"a name with spaces":     func(c *SavedCommand) { c.Name = " Backup" },
		"a long name":            func(c *SavedCommand) { c.Name = strings.Repeat("n", MaxRunName+1) },
		"a name with a newline":  func(c *SavedCommand) { c.Name = "a\nb" },
		"an icon that is a path": func(c *SavedCommand) { c.Icon = "../../x" },
		"no text":                func(c *SavedCommand) { c.Text = " \n " },
		"a long text":            func(c *SavedCommand) { c.Text = strings.Repeat("x", MaxRunText+1) },
		"a NUL in the text":      func(c *SavedCommand) { c.Text = "echo \x00" },
		"text that isn't UTF-8":  func(c *SavedCommand) { c.Text = "echo \xff" },
		"an unknown shell":       func(c *SavedCommand) { c.Shell = "fish" },
		"no shell":               func(c *SavedCommand) { c.Shell = "" },
		"two lines for cmd":      func(c *SavedCommand) { c.Shell, c.Text = ShellCmd, "dir\r\necho x" },
		"a distro without WSL":   func(c *SavedCommand) { c.Distro = "Ubuntu" },
		"a distro with a space":  func(c *SavedCommand) { c.Shell, c.Distro = ShellWSL, "Ubuntu -u root" },
		"a distro that's a flag": func(c *SavedCommand) { c.Shell, c.Distro = ShellWSL, "--exec" },
		"a long folder":          func(c *SavedCommand) { c.Dir = "/" + strings.Repeat("d", MaxRunDir) },
		"a folder with a tab":    func(c *SavedCommand) { c.Dir = "/a\tb" },
		"a Windows folder, WSL":  func(c *SavedCommand) { c.Shell, c.Dir = ShellWSL, `C:\Users` },
		"a negative time limit":  func(c *SavedCommand) { c.TimeoutSec = -1 },
		"agents, no folder":      func(c *SavedCommand) { c.Agents = true },
		"agents, the home":       func(c *SavedCommand) { c.Agents, c.Dir = true, "~" },
		"newest code, no folder": func(c *SavedCommand) { c.Pull = true },
		"a time limit past 1 h":  func(c *SavedCommand) { c.TimeoutSec = MaxRunTimeout + 1 },
	}
	for name, change := range bad {
		c := okCommand()
		change(&c)
		if c.Valid() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	good := map[string]func(c *SavedCommand){
		"the longest name":      func(c *SavedCommand) { c.Name = strings.Repeat("é", MaxRunName) },
		"the longest text":      func(c *SavedCommand) { c.Text = strings.Repeat("x", MaxRunText) },
		"several lines for sh":  func(c *SavedCommand) { c.Text = "set -e\necho a\necho b\n" },
		"one line for cmd":      func(c *SavedCommand) { c.Shell, c.Text = ShellCmd, "dir & echo %USERNAME%\r\n" },
		"WSL with a distro":     func(c *SavedCommand) { c.Shell, c.Distro, c.Dir = ShellWSL, "Ubuntu-24.04", "/home/me" },
		"WSL in the home":       func(c *SavedCommand) { c.Shell, c.Dir = ShellWSL, "~" },
		"agents in a folder":    func(c *SavedCommand) { c.Agents, c.Pull, c.Dir = true, true, "/work/app" },
		"one second":            func(c *SavedCommand) { c.TimeoutSec = 1 },
		"an hour":               func(c *SavedCommand) { c.TimeoutSec = MaxRunTimeout },
		"an icon":               func(c *SavedCommand) { c.Icon = "terminal" },
		"a folder with a space": func(c *SavedCommand) { c.Shell, c.Dir = ShellPowerShell, `C:\My Projects\app` },
	}
	for name, change := range good {
		c := okCommand()
		change(&c)
		if err := c.Valid(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if okCommand().Timeout() != DefaultRunTimeout {
		t.Errorf("default time limit: %d", okCommand().Timeout())
	}
}

// A config file edited by hand keeps only what is valid: a bad command is dropped, never run as something else.
func TestRunCommandsFix(t *testing.T) {
	a, b := okCommand(), okCommand()
	b.ID = "c0ffee02"
	dup, bad := okCommand(), okCommand()
	bad.ID, bad.Shell = "c0ffee03", "fish"
	r := RunCommands{On: true, List: []SavedCommand{a, dup, bad, b}}
	if !r.fix() || len(r.List) != 2 || r.List[0].ID != a.ID || r.List[1].ID != b.ID {
		t.Fatalf("fix kept %+v", r.List)
	}
	if r.fix() {
		t.Error("a second fix changed something")
	}
	many := RunCommands{}
	for i := 0; i < MaxRunCommands+5; i++ {
		c := okCommand()
		c.ID = "c" + strings.Repeat("0", 3) + string(rune('a'+i/26)) + string(rune('a'+i%26))
		many.List = append(many.List, c)
	}
	if many.fix(); len(many.List) != MaxRunCommands {
		t.Errorf("kept %d commands", len(many.List))
	}
	if _, ok := r.Command("c0ffee02"); !ok {
		t.Error("Command didn't find one by id")
	}
	if _, ok := r.Command("nope"); ok {
		t.Error("Command found one that isn't there")
	}
	// off by default, and it survives a load
	if (Config{}).RunCommands.On {
		t.Error("commands are on in an empty config")
	}
}
