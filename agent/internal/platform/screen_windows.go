// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"sync"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Screen control (PROTOCOL 15): GDI capture of one monitor (StretchBlt into a DIB section, HALFTONE when
// scaled, cursor drawn in) and SendInput. Coordinates are physical pixels: the manifest makes the process
// per-monitor (v2) DPI aware.

var (
	gdi32 = windows.NewLazySystemDLL("gdi32.dll")

	procEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procGetCursorInfo       = user32.NewProc("GetCursorInfo")
	procGetIconInfo         = user32.NewProc("GetIconInfo")
	procDrawIconEx          = user32.NewProc("DrawIconEx")
	procMapVirtualKeyW      = user32.NewProc("MapVirtualKeyW")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procBitBlt              = gdi32.NewProc("BitBlt")
	procStretchBlt          = gdi32.NewProc("StretchBlt")
	procSetStretchBltMode   = gdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx       = gdi32.NewProc("SetBrushOrgEx")
	procGdiFlush            = gdi32.NewProc("GdiFlush")
)

const (
	srcCopy       = 0x00CC0020
	halftone      = 4
	cursorShowing = 0x1
	diNormal      = 0x3
	smCxCursor    = 13
	smSwapButton  = 23
	smXVirtual    = 76 // SM_XVIRTUALSCREEN, then Y, CX, CY
)

// ---- monitors ------------------------------------------------------------------------------------------

var monEnum struct {
	sync.Mutex
	list []Monitor
}

var monitorEnumProc = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(hmon, hdc uintptr, r *rect, lp uintptr) uintptr {
		mi := monitorInfo{}
		mi.Size = uint32(unsafe.Sizeof(mi))
		if ok, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ok != 0 {
			m := mi.Monitor
			scale := 1.0
			if procGetDpiForMonitor.Find() == nil {
				var dx, dy uint32
				if hr, _, _ := procGetDpiForMonitor.Call(hmon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx != 0 {
					scale = float64(dx) / 96
				}
			}
			monEnum.list = append(monEnum.list, Monitor{X: int(m.Left), Y: int(m.Top), Width: int(m.Right - m.Left),
				Height: int(m.Bottom - m.Top), Primary: mi.Flags&1 != 0, Scale: scale}) // MONITORINFOF_PRIMARY
		}
		return 1
	})
})

// Monitors lists the displays, primary first, then left to right.
func Monitors() ([]Monitor, error) {
	monEnum.Lock()
	defer monEnum.Unlock()
	monEnum.list = nil
	if r, _, e := procEnumDisplayMonitors.Call(0, 0, monitorEnumProc(), 0); r == 0 {
		return nil, fmt.Errorf("EnumDisplayMonitors: %w", e)
	}
	list := slices.Clone(monEnum.list)
	slices.SortStableFunc(list, func(a, b Monitor) int {
		switch {
		case a.Primary != b.Primary:
			if a.Primary {
				return -1
			}
			return 1
		case a.X != b.X:
			return a.X - b.X
		}
		return a.Y - b.Y
	})
	for i := range list {
		list[i].Index = i
	}
	if len(list) == 0 {
		return nil, errors.New("no display found")
	}
	return list, nil
}

// ---- capture -------------------------------------------------------------------------------------------

type bitmapInfoHeader struct {
	Size                       uint32
	Width, Height              int32
	Planes, BitCount           uint16
	Compression, SizeImage     uint32
	XPelsPerMeter, YPelsPerMtr int32
	ClrUsed, ClrImportant      uint32
}

type cursorInfo struct {
	Size, Flags uint32
	Cursor      uintptr
	Pos         point
}

type iconInfo struct {
	Icon                 int32
	XHotspot, YHotspot   uint32
	MaskBmp, ColorBitmap uintptr
}

type gdiGrabber struct {
	m              Monitor
	w, h           int
	screen, mem    uintptr
	bmp, old       uintptr
	bits           unsafe.Pointer // DIB section memory (owned by GDI)
	img            *image.RGBA    // Grab's RGBA copy, allocated on first use
	cur            uintptr        // cursor whose hotspot is cached
	hotX, hotY     int32
	cursorW, curSz int32
	noCursor       bool
}

func (g *gdiGrabber) HideCursor(hide bool) { g.noCursor = hide }

