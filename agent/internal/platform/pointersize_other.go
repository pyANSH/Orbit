// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

// SetPointerSize: only Windows' pointer is resized (macOS and Linux keep their own).
func SetPointerSize(int) error { return nil }

// ResetPointerSize: nothing was changed.
func ResetPointerSize() error { return nil }
