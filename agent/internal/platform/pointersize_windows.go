// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

// The mouse pointer's size as Windows' own setting has it (Accessibility → Mouse pointer): a base size in pixels, 32
// for size 1 and 16 more for each step up to 15. SystemParametersInfo with these two (undocumented) actions reads and
// sets it at once. Set without SPIF_UPDATEINIFILE, as here, nothing is saved: the person's own size stays in the
// registry, and signing in again brings it back whatever happened to this process.
const (
	spiGetCursorBaseSize = 0x2028
	spiSetCursorBaseSize = 0x2029
	pointerBase          = 32
	pointerStep          = 16
)

func setPointerPixels(px uint32) error {
	if r, _, err := islSystemParametersInfo.Call(spiSetCursorBaseSize, 0, uintptr(px), 0); r == 0 {
		return fmt.Errorf("set the pointer's size: %w", err)
	}
	return nil
}

// SetPointerSize shows this PC's pointer in size n (1 to PointerSizeMax, as Windows counts them) without saving it.
func SetPointerSize(n int) error {
	return setPointerPixels(uint32(pointerBase + (min(max(n, 1), PointerSizeMax)-1)*pointerStep))
}

// ResetPointerSize shows the pointer in the person's own saved size again; nothing when it already does.
func ResetPointerSize() error {
	own := uint32(pointerBase) // (missing: never changed on this PC)
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Control Panel\Cursors`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("CursorBaseSize"); err == nil && v >= pointerBase && v <= 256 {
			own = uint32(v)
		}
		k.Close()
	}
	var now uint32
	if r, _, _ := islSystemParametersInfo.Call(spiGetCursorBaseSize, 0, uintptr(unsafe.Pointer(&now)), 0); r != 0 && now == own {
		return nil
	}
	return setPointerPixels(own)
}
