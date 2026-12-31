// SPDX-License-Identifier: GPL-3.0-or-later

package render

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/glass/core"
	"orbit/internal/glass/scene"
	"orbit/internal/glass/scene/demo"
)

// A painter in Go alone for the frames of the scene, made of the same pictures (raster.go) and rules as stage.material, so that what the
// glass looks like can be judged where no screen is, and by a person: ORBIT_GLASS_PICTURES is the folder the pictures go to. Letters
// are bars as wide as they are.

type rgb [3]float64

type canvas struct {
	w, h int
	px   []rgb
}

func newCanvas(w, h int, color func(x, y int) rgb) *canvas {
	c := &canvas{w, h, make([]rgb, w*h)}
	for i := range c.px {
		c.px[i] = color(i%w, i/w)
	}
	return c
}

func (c *canvas) at(x, y int) rgb { return c.px[y*c.w+x] }

func (c *canvas) copy() *canvas { return &canvas{c.w, c.h, slices.Clone(c.px)} }

func rgbOf(argb uint32) (rgb, float64) {
	return rgb{float64(argb >> 16 & 0xFF), float64(argb >> 8 & 0xFF), float64(argb & 0xFF)}, float64(argb>>24) / 255
}

func mix(a, b rgb, t float64) rgb {
	for i := range a {
		a[i] += (b[i] - a[i]) * t
	}
	return a
}

func (c rgb) max() float64 { return max(c[0], c[1], c[2]) }

func (c rgb) far(d rgb) float64 {
	return max(math.Abs(c[0]-d[0]), math.Abs(c[1]-d[1]), math.Abs(c[2]-d[2]))
}

// luminance is WCAG's.
func (c rgb) luminance() (l float64) {
	for i, k := range [3]float64{0.2126, 0.7152, 0.0722} {
		v := c[i] / 255
		if v <= 0.04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+0.055)/1.055, 2.4)
		}
		l += k * v
	}
	return l
}

