// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// How long the user hasn't touched this computer: GNOME's Mutter idle monitor, then the freedesktop ScreenSaver
// (KDE and others), then xprintidle on X11, then logind's session IdleHint. 0 (present) when nothing knows.

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

var idleSrc struct {
	sync.Mutex
	src   string // the source that answered last ("" = try them all)
	known bool   // and it said how long (logind with no IdleHint doesn't)
}

var idleRead = idleFrom // swapped in tests

// UserIdle is the time since the last keyboard or mouse input.
func UserIdle() time.Duration {
	idleSrc.Lock()
	defer idleSrc.Unlock()
	order := []string{"mutter", "screensaver", "xprintidle", "logind"}
	if idleSrc.src != "" {
		order = append([]string{idleSrc.src}, order...)
	}
	for _, s := range order {
		if d, ok := idleRead(s); ok {
			// logind's unset IdleHint only says that nobody set it, not that there was input just now
			idleSrc.src, idleSrc.known = s, s != "logind" || d > 0
			return d
		}
	}
	idleSrc.src, idleSrc.known = "", false
	return 0
}

// IdleKnown: the last UserIdle came from a source that knows (false on a server without a desktop, and on a desktop
// that only has logind and never sets its IdleHint).
func IdleKnown() bool {
	idleSrc.Lock()
	defer idleSrc.Unlock()
	return idleSrc.known
}

func idleFrom(src string) (time.Duration, bool) {
	switch src {
	case "mutter":
		conn, err := sessionBus()
		if err != nil {
			return 0, false
		}
		var ms uint64
		if dbusCall(conn, "org.gnome.Mutter.IdleMonitor", "/org/gnome/Mutter/IdleMonitor/Core",
			"org.gnome.Mutter.IdleMonitor.GetIdletime", []any{&ms}) != nil {
			return 0, false
		}
		return time.Duration(ms) * time.Millisecond, true
	case "screensaver":
		conn, err := sessionBus()
		if err != nil || !dbusHasOwner(conn, "org.freedesktop.ScreenSaver") {
			return 0, false
		}
		var sec uint32
		if dbusCall(conn, "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver",
			"org.freedesktop.ScreenSaver.GetSessionIdleTime", []any{&sec}) != nil {
			return 0, false
		}
		return time.Duration(sec) * time.Second, true
	case "xprintidle":
		if sessionKind() != SessionX11 || !have("xprintidle") {
			return 0, false
		}
		out, err := tool(2*time.Second, "xprintidle")
		if err != nil {
			return 0, false
		}
		ms, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
		if err != nil || ms < 0 || ms > math.MaxInt64/int64(time.Millisecond) {
			return 0, false
		}
		return time.Duration(ms) * time.Millisecond, true
	case "logind":
		v, err := sessionProp("IdleHint")
		if err != nil {
			return 0, false
		}
		if !vBool(v) {
			return 0, true
		}
		since, err := sessionProp("IdleSinceHint") // µs since the epoch
		if err != nil {
			return 0, false
		}
		us := vInt64(since)
		if us <= 0 {
			return 0, false
		}
		return max(time.Since(time.UnixMicro(us)), 0), true
	}
	return 0, false
}
