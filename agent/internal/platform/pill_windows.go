// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"math"
	"unsafe"
)

// The pill engine shared by the call island (callpopup_windows.go) and the media island (mediaisland_windows.go):
// a top-down 32-bit DIB that the pill is drawn into with anti-aliased shapes (signed distance per pixel) plus GDI
// text, and whose per-pixel alpha is the pill's coverage (GDI leaves alpha 0, so the shape records it in mask).
// The frame goes to a layered window with UpdateLayeredWindow (premultiplied BGRA). No WebView, no GPU.

type pillCanvas struct {
	mem, bmp uintptr
	oldBmp   uintptr
	bits     unsafe.Pointer
	mask     []uint8 // pill coverage (alpha) of the frame being drawn
	bw, bh   int32
}

// ensure (re)creates the back buffer at w×h.
func (c *pillCanvas) ensure(w, h int32) bool {
	if c.bmp != 0 && c.bw == w && c.bh == h {
		return true
	}
	if c.mem == 0 {
		c.mem, _, _ = procCreateCompatibleDC.Call(0)
		if c.mem == 0 {
			return false
		}
		c.oldBmp = 0
	}
	if c.bmp != 0 {
		procSelectObject.Call(c.mem, c.oldBmp)
		procDeleteObject.Call(c.bmp)
		c.bmp = 0
	}
	bi := bitmapInfoHeader{Width: w, Height: -h, Planes: 1, BitCount: 32} // top-down BGRA
	bi.Size = uint32(unsafe.Sizeof(bi))
	c.bmp, _, _ = procCreateDIBSection.Call(c.mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&c.bits)), 0, 0)
	if c.bmp == 0 || c.bits == nil {
		c.bmp, c.bits = 0, nil
		return false
	}
	c.oldBmp, _, _ = procSelectObject.Call(c.mem, c.bmp)
	c.bw, c.bh = w, h
	c.mask = make([]uint8, int(w)*int(h))
	return true
}

// free releases the back buffer (window thread, after the window is gone).
func (c *pillCanvas) free() {
	if c.mem != 0 {
		procSelectObject.Call(c.mem, c.oldBmp)
		procDeleteDC.Call(c.mem)
		c.mem = 0
	}
	if c.bmp != 0 {
		procDeleteObject.Call(c.bmp)
		c.bmp, c.bits, c.bw, c.bh = 0, nil, 0, 0
	}
	c.mask = nil
}

// begin starts a frame: the cleared pixels (0x00RRGGBB) and coverage.
func (c *pillCanvas) begin() []uint32 {
	procGdiFlush.Call()
	px := unsafe.Slice((*uint32)(c.bits), int(c.bw)*int(c.bh))
	clear(px)
	clear(c.mask)
	return px
}

// fillRound blends an anti-aliased rounded rectangle (radius rad, device px; a circle when rad is half the size).
// shape: also record its coverage as the window's alpha (the pill itself; things drawn on it pass false).
func (c *pillCanvas) fillRound(px []uint32, r rect, rad float64, col uint32, shape bool) {
	c.fillRoundShade(px, r, rad, nil, col, shape)
}

// fillRoundShade is fillRound with a colour per pixel: shade(x, y) (nil: col everywhere) — a gradient.
func (c *pillCanvas) fillRoundShade(px []uint32, r rect, rad float64, shade func(x, y int32) uint32, col uint32, shape bool) {
	cx, cy := float64(r.Left+r.Right)/2, float64(r.Top+r.Bottom)/2
	hw, hh := float64(r.Right-r.Left)/2, float64(r.Bottom-r.Top)/2
	rad = min(rad, hw, hh)
	for y := max(r.Top, 0); y < min(r.Bottom, c.bh); y++ {
		for x := max(r.Left, 0); x < min(r.Right, c.bw); x++ {
			qx, qy := math.Abs(float64(x)+0.5-cx)-(hw-rad), math.Abs(float64(y)+0.5-cy)-(hh-rad)
			d := math.Hypot(max(qx, 0), max(qy, 0)) + min(max(qx, qy), 0) - rad
			a := min(max(0.5-d, 0), 1)
			if a <= 0 {
				continue
			}
			i := y*c.bw + x
			if shade != nil {
				col = shade(x, y)
			}
			if shape {
				c.mask[i] = max(c.mask[i], uint8(a*255+0.5))
				if px[i]>>24 == 0 && c.mask[i] < 255 { // the first layer at an edge: no colour below to blend with
					px[i] = col
					continue
				}
			}
			if a >= 1 {
				px[i] = col
			} else {
				px[i] = mix(px[i]&0xFFFFFF, col, a)
			}
		}
	}
}

