// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"fmt"
	"math"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
)

// ink turns text and pictures into composition surfaces: each is drawn once and then belongs to the compositor. A
// small Direct3D device does it, on the graphics card or, without one, in software.

var (
	procD3D11CreateDevice   = d3d11.NewProc("D3D11CreateDevice")
	procD2D1CreateFactory   = d2d1.NewProc("D2D1CreateFactory")
	procDWriteCreateFactory = dwrite.NewProc("DWriteCreateFactory")

	iidDXGIDevice      = guid("54EC77FA-1377-44E6-8C32-88FD5F44C84C")
	iidD2DFactory1     = guid("BB12D362-DAEE-4B9A-AA1D-14BA401CFA1F")
	iidD2DContext      = guid("E8F7FE7A-191C-466D-AD95-975678BDA998")
	iidDWriteFactory   = guid("B859EE5A-D838-4B5B-A2E8-1ADC7D93DB48")
	iidTextLayout1     = guid("9064D822-80A7-465C-A986-DF65F78B8FEB")
	iidGraphicsDevice2 = guid("0FB8BDF6-C0F0-4BCC-9FB8-084982490D7D")
	iidDrawInterop     = guid("FD04E6E3-FE0C-4C3C-AB19-A07601A576EE")
	iidSurface         = guid("1527540D-42C7-47A6-A408-668F79A90DFB")
)

// tex is one drawn picture and its brush.
type tex struct {
	brush unsafe.Pointer // CompositionSurfaceBrush; nil: nothing to draw
	w, h  int
	nine  unsafe.Pointer // its CompositionNineGridBrush
	left  float64        // text: from the layout's edge to the picture's, px
	wide  float64        // text: width of what is written, px
	refs  int
	used  uint64
}

func (t *tex) bytes() int { return t.w * t.h * 4 }

// spareInk is how much drawn ink stays for later when nothing shows it.
const spareInk = 3 << 20

type ink struct {
	k        *compositor
	software bool
	d3d      unsafe.Pointer
	d2       unsafe.Pointer // ID2D1Device
	gd       unsafe.Pointer // ICompositionGraphicsDevice2
	gd1      unsafe.Pointer
	dw       unsafe.Pointer // IDWriteFactory
	fonts    [2]string      // for text, for large text
	formats  map[formatKey]unsafe.Pointer
	cache    map[string]*tex
	tick     uint64
	spare    int // bytes of cached pictures nothing shows

	until time.Duration // text, icons and pictures that aren't drawn yet wait for a later turn after this; 0: draw all
	short bool          // one had to wait

	work  *core.Work // the thread's, for the record
	edits int        // of all stages so far
	drawn int        // pictures made
}

type formatKey struct {
	size   float32
	weight uint32
}

func newInk(k *compositor, software bool) (_ *ink, err error) {
	i := &ink{k: k, formats: map[formatKey]unsafe.Pointer{}, cache: map[string]*tex{}}
	defer func() {
		if r := recover(); r != nil {
			i.close()
			e, ok := r.(error)
			if !ok {
				panic(r)
			}
			err = e
		}
	}()
	// Software is as fast as the graphics card for this little drawing (first openings 25 to 50 ms against 17 to 67) and
	// spares its driver's memory in this process, some 50 MB.
	kinds := []uintptr{5, 1} // D3D_DRIVER_TYPE_WARP, HARDWARE
	if !software {
		kinds = []uintptr{1, 5}
	}
	var hr uintptr
	for _, kind := range kinds {
		const bgra, sdk = 0x20, 7
		hr, _, _ = procD3D11CreateDevice.Call(0, kind, 0, bgra, 0, 0, sdk, uintptr(unsafe.Pointer(&i.d3d)), 0, 0)
		if int32(hr) >= 0 {
			i.software = kind == 5
			break
		}
	}
	must("D3D11CreateDevice", hr)
	dxgi := mustQuery(i.d3d, &iidDXGIDevice)
	defer release(dxgi)
	var f unsafe.Pointer
	hr, _, _ = procD2D1CreateFactory.Call(1, uintptr(unsafe.Pointer(&iidD2DFactory1)), 0, uintptr(unsafe.Pointer(&f)))
	must("D2D1CreateFactory", hr)
	i.d2 = newObj("ID2D1Factory1.CreateDevice", f, 17, uintptr(dxgi))
	release(f)
	i.gd1 = newObj("CreateGraphicsDevice", k.interop, 5, uintptr(i.d2))
	i.gd = mustQuery(i.gd1, &iidGraphicsDevice2)
	hr, _, _ = procDWriteCreateFactory.Call(0, uintptr(unsafe.Pointer(&iidDWriteFactory)), uintptr(unsafe.Pointer(&i.dw)))
	must("DWriteCreateFactory", hr)
	i.fonts = [2]string{i.font("Segoe UI Variable Text"), i.font("Segoe UI Variable Display")}
	return i, nil
}

