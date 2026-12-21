// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"orbit/internal/claudecode"
	"orbit/internal/config"
)

// Where Claude Code runs (PROTOCOL 49.13): on this computer (49.7), or, on Windows, inside WSL (config
// voice.claude.where "wsl", in voice.claude.distro, working in voice.claude.wslDir): the user's Claude Code there, with
// its sign-in, its folders and its MCP servers. Everything else stays as on this computer: the same arguments
// (claudecode.Args), the question on standard input, the same read-only tools. WSL is asked what it has (its
// distributions, and in the chosen one the home folder, the login shell, Claude Code and how Windows' drives are
// mounted) now and then, never on the listening loop, and the answers are kept a while like claudeStatus's.

// claudePlace is where the Claude Code conversations run now.
type claudePlace struct {
	WSL    bool   // inside WSL
	Distro string // "" = the default distribution
	Dir    string // the working folder there (resolved: "" only when WSL can't be reached), a Linux path when WSL
}

// The WSL backend (variables for tests).
var (
	wslDistros = claudecode.WSLDistros
	wslProbe   = claudecode.ProbeWSL
	wslDirOK   = claudecode.WSLDirOK
	wslRead    = claudecode.WSLReadFile
	wslExe     = claudecode.WSLExe
)

const (
	wslListFor  = 30 * time.Second // the list of distributions is kept this long
	wslProbeOK  = 10 * time.Minute // what a distribution has, when it answered …
	wslProbeBad = 30 * time.Second // … and when it didn't
)

// wslState is what WSL said, kept a while (claudeState.wsl).
type wslState struct {
	mu      sync.Mutex
	listAt  time.Time
	list    []claudecode.Distro
	listErr error
	probes  map[string]wslProbed // by distribution ("" = the default one)
}

type wslProbed struct {
	at   time.Time
	info claudecode.WSLInfo
	err  error
}

// wslOn reports whether Claude Code may run in WSL here (Windows).
func wslOn() bool { return goos == "windows" }

// claudePlaceNow is where Claude Code runs now (config voice.claude), its folder resolved.
func (v *voiceState) claudePlaceNow() claudePlace {
	c := v.s.cfg.Get().Voice.Claude
	if c.Where != config.ClaudeWhereWSL {
		d := c.Dir
		if d == "" {
			d = claudeWorkDir()
		}
		return claudePlace{Dir: d}
	}
	p := claudePlace{WSL: true, Distro: c.Distro, Dir: c.WSLDir}
	if p.Dir == "" {
		if info, err := v.wslInfo(c.Distro); err == nil {
			p.Dir, _ = wslWorkDir(info)
		}
	}
	return p
}

// wslWorkDir is claudeWorkDir as Claude Code in WSL (info) reaches it, through WSL's mount of its drive.
func wslWorkDir(info claudecode.WSLInfo) (string, error) {
	m := claudecode.Mounts{Distro: info.Distro, List: info.Mounts}
	d, err := m.Linux(claudeWorkDir())
	if err != nil {
		return "", errors.New("Orbithread's data folder isn't reachable from " + info.Distro)
	}
	return d, nil
}

// wslHoldsHome: Linux folder dir in WSL (info) is a home folder or one above it: the WSL user's, or Windows' as WSL
// mounts it.
func wslHoldsHome(info claudecode.WSLInfo, dir string) bool {
	homes := []string{info.Home}
	if h, err := os.UserHomeDir(); err == nil {
		if lh, err := (claudecode.Mounts{Distro: info.Distro, List: info.Mounts}).Linux(h); err == nil {
			homes = append(homes, lh)
		}
	}
	for _, h := range homes {
		if h != "" && linuxInside(h, dir) {
			return true
		}
	}
	return false
}

// wslDeny are what Claude Code in WSL never reads on Windows' side: Orbit's own folders, and the Windows home
// folder's secrets (claudecode.HomeSecrets; "~/" there is the WSL user's home).
func wslDeny() []string {
	d := claudeDenyDirs()
	if h, err := os.UserHomeDir(); err == nil {
		for _, s := range claudecode.HomeSecrets {
			d = append(d, filepath.Join(h, filepath.FromSlash(s)))
		}
	}
	return d
}

// wslDistrosNow are WSL's distributions (kept wslListFor).
func (v *voiceState) wslDistrosNow() ([]claudecode.Distro, error) {
	w := &v.claude.wsl
	w.mu.Lock()
	if !w.listAt.IsZero() && time.Since(w.listAt) < wslListFor {
		defer w.mu.Unlock()
		return w.list, w.listErr
	}
	w.mu.Unlock()
	var list []claudecode.Distro
	err := claudecode.ErrNoWSL
	if wslOn() {
		list, err = wslDistros()
	}
	w.mu.Lock()
	w.list, w.listErr, w.listAt = list, err, time.Now()
	w.mu.Unlock()
	return list, err
}