func contrast(a, b rgb) float64 {
	x, y := a.luminance(), b.luminance()
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// painter is where on the canvas something is drawn: the clips of all it is in, and its opacity.
type painter struct {
	c      *canvas
	behind *canvas // what the window lies over
	scale  float64
	look   look
	alpha  float64
	clips  []func(x, y int) float64
}

func (p painter) cover(x, y int) float64 {
	a := p.alpha
	for _, c := range p.clips {
		if a *= c(x, y); a == 0 {
			break
		}
	}
	return a
}

// spanPx is a part of the canvas, px.
type spanPx struct{ x, y, w, h int }

// fill puts color over a box, as much as cover says of each pixel (nil: all).
func (p painter) fill(b spanPx, color func(x, y int) (rgb, float64)) {
	for y := max(0, b.y); y < min(p.c.h, b.y+b.h); y++ {
		for x := max(0, b.x); x < min(p.c.w, b.x+b.w); x++ {
			if over := p.cover(x, y); over > 0 {
				if c, a := color(x-b.x, y-b.y); a > 0 {
					i := y*p.c.w + x
					p.c.px[i] = mix(p.c.px[i], c, a*over)
				}
			}
		}
	}
}

// stretched gives a nine-field picture's pixel for one of a box: the outer fields keep their size.
func stretched(n nine, w, h int) func(x, y int) (rgb, float64) {
	field := func(i, size, of, edge int) int {
		switch {
		case i < edge:
			return i
		case i >= size-edge:
			return of - (size - i)
		}
		return edge
	}
	return func(x, y int) (rgb, float64) {
		return pixel(n.pic, field(x, w, n.w, n.x), field(y, h, n.h, n.y))
	}
}

func pixel(p pic, x, y int) (c rgb, a float64) {
	if x < 0 || y < 0 || x >= p.w || y >= p.h {
		return
	}
	i := (y*p.w + x) * 4
	if a = float64(p.pix[i+3]) / 255; a > 0 {
		c = rgb{float64(p.pix[i+2]) / a, float64(p.pix[i+1]) / a, float64(p.pix[i]) / a}
	}
	return c, a
}

// gradientOf is comp_windows' gradient: by parts of the box, from corner to corner.
func gradientOf(degrees float64, w, h int, ss ...stop) func(x, y int) (rgb, float64) {
	sin, cos := math.Sincos(degrees * math.Pi / 180)
	r := (math.Abs(sin) + math.Abs(cos)) / 2
	return func(x, y int) (rgb, float64) {
		u, v := (float64(x)+0.5)/float64(w)-0.5+sin*r, (float64(y)+0.5)/float64(h)-0.5-cos*r
		t := (u*sin - v*cos) / (2 * r)
		for i := 1; i < len(ss); i++ {
			if t <= ss[i].at || i == len(ss)-1 {
				a, aa := rgbOf(ss[i-1].argb)
				b, ba := rgbOf(ss[i].argb)
				k := clamp01((t - ss[i-1].at) / (ss[i].at - ss[i-1].at))
				return mix(a, b, k), aa + (ba-aa)*k
			}
		}
		return rgbOf(ss[0].argb)
	}
}

func flatOf(argb uint32) func(x, y int) (rgb, float64) {
	c, a := rgbOf(argb)
	return func(int, int) (rgb, float64) { return c, a }
}

func masked(source, mask func(x, y int) (rgb, float64)) func(x, y int) (rgb, float64) {
	return func(x, y int) (rgb, float64) {
		_, m := mask(x, y)
		if m == 0 {
			return rgb{}, 0
		}
		c, a := source(x, y)
		return c, a * m
	}
}

// rounded is the clip to a box with round corners, which begins up px above it.
func rounded(b spanPx, r, up int) func(x, y int) float64 {
	return func(x, y int) float64 {
		if x < b.x || y < b.y || x >= b.x+b.w || y >= b.y+b.h {
			return 0
		}
		q := pt{float64(x-b.x) + 0.5, float64(y-b.y+up) + 0.5}
		return clamp01(0.5 - roundDistance(q, float64(b.w), float64(b.h+up), float64(r)))
	}
}

// blurred is what Windows gives as the desktop behind a window, for one box of it: three box blurs, near to a round one.
func (p painter) blurred(b spanPx, m core.Mat) func(x, y int) (rgb, float64) {
	r := max(1, int(15*p.scale))
	in := make([]rgb, b.w*b.h)
	at := func(x, y int) rgb { return p.behind.at(min(max(x, 0), p.behind.w-1), min(max(y, 0), p.behind.h-1)) }
	for i := range in {
		in[i] = at(b.x+i%b.w, b.y+i/b.w)
	}
	pass := func(n, lines, step, next int) {
		line := make([]rgb, n)
		for l := range lines {
			for i := range n {
				line[i] = in[l*next+i*step]
			}
			sum := rgb{}
			get := func(i int) rgb { return line[min(max(i, 0), n-1)] }
			for i := -r; i <= r; i++ {
				v := get(i)
				for k := range sum {
					sum[k] += v[k]
				}
			}
			for i := range n {
				for k := range sum {
					in[l*next+i*step][k] = sum[k] / float64(2*r+1)
				}
				a, z := get(i+r+1), get(i-r)
				for k := range sum {
					sum[k] += a[k] - z[k]
				}
			}
		}
	}
	for range 3 {
		pass(b.w, b.h, 1, b.w)
		pass(b.h, b.w, b.w, 1)
	}
	t := tone[m]
	mx := glassMatrix(t[0], t[1], t[2])
	return func(x, y int) (rgb, float64) {
		c, out := in[y*b.w+x], rgb{}
		for o := range 3 {
			v := float64(mx[16+o]) * 255
			for i := range 3 {
				v += c[i] * float64(mx[i*4+o])
			}
			out[o] = max(0, min(255, v))
		}
		return out, 1
	}
}

// material is stage.material.
func (p painter) material(n *core.Node, b spanPx) {
	r, up := int(roundOf(n, p.scale)), 0
	if hanging(n) {
		up = r
		top := b.y
		p.clips = append(slices.Clone(p.clips), func(_, y int) float64 {
			if y < top {
				return 0
			}
			return 1
		})
	}
	whole := spanPx{b.x, b.y - up, b.w, b.h + up}
	filled := func(source func(x, y int) (rgb, float64)) {
		p.fill(whole, masked(source, stretched(roundMask(r), whole.w, whole.h)))
	}
	shade := func(drops []drop) {
		m := shadowReach(drops, p.scale)
		out := spanPx{whole.x - m, whole.y - m, whole.w + 2*m, whole.h + 2*m}
		p.fill(out, stretched(shadow(whole.w, whole.h, r, drops, p.scale), out.w, out.h))
	}
	light1 := func(l light) { p.fill(whole, stretched(innerLight(r, l, p.scale), whole.w, whole.h)) }
	rim := func(width, a float64) {
		q := p
		q.alpha *= a
		q.fill(whole, masked(gradientOf(135, whole.w, whole.h, rimStops...), stretched(ringMask(r, width*p.scale), whole.w, whole.h)))
	}
	if g, ok := glassOf(n); ok {
		shade(g.drops)
		if p.look.flat() {
			filled(flatOf(p.look.tint(n.Mat)))
		} else {
			q := p
			q.clips = append(slices.Clone(p.clips), rounded(b, r, up))
			if g.blur {
				q.fill(b, p.blurred(b, n.Mat))
			}
			q.fill(b, gradientOf(135, b.w, b.h, g.tint...))
		}
		if g.inner != (light{}) {
			light1(g.inner)
		}
		if g.rim > 0 {
			rim(g.rim, 1)
		} else if g.line != 0 {
			p.fill(whole, masked(flatOf(g.line), stretched(ringMask(r, p.scale), whole.w, whole.h)))
		}
		return
	}
	switch n.Mat {
	case core.Cell:
		filled(flatOf(uint32(math.Round(cellTint*255))<<24 | 0xFFFFFF))
		light1(light{top: 0.28})
		rim(1.2, 0.45)
	case core.CellOn:
		filled(flatOf(0xEDFFFFFF))
	case core.Solid:
		if n.Color2 == 0 {
			filled(flatOf(n.Color))
			break
		}
		shade([]drop{{2, 6, 0.28}})
		filled(gradientOf(160, whole.w, whole.h, stop{0, n.Color}, stop{1, n.Color2}))
		light1(light{top: 0.38})
	case core.Orb:
		o, m := drawOrb(min(b.w, b.h), p.scale)
		p.fill(spanPx{b.x - m, b.y - m, o.w, o.h}, func(x, y int) (rgb, float64) { return pixel(o, x, y) })
	case core.Bead:
		shade([]drop{{2, 8, 0.4}})
		filled(flatOf(0x9EFFFFFF))
		if up == 0 {
			light1(light{top: 1})
		}
	}
}

// content is stage.content.
func (p painter) content(n *core.Node, b spanPx) {
	white := func(c uint32) uint32 {
		if c == 0 {
			return 0xFFFFFFFF
		}
		return c
	}
	r := int(roundOf(n, p.scale))
	switch n.Kind {
	case core.Text:
		size := n.Size
		if size == 0 {
			size = 13
		}
		lines := max(1, n.Lines)
		left := int(float64(len([]rune(n.Text))) * size * 0.52 * p.scale)
		h := max(1, int(size*0.5*p.scale))
		for i := 0; i < lines && left > 0; i++ {
			w := min(left, b.w)
			left -= w
			x, y := b.x, b.y+int((float64(i)*1.25+0.4)*size*p.scale)
			if lines == 1 {
				y = b.y + (b.h-h)/2
			}
			switch n.Align {
			case core.Center:
				x += (b.w - w) / 2
			case core.Right:
				x += b.w - w
			}
			letter := max(2, int(size*0.45*p.scale))
			p.fill(spanPx{x, y, w, h}, func(x, y int) (rgb, float64) {
				c, a := rgbOf(white(n.Color))
				if x%letter == letter-1 {
					a = 0
				}
				return c, a * 0.8
			})
		}
	case core.Icon:
		size, stroke := n.Size, n.Weight
		if size == 0 {
			size = math.Min(n.R.W, n.R.H)
		}
		if stroke == 0 {
			stroke = 1.8
		}
		d := int(math.Round(size * p.scale))
		i := drawIcon(n.Icon, d, stroke, white(n.Color))
		p.fill(spanPx{b.x + (b.w-d)/2, b.y + (b.h-d)/2, d, d}, func(x, y int) (rgb, float64) { return pixel(i, x, y) })
	case core.Picture:
		draw := gradientOf(135, b.w, b.h, stop{0, n.Color}, stop{1, n.Color2})
		if n.Img != nil {
			i := scaleImage(n.Img, b.w, b.h)
			draw = func(x, y int) (rgb, float64) { return pixel(i, x, y) }
		}
		p.fill(b, masked(draw, stretched(roundMask(r), b.w, b.h)))
	case core.Fill:
		p.fill(b, masked(flatOf(white(n.Color)), stretched(roundMask(r), b.w, b.h)))
	case core.Eq:
		f := math.Min(1, n.R.W/19.5)
		w, gap := max(2, int(3*f*p.scale)), max(1, int(2.5*f*p.scale))
		x := b.x + (b.w-4*w-3*gap)/2
		for _, part := range [4]float64{0.38, 0.81, 0.56, 0.94} {
			h := int(part * float64(b.h))
			p.fill(spanPx{x, b.y + b.h - h, w, h}, flatOf(white(n.Color)))
			x += w + gap
		}
	}
}

func (p painter) node(n *core.Node, x, y int) {
	if n == nil {
		return
	}
	px := func(v float64) int { return int(math.Round(v * p.scale)) }
	b := spanPx{x + px(n.R.X), y + px(n.R.Y), px(n.R.W), px(n.R.H)}
	if n.Opacity != 0 {
		p.alpha *= n.Opacity
	}
	if b.w > 0 && b.h > 0 {
		p.material(n, b)
		p.content(n, b)
	}
	if n.Clip || n.Scroll {
		up := 0
		if hanging(n) {
			up = int(roundOf(n, p.scale))
		}
		p.clips = append(slices.Clone(p.clips), rounded(b, int(roundOf(n, p.scale)), up))
	}
	for _, k := range n.Kids {
		p.node(k, b.x, b.y)
	}
}

// paint draws a frame over what is there.
func (c *canvas) paint(f core.Frame, scale float64, l look) {
	all := slices.Clone(f.Surfaces)
	slices.SortStableFunc(all, func(a, b core.Surface) int { return a.Order - b.Order })
	for _, s := range all {
		p := painter{c: c, behind: c.copy(), scale: scale, look: l, alpha: 1}
		p.node(s.Root, int(math.Round(s.R.X*scale)), int(math.Round(s.R.Y*scale)))
	}
}

// keepPicture writes a picture for a person to look at.
func (c *canvas) keepPicture(t *testing.T, name string) {
	dir := os.Getenv("ORBIT_GLASS_PICTURES")
	if dir == "" {
		return
	}
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, c.w, c.h))
	for i, p := range c.px {
		for k := range 3 {
			img.Pix[i*4+k] = uint8(p[k] + 0.5)
		}
		img.Pix[i*4+3] = 255
	}
	f, err := os.Create(filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Error(err)
	}
	if err := f.Close(); err != nil {
		t.Error(err)
	}
}

