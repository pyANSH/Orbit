// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"slices"

	"orbit/internal/cocoa"
)

// Files on the pasteboard (PROTOCOL 20.7, 51.9): Finder's Copy puts file URLs on the general pasteboard, and a drag
// of files puts them on the drag pasteboard, which any app may read while the drag runs.

// pasteboardFiles returns the file URLs on pb as paths (call inside cocoa.Pool); nil when it holds none or carries a
// password manager's markers.
func pasteboardFiles(pb cocoa.ID) []string {
	for _, t := range cocoa.Items(cocoa.Send(pb, "types")) {
		if slices.Contains(sensitiveTypes, cocoa.GoString(t)) {
			return nil
		}
	}
	urls := cocoa.Send(pb, "readObjectsForClasses:options:", cocoa.Array(cocoa.Class("NSURL")), cocoa.ID(0))
	var out []string
	for _, u := range cocoa.Items(urls) {
		if !cocoa.Get[bool](u, "isFileURL") { // a copied web link is a URL too
			continue
		}
		if f := cocoa.Send(u, "filePathURL"); f != 0 { // Finder copies file reference URLs (file:///.file/id=…)
			u = f
		}
		if p := cocoa.GoString(cocoa.Send(u, "path")); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ClipboardFiles returns the files and folders on the clipboard (Finder's Copy); nil when it holds none.
func ClipboardFiles() (out []string, err error) {
	cocoa.Pool(func() {
		pb, _ := pasteboard()
		if pb == 0 {
			err = errNoPasteboard
			return
		}
		out = pasteboardFiles(pb)
	})
	return out, err
}

// setPasteboardFiles replaces pb with paths as file URLs (call inside cocoa.Pool).
func setPasteboardFiles(pb cocoa.ID, paths []string) error {
	urls := make([]cocoa.ID, 0, len(paths))
	for _, p := range paths {
		if u := cocoa.FileURL(p); u != 0 {
			urls = append(urls, u)
		}
	}
	if len(urls) == 0 {
		return errors.New("no files")
	}
	cocoa.Send(pb, "clearContents")
	if !cocoa.Get[bool](pb, "writeObjects:", cocoa.Array(urls...)) {
		return errors.New("clipboard: the pasteboard refused the files")
	}
	return nil
}

// SetClipboardFiles replaces the clipboard with paths as a Finder Copy, so Command+V in Finder, on the desktop and in
// mail and chat apps pastes the files.
func SetClipboardFiles(paths []string) (err error) {
	cocoa.Pool(func() {
		pb, _ := pasteboard()
		if pb == 0 {
			err = errNoPasteboard
			return
		}
		err = setPasteboardFiles(pb, paths)
	})
	return err
}

// dragPasteboard is the pasteboard a drag carries its items on (call inside cocoa.Pool).
func dragPasteboard() cocoa.ID {
	cocoa.Load("AppKit")
	cls := cocoa.Class("NSPasteboard")
	if cls == 0 {
		return 0
	}
	name := cocoa.StringConst("AppKit", "NSPasteboardNameDrag")
	if name == 0 {
		name = cocoa.String("Apple CFPasteboard drag")
	}
	return cocoa.Send(cls, "pasteboardWithName:", name)
}

// DragSeq is the drag pasteboard's change counter: it moves when a drag starts (-1 without a pasteboard). The
// pasteboard keeps the last drag's items after it ended, so only a change says a new one began.
func DragSeq() (n int) {
	n = -1
	cocoa.Pool(func() {
		if pb := dragPasteboard(); pb != 0 {
			n = cocoa.Get[int](pb, "changeCount")
		}
	})
	return n
}

// DragFiles returns the files and folders of the drag pasteboard: what is being dragged now, or was last.
func DragFiles() (out []string) {
	cocoa.Pool(func() {
		if pb := dragPasteboard(); pb != 0 {
			out = pasteboardFiles(pb)
		}
	})
	return out
}

// ShareDragCancel ends the drag under way here as Esc does: the dragged things go back where they were. Posted like
// the Lock Screen shortcut (it needs the Accessibility access the shared mouse has anyway); Orbit's own event tap
// lets its own keys through.
func ShareDragCancel() {
	loadLockFns()
	if !lockFns.haveEvents {
		return
	}
	const keyEscape, hidTap = 53, 0 // kVK_Escape, kCGHIDEventTap
	for _, down := range []bool{true, false} {
		ev := lockFns.keyEvent(0, keyEscape, down)
		if ev == 0 {
			return
		}
		lockFns.setFlags(ev, 0) // whatever modifier is held isn't part of it
		lockFns.postEvent(hidTap, ev)
		lockFns.cfRelease(ev)
	}
}
