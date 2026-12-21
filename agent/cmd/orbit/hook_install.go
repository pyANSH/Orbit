// SPDX-License-Identifier: GPL-3.0-or-later

package main

// `Orbit hook install <agent>` prints the hooks for an agent's own hook config (docs/PROTOCOL.md 42.3, 42.5); with
// --write it merges them into the file: a backup first, nothing written when they're already there, other hooks
// and settings untouched (their order too). `Orbit hook uninstall <agent> --write` takes Orbit's hooks out again.
//   - claude: ~/.claude/settings.json (hooks.<Event>: groups of command hooks)
//   - codex: ~/.codex/hooks.json ($CODEX_HOME), the same shape; `--notify` prints the older notify line instead
//   - gemini: ~/.gemini/settings.json, the same shape with Gemini's events, a matcher and milliseconds
//   - cursor: ~/.cursor/hooks.json ({"version": 1, "hooks": {"<event>": [{command, timeout}]}})
//   - copilot: ~/.copilot/hooks/orbit.json ($COPILOT_HOME), Orbit's own file ({"version": 1}, exec + args)
//   - opencode: ~/.config/opencode/plugins/orbit.js ($XDG_CONFIG_HOME), a small plugin that runs `Orbit hook opencode`

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"orbit/internal/config"
)

// hookEventSpec is one event Orbit installs. async: the agent doesn't wait for it. timeout in the agent's unit.
type hookEventSpec struct {
	name    string
	async   bool
	timeout int
}

// claudeHookEvents are the events Orbit installs for Claude Code, in this order.
var claudeHookEvents = []hookEventSpec{
	{"SessionStart", true, 30},
	{"UserPromptSubmit", true, 30},
	{"PermissionRequest", false, 660}, // waits up to 10 min (+ slack) for the answer when the user is away
	{"PostToolUse", false, 5},         // the tool ran: a question about it was answered in the terminal; synchronous so
	// Orbit can tell Claude at once that the user left the PC or came back (additionalContext, hookContextWait)
	{"PostToolUseFailure", true, 30},
	{"Notification", true, 30},
	{"Stop", true, 30},
	{"SessionEnd", false, 5}, // Claude gives SessionEnd hooks 1.5 s unless a hook asks for more
}

// hookCmd is how an agent runs `Orbit hook`: a shell command line, or (Copilot) a program and its arguments.
type hookCmd struct {
	line string   // "<prog> hook codex --remote pc"
	prog string   // the program
	args []string // its arguments before the event name (Copilot): hook copilot [--remote pc]
}

// hookTarget is how Orbit's hooks go into one agent's file.
type hookTarget struct {
	agent   string // claude, codex…
	flat    bool   // hooks.<event> lists hook entries (Cursor, Copilot), not groups of them
	version bool   // the file has "version": 1
	matcher string // a group's matcher (Gemini)
	own     bool   // the file is Orbit's own (Copilot): taken away when nothing else is left in it
	events  []hookEventSpec
	entry   func(c hookCmd, e hookEventSpec) *jsonObj
	after   string // said after writing
}

