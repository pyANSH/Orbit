// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"fmt"
	"math"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// COM and WinRT through raw vtables, as platform/winrt_windows.go does. Slots are from the Windows SDK's headers and
// Windows.UI.winmd; 0 to 2 are IUnknown, WinRT interfaces start at 6.
//
// Fractional arguments go in floating point registers. Go's syscalls copy the first four arguments there on x64,
// and further ones are on the stack for everyone, so their bits can be passed as integers; structs of 8 bytes and
// less travel as integers, bigger ones by address. None of that holds on ARM, hence the build tag.

var (
	combase  = windows.NewLazySystemDLL("combase.dll")
	coremsg  = windows.NewLazySystemDLL("coremessaging.dll")
	d3d11    = windows.NewLazySystemDLL("d3d11.dll")
	d2d1     = windows.NewLazySystemDLL("d2d1.dll")
	dwrite   = windows.NewLazySystemDLL("dwrite.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	wtsapi32 = windows.NewLazySystemDLL("wtsapi32.dll")
	psapi    = windows.NewLazySystemDLL("psapi.dll")
	shcore   = windows.NewLazySystemDLL("shcore.dll")

	procRoInitialize           = combase.NewProc("RoInitialize")
	procRoUninitialize         = combase.NewProc("RoUninitialize")
	procRoActivateInstance     = combase.NewProc("RoActivateInstance")
	procRoGetActivationFactory = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString    = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString    = combase.NewProc("WindowsDeleteString")
	procCreateDispatcherQueue  = coremsg.NewProc("CreateDispatcherQueueController")
)

func guid(s string) windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err)
	}
	return g
}

const (
	eNoInterface = 0x80004002
	eBounds      = 0x8000000B
	eInvalidArg  = 0x80070057
)

// hresult is a failed COM call.
type hresult struct {
	what string
	hr   uint32
}

func (e hresult) Error() string {
	return fmt.Sprintf("%s: %v (0x%08X)", e.what, syscall.Errno(e.hr), e.hr)
}

// lost says whether the graphics device went away: the driver was updated or reset. It is made again then.
func (e hresult) lost() bool {
	switch e.hr {
	case 0x887A0005, 0x887A0006, 0x887A0007, 0x887A0020, 0x8899000C: // DXGI removed, hung, reset, internal; D2D recreate target
		return true
	}
	return false
}

func check(what string, hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	return hresult{what, uint32(hr)}
}

// must ends the drawing at the first call that fails; the UI thread's loop recovers.
func must(what string, hr uintptr) {
	if err := check(what, hr); err != nil {
		panic(err)
	}
}

// call calls a COM method. Pointers in args stay put until it returns.
//
//go:uintptrescapes
func call(obj unsafe.Pointer, slot int, args ...uintptr) uintptr {
	fn := *(*uintptr)(unsafe.Add(*(*unsafe.Pointer)(obj), slot*8))
	var a [12]uintptr
	a[0] = uintptr(obj)
	n := 1 + copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n]...)
	return r
}

func release(objs ...unsafe.Pointer) {
	for _, o := range objs {
		if o != nil {
			call(o, 2)
		}
	}
}

func query(obj unsafe.Pointer, iid *windows.GUID) (unsafe.Pointer, error) {
	var out unsafe.Pointer
	hr := call(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, check("QueryInterface "+iid.String(), hr)
}

func mustQuery(obj unsafe.Pointer, iid *windows.GUID) unsafe.Pointer {
	p, err := query(obj, iid)
	if err != nil {
		panic(err)
	}
	return p
}

// newObj calls a method whose last argument takes the new object.
//
//go:uintptrescapes
func newObj(what string, obj unsafe.Pointer, slot int, args ...uintptr) unsafe.Pointer {
	var out unsafe.Pointer
	must(what, callOut(obj, slot, args, uintptr(unsafe.Pointer(&out))))
	return out
}

// callOut is call with one more argument. The object goes on the heap that way: a method may call back into Go,
// which can move this goroutine's stack while Windows holds the address.
//
//go:uintptrescapes
func callOut(obj unsafe.Pointer, slot int, args []uintptr, out uintptr) uintptr {
	var a [10]uintptr
	n := copy(a[:9], args)
	a[n] = out
	return call(obj, slot, a[:n+1]...)
}

func f32(v float64) uintptr { return uintptr(math.Float32bits(float32(v))) }

// vec2 is a Vector2, D2D1_POINT_2F or Size by value.
func vec2(x, y float64) uintptr { return f32(x) | f32(y)<<32 }

type hstring uintptr

func newHString(s string) hstring {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		panic(err)
	}
	var h hstring
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	must("WindowsCreateString", hr)
	return h
}

