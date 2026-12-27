// SPDX-License-Identifier: GPL-3.0-or-later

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

	"orbit/internal/cocoa"
)

// Screen control on macOS (PROTOCOL 15) with public Quartz APIs only:
//   - displays: CGGetActiveDisplayList (mirrors skipped), CGDisplayBounds (global points) and the display mode's
//     pixel size. A Monitor's X/Y are its origin in the pixel desktop (macPixelOrigins, macshare.go: the
//     displays' pixels laid out as macOS arranges them in points), Width/Height its pixels, like the physical
//     pixels of the Windows build;
//   - capture: a ScreenCaptureKit stream of the display (capture_darwin.go: scaled, sRGB, the pointer drawn in by
//     macOS, frames only when the screen changes). Fallback when ScreenCaptureKit can't start: CGDisplayCreateImage
//     (retired in macOS 15's SDK, still present at run time; CGWindowListCreateImage of the display's bounds when it
//     is missing or fails) drawn — scaled, colour-matched to sRGB — into a BGRA bitmap context the grabber owns, the
//     pointer drawn in by Orbit (Quartz leaves it out). Needs Screen Recording access: the first stream without it
//     asks once per run (CGRequestScreenCaptureAccess) and fails with a clear error;
//   - input: CGEvents posted at the HID tap (mouse, scroll via the non-variadic CGEventCreateScrollWheelEvent2,
//     keys by macOS key code, text as Unicode), volume/media keys as system-defined NSEvents. Needs Accessibility
//     access (the prompt is the one Lock uses, actions_darwin.go): without it macOS drops posted events silently, so
//     input fails with a clear error instead.

var cg struct {
	once sync.Once
	err  error

	activeList  func(max uint32, ids *uint32, n *uint32) int32
	mainID      func() uint32
	asleep      func(id uint32) uint32
	bounds      func(id uint32) macRect
	mirrors     func(id uint32) uint32
	pixWide     func(id uint32) uint64
	pixHigh     func(id uint32) uint64
	copyMode    func(id uint32) uintptr
	modePixW    func(mode uintptr) uint64
	modePixH    func(mode uintptr) uint64
	modeRelease func(mode uintptr)

	createImage  func(id uint32) uintptr                            // nil when gone
	listImage    func(r macRect, list, window, opts uint32) uintptr // nil when gone
	preflight    func() bool                                        // CGPreflightScreenCaptureAccess
	request      func() bool                                        // CGRequestScreenCaptureAccess
	imageRelease func(img uintptr)                                  //
	csWithName   func(name uintptr) uintptr                         // CGColorSpaceCreateWithName
	csDeviceRGB  func() uintptr                                     //
	csRelease    func(cs uintptr)                                   //
	bmpCreate    func(data uintptr, w, h, bpc, bpr uint64, cs uintptr, info uint32) uintptr
	bmpData      func(ctx uintptr) uintptr
	bmpBPR       func(ctx uintptr) uint64
	drawImage    func(ctx uintptr, r macRect, img uintptr)
	setInterp    func(ctx uintptr, q int32)
	ctxRelease   func(ctx uintptr)

	evCreate   func(source uintptr) uintptr
	evLocation func(ev uintptr) macPoint
	mouseEv    func(source uintptr, typ uint32, p macPoint, button uint32) uintptr
	scrollEv   func(source uintptr, units, count uint32, w1, w2, w3 int32) uintptr
	keyEv      func(source uintptr, key uint16, down bool) uintptr
	setUnicode func(ev uintptr, n uint64, s *uint16)
	setInt     func(ev uintptr, field uint32, v int64)
	setFlags   func(ev uintptr, flags uint64)
	post       func(tap uint32, ev uintptr)
	cfRelease  func(obj uintptr)
}

