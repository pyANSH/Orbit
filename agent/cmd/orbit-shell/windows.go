// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"errors"
	"image"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	wtsapi32 = windows.NewLazySystemDLL("wtsapi32.dll")

	procFindWindowEx  = user32.NewProc("FindWindowExW")
	procIsVisible     = user32.NewProc("IsWindowVisible")
	procSystemMetrics = user32.NewProc("GetSystemMetrics")
	procThreadDpi     = user32.NewProc("SetThreadDpiAwarenessContext")
	procProcessDpi    = user32.NewProc("SetProcessDpiAwarenessContext")
	procClassName     = user32.NewProc("GetClassNameW")
	procWindowRect    = user32.NewProc("GetWindowRect")
	procWindowLong    = user32.NewProc("GetWindowLongPtrW")
	procWindowRgn     = user32.NewProc("GetWindowRgn")
	procSendMessage   = user32.NewProc("SendMessageW")
	procPostMessage   = user32.NewProc("PostMessageW")
	procMonitorFrom   = user32.NewProc("MonitorFromPoint")
	procMonitorInfo   = user32.NewProc("GetMonitorInfoW")
	procRegisterClass = user32.NewProc("RegisterClassExW")
	procCreateWindow  = user32.NewProc("CreateWindowExW")
	procDestroy       = user32.NewProc("DestroyWindow")
	procDefProc       = user32.NewProc("DefWindowProcW")
	procShow          = user32.NewProc("ShowWindow")
	procForeground    = user32.NewProc("SetForegroundWindow")
	procAttachInput   = user32.NewProc("AttachThreadInput")
	procToTop         = user32.NewProc("BringWindowToTop")
	procIsHung        = user32.NewProc("IsHungAppWindow")
	procCursorPos     = user32.NewProc("GetCursorPos")
	procIsWindow      = user32.NewProc("IsWindow")
	procMenuString    = user32.NewProc("GetMenuStringW")
	procMenuCount     = user32.NewProc("GetMenuItemCount")
	procPeek          = user32.NewProc("PeekMessageW")
	procDispatch      = user32.NewProc("DispatchMessageW")
	procIsIconic      = user32.NewProc("IsIconic")
	procSetWindowPos  = user32.NewProc("SetWindowPos")
	procSetLayered    = user32.NewProc("SetLayeredWindowAttributes")
	procEnumDevices   = user32.NewProc("EnumDisplayDevicesW")
	procDpiOf         = windows.NewLazySystemDLL("shcore.dll").NewProc("GetDpiForMonitor")
	procGetDC         = user32.NewProc("GetDC")
	procReleaseDC     = user32.NewProc("ReleaseDC")
	procCreateRgn     = gdi32.NewProc("CreateRectRgn")
	procPtInRegion    = gdi32.NewProc("PtInRegion")
	procDeleteObject  = gdi32.NewProc("DeleteObject")
	procCompatDC      = gdi32.NewProc("CreateCompatibleDC")
	procDIBSection    = gdi32.NewProc("CreateDIBSection")
	procSelect        = gdi32.NewProc("SelectObject")
	procBitBlt        = gdi32.NewProc("BitBlt")
	procDeleteDC      = gdi32.NewProc("DeleteDC")
	procSetDIBits     = gdi32.NewProc("SetDIBitsToDevice")
	procDwmFlush      = dwmapi.NewProc("DwmFlush")
	procDwmAttribute  = dwmapi.NewProc("DwmGetWindowAttribute")
	procDwmTiming     = dwmapi.NewProc("DwmGetCompositionTimingInfo")
	procQPC           = kernel32.NewProc("QueryPerformanceCounter")
	procQPF           = kernel32.NewProc("QueryPerformanceFrequency")
	procSessionInfo   = wtsapi32.NewProc("WTSQuerySessionInformationW")
	procFreeMemory    = wtsapi32.NewProc("WTSFreeMemory")
	procHandleCount   = kernel32.NewProc("GetProcessHandleCount")
	procPriority      = kernel32.NewProc("SetThreadPriority")
	procThreadTimes   = kernel32.NewProc("GetThreadTimes")
	procSuspend       = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtSuspendProcess")
	procResume        = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")
)