func (h hstring) free() { procWindowsDeleteString.Call(uintptr(h)) }

// names are the property names the animations use, made once for the whole process.
var names sync.Map

func name(s string) uintptr {
	if h, ok := names.Load(s); ok {
		return uintptr(h.(hstring))
	}
	h, had := names.LoadOrStore(s, newHString(s))
	_ = had // the loser of a race leaks one string; only the UI thread comes here
	return uintptr(h.(hstring))
}

func activate(class string) unsafe.Pointer {
	h := newHString(class)
	defer h.free()
	var out unsafe.Pointer
	hr, _, _ := procRoActivateInstance.Call(uintptr(h), uintptr(unsafe.Pointer(&out)))
	must("RoActivateInstance "+class, hr)
	return out
}

func factory(class string, iid *windows.GUID) unsafe.Pointer {
	h := newHString(class)
	defer h.free()
	var out unsafe.Pointer
	hr, _, _ := procRoGetActivationFactory.Call(uintptr(h), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	must("RoGetActivationFactory "+class, hr)
	return out
}

func wide(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return new(uint16)
	}
	return p
}

// ---- objects implemented here --------------------------------------------------------------------------

var (
	iidIUnknown     = guid("00000000-0000-0000-C000-000000000046")
	iidIInspectable = guid("AF86E2E0-B12D-4C6A-9C5A-D7AA65101E90")
	iidIAgileObject = guid("94EA2B94-E9CC-49E0-C0FF-EE64CA8F5B90")
	iidRefVector3   = guid("1EE770FF-C954-59CA-A754-6199A9BE282C") // IReference<Vector3>
	iidRefVector2   = guid("48F6A69E-8465-57AE-9400-9764087F65AD") // IReference<Vector2>
)

// reference is IReference<Vector3> or IReference<Vector2>: the springs take their goal as one. Two are enough, one
// of a kind: a spring reads its goal while it is set, on this thread.
type reference struct {
	vtbl *[7]uintptr
	iid  *windows.GUID
	n    int // floats
	v    [3]float32
}

var refVtbl = sync.OnceValue(func() *[7]uintptr {
	one := syscall.NewCallback(func(uintptr) uintptr { return 1 }) // never freed
	return &[7]uintptr{
		syscall.NewCallback(func(this *reference, iid *windows.GUID, out *unsafe.Pointer) uintptr {
			if *iid != iidIUnknown && *iid != iidIInspectable && *iid != iidIAgileObject && *iid != *this.iid {
				*out = nil
				return eNoInterface
			}
			*out = unsafe.Pointer(this)
			return 0
		}),
		one, one,
		inspectIids(), inspectName(), inspectTrust(),
		syscall.NewCallback(func(this *reference, out *float32) uintptr {
			copy(unsafe.Slice(out, this.n), this.v[:])
			return 0
		}),
	}
})

var (
	inspectIids = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(_ uintptr, n *uint32, iids *unsafe.Pointer) uintptr { *n, *iids = 0, nil; return 0 })
	})
	inspectName = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(_ uintptr, s *hstring) uintptr { *s = 0; return 0 })
	})
	inspectTrust = sync.OnceValue(func() uintptr {
		return syscall.NewCallback(func(_ uintptr, t *uint32) uintptr { *t = 0; return 0 })
	})
	ref3 = sync.OnceValue(func() *reference { return &reference{vtbl: refVtbl(), iid: &iidRefVector3, n: 3} })
	ref2 = sync.OnceValue(func() *reference { return &reference{vtbl: refVtbl(), iid: &iidRefVector2, n: 2} })
)