func loadCG() error {
	cg.once.Do(func() {
		need := func(f any, fw, name string) {
			if !cocoa.Func(f, fw, name) && cg.err == nil {
				cg.err = fmt.Errorf("screen control: %s is missing on this macOS", name)
			}
		}
		const g, cf = "CoreGraphics", "CoreFoundation"
		need(&cg.activeList, g, "CGGetActiveDisplayList")
		need(&cg.mainID, g, "CGMainDisplayID")
		need(&cg.asleep, g, "CGDisplayIsAsleep")
		need(&cg.bounds, g, "CGDisplayBounds")
		need(&cg.mirrors, g, "CGDisplayMirrorsDisplay")
		need(&cg.pixWide, g, "CGDisplayPixelsWide")
		need(&cg.pixHigh, g, "CGDisplayPixelsHigh")
		need(&cg.copyMode, g, "CGDisplayCopyDisplayMode")
		need(&cg.modePixW, g, "CGDisplayModeGetPixelWidth")
		need(&cg.modePixH, g, "CGDisplayModeGetPixelHeight")
		need(&cg.modeRelease, g, "CGDisplayModeRelease")
		need(&cg.imageRelease, g, "CGImageRelease")
		need(&cg.csDeviceRGB, g, "CGColorSpaceCreateDeviceRGB")
		need(&cg.csRelease, g, "CGColorSpaceRelease")
		need(&cg.bmpCreate, g, "CGBitmapContextCreate")
		need(&cg.bmpData, g, "CGBitmapContextGetData")
		need(&cg.bmpBPR, g, "CGBitmapContextGetBytesPerRow")
		need(&cg.drawImage, g, "CGContextDrawImage")
		need(&cg.setInterp, g, "CGContextSetInterpolationQuality")
		need(&cg.ctxRelease, g, "CGContextRelease")
		need(&cg.evCreate, g, "CGEventCreate")
		need(&cg.evLocation, g, "CGEventGetLocation")
		need(&cg.mouseEv, g, "CGEventCreateMouseEvent")
		need(&cg.scrollEv, g, "CGEventCreateScrollWheelEvent2") // macOS 10.13+, not variadic
		need(&cg.keyEv, g, "CGEventCreateKeyboardEvent")
		need(&cg.setUnicode, g, "CGEventKeyboardSetUnicodeString")
		need(&cg.setInt, g, "CGEventSetIntegerValueField")
		need(&cg.setFlags, g, "CGEventSetFlags")
		need(&cg.post, g, "CGEventPost")
		need(&cg.cfRelease, cf, "CFRelease")
		if !cocoa.Func(&cg.createImage, g, "CGDisplayCreateImage") {
			cg.createImage = nil
		}
		if !cocoa.Func(&cg.listImage, g, "CGWindowListCreateImage") {
			cg.listImage = nil
		}
		if !cocoa.Func(&cg.csWithName, g, "CGColorSpaceCreateWithName") {
			cg.csWithName = nil
		}
		if !cocoa.Func(&cg.preflight, g, "CGPreflightScreenCaptureAccess") || !cocoa.Func(&cg.request, g, "CGRequestScreenCaptureAccess") {
			cg.preflight, cg.request = nil, nil // before macOS 10.15 there was no Screen Recording permission
		}
	})
	return cg.err
}

// ---- monitors ------------------------------------------------------------------------------------------

type macDisplay struct {
	id     uint32
	bounds macRect
	pixW   int
	pixH   int
}

// displays lists the active displays that aren't mirroring another one, main display first.
func displays() ([]macDisplay, error) {
	var ids [32]uint32
	var n uint32
	if e := cg.activeList(uint32(len(ids)), &ids[0], &n); e != 0 {
		return nil, fmt.Errorf("CGGetActiveDisplayList: error %d", e)
	}
	main := cg.mainID()
	var out []macDisplay
	for _, id := range ids[:min(int(n), len(ids))] {
		if cg.mirrors(id) != 0 {
			continue
		}
		d := macDisplay{id: id, bounds: cg.bounds(id)}
		if mode := cg.copyMode(id); mode != 0 {
			d.pixW, d.pixH = int(cg.modePixW(mode)), int(cg.modePixH(mode))
			cg.modeRelease(mode)
		}
		if d.pixW <= 0 || d.pixH <= 0 {
			d.pixW, d.pixH = int(cg.pixWide(id)), int(cg.pixHigh(id))
		}
		if d.pixW > 0 && d.pixH > 0 && d.bounds.W > 0 && d.bounds.H > 0 {
			out = append(out, d)
		}
	}
	slices.SortStableFunc(out, func(a, b macDisplay) int {
		switch {
		case (a.id == main) != (b.id == main):
			if a.id == main {
				return -1
			}
			return 1
		case a.bounds.X != b.bounds.X:
			return int(math.Copysign(1, a.bounds.X-b.bounds.X))
		case a.bounds.Y != b.bounds.Y:
			return int(math.Copysign(1, a.bounds.Y-b.bounds.Y))
		}
		return 0
	})
	if len(out) == 0 {
		return nil, errors.New("no display found")
	}
	return out, nil
}

