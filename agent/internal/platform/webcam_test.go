// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"testing"
)

// quarters is a w×h picture whose four corners have different brightness: top left 40, top right 80, bottom left 120,
// bottom right 160; chroma is the brightness + 1 and + 2. Its rows are padded.
func quarters(w, h int) *Picture {
	p := &Picture{W: w, H: h, Stride: w + 6}
	p.UV = p.Stride * (h + 2)
	p.Pix = make([]byte, p.UV+p.Stride*h/2)
	at := func(x, y int) byte {
		v := byte(40)
		if x >= w/2 {
			v += 40
		}
		if y >= h/2 {
			v += 80
		}
		return v
	}
	for y := range h {
		for x := range w {
			p.Pix[y*p.Stride+x] = at(x, y)
			if y%2 == 0 && x%2 == 0 {
				c := p.UV + y/2*p.Stride + x
				p.Pix[c], p.Pix[c+1] = at(x, y)+1, at(x, y)+2
			}
		}
	}
	return p
}

func TestFitNV12(t *testing.T) {
	const w, h = 64, 36
	for _, c := range []struct {
		name           string
		pw, ph, rot    int
		tl, tr, bl, br byte // the upright picture's corners
		x, y           int  // where it starts
	}{
		{"same size", w, h, 0, 40, 80, 120, 160, 0, 0},
		{"half turn", w, h, 180, 160, 120, 80, 40, 0, 0},
		{"smaller", w / 2, h / 2, 0, 40, 80, 120, 160, 0, 0},
		{"larger", w * 3, h * 3, 0, 40, 80, 120, 160, 0, 0},
		{"clockwise", w, h, 90, 120, 40, 160, 80, 22, 0},
		{"anticlockwise", w, h, 270, 80, 160, 40, 120, 22, 0},
		{"square", 40, 40, 0, 40, 80, 120, 160, 14, 0},
		{"wide", 128, 40, 0, 40, 80, 120, 160, 0, 8},
	} {
		t.Run(c.name, func(t *testing.T) {
			dst := make([]byte, w*h*3/2)
			if !FitNV12(dst, w, h, quarters(c.pw, c.ph), c.rot) {
				t.Fatal("not drawn")
			}
			x1, y1 := w-1-c.x, h-1-c.y
			for _, k := range []struct {
				x, y int
				want byte
			}{{c.x, c.y, c.tl}, {x1, c.y, c.tr}, {c.x, y1, c.bl}, {x1, y1, c.br}} {
				if got := dst[k.y*w+k.x]; got != k.want {
					t.Errorf("luma at %d,%d = %d, want %d", k.x, k.y, got, k.want)
				}
				uv := w*h + k.y/2*w + k.x&^1
				if dst[uv] != k.want+1 || dst[uv+1] != k.want+2 {
					t.Errorf("chroma at %d,%d = %d,%d, want %d,%d", k.x, k.y, dst[uv], dst[uv+1], k.want+1, k.want+2)
				}
			}
			if c.x > 0 && (dst[h/2*w] != 16 || dst[w*h+h/4*w] != 128) {
				t.Error("the sides aren't black")
			}
			if c.y > 0 && (dst[w/2] != 16 || dst[w*h+w/2] != 128) {
				t.Error("the top isn't black")
			}
		})
	}
}

func TestFitNV12Refuses(t *testing.T) {
	dst := make([]byte, 64*36*3/2)
	short := quarters(64, 36)
	short.Pix = short.Pix[:len(short.Pix)-20]
	for name, p := range map[string]*Picture{"none": nil, "odd": {W: 3, H: 2, Stride: 4, UV: 8, Pix: make([]byte, 16)}, "short": short} {
		if FitNV12(dst, 64, 36, p, 0) {
			t.Errorf("%s: drawn", name)
		}
	}
	if FitNV12(dst[:100], 64, 36, quarters(64, 36), 0) {
		t.Error("drawn into a short buffer")
	}
}

func BenchmarkFitNV12Turned(b *testing.B) {
	p, dst := quarters(1280, 720), make([]byte, 1280*720*3/2)
	for b.Loop() {
		FitNV12(dst, 1280, 720, p, 90)
	}
}

func BenchmarkFitNV12Full(b *testing.B) {
	p, dst := quarters(1920, 1080), make([]byte, 1280*720*3/2)
	for b.Loop() {
		FitNV12(dst, 1280, 720, p, 0)
	}
}

func TestCameraScore(t *testing.T) {
	type format struct{ w, h, fps int }
	for _, c := range []struct {
		name string
		of   []format // best first
	}{
		{"exact, larger, much larger, smaller", []format{{1280, 720, 30}, {1920, 1080, 30}, {3840, 2160, 30}, {640, 480, 30}}},
		{"rate before size", []format{{1920, 1080, 30}, {1280, 720, 10}}},
		{"as fast as wanted, not faster", []format{{1280, 720, 30}, {1280, 720, 60}, {1280, 720, 15}}},
		{"small ones: the largest", []format{{960, 540, 30}, {640, 480, 30}, {320, 240, 30}}},
	} {
		for i := 1; i < len(c.of); i++ {
			a, b := c.of[i-1], c.of[i]
			if cameraScore(a.w, a.h, a.fps, 1280, 720, 30) >= cameraScore(b.w, b.h, b.fps, 1280, 720, 30) {
				t.Errorf("%s: %v isn't before %v", c.name, a, b)
			}
		}
	}
}

func TestVideoRange(t *testing.T) {
	p := &Picture{W: 4, H: 2, Stride: 6, UV: 12, Pix: []byte{0, 255, 128, 1, 9, 9, 0, 255, 128, 1, 9, 9, 0, 255, 128, 128, 9, 9}}
	p.videoRange()
	want := []byte{16, 235, 126, 17, 9, 9, 16, 235, 126, 17, 9, 9, 16, 240, 128, 128, 9, 9}
	if !bytes.Equal(p.Pix, want) {
		t.Fatalf("got %v, want %v", p.Pix, want)
	}
}
