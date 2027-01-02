// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"errors"
	"fmt"
	"log"
	"math"
	"time"
	"unsafe"

	"orbit/internal/glass/core"
)

var (
	iidCompositor     = guid("B403CA50-7F8C-4E83-985F-CC45060036D8")
	iidCompositor2    = guid("735081DC-5E24-45DA-A38F-E32CC349A9A0")
	iidCompositor3    = guid("C9DD8EF0-6EB1-4E3C-A658-675D9C64D4AB")
	iidCompositor4    = guid("AE47E78A-7910-4425-A482-A05B758ADCE9")
	iidCompositor5    = guid("48EA31AD-7FCD-4076-A79C-90CC4B852C9B")
	iidCompositor6    = guid("7A38B2BD-CEC8-4EEB-830F-D8D07AEDEBC3")
	iidDesktopInterop = guid("29E691FA-4567-4DCA-B319-D0F207EB6807")
	iidCompInterop    = guid("25297D5C-3AD4-4C9C-B5CF-E36A38512330")
	iidTarget         = guid("A1BEA8BA-D726-4663-8129-6B5E7927FFA6")
	iidVisual         = guid("117E202D-A859-4C89-873B-C2AA566788E3")
	iidVisual2        = guid("3052B611-56C3-4C3E-8BF3-F6E1AD473F06")
	iidContainer      = guid("02F6BC74-ED20-4773-AFE6-D49B4A93DB32")
	iidSprite         = guid("08E05581-1AD1-4F97-9757-402D76E4233B")
	iidCompObject     = guid("BCB4AD45-7609-4550-934F-16002A68FDED")
	iidBrush          = guid("AB0D7608-30C0-40E9-B568-B60A6BD1FB46")
	iidClip           = guid("1CCD2A52-CFC7-4ACE-9983-146BB8EB6A3C")
	iidGeometry       = guid("E985217C-6A17-4207-ABD8-5FD3DD612A9D")
	iidAnimation      = guid("464C4C2C-1CAA-4061-9B40-E13FDE1503CA")
	iidKeyFrame       = guid("126E7F22-3AE9-4540-9A8A-DEAE8A4A4A84")
	iidNatural3       = guid("9C17042C-E2CA-45AD-969E-4E78B7B9AD41")
	iidNatural2       = guid("0F3E0B7D-E512-479D-A00C-77C93A30A395")
	iidGradient       = guid("1D9709E0-FFC6-4C0E-A9AB-34144D4C9098")
	iidGradientStops  = guid("BF2E107E-F3DB-56CD-91ED-C1129406D552") // IVector<CompositionColorGradientStop>
	iidRadialGradient = guid("3D3B50C5-E3FA-4CE2-B9FC-3EE12561788F")
	iidSourceFactory  = guid("B3D9F276-ABA3-4724-ACF3-D0397464DB1C")
	iidAsyncInfo      = guid("00000036-0000-0000-C000-000000000046")
)

// compositor is this thread's Windows.UI.Composition.Compositor by its interfaces.
type compositor struct {
	queue                 unsafe.Pointer // DispatcherQueueController
	c, c2, c3, c4, c5, c6 unsafe.Pointer
	desktop, interop      unsafe.Pointer
	ease, swing           unsafe.Pointer              // a fade: most of it at once; the music bars
	backdrop              map[core.Mat]unsafe.Pointer // the glass brushes, shared by every surface
	effect                []*colorEffect              // kept for the compositor, which only has their address
	plain                 bool                        // the colour effect failed: backdrop without it
	still                 bool                        // fades only (Windows' animation effects are off)
	jump                  bool                        // everything is where it goes at once
	now                   func() time.Duration
}

// standStill makes compositors that don't animate, for pictures while the display is off (tests).
var standStill bool

type dispatcherQueueOptions struct{ size, thread, apartment uint32 }