// mockup is round5.html's wallpaper with its two windows, on a screen of sw by sh logical px; only the topmost h rows (px) are drawn.
func mockup(sw, sh, scale float64, h int) *canvas {
	w := int(math.Round(sw * scale))
	return newCanvas(w, min(h, int(math.Round(sh*scale))), func(x, y int) rgb {
		lx, ly := (float64(x)+0.5)/scale, (float64(y)+0.5)/scale
		for _, win := range []struct {
			r    core.Rect
			back rgb
		}{{core.Rect{X: 0.45 * sw, Y: 0.4 * sh, W: 0.46 * sw, H: sh}, rgb{244, 244, 247}}, {core.Rect{X: 0.1 * sw, Y: 50, W: 0.46 * sw, H: sh}, rgb{27, 28, 38}}} {
			if win.r.Contains(core.Point{X: lx, Y: ly}) {
				if y := ly - win.r.Y - 20; y > 0 && math.Mod(y, 22) < 6 && lx > win.r.X+24 && lx < win.r.X+win.r.W-24 {
					return rgb{143, 147, 173}
				}
				return win.back
			}
		}
		c := rgb{11, 11, 30}
		for _, b := range []struct {
			rx, ry, x, y float64
			c            rgb
		}{{.45, .70, .25, 0, rgb{138, 63, 252}}, {.45, .80, .90, 0, rgb{61, 107, 255}}, {.55, .90, .10, 1, rgb{255, 77, 141}}} {
			d := math.Hypot((lx/sw-b.x)/b.rx, (ly/sh-b.y)/b.ry) / 0.62
			c = mix(b.c, c, clamp01(d))
		}
		return c
	})
}