var hookTargets = map[string]*hookTarget{
	"claude": {agent: "claude", events: claudeHookEvents, entry: claudeEntry, after: " Start a new Claude Code session (or run /hooks) to use them."},
	"codex": {agent: "codex", entry: commandEntry, events: []hookEventSpec{
		{"SessionStart", true, 30}, {"UserPromptSubmit", true, 30},
		{"PermissionRequest", false, 660},             // runs only when Codex would ask you
		{"PostToolUse", false, 5}, {"Stop", true, 30}, // PostToolUse waits (≤ 2 s): it tells the agent the user left (presence push)
		{"SessionEnd", false, 3}, // Codex: 1 s by default, 3 s at most
	}, after: " Codex runs new hooks only once you trust them: open /hooks in Codex and trust Orbithread's."},
	"gemini": {agent: "gemini", matcher: "*", entry: geminiEntry, events: []hookEventSpec{ // milliseconds; Gemini waits for every hook
		{"SessionStart", false, 5000}, {"BeforeAgent", false, 5000}, {"AfterTool", false, 5000},
		{"Notification", false, 15000}, {"AfterAgent", false, 15000}, {"SessionEnd", false, 5000},
	}, after: " Restart Gemini CLI to use them (/hooks panel lists them)."},
	"cursor": {agent: "cursor", flat: true, version: true, entry: cursorEntry, events: []hookEventSpec{ // seconds
		{"sessionStart", false, 10}, {"beforeSubmitPrompt", false, 10}, {"postToolUse", false, 10}, {"postToolUseFailure", false, 10},
		{"stop", false, 20}, {"sessionEnd", false, 10},
	}, after: " Cursor reloads hooks.json by itself; restart it if they don't show under Settings → Hooks."},
	"copilot": {agent: "copilot", flat: true, version: true, own: true, entry: copilotEntry, events: []hookEventSpec{ // seconds
		{"sessionStart", false, 10}, {"userPromptSubmitted", false, 10}, {"postToolUse", false, 10}, {"postToolUseFailure", false, 10},
		{"notification", false, 30}, {"agentStop", false, 30}, {"errorOccurred", false, 30}, {"sessionEnd", false, 10},
	}, after: " Start a new Copilot CLI session to use them."},
}

// claudeWakeTimeout: Claude Code's Stop hook waits in the background (hookWakeFor) for a late answer; its timeout.
const claudeWakeTimeout = 1860

// claudeTalkTimeout: … and, while the user may write to the session, for what they write (hookTalkFor, hook_talk.go).
const claudeTalkTimeout = 43200

// claudeFlags are what claudeEntry adds to the command line, for existingOrbitCmd to take off again.
var claudeFlags = []string{" --wake --talk", " --talk", " --wake"}

// claudeEntry is commandEntry, but SessionStart and Stop also wait in the background and wake the idle session:
// `--talk` with what the user writes to it (PROTOCOL 62), and Stop's `--wake` with a late answer to an Orbit question.
// asyncRewake: exit 2 wakes Claude. async stays too: a Claude Code without asyncRewake keeps the hook in the background
// and ignores the exit code.
func claudeEntry(c hookCmd, e hookEventSpec) *jsonObj {
	flags := map[string]string{"SessionStart": " --talk", "Stop": " --wake --talk"}[e.name]
	if flags == "" || strings.Contains(c.line, " --remote ") && e.name != "Stop" { // only sessions on Orbit's own PC
		return commandEntry(c, e)
	}
	h := orbitHookEntry(c.line+flags, true, claudeTalkTimeout)
	if strings.Contains(c.line, " --remote ") {
		h = orbitHookEntry(c.line+" --wake", true, claudeWakeTimeout)
	}
	h.set("asyncRewake", true)
	return h
}

// commandEntry is a Claude-style command hook (Claude Code, Codex).
func commandEntry(c hookCmd, e hookEventSpec) *jsonObj {
	return orbitHookEntry(c.line, e.async, e.timeout)
}

func geminiEntry(c hookCmd, e hookEventSpec) *jsonObj {
	h := &jsonObj{}
	h.set("name", "orbit")
	h.set("type", "command")
	h.set("command", c.line)
	h.set("timeout", json.Number(strconv.Itoa(e.timeout)))
	return h
}

func cursorEntry(c hookCmd, e hookEventSpec) *jsonObj {
	h := &jsonObj{}
	h.set("command", c.line)
	h.set("timeout", json.Number(strconv.Itoa(e.timeout)))
	return h
}

// copilotEntry runs the program itself (no shell, so no quoting), the event as the last argument: camelCase
// events carry no event name.
func copilotEntry(c hookCmd, e hookEventSpec) *jsonObj {
	h := &jsonObj{}
	h.set("type", "command")
	h.set("exec", c.prog)
	args := []any{}
	for _, a := range append(append([]string{}, c.args...), e.name) {
		args = append(args, a)
	}
	h.set("args", args)
	h.set("timeoutSec", json.Number(strconv.Itoa(e.timeout)))
	return h
}

