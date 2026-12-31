// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"errors"
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// COM and WinRT through raw vtables, as platform/winrt_windows.go does. Slots are from the Windows SDK's headers: 0 to
// 2 are IUnknown, WinRT interfaces start at 6.
//
// The package's goroutines aren't tied to threads. While it runs it holds the process's multithreaded apartment open
// (CoIncrementMTAUsage), and a thread without an apartment of its own belongs to that one.

var (
	combase = windows.NewLazySystemDLL("combase.dll")
	ole32   = windows.NewLazySystemDLL("ole32.dll")

	procRoGetActivationFactory   = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString      = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString      = combase.NewProc("WindowsDeleteString")
	procWindowsGetStringRaw      = combase.NewProc("WindowsGetStringRawBuffer")
	procCoIncrementMTAUsage      = ole32.NewProc("CoIncrementMTAUsage")
	procCoDecrementMTAUsage      = ole32.NewProc("CoDecrementMTAUsage")
	procCoCreateInstance         = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree            = ole32.NewProc("CoTaskMemFree")
	iidIUnknown                  = guid("00000000-0000-0000-C000-000000000046")
	iidIAgileObject              = guid("94EA2B94-E9CC-49E0-C0FF-EE64CA8F5B90")
	iidIAsyncInfo                = guid("00000036-0000-0000-C000-000000000046")
	errNoAnswer                  = errors.New("Windows didn't answer")
	asyncDone, asyncStop, asyncE = int32(1), int32(2), int32(3)
)

const eNoInterface = 0x80004002

func guid(s string) windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err)
	}
	return g
}

func check(what string, hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	return fmt.Errorf("%s: %w (0x%08X)", what, syscall.Errno(uint32(hr)), uint32(hr))
}

// call calls a COM method. Pointers in args stay put until it returns.
//
//go:uintptrescapes
func call(obj unsafe.Pointer, slot int, args ...uintptr) uintptr {
	fn := *(*uintptr)(unsafe.Add(*(*unsafe.Pointer)(obj), slot*int(unsafe.Sizeof(uintptr(0)))))
	var a [10]uintptr
	a[0] = uintptr(obj)
	n := 1 + copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n]...)
	return r
}

func release(obj unsafe.Pointer) {
	if obj != nil {
		call(obj, 2)
	}
}

func query(obj unsafe.Pointer, iid *windows.GUID) (unsafe.Pointer, error) {
	var out unsafe.Pointer
	hr := call(obj, 0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, check("QueryInterface", hr)
}

func create(clsid, iid *windows.GUID) (unsafe.Pointer, error) {
	var out unsafe.Pointer
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, 0x17, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, check("CoCreateInstance", hr)
}

// object gets an object from a method whose only out parameter it is; nil when there is none.
func object(obj unsafe.Pointer, slot int) unsafe.Pointer {
	var out unsafe.Pointer
	if int32(call(obj, slot, uintptr(unsafe.Pointer(&out)))) < 0 {
		return nil
	}
	return out
}

func number(obj unsafe.Pointer, slot int) int32 {
	var v int32
	call(obj, slot, uintptr(unsafe.Pointer(&v)))
	return v
}

type hstring uintptr

func newHString(s string) (h hstring, err error) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	return h, check("WindowsCreateString", hr)
}

func (h hstring) free() { procWindowsDeleteString.Call(uintptr(h)) }

// text gets a string property.
func text(obj unsafe.Pointer, slot int) string {
	var h hstring
	if int32(call(obj, slot, uintptr(unsafe.Pointer(&h)))) < 0 || h == 0 {
		return ""
	}
	defer h.free()
	var n uint32
	p, _, _ := procWindowsGetStringRaw.Call(uintptr(h), uintptr(unsafe.Pointer(&n)))
	if p == 0 || n == 0 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice(*(**uint16)(unsafe.Pointer(&p)), n))
}

// taken reads a string Windows allocated and frees it.
func taken(p *uint16) string {
	if p == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return windows.UTF16PtrToString(p)
}

func factory(class string, iid *windows.GUID) (unsafe.Pointer, error) {
	if err := procRoGetActivationFactory.Find(); err != nil {
		return nil, err
	}
	h, err := newHString(class)
	if err != nil {
		return nil, err
	}
	defer h.free()
	var out unsafe.Pointer
	hr, _, _ := procRoGetActivationFactory.Call(uintptr(h), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, check(class, hr)
}

// await waits for an IAsyncOperation, at most limit and not after halt closes (nil: never). The caller releases op.
func await(what string, op unsafe.Pointer, limit time.Duration, halt <-chan struct{}) error {
	info, err := query(op, &iidIAsyncInfo)
	if err != nil {
		return err
	}
	defer release(info)
	end := time.Now().Add(limit)
	for d := time.Millisecond; ; d = min(d*2, 20*time.Millisecond) {
		switch st := number(info, 7); st {
		case asyncDone:
			return nil
		case asyncStop, asyncE:
			if err := check(what, uintptr(uint32(number(info, 8)))); err != nil {
				return err
			}
			return fmt.Errorf("%s: %w", what, errNoAnswer)
		}
		if time.Now().After(end) {
			call(info, 9) // Cancel
			return fmt.Errorf("%s: %w", what, errNoAnswer)
		}
		select {
		case <-halt:
			return ErrStopped // it runs on: the caller keeps op
		case <-time.After(d):
		}
	}
}

// each runs f with the items of an IVectorView or IVector, at most limit of them.
func each(vec unsafe.Pointer, limit uint32, f func(item unsafe.Pointer)) {
	n := uint32(number(vec, 7))
	for i := range min(n, limit) {
		var item unsafe.Pointer
		if int32(call(vec, 6, uintptr(i), uintptr(unsafe.Pointer(&item)))) < 0 || item == nil {
			continue
		}
		f(item)
		release(item)
	}
}

// holdMTA opens the multithreaded apartment for every thread that has none, until free.
func holdMTA() (free func(), err error) {
	var cookie uintptr
	hr, _, _ := procCoIncrementMTAUsage.Call(uintptr(unsafe.Pointer(&cookie)))
	if err := check("CoIncrementMTAUsage", hr); err != nil {
		return func() {}, err
	}
	return func() { procCoDecrementMTAUsage.Call(cookie) }, nil
}

// listener is a COM object Windows calls back. There is one of each kind for the whole process, it is never freed and
// counts no references: callbacks can't be given back in Go, and the shell is switched on and off.
type listener struct {
	vtbl *[8]uintptr
}

// newListener makes one that answers to iid; methods are its slots from 3 on.
func newListener(iid windows.GUID, methods ...uintptr) *listener {
	l := &listener{vtbl: new([8]uintptr)}
	l.vtbl[0] = windows.NewCallback(func(this unsafe.Pointer, want *windows.GUID, out *unsafe.Pointer) uintptr {
		if *want != iid && *want != iidIUnknown && *want != iidIAgileObject {
			*out = nil
			return eNoInterface
		}
		*out = this
		return 0
	})
	one := windows.NewCallback(func(this uintptr) uintptr { return 1 })
	l.vtbl[1], l.vtbl[2] = one, one
	copy(l.vtbl[3:], methods)
	return l
}

func (l *listener) ptr() uintptr { return uintptr(unsafe.Pointer(l)) }