// atEveryScale judges the pictures of each scale beside the others: drawing them takes a while.
func atEveryScale(t *testing.T, f func(t *testing.T, k float64)) {
	for _, k := range []float64{1, 1.25, 1.5, 1.75, 2} {
		t.Run(fmt.Sprint(k), func(t *testing.T) { t.Parallel(); f(t, k) })
	}
}

// The three tabs, their small form and the notch hang from the screen's edge: the first row under each is its own from the first column to
// the last, no light and no line there, square corners above and round ones below. Between them is the wallpaper. Over the mockup's
// wallpaper and over a white window, where a gap of one pixel would be bright.
func TestPictureTabs(t *testing.T) {
	const high = 90
	atEveryScale(t, func(t *testing.T, k float64) {
		sc := core.Screen{W: 1920 / k, H: 1080 / k, Scale: k}
		for _, rest := range []core.Rest{core.RestAlways, core.RestSmall, core.RestNotch} {
			st := demo.State(time.Date(2026, 12, 27, 11, 27, 0, 0, time.UTC))
			if rest == core.RestNotch { // nothing colours it
				st.Cards, st.Apps = nil, nil
			}
			f := scene.Build(core.Settings{Style: core.Bar, Rest: rest}, sc, st, core.UI{})
			if n := len(f.Surfaces); n != 3 && (rest != core.RestNotch || n != 1) {
				t.Fatalf("%s: %d surfaces", rest, n)
			}
			white := func(int, int) rgb { return rgb{244, 244, 247} }
			for back, c := range map[string]*canvas{"wallpaper": mockup(sc.W, sc.H, k, int(high*k)), "white": newCanvas(1920, int(high*k), white)} {
				for made, l := range map[string]look{"blur": {}, "light": {light: true}, "opaque": {opaque: true}} {
					if made != "blur" && (back == "wallpaper" || k != 1.25) {
						continue
					}
					name := fmt.Sprintf("%s on %s at %v, %s", rest, back, k, made)
					was, c := c.copy(), c.copy()
					c.paint(f, k, l)
					if made == "blur" {
						c.keepPicture(t, fmt.Sprintf("tabs %s %s %v", rest, back, k*100))
					}
					judgeTabs(t, name, f, k, was, c, back == "white")
				}
			}
		}
	})
}

