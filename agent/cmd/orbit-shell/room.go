// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
)

// core.RestClear on a real desktop: the whole style while no window is where it stands, its handle while one is.

const backWithin = 2 * time.Second // after the window has gone

var errUntested = errors.New("not tested")

// stands says whether the style shows what it has to at rest, covered by a window or not.
func (w *worker) stands(covered bool) bool {
	_, ui, f := w.seen.now()
	return !ui.In() && wrongForm(f, core.RestClear, covered) == ""
}

// room looks at the style without a window in its strip, with one of the tool's own, and after that has gone. free and covered (each may be nil)
// are done at the first two. area is the shell's part of the screen. An error that is errUntested says nothing about the shell.
func (w *worker) room(area rect, free, covered func() error) (back time.Duration, err error) {
	strip := func() rect {
		sc, _, f := w.seen.now()
		return stripOf(f.Place, sc.Scale, area)
	}
	isnt := func(when string, covered bool) error {
		_, ui, f := w.seen.now()
		if pointerOn() {
			return fmt.Errorf("%w: the user's pointer is on the shell, it stays for it", errUntested)
		}
		return fmt.Errorf("%s: %s, called in %v", when, wrongForm(f, core.RestClear, covered), ui.In())
	}
	var class string
	if !eventually(func() bool { class = inTheWay(strip()); return class == "" }) {
		return 0, fmt.Errorf("%w: another program's window (%s) is where the style stands", errUntested, class)
	}
	if !eventually(func() bool { return w.stands(false) }) {
		return 0, isnt("without a window where it stands it isn't all there", false)
	}
	if free != nil {
		if err := free(); err != nil {
			return 0, err
		}
	}
	h, end := appWindow(overStrip(strip(), area))
	defer end()
	if !inFront(h) { // the shell hears of the window in front
		return 0, fmt.Errorf("%w: Windows didn't let the window over its place come to the front", errUntested)
	}
	if !eventually(func() bool { return w.stands(true) }) {
		return 0, isnt("under a window it isn't the handle alone", true)
	}
	if covered != nil {
		if err := covered(); err != nil {
			return 0, err
		}
	}
	end()
	from := time.Now()
	if !eventuallyIn(backWithin, func() bool { return w.stands(false) }) {
		if class := inTheWay(strip()); class != "" {
			return 0, fmt.Errorf("%w: another program's window (%s) came where the style stands", errUntested, class)
		}
		return 0, isnt(fmt.Sprintf("%v after the window has gone it isn't all there", backWithin), false)
	}
	return time.Since(from), nil
}

var wayList struct {
	sync.Mutex
	place rect
	class string
}

// notInTheWay are the desktop's own windows and the shell's.
var notInTheWay = []string{glassClass, "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd"}

var enumWay = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(h, _ uintptr) uintptr {
		on, _, _ := procIsVisible.Call(h)
		small, _, _ := procIsIconic.Call(h)
		ex, _, _ := procWindowLong.Call(h, extendedStyle)
		const tool, through, noActivate = 0x80, 0x20, 0x08000000
		if on == 0 || small != 0 || ex&(tool|through|noActivate) != 0 {
			return 1
		}
		var cloaked uint32 // on another desktop, or a sleeping app
		if procDwmAttribute.Call(h, 14, uintptr(unsafe.Pointer(&cloaked)), 4); cloaked != 0 {
			return 1
		}
		var name [64]uint16
		n, _, _ := procClassName.Call(h, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
		class := windows.UTF16ToString(name[:n])
		var r rect // as it is seen, without the border around it that nobody sees
		if hr, _, _ := procDwmAttribute.Call(h, 9, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); int32(hr) < 0 {
			procWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
		}
		if r.r <= r.l || r.b <= r.t || slices.Contains(notInTheWay, class) || !r.meets(wayList.place) {
			return 1
		}
		wayList.class = class
		return 0
	})
})

// inTheWay is the class of a window that lies over a place, by the shell's own rule (render's covers), "" without one.
func inTheWay(place rect) string {
	wayList.Lock()
	defer wayList.Unlock()
	wayList.place, wayList.class = place, ""
	windows.EnumWindows(enumWay(), nil)
	return wayList.class
}
