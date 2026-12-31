// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The windows: which are there, whose they are, and moving them to the front and away.

var (
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")

	procGetWindowLongPtrW     = user32.NewProc("GetWindowLongPtrW")
	procGetWindow             = user32.NewProc("GetWindow")
	procGetAncestor           = user32.NewProc("GetAncestor")
	procGetPropW              = user32.NewProc("GetPropW")
	procInternalGetWindowText = user32.NewProc("InternalGetWindowText")
	procIsIconic              = user32.NewProc("IsIconic")
	procIsHungAppWindow       = user32.NewProc("IsHungAppWindow")
	procGetLastActivePopup    = user32.NewProc("GetLastActivePopup")
	procShowWindowAsync       = user32.NewProc("ShowWindowAsync")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop      = user32.NewProc("BringWindowToTop")
	procSwitchToThisWindow    = user32.NewProc("SwitchToThisWindow")
	procAttachThreadInput     = user32.NewProc("AttachThreadInput")
	procDwmGetWindowAttribute = dwmapi.NewProc("DwmGetWindowAttribute")
	procGetCurrentThreadId    = kernel32.NewProc("GetCurrentThreadId")

	enumProc = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(h uintptr, to *[]uintptr) uintptr {
			*to = append(*to, h)
			return 1
		})
	})
	taskListDeleted = wide("ITaskList_Deleted")
)

const (
	exTopmost     = 0x00000008
	exToolWindow  = 0x00000080
	exAppWindow   = 0x00040000
	exNoActivate  = 0x08000000
	gwOwner       = 4
	gaRootOwner   = 3
	dwmwaCloaked  = 14
	swMinimize    = 6
	swRestore     = 9
	wmSysCommand  = 0x0112
	scClose       = 0xF060
	frameClass    = "ApplicationFrameWindow" // a Store app's frame: the process behind it is Windows' frame host
	identitySoon  = 5 * time.Second          // a new window may name its app only after it is shown
	frontAttempts = 15
)

// identity is whose a window is. It is asked once per window: asking costs far more than listing.
type identity struct {
	pid     uint32
	id, exe string
	first   time.Time
	at      time.Time
}

type winList struct {
	mu   sync.Mutex
	who  map[uintptr]identity
	last uintptr // the active window while the shell itself is in front
}

func faceOf(h uintptr) face {
	f := face{visible: windows.IsWindowVisible(windows.HWND(h))}
	if !f.visible { // most are not: nothing more to ask
		return f
	}
	ex, _, _ := procGetWindowLongPtrW.Call(h, ^uintptr(19)) // GWL_EXSTYLE
	f.topmost = ex&exTopmost != 0
	f.tool, f.app, f.noActivate = ex&exToolWindow != 0, ex&exAppWindow != 0, ex&exNoActivate != 0
	if f.tool && !f.app {
		return f
	}
	var cloaked uint32
	procDwmGetWindowAttribute.Call(h, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), 4)
	if f.cloaked = cloaked != 0; f.cloaked {
		return f
	}
	f.class, f.title = classOf(h), titleOf(h)
	owner, _, _ := procGetWindow.Call(h, gwOwner)
	f.owned = owner != 0
	f.ownerShown = owner != 0 && windows.IsWindowVisible(windows.HWND(owner))
	gone, _, _ := procGetPropW.Call(h, uintptr(unsafe.Pointer(taskListDeleted)))
	f.deleted = gone != 0
	return f
}

func classOf(h uintptr) string {
	var b [128]uint16
	n, _ := windows.GetClassName(windows.HWND(h), &b[0], int32(len(b)))
	return windows.UTF16ToString(b[:max(n, 0)])
}

// titleOf reads the title without sending the window a message: one that hangs can't hold us up.
func titleOf(h uintptr) string {
	var b [512]uint16
	n, _, _ := procInternalGetWindowText.Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return windows.UTF16ToString(b[:min(int(n), len(b))])
}

func (l *winList) list(ids *resolver) ([]win, uintptr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	all := make([]uintptr, 0, 512)
	windows.EnumWindows(enumProc(), unsafe.Pointer(&all))
	var out []win
	who := make(map[uintptr]identity, len(l.who))
	now := time.Now()
	for _, h := range all {
		f := faceOf(h)
		if !listed(f) {
			continue
		}
		var pid uint32
		windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
		w, ok := l.who[h]
		if !ok || w.pid != pid {
			w = identity{pid: pid, first: now}
		}
		if w.at.IsZero() || w.at.Sub(w.first) < identitySoon && now.Sub(w.at) > 200*time.Millisecond {
			w.at = now
			w.id, w.exe = whose(h, pid, f.class, ids)
		}
		who[h] = w
		if w.id == "" {
			continue // its process just ended
		}
		out = append(out, win{h: h, title: f.title, minimized: iconic(h), topmost: f.topmost, id: w.id, exe: w.exe})
	}
	l.who = who
	return out, l.active(who)
}

// active is the listed window in front. While one of the shell's own panels has the keyboard it stays the one before.
func (l *winList) active(open map[uintptr]identity) uintptr {
	h := uintptr(windows.GetForegroundWindow())
	if h == 0 { // on the way from one window to the next
		if _, ok := open[l.last]; ok {
			return l.last
		}
		return 0
	}
	if _, ok := open[h]; !ok {
		if root, _, _ := procGetAncestor.Call(h, gaRootOwner); root != 0 {
			if _, ok := open[root]; ok {
				h = root // a dialog of it
			}
		}
	}
	if _, ok := open[h]; ok {
		l.last = h
		return h
	}
	if _, ok := open[l.last]; ok && classOf(h) == "OrbitGlass" {
		return l.last
	}
	l.last = 0
	return 0
}

