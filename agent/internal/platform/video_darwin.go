// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"orbit/internal/cocoa"
)

// The video screen stream and window sharing on macOS (PROTOCOL 20.6), the same behaviour as the Windows build
// (server/video.go drives both; the wire format is the server's):
//   - OpenDuplicator: a ScreenCaptureKit stream of the display at its pixel size, without the pointer (the viewer
//     draws its own from CursorNow), frames only when the screen changes (capture_darwin.go);
//   - OpenH264: VideoToolbox (h264_darwin.go);
//   - window sharing duplicates the display the window is on and crops to its frame, like Windows: ListWindows,
//     WindowState and WindowTitle read the window server's list (CGWindowListCopyWindowInfo; titles need the Screen
//     Recording access capture already needs); FocusWindow and FitWindow go through the Accessibility API (the
//     access remote input already needs). Window ids are CGWindowIDs. Minimised windows and windows on another Space
//     aren't listed; a shared window that goes there reads as minimised until it's back;
//   - no keyboard grab (SetKeyGrab: macOS has no Windows key to keep from the local system).

const dupFPS = 60 // the capture never limits the stream; the server paces it

// ---- duplication -------------------------------------------------------------------------------------------------

type sckDup struct {
	s      *sckStream
	region image.Rectangle
}

// OpenDuplicator captures m (ScreenCaptureKit) for the video stream.
func OpenDuplicator(m Monitor) (Duplicator, error) {
	if m.Width <= 0 || m.Height <= 0 {
		return nil, errors.New("invalid monitor")
	}
	if err := loadCG(); err != nil {
		return nil, err
	}
	var s *sckStream
	err := sckMonitor(m, func(d macDisplay, display ID) (err error) {
		s, err = startSCKStream(sckDisplayFilter(display), m.Width, m.Height, dupFPS, false)
		return err
	})
	switch {
	case errors.Is(err, errDisplayGone):
		return nil, fmt.Errorf("%w: %v", ErrCaptureLost, err)
	case err != nil:
		return nil, err
	}
	return &sckDup{s: s}, nil
}

// Next waits up to timeout for the screen to change (a new region is cut from the last picture at once).
func (d *sckDup) Next(region image.Rectangle, timeout time.Duration) (Frame, bool, error) {
	if d.s == nil {
		return Frame{}, false, errors.New("duplicator closed")
	}
	moved := region != d.region
	wait := timeout
	if moved {
		wait = 0
	}
	news, err := d.s.take(wait)
	if err != nil {
		return Frame{}, false, fmt.Errorf("%w: %v", ErrCaptureLost, err)
	}
	d.region = region
	return d.s.frameOf(region), news || moved, nil
}

func (d *sckDup) Close() {
	if d.s != nil {
		d.s.close()
		d.s = nil
	}
}

// ---- windows -----------------------------------------------------------------------------------------------------

// macWin is one entry of the window server's list.
type macWin struct {
	id       uint32
	pid      int32
	layer    int
	title    string
	owner    string
	b        macRect // global points
	onScreen bool
	alpha    float64
}

var cgWinList = sync.OnceValue(func() func(option, relativeTo uint32) uintptr {
	var f func(option, relativeTo uint32) uintptr
	if !cocoa.Func(&f, "CoreGraphics", "CGWindowListCopyWindowInfo") {
		return nil
	}
	return f
})

const (
	winOnScreen  = 1 << 0 // kCGWindowListOptionOnScreenOnly
	winIncluding = 1 << 3 // kCGWindowListOptionIncludingWindow
	winNoDesktop = 1 << 4 // kCGWindowListExcludeDesktopElements
	winMinSide   = 40     // points: smaller windows (status items, helpers) aren't listed
)

