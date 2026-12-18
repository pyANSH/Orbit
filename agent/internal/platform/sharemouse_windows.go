// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"image"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/sharemouse"
)

// Shared mouse and keyboard on Windows (PROTOCOL 51.3). Thin on purpose: every decision is in internal/sharemouse.
//
// While the mouse is on this PC nothing is hooked: the server polls SharePointer (GetCursorPos and
// GetAsyncKeyState) and, only while the pointer is near a stretch that leads to a device, arms raw input on a
// message-only window (RIDEV_INPUTSINK) to see whether the real mouse is still pushing against the edge.
//
// While the mouse is away, ShareCapture runs a WH_MOUSE_LL and a WH_KEYBOARD_LL hook on a locked OS thread of their
// own with its own message loop. The pointer waits at a parked point well inside the primary screen; every real
// mouse event is swallowed and its distance from the parked point (MSLLHOOKSTRUCT.pt is where Windows would put
// the pointer, after its own pointer speed and acceleration) is the movement handed on, so the feel is Windows'
// own and there is no dead zone at the screen's edge. The procedures only call HookFilter (no I/O, no waiting:
// Queue.Push) and return. Being the newest low-level hooks, they run before Orbit's other two (the dashboard's
// keyboard grab, keygrab_windows.go; the island's file-drop mouse hook, islanddrop_windows.go): what they swallow
// never reaches those, and what they let through does, unchanged.

const (
	llmhfInjected     = 0x01
	llmhfLowerILInj   = 0x02
	llkhfLowerILInj   = 0x02
	wmRButtonDown     = 0x0204
	wmMouseWheel      = 0x020A
	wmXButtonDown     = 0x020B
	wmXButtonUp       = 0x020C
	wmMouseHWheel     = 0x020E
	wmInput           = 0x00FF
	wmRawArm          = 0x8000 + 21 // WM_APP+21: wParam 1 = arm raw input, 0 = disarm
	ridInput          = 0x10000003
	rimTypeMouse      = 0
	ridevInputSink    = 0x00000100
	ridevRemove       = 0x00000001
	mouseMoveAbsolute = 0x01
	vkMButton         = 0x04
	pmNoRemove        = 0x0000
	wmQuit            = 0x0012
	shareRawClass     = "OrbitShareRaw"
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
)

var (
	procSetCursorPos            = user32.NewProc("SetCursorPos")
	procGetClipCursor           = user32.NewProc("GetClipCursor")
	procRegisterRawInputDevices = user32.NewProc("RegisterRawInputDevices")
	procGetRawInputData         = user32.NewProc("GetRawInputData")
	procGetKeyState             = user32.NewProc("GetKeyState")
)

// ShareCapsLock reports whether Caps Lock is on here (the phone's is made to match when the mouse arrives).
func ShareCapsLock() bool { r, _, _ := procGetKeyState.Call(0x14); return r&1 != 0 }

// Smooth scrolling between PCs (PROTOCOL 51.5, "wheel" with "p"). ShareFineNotch is how many wheel notches one unit
// of this system's own smooth scrolling is (what its capture puts in a fine EvWheel); FineWheelPerNotch is how many
// of SendInputEvents' "wheel" units make a notch here (0: it only takes whole notches).
// Windows counts a wheel in 120ths of a notch (WHEEL_DELTA); a precision touchpad sends a few of them at a time.
const (
	ShareFineNotch    = 1.0
	FineWheelPerNotch = 120
)

func ShareMouseSupported() bool { return true }

func pressed(vk uintptr) bool { r, _, _ := procGetAsyncKeyState.Call(vk); return r&0x8000 != 0 }

// SharePointer is where the pointer is (physical pixels) and whether a mouse button is held.
func SharePointer() (image.Point, bool, bool) {
	p, ok := pointerPos()
	return p, pressed(vkLButton) || pressed(vkRButton) || pressed(vkMButton), ok
}

// SetPointer puts the pointer at p.
// ShareTuckPointer puts this PC's pointer out of the way after another PC's mouse left: where the system can't
// hide it for good, into the bottom right corner of its monitor, where one pixel of it shows.
func ShareTuckPointer() {
	var pt struct{ X, Y int32 }
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return
	}
	mon, _, _ := procMonitorFromPoint.Call(uintptr(uint32(pt.X))|uintptr(uint32(pt.Y))<<32, 2) // MONITOR_DEFAULTTONEAREST
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); mon == 0 || ok == 0 {
		return
	}
	procSetCursorPos.Call(uintptr(mi.Monitor.Right-1), uintptr(mi.Monitor.Bottom-1))
}

