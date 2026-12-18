// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import "golang.org/x/sys/windows"

// FileHidden: Explorer doesn't show path (its hidden attribute).
func FileHidden(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	a, err := windows.GetFileAttributes(p)
	return err == nil && a&windows.FILE_ATTRIBUTE_HIDDEN != 0
}

// SetFileHidden hides path in Explorer (its hidden attribute).
func SetFileHidden(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	a, err := windows.GetFileAttributes(p)
	if err != nil {
		return err
	}
	return windows.SetFileAttributes(p, a|windows.FILE_ATTRIBUTE_HIDDEN)
}