// DisplayAsleep: the main display sleeps, or no display can be drawn on (all of them sleep).
func DisplayAsleep() bool {
	if loadCG() != nil {
		return false
	}
	_, err := displays()
	return err != nil || cg.asleep(cg.mainID()) != 0
}

// layoutOf is the displays as one pixel desktop (macPixelOrigins, macshare.go).
func layoutOf(ds []macDisplay) macLayout {
	md := make([]macDisp, len(ds))
	for i, d := range ds {
		md[i] = macDisp{B: d.bounds, PixW: d.pixW, PixH: d.pixH}
	}
	return newMacLayout(md)
}

// monitorsOf is the displays as Monitors: X/Y their origin in the pixel desktop (macPixelOrigins: displays that
// touch in points touch in pixels too, so the rectangles of a Retina display and its neighbours never overlap),
// Width/Height their pixels, like the physical pixels of the Windows build.
func monitorsOf(ds []macDisplay) []Monitor {
	l := layoutOf(ds)
	main := cg.mainID()
	out := make([]Monitor, len(ds))
	for i, d := range ds {
		out[i] = Monitor{Index: i, X: l.o[i].X, Y: l.o[i].Y, Width: d.pixW, Height: d.pixH, Primary: d.id == main,
			Scale: float64(d.pixW) / max(d.bounds.W, 1)}
	}
	return out
}

// Monitors lists the displays, main display (the one with the menu bar) first, then left to right.
func Monitors() ([]Monitor, error) {
	if err := loadCG(); err != nil {
		return nil, err
	}
	ds, err := displays()
	if err != nil {
		return nil, err
	}
	return monitorsOf(ds), nil
}

// displayOf finds m's display again (by origin and size, then by index and size, then origin): display ids aren't
// in Monitor.
func displayOf(m Monitor, ds []macDisplay) (macDisplay, bool) {
	mons := monitorsOf(ds)
	for i, mm := range mons {
		if mm.X == m.X && mm.Y == m.Y && mm.Width == m.Width && mm.Height == m.Height {
			return ds[i], true
		}
	}
	for i, mm := range mons {
		if mm.Index == m.Index && mm.Width == m.Width && mm.Height == m.Height {
			return ds[i], true
		}
	}
	for i, mm := range mons {
		if mm.X == m.X && mm.Y == m.Y {
			return ds[i], true
		}
	}
	return macDisplay{}, false
}

// ---- capture -------------------------------------------------------------------------------------------

var captureAsk struct {
	sync.Mutex
	asked bool
}

// errNoRecording: without Screen Recording access Quartz returns the desktop picture without any window.
var errNoRecording = errors.New("macOS hasn't allowed Orbithread to record the screen: turn Orbithread on in System Settings → " +
	"Privacy & Security → Screen & System Audio Recording, then quit and reopen Orbithread")

// screenAccess checks Screen Recording access; the first time it is missing in this run, macOS is asked to show its
// prompt (it points to System Settings).
func screenAccess() error {
	if cg.preflight == nil || cg.preflight() {
		return nil
	}
	captureAsk.Lock()
	ask := !captureAsk.asked
	captureAsk.asked = true
	captureAsk.Unlock()
	if ask && cg.request() {
		return nil
	}
	return errNoRecording
}

type cgGrabber struct {
	m      Monitor
	id     uint32
	bounds macRect
	w, h   int
	ctx    uintptr // CGBitmapContext (BGRA, owns its memory)
	data   uintptr
	bpr    int
	rgba   *image.RGBA
}

