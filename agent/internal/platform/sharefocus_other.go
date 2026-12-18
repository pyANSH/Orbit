// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

// ShareFocusOnFiles: only Windows tells a list of files from text (sharefocus_windows.go).
func ShareFocusOnFiles() bool { return false }

// ShareFocusOnFileList: the same, for the files themselves.
func ShareFocusOnFileList() (on bool, what string) { return false, "" }
