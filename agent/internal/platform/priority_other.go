// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

// SetAbovePriority: only Windows needs it (a Mac's audio and input threads already run with their own priority).
func SetAbovePriority(on bool) error { return ErrUnsupported }