// OpenScreen prepares capturing m at scale (0 < scale <= 1): through ScreenCaptureKit, else Quartz.
func OpenScreen(m Monitor, scale float64) (Grabber, error) {
	if m.Width <= 0 || m.Height <= 0 || scale <= 0 || scale > 1 {
		return nil, errors.New("invalid monitor or scale")
	}
	if err := loadCG(); err != nil {
		return nil, err
	}
	g, err := openSCKScreen(m, scale)
	if err == nil || errors.Is(err, errNoRecording) || errors.Is(err, errDisplayGone) {
		return g, err
	}
	logScreenFallback(err)
	return openCGScreen(m, scale)
}

// openCGScreen is the Quartz capture (CGDisplayCreateImage), for when ScreenCaptureKit can't start.
func openCGScreen(m Monitor, scale float64) (Grabber, error) {
	if cg.createImage == nil && cg.listImage == nil {
		return nil, errors.New("this macOS has no screen capture function Orbithread can use")
	}
	if err := screenAccess(); err != nil {
		return nil, err
	}
	ds, err := displays()
	if err != nil {
		return nil, err
	}
	d, ok := displayOf(m, ds)
	if !ok {
		return nil, errDisplayGone
	}
	g := &cgGrabber{m: m, id: d.id, bounds: d.bounds,
		w: max(1, int(math.Round(float64(m.Width)*scale))), h: max(1, int(math.Round(float64(m.Height)*scale)))}
	cs := uintptr(0)
	if cg.csWithName != nil {
		if name := cocoa.Sym("CoreGraphics", "kCGColorSpaceSRGB"); name != 0 {
			cs = cg.csWithName(*(*uintptr)(cocoa.Ptr(name)))
		}
	}
	if cs == 0 {
		cs = cg.csDeviceRGB()
	}
	if cs == 0 {
		return nil, errors.New("CGColorSpaceCreate failed")
	}
	const bgrx = 6 | 2<<12 // kCGImageAlphaNoneSkipFirst | kCGBitmapByteOrder32Little: B G R x in memory
	g.ctx = cg.bmpCreate(0, uint64(g.w), uint64(g.h), 8, 0, cs, bgrx)
	cg.csRelease(cs)
	if g.ctx == 0 {
		return nil, errors.New("CGBitmapContextCreate failed")
	}
	g.data, g.bpr = cg.bmpData(g.ctx), int(cg.bmpBPR(g.ctx))
	if g.data == 0 || g.bpr < g.w*4 {
		g.Close()
		return nil, errors.New("CGBitmapContext has no memory")
	}
	if g.w != m.Width || g.h != m.Height {
		cg.setInterp(g.ctx, 4) // kCGInterpolationMedium: legible text when scaled down, cheap enough for 20 fps
	} else {
		cg.setInterp(g.ctx, 1) // kCGInterpolationNone: a straight copy
	}
	return g, nil
}

var _ RawGrabber = (*cgGrabber)(nil)

// GrabRaw captures into the bitmap context and returns its memory (BGRA, valid until the next grab).
func (g *cgGrabber) GrabRaw() (f Frame, err error) {
	cocoa.Pool(func() { f, err = g.grab() }) // Quartz may autorelease; this thread has no run loop pool
	return f, err
}

func (g *cgGrabber) grab() (Frame, error) {
	if g.ctx == 0 {
		return Frame{}, errors.New("grabber closed")
	}
	img := uintptr(0)
	if cg.createImage != nil {
		img = cg.createImage(g.id)
	}
	if img == 0 && cg.listImage != nil {
		const onScreenOnly, nullWindow, imageDefault = 1, 0, 0
		img = cg.listImage(g.bounds, onScreenOnly, nullWindow, imageDefault)
	}
	if img == 0 {
		return Frame{}, errors.New("screen capture failed (display asleep or the Mac locked?)")
	}
	cg.drawImage(g.ctx, macRect{W: float64(g.w), H: float64(g.h)}, img)
	cg.imageRelease(img)
	f := Frame{Pix: unsafe.Slice((*byte)(cocoa.Ptr(g.data)), g.bpr*g.h), Stride: g.bpr, W: g.w, H: g.h, BGRA: true}
	g.drawPointer(f)
	return f, nil
}

