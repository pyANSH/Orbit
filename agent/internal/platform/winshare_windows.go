// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Window sharing (PROTOCOL 20.6): the Alt+Tab windows with app names and icons, their visible frames, bringing one
// to the front, fitting it to a size, and the mouse pointer for the viewer to draw. Window ids are HWNDs;
// coordinates are physical desktop px (the manifest makes the process per-monitor v2 DPI aware). Every function is
// safe from any goroutine.

var (
	procInternalGetWindowText = user32.NewProc("InternalGetWindowText")
	procSendMessageTimeoutW   = user32.NewProc("SendMessageTimeoutW")
	procGetClassLongPtrW      = user32.NewProc("GetClassLongPtrW")
	procGetShellWindow        = user32.NewProc("GetShellWindow")
	procBringWindowToTop      = user32.NewProc("BringWindowToTop")
	procAttachThreadInput     = user32.NewProc("AttachThreadInput")
	procGetObjectW            = gdi32.NewProc("GetObjectW")
)

const (
	maxShareWindows          = 64
	dwmwaExtendedFrameBounds = 9
	dwmwaCloaked             = 14
	wsExAppWindow            = 0x00040000
	wsThickFrame             = 0x00040000
	wmGetIcon                = 0x007F
	iconBig, iconSmall2      = 1, 2
	smtoAbortIfHung          = 0x2
	gclpHIcon, gclpHIconSm   = ^uintptr(13), ^uintptr(33) // GCLP_HICON (-14), GCLP_HICONSM (-34)
	diMask                   = 0x1
	iconPx                   = 32
	smCxSizeFrame            = 32
	smCxPaddedBorder         = 92
	swShowMinNoActive        = 7
	wpfRestoreToMaximized    = 0x2
	monitorDefaultToNearest  = 2
)

// ---- windows -------------------------------------------------------------------------------------------

var enumWins struct {
	sync.Mutex
	list []uintptr
}

var enumWindowsProc = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(hwnd, _ uintptr) uintptr {
		enumWins.list = append(enumWins.list, hwnd)
		return 1
	})
})

// topWindows returns the top-level windows front to back.
func topWindows() ([]uintptr, error) {
	enumWins.Lock()
	defer enumWins.Unlock()
	enumWins.list = enumWins.list[:0]
	if err := windows.EnumWindows(enumWindowsProc(), nil); err != nil {
		return nil, fmt.Errorf("EnumWindows: %w", err)
	}
	return slices.Clone(enumWins.list), nil
}

// ListWindows returns the windows Alt+Tab shows, front to back, without Orbit's own. Asks every window for its
// icon (at most 2 × 50 ms each for a busy one, nothing for a hung one); app names and icons are cached.
func ListWindows() ([]WindowInfo, error) { return listWindows(false) }

// ListTestWindows is ListWindows with Orbit's own dashboard window (not the flyout) where it is in the order: a test
// session (PROTOCOL 66.2) may be testing Orbit itself.
func ListTestWindows() ([]WindowInfo, error) { return listWindows(true) }

// dashboardHWND is the dashboard's main window (0: closed, or the tray flyout).
func dashboardHWND() uint64 {
	win.Lock()
	defer win.Unlock()
	if win.flyMode {
		return 0
	}
	return uint64(win.hwnd)
}

func listWindows(withDashboard bool) ([]WindowInfo, error) {
	hwnds, err := topWindows()
	if err != nil {
		return nil, err
	}
	self, dash := windows.GetCurrentProcessId(), uint64(0)
	if withDashboard {
		dash = dashboardHWND()
	}
	out := []WindowInfo{}
	for _, h := range hwnds {
		if len(out) == maxShareWindows {
			break
		}
		if !altTabWindow(h) || windowPID(h) == self && !ownWindowListed(uint64(h), dash, withDashboard) {
			continue
		}
		title := WindowTitle(uint64(h))
		r, minimized, ok := windowFrame(h)
		if title == "" || !ok || r.Empty() {
			continue
		}
		out = append(out, WindowInfo{ID: uint64(h), Title: title, App: windowAppName(h, title), Icon: windowIcon(h),
			Rect: r, Minimized: minimized})
	}
	return out, nil
}

