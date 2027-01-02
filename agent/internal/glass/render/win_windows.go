// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"encoding/binary"
	"fmt"
	"slices"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"orbit/internal/glass/core"
)

// The windows. A surface has two: one that draws, as big as the screen so that things can grow and overshoot
// without a window that has to follow, and that lets every click through; and one that draws nothing and takes the
// pointer exactly where the surface is solid. A hot edge is such an invisible window too: 2 px that cost nothing
// until the pointer comes.

var (
	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procGetMessageW           = user32.NewProc("GetMessageW")
	procPeekMessageW          = user32.NewProc("PeekMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessageW      = user32.NewProc("DispatchMessageW")
	procPostMessageW          = user32.NewProc("PostMessageW")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procShowWindow            = user32.NewProc("ShowWindow")
	procSetWindowPos          = user32.NewProc("SetWindowPos")
	procBeginDefer            = user32.NewProc("BeginDeferWindowPos")
	procDefer                 = user32.NewProc("DeferWindowPos")
	procEndDefer              = user32.NewProc("EndDeferWindowPos")
	procSetWindowRgn          = user32.NewProc("SetWindowRgn")
	procSetLayeredWindowAttrs = user32.NewProc("SetLayeredWindowAttributes")
	procSetPropW              = user32.NewProc("SetPropW")
	procRemovePropW           = user32.NewProc("RemovePropW")
	procLoadCursorW           = user32.NewProc("LoadCursorW")
	procSetTimer              = user32.NewProc("SetTimer")
	procKillTimer             = user32.NewProc("KillTimer")
	procGetCursorPos          = user32.NewProc("GetCursorPos")
	procSetCapture            = user32.NewProc("SetCapture")
	procReleaseCapture        = user32.NewProc("ReleaseCapture")
	procTrackMouseEvent       = user32.NewProc("TrackMouseEvent")
	procClientToScreen        = user32.NewProc("ClientToScreen")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procSetFocus              = user32.NewProc("SetFocus")
	procSendInput             = user32.NewProc("SendInput")
	procGetWindowRect         = user32.NewProc("GetWindowRect")
	procGetWindowLongPtrW     = user32.NewProc("GetWindowLongPtrW")
	procGetClassNameW         = user32.NewProc("GetClassNameW")
	procMonitorFromPoint      = user32.NewProc("MonitorFromPoint")
	procMonitorFromWindow     = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW       = user32.NewProc("GetMonitorInfoW")
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	procSetThreadDpiContext   = user32.NewProc("SetThreadDpiAwarenessContext")
	procSetWinEventHook       = user32.NewProc("SetWinEventHook")
	procUnhookWinEvent        = user32.NewProc("UnhookWinEvent")
	procRegisterHotKey        = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey      = user32.NewProc("UnregisterHotKey")
	procRegisterWindowMsgW    = user32.NewProc("RegisterWindowMessageW")
	procCreatePopupMenu       = user32.NewProc("CreatePopupMenu")
	procAppendMenuW           = user32.NewProc("AppendMenuW")
	procTrackPopupMenuEx      = user32.NewProc("TrackPopupMenuEx")
	procDestroyMenu           = user32.NewProc("DestroyMenu")
	procSetWindowCompAttr     = user32.NewProc("SetWindowCompositionAttribute")
	procIsIconic              = user32.NewProc("IsIconic")
	procIsWindow              = user32.NewProc("IsWindow")
	procSessionNotify         = wtsapi32.NewProc("WTSRegisterSessionNotification")
	procSessionForget         = wtsapi32.NewProc("WTSUnRegisterSessionNotification")
	procGetDpiForMonitor      = shcore.NewProc("GetDpiForMonitor")
	procCreateRectRgn         = gdi32.NewProc("CreateRectRgn")
	procCombineRgn            = gdi32.NewProc("CombineRgn")
	procDeleteObject          = gdi32.NewProc("DeleteObject")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmRegisterThumbnail  = dwmapi.NewProc("DwmRegisterThumbnail")
	procDwmUnregisterThumb    = dwmapi.NewProc("DwmUnregisterThumbnail")
	procDwmUpdateThumbnail    = dwmapi.NewProc("DwmUpdateThumbnailProperties")
	procDwmQueryThumbSize     = dwmapi.NewProc("DwmQueryThumbnailSourceSize")
)

const (
	wsPopup           = 0x80000000
	wsExTopmost       = 0x8
	wsExTransparent   = 0x20
	wsExToolWindow    = 0x80
	wsExLayered       = 0x80000
	wsExNoRedirection = 0x200000
	wsExNoActivate    = 0x08000000
	// No size, no move, no activate, no owner z-order. And no redraw: the compositor draws our windows, none has a picture of its own to
	// repaint, and Windows' look for one is up to half the time that showing them takes.
	swpFlags         = 0x1 | 0x2 | 0x10 | 0x200 | 0x8
	swpNoActivate    = 0x10 | 0x200
	swpShow          = 0x40
	wmDestroy        = 0x0002
	wmActivate       = 0x0006
	wmSettingChange  = 0x001A
	wmMouseActivate  = 0x0021
	wmDisplayChange  = 0x007E
	wmKeyDown        = 0x0100
	wmKeyUp          = 0x0101
	wmChar           = 0x0102
	wmSysKeyDown     = 0x0104
	wmSysKeyUp       = 0x0105
	wmSysCommand     = 0x0112
	wmTimer          = 0x0113
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmRButtonUp      = 0x0205
	wmMouseWheel     = 0x020A
	wmCaptureChanged = 0x0215
	wmPowerBroadcast = 0x0218
	wmMouseLeave     = 0x02A3
	wmSessionChange  = 0x02B1
	wmHotkey         = 0x0312
	wmDpiChanged     = 0x02E0
	wmDo             = 0x8000 + 1 // functions wait in Shell.todo
	wmKey            = 0x8000 + 2 // from the keyboard hook: a core.KeyMsg
	wmAppBar         = 0x8000 + 3 // from Explorer: an app went full screen, or no longer is
	wmFront          = 0x8000 + 4 // only in the record: another window came to the front
	eventForeground  = 0x0003
	idcArrow         = 32512
)

type winMsg struct {
	hwnd           uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

type wndClassEx struct {
	size, style         uint32
	proc                uintptr
	clsExtra, wndExtra  int32
	instance            windows.Handle
	icon, cursor, brush uintptr
	menuName, className *uint16
	iconSm              uintptr
}

var registerClass = sync.OnceValue(func() error {
	c := wndClassEx{proc: windows.NewCallback(windowProc), className: wide(className)}
	c.size = uint32(unsafe.Sizeof(c))
	c.cursor, _, _ = procLoadCursorW.Call(0, idcArrow)
	windows.GetModuleHandleEx(0, nil, &c.instance)
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
		return fmt.Errorf("RegisterClassEx: %w", e)
	}
	return nil
})

func newWindow(ex uint32, r box4) uintptr {
	h, _, e := procCreateWindowExW.Call(uintptr(ex), uintptr(unsafe.Pointer(wide(className))), 0, wsPopup,
		uintptr(r.l), uintptr(r.t), uintptr(r.r-r.l), uintptr(r.b-r.t), 0, 0, 0, 0)
	if h == 0 {
		panic(fmt.Errorf("CreateWindowEx: %w", e))
	}
	return h
}

// newGlassWindow is a window that shows the compositor's visuals, with the live desktop behind it for the glass.
func newGlassWindow(mon box4) uintptr {
	// Explorer mustn't take it for a full-screen app: that is what the property says, besides its size.
	h := newWindow(wsExNoRedirection|wsExToolWindow|wsExNoActivate|wsExTopmost|wsExLayered|wsExTransparent, glassBox(mon))
	procSetPropW.Call(h, uintptr(unsafe.Pointer(wide("NonRudeHWND"))), 1)
	procSetLayeredWindowAttrs.Call(h, 0, 255, 2)
	on := uint32(1)
	set := func(attr uintptr) uintptr {
		hr, _, _ := procDwmSetWindowAttribute.Call(h, attr, uintptr(unsafe.Pointer(&on)), 4)
		return hr
	}
	set(3)                            // DWMWA_TRANSITIONS_FORCEDISABLED
	set(12)                           // DWMWA_EXCLUDED_FROM_PEEK
	if hr := set(17); int32(hr) < 0 { // DWMWA_USE_HOSTBACKDROPBRUSH: Windows 11
		accent := struct{ state, flags, color, animation uint32 }{state: 5} // ACCENT_ENABLE_HOSTBACKDROP: Windows 10
		data := struct {
			attr uint32
			data unsafe.Pointer
			size uintptr
		}{19, unsafe.Pointer(&accent), unsafe.Sizeof(accent)}
		procSetWindowCompAttr.Call(h, uintptr(unsafe.Pointer(&data)))
	}
	return h
}

func newInputWindow() uintptr {
	return newWindow(wsExNoRedirection|wsExToolWindow|wsExNoActivate|wsExTopmost, box4{})
}

func destroyWindow(h uintptr) {
	if h != 0 {
		procRemovePropW.Call(h, uintptr(unsafe.Pointer(wide("NonRudeHWND"))))
		procDestroyWindow.Call(h)
	}
}

// shapeWindow puts an input window over rects (screen px) and nowhere else; without any it hides it.
func shapeWindow(h uintptr, rs []box4) {
	if len(rs) == 0 {
		procShowWindow.Call(h, 0)
		return
	}
	if b, old := bounds(rs), windowRect(h); (b.l != old.l || b.t != old.t) && windows.IsWindowVisible(windows.HWND(h)) {
		procSetWindowRgn.Call(h, 0, 0) // moved, its old shape would be off its place for a moment, and a click there would be lost
	}
	cutWindow(h, rs)
	procShowWindow.Call(h, 4) // SW_SHOWNOACTIVATE
}

// cutWindow gives a window the shape of rects, there is at least one, and doesn't show it.
func cutWindow(h uintptr, rs []box4) {
	b := bounds(rs)
	procSetWindowPos.Call(h, 0, uintptr(b.l), uintptr(b.t), uintptr(b.r-b.l), uintptr(b.b-b.t), swpNoActivate|0x4)
	all, _, _ := procCreateRectRgn.Call(0, 0, 0, 0)
	for _, r := range rs {
		one, _, _ := procCreateRectRgn.Call(uintptr(r.l-b.l), uintptr(r.t-b.t), uintptr(r.r-b.l), uintptr(r.b-b.t))
		procCombineRgn.Call(all, all, one, 2) // RGN_OR
		procDeleteObject.Call(one)
	}
	if ok, _, _ := procSetWindowRgn.Call(h, all, 0); ok == 0 { // else the window owns it
		procDeleteObject.Call(all)
	}
}

// stackWindows shows windows on top of all others, the first in front. In one go: each change alone costs a good part of a
// millisecond.
func stackWindows(hs []uintptr) {
	at, after := uintptr(0), ^uintptr(0) // HWND_TOPMOST
	if at, _, _ = procBeginDefer.Call(uintptr(len(hs))); at != 0 {
		for _, h := range hs {
			if at, _, _ = procDefer.Call(at, h, after, 0, 0, 0, 0, swpFlags|swpShow); at == 0 {
				break
			}
			after = h
		}
	}
	if at != 0 {
		if ok, _, _ := procEndDefer.Call(at); ok != 0 {
			return
		}
	}
	for _, h := range slices.Backward(hs) {
		procSetWindowPos.Call(h, ^uintptr(0), 0, 0, 0, 0, swpFlags|swpShow)
	}
}

// pump runs the messages that wait on this thread.
func pump() {
	var m winMsg
	for {
		if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
			return
		}
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// ---- the PC --------------------------------------------------------------------------------------------

// screenEnv is what makes everything be built again when it changes.
type screenEnv struct {
	mon    box4
	area   box4 // mon without the Windows taskbar, while that is there: the shell's screen
	dpi    uint32
	name   string
	opaque bool // Windows' transparency effects are off, or high contrast is on
	still  bool // its animation effects are off
}

func (e screenEnv) geometry() geometry { return geometry{e.mon, e.dpi, e.name} }

func (e screenEnv) scale() float64 { return float64(e.dpi) / 96 }

// key names the screen for core.Look.
func (e screenEnv) key() string {
	return fmt.Sprintf("%dx%d@%d", e.mon.r-e.mon.l, e.mon.b-e.mon.t, e.dpi)
}

func (e screenEnv) screen() core.Screen {
	return core.Screen{W: float64(e.area.r-e.area.l) / e.scale(), H: float64(e.area.b-e.area.t) / e.scale(), Scale: e.scale(), Mon: e.name}
}

type monitorInfo struct {
	size      uint32
	mon, work box4
	flags     uint32
	name      [32]uint16
}

func monitorOf(h uintptr) (m monitorInfo) {
	m.size = uint32(unsafe.Sizeof(m))
	procGetMonitorInfoW.Call(h, uintptr(unsafe.Pointer(&m)))
	return m
}

func primaryMonitor() uintptr {
	h, _, _ := procMonitorFromPoint.Call(0, 1) // MONITOR_DEFAULTTOPRIMARY
	return h
}

// mainScreenNow reads the part of it that costs nothing: no other program is asked.
func mainScreenNow() geometry {
	h := primaryMonitor()
	m := monitorOf(h)
	g := geometry{mon: m.mon, dpi: 96, name: windows.UTF16ToString(m.name[:])}
	var x, y uint32
	if hr, _, _ := procGetDpiForMonitor.Call(h, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); int32(hr) >= 0 && x > 0 {
		g.dpi = x
	}
	if forcedScale > 0 {
		g.dpi = uint32(96 * forcedScale)
	}
	return g
}

// monitorAt says whether a screen has a pixel. A variable, so that tests can say so.
var monitorAt = func(x, y int32) bool {
	h, _, _ := procMonitorFromPoint.Call(uintptr(uint32(x))|uintptr(uint32(y))<<32, 0) // MONITOR_DEFAULTTONULL
	return h != 0
}

// cursorPos is where the pointer is. A variable, so that tests can put it somewhere without moving the user's.
var cursorPos = func() (x, y int32) {
	var p struct{ x, y int32 }
	if ok, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); ok == 0 { // the lock screen or a UAC prompt has it: it is on nothing of ours
		return -1 << 20, -1 << 20
	}
	return p.x, p.y
}

func windowRect(h uintptr) (r box4) {
	procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return r
}

// readEnv reads it; trayGone says that the Windows taskbar is hidden.
func readEnv(trayGone bool) screenEnv {
	g := mainScreenNow()
	e := screenEnv{mon: g.mon, area: g.mon, dpi: g.dpi, name: g.name}
	if !trayGone {
		e.area = besideTray(g.mon)
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE); err == nil {
		v, _, err := k.GetIntegerValue("EnableTransparency")
		e.opaque = err == nil && v == 0
		k.Close()
	}
	contrast := struct {
		size, flags uint32
		scheme      uintptr
	}{size: 16}
	if r, _, _ := procSystemParametersInfoW.Call(0x42, 16, uintptr(unsafe.Pointer(&contrast)), 0); r != 0 && contrast.flags&1 != 0 {
		e.opaque = true
	}
	on := uint32(1)
	procSystemParametersInfoW.Call(0x1042, 0, uintptr(unsafe.Pointer(&on)), 0) // SPI_GETCLIENTAREAANIMATION
	e.still = on == 0
	return e
}

// besideTray is what the Windows taskbar leaves of the screen; all of it when it hides itself.
func besideTray(mon box4) box4 {
	const abmGetState, abmGetTaskbarPos, autoHide = 4, 5, 1
	if core.AppBar(abmGetState, &core.AppBarData{})&autoHide != 0 {
		return mon
	}
	var d core.AppBarData
	if core.AppBar(abmGetTaskbarPos, &d) == 0 {
		return mon
	}
	return without(mon, box4{d.Rect.Left, d.Rect.Top, d.Rect.Right, d.Rect.Bottom})
}

// fullScreenApp says whether the window in front covers the primary screen.
func fullScreenApp(mon box4) bool {
	h := uintptr(windows.GetForegroundWindow())
	if h == 0 {
		return false
	}
	if at, _, _ := procMonitorFromWindow.Call(h, 0); at != primaryMonitor() {
		return false
	}
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
	var name [64]uint16
	n, _, _ := procGetClassNameW.Call(h, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	class := windows.UTF16ToString(name[:n])
	if pid == windows.GetCurrentProcessId() && class == className {
		return false
	}
	var r box4
	procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	const gwlStyle = -16
	i := gwlStyle
	style, _, _ := procGetWindowLongPtrW.Call(h, uintptr(i))
	return fillsScreen(r, mon, uint32(style), class)
}

// takeForeground makes h the active window. Windows allows it to the process the last input went to; an empty
// mouse move of our own makes that us when it was a key another app got (as PowerToys Run does).
// It says whether it is the active one then: Windows may keep another in front.
func takeForeground(h uintptr) bool {
	procShowWindow.Call(h, 5)
	if r, _, _ := procSetForegroundWindow.Call(h); r == 0 || uintptr(windows.GetForegroundWindow()) != h {
		var nothing [40]byte // INPUT, a mouse one, all zero
		procSendInput.Call(1, uintptr(unsafe.Pointer(&nothing[0])), unsafe.Sizeof(nothing))
		procSetForegroundWindow.Call(h)
	}
	procSetFocus.Call(h)
	return uintptr(windows.GetForegroundWindow()) == h
}

// toFront is how the shell takes the keyboard. A variable for the tests: no other program may lose it to them, and a locked PC gives it to nobody.
var toFront = takeForeground

// fullSpeed is for the thread the shell lives on. Orbithread mostly has no window in front, and Windows runs the threads of
// such programs slower to save power, on battery above all: a panel would open late. The thread sleeps unless something
// happens, so this costs nothing at rest. false: Windows doesn't know this (before 1709) or refused.
func fullSpeed() bool {
	const aboveNormal, powerThrottling = 1, 3
	me := uintptr(windows.CurrentThread())
	procSetThreadPriority.Call(me, aboveNormal)
	state := struct{ version, control, state uint32 }{1, 1, 0} // execution speed: never slowed down
	r, _, _ := procSetThreadInformation.Call(me, powerThrottling, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state))
	return r != 0
}

// ---- window previews -----------------------------------------------------------------------------------

// thumbProps is DWM_THUMBNAIL_PROPERTIES, which dwmapi.h packs without gaps: flags, two rects, the opacity in one
// byte, visible, client area only.
type thumbProps [45]byte

func registerThumb(on, of uintptr) (h uintptr, ok bool) {
	p := new(uintptr)
	hr, _, _ := procDwmRegisterThumbnail.Call(on, of, uintptr(unsafe.Pointer(p)))
	return *p, int32(hr) >= 0 && *p != 0
}

// placeThumb fills r with the preview, but for a margin on each side; false: the window has no picture.
func placeThumb(h uintptr, r box4, margin int32, opacity uint8) bool {
	var size struct{ w, h int32 }
	if hr, _, _ := procDwmQueryThumbSize.Call(h, uintptr(unsafe.Pointer(&size))); int32(hr) < 0 || size.w <= 0 || size.h <= 0 {
		return false
	}
	to := box4{r.l + margin, r.t + margin, r.r - margin, r.b - margin}
	from := cropped(size.w, size.h, to.r-to.l, to.b-to.t)
	var p thumbProps
	for i, v := range []int32{0x1 | 0x2 | 0x4 | 0x8 | 0x10, to.l, to.t, to.r, to.b, from.l, from.t, from.r, from.b} {
		binary.LittleEndian.PutUint32(p[i*4:], uint32(v))
	}
	p[36], p[37] = opacity, 1
	hr, _, _ := procDwmUpdateThumbnail.Call(h, uintptr(unsafe.Pointer(&p)))
	return int32(hr) >= 0
}

func freeThumb(h uintptr) { procDwmUnregisterThumb.Call(h) }

var (
	procSetThreadPriority    = kernel32.NewProc("SetThreadPriority")
	procSetThreadInformation = kernel32.NewProc("SetThreadInformation")

	procQPC = kernel32.NewProc("QueryPerformanceCounter")
	procQPF = kernel32.NewProc("QueryPerformanceFrequency")
	qpf     = sync.OnceValue(func() int64 {
		var f int64
		procQPF.Call(uintptr(unsafe.Pointer(&f)))
		return max(f, 1)
	})
)

// clock is a steady time finer than Go's on Windows.
func clock() time.Duration {
	var c int64
	procQPC.Call(uintptr(unsafe.Pointer(&c)))
	f := qpf()
	return time.Duration(c/f)*time.Second + time.Duration(c%f*int64(time.Second)/f)
}