func judgeTabs(t *testing.T, name string, f core.Frame, k float64, was, c *canvas, bright bool) {
	t.Helper()
	const reach = 40 // logical px of shadow
	near := make([]bool, c.w)
	over := make([]bool, c.w)
	for _, s := range f.Surfaces {
		var tab *core.Node
		x0 := 0.0
		for _, p := range placesOf(s, nil) { // the first thing made of something
			if p.Node.Mat != core.None {
				tab, x0 = p.Node, p.r.X
				break
			}
		}
		if tab == nil || !tab.Hang {
			t.Errorf("%s: %s doesn't hang", name, s.ID)
			continue
		}
		l, w, h := int(math.Round(x0*k)), int(math.Round(tab.R.W*k)), int(math.Round(tab.R.H*k))
		for x := max(0, l-int(reach*k)); x < min(c.w, l+w+int(reach*k)); x++ {
			near[x] = true
			over[x] = over[x] || x >= l && x < l+w
		}
		clear := func(x int) bool { // of what is drawn on the tab
			for _, p := range placesOf(s, nil) {
				if p.Node != tab && (p.Node.Mat != core.None || p.Node.Kind != core.Box) && p.r.Y*k < 3 && x >= int(p.r.X*k)-1 && x <= int((p.r.X+p.r.W)*k)+1 {
					return false
				}
			}
			return true
		}
		for x := l; x < l+w; x++ {
			first := c.at(x, 0)
			if bright && clear(x) && first.max() > 175 {
				t.Errorf("%s: %s, column %d of %d: the first row is %.0f, the window behind it", name, s.ID, x-l, w, first)
				break
			}
			if h > 20 && clear(x) && first.far(c.at(x, 2)) > 8 {
				t.Errorf("%s: %s, column %d of %d: the first row is %.0f, two below it is %.0f", name, s.ID, x-l, w, first, c.at(x, 2))
				break
			}
			if tab.Mat == core.Island && s.ID != "notch" && clear(x) && first.max() > 55 {
				t.Errorf("%s: the island isn't black: %.0f", name, first)
				break
			}
		}
		if !bright {
			continue
		}
		r := int(roundOf(tab, k))
		for _, x := range []int{l, l + w - 1} {
			if low := c.at(x, h-1); low.max() < 150 {
				t.Errorf("%s: %s has a square corner below: %.0f", name, s.ID, low)
			}
			if up := c.at(x, max(0, h-1-r)); up.max() > 175 {
				t.Errorf("%s: %s is cut above its round corner: %.0f", name, s.ID, up)
			}
		}
	}
	for y := range c.h {
		for x := range c.w {
			switch a, b := was.at(x, y), c.at(x, y); {
			case !near[x] && a != b:
				t.Fatalf("%s: something is drawn at %d, %d, far from the tabs", name, x, y)
			case !over[x] && (b.max() > a.max()+0.01 || b.max() < a.max()*0.5):
				t.Fatalf("%s: beside the tabs at %d, %d: %.0f, there was %.0f", name, x, y, b, a)
			}
		}
	}
}

