// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

// ShareStrayModifiers: only Windows is asked (sharestray_windows.go).
func ShareStrayModifiers(held []Key) (stray []Key, release []InputEvent) { return nil, nil }
