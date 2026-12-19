// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"fmt"
	"sync/atomic"
	"time"

	"orbit/internal/cocoa"
)

// The brightness bar (see brightbar.go) on a Mac: a non-activating floating NSPanel on every Space, also over
// full-screen apps, that lets every click through.

var brightBarMac struct { // the views: main thread only
	gen   atomic.Int64 // counts the shows: only the last one's timer hides the bar
	panel ID
	fill  ID
	label ID
}

// ShowBright shows the bar on the screen res came from, at its level.
func ShowBright(res BrightResult) {
	if res.at == 0 {
		return
	}
	id, level := uint32(res.at), min(max(res.Level, 0), 1)
	gen := brightBarMac.gen.Add(1)
	cocoa.Async(func() {
		defer cocoa.Recover("brightness bar")
		showBrightBar(id, level)
	})
	time.AfterFunc(brightBarShown, func() {
		if brightBarMac.gen.Load() != gen {
			return
		}
		cocoa.Async(func() {
			defer cocoa.Recover("brightness bar")
			if brightBarMac.panel != 0 && brightBarMac.gen.Load() == gen {
				cocoa.Send(cocoa.Send(brightBarMac.panel, "animator"), "setAlphaValue:", float64(0))
			}
		})
	})
	time.AfterFunc(brightBarShown+time.Second, func() {
		if brightBarMac.gen.Load() != gen {
			return
		}
		cocoa.Async(func() {
			defer cocoa.Recover("brightness bar")
			if brightBarMac.panel != 0 && brightBarMac.gen.Load() == gen {
				cocoa.Send(brightBarMac.panel, "orderOut:", ID(0))
			}
		})
	})
}

func showBrightBar(id uint32, level float64) {
	var screen ID
	key := cocoa.String("NSScreenNumber")
	for _, s := range cocoa.Items(cocoa.Send(cocoa.Class("NSScreen"), "screens")) {
		n := cocoa.Get[uint64](cocoa.Send(cocoa.Send(s, "deviceDescription"), "objectForKey:", key), "unsignedLongLongValue")
		if uint32(n) == id {
			screen = s
		}
	}
	if screen == 0 || (brightBarMac.panel == 0 && !makeBrightBar()) {
		return
	}
	const w, h = float64(brightBarW), float64(brightBarH)
	x0, x1 := float64(brightBarTrack0), w-float64(brightBarTrack1)
	th := float64(brightBarThick)
	cocoa.Send(brightBarMac.fill, "setFrame:", cocoa.Rect{X: x0, Y: (h - th) / 2, W: max((x1-x0)*level, th), H: th})
	cocoa.Send(brightBarMac.fill, "setHidden:", level <= 0)
	cocoa.Send(brightBarMac.label, "setStringValue:", cocoa.String(fmt.Sprintf("%d%%", brightBarPercent(level))))
	vf := cocoa.Get[cocoa.Rect](screen, "visibleFrame") // above the Dock, when this screen has it
	cocoa.Send(brightBarMac.panel, "setFrame:display:", cocoa.Rect{X: vf.X + (vf.W-w)/2, Y: vf.Y + brightBarUp, W: w, H: h}, true)
	cocoa.Send(brightBarMac.panel, "setAlphaValue:", float64(1))
	cocoa.Send(brightBarMac.panel, "orderFrontRegardless") // shown without activating Orbit
}