const (
	perMonitorV2  = ^uintptr(3)  // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	extendedStyle = ^uintptr(19) // GWL_EXSTYLE, -20
	layeredStyle  = 0x80000
	glassClass    = "OrbitGlass"
	guardClass    = "OrbitGlassGuard"
	backClass     = "OrbitShellBack"
	wmMouseMove   = uintptr(0x200)
	wmLButtonDown = uintptr(0x201)
	wmLButtonUp   = uintptr(0x202)
	wmHotkey      = 0x312
	abmGetState   = 4
	abmSetState   = 10
	absAutoHide   = 1
	foregroundFor = 2 * time.Second
)

var (
	errNoFrames = errors.New("Windows draws no frames now: the screen is locked or the display is off")
	errScreen   = errors.New("the screen is locked or off: nothing can be seen")
	trays       = []string{"Shell_TrayWnd", "Shell_SecondaryTrayWnd"}
)

func wide(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

// perMonitor makes this process see real pixels, as Orbit.exe's manifest does.
func perMonitor() { procProcessDpi.Call(perMonitorV2) }

// ---- the taskbar -----------------------------------------------------------------------------------------

// bars is the Windows taskbar as it is now.
type bars struct {
	shown []bool // one per taskbar, the main one first
	state uint32
	pid   uint32 // Explorer's
	work  rect   // what of the main monitor it leaves to the windows
}

func look() (b bars) {
	for _, c := range trays {
		for h := uintptr(0); ; {
			if h, _, _ = procFindWindowEx.Call(0, h, uintptr(unsafe.Pointer(wide(c))), 0); h == 0 {
				break
			}
			on, _, _ := procIsVisible.Call(h)
			b.shown = append(b.shown, on != 0)
			if b.pid == 0 {
				windows.GetWindowThreadProcessId(windows.HWND(h), &b.pid)
			}
		}
	}
	b.state = uint32(core.AppBar(abmGetState, &core.AppBarData{}))
	_, b.work = primary()
	return b
}

// setTaskbar makes the taskbar hide by itself (1) or stay (0), as the switch in Windows' settings does.
func setTaskbar(state uint32) {
	h, _, _ := procFindWindowEx.Call(0, 0, uintptr(unsafe.Pointer(wide(trays[0]))), 0)
	core.AppBar(abmSetState, &core.AppBarData{HWND: h, LParam: uintptr(state)})
}

func (b bars) hidden() bool { return len(b.shown) > 0 && !slices.Contains(b.shown, true) }

func (b bars) same(o bars) bool {
	return b.pid == o.pid && b.state == o.state && slices.Equal(b.shown, o.shown)
}

// whole says that the windows have the same room as well.
func (b bars) whole(o bars) bool { return b.same(o) && b.work == o.work }

// settle gives Explorer a moment to get back to want.
func settle(want bars) (b bars) {
	for range 40 {
		if b = look(); b.whole(want) {
			return b
		}
		time.Sleep(50 * time.Millisecond)
	}
	return b
}

func monitors() int {
	n, _, _ := procSystemMetrics.Call(80) // SM_CMONITORS
	return int(n)
}

type monitorInfo struct {
	size      uint32
	mon, work rect
	flags     uint32
}

// primary is the main monitor and what of it maximised windows may use.
func primary() (mon, work rect) {
	h, _, _ := procMonitorFrom.Call(0, 1)
	m := monitorInfo{}
	m.size = uint32(unsafe.Sizeof(m))
	procMonitorInfo.Call(h, uintptr(unsafe.Pointer(&m)))
	return m.mon, m.work
}

// scaleNow is the main monitor's: 1 at 96 per inch.
func scaleNow() float64 {
	h, _, _ := procMonitorFrom.Call(0, 1)
	var dpi, y uint32
	if hr, _, _ := procDpiOf.Call(h, 0, uintptr(unsafe.Pointer(&dpi)), uintptr(unsafe.Pointer(&y))); int32(hr) < 0 || dpi == 0 {
		return 1
	}
	return float64(dpi) / 96
}

// adapter is the name of what draws the main screen, as core.Around.Draws has it. That one needs a running shell, and the plain window is
// measured before there is any.
func adapter() string {
	for i := uintptr(0); ; i++ {
		d := struct {
			size  uint32
			name  [32]uint16
			about [128]uint16
			flags uint32
			id    [128]uint16
			key   [128]uint16
		}{}
		d.size = uint32(unsafe.Sizeof(d))
		if ok, _, _ := procEnumDevices.Call(0, i, uintptr(unsafe.Pointer(&d)), 0); ok == 0 {
			return ""
		}
		const attached, primary = 1, 4
		if d.flags&(attached|primary) == attached|primary {
			return windows.UTF16ToString(d.about[:])
		}
	}
}

// ---- is there anything to see ----------------------------------------------------------------------------

// locked says whether the user's session is locked. The input desktop doesn't tell: the lock screen's picture is still
// on the usual one.
func locked() bool {
	const current, sessionInfoEx, unlocked = 0xFFFFFFFF, 25, 1
	var info *struct { // WTSINFOEX
		level, _         uint32
		id, state, flags uint32
	}
	var n uint32
	if r, _, _ := procSessionInfo.Call(0, current, sessionInfoEx, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&n))); r == 0 || info == nil {
		return true
	}
	defer procFreeMemory.Call(uintptr(unsafe.Pointer(info)))
	return info.flags != unlocked
}

