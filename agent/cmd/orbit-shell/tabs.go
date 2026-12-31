// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"fmt"
	"image"
	"math"
	"slices"
	"time"

	"orbit/internal/glass/core"
)

// Style B's three tabs on the screen: whether they are drawn where their frame wants them, up to the screen's first row, with nothing
// between them.

// Over the light desktop a tab is much darker than its shadow, over the black one its shadow can't be seen and all else can.
const (
	tabLight = 200 // brightness of the desktop, of 255
	tabDark  = 0
	tabShade = 80 // so much darker than the light one is a tab; its shadow is at most 70
	tabFaint = 6  // so much on the black one is something drawn
	tabSlack = 2  // px that an edge may be off
	tabBelow = 8  // rows under the tabs that are looked at too
)

// tabNames are style B's parts from left to right.
var tabNames = []string{"bar", "island", "tray"}

// topShot is the top of the screen over a desktop of one grey: at rest, and with the tabs in.
type topShot struct {
	back        float64
	before, now *image.RGBA
}

func bright(img *image.RGBA, x, y int) float64 {
	i := img.PixOffset(img.Rect.Min.X+x, img.Rect.Min.Y+y)
	return (float64(img.Pix[i]) + float64(img.Pix[i+1]) + float64(img.Pix[i+2])) / 3
}

// tabsWrong says what of the tabs isn't as wanted (px of the picture, one rectangle for each, from left to right), and from where to where
// each is drawn.
func tabsWrong(light, dark topShot, want []rect) (wrong []string, drawn string) {
	bad := func(format string, a ...any) { wrong = append(wrong, fmt.Sprintf(format, a...)) }
	wide, high := light.now.Rect.Dx(), light.now.Rect.Dy()
	if size := light.now.Rect.Size(); size != light.before.Rect.Size() || size != dark.now.Rect.Size() || size != dark.before.Rect.Size() {
		return []string{"the pictures are of different sizes"}, ""
	}
	for i, r := range want {
		if r.t != 0 || r.l < 0 || int(r.r) > wide || int(r.b)+tabBelow > high || r.r <= r.l || r.b <= r.t || i > 0 && r.l <= want[i-1].r {
			return []string{fmt.Sprintf("the frame wants tab %d at %v", i+1, r)}, ""
		}
	}
	// The colour that differs most counts: an app's yellow icon is as bright as the desktop.
	tab := func(x, y int) bool {
		i := light.now.PixOffset(light.now.Rect.Min.X+x, light.now.Rect.Min.Y+y)
		for _, c := range light.now.Pix[i : i+3] {
			if math.Abs(float64(c)-light.back) >= tabShade {
				return true
			}
		}
		return false
	}
	// row is from where to where a tab reaches in a row, and in how many points of its own width.
	row := func(r rect, y int) (first, last, n int) {
		first, last = -1, -1
		for x := max(0, int(r.l)-tabBelow); x < min(wide, int(r.r)+tabBelow); x++ {
			if tab(x, y) {
				if first < 0 {
					first = x
				}
				last = x
				if x >= int(r.l) && x < int(r.r) {
					n++
				}
			}
		}
		return first, last, n
	}
	off := func(a, b int) bool { return a-b > tabSlack || b-a > tabSlack }
	for i, r := range want {
		name := fmt.Sprintf("tab %d", i+1)
		// Nothing but the tab itself is in its first row, and its corners there are square.
		full := func(y int) bool {
			first, last, n := row(r, y)
			return !off(first, int(r.l)) && !off(last, int(r.r)-1) && n >= int(r.r-r.l)-2*tabSlack
		}
		if !full(0) {
			first, last, n := row(r, 0)
			top := 1
			for top < int(r.b) && !full(top) {
				top++
			}
			if top < int(r.b) {
				bad("%s: %d rows of the desktop are over it, or its corners there are round", name, top)
			} else {
				bad("%s: in the screen's first row it is drawn from %d to %d, %d points, wanted %d to %d", name, first, last, n, r.l, r.r)
			}
		}
		first, last, n := row(r, int(r.b)/2)
		drawn += fmt.Sprintf("%d to %d (wanted %d to %d), ", first, last+1, r.l, r.r)
		if off(first, int(r.l)) || off(last, int(r.r)-1) || n < int(r.r-r.l)/2 { // letters and icons are in this row
			bad("%s is drawn from %d to %d, wanted %d to %d", name, first, last+1, r.l, r.r)
		}
		// Not in one column: the white mark of an app in use is down there.
		_, _, lowest := row(r, int(r.b)-1-tabSlack)
		if _, _, under := row(r, int(r.b)+tabSlack); lowest < int(r.r-r.l)/2 || under > 2*tabSlack {
			bad("%s isn't %d high", name, r.b)
		}
	}
	between := func(x int) bool {
		return !slices.ContainsFunc(want, func(r rect) bool { return x >= int(r.l)-tabSlack && x < int(r.r)+tabSlack })
	}
	for _, s := range []struct {
		topShot
		over float64
		on   string
	}{{light, tabShade, "light"}, {dark, tabFaint, "black"}} {
		n, at := 0, image.Point{}
		for y := range high {
			for x := range wide {
				is := bright(s.now, x, y)
				if between(x) && math.Abs(is-s.back) >= s.over && math.Abs(is-bright(s.before, x, y)) >= s.over { // else it was there before: another program's
					if n++; n == 1 {
						at = image.Pt(x, y)
					}
				}
			}
		}
		if n > 0 {
			bad("%d points are drawn between the tabs over the %s desktop, the first at %v", n, s.on, at)
		}
	}
	return wrong, drawn
}