func SetPointer(p image.Point) { procSetCursorPos.Call(uintptr(int32(p.X)), uintptr(int32(p.Y))) }

// ShareModifiers: Ctrl, Alt held now.
func ShareModifiers() (ctrl, alt bool) {
	return pressed(vkCodeLControl) || pressed(vkCodeRControl), pressed(vkCodeLMenu) || pressed(vkCodeRMenu)
}

// foregroundElevated: the window in front belongs to a program run as administrator while Orbit isn't (a normal
// hook gets nothing while it is in front, and injected input doesn't reach it).
func foregroundElevated() bool {
	fg := windows.GetForegroundWindow()
	if fg == 0 {
		return false
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(fg, &pid); err != nil || pid == uint32(os.Getpid()) {
		return false
	}
	return procElevated(pid) && !windows.GetCurrentProcessToken().IsElevated()
}

// pointerConfined: a program keeps the pointer inside part of the screen (ClipCursor: games do).
func pointerConfined() bool {
	var r rect
	if ok, _, _ := procGetClipCursor.Call(uintptr(unsafe.Pointer(&r))); ok == 0 {
		return false
	}
	vx, vy := sysMetric(smXVirtualScreen), sysMetric(smYVirtualScreen)
	vw, vh := sysMetric(smCXVirtualScreen), sysMetric(smCYVirtualScreen)
	return int(r.Left) > vx || int(r.Top) > vy || int(r.Right) < vx+vw || int(r.Bottom) < vy+vh
}

// ShareBlocked says why the mouse may not leave this PC now.
func ShareBlocked() string {
	switch {
	case !normalDesktop():
		return BlockedLocked
	case GameRunning() || pointerConfined():
		return BlockedGame
	case foregroundElevated():
		return BlockedAdmin
	}
	return ""
}

// ShareHealth is what the watchdog reads while the mouse is away.
func ShareHealth() (locked, admin bool, lastInput time.Time) {
	return !normalDesktop(), foregroundElevated(), time.Now().Add(-UserIdle())
}

// ---- the capture hooks ---------------------------------------------------------------------------------------

var share struct {
	mu     sync.Mutex // one capture at a time
	filter atomic.Pointer[sharemouse.HookFilter]
	parkX  atomic.Int32
	parkY  atomic.Int32
}

var (
	shareMouseProc = sync.OnceValue(func() uintptr { return windows.NewCallback(shareMouseHook) })
	shareKeyProc   = sync.OnceValue(func() uintptr { return windows.NewCallback(shareKeyHook) })
)

func shareMouseHook(code, wp, lp uintptr) uintptr {
	f := share.filter.Load()
	if int32(code) < 0 || f == nil {
		r, _, _ := procCallNextHookEx.Call(0, code, wp, lp)
		return r
	}
	m := *(**msllHook)(unsafe.Pointer(&lp))
	injected := m.Flags&(llmhfInjected|llmhfLowerILInj) != 0
	var e sharemouse.Event
	switch wp {
	case wmMouseMove:
		e = sharemouse.Event{Kind: sharemouse.EvMove, DX: int(m.Pt.X - share.parkX.Load()), DY: int(m.Pt.Y - share.parkY.Load())}
	case wmLButtonDown, wmLButtonUp:
		e = sharemouse.Event{Kind: sharemouse.EvButton, B: 1, Up: wp == wmLButtonUp}
	case wmRButtonDown, wmRButtonUp:
		e = sharemouse.Event{Kind: sharemouse.EvButton, B: 2, Up: wp == wmRButtonUp}
	case wmMButtonDown, wmMButtonUp:
		e = sharemouse.Event{Kind: sharemouse.EvButton, B: 4, Up: wp == wmMButtonUp}
	case wmMouseWheel: // a precision touchpad or a high-resolution wheel sends parts of a notch
		d := int16(m.MouseData >> 16)
		e = sharemouse.Event{Kind: sharemouse.EvWheel, WY: float64(d) / 120, Fine: d%120 != 0}
	case wmMouseHWheel:
		d := int16(m.MouseData >> 16)
		e = sharemouse.Event{Kind: sharemouse.EvWheel, WX: float64(d) / 120, Fine: d%120 != 0}
	case wmXButtonDown, wmXButtonUp: // back / forward buttons: not sent, not let through
		if !f.Passing() {
			return 1
		}
	}
	if e.Kind != 0 && f.Mouse(e, injected, time.Now()) {
		return 1
	}
	if e.Kind == 0 && !f.Passing() {
		return 1
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wp, lp)
	return r
}

func shareKeyHook(code, wp, lp uintptr) uintptr {
	f := share.filter.Load()
	if int32(code) < 0 || f == nil {
		r, _, _ := procCallNextHookEx.Call(0, code, wp, lp)
		return r
	}
	k := *(**kbdLLHook)(unsafe.Pointer(&lp))
	key := sharemouse.Key{VK: uint16(k.VkCode), Scan: uint16(k.ScanCode), Ext: k.Flags&llkhfExtended != 0}
	if f.Key(key, k.Flags&llkhfUp != 0, k.Flags&(llkhfInjected|llkhfLowerILInj) != 0, time.Now()) {
		return 1
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wp, lp)
	return r
}

// ShareCapture installs the two hooks on their own locked thread with its own message loop, routes every event
// through f and parks the pointer at park. stop takes them out: it makes f let everything through at once and asks
// the hook thread to end, without waiting for it (a hung hook thread can't keep the person stuck: f already passes,
// and Windows drops a hook that stops answering).
func ShareCapture(f *sharemouse.HookFilter, park image.Point) (func(), error) {
	if !share.mu.TryLock() {
		return nil, errors.New("already capturing")
	}
	share.parkX.Store(int32(park.X))
	share.parkY.Store(int32(park.Y))
	share.filter.Store(f)
	var tid atomic.Uint32
	errc := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread() // never unlocked: the thread ends with the hooks
		defer close(done)
		var m winMsg
		procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmNoRemove) // make this thread's message queue
		mh, _, e1 := procSetWindowsHookExW.Call(whMouseLL, shareMouseProc(), uintptr(moduleHandle()), 0)
		kh, _, e2 := procSetWindowsHookExW.Call(whKeyboardLL, shareKeyProc(), uintptr(moduleHandle()), 0)
		if mh == 0 || kh == 0 {
			if mh != 0 {
				procUnhookWindowsHookEx.Call(mh)
			}
			if kh != 0 {
				procUnhookWindowsHookEx.Call(kh)
			}
			errc <- fmt.Errorf("SetWindowsHookEx: %v / %v", e1, e2)
			return
		}
		tid.Store(windows.GetCurrentThreadId())
		SetPointer(park)
		errc <- nil
		for {
			if r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
				break
			}
		}
		procUnhookWindowsHookEx.Call(mh)
		procUnhookWindowsHookEx.Call(kh)
	}()
	var err error
	select {
	case err = <-errc:
	case <-time.After(2 * time.Second):
		err = errors.New("the hook thread didn't start")
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			f.SetPass(true)
			if t := tid.Load(); t != 0 {
				procPostThreadMessageW.Call(uintptr(t), wmQuit, 0, 0)
			}
			go func() { // the next capture waits for these hooks to be out
				select {
				case <-done:
				case <-time.After(5 * time.Second): // a hung thread: Windows has dropped its hooks by now
				}
				share.filter.CompareAndSwap(f, nil)
				share.mu.Unlock()
			}()
		})
	}
	if err != nil {
		stop()
		return nil, err
	}
	return stop, nil
}