// drawPointer paints the mouse pointer when it is on this display.
func (g *cgGrabber) drawPointer(f Frame) {
	p, ok := pointerLocation()
	if !ok || !g.bounds.contains(p.X, p.Y) {
		return
	}
	sx, sy := float64(g.w)/g.bounds.W, float64(g.h)/g.bounds.H
	macDrawArrow(f, int(math.Round((p.X-g.bounds.X)*sx)), int(math.Round((p.Y-g.bounds.Y)*sy)), max(8, int(math.Round(19*sy))))
}

// Grab captures and converts the whole frame to RGBA.
func (g *cgGrabber) Grab() (*image.RGBA, error) {
	f, err := g.GrabRaw()
	if err != nil {
		return nil, err
	}
	if g.rgba == nil {
		g.rgba = image.NewRGBA(image.Rect(0, 0, g.w, g.h))
	}
	g.rgba.Pix = frameToRGBA(g.rgba.Pix, f)
	return g.rgba, nil
}

func (g *cgGrabber) Close() {
	if g.ctx != 0 {
		cg.ctxRelease(g.ctx)
		g.ctx, g.data = 0, 0
	}
}

// ---- input ---------------------------------------------------------------------------------------------

// pointerLocation is the mouse position in global points.
func pointerLocation() (macPoint, bool) {
	ev := cg.evCreate(0)
	if ev == 0 {
		return macPoint{}, false
	}
	p := cg.evLocation(ev)
	cg.cfRelease(ev)
	return p, true
}

var axMu sync.Mutex

var errNoAccessibility = errors.New("macOS hasn't allowed Orbithread to control this Mac: turn Orbithread on in System Settings → " +
	"Privacy & Security → Accessibility")

// inputAccess checks Accessibility access (posted events are dropped without it), asking once per run like Lock.
func inputAccess() error {
	loadLockFns()
	if lockFns.axTrusted == nil || lockFns.axTrusted() {
		return nil
	}
	axMu.Lock()
	askAccessibility()
	axMu.Unlock()
	return errNoAccessibility
}

// Event types, fields and constants (CGEventTypes.h).
const (
	evLeftDown, evLeftUp, evRightDown, evRightUp, evMoved = 1, 2, 3, 4, 5
	evLeftDrag, evRightDrag                               = 6, 7
	evOtherDown, evOtherUp, evOtherDrag                   = 25, 26, 27
	fieldClickState, fieldDeltaX, fieldDeltaY             = 1, 4, 5
	fieldButtonNumber                                     = 3
	hidTap, unitLine, unitPixel                           = 0, 1, 0
	kvkReturn, kvkTab                                     = 0x24, 0x30
)

// inputState is what stays pressed between requests (keydown / down without their up yet).
var inputState struct {
	sync.Mutex
	flags   uint64  // held modifiers
	buttons [3]bool // left, right, middle
	clicks  macClicks

	// What asking macOS again for every pointer move would cost more than the move itself (displays: 0.3 ms).
	displays   []macDisplay // as read at displaysAt
	displaysAt time.Time
	allowedAt  time.Time // Accessibility was last seen granted (a refusal isn't kept: granting works at once)
}

const (
	inputDisplaysKeep = 500 * time.Millisecond // the receiving side's own monitor list may be this old too
	inputAllowedKeep  = time.Second
)

// inputAllowed is inputAccess, asked again only once the last yes is inputAllowedKeep old (under inputState).
func inputAllowed() error {
	if time.Since(inputState.allowedAt) < inputAllowedKeep {
		return nil
	}
	if err := inputAccess(); err != nil {
		return err
	}
	inputState.allowedAt = time.Now()
	return nil
}

// inputDisplays is displays, read again once they are older than keep (under inputState).
func inputDisplays(keep time.Duration) ([]macDisplay, error) {
	if time.Since(inputState.displaysAt) < keep {
		return inputState.displays, nil
	}
	ds, err := displays()
	if err != nil {
		return nil, err
	}
	inputState.displays, inputState.displaysAt = ds, time.Now()
	return ds, nil
}

// inputDisplayOf is m's display (under inputState). One that isn't among the displays kept may have just come:
// they are read again before it counts as gone.
func inputDisplayOf(m Monitor) (macDisplay, error) {
	for _, keep := range []time.Duration{inputDisplaysKeep, 0} {
		ds, err := inputDisplays(keep)
		if err != nil {
			return macDisplay{}, err
		}
		if d, ok := displayOf(m, ds); ok {
			return d, nil
		}
	}
	return macDisplay{}, errors.New("that display is gone")
}

