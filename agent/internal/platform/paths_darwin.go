// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"path/filepath"
)

func Hostname() string {
	if n := computerName(); n != "" {
		return n
	}
	h, _ := os.Hostname()
	return h
}

// ConfigDir is ~/Library/Application Support/Orbit; DataDir (logs, web view data, shell state) is its "data" folder.
func ConfigDir() string {
	if d, ok := inSandbox("config"); ok {
		return d
	}
	return ensure(filepath.Join(home(), "Library", "Application Support", "Orbit"))
}
func DataDir() string {
	if d, ok := inSandbox("data"); ok {
		return d
	}
	return ensure(filepath.Join(home(), "Library", "Application Support", "Orbit", "data"))
}
func DownloadsDir() string {
	if d, ok := inSandbox("downloads"); ok {
		return d
	}
	return ensure(filepath.Join(home(), "Downloads", "Orbit"))
}
func DocumentsDir() string {
	if d, ok := inSandbox("documents"); ok {
		return d
	}
	return filepath.Join(home(), "Documents")
}

func home() string           { h, _ := os.UserHomeDir(); return h }
func ensure(p string) string { _ = os.MkdirAll(p, 0o700); return p }
