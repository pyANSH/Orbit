// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package platform

// DragSeq: reading what is being dragged here is a Mac's for now.
func DragSeq() int { return -1 }

// DragFiles: see DragSeq.
func DragFiles() []string { return nil }

// ShareDragCancel: see DragSeq.
func ShareDragCancel() {}

// ShareDragHere: starting a drag of files under this PC's own pointer is a Mac's for now.
func ShareDragHere(paths []string) error { return ErrUnsupported }
