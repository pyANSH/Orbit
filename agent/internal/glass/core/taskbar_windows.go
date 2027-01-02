// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package core

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procSHAppBarMessage   = shell32.NewProc("SHAppBarMessage")
	procFindWindowExW     = user32.NewProc("FindWindowExW")
	procShowWindowAsync   = user32.NewProc("ShowWindowAsync")
	procIsWindowVisible   = user32.NewProc("IsWindowVisible")
	procGetClassNameW     = user32.NewProc("GetClassNameW")
	procSetWinEventHook   = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent    = user32.NewProc("UnhookWinEvent")
	procRegisterClassExW  = user32.NewProc("RegisterClassExW")
	procCreateWindowExW   = user32.NewProc("CreateWindowExW")
	procDestroyWindow     = user32.NewProc("DestroyWindow")
	procDefWindowProcW    = user32.NewProc("DefWindowProcW")
	procDispatchMessageW  = user32.NewProc("DispatchMessageW")
	procRegisterWindowMsg = user32.NewProc("RegisterWindowMessageW")
	procPostQuitMessage   = user32.NewProc("PostQuitMessage")
	procWindowFromPoint   = user32.NewProc("WindowFromPoint")
	procGetAncestor       = user32.NewProc("GetAncestor")
	procSetForeground     = user32.NewProc("SetForegroundWindow")
)

const (
	abmGetState = 4
	abmSetState = 10

	wmClose      = 0x0010
	wmEndSession = 0x0016

	eventObjectShow = 0x8002
	wsExToolWindow  = 0x80
	wsPopup         = 0x80000000
)

// AppBarData is APPBARDATA.
type AppBarData struct {
	Size     uint32
	HWND     uintptr
	Callback uint32
	Edge     uint32
	Rect     windows.Rect
	LParam   uintptr
}

// AppBar calls SHAppBarMessage.
func AppBar(msg uint32, d *AppBarData) uintptr {
	d.Size = uint32(unsafe.Sizeof(*d))
	r, _, _ := procSHAppBarMessage.Call(uintptr(msg), uintptr(unsafe.Pointer(d)))
	return r
}

func utf16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

type realExplorer struct{}

func systemExplorer() explorer { return realExplorer{} }

var trayClasses = [...]string{"Shell_TrayWnd", "Shell_SecondaryTrayWnd"}

func (realExplorer) bars() []uintptr {
	var out []uintptr
	for _, c := range trayClasses {
		name := utf16(c)
		for h := uintptr(0); ; {
			if h, _, _ = procFindWindowExW.Call(0, h, uintptr(unsafe.Pointer(name)), 0); h == 0 {
				break
			}
			out = append(out, h)
		}
	}
	return out
}

func (realExplorer) state() (uint32, bool) {
	if h, _, _ := procFindWindowExW.Call(0, 0, uintptr(unsafe.Pointer(utf16(trayClasses[0]))), 0); h == 0 {
		return 0, false
	}
	return uint32(AppBar(abmGetState, &AppBarData{})), true
}

func (realExplorer) setState(s uint32) {
	h, _, _ := procFindWindowExW.Call(0, 0, uintptr(unsafe.Pointer(utf16(trayClasses[0]))), 0)
	AppBar(abmSetState, &AppBarData{HWND: h, LParam: uintptr(s)})
}

// show doesn't wait for Explorer: it may hang.
func (realExplorer) show(h uintptr, on bool) {
	cmd := uintptr(0) // SW_HIDE
	if on {
		cmd = 8 // SW_SHOWNA
	}
	procShowWindowAsync.Call(h, cmd)
}

func (realExplorer) visible(h uintptr) bool {
	r, _, _ := procIsWindowVisible.Call(h)
	return r != 0
}

func classOf(h uintptr) string {
	var buf [64]uint16
	n, _, _ := procGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func isTray(h uintptr) bool {
	name := classOf(h)
	return name == trayClasses[0] || name == trayClasses[1]
}

func (realExplorer) at(x, y int32) (class string, shells bool) {
	const gaRoot = 2
	h, _, _ := procWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	if h == 0 {
		return "", false
	}
	if root, _, _ := procGetAncestor.Call(h, gaRoot); root != 0 {
		h = root
	}
	class = classOf(h)
	if !taskbarClass(class) { // not worth asking whose it is
		return class, false
	}
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
	return class, shellProcess(pid)
}

// shellProcess says whether a program is Explorer, or one of those Windows draws the taskbar's flyouts with.
func shellProcess(pid uint32) bool {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(p)
	var buf [windows.MAX_PATH]uint16
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return false
	}
	switch strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:n]))) {
	case "explorer.exe", "shellexperiencehost.exe", "shellhost.exe", "startmenuexperiencehost.exe", "searchhost.exe":
		return true
	}
	return false
}

func (realExplorer) front() uintptr { return uintptr(windows.GetForegroundWindow()) }

func (realExplorer) own(h uintptr) bool { return classOf(h) == "OrbitGlass" } // render's className

