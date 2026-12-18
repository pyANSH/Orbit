// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/cocoa"
)

// Files dragged on another PC came back with this Mac's mouse (PROTOCOL 51.9, the way back), and the button that
// drags them is still held here. AppKit only starts a drag from a view its own mouse press went to, so:
//
//  1. ShareDragHere puts a panel nobody sees (2% black: still hit-tested) round the pointer, waits until the window
//     server knows it, and posts a press of the left button there. The person's button is already down, so the press only starts the drag: it comes up
//     when their button does.
//  2. The panel's view starts a drag session with the files (as Finder drags them: file URLs) at that press and
//     steps aside. From here macOS runs the drag, with its image and the copy badge, following the hand, until the
//     button comes up over Finder, the desktop or a program (a drop), or Esc.
//  3. The panel stays until a little after the button came up (the session's source), then goes.
//
// Only a copy is offered: the files are this Mac's staged copies, and the originals are on the other PC.

const (
	// The panel reaches this far round the pointer, points. Big: the window server takes a new window in only after
	// some milliseconds, and the hand that drags moves on meanwhile.
	shareHereHalf = 400.0
	// A press posted sooner than this after the panel came up falls through to what lies below (measured on
	// macOS 27: always at 0 ms, sometimes at 10 ms, never from 20 ms on).
	shareHereSettle = 80 * time.Millisecond
	shareHereArm    = 1500 * time.Millisecond // the posted press has this long to reach the panel
	shareHereKeep   = 3 * time.Second         // the panel stays this long after the button came up
)

// shareHereHeld: the left button is physically held (a test has no hand).
var shareHereHeld = func() bool { return ms.buttonState(hidSystemState, 0) }

var shareHere struct {
	busy    atomic.Bool
	mu      sync.Mutex
	paths   []string
	started chan struct{} // closed when the drag session began
	began   bool
	why     string // the press reached the panel, and why no drag began
}

var shareHereClasses = sync.OnceFunc(func() {
	cocoa.Load("AppKit")
	cocoa.Define("OrbitShareDragView", "NSView", []string{"NSDraggingSource"},
		cocoa.Method{Sel: "acceptsFirstMouse:", Fn: func(self ID, _ cocoa.SEL, ev ID) bool { return true }},
		cocoa.Method{Sel: "mouseDown:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
			defer cocoa.Recover("share drag press")
			shareHereStart(self, ev)
		}},
		cocoa.Method{Sel: "mouseDragged:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
			defer cocoa.Recover("share drag move")
			shareHereStart(self, ev)
		}},
		cocoa.Method{Sel: "draggingSession:sourceOperationMaskForDraggingContext:", Fn: func(self ID, _ cocoa.SEL, s ID, ctx int) uint64 {
			return 1 // NSDragOperationCopy
		}},
		cocoa.Method{Sel: "ignoreModifierKeysForDraggingSession:", Fn: func(self ID, _ cocoa.SEL, s ID) bool { return true }},
	)
})

// shareHereStart begins the drag session at ev, once (main thread).
func shareHereStart(view, ev ID) {
	shareHere.mu.Lock()
	defer shareHere.mu.Unlock()
	if shareHere.began || shareHere.started == nil {
		return
	}
	loc := cocoa.Get[cocoa.Point](view, "convertPoint:fromView:", cocoa.Get[cocoa.Point](ev, "locationInWindow"), ID(0))
	ws := cocoa.Send(cocoa.Class("NSWorkspace"), "sharedWorkspace")
	items := make([]ID, 0, len(shareHere.paths))
	for i, p := range shareHere.paths {
		url := cocoa.Send(cocoa.Class("NSURL"), "fileURLWithPath:", cocoa.String(p))
		if url == 0 {
			continue
		}
		item := cocoa.Send(cocoa.Send(cocoa.Send(cocoa.Class("NSDraggingItem"), "alloc"), "initWithPasteboardWriter:", url), "autorelease")
		off := float64(min(i, 4) * 6)
		frame := cocoa.Rect{X: loc.X - 32 + off, Y: loc.Y - 32 - off, W: 64, H: 64}
		cocoa.Send(item, "setDraggingFrame:contents:", frame, cocoa.Send(ws, "iconForFile:", cocoa.String(p)))
		items = append(items, item)
	}
	if len(items) == 0 {
		shareHere.why = "none of the files could be made into something to drag"
		return
	}
	session := cocoa.Send(view, "beginDraggingSessionWithItems:event:source:", cocoa.Array(items...), ev, view)
	if session == 0 {
		shareHere.why = "macOS began no drag at the press"
		return
	}
	cocoa.Send(session, "setAnimatesToStartingPositionsOnCancelOrFail:", false)
	if w := cocoa.Send(view, "window"); w != 0 { // out of the way: what lies below is the drop target now
		cocoa.Send(w, "setIgnoresMouseEvents:", true)
		cocoa.Send(w, "setAlphaValue:", 0.0)
	}
	shareHere.began = true
	close(shareHere.started)
}