// OpenScreen prepares capturing m at scale (0 < scale <= 1). GDI objects belong to the calling thread's
// use: keep the goroutine locked to its OS thread until Close.
func OpenScreen(m Monitor, scale float64) (Grabber, error) {
	if m.Width <= 0 || m.Height <= 0 || scale <= 0 || scale > 1 {
		return nil, errors.New("invalid monitor or scale")
	}
	g := &gdiGrabber{m: m, w: max(1, int(math.Round(float64(m.Width)*scale))), h: max(1, int(math.Round(float64(m.Height)*scale)))}
	g.screen, _, _ = procGetDC.Call(0)
	if g.screen == 0 {
		return nil, errors.New("GetDC failed")
	}
	g.mem, _, _ = procCreateCompatibleDC.Call(g.screen)
	if g.mem == 0 {
		g.Close()
		return nil, errors.New("CreateCompatibleDC failed")
	}
	bi := bitmapInfoHeader{Width: int32(g.w), Height: -int32(g.h), Planes: 1, BitCount: 32} // top-down BGRA
	bi.Size = uint32(unsafe.Sizeof(bi))
	g.bmp, _, _ = procCreateDIBSection.Call(g.mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&g.bits)), 0, 0)
	if g.bmp == 0 || g.bits == nil {
		g.Close()
		return nil, errors.New("CreateDIBSection failed")
	}
	g.old, _, _ = procSelectObject.Call(g.mem, g.bmp)
	procSetStretchBltMode.Call(g.mem, halftone)
	procSetBrushOrgEx.Call(g.mem, 0, 0, 0)
	cw, _, _ := procGetSystemMetrics.Call(smCxCursor)
	g.curSz = max(8, int32(math.Round(float64(int32(cw))*float64(g.w)/float64(m.Width))))
	return g, nil
}

// GrabRaw captures into the DIB section and returns it as is (BGRA, valid until the next grab).
func (g *gdiGrabber) GrabRaw() (Frame, error) {
	var r uintptr
	if g.w == g.m.Width && g.h == g.m.Height {
		r, _, _ = procBitBlt.Call(g.mem, 0, 0, uintptr(g.w), uintptr(g.h), g.screen, uintptr(g.m.X), uintptr(g.m.Y), srcCopy)
	} else {
		r, _, _ = procStretchBlt.Call(g.mem, 0, 0, uintptr(g.w), uintptr(g.h), g.screen, uintptr(g.m.X), uintptr(g.m.Y),
			uintptr(g.m.Width), uintptr(g.m.Height), srcCopy)
	}
	if r == 0 {
		return Frame{}, errors.New("screen capture failed (locked or secure desktop?)")
	}
	if !g.noCursor {
		g.drawCursor()
	}
	procGdiFlush.Call()
	return Frame{Pix: unsafe.Slice((*byte)(g.bits), g.w*g.h*4), Stride: g.w * 4, W: g.w, H: g.h, BGRA: true}, nil
}

// Grab captures and converts the whole frame to RGBA (the RGBA buffer is only allocated by callers of Grab).
func (g *gdiGrabber) Grab() (*image.RGBA, error) {
	f, err := g.GrabRaw()
	if err != nil {
		return nil, err
	}
	if g.img == nil {
		g.img = image.NewRGBA(image.Rect(0, 0, g.w, g.h))
	}
	src, dst := f.Pix, g.img.Pix
	for i := 0; i+3 < len(src); i += 4 {
		dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 0xFF
	}
	return g.img, nil
}

var _ RawGrabber = (*gdiGrabber)(nil)

// drawCursor paints the mouse pointer into the frame (BitBlt doesn't capture it).
func (g *gdiGrabber) drawCursor() {
	ci := cursorInfo{}
	ci.Size = uint32(unsafe.Sizeof(ci))
	if r, _, _ := procGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.Flags&cursorShowing == 0 || ci.Cursor == 0 {
		return
	}
	px, py := int(ci.Pos.X)-g.m.X, int(ci.Pos.Y)-g.m.Y
	if px < 0 || py < 0 || px >= g.m.Width || py >= g.m.Height {
		return
	}
	if ci.Cursor != g.cur {
		ii := iconInfo{}
		if r, _, _ := procGetIconInfo.Call(ci.Cursor, uintptr(unsafe.Pointer(&ii))); r != 0 {
			for _, b := range []uintptr{ii.MaskBmp, ii.ColorBitmap} {
				if b != 0 {
					procDeleteObject.Call(b)
				}
			}
			g.cur, g.hotX, g.hotY = ci.Cursor, int32(ii.XHotspot), int32(ii.YHotspot)
		}
	}
	sx := float64(g.w) / float64(g.m.Width)
	x := int32(math.Round(float64(px)*sx)) - int32(math.Round(float64(g.hotX)*sx))
	y := int32(math.Round(float64(py)*sx)) - int32(math.Round(float64(g.hotY)*sx))
	procDrawIconEx.Call(g.mem, uintptr(x), uintptr(y), ci.Cursor, uintptr(g.curSz), uintptr(g.curSz), 0, 0, diNormal)
}