// altTabWindow: visible, not cloaked (other virtual desktops, suspended UWP frames), not a tool or no-activate
// window, unowned (unless it asks for a taskbar button), not the desktop.
func altTabWindow(h uintptr) bool {
	if !windows.IsWindowVisible(windows.HWND(h)) {
		return false
	}
	ex, _, _ := procGetWindowLongPtrW.Call(h, gwlExStyle)
	if ex&wsExAppWindow == 0 {
		if ex&(wsExToolWindow|wsExNoActivate) != 0 {
			return false
		}
		if root, _, _ := procGetAncestor.Call(h, gaRootOwner); root != h {
			return false
		}
	}
	if shell, _, _ := procGetShellWindow.Call(); shell == h {
		return false
	}
	return !cloaked(h)
}

func cloaked(h uintptr) bool {
	var v uint32
	return windows.DwmGetWindowAttribute(windows.HWND(h), dwmwaCloaked, unsafe.Pointer(&v), 4) == nil && v != 0
}

func windowPID(h uintptr) uint32 {
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
	return pid
}

// windowFrame returns the visible frame; for a minimised window the one it restores to.
func windowFrame(h uintptr) (r image.Rectangle, minimized, ok bool) {
	if ic, _, _ := procIsIconic.Call(h); ic != 0 {
		r, ok := normalFrame(h)
		return r, true, ok
	}
	fr, ok := extendedFrame(h)
	return fr.image(), false, ok
}

// extendedFrame is the DWM extended frame bounds (the window rect without the invisible resize borders), else the
// window rect.
func extendedFrame(h uintptr) (rect, bool) {
	var fr rect
	if windows.DwmGetWindowAttribute(windows.HWND(h), dwmwaExtendedFrameBounds, unsafe.Pointer(&fr), uint32(unsafe.Sizeof(fr))) == nil {
		return fr, true
	}
	ok, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&fr)))
	return fr, ok != 0
}

func (r rect) image() image.Rectangle {
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

// normalFrame estimates the visible frame of a window's restored position (WINDOWPLACEMENT, workspace coordinates)
// in screen px.
func normalFrame(h uintptr) (image.Rectangle, bool) {
	wp := windowPlacement{}
	wp.Length = uint32(unsafe.Sizeof(wp))
	if ok, _, _ := procGetWindowPlacement.Call(h, uintptr(unsafe.Pointer(&wp))); ok == 0 {
		return image.Rectangle{}, false
	}
	dx, dy := workspaceOffset(h)
	r := wp.NormalPosition
	l, t, rr, b := invisibleBorders(h)
	return image.Rect(int(r.Left+dx+l), int(r.Top+dy+t), int(r.Right+dx-rr), int(r.Bottom+dy-b)), true
}

// workspaceOffset converts WINDOWPLACEMENT rects of h (workspace coordinates: relative to the primary monitor's
// work area, except for tool windows) to screen coordinates.
func workspaceOffset(h uintptr) (dx, dy int32) {
	if ex, _, _ := procGetWindowLongPtrW.Call(h, gwlExStyle); ex&wsExToolWindow != 0 {
		return 0, 0
	}
	mon, _, _ := procMonitorFromPoint.Call(0, 1) // (0,0), MONITOR_DEFAULTTOPRIMARY
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); mon == 0 || ok == 0 {
		return 0, 0
	}
	return mi.Work.Left - mi.Monitor.Left, mi.Work.Top - mi.Monitor.Top
}

// invisibleBorders estimates the invisible resize borders of a sizable window (Windows 10/11 draw no border
// there; the top one is visible) for when DWM can't tell (minimised windows).
func invisibleBorders(h uintptr) (l, t, r, b int32) {
	if st, _, _ := procGetWindowLongPtrW.Call(h, gwlStyle); st&wsThickFrame == 0 {
		return 0, 0, 0, 0
	}
	dpi := dpiForWindow(h)
	bw := max(0, metric(smCxSizeFrame, dpi)+metric(smCxPaddedBorder, dpi)-1)
	return bw, 0, bw, bw
}

// WindowState returns a window's visible frame; ok=false when it is gone or hidden.
func WindowState(id uint64) (r image.Rectangle, minimized, ok bool) {
	h := uintptr(id)
	if !windows.IsWindow(windows.HWND(h)) || !windows.IsWindowVisible(windows.HWND(h)) {
		return image.Rectangle{}, false, false
	}
	return windowFrame(h)
}