var (
	iidGraphicsEffect       = guid("CB51C0CE-8FE6-4636-B202-861FAA07D8F3")
	iidGraphicsEffectSource = guid("2D8F9DDC-4339-4EB9-9216-F9DEB75658A2")
	iidEffectInterop        = guid("2FC57384-A068-44D7-A331-30982FCF7177")
	iidPropertyValueStatics = guid("629BDBC8-D932-4FF4-96B9-8D96C5C1E858")
	iidIPropertyValue       = guid("4BD682DD-7554-40E9-9A9B-82654EDE7E62")
	clsidColorMatrix        = guid("921F03D6-641C-47DF-852D-B4BB6153AE11")
)

// colorEffect is a Direct2D colour matrix as an IGraphicsEffect: the compositor asks it for its class, its
// properties and its source, and builds a shader from them. The second vtable is IGraphicsEffectD2D1Interop.
type colorEffect struct {
	vtbl, interop *[9]uintptr
	matrix        [20]float32
	source        unsafe.Pointer
}

var effectVtbls = sync.OnceValue(func() [2]*[9]uintptr {
	one := syscall.NewCallback(func(uintptr) uintptr { return 1 }) // lives as long as the compositor that uses it
	find := func(e *colorEffect, iid *windows.GUID, out *unsafe.Pointer) uintptr {
		switch *iid {
		case iidIUnknown, iidIInspectable, iidIAgileObject, iidGraphicsEffect, iidGraphicsEffectSource:
			*out = unsafe.Pointer(e)
		case iidEffectInterop:
			*out = unsafe.Pointer(&e.interop)
		default:
			*out = nil
			return eNoInterface
		}
		return 0
	}
	self := func(interop unsafe.Pointer) *colorEffect {
		return (*colorEffect)(unsafe.Add(interop, -int(unsafe.Offsetof(colorEffect{}.interop))))
	}
	return [2]*[9]uintptr{
		{
			syscall.NewCallback(find), one, one, inspectIids(), inspectName(), inspectTrust(),
			inspectName(), // get_Name
			syscall.NewCallback(func(_, _ uintptr) uintptr { return 0 }), // put_Name
		},
		{
			syscall.NewCallback(func(this unsafe.Pointer, iid *windows.GUID, out *unsafe.Pointer) uintptr {
				return find(self(this), iid, out)
			}), one, one,
			syscall.NewCallback(func(_ unsafe.Pointer, id *windows.GUID) uintptr { *id = clsidColorMatrix; return 0 }),
			syscall.NewCallback(func(_ unsafe.Pointer, _ *uint16, _, _ *uint32) uintptr { return eInvalidArg }), // no names
			syscall.NewCallback(func(_ unsafe.Pointer, n *uint32) uintptr { *n = 3; return 0 }),
			syscall.NewCallback(func(this unsafe.Pointer, i uintptr, out *unsafe.Pointer) uintptr {
				return effectProperty(self(this), uint32(i), out)
			}),
			syscall.NewCallback(func(this unsafe.Pointer, i uintptr, out *unsafe.Pointer) uintptr {
				if uint32(i) != 0 {
					return eBounds
				}
				return call(self(this).source, 0, uintptr(unsafe.Pointer(&iidGraphicsEffectSource)), uintptr(unsafe.Pointer(out)))
			}),
			syscall.NewCallback(func(_ unsafe.Pointer, n *uint32) uintptr { *n = 1; return 0 }),
		},
	}
})

// effectProperty boxes one property of the colour matrix: the matrix, premultiplied alpha, no clamping.
func effectProperty(e *colorEffect, i uint32, out *unsafe.Pointer) (hr uintptr) {
	defer func() {
		if recover() != nil {
			hr = eBounds
		}
	}()
	*out = nil
	pv := factory("Windows.Foundation.PropertyValue", &iidPropertyValueStatics)
	defer release(pv)
	var v unsafe.Pointer
	switch i {
	case 0:
		v = newObj("CreateSingleArray", pv, 33, uintptr(len(e.matrix)), uintptr(unsafe.Pointer(&e.matrix[0])))
	case 1:
		v = newObj("CreateUInt32", pv, 11, 1)
	case 2:
		v = newObj("CreateBoolean", pv, 17, 0)
	default:
		return eBounds
	}
	defer release(v)
	return call(v, 0, uintptr(unsafe.Pointer(&iidIPropertyValue)), uintptr(unsafe.Pointer(out)))
}