func (g *gdiGrabber) Close() {
	if g.old != 0 {
		procSelectObject.Call(g.mem, g.old)
		g.old = 0
	}
	if g.bmp != 0 {
		procDeleteObject.Call(g.bmp)
		g.bmp, g.bits = 0, nil
	}
	if g.mem != 0 {
		procDeleteDC.Call(g.mem)
		g.mem = 0
	}
	if g.screen != 0 {
		procReleaseDC.Call(0, g.screen)
		g.screen = 0
	}
}

// ---- input ---------------------------------------------------------------------------------------------

// mouseIn is INPUT with the MOUSEINPUT arm of the union; same size as input (see platform_windows.go).
type mouseIn struct {
	Type uint32
	Mi   mouseInput
}

var _ [unsafe.Sizeof(input{}) - unsafe.Sizeof(mouseIn{})]byte // compile-time: mouseIn fits into input

const (
	inputMouse, inputKeyboard                         = 0, 1
	mouseMove, mouseAbsolute, mouseVirtualDesk        = 0x0001, 0x8000, 0x4000
	mouseWheel, mouseHWheel, wheelDelta               = 0x0800, 0x1000, 120
	keyExtended, keyUp, keyUnicode                    = 0x1, 0x2, 0x4
	vkReturn, vkTab                            uint16 = 0x0D, 0x09
)

var buttonFlags = map[string][2]uint32{"left": {0x02, 0x04}, "right": {0x08, 0x10}, "middle": {0x20, 0x40}}

func sysMetric(i uintptr) int { r, _, _ := procGetSystemMetrics.Call(i); return int(int32(r)) }

// pointer watches whether absolute moves still move the pointer (see pointerWatch); one per process, so the admin
// helper watches its own input the same way.
var pointer struct {
	sync.Mutex
	w pointerWatch
}

// SendInputEvents injects evs as one SendInput batch, so they are not interleaved with other input. While something
// holds the pointer (a full-screen game whose anti-cheat drops injected input: SendInput still succeeds) it sends
// only releases and returns ErrPointerHeld; see pointerWatch.
func SendInputEvents(m Monitor, evs []InputEvent) error {
	pointer.Lock()
	defer pointer.Unlock()
	now := time.Now()
	if pointer.w.due(now) {
		pos, ok := pointerPos()
		pointer.w.observe(now, pos, ok)
	}
	if !pointer.w.allow(now) {
		if up := releases(evs); len(up) > 0 {
			sendInputs(m, up)
		}
		return fmt.Errorf("SendInput: %w", ErrPointerHeld)
	}
	if err := sendInputs(m, evs); err != nil {
		return err
	}
	a, at := aimOf(m, evs)
	pointer.w.sent(now, a, at)
	if pointer.w.confirming() {
		time.Sleep(watchConfirm)
		pos, ok := pointerPos()
		if pointer.w.settle(time.Now(), pos, ok) {
			return fmt.Errorf("SendInput: %w", ErrPointerHeld)
		}
	}
	return nil
}

// pointerPos reads the pointer in physical pixels (the process is per-monitor DPI aware, like the move targets); false
// when it can't (a thread not on the input desktop, e.g. the admin helper while the desktop switches).
func pointerPos() (image.Point, bool) {
	var pt struct{ X, Y int32 }
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return image.Point{}, false
	}
	return image.Pt(int(pt.X), int(pt.Y)), true
}

// movePoint is where a move event sends the pointer, in physical pixels.
func movePoint(m Monitor, e InputEvent) image.Point {
	return image.Pt(m.X+int(math.Round(e.X*float64(m.Width-1))), m.Y+int(math.Round(e.Y*float64(m.Height-1))))
}

// aimOf: where evs leave the pointer, as far as pointerWatch can tell.
func aimOf(m Monitor, evs []InputEvent) (aim, image.Point) {
	for i := len(evs) - 1; i >= 0; i-- {
		switch evs[i].Kind {
		case "move":
			return aimAt, movePoint(m, evs[i])
		case "rel":
			return aimLost, image.Point{}
		}
	}
	return aimNone, image.Point{}
}

