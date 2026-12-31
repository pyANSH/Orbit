// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"math"
	"math/rand/v2"
	"testing"

	"orbit/internal/glass/core"
)

func (p pic) alpha(x, y int) int { return int(p.pix[(y*p.w+x)*4+3]) }

func ink4(p pic) (n int) {
	for i := 3; i < len(p.pix); i += 4 {
		if p.pix[i] > 128 {
			n++
		}
	}
	return n
}

func TestEveryIconDraws(t *testing.T) {
	for _, name := range core.IconNames() {
		for _, p := range parseIcon(core.IconPaths(name)) {
			for _, l := range p.lines {
				for _, q := range l {
					if math.IsNaN(q.x+q.y) || q.x < -1 || q.y < -1 || q.x > 25 || q.y > 25 {
						t.Fatalf("%s reaches %v", name, q)
					}
				}
			}
		}
		p := drawIcon(name, 24, 1.8, 0xFFFFFFFF)
		if n := ink4(p); n < 10 || n > 330 {
			t.Errorf("%s covers %d of 576 px", name, n)
		}
		for i := 0; i < len(p.pix); i += 4 { // premultiplied: no colour above its alpha
			if p.pix[i] > p.pix[i+3] || p.pix[i+2] > p.pix[i+3] {
				t.Fatalf("%s isn't premultiplied", name)
			}
		}
	}
	if n := ink4(drawIcon("no such icon", 24, 2, 0xFFFFFFFF)); n != 0 {
		t.Errorf("an unknown icon draws %d px", n)
	}
}

func TestPaths(t *testing.T) {
	last := func(d string) pt { l := parsePath(d); return l[len(l)-1][len(l[len(l)-1])-1] }
	for d, want := range map[string]pt{
		"M1 2l3 4":                 {4, 6},
		"M1 2 3 4":                 {3, 4},
		"m1 2 3 4H9v-2":            {9, 4},
		"M0 0C1 1 2 2 3 3s1 1 2 2": {5, 5},
		"M0 0q1 1 2 0t2 0":         {4, 0},
		"M3 7a2 2 0 0 1 2-2h4":     {9, 5},
		"M4 12a4 4 0 118 0":        {12, 12}, // flags stuck together
		"M1 1h4v4z":                {1, 1},
		"M0 .5-.5.25":              {-0.5, 0.25},
	} {
		if got := last(d); math.Hypot(got.x-want.x, got.y-want.y) > 1e-6 {
			t.Errorf("%s ends at %v, want %v", d, got, want)
		}
	}
	for _, d := range []string{"", "L1 1", "M1", "M1 1X", "5 5", "M0 0a1 1 0 5 1 2 2"} {
		if l := parsePath(d); l != nil {
			t.Errorf("%q gives %v", d, l)
		}
	}
	// Half a circle stays on it.
	for _, q := range parsePath("M4 12a8 8 0 0 1 16 0")[0] {
		if r := math.Hypot(q.x-12, q.y-12); math.Abs(r-8) > 1e-6 || q.y > 12.001 {
			t.Errorf("%v is off the arc", q)
		}
	}
}

func TestNineFields(t *testing.T) {
	m := roundMask(10)
	if m.w != 22 || m.x != 10 || m.alpha(0, 0) != 0 || m.alpha(10, 0) != 255 || m.alpha(11, 11) != 255 {
		t.Errorf("mask %d px, inset %d, %d %d %d", m.w, m.x, m.alpha(0, 0), m.alpha(10, 0), m.alpha(11, 11))
	}
	r := ringMask(10, 1.2)
	if r.alpha(10, 0) != 255 || r.alpha(10, 1) < 40 || r.alpha(10, 1) > 62 || r.alpha(10, 3) != 0 {
		t.Errorf("ring %d %d %d", r.alpha(10, 0), r.alpha(10, 1), r.alpha(10, 3))
	}
	l := innerLight(20, light{0.55, 0.14, 1, 0.10, 18}, 1)
	top, bottom, middle := l.alpha(l.w/2, 0), l.alpha(l.w/2, l.h-1), l.alpha(l.w/2, l.h/2)
	if top < 100 || bottom < 20 || bottom > top/2 || middle > 4 || l.alpha(0, 0) != 0 {
		t.Errorf("inner light %d, %d, %d", top, bottom, middle)
	}
	// The two middle rows and columns are alike, or a stretched picture shows a seam.
	drops := []drop{{14, 40, 0.32}, {2, 6, 0.18}}
	margin := shadowReach(drops, 1)
	s := shadow(900, 900, 16, drops, 1)
	c := s.w / 2
	if s.x != c-1 || s.y != c-1 || margin != 54 || s.w != 4*54+2 {
		t.Errorf("shadow inset %d of %d, margin %d", s.x, s.w, margin)
	}
	for i := range s.h {
		if d := s.alpha(c-1, i) - s.alpha(c, i); d < -1 || d > 1 {
			t.Errorf("columns differ at %d by %d", i, d)
		}
	}
	if s.alpha(c, c) != 0 {
		t.Error("the shadow shows through the glass")
	}
	above, below := s.alpha(c, margin-2), s.alpha(c, s.h-margin+1)
	if below <= above || below < 40 || s.alpha(0, 0) > 3 || s.alpha(c, 0) > 3 {
		t.Errorf("above %d, below %d, corner %d", above, below, s.alpha(0, 0))
	}
}

