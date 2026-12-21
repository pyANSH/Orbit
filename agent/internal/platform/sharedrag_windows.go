// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Files another PC's mouse brought along, dragged here (PROTOCOL 51.9). Windows only starts a drag from a window
// whose own button press began it, so:
//
//  1. ShareDragBegin puts a small window nobody sees (alpha 1 of 255: still hit-tested) under the pointer, on a
//     thread of its own with OLE, and builds the shell's own data object for the files (SHCreateDataObject: the same
//     one Explorer drags, so every program that takes files from Explorer takes these).
//  2. The caller presses the left button (the injected input of the PC whose mouse it is). The press lands on that
//     window, which steps aside and calls SHDoDragDrop: from here Windows runs the drag, with its drag image,
//     drop highlights and the copy cursor, following the injected movement, until the button comes up (a drop) or
//     Esc (nothing).
//  3. After a drop the thread keeps answering for a while: the program that took the files may still read the
//     list from the data object on a thread of its own.
//
// Only a copy is offered: the files are this PC's staged copies, and the originals are on the other PC.

const (
	shareDragClassName = "OrbitShareDrag"
	shareDragHalf      = 24    // the window reaches this far round the pointer
	shareDragArm       = 3000  // ms the window waits for the button
	shareDragLinger    = 20000 // ms the thread answers after a drop
	idShareDragArm     = 1
	idShareDragLinger  = 2
	dropEffectCopy     = 1
	dragDropSDrop      = 0x00040100
	gaRootWindow       = 2
)

var (
	sdShell32              = windows.NewLazySystemDLL("shell32.dll")
	procSHCreateDataObject = sdShell32.NewProc("SHCreateDataObject")
	procSHDoDragDrop       = sdShell32.NewProc("SHDoDragDrop")
	procILFindLastID       = sdShell32.NewProc("ILFindLastID")
	procWindowFromPointSD  = user32.NewProc("WindowFromPoint")

	iidIDataObject = windows.GUID{Data1: 0x0000010e, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}

	shareDragBusy atomic.Bool               // one at a time: there is one pointer
	shareDragCur  atomic.Pointer[ShareDrag] // the one waiting for its button (read by the window procedure)
)

type shareDragOS struct {
	hwnd    uintptr
	pdo     unsafe.Pointer // IDataObject
	started bool           // the window procedure's
	once    sync.Once
}

// ShareDragSupported: this PC can hold files under another PC's mouse.
func ShareDragSupported() bool {
	return procSHCreateDataObject.Find() == nil && procSHDoDragDrop.Find() == nil
}

// ShareWindowAt is the top-level window at desktop point (x, y); 0 when there is none.
func ShareWindowAt(x, y int) uintptr {
	h, _, _ := procWindowFromPointSD.Call(uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32)
	if h == 0 {
		return 0
	}
	if root, _, _ := procGetAncestor.Call(h, gaRootWindow); root != 0 {
		return root
	}
	return h
}

// ShareDragBegin gets paths (files and folders in one folder) ready to be dragged from where the pointer is. When
// Armed is closed, a press of the left button there starts the drag; without one within 3 s it gives up.
func ShareDragBegin(paths []string) (*ShareDrag, error) {
	if len(paths) == 0 {
		return nil, errors.New("no files")
	}
	if !ShareDragSupported() {
		return nil, ErrUnsupported
	}
	if !shareDragBusy.CompareAndSwap(false, true) {
		return nil, errors.New("another drag is under way")
	}
	d := &ShareDrag{Armed: make(chan struct{}), Done: make(chan struct{})}
	go d.run(paths)
	return d, nil
}

// finish: the drag ended (or never began): the next one may start.
func (d *ShareDrag) finish() {
	d.once.Do(func() {
		shareDragCur.CompareAndSwap(d, nil)
		shareDragBusy.Store(false)
		close(d.Done)
	})
}

var shareDragClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	wc := wndClassEx{WndProc: windows.NewCallback(shareDragProc), Instance: moduleHandle(), Cursor: windows.Handle(cursor),
		ClassName: wstr(shareDragClassName)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return e
	}
	return nil
})