var buttonIndex = map[string]int{"left": 0, "right": 1, "middle": 2}

// SendInputEvents posts evs in order. Move coordinates are 0..1 of m; keys without a Mac equivalent are skipped.
func SendInputEvents(m Monitor, evs []InputEvent) error {
	if err := loadCG(); err != nil {
		return err
	}
	if len(evs) == 0 {
		return nil
	}
	inputState.Lock()
	defer inputState.Unlock()
	if err := inputAllowed(); err != nil {
		return err
	}
	var err error
	cocoa.Pool(func() { err = postEvents(m, evs) })
	return err
}

var errEvent = errors.New("couldn't create an input event")

func postEvents(m Monitor, evs []InputEvent) error {
	post := func(ev uintptr) {
		cg.post(hidTap, ev)
		cg.cfRelease(ev)
	}
	mouse := func(typ uint32, p macPoint, btn int, click int, dx, dy int) error {
		ev := cg.mouseEv(0, typ, p, uint32(btn))
		if ev == 0 {
			return errEvent
		}
		if click > 0 {
			cg.setInt(ev, fieldClickState, int64(click))
		}
		if btn == 2 {
			cg.setInt(ev, fieldButtonNumber, 2)
		}
		if dx != 0 || dy != 0 {
			cg.setInt(ev, fieldDeltaX, int64(dx))
			cg.setInt(ev, fieldDeltaY, int64(dy))
		}
		if inputState.flags != 0 {
			cg.setFlags(ev, inputState.flags)
		}
		post(ev)
		return nil
	}
	moveTo := func(p macPoint, dx, dy int) error {
		typ, btn := uint32(evMoved), 0
		switch b := inputState.buttons; {
		case b[0]:
			typ = evLeftDrag
		case b[1]:
			typ, btn = evRightDrag, 1
		case b[2]:
			typ, btn = evOtherDrag, 2
		}
		return mouse(typ, p, btn, 0, dx, dy)
	}
	button := func(name string, up bool) error {
		i, ok := buttonIndex[name]
		if !ok {
			i = 0
		}
		p, _ := pointerLocation()
		typ := [3][2]uint32{{evLeftDown, evLeftUp}, {evRightDown, evRightUp}, {evOtherDown, evOtherUp}}[i][boolIndex(up)]
		inputState.buttons[i] = !up
		if !up {
			inputState.clicks.down(i, p, time.Now())
		}
		return mouse(typ, p, i, max(inputState.clicks.n, 1), 0, 0)
	}
	key := func(code uint16, down bool, flags uint64) error {
		ev := cg.keyEv(0, code, down)
		if ev == 0 {
			return errEvent
		}
		cg.setFlags(ev, flags)
		post(ev)
		return nil
	}
	press := func(k Key, down bool) error {
		if nx, ok := macMediaKeys[k.VK]; ok {
			return mediaKey(nx, down)
		}
		code, flag, ok := macKey(k)
		if !ok || k.VK == 0x0D && k.Ext {
			// left / right modifiers (a Windows PC's shared keyboard sends those), the keypad, …: macshare.go
			code, flag, ok = macKeyExtra(k.VK, k.Ext)
		}
		if !ok {
			return nil
		}
		if down {
			inputState.flags |= flag
		} else {
			inputState.flags &^= flag
		}
		return key(code, down, inputState.flags)
	}
	unicode := func(u []uint16) error {
		for _, down := range []bool{true, false} {
			ev := cg.keyEv(0, 0, down)
			if ev == 0 {
				return errEvent
			}
			cg.setUnicode(ev, uint64(len(u)), &u[0])
			cg.setFlags(ev, 0) // text, never a shortcut
			post(ev)
		}
		return nil
	}
	tap := func(code uint16) error {
		if err := key(code, true, 0); err != nil {
			return err
		}
		return key(code, false, 0)
	}

	for _, e := range evs {
		var err error
		switch e.Kind {
		case "move":
			var d macDisplay
			if d, err = inputDisplayOf(m); err == nil {
				err = moveTo(macMovePoint(d.bounds, d.pixW, d.pixH, e.X, e.Y), 0, 0)
			}
		case "rel":
			var all []macDisplay
			if all, err = inputDisplays(inputDisplaysKeep); err == nil {
				p, _ := pointerLocation()
				rects := make([]macRect, len(all))
				for i, d := range all {
					rects[i] = d.bounds
				}
				// DX/DY are pixels of the remote trackpad; a Mac pointer moves in points (one point ≈ one pixel at 1x).
				err = moveTo(macClamp(rects, macPoint{p.X + float64(e.DX), p.Y + float64(e.DY)}), e.DX, e.DY)
			}
		case "down", "up":
			err = button(e.Button, e.Kind == "up")
		case "click":
			if e.Count > 1 {
				inputState.clicks = macClicks{} // a double click of its own, whatever came before it
			}
			for range max(e.Count, 1) {
				if err = button(e.Button, false); err == nil {
					err = button(e.Button, true)
				}
			}
		case "scroll":
			// Windows signs (dy > 0 = wheel up, dx > 0 = right); Quartz: wheel1 > 0 = up, wheel2 > 0 = left.
			ev := cg.scrollEv(0, unitLine, 2, int32(e.DY), int32(-e.DX), 0)
			if ev == 0 {
				err = errEvent
				break
			}
			if inputState.flags != 0 {
				cg.setFlags(ev, inputState.flags)
			}
			post(ev)
		case "wheel":
			// Smooth scrolling in pixels (FineWheelPerNotch of them to a notch), the same signs as "scroll".
			ev := cg.scrollEv(0, unitPixel, 2, int32(e.DY), int32(-e.DX), 0)
			if ev == 0 {
				err = errEvent
				break
			}
			if inputState.flags != 0 {
				cg.setFlags(ev, inputState.flags)
			}
			post(ev)
		case "text":
			u := utf16.Encode([]rune(e.Text))
			for i := 0; i < len(u) && err == nil; i++ {
				switch c := u[i]; {
				case c == '\r' && i+1 < len(u) && u[i+1] == '\n':
				case c == '\r' || c == '\n':
					err = tap(kvkReturn)
				case c == '\t':
					err = tap(kvkTab)
				case utf16.IsSurrogate(rune(c)) && i+1 < len(u):
					err = unicode(u[i : i+2])
					i++
				default:
					err = unicode(u[i : i+1])
				}
			}
		case "vk": // a Windows virtual key from a keyboard grab
			for _, k := range e.Keys {
				if err = press(k, !e.Up); err != nil {
					break
				}
			}
		case "key", "keydown", "keyup":
			if e.Kind != "keyup" {
				for _, k := range e.Keys {
					if err = press(k, true); err != nil {
						break
					}
				}
			}
			if e.Kind != "keydown" && err == nil {
				for i := len(e.Keys) - 1; i >= 0 && err == nil; i-- {
					err = press(e.Keys[i], false)
				}
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func boolIndex(b bool) int {
	if b {
		return 1
	}
	return 0
}

// mediaKey posts a volume/media key (NX_KEYTYPE_*) the way the keyboard's own keys arrive: an NSEvent of type
// NSEventTypeSystemDefined, subtype 8 (NX_SUBTYPE_AUX_CONTROL_BUTTONS), turned into its CGEvent.
func mediaKey(nx int, down bool) error {
	cocoa.Load("AppKit")
	state := 0xb // NX_KEYUP
	if down {
		state = 0xa // NX_KEYDOWN
	}
	ev := cocoa.Send(cocoa.Class("NSEvent"), "otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:",
		uint64(14), cocoa.Point{}, uint64(state<<8), float64(0), int64(0), ID(0), int16(8), int64(nx<<16|state<<8), int64(-1))
	if ev == 0 || !cocoa.Get[bool](ev, "respondsToSelector:", cocoa.Sel("CGEvent")) {
		return errEvent
	}
	if c := cocoa.Get[uintptr](ev, "CGEvent"); c != 0 { // owned by the NSEvent: not released here
		cg.post(hidTap, c)
	}
	return nil
}
