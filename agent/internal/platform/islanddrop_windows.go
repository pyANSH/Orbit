// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"log"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Drop to send on the island (islanddrop.go has the layout). A window of its own, on its own thread, sitting on top
// of the media island at the island's spot:
//
//	( Drop on a device to send it                 )   while a file is dragged: the user's other devices
//	(   (📱)     (💻)     (🖥)                      )   (SetIslandDevices) as circles; the one under the mouse
//	(  Pixel    Laptop   Desktop                   )   lights up and the title says "Send file to Pixel"
//
// How a drag is noticed, without polling while nothing happens:
//
//   - A low-level mouse hook (WH_MOUSE_LL, run by this thread's message loop; it only records the left button and
//     posts a message — never blocks) sees the left button go down and the mouse travel a few px with it held.
//   - While it is held, every dropWatch the thread looks for the shell's drag image window (class "SysDragImage",
//     shown by Explorer, the desktop and any app using the shell's drag helper while it drags files). It is there:
//     the panel opens at once, wherever the mouse is ("starts dragging a file anywhere").
//   - Other drags (apps without the shell's drag image) get an invisible catch strip at the island's edge instead
//     (alpha 1 of 255: hit-tested, so OLE finds it, but not visible): a file dragged there opens the panel.
//
// The window is an OLE drop target (RegisterDragDrop with an IDropTarget built from Go callbacks): DragEnter checks
// for CF_HDROP (anything else hides the catch strip again, so the drag reaches the window below), DragOver
// hit-tests the circles, Drop reads the paths (DragQueryFileW) and hands them to MediaIslandHost.SendFiles; the
// agent shows a card with how the send went. Dragging off the panel collapses it back to the catch strip; letting
// go anywhere else, Esc (the drag image goes away) or the button coming up hides it.

const (
	dropClassName = "OrbitIslandDrop"
	wmDropCheck   = 0x8000 + 30 // WM_APP+30: the button went down and the mouse moved with it
	wmDropUp      = 0x8000 + 31 // WM_APP+31: the button came up
	idDropWatch   = 1           // while the button is held: the drag image, the button
	idDropHide    = 2           // shortly after the button came up (a Drop still on its way wins)
	idDropFade    = 3           // the panel fading and sliding in
	idDropAnim    = 4           // circles growing / shrinking under the mouse
	idDropGlow    = 5           // the gradient flowing round the open panel
	dropGlowEvery = 33 * time.Millisecond
	dropGlowTurn  = 3.2 // seconds for the gradient to go once round
	dropWatch     = 80 * time.Millisecond
	dropHideAfter = 400 * time.Millisecond
	dropFadeDur   = 180 * time.Millisecond
	dropSentFor   = 900 * time.Millisecond // the sent check stays this long before the panel goes
	dropSlide     = 10                     // logical px the panel slides in from its edge
	dropDragSlop  = 6                      // logical px the mouse moves with the button down before it counts as a drag
	dropShadow    = 14
	whMouseLL     = 14
	cfHDrop       = 15
	tymedHGlobal  = 1
	dvAspect      = 1
	dropEffNone   = 0
	dropEffCopy   = 1
	vkLButton     = 0x01
	vkRButton     = 0x02
)

const (
	dropHidden = iota
	dropCatch  // the invisible strip at the island's edge
	dropOpen   // the panel with the circles
)

