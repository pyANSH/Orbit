// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sync"
	"time"

	"orbit/internal/cocoa"
)

// Moving this Mac's own displays (System Settings → Displays → Arrange, done from Orbit's arrangement so the whole
// picture is dragged in one place): CGConfigureDisplayOrigin in one display configuration, kept for good. macOS
// keeps the main display at 0, 0 and pulls a display that touches nothing against the others.

var arrange struct {
	once     sync.Once
	ok       bool
	begin    func(cfg *uintptr) int32
	origin   func(cfg uintptr, display uint32, x, y int32) int32
	complete func(cfg uintptr, option int32) int32
	cancel   func(cfg uintptr) int32
}

const configurePermanently = 2 // kCGConfigurePermanently

func loadArrange() bool {
	arrange.once.Do(func() {
		if loadCG() != nil {
			return
		}
		const g = "CoreGraphics"
		arrange.ok = cocoa.Func(&arrange.begin, g, "CGBeginDisplayConfiguration") &&
			cocoa.Func(&arrange.origin, g, "CGConfigureDisplayOrigin") &&
			cocoa.Func(&arrange.complete, g, "CGCompleteDisplayConfiguration") &&
			cocoa.Func(&arrange.cancel, g, "CGCancelDisplayConfiguration")
	})
	return arrange.ok
}

// CanArrangeMonitors reports whether ArrangeMonitors works here.
func CanArrangeMonitors() bool { return loadArrange() }

// ArrangeMonitors moves this Mac's displays: at gives, by Monitor.Index, the new top left of each one that moves,
// in the pixel desktop Monitors() describes (the others stay where they are in it). The main display stays the
// main display; when it is the one that "moved", every other display moves the other way instead.
func ArrangeMonitors(at map[int]image.Point) error {
	if !loadArrange() {
		return ErrUnsupported
	}
	ds, err := displays()
	if err != nil {
		return err
	}
	if len(ds) < 2 {
		return errors.New("there is only one display")
	}
	l := layoutOf(ds)
	px := append([]image.Point(nil), l.o...)
	for i, p := range at {
		if i < 0 || i >= len(px) {
			return fmt.Errorf("no display %d", i)
		}
		px[i] = p
	}
	pts := macPointOrigins(l.ds, px)
	var cfg uintptr
	if e := arrange.begin(&cfg); e != 0 || cfg == 0 {
		return fmt.Errorf("macOS wouldn't start moving the displays (error %d)", e)
	}
	for i := 1; i < len(ds); i++ {
		x, y := int32(math.Round(pts[i].X-pts[0].X)), int32(math.Round(pts[i].Y-pts[0].Y))
		if e := arrange.origin(cfg, ds[i].id, x, y); e != 0 {
			arrange.cancel(cfg)
			return fmt.Errorf("macOS wouldn't move a display (error %d)", e)
		}
	}
	if e := arrange.complete(cfg, configurePermanently); e != 0 {
		return fmt.Errorf("macOS wouldn't keep the new arrangement (error %d)", e)
	}
	shareLay.Lock()
	shareLay.at = time.Time{} // read the displays again at once
	shareLay.Unlock()
	return nil
}