// orbitHookRe recognises Orbit's own hook command: at the start, the program orbit / Orbit.exe (any folder, the
// whole path quoted or not) followed by "hook". A command that only mentions it ("echo orbit hook",
// "bash -c 'orbit hook'") is someone else's.
var orbitHookRe = regexp.MustCompile(`(?i)^\s*(?:WSLENV=(?:"[^"]*"|'[^']*'|[^\s"']*)\s+)?(?:"(?:[^"]*[\\/])?orbit(?:\.exe)?"|'(?:[^']*[\\/])?orbit(?:\.exe)?'|(?:[^\s"']*[\\/])?orbit(?:\.exe)?)\s+hook(?:\s|$)`)

var orbitExeRe = regexp.MustCompile(`(?i)(^|[\\/])orbit(\.exe)?$`)

// isOrbitHook: a hook entry that runs `Orbit hook` (a command line, or Copilot's exec + args).
func isOrbitHook(h *jsonObj) bool {
	for _, k := range []string{"command", "bash", "powershell"} {
		if s, _ := h.vals[k].(string); orbitHookRe.MatchString(s) {
			return true
		}
	}
	exe, _ := h.vals["exec"].(string)
	args, _ := h.vals["args"].([]any)
	return orbitExeRe.MatchString(strings.TrimSpace(exe)) && len(args) > 0 && args[0] == "hook"
}

// defaultHookFile is where an agent reads its hooks (the user's own, for all projects).
func defaultHookFile(agent string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	in := func(env, dflt string, rest ...string) string {
		base := os.Getenv(env)
		if base == "" {
			base = dflt
		}
		return filepath.Join(append([]string{base}, rest...)...)
	}
	switch agent {
	case "codex":
		return in("CODEX_HOME", filepath.Join(home, ".codex"), "hooks.json")
	case "gemini":
		return filepath.Join(home, ".gemini", "settings.json")
	case "cursor":
		return filepath.Join(home, ".cursor", "hooks.json")
	case "copilot":
		return in("COPILOT_HOME", filepath.Join(home, ".copilot"), "hooks", "orbit.json")
	case "opencode":
		return in("XDG_CONFIG_HOME", filepath.Join(home, ".config"), "opencode", "plugins", "orbit.js")
	}
	return filepath.Join(home, ".claude", "settings.json")
}

// hookFileName is the file as the user knows it, for messages.
var hookFileName = map[string]string{"claude": "~/.claude/settings.json", "codex": "~/.codex/hooks.json", "gemini": "~/.gemini/settings.json",
	"cursor": "~/.cursor/hooks.json", "copilot": "~/.copilot/hooks/orbit.json", "opencode": "~/.config/opencode/plugins/orbit.js"}