// cgWindows reads the window server's list (front to back).
func cgWindows(option, rel uint32) []macWin {
	list := cgWinList()
	if list == nil {
		return nil
	}
	var out []macWin
	cocoa.Pool(func() {
		arr := ID(list(option, rel))
		if arr == 0 {
			return
		}
		defer cocoa.Release(arr) // a Copy function's result
		key := func(name string) ID {
			if k := cocoa.StringConst("CoreGraphics", name); k != 0 {
				return k
			}
			return cocoa.String(name) // the constants' values are their names
		}
		numK, pidK, layerK, nameK, ownerK := key("kCGWindowNumber"), key("kCGWindowOwnerPID"), key("kCGWindowLayer"), key("kCGWindowName"), key("kCGWindowOwnerName")
		boundsK, onK, alphaK := key("kCGWindowBounds"), key("kCGWindowIsOnscreen"), key("kCGWindowAlpha")
		num := func(d, k ID) float64 { return cocoa.Get[float64](cocoa.Send(d, "objectForKey:", k), "doubleValue") }
		for _, d := range cocoa.Items(arr) {
			w := macWin{id: uint32(num(d, numK)), pid: int32(num(d, pidK)), layer: int(num(d, layerK)),
				title: cocoa.GoString(cocoa.Send(d, "objectForKey:", nameK)), owner: cocoa.GoString(cocoa.Send(d, "objectForKey:", ownerK)),
				onScreen: cocoa.Get[bool](cocoa.Send(d, "objectForKey:", onK), "boolValue"), alpha: 1}
			if a := cocoa.Send(d, "objectForKey:", alphaK); a != 0 {
				w.alpha = cocoa.Get[float64](a, "doubleValue")
			}
			if b := cocoa.Send(d, "objectForKey:", boundsK); b != 0 {
				w.b = macRect{X: num(b, cocoa.String("X")), Y: num(b, cocoa.String("Y")), W: num(b, cocoa.String("Width")), H: num(b, cocoa.String("Height"))}
			}
			out = append(out, w)
		}
	})
	return out
}

// shareable: an app's normal window, big enough to share, not Orbit's.
func (w macWin) shareable() bool {
	return w.id != 0 && w.layer == 0 && w.alpha > 0 && w.b.W >= winMinSide && w.b.H >= winMinSide &&
		int(w.pid) != os.Getpid() && (w.title != "" || w.owner != "")
}

// own: one of Orbit's own windows that would be shareable but for that.
func (w macWin) own() bool {
	return w.id != 0 && w.layer == 0 && w.alpha > 0 && w.b.W >= winMinSide && w.b.H >= winMinSide && int(w.pid) == os.Getpid()
}

func (w macWin) name() string {
	if w.title != "" {
		return w.title
	}
	return w.owner
}

// macWindow reads one window (ok=false: it's gone).
func macWindow(id uint64) (macWin, bool) {
	if id == 0 || id > math.MaxUint32 {
		return macWin{}, false
	}
	for _, w := range cgWindows(winIncluding, uint32(id)) {
		if w.id == uint32(id) {
			return w, true
		}
	}
	return macWin{}, false
}

// currentLayout is the displays as one pixel desktop.
func currentLayout() (macLayout, bool) {
	if loadCG() != nil {
		return macLayout{}, false
	}
	ds, err := displays()
	if err != nil {
		return macLayout{}, false
	}
	return layoutOf(ds), true
}

// ListWindows lists the apps' windows on screen, front to back, not Orbit's own.
func ListWindows() ([]WindowInfo, error) { return listWindows(false) }

// ListTestWindows is ListWindows with Orbit's own dashboard window (not the menu bar popover) where it is in the order:
// a test session (PROTOCOL 66.2) may be testing Orbit itself.
func ListTestWindows() ([]WindowInfo, error) { return listWindows(true) }

// dashboardNumber is the dashboard window's window number (its CGWindowID; 0: closed), set on the main thread.
var dashboardNumber atomic.Uint64

func listWindows(withDashboard bool) ([]WindowInfo, error) {
	if cgWinList() == nil {
		return nil, ErrUnsupported
	}
	l, ok := currentLayout()
	if !ok {
		return nil, errors.New("no display found")
	}
	var out []WindowInfo
	icons := map[int32][]byte{}
	for _, w := range cgWindows(winOnScreen|winNoDesktop, 0) {
		if !w.shareable() && !(w.own() && ownWindowListed(uint64(w.id), dashboardNumber.Load(), withDashboard)) {
			continue
		}
		icon, ok := icons[w.pid]
		if !ok {
			icon = appIconPNG(w.pid)
			icons[w.pid] = icon
		}
		out = append(out, WindowInfo{ID: uint64(w.id), Title: w.name(), App: w.owner, Icon: icon, Rect: macRectPixels(l, w.b)})
	}
	return out, nil
}