// fillBar blends an anti-aliased horizontal capsule from x0 to x1 (sub-pixel ends, round caps) th px thick around
// the row cy: a progress line that moves smoothly.
func (c *pillCanvas) fillBar(px []uint32, x0, x1, cy, th float64, col uint32) {
	r := th / 2
	if x1-x0 < th {
		x1 = x0 + th
	}
	for y := max(int32(cy-r-1), 0); y < min(int32(cy+r+2), c.bh); y++ {
		for x := max(int32(x0-1), 0); x < min(int32(x1+2), c.bw); x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			d := math.Hypot(fx-min(max(fx, x0+r), x1-r), fy-cy) - r
			if a := min(max(0.5-d, 0), 1); a > 0 {
				i := y*c.bw + x
				px[i] = mix(px[i]&0xFFFFFF, col, a)
			}
		}
	}
}

// shadowInto puts the finished frame (premultiplied, finish) over a soft drop shadow into out, m px larger on
// every side: the shadow is the pill's rounded rect (radius rad) dy px lower, blurred by sigma, at most strength
// opaque. Pixels the shadow barely reaches stay fully clear (they would catch the mouse).
func (c *pillCanvas) shadowInto(out *pillCanvas, m int32, rad, dy, sigma, strength float64) bool {
	if !out.ensure(c.bw+2*m, c.bh+2*m) {
		return false
	}
	procGdiFlush.Call()
	dst := unsafe.Slice((*uint32)(out.bits), int(out.bw)*int(out.bh))
	src := unsafe.Slice((*uint32)(c.bits), int(c.bw)*int(c.bh))
	cx, cy := float64(out.bw)/2, float64(out.bh)/2+dy
	hw, hh := float64(c.bw)/2, float64(c.bh)/2
	rad = min(rad, hw, hh)
	for y := range out.bh {
		for x := range out.bw {
			var p uint32
			sx, sy := x-m, y-m
			if sx >= 0 && sy >= 0 && sx < c.bw && sy < c.bh {
				p = src[sy*c.bw+sx]
			}
			if p>>24 == 0xFF || strength <= 0 {
				dst[y*out.bw+x] = p
				continue
			}
			qx, qy := math.Abs(float64(x)+0.5-cx)-(hw-rad), math.Abs(float64(y)+0.5-cy)-(hh-rad)
			d := math.Hypot(max(qx, 0), max(qy, 0)) + min(max(qx, qy), 0) - rad
			a := strength
			if d > 0 {
				a *= math.Exp(-d * d / (2 * sigma * sigma))
			}
			if a < 5.0/255 {
				a = 0
			}
			pa := float64(p >> 24)
			sa := uint32(a*(255-pa) + 0.5) // the shadow (premultiplied black) under the pill's own alpha
			dst[y*out.bw+x] = (p>>24+sa)<<24 | p&0xFFFFFF
		}
	}
	return true
}

// strokeArc blends an anti-aliased ring of radius rad and width wd around (cx, cy), from angle a0 over span
// (radians, clockwise from 12 o'clock); a full ring when span ≥ 2π.
func (c *pillCanvas) strokeArc(px []uint32, cx, cy, rad, wd, a0, span float64, col uint32, alpha float64) {
	r0, r1 := int32(cx-rad-wd), int32(cx+rad+wd+1)
	t0, t1 := int32(cy-rad-wd), int32(cy+rad+wd+1)
	for y := max(t0, 0); y < min(t1, c.bh); y++ {
		for x := max(r0, 0); x < min(r1, c.bw); x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := math.Abs(math.Hypot(dx, dy)-rad) - wd/2
			a := min(max(0.5-d, 0), 1) * alpha
			if a <= 0 {
				continue
			}
			if span < 2*math.Pi {
				ang := math.Mod(math.Atan2(dx, -dy)-a0+4*math.Pi, 2*math.Pi)
				if ang > span {
					continue
				}
				a *= 0.35 + 0.65*ang/span // the head of the sweep is brightest
			}
			i := y*c.bw + x
			px[i] = mix(px[i]&0xFFFFFF, col, a)
		}
	}
}