// WindowTitle returns a window's title without sending it a message (never blocks on a hung app).
func WindowTitle(id uint64) string {
	var buf [512]uint16
	n, _, _ := procInternalGetWindowText.Call(uintptr(id), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return strings.TrimSpace(windows.UTF16ToString(buf[:min(int(n), len(buf))]))
}

// FocusWindow restores a window if minimised and brings it to the front. Blocks up to ~100 ms (Windows applies a
// foreground change asynchronously); an error when Windows refused.
func FocusWindow(id uint64) error {
	h := uintptr(id)
	if !windows.IsWindow(windows.HWND(h)) {
		return errors.New("window closed")
	}
	if ic, _, _ := procIsIconic.Call(h); ic != 0 {
		procShowWindow.Call(h, swRestore)
	}
	if IsFrontWindow(id) {
		return nil
	}
	if r, _, _ := procSetForegroundWindow.Call(h); r == 0 || !waitFront(id, 30*time.Millisecond) {
		forceForeground(h)
	}
	if waitFront(id, 100*time.Millisecond) {
		return nil
	}
	return errors.New("Windows didn't let the window come to the front")
}

// forceForeground attaches this thread's input to the foreground window's thread, which lifts the foreground lock.
func forceForeground(h uintptr) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var m winMsg
	procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0) // PM_NOREMOVE: gives this thread an input queue
	self := windows.GetCurrentThreadId()
	fg := windows.GetForegroundWindow()
	tid, _ := windows.GetWindowThreadProcessId(fg, nil)
	attached := false
	if fg != 0 && tid != 0 && tid != self {
		r, _, _ := procAttachThreadInput.Call(uintptr(self), uintptr(tid), 1)
		attached = r != 0
	}
	procBringWindowToTop.Call(h)
	procSetForegroundWindow.Call(h)
	if attached {
		procAttachThreadInput.Call(uintptr(self), uintptr(tid), 0)
	}
}