// find is where a node of a frame is, px.
func find(t *testing.T, f core.Frame, key string, k float64) (*core.Node, spanPx) {
	t.Helper()
	for _, s := range f.Surfaces {
		for _, p := range placesOf(s, nil) {
			if p.Key == key {
				l, y := int(math.Round(p.r.X*k)), int(math.Round(p.r.Y*k))
				return p.Node, spanPx{l, y, int(math.Round(p.r.W * k)), int(math.Round(p.r.H * k))}
			}
		}
	}
	t.Fatalf("no %s", key)
	return nil, spanPx{}
}

// The other programs' icons: bare, at their own size, and the panel no larger than they need.
func TestPictureTray(t *testing.T) {
	img := &core.Image{Key: "test", W: 20, H: 20, Pix: make([]byte, 20*20*4)}
	for i := 0; i < len(img.Pix); i += 4 { // orange, BGRA
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 22, 115, 249, 255
	}
	orange := rgb{249, 115, 22}
	atEveryScale(t, func(t *testing.T, k float64) {
		sc := core.Screen{W: 1920 / k, H: 1080 / k, Scale: k}
		width := map[int]int{}
		for _, n := range []int{1, 7} {
			st := demo.State(time.Date(2026, 12, 27, 11, 27, 0, 0, time.UTC))
			st.Tray = st.Tray[:0:0]
			for i := range n {
				st.Tray = append(st.Tray, core.TrayItem{ID: fmt.Sprint("t", i), Name: "Program", Icon: img})
			}
			f := scene.Build(core.Settings{Style: core.Bar}, sc, st, core.UI{Open: []string{core.PanelTray}})
			c := mockup(sc.W, sc.H, k, int(260*k))
			plain := c.copy()
			without := f
			without.Surfaces = slices.DeleteFunc(slices.Clone(f.Surfaces), func(s core.Surface) bool { return s.ID == core.PanelTray })
			plain.paint(without, k, look{})
			c.paint(f, k, look{})
			c.keepPicture(t, fmt.Sprintf("tray %d at %v", n, k*100))
			_, panel := find(t, f, "others/glass", k)
			width[n] = panel.w
			if icons := float64(n) * 34 * 34 * k * k; n == 1 && float64(panel.w*panel.h) > 14*icons || n == 7 && float64(panel.w*panel.h) > 4*icons {
				t.Errorf("%d icons at %v: a panel of %d by %d px", n, k, panel.w, panel.h)
			}
			for i := range n {
				_, hit := find(t, f, fmt.Sprint("tray:t", i), k)
				if d := float64(hit.w) - 34*k; math.Abs(d) > 1 {
					t.Errorf("a target is %d px wide at %v", hit.w, k)
				}
				seen, bare := 0, 0
				for y := hit.y; y < hit.y+hit.h; y++ {
					for x := hit.x; x < hit.x+hit.w; x++ {
						switch {
						case c.at(x, y).far(orange) < 12:
							seen++
						case x-hit.x < int(4*k) && c.at(x, y).far(c.at(x+1, y)) < 3:
							bare++
						}
					}
				}
				if side := math.Sqrt(float64(seen)); math.Abs(side-20*k) > 2 {
					t.Errorf("%d icons at %v: one is %.1f px wide, not 20 logical ones", n, k, side)
				}
				if want := int(4*k) * hit.h; bare < want*9/10 {
					t.Errorf("%d icons at %v: something is drawn around one (%d of %d px are the panel)", n, k, bare, want)
				}
			}
			// The panel is there to its edges, and nothing of it beyond them but its shadow.
			mid := panel.y + panel.h/2
			for _, side := range []int{panel.x, panel.x + panel.w - 1} {
				if c.at(side, mid).far(plain.at(side, mid)) < 10 {
					t.Errorf("at %v there is no panel at its edge", k)
				}
			}
			for _, x := range []int{panel.x - 2, panel.x + panel.w + 1} {
				if x >= 0 && x < c.w && c.at(x, mid).max() > plain.at(x, mid).max()+0.01 {
					t.Errorf("at %v something is drawn beside the panel", k)
				}
			}
		}
		if float64(width[1]) > 0.95*float64(width[7]) {
			t.Errorf("at %v one icon has a panel of %d px, seven of %d", k, width[1], width[7])
		}
	})
}