func runHookInstall(verb string, args []string, out io.Writer) int {
	fs := flag.NewFlagSet("hook "+verb, flag.ContinueOnError)
	write := fs.Bool("write", false, "change the agent's file (default: only print)")
	exe := fs.String("exe", "", "the Orbithread program as the agent runs it (default: this one; from WSL: /mnt/c/…/Orbit.exe)")
	settings := fs.String("settings", "", "the agent's file (default: ~/.claude/settings.json, ~/.codex/hooks.json…)")
	remote := fs.String("remote", "", "the hooks talk to Orbithread on this PC of your tailnet (orbit agent-pair first)")
	notify := fs.Bool("notify", false, "codex: print the older notify line for ~/.codex/config.toml instead of hooks")
	agent := "claude"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		agent, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	prog := cmpOr(strings.TrimSpace(*exe), hookExe())
	host := remoteKey(*remote)
	if host != "" {
		if _, err := remoteURL(host); err != nil {
			fmt.Fprintln(os.Stderr, "Orbithread hook:", err)
			return 2
		}
	}
	if agent == "codex" && *notify {
		if verb != "install" {
			fmt.Fprintln(out, "Take the notify line that runs Orbithread out of ~/.codex/config.toml (Orbithread never writes that file).")
			return 0
		}
		extra := ""
		if host != "" {
			extra = ", '--remote', " + tomlLiteral(host)
		}
		fmt.Fprintf(out, "# Add to ~/.codex/config.toml (a top-level key; Codex runs it when a turn completes):\nnotify = [%s, 'hook', 'codex'%s]\n", tomlLiteral(prog), extra)
		return 0
	}
	if hookAgents[agent] == "" {
		fmt.Fprintf(os.Stderr, "unknown agent %q: claude, codex, gemini, cursor, copilot or opencode\n", agent)
		return 2
	}
	if w := underWSL(); w != "" && *settings == "" {
		fmt.Fprintln(os.Stderr, wslMessageFor(agent, w, verb))
		if *write {
			return 2
		}
	}
	path := cmpOr(*settings, defaultHookFile(agent))
	c := hookCmd{line: hookCommand(prog), prog: prog, args: []string{"hook", agent}}
	if agent != "claude" {
		c.line += " " + agent
	}
	if host != "" { // PROTOCOL 46: a host name or address (remoteURL checked it): nothing to quote
		c.line += " --remote " + host
		c.args = append(c.args, "--remote", host)
	}
	if agent == "opencode" {
		return installOpencode(out, path, c, verb == "uninstall", *write)
	}
	t := hookTargets[agent]
	if !*write {
		if verb == "uninstall" {
			fmt.Fprintln(out, "Run again with --write to take Orbithread's hooks out of", path)
			return 0
		}
		b, _ := hooksBlock(t, c)
		fmt.Fprintf(out, "// Merge into %s (or run this again with --write to do it for you):\n%s\n", path, b)
		return 0
	}
	msg, err := writeHookFile(path, t, c, verb == "uninstall", time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "Orbithread hook:", err)
		return 1
	}
	if agent == "codex" && verb == "install" && codexNotifyInstalled() {
		msg += " Your ~/.codex/config.toml also runs Orbithread as its notify program: take that line out, the Stop hook replaces it (else each finished turn shows twice)."
	}
	fmt.Fprintln(out, msg)
	if agent == "claude" && verb == "install" && wslWindowsExe(prog) { // its MCP server needs the same (hook_wsl.go)
		m, err := wslMCPEnv(claudeJSONFor(path), time.Now())
		if err != nil {
			fmt.Fprintln(os.Stderr, "Orbithread hook: MCP server:", err)
		} else if m != "" {
			fmt.Fprintln(out, m)
		}
	}
	return 0
}

// codexNotifyInstalled: ~/.codex/config.toml has a notify line that runs `Orbit hook codex`.
func codexNotifyInstalled() bool {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(defaultHookFile("codex")), "config.toml"))
	return err == nil && regexp.MustCompile(`(?mi)^\s*notify\s*=.*orbit(\.exe)?['"]?\s*,\s*['"]hook['"]\s*,\s*['"]codex`).Match(b)
}