func waitFront(id uint64, d time.Duration) bool {
	for end := time.Now().Add(d); ; time.Sleep(10 * time.Millisecond) {
		if IsFrontWindow(id) {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// IsFrontWindow: the foreground window is id, one it owns (a dialog), or a popup of id's process (menus,
// tooltips, unowned dialogs) — but not another of that process's main windows.
func IsFrontWindow(id uint64) bool {
	fg := uintptr(windows.GetForegroundWindow())
	h := uintptr(id)
	if fg == 0 || h == 0 {
		return false
	}
	if fg == h {
		return true
	}
	if root, _, _ := procGetAncestor.Call(fg, gaRootOwner); root == h {
		return true
	}
	pid := windowPID(fg)
	return pid != 0 && pid == windowPID(h) && !altTabWindow(fg)
}

// FitWindow resizes a window so its visible frame is w×h px, clamped to (and kept within) the work area of its
// monitor; a maximised window is restored first, a minimised one gets that size when it is restored. restore puts
// the window back where and how it was (if it still exists). Never activates it.
func FitWindow(id uint64, w, h int) (restore func(), err error) {
	hw := uintptr(id)
	if !windows.IsWindow(windows.HWND(hw)) {
		return nil, errors.New("window closed")
	}
	if w <= 0 || h <= 0 {
		return nil, errors.New("invalid size")
	}
	saved := windowPlacement{}
	saved.Length = uint32(unsafe.Sizeof(saved))
	if ok, _, e := procGetWindowPlacement.Call(hw, uintptr(unsafe.Pointer(&saved))); ok == 0 {
		return nil, fmt.Errorf("GetWindowPlacement: %w", e)
	}
	mon, _, _ := procMonitorFromWindow.Call(hw, monitorDefaultToNearest)
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); mon == 0 || ok == 0 {
		return nil, errors.New("no monitor for the window")
	}
	wk := mi.Work
	fw, fh := min(int32(w), wk.Right-wk.Left), min(int32(h), wk.Bottom-wk.Top)

	if ic, _, _ := procIsIconic.Call(hw); ic != 0 { // change what it restores to
		p := saved
		dx, dy := workspaceOffset(hw)
		l, t, r, b := invisibleBorders(hw)
		x, y := clampInto(p.NormalPosition.Left+dx+l, p.NormalPosition.Top+dy+t, fw, fh, wk)
		p.NormalPosition = rect{x - l - dx, y - t - dy, x + fw + r - dx, y + fh + b - dy}
		p.Flags &^= wpfRestoreToMaximized
		p.ShowCmd = swShowMinNoActive
		if ok, _, e := procSetWindowPlacement.Call(hw, uintptr(unsafe.Pointer(&p))); ok == 0 {
			return nil, fmt.Errorf("SetWindowPlacement: %w", e)
		}
	} else {
		if z, _, _ := procIsZoomed.Call(hw); z != 0 {
			procShowWindow.Call(hw, swShowNoActivate)
		}
		var wr rect
		if ok, _, e := procGetWindowRect.Call(hw, uintptr(unsafe.Pointer(&wr))); ok == 0 {
			return nil, fmt.Errorf("GetWindowRect: %w", e)
		}
		fr, _ := extendedFrame(hw)
		l, t, r, b := fr.Left-wr.Left, fr.Top-wr.Top, wr.Right-fr.Right, wr.Bottom-fr.Bottom
		x, y := clampInto(fr.Left, fr.Top, fw, fh, wk)
		if ok, _, e := procSetWindowPos.Call(hw, 0, uintptr(x-l), uintptr(y-t), uintptr(fw+l+r), uintptr(fh+t+b),
			swpNoZOrder|swpNoActivate); ok == 0 {
			return nil, fmt.Errorf("SetWindowPos: %w", e) // e.g. an elevated window
		}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if !windows.IsWindow(windows.HWND(hw)) {
				return
			}
			p := saved
			switch p.ShowCmd {
			case swShowNormal:
				p.ShowCmd = swShowNoActivate
			case 2: // SW_SHOWMINIMIZED
				p.ShowCmd = swShowMinNoActive
			}
			procSetWindowPlacement.Call(hw, uintptr(unsafe.Pointer(&p)))
		})
	}, nil
}

// clampInto moves a w×h rect at x,y as little as possible to lie within wk (w, h fit).
func clampInto(x, y, w, h int32, wk rect) (int32, int32) {
	x, y = min(x, wk.Right-w), min(y, wk.Bottom-h)
	return max(x, wk.Left), max(y, wk.Top)
}

// WorkArea returns m without the taskbar (and docked app bars).
func WorkArea(m Monitor) image.Rectangle {
	full := image.Rect(m.X, m.Y, m.X+m.Width, m.Y+m.Height)
	r := rect{int32(m.X), int32(m.Y), int32(m.X + m.Width), int32(m.Y + m.Height)}
	mon, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), 0) // MONITOR_DEFAULTTONULL
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi))); mon == 0 || ok == 0 {
		return full
	}
	return mi.Work.image()
}

// ---- app names and icons -------------------------------------------------------------------------------

var exeNames struct {
	sync.Mutex
	m map[string]string // exe path → name
}

// windowAppName is the product name of the window's exe (FileDescription, else ProductName), else its file name. UWP
// apps all live in ApplicationFrameHost: their title names them.
func windowAppName(h uintptr, title string) string {
	exe := processPath(windowPID(h))
	if exe == "" {
		return ""
	}
	base := filepath.Base(exe)
	if strings.EqualFold(base, "ApplicationFrameHost.exe") {
		return title
	}
	exeNames.Lock()
	defer exeNames.Unlock()
	if n, ok := exeNames.m[exe]; ok {
		return n
	}
	n := versionName(exe)
	if n == "" {
		n = strings.TrimSuffix(base, filepath.Ext(base))
	}
	if exeNames.m == nil || len(exeNames.m) > 512 {
		exeNames.m = map[string]string{}
	}
	exeNames.m[exe] = n
	return n
}

