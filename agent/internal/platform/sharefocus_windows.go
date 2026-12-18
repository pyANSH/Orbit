// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetGUIThreadInfo = user32.NewProc("GetGUIThreadInfo")
	procGetParent        = user32.NewProc("GetParent")
)

// guiThreadInfo is GUITHREADINFO.
type guiThreadInfo struct {
	size                                               uint32
	flags                                              uint32
	active, focus, capture, menuOwner, moveSize, caret windows.HWND
	caretRect                                          [4]int32
}

// ShareFocusOnFiles reports whether the keyboard is on a list of files now: Explorer's file pane or its folder tree,
// the desktop's icons, the list of an Open or Save window. Not while a name is being typed there (the address bar,
// a file being renamed). A Mac's Command+Delete arriving from another PC is "to the bin" for the first and "delete
// back to the start of the line" everywhere else.
func ShareFocusOnFiles() bool {
	_, focus, _, ok := shareFocus()
	if !ok {
		return false
	}
	switch focus {
	case "DirectUIHWND", "SysListView32", "SysTreeView32":
		return true
	}
	return false
}

// ShareFocusOnFileList is narrower: the keyboard is on the files themselves (Explorer's file pane, the desktop's
// icons, the list of an Open or Save window), not on the folder tree or another pane. A Mac's Delete key alone
// arriving from another PC is Delete there, and Backspace everywhere else. what names the windows for the log
// ("" outside a file window).
func ShareFocusOnFileList() (on bool, what string) {
	fg, focus, parent, ok := shareFocus()
	if !ok {
		return false, ""
	}
	what = fg + " > " + parent + " > " + focus
	return parent == "SHELLDLL_DefView" && (focus == "DirectUIHWND" || focus == "SysListView32"), what
}

// shareFocus gives the window classes of the foreground window, the window with the keyboard in it and that one's
// parent; ok only in a window that lists files (Explorer, the desktop, an Open or Save window).
func shareFocus() (fg, focus, parent string, ok bool) {
	w := windows.GetForegroundWindow()
	if w == 0 {
		return "", "", "", false
	}
	fg = windowClass(uintptr(w))
	switch fg {
	case "CabinetWClass", "ExploreWClass", "Progman", "WorkerW", "#32770":
	default:
		return fg, "", "", false
	}
	tid, _ := windows.GetWindowThreadProcessId(w, nil)
	gi := guiThreadInfo{}
	gi.size = uint32(unsafe.Sizeof(gi))
	if r, _, _ := procGetGUIThreadInfo.Call(uintptr(tid), uintptr(unsafe.Pointer(&gi))); r == 0 || gi.focus == 0 {
		return fg, "", "", false
	}
	if p, _, _ := procGetParent.Call(uintptr(gi.focus)); p != 0 {
		parent = windowClass(p)
	}
	return fg, windowClass(uintptr(gi.focus)), parent, true
}