func newCompositor(still bool, now func() time.Duration) *compositor {
	k := &compositor{still: still, jump: standStill, now: now, backdrop: map[core.Mat]unsafe.Pointer{}}
	opt := dispatcherQueueOptions{size: 12, thread: 2} // DQTYPE_THREAD_CURRENT
	hr, _, _ := procCreateDispatcherQueue.Call(uintptr(unsafe.Pointer(&opt)), uintptr(unsafe.Pointer(&k.queue)))
	must("CreateDispatcherQueueController", hr)
	o := activate("Windows.UI.Composition.Compositor")
	defer release(o)
	k.c, k.c2, k.c3 = mustQuery(o, &iidCompositor), mustQuery(o, &iidCompositor2), mustQuery(o, &iidCompositor3)
	k.c4, k.c5, k.c6 = mustQuery(o, &iidCompositor4), mustQuery(o, &iidCompositor5), mustQuery(o, &iidCompositor6)
	k.desktop, k.interop = mustQuery(o, &iidDesktopInterop), mustQuery(o, &iidCompInterop)
	k.ease = newObj("CreateCubicBezierEasingFunction", k.c, 10, vec2(0, 0), vec2(0.4, 1))
	k.swing = newObj("CreateCubicBezierEasingFunction", k.c, 10, vec2(0.2, 0), vec2(0.2, 1))
	return k
}

func (k *compositor) close() {
	for _, b := range k.backdrop {
		release(b)
	}
	release(k.ease, k.swing, k.desktop, k.interop, k.c6, k.c5, k.c4, k.c3, k.c2)
	k.ease, k.swing, k.desktop, k.interop, k.c6, k.c5, k.c4, k.c3, k.c2, k.backdrop = nil, nil, nil, nil, nil, nil, nil, nil, nil, nil
	if k.c != nil {
		if c, err := query(k.c, &iidClosable); err == nil {
			call(c, 6)
			release(c)
		}
		release(k.c)
		k.c = nil
	}
	if k.queue != nil {
		// The queue has a window and events of its own; they go when its shutdown has run on this thread.
		var op unsafe.Pointer
		if call(k.queue, 7, uintptr(unsafe.Pointer(&op))); op != nil {
			if info, err := query(op, &iidAsyncInfo); err == nil {
				var status uint32
				for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
					pump()
					if call(info, 7, uintptr(unsafe.Pointer(&status))); status != 0 {
						break
					}
				}
				release(info)
			}
			release(op)
		}
		release(k.queue)
	}
	*k = compositor{}
}

var iidClosable = guid("30D5A829-7FA4-4026-83BB-D75BAE4EA99E")

// ---- visuals -------------------------------------------------------------------------------------------

// visual is one Visual with the animations it is in.
type visual struct {
	k               *compositor
	v, obj          unsafe.Pointer // IVisual, ICompositionObject
	kids            unsafe.Pointer // IVisualCollection, once asked for
	sprite          unsafe.Pointer // ISpriteVisual of a sprite
	pos, size, zoom mover
	cx, cy          float64 // what it grows around
	lit             bool    // a sheen that is on
	faded           bool    // its opacity is an animation's
}

func (k *compositor) wrap(o unsafe.Pointer) *visual {
	defer release(o)
	return &visual{k: k, v: mustQuery(o, &iidVisual), obj: mustQuery(o, &iidCompObject)}
}

func (k *compositor) container() *visual { return k.wrap(newObj("CreateContainerVisual", k.c, 9)) }

// spriteOf makes a visual that shows brush; it doesn't keep the brush.
func (k *compositor) spriteOf(brush unsafe.Pointer) *visual {
	o := newObj("CreateSpriteVisual", k.c, 22)
	s := mustQuery(o, &iidSprite)
	v := k.wrap(o)
	v.sprite = s
	v.setBrush(brush)
	return v
}

func (v *visual) setBrush(brush unsafe.Pointer) {
	if brush == nil {
		must("SetBrush", call(v.sprite, 7, 0))
		return
	}
	b := mustQuery(brush, &iidBrush)
	must("SetBrush", call(v.sprite, 7, uintptr(b)))
	release(b)
}

func (v *visual) free() {
	if v == nil || v.v == nil {
		return
	}
	if v.kids != nil {
		call(v.kids, 12) // RemoveAll
	}
	release(v.kids, v.sprite, v.obj, v.v)
	*v = visual{}
}

func (v *visual) children() unsafe.Pointer {
	if v.kids == nil {
		c := mustQuery(v.v, &iidContainer)
		v.kids = newObj("Children", c, 6)
		release(c)
	}
	return v.kids
}

func (v *visual) add(kid *visual)    { must("InsertAtTop", call(v.children(), 9, uintptr(kid.v))) }
func (v *visual) remove(kid *visual) { call(v.children(), 11, uintptr(kid.v)) }

func (v *visual) setOffset(x, y float64) {
	v.stop(&v.pos, "Offset")
	v.pos.set(x, y)
	p := [3]float32{float32(x), float32(y)}
	must("SetOffset", call(v.v, 21, uintptr(unsafe.Pointer(&p))))
}

