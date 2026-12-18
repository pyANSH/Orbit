// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const ufHidden = 0x8000 // UF_HIDDEN: Finder doesn't show the file

// FileHidden: Finder doesn't show path (a dot file, or the hidden flag).
func FileHidden(path string) bool {
	if strings.HasPrefix(filepath.Base(path), ".") {
		return true
	}
	var st unix.Stat_t
	return unix.Lstat(path, &st) == nil && st.Flags&ufHidden != 0
}

// SetFileHidden hides path in Finder (its hidden flag).
func SetFileHidden(path string) error {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return err
	}
	return unix.Chflags(path, int(st.Flags|ufHidden))
}