// wslDistroName is distro as people read it: its name, or the default one's.
func (v *voiceState) wslDistroName(distro string) string {
	if distro != "" {
		return distro
	}
	list, _ := v.wslDistrosNow()
	if i := slices.IndexFunc(list, func(d claudecode.Distro) bool { return d.Default }); i >= 0 {
		return list[i].Name
	}
	return "WSL"
}

// wslInfo is what distro ("" = the default one) has (kept wslProbeOK, a failure wslProbeBad). Its errors are plain
// sentences: WSL isn't installed, the distribution isn't there, WSL didn't answer.
func (v *voiceState) wslInfo(distro string) (claudecode.WSLInfo, error) {
	w := &v.claude.wsl
	w.mu.Lock()
	if p, ok := w.probes[distro]; ok {
		keep := wslProbeOK
		if p.err != nil {
			keep = wslProbeBad
		}
		if time.Since(p.at) < keep {
			w.mu.Unlock()
			return p.info, p.err
		}
	}
	w.mu.Unlock()
	info, err := v.wslProbeNow(distro)
	w.mu.Lock()
	if w.probes == nil {
		w.probes = map[string]wslProbed{}
	}
	w.probes[distro] = wslProbed{at: time.Now(), info: info, err: err}
	w.mu.Unlock()
	return info, err
}

func (v *voiceState) wslProbeNow(distro string) (claudecode.WSLInfo, error) {
	list, err := v.wslDistrosNow()
	if err != nil {
		return claudecode.WSLInfo{}, claudecode.ErrNoWSL
	}
	if distro != "" && !slices.ContainsFunc(list, func(d claudecode.Distro) bool { return strings.EqualFold(d.Name, distro) }) {
		return claudecode.WSLInfo{}, errors.New(distro + " isn't installed in WSL")
	}
	info, err := wslProbe(distro)
	if err != nil {
		logf("voice: couldn't ask WSL (%s) about Claude Code: %v", v.wslDistroName(distro), err)
		return claudecode.WSLInfo{}, errors.New(v.wslDistroName(distro) + " in WSL didn't answer")
	}
	return info, nil
}

// wslForget drops what WSL said, so that the next look asks again (the place changed).
func (v *voiceState) wslForget() {
	w := &v.claude.wsl
	w.mu.Lock()
	w.listAt, w.probes = time.Time{}, nil
	w.mu.Unlock()
}

// claudeWSLOptions is how to start Claude Code inside WSL (claudeOptions for where "wsl"): Claude Code there, its
// folder (checked), the prompt file and the Orbit Notes vault as WSL sees them.
func (v *voiceState) claudeWSLOptions(c config.VoiceClaude) (claudecode.Options, error) {
	info, err := v.wslInfo(c.Distro)
	if err != nil {
		return claudecode.Options{}, err
	}
	if info.Claude == "" {
		return claudecode.Options{}, errors.New("Claude Code isn't installed in " + info.Distro)
	}
	exe, err := wslExe()
	if err != nil {
		return claudecode.Options{}, err
	}
	dir := c.WSLDir
	if dir == "" {
		if err := os.MkdirAll(claudeWorkDir(), 0o700); err != nil {
			return claudecode.Options{}, errors.New("couldn't make Claude's folder in Orbithread's data folder")
		}
		if dir, err = wslWorkDir(info); err != nil {
			return claudecode.Options{}, err
		}
	} else if !wslDirOK(info.Distro, dir) {
		return claudecode.Options{}, errors.New("Claude's folder isn't there in " + info.Distro)
	}
	pd := claudeDir()
	prompt := filepath.Join(pd, "prompt.txt")
	if err := os.MkdirAll(pd, 0o700); err != nil {
		return claudecode.Options{}, err
	}
	if err := os.WriteFile(prompt, []byte(claudecode.Prompt), 0o600); err != nil {
		return claudecode.Options{}, err
	}
	w := &claudecode.WSL{Exe: exe, Distro: info.Distro, Shell: info.Shell, Interop: info.Interop,
		Mounts: claudecode.Mounts{Distro: info.Distro, List: info.Mounts}}
	if _, err := w.Mounts.Linux(prompt); err != nil {
		return claudecode.Options{}, errors.New("Orbithread's data folder isn't reachable from " + info.Distro)
	}
	o := claudecode.Options{Exe: info.Claude, Dir: dir, Model: c.ModelName(), Prompt: prompt, WSL: w, Deny: wslDeny(),
		NoFetch: wslHoldsHome(info, dir)}
	// the Orbit Notes vault too, read-only, where WSL mounts it; where it doesn't, the conversation gets Orbit's notes
	// tools instead (voice_claude_notes.go)
	v.notesGive(&o)
	return o, nil
}

