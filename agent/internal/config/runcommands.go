// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// RunCommands is "Commands" (PROTOCOL 57): commands the person saved on this PC, which a phone they allowed can
// start by id. On is the feature's switch (Settings → Features), off until turned on. Warned: the person read, once,
// what turning it on means. The list is written only by this PC's own dashboard and is never synced to another PC.
type RunCommands struct {
	On     bool           `json:"on,omitempty"`
	Warned bool           `json:"warned,omitempty"`
	List   []SavedCommand `json:"list,omitempty"`
}

// SavedCommand is one saved command. Text is handed to Shell as it is, as one argument; nothing a phone sends is ever
// added to it. Phones: a phone holding the "run_saved" permission may start it. OneTap: the phone runs it on a tap
// (otherwise it asks for a hold first). Several: more than one run of it may go at a time. Agents: AI agents on a paired
// computer holding the "agent_jobs" permission may start it (PROTOCOL 64); Dir is then the project folder and must be
// set. Pull: "git pull --ff-only" runs in Dir first, and the command only if that worked.
type SavedCommand struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Icon       string `json:"icon,omitempty"`
	Text       string `json:"text"`
	Shell      string `json:"shell"`
	Distro     string `json:"distro,omitempty"` // Shell "wsl": the distribution ("" = WSL's default one)
	Dir        string `json:"dir,omitempty"`    // the folder it starts in ("" = the person's home folder)
	TimeoutSec int    `json:"timeoutSec,omitempty"`
	Phones     bool   `json:"phones,omitempty"`
	OneTap     bool   `json:"oneTap,omitempty"`
	Several    bool   `json:"several,omitempty"`
	Agents     bool   `json:"agents,omitempty"`
	Pull       bool   `json:"pull,omitempty"`
}

// The shells a saved command can run in. cmd, powershell, pwsh and wsl are Windows'; sh is Linux's and macOS's.
const (
	ShellCmd        = "cmd"
	ShellPowerShell = "powershell"
	ShellPwsh       = "pwsh"
	ShellWSL        = "wsl"
	ShellSh         = "sh"
)

// RunShells lists every shell, Windows' first.
var RunShells = []string{ShellCmd, ShellPowerShell, ShellPwsh, ShellWSL, ShellSh}

// ShellsFor are the shells a computer running goos can use.
func ShellsFor(goos string) []string {
	if goos == "windows" {
		return []string{ShellCmd, ShellPowerShell, ShellPwsh, ShellWSL}
	}
	return []string{ShellSh}
}

const (
	MaxRunCommands    = 40
	MaxRunName        = 40   // characters
	MaxRunText        = 8000 // bytes: far below Windows' 32,767-character command line, also once quoted
	MaxRunDir         = 1024 // bytes
	DefaultRunTimeout = 60   // seconds
	MaxRunTimeout     = 3600 // seconds
)

var (
	runIDRe     = regexp.MustCompile(`^[a-z0-9]{4,16}$`)
	runIconRe   = regexp.MustCompile(`^[a-z0-9_]{0,24}$`)
	runDistroRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`) // as claudecode.ValidDistro
)

// ValidRunID reports whether id can be a saved command's id.
func ValidRunID(id string) bool { return runIDRe.MatchString(id) }

// Timeout is the command's time limit in seconds (the default when none is set).
func (c SavedCommand) Timeout() int {
	if c.TimeoutSec <= 0 {
		return DefaultRunTimeout
	}
	return c.TimeoutSec
}

// Valid says in plain words why c can't be saved, or nil.
func (c SavedCommand) Valid() error {
	name := strings.TrimSpace(c.Name)
	switch {
	case !ValidRunID(c.ID):
		return errors.New("the command has no valid id")
	case name == "" || name != c.Name:
		return errors.New("Give the command a name.")
	case utf8.RuneCountInString(name) > MaxRunName || strings.ContainsFunc(name, unicode.IsControl) || !utf8.ValidString(name):
		return fmt.Errorf("A name can be %d characters at most.", MaxRunName)
	case !runIconRe.MatchString(c.Icon):
		return errors.New("That isn't one of Orbithread's icons.")
	case strings.TrimSpace(c.Text) == "":
		return errors.New("Paste or type the command first.")
	case len(c.Text) > MaxRunText:
		return fmt.Errorf("A command can be %d characters at most. Save a longer one as a script file and run that.", MaxRunText)
	case !utf8.ValidString(c.Text) || strings.ContainsRune(c.Text, 0):
		return errors.New("The command has characters Orbithread can't pass on.")
	}
	known := false
	for _, s := range RunShells {
		known = known || s == c.Shell
	}
	switch {
	case !known:
		return errors.New("Choose where the command runs.")
	case c.Shell == ShellCmd && strings.ContainsAny(strings.TrimSpace(c.Text), "\r\n"):
		return errors.New("Command Prompt runs one line. Join the lines with && or choose PowerShell.")
	case c.Distro != "" && (c.Shell != ShellWSL || !runDistroRe.MatchString(c.Distro)):
		return errors.New("That isn't a WSL distribution's name.")
	case len(c.Dir) > MaxRunDir || !utf8.ValidString(c.Dir) || strings.ContainsFunc(c.Dir, unicode.IsControl) || c.Dir != strings.TrimSpace(c.Dir):
		return errors.New("That folder isn't a path Orbithread can use.")
	case c.Shell == ShellWSL && c.Dir != "" && !strings.HasPrefix(c.Dir, "/") && c.Dir != "~":
		return errors.New("In WSL the folder is a Linux path, such as /home/you/project.")
	case c.Agents && (c.Dir == "" || c.Dir == "~"):
		return errors.New("Choose the project's folder first: agents on your other computers only run commands in a folder you name.")
	case c.Pull && (c.Dir == "" || c.Dir == "~"):
		return errors.New("Choose the project's folder first: that is where the newest code goes.")
	case c.TimeoutSec < 0 || c.TimeoutSec > MaxRunTimeout:
		return fmt.Errorf("The time limit is between 1 second and %d minutes.", MaxRunTimeout/60)
	}
	return nil
}

// Command returns the saved command with that id.
func (r RunCommands) Command(id string) (SavedCommand, bool) {
	for _, c := range r.List {
		if c.ID == id {
			return c, true
		}
	}
	return SavedCommand{}, false
}

// fix drops the commands that aren't valid (one that can't be trusted to be what the person saved must not run), a
// second command with an id already seen and everything past MaxRunCommands; it reports whether anything changed.
func (r *RunCommands) fix() (changed bool) {
	seen := map[string]bool{}
	kept := r.List[:0:0]
	for _, c := range r.List {
		if c.Valid() != nil || seen[c.ID] || len(kept) >= MaxRunCommands {
			changed = true
			continue
		}
		seen[c.ID] = true
		kept = append(kept, c)
	}
	if changed {
		r.List = kept
	}
	if len(r.List) == 0 && r.List != nil {
		r.List, changed = nil, true
	}
	return changed
}
