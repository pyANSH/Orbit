// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"errors"
	"math"
	"time"
)

// A camera apps on this PC can pick, fed by Orbit (PROTOCOL 29.8). Orbit installs no camera driver, as it installs no
// virtual cable: it writes into the virtual camera OBS Studio brings. That one reads its picture from a piece of shared
// memory, so OBS itself needn't run.

// WebcamName is the camera apps pick.
const WebcamName = "OBS Virtual Camera"

// ErrWebcamBusy: another program (OBS itself) is feeding the virtual camera.
var ErrWebcamBusy = errors.New("the virtual camera is in use by OBS")

// WebcamOut is the running virtual camera.
type WebcamOut interface {
	// Write shows one NV12 frame of the size it was opened with.
	Write(nv12 []byte) error
	// Close ends the picture: apps see the virtual camera's own placeholder.
	Close()
}

// VideoDecoder turns H.264 access units into NV12 pictures. Not safe for concurrent use.
type VideoDecoder interface {
	// Decode takes one Annex B access unit and returns the newest picture it completed (nil: none yet).
	Decode(au []byte, at time.Duration) (*Picture, error)
	Close()
}

// CameraInfo is a camera of this PC.
type CameraInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CameraIn is a running camera of this PC.
type CameraIn interface {
	Name() string
	Size() (w, h, fps int)
	// Next waits for a picture. It is the reader's own until the next call.
	Next() (*Picture, error)
	// Close ends the capture and a Next in progress; any goroutine.
	Close()
}

// Picture is an NV12 image: H rows of Stride bytes luma, then H/2 rows of interleaved CbCr from UV on.
type Picture struct {
	W, H   int // even
	Stride int
	UV     int // where the chroma starts in Pix
	Pix    []byte
}

func (p *Picture) valid() bool {
	return p != nil && p.W >= 2 && p.H >= 2 && p.W%2 == 0 && p.H%2 == 0 && p.Stride >= p.W && p.UV >= p.Stride*p.H-p.Stride+p.W &&
		len(p.Pix) >= p.UV+p.Stride*(p.H/2-1)+p.W
}

// videoRange turns a picture that uses 0–255 for brightness and colour into video's 16–235 and 16–240, in place.
func (p *Picture) videoRange() {
	for y := range p.H {
		row := p.Pix[y*p.Stride:][:p.W]
		for i, v := range row {
			row[i] = videoLuma[v]
		}
	}
	for y := range p.H / 2 {
		row := p.Pix[p.UV+y*p.Stride:][:p.W]
		for i, v := range row {
			row[i] = videoChroma[v]
		}
	}
}

var videoLuma, videoChroma = func() (l, c [256]byte) {
	for i := range 256 {
		l[i] = byte(16 + (i*219+127)/255)
		c[i] = byte(128 + int(math.Round(float64(i-128)*224/255)))
	}
	return l, c
}()

// FitNV12 draws p, turned rot degrees clockwise (0, 90, 180, 270), into the packed w×h NV12 image dst: as large as fits,
// centred on black. It reports false (dst unchanged) for a picture or size it can't draw.
func FitNV12(dst []byte, w, h int, p *Picture, rot int) bool {
	if !p.valid() || w < 2 || h < 2 || w%2 != 0 || h%2 != 0 || len(dst) < w*h*3/2 {
		return false
	}
	uw, uh := p.W, p.H // the upright picture
	if rot == 90 || rot == 270 {
		uw, uh = uh, uw
	}
	dw, dh := w, h
	if uw*h > uh*w {
		dh = max(2, w*uh/uw&^1)
	} else if uw*h < uh*w {
		dw = max(2, h*uw/uh&^1)
	}
	x0, y0 := (w-dw)/2&^1, (h-dh)/2&^1
	luma, chroma := dst[:w*h], dst[w*h:w*h*3/2]
	if dw != w || dh != h {
		fill(luma, 16)
		fill(chroma, 128)
	}
	drawPlane(luma[y0*w+x0:], w, dw, dh, plane{p.Pix, p.W, p.H, p.Stride, 1}, rot)
	drawPlane(chroma[y0/2*w+x0:], w, dw/2, dh/2, plane{p.Pix[p.UV:], p.W / 2, p.H / 2, p.Stride, 2}, rot)
	return true
}

func fill(b []byte, v byte) {
	if len(b) == 0 {
		return
	}
	b[0] = v
	for n := 1; n < len(b); n *= 2 {
		copy(b[n:], b[:n])
	}
}

// plane is one plane of a picture: w×h samples of n bytes each.
type plane struct {
	pix             []byte
	w, h, stride, n int
}

// drawPlane scales src, turned rot degrees clockwise, to dw×dh samples at dst (rows of stride bytes).
func drawPlane(dst []byte, stride, dw, dh int, src plane, rot int) {
	n := src.n
	// One step right and one step down in the upright picture, as steps in src's bytes, from its top left corner.
	uw, uh, base, du, dv := src.w, src.h, 0, n, src.stride
	switch rot {
	case 90:
		uw, uh, base, du, dv = src.h, src.w, (src.h-1)*src.stride, -src.stride, n
	case 180:
		base, du, dv = (src.h-1)*src.stride+(src.w-1)*n, -n, -src.stride
	case 270:
		uw, uh, base, du, dv = src.h, src.w, (src.w-1)*n, src.stride, -n
	}
	if dw == uw && dh == uh {
		for y := range dh {
			row := dst[y*stride:][:dw*n]
			s := base + y*dv
			if du == n {
				copy(row, src.pix[s:s+dw*n])
				continue
			}
			for x := 0; x < len(row); x += n {
				copy(row[x:x+n], src.pix[s:s+n])
				s += du
			}
		}
		return
	}
	// Bilinear, sampling at pixel centres, in 1/256 steps.
	type step struct{ at, next, frac int }
	steps := func(out, in, d int) []step {
		st := make([]step, out)
		for i := range st {
			at := max(0, ((2*i+1)*in*128)/out-128)
			k := at >> 8
			st[i] = step{k * d, 0, at & 255}
			if k+1 < in {
				st[i].next = d
			} else {
				st[i].frac = 0
			}
		}
		return st
	}
	xs, ys := steps(dw, uw, du), steps(dh, uh, dv)
	pix := src.pix
	for y, sy := range ys {
		row := dst[y*stride:][:dw*n]
		s0 := base + sy.at
		for x, sx := range xs {
			a := s0 + sx.at
			for c := range n {
				p00, p01 := int(pix[a+c]), int(pix[a+c+sx.next])
				p10, p11 := int(pix[a+c+sy.next]), int(pix[a+c+sy.next+sx.next])
				top := p00<<8 + (p01-p00)*sx.frac
				bot := p10<<8 + (p11-p10)*sx.frac
				row[x*n+c] = byte((top<<8 + (bot-top)*sy.frac + 1<<15) >> 16)
			}
		}
	}
}

// cameraScore ranks a camera's own format for a wanted one, lowest first: a picture that isn't smaller than wanted, as
// little larger as possible, then at least the wanted frame rate (a tenth below counts: 29.97), as little above.
func cameraScore(w, h, fps, wantW, wantH, wantFPS int) int {
	score := 0
	if w < wantW || h < wantH {
		score += 1 << 40
		score += (wantW*wantH - min(w*h, wantW*wantH)) * 100
	} else {
		score += (w*h - wantW*wantH) * 10
	}
	if fps*10 < wantFPS*9 {
		score += (wantFPS - fps) * 1_000_000
	} else {
		score += max(0, fps-wantFPS) * 1000
	}
	return score
}