func composing() bool { _, ok := timing(); return ok }

func timing() (info [292]byte, ok bool) { // DWM_TIMING_INFO, packed to 1 byte: any other size is refused
	*(*uint32)(unsafe.Pointer(&info[0])) = uint32(len(info))
	hr, _, _ := procDwmTiming.Call(0, uintptr(unsafe.Pointer(&info[0])))
	return info, int32(hr) >= 0
}

// frameTime is how long the display shows one frame, 0 when Windows draws none.
func frameTime() time.Duration {
	info, ok := timing()
	var freq int64
	if procQPF.Call(uintptr(unsafe.Pointer(&freq))); !ok || freq == 0 {
		return 0
	}
	return time.Duration(float64(*(*uint64)(unsafe.Pointer(&info[12]))) * float64(time.Second) / float64(freq))
}

func visible() bool { return !locked() && composing() }

func handles() (n uint32) {
	procHandleCount.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&n)))
	return n
}

// intervals takes the time from one of the display's frames to the next until stop is closed. nil: they stopped coming.
func intervals(stop <-chan struct{}) (out []time.Duration) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var freq, last, now int64
	procQPF.Call(uintptr(unsafe.Pointer(&freq)))
	procDwmFlush.Call()
	procQPC.Call(uintptr(unsafe.Pointer(&last)))
	for {
		select {
		case <-stop:
			return out
		default:
		}
		if hr, _, _ := procDwmFlush.Call(); int32(hr) < 0 || !composing() {
			return nil
		}
		procQPC.Call(uintptr(unsafe.Pointer(&now)))
		out = append(out, time.Duration((now-last)*int64(time.Second)/freq))
		last = now
	}
}

// ---- our own windows -------------------------------------------------------------------------------------

type ownWindow struct {
	h     uintptr
	r     rect
	shown bool
	draws bool // it draws a surface and lets the pointer through; the others take the pointer
}

var ownList struct {
	sync.Mutex
	list []ownWindow
}

var enumOwn = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(h, _ uintptr) uintptr {
		var pid uint32
		windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
		var name [64]uint16
		n, _, _ := procClassName.Call(h, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
		if c := windows.UTF16ToString(name[:n]); pid != windows.GetCurrentProcessId() || c != glassClass && c != guardClass {
			return 1
		}
		w := ownWindow{h: h}
		procWindowRect.Call(h, uintptr(unsafe.Pointer(&w.r)))
		on, _, _ := procIsVisible.Call(h)
		ex, _, _ := procWindowLong.Call(h, extendedStyle)
		w.shown, w.draws = on != 0, ex&layeredStyle != 0
		ownList.list = append(ownList.list, w)
		return 1
	})
})