func (v *visual) setSize(w, h float64) {
	v.stop(&v.size, "Size")
	v.size.set(w, h)
	must("SetSize", call(v.v, 36, vec2(w, h)))
}

func (v *visual) setZoom(s float64) {
	v.stop(&v.zoom, "Scale")
	v.zoom.set(s, s)
	p := [3]float32{float32(s), float32(s), 1}
	must("SetScale", call(v.v, 34, uintptr(unsafe.Pointer(&p))))
}

func (v *visual) setCenter(x, y float64) {
	v.cx, v.cy = x, y
	p := [3]float32{float32(x), float32(y)}
	must("SetCenterPoint", call(v.v, 13, uintptr(unsafe.Pointer(&p))))
}

func (v *visual) setOpacity(a float64) {
	if v.faded {
		call(v.obj, 10, name("Opacity"))
		v.faded = false
	}
	must("SetOpacity", call(v.v, 23, f32(a)))
}

// fill makes the visual as big as its parent, plus dw and dh px.
func (v *visual) fill(dw, dh float64) {
	v2 := mustQuery(v.v, &iidVisual2)
	must("SetRelativeSizeAdjustment", call(v2, 11, vec2(1, 1)))
	release(v2)
	must("SetSize", call(v.v, 36, vec2(dw, dh)))
}

func (v *visual) setClip(clip unsafe.Pointer) {
	if clip == nil {
		must("SetClip", call(v.v, 15, 0))
		return
	}
	c := mustQuery(clip, &iidClip)
	must("SetClip", call(v.v, 15, uintptr(c)))
	release(c)
}

// roundClip cuts v to a rounded box that stays as big as of, also while of's size is animated. The box begins up px above of.
func (v *visual) roundClip(of *visual, radius, up float64) {
	k := v.k
	g := newObj("CreateRoundedRectangleGeometry", k.c5, 20)
	must("SetCornerRadius", call(g, 7, vec2(radius, radius)))
	w, h := of.size.goal()
	must("SetSize", call(g, 11, vec2(w, h+up))) // until the compositor's next frame has worked it out
	ex := name("of.Size")
	if up != 0 {
		must("SetOffset", call(g, 9, vec2(0, -up)))
		ex = name(fmt.Sprintf("Vector2(of.Size.X, of.Size.Y + %d)", int(up)))
	}
	a := newObj("CreateExpressionAnimation", k.c, 14, ex)
	anim, obj := mustQuery(a, &iidAnimation), mustQuery(g, &iidCompObject)
	must("SetReferenceParameter", call(anim, 12, name("of"), uintptr(of.obj)))
	must("StartAnimation Size", call(obj, 9, name("Size"), uintptr(anim)))
	geo := mustQuery(g, &iidGeometry)
	c := newObj("CreateGeometricClip", k.c6, 7, uintptr(geo))
	v.setClip(c)
	release(c, geo, obj, anim, a, g)
}

// ---- movement ------------------------------------------------------------------------------------------

// mover follows one animated property (Offset, Size or Scale): where it is now, so that a new goal sets off from
// there with the speed it has.
type mover struct {
	x, y core.Spring
	at   time.Duration
	rest bool // set, not animated
	any  bool
}

func (m *mover) set(x, y float64) {
	m.x, m.y = core.Spring{From: x, To: x}, core.Spring{From: y, To: y}
	m.rest, m.any = true, true
}

func (m *mover) goal() (x, y float64) { return m.x.To, m.y.To }

func (m *mover) moving(now time.Duration, eps float64) bool {
	return !m.rest && now-m.at < max(m.x.Settle(eps), m.y.Settle(eps))
}

// rests is when the property stands within eps of its goal (0: it does).
func (m *mover) rests(eps float64) time.Duration {
	if m.rest || !m.any {
		return 0
	}
	return m.at + max(m.x.Stands(eps), m.y.Stands(eps))
}

func (v *visual) stop(m *mover, prop string) {
	if !m.rest && m.any {
		call(v.obj, 10, name(prop))
	}
}

func (v *visual) moveTo(x, y float64, f core.Feel) { v.spring(&v.pos, "Offset", x, y, f, 0.1) }
func (v *visual) sizeTo(w, h float64, f core.Feel) { v.spring(&v.size, "Size", w, h, f, 0.1) }
func (v *visual) zoomTo(s float64, f core.Feel)    { v.spring(&v.zoom, "Scale", s, s, f, 0.001) }

