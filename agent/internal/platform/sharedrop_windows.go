// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Files dragged here go to the PC whose mouse this is (PROTOCOL 51.9, the way back). Windows keeps what a drag
// carries inside the drag: only a drop target it passes over is shown it. So when that PC's mouse holds the left
// button at the side of the screen, ShareDropProbeAt puts a small window nobody sees (alpha 1 of 255: still
// hit-tested) under the pointer, as a drop target of its own. A drag of files entering it hands over its paths
// (CF_HDROP, as Explorer and the desktop drag them), and the window goes away at once, so a drop here still lands
// on what lies below. Without a drag of files it goes away after shareDropWait.

const (
	shareDropClassName = "OrbitShareDrop"
	shareDropHalf      = 24   // the window reaches this far round the pointer
	shareDropWait      = 1500 // ms it waits for a drag to enter
	idShareDropWait    = 1
)

var (
	shareDropCur  atomic.Pointer[ShareDropProbe] // the one window there is (read by its procedures)
	shareDropBusy atomic.Bool
)

type shareDropOS struct {
	hwnd atomic.Uintptr
}

// ShareDropProbeAt starts looking for a drag of files under desktop point (x, y). Files gets their paths once; Done
// is closed when the window is gone (files found, the wait ran out, or Close).
func ShareDropProbeAt(x, y int) (*ShareDropProbe, error) {
	if procRegisterDragDrop.Find() != nil || procDragQueryFileW.Find() != nil {
		return nil, ErrUnsupported
	}
	if !shareDropBusy.CompareAndSwap(false, true) {
		return nil, errors.New("already looking")
	}
	p := &ShareDropProbe{Files: make(chan []string, 1), Done: make(chan struct{})}
	ready := make(chan error, 1)
	go p.run(x, y, ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return p, nil
}

// Close takes the window away now.
func (p *ShareDropProbe) Close() {
	if h := p.hwnd.Load(); h != 0 {
		procPostMessageW.Call(h, wmClose, 0, 0)
	}
}

var shareDropClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	wc := wndClassEx{WndProc: windows.NewCallback(shareDropProc), Instance: moduleHandle(), Cursor: windows.Handle(cursor),
		ClassName: wstr(shareDropClassName)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return e
	}
	return nil
})

// shareDropTarget is the IDropTarget of every probe window (made once: callbacks are a limited resource). It lives
// as long as the process.
var shareDropTarget = sync.OnceValue(func() *dropTargetObj {
	vt := &[7]uintptr{
		windows.NewCallback(func(this uintptr, riid *windows.GUID, out *uintptr) uintptr { // QueryInterface
			if out == nil {
				return 0x80004003 // E_POINTER
			}
			if *riid == iidIUnknown || *riid == iidIDropTarget {
				*out = this
				return 0
			}
			*out = 0
			return 0x80004002 // E_NOINTERFACE
		}),
		windows.NewCallback(func(this uintptr) uintptr { return 2 }), // AddRef
		windows.NewCallback(func(this uintptr) uintptr { return 1 }), // Release
		windows.NewCallback(func(this, obj, keys, pt, effect uintptr) uintptr { // DragEnter
			setEffect(effect, dropEffNone)
			p := shareDropCur.Load()
			if p == nil {
				return 0
			}
			if paths, _ := dataFiles(obj, true); len(paths) > 0 {
				select {
				case p.Files <- paths:
				default:
				}
				setEffect(effect, dropEffCopy)
				p.Close() // out of the way: a drop here lands on what lies below
			}
			return 0
		}),
		windows.NewCallback(func(this, keys, pt, effect uintptr) uintptr { // DragOver
			setEffect(effect, dropEffCopy)
			return 0
		}),
		windows.NewCallback(func(this uintptr) uintptr { return 0 }), // DragLeave
		windows.NewCallback(func(this, obj, keys, pt, effect uintptr) uintptr { // Drop: nothing is taken here
			setEffect(effect, dropEffNone)
			return 0
		}),
	}
	return &dropTargetObj{vtbl: vt}
})

func (p *ShareDropProbe) run(x, y int, ready chan<- error) {
	runtime.LockOSThread() // never unlocked: the thread ends with this goroutine, and OLE's state with it
	defer func() {
		shareDropCur.CompareAndSwap(p, nil)
		shareDropBusy.Store(false)
		close(p.Done)
	}()
	fail := func(err error) { ready <- err }
	if hr, _, _ := procOleInitialize.Call(0); int32(hr) < 0 {
		fail(fmt.Errorf("OleInitialize: %#x", uint32(hr)))
		return
	}
	defer procOleUninitialize.Call()
	if err := shareDropClass(); err != nil {
		fail(fmt.Errorf("RegisterClassEx: %w", err))
		return
	}
	// (the corner is negative left of or above the main display: uintptr keeps the sign's bits)
	hwnd, _, e := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered,
		uintptr(unsafe.Pointer(wstr(shareDropClassName))), uintptr(unsafe.Pointer(wstr("Orbithread: drag to another PC"))), wsPopup,
		uintptr(x-shareDropHalf), uintptr(y-shareDropHalf), 2*shareDropHalf, 2*shareDropHalf, 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		fail(fmt.Errorf("CreateWindowEx: %w", e))
		return
	}
	defer procDestroyWindow.Call(hwnd)
	procSetLayeredWindowAttributes.Call(hwnd, 0, 1, lwaAlpha)
	target := shareDropTarget()
	if hr, _, _ := procRegisterDragDrop.Call(hwnd, uintptr(unsafe.Pointer(target))); int32(hr) < 0 {
		fail(fmt.Errorf("RegisterDragDrop: %#x", uint32(hr)))
		return
	}
	defer procRevokeDragDrop.Call(hwnd)
	p.hwnd.Store(hwnd)
	shareDropCur.Store(p)
	procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpShowWindow)
	procSetTimer.Call(hwnd, idShareDropWait, shareDropWait, 0)
	ready <- nil
	messageLoop()
	p.hwnd.Store(0)
}

func shareDropProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch uint32(msg) {
	case wmMouseActivate:
		return maNoActivate
	case wmTimer, wmClose:
		procKillTimer.Call(hwnd, idShareDropWait)
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}