// grey is a picture of one grey.
func grey(w, h int, v uint32) []uint32 {
	px := make([]uint32, w*h)
	for i := range px {
		px[i] = v<<16 | v<<8 | v
	}
	return px
}

// tabs looks at style B's tabs on the screen, over a light and over a black desktop.
func (w *worker) tabs(r *styleResult, bad func(string, ...any)) {
	if !visible() {
		r.Untested = append(r.Untested, "the edges of the tabs: the PC is locked or the display is off")
		return
	}
	mon, _ := primary()
	var want []rect
	over := func(back uint32) (s topShot, ok bool) {
		_, end := backdrop(grey(int(mon.r-mon.l), int(mon.b-mon.t), back), false)
		defer end()
		s.back = float64(back)
		eventually(func() bool { return !w.ui().In() })
		time.Sleep(500 * time.Millisecond)
		sc, _, _ := w.seen.now()
		px := func(v float64) int32 { return int32(math.Round(v * sc.Scale)) }
		strip := rect{mon.l, mon.t, mon.r, mon.t + px(40) + tabBelow}
		s.before = grabRect(strip)
		pressHotkey() // it stays 3 s without a pointer
		if !eventually(func() bool { return w.ui().In() }) {
			bad("the hotkey doesn't bring the tabs")
			return s, false
		}
		time.Sleep(700 * time.Millisecond)
		_, _, f := w.seen.now()
		s.now = grabRect(strip)
		want = nil
		for _, name := range tabNames {
			if i := slices.IndexFunc(f.Surfaces, func(s core.Surface) bool { return s.ID == name }); i < 0 {
				bad("there is no tab %q", name)
				return s, false
			} else {
				at := f.Surfaces[i].R
				want = append(want, rect{px(at.X), px(at.Y), px(at.X) + px(at.W), px(at.Y) + px(at.H)})
			}
		}
		return s, true
	}
	light, ok := over(tabLight)
	if !ok {
		return
	}
	dark, ok := over(tabDark)
	if !ok {
		return
	}
	wrong, drawn := tabsWrong(light, dark, want)
	r.Bar = drawn
	for _, x := range wrong {
		bad("%s", x)
	}
	eventually(func() bool { return !w.ui().In() })
}