// activate: Windows allows it to the process the last input went to; an empty mouse move of our own makes that us, as
// render's takeForeground does.
func (realExplorer) activate(h uintptr) {
	if r, _, _ := procSetForeground.Call(h); r == 0 || uintptr(windows.GetForegroundWindow()) != h {
		var nothing [40]byte // INPUT, a mouse one, all zero
		procSendInput.Call(1, uintptr(unsafe.Pointer(&nothing[0])), unsafe.Sizeof(nothing))
		procSetForeground.Call(h)
	}
}

// guard is the one running watch: window procedures and event hooks can't carry a pointer. Its thread only.
var guard struct {
	owner         sync.Mutex
	again, ending func()
	hwnd, hook    uintptr
	pid           uint32
	turn          oneAtATime
	created       uint32 // the "TaskbarCreated" message: Explorer (re)started
}

var (
	guardProc  = sync.OnceValue(func() uintptr { return windows.NewCallback(guardWindow) })
	guardEvent = sync.OnceValue(func() uintptr { return windows.NewCallback(guardShown) })
	guardClass = sync.OnceValue(func() error { return registerWindowClass("OrbitGlassGuard", guardProc()) })
)

type wndClassEx struct {
	size, style         uint32
	proc                uintptr
	clsExtra, wndExtra  int32
	instance            windows.Handle
	icon, cursor, brush uintptr
	menuName, className *uint16
	iconSm              uintptr
}

func registerWindowClass(name string, proc uintptr) error {
	c := wndClassEx{proc: proc, className: utf16(name)}
	c.size = uint32(unsafe.Sizeof(c))
	windows.GetModuleHandleEx(0, nil, &c.instance)
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return fmt.Errorf("glass: RegisterClassEx %s: %w", name, e)
	}
	return nil
}

// watch listens on a thread of its own: out-of-context events of Explorer alone, and the broadcast it sends when it
// has a new taskbar. Nothing runs there between two events.
func (realExplorer) watch(again, ending func()) (func(), error) {
	if !guard.owner.TryLock() {
		return nil, fmt.Errorf("glass: the taskbar is hidden already")
	}
	ready, done := make(chan error), make(chan struct{})
	go func() {
		defer release(&guard.owner, done)
		runtime.LockOSThread()
		if err := guardClass(); err != nil {
			ready <- err
			return
		}
		guard.again, guard.ending, guard.pid, guard.hook = again, ending, 0, 0
		guard.turn = oneAtATime{}
		m, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(utf16("TaskbarCreated"))))
		guard.created = uint32(m)
		// Hidden but top level: broadcasts skip message-only windows.
		h, _, e := procCreateWindowExW.Call(wsExToolWindow, uintptr(unsafe.Pointer(utf16("OrbitGlassGuard"))), 0, wsPopup,
			0, 0, 0, 0, 0, 0, 0, 0)
		if h == 0 {
			ready <- fmt.Errorf("glass: CreateWindowEx: %w", e)
			return
		}
		guard.hwnd = h
		guardFollow()
		ready <- nil
		var msg winMsg
		for {
			if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(r) <= 0 {
				break
			}
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		if guard.hook != 0 {
			procUnhookWinEvent.Call(guard.hook)
		}
	}()
	if err := <-ready; err != nil {
		<-done
		return nil, err
	}
	hwnd := guard.hwnd
	var once sync.Once
	return func() {
		if windows.GetCurrentThreadId() == windowThread(hwnd) { // Restore called from ending: the loop ends after it
			procPostMessageW.Call(hwnd, wmClose, 0, 0)
			return
		}
		once.Do(func() { procPostMessageW.Call(hwnd, wmClose, 0, 0) })
		<-done
	}, nil
}

func windowThread(h uintptr) uint32 {
	tid, _ := windows.GetWindowThreadProcessId(windows.HWND(h), nil)
	return tid
}

// guardFollow listens to the Explorer that has the taskbar now.
func guardFollow() {
	h, _, _ := procFindWindowExW.Call(0, 0, uintptr(unsafe.Pointer(utf16(trayClasses[0]))), 0)
	var pid uint32
	if h != 0 {
		windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
	}
	if pid == guard.pid {
		return
	}
	if guard.hook != 0 {
		procUnhookWinEvent.Call(guard.hook)
		guard.hook = 0
	}
	if guard.pid = pid; pid != 0 {
		guard.hook, _, _ = procSetWinEventHook.Call(eventObjectShow, eventObjectShow, 0, guardEvent(), uintptr(pid), 0, 0)
	}
}

func guardShown(_ uintptr, _ uint32, hwnd uintptr, object, child int32, _, _ uint32) uintptr {
	if object == 0 && child == 0 && hwnd != 0 && isTray(hwnd) {
		guard.turn.do(guard.again)
	}
	return 0
}

func guardWindow(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch {
	case msg == guard.created && msg != 0:
		guardFollow()
		guard.turn.do(guard.again)
		return 0
	case msg == wmEndSession && wp != 0:
		guard.turn.do(guard.ending)
		return 0
	case msg == wmClose:
		procDestroyWindow.Call(hwnd)
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}
