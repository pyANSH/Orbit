// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"orbit/internal/platform"
)

// Which window a test session captures (PROTOCOL 66.2). The owner may pick the app under test when starting
// ({app: {id, app, title}}): its window is captured itself (CaptureWindow: even while another window covers it),
// found again by its program and title, then its program alone, when it closed and opened again. With no app picked,
// or while its window is gone or minimised, the front window that isn't a tool's (testToolExes, testToolApps, then
// testToolTitle; Orbithread's own island and overlays too) has its screen captured.
//
//	GET /api/voice/meeting/test/windows (local) → {windows: [{id, title, app, min, tool}]} (front to back)

// testToolExes are the programs (file names, lower case, without .exe) of the coding tools, terminals and agent
// hosts in front while someone tests: never the app under test unless picked.
var testToolExes = []string{
	"t3code", "t3 code", "t3-code", // T3 Code
	"claude",                                        // the Claude desktop app
	"code", "code - insiders", "cursor", "windsurf", // VS Code and the like, as agent hosts
	"windowsterminal", "wt", "openconsole", "conhost", "cmd", "powershell", "pwsh", "wsl", "wslhost", "bash",
	"mintty", "alacritty", "wezterm", "wezterm-gui", "kitty", "hyper", "tabby", "warp", "iterm2", "terminal", "ghostty",
}

// testToolApps are the same by app name (the exe's product name on Windows, the app's on a Mac), lower case.
var testToolApps = []string{
	"t3 code", "claude", "visual studio code", "visual studio code - insiders", "cursor", "windsurf",
	"windows terminal", "console window host", "windows command processor", "windows powershell", "powershell",
	"iterm2", "terminal", "warp", "ghostty", "alacritty", "wezterm", "kitty", "hyper", "tabby",
}

// testToolTitle is a tool's window title, for when neither its program nor its app name is known.
var testToolTitle = regexp.MustCompile(`(?i)(\bT3 Code$| - Visual Studio Code$| - Cursor$|^Windows PowerShell$|^Command Prompt$|^Administrator: |^Claude$)`)

// testOwnTitle is one of Orbithread's own island and overlay windows (another Orbithread's: this one's own are
// never listed).
var testOwnTitle = regexp.MustCompile(`^Orbit(hread)?( (island|call|screen|screen sharing|brightness|control screen|desktop clock|hover area|probe window)|: .*)$`)

// testWins lists the windows a test session may capture: ListWindows with Orbithread's own dashboard window (only
// its island, overlays and helper windows are left out: the owner may be testing Orbithread itself). Tests replace it.
var testWins = platform.ListTestWindows

// testApp is the app picked when the test session started.
type testApp struct {
	ID          uint64
	Exe         string // program file name (WindowProcess)
	Name, Title string // WindowInfo.App, the title then
}

// exeKey is a program's name compared: lower case, without .exe.
func exeKey(exe string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(exe)), ".exe")
}

// testTool: a window of a coding tool, terminal or agent host, or one of Orbithread's own overlays.
func testTool(exe, app, title string) bool {
	if testOwnTitle.MatchString(title) {
		return true
	}
	e, a := exeKey(exe), strings.ToLower(strings.TrimSpace(app))
	if e != "" || a != "" {
		return slices.Contains(testToolExes, e) || slices.Contains(testToolApps, a)
	}
	return testToolTitle.MatchString(title)
}

// testPick chooses the window to capture from list (front to back), exeOf its program's name: want's (the app
// picked; picked true: capture the window itself), else the front one not minimised that isn't a tool's; ok false
// when there is none.
func testPick(list []platform.WindowInfo, exeOf func(uint64) string, want *testApp) (w platform.WindowInfo, picked, ok bool) {
	exes := map[uint64]string{}
	exe := func(id uint64) string {
		e, ok := exes[id]
		if !ok {
			e = exeOf(id)
			exes[id] = e
		}
		return e
	}
	if want != nil {
		same := func(x platform.WindowInfo) bool { // the same program (its app name when either's isn't known)
			if want.Exe != "" && exe(x.ID) != "" {
				return exeKey(exe(x.ID)) == exeKey(want.Exe)
			}
			return want.Name != "" && strings.EqualFold(x.App, want.Name)
		}
		for _, match := range []func(platform.WindowInfo) bool{
			func(x platform.WindowInfo) bool {
				return x.ID == want.ID && (want.Exe == "" && want.Name == "" || same(x))
			},
			func(x platform.WindowInfo) bool { return x.Title == want.Title && same(x) },
			same,
		} {
			for _, x := range list {
				if !x.Minimized && match(x) {
					return x, true, true
				}
			}
		}
	}
	for _, x := range list {
		if !x.Minimized && !testTool(exe(x.ID), x.App, x.Title) {
			return x, false, true
		}
	}
	return platform.WindowInfo{}, false, false
}

// testAppOf is the app picked by window id (hex, as /api/voice/meeting/test/windows says), its app name and title as
// the dashboard saw them; nil when id isn't one.
func testAppOf(id, name, title string) *testApp {
	n, err := strconv.ParseUint(strings.TrimSpace(id), 16, 64)
	if err != nil || n == 0 {
		return nil
	}
	a := &testApp{ID: n, Name: strings.TrimSpace(name), Title: strings.TrimSpace(title)}
	if list, err := testWins(); err == nil {
		for _, w := range list {
			if w.ID == n {
				a.Name, a.Title = w.App, w.Title
				break
			}
		}
	}
	_, a.Exe = recWindowProc(n)
	return a
}

// testWindows: GET /api/voice/meeting/test/windows — the windows a test session can capture, for the picker.
func (s *Server) testWindows(w http.ResponseWriter, r *http.Request) {
	type win struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		App   string `json:"app"`
		Min   bool   `json:"min"`
		Tool  bool   `json:"tool"`
	}
	out := []win{}
	list, _ := testWins() // none where windows can't be listed
	for _, x := range list[:min(len(list), maxWindows)] {
		_, exe := recWindowProc(x.ID)
		out = append(out, win{ID: platform.WindowID(x.ID), Title: x.Title, App: x.App, Min: x.Minimized,
			Tool: testTool(exe, x.App, x.Title)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"windows": uniqueIDs(out, func(x win) string { return x.ID })})
}