func whose(h uintptr, pid uint32, class string, ids *resolver) (id, exe string) {
	if class != frameClass {
		exe = exeOf(pid)
	}
	if id = ids.window(h); id == "" {
		id = exe
	}
	return id, exe
}

func exeOf(pid uint32) string {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	b := make([]uint16, 1024)
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(p, 0, &b[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(b[:n])
}

func iconic(h uintptr) bool {
	r, _, _ := procIsIconic.Call(h)
	return r != 0
}

func hung(h uintptr) bool {
	r, _, _ := procIsHungAppWindow.Call(h)
	return r != 0
}

var errRefused = errors.New("Windows didn't let that window move: it may run as administrator, or it hangs")

// activate brings a window to the front. Everything it asks of the window is asked without waiting for its answer.
func activate(h uintptr) error {
	if !windows.IsWindow(windows.HWND(h)) {
		return errors.New("that window is closed")
	}
	if iconic(h) {
		if !restore(func() bool { return iconic(h) }, func() { procShowWindowAsync.Call(h, swRestore) },
			func() { procSwitchToThisWindow.Call(h, 1) }) {
			return errRefused
		}
	}
	to, _, _ := procGetLastActivePopup.Call(h) // the dialog that blocks it, if there is one
	if to == 0 || !windows.IsWindowVisible(windows.HWND(to)) {
		to = h
	}
	front := func() bool {
		fg := uintptr(windows.GetForegroundWindow())
		if fg == to || fg == h {
			return true
		}
		root, _, _ := procGetAncestor.Call(fg, gaRootOwner)
		return fg != 0 && root == h
	}
	if front() {
		return nil
	}
	procSetForegroundWindow.Call(to)
	if wait(frontAttempts, front) {
		return nil
	}
	// Windows refuses that to a process the user didn't touch last. Sharing the input queue of the window in front
	// lifts it. Never with a window that hangs: its queue would stop ours too.
	func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		fg := windows.GetForegroundWindow()
		if fg == 0 || hung(uintptr(fg)) || hung(to) {
			return
		}
		tid, _ := windows.GetWindowThreadProcessId(fg, nil)
		me, _, _ := procGetCurrentThreadId.Call()
		if tid == 0 || uintptr(tid) == me {
			return
		}
		if r, _, _ := procAttachThreadInput.Call(me, uintptr(tid), 1); r == 0 {
			return
		}
		defer procAttachThreadInput.Call(me, uintptr(tid), 0)
		procBringWindowToTop.Call(to)
		procSetForegroundWindow.Call(to)
	}()
	if wait(frontAttempts, front) {
		return nil
	}
	procSwitchToThisWindow.Call(to, 1) // what Alt+Tab does
	if wait(frontAttempts, front) {
		return nil
	}
	return errRefused
}

func minimize(h uintptr) error {
	if !windows.IsWindow(windows.HWND(h)) {
		return errors.New("that window is closed")
	}
	procShowWindowAsync.Call(h, swMinimize)                                                       // there is no second way: one that runs as administrator stays, and the shell says so
	if !wait(60, func() bool { return iconic(h) || !windows.IsWindowVisible(windows.HWND(h)) }) { // some hide to the tray
		return errRefused
	}
	return nil
}

func closeWindow(h uintptr) error {
	if r, _, e := procPostMessageW.Call(h, wmSysCommand, scClose, 0); r == 0 {
		if e == windows.ERROR_ACCESS_DENIED {
			return errors.New("that window runs as administrator: Windows doesn't let others close it")
		}
		return fmt.Errorf("closing the window: %w", e)
	}
	return nil
}

// resolver is the taskbar's own way to tell whose a window or a shortcut is (IApplicationResolver, undocumented and
// unchanged since Windows 8). It knows what programs say, what their shortcuts say, and what Windows makes up for
// the rest. Without it the exe has to do.
type resolver struct{ obj unsafe.Pointer }

var (
	clsidStartMenuCacheAndAppResolver = guid("660B90C8-73A9-4B58-8CAE-355B7F55341B")
	iidIApplicationResolver8          = guid("DE25675A-72DE-44B4-9373-05170450C140")
)

const (
	slotAppIDForShortcut = 3
	slotAppIDForWindow   = 5
)

func newResolver() *resolver {
	obj, err := create(&clsidStartMenuCacheAndAppResolver, &iidIApplicationResolver8)
	if err != nil {
		return &resolver{}
	}
	return &resolver{obj}
}

func (r *resolver) free() {
	release(r.obj)
	r.obj = nil
}

func (r *resolver) window(h uintptr) string {
	if r.obj == nil {
		return ""
	}
	var p *uint16
	if int32(call(r.obj, slotAppIDForWindow, h, uintptr(unsafe.Pointer(&p)), 0, 0, 0)) < 0 {
		return ""
	}
	return strings.TrimSpace(taken(p))
}

func (r *resolver) shortcut(item unsafe.Pointer) string {
	if r.obj == nil || item == nil {
		return ""
	}
	var p *uint16
	if int32(call(r.obj, slotAppIDForShortcut, uintptr(item), uintptr(unsafe.Pointer(&p)))) < 0 {
		return ""
	}
	return strings.TrimSpace(taken(p))
}