// font gives the family if this PC has it (Windows 11), else Segoe UI.
func (i *ink) font(family string) string {
	var col unsafe.Pointer
	if hr := call(i.dw, 3, uintptr(unsafe.Pointer(&col)), 0); int32(hr) < 0 || col == nil {
		return "Segoe UI"
	}
	defer release(col)
	var at, has uint32
	hr := call(col, 5, uintptr(unsafe.Pointer(wide(family))), uintptr(unsafe.Pointer(&at)), uintptr(unsafe.Pointer(&has)))
	if int32(hr) < 0 || has == 0 {
		return "Segoe UI"
	}
	return family
}

func (i *ink) close() {
	for _, t := range i.cache {
		release(t.nine, t.brush)
	}
	for _, f := range i.formats {
		release(f)
	}
	release(i.gd, i.gd1, i.dw, i.d2, i.d3d)
	*i = ink{}
}

// take gives the picture for key, drawn by draw if it isn't there yet. Every take needs a drop.
func (i *ink) take(key string, draw func() *tex) *tex {
	i.tick++
	t := i.cache[key]
	if t == nil {
		if i.work != nil {
			defer i.work.Enter(i.work.Enter(core.PhaseInk))
		}
		i.drawn++
		t = draw()
		i.cache[key] = t
	} else if t.refs == 0 {
		i.spare -= t.bytes()
	}
	t.refs++
	t.used = i.tick
	return t
}

// later is take for what may come a moment after the rest. A movement never waits for it.
func (i *ink) later(key string, draw func() *tex) *tex {
	if i.until != 0 && i.cache[key] == nil && clock() >= i.until {
		i.short = true
		return &tex{refs: 1}
	}
	return i.take(key, draw)
}

func (i *ink) drop(t *tex) {
	if t == nil || i.cache == nil {
		return
	}
	if t.refs--; t.refs > 0 {
		return
	}
	i.spare += t.bytes()
	for i.spare > spareInk {
		var old string
		for k, c := range i.cache {
			if c.refs == 0 && (old == "" || c.used < i.cache[old].used) {
				old = k
			}
		}
		if old == "" {
			break
		}
		c := i.cache[old]
		i.spare -= c.bytes()
		release(c.nine, c.brush)
		delete(i.cache, old)
	}
}

// draw makes a surface of w by h px and lets paint draw on it with an ID2D1DeviceContext.
func (i *ink) draw(w, h int, paint func(dc unsafe.Pointer)) unsafe.Pointer {
	w, h = max(w, 1), max(h, 1)
	const bgra8, premultiplied = 87, 1
	s := newObj("CreateDrawingSurface2", i.gd, 6, uintptr(uint32(w))|uintptr(uint32(h))<<32, bgra8, premultiplied)
	defer release(s)
	in := mustQuery(s, &iidDrawInterop)
	defer release(in)
	var dc unsafe.Pointer
	var at struct{ x, y int32 }
	must("BeginDraw", call(in, 3, 0, uintptr(unsafe.Pointer(&iidD2DContext)), uintptr(unsafe.Pointer(&dc)), uintptr(unsafe.Pointer(&at))))
	call(dc, 51, f32(96), f32(96)) // SetDpi
	m := [6]float32{1, 0, 0, 1, float32(at.x), float32(at.y)}
	call(dc, 30, uintptr(unsafe.Pointer(&m))) // SetTransform: the surface is a part of a bigger one
	var clear [4]float32
	call(dc, 47, uintptr(unsafe.Pointer(&clear)))
	paint(dc)
	release(dc)
	must("EndDraw", call(in, 4))
	is := mustQuery(s, &iidSurface)
	defer release(is)
	b := newObj("CreateSurfaceBrush", i.k.c, 24, uintptr(is))
	must("SetStretch", call(b, 11, 1)) // Fill
	return b
}