// makeBrightBar builds the panel once (kept for the life of the process).
func makeBrightBar() bool {
	cocoa.Load("AppKit")
	const (
		borderless, nonActivating = 0, 1 << 7
		statusLevel               = 25             // NSStatusWindowLevel: above full-screen apps' windows
		allSpaces, stationary     = 1 << 0, 1 << 4 // NSWindowCollectionBehavior…
		ignoresCycle, fullAux     = 1 << 6, 1 << 8 //
		buffered                  = 2              // NSBackingStoreBuffered
		alignRight                = 1              // NSTextAlignmentRight
		fontMedium                = 0.23           // NSFontWeightMedium
		scaleDown                 = 3              // NSImageScaleProportionallyUpOrDown
	)
	const w, h = float64(brightBarW), float64(brightBarH)
	p := cocoa.Send(cocoa.Send(cocoa.Class("NSPanel"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
		cocoa.Rect{W: w, H: h}, uint64(borderless|nonActivating), uint64(buffered), false)
	if p == 0 {
		return false
	}
	cocoa.Send(p, "setReleasedWhenClosed:", false)
	cocoa.Send(p, "setFloatingPanel:", true)
	cocoa.Send(p, "setHidesOnDeactivate:", false) // panels hide when their app deactivates by default
	cocoa.Send(p, "setLevel:", int64(statusLevel))
	cocoa.Send(p, "setCollectionBehavior:", uint64(allSpaces|stationary|ignoresCycle|fullAux))
	cocoa.Send(p, "setIgnoresMouseEvents:", true)
	cocoa.Send(p, "setOpaque:", false)
	cocoa.Send(p, "setHasShadow:", true)
	cocoa.Send(p, "setBackgroundColor:", cocoa.Send(cocoa.Class("NSColor"), "clearColor"))

	content := cocoa.Send(p, "contentView")
	cocoa.Send(content, "setWantsLayer:", true)
	if layer := cocoa.Send(content, "layer"); layer != 0 {
		cocoa.Send(layer, "setBackgroundColor:", cocoa.Get[uintptr](brightBarColor(brightBarBG), "CGColor"))
		cocoa.Send(layer, "setCornerRadius:", h/2)
	}

	// The sun: the system's symbol (macOS 11 on; without it the bar says enough).
	const sun = float64(brightBarSun)
	if img := cocoa.Send(cocoa.Class("NSImage"), "imageWithSystemSymbolName:accessibilityDescription:", cocoa.String("sun.max.fill"), ID(0)); img != 0 {
		iv := cocoa.Send(cocoa.Class("NSImageView"), "imageViewWithImage:", img)
		cocoa.Send(iv, "setImageScaling:", uint64(scaleDown))
		cocoa.Send(iv, "setContentTintColor:", brightBarColor(brightBarFG))
		cocoa.Send(iv, "setFrame:", cocoa.Rect{X: float64(brightBarSunX) - sun/2, Y: (h - sun) / 2, W: sun, H: sun})
		cocoa.Send(content, "addSubview:", iv)
	}

	x0, x1 := float64(brightBarTrack0), w-float64(brightBarTrack1)
	th := float64(brightBarThick)
	bar := func(c uint32) ID {
		v := cocoa.Send(cocoa.Send(cocoa.Class("NSView"), "alloc"), "initWithFrame:", cocoa.Rect{X: x0, Y: (h - th) / 2, W: x1 - x0, H: th})
		cocoa.Send(v, "setWantsLayer:", true)
		if l := cocoa.Send(v, "layer"); l != 0 {
			cocoa.Send(l, "setBackgroundColor:", cocoa.Get[uintptr](brightBarColor(c), "CGColor"))
			cocoa.Send(l, "setCornerRadius:", th/2)
		}
		cocoa.Send(content, "addSubview:", v)
		return v
	}
	bar(brightBarTrack)
	fill := bar(brightBarFG)

	label := cocoa.Send(cocoa.Class("NSTextField"), "labelWithString:", cocoa.String("100%"))
	cocoa.Send(label, "setTextColor:", brightBarColor(brightBarFG))
	cocoa.Send(label, "setFont:", cocoa.Send(cocoa.Class("NSFont"), "monospacedDigitSystemFontOfSize:weight:", float64(13), float64(fontMedium)))
	cocoa.Send(label, "setAlignment:", uint64(alignRight))
	lh := cocoa.Get[cocoa.Size](label, "fittingSize").H
	cocoa.Send(label, "setFrame:", cocoa.Rect{X: x1 + 4, Y: (h - lh) / 2, W: float64(brightBarTrack1) - 4 - float64(brightBarPad), H: lh})
	cocoa.Send(content, "addSubview:", label)

	brightBarMac.panel, brightBarMac.fill, brightBarMac.label = p, fill, label
	return true
}

func brightBarColor(c uint32) ID { return cocoa.RGB(uint8(c>>16), uint8(c>>8), uint8(c)) }

// ShowVolume: a Mac shows no volume bar for its sound played elsewhere (the Mac's own keys draw macOS's).
func ShowVolume(level float64, muted bool) {}
