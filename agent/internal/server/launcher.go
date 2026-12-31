// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"orbit/internal/platform"
)

// The quick launcher, server side (PROTOCOL 23.4; the window is platform/launcher*.go, the hotkey cmd/orbit/shell.go):
// the dashboard's command palette in a small borderless window a global hotkey opens over any app.
//
//	POST /api/app/launcher {"op":"hide"}           → {"ok":true}: hides it (Esc, after running something)
//	POST /api/app/launcher {"op":"size","h":<px>}  → {"ok":true}: the page's content height (CSS px, clamped by the
//	                                                 platform), the window grows / shrinks downwards
//	POST /api/app/launcher {"op":"open"}           → {"ok":true}: hides it and shows the Orbit window with its Ctrl+K
//	                                                 palette (on its lock screen first while locked); "orbit" is an
//	                                                 alias. The intent is fixed: the caller chooses nothing.
//	POST /api/app/launcher {"op":"hold","on":bool} → {"ok":true}: on while a Windows Hello / Touch ID prompt the page
//	                                                 asked for has the focus — the window stays up (below the prompt);
//	                                                 off: back on top and focused. Lapses after
//	                                                 platform.LauncherHoldMax.
//	POST /api/app/launcher {"op":"reset","open"?}  → {"ok":true}: the page's session is gone: hides the window and
//	                                                 frees its web view, so the next open loads a fresh launch URL;
//	                                                 open: opens that fresh launcher right away (the dead page was
//	                                                 showing).
//
// The page is the dashboard bundle at a fresh launcher launch URL with &launcher=1 (LauncherURL). Its session
// (session.go) follows the app lock: it starts unlocked, and is unlocked again on its next request, while an Orbit
// window session is unlocked and was used within idleRelock; otherwise it is locked like any other (idle relock,
// LockSessions) and can unlock itself with the PIN or Windows Hello / Touch ID (POST /api/app/unlock, "hold" around
// the prompt) or hand off with "open". There is only ever one launcher session (a reload replaces it) and its expiry
// slides with use.
//
// These window operations take a locked session, and — so Esc, the hand-off and "reset" still work on a launcher page
// whose session is gone — no session at all from the dashboard origin on this PC and the same OS user
// (launcherGate): they only move this PC's own launcher window or show the Orbit window, which the tray does for
// anyone at the PC.

// The launcher window, as variables so tests can fake it.
var (
	hideLauncher = platform.HideLauncher
	sizeLauncher = platform.SizeLauncher
	holdLauncher = platform.HoldLauncher
	freeLauncher = platform.FreeLauncher
	openLauncher = platform.OpenLauncher
)

// Window intents for the quick launcher's fallbacks and hand-offs (Show, POST /api/app/open {intent}).
const (
	IntentPalette = "palette" // the Orbit window's Ctrl+K palette (no launcher window here, e.g. no WebView2; "open")
	intentSheet   = "sheet:"  // sheet:<name> or sheet:<name>:<arg>: the Orbit window opens that sheet
)

func init() {
	extraRoutes = append(extraRoutes, func(s *Server) {
		s.mux.Handle("POST /api/app/launcher", s.launcherGate(s.appLauncher))
	})
}

// heldText is what was typed in the glass shell before it opened the launcher. The page takes it once, when it says that
// it shows (POST /api/voice/key/now "shown"), and only soon after: a later opening starts empty.
type heldText struct {
	mu    sync.Mutex
	text  string
	until time.Time
}

const (
	launcherTextFor = 15 * time.Second // a first opening loads the page
	launcherTextMax = 200              // characters, as the shell's own field
)

func (h *heldText) put(text string) {
	r := []rune(strings.TrimSpace(text))
	h.mu.Lock()
	defer h.mu.Unlock()
	h.text, h.until = string(r[:min(len(r), launcherTextMax)]), time.Now().Add(launcherTextFor)
}