// ---- raw input while home --------------------------------------------------------------------------------------

type rawInputHeader struct {
	Type   uint32
	Size   uint32
	Device uintptr
	WParam uintptr
}

type rawMouse struct {
	Flags       uint16
	_           uint16
	ButtonFlags uint16
	ButtonData  uint16
	RawButtons  uint32
	LastX       int32
	LastY       int32
	Extra       uint32
}

type rawInputDevice struct {
	UsagePage uint16
	Usage     uint16
	Flags     uint32
	Target    uintptr
}

type shareRaw struct {
	hwnd   uintptr
	armed  atomic.Bool
	dx, dy atomic.Int64
	works  atomic.Bool // WM_INPUT has ever arrived: raw input works here
	closed sync.Once
}

var rawWin struct {
	sync.Mutex
	byHwnd map[uintptr]*shareRaw
}

var registerRawClass = sync.OnceValue(func() error {
	wc := wndClassEx{WndProc: windows.NewCallback(rawWndProc), Instance: moduleHandle(), ClassName: wstr(shareRawClass)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return fmt.Errorf("RegisterClassEx: %w", e)
	}
	return nil
})

func rawWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	rawWin.Lock()
	r := rawWin.byHwnd[hwnd]
	rawWin.Unlock()
	switch msg {
	case wmInput:
		if r != nil && r.armed.Load() {
			var buf struct {
				H rawInputHeader
				M rawMouse
			}
			size := uint32(unsafe.Sizeof(buf))
			n, _, _ := procGetRawInputData.Call(lp, ridInput, uintptr(unsafe.Pointer(&buf)), uintptr(unsafe.Pointer(&size)), unsafe.Sizeof(buf.H))
			// a real mouse (Device 0: movement another program made, such as another PC's mouse moved here by Orbit)
			if int32(n) > 0 && buf.H.Type == rimTypeMouse && buf.H.Device != 0 && buf.M.Flags&mouseMoveAbsolute == 0 {
				r.dx.Add(int64(buf.M.LastX))
				r.dy.Add(int64(buf.M.LastY))
				r.works.Store(true)
			}
		}
	case wmRawArm:
		dev := rawInputDevice{UsagePage: 1, Usage: 2, Flags: ridevRemove}
		if wp == 1 {
			dev.Flags, dev.Target = ridevInputSink, hwnd
		}
		procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&dev)), 1, unsafe.Sizeof(dev))
		return 0
	case wmClose:
		dev := rawInputDevice{UsagePage: 1, Usage: 2, Flags: ridevRemove}
		procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&dev)), 1, unsafe.Sizeof(dev))
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	res, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return res
}