func processPath(pid uint32) string {
	if pid == 0 {
		return ""
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// versionName reads FileDescription, else ProductName, from an exe's version resource.
func versionName(exe string) string {
	size, err := windows.GetFileVersionInfoSize(exe, nil)
	if err != nil || size == 0 {
		return ""
	}
	buf := make([]byte, size)
	if windows.GetFileVersionInfo(exe, 0, size, unsafe.Pointer(&buf[0])) != nil {
		return ""
	}
	var langs []string
	var p unsafe.Pointer
	var n uint32
	if windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&p), &n) == nil && p != nil {
		for i := uint32(0); i+4 <= n; i += 4 {
			lang, cp := *(*uint16)(unsafe.Add(p, i)), *(*uint16)(unsafe.Add(p, i+2))
			langs = append(langs, fmt.Sprintf("%04x%04x", lang, cp))
		}
	}
	langs = append(langs, "040904b0", "040904e4", "04090000")
	for _, key := range []string{"FileDescription", "ProductName"} {
		for _, lang := range langs {
			p, n = nil, 0
			if windows.VerQueryValue(unsafe.Pointer(&buf[0]), `\StringFileInfo\`+lang+`\`+key, unsafe.Pointer(&p), &n) != nil || p == nil || n == 0 {
				continue
			}
			if s := strings.TrimSpace(windows.UTF16PtrToString((*uint16)(p))); s != "" {
				runtime.KeepAlive(buf)
				return s
			}
		}
	}
	runtime.KeepAlive(buf)
	return ""
}

var iconCache struct {
	sync.Mutex
	m map[uintptr][]byte // HICON → PNG (nil: none)
}

// windowIcon returns a window's icon as a 32×32 PNG, nil if it has none.
func windowIcon(h uintptr) []byte {
	hi := sendTimeout(h, wmGetIcon, iconBig, 0)
	if hi == 0 {
		hi = sendTimeout(h, wmGetIcon, iconSmall2, 0)
	}
	if hi == 0 {
		hi, _, _ = procGetClassLongPtrW.Call(h, gclpHIcon)
	}
	if hi == 0 {
		hi, _, _ = procGetClassLongPtrW.Call(h, gclpHIconSm)
	}
	if hi == 0 {
		return nil
	}
	iconCache.Lock()
	defer iconCache.Unlock()
	if b, ok := iconCache.m[hi]; ok {
		return b
	}
	b := renderIcon(hi, iconPx, iconPx)
	if iconCache.m == nil || len(iconCache.m) > 256 {
		iconCache.m = map[uintptr][]byte{}
	}
	iconCache.m[hi] = b
	return b
}

// sendTimeout sends a message, giving up after 50 ms (at once for a hung window); 0 on failure.
func sendTimeout(h, msg, wp, lp uintptr) uintptr {
	var res uintptr
	if r, _, _ := procSendMessageTimeoutW.Call(h, msg, wp, lp, smtoAbortIfHung, 50, uintptr(unsafe.Pointer(&res))); r == 0 {
		return 0
	}
	return res
}

// renderIcon draws an icon or cursor at w×h and encodes it as PNG; nil on failure.
func renderIcon(hi uintptr, w, h int) []byte {
	color := drawIcon(hi, w, h, diNormal)
	if color == nil {
		return nil
	}
	var mask []byte
	if !hasAlpha(color) {
		mask = drawIcon(hi, w, h, diMask)
	}
	var out bytes.Buffer
	if png.Encode(&out, iconImage(color, mask, w, h)) != nil {
		return nil
	}
	return out.Bytes()
}

func hasAlpha(bgra []byte) bool {
	for i := 3; i < len(bgra); i += 4 {
		if bgra[i] != 0 {
			return true
		}
	}
	return false
}

// drawIcon draws hi with DrawIconEx flags into a zeroed w×h 32-bit top-down DIB and returns a copy of its pixels.
func drawIcon(hi uintptr, w, h int, flags uintptr) []byte {
	dc, _, _ := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		return nil
	}
	defer procDeleteDC.Call(dc)
	bi := bitmapInfoHeader{Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	bi.Size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return nil
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(dc, bmp)
	defer procSelectObject.Call(dc, old)
	px := unsafe.Slice((*byte)(bits), w*h*4)
	clear(px)
	if r, _, _ := procDrawIconEx.Call(dc, 0, 0, hi, uintptr(w), uintptr(h), 0, 0, flags); r == 0 {
		return nil
	}
	procGdiFlush.Call()
	return slices.Clone(px)
}

// ---- cursor --------------------------------------------------------------------------------------------

type sysCursor struct {
	h     uintptr
	shape string
}

// sysCursors are the shared system cursors (LoadCursor(NULL, IDC_*) returns the same handle to every process).
var sysCursors = sync.OnceValue(func() *[14]sysCursor {
	ids := [14]sysCursor{{32512, "default"}, {32513, "text"}, {32649, "pointer"}, {32514, "wait"},
		{32650, "progress"}, {32515, "crosshair"}, {32646, "move"}, {32648, "not-allowed"}, {32651, "help"},
		{32645, "ns-resize"}, {32644, "ew-resize"}, {32642, "nwse-resize"}, {32643, "nesw-resize"}, {32516, "default"}}
	for i := range ids {
		ids[i].h, _, _ = procLoadCursorW.Call(0, ids[i].h)
	}
	return &ids
})

type bitmapObj struct {
	Type, Width, Height, WidthBytes int32
	Planes, BitsPixel               uint16
	Bits                            uintptr
}

// curCache remembers the last custom cursor so CursorNow is cheap while the shape stands still.
var curCache struct {
	sync.Mutex
	h          uintptr
	shape      string
	hotX, hotY int
	iw, ih     int // image size
	png        []byte
}

// CursorNow returns the mouse pointer. Image (a PNG) is only set for an app's own colour pointer whose handle
// differs from prev; while ID == prev it allocates nothing.
func CursorNow(prev uintptr) Cursor {
	ci := cursorInfo{}
	ci.Size = uint32(unsafe.Sizeof(ci))
	// SyscallN, not LazyProc.Call: Call makes ci escape to the heap on every poll.
	if r, _, _ := syscall.SyscallN(procGetCursorInfo.Addr(), uintptr(unsafe.Pointer(&ci))); r == 0 {
		return Cursor{}
	}
	c := Cursor{X: int(ci.Pos.X), Y: int(ci.Pos.Y), Visible: ci.Flags&cursorShowing != 0 && ci.Cursor != 0,
		ID: ci.Cursor, Shape: "default"}
	if ci.Cursor == 0 {
		return c
	}
	for _, s := range sysCursors() {
		if s.h == ci.Cursor {
			c.Shape = s.shape
			return c
		}
	}
	curCache.Lock()
	defer curCache.Unlock()
	if curCache.h != ci.Cursor {
		curCache.h, curCache.shape, curCache.hotX, curCache.hotY, curCache.png = ci.Cursor, "default", 0, 0, nil
		ii := iconInfo{}
		if r, _, _ := procGetIconInfo.Call(ci.Cursor, uintptr(unsafe.Pointer(&ii))); r != 0 {
			bm := bitmapObj{}
			if ii.ColorBitmap != 0 { // monochrome custom pointers stay "default"
				if n, _, _ := procGetObjectW.Call(ii.ColorBitmap, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); n != 0 && bm.Width > 0 && bm.Height > 0 {
					curCache.shape, curCache.hotX, curCache.hotY = "image", int(ii.XHotspot), int(ii.YHotspot)
					curCache.iw, curCache.ih = int(bm.Width), int(bm.Height)
				}
			}
			for _, b := range []uintptr{ii.MaskBmp, ii.ColorBitmap} {
				if b != 0 {
					procDeleteObject.Call(b)
				}
			}
		}
	}
	c.Shape, c.HotX, c.HotY = curCache.shape, curCache.hotX, curCache.hotY
	if c.Shape == "image" && ci.Cursor != prev {
		if curCache.png == nil {
			curCache.png = renderIcon(ci.Cursor, curCache.iw, curCache.ih)
		}
		c.Image = curCache.png
	}
	return c
}

// ShareHow: Windows crosses at the screen edges (SHAREX-CONTRACT 2).
func ShareHow() string { return ShareHowEdge }

// ShareNeeds: Windows needs nothing set up to share its mouse.
func ShareNeeds() []ShareNeed { return nil }

// ShareFix: nothing to fix on Windows.
func ShareFix(string) error { return ErrUnsupported }

// ShareJumps: Windows uses the edges, not keys.
func ShareJumps(func(side string)) (stop func(), err error) { return nil, ErrUnsupported }