type d2dRect struct{ l, t, r, b float32 }

type d2dPixels struct {
	format, alpha uint32
	dpiX, dpiY    float32
}

// upload makes a tex of a picture drawn in Go.
func (i *ink) upload(p pic) *tex {
	t := &tex{w: p.w, h: p.h}
	if p.w <= 0 || p.h <= 0 {
		return t
	}
	t.brush = i.draw(p.w, p.h, func(dc unsafe.Pointer) {
		props := d2dPixels{87, 1, 96, 96}
		bmp := newObj("CreateBitmap", dc, 4, uintptr(uint32(p.w))|uintptr(uint32(p.h))<<32, uintptr(unsafe.Pointer(&p.pix[0])),
			uintptr(p.w*4), uintptr(unsafe.Pointer(&props)))
		r := d2dRect{0, 0, float32(p.w), float32(p.h)}
		call(dc, 26, uintptr(bmp), uintptr(unsafe.Pointer(&r)), f32(1), 0, 0) // DrawBitmap, one to one
		release(bmp)
	})
	return t
}

func (i *ink) picture(key string, draw func() pic) *tex {
	return i.take(key, func() *tex { return i.upload(draw()) })
}

func (i *ink) laterPicture(key string, draw func() pic) *tex {
	return i.later(key, func() *tex { return i.upload(draw()) })
}

// nineOf is a picture whose brush stretches its middle.
func (i *ink) nineOf(key string, draw func() nine) *tex {
	return i.take(key, func() *tex {
		n := draw()
		t := i.upload(n.pic)
		t.nine = i.k.nineBrush(t.brush, n.x, n.y)
		return t
	})
}

func (i *ink) round(r int) *tex {
	return i.nineOf(fmt.Sprintf("round|%d", r), func() nine { return roundMask(r) })
}

func (i *ink) ring(r int, w float64) *tex {
	return i.nineOf(fmt.Sprintf("ring|%d|%.2f", r, w), func() nine { return ringMask(r, w) })
}

func (i *ink) icon(name string, size int, stroke float64, argb uint32) *tex {
	return i.laterPicture(fmt.Sprintf("icon|%s|%d|%.2f|%08x", name, size, stroke, argb), func() pic {
		return drawIcon(name, size, stroke, argb)
	})
}

func (i *ink) image(img *core.Image, w, h int) *tex {
	id := img.Key
	if id == "" {
		id = fmt.Sprintf("%p", img)
	}
	return i.laterPicture(fmt.Sprintf("image|%s|%d|%d", id, w, h), func() pic { return scaleImage(img, w, h) })
}

// ---- text ----------------------------------------------------------------------------------------------

type textMetrics struct {
	left, top, width, widthTrailing, height, layoutW, layoutH float32
	depth, lines                                              uint32
}

