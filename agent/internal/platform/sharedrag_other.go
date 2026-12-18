// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

type shareDragOS struct{}

// ShareDragSupported: holding files under another PC's mouse is Windows' for now.
func ShareDragSupported() bool { return false }

// ShareDragBegin: see ShareDragSupported.
func ShareDragBegin([]string) (*ShareDrag, error) { return nil, ErrUnsupported }

// ShareWindowAt: see ShareDragSupported.
func ShareWindowAt(x, y int) uintptr { return 0 }