// own lists the shell's windows, the frontmost first.
func own() []ownWindow {
	ownList.Lock()
	defer ownList.Unlock()
	ownList.list = nil
	windows.EnumWindows(enumOwn(), nil)
	return ownList.list
}

// anyShown says whether anything of the shell is on the screen. The edges it can be called back at are nothing to see.
func anyShown() bool {
	return slices.ContainsFunc(own(), func(w ownWindow) bool { return w.shown && w.draws })
}

// thin finds the shell's window along the screen's edge at a point, also under one that is in front of it there.
func thin(x, y int32) (ownWindow, bool) {
	for _, w := range own() {
		if w.shown && !w.draws && x >= w.r.l && x < w.r.r && y >= w.r.t && y < w.r.b && min(w.r.r-w.r.l, w.r.b-w.r.t) == 2 {
			return w, true
		}
	}
	return ownWindow{}, false
}

// takes finds the shell's window that has the pointer at a point of the screen.
func takes(x, y int32) (ownWindow, bool) {
	rgn, _, _ := procCreateRgn.Call(0, 0, 0, 0)
	defer procDeleteObject.Call(rgn)
	for _, w := range own() {
		if !w.shown || w.draws || x < w.r.l || x >= w.r.r || y < w.r.t || y >= w.r.b {
			continue
		}
		if kind, _, _ := procWindowRgn.Call(w.h, rgn); kind == 0 {
			continue
		}
		if in, _, _ := procPtInRegion.Call(rgn, uintptr(x-w.r.l), uintptr(y-w.r.t)); in != 0 {
			return w, true
		}
	}
	return ownWindow{}, false
}

// pointerOn says whether the user's real pointer is on the shell. Then a panel that goes when the pointer leaves it stays.
func pointerOn() bool {
	var p struct{ x, y int32 }
	procCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	_, on := takes(p.x, p.y)
	return on
}

func (w ownWindow) mouse(x, y int32, msgs ...uintptr) {
	for _, m := range msgs {
		procSendMessage.Call(w.h, m, 0, w.at(x, y))
	}
}

// at is a point of the screen as a mouse message to the window has it.
func (w ownWindow) at(x, y int32) uintptr {
	return uintptr(uint32(uint16(x-w.r.l)) | uint32(uint16(y-w.r.t))<<16)
}

// ownMenu is the menu that this process shows, 0 without one.
func ownMenu() uintptr {
	for h := uintptr(0); ; {
		if h, _, _ = procFindWindowEx.Call(0, h, uintptr(unsafe.Pointer(wide("#32768"))), 0); h == 0 {
			return 0
		}
		var pid uint32
		windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
		if on, _, _ := procIsVisible.Call(h); on != 0 && pid == windows.GetCurrentProcessId() {
			return h
		}
	}
}

// menuSays is a menu's first entry and how many it has.
func menuSays(h uintptr) (first string, n int) {
	m, _, _ := procSendMessage.Call(h, 0x1E1, 0, 0) // MN_GETHMENU
	var buf [128]uint16
	l, _, _ := procMenuString.Call(m, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0x400) // by its place
	c, _, _ := procMenuCount.Call(m)
	return windows.UTF16ToString(buf[:l]), int(int32(c))
}

// pressHotkey sends what Windows sends when the hotkey is pressed. Only the shell's control window knows it.
func pressHotkey() { hotkey()() }

// hotkey looks for that window first: what it gives only presses, which is what gets timed.
func hotkey() (press func()) {
	var h uintptr
	for _, w := range own() {
		if w.r.r-w.r.l == 1 && w.r.b-w.r.t == 1 {
			h = w.h
		}
	}
	return func() { procPostMessage.Call(h, wmHotkey, 1, 0) }
}

// ---- a window of the tool's own --------------------------------------------------------------------------

