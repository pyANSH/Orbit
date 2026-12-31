// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"orbit/internal/glass/core"
)

// Everything but text is drawn here, once, into small pictures that the compositor keeps: icons, and the parts of
// the glass (shadow, inner light, edges) as pictures with nine fields, whose middle stretches to any size.

// pic is premultiplied BGRA, top row first.
type pic struct {
	w, h int
	pix  []byte
}

func newPic(w, h int) pic { return pic{w, h, make([]byte, w*h*4)} }

// put sets one pixel to rgb (0xRRGGBB) with coverage a.
func (p pic) put(x, y int, rgb uint32, a float64) {
	a = clamp01(a)
	i := (y*p.w + x) * 4
	p.pix[i] = uint8(float64(rgb&0xFF)*a + 0.5)
	p.pix[i+1] = uint8(float64(rgb>>8&0xFF)*a + 0.5)
	p.pix[i+2] = uint8(float64(rgb>>16&0xFF)*a + 0.5)
	p.pix[i+3] = uint8(255*a + 0.5)
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

type pt struct{ x, y float64 }

// ---- icons ---------------------------------------------------------------------------------------------

type path struct {
	lines        [][]pt // on the 24 px grid
	fill, stroke bool
	wide         bool
}

// drawIcon draws a line icon size px wide in a colour (0xAARRGGBB); stroke is its line on the 24 px grid.
func drawIcon(name string, size int, stroke float64, color uint32) pic {
	p := newPic(size, size)
	paths := parseIcon(core.IconPaths(name))
	if len(paths) == 0 || size <= 0 {
		return p
	}
	k := float64(size) / 24
	alpha := float64(color>>24) / 255
	for y := range size {
		for x := range size {
			q := pt{(float64(x) + 0.5) / k, (float64(y) + 0.5) / k}
			cover := 0.0
			for _, s := range paths {
				if s.stroke {
					w := stroke
					if s.wide {
						w = 3.2
					}
					d := math.Inf(1)
					for _, l := range s.lines {
						d = math.Min(d, lineDistance(q, l))
					}
					cover = math.Max(cover, clamp01((w/2-d)*k+0.5))
				}
				if s.fill {
					cover = math.Max(cover, fillCover(q, s.lines, k))
				}
			}
			if cover > 0 {
				p.put(x, y, color&0xFFFFFF, cover*alpha)
			}
		}
	}
	return p
}

func lineDistance(q pt, l []pt) float64 {
	d := math.Hypot(q.x-l[0].x, q.y-l[0].y)
	for i := 1; i < len(l); i++ {
		a, b := l[i-1], l[i]
		dx, dy := b.x-a.x, b.y-a.y
		t := 0.0
		if n := dx*dx + dy*dy; n > 0 {
			t = clamp01(((q.x-a.x)*dx + (q.y-a.y)*dy) / n)
		}
		d = math.Min(d, math.Hypot(q.x-a.x-t*dx, q.y-a.y-t*dy))
	}
	return d
}

// fillCover is how much of the pixel around q (1/k wide) lies inside, by the distance to the outline.
func fillCover(q pt, lines [][]pt, k float64) float64 {
	in, d := false, math.Inf(1)
	for _, l := range lines {
		for i, j := 0, len(l)-1; i < len(l); j, i = i, i+1 {
			a, b := l[i], l[j]
			if (a.y > q.y) != (b.y > q.y) && q.x < (b.x-a.x)*(q.y-a.y)/(b.y-a.y)+a.x {
				in = !in
			}
		}
		d = math.Min(d, lineDistance(q, append(l[:len(l):len(l)], l[0])))
	}
	if !in {
		d = -d
	}
	return clamp01(d*k + 0.5)
}

func parseIcon(s string) []path {
	var out []path
	if s == "" {
		return nil
	}
	for _, d := range strings.Split(s, "|") {
		p := path{stroke: true}
		switch {
		case strings.HasPrefix(d, "fill "):
			p.stroke, p.fill, d = false, true, d[5:]
		case strings.HasPrefix(d, "both "):
			p.fill, d = true, d[5:]
		case strings.HasPrefix(d, "wide "):
			p.wide, d = true, d[5:]
		}
		if p.lines = parsePath(d); len(p.lines) > 0 {
			out = append(out, p)
		}
	}
	return out
}

// parsePath turns SVG path data into lines, curves cut into short ones.
func parsePath(d string) [][]pt {
	var out [][]pt
	var cur, start, ctrl pt // ctrl: the last curve's second control point, for S and T
	var cmd, last byte
	r := pathReader{s: d}
	to := func(p pt) {
		out[len(out)-1] = append(out[len(out)-1], p)
		cur = p
	}
	for {
		if c, ok := r.command(); ok {
			cmd = c
		} else if !r.more() {
			break
		}
		if cmd == 0 {
			return nil
		}
		rel := pt{}
		if cmd >= 'a' {
			rel = cur
		}
		up := cmd &^ 0x20
		if up != 'M' && len(out) == 0 {
			return nil
		}
		if len(out) > 0 && up != 'M' && last == 'Z' { // goes on after a closed part
			out = append(out, []pt{cur})
		}
		next := func() pt { return pt{r.num() + rel.x, r.num() + rel.y} }
		switch up {
		case 'M':
			cur = next()
			start = cur
			out = append(out, []pt{cur})
			cmd = 'L' | cmd&0x20 // further pairs are lines
		case 'L':
			to(next())
		case 'H':
			to(pt{r.num() + rel.x, cur.y})
		case 'V':
			to(pt{cur.x, r.num() + rel.y})
		case 'C', 'S':
			a := cur
			if up == 'C' {
				a = next()
			} else if last == 'C' || last == 'S' {
				a = pt{2*cur.x - ctrl.x, 2*cur.y - ctrl.y}
			}
			b, e, s := next(), next(), cur
			for i := 1; i <= 12; i++ {
				t := float64(i) / 12
				u := 1 - t
				to(pt{u*u*u*s.x + 3*u*u*t*a.x + 3*u*t*t*b.x + t*t*t*e.x, u*u*u*s.y + 3*u*u*t*a.y + 3*u*t*t*b.y + t*t*t*e.y})
			}
			ctrl = b
		case 'Q', 'T':
			a := cur
			if up == 'Q' {
				a = next()
			} else if last == 'Q' || last == 'T' {
				a = pt{2*cur.x - ctrl.x, 2*cur.y - ctrl.y}
			}
			e, s := next(), cur
			for i := 1; i <= 12; i++ {
				t := float64(i) / 12
				u := 1 - t
				to(pt{u*u*s.x + 2*u*t*a.x + t*t*e.x, u*u*s.y + 2*u*t*a.y + t*t*e.y})
			}
			ctrl = a
		case 'A':
			rx, ry, rot := r.num(), r.num(), r.num()
			large, sweep := r.flag(), r.flag()
			for _, p := range arc(cur, rx, ry, rot, large, sweep, next()) {
				to(p)
			}
		case 'Z':
			to(start)
			cmd = 0
		default:
			return nil
		}
		last = up
		if r.bad {
			return nil
		}
	}
	return out
}

// arc cuts an elliptical arc into lines (SVG 1.1, F.6.5).
func arc(a pt, rx, ry, rot float64, large, sweep bool, b pt) []pt {
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 || a == b {
		return []pt{b}
	}
	sin, cos := math.Sincos(rot * math.Pi / 180)
	dx, dy := (a.x-b.x)/2, (a.y-b.y)/2
	x, y := cos*dx+sin*dy, cos*dy-sin*dx
	if l := x*x/(rx*rx) + y*y/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	q := (rx*rx*ry*ry - rx*rx*y*y - ry*ry*x*x) / (rx*rx*y*y + ry*ry*x*x)
	k := math.Sqrt(math.Max(0, q))
	if large == sweep {
		k = -k
	}
	cx, cy := k*rx*y/ry, -k*ry*x/rx
	from := math.Atan2((y-cy)/ry, (x-cx)/rx)
	turn := math.Atan2((-y-cy)/ry, (-x-cx)/rx) - from
	if sweep && turn < 0 {
		turn += 2 * math.Pi
	} else if !sweep && turn > 0 {
		turn -= 2 * math.Pi
	}
	mx, my := (a.x+b.x)/2, (a.y+b.y)/2
	n := max(2, int(math.Ceil(math.Abs(turn)/(math.Pi/16))))
	out := make([]pt, n)
	for i := range out {
		s, c := math.Sincos(from + turn*float64(i+1)/float64(n))
		px, py := rx*c+cx, ry*s+cy
		out[i] = pt{cos*px - sin*py + mx, sin*px + cos*py + my}
	}
	out[n-1] = b
	return out
}

type pathReader struct {
	s   string
	i   int
	bad bool
}

func (r *pathReader) skip() {
	for r.i < len(r.s) && strings.IndexByte(" ,\t\n\r", r.s[r.i]) >= 0 {
		r.i++
	}
}

func (r *pathReader) more() bool { r.skip(); return r.i < len(r.s) && !r.bad }

func (r *pathReader) command() (byte, bool) {
	r.skip()
	if r.i < len(r.s) && r.s[r.i]|0x20 >= 'a' && r.s[r.i]|0x20 <= 'z' {
		r.i++
		return r.s[r.i-1], true
	}
	return 0, false
}

func (r *pathReader) num() float64 {
	r.skip()
	j, dot := r.i, false
	for ; j < len(r.s); j++ {
		c := r.s[j]
		if c == '.' && !dot {
			dot = true
		} else if (c == '-' || c == '+') && j == r.i || c >= '0' && c <= '9' {
			continue
		} else {
			break
		}
	}
	v, err := strconv.ParseFloat(r.s[r.i:j], 64)
	if err != nil {
		r.bad = true
	}
	r.i = j
	return v
}

// flag reads an arc's flag: one digit, which may stick to what follows.
func (r *pathReader) flag() bool {
	r.skip()
	if r.i >= len(r.s) || r.s[r.i] != '0' && r.s[r.i] != '1' {
		r.bad = true
		return false
	}
	r.i++
	return r.s[r.i-1] == '1'
}

// ---- the glass's parts ---------------------------------------------------------------------------------

// nine is a picture whose outer x columns and y rows keep their size while the middle stretches.
type nine struct {
	pic
	x, y int
}

// roundDistance is the distance from q to the edge of a w by h box with rounded corners, negative inside.
func roundDistance(q pt, w, h, r float64) float64 {
	x, y := math.Abs(q.x-w/2)-(w/2-r), math.Abs(q.y-h/2)-(h/2-r)
	return math.Hypot(math.Max(x, 0), math.Max(y, 0)) + math.Min(math.Max(x, y), 0) - r
}

// box draws a rounded box as small as nine fields allow; alpha gets each pixel's middle, its distance to the edge
// (negative inside) and the size.
func box(r int, alpha func(q pt, d, size float64) float64) nine {
	n := 2*r + 2 // two in the middle: a stretched one pixel wide field would blend with its neighbours
	p := newPic(n, n)
	for y := range n {
		for x := range n {
			q := pt{float64(x) + 0.5, float64(y) + 0.5}
			if a := alpha(q, roundDistance(q, float64(n), float64(n), float64(r)), float64(n)); a > 0 {
				p.put(x, y, 0xFFFFFF, a)
			}
		}
	}
	return nine{p, r, r}
}

// roundMask is a white rounded box.
func roundMask(r int) nine {
	return box(r, func(_ pt, d, _ float64) float64 { return clamp01(0.5 - d) })
}

// ringMask is the box's edge, w px wide.
func ringMask(r int, w float64) nine {
	return box(max(r, int(math.Ceil(w))), func(q pt, _, n float64) float64 {
		d := roundDistance(q, n, n, float64(r))
		return clamp01(0.5-d) - clamp01(0.5-d-w)
	})
}

// light is the glow inside an edge: a line at the top, one at the bottom and a haze all around, as the mockup's
// inset shadows.
type light struct {
	top, bottom float64 // opacity of the 1 px lines
	soft        float64 // how far they blur, logical px
	haze        float64
	hazeWidth   float64
}

func innerLight(r int, l light, scale float64) nine {
	in := max(r, int(math.Ceil(l.hazeWidth*scale)), int(math.Ceil(2*scale)))
	return box(in, func(q pt, _, n float64) float64 {
		d := roundDistance(q, n, n, float64(r))
		inside := clamp01(0.5 - d)
		if inside == 0 {
			return 0
		}
		// An inset shadow is what the shape, moved by its offset, leaves uncovered.
		edge := func(dy float64) float64 {
			return clamp01((roundDistance(pt{q.x, q.y - dy*scale}, n, n, float64(r)) + 0.5 + l.soft*scale/2) / (1 + l.soft*scale))
		}
		a := l.top*edge(1) + l.bottom*edge(-1)
		if l.hazeWidth > 0 {
			t := clamp01(1 + d/(l.hazeWidth*scale))
			a += l.haze * t * t * 0.5
		}
		return inside * math.Min(a, 1)
	})
}

// drop is one CSS box-shadow: moved down by y, blurred, black with an opacity.
type drop struct{ y, blur, a float64 }

// shadowReach is how far drops reach beyond the edge, px, and as far inwards until they are flat.
func shadowReach(drops []drop, scale float64) (reach int) {
	for _, d := range drops {
		reach = max(reach, int(math.Ceil((d.y+d.blur)*scale)))
	}
	return reach
}

// shadowBox is the smallest box whose shadow can stand for that of one of bw by bh px: a side too short for the
// shadow to become flat keeps its length.
func shadowBox(bw, bh, r, reach int) (w, h int) {
	in := 2*max(r, reach) + 2
	return max(2, min(bw, in)), max(2, min(bh, in))
}

// shadow draws drop shadows around a rounded box and nothing under it, for glass lets it show. The picture reaches
// shadowReach beyond the box on every side.
func shadow(bw, bh, r int, drops []drop, scale float64) nine {
	margin := shadowReach(drops, scale)
	iw, ih := shadowBox(bw, bh, r, margin)
	w, h := float64(iw), float64(ih)
	p := newPic(iw+2*margin, ih+2*margin)
	for y := range p.h {
		for x := range p.w {
			q := pt{float64(x-margin) + 0.5, float64(y-margin) + 0.5}
			out := clamp01(0.5 + roundDistance(q, w, h, float64(r)))
			if out == 0 {
				continue
			}
			left := 1.0
			for _, d := range drops {
				// CSS blurs with half the radius as sigma; an edge blurred so falls off as the error function.
				s := math.Max(d.blur*scale/2, 0.01)
				dist := roundDistance(pt{q.x, q.y - d.y*scale}, w, h, math.Min(float64(r)+s, math.Min(w, h)/2))
				left *= 1 - d.a*0.5*math.Erfc(dist/(s*math.Sqrt2))
			}
			p.put(x, y, 0x00000A, out*(1-left))
		}
	}
	return nine{p, (p.w - 1) / 2, (p.h - 1) / 2}
}

// drawOrb draws Orbithread's round button, d px wide, in a picture with orbMargin around it.
func drawOrb(d int, scale float64) (pic, int) {
	margin := int(math.Ceil(10 * scale))
	p := newPic(d+2*margin, d+2*margin)
	f := float64(d)
	for y := range p.h {
		for x := range p.w {
			q := pt{float64(x-margin) + 0.5, float64(y-margin) + 0.5}
			dist := roundDistance(q, f, f, f/2)
			s := 4 * scale
			sh := 0.3 * 0.5 * math.Erfc(roundDistance(pt{q.x, q.y - 2*scale}, f, f, f/2)/(s*math.Sqrt2)) * clamp01(0.5+dist)
			in := clamp01(0.5 - dist)
			if in == 0 && sh < 0.002 {
				continue
			}
			// radial-gradient at 32 % 24 %: white .8, white .14 at 42 %, dark blue .38
			t := math.Hypot(q.x-0.32*f, q.y-0.24*f) / (math.Hypot(0.68, 0.76) * f)
			rgb, a := 0xFFFFFF, 0.0
			if t < 0.42 {
				a = 0.8 + (0.14-0.8)*t/0.42
			} else {
				u := clamp01((t - 0.42) / 0.58)
				a = 0.14 + (0.38-0.14)*u
				g := int(255 + (10-255)*u)
				rgb = g<<16 | g<<8 | int(255+(40-255)*u)
			}
			ring := clamp01(0.5+dist+scale) * 0.5
			glow := 0.2 * clamp01((q.y/f-0.75)/0.25)
			w := 1 - (1-ring)*(1-glow) // white on top
			mix := func(shift uint) uint32 {
				c := float64(rgb>>shift&0xFF) * a * (1 - w)
				return uint32(math.Min(255, (c+255*w)/(a*(1-w)+w)))
			}
			a = a*(1-w) + w
			if in > 0 {
				p.put(x, y, mix(16)<<16|mix(8)<<8|mix(0), a*in)
			}
			i := (y*p.w + x) * 4
			p.pix[i+3] = uint8(math.Min(255, float64(p.pix[i+3])+255*sh*(1-a*in)))
		}
	}
	return p, margin
}

// scaleImage cuts img to w by h px so that it covers them, averaging the pixels it drops.
func scaleImage(img *core.Image, w, h int) pic {
	p := newPic(w, h)
	if img == nil || img.W <= 0 || img.H <= 0 || len(img.Pix) < img.W*img.H*4 || w <= 0 || h <= 0 {
		return p
	}
	k := math.Min(float64(img.W)/float64(w), float64(img.H)/float64(h)) // source px per px
	ox, oy := (float64(img.W)-k*float64(w))/2, (float64(img.H)-k*float64(h))/2
	span := func(i int, o float64, n int) (from, to float64) {
		from, to = o+k*float64(i), o+k*float64(i+1)
		if k < 1 { // enlarged: blend the two nearest
			m := (from + to) / 2
			from, to = m-0.5, m+0.5
		}
		return math.Max(from, 0), math.Min(to, float64(n))
	}
	// The pixels that count whole are added up in whole numbers, only the first and the last of a span have a weight: a cover is a million
	// pixels, and this runs on the thread that moves the panels.
	type part struct {
		from, to    int     // source pixels
		first, last float64 // how much of these two counts
	}
	parts := func(o float64, n, size int) []part {
		ps := make([]part, n)
		for i := range ps {
			a, b := span(i, o, size)
			q := part{from: int(a), to: min(int(math.Ceil(b)), size)}
			if q.to <= q.from {
				ps[i] = part{}
				continue
			}
			q.first = math.Min(b, float64(q.from+1)) - a
			q.last = b - math.Max(a, float64(q.to-1))
			ps[i] = q
		}
		return ps
	}
	across, down := parts(ox, w, img.W), parts(oy, h, img.H)
	sums := make([][4]float64, w)
	for y, d := range down {
		clear(sums)
		high := 0.0
		for sy := d.from; sy < d.to; sy++ {
			wy := 1.0
			if sy == d.from {
				wy = d.first
			} else if sy == d.to-1 {
				wy = d.last
			}
			high += wy
			row := img.Pix[sy*img.W*4 : (sy+1)*img.W*4]
			for x, a := range across {
				if a.to == a.from {
					continue
				}
				one := row[a.from*4 : a.from*4+4 : a.from*4+4]
				sum := [4]float64{a.first * float64(one[0]), a.first * float64(one[1]), a.first * float64(one[2]), a.first * float64(one[3])}
				if a.to-a.from > 1 {
					var c0, c1, c2, c3 uint32
					for in := row[(a.from+1)*4 : (a.to-1)*4]; len(in) >= 4; in = in[4:] {
						c0, c1, c2, c3 = c0+uint32(in[0]), c1+uint32(in[1]), c2+uint32(in[2]), c3+uint32(in[3])
					}
					one = row[(a.to-1)*4 : a.to*4 : a.to*4]
					sum[0] += float64(c0) + a.last*float64(one[0])
					sum[1] += float64(c1) + a.last*float64(one[1])
					sum[2] += float64(c2) + a.last*float64(one[2])
					sum[3] += float64(c3) + a.last*float64(one[3])
				}
				for c := range sum {
					sums[x][c] += wy * sum[c]
				}
			}
		}
		for x, a := range across {
			wide := a.first
			if a.to-a.from > 1 {
				wide += a.last + float64(a.to-a.from-2)
			}
			if area := wide * high; area > 0 {
				for c, v := range sums[x] {
					p.pix[(y*w+x)*4+c] = uint8(v/area + 0.5)
				}
			}
		}
	}
	return p
}

// ---- what the glasses are made of ----------------------------------------------------------------------

// stop is one colour of a gradient.
type stop struct {
	at   float64
	argb uint32
}

// look is how glass is made here.
type look struct {
	opaque bool // transparency effects are off
	light  bool // no blur: this PC is too slow for it (core.Look)
}

func (l look) flat() bool { return l.opaque || l.light }

// tint is the colour of a glass without blur. The light one still lets some of the desktop through, but for the frost: it is there so
// that nothing behind it can be read.
func (l look) tint(m core.Mat) uint32 {
	c := opaqueTint[m]
	if !l.opaque && m != core.Frost {
		c = c&0xFFFFFF | lightTint<<24
	}
	return c
}

// glass is one of the glasses: the mockups' .g, .g.dk, .ik, .pn .g, .bk and .qp.
type glass struct {
	tint  []stop // across, at 135 degrees
	blur  bool   // the desktop shows through it, blurred
	inner light
	drops []drop
	rim   float64 // width of the bright edge, logical px; 0: none
	line  uint32  // the colour of a faint line all around instead; 0: none
	sheen bool    // lights up under the pointer
}

var (
	rimStops = []stop{{0, 0xF2FFFFFF}, {0.32, 0x1FFFFFFF}, {0.66, 0x0AFFFFFF}, {1, 0xA6FFFFFF}}
	glasses  = map[core.Mat]glass{
		core.Glass: {[]stop{{0, 0x42FFFFFF}, {0.45, 0x1AFFFFFF}, {1, 0x29FFFFFF}}, true,
			light{0.55, 0.14, 1, 0.10, 18}, []drop{{14, 40, 0.32}, {2, 6, 0.18}}, 1.2, 0, true},
		core.DarkGlass: {[]stop{{0, 0x753E405C}, {1, 0x850E0E1A}}, true,
			light{0.55, 0.14, 1, 0.10, 18}, []drop{{14, 40, 0.32}, {2, 6, 0.18}}, 1.2, 0, true},
		core.Island: {[]stop{{0, 0xB81E1E2C}, {1, 0xCC040408}}, true,
			light{top: 0.22, soft: 0}, []drop{{10, 30, 0.4}}, 0, 0x1AFFFFFF, true},
		core.Frost: {[]stop{{0, 0xDB181926}, {1, 0xDB181926}}, true, light{}, []drop{{10, 30, 0.35}}, 0, 0, false},
	}
	// What hangs from the screen's edge is darker: it lies over the windows' title bars, white ones too. No light comes from above, where
	// the edge is. The island is black, and needs no blur for that.
	tabGlass    = glass{[]stop{{0, 0x9E3E405C}, {1, 0xA80E0E1A}}, true, light{}, []drop{{10, 30, 0.3}}, 0, 0x24FFFFFF, true}
	hangingFrom = map[core.Mat]glass{
		core.Glass: tabGlass, core.DarkGlass: tabGlass,
		core.Island: {[]stop{{0, 0xFF050508}, {1, 0xFF050508}}, false, light{}, []drop{{10, 30, 0.35}}, 0, 0x1AFFFFFF, true},
	}
)

// glassOf is what a node is made of, if that is a glass.
func glassOf(n *core.Node) (g glass, ok bool) {
	if hanging(n) {
		if g, ok = hangingFrom[n.Mat]; ok {
			return g, true
		}
	}
	g, ok = glasses[n.Mat]
	return g, ok
}

// hanging says whether a node is cut by the screen's top edge (core.Node.Hang). Such a one is drawn higher than it is, by its radius, and
// what is above its box is cut off: so it has square corners there, and neither line nor light nor shadow.
func hanging(n *core.Node) bool {
	switch n.Mat {
	case core.Glass, core.DarkGlass, core.Island, core.Bead:
		return n.Hang
	}
	return false
}

// hangs says whether a node or a part of it hangs from its upper side. Whatever grows or shrinks of it does so from there, or the desktop
// would show between it and the edge.
func hangs(n *core.Node) bool {
	return n != nil && (n.Hang || slices.ContainsFunc(n.Kids, func(k *core.Node) bool { return k != nil && k.Hang && k.R.Y == 0 }))
}

// roundOf is a node's radius in px.
func roundOf(n *core.Node, scale float64) float64 {
	most := math.Min(n.R.W, n.R.H) / 2
	if hanging(n) { // it has only the two corners at the bottom
		most = math.Min(n.R.W/2, n.R.H)
	}
	return math.Round(math.Min(n.Radius, most) * scale)
}

// tone is what each glass does to the colours behind it: stronger, and dark enough for white text. Behind the frost black and white come
// so near to each other that nothing can be read, even where the blur is no help.
var tone = map[core.Mat][3]float64{ // saturation, gain, lift
	core.Glass:     {1.8, 0.62, 0.02},
	core.DarkGlass: {1.8, 0.80, 0},
	core.Island:    {1.6, 0.80, 0},
	core.Frost:     {1.6, 0.50, 0},
	core.Veil:      {1.2, 0.90, 0},
}

// glassMatrix makes colours stronger (saturation above 1), scales the light by gain and adds lift.
func glassMatrix(saturation, gain, lift float64) (m [20]float32) {
	lum := [3]float64{0.2126, 0.7152, 0.0722}
	for in := range 3 {
		for out := range 3 {
			v := lum[in] * (1 - saturation)
			if in == out {
				v += saturation
			}
			m[in*4+out] = float32(v * gain)
		}
	}
	m[15] = 1
	for out := range 3 {
		m[16+out] = float32(lift)
	}
	return m
}

// opaqueTint is what the glasses are made of when Windows' transparency effects are off: dark enough for white text.
var opaqueTint = map[core.Mat]uint32{core.Glass: 0xFF2A2C3C, core.DarkGlass: 0xFF1E1F2B, core.Island: 0xFF0C0C12, core.Frost: 0xFF181926}

// lightTint is how much of 255 lighter glass covers of what is behind it.
const lightTint = 0xF4

// cellTint is how white a Cell is.
const cellTint = 0.13
