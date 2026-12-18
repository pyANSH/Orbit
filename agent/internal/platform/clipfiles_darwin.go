// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"slices"

	"orbit/internal/cocoa"
)

// Files and folders on the clipboard for screen sessions (PROTOCOL 20.7): Finder's Copy puts file URLs
// (public.file-url) on the general pasteboard, and a paste in Finder, Mail or a chat app takes them from there.

// ClipboardFiles returns the files and folders on the clipboard (Finder's Copy); nil when it holds none. Private
// clips (a password manager's markers, sensitiveTypes) are never read.
func ClipboardFiles() (paths []string, err error) {
	cocoa.Pool(func() {
		pb, _ := pasteboard()
		if pb == 0 {
			err = errNoPasteboard
			return
		}
		for _, t := range cocoa.Items(cocoa.Send(pb, "types")) {
			if slices.Contains(sensitiveTypes, cocoa.GoString(t)) {
				return
			}
		}
		key := cocoa.StringConst("AppKit", "NSPasteboardURLReadingFileURLsOnlyKey")
		if key == 0 {
			key = cocoa.String("NSPasteboardURLReadingFileURLsOnlyKey")
		}
		opts := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObject:forKey:",
			cocoa.Send(cocoa.Class("NSNumber"), "numberWithBool:", true), key)
		urls := cocoa.Send(pb, "readObjectsForClasses:options:", cocoa.Array(cocoa.Class("NSURL")), opts)
		for _, u := range cocoa.Items(urls) {
			if !cocoa.Get[bool](u, "isFileURL") {
				continue
			}
			if p := cocoa.GoString(cocoa.Send(u, "path")); p != "" {
				paths = append(paths, p)
			}
		}
	})
	return paths, err
}

// SetClipboardFiles replaces the clipboard with paths as Finder's Copy does (one file URL per item), so ⌘V in
// Finder, on the desktop, in Mail and chat apps pastes the files.
func SetClipboardFiles(paths []string) (err error) {
	if len(paths) == 0 {
		return errors.New("no files")
	}
	cocoa.Pool(func() {
		pb, _ := pasteboard()
		if pb == 0 {
			err = errNoPasteboard
			return
		}
		urls := make([]cocoa.ID, 0, len(paths))
		for _, p := range paths {
			if u := cocoa.FileURL(p); u != 0 {
				urls = append(urls, u)
			}
		}
		if len(urls) == 0 {
			err = errors.New("clipboard: no usable file paths")
			return
		}
		cocoa.Send(pb, "clearContents")
		if !cocoa.Get[bool](pb, "writeObjects:", cocoa.Array(urls...)) {
			err = errors.New("clipboard: the pasteboard refused the files")
		}
	})
	return err
}