// words draws a text node's text into a box w px wide. A single line is cut with an ellipsis where it ends.
func (i *ink) words(n *core.Node, w, scale float64) *tex {
	size, weight, argb := n.Size, n.Weight, n.Color
	if size == 0 {
		size = 13
	}
	if weight == 0 {
		weight = 400
	}
	if argb == 0 {
		argb = 0xFFFFFFFF
	}
	lines, align := max(n.Lines, 1), n.Align
	if lines == 1 {
		align = core.Left // the sprite is placed, not the text in it
	}
	w = math.Ceil(w)
	key := fmt.Sprintf("text|%s|%.2f|%.0f|%08x|%d|%d|%.3f|%.0f|%.2f", n.Text, size, weight, argb, lines, align, n.Spacing, w, scale)
	return i.later(key, func() *tex {
		if n.Text == "" || w < 1 {
			return &tex{}
		}
		l := i.layout(n, size, weight, w, scale, lines, align)
		defer release(l)
		var m textMetrics
		must("GetMetrics", call(l, 60, uintptr(unsafe.Pointer(&m))))
		// 2 px around: letters reach over their box.
		const over = 2
		t := &tex{left: math.Floor(float64(m.left)) - over, wide: float64(m.widthTrailing)}
		t.w = int(math.Ceil(float64(m.left+m.width))-math.Floor(float64(m.left))) + 2*over
		t.h = int(math.Ceil(float64(m.height)))
		t.brush = i.draw(t.w, t.h, func(dc unsafe.Pointer) {
			c := [4]float32{float32(argb>>16&0xFF) / 255, float32(argb>>8&0xFF) / 255, float32(argb&0xFF) / 255, float32(argb>>24) / 255}
			b := newObj("CreateSolidColorBrush", dc, 8, uintptr(unsafe.Pointer(&c)), 0)
			const grey, colorFonts = 2, 4
			call(dc, 34, grey) // the compositor blends it over anything: no ClearType
			call(dc, 28, vec2(-t.left, 0), uintptr(l), uintptr(b), colorFonts)
			release(b)
		})
		return t
	})
}

func (i *ink) layout(n *core.Node, size, weight, w, scale float64, lines int, align core.Align) unsafe.Pointer {
	k := formatKey{float32(size * scale), uint32(weight)}
	f := i.formats[k]
	if f == nil {
		if len(i.formats) > 64 {
			for k, f := range i.formats {
				release(f)
				delete(i.formats, k)
			}
		}
		family := i.fonts[0]
		if size >= 20 {
			family = i.fonts[1]
		}
		f = newObj("CreateTextFormat", i.dw, 15, uintptr(unsafe.Pointer(wide(family))), 0, uintptr(k.weight), 0, 5,
			f32(float64(k.size)), uintptr(unsafe.Pointer(wide(""))))
		i.formats[k] = f
	}
	u, err := windows.UTF16FromString(n.Text)
	if err != nil {
		u = windows.StringToUTF16("\uFFFD")
	}
	const tall = 1e5
	l := newObj("CreateTextLayout", i.dw, 18, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(f), f32(w), f32(tall))
	sign := newObj("CreateEllipsisTrimmingSign", i.dw, 20, uintptr(l))
	defer release(sign)
	trim := [3]uint32{1} // at characters
	call(l, 9, uintptr(unsafe.Pointer(&trim)), uintptr(sign))
	switch align { // DWRITE_TEXT_ALIGNMENT: leading, trailing, center
	case core.Center:
		call(l, 3, 2)
	case core.Right:
		call(l, 3, 1)
	}
	if n.Spacing != 0 {
		if l1, err := query(l, &iidTextLayout1); err == nil {
			call(l1, 69, 0, f32(n.Spacing*size*scale), 0, uintptr(uint32(len(u)-1))<<32)
			release(l1)
		}
	}
	if lines == 1 {
		call(l, 5, 1) // no wrapping
		return l
	}
	// Cut after the last line that is wanted: the height it takes, then only as much room as that.
	var count uint32
	call(l, 59, 0, 0, uintptr(unsafe.Pointer(&count)))
	if int(count) > lines {
		type lineMetrics struct {
			length, trailing, newline uint32
			height, baseline          float32
			trimmed                   uint32
		}
		ms := make([]lineMetrics, count)
		must("GetLineMetrics", call(l, 59, uintptr(unsafe.Pointer(&ms[0])), uintptr(count), uintptr(unsafe.Pointer(&count))))
		h := 0.0
		for _, m := range ms[:lines] {
			h += float64(m.height)
		}
		call(l, 29, f32(h+0.5)) // SetMaxHeight
	}
	return l
}
