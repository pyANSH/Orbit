// SPDX-License-Identifier: GPL-3.0-or-later

package claudecode

import (
	"errors"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Claude Code inside WSL (PROTOCOL 49.13, Windows only): wsl.exe starts it in a distribution, in a Linux folder,
// through the Linux user's login shell so it has the PATH and settings a terminal there gives it (node for an npm
// install or for the user's MCP servers, CLAUDE_CONFIG_DIR). The shell only forwards its positional parameters
// (WSLShellLine): no shell ever reads an argument, and the question still goes in on standard input. The files Orbit
// writes for a conversation and the folders it adds are Windows paths, given to Claude Code as WSL mounts them
// (Mounts, read from the distribution's /proc/mounts).

// WSL is where Claude Code runs in WSL (Options.WSL). Options.Exe is then Claude Code's Linux path and Options.Dir
// a Linux folder.
type WSL struct {
	Exe    string // wsl.exe (absolute, a Windows path)
	Distro string // the distribution ("" = WSL's default; ValidDistro)
	Shell  string // the user's login shell (LoginShell): absolute, in the distribution
	Mounts Mounts // Windows drives and shares as the distribution mounts them
	// Interop: Windows programs can be started from the distribution (a meeting's tools are Orbit.exe started there)
	Interop bool
}

// WSLShellLine is the only thing the login shell is given to read: run the program in $0 with the arguments in
// "$@", as they are (quoted parameters: no splitting, no globbing, nothing evaluated).
const WSLShellLine = `exec "$0" "$@"`

var distroRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidDistro reports whether n can be a WSL distribution's name on a command line.
func ValidDistro(n string) bool { return distroRe.MatchString(n) }

// MaxLinuxPath is the longest Linux path Orbit passes.
const MaxLinuxPath = 1024

// LinuxPath reports whether p is an absolute, clean Linux path Orbit may pass to wsl.exe: "/…", no "..", no control
// characters, valid UTF-8, at most MaxLinuxPath bytes.
func LinuxPath(p string) bool {
	if p == "" || p[0] != '/' || len(p) > MaxLinuxPath || !utf8.ValidString(p) || path.Clean(p) != p {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// LoginShell is the shell that starts Claude Code: the user's own when it reads `-lc` as a POSIX shell does, else
// /bin/sh (which reads ~/.profile as a login shell).
func LoginShell(s string) string {
	switch path.Base(s) {
	case "bash", "zsh", "sh", "dash", "ksh", "mksh":
		if LinuxPath(s) {
			return s
		}
	}
	return "/bin/sh"
}

// command is wsl.exe's argument list to run exe in dir with args: the distribution, the folder, then the login
// shell forwarding the program and its arguments. Every value is checked: a fixed argument list, nothing else.
func (w *WSL) command(exe, dir string, args []string) ([]string, error) {
	if w.Exe == "" {
		return nil, ErrNoWSL
	}
	if w.Distro != "" && !ValidDistro(w.Distro) {
		return nil, errors.New("not a WSL distribution's name: " + w.Distro)
	}
	if !LinuxPath(exe) || !LinuxPath(w.Shell) {
		return nil, errors.New("Claude Code's path in WSL isn't one Orbithread can pass")
	}
	if !LinuxPath(dir) {
		return nil, errors.New("Claude's folder in WSL isn't a full Linux path")
	}
	var a []string
	if w.Distro != "" {
		a = append(a, "-d", w.Distro)
	}
	a = append(a, "--cd", dir, "--exec", w.Shell, "-lc", WSLShellLine, exe)
	return append(a, args...), nil
}

// ErrNoWSL: WSL isn't installed on this PC (or has no distribution).
var ErrNoWSL = errors.New("WSL isn't installed on this PC")

// ---- Windows paths as WSL sees them ---------------------------------------------------------------------------

// Mount is a Windows drive (`C:`) or share (`\\server\share`) mounted in WSL at Dir.
type Mount struct {
	Win string // "C:" or `\\server\share`, as /proc/mounts says it, without a trailing backslash
	Dir string // where: "/mnt/c"
}

// Mounts are the distribution's Windows mounts, and its name (for \\wsl.localhost\<distro>\… paths).
type Mounts struct {
	Distro string
	List   []Mount
}

// ParseMounts reads /proc/mounts for the Windows drives and shares it mounts (drvfs: 9p, drvfs or virtiofs with a
// Windows source). Other lines are skipped.
func ParseMounts(procMounts string) []Mount {
	var out []Mount
	for _, line := range strings.Split(procMounts, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		src, dir := unoctal(f[0]), unoctal(f[1])
		src = strings.TrimRight(src, `\`)
		if !LinuxPath(dir) || !(driveRoot(src) || uncRoot(src)) {
			continue
		}
		if f[2] != "9p" && f[2] != "drvfs" && f[2] != "virtiofs" {
			continue
		}
		out = append(out, Mount{Win: src, Dir: dir})
	}
	return out
}

func driveRoot(s string) bool {
	return len(s) == 2 && s[1] == ':' && (s[0]|0x20) >= 'a' && (s[0]|0x20) <= 'z'
}

func uncRoot(s string) bool {
	if !strings.HasPrefix(s, `\\`) {
		return false
	}
	parts := strings.Split(s[2:], `\`)
	return len(parts) == 2 && parts[0] != "" && parts[1] != "" && parts[0] != "?" && parts[0] != "."
}

// unoctal undoes /proc/mounts' escapes (\040 for a space, \134 for a backslash, …).
func unoctal(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Linux is the Windows path p as the distribution sees it: under the mount of its drive or share, or, for
// \\wsl.localhost\<distro>\… (\\wsl$\…), the distribution's own path. An error says plainly that it has none (a
// drive or share WSL doesn't mount, another distribution's files).
func (m Mounts) Linux(p string) (string, error) {
	np := strings.ReplaceAll(p, "/", `\`)
	if !(len(np) >= 3 && driveRoot(np[:2]) && np[2] == '\\') && !strings.HasPrefix(np, `\\`) {
		return "", errors.New("not a full path: " + p)
	}
	for _, r := range np {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("not a full path: " + p)
		}
	}
	segs := func(rest string) (string, bool) { // the rest as Linux path segments; never "." or ".."
		var out []string
		for _, s := range strings.Split(rest, `\`) {
			switch s {
			case "", ".":
				continue
			case "..":
				return "", false
			}
			out = append(out, s)
		}
		return strings.Join(out, "/"), true
	}
	if strings.HasPrefix(np, `\\`) {
		parts := strings.SplitN(np[2:], `\`, 3)
		if len(parts) >= 2 && (strings.EqualFold(parts[0], "wsl.localhost") || strings.EqualFold(parts[0], "wsl$")) {
			if m.Distro == "" || !strings.EqualFold(parts[1], m.Distro) {
				return "", errors.New(p + " is in another WSL distribution")
			}
			rest := ""
			if len(parts) == 3 {
				rest = parts[2]
			}
			if r, ok := segs(rest); ok {
				lp := "/" + r
				if LinuxPath(lp) {
					return lp, nil
				}
			}
			return "", errors.New("not a full path: " + p)
		}
	}
	best := -1
	for i, mt := range m.List {
		w := mt.Win
		if len(np) >= len(w) && strings.EqualFold(np[:len(w)], w) && (len(np) == len(w) || np[len(w)] == '\\') &&
			(best < 0 || len(w) > len(m.List[best].Win)) {
			best = i
		}
	}
	if best < 0 {
		return "", errors.New(p + " isn't reachable from WSL (its drive isn't mounted there)")
	}
	r, ok := segs(np[len(m.List[best].Win):])
	if !ok {
		return "", errors.New("not a full path: " + p)
	}
	lp := m.List[best].Dir
	if r != "" {
		lp = strings.TrimRight(lp, "/") + "/" + r
	}
	if !LinuxPath(lp) {
		return "", errors.New(p + " isn't a path Orbithread can give WSL")
	}
	return lp, nil
}

// ---- wsl.exe's own output -------------------------------------------------------------------------------------

// Distro is a WSL distribution as `wsl.exe -l -v` lists it.
type Distro struct {
	Name    string
	Default bool
}

// utilityDistros are distributions other programs install for themselves, which can't run Claude Code for the user.
var utilityDistros = []string{"docker-desktop", "docker-desktop-data", "rancher-desktop", "rancher-desktop-data"}

// ParseDistros reads `wsl.exe -l -v` (UTF-16, as wsl.exe writes it; UTF-8 when WSL_UTF8 is set): a header (in the
// PC's language), then one distribution a line, the default one marked with "*". Names that can't be passed
// (ValidDistro) and the utility distributions of Docker and Rancher Desktop are left out.
func ParseDistros(out []byte) []Distro {
	text := DecodeWSL(out)
	var ds []Distro
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if i == 0 || line == "" { // the header
			continue
		}
		def := strings.HasPrefix(line, "*")
		f := strings.Fields(strings.TrimPrefix(line, "*"))
		if len(f) == 0 || !ValidDistro(f[0]) || slices.Contains(utilityDistros, strings.ToLower(f[0])) {
			continue
		}
		if slices.ContainsFunc(ds, func(d Distro) bool { return strings.EqualFold(d.Name, f[0]) }) {
			continue
		}
		ds = append(ds, Distro{Name: f[0], Default: def})
	}
	return ds
}

// DecodeWSL is wsl.exe's own output as text: UTF-16LE (with or without a byte-order mark) unless it is plainly
// UTF-8 already. Carriage returns and NULs go.
func DecodeWSL(b []byte) string {
	if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
		b = b[2:]
	}
	nul := 0
	for i := 1; i < len(b); i += 2 {
		if b[i] == 0 {
			nul++
		}
	}
	var s string
	if len(b) >= 2 && nul*4 >= len(b) { // mostly ASCII in UTF-16: every other byte is 0
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		s = string(utf16.Decode(u))
	} else {
		s = string(b)
	}
	return strings.NewReplacer("\r", "", "\x00", "").Replace(s)
}

// ---- the probe: what a distribution has ----------------------------------------------------------------------

// WSLInfo is what ProbeWSL found in a distribution.
type WSLInfo struct {
	Distro  string // its name (the default one's too)
	Home    string // the Linux user's home folder
	Shell   string // the shell that starts Claude Code (LoginShell)
	Claude  string // Claude Code's absolute path there ("" = not found)
	Version string // `claude --version` ("2.1.337 (Claude Code)"; "" = it didn't say)
	Config  string // CLAUDE_CONFIG_DIR in the login shell ("" = ~/.claude.json is Claude Code's file)
	Interop bool   // Windows programs can be started from it
	Mounts  []Mount
}

// probeScript runs in the distribution (`/bin/sh -c`, nothing of the user's in it): it names the distribution, the
// home folder and the login shell, asks that shell (as a login shell, so ~/.profile and the like set its PATH) where
// `claude` is (else the native installer's and npm's usual places) and its version, and lists the mounts. Lines
// Orbit reads start with "@orbit "; anything a profile prints is ignored.
const probeScript = `s=$(getent passwd "$(id -un)" | cut -d: -f7); ` +
	`case "$s" in /*/bash|/*/zsh|/*/sh|/*/dash|/*/ksh|/*/mksh) [ -x "$s" ] || s=/bin/sh;; *) s=/bin/sh;; esac; ` +
	`printf '@orbit distro=%s\n@orbit home=%s\n@orbit shell=%s\n' "$WSL_DISTRO_NAME" "$HOME" "$s"; ` +
	`if [ -e /proc/sys/fs/binfmt_misc/WSLInterop ] || [ -e /proc/sys/fs/binfmt_misc/WSLInterop-late ]; then echo '@orbit interop=1'; fi; ` +
	`sed 's/^/@orbit mount=/' /proc/mounts; ` +
	`"$s" -lc 'c=$(command -v claude 2>/dev/null); case "$c" in /*) ;; *) c=; ` +
	`for f in "$HOME/.local/bin/claude" "$HOME/.claude/local/claude" "$HOME/.npm-global/bin/claude"; do ` +
	`if [ -x "$f" ]; then c=$f; break; fi; done;; esac; ` +
	`printf "\n@orbit claude=%s\n@orbit config=%s\n" "$c" "$CLAUDE_CONFIG_DIR"; ` +
	`if [ -n "$c" ]; then printf "@orbit version=%s\n" "$("$c" --version 2>/dev/null | head -n 1)"; fi' </dev/null 2>/dev/null`

// ParseProbe reads probeScript's output. Values that aren't safe to pass are dropped.
func ParseProbe(out string) WSLInfo {
	var w WSLInfo
	var mounts strings.Builder
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		if !ok || !strings.HasPrefix(k, "@orbit ") {
			continue
		}
		switch strings.TrimPrefix(k, "@orbit ") {
		case "distro":
			if ValidDistro(v) {
				w.Distro = v
			}
		case "home":
			if LinuxPath(v) {
				w.Home = v
			}
		case "shell":
			w.Shell = LoginShell(v)
		case "interop":
			w.Interop = v == "1"
		case "mount":
			mounts.WriteString(v + "\n")
		case "claude":
			if LinuxPath(v) {
				w.Claude = v
			}
		case "config":
			if LinuxPath(v) {
				w.Config = v
			}
		case "version":
			if r := []rune(strings.TrimSpace(v)); len(r) <= 80 {
				w.Version = string(r)
			}
		}
	}
	if w.Shell == "" {
		w.Shell = "/bin/sh"
	}
	w.Mounts = ParseMounts(mounts.String())
	return w
}

// ConfigFile is Claude Code's own file of settings and MCP servers in the distribution.
func (w WSLInfo) ConfigFile() string {
	if w.Config != "" {
		return path.Join(w.Config, ".claude.json")
	}
	if w.Home == "" {
		return ""
	}
	return path.Join(w.Home, ".claude.json")
}