func (h *heldText) take() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.text
	h.text = ""
	if time.Now().After(h.until) {
		return ""
	}
	return t
}

// LauncherURL is a fresh launch URL for the launcher page (PROTOCOL 23.4): a launcher session (lockable; it follows
// the Orbit window's unlock) with &launcher=1 in the fragment, like the pop-out's &pop=… (window.go).
func (s *Server) LauncherURL() string { return s.newLaunch(launch{launcher: true}) + "&launcher=1" }

// launcherGate: this PC only; any session (locked is fine). Without a live session (expired,
// or the launcher page outlived it) the request must still come from the dashboard origin and this OS user.
// Nothing else guards that case, so a platform that can't tell the user refuses (peerIsUser): another OS user
// must not be able to move this user's launcher or raise the Orbit window.
func (s *Server) launcherGate(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !onThisPC(r) {
			logf("launcher: %s %s refused: not from this PC", r.Method, r.URL.Path)
			writeErr(w, http.StatusForbidden, "only available on this PC")
			return
		}
		switch s.checkSession(r) {
		case sessionOK, sessionLocked:
		default:
			if !s.dashboardHost(r) || !s.sameOrigin(r) {
				logf("launcher: %s %s refused: not the dashboard's origin (host %q, origin %q)", r.Method, r.URL.Path, r.Host, r.Header.Get("Origin"))
				writeErr(w, http.StatusForbidden, "only available in the Orbithread window on this PC")
				return
			}
			if ok, err := s.peerIsUser(r); !ok {
				logf("launcher: loopback peer is not this OS user (%v)", err)
				writeErr(w, http.StatusForbidden, "only available in the Orbithread window on this PC")
				return
			}
		}
		h(w, r)
	})
}

// SheetIntent is the intent that opens a dashboard sheet ("" arg = none); validIntent checks it.
func SheetIntent(name, arg string) string {
	if arg == "" {
		return intentSheet + name
	}
	return intentSheet + name + ":" + arg
}

// validSheet: <name> or <name>:<arg> of a sheet intent; name is 1-24 lowercase letters, arg what a device id may be
// (ValidDeviceArg: 1-64 of [A-Za-z0-9-_.:]).
func validSheet(v string) bool {
	name, arg, hasArg := strings.Cut(v, ":")
	if name == "" || len(name) > 24 || strings.ContainsFunc(name, func(r rune) bool { return r < 'a' || r > 'z' }) {
		return false
	}
	return !hasArg || ValidDeviceArg(arg)
}

// appLauncher: POST /api/app/launcher (launcherGate) — the launcher page hides, sizes, holds or resets its window,
// or hands off to the Orbit window's palette.
func (s *Server) appLauncher(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Op   string `json:"op"`
		H    *int   `json:"h"`
		On   *bool  `json:"on"`
		Open bool   `json:"open"`
	}
	if !decode(w, r, &in) {
		return
	}
	switch {
	case in.Op == "hide":
		hideLauncher()
	case in.Op == "size" && in.H != nil && *in.H > 0 && *in.H <= 16384:
		sizeLauncher(*in.H)
	case in.Op == "size":
		writeErr(w, http.StatusBadRequest, "h must be a height in px")
		return
	case in.Op == "open", in.Op == "orbit":
		hideLauncher()
		s.Show(IntentPalette)
	case in.Op == "hold" && in.On != nil:
		holdLauncher(*in.On)
	case in.Op == "hold":
		writeErr(w, http.StatusBadRequest, "on must be true or false")
		return
	case in.Op == "reset":
		freeLauncher()
		if in.Open && !openLauncher(s.LauncherURL) { // as the hotkey: the Orbit window's palette without a launcher
			s.Show(IntentPalette)
		}
	default:
		writeErr(w, http.StatusBadRequest, `op must be "hide", "size", "open", "hold" or "reset"`)
		return
	}
	ok(w)
}
