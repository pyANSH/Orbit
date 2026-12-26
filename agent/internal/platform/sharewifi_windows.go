// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procWlanSetInterface = wlanapi.NewProc("WlanSetInterface")

const (
	SteadyWiFiAsks  = false
	SteadyWiFiEvery = time.Minute // Windows drops the mode when the Wi-Fi reconnects
	SteadyWiFiKeep  = time.Minute
)

// SteadyWiFiAllow: Windows needs nobody's leave.
func SteadyWiFiAllow() error { return nil }

const wlanOpcodeMediaStreaming = 3 // wlan_intf_opcode_media_streaming_mode (BOOL)

var steadyWiFi struct {
	sync.Mutex
	h windows.Handle // the client that asked for it (0: nobody did)
}

// SteadyWiFi asks Windows for the Wi-Fi driver's streaming mode, or gives it back. Without it Windows looks for other
// networks now and then while it is connected, and nothing gets through meanwhile: a shared mouse stands still.
// Windows drops the mode when the Wi-Fi disconnects, so it is asked for again while it is wanted. A PC without Wi-Fi
// has nothing to do.
func SteadyWiFi(on bool) error {
	steadyWiFi.Lock()
	defer steadyWiFi.Unlock()
	if !on && steadyWiFi.h == 0 {
		return nil
	}
	h, ifs := wlanInterfaces()
	if h == 0 {
		return nil // no Wi-Fi here
	}
	if steadyWiFi.h == 0 {
		steadyWiFi.h = h // stays open: the mode counts for the client that asked
	} else {
		procWlanCloseHandle.Call(uintptr(h), 0)
	}
	v := int32(0)
	if on {
		v = 1
	}
	var err error
	for i := range ifs {
		if ifs[i].state != wlanStateConnected {
			continue // it can only be set while connected
		}
		if r, _, _ := procWlanSetInterface.Call(uintptr(steadyWiFi.h), uintptr(unsafe.Pointer(&ifs[i].guid)), wlanOpcodeMediaStreaming,
			unsafe.Sizeof(v), uintptr(unsafe.Pointer(&v)), 0); r != 0 {
			err = fmt.Errorf("WlanSetInterface: %w", windows.Errno(r))
		}
	}
	if !on {
		procWlanCloseHandle.Call(uintptr(steadyWiFi.h), 0)
		steadyWiFi.h = 0
	}
	return err
}