// linuxInside reports whether Linux path p is dir or inside it.
func linuxInside(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// claudeWSLStatus is claudeStatus for Claude Code in WSL: found, and its version.
func (v *voiceState) claudeWSLStatus() (bool, string) {
	info, err := v.wslInfo(v.s.cfg.Get().Voice.Claude.Distro)
	if err != nil || info.Claude == "" {
		return false, ""
	}
	return true, strings.TrimSpace(strings.TrimSuffix(info.Version, "(Claude Code)"))
}

// ---- the user's MCP servers (W.3) -------------------------------------------------------------------------------

// claudeMCPDefsFor are the MCP servers the Claude Code that runs now knows for its folder dir: on this computer
// (claudeConfigFile), or in WSL, from its own file there (`~/.claude.json`, or in CLAUDE_CONFIG_DIR), read through
// wsl.exe. They run where Claude Code runs, as they are defined there.
func (v *voiceState) claudeMCPDefsFor(dir string) (map[string]json.RawMessage, bool) {
	b, same, ok := v.claudeMCPFileFor()
	if !ok {
		return nil, false
	}
	return claudeMCPParse(b, dir, same)
}

// claudeMCPFileFor is Claude Code's own file where it runs now (claudeMCPDefsFor), and same, which tells whether a
// folder as that file writes it is one Orbit has. ok: it was read.
func (v *voiceState) claudeMCPFileFor() (b []byte, same func(a, b string) bool, ok bool) {
	c := v.s.cfg.Get().Voice.Claude
	if c.Where != config.ClaudeWhereWSL {
		p := claudeConfigFile()
		if p == "" {
			return nil, nil, false
		}
		b, err := os.ReadFile(p)
		return b, sameDir, err == nil
	}
	info, err := v.wslInfo(c.Distro)
	if err != nil || info.ConfigFile() == "" {
		return nil, nil, false
	}
	if b, err = wslRead(info.Distro, info.ConfigFile()); err != nil {
		return nil, nil, false
	}
	return b, func(a, b string) bool { return a != "" && path.Clean(a) == path.Clean(b) }, true
}

// ---- the API (W.2) ----------------------------------------------------------------------------------------------

// wslView is WSL on this PC for Settings: whether Claude Code can run in it, its distributions, the default one.
type wslView struct {
	Available bool     `json:"available"`
	Distros   []string `json:"distros"`
	Default   string   `json:"default"`
	// Notes: the Orbit Notes vault isn't reachable from the chosen distribution: why, in a sentence ("" = it is)
	Notes string `json:"notes,omitempty"`
}

// claudeWhereView fills where Claude Code runs into cl (GET /api/voice): the settings, the WSL user's home when WSL
// is chosen, and WSL's distributions (Windows only).
func (v *voiceState) claudeWhereView(cl *voiceClaudeView, c config.VoiceClaude) {
	cl.Where, cl.Distro, cl.WSLDir, cl.WSL = c.Where, c.Distro, c.WSLDir, wslView{Distros: []string{}}
	if !wslOn() {
		return
	}
	list, err := v.wslDistrosNow()
	if err == nil {
		cl.WSL.Available = true
		for _, d := range list {
			cl.WSL.Distros = append(cl.WSL.Distros, d.Name)
			if d.Default {
				cl.WSL.Default = d.Name
			}
		}
	}
	if c.Where == config.ClaudeWhereWSL {
		if info, err := v.wslInfo(c.Distro); err == nil {
			cl.WSLHome = info.Home
			cl.WSL.Notes = v.wslNotesNote(info)
		}
	}
}

// wslNotesNote says that Claude Code in the distribution info can't read the Orbit Notes vault, when it can't: its
// drive isn't mounted there (Google Drive's G:) and Orbit's notes tools can't run there either (voice_claude_notes.go),
// so Ask Claude and meetings answer without the owner's notes. With the tools, nothing is said: Claude reads the notes.
func (v *voiceState) wslNotesNote(info claudecode.WSLInfo) string {
	nd := v.notesDir()
	if nd == "" {
		return ""
	}
	w := &claudecode.WSL{Distro: info.Distro, Interop: info.Interop, Mounts: claudecode.Mounts{Distro: info.Distro, List: info.Mounts}}
	if _, err := w.Mounts.Linux(nd); err == nil {
		return ""
	}
	if err := notesToolsWhy(w); err != nil {
		return "Claude can't read Orbithread Notes from " + info.Distro + ": the vault's drive isn't mounted there, and " + err.Error() + "."
	}
	return ""
}

// claudeWhereCheck checks and tidies where, distro and wslDir of a PUT /api/voice (nil: not changed), against the
// place they make with what isn't changed: 400 and a plain sentence for a bad value, WSL that isn't there, a
// distribution that isn't installed, a folder that isn't there.
func (s *Server) claudeWhereCheck(where, distro, dir **string) (int, string) {
	if *where == nil && *distro == nil && *dir == nil {
		return 0, ""
	}
	c := s.cfg.Get().Voice.Claude
	if p := *where; p != nil {
		w := strings.TrimSpace(*p)
		if w == "pc" { // as the chat names this computer (49.14)
			w = ""
		}
		if w != "" && w != config.ClaudeWhereWSL {
			return http.StatusBadRequest, `where is "" (this computer) or "wsl"`
		}
		*where, c.Where = &w, w
	}
	if p := *distro; p != nil {
		d := strings.TrimSpace(*p)
		if d != "" && !config.ClaudeDistro(d) {
			return http.StatusBadRequest, "that isn't a WSL distribution's name"
		}
		*distro, c.Distro = &d, d
	}
	if p := *dir; p != nil {
		d := strings.TrimSpace(*p)
		if d != "" {
			if !strings.HasPrefix(d, "/") || len(d) > config.MaxClaudeDir {
				return http.StatusBadRequest, "that isn't a full Linux path (it starts with /)"
			}
			d = path.Clean(d)
			if !config.ClaudeWSLDir(d) {
				return http.StatusBadRequest, "that isn't a full Linux path (it starts with /)"
			}
		}
		*dir, c.WSLDir = &d, d
	}
	if c.Where != config.ClaudeWhereWSL {
		return 0, ""
	}
	v := s.voice()
	if !wslOn() {
		return http.StatusBadRequest, "Claude Code runs in WSL on Windows only"
	}
	v.wslForget() // a distribution or Claude Code may have been installed since
	list, err := v.wslDistrosNow()
	if err != nil {
		return http.StatusBadRequest, "WSL isn't installed on this PC"
	}
	if c.Distro != "" {
		i := slices.IndexFunc(list, func(d claudecode.Distro) bool { return strings.EqualFold(d.Name, c.Distro) })
		if i < 0 {
			return http.StatusBadRequest, c.Distro + " isn't installed in WSL"
		}
		if n := list[i].Name; *distro != nil && **distro != n { // its name as WSL writes it
			*distro = &n
		}
	}
	if c.WSLDir != "" && *dir != nil && !wslDirOK(c.Distro, c.WSLDir) {
		return http.StatusBadRequest, "that folder isn't there in " + v.wslDistroName(c.Distro)
	}
	return 0, ""
}

// claudeWhereSet saves what claudeWhereCheck let through.
func claudeWhereSet(c *config.VoiceClaude, where, distro, dir *string) {
	if where != nil {
		c.Where = *where
	}
	if distro != nil {
		c.Distro = *distro
	}
	if dir != nil {
		c.WSLDir = *dir
	}
}

// ---- a meeting's session in WSL -----------------------------------------------------------------------------------

// meetWSLServer is Orbit's meeting server (exe meeting-mcp) as Claude Code in WSL starts it: exe as WSL mounts it,
// run on Windows through WSL's interop, so 127.0.0.1 in ORBIT_MEETING_URL is Windows' own, where Orbit listens.
// Variables don't reach a Windows program from WSL by themselves: WSLENV names the two that go across (/w: only from
// WSL to Windows), so the token is still only in environments (Claude Code's and the server's, the user's own) and
// in the session's file, never on a command line.
func meetWSLServer(w *claudecode.WSL, exe string, env map[string]string) (string, error) {
	if !w.Interop {
		return "", errors.New("Windows programs can't be started from " + w.Mounts.Distro + ", so Orbithread's meeting tools can't run there")
	}
	lp, err := w.Mounts.Linux(exe)
	if err != nil {
		return "", errors.New("Orbithread's own folder isn't reachable from " + w.Mounts.Distro)
	}
	env["WSLENV"] = "ORBIT_MEETING_URL/w:ORBIT_MEETING_TOKEN/w"
	return lp, nil
}