// ShareDragHere starts a drag of paths (files and folders) under this Mac's pointer, while the left button is held:
// it comes up as a drop wherever the person lets go. An error when the button already came up, or the drag couldn't
// begin (the caller puts the files on the clipboard).
func ShareDragHere(paths []string) error {
	if len(paths) == 0 {
		return errors.New("no files")
	}
	if err := loadShare(); err != nil {
		return err
	}
	if !shareHereHeld() {
		return errors.New("the button came up before the files arrived")
	}
	if !shareHere.busy.CompareAndSwap(false, true) {
		return errors.New("another drag is under way")
	}
	started := make(chan struct{})
	shareHere.mu.Lock()
	shareHere.paths, shareHere.started, shareHere.began, shareHere.why = paths, started, false, ""
	shareHere.mu.Unlock()

	var panel ID
	cocoa.Main(func() {
		shareHereClasses()
		at := cocoa.Get[cocoa.Point](cocoa.Class("NSEvent"), "mouseLocation")
		rect := cocoa.Rect{X: at.X - shareHereHalf, Y: at.Y - shareHereHalf, W: 2 * shareHereHalf, H: 2 * shareHereHalf}
		const borderless, nonactivating, buffered = 0, 1 << 7, 2
		panel = cocoa.Send(cocoa.Send(cocoa.Class("NSPanel"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
			rect, uint64(borderless|nonactivating), uint64(buffered), false)
		if panel == 0 {
			return
		}
		cocoa.Send(panel, "setReleasedWhenClosed:", false)
		cocoa.Send(panel, "setHidesOnDeactivate:", false)
		cocoa.Send(panel, "setOpaque:", false)
		cocoa.Send(panel, "setHasShadow:", false)
		cocoa.Send(panel, "setBackgroundColor:", cocoa.Send(cocoa.Class("NSColor"), "colorWithWhite:alpha:", 0.0, 0.02))
		cocoa.Send(panel, "setLevel:", int64(1000)) // NSScreenSaverWindowLevel: above every app's windows
		// every Space, beside full-screen apps, and not part of Exposé
		cocoa.Send(panel, "setCollectionBehavior:", uint64(1|16|256))
		view := cocoa.Send(cocoa.Send(cocoa.Class("OrbitShareDragView"), "alloc"), "initWithFrame:",
			cocoa.Rect{W: 2 * shareHereHalf, H: 2 * shareHereHalf})
		cocoa.Send(panel, "setContentView:", view)
		cocoa.Release(view)
		cocoa.Send(panel, "orderFrontRegardless")
	})
	done := func() {
		if panel != 0 {
			cocoa.Async(func() {
				cocoa.Send(panel, "orderOut:", ID(0))
				cocoa.Send(panel, "close")
				cocoa.Release(panel)
			})
		}
		shareHere.mu.Lock()
		shareHere.paths, shareHere.started = nil, nil
		shareHere.mu.Unlock()
		shareHere.busy.Store(false)
	}
	if panel == 0 {
		done()
		return errors.New("the files' panel couldn't be made")
	}

	// The press that starts the drag, where the pointer is by then (over the panel).
	time.Sleep(shareHereSettle)
	if !shareHereHeld() {
		done()
		return errors.New("the button came up before the files arrived")
	}
	if p, ok := pointerLocation(); ok {
		if ev := cg.mouseEv(0, evLeftDown, p, 0); ev != 0 {
			cg.setInt(ev, fieldClickState, 1)
			cg.post(0, ev) // kCGHIDEventTap
			cg.cfRelease(ev)
		}
	}
	select {
	case <-started:
	case <-time.After(shareHereArm):
		shareHere.mu.Lock()
		why := shareHere.why
		shareHere.mu.Unlock()
		done()
		if why != "" {
			return errors.New(why)
		}
		return errors.New("the press didn't reach the files' panel")
	}
	go func() {
		for end := time.Now().Add(30 * time.Minute); shareHereHeld() && time.Now().Before(end); {
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep(shareHereKeep)
		done()
	}()
	return nil
}
