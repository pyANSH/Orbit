// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

func bootTime() (time.Time, bool) {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(tv.Sec, 0), true
}

// keepAliveLabel is the launch agent that starts Orbit again (keepalive.go). It is apart from the login agent
// (dev.orbit.mac: "--background" at login, which always starts Orbit and forgets a Quit).
const keepAliveLabel = bundleID + ".keepalive"

func keepAlivePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", keepAliveLabel+".plist")
}

// keepAliveAgent: every 60 s "Orbit --keepalive" (launchd doesn't start it again while the Orbit it started runs).
func keepAliveAgent(exe string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + keepAliveLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(exe) + `</string>
		<string>--keepalive</string>
	</array>
	<key>AssociatedBundleIdentifiers</key>
	<string>` + bundleID + `</string>
	<key>StartInterval</key>
	<integer>60</integer>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`
}

func launchctl(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %w: %s", args[0], err, bytes.TrimSpace(out))
	}
	return nil
}

// setKeepAlive adds or removes the agent. Off, it is disabled rather than taken out of launchd: that would end the
// Orbit it started, which may be this one.
func setKeepAlive(on bool) error {
	p, domain := keepAlivePath(), fmt.Sprintf("gui/%d", os.Getuid())
	if !on {
		launchctl("disable", domain+"/"+keepAliveLabel)
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	exe := InstalledExe()
	if !exists(exe) {
		if self, err := os.Executable(); err == nil {
			exe = self
		}
	}
	want := keepAliveAgent(exe)
	if have, err := os.ReadFile(p); err != nil || string(have) != want {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(want), 0o644); err != nil {
			return err
		}
	}
	launchctl("enable", domain+"/"+keepAliveLabel)
	if launchctl("print", domain+"/"+keepAliveLabel) == nil {
		return nil // loaded already (a changed file is read at the next login)
	}
	return launchctl("bootstrap", domain, p)
}

// RefreshKeepAlive makes the agent match the login switch (an Orbit from before it had one gets it).
func RefreshKeepAlive() error { return setKeepAlive(Autostart()) }