type classEx struct {
	size, style         uint32
	proc                uintptr
	clsExtra, wndExtra  int32
	instance            windows.Handle
	icon, cursor, brush uintptr
	menuName, className *uint16
	iconSm              uintptr
}

type message struct {
	hwnd           uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

var registerBack = sync.OnceFunc(func() {
	c := classEx{proc: windows.NewCallback(func(h uintptr, m uint32, wp, lp uintptr) uintptr {
		r, _, _ := procDefProc.Call(h, uintptr(m), wp, lp)
		return r
	}), className: wide(backClass)}
	c.size = uint32(unsafe.Sizeof(c))
	procRegisterClass.Call(uintptr(unsafe.Pointer(&c)))
})

type dibHeader struct {
	size         uint32
	w, h         int32
	planes, bits uint16
	_            [6]uint32
}

// backdrop covers the main monitor with a picture until end is called. front also brings it to the front, as a
// full-screen app is. It is a tool window, which core.RestClear gives no way to: the style stands over it as over the desktop.
func backdrop(px []uint32, front bool) (h uintptr, end func()) {
	const popup = 0x80000000
	ex, show := uintptr(0x8|0x80|0x08000000), uintptr(4) // topmost, a tool window, never active
	if front {
		ex, show = 0x80, 5
	}
	return window(ex, popup, show, front, func(mon rect) rect { return mon }, func(w, h int) []uint32 { return px })
}

// appWindow is a window as any app has it, in front of all others. It is over a backdrop too.
func appWindow(at rect) (h uintptr, end func()) {
	const topmost, overlapped = 0x8, 0x00CF0000
	return window(topmost, overlapped, 5, true, func(rect) rect { return at }, page)
}

// page is a sheet with lines of text.
func page(w, h int) []uint32 {
	px := make([]uint32, w*h)
	for i := range px {
		x, y := i%w, i/w
		if px[i] = 0xF4F4F7; y > 24 && y%24 > 9 && y%24 < 16 && x > 24 && x < w*7/10 {
			px[i] = 0x8A8DA4
		}
	}
	return px
}

// window opens a window on a thread of its own until end is called: where at says on the main monitor, with a picture in it if there is one.
func window(ex, style, show uintptr, front bool, at func(mon rect) rect, paint func(w, h int) []uint32) (h uintptr, end func()) {
	made, quit, gone := make(chan uintptr), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		runtime.LockOSThread()
		procThreadDpi.Call(perMonitorV2)
		registerBack()
		mon, _ := primary()
		r := at(mon)
		w, ht := r.r-r.l, r.b-r.t
		h, _, _ := procCreateWindow.Call(ex, uintptr(unsafe.Pointer(wide(backClass))), uintptr(unsafe.Pointer(wide("orbit-shell"))), style, uintptr(r.l), uintptr(r.t), uintptr(w), uintptr(ht), 0, 0, 0, 0)
		before := uintptr(windows.GetForegroundWindow())
		procShow.Call(h, show)
		if front {
			toFront(h)
		}
		if px := paint(int(w), int(ht)); px != nil {
			paintOn(h, px, w, ht)
		}
		made <- h
		for {
			var m message
			for {
				if r, _, _ := procPeek.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
					break
				}
				procDispatch.Call(uintptr(unsafe.Pointer(&m)))
			}
			select {
			case <-quit:
				if front && uintptr(windows.GetForegroundWindow()) == h { // the user goes on where they were
					if ok, _, _ := procIsWindow.Call(before); ok != 0 {
						procForeground.Call(before)
					}
				}
				procDestroy.Call(h)
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	h = <-made
	return h, sync.OnceFunc(func() { close(quit); <-gone })
}

func paintOn(h uintptr, px []uint32, w, ht int32) {
	dc, _, _ := procGetDC.Call(h)
	hd := dibHeader{size: 40, w: w, h: -ht, planes: 1, bits: 32}
	procSetDIBits.Call(dc, 0, 0, uintptr(w), uintptr(ht), 0, 0, 0, uintptr(ht), uintptr(unsafe.Pointer(&px[0])), uintptr(unsafe.Pointer(&hd)), 0)
	procReleaseDC.Call(h, dc)
}

// toFront makes a window of this thread the one in front. Windows lets only the program the last input went to do that,
// and that is the user's. But threads that share their input count as one: so this one joins the front window's for the
// moment. No key or click is made up. An administrator's window can't be joined, then it doesn't work.
func toFront(h uintptr) {
	me := windows.GetCurrentThreadId()
	for end := time.Now().Add(foregroundFor); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if r, _, _ := procForeground.Call(h); r != 0 && uintptr(windows.GetForegroundWindow()) == h {
			return
		}
		var its uint32
		f := windows.GetForegroundWindow()
		if f != 0 {
			its, _ = windows.GetWindowThreadProcessId(f, nil)
		}
		if hung, _, _ := procIsHung.Call(uintptr(f)); its == 0 || its == me || hung != 0 {
			continue
		}
		if r, _, _ := procAttachInput.Call(uintptr(me), uintptr(its), 1); r != 0 {
			procToTop.Call(h)
			procForeground.Call(h)
			procAttachInput.Call(uintptr(me), uintptr(its), 0)
		}
		if uintptr(windows.GetForegroundWindow()) == h {
			return
		}
		procShow.Call(h, 6) // SW_MINIMIZE, and SW_RESTORE: a window that comes back is often let to the front
		procShow.Call(h, 9)
	}
}

func inFront(h uintptr) bool {
	for end := time.Now().Add(foregroundFor); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if uintptr(windows.GetForegroundWindow()) == h {
			return true
		}
	}
	return false
}