// fillArc blends a solid anti-aliased arc of radius rad and width wd around (cx, cy) with round caps, from angle a0
// over span (radians, clockwise from 12 o'clock); a full ring when span ≥ 2π. The battery ring's arcs.
func (c *pillCanvas) fillArc(px []uint32, cx, cy, rad, wd, a0, span float64, col uint32) {
	full := span >= 2*math.Pi
	hw := wd / 2
	p0x, p0y := cx+rad*math.Sin(a0), cy-rad*math.Cos(a0)
	p1x, p1y := cx+rad*math.Sin(a0+span), cy-rad*math.Cos(a0+span)
	for y := max(int32(cy-rad-wd-1), 0); y < min(int32(cy+rad+wd+2), c.bh); y++ {
		for x := max(int32(cx-rad-wd-1), 0); x < min(int32(cx+rad+wd+2), c.bw); x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			dx, dy := fx-cx, fy-cy
			var d float64
			if ang := math.Mod(math.Atan2(dx, -dy)-a0+4*math.Pi, 2*math.Pi); full || ang <= span {
				d = math.Abs(math.Hypot(dx, dy)-rad) - hw
			} else { // past an end: the round cap
				d = min(math.Hypot(fx-p0x, fy-p0y), math.Hypot(fx-p1x, fy-p1y)) - hw
			}
			if a := min(max(0.5-d, 0), 1); a > 0 {
				i := y*c.bw + x
				px[i] = mix(px[i]&0xFFFFFF, col, a)
			}
		}
	}
}

// strokeFocus draws a keyboard focus ring g px around r (only on the pill).
func (c *pillCanvas) strokeFocus(px []uint32, r rect, rad, g float64, col uint32) {
	cx, cy := float64(r.Left+r.Right)/2, float64(r.Top+r.Bottom)/2
	hw, hh := float64(r.Right-r.Left)/2+g, float64(r.Bottom-r.Top)/2+g
	rad = min(rad+g, hw, hh)
	for y := max(int32(cy-hh-2), 0); y < min(int32(cy+hh+2), c.bh); y++ {
		for x := max(int32(cx-hw-2), 0); x < min(int32(cx+hw+2), c.bw); x++ {
			qx, qy := math.Abs(float64(x)+0.5-cx)-(hw-rad), math.Abs(float64(y)+0.5-cy)-(hh-rad)
			d := math.Abs(math.Hypot(max(qx, 0), max(qy, 0))+min(max(qx, qy), 0)-rad) - 0.75
			if a := min(max(0.5-d, 0), 1); a > 0 && c.mask[y*c.bw+x] > 0 {
				i := y*c.bw + x
				px[i] = mix(px[i]&0xFFFFFF, col, a)
			}
		}
	}
}

// blitRound copies n×n opaque pixels (artPixels) into r's top-left n×n square, clipped to a rounded square of
// radius rad and anti-aliased against what is below.
func (c *pillCanvas) blitRound(px []uint32, src []uint32, n int, r rect, rad float64) {
	c.blitPic(px, src, n, n, r.Left, r.Top, rad)
}

// blitPic is blitRound for w×h pixels at (left, top).
func (c *pillCanvas) blitPic(px []uint32, src []uint32, w, h int, left, top int32, rad float64) {
	if len(src) != w*h {
		return
	}
	hw, hh := float64(w)/2, float64(h)/2
	rad = min(rad, hw, hh)
	for sy := range h {
		y := top + int32(sy)
		if y < 0 || y >= c.bh {
			continue
		}
		for sx := range w {
			x := left + int32(sx)
			if x < 0 || x >= c.bw {
				continue
			}
			qx, qy := math.Abs(float64(sx)+0.5-hw)-(hw-rad), math.Abs(float64(sy)+0.5-hh)-(hh-rad)
			d := math.Hypot(max(qx, 0), max(qy, 0)) + min(max(qx, qy), 0) - rad
			a := min(max(0.5-d, 0), 1)
			if a <= 0 {
				continue
			}
			i := y*c.bw + x
			px[i] = mix(px[i]&0xFFFFFF, src[sy*w+sx], a)
		}
	}
}

// finish turns the frame into premultiplied BGRA with the pill coverage as alpha (after the GDI text).
func (c *pillCanvas) finish(px []uint32) {
	procGdiFlush.Call()
	for i, a := range c.mask {
		if a == 0 {
			px[i] = 0
			continue
		}
		p := px[i]
		if a == 255 {
			px[i] = 0xFF000000 | p&0xFFFFFF
			continue
		}
		m := uint32(a)
		px[i] = m<<24 | (p>>16&0xFF*m/255)<<16 | (p>>8&0xFF*m/255)<<8 | p&0xFF*m/255
	}
}

// push puts the frame on screen at (x, y) with the window's overall opacity alpha (0..1).
func (c *pillCanvas) push(hwnd uintptr, x, y int32, alpha float64) {
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	pt, src := point{x, y}, point{}
	sz := islSize{c.bw, c.bh}
	blend := [4]byte{0, 0, byte(min(max(alpha, 0), 1)*255 + 0.5), 1} // AC_SRC_OVER, SourceConstantAlpha, AC_SRC_ALPHA
	islUpdateLayeredWindow.Call(hwnd, screen, uintptr(unsafe.Pointer(&pt)), uintptr(unsafe.Pointer(&sz)), c.mem,
		uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha)
}
