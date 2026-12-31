// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"iter"
)

// The images of a PC's look (PROTOCOL 69): a wallpaper or a picture anyone may have made, turned into a small one.

const (
	lookSide   = 1600       // px, the longer side of what is sent
	lookPixels = 40_000_000 // of an image taken in; 16 bits a channel count twice, a progressive JPEG four times (its memory)
)

var errLookPixels = errors.New("a picture can have 40 megapixels at most, a progressive JPEG 10")

// lookID names an image by its content.
func lookID(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

// lookImage decodes a PNG or JPEG, its size checked first, and encodes it anew at most lookSide px long and upright.
// With transparent, one with transparent parts stays a PNG; everything else becomes a JPEG.
func lookImage(b []byte, transparent bool) ([]byte, error) {
	dec, conf, turn := png.Decode, png.DecodeConfig, 1
	switch sniffImage(b) {
	case "png":
	case "jpg":
		dec, conf, turn = jpeg.Decode, jpeg.DecodeConfig, jpegOrientation(b)
	default:
		return nil, errors.New("not a PNG or JPEG image")
	}
	c, err := conf(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	px := int64(c.Width) * int64(c.Height)
	switch c.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model, color.Gray16Model:
		px *= 2
	}
	if sniffImage(b) == "jpg" && jpegProgressive(b) { // the decoder keeps every coefficient until the end
		px *= 4
	}
	if px <= 0 || px > lookPixels {
		return nil, errLookPixels
	}
	img, err := dec(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	small := turnImage(shrinkImage(img, lookSide), turn)
	var out bytes.Buffer
	if transparent && !small.Opaque() {
		err = png.Encode(&out, small)
	} else {
		err = jpeg.Encode(&out, small, &jpeg.Options{Quality: 85})
	}
	return out.Bytes(), err
}

// shrinkImage is img at most side px long. Rows are converted a few at a time, so a large image isn't in memory twice,
// and with their colours multiplied by their opacity, so the edge of a cut-out picture gets no dark fringe.
func shrinkImage(img image.Image, side int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if long := max(w, h); long > side {
		w, h = max(1, w*side/long), max(1, h*side/long)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	rows := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()/h+1))
	for y := range h {
		y0, y1 := y*b.Dy()/h, (y+1)*b.Dy()/h
		part := rows.SubImage(image.Rect(0, 0, b.Dx(), y1-y0)).(*image.RGBA)
		draw.Draw(part, part.Rect, img, image.Pt(b.Min.X, b.Min.Y+y0), draw.Src)
		copy(dst.Pix[y*dst.Stride:], scaleImage(part, w, 1).(*image.RGBA).Pix)
	}
	return dst
}

// turnImage puts an image upright that a camera stored turned or mirrored (EXIF orientation 1..8).
func turnImage(m *image.RGBA, orientation int) *image.RGBA {
	if orientation < 2 || orientation > 8 {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	size := image.Rect(0, 0, w, h)
	if orientation >= 5 { // the sides change places
		size = image.Rect(0, 0, h, w)
	}
	out := image.NewRGBA(size)
	for y := range h {
		for x := range w {
			var tx, ty int
			switch orientation {
			case 2:
				tx, ty = w-1-x, y
			case 3:
				tx, ty = w-1-x, h-1-y
			case 4:
				tx, ty = x, h-1-y
			case 5:
				tx, ty = y, x
			case 6:
				tx, ty = h-1-y, x
			case 7:
				tx, ty = h-1-y, w-1-x
			case 8:
				tx, ty = y, w-1-x
			}
			copy(out.Pix[out.PixOffset(tx, ty):][:4], m.Pix[m.PixOffset(x, y):][:4])
		}
	}
	return out
}

// jpegSegments are the marked parts of a JPEG up to the start of its pixels.
func jpegSegments(b []byte) iter.Seq2[byte, []byte] {
	return func(yield func(byte, []byte) bool) {
		for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
			if b[i+1] == 0xFF { // padding before a marker
				i++
				continue
			}
			n := int(binary.BigEndian.Uint16(b[i+2:]))
			if b[i+1] == 0xDA || n < 2 || i+2+n > len(b) || !yield(b[i+1], b[i+4:i+2+n]) {
				return
			}
			i += 2 + n
		}
	}
}

func jpegProgressive(b []byte) bool {
	for marker := range jpegSegments(b) {
		if marker == 0xC2 {
			return true
		}
	}
	return false
}

// jpegOrientation reads the EXIF orientation of a JPEG (1 = upright, also when there is none).
func jpegOrientation(b []byte) int {
	for marker, seg := range jpegSegments(b) {
		if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if t[0] == 'I' {
		order = binary.LittleEndian
	}
	at := int64(order.Uint32(t[4:]))
	if at+2 > int64(len(t)) {
		return 1
	}
	for e := t[at+2:]; len(e) >= 12; e = e[12:] { // the entries of the first directory, and garbage at worst
		if order.Uint16(e) == 0x0112 {
			return int(order.Uint16(e[8:]))
		}
	}
	return 1
}