// wallpaper is the mockups': their colours, with a dark and a light window on it, for w by h pixels.
func wallpaper(w, h int) []uint32 {
	px := make([]uint32, w*h)
	// centre, size (parts of the screen), colour, where it ends: the radial gradients of the mockups' .scene, front first
	blobs := [][8]float64{{.12, .95, .55, .70, 255, 77, 141, .62}, {.88, .08, .45, .60, 61, 107, 255, .62}, {.62, .78, .40, .55, 255, 154, 61, .60},
		{.22, .12, .45, .55, 138, 63, 252, .62}, {.50, .40, .30, .40, 18, 194, 176, .65}}
	type window struct {
		x, y, w, h float64
		c          uint32
	}
	wins := []window{{.10, .12, .46, .60, 0x1B1C26}, {.42, .22, .42, .58, 0xF4F4F7}}
	for i := range px {
		x, y := float64(i%w)/float64(w), float64(i/w)/float64(h)
		c := [3]float64{10, 13, 36}
		for j := len(blobs) - 1; j >= 0; j-- {
			b := blobs[j]
			a := 1 - math.Hypot((x-b[0])/b[2], (y-b[1])/b[3])/b[7]
			for k := range c {
				c[k] += (b[4+k] - c[k]) * max(0, a)
			}
		}
		px[i] = uint32(c[0])<<16 | uint32(c[1])<<8 | uint32(c[2])
		for _, r := range wins {
			if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h {
				px[i] = r.c
				if row := int((y-r.y)*float64(h)) % 24; row > 9 && row < 16 && x > r.x+.02 && x < r.x+r.w*.7 { // lines of text
					px[i] = 0x8A8DA4
				}
			}
		}
	}
	return px
}

// grab is what the main monitor shows.
func grab() *image.RGBA { mon, _ := primary(); return grabRect(mon) }