func (d *ShareDrag) run(paths []string) {
	runtime.LockOSThread() // never unlocked: the thread ends with this goroutine, and OLE's state with it
	defer d.finish()
	if hr, _, _ := procOleInitialize.Call(0); int32(hr) < 0 {
		d.Err = fmt.Errorf("OleInitialize: %#x", uint32(hr))
		return
	}
	defer procOleUninitialize.Call()
	if err := shareDragClass(); err != nil {
		d.Err = fmt.Errorf("RegisterClassEx: %w", err)
		return
	}
	// The shell's data object: the folder the files lie in, and each of them as its child.
	dir, _, _ := procILCreateFromPathW.Call(uintptr(unsafe.Pointer(wstr(filepath.Dir(paths[0])))))
	if dir == 0 {
		d.Err = errors.New("the staging folder is gone")
		return
	}
	defer procILFree.Call(dir)
	var kids []uintptr
	for _, p := range paths {
		full, _, _ := procILCreateFromPathW.Call(uintptr(unsafe.Pointer(wstr(p))))
		if full == 0 {
			continue
		}
		defer procILFree.Call(full)
		if last, _, _ := procILFindLastID.Call(full); last != 0 {
			kids = append(kids, last)
		}
	}
	if len(kids) == 0 {
		d.Err = errors.New("none of the files is there")
		return
	}
	var pdo unsafe.Pointer
	hr, _, _ := procSHCreateDataObject.Call(dir, uintptr(len(kids)), uintptr(unsafe.Pointer(&kids[0])), 0,
		uintptr(unsafe.Pointer(&iidIDataObject)), uintptr(unsafe.Pointer(&pdo)))
	runtime.KeepAlive(kids)
	if int32(hr) < 0 || pdo == nil {
		d.Err = fmt.Errorf("SHCreateDataObject: %#x", uint32(hr))
		return
	}
	defer comCall(pdo, 2) // IUnknown::Release

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	// (the corner is negative left of or above the main display: uintptr keeps the sign's bits)
	hwnd, _, e := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered,
		uintptr(unsafe.Pointer(wstr(shareDragClassName))), uintptr(unsafe.Pointer(wstr("Orbithread: files from another PC"))), wsPopup,
		uintptr(pt.X-shareDragHalf), uintptr(pt.Y-shareDragHalf), 2*shareDragHalf, 2*shareDragHalf, 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		d.Err = fmt.Errorf("CreateWindowEx: %w", e)
		return
	}
	defer procDestroyWindow.Call(hwnd)
	procSetLayeredWindowAttributes.Call(hwnd, 0, 1, lwaAlpha)
	d.hwnd, d.pdo = hwnd, pdo
	shareDragCur.Store(d)
	procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpShowWindow)
	procSetTimer.Call(hwnd, idShareDragArm, shareDragArm, 0)
	close(d.Armed)
	messageLoop()
}

// shareDragProc is the window procedure of every drag's window, each on its drag's own thread.
func shareDragProc(hwnd, msg, wp, lp uintptr) uintptr {
	d := shareDragCur.Load()
	mine := d != nil && d.hwnd == hwnd
	switch uint32(msg) {
	case wmMouseActivate:
		return maNoActivate
	case wmLButtonDown:
		if !mine || d.started {
			return 0
		}
		d.started = true
		procKillTimer.Call(hwnd, idShareDragArm)
		away := int32(-32000) // out from under the pointer: what lies below is the drop target now
		procSetWindowPos.Call(hwnd, 0, uintptr(away), uintptr(away), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
		var effect uint32
		hr, _, _ := procSHDoDragDrop.Call(0, uintptr(d.pdo), 0, dropEffectCopy, uintptr(unsafe.Pointer(&effect)))
		if int32(hr) < 0 {
			d.Err = fmt.Errorf("SHDoDragDrop: %#x", uint32(hr))
		}
		d.Dropped = uint32(hr) == dragDropSDrop && effect != 0
		dropped := d.Dropped
		d.finish()
		if dropped {
			procSetTimer.Call(hwnd, idShareDragLinger, shareDragLinger, 0)
		} else {
			procPostQuitMessage.Call(0)
		}
		return 0
	case wmTimer:
		switch {
		case wp == idShareDragLinger:
			procPostQuitMessage.Call(0)
		case wp == idShareDragArm && mine && !d.started:
			d.Err = errors.New("no button was pressed on the files")
			procPostQuitMessage.Call(0)
		}
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}
