// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// Dragged files cross with the shared mouse (PROTOCOL 51.9).
//
//	DragSeq() int                 // the PC the mouse leaves (a Mac): the drag pasteboard's change counter
//	DragFiles() []string          // … and the files it carries
//	ShareDragCancel()             // … the drag ends here, as if Esc was pressed: the files stay where they were
//	ShareDragSupported() bool     // the PC the mouse arrives on (Windows): it can hold files under the mouse
//	ShareDragBegin(paths) (*ShareDrag, error)
//	ShareWindowAt(x, y int) uintptr // the top-level window at a desktop point (0: unknown)

// ShareDrag is files waiting under the pointer for the left button to go down, then dragged until it comes up
// (Windows: a real drag and drop, so the program under the pointer takes them as it takes any dragged files).
type ShareDrag struct {
	// Armed is closed once a press of the left button where the pointer is starts the drag; Done once the drag
	// ended or never began. Dropped and Err are read after Done.
	Armed, Done chan struct{}
	Dropped     bool // a program took the files
	Err         error

	shareDragOS
}

// ShareDropProbe looks for a drag of files under the pointer, so they can go along with the mouse to the PC it
// belongs to (Windows: ShareDropProbeAt). Files gets their paths once; Done is closed when it stopped looking.
type ShareDropProbe struct {
	Files chan []string
	Done  chan struct{}

	shareDropOS
}