var (
	ddOle32              = windows.NewLazySystemDLL("ole32.dll")
	procOleInitialize    = ddOle32.NewProc("OleInitialize")
	procOleUninitialize  = ddOle32.NewProc("OleUninitialize")
	procRegisterDragDrop = ddOle32.NewProc("RegisterDragDrop")
	procRevokeDragDrop   = ddOle32.NewProc("RevokeDragDrop")
	procReleaseStgMedium = ddOle32.NewProc("ReleaseStgMedium")
	procDragQueryFileW   = windows.NewLazySystemDLL("shell32.dll").NewProc("DragQueryFileW")
	procFindWindowW      = user32.NewProc("FindWindowW")
	iidIDropTarget       = windows.GUID{Data1: 0x00000122, Data2: 0, Data3: 0, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	ddStart              sync.Once
	ddHwnd               struct {
		sync.Mutex
		hwnd uintptr
		quit bool
	}
)

// msllHook is MSLLHOOKSTRUCT.
type msllHook struct {
	Pt                     point
	MouseData, Flags, Time uint32
	Extra                  uintptr
}

// formatEtc is FORMATETC; stgMedium is STGMEDIUM.
type formatEtc struct {
	Format uint16
	Ptd    uintptr
	Aspect uint32
	Index  int32
	Tymed  uint32
}

type stgMedium struct {
	Tymed   uint32
	Handle  uintptr
	Release uintptr
}

// dropTargetObj is a COM IDropTarget: a pointer to its vtable. It lives as long as the process (dd.target keeps it).
type dropTargetObj struct {
	vtbl *[7]uintptr
}

// dd is the drop window's state (its thread only, but for ddHwnd).
var dd struct {
	hwnd, hook uintptr
	c, out     pillCanvas
	fonts      [6]uintptr // title, name, icon, subtitle, badge icon, small (Offline)
	fontDPI    uint32
	target     *dropTargetObj
	mode       int
	shell      bool // opened by the shell's drag image (not by entering the catch strip)
	btn, moved bool // the left button is held; it moved far enough to be a drag
	downPt     point
	devs       []IslandDevice
	slots      []dropSlot // logical px, in the panel
	hover      int
	files      int       // files being dragged over the panel (0 = not known)
	first      string    // the first file's name ("" = not known)
	grow       []float64 // per circle: 0 = resting … 1 = under the mouse (animated)
	animating  bool
	sent       int // the circle the files were dropped on (-1 = none): its check shows until the panel goes
	sentTo     string
	glowAt     time.Time // the gradient's start
	inside     bool
	x, y       int32 // the panel's top-left (device px; the window is dd.m larger on every side)
	w, h, m    int32 // the panel (device px) and the shadow margin
	dpi        uint32
	dark       bool
	alpha      float64
	fadeAt     time.Time
	watching   bool
	hideArmed  bool
	left       bool // the drag left the open panel: the drag image doesn't reopen it (the catch strip does)
	share      int
}

// islandDropStart starts the drop window's thread once (SetMediaIslandHost: the island is in use).
func islandDropStart() {
	ddStart.Do(func() { go dropThread() })
}

// islandDropStop closes the drop window (CloseMediaIsland: the app quits).
func islandDropStop() {
	ddHwnd.Lock()
	ddHwnd.quit = true
	if ddHwnd.hwnd != 0 {
		procPostMessageW.Call(ddHwnd.hwnd, wmClose, 0, 0)
	}
	ddHwnd.Unlock()
}

var dropClass = sync.OnceValue(func() error {
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	wc := wndClassEx{WndProc: windows.NewCallback(dropProc), Instance: moduleHandle(), Cursor: windows.Handle(cursor),
		ClassName: wstr(dropClassName)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, e := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 && e != windows.ERROR_CLASS_ALREADY_EXISTS {
		return e
	}
	return nil
})

var dropHookProc = sync.OnceValue(func() uintptr { return windows.NewCallback(dropMouseHook) })

func dropThread() {
	runtime.LockOSThread() // never unlocked: the window, the hook and OLE live on this thread
	if hr, _, _ := procOleInitialize.Call(0); int32(hr) < 0 {
		log.Printf("island drop: OleInitialize: %#x", hr)
		return
	}
	defer procOleUninitialize.Call()
	if err := dropClass(); err != nil {
		log.Printf("island drop: RegisterClassEx: %v", err)
		return
	}
	hwnd, _, e := procCreateWindowExW.Call(wsExTopmost|wsExToolWindow|wsExNoActivate|wsExLayered,
		uintptr(unsafe.Pointer(wstr(dropClassName))), uintptr(unsafe.Pointer(wstr("Orbithread: drop to send"))), wsPopup,
		0, 0, 1, 1, 0, 0, uintptr(moduleHandle()), 0)
	if hwnd == 0 {
		log.Printf("island drop: CreateWindowEx: %v", e)
		return
	}
	ddHwnd.Lock()
	if ddHwnd.quit {
		ddHwnd.Unlock()
		procDestroyWindow.Call(hwnd)
		return
	}
	ddHwnd.hwnd = hwnd
	ddHwnd.Unlock()
	dd.hwnd, dd.hover, dd.share, dd.sent = hwnd, -1, -1, -1
	dd.target = newDropTarget()
	if hr, _, _ := procRegisterDragDrop.Call(hwnd, uintptr(unsafe.Pointer(dd.target))); hr != 0 {
		log.Printf("island drop: RegisterDragDrop: %#x", hr)
		procDestroyWindow.Call(hwnd)
		messageLoop()
		return
	}
	if h, _, e := procSetWindowsHookExW.Call(whMouseLL, dropHookProc(), uintptr(moduleHandle()), 0); h == 0 {
		log.Printf("island drop: SetWindowsHookEx: %v", e) // the catch strip can't show; nothing else changes
	} else {
		dd.hook = h
	}
	messageLoop()
}

// dropMouseHook is the WH_MOUSE_LL procedure (this thread). It only notes the left button and posts; it never blocks.
func dropMouseHook(code, wp, lp uintptr) uintptr {
	if int32(code) >= 0 && dd.hwnd != 0 {
		ev := *(**msllHook)(unsafe.Pointer(&lp))
		switch wp {
		case wmLButtonDown:
			dd.btn, dd.moved, dd.downPt = true, false, ev.Pt
		case wmLButtonUp:
			if dd.btn {
				dd.btn = false
				procPostMessageW.Call(dd.hwnd, wmDropUp, 0, 0)
			}
		case wmMouseMove:
			if dd.btn && !dd.moved {
				slop := pxAt(dropDragSlop, dpiForWindow(dd.hwnd))
				if abs32(ev.Pt.X-dd.downPt.X) > slop || abs32(ev.Pt.Y-dd.downPt.Y) > slop {
					dd.moved = true
					procPostMessageW.Call(dd.hwnd, wmDropCheck, 0, 0)
				}
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, code, wp, lp)
	return r
}

// buttonHeld: the left button is down now (the hook can be dropped by Windows when the system is slow).
func buttonHeld() bool {
	r, _, _ := procGetAsyncKeyState.Call(vkLButton)
	return r&0x8000 != 0
}

// shellDragging: the shell's drag image shows — files (or other shell items) are being dragged.
func shellDragging() bool {
	h, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(wstr("SysDragImage"))), 0)
	if h == 0 {
		return false
	}
	vis, _, _ := procIsWindowVisible.Call(h)
	return vis != 0
}

// dropAllowed: the island is on, the agent can send, and no full-screen app runs.
func dropAllowed() bool {
	mi.Lock()
	host := mi.host
	mi.Unlock()
	return host != nil && host.SendFiles != nil && currentIslandPrefs().On && !fullScreenBusy()
}

// dropCheck runs while the button is held (wmDropCheck, then every dropWatch).
func dropCheck() {
	if dd.btn && !buttonHeld() { // the hook missed the button coming up
		dd.btn = false
		dropUp()
		return
	}
	if !dd.btn {
		return
	}
	switch dd.mode {
	case dropHidden:
		if !dropAllowed() {
			break
		}
		if shellDragging() {
			dropShow(dropOpen, true)
		} else {
			dropShow(dropCatch, false)
		}
	case dropCatch:
		if !dd.left && !dd.hideArmed && shellDragging() {
			dropShow(dropOpen, true)
		}
	case dropOpen:
		if dd.shell && !dd.inside && !shellDragging() { // Esc, or the drag ended somewhere we didn't see
			dropHide()
		}
	}
	if !dd.watching {
		dd.watching = true
		procSetTimer.Call(dd.hwnd, idDropWatch, uintptr(dropWatch/time.Millisecond), 0)
	}
}

// dropUp: the button came up. A drop on the panel arrives through Drop; anything else hides it shortly.
func dropUp() {
	if dd.watching {
		procKillTimer.Call(dd.hwnd, idDropWatch)
		dd.watching = false
	}
	if dd.mode != dropHidden {
		dd.hideArmed = true
		procSetTimer.Call(dd.hwnd, idDropHide, uintptr(dropHideAfter/time.Millisecond), 0)
	}
}

// dropPlace is where the panel (or the catch strip) goes: at the island's spot, hanging from its edge.
func dropPlace(mode int) (r iRect, dpi uint32) {
	mi.Lock()
	pos := mi.pos
	mi.Unlock()
	mons := islandMonitors()
	mon, dragged := pillMonitor(mons, pos)
	if dpi = mon.DPI; dpi == 0 {
		dpi = 96
	}
	w, h, _ := dropLayout(len(dd.devs), islandWidthPx(currentIslandPrefs().Width))
	pw, ph := pxAt(w, dpi), pxAt(h, dpi)
	if mode == dropCatch {
		return placeAt(mon, pos, dragged, pw, pxAt(dropCatchH, dpi), 0), dpi
	}
	return placeAt(mon, pos, dragged, pw, ph, pxAt(pillMargin, dpi)), dpi
}

// dropShow shows the panel or the catch strip (shell: opened by the shell's drag image).
func dropShow(mode int, shell bool) {
	if dd.mode == dropHidden || mode == dropOpen && dd.mode != dropOpen {
		dd.devs = currentIslandDevices()
	}
	if mode == dropOpen && dd.mode != dropOpen {
		dd.hover, dd.alpha, dd.fadeAt, dd.sent, dd.sentTo = -1, 0, time.Now(), -1, ""
		dd.grow = make([]float64, len(dd.devs))
		dd.glowAt = time.Now()
		if animationsOn() {
			procSetTimer.Call(dd.hwnd, idDropGlow, uintptr(dropGlowEvery/time.Millisecond), 0)
		}
		if !animationsOn() {
			dd.alpha = 1
		} else {
			procSetTimer.Call(dd.hwnd, idDropFade, 16, 0)
		}
	}
	dd.mode, dd.shell, dd.hideArmed = mode, shell, false
	procKillTimer.Call(dd.hwnd, idDropHide)
	_, _, dd.slots = dropLayout(len(dd.devs), islandWidthPx(currentIslandPrefs().Width)) // centred in dropPlace's width
	r, dpi := dropPlace(mode)
	dd.dpi, dd.dark = dpi, !lightTheme()
	dd.x, dd.y, dd.w, dd.h = r.L, r.T, r.w(), r.h()
	if a := int(captureAffinity(currentIslandPrefs().InShare)); a != dd.share {
		procSetWindowDisplayAffinity.Call(dd.hwnd, uintptr(a))
		dd.share = a
	}
	dropPaint()
	procShowWindow.Call(dd.hwnd, swShowNoActivate)
	procSetWindowPos.Call(dd.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate) // above the island
}

// dropHide hides the window (nothing on screen, nothing to catch).
func dropHide() {
	procKillTimer.Call(dd.hwnd, idDropHide)
	procKillTimer.Call(dd.hwnd, idDropFade)
	procKillTimer.Call(dd.hwnd, idDropAnim)
	procKillTimer.Call(dd.hwnd, idDropGlow)
	dd.mode, dd.shell, dd.inside, dd.hover, dd.files, dd.hideArmed, dd.left = dropHidden, false, false, -1, 0, false, false
	dd.first, dd.sent, dd.sentTo, dd.animating = "", -1, "", false
	procShowWindow.Call(dd.hwnd, swHide)
}

// dropCollapse: the drag left the panel. While the button is held the catch strip stays (coming back reopens it).
func dropCollapse() {
	dd.inside, dd.hover, dd.left = false, -1, true
	if dd.btn && buttonHeld() {
		dropShow(dropCatch, false)
		return
	}
	dropHide()
}

func ensureDropFonts() {
	if dd.fontDPI == dd.dpi {
		return
	}
	for i, f := range dd.fonts {
		if f != 0 {
			procDeleteObject.Call(f)
		}
		dd.fonts[i] = 0
	}
	mk := func(px, weight int32, face string, quality uintptr) uintptr {
		f, _, _ := procCreateFontW.Call(uintptr(-pxAt(px, dd.dpi)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, quality, 0,
			uintptr(unsafe.Pointer(wstr(face))))
		return f
	}
	dd.fonts = [6]uintptr{mk(14, 600, "Segoe UI Variable Text", 5), mk(12, 600, "Segoe UI Variable Text", 5),
		mk(22, 400, mediaIconFace(), 4), mk(12, 400, "Segoe UI Variable Text", 5), mk(15, 400, mediaIconFace(), 4),
		mk(10, 400, "Segoe UI Variable Text", 5)}
	dd.fontDPI = dd.dpi
}

// dropPaint draws the window for its mode and puts it on screen.
func dropPaint() {
	if dd.mode == dropCatch { // invisible but hit-tested: every pixel at alpha 1
		dd.m = 0
		if !dd.out.ensure(dd.w, dd.h) {
			return
		}
		px := dd.out.begin()
		for i := range px {
			px[i] = 0x01000000
		}
		procGdiFlush.Call()
		dd.out.push(dd.hwnd, dd.x, dd.y, 1)
		return
	}
	ensureDropFonts()
	if !dd.c.ensure(dd.w, dd.h) {
		return
	}
	s := func(v int32) int32 { return pxAt(v, dd.dpi) }
	pal := palette(dd.dark)
	base, fg := pal.bg, pal.fg
	if dd.dark {
		base = 0x17171A
	}
	accent := themeAccent(pal.accent)
	edge, body := mix(base, 0x000000, 0.14), mix(base, 0x000000, 0.02)
	if dd.dark {
		edge, body = mix(base, 0xFFFFFF, 0.14), mix(base, 0xFFFFFF, 0.04)
	}
	btn, sub := mix(body, fg, 0.09), mix(fg, body, 0.4)
	W, H := dd.w, dd.h
	rad := float64(s(dropRad))
	px := dd.c.begin()
	// the animated gradient: a border that flows round the panel, a faint wash of it from the top, and the hovered
	// circle's fill
	phase := dropPhase()
	g1, g2, g3 := accent, mix(accent, 0x22D3EE, 0.65), mix(accent, 0xF472B6, 0.65)
	cxp, cyp := float64(W)/2, float64(H)/2
	grad := func(x, y int32, cx, cy, ph float64) uint32 {
		return gradAt(math.Atan2(float64(y)-cy, (float64(x)-cx)*float64(H)/float64(W))-ph, g1, g2, g3)
	}
	bw := max(1, int32(math.Round(1.5*float64(dd.dpi)/96)))
	edgeMix := 0.75
	if !dd.dark {
		edgeMix = 0.6
	}
	dd.c.fillRoundShade(px, rect{0, 0, W, H}, rad, func(x, y int32) uint32 { return mix(edge, grad(x, y, cxp, cyp, phase), edgeMix) }, edge, true)
	wash := 0.10
	if !dd.dark {
		wash = 0.07
	}
	dd.c.fillRoundShade(px, rect{bw, bw, W - bw, H - bw}, rad-float64(bw), func(x, y int32) uint32 {
		f := 1 - float64(y)/float64(s(dropTitleH)+s(20))
		if f <= 0 {
			return body
		}
		return mix(body, grad(x, y, cxp, -float64(H), phase*0.7), wash*f*f)
	}, body, false)
	var hover *IslandDevice
	if dd.hover >= 0 && dd.hover < len(dd.devs) && dd.sent < 0 {
		hover = &dd.devs[dd.hover]
	}
	green := uint32(0x16A34A)
	if dd.dark {
		green = 0x22C55E
	}
	// header: a round upload badge (accent), the title and the file being dragged
	bd := s(dropBadge)
	bx, by := s(dropPadX), s(14)
	badge := rect{bx, by, bx + bd, by + bd}
	badgeIcon, badgeCol := "upload", mix(body, accent, 0.22)
	if dd.sent >= 0 {
		badgeIcon, badgeCol = "check", mix(body, green, 0.30)
	}
	if dd.sent >= 0 {
		dd.c.fillRound(px, badge, float64(bd)/2, badgeCol, false)
	} else {
		bcx, bcy := float64(bx+bd/2), float64(by+bd/2)
		dd.c.fillRoundShade(px, badge, float64(bd)/2, func(x, y int32) uint32 {
			return mix(body, gradAt(math.Atan2(float64(y)-bcy, float64(x)-bcx)-phase*1.6, g1, g2, g3), 0.28)
		}, badgeCol, false)
	}
	tx := bx + bd + s(12)
	labels := []label{
		{4, map[bool]uint32{true: green, false: accent}[dd.sent >= 0], islandGlyph(badgeIcon), badge, dtText | dtCenter},
		{0, fg, dropTitle(hover, len(dd.devs), dd.sentTo), rect{tx, by - s(3), W - s(dropPadX), by + s(17)}, dtText},
	}
	subtitle := dropSubtitle(dd.first, dd.files, hover, len(dd.devs))
	if dd.sent >= 0 {
		subtitle = dropSubtitle(dd.first, dd.files, nil, len(dd.devs))
		if i := strings.LastIndex(subtitle, " · "); i > 0 {
			subtitle = subtitle[:i]
		}
	}
	labels = append(labels, label{3, sub, subtitle, rect{tx, by + s(16), W - s(dropPadX), by + s(34)}, dtText})
	// a hairline between the header and the devices
	sep := s(dropTitleH) - s(14)
	dd.c.fillRound(px, rect{s(dropPadX), sep, W - s(dropPadX), sep + max(1, s(1))}, 0, mix(body, fg, 0.08), false)
	for i, sl := range dd.slots {
		if i >= len(dd.devs) {
			break
		}
		d, c := dd.devs[i], dropScale(sl, dd.dpi)
		t := 0.0
		if i < len(dd.grow) {
			t = dd.grow[i]
		}
		if i == dd.sent {
			t = 1
		}
		r := int32(float64(c.R) * (1 + dropGrow*easeOut(t)))
		cr := rect{c.X - r, c.Y - r, c.X + r, c.Y + r}
		col, ic, nc := mix(btn, accent, t), mix(fg, onColor(accent), t), mix(sub, fg, t)
		switch {
		case i == dd.sent:
			col, ic = green, 0xFFFFFF
		case dd.sent >= 0:
			col, ic, nc = mix(btn, body, 0.5), mix(sub, body, 0.3), mix(sub, body, 0.3)
		case !d.Online:
			col, ic = mix(col, body, 0.45*(1-t)), mix(ic, sub, 1-t)
		}
		if t > 0.01 && i != dd.sent { // a soft halo while it's the target
			dd.c.strokeArc(px, float64(c.X), float64(c.Y), float64(r+s(4)), float64(s(3)), 0, 7, accent, 0.35*t)
		}
		if t > 0.01 && dd.sent < 0 {
			ccx, ccy, tt, base := float64(c.X), float64(c.Y), t, btn
			if !d.Online {
				base = mix(btn, body, 0.45*(1-t))
			}
			dd.c.fillRoundShade(px, cr, float64(r), func(x, y int32) uint32 {
				return mix(base, gradAt(math.Atan2(float64(y)-ccy, float64(x)-ccx)-phase*1.6, g1, g2, g3), tt)
			}, col, false)
		} else {
			dd.c.fillRound(px, cr, float64(r), col, false)
		}
		glyph := islandGlyph(deviceIcon(d.Kind))
		if i == dd.sent {
			glyph = islandGlyph("check")
		}
		labels = append(labels, label{2, ic, glyph, cr, dtText | dtCenter})
		if d.Online && i != dd.sent { // online: a green dot on the circle's lower right, cut out of the circle
			dr, off := s(5), int32(float64(r)*0.72)
			dot := rect{c.X + off - dr, c.Y + off - dr, c.X + off + dr, c.Y + off + dr}
			dd.c.fillRound(px, rect{dot.Left - s(2), dot.Top - s(2), dot.Right + s(2), dot.Bottom + s(2)}, float64(dr+s(2)), body, false)
			dd.c.fillRound(px, dot, float64(dr), green, false)
		}
		half := s(dropCircle+dropGap) / 2
		ny := c.Y + c.R + s(8)
		labels = append(labels, label{1, nc, shortDeviceName(d.Name, 11), rect{c.X - half, ny, c.X + half, ny + s(16)}, dtText | dtCenter})
		if !d.Online {
			labels = append(labels, label{5, mix(sub, body, 0.2), "Offline", rect{c.X - half, ny + s(15), c.X + half, ny + s(29)}, dtText | dtCenter})
		}
	}
	procSetBkMode.Call(dd.c.mem, 1) // TRANSPARENT
	old, _, _ := procSelectObject.Call(dd.c.mem, dd.fonts[0])
	for _, l := range labels {
		drawText(dd.c.mem, dd.fonts[l.font], l.color, l.text, l.r, l.flags)
	}
	procSelectObject.Call(dd.c.mem, old)
	dd.c.finish(px)
	dd.m = s(dropShadow)
	strength := 0.18
	if dd.dark {
		strength = 0.45
	}
	if !dd.c.shadowInto(&dd.out, dd.m, rad, float64(s(3)), float64(s(6)), strength) {
		return
	}
	dd.out.push(dd.hwnd, dd.x-dd.m, dd.y-dd.m-dropOffset(), dd.alpha)
}

// dropFade steps the panel's fade-in.
func dropFade() {
	t := min(float64(time.Since(dd.fadeAt))/float64(dropFadeDur), 1)
	dd.alpha = 1 - (1-t)*(1-t)
	if t >= 1 || dd.mode != dropOpen {
		procKillTimer.Call(dd.hwnd, idDropFade)
		dd.alpha = 1
	}
	if dd.mode == dropOpen {
		dd.out.push(dd.hwnd, dd.x-dd.m, dd.y-dd.m-dropOffset(), dd.alpha)
	}
}

// dropOffset: how far the panel still is from its place while it slides in (device px; towards its edge).
func dropOffset() int32 {
	if dd.alpha >= 1 || !animationsOn() {
		return 0
	}
	off := int32(float64(pxAt(dropSlide, dd.dpi)) * (1 - dd.alpha))
	mi.Lock()
	pos := mi.pos
	mi.Unlock()
	if _, dragged := pillMonitor(islandMonitors(), pos); !islandTop(pos, dragged) {
		return -off
	}
	return off
}

// easeOut is a cubic ease-out of t (0..1).
func easeOut(t float64) float64 { t = min(max(t, 0), 1); u := 1 - t; return 1 - u*u*u }

// dropAnimStart moves the circles towards the new hover (animated unless animations are off).
func dropAnimStart() {
	if len(dd.grow) != len(dd.devs) {
		dd.grow = make([]float64, len(dd.devs))
		dd.glowAt = time.Now()
		if animationsOn() {
			procSetTimer.Call(dd.hwnd, idDropGlow, uintptr(dropGlowEvery/time.Millisecond), 0)
		}
	}
	if !animationsOn() {
		for i := range dd.grow {
			dd.grow[i] = map[bool]float64{true: 1, false: 0}[i == dd.hover]
		}
		dropPaint()
		return
	}
	if !dd.animating {
		dd.animating = true
		procSetTimer.Call(dd.hwnd, idDropAnim, 16, 0)
	}
	dropAnimate()
}

// dropAnimate steps every circle ~1/7 of the way per frame (about 110 ms to settle).
func dropAnimate() {
	done := true
	for i := range dd.grow {
		want := 0.0
		if i == dd.hover {
			want = 1
		}
		d := want - dd.grow[i]
		if d > 0.02 || d < -0.02 {
			dd.grow[i] += d * 0.3
			done = false
		} else {
			dd.grow[i] = want
		}
	}
	if done || dd.mode != dropOpen {
		procKillTimer.Call(dd.hwnd, idDropAnim)
		dd.animating = false
	}
	if dd.mode == dropOpen {
		dropPaint()
	}
}

// dropHoverAt updates the circle under the screen point pt (device px); true when it changed.
func dropHoverAt(pt point) bool {
	h := -1
	if dd.mode == dropOpen && dd.dpi != 0 {
		lx := int32(int64(pt.X-dd.x) * 96 / int64(dd.dpi))
		ly := int32(int64(pt.Y-dd.y) * 96 / int64(dd.dpi))
		if h = dropHit(dd.slots, lx, ly); h >= len(dd.devs) {
			h = -1
		}
	}
	if h == dd.hover {
		return false
	}
	dd.hover = h
	return true
}

// dropPt unpacks a POINTL passed by value (one 64-bit register: x low, y high).
func dropPt(v uintptr) point {
	return point{int32(uint32(uint64(v))), int32(uint32(uint64(v) >> 32))}
}

func setEffect(p uintptr, v uint32) {
	if p != 0 {
		**(**uint32)(unsafe.Pointer(&p)) = v
	}
}

// dataFiles are the paths in a data object's CF_HDROP (nil when it has none); only says whether it has them when
// read is false (count = 1).
func dataFiles(obj uintptr, read bool) (paths []string, count int) {
	if obj == 0 {
		return nil, 0
	}
	o := *(*unsafe.Pointer)(unsafe.Pointer(&obj))
	fe := formatEtc{Format: cfHDrop, Aspect: dvAspect, Index: -1, Tymed: tymedHGlobal}
	if !read {
		if comCall(o, 5, uintptr(unsafe.Pointer(&fe))) != 0 { // QueryGetData
			return nil, 0
		}
	}
	var med stgMedium
	if comCall(o, 3, uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(&med))) != 0 || med.Handle == 0 { // GetData
		return nil, 0
	}
	defer procReleaseStgMedium.Call(uintptr(unsafe.Pointer(&med)))
	n, _, _ := procDragQueryFileW.Call(med.Handle, 0xFFFFFFFF, 0, 0)
	if !read {
		return nil, int(n)
	}
	for i := uintptr(0); i < n && i < 256; i++ {
		l, _, _ := procDragQueryFileW.Call(med.Handle, i, 0, 0)
		if l == 0 {
			continue
		}
		buf := make([]uint16, l+1)
		procDragQueryFileW.Call(med.Handle, i, uintptr(unsafe.Pointer(&buf[0])), l+1)
		paths = append(paths, windows.UTF16ToString(buf))
	}
	return paths, len(paths)
}

// ---- IDropTarget ------------------------------------------------------------------------------------------

func newDropTarget() *dropTargetObj {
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
		windows.NewCallback(func(this uintptr) uintptr { return 2 }), // AddRef: lives as long as the process
		windows.NewCallback(func(this uintptr) uintptr { return 1 }), // Release
		windows.NewCallback(func(this, obj, keys, pt, effect uintptr) uintptr { // DragEnter
			_, n := dataFiles(obj, false)
			if n == 0 { // not files: out of the way, so the drag reaches the window below
				setEffect(effect, dropEffNone)
				if dd.mode == dropCatch {
					dropHide()
				}
				return 0
			}
			dd.inside, dd.files = true, n
			if paths, _ := dataFiles(obj, true); len(paths) > 0 {
				dd.files, dd.first = len(paths), filepath.Base(paths[0])
			}
			if dd.mode != dropOpen {
				dropShow(dropOpen, false)
			}
			dropHoverAt(dropPt(pt))
			dropAnimStart()
			setEffect(effect, map[bool]uint32{true: dropEffCopy, false: dropEffNone}[dd.hover >= 0])
			return 0
		}),
		windows.NewCallback(func(this, keys, pt, effect uintptr) uintptr { // DragOver
			if !dd.inside || dd.mode != dropOpen {
				setEffect(effect, dropEffNone)
				return 0
			}
			if dropHoverAt(dropPt(pt)) {
				dropAnimStart()
			}
			setEffect(effect, map[bool]uint32{true: dropEffCopy, false: dropEffNone}[dd.hover >= 0])
			return 0
		}),
		windows.NewCallback(func(this uintptr) uintptr { // DragLeave
			if dd.inside {
				dropCollapse()
			}
			return 0
		}),
		windows.NewCallback(func(this, obj, keys, pt, effect uintptr) uintptr { // Drop
			setEffect(effect, dropEffNone)
			if dd.mode == dropOpen && dd.inside {
				dropHoverAt(dropPt(pt))
				if i := dd.hover; i >= 0 && i < len(dd.devs) {
					if paths, _ := dataFiles(obj, true); len(paths) > 0 {
						mi.Lock()
						host := mi.host
						mi.Unlock()
						if host != nil && host.SendFiles != nil {
							id := dd.devs[i].ID
							go host.SendFiles(id, paths)
							setEffect(effect, dropEffCopy)
							dd.sent, dd.sentTo, dd.inside = i, dd.devs[i].Name, false
							dropPaint()
							procKillTimer.Call(dd.hwnd, idDropHide)
							procSetTimer.Call(dd.hwnd, idDropHide, uintptr(dropSentFor/time.Millisecond), 0)
							return 0
						}
					}
				}
			}
			dropHide()
			return 0
		}),
	}
	return &dropTargetObj{vtbl: vt}
}

// ---- window ------------------------------------------------------------------------------------------------

func dropProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmPaint:
		var ps paintStruct
		procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmEraseBkgnd:
		return 1
	case wmMouseActivate:
		return maNoActivate
	case wmDropCheck:
		dropCheck()
		return 0
	case wmDropUp:
		dropUp()
		return 0
	case wmTimer:
		switch wp {
		case idDropWatch:
			if dd.btn {
				dropCheck() // ends the watch itself when the button is no longer held
			} else {
				dropUp()
			}
		case idDropHide:
			dropHide()
		case idDropFade:
			dropFade()
		case idDropAnim:
			dropAnimate()
		case idDropGlow:
			if dd.mode == dropOpen && !dd.animating { // dropAnimate paints while it runs
				dropPaint()
			}
		}
		return 0
	case wmSettingChange, wmDisplayChange, wmDpiChanged:
		if dd.mode != dropHidden {
			dropShow(dd.mode, dd.shell)
		}
		return 0
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		if dd.hook != 0 {
			procUnhookWindowsHookEx.Call(dd.hook)
			dd.hook = 0
		}
		procRevokeDragDrop.Call(hwnd)
		procKillTimer.Call(hwnd, idDropWatch)
		procKillTimer.Call(hwnd, idDropHide)
		procKillTimer.Call(hwnd, idDropFade)
		procKillTimer.Call(hwnd, idDropAnim)
		procKillTimer.Call(hwnd, idDropGlow)
		dd.c.free()
		dd.out.free()
		for i, f := range dd.fonts {
			if f != 0 {
				procDeleteObject.Call(f)
				dd.fonts[i] = 0
			}
		}
		dd.fontDPI, dd.hwnd = 0, 0
		ddHwnd.Lock()
		ddHwnd.hwnd = 0
		ddHwnd.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// onColor is the glyph colour on a filled circle of bg: white unless bg is very light.
func onColor(bg uint32) uint32 {
	l := 0.2126*float64(bg>>16&0xFF) + 0.7152*float64(bg>>8&0xFF) + 0.0722*float64(bg&0xFF)
	if l > 185 {
		return 0x111113
	}
	return 0xFFFFFF
}

// dropPhase is the gradient's angle now (radians; 0 with animations off).
func dropPhase() float64 {
	if !animationsOn() || dd.glowAt.IsZero() {
		return 0
	}
	return time.Since(dd.glowAt).Seconds() / dropGlowTurn * 2 * math.Pi
}

// gradAt is a smooth three-colour loop at angle a (radians): a, b, c a third of a turn apart, blended by cosines.
func gradAt(a float64, c1, c2, c3 uint32) uint32 {
	w := func(off float64) float64 { v := (math.Cos(a-off) + 1) / 2; return v * v * v }
	w1, w2, w3 := w(0), w(2*math.Pi/3), w(4*math.Pi/3)
	sum := w1 + w2 + w3
	ch := func(sh uint) uint32 {
		v := (w1*float64(c1>>sh&0xFF) + w2*float64(c2>>sh&0xFF) + w3*float64(c3>>sh&0xFF)) / sum
		return uint32(v+0.5) << sh
	}
	return ch(16) | ch(8) | ch(0)
}