// WindowState is the window's frame (desktop px); minimized when it isn't on screen (minimised, hidden, another
// Space); ok=false when it's gone.
func WindowState(id uint64) (r image.Rectangle, minimized, ok bool) {
	w, ok := macWindow(id)
	if !ok {
		return image.Rectangle{}, false, false
	}
	if !w.onScreen {
		return image.Rectangle{}, true, true
	}
	l, lok := currentLayout()
	if !lok {
		return image.Rectangle{}, false, true
	}
	return macRectPixels(l, w.b), false, true
}

func WindowTitle(id uint64) string {
	w, _ := macWindow(id)
	return w.name()
}

// IsFrontWindow: the frontmost normal window is id or another window of its app.
func IsFrontWindow(id uint64) bool {
	w, ok := macWindow(id)
	if !ok {
		return false
	}
	for _, f := range cgWindows(winOnScreen|winNoDesktop, 0) {
		if f.layer == 0 && f.alpha > 0 && f.b.W >= winMinSide && f.b.H >= winMinSide {
			return f.id == w.id || f.pid == w.pid
		}
	}
	return false
}

// FocusWindow brings the window's app to the front and raises the window (un-minimising it).
func FocusWindow(id uint64) error {
	w, ok := macWindow(id)
	if !ok {
		return errors.New("the window is gone")
	}
	cocoa.Pool(func() {
		app := cocoa.Send(cocoa.Class("NSRunningApplication"), "runningApplicationWithProcessIdentifier:", w.pid)
		if cocoa.Get[bool](app, "isHidden") {
			cocoa.Send(app, "unhide")
		}
		const ignoringOtherApps = 1 << 1 // NSApplicationActivateIgnoringOtherApps
		cocoa.Send(app, "activateWithOptions:", uint64(ignoringOtherApps))
	})
	if inputAccess() != nil {
		return nil // the app is in front; raising one of its windows needs Accessibility access
	}
	return axWithWindow(w, func(win uintptr) error {
		ax.set(win, axString("AXMinimized"), uintptr(nsBool(false)))
		ax.perform(win, axString("AXRaise"))
		return nil
	})
}