func (v *visual) spring(m *mover, prop string, x, y float64, f core.Feel, eps float64) {
	if gx, gy := m.goal(); m.any && gx == x && gy == y {
		return
	}
	k := v.k
	if k.still || k.jump || !m.any {
		switch prop {
		case "Offset":
			v.setOffset(x, y)
		case "Size":
			v.setSize(x, y)
		default:
			v.setZoom(x)
		}
		return
	}
	now := k.now()
	if m.moving(now, eps) {
		t := now - m.at
		m.x, m.y = m.x.Turn(t, x), m.y.Turn(t, y)
	} else {
		m.x, m.y = core.Spring{From: m.x.To, To: x}, core.Spring{From: m.y.To, To: y}
	}
	m.x.Period, m.x.Damping = f.Period, f.Damping
	m.y.Period, m.y.Damping = f.Period, f.Damping
	m.at, m.rest = now, false

	slot, iid, ref := 11, &iidNatural3, ref3()
	ref.v = [3]float32{float32(x), float32(y), 0}
	if prop == "Scale" {
		ref.v[2] = 1
	}
	if prop == "Size" {
		slot, iid, ref = 10, &iidNatural2, ref2()
		ref.v = [3]float32{float32(x), float32(y)}
	}
	a := newObj("CreateSpringAnimation", k.c4, slot) // its own interface: damping ratio and period
	must("SetDampingRatio", call(a, 7, f32(f.Damping)))
	must("SetPeriod", call(a, 9, uintptr(springPeriod(f)/100))) // TimeSpan: 100 ns
	n := mustQuery(a, iid)
	must("SetFinalValue", call(n, 7, uintptr(unsafe.Pointer(ref))))
	if prop == "Size" {
		must("SetInitialVelocity", call(n, 11, vec2(m.x.V0, m.y.V0)))
	} else {
		vel := [3]float32{float32(m.x.V0), float32(m.y.V0)}
		must("SetInitialVelocity", call(n, 11, uintptr(unsafe.Pointer(&vel))))
	}
	v.start(a, prop)
	release(n, a)
}

// springPeriod is what the compositor has to be told. Its documentation calls Period the time of one swing, but it takes
// it as the time of one radian: a spring given the time of a swing is 2 pi times too slow. TestSpringOnScreen holds the two
// together.
func springPeriod(f core.Feel) time.Duration {
	return time.Duration(float64(f.Period) / (2 * math.Pi))
}

func (v *visual) start(animation unsafe.Pointer, prop string) {
	a := mustQuery(animation, &iidAnimation)
	must("StartAnimation "+prop, call(v.obj, 9, name(prop), uintptr(a)))
	release(a)
}

// fadeTo changes the opacity from what it is now.
func (v *visual) fadeTo(a float64, d time.Duration) time.Duration {
	k := v.k
	if k.still {
		d = min(d, core.FadeStill)
	}
	if k.jump {
		v.setOpacity(a)
		return 0
	}
	an := newObj("CreateScalarKeyFrameAnimation", k.c, 20)
	must("InsertKeyFrame", call(an, 7, f32(1), f32(a), uintptr(k.ease)))
	kf := mustQuery(an, &iidKeyFrame)
	must("SetDuration", call(kf, 9, uintptr(d/100)))
	v.faded = true
	v.start(an, "Opacity")
	release(kf, an)
	return d
}

// sway moves a property up and down for ever: the music bars. The compositor does it alone.
func (v *visual) sway(prop string, from, to float64, d, delay time.Duration) {
	an := newObj("CreateScalarKeyFrameAnimation", v.k.c, 20)
	must("InsertKeyFrame", call(an, 6, f32(0), f32(from)))
	must("InsertKeyFrame", call(an, 7, f32(0.5), f32(to), uintptr(v.k.swing)))
	must("InsertKeyFrame", call(an, 7, f32(1), f32(from), uintptr(v.k.swing)))
	kf := mustQuery(an, &iidKeyFrame)
	must("SetDuration", call(kf, 9, uintptr(d/100)))
	must("SetIterationBehavior", call(kf, 11, 1)) // Forever
	must("SetDelayTime", call(kf, 7, uintptr(delay/100)))
	v.start(an, prop)
	release(kf, an)
}

func (v *visual) halt(prop string) { call(v.obj, 10, name(prop)) }

// ---- brushes -------------------------------------------------------------------------------------------

// color is a Windows.UI.Color (A, R, G, B in memory) from 0xAARRGGBB.
func color(argb uint32) uintptr {
	return uintptr(argb>>24 | argb>>8&0xFF00 | argb<<8&0xFF0000 | argb<<24)
}

