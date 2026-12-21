// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// thumbCache is the last card picture drawn (the window's thread).
var thumbCache struct {
	src  string
	w, h int
	px   []uint32
}

// mediaThumb draws card c's picture in place of its icon at (x, y), h high; false: it has none that can be read.
// It returns the picture's right edge.
func mediaThumb(px []uint32, c IslandCard, x, y, h int32) (right int32, ok bool) {
	if c.Thumb == "" {
		return 0, false
	}
	w := thumbW(h)
	t := &thumbCache
	if t.src != c.Thumb || t.w != int(w) || t.h != int(h) {
		t.src, t.w, t.h, t.px = c.Thumb, int(w), int(h), coverPixels(decodeArt(c.Thumb), int(w), int(h))
	}
	if t.px == nil {
		return 0, false
	}
	mw.blitPic(px, t.px, t.w, t.h, x, y, float64(pxAt(6, mw.dpi)))
	return x + w, true
}