// NewShareRaw makes the raw input reader (a message-only window on its own thread; nothing is shown).
func NewShareRaw() (ShareRaw, error) {
	errc := make(chan error, 1)
	r := &shareRaw{}
	go func() {
		runtime.LockOSThread()
		if err := registerRawClass(); err != nil {
			errc <- err
			return
		}
		hwnd, _, e := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(wstr(shareRawClass))), 0, 0, 0, 0, 0, 0,
			hwndMessage, 0, uintptr(moduleHandle()), 0)
		if hwnd == 0 {
			errc <- fmt.Errorf("CreateWindowEx: %w", e)
			return
		}
		r.hwnd = hwnd
		rawWin.Lock()
		if rawWin.byHwnd == nil {
			rawWin.byHwnd = map[uintptr]*shareRaw{}
		}
		rawWin.byHwnd[hwnd] = r
		rawWin.Unlock()
		errc <- nil
		messageLoop()
		rawWin.Lock()
		delete(rawWin.byHwnd, hwnd)
		rawWin.Unlock()
	}()
	if err := <-errc; err != nil {
		return nil, err
	}
	return r, nil
}

func (r *shareRaw) Arm(on bool) {
	if r.armed.Swap(on) == on {
		return
	}
	r.dx.Store(0)
	r.dy.Store(0)
	w := uintptr(0)
	if on {
		w = 1
	}
	procPostMessageW.Call(r.hwnd, wmRawArm, w, 0)
}

func (r *shareRaw) Take() (int, int, bool) {
	if !r.armed.Load() {
		return 0, 0, false
	}
	// Until the first WM_INPUT ever arrives, raw input may not work at all: unknown (the time at the side alone decides).
	return int(r.dx.Swap(0)), int(r.dy.Swap(0)), r.works.Load()
}

func (r *shareRaw) Close() {
	r.closed.Do(func() {
		r.armed.Store(false)
		procPostMessageW.Call(r.hwnd, wmClose, 0, 0)
	})
}

// CanArrangeMonitors, ArrangeMonitors: moving this PC's own displays from Orbit is a Mac's for now.
func CanArrangeMonitors() bool { return false }

// ArrangeMonitors: see CanArrangeMonitors.
func ArrangeMonitors(map[int]image.Point) error { return ErrUnsupported }