// FitWindow resizes the window's frame to w×h px (in its display's points), kept inside the display's work area;
// restore puts the old frame back.
func FitWindow(id uint64, w, h int) (restore func(), err error) {
	win, ok := macWindow(id)
	if !ok {
		return nil, errors.New("the window is gone")
	}
	if err := inputAccess(); err != nil {
		return nil, err
	}
	ds, err := displays()
	if err != nil {
		return nil, err
	}
	l := layoutOf(ds)
	i := l.display(macPoint{X: win.b.X + win.b.W/2, Y: win.b.Y + win.b.H/2})
	if i < 0 {
		return nil, errors.New("no display found")
	}
	d := l.ds[i]
	area := visibleFrame(ds[i].id)
	if area.W <= 0 || area.H <= 0 {
		area = d.B
	}
	size := cocoa.Size{W: min(float64(w)/d.scaleX(), area.W), H: min(float64(h)/d.scaleY(), area.H)}
	pos := cocoa.Point{X: min(max(win.b.X, area.X), area.X+area.W-size.W), Y: min(max(win.b.Y, area.Y), area.Y+area.H-size.H)}
	old := win.b
	err = axWithWindow(win, func(el uintptr) error {
		if !axSetPoint(el, pos) || !axSetSize(el, size) {
			return errors.New("the app didn't let Orbithread resize its window")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	moved := win
	moved.b = macRect{X: pos.X, Y: pos.Y, W: size.W, H: size.H}
	return func() {
		axWithWindow(moved, func(el uintptr) error {
			axSetSize(el, cocoa.Size{W: old.W, H: old.H})
			axSetPoint(el, cocoa.Point{X: old.X, Y: old.Y})
			return nil
		})
	}, nil
}

// WorkArea is the display's visible frame (without the menu bar and the Dock), desktop px.
func WorkArea(m Monitor) image.Rectangle {
	full := image.Rect(m.X, m.Y, m.X+m.Width, m.Y+m.Height)
	if loadCG() != nil {
		return full
	}
	ds, err := displays()
	if err != nil {
		return full
	}
	d, ok := displayOf(m, ds)
	if !ok {
		return full
	}
	vf := visibleFrame(d.id)
	if vf.W <= 0 || vf.H <= 0 {
		return full
	}
	if r := macRectPixels(layoutOf(ds), vf).Intersect(full); !r.Empty() {
		return r
	}
	return full
}

// visibleFrame is display id's NSScreen visibleFrame in global points (top-left origin); zero when unknown.
func visibleFrame(id uint32) (r macRect) {
	cocoa.Main(func() {
		screens := cocoa.Items(cocoa.Send(cocoa.Class("NSScreen"), "screens"))
		if len(screens) == 0 {
			return
		}
		mainH := cocoa.Get[cocoa.Rect](screens[0], "frame").H // Cocoa's origin: the main screen's bottom-left
		for _, s := range screens {
			n := cocoa.Send(cocoa.Send(s, "deviceDescription"), "objectForKey:", cocoa.String("NSScreenNumber"))
			if n == 0 || cocoa.Get[uint32](n, "unsignedIntValue") != id {
				continue
			}
			vf := cocoa.Get[cocoa.Rect](s, "visibleFrame")
			r = macRect{X: vf.X, Y: mainH - (vf.Y + vf.H), W: vf.W, H: vf.H}
			return
		}
	})
	return r
}

// CursorNow is the pointer's position (desktop px). Its shape isn't read (macOS has no public API for another app's
// cursor): the viewer shows its default pointer.
func CursorNow(prev uintptr) Cursor {
	if loadCG() != nil {
		return Cursor{}
	}
	p, ok := pointerLocation()
	if !ok {
		return Cursor{}
	}
	l, ok := currentLayout()
	if !ok {
		return Cursor{}
	}
	q, ok := l.toPixels(p)
	if !ok {
		return Cursor{}
	}
	return Cursor{X: q.X, Y: q.Y, Visible: true, ID: 1, Shape: "default"}
}

// SetKeyGrab: no keyboard grab on macOS (keys reach the page as usual).
func SetKeyGrab(sink func(KeyStroke), winOnly bool) {}

// SetWindowView: only the bigger window; full screen is the page's (DOM Fullscreen API).
func SetWindowView(v WindowView) bool {
	SetWindowMode(v.Mode != "normal")
	return false
}

// ---- app icons ---------------------------------------------------------------------------------------------------

// appIconPNG is the app's icon as a 32×32 PNG; nil when it has none.
func appIconPNG(pid int32) (png []byte) {
	cocoa.Pool(func() {
		app := cocoa.Send(cocoa.Class("NSRunningApplication"), "runningApplicationWithProcessIdentifier:", pid)
		icon := cocoa.Send(app, "icon")
		if icon == 0 {
			return
		}
		const side = 32
		rep := cocoa.Send(cocoa.Send(cocoa.Class("NSBitmapImageRep"), "alloc"),
			"initWithBitmapDataPlanes:pixelsWide:pixelsHigh:bitsPerSample:samplesPerPixel:hasAlpha:isPlanar:colorSpaceName:bytesPerRow:bitsPerPixel:",
			uintptr(0), int64(side), int64(side), int64(8), int64(4), true, false, cocoa.String("NSDeviceRGBColorSpace"), int64(0), int64(0))
		if rep == 0 {
			return
		}
		defer cocoa.Release(rep)
		gc := cocoa.Send(cocoa.Class("NSGraphicsContext"), "graphicsContextWithBitmapImageRep:", rep)
		if gc == 0 {
			return
		}
		ctx := cocoa.Class("NSGraphicsContext")
		cocoa.Send(ctx, "saveGraphicsState")
		cocoa.Send(ctx, "setCurrentContext:", gc)
		const sourceOver = 2 // NSCompositingOperationSourceOver
		cocoa.Send(icon, "drawInRect:fromRect:operation:fraction:", cocoa.Rect{W: side, H: side}, cocoa.Rect{}, uint64(sourceOver), float64(1))
		cocoa.Send(ctx, "restoreGraphicsState")
		const fileTypePNG = 4 // NSBitmapImageFileTypePNG
		png = cocoa.Bytes(cocoa.Send(rep, "representationUsingType:properties:", uint64(fileTypePNG), cocoa.Send(cocoa.Class("NSDictionary"), "dictionary")))
	})
	return png
}

// ---- Accessibility (raise, move, resize another app's window) ----------------------------------------------------

var ax struct {
	once    sync.Once
	ok      bool
	app     func(pid int32) uintptr                              // AXUIElementCreateApplication
	copy    func(el, attr uintptr, out *uintptr) int32           // AXUIElementCopyAttributeValue
	set     func(el, attr, val uintptr) int32                    // AXUIElementSetAttributeValue
	perform func(el, action uintptr) int32                       // AXUIElementPerformAction
	value   func(typ uint32, p unsafe.Pointer) uintptr           // AXValueCreate
	get     func(val uintptr, typ uint32, p unsafe.Pointer) bool // AXValueGetValue
	release func(obj uintptr)                                    // CFRelease
}

const (
	axCGPoint = 1 // kAXValueTypeCGPoint
	axCGSize  = 2 // kAXValueTypeCGSize
	axTol     = 4 // points: an Accessibility window matches a window server one this closely
)

func loadAX() bool {
	ax.once.Do(func() {
		const as = "ApplicationServices"
		ax.ok = cocoa.Func(&ax.app, as, "AXUIElementCreateApplication") &&
			cocoa.Func(&ax.copy, as, "AXUIElementCopyAttributeValue") &&
			cocoa.Func(&ax.set, as, "AXUIElementSetAttributeValue") &&
			cocoa.Func(&ax.perform, as, "AXUIElementPerformAction") &&
			cocoa.Func(&ax.value, as, "AXValueCreate") &&
			cocoa.Func(&ax.get, as, "AXValueGetValue") &&
			cocoa.Func(&ax.release, "CoreFoundation", "CFRelease")
	})
	return ax.ok
}

// axString is an Accessibility attribute or action name (a CFString; autoreleased).
func axString(s string) uintptr { return uintptr(cocoa.String(s)) }

func axSetPoint(el uintptr, p cocoa.Point) bool {
	v := ax.value(axCGPoint, unsafe.Pointer(&p))
	if v == 0 {
		return false
	}
	defer ax.release(v)
	return ax.set(el, axString("AXPosition"), v) == 0
}

func axSetSize(el uintptr, s cocoa.Size) bool {
	v := ax.value(axCGSize, unsafe.Pointer(&s))
	if v == 0 {
		return false
	}
	defer ax.release(v)
	return ax.set(el, axString("AXSize"), v) == 0
}

// axFrame reads an Accessibility window's frame (global points).
func axFrame(el uintptr) (macRect, bool) {
	var pv, sv uintptr
	if ax.copy(el, axString("AXPosition"), &pv) != 0 || pv == 0 {
		return macRect{}, false
	}
	defer ax.release(pv)
	if ax.copy(el, axString("AXSize"), &sv) != 0 || sv == 0 {
		return macRect{}, false
	}
	defer ax.release(sv)
	var p cocoa.Point
	var s cocoa.Size
	if !ax.get(pv, axCGPoint, unsafe.Pointer(&p)) || !ax.get(sv, axCGSize, unsafe.Pointer(&s)) {
		return macRect{}, false
	}
	return macRect{X: p.X, Y: p.Y, W: s.W, H: s.H}, true
}

// axWithWindow finds w among its app's Accessibility windows (same frame, else same title) and runs f with it.
func axWithWindow(w macWin, f func(el uintptr) error) error {
	if !loadAX() {
		return ErrUnsupported
	}
	var err error
	cocoa.Pool(func() {
		app := ax.app(w.pid)
		if app == 0 {
			err = errors.New("the window's app can't be reached")
			return
		}
		defer ax.release(app)
		var list uintptr
		if ax.copy(app, axString("AXWindows"), &list) != 0 || list == 0 {
			err = errors.New("the window's app lists no windows")
			return
		}
		defer ax.release(list)
		var byTitle uintptr
		near := func(a, b float64) bool { return math.Abs(a-b) <= axTol }
		for _, el := range cocoa.Items(ID(list)) {
			if r, ok := axFrame(uintptr(el)); ok && near(r.X, w.b.X) && near(r.Y, w.b.Y) && near(r.W, w.b.W) && near(r.H, w.b.H) {
				err = f(uintptr(el))
				return
			}
			var t uintptr
			if byTitle == 0 && w.title != "" && ax.copy(uintptr(el), axString("AXTitle"), &t) == 0 && t != 0 {
				if strings.EqualFold(cocoa.GoString(ID(t)), w.title) {
					byTitle = uintptr(el)
				}
				ax.release(t)
			}
		}
		if byTitle != 0 {
			err = f(byTitle)
			return
		}
		err = errors.New("the window wasn't found through Accessibility")
	})
	return err
}