func grabRect(mon rect) *image.RGBA {
	w, h := mon.r-mon.l, mon.b-mon.t
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	dc, _, _ := procCompatDC.Call(screen)
	defer procDeleteDC.Call(dc)
	hd := dibHeader{size: 40, w: w, h: -h, planes: 1, bits: 32}
	var bits unsafe.Pointer
	bmp, _, _ := procDIBSection.Call(screen, uintptr(unsafe.Pointer(&hd)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelect.Call(dc, bmp)
	procBitBlt.Call(dc, 0, 0, uintptr(w), uintptr(h), screen, uintptr(mon.l), uintptr(mon.t), 0x40CC0020) // SRCCOPY|CAPTUREBLT
	procSelect.Call(dc, old)
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	for i, p := range unsafe.Slice((*uint32)(bits), w*h) {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = uint8(p>>16), uint8(p>>8), uint8(p), 255
	}
	return img
}

// maximised opens a common window of the tool's own, maximised, for a moment, and gives its rectangle.
func maximised() (r rect) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		procThreadDpi.Call(perMonitorV2)
		registerBack()
		const overlapped, maximize = 0x00CF0000, 3
		h, _, _ := procCreateWindow.Call(0, uintptr(unsafe.Pointer(wide(backClass))), uintptr(unsafe.Pointer(wide("orbit-shell"))), overlapped, 100, 100, 400, 300, 0, 0, 0, 0)
		procShow.Call(h, maximize)
		procWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
		procDestroy.Call(h)
	}()
	<-done
	return r
}

// ---- a slow PC -------------------------------------------------------------------------------------------

const slowness = 4 // times

// slowThreads is how many processes are being slowed down.
var slowThreads atomic.Int32

// slowDown lets a process run only a quarter of the time, a millisecond in every four, until done: what it does takes four
// times as long, evenly. A job object's CPU limit doesn't do: it lets a short burst, which is all that opening a panel is,
// run at full speed and stops the process afterwards. What Windows' compositor and the graphics card do for the shell is
// not slowed down. If this process ends, or the slowing does before the other has ended, the job kills that instead of leaving it asleep.
// gone is closed when the thread that does it has ended: at done, or with the process. It takes a whole processor and comes before all else,
// so it must not outlive what it is for.
func slowDown(pid int, done <-chan struct{}) (gone <-chan struct{}, err error) {
	p, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME|windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return nil, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		windows.CloseHandle(p)
		return nil, err
	}
	var limit windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limit.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limit)), uint32(unsafe.Sizeof(limit))); err == nil {
		err = windows.AssignProcessToJobObject(job, p)
	}
	if err != nil {
		windows.CloseHandle(job)
		windows.CloseHandle(p)
		return nil, err
	}
	ended := make(chan struct{})
	slowThreads.Add(1)
	go func() {
		defer close(ended)
		defer slowThreads.Add(-1)
		runtime.LockOSThread() // never unlocked: the thread ends with this, and its priority
		defer windows.CloseHandle(job)
		defer windows.CloseHandle(p)
		procPriority.Call(uintptr(windows.CurrentThread()), 15)
		var freq, now int64
		procQPF.Call(uintptr(unsafe.Pointer(&freq)))
		wait := func(d time.Duration) { // Windows' timers are too coarse
			procQPC.Call(uintptr(unsafe.Pointer(&now)))
			for end := now + int64(d)*freq/int64(time.Second); now < end; {
				procQPC.Call(uintptr(unsafe.Pointer(&now)))
			}
		}
		for {
			select {
			case <-done:
				return
			default:
			}
			if r, _ := windows.WaitForSingleObject(p, 0); r == windows.WAIT_OBJECT_0 { // nobody is left to slow down
				return
			}
			procSuspend.Call(uintptr(p))
			wait((slowness - 1) * time.Millisecond)
			procResume.Call(uintptr(p))
			wait(time.Millisecond)
		}
	}()
	return ended, nil
}

// slowed measures how much slower than the CPU this process runs.
func slowed() float64 {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cpu := func() time.Duration {
		var a, b, kernel, user windows.Filetime
		procThreadTimes.Call(uintptr(windows.CurrentThread()), uintptr(unsafe.Pointer(&a)), uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
		t := func(f windows.Filetime) time.Duration {
			return time.Duration(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) * 100
		}
		return t(kernel) + t(user)
	}
	from, used := time.Now(), cpu()
	for x := 1.0; time.Since(from) < 600*time.Millisecond; {
		x = math.Sqrt(x + 1)
	}
	return round(float64(time.Since(from)) / float64(max(cpu()-used, 1)))
}
