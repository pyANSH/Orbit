// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"image"
	"image/png"
)

// A card's small picture in place of its icon (IslandCard.Thumb): as high as the icon, 16:9.

const maxThumbSide = 512 // px

// thumbW is a card picture's width for its height.
func thumbW(h int32) int32 { return h * 16 / 9 }

// coverPixels scales img to w×h opaque 0xRRGGBB pixels by area averaging, cut to that shape: the middle across, the
// top down (a window's title and first lines say more than its middle).
func coverPixels(img image.Image, w, h int) []uint32 {
	if img == nil || w <= 0 || h <= 0 || w > maxThumbSide || h > maxThumbSide {
		return nil
	}
	b := img.Bounds()
	iw, ih := b.Dx(), b.Dy()
	if iw <= 0 || ih <= 0 {
		return nil
	}
	cw, ch := iw, iw*h/w // the part shown
	if ch > ih {
		cw, ch = ih*w/h, ih
	}
	cw, ch = max(cw, 1), max(ch, 1)
	x0, y0 := b.Min.X+(iw-cw)/2, b.Min.Y
	out := make([]uint32, w*h)
	for y := range h {
		sy0, sy1 := y0+y*ch/h, y0+max((y+1)*ch/h, y*ch/h+1)
		for x := range w {
			sx0, sx1 := x0+x*cw/w, x0+max((x+1)*cw/w, x*cw/w+1)
			var r, g, bl, n uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					cr, cg, cb, _ := img.At(sx, sy).RGBA()
					r, g, bl, n = r+uint64(cr>>8), g+uint64(cg>>8), bl+uint64(cb>>8), n+1
				}
			}
			out[y*w+x] = uint32(r/n)<<16 | uint32(g/n)<<8 | uint32(bl/n)
		}
	}
	return out
}

// thumbPNG is a card's picture as a w×h PNG (nil: it can't be read).
func thumbPNG(uri string, w, h int) []byte {
	px := coverPixels(decodeArt(uri), w, h)
	if px == nil {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, p := range px {
		out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2], out.Pix[i*4+3] = uint8(p>>16), uint8(p>>8), uint8(p), 255
	}
	var b bytes.Buffer
	if png.Encode(&b, out) != nil {
		return nil
	}
	return b.Bytes()
}