// The quick actions: a round is blue only where its switch is on, tiles stay dark, and nothing behind the panel can be read.
func TestPictureQuick(t *testing.T) {
	blue := rgb{0x3B, 0x82, 0xF6}
	atEveryScale(t, func(t *testing.T, k float64) {
		sc := core.Screen{W: 1920 / k, H: 1080 / k, Scale: k}
		st := demo.State(time.Date(2026, 12, 27, 11, 27, 0, 0, time.UTC))
		f := scene.Build(core.Settings{Style: core.Bar}, sc, st, core.UI{Open: []string{core.PanelActions}})
		desk := mockup(sc.W, sc.H, k, int(560*k))
		for made, l := range map[string]look{"blur": {}, "light": {light: true}, "opaque": {opaque: true}} {
			if made != "blur" && k != 1.25 {
				continue
			}
			c := desk.copy()
			c.paint(f, k, l)
			if made == "blur" {
				c.keepPicture(t, fmt.Sprintf("quick at %v", k*100))
			}
			on, off := 0, 0
			for _, s := range st.Switches {
				if s.Missing {
					continue
				}
				n, b := (*core.Node)(nil), spanPx{}
				for _, su := range f.Surfaces {
					for _, p := range placesOf(su, nil) {
						if p.Key == "sw:"+s.ID+"/o" {
							n, b = find(t, f, p.Key, k)
						}
					}
				}
				if n == nil || b.y+b.h >= c.h {
					continue
				}
				at := c.at(b.x+b.w/2, b.y+max(3, int(4*k))) // between its edge and its icon
				if s.On && !s.Opens {
					if on++; at.far(blue) > 6 {
						t.Errorf("%s at %v: %s is on, and its round is %.0f", made, k, s.ID, at)
					}
				} else if off++; at.far(blue) < 60 || at.max() > 110 {
					t.Errorf("%s at %v: %s is off, and its round is %.0f", made, k, s.ID, at)
				}
				if tile, b := find(t, f, "sw:"+s.ID, k); tile.Mat != core.None {
					if at := c.at(b.x+b.w/2, b.y+int(4*k)); at.max() > 80 {
						t.Errorf("%s at %v: the tile %s is %.0f", made, k, s.ID, at)
					}
				}
			}
			if on < 2 || off < 5 {
				t.Errorf("only %d switches that are on and %d that are off were seen", on, off)
			}
			// Black on white right behind it: lines of text, and what a blur can't take away, two halves of a page.
			for what, page := range map[string]func(x, y int) rgb{
				"text": func(x, y int) rgb {
					if math.Mod(float64(y)/k, 22) < 6 {
						return rgb{}
					}
					return rgb{255, 255, 255}
				},
				"a black and a white half": func(x, y int) rgb {
					if float64(y) < 300*k {
						return rgb{}
					}
					return rgb{255, 255, 255}
				},
			} {
				empty := f
				root := &core.Node{ID: "actions", Mat: core.Frost, Radius: 22, R: core.Rect{W: 120, H: 480}}
				empty.Surfaces = []core.Surface{{ID: core.PanelActions, R: core.Rect{X: 50, Y: 48, W: 120, H: 480}, Root: root}}
				c := newCanvas(int(220*k), int(560*k), page)
				c.paint(empty, k, l)
				lo, hi := rgb{255, 255, 255}, rgb{}
				for y := int(80 * k); y < int(500*k); y++ {
					p := c.at(int(110*k), y)
					if p.luminance() < lo.luminance() {
						lo = p
					}
					if p.luminance() > hi.luminance() {
						hi = p
					}
				}
				if d := contrast(lo, hi); d > 1.3 || made != "blur" && lo != hi {
					t.Errorf("%s at %v: %s behind the frost has %.2f to 1 (%.0f and %.0f)", made, k, what, d, lo, hi)
				}
			}
		}
	})
}