// underWSL says how this program runs under WSL: "linux" (a Linux build in a WSL shell), "windows" (Orbit.exe
// started from a WSL shell: its folder is \\wsl…), "" otherwise. Tests replace it.
var underWSL = func() string {
	switch runtime.GOOS {
	case "linux":
		if os.Getenv("WSL_DISTRO_NAME") != "" {
			return "linux"
		}
		if _, err := os.Stat("/proc/sys/fs/binfmt_misc/WSLInterop"); err == nil {
			return "linux"
		}
	case "windows":
		wd, _ := os.Getwd()
		wd = strings.ToLower(wd)
		if strings.HasPrefix(wd, `\\wsl.localhost\`) || strings.HasPrefix(wd, `\\wsl$\`) || os.Getenv("WSL_DISTRO_NAME") != "" {
			return "windows"
		}
	}
	return ""
}

// wslMessage explains which settings file to name: there are two Claude Codes and two homes.
func wslMessage(kind, verb string) string {
	exe := "/mnt/c/Users/<you>/AppData/Local/Programs/Orbit/Orbit.exe"
	head := "This runs under WSL, where there are two Claude Code settings files: Claude Code inside WSL reads " +
		"~/.claude/settings.json in WSL, Claude Code on Windows reads %USERPROFILE%\\.claude\\settings.json. "
	switch kind {
	case "windows":
		head += "Run from WSL, Orbit.exe would pick the Windows one. "
	default:
		head += "Run in WSL, this program would pick the WSL one; when Orbithread runs on Windows, the hook must run Orbit.exe (--exe). "
	}
	return head + "Say which with --settings, nothing is written without it. For Claude Code in WSL:\n  " + exe + " hook " + verb +
		" claude --write --exe " + exe + " --settings \"$(wslpath -w ~/.claude/settings.json)\"\n" +
		"For Claude Code on Windows (in PowerShell): Orbit.exe hook " + verb + " claude --write --settings \"$env:USERPROFILE\\.claude\\settings.json\"\n" +
		"Orbithread's MCP server for Claude Code in WSL (install with --write also adds WSLENV to an existing one in ~/.claude.json):\n  " +
		"claude mcp add --scope user orbit -e 'WSLENV=" + wslMCPEnvValue + "' -- " + exe + " mcp"
}

// wslMessageFor is wslMessage for any agent: the agent's file in WSL or on Windows.
func wslMessageFor(agent, kind, verb string) string {
	if agent == "claude" {
		return wslMessage(kind, verb)
	}
	exe := "/mnt/c/Users/<you>/AppData/Local/Programs/Orbit/Orbit.exe"
	file := hookFileName[agent]
	win := "%USERPROFILE%\\" + strings.ReplaceAll(strings.TrimPrefix(file, "~/"), "/", "\\")
	name := hookAgents[agent]
	return "This runs under WSL, where there are two homes: " + name + " inside WSL reads " + file + " in WSL, " + name +
		" on Windows reads " + win + ". Say which with --settings, nothing is written without it. For " + name + " in WSL:\n  " +
		exe + " hook " + verb + " " + agent + " --write --exe " + exe + " --settings \"$(wslpath -w " + file + ")\"\n" +
		"For " + name + " on Windows (in PowerShell): Orbit.exe hook " + verb + " " + agent + " --write --settings \"$env:USERPROFILE\\" +
		strings.ReplaceAll(strings.TrimPrefix(file, "~/"), "/", "\\") + "\""
}

func settingsPath(p string) string { return cmpOr(p, defaultHookFile("claude")) }

// hookCommand is the shell command for Claude Code: the program (quoted when it needs it) and "hook". Orbit.exe
// started from WSL gets the variables "Open in T3 Code" needs first (wslEnvPrefix, hook_wsl.go).
func hookCommand(prog string) string {
	pre := ""
	if wslWindowsExe(prog) {
		pre = wslEnvPrefix
	}
	return pre + shellProg(prog) + " hook"
}

// shellProg is a program's path for a shell command, quoted when it needs it.
func shellProg(prog string) string {
	if strings.ContainsAny(prog, " \\'\"$`&()[]{};|<>*?!#~") {
		prog = `"` + strings.NewReplacer(`"`, `\"`, "$", `\$`, "`", "\\`").Replace(prog) + `"`
	}
	return prog
}

func tomlLiteral(s string) string {
	if !strings.Contains(s, "'") {
		return "'" + s + "'"
	}
	b, _ := json.Marshal(s) // a basic string: JSON's escapes are TOML's
	return string(b)
}

// hooksBlock is the file's part with Orbit's hooks, as printed by install.
func hooksBlock(t *hookTarget, c hookCmd) ([]byte, error) {
	b, _, err := mergeHooks(nil, t, c, false)
	return bytes.TrimRight(b, "\n"), err
}

func orbitHookEntry(command string, async bool, timeout int) *jsonObj {
	h := &jsonObj{}
	h.set("type", "command")
	h.set("command", command)
	if async {
		h.set("async", true)
	}
	h.set("timeout", json.Number(strconv.Itoa(timeout)))
	return h
}

// writeClaudeSettings merges Orbit's hooks into Claude Code's settings file (or takes them out).
func writeClaudeSettings(path, command string, remove bool, now time.Time) (string, error) {
	return writeHookFile(path, hookTargets["claude"], hookCmd{line: command}, remove, now)
}

// writeHookFile merges Orbit's hooks into (or, remove, takes them out of) an agent's file, keeping a copy of the
// file as it was. It answers what it did, for the user.
func writeHookFile(path string, t *hookTarget, c hookCmd, remove bool, now time.Time) (string, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil { // a settings file linked from a dotfiles repo stays a link
		path = real
	}
	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if !exists && remove {
		return "Nothing to take out: " + path + " doesn't exist.", nil
	}
	next, changed, err := mergeHooks(old, t, c, remove)
	if err != nil {
		return "", fmt.Errorf("%s: %w (nothing was changed)", path, err)
	}
	if !changed {
		if remove {
			return "Orbithread's hooks aren't in " + path + "; nothing changed.", nil
		}
		return "Orbithread's hooks are already in " + path + "; nothing changed.", nil
	}
	if remove && t.own && ownFileEmpty(next) { // Orbit's own file, and nothing else was in it
		return removeWithBackup(path, old, now, "Took Orbithread's hooks out: removed "+path+".")
	}
	return saveWithBackup(path, old, exists, next, now, remove, t.after)
}

// saveWithBackup is replaceFile for an agent's hooks, with what to tell the user.
func saveWithBackup(path string, old []byte, exists bool, next []byte, now time.Time, remove bool, after string) (string, error) {
	backup, err := replaceFile(path, old, exists, next, now)
	if err != nil {
		return "", err
	}
	what := "Added Orbithread's hooks to " + path + "."
	if remove {
		what = "Took Orbithread's hooks out of " + path + "."
	}
	if backup != "" {
		what += " The previous file is kept as " + backup + "."
	}
	if !remove {
		what += after
	}
	return what, nil
}

// replaceFile writes next to path (its mode kept), the old content first copied next to it (backup, "" for none).
func replaceFile(path string, old []byte, exists bool, next []byte, now time.Time) (backup string, err error) {
	mode := os.FileMode(0o600)
	if exists {
		if st, err := os.Stat(path); err == nil {
			mode = st.Mode().Perm()
		}
		backup = backupPath(path, now)
		if err := os.WriteFile(backup, old, 0o600); err != nil {
			return "", fmt.Errorf("can't back up %s: %w (nothing was changed)", path, err)
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := unchangedSince(path, old, exists); err != nil { // the agent saved it meanwhile: its change would be lost
		if backup != "" {
			_ = os.Remove(backup)
		}
		return "", err
	}
	if err := config.WriteAtomic(path, next); err != nil {
		return "", err
	}
	_ = os.Chmod(path, mode)
	return backup, nil
}

// unchangedSince: the file still holds old (read before Orbit changed it). Checked again just before writing, so a
// change the agent saved meanwhile isn't overwritten.
func unchangedSince(path string, old []byte, existed bool) error {
	now, err := os.ReadFile(path)
	switch {
	case err != nil && errors.Is(err, os.ErrNotExist) && !existed:
		return nil
	case err != nil:
		return fmt.Errorf("%s: %w (nothing was changed)", path, err)
	case !existed || !bytes.Equal(now, old):
		return fmt.Errorf("%s changed while Orbithread was updating it (did the agent save its settings?): nothing was changed; run the command again", path)
	}
	return nil
}

// backupPath is a backup's name next to path, never over an earlier one.
func backupPath(path string, now time.Time) string {
	backup := path + ".orbit-backup-" + now.Format("20060102-150405")
	for n := 2; ; n++ {
		if _, err := os.Lstat(backup); errors.Is(err, os.ErrNotExist) {
			return backup
		}
		backup = path + ".orbit-backup-" + now.Format("20060102-150405") + "-" + strconv.Itoa(n)
	}
}

// removeWithBackup removes a file of Orbit's own (its content old), copying it next to it first.
func removeWithBackup(path string, old []byte, now time.Time, done string) (string, error) {
	backup := backupPath(path, now)
	if err := os.WriteFile(backup, old, 0o600); err != nil {
		return "", fmt.Errorf("can't back up %s: %w (nothing was changed)", path, err)
	}
	if err := unchangedSince(path, old, true); err != nil {
		_ = os.Remove(backup)
		return "", err
	}
	if err := os.Remove(path); err != nil {
		return "", err
	}
	return done + " The previous file is kept as " + backup + ".", nil
}

// ownFileEmpty: a hooks file with nothing but "version" (and an empty "hooks") left.
func ownFileEmpty(b []byte) bool {
	v, err := parseOrdered(b)
	root, ok := v.(*jsonObj)
	if err != nil || !ok {
		return false
	}
	for _, k := range root.keys {
		if h, isObj := root.vals[k].(*jsonObj); k == "hooks" && isObj && len(h.keys) == 0 || k == "version" {
			continue
		}
		return false
	}
	return true
}

// mergeClaudeSettings adds Orbit's hooks to Claude Code's settings (or removes them).
func mergeClaudeSettings(src []byte, command string, remove bool) ([]byte, bool, error) {
	return mergeHooks(src, hookTargets["claude"], hookCmd{line: command}, remove)
}

// mergeHooks adds Orbit's hooks to an agent's hook file (or removes them). Others' hooks and every other setting
// stay as they are, in their order. Already there: unchanged (a changed path or timeout is updated in place).
func mergeHooks(src []byte, t *hookTarget, c hookCmd, remove bool) ([]byte, bool, error) {
	var root *jsonObj
	if len(bytes.TrimSpace(src)) == 0 {
		root = &jsonObj{}
	} else {
		v, err := parseOrdered(src)
		if err != nil {
			return nil, false, fmt.Errorf("not valid JSON: %v", err)
		}
		var ok bool
		if root, ok = v.(*jsonObj); !ok {
			return nil, false, errors.New("not a JSON object")
		}
	}
	changed := false
	hv, has := root.vals["hooks"]
	if !has {
		if remove {
			return src, false, nil
		}
		if _, v := root.vals["version"]; t.version && !v {
			root.set("version", json.Number("1"))
		}
		hv = &jsonObj{}
		root.set("hooks", hv)
		changed = true
	}
	hooks, ok := hv.(*jsonObj)
	if !ok {
		return nil, false, errors.New(`"hooks" isn't an object`)
	}
	for _, e := range t.events {
		ev, has := hooks.vals[e.name]
		if !has && remove {
			continue
		}
		groups, ok := ev.([]any)
		if has && !ok {
			return nil, false, fmt.Errorf(`"hooks.%s" isn't a list`, e.name)
		}
		want := t.entry(c, e)
		found := false
		// update keeps one Orbit entry as wanted; false: drop this one (removing, or a second copy)
		update := func(h *jsonObj) bool {
			if remove || found {
				changed = true
				return false
			}
			found = true
			for _, k := range want.keys {
				if !sameJSON(h.vals[k], want.vals[k]) {
					h.set(k, want.vals[k])
					changed = true
				}
			}
			if _, extra := h.vals["async"]; extra && !e.async {
				h.del("async")
				changed = true
			}
			return true
		}
		if t.flat {
			for i := 0; i < len(groups); i++ {
				if h, ok := groups[i].(*jsonObj); ok && isOrbitHook(h) && !update(h) {
					groups = append(groups[:i], groups[i+1:]...)
					i--
				}
			}
			if !remove && !found {
				groups = append(groups, want)
				changed = true
			}
		} else {
			for gi := 0; gi < len(groups); gi++ {
				g, ok := groups[gi].(*jsonObj)
				if !ok {
					continue
				}
				list, ok := g.vals["hooks"].([]any)
				if !ok {
					continue
				}
				dropped := false
				for hi := 0; hi < len(list); hi++ {
					if h, ok := list[hi].(*jsonObj); ok && isOrbitHook(h) && !update(h) {
						list = append(list[:hi], list[hi+1:]...)
						hi--
						dropped = true
					}
				}
				g.vals["hooks"] = list
				if dropped && len(list) == 0 { // the group held only Orbit's hook
					groups = append(groups[:gi], groups[gi+1:]...)
					gi--
				}
			}
			if !remove && !found {
				g := &jsonObj{}
				if t.matcher != "" {
					g.set("matcher", t.matcher)
				}
				g.set("hooks", []any{want})
				groups = append(groups, g)
				changed = true
			}
		}
		if remove && len(groups) == 0 {
			hooks.del(e.name)
		} else {
			hooks.set(e.name, groups)
		}
	}
	if remove && len(hooks.keys) == 0 && !t.own {
		root.del("hooks")
	}
	if !changed {
		return src, false, nil
	}
	var buf bytes.Buffer
	writeJSONValue(&buf, root, "")
	buf.WriteByte('\n')
	return buf.Bytes(), true, nil
}

func sameJSON(a, b any) bool {
	var x, y bytes.Buffer
	writeJSONValue(&x, a, "")
	writeJSONValue(&y, b, "")
	return x.String() == y.String()
}

// ---- JSON that keeps the order of keys (settings files are edited by people) -------------------------------

type jsonObj struct {
	keys []string
	vals map[string]any // *jsonObj, []any, string, json.Number, bool, nil
}

func (o *jsonObj) set(k string, v any) {
	if o.vals == nil {
		o.vals = map[string]any{}
	}
	if _, has := o.vals[k]; !has {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *jsonObj) del(k string) {
	if _, has := o.vals[k]; !has {
		return
	}
	delete(o.vals, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

func parseOrdered(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	v, err := parseValue(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("something after the JSON value")
	}
	return v, nil
}

func parseValue(d *json.Decoder) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t := t.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := &jsonObj{vals: map[string]any{}}
			for d.More() {
				kt, err := d.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := parseValue(d)
				if err != nil {
					return nil, err
				}
				o.set(k, v) // a key twice: the last one wins, as in encoding/json
			}
			if _, err := d.Token(); err != nil {
				return nil, err
			}
			return o, nil
		case '[':
			l := []any{}
			for d.More() {
				v, err := parseValue(d)
				if err != nil {
					return nil, err
				}
				l = append(l, v)
			}
			if _, err := d.Token(); err != nil {
				return nil, err
			}
			return l, nil
		}
		return nil, fmt.Errorf("unexpected %v", t)
	}
	return t, nil
}

// writeJSONValue writes v indented by two spaces (like Claude Code), without escaping <, > and &.
func writeJSONValue(buf *bytes.Buffer, v any, indent string) {
	in := indent + "  "
	switch v := v.(type) {
	case *jsonObj:
		if len(v.keys) == 0 {
			buf.WriteString("{}")
			return
		}
		buf.WriteString("{\n")
		for i, k := range v.keys {
			buf.WriteString(in)
			writeJSONString(buf, k)
			buf.WriteString(": ")
			writeJSONValue(buf, v.vals[k], in)
			if i < len(v.keys)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "}")
	case []any:
		if len(v) == 0 {
			buf.WriteString("[]")
			return
		}
		buf.WriteString("[\n")
		for i, x := range v {
			buf.WriteString(in)
			writeJSONValue(buf, x, in)
			if i < len(v)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "]")
	case string:
		writeJSONString(buf, v)
	case json.Number:
		buf.WriteString(v.String())
	case bool:
		buf.WriteString(strconv.FormatBool(v))
	case nil:
		buf.WriteString("null")
	default:
		b, _ := json.Marshal(v)
		buf.Write(b)
	}
}

func writeJSONString(buf *bytes.Buffer, s string) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	buf.Write(bytes.TrimRight(b.Bytes(), "\n"))
}
