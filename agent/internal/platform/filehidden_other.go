// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin && !windows

package platform

import (
	"path/filepath"
	"strings"
)

// FileHidden: a dot file.
func FileHidden(path string) bool { return strings.HasPrefix(filepath.Base(path), ".") }

// SetFileHidden: only a dot in front of the name hides a file here.
func SetFileHidden(path string) error { return nil }