// A dock is lower than its shadow is wide: its shadow is drawn for its height, and only its width stretches.
func TestShadowOfSomethingLow(t *testing.T) {
	drops := []drop{{14, 40, 0.32}}
	reach := shadowReach(drops, 1)
	s := shadow(460, 64, 32, drops, 1)
	if s.h != 64+2*reach || s.w != 4*reach+2 || 2*s.y >= s.h || 2*s.x >= s.w {
		t.Fatalf("%d by %d, insets %d, %d", s.w, s.h, s.x, s.y)
	}
	c, last := s.w/2, 255
	for y := reach + 64 + 1; y < s.h; y++ { // it only gets fainter, down to nothing
		if a := s.alpha(c, y); a > last {
			t.Fatalf("stronger at %d", y)
		} else {
			last = a
		}
	}
	if last > 2 {
		t.Errorf("ends at %d", last)
	}
	shadow(1, 0, 0, drops, 1)
}

func TestOrb(t *testing.T) {
	p, m := drawOrb(44, 1.25)
	if p.w != 44+2*m || p.alpha(0, 0) > 4 {
		t.Errorf("%d px, corner %d", p.w, p.alpha(0, 0))
	}
	if a, b := p.alpha(m+14, m+11), p.alpha(m+30, m+30); a < b {
		t.Errorf("light %d is weaker than shade %d", a, b)
	}
	for i := 0; i < len(p.pix); i += 4 {
		if max(p.pix[i], p.pix[i+1], p.pix[i+2]) > p.pix[i+3]+1 {
			t.Fatal("not premultiplied")
		}
	}
}

func TestScaleImage(t *testing.T) {
	img := &core.Image{W: 4, H: 2, Pix: make([]byte, 32)}
	for i := range 8 { // left half black, right half white
		v := byte(0)
		if i%4 >= 2 {
			v = 200
		}
		copy(img.Pix[i*4:], []byte{v, v, v, 255})
	}
	p := scaleImage(img, 2, 1)
	if p.pix[0] != 0 || p.pix[4] != 200 || p.alpha(0, 0) != 255 {
		t.Errorf("halved: %v", p.pix)
	}
	if p = scaleImage(img, 1, 1); p.pix[0] != 100 { // the middle square of it
		t.Errorf("one px: %v", p.pix)
	}
	if p = scaleImage(img, 16, 8); p.alpha(0, 0) != 255 || p.pix[(4*16+15)*4] != 200 {
		t.Errorf("enlarged: %v", p.pix[:8])
	}
	for _, bad := range []*core.Image{nil, {}, {W: 9, H: 9, Pix: []byte{1}}} {
		if p := scaleImage(bad, 3, 3); ink4(p) != 0 {
			t.Error("a broken image draws")
		}
	}
	scaleImage(img, 0, 0)
}

// plainScale is scaleImage as it is meant, pixel by pixel.
func plainScale(img *core.Image, w, h int) pic {
	p := newPic(w, h)
	k := math.Min(float64(img.W)/float64(w), float64(img.H)/float64(h))
	ox, oy := (float64(img.W)-k*float64(w))/2, (float64(img.H)-k*float64(h))/2
	span := func(i int, o float64, n int) (from, to float64) {
		from, to = o+k*float64(i), o+k*float64(i+1)
		if k < 1 {
			m := (from + to) / 2
			from, to = m-0.5, m+0.5
		}
		return math.Max(from, 0), math.Min(to, float64(n))
	}
	for y := range h {
		y0, y1 := span(y, oy, img.H)
		for x := range w {
			x0, x1 := span(x, ox, img.W)
			var sum [4]float64
			area := 0.0
			for sy := int(y0); sy < img.H && float64(sy) < y1; sy++ {
				wy := math.Min(y1, float64(sy+1)) - math.Max(y0, float64(sy))
				for sx := int(x0); sx < img.W && float64(sx) < x1; sx++ {
					a := wy * (math.Min(x1, float64(sx+1)) - math.Max(x0, float64(sx)))
					i := (sy*img.W + sx) * 4
					for c := range sum {
						sum[c] += a * float64(img.Pix[i+c])
					}
					area += a
				}
			}
			if area > 0 {
				i := (y*w + x) * 4
				for c := range sum {
					p.pix[i+c] = uint8(sum[c]/area + 0.5)
				}
			}
		}
	}
	return p
}

// The quick way gives the same picture, whatever the sizes.
func TestScaleIsExact(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, c := range [][4]int{{48, 48, 44, 44}, {256, 256, 28, 28}, {601, 337, 44, 44}, {337, 601, 52, 40}, {16, 16, 44, 44}, {3, 2, 9, 9}, {44, 44, 44, 44}, {1, 1, 5, 5}, {100, 7, 33, 3}} {
		img := &core.Image{W: c[0], H: c[1], Pix: make([]byte, c[0]*c[1]*4)}
		for i := range img.Pix {
			img.Pix[i] = byte(r.UintN(256))
		}
		is, want := scaleImage(img, c[2], c[3]), plainScale(img, c[2], c[3])
		for i := range want.pix {
			if d := int(is.pix[i]) - int(want.pix[i]); d < -1 || d > 1 { // a sum in another order may round the other way
				t.Fatalf("%v: byte %d is %d, not %d", c, i, is.pix[i], want.pix[i])
			}
		}
	}
}