// sendInputs builds the INPUT records for evs and sends them in one SendInput call.
func sendInputs(m Monitor, evs []InputEvent) error {
	var ins []input
	mouse := func(flags uint32, dx, dy int32, data uint32) {
		var in input
		mi := (*mouseIn)(unsafe.Pointer(&in))
		mi.Type, mi.Mi = inputMouse, mouseInput{Dx: dx, Dy: dy, MouseData: data, Flags: flags}
		ins = append(ins, in)
	}
	raw := func(k Key, scan uint16, up bool) {
		flags := uint32(0)
		if k.Ext {
			flags |= keyExtended
		}
		if up {
			flags |= keyUp
		}
		ins = append(ins, input{Type: inputKeyboard, Ki: keybdInput{Vk: k.VK, Scan: scan, Flags: flags}})
	}
	key := func(k Key, up bool) {
		flags := uint32(0)
		if k.Ext {
			flags |= keyExtended
		}
		if up {
			flags |= keyUp
		}
		scan, _, _ := procMapVirtualKeyW.Call(uintptr(k.VK), 0) // MAPVK_VK_TO_VSC
		ins = append(ins, input{Type: inputKeyboard, Ki: keybdInput{Vk: k.VK, Scan: uint16(scan), Flags: flags}})
	}
	tap := func(k Key) { key(k, false); key(k, true) }
	unit := func(u uint16) {
		ins = append(ins, input{Type: inputKeyboard, Ki: keybdInput{Scan: u, Flags: keyUnicode}},
			input{Type: inputKeyboard, Ki: keybdInput{Scan: u, Flags: keyUnicode | keyUp}})
	}
	swapped := sysMetric(smSwapButton) != 0
	button := func(b string, up bool) {
		if swapped && (b == "left" || b == "right") { // "left" means the primary button
			b = map[string]string{"left": "right", "right": "left"}[b]
		}
		f := buttonFlags[b]
		if f == [2]uint32{} {
			f = buttonFlags["left"]
		}
		if up {
			mouse(f[1], 0, 0, 0)
		} else {
			mouse(f[0], 0, 0, 0)
		}
	}
	vx, vy, vw, vh := sysMetric(smXVirtual), sysMetric(smXVirtual+1), sysMetric(smXVirtual+2), sysMetric(smXVirtual+3)
	norm := func(p, origin, size int) int32 {
		return int32((int64(p-origin)*65535 + int64(max(size-1, 1))/2) / int64(max(size-1, 1)))
	}
	for _, e := range evs {
		switch e.Kind {
		case "move":
			p := movePoint(m, e)
			mouse(mouseMove|mouseAbsolute|mouseVirtualDesk, norm(p.X, vx, vw), norm(p.Y, vy, vh), 0)
		case "rel":
			mouse(mouseMove, int32(e.DX), int32(e.DY), 0)
		case "down", "up":
			button(e.Button, e.Kind == "up")
		case "click":
			for range max(e.Count, 1) {
				button(e.Button, false)
				button(e.Button, true)
			}
		case "scroll":
			if e.DY != 0 {
				mouse(mouseWheel, 0, 0, uint32(int32(e.DY*wheelDelta)))
			}
			if e.DX != 0 {
				mouse(mouseHWheel, 0, 0, uint32(int32(e.DX*wheelDelta)))
			}
		case "wheel": // smooth scrolling: the wheel's own unit, 120 to a notch
			if e.DY != 0 {
				mouse(mouseWheel, 0, 0, uint32(int32(e.DY)))
			}
			if e.DX != 0 {
				mouse(mouseHWheel, 0, 0, uint32(int32(e.DX)))
			}
		case "text":
			u := utf16.Encode([]rune(e.Text))
			for i, c := range u {
				switch {
				case c == '\r' && i+1 < len(u) && u[i+1] == '\n':
				case c == '\r' || c == '\n':
					tap(Key{VK: vkReturn})
				case c == '\t':
					tap(Key{VK: vkTab})
				default:
					unit(c)
				}
			}
		case "vk":
			for _, k := range e.Keys {
				raw(k, e.Scan, e.Up)
			}
		case "key", "keydown", "keyup":
			if e.Kind != "keyup" {
				for _, k := range e.Keys {
					key(k, false)
				}
			}
			if e.Kind != "keydown" {
				for i := len(e.Keys) - 1; i >= 0; i-- {
					key(e.Keys[i], true)
				}
			}
		}
	}
	if len(ins) == 0 {
		return nil
	}
	n, _, err := procSendInput.Call(uintptr(len(ins)), uintptr(unsafe.Pointer(&ins[0])), unsafe.Sizeof(ins[0]))
	if n != uintptr(len(ins)) {
		return fmt.Errorf("SendInput: %w (%w)", ErrInputBlocked, err)
	}
	return nil
}