func (k *compositor) colorBrush(argb uint32) unsafe.Pointer {
	return newObj("CreateColorBrush", k.c, 8, color(argb))
}

func (k *compositor) stops(brush unsafe.Pointer, ss []stop) {
	g := mustQuery(brush, &iidGradient)
	col := newObj("ColorStops", g, 10)
	vec := mustQuery(col, &iidGradientStops)
	for _, s := range ss {
		o := newObj("CreateColorGradientStop", k.c4, 7, f32(s.at), color(s.argb))
		must("Append", call(vec, 13, uintptr(o)))
		release(o)
	}
	release(vec, col, g)
}

// gradient is a linear gradient across the whole visual, by CSS' angle: 135 is from the top left corner.
func (k *compositor) gradient(degrees float64, ss ...stop) unsafe.Pointer {
	b := newObj("CreateLinearGradientBrush", k.c4, 8)
	sin, cos := math.Sincos(degrees * math.Pi / 180)
	r := (math.Abs(sin) + math.Abs(cos)) / 2
	must("SetStartPoint", call(b, 9, vec2(0.5-sin*r, 0.5+cos*r)))
	must("SetEndPoint", call(b, 7, vec2(0.5+sin*r, 0.5-cos*r)))
	k.stops(b, ss)
	return b
}

// spot is a round gradient that ends at the visual's edges.
func (k *compositor) spot(ss ...stop) unsafe.Pointer {
	c := mustQuery(k.c, &iidWithRadial)
	b := newObj("CreateRadialGradientBrush", c, 6)
	release(c)
	k.stops(b, ss)
	return b
}

var iidWithRadial = guid("98B9C1A7-8E71-4B53-B4A8-69BA5D19DC5B")

// masked shows source only where mask is.
func (k *compositor) masked(source, mask unsafe.Pointer) unsafe.Pointer {
	b := newObj("CreateMaskBrush", k.c2, 13)
	s, m := mustQuery(source, &iidBrush), mustQuery(mask, &iidBrush)
	must("SetMask", call(b, 7, uintptr(m)))
	must("SetSource", call(b, 9, uintptr(s)))
	release(s, m)
	return b
}

func (k *compositor) nineBrush(source unsafe.Pointer, x, y int) unsafe.Pointer {
	b := newObj("CreateNineGridBrush", k.c2, 14)
	s := mustQuery(source, &iidBrush)
	must("SetSource", call(b, 21, uintptr(s)))
	release(s)
	h, v := f32(float64(x)), f32(float64(y))
	must("SetInsets", call(b, 27, h, v, h, v)) // left, top, right, bottom
	return b
}

// behind is the live desktop behind the window, blurred by Windows and toned; the plain blur when the effect can't
// be made. It belongs to the compositor.
func (k *compositor) behind(m core.Mat) unsafe.Pointer {
	if b := k.backdrop[m]; b != nil {
		return b
	}
	host := newObj("CreateHostBackdropBrush", k.c3, 6)
	b, err := k.toned(host, tone[m])
	if err != nil {
		if !k.plain {
			log.Printf("glass: no colour effect, plain glass: %v", err)
		}
		k.plain = true
		b = host
	} else {
		release(host)
	}
	k.backdrop[m] = b
	return b
}

func (k *compositor) toned(host unsafe.Pointer, t [3]float64) (b unsafe.Pointer, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(error)
			if !ok {
				panic(r)
			}
			err = asError(e)
		}
	}()
	f := factory("Windows.UI.Composition.CompositionEffectSourceParameter", &iidSourceFactory)
	param := newObj("CompositionEffectSourceParameter", f, 6, name("behind"))
	release(f)
	defer release(param)
	vt := effectVtbls()
	e := &colorEffect{vtbl: vt[0], interop: vt[1], matrix: glassMatrix(t[0], t[1], t[2]), source: param}
	k.effect = append(k.effect, e)
	ef := newObj("CreateEffectFactory", k.c, 11, uintptr(unsafe.Pointer(e)))
	defer release(ef)
	eb := newObj("CreateBrush", ef, 6)
	hb := mustQuery(host, &iidBrush)
	hr := call(eb, 7, name("behind"), uintptr(hb))
	release(hb)
	if err := check("SetSourceParameter", hr); err != nil {
		release(eb)
		return nil, errors.Join(err)
	}
	return eb, nil
}
