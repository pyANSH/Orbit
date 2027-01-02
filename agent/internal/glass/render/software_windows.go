// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procCreateDXGIFactory1 = windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	iidDXGIFactory1        = guid("770AAE78-F26F-4DBA-A829-253C83D1B387")
)

// SoftwareDesktop says whether Windows draws this desktop with the processor, as on most virtual machines, and the name of the main screen's
// adapter.
func SoftwareDesktop() (software bool, draws string) {
	draws, _, _ = displays()
	return softwareDraws(cards(), draws), draws
}

// cards are Direct3D's adapters, nil when it doesn't say.
func cards() (out []card) {
	if procCreateDXGIFactory1.Find() != nil {
		return nil
	}
	var f unsafe.Pointer
	if hr, _, _ := procCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidDXGIFactory1)), uintptr(unsafe.Pointer(&f))); int32(hr) < 0 || f == nil {
		return nil
	}
	defer release(f)
	for i := uintptr(0); ; i++ {
		var a unsafe.Pointer
		if hr := callOut(f, 12, []uintptr{i}, uintptr(unsafe.Pointer(&a))); int32(hr) < 0 || a == nil { // EnumAdapters1, at the end DXGI_ERROR_NOT_FOUND
			return out
		}
		d := new(struct { // DXGI_ADAPTER_DESC1
			about                            [128]uint16
			vendor, device, subsys, revision uint32
			video, system, shared            uintptr
			luid                             [2]uint32
			flags                            uint32
		})
		hr := call(a, 10, uintptr(unsafe.Pointer(d))) // GetDesc1
		release(a)
		if int32(hr) < 0 {
			return nil
		}
		out = append(out, card{d.vendor, d.device, d.flags})
	}
}
